package tui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestDefaultModelSlashAndPersistence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, clientconfig.TUIFileName)
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	m.agents = []AgentInfo{
		{ID: "codex", Label: "Codex", Ready: true},
		{ID: "claude", Label: "Claude", Ready: true},
	}
	m.agentID = "codex"
	m.models = []ModelInfo{
		{
			ID:            "gpt-5.3",
			DisplayName:   "GPT 5.3",
			IsDefault:     true,
			DefaultEffort: "low",
			SupportedEfforts: []EffortOption{
				{Value: "low", Label: "Low"},
				{Value: "high", Label: "High"},
			},
		},
		{
			ID:            "gpt-5.4",
			DisplayName:   "GPT 5.4",
			DefaultEffort: "medium",
			SupportedEfforts: []EffortOption{
				{Value: "medium", Label: "Medium"},
				{Value: "high", Label: "High"},
			},
		},
	}
	m.modelID = "gpt-5.4"
	m.effort = "high"

	submitComposerLine(m, "/model default")
	loaded := clientconfig.NewStore(dir).LoadShared()
	got := loaded.DefaultModels["codex"]
	if got != (clientconfig.DefaultModelChoice{Model: "gpt-5.4", Effort: "high"}) {
		t.Fatalf("expected codex default gpt-5.4/high persisted, got %+v", got)
	}

	// Reloading models on Home must prefer user default over backend isDefault.
	m.modelID = ""
	m.effort = ""
	m.userSetEffort = false
	m.Update(modelsLoadedMsg{agent: "codex", models: m.models})
	if m.modelID != "gpt-5.4" || m.effort != "high" {
		t.Fatalf("expected modelsLoadedMsg to pick gpt-5.4/high, got %q/%q", m.modelID, m.effort)
	}

	// Stale saved model must fall back gracefully to backend isDefault.
	m.sharedCfg.DefaultModels["codex"] = clientconfig.DefaultModelChoice{Model: "removed-model", Effort: "high"}
	m.modelID = ""
	m.effort = ""
	m.Update(modelsLoadedMsg{agent: "codex", models: m.models})
	if m.modelID != "gpt-5.3" || m.effort != "low" {
		t.Fatalf("expected stale saved default fallback to gpt-5.3/low, got %q/%q", m.modelID, m.effort)
	}

	// /model default clear removes the saved entry from config.json.
	submitComposerLine(m, "/model default clear")
	loaded = clientconfig.NewStore(dir).LoadShared()
	if len(loaded.DefaultModels) != 0 {
		t.Fatalf("expected codex default cleared, got %+v", loaded.DefaultModels)
	}
}

func TestDefaultAgentBootstrapRespectsUserChoice(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, clientconfig.TUIFileName)
	store := clientconfig.NewStore(dir)
	cfg := clientconfig.DefaultSharedConfig()
	cfg.DefaultAgent = "claude"
	if _, err := store.SaveShared(cfg); err != nil {
		t.Fatal(err)
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	m.pendingBootstrapOpen = true
	m.homeAgentAutoPicked = true
	m.agentID = "codex"
	m.Update(bootstrapDataMsg{
		agents: []AgentInfo{
			{ID: "codex", Label: "Codex", Ready: true},
			{ID: "claude", Label: "Claude", Ready: true},
		},
		sessions: []SessionItem{
			{ID: "s-recent", Agent: "codex", Title: "Most recent"},
		},
	})
	if m.agentID != "claude" {
		t.Fatalf("expected bootstrapDataMsg to honor default_agent=claude over recent session codex, got %q", m.agentID)
	}

	// /agent default clear removes default_agent.
	submitComposerLine(m, "/agent default clear")
	if got := store.LoadShared().DefaultAgent; got != "" {
		t.Fatalf("expected default_agent cleared, got %q", got)
	}
}

