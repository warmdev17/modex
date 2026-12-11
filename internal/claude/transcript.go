package claude

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/diagnostic"
)

const (
	maxScanProjectDirs  = 200
	maxScanSessionFiles = 2000
	maxJSONLFileSize    = 64 << 20
	maxJSONLLineSize    = 2 << 20
)

type message struct {
	ID          string                 `json:"id"`
	Role        string                 `json:"role"`
	Text        string                 `json:"text"`
	Command     string                 `json:"command,omitempty"`
	ExitCode    *int                   `json:"exit_code,omitempty"`
	Turn        string                 `json:"turn_id,omitempty"`
	Status      string                 `json:"status,omitempty"`
	StartedAtMs *int64                 `json:"started_at_ms,omitempty"`
	ElapsedMs   *int64                 `json:"elapsed_ms,omitempty"`
	DurationMs  *int64                 `json:"duration_ms,omitempty"`
	Notice      *diagnostic.TurnNotice `json:"turn_notice,omitempty"`
	Changes      []fileChange     `json:"changes,omitempty"`
	Query        string           `json:"query,omitempty"`
	Attachments  []attachmentMeta `json:"attachments,omitempty"`
	ActivityItem map[string]any   `json:"activity_item,omitempty"`
}

type promptAnchor struct {
	ID      string `json:"id"`
	Preview string `json:"preview"`
	Cursor  string `json:"cursor"`
}

type sessionMeta struct {
	SessionID      string
	Path           string
	Workspace      string
	Title          string
	Model          string
	Effort         string
	PermissionMode string
	CreatedAt      int64
	UpdatedAt      int64
	Size           int64
	ModTime        time.Time
	TokenUsage     *tokenUsagePayload
}

type jsonlLine struct {
	Type           string          `json:"type"`
	Subtype        string          `json:"subtype"`
	UUID           string          `json:"uuid"`
	ParentUUID     string          `json:"parentUuid"`
	SessionID      string          `json:"sessionId"`
	CWD            string          `json:"cwd"`
	Timestamp      string          `json:"timestamp"`
	IsMeta               bool            `json:"isMeta"`
	IsSidechain          bool            `json:"isSidechain"`
	ParentToolUseID      string          `json:"parent_tool_use_id"`
	ParentToolUseIDCamel string          `json:"parentToolUseID"`
	RequestedModel       string          `json:"requestedModel"`
	Effort         string          `json:"effort"`
	PermissionMode string          `json:"permissionMode"`
	CustomTitle          string          `json:"customTitle"`
	DurationMs           int64           `json:"durationMs"`
	ToolUseResult        json.RawMessage `json:"toolUseResult"`
	ToolUseResultSnake   json.RawMessage `json:"tool_use_result"`
	Message              json.RawMessage `json:"message"`
	ModelUsage     map[string]struct {
		ContextWindow int64 `json:"contextWindow"`
	} `json:"modelUsage"`
}

type jsonlMessageBody struct {
	ID      string          `json:"id"`
	Role    string          `json:"role"`
	Model   string          `json:"model"`
	Content json.RawMessage `json:"content"`
	Usage   *usageStats     `json:"usage"`
}

type jsonlContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

func encodeProjectSlug(workspace string) string {
	cleaned := filepath.Clean(workspace)
	var b strings.Builder
	for _, r := range cleaned {
		switch r {
		case '/', '\\', '.':
			b.WriteByte('-')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func parseRFC3339Unix(ts string) (sec int64, ms int64) {
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return 0, 0
	}
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		return t.Unix(), t.UnixMilli()
	}
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		return t.Unix(), t.UnixMilli()
	}
	return 0, 0
}

func extractUserMessageText(rawContent json.RawMessage) (text string, hasImage bool, toolResults []jsonlContentBlock) {
	if len(rawContent) == 0 {
		return "", false, nil
	}
	var s string
	if json.Unmarshal(rawContent, &s) == nil {
		return cleanUserDisplayText(s), false, nil
	}
	var blocks []jsonlContentBlock
	if json.Unmarshal(rawContent, &blocks) != nil {
		return "", false, nil
	}
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if t := cleanUserDisplayText(b.Text); t != "" {
				parts = append(parts, t)
			}
		case "image":
			hasImage = true
		case "tool_result":
			toolResults = append(toolResults, b)
		}
	}
	return strings.Join(parts, "\n\n"), hasImage, toolResults
}

func cleanUserDisplayText(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	// Strip Claude Code synthetic internal command/caveat/task-notification wrappers.
	if strings.HasPrefix(trimmed, "<local-command-caveat>") ||
		strings.HasPrefix(trimmed, "<local-command-stdout>") ||
		(strings.HasPrefix(trimmed, "<task-notification>") && strings.HasSuffix(trimmed, "</task-notification>")) {
		return ""
	}
	if strings.HasPrefix(trimmed, "<command-name>") {
		// Extract "/cmd args" cleanly when Claude recorded a slash command.
		name := extractXMLTag(trimmed, "command-name")
		args := extractXMLTag(trimmed, "command-args")
		if name != "" {
			if args != "" {
				return strings.TrimSpace(name + " " + args)
			}
			return strings.TrimSpace(name)
		}
	}
	return strings.ReplaceAll(s, "\x00", "")
}

func extractXMLTag(s, tag string) string {
	open := "<" + tag + ">"
	close := "</" + tag + ">"
	i := strings.Index(s, open)
	if i < 0 {
		return ""
	}
	rest := s[i+len(open):]
	j := strings.Index(rest, close)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:j])
}

func titleFromPrompt(text string) string {
	line := strings.TrimSpace(text)
	if idx := strings.IndexAny(line, "\r\n"); idx >= 0 {
		line = strings.TrimSpace(line[:idx])
	}
	return truncateUTF8(line, 120, "")
}

