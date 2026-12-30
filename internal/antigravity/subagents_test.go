package antigravity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/bridge"
)

func writeTranscriptFixture(t *testing.T, brainDir, convID string, lines []string) string {
	t.Helper()
	p := filepath.Join(brainDir, convID, ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestScanParentSubagentsMatchesParallelByPromptAndTracksReply(t *testing.T) {
	brain := t.TempDir()
	parentID := "11111111-1111-4111-8111-111111111111"
	childA := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	childB := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"

	writeTranscriptFixture(t, brain, childA, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T08:00:00Z sender=` + parentID + ` priority=MESSAGE_PRIORITY_HIGH content=Audit backend routes\n</SYSTEM_MESSAGE>"}`,
	})
	writeTranscriptFixture(t, brain, childB, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T08:00:00Z sender=` + parentID + ` priority=MESSAGE_PRIORITY_HIGH content=Audit android views\n</SYSTEM_MESSAGE>"}`,
	})
	writeTranscriptFixture(t, brain, parentID, []string{
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Backend Auditor\"","Prompt":"\"Audit backend routes\""}},{"name":"invoke_subagent","args":{"Role":"\"Android Auditor\"","Prompt":"\"Audit android views\""}}]}`,
		// Deliberately out of order: childB created before childA.
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + childB + `\"\n}"}`,
		`{"step_index":3,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\n  \"conversationId\": \"` + childA + `\"\n}"}`,
		`{"step_index":4,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T08:00:10Z sender=` + childB + ` priority=MESSAGE_PRIORITY_HIGH content=Android ok\n</SYSTEM_MESSAGE>"}`,
	})

	subs, dir := scanParentSubagents([]string{brain}, parentID)
	if dir != brain || len(subs) != 2 {
		t.Fatalf("got dir=%q subs=%+v", dir, subs)
	}
	if subs[0].Native != childB || subs[0].Role != "Android Auditor" || !subs[0].ParentReplied {
		t.Fatalf("subs[0] = %+v, want Android Auditor replied", subs[0])
	}
	if subs[1].Native != childA || subs[1].Role != "Backend Auditor" || subs[1].ParentReplied {
		t.Fatalf("subs[1] = %+v, want Backend Auditor unreplied", subs[1])
	}
}

func TestReadSubagentTranscriptParsesPromptThinkingToolsAndSendMessage(t *testing.T) {
	brain := t.TempDir()
	childID := "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	writeTranscriptFixture(t, brain, childID, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"The following is a <SYSTEM_MESSAGE> not actually sent by the user.\n\n<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T08:00:00Z sender=11111111-1111-4111-8111-111111111111 priority=MESSAGE_PRIORITY_HIGH content=Check repo status\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","thinking":"Need to inspect files and git status.","tool_calls":[{"name":"read_file","args":{"Path":"\"/work/README.md\""}},{"name":"run_command","args":{"CommandLine":"\"git status -sb\""}},{"name":"search_web","args":{"query":"\"modex acp\""}},{"name":"edit_file","args":{"Path":"\"/work/main.go\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created At: 2026-12-01T15:00:00+07:00\nCompleted At: 2026-12-01T15:00:01+07:00\nShowing lines 1-10"}`,
		`{"step_index":3,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created At: 2026-12-01T15:00:00+07:00\nCompleted At: 2026-12-01T15:00:01+07:00\n## main"}`,
		`{"step_index":4,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created At: 2026-12-01T15:00:00+07:00\nCompleted At: 2026-12-01T15:00:01+07:00\nResults"}`,
		`{"step_index":5,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created At: 2026-12-01T15:00:00+07:00\nCompleted At: 2026-12-01T15:00:01+07:00\nEdited"}`,
		`{"step_index":6,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"send_message","args":{"Message":"\"All clean on main.\"","Recipient":"\"11111111-1111-4111-8111-111111111111\""}}]}`,
		`{"step_index":7,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Message sent."}`,
		`{"step_index":8,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"Reported back to parent."}`,
	})

	msgs, status, active := readSubagentTranscript(brain, childID, true, false)
	if status != "completed" || active {
		t.Fatalf("status=%q active=%v, want completed/false", status, active)
	}
	roles := make([]string, len(msgs))
	for i, m := range msgs {
		roles[i] = m.Role
	}
	wantRoles := []string{"user", "reasoning", "command", "command", "web", "file_change", "assistant", "assistant"}
	if strings.Join(roles, ",") != strings.Join(wantRoles, ",") {
		t.Fatalf("roles=%v, want %v", roles, wantRoles)
	}
	if msgs[0].Text != "Check repo status" {
		t.Fatalf("user prompt = %q", msgs[0].Text)
	}
	if msgs[2].Activity == nil || len(msgs[2].Activity.CommandActions) != 1 || msgs[2].Activity.CommandActions[0].Type != "read" {
		t.Fatalf("read_file action = %+v", msgs[2].Activity)
	}
	if msgs[3].Command != "git status -sb" || msgs[3].Text != "## main" {
		t.Fatalf("run_command = %+v", msgs[3])
	}
	if msgs[4].Activity == nil || msgs[4].Activity.Query != "modex acp" {
		t.Fatalf("web activity = %+v", msgs[4].Activity)
	}
	if msgs[5].Activity == nil || len(msgs[5].Activity.Changes) != 1 || msgs[5].Activity.Changes[0].Path != "/work/main.go" {
		t.Fatalf("file_change = %+v", msgs[5].Activity)
	}
	if msgs[6].Text != "All clean on main." {
		t.Fatalf("send_message text = %q", msgs[6].Text)
	}
}

