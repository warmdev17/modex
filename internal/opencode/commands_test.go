//go:build !windows

package opencode

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
)

func TestParseLeadingSlash(t *testing.T) {
	valid := []struct {
		in    string
		token string
		args  string
	}{
		{"/review HEAD~1", "review", "HEAD~1"},
		{"/goal", "goal", ""},
		{"/goal   clear  ", "goal", "clear"},
		{"/gitnexus-cli check\nmultiline", "gitnexus-cli", "check\nmultiline"},
		{"/init", "init", ""},
	}
	for _, tc := range valid {
		tok, args, ok := parseLeadingSlash(tc.in)
		if !ok || tok != tc.token || args != tc.args {
			t.Fatalf("parseLeadingSlash(%q) = (%q, %q, %v), want (%q, %q, true)", tc.in, tok, args, ok, tc.token, tc.args)
		}
	}
	invalid := []string{
		"",
		"/",
		"/ ",
		" /review",
		"please /review",
		"/etc/hosts",
		"/home/user/file.go check",
		"/bad\x00cmd",
		"/" + strings.Repeat("a", 129),
	}
	for _, in := range invalid {
		if tok, args, ok := parseLeadingSlash(in); ok {
			t.Fatalf("parseLeadingSlash(%q) unexpectedly matched (%q, %q)", in, tok, args)
		}
	}
}

