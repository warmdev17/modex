package conversation

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxRecords = 4096
	maxStoreFileBytes = 16 << 20
	idPrefix          = "conv_"
)

// ExecutionBinding links a provider-native session execution underneath a
// provider-neutral Conversation (supporting future cross-provider handoffs and
// Pro multi-agent orchestration without migrating conversation identity).
type ExecutionBinding struct {
	ExecID       string `json:"exec_id"`
	Runtime      string `json:"runtime"`
	NativeID     string `json:"native_id"`
	Role         string `json:"role"`
	ParentExecID string `json:"parent_exec_id,omitempty"`
	Worktree     string `json:"worktree,omitempty"`
	Status       string `json:"status,omitempty"`
}

// Conversation is the user-visible task identity decoupling Modex chats from
// any single provider's session ID.
type Conversation struct {
	ID             string             `json:"id"`
	LegacyID       string             `json:"legacy_id,omitempty"`
	Workspace      string             `json:"workspace,omitempty"`
	Title          string             `json:"title,omitempty"`
	PrimaryRuntime string             `json:"primary_runtime,omitempty"`
	Archived       bool               `json:"archived,omitempty"`
	CreatedAt      int64              `json:"created_at"`
	UpdatedAt      int64              `json:"updated_at"`
	Executions     []ExecutionBinding `json:"executions,omitempty"`
}

// Store persists neutral conversations and maintains a zero-loss bidirectional
// alias bridge to legacy provider-prefixed/Codex thread IDs.
type Store struct {
	mu           sync.Mutex
	path         string
	maxRecords   int
	byID         map[string]Conversation
	legacyToConv map[string]string
}

// Open loads or initializes conversations.json inside a private stateDir.
func Open(stateDir string) (*Store, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, errors.New("conversation state directory is required")
	}
	if err := validatePrivateDir(stateDir); err != nil {
		return nil, err
	}
	s := &Store{
		path:         filepath.Join(stateDir, "conversations.json"),
		maxRecords:   defaultMaxRecords,
		byID:         map[string]Conversation{},
		legacyToConv: map[string]string{},
	}
	f, err := openPrivateFile(s.path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxStoreFileBytes+1))
	if err != nil || len(raw) > maxStoreFileBytes {
		return nil, errors.New("invalid conversation store")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return s, nil
	}
	var records []Conversation
	if err := json.Unmarshal(raw, &records); err != nil {
		return nil, errors.New("invalid conversation store JSON")
	}
	for _, rec := range records {
		if !strings.HasPrefix(rec.ID, idPrefix) || len(rec.ID) > 128 {
			continue
		}
		s.byID[rec.ID] = rec
		if rec.LegacyID != "" {
			s.legacyToConv[rec.LegacyID] = rec.ID
		}
	}
	return s, nil
}

func newConversationID() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return idPrefix + hex.EncodeToString(b[:]), nil
}

func cloneConversation(c Conversation) Conversation {
	if len(c.Executions) > 0 {
		c.Executions = append([]ExecutionBinding(nil), c.Executions...)
	}
	return c
}

// EnsureForThread lazily creates or refreshes a neutral Conversation bound to a
// legacy/wire thread ID without ever rotating the neutral ID of an existing thread.
func (s *Store) EnsureForThread(legacyID, runtimeID, workspace, title string) (Conversation, error) {
	if s == nil || strings.TrimSpace(legacyID) == "" {
		return Conversation{}, errors.New("thread id is required")
	}
	now := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	if convID, ok := s.legacyToConv[legacyID]; ok {
		if rec, exists := s.byID[convID]; exists {
			changed := false
			if runtimeID != "" && rec.PrimaryRuntime == "" {
				rec.PrimaryRuntime = runtimeID
				changed = true
			}
			if workspace != "" && rec.Workspace == "" {
				rec.Workspace = workspace
				changed = true
			}
			if trimmed := strings.TrimSpace(title); trimmed != "" && rec.Title != trimmed {
				rec.Title = trimmed
				changed = true
			}
			if changed {
				rec.UpdatedAt = now
				s.byID[convID] = rec
				_ = s.saveLocked()
			}
			return cloneConversation(rec), nil
		}
	}
	id, err := newConversationID()
	if err != nil {
		return Conversation{}, err
	}
	rec := Conversation{
		ID:             id,
		LegacyID:       legacyID,
		Workspace:      workspace,
		Title:          strings.TrimSpace(title),
		PrimaryRuntime: runtimeID,
		CreatedAt:      now,
		UpdatedAt:      now,
		Executions: []ExecutionBinding{{
			ExecID:   "primary",
			Runtime:  runtimeID,
			NativeID: legacyID,
			Role:     "primary",
		}},
	}
	s.byID[id] = rec
	s.legacyToConv[legacyID] = id
	s.pruneLocked()
	if err := s.saveLocked(); err != nil {
		delete(s.byID, id)
		delete(s.legacyToConv, legacyID)
		return Conversation{}, err
	}
	return cloneConversation(rec), nil
}

