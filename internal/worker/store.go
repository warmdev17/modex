package worker

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/hoststate"
)

const (
	MaxRecords        = 256
	MaxOutputPreview  = 4 * 1024
	maxStoreFileBytes = 8 << 20
	storeFileName     = "workers.json"

	StatusRunning         = "running"
	StatusWaitingDecision = "waiting_decision"
	StatusCompleted       = "completed"
	StatusFailed          = "failed"
	StatusInterrupted     = "interrupted"
)

var (
	ErrWorkerNotFound = errors.New("worker not found")
	ErrWorkerActive   = errors.New("worker is still active; stop it before cleaning up")
)

// Record describes one standalone agent worker managed by modex-host.
type Record struct {
	ID                   string `json:"worker_id"`
	Title                string `json:"title,omitempty"`
	Role                 string `json:"role,omitempty"`
	Agent                string `json:"agent"`
	Model                string `json:"model,omitempty"`
	Effort               string `json:"effort,omitempty"`
	ConversationID       string `json:"conversation_id,omitempty"`
	ThreadID             string `json:"thread_id"`
	Workspace            string `json:"workspace"`
	EffectiveWorkspace   string `json:"effective_workspace"`
	WorktreeID           string `json:"worktree_id,omitempty"`
	WorktreeBranch       string `json:"worktree_branch,omitempty"`
	ParentConversationID string `json:"parent_conversation_id,omitempty"`
	Status               string `json:"status"`
	TurnID               string `json:"turn_id,omitempty"`
	Prompt               string `json:"prompt"`
	OutputPreview        string `json:"output_preview,omitempty"`
	LastError            string `json:"last_error,omitempty"`
	CreatedAt            int64  `json:"created_at"`
	UpdatedAt            int64  `json:"updated_at"`
	CompletedAt          *int64 `json:"completed_at,omitempty"`
}

// IsActive reports whether status is still running or awaiting a user decision.
func IsActiveStatus(status string) bool {
	return status == StatusRunning || status == StatusWaitingDecision
}

// IsActive reports whether this worker record is still running or awaiting a decision.
func (r Record) IsActive() bool {
	return IsActiveStatus(r.Status)
}

func (r Record) clone() Record {
	if r.CompletedAt != nil {
		v := *r.CompletedAt
		r.CompletedAt = &v
	}
	return r
}

// ListFilter optionally filters listed workers.
type ListFilter struct {
	Workspace string
	Status    string
	Agent     string
}

type persistedStore struct {
	Records []Record `json:"records"`
}

// Store persists bounded standalone worker records inside <stateDir>/workers.json.
type Store struct {
	path string

	mu   sync.Mutex
	byID map[string]Record
}

// NewID generates a random worker_id (`wk_<12 hex>`).
func NewID() string {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("wk_%x", time.Now().UnixNano())
	}
	return "wk_" + hex.EncodeToString(raw[:])
}

// ValidID validates Modex worker_id syntax.
func ValidID(id string) bool {
	if len(id) < 6 || len(id) > 64 || !strings.HasPrefix(id, "wk_") {
		return false
	}
	for i := 3; i < len(id); i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Open loads or initializes workers.json in stateDir and marks any stale in-flight
// workers as interrupted cleanly.
func Open(stateDir string) (*Store, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, errors.New("worker state directory is required")
	}
	if err := hoststate.ValidatePrivateDir(stateDir, "worker state directory"); err != nil {
		return nil, err
	}
	s := &Store{
		path: filepath.Join(stateDir, storeFileName),
		byID: make(map[string]Record),
	}
	f, err := hoststate.OpenPrivateFile(s.path, "worker store")
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxStoreFileBytes+1))
	closeErr := f.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if len(raw) > maxStoreFileBytes {
		return nil, errors.New("worker store exceeds maximum size")
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return s, nil
	}
	var persisted persistedStore
	if err := json.Unmarshal(raw, &persisted); err != nil {
		return nil, fmt.Errorf("corrupt worker store: %w", err)
	}
	recovered := false
	now := time.Now().Unix()
	for _, rec := range persisted.Records {
		if !ValidID(rec.ID) {
			continue
		}
		if rec.IsActive() {
			rec.Status = StatusInterrupted
			rec.LastError = "host restarted while worker was active"
			rec.UpdatedAt = now
			doneAt := now
			rec.CompletedAt = &doneAt
			recovered = true
		}
		s.byID[rec.ID] = rec.clone()
	}
	if recovered {
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) saveLocked() error {
	recs := make([]Record, 0, len(s.byID))
	for _, r := range s.byID {
		recs = append(recs, r.clone())
	}
	sort.Slice(recs, func(i, j int) bool {
		if recs[i].CreatedAt != recs[j].CreatedAt {
			return recs[i].CreatedAt < recs[j].CreatedAt
		}
		return recs[i].ID < recs[j].ID
	})
	raw, err := json.MarshalIndent(persistedStore{Records: recs}, "", "  ")
	if err != nil {
		return err
	}
	return hoststate.WritePrivateFileAtomic(s.path, append(raw, '\n'))
}

