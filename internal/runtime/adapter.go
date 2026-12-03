package runtime

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"

	"github.com/warmdev/modex/internal/bridge"
)

// Descriptor declares static metadata for a pluggable agent runtime.
type Descriptor struct {
	ID                   string
	Label                string
	Capabilities         []string
	DiscoveryWarning     string
	SubagentPrefix       string
	SupportsArchivedList bool
	AttachOrder          int
}

// Adapter is the uniform host SPI implemented by every agent runtime.
type Adapter interface {
	Descriptor() Descriptor
	Readiness(ctx context.Context, workspace string) map[string]any
	Warmup()
	Close()
	MatchesThread(threadID string) bool
	IsSubagentThread(threadID string) bool
	MatchesDecision(decisionID string) bool
	PrepareDiscovery(params map[string]json.RawMessage, cwd string) (slotKey string, run func(context.Context, bool) (any, error))
	ListThreads(ctx context.Context, params map[string]json.RawMessage, cwd string, emit func(string, json.RawMessage)) (any, error)
	ListModels(ctx context.Context, workspace string, params map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, error)
	Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error)
}

// NativeCLIAdapter is optionally implemented by runtimes supporting `modex cli` native TUI handoff.
type NativeCLIAdapter interface {
	NativeCLI(ctx context.Context, workspace, threadID string) (map[string]string, error)
	ReleaseNativeCLI(workspace, threadID string)
	ReleaseNativeCLIs()
}

// SSHContextAdapter is optionally implemented by runtimes that need client SSH auth context.
type SSHContextAdapter interface {
	SetSSHConnection(conn string)
}

// LegacyAppendAdapter is optionally implemented by runtimes included in legacy unscoped threads/list.
type LegacyAppendAdapter interface {
	CachedThreads() []map[string]any
}

// GoalCapable is optionally implemented by runtimes supporting structured Modex Goals.
type GoalCapable interface {
	SupportsGoals() bool
}

// Registry owns registered runtime adapters and routes commands generically.
type Registry struct {
	mu       sync.RWMutex
	order    []string
	adapters map[string]Adapter
}

// NewRegistry creates an empty runtime Registry.
func NewRegistry() *Registry {
	return &Registry{adapters: map[string]Adapter{}}
}

// Register adds an adapter under its Descriptor.ID (ignoring empty or duplicate IDs).
func (r *Registry) Register(a Adapter) {
	if r == nil || a == nil {
		return
	}
	id := strings.TrimSpace(a.Descriptor().ID)
	if id == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.adapters[id]; exists {
		return
	}
	r.adapters[id] = a
	r.order = append(r.order, id)
}

// Adapters returns all registered adapters in registration order.
func (r *Registry) Adapters() []Adapter {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Adapter, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.adapters[id])
	}
	return out
}

// RuntimeIDs returns registered runtime IDs in registration order.
func (r *Registry) RuntimeIDs() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.order...)
}

// AttachOrdered returns adapters sorted by ascending Descriptor.AttachOrder
// (so runtimes that reset shared decisions run before secondary replay adapters).
func (r *Registry) AttachOrdered() []Adapter {
	adapters := r.Adapters()
	sort.SliceStable(adapters, func(i, j int) bool {
		return adapters[i].Descriptor().AttachOrder < adapters[j].Descriptor().AttachOrder
	})
	return adapters
}

// ByID looks up an adapter by runtime ID.
func (r *Registry) ByID(id string) (Adapter, bool) {
	if r == nil || id == "" {
		return nil, false
	}
	r.mu.RLock()
	a, ok := r.adapters[id]
	r.mu.RUnlock()
	return a, ok
}

// ForThread resolves the owning adapter for threadID, checking explicit
// non-default adapters (AttachOrder > 10) before catch-all adapters.
func (r *Registry) ForThread(threadID string) (Adapter, bool) {
	if r == nil || threadID == "" {
		return nil, false
	}
	adapters := r.Adapters()
	// Check prefixed / secondary runtimes first so catch-all adapters (e.g. unprefixed Codex)
	// never shadow explicit prefixes like agy:, oc:, cc:.
	var fallback Adapter
	for _, a := range adapters {
		if a.Descriptor().AttachOrder <= 10 {
			if fallback == nil && a.MatchesThread(threadID) {
				fallback = a
			}
			continue
		}
		if a.MatchesThread(threadID) {
			return a, true
		}
	}
	if fallback != nil {
		return fallback, true
	}
	return nil, false
}

// ForDecision resolves the owning adapter for decisionID, checking secondary
// adapters (AttachOrder > 10) before catch-all adapters.
func (r *Registry) ForDecision(decisionID string) (Adapter, bool) {
	if r == nil || decisionID == "" {
		return nil, false
	}
	var fallback Adapter
	for _, a := range r.Adapters() {
		if a.Descriptor().AttachOrder <= 10 {
			if fallback == nil && a.MatchesDecision(decisionID) {
				fallback = a
			}
			continue
		}
		if a.MatchesDecision(decisionID) {
			return a, true
		}
	}
	if fallback != nil {
		return fallback, true
	}
	return nil, false
}

// IsSubagent reports whether threadID belongs to any runtime's subagent namespace.
func (r *Registry) IsSubagent(threadID string) bool {
	if r == nil || threadID == "" {
		return false
	}
	for _, a := range r.Adapters() {
		if a.IsSubagentThread(threadID) {
			return true
		}
	}
	return false
}

// InferAgent returns the owning runtime ID for threadID, or fallback if unknown.
func (r *Registry) InferAgent(threadID, fallback string) string {
	if a, ok := r.ForThread(threadID); ok {
		return a.Descriptor().ID
	}
	return fallback
}
