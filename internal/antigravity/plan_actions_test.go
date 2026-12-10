package antigravity

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/execution"
)

func TestPlanRespondImplementSwitchesOutOfPlanModeAndStartsTurn(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, bin, state := stage3RouterFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := New(ctx, bin, root, state)
	defer r.Close()

	var eventsMu sync.Mutex
	var events []string
	emit := func(method string, params json.RawMessage) {
		eventsMu.Lock()
		events = append(events, method+":"+string(params))
		eventsMu.Unlock()
	}

	rawStart, handled, err := r.Handle(ctx, bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, emit)
	if err != nil || !handled {
		t.Fatalf("start: handled=%v err=%v", handled, err)
	}
	id := rawStart.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// Switch to plan mode and record a completed plan message.
	modeParams, _ := json.Marshal(map[string]string{"thread_id": id, "id": "mode", "value": "plan"})
	if _, _, err := r.Handle(ctx, bridge.Command{Method: "threads/options/set", Params: modeParams}, emit); err != nil {
		t.Fatalf("set plan mode: %v", err)
	}
	r.mu.Lock()
	r.chats[id].messages = append(r.chats[id].messages, message{ID: "assistant-turn1-0", Role: "assistant", Turn: "turn1", Text: "## Plan\n1. Build feature"})
	r.mu.Unlock()

	respondParams, _ := json.Marshal(map[string]string{
		"thread_id": id,
		"turn_id":   "turn1",
		"item_id":   "assistant-turn1-0",
		"action":    "implement",
	})
	resp, handled, err := r.Handle(ctx, bridge.Command{Method: "plans/respond", Params: respondParams}, emit)
	if err != nil || !handled {
		t.Fatalf("plans/respond implement: handled=%v err=%v", handled, err)
	}
	m := resp.(map[string]any)
	if m["action"] != "implement" || m["thread_id"] != id {
		t.Fatalf("unexpected response: %#v", m)
	}

	// Verify duplicate claim is rejected.
	if _, _, err := r.Handle(ctx, bridge.Command{Method: "plans/respond", Params: respondParams}, emit); err == nil {
		t.Fatal("expected duplicate plan claim to fail")
	}

	// Wait briefly for the dispatched turn to complete and verify mode switched to default.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		active := r.chats[id].active
		mode := r.chats[id].Mode
		r.mu.Unlock()
		if active == "" && mode == "default" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.mu.Lock()
	gotMode := r.chats[id].Mode
	r.mu.Unlock()
	if gotMode != "default" {
		t.Fatalf("expected mode=default after implement, got %q", gotMode)
	}
	eventsMu.Lock()
	joined := strings.Join(events, "\n")
	eventsMu.Unlock()
	if !strings.Contains(joined, "plan/resolved:") || !strings.Contains(joined, "Implement the plan.") {
		t.Fatalf("expected plan/resolved and dispatched prompt in events, got:\n%s", joined)
	}
}

