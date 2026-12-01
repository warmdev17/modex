package antigravity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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
		Params: json.RawMessage(`{"thread_id":"` + subID + `","workspace":"` + root + `","include_turns":true,"limit":2}`),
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
		Params: json.RawMessage(`{"thread_id":"` + subID + `","workspace":"` + other + `","include_turns":true}`),
	}, nil); err == nil {
		t.Fatal("expected workspace mismatch rejection")
	}

	// Unregistered or traversal ID rejected.
	for _, bad := range []string{"agy-sub:../etc/passwd", "agy-sub:eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"} {
		if _, _, err := r.Handle(context.Background(), bridge.Command{
			Method: "threads/read",
			Params: json.RawMessage(`{"thread_id":"` + bad + `","workspace":"` + root + `","include_turns":true}`),
		}, nil); err == nil {
			t.Fatalf("expected rejection for %q", bad)
		}
	}

	// Mutations rejected as read-only.
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "turn/start",
		Params: json.RawMessage(`{"thread_id":"` + subID + `","workspace":"` + root + `","text":"hi"}`),
	}, nil); err == nil {
		t.Fatal("expected read-only rejection")
	}

	// Deleting parent invalidates child access.
	c.Deleted = true
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/read",
		Params: json.RawMessage(`{"thread_id":"` + subID + `","workspace":"` + root + `","include_turns":true}`),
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
		Params: json.RawMessage(`{"thread_id":"` + subagentPrefix + childNative + `","workspace":"` + root + `","include_turns":true}`),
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
