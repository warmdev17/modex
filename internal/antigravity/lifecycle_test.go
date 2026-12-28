package antigravity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/bridge"
)

func TestAntigravityLifecycleRenameArchiveDeleteFork(t *testing.T) {
	ctx := context.Background()
	workspace, binary, state := stage3RouterFixture(t)
	r := New(ctx, binary, workspace, state)
	defer r.Close()

	// Start a session.
	rawStart, _ := json.Marshal(map[string]any{"agent": "antigravity", "workspace": workspace})
	startRes, handled, err := r.Handle(ctx, bridge.Command{ID: 1, Method: "threads/start", Params: rawStart}, nil)
	if !handled || err != nil {
		t.Fatalf("start failed: handled=%v err=%v", handled, err)
	}
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	b, _ := json.Marshal(startRes)
	if json.Unmarshal(b, &started) != nil || !strings.HasPrefix(started.Thread.ID, "agy:") {
		t.Fatalf("invalid start response: %s", b)
	}
	id := started.Thread.ID

	// Rename validates invalid inputs.
	for _, bad := range []string{`""`, `"   "`, `"a\nb"`, `null`} {
		_, _, err := r.Handle(ctx, bridge.Command{ID: 2, Method: "threads/rename", Params: json.RawMessage(`{"thread_id":"` + id + `","workspace":` + mustJSONString(workspace) + `,"name":` + bad + `}`)}, nil)
		if err == nil {
			t.Fatalf("expected rename error for %s", bad)
		}
	}

	// Rename persists and emits thread/name/updated; native auto-title cannot overwrite custom name.
	var emittedName string
	renameParams, _ := json.Marshal(map[string]any{"thread_id": id, "workspace": workspace, "name": "  Custom AGY Title  "})
	renameRes, handled, err := r.Handle(ctx, bridge.Command{ID: 3, Method: "threads/rename", Params: renameParams}, func(method string, raw json.RawMessage) {
		if method == "thread/name/updated" {
			var ev struct {
				ThreadID   string `json:"threadId"`
				ThreadName string `json:"threadName"`
			}
			if json.Unmarshal(raw, &ev) == nil && ev.ThreadID == id {
				emittedName = ev.ThreadName
			}
		}
	})
	if !handled || err != nil {
		t.Fatalf("rename failed: %v", err)
	}
	if emittedName != "Custom AGY Title" {
		t.Fatalf("expected emitted name, got %q", emittedName)
	}
	renameBytes, _ := json.Marshal(renameRes)
	if !strings.Contains(string(renameBytes), `"name":"Custom AGY Title"`) {
		t.Fatalf("unexpected rename response: %s", renameBytes)
	}
	r.mu.Lock()
	r.setTitleLocked(r.chats[id], "Auto Generated Title")
	gotName := r.chats[id].Name
	r.mu.Unlock()
	if gotName != "Custom AGY Title" {
		t.Fatalf("custom name overwritten by native update: %q", gotName)
	}

	// Archive hides from active list and exposes in archived list.
	archParams, _ := json.Marshal(map[string]any{"thread_id": id, "workspace": workspace})
	if _, _, err := r.Handle(ctx, bridge.Command{ID: 4, Method: "threads/archive", Params: archParams}, nil); err != nil {
		t.Fatalf("archive failed: %v", err)
	}
	if active := r.ThreadsFiltered(false); len(active) != 0 {
		t.Fatalf("archived chat still in active list: %+v", active)
	}
	if archived := r.ThreadsFiltered(true); len(archived) != 1 || archived[0]["id"] != id {
		t.Fatalf("archived chat missing from archived list: %+v", archived)
	}

	// Unarchive restores to active list.
	if _, _, err := r.Handle(ctx, bridge.Command{ID: 5, Method: "threads/unarchive", Params: archParams}, nil); err != nil {
		t.Fatalf("unarchive failed: %v", err)
	}
	if active := r.ThreadsFiltered(false); len(active) != 1 || active[0]["id"] != id {
		t.Fatalf("restored chat missing from active list: %+v", active)
	}

	// Re-load the closed session via resume before seeding extra in-memory fork context.
	if _, _, err := r.Handle(ctx, bridge.Command{ID: 100, Method: "threads/resume", Params: archParams}, nil); err != nil {
		t.Fatalf("resume after unarchive failed: %v", err)
	}

	// Seed a message on the source chat so Fork carries context, then fork.
	r.mu.Lock()
	r.chats[id].messages = []message{
		{ID: "u1", Role: "user", Text: "Plan the refactor"},
		{ID: "a1", Role: "assistant", Text: "Here is the refactor plan"},
	}
	r.mu.Unlock()

	forkRes, handled, err := r.Handle(ctx, bridge.Command{ID: 6, Method: "threads/fork", Params: archParams}, nil)
	if !handled || err != nil {
		t.Fatalf("fork failed: %v", err)
	}
	var forked struct {
		Thread struct {
			ID   string `json:"id"`
			Cwd  string `json:"cwd"`
			Name string `json:"name"`
		} `json:"thread"`
	}
	fb, _ := json.Marshal(forkRes)
	if json.Unmarshal(fb, &forked) != nil || forked.Thread.ID == "" || forked.Thread.ID == id || forked.Thread.Cwd != workspace {
		t.Fatalf("unexpected fork response: %s", fb)
	}
	r.mu.Lock()
	fc := r.chats[forked.Thread.ID]
	forkCtx := fc.ForkContext
	forkMsgs := len(fc.messages)
	r.mu.Unlock()
	if forkMsgs != 2 || !strings.Contains(forkCtx, "Plan the refactor") || !strings.Contains(forkCtx, "Here is the refactor plan") {
		t.Fatalf("fork did not carry context: msgs=%d ctx=%q", forkMsgs, forkCtx)
	}

	// Delete requires confirm=true.
	if _, _, err := r.Handle(ctx, bridge.Command{ID: 7, Method: "threads/delete", Params: archParams}, nil); err == nil {
		t.Fatal("delete succeeded without confirm=true")
	}
	delParams, _ := json.Marshal(map[string]any{"thread_id": id, "workspace": workspace, "confirm": true})
	if _, _, err := r.Handle(ctx, bridge.Command{ID: 8, Method: "threads/delete", Params: delParams}, nil); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	for _, list := range [][]map[string]any{r.ThreadsFiltered(false), r.ThreadsFiltered(true)} {
		for _, item := range list {
			if item["id"] == id {
				t.Fatalf("deleted chat still listed: %+v", list)
			}
		}
	}
	if _, _, err := r.Handle(ctx, bridge.Command{ID: 9, Method: "threads/read", Params: archParams}, nil); err == nil {
		t.Fatal("deleted chat remained readable")
	}

	// Reload router from disk: tombstone, custom name on fork, and archive state persist.
	r2 := New(ctx, binary, workspace, state)
	defer r2.Close()
	active2 := r2.ThreadsFiltered(false)
	if len(active2) != 1 || active2[0]["id"] != forked.Thread.ID || active2[0]["name"] != "Custom AGY Title" {
		t.Fatalf("reloaded active list unexpected: %+v", active2)
	}

	// Simulate worktree cleanup deleting workspace on disk: threads/read must still succeed for step inspection.
	if err := os.RemoveAll(workspace); err != nil {
		t.Fatal(err)
	}
	readAfterCleanup, _ := json.Marshal(map[string]any{"thread_id": forked.Thread.ID, "workspace": workspace, "include_turns": false})
	if _, handled, err := r2.Handle(ctx, bridge.Command{ID: 10, Method: "threads/read", Params: readAfterCleanup}, nil); !handled || err != nil {
		t.Fatalf("expected threads/read to succeed after workspace deletion: handled=%v err=%v", handled, err)
	}
}

