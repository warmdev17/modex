//go:build !windows

package ptybroker

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/creack/pty"
)

type unixPTYHandle struct {
	ptm       *os.File
	cmd       *exec.Cmd
	pid       int
	mu        sync.Mutex
	exited    bool
	closeOnce sync.Once
	closeErr  error
}

func resolveUnixShell(explicit string) (string, error) {
	if s := strings.TrimSpace(explicit); s != "" {
		if filepath.IsAbs(s) {
			info, err := os.Stat(s)
			if err != nil || info.IsDir() || info.Mode()&0111 == 0 {
				return "", errors.New("requested shell is not executable")
			}
			return s, nil
		}
		found, err := exec.LookPath(s)
		if err != nil {
			return "", errors.New("requested shell not found")
		}
		return found, nil
	}
	if envShell := strings.TrimSpace(os.Getenv("SHELL")); envShell != "" && filepath.IsAbs(envShell) {
		if info, err := os.Stat(envShell); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
			return envShell, nil
		}
	}
	for _, fallback := range []string{"/bin/bash", "/bin/zsh", "/bin/sh"} {
		if info, err := os.Stat(fallback); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
			return fallback, nil
		}
	}
	if sh, err := exec.LookPath("sh"); err == nil {
		return sh, nil
	}
	return "", errors.New("no interactive shell available")
}

func spawnPTY(cwd, shell string, command []string, cols, rows int, env []string) (string, []string, ptyHandle, error) {
	var (
		cmd     *exec.Cmd
		used    string
		cmdCopy []string
	)
	if len(command) > 0 {
		bin := strings.TrimSpace(command[0])
		if bin == "" {
			return "", nil, nil, errors.New("command executable cannot be blank")
		}
		cmdCopy = append([]string(nil), command...)
		cmd = exec.Command(bin, command[1:]...)
		used = bin
	} else {
		resolved, err := resolveUnixShell(shell)
		if err != nil {
			return "", nil, nil, err
		}
		used = resolved
		cmd = exec.Command(resolved)
	}
	cmd.Dir = cwd
	cmd.Env = env

	ptm, err := pty.StartWithSize(cmd, &pty.Winsize{
		Cols: uint16(cols),
		Rows: uint16(rows),
	})
	if err != nil {
		return "", nil, nil, err
	}
	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}
	return used, cmdCopy, &unixPTYHandle{
		ptm: ptm,
		cmd: cmd,
		pid: pid,
	}, nil
}

func (h *unixPTYHandle) PID() int { return h.pid }

func (h *unixPTYHandle) Read(p []byte) (int, error) {
	n, err := h.ptm.Read(p)
	if errors.Is(err, syscall.EIO) {
		return n, io.EOF
	}
	return n, err
}

func (h *unixPTYHandle) Write(p []byte) (int, error) {
	return h.ptm.Write(p)
}

func (h *unixPTYHandle) Resize(cols, rows int) error {
	return pty.Setsize(h.ptm, &pty.Winsize{
		Cols: uint16(cols),
		Rows: uint16(rows),
	})
}

func (h *unixPTYHandle) Signal(sig string) error {
	h.mu.Lock()
	exited := h.exited
	pid := h.pid
	h.mu.Unlock()
	if exited || pid <= 0 {
		return ErrSessionExited
	}
	var sysSig syscall.Signal
	switch sig {
	case "SIGINT":
		sysSig = syscall.SIGINT
	case "SIGTERM":
		sysSig = syscall.SIGTERM
	case "SIGKILL":
		sysSig = syscall.SIGKILL
	case "SIGHUP":
		sysSig = syscall.SIGHUP
	default:
		return errors.New("unsupported signal")
	}
	err := syscall.Kill(-pid, sysSig)
	if errors.Is(err, syscall.ESRCH) {
		return ErrSessionExited
	}
	return err
}

func (h *unixPTYHandle) Wait() (int, error) {
	err := h.cmd.Wait()
	h.mu.Lock()
	h.exited = true
	h.mu.Unlock()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return -1, err
}

func (h *unixPTYHandle) Close() error {
	h.closeOnce.Do(func() {
		h.closeErr = h.ptm.Close()
	})
	return h.closeErr
}
