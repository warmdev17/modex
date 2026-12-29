package claude

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/warmdev/modex/internal/procgroup"
)

// ClientConfig configures a persistent bidirectional Claude Code stream-json worker.
type ClientConfig struct {
	Binary           string
	Workspace        string
	Env              []string
	SessionID        string
	Resume           bool
	Model            string
	Effort           string
	PermissionMode   string
	AllowBypass      bool
	NoPersistence    bool
	ExtraArgs        []string
	InitTimeout      time.Duration
	OnStreamEvent    func(c *Client, raw json.RawMessage)
	OnAssistant      func(c *Client, raw json.RawMessage)
	OnUser           func(c *Client, raw json.RawMessage)
	OnResult         func(c *Client, res resultEnvelope)
	OnControlRequest func(c *Client, req CanUseToolRequest)
	OnSystem         func(c *Client, subtype string, raw json.RawMessage)
	OnExit           func(c *Client, err error)
}

type controlCall struct {
	ch chan controlResult
}

type controlResult struct {
	payload json.RawMessage
	err     error
}

type controlReplyReq struct {
	requestID          string
	allow              bool
	updatedInput       json.RawMessage
	updatedPermissions []json.RawMessage
	denyMessage        string
}

type limitedSyncBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *limitedSyncBuffer) Write(p []byte) (int, error) {
	if b == nil {
		return len(p), nil
	}
	b.mu.Lock()
	if b.buf.Len() < b.limit {
		rem := b.limit - b.buf.Len()
		chunk := p
		if len(chunk) > rem {
			chunk = chunk[:rem]
		}
		b.buf.Write(chunk)
	}
	b.mu.Unlock()
	return len(p), nil
}

func (b *limitedSyncBuffer) String() string {
	if b == nil {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Client owns one running `claude -p --input-format stream-json --output-format stream-json` process.
type Client struct {
	cfg     ClientConfig
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex

	mu         sync.Mutex
	closed     bool
	exitErr    error
	done       chan struct{}
	nextReqSeq uint64
	pending    map[string]*controlCall
	info       InitInfo
	stderrBuf  *limitedSyncBuffer
	replyCh    chan controlReplyReq
	replyWG    sync.WaitGroup
}

// StartClient launches Claude Code in bidirectional stream-json mode and completes
// the `initialize` control handshake.
func StartClient(ctx context.Context, cfg ClientConfig) (*Client, error) {
	if strings.TrimSpace(cfg.Binary) == "" {
		cfg.Binary = "claude"
	}
	path, err := exec.LookPath(cfg.Binary)
	if err != nil {
		return nil, fmt.Errorf("claude binary unavailable: %w", err)
	}
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--forward-subagent-text",
		"--permission-prompt-tool", "stdio",
	}
	if cfg.NoPersistence {
		args = append(args, "--no-session-persistence")
	} else if cfg.Resume && cfg.SessionID != "" {
		args = append(args, "--resume", cfg.SessionID)
	} else if cfg.SessionID != "" {
		args = append(args, "--session-id", cfg.SessionID)
	}
	permMode := strings.TrimSpace(cfg.PermissionMode)
	if permMode == "" {
		permMode = "default"
	}
	if permMode == "bypassPermissions" || cfg.AllowBypass {
		args = append(args, "--allow-dangerously-skip-permissions")
	}
	args = append(args, "--permission-mode", permMode)
	if m := strings.TrimSpace(cfg.Model); m != "" && m != "default" {
		args = append(args, "--model", m)
	}
	if e := strings.TrimSpace(cfg.Effort); e != "" {
		args = append(args, "--effort", e)
	}
	if len(cfg.ExtraArgs) > 0 {
		args = append(args, cfg.ExtraArgs...)
	}

	cmd := exec.Command(path, args...)
	procgroup.Configure(cmd)
	if cfg.Workspace != "" {
		cmd.Dir = cfg.Workspace
	}
	if len(cfg.Env) > 0 {
		cmd.Env = cfg.Env
	}
	stderrBuf := &limitedSyncBuffer{limit: 4096}
	cmd.Stderr = stderrBuf
	cmd.WaitDelay = 500 * time.Millisecond
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}

	c := &Client{
		cfg:       cfg,
		cmd:       cmd,
		stdin:     stdin,
		done:      make(chan struct{}),
		pending:   make(map[string]*controlCall),
		stderrBuf: stderrBuf,
		replyCh:   make(chan controlReplyReq, 64),
	}

	c.replyWG.Add(1)
	go c.replyLoop()
	go c.readLoop(stdout)

	timeout := cfg.InitTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	initCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := c.ControlRequest(initCtx, map[string]any{"subtype": "initialize"})
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("claude initialize failed: %w", err)
	}
	var parsed struct {
		Models                []InitModel   `json:"models"`
		Commands              []InitCommand `json:"commands"`
		CurrentPermissionMode string        `json:"current_permission_mode"`
		Version               string        `json:"claude_code_version"`
		SessionID             string        `json:"session_id"`
	}
	_ = json.Unmarshal(raw, &parsed)
	c.mu.Lock()
	c.info = InitInfo{
		Models:                parsed.Models,
		Commands:              parsed.Commands,
		CurrentPermissionMode: parsed.CurrentPermissionMode,
		Version:               parsed.Version,
		SessionID:             parsed.SessionID,
	}
	c.mu.Unlock()
	return c, nil
}

