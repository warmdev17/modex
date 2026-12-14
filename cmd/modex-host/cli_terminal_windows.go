//go:build windows

package main

import (
	"io"
	"os"

	"github.com/charmbracelet/x/term"
)

func cliTerminalWidth(out io.Writer) int {
	file, ok := out.(*os.File)
	if !ok {
		return 0
	}
	width, _, err := term.GetSize(file.Fd())
	if err != nil || width <= 0 {
		return 0
	}
	return width
}
