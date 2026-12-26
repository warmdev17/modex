package notify

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/clientconfig"
)

func TestSanitizeTextAndTag(t *testing.T) {
	raw := "\x1b[31mHello\x1b[0m \x1b]7;foo\x07\u202Eworld\u2069\t\r\nnext\x7f line"
	got := SanitizeText(raw, 200, false)
	if strings.ContainsAny(got, "\x1b\x07\x7f\n\r\t") || strings.ContainsRune(got, '\u202E') || strings.ContainsRune(got, '\u2069') {
		t.Fatalf("unsafe control or bidi rune survived SanitizeText: %q", got)
	}
	if got != "Hello world next line" {
		t.Fatalf("unexpected single-line sanitize output: %q", got)
	}

	multi := SanitizeText("Line 1\r\n  Line 2 \u200F \n\n Line 3", 200, true)
	if multi != "Line 1\nLine 2\nLine 3" {
		t.Fatalf("unexpected multi-line sanitize output: %q", multi)
	}

	trunc := SanitizeText("Xin chào Việt Nam", 8, false)
	if trunc != "Xin chào" {
		t.Fatalf("expected UTF-8 rune truncation 'Xin chào', got %q", trunc)
	}

	if tag := SanitizeTag("modex:turn/1;bad cmd"); tag != "modex:turn_1_bad_cmd" {
		t.Fatalf("unexpected sanitized tag: %q", tag)
	}
}

func TestFormatOSCVariantsAndEscaping(t *testing.T) {
	// Generic terminal (kitty / ghostty / foot / alacritty / wezterm): OSC 777 with ';' escaped to ':'.
	got777 := FormatOSC("xterm-kitty", "", "", false, "Modex;Build", "Done;\x1b[32mOK\x07")
	want777 := "\x1b]777;notify;Modex:Build;Done: OK\x07"
	if got777 != want777 {
		t.Fatalf("unexpected OSC 777: got %q, want %q", got777, want777)
	}

	// iTerm2 / Windows Terminal: OSC 9.
	gotITerm := FormatOSC("xterm-256color", "iTerm.app", "", false, "Codex finished", "Ready")
	if gotITerm != "\x1b]9;Codex finished - Ready\x07" {
		t.Fatalf("unexpected iTerm2 OSC 9: %q", gotITerm)
	}
	gotWT := FormatOSC("xterm-256color", "", "{wt-guid}", false, "Codex finished", "")
	if gotWT != "\x1b]9;Codex finished\x07" {
		t.Fatalf("unexpected WT OSC 9: %q", gotWT)
	}

	// Tmux DCS passthrough doubles ESC bytes inside wrapped payload.
	gotTmux := FormatOSC("screen-256color", "", "", true, "Alert", "Body")
	if !strings.HasPrefix(gotTmux, "\x1bPtmux;\x1b\x1b]777;notify;") || !strings.HasSuffix(gotTmux, "\x07\x1b\\") {
		t.Fatalf("unexpected tmux DCS passthrough: %q", gotTmux)
	}
}

func TestDeduplicatorCapAndTombstones(t *testing.T) {
	d := NewDeduplicator(3)
	if !d.ShouldAlert("a") || d.ShouldAlert("a") {
		t.Fatalf("expected 'a' to alert once then dedup")
	}
	if !d.ShouldAlert("b") || !d.ShouldAlert("c") {
		t.Fatalf("expected 'b' and 'c' to alert")
	}
	// Adding 'd' evicts 'a' from FIFO seen set.
	if !d.ShouldAlert("d") {
		t.Fatalf("expected 'd' to alert")
	}
	if !d.ShouldAlert("a") {
		t.Fatalf("expected evicted 'a' to re-alert")
	}

	// MarkResolved adds tombstone suppressing re-alert until evicted.
	d.MarkResolved("dec:local:t1:d1")
	if d.ShouldAlert("dec:local:t1:d1") {
		t.Fatalf("expected tombstone to suppress resolved decision alert")
	}
}

