//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
)

func contactLauncher(context.Context, string, string) (json.RawMessage, error) {
	return nil, errors.New("registered CLI takeover requires Linux or macOS")
}
