//go:build !windows

package main

import (
	"os"
	"testing"
)

func grantWorldReadForTest(t *testing.T, path string, isDir bool) {
	t.Helper()
	mode := os.FileMode(0644)
	if isDir {
		mode = 0755
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}
