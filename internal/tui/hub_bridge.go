package tui

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/hubclient"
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

const (
	defaultHistoryReadLimit     = 50
	maxHistoryAutoBackfillPages = 6
)

func builtinSlashCommands() []SlashItem {
	return []SlashItem{
		{Name: "new", Description: "Start a new chat with any ready runtime", Kind: "builtin", Builtin: true},
		{Name: "home", Description: "Return to Modex launch screen", Kind: "builtin", Builtin: true},
		{Name: "sessions", Description: "Switch, rename (Ctrl+R) or delete (Ctrl+X) conversations", Kind: "builtin", Builtin: true},
		{Name: "hosts", Description: "Switch between Local & saved SSH / Cloud Relay hosts (/hosts)", Kind: "builtin", Builtin: true},
		{Name: "cloud", Description: "Sign in to Modex Cloud, list computers & link this host (/cloud)", Kind: "builtin", Builtin: true},
		{Name: "snip", Description: "Insert, search, or manage synced prompt snippets (/snip [add|save|edit|rm|name])", Kind: "builtin", Builtin: true},
		{Name: "sound", Description: "Set or reset custom alert sound (/sound [<path>|reset])", Kind: "builtin", Builtin: true},
		{Name: "workspace", Description: "Switch active workspace or remote project (/workspace [path])", Kind: "builtin", Builtin: true},
		{Name: "files", Description: "Browse workspace files, view highlighted code, or open in $EDITOR", Kind: "builtin", Builtin: true},
		{Name: "agents", Description: "Filter & inspect subagent activity (/agents [all|running|done])", Kind: "builtin", Builtin: true},
		{Name: "view", Description: "View a workspace file with syntax highlighting (/view <path>)", Kind: "builtin", Builtin: true},
		{Name: "edit", Description: "Open a local workspace file in $VISUAL / $EDITOR (/edit <path>)", Kind: "builtin", Builtin: true},
		{Name: "resume", Description: "Resume the most recent exited conversation", Kind: "builtin", Builtin: true},
		{Name: "rename", Description: "Rename the active conversation (/rename <title>)", Kind: "builtin", Builtin: true},
		{Name: "export", Description: "Export active conversation as Markdown (/export [path])", Kind: "builtin", Builtin: true},
		{Name: "fork", Description: "Fork the active conversation into a new branch", Kind: "builtin", Builtin: true},
		{Name: "pin", Description: "Pin or unpin the active conversation (synced with Desktop)", Kind: "builtin", Builtin: true},
		{Name: "queue", Description: "Queue follow-up prompts after current turn (/queue [add|list|send|pause|resume|clear])", Kind: "builtin", Builtin: true},
		{Name: "delete", Description: "Delete the active conversation (confirms first)", Kind: "builtin", Builtin: true},
		{Name: "checkpoints", Description: "Inspect, preview, restore or undo workspace checkpoints", Kind: "builtin", Builtin: true},
		{Name: "find", Description: "Search transcript messages (Ctrl+F)", Kind: "builtin", Builtin: true},
		{Name: "search", Description: "Search across sessions & cached messages (/search [query])", Kind: "builtin", Builtin: true},
		{Name: "bookmark", Description: "Manage saved message bookmarks (/bookmark [list|add|remove|toggle])", Kind: "builtin", Builtin: true},
		{Name: "insights", Description: "Show session context, durations, tools & diff insights", Kind: "builtin", Builtin: true},
		{Name: "prompts", Description: "Jump to an earlier user prompt (Ctrl+G)", Kind: "builtin", Builtin: true},
		{Name: "model", Description: "Choose model or save default (/model [default [id [effort]|clear]])", Kind: "builtin", Builtin: true},
		{Name: "agent", Description: "Choose agent or set default (/agent [default [id|clear]])", Kind: "builtin", Builtin: true},
		{Name: "effort", Description: "Select reasoning or thinking effort level", Kind: "builtin", Builtin: true},
		{Name: "mode", Description: "Switch session mode (e.g. /mode plan or /mode default)", Kind: "builtin", Builtin: true},
		{Name: "planner", Description: "Choose Antigravity Orchestrator planner model", Kind: "builtin", Builtin: true},
		{Name: "executor", Description: "Choose Antigravity Orchestrator executor model", Kind: "builtin", Builtin: true},
		{Name: "permissions", Description: "Inspect or switch execution permission profile", Kind: "builtin", Builtin: true},
		{Name: "accounts", Description: "List, switch, create or sign in host accounts", Kind: "builtin", Builtin: true},
		{Name: "orch", Description: "Inspect Orchestrator roles & runs (/orch [open|start|role|approve|revise|followup|cleanup|auto])", Kind: "builtin", Builtin: true},
		{Name: "stash", Description: "Manage Git stashes (/stash [save|pop|apply|drop])", Kind: "builtin", Builtin: true},
		{Name: "takeover", Description: "Take over active session ownership (/takeover confirm)", Kind: "builtin", Builtin: true},
		{Name: "update", Description: "Check or apply host update (/update [check|apply])", Kind: "builtin", Builtin: true},
		{Name: "computer", Description: "Control host computer & browser companion (/computer [status|stop|reload-ext])", Kind: "builtin", Builtin: true},
		{Name: "older", Description: "Load earlier messages in this conversation", Kind: "builtin", Builtin: true},
		{Name: "usage", Description: "Inspect context window and provider quota limits", Kind: "builtin", Builtin: true},
		{Name: "paste", Description: "Paste clipboard screenshot/image or text into composer (Ctrl+V)", Kind: "builtin", Builtin: true},
		{Name: "attach", Description: "Attach local image or file path (/attach <path>)", Kind: "builtin", Builtin: true},
		{Name: "clear-attachments", Description: "Clear queued attachments from composer", Kind: "builtin", Builtin: true},
		{Name: "detail", Description: "Toggle Vibe summary vs Tech tool details", Kind: "builtin", Builtin: true},
		{Name: "sidebar", Description: "Show or hide the cockpit sidebar", Kind: "builtin", Builtin: true},
		{Name: "theme", Description: "Choose UI theme across 19 Dark & Light palettes (/theme [id])", Kind: "builtin", Builtin: true},
		{Name: "accent", Description: "Choose global accent color preset (/accent [id])", Kind: "builtin", Builtin: true},
		{Name: "keys", Description: "Inspect or customize TUI keybindings (/keys [action combo|reset])", Kind: "builtin", Builtin: true},
		{Name: "settings", Description: "Configure TUI & appearance settings (~/.config/modex/)", Kind: "builtin", Builtin: true},
		{Name: "jump", Description: "Open thread or run from the latest notification", Kind: "builtin", Builtin: true},
		{Name: "stop", Description: "Interrupt active turn", Kind: "builtin", Builtin: true},
		{Name: "copy", Description: "Copy last assistant reply via OSC 52", Kind: "builtin", Builtin: true},
		{Name: "help", Description: "Show keyboard shortcuts and commands", Kind: "builtin", Builtin: true},
	}
}

