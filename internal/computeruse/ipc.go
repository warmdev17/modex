package computeruse

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
)

const SocketFileName = "computeruse.sock"

// SocketPath returns the private local IPC socket path inside stateDir.
func SocketPath(stateDir string) string {
	if strings.TrimSpace(stateDir) == "" {
		return ""
	}
	return filepath.Join(stateDir, SocketFileName)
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
