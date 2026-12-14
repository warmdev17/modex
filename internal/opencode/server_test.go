package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
)

func runCommand(t *testing.T, client *Client, cwd, method string, params any) (any, error) {
	t.Helper()
	var raw json.RawMessage
	if params != nil {
		encoded, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		raw = encoded
	}
	return HandleEvents(context.Background(), cwd, bridge.Command{ID: 1, Method: method, Params: raw}, client.Call, nil)
}

func assertJSON(t *testing.T, got any, want string) {
	t.Helper()
	gotRaw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var gotValue, wantValue any
	if json.Unmarshal(gotRaw, &gotValue) != nil || json.Unmarshal([]byte(want), &wantValue) != nil {
		t.Fatalf("invalid comparison JSON: got=%s want=%s", gotRaw, want)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("got  %s\nwant %s", gotRaw, want)
	}
}

func testSessionBody() string {
	return `{"id":"ses_1","projectID":"p","agent":"builder","model":{"id":"m1","providerID":"p1","variant":"default"},"title":"Thread title","location":{"directory":` + jsonString(testAbsPath("work")) + `},"time":{"created":1,"updated":2}}`
}

func TestNativeProjectsListAndCreateChat(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	defaultDir := testAbsPath("default")
	wrongDir := testAbsPath("wrong")
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/project":
			jsonResponse(w, 200, `[{"id":"global","canonical":`+jsonString(testAbsPath())+`,"sandboxes":[]},{"id":"p-empty","canonical":`+jsonString(work+string(filepath.Separator))+`,"name":"Workspace","sandboxes":[]},{"id":"p","canonical":`+workJSON+`,"name":"Workspace","sandboxes":[]}]`)
		case "GET /api/session":
			data := "[]"
			if r.URL.Query().Get("project") == "p" {
				data = "[" + testSessionBody() + "]"
			}
			jsonResponse(w, 200, `{"data":`+data+`}`)
		case "POST /api/session":
			assertJSON(t, json.RawMessage(body), `{"location":{"directory":`+workJSON+`}}`)
			jsonResponse(w, 200, `{"data":`+testSessionBody()+`}`)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), defaultDir)
	result, err := runCommand(t, client, defaultDir, "projects/list", map[string]any{"limit": 100})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, result, `{"data":[{"id":"p","name":"Workspace","roots":[{"path":`+workJSON+`}]}],"next_cursor":null}`)
	if _, err := runCommand(t, client, defaultDir, "threads/start", map[string]any{"workspace": wrongDir, "project_id": "p"}); err == nil {
		t.Fatal("mismatched workspace accepted")
	}
	for _, request := range *requests {
		if request.Method == http.MethodPost {
			t.Fatal("mismatched workspace reached a native mutation")
		}
	}
	created, err := runCommand(t, client, defaultDir, "threads/start", map[string]any{"workspace": work, "project_id": "p"})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, created, `{"thread":{"id":"ses_1","cwd":`+workJSON+`,"projectId":"p","modelProvider":"p1","model":"p1/m1"},"model":"p1/m1"}`)
}

func TestStatusProjectsDefaultAgent(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch r.URL.Path {
		case "/api/info":
			jsonResponse(w, http.StatusOK, `{"version":"2.4.1","pid":1,"urls":[]}`)
		case "/api/config":
			jsonResponse(w, http.StatusOK, `[{"type":"document","path":"/cfg","info":{"default_agent":"builder","agents":{"builder":{"model":{"providerID":"opencode-go","model":"deepseek-v4-pro"}}}}}]`)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "status", nil)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, result, `{"workspace":`+workJSON+`,"config":{"provider":"opencode-go","model":"opencode-go/deepseek-v4-pro"}}`)
	wantQuery := "directory=" + url.QueryEscape(work)
	for _, request := range *requests {
		if request.Path == "/api/config" && request.Query != wantQuery {
			t.Fatalf("config query=%q want %q", request.Query, wantQuery)
		}
	}
}

func TestThreadsListProjectsSessions(t *testing.T) {
	work := testAbsPath("work")
	other := testAbsPath("other")
	workJSON := jsonString(work)
	otherJSON := jsonString(other)
	longTitle := strings.Repeat("t", 200)
	page, _ := json.Marshal(map[string]any{
		"data": []map[string]any{
			{"id": "ses_child", "parentID": "ses_1", "location": map[string]string{"directory": work}},
			{"id": "ses_1", "model": map[string]any{"id": "m1", "providerID": "p1"}, "title": longTitle, "location": map[string]string{"directory": work}},
			{"id": "ses_2", "title": "", "location": map[string]string{"directory": other}},
		},
		"cursor": map[string]any{"previous": nil, "next": nil},
	})
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.URL.Path != "/api/session" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		jsonResponse(w, http.StatusOK, string(page))
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "threads/list", map[string]any{"limit": 20, "all_workspaces": true})
	if err != nil {
		t.Fatal(err)
	}
	title, _ := json.Marshal(safePreview(longTitle))
	assertJSON(t, result, `{"data":[
		{"id":"ses_1","cwd":`+workJSON+`,"modelProvider":"p1","model":"p1/m1","preview":`+string(title)+`,"name":`+string(title)+`},
		{"id":"ses_2","cwd":`+otherJSON+`,"modelProvider":"","preview":"","name":""}
	],"next_cursor":null}`)
	if len(*requests) != 1 || (*requests)[0].Query != "limit=100&order=desc&parentID=null" {
		t.Fatalf("requests=%+v", *requests)
	}
}

func TestThreadsStartCreatesSessionAndResolvesModel(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch r.URL.Path {
		case "/api/model":
			jsonResponse(w, http.StatusOK, `{"location":{"directory":`+workJSON+`},"data":[{"id":"m1","modelID":"m1","providerID":"p1","name":"M1"}]}`)
		case "/api/session":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_new","model":{"id":"m1","providerID":"p1"},"location":{"directory":`+workJSON+`},"time":{"created":1,"updated":1}}}`)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "threads/start", map[string]any{"workspace": work, "model": "m1"})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, result, `{"thread":{"id":"ses_new","cwd":`+workJSON+`,"modelProvider":"p1","model":"p1/m1"},"model":"p1/m1"}`)
	var createBody string
	for _, request := range *requests {
		if request.Method == http.MethodPost && request.Path == "/api/session" {
			createBody = request.Body
		}
	}
	if createBody != `{"location":{"directory":`+workJSON+`},"model":{"id":"m1","providerID":"p1"}}` {
		t.Fatalf("create body=%s", createBody)
	}
}

func TestThreadsStartStandaloneCreatesPrivateDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	work := testAbsPath("work")
	directory := filepath.Join(home, "Documents", "Modex")
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.URL.Path != "/api/session" {
			http.NotFound(w, r)
			return
		}
		data, _ := json.Marshal(map[string]any{"data": map[string]any{"id": "ses_new", "location": map[string]string{"directory": directory}}})
		jsonResponse(w, http.StatusOK, string(data))
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "threads/start", map[string]any{"standalone": true, "workspace": "", "project_id": nil})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(directory)
	if err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0700) {
		t.Fatalf("directory: info=%v err=%v", info, err)
	}
	expected, _ := json.Marshal(map[string]any{"thread": map[string]any{"id": "ses_new", "cwd": directory, "modelProvider": ""}, "model": ""})
	assertJSON(t, result, string(expected))
	expectedBody, _ := json.Marshal(map[string]any{"location": map[string]string{"directory": directory}})
	if len(*requests) != 1 || (*requests)[0].Body != string(expectedBody) {
		t.Fatalf("requests=%+v", *requests)
	}
}

