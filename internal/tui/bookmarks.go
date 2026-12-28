package tui

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/remotehub"
)

const (
	bookmarksFileName     = "bookmarks.json"
	bookmarksStoreVersion = 1
	maxBookmarksPerHost   = 200
	maxBookmarkSnippetLen = 240
	maxBookmarkFileBytes  = 2 << 20
)

var bookmarksWriteMu sync.Mutex

// BookmarkEntry represents a persisted message bookmark scoped to a host key.
type BookmarkEntry struct {
	ID          string `json:"id"`
	ThreadID    string `json:"threadId"`
	MessageID   string `json:"messageId"`
	Role        string `json:"role,omitempty"`
	Snippet     string `json:"snippet"`
	ThreadTitle string `json:"threadTitle,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
}

type bookmarkStorePayload struct {
	Version int                        `json:"version"`
	Hosts   map[string][]BookmarkEntry `json:"hosts"`
}

func normalizeBookmarkHostKey(hostKey string) string {
	clean := strings.TrimSpace(hostKey)
	if clean == "" {
		return remotehub.LocalProfileID
	}
	return clean
}

func makeBookmarkID(threadID, messageID string) string {
	return fmt.Sprintf("%d:%s:%s", len(threadID), threadID, messageID)
}

func normalizeBookmarkSnippet(raw string) string {
	collapsed := strings.Join(strings.Fields(hubclient.SanitizeTerminalText(raw)), " ")
	if utf8.RuneCountInString(collapsed) <= maxBookmarkSnippetLen {
		return collapsed
	}
	return singleLineTruncate(collapsed, maxBookmarkSnippetLen)
}

func normalizeBookmarkList(entries []BookmarkEntry) []BookmarkEntry {
	if len(entries) == 0 {
		return nil
	}
	byID := make(map[string]BookmarkEntry, len(entries))
	for _, raw := range entries {
		tid := strings.TrimSpace(raw.ThreadID)
		mid := strings.TrimSpace(raw.MessageID)
		if tid == "" || mid == "" {
			continue
		}
		id := makeBookmarkID(tid, mid)
		clean := BookmarkEntry{
			ID:          id,
			ThreadID:    tid,
			MessageID:   mid,
			Role:        strings.TrimSpace(raw.Role),
			Snippet:     normalizeBookmarkSnippet(raw.Snippet),
			ThreadTitle: strings.TrimSpace(raw.ThreadTitle),
			CreatedAt:   raw.CreatedAt,
		}
		if prev, exists := byID[id]; !exists || clean.CreatedAt >= prev.CreatedAt {
			byID[id] = clean
		}
	}
	if len(byID) == 0 {
		return nil
	}
	out := make([]BookmarkEntry, 0, len(byID))
	for _, entry := range byID {
		out = append(out, entry)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > maxBookmarksPerHost {
		out = out[:maxBookmarksPerHost]
	}
	return out
}

func (m *Model) bookmarksFilePath() string {
	if m == nil {
		return ""
	}
	if dir := strings.TrimSpace(m.opts.StateDir); dir != "" {
		return filepath.Join(dir, bookmarksFileName)
	}
	if m.cfgStore != nil {
		if dir := strings.TrimSpace(m.cfgStore.Dir()); dir != "" {
			return filepath.Join(dir, bookmarksFileName)
		}
	}
	return ""
}

func readBookmarkStore(path string) (bookmarkStorePayload, error) {
	empty := bookmarkStorePayload{Version: bookmarksStoreVersion, Hosts: map[string][]BookmarkEntry{}}
	if path == "" {
		return empty, nil
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return empty, nil
		}
		return empty, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxBookmarkFileBytes+1))
	if err != nil {
		return empty, err
	}
	if len(raw) > maxBookmarkFileBytes {
		return empty, fmt.Errorf("bookmarks file exceeds %d byte limit", maxBookmarkFileBytes)
	}
	var payload bookmarkStorePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return empty, err
	}
	if payload.Version != bookmarksStoreVersion || payload.Hosts == nil {
		return empty, fmt.Errorf("invalid bookmarks store format or version %d", payload.Version)
	}
	cleaned := make(map[string][]BookmarkEntry, len(payload.Hosts))
	for hostKey, list := range payload.Hosts {
		norm := normalizeBookmarkList(list)
		if len(norm) > 0 {
			cleaned[normalizeBookmarkHostKey(hostKey)] = norm
		}
	}
	return bookmarkStorePayload{Version: bookmarksStoreVersion, Hosts: cleaned}, nil
}

func writeBookmarkStore(path string, payload bookmarkStorePayload) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	payload.Version = bookmarksStoreVersion
	if payload.Hosts == nil {
		payload.Hosts = map[string][]BookmarkEntry{}
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic0600(path, data)
}

func (m *Model) loadBookmarksForActiveHost() []BookmarkEntry {
	if m == nil {
		return nil
	}
	hostKey := normalizeBookmarkHostKey(m.notifHostKey())
	path := m.bookmarksFilePath()
	if path == "" {
		if m.bookmarksByHost == nil {
			return nil
		}
		list := m.bookmarksByHost[hostKey]
		out := make([]BookmarkEntry, len(list))
		copy(out, list)
		return out
	}
	store, err := readBookmarkStore(path)
	if err != nil {
		return nil
	}
	list := store.Hosts[hostKey]
	if m.bookmarksByHost == nil {
		m.bookmarksByHost = make(map[string][]BookmarkEntry)
	}
	if m.bookmarksLoadedByHost == nil {
		m.bookmarksLoadedByHost = make(map[string]bool)
	}
	m.bookmarksByHost[hostKey] = list
	m.bookmarksLoadedByHost[hostKey] = true
	out := make([]BookmarkEntry, len(list))
	copy(out, list)
	return out
}

func (m *Model) saveBookmarksForActiveHost(entries []BookmarkEntry) error {
	if m == nil {
		return nil
	}
	hostKey := normalizeBookmarkHostKey(m.notifHostKey())
	norm := normalizeBookmarkList(entries)
	path := m.bookmarksFilePath()
	if path != "" {
		bookmarksWriteMu.Lock()
		defer bookmarksWriteMu.Unlock()
		store, err := readBookmarkStore(path)
		if err != nil {
			return err
		}
		if len(norm) == 0 {
			delete(store.Hosts, hostKey)
		} else {
			store.Hosts[hostKey] = norm
		}
		if err := writeBookmarkStore(path, store); err != nil {
			return err
		}
	}
	if m.bookmarksByHost == nil {
		m.bookmarksByHost = make(map[string][]BookmarkEntry)
	}
	if m.bookmarksLoadedByHost == nil {
		m.bookmarksLoadedByHost = make(map[string]bool)
	}
	m.bookmarksLoadedByHost[hostKey] = true
	if len(norm) == 0 {
		delete(m.bookmarksByHost, hostKey)
	} else {
		m.bookmarksByHost[hostKey] = norm
	}
	return nil
}

func (m *Model) addBookmarkEntry(entry BookmarkEntry) error {
	if entry.CreatedAt <= 0 {
		entry.CreatedAt = time.Now().UnixMilli()
	}
	current := m.loadBookmarksForActiveHost()
	return m.saveBookmarksForActiveHost(append([]BookmarkEntry{entry}, current...))
}

func (m *Model) removeBookmarkByID(threadID, messageID string) (bool, error) {
	tid := strings.TrimSpace(threadID)
	mid := strings.TrimSpace(messageID)
	if tid == "" || mid == "" {
		return false, nil
	}
	targetID := makeBookmarkID(tid, mid)
	current := m.loadBookmarksForActiveHost()
	next := make([]BookmarkEntry, 0, len(current))
	removed := false
	for _, b := range current {
		if b.ID == targetID {
			removed = true
			continue
		}
		next = append(next, b)
	}
	if !removed {
		return false, nil
	}
	return true, m.saveBookmarksForActiveHost(next)
}

func (m *Model) toggleBookmarkEntry(entry BookmarkEntry) (bool, error) {
	tid := strings.TrimSpace(entry.ThreadID)
	mid := strings.TrimSpace(entry.MessageID)
	if tid == "" || mid == "" {
		return false, nil
	}
	targetID := makeBookmarkID(tid, mid)
	current := m.loadBookmarksForActiveHost()
	for _, b := range current {
		if b.ID == targetID {
			_, err := m.removeBookmarkByID(tid, mid)
			return false, err
		}
	}
	return true, m.addBookmarkEntry(entry)
}

func (m *Model) pruneBookmarksForThreads(threadIDs []string) error {
	if m == nil || len(threadIDs) == 0 {
		return nil
	}
	drop := make(map[string]bool, len(threadIDs))
	for _, id := range threadIDs {
		if clean := strings.TrimSpace(id); clean != "" {
			drop[clean] = true
		}
	}
	if len(drop) == 0 {
		return nil
	}
	current := m.loadBookmarksForActiveHost()
	if len(current) == 0 {
		return nil
	}
	kept := make([]BookmarkEntry, 0, len(current))
	removed := false
	for _, b := range current {
		if drop[b.ThreadID] {
			removed = true
			continue
		}
		kept = append(kept, b)
	}
	if !removed {
		return nil
	}
	return m.saveBookmarksForActiveHost(kept)
}

func (m *Model) resolveBookmarkTarget(explicitMsgID string) (BookmarkEntry, bool) {
	tid := strings.TrimSpace(m.threadID)
	if tid == "" || len(m.messages) == 0 {
		return BookmarkEntry{}, false
	}
	wantID := strings.TrimSpace(explicitMsgID)
	threadTitle := firstNonEmpty(m.sessionTitleByID(tid), m.activeSessionTitle())
	pick := func(idx int) BookmarkEntry {
		cm := m.messages[idx]
		mid := strings.TrimSpace(cm.ID)
		if mid == "" {
			mid = fmt.Sprintf("msg-%d", idx)
		}
		snippet := cm.Text
		if strings.TrimSpace(snippet) == "" && len(cm.Tools) > 0 {
			snippet = firstNonEmpty(cm.Tools[0].Title, cm.Tools[0].Kind)
		}
		return BookmarkEntry{
			ID:          makeBookmarkID(tid, mid),
			ThreadID:    tid,
			MessageID:   mid,
			Role:        cm.Role,
			Snippet:     normalizeBookmarkSnippet(snippet),
			ThreadTitle: threadTitle,
			CreatedAt:   time.Now().UnixMilli(),
		}
	}
	if wantID != "" {
		for i := len(m.messages) - 1; i >= 0; i-- {
			if strings.TrimSpace(m.messages[i].ID) == wantID || fmt.Sprintf("msg-%d", i) == wantID {
				return pick(i), true
			}
		}
		return BookmarkEntry{}, false
	}
	// Prefer latest non-empty assistant reply, then latest non-empty message.
	for i := len(m.messages) - 1; i >= 0; i-- {
		if m.messages[i].Role == "assistant" && strings.TrimSpace(m.messages[i].Text) != "" {
			return pick(i), true
		}
	}
	for i := len(m.messages) - 1; i >= 0; i-- {
		if strings.TrimSpace(m.messages[i].Text) != "" || len(m.messages[i].Tools) > 0 {
			return pick(i), true
		}
	}
	return BookmarkEntry{}, false
}

func (m *Model) openBookmarksOverlay() {
	m.pendingResume = false
	m.overlay = OverlayBookmarks
	m.ovFilter = ""
	m.ovSelected = 0
	_ = m.loadBookmarksForActiveHost()
}

func (m *Model) bookmarkOverlayTitle() string {
	count := len(m.bookmarksForActiveHostCached())
	return fmt.Sprintf("Bookmarks (%d/%d) · Enter jump · d/x del · Esc close", count, maxBookmarksPerHost)
}

func (m *Model) bookmarksForActiveHostCached() []BookmarkEntry {
	hostKey := normalizeBookmarkHostKey(m.notifHostKey())
	if m.bookmarksByHost == nil {
		return nil
	}
	return m.bookmarksByHost[hostKey]
}

func (m *Model) bookmarkOverlayOptions() []PickerOption {
	list := m.bookmarksForActiveHostCached()
	if len(list) == 0 && !m.bookmarksLoadedByHost[normalizeBookmarkHostKey(m.notifHostKey())] {
		list = m.loadBookmarksForActiveHost()
	}
	if len(list) == 0 {
		return []PickerOption{{
			ID:       "bm-empty",
			Title:    "No bookmarks saved for this host yet",
			Subtitle: "Run /bookmark add or /bookmark toggle inside a conversation",
			Badge:    "empty",
			Disabled: true,
		}}
	}
	now := time.Now()
	query := strings.TrimSpace(m.ovFilter)
	var opts []PickerOption
	for _, b := range list {
		title := firstNonEmpty(b.ThreadTitle, b.ThreadID)
		if query != "" && !includesNormalizedSearch(title+" "+b.Snippet+" "+b.Role, query) {
			continue
		}
		badge := firstNonEmpty(b.Role, "msg")
		if rel := formatRelativeTime(b.CreatedAt, now); rel != "" {
			badge += " · " + rel
		}
		opts = append(opts, PickerOption{
			ID:          "bm:" + b.ID,
			Title:       "★ " + title,
			Subtitle:    b.Snippet,
			Badge:       badge,
			PayloadText: b.ThreadID + "\x00" + b.MessageID,
		})
	}
	if len(opts) == 0 {
		return []PickerOption{{
			ID:       "bm-no-match",
			Title:    "No bookmarks match filter",
			Subtitle: "Backspace to clear filter",
			Badge:    "0",
			Disabled: true,
		}}
	}
	return opts
}

func (m *Model) handleBookmarkSlash(arg string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(arg)
	sub := "list"
	msgArg := ""
	if len(fields) > 0 {
		sub = strings.ToLower(fields[0])
		if len(fields) > 1 {
			msgArg = strings.Join(fields[1:], " ")
		}
	}
	switch sub {
	case "list", "ls", "show":
		m.openBookmarksOverlay()
		return m, nil
	case "add", "save":
		entry, ok := m.resolveBookmarkTarget(msgArg)
		if !ok {
			m.setErrorToast("No matching message in the active conversation to bookmark")
			return m, nil
		}
		if err := m.addBookmarkEntry(entry); err != nil {
			m.setErrorToast("Failed to save bookmark: " + hubclient.SanitizeTerminalText(err.Error()))
			return m, nil
		}
		m.setToast("Bookmarked message (" + entry.MessageID + ")")
		return m, nil
	case "remove", "rm", "del", "delete":
		tid := strings.TrimSpace(m.threadID)
		if tid == "" {
			m.setErrorToast("Open a conversation or press d/x inside /bookmark list")
			return m, nil
		}
		targetMsgID := strings.TrimSpace(msgArg)
		if targetMsgID == "" {
			for _, b := range m.loadBookmarksForActiveHost() {
				if b.ThreadID == tid {
					targetMsgID = b.MessageID
					break
				}
			}
		}
		if targetMsgID == "" {
			if entry, ok := m.resolveBookmarkTarget(""); ok {
				targetMsgID = entry.MessageID
			}
		}
		removed, err := m.removeBookmarkByID(tid, targetMsgID)
		if err != nil {
			m.setErrorToast("Failed to remove bookmark: " + hubclient.SanitizeTerminalText(err.Error()))
			return m, nil
		}
		if !removed {
			m.setToast("Bookmark not found for active conversation")
			return m, nil
		}
		m.setToast("Removed bookmark (" + targetMsgID + ")")
		return m, nil
	case "toggle":
		entry, ok := m.resolveBookmarkTarget(msgArg)
		if !ok {
			m.setErrorToast("No matching message in the active conversation to bookmark")
			return m, nil
		}
		added, err := m.toggleBookmarkEntry(entry)
		if err != nil {
			m.setErrorToast("Failed to update bookmark: " + hubclient.SanitizeTerminalText(err.Error()))
			return m, nil
		}
		if added {
			m.setToast("Bookmarked message (" + entry.MessageID + ")")
		} else {
			m.setToast("Removed bookmark (" + entry.MessageID + ")")
		}
		return m, nil
	default:
		m.setErrorToast("Usage: /bookmark [list|add [msgId]|remove [msgId]|toggle [msgId]]")
		return m, nil
	}
}

func (m *Model) deleteSelectedBookmark(chosen PickerOption) {
	if !strings.HasPrefix(chosen.ID, "bm:") {
		return
	}
	parts := strings.SplitN(chosen.PayloadText, "\x00", 2)
	if len(parts) != 2 {
		return
	}
	removed, err := m.removeBookmarkByID(parts[0], parts[1])
	if err != nil {
		m.setErrorToast("Failed to remove bookmark: " + hubclient.SanitizeTerminalText(err.Error()))
		return
	}
	if removed {
		m.setToast("Removed bookmark")
	}
	nextItems := m.bookmarkOverlayOptions()
	if m.ovSelected >= len(nextItems) {
		m.ovSelected = max(0, len(nextItems)-1)
	}
}
