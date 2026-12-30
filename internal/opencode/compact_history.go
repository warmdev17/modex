package opencode

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/warmdev/modex/internal/historycompact"
)

func fetchOpenCodeTurnActivity(ctx context.Context, call EventCaller, id, cwd, turnID string, emit func(string, json.RawMessage)) (map[string]any, error) {
	const pageLimit = 50
	const maxPages = 40
	var collected []message
	seen := map[string]bool{}
	cursor := ""
	found := false

	for page := 0; page < maxPages; page++ {
		msgs, next, err := fetchMessages(ctx, call, id, pageLimit, true, cursor, emit)
		if err != nil {
			return nil, err
		}
		if len(msgs) == 0 {
			break
		}
		// Prepend older page to keep chronological order across scanned pages.
		combined := make([]message, 0, len(msgs)+len(collected))
		combined = append(combined, msgs...)
		combined = append(combined, collected...)
		collected = combined

		entries, _, _ := projectMessages(id, cwd, collected)
		items := historycompact.MapEntriesToItems(entries)
		turns := historycompact.PartitionTurns(items)
		start, end, ok := historycompact.FindTurnActivityIndices(turns, items, turnID)
		if ok {
			// If start > 0 or we reached the oldest page (next == ""), the full turn is collected.
			if start > 0 || next == "" {
				work := make([]map[string]any, 0, end-start)
				for _, entry := range entries[start:end] {
					role, _ := entry["role"].(string)
					if historycompact.IsCollapsibleWorkRole(role) {
						work = append(work, entry)
					}
				}
				return map[string]any{"thread_id": id, "turn_id": turnID, "messages": work}, nil
			}
			found = true
		}
		if next == "" || seen[next] {
			break
		}
		seen[next] = true
		cursor = next
	}

	if found {
		entries, _, _ := projectMessages(id, cwd, collected)
		items := historycompact.MapEntriesToItems(entries)
		turns := historycompact.PartitionTurns(items)
		if start, end, ok := historycompact.FindTurnActivityIndices(turns, items, turnID); ok {
			work := make([]map[string]any, 0, end-start)
			for _, entry := range entries[start:end] {
				role, _ := entry["role"].(string)
				if historycompact.IsCollapsibleWorkRole(role) {
					work = append(work, entry)
				}
			}
			return map[string]any{"thread_id": id, "turn_id": turnID, "messages": work}, nil
		}
	}

	// Also allow matching by raw message turn_id metadata if a turn had no visible user message.
	entries, _, _ := projectMessages(id, cwd, collected)
	work := []map[string]any{}
	target := strings.TrimSpace(turnID)
	for _, entry := range entries {
		tid, _ := entry["turn_id"].(string)
		role, _ := entry["role"].(string)
		if strings.TrimSpace(tid) == target && historycompact.IsCollapsibleWorkRole(role) {
			work = append(work, entry)
		}
	}
	return map[string]any{"thread_id": id, "turn_id": turnID, "messages": work}, nil
}