func TestThreadsStartStandaloneRejectsConflictingParameters(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	work := testAbsPath("work")
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		t.Errorf("unexpected request: %s", r.URL.Path)
	})
	client := NewClient(server.URL, server.Client(), work)
	for _, params := range []map[string]any{{"standalone": true, "workspace": testAbsPath("other")}, {"standalone": true, "project_id": "p1"}} {
		if _, err := runCommand(t, client, work, "threads/start", params); err == nil {
			t.Fatalf("accepted conflicting params: %+v", params)
		}
	}
	if len(*requests) != 0 {
		t.Fatalf("unexpected requests: %+v", *requests)
	}
}

func TestThreadsReadMetadata(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.URL.Path != "/api/session/ses_1" {
			http.NotFound(w, r)
			return
		}
		jsonResponse(w, http.StatusOK, `{"data":`+testSessionBody()+`}`)
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "threads/read", map[string]any{"thread_id": "ses_1", "workspace": work})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, result, `{"thread":{"id":"ses_1","cwd":`+workJSON+`,"projectId":"p","modelProvider":"p1","model":"p1/m1"}}`)
}

func TestThreadsReadIncludeTurnsProjectsParts(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	// Upstream desc order: newest first, oldest last.
	messages := `{"data":[
		{"id":"msg_run","type":"assistant","content":[{"type":"text","text":"working"}],"time":{"created":4}},
		{"id":"msg_err","type":"assistant","outcome":"error","content":[{"type":"text","text":"boom"}],"time":{"created":3}},
		{"id":"msg_asst","type":"assistant","content":[
			{"type":"reasoning","text":"think"},
			{"type":"text","text":"answer"},
			{"type":"tool","tool":{"id":"call_1","name":"bash","state":{"status":"completed","input":{},"content":[{"type":"text","text":"out"}]}}}
		],"time":{"created":2}},
		{"id":"msg_user","type":"user","text":"hello","time":{"created":1}}
	],"cursor":{"previous":null,"next":null}}`
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch r.URL.Path {
		case "/api/session/ses_1":
			jsonResponse(w, http.StatusOK, `{"data":`+testSessionBody()+`}`)
		case "/api/session/ses_1/message":
			jsonResponse(w, http.StatusOK, messages)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "threads/read", map[string]any{"thread_id": "ses_1", "workspace": work, "include_turns": true})
	if err != nil {
		t.Fatal(err)
	}
	notice := `{"category":"turn_failed","message":"OpenCode could not complete this turn. Review the conversation before trying again.","retrying":false}`
	assertJSON(t, result, `{
		"thread":{"id":"ses_1","cwd":`+workJSON+`,"projectId":"p","modelProvider":"p1","model":"p1/m1"},
		"messages":[
			{"id":"msg_user","role":"user","text":"hello","display_text":"hello"},
			{"id":"msg_asst/r1","role":"reasoning","text":"think","display_text":"think","summary_parts":["think"]},
			{"id":"msg_asst","role":"assistant","text":"answer","display_text":"answer"},
			{"id":"call_1","role":"command","text":"out","command":"bash","cwd":`+workJSON+`,"status":"completed","exit_code":null},
			{"id":"msg_err","role":"assistant","text":"boom","display_text":"boom","status":"failed","turn_notice":`+notice+`,"notice":`+notice+`},
			{"id":"msg_run","role":"assistant","text":"working","display_text":"working"}
		],
		"active_turn":true,
		"active_turn_id":"msg_user",
		"execution_phase":"working"
	}`)
	for _, request := range *requests {
		if request.Path == "/api/session/ses_1/message" && request.Query != "order=desc" {
			t.Fatalf("message query=%q", request.Query)
		}
	}
	if _, ok := result.(map[string]any)["history_revision"]; ok {
		t.Fatal("non-paginated reads should not emit history_revision")
	}
}

