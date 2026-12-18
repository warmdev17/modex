package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/clientconfig"
)

// TUIConfig holds persistent local Modex TUI layout, chrome, and keybinding preferences
// stored at ~/.config/modex/tui.json.
type TUIConfig = clientconfig.TUIConfig

// DefaultConfigPath returns the per-user Modex TUI config file path (~/.config/modex/tui.json on Linux).
func DefaultConfigPath() string {
	dir := clientconfig.DefaultDir()
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, clientconfig.TUIFileName)
}

func configDirFromPath(configPath string) string {
	clean := strings.TrimSpace(configPath)
	if clean == "" {
		return ""
	}
	return filepath.Dir(filepath.Clean(clean))
}

func loadTUIConfig(path string) TUIConfig {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return clientconfig.DefaultTUIConfig()
	}
	return clientconfig.LoadTUIFile(clean)
}

func saveTUIConfig(path string, cfg TUIConfig) error {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return nil
	}
	return clientconfig.SaveTUIFile(clean, cfg)
}

const (
	tuiAgentsCacheVersion = 1
	tuiAgentsCacheMaxAge  = 7 * 24 * time.Hour
)

var agentsCacheWriteMu sync.Mutex

type cachedAgentEntry struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Ready        bool     `json:"ready"`
	Reason       string   `json:"reason,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

type tuiAgentsCache struct {
	Version     int                `json:"version"`
	UpdatedAt   time.Time          `json:"updated_at"`
	LastAgentID string             `json:"last_agent_id,omitempty"`
	Agents      []cachedAgentEntry `json:"agents"`
}

func agentsCachePath(stateDir string) string {
	clean := strings.TrimSpace(stateDir)
	if clean == "" {
		return ""
	}
	return filepath.Join(clean, "tui-agents-cache.json")
}

func loadAgentsCache(stateDir string) ([]AgentInfo, string) {
	path := agentsCachePath(stateDir)
	if path == "" {
		return nil, ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, ""
	}
	var cache tuiAgentsCache
	if err := json.Unmarshal(raw, &cache); err != nil {
		return nil, ""
	}
	if cache.Version != tuiAgentsCacheVersion || cache.UpdatedAt.IsZero() || time.Since(cache.UpdatedAt) > tuiAgentsCacheMaxAge {
		return nil, ""
	}
	agents := make([]AgentInfo, 0, len(cache.Agents))
	for _, entry := range cache.Agents {
		id := strings.TrimSpace(entry.ID)
		if id == "" {
			continue
		}
		agents = append(agents, AgentInfo{
			ID:           id,
			Label:        strings.TrimSpace(entry.Label),
			Ready:        entry.Ready,
			Reason:       strings.TrimSpace(entry.Reason),
			Capabilities: slices.Clone(entry.Capabilities),
		})
	}
	if len(agents) == 0 {
		return nil, ""
	}
	return agents, strings.TrimSpace(cache.LastAgentID)
}

func saveAgentsCache(stateDir string, agents []AgentInfo, lastAgentID string) error {
	path := agentsCachePath(stateDir)
	if path == "" || len(agents) == 0 {
		return nil
	}
	agentsCacheWriteMu.Lock()
	defer agentsCacheWriteMu.Unlock()
	entries := make([]cachedAgentEntry, 0, len(agents))
	for _, ag := range agents {
		id := strings.TrimSpace(ag.ID)
		if id == "" {
			continue
		}
		entries = append(entries, cachedAgentEntry{
			ID:           id,
			Label:        strings.TrimSpace(ag.Label),
			Ready:        ag.Ready,
			Reason:       strings.TrimSpace(ag.Reason),
			Capabilities: slices.Clone(ag.Capabilities),
		})
	}
	if len(entries) == 0 {
		return nil
	}
	cache := tuiAgentsCache{
		Version:     tuiAgentsCacheVersion,
		UpdatedAt:   time.Now().UTC(),
		LastAgentID: strings.TrimSpace(lastAgentID),
		Agents:      entries,
	}
	return writePrivateJSONFile(filepath.Dir(path), "tui-agents-cache.json.tmp-*", path, cache)
}

func writePrivateJSONFile(dir, pattern, destPath string, v any) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func saveAgentsCacheCmd(stateDir string, agents []AgentInfo, lastAgentID string) tea.Cmd {
	if strings.TrimSpace(stateDir) == "" || len(agents) == 0 {
		return nil
	}
	cloned := make([]AgentInfo, len(agents))
	for i, ag := range agents {
		cloned[i] = ag
		cloned[i].Capabilities = slices.Clone(ag.Capabilities)
	}
	return func() tea.Msg {
		_ = saveAgentsCache(stateDir, cloned, lastAgentID)
		return nil
	}
}

const (
	tuiLastSessionVersion       = 1
	tuiLastSessionMaxWorkspaces = 64
)

type lastSessionFence struct {
	issuedSeq    uint64
	committedSeq uint64
	deletedSeq   map[string]uint64
}

var (
	lastSessionWriteMu sync.Mutex
	lastSessionFences  = make(map[string]*lastSessionFence)
)

type tuiLastSessionEntry struct {
	Kind          string    `json:"kind"` // "thread" or "orch"
	ThreadID      string    `json:"thread_id,omitempty"`
	OrchRunID     string    `json:"orch_run_id,omitempty"`
	Agent         string    `json:"agent,omitempty"`
	Workspace     string    `json:"workspace,omitempty"`
	ExecWorkspace string    `json:"exec_workspace,omitempty"`
	Title         string    `json:"title,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type tuiLastSessionStore struct {
	Version     int                            `json:"version"`
	Last        *tuiLastSessionEntry           `json:"last,omitempty"`
	ByWorkspace map[string]tuiLastSessionEntry `json:"by_workspace,omitempty"`
}

