//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/warmdev/modex/internal/diagnostic"
)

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
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm()&0077 != 0 {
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
