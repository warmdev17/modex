//go:build linux

// Linux pipe sizing makes the cross-session write race deterministic.
package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestNativeQuestionBoundaryCollision(t *testing.T) {
	for _, kind := range []string{"unknown", "badpermission"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			handler := func(QuestionRequest) bool { return true }
			permission := func(PermissionRequest) bool { return true }
			c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestNativeQuestionBoundaryChild$"}, t.TempDir(), append(os.Environ(), "MODEX_QUESTION_BOUNDARY="+kind), nil, permission, handler)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			id, err := c.NewSession(ctx)
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Prompt(ctx, id, "test-turn", "fixture")
			if err == nil {
				t.Errorf("colliding ID elicited a JSON-RPC reply without a user answer")
			}
		})
	}
}
func TestNativeQuestionBoundaryChild(t *testing.T) {
	kind := os.Getenv("MODEX_QUESTION_BOUNDARY")
	if kind == "" {
		return
	}
	s := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	send := func(m map[string]any) { m["jsonrpc"] = "2.0"; _ = enc.Encode(m) }
	var pid json.RawMessage
	for s.Scan() {
		var msg struct {
			Method string
			ID     json.RawMessage
		}
		if json.Unmarshal(s.Bytes(), &msg) != nil {
			os.Exit(1)
		}
		switch msg.Method {
		case "initialize":
			send(map[string]any{"id": msg.ID, "result": json.RawMessage(`{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server","version":"1.5.17"}}`)})
		case "session/new":
			send(map[string]any{"id": msg.ID, "result": map[string]string{"sessionId": "sid"}})
		case "session/prompt":
			pid = msg.ID
			form := map[string]any{"id": "X", "method": "elicitation/create", "params": map[string]any{"mode": "form", "sessionId": "sid", "message": "Question", "requestedSchema": json.RawMessage(fixtureFormSchema)}}
			if kind == "rejectpipe" {
				_ = os.Stdin.Close()
				send(map[string]any{"id": "X", "method": "elicitation/create", "params": map[string]any{"mode": "url"}})
				time.Sleep(30 * time.Second)
				os.Exit(1)
			}
			if kind == "queued-reject" {
				guard := map[string]any{"id": "guard", "method": "elicitation/create", "params": form["params"]}
				send(guard)
				send(map[string]any{"id": "X", "method": "elicitation/create", "params": map[string]any{"mode": "url"}})
			}
			send(form)
			if kind == "unknown" {
				send(map[string]any{"id": "X", "method": "other", "params": map[string]any{}})
			}
			if kind == "badpermission" {
				send(map[string]any{"id": "X", "method": "session/request_permission", "params": []any{}})
			}
		case "":
			if string(msg.ID) == `"X"` {
				send(map[string]any{"id": pid, "result": map[string]string{"stopReason": "end_turn"}})
			}
		}
	}
	os.Exit(0)
}

func TestNativeQuestionBoundaryRejectPipe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestNativeQuestionBoundaryChild$"}, t.TempDir(), append(os.Environ(), "MODEX_QUESTION_BOUNDARY=rejectpipe"), nil, nil, func(QuestionRequest) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, e := c.Prompt(ctx, id, "turn", "prompt"); done <- e }()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("broken transport returned success")
		}
	case <-time.After(time.Second):
		t.Error("native reject write failed but active prompt still pending")
	}
}