func fetchBootstrap(ctx context.Context, hub HubTransport, workspace string) bootstrapDataMsg {
	return fetchBootstrapForHost(ctx, hub, workspace, false)
}

func fetchBootstrapForHost(ctx context.Context, hub HubTransport, workspace string, isRemote bool) bootstrapDataMsg {
	var msg bootstrapDataMsg
	agParams := map[string]any{}
	if workspace != "" {
		agParams["workspace"] = workspace
	}
	if raw, err := hub.Call(ctx, "agents/list", agParams); err == nil {
		msg.agents = parseAgentsList(raw)
	} else {
		msg.err = err
		return msg
	}

	var (
		wg        sync.WaitGroup
		sessions  []SessionItem
		orchRuns  []OrchRunSummary
		workers   []worker.Record
		worktrees []worktree.WorktreeInfo
		projects  []RemoteProjectItem
	)
	wg.Add(4)
	if isRemote {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if raw, err := hub.Call(ctx, "projects/list", map[string]any{"limit": 100}); err == nil {
				projects = parseProjectsList(raw)
			}
		}()
	}
	go func() {
		defer wg.Done()
		sessions = fetchSessionsForHost(ctx, hub, msg.agents, workspace, isRemote)
	}()
	go func() {
		defer wg.Done()
		params := map[string]any{}
		if workspace != "" {
			params["workspace"] = workspace
		}
		if raw, err := hub.Call(ctx, "orchestrator/run/list", params); err == nil {
			orchRuns = parseOrchRuns(raw)
		}
	}()
	go func() {
		defer wg.Done()
		params := map[string]any{}
		if workspace != "" {
			params["workspace"] = workspace
		}
		if raw, err := hub.Call(ctx, "workers/list", params); err == nil {
			var w struct {
				Workers []worker.Record `json:"workers"`
			}
			if json.Unmarshal(raw, &w) == nil {
				workers = w.Workers
			}
		}
	}()
	go func() {
		defer wg.Done()
		if isRemote && strings.TrimSpace(workspace) == "" {
			return
		}
		if raw, err := hub.Call(ctx, "worktrees/list", map[string]any{"workspace": workspace}); err == nil {
			var wt worktree.ListResult
			if json.Unmarshal(raw, &wt) == nil {
				worktrees = wt.Worktrees
			}
		}
	}()
	wg.Wait()

	msg.sessions = sessions
	msg.orchRuns = orchRuns
	msg.workers = workers
	msg.worktrees = worktrees
	msg.projects = projects
	return msg
}

