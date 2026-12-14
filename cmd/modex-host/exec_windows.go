//go:build windows

package main

import (
	"errors"
	"os"
)

func reloadSupported() bool { return false }

var execReplace = execReplaceOS

func execReplaceOS(string, []string, []string) error {
	return errors.New("host reload is unsupported on native Windows; use WSL2")
}

func resolveReloadExecutable() (string, error) {
	return os.Executable()
}

func validateReloadExecutable(string) (string, error) {
	return "", errors.New("host reload is unsupported on native Windows; use WSL2")
}
