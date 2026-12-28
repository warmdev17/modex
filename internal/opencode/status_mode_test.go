package opencode

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/bridge"
)

func TestThreadsStatusProjectsContextUsageModesAndLimits(t *testing.T) {
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_1","projectID":"p","agent":"","model":{"id":"deepseek-v4-pro","providerID":"opencode-go","variant":"high"},"tokens":{"input":12000,"output":2000,"reasoning":500,"cache":{"read":3000,"write":500}},"location":{"directory":"/work"}}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/agent":
			if r.URL.Query().Get("location[directory]") != "/work" {
				t.Errorf("unexpected agent query: %q", r.URL.RawQuery)
			}
			jsonResponse(w, http.StatusOK, `{"data":[
				{"id":"builder","name":"builder","mode":"primary","hidden":false,"description":"Lead builder"},
				{"id":"build","name":"Build","mode":"primary","hidden":false,"description":"Default build"},
				{"id":"plan","name":"Plan","mode":"primary","hidden":false,"description":"Read-only planner"},
				{"id":"explore","name":"Explore","mode":"subagent","hidden":false,"description":"Subagent"},
				{"id":"title","name":"Title","mode":"primary","hidden":true,"description":"Hidden"}
			]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/config":
			jsonResponse(w, http.StatusOK, `[{"type":"document","info":{"default_agent":"builder"}}]`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/context":
			jsonResponse(w, http.StatusOK, `{"data":[
				{"id":"u1","type":"user","text":"hi"},
				{"id":"a1","type":"assistant","tokens":{"input":4000,"output":500,"reasoning":100,"cache":{"read":1000,"write":200}}},
				{"id":"a2","type":"assistant","tokens":{"input":6000,"output":800,"reasoning":200,"cache":{"read":2000,"write":0}}}
			]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/model":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"deepseek-v4-pro","modelID":"deepseek-v4-pro","providerID":"opencode-go","limit":{"context":128000}}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/experimental/usage/limits":
			jsonResponse(w, http.StatusOK, `{"data":{"go":{"rolling":{"percent":25,"limited":false,"resetsAt":1800000000000},"weekly":{"percent":40,"limited":false,"resetsAt":1800500000000}}}}`)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), "/work")
	raw, err := runCommand(t, client, "/work", "threads/status", map[string]any{"thread_id": "ses_1", "force_reload": true})
	if err != nil {
		t.Fatalf("threads/status failed: %v", err)
	}
	var res struct {
		Session struct {
			Model          string              `json:"model"`
			Effort         string              `json:"effort"`
			Mode           string              `json:"collaboration_mode"`
			AvailableModes []primaryModeOption `json:"available_modes"`
		} `json:"session"`
		TokenUsage struct {
			Last               map[string]int64 `json:"last"`
			Total              map[string]int64 `json:"total"`
			ModelContextWindow int64            `json:"modelContextWindow"`
		} `json:"token_usage"`
		RateLimits struct {
			LimitID   string `json:"limitId"`
			PlanType  string `json:"planType"`
			Primary   struct {
				UsedPercent        float64 `json:"usedPercent"`
				WindowDurationMins int64   `json:"windowDurationMins"`
				ResetsAt           int64   `json:"resetsAt"`
			} `json:"primary"`
			Secondary struct {
				UsedPercent        float64 `json:"usedPercent"`
				WindowDurationMins int64   `json:"windowDurationMins"`
				ResetsAt           int64   `json:"resetsAt"`
			} `json:"secondary"`
		} `json:"rate_limits"`
	}
	encoded, _ := json.Marshal(raw)
	if err := json.Unmarshal(encoded, &res); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if res.Session.Mode != "builder" {
		t.Fatalf("mode = %q, want builder", res.Session.Mode)
	}
	if len(res.Session.AvailableModes) != 3 || res.Session.AvailableModes[0].ID != "builder" || res.Session.AvailableModes[2].ID != "plan" {
		t.Fatalf("available_modes = %+v", res.Session.AvailableModes)
	}
	if res.TokenUsage.Last["totalTokens"] != 9000 || res.TokenUsage.Total["totalTokens"] != 18000 || res.TokenUsage.ModelContextWindow != 128000 {
		t.Fatalf("token_usage = %+v", res.TokenUsage)
	}
	if res.RateLimits.LimitID != "opencode" || res.RateLimits.Primary.UsedPercent != 25 || res.RateLimits.Primary.ResetsAt != 1800000000 || res.RateLimits.Secondary.WindowDurationMins != 10080 {
		t.Fatalf("rate_limits = %+v", res.RateLimits)
	}
}

