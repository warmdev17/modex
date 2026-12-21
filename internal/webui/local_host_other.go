//go:build !windows

package webui

import "os/exec"

func configureLocalHostCommand(_ *exec.Cmd) {}
