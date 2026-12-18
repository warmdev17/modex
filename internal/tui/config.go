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
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, "tui-agents-cache.json.tmp-*")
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
	if err := os.Rename(tmpPath, path); err != nil {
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
