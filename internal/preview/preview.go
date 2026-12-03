package preview

import (
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Target represents a local loopback dev server registered for Vibe Code Studio previews.
type Target struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversation_id,omitempty"`
	Workspace      string    `json:"workspace"`
	URL            string    `json:"url"`
	Label          string    `json:"label,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// Registry tracks active local preview targets exposed over SSH / Cloud Relay tunnels.
type Registry interface {
	Register(t Target) error
	Unregister(id string)
	List(workspace string) []Target
	Resolve(id string) (Target, bool)
}

// ValidLoopbackURL enforces http-only loopback targets with explicit valid ports.
func ValidLoopbackURL(raw string) bool {
	if raw == "" || len(raw) > 256 || strings.ContainsAny(raw, "\r\n\x00?#") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if u.Path != "" && u.Path != "/" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return false
	}
	port, err := strconv.Atoi(u.Port())
	return err == nil && port >= 1 && port <= 65535
}

// MemoryRegistry is a concurrency-safe in-memory preview target registry.
type MemoryRegistry struct {
	mu      sync.RWMutex
	targets map[string]Target
}

// NewMemoryRegistry creates an empty MemoryRegistry.
func NewMemoryRegistry() *MemoryRegistry {
	return &MemoryRegistry{targets: map[string]Target{}}
}

func (r *MemoryRegistry) Register(t Target) error {
	if strings.TrimSpace(t.ID) == "" {
		return errors.New("preview target id is required")
	}
	if !ValidLoopbackURL(t.URL) {
		return errors.New("preview target url must be a local loopback http URL")
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now()
	}
	r.mu.Lock()
	r.targets[t.ID] = t
	r.mu.Unlock()
	return nil
}

func (r *MemoryRegistry) Unregister(id string) {
	r.mu.Lock()
	delete(r.targets, id)
	r.mu.Unlock()
}

func (r *MemoryRegistry) Resolve(id string) (Target, bool) {
	r.mu.RLock()
	t, ok := r.targets[id]
	r.mu.RUnlock()
	return t, ok
}

func (r *MemoryRegistry) List(workspace string) []Target {
	r.mu.RLock()
	out := make([]Target, 0, len(r.targets))
	for _, t := range r.targets {
		if workspace == "" || t.Workspace == workspace {
			out = append(out, t)
		}
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
