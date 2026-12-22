package bridge

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodeCommandRequiresSupportedMethod(t *testing.T) {
	cmd, err := DecodeCommand([]byte(`{"id":7,"method":"threads/list","params":{"limit":5}}`))
	if err != nil || cmd.ID != 7 || cmd.Method != "threads/list" {
		t.Fatalf("command=%+v err=%v", cmd, err)
	}
	if _, err := DecodeCommand([]byte(`{"id":7,"method":"threads/delete_all"}`)); err == nil {
		t.Fatal("accepted unsupported mutating method")
	}
}

func TestEncodeErrorDoesNotEchoSensitiveDetails(t *testing.T) {
	b, err := EncodeError(3, "app-server rejected request; raw error suppressed")
	if err != nil || strings.Contains(string(b), "token") {
		t.Fatalf("response=%s err=%v", b, err)
	}
	var got map[string]any
	if json.Unmarshal(b, &got) != nil || got["id"] != float64(3) {
		t.Fatalf("bad response=%s", b)
	}
}

func TestDecodeThreadStart(t *testing.T) {
	if _, err := DecodeCommand([]byte(`{"id":1,"method":"threads/start","params":{"model":"gpt-6.1-sol"}}`)); err != nil {
		t.Fatal(err)
	}
}

func TestResultTooLargeReturnsErrorBeforeRelayWrite(t *testing.T) {
	if _, err := EncodeResult(7, strings.Repeat("x", 32*1024*1024)); err == nil {
		t.Fatal("oversized result must not reach the supervisor scanner")
	}
	raw, err := EncodeResult(8, strings.Repeat("x", 5*1024*1024))
	if err != nil || len(raw) < 5*1024*1024 {
		t.Fatal("valid large result was rejected")
	}
}

func TestDecodeNativeCommandCatalog(t *testing.T) {
	if _, err := DecodeCommand([]byte(`{"id":1,"method":"threads/commands","params":{"thread_id":"agy:test"}}`)); err != nil {
		t.Fatal(err)
	}
}

func TestDecodeCheckpointCommands(t *testing.T) {
	cases := []string{
		`{"id":1,"method":"checkpoints/list","params":{"thread_id":"agy:test","limit":30}}`,
		`{"id":2,"method":"checkpoints/preview","params":{"thread_id":"agy:test","checkpoint_id":"chk_1_abcd"}}`,
		`{"id":3,"method":"checkpoints/restore","params":{"thread_id":"agy:test","checkpoint_id":"chk_1_abcd"}}`,
	}
	for _, raw := range cases {
		cmd, err := DecodeCommand([]byte(raw))
		if err != nil {
			t.Fatalf("DecodeCommand(%s) failed: %v", raw, err)
		}
		if !strings.HasPrefix(cmd.Method, "checkpoints/") {
			t.Fatalf("unexpected decoded method %q", cmd.Method)
		}
	}
}

func TestDecodeAccountsAndOrchestratorCommands(t *testing.T) {
	cases := []string{
		`{"id":1,"method":"accounts/list","params":{"refresh":true}}`,
		`{"id":2,"method":"accounts/create","params":{"agent":"codex","label":"Work"}}`,
		`{"id":3,"method":"accounts/switch","params":{"agent":"codex","account_id":"work"}}`,
		`{"id":4,"method":"accounts/delete","params":{"agent":"codex","account_id":"work"}}`,
		`{"id":5,"method":"accounts/login/start","params":{"agent":"codex","account_id":"work"}}`,
		`{"id":6,"method":"accounts/login/cancel","params":{"login_id":"login_1"}}`,
		`{"id":7,"method":"orchestrator/config/get","params":{}}`,
		`{"id":8,"method":"orchestrator/config/set","params":{"roles":{"planner":{"agent":"claude"}}}}`,
		`{"id":9,"method":"orchestrator/run/followup","params":{"run_id":"orch_1","message":"continue","replan":false}}`,
		`{"id":10,"method":"orchestrator/run/delete","params":{"run_id":"orch_1"}}`,
	}
	for _, raw := range cases {
		if _, err := DecodeCommand([]byte(raw)); err != nil {
			t.Fatalf("DecodeCommand(%s) failed: %v", raw, err)
		}
	}
}

func TestDecodeSupervisorDrainCommand(t *testing.T) {
	cmd, err := DecodeCommand([]byte(`{"id":2147483645,"method":"supervisor/drain","params":{"draining":true}}`))
	if err != nil || cmd.Method != "supervisor/drain" {
		t.Fatalf("expected supervisor/drain decoded, got cmd=%+v err=%v", cmd, err)
	}
}
