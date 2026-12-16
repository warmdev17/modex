package ptybroker

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func shellPrintCommand(text string) []string {
	if runtime.GOOS == "windows" {
		return []string{"cmd.exe", "/c", "echo " + text}
	}
	return []string{"sh", "-c", "printf '%s\\n' '" + text + "'"}
}

func interactiveShellSleepCommand() []string {
	if runtime.GOOS == "windows" {
		return []string{"cmd.exe"}
	}
	return []string{"sh"}
}

type recordedEvent struct {
	method  string
	payload map[string]any
}

type eventSpy struct {
	mu     sync.Mutex
	events []recordedEvent
	wake   chan struct{}
}

func newEventSpy() *eventSpy {
	return &eventSpy{wake: make(chan struct{}, 64)}
}

func (s *eventSpy) emit(method string, payload any) {
	raw, _ := json.Marshal(payload)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	s.mu.Lock()
	s.events = append(s.events, recordedEvent{method: method, payload: m})
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *eventSpy) decodedOutput(termID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	for _, ev := range s.events {
		if ev.method == "term/output" && ev.payload["term_id"] == termID {
			if rawB64, ok := ev.payload["data_b64"].(string); ok {
				decoded, _ := base64.StdEncoding.DecodeString(rawB64)
				b.Write(decoded)
			}
		}
	}
	return b.String()
}

func (s *eventSpy) findMethod(termID, method string) (recordedEvent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ev := range s.events {
		if ev.method == method {
			if id, ok := ev.payload["term_id"].(string); ok && id == termID {
				return ev, true
			}
			if termMap, ok := ev.payload["term"].(map[string]any); ok && termMap["term_id"] == termID {
				return ev, true
			}
		}
	}
	return recordedEvent{}, false
}

func TestRingBufferWraparoundAndOffsetReads(t *testing.T) {
	rb := newRingBuffer(8)
	start, next := rb.Append([]byte("12345"))
	if start != 0 || next != 5 {
		t.Fatalf("append 1: start=%d next=%d", start, next)
	}
	start, next = rb.Append([]byte("67890"))
	if start != 5 || next != 10 || rb.baseOffset != 2 {
		t.Fatalf("append 2: start=%d next=%d base=%d", start, next, rb.baseOffset)
	}
	off, nextOff, trunc, out := rb.Read(0, 64)
	if !trunc || off != 2 || nextOff != 10 || string(out) != "34567890" {
		t.Fatalf("read truncated got trunc=%v off=%d next=%d out=%q", trunc, off, nextOff, out)
	}
	off, nextOff, trunc, out = rb.Read(6, 2)
	if trunc || off != 6 || nextOff != 8 || string(out) != "78" {
		t.Fatalf("read middle got trunc=%v off=%d next=%d out=%q", trunc, off, nextOff, out)
	}
	off, nextOff, trunc, out = rb.Read(8, 64)
	if trunc || off != 8 || nextOff != 10 || string(out) != "90" {
		t.Fatalf("read tail got trunc=%v off=%d next=%d out=%q", trunc, off, nextOff, out)
	}
	off, nextOff, trunc, out = rb.Read(10, 64)
	if trunc || off != 10 || nextOff != 10 || len(out) != 0 {
		t.Fatalf("read at head got trunc=%v off=%d next=%d out=%q", trunc, off, nextOff, out)
	}
}

