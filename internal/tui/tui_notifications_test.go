package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/notify"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestTUIBackgroundAlertsFocusSuppressionAndJump(t *testing.T) {
	cfgPath := t.TempDir() + "/config/tui.json"
	var clip bytes.Buffer
	var mu sync.Mutex
	var sentOS []notify.Request

	disp := notify.NewCustomDispatcher(
		func() notify.Capabilities { return notify.Capabilities{NativeOS: true, Backend: "fake"} },
		func(_ context.Context, req notify.Request) error {
			mu.Lock()
			sentOS = append(sentOS, req)
			mu.Unlock()
			return nil
		},
	)

	var openedThreads []string
	var openedOrchRuns []string
	hub := newFakeHubTransport("inst-1")
	hub.ready = supervisor.HubReady{Instance: "inst-1", Cursor: 100}
	hub.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/read":
			if id, _ := params["thread_id"].(string); id != "" {
				openedThreads = append(openedThreads, id)
			}
			return json.RawMessage(`{"thread":{"id":"cx:bg-1","model":"gpt-5.3-codex"},"messages":[]}`), nil
		case "orchestrator/run/get":
			if id, _ := params["run_id"].(string); id != "" {
				openedOrchRuns = append(openedOrchRuns, id)
			}
			return json.RawMessage(`{"run":{"id":"run-77","title":"Ship Billing","goal":"Deploy","status":"running","workspace":"/repo/modex","steps":[]}}`), nil
		}
		return json.RawMessage(`{}`), nil
	}

	m := NewModel(context.Background(), Options{
		Workspace:        "/repo/modex",
		ConfigPath:       cfgPath,
		ClipboardOut:     &clip,
		NotifyDispatcher: disp,
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
			return hub, supervisor.Endpoint{}, nil
		},
	})
	m.hub = hub
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}, {ID: "claude", Label: "Claude Code", Ready: true}}
	m.sessions = []SessionItem{
		{ID: "cx:active", Agent: "codex", Title: "Active Work", Workspace: "/repo/modex", UpdatedAt: 20},
		{ID: "cx:bg-1", Agent: "codex", Title: "Background PR", Workspace: "/repo/modex", UpdatedAt: 10},
	}
	m.orchRuns = []OrchRunSummary{
		{
			ID:        "run-77",
			Title:     "Ship Billing",
			Goal:      "Deploy",
			Status:    "running",
			Workspace: "/repo/modex",
			Steps:     []OrchRunStep{{ID: "s1", Role: "reviewer", Agent: "claude", ThreadID: "cl:step-77", Status: "running"}},
		},
	}
	m.threadID = "cx:active"
	m.agentID = "codex"
	m.historySeq = 50

	// 1. Pre-bootstrap or replayed / snapshot events do not alert.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    60,
		Event:  "turn/completed",
		Params: json.RawMessage(`{"threadId":"cx:bg-1","turn":{"id":"t0","status":"completed"}}`),
	}})
	if m.toast != "" {
		t.Fatalf("expected pre-bootstrap event suppressed, got toast=%q", m.toast)
	}

	// Complete bootstrap sync -> attachSynced becomes true.
	m.Update(bootstrapDataMsg{agents: m.agents, sessions: m.sessions, orchRuns: m.orchRuns})
	if !m.attachSynced {
		t.Fatal("expected attachSynced=true after clean bootstrap")
	}

	// Snapshot=true events remain suppressed.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:      70,
		Snapshot: true,
		Event:    "turn/completed",
		Params:   json.RawMessage(`{"threadId":"cx:bg-1","turn":{"id":"t-snap","status":"completed"}}`),
	}})
	if m.toast != "" {
		t.Fatalf("expected snapshot alert suppressed, got toast=%q", m.toast)
	}

	// Live background event whose Seq happens to be <= active thread's historySeq (50) STILL alerts,
	// because m.historySeq only reflects the foreground thread's threads/read watermark.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    45,
		Event:  "turn/completed",
		Params: json.RawMessage(`{"threadId":"cx:bg-1","turn":{"id":"t-seq45","status":"completed"},"notification_context":{"preview":"Earlier cursor seq"}}`),
	}})
	if !strings.Contains(m.toast, "Codex finished") {
		t.Fatalf("expected live background event not to be blocked by active-thread historySeq, got toast=%q", m.toast)
	}
	m.clearToast()

	// 2. Subagent and Orch step turn/completed are suppressed cleanly.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    80,
		Event:  "turn/completed",
		Params: json.RawMessage(`{"threadId":"cc-sub:9","is_subagent":true,"turn":{"id":"t-sub","status":"completed"}}`),
	}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    81,
		Event:  "turn/completed",
		Params: json.RawMessage(`{"threadId":"cl:step-77","turn":{"id":"t-step","status":"completed"}}`),
	}})
	if m.toast != "" {
		t.Fatalf("expected subagent & orch step turn/completed suppressed, got toast=%q", m.toast)
	}

	// 3. Background turn/completed fires green toast while focused (and skips OS while focused + WhenUnfocusedOnly=true).
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    85,
		Event:  "turn/completed",
		Params: json.RawMessage(`{"threadId":"cx:bg-1","turn":{"id":"t-live","status":"completed"},"notification_context":{"preview":"All tests passed"}}`),
	}})
	if !strings.Contains(m.toast, "Codex finished") || m.toastToneOverride != toastToneSuccess {
		t.Fatalf("expected background turn/completed success toast, got toast=%q tone=%v", m.toast, m.toastToneOverride)
	}
	if m.lastAlertThreadID != "cx:bg-1" {
		t.Fatalf("expected lastAlertThreadID='cx:bg-1', got %q", m.lastAlertThreadID)
	}

	// /jump opens the alerted background session.
	jumpCmd := submitComposerLine(m, "/jump")
	if jumpCmd != nil {
		msg := jumpCmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, fn := range batch {
				if fn != nil {
					_ = fn()
				}
			}
		}
	}
	if m.loadingThread != "cx:bg-1" {
		t.Fatalf("expected /jump to initiate opening cx:bg-1, loading=%q opened=%v", m.loadingThread, openedThreads)
	}

	// 4. Active focused thread stays quiet, then Blur triggers OS alert on decision/required!
	m.clearToast()
	m.loadingThread = ""
	m.threadID = "cx:active"
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    88,
		Event:  "decision/required",
		Params: json.RawMessage(`{"decision_id":"dec-focused","thread_id":"cx:active","method":"item/commandExecution/requestApproval","context":{"command":"git status"}}`),
	}})
	if m.toast != "" {
		t.Fatalf("expected active focused thread decision suppressed, got toast=%q", m.toast)
	}

	// Blur terminal -> active turn/completed + orch step decision emit warn/success toasts & OS dispatch!
	m.Update(tea.BlurMsg{})
	if m.windowFocused {
		t.Fatal("expected tea.BlurMsg to set windowFocused=false")
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    90,
		Event:  "decision/required",
		Params: json.RawMessage(`{"decision_id":"dec-orch","thread_id":"cl:step-77","method":"item/commandExecution/requestApproval","context":{"command":"npm test"}}`),
	}})
	if !strings.Contains(m.toast, "Claude Code needs approval") || m.toastToneOverride != toastToneWarn {
		t.Fatalf("expected warn toast for orch step decision, got toast=%q tone=%v", m.toast, m.toastToneOverride)
	}
	if m.lastAlertOrchRunID != "run-77" {
		t.Fatalf("expected orch step decision to target run-77, got %q", m.lastAlertOrchRunID)
	}

	// Wait briefly for SendAsync to hit fake OS dispatcher.
	deadline := time.Now().Add(time.Second)
	var gotOS int
	for time.Now().Before(deadline) {
		mu.Lock()
		gotOS = len(sentOS)
		mu.Unlock()
		if gotOS > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if gotOS == 0 {
		t.Fatalf("expected OS notification sent via Dispatcher on BlurMsg, got 0")
	}

	// /jump now opens Orch run-77.
	orchCmd := submitComposerLine(m, "/jump")
	if m.activeOrchRunID != "run-77" {
		t.Fatalf("expected /jump to open run-77, got %q cmd=%v", m.activeOrchRunID, orchCmd)
	}
	if clip.Len() != 0 {
		t.Fatalf("expected zero duplicate OSC escapes when native OS succeeded, got %q", clip.String())
	}
	_ = openedOrchRuns
}