func fetchSessions(ctx context.Context, hub HubTransport, agents []AgentInfo, workspace string) []SessionItem {
	return fetchSessionsForHost(ctx, hub, agents, workspace, false)
}

func fetchSessionsForHost(ctx context.Context, hub HubTransport, agents []AgentInfo, workspace string, allWorkspaces bool) []SessionItem {
	sessionPages := make([][]SessionItem, len(agents))
	var wg sync.WaitGroup
	for i, ag := range agents {
		if !ag.Ready {
			continue
		}
		wg.Add(1)
		go func(idx int, agentID string) {
			defer wg.Done()
			params := map[string]any{"agent": agentID, "limit": 20}
			if workspace != "" {
				params["workspace"] = workspace
			}
			if allWorkspaces {
				params["all_workspaces"] = true
			}
			if raw, err := hub.Call(ctx, "threads/list", params); err == nil {
				sessionPages[idx] = parseThreadsList(raw, agentID, workspace)
			}
		}(i, ag.ID)
	}
	wg.Wait()

	var sessions []SessionItem
	for _, page := range sessionPages {
		sessions = append(sessions, page...)
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt > sessions[j].UpdatedAt
	})
	return sessions
}

func parseProjectsList(raw json.RawMessage) []RemoteProjectItem {
	var payload struct {
		Data []RemoteProjectItem `json:"data"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil
	}
	out := make([]RemoteProjectItem, 0, len(payload.Data))
	for _, p := range payload.Data {
		root := strings.TrimSpace(p.Root)
		if root == "" {
			continue
		}
		out = append(out, RemoteProjectItem{
			ID:   strings.TrimSpace(p.ID),
			Name: hubclient.SanitizeTerminalText(strings.TrimSpace(p.Name)),
			Root: root,
		})
	}
	return out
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

func normalizeTimestampMs(vals ...float64) int64 {
	for _, v := range vals {
		if v <= 0 {
			continue
		}
		n := int64(v)
		if n <= 0 {
			continue
		}
		if n < 1_000_000_000_000 {
			return n * 1000
		}
		return n
	}
	return 0
}

func parseThreadsList(raw json.RawMessage, agentID, fallbackWS string) []SessionItem {
	var payload struct {
		Data []struct {
			ID          string  `json:"id"`
			Agent       string  `json:"agent"`
			Name        string  `json:"name"`
			Preview     string  `json:"preview"`
			Workspace   string  `json:"workspace"`
			CWD         string  `json:"cwd"`
			UpdatedAtMs float64 `json:"updated_at_ms"`
			UpdatedAt   float64 `json:"updated_at"`
			UpdatedAtCC float64 `json:"updatedAt"`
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
			UpdatedAt: normalizeTimestampMs(item.UpdatedAtMs, item.UpdatedAt, item.UpdatedAtCC),
		})
	}
	return out
}

func parseModelsList(raw json.RawMessage) []ModelInfo {
	var payload struct {
		Data []struct {
			ID                        string `json:"id"`
			Model                     string `json:"model"`
			DisplayName               string `json:"displayName"`
			Name                      string `json:"name"`
			IsDefault                 bool   `json:"isDefault"`
			DefaultReasoningEffort    string `json:"defaultReasoningEffort"`
			SupportedReasoningEfforts []struct {
				ReasoningEffort string `json:"reasoningEffort"`
				Effort          string `json:"effort"`
				Value           string `json:"value"`
				Description     string `json:"description"`
			} `json:"supportedReasoningEfforts"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil
	}
	out := make([]ModelInfo, 0, len(payload.Data))
	for _, m := range payload.Data {
		id := strings.TrimSpace(firstNonEmpty(m.Model, m.ID))
		if id == "" {
			continue
		}
		label := strings.TrimSpace(firstNonEmpty(m.DisplayName, m.Name, id))
		var efforts []EffortOption
		seenEff := make(map[string]bool, len(m.SupportedReasoningEfforts))
		for _, e := range m.SupportedReasoningEfforts {
			val := strings.TrimSpace(firstNonEmpty(e.ReasoningEffort, e.Effort, e.Value))
			if val == "" || seenEff[val] {
				continue
			}
			seenEff[val] = true
			efforts = append(efforts, EffortOption{
				Value:       val,
				Label:       formatEffortLabel(val),
				Description: singleLineTruncate(e.Description, 96),
			})
		}
		out = append(out, ModelInfo{
			ID:               id,
			DisplayName:      hubclient.SanitizeTerminalText(label),
			IsDefault:        m.IsDefault,
			DefaultEffort:    strings.TrimSpace(m.DefaultReasoningEffort),
			SupportedEfforts: efforts,
		})
	}
	return out
}

