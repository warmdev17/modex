package tui

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/ptybroker"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/worker"
	"github.com/warmdev/modex/internal/worktree"
)

func defaultDialer(clientID string) HubDialer {
	return func(ctx context.Context, stateDir string, opts supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
		if opts.ClientID == "" {
			opts.ClientID = clientID
		}
		hc, ep, err := hubclient.DialLocal(ctx, stateDir, opts)
		if err != nil {
			return nil, ep, err
		}
		return hc, ep, nil
	}
}

func builtinSlashCommands() []SlashItem {
	return []SlashItem{
		{Name: "new", Description: "Start a new chat with any ready runtime", Kind: "builtin", Builtin: true},
		{Name: "sessions", Description: "Switch to another conversation", Kind: "builtin", Builtin: true},
		{Name: "model", Description: "Choose model for the active runtime", Kind: "builtin", Builtin: true},
		{Name: "mode", Description: "Switch session mode (e.g. /mode plan or /mode default)", Kind: "builtin", Builtin: true},
		{Name: "paste", Description: "Paste clipboard screenshot/image or text into composer (Ctrl+V)", Kind: "builtin", Builtin: true},
		{Name: "attach", Description: "Attach local image or file path (/attach <path>)", Kind: "builtin", Builtin: true},
		{Name: "clear-attachments", Description: "Clear queued attachments from composer", Kind: "builtin", Builtin: true},
		{Name: "detail", Description: "Toggle Vibe summary vs Tech tool details", Kind: "builtin", Builtin: true},
		{Name: "sidebar", Description: "Show or hide right cockpit sidebar", Kind: "builtin", Builtin: true},
		{Name: "term", Description: "Toggle embedded host PTY terminal drawer", Kind: "builtin", Builtin: true},
		{Name: "stop", Description: "Interrupt active turn", Kind: "builtin", Builtin: true},
		{Name: "copy", Description: "Copy last assistant reply via OSC 52", Kind: "builtin", Builtin: true},
		{Name: "help", Description: "Show keyboard shortcuts and commands", Kind: "builtin", Builtin: true},
	}
}

func fetchBootstrap(ctx context.Context, hub HubTransport, workspace string) bootstrapDataMsg {
	var msg bootstrapDataMsg
	if raw, err := hub.Call(ctx, "agents/list", map[string]any{"workspace": workspace}); err == nil {
		msg.agents = parseAgentsList(raw)
	} else {
		msg.err = err
		return msg
	}

	for _, ag := range msg.agents {
		if !ag.Ready {
			continue
		}
		if raw, err := hub.Call(ctx, "threads/list", map[string]any{"agent": ag.ID, "workspace": workspace, "limit": 20}); err == nil {
			msg.sessions = append(msg.sessions, parseThreadsList(raw, ag.ID, workspace)...)
		}
	}

	if raw, err := hub.Call(ctx, "workers/list", map[string]any{"workspace": workspace}); err == nil {
		var w struct {
			Workers []worker.Record `json:"workers"`
		}
		if json.Unmarshal(raw, &w) == nil {
			msg.workers = w.Workers
		}
	}
	if raw, err := hub.Call(ctx, "worktrees/list", map[string]any{"workspace": workspace}); err == nil {
		var wt worktree.ListResult
		if json.Unmarshal(raw, &wt) == nil {
			msg.worktrees = wt.Worktrees
		}
	}
	if raw, err := hub.Call(ctx, "term/list", map[string]any{"workspace": workspace}); err == nil {
		var tl struct {
			Terms []ptybroker.SessionInfo `json:"terms"`
		}
		if json.Unmarshal(raw, &tl) == nil {
			msg.terms = tl.Terms
		}
	}
	return msg
}

