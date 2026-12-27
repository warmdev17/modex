package antigravity

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/bridge"
)

func assertValidSubagentIDSlice(t *testing.T, ids []string, input string) {
	t.Helper()
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != strings.ToLower(id) || !validSubagentUUID(id) {
			t.Fatalf("invalid normalized UUID %q from input %q", id, input)
		}
		if seen[id] {
			t.Fatalf("duplicate UUID %q from input %q", id, input)
		}
		seen[id] = true
	}
}

func FuzzExtractCreatedSubagentIDs(f *testing.F) {
	idA := "11111111-1111-4111-8111-111111111111"
	idB := "22222222-2222-4222-8222-222222222222"
	idUpper := "AAAAAAAA-BBBB-4CCC-8DDD-EEEEEEEEEEEE"

	seeds := []string{
		"",
		"Created the following subagent:\n{\"conversationId\":\"" + idA + "\"}",
		"Created the following subagents:\n[{\"conversationId\":\"" + idA + "\"},{\"conversationId\":\"" + idB + "\"}]",
		"Created the following subagents:\n- {\"conversationId\":\"" + idA + "\"}\n* {\"conversationId\":\"" + idB + "\"}",
		"Created the following subagents:\n1. {\"conversationId\":\"" + idA + "\"}\n2. {\"conversationId\":\"" + idB + "\"}",
		"Created the following subagents:\n{\"conversationId\":\"" + idA + "\"},\n{\"conversationId\":\"" + idB + "\"}",
		"Created the following subagents:\nSpawned in parallel:\n- {\"conversationId\":\"" + idUpper + "\"}\n- {\"conversationId\":\"" + idA + "\"}",
		"Created the following subagents:\n{\"conversationId\":\"" + idA + "\",\"nested\":{\"conversationId\":\"" + idB + "\"}}",
		"Created the following subagents:\n{\"conversationId\":\"" + idA + "\"}\n{\"conversationId\":\"" + idA + "\"}",
		"Created the following subagents:\n- - {\"conversationId\":\"" + idA + "\"}",
		"Created the following subagents:\n" + strings.Repeat("á", 70) + "\n{\"conversationId\":\"" + idA + "\"}",
		"Created the following subagents:\r\nIntro:\r\n[{\"conversationId\":123}]",
		"Created the following subagents:\n{\"conversationId\":\"../../etc/passwd\"}",
		"Created the following subagents:\n{\"conversationId\":\"" + idA + "\",",
		"Created the following subagents:\n9999999999999999999999999. {\"conversationId\":\"" + idA + "\"}",
		"Created the following subagent:\n\xff\xfe{\"conversationId\":\"" + idA + "\"}",
		"prefix Created the following subagents:\nBatch:\n{\"conversationId\":\"" + idA + "\"}\nNote: {\"conversationId\":\"" + idB + "\"}",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		inputs := []string{
			raw,
			"Created the following subagents:\n" + raw,
			"Created the following subagent:\n" + raw,
		}
		for _, in := range inputs {
			got1 := extractCreatedSubagentIDs(in)
			got2 := extractCreatedSubagentIDs(in)
			assertValidSubagentIDSlice(t, got1, in)
			if strings.Join(got1, ",") != strings.Join(got2, ",") {
				t.Fatalf("non-deterministic extractCreatedSubagentIDs: %v vs %v for %q", got1, got2, in)
			}
		}
	})
}

