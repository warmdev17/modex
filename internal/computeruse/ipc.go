package computeruse

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const SocketFileName = "computeruse.sock"

const maxUnixSocketPathLen = 95

func shortUnixSocketPath(stateDir, fileName string) string {
	clean := filepath.Clean(strings.TrimSpace(stateDir))
	if clean == "" || clean == "." {
		return ""
	}
	candidate := filepath.Join(clean, fileName)
	if len(candidate) <= maxUnixSocketPathLen {
		return candidate
	}
	sum := sha256.Sum256([]byte(strings.ToLower(clean)))
	return filepath.Join(os.TempDir(), "modex-"+hex.EncodeToString(sum[:6]), fileName)
}

// SocketPath returns the private local IPC socket path inside stateDir,
// falling back to a short deterministic temp dir if candidate exceeds sun_path limits.
func SocketPath(stateDir string) string {
	if strings.TrimSpace(stateDir) == "" {
		return ""
	}
	return shortUnixSocketPath(stateDir, SocketFileName)
}

// IPCRequest is one line-delimited JSON RPC sent by modex __computer-mcp.
type IPCRequest struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// IPCResponse is returned for every IPCRequest.
type IPCResponse struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// IPCClient executes methods against the running modex-host Manager.
type IPCClient interface {
	Call(ctx context.Context, method string, params any, dst any) error
}

