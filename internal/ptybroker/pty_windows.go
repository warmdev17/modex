//go:build windows

package ptybroker

import (
	"errors"
	"os/exec"
	"strings"
	"sync"
	"syscall"

	"github.com/charmbracelet/x/conpty"
	"golang.org/x/sys/windows"
)

type windowsPTYHandle struct {
	cpty      *conpty.ConPty
	pid       int
	mu        sync.Mutex
	proc      windows.Handle
	exited    bool
	ioMu      sync.RWMutex
	closed    bool
	closeOnce sync.Once
	closeErr  error
}

func resolveWindowsShell(explicit string) (string, error) {
	if s := strings.TrimSpace(explicit); s != "" {
		found, err := exec.LookPath(s)
		if err != nil {
			return "", errors.New("requested shell not found")
		}
		return found, nil
	}
	for _, candidate := range []string{"pwsh.exe", "powershell.exe", "cmd.exe"} {
		if found, err := exec.LookPath(candidate); err == nil {
			return found, nil
		}
	}
	return "", errors.New("no Windows shell available")
}

func spawnPTY(cwd, shell string, command []string, cols, rows int, env []string) (string, []string, ptyHandle, error) {
	var (
		bin     string
		argv    []string
		cmdCopy []string
		err     error
	)
	if len(command) > 0 {
		rawBin := strings.TrimSpace(command[0])
		if rawBin == "" {
			return "", nil, nil, errors.New("command executable cannot be blank")
		}
		bin, err = exec.LookPath(rawBin)
		if err != nil {
			return "", nil, nil, errors.New("requested command not found")
		}
		cmdCopy = append([]string(nil), command...)
		argv = make([]string, 0, len(command))
		argv = append(argv, bin)
		argv = append(argv, command[1:]...)
	} else {
		bin, err = resolveWindowsShell(shell)
		if err != nil {
			return "", nil, nil, err
		}
		argv = []string{bin}
	}

	cp, err := conpty.New(cols, rows, 0)
	if err != nil {
		return "", nil, nil, err
	}
	pid, proc, err := cp.Spawn(bin, argv, &syscall.ProcAttr{
		Dir: cwd,
		Env: env,
	})
	if err != nil {
		_ = cp.Close()
		return "", nil, nil, err
	}
	return bin, cmdCopy, &windowsPTYHandle{
		cpty: cp,
		pid:  pid,
		proc: windows.Handle(proc),
	}, nil
}

func (h *windowsPTYHandle) PID() int { return h.pid }

func (h *windowsPTYHandle) Read(p []byte) (int, error) {
	return h.cpty.Read(p)
}

func (h *windowsPTYHandle) Write(p []byte) (int, error) {
	h.ioMu.RLock()
	defer h.ioMu.RUnlock()
	if h.closed {
		return 0, ErrSessionExited
	}
	return h.cpty.Write(p)
}

func (h *windowsPTYHandle) Resize(cols, rows int) error {
	h.ioMu.RLock()
	defer h.ioMu.RUnlock()
	if h.closed {
		return ErrSessionExited
	}
	return h.cpty.Resize(cols, rows)
}

func (h *windowsPTYHandle) Signal(sig string) error {
	switch sig {
	case "SIGINT":
		h.mu.Lock()
		exited := h.exited || h.proc == 0
		h.mu.Unlock()
		if exited {
			return ErrSessionExited
		}
		_, err := h.Write([]byte{0x03})
		return err
	case "SIGTERM", "SIGKILL", "SIGHUP":
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.exited || h.proc == 0 {
			return ErrSessionExited
		}
		return windows.TerminateProcess(h.proc, 1)
	default:
		return errors.New("unsupported signal")
	}
}

func (h *windowsPTYHandle) Wait() (int, error) {
	h.mu.Lock()
	proc := h.proc
	h.mu.Unlock()
	if proc == 0 {
		return -1, errors.New("missing process handle")
	}
	_, waitErr := windows.WaitForSingleObject(proc, windows.INFINITE)
	var code uint32
	codeErr := windows.GetExitCodeProcess(proc, &code)

	h.mu.Lock()
	h.exited = true
	if h.proc != 0 {
		_ = windows.CloseHandle(h.proc)
		h.proc = 0
	}
	h.mu.Unlock()

	if waitErr != nil {
		return -1, waitErr
	}
	if codeErr != nil {
		return -1, codeErr
	}
	return int(code), nil
}

func (h *windowsPTYHandle) Close() error {
	h.mu.Lock()
	if !h.exited && h.proc != 0 {
		_ = windows.TerminateProcess(h.proc, 1)
	}
	h.mu.Unlock()
	h.closeOnce.Do(func() {
		h.ioMu.Lock()
		h.closed = true
		h.closeErr = h.cpty.Close()
		h.ioMu.Unlock()
	})
	return h.closeErr
}