func parseAgentsList(raw json.RawMessage) []AgentInfo {
	var payload struct {
		Data []struct {
			ID           string   `json:"id"`
			Label        string   `json:"label"`
			Ready        bool     `json:"ready"`
			Reason       string   `json:"reason"`
			AuthSummary  string   `json:"auth_summary"`
			Capabilities []string `json:"capabilities"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil
	}
	out := make([]AgentInfo, 0, len(payload.Data))
	for _, a := range payload.Data {
		out = append(out, AgentInfo{
			ID:           a.ID,
			Label:        a.Label,
			Ready:        a.Ready,
			Reason:       a.Reason,
			AuthSummary:  a.AuthSummary,
			Capabilities: a.Capabilities,
		})
	}
	return out
}

func parseThreadsList(raw json.RawMessage, agentID, fallbackWS string) []SessionItem {
	var payload struct {
		Data []struct {
			ID        string `json:"id"`
			Agent     string `json:"agent"`
			Name      string `json:"name"`
			Preview   string `json:"preview"`
			Workspace string `json:"workspace"`
			CWD       string `json:"cwd"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil
	}
	out := make([]SessionItem, 0, len(payload.Data))
	for _, item := range payload.Data {
		title := strings.TrimSpace(item.Name)
		if title == "" {
			title = strings.TrimSpace(item.Preview)
		}
		if title == "" {
			title = "Untitled conversation"
		}
		ag := strings.TrimSpace(item.Agent)
		if ag == "" {
			ag = agentID
		}
		ws := strings.TrimSpace(item.Workspace)
		if ws == "" {
			ws = strings.TrimSpace(item.CWD)
		}
		if ws == "" {
			ws = fallbackWS
		}
		out = append(out, SessionItem{
			ID:        item.ID,
			Agent:     ag,
			Title:     hubclient.SanitizeTerminalText(title),
			Workspace: ws,
		})
	}
	return out
}

func parseModelsList(raw json.RawMessage) []ModelInfo {
	var payload struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
			Name        string `json:"name"`
			IsDefault   bool   `json:"isDefault"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil
	}
	out := make([]ModelInfo, 0, len(payload.Data))
	for _, m := range payload.Data {
		label := m.DisplayName
		if label == "" {
			label = m.Name
		}
		if label == "" {
			label = m.ID
		}
		out = append(out, ModelInfo{
			ID:          m.ID,
			DisplayName: hubclient.SanitizeTerminalText(label),
			IsDefault:   m.IsDefault,
		})
	}
	return out
}

func parseSlashCommands(raw json.RawMessage) []SlashItem {
	var payload struct {
		Available bool `json:"available"`
		Commands  []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Kind        string `json:"kind"`
		} `json:"commands"`
	}
	if json.Unmarshal(raw, &payload) != nil || !payload.Available {
		return nil
	}
	out := make([]SlashItem, 0, len(payload.Commands))
	for _, c := range payload.Commands {
		if strings.TrimSpace(c.Name) == "" {
			continue
		}
		out = append(out, SlashItem{
			Name:        strings.TrimPrefix(strings.TrimSpace(c.Name), "/"),
			Description: hubclient.SanitizeTerminalText(c.Description),
			Kind:        c.Kind,
		})
	}
	return out
}

func parseWorkspaceFiles(raw json.RawMessage) []FileEntry {
	var payload struct {
		Files []struct {
			Name         string `json:"name"`
			RelativePath string `json:"relative_path"`
		} `json:"files"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil
	}
	out := make([]FileEntry, 0, len(payload.Files))
	for _, f := range payload.Files {
		if f.RelativePath == "" {
			continue
		}
		out = append(out, FileEntry{
			Name:         hubclient.SanitizeTerminalText(f.Name),
			RelativePath: hubclient.SanitizeTerminalText(f.RelativePath),
		})
	}
	return out
}

func parseDecisionEvent(raw json.RawMessage) (DecisionItem, bool) {
	var wire struct {
		DecisionID string `json:"decision_id"`
		Method     string `json:"method"`
		ThreadID   string `json:"thread_id"`
		Context    struct {
			Reason             string         `json:"reason"`
			Command            string         `json:"command"`
			AvailableDecisions []string       `json:"availableDecisions"`
			Questions          []QuestionItem `json:"questions"`
			Path               string         `json:"path"`
		} `json:"context"`
	}
	if json.Unmarshal(raw, &wire) != nil || strings.TrimSpace(wire.DecisionID) == "" {
		return DecisionItem{}, false
	}
	choices := wire.Context.AvailableDecisions
	if wire.Method == "item/fileChange/requestApproval" && len(choices) == 0 {
		choices = []string{"accept", "decline", "cancel"}
	}
	var extra []string
	if strings.TrimSpace(wire.Context.Path) != "" {
		extra = append(extra, "Path: "+hubclient.SanitizeTerminalText(wire.Context.Path))
	}
	return DecisionItem{
		ID:        wire.DecisionID,
		Method:    wire.Method,
		ThreadID:  wire.ThreadID,
		Reason:    hubclient.SanitizeTerminalText(wire.Context.Reason),
		Command:   hubclient.SanitizeTerminalText(wire.Context.Command),
		Choices:   choices,
		Questions: wire.Context.Questions,
		Extra:     extra,
	}, true
}