func FuzzSubagentTranscriptHelpers(f *testing.F) {
	idA := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	seeds := []string{
		"",
		"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-12-27T01:00:00Z sender=" + idA + " priority=HIGH content=Check tests\n</SYSTEM_MESSAGE>",
		"</SYSTEM_MESSAGE><SYSTEM_MESSAGE>[Message] sender=" + strings.ToUpper(idA) + " content=Nested",
		"<USER_REQUEST>\nHello 🌍\n</USER_REQUEST>",
		"<USER_REQUEST>unterminated",
		"\"quoted \\\"nested\\\" value\"",
		"{\"nested\":{\"k\":\"v\"}}",
		"Created At: 2026-12-27T01:00:00Z\r\nCompleted At: 2026-12-27T01:00:05.123Z\r\nBody line",
		"Completed At: 2026-12-27T01:00:05Z\nNo created header",
		"Created At: not-a-timestamp\nCompleted At: 9999-99-99T99:99:99Z",
		strings.Repeat("日本語", 40) + "\r\nsecond line",
		"\xff\xfe\xfd" + strings.Repeat("x", 120),
		"sender=short sender=" + idA + "sender=invalid",
		"RUNNING",
		"  cancelled  ",
		"ERROR",
		"12. - {\"x\":1}",
		"\xa6",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		p1 := extractSystemMessagePrompt(raw)
		if p2 := extractSystemMessagePrompt(raw); p1 != p2 {
			t.Fatalf("non-deterministic extractSystemMessagePrompt: %q vs %q", p1, p2)
		}
		u1 := extractUserRequest(raw)
		if u2 := extractUserRequest(raw); u1 != u2 {
			t.Fatalf("non-deterministic extractUserRequest: %q vs %q", u1, u2)
		}
		senders := extractSystemSenders(raw)
		for _, s := range senders {
			if s != strings.ToLower(s) || !validSubagentUUID(s) {
				t.Fatalf("invalid sender UUID %q from %q", s, raw)
			}
		}
		q1 := unquoteArg(raw)
		if q2 := unquoteArg(raw); q1 != q2 {
			t.Fatalf("non-deterministic unquoteArg: %q vs %q", q1, q2)
		}
		label := cleanSingleLabel(raw)
		if label == "" || len(label) > 96 || strings.ContainsAny(label, "\r\n") {
			t.Fatalf("cleanSingleLabel violated invariant: %q (len=%d)", label, len(label))
		}
		if !utf8.ValidString(label) {
			t.Fatalf("cleanSingleLabel returned invalid UTF-8: %q (len=%d)", label, len(label))
		}
		bounded := boundedUTF8(raw, 96)
		if len(bounded) > 96 || !utf8.ValidString(bounded) {
			t.Fatalf("boundedUTF8 violated invariant: len=%d valid=%v", len(bounded), utf8.ValidString(bounded))
		}
		_ = stripStepHeader(raw)
		_ = skipOptionalSubagentIntro(raw)
		_ = skipSubagentSeparator(raw, true)
		_ = skipSubagentSeparator(raw, false)
		_ = stripSingleBullet(raw)
		if ms := parseCompletedAtHeaderMs(raw); ms < 0 {
			t.Fatalf("negative parseCompletedAtHeaderMs: %d for %q", ms, raw)
		}
		if ms := parseTranscriptTimeMs(raw); ms < 0 {
			t.Fatalf("negative parseTranscriptTimeMs: %d for %q", ms, raw)
		}
		switch st := mapStepStatus(raw); st {
		case "inProgress", "failed", "interrupted", "completed":
		default:
			t.Fatalf("unexpected mapStepStatus %q for %q", st, raw)
		}
	})
}

