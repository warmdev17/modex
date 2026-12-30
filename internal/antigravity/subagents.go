package antigravity

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/execution"
)

const (
	subagentPrefix            = "agy-sub:"
	maxParentTranscriptBytes  = 16 << 20
	maxChildTranscriptBytes   = 8 << 20
	maxTranscriptLineBytes    = 2 << 20
	maxSubagentWatchDuration     = 15 * time.Minute
	subagentStaleRunningAfter    = 5 * time.Minute
	defaultSubagentStartupGrace  = 30 * time.Second
	subagentResolveTimeout       = 3 * time.Second
	subagentResolveInitialPoll   = 25 * time.Millisecond
	subagentResolveMaxPoll       = 200 * time.Millisecond
	maxDeferredSubagents         = 128
	maxDeferredSubagentAge       = 2 * time.Minute
)

type parentTranscriptScanCacheEntry struct {
	path        string
	size        int64
	modTimeNano int64
	subs        []discoveredSubagent
}

type subagentRef struct {
	ID           string
	Native       string
	ParentID     string
	ParentNative string
	ParentTurn   string
	ToolCallID   string
	Workspace    string
	Role         string
	BrainDir     string
}

type discoveredSubagent struct {
	Native        string
	Role          string
	Prompt        string
	BrainDir      string
	ParentReplied bool
}

type transcriptToolCall struct {
	Name string            `json:"name"`
	Args map[string]string `json:"args"`
}

type transcriptStep struct {
	StepIndex int                  `json:"step_index"`
	Source    string               `json:"source"`
	Type      string               `json:"type"`
	Status    string               `json:"status"`
	CreatedAt string               `json:"created_at"`
	Model     string               `json:"model"`
	Thinking  string               `json:"thinking"`
	Content   string               `json:"content"`
	Error     string               `json:"error"`
	ToolCalls []transcriptToolCall `json:"tool_calls"`
}

func defaultBrainDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return []string{
		filepath.Join(home, ".gemini", "antigravity-cli", "brain"),
		filepath.Join(home, ".gemini", "antigravity", "brain"),
	}
}

func (r *Router) SetBrainDirs(dirs ...string) {
	r.mu.Lock()
	r.brainDirs = append([]string(nil), dirs...)
	r.mu.Unlock()
}

func (r *Router) SetSubagentPollInterval(d time.Duration) {
	r.mu.Lock()
	r.subagentPoll = d
	r.mu.Unlock()
}

func (r *Router) SetSubagentStartupGrace(d time.Duration) {
	r.mu.Lock()
	r.subagentStartupGrace = d
	r.mu.Unlock()
}

func (r *Router) effectiveBrainDirsLocked() []string {
	if len(r.brainDirs) > 0 {
		return r.brainDirs
	}
	return defaultBrainDirs()
}

func (r *Router) effectiveSubagentPollLocked() time.Duration {
	if r.subagentPoll > 0 {
		return r.subagentPoll
	}
	return time.Second
}

func (r *Router) effectiveSubagentStartupGraceLocked() time.Duration {
	if r.subagentStartupGrace > 0 {
		return r.subagentStartupGrace
	}
	return defaultSubagentStartupGrace
}

func validSubagentUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				return false
			}
		}
	}
	return true
}

func transcriptPath(brainDir, convID string) (string, bool) {
	if brainDir == "" || !validSubagentUUID(convID) {
		return "", false
	}
	return filepath.Join(brainDir, convID, ".system_generated", "logs", "transcript.jsonl"), true
}

func findTranscript(brainDirs []string, convID string) (string, string) {
	if !validSubagentUUID(convID) {
		return "", ""
	}
	for _, dir := range brainDirs {
		p, ok := transcriptPath(dir, convID)
		if !ok {
			continue
		}
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return dir, p
		}
	}
	return "", ""
}

func readTranscriptSteps(path string, maxBytes int64) ([]transcriptStep, time.Time, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, err
	}
	if !info.Mode().IsRegular() {
		return nil, time.Time{}, errors.New("transcript is not a regular file")
	}
	if info.Size() > maxBytes {
		if _, err := f.Seek(info.Size()-maxBytes, io.SeekStart); err != nil {
			return nil, time.Time{}, err
		}
	}
	reader := bufio.NewReaderSize(io.LimitReader(f, maxBytes), 64*1024)
	var steps []transcriptStep
	var buf []byte
	for {
		buf = buf[:0]
		oversized := false
		for {
			chunk, readErr := reader.ReadSlice('\n')
			if !oversized {
				if len(buf)+len(chunk) > maxTranscriptLineBytes {
					oversized = true
					buf = buf[:0]
				} else {
					buf = append(buf, chunk...)
				}
			}
			if readErr == bufio.ErrBufferFull {
				continue
			}
			if !oversized && len(buf) > 0 {
				line := strings.TrimSpace(string(buf))
				if len(line) > 0 && line[0] == '{' {
					var step transcriptStep
					if json.Unmarshal([]byte(line), &step) == nil {
						steps = append(steps, step)
					}
				}
			}
			if readErr != nil {
				return steps, info.ModTime(), nil
			}
			break
		}
	}
}

func unquoteArg(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil {
		return strings.TrimSpace(s)
	}
	return raw
}

