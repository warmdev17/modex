package historycompact

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	DefaultMaxPromptIndex = 500
	maxPromptPreviewChars = 120
	maxHeadlineChars      = 120
)

// TurnSummaryData holds compact aggregate metadata for a completed historical turn.
type TurnSummaryData struct {
	Headline       string `json:"headline"`
	LeadKind       string `json:"lead_kind"`
	TotalSteps     int    `json:"total_steps"`
	ThoughtCount   int    `json:"thought_count"`
	CommandCount   int    `json:"command_count"`
	WebCount       int    `json:"web_count"`
	FileCount      int    `json:"file_count"`
	FailedCount    int    `json:"failed_count"`
	DiffAdded      int    `json:"diff_added"`
	DiffRemoved    int    `json:"diff_removed"`
	DurationMs     int64  `json:"duration_ms,omitempty"`
	HasComputerUse bool   `json:"has_computer_use,omitempty"`
}

// PromptIndexEntry is a lightweight pointer to a user prompt anywhere in a session.
type PromptIndexEntry struct {
	ID      string `json:"id"`
	TurnID  string `json:"turn_id"`
	Preview string `json:"preview"`
	Cursor  string `json:"cursor"`
}

// Item is a runtime-agnostic projection of a single history message entry.
type Item struct {
	Index           int
	ID              string
	Role            string
	Text            string
	Command         string
	Activity        string
	Status          string
	ExitCode        *int
	TurnID          string
	DurationMs      *int64
	Diffs           []string
	FilePaths       []string
	Query           string
	AttachmentNames []string
	MetaFlags       uint8
}

// TurnSpan represents a contiguous, whole-turn slice [Start, End) in a message list.
type TurnSpan struct {
	Start         int
	End           int
	TurnID        string
	HasPrompt     bool
	PromptID      string
	PromptPreview string
}

// ParseReadOptions validates optional compact-history query parameters on threads/read.
func ParseReadOptions(viewRaw, includeIndexRaw, afterCursorRaw []byte, hasView, hasIncludeIndex, hasAfterCursor, hasCursor, hasLimit bool) (view string, includePromptIndex bool, afterCursor string, err error) {
	if hasView && string(viewRaw) != "null" {
		v, ok := unmarshalStrictString(viewRaw)
		if !ok || (v != "" && v != "full" && v != "compact") {
			return "", false, "", errors.New("view must be \"full\" or \"compact\"")
		}
		if v == "compact" {
			view = "compact"
		} else {
			view = "full"
		}
	} else {
		view = "full"
	}

	if hasIncludeIndex && string(includeIndexRaw) != "null" {
		s := strings.TrimSpace(string(includeIndexRaw))
		switch s {
		case "true":
			includePromptIndex = true
		case "false":
			includePromptIndex = false
		default:
			return "", false, "", errors.New("include_prompt_index must be boolean")
		}
	}

	if hasAfterCursor && string(afterCursorRaw) != "null" {
		v, ok := unmarshalStrictString(afterCursorRaw)
		if !ok || len(v) > 8192 || strings.ContainsAny(v, "\r\n\x00") {
			return "", false, "", errors.New("invalid after_cursor")
		}
		afterCursor = v
	}

	if afterCursor != "" {
		if hasCursor {
			return "", false, "", errors.New("cursor and after_cursor are mutually exclusive")
		}
		if !hasLimit {
			return "", false, "", errors.New("after_cursor requires limit")
		}
	}
	return view, includePromptIndex, afterCursor, nil
}

func unmarshalStrictString(raw []byte) (string, bool) {
	s := strings.TrimSpace(string(raw))
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", false
	}
	out, err := strconv.Unquote(s)
	if err != nil {
		return "", false
	}
	return out, true
}

// IsCollapsibleWorkRole reports whether role represents collapsible turn activity.
func IsCollapsibleWorkRole(role string) bool {
	switch role {
	case "reasoning", "command", "web", "web_search", "file_change", "fileChange":
		return true
	default:
		return false
	}
}