func (e tuiLastSessionEntry) normalizedKind() string {
	if strings.EqualFold(strings.TrimSpace(e.Kind), "orch") {
		return "orch"
	}
	return "thread"
}

func (e tuiLastSessionEntry) valid() bool {
	if e.normalizedKind() == "orch" {
		return strings.TrimSpace(e.OrchRunID) != ""
	}
	return strings.TrimSpace(e.ThreadID) != ""
}

func (e tuiLastSessionEntry) sameTarget(other tuiLastSessionEntry) bool {
	if e.normalizedKind() != other.normalizedKind() {
		return false
	}
	if e.normalizedKind() == "orch" {
		return strings.TrimSpace(e.OrchRunID) == strings.TrimSpace(other.OrchRunID)
	}
	return strings.TrimSpace(e.ThreadID) == strings.TrimSpace(other.ThreadID)
}

func cleanWorkspaceKey(ws string) string {
	clean := strings.TrimSpace(ws)
	if clean == "" {
		return ""
	}
	return filepath.Clean(clean)
}

func lastSessionCachePath(stateDir string) string {
	clean := strings.TrimSpace(stateDir)
	if clean == "" {
		return ""
	}
	return filepath.Join(clean, "tui-last-session.json")
}

func readLastSessionStore(path string) (tuiLastSessionStore, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return tuiLastSessionStore{}, false
	}
	var store tuiLastSessionStore
	if err := json.Unmarshal(raw, &store); err != nil || store.Version != tuiLastSessionVersion {
		return tuiLastSessionStore{}, false
	}
	return store, true
}

func loadLastSession(stateDir, workspace string) *tuiLastSessionEntry {
	path := lastSessionCachePath(stateDir)
	if path == "" {
		return nil
	}
	lastSessionWriteMu.Lock()
	store, ok := readLastSessionStore(path)
	lastSessionWriteMu.Unlock()
	if !ok {
		return nil
	}
	cleanWS := cleanWorkspaceKey(workspace)
	if cleanWS != "" && len(store.ByWorkspace) > 0 {
		if entry, found := store.ByWorkspace[cleanWS]; found && entry.valid() {
			cp := entry
			return &cp
		}
	}
	if store.Last != nil && store.Last.valid() {
		if cleanWS == "" || cleanWorkspaceKey(store.Last.Workspace) == cleanWS {
			cp := *store.Last
			return &cp
		}
	}
	return nil
}

func (e tuiLastSessionEntry) targetID() string {
	if e.normalizedKind() == "orch" {
		return strings.TrimSpace(e.OrchRunID)
	}
	return strings.TrimSpace(e.ThreadID)
}

func lastSessionFenceLocked(path string) *lastSessionFence {
	clean := filepath.Clean(path)
	f, ok := lastSessionFences[clean]
	if !ok {
		f = &lastSessionFence{deletedSeq: make(map[string]uint64)}
		lastSessionFences[clean] = f
	}
	return f
}

func nextLastSessionWriteTicket(path string) uint64 {
	lastSessionWriteMu.Lock()
	defer lastSessionWriteMu.Unlock()
	f := lastSessionFenceLocked(path)
	f.issuedSeq++
	return f.issuedSeq
}

