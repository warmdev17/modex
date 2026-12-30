package bridge

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/historycompact"
)

type codexThreadReadResponse struct {
	Thread struct {
		Thread
		Turns []struct {
			turnMetadata
			Items []struct {
				toolActivity
				nativeAgentActivity
				ID        string          `json:"id"`
				Command   string          `json:"command"`
				Cwd       string          `json:"cwd"`
				Status    string          `json:"status"`
				Output    string          `json:"aggregatedOutput"`
				ExitCode  *int            `json:"exitCode"`
				Type      string          `json:"type"`
				Text      string          `json:"text"`
				Summary   []string        `json:"summary"`
				Content   json.RawMessage `json:"content"`
				Questions []struct {
					Title   string   `json:"title"`
					Options []string `json:"options,omitempty"`
				} `json:"questions"`
			} `json:"items"`
		} `json:"turns"`
	} `json:"thread"`
}

func projectCodexTurns(fetch func(string, any) (json.RawMessage, error), id string, response codexThreadReadResponse, includeNonWork bool) ([]map[string]any, bool, string, *int64, error) {
	messages := []map[string]any{}
	active := response.Thread.Status != nil && response.Thread.Status.Type == "active"
	outputBudget := 1024 * 1024
	for _, turn := range response.Thread.Turns {
		first := len(messages)
		if turn.Status == "inProgress" {
			active = true
		}
		for _, item := range turn.Items {
			if isAgentActivity(item.Type) {
				if includeNonWork {
					activity := item.nativeAgentActivity.project(item.ID, item.Type, item.Status)
					if len(activity.Targets) > 0 {
						messages = append(messages, map[string]any{"id": item.ID, "role": "agent_activity", "activity_item": activity})
					}
				}
				continue
			}
			if item.Type == "commandExecution" {
				output := item.Output
				limit := min(65536, outputBudget)
				if len(output) > limit {
					output = strings.ToValidUTF8(output[:limit], "") + "\n[Output truncated; view full log on host]"
				}
				outputBudget -= min(len(item.Output), limit)
				message := map[string]any{"id": item.ID, "role": "command", "text": output, "command": item.Command, "cwd": item.Cwd, "status": item.Status, "exit_code": item.ExitCode}
				if len(item.CommandActions) > 0 {
					message["activity_item"] = toolActivity{CommandActions: item.CommandActions}
				}
				messages = append(messages, message)
				continue
			}
			if item.Type == "webSearch" || item.Type == "fileChange" {
				role, status := "web", "completed"
				if item.Type == "fileChange" {
					role, status = "file_change", item.Status
				}
				messages = append(messages, map[string]any{"id": item.ID, "role": role, "status": status, "activity_item": item.toolActivity.boundChanges(&outputBudget)})
				continue
			}
			if !includeNonWork && item.Type != "reasoning" {
				continue
			}
			role, text, displayText := "", "", ""
			attachments := []map[string]string{}
			switch item.Type {
			case "userMessage":
				role = "user"
				var content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
					Path string `json:"path"`
				}
				if json.Unmarshal(item.Content, &content) != nil {
					return nil, false, "", nil, errors.New("invalid user message content")
				}
				for _, part := range content {
					if part.Type == "text" {
						if index := strings.LastIndex(part.Text, "Attached files selected by the user (JSON paths):\n"); index >= 0 && len(historyFileReferences(part.Text[index:])) > 0 {
							text += part.Text[:index]
							displayText += part.Text[:index]
							files := historyFileReferences(part.Text[index:])
							for _, file := range files {
								attachments = append(attachments, file)
								text += "\n[File: " + file["name"] + "]"
							}
						} else {
							text += part.Text
							displayText += part.Text
						}
					} else if part.Type == "localImage" {
						text += "\n[Image: " + filepath.Base(part.Path) + "]"
						if filepath.IsAbs(part.Path) {
							attachments = append(attachments, map[string]string{"path": part.Path, "name": filepath.Base(part.Path), "kind": "image"})
						} else {
							displayText += "\n[Image: " + filepath.Base(part.Path) + "]"
						}
					} else if part.Type == "image" {
						text += "\n[Image]"
						displayText += "\n[Image]"
					}
				}
			case "reasoning":
				role = "reasoning"
				text = strings.Join(item.Summary, "\n\n")
				if len(text) > 65536 {
					text = strings.ToValidUTF8(text[:65536], "") + "\n[Summary truncated]"
				}
				displayText = text
			case "plan":
				role = "plan"
				text = item.Text
				displayText = item.Text
			case "agentMessage":
				role = "assistant"
				text = item.Text
				displayText = item.Text
			}
			if role != "" && (text != "" || role == "assistant" && len(item.Questions) > 0) {
				message := map[string]any{"id": item.ID, "role": role, "text": text, "display_text": displayText, "attachments": attachments}
				if role == "assistant" && len(item.Questions) > 0 {
					message["questions"] = item.Questions
				}
				if includeNonWork && role == "plan" {
					state, stateErr := fetch("modex/plan/state", map[string]any{"threadId": id, "turnId": turn.ID, "itemId": item.ID})
					if stateErr == nil {
						var handled struct {
							Handled bool `json:"handled"`
						}
						if json.Unmarshal(state, &handled) == nil {
							message["plan_handled"] = handled.Handled
						}
					}
				}
				messages = append(messages, message)
			}
		}
		for _, message := range messages[first:] {
			turn.project(message)
		}
	}
	activeID := ""
	var activeElapsedMs *int64
	nowSec := time.Now().Unix()
	for _, turn := range response.Thread.Turns {
		if turn.Status == "inProgress" {
			activeID = turn.ID
			if turn.StartedAt != nil && *turn.StartedAt >= 0 && *turn.StartedAt <= nowSec {
				elapsed := (nowSec - *turn.StartedAt) * 1000
				activeElapsedMs = &elapsed
			}
		}
	}
	return messages, active, activeID, activeElapsedMs, nil
}