func TestThreadsReadPagedHistoryRevisionAndCursor(t *testing.T) {
	work := testAbsPath("work")
	// Page 1 is newest-first; cursor.next points at older messages. Following
	// the cursor must not repeat order (OpenCode encodes it in the cursor).
	var messageQueries []string
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch r.URL.Path {
		case "/api/session/ses_1":
			jsonResponse(w, http.StatusOK, `{"data":`+testSessionBody()+`}`)
		case "/api/session/ses_1/message":
			messageQueries = append(messageQueries, r.URL.RawQuery)
			if r.URL.Query().Get("cursor") == "" {
				jsonResponse(w, http.StatusOK, `{"data":[
					{"id":"msg_5","type":"user","text":"five","time":{"created":5}},
					{"id":"msg_4","type":"user","text":"four","time":{"created":4}}
				],"cursor":{"previous":null,"next":"older-1"}}`)
				return
			}
			jsonResponse(w, http.StatusOK, `{"data":[
				{"id":"msg_3","type":"user","text":"three","time":{"created":3}},
				{"id":"msg_2","type":"user","text":"two","time":{"created":2}}
			],"cursor":{"previous":"newer-1","next":"older-2"}}`)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), work)
	first, err := runCommand(t, client, work, "threads/read", map[string]any{
		"thread_id": "ses_1", "workspace": work, "include_turns": true, "limit": 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	firstResult := first.(map[string]any)
	revision, _ := firstResult["history_revision"].(string)
	if revision == "" {
		t.Fatal("paged history read did not emit a history_revision")
	}
	if firstResult["next_cursor"] != "older-1" {
		t.Fatalf("next_cursor=%v want older-1", firstResult["next_cursor"])
	}
	assertJSON(t, firstResult["messages"], `[
		{"id":"msg_4","role":"user","text":"four","display_text":"four"},
		{"id":"msg_5","role":"user","text":"five","display_text":"five"}
	]`)

	again, err := runCommand(t, client, work, "threads/read", map[string]any{
		"thread_id": "ses_1", "workspace": work, "include_turns": true, "limit": 2, "cursor": nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	if again.(map[string]any)["history_revision"] != revision {
		t.Fatal("history_revision is not stable for identical content")
	}

	second, err := runCommand(t, client, work, "threads/read", map[string]any{
		"thread_id": "ses_1", "workspace": work, "include_turns": true, "limit": 2, "cursor": "older-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	secondResult := second.(map[string]any)
	if secondResult["next_cursor"] != "older-2" {
		t.Fatalf("next_cursor=%v want older-2", secondResult["next_cursor"])
	}
	if secondResult["history_revision"] == revision {
		t.Fatal("history_revision did not change for an older page")
	}
	assertJSON(t, secondResult["messages"], `[
		{"id":"msg_2","role":"user","text":"two","display_text":"two"},
		{"id":"msg_3","role":"user","text":"three","display_text":"three"}
	]`)
	if len(messageQueries) != 3 || messageQueries[0] != "limit=2&order=desc" || messageQueries[1] != "limit=2&order=desc" || messageQueries[2] != "cursor=older-1&limit=2" {
		t.Fatalf("message queries=%q", messageQueries)
	}
}

func TestThreadsReadHistoryRevisionTracksActivePhaseAndSettledCommands(t *testing.T) {
	// Identical raw upstream messages containing an unfinished bash tool call:
	// while the session is busy, the command card stays inProgress; once the
	// session becomes idle (even if upstream raw message bytes never change),
	// settleOrphanedCommands settles the card AND history_revision MUST change.
	work := testAbsPath("work")
	workJSON := jsonString(work)
	busy := true
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch r.URL.Path {
		case "/api/session/ses_1":
			if busy {
				jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_1","title":"t","location":{"directory":`+workJSON+`},"time":{"created":1,"updated":2,"busy":10}}}`)
			} else {
				jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_1","title":"t","location":{"directory":`+workJSON+`},"outcome":"completed","time":{"created":1,"updated":2,"busy":10,"idle":20}}}`)
			}
		case "/api/session/ses_1/message":
			jsonResponse(w, http.StatusOK, `{"data":[
				{"id":"msg_u","type":"user","text":"run tests","time":{"created":10}},
				{"id":"msg_t","type":"tool","name":"bash","status":"running","input":{"command":"go test ./..."},"time":{"created":11}}
			]}`)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), work)
	read := func() map[string]any {
		raw, err := runCommand(t, client, work, "threads/read", map[string]any{
			"thread_id": "ses_1", "workspace": work, "include_turns": true, "limit": 10,
		})
		if err != nil {
			t.Fatal(err)
		}
		return raw.(map[string]any)
	}

	active1 := read()
	active2 := read()
	revActive := active1["history_revision"].(string)
	if revActive == "" || active2["history_revision"] != revActive {
		t.Fatalf("active history_revision unstable: %q vs %q", revActive, active2["history_revision"])
	}
	if active1["active_turn"] != true || active1["execution_phase"] != "working" {
		t.Fatalf("expected active working read, got active=%v phase=%v", active1["active_turn"], active1["execution_phase"])
	}

	busy = false
	idle := read()
	revIdle := idle["history_revision"].(string)
	if revIdle == "" || revIdle == revActive {
		t.Fatalf("history_revision must change when session settles from working to idle even with identical raw messages: active=%q idle=%q", revActive, revIdle)
	}
	if idle["active_turn"] != false || idle["execution_phase"] != "idle" {
		t.Fatalf("expected idle read, got active=%v phase=%v", idle["active_turn"], idle["execution_phase"])
	}
	msgs, _ := idle["messages"].([]map[string]any)
	for _, m := range msgs {
		if m["role"] == "command" && m["status"] == "inProgress" {
			t.Fatalf("orphaned command stayed inProgress on idle session: %+v", m)
		}
	}
}

func TestThreadsResumeReturnsModel(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.URL.Path != "/api/session/ses_1" {
			http.NotFound(w, r)
			return
		}
		jsonResponse(w, http.StatusOK, `{"data":`+testSessionBody()+`}`)
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "threads/resume", map[string]any{"thread_id": "ses_1", "workspace": work})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, result, `{"thread":{"id":"ses_1","cwd":`+workJSON+`,"projectId":"p","modelProvider":"p1","model":"p1/m1"},"model":"p1/m1"}`)
}

func TestModelsListProjection(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.URL.Path != "/api/model" {
			http.NotFound(w, r)
			return
		}
		jsonResponse(w, http.StatusOK, `{"location":{"directory":`+workJSON+`},"data":[
			{"id":"m1","modelID":"m1","providerID":"p1","name":"M1"},
			{"id":"m1","modelID":"m1","providerID":"p2","name":"Other M1"},
			{"id":"m1","modelID":"m1","providerID":"p1","name":"duplicate"}
		]}`)
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "models/list", map[string]any{"limit": 100})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, result, `{"data":[
		{"id":"p1/m1","model":"p1/m1","displayName":"m1","defaultReasoningEffort":"","supportedReasoningEfforts":[]},
		{"id":"p2/m1","model":"p2/m1","displayName":"m1","defaultReasoningEffort":"","supportedReasoningEfforts":[]}
	],"next_cursor":null}`)
}

func TestOpenCodeRejectsAmbiguousLegacyModelBeforeMutation(t *testing.T) {
	work := testAbsPath("work")
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		switch r.URL.Path {
		case "/api/model":
			jsonResponse(w, http.StatusOK, `{"data":[{"modelID":"m1","providerID":"p1"},{"modelID":"m1","providerID":"p2"}]}`)
		case "/api/session/ses_1":
			jsonResponse(w, http.StatusOK, `{"data":`+testSessionBody()+`}`)
		default:
			t.Errorf("unexpected OpenCode request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), work)
	for method, params := range map[string]map[string]any{
		"threads/start": {"workspace": work, "model": "m1"},
		"turn/start":    {"workspace": work, "model": "m1", "thread_id": "ses_1", "text": "hello"},
	} {
		_, err := runCommand(t, client, work, method, params)
		if err == nil || err.Error() != "model is offered by multiple OpenCode providers; select a provider-qualified model" {
			t.Errorf("%s: err=%v", method, err)
		}
	}
}

func TestClientAttached(t *testing.T) {
	work := testAbsPath("work")
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		t.Errorf("client/attached must not call the OpenCode server")
		http.NotFound(w, r)
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "client/attached", map[string]any{"attached": true})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, result, `{"updated":true}`)
	if len(*requests) != 0 {
		t.Fatalf("unexpected requests: %+v", *requests)
	}
}

func TestUnsupportedMethods(t *testing.T) {
	work := testAbsPath("work")
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		t.Errorf("unsupported method %s called the server", r.URL.Path)
		http.NotFound(w, r)
	})
	client := NewClient(server.URL, server.Client(), work)
	methods := []string{
		"threads/goal/get", "threads/goal/set", "threads/goal/clear",
		"threads/archive", "threads/unarchive", "threads/delete", "threads/fork",
		"threads/takeover",
		"plans/respond", "projects/create", "projects/delete", "references/list",
	}
	for _, method := range methods {
		_, err := runCommand(t, client, work, method, map[string]any{})
		want := method + " is unsupported by the opencode backend"
		if err == nil || err.Error() != want {
			t.Fatalf("%s: err=%v want %q", method, err, want)
		}
	}
	if len(*requests) != 0 {
		t.Fatalf("unsupported methods made requests: %+v", *requests)
	}
}

