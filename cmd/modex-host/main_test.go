package main

import (
	"strings"
	"testing"
)

func TestBackendFlagValidation(t *testing.T) {
	// attach/stop are backend-agnostic: --backend and codex-only flags are ignored.
	for _, flags := range []backendFlags{
		{backend: "opencode", attach: true},
		{backend: "opencode", stop: true},
		{backend: "opencode", attach: true, home: "/home/user/.codex", thread: "thread", nativeSocket: "/tmp/codex.sock"},
		{backend: "opencode", stop: true, home: "/home/user/.codex"},
	} {
		if err := validateBackendFlags(flags); err != nil {
			t.Fatalf("attach/stop rejected opencode: %+v: %v", flags, err)
		}
	}

	// Spawn/open modes accept opencode when no codex-only flag is present.
	for _, flags := range []backendFlags{
		{backend: "opencode", serve: true},
		{backend: "opencode", background: true},
		{backend: "opencode", supervise: true},
		{backend: "opencode", serviceWatch: true},
		{backend: "codex"},
		{backend: "codex", attach: true},
		{backend: "codex", serve: true, nativeSocket: "/tmp/codex.sock", home: "/home/user/.codex"},
	} {
		if err := validateBackendFlags(flags); err != nil {
			t.Fatalf("valid flags rejected: %+v: %v", flags, err)
		}
	}

	// Backend-owning modes still reject opencode (and its codex-only flags).
	for _, test := range []struct {
		flags backendFlags
		want  string
	}{
		{backendFlags{backend: "opencode", cli: true}, "does not support --cli"},
		{backendFlags{backend: "opencode", serve: true, nativeSocket: "/tmp/codex.sock"}, "does not support --native-socket"},
		{backendFlags{backend: "opencode", supervise: true, home: "/home/user/.codex"}, "does not support --codex-home"},
		{backendFlags{backend: "opencode", serve: true, thread: "thread"}, "does not support --thread"},
		{backendFlags{backend: "opencode"}, "requires --serve, --background, or --supervise"},
	} {
		err := validateBackendFlags(test.flags)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%+v: err=%v want %q", test.flags, err, test.want)
		}
	}
}

func TestAttachClientIDAndStateDirHelpers(t *testing.T) {
	cid := "0123456789abcdef0123"
	if got := effectiveAttachClientID(cid, "fedcba9876543210fedc"); got != cid {
		t.Fatalf("expected flag client id %q, got %q", cid, got)
	}
	if got := effectiveAttachClientID("", "fedcba9876543210fedc"); got != "fedcba9876543210fedc" {
		t.Fatalf("expected env fallback client id, got %q", got)
	}
	if err := validateAttachClientID(cid, true); err != nil {
		t.Fatalf("valid attach --client-id rejected: %v", err)
	}
	if err := validateAttachClientID(cid, false); err == nil {
		t.Fatal("accepted --client-id without --attach")
	}
	if err := validateAttachClientID("too-short", true); err == nil {
		t.Fatal("accepted invalid --client-id")
	}
	if _, err := resolveSupervisorStateDir("", true, false); err != nil {
		t.Fatalf("expected default state-dir for attach/stop/reload: %v", err)
	}
	if _, err := resolveSupervisorStateDir("", false, true); err == nil {
		t.Fatal("expected omitted --state-dir to fail for supervise/background")
	}
	for _, kind := range []string{"", "tui", "desktop", "web", "android", "cli", "other"} {
		if err := validateAttachHubOptions(true, kind); err != nil {
			t.Fatalf("valid --client-kind %q rejected: %v", kind, err)
		}
	}
	if err := validateAttachHubOptions(false, "tui"); err == nil {
		t.Fatal("accepted --client-kind without --hub")
	}
	if err := validateAttachHubOptions(true, "bogus-kind"); err == nil {
		t.Fatal("accepted invalid --client-kind")
	}
}