func TestThreadsStatusEmptyTokensUnavailableAndMissingLimitsNonFatal(t *testing.T) {
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch r.URL.Path {
		case "/api/session/ses_empty":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_empty","tokens":{"input":0,"output":0,"reasoning":0,"cache":{"read":0,"write":0}},"location":{"directory":"/work"}}}`)
		case "/api/agent":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"build","name":"Build","mode":"primary","hidden":false},{"id":"plan","name":"Plan","mode":"primary","hidden":false}]}`)
		case "/api/config":
			jsonResponse(w, http.StatusOK, `[]`)
		case "/api/session/ses_empty/context":
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		case "/api/experimental/usage/limits":
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), "/work")
	raw, err := runCommand(t, client, "/work", "threads/status", map[string]any{"thread_id": "ses_empty"})
	if err != nil {
		t.Fatalf("threads/status failed: %v", err)
	}
	result := raw.(map[string]any)
	if result["token_usage"] != nil {
		t.Fatalf("expected nil token_usage for empty session, got %#v", result["token_usage"])
	}
	if result["rate_limits"] != nil {
		t.Fatalf("expected nil rate_limits when endpoint 404s, got %#v", result["rate_limits"])
	}
	sess := result["session"].(map[string]any)
	if sess["collaboration_mode"] != "build" {
		t.Fatalf("expected fallback build mode, got %#v", sess["collaboration_mode"])
	}
}

func TestThreadsModeSwitchesPrimaryAgentAndRejectsInvalidOrBusy(t *testing.T) {
	activeAgent := "build"
	activeProvider := "opencode-go"
	activeModel := "deepseek-v4-pro"
	modelSwitches := 0
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_1","agent":"`+activeAgent+`","model":{"id":"`+activeModel+`","providerID":"`+activeProvider+`"},"location":{"directory":"/work"}}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/agent":
			jsonResponse(w, http.StatusOK, `{"data":[
				{"id":"build","name":"Build","mode":"primary","hidden":false},
				{"id":"plan","name":"Plan","mode":"primary","hidden":false},
				{"id":"quick-answer","name":"quick-answer","mode":"primary","hidden":false,"model":{"id":"deepseek-v4.1-flash","providerID":"opencode-go"}},
				{"id":"explore","name":"Explore","mode":"subagent","hidden":false},
				{"id":"title","name":"Title","mode":"primary","hidden":true}
			]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/agent":
			var req struct {
				Agent string `json:"agent"`
			}
			if err := json.Unmarshal([]byte(body), &req); err != nil {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			activeAgent = req.Agent
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/model":
			var req struct {
				Model struct {
					ID         string `json:"id"`
					ProviderID string `json:"providerID"`
				} `json:"model"`
			}
			if err := json.Unmarshal([]byte(body), &req); err != nil {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			activeProvider = req.Model.ProviderID
			activeModel = req.Model.ID
			modelSwitches++
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), "/work")

	// Switch to custom primary agent with bound model -> updates BOTH agent and session model
	res, err := runCommand(t, client, "/work", "threads/mode", map[string]any{"thread_id": "ses_1", "mode": "quick-answer"})
	if err != nil {
		t.Fatalf("threads/mode quick-answer failed: %v", err)
	}
	sess := res.(map[string]any)
	if sess["collaboration_mode"] != "quick-answer" || sess["model"] != "opencode-go/deepseek-v4.1-flash" || modelSwitches != 1 {
		t.Fatalf("mode=%#v model=%#v modelSwitches=%d", sess["collaboration_mode"], sess["model"], modelSwitches)
	}
	modes := sess["available_modes"].([]primaryModeOption)
	if len(modes) != 3 || modes[2].Model != "opencode-go/deepseek-v4.1-flash" {
		t.Fatalf("expected bound model on quick-answer option, got %+v", modes)
	}

	// Switch to primary agent with model=null -> updates ONLY agent, preserves existing session model
	res, err = runCommand(t, client, "/work", "threads/mode", map[string]any{"thread_id": "ses_1", "mode": "plan"})
	if err != nil {
		t.Fatalf("threads/mode plan failed: %v", err)
	}
	sess = res.(map[string]any)
	if sess["collaboration_mode"] != "plan" || sess["model"] != "opencode-go/deepseek-v4.1-flash" || modelSwitches != 1 {
		t.Fatalf("plan switch unexpectedly changed model: mode=%#v model=%#v modelSwitches=%d", sess["collaboration_mode"], sess["model"], modelSwitches)
	}

	// Reject subagent and hidden agents
	for _, bad := range []string{"explore", "title", "nonexistent", ""} {
		if _, err := runCommand(t, client, "/work", "threads/mode", map[string]any{"thread_id": "ses_1", "mode": bad}); err == nil {
			t.Fatalf("expected error for invalid agent %q", bad)
		}
	}

	// Reject while turn is active
	synth := NewSynthesizer("/work", nil)
	synth.StartTurn("ses_1", "u1", "/work")
	params, _ := json.Marshal(map[string]any{"thread_id": "ses_1", "mode": "plan"})
	_, err = handleEvents(context.Background(), "/work", bridge.Command{Method: "threads/mode", Params: params}, client.Call, nil, synth)
	if err == nil || !strings.Contains(err.Error(), "active") {
		t.Fatalf("expected active-turn rejection, got %v", err)
	}
}

