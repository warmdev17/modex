package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestClientReplyControlAllowNullInputAndCloseForceKill(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("python shebang fixture requires POSIX execution")
	}
	dir := t.TempDir()
	outLog := filepath.Join(dir, "stdin.log")
	script := filepath.Join(dir, "stub-claude")
	body := `#!/usr/bin/env python3
import sys, json, signal, time, os

# Ignore SIGTERM when STUB_IGNORE_TERM=1 to verify Close() terminates stubborn child.
if os.environ.get("STUB_IGNORE_TERM") == "1":
    signal.signal(signal.SIGTERM, signal.SIG_IGN)

log_path = os.environ.get("STUB_LOG", "")
for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    if log_path:
        with open(log_path, "a") as f:
            f.write(raw + "\n")
    msg = json.loads(raw)
    if msg.get("type") == "control_request" and msg.get("request", {}).get("subtype") == "initialize":
        sys.stdout.write(json.dumps({
            "type": "control_response",
            "response": {"subtype": "success", "request_id": msg.get("request_id"), "response": {"models": [], "commands": []}}
        }) + "\n")
        sys.stdout.flush()

# Hang after stdin EOF so Close() exercises timeout/kill cleanup.
if os.environ.get("STUB_HANG_ON_EOF") == "1":
    time.sleep(30)
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STUB_LOG", outLog)
	t.Setenv("STUB_HANG_ON_EOF", "1")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl, err := StartClient(ctx, ClientConfig{
		Binary:    script,
		Workspace: dir,
		Env:       os.Environ(),
	})
	if err != nil {
		t.Fatalf("StartClient: %v", err)
	}
	if err := cl.ReplyControlAllow("req-null", json.RawMessage("null"), nil); err != nil {
		t.Fatalf("ReplyControlAllow(null): %v", err)
	}
	if err := cl.ReplyControlAllow("req-empty", json.RawMessage("   "), nil); err != nil {
		t.Fatalf("ReplyControlAllow(empty): %v", err)
	}
	if err := cl.ReplyControlAllow("req-obj", json.RawMessage(`{"command":"echo ok"}`), nil); err != nil {
		t.Fatalf("ReplyControlAllow(obj): %v", err)
	}

	start := time.Now()
	cl.Close()
	if time.Since(start) > 6*time.Second {
		t.Fatalf("Client.Close took too long: %v", time.Since(start))
	}
	if cl.Alive() {
		t.Fatal("expected client to be dead after Close()")
	}
	rawLog, err := os.ReadFile(outLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	allowCount := 0
	sawObj := false
	for _, line := range lines {
		if strings.Contains(line, `"req-null"`) || strings.Contains(line, `"req-empty"`) {
			allowCount++
			if !strings.Contains(line, `"updatedInput":{}`) {
				t.Fatalf("expected updatedInput:{} fallback, got %s", line)
			}
		}
		if strings.Contains(line, `"req-obj"`) {
			sawObj = true
			if !strings.Contains(line, `"updatedInput":{"command":"echo ok"}`) {
				t.Fatalf("expected updatedInput JSON object (not base64), got %s", line)
			}
		}
	}
	if allowCount != 2 || !sawObj {
		t.Fatalf("expected 2 fallback + 1 object allow responses in stdin log, got %d/%v (%s)", allowCount, sawObj, rawLog)
	}
}