func stripSingleBullet(s string) string {
	if len(s) >= 2 && (s[0] == '-' || s[0] == '*') && (s[1] == ' ' || s[1] == '\t') {
		return strings.TrimLeft(s[2:], " \t")
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(s) && s[i] == '.' && (s[i+1] == ' ' || s[i+1] == '\t') {
		return strings.TrimLeft(s[i+2:], " \t")
	}
	return s
}

func skipSubagentSeparator(s string, allowComma bool) string {
	chars := " \t\r\n"
	if allowComma {
		chars = " \t\r\n,"
	}
	trimmed := strings.TrimLeft(s, chars)
	// Strip at most one markdown ("- ", "* ") or numbered ("1. ", "2. ") bullet prefix per item.
	if after := stripSingleBullet(trimmed); after != trimmed {
		return after
	}
	return trimmed
}

const maxSubagentIntroBytes = 120

func skipOptionalSubagentIntro(raw string) string {
	trimmed := skipSubagentSeparator(raw, false)
	if trimmed == "" || trimmed[0] == '{' || trimmed[0] == '[' {
		return trimmed
	}
	// Tolerate at most one short non-JSON intro line directly after the marker and directly before '{'/'['.
	// Never skip across a blank line or skip lines containing JSON delimiters.
	s := strings.TrimLeft(raw, " \t")
	if strings.HasPrefix(s, "\r\n") {
		s = s[2:]
	} else if strings.HasPrefix(s, "\n") {
		s = s[1:]
	}
	s = strings.TrimLeft(s, " \t")
	if s == "" || s[0] == '\n' || s[0] == '\r' {
		return ""
	}
	nl := strings.IndexByte(s, '\n')
	if nl < 0 {
		return ""
	}
	line := strings.TrimSpace(s[:nl])
	if line == "" || len(line) > maxSubagentIntroBytes || strings.ContainsAny(line, "{}[]") {
		return ""
	}
	after := strings.TrimLeft(s[nl+1:], " \t")
	if after == "" || after[0] == '\n' || after[0] == '\r' {
		return ""
	}
	after = stripSingleBullet(after)
	if after != "" && (after[0] == '{' || after[0] == '[') {
		return after
	}
	return ""
}

func extractCreatedSubagentIDs(content string) []string {
	markers := []string{
		"Created the following subagents:",
		"Created the following subagent:",
	}
	bestIdx := -1
	bestLen := 0
	for _, marker := range markers {
		if idx := strings.Index(content, marker); idx >= 0 && (bestIdx < 0 || idx < bestIdx) {
			bestIdx = idx
			bestLen = len(marker)
		}
	}
	if bestIdx < 0 {
		return nil
	}
	rest := skipOptionalSubagentIntro(content[bestIdx+bestLen:])
	if rest == "" {
		return nil
	}
	var ids []string
	seen := map[string]bool{}
	add := func(raw string) {
		id := strings.ToLower(strings.TrimSpace(raw))
		if validSubagentUUID(id) && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if rest[0] == '[' {
		dec := json.NewDecoder(strings.NewReader(rest))
		var items []struct {
			ConversationID string `json:"conversationId"`
		}
		if err := dec.Decode(&items); err != nil {
			return nil
		}
		for _, item := range items {
			add(item.ConversationID)
		}
		return ids
	}
	for rest != "" && rest[0] == '{' {
		dec := json.NewDecoder(strings.NewReader(rest))
		var payload struct {
			ConversationID string `json:"conversationId"`
		}
		if err := dec.Decode(&payload); err != nil {
			break
		}
		add(payload.ConversationID)
		off := int(dec.InputOffset())
		if off <= 0 || off > len(rest) {
			break
		}
		rest = skipSubagentSeparator(rest[off:], true)
	}
	return ids
}

func extractSystemMessagePrompt(content string) string {
	if idx := strings.LastIndex(content, "<SYSTEM_MESSAGE>"); idx >= 0 {
		content = content[idx+len("<SYSTEM_MESSAGE>"):]
	}
	if idx := strings.Index(content, "</SYSTEM_MESSAGE>"); idx >= 0 {
		content = content[:idx]
	}
	content = strings.TrimSpace(content)
	if strings.HasPrefix(content, "[Message]") {
		if idx := strings.Index(content, " content="); idx >= 0 {
			content = content[idx+len(" content="):]
		}
	}
	return strings.TrimSpace(content)
}

func extractUserRequest(content string) string {
	if idx := strings.Index(content, "<USER_REQUEST>"); idx >= 0 {
		rest := content[idx+len("<USER_REQUEST>"):]
		if end := strings.Index(rest, "</USER_REQUEST>"); end >= 0 {
			return strings.TrimSpace(rest[:end])
		}
	}
	return strings.TrimSpace(content)
}

func extractSystemSenders(content string) []string {
	var senders []string
	rest := content
	for {
		idx := strings.Index(rest, "sender=")
		if idx < 0 {
			break
		}
		rest = rest[idx+len("sender="):]
		if len(rest) >= 36 {
			cand := strings.ToLower(rest[:36])
			if validSubagentUUID(cand) {
				senders = append(senders, cand)
			}
		}
	}
	return senders
}

func firstChildPrompt(brainDir, childUUID string) string {
	p, ok := transcriptPath(brainDir, childUUID)
	if !ok {
		return ""
	}
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	scanner := bufio.NewScanner(io.LimitReader(f, 128*1024))
	scanner.Buffer(make([]byte, 16*1024), 128*1024)
	for scanner.Scan() {
		var step transcriptStep
		if json.Unmarshal(scanner.Bytes(), &step) != nil {
			continue
		}
		if step.Type == "SYSTEM_MESSAGE" && step.Content != "" {
			return extractSystemMessagePrompt(step.Content)
		}
		if step.Type == "USER_INPUT" && step.Content != "" {
			return extractUserRequest(step.Content)
		}
		break
	}
	return ""
}

func scanParentSubagents(brainDirs []string, parentNative string) ([]discoveredSubagent, string) {
	subs, dir, _ := scanParentTranscript(brainDirs, parentNative)
	return subs, dir
}

func (r *Router) scanParentSubagentsCached(brainDirs []string, parentNative string) ([]discoveredSubagent, string, bool) {
	brainDir, path := findTranscript(brainDirs, parentNative)
	if path == "" {
		return nil, "", false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, brainDir, false
	}
	size := info.Size()
	modNano := info.ModTime().UnixNano()

	r.parentScanMu.Lock()
	if cached, ok := r.parentScanCache[parentNative]; ok &&
		cached.path == path && cached.size == size && cached.modTimeNano == modNano {
		subs := append([]discoveredSubagent(nil), cached.subs...)
		r.parentScanMu.Unlock()
		return subs, brainDir, true
	}
	r.parentScanMu.Unlock()

	subs, scannedDir, _ := scanParentTranscript(brainDirs, parentNative)
	if scannedDir != "" {
		brainDir = scannedDir
	}
	r.parentScanMu.Lock()
	if r.parentScanCache == nil {
		r.parentScanCache = make(map[string]parentTranscriptScanCacheEntry)
	}
	r.parentScanCache[parentNative] = parentTranscriptScanCacheEntry{
		path:        path,
		size:        size,
		modTimeNano: modNano,
		subs:        append([]discoveredSubagent(nil), subs...),
	}
	r.parentScanMu.Unlock()
	return subs, brainDir, false
}

type transcriptTurnTiming struct {
	startedAtMs int64
	durationMs  int64
}

func parseTranscriptTimeMs(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UnixMilli()
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UnixMilli()
	}
	return 0
}

func parseCompletedAtHeaderMs(content string) int64 {
	if content == "" {
		return 0
	}
	rest := content
	sawCreatedAt := false
	for line := 0; line < 4 && rest != ""; line++ {
		var cur string
		if idx := strings.IndexByte(rest, '\n'); idx >= 0 {
			cur = rest[:idx]
			rest = rest[idx+1:]
		} else {
			cur = rest
			rest = ""
		}
		trimmed := strings.TrimSpace(cur)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "Created At:") {
			sawCreatedAt = true
			continue
		}
		if after, ok := strings.CutPrefix(trimmed, "Completed At:"); ok {
			if !sawCreatedAt {
				return 0
			}
			if ms := parseTranscriptTimeMs(after); ms > 0 {
				return ms
			}
			return 0
		}
		break
	}
	return 0
}

func extractTranscriptTurnTimings(steps []transcriptStep) []transcriptTurnTiming {
	const maxTurnDurationMs = 24 * 60 * 60 * 1000
	var out []transcriptTurnTiming
	curStart := int64(0)
	curEnd := int64(0)
	hasTurn := false
	flush := func() {
		if !hasTurn {
			return
		}
		if curStart <= 0 {
			// Preserve 1:1 user-turn slot alignment even when a user step lacks a valid CreatedAt.
			out = append(out, transcriptTurnTiming{})
			return
		}
		dur := int64(0)
		if curEnd > curStart {
			dur = curEnd - curStart
			if dur > maxTurnDurationMs {
				dur = 0
			}
		}
		out = append(out, transcriptTurnTiming{startedAtMs: curStart, durationMs: dur})
	}
	for _, step := range steps {
		if step.Source == "USER_EXPLICIT" || step.Type == "USER_INPUT" {
			flush()
			curStart = parseTranscriptTimeMs(step.CreatedAt)
			curEnd = curStart
			hasTurn = true
			continue
		}
		if !hasTurn || curStart <= 0 {
			continue
		}
		if ts := parseTranscriptTimeMs(step.CreatedAt); ts > curEnd && ts-curStart <= maxTurnDurationMs {
			curEnd = ts
		}
		if step.Type == "GENERIC" {
			if ts := parseCompletedAtHeaderMs(step.Content); ts > curEnd && ts-curStart <= maxTurnDurationMs {
				curEnd = ts
			}
		}
	}
	flush()
	return out
}

func hydrateChatTurnTimingsLocked(c *chat, timings []transcriptTurnTiming) {
	if c == nil || len(timings) == 0 || len(c.messages) == 0 {
		return
	}
	var userIndices []int
	for i := range c.messages {
		if c.messages[i].Role == "user" {
			userIndices = append(userIndices, i)
		}
	}
	n := len(userIndices)
	if len(timings) < n {
		n = len(timings)
	}
	if n == 0 {
		return
	}
	uOff := len(userIndices) - n
	tOff := len(timings) - n
	for i := 0; i < n; i++ {
		msg := &c.messages[userIndices[uOff+i]]
		t := timings[tOff+i]
		if msg.StartedAtMs == nil && t.startedAtMs > 0 {
			s := t.startedAtMs
			msg.StartedAtMs = &s
		}
		isActiveMsg := msg.Status == "inProgress" || (c.active != "" && msg.Turn == c.active)
		if !isActiveMsg && msg.DurationMs == nil && t.durationMs > 0 {
			d := t.durationMs
			msg.DurationMs = &d
		}
	}
}

