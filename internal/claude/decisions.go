package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type pendingDecision struct {
	id          string
	threadID    string
	turnID      string
	requestID   string
	toolName    string
	client      *Client
	origInput   json.RawMessage
	suggestions []json.RawMessage
	questions   []askUserQuestionItem // non-empty iff AskUserQuestion form
	event       map[string]any
}

func mcpServerFromTool(toolName string) (server, tool string, ok bool) {
	if !strings.HasPrefix(toolName, "mcp__") {
		return "", "", false
	}
	rest := strings.TrimPrefix(toolName, "mcp__")
	idx := strings.Index(rest, "__")
	if idx <= 0 || idx+2 >= len(rest) {
		return "", "", false
	}
	return rest[:idx], rest[idx+2:], true
}

func isReadOnlyModexComputerTool(toolName string) bool {
	switch toolName {
	case "mcp__modex-computer__computer_status",
		"mcp__modex-computer__browser_tabs",
		"mcp__modex-computer__browser_observe",
		"mcp__modex-computer__browser_wait",
		"mcp__modex-computer__browser_console",
		"mcp__modex-computer__browser_network",
		"mcp__modex-computer__computer_observe",
		"mcp__modex-computer__computer_request_takeover":
		return true
	default:
		return false
	}
}

func isSessionAllowDecision(raw json.RawMessage) bool {
	var body struct {
		Decision string `json:"decision"`
	}
	return json.Unmarshal(raw, &body) == nil && body.Decision == "acceptForSession"
}

func buildDecisionEvent(decID, threadID, turnID string, req CanUseToolRequest, workspace string) (map[string]any, []askUserQuestionItem) {
	if req.ToolName == "AskUserQuestion" {
		var parsed askUserQuestionInput
		if json.Unmarshal(req.Input, &parsed) == nil && len(parsed.Questions) > 0 {
			qList := make([]map[string]any, 0, len(parsed.Questions))
			validQuestions := make([]askUserQuestionItem, 0, len(parsed.Questions))
			for _, q := range parsed.Questions {
				prompt := strings.TrimSpace(q.Question)
				if prompt == "" {
					continue
				}
				qid := fmt.Sprintf("q%d", len(validQuestions))
				opts := make([]map[string]any, 0, len(q.Options))
				for _, opt := range q.Options {
					label := strings.TrimSpace(opt.Label)
					if label == "" {
						continue
					}
					opts = append(opts, map[string]any{
						"label":       cleanText(label, 256),
						"description": cleanText(strings.TrimSpace(opt.Description), 512),
						"value":       cleanText(label, 256),
					})
				}
				entry := map[string]any{
					"id":         qid,
					"question":   cleanText(prompt, 1024),
					"allowOther": true,
					"options":    opts,
				}
				if h := strings.TrimSpace(q.Header); h != "" {
					entry["header"] = cleanText(h, 128)
				}
				qList = append(qList, entry)
				validQuestions = append(validQuestions, q)
			}
			if len(qList) > 0 {
				event := map[string]any{
					"decision_id": decID,
					"method":      "item/tool/requestUserInput",
					"thread_id":   threadID,
					"turn_id":     turnID,
					"item_id":     decID,
					"context": map[string]any{
						"reason":             "Claude Code needs your input",
						"questions":          qList,
						"availableDecisions": []string{"cancel"},
					},
				}
				return event, validQuestions
			}
		}
	}

	// All actionable tool approvals (Bash, Edit, Write, ExitPlanMode, MCP, etc.)
	// use item/commandExecution/requestApproval so Android's InlineDecisionCard
	// displays both Allow once and Decline buttons clearly.
	reason := strings.TrimSpace(req.DisplayName)
	if reason == "" {
		if srv, tool, ok := mcpServerFromTool(req.ToolName); ok && srv == "modex-computer" {
			reason = "Modex Computer · " + tool
		} else {
			reason = req.ToolName
		}
	}
	if desc := strings.TrimSpace(req.Description); desc != "" {
		reason = reason + ": " + desc
	}
	if req.ToolName == "ExitPlanMode" {
		reason = "Approve plan and exit Plan mode"
	}
	available := []string{"accept", "decline"}
	if req.ToolName != "ExitPlanMode" && (len(req.PermissionSuggestions) > 0 || strings.HasPrefix(req.ToolName, "mcp__")) {
		available = []string{"accept", "acceptForSession", "decline"}
	}
	cmdSummary, _ := summarizeToolInvocation(req.ToolName, workspace, req.Input)
	ctxMap := map[string]any{
		"reason":             cleanText(reason, 512),
		"availableDecisions": available,
	}
	if cmdSummary != "" {
		ctxMap["command"] = cleanText(cmdSummary, 1024)
	}
	if workspace != "" {
		ctxMap["cwd"] = workspace
	}
	if req.ToolName != "" {
		ctxMap["kind"] = req.ToolName
	}
	event := map[string]any{
		"decision_id": decID,
		"method":      "item/commandExecution/requestApproval",
		"thread_id":   threadID,
		"turn_id":     turnID,
		"item_id":     decID,
		"context":     ctxMap,
	}
	return event, nil
}

func parseDecisionResponse(p pendingDecision, raw json.RawMessage) (allow bool, updatedInput json.RawMessage, updatedPerms []json.RawMessage, denyMsg string, err error) {
	var body struct {
		Decision string `json:"decision"`
		Answers  map[string]struct {
			Answers []string `json:"answers"`
		} `json:"answers"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return false, nil, nil, "", errors.New("invalid decision response")
	}

	if len(p.questions) > 0 {
		if body.Decision == "cancel" || body.Decision == "decline" {
			return false, nil, nil, "User cancelled question", nil
		}
		if len(body.Answers) == 0 {
			return false, nil, nil, "", errors.New("answers required for question decision")
		}
		answerMap := make(map[string]string, len(p.questions))
		for i, q := range p.questions {
			qid := fmt.Sprintf("q%d", i)
			entry, ok := body.Answers[qid]
			if !ok || len(entry.Answers) == 0 || strings.TrimSpace(entry.Answers[0]) == "" {
				return false, nil, nil, "", errors.New("missing answer for question")
			}
			val := strings.TrimSpace(entry.Answers[0])
			if len(val) > 4096 || strings.ContainsRune(val, 0) {
				return false, nil, nil, "", errors.New("invalid question answer")
			}
			answerMap[q.Question] = val
		}
		// Preserve original AskUserQuestion payload and attach `answers`.
		var orig map[string]any
		if json.Unmarshal(p.origInput, &orig) != nil || orig == nil {
			orig = map[string]any{}
		}
		orig["answers"] = answerMap
		encoded, merr := json.Marshal(orig)
		if merr != nil {
			return false, nil, nil, "", merr
		}
		return true, encoded, nil, "", nil
	}

	switch body.Decision {
	case "accept":
		return true, p.origInput, nil, "", nil
	case "acceptForSession":
		return true, p.origInput, p.suggestions, "", nil
	case "decline", "cancel":
		return false, nil, nil, "User declined permission request", nil
	default:
		return false, nil, nil, "", errors.New("unsupported decision response")
	}
}
