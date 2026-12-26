package tui

import (
	"encoding/json"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *Model) isPinnedThread(id string) bool {
	tid := strings.TrimSpace(id)
	if tid == "" {
		return false
	}
	return slices.Contains(m.pinnedThreads, tid)
}

func (m *Model) togglePinThread(id string) (bool, error) {
	tid := strings.TrimSpace(id)
	if tid == "" {
		return false, nil
	}
	const maxPinnedThreads = 50
	alreadyPinned := slices.Contains(m.pinnedThreads, tid)
	var next []string
	if alreadyPinned {
		for _, existing := range m.pinnedThreads {
			if existing != tid {
				next = append(next, existing)
			}
		}
	} else {
		next = make([]string, 0, min(len(m.pinnedThreads)+1, maxPinnedThreads))
		next = append(next, tid)
		for _, existing := range m.pinnedThreads {
			if existing != tid && len(next) < maxPinnedThreads {
				next = append(next, existing)
			}
		}
	}
	if m.cfgStore != nil && m.cfgStore.Dir() != "" {
		payload := next
		if payload == nil {
			payload = []string{}
		}
		raw, err := json.Marshal(struct {
			PinnedThreads []string `json:"pinned_threads"`
		}{PinnedThreads: payload})
		if err != nil {
			return false, err
		}
		saved, err := m.cfgStore.MergeDesktopJSON(raw)
		if err != nil {
			return false, err
		}
		next = saved.PinnedThreads
	}
	m.pinnedThreads = next
	return !alreadyPinned, nil
}

func (m *Model) sortPinnedVisibleSessions(vis []SessionItem) []SessionItem {
	if len(m.pinnedThreads) == 0 || len(vis) <= 1 {
		return vis
	}
	order := make(map[string]int, len(m.pinnedThreads))
	for i, id := range m.pinnedThreads {
		if _, exists := order[id]; !exists {
			order[id] = i
		}
	}
	pinned := make([]SessionItem, 0, len(order))
	rest := make([]SessionItem, 0, len(vis))
	for _, s := range vis {
		if _, ok := order[s.ID]; ok {
			pinned = append(pinned, s)
		} else {
			rest = append(rest, s)
		}
	}
	if len(pinned) == 0 {
		return vis
	}
	slices.SortStableFunc(pinned, func(a, b SessionItem) int {
		return order[a.ID] - order[b.ID]
	})
	return append(pinned, rest...)
}

func (m *Model) handlePinSlash() (tea.Model, tea.Cmd) {
	if m.activeOrchRunID != "" {
		m.setErrorToast("Cannot pin an orchestrator run")
		return m, nil
	}
	tid := strings.TrimSpace(m.threadID)
	if tid == "" {
		m.setErrorToast("Open a conversation first to pin or unpin it")
		return m, nil
	}
	pinned, err := m.togglePinThread(tid)
	if err != nil {
		m.setErrorToast("Could not save pinned state: " + err.Error())
		return m, nil
	}
	if pinned {
		m.setToast("Pinned conversation (synced with Desktop)")
	} else {
		m.setToast("Unpinned conversation")
	}
	return m, nil
}