func scanParentTranscript(brainDirs []string, parentNative string) ([]discoveredSubagent, string, []transcriptStep) {
	brainDir, path := findTranscript(brainDirs, parentNative)
	if path == "" {
		return nil, "", nil
	}
	steps, _, err := readTranscriptSteps(path, maxParentTranscriptBytes)
	if err != nil {
		return nil, brainDir, nil
	}
	type pendingCall struct {
		role   string
		prompt string
	}
	var queue []pendingCall
	var found []discoveredSubagent
	seen := map[string]int{}
	replied := map[string]bool{}
	for _, step := range steps {
		switch step.Type {
		case "PLANNER_RESPONSE":
			for _, tc := range step.ToolCalls {
				if tc.Name != "invoke_subagent" {
					continue
				}
				role := unquoteArg(tc.Args["Role"])
				if role == "" {
					role = unquoteArg(tc.Args["TypeName"])
				}
				if role == "" {
					role = "Antigravity subagent"
				}
				queue = append(queue, pendingCall{role: cleanSingleLabel(role), prompt: unquoteArg(tc.Args["Prompt"])})
			}
		case "GENERIC":
			for _, childID := range extractCreatedSubagentIDs(step.Content) {
				if idx, exists := seen[childID]; exists {
					if found[idx].Role == "Antigravity subagent" && found[idx].Prompt == "" && len(queue) > 0 {
						if childPrompt := firstChildPrompt(brainDir, childID); childPrompt != "" {
							for i, cand := range queue {
								if cand.prompt != "" && cand.prompt == childPrompt {
									found[idx].Role = cand.role
									found[idx].Prompt = cand.prompt
									queue = append(queue[:i], queue[i+1:]...)
									break
								}
							}
						}
					}
					continue
				}
				role := "Antigravity subagent"
				prompt := ""
				if len(queue) > 0 {
					matchIdx := 0
					if len(queue) > 1 {
						if childPrompt := firstChildPrompt(brainDir, childID); childPrompt != "" {
							for i, cand := range queue {
								if cand.prompt != "" && cand.prompt == childPrompt {
									matchIdx = i
									break
								}
							}
						}
					}
					role = queue[matchIdx].role
					prompt = queue[matchIdx].prompt
					queue = append(queue[:matchIdx], queue[matchIdx+1:]...)
				}
				seen[childID] = len(found)
				found = append(found, discoveredSubagent{
					Native:   childID,
					Role:     role,
					Prompt:   prompt,
					BrainDir: brainDir,
				})
			}
		case "SYSTEM_MESSAGE":
			for _, s := range extractSystemSenders(step.Content) {
				replied[s] = true
			}
		}
	}
	for i := range found {
		if replied[found[i].Native] {
			found[i].ParentReplied = true
		}
	}
	return found, brainDir, steps
}

func cleanSingleLabel(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " "))
	if len(s) > 96 {
		s = strings.TrimSpace(boundedUTF8(s, 96))
	}
	if s == "" {
		return "Antigravity subagent"
	}
	return s
}

func boundedUTF8(s string, maxBytes int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if len(s) <= maxBytes {
		return s
	}
	limit := maxBytes
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

func stripStepHeader(content string) string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	i := 0
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "Created At:") || strings.HasPrefix(t, "Completed At:") || t == "" {
			i++
			continue
		}
		break
	}
	return strings.TrimSpace(strings.Join(lines[i:], "\n"))
}

func mapStepStatus(status string) string {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "RUNNING", "PENDING":
		return "inProgress"
	case "ERROR", "INVALID":
		return "failed"
	case "CANCELLED", "CANCELED":
		return "interrupted"
	default:
		return "completed"
	}
}

func readSubagentTranscript(brainDir, childUUID string, parentReplied, parentActive bool) ([]message, string, bool) {
	msgs, status, active, _ := readSubagentTranscriptState(brainDir, childUUID, parentReplied, parentActive)
	return msgs, status, active
}

func readSubagentTranscriptState(brainDir, childUUID string, parentReplied, parentActive bool) ([]message, string, bool, bool) {
	path, ok := transcriptPath(brainDir, childUUID)
	if !ok {
		return nil, "unknown", false, true
	}
	steps, modTime, err := readTranscriptSteps(path, maxChildTranscriptBytes)
	if err != nil {
		missing := os.IsNotExist(err)
		if parentReplied {
			return nil, "completed", false, missing
		}
		return nil, "unknown", false, missing
	}
	var msgs []message
	const turnID = "subagent"
	lastPlannerIdx := -1
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].Type == "PLANNER_RESPONSE" {
			lastPlannerIdx = i
			break
		}
	}
	lastTerminalError := false
	for i := 0; i < len(steps); i++ {
		step := steps[i]
		switch step.Type {
		case "SYSTEM_MESSAGE":
			text := extractSystemMessagePrompt(step.Content)
			if text != "" {
				msgs = append(msgs, message{
					ID:     fmt.Sprintf("sub-%d-user", step.StepIndex),
					Role:   "user",
					Text:   boundedUTF8(text, 32<<10),
					Turn:   turnID,
					Status: "completed",
				})
			}
		case "USER_INPUT":
			text := extractUserRequest(step.Content)
			if text != "" {
				msgs = append(msgs, message{
					ID:     fmt.Sprintf("sub-%d-user", step.StepIndex),
					Role:   "user",
					Text:   boundedUTF8(text, 32<<10),
					Turn:   turnID,
					Status: "completed",
				})
			}
		case "ERROR_MESSAGE":
			errText := strings.TrimSpace(step.Error)
			if errText == "" {
				errText = strings.TrimSpace(step.Content)
			}
			if errText != "" {
				msgs = append(msgs, message{
					ID:     fmt.Sprintf("sub-%d-error", step.StepIndex),
					Role:   "assistant",
					Text:   boundedUTF8(errText, 8<<10),
					Turn:   turnID,
					Status: "failed",
				})
			}
			lastTerminalError = true
		case "PLANNER_RESPONSE":
			lastTerminalError = false
			if think := strings.TrimSpace(step.Thinking); think != "" {
				msgs = append(msgs, message{
					ID:     fmt.Sprintf("sub-%d-think", step.StepIndex),
					Role:   "reasoning",
					Text:   boundedReasoningAppend("", think),
					Turn:   turnID,
					Status: "completed",
				})
			}
			var sentMessage string
			for j, tc := range step.ToolCalls {
				var resultStep *transcriptStep
				resultIdx := i + 1 + j
				if resultIdx < len(steps) && steps[resultIdx].Type == "GENERIC" {
					resultStep = &steps[resultIdx]
				}
				status := "inProgress"
				output := ""
				if resultStep != nil {
					status = mapStepStatus(resultStep.Status)
					output = stripStepHeader(resultStep.Content)
					if output == "" && resultStep.Error != "" {
						output = resultStep.Error
					}
				}
				// A later PLANNER_RESPONSE already consumed earlier tool results even if agy left GENERIC status RUNNING.
				if status == "inProgress" && ((resultStep != nil && resultIdx < lastPlannerIdx) || (resultStep == nil && i < lastPlannerIdx)) {
					status = "completed"
				}
				id := fmt.Sprintf("sub-%d-tool-%d", step.StepIndex, j)
				switch tc.Name {
				case "send_message":
					if body := unquoteArg(tc.Args["Message"]); body != "" {
						sentMessage = body
						msgs = append(msgs, message{
							ID:     id,
							Role:   "assistant",
							Text:   boundedUTF8(body, 64<<10),
							Turn:   turnID,
							Status: "completed",
						})
					}
				case "run_command":
					cmdLine := unquoteArg(tc.Args["CommandLine"])
					if cmdLine == "" {
						cmdLine = "run_command"
					}
					msgs = append(msgs, message{
						ID:      id,
						Role:    "command",
						Command: boundedUTF8(cmdLine, 4<<10),
						Text:    boundedUTF8(output, 16<<10),
						Turn:    turnID,
						Status:  status,
					})
				case "read_file", "list_dir", "find_by_name", "grep_search":
					p := unquoteArg(tc.Args["Path"])
					if p == "" {
						p = unquoteArg(tc.Args["DirectoryPath"])
					}
					if p == "" {
						p = unquoteArg(tc.Args["SearchDirectory"])
					}
					if p == "" {
						p = unquoteArg(tc.Args["SearchPath"])
					}
					q := unquoteArg(tc.Args["Query"])
					if q == "" {
						q = unquoteArg(tc.Args["Pattern"])
					}
					actionType := "read"
					switch tc.Name {
					case "list_dir", "find_by_name":
						actionType = "listFiles"
					case "grep_search":
						actionType = "search"
					}
					name := ""
					if p != "" {
						name = filepath.Base(p)
					}
					act := commandAction{Type: actionType, Name: name, Path: p, Query: q}
					item := &invocationItem{ID: id, Type: "commandExecution", Status: status, CommandActions: []commandAction{act}}
					msgs = append(msgs, message{
						ID:       id,
						Role:     "command",
						Turn:     turnID,
						Status:   status,
						Activity: item,
					})
				case "search_web", "read_url_content":
					q := unquoteArg(tc.Args["query"])
					u := unquoteArg(tc.Args["Url"])
					actType := "search"
					if tc.Name == "read_url_content" {
						actType = "openPage"
					}
					item := &invocationItem{
						ID:     id,
						Type:   "webSearch",
						Query:  q,
						Action: webAction{Type: actType, Query: q, URL: u},
						Status: status,
					}
					msgs = append(msgs, message{
						ID:       id,
						Role:     "web",
						Turn:     turnID,
						Status:   status,
						Activity: item,
					})
				case "edit_file", "write_file":
					p := unquoteArg(tc.Args["Path"])
					if p != "" {
						item := &invocationItem{
							ID:      id,
							Type:    "fileChange",
							Status:  status,
							Changes: []fileChange{{Path: p}},
						}
						msgs = append(msgs, message{
							ID:       id,
							Role:     "file_change",
							Turn:     turnID,
							Status:   status,
							Activity: item,
						})
					}
				default:
					summary := tc.Name
					if summary == "" {
						summary = "tool"
					}
					msgs = append(msgs, message{
						ID:      id,
						Role:    "command",
						Command: summary,
						Text:    boundedUTF8(output, 8<<10),
						Turn:    turnID,
						Status:  status,
					})
				}
			}
			if content := strings.TrimSpace(step.Content); content != "" && content != sentMessage {
				msgs = append(msgs, message{
					ID:     fmt.Sprintf("sub-%d-text", step.StepIndex),
					Role:   "assistant",
					Text:   boundedUTF8(content, 64<<10),
					Turn:   turnID,
					Status: "completed",
				})
			}
		}
	}

	if len(steps) == 0 {
		if parentReplied {
			return msgs, "completed", false, false
		}
		if parentActive || time.Since(modTime) < subagentStaleRunningAfter {
			return msgs, "running", true, false
		}
		return msgs, "unknown", false, false
	}
	last := steps[len(steps)-1]
	fresh := parentActive || time.Since(modTime) < subagentStaleRunningAfter
	trailingRunning := false
	if !(last.Type == "PLANNER_RESPONSE" && len(last.ToolCalls) == 0 && mapStepStatus(last.Status) != "inProgress") {
		tailStart := 0
		if lastPlannerIdx >= 0 {
			tailStart = lastPlannerIdx
		}
		for i := tailStart; i < len(steps); i++ {
			if mapStepStatus(steps[i].Status) == "inProgress" {
				trailingRunning = true
				break
			}
		}
		if !trailingRunning && lastPlannerIdx >= 0 {
			lp := steps[lastPlannerIdx]
			for j := range lp.ToolCalls {
				resultIdx := lastPlannerIdx + 1 + j
				if resultIdx >= len(steps) || steps[resultIdx].Type != "GENERIC" || mapStepStatus(steps[resultIdx].Status) == "inProgress" {
					trailingRunning = true
					break
				}
			}
		}
	}
	if !fresh {
		trailingRunning = false
	}
	if lastTerminalError {
		return msgs, "errored", false, false
	}
	if trailingRunning {
		return msgs, "running", true, false
	}
	if last.Type == "PLANNER_RESPONSE" && len(last.ToolCalls) == 0 && mapStepStatus(last.Status) != "inProgress" {
		return msgs, "completed", false, false
	}
	if last.Type == "SYSTEM_MESSAGE" && fresh {
		return msgs, "running", true, false
	}
	if parentReplied {
		return msgs, "completed", false, false
	}
	if fresh {
		return msgs, "running", true, false
	}
	return msgs, "unknown", false, false
}