// scanProjectsDir inspects <projectsDir>/*/*.jsonl using incremental (path,size,mtime)
// caching and bounded directory/file caps.
func scanProjectsDir(projectsDir string, prev map[string]sessionMeta) map[string]sessionMeta {
	out := make(map[string]sessionMeta)
	if projectsDir == "" {
		return out
	}
	dirs, err := os.ReadDir(projectsDir)
	if err != nil {
		return out
	}
	scannedDirs := 0
	scannedFiles := 0
	for _, de := range dirs {
		if scannedDirs >= maxScanProjectDirs || scannedFiles >= maxScanSessionFiles {
			break
		}
		if !de.IsDir() || de.Type()&os.ModeSymlink != 0 {
			continue
		}
		scannedDirs++
		subPath := filepath.Join(projectsDir, de.Name())
		files, err := os.ReadDir(subPath)
		if err != nil {
			continue
		}
		for _, fe := range files {
			if scannedFiles >= maxScanSessionFiles {
				break
			}
			if fe.IsDir() || fe.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := fe.Name()
			if !strings.HasSuffix(name, ".jsonl") {
				continue
			}
			sessionID := strings.TrimSuffix(name, ".jsonl")
			if !validUUID(sessionID) {
				continue
			}
			scannedFiles++
			fullPath := filepath.Join(subPath, name)
			info, err := os.Lstat(fullPath)
			if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxJSONLFileSize {
				continue
			}
			if prev != nil {
				if cached, ok := prev[sessionID]; ok && cached.Path == fullPath && cached.Size == info.Size() && cached.ModTime.Equal(info.ModTime()) {
					out[sessionID] = cached
					continue
				}
			}
			meta, ok := readSessionMeta(fullPath, sessionID, info)
			if !ok {
				continue
			}
			out[sessionID] = meta
		}
	}
	return out
}

func validTranscriptModel(m string) bool {
	m = strings.TrimSpace(m)
	return m != "" && m != "<synthetic>" && !strings.HasPrefix(m, "<") && validModelID(m)
}

// safeCandidateJSONL returns the path to <projectsDir>/<slug>/<sid>.jsonl only
// when both the slug directory and the session file exist without symlinks.
func safeCandidateJSONL(projectsDir, ws, sid string) string {
	if projectsDir == "" || ws == "" || !validUUID(sid) {
		return ""
	}
	slugDir := filepath.Join(projectsDir, encodeProjectSlug(ws))
	dirInfo, err := os.Lstat(slugDir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return ""
	}
	candidate := filepath.Join(slugDir, sid+".jsonl")
	fileInfo, err := os.Lstat(candidate)
	if err != nil || !fileInfo.Mode().IsRegular() || fileInfo.Mode()&os.ModeSymlink != 0 {
		return ""
	}
	return candidate
}

func readSessionMeta(path, sessionID string, info os.FileInfo) (sessionMeta, bool) {
	f, err := openRegularNoFollow(path)
	if err != nil {
		return sessionMeta{}, false
	}
	defer f.Close()
	meta := sessionMeta{
		SessionID: sessionID,
		Path:      path,
		Size:      info.Size(),
		ModTime:   info.ModTime(),
		UpdatedAt: info.ModTime().Unix(),
	}
	reader := bufio.NewReaderSize(f, 64*1024)
	var (
		lastUsageStats  usageStats
		totalUsageStats usageStats
		contextWindow   int64
	)
	for {
		line, rerr := readBoundedLine(reader, maxJSONLLineSize)
		if len(line) > 0 {
			var rec jsonlLine
			if json.Unmarshal(line, &rec) == nil {
				if rec.IsSidechain {
					goto nextLine
				}
				if meta.Workspace == "" && rec.CWD != "" {
					if ws, err := canonicalPath(rec.CWD); err == nil {
						meta.Workspace = ws
					} else {
						meta.Workspace = filepath.Clean(rec.CWD)
					}
				}
				if sec, _ := parseRFC3339Unix(rec.Timestamp); sec > 0 {
					if meta.CreatedAt == 0 || sec < meta.CreatedAt {
						meta.CreatedAt = sec
					}
					if sec > meta.UpdatedAt {
						meta.UpdatedAt = sec
					}
				}
				switch rec.Type {
				case "custom-title":
					if t := strings.TrimSpace(rec.CustomTitle); t != "" {
						meta.Title = cleanText(t, 160)
					}
				case "permission-mode":
					if rec.PermissionMode != "" {
						meta.PermissionMode = rec.PermissionMode
					}
				case "user":
					if !rec.IsMeta && meta.Title == "" && len(rec.Message) > 0 {
						var body jsonlMessageBody
						if json.Unmarshal(rec.Message, &body) == nil {
							text, _, _ := extractUserMessageText(body.Content)
							if title := titleFromPrompt(text); title != "" {
								meta.Title = title
							}
						}
					}
				case "assistant":
					if validTranscriptModel(rec.RequestedModel) {
						meta.Model = strings.TrimSpace(rec.RequestedModel)
					}
					if rec.Effort != "" && validEffort(rec.Effort) {
						meta.Effort = rec.Effort
					}
					if len(rec.Message) > 0 {
						var body jsonlMessageBody
						if json.Unmarshal(rec.Message, &body) == nil {
							if meta.Model == "" && validTranscriptModel(body.Model) {
								meta.Model = strings.TrimSpace(body.Model)
							}
							if body.Usage != nil {
								if body.Usage.contextTokens() > 0 {
									lastUsageStats = *body.Usage
								}
								totalUsageStats = addUsageStats(totalUsageStats, *body.Usage)
							}
						}
					}
				case "cost-state":
					for _, mu := range rec.ModelUsage {
						if mu.ContextWindow > contextWindow {
							contextWindow = mu.ContextWindow
						}
					}
				}
			}
		}
	nextLine:
		if rerr != nil {
			break
		}
	}
	if meta.Workspace == "" {
		return sessionMeta{}, false
	}
	if meta.CreatedAt == 0 {
		meta.CreatedAt = meta.UpdatedAt
	}
	if contextWindow == 0 && meta.Model != "" {
		contextWindow = defaultContextWindow(meta.Model)
	}
	if lastUsageStats.contextTokens() > 0 || totalUsageStats.totalTokens() > 0 {
		tu := &tokenUsagePayload{
			Last:               breakdownLastFromUsageStats(lastUsageStats),
			Total:              breakdownTotalFromUsageStats(totalUsageStats),
			ModelContextWindow: contextWindow,
		}
		meta.TokenUsage = tu
	}
	return meta, true
}