func fetchCodexTurnActivity(fetch func(string, any) (json.RawMessage, error), cwd, id, turnID string) (map[string]any, error) {
	meta, err := fetch("thread/read", map[string]any{"threadId": id, "includeTurns": false})
	if err != nil {
		return nil, err
	}
	var thread struct {
		Thread Thread `json:"thread"`
	}
	if json.Unmarshal(meta, &thread) != nil || thread.Thread.ID != id {
		return nil, errors.New("invalid thread response")
	}
	if thread.Thread.Cwd != cwd {
		return nil, errors.New("thread outside workspace")
	}

	matchTurn := func(turns []json.RawMessage) (json.RawMessage, bool) {
		for _, rawTurn := range turns {
			var probe struct {
				ID    string `json:"id"`
				Items []struct {
					ID   string `json:"id"`
					Type string `json:"type"`
				} `json:"items"`
			}
			if json.Unmarshal(rawTurn, &probe) != nil {
				continue
			}
			if probe.ID == turnID {
				return rawTurn, true
			}
			for _, it := range probe.Items {
				if it.ID == turnID && it.Type == "userMessage" {
					return rawTurn, true
				}
			}
		}
		return nil, false
	}

	var matched json.RawMessage
	cursor := ""
	seen := map[string]bool{}
	usedFallback := false
	for page := 0; page < 20; page++ {
		params := map[string]any{"threadId": id, "limit": 20, "itemsView": "full", "sortDirection": "desc"}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, listErr := fetch("thread/turns/list", params)
		if listErr != nil {
			if page == 0 {
				usedFallback = true
				break
			}
			return nil, listErr
		}
		var listResp struct {
			Data []json.RawMessage `json:"data"`
			Next string            `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &listResp) != nil || listResp.Data == nil {
			if page == 0 {
				usedFallback = true
				break
			}
			return nil, errors.New("invalid history page")
		}
		if found, ok := matchTurn(listResp.Data); ok {
			matched = found
			break
		}
		if listResp.Next == "" || seen[listResp.Next] {
			break
		}
		seen[listResp.Next] = true
		cursor = listResp.Next
	}

	if len(matched) == 0 && usedFallback {
		fullRaw, fullErr := fetch("thread/read", map[string]any{"threadId": id, "includeTurns": true})
		if fullErr != nil {
			return nil, fullErr
		}
		var fullResp struct {
			Thread struct {
				Thread
				Turns []json.RawMessage `json:"turns"`
			} `json:"thread"`
		}
		if json.Unmarshal(fullRaw, &fullResp) != nil || fullResp.Thread.ID != id {
			return nil, errors.New("invalid thread response")
		}
		if fullResp.Thread.Cwd != cwd {
			return nil, errors.New("thread outside workspace")
		}
		if found, ok := matchTurn(fullResp.Thread.Turns); ok {
			matched = found
		}
	}

	if len(matched) == 0 {
		return map[string]any{"thread_id": id, "turn_id": turnID, "messages": []map[string]any{}}, nil
	}
	wrapped, err := json.Marshal(map[string]any{"thread": struct {
		Thread
		Turns []json.RawMessage `json:"turns"`
	}{thread.Thread, []json.RawMessage{matched}}})
	if err != nil {
		return nil, err
	}
	var parsed codexThreadReadResponse
	if json.Unmarshal(wrapped, &parsed) != nil {
		return nil, errors.New("invalid thread response")
	}
	all, _, _, _, err := projectCodexTurns(fetch, id, parsed, false)
	if err != nil {
		return nil, err
	}
	work := make([]map[string]any, 0, len(all))
	for _, m := range all {
		role, _ := m["role"].(string)
		if historycompact.IsCollapsibleWorkRole(role) {
			work = append(work, m)
		}
	}
	return map[string]any{"thread_id": id, "turn_id": turnID, "messages": work}, nil
}

func historyPageOptions(p map[string]json.RawMessage, include bool) (int, string, error) {
	raw, paged := p["limit"]
	cursorRaw, hasCursor := p["cursor"]
	if !paged {
		if hasCursor {
			return 0, "", errors.New("history cursor requires limit")
		}
		return 0, "", nil
	}
	var limit int
	if !include || string(raw) == "null" || json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > 50 {
		return 0, "", errors.New("history limit must be 1..50 with include_turns")
	}
	cursor := ""
	if hasCursor && (string(cursorRaw) == "null" || json.Unmarshal(cursorRaw, &cursor) != nil || len(cursor) > 8192 || strings.ContainsAny(cursor, "\r\n\x00")) {
		return 0, "", errors.New("invalid history cursor")
	}
	return limit, cursor, nil
}

func fetchHistoryPage(fetch func(string, any) (json.RawMessage, error), cwd, id string, limit int, cursor string) (json.RawMessage, string, string, error) {
	meta, err := fetch("thread/read", map[string]any{"threadId": id, "includeTurns": false})
	if err != nil {
		return nil, "", "", err
	}
	var thread struct {
		Thread Thread `json:"thread"`
	}
	if json.Unmarshal(meta, &thread) != nil || thread.Thread.ID != id {
		return nil, "", "", errors.New("invalid thread response")
	}
	if thread.Thread.Cwd != cwd {
		return nil, "", "", errors.New("thread outside workspace")
	}
	var raw json.RawMessage
	attemptLimit := limit
	if attemptLimit <= 0 {
		attemptLimit = 10
	}
	for {
		params := map[string]any{"threadId": id, "limit": attemptLimit, "itemsView": "full", "sortDirection": "desc"}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err = fetch("thread/turns/list", params)
		if err == nil || !isFrameTooLargeError(err) || attemptLimit <= 1 {
			break
		}
		attemptLimit /= 2
	}
	if err != nil && isFrameTooLargeError(err) {
		summaryLimit := limit
		if summaryLimit <= 0 {
			summaryLimit = 10
		}
		summaryParams := map[string]any{"threadId": id, "limit": summaryLimit, "itemsView": "summary", "sortDirection": "desc"}
		if cursor != "" {
			summaryParams["cursor"] = cursor
		}
		raw, err = fetch("thread/turns/list", summaryParams)
	}
	if err != nil {
		return nil, "", "", err
	}
	var page struct {
		Data []json.RawMessage `json:"data"`
		Next string            `json:"nextCursor"`
	}
	if json.Unmarshal(raw, &page) != nil || page.Data == nil {
		return nil, "", "", errors.New("invalid history page")
	}
	if page.Next != "" && page.Next == cursor {
		return nil, "", "", errors.New("history cursor did not advance")
	}
	for i, j := 0, len(page.Data)-1; i < j; i, j = i+1, j-1 {
		page.Data[i], page.Data[j] = page.Data[j], page.Data[i]
	}
	result, err := json.Marshal(map[string]any{"thread": struct {
		Thread
		Turns []json.RawMessage `json:"turns"`
	}{thread.Thread, page.Data}})
	// Change this prefix when a new mobile projection makes earlier cached pages incomplete.
	sum := sha256.Sum256(append(append([]byte("queued-questions-v1\x00"), meta...), raw...))
	return result, page.Next, fmt.Sprintf("%x", sum), err
}