type rawOptionChoice struct {
	Value       string            `json:"value"`
	Name        string            `json:"name"`
	Label       string            `json:"label"`
	Description string            `json:"description"`
	Group       string            `json:"group"`
	Options     []json.RawMessage `json:"options"`
}

func flattenRawOptionChoices(items []json.RawMessage, inheritedGroup string) []SessionOptionChoice {
	var out []SessionOptionChoice
	for _, rawItem := range items {
		var item rawOptionChoice
		if json.Unmarshal(rawItem, &item) != nil {
			continue
		}
		if len(item.Options) > 0 {
			grp := singleLineTruncate(firstNonEmpty(item.Name, item.Group, inheritedGroup), 48)
			out = append(out, flattenRawOptionChoices(item.Options, grp)...)
			continue
		}
		val := strings.TrimSpace(item.Value)
		if val == "" {
			continue
		}
		lbl := singleLineTruncate(firstNonEmpty(item.Name, item.Label, val), 72)
		desc := singleLineTruncate(item.Description, 96)
		grp := singleLineTruncate(firstNonEmpty(item.Group, inheritedGroup), 48)
		out = append(out, SessionOptionChoice{
			Value:       val,
			Label:       lbl,
			Description: desc,
			Group:       grp,
		})
	}
	return out
}