// projectSessionJSONL parses a Claude Code .jsonl transcript into ordered Modex
// messages, preserving tool outputs, synthetic diffs, reasoning, working times,
// and latest token usage.
func projectSessionJSONL(path, workspace string) ([]message, *tokenUsagePayload, string, string, string, error) {
	sid := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	msgs, _, usage, model, effort, permMode, err := projectSessionWithSubagents(path, workspace, sid)
	return msgs, usage, model, effort, permMode, err
}

func projectSessionWithSubagents(path, workspace, sessionID string) ([]message, map[string]*subagentState, *tokenUsagePayload, string, string, string, error) {
	f, err := openRegularNoFollow(path)
	if err != nil {
		return nil, nil, nil, "", "", "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxJSONLFileSize {
		return nil, nil, nil, "", "", "", errors.New("Claude session transcript unavailable or too large")
	}

	var (
		msgs             []message
		toolIndex        = map[string]int{} // tool_use_id -> index in msgs
		subs             = map[string]*subagentState{}
		agentIDToToolUse = map[string]string{}
		aliasToToolUse   = map[string]string{}
		lastUserIdx      = -1
		turnSeq         = 0
		currentTurn     = ""
		lastUsageStats  usageStats
		totalUsageStats usageStats
		contextWindow   int64
		lastModel       string
		lastEffort    string
		lastPermMode  string
	)
	ensureHistSub := func(toolUseID string) *subagentState {
		if sub, ok := subs[toolUseID]; ok {
			return sub
		}
		if len(subs) >= maxSubagentsPerChat {
			return nil
		}
		subID := makeSubagentID(sessionID, toolUseID)
		if subID == "" {
			return nil
		}
		sub := &subagentState{
			id:            subID,
			parentID:      prefix + sessionID,
			toolUseID:     toolUseID,
			label:         "Claude subagent",
			status:        "completed",
			toolMsgIdx:    make(map[string]int),
			streamedTools: make(map[string]bool),
		}
		subs[toolUseID] = sub
		return sub
	}

	reader := bufio.NewReaderSize(f, 64*1024)
	msgIdx := 0
	for {
		line, rerr := readBoundedLine(reader, maxJSONLLineSize)
		if len(line) > 0 {
			var rec jsonlLine
			if json.Unmarshal(line, &rec) == nil {
				parentTool := strings.TrimSpace(rec.ParentToolUseID)
				if parentTool == "" {
					parentTool = strings.TrimSpace(rec.ParentToolUseIDCamel)
				}
				if parentTool != "" {
					if mapped := aliasToToolUse[parentTool]; mapped != "" {
						parentTool = mapped
					}
					sub := ensureHistSub(parentTool)
					if sub != nil && len(sub.messages) < maxSubagentTranscriptMsg {
						switch rec.Type {
						case "assistant":
							var body jsonlMessageBody
							var blocks []jsonlContentBlock
							if json.Unmarshal(rec.Message, &body) == nil && json.Unmarshal(body.Content, &blocks) == nil {
								baseID := rec.UUID
								if baseID == "" {
									baseID = fmt.Sprintf("sa-%d", msgIdx)
								}
								msgIdx++
								for bi, b := range blocks {
									if len(sub.messages) >= maxSubagentTranscriptMsg {
										break
									}
									bid := fmt.Sprintf("%s:%d", baseID, bi)
									switch b.Type {
									case "thinking":
										if t := strings.TrimSpace(b.Thinking); t != "" {
											sub.messages = append(sub.messages, message{ID: bid, Role: "reasoning", Text: t, Turn: subagentTurnID})
										}
									case "text":
										if t := strings.TrimSpace(b.Text); t != "" {
											sub.messages = append(sub.messages, message{ID: bid, Role: "assistant", Text: b.Text, Turn: subagentTurnID})
										}
									case "tool_use":
										tid := b.ID
										if tid == "" {
											tid = bid
										}
										if isFileChangeTool(b.Name) {
											sub.messages = append(sub.messages, message{ID: tid, Role: "file_change", Status: "completed", Turn: subagentTurnID, Changes: projectToolFileChanges(b.Name, workspace, b.Input)})
											sub.toolMsgIdx[tid] = len(sub.messages) - 1
										} else if isWebSearchTool(b.Name) {
											cmd, q := summarizeToolInvocation(b.Name, workspace, b.Input)
											sub.messages = append(sub.messages, message{ID: tid, Role: "web_search", Command: cmd, Query: q, Status: "completed", Turn: subagentTurnID})
											sub.toolMsgIdx[tid] = len(sub.messages) - 1
										} else {
											cmd, _ := summarizeToolInvocation(b.Name, workspace, b.Input)
											sub.messages = append(sub.messages, message{ID: tid, Role: "command", Command: cmd, Status: "completed", Turn: subagentTurnID})
											sub.toolMsgIdx[tid] = len(sub.messages) - 1
										}
									}
								}
							}
						case "user":
							var body jsonlMessageBody
							if json.Unmarshal(rec.Message, &body) == nil {
								_, _, toolResults := extractUserMessageText(body.Content)
								for _, tr := range toolResults {
									if idx, ok := sub.toolMsgIdx[tr.ToolUseID]; ok && idx < len(sub.messages) {
										if outText := extractToolResultText(tr.Content); outText != "" && sub.messages[idx].Role == "command" {
											if sub.messages[idx].Text != "" {
												sub.messages[idx].Text += "\n" + outText
											} else {
												sub.messages[idx].Text = outText
											}
										}
										ec := 0
										if tr.IsError {
											ec = 1
											sub.messages[idx].Status = "failed"
										}
										sub.messages[idx].ExitCode = &ec
									}
								}
							}
						}
					}
					goto next
				}
				if rec.IsSidechain {
					goto next
				}
				switch rec.Type {
				case "permission-mode":
					if rec.PermissionMode != "" {
						lastPermMode = rec.PermissionMode
					}
				case "cost-state":
					for _, mu := range rec.ModelUsage {
						if mu.ContextWindow > contextWindow {
							contextWindow = mu.ContextWindow
						}
					}
				case "system":
					if rec.Subtype == "turn_duration" && rec.DurationMs > 0 && lastUserIdx >= 0 && lastUserIdx < len(msgs) {
						d := rec.DurationMs
						msgs[lastUserIdx].DurationMs = &d
					}
				case "user":
					var body jsonlMessageBody
					if json.Unmarshal(rec.Message, &body) != nil {
						goto next
					}
					for _, notif := range extractTaskNotifications(body.Content) {
						taskID := extractXMLTag(notif, "task-id")
						notifToolID := extractXMLTag(notif, "tool-use-id")
						tid := agentIDToToolUse[taskID]
						if tid == "" && notifToolID != "" {
							if mapped := aliasToToolUse[notifToolID]; mapped != "" {
								tid = mapped
							} else if subs[notifToolID] != nil {
								tid = notifToolID
							}
						}
						if tid != "" {
							if sub := subs[tid]; sub != nil {
								st := mapTaskNotificationStatus(extractXMLTag(notif, "status"))
								sub.status = st
								if summary := strings.TrimSpace(extractXMLTag(notif, "summary")); summary != "" {
									hasReply := false
									for _, sm := range sub.messages {
										if sm.Role == "assistant" && strings.TrimSpace(sm.Text) != "" {
											hasReply = true
											break
										}
									}
									if !hasReply && !isAsyncAckText(summary) && len(sub.messages) < maxSubagentTranscriptMsg {
										sub.messages = append(sub.messages, message{
											ID:   fmt.Sprintf("%s:notif:%d", sub.id, len(sub.messages)),
											Role: "assistant",
											Text: summary,
											Turn: subagentTurnID,
										})
									}
								}
								if idx, ok := toolIndex[tid]; ok && idx < len(msgs) && msgs[idx].Role == "agent_activity" {
									action := "completed"
									if st == "interrupted" {
										action = "interrupted"
									}
									msgs[idx].ActivityItem = makeActivityItem(action, sub.id, sub.label, st, false)
								}
							}
						}
					}
					text, hasImage, toolResults := extractUserMessageText(body.Content)
					rawTUR := rec.ToolUseResult
					if len(rawTUR) == 0 {
						rawTUR = rec.ToolUseResultSnake
					}
					singleToolResult := len(toolResults) == 1
					for _, tr := range toolResults {
						outText := extractToolResultText(tr.Content)
						isAsync, agentID := false, ""
						if !tr.IsError {
							isAsync, agentID = isAsyncLaunchToolResult(rawTUR, outText, singleToolResult)
						}
						settleToolMsg := func(includeOutput bool) {
							if idx, ok := toolIndex[tr.ToolUseID]; ok && idx < len(msgs) && msgs[idx].Role != "agent_activity" {
								if includeOutput && outText != "" && msgs[idx].Role == "command" {
									if msgs[idx].Text != "" {
										msgs[idx].Text += "\n" + outText
									} else {
										msgs[idx].Text = outText
									}
								}
								if tr.IsError {
									ec := 1
									msgs[idx].ExitCode = &ec
									msgs[idx].Status = "failed"
								} else {
									ec := 0
									msgs[idx].ExitCode = &ec
									msgs[idx].Status = "completed"
								}
							}
						}
						if isAsync && agentID != "" {
							if origTID := agentIDToToolUse[agentID]; origTID != "" && origTID != tr.ToolUseID && subs[origTID] != nil {
								origSub := subs[origTID]
								aliasToToolUse[tr.ToolUseID] = origTID
								if origSub.aliasToolUseIDs == nil {
									origSub.aliasToolUseIDs = make(map[string]bool)
								}
								origSub.aliasToolUseIDs[tr.ToolUseID] = true
								origSub.background = true
								// If inline child lines arrived under the alias toolUseID before its tool_result,
								// fold them into origSub and remove the split entry.
								if splitSub := subs[tr.ToolUseID]; splitSub != nil && splitSub != origSub {
									for _, sm := range splitSub.messages {
										if len(origSub.messages) >= maxSubagentTranscriptMsg {
											break
										}
										origSub.messages = append(origSub.messages, sm)
									}
									delete(subs, tr.ToolUseID)
								}
								settleToolMsg(false)
								continue
							}
						}
						if sub, ok := subs[tr.ToolUseID]; ok {
							if isAsync {
								sub.background = true
								if agentID != "" {
									sub.taskID = agentID
									agentIDToToolUse[agentID] = tr.ToolUseID
								}
								settleToolMsg(false)
								continue
							}
							st := "completed"
							if tr.IsError {
								st = "errored"
							}
							sub.status = st
							hasReply := false
							for _, sm := range sub.messages {
								if sm.Role == "assistant" && strings.TrimSpace(sm.Text) != "" {
									hasReply = true
									break
								}
							}
							if !hasReply && strings.TrimSpace(outText) != "" && !isAsyncAckText(outText) && len(sub.messages) < maxSubagentTranscriptMsg {
								sub.messages = append(sub.messages, message{
									ID:   fmt.Sprintf("%s:res:%d", sub.id, len(sub.messages)),
									Role: "assistant",
									Text: outText,
									Turn: subagentTurnID,
								})
							}
							if idx, ok := toolIndex[tr.ToolUseID]; ok && idx < len(msgs) && msgs[idx].Role == "agent_activity" {
								msgs[idx].ActivityItem = makeActivityItem("completed", sub.id, sub.label, st, false)
							}
							continue
						}
						settleToolMsg(!isAsync)
						if isAsync && agentID != "" {
							if sub := ensureHistSub(tr.ToolUseID); sub != nil {
								sub.background = true
								sub.taskID = agentID
								agentIDToToolUse[agentID] = tr.ToolUseID
								m := message{
									ID:           sub.id + ":activity",
									Role:         "agent_activity",
									Turn:         currentTurn,
									ActivityItem: makeActivityItem("completed", sub.id, sub.label, sub.status, false),
								}
								msgs = append(msgs, m)
								toolIndex[tr.ToolUseID] = len(msgs) - 1
							}
						}
					}
					if rec.IsMeta || (strings.TrimSpace(text) == "" && !hasImage) {
						goto next
					}
					turnSeq++
					currentTurn = fmt.Sprintf("turn-%d", turnSeq)
					id := rec.UUID
					if id == "" {
						id = fmt.Sprintf("u-%d", msgIdx)
					}
					msgIdx++
					_, startMs := parseRFC3339Unix(rec.Timestamp)
					m := message{
						ID:   id,
						Role: "user",
						Text: text,
						Turn: currentTurn,
					}
					if startMs > 0 {
						s := startMs
						m.StartedAtMs = &s
					}
					if hasImage && strings.TrimSpace(m.Text) == "" {
						m.Text = "[Image attached]"
					}
					msgs = append(msgs, m)
					lastUserIdx = len(msgs) - 1

				case "assistant":
					if validTranscriptModel(rec.RequestedModel) {
						lastModel = strings.TrimSpace(rec.RequestedModel)
					}
					if rec.Effort != "" && validEffort(rec.Effort) {
						lastEffort = rec.Effort
					}
					var body jsonlMessageBody
					if json.Unmarshal(rec.Message, &body) != nil {
						goto next
					}
					if validTranscriptModel(body.Model) && lastModel == "" {
						lastModel = strings.TrimSpace(body.Model)
					}
					if body.Usage != nil {
						if body.Usage.contextTokens() > 0 {
							lastUsageStats = *body.Usage
						}
						totalUsageStats = addUsageStats(totalUsageStats, *body.Usage)
					}
					var blocks []jsonlContentBlock
					if json.Unmarshal(body.Content, &blocks) != nil {
						goto next
					}
					baseID := rec.UUID
					if baseID == "" {
						baseID = fmt.Sprintf("a-%d", msgIdx)
					}
					msgIdx++
					for bi, b := range blocks {
						bid := fmt.Sprintf("%s:%d", baseID, bi)
						switch b.Type {
						case "thinking":
							if t := strings.TrimSpace(b.Thinking); t != "" {
								msgs = append(msgs, message{
									ID:   bid,
									Role: "reasoning",
									Text: t,
									Turn: currentTurn,
								})
							}
						case "text":
							if t := strings.TrimSpace(b.Text); t != "" {
								msgs = append(msgs, message{
									ID:   bid,
									Role: "assistant",
									Text: b.Text,
									Turn: currentTurn,
								})
							}
						case "tool_use":
							tid := b.ID
							if tid == "" {
								tid = bid
							}
							if isSubagentTool(b.Name) {
								if sub := ensureHistSub(tid); sub != nil {
									label, prompt := parseSubagentInvocation(b.Input)
									sub.label = label
									if prompt != "" && len(sub.messages) == 0 {
										sub.messages = append(sub.messages, message{
											ID:     sub.id + ":prompt",
											Role:   "user",
											Text:   prompt,
											Turn:   subagentTurnID,
											Status: "completed",
										})
									}
									m := message{
										ID:           sub.id + ":activity",
										Role:         "agent_activity",
										Turn:         currentTurn,
										ActivityItem: makeActivityItem("completed", sub.id, label, sub.status, false),
									}
									msgs = append(msgs, m)
									toolIndex[tid] = len(msgs) - 1
									continue
								}
							}
							if isFileChangeTool(b.Name) {
								changes := projectToolFileChanges(b.Name, workspace, b.Input)
								m := message{
									ID:      tid,
									Role:    "file_change",
									Status:  "completed",
									Turn:    currentTurn,
									Changes: changes,
								}
								msgs = append(msgs, m)
								toolIndex[tid] = len(msgs) - 1
							} else if isWebSearchTool(b.Name) {
								cmd, q := summarizeToolInvocation(b.Name, workspace, b.Input)
								m := message{
									ID:      tid,
									Role:    "web_search",
									Command: cmd,
									Query:   q,
									Status:  "completed",
									Turn:    currentTurn,
								}
								msgs = append(msgs, m)
								toolIndex[tid] = len(msgs) - 1
							} else {
								cmd, _ := summarizeToolInvocation(b.Name, workspace, b.Input)
								m := message{
									ID:      tid,
									Role:    "command",
									Command: cmd,
									Status:  "completed",
									Turn:    currentTurn,
								}
								msgs = append(msgs, m)
								toolIndex[tid] = len(msgs) - 1
							}
						}
					}
				}
			}
		}
	next:
		if rerr != nil {
			break
		}
	}

	if sessionID != "" && len(subs) > 0 {
		mergeExternalSubagentJSONLs(path, workspace, sessionID, subs, agentIDToToolUse, aliasToToolUse)
	}

	if contextWindow == 0 && lastModel != "" {
		contextWindow = defaultContextWindow(lastModel)
	}
	var usage *tokenUsagePayload
	if lastUsageStats.contextTokens() > 0 || totalUsageStats.totalTokens() > 0 {
		usage = &tokenUsagePayload{
			Last:               breakdownLastFromUsageStats(lastUsageStats),
			Total:              breakdownTotalFromUsageStats(totalUsageStats),
			ModelContextWindow: contextWindow,
		}
	}
	return msgs, subs, usage, lastModel, lastEffort, lastPermMode, nil
}