func subagentTestParams(t *testing.T, v map[string]any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSubagentReadValidatesWorkspaceRegistrationAndPagination(t *testing.T) {
	root, other, brain, state := canonicalTestDir(t), canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "22222222-2222-4222-8222-222222222222"
	childNative := "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Researcher\"","Prompt":"\"Investigate\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
		`{"step_index":3,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T08:00:05Z sender=` + childNative + ` priority=MESSAGE_PRIORITY_HIGH content=Done\n</SYSTEM_MESSAGE>"}`,
	})
	writeTranscriptFixture(t, brain, childNative, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T08:00:00Z sender=` + parentNative + ` priority=MESSAGE_PRIORITY_HIGH content=Investigate\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","thinking":"Thinking...","content":"Done"}`,
	})

	r := New(context.Background(), "agy", root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	c := &chat{
		record: record{ID: "agy:parent", Native: parentNative, Workspace: root},
		loaded: true,
		messages: []message{
			{ID: "agy-call:abc:invocationCompleted", Role: "agent_activity", Activity: &invocationItem{
				ID: "agy-call:abc:invocationCompleted", Type: "agentActivity", Action: "completed",
				Targets: []invocationTarget{{ID: "agy-call:abc", Label: "Researcher", Status: "invocationCompleted"}},
			}},
		},
	}
	r.chats[c.ID] = c
	r.reconcileParentSubagents(c)

	subID := subagentPrefix + childNative
	if c.messages[0].Activity.Targets[0].ID != subID || c.messages[0].Activity.Targets[0].Status != "completed" {
		t.Fatalf("reconcile did not upgrade legacy placeholder: %+v", c.messages[0].Activity)
	}

	// Valid paginated read.
	res, handled, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/read",
		Params: subagentTestParams(t, map[string]any{"thread_id": subID, "workspace": root, "include_turns": true, "limit": 2}),
	}, nil)
	if !handled || err != nil {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	raw, _ := json.Marshal(res)
	var page struct {
		Thread     map[string]any `json:"thread"`
		Messages   []message      `json:"messages"`
		ActiveTurn bool           `json:"active_turn"`
		NextCursor *string        `json:"next_cursor"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	if page.Thread["id"] != subID || page.ActiveTurn || len(page.Messages) != 2 || page.NextCursor == nil || *page.NextCursor != "1" {
		t.Fatalf("unexpected page: %+v", page)
	}

	// Wrong workspace rejected.
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/read",
		Params: subagentTestParams(t, map[string]any{"thread_id": subID, "workspace": other, "include_turns": true}),
	}, nil); err == nil {
		t.Fatal("expected workspace mismatch rejection")
	}

	// Unregistered or traversal ID rejected.
	for _, bad := range []string{"agy-sub:../etc/passwd", "agy-sub:eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"} {
		if _, _, err := r.Handle(context.Background(), bridge.Command{
			Method: "threads/read",
			Params: subagentTestParams(t, map[string]any{"thread_id": bad, "workspace": root, "include_turns": true}),
		}, nil); err == nil {
			t.Fatalf("expected rejection for %q", bad)
		}
	}

	// Mutations rejected as read-only.
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "turn/start",
		Params: subagentTestParams(t, map[string]any{"thread_id": subID, "workspace": root, "text": "hi"}),
	}, nil); err == nil {
		t.Fatal("expected read-only rejection")
	}

	// Deleting parent invalidates child access.
	c.Deleted = true
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/read",
		Params: subagentTestParams(t, map[string]any{"thread_id": subID, "workspace": root, "include_turns": true}),
	}, nil); err == nil {
		t.Fatal("expected rejection after parent deletion")
	}
}

func TestLiveSubagentResolutionAndWatcherStreamsUntilCompletion(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "33333333-3333-4333-8333-333333333333"
	childNative := "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
	subID := subagentPrefix + childNative

	parentPath := writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","content":"<USER_REQUEST>run helper</USER_REQUEST>"}`,
	})
	childPath := writeTranscriptFixture(t, brain, childNative, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T08:00:00Z sender=` + parentNative + ` priority=MESSAGE_PRIORITY_HIGH content=Do work\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Created At: 2026-12-01T15:00:00+07:00\nRunning..."}`,
	})

	var mu sync.Mutex
	var events []string
	emit := func(method string, payload json.RawMessage) {
		mu.Lock()
		events = append(events, method+":"+string(payload))
		mu.Unlock()
	}

	r := New(context.Background(), "agy", root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	r.SetSubagentPollInterval(15 * time.Millisecond)

	c := &chat{
		record: record{ID: "agy:live", Native: parentNative, Workspace: root},
		loaded: true,
		active: "turn-1",
		emit:   emit,
	}
	r.chats[c.ID] = c

	// Step 1: ACP emits tool_call in_progress (deferred because parent transcript exists).
	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call", ToolCallID: "call-1", TurnID: "turn-1", Status: "in_progress", Subagent: true, Role: "Live Helper",
	})
	r.mu.Unlock()

	// Write subagent creation line to parent transcript before tool_call_update completed.
	parentLines := []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","content":"<USER_REQUEST>run helper</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Live Helper\"","Prompt":"\"Do work\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
	}
	if err := os.WriteFile(parentPath, []byte(strings.Join(parentLines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	// Step 2: ACP emits tool_call_update completed -> resolves real UUID and emits running.
	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call_update", ToolCallID: "call-1", TurnID: "turn-1", Status: "completed", Subagent: true, Role: "Live Helper",
	})
	r.mu.Unlock()

	waitFor := func(desc string, pred func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if pred() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("timed out waiting for %s; events=%v", desc, events)
	}

	hasEvent := func(substrs ...string) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, e := range events {
			ok := true
			for _, s := range substrs {
				if !strings.Contains(e, s) {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
		return false
	}

	waitFor("running parent activity", func() bool {
		return hasEvent("item/started:", `"threadId":"agy:live"`, `"id":"`+subID+`"`, `"status":"running"`)
	})
	waitFor("live child userMessage", func() bool {
		return hasEvent("item/completed:", `"threadId":"`+subID+`"`, `"type":"userMessage"`, "Do work")
	})

	// Step 3: Child finishes and replies.
	childDone := []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T08:00:00Z sender=` + parentNative + ` priority=MESSAGE_PRIORITY_HIGH content=Do work\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"All finished!"}`,
	}
	if err := os.WriteFile(childPath, []byte(strings.Join(childDone, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	waitFor("child final agentMessage", func() bool {
		return hasEvent("item/completed:", `"threadId":"`+subID+`"`, `"type":"agentMessage"`, "All finished!")
	})
	waitFor("child turn/completed", func() bool {
		return hasEvent("turn/completed:", `"threadId":"`+subID+`"`, `"status":"completed"`)
	})
	waitFor("parent completed activity with turnId", func() bool {
		return hasEvent("item/completed:", `"threadId":"agy:live"`, `"turnId":"turn-1"`, `"id":"`+subID+`"`, `"status":"completed"`)
	})
}

func TestReadSubagentTranscriptCoercesStaleRunningBeforeLaterPlanner(t *testing.T) {
	brain := t.TempDir()
	childID := "ffffffff-ffff-4fff-8fff-ffffffffffff"
	writeTranscriptFixture(t, brain, childID, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T08:00:00Z sender=11111111-1111-4111-8111-111111111111 priority=MESSAGE_PRIORITY_HIGH content=Inspect repo\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"read_file","args":{"Path":"\"/work/README.md\""}},{"name":"run_command","args":{"CommandLine":"\"git status\""}}]}`,
		// Real agy 1.5.19 leaves intermediate GENERIC tool results with status RUNNING even after later planner steps finish.
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Created At: 2026-12-01T15:00:00+07:00\nREADME contents"}`,
		`{"step_index":3,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Created At: 2026-12-01T15:00:00+07:00\n## main"}`,
		`{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"send_message","args":{"Message":"\"All inspected.\"","Recipient":"\"11111111-1111-4111-8111-111111111111\""}}]}`,
		`{"step_index":5,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Message sent."}`,
		`{"step_index":6,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"Done reporting."}`,
	})

	msgs, status, active := readSubagentTranscript(brain, childID, true, false)
	if status != "completed" || active {
		t.Fatalf("status=%q active=%v, want completed/false", status, active)
	}
	if len(msgs) < 3 {
		t.Fatalf("expected tool messages, got %+v", msgs)
	}
	if msgs[1].Status != "completed" || msgs[1].Activity == nil || msgs[1].Activity.Status != "completed" {
		t.Fatalf("read_file message status = %q (activity=%+v), want completed", msgs[1].Status, msgs[1].Activity)
	}
	if msgs[2].Status != "completed" {
		t.Fatalf("run_command message status = %q, want completed", msgs[2].Status)
	}
}

func TestReadSubagentTranscriptFollowUpSystemMessageMarksRunning(t *testing.T) {
	brain := t.TempDir()
	childID := "12121212-1212-4121-8121-121212121212"
	writeTranscriptFixture(t, brain, childID, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T08:00:00Z sender=11111111-1111-4111-8111-111111111111 priority=MESSAGE_PRIORITY_HIGH content=First task\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"First done."}`,
		`{"step_index":2,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T08:01:00Z sender=11111111-1111-4111-8111-111111111111 priority=MESSAGE_PRIORITY_HIGH content=Follow-up task\n</SYSTEM_MESSAGE>"}`,
	})

	_, status, active := readSubagentTranscript(brain, childID, true, false)
	if status != "running" || !active {
		t.Fatalf("status=%q active=%v, want running/true for fresh follow-up SYSTEM_MESSAGE", status, active)
	}
}

func TestReadSubagentTranscriptStaleAbandonedRunningNotActive(t *testing.T) {
	brain := t.TempDir()
	childID := "34343434-3434-4343-8343-343434343434"
	p := writeTranscriptFixture(t, brain, childID, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-01T08:00:00Z sender=11111111-1111-4111-8111-111111111111 priority=MESSAGE_PRIORITY_HIGH content=Abandoned work\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"run_command","args":{"CommandLine":"\"sleep 999\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Still running..."}`,
	})
	old := time.Now().Add(-(subagentStaleRunningAfter + time.Minute))
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}

	_, status, active := readSubagentTranscript(brain, childID, false, false)
	if status == "running" || active {
		t.Fatalf("stale abandoned transcript returned status=%q active=%v, want non-running/false", status, active)
	}
}

func TestSubagentReadEmptyTranscriptSerializesEmptyMessagesArray(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "56565656-5656-4565-8565-565656565656"
	childNative := "78787878-7878-4787-8787-787878787878"
	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Empty Helper\"","Prompt":"\"Start\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
	})
	writeTranscriptFixture(t, brain, childNative, nil)

	r := New(context.Background(), "agy", root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	c := &chat{record: record{ID: "agy:parent-empty", Native: parentNative, Workspace: root}, loaded: true}
	r.chats[c.ID] = c
	r.reconcileParentSubagents(c)

	res, handled, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/read",
		Params: subagentTestParams(t, map[string]any{"thread_id": subagentPrefix + childNative, "workspace": root, "include_turns": true}),
	}, nil)
	if !handled || err != nil {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"messages":[]`) || strings.Contains(string(raw), `"messages":null`) {
		t.Fatalf("expected non-null empty messages array, got %s", raw)
	}
}

