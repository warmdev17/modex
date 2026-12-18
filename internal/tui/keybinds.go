package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/clientconfig"
)

type tuiKeyAction struct {
	ID          string
	Title       string
	Description string
	Default     string
	Get         func(clientconfig.TUIKeybindings) string
	Set         func(*clientconfig.TUIKeybindings, string)
}

var tuiKeyActions = []tuiKeyAction{
	{
		ID:          "palette",
		Title:       "Command Palette",
		Description: "Open global command and navigation palette",
		Default:     "ctrl+p",
		Get:         func(k clientconfig.TUIKeybindings) string { return k.Palette },
		Set:         func(k *clientconfig.TUIKeybindings, v string) { k.Palette = v },
	},
	{
		ID:          "toggle_sidebar",
		Title:       "Toggle Sidebar",
		Description: "Show or hide the session & quota sidebar",
		Default:     "ctrl+b",
		Get:         func(k clientconfig.TUIKeybindings) string { return k.ToggleSidebar },
		Set:         func(k *clientconfig.TUIKeybindings, v string) { k.ToggleSidebar = v },
	},
	{
		ID:          "toggle_detail",
		Title:       "Toggle Vibe / Tech",
		Description: "Switch between compact Vibe view and detailed Tech view",
		Default:     "ctrl+d",
		Get:         func(k clientconfig.TUIKeybindings) string { return k.ToggleDetail },
		Set:         func(k *clientconfig.TUIKeybindings, v string) { k.ToggleDetail = v },
	},
	{
		ID:          "toggle_expand_step",
		Title:       "Expand / Collapse Tools",
		Description: "Toggle expanded command outputs or orchestrator steps",
		Default:     "ctrl+o",
		Get:         func(k clientconfig.TUIKeybindings) string { return k.ToggleExpandStep },
		Set:         func(k *clientconfig.TUIKeybindings, v string) { k.ToggleExpandStep = v },
	},
	{
		ID:          "copy_last",
		Title:       "Copy Last Reply",
		Description: "Copy the latest assistant response to clipboard",
		Default:     "ctrl+y",
		Get:         func(k clientconfig.TUIKeybindings) string { return k.CopyLast },
		Set:         func(k *clientconfig.TUIKeybindings, v string) { k.CopyLast = v },
	},
	{
		ID:          "paste_clipboard",
		Title:       "Paste Clipboard",
		Description: "Paste clipboard image or text into composer",
		Default:     "ctrl+v",
		Get:         func(k clientconfig.TUIKeybindings) string { return k.PasteClipboard },
		Set:         func(k *clientconfig.TUIKeybindings, v string) { k.PasteClipboard = v },
	},
	{
		ID:          "switch_mode",
		Title:       "Switch Plan / Agent",
		Description: "Toggle Plan mode in chat or cycle agents on Home",
		Default:     "shift+tab",
		Get:         func(k clientconfig.TUIKeybindings) string { return k.SwitchMode },
		Set:         func(k *clientconfig.TUIKeybindings, v string) { k.SwitchMode = v },
	},
	{
		ID:          "newline",
		Title:       "Insert Newline",
		Description: "Insert a line break inside the prompt composer",
		Default:     "alt+enter",
		Get:         func(k clientconfig.TUIKeybindings) string { return k.Newline },
		Set:         func(k *clientconfig.TUIKeybindings, v string) { k.Newline = v },
	},
}

func keyActionByID(id string) (tuiKeyAction, bool) {
	norm := strings.ToLower(strings.TrimSpace(id))
	for _, a := range tuiKeyActions {
		if a.ID == norm {
			return a, true
		}
	}
	return tuiKeyAction{}, false
}

func (m *Model) activeKeybinds() clientconfig.TUIKeybindings {
	if m == nil {
		return clientconfig.DefaultTUIKeybindings()
	}
	return m.cfg.Keybindings.Normalize()
}

func matchesKeySpec(msg tea.KeyMsg, spec string) bool {
	norm, ok := clientconfig.NormalizeTUIKeySpec(spec)
	if !ok {
		return false
	}
	actual := strings.ToLower(strings.TrimSpace(msg.String()))
	if actual == norm {
		return true
	}
	if norm == "alt+enter" && msg.Type == tea.KeyEnter && msg.Alt {
		return true
	}
	return false
}

func (m *Model) isKeyBoundElsewhere(spec, exceptAction string) bool {
	normTarget, ok := clientconfig.NormalizeTUIKeySpec(spec)
	if !ok {
		return false
	}
	kb := m.activeKeybinds()
	for _, a := range tuiKeyActions {
		if a.ID == exceptAction {
			continue
		}
		if cur, okCur := clientconfig.NormalizeTUIKeySpec(a.Get(kb)); okCur && cur == normTarget {
			return true
		}
	}
	return false
}

func (m *Model) keyMatches(msg tea.KeyMsg, actionID string) bool {
	kb := m.activeKeybinds()
	action, ok := keyActionByID(actionID)
	if !ok {
		return false
	}
	return matchesKeySpec(msg, action.Get(kb))
}

func keyDisplayLabel(spec string) string {
	norm, ok := clientconfig.NormalizeTUIKeySpec(spec)
	if !ok {
		return strings.TrimSpace(spec)
	}
	return norm
}

func findKeyConflict(kb clientconfig.TUIKeybindings, targetID, candidate string) string {
	normCand, ok := clientconfig.NormalizeTUIKeySpec(candidate)
	if !ok {
		return ""
	}
	for _, a := range tuiKeyActions {
		if a.ID == targetID {
			continue
		}
		cur, okCur := clientconfig.NormalizeTUIKeySpec(a.Get(kb))
		if okCur && cur == normCand {
			return a.Title
		}
	}
	return ""
}

func keyMsgToBindSpec(msg tea.KeyMsg) (string, bool) {
	if msg.Type == tea.KeyEnter && msg.Alt {
		return "alt+enter", true
	}
	return clientconfig.NormalizeTUIKeySpec(msg.String())
}

func formatBindingUpdate(action tuiKeyAction, combo string) string {
	return fmt.Sprintf("%s bound to %s", action.Title, combo)
}
