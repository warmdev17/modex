package bridge

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"testing"
	"time"
)

type writeCloserFunc struct {
	fn func([]byte) (int, error)
}

func (w writeCloserFunc) Write(p []byte) (int, error) { return w.fn(p) }
func (w writeCloserFunc) Close() error                { return nil }

func TestProcessListCacheCapRetainsMRU(t *testing.T) {
	p := &Process{
		listCacheTTL: time.Minute,
	}
	base := time.Now().Add(-time.Minute)

	p.listCacheMu.Lock()
	for i := 0; i < maxListCacheEntries+10; i++ {
		at := base.Add(time.Duration(i) * time.Millisecond)
		key := fmt.Sprintf("thread/list:{\"offset\":%d}", i)
		p.putListCacheLocked(key, cachedListEntry{
			method:   "thread/list",
			params:   map[string]any{"offset": i},
			raw:      json.RawMessage(`{"items":[]}`),
			at:       at,
			lastUsed: at,
		})
	}
	gotLen := len(p.listCache)
	_, hasOldest := p.listCache[`thread/list:{"offset":0}`]
	_, hasNewest := p.listCache[fmt.Sprintf(`thread/list:{"offset":%d}`, maxListCacheEntries+9)]
	p.listCacheMu.Unlock()

	if gotLen != maxListCacheEntries {
		t.Fatalf("expected cache capped at %d, got %d", maxListCacheEntries, gotLen)
	}
	if hasOldest {
		t.Fatal("expected oldest entry to be evicted")
	}
	if !hasNewest {
		t.Fatal("expected newest entry to be retained")
	}
}

func TestRefreshCachedListPrefixCapsFanOutAndEvictsCold(t *testing.T) {
	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()

	var (
		mu       sync.Mutex
		seenRefs []int
		doneCh   = make(chan int, 8)
	)
	var p *Process
	p = &Process{
		cmd: exec.Command("true"),
		stdin: writeCloserFunc{fn: func(b []byte) (int, error) {
			var req struct {
				ID     int `json:"id"`
				Params struct {
					Offset int `json:"offset"`
				} `json:"params"`
			}
			if err := json.Unmarshal(b, &req); err == nil {
				mu.Lock()
				seenRefs = append(seenRefs, req.Params.Offset)
				mu.Unlock()
				doneCh <- req.Params.Offset
				p.mu.Lock()
				ch := p.pending[req.ID]
				delete(p.pending, req.ID)
				p.mu.Unlock()
				if ch != nil {
					ch <- processResponse{raw: json.RawMessage(`{"ok":true}`)}
				}
			}
			return len(b), nil
		}},
		reader:       bufio.NewReader(pr),
		pending:      map[int]chan processResponse{},
		listCacheTTL: time.Minute,
	}

	base := time.Now().Add(-time.Minute)
	p.listCacheMu.Lock()
	for i := 0; i < 8; i++ {
		at := base.Add(time.Duration(i) * time.Second)
		key := fmt.Sprintf(`thread/list:{"offset":%d}`, i)
		p.putListCacheLocked(key, cachedListEntry{
			method:   "thread/list",
			params:   map[string]any{"offset": i},
			raw:      json.RawMessage(`{"items":[]}`),
			at:       at,
			lastUsed: at,
		})
	}
	// Make offset=1 the most-recently-used key alongside offset=7.
	hot := p.listCache[`thread/list:{"offset":1}`]
	hot.lastUsed = time.Now()
	p.listCache[`thread/list:{"offset":1}`] = hot
	// Unrelated prefix must remain untouched.
	p.putListCacheLocked(`project/list:{}`, cachedListEntry{
		method:   "project/list",
		params:   map[string]any{},
		raw:      json.RawMessage(`{"projects":[]}`),
		at:       base,
		lastUsed: base,
	})
	p.listCacheMu.Unlock()

	p.refreshCachedListPrefix("thread/list:")

	got := map[int]bool{}
	for i := 0; i < maxBackgroundListRefreshes; i++ {
		select {
		case off := <-doneCh:
			got[off] = true
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for background refresh %d", i)
		}
	}
	select {
	case extra := <-doneCh:
		t.Fatalf("expected at most %d refreshes, got extra offset %d", maxBackgroundListRefreshes, extra)
	case <-time.After(100 * time.Millisecond):
	}

	if !got[1] || !got[7] {
		t.Fatalf("expected hottest offsets {1,7} to refresh, got %v", got)
	}
	p.listCacheMu.Lock()
	_, hasCold := p.listCache[`thread/list:{"offset":0}`]
	_, hasProject := p.listCache[`project/list:{}`]
	_, hasHot1 := p.listCache[`thread/list:{"offset":1}`]
	_, hasHot7 := p.listCache[`thread/list:{"offset":7}`]
	p.listCacheMu.Unlock()

	if hasCold {
		t.Fatal("expected cold thread/list entry to be evicted")
	}
	if !hasProject || !hasHot1 || !hasHot7 {
		t.Fatalf("expected project + hot entries retained: project=%v hot1=%v hot7=%v", hasProject, hasHot1, hasHot7)
	}
}