func TestBrokerCreateWriteReadResizeSignalAndClose(t *testing.T) {
	spy := newEventSpy()
	b := New(spy.emit)
	defer b.CloseAll()

	ws := t.TempDir()
	info, err := b.Create(CreateRequest{
		Cwd:     ws,
		Title:   "Interactive shell",
		Command: interactiveShellSleepCommand(),
		Cols:    100,
		Rows:    30,
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if !ValidID(info.TermID) || info.Cols != 100 || info.Rows != 30 || info.Status != "running" {
		t.Fatalf("unexpected SessionInfo: %+v", info)
	}
	if !b.ActiveInWorkspace(ws) {
		t.Fatal("expected ActiveInWorkspace(ws) == true")
	}

	if _, err := b.Resize(info.TermID, 132, 40); err != nil {
		t.Fatalf("Resize failed: %v", err)
	}
	if ev, ok := spy.findMethod(info.TermID, "term/resized"); !ok || ev.payload["cols"] != float64(132) || ev.payload["rows"] != float64(40) {
		t.Fatalf("expected term/resized event with 132x40, got ok=%v ev=%+v", ok, ev)
	}

	marker := "MODEX_PTY_OK_98765"
	var cmdLine string
	if runtime.GOOS == "windows" {
		cmdLine = "echo " + marker + "\r\n"
	} else {
		cmdLine = "echo " + marker + "\n"
	}
	if _, err := b.Write(info.TermID, []byte(cmdLine)); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	var collected string
	var offset uint64
	for time.Now().Before(deadline) {
		rr, err := b.Read(info.TermID, offset, 0)
		if err != nil {
			t.Fatalf("Read failed: %v", err)
		}
		if rr.DataB64 != "" {
			chunk, _ := base64.StdEncoding.DecodeString(rr.DataB64)
			collected += string(chunk)
			offset = rr.NextOffset
		}
		if strings.Contains(collected, marker) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !strings.Contains(collected, marker) {
		t.Fatalf("expected marker %q in Read output, got %q", marker, collected)
	}

	// Verify live term/output event carried the marker as well.
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(spy.decodedOutput(info.TermID), marker) {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(spy.decodedOutput(info.TermID), marker) {
		t.Fatalf("live term/output did not contain marker %q", marker)
	}

	// Exit cleanly and ensure term/exited arrives after output flush.
	if runtime.GOOS == "windows" {
		if _, err := b.Write(info.TermID, []byte("exit\r\n")); err != nil {
			t.Fatalf("exit write failed: %v", err)
		}
	} else {
		if err := b.Signal(info.TermID, "EOF"); err != nil {
			t.Fatalf("EOF signal failed: %v", err)
		}
	}

	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := spy.findMethod(info.TermID, "term/exited"); ok {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, ok := spy.findMethod(info.TermID, "term/exited"); !ok {
		t.Fatal("missing term/exited event")
	}
	if b.ActiveInWorkspace(ws) {
		t.Fatal("expected ActiveInWorkspace(ws) == false after shell exit")
	}

	// Ring buffer remains readable after exit until explicit Close.
	rr, err := b.Read(info.TermID, 0, 0)
	if err != nil {
		t.Fatalf("Read post-exit failed: %v", err)
	}
	decoded, _ := base64.StdEncoding.DecodeString(rr.DataB64)
	if !strings.Contains(string(decoded), marker) {
		t.Fatalf("post-exit buffer missing marker: %q", string(decoded))
	}

	if err := b.Close(info.TermID); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if terms := b.List(""); len(terms) != 0 {
		t.Fatalf("expected closed terminal removed from List, got %+v", terms)
	}
}

func TestBrokerOneShotFlushesOutputBeforeExitedAndSanitizesEnv(t *testing.T) {
	spy := newEventSpy()
	b := New(spy.emit)
	defer b.CloseAll()

	ws := t.TempDir()
	if _, err := b.Create(CreateRequest{
		Cwd: ws,
		Env: map[string]string{"LD_PRELOAD": "/tmp/evil.so"},
	}); err == nil {
		t.Fatal("expected LD_PRELOAD override to be rejected")
	}

	if _, err := exec.LookPath("sh"); runtime.GOOS != "windows" && err != nil {
		t.Skip("sh required")
	}

	info, err := b.Create(CreateRequest{
		Cwd:     ws,
		Command: shellPrintCommand("TAIL_LINE_CONFIRMED"),
	})
	if err != nil {
		t.Fatalf("Create one-shot failed: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := spy.findMethod(info.TermID, "term/exited"); ok {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	spy.mu.Lock()
	var outputIdx, exitIdx = -1, -1
	for i, ev := range spy.events {
		if ev.method == "term/output" && ev.payload["term_id"] == info.TermID {
			outputIdx = i
		}
		if ev.method == "term/exited" && ev.payload["term_id"] == info.TermID {
			exitIdx = i
		}
	}
	spy.mu.Unlock()
	if exitIdx < 0 {
		t.Fatal("missing term/exited event")
	}
	if !strings.Contains(spy.decodedOutput(info.TermID), "TAIL_LINE_CONFIRMED") {
		t.Fatalf("missing output text, got %q", spy.decodedOutput(info.TermID))
	}
	if outputIdx > exitIdx {
		t.Fatalf("term/output (%d) emitted AFTER term/exited (%d)", outputIdx, exitIdx)
	}
}

func TestBrokerMaxSessionsCap(t *testing.T) {
	b := New(nil)
	defer b.CloseAll()

	ws := t.TempDir()
	cmd := []string{"sh", "-c", "sleep 30"}
	if runtime.GOOS == "windows" {
		cmd = []string{"cmd.exe"}
	}
	var ids []string
	for i := 0; i < MaxSessions; i++ {
		info, err := b.Create(CreateRequest{Cwd: ws, Title: "s" + strconv.Itoa(i), Command: cmd})
		if err != nil {
			t.Fatalf("Create %d failed: %v", i, err)
		}
		ids = append(ids, info.TermID)
	}
	if _, err := b.Create(CreateRequest{Cwd: ws, Command: cmd}); err != ErrTooManySessions {
		t.Fatalf("expected ErrTooManySessions, got %v", err)
	}
	sub := filepath.Join(ws, "sub")
	if !b.ActiveInWorkspace(ws) || b.ActiveInWorkspace(sub) {
		t.Fatalf("unexpected ActiveInWorkspace behavior for %s vs %s", ws, sub)
	}
	if err := b.Close(ids[0]); err != nil {
		t.Fatalf("Close %s failed: %v", ids[0], err)
	}
	if _, err := b.Create(CreateRequest{Cwd: ws, Command: cmd}); err != nil {
		t.Fatalf("Create after Close failed: %v", err)
	}
	_ = fmt.Sprint(ids)
}

func TestBrokerConcurrentCreateAndCloseAll(t *testing.T) {
	b := New(nil)
	ws := t.TempDir()
	cmd := []string{"sh", "-c", "sleep 5"}
	if runtime.GOOS == "windows" {
		cmd = []string{"cmd.exe", "/c", "timeout /t 5 >nul"}
	}

	const workers = 6
	var createWG sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		createWG.Add(1)
		go func(idx int) {
			defer createWG.Done()
			_, err := b.Create(CreateRequest{Cwd: ws, Title: "race-" + strconv.Itoa(idx), Command: cmd})
			errs <- err
		}(i)
	}

	// Race CloseAll directly against active spawnPTY calls.
	time.Sleep(10 * time.Millisecond)
	b.CloseAll()

	createDone := make(chan struct{})
	go func() {
		createWG.Wait()
		close(createDone)
	}()
	select {
	case <-createDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Create goroutines blocked after CloseAll")
	}
	close(errs)
	for err := range errs {
		if err != nil && !errors.Is(err, ErrClosed) {
			t.Fatalf("unexpected Create error racing CloseAll: %v", err)
		}
	}

	if got := len(b.List("")); got != 0 {
		t.Fatalf("expected 0 sessions remaining after CloseAll, got %d", got)
	}
	if _, err := b.Create(CreateRequest{Cwd: ws, Command: cmd}); !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed after CloseAll, got %v", err)
	}
}