// Info returns the parsed `initialize` payload.
func (c *Client) Info() InitInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.info
}

// Alive reports whether the child process is still running.
func (c *Client) Alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

func (c *Client) writeJSON(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return errors.New("claude client is closed")
	}
	_, err = c.stdin.Write(raw)
	return err
}

// ControlRequest sends a bidirectional SDK control_request and awaits its control_response.
func (c *Client) ControlRequest(ctx context.Context, req map[string]any) (json.RawMessage, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errors.New("claude client is closed")
	}
	c.nextReqSeq++
	id := fmt.Sprintf("modex-%d", c.nextReqSeq)
	call := &controlCall{ch: make(chan controlResult, 1)}
	c.pending[id] = call
	c.mu.Unlock()

	err := c.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": id,
		"request":    req,
	})
	if err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}

	select {
	case res := <-call.ch:
		return res.payload, res.err
	case <-c.done:
		c.mu.Lock()
		delete(c.pending, id)
		exitErr := c.exitErr
		c.mu.Unlock()
		if exitErr != nil {
			return nil, exitErr
		}
		return nil, errors.New("claude process exited")
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}

// SetModel updates the active model on a live Claude worker.
func (c *Client) SetModel(ctx context.Context, model string) error {
	_, err := c.ControlRequest(ctx, map[string]any{
		"subtype": "set_model",
		"model":   model,
	})
	return err
}

// SetPermissionMode updates the active permission mode (`default`, `acceptEdits`, `plan`, `dontAsk`, `bypassPermissions`).
func (c *Client) SetPermissionMode(ctx context.Context, mode string) error {
	_, err := c.ControlRequest(ctx, map[string]any{
		"subtype": "set_permission_mode",
		"mode":    mode,
	})
	return err
}

// Interrupt cancels the active turn cleanly via control_request.
func (c *Client) Interrupt(ctx context.Context) error {
	_, err := c.ControlRequest(ctx, map[string]any{
		"subtype": "interrupt",
	})
	return err
}

// GetUsage queries Claude Code's session usage and (on OAuth accounts) rate limits.
func (c *Client) GetUsage(ctx context.Context) (json.RawMessage, error) {
	return c.ControlRequest(ctx, map[string]any{
		"subtype": "get_usage",
	})
}

// GetContextUsage queries Claude Code's current context window breakdown.
func (c *Client) GetContextUsage(ctx context.Context) (json.RawMessage, error) {
	return c.ControlRequest(ctx, map[string]any{
		"subtype": "get_context_usage",
	})
}

// StopTask requests cancellation of a running subagent task by its task_id.
func (c *Client) StopTask(ctx context.Context, taskID string) error {
	_, err := c.ControlRequest(ctx, map[string]any{
		"subtype": "stop_task",
		"task_id": taskID,
	})
	return err
}

