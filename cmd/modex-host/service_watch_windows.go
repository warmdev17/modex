//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func createKillOnCloseJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

func assignProcessToJob(job windows.Handle, pid int) {
	if job == 0 || pid <= 0 {
		return
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(proc)
	_ = windows.AssignProcessToJobObject(job, proc)
}

func envWithServiceWatch(base []string) []string {
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok && strings.EqualFold(k, serviceWatchEnvVar) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, serviceWatchEnvVar+"=1")
}

func runServiceWatch(cwd string, b backendSpec, dir string) error {
	execTarget, err := resolveReloadExecutable()
	if err != nil {
		return err
	}
	return runServiceWatchTarget(execTarget, cwd, b, dir)
}

func runServiceWatchTarget(execTarget, cwd string, b backendSpec, dir string) error {
	if _, err := validateReloadExecutable(execTarget); err != nil {
		return err
	}
	job, jobErr := createKillOnCloseJob()
	if jobErr == nil {
		defer windows.CloseHandle(job)
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	var activeMu sync.Mutex
	var activeProc *os.Process
	stopped := make(chan struct{})
	var stopOnce sync.Once
	markStopped := func() { stopOnce.Do(func() { close(stopped) }) }

	go func() {
		select {
		case <-sigCh:
			markStopped()
			activeMu.Lock()
			proc := activeProc
			activeMu.Unlock()
			if proc != nil {
				_ = proc.Signal(os.Interrupt)
			}
		case <-stopped:
		}
	}()
	defer markStopped()

	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err == nil {
		defer null.Close()
	}

	for {
		select {
		case <-stopped:
			return nil
		default:
		}
		cleanupStaleOldBinaries(execTarget)
		cmd := superviseChildCommand(execTarget, cwd, b, dir)
		cmd.Dir = cwd
		cmd.Env = envWithServiceWatch(os.Environ())
		if null != nil {
			cmd.Stdin = null
			cmd.Stdout = null
			cmd.Stderr = null
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW,
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		activeMu.Lock()
		activeProc = cmd.Process
		activeMu.Unlock()
		assignProcessToJob(job, cmd.Process.Pid)

		waitErr := cmd.Wait()
		activeMu.Lock()
		activeProc = nil
		activeMu.Unlock()

		select {
		case <-stopped:
			return nil
		default:
		}
		if waitErr == nil {
			return nil
		}
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) && exitErr.ExitCode() == reloadExitCode {
			var verErr error
			for attempt := 0; attempt < 5; attempt++ {
				if _, verErr = validateReloadExecutable(execTarget); verErr == nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if verErr != nil {
				return verErr
			}
			continue
		}
		return waitErr
	}
}
