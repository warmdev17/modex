package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/diagnostic"
	"github.com/warmdev/modex/internal/hoststate"
)

func validTakeoverThread(id string) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return false
	}
	decoded, err := hex.DecodeString(strings.ReplaceAll(id, "-", ""))
	return err == nil && len(decoded) == 16
}

func takeoverRoot(home string) (string, error) {
	if home == "" {
		home = os.Getenv("CODEX_HOME")
	}
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(userHome, ".codex")
	}
	return filepath.Abs(filepath.Join(home, "modex-cli"))
}

// No PID registry: only the live launcher holding this private socket can stop its children.
func requestTakeover(ctx context.Context, home, id string) (json.RawMessage, error) {
	root, err := takeoverRoot(home)
	if err != nil {
		return nil, err
	}
	return contactLauncher(ctx, root, id)
}

func takeoverError(code string) error {
	raw, _ := json.Marshal(map[string]string{"message": code})
	return diagnostic.NewRPCError(raw)
}

func contactLauncher(ctx context.Context, root, id string) (json.RawMessage, error) {
	if !validTakeoverThread(id) {
		return nil, takeoverError("takeover_invalid")
	}
	directory := filepath.Join(root, id)
	if checkPrivatePath(root, true) != nil || checkPrivatePath(directory, true) != nil {
		return nil, takeoverError("takeover_unmanaged")
	}
	socket := filepath.Join(directory, "owner.sock")
	if hoststate.ValidateUnixSocket(socket) != nil {
		return nil, takeoverError("takeover_unmanaged")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, takeoverError("takeover_unmanaged")
	}
	defer conn.Close()
	deadline := time.Now().Add(12 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	if json.NewEncoder(conn).Encode(map[string]any{"thread_id": id, "confirm": true}) != nil {
		return nil, takeoverError("takeover_uncertain")
	}
	var reply struct {
		Released bool   `json:"released"`
		Error    string `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(conn, 4096)).Decode(&reply) != nil {
		return nil, takeoverError("takeover_uncertain")
	}
	if !reply.Released {
		switch reply.Error {
		case "takeover_mismatch", "takeover_unavailable":
			return nil, takeoverError(reply.Error)
		}
		return nil, takeoverError("takeover_uncertain")
	}
	return json.RawMessage(`{"released":true}`), nil
}
