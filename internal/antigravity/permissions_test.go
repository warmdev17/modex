package antigravity

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/bridge"
)

func TestPermissionCannotBindRetiredClientMetadata(t *testing.T) {
	workspace := t.TempDir()
	source, current := new(acp.Client), new(acp.Client)
	r := &Router{clients: map[string]*acp.Client{workspace: current}, chats: map[string]*chat{"agy:fixture": {record: record{ID: "agy:fixture", Native: "native", Workspace: workspace}, active: "turn"}}, pending: map[string]pending{}}
	if r.permission(workspace, &source, acp.PermissionRequest{ID: "1", SessionID: "native", TurnID: "turn", AllowOption: "yes", DenyOption: "no"}) {
		t.Fatal("permission was accepted without matching live source and pending native request")
	}
	if len(r.pending) != 0 {
		t.Fatal("stale permission metadata retained")
	}
}

func TestPermissionAdmissionReplayResponseAndRetirement(t *testing.T) {
	t.Setenv("MODEX_ROUTER_PERMISSION_CONTEXT", "1")
	root, bin, _ := stage3RouterFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var r *Router
	var source *acp.Client
	requests := make(chan acp.PermissionRequest, 2)
	client, err := acp.StartWithEnvironment(ctx, bin, root, os.Environ(), nil, func(p acp.PermissionRequest) bool {
		accepted := r.permission(root, &source, p)
		requests <- p
		return accepted
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	source = client
	native, err := client.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan struct {
		method string
		raw    json.RawMessage
	}, 8)
	c := &chat{record: record{ID: "agy:fixture", Native: native, Workspace: root}, active: "turn", admitting: true, emit: func(m string, b json.RawMessage) {
		events <- struct {
			method string
			raw    json.RawMessage
		}{m, b}
	}}
	r = &Router{clients: map[string]*acp.Client{root: client}, chats: map[string]*chat{c.ID: c}, pending: map[string]pending{}}
	done := make(chan error, 1)
	go func() { _, e := client.Prompt(ctx, native, "turn", "permission"); done <- e }()
	var request acp.PermissionRequest
	select {
	case request = <-requests:
	case <-ctx.Done():
		t.Fatal("missing native permission")
	}
	r.mu.Lock()
	var id string
	for key := range r.pending {
		id = key
	}
	staged := r.pending[id].staged
	r.mu.Unlock()
	if id == "" || !staged || len(events) != 0 {
		t.Fatal("permission escaped before turn admission")
	}
	answer := func(decision string) error {
		raw, _ := json.Marshal(map[string]any{"decision_id": id, "result": map[string]string{"decision": decision}})
		_, _, e := r.Handle(ctx, bridge.Command{Method: "decision/respond", Params: raw}, nil)
		return e
	}
	if answer("accept") == nil {
		t.Fatal("staged permission accepted an early response")
	}
	r.mu.Lock()
	c.admitting = false
	r.publishDecisionsLocked(c)
	r.mu.Unlock()
	event := <-events
	var decoded struct {
		Context struct{ Command, CWD, Kind string } `json:"context"`
	}
	if event.method != "decision/required" || json.Unmarshal(event.raw, &decoded) != nil || decoded.Context.Command != "printf fixture\nprintf done" || decoded.Context.CWD != root || decoded.Context.Kind != "execute" || strings.Contains(string(event.raw), "PRIVATE") {
		t.Fatalf("unsafe/incomplete review event: %s", event.raw)
	}
	_, _, _ = r.Handle(ctx, bridge.Command{Method: "client/attached", Params: json.RawMessage(`{"attached":true}`)}, func(m string, b json.RawMessage) {
		events <- struct {
			method string
			raw    json.RawMessage
		}{m, b}
	})
	replay := <-events
	if replay.method != "decision/required" || string(replay.raw) != string(event.raw) {
		t.Fatal("replay changed permission identity/context")
	}
	if err = answer("accept"); err != nil {
		t.Fatal(err)
	}
	if resolved := <-events; resolved.method != "decision/resolved" {
		t.Fatal("accepted permission not resolved")
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if answer("accept") == nil {
		t.Fatal("duplicate answer accepted")
	}
	r.mu.Lock()
	c.active = "next-turn"
	r.mu.Unlock()
	go func() { _, e := client.Prompt(ctx, native, "next-turn", "permission"); done <- e }()
	select {
	case request = <-requests:
	case <-ctx.Done():
		t.Fatal("missing second permission")
	}
	<-events
	r.retire(root, client)
	if resolved := <-events; resolved.method != "decision/resolved" {
		t.Fatal("retired permission stayed visible")
	}
	if r.permission(root, &source, request) {
		t.Fatal("retired callback accepted")
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("retired prompt did not stop")
	}
}

func TestPermissionFileDiffPreviewAndAutoReviewMetadata(t *testing.T) {
	root, bin, _ := stage3RouterFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	t.Setenv("MODEX_ROUTER_PERMISSION_CONTEXT", "2")
	var r *Router
	var src *acp.Client
	reqs := make(chan acp.PermissionRequest, 1)
	var lastEvent json.RawMessage
	realClient, err := acp.StartWithEnvironment(ctx, bin, root, os.Environ(), nil, func(p acp.PermissionRequest) bool {
		ok := r.permission(root, &src, p)
		reqs <- p
		return ok
	})
	if err != nil {
		t.Fatal(err)
	}
	defer realClient.Close()
	src = realClient
	native, err := realClient.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := &chat{
		record: record{ID: "agy:perm-diff", Native: native, Workspace: root},
		active: "turn-diff",
		emit: func(method string, raw json.RawMessage) {
			if method == "decision/required" {
				lastEvent = raw
			}
		},
	}
	r = &Router{clients: map[string]*acp.Client{root: realClient}, chats: map[string]*chat{c.ID: c}, pending: map[string]pending{}}
	done := make(chan error, 1)
	go func() { _, e := realClient.Prompt(ctx, native, "turn-diff", "permission"); done <- e }()
	select {
	case <-reqs:
	case <-ctx.Done():
		t.Fatal("missing permission")
	}
	var decoded struct {
		DecisionID string `json:"decision_id"`
		Method     string `json:"method"`
		Context    struct {
			Kind               string       `json:"kind"`
			AutoReview         string       `json:"autoReview"`
			Changes            []fileChange `json:"changes"`
			AvailableDecisions []string     `json:"availableDecisions"`
		} `json:"context"`
	}
	if err := json.Unmarshal(lastEvent, &decoded); err != nil {
		t.Fatalf("unmarshal event: %v", err)
	}
	if decoded.Method != "item/fileChange/requestApproval" || decoded.Context.Kind != "edit" {
		t.Fatalf("unexpected method/kind: %s", lastEvent)
	}
	if len(decoded.Context.Changes) != 1 || !strings.Contains(decoded.Context.Changes[0].Diff, "+updated") {
		t.Fatalf("missing diff preview in context.changes: %+v", decoded.Context.Changes)
	}
	if !strings.Contains(decoded.Context.AutoReview, "non_workspace_write") || !strings.Contains(decoded.Context.AutoReview, "Outside workspace") {
		t.Fatalf("missing autoReview summary: %q", decoded.Context.AutoReview)
	}
	for _, dec := range decoded.Context.AvailableDecisions {
		if dec != "accept" && dec != "decline" {
			t.Fatalf("unexpected decision choice %q in %v", dec, decoded.Context.AvailableDecisions)
		}
	}
	// One-time "accept" works; "acceptForSession" stays rejected.
	badResp, _ := json.Marshal(map[string]any{"decision_id": decoded.DecisionID, "result": map[string]string{"decision": "acceptForSession"}})
	if _, _, err := r.Handle(ctx, bridge.Command{Method: "decision/respond", Params: badResp}, nil); err == nil {
		t.Fatal("expected acceptForSession to be rejected")
	}
	goodResp, _ := json.Marshal(map[string]any{"decision_id": decoded.DecisionID, "result": map[string]string{"decision": "accept"}})
	if _, _, err := r.Handle(ctx, bridge.Command{Method: "decision/respond", Params: goodResp}, nil); err != nil {
		t.Fatalf("accept failed: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