func TestValidationErrors(t *testing.T) {
	work := testAbsPath("work")
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		t.Errorf("validation error reached the server: %s", r.URL.Path)
		http.NotFound(w, r)
	})
	client := NewClient(server.URL, server.Client(), work)
	for _, test := range []struct {
		method string
		params any
		want   string
	}{
		{"status", map[string]any{"unexpected": 1}, "unknown parameter"},
		{"threads/list", map[string]any{"limit": 0}, "limit must be an integer from 1 to 100"},
		{"threads/list", map[string]any{"archived": true}, "archived is unsupported by the opencode backend"},
		{"threads/start", map[string]any{"project_id": "p1"}, "project_id requires an explicit project workspace"},
		{"threads/start", map[string]any{"permission_mode": "unknown-mode"}, "invalid permission_mode"},
		{"threads/start", map[string]any{"model": ""}, "model must be a nonempty single-line string up to 256 bytes"},
		{"threads/read", map[string]any{"thread_id": ""}, "thread_id must be a nonempty single-line string up to 256 bytes"},
		{"threads/read", map[string]any{"thread_id": "ses_1", "workspace": "relative"}, "workspace must be an absolute path"},
		{"threads/read", map[string]any{"thread_id": "ses_1", "limit": 10}, "history limit must be 1..50 with include_turns"},
		{"threads/read", map[string]any{"thread_id": "ses_1", "include_turns": true, "cursor": "abc"}, "history cursor requires limit"},
		{"threads/read", map[string]any{"thread_id": "ses_1", "include_turns": true, "limit": 51}, "history limit must be an integer from 1 to 50"},
		{"client/attached", map[string]any{}, "attached must be boolean"},
	} {
		_, err := runCommand(t, client, work, test.method, test.params)
		if err == nil || err.Error() != test.want {
			t.Fatalf("%s %+v: err=%v want %q", test.method, test.params, err, test.want)
		}
	}
}

func TestThreadOutsideWorkspaceRejected(t *testing.T) {
	work := testAbsPath("work")
	otherJSON := jsonString(testAbsPath("other"))
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.URL.Path != "/api/session/ses_1" {
			http.NotFound(w, r)
			return
		}
		jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_1","location":{"directory":`+otherJSON+`}}}`)
	})
	client := NewClient(server.URL, server.Client(), work)
	_, err := runCommand(t, client, work, "threads/read", map[string]any{"thread_id": "ses_1", "workspace": work})
	if err == nil || err.Error() != "thread outside workspace" {
		t.Fatalf("err=%v", err)
	}
}

func TestTurnStartSendsPromptAndReturnsUserTurn(t *testing.T) {
	work := testAbsPath("work")
	attach := testAbsPath("tmp", "a.png")
	wantPromptBody := `{"files":[{"uri":` + jsonString(testFileURI(attach)) + `,"name":"a.png"}],"text":"hi"}`
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch r.URL.Path {
		case "/api/session/ses_1":
			jsonResponse(w, http.StatusOK, `{"data":`+testSessionBody()+`}`)
		case "/api/model":
			t.Error("a provider-qualified choice must not be resolved by catalogue order")
			http.NotFound(w, r)
		case "/api/session/ses_1/model":
			jsonResponse(w, http.StatusOK, `{}`)
		case "/api/session/ses_1/prompt":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"msg_user","type":"user"}}`)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "turn/start", map[string]any{
		"thread_id": "ses_1",
		"workspace": work,
		"text":      "hi",
		"model":     "p2/m1",
		"effort":    "high",
		"attachments": []map[string]string{
			{"path": attach, "kind": "image"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, result, `{"turn":{"id":"msg_user","status":"inProgress"}}`)

	var modelBody, promptBody string
	for _, request := range *requests {
		switch request.Path {
		case "/api/session/ses_1/model":
			modelBody = request.Body
		case "/api/session/ses_1/prompt":
			promptBody = request.Body
		}
	}
	if modelBody != `{"model":{"id":"m1","providerID":"p2","variant":"high"}}` {
		t.Fatalf("model body=%s", modelBody)
	}
	if promptBody != wantPromptBody {
		t.Fatalf("prompt body=%s", promptBody)
	}
}

func TestTurnStartValidatesReferencesAndAttachments(t *testing.T) {
	work := testAbsPath("work")
	badAttach := testAbsPath("tmp", "a")
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		t.Errorf("invalid turn reached the server: %s", r.URL.Path)
		http.NotFound(w, r)
	})
	client := NewClient(server.URL, server.Client(), work)
	for _, test := range []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"thread_id": "ses_1", "text": "hi", "references": []any{map[string]any{"path": "x"}}}, "references are unsupported by the opencode backend"},
		{map[string]any{"thread_id": "ses_1", "text": "hi", "attachments": []any{map[string]any{"path": "relative", "kind": "file"}}}, "attachment path must be an absolute path"},
		{map[string]any{"thread_id": "ses_1", "text": "hi", "attachments": []any{map[string]any{"path": badAttach, "kind": "other"}}}, "invalid attachment kind"},
		{map[string]any{"thread_id": "ses_1", "text": nil}, "text must be a string"},
		{map[string]any{"thread_id": "ses_1", "text": "hi", "effort": ""}, "invalid reasoning effort"},
	} {
		_, err := runCommand(t, client, work, "turn/start", test.params)
		if err == nil || err.Error() != test.want {
			t.Fatalf("%+v: err=%v want %q", test.params, err, test.want)
		}
	}
}

func TestTurnInterruptPostsAndValidatesTurn(t *testing.T) {
	work := testAbsPath("work")
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.URL.Path == "/api/session/ses_1" && r.Method == http.MethodGet {
			jsonResponse(w, http.StatusOK, `{"data":`+testSessionBody()+`}`)
			return
		}
		if r.URL.Path != "/api/session/ses_1/interrupt" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		jsonResponse(w, http.StatusOK, `{"interrupted":false}`)
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "turn/interrupt", map[string]any{"thread_id": "ses_1", "turn_id": "msg_user"})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, result, `{}`)
	if len(*requests) != 2 || (*requests)[1].Path != "/api/session/ses_1/interrupt" {
		t.Fatalf("requests=%+v", *requests)
	}
	if _, err := runCommand(t, client, work, "turn/interrupt", map[string]any{"thread_id": "ses_1"}); err == nil || err.Error() != "turn_id must be a nonempty single-line string up to 256 bytes" {
		t.Fatalf("missing turn_id err=%v", err)
	}
}

func TestTurnStartBusyErrorIsSanitized(t *testing.T) {
	work := testAbsPath("work")
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.URL.Path == "/api/session/ses_1" {
			jsonResponse(w, http.StatusOK, `{"data":`+testSessionBody()+`}`)
			return
		}
		if r.URL.Path == "/api/session/ses_1/prompt" {
			jsonResponse(w, http.StatusConflict, `{"error":"SECRET provider detail"}`)
			return
		}
		http.NotFound(w, r)
	})
	client := NewClient(server.URL, server.Client(), work)
	_, err := runCommand(t, client, work, "turn/start", map[string]any{"thread_id": "ses_1", "text": "hi"})
	if err == nil {
		t.Fatal("expected a busy error")
	}
	if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "provider detail") {
		t.Fatalf("error leaked upstream body: %v", err)
	}
	if !strings.Contains(err.Error(), "status 409") {
		t.Fatalf("error=%v", err)
	}
}

type notifyWriter struct {
	dst      *bytes.Buffer
	needle   []byte
	notified atomic.Bool
	ch       chan struct{}
}

func (w *notifyWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	if bytes.Contains(p, w.needle) && w.notified.CompareAndSwap(false, true) {
		close(w.ch)
	}
	return n, err
}

func TestServeEventsRoutesInterruptAheadOfPendingTurn(t *testing.T) {
	work := testAbsPath("work")
	release := make(chan struct{})
	interruptWritten := make(chan struct{})
	call := func(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
		switch method {
		case callSessionRead:
			return json.RawMessage(testSessionBody()), nil
		case callTurnStart:
			<-release
			return json.RawMessage(`{"turn":{"id":"msg_user","status":"inProgress"}}`), nil
		case callTurnInterrupt:
			return json.RawMessage(`{}`), nil
		default:
			return json.RawMessage(`{}`), nil
		}
	}
	input := strings.NewReader(
		"{\"id\":1,\"method\":\"turn/start\",\"params\":{\"thread_id\":\"ses_1\",\"text\":\"hi\"}}\n" +
			"{\"id\":2,\"method\":\"turn/interrupt\",\"params\":{\"thread_id\":\"ses_1\",\"turn_id\":\"msg_user\"}}\n",
	)
	var output bytes.Buffer
	writer := &notifyWriter{dst: &output, needle: []byte(`"id":2`), ch: interruptWritten}
	done := make(chan error, 1)
	go func() { done <- ServeEvents(context.Background(), input, writer, work, call) }()

	select {
	case <-interruptWritten:
		// turn/interrupt completed and wrote its reply while turn/start was blocked.
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("turn/interrupt was starved behind the pending turn/start")
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeEvents did not return")
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"id":2`) || !strings.Contains(lines[1], `"id":1`) {
		t.Fatalf("output=%q", output.String())
	}
}