func FuzzScanParentTranscript(f *testing.F) {
	brain := f.TempDir()
	parentNative := "11111111-1111-4111-8111-111111111111"
	parentPath, ok := transcriptPath(brain, parentNative)
	if !ok {
		f.Fatal("expected valid parent transcript path")
	}
	if err := os.MkdirAll(filepath.Dir(parentPath), 0700); err != nil {
		f.Fatal(err)
	}

	childA := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	childB := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	seeds := []string{
		"",
		strings.Join([]string{
			`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-27T01:00:00Z","content":"start"}`,
			`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"Alpha\"","Prompt":"\"Do A\""}},{"name":"invoke_subagent","args":{"Role":"\"Beta\"","Prompt":"\"Do B\""}}]}`,
			`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"Created the following subagents:\n[{\"conversationId\":\"` + childA + `\"},{\"conversationId\":\"` + childB + `\"}]"}`,
			`{"step_index":3,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=` + childB + ` content=done\n</SYSTEM_MESSAGE>"}`,
		}, "\n"),
		strings.Join([]string{
			`{"step_index":0,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"\"` + strings.Repeat("é", 60) + `\"","TypeName":"\"Fallback\""}}]}`,
			`{"step_index":1,"type":"GENERIC","content":"Created the following subagents:\nSpawned:\n1. {\"conversationId\":\"` + childA + `\",\"nested\":{\"conversationId\":\"` + childB + `\"}}\n2. {\"conversationId\":\"` + childA + `\"}"}`,
		}, "\n"),
		`{not-json` + "\n" + `{"step_index":0,"type":"USER_INPUT","created_at":"bad"}` + "\n" + `{"step_index":1,"type":"GENERIC","content":"Created At: 2026-12-27T01:00:00Z\nCompleted At: 2026-12-27T01:00:10Z\nok"}`,
		`{"step_index":0,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"invoke_subagent","args":{"Role":"{\"nested\":true}","Prompt":"\"x\""}}]}`,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 64*1024 {
			return
		}
		if err := os.WriteFile(parentPath, []byte(raw), 0600); err != nil {
			t.Fatalf("write parent transcript: %v", err)
		}
		subs, _, steps := scanParentTranscript([]string{brain}, parentNative)
		seen := make(map[string]bool, len(subs))
		for _, s := range subs {
			if s.Native != strings.ToLower(s.Native) || !validSubagentUUID(s.Native) {
				t.Fatalf("invalid discovered native UUID %q", s.Native)
			}
			if seen[s.Native] {
				t.Fatalf("duplicate discovered native UUID %q", s.Native)
			}
			seen[s.Native] = true
			if s.Role == "" || len(s.Role) > 96 || !utf8.ValidString(s.Role) || strings.ContainsAny(s.Role, "\r\n") {
				t.Fatalf("invalid discovered role %q", s.Role)
			}
		}
		userSteps := 0
		for _, st := range steps {
			if st.Source == "USER_EXPLICIT" || st.Type == "USER_INPUT" {
				userSteps++
			}
		}
		timings := extractTranscriptTurnTimings(steps)
		if len(timings) != userSteps {
			t.Fatalf("timing slot count %d != userSteps %d", len(timings), userSteps)
		}
		for _, tm := range timings {
			if tm.startedAtMs < 0 || tm.durationMs < 0 {
				t.Fatalf("negative timing %+v", tm)
			}
		}
	})
}