func TestPlanRespondStayDismissesWithoutLeavingPlanMode(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, bin, state := stage3RouterFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := New(ctx, bin, root, state)
	defer r.Close()

	rawStart, _, err := r.Handle(ctx, bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := rawStart.(map[string]any)["thread"].(map[string]any)["id"].(string)
	modeParams, _ := json.Marshal(map[string]string{"thread_id": id, "id": "mode", "value": "plan"})
	if _, _, err := r.Handle(ctx, bridge.Command{Method: "threads/options/set", Params: modeParams}, nil); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.chats[id].messages = append(r.chats[id].messages, message{ID: "plan-msg", Role: "assistant", Turn: "t1", Text: "Plan steps"})
	r.mu.Unlock()

	stayParams, _ := json.Marshal(map[string]string{"thread_id": id, "turn_id": "t1", "item_id": "plan-msg", "action": "stay"})
	resp, handled, err := r.Handle(ctx, bridge.Command{Method: "plans/respond", Params: stayParams}, nil)
	if err != nil || !handled {
		t.Fatalf("stay: handled=%v err=%v", handled, err)
	}
	if resp.(map[string]any)["action"] != "stay" {
		t.Fatalf("unexpected stay response: %#v", resp)
	}
	r.mu.Lock()
	mode := r.chats[id].Mode
	r.mu.Unlock()
	if mode != "plan" {
		t.Fatalf("expected mode to remain plan on stay, got %q", mode)
	}
}

func TestPlanRespondFreshPreservesModelAndThinking(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, bin, state := stage3RouterFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := New(ctx, bin, root, state)
	defer r.Close()

	startParams, _ := json.Marshal(map[string]string{
		"agent":  "antigravity",
		"model":  "fixture-alt",
		"effort": "low",
		"mode":   "plan",
	})
	rawStart, _, err := r.Handle(ctx, bridge.Command{Method: "threads/start", Params: startParams}, nil)
	if err != nil {
		t.Fatal(err)
	}
	srcID := rawStart.(map[string]any)["thread"].(map[string]any)["id"].(string)
	r.mu.Lock()
	r.chats[srcID].messages = append(r.chats[srcID].messages, message{ID: "plan-fresh", Role: "assistant", Turn: "t1", Text: "1. Do step"})
	r.mu.Unlock()

	respParams, _ := json.Marshal(map[string]string{
		"thread_id": srcID,
		"turn_id":   "t1",
		"item_id":   "plan-fresh",
		"action":    "fresh",
	})
	resp, _, err := r.Handle(ctx, bridge.Command{Method: "plans/respond", Params: respParams}, nil)
	if err != nil {
		t.Fatalf("fresh failed: %v", err)
	}
	freshID := resp.(map[string]any)["thread_id"].(string)
	if freshID == "" || freshID == srcID {
		t.Fatalf("unexpected fresh id: %q", freshID)
	}
	r.mu.Lock()
	fresh := r.chats[freshID]
	r.mu.Unlock()
	if fresh.Model != "fixture-alt" || fresh.Thinking != "low" {
		t.Fatalf("expected fresh session to preserve model/thinking, got model=%q thinking=%q", fresh.Model, fresh.Thinking)
	}
}

func TestFinishTurnEmitsNotificationContextForPlanAndDefaultModes(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, bin, state := stage3RouterFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := New(ctx, bin, root, state)
	defer r.Close()

	var events []struct {
		method string
		params map[string]any
	}
	emit := func(method string, raw json.RawMessage) {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		events = append(events, struct {
			method string
			params map[string]any
		}{method, p})
	}

	rawPlanStart, _, err := r.Handle(ctx, bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity","mode":"plan"}`)}, emit)
	if err != nil {
		t.Fatal(err)
	}
	planID := rawPlanStart.(map[string]any)["thread"].(map[string]any)["id"].(string)

	r.mu.Lock()
	cPlan := r.chats[planID]
	cPlan.active = "turn-plan"
	cPlan.messages = append(cPlan.messages, message{ID: "msg-plan", Role: "assistant", Turn: "turn-plan", Text: "1. Build pills\n2. Ship APK"})
	r.finishLocked(cPlan, "turn-plan", turnOutcome{status: "completed"})
	r.mu.Unlock()

	if len(events) == 0 || events[len(events)-1].method != "turn/completed" {
		t.Fatalf("expected turn/completed event, got %+v", events)
	}
	notifPlan := events[len(events)-1].params["notification_context"].(map[string]any)
	if notifPlan["workspace"] != root || notifPlan["reply_supported"] != true {
		t.Fatalf("unexpected plan notification_context: %+v", notifPlan)
	}
	if notifPlan["pending_plan"].(map[string]any)["item_id"] != "msg-plan" {
		t.Fatalf("expected pending_plan msg-plan, got %+v", notifPlan["pending_plan"])
	}

	rawDefStart, _, err := r.Handle(ctx, bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity","mode":"default"}`)}, emit)
	if err != nil {
		t.Fatal(err)
	}
	defID := rawDefStart.(map[string]any)["thread"].(map[string]any)["id"].(string)

	r.mu.Lock()
	cDef := r.chats[defID]
	cDef.active = "turn-def"
	cDef.messages = append(cDef.messages, message{ID: "msg-def", Role: "assistant", Turn: "turn-def", Text: "Ready to test?"})
	r.finishLocked(cDef, "turn-def", turnOutcome{status: "completed"})
	r.mu.Unlock()

	notifDef := events[len(events)-1].params["notification_context"].(map[string]any)
	if _, hasPlan := notifDef["pending_plan"]; hasPlan {
		t.Fatalf("default mode must not include pending_plan: %+v", notifDef)
	}
	if notifDef["preview"] != "Ready to test?" {
		t.Fatalf("expected preview in default mode, got %+v", notifDef["preview"])
	}
}

func TestDefaultTurnSwitchingToPlanModeNeverBecomesPlanProposal(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, bin, state := stage3RouterFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := New(ctx, bin, root, state)
	defer r.Close()

	var events []struct {
		method string
		params map[string]any
	}
	emit := func(method string, raw json.RawMessage) {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		events = append(events, struct {
			method string
			params map[string]any
		}{method, p})
	}

	rawStart, _, err := r.Handle(ctx, bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity","mode":"default"}`)}, emit)
	if err != nil {
		t.Fatal(err)
	}
	id := rawStart.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// Run a real turn while mode == "default".
	if _, _, err := r.Handle(ctx, bridge.Command{Method: "turn/start", Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"text":"say hello"}`)}, emit); err != nil {
		t.Fatal(err)
	}
	waitForTurnDone := func(turnSeqIdx int) {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			r.mu.Lock()
			busy := r.chats[id].active != ""
			r.mu.Unlock()
			if !busy && len(events) > turnSeqIdx {
				for _, ev := range events[turnSeqIdx:] {
					if ev.method == "turn/completed" {
						return
					}
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("timed out waiting for turn/completed")
	}
	waitForTurnDone(0)

	// Switch session mode to Plan while idle — the completed Default reply must NOT become a plan_proposal.
	modePlan, _ := json.Marshal(map[string]string{"thread_id": id, "id": "mode", "value": "plan"})
	if _, _, err := r.Handle(ctx, bridge.Command{Method: "threads/options/set", Params: modePlan}, emit); err != nil {
		t.Fatal(err)
	}
	readRaw, _, err := r.Handle(ctx, bridge.Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"include_turns":true}`)}, emit)
	if err != nil {
		t.Fatal(err)
	}
	readBytes, _ := json.Marshal(readRaw)
	if strings.Contains(string(readBytes), `"plan_proposal":true`) {
		t.Fatalf("expected default-mode reply NOT to have plan_proposal:true after toggling to Plan mode, got %s", string(readBytes))
	}

	// Now run a real turn in Plan mode: plan_proposal=true and pending_plan must appear.
	eventOffset := len(events)
	if _, _, err := r.Handle(ctx, bridge.Command{Method: "turn/start", Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"text":"make a plan"}`)}, emit); err != nil {
		t.Fatal(err)
	}
	waitForTurnDone(eventOffset)

	var lastPlanCtx map[string]any
	for i := len(events) - 1; i >= eventOffset; i-- {
		if events[i].method == "turn/completed" {
			lastPlanCtx, _ = events[i].params["notification_context"].(map[string]any)
			break
		}
	}
	pending, _ := lastPlanCtx["pending_plan"].(map[string]any)
	if pending == nil || pending["item_id"] == "" {
		t.Fatalf("expected pending_plan on Plan-mode turn/completed, got %+v", lastPlanCtx)
	}

	readPlanRaw, _, err := r.Handle(ctx, bridge.Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"include_turns":true}`)}, emit)
	if err != nil {
		t.Fatal(err)
	}
	readPlanBytes, _ := json.Marshal(readPlanRaw)
	if !strings.Contains(string(readPlanBytes), `"plan_proposal":true`) {
		t.Fatalf("expected Plan-mode reply to have plan_proposal:true, got %s", string(readPlanBytes))
	}

	// Respond with "stay": threads/read must reflect plan_handled:true.
	respondParams, _ := json.Marshal(map[string]any{
		"thread_id": id,
		"turn_id":   pending["turn_id"],
		"item_id":   pending["item_id"],
		"action":    "stay",
	})
	if _, _, err := r.Handle(ctx, bridge.Command{Method: "plans/respond", Params: respondParams}, emit); err != nil {
		t.Fatal(err)
	}
	readHandledRaw, _, err := r.Handle(ctx, bridge.Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"include_turns":true}`)}, emit)
	if err != nil {
		t.Fatal(err)
	}
	readHandledBytes, _ := json.Marshal(readHandledRaw)
	if !strings.Contains(string(readHandledBytes), `"plan_handled":true`) {
		t.Fatalf("expected resolved Plan reply to have plan_handled:true, got %s", string(readHandledBytes))
	}
}

type recordingPlanTurnHooks struct {
	mu     sync.Mutex
	before []execution.TurnEvent
	after  []execution.TurnEvent
}

func (h *recordingPlanTurnHooks) BeforeTurnStart(_ context.Context, ev execution.TurnEvent) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.before = append(h.before, ev)
	return nil
}

func (h *recordingPlanTurnHooks) AfterTurnComplete(_ context.Context, ev execution.TurnEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.after = append(h.after, ev)
}

func TestPlanRespondFiresCoordinatorTurnHooksForImplementAndFresh(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, bin, state := stage3RouterFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	hooks := &recordingPlanTurnHooks{}
	coord := execution.NewCoordinator()
	coord.SetHooks(hooks)

	r := New(ctx, bin, root, state)
	defer r.Close()
	r.SetExecutionCoordinator(coord)

	emit := func(string, json.RawMessage) {}
	rawStart, handled, err := r.Handle(ctx, bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, emit)
	if err != nil || !handled {
		t.Fatalf("start: handled=%v err=%v", handled, err)
	}
	id := rawStart.(map[string]any)["thread"].(map[string]any)["id"].(string)

	modeParams, _ := json.Marshal(map[string]string{"thread_id": id, "id": "mode", "value": "plan"})
	if _, _, err := r.Handle(ctx, bridge.Command{Method: "threads/options/set", Params: modeParams}, emit); err != nil {
		t.Fatalf("set plan mode: %v", err)
	}
	r.mu.Lock()
	r.chats[id].messages = append(r.chats[id].messages,
		message{ID: "assistant-t1-0", Role: "assistant", Turn: "t1", Text: "## Plan\n1. First"},
		message{ID: "assistant-t2-0", Role: "assistant", Turn: "t2", Text: "## Plan\n1. Fresh"},
	)
	r.mu.Unlock()

	waitIdle := func(chatID string) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			r.mu.Lock()
			active := r.chats[chatID].active
			r.mu.Unlock()
			if active == "" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		// AfterTurnComplete executes outside r.mu right after r.finish; wait briefly for delivery.
		for i := 0; i < 40; i++ {
			hooks.mu.Lock()
			done := false
			for _, ev := range hooks.after {
				if ev.ThreadID == chatID {
					done = true
					break
				}
			}
			hooks.mu.Unlock()
			if done {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for AfterTurnComplete on %s", chatID)
	}

	implParams, _ := json.Marshal(map[string]string{"thread_id": id, "turn_id": "t1", "item_id": "assistant-t1-0", "action": "implement"})
	if _, _, err := r.Handle(ctx, bridge.Command{Method: "plans/respond", Params: implParams}, emit); err != nil {
		t.Fatalf("plans/respond implement: %v", err)
	}
	waitIdle(id)

	freshParams, _ := json.Marshal(map[string]string{"thread_id": id, "turn_id": "t2", "item_id": "assistant-t2-0", "action": "fresh"})
	freshRaw, _, err := r.Handle(ctx, bridge.Command{Method: "plans/respond", Params: freshParams}, emit)
	if err != nil {
		t.Fatalf("plans/respond fresh: %v", err)
	}
	freshID := freshRaw.(map[string]any)["thread_id"].(string)
	if freshID == "" || freshID == id {
		t.Fatalf("expected distinct fresh thread_id, got %q", freshID)
	}
	waitIdle(freshID)

	hooks.mu.Lock()
	defer hooks.mu.Unlock()
	if len(hooks.before) != 2 || len(hooks.after) != 2 {
		t.Fatalf("expected 2 before + 2 after hooks, got before=%+v after=%+v", hooks.before, hooks.after)
	}
	if hooks.before[0].ThreadID != id || hooks.before[1].ThreadID != freshID {
		t.Fatalf("unexpected hook thread IDs: before=%+v", hooks.before)
	}
	if hooks.before[0].Workspace != root || hooks.before[1].Workspace != root {
		t.Fatalf("unexpected workspaces: before=%+v", hooks.before)
	}
}