func extractTaskNotifications(rawContent json.RawMessage) []string {
	if len(rawContent) == 0 {
		return nil
	}
	var texts []string
	var s string
	if json.Unmarshal(rawContent, &s) == nil {
		texts = append(texts, s)
	} else {
		var blocks []jsonlContentBlock
		if json.Unmarshal(rawContent, &blocks) == nil {
			for _, b := range blocks {
				if b.Type == "text" && b.Text != "" {
					texts = append(texts, b.Text)
				}
			}
		}
	}
	const openTag = "<task-notification>"
	const closeTag = "</task-notification>"
	var out []string
	for _, txt := range texts {
		rest := txt
		for {
			start := strings.Index(rest, openTag)
			if start < 0 {
				break
			}
			rest = rest[start:]
			end := strings.Index(rest, closeTag)
			if end < 0 {
				break
			}
			out = append(out, rest[:end+len(closeTag)])
			rest = rest[end+len(closeTag):]
		}
	}
	return out
}

func readSubagentMetaToolUseID(metaPath string) string {
	f, err := openRegularNoFollow(metaPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 64*1024 {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, 64*1024))
	if err != nil {
		return ""
	}
	var meta struct {
		ToolUseID      string `json:"toolUseId"`
		ToolUseIDSnake string `json:"tool_use_id"`
		ToolUseIDUpper string `json:"toolUseID"`
	}
	if json.Unmarshal(data, &meta) != nil {
		return ""
	}
	for _, cand := range []string{meta.ToolUseID, meta.ToolUseIDSnake, meta.ToolUseIDUpper} {
		if id := strings.TrimSpace(cand); validSubagentToolUseID(id) {
			return id
		}
	}
	return ""
}

