package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
)

func TestNotificationContextEnricherAllRuntimes(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	wsCodex := filepath.Join(dir, "repo-codex")
	if _, err := convs.EnsureForThread("thr_codex_plan", "codex", wsCodex, "Plan thread"); err != nil {
		t.Fatal(err)
	}

	e := newNotificationContextEnricher(convs)
	var emitted []struct {
		method string
		params map[string]any
	}
	emit := e.WrapEmit(func(method string, params json.RawMessage) {
		var m map[string]any
		_ = json.Unmarshal(params, &m)
		emitted = append(emitted, struct {
			method string
			params map[string]any
		}{method, m})
	})

	// 1. Codex plan turn -> pending_plan + workspace + preview + reply_supported.
	emit("turn/started", json.RawMessage(`{"threadId":"thr_codex_plan","turn":{"id":"t1"}}`))
	emit("item/completed", json.RawMessage(`{"threadId":"thr_codex_plan","turnId":"t1","item":{"id":"plan-1","type":"plan","text":"Step 1:\nRefactor notifier\tfor pills"}}`))
	emit("turn/completed", json.RawMessage(`{"threadId":"thr_codex_plan","turn":{"id":"t1","status":"completed"}}`))

	gotPlanCtx := emitted[len(emitted)-1].params["notification_context"].(map[string]any)
	if gotPlanCtx["workspace"] != wsCodex || gotPlanCtx["reply_supported"] != true {
		t.Fatalf("unexpected plan workspace/reply: %+v", gotPlanCtx)
	}
	if !strings.Contains(gotPlanCtx["preview"].(string), "Refactor notifier for pills") {
		t.Fatalf("unexpected plan preview: %+v", gotPlanCtx)
	}
	pendingPlan := gotPlanCtx["pending_plan"].(map[string]any)
	if pendingPlan["turn_id"] != "t1" || pendingPlan["item_id"] != "plan-1" {
		t.Fatalf("unexpected pending_plan: %+v", pendingPlan)
	}

	// 2. Codex queued question turn -> queued_questions + question title preview.
	e.ObserveCommand(bridge.Command{Method: "turn/start", Params: json.RawMessage(`{"thread_id":"thr_codex_q","workspace":"/abs/proj"}`)})
	emit("turn/started", json.RawMessage(`{"threadId":"thr_codex_q","turn":{"id":"t2"}}`))
	emit("item/completed", json.RawMessage(`{"threadId":"thr_codex_q","turnId":"t2","item":{"id":"msg-q","type":"agentMessage","text":"Choose one:","questions":[{"title":"Keep or drop Open button?","options":["Drop it","Keep it"]}]}}`))
	emit("turn/completed", json.RawMessage(`{"threadId":"thr_codex_q","turn":{"id":"t2","status":"completed"}}`))

	gotQCtx := emitted[len(emitted)-1].params["notification_context"].(map[string]any)
	if gotQCtx["workspace"] != "/abs/proj" {
		t.Fatalf("expected tracked workspace /abs/proj, got %+v", gotQCtx["workspace"])
	}
	if gotQCtx["preview"] != "Keep or drop Open button?" {
		t.Fatalf("expected question title as preview, got %+v", gotQCtx["preview"])
	}
	queued := gotQCtx["queued_questions"].(map[string]any)
	if queued["item_id"] != "msg-q" || len(queued["questions"].([]any)) != 1 {
		t.Fatalf("unexpected queued_questions: %+v", queued)
	}

	// 3. Claude / OpenCode delta-only assistant text -> bounded single-line preview.
	e.ObserveResult(bridge.Command{Method: "threads/resume"}, map[string]any{"thread": map[string]any{"id": "cc:1", "cwd": "/repo/claude"}}, nil)
	emit("turn/started", json.RawMessage(`{"threadId":"cc:1","turn":{"id":"t3"}}`))
	emit("item/agentMessage/delta", json.RawMessage(`{"threadId":"cc:1","turnId":"t3","delta":"Done editing\nfiles. "}`))
	emit("item/agentMessage/delta", json.RawMessage(`{"threadId":"cc:1","turnId":"t3","delta":"Should we commit?"}`))
	emit("turn/completed", json.RawMessage(`{"threadId":"cc:1","turn":{"id":"t3","status":"completed"}}`))

	gotCC := emitted[len(emitted)-1].params["notification_context"].(map[string]any)
	if gotCC["workspace"] != "/repo/claude" || gotCC["preview"] != "Done editing files. Should we commit?" {
		t.Fatalf("unexpected claude notification_context: %+v", gotCC)
	}

	// 4. Failed / interrupted turn MUST NOT attach notification_context.
	emit("turn/started", json.RawMessage(`{"threadId":"cc:1","turn":{"id":"t4"}}`))
	emit("item/agentMessage/delta", json.RawMessage(`{"threadId":"cc:1","turnId":"t4","delta":"Partial text"}`))
	emit("turn/completed", json.RawMessage(`{"threadId":"cc:1","turn":{"id":"t4","status":"failed"}}`))
	if _, has := emitted[len(emitted)-1].params["notification_context"]; has {
		t.Fatalf("failed turn must not include notification_context: %+v", emitted[len(emitted)-1].params)
	}

	// 5. plan/resolved clears pending_plan before turn/completed.
	emit("turn/started", json.RawMessage(`{"threadId":"thr_codex_plan","turn":{"id":"t5"}}`))
	emit("item/completed", json.RawMessage(`{"threadId":"thr_codex_plan","turnId":"t5","item":{"id":"plan-5","type":"plan","text":"Plan text"}}`))
	emit("plan/resolved", json.RawMessage(`{"thread_id":"thr_codex_plan","plan_key":"t5:plan-5","action":"stay"}`))
	emit("turn/completed", json.RawMessage(`{"threadId":"thr_codex_plan","turn":{"id":"t5","status":"completed"}}`))
	gotCleared := emitted[len(emitted)-1].params["notification_context"].(map[string]any)
	if _, hasPlan := gotCleared["pending_plan"]; hasPlan {
		t.Fatalf("resolved plan must not remain pending: %+v", gotCleared)
	}

	// 6. Antigravity pass-through preserves pre-attached pending_plan and fills workspace if missing.
	emit("turn/completed", json.RawMessage(`{"threadId":"agy:7","turn":{"id":"t7","status":"completed"},"notification_context":{"reply_supported":true,"pending_plan":{"turn_id":"t7","item_id":"a7"},"preview":"AGY plan"}}`))
	gotAgy := emitted[len(emitted)-1].params["notification_context"].(map[string]any)
	if gotAgy["preview"] != "AGY plan" || gotAgy["pending_plan"].(map[string]any)["item_id"] != "a7" {
		t.Fatalf("antigravity notification_context pass-through altered unexpectedly: %+v", gotAgy)
	}

	// 7. Many completed turns on the same thread do not leak turnOrder or evict a concurrent active turn.
	emit("turn/started", json.RawMessage(`{"threadId":"cc:active","turn":{"id":"t-active"}}`))
	emit("item/agentMessage/delta", json.RawMessage(`{"threadId":"cc:active","turnId":"t-active","delta":"Still alive"}`))
	for i := 0; i < 265; i++ {
		emit("turn/started", json.RawMessage(`{"threadId":"cc:churn","turn":{"id":"c1"}}`))
		emit("turn/completed", json.RawMessage(`{"threadId":"cc:churn","turn":{"id":"c1","status":"completed"}}`))
	}
	emit("turn/completed", json.RawMessage(`{"threadId":"cc:active","turn":{"id":"t-active","status":"completed"}}`))
	gotActive := emitted[len(emitted)-1].params["notification_context"].(map[string]any)
	if gotActive["preview"] != "Still alive" {
		t.Fatalf("expected active turn preview after churn, got %+v", gotActive)
	}

	// 8. plan/resolved with source_thread_id (fresh action) clears the SOURCE thread's pending plan.
	emit("turn/started", json.RawMessage(`{"threadId":"thr_src_plan","turn":{"id":"t-src"}}`))
	emit("item/completed", json.RawMessage(`{"threadId":"thr_src_plan","turnId":"t-src","item":{"id":"plan-src","type":"plan","text":"Fresh plan"}}`))
	emit("plan/resolved", json.RawMessage(`{"source_thread_id":"thr_src_plan","thread_id":"thr_new_fresh","plan_key":"t-src:plan-src","action":"fresh"}`))
	emit("turn/completed", json.RawMessage(`{"threadId":"thr_src_plan","turn":{"id":"t-src","status":"completed"}}`))
	gotFreshCleared := emitted[len(emitted)-1].params["notification_context"].(map[string]any)
	if _, hasPlan := gotFreshCleared["pending_plan"]; hasPlan {
		t.Fatalf("expected fresh plan/resolved to clear source_thread_id pending_plan: %+v", gotFreshCleared)
	}

	// 9. Multi-part userMessage with queued reply in later part preserves queued_questions.
	emit("turn/started", json.RawMessage(`{"threadId":"thr_codex_q","turn":{"id":"t-multi"}}`))
	emit("item/completed", json.RawMessage(`{"threadId":"thr_codex_q","turnId":"t-multi","item":{"id":"msg-multi","type":"agentMessage","text":"Question","questions":[{"title":"Confirm?","options":["Yes"]}]}}`))
	emit("item/completed", json.RawMessage(`{"threadId":"thr_codex_q","turnId":"t-multi","item":{"id":"usr-multi","type":"userMessage","content":[{"text":"attached"},{"text":"<send_user_message_question_reply>ok</send_user_message_question_reply>"}]}}`))
	emit("turn/completed", json.RawMessage(`{"threadId":"thr_codex_q","turn":{"id":"t-multi","status":"completed"}}`))
	gotMulti := emitted[len(emitted)-1].params["notification_context"].(map[string]any)
	if _, hasQ := gotMulti["queued_questions"]; !hasQ {
		t.Fatalf("expected multi-part userMessage reply to preserve queued_questions: %+v", gotMulti)
	}
}

