package computeruse

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

const (
	mcpProtocolVersion = "2024-11-05"
	maxMCPFrameBytes   = 4 * 1024 * 1024
)

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type mcpContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

type mcpToolResult struct {
	Content []mcpContentBlock `json:"content"`
	IsError bool              `json:"isError,omitempty"`
}

// MCPToolDefinitions returns the canonical agent-neutral tool list exposed by modex __computer-mcp.
func MCPToolDefinitions() []mcpToolDef {
	emptySchema := map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
	return []mcpToolDef{
		{
			Name:        "computer_status",
			Description: "Return Computer Use enabled state, tool diagnostics, and current sandbox session snapshot.",
			InputSchema: emptySchema,
		},
		{
			Name:        "computer_start_sandbox",
			Description: "Start the isolated Linux virtual desktop sandbox (Xvfb) if enabled in Host Settings.",
			InputSchema: emptySchema,
		},
		{
			Name:        "computer_launch_app",
			Description: "Launch an isolated app inside the virtual sandbox (browser with fresh profile, terminal, or custom executable).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"preset": map[string]any{"type": "string", "enum": []string{"browser", "terminal", "custom"}},
					"url":    map[string]any{"type": "string", "description": "Optional http:// or https:// URL for browser preset"},
					"executable": map[string]any{
						"type":        "string",
						"description": "Executable name or path when preset=custom",
					},
					"args": map[string]any{
						"type":  "array",
						"items": map[string]any{"type": "string"},
					},
				},
				"required":             []string{"preset"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "computer_observe",
			Description: "Observe the sandbox via visible windows, optional AT-SPI accessibility tree, and optional resized JPEG screenshot on a 0..1000 coordinate grid.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"include_screenshot":    map[string]any{"type": "boolean", "default": true},
					"include_accessibility": map[string]any{"type": "boolean", "default": true},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "computer_click",
			Description: "Click at normalized coordinates (0..1000, 0..1000) inside the virtual sandbox.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"x":      map[string]any{"type": "integer", "minimum": 0, "maximum": 1000},
					"y":      map[string]any{"type": "integer", "minimum": 0, "maximum": 1000},
					"button": map[string]any{"type": "string", "enum": []string{"left", "middle", "right"}, "default": "left"},
					"count":  map[string]any{"type": "integer", "minimum": 1, "maximum": 2, "default": 1},
				},
				"required":             []string{"x", "y"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "computer_type",
			Description: "Type literal text into the focused sandbox window safely via stdin.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"text": map[string]any{"type": "string"},
				},
				"required":             []string{"text"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "computer_key",
			Description: "Press a validated X11 key or combination (e.g., Return, Escape, Tab, ctrl+l).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"keys": map[string]any{"type": "string"},
				},
				"required":             []string{"keys"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "computer_scroll",
			Description: "Scroll at normalized coordinates (0..1000, 0..1000). Positive delta_y scrolls down; negative scrolls up.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"x":       map[string]any{"type": "integer", "minimum": 0, "maximum": 1000},
					"y":       map[string]any{"type": "integer", "minimum": 0, "maximum": 1000},
					"delta_x": map[string]any{"type": "integer", "default": 0},
					"delta_y": map[string]any{"type": "integer", "default": 0},
				},
				"required":             []string{"x", "y"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "computer_clipboard",
			Description: "Read or write the isolated virtual sandbox clipboard (never touches the host clipboard).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{"type": "string", "enum": []string{"get", "set"}},
					"text":   map[string]any{"type": "string"},
				},
				"required":             []string{"action"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "computer_request_takeover",
			Description: "Pause agent actions and ask the human user to take over for login, 2FA, CAPTCHA, or sensitive confirmations.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"reason": map[string]any{"type": "string"},
				},
				"required":             []string{"reason"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_tabs",
			Description: "List controllable browser tabs from both the user's Chrome Companion extension (ext:*) and the internal persistent browser (int:*), including @tab:<slug> markers.",
			InputSchema: emptySchema,
		},
		{
			Name:        "browser_open",
			Description: "Open a new http/https tab in either the Chrome extension or internal persistent browser (starts internal browser automatically if needed).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"source": map[string]any{"type": "string", "enum": []string{"extension", "internal"}},
					"url":    map[string]any{"type": "string"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_observe",
			Description: "Fast DOM-first snapshot of interactive elements (@e1..@e100 with href and scroll position) and readable content. Set full_text=true to extract full structured articles/docs in 1 call (up to 14k chars); set selector to scope to a CSS container; set include_screenshot=true only when visuals matter.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id":             map[string]any{"type": "string"},
					"include_screenshot": map[string]any{"type": "boolean", "default": false},
					"full_text":          map[string]any{"type": "boolean", "default": false},
					"selector":           map[string]any{"type": "string"},
					"diff":               map[string]any{"type": "boolean", "default": false},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_click",
			Description: "Click an @eN element ref from browser_observe or normalized coordinates (0..1000) in a browser tab. Automatically returns a fresh DOM snapshot (compact delta on same URL) unless include_snapshot=false.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id":           map[string]any{"type": "string"},
					"ref":              map[string]any{"type": "string"},
					"x":                map[string]any{"type": "integer", "minimum": 0, "maximum": 1000},
					"y":                map[string]any{"type": "integer", "minimum": 0, "maximum": 1000},
					"button":           map[string]any{"type": "string", "enum": []string{"left", "middle", "right"}, "default": "left"},
					"count":            map[string]any{"type": "integer", "minimum": 1, "maximum": 2, "default": 1},
					"include_snapshot": map[string]any{"type": "boolean", "default": true},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_type",
			Description: "Optionally focus an @eN element ref, optionally clear it, insert literal text via CDP, and optionally press Enter (submit=true) returning a settled snapshot in 1 call.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id":           map[string]any{"type": "string"},
					"ref":              map[string]any{"type": "string"},
					"text":             map[string]any{"type": "string"},
					"clear":            map[string]any{"type": "boolean", "default": false},
					"submit":           map[string]any{"type": "boolean", "default": false},
					"include_snapshot": map[string]any{"type": "boolean", "default": true},
				},
				"required":             []string{"text"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_batch",
			Description: "Execute 1..8 sequential browser steps (click, type, key, scroll, navigate, select, wait) in a single turn to avoid extra round-trips. Enforces Domain Guard and Auto-Takeover on every step and returns a final snapshot.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id": map[string]any{"type": "string"},
					"steps": map[string]any{
						"type":     "array",
						"minItems": 1,
						"maxItems": 8,
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"action":       map[string]any{"type": "string", "enum": []string{"click", "type", "key", "scroll", "navigate", "select", "wait"}},
								"ref":          map[string]any{"type": "string"},
								"x":            map[string]any{"type": "integer", "minimum": 0, "maximum": 1000},
								"y":            map[string]any{"type": "integer", "minimum": 0, "maximum": 1000},
								"button":       map[string]any{"type": "string", "enum": []string{"left", "middle", "right"}},
								"count":        map[string]any{"type": "integer", "minimum": 1, "maximum": 2},
								"text":         map[string]any{"type": "string"},
								"clear":        map[string]any{"type": "boolean"},
								"submit":       map[string]any{"type": "boolean"},
								"keys":         map[string]any{"type": "string"},
								"delta_x":      map[string]any{"type": "integer"},
								"delta_y":      map[string]any{"type": "integer"},
								"url":          map[string]any{"type": "string"},
								"values":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
								"labels":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
								"selector":     map[string]any{"type": "string"},
								"url_contains": map[string]any{"type": "string"},
								"ready_state":  map[string]any{"type": "string", "enum": []string{"interactive", "complete"}},
								"timeout_ms":   map[string]any{"type": "integer", "minimum": 100, "maximum": 15000},
							},
							"required":             []string{"action"},
							"additionalProperties": false,
						},
					},
					"include_snapshot": map[string]any{"type": "boolean", "default": true},
				},
				"required":             []string{"steps"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_key",
			Description: "Send a validated key or shortcut (e.g., Enter, Tab, Escape, ctrl+l) to a browser tab.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id": map[string]any{"type": "string"},
					"keys":   map[string]any{"type": "string"},
				},
				"required":             []string{"keys"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_scroll",
			Description: "Scroll a browser tab at normalized coordinates (0..1000). Automatically returns a fresh DOM snapshot unless include_snapshot=false.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id":           map[string]any{"type": "string"},
					"x":                map[string]any{"type": "integer", "minimum": 0, "maximum": 1000},
					"y":                map[string]any{"type": "integer", "minimum": 0, "maximum": 1000},
					"delta_x":          map[string]any{"type": "integer", "default": 0},
					"delta_y":          map[string]any{"type": "integer", "default": 0},
					"include_snapshot": map[string]any{"type": "boolean", "default": true},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_navigate",
			Description: "Navigate a browser tab to a validated http:// or https:// URL. Automatically returns a fresh DOM snapshot unless include_snapshot=false.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id":           map[string]any{"type": "string"},
					"url":              map[string]any{"type": "string"},
					"include_snapshot": map[string]any{"type": "boolean", "default": true},
				},
				"required":             []string{"url"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_console",
			Description: "Read recent bounded console/runtime error entries captured from a browser tab.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id": map[string]any{"type": "string"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_network",
			Description: "Read up to 50 recent sanitized network requests captured from a browser tab (method, URL with secret query params redacted, status, timing, error text; never headers or bodies).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id":       map[string]any{"type": "string"},
					"failed_only":  map[string]any{"type": "boolean", "default": false},
					"url_contains": map[string]any{"type": "string"},
					"limit":        map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "default": 50},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_wait",
			Description: "Wait for visible text, a CSS selector, a URL substring, and/or document readyState on a browser tab (default timeout 5000ms, max 15000ms).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id":       map[string]any{"type": "string"},
					"text":         map[string]any{"type": "string"},
					"selector":     map[string]any{"type": "string"},
					"url_contains": map[string]any{"type": "string"},
					"ready_state":  map[string]any{"type": "string", "enum": []string{"interactive", "complete"}},
					"timeout_ms":   map[string]any{"type": "integer", "minimum": 100, "maximum": 15000, "default": 5000},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_select",
			Description: "Select one or more <option> entries on a native <select> element referenced by @eN from browser_observe.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id": map[string]any{"type": "string"},
					"ref":    map[string]any{"type": "string"},
					"values": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"labels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
				"required":             []string{"ref"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_fill_form",
			Description: "Fill 1..20 form fields (text inputs, textareas, checkboxes/radios) in a single turn and optionally click submit_ref.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id": map[string]any{"type": "string"},
					"fields": map[string]any{
						"type":     "array",
						"minItems": 1,
						"maxItems": 20,
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"ref":   map[string]any{"type": "string"},
								"text":  map[string]any{"type": "string"},
								"value": map[string]any{"type": "string"},
								"clear": map[string]any{"type": "boolean"},
								"check": map[string]any{"type": "boolean"},
							},
							"required":             []string{"ref"},
							"additionalProperties": false,
						},
					},
					"submit_ref": map[string]any{"type": "string"},
				},
				"required":             []string{"fields"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "browser_upload",
			Description: "Attach 1..10 regular files strictly inside the active workspace root to an <input type=\"file\"> referenced by @eN.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tab_id": map[string]any{"type": "string"},
					"ref":    map[string]any{"type": "string"},
					"files":  map[string]any{"type": "array", "minItems": 1, "maxItems": 10, "items": map[string]any{"type": "string"}},
				},
				"required":             []string{"ref", "files"},
				"additionalProperties": false,
			},
		},
	}
}