func subagentEventItem(m message) map[string]any {
	switch m.Role {
	case "user":
		return map[string]any{
			"id":      m.ID,
			"type":    "userMessage",
			"content": []map[string]any{{"type": "text", "text": m.Text}},
		}
	case "reasoning":
		return map[string]any{
			"id":      m.ID,
			"type":    "reasoning",
			"summary": []string{m.Text},
		}
	case "assistant":
		return map[string]any{
			"id":   m.ID,
			"type": "agentMessage",
			"text": m.Text,
		}
	case "web":
		if m.Activity != nil {
			return map[string]any{
				"id":     m.ID,
				"type":   "webSearch",
				"query":  m.Activity.Query,
				"action": m.Activity.Action,
				"status": m.Status,
			}
		}
		return nil
	case "file_change":
		if m.Activity != nil {
			return map[string]any{
				"id":      m.ID,
				"type":    "fileChange",
				"status":  m.Status,
				"changes": m.Activity.Changes,
			}
		}
		return nil
	case "command":
		item := map[string]any{
			"id":               m.ID,
			"type":             "commandExecution",
			"command":          m.Command,
			"status":           m.Status,
			"aggregatedOutput": m.Text,
		}
		if m.Activity != nil && len(m.Activity.CommandActions) > 0 {
			item["commandActions"] = m.Activity.CommandActions
		}
		return item
	default:
		return nil
	}
}

type deferredSubagentMeta struct {
	Role       string   `json:"r,omitempty"`
	TurnID     string   `json:"t"`
	ToolCallID string   `json:"c"`
	Claimed    []string `json:"cl,omitempty"`
	AddedAt    int64    `json:"at"`
	Dispatched bool     `json:"d,omitempty"`
	Resolved   bool     `json:"res,omitempty"`
}

func isGenericSubagentRole(role string) bool {
	return role == "" || role == "Antigravity subagent"
}

func (r *Router) markDeferredResolvedLocked(c *chat, turnID, toolCallID string) {
	if c == nil || len(c.deferredSubagents) == 0 || turnID == "" || toolCallID == "" {
		return
	}
	key := deferredSubagentKey(turnID, toolCallID)
	raw, ok := c.deferredSubagents[key]
	if !ok {
		return
	}
	meta, ok := decodeDeferredSubagent(raw)
	if !ok || meta.Resolved {
		return
	}
	meta.Resolved = true
	c.deferredSubagents[key] = encodeDeferredSubagent(meta)
}

func (r *Router) otherDeferredAwaitingRoleLocked(c *chat, turnID, toolCallID, role string) bool {
	if c == nil || len(c.deferredSubagents) == 0 {
		return false
	}
	want := ""
	if strings.TrimSpace(role) != "" {
		want = cleanSingleLabel(role)
	}
	if isGenericSubagentRole(want) {
		return false
	}
	selfKey := deferredSubagentKey(turnID, toolCallID)
	now := time.Now()
	for k, raw := range c.deferredSubagents {
		if k == selfKey {
			continue
		}
		meta, ok := decodeDeferredSubagent(raw)
		if !ok || meta.Resolved || meta.AddedAt <= 0 || now.Sub(time.Unix(0, meta.AddedAt)) > maxDeferredSubagentAge {
			continue
		}
		if strings.TrimSpace(meta.Role) != "" && strings.EqualFold(cleanSingleLabel(meta.Role), want) {
			return true
		}
	}
	return false
}

func deferredSubagentKey(turnID, toolCallID string) string {
	return strconv.Itoa(len(turnID)) + ":" + turnID + ":" + toolCallID
}

func encodeDeferredSubagent(m deferredSubagentMeta) string {
	b, _ := json.Marshal(m)
	return string(b)
}

func decodeDeferredSubagent(raw string) (deferredSubagentMeta, bool) {
	var m deferredSubagentMeta
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return deferredSubagentMeta{}, false
	}
	return m, true
}