func TestOverlayDefaultShortcuts(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, clientconfig.TUIFileName)
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	m.agents = []AgentInfo{
		{ID: "codex", Label: "Codex", Ready: true},
		{ID: "claude", Label: "Claude", Ready: true},
	}
	m.agentID = "codex"
	m.models = []ModelInfo{
		{
			ID:            "gpt-5.3",
			DisplayName:   "GPT 5.3",
			IsDefault:     true,
			DefaultEffort: "low",
			SupportedEfforts: []EffortOption{
				{Value: "low", Label: "Low"},
				{Value: "high", Label: "High"},
			},
		},
		{
			ID:            "gpt-5.4",
			DisplayName:   "GPT 5.4",
			DefaultEffort: "medium",
			SupportedEfforts: []EffortOption{
				{Value: "medium", Label: "Medium"},
				{Value: "high", Label: "High"},
			},
		},
	}
	m.modelID = "gpt-5.3"
	m.effort = "low"

	// Model picker: Ctrl+S saves highlighted model, keeps picker open with updated badge.
	m.overlay = OverlayModelPicker
	m.ovSelected = 1
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlS})
	if m.overlay != OverlayModelPicker {
		t.Fatalf("expected OverlayModelPicker to remain open on Ctrl+S, got %v", m.overlay)
	}
	if got := m.userDefaultChoiceFor("codex"); got != (clientconfig.DefaultModelChoice{Model: "gpt-5.4", Effort: "medium"}) {
		t.Fatalf("expected gpt-5.4/medium saved via Ctrl+S, got %+v", got)
	}
	opts := m.activeOverlayOptions()
	if !strings.Contains(opts[1].Badge, "default") {
		t.Fatalf("expected default badge on gpt-5.4, got %q", opts[1].Badge)
	}

	// Effort picker: Ctrl+S saves effort for current model.
	m.modelID = "gpt-5.4"
	m.overlay = OverlayEffortPicker
	m.ovSelected = 1
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlS})
	if got := m.userDefaultChoiceFor("codex"); got != (clientconfig.DefaultModelChoice{Model: "gpt-5.4", Effort: "high"}) {
		t.Fatalf("expected gpt-5.4/high saved from effort picker Ctrl+S, got %+v", got)
	}

	// Model picker: Ctrl+X clears saved default.
	m.overlay = OverlayModelPicker
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlX})
	if got := m.userDefaultChoiceFor("codex"); got != (clientconfig.DefaultModelChoice{}) {
		t.Fatalf("expected saved default cleared via Ctrl+X, got %+v", got)
	}

	// Agent picker: Ctrl+S saves highlighted agent, Ctrl+X clears.
	m.overlay = OverlayAgentPicker
	m.ovSelected = 1
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlS})
	if m.sharedCfg.DefaultAgent != "claude" {
		t.Fatalf("expected default_agent claude saved via Ctrl+S, got %q", m.sharedCfg.DefaultAgent)
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlX})
	if m.sharedCfg.DefaultAgent != "" {
		t.Fatalf("expected default_agent cleared via Ctrl+X, got %q", m.sharedCfg.DefaultAgent)
	}
}

func TestHomeAutoCreateSessionForwardsSavedDefaults(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, clientconfig.TUIFileName)
	hub := &fakeHubTransport{
		ready:  supervisor.HubReady{Instance: "inst-1", Cursor: 1, Resynced: true},
		cursor: 1,
		events: make(chan supervisor.HubEvent, 16),
		done:   make(chan struct{}),
		handler: func(method string, params map[string]any) (json.RawMessage, error) {
			switch method {
			case "threads/start":
				return json.RawMessage(`{"thread":{"id":"t-new","model":"gpt-5.4","mode":"default"},"model":"gpt-5.4","effort":"high"}`), nil
			case "turn/start":
				return json.RawMessage(`{"turn":{"id":"turn-1","status":"inProgress"}}`), nil
			case "threads/read":
				return json.RawMessage(`{"thread":{"id":"t-new","agent":"codex","model":"gpt-5.4","mode":"default"},"messages":[]}`), nil
			default:
				return json.RawMessage(`{"ok":true}`), nil
			}
		},
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	m.hub = hub
	m.connected = true
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true, Capabilities: []string{"requires_start_model"}}}
	m.agentID = "codex"
	m.sharedCfg.DefaultModels = map[string]clientconfig.DefaultModelChoice{
		"codex": {Model: "gpt-5.4", Effort: "high"},
	}

	cmd := submitComposerLine(m, "hello from home")
	if cmd == nil {
		t.Fatal("expected startThreadAndSendCmd batch on Home prompt submit")
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			if sub != nil {
				sub()
			}
		}
	}

	calls := hub.snapshotCalls()
	var sawStart, sawTurn bool
	for _, c := range calls {
		if c.Method == "threads/start" {
			sawStart = true
			if c.Params["model"] != "gpt-5.4" {
				t.Fatalf("expected threads/start model gpt-5.4, got %v", c.Params)
			}
		}
		if c.Method == "turn/start" {
			sawTurn = true
			if c.Params["model"] != "gpt-5.4" || c.Params["effort"] != "high" {
				t.Fatalf("expected turn/start model/effort gpt-5.4/high, got %v", c.Params)
			}
		}
	}
	if !sawStart || !sawTurn {
		t.Fatalf("expected both threads/start and turn/start, calls=%+v", calls)
	}
}
