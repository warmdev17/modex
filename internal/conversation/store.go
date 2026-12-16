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

	"github.com/warmdev/modex/internal/hoststate"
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
	ProjectID      string             `json:"project_id,omitempty"`
	Title          string             `json:"title,omitempty"`
	PrimaryRuntime string             `json:"primary_runtime,omitempty"`
	Archived       bool               `json:"archived,omitempty"`
	CreatedAt      int64              `json:"created_at"`
	UpdatedAt      int64              `json:"updated_at"`
	LastActiveAt   int64              `json:"last_active_at,omitempty"`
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
	if err := hoststate.ValidatePrivateDir(stateDir, "conversation state directory"); err != nil {
		return nil, err
	}
	s := &Store{
		path:         filepath.Join(stateDir, "conversations.json"),
		maxRecords:   defaultMaxRecords,
		byID:         map[string]Conversation{},
		legacyToConv: map[string]string{},
	}
	f, err := hoststate.OpenPrivateFile(s.path, "conversation state file")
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

// EnsureItem describes one thread record to register/refresh in a single batch save.
type EnsureItem struct {
	LegacyID  string
	RuntimeID string
	Workspace string
	Title     string
}

// EnsureBatch lazily ensures neutral conversations for multiple threads using at
// most one atomic disk save, avoiding N-write amplification on threads/list.
func (s *Store) EnsureBatch(items []EnsureItem) map[string]Conversation {
	if s == nil || len(items) == 0 {
		return nil
	}
	now := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Conversation, len(items))
	protected := make(map[string]bool, len(items))
	var inserted []Conversation
	type prevState struct {
		id  string
		rec Conversation
	}
	var updated []prevState
	dirty := false
	for _, item := range items {
		if strings.TrimSpace(item.LegacyID) == "" {
			continue
		}
		if convID, ok := s.legacyToConv[item.LegacyID]; ok {
			if rec, exists := s.byID[convID]; exists {
				protected[convID] = true
				before := rec
				changed := false
				if item.RuntimeID != "" && rec.PrimaryRuntime == "" {
					rec.PrimaryRuntime = item.RuntimeID
					changed = true
				}
				if item.Workspace != "" && rec.Workspace == "" {
					rec.Workspace = item.Workspace
					changed = true
				}
				if trimmed := strings.TrimSpace(item.Title); trimmed != "" && rec.Title != trimmed {
					rec.Title = trimmed
					changed = true
				}
				if changed {
					updated = append(updated, prevState{id: convID, rec: before})
					rec.UpdatedAt = now
					s.byID[convID] = rec
					dirty = true
				}
				out[item.LegacyID] = cloneConversation(rec)
				continue
			}
		}
		id, err := newConversationID()
		if err != nil {
			continue
		}
		rec := Conversation{
			ID:             id,
			LegacyID:       item.LegacyID,
			Workspace:      item.Workspace,
			Title:          strings.TrimSpace(item.Title),
			PrimaryRuntime: item.RuntimeID,
			CreatedAt:      now,
			UpdatedAt:      now,
			Executions: []ExecutionBinding{{
				ExecID:   "primary",
				Runtime:  item.RuntimeID,
				NativeID: item.LegacyID,
				Role:     "primary",
			}},
		}
		s.byID[id] = rec
		s.legacyToConv[item.LegacyID] = id
		protected[id] = true
		inserted = append(inserted, rec)
		out[item.LegacyID] = cloneConversation(rec)
		dirty = true
	}
	if !dirty {
		return out
	}
	evicted := s.pruneLocked(protected)
	if err := s.saveLocked(); err != nil {
		for _, rec := range inserted {
			delete(s.byID, rec.ID)
			delete(s.legacyToConv, rec.LegacyID)
			delete(out, rec.LegacyID)
		}
		for _, prev := range updated {
			s.byID[prev.id] = prev.rec
			if prev.rec.LegacyID != "" {
				out[prev.rec.LegacyID] = cloneConversation(prev.rec)
			}
		}
		for _, rec := range evicted {
			s.byID[rec.ID] = rec
			if rec.LegacyID != "" {
				s.legacyToConv[rec.LegacyID] = rec.ID
			}
		}
	}
	return out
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
			before := rec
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
				if err := s.saveLocked(); err != nil {
					s.byID[convID] = before
					return cloneConversation(before), err
				}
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
	evicted := s.pruneLocked(map[string]bool{id: true})
	if err := s.saveLocked(); err != nil {
		delete(s.byID, id)
		delete(s.legacyToConv, legacyID)
		for _, old := range evicted {
			s.byID[old.ID] = old
			if old.LegacyID != "" {
				s.legacyToConv[old.LegacyID] = old.ID
			}
		}
		return Conversation{}, err
	}
	return cloneConversation(rec), nil
}

