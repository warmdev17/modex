package opencode

import (
	"crypto/rand"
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

	"github.com/warmdev/modex/internal/goal"
)

const maxRegistrySize = 4 << 20

const (
	sourceManaged  = ""
	sourceExternal = "external"
)

type registeredChat struct {
	ID          string `json:"id"`
	Native      string `json:"native_id"`
	Workspace   string `json:"workspace"`
	Source      string `json:"source,omitempty"`
	Project     string `json:"project_id,omitempty"`
	Projectless bool   `json:"projectless,omitempty"`
	Name        string       `json:"name,omitempty"`
	Archived    bool         `json:"archived,omitempty"`
	Dismissed   bool         `json:"dismissed,omitempty"`
	UpdatedAt   int64        `json:"updated_at,omitempty"`
	Goal        *goal.Record `json:"goal,omitempty"`
}

type externalCandidate struct {
	Native    string
	Workspace string
	Name      string
	UpdatedAt int64
}

func validRegistrySource(source string) bool {
	return source == sourceManaged || source == sourceExternal
}

func registryUniqueKey(source, workspace, native string) string {
	return source + "\x00" + workspace + "\x00" + native
}

type registry struct {
	mu    sync.Mutex
	path  string
	chats map[string]registeredChat
}

func openRegistry(dir string) (*registry, error) {
	if err := validatePrivateDirectory(dir); err != nil {
		return nil, errors.New("invalid private opencode directory")
	}
	r := &registry{path: filepath.Join(dir, "opencode-threads.json"), chats: map[string]registeredChat{}}
	if _, err := os.Lstat(r.path); os.IsNotExist(err) {
		return r, nil
	} else if err != nil || validatePrivateFile(r.path) != nil {
		return nil, errors.New("invalid opencode session state")
	}
	f, err := os.Open(r.path)
	if err != nil {
		return nil, errors.New("cannot read opencode session state")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxRegistrySize+1))
	if err != nil || len(raw) > maxRegistrySize {
		return nil, errors.New("invalid opencode session state")
	}
	var records []registeredChat
	if json.Unmarshal(raw, &records) != nil || records == nil {
		return nil, errors.New("invalid opencode session state")
	}
	seen := map[string]bool{}
	for _, v := range records {
		key := registryUniqueKey(v.Source, v.Workspace, v.Native)
		if !strings.HasPrefix(v.ID, "oc:") || !validRegistryText(v.ID) || !validRegistryText(v.Native) || !filepath.IsAbs(v.Workspace) || !validRegistrySource(v.Source) || r.chats[v.ID].ID != "" || seen[key] {
			return nil, errors.New("invalid opencode session state")
		}
		seen[key] = true
		goal.NormalizeOnLoad(v.Goal)
		r.chats[v.ID] = v
	}
	return r, nil
}

func validRegistryText(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 4096 && !strings.ContainsAny(s, "\r\n\x00")
}

