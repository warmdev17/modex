package tui

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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

const defaultHistoryReadLimit = 25

func builtinSlashCommands() []SlashItem {
	return []SlashItem{
		{Name: "new", Description: "Start a new chat with any ready runtime", Kind: "builtin", Builtin: true},
		{Name: "home", Description: "Return to Modex launch screen", Kind: "builtin", Builtin: true},
		{Name: "sessions", Description: "Switch to another conversation", Kind: "builtin", Builtin: true},
		{Name: "model", Description: "Choose model for the active runtime", Kind: "builtin", Builtin: true},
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
	var msg bootstrapDataMsg
	if raw, err := hub.Call(ctx, "agents/list", map[string]any{"workspace": workspace}); err == nil {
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
	)
	wg.Add(4)
	go func() {
		defer wg.Done()
		sessions = fetchSessions(ctx, hub, msg.agents, workspace)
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
		if raw, err := hub.Call(ctx, "workers/list", map[string]any{"workspace": workspace}); err == nil {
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
	return msg
}

func fetchSessions(ctx context.Context, hub HubTransport, agents []AgentInfo, workspace string) []SessionItem {
	sessionPages := make([][]SessionItem, len(agents))
	var wg sync.WaitGroup
	for i, ag := range agents {
		if !ag.Ready {
			continue
		}
		wg.Add(1)
		go func(idx int, agentID string) {
			defer wg.Done()
			if raw, err := hub.Call(ctx, "threads/list", map[string]any{"agent": agentID, "workspace": workspace, "limit": 20}); err == nil {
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
		if picked := strings.TrimSpace(reqModel); picked != "" {
			startParams["model"] = picked
		} else if agent.HasCapability("requires_start_model") {
			if def := defaultModelID(loadModels()); def != "" {
				startParams["model"] = def
			}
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
		if msg.model == "" && strings.TrimSpace(reqModel) != "" {
			msg.model = strings.TrimSpace(reqModel)
		}
		if strings.TrimSpace(reqMode) == "plan" && !agent.HasCapability("session_options") {
			modeParams := map[string]any{"thread_id": threadID, "workspace": workspace, "mode": "plan"}
			if modeModel := firstNonEmpty(msg.model, reqModel, defaultModelID(loadModels())); modeModel != "" {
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
			"thread_id":     threadID,
			"workspace":     workspace,
			"include_turns": true,
			"limit":         defaultHistoryReadLimit,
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
	msg.messages = decodeHistoryMessages(hist.Messages)
	msg.historyCursor = strings.TrimSpace(hist.NextCursor)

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

type historyCommandAction struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Query string `json:"query"`
}

type historyActivityTarget struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Status string `json:"status"`
}

type historyWireMsg struct {
	ID          string  `json:"id"`
	Role        string  `json:"role"`
	Text        string  `json:"text"`
	DisplayText *string `json:"display_text"`
	Command     string  `json:"command"`
	Query       string  `json:"query"`
	Status      string  `json:"status"`
	TurnID      string  `json:"turn_id"`
	TurnStatus  string  `json:"turn_status"`
	ElapsedMs   *int64  `json:"elapsed_ms"`
	StartedAtMs *int64  `json:"started_at_ms"`
	ExitCode    *int    `json:"exit_code"`
	Changes     []struct {
		Path string `json:"path"`
	} `json:"changes"`
	ActivityItem struct {
		Query          string                  `json:"query"`
		Action         json.RawMessage         `json:"action"`
		CommandActions []historyCommandAction  `json:"commandActions"`
		Changes        []struct {
			Path string `json:"path"`
		} `json:"changes"`
		Targets []historyActivityTarget `json:"targets"`
	} `json:"activity_item"`
	Attachments []struct {
		Path string `json:"path"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	} `json:"attachments"`
}

type historyWirePayload struct {
	Active              bool             `json:"active_turn"`
	ActiveID            string           `json:"active_turn_id"`
	ActiveTurnElapsedMs *int64           `json:"active_turn_elapsed_ms"`
	NextCursor          string           `json:"next_cursor"`
	Mode                string           `json:"mode"`
	Model               string           `json:"model"`
	Thread              struct {
		Agent string `json:"agent"`
		Model string `json:"model"`
		Mode  string `json:"mode"`
	} `json:"thread"`
	Messages []historyWireMsg `json:"messages"`
}

func resolveActiveTurnStartedAt(hist historyWirePayload, now time.Time) time.Time {
	activeID := strings.TrimSpace(hist.ActiveID)
	if activeID == "" && !hist.Active {
		return time.Time{}
	}
	if hist.ActiveTurnElapsedMs != nil && *hist.ActiveTurnElapsedMs > 0 {
		started := now.Add(-time.Duration(*hist.ActiveTurnElapsedMs) * time.Millisecond)
		if !started.Before(time.UnixMilli(0)) {
			return started
		}
		return time.UnixMilli(0)
	}
	var fallback time.Time
	for _, m := range hist.Messages {
		matches := (activeID != "" && strings.TrimSpace(m.TurnID) == activeID) ||
			strings.TrimSpace(m.Status) == "inProgress" ||
			strings.TrimSpace(m.TurnStatus) == "inProgress"
		if !matches {
			continue
		}
		var candidate time.Time
		if m.ElapsedMs != nil && *m.ElapsedMs > 0 {
			candidate = now.Add(-time.Duration(*m.ElapsedMs) * time.Millisecond)
		} else if m.StartedAtMs != nil && *m.StartedAtMs > 0 {
			raw := *m.StartedAtMs
			if raw < 1_000_000_000_000 {
				candidate = time.Unix(raw, 0)
			} else {
				candidate = time.UnixMilli(raw)
			}
		}
		if candidate.IsZero() {
			continue
		}
		if strings.TrimSpace(m.Role) == "user" {
			return candidate
		}
		fallback = candidate
	}
	return fallback
}

func decodeHistoryMessages(items []historyWireMsg) []ChatMessage {
	out := make([]ChatMessage, 0, len(items))
	now := time.Now()
	appendTool := func(te ToolEvent) {
		if n := len(out); n > 0 && out[n-1].Role == "assistant" && strings.TrimSpace(out[n-1].Text) == "" && len(out[n-1].Attachments) == 0 {
			if te.ID != "" {
				for i := range out[n-1].Tools {
					if out[n-1].Tools[i].ID == te.ID {
						if te.Title != "" {
							out[n-1].Tools[i].Title = te.Title
						}
						if te.Detail != "" {
							out[n-1].Tools[i].Detail = te.Detail
						}
						if te.Status != "" {
							out[n-1].Tools[i].Status = te.Status
						}
						if te.ExitCode != nil {
							out[n-1].Tools[i].ExitCode = te.ExitCode
						}
						out[n-1].Rev++
						return
					}
				}
			}
			out[n-1].Tools = append(out[n-1].Tools, te)
			out[n-1].Rev++
			return
		}
		out = append(out, ChatMessage{
			Role:      "assistant",
			Tools:     []ToolEvent{te},
			CreatedAt: now,
		})
	}

	for _, m := range items {
		role := strings.TrimSpace(m.Role)
		bodyText := m.Text
		if m.DisplayText != nil {
			bodyText = *m.DisplayText
		}
		switch role {
		case "command":
			kind, title := classifyCommandTool(m.Command, m.ActivityItem.CommandActions)
			appendTool(ToolEvent{
				ID:       m.ID,
				Kind:     kind,
				Title:    title,
				Status:   normalizeToolStatus(m.Status, m.ExitCode),
				ExitCode: m.ExitCode,
			})
		case "file_change", "fileChange":
			title := joinUniqueHistoryPaths(m.Changes, m.ActivityItem.Changes)
			title = firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), "file change")
			appendTool(ToolEvent{
				ID:       m.ID,
				Kind:     "file",
				Title:    title,
				Status:   normalizeToolStatus(m.Status, m.ExitCode),
				ExitCode: m.ExitCode,
			})
		case "web", "web_search":
			fallback := firstNonEmpty(m.ActivityItem.Query, strings.TrimSpace(m.Query), strings.TrimSpace(m.Command))
			title := parseWebActivityTitle(m.ActivityItem.Action, fallback)
			appendTool(ToolEvent{
				ID:     m.ID,
				Kind:   "search",
				Title:  singleLineTruncate(hubclient.SanitizeTerminalText(title), 120),
				Status: normalizeToolStatus(m.Status, m.ExitCode),
			})
		case "agent_activity":
			title := parseAgentActivityTitle(m.ActivityItem.Action, m.ActivityItem.Targets)
			appendTool(ToolEvent{
				ID:     normalizeAgentActivityID(m.ID, m.ActivityItem.Targets),
				Kind:   "tool",
				Title:  firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), "agent activity"),
				Status: agentActivityStatus(m.Status, m.ActivityItem.Action, m.ActivityItem.Targets),
			})
		case "reasoning":
			clean := strings.TrimSpace(hubclient.SanitizeTerminalText(bodyText))
			if clean == "" {
				continue
			}
			status := "completed"
			if strings.TrimSpace(m.Status) != "" {
				status = normalizeToolStatus(m.Status, m.ExitCode)
			}
			appendTool(ToolEvent{
				ID:     m.ID,
				Kind:   "thought",
				Title:  singleLineTruncate(clean, 96),
				Detail: truncateUTF8(clean, 2048),
				Status: status,
			})
		case "assistant", "plan":
			if strings.TrimSpace(bodyText) == "" && len(m.Attachments) == 0 {
				continue
			}
			atts := parseHistoryAttachments(m.Attachments)
			cleanBody := hubclient.SanitizeTerminalText(bodyText)
			if n := len(out); n > 0 && out[n-1].Role == "assistant" && strings.TrimSpace(out[n-1].Text) == "" && len(out[n-1].Attachments) == 0 {
				out[n-1].ID = m.ID
				out[n-1].Text = cleanBody
				out[n-1].Attachments = atts
				out[n-1].Rev++
				continue
			}
			out = append(out, ChatMessage{
				ID:          m.ID,
				Role:        "assistant",
				Text:        cleanBody,
				Attachments: atts,
				CreatedAt:   now,
			})
		case "user", "error", "system":
			if strings.TrimSpace(bodyText) == "" && len(m.Attachments) == 0 {
				continue
			}
			out = append(out, ChatMessage{
				ID:          m.ID,
				Role:        role,
				Text:        hubclient.SanitizeTerminalText(bodyText),
				Attachments: parseHistoryAttachments(m.Attachments),
				CreatedAt:   now,
			})
		default:
			clean := strings.TrimSpace(hubclient.SanitizeTerminalText(bodyText))
			if clean == "" {
				continue
			}
			appendTool(ToolEvent{
				ID:     m.ID,
				Kind:   "tool",
				Title:  singleLineTruncate(firstNonEmpty(role+": "+clean, clean), 100),
				Status: normalizeToolStatus(m.Status, m.ExitCode),
			})
		}
	}
	return out
}

func parseHistoryAttachments(raw []struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}) []AttachmentItem {
	if len(raw) == 0 {
		return nil
	}
	atts := make([]AttachmentItem, 0, len(raw))
	for _, a := range raw {
		name := firstNonEmpty(a.Name, filepath.Base(a.Path))
		atts = append(atts, AttachmentItem{Path: a.Path, Name: hubclient.SanitizeTerminalText(name), Kind: a.Kind})
	}
	return atts
}

func joinUniqueHistoryPaths(a, b []struct {
	Path string `json:"path"`
}) string {
	seen := make(map[string]bool)
	var paths []string
	for _, list := range [][]struct {
		Path string `json:"path"`
	}{a, b} {
		for _, item := range list {
			p := strings.TrimSpace(item.Path)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			paths = append(paths, p)
		}
	}
	return strings.Join(paths, ", ")
}

func parseWebActivityTitle(actionRaw json.RawMessage, fallbackQuery string) string {
	var act struct {
		Type    string   `json:"type"`
		Query   string   `json:"query"`
		Queries []string `json:"queries"`
		URL     string   `json:"url"`
		Pattern string   `json:"pattern"`
	}
	if len(actionRaw) > 0 && json.Unmarshal(actionRaw, &act) == nil {
		if q := firstNonEmpty(act.Query, strings.Join(act.Queries, ", "), act.URL, act.Pattern); q != "" {
			if act.Type != "" {
				return act.Type + ": " + q
			}
			return q
		}
		if act.Type != "" {
			return act.Type
		}
	}
	return firstNonEmpty(fallbackQuery, "web search")
}

func classifyCommandTool(command string, actions []historyCommandAction) (string, string) {
	cmd := strings.TrimSpace(command)
	if len(actions) > 0 {
		act := actions[0]
		switch act.Type {
		case "read":
			title := firstNonEmpty(act.Path, act.Name, cmd, "file")
			return "read", firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), "file")
		case "search":
			title := firstNonEmpty(act.Query, act.Path, act.Name, cmd, "search")
			return "search", firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), "search")
		case "listFiles":
			listTarget := strings.TrimSpace(act.Path)
			if listTarget != "" {
				listTarget = "list " + listTarget
			}
			title := firstNonEmpty(listTarget, cmd, "list files")
			return "search", firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(title), 120), "list files")
		default:
			fallback := firstNonEmpty(cmd, act.Query, act.Path, act.Name, act.Type, "shell command")
			return "command", firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(fallback), 120), "shell command")
		}
	}
	return "command", firstNonEmpty(singleLineTruncate(hubclient.SanitizeTerminalText(cmd), 120), "shell command")
}

func parseAgentActivityTitle(actionRaw json.RawMessage, targets []historyActivityTarget) string {
	var actionName string
	if len(actionRaw) > 0 {
		_ = json.Unmarshal(actionRaw, &actionName)
	}
	var labels []string
	for _, tg := range targets {
		if lbl := firstNonEmpty(tg.Label, tg.ID); lbl != "" {
			labels = append(labels, lbl)
		}
	}
	title := strings.TrimSpace(actionName)
	if len(labels) > 0 {
		if title != "" {
			title += ": " + strings.Join(labels, ", ")
		} else {
			title = strings.Join(labels, ", ")
		}
	}
	return title
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func normalizeToolStatus(raw string, exitCode *int) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if exitCode != nil && *exitCode != 0 {
		return "failed"
	}
	switch s {
	case "failed", "error", "errored":
		return "failed"
	case "running", "inprogress", "in_progress", "pending", "started":
		return "running"
	default:
		return "completed"
	}
}

func normalizeAgentActivityID(rawID string, targets []historyActivityTarget) string {
	id := strings.TrimSpace(rawID)
	for _, suf := range []string{":activity", ":running", ":pendingInit", ":completed", ":invocationCompleted", ":errored", ":interrupted", ":failed", ":cancelled"} {
		if strings.HasSuffix(id, suf) {
			id = strings.TrimSuffix(id, suf)
			break
		}
	}
	if id == "" && len(targets) == 1 {
		id = strings.TrimSpace(targets[0].ID)
	}
	return id
}

func agentActivityStatus(itemStatus string, actionRaw json.RawMessage, targets []historyActivityTarget) string {
	if strings.TrimSpace(itemStatus) != "" {
		return normalizeToolStatus(itemStatus, nil)
	}
	var action string
	if len(actionRaw) > 0 {
		_ = json.Unmarshal(actionRaw, &action)
	}
	action = strings.ToLower(strings.TrimSpace(action))
	if action == "failed" || action == "errored" {
		return "failed"
	}
	hasRunning := false
	hasTerminal := false
	for _, tg := range targets {
		st := strings.ToLower(strings.TrimSpace(tg.Status))
		switch st {
		case "failed", "error", "errored":
			return "failed"
		case "running", "pendinginit", "inprogress", "in_progress", "started":
			hasRunning = true
		case "completed", "invocationcompleted", "interrupted", "cancelled":
			hasTerminal = true
		}
	}
	if hasTerminal && !hasRunning {
		return "completed"
	}
	if action == "started" || hasRunning {
		return "running"
	}
	return "completed"
}

func singleLineTruncate(s string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(s), " ")
	if maxRunes <= 0 || collapsed == "" {
		return collapsed
	}
	if utf8.RuneCountInString(collapsed) <= maxRunes {
		return collapsed
	}
	runes := []rune(collapsed)
	if maxRunes <= 1 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-1]) + "…"
}

type parsedThreadStatus struct {
	Model             string
	Mode              string
	Effort            string
	PermissionProfile string
	Sandbox           string
	ApprovalPolicy    string
	ApprovalsReviewer string
	AvailableModes    []string
	ModeOptions       []ModeOption
	Usage             *SessionUsage
}

func parseThreadStatusFull(raw json.RawMessage) parsedThreadStatus {
	var st struct {
		Session struct {
			Model             string            `json:"model"`
			Mode              string            `json:"collaboration_mode"`
			Effort            string            `json:"effort"`
			PermissionProfile string            `json:"permission_profile"`
			Sandbox           string            `json:"sandbox"`
			ApprovalPolicy    string            `json:"approval_policy"`
			ApprovalsReviewer string            `json:"approvals_reviewer"`
			AvailableModes    []json.RawMessage `json:"available_modes"`
			AvailableModesCC  []json.RawMessage `json:"availableModes"`
			Thread            struct {
				Model string `json:"model"`
			} `json:"thread"`
		} `json:"session"`
		TokenUsage json.RawMessage `json:"token_usage"`
		RateLimits json.RawMessage `json:"rate_limits"`
	}
	if json.Unmarshal(raw, &st) != nil {
		return parsedThreadStatus{}
	}
	out := parsedThreadStatus{
		Model:             strings.TrimSpace(firstNonEmpty(st.Session.Model, st.Session.Thread.Model)),
		Mode:              strings.TrimSpace(st.Session.Mode),
		Effort:            strings.TrimSpace(st.Session.Effort),
		PermissionProfile: strings.TrimSpace(st.Session.PermissionProfile),
		Sandbox:           strings.TrimSpace(st.Session.Sandbox),
		ApprovalPolicy:    strings.TrimSpace(st.Session.ApprovalPolicy),
		ApprovalsReviewer: strings.TrimSpace(st.Session.ApprovalsReviewer),
	}
	rawModes := st.Session.AvailableModes
	if len(rawModes) == 0 {
		rawModes = st.Session.AvailableModesCC
	}
	seen := make(map[string]bool, len(rawModes))
	for _, rm := range rawModes {
		var s string
		if json.Unmarshal(rm, &s) == nil {
			if clean := strings.TrimSpace(s); clean != "" && !seen[clean] {
				seen[clean] = true
				out.AvailableModes = append(out.AvailableModes, clean)
				out.ModeOptions = append(out.ModeOptions, ModeOption{ID: clean, Label: firstNonEmpty(formatEffortLabel(clean), clean)})
			}
			continue
		}
		var obj struct {
			ID          string `json:"id"`
			Value       string `json:"value"`
			Label       string `json:"label"`
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if json.Unmarshal(rm, &obj) == nil {
			clean := strings.TrimSpace(firstNonEmpty(obj.ID, obj.Value))
			if clean != "" && !seen[clean] {
				seen[clean] = true
				lbl := singleLineTruncate(firstNonEmpty(obj.Label, obj.Name, formatEffortLabel(clean), clean), 48)
				desc := singleLineTruncate(obj.Description, 96)
				out.AvailableModes = append(out.AvailableModes, clean)
				out.ModeOptions = append(out.ModeOptions, ModeOption{ID: clean, Label: lbl, Description: desc})
			}
		}
	}
	if len(st.RateLimits) > 0 && string(st.RateLimits) != "null" {
		out.Usage = parseRateLimitsObject(st.RateLimits)
	}
	if len(st.TokenUsage) > 0 && string(st.TokenUsage) != "null" {
		out.Usage = applyTokenUsageObject(out.Usage, st.TokenUsage, false)
	}
	return out
}

func parseThreadStatus(raw json.RawMessage) (model, mode string, availableModes []string, usage *SessionUsage) {
	full := parseThreadStatusFull(raw)
	return full.Model, full.Mode, full.AvailableModes, full.Usage
}

func formatEffortLabel(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	switch s {
	case "none":
		return "None"
	case "minimal":
		return "Minimal"
	case "low":
		return "Low"
	case "medium":
		return "Medium"
	case "high":
		return "High"
	case "xhigh":
		return "Extra High"
	case "max":
		return "Max"
	case "ultra":
		return "Ultra"
	case "default":
		return "Default"
	case "plan":
		return "Plan"
	case "auto":
		return "Auto"
	case "accept-edits":
		return "Accept edits"
	default:
		clean := strings.TrimSpace(raw)
		return strings.ToUpper(clean[:1]) + clean[1:]
	}
}

func permissionProfileLabel(id string) string {
	switch strings.TrimSpace(id) {
	case ":default":
		return "Default (ask)"
	case ":read-only":
		return "Read-only"
	case ":workspace":
		return "Workspace write"
	case ":danger-full-access":
		return "Full access"
	default:
		return strings.TrimSpace(id)
	}
}

func antigravityStartModes() []ModeOption {
	return []ModeOption{
		{ID: "default", Label: "Default", Description: "Ask before edits and commands, per permission settings"},
		{ID: "accept-edits", Label: "Accept edits", Description: "Approve file edits in workspace automatically"},
		{ID: "auto", Label: "Auto", Description: "Approve edits and safe commands automatically"},
		{ID: "plan", Label: "Plan", Description: "Plan carefully before executing a task"},
	}
}

func parseSessionPermissions(raw json.RawMessage) (profile, sandbox, approvalPolicy, approvalsReviewer string, profiles []PermissionProfile) {
	var p struct {
		PermissionProfile string `json:"permission_profile"`
		Profile           string `json:"profile"`
		Sandbox           string `json:"sandbox"`
		ApprovalPolicy    string `json:"approval_policy"`
		ApprovalsReviewer string `json:"approvals_reviewer"`
		Profiles          []struct {
			ID          string `json:"id"`
			Label       string `json:"label"`
			Description string `json:"description"`
			Allowed     bool   `json:"allowed"`
		} `json:"profiles"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return "", "", "", "", nil
	}
	profile = strings.TrimSpace(firstNonEmpty(p.PermissionProfile, p.Profile))
	sandbox = strings.TrimSpace(p.Sandbox)
	approvalPolicy = strings.TrimSpace(p.ApprovalPolicy)
	approvalsReviewer = strings.TrimSpace(p.ApprovalsReviewer)
	for _, pr := range p.Profiles {
		id := strings.TrimSpace(pr.ID)
		if id == "" {
			continue
		}
		profiles = append(profiles, PermissionProfile{
			ID:          id,
			Label:       singleLineTruncate(firstNonEmpty(pr.Label, permissionProfileLabel(id), id), 48),
			Description: singleLineTruncate(pr.Description, 96),
			Allowed:     pr.Allowed,
		})
	}
	return profile, sandbox, approvalPolicy, approvalsReviewer, profiles
}

func parseRateLimitsObject(raw json.RawMessage) *SessionUsage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var rl struct {
		LimitID   string           `json:"limitId"`
		LimitName string           `json:"limitName"`
		PlanType  string           `json:"planType"`
		Primary   *RateLimitWindow `json:"primary"`
		Secondary *RateLimitWindow `json:"secondary"`
		Groups    []QuotaGroup     `json:"groups"`
		Credits   *struct {
			Remaining *float64 `json:"remaining"`
		} `json:"credits"`
	}
	if json.Unmarshal(raw, &rl) != nil {
		return nil
	}
	if rl.LimitID == "" && rl.LimitName == "" && rl.PlanType == "" && rl.Primary == nil && rl.Secondary == nil && len(rl.Groups) == 0 && rl.Credits == nil {
		return nil
	}
	out := &SessionUsage{
		LimitID:   hubclient.SanitizeTerminalText(rl.LimitID),
		LimitName: hubclient.SanitizeTerminalText(rl.LimitName),
		PlanType:  hubclient.SanitizeTerminalText(rl.PlanType),
		Primary:   cloneRateLimitWindow(rl.Primary),
		Secondary: cloneRateLimitWindow(rl.Secondary),
		UpdatedAt: time.Now(),
	}
	for _, g := range rl.Groups {
		out.Groups = append(out.Groups, QuotaGroup{
			Name:      hubclient.SanitizeTerminalText(g.Name),
			Primary:   cloneRateLimitWindow(g.Primary),
			Secondary: cloneRateLimitWindow(g.Secondary),
		})
	}
	if rl.Credits != nil && rl.Credits.Remaining != nil {
		v := *rl.Credits.Remaining
		out.CreditsRemaining = &v
	}
	return out
}

func cloneRateLimitWindow(w *RateLimitWindow) *RateLimitWindow {
	if w == nil {
		return nil
	}
	cp := &RateLimitWindow{}
	if w.UsedPercent != nil {
		v := *w.UsedPercent
		cp.UsedPercent = &v
	}
	if w.WindowDurationMins != nil {
		v := *w.WindowDurationMins
		cp.WindowDurationMins = &v
	}
	if w.ResetsAt != nil {
		v := *w.ResetsAt
		cp.ResetsAt = &v
	}
	return cp
}

func fetchThreadStatus(ctx context.Context, hub HubTransport, threadID, workspace string, forceReload, allowResume bool) (json.RawMessage, error) {
	params := map[string]any{"thread_id": threadID, "workspace": workspace}
	if forceReload {
		params["force_reload"] = true
	}
	raw, err := hub.Call(ctx, "threads/status", params)
	if err != nil && allowResume && strings.Contains(err.Error(), "session_not_owned") {
		if _, rerr := hub.Call(ctx, "threads/resume", map[string]any{"thread_id": threadID, "workspace": workspace}); rerr == nil {
			raw, err = hub.Call(ctx, "threads/status", params)
		}
	}
	return raw, err
}

func applyTokenUsageParams(prev *SessionUsage, raw json.RawMessage) *SessionUsage {
	var p struct {
		TokenUsage json.RawMessage `json:"tokenUsage"`
	}
	if json.Unmarshal(raw, &p) != nil || len(p.TokenUsage) == 0 {
		return prev
	}
	if string(p.TokenUsage) == "null" {
		return applyTokenUsageObject(prev, nil, true)
	}
	return applyTokenUsageObject(prev, p.TokenUsage, false)
}

func applyTokenUsageObject(prev *SessionUsage, raw json.RawMessage, clearContext bool) *SessionUsage {
	out := cloneSessionUsage(prev)
	if out == nil {
		out = &SessionUsage{}
	}
	out.UpdatedAt = time.Now()
	if clearContext {
		out.ContextTokens = nil
		out.ContextWindow = nil
		return out
	}
	var tu struct {
		Last *struct {
			TotalTokens *int64 `json:"totalTokens"`
		} `json:"last"`
		Total *struct {
			TotalTokens *int64 `json:"totalTokens"`
		} `json:"total"`
		ModelContextWindow *int64 `json:"modelContextWindow"`
	}
	if json.Unmarshal(raw, &tu) != nil {
		return prev
	}
	var used *int64
	if tu.Last != nil && tu.Last.TotalTokens != nil && *tu.Last.TotalTokens >= 0 {
		v := *tu.Last.TotalTokens
		used = &v
	}
	var total *int64
	if tu.Total != nil && tu.Total.TotalTokens != nil && *tu.Total.TotalTokens >= 0 {
		v := *tu.Total.TotalTokens
		total = &v
	}
	window := out.ContextWindow
	if tu.ModelContextWindow != nil && *tu.ModelContextWindow > 0 {
		v := *tu.ModelContextWindow
		window = &v
	}
	hasContext := used != nil && window != nil && *window > 0
	if !hasContext && total == nil {
		return prev
	}
	if hasContext {
		out.ContextTokens = used
		out.ContextWindow = window
	}
	if total != nil {
		out.TotalTokens = total
	}
	return out
}

func cloneSessionUsage(u *SessionUsage) *SessionUsage {
	if u == nil {
		return nil
	}
	cp := *u
	if u.ContextTokens != nil {
		v := *u.ContextTokens
		cp.ContextTokens = &v
	}
	if u.TotalTokens != nil {
		v := *u.TotalTokens
		cp.TotalTokens = &v
	}
	if u.ContextWindow != nil {
		v := *u.ContextWindow
		cp.ContextWindow = &v
	}
	cp.Primary = cloneRateLimitWindow(u.Primary)
	cp.Secondary = cloneRateLimitWindow(u.Secondary)
	if len(u.Groups) > 0 {
		cp.Groups = make([]QuotaGroup, len(u.Groups))
		for i, g := range u.Groups {
			cp.Groups[i] = QuotaGroup{
				Name:      g.Name,
				Primary:   cloneRateLimitWindow(g.Primary),
				Secondary: cloneRateLimitWindow(g.Secondary),
			}
		}
	}
	if u.CreditsRemaining != nil {
		v := *u.CreditsRemaining
		cp.CreditsRemaining = &v
	}
	return &cp
}

func mergeSessionUsage(base, incoming *SessionUsage) *SessionUsage {
	if incoming == nil {
		return cloneSessionUsage(base)
	}
	if base == nil {
		return cloneSessionUsage(incoming)
	}
	out := cloneSessionUsage(base)
	if incoming.LimitID != "" {
		out.LimitID = incoming.LimitID
	}
	if incoming.LimitName != "" {
		out.LimitName = incoming.LimitName
	}
	if incoming.PlanType != "" {
		out.PlanType = incoming.PlanType
	}
	if incoming.ContextTokens != nil {
		v := *incoming.ContextTokens
		out.ContextTokens = &v
	}
	if incoming.TotalTokens != nil {
		v := *incoming.TotalTokens
		out.TotalTokens = &v
	}
	if incoming.ContextWindow != nil {
		v := *incoming.ContextWindow
		out.ContextWindow = &v
	}
	if incoming.Primary != nil {
		out.Primary = cloneRateLimitWindow(incoming.Primary)
	}
	if incoming.Secondary != nil {
		out.Secondary = cloneRateLimitWindow(incoming.Secondary)
	}
	if len(incoming.Groups) > 0 {
		out.Groups = cloneSessionUsage(incoming).Groups
	}
	if incoming.CreditsRemaining != nil {
		v := *incoming.CreditsRemaining
		out.CreditsRemaining = &v
	}
	out.UpdatedAt = incoming.UpdatedAt
	return out
}

func quotaFromUsageWithoutContext(u *SessionUsage) *SessionUsage {
	if u == nil {
		return nil
	}
	cp := cloneSessionUsage(u)
	cp.ContextTokens = nil
	cp.TotalTokens = nil
	cp.ContextWindow = nil
	return cp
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

func isTakeoverErrorText(errText string) bool {
	lower := strings.ToLower(errText)
	return strings.Contains(lower, "active_writer") ||
		strings.Contains(lower, "session_not_owned") ||
		strings.Contains(lower, "session_busy")
}

func parseAccountSummaries(raw json.RawMessage) []AccountSummary {
	var wire struct {
		Data []AccountSummary `json:"data"`
	}
	if json.Unmarshal(raw, &wire) != nil {
		return nil
	}
	for i := range wire.Data {
		wire.Data[i].Label = hubclient.SanitizeTerminalText(wire.Data[i].Label)
		wire.Data[i].AuthSummary = hubclient.SanitizeTerminalText(wire.Data[i].AuthSummary)
		wire.Data[i].Reason = hubclient.SanitizeTerminalText(wire.Data[i].Reason)
		wire.Data[i].Note = hubclient.SanitizeTerminalText(wire.Data[i].Note)
		for j := range wire.Data[i].Accounts {
			wire.Data[i].Accounts[j].Label = hubclient.SanitizeTerminalText(wire.Data[i].Accounts[j].Label)
			wire.Data[i].Accounts[j].AuthSummary = hubclient.SanitizeTerminalText(wire.Data[i].Accounts[j].AuthSummary)
		}
	}
	return wire.Data
}

func parseAccountLoginInfo(raw json.RawMessage) *AccountLoginInfo {
	var info AccountLoginInfo
	if json.Unmarshal(raw, &info) != nil || strings.TrimSpace(info.Mode) == "" {
		return nil
	}
	info.VerificationURL = hubclient.SanitizeTerminalText(info.VerificationURL)
	info.UserCode = hubclient.SanitizeTerminalText(info.UserCode)
	info.Command = hubclient.SanitizeTerminalText(info.Command)
	info.Note = hubclient.SanitizeTerminalText(info.Note)
	return &info
}

func parseOrchConfig(raw json.RawMessage) *OrchConfig {
	var cfg OrchConfig
	if json.Unmarshal(raw, &cfg) != nil || len(cfg.Roles) == 0 {
		return nil
	}
	for i := range cfg.Roles {
		cfg.Roles[i].AgentLabel = hubclient.SanitizeTerminalText(cfg.Roles[i].AgentLabel)
		cfg.Roles[i].AccountLabel = hubclient.SanitizeTerminalText(cfg.Roles[i].AccountLabel)
		cfg.Roles[i].Reason = hubclient.SanitizeTerminalText(cfg.Roles[i].Reason)
	}
	return &cfg
}

func sanitizeOrchRun(r *OrchRunSummary) {
	if r == nil {
		return
	}
	r.Title = hubclient.SanitizeTerminalText(r.Title)
	r.Goal = hubclient.SanitizeTerminalText(r.Goal)
	r.Error = hubclient.SanitizeTerminalText(r.Error)
	r.WorktreeBranch = hubclient.SanitizeTerminalText(r.WorktreeBranch)
	r.WorktreeFallbackNote = hubclient.SanitizeTerminalText(r.WorktreeFallbackNote)
	r.PlanText = hubclient.SanitizeTerminalText(r.PlanText)
	r.FinalSummary = hubclient.SanitizeTerminalText(r.FinalSummary)
	r.Brief.SourceAgent = hubclient.SanitizeTerminalText(r.Brief.SourceAgent)
	r.Brief.SourceTitle = hubclient.SanitizeTerminalText(r.Brief.SourceTitle)
	r.Brief.Goal = hubclient.SanitizeTerminalText(r.Brief.Goal)
	r.Brief.PlanSummary = hubclient.SanitizeTerminalText(r.Brief.PlanSummary)
	r.CreatedAt = normalizeTimestampMs(float64(r.CreatedAt))
	r.UpdatedAt = normalizeTimestampMs(float64(r.UpdatedAt))
	r.FinishedAt = normalizeTimestampMs(float64(r.FinishedAt))
	if r.PendingGate != nil {
		r.PendingGate.Title = hubclient.SanitizeTerminalText(r.PendingGate.Title)
		r.PendingGate.Summary = hubclient.SanitizeTerminalText(r.PendingGate.Summary)
		r.PendingGate.ResumeFeedback = hubclient.SanitizeTerminalText(r.PendingGate.ResumeFeedback)
	}
	for i := range r.Steps {
		s := &r.Steps[i]
		s.AgentLabel = hubclient.SanitizeTerminalText(s.AgentLabel)
		s.AccountLabel = hubclient.SanitizeTerminalText(s.AccountLabel)
		s.Model = hubclient.SanitizeTerminalText(s.Model)
		s.Effort = hubclient.SanitizeTerminalText(s.Effort)
		s.Verdict = hubclient.SanitizeTerminalText(s.Verdict)
		s.Summary = hubclient.SanitizeTerminalText(s.Summary)
		s.Output = hubclient.SanitizeTerminalText(s.Output)
		s.Error = hubclient.SanitizeTerminalText(s.Error)
		s.StartedAt = normalizeTimestampMs(float64(s.StartedAt))
		s.FinishedAt = normalizeTimestampMs(float64(s.FinishedAt))
	}
}

func sortOrchRunsDesc(runs []OrchRunSummary) {
	sort.SliceStable(runs, func(i, j int) bool {
		ti := runs[i].UpdatedAt
		if ti == 0 {
			ti = runs[i].CreatedAt
		}
		tj := runs[j].UpdatedAt
		if tj == 0 {
			tj = runs[j].CreatedAt
		}
		if tj != ti {
			return tj < ti
		}
		return runs[i].ID < runs[j].ID
	})
}

func orchRunIsActive(status string) bool {
	return status == "pending" ||
		status == "running" ||
		status == "waiting_decision" ||
		strings.HasPrefix(status, "awaiting_")
}

// orchRunIsExecuting reports whether the pipeline is actively progressing (not paused on a user gate).
func orchRunIsExecuting(status string) bool {
	return status == "pending" ||
		status == "running" ||
		status == "waiting_decision"
}

func orchRunIsTerminal(status string) bool {
	return status == "completed" || status == "failed" || status == "cancelled"
}

func orchRunStepThreadIDs(run *OrchRunSummary) map[string]bool {
	if run == nil {
		return nil
	}
	ids := make(map[string]bool, len(run.Steps)+len(run.RoleThreads))
	for _, s := range run.Steps {
		if tid := strings.TrimSpace(s.ThreadID); tid != "" {
			ids[tid] = true
		}
	}
	for _, rt := range run.RoleThreads {
		if tid := strings.TrimSpace(rt.ThreadID); tid != "" {
			ids[tid] = true
		}
	}
	return ids
}

func allOrchChildThreadIDs(runs []OrchRunSummary) map[string]bool {
	if len(runs) == 0 {
		return nil
	}
	protected := make(map[string]bool, len(runs))
	hidden := make(map[string]bool, len(runs)*3)
	for i := range runs {
		if src := strings.TrimSpace(firstNonEmpty(runs[i].SourceThreadID, runs[i].Brief.SourceThreadID)); src != "" {
			protected[src] = true
		}
		for _, s := range runs[i].Steps {
			if tid := strings.TrimSpace(s.ThreadID); tid != "" {
				hidden[tid] = true
			}
		}
		for _, rt := range runs[i].RoleThreads {
			if tid := strings.TrimSpace(rt.ThreadID); tid != "" {
				hidden[tid] = true
			}
		}
	}
	for src := range protected {
		delete(hidden, src)
	}
	return hidden
}

// filterVisibleSessions hides internal orchestrator step/role threads from session lists
// while always protecting source chats that launched an orchestrator handoff.
func filterVisibleSessions(sessions []SessionItem, runs []OrchRunSummary) []SessionItem {
	if len(runs) == 0 || len(sessions) == 0 {
		return sessions
	}
	hidden := allOrchChildThreadIDs(runs)
	if len(hidden) == 0 {
		return sessions
	}
	out := make([]SessionItem, 0, len(sessions))
	for _, s := range sessions {
		if !hidden[s.ID] {
			out = append(out, s)
		}
	}
	return out
}

func parseOrchRunSingle(raw json.RawMessage) *OrchRunSummary {
	var wrap struct {
		Run OrchRunSummary `json:"run"`
	}
	if json.Unmarshal(raw, &wrap) == nil && wrap.Run.ID != "" {
		sanitizeOrchRun(&wrap.Run)
		return &wrap.Run
	}
	var direct OrchRunSummary
	if json.Unmarshal(raw, &direct) == nil && direct.ID != "" {
		sanitizeOrchRun(&direct)
		return &direct
	}
	return nil
}

func parseOrchRuns(raw json.RawMessage) []OrchRunSummary {
	var wire struct {
		Data []OrchRunSummary `json:"data"`
	}
	if json.Unmarshal(raw, &wire) != nil {
		return nil
	}
	for i := range wire.Data {
		sanitizeOrchRun(&wire.Data[i])
	}
	sortOrchRunsDesc(wire.Data)
	return wire.Data
}

func parseGitStashes(raw json.RawMessage) []GitStashItem {
	var wire struct {
		Stashes []GitStashItem `json:"stashes"`
	}
	if json.Unmarshal(raw, &wire) != nil {
		return nil
	}
	for i := range wire.Stashes {
		wire.Stashes[i].Ref = hubclient.SanitizeTerminalText(wire.Stashes[i].Ref)
		wire.Stashes[i].Message = hubclient.SanitizeTerminalText(wire.Stashes[i].Message)
		wire.Stashes[i].CreatedAt = hubclient.SanitizeTerminalText(wire.Stashes[i].CreatedAt)
	}
	return wire.Stashes
}

func parseHostUpdateInfo(raw json.RawMessage) (HostUpdateInfo, error) {
	var info HostUpdateInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return HostUpdateInfo{}, err
	}
	info.CurrentVersion = hubclient.SanitizeTerminalText(info.CurrentVersion)
	info.LatestVersion = hubclient.SanitizeTerminalText(info.LatestVersion)
	info.AssetName = hubclient.SanitizeTerminalText(info.AssetName)
	return info, nil
}

func parseHostUpdateApplyInfo(raw json.RawMessage) (HostUpdateApplyInfo, error) {
	var info HostUpdateApplyInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return HostUpdateApplyInfo{}, err
	}
	info.CurrentVersion = hubclient.SanitizeTerminalText(info.CurrentVersion)
	info.TargetVersion = hubclient.SanitizeTerminalText(info.TargetVersion)
	info.ReloadNote = hubclient.SanitizeTerminalText(info.ReloadNote)
	return info, nil
}
