package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/hoststate"
)

func discoveryFixture(t *testing.T) (string, string, string, func(map[string]acp.Page), func() string) {
	t.Helper()
	root, bin, state := stage3RouterFixture(t)
	fixture := t.TempDir()
	pages, trace := filepath.Join(fixture, "pages.json"), filepath.Join(fixture, "methods")
	t.Setenv("MODEX_ROUTER_DISCOVERY_PAGES", pages)
	t.Setenv("MODEX_ROUTER_DISCOVERY_LOG", trace)
	write := func(value map[string]acp.Page) {
		t.Helper()
		b, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pages, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(trace)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(b)
	}
	return root, bin, state, write, read
}

func TestNativeDiscoveryAdoptsScopedAliasesThenGlobalAndReopensAfterRestart(t *testing.T) {
	root, bin, state, fixture, trace := discoveryFixture(t)
	other := canonicalTestDir(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("workspace symlinks are unavailable: %v", err)
	}
	file := filepath.Join(other, "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	existing := []record{
		{ID: "agy:empty", Native: "empty", Workspace: root, Projectless: true},
		{ID: "agy:busy", Native: "busy", Workspace: root, Project: "project", Name: "Keep this title", Model: "fixture-alt", Thinking: "low", Mode: "plan", ModeRestoreRequired: true},
		{ID: "agy:terminal", Native: "terminal", Workspace: root},
	}
	saved, err := json.Marshal(existing)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "antigravity-threads.json"), saved, 0600); err != nil {
		t.Fatal(err)
	}
	fixture(map[string]acp.Page{
		"": {NextCursor: "next", Sessions: []acp.Session{
			{ID: "native", CWD: alias, Title: "Native title"},
			{ID: "native", CWD: other, Title: "Other workspace title"},
			{ID: "busy", CWD: alias, Title: "Do not overwrite"},
			{ID: "terminal", CWD: root},
			{ID: "invalid-root", CWD: "relative"},
			{ID: "missing-root", CWD: filepath.Join(other, "missing")},
			{ID: "regular-file", CWD: file},
			{ID: "bad\nidentifier", CWD: root},
			{ID: strings.Repeat("X", 257), CWD: root},
			{ID: " ", CWD: root},
		}},
		"next": {Sessions: []acp.Session{
			{ID: "native", CWD: root, Title: "Overlap"},
			{ID: "invalid-title", CWD: root, Title: strings.Repeat("Y", 513)},
			{ID: "unsafe-title", CWD: root, Title: "Bad\x1bTitle"},
		}},
	})
	ctx := context.Background()
	r := New(ctx, bin, root, state)
	defer r.Close()
	r.chats["agy:busy"].active = "running"
	find := func(rows []map[string]any, workspace, title string) string {
		t.Helper()
		for _, row := range rows {
			if row["cwd"] == workspace && row["name"] == title {
				return row["id"].(string)
			}
		}
		t.Fatalf("missing discovered chat %q in %q", title, workspace)
		return ""
	}
	if err := r.DiscoverThreads(ctx, alias, false); err != nil {
		t.Fatal(err)
	}
	rows := r.Threads()
	if len(rows) != 6 {
		t.Fatalf("scoped discovery rows: %v", rows)
	}
	id := find(rows, root, "Native title")
	if !strings.HasPrefix(id, "agy:") || id == "agy:native" || find(rows, root, "Keep this title") != "agy:busy" {
		t.Fatalf("invalid identities: %v", rows)
	}
	if err := r.DiscoverThreads(ctx, root, true); err != nil {
		t.Fatal(err)
	}
	rows = r.Threads()
	if len(rows) != 7 || find(rows, root, "Native title") != id || find(rows, other, "Other workspace title") == id {
		t.Fatalf("global discovery rows: %v", rows)
	}
	for _, before := range existing {
		if r.chats[before.ID].record != before {
			t.Fatalf("discovery changed existing record %s", before.ID)
		}
	}
	if r.chats["agy:busy"].active != "running" {
		t.Fatal("discovery cleared ownership")
	}
	if calls := trace(); calls != "initialize\nsession/list\nsession/list\nsession/list\nsession/list\n" {
		t.Fatalf("discovery used unexpected native operations: %q", calls)
	}
	open := func(r *Router) {
		t.Helper()
		params, _ := json.Marshal(map[string]any{"thread_id": id, "workspace": alias, "include_turns": true})
		value, handled, err := r.Handle(ctx, bridge.Command{Method: "threads/read", Params: params}, nil)
		if err != nil || !handled {
			t.Fatalf("open discovered chat: handled=%v err=%v", handled, err)
		}
		messages := value.(map[string]any)["messages"].([]message)
		if len(messages) != 1 || messages[0].Text != "restored" {
			t.Fatalf("native history missing: %v", messages)
		}
	}
	open(r)
	r.Close()
	restarted := New(ctx, bin, root, state)
	defer restarted.Close()
	if find(restarted.Threads(), root, "Load title") != id || len(restarted.Threads()) != 7 {
		t.Fatal("discovered conversation ID or native title did not persist")
	}
	open(restarted)
	if calls := trace(); strings.Count(calls, "session/load\n") != 2 || strings.Contains(calls, "session/prompt") {
		t.Fatalf("unexpected native operations while reopening: %q", calls)
	}
}