func newOpenCodeChatID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", errors.New("cannot create opencode identity")
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("oc:%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

func (r *registry) add(native, workspace, project string, projectless bool) (registeredChat, error) {
	return r.addWithSource(native, workspace, project, projectless, sourceManaged)
}

func (r *registry) addWithSource(native, workspace, project string, projectless bool, source string) (registeredChat, error) {
	if !validRegistryText(native) || !filepath.IsAbs(workspace) || (project != "" && !validRegistryText(project)) || !validRegistrySource(source) {
		return registeredChat{}, errors.New("invalid opencode session")
	}
	id, err := newOpenCodeChatID()
	if err != nil {
		return registeredChat{}, err
	}
	v := registeredChat{ID: id, Native: native, Workspace: workspace, Source: source, Project: project, Projectless: projectless}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, old := range r.chats {
		if old.Source == source && old.Workspace == workspace && old.Native == native {
			return registeredChat{}, errors.New("duplicate opencode session")
		}
	}
	r.chats[v.ID] = v
	if err := r.save(); err != nil {
		delete(r.chats, v.ID)
		return registeredChat{}, err
	}
	return v, nil
}

func (r *registry) hasSourceInWorkspace(source, workspace string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range r.chats {
		if v.Source == source && v.Workspace == workspace && !v.Dismissed {
			return true
		}
	}
	return false
}

func (r *registry) externalIDSnapshot() map[string]bool {
	out := map[string]bool{}
	if r == nil {
		return out
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, v := range r.chats {
		if v.Source == sourceExternal {
			out[id] = true
		}
	}
	return out
}

func (r *registry) adoptExternal(candidates []externalCandidate) error {
	if r == nil || len(candidates) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing := make(map[string]string, len(r.chats))
	for id, v := range r.chats {
		if v.Source == sourceExternal {
			existing[registryUniqueKey(v.Source, v.Workspace, v.Native)] = id
		}
	}
	type backup struct {
		id     string
		prev   registeredChat
		hadOld bool
	}
	var backups []backup
	seenNew := map[string]bool{}
	for _, cand := range candidates {
		if !validRegistryText(cand.Native) || !filepath.IsAbs(cand.Workspace) {
			continue
		}
		key := registryUniqueKey(sourceExternal, cand.Workspace, cand.Native)
		if id, ok := existing[key]; ok {
			cur := r.chats[id]
			if cur.Dismissed {
				continue
			}
			needName := cur.Name == "" && cand.Name != ""
			needTs := cand.UpdatedAt > cur.UpdatedAt
			if needName || needTs {
				backups = append(backups, backup{id: id, prev: cur, hadOld: true})
				if needName {
					cur.Name = cand.Name
				}
				if needTs {
					cur.UpdatedAt = cand.UpdatedAt
				}
				r.chats[id] = cur
			}
			continue
		}
		if seenNew[key] {
			continue
		}
		seenNew[key] = true
		id, err := newOpenCodeChatID()
		if err != nil {
			for i := len(backups) - 1; i >= 0; i-- {
				b := backups[i]
				if b.hadOld {
					r.chats[b.id] = b.prev
				} else {
					delete(r.chats, b.id)
				}
			}
			return err
		}
		for r.chats[id].ID != "" {
			id, err = newOpenCodeChatID()
			if err != nil {
				for i := len(backups) - 1; i >= 0; i-- {
					b := backups[i]
					if b.hadOld {
						r.chats[b.id] = b.prev
					} else {
						delete(r.chats, b.id)
					}
				}
				return err
			}
		}
		v := registeredChat{
			ID:        id,
			Native:    cand.Native,
			Workspace: cand.Workspace,
			Source:    sourceExternal,
			Name:      cand.Name,
			UpdatedAt: cand.UpdatedAt,
		}
		backups = append(backups, backup{id: id})
		r.chats[id] = v
		existing[key] = id
	}
	if len(backups) == 0 {
		return nil
	}
	if err := r.save(); err != nil {
		for i := len(backups) - 1; i >= 0; i-- {
			b := backups[i]
			if b.hadOld {
				r.chats[b.id] = b.prev
			} else {
				delete(r.chats, b.id)
			}
		}
		return err
	}
	return nil
}

func (r *registry) save() error {
	records := make([]registeredChat, 0, len(r.chats))
	for _, v := range r.chats {
		records = append(records, v)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].ID < records[j].ID })
	data, err := json.Marshal(records)
	if err != nil || len(data) > maxRegistrySize {
		return errors.New("opencode session state exceeds limit")
	}
	f, err := os.CreateTemp(filepath.Dir(r.path), ".opencode-threads-*")
	if err != nil {
		return errors.New("cannot save opencode session state")
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(name, r.path)
	}
	if err != nil {
		return errors.New("cannot save opencode session state")
	}
	return nil
}

func (r *registry) get(id string) (registeredChat, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.chats[id]
	if !ok || v.Dismissed {
		return registeredChat{}, false
	}
	v.Goal = goal.Clone(v.Goal)
	return v, true
}

