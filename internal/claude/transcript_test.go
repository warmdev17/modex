package claude

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestScanAndProjectSessionJSONLWithPromptAnchorAndFork(t *testing.T) {
	projectsDir := t.TempDir()
	ws := t.TempDir()
	wsCanon, err := canonicalPath(ws)
	if err != nil {
		t.Fatal(err)
	}
	sid := "1400bbcc-ce04-49b9-af6a-d0e02b2b4c11"
	slugDir := filepath.Join(projectsDir, encodeProjectSlug(wsCanon))
	if err := os.MkdirAll(slugDir, 0o700); err != nil {
		t.Fatal(err)
	}
	jsonlPath := filepath.Join(slugDir, sid+".jsonl")
	wsJSON := strconv.Quote(wsCanon)
	sample := strings.Join([]string{
		`{"type":"permission-mode","permissionMode":"acceptEdits","sessionId":"` + sid + `"}`,
		`{"type":"user","uuid":"u1","sessionId":"` + sid + `","cwd":` + wsJSON + `,"timestamp":"2026-12-08T01:00:00Z","isMeta":false,"isSidechain":false,"message":{"role":"user","content":"Fix login timeout bug"}}`,
		`{"type":"assistant","uuid":"a1","sessionId":"` + sid + `","cwd":` + wsJSON + `,"timestamp":"2026-12-08T01:00:02Z","requestedModel":"claude-sonnet-5-5","effort":"high","message":{"role":"assistant","model":"claude-sonnet-5-5","usage":{"input_tokens":12000,"cache_read_input_tokens":4000,"output_tokens":350},"content":[{"type":"thinking","thinking":"Inspecting auth timeout"},{"type":"tool_use","id":"tu_edit","name":"Edit","input":{"file_path":` + strconv.Quote(filepath.ToSlash(filepath.Join(wsCanon, "auth.go"))) + `,"old_string":"timeout = 5","new_string":"timeout = 15"}},{"type":"tool_use","id":"tu_bash","name":"Bash","input":{"command":"go test ./..."}}]}}`,
		`{"type":"user","uuid":"u1_res","sessionId":"` + sid + `","cwd":` + wsJSON + `,"timestamp":"2026-12-08T01:00:03Z","isMeta":false,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_edit","content":"ok","is_error":false},{"type":"tool_result","tool_use_id":"tu_bash","content":"PASS\nok auth 0.1s","is_error":false}]}}`,
		`{"type":"assistant","uuid":"a2","sessionId":"` + sid + `","cwd":` + wsJSON + `,"timestamp":"2026-12-08T01:00:04Z","requestedModel":"claude-sonnet-5-5","message":{"role":"assistant","content":[{"type":"text","text":"Updated timeout to 15s and tests pass."}]}}`,
		`{"type":"system","subtype":"turn_duration","uuid":"td1","sessionId":"` + sid + `","durationMs":4210,"timestamp":"2026-12-08T01:00:04Z"}`,
		`{"type":"cost-state","sessionId":"` + sid + `","modelUsage":{"claude-sonnet-5-5":{"contextWindow":1000000}}}`,
		`{"type":"user","uuid":"u2","sessionId":"` + sid + `","cwd":` + wsJSON + `,"timestamp":"2026-12-08T01:01:00Z","isMeta":false,"message":{"role":"user","content":"Now check docs"}}`,
		`{"type":"assistant","uuid":"a3","sessionId":"` + sid + `","cwd":` + wsJSON + `,"timestamp":"2026-12-08T01:01:01Z","message":{"role":"assistant","content":[{"type":"text","text":"Docs look good."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(jsonlPath, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}

	// Symlinked JSONL must be skipped safely.
	symID := "2400bbcc-ce04-49b9-af6a-d0e02b2b4c22"
	_ = os.Symlink(jsonlPath, filepath.Join(slugDir, symID+".jsonl"))

	metas := scanProjectsDir(projectsDir, nil)
	if len(metas) != 1 {
		t.Fatalf("expected 1 regular session (symlink skipped), got %d", len(metas))
	}
	meta := metas[sid]
	if meta.Workspace != wsCanon || meta.Title != "Fix login timeout bug" || meta.Model != "claude-sonnet-5-5" || meta.Effort != "high" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if meta.TokenUsage == nil || meta.TokenUsage.Last.TotalTokens != 16000 || meta.TokenUsage.ModelContextWindow != 1_000_000 {
		t.Fatalf("unexpected token usage: %+v", meta.TokenUsage)
	}

	// Incremental cache hit preserves cached entry when size/mtime unchanged.
	metas2 := scanProjectsDir(projectsDir, metas)
	if metas2[sid].Title != meta.Title {
		t.Fatalf("incremental cache lost metadata: %+v", metas2[sid])
	}

	msgs, _, usage, model, effort, permMode, err := projectSessionWithSubagents(jsonlPath, wsCanon, sid)
	if err != nil {
		t.Fatalf("projectSessionWithSubagents: %v", err)
	}
	if model != "claude-sonnet-5-5" || effort != "high" || permMode != "acceptEdits" {
		t.Fatalf("unexpected metadata model=%q effort=%q perm=%q", model, effort, permMode)
	}
	if usage == nil || usage.Last.TotalTokens != 16000 || usage.ModelContextWindow != 1_000_000 {
		t.Fatalf("unexpected projected usage: %+v", usage)
	}
	// Expected sequence: u1, thinking, file_change(Edit), command(Bash), assistant, u2, assistant (7 items).
	if len(msgs) != 7 {
		t.Fatalf("expected 7 projected messages, got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].Role != "user" || msgs[0].DurationMs == nil || *msgs[0].DurationMs != 4210 {
		t.Fatalf("expected turn_duration 4210ms stamped on u1, got %+v", msgs[0])
	}
	if msgs[1].Role != "reasoning" || !strings.Contains(msgs[1].Text, "auth timeout") {
		t.Fatalf("unexpected reasoning message: %+v", msgs[1])
	}
	if msgs[2].Role != "file_change" || len(msgs[2].Changes) != 1 || msgs[2].Changes[0].Path != "auth.go" || !strings.Contains(msgs[2].Changes[0].Diff, "+timeout = 15") {
		t.Fatalf("unexpected Edit diff message: %+v", msgs[2])
	}
	if msgs[3].Role != "command" || msgs[3].Command != "go test ./..." || !strings.Contains(msgs[3].Text, "PASS") || msgs[3].ExitCode == nil || *msgs[3].ExitCode != 0 {
		t.Fatalf("unexpected Bash command message: %+v", msgs[3])
	}

	// O(1) prompt anchor before start=4 (limit=3) should point back to u1 (index 0 -> jumpEnd=3).
	anchor := promptAnchorBefore(msgs, 4, 3)
	if anchor == nil || anchor.ID != "u1" || anchor.Preview != "Fix login timeout bug" || anchor.Cursor != "3" {
		t.Fatalf("unexpected prompt anchor: %+v", anchor)
	}

	// Fork JSONL rewrites sessionId cleanly and is immediately readable.
	forkID := "3400bbcc-ce04-49b9-af6a-d0e02b2b4c33"
	forkPath := filepath.Join(slugDir, forkID+".jsonl")
	if err := copySessionJSONL(jsonlPath, forkPath, sid, forkID); err != nil {
		t.Fatalf("copySessionJSONL: %v", err)
	}
	rawFork, err := os.ReadFile(forkPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawFork), sid) || !strings.Contains(string(rawFork), forkID) {
		t.Fatalf("forked JSONL did not rewrite sessionId cleanly")
	}
	// Ensure mtime bump triggers rescan cleanly.
	now := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(forkPath, now, now)
	metas3 := scanProjectsDir(projectsDir, metas2)
	if len(metas3) != 2 || metas3[forkID].SessionID != forkID {
		t.Fatalf("expected forked session discovered, got %+v", metas3)
	}
}

func TestEncodeProjectSlugEscapesWindowsDriveColon(t *testing.T) {
	got := encodeProjectSlug(`C:\Users\alice\repo.v1`)
	want := "C--Users-alice-repo-v1"
	if got != want {
		t.Fatalf("encodeProjectSlug = %q; want %q", got, want)
	}
}

func TestCleanUserDisplayTextStripsSyntheticInterruptMarkers(t *testing.T) {
	for _, raw := range []string{
		"[Request interrupted by user]",
		"[Request interrupted by user for tool use]",
		"  [Request interrupted by user for tool use]\n",
	} {
		if got := cleanUserDisplayText(raw); got != "" {
			t.Fatalf("cleanUserDisplayText(%q) = %q; want empty", raw, got)
		}
	}
	if got := cleanUserDisplayText("Please keep going"); got != "Please keep going" {
		t.Fatalf("unexpected non-marker result: %q", got)
	}
}