func snapshotClaimedSubagents(c *chat) map[string]bool {
	if len(c.claimedSubagents) == 0 {
		return nil
	}
	snap := make(map[string]bool, len(c.claimedSubagents))
	for native, ok := range c.claimedSubagents {
		if ok {
			snap[native] = true
		}
	}
	return snap
}

func claimedSlice(c *chat) []string {
	if len(c.claimedSubagents) == 0 {
		return nil
	}
	out := make([]string, 0, len(c.claimedSubagents))
	for native, ok := range c.claimedSubagents {
		if ok {
			out = append(out, native)
		}
	}
	return out
}

func claimedSet(natives []string) map[string]bool {
	if len(natives) == 0 {
		return nil
	}
	out := make(map[string]bool, len(natives))
	for _, native := range natives {
		out[native] = true
	}
	return out
}

func (r *Router) canHaveParentTranscriptLocked(parentNative string) bool {
	return validSubagentUUID(parentNative) && len(r.effectiveBrainDirsLocked()) > 0
}

func (r *Router) recordDeferredSubagentLocked(c *chat, turnID, toolCallID, role string, dispatched bool) {
	if c.deferredSubagents == nil {
		c.deferredSubagents = map[string]string{}
	}
	now := time.Now()
	for k, raw := range c.deferredSubagents {
		meta, ok := decodeDeferredSubagent(raw)
		if !ok || meta.AddedAt <= 0 || now.Sub(time.Unix(0, meta.AddedAt)) > maxDeferredSubagentAge {
			delete(c.deferredSubagents, k)
		}
	}
	key := deferredSubagentKey(turnID, toolCallID)
	if _, exists := c.deferredSubagents[key]; !exists {
		for len(c.deferredSubagents) >= maxDeferredSubagents {
			evictKey := ""
			evictDispatched := false
			var evictAt int64
			for k, raw := range c.deferredSubagents {
				meta, ok := decodeDeferredSubagent(raw)
				if !ok {
					evictKey = k
					break
				}
				better := evictKey == "" ||
					(meta.Dispatched && !evictDispatched) ||
					(meta.Dispatched == evictDispatched && (meta.AddedAt < evictAt || (meta.AddedAt == evictAt && k < evictKey)))
				if better {
					evictKey = k
					evictDispatched = meta.Dispatched
					evictAt = meta.AddedAt
				}
			}
			if evictKey == "" {
				break
			}
			delete(c.deferredSubagents, evictKey)
		}
	}
	c.deferredSubagents[key] = encodeDeferredSubagent(deferredSubagentMeta{
		Role:       role,
		TurnID:     turnID,
		ToolCallID: toolCallID,
		Claimed:    claimedSlice(c),
		AddedAt:    now.UnixNano(),
		Dispatched: dispatched,
	})
}

func (r *Router) finishDeferredSubagentsLocked(c *chat, turn, outcomeStatus string) {
	if len(c.deferredSubagents) == 0 {
		return
	}
	now := time.Now()
	flushPending := outcomeStatus == "interrupted" || outcomeStatus == "failed"
	terminalStatus := "unknown"
	if outcomeStatus == "interrupted" {
		terminalStatus = "interrupted"
	}
	for key, raw := range c.deferredSubagents {
		meta, ok := decodeDeferredSubagent(raw)
		if !ok {
			delete(c.deferredSubagents, key)
			continue
		}
		if flushPending && meta.TurnID == turn && !meta.Dispatched {
			delete(c.deferredSubagents, key)
			target := newInvocationTarget(meta.Role, meta.TurnID, meta.ToolCallID, len(c.messages))
			target.Status = terminalStatus
			c.emitInvocation(meta.TurnID, "completed", target)
			continue
		}
		if meta.AddedAt <= 0 || now.Sub(time.Unix(0, meta.AddedAt)) > maxDeferredSubagentAge {
			delete(c.deferredSubagents, key)
		}
	}
	if len(c.deferredSubagents) == 0 {
		c.deferredSubagents = nil
	}
}

func (r *Router) registerSubagentLocked(c *chat, sub discoveredSubagent, parentTurn string) subagentRef {
	if r.subagents == nil {
		r.subagents = map[string]subagentRef{}
	}
	subID := subagentPrefix + sub.Native
	ref := subagentRef{
		ID:           subID,
		Native:       sub.Native,
		ParentID:     c.ID,
		ParentNative: c.Native,
		ParentTurn:   parentTurn,
		Workspace:    c.Workspace,
		Role:         sub.Role,
		BrainDir:     sub.BrainDir,
	}
	if prev, ok := r.subagents[subID]; ok {
		if ref.Role == "" || ref.Role == "Antigravity subagent" {
			ref.Role = prev.Role
		}
		if ref.ParentTurn == "" {
			ref.ParentTurn = prev.ParentTurn
		}
		if ref.ToolCallID == "" {
			ref.ToolCallID = prev.ToolCallID
		}
	}
	r.subagents[subID] = ref
	if c.claimedSubagents == nil {
		c.claimedSubagents = map[string]bool{}
	}
	c.claimedSubagents[sub.Native] = true
	return ref
}

func (r *Router) updateInvocationLocked(c *chat, u acp.Update) {
	if c.loading {
		c.updateInvocation(u)
		return
	}
	if u.ToolCallID == "" {
		return
	}
	// Check deferred subagents keyed by (turnID, toolCallID) before gating on c.active so late
	// tool_call_update events arriving after finishLocked still resolve for their original turn.
	if u.TurnID != "" && len(c.deferredSubagents) > 0 {
		key := deferredSubagentKey(u.TurnID, u.ToolCallID)
		if raw, deferred := c.deferredSubagents[key]; deferred {
			meta, ok := decodeDeferredSubagent(raw)
			if !ok || meta.TurnID != u.TurnID {
				delete(c.deferredSubagents, key)
				return
			}
			if meta.Dispatched {
				return
			}
			status := invocationStatus(u.Status)
			roleUpdated := u.Role != "" && meta.Role == ""
			if roleUpdated {
				meta.Role = u.Role
			}
			if !invocationEnded(status) {
				if roleUpdated {
					c.deferredSubagents[key] = encodeDeferredSubagent(meta)
				}
				return
			}
			if r.closing || c.Deleted {
				return
			}
			meta.Dispatched = true
			if status != "invocationCompleted" {
				meta.Resolved = true
				c.deferredSubagents[key] = encodeDeferredSubagent(meta)
				target := newInvocationTarget(meta.Role, meta.TurnID, meta.ToolCallID, len(c.messages))
				target.Status = status
				c.emitInvocation(meta.TurnID, "completed", target)
				return
			}
			c.deferredSubagents[key] = encodeDeferredSubagent(meta)
			brainDirs := append([]string(nil), r.effectiveBrainDirsLocked()...)
			parentID, parentNative := c.ID, c.Native
			claimed := claimedSet(meta.Claimed)
			r.subagentWG.Add(1)
			go func() {
				defer r.subagentWG.Done()
				r.resolveLiveSubagent(brainDirs, parentID, parentNative, meta.TurnID, meta.ToolCallID, meta.Role, claimed)
			}()
			return
		}
	}
	if c.active == "" || c.active != u.TurnID {
		return
	}
	if u.Kind == "tool_call" && u.Subagent && r.canHaveParentTranscriptLocked(c.Native) {
		status := invocationStatus(u.Status)
		if !invocationEnded(status) {
			r.recordDeferredSubagentLocked(c, u.TurnID, u.ToolCallID, u.Role, false)
			return
		}
		if status != "invocationCompleted" {
			c.updateInvocation(u)
			return
		}
		if r.closing || c.Deleted {
			return
		}
		claimed := snapshotClaimedSubagents(c)
		r.recordDeferredSubagentLocked(c, u.TurnID, u.ToolCallID, u.Role, true)
		brainDirs := append([]string(nil), r.effectiveBrainDirsLocked()...)
		parentID, parentNative, turnID, toolCallID, role := c.ID, c.Native, u.TurnID, u.ToolCallID, u.Role
		r.subagentWG.Add(1)
		go func() {
			defer r.subagentWG.Done()
			r.resolveLiveSubagent(brainDirs, parentID, parentNative, turnID, toolCallID, role, claimed)
		}()
		return
	}
	c.updateInvocation(u)
}

