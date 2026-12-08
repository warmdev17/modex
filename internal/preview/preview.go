package preview

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// MaxTargets bounds stored registered targets and returned discovered targets.
	MaxTargets = 32

	SourceRegistered = "registered"
	SourceDetected   = "detected"

	maxLabelBytes   = 80
	probeDialBudget = 150 * time.Millisecond
)

// Target represents a local loopback dev server registered or discovered for Vibe Code Studio previews.
type Target struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversation_id,omitempty"`
	Workspace      string    `json:"workspace,omitempty"`
	URL            string    `json:"url"`
	Host           string    `json:"host"`
	Port           int       `json:"port"`
	Label          string    `json:"label,omitempty"`
	Source         string    `json:"source,omitempty"`
	Listening      bool      `json:"listening"`
	WorkspaceMatch bool      `json:"workspace_match,omitempty"`
	Process        string    `json:"process,omitempty"`
	CreatedAt      time.Time `json:"created_at,omitempty"`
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

// FormatLoopbackURL returns a canonical http loopback origin URL.
func FormatLoopbackURL(host string, port int) string {
	return "http://" + net.JoinHostPort(strings.ToLower(strings.TrimSpace(host)), strconv.Itoa(port))
}

// ParseLoopbackTarget validates and normalizes either a loopback URL or explicit port (or both if consistent).
func ParseLoopbackTarget(rawURL string, port int) (host string, portNum int, normalizedURL string, err error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed != "" {
		if !ValidLoopbackURL(trimmed) {
			return "", 0, "", errors.New("preview target url must be a local loopback http URL")
		}
		u, parseErr := url.Parse(trimmed)
		if parseErr != nil {
			return "", 0, "", errors.New("preview target url must be a local loopback http URL")
		}
		p, convErr := strconv.Atoi(u.Port())
		if convErr != nil || p < 1 || p > 65535 {
			return "", 0, "", errors.New("preview target port must be 1..65535")
		}
		if port != 0 && port != p {
			return "", 0, "", errors.New("preview target url port conflicts with port parameter")
		}
		h := strings.ToLower(u.Hostname())
		return h, p, FormatLoopbackURL(h, p), nil
	}
	if port < 1 || port > 65535 {
		return "", 0, "", errors.New("preview target requires a loopback url or port 1..65535")
	}
	return "127.0.0.1", port, FormatLoopbackURL("127.0.0.1", port), nil
}

// ProbeLoopback checks whether a local loopback port is accepting TCP connections,
// trying IPv4 and IPv6 loopback so IPv6-only Vite/Next dev servers resolve cleanly.
func ProbeLoopback(ctx context.Context, preferredHost string, port int) (string, bool) {
	if port < 1 || port > 65535 {
		return preferredHost, false
	}
	pref := strings.ToLower(strings.TrimSpace(preferredHost))
	if pref != "127.0.0.1" && pref != "::1" && pref != "localhost" {
		pref = "127.0.0.1"
	}
	var order []string
	if pref == "::1" {
		order = []string{"::1", "127.0.0.1"}
	} else {
		order = []string{"127.0.0.1", "::1"}
	}
	dialer := net.Dialer{Timeout: probeDialBudget}
	for _, h := range order {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		dialCtx := ctx
		var cancel context.CancelFunc
		if dialCtx == nil {
			dialCtx, cancel = context.WithTimeout(context.Background(), probeDialBudget)
		} else {
			dialCtx, cancel = context.WithTimeout(dialCtx, probeDialBudget)
		}
		conn, err := dialer.DialContext(dialCtx, "tcp", net.JoinHostPort(h, strconv.Itoa(port)))
		cancel()
		if err == nil {
			_ = conn.Close()
			return h, true
		}
	}
	if pref == "localhost" {
		return "127.0.0.1", false
	}
	return pref, false
}

// SanitizeLabel removes control characters and trims to a safe UI display width.
func SanitizeLabel(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if r < 0x20 || r == 0x7f {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.Join(strings.Fields(b.String()), " ")
	if len(clean) > maxLabelBytes {
		var cut strings.Builder
		for _, r := range clean {
			if cut.Len()+len(string(r)) > maxLabelBytes {
				break
			}
			cut.WriteRune(r)
		}
		clean = strings.TrimSpace(cut.String())
	}
	return clean
}

func randomPreviewID() string {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("prev_%d", time.Now().UnixNano())
	}
	return "prev_" + hex.EncodeToString(buf[:])
}

func canonicalWorkspace(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(trimmed); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(trimmed)
}