func TestTUIOSCNotificationsFallbackAndSettingsPersistence(t *testing.T) {
	cfgDir := t.TempDir()
	cfgPath := cfgDir + "/tui.json"
	var oscOut bytes.Buffer

	// Force OSC fallback path via SSH + no native OS.
	sshDisp := notify.NewCustomDispatcher(
		func() notify.Capabilities { return notify.Capabilities{NativeOS: false, InSSH: true} },
		nil,
	)

	m := NewModel(context.Background(), Options{
		Workspace:        "/repo/modex",
		ConfigPath:       cfgPath,
		ClipboardOut:     &oscOut,
		NotifyDispatcher: sshDisp,
		InTmux:           true,
	})
	m.attachSynced = true
	m.sessions = []SessionItem{{ID: "cx:bg", Agent: "codex", Title: "SSH Job"}}

	// Blur and emit turn failure error -> OSC 777/9 written wrapped in tmux DCS.
	m.Update(tea.BlurMsg{})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    120,
		Event:  "error",
		Params: json.RawMessage(`{"threadId":"cx:bg","turnId":"t-err","message":"build exited 2"}`),
	}})
	if m.toastToneOverride != toastToneError {
		t.Fatalf("expected error toast tone on background error, got %v (%q)", m.toastToneOverride, m.toast)
	}
	if !strings.Contains(oscOut.String(), "\x1bPtmux;") || !strings.Contains(oscOut.String(), "Codex turn failed") {
		t.Fatalf("expected tmux-wrapped OSC notification output, got %q", oscOut.String())
	}

	// Toggle Settings notification options & verify reload persistence.
	m.overlay = OverlaySettings
	opts := m.activeOverlayOptions()
	var foundTest bool
	for _, o := range opts {
		if o.ID == "toggle_notif_sound" {
			_, _ = m.executeOverlayChoice(o)
		}
		if o.ID == "toggle_notif_osc" {
			_, _ = m.executeOverlayChoice(o)
		}
		if o.ID == "send_test_notification" {
			foundTest = true
			_, _ = m.executeOverlayChoice(o)
		}
	}
	if !foundTest {
		t.Fatal("expected send_test_notification row inside OverlaySettings")
	}
	if !strings.Contains(m.toast, "Modex notification test") {
		t.Fatalf("expected test notification toast, got %q", m.toast)
	}

	reloaded := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	if reloaded.sharedCfg.Notifications.Sound {
		t.Fatal("expected Notifications.Sound=false persisted to config.json after toggling off default true")
	}
	if reloaded.cfg.OSCNotifications {
		t.Fatal("expected OSCNotifications=false persisted to tui.json")
	}
}