func (r *Router) matchClaimedByReconcileLocked(c *chat, turnID, toolCallID, fallbackRole string, claimedAtAdd map[string]bool, allowGeneric bool) (subagentRef, bool) {
	wantRole := ""
	if strings.TrimSpace(fallbackRole) != "" {
		wantRole = cleanSingleLabel(fallbackRole)
	}
	var generic subagentRef
	hasGeneric := false
	for native, claimed := range c.claimedSubagents {
		if !claimed || claimedAtAdd[native] {
			continue
		}
		ref, ok := r.subagents[subagentPrefix+native]
		if !ok || ref.ToolCallID != "" {
			continue
		}
		if ref.ParentTurn != "" && ref.ParentTurn != turnID {
			continue
		}
		if wantRole != "" && strings.EqualFold(ref.Role, wantRole) {
			return ref, true
		}
		if allowGeneric && (isGenericSubagentRole(wantRole) || isGenericSubagentRole(ref.Role)) {
			if r.otherDeferredAwaitingRoleLocked(c, turnID, toolCallID, ref.Role) {
				continue
			}
			if !hasGeneric || ref.Native < generic.Native {
				generic = ref
				hasGeneric = true
			}
		}
	}
	return generic, hasGeneric
}

func chatActivityIsLiveLocked(c *chat, subID string) bool {
	for i := len(c.messages) - 1; i >= 0; i-- {
		act := c.messages[i].Activity
		if c.messages[i].Role != "agent_activity" || act == nil {
			continue
		}
		for _, tgt := range act.Targets {
			if tgt.ID == subID {
				return act.Live
			}
		}
	}
	return false
}

func (r *Router) bindClaimedByReconcileLocked(c *chat, ref subagentRef, turnID, toolCallID string) {
	ref.ToolCallID = toolCallID
	if ref.ParentTurn == "" {
		ref.ParentTurn = turnID
	}
	r.subagents[ref.ID] = ref
	if chatActivityIsLiveLocked(c, ref.ID) {
		r.ensureSubagentWatcherLocked(ref)
	}
}

