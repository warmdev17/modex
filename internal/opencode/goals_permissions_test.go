package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
)

func TestOpenCodePermissionProfilesStartSwitchStatusAndGuards(t *testing.T) {
	var (
		mu          sync.Mutex
		savedRules  []permissionRule
		externBusy  bool
		patchCount  int
		createSawRO bool
	)
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/model":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"m1","providerID":"p1","limit":{"context":128000}}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/agent":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"build","name":"Build","mode":"primary","hidden":false},{"id":"plan","name":"Plan","mode":"primary","hidden":false}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/config":
			jsonResponse(w, http.StatusOK, `[]`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_perm/context":
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/experimental/usage/limits":
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			var req struct {
				Permissions []permissionRule `json:"permissions"`
			}
			_ = json.Unmarshal([]byte(body), &req)
			savedRules = req.Permissions
			if inferPermissionProfile(savedRules) == ":read-only" {
				createSawRO = true
			}
			resp, _ := json.Marshal(map[string]any{
				"data": map[string]any{
					"id":          "ses_perm",
					"agent":       "build",
					"model":       map[string]any{"providerID": "p1", "id": "m1"},
					"location":    map[string]any{"directory": "/work"},
					"permissions": savedRules,
				},
			})
			jsonResponse(w, http.StatusOK, string(resp))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/session/ses_perm":
			patchCount++
			var req struct {
				Permissions []permissionRule `json:"permissions"`
			}
			if err := json.Unmarshal([]byte(body), &req); err != nil {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			savedRules = req.Permissions
			// Real OpenCode 2.4+ returns HTTP 204 No Content with an empty body on PATCH /api/session/{id}.
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_perm":
			tObj := map[string]any{"created": 1000, "updated": 1000}
			if externBusy {
				tObj["busy"] = int64(2000)
			}
			resp, _ := json.Marshal(map[string]any{
				"data": map[string]any{
					"id":          "ses_perm",
					"agent":       "build",
					"model":       map[string]any{"providerID": "p1", "id": "m1"},
					"location":    map[string]any{"directory": "/work"},
					"permissions": savedRules,
					"time":        tObj,
				},
			})
			jsonResponse(w, http.StatusOK, string(resp))
		default:
			http.NotFound(w, r)
		}
	})

	client := NewClient(server.URL, server.Client(), "/work")

	// 1. Start session with permission_mode=read-only.
	created, err := runCommand(t, client, "/work", "threads/start", map[string]any{
		"workspace":       "/work",
		"model":           "p1/m1",
		"permission_mode": "read-only",
	})
	if err != nil {
		t.Fatalf("threads/start read-only: %v", err)
	}
	mu.Lock()
	sawRO := createSawRO
	mu.Unlock()
	if !sawRO {
		t.Fatal("expected POST /api/session to receive read-only permission ruleset")
	}
	cm := created.(map[string]any)
	if cm["permission_profile"] != ":read-only" || cm["sandbox"] != "readOnly" {
		t.Fatalf("unexpected start permission metadata: %+v", cm)
	}

	// 2. List profiles via threads/permissions (empty profile).
	listRaw, err := runCommand(t, client, "/work", "threads/permissions", map[string]any{"thread_id": "ses_perm"})
	if err != nil {
		t.Fatalf("threads/permissions list: %v", err)
	}
	profiles := listRaw.(map[string]any)["profiles"].([]PermissionProfile)
	if len(profiles) != 4 || profiles[0].ID != ":default" || profiles[3].ID != ":danger-full-access" {
		t.Fatalf("unexpected profiles: %+v", profiles)
	}

	// 3. Switch to :workspace, then :danger-full-access, then back to :default, verifying bridge.EncodeEvent.
	var settingsEvents []json.RawMessage
	emit := func(method string, raw json.RawMessage) {
		if method == "thread/settings/updated" {
			settingsEvents = append(settingsEvents, append(json.RawMessage(nil), raw...))
		}
	}
	for _, tc := range []struct {
		profile string
		sandbox string
	}{
		{":workspace", "workspaceWrite"},
		{":danger-full-access", "dangerFullAccess"},
		{":default", "workspaceWrite"},
	} {
		params, _ := json.Marshal(map[string]any{"thread_id": "ses_perm", "profile": tc.profile})
		res, err := HandleEvents(context.Background(), "/work", bridge.Command{Method: "threads/permissions", Params: params}, client.Call, emit)
		if err != nil {
			t.Fatalf("threads/permissions %s: %v", tc.profile, err)
		}
		rm := res.(map[string]any)
		if rm["permission_profile"] != tc.profile || rm["sandbox"] != tc.sandbox {
			t.Fatalf("profile %s: got %+v", tc.profile, rm)
		}
	}
	if len(settingsEvents) != 3 {
		t.Fatalf("expected 3 thread/settings/updated events, got %d", len(settingsEvents))
	}
	encoded, err := bridge.EncodeEvent("thread/settings/updated", settingsEvents[1])
	if err != nil || !strings.Contains(string(encoded), `"permission_profile":":danger-full-access"`) || !strings.Contains(string(encoded), `"sandbox":"dangerFullAccess"`) {
		t.Fatalf("bridge.EncodeEvent failed: err=%v enc=%s", err, encoded)
	}
	// Verify standalone opencode.Writer.Emit also normalizes thread/settings/updated via bridge.EncodeEvent.
	var writerBuf bytes.Buffer
	NewWriter(&writerBuf).Emit("thread/settings/updated", settingsEvents[1])
	if !strings.Contains(writerBuf.String(), `"permission_profile":":danger-full-access"`) || !strings.Contains(writerBuf.String(), `"sandbox":"dangerFullAccess"`) {
		t.Fatalf("Writer.Emit did not encode snake_case settings: %s", writerBuf.String())
	}

	// 4. Reject unknown profile & reject while externally busy.
	if _, err := runCommand(t, client, "/work", "threads/permissions", map[string]any{"thread_id": "ses_perm", "profile": ":bogus"}); err == nil {
		t.Fatal("expected unknown profile error")
	}
	mu.Lock()
	externBusy = true
	mu.Unlock()
	if _, err := runCommand(t, client, "/work", "threads/permissions", map[string]any{"thread_id": "ses_perm", "profile": ":read-only"}); err == nil {
		t.Fatal("expected error switching permissions while session is busy")
	}
	mu.Lock()
	externBusy = false
	gotPatches := patchCount
	mu.Unlock()
	if gotPatches != 3 {
		t.Fatalf("expected 3 PATCH calls, got %d", gotPatches)
	}

	// 5. threads/status surfaces current permission metadata.
	statusRaw, err := runCommand(t, client, "/work", "threads/status", map[string]any{"thread_id": "ses_perm"})
	if err != nil {
		t.Fatalf("threads/status: %v", err)
	}
	sess := statusRaw.(map[string]any)["session"].(map[string]any)
	if sess["permission_profile"] != ":default" || sess["sandbox"] != "workspaceWrite" {
		t.Fatalf("unexpected threads/status permissions: %+v", sess)
	}
}

