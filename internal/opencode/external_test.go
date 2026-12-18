//go:build !windows

package opencode

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
)

func writeServiceDescriptor(t *testing.T, dir, id, version, urlStr, password string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, "service.json")
	raw, err := json.Marshal(map[string]any{
		"id":       id,
		"version":  version,
		"url":      urlStr,
		"pid":      os.Getpid(),
		"password": password,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkBasicAuth(r *http.Request, wantPassword string) bool {
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(authUsername+":"+wantPassword))
	return r.Header.Get("Authorization") == want
}

func TestReadExternalServiceSecurityBoundaries(t *testing.T) {
	dir := canonicalTestDir(t)
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}

	// Missing file -> errExternalServiceMissing.
	if _, err := readExternalService(filepath.Join(dir, "missing.json")); !errors.Is(err, errExternalServiceMissing) {
		t.Fatalf("missing descriptor err=%v, want errExternalServiceMissing", err)
	}

	// World-readable file (0644) rejected without leaking secret.
	secret := "super-secret-token-xyz"
	badPerm := writeServiceDescriptor(t, dir, "svc-1", "2.4.3", "http://127.0.0.1:49999", secret, 0644)
	if _, err := readExternalService(badPerm); err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "49999") {
		t.Fatalf("expected 0644 rejection without secret leak, got %v", err)
	}

	// Symlink rejected.
	validFile := writeServiceDescriptor(t, dir, "svc-2", "2.4.3", "http://127.0.0.1:49999", secret, 0600)
	linkPath := filepath.Join(dir, "link-service.json")
	if err := os.Symlink(validFile, linkPath); err != nil {
		t.Fatal(err)
	}
	if _, err := readExternalService(linkPath); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("expected symlink rejection without secret leak, got %v", err)
	}

	// Non-loopback / malformed URLs rejected.
	for _, badURL := range []string{
		"http://10.0.0.1:49999",
		"https://127.0.0.1:49999",
		"http://user:pass@127.0.0.1:49999",
		"http://127.0.0.1:49999/api",
		"http://127.0.0.1:49999?x=1",
		"http://127.0.0.1:0",
		"http://127.0.0.1:70000",
		"http://example.com:49999",
	} {
		p := writeServiceDescriptor(t, dir, "svc-url", "2.4.3", badURL, secret, 0600)
		if _, err := readExternalService(p); err == nil || strings.Contains(err.Error(), secret) {
			t.Fatalf("expected bad URL %q rejection without secret leak, got %v", badURL, err)
		}
	}

	// Incompatible version rejected.
	oldVer := writeServiceDescriptor(t, dir, "svc-old", "2.3.9", "http://127.0.0.1:49999", secret, 0600)
	if _, err := readExternalService(oldVer); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("expected old version rejection, got %v", err)
	}

	// Valid loopback IPv4/localhost/IPv6 descriptor succeeds.
	for _, goodURL := range []string{"http://127.0.0.1:49374", "http://localhost:49374", "http://[::1]:49374"} {
		p := writeServiceDescriptor(t, dir, "svc-ok", "2.4.3", goodURL, secret, 0600)
		cfg, err := readExternalService(p)
		if err != nil || cfg.baseURL != goodURL || cfg.password != secret {
			t.Fatalf("valid URL %q failed: cfg=%+v err=%v", goodURL, cfg, err)
		}
	}
}