func TestNativeDiscoverySaveFailureDoesNotExposeUnstableIDs(t *testing.T) {
	root, bin, state, fixture, _ := discoveryFixture(t)
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native", CWD: root, Title: "Discover me"}}}})
	saved := []byte(`[{"id":"agy:saved","native_id":"saved","workspace":` + quote(root) + `}]`)
	path := filepath.Join(state, "antigravity-threads.json")
	if err := os.WriteFile(path, saved, 0600); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	away := filepath.Join(t.TempDir(), "state")
	if err := os.Rename(state, away); err != nil {
		t.Fatal(err)
	}
	if err := r.DiscoverThreads(context.Background(), root, false); err == nil {
		t.Fatal("discovery reported success without a durable save")
	}
	if rows := r.Threads(); len(rows) != 1 || rows[0]["id"] != "agy:saved" {
		t.Fatalf("failed save changed the exposed rows: %v", rows)
	}
	if err := os.Rename(away, state); err != nil {
		t.Fatal(err)
	}
	if found, err := os.ReadFile(path); err != nil || string(found) != string(saved) {
		t.Fatalf("failed batch changed saved rows: %v", err)
	}
	if err := r.DiscoverThreads(context.Background(), root, false); err != nil || len(r.Threads()) != 2 {
		t.Fatalf("retry did not adopt: %v, %d rows", err, len(r.Threads()))
	}
}