func TestNativeQuestionBoundaryInFlightIdentity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	root := t.TempDir()
	requests := make(chan QuestionRequest, 3)
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestNativeQuestionInFlightChild$"}, root, append(os.Environ(), "MODEX_QUESTION_INFLIGHT="+root), nil, nil, func(q QuestionRequest) bool { requests <- q; return true })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	a, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	aDone := make(chan error, 1)
	go func() { _, e := c.Prompt(ctx, a, "turn-a", "A"); aDone <- e }()
	go func() { _, _ = c.Prompt(ctx, b, "turn-b", "B") }()
	var req QuestionRequest
	select {
	case req = <-requests:
	case <-ctx.Done():
		t.Fatal("missing A form")
	}
	ans, err := req.ParseAnswer(json.RawMessage(`{"answers":{"q":{"answers":["` + strings.Repeat("<", 4096) + `"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	wrote := make(chan error, 1)
	go func() { wrote <- c.ReplyQuestion(ctx, req.ID, ans) }()
	for c.QuestionPending(req.ID) {
		if ctx.Err() != nil {
			t.Fatal("answer wasn't consumed")
		}
		time.Sleep(time.Millisecond)
	}
	if e := os.WriteFile(filepath.Join(root, "finishA"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	select {
	case e := <-aDone:
		if e != nil {
			t.Fatal(e)
		}
	case <-ctx.Done():
		t.Fatal("A did not finish")
	}
	select {
	case <-wrote:
		t.Fatal("could not hold native write")
	default:
	}
	if e := os.WriteFile(filepath.Join(root, "askB"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	select {
	case r := <-requests:
		if r.SessionID == b {
			t.Error("B admitted same native ID while A answer still writing")
		}
	case <-time.After(250 * time.Millisecond):
	}
	_ = os.WriteFile(filepath.Join(root, "read"), nil, 0600)
}
func TestNativeQuestionInFlightChild(t *testing.T) {
	root := os.Getenv("MODEX_QUESTION_INFLIGHT")
	if root == "" {
		return
	}
	_, _, errNo := syscall.Syscall(syscall.SYS_FCNTL, 0, syscall.F_SETPIPE_SZ, 4096)
	if errNo != 0 {
		os.Exit(2)
	}
	s := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	send := func(m map[string]any) { m["jsonrpc"] = "2.0"; _ = enc.Encode(m) }
	form := func(sid string) {
		send(map[string]any{"id": "same", "method": "elicitation/create", "params": map[string]any{"mode": "form", "sessionId": sid, "message": "Question", "requestedSchema": json.RawMessage(`{"type":"object","properties":{"q":{"type":"string","title":"Q"}}}`)}})
	}
	wait := func(name string) {
		for {
			if _, e := os.Stat(filepath.Join(root, name)); e == nil {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}
	sessions := 0
	prompts := map[string]json.RawMessage{}
	for s.Scan() {
		var msg struct {
			Method string
			ID     json.RawMessage
			Params struct{ SessionID string }
		}
		if json.Unmarshal(s.Bytes(), &msg) != nil {
			os.Exit(1)
		}
		switch msg.Method {
		case "initialize":
			send(map[string]any{"id": msg.ID, "result": json.RawMessage(`{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server","version":"1.5.17"}}`)})
		case "session/new":
			sessions++
			send(map[string]any{"id": msg.ID, "result": map[string]string{"sessionId": fmt.Sprint(sessions)}})
		case "session/prompt":
			prompts[msg.Params.SessionID] = msg.ID
			if len(prompts) == 2 {
				form("1")
				wait("finishA")
				send(map[string]any{"id": prompts["1"], "result": map[string]string{"stopReason": "end_turn"}})
				wait("askB")
				form("2")
				wait("read")
			}
		}
	}
	os.Exit(0)
}

func TestNativeQuestionBoundaryQueuedReject(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	hold := make(chan struct{})
	defer close(hold)
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestNativeQuestionBoundaryChild$"}, t.TempDir(), append(os.Environ(), "MODEX_QUESTION_BOUNDARY=queued-reject"), nil, nil, func(q QuestionRequest) bool { <-hold; return true })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = c.Prompt(ctx, id, "test-turn", "fixture") }()
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		for _, p := range c.questions {
			if string(p.nativeID) == `"X"` {
				c.mu.Unlock()
				t.Fatal("admitted X form while rejection of earlier X is queued behind a held callback")
			}
		}
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return
		}
		time.Sleep(time.Millisecond)
	}
}
