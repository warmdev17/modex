//go:build !windows

package main

import "errors"

func runServiceWatch(string, backendSpec, string) error {
	return errors.New("--service-watch is only supported on Windows")
}
