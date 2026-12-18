package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/cli"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/tui"
)

func TestWrapperRoutingTUIAndCLISubcommands(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Spin up an in-process Hub supervisor server to verify end-to-end wrapper routing.
	pr, pw := io.Pipe()
	srv := supervisor.NewServer(ctx, "wrap-token", "inst-wrap", pw, cancel)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go srv.Handle(c)
		}
	}()
	go func() {
		dec := json.NewDecoder(pr)
		for {
			var cmd map[string]any
			if derr := dec.Decode(&cmd); derr != nil {
				return
			}
			method, _ := cmd["method"].(string)
			var res any = map[string]any{"ok": true}
			switch method {
			case "agents/list":
				res = map[string]any{"data": []map[string]any{{"id": "claude", "label": "Claude Code", "ready": true}}}
			case "worktrees/list":
				res = map[string]any{"is_repo": true, "worktrees": []any{}}
			case "workers/list":
				res = map[string]any{"workers": []any{}}
			case "term/list":
				res = map[string]any{"terms": []any{}}
			}
			b, _ := json.Marshal(map[string]any{"id": cmd["id"], "result": res})
			_ = srv.Publish(b)
		}
	}()

	var out, errBuf bytes.Buffer
	var ranTUIOpts *tui.Options
	var forwardedNative []string

	deps := wrapperDeps{
		isTTY:      func() bool { return false },
		stdout:     &out,
		stateDirFn: func(string) (string, error) { return "/tmp/modex-state", nil },
		runTUI: func(_ context.Context, opts tui.Options) error {
			cp := opts
			ranTUIOpts = &cp
			return nil
		},
		launchCLI: func(args []string) error {
			forwardedNative = append([]string(nil), args...)
			return nil
		},
		cliDeps: cli.Deps{
			Stdout: &out,
			Stderr: &errBuf,
			Getwd:  func() (string, error) { return "/repo/modex", nil },
			Dial: func(ctx context.Context, _ string, opts supervisor.HubDialOptions) (cli.Client, supervisor.Endpoint, error) {
				if opts.ClientID == "" {
					opts.ClientID = "11223344556677889900aabbccddeeff"
				}
				hc, derr := supervisor.DialHub(ctx, ln.Addr().String(), "wrap-token", "", opts)
				return hc, supervisor.Endpoint{Address: ln.Addr().String(), Instance: "inst-wrap"}, derr
			},
		},
	}

	// 1. Bare modex on non-TTY prints help cleanly.
	if err := runArgs(ctx, nil, deps); err != nil {
		t.Fatalf("bare non-TTY modex: %v", err)
	}
	if !strings.Contains(out.String(), "modex tui") || !strings.Contains(out.String(), "modex workers") {
		t.Fatalf("expected unified help output, got %q", out.String())
	}

	// 2. Bare modex on TTY launches interactive TUI; modex tui --detail tech forwards options.
	deps.isTTY = func() bool { return true }
	if err := runArgs(ctx, nil, deps); err != nil {
		t.Fatalf("bare TTY modex: %v", err)
	}
	if ranTUIOpts == nil || ranTUIOpts.Detail != tui.DetailVibe || ranTUIOpts.DetailExplicit {
		t.Fatalf("expected default DetailVibe non-explicit TUI launch, got %+v", ranTUIOpts)
	}
	if err := runArgs(ctx, []string{"tui", "--workspace", "/w", "--detail", "tech", "--thread", "cc:1"}, deps); err != nil {
		t.Fatalf("modex tui --detail tech: %v", err)
	}
	if ranTUIOpts.Detail != tui.DetailTech || !ranTUIOpts.DetailExplicit || ranTUIOpts.ThreadID != "cc:1" || ranTUIOpts.Workspace != "/w" {
		t.Fatalf("unexpected TUI options: %+v", ranTUIOpts)
	}

	// 3. modex tui --native preserves native CLI handoff.
	if err := runArgs(ctx, []string{"tui", "--workspace", "/w", "--thread", "cc:2", "--native"}, deps); err != nil {
		t.Fatalf("modex tui --native: %v", err)
	}
	wantNative := []string{"--workspace", "/w", "--codex", "codex", "--native", "--thread", "cc:2"}
	if !slices.Equal(forwardedNative, wantNative) {
		t.Fatalf("expected native forward %v, got %v", wantNative, forwardedNative)
	}

	// 4. Hub-backed CLI subcommands work cleanly through runArgs.
	for _, cmdArgs := range [][]string{
		{"agents", "--json"},
		{"wt", "list", "--json"},
		{"wk", "list", "--json"},
		{"pty", "list", "--json"},
	} {
		out.Reset()
		if err := runArgs(ctx, cmdArgs, deps); err != nil {
			t.Fatalf("runArgs %v failed: %v", cmdArgs, err)
		}
		if !json.Valid(out.Bytes()) {
			t.Fatalf("expected valid JSON output for %v, got %q", cmdArgs, out.String())
		}
	}

	// 5. modex ui --help and non-loopback validation work through runArgs.
	out.Reset()
	if err := runArgs(ctx, []string{"ui", "--help"}, deps); err != nil {
		t.Fatalf("modex ui --help failed: %v", err)
	}
	if !strings.Contains(out.String(), "-headless") || !strings.Contains(out.String(), "-exit-on-stdin-eof") {
		t.Fatalf("expected modex ui help text, got %q", out.String())
	}
	if err := runArgs(ctx, []string{"ui", "--listen", "0.0.0.0:9999"}, deps); err == nil {
		t.Fatal("expected non-loopback --listen rejected")
	}
}