func normalizedWorkRole(role string) string {
	switch role {
	case "web_search":
		return "web"
	case "fileChange":
		return "file_change"
	default:
		return role
	}
}

// IsFailedItem reports whether a work item ended in a failure state (excluding interrupts).
func IsFailedItem(it Item) bool {
	switch it.Status {
	case "interrupted", "cancelled", "canceled":
		return false
	case "failed", "declined":
		return true
	}
	return it.ExitCode != nil && *it.ExitCode != 0
}

// PartitionTurns groups chronological history items into whole turns starting at each user prompt.
func PartitionTurns(items []Item) []TurnSpan {
	if len(items) == 0 {
		return nil
	}
	var turns []TurnSpan
	start := 0
	flush := func(end int) {
		if end <= start {
			return
		}
		span := TurnSpan{
			Start: start,
			End:   end,
		}
		var firstTurnID string
		for i := start; i < end; i++ {
			it := items[i]
			if firstTurnID == "" && strings.TrimSpace(it.TurnID) != "" {
				firstTurnID = strings.TrimSpace(it.TurnID)
			}
			if i == start && it.Role == "user" {
				span.HasPrompt = true
				span.PromptID = strings.TrimSpace(it.ID)
				span.PromptPreview = PromptPreview(it.Text, it.AttachmentNames)
			}
		}
		switch {
		case firstTurnID != "":
			span.TurnID = firstTurnID
		case span.PromptID != "":
			span.TurnID = span.PromptID
		default:
			span.TurnID = fmt.Sprintf("idx:%d", span.Start)
		}
		turns = append(turns, span)
	}

	for i := 0; i < len(items); i++ {
		if items[i].Role == "user" && i > start {
			flush(i)
			start = i
		}
	}
	flush(len(items))
	return turns
}

// SliceTurns selects a whole-turn window [startTurn, endTurn) along with aligned older/newer cursors.
func SliceTurns(turns []TurnSpan, totalItems, limit int, cursor, afterCursor string) (startTurn, endTurn int, nextCursor, nextAfterCursor string, err error) {
	if cursor != "" && afterCursor != "" {
		return 0, 0, "", "", errors.New("cursor and after_cursor are mutually exclusive")
	}
	if len(turns) == 0 {
		if cursor != "" {
			if strings.HasPrefix(cursor, "turn:") {
				n, e := strconv.Atoi(strings.TrimPrefix(cursor, "turn:"))
				if e != nil || n < 0 || n > totalItems {
					return 0, 0, "", "", errors.New("invalid history cursor")
				}
			} else if n, e := strconv.Atoi(cursor); e != nil || n < 0 || n > totalItems {
				return 0, 0, "", "", errors.New("invalid history cursor")
			}
		}
		if afterCursor != "" {
			if n, e := strconv.Atoi(afterCursor); e != nil || n < 0 || n > totalItems {
				return 0, 0, "", "", errors.New("invalid after_cursor")
			}
		}
		return 0, 0, "", "", nil
	}
	if limit <= 0 {
		return 0, len(turns), "", "", nil
	}

	switch {
	case afterCursor != "":
		n, e := strconv.Atoi(afterCursor)
		if e != nil || n < 0 || n > totalItems {
			return 0, 0, "", "", errors.New("invalid after_cursor")
		}
		startTurn = len(turns)
		for i, t := range turns {
			if t.Start >= n {
				startTurn = i
				break
			}
		}
		endTurn = startTurn + limit
		if endTurn > len(turns) {
			endTurn = len(turns)
		}
	case strings.HasPrefix(cursor, "turn:"):
		n, e := strconv.Atoi(strings.TrimPrefix(cursor, "turn:"))
		if e != nil || n < 0 || n > totalItems {
			return 0, 0, "", "", errors.New("invalid history cursor")
		}
		startTurn = len(turns) - 1
		if n < totalItems {
			for i, t := range turns {
				if t.Start <= n && n < t.End {
					startTurn = i
					break
				}
			}
		}
		endTurn = startTurn + limit
		if endTurn > len(turns) {
			endTurn = len(turns)
		}
	case cursor != "":
		n, e := strconv.Atoi(cursor)
		if e != nil || n < 0 || n > totalItems {
			return 0, 0, "", "", errors.New("invalid history cursor")
		}
		endTurn = 0
		for i, t := range turns {
			if t.End <= n {
				endTurn = i + 1
			} else if t.Start < n && n < t.End {
				// Snap mid-turn legacy cursors to include the whole turn so replies are never severed.
				endTurn = i + 1
				break
			} else {
				break
			}
		}
		startTurn = endTurn - limit
		if startTurn < 0 {
			startTurn = 0
		}
	default:
		endTurn = len(turns)
		startTurn = endTurn - limit
		if startTurn < 0 {
			startTurn = 0
		}
	}

	if startTurn > 0 && startTurn < len(turns) {
		nextCursor = strconv.Itoa(turns[startTurn].Start)
	}
	if endTurn > 0 && endTurn < len(turns) {
		nextAfterCursor = strconv.Itoa(turns[endTurn].Start)
	}
	return startTurn, endTurn, nextCursor, nextAfterCursor, nil
}