func (r *Router) resolveLiveSubagent(brainDirs []string, parentID, parentNative, turnID, toolCallID, fallbackRole string, claimedAtAdd map[string]bool) {
	deadline := time.Now().Add(subagentResolveTimeout)
	poll := subagentResolveInitialPoll
	wantRole := ""
	if strings.TrimSpace(fallbackRole) != "" {
		wantRole = cleanSingleLabel(fallbackRole)
	}
	genericWant := isGenericSubagentRole(wantRole)
	for {
		if r.ctx.Err() != nil {
			return
		}
		// Avoid scanParentSubagentsCached here: child firstChildPrompt lookups are not part of the
		// parent transcript (path, size, modTime) cache key and could pin a stale FIFO role match.
		subs, _ := scanParentSubagents(brainDirs, parentNative)
		finalAttempt := time.Until(deadline) <= 0
		var matched *discoveredSubagent
		var ref subagentRef
		var parentActive bool
		r.mu.Lock()
		c := r.chats[parentID]
		if c == nil || c.Deleted || r.closing {
			r.mu.Unlock()
			return
		}
		firstUnclaimed := -1
		for i := range subs {
			if c.claimedSubagents[subs[i].Native] {
				continue
			}
			if wantRole != "" && strings.EqualFold(subs[i].Role, wantRole) {
				s := subs[i]
				matched = &s
				break
			}
			if (genericWant || finalAttempt) && firstUnclaimed < 0 &&
				!r.otherDeferredAwaitingRoleLocked(c, turnID, toolCallID, subs[i].Role) {
				firstUnclaimed = i
			}
		}
		if matched == nil && firstUnclaimed >= 0 {
			s := subs[firstUnclaimed]
			matched = &s
		}
		if matched == nil {
			if claimedRef, ok := r.matchClaimedByReconcileLocked(c, turnID, toolCallID, fallbackRole, claimedAtAdd, false); ok {
				r.bindClaimedByReconcileLocked(c, claimedRef, turnID, toolCallID)
				r.markDeferredResolvedLocked(c, turnID, toolCallID)
				r.mu.Unlock()
				return
			}
			r.mu.Unlock()
		} else {
			if isGenericSubagentRole(matched.Role) && fallbackRole != "" {
				matched.Role = cleanSingleLabel(fallbackRole)
			}
			ref = r.registerSubagentLocked(c, *matched, turnID)
			ref.ToolCallID = toolCallID
			r.subagents[ref.ID] = ref
			r.markDeferredResolvedLocked(c, turnID, toolCallID)
			parentActive = c.active != ""
			r.mu.Unlock()

			_, status, active := readSubagentTranscript(ref.BrainDir, ref.Native, matched.ParentReplied, parentActive)
			if status == "unknown" {
				status = "running"
				active = true
			}
			target := invocationTarget{ID: ref.ID, Label: ref.Role, Status: status}
			action := "started"
			if !active {
				action = "completed"
			}
			r.mu.Lock()
			if cur := r.chats[parentID]; cur != nil && !cur.Deleted && !r.closing {
				cur.emitInvocation(turnID, action, target)
				if active {
					r.ensureSubagentWatcherLocked(ref)
				}
			}
			r.mu.Unlock()
			return
		}

		if finalAttempt {
			break
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			// Run one final scan with finalAttempt=true once the resolve deadline expires.
			continue
		}
		wait := poll
		if wait > remaining {
			wait = remaining
		}
		poll *= 2
		if poll > subagentResolveMaxPoll {
			poll = subagentResolveMaxPoll
		}
		timer := time.NewTimer(wait)
		select {
		case <-r.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
	// Fallback: re-check reconcileParentSubagents claims before emitting legacy agy-call visibility.
	r.mu.Lock()
	if cur := r.chats[parentID]; cur != nil && !cur.Deleted && !r.closing {
		if claimedRef, ok := r.matchClaimedByReconcileLocked(cur, turnID, toolCallID, fallbackRole, claimedAtAdd, true); ok {
			r.bindClaimedByReconcileLocked(cur, claimedRef, turnID, toolCallID)
			r.markDeferredResolvedLocked(cur, turnID, toolCallID)
			r.mu.Unlock()
			return
		}
		r.markDeferredResolvedLocked(cur, turnID, toolCallID)
		target := newInvocationTarget(fallbackRole, turnID, toolCallID, len(cur.messages))
		target.Status = "invocationCompleted"
		cur.emitInvocation(turnID, "completed", target)
	}
	r.mu.Unlock()
}

type reconciledSubagentState struct {
	sub    discoveredSubagent
	status string
	active bool
}

func (r *Router) reconcileParentSubagents(c *chat) {
	r.mu.Lock()
	if c == nil || c.Deleted || r.closing {
		r.mu.Unlock()
		return
	}
	brainDirs := append([]string(nil), r.effectiveBrainDirsLocked()...)
	parentNative := c.Native
	parentTurn := c.active
	parentActive := parentTurn != ""
	r.mu.Unlock()

	subs, _, steps := scanParentTranscript(brainDirs, parentNative)
	if len(steps) > 0 {
		if timings := extractTranscriptTurnTimings(steps); len(timings) > 0 {
			r.mu.Lock()
			if c != nil && !c.Deleted && !r.closing {
				hydrateChatTurnTimingsLocked(c, timings)
			}
			r.mu.Unlock()
		}
	}
	if len(subs) == 0 {
		return
	}
	states := make([]reconciledSubagentState, 0, len(subs))
	for _, s := range subs {
		_, st, act, missing := readSubagentTranscriptState(s.BrainDir, s.Native, s.ParentReplied, parentActive)
		if missing && !s.ParentReplied && parentActive {
			st = "running"
			act = true
		} else if st == "unknown" && s.ParentReplied {
			st = "completed"
		}
		states = append(states, reconciledSubagentState{sub: s, status: st, active: act})
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.applyReconciledSubagentsLocked(c, parentTurn, states)
}

func (r *Router) applyReconciledSubagentsLocked(c *chat, parentTurn string, states []reconciledSubagentState) {
	if c.Deleted || r.closing {
		return
	}
	tagTurn := ""
	if c.active == parentTurn {
		tagTurn = parentTurn
	}
	alreadyPresent := map[string]int{}
	legacyIndices := []int{}
	for i := range c.messages {
		m := &c.messages[i]
		if m.Role != "agent_activity" || m.Activity == nil || len(m.Activity.Targets) == 0 {
			continue
		}
		tid := m.Activity.Targets[0].ID
		if strings.HasPrefix(tid, subagentPrefix) {
			alreadyPresent[strings.TrimPrefix(tid, subagentPrefix)] = i
		} else if strings.HasPrefix(tid, "agy-call:") {
			legacyIndices = append(legacyIndices, i)
		}
	}

	usedLegacy := map[int]bool{}
	for _, st := range states {
		ref := r.registerSubagentLocked(c, st.sub, tagTurn)
		if idx, ok := alreadyPresent[st.sub.Native]; ok {
			item := c.messages[idx].Activity
			item.Targets[0].Label = ref.Role
			item.Targets[0].Status = st.status
			item.Targets[0].Openable = true
			item.Live = st.active
			if st.active {
				item.Action = "started"
			} else {
				item.Action = "completed"
			}
			if !st.active && strings.Contains(c.messages[idx].ID, ":summary:") {
				item.ID = ref.ID + ":summary:" + st.status
			} else {
				item.ID = ref.ID + ":" + st.status
			}
			c.messages[idx].ID = item.ID
			if st.active {
				r.ensureSubagentWatcherLocked(ref)
			}
			continue
		}
		// Match an existing legacy agy-call placeholder by role first, then first unused slot.
		matchedIdx := -1
		for _, li := range legacyIndices {
			if usedLegacy[li] {
				continue
			}
			if strings.EqualFold(c.messages[li].Activity.Targets[0].Label, ref.Role) {
				matchedIdx = li
				break
			}
		}
		if matchedIdx < 0 {
			for _, li := range legacyIndices {
				if !usedLegacy[li] {
					matchedIdx = li
					break
				}
			}
		}
		if matchedIdx >= 0 {
			usedLegacy[matchedIdx] = true
			item := c.messages[matchedIdx].Activity
			item.Targets[0].ID = ref.ID
			item.Targets[0].Label = ref.Role
			item.Targets[0].Status = st.status
			item.Targets[0].Openable = true
			item.Live = st.active
			if st.active {
				item.Action = "started"
			} else {
				item.Action = "completed"
			}
			item.ID = ref.ID + ":" + st.status
			c.messages[matchedIdx].ID = item.ID
		} else {
			action := "completed"
			if st.active {
				action = "started"
			}
			id := ref.ID + ":" + st.status
			if !st.active && tagTurn == "" {
				id = ref.ID + ":summary:" + st.status
			}
			item := invocationItem{
				ID:      id,
				Type:    "agentActivity",
				Action:  action,
				Targets: []invocationTarget{{ID: ref.ID, Label: ref.Role, Status: st.status, Openable: true}},
				Live:    st.active,
			}
			c.messages = append(c.messages, message{ID: id, Role: "agent_activity", Turn: tagTurn, Activity: &item})
		}
		if st.active {
			r.ensureSubagentWatcherLocked(ref)
		}
	}
}

const maxCarriedSubagentSummaries = 64

func cloneMessage(src message) message {
	out := src
	if src.ExitCode != nil {
		v := *src.ExitCode
		out.ExitCode = &v
	}
	if src.StartedAtMs != nil {
		v := *src.StartedAtMs
		out.StartedAtMs = &v
	}
	if src.ElapsedMs != nil {
		v := *src.ElapsedMs
		out.ElapsedMs = &v
	}
	if src.DurationMs != nil {
		v := *src.DurationMs
		out.DurationMs = &v
	}
	if src.Notice != nil {
		n := *src.Notice
		out.Notice = &n
	}
	if src.TurnSummary != nil {
		ts := *src.TurnSummary
		out.TurnSummary = &ts
	}
	if len(src.Attachments) > 0 {
		out.Attachments = append([]attachment(nil), src.Attachments...)
	}
	if src.Activity != nil {
		itemCopy := *src.Activity
		if len(src.Activity.Targets) > 0 {
			itemCopy.Targets = append([]invocationTarget(nil), src.Activity.Targets...)
		}
		if len(src.Activity.Changes) > 0 {
			itemCopy.Changes = append([]fileChange(nil), src.Activity.Changes...)
		}
		if len(src.Activity.CommandActions) > 0 {
			itemCopy.CommandActions = append([]commandAction(nil), src.Activity.CommandActions...)
		}
		out.Activity = &itemCopy
	}
	return out
}

func cloneMessages(src []message) []message {
	if len(src) == 0 {
		return []message{}
	}
	out := make([]message, len(src))
	for i, m := range src {
		out[i] = cloneMessage(m)
	}
	return out
}

// carryOlderAgentActivities preserves older subagent entries on the newest paginated
// threads/read slice so the Agents monitor button stays visible after 50+ newer messages.
func carryOlderAgentActivities(older, page []message) []message {
	inPage := map[string]bool{}
	for _, m := range page {
		if m.Role != "agent_activity" || m.Activity == nil {
			continue
		}
		for _, t := range m.Activity.Targets {
			if t.ID != "" {
				inPage[t.ID] = true
			}
		}
	}
	var order []string
	latest := map[string]message{}
	for _, m := range older {
		if m.Role != "agent_activity" || m.Activity == nil || len(m.Activity.Targets) == 0 {
			continue
		}
		tid := m.Activity.Targets[0].ID
		if tid == "" || inPage[tid] {
			continue
		}
		if _, seen := latest[tid]; seen {
			for i, existing := range order {
				if existing == tid {
					order = append(order[:i], order[i+1:]...)
					break
				}
			}
		}
		order = append(order, tid)
		latest[tid] = m
	}
	if len(order) == 0 {
		return page
	}
	if len(order) > maxCarriedSubagentSummaries {
		var liveIDs, idleIDs []string
		for _, tid := range order {
			if act := latest[tid].Activity; act != nil && act.Live {
				liveIDs = append(liveIDs, tid)
			} else {
				idleIDs = append(idleIDs, tid)
			}
		}
		if len(liveIDs) >= maxCarriedSubagentSummaries {
			order = liveIDs[len(liveIDs)-maxCarriedSubagentSummaries:]
		} else {
			keepIdle := maxCarriedSubagentSummaries - len(liveIDs)
			if len(idleIDs) > keepIdle {
				idleIDs = idleIDs[len(idleIDs)-keepIdle:]
			}
			keep := make(map[string]bool, len(liveIDs)+len(idleIDs))
			for _, tid := range liveIDs {
				keep[tid] = true
			}
			for _, tid := range idleIDs {
				keep[tid] = true
			}
			filtered := make([]string, 0, len(keep))
			for _, tid := range order {
				if keep[tid] {
					filtered = append(filtered, tid)
				}
			}
			order = filtered
		}
	}
	out := make([]message, len(page), len(page)+len(order))
	copy(out, page)
	for _, tid := range order {
		msgCopy := cloneMessage(latest[tid])
		status := ""
		if msgCopy.Activity != nil && len(msgCopy.Activity.Targets) > 0 {
			status = msgCopy.Activity.Targets[0].Status
		}
		summaryID := tid + ":summary:" + status
		msgCopy.ID = summaryID
		if msgCopy.Activity != nil {
			msgCopy.Activity.ID = summaryID
		}
		out = append(out, msgCopy)
	}
	return out
}

func (r *Router) ensureSubagentWatcherLocked(ref subagentRef) {
	if r.closing {
		return
	}
	if r.subagentWatching == nil {
		r.subagentWatching = map[string]bool{}
	}
	if r.subagentWatching[ref.ID] {
		return
	}
	r.subagentWatching[ref.ID] = true
	poll := r.effectiveSubagentPollLocked()
	r.subagentWG.Add(1)
	go func() {
		defer r.subagentWG.Done()
		defer func() {
			r.mu.Lock()
			delete(r.subagentWatching, ref.ID)
			r.mu.Unlock()
		}()
		r.watchSubagent(ref, poll)
	}()
}

func (r *Router) watchSubagent(ref subagentRef, poll time.Duration) {
	startedAt := time.Now()
	everObservedTranscript := false
	deadline := startedAt.Add(maxSubagentWatchDuration)
	emitted := map[string]string{}
	startedTurn := false
	ticker := time.NewTicker(poll)
	defer ticker.Stop()

	for {
		r.mu.Lock()
		c := r.chats[ref.ParentID]
		if c == nil || c.Deleted || r.closing {
			r.mu.Unlock()
			return
		}
		emit := c.emit
		parentActive := c.active != ""
		parentTurn := ref.ParentTurn
		if parentTurn == "" {
			parentTurn = c.active
		}
		if parentTurn == "" {
			parentTurn = "subagent"
		}
		brainDirs := append([]string(nil), r.effectiveBrainDirsLocked()...)
		startupGrace := r.effectiveSubagentStartupGraceLocked()
		r.mu.Unlock()

		parentReplied := false
		if subs, _, _ := r.scanParentSubagentsCached(brainDirs, ref.ParentNative); len(subs) > 0 {
			for _, s := range subs {
				if s.Native == ref.Native {
					parentReplied = s.ParentReplied
					break
				}
			}
		}

		msgs, status, active, missing := readSubagentTranscriptState(ref.BrainDir, ref.Native, parentReplied, parentActive)
		if !missing {
			everObservedTranscript = true
		}
		if !active && !parentReplied && status == "unknown" && (missing || len(msgs) == 0) && !everObservedTranscript && time.Since(startedAt) < startupGrace {
			if time.Now().After(deadline) {
				return
			}
			select {
			case <-r.ctx.Done():
				return
			case <-ticker.C:
			}
			continue
		}
		if emit != nil {
			if active && !startedTurn {
				startedTurn = true
				emitEvent(emit, "turn/started", map[string]any{
					"threadId": ref.ID,
					"turn":     map[string]any{"id": "subagent", "status": "inProgress"},
				})
			}
			for _, m := range msgs {
				sig := m.Status + "\x00" + m.Text + "\x00" + m.Command
				if prev, ok := emitted[m.ID]; ok && prev == sig {
					continue
				}
				emitted[m.ID] = sig
				if item := subagentEventItem(m); item != nil {
					ev := "item/completed"
					if m.Status == "inProgress" {
						ev = "item/started"
					}
					emitEvent(emit, ev, map[string]any{
						"threadId": ref.ID,
						"turnId":   "subagent",
						"item":     item,
					})
				}
			}
		}

		if !active {
			finalStatus := status
			switch {
			case parentReplied && status != "errored" && status != "interrupted":
				finalStatus = "completed"
			case status == "unknown" && !everObservedTranscript:
				finalStatus = "unknown"
			case status == "running":
				finalStatus = "completed"
			}
			turnStatus := "completed"
			switch finalStatus {
			case "errored":
				turnStatus = "failed"
			case "interrupted", "unknown":
				turnStatus = finalStatus
			}
			r.mu.Lock()
			cur := r.chats[ref.ParentID]
			if cur != nil && !cur.Deleted && !r.closing {
				emit = cur.emit
				cur.emitInvocation(parentTurn, "completed", invocationTarget{
					ID:     ref.ID,
					Label:  ref.Role,
					Status: finalStatus,
				})
			}
			r.mu.Unlock()
			if emit != nil {
				emitEvent(emit, "turn/completed", map[string]any{
					"threadId": ref.ID,
					"turn":     map[string]any{"id": "subagent", "status": turnStatus},
				})
			}
			return
		}

		if time.Now().After(deadline) {
			return
		}
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *Router) handleSubagentRead(id string, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	str := func(key string) string {
		var v string
		_ = json.Unmarshal(p[key], &v)
		return v
	}
	r.mu.Lock()
	ref, ok := r.subagents[id]
	var parent *chat
	if ok {
		parent = r.chats[ref.ParentID]
	}
	if !ok || parent == nil || parent.Deleted {
		r.mu.Unlock()
		return nil, true, errors.New("Antigravity subagent not found")
	}
	if emit != nil {
		parent.emit = emit
	}
	parentActive := parent.active != ""
	brainDirs := append([]string(nil), r.effectiveBrainDirsLocked()...)
	r.mu.Unlock()

	workspace := r.workspace
	if _, hasWS := p["workspace"]; hasWS {
		workspace = str("workspace")
	}
	workspace, err := canonical(workspace)
	if err != nil {
		return nil, true, err
	}
	if workspace != ref.Workspace {
		return nil, true, errors.New("thread outside workspace")
	}

	include := false
	if raw, has := p["include_turns"]; has && (string(raw) == "null" || json.Unmarshal(raw, &include) != nil) {
		return nil, true, errors.New("include_turns must be boolean")
	}
	subThread := map[string]any{
		"id":            ref.ID,
		"cwd":           ref.Workspace,
		"agent":         "antigravity",
		"modelProvider": "antigravity",
		"name":          ref.Role,
		"status":        map[string]any{"type": "idle"},
	}
	if !include {
		return map[string]any{"thread": subThread}, true, nil
	}

	limit := 0
	if raw, has := p["limit"]; has {
		if json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > 50 {
			return nil, true, errors.New("history limit must be 1..50")
		}
	} else if _, hasCursor := p["cursor"]; hasCursor {
		return nil, true, errors.New("history cursor requires limit")
	}

	parentReplied := false
	if subs, _ := scanParentSubagents(brainDirs, ref.ParentNative); len(subs) > 0 {
		for _, s := range subs {
			if s.Native == ref.Native {
				parentReplied = s.ParentReplied
				break
			}
		}
	}
	rawMsgs, _, active := readSubagentTranscript(ref.BrainDir, ref.Native, parentReplied, parentActive)
	msgs := make([]message, len(rawMsgs))
	copy(msgs, rawMsgs)
	if active {
		subThread["status"] = map[string]any{"type": "active"}
		r.mu.Lock()
		if curParent := r.chats[ref.ParentID]; curParent != nil && !curParent.Deleted && !r.closing {
			latestStatus := ""
			for i := len(curParent.messages) - 1; i >= 0; i-- {
				act := curParent.messages[i].Activity
				if curParent.messages[i].Role != "agent_activity" || act == nil {
					continue
				}
				foundTarget := false
				for _, tgt := range act.Targets {
					if tgt.ID == ref.ID {
						latestStatus = tgt.Status
						foundTarget = true
						break
					}
				}
				if foundTarget {
					break
				}
			}
			if latestStatus != "running" && latestStatus != "pendingInit" {
				parentTurn := ref.ParentTurn
				if parentTurn == "" {
					parentTurn = curParent.active
				}
				if parentTurn == "" {
					parentTurn = "subagent"
				}
				curParent.emitInvocation(parentTurn, "started", invocationTarget{
					ID:       ref.ID,
					Label:    ref.Role,
					Status:   "running",
					Openable: true,
				})
			}
		}
		r.ensureSubagentWatcherLocked(ref)
		r.mu.Unlock()
	}

	end := len(msgs)
	if cursor := str("cursor"); cursor != "" {
		n, e := strconv.Atoi(cursor)
		if e != nil || n < 0 || n > end {
			return nil, true, errors.New("invalid history cursor")
		}
		end = n
	}
	start := 0
	if limit > 0 && end > limit {
		start = end - limit
	}
	activeTurnID := ""
	if active {
		activeTurnID = "subagent"
	}
	result := map[string]any{
		"thread":   subThread,
		"messages": msgs[start:end],
	}
	subPhase := execution.PhaseIdle
	if active {
		subPhase = execution.PhaseWorking
	}
	execution.AnnotateReadResult(result, active, activeTurnID, nil, subPhase)
	if limit > 0 {
		b, _ := json.Marshal(msgs)
		sum := sha256.Sum256(b)
		result["history_revision"] = fmt.Sprintf("%x", sum)
		result["next_cursor"] = nil
		if start > 0 {
			result["next_cursor"] = strconv.Itoa(start)
		}
	}
	return result, true, nil
}