// mergeExternalSubagentJSONLs scans `<slugDir>/<sessionID>/subagents/*.jsonl`
// (symlink-safe and size-bounded) to populate subagent transcripts when Claude Code
// wrote sidechain subagent logs to dedicated files instead of inline in the parent JSONL.
func mergeExternalSubagentJSONLs(parentJSONL, workspace, sessionID string, subs map[string]*subagentState, agentIDToToolUse, aliasToToolUse map[string]string) {
	if !validUUID(sessionID) {
		return
	}
	slugDir := filepath.Dir(parentJSONL)
	sessDir := filepath.Join(slugDir, sessionID)
	if st, err := os.Lstat(sessDir); err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return
	}
	subDir := filepath.Join(sessDir, "subagents")
	if st, err := os.Lstat(subDir); err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return
	}
	entries, err := os.ReadDir(subDir)
	if err != nil {
		return
	}
	const maxSidechainFileSize = 16 * 1024 * 1024
	scanned := 0
	for _, entry := range entries {
		if scanned >= maxSubagentsPerChat {
			break
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".jsonl") || entry.IsDir() {
			continue
		}
		fpath := filepath.Join(subDir, name)
		f, oerr := openRegularNoFollow(fpath)
		if oerr != nil {
			continue
		}
		scanned++
		func() {
			defer f.Close()
			info, serr := f.Stat()
			if serr != nil || !info.Mode().IsRegular() || info.Size() > maxSidechainFileSize {
				return
			}
			resolveSub := func(cand string) *subagentState {
				cand = strings.TrimSpace(cand)
				if cand == "" {
					return nil
				}
				if mapped := aliasToToolUse[cand]; mapped != "" {
					cand = mapped
				}
				return subs[cand]
			}
			var target *subagentState
			metaPath := strings.TrimSuffix(fpath, ".jsonl") + ".meta.json"
			if metaTID := readSubagentMetaToolUseID(metaPath); metaTID != "" {
				target = resolveSub(metaTID)
			}
			if target == nil && strings.HasPrefix(name, "agent-") {
				stemID := strings.TrimSuffix(strings.TrimPrefix(name, "agent-"), ".jsonl")
				if tid := agentIDToToolUse[stemID]; tid != "" {
					target = subs[tid]
				}
			}
			reader := bufio.NewReaderSize(f, 64*1024)
			var fileMsgs []message
			toolIdx := make(map[string]int)
			for {
				line, rerr := readBoundedLine(reader, maxJSONLLineSize)
				if len(line) > 0 {
					var rec struct {
						Type                 string          `json:"type"`
						UUID                 string          `json:"uuid"`
						AgentID              string          `json:"agentId"`
						AgentIDSnake         string          `json:"agent_id"`
						ParentToolUseID      string          `json:"parent_tool_use_id"`
						ParentToolUseIDCamel string          `json:"parentToolUseID"`
						ToolUseID            string          `json:"tool_use_id"`
						ToolUseIDCamel       string          `json:"toolUseId"`
						Message              json.RawMessage `json:"message"`
					}
					if json.Unmarshal(bytes.TrimSpace(line), &rec) == nil {
						if target == nil {
							for _, cand := range []string{rec.ParentToolUseID, rec.ParentToolUseIDCamel, rec.ToolUseID, rec.ToolUseIDCamel} {
								if s := resolveSub(cand); s != nil {
									target = s
									break
								}
							}
						}
						if target == nil {
							for _, aid := range []string{rec.AgentID, rec.AgentIDSnake} {
								if tid := agentIDToToolUse[strings.TrimSpace(aid)]; tid != "" {
									if s := subs[tid]; s != nil {
										target = s
										break
									}
								}
							}
						}
						switch rec.Type {
						case "assistant":
							var body jsonlMessageBody
							if json.Unmarshal(rec.Message, &body) == nil {
								var blocks []jsonlContentBlock
								if json.Unmarshal(body.Content, &blocks) == nil {
									for bi, b := range blocks {
										if len(fileMsgs) >= maxSubagentTranscriptMsg {
											break
										}
										switch b.Type {
										case "thinking":
											if t := strings.TrimSpace(b.Thinking); t != "" {
												fileMsgs = append(fileMsgs, message{ID: fmt.Sprintf("sf-th-%d-%d", len(fileMsgs), bi), Role: "reasoning", Text: t, Turn: subagentTurnID})
											}
										case "text":
											if t := strings.TrimSpace(b.Text); t != "" {
												fileMsgs = append(fileMsgs, message{ID: fmt.Sprintf("sf-as-%d-%d", len(fileMsgs), bi), Role: "assistant", Text: t, Turn: subagentTurnID})
											}
										case "tool_use":
											tid := b.ID
											if tid == "" {
												tid = fmt.Sprintf("sf-tu-%d-%d", len(fileMsgs), bi)
											}
											if isFileChangeTool(b.Name) {
												fileMsgs = append(fileMsgs, message{ID: tid, Role: "file_change", Status: "completed", Turn: subagentTurnID, Changes: projectToolFileChanges(b.Name, workspace, b.Input)})
											} else if isWebSearchTool(b.Name) {
												cmd, q := summarizeToolInvocation(b.Name, workspace, b.Input)
												fileMsgs = append(fileMsgs, message{ID: tid, Role: "web_search", Command: cmd, Query: q, Status: "completed", Turn: subagentTurnID})
											} else {
												cmd, _ := summarizeToolInvocation(b.Name, workspace, b.Input)
												fileMsgs = append(fileMsgs, message{ID: tid, Role: "command", Command: cmd, Status: "completed", Turn: subagentTurnID})
											}
											toolIdx[tid] = len(fileMsgs) - 1
										}
									}
								}
							}
						case "user":
							var body jsonlMessageBody
							if json.Unmarshal(rec.Message, &body) == nil {
								_, _, toolResults := extractUserMessageText(body.Content)
								for _, tr := range toolResults {
									if idx, ok := toolIdx[tr.ToolUseID]; ok && idx < len(fileMsgs) {
										if outText := extractToolResultText(tr.Content); outText != "" && fileMsgs[idx].Role == "command" {
											if fileMsgs[idx].Text != "" {
												fileMsgs[idx].Text += "\n" + outText
											} else {
												fileMsgs[idx].Text = outText
											}
										}
										ec := 0
										if tr.IsError {
											ec = 1
											fileMsgs[idx].Status = "failed"
										}
										fileMsgs[idx].ExitCode = &ec
									}
								}
							}
						}
					}
				}
				if rerr != nil {
					break
				}
			}
			if target == nil || len(fileMsgs) == 0 {
				return
			}
			// Only enrich when main JSONL didn't already carry inline child messages
			// (beyond the initial prompt + fallback parent tool_result summary).
			inlineRich := false
			for _, m := range target.messages {
				if m.Role == "reasoning" || m.Role == "command" || m.Role == "file_change" || m.Role == "web_search" {
					inlineRich = true
					break
				}
			}
			if inlineRich {
				return
			}
			// Preserve leading prompt if present, then append detailed sidechain messages.
			var merged []message
			if len(target.messages) > 0 && target.messages[0].Role == "user" {
				merged = append(merged, target.messages[0])
			}
			for i := range fileMsgs {
				if len(merged) >= maxSubagentTranscriptMsg {
					break
				}
				if strings.HasPrefix(fileMsgs[i].ID, "sf-") {
					fileMsgs[i].ID = target.id + ":" + fileMsgs[i].ID
				}
				merged = append(merged, fileMsgs[i])
			}
			target.messages = merged
		}()
	}
}