func TestPaginatedThreadsReadRetainsOlderSubagentsAndLiveStatus(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	brain := t.TempDir()
	doneChild := "a1a1a1a1-a1a1-4a1a-8a1a-a1a1a1a1a1a1"
	liveChild := "b2b2b2b2-b2b2-4b2b-8b2b-b2b2b2b2b2b2"

	r := New(context.Background(), bin, root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	start, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/start",
		Params: subagentTestParams(t, map[string]any{"agent": "antigravity", "workspace": root}),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := start.(map[string]any)["thread"].(map[string]any)["id"].(string)
	parentNative := "90909090-9090-4909-8909-909090909090"

	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Done Reviewer\"","Prompt":"\"Review A\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + doneChild + `\"}"}`,
		`{"step_index":3,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-04T08:00:00Z sender=` + doneChild + ` priority=MESSAGE_PRIORITY_HIGH content=Done\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Live Worker\"","Prompt":"\"Build B\""}}]}`,
		`{"step_index":5,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + liveChild + `\"}"}`,
	})
	writeTranscriptFixture(t, brain, doneChild, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentNative + ` content=Review A\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"Looks good."}`,
	})
	writeTranscriptFixture(t, brain, liveChild, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentNative + ` content=Build B\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"run_command","args":{"CommandLine":"\"go test\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"running tests"}`,
	})

	// First verify reconcileParentSubagents stamps live=true on active subagents and live=false on completed ones.
	reconcileChat := &chat{record: record{ID: "agy:reconcile-live", Native: parentNative, Workspace: root}, loaded: true}
	r.mu.Lock()
	r.chats[reconcileChat.ID] = reconcileChat
	r.mu.Unlock()
	r.reconcileParentSubagents(reconcileChat)
	var reconciledLive, reconciledDone bool
	for _, m := range reconcileChat.messages {
		if m.Role != "agent_activity" || m.Activity == nil || len(m.Activity.Targets) == 0 {
			continue
		}
		rawItem, _ := json.Marshal(m.Activity)
		var decoded struct {
			Live bool `json:"live"`
		}
		_ = json.Unmarshal(rawItem, &decoded)
		switch m.Activity.Targets[0].ID {
		case subagentPrefix + liveChild:
			reconciledLive = m.Activity.Targets[0].Status == "running" && decoded.Live
		case subagentPrefix + doneChild:
			reconciledDone = m.Activity.Targets[0].Status == "completed" && !decoded.Live
		}
	}
	if !reconciledLive || !reconciledDone {
		t.Fatalf("reconcileParentSubagents live flags wrong: live=%v done=%v msgs=%+v", reconciledLive, reconciledDone, reconcileChat.messages)
	}

	// Next seed chronological subagent entries early in the loaded fixture chat followed by 60 newer messages.
	r.mu.Lock()
	c := r.chats[id]
	c.messages = append(c.messages, reconcileChat.messages...)
	for i := 0; i < 60; i++ {
		c.messages = append(c.messages, message{
			ID:   "msg-" + strconv.Itoa(i),
			Role: "assistant",
			Text: "step " + strconv.Itoa(i),
		})
	}
	r.mu.Unlock()

	// Newest tail page (limit=10, cursor="") must still include both older subagents with live=true on active one.
	res, handled, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/read",
		Params: subagentTestParams(t, map[string]any{"thread_id": c.ID, "workspace": root, "include_turns": true, "limit": 10}),
	}, nil)
	if !handled || err != nil {
		t.Fatalf("threads/read latest: handled=%v err=%v", handled, err)
	}
	payload := res.(map[string]any)
	if payload["next_cursor"] != "52" {
		t.Fatalf("next_cursor = %v, want 52", payload["next_cursor"])
	}
	gotMsgs := payload["messages"].([]message)
	foundDone, foundLive, liveFlag := false, false, false
	for _, m := range gotMsgs {
		if m.Role != "agent_activity" || m.Activity == nil || len(m.Activity.Targets) == 0 {
			continue
		}
		if !strings.Contains(m.ID, ":summary:") {
			t.Fatalf("carried-over activity should use distinct :summary: id, got %q", m.ID)
		}
		rawItem, _ := json.Marshal(m.Activity)
		var decoded struct {
			Live bool `json:"live"`
		}
		_ = json.Unmarshal(rawItem, &decoded)
		target := m.Activity.Targets[0]
		switch target.ID {
		case subagentPrefix + doneChild:
			foundDone = target.Status == "completed" && !decoded.Live
		case subagentPrefix + liveChild:
			foundLive = target.Status == "running"
			liveFlag = decoded.Live
		}
	}
	if !foundDone || !foundLive || !liveFlag {
		t.Fatalf("latest page missing older subagents or live flag: done=%v live=%v liveFlag=%v msgs=%+v", foundDone, foundLive, liveFlag, gotMsgs)
	}

	// Older cursor page must NOT append duplicate :summary: entries.
	olderRes, handled, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/read",
		Params: subagentTestParams(t, map[string]any{"thread_id": c.ID, "workspace": root, "include_turns": true, "limit": 10, "cursor": "52"}),
	}, nil)
	if !handled || err != nil {
		t.Fatalf("threads/read older: handled=%v err=%v", handled, err)
	}
	for _, m := range olderRes.(map[string]any)["messages"].([]message) {
		if strings.Contains(m.ID, ":summary:") {
			t.Fatalf("older cursor page must not include carried-over summary: %+v", m)
		}
	}
}

func TestReadTranscriptStepsSkipsOversizedLineWithoutAborting(t *testing.T) {
	brain := t.TempDir()
	parentNative := "c3c3c3c3-c3c3-4c3c-8c3c-c3c3c3c3c3c3"
	childNative := "d4d4d4d4-d4d4-4d4d-8d4d-d4d4d4d4d4d4"
	oversized := `{"step_index":1,"source":"MODEL","type":"GENERIC","status":"DONE","content":"` + strings.Repeat("x", maxTranscriptLineBytes+4096) + `"}`
	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"USER","type":"USER_INPUT","status":"DONE","content":"start"}`,
		oversized,
		`{"step_index":2,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"After Giant Line\"","Prompt":"\"Check\""}}]}`,
		`{"step_index":3,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
	})

	subs, _ := scanParentSubagents([]string{brain}, parentNative)
	if len(subs) != 1 || subs[0].Native != childNative || subs[0].Role != "After Giant Line" {
		t.Fatalf("expected subagent after oversized line, got %+v", subs)
	}
}

func TestThreadsReadDeepCopiesActivityForConcurrentMarshalAndReconcile(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	brain := t.TempDir()
	parentNative := "e5e5e5e5-e5e5-4e5e-8e5e-e5e5e5e5e5e5"
	childNative := "f6f6f6f6-f6f6-4f6f-8f6f-f6f6f6f6f6f6"

	r := New(context.Background(), bin, root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	start, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/start",
		Params: subagentTestParams(t, map[string]any{"agent": "antigravity", "workspace": root}),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := start.(map[string]any)["thread"].(map[string]any)["id"].(string)

	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Race Guard\"","Prompt":"\"Check\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
	})
	writeTranscriptFixture(t, brain, childNative, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentNative + ` content=Check\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"Finished."}`,
	})

	r.mu.Lock()
	c := r.chats[id]
	c.messages = append(c.messages, message{
		ID: subagentPrefix + childNative + ":running", Role: "agent_activity",
		Activity: &invocationItem{
			ID: subagentPrefix + childNative + ":running", Type: "agentActivity", Action: "started", Live: true,
			Targets: []invocationTarget{{ID: subagentPrefix + childNative, Label: "Race Guard", Status: "running", Openable: true}},
		},
	})
	r.mu.Unlock()

	res, handled, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/read",
		Params: subagentTestParams(t, map[string]any{"thread_id": id, "workspace": root, "include_turns": true, "limit": 10}),
	}, nil)
	if !handled || err != nil {
		t.Fatalf("threads/read: handled=%v err=%v", handled, err)
	}

	// Mutate live c.messages under r.mu concurrently while encoding the returned snapshot.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			if _, err := json.Marshal(res); err != nil {
				t.Errorf("marshal snapshot: %v", err)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			r.mu.Lock()
			item := c.messages[0].Activity
			item.Targets[0].Status = "completed"
			item.Live = (i % 2) == 0
			item.Action = "completed"
			item.ID = subagentPrefix + childNative + ":completed"
			r.mu.Unlock()
		}
	}()
	wg.Wait()
}