func TestClientAttachedRoutesThroughSeam(t *testing.T) {
	called := false
	call := func(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
		if method != callClientAttached {
			t.Fatalf("method=%s", method)
		}
		values, _ := params.(map[string]any)
		if values["attached"] != true {
			t.Fatalf("params=%+v", params)
		}
		called = true
		return json.RawMessage(`{"updated":true}`), nil
	}
	params, _ := json.Marshal(map[string]any{"attached": true})
	result, err := HandleEvents(context.Background(), testAbsPath("work"), bridge.Command{ID: 1, Method: "client/attached", Params: params}, call, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("client/attached did not reach the call seam")
	}
	assertJSON(t, result, `{"updated":true}`)
}

func TestDecisionRespondForwardsToStore(t *testing.T) {
	work := testAbsPath("work")
	var forwarded map[string]any
	call := func(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
		if method != callDecisionRespond {
			t.Fatalf("method=%s", method)
		}
		forwarded, _ = params.(map[string]any)
		return json.RawMessage(`{"delivered":true}`), nil
	}
	params, _ := json.Marshal(map[string]any{
		"decision_id": "per_1",
		"result":      map[string]any{"decision": "accept"},
	})
	result, err := HandleEvents(context.Background(), work, bridge.Command{ID: 1, Method: "decision/respond", Params: params}, call, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, result, `{"delivered":true}`)
	if forwarded["decisionID"] != "per_1" || string(forwarded["result"].(json.RawMessage)) != `{"decision":"accept"}` {
		t.Fatalf("forwarded=%+v", forwarded)
	}

	for _, invalid := range []map[string]any{
		{"result": map[string]any{"decision": "accept"}},
		{"decision_id": "per_1"},
		{"decision_id": "per_1", "result": nil},
	} {
		raw, _ := json.Marshal(invalid)
		if _, err := HandleEvents(context.Background(), work, bridge.Command{ID: 1, Method: "decision/respond", Params: raw}, call, nil); err == nil {
			t.Fatalf("accepted invalid decision respond: %+v", invalid)
		}
	}
}

