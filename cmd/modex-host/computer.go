package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/computeruse"
	"github.com/warmdev/modex/internal/extensions"
)

var computerToolKeywords = []string{
	"modex-computer",
	"[modex browser target]",
	"[modex picked element]",
	"browser_observe",
	"browser_click",
	"browser_type",
	"browser_key",
	"browser_scroll",
	"browser_navigate",
	"browser_wait",
	"browser_select",
	"browser_fill_form",
	"browser_upload",
	"browser_console",
	"browser_network",
	"browser_tabs",
	"computer_observe",
	"computer_click",
	"computer_type",
	"computer_key",
	"computer_scroll",
	"computer_start_sandbox",
	"computer_launch_app",
	"computer_request_takeover",
}

func extractTurnThreadID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var p struct {
		ThreadIDSnake  string `json:"thread_id"`
		ThreadIDCamel  string `json:"threadId"`
		SessionIDSnake string `json:"session_id"`
		SessionIDCamel string `json:"sessionId"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return ""
	}
	for _, s := range []string{p.ThreadIDSnake, p.ThreadIDCamel, p.SessionIDSnake, p.SessionIDCamel} {
		if t := strings.TrimSpace(s); t != "" {
			return t
		}
	}
	return ""
}

func payloadUsesComputerTools(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	low := strings.ToLower(string(raw))
	for _, kw := range computerToolKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

type turnBrowserTracker struct {
	mu             sync.Mutex
	activeThreads  map[string]bool
	browserThreads map[string]bool
}

func newTurnBrowserTracker() *turnBrowserTracker {
	return &turnBrowserTracker{
		activeThreads:  make(map[string]bool),
		browserThreads: make(map[string]bool),
	}
}

func (t *turnBrowserTracker) MarkTurnStarted(threadID string, usesBrowser bool) {
	if threadID == "" {
		return
	}
	t.mu.Lock()
	t.activeThreads[threadID] = true
	if usesBrowser {
		t.browserThreads[threadID] = true
	}
	t.mu.Unlock()
}

func (t *turnBrowserTracker) MarkThreadUsedBrowser(threadID string) {
	if threadID == "" {
		return
	}
	t.mu.Lock()
	t.activeThreads[threadID] = true
	t.browserThreads[threadID] = true
	t.mu.Unlock()
}

func (t *turnBrowserTracker) MarkTurnEnded(threadID string) bool {
	if threadID == "" {
		return false
	}
	t.mu.Lock()
	wasBrowser := t.browserThreads[threadID]
	delete(t.browserThreads, threadID)
	delete(t.activeThreads, threadID)
	release := (wasBrowser && len(t.browserThreads) == 0) || len(t.activeThreads) == 0
	t.mu.Unlock()
	return release
}

var browserTabMentionRe = regexp.MustCompile(`(?:^|\s)@tab:([a-zA-Z0-9._-]+)`)

// injectBrowserTabReferences resolves @tab:<slug> tokens in text and kind="browser_tab" items in
// references across every agent runtime, stripping browser_tab from references so provider backends
// never reject unknown reference kinds, pinning the first matched tab, and appending structured
// [Modex Browser Target] context to the outgoing prompt.
func injectBrowserTabReferences(mgr *computeruse.Manager, raw json.RawMessage) json.RawMessage {
	if mgr == nil || len(raw) == 0 {
		return raw
	}
	var p map[string]json.RawMessage
	if json.Unmarshal(raw, &p) != nil || p == nil {
		return raw
	}
	var text string
	if rawText, ok := p["text"]; ok {
		_ = json.Unmarshal(rawText, &text)
	}
	var tokens []string
	for _, m := range browserTabMentionRe.FindAllStringSubmatch(text, -1) {
		if len(m) >= 2 {
			tokens = append(tokens, m[1])
		}
	}
	refsChanged := false
	if rawRefs, ok := p["references"]; ok && strings.TrimSpace(string(rawRefs)) != "null" {
		var refs []map[string]any
		if json.Unmarshal(rawRefs, &refs) == nil {
			kept := make([]map[string]any, 0, len(refs))
			for _, ref := range refs {
				kind, _ := ref["kind"].(string)
				if kind == "browser_tab" {
					refsChanged = true
					if path, _ := ref["path"].(string); path != "" {
						tokens = append(tokens, path)
					} else if name, _ := ref["name"].(string); name != "" {
						tokens = append(tokens, name)
					}
					continue
				}
				kept = append(kept, ref)
			}
			if refsChanged {
				if len(kept) == 0 {
					delete(p, "references")
				} else if b, err := json.Marshal(kept); err == nil {
					p["references"] = b
				}
			}
		}
	}
	if len(tokens) == 0 && !refsChanged {
		return raw
	}
	tabs := mgr.ResolveTaggedTabs(tokens)
	if len(tabs) > 0 {
		_, _ = mgr.SelectBrowserTab(tabs[0].ID)
		var b strings.Builder
		trimmed := strings.TrimRight(text, "\n")
		if trimmed != "" {
			b.WriteString(trimmed)
			b.WriteString("\n\n")
		}
		b.WriteString("[Modex Browser Target]\n")
		b.WriteString("The user tagged these live browser tab(s). Use Modex browser MCP tools (browser_observe, browser_click, browser_type, browser_key, browser_scroll, browser_navigate, browser_wait, browser_select, browser_fill_form, browser_upload, browser_console, browser_network) targeting the exact tab_id below:\n")
		b.WriteString("Tip: browser_observe is fast DOM-first (use full_text=true to read full articles/docs in 1 call; set include_screenshot=true only when visuals matter). browser_navigate/click/scroll already return a fresh snapshot.\n")
		b.WriteString("If a click opens a new tab, follow the returned opened_tab_id (or call browser_tabs).\n")
		for _, t := range tabs {
			brand := computeruse.NormalizeBrowserBrand(t.Brand)
			if brand == "" {
				if t.Source == computeruse.BrowserSourceExtension {
					brand = "chrome"
				} else {
					brand = "internal"
				}
			}
			fmt.Fprintf(&b, "- %s -> tab_id=%s source=%s brand=%s title=%q url=%s\n", t.Marker, t.ID, t.Source, brand, t.Title, t.URL)
		}
		if tb, err := json.Marshal(b.String()); err == nil {
			p["text"] = tb
		}
	} else if len(tokens) > 0 {
		var b strings.Builder
		trimmed := strings.TrimRight(text, "\n")
		if trimmed != "" {
			b.WriteString(trimmed)
			b.WriteString("\n\n")
		}
		b.WriteString("[Modex Browser Target]\n")
		b.WriteString("The tagged browser tab(s) were closed by the user or are no longer available. Call browser_tabs to list currently open tabs.\n")
		if tb, err := json.Marshal(b.String()); err == nil {
			p["text"] = tb
		}
	}
	out, err := json.Marshal(p)
	if err != nil {
		return raw
	}
	return out
}

func computerMCPCommand(stateDir string) *computeruse.MCPCommandInfo {
	sock := computeruse.SocketPath(stateDir)
	if sock == "" {
		return nil
	}
	cmdName := "modex"
	if exe, err := os.Executable(); err == nil && exe != "" {
		dir := filepath.Dir(exe)
		base := strings.ToLower(filepath.Base(exe))
		if strings.HasPrefix(base, "modex-host") {
			candidateName := "modex"
			if runtime.GOOS == "windows" {
				candidateName = "modex.exe"
			}
			cand := filepath.Join(dir, candidateName)
			if st, statErr := os.Stat(cand); statErr == nil && !st.IsDir() {
				cmdName = cand
			} else if p, lookErr := exec.LookPath(candidateName); lookErr == nil && p != "" {
				cmdName = p
			}
		} else if p, lookErr := exec.LookPath("modex"); lookErr == nil && p != "" {
			cmdName = p
		}
	}
	return &computeruse.MCPCommandInfo{
		Command: cmdName,
		Args:    []string{"__computer-mcp", "--socket", sock},
	}
}

func mapExtensionMCPAgents(in []extensions.StdioMCPAgentStatus) []computeruse.MCPAgentStatus {
	out := make([]computeruse.MCPAgentStatus, 0, len(in))
	for _, a := range in {
		out = append(out, computeruse.MCPAgentStatus{
			Agent:       a.Agent,
			Label:       a.Label,
			Installed:   a.Installed,
			Registered:  a.Registered,
			Disabled:    a.Disabled,
			NeedsUpdate: a.NeedsUpdate,
			ConfigPath:  a.ConfigPath,
			Error:       a.Error,
		})
	}
	return out
}

func computerMCPStatus(workspace string, cmd *computeruse.MCPCommandInfo) []computeruse.MCPAgentStatus {
	var command string
	var args []string
	if cmd != nil {
		command = cmd.Command
		args = cmd.Args
	}
	return mapExtensionMCPAgents(extensions.InspectStdioMCPServer(
		extensions.Options{Workspace: workspace},
		computeruse.ComputerMCPServerName,
		command,
		args,
	))
}

func computerMCPRegister(workspace, agent string, enabled bool, cmd *computeruse.MCPCommandInfo) (computeruse.MCPRegisterResult, error) {
	var command string
	var args []string
	if cmd != nil {
		command = cmd.Command
		args = cmd.Args
	}
	res, err := extensions.RegisterStdioMCPServer(
		extensions.Options{Workspace: workspace},
		agent,
		computeruse.ComputerMCPServerName,
		command,
		args,
		enabled,
	)
	if err != nil {
		return computeruse.MCPRegisterResult{}, err
	}
	return computeruse.MCPRegisterResult{
		OK:      res.OK,
		Agent:   res.Agent,
		Enabled: res.Enabled,
		Changed: res.Changed,
		Note:    res.Note,
		Agents:  mapExtensionMCPAgents(res.Agents),
	}, nil
}

func handleComputerCommand(ctx context.Context, mgr *computeruse.Manager, cmd bridge.Command) (any, error) {
	if mgr == nil {
		return nil, errors.New("computer use manager unavailable on this host")
	}
	switch cmd.Method {
	case "computer/status":
		var p struct{}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/status"); err != nil {
			return nil, err
		}
		return mgr.Status(ctx), nil

	case "computer/config/set":
		var p computeruse.ConfigPatch
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/config/set"); err != nil {
			return nil, err
		}
		cfg, err := mgr.UpdateConfig(ctx, p)
		if err != nil {
			return nil, err
		}
		return map[string]any{"config": cfg}, nil

	case "computer/session/start":
		var p struct{}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/session/start"); err != nil {
			return nil, err
		}
		sess, err := mgr.StartSession(ctx, "user")
		if err != nil {
			return nil, err
		}
		return map[string]any{"session": sess}, nil

	case "computer/session/stop":
		var p struct {
			Reason string `json:"reason,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/session/stop"); err != nil {
			return nil, err
		}
		if err := mgr.StopSession(ctx, p.Reason); err != nil {
			return nil, err
		}
		return map[string]any{"stopped": true}, nil

	case "computer/session/launch":
		var p computeruse.LaunchAppRequest
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/session/launch"); err != nil {
			return nil, err
		}
		app, err := mgr.LaunchApp(ctx, "user", p)
		if err != nil {
			return nil, err
		}
		return map[string]any{"app": app}, nil

	case "computer/frame":
		var p struct {
			Force bool `json:"force,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/frame"); err != nil {
			return nil, err
		}
		frame, err := mgr.LatestFrame(ctx, p.Force)
		if err != nil {
			return nil, err
		}
		return map[string]any{"frame": frame}, nil

	case "computer/stream/set":
		var p struct {
			Watching bool `json:"watching"`
			Paused   bool `json:"paused,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/stream/set"); err != nil {
			return nil, err
		}
		sess := mgr.SetStream(p.Watching, p.Paused)
		return map[string]any{"watching": p.Watching, "paused": p.Paused, "session": sess}, nil

	case "computer/input":
		var p computeruse.InputRequest
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/input"); err != nil {
			return nil, err
		}
		evt, err := mgr.ExecuteInput(ctx, "user", p)
		if err != nil {
			return nil, err
		}
		return map[string]any{"action": evt}, nil

	case "computer/takeover/set":
		var p struct {
			Active *bool  `json:"active"`
			Reason string `json:"reason,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/takeover/set"); err != nil {
			return nil, err
		}
		if p.Active == nil {
			return nil, errors.New("active is required")
		}
		sess, err := mgr.SetTakeover(*p.Active, p.Reason)
		if err != nil {
			return nil, err
		}
		return map[string]any{"session": sess}, nil

	case "computer/panic_stop":
		var p struct {
			Terminate bool `json:"terminate,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/panic_stop"); err != nil {
			return nil, err
		}
		sess, err := mgr.PanicStop(ctx, p.Terminate)
		if err != nil {
			return nil, err
		}
		return map[string]any{"session": sess}, nil

	case "computer/clipboard/get":
		var p struct{}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/clipboard/get"); err != nil {
			return nil, err
		}
		text, err := mgr.ClipboardGet(ctx, "user")
		if err != nil {
			return nil, err
		}
		return map[string]any{"text": text}, nil

	case "computer/clipboard/set":
		var p struct {
			Text string `json:"text"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/clipboard/set"); err != nil {
			return nil, err
		}
		if err := mgr.ClipboardSet(ctx, "user", p.Text); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil

	case "computer/tabs/list":
		var p struct{}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/tabs/list"); err != nil {
			return nil, err
		}
		return mgr.BrowserStatus(ctx), nil

	case "computer/browser/start":
		var p struct {
			URL string `json:"url,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/browser/start"); err != nil {
			return nil, err
		}
		return mgr.StartInternalBrowser(ctx, p.URL)

	case "computer/browser/stop":
		var p struct {
			Reason string `json:"reason,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/browser/stop"); err != nil {
			return nil, err
		}
		if err := mgr.StopInternalBrowser(ctx, p.Reason); err != nil {
			return nil, err
		}
		return mgr.BrowserStatus(ctx), nil

	case "computer/browser/open":
		var p struct {
			Source string `json:"source,omitempty"`
			URL    string `json:"url,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/browser/open"); err != nil {
			return nil, err
		}
		tab, err := mgr.OpenBrowserTab(ctx, "user", p.Source, p.URL)
		if err != nil {
			return nil, err
		}
		return map[string]any{"tab": tab, "browser": mgr.BrowserStatus(ctx)}, nil

	case "computer/browser/select":
		var p struct {
			TabID  string `json:"tab_id"`
			Attach bool   `json:"attach,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/browser/select"); err != nil {
			return nil, err
		}
		if p.Attach {
			return mgr.AttachBrowserTab(ctx, p.TabID)
		}
		return mgr.SelectBrowserTab(p.TabID)

	case "computer/browser/navigate":
		var p struct {
			TabID string `json:"tab_id,omitempty"`
			URL   string `json:"url"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/browser/navigate"); err != nil {
			return nil, err
		}
		if err := mgr.NavigateBrowserTab(ctx, "user", p.TabID, p.URL); err != nil {
			return nil, err
		}
		return mgr.BrowserStatus(ctx), nil

	case "computer/browser/close_tab":
		var p struct {
			TabID string `json:"tab_id"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/browser/close_tab"); err != nil {
			return nil, err
		}
		if err := mgr.CloseBrowserTab(ctx, p.TabID); err != nil {
			return nil, err
		}
		return mgr.BrowserStatus(ctx), nil

	case "computer/browser/clear_profile":
		var p struct{}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/browser/clear_profile"); err != nil {
			return nil, err
		}
		if err := mgr.ClearBrowserProfile(ctx); err != nil {
			return nil, err
		}
		return mgr.BrowserStatus(ctx), nil

	case "computer/browser/connect":
		var p struct {
			BrowserID string `json:"browser_id"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/browser/connect"); err != nil {
			return nil, err
		}
		return mgr.ConnectBrowser(ctx, p.BrowserID)

	case "computer/browser/pick":
		var p struct {
			TabID string `json:"tab_id,omitempty"`
			X     *int   `json:"x"`
			Y     *int   `json:"y"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/browser/pick"); err != nil {
			return nil, err
		}
		if p.X == nil || p.Y == nil {
			return nil, errors.New("x and y are required")
		}
		el, err := mgr.PickBrowserElement(ctx, p.TabID, *p.X, *p.Y)
		if err != nil {
			return nil, err
		}
		return map[string]any{"element": el}, nil

	case "computer/mcp/register":
		var p struct {
			Agent   string `json:"agent"`
			Enabled *bool  `json:"enabled,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/mcp/register"); err != nil {
			return nil, err
		}
		enabled := true
		if p.Enabled != nil {
			enabled = *p.Enabled
		}
		return mgr.RegisterMCP(ctx, p.Agent, enabled)

	case "computer/view/source":
		var p struct {
			Source string `json:"source"`
			TabID  string `json:"tab_id,omitempty"`
		}
		if err := decodeStrictJSONObject(cmd.Params, &p, "computer/view/source"); err != nil {
			return nil, err
		}
		return mgr.SetViewSource(p.Source, p.TabID)

	default:
		return nil, errors.New("unsupported computer use command")
	}
}