func mergeHistoricalSubagentsLocked(c *chat, subs map[string]*subagentState) {
	if len(subs) == 0 {
		return
	}
	if c.subagents == nil {
		c.subagents = make(map[string]*subagentState, len(subs))
	}
	findExisting := func(tid, taskID string) *subagentState {
		if existing := c.subagents[tid]; existing != nil {
			return existing
		}
		for _, cur := range c.subagents {
			if cur.aliasToolUseIDs[tid] || (taskID != "" && cur.taskID == taskID) {
				return cur
			}
		}
		return nil
	}
	for tid, diskSub := range subs {
		existing := findExisting(tid, diskSub.taskID)
		if existing == nil {
			if len(c.subagents) < maxSubagentsPerChat {
				c.subagents[tid] = diskSub
			}
			continue
		}
		if existing.taskID == "" && diskSub.taskID != "" {
			existing.taskID = diskSub.taskID
		}
		if len(diskSub.aliasToolUseIDs) > 0 {
			if existing.aliasToolUseIDs == nil {
				existing.aliasToolUseIDs = make(map[string]bool, len(diskSub.aliasToolUseIDs))
			}
			for alias := range diskSub.aliasToolUseIDs {
				existing.aliasToolUseIDs[alias] = true
			}
		}
		// Keep richer in-memory subagent transcript when disk lacks forwarded subagent lines.
		if len(diskSub.messages) > len(existing.messages) && existing.status != "running" {
			existing.messages = diskSub.messages
			if diskSub.label != "" && diskSub.label != "Claude subagent" {
				existing.label = diskSub.label
			}
			if diskSub.status != "" && (existing.status == "" || existing.status == "completed" || diskSub.status != "completed") {
				existing.status = diskSub.status
			}
		}
	}
}

