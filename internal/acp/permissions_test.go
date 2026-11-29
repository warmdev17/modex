package acp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func reviewFixture(t *testing.T, tool string) PermissionRequest {
	t.Helper()
	c := &Client{cwd: t.TempDir(), sessions: map[string]*sessionState{"session": {loaded: true, turn: &promptTurn{id: "turn"}}}, permissions: map[string]pendingPermission{}, replyQueue: make(chan func(), 1)}
	raw := json.RawMessage(`{"sessionId":"session","toolCall":` + tool + `,"options":[{"optionId":"yes","kind":"allow_once"},{"optionId":"no","kind":"reject_once"},{"optionId":"forever","kind":"allow_always"}]}`)
	var result PermissionRequest
	c.handlePermission(context.Background(), json.RawMessage(`"request"`), raw, func(p PermissionRequest) bool { result = p; return true })
	if result.ID == "" {
		if len(c.replyQueue) != 1 || len(c.permissions) != 0 {
			t.Fatal("malformed permission was not rejected")
		}
		return result
	}
	if result.DenyOption != "no" || result.SessionID != "session" || result.TurnID != "turn" {
		t.Fatalf("lost native identity/options: %+v", result)
	}
	return result
}

func TestPermissionReviewIncludesExactNativeCommand(t *testing.T) {
	command := "cd nested && printf 'hello'\nprintf '\\n'"
	raw, _ := json.Marshal(map[string]any{"name": "run_command", "kind": "execute", "title": "Run fixture", "rawInput": map[string]string{"CommandLine": command, "secret": "PRIVATE"}, "args": map[string]string{"CommandLine": command}, "rawOutput": "PRIVATE"})
	got := reviewFixture(t, string(raw))
	if got.AllowOption != "yes" || got.Command != command || !filepath.IsAbs(got.CWD) || got.Kind != "execute" || got.Title != "Run fixture" {
		t.Fatalf("incomplete review: %+v", got)
	}
}

func TestIncompletePermissionReviewCannotAllowKnownCommand(t *testing.T) {
	cases := []string{
		`{"name":"run_command","kind":"execute","rawInput":{"CommandLine":"echo ` + string([]byte{0xff}) + `"}}`,
		`{"name":"run_command","kind":"execute","title":"Looks safe"}`,
		`{"name":"run_command","title":"Looks safe","rawInput":{"CommandLine":"echo ok"}}`,
		`{"name":"run_command","kind":"execute","rawInput":{"CommandLine":""}}`,
		`{"name":"run_command","kind":"execute","rawInput":{"CommandLine":7}}`,
		`{"name":"run_command","kind":"execute","rawInput":{"CommandLine":"echo ok","CommandLine":"rm secret"}}`,
		`{"name":"run_command","kind":"execute","rawInput":{"CommandLine":"echo ok","commandline":"rm secret"}}`,
		`{"name":"run_command","kind":"execute","rawInput":{"CommandLine":"echo ok"},"args":{"CommandLine":"different"}}`,
		`{"name":"run_command","kind":"execute","rawInput":{"CommandLine":"echo ok","Cwd":"/other"}}`,
		`{"name":"run_command","name":"other","kind":"execute","rawInput":{"CommandLine":"echo ok"}}`,
	}
	for _, command := range []string{strings.Repeat("x", 16385), "echo\x00hidden", "echo\x1b[0mhidden", "echo\rhidden", "echo\u202ehidden"} {
		b, _ := json.Marshal(map[string]any{"name": "run_command", "kind": "execute", "rawInput": map[string]string{"CommandLine": command}})
		cases = append(cases, string(b))
	}
	large, _ := json.Marshal(map[string]any{"name": "run_command", "kind": "execute", "rawInput": map[string]string{"CommandLine": "echo ok"}, "other": strings.Repeat("x", 128*1024)})
	cases = append(cases, string(large))
	for i, raw := range cases {
		got := reviewFixture(t, raw)
		if got.AllowOption != "" || got.Command != "" || (got.ID != "" && !strings.Contains(got.Title, "native terminal")) {
			t.Errorf("case%d unsafe command remains approvable: %+v", i, got)
		}
	}
}

func TestGenericPermissionAndTitleBoundsPreserveOneTimeChoices(t *testing.T) {
	got := reviewFixture(t, `{"title":"Read fixture","name":"read_file","kind":"read","rawInput":{"secret":"PRIVATE"}}`)
	if got.AllowOption != "yes" || got.Title != "Read fixture" || got.Kind != "read" || got.Command != "" {
		t.Fatalf("generic request: %+v", got)
	}
	b, _ := json.Marshal(map[string]any{"title": strings.Repeat("界", 600), "name": "run_command", "kind": "execute", "rawInput": map[string]string{"CommandLine": "echo ok"}})
	got = reviewFixture(t, string(b))
	if len(got.Title) > 1024 || !strings.Contains(got.Title, "truncated") || got.Command != "echo ok" || got.AllowOption != "yes" {
		t.Fatal("informational title truncation hid or blocked complete command review")
	}
}

func TestPermissionEnvelopeAliasesCannotChangeNativeOptionPolicy(t *testing.T) {
	cases := []string{
		`{"sessionId":"session","toolCall":{},"options":[{"optionId":"forever","kind":"allow_always","Kind":"allow_once"}]}`,
		`{"sessionId":"session","SessionId":"session","toolCall":{},"options":[{"optionId":"yes","kind":"allow_once"}]}`,
		`{"sessionId":"session","toolCall":{},"ToolCall":{"title":"alias"},"options":[{"optionId":"yes","kind":"allow_once"}]}`,
		`{"sessionId":"session","toolCall":{},"options":[{"optionId":"yes","kind":"reject_once","kind":"allow_once"}]}`,
	}
	for i, raw := range cases {
		c := &Client{cwd: t.TempDir(), sessions: map[string]*sessionState{"session": {loaded: true, turn: &promptTurn{id: "turn"}}}, permissions: map[string]pendingPermission{}, replyQueue: make(chan func(), 1)}
		called := false
		c.handlePermission(context.Background(), json.RawMessage(`"request"`), json.RawMessage(raw), func(PermissionRequest) bool { called = true; return true })
		if called || len(c.permissions) != 0 {
			t.Errorf("case%d ambiguous request reached approval UI", i)
		}
	}
}
