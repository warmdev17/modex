package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestReadFrameAllowsLargeUpstreamHistory(t *testing.T) {
	frame, err := readFrame(bufio.NewReader(strings.NewReader(strings.Repeat("x", 5*1024*1024) + "\n")))
	if err != nil || len(frame) != 5*1024*1024 {
		t.Fatalf("len=%d err=%v", len(frame), err)
	}
}

func TestReadFrameRejectsHistoryAboveUpstreamLimit(t *testing.T) {
	_, err := readFrame(bufio.NewReader(strings.NewReader(strings.Repeat("x", maxUpstreamFrame+1) + "\n")))
	if err == nil {
		t.Fatal("accepted oversized upstream frame")
	}
}

func TestChildProtocol(t *testing.T) {
	if os.Getenv("MODEX_FAKE_CHILD") != "1" {
		return
	}
	var request struct {
		ID     int             `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
	}
	decoder := json.NewDecoder(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	for decoder.Decode(&request) == nil {
		if request.Method == "initialized" {
			continue
		}
		if request.Method == "oversized" {
			_ = encoder.Encode(map[string]any{"id": request.ID, "result": strings.Repeat("x", maxUpstreamFrame+1)})
			_ = encoder.Encode(map[string]any{"method": "turn/completed", "params": map[string]any{"turnId": "unrelated"}})
			continue
		}
		if request.Method == "hang" {
			time.Sleep(time.Minute)
			continue
		}
		if request.Method == "pause" {
			time.Sleep(50 * time.Millisecond)
		}
		if request.Method == "crash" {
			os.Exit(2)
		}
		if request.Method == "late" {
			_ = encoder.Encode(map[string]any{"id": request.ID, "result": map[string]any{"ok": true}})
			time.Sleep(20 * time.Millisecond)
			_ = encoder.Encode(map[string]any{"method": "turn/completed", "params": map[string]any{"turnId": "t1"}})
			continue
		}
		if request.Method == "server_request" {
			_ = encoder.Encode(map[string]any{"id": 77, "method": "execCommandApproval", "params": map[string]any{"itemId": "item-1"}})
			var response struct {
				ID     int             `json:"id"`
				Result json.RawMessage `json:"result"`
			}
			if decoder.Decode(&response) == nil {
				_ = encoder.Encode(map[string]any{"id": request.ID, "result": response.Result})
			}
			continue
		}
		if request.Method == "reject" {
			_ = encoder.Encode(map[string]any{"id": request.ID, "error": map[string]any{"code": -32600, "message": "secret"}})
			continue
		}
		_ = encoder.Encode(map[string]any{"id": request.ID, "result": map[string]any{"ok": true}})
	}
	if marker := os.Getenv("MODEX_CLOSE_MARKER"); marker != "" {
		_ = os.WriteFile(marker, []byte("closed"), 0600)
	}
	os.Exit(0)
}

func TestPersistentCallTimeoutKeepsBackend(t *testing.T) {
	t.Setenv("MODEX_FAKE_CHILD", "1")
	p, err := StartProcess(context.Background(), os.Args[0], []string{"-test.run=^TestChildProtocol$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	if _, err = p.CallPersistent(ctx, "pause", nil); err == nil {
		t.Fatal("missing uncertainty error")
	}
	ctx2, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if _, err = p.Call(ctx2, "test", nil); err != nil {
		t.Fatalf("timed out client killed backend: %v", err)
	}
}

func TestProcessPreservesAndAnswersServerRequest(t *testing.T) {
	t.Setenv("MODEX_FAKE_CHILD", "1")
	p, err := StartProcess(context.Background(), os.Args[0], []string{"-test.run=^TestChildProtocol$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	requests := make(chan string, 1)
	p.SetRequestHandler(func(id json.RawMessage, method string, _ json.RawMessage) {
		requests <- method
		if err := p.Respond(context.Background(), id, json.RawMessage(`{"decision":"accept"}`)); err != nil {
			t.Errorf("respond: %v", err)
		}
	})
	result, err := p.Call(context.Background(), "server_request", nil)
	if err != nil || string(result) != `{"decision":"accept"}` {
		t.Fatalf("result=%s err=%v", result, err)
	}
	select {
	case method := <-requests:
		if method != "execCommandApproval" {
			t.Fatalf("method=%s", method)
		}
	case <-time.After(time.Second):
		t.Fatal("server request was not forwarded")
	}
}

func TestProcessForwardsNotificationsAfterResponse(t *testing.T) {
	t.Setenv("MODEX_FAKE_CHILD", "1")
	p, err := StartProcess(context.Background(), os.Args[0], []string{"-test.run=^TestChildProtocol$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	events := make(chan string, 1)
	if _, err := p.CallEvents(context.Background(), "late", nil, func(method string, _ json.RawMessage) { events <- method }); err != nil {
		t.Fatal(err)
	}
	select {
	case method := <-events:
		if method != "turn/completed" {
			t.Fatalf("event=%s", method)
		}
	case <-time.After(time.Second):
		t.Fatal("late notification was lost")
	}
}

func TestProcessKeepsConnectionAfterRequestRejection(t *testing.T) {
	t.Setenv("MODEX_FAKE_CHILD", "1")
	p, err := StartProcess(context.Background(), os.Args[0], []string{"-test.run=^TestChildProtocol$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err = p.Call(context.Background(), "reject", nil); err == nil {
		t.Fatal("missing rejection")
	}
	if _, err = p.Call(context.Background(), "test", nil); err != nil {
		t.Fatal(err)
	}
}

func TestProcessMultipleCallsAndCleanup(t *testing.T) {
	t.Setenv("MODEX_FAKE_CHILD", "1")
	p, err := StartProcess(context.Background(), os.Args[0], []string{"-test.run=^TestChildProtocol$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err = p.Call(context.Background(), "test", map[string]any{}); err != nil {
			t.Fatal(err)
		}
	}
	p.Close()
	if _, err = p.Call(context.Background(), "test", nil); err == nil {
		t.Fatal("called closed child")
	}
}

func TestProcessTimeoutAndCrashTerminateCleanly(t *testing.T) {
	t.Setenv("MODEX_FAKE_CHILD", "1")
	for _, method := range []string{"hang", "crash"} {
		p, err := StartProcess(context.Background(), os.Args[0], []string{"-test.run=^TestChildProtocol$"}, t.TempDir(), os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		_, err = p.Call(ctx, method, nil)
		cancel()
		p.Close()
		if err == nil {
			t.Fatalf("%s did not fail", method)
		}
	}
}

func TestProcessCloseIdleAllowsEOFShutdown(t *testing.T) {
	t.Setenv("MODEX_FAKE_CHILD", "1")
	marker := t.TempDir() + "/graceful-close"
	t.Setenv("MODEX_CLOSE_MARKER", marker)
	p, err := StartProcess(context.Background(), os.Args[0], []string{"-test.run=^TestChildProtocol$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err = p.Call(context.Background(), "status", nil); err != nil {
		t.Fatal(err)
	}
	p.CloseIdle()
	if raw, err := os.ReadFile(marker); err != nil || string(raw) != "closed" {
		t.Fatalf("child did not finish EOF cleanup: %v", err)
	}
}

func TestPersistentOversizedReplyKeepsOtherTurnsAndBackend(t *testing.T) {
	t.Setenv("MODEX_FAKE_CHILD", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := StartProcess(ctx, os.Args[0], []string{"-test.run=^TestChildProtocol$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	events := make(chan string, 1)
	p.SetNotificationHandler(func(method string, _ json.RawMessage) { events <- method })
	if _, err = p.CallPersistent(ctx, "oversized", nil); err == nil {
		t.Fatal("oversized reply accepted")
	}
	select {
	case method := <-events:
		if method != "turn/completed" {
			t.Fatal(method)
		}
	case <-ctx.Done():
		t.Fatal("oversized history stopped another turn")
	}
	if _, err = p.CallPersistent(ctx, "test", nil); err != nil {
		t.Fatalf("backend died: %v", err)
	}
}

func TestOversizedFrameDrainsBeforeNextFrame(t *testing.T) {
	r := bufio.NewReader(strings.NewReader(strings.Repeat("x", maxUpstreamFrame+1) + "\n{}\n"))
	if _, err := readFrame(r); err == nil {
		t.Fatalf("oversize: %v", err)
	}
	if raw, err := readFrame(r); err != nil || string(raw) != "{}" {
		t.Fatalf("next frame: %s %v", raw, err)
	}
}

func TestReadFrameCompactsOversizedNestedBlobsPreservingJSONAndUTF8(t *testing.T) {
	// 1. Multibyte UTF-8 straddling the 256 KiB compaction boundary.
	prefixUTF8 := strings.Repeat("a", maxCompactedFieldBytes-2)
	blobUTF8 := prefixUTF8 + "🔥" + strings.Repeat("b", 17*1024*1024)
	frameUTF8 := `{"jsonrpc":"2.0","id":7,"result":{"data":[{"id":"turn-1","items":[{"type":"extension","result":"` + blobUTF8 + `"}]}],"nextCursor":"cur-1"}}` + "\n"
	raw, err := readFrame(bufio.NewReader(strings.NewReader(frameUTF8)))
	if err != nil {
		t.Fatalf("expected compacted UTF-8 frame, got err: %v", err)
	}
	if len(raw) > maxUpstreamFrame {
		t.Fatalf("compacted frame still exceeds maxUpstreamFrame: %d", len(raw))
	}
	var parsedUTF8 struct {
		ID     int `json:"id"`
		Result struct {
			NextCursor string `json:"nextCursor"`
			Data       []struct {
				ID    string `json:"id"`
				Items []struct {
					Result string `json:"result"`
				} `json:"items"`
			} `json:"data"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &parsedUTF8); err != nil {
		t.Fatalf("compacted JSON failed to unmarshal: %v", err)
	}
	if parsedUTF8.Result.NextCursor != "cur-1" || len(parsedUTF8.Result.Data) != 1 || parsedUTF8.Result.Data[0].ID != "turn-1" {
		t.Fatalf("unexpected metadata after compaction: %+v", parsedUTF8)
	}
	gotUTF8 := parsedUTF8.Result.Data[0].Items[0].Result
	if gotUTF8 != prefixUTF8 {
		t.Fatalf("expected partial UTF-8 rune to be dropped cleanly (got len=%d, want len=%d)", len(gotUTF8), len(prefixUTF8))
	}

	// 2. \uXXXX escape straddling the 256 KiB compaction boundary.
	prefixEsc := strings.Repeat("a", maxCompactedFieldBytes-3)
	blobEsc := prefixEsc + `\u0041` + strings.Repeat("c", 17*1024*1024)
	frameEsc := `{"jsonrpc":"2.0","id":8,"result":{"data":[{"id":"turn-2","items":[{"type":"extension","result":"` + blobEsc + `"}]}]}}` + "\n"
	rawEsc, err := readFrame(bufio.NewReader(strings.NewReader(frameEsc)))
	if err != nil {
		t.Fatalf("expected compacted escape frame, got err: %v", err)
	}
	var parsedEsc map[string]any
	if err := json.Unmarshal(rawEsc, &parsedEsc); err != nil {
		t.Fatalf("compacted \\uXXXX JSON failed to unmarshal: %v", err)
	}

	// 3. Depth-1 and depth-2 string blobs must NOT be compacted and still fail + drain cleanly.
	depth1 := `{"id":1,"result":"` + strings.Repeat("x", maxUpstreamFrame+1024) + `"}` + "\n{}\n"
	r1 := bufio.NewReader(strings.NewReader(depth1))
	if _, err := readFrame(r1); err != errUpstreamFrameTooLarge {
		t.Fatalf("depth-1 blob error = %v, want errUpstreamFrameTooLarge", err)
	}
	if next, err := readFrame(r1); err != nil || string(next) != "{}" {
		t.Fatalf("depth-1 failed to drain next frame: %q %v", next, err)
	}

	depth2 := `{"id":2,"result":{"top":"` + strings.Repeat("x", maxUpstreamFrame+1024) + `"}}` + "\n{}\n"
	r2 := bufio.NewReader(strings.NewReader(depth2))
	if _, err := readFrame(r2); err != errUpstreamFrameTooLarge {
		t.Fatalf("depth-2 blob error = %v, want errUpstreamFrameTooLarge", err)
	}
	if next, err := readFrame(r2); err != nil || string(next) != "{}" {
		t.Fatalf("depth-2 failed to drain next frame: %q %v", next, err)
	}

	// 4. Nested blobs exceeding maxRawUpstreamFrame (128 MiB) must fail and drain cleanly.
	chunk := strings.Repeat("z", 1024*1024)
	var rawHuge strings.Builder
	rawHuge.Grow(maxRawUpstreamFrame + 4096)
	rawHuge.WriteString(`{"id":3,"result":{"data":[{"items":[{"result":"`)
	for rawHuge.Len() <= maxRawUpstreamFrame {
		rawHuge.WriteString(chunk)
	}
	rawHuge.WriteString(`"}]}]}}` + "\n{}\n")
	rHuge := bufio.NewReader(strings.NewReader(rawHuge.String()))
	if _, err := readFrame(rHuge); err != errUpstreamFrameTooLarge {
		t.Fatalf(">128 MiB nested blob error = %v, want errUpstreamFrameTooLarge", err)
	}
	if next, err := readFrame(rHuge); err != nil || string(next) != "{}" {
		t.Fatalf(">128 MiB frame failed to drain next frame: %q %v", next, err)
	}
}

