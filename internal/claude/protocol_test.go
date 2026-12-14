package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
)

func TestParseResultEnvelopeTolerantDecoding(t *testing.T) {
	// Fractional duration_ms & object entries in errors must still parse cleanly.
	raw := []byte(`{"type":"result","subtype":"error_during_execution","is_error":true,"duration_ms":123.75,"num_turns":2.0,"result":{"msg":"boom"},"errors":[{"code":500},"plain error"]}`)
	res := parseResultEnvelope(raw)
	if !res.IsError || res.Subtype != "error_during_execution" || res.DurationMs != 123 || res.NumTurns != 2 {
		t.Fatalf("unexpected tolerant parse: %+v", res)
	}
	if len(res.Errors) != 2 || res.Errors[1] != "plain error" || !strings.Contains(res.Result, "boom") {
		t.Fatalf("unexpected tolerant errors/result: %+v", res)
	}

	// Completely broken JSON falls back to an error envelope instead of dropping completion.
	broken := parseResultEnvelope([]byte(`{not valid json`))
	if !broken.IsError || broken.Subtype != "error" || broken.Result == "" {
		t.Fatalf("expected fallback error envelope, got %+v", broken)
	}
}

func TestProjectInitCommandsPayloadCap(t *testing.T) {
	cmds := make([]InitCommand, 0, 500)
	longDesc := strings.Repeat("description text ", 60)
	for i := 0; i < 500; i++ {
		cmds = append(cmds, InitCommand{
			Name:         "cmd-" + string(rune('a'+(i%26))) + "-" + strings.Repeat("x", 20) + json.Number(strings.Repeat("1", i%5+1)).String(),
			Description:  longDesc,
			ArgumentHint: "[arg1] [arg2]",
		})
	}
	// Ensure unique names.
	for i := range cmds {
		cmds[i].Name = "cmd-" + strings.ReplaceAll(strings.TrimSpace(filepath.Base(t.Name())), " ", "") + "-" + string(rune('a'+(i/26)%26)) + string(rune('a'+i%26))
	}
	projected := projectInitCommands(cmds)
	if len(projected) == 0 || len(projected) >= len(cmds) {
		t.Fatalf("expected payload cap to truncate huge catalog, got %d of %d", len(projected), len(cmds))
	}
	encoded, err := json.Marshal(map[string]any{"thread_id": "cc:11111111-1111-4111-8111-111111111111", "available": true, "commands": projected})
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > 128*1024 {
		t.Fatalf("expected encoded commands payload <= 128 KiB, got %d bytes", len(encoded))
	}
}

func TestRelOrBasePathAndValidModelID(t *testing.T) {
	ws := filepath.Join(t.TempDir(), "repo")
	insideDotDot := filepath.Join(ws, "..env")
	if got := relOrBasePath(ws, insideDotDot); got != "..env" {
		t.Fatalf("expected ..env inside workspace to resolve cleanly, got %q", got)
	}
	outside := filepath.Join(filepath.Dir(ws), "secret.txt")
	if got := relOrBasePath(ws, outside); got != filepath.ToSlash(outside) {
		t.Fatalf("expected outside path to preserve full path %q, got %q", filepath.ToSlash(outside), got)
	}
	if validModelID("--dangerously-skip-permissions") || validModelID("-x") {
		t.Fatal("expected validModelID to reject leading hyphen flag injection")
	}
	if !validModelID("claude-sonnet-4-6") || !validModelID("default") || !validModelID("") {
		t.Fatal("expected validModelID to accept legitimate Claude model IDs")
	}
}