// SendUserMessage sends a structured user prompt (content blocks) into Claude Code.
func (c *Client) SendUserMessage(content []map[string]any) error {
	return c.writeJSON(map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": content,
		},
	})
}

// ReplyControlAllow approves an inbound `can_use_tool` control_request.
func (c *Client) ReplyControlAllow(requestID string, updatedInput json.RawMessage, updatedPermissions []json.RawMessage) error {
	payload := map[string]any{
		"behavior": "allow",
	}
	trimmed := bytes.TrimSpace(updatedInput)
	if len(trimmed) > 0 && string(trimmed) != "null" {
		payload["updatedInput"] = json.RawMessage(trimmed)
	} else {
		payload["updatedInput"] = map[string]any{}
	}
	if len(updatedPermissions) > 0 {
		payload["updatedPermissions"] = updatedPermissions
	}
	return c.writeJSON(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": requestID,
			"response":   payload,
		},
	})
}

// ReplyControlDeny denies an inbound `can_use_tool` control_request.
func (c *Client) ReplyControlDeny(requestID, message string) error {
	if strings.TrimSpace(message) == "" {
		message = "Permission denied by user"
	}
	return c.writeJSON(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": requestID,
			"response": map[string]any{
				"behavior": "deny",
				"message":  message,
			},
		},
	})
}

func (c *Client) replyLoop() {
	defer c.replyWG.Done()
	for {
		select {
		case <-c.done:
			return
		case req := <-c.replyCh:
			if req.allow {
				_ = c.ReplyControlAllow(req.requestID, req.updatedInput, req.updatedPermissions)
			} else {
				_ = c.ReplyControlDeny(req.requestID, req.denyMessage)
			}
		}
	}
}

func (c *Client) queueControlAllow(requestID string, updatedInput json.RawMessage, updatedPermissions []json.RawMessage) {
	if c.replyCh == nil {
		go func() { _ = c.ReplyControlAllow(requestID, updatedInput, updatedPermissions) }()
		return
	}
	select {
	case c.replyCh <- controlReplyReq{
		requestID:          requestID,
		allow:              true,
		updatedInput:       updatedInput,
		updatedPermissions: updatedPermissions,
	}:
	case <-c.done:
	default:
		go c.Close()
	}
}

func (c *Client) queueControlDeny(requestID, message string) {
	if c.replyCh == nil {
		go func() { _ = c.ReplyControlDeny(requestID, message) }()
		return
	}
	select {
	case c.replyCh <- controlReplyReq{requestID: requestID, denyMessage: message}:
	case <-c.done:
	default:
		go c.Close()
	}
}

// Close shuts down stdin and terminates the child process cleanly.
func (c *Client) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		if c.done != nil {
			<-c.done
		}
		c.replyWG.Wait()
		return
	}
	c.closed = true
	c.mu.Unlock()

	// Close stdin without holding writeMu so any blocked writeJSON unblocks via netpoller.
	if c.stdin != nil {
		_ = c.stdin.Close()
	}

	pgid := procgroup.PGID(c.cmd)
	if c.done == nil {
		if pgid > 0 {
			_ = procgroup.Kill(pgid)
			procgroup.TerminateRemaining(pgid, 150*time.Millisecond)
		} else if c.cmd != nil && c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		return
	}

	timer := time.NewTimer(1500 * time.Millisecond)
	select {
	case <-c.done:
		timer.Stop()
		procgroup.TerminateRemaining(pgid, 150*time.Millisecond)
		c.replyWG.Wait()
		return
	case <-timer.C:
	}
	if pgid > 0 {
		_ = procgroup.Signal(pgid, syscall.SIGTERM)
		grace := time.NewTimer(500 * time.Millisecond)
		select {
		case <-c.done:
			grace.Stop()
		case <-grace.C:
			_ = procgroup.Kill(pgid)
			<-c.done
		}
	} else if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		<-c.done
	} else {
		<-c.done
	}
	procgroup.TerminateRemaining(pgid, 150*time.Millisecond)
	c.replyWG.Wait()
}

