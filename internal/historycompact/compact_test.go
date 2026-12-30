package historycompact

import (
	"fmt"
	"strings"
	"testing"
)

func intPtr(v int) *int       { return &v }
func int64Ptr(v int64) *int64 { return &v }

func TestPartitionAndSliceTurnsWholeBoundaries(t *testing.T) {
	items := []Item{
		{Index: 0, ID: "u1", Role: "user", Text: "first prompt", TurnID: "t1"},
		{Index: 1, ID: "r1", Role: "reasoning", Text: "thinking 1", TurnID: "t1"},
		{Index: 2, ID: "c1", Role: "command", Command: "ls -la", Status: "completed", ExitCode: intPtr(0), TurnID: "t1"},
		{Index: 3, ID: "a1", Role: "assistant", Text: "done 1", TurnID: "t1"},
		{Index: 4, ID: "u2", Role: "user", Text: "second prompt", TurnID: "t2"},
		{Index: 5, ID: "c2", Role: "command", Command: "rg foo", Status: "completed", ExitCode: intPtr(0), TurnID: "t2"},
		{Index: 6, ID: "c3", Role: "command", Command: "cat a.go", Status: "completed", ExitCode: intPtr(0), TurnID: "t2"},
		{Index: 7, ID: "a2", Role: "assistant", Text: "done 2", TurnID: "t2"},
		{Index: 8, ID: "u3", Role: "user", Text: "third prompt", TurnID: "t3"},
		{Index: 9, ID: "a3", Role: "assistant", Text: "done 3", TurnID: "t3"},
	}

	turns := PartitionTurns(items)
	if len(turns) != 3 {
		t.Fatalf("expected 3 turns, got %d: %+v", len(turns), turns)
	}

	// Latest 1 turn -> only t3, older cursor points to t3 start (8), no after_cursor.
	s, e, next, after, err := SliceTurns(turns, len(items), 1, "", "")
	if err != nil || s != 2 || e != 3 || next != "8" || after != "" {
		t.Fatalf("latest(1) = (%d,%d,%q,%q,%v)", s, e, next, after, err)
	}

	// Jump to t1 via turn:0 with limit=1 -> full t1 [0,4), no older cursor, after_cursor="4".
	s, e, next, after, err = SliceTurns(turns, len(items), 1, "turn:0", "")
	if err != nil || s != 0 || e != 1 || next != "" || after != "4" {
		t.Fatalf("jump(turn:0, limit=1) = (%d,%d,%q,%q,%v)", s, e, next, after, err)
	}

	// Mid-turn legacy numeric cursor snaps to full turn so reply is never severed.
	s, e, next, after, err = SliceTurns(turns, len(items), 1, "6", "")
	if err != nil || s != 1 || e != 2 || next != "4" || after != "8" {
		t.Fatalf("snap(cursor=6, limit=1) = (%d,%d,%q,%q,%v)", s, e, next, after, err)
	}

	// Forward pagination via after_cursor="4" limit=2 -> t2 and t3, reaching latest (after="").
	s, e, next, after, err = SliceTurns(turns, len(items), 2, "", "4")
	if err != nil || s != 1 || e != 3 || next != "4" || after != "" {
		t.Fatalf("forward(after=4, limit=2) = (%d,%d,%q,%q,%v)", s, e, next, after, err)
	}

	// Mutually exclusive cursors rejected.
	if _, _, _, _, err := SliceTurns(turns, len(items), 1, "4", "8"); err == nil {
		t.Fatal("expected error for cursor + after_cursor together")
	}
}

func TestSummarizeTurnCountsDiffsAndComputerUse(t *testing.T) {
	items := []Item{
		{ID: "u1", Role: "user", Text: "check page", DurationMs: int64Ptr(12500)},
		{ID: "r1", Role: "reasoning", Text: "Plan step"},
		{ID: "r2", Role: "reasoning", Text: "   "},
		{ID: "c1", Role: "command", Activity: "Read extension_bridge.go", Command: "cat extension_bridge.go", Status: "completed", ExitCode: intPtr(0)},
		{ID: "c2", Role: "command", Command: "browser_observe tab", Status: "failed", ExitCode: intPtr(1)},
		{ID: "c3", Role: "command", Command: "sleep 1", Status: "interrupted", ExitCode: intPtr(130)},
		{ID: "w1", Role: "web", Query: "modex docs", Status: "completed"},
		{ID: "f1", Role: "file_change", FilePaths: []string{"a.go"}, Diffs: []string{"--- a/a.go\n+++ b/a.go\n+line1\n+line2\n-old1\n"}},
	}
	sum, ok := SummarizeTurn(items, 0)
	if !ok {
		t.Fatal("expected turn summary")
	}
	if sum.TotalSteps != 6 || sum.ThoughtCount != 1 || sum.CommandCount != 3 || sum.WebCount != 1 || sum.FileCount != 1 {
		t.Fatalf("unexpected counts: %+v", sum)
	}
	if sum.FailedCount != 1 {
		t.Fatalf("expected interrupted excluded from failed_count, got %d", sum.FailedCount)
	}
	if sum.DiffAdded != 2 || sum.DiffRemoved != 1 {
		t.Fatalf("unexpected diff totals: +%d -%d", sum.DiffAdded, sum.DiffRemoved)
	}
	if !sum.HasComputerUse || sum.DurationMs != 12500 {
		t.Fatalf("expected computer_use and duration 12500, got %+v", sum)
	}
	if !strings.Contains(sum.Headline, "+4") {
		t.Fatalf("expected +4 suffix in headline, got %q", sum.Headline)
	}
}