func TestListCacheAndMutationInvalidation(t *testing.T) {
	t.Setenv("MODEX_FAKE_CHILD", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := StartProcess(ctx, os.Args[0], []string{"-test.run=^TestChildProtocol$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetListCacheTTL(time.Minute)

	first, err := p.Call(ctx, "thread/list", map[string]any{"limit": 10})
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.Call(ctx, "thread/list", map[string]any{"limit": 10})
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatalf("expected cached reply %s, got %s", first, second)
	}
	if p.id != 1 {
		t.Fatalf("expected 1 RPC call due to cache hit, got %d", p.id)
	}

	// Mutating call invalidates the list cache.
	if _, err := p.Call(ctx, "thread/start", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Call(ctx, "thread/list", map[string]any{"limit": 10}); err != nil {
		t.Fatal(err)
	}
	if p.id != 3 {
		t.Fatalf("expected cache invalidation after thread/start (id=3), got %d", p.id)
	}
}

func TestListCacheScopedInvalidationAndTurnStartBackgroundRefresh(t *testing.T) {
	t.Setenv("MODEX_FAKE_CHILD", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := StartProcess(ctx, os.Args[0], []string{"-test.run=^TestChildProtocol$"}, t.TempDir(), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetListCacheTTL(time.Minute)

	// Populate both project/list and thread/list caches.
	if _, err := p.Call(ctx, "project/list", map[string]any{"limit": 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Call(ctx, "thread/list", map[string]any{"limit": 10}); err != nil {
		t.Fatal(err)
	}
	readID := func() int {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.id
	}
	// thread/start invalidates thread/list, NOT project/list.
	if _, err := p.Call(ctx, "thread/start", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	beforeProj := readID()
	if _, err := p.Call(ctx, "project/list", map[string]any{"limit": 100}); err != nil {
		t.Fatal(err)
	}
	if got := readID(); got != beforeProj {
		t.Fatalf("thread/start invalidated project/list cache (id %d -> %d)", beforeProj, got)
	}
	// Re-populate thread/list, then turn/start must keep cached thread/list readable immediately without wiping it.
	if _, err := p.Call(ctx, "thread/list", map[string]any{"limit": 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Call(ctx, "turn/start", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	// Wait briefly for any async background refresh triggered by turn/start to complete.
	time.Sleep(80 * time.Millisecond)
	beforeList := readID()
	if _, err := p.Call(ctx, "thread/list", map[string]any{"limit": 10}); err != nil {
		t.Fatal(err)
	}
	if got := readID(); got != beforeList {
		t.Fatalf("thread/list missed cache after turn/start (id %d -> %d)", beforeList, got)
	}
}
