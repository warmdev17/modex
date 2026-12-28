package goal

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
)

func TestParseApplyAdvanceAndBridgeEncoding(t *testing.T) {
	if _, err := ParseSetParams(map[string]json.RawMessage{"thread_id": json.RawMessage(`"t1"`)}); err == nil {
		t.Fatal("expected empty update error")
	}
	if _, err := ParseSetParams(map[string]json.RawMessage{"objective": json.RawMessage(`"x"`), "extra": json.RawMessage(`1`)}); err == nil {
		t.Fatal("expected unknown parameter error")
	}
	if err := ValidateReadOnlyParams(map[string]json.RawMessage{"thread_id": json.RawMessage(`"t1"`), "bad": json.RawMessage(`true`)}); err == nil {
		t.Fatal("expected unknown parameter error for read-only params")
	}

	req, err := ParseSetParams(map[string]json.RawMessage{
		"thread_id":    json.RawMessage(`"agy:1"`),
		"objective":    json.RawMessage(`"  Ship feature  "`),
		"token_budget": json.RawMessage(`1000`),
	})
	if err != nil {
		t.Fatalf("ParseSetParams: %v", err)
	}
	g, err := ApplySet(nil, req, 100)
	if err != nil {
		t.Fatalf("ApplySet create: %v", err)
	}
	if g.Objective != "Ship feature" || g.Status != "active" || g.Gen != 1 || g.TokenBudget == nil || *g.TokenBudget != 1000 {
		t.Fatalf("unexpected created goal: %+v", g)
	}

	// Turn 1: partial progress -> continue with same gen.
	cont, gen := AdvanceAfterTurn(g, "completed", 600, 1500, "Step 1 done", true, 102)
	if !cont || gen != 1 || g.TokensUsed != 600 || g.TimeUsedSeconds != 1 || g.Status != "active" {
		t.Fatalf("unexpected after turn 1: cont=%v gen=%d goal=%+v", cont, gen, g)
	}

	// Verify bridge.EncodeEvent accepts EventPayload cleanly.
	rawEv, _ := json.Marshal(EventPayload("agy:1", "turn-1", g))
	enc, err := bridge.EncodeEvent("thread/goal/updated", rawEv)
	if err != nil || !strings.Contains(string(enc), `"tokensUsed":600`) || !strings.Contains(string(enc), `"tokenBudget":1000`) {
		t.Fatalf("bridge.EncodeEvent failed: err=%v enc=%s", err, enc)
	}

	// Turn 2: exceeds budget -> budgetLimited.
	cont, _ = AdvanceAfterTurn(g, "completed", 500, 400, "Still working", true, 103)
	if cont || g.Status != "budgetLimited" || g.TokensUsed != 1100 || g.TimeUsedSeconds != 2 {
		t.Fatalf("expected budgetLimited, got cont=%v goal=%+v", cont, g)
	}

	// Resuming without raising budget fails and leaves g untouched.
	resumeReq, _ := ParseSetParams(map[string]json.RawMessage{"status": json.RawMessage(`"active"`)})
	if _, err := ApplySet(g, resumeReq, 104); err == nil {
		t.Fatal("expected error resuming with exhausted budget")
	}

	// Raising budget & resuming resets AutoTurns and bumps Gen.
	g.AutoTurns = 5
	raiseReq, _ := ParseSetParams(map[string]json.RawMessage{"status": json.RawMessage(`"active"`), "token_budget": json.RawMessage(`2000`)})
	g2, err := ApplySet(g, raiseReq, 105)
	if err != nil {
		t.Fatalf("ApplySet resume: %v", err)
	}
	if g2.Status != "active" || g2.AutoTurns != 0 || g2.Gen <= g.Gen {
		t.Fatalf("unexpected resumed goal: %+v", g2)
	}

	// Complete marker transitions cleanly to complete.
	cont, _ = AdvanceAfterTurn(g2, "completed", 100, 1000, "All set. [GOAL_COMPLETE]", true, 106)
	if cont || g2.Status != "complete" {
		t.Fatalf("expected complete, got cont=%v goal=%+v", cont, g2)
	}

	// Interrupted -> paused; failed -> blocked; max auto turns -> paused.
	gInt := &Record{Objective: "x", Status: "active", Gen: 1}
	if cont, _ := AdvanceAfterTurn(gInt, "interrupted", 0, 500, "", true, 107); cont || gInt.Status != "paused" {
		t.Fatalf("expected paused on interrupt: %+v", gInt)
	}
	gFail := &Record{Objective: "x", Status: "active", Gen: 1}
	if cont, _ := AdvanceAfterTurn(gFail, "failed", 0, 500, "", true, 108); cont || gFail.Status != "blocked" {
		t.Fatalf("expected blocked on failure: %+v", gFail)
	}
	gCap := &Record{Objective: "x", Status: "active", AutoTurns: MaxAutoTurns, Gen: 1}
	if cont, _ := AdvanceAfterTurn(gCap, "completed", 0, 500, "more", true, 109); cont || gCap.Status != "paused" {
		t.Fatalf("expected paused at max auto turns: %+v", gCap)
	}
}

func TestNormalizeOnLoadPausesInterruptedActiveGoal(t *testing.T) {
	if NormalizeOnLoad(nil) {
		t.Fatal("expected nil record unchanged")
	}

	active := &Record{Objective: "Keep going", Status: "active", AutoTurns: 4, Gen: 0, UpdatedAt: 10}
	if !NormalizeOnLoad(active) {
		t.Fatal("expected active goal mutated on cold load")
	}
	if active.Status != "paused" || active.AutoTurns != 0 || active.Gen < 2 || active.UpdatedAt <= 10 {
		t.Fatalf("unexpected normalized active goal: %+v", active)
	}

	for _, status := range []string{"paused", "blocked", "complete", "usageLimited", "budgetLimited"} {
		g := &Record{Objective: "Stay", Status: status, Gen: 3, UpdatedAt: 50}
		if NormalizeOnLoad(g) {
			t.Fatalf("expected status %q unchanged", status)
		}
		if g.Status != status || g.Gen != 3 || g.UpdatedAt != 50 {
			t.Fatalf("unexpected mutation for %q: %+v", status, g)
		}
	}
}