func TestEvaluateEventAndroidParityRules(t *testing.T) {
	cfg := clientconfig.DefaultNotificationConfig()
	dedup := NewDeduplicator(256)
	lookup := LookupContext{
		HostKey:        "local",
		HostName:       "Workstation",
		ActiveThreadID: "thr-active",
		Focused:        true,
		Lang:           "en",
		ThreadTitle: func(tid string) string {
			if tid == "thr-bg" {
				return "Refactor API"
			}
			return "Current Chat"
		},
		OrchRunForStep: func(tid string) (string, string, string, bool) {
			if tid == "step-1" {
				return "run-9", "Deploy Billing", "claude", true
			}
			return "", "", "", false
		},
		IsOrchStep: func(tid string) bool { return tid == "step-1" },
	}

	// 1. Subagent events are silently dropped.
	for _, sub := range []struct {
		tid string
		raw string
	}{
		{"cc-sub:1", `{"threadId":"cc-sub:1","turn":{"id":"t1","status":"completed"}}`},
		{"oc-sub:2", `{"threadId":"oc-sub:2","turn":{"id":"t1","status":"completed"}}`},
		{"agy-sub:3", `{"threadId":"agy-sub:3","turn":{"id":"t1","status":"completed"}}`},
		{"thr-bg", `{"threadId":"thr-bg","is_subagent":true,"turn":{"id":"t1","status":"completed"}}`},
		{"thr-bg", `{"threadId":"thr-bg","thread_source":"subagent","turn":{"id":"t1","status":"completed"}}`},
		{"thr-bg", `{"threadId":"thr-bg","parent_thread_id":"p1","turn":{"id":"t1","status":"completed"}}`},
	} {
		if dec, ok := EvaluateEvent("turn/completed", json.RawMessage(sub.raw), lookup, cfg, dedup, 1000); ok || dec != nil {
			t.Fatalf("expected subagent turn/completed suppressed (%s): %+v", sub.raw, dec)
		}
	}

	// 2. Orchestrator step turn/completed is suppressed, but decision/required remaps to Orch run.
	if _, ok := EvaluateEvent("turn/completed", json.RawMessage(`{"threadId":"step-1","turn":{"id":"t1","status":"completed"}}`), lookup, cfg, dedup, 1000); ok {
		t.Fatalf("expected orch step turn/completed suppressed")
	}
	orchDec, ok := EvaluateEvent("decision/required", json.RawMessage(`{"decision_id":"d-step","thread_id":"step-1","method":"item/commandExecution/requestApproval","context":{"command":"rm -rf build"}}`), lookup, cfg, dedup, 1000)
	if !ok || orchDec == nil {
		t.Fatalf("expected orch step decision/required to alert")
	}
	if orchDec.NavOrchRunID != "run-9" || orchDec.NavThreadID != "" || !strings.Contains(orchDec.Body, "Deploy Billing") {
		t.Fatalf("expected decision remapped to orch run-9, got %+v", orchDec)
	}

	// 3. Interrupted turn and willRetry error are suppressed.
	if _, ok := EvaluateEvent("turn/completed", json.RawMessage(`{"threadId":"thr-bg","turn":{"id":"t2","status":"interrupted"}}`), lookup, cfg, dedup, 1000); ok {
		t.Fatalf("expected interrupted turn/completed suppressed")
	}
	if _, ok := EvaluateEvent("error", json.RawMessage(`{"threadId":"thr-bg","willRetry":true,"message":"retrying"}`), lookup, cfg, dedup, 1000); ok {
		t.Fatalf("expected willRetry error suppressed")
	}

	// 4. Active focused thread suppresses alerts; blurring enables OS + InApp if background or unfocused.
	if _, ok := EvaluateEvent("turn/completed", json.RawMessage(`{"threadId":"thr-active","turn":{"id":"t-act","status":"completed"}}`), lookup, cfg, dedup, 1000); ok {
		t.Fatalf("expected focused active thread alert to be suppressed without burning dedup")
	}
	// Blur window -> same active thread turn/completed WAS NOT burned when suppressed!
	unfocused := lookup
	unfocused.Focused = false
	actDec, ok := EvaluateEvent("turn/completed", json.RawMessage(`{"threadId":"thr-active","turn":{"id":"t-act","status":"completed"}}`), unfocused, cfg, dedup, 1000)
	if !ok || !actDec.ShowInApp || !actDec.SendOS {
		t.Fatalf("expected unfocused active thread to emit OS + InApp alert, got ok=%v dec=%+v", ok, actDec)
	}

	// 5. Background thread when focused: ShowInApp=true, SendOS=false (since WhenUnfocusedOnly=true).
	bgDec, ok := EvaluateEvent("turn/completed", json.RawMessage(`{"threadId":"thr-bg","agent":"antigravity","turn":{"id":"t-bg","status":"completed"},"notification_context":{"preview":"Ready to merge","pending_plan":{"turn_id":"t-bg","item_id":"p1"}}}`), lookup, cfg, dedup, 2000)
	if !ok || !bgDec.ShowInApp || bgDec.SendOS {
		t.Fatalf("expected focused background alert ShowInApp=true SendOS=false, got ok=%v dec=%+v", ok, bgDec)
	}
	if bgDec.Heading != "Antigravity proposed a plan" || !strings.Contains(bgDec.Body, "Ready to merge") {
		t.Fatalf("unexpected plan notification heading/body: %+v", bgDec)
	}

	// 6. Vietnamese localization check.
	viLookup := unfocused
	viLookup.Lang = "vi"
	viDec, ok := EvaluateEvent("decision/required", json.RawMessage(`{"decision_id":"d-vi","thread_id":"thr-bg","agent":"claude","method":"item/tool/requestUserInput","context":{"questions":[{"question":"Deploy now?"}]}}`), viLookup, cfg, dedup, 3000)
	if !ok || viDec.Heading != "Claude Code cần câu trả lời" {
		t.Fatalf("expected VI question heading, got ok=%v dec=%+v", ok, viDec)
	}
	// 7. Actionable turn/completed (pending_plan / queued_questions) honors OnDecisionRequired even when OnTurnCompleted is disabled.
	actionOnlyCfg := cfg
	actionOnlyCfg.OnTurnCompleted = false
	actionOnlyCfg.OnDecisionRequired = true
	planActionDec, ok := EvaluateEvent("turn/completed", json.RawMessage(`{"threadId":"thr-bg","agent":"codex","turn":{"id":"t-act-plan","status":"completed"},"notification_context":{"pending_plan":{"turn_id":"t-act-plan","item_id":"p9"},"preview":"Plan ready"}}`), unfocused, actionOnlyCfg, dedup, 4000)
	if !ok || !planActionDec.ActionRequired || planActionDec.Urgency != UrgencyCritical {
		t.Fatalf("expected pending_plan turn/completed to follow ActionRequired preference & urgency, got ok=%v dec=%+v", ok, planActionDec)
	}
	if _, ok := EvaluateEvent("turn/completed", json.RawMessage(`{"threadId":"thr-bg","agent":"codex","turn":{"id":"t-plain","status":"completed"}}`), unfocused, actionOnlyCfg, dedup, 4000); ok {
		t.Fatalf("expected non-action turn/completed suppressed when OnTurnCompleted=false")
	}
}