func workspacesMatch(workspace, candidate string) bool {
	ws := canonicalWorkspace(workspace)
	cand := canonicalWorkspace(candidate)
	if ws == "" || cand == "" {
		return false
	}
	if cand == ws {
		return true
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(ws, sep) {
		ws += sep
	}
	return strings.HasPrefix(cand, ws)
}

// MemoryRegistry is a concurrency-safe bounded in-memory preview target registry.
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
	host, port, normalizedURL, err := ParseLoopbackTarget(t.URL, t.Port)
	if err != nil {
		return err
	}
	t.ID = strings.TrimSpace(t.ID)
	t.Host = host
	t.Port = port
	t.URL = normalizedURL
	t.Label = SanitizeLabel(t.Label)
	if t.Source == "" {
		t.Source = SourceRegistered
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.targets[t.ID]; !exists && len(r.targets) >= MaxTargets {
		return fmt.Errorf("preview registry limit reached (max %d targets)", MaxTargets)
	}
	r.targets[t.ID] = t
	return nil
}

// RegisterEndpoint validates, probes, deduplicates by (workspace, port), and registers a target.
func (r *MemoryRegistry) RegisterEndpoint(
	ctx context.Context,
	workspace, conversationID, rawURL string,
	port int,
	label string,
	excludePorts map[int]bool,
) (Target, error) {
	host, portNum, _, err := ParseLoopbackTarget(rawURL, port)
	if err != nil {
		return Target{}, err
	}
	if excludePorts != nil && excludePorts[portNum] {
		return Target{}, errors.New("port is reserved by Modex host services")
	}
	probedHost, listening := ProbeLoopback(ctx, host, portNum)
	if listening {
		host = probedHost
	} else if host == "localhost" {
		host = "127.0.0.1"
	}
	normalizedURL := FormatLoopbackURL(host, portNum)
	cleanLabel := SanitizeLabel(label)
	if cleanLabel == "" {
		cleanLabel = fmt.Sprintf("localhost:%d", portNum)
	}
	cleanWS := strings.TrimSpace(workspace)
	canonWS := canonicalWorkspace(cleanWS)

	r.mu.Lock()
	defer r.mu.Unlock()

	existingID := ""
	for id, existing := range r.targets {
		if existing.Port == portNum && canonicalWorkspace(existing.Workspace) == canonWS {
			existingID = id
			break
		}
	}
	if existingID == "" && len(r.targets) >= MaxTargets {
		return Target{}, fmt.Errorf("preview registry limit reached (max %d targets)", MaxTargets)
	}
	id := existingID
	created := time.Now().UTC()
	if id == "" {
		id = randomPreviewID()
	} else if prev, ok := r.targets[id]; ok && !prev.CreatedAt.IsZero() {
		created = prev.CreatedAt
	}
	target := Target{
		ID:             id,
		ConversationID: strings.TrimSpace(conversationID),
		Workspace:      cleanWS,
		URL:            normalizedURL,
		Host:           host,
		Port:           portNum,
		Label:          cleanLabel,
		Source:         SourceRegistered,
		Listening:      listening,
		WorkspaceMatch: cleanWS != "",
		CreatedAt:      created,
	}
	r.targets[id] = target
	return target, nil
}

func (r *MemoryRegistry) Unregister(id string) {
	r.UnregisterWithStatus(id)
}

// UnregisterWithStatus removes a target by ID and reports whether one was removed.
func (r *MemoryRegistry) UnregisterWithStatus(id string) bool {
	key := strings.TrimSpace(id)
	if key == "" {
		return false
	}
	r.mu.Lock()
	_, ok := r.targets[key]
	if ok {
		delete(r.targets, key)
	}
	r.mu.Unlock()
	return ok
}

func (r *MemoryRegistry) Resolve(id string) (Target, bool) {
	r.mu.RLock()
	t, ok := r.targets[id]
	r.mu.RUnlock()
	return t, ok
}

func (r *MemoryRegistry) List(workspace string) []Target {
	canonWS := canonicalWorkspace(workspace)
	r.mu.RLock()
	out := make([]Target, 0, len(r.targets))
	for _, t := range r.targets {
		if canonWS == "" || canonicalWorkspace(t.Workspace) == canonWS {
			out = append(out, t)
		}
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ListAll returns every registered target, marking WorkspaceMatch against workspace.
func (r *MemoryRegistry) ListAll(workspace string) []Target {
	r.mu.RLock()
	out := make([]Target, 0, len(r.targets))
	for _, t := range r.targets {
		t.WorkspaceMatch = workspace != "" && workspacesMatch(workspace, t.Workspace)
		out = append(out, t)
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].WorkspaceMatch != out[j].WorkspaceMatch {
			return out[i].WorkspaceMatch
		}
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].ID < out[j].ID
	})
	return out
}
