package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/supervisor"
)

func newTestSnippetsModel(t *testing.T) (*Model, string) {
	t.Helper()
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, clientconfig.TUIFileName)
	fake := newFakeHubTransport("inst-snip")
	fake.ready = supervisor.HubReady{Instance: "inst-snip", Capabilities: []string{"orchestrator_runs"}}
	m := NewModel(context.Background(), Options{
		Workspace:  t.TempDir(),
		ConfigPath: cfgPath,
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
			return fake, supervisor.Endpoint{Instance: "inst-snip"}, nil
		},
	})
	m.connected = true
	m.hub = fake
	m.width = 110
	m.height = 36
	return m, cfgDir
}

func TestTUISnippetsSlashSaveExpandAndNeverAutoSend(t *testing.T) {
	m, cfgDir := newTestSnippetsModel(t)

	// 1. /snip save persists cleanly in snippets.json and appears in reloadSnippets.
	m.comp.SetText("/snip save /Review_PR Review changes for {{input}} and check {{args}} tests")
	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		// Notice no RPC turn/start should run on /snip save.
		t.Fatalf("expected /snip save not to launch a turn RPC command")
	}
	disk := clientconfig.NewStore(cfgDir).LoadSnippets()
	if len(disk.Snippets) != 1 || disk.Snippets[0].Name != "review_pr" {
		t.Fatalf("expected persisted review_pr snippet, got %+v", disk.Snippets)
	}

	// 2. /snip <name> [args] expands {{input}}/{{args}} into composer WITHOUT auto-sending.
	m.comp.SetText("/snip review_pr auth-middleware")
	_, expandCmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if expandCmd != nil {
		t.Fatalf("expected /snip expansion NOT to auto-send a turn")
	}
	wantText := "Review changes for auth-middleware and check auth-middleware tests"
	if m.comp.Text() != wantText {
		t.Fatalf("expected expanded composer %q, got %q", wantText, m.comp.Text())
	}

	// 3. Cross-store reload visibility (simulating Desktop POST /api/snippets).
	desktopStore := clientconfig.NewStore(cfgDir)
	if _, _, err := desktopStore.UpsertSnippet(clientconfig.Snippet{
		Name:        "bug-triage",
		Title:       "Bug\x1b[31m Triage\x07",
		Description: "Find root\x1b]8;;https://evil.test\x07 cause",
		Body:        "Analyze the failure trace step by step.",
		Tags:        []string{"debug\x1b[2J"},
	}); err != nil {
		t.Fatal(err)
	}

	m.comp.SetText("/snip")
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlaySnippetPicker {
		t.Fatalf("expected OverlaySnippetPicker, got %v", m.overlay)
	}
	opts := m.activeOverlayOptions()
	if len(opts) < 3 || opts[0].ID != "snip:bug-triage" || opts[1].ID != "snip:review_pr" {
		t.Fatalf("expected cross-client bug-triage & review_pr snippets in picker, got %+v", opts)
	}
	// Verify ANSI/OSC escapes stripped from picker strings & view render.
	if strings.Contains(opts[0].Title, "\x1b") || strings.Contains(opts[0].Subtitle, "\x1b") || strings.Contains(opts[0].Subtitle, "\x07") {
		t.Fatalf("expected terminal control sequences stripped in picker options: %+v", opts[0])
	}
	rendered := ansi.Strip(m.View())
	if !strings.Contains(rendered, "/bug-triage") {
		t.Fatalf("expected rendered snippet picker view, got:\n%s", rendered)
	}

	// 4. Selecting a snippet from OverlaySnippetPicker inserts body without auto-send and closes overlay.
	m.ovSelected = 0
	_, pickCmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if pickCmd != nil {
		t.Fatalf("expected selecting snippet not to auto-send a turn")
	}
	if m.overlay != OverlayNone || m.comp.Text() != "Analyze the failure trace step by step." {
		t.Fatalf("expected overlay closed and composer populated, overlay=%v comp=%q", m.overlay, m.comp.Text())
	}

	// 5. /snip use <name> with plain append (no {{input}} placeholder).
	m.comp.SetText("/snip use bug-triage Focus on race detector")
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.comp.Text() != "Analyze the failure trace step by step.\n\nFocus on race detector" {
		t.Fatalf("unexpected plain append expansion: %q", m.comp.Text())
	}
}

