package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const computerSlashUsage = "Usage: /computer [status|stop|reload-ext]"

type computerSlashResultMsg struct {
	action  string
	summary string
	err     error
}

func (m *Model) handleComputerSlash(arg string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(strings.TrimSpace(arg))
	sub := "status"
	if len(fields) > 0 {
		sub = strings.ToLower(fields[0])
	}
	switch sub {
	case "status":
		if len(fields) > 1 {
			return m, m.showNotice(computerSlashUsage, true)
		}
		return m, m.computerStatusCmd()
	case "stop":
		if len(fields) > 1 {
			return m, m.showNotice(computerSlashUsage, true)
		}
		return m, m.computerSimpleCallCmd("stop", "computer/panic_stop", "Computer Use stopped")
	case "reload-ext", "reload":
		if len(fields) > 1 {
			return m, m.showNotice(computerSlashUsage, true)
		}
		return m, m.computerSimpleCallCmd("reload-ext", "computer/browser/reload_extension", "Browser companion reload requested")
	default:
		return m, m.showNotice(computerSlashUsage, true)
	}
}

func (m *Model) computerStatusCmd() tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg {
			return computerSlashResultMsg{action: "status", summary: "Host not connected", err: errHubReconnecting}
		}
	}
	return func() tea.Msg {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		statusRaw, statusErr := hub.Call(rctx, "computer/status", map[string]any{})
		if statusErr != nil {
			return computerSlashResultMsg{action: "status", summary: "Computer status failed: " + statusErr.Error(), err: statusErr}
		}
		parts := make([]string, 0, 3)
		if len(statusRaw) > 0 {
			var st struct {
				Session *struct {
					State string `json:"state"`
				} `json:"session"`
				Browser struct {
					InternalRunning    bool   `json:"internal_running"`
					ExtensionConnected bool   `json:"extension_connected"`
					ViewSource         string `json:"view_source"`
					Tabs               []struct {
						ID string `json:"id"`
					} `json:"tabs"`
				} `json:"browser"`
			}
			if json.Unmarshal(statusRaw, &st) == nil {
				sandbox := "stopped"
				if st.Session != nil && strings.TrimSpace(st.Session.State) != "" {
					sandbox = strings.TrimSpace(st.Session.State)
				}
				engine := firstNonEmpty(strings.TrimSpace(st.Browser.ViewSource), "none")
				extState := "disconnected"
				if st.Browser.ExtensionConnected {
					extState = "connected"
				} else if st.Browser.InternalRunning {
					extState = "internal"
				}
				parts = append(parts, fmt.Sprintf("sandbox=%s", sandbox))
				parts = append(parts, fmt.Sprintf("browser=%s (%s, %d tabs)", engine, extState, len(st.Browser.Tabs)))
			}
		}
		if len(parts) == 0 {
			parts = append(parts, "ready")
		}
		return computerSlashResultMsg{action: "status", summary: "Computer: " + strings.Join(parts, " · ")}
	}
}

func (m *Model) computerSimpleCallCmd(action, method, okSummary string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg {
			return computerSlashResultMsg{action: action, summary: "Host not connected", err: errHubReconnecting}
		}
	}
	return func() tea.Msg {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := hub.Call(rctx, method, map[string]any{}); err != nil {
			return computerSlashResultMsg{action: action, summary: "Computer " + action + " failed: " + err.Error(), err: err}
		}
		return computerSlashResultMsg{action: action, summary: okSummary}
	}
}