type parsedSessionOptions struct {
	HasOptions   bool
	Model        string
	Mode         string
	ThoughtLevel string
	Models       []ModelInfo
	Modes        []string
	ModeOptions  []ModeOption
	ThoughtOpts  []EffortOption
	Planner      *SessionOption
	Executor     *SessionOption
}

func parseSessionOptionsFull(raw json.RawMessage) parsedSessionOptions {
	var payload struct {
		Options       []json.RawMessage `json:"options"`
		ConfigOptions []json.RawMessage `json:"configOptions"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return parsedSessionOptions{}
	}
	rawList := payload.Options
	if len(rawList) == 0 {
		rawList = payload.ConfigOptions
	}
	if len(rawList) == 0 {
		return parsedSessionOptions{}
	}
	out := parsedSessionOptions{HasOptions: true}
	for _, rawOpt := range rawList {
		var opt struct {
			ID           string            `json:"id"`
			Name         string            `json:"name"`
			Category     string            `json:"category"`
			CurrentValue string            `json:"currentValue"`
			Options      []json.RawMessage `json:"options"`
		}
		if json.Unmarshal(rawOpt, &opt) != nil {
			continue
		}
		id := strings.TrimSpace(opt.ID)
		cat := strings.TrimSpace(opt.Category)
		curVal := strings.TrimSpace(opt.CurrentValue)
		choices := flattenRawOptionChoices(opt.Options, "")
		parsedOpt := &SessionOption{
			ID:           id,
			Name:         singleLineTruncate(firstNonEmpty(opt.Name, id), 48),
			Category:     cat,
			CurrentValue: curVal,
			Options:      choices,
		}

		switch {
		case id == "model" || cat == "model":
			out.Model = curVal
			for _, c := range choices {
				out.Models = append(out.Models, ModelInfo{
					ID:          c.Value,
					DisplayName: firstNonEmpty(c.Label, c.Value),
					IsDefault:   c.Value == out.Model,
				})
			}
		case id == "mode":
			out.Mode = curVal
			for _, c := range choices {
				out.Modes = append(out.Modes, c.Value)
				out.ModeOptions = append(out.ModeOptions, ModeOption{
					ID:          c.Value,
					Label:       firstNonEmpty(c.Label, formatEffortLabel(c.Value), c.Value),
					Description: c.Description,
				})
			}
		case id == "thought_level" || cat == "thought_level":
			out.ThoughtLevel = curVal
			for _, c := range choices {
				out.ThoughtOpts = append(out.ThoughtOpts, EffortOption{
					Value:       c.Value,
					Label:       firstNonEmpty(c.Label, formatEffortLabel(c.Value), c.Value),
					Description: c.Description,
				})
			}
		case id == "orchestrator_planner":
			out.Planner = parsedOpt
		case id == "orchestrator_executor":
			out.Executor = parsedOpt
		}
	}
	return out
}

func parseSessionOptions(raw json.RawMessage) (modelID, mode string, models []ModelInfo, modes []string) {
	full := parseSessionOptionsFull(raw)
	return full.Model, full.Mode, full.Models, full.Modes
}

func modelDisplayName(id string, models []ModelInfo) string {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return ""
	}
	for _, m := range models {
		if m.ID == cleanID && strings.TrimSpace(m.DisplayName) != "" {
			return hubclient.SanitizeTerminalText(m.DisplayName)
		}
	}
	return hubclient.SanitizeTerminalText(cleanID)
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
	return openThreadWithOptions(ctx, hub, agent, threadID, workspace, startNew, "", "", snapshots)
}

func openThreadWithOptions(ctx context.Context, hub HubTransport, agent AgentInfo, threadID, workspace string, startNew bool, reqModel, reqMode string, snapshots []supervisor.HubEvent) threadOpenedMsg {
	return openThreadStage1(ctx, hub, agent, threadID, workspace, startNew, reqModel, reqMode, nil, nil, snapshots)
}

func openThreadStage1(ctx context.Context, hub HubTransport, agent AgentInfo, threadID, workspace string, startNew bool, reqModel, reqMode string, cachedModels []ModelInfo, cachedSlash []SlashItem, snapshots []supervisor.HubEvent) threadOpenedMsg {
	return openThreadStage1WithEffort(ctx, hub, agent, threadID, workspace, startNew, reqModel, "", reqMode, cachedModels, cachedSlash, snapshots)
}

func openThreadStage1WithEffort(ctx context.Context, hub HubTransport, agent AgentInfo, threadID, workspace string, startNew bool, reqModel, reqEffort, reqMode string, cachedModels []ModelInfo, cachedSlash []SlashItem, snapshots []supervisor.HubEvent) threadOpenedMsg {
	msg := threadOpenedMsg{agent: agent.ID, workspace: workspace}
	var preloadedModels []ModelInfo
	if len(cachedModels) > 0 {
		preloadedModels = slices.Clone(cachedModels)
	}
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
		picked := strings.TrimSpace(reqModel)
		if picked != "" {
			// Validate against known catalog when already loaded so stale defaults fall back gracefully.
			if loaded := preloadedModels; len(loaded) > 0 {
				found := false
				for _, md := range loaded {
					if md.ID == picked {
						found = true
						break
					}
				}
				if !found {
					picked = ""
					reqEffort = ""
				}
			}
		}
		if picked != "" {
			startParams["model"] = picked
		} else if agent.HasCapability("requires_start_model") {
			if def := defaultModelID(loadModels()); def != "" {
				startParams["model"] = def
				picked = def
			}
		}
		if eff := strings.TrimSpace(reqEffort); eff != "" && agent.HasCapability("start_options") && agent.HasCapability("session_options") {
			startParams["effort"] = eff
		}
		if mMode := strings.TrimSpace(reqMode); mMode != "" && mMode != "default" && agent.HasCapability("session_options") {
			startParams["mode"] = mMode
		}
		startRes, err := hub.Call(ctx, "threads/start", startParams)
		if err != nil {
			msg.err = err
			return msg
		}
		var started struct {
			Model  string `json:"model"`
			Effort string `json:"effort"`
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
		msg.model = firstNonEmpty(started.Model, started.Thread.Model, picked)
		msg.effort = firstNonEmpty(started.Effort, strings.TrimSpace(reqEffort))
		msg.mode = started.Thread.Mode
		if strings.TrimSpace(reqMode) == "plan" && !agent.HasCapability("session_options") {
			modeParams := map[string]any{"thread_id": threadID, "workspace": workspace, "mode": "plan"}
			if modeModel := firstNonEmpty(msg.model, picked, defaultModelID(loadModels())); modeModel != "" {
				modeParams["model"] = modeModel
			}
			_, _ = hub.Call(ctx, "threads/mode", modeParams)
			msg.mode = "plan"
		}
	}
	msg.threadID = threadID

	var (
		wg      sync.WaitGroup
		readRaw json.RawMessage
		readErr error
		optsRaw json.RawMessage
		optsErr error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		readRaw, readErr = hub.Call(ctx, "threads/read", map[string]any{
			"thread_id":            threadID,
			"workspace":            workspace,
			"include_turns":        true,
			"include_prompt_index": true,
			"limit":                defaultHistoryReadLimit,
		})
	}()
	if agent.HasCapability("session_options") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			optsRaw, optsErr = hub.Call(ctx, "threads/options", map[string]any{
				"thread_id": threadID,
				"workspace": workspace,
			})
		}()
	}
	wg.Wait()

	if readErr != nil {
		msg.err = readErr
		return msg
	}
	msg.readOK = true
	msg.historySeq = hub.LastCursor()

	var hist historyWirePayload
	if json.Unmarshal(readRaw, &hist) != nil {
		msg.err = errors.New("invalid threads/read response")
		return msg
	}
	msg.activeTurn = strings.TrimSpace(hist.ActiveID)
	if msg.activeTurn == "" && hist.Active {
		msg.activeTurn = "active"
	}
	msg.activeTurnStartedAt = resolveActiveTurnStartedAt(hist, time.Now())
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
	var rawMsgs []historyWireMsg
	msg.messages, rawMsgs, msg.historyCursor, msg.promptAnchor = backfillHistoryPagesWithRaw(ctx, hub, threadID, workspace, hist.Messages, hist.NextCursor, hist.PromptAnchor)
	msg.promptIndex = slices.Clone(hist.PromptIndex)
	msg.subagents = extractSubagentsFromHistory(rawMsgs, msg.activeTurn, true)

	var optModels []ModelInfo
	if optsErr == nil && len(optsRaw) > 0 {
		parsed := parseSessionOptionsFull(optsRaw)
		if parsed.Model != "" {
			msg.model = parsed.Model
		}
		if parsed.Mode != "" {
			msg.mode = parsed.Mode
		}
		if parsed.ThoughtLevel != "" {
			msg.effort = parsed.ThoughtLevel
		}
		if len(parsed.Modes) > 0 {
			msg.availableModes = parsed.Modes
		}
		if len(parsed.ModeOptions) > 0 {
			msg.modeOptions = parsed.ModeOptions
		}
		msg.thoughtOptions = parsed.ThoughtOpts
		msg.plannerOption = parsed.Planner
		msg.executorOption = parsed.Executor
		optModels = parsed.Models
	}

	if len(optModels) > 0 {
		msg.models = optModels
	} else if len(preloadedModels) > 0 {
		msg.models = preloadedModels
	}
	if msg.model == "" {
		msg.model = defaultModelID(msg.models)
	}
	if len(cachedSlash) > 0 {
		msg.slashCmds = slices.Clone(cachedSlash)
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

func containsMessageID(msgs []ChatMessage, id string) bool {
	clean := strings.TrimSpace(id)
	if clean == "" {
		return false
	}
	for i := range msgs {
		if strings.TrimSpace(msgs[i].ID) == clean {
			return true
		}
	}
	return false
}

func backfillHistoryPages(ctx context.Context, hub HubTransport, threadID, workspace string, initialRaw []historyWireMsg, initialCursor string, initialAnchor *PromptAnchor, priorCursors ...string) ([]ChatMessage, string, *PromptAnchor) {
	decoded, _, cursor, anchor := backfillHistoryPagesWithRaw(ctx, hub, threadID, workspace, initialRaw, initialCursor, initialAnchor, priorCursors...)
	return decoded, cursor, anchor
}

func backfillHistoryPagesWithRaw(ctx context.Context, hub HubTransport, threadID, workspace string, initialRaw []historyWireMsg, initialCursor string, initialAnchor *PromptAnchor, priorCursors ...string) ([]ChatMessage, []historyWireMsg, string, *PromptAnchor) {
	seen := make(map[string]bool, len(priorCursors)+maxHistoryAutoBackfillPages+1)
	for _, c := range priorCursors {
		if clean := strings.TrimSpace(c); clean != "" {
			seen[clean] = true
		}
	}
	cursor := strings.TrimSpace(initialCursor)
	if seen[cursor] {
		cursor = ""
	}
	var anchor *PromptAnchor
	if initialAnchor != nil && strings.TrimSpace(initialAnchor.Cursor) != "" {
		anchor = initialAnchor
	}
	combined := slices.Clone(initialRaw)
	decoded := decodeHistoryMessages(combined)
	if hub == nil {
		if cursor == "" || (anchor != nil && containsMessageID(decoded, anchor.ID)) {
			anchor = nil
		}
		return decoded, combined, cursor, anchor
	}
	for pages := 0; pages < maxHistoryAutoBackfillPages && !hasConversationText(decoded) && cursor != "" && ctx.Err() == nil; pages++ {
		seen[cursor] = true
		raw, err := hub.Call(ctx, "threads/read", map[string]any{
			"thread_id":     threadID,
			"workspace":     workspace,
			"include_turns": true,
			"cursor":        cursor,
			"limit":         defaultHistoryReadLimit,
		})
		if err != nil {
			break
		}
		var older historyWirePayload
		if json.Unmarshal(raw, &older) != nil {
			break
		}
		next := strings.TrimSpace(older.NextCursor)
		if older.PromptAnchor != nil && strings.TrimSpace(older.PromptAnchor.Cursor) != "" {
			anchor = older.PromptAnchor
		}
		if len(older.Messages) == 0 && (next == "" || seen[next]) {
			cursor = ""
			anchor = nil
			break
		}
		if len(older.Messages) > 0 {
			combined = slices.Concat(older.Messages, combined)
			decoded = decodeHistoryMessages(combined)
		}
		if seen[next] {
			cursor = ""
			anchor = nil
			break
		}
		cursor = next
	}
	if cursor == "" || (anchor != nil && containsMessageID(decoded, anchor.ID)) {
		anchor = nil
	}
	return decoded, combined, cursor, anchor
}

func hydrateThreadMeta(ctx context.Context, hub HubTransport, agent AgentInfo, threadID, workspace string, needStatus, needModels, needCommands bool) threadMetaHydratedMsg {
	res := threadMetaHydratedMsg{
		threadID:  threadID,
		agent:     agent.ID,
		workspace: workspace,
	}
	var (
		wg        sync.WaitGroup
		statusRaw json.RawMessage
		statusErr error
		modelsRaw json.RawMessage
		modelsErr error
		cmdsRaw   json.RawMessage
		cmdsErr   error
		permRaw   json.RawMessage
		permErr   error
	)
	if needStatus && threadID != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statusRaw, statusErr = fetchThreadStatus(ctx, hub, threadID, workspace, false, true)
		}()
	}
	if needModels && agent.ID != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			modelsRaw, modelsErr = hub.Call(ctx, "models/list", map[string]any{"agent": agent.ID, "workspace": workspace})
		}()
	}
	if needCommands && threadID != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmdsRaw, cmdsErr = hub.Call(ctx, "threads/commands", map[string]any{"thread_id": threadID, "workspace": workspace})
		}()
	}
	if threadID != "" && agent.HasCapability("permission_profiles") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			permRaw, permErr = hub.Call(ctx, "threads/permissions", map[string]any{"thread_id": threadID, "workspace": workspace})
		}()
	}
	wg.Wait()

	if statusErr == nil && len(statusRaw) > 0 {
		full := parseThreadStatusFull(statusRaw)
		if full.Model != "" {
			res.model = full.Model
		}
		if full.Mode != "" {
			res.mode = full.Mode
		}
		if full.Effort != "" {
			res.effort = full.Effort
		}
		if len(full.AvailableModes) > 0 {
			res.availableModes = full.AvailableModes
		}
		if len(full.ModeOptions) > 0 {
			res.modeOptions = full.ModeOptions
		}
		if full.PermissionProfile != "" {
			res.permissionProfile = full.PermissionProfile
		}
		res.permissionSandbox = full.Sandbox
		res.approvalPolicy = full.ApprovalPolicy
		res.approvalsReviewer = full.ApprovalsReviewer
		res.usage = full.Usage
	}
	if modelsErr == nil && len(modelsRaw) > 0 {
		res.models = parseModelsList(modelsRaw)
	}
	if cmdsErr == nil && len(cmdsRaw) > 0 {
		res.slashCmds = parseSlashCommands(cmdsRaw)
	}
	if permErr == nil && len(permRaw) > 0 {
		prof, sb, ap, rev, list := parseSessionPermissions(permRaw)
		if prof != "" {
			res.permissionProfile = prof
		}
		if sb != "" {
			res.permissionSandbox = sb
		}
		if ap != "" {
			res.approvalPolicy = ap
		}
		if rev != "" {
			res.approvalsReviewer = rev
		}
		res.permProfiles = list
	}
	return res
}