func TestBuildPromptIndexBoundedAndChronological(t *testing.T) {
	var items []Item
	for i := 0; i < 600; i++ {
		items = append(items, Item{
			Index:  i,
			ID:     fmt.Sprintf("u%d", i),
			Role:   "user",
			Text:   fmt.Sprintf("Prompt number %d", i),
			TurnID: fmt.Sprintf("t%d", i),
		})
	}
	turns := PartitionTurns(items)
	idx := BuildPromptIndex(turns, 0)
	if len(idx) != DefaultMaxPromptIndex {
		t.Fatalf("expected %d prompt index entries, got %d", DefaultMaxPromptIndex, len(idx))
	}
	if idx[0].ID != "u100" || idx[len(idx)-1].ID != "u599" || idx[0].Cursor != "turn:100" {
		t.Fatalf("unexpected prompt index bounds: first=%+v last=%+v", idx[0], idx[len(idx)-1])
	}
}

func TestCompactMapEntriesPreservesActiveAndAgentActivity(t *testing.T) {
	entries := []map[string]any{
		{"id": "u1", "role": "user", "text": "old task", "turn_id": "t1"},
		{"id": "r1", "role": "reasoning", "text": "thinking", "turn_id": "t1", "status": "completed"},
		{"id": "c1", "role": "command", "command": "ls", "turn_id": "t1", "status": "completed", "exit_code": 0},
		{"id": "ag1", "role": "agent_activity", "turn_id": "t1", "activity_item": map[string]any{"targets": []any{map[string]any{"id": "sub1"}}}},
		{"id": "a1", "role": "assistant", "text": "old reply", "turn_id": "t1", "status": "completed"},
		{"id": "u2", "role": "user", "text": "live task", "turn_id": "t2"},
		{"id": "c2", "role": "command", "command": "go test", "turn_id": "t2", "status": "inProgress"},
	}
	compact := CompactMapEntries(entries, "t2")
	if len(compact) != 6 {
		t.Fatalf("expected 6 compact entries (u1, summary, ag1, a1, u2, c2), got %d: %+v", len(compact), compact)
	}
	if compact[1]["role"] != "turn_summary" || compact[1]["turn_id"] != "t1" {
		t.Fatalf("expected turn_summary at index 1, got %+v", compact[1])
	}
	if compact[2]["role"] != "agent_activity" {
		t.Fatalf("expected agent_activity preserved verbatim, got %+v", compact[2])
	}
	if compact[5]["id"] != "c2" || compact[5]["status"] != "inProgress" {
		t.Fatalf("expected active turn preserved raw, got %+v", compact[5])
	}
}

func TestFindTurnActivityIndicesFallbackAndFastRevision(t *testing.T) {
	items := []Item{
		{Index: 0, ID: "c0", Role: "command", Command: "ls"},
		{Index: 1, ID: "u1", Role: "user", Text: "go"},
		{Index: 2, ID: "c1", Role: "command", Command: "cat foo.go"},
	}
	turns := PartitionTurns(items)
	s, e, ok := FindTurnActivityIndices(turns, items, "idx:0")
	if !ok || s != 0 || e != 1 {
		t.Fatalf("idx:0 lookup = (%d,%d,%v)", s, e, ok)
	}
	s, e, ok = FindTurnActivityIndices(turns, items, "u1")
	if !ok || s != 1 || e != 3 {
		t.Fatalf("u1 lookup = (%d,%d,%v)", s, e, ok)
	}
	rev1 := FastRevision("p", "compact", false, "idle", items, "")
	items[2].MetaFlags = 1
	rev2 := FastRevision("p", "compact", false, "idle", items, "")
	if rev1 == rev2 {
		t.Fatal("expected MetaFlags change to change FastRevision")
	}
}