func writeTranscriptAtomic(path string, lines []string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "transcript-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	data := []byte(strings.Join(lines, "\n") + "\n")
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	for attempt := range 40 {
		err = os.Rename(tmp, path)
		if err == nil {
			return nil
		}
		if runtime.GOOS != "windows" || attempt == 39 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = os.Remove(tmp)
	return err
}

func stressChildLines(parentNative, prompt string) []string {
	return []string{
		fmt.Sprintf(`{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","content":"<SYSTEM_MESSAGE>\n[Message] sender=%s content=%s\n</SYSTEM_MESSAGE>"}`, parentNative, prompt),
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"Finished task."}`,
	}
}

func invokeCallLine(stepIdx int, role, prompt string) string {
	roleJSON, _ := json.Marshal(role)
	promptJSON, _ := json.Marshal(prompt)
	roleQuoted, _ := json.Marshal(string(roleJSON))
	promptQuoted, _ := json.Marshal(string(promptJSON))
	return fmt.Sprintf(`{"step_index":%d,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"invoke_subagent","args":{"Role":%s,"Prompt":%s}}]}`, stepIdx, roleQuoted, promptQuoted)
}

func createdSubagentLine(stepIdx int, plural bool, childIDs ...string) string {
	if plural {
		items := make([]string, 0, len(childIDs))
		for _, id := range childIDs {
			items = append(items, fmt.Sprintf(`{"conversationId":"%s"}`, id))
		}
		payload, _ := json.Marshal("Created the following subagents:\n[" + strings.Join(items, ",") + "]")
		return fmt.Sprintf(`{"step_index":%d,"source":"MODEL","type":"GENERIC","status":"DONE","content":%s}`, stepIdx, payload)
	}
	payload, _ := json.Marshal("Created the following subagent:\n{\"conversationId\":\"" + childIDs[0] + "\"}")
	return fmt.Sprintf(`{"step_index":%d,"source":"MODEL","type":"GENERIC","status":"DONE","content":%s}`, stepIdx, payload)
}

func TestSubagentConcurrentSpawnFlushReconcileNoCrossWire(t *testing.T) {
	type spec struct {
		callID string
		role   string
		prompt string
		native string
	}
	roles := []struct{ role, prompt string }{
		{"Backend Auditor", "Audit backend routes"},
		{"Android Auditor", "Audit android views"},
		{"Security Reviewer", "Review auth boundaries"},
		{"Perf Analyst", "Profile hot loops"},
		{"Docs Writer", "Update bilingual notes"},
	}

	for round := 0; round < 4; round++ {
		t.Run(fmt.Sprintf("round_%d", round), func(t *testing.T) {
			rng := rand.New(rand.NewSource(int64(100 + round)))
			root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
			parentNative := fmt.Sprintf("10000000-0000-4000-8000-%012x", round+1)
			parentPath, _ := transcriptPath(brain, parentNative)

			specs := make([]spec, len(roles))
			for i, rp := range roles {
				specs[i] = spec{
					callID: fmt.Sprintf("call-%d-%d", round, i),
					role:   rp.role,
					prompt: fmt.Sprintf("%s (round %d)", rp.prompt, round),
					native: fmt.Sprintf("2000%04x-0000-4000-8000-%012x", round+1, i+1),
				}
				childPath, _ := transcriptPath(brain, specs[i].native)
				if err := writeTranscriptAtomic(childPath, stressChildLines(parentNative, specs[i].prompt)); err != nil {
					t.Fatalf("write child transcript: %v", err)
				}
			}

			// Start with an initial user line so parent transcript exists before deferred calls arrive.
			parentLines := []string{
				`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-27T01:00:00Z","content":"run parallel"}`,
			}
			if err := writeTranscriptAtomic(parentPath, parentLines); err != nil {
				t.Fatalf("write initial parent transcript: %v", err)
			}

			r := New(context.Background(), filepath.Join(state, "no-agy"), root, state)
			defer r.Close()
			r.SetBrainDirs(brain)
			r.SetSubagentPollInterval(5 * time.Millisecond)
			r.SetSubagentStartupGrace(100 * time.Millisecond)

			c := &chat{
				record: record{ID: fmt.Sprintf("agy:stress-%d", round), Native: parentNative, Workspace: root},
				loaded: true,
				active: "turn-1",
				emit:   func(string, json.RawMessage) {},
			}
			r.mu.Lock()
			r.chats[c.ID] = c
			for _, sp := range specs {
				r.updateInvocationLocked(c, acp.Update{
					Kind: "tool_call", ToolCallID: sp.callID, TurnID: "turn-1",
					Status: "in_progress", Subagent: true, Role: sp.role,
				})
			}
			r.mu.Unlock()

			// Precompute shuffled orders and sleep jitters before launching goroutines
			// because math/rand.Rand is not safe for concurrent use.
			flushOrder := rng.Perm(len(specs))
			completeOrder := rng.Perm(len(specs))
			flushJitters := make([]time.Duration, len(specs))
			completeJitters := make([]time.Duration, len(specs))
			for i := range specs {
				flushJitters[i] = time.Duration(rng.Intn(4)) * time.Millisecond
				completeJitters[i] = time.Duration(rng.Intn(4)) * time.Millisecond
			}

			var flushMu sync.Mutex
			errCh := make(chan error, 16)
			var done atomic.Bool
			var wg sync.WaitGroup

			// Flusher: writes invoke_subagent calls and then flushes created subagent entries
			// (using plural batch entries on even rounds and out-of-order singular entries on odd rounds).
			wg.Add(1)
			go func() {
				defer wg.Done()
				flushMu.Lock()
				stepIdx := 1
				for _, idx := range flushOrder {
					sp := specs[idx]
					parentLines = append(parentLines, invokeCallLine(stepIdx, sp.role, sp.prompt))
					stepIdx++
				}
				if err := writeTranscriptAtomic(parentPath, parentLines); err != nil {
					flushMu.Unlock()
					errCh <- err
					return
				}
				flushMu.Unlock()

				if round%2 == 0 {
					time.Sleep(flushJitters[0])
					batch := []string{specs[flushOrder[0]].native, specs[flushOrder[1]].native}
					flushMu.Lock()
					parentLines = append(parentLines, createdSubagentLine(stepIdx, true, batch...))
					stepIdx++
					err := writeTranscriptAtomic(parentPath, parentLines)
					flushMu.Unlock()
					if err != nil {
						errCh <- err
						return
					}
					for i, idx := range flushOrder[2:] {
						time.Sleep(flushJitters[i+2])
						flushMu.Lock()
						parentLines = append(parentLines, createdSubagentLine(stepIdx, false, specs[idx].native))
						stepIdx++
						err := writeTranscriptAtomic(parentPath, parentLines)
						flushMu.Unlock()
						if err != nil {
							errCh <- err
							return
						}
					}
				} else {
					for i, idx := range flushOrder {
						time.Sleep(flushJitters[i])
						flushMu.Lock()
						parentLines = append(parentLines, createdSubagentLine(stepIdx, false, specs[idx].native))
						stepIdx++
						err := writeTranscriptAtomic(parentPath, parentLines)
						flushMu.Unlock()
						if err != nil {
							errCh <- err
							return
						}
					}
				}
			}()

			// Completer: emits tool_call_update completed in shuffled order concurrently with flushes.
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i, idx := range completeOrder {
					time.Sleep(completeJitters[i])
					sp := specs[idx]
					r.mu.Lock()
					r.updateInvocationLocked(c, acp.Update{
						Kind: "tool_call_update", ToolCallID: sp.callID, TurnID: "turn-1",
						Status: "completed", Subagent: true, Role: sp.role,
					})
					r.mu.Unlock()
				}
			}()

			// Concurrent reconciler, cached scanner, parent metadata read, and subagent read.
			wg.Add(1)
			go func() {
				defer wg.Done()
				parentReadParams := subagentTestParams(t, map[string]any{"thread_id": c.ID, "workspace": root, "include_turns": false})
				subReadParams := subagentTestParams(t, map[string]any{"thread_id": subagentPrefix + specs[0].native, "workspace": root, "include_turns": true, "limit": 10})
				for !done.Load() {
					r.reconcileParentSubagents(c)
					_, _, _ = r.scanParentSubagentsCached([]string{brain}, parentNative)
					if _, _, err := r.Handle(context.Background(), bridge.Command{
						Method: "threads/read",
						Params: parentReadParams,
					}, nil); err != nil {
						errCh <- err
						return
					}
					if _, _, err := r.Handle(context.Background(), bridge.Command{
						Method: "threads/read",
						Params: subReadParams,
					}, nil); err != nil && !strings.Contains(err.Error(), "not found") {
						errCh <- err
						return
					}
					time.Sleep(2 * time.Millisecond)
				}
			}()

			deadline := time.Now().Add(2 * time.Second)
			for {
				allBound := true
				r.mu.Lock()
				for _, sp := range specs {
					if r.subagents[subagentPrefix+sp.native].ToolCallID == "" {
						allBound = false
						break
					}
				}
				r.mu.Unlock()
				if allBound {
					break
				}
				if time.Now().After(deadline) {
					r.mu.Lock()
					snap := fmt.Sprintf("%+v", r.subagents)
					r.mu.Unlock()
					done.Store(true)
					wg.Wait()
					close(errCh)
					var errs []string
					for err := range errCh {
						errs = append(errs, err.Error())
					}
					t.Fatalf("timed out waiting for subagent bindings; subagents=%s errs=%v", snap, errs)
				}
				time.Sleep(10 * time.Millisecond)
			}
			done.Store(true)
			wg.Wait()

			close(errCh)
			for err := range errCh {
				t.Fatalf("concurrent error: %v", err)
			}

			r.mu.Lock()
			defer r.mu.Unlock()
			seenCalls := make(map[string]string, len(specs))
			for _, sp := range specs {
				ref, ok := r.subagents[subagentPrefix+sp.native]
				if !ok {
					t.Fatalf("missing subagent %s (%s)", sp.role, sp.native)
				}
				if ref.ToolCallID != sp.callID || ref.Role != sp.role {
					t.Fatalf("cross-wired %s: got ToolCallID=%q Role=%q, want ToolCallID=%q Role=%q",
						sp.native, ref.ToolCallID, ref.Role, sp.callID, sp.role)
				}
				if prev, dup := seenCalls[ref.ToolCallID]; dup {
					t.Fatalf("duplicate ToolCallID %q assigned to %s and %s", ref.ToolCallID, prev, sp.native)
				}
				seenCalls[ref.ToolCallID] = sp.native
			}
		})
	}
}