func TestNativeForkPerTurnUsageAndCloseSession1530(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	ws := canonicalTestDir(t)
	state := t.TempDir()
	bin := filepath.Join(t.TempDir(), "fake-agy-1530")
	logPath := filepath.Join(t.TempDir(), "rpc-log.jsonl")
	script := `#!/bin/sh
exec python3 -u -c '
import json, sys
for line in sys.stdin:
    req = json.loads(line)
    m = req.get("method")
    rid = req.get("id")
    with open("` + logPath + `", "a") as f:
        f.write(json.dumps({"method": m, "params": req.get("params")}) + "\n")
    if m == "initialize":
        resp = {"protocolVersion": 1, "agentInfo": {"name": "Antigravity ACP Server", "version": "1.5.30"}, "agentCapabilities": {"loadSession": True, "promptCapabilities": {"image": True, "audio": True, "embeddedContext": True}, "sessionCapabilities": {"list": {}, "resume": {}, "fork": {}, "close": {}}}}
    elif m == "session/new":
        resp = {"sessionId": "nat-1530", "configOptions": [{"id": "model", "type": "select", "name": "Model", "currentValue": "gemini-4-neon-high", "options": [{"value": "gemini-4-neon-high", "name": "Gemini 4 Neon (High)"}]}]}
    elif m == "session/fork":
        meta = (req.get("params") or {}).get("_meta", {})
        msg_id = meta.get("jetbrains", {}).get("air", {}).get("fork", {}).get("messageId", "")
        if msg_id == "bad-step":
            print(json.dumps({"jsonrpc": "2.0", "id": rid, "error": {"code": -32602, "message": "bad fork point"}}), flush=True)
            continue
        resp = {"sessionId": "fork-" + (msg_id or "full"), "configOptions": [{"id": "model", "type": "select", "name": "Model", "currentValue": "gemini-4-neon-high", "options": [{"value": "gemini-4-neon-high", "name": "Gemini 4 Neon (High)"}]}]}
    elif m == "session/prompt":
        sid = req["params"]["sessionId"]
        text = req["params"]["prompt"][0]["text"]
        if text == "step-one":
            print(json.dumps({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": {"sessionUpdate": "usage_update", "used": 500, "size": 1000000}}}), flush=True)
            print(json.dumps({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": {"sessionUpdate": "agent_message_chunk", "messageId": "step-1", "content": {"type": "text", "text": "Part one"}}}}), flush=True)
            resp = {"stopReason": "end_turn", "usage": {"inputTokens": 450, "outputTokens": 50, "totalTokens": 900}}
        else:
            print(json.dumps({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": {"sessionUpdate": "agent_message_chunk", "messageId": "step-2", "content": {"type": "text", "text": "Part two"}}}}), flush=True)
            resp = {"stopReason": "end_turn", "usage": {"inputTokens": 600, "outputTokens": 70, "totalTokens": 670}}
    elif m == "session/close":
        resp = {}
    else:
        resp = {}
    print(json.dumps({"jsonrpc": "2.0", "id": rid, "result": resp}), flush=True)
'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, ws, state)
	defer r.Close()

	res, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tid := res.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// Set a paused/custom goal to observe turnUsage TokensUsed accumulation without overwriting context Last.TotalTokens.
	_, _, err = r.Handle(context.Background(), bridge.Command{
		Method: "threads/goal/set",
		Params: json.RawMessage(`{"thread_id":` + quote(tid) + `,"workspace":` + quote(ws) + `,"objective":"Track usage","status":"paused"}`),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	runTurn := func(prompt string) {
		done := make(chan struct{})
		emit := func(method string, _ json.RawMessage) {
			if method == "turn/completed" {
				close(done)
			}
		}
		_, _, err := r.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: json.RawMessage(`{"thread_id":` + quote(tid) + `,"text":` + quote(prompt) + `}`)}, emit)
		if err != nil {
			t.Fatal(err)
		}
		<-done
	}
	runTurn("step-one")
	runTurn("step-two")

	r.mu.Lock()
	ch := r.chats[tid]
	ctxTokens := int64(0)
	if ch.usage != nil {
		ctxTokens = ch.usage.Last.TotalTokens
	}
	var goalTokens int64
	if ch.Goal != nil {
		goalTokens = ch.Goal.TokensUsed
	}
	msgs := cloneMessages(ch.messages)
	r.mu.Unlock()
	if ctxTokens != 500 {
		t.Fatalf("context window meter must stay 500 from usage_update, got %d", ctxTokens)
	}
	if goalTokens != 1570 {
		t.Fatalf("expected goal TokensUsed=900+670=1570 from prompt turnUsage, got %d", goalTokens)
	}
	if len(msgs) != 4 || msgs[1].NativeMessageID != "step-1" || msgs[3].NativeMessageID != "step-2" {
		t.Fatalf("expected NativeMessageID step-1 & step-2, got %+v", msgs)
	}

	// Per-turn fork at step-1 trims history to step-1 and uses native session/fork without ForkContext.
	forkRes, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/fork",
		Params: json.RawMessage(`{"thread_id":` + quote(tid) + `,"workspace":` + quote(ws) + `,"message_id":"step-1"}`),
	}, nil)
	if err != nil {
		t.Fatalf("per-turn fork failed: %v", err)
	}
	forkID := forkRes.(map[string]any)["thread"].(map[string]any)["id"].(string)
	r.mu.Lock()
	fc := r.chats[forkID]
	r.mu.Unlock()
	if fc.Native != "fork-step-1" || fc.ForkContext != "" || len(fc.messages) != 2 || fc.messages[1].NativeMessageID != "step-1" {
		t.Fatalf("unexpected native per-turn fork state: native=%q ctx=%q msgs=%+v", fc.Native, fc.ForkContext, fc.messages)
	}

	// Client-side invalid character message_id rejects early without retiring the ACP client.
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/fork",
		Params: json.RawMessage(`{"thread_id":` + quote(tid) + `,"workspace":` + quote(ws) + `,"message_id":"bad/step"}`),
	}, nil); err == nil || !strings.Contains(err.Error(), "invalid fork message_id") {
		t.Fatalf("expected invalid fork message_id error, got %v", err)
	}
	r.mu.Lock()
	stillLoaded := r.chats[tid].loaded
	r.mu.Unlock()
	if !stillLoaded {
		t.Fatal("source session lost loaded state after invalid fork message_id")
	}

	// Bad message_id rejects without retiring source chat's ACP client.
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/fork",
		Params: json.RawMessage(`{"thread_id":` + quote(tid) + `,"workspace":` + quote(ws) + `,"message_id":"bad-step"}`),
	}, nil); err == nil {
		t.Fatal("expected invalid message_id to fail")
	}
	r.mu.Lock()
	stillLoaded = r.chats[tid].loaded
	r.mu.Unlock()
	if !stillLoaded {
		t.Fatal("source session lost loaded state after invalid fork target")
	}

	// Archive and Delete trigger native session/close.
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/archive",
		Params: json.RawMessage(`{"thread_id":` + quote(forkID) + `,"workspace":` + quote(ws) + `}`),
	}, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/delete",
		Params: json.RawMessage(`{"thread_id":` + quote(tid) + `,"workspace":` + quote(ws) + `,"confirm":true}`),
	}, nil); err != nil {
		t.Fatal(err)
	}
	rpcRaw, _ := os.ReadFile(logPath)
	if strings.Count(string(rpcRaw), `"method": "session/close"`) != 2 {
		t.Fatalf("expected 2 session/close calls on archive+delete, got log:\n%s", rpcRaw)
	}
}

func TestIdleReapWorkspaceAndDiscoveryClients(t *testing.T) {
	root, bin, state, fixture, trace := discoveryFixture(t)
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native-1", CWD: root, Title: "One"}}}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := New(ctx, bin, root, state)
	defer r.Close()
	r.SetIdleClientTTL(80 * time.Millisecond)
	r.SetDiscoveryClientIdleTTL(80 * time.Millisecond)

	// Test 1: standalone discoveryClient is reaped automatically after idle TTL
	// and transparently respawns on the next discovery scan.
	if err := r.DiscoverThreads(ctx, root, false); err != nil {
		t.Fatalf("initial DiscoverThreads: %v", err)
	}
	if got := strings.Count(trace(), "initialize\n"); got != 1 {
		t.Fatalf("expected 1 initialize after initial discovery, got %d", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	reapedDiscovery := false
	for time.Now().Before(deadline) {
		r.discoveryLock <- struct{}{}
		nilClient := r.discoveryClient == nil
		<-r.discoveryLock
		if nilClient {
			reapedDiscovery = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !reapedDiscovery {
		t.Fatal("expected standalone discoveryClient to be reaped after idle TTL")
	}
	r.mu.Lock()
	r.discoveryAt = nil
	r.mu.Unlock()
	if err := r.DiscoverThreads(ctx, root, false); err != nil {
		t.Fatalf("respawn DiscoverThreads: %v", err)
	}
	if got := strings.Count(trace(), "initialize\n"); got != 2 {
		t.Fatalf("expected 2 initialize calls after discovery respawn, got %d", got)
	}

	// Test 2: workspace client idle-reap respects busy chats, resets loaded state,
	// and transparently respawns on next access.
	c1, err := r.client(root)
	if err != nil {
		t.Fatalf("r.client: %v", err)
	}
	r.mu.Lock()
	r.chats["agy:busy"] = &chat{record: record{ID: "agy:busy", Native: "n1", Workspace: root}, loaded: true, active: "turn-1"}
	r.clientLastUsed[root] = time.Now().Add(-time.Second)
	r.mu.Unlock()
	if reaped := r.ReapIdleClientsNow(); reaped != 0 {
		t.Fatalf("expected busy workspace NOT to be reaped, reaped=%d", reaped)
	}

	r.mu.Lock()
	r.chats["agy:busy"].active = ""
	r.clientLastUsed[root] = time.Now().Add(-time.Second)
	r.mu.Unlock()
	if reaped := r.ReapIdleClientsNow(); reaped != 1 {
		t.Fatalf("expected idle workspace client to be reaped, reaped=%d", reaped)
	}
	r.mu.Lock()
	stillPresent := r.clients[root] != nil
	stillLoaded := r.chats["agy:busy"].loaded
	r.mu.Unlock()
	if stillPresent {
		t.Fatal("expected r.clients[root] cleared after idle reap")
	}
	if stillLoaded {
		t.Fatal("expected chat.loaded cleared after idle reap")
	}

	c2, err := r.client(root)
	if err != nil {
		t.Fatalf("respawn r.client: %v", err)
	}
	if c2 == c1 {
		t.Fatal("expected a fresh acp.Client after idle reap")
	}
}

func mustJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