func TestSynthesizerEmitsLiveUsageAndSettingsWhenIdleAndOnReconcile(t *testing.T) {
	var events []struct {
		method string
		params map[string]any
	}
	synth := NewSynthesizer("/work", func(method string, raw json.RawMessage) {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		events = append(events, struct {
			method string
			params map[string]any
		}{method, p})
	})
	synth.ContextWindow = func(sid string) int64 {
		if sid == "ses_1" {
			return 200000
		}
		return 0
	}
	var remembered string
	synth.OnModelSelected = func(sid, provider, model string) {
		remembered = sid + ":" + provider + "/" + model
	}

	// Idle session agent & model selection + step usage + compaction
	synth.Handle("session.agent.selected", json.RawMessage(`{"sessionID":"ses_1","agent":"plan","previous":"build"}`))
	synth.Handle("session.model.selected", json.RawMessage(`{"sessionID":"ses_1","model":{"providerID":"opencode-go","id":"deepseek-v4-pro","variant":"high"}}`))
	synth.Handle("session.step.ended", json.RawMessage(`{"sessionID":"ses_1","tokens":{"input":5000,"output":1000,"reasoning":0,"cache":{"read":2000,"write":0}}}`))
	synth.Handle("session.compaction.ended", json.RawMessage(`{"sessionID":"ses_1"}`))

	if remembered != "ses_1:opencode-go/deepseek-v4-pro" {
		t.Fatalf("OnModelSelected got %q", remembered)
	}
	if len(events) != 4 {
		t.Fatalf("expected 4 events, got %d: %+v", len(events), events)
	}
	if events[0].method != "thread/settings/updated" {
		t.Fatalf("event[0] = %+v", events[0])
	}
	if events[1].method != "thread/settings/updated" {
		t.Fatalf("event[1] = %+v", events[1])
	}
	if events[2].method != "thread/tokenUsage/updated" {
		t.Fatalf("event[2] = %+v", events[2])
	}
	tu := events[2].params["tokenUsage"].(map[string]any)
	if tu["modelContextWindow"].(float64) != 200000 || tu["last"].(map[string]any)["totalTokens"].(float64) != 8000 {
		t.Fatalf("unexpected tokenUsage: %+v", tu)
	}
	if events[3].method != "thread/tokenUsage/updated" || events[3].params["tokenUsage"] != nil {
		t.Fatalf("expected nil tokenUsage after compaction, got %+v", events[3])
	}

	// Reconcile emits token usage when assistant message tokens change
	events = nil
	synth.StartTurn("ses_1", "u1", "/work")
	synth.Reconcile(
		session{ID: "ses_1", Tokens: &tokenUsage{Input: 10000, Output: 500}},
		[]message{
			{ID: "u1", Type: "user", Text: "hi"},
			{ID: "a1", Type: "assistant", Tokens: &tokenUsage{Input: 4000, Output: 500}},
		},
	)
	foundUsage := false
	for _, ev := range events {
		if ev.method == "thread/tokenUsage/updated" {
			foundUsage = true
		}
	}
	if !foundUsage {
		t.Fatalf("expected reconcile to emit thread/tokenUsage/updated, got %+v", events)
	}
}

