package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/warmdev/modex/internal/opencode"
)

func TestOpenCodeTurnControl(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/api/session/ses_1/interrupt" {
			_, _ = w.Write([]byte(`{"interrupted":true}`))
			return
		}
		if r.URL.Path == "/api/session/ses_1/prompt" {
			_, _ = w.Write([]byte(`{"data":{"id":"followup","type":"user"}}`))
			return
		}
		t.Errorf("unexpected request %s", r.URL.Path)
	}))
	defer server.Close()
	synth := opencode.NewSynthesizer("/work", nil)
	client := opencode.NewClient(server.URL, server.Client(), "/work")
	synth.StartTurn("ses_1", "turn_1", "/work")
	for _, method := range []string{"turn/interrupt", "turn/steer"} {
		_, err := openCodeTurnCall(context.Background(), client, synth, method, map[string]any{"sessionID": "ses_1", "turnID": "stale", "text": "follow up"}, nil)
		if err == nil || requests.Load() != 0 {
			t.Fatalf("%s stale: err=%v requests=%d", method, err, requests.Load())
		}
	}
	raw, err := openCodeTurnCall(context.Background(), client, synth, "turn/steer", map[string]any{"sessionID": "ses_1", "turnID": "turn_1", "text": "follow up"}, nil)
	if err != nil || string(raw) != `{"turn":{"id":"turn_1","status":"inProgress"},"userMessageId":"followup"}` || synth.TurnID("ses_1") != "turn_1" {
		t.Fatalf("steer: raw=%s err=%v turn=%s", raw, err, synth.TurnID("ses_1"))
	}
	_, err = openCodeTurnCall(context.Background(), client, synth, "turn/interrupt", map[string]any{"sessionID": "ses_1", "turnID": "turn_1"}, nil)
	if err != nil || requests.Load() != 2 {
		t.Fatalf("interrupt: err=%v requests=%d", err, requests.Load())
	}
	synth.Handle("session.idle", json.RawMessage(`{"sessionID":"ses_1"}`))
	for _, method := range []string{"turn/interrupt", "turn/steer"} {
		_, err := openCodeTurnCall(context.Background(), client, synth, method, map[string]any{"sessionID": "ses_1", "turnID": "turn_1", "text": "follow up"}, nil)
		if err == nil || requests.Load() != 2 {
			t.Fatalf("%s completed: err=%v requests=%d", method, err, requests.Load())
		}
	}
}

func TestOpenCodeDelayedInterruptDoesNotMarkReplacementTurn(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		_, _ = w.Write([]byte(`{"interrupted":true}`))
	}))
	defer server.Close()
	events := make(chan json.RawMessage, 4)
	synth := opencode.NewSynthesizer("/work", func(method string, params json.RawMessage) {
		if method == "turn/completed" {
			events <- params
		}
	})
	client := opencode.NewClient(server.URL, server.Client(), "/work")
	synth.StartTurn("ses_1", "turn_1", "/work")
	done := make(chan error, 1)
	go func() {
		_, err := openCodeTurnCall(context.Background(), client, synth, "turn/interrupt", map[string]any{"sessionID": "ses_1", "turnID": "turn_1"}, nil)
		done <- err
	}()
	<-entered
	synth.Handle("session.idle", json.RawMessage(`{"sessionID":"ses_1"}`))
	synth.StartTurn("ses_1", "turn_2", "/work")
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	synth.Handle("session.idle", json.RawMessage(`{"sessionID":"ses_1"}`))
	<-events
	var completed struct {
		Turn struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"turn"`
	}
	raw := <-events
	if err := json.Unmarshal(raw, &completed); err != nil || completed.Turn.ID != "turn_2" || completed.Turn.Status != "completed" {
		t.Fatalf("replacement completion=%s err=%v", raw, err)
	}
}

func TestOpenCodeTurnControlRecoversUntrackedAndIdleInterrupt(t *testing.T) {
	var interruptResponse atomic.Bool
	interruptResponse.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/session/ses_untracked/message":
			_, _ = w.Write([]byte(`{"data":[{"id":"u1","type":"user","text":"stuck"}]}`))
		case "/api/session/ses_untracked/interrupt":
			if interruptResponse.Load() {
				_, _ = w.Write([]byte(`{"interrupted":true}`))
			} else {
				_, _ = w.Write([]byte(`{"interrupted":false}`))
			}
		case "/api/session/ses_idle/interrupt":
			_, _ = w.Write([]byte(`{"interrupted":false}`))
		case "/api/session/ses_idle":
			_, _ = w.Write([]byte(`{"data":{"id":"ses_idle","outcome":"failed","location":{"directory":"/work"},"time":{"created":1,"updated":5,"busy":2,"idle":5}}}`))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer server.Close()

	events := make(chan json.RawMessage, 8)
	synth := opencode.NewSynthesizer("/work", func(method string, params json.RawMessage) {
		if method == "turn/completed" {
			events <- params
		}
	})
	client := opencode.NewClient(server.URL, server.Client(), "/work")

	// Untracked post-restart session: Stop forwards to /interrupt and emits turn/completed.
	if _, err := openCodeTurnCall(context.Background(), client, synth, "turn/interrupt", map[string]any{"sessionID": "ses_untracked", "turnID": "u1"}, nil); err != nil {
		t.Fatalf("untracked interrupt failed: %v", err)
	}
	var completed struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"turn"`
	}
	raw := <-events
	if err := json.Unmarshal(raw, &completed); err != nil || completed.ThreadID != "ses_untracked" || completed.Turn.ID != "u1" || completed.Turn.Status != "interrupted" {
		t.Fatalf("untracked completion=%s err=%v", raw, err)
	}
	// Repeat interrupt on the now-completed untracked turn is rejected cleanly.
	if _, err := openCodeTurnCall(context.Background(), client, synth, "turn/interrupt", map[string]any{"sessionID": "ses_untracked", "turnID": "u1"}, nil); err == nil {
		t.Fatal("expected repeat interrupt on completed untracked turn to fail")
	}

	// Tracked session where OpenCode already went idle: interrupted=false closes turn.
	synth.StartTurn("ses_idle", "t1", "/work")
	if _, err := openCodeTurnCall(context.Background(), client, synth, "turn/interrupt", map[string]any{"sessionID": "ses_idle", "turnID": "t1"}, nil); err != nil {
		t.Fatalf("idle interrupt failed: %v", err)
	}
	raw = <-events
	if err := json.Unmarshal(raw, &completed); err != nil || completed.ThreadID != "ses_idle" || completed.Turn.ID != "t1" || completed.Turn.Status != "completed" {
		t.Fatalf("idle completion=%s err=%v", raw, err)
	}
	if _, active := synth.ActiveTurn("ses_idle"); active {
		t.Fatal("expected ses_idle to be inactive")
	}
}