func TestOpenCodeRouterGoalsLifecycleBudgetInterruptPermissionsAndCapabilities(t *testing.T) {
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()

	var (
		mu          sync.Mutex
		turnNum     int
		cumTokens   int64
		savedRules  []permissionRule
		messages    []map[string]any
		busy        bool
		waitCancel  bool
		lastUserID  string
		lastAsstID  string
		lastReply   string
		lastOutcome string
	)

	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.URL.Path == "/api/event" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if fl, ok := w.(http.Flusher); ok {
				_, _ = w.Write([]byte(": keepalive\n\n"))
				fl.Flush()
			}
			<-r.Context().Done()
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/info":
			jsonResponse(w, http.StatusOK, `{"version":"2.4.12"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/model":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"m1","providerID":"p1","limit":{"context":128000}}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/agent":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"build","name":"Build","mode":"primary","hidden":false}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/config":
			jsonResponse(w, http.StatusOK, `[]`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/command":
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/skill":
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			resp, _ := json.Marshal(map[string]any{
				"data": map[string]any{
					"id":          "ses_goal_1",
					"agent":       "build",
					"model":       map[string]any{"providerID": "p1", "id": "m1"},
					"location":    map[string]any{"directory": ws},
					"permissions": savedRules,
				},
			})
			jsonResponse(w, http.StatusOK, string(resp))
		case r.Method == http.MethodGet && r.URL.Path == "/api/session":
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_goal_1":
			tObj := map[string]any{"created": 1000, "updated": 1000}
			if busy {
				tObj["busy"] = int64(2000)
			} else if turnNum > 0 {
				tObj["idle"] = int64(3000)
			}
			resp, _ := json.Marshal(map[string]any{
				"data": map[string]any{
					"id":          "ses_goal_1",
					"agent":       "build",
					"model":       map[string]any{"providerID": "p1", "id": "m1"},
					"location":    map[string]any{"directory": ws},
					"permissions": savedRules,
					"outcome":     lastOutcome,
					"tokens":      map[string]any{"input": cumTokens, "output": 0, "reasoning": 0, "cache": map[string]any{"read": 0, "write": 0}},
					"time":        tObj,
				},
			})
			jsonResponse(w, http.StatusOK, string(resp))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/session/ses_goal_1":
			var req struct {
				Permissions []permissionRule `json:"permissions"`
			}
			_ = json.Unmarshal([]byte(body), &req)
			savedRules = req.Permissions
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_goal_1/permission":
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_goal_1/form":
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/session/ses_goal_1/message":
			out := make([]map[string]any, len(messages))
			copy(out, messages)
			if r.URL.Query().Get("order") == "desc" {
				for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
					out[i], out[j] = out[j], out[i]
				}
			}
			resp, _ := json.Marshal(map[string]any{"data": out, "cursor": map[string]any{}})
			jsonResponse(w, http.StatusOK, string(resp))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_goal_1/prompt":
			var req struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal([]byte(body), &req)
			turnNum++
			uid := fmt.Sprintf("msg_u_%d", turnNum)
			aid := fmt.Sprintf("msg_a_%d", turnNum)
			lastUserID = uid
			lastAsstID = aid
			nowMs := time.Now().UnixMilli()
			messages = append(messages, map[string]any{
				"id":   uid,
				"type": "user",
				"text": req.Text,
				"time": map[string]any{"created": nowMs},
			})
			if strings.Contains(req.Text, "WAIT_FOR_INTERRUPT") {
				busy = true
				waitCancel = true
				lastOutcome = ""
				lastReply = "Working..."
				messages = append(messages, map[string]any{
					"id":      aid,
					"type":    "assistant",
					"content": []map[string]any{{"type": "text", "text": lastReply}},
					"time":    map[string]any{"created": nowMs + 1},
				})
			} else {
				busy = false
				waitCancel = false
				cumTokens += 500
				reply := fmt.Sprintf("Step %d progress", turnNum)
				if strings.Contains(req.Text, "COMPLETE_ON_2") && turnNum >= 2 {
					reply = "Verified everything. [GOAL_COMPLETE]"
				} else if strings.Contains(req.Text, "BUDGET_TEST") && strings.Contains(req.Text, "1500 total") {
					reply = "Budget raised. [GOAL_COMPLETE]"
				}
				lastReply = reply
				lastOutcome = "succeeded"
				doneMs := nowMs + 50
				messages = append(messages, map[string]any{
					"id":      aid,
					"type":    "assistant",
					"outcome": "succeeded",
					"finish":  "stop",
					"tokens":  map[string]any{"input": 500, "output": 0, "reasoning": 0, "cache": map[string]any{"read": 0, "write": 0}},
					"content": []map[string]any{{"type": "text", "text": reply}},
					"time":    map[string]any{"created": nowMs + 1, "completed": doneMs},
				})
				messages = append(messages, map[string]any{
					"id":   fmt.Sprintf("msg_idle_%d", turnNum),
					"type": "idle",
					"time": map[string]any{"created": doneMs + 1},
				})
			}
			resp, _ := json.Marshal(map[string]any{"data": map[string]any{"id": uid}})
			jsonResponse(w, http.StatusOK, string(resp))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session/ses_goal_1/interrupt":
			busy = false
			if waitCancel {
				waitCancel = false
				lastOutcome = "interrupted"
				doneMs := time.Now().UnixMilli()
				for i := len(messages) - 1; i >= 0; i-- {
					if messages[i]["id"] == lastAsstID {
						messages[i]["outcome"] = "interrupted"
						messages[i]["time"] = map[string]any{"created": doneMs - 10, "completed": doneMs}
						break
					}
				}
				messages = append(messages, map[string]any{
					"id":   fmt.Sprintf("msg_idle_int_%d", turnNum),
					"type": "idle",
					"time": map[string]any{"created": doneMs + 1},
				})
			}
			jsonResponse(w, http.StatusOK, `{"interrupted":true}`)
		default:
			http.NotFound(w, r)
		}
	})

	router := NewRouter(context.Background(), "unused", ws, stateDir)
	defer router.Close()
	router.mu.Lock()
	router.workspaces[ws] = router.newWorkspaceLocked(sourceManaged, ws, server.URL, server.Client(), router.ctx)
	router.mu.Unlock()

	// 1. Readiness advertises both "goals" and "permission_profiles".
	readiness := router.Readiness(context.Background(), ws)
	if readiness["ready"] != true {
		t.Fatalf("expected OpenCode ready, got %+v", readiness)
	}
	caps := strings.Join(readiness["capabilities"].([]string), ",")
	for _, want := range []string{"goals", "permission_profiles"} {
		if !strings.Contains(caps, want) {
			t.Fatalf("missing capability %q in %q", want, caps)
		}
	}

	var (
		evMu        sync.Mutex
		events      []struct{ method string; raw json.RawMessage }
		activeTurn  string
		goalCleared int
	)
	emit := func(method string, raw json.RawMessage) {
		evMu.Lock()
		defer evMu.Unlock()
		events = append(events, struct{ method string; raw json.RawMessage }{method, append(json.RawMessage(nil), raw...)})
		if method == "turn/started" {
			var ev struct {
				Turn struct{ ID string `json:"id"` } `json:"turn"`
			}
			if json.Unmarshal(raw, &ev) == nil && ev.Turn.ID != "" {
				activeTurn = ev.Turn.ID
			}
		}
		if method == "thread/goal/cleared" {
			goalCleared++
		}
	}
	call := func(method string, params map[string]any) (any, error) {
		b, _ := json.Marshal(params)
		res, handled, err := router.Handle(context.Background(), bridge.Command{Method: method, Params: b}, emit)
		if !handled {
			t.Fatalf("expected %s handled", method)
		}
		return res, err
	}

	startRes, err := call("threads/start", map[string]any{"agent": "opencode", "workspace": ws, "model": "p1/m1"})
	if err != nil {
		t.Fatalf("threads/start: %v", err)
	}
	tid := startRes.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// 2. Router-level threads/permissions rewrites thread ID to oc:...
	permRes, err := call("threads/permissions", map[string]any{"thread_id": tid, "workspace": ws, "profile": ":workspace"})
	if err != nil {
		t.Fatalf("threads/permissions: %v", err)
	}
	permThread := permRes.(map[string]any)["thread"].(map[string]any)
	if permThread["id"] != tid || permRes.(map[string]any)["permission_profile"] != ":workspace" {
		t.Fatalf("unexpected router threads/permissions response: %+v", permRes)
	}

	// 3. Goal lifecycle: get nil -> set active -> Turn 1 + Turn 2 -> complete!
	getRes, err := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws})
	if err != nil || getRes.(map[string]any)["goal"] != nil {
		t.Fatalf("expected nil goal, got %#v err=%v", getRes, err)
	}
	if _, err := call("threads/goal/set", map[string]any{
		"thread_id": tid,
		"workspace": ws,
		"objective": "COMPLETE_ON_2 ship feature",
	}); err != nil {
		t.Fatalf("threads/goal/set: %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		got, err := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws})
		if err != nil {
			t.Fatalf("threads/goal/get: %v", err)
		}
		if g, ok := got.(map[string]any)["goal"].(map[string]any); ok && g["status"] == "complete" {
			if tokens, _ := g["tokens_used"].(int64); tokens < 1000 {
				t.Fatalf("expected >=1000 tokens_used, got %v", g["tokens_used"])
			}
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	gotComplete, _ := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws})
	if g := gotComplete.(map[string]any)["goal"].(map[string]any); g["status"] != "complete" {
		t.Fatalf("expected goal complete, got %+v", g)
	}

	// Validate bridge.EncodeEvent on thread/goal/updated.
	evMu.Lock()
	var checkedBridge bool
	for _, ev := range events {
		if ev.method == "thread/goal/updated" {
			enc, err := bridge.EncodeEvent(ev.method, ev.raw)
			if err != nil || !strings.Contains(string(enc), tid) {
				evMu.Unlock()
				t.Fatalf("bridge.EncodeEvent failed: err=%v enc=%s", err, enc)
			}
			checkedBridge = true
		}
	}
	evMu.Unlock()
	if !checkedBridge {
		t.Fatal("expected thread/goal/updated event")
	}

	// 4. Clear goal -> emits thread/goal/cleared.
	if _, err := call("threads/goal/clear", map[string]any{"thread_id": tid, "workspace": ws}); err != nil {
		t.Fatalf("threads/goal/clear: %v", err)
	}
	evMu.Lock()
	clearedNow := goalCleared
	evMu.Unlock()
	if clearedNow == 0 {
		t.Fatal("expected thread/goal/cleared event")
	}

	// 5. Budget limit -> budgetLimited -> cannot resume without raising budget.
	if _, err := call("threads/goal/set", map[string]any{
		"thread_id":    tid,
		"workspace":    ws,
		"objective":    "BUDGET_TEST task",
		"token_budget": 500,
	}); err != nil {
		t.Fatalf("threads/goal/set budget: %v", err)
	}
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws})
		if g, ok := got.(map[string]any)["goal"].(map[string]any); ok && g["status"] == "budgetLimited" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got, _ := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws}); got.(map[string]any)["goal"].(map[string]any)["status"] != "budgetLimited" {
		t.Fatalf("expected budgetLimited, got %+v", got)
	}
	if _, err := call("threads/goal/set", map[string]any{"thread_id": tid, "workspace": ws, "status": "active"}); err == nil {
		t.Fatal("expected resume without raising budget to fail")
	}

	// 6. Interrupt pauses active goal cleanly & archive/fork blocked while active.
	if _, err := call("threads/goal/clear", map[string]any{"thread_id": tid, "workspace": ws}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	evMu.Lock()
	activeTurn = ""
	evMu.Unlock()
	if _, err := call("threads/goal/set", map[string]any{
		"thread_id": tid,
		"workspace": ws,
		"objective": "WAIT_FOR_INTERRUPT long job",
	}); err != nil {
		t.Fatalf("threads/goal/set interrupt: %v", err)
	}
	var turnToStop string
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		evMu.Lock()
		turnToStop = activeTurn
		evMu.Unlock()
		if turnToStop != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if turnToStop == "" {
		t.Fatal("expected goal kickoff turn to start")
	}
	if _, err := call("threads/archive", map[string]any{"thread_id": tid, "workspace": ws}); err == nil {
		t.Fatal("expected archive rejected while active goal runs")
	}
	if _, err := call("threads/fork", map[string]any{"thread_id": tid, "workspace": ws}); err == nil {
		t.Fatal("expected fork rejected while active goal runs")
	}
	_ = lastUserID
	if _, err := call("turn/interrupt", map[string]any{"thread_id": tid, "workspace": ws, "turn_id": turnToStop}); err != nil {
		t.Fatalf("turn/interrupt: %v", err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws})
		if g, ok := got.(map[string]any)["goal"].(map[string]any); ok && g["status"] == "paused" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if got, _ := call("threads/goal/get", map[string]any{"thread_id": tid, "workspace": ws}); got.(map[string]any)["goal"].(map[string]any)["status"] != "paused" {
		t.Fatalf("expected paused after interrupt, got %+v", got)
	}

	// 7. Persistence across Router restart.
	router.Close()
	router2 := NewRouter(context.Background(), "unused", ws, stateDir)
	defer router2.Close()
	b, _ := json.Marshal(map[string]any{"thread_id": tid, "workspace": ws})
	persisted, handled, err := router2.Handle(context.Background(), bridge.Command{Method: "threads/goal/get", Params: b}, nil)
	if !handled || err != nil {
		t.Fatalf("persisted goal get failed: handled=%v err=%v", handled, err)
	}
	g2, _ := persisted.(map[string]any)["goal"].(map[string]any)
	if g2 == nil || g2["objective"] != "WAIT_FOR_INTERRUPT long job" || g2["status"] != "paused" {
		t.Fatalf("unexpected persisted goal: %+v", g2)
	}

	// 8. Externally busy session blocks goal instead of silently stalling in active state (and never bumps AutoTurns).
	router2.mu.Lock()
	router2.workspaces[ws] = router2.newWorkspaceLocked(sourceManaged, ws, server.URL, server.Client(), router2.ctx)
	router2.mu.Unlock()
	mu.Lock()
	busy = true
	mu.Unlock()
	bSetBusy, _ := json.Marshal(map[string]any{"thread_id": tid, "workspace": ws, "status": "active"})
	if _, _, err := router2.Handle(context.Background(), bridge.Command{Method: "threads/goal/set", Params: bSetBusy}, nil); err != nil {
		t.Fatalf("resume while externally busy: %v", err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, _, _ := router2.Handle(context.Background(), bridge.Command{Method: "threads/goal/get", Params: b}, nil)
		if g, ok := got.(map[string]any)["goal"].(map[string]any); ok && g["status"] == "blocked" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	gotBlocked, _, _ := router2.Handle(context.Background(), bridge.Command{Method: "threads/goal/get", Params: b}, nil)
	if gotBlocked.(map[string]any)["goal"].(map[string]any)["status"] != "blocked" {
		t.Fatalf("expected goal blocked when session is externally busy, got %+v", gotBlocked)
	}
	if regChat, ok := router2.registry.get(tid); !ok || regChat.Goal == nil || regChat.Goal.AutoTurns != 0 {
		t.Fatalf("expected AutoTurns=0 on blocked pre-start, got %+v", regChat.Goal)
	}
}

func TestLiveIsolatedOpenCodePermissionsSmoke(t *testing.T) {
	if os.Getenv("MODEX_LIVE_OPENCODE_PERM_SMOKE") != "1" {
		t.Skip("set MODEX_LIVE_OPENCODE_PERM_SMOKE=1 to run live isolated opencode permission smoke")
	}
	bin, err := exec.LookPath("opencode")
	if err != nil {
		t.Fatalf("opencode binary missing: %v", err)
	}
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	if err := os.Chmod(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	p, err := StartPersistentProcess(ctx, bin, ws, os.Environ(), stateDir)
	if err != nil {
		t.Fatalf("StartPersistentProcess: %v", err)
	}
	defer p.Close()

	client := NewClient(p.BaseURL(), p.Client(), ws)
	created, err := HandleEvents(ctx, ws, bridge.Command{
		Method: "threads/start",
		Params: json.RawMessage(fmt.Sprintf(`{"workspace":%q,"permission_mode":"read-only"}`, ws)),
	}, client.Call, nil)
	if err != nil {
		t.Fatalf("live threads/start read-only: %v", err)
	}
	cm := created.(map[string]any)
	sid := cm["thread"].(map[string]any)["id"].(string)
	if cm["permission_profile"] != ":read-only" {
		t.Fatalf("expected live :read-only on start, got %+v", cm)
	}
	for _, want := range []string{":workspace", ":danger-full-access", ":default"} {
		res, err := HandleEvents(ctx, ws, bridge.Command{
			Method: "threads/permissions",
			Params: json.RawMessage(fmt.Sprintf(`{"thread_id":%q,"workspace":%q,"profile":%q}`, sid, ws, want)),
		}, client.Call, nil)
		if err != nil {
			t.Fatalf("live threads/permissions %s: %v", want, err)
		}
		if res.(map[string]any)["permission_profile"] != want {
			t.Fatalf("live threads/permissions %s: got %+v", want, res)
		}
	}
	t.Logf("live isolated OpenCode v2.4+ permissions smoke PASS sid=%s", sid)
}