func TestRouterStatusAndModeRewriteThreadIDAndCapabilities(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ws, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := openRegistry(ws)
	if err != nil {
		t.Fatal(err)
	}
	chat, err := reg.add("ses_1", ws, "", true)
	if err != nil {
		t.Fatal(err)
	}
	activeAgent := "build"
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"id": "ses_1", "agent": activeAgent,
				"model":    map[string]any{"id": "m1", "providerID": "p1"},
				"location": map[string]any{"directory": ws},
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/agent":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"build","name":"Build","mode":"primary","hidden":false},{"id":"plan","name":"Plan","mode":"primary","hidden":false}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/config":
			jsonResponse(w, http.StatusOK, `[]`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_1/context":
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/model":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"m1","modelID":"m1","providerID":"p1","limit":{"context":64000}}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/experimental/usage/limits":
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_1/agent":
			var req struct{ Agent string `json:"agent"` }
			_ = json.Unmarshal([]byte(body), &req)
			activeAgent = req.Agent
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			jsonResponse(w, http.StatusOK, `{"version":"2.4.3"}`)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), ws)
	synth := NewSynthesizer(ws, nil)
	router := &Router{
		cwd:      ws,
		registry: reg,
		workspaces: map[string]*managedWorkspace{
			ws: {client: client, synth: synth, decisions: NewDecisions(ws, nil, synth.TurnID, nil)},
		},
	}

	readiness := router.Readiness(context.Background(), ws)
	caps := strings.Join(readiness["capabilities"].([]string), ",")
	if readiness["ready"] != true || !strings.Contains(caps, "session_status") || !strings.Contains(caps, "plan_mode") {
		t.Fatalf("unexpected readiness: %+v", readiness)
	}

	statusParams, _ := json.Marshal(map[string]any{"thread_id": chat.ID})
	statusRaw, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/status", Params: statusParams}, nil)
	if !handled || err != nil {
		t.Fatalf("threads/status: handled=%v err=%v", handled, err)
	}
	sess := statusRaw.(map[string]any)["session"].(map[string]any)
	thread := sess["thread"].(map[string]any)
	if thread["id"] != chat.ID || thread["agent"] != "opencode" || sess["collaboration_mode"] != "build" {
		t.Fatalf("unexpected status thread/session: %+v", sess)
	}

	modeParams, _ := json.Marshal(map[string]any{"thread_id": chat.ID, "mode": "plan"})
	modeRaw, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/mode", Params: modeParams}, nil)
	if !handled || err != nil {
		t.Fatalf("threads/mode: handled=%v err=%v", handled, err)
	}
	modeSess := modeRaw.(map[string]any)
	modeThread := modeSess["thread"].(map[string]any)
	if modeThread["id"] != chat.ID || modeThread["agent"] != "opencode" || modeSess["collaboration_mode"] != "plan" {
		t.Fatalf("unexpected mode session: %+v", modeSess)
	}

	// Verify Router.emitEvent rewrites thread/tokenUsage/updated and thread/settings/updated threadId
	var emitted []map[string]any
	router.setEmit(func(_ string, raw json.RawMessage) {
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		emitted = append(emitted, m)
	})
	router.emitEvent(ws, "thread/tokenUsage/updated", json.RawMessage(`{"threadId":"ses_1","tokenUsage":{"last":{"totalTokens":100}}}`))
	router.emitEvent(ws, "thread/settings/updated", json.RawMessage(`{"threadId":"ses_1","threadSettings":{"collaborationMode":{"mode":"plan"}}}`))
	if len(emitted) != 2 || emitted[0]["threadId"] != chat.ID || emitted[1]["threadId"] != chat.ID {
		t.Fatalf("expected rewritten threadId %q, got %+v", chat.ID, emitted)
	}

	// Reject mode switch while a decision is pending on the session
	router.workspaces[ws].decisions.Reconcile("ses_1", ws, json.RawMessage(`{"data":[{"id":"req_1","sessionID":"ses_1","action":"write"}]}`))
	if _, _, err := router.Handle(context.Background(), bridge.Command{Method: "threads/mode", Params: modeParams}, nil); err == nil || !strings.Contains(err.Error(), "decision") {
		t.Fatalf("expected pending-decision rejection, got %v", err)
	}
}