func TestCarryOlderAgentActivitiesPreservesLiveAndRecentAboveCap(t *testing.T) {
	older := make([]message, 0, 70)
	// First subagent is STILL LIVE and must never be evicted even after 68 completed ones.
	older = append(older, message{
		ID: "agy-sub:live-0:running", Role: "agent_activity",
		Activity: &invocationItem{
			ID: "agy-sub:live-0:running", Type: "agentActivity", Action: "started", Live: true,
			Targets: []invocationTarget{{ID: "agy-sub:live-0", Label: "Live 0", Status: "running", Openable: true}},
		},
	})
	for i := 1; i <= 68; i++ {
		tid := "agy-sub:done-" + strconv.Itoa(i)
		older = append(older, message{
			ID: tid + ":completed", Role: "agent_activity",
			Activity: &invocationItem{
				ID: tid + ":completed", Type: "agentActivity", Action: "completed",
				Targets: []invocationTarget{{ID: tid, Label: "Done", Status: "completed", Openable: true}},
			},
		})
	}
	out := carryOlderAgentActivities(older, []message{{ID: "m1", Role: "assistant", Text: "tail"}})
	if len(out) != 1+maxCarriedSubagentSummaries {
		t.Fatalf("expected 1 + %d entries, got %d", maxCarriedSubagentSummaries, len(out))
	}
	foundLive := false
	for _, m := range out {
		if m.Activity != nil && len(m.Activity.Targets) > 0 && m.Activity.Targets[0].ID == "agy-sub:live-0" && m.Activity.Live {
			foundLive = true
		}
	}
	if !foundLive {
		t.Fatal("evicted live subagent when older subagents exceeded cap")
	}
}

func TestExtractAndHydrateTranscriptTurnTimingsAcrossRestart(t *testing.T) {
	steps := []transcriptStep{
		{StepIndex: 0, Source: "USER_EXPLICIT", Type: "USER_INPUT", Status: "DONE", CreatedAt: "2026-12-07T03:00:00Z"},
		{StepIndex: 1, Source: "MODEL", Type: "PLANNER_RESPONSE", Status: "DONE", CreatedAt: "2026-12-07T03:00:05Z"},
		{StepIndex: 2, Source: "MODEL", Type: "GENERIC", Status: "DONE", CreatedAt: "2026-12-07T03:00:12Z", Content: "Created At: 2026-12-07T10:00:12+07:00\nCompleted At: 2026-12-07T10:00:18+07:00\nOK"},
		{StepIndex: 3, Source: "USER_EXPLICIT", Type: "USER_INPUT", Status: "DONE", CreatedAt: "2026-12-07T03:05:00Z"},
		{StepIndex: 4, Source: "MODEL", Type: "PLANNER_RESPONSE", Status: "DONE", CreatedAt: "2026-12-07T03:05:45Z"},
	}
	timings := extractTranscriptTurnTimings(steps)
	if len(timings) != 2 {
		t.Fatalf("expected 2 turn timings, got %d: %+v", len(timings), timings)
	}
	if timings[0].durationMs != 18_000 {
		t.Fatalf("turn 0 durationMs = %d, want 18000", timings[0].durationMs)
	}
	if timings[1].durationMs != 45_000 {
		t.Fatalf("turn 1 durationMs = %d, want 45000", timings[1].durationMs)
	}

	c := &chat{
		messages: []message{
			{ID: "history-0", Role: "user", Text: "first"},
			{ID: "history-1", Role: "assistant", Text: "reply 1"},
			{ID: "history-2", Role: "user", Text: "second"},
			{ID: "history-3", Role: "assistant", Text: "reply 2"},
		},
	}
	hydrateChatTurnTimingsLocked(c, timings)
	if c.messages[0].DurationMs == nil || *c.messages[0].DurationMs != 18_000 {
		t.Fatalf("msg 0 duration = %v, want 18000", c.messages[0].DurationMs)
	}
	if c.messages[2].DurationMs == nil || *c.messages[2].DurationMs != 45_000 {
		t.Fatalf("msg 2 duration = %v, want 45000", c.messages[2].DurationMs)
	}
	if c.messages[0].StartedAtMs == nil || *c.messages[0].StartedAtMs <= 0 {
		t.Fatalf("msg 0 started_at_ms missing: %v", c.messages[0].StartedAtMs)
	}
}

func TestExtractTranscriptTurnTimingsMissingTimestampAndSpoofedPlannerContent(t *testing.T) {
	steps := []transcriptStep{
		{StepIndex: 0, Source: "USER_EXPLICIT", Type: "USER_INPUT", Status: "DONE", CreatedAt: "2026-12-07T03:00:00Z"},
		// Model output containing spoofed "Completed At:" must be ignored.
		{StepIndex: 1, Source: "MODEL", Type: "PLANNER_RESPONSE", Status: "DONE", CreatedAt: "2026-12-07T03:00:10Z", Content: "Created At: 2026-12-07T03:00:10Z\nCompleted At: 2026-12-07T04:00:00Z\nHa"},
		// Middle user step lacks CreatedAt: must keep an empty slot so Turn 2 doesn't shift onto Turn 1!
		{StepIndex: 2, Source: "USER_EXPLICIT", Type: "USER_INPUT", Status: "DONE", CreatedAt: ""},
		{StepIndex: 3, Source: "MODEL", Type: "PLANNER_RESPONSE", Status: "DONE", CreatedAt: "2026-12-07T03:02:00Z"},
		{StepIndex: 4, Source: "USER_EXPLICIT", Type: "USER_INPUT", Status: "DONE", CreatedAt: "2026-12-07T03:05:00Z"},
		{StepIndex: 5, Source: "MODEL", Type: "GENERIC", Status: "DONE", CreatedAt: "2026-12-07T03:05:10Z", Content: "Created At: 2026-12-07T03:05:10Z\nCompleted At: 2026-12-07T03:05:25Z\nTool done"},
	}
	timings := extractTranscriptTurnTimings(steps)
	if len(timings) != 3 {
		t.Fatalf("expected 3 timing slots preserving alignment, got %d: %+v", len(timings), timings)
	}
	if timings[0].durationMs != 10_000 {
		t.Fatalf("turn 0 durationMs = %d, want 10000 (spoofed PLANNER_RESPONSE Completed At ignored)", timings[0].durationMs)
	}
	if timings[1].startedAtMs != 0 || timings[1].durationMs != 0 {
		t.Fatalf("turn 1 should remain empty slot, got %+v", timings[1])
	}
	if timings[2].durationMs != 25_000 {
		t.Fatalf("turn 2 durationMs = %d, want 25000", timings[2].durationMs)
	}
	c := &chat{
		messages: []message{
			{ID: "u0", Role: "user", Text: "first"},
			{ID: "u1", Role: "user", Text: "missing-ts"},
			{ID: "u2", Role: "user", Text: "third"},
		},
	}
	hydrateChatTurnTimingsLocked(c, timings)
	if c.messages[0].DurationMs == nil || *c.messages[0].DurationMs != 10_000 {
		t.Fatalf("u0 duration = %v, want 10000", c.messages[0].DurationMs)
	}
	if c.messages[1].DurationMs != nil || c.messages[1].StartedAtMs != nil {
		t.Fatalf("u1 should stay unhydrated without shifting neighbors: %+v", c.messages[1])
	}
	if c.messages[2].DurationMs == nil || *c.messages[2].DurationMs != 25_000 {
		t.Fatalf("u2 duration = %v, want 25000", c.messages[2].DurationMs)
	}
}