// promptAnchorBefore computes an O(1) jump anchor pointing at the nearest user
// prompt strictly before start, placing that prompt at index 0 of the target page.
func promptAnchorBefore(msgs []message, start, limit int) *promptAnchor {
	if start <= 0 || limit <= 0 || start > len(msgs) {
		return nil
	}
	for i := start - 1; i >= 0; i-- {
		if msgs[i].Role != "user" {
			continue
		}
		jumpEnd := i + limit
		if jumpEnd > len(msgs) {
			jumpEnd = len(msgs)
		}
		preview := cleanAnchorPreview(msgs[i].Text)
		if preview == "" && len(msgs[i].Attachments) > 0 {
			preview = "Attached files"
		}
		if preview == "" {
			preview = "Previous prompt"
		}
		id := msgs[i].ID
		if id == "" {
			id = fmt.Sprintf("u-%d", i)
		}
		return &promptAnchor{
			ID:      id,
			Preview: preview,
			Cursor:  strconv.Itoa(jumpEnd),
		}
	}
	return nil
}

func cleanAnchorPreview(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.TrimSpace(strings.Join(strings.Fields(s), " "))
	if len(s) <= 120 {
		return s
	}
	n := 117
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.TrimSpace(s[:n]) + "..."
}

func cloneMessages(src []message) []message {
	if len(src) == 0 {
		return nil
	}
	out := make([]message, len(src))
	for i, m := range src {
		if m.ExitCode != nil {
			v := *m.ExitCode
			m.ExitCode = &v
		}
		if m.StartedAtMs != nil {
			v := *m.StartedAtMs
			m.StartedAtMs = &v
		}
		if m.ElapsedMs != nil {
			v := *m.ElapsedMs
			m.ElapsedMs = &v
		}
		if m.DurationMs != nil {
			v := *m.DurationMs
			m.DurationMs = &v
		}
		if m.Notice != nil {
			n := *m.Notice
			m.Notice = &n
		}
		if len(m.Changes) > 0 {
			m.Changes = append([]fileChange(nil), m.Changes...)
		}
		if len(m.Attachments) > 0 {
			m.Attachments = append([]attachmentMeta(nil), m.Attachments...)
		}
		if m.ActivityItem != nil {
			m.ActivityItem = cloneActivityItem(m.ActivityItem)
		}
		out[i] = m
	}
	return out
}