func (c *Client) readLoop(stdout io.Reader) {
	reader := bufio.NewReaderSize(stdout, 64*1024)
	for {
		line, err := readBoundedLine(reader, maxControlLines)
		if len(line) > 0 {
			c.dispatchLine(line)
		}
		if err != nil {
			break
		}
	}
	waitErr := c.cmd.Wait()

	c.mu.Lock()
	c.closed = true
	if waitErr != nil {
		stderrText := strings.TrimSpace(c.stderrBuf.String())
		if stderrText != "" {
			c.exitErr = fmt.Errorf("claude exited: %w (%s)", waitErr, cleanText(stderrText, 240))
		} else {
			c.exitErr = fmt.Errorf("claude exited: %w", waitErr)
		}
	} else {
		c.exitErr = io.EOF
	}
	pending := c.pending
	c.pending = make(map[string]*controlCall)
	exitErr := c.exitErr
	close(c.done)
	c.mu.Unlock()

	for _, call := range pending {
		select {
		case call.ch <- controlResult{err: exitErr}:
		default:
		}
	}
	if c.cfg.OnExit != nil {
		c.cfg.OnExit(c, exitErr)
	}
}

func (c *Client) dispatchLine(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return
	}
	var head struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
	}
	if json.Unmarshal(trimmed, &head) != nil {
		return
	}
	switch head.Type {
	case "control_response":
		var env controlResponseEnvelope
		if json.Unmarshal(trimmed, &env) != nil {
			return
		}
		c.mu.Lock()
		call := c.pending[env.Response.RequestID]
		delete(c.pending, env.Response.RequestID)
		c.mu.Unlock()
		if call != nil {
			if env.Response.Subtype == "error" {
				msg := strings.TrimSpace(env.Response.Error)
				if msg == "" {
					msg = "claude control request rejected"
				}
				call.ch <- controlResult{err: errors.New(msg)}
			} else {
				call.ch <- controlResult{payload: env.Response.Response}
			}
		}
	case "control_request":
		var env controlRequestEnvelope
		if json.Unmarshal(trimmed, &env) != nil || env.RequestID == "" {
			return
		}
		var req CanUseToolRequest
		if json.Unmarshal(env.Request, &req) != nil {
			c.queueControlDeny(env.RequestID, "unsupported control request")
			return
		}
		if req.Subtype != "can_use_tool" {
			c.queueControlDeny(env.RequestID, "unsupported control subtype")
			return
		}
		req.RequestID = env.RequestID
		if c.cfg.OnControlRequest != nil {
			c.cfg.OnControlRequest(c, req)
		} else {
			c.queueControlDeny(env.RequestID, "no permission handler attached")
		}
	case "stream_event":
		if c.cfg.OnStreamEvent != nil {
			c.cfg.OnStreamEvent(c, append(json.RawMessage(nil), trimmed...))
		}
	case "assistant":
		if c.cfg.OnAssistant != nil {
			c.cfg.OnAssistant(c, append(json.RawMessage(nil), trimmed...))
		}
	case "user":
		if c.cfg.OnUser != nil {
			c.cfg.OnUser(c, append(json.RawMessage(nil), trimmed...))
		}
	case "result":
		if c.cfg.OnResult != nil {
			c.cfg.OnResult(c, parseResultEnvelope(trimmed))
		}
	case "system":
		if c.cfg.OnSystem != nil {
			c.cfg.OnSystem(c, head.Subtype, append(json.RawMessage(nil), trimmed...))
		}
	}
}

// readBoundedLine reads one newline-delimited line up to maxBytes, discarding any
// oversized tail cleanly so huge single lines never abort the stream reader.
func readBoundedLine(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var buf []byte
	oversized := false
	for {
		chunk, isPrefix, err := r.ReadLine()
		if len(chunk) > 0 && !oversized {
			if len(buf)+len(chunk) > maxBytes {
				oversized = true
				buf = nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		if err != nil {
			if oversized {
				return nil, err
			}
			return buf, err
		}
		if !isPrefix {
			if oversized {
				return nil, nil
			}
			return buf, nil
		}
	}
}