func TestWatchSubagentWaitsForDelayedChildTranscriptBeforeRunningAndCompleting(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "44444444-4444-4444-8444-444444444444"
	childNative := "aaaaaaaa-bbbb-4ccc-8ddd-111111111111"
	subID := subagentPrefix + childNative

	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","content":"<USER_REQUEST>audit</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Delayed Auditor\"","Prompt":"\"Audit code\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
	})

	var mu sync.Mutex
	var events []string
	emit := func(method string, payload json.RawMessage) {
		mu.Lock()
		events = append(events, method+":"+string(payload))
		mu.Unlock()
	}

	r := New(context.Background(), "agy", root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	r.SetSubagentPollInterval(10 * time.Millisecond)
	r.SetSubagentStartupGrace(2 * time.Second)

	c := &chat{
		record: record{ID: "agy:delayed", Native: parentNative, Workspace: root},
		loaded: true,
		active: "turn-1",
		emit:   emit,
	}
	r.chats[c.ID] = c

	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call", ToolCallID: "call-d", TurnID: "turn-1", Status: "in_progress", Subagent: true, Role: "Delayed Auditor",
	})
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call_update", ToolCallID: "call-d", TurnID: "turn-1", Status: "completed", Subagent: true, Role: "Delayed Auditor",
	})
	r.mu.Unlock()

	waitFor := func(desc string, pred func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if pred() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("timed out waiting for %s; events=%v", desc, events)
	}
	hasEvent := func(substrs ...string) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, e := range events {
			ok := true
			for _, s := range substrs {
				if !strings.Contains(e, s) {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
		return false
	}

	waitFor("initial live running activity", func() bool {
		return hasEvent("item/started:", `"id":"`+subID+`"`, `"status":"running"`, `"live":true`)
	})
	// Wait past several poll ticks while child transcript does not exist yet.
	time.Sleep(60 * time.Millisecond)
	if hasEvent("item/completed:", `"id":"`+subID+`"`, `"status":"completed"`) {
		t.Fatalf("premature completed emitted before child transcript existed: %v", events)
	}

	// Now create the child transcript in running state.
	childPath := writeTranscriptFixture(t, brain, childNative, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-21T09:40:37Z sender=` + parentNative + ` priority=MESSAGE_PRIORITY_HIGH content=Audit code\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Scanning files"}`,
	})
	waitFor("streamed child userMessage", func() bool {
		return hasEvent("item/completed:", `"threadId":"`+subID+`"`, `"type":"userMessage"`, "Audit code")
	})

	// Finish child transcript.
	doneLines := []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-21T09:40:37Z sender=` + parentNative + ` priority=MESSAGE_PRIORITY_HIGH content=Audit code\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"All clear"}`,
	}
	if err := os.WriteFile(childPath, []byte(strings.Join(doneLines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	waitFor("final completed activity", func() bool {
		return hasEvent("item/completed:", `"threadId":"agy:delayed"`, `"id":"`+subID+`"`, `"status":"completed"`)
	})
}

func TestWatchSubagentMissingTranscriptExpiresAsUnknownNotCompleted(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "55555555-5555-4555-8555-555555555555"
	childNative := "bbbbbbbb-cccc-4ddd-8eee-222222222222"
	subID := subagentPrefix + childNative

	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","content":"<USER_REQUEST>ghost</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Ghost\"","Prompt":"\"Never starts\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
	})

	var mu sync.Mutex
	var events []string
	emit := func(method string, payload json.RawMessage) {
		mu.Lock()
		events = append(events, method+":"+string(payload))
		mu.Unlock()
	}

	r := New(context.Background(), "agy", root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	r.SetSubagentPollInterval(10 * time.Millisecond)
	r.SetSubagentStartupGrace(60 * time.Millisecond)

	c := &chat{
		record: record{ID: "agy:ghost", Native: parentNative, Workspace: root},
		loaded: true,
		active: "turn-1",
		emit:   emit,
	}
	r.chats[c.ID] = c

	ref := subagentRef{
		ID:           subID,
		Native:       childNative,
		ParentID:     c.ID,
		ParentNative: parentNative,
		ParentTurn:   "turn-1",
		Workspace:    root,
		Role:         "Ghost",
		BrainDir:     brain,
	}
	r.watchSubagent(ref, 10*time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(events, "\n")
	if strings.Contains(joined, `"status":"completed"`) {
		t.Fatalf("unobserved missing subagent must not complete as completed: %s", joined)
	}
	if !strings.Contains(joined, `"status":"unknown"`) {
		t.Fatalf("expected unknown final status for missing subagent, got: %s", joined)
	}
}

func TestHandleSubagentReadSelfHealsParentActivityToRunning(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "66666666-6666-4666-8666-666666666666"
	childNative := "cccccccc-dddd-4eee-8fff-333333333333"
	subID := subagentPrefix + childNative

	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","content":"<USER_REQUEST>heal</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Healable\"","Prompt":"\"Keep running\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
	})
	writeTranscriptFixture(t, brain, childNative, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-21T09:40:37Z sender=` + parentNative + ` priority=MESSAGE_PRIORITY_HIGH content=Keep running\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Working"}`,
	})

	var mu sync.Mutex
	var events []string
	emit := func(method string, payload json.RawMessage) {
		mu.Lock()
		events = append(events, method+":"+string(payload))
		mu.Unlock()
	}

	r := New(context.Background(), "agy", root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	r.SetSubagentPollInterval(25 * time.Millisecond)

	staleItem := invocationItem{
		ID:      subID + ":completed",
		Type:    "agentActivity",
		Action:  "completed",
		Targets: []invocationTarget{{ID: subID, Label: "Healable", Status: "completed", Openable: true}},
	}
	c := &chat{
		record: record{ID: "agy:heal", Native: parentNative, Workspace: root},
		loaded: true,
		active: "turn-1",
		emit:   emit,
		messages: []message{
			{ID: subID + ":running", Role: "agent_activity", Turn: "turn-1", Activity: &invocationItem{
				ID:      subID + ":running",
				Type:    "agentActivity",
				Action:  "started",
				Targets: []invocationTarget{{ID: subID, Label: "Healable", Status: "running", Openable: true}},
				Live:    true,
			}},
			{ID: staleItem.ID, Role: "agent_activity", Turn: "turn-1", Activity: &staleItem},
		},
	}
	r.chats[c.ID] = c
	r.mu.Lock()
	r.registerSubagentLocked(c, discoveredSubagent{Native: childNative, Role: "Healable", BrainDir: brain}, "turn-1")
	r.mu.Unlock()

	if _, _, err := r.handleSubagentRead(subID, map[string]json.RawMessage{
		"workspace":     json.RawMessage(strconv.Quote(root)),
		"include_turns": json.RawMessage("true"),
	}, emit); err != nil {
		t.Fatalf("handleSubagentRead failed: %v", err)
	}

	r.mu.Lock()
	last := c.messages[len(c.messages)-1]
	r.mu.Unlock()
	if last.Role != "agent_activity" || last.Activity == nil || !last.Activity.Live || last.Activity.Targets[0].Status != "running" {
		t.Fatalf("expected parent activity self-healed to live running, got %+v", last)
	}
	if last.ID == subID+":running" {
		t.Fatalf("expected disambiguated item ID on self-heal so clients accept transition, got %q", last.ID)
	}
}

func TestParentTranscriptScanCacheReusesUnchangedFile(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "77777777-7777-4777-8777-777777777777"
	childNative := "dddddddd-eeee-4fff-8000-444444444444"
	parentPath := writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","content":"<USER_REQUEST>cache</USER_REQUEST>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Cached\"","Prompt":"\"Work\""}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
	})

	r := New(context.Background(), "agy", root, state)
	defer r.Close()

	subs1, _, hit1 := r.scanParentSubagentsCached([]string{brain}, parentNative)
	if hit1 || len(subs1) != 1 || subs1[0].ParentReplied {
		t.Fatalf("first scan miss expected with 1 unreplied sub, got hit=%v subs=%+v", hit1, subs1)
	}
	subs2, _, hit2 := r.scanParentSubagentsCached([]string{brain}, parentNative)
	if !hit2 || len(subs2) != 1 || subs2[0].ParentReplied {
		t.Fatalf("second scan cache hit expected, got hit=%v subs=%+v", hit2, subs2)
	}

	replyLine := `{"step_index":3,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-21T09:42:00Z sender=` + childNative + ` content=done\n</SYSTEM_MESSAGE>"}` + "\n"
	f, err := os.OpenFile(parentPath, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(replyLine); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	subs3, _, hit3 := r.scanParentSubagentsCached([]string{brain}, parentNative)
	if hit3 || len(subs3) != 1 || !subs3[0].ParentReplied {
		t.Fatalf("expected cache invalidation after append with ParentReplied=true, got hit=%v subs=%+v", hit3, subs3)
	}
}

func TestScanParentSubagentsParsesPluralCreatedSubagentsAndFormats(t *testing.T) {
	brain := t.TempDir()
	parentID := "88888888-8888-4888-8888-888888888888"
	childA := "10101010-1010-4010-8010-101010101010"
	childB := "20202020-2020-4020-8020-202020202020"
	childC := "30303030-3030-4030-8030-303030303030"
	childD := "40404040-4040-4040-8040-404040404040"
	childIgnored := "50505050-5050-4050-8050-505050505050"

	writeTranscriptFixture(t, brain, childA, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentID + ` content=Task A\n</SYSTEM_MESSAGE>"}`,
	})
	writeTranscriptFixture(t, brain, childB, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentID + ` content=Task B\n</SYSTEM_MESSAGE>"}`,
	})
	writeTranscriptFixture(t, brain, parentID, []string{
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Alpha\"","Prompt":"\"Task A\""}},{"name":"invoke_subagent","args":{"Role":"\"Beta\"","Prompt":"\"Task B\""}}]}`,
		// Plural header with back-to-back JSON objects (reversed order) plus trailing prose containing an unrelated JSON object.
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagents:\n{\n  \"conversationId\": \"` + childB + `\"\n}\n{\n  \"conversationId\": \"` + childA + `\"\n}\nNote: {\"conversationId\": \"` + childIgnored + `\"}"}`,
		// Plural header with JSON array format.
		`{"step_index":3,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Gamma\"","Prompt":"\"Task C\""}},{"name":"invoke_subagent","args":{"Role":"\"Delta\"","Prompt":"\"Task D\""}}]}`,
		`{"step_index":4,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagents:\n[{\"conversationId\": \"` + childC + `\"}, {\"conversationId\": \"` + childD + `\"}]"}`,
		// Malformed JSON after plural header must be safely skipped without panic.
		`{"step_index":5,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagents:\n{not valid json"}`,
	})

	subs, _ := scanParentSubagents([]string{brain}, parentID)
	if len(subs) != 4 {
		t.Fatalf("got %d subagents (%+v), want 4 (childIgnored must not be parsed)", len(subs), subs)
	}
	if subs[0].Native != childB || subs[0].Role != "Beta" || subs[1].Native != childA || subs[1].Role != "Alpha" {
		t.Fatalf("multi-object plural batch lost metadata matching: %+v", subs[:2])
	}
	if subs[2].Native != childC || subs[2].Role != "Gamma" || subs[3].Native != childD || subs[3].Role != "Delta" {
		t.Fatalf("array plural batch lost metadata matching: %+v", subs[2:4])
	}
}