func openThreadSnapshot(ctx context.Context, hub HubTransport, agent AgentInfo, threadID, workspace string, startNew bool, snapshots []supervisor.HubEvent) threadOpenedMsg {
	msg := threadOpenedMsg{agent: agent.ID, workspace: workspace}
	var preloadedModels []ModelInfo
	loadModels := func() []ModelInfo {
		if preloadedModels != nil {
			return preloadedModels
		}
		if rawModels, merr := hub.Call(ctx, "models/list", map[string]any{"agent": agent.ID, "workspace": workspace}); merr == nil {
			preloadedModels = parseModelsList(rawModels)
		}
		return preloadedModels
	}
	if startNew {
		startParams := map[string]any{"agent": agent.ID, "workspace": workspace}
		if agent.HasCapability("requires_start_model") {
			if picked := defaultModelID(loadModels()); picked != "" {
				startParams["model"] = picked
			}
		}
		startRes, err := hub.Call(ctx, "threads/start", startParams)
		if err != nil {
			msg.err = err
			return msg
		}
		var started struct {
			Thread struct {
				ID    string `json:"id"`
				Model string `json:"model"`
				Mode  string `json:"mode"`
			} `json:"thread"`
		}
		if json.Unmarshal(startRes, &started) != nil || started.Thread.ID == "" {
			msg.err = errors.New("runtime returned empty thread ID")
			return msg
		}
		threadID = started.Thread.ID
		msg.model = started.Thread.Model
		msg.mode = started.Thread.Mode
	}
	msg.threadID = threadID

	readRaw, err := hub.Call(ctx, "threads/read", map[string]any{
		"thread_id":     threadID,
		"workspace":     workspace,
		"include_turns": true,
		"limit":         40,
	})
	if err != nil {
		msg.err = err
		return msg
	}
	msg.historySeq = hub.LastCursor()

	var hist struct {
		Active   bool   `json:"active_turn"`
		ActiveID string `json:"active_turn_id"`
		Mode     string `json:"mode"`
		Model    string `json:"model"`
		Thread   struct {
			Agent string `json:"agent"`
			Model string `json:"model"`
			Mode  string `json:"mode"`
		} `json:"thread"`
		Messages []struct {
			ID          string  `json:"id"`
			Role        string  `json:"role"`
			Text        string  `json:"text"`
			DisplayText *string `json:"display_text"`
			Attachments []struct {
				Path string `json:"path"`
				Name string `json:"name"`
				Kind string `json:"kind"`
			} `json:"attachments"`
		} `json:"messages"`
	}
	if json.Unmarshal(readRaw, &hist) != nil {
		msg.err = errors.New("invalid threads/read response")
		return msg
	}
	msg.activeTurn = hist.ActiveID
	if msg.agent == "" && hist.Thread.Agent != "" {
		agent.ID = hist.Thread.Agent
		msg.agent = hist.Thread.Agent
	}
	if hist.Mode != "" {
		msg.mode = hist.Mode
	} else if hist.Thread.Mode != "" {
		msg.mode = hist.Thread.Mode
	}
	if hist.Model != "" {
		msg.model = hist.Model
	} else if hist.Thread.Model != "" {
		msg.model = hist.Thread.Model
	}
	for _, m := range hist.Messages {
		bodyText := m.Text
		if m.DisplayText != nil {
			bodyText = *m.DisplayText
		}
		if strings.TrimSpace(bodyText) == "" && len(m.Attachments) == 0 {
			continue
		}
		var atts []AttachmentItem
		for _, a := range m.Attachments {
			name := firstNonEmpty(a.Name, filepath.Base(a.Path))
			atts = append(atts, AttachmentItem{Path: a.Path, Name: hubclient.SanitizeTerminalText(name), Kind: a.Kind})
		}
		msg.messages = append(msg.messages, ChatMessage{
			ID:          m.ID,
			Role:        m.Role,
			Text:        hubclient.SanitizeTerminalText(bodyText),
			Attachments: atts,
			CreatedAt:   time.Now(),
		})
	}

	msg.models = loadModels()
	if msg.model == "" {
		msg.model = defaultModelID(msg.models)
	}
	if agent.HasCapability("slash_commands") {
		if rawCmds, cerr := hub.Call(ctx, "threads/commands", map[string]any{"thread_id": threadID, "workspace": workspace}); cerr == nil {
			msg.slashCmds = parseSlashCommands(rawCmds)
		}
	}
	for _, snap := range snapshots {
		if snap.Event == "decision/required" {
			if d, ok := parseDecisionEvent(snap.Params); ok && (d.ThreadID == "" || d.ThreadID == threadID) {
				msg.decisions = append(msg.decisions, d)
			}
		}
	}
	sort.SliceStable(msg.decisions, func(i, j int) bool { return msg.decisions[i].ID < msg.decisions[j].ID })
	return msg
}

func defaultModelID(models []ModelInfo) string {
	picked := ""
	for _, m := range models {
		if picked == "" {
			picked = m.ID
		}
		if m.IsDefault {
			return m.ID
		}
	}
	return picked
}