func TestNotificationContextEnricherConcurrentPlanResolutionRace(t *testing.T) {
	e := newNotificationContextEnricher(nil)
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				tid := fmt.Sprintf("thr-%d-%d", worker, i%4)
				turnID := fmt.Sprintf("turn-%d", i)
				itemID := fmt.Sprintf("plan-%d", i)
				_ = e.EnrichEvent("turn/started", json.RawMessage(fmt.Sprintf(`{"threadId":%q,"turn":{"id":%q}}`, tid, turnID)))
				_ = e.EnrichEvent("item/completed", json.RawMessage(fmt.Sprintf(`{"threadId":%q,"turnId":%q,"item":{"id":%q,"type":"plan","text":"concurrent plan"}}`, tid, turnID, itemID)))
				if i%2 == 0 {
					_ = e.EnrichEvent("plan/resolved", json.RawMessage(fmt.Sprintf(`{"source_thread_id":%q,"thread_id":"fresh","plan_key":"%s:%s"}`, tid, turnID, itemID)))
				} else {
					p, _ := json.Marshal(map[string]string{"thread_id": tid, "turn_id": turnID, "item_id": itemID})
					e.ObserveResult(bridge.Command{Method: "plans/respond", Params: p}, map[string]any{"action": "implement"}, nil)
				}
				_ = e.EnrichEvent("turn/completed", json.RawMessage(fmt.Sprintf(`{"threadId":%q,"turn":{"id":%q,"status":"completed"}}`, tid, turnID)))
			}
		}(g)
	}
	wg.Wait()
}