func TestAskUserQuestionBlankLeadingPromptAndNullInput(t *testing.T) {
	req := CanUseToolRequest{
		RequestID: "req-q",
		ToolName:  "AskUserQuestion",
		ToolUseID: "tu-q",
		Input: json.RawMessage(`{"questions":[
			{"question":"   ","header":"Empty"},
			{"question":"Pick DB?","header":"DB","options":[{"label":"SQLite"}]}
		]}`),
	}
	ev, qs := buildDecisionEvent("cc:decision:1", "cc:11111111-1111-4111-8111-111111111111", "t1", req, "/work")
	if len(qs) != 1 {
		t.Fatalf("expected 1 valid question, got %d", len(qs))
	}
	ctxMap := ev["context"].(map[string]any)
	qList := ctxMap["questions"].([]map[string]any)
	if len(qList) != 1 || qList[0]["id"] != "q0" {
		t.Fatalf("expected first valid question to have id q0, got %+v", qList)
	}
	p := pendingDecision{
		toolName:  "AskUserQuestion",
		origInput: json.RawMessage("null"),
		questions: qs,
	}
	allow, updatedIn, _, _, err := parseDecisionResponse(p, json.RawMessage(`{"answers":{"q0":{"answers":["SQLite"]}}}`))
	if err != nil || !allow {
		t.Fatalf("parseDecisionResponse failed: allow=%v err=%v", allow, err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(updatedIn, &decoded); err != nil {
		t.Fatalf("unmarshal updatedInput: %v", err)
	}
	ans, _ := decoded["answers"].(map[string]any)
	if ans["Pick DB?"] != "SQLite" {
		t.Fatalf("expected Pick DB? -> SQLite, got %+v", decoded)
	}
}

func TestSyntheticModelSkippedAndSafeCandidateJSONLRejectsSymlinks(t *testing.T) {
	pdir := t.TempDir()
	ws := t.TempDir()
	sid := "11111111-2222-4333-8444-555555555555"

	// Symlinked slug directory must be rejected.
	realSlug := filepath.Join(t.TempDir(), "real-slug")
	if err := os.MkdirAll(realSlug, 0o700); err != nil {
		t.Fatal(err)
	}
	realFile := filepath.Join(realSlug, sid+".jsonl")
	if err := os.WriteFile(realFile, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkSlug := filepath.Join(pdir, encodeProjectSlug(ws))
	if err := os.Symlink(realSlug, linkSlug); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if got := safeCandidateJSONL(pdir, ws, sid); got != "" {
		t.Fatalf("expected symlinked slug dir to be rejected, got %q", got)
	}
	_ = os.Remove(linkSlug)

	// Real slug dir with symlinked .jsonl file must also be rejected.
	if err := os.MkdirAll(linkSlug, 0o700); err != nil {
		t.Fatal(err)
	}
	linkFile := filepath.Join(linkSlug, sid+".jsonl")
	if err := os.Symlink(realFile, linkFile); err != nil {
		t.Fatal(err)
	}
	if got := safeCandidateJSONL(pdir, ws, sid); got != "" {
		t.Fatalf("expected symlinked jsonl file to be rejected, got %q", got)
	}
	_ = os.Remove(linkFile)

	// Synthetic model lines must not overwrite/set valid session model.
	wsJSON, _ := json.Marshal(ws)
	jsonl := strings.Join([]string{
		`{"type":"user","cwd":` + string(wsJSON) + `,"uuid":"u1","timestamp":"2026-12-08T01:00:00Z","message":{"role":"user","content":"hi"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-12-08T01:00:01Z","requestedModel":"<synthetic>","message":{"role":"assistant","model":"<synthetic>","content":[{"type":"text","text":"oops"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(linkFile, []byte(jsonl), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := safeCandidateJSONL(pdir, ws, sid); got != linkFile {
		t.Fatalf("expected regular candidate path %q, got %q", linkFile, got)
	}
	info, _ := os.Lstat(linkFile)
	meta, ok := readSessionMeta(linkFile, sid, info)
	if !ok {
		t.Fatal("expected readSessionMeta ok")
	}
	if meta.Model != "" {
		t.Fatalf("expected <synthetic> model to be skipped in meta, got %q", meta.Model)
	}
	_, _, _, projModel, _, _, err := projectSessionWithSubagents(linkFile, ws, sid)
	if err != nil {
		t.Fatal(err)
	}
	if projModel != "" {
		t.Fatalf("expected <synthetic> model to be skipped in transcript, got %q", projModel)
	}
}

func TestCleanModelDisplayNameAndInitModels(t *testing.T) {
	if got := cleanModelDisplayName("Default (recommended)"); got != "Default" {
		t.Fatalf("expected Default, got %q", got)
	}
	if got := cleanModelDisplayName("Sonnet (Recommended)"); got != "Sonnet" {
		t.Fatalf("expected Sonnet, got %q", got)
	}
	res := projectInitModels([]InitModel{
		{Value: "default", ResolvedModel: "claude-opus-5-5", DisplayName: "Default (recommended)", SupportsEffort: true, SupportedEffortLevels: []string{"low", "high", "max"}},
		{Value: "sonnet", ResolvedModel: "claude-sonnet-5-5", DisplayName: "Sonnet", SupportsEffort: true, SupportedEffortLevels: []string{"low", "high"}},
	})
	models := res["data"].([]modelEntry)
	if len(models) != 2 {
		t.Fatalf("expected 2 models, got %d", len(models))
	}
	if models[0].DisplayName != "Default · claude-opus-5-5" {
		t.Fatalf("expected stripped displayName 'Default · claude-opus-5-5', got %q", models[0].DisplayName)
	}
	for _, fm := range fallbackModels() {
		if strings.Contains(strings.ToLower(fm.DisplayName), "recommended") {
			t.Fatalf("fallbackModels must not contain recommended suffix: %q", fm.DisplayName)
		}
	}
}

func TestParseUsageAndContextUsageControlResponses(t *testing.T) {
	// 1. API-key host: rate_limits_available=false must return rl=nil while extracting session totals.
	apiKeyRaw := json.RawMessage(`{
		"session": {
			"total_cost_usd": 0.42,
			"model_usage": {
				"claude-opus-5-5": {"inputTokens": 1200, "cacheReadInputTokens": 800, "outputTokens": 200, "contextWindow": 1000000}
			}
		},
		"subscription_type": null,
		"rate_limits_available": false,
		"rate_limits": null
	}`)
	rl, tu := parseUsageControlResponse(apiKeyRaw, "claude-opus-5-5")
	if rl != nil {
		t.Fatalf("expected nil rateLimits for API-key host, got %+v", rl)
	}
	if tu == nil || tu.Total.TotalTokens != 2200 || tu.ModelContextWindow != 1000000 {
		t.Fatalf("unexpected tokenUsage from get_usage: %+v", tu)
	}

	// 2. OAuth Pro/Max host: five_hour & seven_day windows normalize cleanly and pass bridge.EncodeEvent.
	oauthRaw := json.RawMessage(`{
		"subscription_type": "max",
		"rate_limits_available": true,
		"rate_limits": {
			"five_hour": {"utilization": 0.42, "resets_at": "2026-12-08T16:00:00Z"},
			"seven_day": {"usedPercent": 17, "resetsAt": 1796990400000}
		}
	}`)
	rl2, _ := parseUsageControlResponse(oauthRaw, "claude-opus-5-5")
	if rl2 == nil || rl2.PlanType != "max" || rl2.Primary == nil || rl2.Primary.UsedPercent != 42 || rl2.Primary.WindowDurationMins != 300 || rl2.Primary.ResetsAt == nil {
		t.Fatalf("unexpected OAuth primary rate limit: %+v", rl2)
	}
	if rl2.Secondary == nil || rl2.Secondary.UsedPercent != 17 || rl2.Secondary.WindowDurationMins != 10080 || rl2.Secondary.ResetsAt == nil || *rl2.Secondary.ResetsAt != 1796990400 {
		t.Fatalf("unexpected OAuth secondary rate limit: %+v", rl2.Secondary)
	}
	evRaw, _ := json.Marshal(map[string]any{"rateLimits": rl2})
	encoded, err := bridge.EncodeEvent("account/rateLimits/updated", evRaw)
	if err != nil {
		t.Fatalf("bridge.EncodeEvent(account/rateLimits/updated) failed: %v", err)
	}
	if !strings.Contains(string(encoded), `"usedPercent":42`) || !strings.Contains(string(encoded), `"planType":"max"`) {
		t.Fatalf("unexpected encoded rateLimits event: %s", encoded)
	}

	// 3. get_context_usage sums non-deferred used categories and ignores deferred/free.
	ctxRaw := json.RawMessage(`{
		"maxTokens": 1000000,
		"categories": [
			{"name": "System prompt", "tokens": 5200, "kind": "used", "isDeferred": false},
			{"name": "Memory", "tokens": 1800, "kind": "used", "isDeferred": false},
			{"name": "Deferred tools", "tokens": 9000, "kind": "used", "isDeferred": true},
			{"name": "Free space", "tokens": 900000, "kind": "free", "isDeferred": false}
		]
	}`)
	ctu := parseContextUsageControlResponse(ctxRaw, "claude-opus-5-5")
	if ctu == nil || ctu.Last.TotalTokens != 7000 || ctu.ModelContextWindow != 1000000 {
		t.Fatalf("unexpected context usage parse: %+v", ctu)
	}
}