func TestTUISoundSlashCommandAndOverlayReset(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	wavPath := filepath.Join(dir, "noti.wav")
	if err := os.WriteFile(wavPath, []byte("RIFFmock"), 0o600); err != nil {
		t.Fatal(err)
	}
	txtPath := filepath.Join(dir, "bad.txt")
	if err := os.WriteFile(txtPath, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	m.sharedCfg.Notifications.Sound = false

	// Invalid file rejected without mutating config.
	submitComposerLine(m, "/sound "+txtPath)
	if !strings.Contains(m.toast, "Invalid or unreadable audio file") || m.sharedCfg.Notifications.CustomSoundPath != "" {
		t.Fatalf("expected error toast on bad audio file, got toast=%q path=%q", m.toast, m.sharedCfg.Notifications.CustomSoundPath)
	}

	// Valid wav persists and enables Sound.
	submitComposerLine(m, "/sound "+wavPath)
	if m.sharedCfg.Notifications.CustomSoundPath != wavPath || !m.sharedCfg.Notifications.Sound {
		t.Fatalf("expected valid wav persisted and sound enabled, got path=%q sound=%v", m.sharedCfg.Notifications.CustomSoundPath, m.sharedCfg.Notifications.Sound)
	}
	reloaded := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	if reloaded.sharedCfg.Notifications.CustomSoundPath != wavPath {
		t.Fatalf("expected reloaded CustomSoundPath=%q, got %q", wavPath, reloaded.sharedCfg.Notifications.CustomSoundPath)
	}

	// Settings overlay reset clears CustomSoundPath.
	m.overlay = OverlaySettings
	foundReset := false
	for _, o := range m.activeOverlayOptions() {
		if o.ID == "reset_notif_custom_sound" {
			foundReset = true
			if o.Badge != "noti.wav" {
				t.Fatalf("expected badge noti.wav, got %q", o.Badge)
			}
			_, _ = m.executeOverlayChoice(o)
		}
	}
	if !foundReset || m.sharedCfg.Notifications.CustomSoundPath != "" {
		t.Fatalf("expected reset_notif_custom_sound to clear custom sound, found=%v path=%q", foundReset, m.sharedCfg.Notifications.CustomSoundPath)
	}

	// /sound reset also clears cleanly.
	submitComposerLine(m, "/sound "+wavPath)
	submitComposerLine(m, "/sound reset")
	if m.sharedCfg.Notifications.CustomSoundPath != "" {
		t.Fatalf("expected /sound reset to clear custom sound, got %q", m.sharedCfg.Notifications.CustomSoundPath)
	}
}

func TestTUISaturatedSemaphoreDoesNotDeadlockUnbufferedSend(t *testing.T) {
	started := make(chan struct{}, 8)
	release := make(chan struct{})
	defer close(release)

	satDisp := notify.NewCustomDispatcher(
		func() notify.Capabilities { return notify.Capabilities{NativeOS: true, Backend: "fake"} },
		func(_ context.Context, _ notify.Request) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return nil
		},
	)
	for i := 0; i < 8; i++ {
		if !satDisp.SendAsync(context.Background(), notify.Request{Title: "Busy"}) {
			t.Fatalf("expected slot %d to fill semaphore", i)
		}
	}
	for i := 0; i < 8; i++ {
		<-started
	}

	var oscBuf bytes.Buffer
	unbufMsgs := make(chan tea.Msg) // Unbuffered: synchronous send from Update() would deadlock immediately.
	m := NewModel(context.Background(), Options{
		Workspace:        "/repo/modex",
		ConfigPath:       t.TempDir() + "/tui.json",
		ClipboardOut:     &oscBuf,
		NotifyDispatcher: satDisp,
	})
	m.sendMsg = func(msg tea.Msg) {
		unbufMsgs <- msg
	}
	m.attachSynced = true
	m.sessions = []SessionItem{{ID: "cx:bg", Agent: "codex", Title: "Burst"}}
	m.Update(tea.BlurMsg{})

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Update(hubEventMsg{ev: supervisor.HubEvent{
			Seq:    200,
			Event:  "turn/completed",
			Params: json.RawMessage(`{"threadId":"cx:bg","turn":{"id":"t-sat","status":"completed"}}`),
		}})
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Update deadlocked calling synchronous unbuffered sendMsg on saturated semaphore")
	}
	if !strings.Contains(oscBuf.String(), "Codex finished") {
		t.Fatalf("expected synchronous OSC fallback when semaphore full, got %q", oscBuf.String())
	}

	// Also confirm instanceChanged resets m.historySeq to 0 alongside attachSynced.
	m.historySeq = 999
	m.instance = "inst-old"
	satHub := newFakeHubTransport("inst-new")
	m.Update(hubConnectedMsg{client: satHub})
	if m.historySeq != 0 {
		t.Fatalf("expected historySeq reset to 0 on instanceChanged, got %d", m.historySeq)
	}
}