func TestSubagentFirstUnclaimedStressNoCrossWire(t *testing.T) {
	type spec struct {
		callID string
		role   string
		prompt string
		native string
	}

	root, brain, state := canonicalTestDir(t), t.TempDir(), t.TempDir()
	parentNative := "30000000-0000-4000-8000-000000000001"
	parentPath, _ := transcriptPath(brain, parentNative)

	specs := []spec{
		{"call-alpha", "Alpha", "Task Alpha", "31000000-0000-4000-8000-000000000001"},
		{"call-beta", "Beta", "Task Beta", "31000000-0000-4000-8000-000000000002"},
		{"call-gamma", "Gamma", "Task Gamma", "31000000-0000-4000-8000-000000000003"},
		{"call-delta", "Delta", "Task Delta", "31000000-0000-4000-8000-000000000004"},
		{"call-gen", "", "Task Generic", "31000000-0000-4000-8000-000000000005"},
	}
	for _, sp := range specs {
		childPath, _ := transcriptPath(brain, sp.native)
		if err := writeTranscriptAtomic(childPath, stressChildLines(parentNative, sp.prompt)); err != nil {
			t.Fatalf("write child %s: %v", sp.native, err)
		}
	}

	// Phase 1: flush ONLY Alpha, Beta, Gamma while Delta and Generic complete first.
	initialLines := []string{
		invokeCallLine(0, specs[0].role, specs[0].prompt),
		invokeCallLine(1, specs[1].role, specs[1].prompt),
		invokeCallLine(2, specs[2].role, specs[2].prompt),
		createdSubagentLine(3, true, specs[0].native, specs[1].native, specs[2].native),
	}
	if err := writeTranscriptAtomic(parentPath, initialLines); err != nil {
		t.Fatalf("write parent transcript: %v", err)
	}

	r := New(context.Background(), filepath.Join(state, "no-agy"), root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	r.SetSubagentPollInterval(5 * time.Millisecond)
	r.SetSubagentStartupGrace(100 * time.Millisecond)

	c := &chat{
		record: record{ID: "agy:first-unclaimed", Native: parentNative, Workspace: root},
		loaded: true,
		active: "turn-2",
		emit:   func(string, json.RawMessage) {},
	}
	r.mu.Lock()
	r.chats[c.ID] = c
	for _, sp := range specs {
		r.updateInvocationLocked(c, acp.Update{
			Kind: "tool_call", ToolCallID: sp.callID, TurnID: "turn-2",
			Status: "in_progress", Subagent: true, Role: sp.role,
		})
	}
	r.mu.Unlock()

	var stopProbe atomic.Bool
	probeErrCh := make(chan error, 8)
	var wg sync.WaitGroup

	// Complete Delta and Generic while Alpha/Beta/Gamma are still awaiting their own updates.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for _, idx := range []int{4, 3} {
			sp := specs[idx]
			r.mu.Lock()
			r.updateInvocationLocked(c, acp.Update{
				Kind: "tool_call_update", ToolCallID: sp.callID, TurnID: "turn-2",
				Status: "completed", Subagent: true, Role: sp.role,
			})
			r.mu.Unlock()
			time.Sleep(5 * time.Millisecond)
		}
	}()

	// Hammer reconcileParentSubagents and matchClaimedByReconcileLocked(allowGeneric=true)
	// concurrently while the 3 awaited siblings are still deferred.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stopProbe.Load() {
			r.reconcileParentSubagents(c)
			r.mu.Lock()
			if ref, ok := r.matchClaimedByReconcileLocked(c, "turn-2", "call-gen", "", nil, true); ok {
				r.mu.Unlock()
				probeErrCh <- fmt.Errorf("generic matched awaited sibling via reconcile: %+v", ref)
				return
			}
			if ref, ok := r.matchClaimedByReconcileLocked(c, "turn-2", "call-delta", "Delta", nil, true); ok {
				r.mu.Unlock()
				probeErrCh <- fmt.Errorf("mismatched role Delta matched awaited sibling: %+v", ref)
				return
			}
			r.mu.Unlock()
			time.Sleep(5 * time.Millisecond)
		}
	}()

	time.Sleep(150 * time.Millisecond)
	stopProbe.Store(true)
	wg.Wait()
	close(probeErrCh)
	for err := range probeErrCh {
		t.Fatal(err)
	}

	r.mu.Lock()
	for _, sp := range specs[:3] {
		if got := r.subagents[subagentPrefix+sp.native]; got.ToolCallID != "" {
			r.mu.Unlock()
			t.Fatalf("awaited sibling %s cross-wired before its own completion: %+v", sp.role, got)
		}
	}
	r.mu.Unlock()

	// Phase 2: flush Delta and Generic, then complete Alpha/Beta/Gamma in shuffled order.
	allLines := append(initialLines,
		invokeCallLine(4, specs[3].role, specs[3].prompt),
		invokeCallLine(5, "", specs[4].prompt),
		createdSubagentLine(6, false, specs[3].native),
		createdSubagentLine(7, false, specs[4].native),
	)
	if err := writeTranscriptAtomic(parentPath, allLines); err != nil {
		t.Fatalf("update parent transcript: %v", err)
	}
	rng := rand.New(rand.NewSource(42))
	for _, idx := range rng.Perm(3) {
		sp := specs[idx]
		r.mu.Lock()
		r.updateInvocationLocked(c, acp.Update{
			Kind: "tool_call_update", ToolCallID: sp.callID, TurnID: "turn-2",
			Status: "completed", Subagent: true, Role: sp.role,
		})
		r.mu.Unlock()
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		allBound := true
		r.mu.Lock()
		for _, sp := range specs {
			if r.subagents[subagentPrefix+sp.native].ToolCallID == "" {
				allBound = false
				break
			}
		}
		r.mu.Unlock()
		if allBound {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	r.mu.Lock()
	for _, sp := range specs {
		ref := r.subagents[subagentPrefix+sp.native]
		if ref.ToolCallID != sp.callID {
			r.mu.Unlock()
			t.Fatalf("final binding mismatch for %s (%s): got ToolCallID=%q Role=%q, want %q",
				sp.native, sp.role, ref.ToolCallID, ref.Role, sp.callID)
		}
	}
	r.mu.Unlock()

	// Phase 3: stress finishDeferredSubagentsLocked racing with late tool_call_update and reconcile.
	var turnWG sync.WaitGroup
	for i := 0; i < 10; i++ {
		turnID := fmt.Sprintf("turn-abort-%d", i)
		callID := fmt.Sprintf("call-abort-%d", i)
		r.mu.Lock()
		c.active = turnID
		r.updateInvocationLocked(c, acp.Update{
			Kind: "tool_call", ToolCallID: callID, TurnID: turnID,
			Status: "in_progress", Subagent: true, Role: "Abortable",
		})
		r.mu.Unlock()

		turnWG.Add(3)
		go func() {
			defer turnWG.Done()
			r.mu.Lock()
			r.finishDeferredSubagentsLocked(c, turnID, "interrupted")
			r.mu.Unlock()
		}()
		go func() {
			defer turnWG.Done()
			r.mu.Lock()
			r.updateInvocationLocked(c, acp.Update{
				Kind: "tool_call_update", ToolCallID: callID, TurnID: turnID,
				Status: "completed", Subagent: true, Role: "Abortable",
			})
			r.mu.Unlock()
		}()
		go func() {
			defer turnWG.Done()
			r.reconcileParentSubagents(c)
		}()
		turnWG.Wait()
	}
}

func TestCleanSingleLabelStripsInvalidUTF8(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "single invalid byte", in: "\xa6", want: "Antigravity subagent"},
		{name: "invalid byte with whitespace", in: " \xa6\r\n ", want: "Antigravity subagent"},
		{name: "invalid byte embedded in short label", in: "A\xa6B", want: "AB"},
		{name: "invalid prefix over limit", in: strings.Repeat("\xa6", 97) + "ok", want: "ok"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cleanSingleLabel(tc.in)
			if !utf8.ValidString(got) {
				t.Fatalf("cleanSingleLabel(%q) returned invalid UTF-8: %q", tc.in, got)
			}
			if got != tc.want {
				t.Fatalf("cleanSingleLabel(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestScanParentTranscriptDuplicateChildPreservesQueue(t *testing.T) {
	parentNative := "40000000-0000-4000-8000-000000000001"
	childA := "41000000-0000-4000-8000-000000000001"
	childB := "41000000-0000-4000-8000-000000000002"

	t.Run("named duplicate does not steal subsequent role", func(t *testing.T) {
		brain := t.TempDir()
		parentPath, _ := transcriptPath(brain, parentNative)
		lines := []string{
			invokeCallLine(0, "Alpha", "Do A"),
			invokeCallLine(1, "Beta", "Do B"),
			createdSubagentLine(2, false, childA),
			createdSubagentLine(3, false, childA),
			createdSubagentLine(4, false, childB),
		}
		if err := writeTranscriptAtomic(parentPath, lines); err != nil {
			t.Fatalf("write parent transcript: %v", err)
		}

		subs, _, _ := scanParentTranscript([]string{brain}, parentNative)
		if len(subs) != 2 {
			t.Fatalf("got %d subagents (%+v), want 2", len(subs), subs)
		}
		if subs[0].Native != childA || subs[0].Role != "Alpha" || subs[0].Prompt != "Do A" {
			t.Fatalf("subs[0] = %+v, want childA Alpha / Do A", subs[0])
		}
		if subs[1].Native != childB || subs[1].Role != "Beta" || subs[1].Prompt != "Do B" {
			t.Fatalf("subs[1] = %+v, want childB Beta / Do B", subs[1])
		}
	})

	t.Run("unnamed duplicate backfills matching prompt without shifting queue", func(t *testing.T) {
		brain := t.TempDir()
		parentPath, _ := transcriptPath(brain, parentNative)
		childAPath, _ := transcriptPath(brain, childA)
		if err := writeTranscriptAtomic(childAPath, stressChildLines(parentNative, "Do A")); err != nil {
			t.Fatalf("write childA transcript: %v", err)
		}
		lines := []string{
			createdSubagentLine(0, false, childA),
			invokeCallLine(1, "Beta", "Do B"),
			invokeCallLine(2, "Alpha", "Do A"),
			createdSubagentLine(3, false, childA),
			createdSubagentLine(4, false, childB),
		}
		if err := writeTranscriptAtomic(parentPath, lines); err != nil {
			t.Fatalf("write parent transcript: %v", err)
		}

		subs, _, _ := scanParentTranscript([]string{brain}, parentNative)
		if len(subs) != 2 {
			t.Fatalf("got %d subagents (%+v), want 2", len(subs), subs)
		}
		if subs[0].Native != childA || subs[0].Role != "Alpha" || subs[0].Prompt != "Do A" {
			t.Fatalf("subs[0] = %+v, want childA Alpha / Do A", subs[0])
		}
		if subs[1].Native != childB || subs[1].Role != "Beta" || subs[1].Prompt != "Do B" {
			t.Fatalf("subs[1] = %+v, want childB Beta / Do B", subs[1])
		}
	})

	t.Run("unnamed duplicate without prompt match does not steal subsequent role", func(t *testing.T) {
		brain := t.TempDir()
		parentPath, _ := transcriptPath(brain, parentNative)
		lines := []string{
			createdSubagentLine(0, false, childA),
			invokeCallLine(1, "Beta", "Do B"),
			createdSubagentLine(2, false, childA),
			createdSubagentLine(3, false, childB),
		}
		if err := writeTranscriptAtomic(parentPath, lines); err != nil {
			t.Fatalf("write parent transcript: %v", err)
		}

		subs, _, _ := scanParentTranscript([]string{brain}, parentNative)
		if len(subs) != 2 {
			t.Fatalf("got %d subagents (%+v), want 2", len(subs), subs)
		}
		if subs[0].Native != childA || subs[0].Role != "Antigravity subagent" || subs[0].Prompt != "" {
			t.Fatalf("subs[0] = %+v, want childA default role / empty prompt", subs[0])
		}
		if subs[1].Native != childB || subs[1].Role != "Beta" || subs[1].Prompt != "Do B" {
			t.Fatalf("subs[1] = %+v, want childB Beta / Do B", subs[1])
		}
	})
}