// copySessionJSONL forks a Claude Code .jsonl session file to a brand-new UUID
// in the same project directory, rewriting top-level sessionId/session_id fields
// atomically so the forked session is immediately readable and resumable via
// `claude --resume <newID>`.
func copySessionJSONL(srcPath, dstPath, oldID, newID string) error {
	f, err := openRegularNoFollow(srcPath)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxJSONLFileSize {
		return errors.New("source Claude session transcript cannot be forked")
	}
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "fork-*.jsonl.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	w := bufio.NewWriterSize(tmp, 64*1024)
	r := bufio.NewReaderSize(f, 64*1024)
	for {
		line, rerr := readBoundedLine(r, maxJSONLLineSize)
		if len(line) > 0 {
			outLine := rewriteSessionIDInLine(line, oldID, newID)
			if _, err := w.Write(outLine); err != nil {
				_ = tmp.Close()
				cleanup()
				return err
			}
			if err := w.WriteByte('\n'); err != nil {
				_ = tmp.Close()
				cleanup()
				return err
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			_ = tmp.Close()
			cleanup()
			return rerr
		}
	}
	if err := w.Flush(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, dstPath); err != nil {
		cleanup()
		return err
	}
	return nil
}

func rewriteSessionIDInLine(line []byte, oldID, newID string) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(bytes.TrimSpace(line), &m) != nil {
		return line
	}
	changed := false
	newRaw, _ := json.Marshal(newID)
	for _, key := range []string{"sessionId", "session_id"} {
		if raw, ok := m[key]; ok {
			var cur string
			if json.Unmarshal(raw, &cur) == nil && (cur == oldID || cur == "") {
				m[key] = newRaw
				changed = true
			}
		}
	}
	if !changed {
		return line
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		return line
	}
	return encoded
}

func canonicalPath(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", errors.New("empty workspace")
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved), nil
	}
	return filepath.Clean(abs), nil
}

func canonicalPathAllowDeleted(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	cur, err := filepath.Abs(p)
	if err != nil {
		return ""
	}
	cur = filepath.Clean(cur)
	var suffix []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{filepath.Clean(resolved)}, suffix...)
			return filepath.Join(parts...)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(p)
		}
		suffix = append([]string{filepath.Base(cur)}, suffix...)
		cur = parent
	}
}

// sortedProjectPaths extracts unique canonical workspace paths sorted by recency.
func sortedProjectPaths(metas map[string]sessionMeta) []struct {
	Path      string
	UpdatedAt int64
} {
	latest := make(map[string]int64)
	for _, m := range metas {
		if m.Workspace == "" {
			continue
		}
		if cur, ok := latest[m.Workspace]; !ok || m.UpdatedAt > cur {
			latest[m.Workspace] = m.UpdatedAt
		}
	}
	out := make([]struct {
		Path      string
		UpdatedAt int64
	}, 0, len(latest))
	for p, u := range latest {
		out = append(out, struct {
			Path      string
			UpdatedAt int64
		}{Path: p, UpdatedAt: u})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].Path < out[j].Path
	})
	return out
}
