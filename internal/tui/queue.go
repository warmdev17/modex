package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const maxTUIFollowUpQueue = 10

type tuiFollowUpQueue struct {
	items  []string
	paused bool
}

func (m *Model) ensureFollowUpQueues() map[string]*tuiFollowUpQueue {
	if m.followUpQueues == nil {
		m.followUpQueues = make(map[string]*tuiFollowUpQueue)
	}
	return m.followUpQueues
}

func (m *Model) enqueueFollowUp(threadID, raw string) (int, error) {
	tid := strings.TrimSpace(threadID)
	if tid == "" {
		return 0, fmt.Errorf("open a conversation first to queue follow-up prompts")
	}
	text := strings.TrimSpace(raw)
	if text == "" {
		return 0, fmt.Errorf("follow-up prompt cannot be empty")
	}
	queues := m.ensureFollowUpQueues()
	q := queues[tid]
	if q == nil {
		q = &tuiFollowUpQueue{}
		queues[tid] = q
	}
	if len(q.items) >= maxTUIFollowUpQueue {
		return len(q.items), fmt.Errorf("follow-up queue is full (max %d)", maxTUIFollowUpQueue)
	}
	q.items = append(q.items, text)
	return len(q.items), nil
}

func (m *Model) dequeueFollowUp(threadID string) (string, bool) {
	tid := strings.TrimSpace(threadID)
	if tid == "" || m.followUpQueues == nil {
		return "", false
	}
	q := m.followUpQueues[tid]
	if q == nil || len(q.items) == 0 {
		return "", false
	}
	head := q.items[0]
	if len(q.items) == 1 {
		delete(m.followUpQueues, tid)
	} else {
		q.items = q.items[1:]
	}
	return head, true
}

func (m *Model) pauseFollowUpQueue(threadID string) {
	tid := strings.TrimSpace(threadID)
	if tid == "" || m.followUpQueues == nil {
		return
	}
	if q := m.followUpQueues[tid]; q != nil && len(q.items) > 0 {
		q.paused = true
	}
}

func (m *Model) setFollowUpPaused(threadID string, paused bool) bool {
	tid := strings.TrimSpace(threadID)
	if tid == "" || m.followUpQueues == nil {
		return false
	}
	q := m.followUpQueues[tid]
	if q == nil || len(q.items) == 0 {
		return false
	}
	q.paused = paused
	return true
}

func (m *Model) clearFollowUpQueue(threadID string) int {
	tid := strings.TrimSpace(threadID)
	if tid == "" || m.followUpQueues == nil {
		return 0
	}
	q := m.followUpQueues[tid]
	if q == nil {
		return 0
	}
	n := len(q.items)
	delete(m.followUpQueues, tid)
	return n
}

func (m *Model) hasRunnableFollowUp(threadID string) bool {
	tid := strings.TrimSpace(threadID)
	if tid == "" || m.followUpQueues == nil {
		return false
	}
	q := m.followUpQueues[tid]
	return q != nil && len(q.items) > 0 && !q.paused
}

func (m *Model) followUpQueueSummary(threadID string) string {
	tid := strings.TrimSpace(threadID)
	if tid == "" || m.followUpQueues == nil {
		return "Queue is empty"
	}
	q := m.followUpQueues[tid]
	if q == nil || len(q.items) == 0 {
		return "Queue is empty"
	}
	state := "armed"
	if q.paused {
		state = "paused"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Queue (%d, %s):", len(q.items), state)
	for i, item := range q.items {
		preview := strings.ReplaceAll(item, "\n", " ")
		if len(preview) > 64 {
			preview = preview[:64] + "…"
		}
		fmt.Fprintf(&b, " [%d] %s", i+1, preview)
	}
	return b.String()
}

func (m *Model) dispatchQueuedFollowUp(threadID string) tea.Cmd {
	tid := strings.TrimSpace(threadID)
	if tid == "" || tid != m.threadID || m.activeOrchRunID != "" {
		return nil
	}
	if m.isBusy() || m.stoppingTurn || len(m.decisions) > 0 {
		return nil
	}
	text, ok := m.dequeueFollowUp(tid)
	if !ok {
		return nil
	}
	if q := m.followUpQueues[tid]; q != nil {
		q.paused = false
	}
	m.messages = append(m.messages, ChatMessage{
		Role:      "user",
		Text:      text,
		CreatedAt: time.Now(),
	})
	m.pendingTurn = true
	m.turnStartedAt = time.Now()
	m.scrollOffset = 0
	return tea.Batch(m.ensureSpinnerCmd(), m.sendPromptCmd(text, nil))
}

func (m *Model) handleQueueSlash(arg string) (tea.Model, tea.Cmd) {
	if m.activeOrchRunID != "" {
		m.setErrorToast("Follow-up queue is unavailable inside an orchestrator run")
		return m, nil
	}
	tid := strings.TrimSpace(m.threadID)
	if tid == "" {
		m.setErrorToast("Open a conversation first to use /queue")
		return m, nil
	}
	trimmed := strings.TrimSpace(arg)
	if trimmed == "" || strings.EqualFold(trimmed, "list") {
		summary := m.followUpQueueSummary(tid)
		m.setToast(summary)
		return m, nil
	}
	lower := strings.ToLower(trimmed)
	switch lower {
	case "clear":
		n := m.clearFollowUpQueue(tid)
		if n == 0 {
			m.setToast("Queue is already empty")
		} else {
			m.setToast(fmt.Sprintf("Cleared %d queued prompt(s)", n))
		}
		return m, nil
	case "pause":
		if !m.setFollowUpPaused(tid, true) {
			m.setToast("Queue is empty")
		} else {
			m.setToast("Paused follow-up queue")
		}
		return m, nil
	case "resume":
		if !m.setFollowUpPaused(tid, false) {
			m.setToast("Queue is empty")
		} else {
			m.setToast("Resumed follow-up queue")
		}
		return m, nil
	case "send":
		if m.isBusy() || m.stoppingTurn || len(m.decisions) > 0 {
			m.setErrorToast("Cannot send queued prompt while turn is busy or awaiting decision")
			return m, nil
		}
		cmd := m.dispatchQueuedFollowUp(tid)
		if cmd == nil {
			m.setToast("Queue is empty")
			return m, nil
		}
		return m, cmd
	}
	text := trimmed
	if strings.HasPrefix(lower, "add ") {
		text = strings.TrimSpace(trimmed[4:])
	}
	n, err := m.enqueueFollowUp(tid, text)
	if err != nil {
		m.setErrorToast(err.Error())
		return m, nil
	}
	m.setToast(fmt.Sprintf("Queued #%d after current turn (/queue list|send|pause|clear)", n))
	return m, nil
}