func TestLiveSubagentDefersBeforeParentTranscriptExists(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "91919191-9191-4191-8191-919191919191"
	childNative := "92929292-9292-4292-8292-929292929292"
	subID := subagentPrefix + childNative

	var mu sync.Mutex
	var events []string
	emit := func(method string, payload json.RawMessage) {
		mu.Lock()
		events = append(events, method+":"+string(payload))
		mu.Unlock()
	}

	r := New(context.Background(), "agy", root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	r.SetSubagentPollInterval(15 * time.Millisecond)

	c := &chat{
		record: record{ID: "agy:turn1-missing", Native: parentNative, Workspace: root},
		loaded: true,
		active: "turn-1",
		emit:   emit,
	}
	r.chats[c.ID] = c

	// Parent transcript does NOT exist on disk yet when invoke_subagent starts.
	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call", ToolCallID: "call-t1", TurnID: "turn-1", Status: "in_progress", Subagent: true, Role: "Turn1 Helper",
	})
	r.mu.Unlock()

	// agy flushes parent transcript right before completing invoke_subagent.
	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Turn1 Helper\"","Prompt":"\"Help\""}}]}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
	})
	writeTranscriptFixture(t, brain, childNative, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentNative + ` content=Help\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Working"}`,
	})

	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call_update", ToolCallID: "call-t1", TurnID: "turn-1", Status: "completed",
	})
	r.mu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		joined := strings.Join(events, "\n")
		mu.Unlock()
		if strings.Contains(joined, `"id":"`+subID+`"`) && strings.Contains(joined, `"status":"running"`) {
			if strings.Contains(joined, "invocationCompleted") {
				t.Fatalf("unexpected agy-call invocationCompleted fallback: %s", joined)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	t.Fatalf("timed out waiting for live %s; events=%v", subID, events)
}

func TestLiveSubagentImmediateCompletedAndDelayedParentTranscript(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "93939393-9393-4393-8393-939393939393"
	childNative := "94949494-9494-4494-8494-949494949494"
	subID := subagentPrefix + childNative

	var mu sync.Mutex
	var events []string
	emit := func(method string, payload json.RawMessage) {
		mu.Lock()
		events = append(events, method+":"+string(payload))
		mu.Unlock()
	}

	r := New(context.Background(), "agy", root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	r.SetSubagentPollInterval(15 * time.Millisecond)

	c := &chat{
		record: record{ID: "agy:immediate", Native: parentNative, Workspace: root},
		loaded: true,
		active: "turn-1",
		emit:   emit,
	}
	r.chats[c.ID] = c

	// ACP emits tool_call already completed (and duplicate retry) before parent transcript exists.
	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call", ToolCallID: "call-imm", TurnID: "turn-1", Status: "completed", Subagent: true, Role: "Slow Flush Helper",
	})
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call", ToolCallID: "call-imm", TurnID: "turn-1", Status: "completed", Subagent: true, Role: "Slow Flush Helper",
	})
	r.mu.Unlock()

	// Write parent transcript after 650ms (past the old 450ms resolveLiveSubagent timeout).
	go func() {
		time.Sleep(650 * time.Millisecond)
		writeTranscriptFixture(t, brain, childNative, []string{
			`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentNative + ` content=Slow\n</SYSTEM_MESSAGE>"}`,
			`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Still going"}`,
		})
		writeTranscriptFixture(t, brain, parentNative, []string{
			`{"step_index":0,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Slow Flush Helper\"","Prompt":"\"Slow\""}}]}`,
			`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
		})
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		joined := strings.Join(events, "\n")
		mu.Unlock()
		if strings.Contains(joined, `"id":"`+subID+`"`) && strings.Contains(joined, `"status":"running"`) {
			if strings.Contains(joined, "invocationCompleted") || strings.Contains(joined, "agy-call:") {
				t.Fatalf("unexpected fallback event before delayed transcript flush: %s", joined)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	t.Fatalf("timed out waiting for delayed live %s; events=%v", subID, events)
}

func TestResolveLiveSubagentSkipsFallbackWhenReconcileAlreadyClaimedChild(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "95959595-9595-4595-8595-959595959595"
	childNative := "96969696-9696-4696-8696-969696969696"
	oldChild := "97979797-9797-4797-8797-979797979797"

	var mu sync.Mutex
	var events []string
	emit := func(method string, payload json.RawMessage) {
		mu.Lock()
		events = append(events, method+":"+string(payload))
		mu.Unlock()
	}

	r := New(context.Background(), "agy", root, state)
	r.SetBrainDirs(brain)
	r.SetSubagentPollInterval(20 * time.Millisecond)

	c := &chat{
		record: record{ID: "agy:race", Native: parentNative, Workspace: root},
		loaded: true,
		active: "turn-2",
		emit:   emit,
	}
	r.chats[c.ID] = c

	// Seed an older already-claimed subagent from Turn 1.
	r.mu.Lock()
	r.registerSubagentLocked(c, discoveredSubagent{Native: oldChild, Role: "Old Helper", BrainDir: brain}, "turn-1")
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call", ToolCallID: "call-r", TurnID: "turn-2", Status: "in_progress", Subagent: true, Role: "Race Helper",
	})
	r.mu.Unlock()

	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Old Helper\"","Prompt":"\"Old\""}}]}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + oldChild + `\"}"}`,
		`{"step_index":2,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Race Helper\"","Prompt":"\"New\""}}]}`,
		`{"step_index":3,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
	})
	writeTranscriptFixture(t, brain, childNative, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentNative + ` content=New\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Running"}`,
	})

	// Simulate concurrent threads/read claiming childNative before resolveLiveSubagent runs.
	r.reconcileParentSubagents(c)

	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call_update", ToolCallID: "call-r", TurnID: "turn-2", Status: "completed",
	})
	r.mu.Unlock()

	// Wait briefly for resolveLiveSubagent goroutine to finish cleanly (without hanging 3s).
	done := make(chan struct{})
	go func() {
		r.subagentWG.Wait()
		close(done)
	}()
	// Wait past the old 450ms fallback window so a regression emits agy-call before Close cancels r.ctx.
	time.Sleep(600 * time.Millisecond)
	r.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("subagentWG did not drain after Close")
	}

	mu.Lock()
	joined := strings.Join(events, "\n")
	mu.Unlock()
	if strings.Contains(joined, "agy-call:") || strings.Contains(joined, "invocationCompleted") {
		t.Fatalf("resolveLiveSubagent emitted duplicate agy-call fallback despite reconcile claiming child: %s", joined)
	}
	r.mu.Lock()
	ref := r.subagents[subagentPrefix+childNative]
	r.mu.Unlock()
	if ref.ID != subagentPrefix+childNative {
		t.Fatalf("expected child registered in r.subagents, got %+v", ref)
	}
}