func (r *registry) updateGoal(id string, fn func(v registeredChat) (*goal.Record, error)) (registeredChat, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.chats[id]
	if !ok || v.Dismissed {
		return registeredChat{}, errors.New("OpenCode session not found")
	}
	old := v
	oldGoal := goal.Clone(v.Goal)
	nextGoal, err := fn(registeredChat{
		ID:          v.ID,
		Native:      v.Native,
		Workspace:   v.Workspace,
		Source:      v.Source,
		Project:     v.Project,
		Projectless: v.Projectless,
		Name:        v.Name,
		Archived:    v.Archived,
		Dismissed:   v.Dismissed,
		UpdatedAt:   v.UpdatedAt,
		Goal:        goal.Clone(v.Goal),
	})
	if err != nil {
		return registeredChat{}, err
	}
	v.Goal = nextGoal
	r.chats[id] = v
	if err := r.save(); err != nil {
		old.Goal = oldGoal
		r.chats[id] = old
		return registeredChat{}, err
	}
	v.Goal = goal.Clone(v.Goal)
	return v, nil
}

func (r *registry) touch(id string, atMs int64) {
	if r == nil || id == "" {
		return
	}
	if atMs <= 0 {
		atMs = time.Now().UnixMilli()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.chats[id]
	if !ok || v.Dismissed || atMs <= v.UpdatedAt {
		return
	}
	old := v
	v.UpdatedAt = atMs
	r.chats[id] = v
	if err := r.save(); err != nil {
		r.chats[id] = old
	}
}

func (r *registry) setName(id, name string) (registeredChat, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.chats[id]
	if !ok || v.Dismissed {
		return registeredChat{}, errors.New("OpenCode session not found")
	}
	old := v
	v.Name = name
	r.chats[id] = v
	if err := r.save(); err != nil {
		r.chats[id] = old
		return registeredChat{}, err
	}
	return v, nil
}

func (r *registry) setArchived(id string, archived bool) (registeredChat, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.chats[id]
	if !ok || v.Dismissed {
		return registeredChat{}, errors.New("OpenCode session not found")
	}
	old := v
	v.Archived = archived
	r.chats[id] = v
	if err := r.save(); err != nil {
		r.chats[id] = old
		return registeredChat{}, err
	}
	return v, nil
}

func (r *registry) dismiss(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.chats[id]
	if !ok || v.Dismissed {
		return errors.New("OpenCode session not found")
	}
	old := v
	oldGoal := goal.Clone(v.Goal)
	v.Dismissed = true
	v.Archived = false
	v.Goal = nil
	r.chats[id] = v
	if err := r.save(); err != nil {
		old.Goal = oldGoal
		r.chats[id] = old
		return err
	}
	return nil
}

// pruneMissingExternal removes adopted external records (including expired
// dismissed tombstones) that existed before the scan started (`eligibleIDs`)
// and whose native session no longer exists on a complete live discovery scan,
// skipping any chat currently busy in Modex.
func (r *registry) pruneMissingExternal(liveNative, busyNative, eligibleIDs map[string]bool) error {
	if r == nil || len(eligibleIDs) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var removed []registeredChat
	for id, v := range r.chats {
		if v.Source != sourceExternal || !eligibleIDs[id] {
			continue
		}
		if liveNative[v.Native] || busyNative[v.Native] {
			continue
		}
		removed = append(removed, v)
		delete(r.chats, id)
	}
	if len(removed) == 0 {
		return nil
	}
	if err := r.save(); err != nil {
		for _, old := range removed {
			r.chats[old.ID] = old
		}
		return err
	}
	return nil
}

func (r *registry) remove(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	old, ok := r.chats[id]
	if !ok {
		return errors.New("OpenCode session not found")
	}
	delete(r.chats, id)
	if err := r.save(); err != nil {
		r.chats[id] = old
		return err
	}
	return nil
}
