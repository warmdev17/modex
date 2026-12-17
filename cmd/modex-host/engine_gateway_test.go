package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/engineipc"
	"github.com/warmdev/modex/internal/hoststate"
)

func TestEngineSpecHashDeterministicAndSensitive(t *testing.T) {
	base := backendSpec{
		kind:     "codex",
		codex:    "codex",
		opencode: "opencode",
		agy:      "agy",
		claude:   "claude",
		home:     "/tmp/codex-home",
	}
	h0 := engineSpecHash("/work", base)
	if h0 == "" {
		t.Fatal("expected non-empty spec hash")
	}
	if got := engineSpecHash(filepath.Join("/work", "sub", ".."), base); got != h0 {
		t.Fatalf("clean workspace path should preserve spec hash: got %q want %q", got, h0)
	}

	variants := []struct {
		name string
		cwd  string
		spec backendSpec
	}{
		{name: "workspace", cwd: "/other-work", spec: base},
		{name: "kind", cwd: "/work", spec: func() backendSpec { s := base; s.kind = "opencode"; return s }()},
		{name: "codex", cwd: "/work", spec: func() backendSpec { s := base; s.codex = "/opt/codex"; return s }()},
		{name: "opencode", cwd: "/work", spec: func() backendSpec { s := base; s.opencode = "/opt/opencode"; return s }()},
		{name: "agy", cwd: "/work", spec: func() backendSpec { s := base; s.agy = "/opt/agy"; return s }()},
		{name: "claude", cwd: "/work", spec: func() backendSpec { s := base; s.claude = "/opt/claude"; return s }()},
		{name: "home", cwd: "/work", spec: func() backendSpec { s := base; s.home = "/tmp/other-home"; return s }()},
	}
	for _, tc := range variants {
		if got := engineSpecHash(tc.cwd, tc.spec); got == h0 {
			t.Fatalf("variant %s did not alter engineSpecHash", tc.name)
		}
	}
}

func TestGatewayHandoffConsumeSingleUseAndStaleRejected(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}

	if got, _ := consumeGatewayHandoff(dir, "eng-1"); got != 0 {
		t.Fatalf("missing handoff returned %d, want 0", got)
	}

	// Valid handoff is consumed once (preserving push state) and immediately deleted.
	pushRaw := json.RawMessage(`{"emitted_decisions":{"d1":{"thread_id":"t1"}}}`)
	if err := writeGatewayHandoff(dir, engineipc.GatewayHandoff{
		EngineID:  "eng-1",
		AfterSeq:  42,
		CreatedAt: time.Now().Unix(),
		PushState: pushRaw,
	}); err != nil {
		t.Fatalf("writeGatewayHandoff: %v", err)
	}
	gotSeq, gotPush := consumeGatewayHandoff(dir, "eng-1")
	if gotSeq != 42 || string(gotPush) != string(pushRaw) {
		t.Fatalf("consumeGatewayHandoff=(%d, %s) want (42, %s)", gotSeq, gotPush, pushRaw)
	}
	if _, err := os.Lstat(gatewayHandoffPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("expected handoff file removed after consumption, stat err=%v", err)
	}
	if got, _ := consumeGatewayHandoff(dir, "eng-1"); got != 0 {
		t.Fatalf("second consume returned %d, want 0", got)
	}

	// Mismatched EngineID must return 0 and still remove the file.
	if err := writeGatewayHandoff(dir, engineipc.GatewayHandoff{
		EngineID:  "eng-1",
		AfterSeq:  77,
		CreatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := consumeGatewayHandoff(dir, "eng-2"); got != 0 {
		t.Fatalf("wrong engine ID returned %d, want 0", got)
	}
	if _, err := os.Lstat(gatewayHandoffPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("expected wrong-engine handoff removed, stat err=%v", err)
	}

	// Stale (>60s past) and skewed (>60s future) handoffs must return 0 and be deleted.
	for _, offset := range []time.Duration{-120 * time.Second, 120 * time.Second} {
		if err := writeGatewayHandoff(dir, engineipc.GatewayHandoff{
			EngineID:  "eng-1",
			AfterSeq:  88,
			CreatedAt: time.Now().Add(offset).Unix(),
		}); err != nil {
			t.Fatal(err)
		}
		if got, _ := consumeGatewayHandoff(dir, "eng-1"); got != 0 {
			t.Fatalf("skewed (%v) handoff returned %d, want 0", offset, got)
		}
		if _, err := os.Lstat(gatewayHandoffPath(dir)); !os.IsNotExist(err) {
			t.Fatalf("expected skewed handoff removed, stat err=%v", err)
		}
	}
}