func TestProjectCommandsCatalogBoundsAndPrecedence(t *testing.T) {
	cmds := []nativeCommand{
		{Name: "review", Description: "review changes"},
		{Name: "/goal", Description: "keep working\x00\x07 until done"},
		{Name: "ns/cmd", Description: "internal slash rejected"},
		{Name: "bad name", Description: "spaces rejected"},
		{Name: "", Description: "empty rejected"},
	}
	skills := []nativeSkill{
		{ID: "review", Name: "Duplicate Review", Description: "must lose to command", Path: "/ws/review/SKILL.md"},
		{ID: "opencode", Name: "OpenCode", Description: "Built-in docs", Path: "skill://opencode/SKILL.md"},
		{ID: "custom-skill", Name: "Custom Skill Title", Description: "", Path: "/ws/.agents/skills/custom/SKILL.md"},
		{ID: "invalid\tid", Name: "Bad", Description: "rejected", Path: "/ws/bad/SKILL.md"},
	}
	entries, avail := projectCommandsCatalog(cmds, true, skills, true)
	if !avail {
		t.Fatal("expected available=true")
	}
	if len(entries) != 4 {
		t.Fatalf("expected 4 projected entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].Name != "review" || entries[0].Kind != "command" || entries[0].Description != "review changes" {
		t.Fatalf("command precedence broken: %+v", entries[0])
	}
	if entries[1].Name != "goal" || strings.Contains(entries[1].Description, "\x00") || entries[1].Description != "keep working until done" {
		t.Fatalf("goal sanitization failed: %+v", entries[1])
	}
	if entries[2].Name != "opencode" || entries[2].Kind != "skill" || !entries[2].Builtin {
		t.Fatalf("builtin skill projection failed: %+v", entries[2])
	}
	if entries[3].Name != "custom-skill" || entries[3].Kind != "skill" || entries[3].Builtin || entries[3].Description != "Custom Skill Title" {
		t.Fatalf("custom skill fallback description failed: %+v", entries[3])
	}

	// Both unavailable -> available=false, empty non-nil slice.
	none, avail := projectCommandsCatalog(nil, false, nil, false)
	if avail || len(none) != 0 {
		t.Fatalf("expected unavailable empty catalog, got avail=%v len=%d", avail, len(none))
	}

	// Byte & count caps.
	huge := make([]nativeSkill, 0, 600)
	for i := 0; i < 600; i++ {
		huge = append(huge, nativeSkill{
			ID:          "skill-" + strings.Repeat("x", 10) + "-" + string(rune('a'+(i%26))) + "-" + string(rune('0'+(i/26)%10)) + string(rune('0'+i%10)),
			Description: strings.Repeat("d", 1000),
		})
	}
	capped, avail := projectCommandsCatalog(nil, false, huge, true)
	raw, _ := json.Marshal(capped)
	if !avail || len(capped) == 0 || len(capped) > maxCommandsCatalog || len(raw) > maxCommandCatalogBytes {
		t.Fatalf("catalog bounds violated: avail=%v count=%d bytes=%d", avail, len(capped), len(raw))
	}
}

func TestClientCommandsSkillsColdStartCacheInvalidationAndExecution(t *testing.T) {
	var cmdHits atomic.Int32
	var skillHits atomic.Int32
	var commandMode atomic.Int32 // 0=inbox SSE, 1=instant 204, 2=busy slow, 3=exec error, 4=raw 500
	var lastPromptBody map[string]any
	var lastCommandBody map[string]any

	var synth *Synthesizer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/command":
			n := cmdHits.Add(1)
			if n == 1 {
				jsonResponse(w, http.StatusOK, `{"data":[]}`)
				return
			}
			jsonResponse(w, http.StatusOK, `{"data":[{"name":"goal","description":"goal cmd"},{"name":"review","description":"review cmd"}]}`)
		case "/api/skill":
			n := skillHits.Add(1)
			if n == 1 {
				jsonResponse(w, http.StatusOK, `{"data":[]}`)
				return
			}
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"opencode","name":"OpenCode","description":"docs","path":"skill://opencode/SKILL.md","content":"HUGE BODY IGNORED"}]}`)
		case "/api/session/ses_1/message":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"msg_before","type":"user","text":"old"}]}`)
		case "/api/session/ses_1":
			if commandMode.Load() == 2 {
				jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_1","time":{"busy":2000},"location":{"directory":"/work"}}}`)
				return
			}
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_1","location":{"directory":"/work"}}}`)
		case "/api/session/ses_1/command":
			_ = json.NewDecoder(r.Body).Decode(&lastCommandBody)
			switch commandMode.Load() {
			case 0:
				w.WriteHeader(http.StatusNoContent)
				go func() {
					time.Sleep(5 * time.Millisecond)
					synth.Handle("session.inbox.enqueued", json.RawMessage(`{"sessionID":"ses_1","inboxID":"msg_cmd_real"}`))
				}()
			case 1, 2:
				w.WriteHeader(http.StatusNoContent)
			case 3:
				jsonResponse(w, http.StatusInternalServerError, `{"_tag":"CommandExecutionError","command":"goal","message":"No goal is set."}`)
			case 4:
				jsonResponse(w, http.StatusInternalServerError, `{"error":"SECRET_UPSTREAM_TOKEN_123"}`)
			}
		case "/api/session/ses_1/prompt":
			_ = json.NewDecoder(r.Body).Decode(&lastPromptBody)
			jsonResponse(w, http.StatusOK, `{"data":{"id":"msg_skill_1","type":"user"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	collector := &eventCollector{}
	synth = NewSynthesizer("/work", collector.emit)
	client := NewClient(server.URL, server.Client(), "/work")
	client.commandColdDelay = 5 * time.Millisecond
	client.commandWait = 40 * time.Millisecond
	client.commandPoll = 10 * time.Millisecond
	client.SetInboxWaiter(synth.WaitInbox)
	stream := NewStream(client, synth)

	// Cold-start retry succeeds on Attempt 2.
	cmds, err := client.ListCommands(context.Background())
	if err != nil || len(cmds) != 2 {
		t.Fatalf("cold-start ListCommands failed: err=%v cmds=%+v", err, cmds)
	}
	skills, err := client.ListSkills(context.Background())
	if err != nil || len(skills) != 1 || skills[0].ID != "opencode" {
		t.Fatalf("cold-start ListSkills failed: err=%v skills=%+v", err, skills)
	}

	// Cache hit avoids redundant HTTP calls until SSE command.updated / skill.updated invalidates it.
	hitsBefore := cmdHits.Load()
	if _, err := client.ListCommandsCached(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if cmdHits.Load() != hitsBefore {
		t.Fatalf("expected cached ListCommands hit, got extra HTTP calls")
	}
	stream.dispatch(`{"id":"evt_cmd_upd","type":"command.updated","location":{"directory":"/work"},"data":{}}`)
	if _, err := client.ListCommandsCached(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if cmdHits.Load() != hitsBefore+1 {
		t.Fatalf("expected SSE command.updated to invalidate cache")
	}

	// Mode 0: /command correlated instantly via SSE session.inbox.enqueued.
	commandMode.Store(0)
	res, err := client.runCommand(context.Background(), "ses_1", "review", "HEAD~1", nil, nil, "", "")
	if err != nil || res.TurnID != "msg_cmd_real" || res.Status != "inProgress" {
		t.Fatalf("SSE correlated command failed: res=%+v err=%v", res, err)
	}
	if lastCommandBody["name"] != "review" || lastCommandBody["text"] != "HEAD~1" {
		t.Fatalf("unexpected /command payload: %+v", lastCommandBody)
	}

	// Mode 1: Synchronous non-turn command (/goal clear) returns status=completed.
	commandMode.Store(1)
	res, err = client.runCommand(context.Background(), "ses_1", "goal", "clear", nil, nil, "", "")
	if err != nil || res.Status != "completed" || !strings.HasPrefix(res.TurnID, "oc-cmd:") {
		t.Fatalf("instant command failed: res=%+v err=%v", res, err)
	}

	// Mode 2: Slow busy command returns oc-cmd anchor + anchorBeforeId, and Synthesizer reconciles cleanly.
	commandMode.Store(2)
	res, err = client.runCommand(context.Background(), "ses_1", "goal", "ship", nil, nil, "", "")
	if err != nil || res.Status != "inProgress" || !strings.HasPrefix(res.TurnID, "oc-cmd:") || res.AnchorBeforeID != "msg_before" {
		t.Fatalf("slow busy command failed: res=%+v err=%v", res, err)
	}
	synth.StartTurnWithAnchor("ses_1", res.TurnID, "/work", res.AnchorBeforeID)
	synth.Reconcile(session{ID: "ses_1"}, []message{
		{ID: "msg_before", Type: "user", Text: "old"},
		{ID: "msg_after", Type: "user", Text: "expanded goal"},
		{ID: "msg_asst", Type: "assistant", Content: []part{{Type: "text", Text: "working on goal"}}},
		{ID: "msg_idle", Type: "idle", Outcome: "succeeded"},
	})
	if _, active := synth.ActiveTurn("ses_1"); active {
		t.Fatalf("expected anchorBeforeID reconciliation to finish oc-cmd turn")
	}

	// Mode 3: CommandExecutionError returns sanitized opencode_command_rejected error.
	commandMode.Store(3)
	if _, err := client.runCommand(context.Background(), "ses_1", "goal", "clear", nil, nil, "", ""); err == nil || err.Error() != "opencode_command_rejected: No goal is set." {
		t.Fatalf("expected safe command error, got %v", err)
	}

	// Mode 4: Arbitrary 500 never echoes upstream secrets.
	commandMode.Store(4)
	if _, err := client.runCommand(context.Background(), "ses_1", "goal", "clear", nil, nil, "", ""); err == nil || strings.Contains(err.Error(), "SECRET_UPSTREAM_TOKEN_123") {
		t.Fatalf("upstream 500 body leaked: %v", err)
	}

	// Skill prompt sends PromptInput.skills attachment.
	if _, err := client.prompt(context.Background(), "ses_1", "explain config", nil, []string{"opencode"}, nil, "", ""); err != nil {
		t.Fatalf("skill prompt failed: %v", err)
	}
	rawSkills, _ := lastPromptBody["skills"].([]any)
	if len(rawSkills) != 1 || rawSkills[0].(map[string]any)["id"] != "opencode" {
		t.Fatalf("expected PromptInput.skills=[{id:opencode}], got %+v", lastPromptBody)
	}
}

func TestRouterThreadsCommandsAndSlashTurnDispatch(t *testing.T) {
	ws := canonicalTestDir(t)
	regDir := t.TempDir()
	if err := os.Chmod(regDir, 0700); err != nil {
		t.Fatal(err)
	}
	registry, err := openRegistry(regDir)
	if err != nil {
		t.Fatal(err)
	}
	chat, err := registry.add("ses_1", ws, "proj1", false)
	if err != nil {
		t.Fatal(err)
	}

	var commandCalls []map[string]any
	var promptCalls []map[string]any
	var cmdInbox string

	var synth *Synthesizer
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session/ses_1":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_1","location":{"directory":"`+ws+`"}}}`)
		case "/api/session/ses_1/message":
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		case "/api/session/ses_1/permission", "/api/session/ses_1/form":
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		case "/api/command":
			jsonResponse(w, http.StatusOK, `{"data":[{"name":"goal","description":"keep working"},{"name":"review","description":"review changes"}]}`)
		case "/api/skill":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"opencode","name":"OpenCode","description":"docs","path":"skill://opencode/SKILL.md"}]}`)
		case "/api/session/ses_1/command":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			commandCalls = append(commandCalls, body)
			w.WriteHeader(http.StatusNoContent)
			if cmdInbox != "" {
				id := cmdInbox
				go func() {
					time.Sleep(5 * time.Millisecond)
					synth.Handle("session.inbox.enqueued", json.RawMessage(`{"sessionID":"ses_1","inboxID":"`+id+`"}`))
				}()
			}
		case "/api/session/ses_1/prompt":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			promptCalls = append(promptCalls, body)
			jsonResponse(w, http.StatusOK, `{"data":{"id":"msg_p1","type":"user"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	var emitted []struct {
		method string
		params map[string]any
	}
	var router *Router
	emit := func(method string, raw json.RawMessage) {
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		emitted = append(emitted, struct {
			method string
			params map[string]any
		}{method, m})
	}
	client := NewClient(server.URL, server.Client(), ws)
	client.commandColdDelay = 5 * time.Millisecond
	client.commandWait = 35 * time.Millisecond
	client.commandPoll = 10 * time.Millisecond
	synth = NewSynthesizer(ws, func(method string, raw json.RawMessage) { router.emitEvent(ws, method, raw) })
	client.SetInboxWaiter(synth.WaitInbox)
	decisions := NewDecisions(ws, func(method string, raw json.RawMessage) { router.emitEvent(ws, method, raw) }, synth.TurnID, nil)
	router = &Router{
		cwd:      ws,
		registry: registry,
		workspaces: map[string]*managedWorkspace{
			ws: {client: client, synth: synth, decisions: decisions},
		},
	}
	router.setEmit(emit)

	// 1. threads/commands returns rewritten thread_id + commands + skills, rejects unknown params and oc-sub:.
	cmdParams, _ := json.Marshal(map[string]any{"thread_id": chat.ID, "workspace": ws})
	raw, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/commands", Params: cmdParams}, emit)
	if !handled || err != nil {
		t.Fatalf("threads/commands failed: handled=%v err=%v", handled, err)
	}
	res := raw.(map[string]any)
	if res["thread_id"] != chat.ID || res["available"] != true || len(res["commands"].([]commandEntry)) != 3 {
		t.Fatalf("unexpected threads/commands response: %+v", res)
	}
	badParams, _ := json.Marshal(map[string]any{"thread_id": chat.ID, "workspace": ws, "extra": true})
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/commands", Params: badParams}, emit); !handled || err == nil {
		t.Fatalf("unknown param should fail: handled=%v err=%v", handled, err)
	}
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/commands", Params: json.RawMessage(`{"thread_id":"oc-sub:ses_child"}`)}, emit); !handled || err == nil {
		t.Fatalf("oc-sub threads/commands must be read-only rejected")
	}

	// 2. Instant command (/goal clear) emits turn/started -> user -> ack -> turn/completed and leaves synth idle.
	emitted = nil
	cmdInbox = ""
	pClear, _ := json.Marshal(map[string]any{"thread_id": chat.ID, "workspace": ws, "text": "/goal clear"})
	turnRaw, handled, err := router.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: pClear}, emit)
	if !handled || err != nil {
		t.Fatalf("instant /goal clear failed: handled=%v err=%v", handled, err)
	}
	if turnRaw.(map[string]any)["turn"].(map[string]any)["status"] != "completed" {
		t.Fatalf("expected status=completed for instant command, got %+v", turnRaw)
	}
	if _, active := synth.ActiveTurn("ses_1"); active {
		t.Fatalf("instant command must not leave synth turn active")
	}
	if len(emitted) != 4 || emitted[0].method != "turn/started" || emitted[3].method != "turn/completed" {
		t.Fatalf("unexpected event sequence for instant command: %+v", emitted)
	}

	// 3. Turn-starting command (/review HEAD) starts real synth turn, then turn/steer (/goal pause) keeps turn active!
	emitted = nil
	cmdInbox = "msg_review_1"
	pRev, _ := json.Marshal(map[string]any{"thread_id": chat.ID, "workspace": ws, "text": "/review HEAD"})
	turnRaw, handled, err = router.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: pRev}, emit)
	if !handled || err != nil {
		t.Fatalf("/review failed: handled=%v err=%v", handled, err)
	}
	activeTurn, active := synth.ActiveTurn("ses_1")
	if !active || activeTurn != "msg_review_1" {
		t.Fatalf("expected active turn msg_review_1, got active=%v id=%q", active, activeTurn)
	}
	emitted = nil
	cmdInbox = ""
	pSteer, _ := json.Marshal(map[string]any{"thread_id": chat.ID, "workspace": ws, "turn_id": "msg_review_1", "text": "/goal pause"})
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "turn/steer", Params: pSteer}, emit); !handled || err != nil {
		t.Fatalf("turn/steer /goal pause failed: handled=%v err=%v", handled, err)
	}
	for _, ev := range emitted {
		if ev.method == "turn/started" || ev.method == "turn/completed" {
			t.Fatalf("turn/steer instant command must not emit turn lifecycle events: %+v", emitted)
		}
	}
	// Finish active turn so we can test skill & plain slash prompts.
	synth.Reconcile(session{ID: "ses_1"}, []message{{ID: "msg_review_1", Type: "user"}, {ID: "msg_done", Type: "idle", Outcome: "succeeded"}})

	// 4. Skill prompt (/opencode explain config) routes to POST /prompt with PromptInput.skills.
	promptCalls = nil
	pSkill, _ := json.Marshal(map[string]any{"thread_id": chat.ID, "workspace": ws, "text": "/opencode explain config"})
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: pSkill}, emit); !handled || err != nil {
		t.Fatalf("skill turn/start failed: handled=%v err=%v", handled, err)
	}
	if len(promptCalls) != 1 || promptCalls[0]["text"] != "explain config" || len(promptCalls[0]["skills"].([]any)) != 1 {
		t.Fatalf("expected skill prompt dispatch, got %+v", promptCalls)
	}
	synth.Reconcile(session{ID: "ses_1"}, []message{{ID: "msg_p1", Type: "user"}, {ID: "msg_done2", Type: "idle", Outcome: "succeeded"}})

	// 5. Unix path (/etc/hosts) bypasses /command and sends raw text to POST /prompt.
	promptCalls = nil
	cmdsBefore := len(commandCalls)
	pPath, _ := json.Marshal(map[string]any{"thread_id": chat.ID, "workspace": ws, "text": "/etc/hosts check this"})
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: pPath}, emit); !handled || err != nil {
		t.Fatalf("path prompt failed: handled=%v err=%v", handled, err)
	}
	if len(commandCalls) != cmdsBefore || len(promptCalls) != 1 || promptCalls[0]["text"] != "/etc/hosts check this" {
		t.Fatalf("path prompt misrouted: cmds=%d prompts=%+v", len(commandCalls)-cmdsBefore, promptCalls)
	}
}