func TestNativeDiscoveryRejectsIncompleteOrUnboundedLists(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lists int
		pages func(acp.Session) map[string]acp.Page
	}{
		{"cycle", 3, func(row acp.Session) map[string]acp.Page {
			return map[string]acp.Page{
				"":  {Sessions: []acp.Session{row}, NextCursor: "a"},
				"a": {Sessions: []acp.Session{}, NextCursor: "b"},
				"b": {Sessions: []acp.Session{}, NextCursor: "a"},
			}
		}},
		{"page cap", 100, func(row acp.Session) map[string]acp.Page {
			pages := map[string]acp.Page{"": {Sessions: []acp.Session{row}, NextCursor: "1"}}
			for i := 1; i <= 100; i++ {
				pages[fmt.Sprint(i)] = acp.Page{Sessions: []acp.Session{}, NextCursor: fmt.Sprint(i + 1)}
			}
			return pages
		}},
		{"candidate cap", 1, func(row acp.Session) map[string]acp.Page {
			rows := make([]acp.Session, 10_001)
			for i := range rows {
				rows[i] = row
				rows[i].ID = fmt.Sprintf("native-%d", i)
			}
			return map[string]acp.Page{"": {Sessions: rows}}
		}},
		{"failed continuation", 2, func(row acp.Session) map[string]acp.Page {
			return map[string]acp.Page{"": {Sessions: []acp.Session{row}, NextCursor: "missing"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, bin, state, fixture, trace := discoveryFixture(t)
			fixture(tc.pages(acp.Session{ID: "native", CWD: root}))
			r := New(context.Background(), bin, root, state)
			defer r.Close()
			if err := r.DiscoverThreads(context.Background(), root, true); err == nil || len(r.Threads()) != 0 {
				t.Fatalf("incomplete discovery exposed a partial result: %v; %d rows", err, len(r.Threads()))
			}
			if calls := strings.Count(trace(), "session/list\n"); calls != tc.lists {
				t.Fatalf("native list calls = %d; want %d", calls, tc.lists)
			}
		})
	}
}

func TestNativeDiscoveryCancelsInFlightWithoutAdoptingFirstPage(t *testing.T) {
	root, bin, state, fixture, trace := discoveryFixture(t)
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native", CWD: root}}, NextCursor: "stall"}})
	t.Setenv("MODEX_ROUTER_DISCOVERY_STALL", "stall")
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	live, err := r.client(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- r.DiscoverThreads(ctx, root, false) }()
	deadline := time.After(5 * time.Second)
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for strings.Count(trace(), "session/list\n") < 2 {
		select {
		case err := <-result:
			t.Fatalf("discovery ended before cancellation: %v", err)
		case <-deadline:
			t.Fatal("discovery never requested its second page")
		case <-poll.C:
		}
	}
	visible := make(chan int, 1)
	go func() { visible <- len(r.Threads()) }()
	select {
	case count := <-visible:
		if count != 0 {
			t.Fatalf("discovery published %d rows before the final page", count)
		}
	case <-time.After(time.Second):
		t.Fatal("stalled discovery blocked registry reads")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) || len(r.Threads()) != 0 {
			t.Fatalf("canceled discovery published partial rows: %v; %d rows", err, len(r.Threads()))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("native list remained blocked after cancellation")
	}
	liveCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if _, err := live.List(liveCtx, ""); err != nil {
		t.Fatalf("canceling discovery broke the live chat client: %v", err)
	}
}

func TestNativeDiscoveryDoesNotDuplicateConcurrentCreation(t *testing.T) {
	root, bin, state, fixture, trace := discoveryFixture(t)
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native", CWD: root, Title: "Visible before session/new reply"}}}})
	release := filepath.Join(t.TempDir(), "new-reply")
	t.Setenv("MODEX_ROUTER_DISCOVERY_NEW_RELEASE", release)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := New(ctx, bin, root, state)
	defer r.Close()
	started := make(chan error, 1)
	go func() {
		_, _, err := r.Handle(ctx, bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity","project_id":"new-project"}`)}, nil)
		started <- err
	}()
	waitFor := func(method string) {
		t.Helper()
		for !strings.Contains(trace(), method+"\n") {
			select {
			case <-ctx.Done():
				t.Fatalf("fixture did not receive %s: %v", method, ctx.Err())
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	waitFor("session/new")
	discovered := make(chan error, 1)
	go func() { discovered <- r.DiscoverThreads(ctx, root, false) }()
	waitFor("session/list")
	select {
	case err := <-discovered:
		t.Fatalf("discovery completed while registration was pending: %v (%d rows)", err, len(r.Threads()))
	case <-time.After(200 * time.Millisecond):
		if len(r.Threads()) != 0 {
			t.Fatal("discovery exposed a native session before registration completed")
		}
	}
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if err := <-discovered; err != nil {
		t.Fatal(err)
	}
	rows := r.Threads()
	if len(rows) != 1 || rows[0]["projectId"] != "new-project" || rows[0]["name"] != nil {
		t.Fatalf("concurrent discovery lost the registered chat or its project: %v", rows)
	}
}

func TestNativeDiscoveryReusesWarmClientAndRetiresOnError(t *testing.T) {
	root, bin, state, fixture, trace := discoveryFixture(t)
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native-1", CWD: root, Title: "First"}}}})
	r := New(context.Background(), bin, root, state)
	defer r.Close()

	if err := r.DiscoverThreads(context.Background(), root, false); err != nil {
		t.Fatal(err)
	}
	if err := r.DiscoverThreads(context.Background(), root, false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(trace(), "initialize\n"); got != 1 {
		t.Fatalf("expected warm discovery client to initialize once across 2 calls, got %d", got)
	}
	if got := strings.Count(trace(), "session/list\n"); got != 2 {
		t.Fatalf("expected 2 session/list calls, got %d", got)
	}

	// Trigger a discovery cancellation/error and verify the client is retired so recovery initializes fresh.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.DiscoverThreads(canceled, root, false); err == nil {
		t.Fatal("expected discovery error on canceled context")
	}
	// Force client retirement by simulating an upstream error on a stalled second page.
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native-1", CWD: root}}, NextCursor: "missing"}})
	r.closeDiscoveryClient()
	if err := r.DiscoverThreads(context.Background(), root, false); err == nil {
		t.Fatal("expected discovery error on missing cursor")
	}
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native-1", CWD: root}}}})
	if err := r.DiscoverThreads(context.Background(), root, false); err != nil {
		t.Fatalf("recovery discovery failed: %v", err)
	}
	if got := strings.Count(trace(), "initialize\n"); got != 3 {
		t.Fatalf("expected retired discovery client to re-initialize after error, got %d", got)
	}
}

func TestNativeDiscoveryReusesWarmClientAcrossSSHPortChanges(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "")
	_ = os.Unsetenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE")
	t.Setenv("SSH_CONNECTION", "")
	_ = os.Unsetenv("SSH_CONNECTION")

	root, bin, state, fixture, trace := discoveryFixture(t)
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native-1", CWD: root, Title: "First"}}}})
	r := New(context.Background(), bin, root, state)
	defer r.Close()

	r.SetSSHConnection("10.0.0.1 50001 10.0.0.2 22")
	if err := r.DiscoverThreads(context.Background(), root, false); err != nil {
		t.Fatal(err)
	}
	r.SetSSHConnection("10.0.0.1 50002 10.0.0.2 22")
	if err := r.DiscoverThreads(context.Background(), root, false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(trace(), "initialize\n"); got != 1 {
		t.Fatalf("expected 1 initialize across SSH port changes under native credentials, got %d", got)
	}
	if got := strings.Count(trace(), "session/list\n"); got != 2 {
		t.Fatalf("expected 2 session/list calls with TTL=0, got %d", got)
	}

	r.SetDiscoveryCacheTTL(time.Minute)
	r.SetSSHConnection("10.0.0.1 50003 10.0.0.2 22")
	if err := r.DiscoverThreads(context.Background(), root, false); err != nil {
		t.Fatal(err)
	}
	r.SetSSHConnection("10.0.0.1 50004 10.0.0.2 22")
	if err := r.DiscoverThreads(context.Background(), root, false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(trace(), "initialize\n"); got != 1 {
		t.Fatalf("expected 1 initialize with TTL enabled across SSH port changes, got %d", got)
	}
	if got := strings.Count(trace(), "session/list\n"); got != 3 {
		t.Fatalf("expected cached hit on changed SSH port, got %d session/list calls", got)
	}
}

func TestNativeDiscoveryStaleWhileRevalidateAndFailureInvalidation(t *testing.T) {
	root, bin, state, fixture, trace := discoveryFixture(t)
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native-1", CWD: root, Title: "First"}}}})
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	r.SetDiscoveryCacheTTL(time.Minute)

	// Cold discovery populates cache.
	if err := r.DiscoverThreads(context.Background(), root, true); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(trace(), "session/list\n"); got != 1 {
		t.Fatalf("expected 1 cold session/list call, got %d", got)
	}

	// Fresh hit (< ttl/2) does not call session/list.
	if err := r.DiscoverThreads(context.Background(), root, true); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(trace(), "session/list\n"); got != 1 {
		t.Fatalf("fresh hit unexpectedly called session/list: got %d", got)
	}

	// Make cache stale (>= ttl/2) and add a second native session.
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{
		{ID: "native-1", CWD: root, Title: "First"},
		{ID: "native-2", CWD: root, Title: "Second"},
	}}})
	r.mu.Lock()
	for k, e := range r.discoveryAt {
		e.at = time.Now().Add(-35 * time.Second)
		r.discoveryAt[k] = e
	}
	r.mu.Unlock()

	if err := r.DiscoverThreads(context.Background(), root, true); err != nil {
		t.Fatalf("stale hit returned error: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		r.mu.Lock()
		refreshing := r.discoveryRefreshing
		r.mu.Unlock()
		if !refreshing && len(r.Threads()) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background SWR refresh did not adopt native-2 (threads=%d refreshing=%v)", len(r.Threads()), refreshing)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := strings.Count(trace(), "initialize\n"); got != 1 {
		t.Fatalf("expected SWR refresh to reuse warm client, got %d initialize calls", got)
	}
	if got := strings.Count(trace(), "session/list\n"); got != 2 {
		t.Fatalf("expected 2 session/list calls after SWR refresh, got %d", got)
	}

	// Trigger a failing background refresh and verify cache is cleared so next call surfaces error.
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native-1", CWD: root}}, NextCursor: "missing"}})
	r.mu.Lock()
	for k, e := range r.discoveryAt {
		e.at = time.Now().Add(-35 * time.Second)
		r.discoveryAt[k] = e
	}
	r.mu.Unlock()

	if err := r.DiscoverThreads(context.Background(), root, true); err != nil {
		t.Fatalf("stale hit before failing refresh returned error: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for {
		r.mu.Lock()
		refreshing := r.discoveryRefreshing
		cleared := len(r.discoveryAt) == 0
		r.mu.Unlock()
		if !refreshing && cleared {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("failed background refresh did not clear cache (refreshing=%v cleared=%v)", refreshing, cleared)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := r.DiscoverThreads(context.Background(), root, true); err == nil {
		t.Fatal("expected synchronous discovery error after background refresh cleared cache")
	}

	// Restore fresh entry, then expire it (age >= ttl) and verify synchronous fallthrough surfaces error.
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native-1", CWD: root}}}})
	if err := r.DiscoverThreads(context.Background(), root, true); err != nil {
		t.Fatalf("recovery discovery failed: %v", err)
	}
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native-1", CWD: root}}, NextCursor: "missing"}})
	r.mu.Lock()
	for k, e := range r.discoveryAt {
		e.at = time.Now().Add(-65 * time.Second)
		r.discoveryAt[k] = e
	}
	r.mu.Unlock()
	if err := r.DiscoverThreads(context.Background(), root, true); err == nil {
		t.Fatal("expected expired cache entry (age >= ttl) to fall through to synchronous discovery and fail")
	}
}

func TestNativeDiscoveryCancelWaitingOnLock(t *testing.T) {
	root, bin, state, fixture, trace := discoveryFixture(t)
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native-1", CWD: root}}, NextCursor: "stall"}})
	t.Setenv("MODEX_ROUTER_DISCOVERY_STALL", "stall")
	r := New(context.Background(), bin, root, state)
	defer r.Close()

	firstCtx, cancelFirst := context.WithCancel(context.Background())
	defer cancelFirst()
	firstDone := make(chan error, 1)
	go func() { firstDone <- r.DiscoverThreads(firstCtx, root, true) }()

	deadline := time.Now().Add(3 * time.Second)
	for strings.Count(trace(), "session/list\n") < 2 {
		if time.Now().After(deadline) {
			t.Fatal("first discovery never reached stalled second page")
		}
		time.Sleep(5 * time.Millisecond)
	}

	waitCtx, cancelWait := context.WithCancel(context.Background())
	waitDone := make(chan error, 1)
	go func() { waitDone <- r.DiscoverThreads(waitCtx, root, true) }()
	time.Sleep(25 * time.Millisecond)
	cancelWait()

	select {
	case err := <-waitDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled while waiting on discovery lock, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled caller remained blocked waiting on discovery lock")
	}

	cancelFirst()
	select {
	case <-firstDone:
	case <-time.After(2 * time.Second):
		t.Fatal("stalled first discovery did not exit after cancel")
	}
}

func TestNativeDiscoveryWarmDiscoveryAndCloseRaceClean(t *testing.T) {
	root, bin, state, fixture, trace := discoveryFixture(t)
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native-1", CWD: root, Title: "Warmed"}}}})
	r := New(context.Background(), bin, root, state)
	r.SetDiscoveryCacheTTL(time.Minute)

	r.WarmDiscovery()
	deadline := time.Now().Add(3 * time.Second)
	for {
		r.mu.Lock()
		refreshing := r.discoveryRefreshing
		r.mu.Unlock()
		if !refreshing && len(r.Threads()) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("WarmDiscovery did not pre-warm cache (threads=%d refreshing=%v)", len(r.Threads()), refreshing)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := r.DiscoverThreads(context.Background(), root, false); err != nil {
		t.Fatal(err)
	}
	if err := r.DiscoverThreads(context.Background(), root, true); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(trace(), "session/list\n"); got != 1 {
		t.Fatalf("expected WarmDiscovery cache hit without extra session/list, got %d", got)
	}
	r.Close()

	// Verify Close() exits cleanly while WarmDiscovery is stalled in flight.
	fixture(map[string]acp.Page{"": {Sessions: []acp.Session{{ID: "native-1", CWD: root}}, NextCursor: "stall"}})
	t.Setenv("MODEX_ROUTER_DISCOVERY_STALL", "stall")
	r2 := New(context.Background(), bin, root, t.TempDir())
	r2.SetDiscoveryCacheTTL(time.Minute)
	r2.WarmDiscovery()
	deadline = time.Now().Add(3 * time.Second)
	for strings.Count(trace(), "session/list\n") < 3 {
		if time.Now().After(deadline) {
			t.Fatal("stalled WarmDiscovery never reached second page")
		}
		time.Sleep(5 * time.Millisecond)
	}
	closed := make(chan struct{})
	go func() {
		r2.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close() blocked on stalled WarmDiscovery")
	}
}

func TestDiscoverProjectsFiltersActiveExistingWorkspacesByRecency(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	olderWS := filepath.Join(home, "Workspace", "older")
	newerWS := filepath.Join(home, "Workspace", "newer")
	deletedWS := filepath.Join(home, "Workspace", "deleted")
	archivedWS := filepath.Join(home, "Workspace", "archived")
	missingWS := filepath.Join(home, "Workspace", "missing")
	standaloneWS := filepath.Join(home, "Documents", "Modex")
	for _, d := range []string{olderWS, newerWS, deletedWS, archivedWS, standaloneWS} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	r := New(context.Background(), "/nonexistent/agy", newerWS, t.TempDir())
	defer r.Close()
	r.SetDiscoveryCacheTTL(time.Minute)
	r.mu.Lock()
	r.chats = map[string]*chat{
		"agy:1": {record: record{ID: "agy:1", Workspace: olderWS, UpdatedAt: 100}},
		"agy:2": {record: record{ID: "agy:2", Workspace: newerWS, UpdatedAt: 300}},
		"agy:3": {record: record{ID: "agy:3", Workspace: deletedWS, Deleted: true, UpdatedAt: 500}},
		"agy:4": {record: record{ID: "agy:4", Workspace: archivedWS, Archived: true, UpdatedAt: 400}},
		"agy:5": {record: record{ID: "agy:5", Workspace: missingWS, UpdatedAt: 600}},
		"agy:6": {record: record{ID: "agy:6", Workspace: standaloneWS, UpdatedAt: 700}},
		"agy:7": {record: record{ID: "agy:7", Workspace: newerWS, UpdatedAt: 200}},
	}
	r.discoveryAt = map[discoveryCacheKey]discoveryCacheEntry{
		{workspace: newerWS, all: true}: {at: time.Now(), envKey: strings.Join(r.childEnvironment(), "\x00"), epoch: r.binaryEpoch},
	}
	r.mu.Unlock()

	got, err := r.DiscoverProjects(context.Background())
	if err != nil {
		t.Fatalf("DiscoverProjects: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 active existing workspaces, got %+v", got)
	}
	wantNewer, err := hoststate.CanonicalPath(newerWS)
	if err != nil {
		t.Fatal(err)
	}
	wantOlder, err := hoststate.CanonicalPath(olderWS)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Path != wantNewer || got[1].Path != wantOlder {
		t.Fatalf("unexpected order or paths: %+v (want %q then %q)", got, wantNewer, wantOlder)
	}
}