// ServeStdioMCP runs an MCP JSON-RPC 2.0 server over r/w backed by client.
func ServeStdioMCP(ctx context.Context, r io.Reader, w io.Writer, client IPCClient) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxMCPFrameBytes)
	enc := json.NewEncoder(w)

	for sc.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req jsonRPCRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &jsonRPCError{Code: -32700, Message: "parse error"},
			})
			continue
		}
		// Notifications have no id and expect no reply.
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}
		resp := handleMCPRequest(ctx, client, req)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return sc.Err()
}

func handleMCPRequest(ctx context.Context, client IPCClient, req jsonRPCRequest) jsonRPCResponse {
	resp := jsonRPCResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": mcpProtocolVersion,
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "modex-computer-use",
				"version": "1.0.0",
			},
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": MCPToolDefinitions()}
	case "tools/call":
		var call struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &call); err != nil || strings.TrimSpace(call.Name) == "" {
			resp.Error = &jsonRPCError{Code: -32602, Message: "invalid tools/call params"}
			return resp
		}
		resp.Result = callMCPTool(ctx, client, call.Name, call.Arguments)
	default:
		resp.Error = &jsonRPCError{Code: -32601, Message: "method not found: " + req.Method}
	}
	return resp
}

func callMCPTool(ctx context.Context, client IPCClient, name string, rawArgs json.RawMessage) mcpToolResult {
	errResult := func(msg string) mcpToolResult {
		return mcpToolResult{
			IsError: true,
			Content: []mcpContentBlock{{Type: "text", Text: msg}},
		}
	}
	textResult := func(v any) mcpToolResult {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return errResult(err.Error())
		}
		return mcpToolResult{Content: []mcpContentBlock{{Type: "text", Text: string(b)}}}
	}

	args := map[string]any{}
	if len(rawArgs) > 0 && string(rawArgs) != "null" {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errResult("invalid tool arguments")
		}
	}

	switch name {
	case "computer_status":
		var st Status
		if err := client.Call(ctx, "status", nil, &st); err != nil {
			return errResult(err.Error())
		}
		return textResult(st)

	case "computer_start_sandbox":
		var sess SessionInfo
		if err := client.Call(ctx, "start_sandbox", nil, &sess); err != nil {
			return errResult(err.Error())
		}
		return textResult(sess)

	case "computer_launch_app":
		var app AppInfo
		if err := client.Call(ctx, "launch_app", args, &app); err != nil {
			return errResult(err.Error())
		}
		return textResult(app)

	case "computer_observe":
		var obs Observation
		if err := client.Call(ctx, "observe", args, &obs); err != nil {
			return errResult(err.Error())
		}
		summary := map[string]any{
			"session_id": obs.SessionID,
			"width":      obs.Width,
			"height":     obs.Height,
			"windows":    obs.Windows,
		}
		if obs.AccessibilityTree != "" {
			summary["accessibility_tree"] = obs.AccessibilityTree
		}
		if obs.Frame != nil {
			summary["frame_meta"] = map[string]any{
				"seq":       obs.Frame.Seq,
				"width":     obs.Frame.Width,
				"height":    obs.Frame.Height,
				"byte_size": obs.Frame.ByteSize,
			}
		}
		b, _ := json.MarshalIndent(summary, "", "  ")
		blocks := []mcpContentBlock{{Type: "text", Text: string(b)}}
		if obs.Frame != nil && obs.Frame.DataBase64 != "" {
			blocks = append(blocks, mcpContentBlock{
				Type:     "image",
				Data:     obs.Frame.DataBase64,
				MimeType: obs.Frame.MimeType,
			})
		}
		return mcpToolResult{Content: blocks}

	case "computer_click":
		var evt ActionEvent
		if err := client.Call(ctx, "click", args, &evt); err != nil {
			return errResult(err.Error())
		}
		return textResult(evt)

	case "computer_type":
		var evt ActionEvent
		if err := client.Call(ctx, "type", args, &evt); err != nil {
			return errResult(err.Error())
		}
		return textResult(evt)

	case "computer_key":
		var evt ActionEvent
		if err := client.Call(ctx, "key", args, &evt); err != nil {
			return errResult(err.Error())
		}
		return textResult(evt)

	case "computer_scroll":
		var evt ActionEvent
		if err := client.Call(ctx, "scroll", args, &evt); err != nil {
			return errResult(err.Error())
		}
		return textResult(evt)

	case "computer_clipboard":
		action, _ := args["action"].(string)
		switch strings.ToLower(strings.TrimSpace(action)) {
		case "get":
			var out map[string]any
			if err := client.Call(ctx, "clipboard_get", nil, &out); err != nil {
				return errResult(err.Error())
			}
			return textResult(out)
		case "set":
			var out map[string]any
			if err := client.Call(ctx, "clipboard_set", map[string]any{"text": args["text"]}, &out); err != nil {
				return errResult(err.Error())
			}
			return textResult(out)
		default:
			return errResult("clipboard action must be 'get' or 'set'")
		}

	case "computer_request_takeover":
		var sess SessionInfo
		if err := client.Call(ctx, "request_takeover", args, &sess); err != nil {
			return errResult(err.Error())
		}
		return mcpToolResult{
			Content: []mcpContentBlock{{
				Type: "text",
				Text: fmt.Sprintf("Takeover requested (%s). Stop issuing GUI actions until the user hands back control.", sess.TakeoverReason),
			}},
		}

	case "browser_tabs":
		var st BrowserStatus
		if err := client.Call(ctx, "browser_tabs", nil, &st); err != nil {
			return errResult(err.Error())
		}
		return textResult(st)

	case "browser_open":
		var tab BrowserTab
		if err := client.Call(ctx, "browser_open", args, &tab); err != nil {
			return errResult(err.Error())
		}
		return textResult(tab)

	case "browser_observe":
		var obs BrowserObservation
		if err := client.Call(ctx, "browser_observe", args, &obs); err != nil {
			return errResult(err.Error())
		}
		blocks := []mcpContentBlock{{Type: "text", Text: obs.Snapshot}}
		if obs.Frame != nil && obs.Frame.DataBase64 != "" {
			blocks = append(blocks, mcpContentBlock{
				Type:     "image",
				Data:     obs.Frame.DataBase64,
				MimeType: obs.Frame.MimeType,
			})
		}
		return mcpToolResult{Content: blocks}

	case "browser_click":
		var raw json.RawMessage
		if err := client.Call(ctx, "browser_click", args, &raw); err != nil {
			return errResult(err.Error())
		}
		var wrapped struct {
			Event    *ActionEvent `json:"event"`
			Snapshot string       `json:"snapshot"`
		}
		var evt ActionEvent
		snapshot := ""
		if json.Unmarshal(raw, &wrapped) == nil && wrapped.Event != nil {
			evt = *wrapped.Event
			snapshot = wrapped.Snapshot
		} else {
			_ = json.Unmarshal(raw, &evt)
		}
		var b strings.Builder
		if evt.OpenedTabID != "" {
			fmt.Fprintf(&b, "Clicked %s -> opened new tab %s (title=%q, url=%s). Active tab switched to %s.\n", evt.Summary, evt.OpenedTabID, evt.OpenedTabTitle, evt.OpenedTabURL, evt.OpenedTabID)
		} else {
			fmt.Fprintf(&b, "Clicked: %s (tab=%s)\n", evt.Summary, evt.SessionID)
		}
		if snapshot != "" {
			b.WriteByte('\n')
			b.WriteString(snapshot)
		}
		return mcpToolResult{Content: []mcpContentBlock{{Type: "text", Text: strings.TrimRight(b.String(), "\n")}}}

	case "browser_type":
		var raw json.RawMessage
		if err := client.Call(ctx, "browser_type", args, &raw); err != nil {
			return errResult(err.Error())
		}
		var wrapped struct {
			Event       *ActionEvent `json:"event"`
			Snapshot    string       `json:"snapshot"`
			OpenedTabID string       `json:"opened_tab_id"`
		}
		if json.Unmarshal(raw, &wrapped) == nil && wrapped.Event != nil {
			var b strings.Builder
			fmt.Fprintf(&b, "Typed: %s (tab=%s)\n", wrapped.Event.Summary, wrapped.Event.SessionID)
			if wrapped.OpenedTabID != "" {
				fmt.Fprintf(&b, "Opened new tab: %s\n", wrapped.OpenedTabID)
			}
			if wrapped.Snapshot != "" {
				b.WriteByte('\n')
				b.WriteString(wrapped.Snapshot)
			}
			return mcpToolResult{Content: []mcpContentBlock{{Type: "text", Text: strings.TrimRight(b.String(), "\n")}}}
		}
		var evt ActionEvent
		_ = json.Unmarshal(raw, &evt)
		return textResult(evt)

	case "browser_batch":
		var out BrowserBatchResult
		if err := client.Call(ctx, "browser_batch", args, &out); err != nil {
			return errResult(err.Error())
		}
		return textResult(out)

	case "browser_key":
		var evt ActionEvent
		if err := client.Call(ctx, "browser_key", args, &evt); err != nil {
			return errResult(err.Error())
		}
		if evt.OpenedTabID != "" {
			return textResult(map[string]any{
				"event":            evt,
				"opened_tab_id":    evt.OpenedTabID,
				"opened_tab_url":   evt.OpenedTabURL,
				"opened_tab_title": evt.OpenedTabTitle,
				"active_tab":       evt.OpenedTabID,
				"next_action":      fmt.Sprintf("Key press opened a new tab (%s). Active tab switched to %s — call browser_observe with tab_id=%q next.", evt.OpenedTabID, evt.OpenedTabID, evt.OpenedTabID),
			})
		}
		return textResult(evt)

	case "browser_scroll":
		var raw json.RawMessage
		if err := client.Call(ctx, "browser_scroll", args, &raw); err != nil {
			return errResult(err.Error())
		}
		var wrapped struct {
			Event    *ActionEvent `json:"event"`
			Snapshot string       `json:"snapshot"`
		}
		var evt ActionEvent
		snapshot := ""
		if json.Unmarshal(raw, &wrapped) == nil && wrapped.Event != nil {
			evt = *wrapped.Event
			snapshot = wrapped.Snapshot
		} else {
			_ = json.Unmarshal(raw, &evt)
		}
		if snapshot != "" {
			return mcpToolResult{Content: []mcpContentBlock{{Type: "text", Text: fmt.Sprintf("Scrolled: %s (tab=%s)\n\n%s", evt.Summary, evt.SessionID, snapshot)}}}
		}
		return textResult(evt)

	case "browser_navigate":
		var out map[string]any
		if err := client.Call(ctx, "browser_navigate", args, &out); err != nil {
			return errResult(err.Error())
		}
		return textResult(out)

	case "browser_console":
		var out map[string]any
		if err := client.Call(ctx, "browser_console", args, &out); err != nil {
			return errResult(err.Error())
		}
		return textResult(out)

	case "browser_network":
		var out map[string]any
		if err := client.Call(ctx, "browser_network", args, &out); err != nil {
			return errResult(err.Error())
		}
		return textResult(out)

	case "browser_wait":
		var out BrowserWaitResult
		if err := client.Call(ctx, "browser_wait", args, &out); err != nil {
			return errResult(err.Error())
		}
		return textResult(out)

	case "browser_select":
		var out BrowserSelectResult
		if err := client.Call(ctx, "browser_select", args, &out); err != nil {
			return errResult(err.Error())
		}
		return textResult(out)

	case "browser_fill_form":
		var out BrowserFillFormResult
		if err := client.Call(ctx, "browser_fill_form", args, &out); err != nil {
			return errResult(err.Error())
		}
		if out.OpenedTabID != "" {
			return textResult(map[string]any{
				"result":           out,
				"opened_tab_id":    out.OpenedTabID,
				"opened_tab_url":   out.OpenedTabURL,
				"opened_tab_title": out.OpenedTabTitle,
				"active_tab":       out.OpenedTabID,
				"next_action":      fmt.Sprintf("Form submit opened a new tab (%s). Active tab switched to %s — call browser_observe with tab_id=%q next.", out.OpenedTabID, out.OpenedTabID, out.OpenedTabID),
			})
		}
		return textResult(out)

	case "browser_upload":
		var out BrowserUploadResult
		if err := client.Call(ctx, "browser_upload", args, &out); err != nil {
			return errResult(err.Error())
		}
		return textResult(out)

	default:
		return errResult("unknown tool: " + name)
	}
}
