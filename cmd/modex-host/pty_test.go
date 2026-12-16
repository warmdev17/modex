package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/ptybroker"
)

func TestHandleTermCommandValidationAndLifecycle(t *testing.T) {
	ws := t.TempDir()
	b := ptybroker.New(nil)
	defer b.CloseAll()

	// Reject unknown fields or mismatched write fields.
	if _, err := handleTermCommand(ws, b, bridge.Command{
		ID:     1,
		Method: "term/create",
		Params: json.RawMessage(`{"unknown_field":true}`),
	}); err == nil {
		t.Fatal("expected unknown field rejection")
	}
	if _, err := handleTermCommand(ws, b, bridge.Command{
		ID:     2,
		Method: "term/write",
		Params: json.RawMessage(`{"term_id":"tm_123456","data":"hi","data_b64":"aGk="}`),
	}); err == nil {
		t.Fatal("expected mutually exclusive data/data_b64 error")
	}

	cmdArg := `["sh"]`
	if runtime.GOOS == "windows" {
		cmdArg = `["cmd.exe"]`
	}
	createdRaw, err := handleTermCommand(ws, b, bridge.Command{
		ID:     3,
		Method: "term/create",
		Params: json.RawMessage(`{"title":"Host Shell","command":` + cmdArg + `}`),
	})
	if err != nil {
		t.Fatalf("term/create failed: %v", err)
	}
	created := createdRaw.(map[string]any)["term"].(ptybroker.SessionInfo)

	if _, err := handleTermCommand(ws, b, bridge.Command{
		ID:     4,
		Method: "term/write",
		Params: json.RawMessage(`{"term_id":"` + created.TermID + `","data":"echo MODEX_TERM_RPC_OK\n"}`),
	}); err != nil {
		t.Fatalf("term/write failed: %v", err)
	}
	if runtime.GOOS == "windows" {
		_, _ = handleTermCommand(ws, b, bridge.Command{
			ID:     41,
			Method: "term/write",
			Params: json.RawMessage(`{"term_id":"` + created.TermID + `","data":"\r\n"}`),
		})
	}

	deadline := time.Now().Add(4 * time.Second)
	var outText string
	var offset uint64
	for time.Now().Before(deadline) {
		res, err := handleTermCommand(ws, b, bridge.Command{
			ID:     5,
			Method: "term/read",
			Params: json.RawMessage(`{"term_id":"` + created.TermID + `","offset":` + mustStr(offset) + `}`),
		})
		if err != nil {
			t.Fatalf("term/read failed: %v", err)
		}
		rr := res.(ptybroker.ReadResult)
		if rr.DataB64 != "" {
			chunk, _ := base64.StdEncoding.DecodeString(rr.DataB64)
			outText += string(chunk)
			offset = rr.NextOffset
		}
		if strings.Contains(outText, "MODEX_TERM_RPC_OK") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !strings.Contains(outText, "MODEX_TERM_RPC_OK") {
		t.Fatalf("expected marker in term/read, got %q", outText)
	}

	if _, err := handleTermCommand(ws, b, bridge.Command{
		ID:     6,
		Method: "term/resize",
		Params: json.RawMessage(`{"term_id":"` + created.TermID + `","cols":140,"rows":45}`),
	}); err != nil {
		t.Fatalf("term/resize failed: %v", err)
	}

	listRes, err := handleTermCommand(ws, b, bridge.Command{ID: 7, Method: "term/list"})
	if err != nil {
		t.Fatalf("term/list failed: %v", err)
	}
	if len(listRes.(map[string]any)["terms"].([]ptybroker.SessionInfo)) != 1 {
		t.Fatalf("expected 1 terminal in term/list, got %+v", listRes)
	}

	if _, err := handleTermCommand(ws, b, bridge.Command{
		ID:     8,
		Method: "term/close",
		Params: json.RawMessage(`{"term_id":"` + created.TermID + `"}`),
	}); err != nil {
		t.Fatalf("term/close failed: %v", err)
	}
}

func mustStr(v uint64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestOpenCodeServeEventsOOBTermAndWorktreeReads(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ws := t.TempDir()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	writer := opencode.NewWriter(newSyncLineWriter(outW))
	synth := opencode.NewSynthesizer(ws, writer.Emit)

	slowStarted := make(chan struct{})
	releaseSlow := make(chan struct{})
	done := make(chan error, 1)

	go func() {
		defer outW.Close()
		done <- opencode.ServeEventsWithInterceptor(ctx, inR, ws, nil, writer, synth,
			func(_ context.Context, cmd bridge.Command, _ func(string, json.RawMessage)) (any, bool, error) {
				switch cmd.Method {
				case "term/list", "worktrees/list":
					return map[string]any{"method": cmd.Method}, true, nil
				default:
					close(slowStarted)
					<-releaseSlow
					return map[string]any{"ok": true}, true, nil
				}
			})
	}()

	lines := make(chan string, 8)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 4096), bridge.MaxResponseFrame)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()

	_, _ = inW.Write([]byte(`{"id":1,"method":"threads/read","params":{}}` + "\n"))
	<-slowStarted
	_, _ = inW.Write([]byte(`{"id":2,"method":"term/list","params":{}}` + "\n"))
	_, _ = inW.Write([]byte(`{"id":3,"method":"worktrees/list","params":{}}` + "\n"))

	seen := map[string]bool{}
	deadline := time.After(500 * time.Millisecond)
	for len(seen) < 2 {
		select {
		case line := <-lines:
			if strings.Contains(line, `"id":2`) && strings.Contains(line, `"term/list"`) {
				seen["term/list"] = true
			} else if strings.Contains(line, `"id":3`) && strings.Contains(line, `"worktrees/list"`) {
				seen["worktrees/list"] = true
			} else {
				close(releaseSlow)
				t.Fatalf("unexpected reply while sequential command blocked: %q", line)
			}
		case <-deadline:
			close(releaseSlow)
			t.Fatalf("OOB term/list or worktrees/list blocked behind sequential command (seen=%v)", seen)
		}
	}

	close(releaseSlow)
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("ServeEventsWithInterceptor: %v", err)
	}
	for range lines {
	}
}