func TestNotificationContextEnricherMarksCodexSubagentsAndSkipsContext(t *testing.T) {
	e := newNotificationContextEnricher(nil)
	var emitted []struct {
		method string
		params map[string]any
	}
	emit := e.WrapEmit(func(method string, params json.RawMessage) {
		var m map[string]any
		_ = json.Unmarshal(params, &m)
		emitted = append(emitted, struct {
			method string
			params map[string]any
		}{method, m})
	})

	const subFromActivity = "01a25e59-7fe1-7b81-a174-cdb836c2b721"
	const subFromThreadStarted = "01a25e59-8888-7b81-a174-111111111111"
	const subFromHistory = "01a25e59-9999-7b81-a174-222222222222"

	// 1. Announced via projected agentActivity item.
	emit("item/completed", json.RawMessage(`{"threadId":"parent-1","turnId":"t0","item":{"id":"act-1","type":"agentActivity","targets":[{"id":"`+subFromActivity+`","status":"running","openable":true}]}}`))
	emit("turn/started", json.RawMessage(`{"threadId":"`+subFromActivity+`","turn":{"id":"sub-t1"}}`))
	emit("item/completed", json.RawMessage(`{"threadId":"`+subFromActivity+`","turnId":"sub-t1","item":{"id":"m1","type":"agentMessage","text":"Subagent finished cleanly"}}`))
	emit("turn/completed", json.RawMessage(`{"threadId":"`+subFromActivity+`","turn":{"id":"sub-t1","status":"completed"}}`))
	emit("decision/required", json.RawMessage(`{"decision_id":"dec-sub","threadId":"`+subFromActivity+`","method":"item/commandExecution/requestApproval"}`))

	if len(emitted) < 2 {
		t.Fatalf("expected events, got %d", len(emitted))
	}
	tcParams := emitted[len(emitted)-2].params
	if tcParams["is_subagent"] != true {
		t.Fatalf("expected is_subagent=true on subagent turn/completed, got %+v", tcParams)
	}
	if _, hasCtx := tcParams["notification_context"]; hasCtx {
		t.Fatalf("subagent turn/completed must omit notification_context, got %+v", tcParams)
	}
	decParams := emitted[len(emitted)-1].params
	if decParams["is_subagent"] != true {
		t.Fatalf("expected is_subagent=true on subagent decision/required, got %+v", decParams)
	}

	// 2. Announced via thread/started source.subagent.
	emit("thread/started", json.RawMessage(`{"thread":{"id":"`+subFromThreadStarted+`","cwd":"/repo/app","source":{"subagent":{"thread_spawn":{"parent_thread_id":"parent-1"}}}}}`))
	emit("error", json.RawMessage(`{"threadId":"`+subFromThreadStarted+`","turnId":"t-err","willRetry":false,"error":{"message":"boom"}}`))
	errParams := emitted[len(emitted)-1].params
	if errParams["is_subagent"] != true {
		t.Fatalf("expected is_subagent=true on thread/started subagent error, got %+v", errParams)
	}

	// 3. Announced via threads/read historical agent_activity.
	e.ObserveResult(
		bridge.Command{Method: "threads/read"},
		map[string]any{
			"thread": map[string]any{"id": "parent-1", "cwd": "/repo/app"},
			"messages": []map[string]any{
				{
					"id":   "act-hist",
					"role": "agent_activity",
					"activity_item": map[string]any{
						"type":    "agentActivity",
						"targets": []map[string]any{{"id": subFromHistory, "status": "completed"}},
					},
				},
			},
		},
		nil,
	)
	emit("turn/completed", json.RawMessage(`{"threadId":"`+subFromHistory+`","turn":{"id":"t-hist","status":"completed"}}`))
	histParams := emitted[len(emitted)-1].params
	if histParams["is_subagent"] != true {
		t.Fatalf("expected is_subagent=true for threads/read subagent, got %+v", histParams)
	}

	// 4. Normal Codex root thread is NOT marked as subagent and gets workspace notification_context.
	emit("thread/started", json.RawMessage(`{"thread":{"id":"01a25e59-0000-7000-8000-000000000001","cwd":"/repo/app","source":"cli"}}`))
	emit("turn/completed", json.RawMessage(`{"threadId":"01a25e59-0000-7000-8000-000000000001","turn":{"id":"t-root","status":"completed"}}`))
	rootParams := emitted[len(emitted)-1].params
	if _, hasFlag := rootParams["is_subagent"]; hasFlag {
		t.Fatalf("root thread must not be tagged is_subagent, got %+v", rootParams)
	}
	rootCtx, _ := rootParams["notification_context"].(map[string]any)
	if rootCtx == nil || rootCtx["workspace"] != "/repo/app" {
		t.Fatalf("expected workspace /repo/app on root thread, got %+v", rootParams)
	}

	// 5. Subsequent thread/updated without source.subagent stays subagent and must NOT overwrite workspace; null subagent is ignored.
	emit("thread/updated", json.RawMessage(`{"thread":{"id":"`+subFromThreadStarted+`","cwd":"/repo/leaked"}}`))
	emit("thread/started", json.RawMessage(`{"thread":{"id":"01a25e59-0000-7000-8000-000000000002","cwd":"/repo/non-sub","source":{"subagent":null}}}`))
	emit("turn/completed", json.RawMessage(`{"threadId":"`+subFromThreadStarted+`","turn":{"id":"t-after","status":"completed"}}`))
	afterParams := emitted[len(emitted)-1].params
	if afterParams["is_subagent"] != true {
		t.Fatalf("expected subagent identity preserved across thread/updated, got %+v", afterParams)
	}
	if _, hasCtx := afterParams["notification_context"]; hasCtx {
		t.Fatalf("subagent must never regain notification_context after thread/updated, got %+v", afterParams)
	}

	// 6. bridge.EncodeEvent round-trip preserves is_subagent:true on error events.
	rawErr := e.EnrichEvent("error", json.RawMessage(`{"threadId":"`+subFromThreadStarted+`","turnId":"t-err2","willRetry":false,"error":{"message":"subagent error"}}`))
	wireErr, err := bridge.EncodeEvent("error", rawErr)
	if err != nil {
		t.Fatalf("bridge.EncodeEvent(error): %v", err)
	}
	if !strings.Contains(string(wireErr), `"is_subagent":true`) {
		t.Fatalf("expected wire error event to preserve is_subagent=true, got %s", string(wireErr))
	}
}