func saveLastSession(stateDir string, entry tuiLastSessionEntry) error {
	return saveLastSessionWithTicket(stateDir, entry, 0)
}

func saveLastSessionWithTicket(stateDir string, entry tuiLastSessionEntry, ticket uint64) error {
	path := lastSessionCachePath(stateDir)
	if path == "" || !entry.valid() {
		return nil
	}
	entry.Kind = entry.normalizedKind()
	entry.ThreadID = strings.TrimSpace(entry.ThreadID)
	entry.OrchRunID = strings.TrimSpace(entry.OrchRunID)
	entry.Agent = strings.TrimSpace(entry.Agent)
	entry.Workspace = cleanWorkspaceKey(entry.Workspace)
	entry.ExecWorkspace = cleanWorkspaceKey(entry.ExecWorkspace)
	entry.Title = strings.TrimSpace(entry.Title)
	if entry.UpdatedAt.IsZero() {
		entry.UpdatedAt = time.Now().UTC()
	}

	lastSessionWriteMu.Lock()
	defer lastSessionWriteMu.Unlock()

	f := lastSessionFenceLocked(path)
	if ticket == 0 {
		f.issuedSeq++
		ticket = f.issuedSeq
	} else {
		if ticket <= f.committedSeq {
			return nil
		}
		if id := entry.targetID(); id != "" && ticket <= f.deletedSeq[id] {
			return nil
		}
	}

	store, ok := readLastSessionStore(path)
	if !ok {
		store = tuiLastSessionStore{Version: tuiLastSessionVersion}
	}
	if store.ByWorkspace == nil {
		store.ByWorkspace = make(map[string]tuiLastSessionEntry)
	}
	lastCopy := entry
	store.Last = &lastCopy
	if entry.Workspace != "" {
		store.ByWorkspace[entry.Workspace] = entry
		for len(store.ByWorkspace) > tuiLastSessionMaxWorkspaces {
			var oldestKey string
			var oldestTime time.Time
			for k, v := range store.ByWorkspace {
				if k == entry.Workspace {
					continue
				}
				if oldestKey == "" || v.UpdatedAt.Before(oldestTime) {
					oldestKey = k
					oldestTime = v.UpdatedAt
				}
			}
			if oldestKey == "" {
				break
			}
			delete(store.ByWorkspace, oldestKey)
		}
	}
	if err := writePrivateJSONFile(filepath.Dir(path), "tui-last-session.json.tmp-*", path, store); err != nil {
		return err
	}
	if ticket > f.committedSeq {
		f.committedSeq = ticket
	}
	return nil
}

func clearLastSessionForIDs(stateDir string, ids []string) error {
	path := lastSessionCachePath(stateDir)
	if path == "" || len(ids) == 0 {
		return nil
	}
	drop := make(map[string]bool, len(ids))
	for _, id := range ids {
		if clean := strings.TrimSpace(id); clean != "" {
			drop[clean] = true
		}
	}
	if len(drop) == 0 {
		return nil
	}

	lastSessionWriteMu.Lock()
	defer lastSessionWriteMu.Unlock()

	f := lastSessionFenceLocked(path)
	f.issuedSeq++
	seq := f.issuedSeq
	for id := range drop {
		if seq > f.deletedSeq[id] {
			f.deletedSeq[id] = seq
		}
	}

	store, ok := readLastSessionStore(path)
	if !ok {
		return nil
	}
	changed := false
	if store.Last != nil && (drop[strings.TrimSpace(store.Last.ThreadID)] || drop[strings.TrimSpace(store.Last.OrchRunID)]) {
		store.Last = nil
		changed = true
	}
	for ws, entry := range store.ByWorkspace {
		if drop[strings.TrimSpace(entry.ThreadID)] || drop[strings.TrimSpace(entry.OrchRunID)] {
			delete(store.ByWorkspace, ws)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return writePrivateJSONFile(filepath.Dir(path), "tui-last-session.json.tmp-*", path, store)
}

func saveLastSessionCmd(stateDir string, entry tuiLastSessionEntry) tea.Cmd {
	path := lastSessionCachePath(stateDir)
	if path == "" || !entry.valid() {
		return nil
	}
	ticket := nextLastSessionWriteTicket(path)
	return func() tea.Msg {
		_ = saveLastSessionWithTicket(stateDir, entry, ticket)
		return nil
	}
}