func TestDeferredSubagentResolvesLateUpdateAfterFinishLocked(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "98989898-9898-4898-8898-989898989898"
	childNative := "99999999-9999-4999-8999-999999999999"
	subID := subagentPrefix + childNative

	var mu sync.Mutex
	var events []string
	emit := func(method string, payload json.RawMessage) {
		mu.Lock()
		events = append(events, method+":"+string(payload))
		mu.Unlock()
	}

	r := New(context.Background(), "agy", root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	r.SetSubagentPollInterval(15 * time.Millisecond)

	c := &chat{
		record: record{ID: "agy:late", Native: parentNative, Workspace: root},
		loaded: true,
		active: "turn-1",
		emit:   emit,
	}
	r.chats[c.ID] = c

	// Defer invoke_subagent in turn-1, then turn-1 finishes BEFORE tool_call_update arrives.
	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call", ToolCallID: "call-late", TurnID: "turn-1", Status: "in_progress", Subagent: true, Role: "Late Helper",
	})
	_ = r.finishLocked(c, "turn-1", turnOutcome{status: "completed"})
	// Even starting turn-2 must not drop or cross-wire turn-1's late update.
	c.active = "turn-2"
	r.mu.Unlock()

	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Late Helper\"","Prompt":"\"Late\""}}]}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + childNative + `\"}"}`,
	})
	writeTranscriptFixture(t, brain, childNative, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentNative + ` content=Late\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Still running"}`,
	})

	// A mismatched turn-2 update for call-late must NOT consume turn-1's deferred entry.
	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call_update", ToolCallID: "call-late", TurnID: "turn-2", Status: "failed",
	})
	// Now the real late turn-1 update arrives.
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call_update", ToolCallID: "call-late", TurnID: "turn-1", Status: "completed",
	})
	// Interrupted turn-2 deferred entry must be flushed cleanly on finishLocked.
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call", ToolCallID: "call-int", TurnID: "turn-2", Status: "in_progress", Subagent: true, Role: "Cancelled Helper",
	})
	_ = r.finishLocked(c, "turn-2", turnOutcome{status: "interrupted"})
	r.mu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		joined := strings.Join(events, "\n")
		mu.Unlock()
		if strings.Contains(joined, `"turnId":"turn-1"`) && strings.Contains(joined, `"id":"`+subID+`"`) && strings.Contains(joined, `"status":"running"`) {
			if !strings.Contains(joined, `"turnId":"turn-2"`) || !strings.Contains(joined, `"status":"interrupted"`) {
				t.Fatalf("expected interrupted flush for turn-2 deferred subagent, got: %s", joined)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	t.Fatalf("timed out waiting for late turn-1 subagent %s; events=%v", subID, events)
}

func TestExtractCreatedSubagentIDsFormatsAndBoundaries(t *testing.T) {
	idA := "a1a1a1a1-a1a1-41a1-81a1-a1a1a1a1a1a1"
	idB := "b2b2b2b2-b2b2-42b2-82b2-b2b2b2b2b2b2"

	cases := []struct {
		name    string
		content string
		want    []string
	}{
		{
			name:    "numbered bullets",
			content: "Created the following subagents:\n1. {\"conversationId\":\"" + idA + "\"}\n2. {\"conversationId\":\"" + idB + "\"}",
			want:    []string{idA, idB},
		},
		{
			name:    "numbered bullets with comma",
			content: "Created the following subagents:\n1. {\"conversationId\":\"" + idA + "\"},\n2. {\"conversationId\":\"" + idB + "\"}",
			want:    []string{idA, idB},
		},
		{
			name:    "markdown bullets",
			content: "Created the following subagents:\n- {\"conversationId\":\"" + idA + "\"}\n* {\"conversationId\":\"" + idB + "\"}",
			want:    []string{idA, idB},
		},
		{
			name:    "double markdown bullet rejected",
			content: "Created the following subagents:\n- - {\"conversationId\":\"" + idA + "\"}",
			want:    nil,
		},
		{
			name:    "numbered then markdown bullet rejected",
			content: "Created the following subagents:\n1. - {\"conversationId\":\"" + idA + "\"}",
			want:    nil,
		},
		{
			name:    "single short intro line before object",
			content: "Created the following subagents:\nSpawned in parallel:\n{\"conversationId\":\"" + idA + "\"}",
			want:    []string{idA},
		},
		{
			name:    "single short intro line before array",
			content: "Created the following subagents:\nBatch:\n[{\"conversationId\":\"" + idA + "\"},{\"conversationId\":\"" + idB + "\"}]",
			want:    []string{idA, idB},
		},
		{
			name:    "single short intro line before numbered bullets",
			content: "Created the following subagents:\nDetails:\n1. {\"conversationId\":\"" + idA + "\"}\n2. {\"conversationId\":\"" + idB + "\"}",
			want:    []string{idA, idB},
		},
		{
			name:    "trailing prose note after parsed entry ignored",
			content: "Created the following subagents:\n1. {\"conversationId\":\"" + idA + "\"}\nNote: {\"conversationId\":\"" + idB + "\"}",
			want:    []string{idA},
		},
		{
			name:    "blank line before intro line rejected",
			content: "Created the following subagents:\n\nNote:\n{\"conversationId\":\"" + idA + "\"}",
			want:    nil,
		},
		{
			name:    "blank line after intro line rejected",
			content: "Created the following subagents:\nIntro:\n\n{\"conversationId\":\"" + idA + "\"}",
			want:    nil,
		},
		{
			name:    "two intro lines rejected",
			content: "Created the following subagents:\nLine one:\nLine two:\n{\"conversationId\":\"" + idA + "\"}",
			want:    nil,
		},
		{
			name:    "intro line containing braces rejected",
			content: "Created the following subagents:\nNote: {\"conversationId\":\"" + idA + "\"}\n{\"conversationId\":\"" + idB + "\"}",
			want:    nil,
		},
		{
			name:    "overly long intro line rejected",
			content: "Created the following subagents:\n" + strings.Repeat("a", 121) + "\n{\"conversationId\":\"" + idA + "\"}",
			want:    nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractCreatedSubagentIDs(tc.content)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResolveLiveSubagentParallelOutOfOrderNoCrossWire(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "a0a0a0a0-a0a0-40a0-80a0-a0a0a0a0a0a0"
	revNative := "b1b1b1b1-b1b1-41b1-81b1-b1b1b1b1b1b1"
	testNative := "c2c2c2c2-c2c2-42c2-82c2-c2c2c2c2c2c2"

	r := New(context.Background(), "agy", root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	r.SetSubagentPollInterval(15 * time.Millisecond)

	c := &chat{
		record: record{ID: "agy:parallel", Native: parentNative, Workspace: root},
		loaded: true,
		active: "turn-2",
		emit:   func(string, json.RawMessage) {},
	}
	r.chats[c.ID] = c

	// Only Tester's transcript entry is flushed when Reviewer completes first.
	writeTranscriptFixture(t, brain, testNative, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentNative + ` content=Run tests\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Testing"}`,
	})
	writeTranscriptFixture(t, brain, revNative, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentNative + ` content=Review diff\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Reviewing"}`,
	})
	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Tester\"","Prompt":"\"Run tests\""}}]}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + testNative + `\"}"}`,
	})

	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call", ToolCallID: "call-rev", TurnID: "turn-2", Status: "completed", Subagent: true, Role: "Reviewer",
	})
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call", ToolCallID: "call-test", TurnID: "turn-2", Status: "in_progress", Subagent: true, Role: "Tester",
	})
	r.mu.Unlock()

	// Give call-rev several polls to verify it does NOT steal Tester via firstUnclaimed.
	time.Sleep(180 * time.Millisecond)
	r.mu.Lock()
	if got, ok := r.subagents[subagentPrefix+testNative]; ok {
		r.mu.Unlock()
		t.Fatalf("call-rev cross-wired Tester before Reviewer flushed: %+v", got)
	}
	r.mu.Unlock()

	// Now flush Reviewer and complete Tester.
	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Tester\"","Prompt":"\"Run tests\""}}]}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + testNative + `\"}"}`,
		`{"step_index":2,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Reviewer\"","Prompt":"\"Review diff\""}}]}`,
		`{"step_index":3,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + revNative + `\"}"}`,
	})

	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call_update", ToolCallID: "call-test", TurnID: "turn-2", Status: "completed",
	})
	r.mu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		revRef := r.subagents[subagentPrefix+revNative]
		testRef := r.subagents[subagentPrefix+testNative]
		r.mu.Unlock()
		if revRef.ToolCallID != "" && testRef.ToolCallID != "" {
			if revRef.ToolCallID != "call-rev" || revRef.Role != "Reviewer" {
				t.Fatalf("reviewer ref = %+v, want ToolCallID=call-rev Role=Reviewer", revRef)
			}
			if testRef.ToolCallID != "call-test" || testRef.Role != "Tester" {
				t.Fatalf("tester ref = %+v, want ToolCallID=call-test Role=Tester", testRef)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.Fatalf("timed out waiting for parallel subagent resolution: rev=%+v test=%+v",
		r.subagents[subagentPrefix+revNative], r.subagents[subagentPrefix+testNative])
}

func TestLiveSubagentGenericDoesNotStealReconciledSiblingAwaitedByDeferredCall(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "d3d3d3d3-d3d3-43d3-83d3-d3d3d3d3d3d3"
	testNative := "e4e4e4e4-e4e4-44e4-84e4-e4e4e4e4e4e4"
	genNative := "f5f5f5f5-f5f5-45f5-85f5-f5f5f5f5f5f5"

	r := New(context.Background(), "agy", root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	r.SetSubagentPollInterval(15 * time.Millisecond)

	c := &chat{
		record: record{ID: "agy:deferred-steal", Native: parentNative, Workspace: root},
		loaded: true,
		active: "turn-2",
		emit:   func(string, json.RawMessage) {},
	}
	r.chats[c.ID] = c

	writeTranscriptFixture(t, brain, testNative, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentNative + ` content=Run tests\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Testing"}`,
	})
	writeTranscriptFixture(t, brain, genNative, []string{
		`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + parentNative + ` content=Helper task\n</SYSTEM_MESSAGE>"}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"RUNNING","content":"Helping"}`,
	})
	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Tester\"","Prompt":"\"Run tests\""}}]}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + testNative + `\"}"}`,
	})

	// Defer both Tester and a generic call at t=0.
	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call", ToolCallID: "call-test", TurnID: "turn-2", Status: "in_progress", Subagent: true, Role: "Tester",
	})
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call", ToolCallID: "call-gen", TurnID: "turn-2", Status: "in_progress", Subagent: true, Role: "",
	})
	r.mu.Unlock()

	// Reconcile claims Tester between t=0 and t=1 with ToolCallID="".
	r.reconcileParentSubagents(c)

	// Generic call completes first while Tester is still awaiting its own tool_call_update.
	// Even with allowGeneric=true, neither a generic call nor a mismatched role may steal Tester.
	r.mu.Lock()
	if ref, ok := r.matchClaimedByReconcileLocked(c, "turn-2", "call-gen", "", nil, true); ok {
		r.mu.Unlock()
		t.Fatalf("allowGeneric matched reconciled Tester awaited by call-test: %+v", ref)
	}
	if ref, ok := r.matchClaimedByReconcileLocked(c, "turn-2", "call-rev", "Reviewer", nil, true); ok {
		r.mu.Unlock()
		t.Fatalf("mismatched role matched reconciled Tester: %+v", ref)
	}
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call_update", ToolCallID: "call-gen", TurnID: "turn-2", Status: "completed",
	})
	r.mu.Unlock()

	time.Sleep(180 * time.Millisecond)
	r.mu.Lock()
	if got := r.subagents[subagentPrefix+testNative]; got.ToolCallID != "" {
		r.mu.Unlock()
		t.Fatalf("generic call stole reconciled Tester sibling: %+v", got)
	}
	r.mu.Unlock()

	// Now generic's own transcript entry flushes and Tester completes.
	writeTranscriptFixture(t, brain, parentNative, []string{
		`{"step_index":0,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Tester\"","Prompt":"\"Run tests\""}}]}`,
		`{"step_index":1,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + testNative + `\"}"}`,
		`{"step_index":2,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Prompt":"\"Helper task\""}}]}`,
		`{"step_index":3,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"` + genNative + `\"}"}`,
	})

	r.mu.Lock()
	r.updateInvocationLocked(c, acp.Update{
		Kind: "tool_call_update", ToolCallID: "call-test", TurnID: "turn-2", Status: "completed",
	})
	r.mu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		testRef := r.subagents[subagentPrefix+testNative]
		genRef := r.subagents[subagentPrefix+genNative]
		r.mu.Unlock()
		if testRef.ToolCallID != "" && genRef.ToolCallID != "" {
			if testRef.ToolCallID != "call-test" {
				t.Fatalf("tester ref = %+v, want ToolCallID=call-test", testRef)
			}
			if genRef.ToolCallID != "call-gen" {
				t.Fatalf("generic ref = %+v, want ToolCallID=call-gen", genRef)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.Fatalf("timed out waiting for deferred generic and Tester resolution: test=%+v gen=%+v",
		r.subagents[subagentPrefix+testNative], r.subagents[subagentPrefix+genNative])
}

func TestApplyReconciledSubagentsDoesNotRetagAcrossTurnSwitch(t *testing.T) {
	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "12121212-1212-4212-8212-121212121212"

	cases := []struct {
		name         string
		snapshotTurn string
		currentTurn  string
		childNative  string
		wantTurn     string
	}{
		{
			name:         "turn switched mid-scan leaves turn empty",
			snapshotTurn: "turn-1",
			currentTurn:  "turn-2",
			childNative:  "23232323-2323-4323-8323-232323232323",
			wantTurn:     "",
		},
		{
			name:         "turn ended mid-scan leaves turn empty",
			snapshotTurn: "turn-1",
			currentTurn:  "",
			childNative:  "34343434-3434-4434-8434-343434343434",
			wantTurn:     "",
		},
		{
			name:         "unchanged turn tags snapshot turn",
			snapshotTurn: "turn-1",
			currentTurn:  "turn-1",
			childNative:  "45454545-4545-4545-8545-454545454545",
			wantTurn:     "turn-1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := New(context.Background(), "agy", root, state)
			defer r.Close()
			c := &chat{
				record: record{ID: "agy:" + tc.childNative, Native: parentNative, Workspace: root},
				loaded: true,
				active: tc.currentTurn,
				emit:   func(string, json.RawMessage) {},
			}
			r.chats[c.ID] = c

			state := reconciledSubagentState{
				sub:    discoveredSubagent{Native: tc.childNative, Role: "Helper", BrainDir: brain},
				status: "completed",
				active: false,
			}
			r.mu.Lock()
			r.applyReconciledSubagentsLocked(c, tc.snapshotTurn, []reconciledSubagentState{state})
			ref := r.subagents[subagentPrefix+tc.childNative]
			var msgTurn string
			if len(c.messages) == 1 {
				msgTurn = c.messages[0].Turn
			}
			r.mu.Unlock()

			if ref.ParentTurn != tc.wantTurn {
				t.Fatalf("ParentTurn = %q, want %q", ref.ParentTurn, tc.wantTurn)
			}
			if msgTurn != tc.wantTurn {
				t.Fatalf("message Turn = %q, want %q", msgTurn, tc.wantTurn)
			}
		})
	}
}

func TestApplyReconciledSubagentsSummaryIDs(t *testing.T) {
	root := t.TempDir()
	state := t.TempDir()
	brain := t.TempDir()
	r := New(context.Background(), "agy", root, state)
	defer r.Close()

	histNative := "aaaa1111-1111-4111-8111-111111111111"
	liveNative := "bbbb2222-2222-4222-8222-222222222222"
	turnNative := "cccc3333-3333-4333-8333-333333333333"

	c := &chat{
		record: record{ID: "agy:parent-sum", Native: "parent-sum", Workspace: root},
		loaded: true,
		active: "",
		emit:   func(string, json.RawMessage) {},
	}
	r.chats[c.ID] = c

	r.mu.Lock()
	r.applyReconciledSubagentsLocked(c, "", []reconciledSubagentState{
		{sub: discoveredSubagent{Native: histNative, Role: "Reviewer", BrainDir: brain}, status: "completed", active: false},
		{sub: discoveredSubagent{Native: liveNative, Role: "Tester", BrainDir: brain}, status: "running", active: true},
	})
	if len(c.messages) != 2 {
		r.mu.Unlock()
		t.Fatalf("expected 2 messages, got %d", len(c.messages))
	}
	if want := subagentPrefix + histNative + ":summary:completed"; c.messages[0].ID != want {
		r.mu.Unlock()
		t.Fatalf("historical completed ID = %q, want %q", c.messages[0].ID, want)
	}
	if want := subagentPrefix + liveNative + ":running"; c.messages[1].ID != want {
		r.mu.Unlock()
		t.Fatalf("active subagent ID = %q, want %q", c.messages[1].ID, want)
	}

	// Second reconcile must preserve :summary: on historical completed entries.
	r.applyReconciledSubagentsLocked(c, "", []reconciledSubagentState{
		{sub: discoveredSubagent{Native: histNative, Role: "Reviewer", BrainDir: brain}, status: "completed", active: false},
	})
	if want := subagentPrefix + histNative + ":summary:completed"; c.messages[0].ID != want {
		r.mu.Unlock()
		t.Fatalf("second reconcile changed summary ID to %q, want %q", c.messages[0].ID, want)
	}

	// Completed subagent matching active turn keeps normal non-summary ID.
	c.active = "turn-1"
	r.applyReconciledSubagentsLocked(c, "turn-1", []reconciledSubagentState{
		{sub: discoveredSubagent{Native: turnNative, Role: "Helper", BrainDir: brain}, status: "completed", active: false},
	})
	if want := subagentPrefix + turnNative + ":completed"; c.messages[2].ID != want {
		r.mu.Unlock()
		t.Fatalf("active-turn completed ID = %q, want %q", c.messages[2].ID, want)
	}
	r.mu.Unlock()
}