func TestServeEventsRoutesDecisionInline(t *testing.T) {
	work := testAbsPath("work")
	release := make(chan struct{})
	answeredWritten := make(chan struct{})
	call := func(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
		switch method {
		case callSessionRead:
			return json.RawMessage(testSessionBody()), nil
		case callTurnStart:
			<-release
			return json.RawMessage(`{"turn":{"id":"msg_user","status":"inProgress"}}`), nil
		case callDecisionRespond:
			return json.RawMessage(`{"delivered":true}`), nil
		default:
			return json.RawMessage(`{}`), nil
		}
	}
	input := strings.NewReader(
		"{\"id\":1,\"method\":\"turn/start\",\"params\":{\"thread_id\":\"ses_1\",\"text\":\"hi\"}}\n" +
			"{\"id\":2,\"method\":\"decision/respond\",\"params\":{\"decision_id\":\"per_1\",\"result\":{\"decision\":\"accept\"}}}\n",
	)
	var output bytes.Buffer
	writer := &notifyWriter{dst: &output, needle: []byte(`"id":2`), ch: answeredWritten}
	done := make(chan error, 1)
	go func() { done <- ServeEvents(context.Background(), input, writer, work, call) }()
	select {
	case <-answeredWritten:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("decision/respond was starved behind the pending turn/start")
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeEvents did not return")
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"id":2`) || !strings.Contains(lines[1], `"id":1`) {
		t.Fatalf("output=%q", output.String())
	}
}

func TestServeEventsSupervisorReadiness(t *testing.T) {
	work := testAbsPath("work")
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch r.URL.Path {
		case "/api/info":
			jsonResponse(w, http.StatusOK, `{"version":"2.4.1","pid":1,"urls":[]}`)
		case "/api/config":
			jsonResponse(w, http.StatusOK, `[{"type":"document","info":{"default_agent":"builder","agents":{"builder":{"model":{"providerID":"p1","model":"m1"}}}}}]`)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), work)
	input := strings.NewReader(
		"{\"id\":2147483647,\"method\":\"status\"}\n" +
			"{\"id\":2147483646,\"method\":\"client/attached\",\"params\":{\"attached\":true}}\n",
	)
	var output bytes.Buffer
	if err := ServeEvents(context.Background(), input, &output, work, client.Call); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("output=%q", output.String())
	}
	var status struct {
		ID     int `json:"id"`
		Result struct {
			Workspace string `json:"workspace"`
			Config    struct {
				Provider string `json:"provider"`
				Model    string `json:"model"`
			} `json:"config"`
		} `json:"result"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal([]byte(lines[0]), &status) != nil || status.ID != 2147483647 || status.Result.Workspace != work || status.Result.Config.Provider != "p1" || status.Result.Config.Model != "p1/m1" || len(status.Error) != 0 {
		t.Fatalf("status line=%s", lines[0])
	}
	var attached struct {
		ID     int `json:"id"`
		Result struct {
			Updated bool `json:"updated"`
		} `json:"result"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal([]byte(lines[1]), &attached) != nil || attached.ID != 2147483646 || !attached.Result.Updated || len(attached.Error) != 0 {
		t.Fatalf("attached line=%s", lines[1])
	}
}

func TestTurnControlCarriesExpectedTurn(t *testing.T) {
	work := testAbsPath("work")
	for _, method := range []string{"turn/interrupt", "turn/steer"} {
		t.Run(method, func(t *testing.T) {
			params := map[string]any{"thread_id": "ses_1", "turn_id": "turn_1", "text": "follow up"}
			if method == "turn/interrupt" {
				delete(params, "text")
			}
			raw, _ := json.Marshal(params)
			_, err := HandleEvents(context.Background(), work, bridge.Command{Method: method, Params: raw}, func(_ context.Context, got string, p any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
				if got == callSessionRead {
					return json.RawMessage(testSessionBody()), nil
				}
				values := p.(map[string]any)
				if got != method || values["turnID"] != "turn_1" {
					t.Errorf("call=%s params=%v", got, values)
				}
				return json.RawMessage(`{"turn":{"id":"turn_1"}}`), nil
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTurnSteerSendsDeliveryAndReturnsActiveTurn(t *testing.T) {
	work := testAbsPath("work")
	attach := testAbsPath("tmp", "a.png")
	wantBody := `{"delivery":"steer","files":[{"uri":` + jsonString(testFileURI(attach)) + `,"name":"a.png"}],"metadata":{"modex_turn_id":"turn_1"},"text":"follow up"}`
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.URL.Path == "/api/session/ses_1" {
			jsonResponse(w, http.StatusOK, `{"data":`+testSessionBody()+`}`)
			return
		}
		jsonResponse(w, http.StatusOK, `{"data":{"id":"followup_id","type":"user"}}`)
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "turn/steer", map[string]any{"thread_id": "ses_1", "turn_id": "turn_1", "text": "follow up", "attachments": []map[string]string{{"path": attach, "kind": "image"}}})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, result, `{"turn":{"id":"turn_1","status":"inProgress"}}`)
	if len(*requests) != 2 || (*requests)[1].Path != "/api/session/ses_1/prompt" || (*requests)[1].Body != wantBody {
		t.Fatalf("requests=%+v", *requests)
	}
}

func TestOpenCodeRouterReadinessCachesPositiveAndNotNegative(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var ready atomic.Bool
	var infoCalls atomic.Int32
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		switch r.URL.Path {
		case "/api/info":
			infoCalls.Add(1)
			if !ready.Load() {
				jsonResponse(w, http.StatusServiceUnavailable, `{}`)
				return
			}
			jsonResponse(w, http.StatusOK, `{"version":"2.4.3"}`)
		case "/api/model":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"m1","modelID":"m1","providerID":"p1"}]}`)
		default:
			http.NotFound(w, r)
		}
	})

	stateDir := t.TempDir()
	r := NewRouter(context.Background(), "unused-opencode", root, stateDir)
	defer r.Close()
	r.workspaces[root] = &managedWorkspace{client: NewClient(server.URL, server.Client(), root)}
	r.SetReadinessCacheTTL(5 * time.Minute)

	// Negative readiness must NOT be cached.
	for i := int32(1); i <= 2; i++ {
		entry := r.Readiness(context.Background(), root)
		if entry["ready"] != false {
			t.Fatalf("negative probe %d unexpectedly ready: %v", i, entry)
		}
		if got := infoCalls.Load(); got != i {
			t.Fatalf("negative probe %d infoCalls=%d want %d", i, got, i)
		}
	}

	// Positive readiness IS cached and returns a fresh copy.
	ready.Store(true)
	first := r.Readiness(context.Background(), root)
	if first["ready"] != true || infoCalls.Load() != 3 {
		t.Fatalf("first positive readiness=%v infoCalls=%d", first, infoCalls.Load())
	}
	first["ready"] = false
	first["capabilities"].([]string)[0] = "mutated"

	second := r.Readiness(context.Background(), root)
	if second["ready"] != true || second["capabilities"].([]string)[0] != "session_lifecycle" {
		t.Fatalf("cached entry mutated or invalid: %v", second)
	}
	if got := infoCalls.Load(); got != 3 {
		t.Fatalf("second positive call re-probed: infoCalls=%d want 3", got)
	}

	// WarmReadiness populates the cache asynchronously for the default workspace.
	warmRouter := NewRouter(context.Background(), "unused-opencode", root, t.TempDir())
	defer warmRouter.Close()
	warmRouter.workspaces[root] = &managedWorkspace{client: NewClient(server.URL, server.Client(), root)}
	warmRouter.SetReadinessCacheTTL(5 * time.Minute)
	warmRouter.WarmReadiness()
	deadline := time.Now().Add(3 * time.Second)
	for infoCalls.Load() < 4 {
		if time.Now().After(deadline) {
			t.Fatalf("WarmReadiness did not run: infoCalls=%d", infoCalls.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
	warmed := warmRouter.Readiness(context.Background(), root)
	if warmed["ready"] != true || infoCalls.Load() != 4 {
		t.Fatalf("warmed readiness=%v infoCalls=%d want 4", warmed, infoCalls.Load())
	}
}

func TestModelsListProjectsReasoningEfforts(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		if r.URL.Path != "/api/model" {
			http.NotFound(w, r)
			return
		}
		jsonResponse(w, http.StatusOK, `{"location":{"directory":`+workJSON+`},"data":[
			{
				"id":"deepseek-v4-pro","modelID":"deepseek-v4-pro","providerID":"opencode-go",
				"variants":[{"id":"none"},{"id":"low"},{"id":" high "},{"id":"max"},{"id":"high"},{"id":"  "},{"id":"bad\nval"}]
			},
			{
				"id":"gpt-6.2","modelID":"gpt-6.2","providerID":"openai",
				"variants":[{"id":"low"},{"id":"medium"},{"id":"high"},{"id":"xhigh"}]
			},
			{
				"id":"custom","modelID":"custom","providerID":"p1",
				"variants":[{"id":"turbo"}]
			}
		]}`)
	})
	client := NewClient(server.URL, server.Client(), work)
	result, err := runCommand(t, client, work, "models/list", map[string]any{"limit": 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, effort := range []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"} {
		if opencodeEffortDescription(effort) == "" {
			t.Fatalf("missing description for effort %q", effort)
		}
	}
	assertJSON(t, result, `{"data":[
		{
			"id":"opencode-go/deepseek-v4-pro",
			"model":"opencode-go/deepseek-v4-pro",
			"displayName":"deepseek-v4-pro",
			"defaultReasoningEffort":"high",
			"supportedReasoningEfforts":[
				{"reasoningEffort":"none","description":"`+opencodeEffortDescription("none")+`"},
				{"reasoningEffort":"low","description":"`+opencodeEffortDescription("low")+`"},
				{"reasoningEffort":"high","description":"`+opencodeEffortDescription("high")+`"},
				{"reasoningEffort":"max","description":"`+opencodeEffortDescription("max")+`"}
			]
		},
		{
			"id":"openai/gpt-6.2",
			"model":"openai/gpt-6.2",
			"displayName":"gpt-6.2",
			"defaultReasoningEffort":"medium",
			"supportedReasoningEfforts":[
				{"reasoningEffort":"low","description":"`+opencodeEffortDescription("low")+`"},
				{"reasoningEffort":"medium","description":"`+opencodeEffortDescription("medium")+`"},
				{"reasoningEffort":"high","description":"`+opencodeEffortDescription("high")+`"},
				{"reasoningEffort":"xhigh","description":"`+opencodeEffortDescription("xhigh")+`"}
			]
		},
		{
			"id":"p1/custom",
			"model":"p1/custom",
			"displayName":"custom",
			"defaultReasoningEffort":"turbo",
			"supportedReasoningEfforts":[
				{"reasoningEffort":"turbo","description":""}
			]
		}
	],"next_cursor":null}`)
}

func TestThreadsStartAndResumeWithEffort(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/session":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_eff","model":{"id":"deepseek-v4-pro","providerID":"opencode-go","variant":"high"},"location":{"directory":`+workJSON+`},"time":{"created":1,"updated":1}}}`)
		case "GET /api/session/ses_max":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_max","model":{"id":"deepseek-v4-pro","providerID":"opencode-go","variant":"max"},"location":{"directory":`+workJSON+`}}}`)
		case "GET /api/session/ses_plain":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_plain","model":{"id":"m1","providerID":"p1"},"location":{"directory":`+workJSON+`}}}`)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), work)

	if _, err := runCommand(t, client, work, "threads/start", map[string]any{"workspace": work, "model": "opencode-go/deepseek-v4-pro", "effort": ""}); err == nil || err.Error() != "invalid reasoning effort" {
		t.Fatalf("empty effort err=%v", err)
	}
	if len(*requests) != 0 {
		t.Fatalf("invalid effort reached server: %+v", *requests)
	}

	created, err := runCommand(t, client, work, "threads/start", map[string]any{
		"workspace": work,
		"model":     "opencode-go/deepseek-v4-pro",
		"effort":    " high ",
	})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, created, `{"thread":{"id":"ses_eff","cwd":`+workJSON+`,"modelProvider":"opencode-go","model":"opencode-go/deepseek-v4-pro"},"model":"opencode-go/deepseek-v4-pro","effort":"high"}`)
	if len(*requests) != 1 || (*requests)[0].Body != `{"location":{"directory":`+workJSON+`},"model":{"id":"deepseek-v4-pro","providerID":"opencode-go","variant":"high"}}` {
		t.Fatalf("create request=%+v", *requests)
	}

	resumed, err := runCommand(t, client, work, "threads/resume", map[string]any{"thread_id": "ses_max", "workspace": work})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, resumed, `{"thread":{"id":"ses_max","cwd":`+workJSON+`,"modelProvider":"opencode-go","model":"opencode-go/deepseek-v4-pro"},"model":"opencode-go/deepseek-v4-pro","effort":"max"}`)

	plain, err := runCommand(t, client, work, "threads/resume", map[string]any{"thread_id": "ses_plain", "workspace": work})
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, plain, `{"thread":{"id":"ses_plain","cwd":`+workJSON+`,"modelProvider":"p1","model":"p1/m1"},"model":"p1/m1"}`)
}