func (m *Manager) dispatchIPC(ctx context.Context, req IPCRequest) (any, error) {
	switch req.Method {
	case "status":
		return m.Status(ctx), nil
	case "start_sandbox":
		return m.StartSession(ctx, "agent")
	case "launch_app":
		var p LaunchAppRequest
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return m.LaunchApp(ctx, "agent", p)
	case "observe":
		p := struct {
			IncludeScreenshot    *bool `json:"include_screenshot"`
			IncludeAccessibility *bool `json:"include_accessibility"`
		}{}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		incShot := true
		if p.IncludeScreenshot != nil {
			incShot = *p.IncludeScreenshot
		}
		incA11y := true
		if p.IncludeAccessibility != nil {
			incA11y = *p.IncludeAccessibility
		}
		return m.Observe(ctx, incShot, incA11y)
	case "click":
		var p struct {
			X      int    `json:"x"`
			Y      int    `json:"y"`
			Button string `json:"button"`
			Count  int    `json:"count"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		kind := "click"
		if p.Count == 2 {
			kind = "double_click"
		}
		return m.ExecuteInput(ctx, "agent", InputRequest{Kind: kind, X: p.X, Y: p.Y, Button: p.Button, Count: p.Count})
	case "type":
		var p struct {
			Text string `json:"text"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return m.ExecuteInput(ctx, "agent", InputRequest{Kind: "type", Text: p.Text})
	case "key":
		var p struct {
			Keys string `json:"keys"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return m.ExecuteInput(ctx, "agent", InputRequest{Kind: "key", Keys: p.Keys})
	case "scroll":
		var p struct {
			X      int `json:"x"`
			Y      int `json:"y"`
			DeltaX int `json:"delta_x"`
			DeltaY int `json:"delta_y"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return m.ExecuteInput(ctx, "agent", InputRequest{Kind: "scroll", X: p.X, Y: p.Y, DeltaX: p.DeltaX, DeltaY: p.DeltaY})
	case "clipboard_get":
		text, err := m.ClipboardGet(ctx, "agent")
		if err != nil {
			return nil, err
		}
		return map[string]any{"text": text}, nil
	case "clipboard_set":
		var p struct {
			Text string `json:"text"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		if err := m.ClipboardSet(ctx, "agent", p.Text); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	case "request_takeover":
		var p struct {
			Reason string `json:"reason"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return m.RequestTakeover(p.Reason)
	case "browser_tabs":
		return m.BrowserStatus(ctx), nil
	case "browser_open":
		var p struct {
			Source string `json:"source"`
			URL    string `json:"url"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return m.OpenBrowserTab(ctx, "agent", p.Source, p.URL)
	case "browser_observe":
		p := struct {
			TabID             string `json:"tab_id"`
			IncludeScreenshot *bool  `json:"include_screenshot"`
			FullText          bool   `json:"full_text"`
			Selector          string `json:"selector"`
			Diff              bool   `json:"diff"`
		}{}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		incShot := false
		if p.IncludeScreenshot != nil {
			incShot = *p.IncludeScreenshot
		}
		return m.ObserveBrowserTabWithOptions(ctx, p.TabID, BrowserObserveOptions{
			IncludeScreenshot: incShot,
			FullText:          p.FullText,
			Selector:          p.Selector,
			Diff:              p.Diff,
		})
	case "browser_click":
		var p struct {
			TabID           string `json:"tab_id"`
			Ref             string `json:"ref"`
			X               int    `json:"x"`
			Y               int    `json:"y"`
			Button          string `json:"button"`
			Count           int    `json:"count"`
			IncludeSnapshot *bool  `json:"include_snapshot"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		evt, err := m.ClickBrowserTab(ctx, "agent", p.TabID, p.Ref, p.X, p.Y, p.Button, p.Count)
		if err != nil {
			return nil, err
		}
		incSnap := true
		if p.IncludeSnapshot != nil {
			incSnap = *p.IncludeSnapshot
		}
		out := map[string]any{"event": evt}
		if incSnap {
			targetTab := evt.SessionID
			if evt.OpenedTabID != "" {
				targetTab = evt.OpenedTabID
			}
			if obs, oerr := m.ObserveBrowserTabWithOptions(ctx, targetTab, BrowserObserveOptions{IncludeScreenshot: false, Diff: evt.OpenedTabID == ""}); oerr == nil {
				out["snapshot"] = obs.Snapshot
			}
		}
		return out, nil
	case "browser_type":
		var p struct {
			TabID           string `json:"tab_id"`
			Ref             string `json:"ref"`
			Text            string `json:"text"`
			Clear           bool   `json:"clear"`
			Submit          bool   `json:"submit"`
			IncludeSnapshot *bool  `json:"include_snapshot"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		evt, err := m.TypeBrowserTabWithSubmit(ctx, "agent", p.TabID, p.Ref, p.Text, p.Clear, p.Submit)
		if err != nil {
			return nil, err
		}
		if !p.Submit {
			return evt, nil
		}
		incSnap := true
		if p.IncludeSnapshot != nil {
			incSnap = *p.IncludeSnapshot
		}
		out := map[string]any{"event": evt}
		if evt.OpenedTabID != "" {
			out["opened_tab_id"] = evt.OpenedTabID
		}
		if incSnap {
			targetTab := evt.SessionID
			if evt.OpenedTabID != "" {
				targetTab = evt.OpenedTabID
			}
			if obs, oerr := m.ObserveBrowserTabWithOptions(ctx, targetTab, BrowserObserveOptions{IncludeScreenshot: false, Diff: evt.OpenedTabID == ""}); oerr == nil {
				out["snapshot"] = obs.Snapshot
			}
		}
		return out, nil
	case "browser_batch":
		var p struct {
			TabID           string             `json:"tab_id"`
			Steps           []BrowserBatchStep `json:"steps"`
			IncludeSnapshot *bool              `json:"include_snapshot"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		incSnap := true
		if p.IncludeSnapshot != nil {
			incSnap = *p.IncludeSnapshot
		}
		return m.BatchBrowserActions(ctx, "agent", p.TabID, p.Steps, incSnap)
	case "browser_key":
		var p struct {
			TabID string `json:"tab_id"`
			Keys  string `json:"keys"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return m.KeyBrowserTab(ctx, "agent", p.TabID, p.Keys)
	case "browser_scroll":
		var p struct {
			TabID           string `json:"tab_id"`
			X               int    `json:"x"`
			Y               int    `json:"y"`
			DeltaX          int    `json:"delta_x"`
			DeltaY          int    `json:"delta_y"`
			IncludeSnapshot *bool  `json:"include_snapshot"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		evt, err := m.ScrollBrowserTab(ctx, "agent", p.TabID, p.X, p.Y, p.DeltaX, p.DeltaY)
		if err != nil {
			return nil, err
		}
		incSnap := true
		if p.IncludeSnapshot != nil {
			incSnap = *p.IncludeSnapshot
		}
		out := map[string]any{"event": evt}
		if incSnap {
			if obs, oerr := m.ObserveBrowserTabWithOptions(ctx, evt.SessionID, BrowserObserveOptions{IncludeScreenshot: false, Diff: true}); oerr == nil {
				out["snapshot"] = obs.Snapshot
			}
		}
		return out, nil
	case "browser_navigate":
		var p struct {
			TabID           string `json:"tab_id"`
			URL             string `json:"url"`
			IncludeSnapshot *bool  `json:"include_snapshot"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		if err := m.NavigateBrowserTab(ctx, "agent", p.TabID, p.URL); err != nil {
			return nil, err
		}
		incSnap := true
		if p.IncludeSnapshot != nil {
			incSnap = *p.IncludeSnapshot
		}
		out := map[string]any{"ok": true, "url": p.URL}
		if incSnap {
			if obs, oerr := m.ObserveBrowserTabWithOptions(ctx, p.TabID, BrowserObserveOptions{IncludeScreenshot: false}); oerr == nil {
				out["final_url"] = obs.URL
				out["title"] = obs.Title
				out["snapshot"] = obs.Snapshot
			}
		}
		return out, nil
	case "browser_console":
		var p struct {
			TabID string `json:"tab_id"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return map[string]any{"entries": m.BrowserConsole(ctx, p.TabID)}, nil
	case "browser_network":
		var p struct {
			TabID       string `json:"tab_id"`
			FailedOnly  bool   `json:"failed_only"`
			URLContains string `json:"url_contains"`
			Limit       int    `json:"limit"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return map[string]any{"entries": m.BrowserNetwork(ctx, p.TabID, p.FailedOnly, p.URLContains, p.Limit)}, nil
	case "browser_wait":
		var p struct {
			TabID       string `json:"tab_id"`
			Text        string `json:"text"`
			Selector    string `json:"selector"`
			URLContains string `json:"url_contains"`
			ReadyState  string `json:"ready_state"`
			TimeoutMs   int    `json:"timeout_ms"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return m.WaitBrowserTab(ctx, p.TabID, p.Text, p.Selector, p.URLContains, p.ReadyState, p.TimeoutMs)
	case "browser_select":
		var p struct {
			TabID  string   `json:"tab_id"`
			Ref    string   `json:"ref"`
			Values []string `json:"values"`
			Labels []string `json:"labels"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return m.SelectBrowserOption(ctx, "agent", p.TabID, p.Ref, p.Values, p.Labels)
	case "browser_fill_form":
		var p struct {
			TabID     string             `json:"tab_id"`
			Fields    []BrowserFormField `json:"fields"`
			SubmitRef string             `json:"submit_ref"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return m.FillBrowserForm(ctx, "agent", p.TabID, p.Fields, p.SubmitRef)
	case "browser_upload":
		var p struct {
			TabID string   `json:"tab_id"`
			Ref   string   `json:"ref"`
			Files []string `json:"files"`
		}
		if err := decodeIPCParams(req.Params, &p); err != nil {
			return nil, err
		}
		return m.UploadBrowserFiles(ctx, "agent", p.TabID, p.Ref, p.Files)
	default:
		return nil, errors.New("unsupported computeruse IPC method")
	}
}

func decodeIPCParams(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, dst)
}