func TestClientListAgentsRetriesColdCatalogAndCompactionBoundaryStopsReconcile(t *testing.T) {
	calls := 0
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch r.URL.Path {
		case "/api/agent":
			calls++
			if calls == 1 {
				jsonResponse(w, http.StatusOK, `{"data":[]}`)
				return
			}
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"build","name":"Build","mode":"primary","hidden":false},{"id":"plan","name":"Plan","mode":"primary","hidden":false}]}`)
		case "/api/session/ses_busy":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_busy","location":{"directory":"/work"},"time":{"created":1,"updated":2,"busy":200,"idle":100}}}`)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), "/work")
	agents, err := client.ListAgents(context.Background())
	if err != nil || len(agents) != 2 || calls != 2 {
		t.Fatalf("ListAgents retry: calls=%d agents=%+v err=%v", calls, agents, err)
	}

	// Externally busy session rejects threads/mode
	if _, err := runCommand(t, client, "/work", "threads/mode", map[string]any{"thread_id": "ses_busy", "mode": "plan"}); err == nil || !strings.Contains(err.Error(), "active") {
		t.Fatalf("expected externally busy rejection, got %v", err)
	}

	// session.usage.updated emits cumulative tokens and compaction boundary prevents resurrecting pre-compaction context
	var events []struct {
		method string
		params map[string]any
	}
	synth := NewSynthesizer("/work", func(method string, raw json.RawMessage) {
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		events = append(events, struct {
			method string
			params map[string]any
		}{method, m})
	})
	synth.ContextWindow = func(string) int64 { return 128000 }
	synth.Handle("session.usage.updated", json.RawMessage(`{"sessionID":"ses_1","tokens":{"input":9000,"output":1000,"reasoning":0,"cache":{"read":0,"write":0}}}`))
	if len(events) != 1 || events[0].method != "thread/tokenUsage/updated" {
		t.Fatalf("expected session.usage.updated emission, got %+v", events)
	}
	events = nil
	synth.StartTurn("ses_1", "u1", "/work")
	synth.Handle("session.compaction.ended", json.RawMessage(`{"sessionID":"ses_1"}`))
	events = nil
	// Reconcile sees pre-compaction assistant a1 followed by completed compaction message — must NOT re-emit a1's last tokens!
	synth.Reconcile(
		session{ID: "ses_1"},
		[]message{
			{ID: "u1", Type: "user", Text: "hi"},
			{ID: "a1", Type: "assistant", Tokens: &tokenUsage{Input: 80000, Output: 5000}},
			{ID: "c1", Type: "compaction", Status: "completed"},
		},
	)
	for _, ev := range events {
		if ev.method == "thread/tokenUsage/updated" {
			t.Fatalf("reconcile resurrected pre-compaction tokens after compaction boundary: %+v", ev)
		}
	}
}

func TestReconcileEmitsTokenUsageBeforeTurnCompleted(t *testing.T) {
	var methods []string
	synth := NewSynthesizer("/work", func(method string, _ json.RawMessage) {
		methods = append(methods, method)
	})
	synth.ContextWindow = func(string) int64 { return 200_000 }
	synth.StartTurn("ses_order", "u1", "/work")
	methods = nil

	ts := int64(9999)
	var ses session
	ses.ID = "ses_order"
	ses.Time.Idle = &ts
	ses.Tokens = &tokenUsage{Input: 10_000, Output: 2_000}
	ses.Tokens.Cache.Read = 8_000
	var assistantMsg message
	assistantMsg.ID = "a1"
	assistantMsg.Type = "assistant"
	assistantMsg.Text = "Done"
	assistantMsg.Tokens = &tokenUsage{Input: 5_000, Output: 1_000}
	assistantMsg.Time.Completed = &ts

	var userMsg message
	userMsg.ID = "u1"
	userMsg.Type = "user"
	userMsg.Text = "hi"
	userMsg.Time.Created = 9_000

	synth.Reconcile(ses, []message{
		userMsg,
		assistantMsg,
	})

	usageIdx, completeIdx := -1, -1
	for i, m := range methods {
		if m == "thread/tokenUsage/updated" && usageIdx == -1 {
			usageIdx = i
		}
		if m == "turn/completed" && completeIdx == -1 {
			completeIdx = i
		}
	}
	if usageIdx == -1 || completeIdx == -1 || usageIdx > completeIdx {
		t.Fatalf("expected thread/tokenUsage/updated strictly before turn/completed, got order=%v", methods)
	}
}

