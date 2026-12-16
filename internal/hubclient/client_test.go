package hubclient

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/service"
	"github.com/warmdev/modex/internal/supervisor"
)

type syncTestWriter struct {
	mu     sync.Mutex
	buf    *strings.Builder
	notify chan struct{}
}

func (w *syncTestWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.buf.Write(p)
	w.mu.Unlock()
	select {
	case w.notify <- struct{}{}:
	default:
	}
	return n, err
}

func (w *syncTestWriter) snapshot() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func TestNewClientIDValidForSupervisor(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 32; i++ {
		id := NewClientID()
		if len(id) != DefaultClientIDLength {
			t.Fatalf("expected length %d, got %d (%q)", DefaultClientIDLength, len(id), id)
		}
		if valid := supervisor.ValidClientID(id); valid != id {
			t.Fatalf("NewClientID %q failed supervisor.ValidClientID", id)
		}
		if seen[id] {
			t.Fatalf("duplicate client ID generated: %q", id)
		}
		seen[id] = true
	}
}

func TestResolveStateDirWithDeps(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	regState := filepath.Join(t.TempDir(), "registered-state")

	// Explicit override wins over service registration.
	explicit := filepath.Join(t.TempDir(), "custom")
	got, err := ResolveStateDirWithDeps(explicit, ResolveDeps{
		UserHomeDir: func() (string, error) { return home, nil },
		InspectService: func(string) (string, service.RegistrationInfo, error) {
			return "systemd", service.RegistrationInfo{State: regState}, nil
		},
	})
	if err != nil || got != filepath.Clean(explicit) {
		t.Fatalf("expected explicit state dir %q, got %q err=%v", explicit, got, err)
	}

	// Registration wins over fallback when flag is empty.
	got, err = ResolveStateDirWithDeps("", ResolveDeps{
		UserHomeDir: func() (string, error) { return home, nil },
		InspectService: func(string) (string, service.RegistrationInfo, error) {
			return "systemd", service.RegistrationInfo{State: regState}, nil
		},
	})
	if err != nil || got != filepath.Clean(regState) {
		t.Fatalf("expected registered state dir %q, got %q err=%v", regState, got, err)
	}

	// Default fallback when service is unregistered.
	got, err = ResolveStateDirWithDeps("", ResolveDeps{
		UserHomeDir: func() (string, error) { return home, nil },
		InspectService: func(string) (string, service.RegistrationInfo, error) {
			return "", service.RegistrationInfo{}, errors.New("not installed")
		},
	})
	wantDefault := filepath.Join(home, ".local", "state", "modex-phone")
	if err != nil || got != wantDefault {
		t.Fatalf("expected default fallback %q, got %q err=%v", wantDefault, got, err)
	}
}

func TestDialLocalStripsTokenCallsJSONAndHandlesErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var cmdPipe strings.Builder
	child := &syncTestWriter{buf: &cmdPipe, notify: make(chan struct{}, 16)}
	srv := supervisor.NewServer(ctx, "secret-token-never-leak", "inst-hubclient", child, cancel)

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go srv.Handle(conn)
		}
	}()

	stateDir := t.TempDir()
	hc, ep, err := DialLocalWithDeps(ctx, stateDir, supervisor.HubDialOptions{
		ClientKind: "tui",
		CLI:        true,
	}, ResolveDeps{
		ReadEndpoint: func(string) (supervisor.Endpoint, error) {
			return supervisor.Endpoint{
				Address:  ln.Addr().String(),
				Token:    "secret-token-never-leak",
				Instance: "inst-hubclient",
				CLIRelay: true,
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("DialLocalWithDeps failed: %v", err)
	}
	defer hc.Close()

	if ep.Token != "" {
		t.Fatalf("expected returned Endpoint.Token to be cleared, still had value")
	}
	if !hc.Ready().Hub || hc.Ready().Instance != "inst-hubclient" {
		t.Fatalf("unexpected HubReady: %+v", hc.Ready())
	}

	// Verify CallJSON round-trip.
	type pingRes struct {
		OK bool `json:"ok"`
	}
	resCh := make(chan pingRes, 1)
	errCh := make(chan error, 1)
	go func() {
		res, cerr := CallJSON[pingRes](ctx, hc, "status", map[string]any{})
		if cerr != nil {
			errCh <- cerr
			return
		}
		resCh <- res
	}()

	select {
	case <-child.notify:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for server command")
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(child.snapshot())), &sent); err != nil {
		t.Fatalf("invalid sent command %q: %v", child.snapshot(), err)
	}
	rep, _ := json.Marshal(map[string]any{"id": sent["id"], "result": map[string]any{"ok": true}})
	if err := srv.Publish(rep); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errCh:
		t.Fatalf("CallJSON failed: %v", err)
	case res := <-resCh:
		if !res.OK {
			t.Fatalf("unexpected CallJSON result: %+v", res)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for CallJSON result")
	}

	// Offline missing endpoint error surfaces helpful actionable hint without token.
	_, _, offlineErr := DialLocalWithDeps(ctx, stateDir, supervisor.HubDialOptions{ClientKind: "cli"}, ResolveDeps{
		ReadEndpoint: func(string) (supervisor.Endpoint, error) {
			return supervisor.Endpoint{}, os.ErrNotExist
		},
	})
	if offlineErr == nil || !strings.Contains(offlineErr.Error(), "not running") {
		t.Fatalf("expected clear offline error, got %v", offlineErr)
	}
}