func TestDiscoverThreadsExternalSyncPaginationCachingAndFallback(t *testing.T) {
	wsA := canonicalTestDir(t)
	wsB := canonicalTestDir(t)
	stateDir := canonicalTestDir(t)
	if err := os.Chmod(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	svcDir := canonicalTestDir(t)
	if err := os.Chmod(svcDir, 0700); err != nil {
		t.Fatal(err)
	}
	password := "ext-secret-pass-1"
	var listCalls atomic.Int32
	var cyclic atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !checkBasicAuth(r, password) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/info":
			jsonResponse(w, http.StatusOK, `{"version":"2.4.3"}`)
		case "/api/session":
			listCalls.Add(1)
			dir := r.URL.Query().Get("directory")
			cursor := r.URL.Query().Get("cursor")
			if cyclic.Load() {
				jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":[{"id":"ses_cyc","title":"Loop","location":{"directory":%q}}],"cursor":{"next":"repeat-cursor"}}`, wsA))
				return
			}
			if dir == wsA {
				jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":[
					{"id":"ses_a1","title":"CLI A1","location":{"directory":%q}},
					{"id":"ses_a_child","parentID":"ses_a1","title":"Child subagent","location":{"directory":%q}}
				],"cursor":{"next":null}}`, wsA, wsA))
				return
			}
			if cursor == "" {
				jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":[
					{"id":"ses_a1","title":"CLI A1 Updated","location":{"directory":%q}},
					{"id":"ses_missing","title":"Deleted dir","location":{"directory":"/nonexistent/modex/ws"}},
					{"id":"ses_b_child","parentID":"ses_b1","title":"Skip child","location":{"directory":%q}}
				],"cursor":{"next":"page-2"}}`, wsA, wsB))
				return
			}
			if cursor == "page-2" {
				jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":[
					{"id":"ses_b1","title":"CLI B1","location":{"directory":%q}},
					{"id":"ses_b2","title":"","location":{"directory":%q}}
				],"cursor":{"next":null}}`, wsB, wsB))
				return
			}
			jsonResponse(w, http.StatusOK, `{"data":[],"cursor":{"next":null}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	router := NewRouter(context.Background(), "missing-opencode", wsA, stateDir)
	defer router.Close()

	// Seed one managed session in wsA to ensure discovery never disturbs it.
	managed, err := router.registry.add("ses_managed_1", wsA, "projA", false)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Missing service.json with no external chats -> silent nil (no false warning).
	router.SetExternalServicePath(filepath.Join(svcDir, "absent.json"))
	if err := router.DiscoverThreads(context.Background(), wsA, true); err != nil {
		t.Fatalf("missing service.json for managed-only router should return nil, got %v", err)
	}

	// 2. Point to valid service.json and discover scoped to wsA (all=false).
	descPath := writeServiceDescriptor(t, svcDir, "svc-1", "2.4.3", srv.URL, password, 0600)
	router.SetExternalServicePath(descPath)
	router.SetDiscoveryCacheTTL(60 * time.Second)
	if err := router.DiscoverThreads(context.Background(), wsA, false); err != nil {
		t.Fatalf("scoped discovery failed: %v", err)
	}
	threads := router.Threads()
	if len(threads) != 2 {
		t.Fatalf("expected 1 managed + 1 external wsA session (subagent skipped), got %+v", threads)
	}
	// Verify external chat got adopted with source=external and title "CLI A1".
	extA1, ok := router.findNativeForSource(sourceExternal, wsA, "ses_a1")
	if !ok || extA1.Name != "CLI A1" {
		t.Fatalf("expected adopted external ses_a1, got ok=%v chat=%+v", ok, extA1)
	}
	// Rename extA1 in Modex: subsequent discovery must preserve user's custom name.
	if _, err := router.registry.setName(extA1.ID, "Custom Modex Title"); err != nil {
		t.Fatal(err)
	}

	// 3. Cached scoped call does not hit server again.
	callsBefore := listCalls.Load()
	if err := router.DiscoverThreads(context.Background(), wsA, false); err != nil {
		t.Fatalf("cached scoped discovery failed: %v", err)
	}
	if listCalls.Load() != callsBefore {
		t.Fatalf("expected cache hit for scoped discovery; calls %d -> %d", callsBefore, listCalls.Load())
	}

	// 4. Full discovery (all=true) bypasses scoped cache, paginates page-2, adopts wsB, skips missing dir & child, preserves custom title.
	if err := router.DiscoverThreads(context.Background(), wsA, true); err != nil {
		t.Fatalf("full discovery failed: %v", err)
	}
	extA1After, _ := router.registry.get(extA1.ID)
	if extA1After.Name != "Custom Modex Title" {
		t.Fatalf("discovery overwrote user custom title: %+v", extA1After)
	}
	if _, ok := router.findNativeForSource(sourceExternal, wsB, "ses_b1"); !ok {
		t.Fatalf("expected ses_b1 adopted from page 2")
	}
	if _, ok := router.findNativeForSource(sourceExternal, wsB, "ses_b2"); !ok {
		t.Fatalf("expected ses_b2 adopted from page 2")
	}
	if _, ok := router.findNativeForSource(sourceManaged, wsA, managed.Native); !ok {
		t.Fatalf("managed session lost after external discovery")
	}
	if len(router.Threads()) != 4 {
		t.Fatalf("expected 4 total threads (1 managed + 3 external), got %d: %+v", len(router.Threads()), router.Threads())
	}

	// 5. Repeated cursor fails safely without infinite loop.
	router.SetDiscoveryCacheTTL(0)
	cyclic.Store(true)
	if err := router.DiscoverThreads(context.Background(), wsA, true); err == nil {
		t.Fatalf("expected repeated cursor error")
	}
	cyclic.Store(false)

	// 6. Missing service.json or stale dead-PID descriptor AFTER external sessions exist
	// returns nil cleanly (external OpenCode simply isn't running) while preserving saved chats.
	router.SetExternalServicePath(filepath.Join(svcDir, "gone.json"))
	if err := router.DiscoverThreads(context.Background(), wsA, true); err != nil {
		t.Fatalf("expected nil when external service.json is absent, got %v", err)
	}
	stalePath := filepath.Join(svcDir, "stale-service.json")
	staleRaw, _ := json.Marshal(map[string]any{
		"id":       "svc-stale",
		"version":  "2.4.3",
		"url":      "http://127.0.0.1:1",
		"pid":      99999999,
		"password": password,
	})
	if err := os.WriteFile(stalePath, staleRaw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stalePath, 0600); err != nil {
		t.Fatal(err)
	}
	router.SetExternalServicePath(stalePath)
	if err := router.DiscoverThreads(context.Background(), wsA, true); err != nil {
		t.Fatalf("expected nil for stale dead-PID service.json, got %v", err)
	}
	if len(router.Threads()) != 4 {
		t.Fatalf("saved threads must survive stopped external service, got %d", len(router.Threads()))
	}

	// 7. Live-PID descriptor pointing to an unreachable port still surfaces an error.
	brokenPath := writeServiceDescriptor(t, svcDir, "svc-broken", "2.4.3", "http://127.0.0.1:1", password, 0600)
	router.SetExternalServicePath(brokenPath)
	if err := router.DiscoverThreads(context.Background(), wsA, true); err == nil {
		t.Fatalf("expected error when live-PID external service is unreachable")
	}

	// 8. Negative PID in service.json is rejected as invalid (not treated as clean absence).
	negPath := filepath.Join(svcDir, "neg-pid-service.json")
	negRaw, _ := json.Marshal(map[string]any{
		"id":       "svc-neg",
		"version":  "2.4.3",
		"url":      srv.URL,
		"pid":      -42,
		"password": password,
	})
	if err := os.WriteFile(negPath, negRaw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(negPath, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readExternalService(negPath); !errors.Is(err, errExternalServiceInvalid) {
		t.Fatalf("expected errExternalServiceInvalid for negative PID, got %v", err)
	}
}

func TestExternalDualSourceRoutingRotationSubagentsAndLifecycle(t *testing.T) {
	ws := canonicalTestDir(t)
	stateDir := canonicalTestDir(t)
	if err := os.Chmod(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	svcDir := canonicalTestDir(t)
	if err := os.Chmod(svcDir, 0700); err != nil {
		t.Fatal(err)
	}

	var managedHits atomic.Int32
	managedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		managedHits.Add(1)
		switch r.URL.Path {
		case "/api/session/ses_shared":
			jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":{"id":"ses_shared","title":"Managed Session","location":{"directory":%q}}}`, ws))
		case "/api/session/ses_shared/message":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"m1","type":"user","text":"from managed"}],"cursor":{"next":null}}`)
		case "/api/session":
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer managedSrv.Close()

	makeExtServer := func(pass, marker string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !checkBasicAuth(r, pass) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			switch {
			case r.URL.Path == "/api/info":
				jsonResponse(w, http.StatusOK, `{"version":"2.4.3"}`)
			case r.URL.Path == "/api/event":
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				<-r.Context().Done()
			case r.URL.Path == "/api/session" && r.URL.Query().Get("parentID") == "ses_shared":
				jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":[{"id":"ses_ext_sub","parentID":"ses_shared","agent":"reviewer","title":"Ext Sub","time":{"busy":2000},"location":{"directory":%q}}]}`, ws))
			case r.URL.Path == "/api/session":
				jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":[{"id":"ses_shared","title":"External %s","location":{"directory":%q}}],"cursor":{"next":null}}`, marker, ws))
			case r.URL.Path == "/api/session/ses_shared" && r.Method == http.MethodGet:
				jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":{"id":"ses_shared","title":"External %s","location":{"directory":%q}}}`, marker, ws))
			case r.URL.Path == "/api/session/ses_shared" && r.Method == http.MethodPatch:
				jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":{"id":"ses_shared","title":"Renamed Ext","location":{"directory":%q}}}`, ws))
			case r.URL.Path == "/api/session/ses_shared" && r.Method == http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			case r.URL.Path == "/api/session/ses_shared/fork":
				jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":{"id":"ses_ext_fork","title":"Forked Ext","location":{"directory":%q}}}`, ws))
			case r.URL.Path == "/api/session/ses_shared/message":
				jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":[{"id":"e1","type":"user","text":"from external %s"}],"cursor":{"next":null}}`, marker))
			case r.URL.Path == "/api/session/ses_ext_sub":
				jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":{"id":"ses_ext_sub","parentID":"ses_shared","agent":"reviewer","title":"Ext Sub","time":{"busy":2000},"location":{"directory":%q}}}`, ws))
			case r.URL.Path == "/api/session/ses_ext_sub/message":
				jsonResponse(w, http.StatusOK, `{"data":[{"id":"sub1","type":"assistant","content":[{"type":"text","text":"subagent output"}]}],"cursor":{"next":null}}`)
			default:
				http.NotFound(w, r)
			}
		}))
	}

	extSrv1 := makeExtServer("pass-1", "v1")
	defer extSrv1.Close()
	extSrv2 := makeExtServer("pass-2", "v2")
	defer extSrv2.Close()

	descPath := writeServiceDescriptor(t, svcDir, "svc-v1", "2.4.3", extSrv1.URL, "pass-1", 0600)
	router := NewRouter(context.Background(), "missing-opencode", ws, stateDir)
	defer router.Close()
	router.SetExternalServicePath(descPath)
	router.SetDiscoveryCacheTTL(60 * time.Second)

	// Wire a fake managed workspace alongside external service using the SAME native ID ("ses_shared")!
	managedClient := NewClient(managedSrv.URL, managedSrv.Client(), ws)
	managedSynth := NewSynthesizer(ws, nil)
	router.workspaces[ws] = &managedWorkspace{
		client:    managedClient,
		synth:     managedSynth,
		decisions: NewDecisions(ws, nil, managedSynth.TurnID, nil),
		stream:    NewStream(managedClient, managedSynth),
	}
	managedChat, err := router.registry.add("ses_shared", ws, "", false)
	if err != nil {
		t.Fatal(err)
	}

	// Discover external session (same native ID "ses_shared" in same workspace must coexist!).
	if err := router.DiscoverThreads(context.Background(), ws, false); err != nil {
		t.Fatalf("DiscoverThreads failed: %v", err)
	}
	extChat, ok := router.findNativeForSource(sourceExternal, ws, "ses_shared")
	if !ok || extChat.ID == managedChat.ID {
		t.Fatalf("expected distinct external chat alongside managed chat: managed=%+v ext=%+v", managedChat, extChat)
	}

	// Read managed chat -> hits managedSrv.
	readManagedParams, _ := json.Marshal(map[string]any{"thread_id": managedChat.ID, "workspace": ws, "include_turns": true, "limit": 10})
	managedRes, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: readManagedParams}, nil)
	if !handled || err != nil || !strings.Contains(mustMarshal(managedRes), "from managed") {
		t.Fatalf("managed read failed: handled=%v err=%v res=%+v", handled, err, managedRes)
	}
	beforeManaged := managedHits.Load()

	// Read external chat -> hits extSrv1 (NOT managedSrv), returns live external subagent oc-sub:ses_ext_sub.
	readExtParams, _ := json.Marshal(map[string]any{"thread_id": extChat.ID, "workspace": ws, "include_turns": true, "limit": 10})
	extRes, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: readExtParams}, nil)
	if !handled || err != nil || !strings.Contains(mustMarshal(extRes), "from external v1") {
		t.Fatalf("external read failed: handled=%v err=%v res=%+v", handled, err, extRes)
	}
	if managedHits.Load() != beforeManaged {
		t.Fatalf("external read unexpectedly touched managed server")
	}

	// Read external subagent (also verify post-restart lazy lookup with empty router.subagents!).
	router.mu.Lock()
	router.subagents = nil
	router.mu.Unlock()
	subParams, _ := json.Marshal(map[string]any{"thread_id": "oc-sub:ses_ext_sub", "workspace": ws, "include_turns": true, "limit": 10})
	subRes, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: subParams}, nil)
	if !handled || err != nil || !strings.Contains(mustMarshal(subRes), "subagent output") {
		t.Fatalf("external subagent post-restart lookup failed: handled=%v err=%v res=%+v", handled, err, subRes)
	}

	// Fork external chat -> forked chat retains source="external"!
	forkParams, _ := json.Marshal(map[string]any{"thread_id": extChat.ID, "workspace": ws})
	forkRes, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/fork", Params: forkParams}, nil)
	if !handled || err != nil {
		t.Fatalf("external fork failed: handled=%v err=%v", handled, err)
	}
	forkID := forkRes.(map[string]any)["thread"].(map[string]any)["id"].(string)
	forkRec, ok := router.registry.get(forkID)
	if !ok || forkRec.Source != sourceExternal || forkRec.Native != "ses_ext_fork" {
		t.Fatalf("forked external chat lost external source: %+v", forkRec)
	}

	// Rename external chat.
	renameParams, _ := json.Marshal(map[string]any{"thread_id": extChat.ID, "workspace": ws, "name": "Renamed Ext"})
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/rename", Params: renameParams}, nil); !handled || err != nil {
		t.Fatalf("external rename failed: handled=%v err=%v", handled, err)
	}

	// Service rotation: rewrite service.json to extSrv2 (new port & password) and verify transparent switch!
	writeServiceDescriptor(t, svcDir, "svc-v2", "2.4.3", extSrv2.URL, "pass-2", 0600)
	extRes2, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: readExtParams}, nil)
	if !handled || err != nil || !strings.Contains(mustMarshal(extRes2), "from external v2") {
		t.Fatalf("external read after service.json rotation failed: handled=%v err=%v res=%+v", handled, err, extRes2)
	}

	// Delete external chat removes it cleanly.
	delParams, _ := json.Marshal(map[string]any{"thread_id": extChat.ID, "workspace": ws, "confirm": true})
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/delete", Params: delParams}, nil); !handled || err != nil {
		t.Fatalf("external delete failed: handled=%v err=%v", handled, err)
	}
	if _, exists := router.registry.get(extChat.ID); exists {
		t.Fatalf("deleted external chat still in registry")
	}
}

