package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestAgentDiscoveryACPFixture(t *testing.T) {
	if os.Getenv("MODEX_AGENT_DISCOVERY_FIXTURE") != "1" {
		return
	}
	cwd, _ := os.Getwd()
	input := bufio.NewScanner(os.Stdin)
	output := json.NewEncoder(os.Stdout)
	for input.Scan() {
		var request struct {
			ID     int
			Method string
		}
		if json.Unmarshal(input.Bytes(), &request) != nil {
			os.Exit(2)
		}
		var result any
		switch request.Method {
		case "initialize":
			load := os.Getenv("MODEX_DISCOVERY_LIST_ONLY") == ""
			result = map[string]any{"protocolVersion": 1, "agentInfo": map[string]string{"name": "Antigravity ACP Server", "version": "1.5.17"},
				"agentCapabilities": map[string]any{"loadSession": load, "sessionCapabilities": map[string]any{"list": struct{}{}}}}
		case "session/list":
			marker := os.Getenv("MODEX_DISCOVERY_LIST_MARKER")
			if err := os.WriteFile(marker, []byte(os.Getenv("SSH_CONNECTION")), 0600); err != nil {
				os.Exit(3)
			}
			for release := os.Getenv("MODEX_DISCOVERY_LIST_RELEASE"); release != ""; {
				if _, err := os.Stat(release); err == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			result = map[string]any{"sessions": []map[string]string{{"sessionId": "native", "cwd": cwd, "title": "Native chat"}}}
		default:
			os.Exit(4)
		}
		_ = output.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
	}
	os.Exit(0)
}

func agentDiscoveryFixture(t *testing.T) (cwd, binary, marker string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	var err error
	cwd, err = filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	isoRoot := t.TempDir()
	for _, env := range []struct{ key, sub string }{
		{"HOME", "home"},
		{"CLAUDE_CONFIG_DIR", "claude"},
		{"XDG_DATA_HOME", "xdg-data"},
		{"XDG_CONFIG_HOME", "xdg-config"},
	} {
		dir := filepath.Join(isoRoot, env.sub)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(env.key, dir)
	}
	t.Setenv("MODEX_AGENT_STATE_DIR", state)
	marker = filepath.Join(t.TempDir(), "list-marker")
	t.Setenv("MODEX_DISCOVERY_LIST_MARKER", marker)
	saved := mustJSON([]map[string]string{{"id": "agy:0", "native_id": "saved", "workspace": cwd}})
	if err := os.WriteFile(filepath.Join(state, "antigravity-threads.json"), saved, 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary = filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nMODEX_AGENT_DISCOVERY_FIXTURE=1 exec "+strconv.Quote(exe)+" -test.run=^TestAgentDiscoveryACPFixture$\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return
}

func TestStalledAntigravityDiscoveryDoesNotBlockCodexOrSavedRows(t *testing.T) {
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "1")
	cwd, binary, marker := agentDiscoveryFixture(t)
	release := filepath.Join(filepath.Dir(marker), "release")
	t.Setenv("MODEX_DISCOVERY_LIST_RELEASE", release)
	in, writer := io.Pipe()
	out, output := io.Pipe()
	done := make(chan error, 1)
	frames := make(chan map[string]json.RawMessage, 12)
	go func() {
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			var frame map[string]json.RawMessage
			if json.Unmarshal(scanner.Bytes(), &frame) == nil && frame["id"] != nil {
				frames <- frame
			}
		}
	}()
	missingOpenCode := filepath.Join(t.TempDir(), "missing-opencode")
	missingClaude := filepath.Join(t.TempDir(), "missing-claude")
	go func() {
		err := serveAgentChatsWithHostOptions(context.Background(), in, output, cwd, binary, missingOpenCode, missingClaude, func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
			return json.RawMessage(`{"data":[],"nextCursor":null}`), nil
		}, false, nil, nil, nil)
		_ = in.Close()
		done <- err
	}()
	defer func() {
		_ = os.WriteFile(release, nil, 0600)
		_ = writer.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
		_ = output.Close()
		_ = out.Close()
	}()
	send := func(id int, method, params string) {
		t.Helper()
		if err := json.NewEncoder(writer).Encode(bridge.Command{ID: id, Method: method, Params: json.RawMessage(params)}); err != nil {
			t.Fatal(err)
		}
	}
	receive := func(id int) string {
		t.Helper()
		select {
		case frame := <-frames:
			if string(frame["id"]) != strconv.Itoa(id) || frame["result"] == nil {
				t.Fatalf("unexpected response while waiting for %d: %v", id, frame)
			}
			return string(frame["result"])
		case <-time.After(3 * time.Second):
			t.Fatalf("response %d blocked by Antigravity discovery", id)
			return ""
		}
	}
	send(supervisor.AttachmentCommandID, "client/attached", `{"cli_ssh":true,"ssh_connection":"fixture-ssh"}`)
	receive(supervisor.AttachmentCommandID)
	send(1, "threads/list", `{"agent":"antigravity","limit":1}`)
	deadline := time.Now().Add(4 * time.Second)
	for {
		if found, err := os.ReadFile(marker); err == nil && len(found) != 0 {
			if string(found) != "fixture-ssh" {
				t.Fatalf("discovery missed the preceding attachment context: %q", found)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("native discovery never reached session/list")
		}
		time.Sleep(5 * time.Millisecond)
	}
	send(2, "threads/list", `{"agent":"codex"}`)
	receive(2)
	send(3, "threads/list", `{"agent":"antigravity"}`)
	if page := receive(3); !strings.Contains(page, `"id":"agy:0"`) || !strings.Contains(page, `"discovery_warning":"antigravity_unavailable"`) {
		t.Fatalf("saturated refresh did not return saved rows and warning: %s", page)
	}
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if page := receive(1); !strings.Contains(page, `"next_cursor":"agy:0"`) || strings.Contains(page, "discovery_warning") {
		t.Fatalf("first page did not use completed discovery: %s", page)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	send(4, "threads/list", `{"agent":"antigravity","cursor":"agy:0"}`)
	if page := receive(4); !strings.Contains(page, `"name":"Native chat"`) {
		t.Fatalf("continuation lost the adopted conversation: %s", page)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("continuation started native discovery: %v", err)
	}
}

func TestListOnlyAntigravityKeepsSavedRowsAndWarns(t *testing.T) {
	cwd, binary, marker := agentDiscoveryFixture(t)
	t.Setenv("MODEX_DISCOVERY_LIST_ONLY", "1")
	var output bytes.Buffer
	input := strings.NewReader("{\"id\":1,\"method\":\"threads/list\",\"params\":{\"agent\":\"antigravity\"}}\n")
	missingOpenCode := filepath.Join(t.TempDir(), "missing-opencode")
	missingClaude := filepath.Join(t.TempDir(), "missing-claude")
	if err := serveAgentChatsWithHostOptions(context.Background(), input, &output, cwd, binary, missingOpenCode, missingClaude, nil, false, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if raw := output.String(); !strings.Contains(raw, `"id":"agy:0"`) || !strings.Contains(raw, `"discovery_warning":"antigravity_unavailable"`) || strings.Contains(raw, "Native chat") {
		t.Fatalf("list-only runtime exposed an unopenable conversation: %s", raw)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("list-only runtime received a metadata request: %v", err)
	}
}

func TestConcurrentAntigravityDiscoveryCoalescesWithoutFalseWarning(t *testing.T) {
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "1")
	cwd, binary, marker := agentDiscoveryFixture(t)
	release := filepath.Join(filepath.Dir(marker), "release")
	t.Setenv("MODEX_DISCOVERY_LIST_RELEASE", release)
	reader, writer := io.Pipe()
	out, output := io.Pipe()
	done := make(chan error, 1)
	missingOpenCode := filepath.Join(t.TempDir(), "missing-opencode")
	missingClaude := filepath.Join(t.TempDir(), "missing-claude")
	go func() {
		err := serveAgentChatsWithHostOptions(context.Background(), reader, output, cwd, binary, missingOpenCode, missingClaude, nil, false, nil, nil, nil)
		_ = reader.Close()
		done <- err
	}()
	frames := make(chan map[string]json.RawMessage, 16)
	go func() {
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			var frame map[string]json.RawMessage
			if json.Unmarshal(scanner.Bytes(), &frame) == nil && frame["id"] != nil {
				frames <- frame
			}
		}
		close(frames)
	}()
	defer func() {
		_ = os.WriteFile(release, nil, 0600)
		_ = writer.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
		_ = output.Close()
		_ = out.Close()
	}()
	send := func(id int, method, params string) {
		t.Helper()
		if err := json.NewEncoder(writer).Encode(bridge.Command{ID: id, Method: method, Params: json.RawMessage(params)}); err != nil {
			t.Fatal(err)
		}
	}
	send(supervisor.AttachmentCommandID, "client/attached", `{"cli_ssh":true,"ssh_connection":"fixture-ssh"}`)
	<-frames
	send(1, "threads/list", `{"agent":"antigravity"}`)
	deadline := time.Now().Add(4 * time.Second)
	for {
		if found, err := os.ReadFile(marker); err == nil && len(found) != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("native discovery never reached session/list")
		}
		time.Sleep(5 * time.Millisecond)
	}
	send(2, "threads/list", `{"agent":"antigravity"}`)
	time.Sleep(60 * time.Millisecond)
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	timeout := time.After(4 * time.Second)
	for len(seen) < 2 {
		select {
		case frame := <-frames:
			seen[string(frame["id"])] = string(frame["result"])
		case <-timeout:
			t.Fatalf("timed out waiting for coalesced discovery responses: seen=%v", seen)
		}
	}
	for _, id := range []string{"1", "2"} {
		if strings.Contains(seen[id], "discovery_warning") || !strings.Contains(seen[id], `"name":"Native chat"`) {
			t.Fatalf("response %s did not coalesce cleanly onto fresh discovery: %s", id, seen[id])
		}
	}
}
