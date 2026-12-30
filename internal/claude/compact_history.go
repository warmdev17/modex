package claude

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/warmdev/modex/internal/historycompact"
)

func claudeMessagesToCompactItems(msgs []message) []historycompact.Item {
	items := make([]historycompact.Item, len(msgs))
	for i, m := range msgs {
		var diffs, paths []string
		for _, ch := range m.Changes {
			if ch.Path != "" {
				paths = append(paths, ch.Path)
			}
			if ch.Diff != "" {
				diffs = append(diffs, ch.Diff)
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
			Status:          m.Status,
			ExitCode:        m.ExitCode,
			TurnID:          m.Turn,
			DurationMs:      m.DurationMs,
			Diffs:           diffs,
			FilePaths:       paths,
			Query:           m.Query,
			AttachmentNames: attNames,
		}
	}
	return items
}

func cloneSingleMessage(m message) message {
	return cloneMessages([]message{m})[0]
}

func compactClaudeTurns(msgs []message, items []historycompact.Item, turns []historycompact.TurnSpan, activeTurnID string) []message {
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
				copied := cloneSingleMessage(m)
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
			replies = append(replies, cloneSingleMessage(m))
		}
		if !emittedSummary {
			out = append(out, summaryMsg)
		}
		out = append(out, replies...)
	}
	return out
}

func (r *Router) handleThreadTurnActivity(_ context.Context, c *chat, p map[string]json.RawMessage) (any, bool, error) {
	var turnID string
	if raw, ok := p["turn_id"]; ok {
		_ = json.Unmarshal(raw, &turnID)
	}
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return nil, true, errors.New("turn_id is required")
	}
	r.syncTranscriptFromDisk(c)
	r.mu.Lock()
	defer r.mu.Unlock()
	msgs := make([]message, 0, len(c.messages)+len(c.activeMsgs))
	msgs = append(msgs, c.messages...)
	if c.active != "" && len(c.activeMsgs) > 0 {
		msgs = append(msgs, c.activeMsgs...)
	}
	items := claudeMessagesToCompactItems(msgs)
	turns := historycompact.PartitionTurns(items)
	start, end, ok := historycompact.FindTurnActivityIndices(turns, items, turnID)
	work := []message{}
	if ok {
		for _, m := range msgs[start:end] {
			if historycompact.IsCollapsibleWorkRole(m.Role) {
				work = append(work, cloneSingleMessage(m))
			}
		}
	}
	return map[string]any{"thread_id": c.ID, "turn_id": turnID, "messages": work}, true, nil
}