func (s *Store) pruneLocked(keepID string) []Record {
	if len(s.byID) <= MaxRecords {
		return nil
	}
	var cands []Record
	for _, r := range s.byID {
		if r.ID == keepID || r.IsActive() {
			continue
		}
		cands = append(cands, r)
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].UpdatedAt != cands[j].UpdatedAt {
			return cands[i].UpdatedAt < cands[j].UpdatedAt
		}
		return cands[i].ID < cands[j].ID
	})
	need := len(s.byID) - MaxRecords
	var evicted []Record
	for i := 0; i < need && i < len(cands); i++ {
		evicted = append(evicted, s.byID[cands[i].ID])
		delete(s.byID, cands[i].ID)
	}
	return evicted
}

// Upsert stores or replaces a worker record atomically, pruning oldest terminal records past MaxRecords.
func (s *Store) Upsert(rec Record) error {
	if !ValidID(rec.ID) {
		return errors.New("invalid worker_id")
	}
	rec.OutputPreview = AppendPreview("", rec.OutputPreview)

	s.mu.Lock()
	defer s.mu.Unlock()
	prev, existed := s.byID[rec.ID]
	s.byID[rec.ID] = rec.clone()
	evicted := s.pruneLocked(rec.ID)
	if err := s.saveLocked(); err != nil {
		if existed {
			s.byID[rec.ID] = prev
		} else {
			delete(s.byID, rec.ID)
		}
		for _, r := range evicted {
			s.byID[r.ID] = r
		}
		return err
	}
	return nil
}

// Get returns a copy of the worker record by worker_id.
func (s *Store) Get(id string) (Record, bool) {
	if s == nil || !ValidID(id) {
		return Record{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.byID[id]
	if !ok {
		return Record{}, false
	}
	return r.clone(), true
}

// List returns matching workers newest-first.
func (s *Store) List(filter ListFilter) []Record {
	if s == nil {
		return nil
	}
	var wsFilter string
	if strings.TrimSpace(filter.Workspace) != "" {
		wsFilter = canonicalPath(filter.Workspace)
	}
	statusFilter := strings.TrimSpace(filter.Status)
	agentFilter := strings.TrimSpace(filter.Agent)

	s.mu.Lock()
	out := make([]Record, 0, len(s.byID))
	for _, r := range s.byID {
		if wsFilter != "" && canonicalPath(r.Workspace) != wsFilter && canonicalPath(r.EffectiveWorkspace) != wsFilter {
			continue
		}
		if statusFilter != "" && r.Status != statusFilter {
			continue
		}
		if agentFilter != "" && r.Agent != agentFilter {
			continue
		}
		out = append(out, r.clone())
	}
	s.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// Delete removes a terminal worker record.
func (s *Store) Delete(id string) error {
	if !ValidID(id) {
		return ErrWorkerNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.byID[id]
	if !ok {
		return ErrWorkerNotFound
	}
	if rec.IsActive() {
		return ErrWorkerActive
	}
	delete(s.byID, id)
	if err := s.saveLocked(); err != nil {
		s.byID[id] = rec
		return err
	}
	return nil
}

// ForceDelete removes a worker record regardless of status (used for failed spawn rollback).
func (s *Store) ForceDelete(id string) error {
	if !ValidID(id) {
		return ErrWorkerNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.byID[id]
	if !ok {
		return nil
	}
	delete(s.byID, id)
	if err := s.saveLocked(); err != nil {
		s.byID[id] = rec
		return err
	}
	return nil
}

// ActiveCount reports the count of active running/waiting workers.
func (s *Store) ActiveCount() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.byID {
		if r.IsActive() {
			n++
		}
	}
	return n
}

// ActiveInWorktree reports whether any active worker targets wtID or wtPath.
func (s *Store) ActiveInWorktree(wtID, wtPath string) bool {
	if s == nil {
		return false
	}
	canonPath := ""
	if strings.TrimSpace(wtPath) != "" {
		canonPath = canonicalPath(wtPath)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.byID {
		if !r.IsActive() {
			continue
		}
		if wtID != "" && r.WorktreeID == wtID {
			return true
		}
		if canonPath != "" && canonicalPath(r.EffectiveWorkspace) == canonPath {
			return true
		}
	}
	return false
}

// AnyOtherUsesWorktree reports whether any OTHER worker record still references wtID or wtPath.
func (s *Store) AnyOtherUsesWorktree(excludeWorkerID, wtID, wtPath string) bool {
	if s == nil {
		return false
	}
	canonPath := ""
	if strings.TrimSpace(wtPath) != "" {
		canonPath = canonicalPath(wtPath)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.byID {
		if r.ID == excludeWorkerID {
			continue
		}
		if wtID != "" && r.WorktreeID == wtID {
			return true
		}
		if canonPath != "" && canonicalPath(r.EffectiveWorkspace) == canonPath {
			return true
		}
	}
	return false
}

// AppendPreview appends delta while bounding OutputPreview to the latest MaxOutputPreview UTF-8 bytes.
func AppendPreview(existing, delta string) string {
	combined := existing + delta
	if len(combined) <= MaxOutputPreview {
		return combined
	}
	slice := []byte(combined[len(combined)-MaxOutputPreview:])
	for len(slice) > 0 && !utf8.Valid(slice) {
		slice = slice[1:]
	}
	return string(slice)
}

func canonicalPath(p string) string {
	cleaned := filepath.Clean(strings.TrimSpace(p))
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil && resolved != "" {
		return filepath.Clean(resolved)
	}
	return cleaned
}