func TestRunCommandRegressionCasesAndPagination(t *testing.T) {
	// 1. /goal creating type="synthetic" message without SSE is correlated as inProgress.
	var syntheticPosted atomic.Bool
	var failBefore atomic.Bool
	var busyOnly atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session/ses_1/message":
			if failBefore.Load() {
				http.Error(w, "db error", http.StatusServiceUnavailable)
				return
			}
			if syntheticPosted.Load() {
				jsonResponse(w, http.StatusOK, `{"data":[{"id":"msg_syn_1","type":"synthetic","text":"goal objective"},{"id":"msg_old","type":"user","text":"old"}]}`)
				return
			}
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"msg_old","type":"user","text":"old"}]}`)
		case "/api/session/ses_1":
			if busyOnly.Load() {
				jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_1","time":{"busy":5000},"location":{"directory":"/work"}}}`)
				return
			}
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_1","location":{"directory":"/work"}}}`)
		case "/api/session/ses_1/command":
			w.WriteHeader(http.StatusNoContent)
			if !busyOnly.Load() {
				syntheticPosted.Store(true)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, server.Client(), "/work")
	client.commandWait = 35 * time.Millisecond
	client.commandPoll = 10 * time.Millisecond

	// Finding 1: synthetic message from /goal is detected in checkOnce().
	res, err := client.runCommand(context.Background(), "ses_1", "goal", "finish tests", nil, nil, "", "")
	if err != nil || res.TurnID != "msg_syn_1" || res.UserMessageID != "msg_syn_1" || res.Status != "inProgress" {
		t.Fatalf("synthetic /goal correlation failed: res=%+v err=%v", res, err)
	}

	// Finding 2: ListMessages failure before /command fails fast without posting /command.
	failBefore.Store(true)
	if _, err := client.runCommand(context.Background(), "ses_1", "goal", "clear", nil, nil, "", ""); err == nil {
		t.Fatal("expected fail-fast error when pre-command ListMessages fails")
	}
	failBefore.Store(false)
	syntheticPosted.Store(false)

	// Finding 3: turn/steer on a busy session keeps UserMessageID distinct from expectedTurn.
	busyOnly.Store(true)
	res, err = client.runCommand(context.Background(), "ses_1", "goal", "pause", nil, nil, "", "turn_orig_1")
	if err != nil || res.TurnID != "turn_orig_1" || res.UserMessageID == "" || res.UserMessageID == "turn_orig_1" {
		t.Fatalf("turn/steer UserMessageID collided with expectedTurn: res=%+v err=%v", res, err)
	}

	// Finding 4: empty-session oc-cmd: paginates across >20 messages in Stream.reconcile.
	pageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session/ses_empty":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_empty","location":{"directory":"/work"}}}`)
		case "/api/session/ses_empty/message":
			if r.URL.Query().Get("cursor") == "" {
				jsonResponse(w, http.StatusOK, `{"data":[{"id":"m_idle","type":"idle","outcome":"succeeded"},{"id":"m_late","type":"assistant","content":[{"type":"text","text":"late"}]}],"cursor":{"next":"p2"}}`)
				return
			}
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"m_early","type":"assistant","content":[{"type":"text","text":"early"}]},{"id":"m_user","type":"user","text":"start"}],"cursor":{"next":null}}`)
		default:
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		}
	}))
	defer pageServer.Close()
	collector := &eventCollector{}
	synth := NewSynthesizer("/work", collector.emit)
	synth.StartTurnWithAnchor("ses_empty", "oc-cmd:deadbeef", "/work", "")
	pClient := NewClient(pageServer.URL, pageServer.Client(), "/work")
	pStream := NewStream(pClient, synth)
	pStream.ScopedPoll = true
	pStream.reconcile(context.Background(), "ses_empty", false)
	if _, active := synth.ActiveTurn("ses_empty"); active {
		t.Fatal("empty-session oc-cmd turn did not complete across paginated Stream.reconcile")
	}
	sawEarly := false
	for _, ev := range collector.snapshot() {
		if strings.Contains(string(ev.params), `"early"`) {
			sawEarly = true
		}
	}
	if !sawEarly {
		t.Fatalf("empty-session oc-cmd pagination dropped page-2 early message: %+v", collector.snapshot())
	}

	// Finding 5: transiently busy oc-cmd with no new message settles once idle past grace window.
	synth.StartTurnWithAnchor("ses_ghost", "oc-cmd:ghost", "/work", "msg_old")
	synth.mu.Lock()
	synth.turns["ses_ghost"].startedAt = time.Now().Add(-5 * time.Second)
	synth.mu.Unlock()
	synth.Reconcile(session{ID: "ses_ghost"}, []message{{ID: "msg_old", Type: "user", Text: "old"}})
	if _, active := synth.ActiveTurn("ses_ghost"); active {
		t.Fatal("transiently busy oc-cmd without new message stayed stuck active")
	}

	// Finding 6: generation counter prevents stale in-flight ListCommands from caching over SSE invalidation.
	inFlight := make(chan struct{})
	release := make(chan struct{})
	var genHits atomic.Int32
	genServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := genHits.Add(1)
		if n == 1 {
			close(inFlight)
			<-release
			jsonResponse(w, http.StatusOK, `{"data":[{"name":"stale","description":"old"}]}`)
			return
		}
		jsonResponse(w, http.StatusOK, `{"data":[{"name":"fresh","description":"new"}]}`)
	}))
	defer genServer.Close()
	gClient := NewClient(genServer.URL, genServer.Client(), "/work")
	gClient.commandColdDelay = 5 * time.Millisecond
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = gClient.ListCommandsCached(context.Background(), false)
	}()
	<-inFlight
	gClient.InvalidateCommandCatalog()
	close(release)
	<-done
	got, err := gClient.ListCommandsCached(context.Background(), false)
	if err != nil || len(got) != 1 || got[0].Name != "fresh" {
		t.Fatalf("stale response overwrote cache after SSE invalidation: got=%+v err=%v", got, err)
	}
}