func TestExternalSymlinkedWorkspaceArchiveAndNativeCLI(t *testing.T) {
	realWS := canonicalTestDir(t)
	linkWS := realWS + "-symlink"
	if err := os.Symlink(realWS, linkWS); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(linkWS) })
	stateDir := canonicalTestDir(t)
	if err := os.Chmod(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	svcDir := canonicalTestDir(t)
	if err := os.Chmod(svcDir, 0700); err != nil {
		t.Fatal(err)
	}
	fakeBin := filepath.Join(t.TempDir(), "opencode")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	pass := "sym-ext-pass"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !checkBasicAuth(r, pass) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/info":
			jsonResponse(w, http.StatusOK, `{"version":"2.4.3"}`)
		case "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			<-r.Context().Done()
		case "/api/session":
			if r.URL.Query().Get("parentID") == "ses_sym" {
				jsonResponse(w, http.StatusOK, `{"data":[]}`)
				return
			}
			// Server reports symlinked Location.Directory while Modex canonicalizes to realWS.
			jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":[{"id":"ses_sym","title":"Symlinked CLI","location":{"directory":%q}}],"cursor":{"next":null}}`, linkWS))
		case "/api/session/ses_sym":
			jsonResponse(w, http.StatusOK, fmt.Sprintf(`{"data":{"id":"ses_sym","title":"Symlinked CLI","location":{"directory":%q}}}`, linkWS))
		case "/api/session/ses_sym/message":
			jsonResponse(w, http.StatusOK, `{"data":[{"id":"u_sym","type":"user","text":"hello symlink"}],"cursor":{"next":null}}`)
		case "/api/session/ses_sym/permission", "/api/session/ses_sym/form":
			jsonResponse(w, http.StatusOK, `{"data":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	descPath := writeServiceDescriptor(t, svcDir, "svc-sym", "2.4.3", srv.URL, pass, 0600)
	router := NewRouter(context.Background(), fakeBin, realWS, stateDir)
	defer router.Close()
	router.SetExternalServicePath(descPath)

	if err := router.DiscoverThreads(context.Background(), realWS, true); err != nil {
		t.Fatalf("DiscoverThreads failed: %v", err)
	}
	extChat, ok := router.findNativeForSource(sourceExternal, realWS, "ses_sym")
	if !ok {
		t.Fatalf("expected symlinked external session adopted under canonical realWS")
	}

	// Reading adopted symlinked session succeeds (no "thread outside workspace").
	readParams, _ := json.Marshal(map[string]any{"thread_id": extChat.ID, "workspace": realWS, "include_turns": true, "limit": 10})
	res, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: readParams}, nil)
	if !handled || err != nil || !strings.Contains(mustMarshal(res), "hello symlink") {
		t.Fatalf("reading symlinked external session failed: handled=%v err=%v res=%+v", handled, err, res)
	}

	// NativeCLI hands off external loopback server URL + password and releases cleanly.
	handoff, err := router.NativeCLI(context.Background(), realWS, extChat.ID)
	if err != nil || handoff["server"] != srv.URL || handoff["password"] != pass || handoff["session_id"] != "ses_sym" {
		t.Fatalf("external NativeCLI failed: handoff=%+v err=%v", handoff, err)
	}
	router.ReleaseNativeCLI(extChat.ID)
	router.ReleaseNativeCLIs()

	// Archive + unarchive external chat works and survives re-discovery without duplication.
	archParams, _ := json.Marshal(map[string]any{"thread_id": extChat.ID, "workspace": realWS})
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/archive", Params: archParams}, nil); !handled || err != nil {
		t.Fatalf("external archive failed: handled=%v err=%v", handled, err)
	}
	if len(router.Threads()) != 0 || len(router.ThreadsFiltered(true)) != 1 {
		t.Fatalf("unexpected archived thread counts: active=%d archived=%d", len(router.Threads()), len(router.ThreadsFiltered(true)))
	}
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/unarchive", Params: archParams}, nil); !handled || err != nil {
		t.Fatalf("external unarchive failed: handled=%v err=%v", handled, err)
	}
	if len(router.Threads()) != 1 {
		t.Fatalf("expected unarchived thread back in active list")
	}
}

func mustMarshal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestLiveExternalOpenCodeServiceReadOnly(t *testing.T) {
	if os.Getenv("MODEX_OPENCODE_LIVE_SMOKE") != "1" {
		t.Skip("set MODEX_OPENCODE_LIVE_SMOKE=1 to run read-only smoke test against local opencode service")
	}
	stateDir := canonicalTestDir(t)
	if err := os.Chmod(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r := NewRouter(ctx, "opencode", "/home/warmdev/Workspace/modex", stateDir)
	defer r.Close()
	if err := r.DiscoverThreads(ctx, "/home/warmdev/Workspace/modex", true); err != nil {
		t.Fatalf("live DiscoverThreads failed: %v", err)
	}
	threads := r.Threads()
	if len(threads) == 0 {
		t.Fatalf("expected live external sessions to be discovered")
	}
	var chosen map[string]any
	for _, th := range threads {
		if th["cwd"] == "/home/warmdev/Workspace/modex" {
			chosen = th
			break
		}
	}
	if chosen == nil {
		chosen = threads[0]
	}
	id := chosen["id"].(string)
	ws := chosen["cwd"].(string)
	params, _ := json.Marshal(map[string]any{"thread_id": id, "workspace": ws, "include_turns": true, "limit": 5})
	res, handled, err := r.Handle(ctx, bridge.Command{Method: "threads/read", Params: params}, nil)
	if !handled || err != nil {
		t.Fatalf("live external threads/read failed: handled=%v err=%v", handled, err)
	}
	raw := mustMarshal(res)
	if cfg, cfgErr := readExternalService(defaultExternalServicePath()); cfgErr == nil && cfg.password != "" && strings.Contains(raw, cfg.password) {
		t.Fatalf("live response leaked external service password")
	}
	m := res.(map[string]any)
	msgs := m["messages"].([]map[string]any)
	t.Logf("live external sync OK: discovered=%d sample_cwd=%s msg_count=%d active=%v rev_present=%v", len(threads), ws, len(msgs), m["active_turn"], m["history_revision"] != "")
}

func TestExternalOfflineDeleteDismissesAndLiveDiscoveryPrunesMissing(t *testing.T) {
	ws := canonicalTestDir(t)
	stateDir := canonicalTestDir(t)
	if err := os.Chmod(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	svcDir := canonicalTestDir(t)
	if err := os.Chmod(svcDir, 0700); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	liveSessions := []map[string]any{
		{"id": "ses_keep", "title": "Keep Me", "location": map[string]any{"directory": ws}},
		{"id": "ses_dismiss", "title": "Dismiss Offline", "location": map[string]any{"directory": ws}},
		{"id": "ses_gone", "title": "Deleted On Desktop", "location": map[string]any{"directory": ws}},
	}
	password := "ext-lifecycle-pass"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !checkBasicAuth(r, password) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/info":
			jsonResponse(w, http.StatusOK, `{"version":"2.4.3"}`)
		case "/api/session":
			mu.Lock()
			payload, _ := json.Marshal(map[string]any{"data": liveSessions, "cursor": map[string]any{"next": nil}})
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	descPath := writeServiceDescriptor(t, svcDir, "svc-life", "2.4.3", srv.URL, password, 0600)
	router := NewRouter(context.Background(), "missing-opencode", ws, stateDir)
	defer router.Close()
	router.SetExternalServicePath(descPath)
	router.SetDiscoveryCacheTTL(0)

	// Seed one managed session that must never be pruned by external discovery.
	managed, err := router.registry.add("ses_managed", ws, "", false)
	if err != nil {
		t.Fatal(err)
	}

	if err := router.DiscoverThreads(context.Background(), ws, true); err != nil {
		t.Fatalf("initial discovery failed: %v", err)
	}
	dismissChat, ok := router.findNativeForSource(sourceExternal, ws, "ses_dismiss")
	if !ok {
		t.Fatal("expected ses_dismiss to be adopted")
	}

	// 1. Stop external service (missing service.json).
	router.SetExternalServicePath(filepath.Join(svcDir, "stopped.json"))

	// Delete without confirm=true must still reject.
	noConfirm, _ := json.Marshal(map[string]any{"thread_id": dismissChat.ID, "workspace": ws})
	if _, _, err := router.Handle(context.Background(), bridge.Command{Method: "threads/delete", Params: noConfirm}, nil); err == nil {
		t.Fatal("offline external delete succeeded without confirm=true")
	}

	// Delete with confirm=true dismisses it cleanly from Modex even while daemon is stopped.
	withConfirm, _ := json.Marshal(map[string]any{"thread_id": dismissChat.ID, "workspace": ws, "confirm": true})
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/delete", Params: withConfirm}, nil); !handled || err != nil {
		t.Fatalf("offline external delete failed: handled=%v err=%v", handled, err)
	}
	if _, ok := router.findNativeForSource(sourceExternal, ws, "ses_dismiss"); ok {
		t.Fatal("dismissed external chat still visible in findNativeForSource")
	}
	for _, th := range router.Threads() {
		if th["id"] == dismissChat.ID {
			t.Fatalf("dismissed chat still listed in Threads(): %+v", th)
		}
	}
	if _, _, err := router.Handle(context.Background(), bridge.Command{Method: "threads/resume", Params: noConfirm}, nil); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected dismissed chat resume to return not found, got %v", err)
	}

	// 2. Restart external service while ses_dismiss still exists upstream and ses_gone was deleted on desktop.
	mu.Lock()
	liveSessions = []map[string]any{
		{"id": "ses_keep", "title": "Keep Me", "location": map[string]any{"directory": ws}},
		{"id": "ses_dismiss", "title": "Dismiss Offline", "location": map[string]any{"directory": ws}},
	}
	mu.Unlock()
	router.SetExternalServicePath(descPath)
	if err := router.DiscoverThreads(context.Background(), ws, true); err != nil {
		t.Fatalf("rediscovery failed: %v", err)
	}

	// ses_dismiss must NOT resurrect, ses_gone MUST be auto-pruned, ses_keep & managed MUST remain.
	if _, ok := router.findNativeForSource(sourceExternal, ws, "ses_dismiss"); ok {
		t.Fatal("dismissed external chat resurrected after service restart")
	}
	if _, ok := router.findNativeForSource(sourceExternal, ws, "ses_gone"); ok {
		t.Fatal("session deleted on desktop was not pruned by full external discovery")
	}
	if _, ok := router.findNativeForSource(sourceExternal, ws, "ses_keep"); !ok {
		t.Fatal("live external session ses_keep was unexpectedly pruned")
	}
	if _, ok := router.findNativeForSource(sourceManaged, ws, managed.Native); !ok {
		t.Fatal("managed session was unexpectedly pruned")
	}
	if len(router.Threads()) != 2 {
		t.Fatalf("expected 2 visible threads (managed + ses_keep), got %+v", router.Threads())
	}

	// 3. Once upstream also deletes ses_dismiss, the dismissed tombstone itself is garbage-collected.
	mu.Lock()
	liveSessions = []map[string]any{
		{"id": "ses_keep", "title": "Keep Me", "location": map[string]any{"directory": ws}},
	}
	mu.Unlock()
	if err := router.DiscoverThreads(context.Background(), ws, true); err != nil {
		t.Fatalf("gc rediscovery failed: %v", err)
	}
	router.registry.mu.Lock()
	_, tombstoneStillPresent := router.registry.chats[dismissChat.ID]
	router.registry.mu.Unlock()
	if tombstoneStillPresent {
		t.Fatal("expected dismissed tombstone to be pruned once session no longer exists upstream")
	}
}

func TestExternalLifecycleEdgeGuardsAndConcurrency(t *testing.T) {
	wsA := canonicalTestDir(t)
	wsB := canonicalTestDir(t)
	stateDir := canonicalTestDir(t)
	if err := os.Chmod(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	svcDir := canonicalTestDir(t)
	if err := os.Chmod(svcDir, 0700); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	liveSessions := []map[string]any{
		{"id": "ses_a", "title": "Session A", "location": map[string]any{"directory": wsA}},
		{"id": "ses_b", "title": "Session B", "location": map[string]any{"directory": wsB}},
		{"id": "ses_busy", "title": "Busy External", "location": map[string]any{"directory": wsA}},
	}
	scanStarted := make(chan struct{}, 1)
	releaseScan := make(chan struct{})
	gateScan := false
	password := "edge-guard-pass"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !checkBasicAuth(r, password) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/info":
			jsonResponse(w, http.StatusOK, `{"version":"2.4.3"}`)
		case "/api/session":
			mu.Lock()
			doGate := gateScan
			mu.Unlock()
			if doGate {
				select {
				case scanStarted <- struct{}{}:
				default:
				}
				<-releaseScan
			}
			dirFilter := r.URL.Query().Get("directory")
			mu.Lock()
			var filtered []map[string]any
			for _, s := range liveSessions {
				loc := s["location"].(map[string]any)["directory"].(string)
				if dirFilter == "" || loc == dirFilter {
					filtered = append(filtered, s)
				}
			}
			payload, _ := json.Marshal(map[string]any{"data": filtered, "cursor": map[string]any{"next": nil}})
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	descPath := writeServiceDescriptor(t, svcDir, "svc-edge", "2.4.3", srv.URL, password, 0600)
	router := NewRouter(context.Background(), "missing-opencode", wsA, stateDir)
	defer router.Close()
	router.SetExternalServicePath(descPath)
	router.SetDiscoveryCacheTTL(0)

	if err := router.DiscoverThreads(context.Background(), wsA, true); err != nil {
		t.Fatal(err)
	}
	chatA, ok := router.findNativeForSource(sourceExternal, wsA, "ses_a")
	if !ok {
		t.Fatal("missing ses_a")
	}
	chatBusy, ok := router.findNativeForSource(sourceExternal, wsA, "ses_busy")
	if !ok {
		t.Fatal("missing ses_busy")
	}

	// 1. Scoped discovery (all=false) in wsA must NOT prune wsB sessions.
	if err := router.DiscoverThreads(context.Background(), wsA, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := router.findNativeForSource(sourceExternal, wsB, "ses_b"); !ok {
		t.Fatal("scoped discovery pruned external session from another workspace")
	}

	// 2. Concurrent mid-scan external session addition (e.g. threads/fork) must NOT be pruned by full scan.
	mu.Lock()
	gateScan = true
	mu.Unlock()
	scanDone := make(chan error, 1)
	go func() {
		scanDone <- router.DiscoverThreads(context.Background(), wsA, true)
	}()
	<-scanStarted
	forkedMidScan, err := router.registry.addWithSource("ses_mid_scan_fork", wsA, "", false, sourceExternal)
	if err != nil {
		close(releaseScan)
		t.Fatal(err)
	}
	mu.Lock()
	gateScan = false
	mu.Unlock()
	close(releaseScan)
	if err := <-scanDone; err != nil {
		t.Fatal(err)
	}
	if _, ok := router.registry.get(forkedMidScan.ID); !ok {
		t.Fatal("full scan TOCTOU pruned external chat created after scan started")
	}

	// 3. Starting turn (BeginStart) protects an external session from pruning AND offline delete!
	synth := NewSynthesizer(wsA, nil)
	doneStarting := synth.BeginStart("ses_busy")
	router.mu.Lock()
	router.externalWorkspaces[wsA] = &managedWorkspace{
		client: NewClient(srv.URL, srv.Client(), wsA),
		synth:  synth,
	}
	router.mu.Unlock()
	mu.Lock()
	liveSessions = []map[string]any{
		{"id": "ses_a", "title": "Session A", "location": map[string]any{"directory": wsA}},
		{"id": "ses_b", "title": "Session B", "location": map[string]any{"directory": wsB}},
	}
	mu.Unlock()
	if err := router.DiscoverThreads(context.Background(), wsA, true); err != nil {
		t.Fatal(err)
	}
	if _, ok := router.registry.get(chatBusy.ID); !ok {
		doneStarting()
		t.Fatal("pruneMissingExternal deleted external session while BeginStart was active")
	}

	// 4. Dead-PID service.json: resume returns exact wire error (no internal sentinel leak),
	//    busy offline delete rejects, idle offline delete dismisses & survives restart!
	deadPath := filepath.Join(svcDir, "dead-pid.json")
	deadRaw, _ := json.Marshal(map[string]any{
		"id": "svc-dead", "version": "2.4.3", "url": "http://127.0.0.1:1", "pid": 99999999, "password": password,
	})
	_ = os.WriteFile(deadPath, deadRaw, 0600)
	_ = os.Chmod(deadPath, 0600)
	router.SetExternalServicePath(deadPath)

	resumeA, _ := json.Marshal(map[string]any{"thread_id": chatA.ID, "workspace": wsA})
	if _, _, err := router.Handle(context.Background(), bridge.Command{Method: "threads/resume", Params: resumeA}, nil); err == nil || err.Error() != "external OpenCode service is unavailable" {
		doneStarting()
		t.Fatalf("unexpected wire error for offline resume: got %v want exact 'external OpenCode service is unavailable'", err)
	}
	delBusy, _ := json.Marshal(map[string]any{"thread_id": chatBusy.ID, "workspace": wsA, "confirm": true})
	if _, _, err := router.Handle(context.Background(), bridge.Command{Method: "threads/delete", Params: delBusy}, nil); err == nil || !strings.Contains(err.Error(), "busy") {
		doneStarting()
		t.Fatalf("expected busy rejection on offline delete while IsStarting, got %v", err)
	}
	doneStarting()

	// Invalid service.json (corrupt JSON) must REJECT threads/delete rather than silently dismissing!
	badPath := filepath.Join(svcDir, "corrupt.json")
	_ = os.WriteFile(badPath, []byte("{not-json"), 0600)
	_ = os.Chmod(badPath, 0600)
	router.SetExternalServicePath(badPath)
	delA, _ := json.Marshal(map[string]any{"thread_id": chatA.ID, "workspace": wsA, "confirm": true})
	if _, _, err := router.Handle(context.Background(), bridge.Command{Method: "threads/delete", Params: delA}, nil); err == nil {
		t.Fatal("expected corrupt service.json to reject threads/delete instead of dismissing")
	}

	// Switch back to dead-PID service.json: dismiss succeeds and persists across Router restart!
	router.SetExternalServicePath(deadPath)
	if _, handled, err := router.Handle(context.Background(), bridge.Command{Method: "threads/delete", Params: delA}, nil); !handled || err != nil {
		t.Fatalf("dead-PID offline delete failed: handled=%v err=%v", handled, err)
	}

	reopened := NewRouter(context.Background(), "missing-opencode", wsA, stateDir)
	defer reopened.Close()
	reopened.SetExternalServicePath(descPath)
	reopened.SetDiscoveryCacheTTL(0)
	if err := reopened.DiscoverThreads(context.Background(), wsA, true); err != nil {
		t.Fatalf("reopened discovery failed: %v", err)
	}
	if _, ok := reopened.findNativeForSource(sourceExternal, wsA, "ses_a"); ok {
		t.Fatal("dismissed external chat resurrected after Router restart + live rediscovery")
	}
}

func TestExternalDiscoveryPropagatesUpdatedAtAndSortsThreadsFiltered(t *testing.T) {
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	svcDir := t.TempDir()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/info":
			_, _ = w.Write([]byte(`{"version":"2.4.3"}`))
		case "/api/session":
			resp, _ := json.Marshal(map[string]any{
				"data": []map[string]any{
					{"id": "ses_aaa_older", "title": "Older", "location": map[string]string{"directory": ws}, "time": map[string]int64{"created": 1700000001000, "updated": 1700000010000}},
					{"id": "ses_zzz_newer", "title": "Newer", "location": map[string]string{"directory": ws}, "time": map[string]int64{"created": 1700000002000, "updated": 1700000090000}},
					{"id": "ses_zero", "title": "Unstamped", "location": map[string]string{"directory": ws}},
				},
				"cursor": map[string]any{"next": nil},
			})
			_, _ = w.Write(resp)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	descPath := writeServiceDescriptor(t, svcDir, "svc-recency", "2.4.3", srv.URL, "pw", 0600)

	router := NewRouter(context.Background(), "missing-opencode", ws, stateDir)
	defer router.Close()
	router.SetExternalServicePath(descPath)
	router.SetDiscoveryCacheTTL(0)
	if err := router.DiscoverThreads(context.Background(), ws, true); err != nil {
		t.Fatalf("DiscoverThreads failed: %v", err)
	}

	list := router.ThreadsFiltered(false)
	if len(list) != 3 {
		t.Fatalf("expected 3 external chats, got %d: %+v", len(list), list)
	}
	if list[0]["name"] != "Newer" || list[0]["updated_at_ms"] != int64(1700000090000) || list[0]["updated_at"] != int64(1700000090) {
		t.Fatalf("expected newest OpenCode chat first with timestamps, got %+v", list[0])
	}
	if list[1]["name"] != "Older" || list[1]["updated_at_ms"] != int64(1700000010000) {
		t.Fatalf("expected older stamped OpenCode chat second, got %+v", list[1])
	}
	if _, hasZero := list[2]["updated_at_ms"]; list[2]["name"] != "Unstamped" || hasZero {
		t.Fatalf("expected unstamped chat last without fabricated timestamp, got %+v", list[2])
	}
}

func TestRouterWarmDiscoveryCloseRaceAndStreamWG(t *testing.T) {
	ws := t.TempDir()
	for iter := 0; iter < 60; iter++ {
		router := NewRouter(context.Background(), "missing-opencode", ws, t.TempDir())
		router.SetDiscoveryCacheTTL(time.Minute)
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			router.WarmDiscovery()
		}()
		go func() {
			defer wg.Done()
			<-start
			router.Close()
		}()
		close(start)
		wg.Wait()
	}
}