func TestTurnStartEffortOnlyUpdatesSessionModelVariant(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	server, requests := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		switch r.URL.Path {
		case "/api/session/ses_1":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"ses_1","model":{"id":"m1","providerID":"p1","variant":"low"},"location":{"directory":`+workJSON+`}}}`)
		case "/api/session/ses_1/model":
			jsonResponse(w, http.StatusOK, `{}`)
		case "/api/session/ses_1/prompt":
			jsonResponse(w, http.StatusOK, `{"data":{"id":"msg_user","type":"user"}}`)
		default:
			http.NotFound(w, r)
		}
	})
	client := NewClient(server.URL, server.Client(), work)

	// Effort-only update reuses session model and posts new variant.
	if _, err := runCommand(t, client, work, "turn/start", map[string]any{
		"thread_id": "ses_1",
		"workspace": work,
		"text":      "think harder",
		"effort":    "max",
	}); err != nil {
		t.Fatal(err)
	}
	// Model-only update omits variant.
	if _, err := runCommand(t, client, work, "turn/start", map[string]any{
		"thread_id": "ses_1",
		"workspace": work,
		"text":      "switch model",
		"model":     "p2/m2",
	}); err != nil {
		t.Fatal(err)
	}

	var modelBodies []string
	for _, req := range *requests {
		if req.Path == "/api/session/ses_1/model" {
			modelBodies = append(modelBodies, req.Body)
		}
	}
	want := []string{
		`{"model":{"id":"m1","providerID":"p1","variant":"max"}}`,
		`{"model":{"id":"m2","providerID":"p2"}}`,
	}
	if !reflect.DeepEqual(modelBodies, want) {
		t.Fatalf("model bodies=%v want %v", modelBodies, want)
	}
}

func TestOpenCodeThreadsReadReturnsPromptAnchorForLongTurnAndSkipsOnShortTurn(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	var msgFetches int
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		switch r.URL.Path {
		case "/api/session/ses_long":
			jsonResponse(w, 200, `{"data":{"id":"ses_long","title":"Long","location":{"directory":`+workJSON+`}}}`)
		case "/api/session/ses_long/message":
			msgFetches++
			switch r.URL.Query().Get("cursor") {
			case "":
				jsonResponse(w, 200, `{"data":[{"id":"a20","type":"assistant","text":"tail 20"},{"id":"a19","type":"assistant","text":"tail 19"}],"cursor":{"next":"cur1"}}`)
			case "cur1":
				jsonResponse(w, 200, `{"data":[{"id":"a10","type":"assistant","text":"mid 10"},{"id":"a9","type":"assistant","text":"mid 9"}],"cursor":{"next":"cur2"}}`)
			case "cur2":
				jsonResponse(w, 200, `{"data":[{"id":"a1","type":"assistant","text":"start 1"},{"id":"u1","type":"user","text":"Explain the\narchitecture"}],"cursor":{"next":null}}`)
			default:
				http.NotFound(w, r)
			}
		case "/api/session/ses_short":
			jsonResponse(w, 200, `{"data":{"id":"ses_short","title":"Short","location":{"directory":`+workJSON+`}}}`)
		case "/api/session/ses_short/message":
			msgFetches++
			jsonResponse(w, 200, `{"data":[{"id":"a1","type":"assistant","text":"hi"},{"id":"u1","type":"user","text":"hello"}],"cursor":{"next":"cur_older"}}`)
		default:
			jsonResponse(w, 200, `{"data":[]}`)
		}
	})
	client := NewClient(server.URL, server.Client(), work)

	// 1. Long turn with no user message on page 0 -> discovers prompt_anchor at cur2.
	page0Raw, err := runCommand(t, client, work, "threads/read", map[string]any{
		"thread_id": "ses_long", "include_turns": true, "limit": 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	page0 := page0Raw.(map[string]any)
	anchor, ok := page0["prompt_anchor"].(map[string]any)
	if !ok {
		t.Fatalf("expected prompt_anchor for long OpenCode turn, got %#v", page0["prompt_anchor"])
	}
	if anchor["id"] != "u1" || anchor["cursor"] != "cur2" || anchor["preview"] != "Explain the architecture" {
		t.Fatalf("unexpected OpenCode prompt_anchor: %#v", anchor)
	}

	// 2. Direct jump with cursor="cur2" returns the page containing u1 without extra anchor.
	jumpedRaw, err := runCommand(t, client, work, "threads/read", map[string]any{
		"thread_id": "ses_long", "include_turns": true, "limit": 10, "cursor": "cur2",
	})
	if err != nil {
		t.Fatal(err)
	}
	jumped := jumpedRaw.(map[string]any)
	if jumped["prompt_anchor"] != nil {
		t.Fatalf("expected no older prompt_anchor at start of session, got %#v", jumped["prompt_anchor"])
	}

	// 3. Short turn where page 0 already includes a user prompt -> zero extra backward page fetches!
	beforeShort := msgFetches
	shortPageRaw, err := runCommand(t, client, work, "threads/read", map[string]any{
		"thread_id": "ses_short", "include_turns": true, "limit": 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if msgFetches-beforeShort != 1 {
		t.Fatalf("expected exactly 1 message page fetch for short turn, got %d", msgFetches-beforeShort)
	}
	shortPage := shortPageRaw.(map[string]any)
	if shortPage["prompt_anchor"] != nil {
		t.Fatalf("expected nil prompt_anchor when page 0 already contains user prompt, got %#v", shortPage["prompt_anchor"])
	}
}

func TestOpenCodePromptAnchorSkipsUnprojectableAttachmentAndUsesSynthesizerCache(t *testing.T) {
	work := testAbsPath("work")
	workJSON := jsonString(work)
	var msgFetches int
	server, _ := fakeServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		switch r.URL.Path {
		case "/api/session/ses_cache":
			jsonResponse(w, 200, `{"data":{"id":"ses_cache","title":"Cache","location":{"directory":`+workJSON+`}}}`)
		case "/api/session/ses_cache/message":
			msgFetches++
			switch r.URL.Query().Get("cursor") {
			case "":
				jsonResponse(w, 200, `{"data":[{"id":"a10","type":"assistant","text":"tail"}],"cursor":{"next":"cur1"}}`)
			case "cur1":
				// User message with empty text and an unprojectable attachment (http:// URI, dropped by projectAttachments).
				jsonResponse(w, 200, `{"data":[{"id":"u_invalid","type":"user","text":"","files":[{"name":"bad.png","url":"https://example.com/bad.png"}]}],"cursor":{"next":"cur2"}}`)
			case "cur2":
				jsonResponse(w, 200, `{"data":[{"id":"u_valid","type":"user","text":"Real valid prompt"}],"cursor":{"next":null}}`)
			default:
				http.NotFound(w, r)
			}
		default:
			jsonResponse(w, 200, `{"data":[]}`)
		}
	})
	client := NewClient(server.URL, server.Client(), work)
	synth := NewSynthesizer(work, nil)
	params, err := json.Marshal(map[string]any{"thread_id": "ses_cache", "include_turns": true, "limit": 10})
	if err != nil {
		t.Fatal(err)
	}
	// First read scans cur1 (skips u_invalid whose attachment projectAttachments drops) -> finds u_valid at cur2.
	firstRaw, err := handleEvents(context.Background(), work, bridge.Command{Method: "threads/read", Params: params}, client.Call, nil, synth)
	if err != nil {
		t.Fatal(err)
	}
	first := firstRaw.(map[string]any)
	anchor, ok := first["prompt_anchor"].(map[string]any)
	if !ok {
		t.Fatalf("expected prompt_anchor skipping unprojectable user message, got %#v", first["prompt_anchor"])
	}
	if anchor["id"] != "u_valid" || anchor["cursor"] != "cur2" || anchor["preview"] != "Real valid prompt" {
		t.Fatalf("unexpected anchor: %#v", anchor)
	}
	if msgFetches != 3 {
		t.Fatalf("expected 3 message fetches on cold scan (page0 + cur1 + cur2), got %d", msgFetches)
	}

	// Second read on the exact same page hits Synthesizer cache with 0 backward scan fetches (only page 0 fetched).
	beforeSecond := msgFetches
	secondRaw, err := handleEvents(context.Background(), work, bridge.Command{Method: "threads/read", Params: params}, client.Call, nil, synth)
	if err != nil {
		t.Fatal(err)
	}
	if msgFetches-beforeSecond != 1 {
		t.Fatalf("expected cached prompt_anchor to perform 1 page fetch total, got %d", msgFetches-beforeSecond)
	}
	second := secondRaw.(map[string]any)
	cachedAnchor, ok := second["prompt_anchor"].(map[string]any)
	if !ok || cachedAnchor["id"] != "u_valid" || cachedAnchor["cursor"] != "cur2" {
		t.Fatalf("unexpected cached prompt_anchor: %#v", second["prompt_anchor"])
	}

	// Saturated anchorScanSlots skips backward scan immediately without blocking threads/read.
	synth.storePromptAnchor("ses_cache\x0010\x00cur1", nil)
	synth.mu.Lock()
	delete(synth.promptAnchors, "ses_cache\x0010\x00cur1")
	synth.mu.Unlock()
	synth.anchorScanSlots <- struct{}{}
	synth.anchorScanSlots <- struct{}{}
	defer func() { <-synth.anchorScanSlots; <-synth.anchorScanSlots }()
	beforeSat := msgFetches
	satRaw, err := handleEvents(context.Background(), work, bridge.Command{Method: "threads/read", Params: params}, client.Call, nil, synth)
	if err != nil {
		t.Fatal(err)
	}
	if msgFetches-beforeSat != 1 {
		t.Fatalf("expected saturated anchorScanSlots to skip backward scan (1 fetch), got %d", msgFetches-beforeSat)
	}
	if satRaw.(map[string]any)["prompt_anchor"] != nil {
		t.Fatalf("expected nil prompt_anchor when scan slots are saturated, got %#v", satRaw.(map[string]any)["prompt_anchor"])
	}
}