// ResolveThreadID maps either a neutral conv_* ID or a legacy wire thread ID
// back to its wire thread ID and Conversation metadata.
func (s *Store) ResolveThreadID(id string) (string, Conversation, bool) {
	if s == nil || id == "" {
		return "", Conversation{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.HasPrefix(id, idPrefix) {
		if rec, ok := s.byID[id]; ok {
			wire := rec.LegacyID
			if wire == "" {
				wire = rec.ID
			}
			return wire, cloneConversation(rec), true
		}
		return "", Conversation{}, false
	}
	if convID, ok := s.legacyToConv[id]; ok {
		if rec, exists := s.byID[convID]; exists {
			return id, cloneConversation(rec), true
		}
	}
	return "", Conversation{}, false
}

// UpdateMetadata synchronizes title and archived status for a thread or conversation ID.
func (s *Store) UpdateMetadata(id, title string, archived *bool) {
	if s == nil || id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	convID := id
	if !strings.HasPrefix(id, idPrefix) {
		var ok bool
		if convID, ok = s.legacyToConv[id]; !ok {
			return
		}
	}
	rec, ok := s.byID[convID]
	if !ok {
		return
	}
	changed := false
	if trimmed := strings.TrimSpace(title); trimmed != "" && rec.Title != trimmed {
		rec.Title = trimmed
		changed = true
	}
	if archived != nil && rec.Archived != *archived {
		rec.Archived = *archived
		changed = true
	}
	if changed {
		rec.UpdatedAt = time.Now().UnixMilli()
		s.byID[convID] = rec
		_ = s.saveLocked()
	}
}

// Delete removes a conversation and its legacy alias when a thread is deleted.
func (s *Store) Delete(id string) {
	if s == nil || id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	convID := id
	if !strings.HasPrefix(id, idPrefix) {
		var ok bool
		if convID, ok = s.legacyToConv[id]; !ok {
			return
		}
	}
	rec, ok := s.byID[convID]
	if !ok {
		return
	}
	delete(s.byID, convID)
	if rec.LegacyID != "" {
		delete(s.legacyToConv, rec.LegacyID)
	}
	_ = s.saveLocked()
}

// BindExecution appends or updates an execution binding beneath a neutral conversation.
func (s *Store) BindExecution(convID string, binding ExecutionBinding) error {
	if s == nil || convID == "" || strings.TrimSpace(binding.ExecID) == "" {
		return errors.New("conversation id and exec_id are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.byID[convID]
	if !ok {
		return errors.New("conversation not found")
	}
	replaced := false
	for i := range rec.Executions {
		if rec.Executions[i].ExecID == binding.ExecID {
			rec.Executions[i] = binding
			replaced = true
			break
		}
	}
	if !replaced {
		rec.Executions = append(rec.Executions, binding)
	}
	rec.UpdatedAt = time.Now().UnixMilli()
	s.byID[convID] = rec
	return s.saveLocked()
}

func (s *Store) pruneLocked() {
	limit := s.maxRecords
	if limit <= 0 {
		limit = defaultMaxRecords
	}
	if len(s.byID) <= limit {
		return
	}
	// Prune oldest archived conversations first; never silently rotate active
	// unarchived conversations unless the hard capacity cap is exceeded.
	all := make([]Conversation, 0, len(s.byID))
	for _, rec := range s.byID {
		all = append(all, rec)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Archived != all[j].Archived {
			return all[i].Archived
		}
		if all[i].UpdatedAt != all[j].UpdatedAt {
			return all[i].UpdatedAt < all[j].UpdatedAt
		}
		return all[i].ID < all[j].ID
	})
	toRemove := len(s.byID) - limit
	for i := 0; i < toRemove && i < len(all); i++ {
		rec := all[i]
		delete(s.byID, rec.ID)
		if rec.LegacyID != "" {
			delete(s.legacyToConv, rec.LegacyID)
		}
	}
}

func (s *Store) saveLocked() error {
	records := make([]Conversation, 0, len(s.byID))
	for _, rec := range s.byID {
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].ID < records[j].ID })
	raw, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".conversations-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}
