package antigravity

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/warmdev/modex/internal/historycompact"
)

func antigravityMessagesToCompactItems(msgs []message) []historycompact.Item {
	items := make([]historycompact.Item, len(msgs))
	for i, m := range msgs {
		var flags uint8
		if m.PlanProposal {
			flags |= 1
		}
		if m.PlanHandled {
			flags |= 2
		}
		var diffs, paths []string
		var actText, query string
		if m.Activity != nil {
			query = m.Activity.Query
			for _, ch := range m.Activity.Changes {
				if ch.Path != "" {
					paths = append(paths, ch.Path)
				}
				if ch.Diff != "" {
					diffs = append(diffs, ch.Diff)
				}
			}
			if len(m.Activity.CommandActions) > 0 {
				a := m.Activity.CommandActions[0]
				switch a.Type {
				case "read":
					if a.Name != "" {
						actText = "Read " + a.Name
					} else if a.Path != "" {
						actText = "Read " + a.Path
					}
				case "listFiles":
					if a.Path != "" {
						actText = "List files in " + a.Path
					} else {
						actText = "List files"
					}
				case "search":
					parts := []string{"Search"}
					if a.Query != "" {
						parts = append(parts, a.Query)
					}
					if a.Path != "" {
						parts = append(parts, "in "+a.Path)
					}
					actText = strings.Join(parts, " ")
				}
			}
		}
		var attNames []string
		for _, a := range m.Attachments {
			if name := strings.TrimSpace(a.Name); name != "" {
				attNames = append(attNames, name)
			}
		}
		items[i] = historycompact.Item{
			Index:           i,
			ID:              m.ID,
			Role:            m.Role,
			Text:            m.Text,
			Command:         m.Command,
			Activity:        actText,
			Status:          m.Status,
			ExitCode:        m.ExitCode,
			TurnID:          m.Turn,
			DurationMs:      m.DurationMs,
			Diffs:           diffs,
			FilePaths:       paths,
			Query:           query,
			AttachmentNames: attNames,
			MetaFlags:       flags,
		}
	}
	return items
}

func compactAntigravityTurns(msgs []message, items []historycompact.Item, turns []historycompact.TurnSpan, activeTurnID string) []message {
	if len(turns) == 0 {
		return []message{}
	}
	out := make([]message, 0, len(turns)*3)
	for _, span := range turns {
		turnMsgs := msgs[span.Start:span.End]
		turnItems := items[span.Start:span.End]
		isActive := false
		for _, m := range turnMsgs {
			if activeTurnID != "" && m.Turn == activeTurnID {
				isActive = true
				break
			}
			if historycompact.IsCollapsibleWorkRole(m.Role) && m.Status == "inProgress" {
				isActive = true
				break
			}
		}
		if isActive {
			out = append(out, cloneMessages(turnMsgs)...)
			continue
		}
		summary, hasWork := historycompact.SummarizeTurn(turnItems, 0)
		if !hasWork {
			out = append(out, cloneMessages(turnMsgs)...)
			continue
		}
		summaryMsg := message{
			ID:          "turn-summary:" + span.TurnID,
			Role:        "turn_summary",
			Turn:        span.TurnID,
			Status:      "completed",
			TurnSummary: &summary,
		}
		var replies []message
		emittedSummary := false
		for _, m := range turnMsgs {
			if m.Role == "user" {
				copied := cloneMessage(m)
				if strings.TrimSpace(copied.Turn) == "" {
					copied.Turn = span.TurnID
				}
				out = append(out, copied)
				if !emittedSummary {
					out = append(out, summaryMsg)
					emittedSummary = true
				}
				continue
			}
			if historycompact.IsCollapsibleWorkRole(m.Role) {
				continue
			}
			replies = append(replies, cloneMessage(m))
		}
		if !emittedSummary {
			out = append(out, summaryMsg)
		}
		out = append(out, replies...)
	}
	return out
}

func (r *Router) handleSubagentTurnActivity(id string, p map[string]json.RawMessage) (any, bool, error) {
	var turnID string
	if raw, ok := p["turn_id"]; ok {
		_ = json.Unmarshal(raw, &turnID)
	}
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return nil, true, errors.New("turn_id is required")
	}
	var workspace string
	if raw, ok := p["workspace"]; ok {
		_ = json.Unmarshal(raw, &workspace)
	} else {
		workspace = r.workspace
	}
	ws, err := canonical(workspace)
	if err != nil {
		return nil, true, err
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
	if ws != ref.Workspace {
		r.mu.Unlock()
		return nil, true, errors.New("thread outside workspace")
	}
	r.mu.Unlock()
	// Subagent transcript entries are returned via handleSubagentRead; locate matching turn in parent's subagent view when cached.
	return map[string]any{"thread_id": id, "turn_id": turnID, "messages": []message{}}, true, nil
}