func TestDispatcherSemaphoreAndClickCallback(t *testing.T) {
	started := make(chan struct{}, defaultWaiterLimit)
	release := make(chan struct{})
	var mu sync.Mutex
	var clicked int

	disp := NewCustomDispatcher(
		func() Capabilities { return Capabilities{NativeOS: true, Backend: "fake"} },
		func(ctx context.Context, req Request) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			if req.OnClick != nil {
				req.OnClick()
			}
			return nil
		},
	)

	// Fill all 8 async slots.
	for i := 0; i < defaultWaiterLimit; i++ {
		if !disp.SendAsync(context.Background(), Request{
			Title: "Test",
			Body:  "Body",
			OnClick: func() {
				mu.Lock()
				clicked++
				mu.Unlock()
			},
		}) {
			t.Fatalf("expected slot %d SendAsync to succeed", i)
		}
	}
	for i := 0; i < defaultWaiterLimit; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for async dispatcher worker %d", i)
		}
	}

	// 9th async request returns false synchronously without invoking blocking callbacks.
	if disp.SendAsync(context.Background(), Request{Title: "Overflow"}) {
		t.Fatalf("expected SendAsync to return false when semaphore saturated")
	}

	close(release)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		c := clicked
		mu.Unlock()
		if c == defaultWaiterLimit {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	finalClicked := clicked
	mu.Unlock()
	if finalClicked != defaultWaiterLimit {
		t.Fatalf("expected %d OnClick callbacks, got %d", defaultWaiterLimit, finalClicked)
	}
}

func TestSanitizeActivationURI(t *testing.T) {
	valid := "modex://open?host=local&thread=cx-1&orch_run=r-9"
	if got := SanitizeActivationURI(valid); got != valid {
		t.Fatalf("expected valid URI preserved, got %q", got)
	}
	for _, bad := range []string{
		"",
		"javascript:alert(1)",
		"https://evil.example/open?host=local",
		"modex://pair/v1?h=1.2.3.4",
		"modex://open?host=local\" onclick=\"x",
		"modex://open?host=local\nfoo",
		"modex://open?host=" + strings.Repeat("a", 520),
		"modex://open?host=bad space",
	} {
		if got := SanitizeActivationURI(bad); got != "" {
			t.Fatalf("expected malicious/invalid URI rejected (%q), got %q", bad, got)
		}
	}
}

func TestValidateCustomSoundFile(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "noti.wav")
	if err := os.WriteFile(good, []byte("RIFFmock"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := ValidateCustomSoundFile(good); !ok || got != good {
		t.Fatalf("expected valid wav accepted, got %q ok=%v", got, ok)
	}

	empty := filepath.Join(dir, "empty.wav")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	txt := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(txt, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "relative.wav", dir, empty, txt, filepath.Join(dir, "missing.wav"), good + "\x00"} {
		if got, ok := ValidateCustomSoundFile(bad); ok {
			t.Fatalf("expected invalid sound path rejected (%q), got %q", bad, got)
		}
	}
}