// SummarizeTurn aggregates collapsible work entries within a completed turn.
func SummarizeTurn(turnItems []Item, turnDurationMs int64) (TurnSummaryData, bool) {
	var summary TurnSummaryData
	type stepMeta struct {
		kind   string
		title  string
		failed bool
		active bool
	}
	var workSteps []stepMeta
	var thoughtTitles []string

	for _, it := range turnItems {
		if !IsCollapsibleWorkRole(it.Role) {
			continue
		}
		role := normalizedWorkRole(it.Role)
		if role == "reasoning" && strings.TrimSpace(it.Text) == "" {
			continue
		}

		failed := IsFailedItem(it)
		active := it.Status == "inProgress"
		if failed {
			summary.FailedCount++
		}
		if !summary.HasComputerUse && itemUsesComputerTools(it) {
			summary.HasComputerUse = true
		}

		summary.TotalSteps++
		switch role {
		case "reasoning":
			summary.ThoughtCount++
			title := firstNonEmptyLine(it.Text)
			if title == "" {
				title = "Thought"
			}
			thoughtTitles = append(thoughtTitles, truncateUTF8(title, maxHeadlineChars))
		case "command":
			summary.CommandCount++
			kind, title := classifyCommandStep(it)
			workSteps = append(workSteps, stepMeta{kind: kind, title: title, failed: failed, active: active})
		case "web":
			summary.WebCount++
			title := strings.TrimSpace(it.Query)
			if title == "" {
				title = strings.TrimSpace(it.Command)
			}
			if title == "" {
				title = "Web search"
			}
			workSteps = append(workSteps, stepMeta{kind: "web", title: truncateUTF8(collapseSpaces(title), maxHeadlineChars), failed: failed, active: active})
		case "file_change":
			summary.FileCount++
			add, rem := countUnifiedDiffLines(it.Diffs, it.Text)
			summary.DiffAdded += add
			summary.DiffRemoved += rem
			title := fileChangeTitle(it.FilePaths, it.Command)
			workSteps = append(workSteps, stepMeta{kind: "file_change", title: title, failed: failed, active: active})
		}
	}

	if summary.TotalSteps == 0 {
		return TurnSummaryData{}, false
	}
	if turnDurationMs > 0 {
		summary.DurationMs = turnDurationMs
	} else {
		var dur int64
		for _, it := range turnItems {
			if it.Role == "user" && it.DurationMs != nil && *it.DurationMs > dur {
				dur = *it.DurationMs
			}
		}
		if dur > 0 {
			summary.DurationMs = dur
		}
	}

	if len(workSteps) == 0 {
		summary.LeadKind = "thought"
		if len(thoughtTitles) == 1 {
			summary.Headline = thoughtTitles[0]
		} else {
			last := thoughtTitles[len(thoughtTitles)-1]
			if last != "" && last != "Thought" {
				summary.Headline = last
			} else {
				summary.Headline = fmt.Sprintf("%d thoughts", summary.ThoughtCount)
			}
		}
		return summary, true
	}

	leadIdx := 0
	for i, s := range workSteps {
		if s.failed {
			leadIdx = i
			break
		}
	}
	if !workSteps[leadIdx].failed {
		for i, s := range workSteps {
			if s.active {
				leadIdx = i
				break
			}
		}
	}
	lead := workSteps[leadIdx]
	summary.LeadKind = lead.kind
	if len(workSteps) == 1 {
		summary.Headline = lead.title
	} else {
		summary.Headline = truncateUTF8(fmt.Sprintf("%s · +%d", lead.title, len(workSteps)-1), maxHeadlineChars)
	}
	return summary, true
}