// Get resolves a neutral conv_* ID or legacy wire thread ID and returns its
// cloned Conversation record if present.
func (s *Store) Get(id string) (Conversation, bool) {
	if s == nil || id == "" {
		return Conversation{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	convID := id
	if !strings.HasPrefix(id, idPrefix) {
		var ok bool
		if convID, ok = s.legacyToConv[id]; !ok {
			return Conversation{}, false
		}
	}
	rec, ok := s.byID[convID]
	if !ok {
		return Conversation{}, false
	}
	return cloneConversation(rec), true
}

// CreateNeutral creates a new provider-neutral Conversation without binding it
// to a single legacy upstream thread ID (e.g. for Door 1 Orchestrator runs).
func (s *Store) CreateNeutral(workspace, projectID, title, primaryRuntime string) (Conversation, error) {
	if s == nil {
		return Conversation{}, errors.New("conversation store is unavailable")
	}
	now := time.Now().UnixMilli()
	s.mu.Lock()
	defer s.mu.Unlock()
	id, err := newConversationID()
	if err != nil {
		return Conversation{}, err
	}
	rec := Conversation{
		ID:             id,
		Workspace:      workspace,
		ProjectID:      projectID,
		Title:          strings.TrimSpace(title),
		PrimaryRuntime: strings.TrimSpace(primaryRuntime),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	s.byID[id] = rec
	evicted := s.pruneLocked(map[string]bool{id: true})
	if err := s.saveLocked(); err != nil {
		delete(s.byID, id)
		for _, old := range evicted {
			s.byID[old.ID] = old
			if old.LegacyID != "" {
				s.legacyToConv[old.LegacyID] = old.ID
			}
		}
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

// TouchActivity updates LastActiveAt (and UpdatedAt) for a conversation identified
// by neutral conversation ID or legacy/wire thread ID without creating new records.
func (s *Store) TouchActivity(id string) {
	if s == nil || strings.TrimSpace(id) == "" {
		return
	}
	now := time.Now().UnixMilli()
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
	rec.LastActiveAt = now
	rec.UpdatedAt = now
	s.byID[convID] = rec
	_ = s.saveLocked()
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

// SetProjectID associates a conversation (by neutral or legacy wire thread ID)
// with a Modex project ID and saves atomically.
func (s *Store) SetProjectID(id, projectID string) error {
	if s == nil || id == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	convID := id
	if !strings.HasPrefix(id, idPrefix) {
		var ok bool
		if convID, ok = s.legacyToConv[id]; !ok {
			return nil
		}
	}
	rec, ok := s.byID[convID]
	if !ok {
		return nil
	}
	if rec.ProjectID == projectID {
		return nil
	}
	before := rec
	rec.ProjectID = projectID
	rec.UpdatedAt = time.Now().UnixMilli()
	s.byID[convID] = rec
	if err := s.saveLocked(); err != nil {
		s.byID[convID] = before
		return err
	}
	return nil
}

// ByProjectID returns cloned conversation records currently associated with projectID.
func (s *Store) ByProjectID(projectID string) []Conversation {
	if s == nil || strings.TrimSpace(projectID) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Conversation
	for _, rec := range s.byID {
		if rec.ProjectID == projectID {
			out = append(out, cloneConversation(rec))
		}
	}
	return out
}

// ClearProjectID clears ProjectID on all conversations pointing to projectID
// (used when a project is deleted from Modex so conversations move to Recents).
func (s *Store) ClearProjectID(projectID string) error {
	if s == nil || strings.TrimSpace(projectID) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	type prev struct {
		id  string
		rec Conversation
	}
	var changed []prev
	now := time.Now().UnixMilli()
	for id, rec := range s.byID {
		if rec.ProjectID != projectID {
			continue
		}
		changed = append(changed, prev{id: id, rec: rec})
		rec.ProjectID = ""
		rec.UpdatedAt = now
		s.byID[id] = rec
	}
	if len(changed) == 0 {
		return nil
	}
	if err := s.saveLocked(); err != nil {
		for _, p := range changed {
			s.byID[p.id] = p.rec
		}
		return err
	}
	return nil
}

// Delete removes a conversation and its legacy alias when a thread is deleted.
func (s *Store) Delete(id string) error {
	if s == nil || id == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	convID := id
	if !strings.HasPrefix(id, idPrefix) {
		var ok bool
		if convID, ok = s.legacyToConv[id]; !ok {
			return nil
		}
	}
	rec, ok := s.byID[convID]
	if !ok {
		return nil
	}
	delete(s.byID, convID)
	if rec.LegacyID != "" {
		delete(s.legacyToConv, rec.LegacyID)
	}
	if err := s.saveLocked(); err != nil {
		s.byID[convID] = rec
		if rec.LegacyID != "" {
			s.legacyToConv[rec.LegacyID] = convID
		}
		return err
	}
	return nil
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

// StepNativeIDs returns native upstream thread IDs bound as non-primary orchestrator
// step executions across stored conversations, excluding primary/legacy chat IDs.
func (s *Store) StepNativeIDs() map[string]struct{} {
	out := make(map[string]struct{})
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.byID {
		for _, binding := range rec.Executions {
			if binding.Role != "" && binding.Role != "primary" {
				if nativeID := strings.TrimSpace(binding.NativeID); nativeID != "" {
					out[nativeID] = struct{}{}
				}
			}
		}
	}
	for _, rec := range s.byID {
		if legacyID := strings.TrimSpace(rec.LegacyID); legacyID != "" {
			delete(out, legacyID)
		}
	}
	return out
}

func (s *Store) pruneLocked(protected map[string]bool) []Conversation {
	limit := s.maxRecords
	if limit <= 0 {
		limit = defaultMaxRecords
	}
	if len(s.byID) <= limit {
		return nil
	}
	// Prune oldest archived conversations first; never evict newly protected IDs
	// and return evicted records so failed disk writes roll back cleanly.
	candidates := make([]Conversation, 0, len(s.byID))
	for _, rec := range s.byID {
		if protected[rec.ID] {
			continue
		}
		candidates = append(candidates, rec)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Archived != candidates[j].Archived {
			return candidates[i].Archived
		}
		if candidates[i].UpdatedAt != candidates[j].UpdatedAt {
			return candidates[i].UpdatedAt < candidates[j].UpdatedAt
		}
		return candidates[i].ID < candidates[j].ID
	})
	toRemove := len(s.byID) - limit
	evicted := make([]Conversation, 0, toRemove)
	for i := 0; i < toRemove && i < len(candidates); i++ {
		rec := candidates[i]
		delete(s.byID, rec.ID)
		if rec.LegacyID != "" {
			delete(s.legacyToConv, rec.LegacyID)
		}
		evicted = append(evicted, rec)
	}
	return evicted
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
	return hoststate.WritePrivateFileAtomic(s.path, raw)
}