func TestTUISnippetsFormCreateImmutableEditAndConfirmedDelete(t *testing.T) {
	m, cfgDir := newTestSnippetsModel(t)

	// Open picker -> Ctrl+A opens empty OverlaySnippetForm.
	m.openSnippetPickerOverlay("")
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlA})
	if m.overlay != OverlaySnippetForm || m.snippetForm == nil || m.snippetForm.editingName != "" {
		t.Fatalf("expected new OverlaySnippetForm, got overlay=%v form=%+v", m.overlay, m.snippetForm)
	}

	// Fill name, Tab to title, description, tags, multiline body via Ctrl+J, save with Ctrl+S.
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("deploy-check")})
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyTab}) // title
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Release Checklist")})
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyTab}) // description
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Verify tests & reload")})
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyTab}) // tags
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("ops, release")})
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyTab}) // body
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Line one")})
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyCtrlJ})
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Line two")})

	// Render form cleanly before saving.
	formView := ansi.Strip(m.View())
	if !strings.Contains(formView, "New Prompt Snippet") || !strings.Contains(formView, "Line two") {
		t.Fatalf("expected snippet form rendered with multiline body, got:\n%s", formView)
	}

	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyCtrlS})
	if m.overlay != OverlaySnippetPicker || m.snippetForm != nil {
		t.Fatalf("expected return to OverlaySnippetPicker after Ctrl+S, got %v", m.overlay)
	}

	stored := clientconfig.NewStore(cfgDir).LoadSnippets().Snippets
	if len(stored) != 1 || stored[0].Name != "deploy-check" || stored[0].Body != "Line one\nLine two" || len(stored[0].Tags) != 2 {
		t.Fatalf("unexpected saved form snippet: %+v", stored)
	}

	// Open edit form via Ctrl+E: Name field MUST be immutable (locked).
	m.ovSelected = 0
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlE})
	if m.overlay != OverlaySnippetForm || m.snippetForm == nil || m.snippetForm.editingName != "deploy-check" {
		t.Fatalf("expected edit OverlaySnippetForm for deploy-check, got %+v", m.snippetForm)
	}
	m.snippetForm.focus = 0 // Focus name field
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyBackspace})
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("hacked")})
	if m.snippetForm.name != "deploy-check" {
		t.Fatalf("expected Name to stay immutable in edit mode, got %q", m.snippetForm.name)
	}

	// Save updated body -> verify slug remained deploy-check.
	m.snippetForm.focus = 4
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(" + Line three")})
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyCtrlS})
	storedAfterEdit := clientconfig.NewStore(cfgDir).LoadSnippets().Snippets
	if len(storedAfterEdit) != 1 || storedAfterEdit[0].Name != "deploy-check" || !strings.Contains(storedAfterEdit[0].Body, "Line three") {
		t.Fatalf("unexpected snippet state after edit: %+v", storedAfterEdit)
	}

	// Confirmed delete via Ctrl+X -> OverlayConfirmAction -> confirm removes from snippets.json.
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlX})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "snippet_delete" {
		t.Fatalf("expected OverlayConfirmAction snippet_delete, got overlay=%v act=%+v", m.overlay, m.confirmAction)
	}
	m.ovSelected = 0 // confirm-yes
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayNone {
		t.Fatalf("expected OverlayNone after delete confirm, got %v", m.overlay)
	}
	if remaining := clientconfig.NewStore(cfgDir).LoadSnippets().Snippets; len(remaining) != 0 {
		t.Fatalf("expected snippets.json empty after delete, got %+v", remaining)
	}
}

func TestTUISnippetsEscFormAndInMemoryFallbackAndTabSanitization(t *testing.T) {
	// Empty ConfigPath uses in-memory snippet storage without panicking or losing CRUD.
	fake := newFakeHubTransport("inst-mem")
	m := NewModel(context.Background(), Options{
		Workspace:  t.TempDir(),
		ConfigPath: "",
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
			return fake, supervisor.Endpoint{Instance: "inst-mem"}, nil
		},
	})
	m.width = 110
	m.height = 36

	m.openSnippetPickerOverlay("")
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlA})
	if m.overlay != OverlaySnippetForm {
		t.Fatalf("expected OverlaySnippetForm, got %v", m.overlay)
	}
	// Esc inside form returns to picker without discarding picker state.
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlaySnippetPicker || m.snippetForm != nil {
		t.Fatalf("expected Esc from form to return to OverlaySnippetPicker, got overlay=%v", m.overlay)
	}

	// Create in-memory snippet containing literal tab in body -> modal border widths stay intact.
	m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlA})
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("tab-check")})
	m.snippetForm.focus = 4
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("col1\tcol2")})
	view := m.View()
	if strings.Contains(ansi.Strip(view), "\t") {
		t.Fatalf("expected tabs sanitized in rendered TUI snippet form preview")
	}
	m.handleSnippetFormKey(tea.KeyMsg{Type: tea.KeyCtrlS})
	if len(m.snippets) != 1 || m.snippets[0].Name != "tab-check" || m.snippets[0].Body != "col1\tcol2" {
		t.Fatalf("expected raw tab preserved in memory while preview sanitized: %+v", m.snippets)
	}
}