func classifyCommandStep(it Item) (kind, title string) {
	act := firstNonEmptyLine(it.Activity)
	if act != "" {
		lower := strings.ToLower(act)
		switch {
		case strings.HasPrefix(lower, "read ") || strings.HasPrefix(lower, "list files"):
			return "read", truncateUTF8(act, maxHeadlineChars)
		case strings.HasPrefix(lower, "search "):
			return "search", truncateUTF8(act, maxHeadlineChars)
		}
	}
	cmd := collapseSpaces(it.Command)
	if cmd == "" {
		cmd = firstNonEmptyLine(it.Text)
	}
	if cmd == "" {
		return "command", "Command"
	}
	lower := strings.ToLower(cmd)
	fields := strings.Fields(lower)
	if len(fields) > 0 {
		first := fields[0]
		if idx := strings.LastIndexAny(first, `/\`); idx >= 0 {
			first = first[idx+1:]
		}
		switch first {
		case "cat", "head", "tail", "ls", "stat", "wc", "read":
			return "read", truncateUTF8(cmd, maxHeadlineChars)
		case "rg", "grep", "egrep", "fgrep", "find", "fd", "ag":
			return "search", truncateUTF8(cmd, maxHeadlineChars)
		case "sed":
			if strings.Contains(lower, " -n ") {
				return "read", truncateUTF8(cmd, maxHeadlineChars)
			}
		}
	}
	return "command", truncateUTF8(cmd, maxHeadlineChars)
}

func fileChangeTitle(paths []string, command string) string {
	var clean []string
	for _, p := range paths {
		s := strings.TrimSpace(p)
		if s != "" {
			clean = append(clean, s)
		}
	}
	if len(clean) == 0 && strings.TrimSpace(command) != "" {
		for _, line := range strings.Split(command, "\n") {
			if s := strings.TrimSpace(line); s != "" {
				clean = append(clean, s)
			}
		}
	}
	switch len(clean) {
	case 0:
		return "File edit"
	case 1:
		return truncateUTF8(clean[0], maxHeadlineChars)
	default:
		return truncateUTF8(fmt.Sprintf("%s · +%d files", clean[0], len(clean)-1), maxHeadlineChars)
	}
}

func countUnifiedDiffLines(diffs []string, fallbackText string) (added, removed int) {
	scan := func(patch string) {
		for _, line := range strings.Split(patch, "\n") {
			if len(line) == 0 {
				continue
			}
			if line[0] == '+' && !strings.HasPrefix(line, "+++") {
				added++
			} else if line[0] == '-' && !strings.HasPrefix(line, "---") {
				removed++
			}
		}
	}
	if len(diffs) > 0 {
		for _, d := range diffs {
			scan(d)
		}
		return added, removed
	}
	scan(fallbackText)
	return added, removed
}

var computerToolHints = []string{
	"browser_observe", "browser_click", "browser_type", "browser_key",
	"browser_scroll", "browser_navigate", "browser_select", "browser_fill_form",
	"browser_upload", "browser_open", "browser_tabs", "browser_console",
	"browser_network", "browser_wait", "computer_click", "computer_type",
	"computer_key", "computer_scroll", "computer_observe", "computer_launch_app",
	"computer_clipboard", "computer_status", "computer_request_takeover",
	"computer_start_sandbox",
}

func itemUsesComputerTools(it Item) bool {
	hay := strings.ToLower(it.Command + " " + it.Activity + " " + it.Query)
	if !strings.Contains(hay, "browser_") && !strings.Contains(hay, "computer_") {
		return false
	}
	for _, kw := range computerToolHints {
		if strings.Contains(hay, kw) {
			return true
		}
	}
	return false
}

// PromptPreview collapses whitespace and truncates safely on UTF-8 rune boundaries.
func PromptPreview(text string, attachmentNames []string) string {
	collapsed := collapseSpaces(text)
	if collapsed != "" {
		return truncateUTF8(collapsed, maxPromptPreviewChars)
	}
	for _, name := range attachmentNames {
		if s := strings.TrimSpace(name); s != "" {
			return truncateUTF8(s, maxPromptPreviewChars)
		}
	}
	return "Previous prompt"
}

// BuildPromptIndex emits up to the latest maxEntries user prompts in chronological order.
func BuildPromptIndex(turns []TurnSpan, maxEntries int) []PromptIndexEntry {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxPromptIndex
	}
	out := make([]PromptIndexEntry, 0, min(len(turns), maxEntries))
	for _, t := range turns {
		if !t.HasPrompt {
			continue
		}
		out = append(out, PromptIndexEntry{
			ID:      t.PromptID,
			TurnID:  t.TurnID,
			Preview: t.PromptPreview,
			Cursor:  fmt.Sprintf("turn:%d", t.Start),
		})
	}
	if len(out) > maxEntries {
		out = out[len(out)-maxEntries:]
	}
	return out
}

// PromptAnchorBeforeTurn returns a limit-independent jump anchor for the nearest prompt before startTurn.
func PromptAnchorBeforeTurn(turns []TurnSpan, startTurn int) map[string]any {
	if startTurn <= 0 || startTurn > len(turns) {
		return nil
	}
	for i := startTurn - 1; i >= 0; i-- {
		t := turns[i]
		if !t.HasPrompt {
			continue
		}
		return map[string]any{
			"id":      t.PromptID,
			"preview": t.PromptPreview,
			"cursor":  fmt.Sprintf("turn:%d", t.Start),
		}
	}
	return nil
}

// FindTurnActivityIndices locates the [start, end) item range matching turnID.
func FindTurnActivityIndices(turns []TurnSpan, items []Item, turnID string) (start, end int, ok bool) {
	target := strings.TrimSpace(turnID)
	if target == "" {
		return 0, 0, false
	}
	for _, t := range turns {
		if t.TurnID == target || (t.PromptID != "" && t.PromptID == target) || fmt.Sprintf("idx:%d", t.Start) == target {
			return t.Start, t.End, true
		}
	}
	for _, t := range turns {
		for i := t.Start; i < t.End && i < len(items); i++ {
			if strings.TrimSpace(items[i].TurnID) == target {
				return t.Start, t.End, true
			}
		}
	}
	return 0, 0, false
}

// CompactMapEntries collapses completed turns' work items into a single turn_summary entry each.
// Active turns and agent_activity entries are preserved verbatim.
func CompactMapEntries(entries []map[string]any, activeTurnID string) []map[string]any {
	if len(entries) == 0 {
		return entries
	}
	items := MapEntriesToItems(entries)
	turns := PartitionTurns(items)
	if len(turns) == 0 {
		return entries
	}
	out := make([]map[string]any, 0, len(entries))
	for _, span := range turns {
		turnItems := items[span.Start:span.End]
		turnMaps := entries[span.Start:span.End]
		isActive := false
		for _, it := range turnItems {
			if activeTurnID != "" && strings.TrimSpace(it.TurnID) == activeTurnID {
				isActive = true
				break
			}
			if IsCollapsibleWorkRole(it.Role) && it.Status == "inProgress" {
				isActive = true
				break
			}
		}
		if isActive {
			out = append(out, turnMaps...)
			continue
		}
		summary, hasWork := SummarizeTurn(turnItems, 0)
		if !hasWork {
			out = append(out, turnMaps...)
			continue
		}
		var repliesAndOther []map[string]any
		emittedSummary := false
		summaryMap := map[string]any{
			"id":           "turn-summary:" + span.TurnID,
			"role":         "turn_summary",
			"turn_id":      span.TurnID,
			"status":       "completed",
			"text":         "",
			"turn_summary": summary,
		}
		for i, m := range turnMaps {
			it := turnItems[i]
			if it.Role == "user" {
				copied := cloneStringMap(m)
				if tid, _ := copied["turn_id"].(string); strings.TrimSpace(tid) == "" {
					copied["turn_id"] = span.TurnID
				}
				out = append(out, copied)
				if !emittedSummary {
					out = append(out, summaryMap)
					emittedSummary = true
				}
				continue
			}
			if IsCollapsibleWorkRole(it.Role) {
				continue
			}
			copied := cloneStringMap(m)
			repliesAndOther = append(repliesAndOther, copied)
		}
		if !emittedSummary {
			out = append(out, summaryMap)
		}
		out = append(out, repliesAndOther...)
	}
	return out
}

// MapEntriesToItems extracts lightweight Item metadata from projected bridge/OpenCode message maps.
func MapEntriesToItems(entries []map[string]any) []Item {
	items := make([]Item, len(entries))
	for i, m := range entries {
		role, _ := m["role"].(string)
		id, _ := m["id"].(string)
		text, _ := m["display_text"].(string)
		if text == "" {
			text, _ = m["text"].(string)
		}
		cmd, _ := m["command"].(string)
		status, _ := m["status"].(string)
		turnID, _ := m["turn_id"].(string)
		actText, _ := m["activity"].(string)
		var query string
		var filePaths []string
		var diffs []string
		if actObj, ok := m["activity_item"].(map[string]any); ok {
			if q, ok := actObj["query"].(string); ok && q != "" {
				query = q
			}
			if action, ok := actObj["action"].(map[string]any); ok && query == "" {
				if q, ok := action["query"].(string); ok && q != "" {
					query = q
				} else if u, ok := action["url"].(string); ok && u != "" {
					query = u
				}
			}
			if actText == "" {
				if actions, ok := actObj["commandActions"].([]any); ok && len(actions) > 0 {
					if first, ok := actions[0].(map[string]any); ok {
						actText = formatCommandAction(first)
					}
				}
			}
			if changes, ok := actObj["changes"].([]any); ok {
				for _, ch := range changes {
					if cm, ok := ch.(map[string]any); ok {
						if p, ok := cm["path"].(string); ok && p != "" {
							filePaths = append(filePaths, p)
						}
						if d, ok := cm["diff"].(string); ok && d != "" {
							diffs = append(diffs, d)
						}
					}
				}
			}
		}
		var attNames []string
		if atts, ok := m["attachments"].([]map[string]string); ok {
			for _, a := range atts {
				if name := strings.TrimSpace(a["name"]); name != "" {
					attNames = append(attNames, name)
				}
			}
		} else if atts, ok := m["attachments"].([]any); ok {
			for _, a := range atts {
				if am, ok := a.(map[string]any); ok {
					if name, ok := am["name"].(string); ok && strings.TrimSpace(name) != "" {
						attNames = append(attNames, strings.TrimSpace(name))
					}
				}
			}
		}
		items[i] = Item{
			Index:           i,
			ID:              id,
			Role:            role,
			Text:            text,
			Command:         cmd,
			Activity:        actText,
			Status:          status,
			ExitCode:        intPtrFromAny(m["exit_code"]),
			TurnID:          turnID,
			DurationMs:      int64PtrFromAny(m["duration_ms"]),
			Diffs:           diffs,
			FilePaths:       filePaths,
			Query:           query,
			AttachmentNames: attNames,
		}
	}
	return items
}

func formatCommandAction(action map[string]any) string {
	typ, _ := action["type"].(string)
	path, _ := action["path"].(string)
	name, _ := action["name"].(string)
	q, _ := action["query"].(string)
	switch typ {
	case "read":
		if name != "" {
			return "Read " + name
		}
		if path != "" {
			return "Read " + path
		}
	case "listFiles":
		if path != "" {
			return "List files in " + path
		}
		return "List files"
	case "search":
		parts := []string{"Search"}
		if q != "" {
			parts = append(parts, q)
		}
		if path != "" {
			parts = append(parts, "in "+path)
		}
		return strings.Join(parts, " ")
	}
	return ""
}

func intPtrFromAny(v any) *int {
	switch n := v.(type) {
	case *int:
		return n
	case int:
		c := n
		return &c
	case int64:
		c := int(n)
		return &c
	case float64:
		c := int(n)
		return &c
	default:
		return nil
	}
}

func int64PtrFromAny(v any) *int64 {
	switch n := v.(type) {
	case *int64:
		return n
	case int64:
		c := n
		return &c
	case int:
		c := int64(n)
		return &c
	case float64:
		c := int64(n)
		return &c
	default:
		return nil
	}
}

func cloneStringMap(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// FastRevision computes an O(N) structural SHA-256 without marshaling full message payloads.
func FastRevision(prefix, view string, active bool, phase string, items []Item, extra string) string {
	h := sha256.New()
	WriteFastRevisionFields(h, prefix, view, active, phase, items, extra)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// WriteFastRevisionFields hashes structural metadata for all items plus full tail text/command.
func WriteFastRevisionFields(h hash.Hash, prefix, view string, active bool, phase string, items []Item, extra string) {
	writeLenStr(h, prefix)
	writeLenStr(h, view)
	if active {
		h.Write([]byte{1})
	} else {
		h.Write([]byte{0})
	}
	writeLenStr(h, phase)
	writeLenStr(h, extra)
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], uint64(len(items)))
	h.Write(buf[:])
	tailStart := len(items) - 3
	if tailStart < 0 {
		tailStart = 0
	}
	for i, it := range items {
		writeLenStr(h, it.ID)
		writeLenStr(h, it.Role)
		writeLenStr(h, it.TurnID)
		writeLenStr(h, it.Status)
		h.Write([]byte{it.MetaFlags})
		writeIntStrMeta(h, it.Text, i >= tailStart)
		writeIntStrMeta(h, it.Command, i >= tailStart)
		if it.ExitCode != nil {
			h.Write([]byte{1})
			binary.LittleEndian.PutUint64(buf[:], uint64(*it.ExitCode))
			h.Write(buf[:])
		} else {
			h.Write([]byte{0})
		}
		if it.DurationMs != nil {
			h.Write([]byte{1})
			binary.LittleEndian.PutUint64(buf[:], uint64(*it.DurationMs))
			h.Write(buf[:])
		} else {
			h.Write([]byte{0})
		}
		binary.LittleEndian.PutUint64(buf[:], uint64(len(it.AttachmentNames)))
		h.Write(buf[:])
		binary.LittleEndian.PutUint64(buf[:], uint64(len(it.Diffs)+len(it.FilePaths)))
		h.Write(buf[:])
	}
}

func writeLenStr(h hash.Hash, s string) {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], uint64(len(s)))
	h.Write(buf[:])
	if len(s) > 0 {
		h.Write([]byte(s))
	}
}

func writeIntStrMeta(h hash.Hash, s string, full bool) {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], uint64(len(s)))
	h.Write(buf[:])
	if full || len(s) <= 64 {
		if len(s) > 0 {
			h.Write([]byte(s))
		}
		return
	}
	h.Write([]byte(s[:32]))
	h.Write([]byte(s[len(s)-32:]))
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func truncateUTF8(s string, maxChars int) string {
	if maxChars <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxChars {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxChars {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String()) + "…"
}
