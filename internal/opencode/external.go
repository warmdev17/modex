package opencode

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/execution"
)

const (
	maxServiceDescriptorSize = 64 << 10
	maxDiscoveryPages        = 20
	maxDiscoveryCandidates   = 2000
	discoveryTimeout         = 10 * time.Second
)

var (
	errExternalServiceMissing = errors.New("external opencode service not configured")
	errExternalServiceInvalid = errors.New("external opencode service descriptor is invalid")
)

type externalServiceConfig struct {
	id          string
	version     string
	baseURL     string
	password    string
	fingerprint [sha256.Size]byte
}

func defaultExternalServicePath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "opencode", "service.json")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "state", "opencode", "service.json")
}

func validateExternalServiceURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 256 || strings.ContainsAny(raw, "\r\n\x00") {
		return "", errExternalServiceInvalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errExternalServiceInvalid
	}
	if u.Path != "" && u.Path != "/" {
		return "", errExternalServiceInvalid
	}
	host := strings.ToLower(u.Hostname())
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return "", errExternalServiceInvalid
	}
	portStr := u.Port()
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", errExternalServiceInvalid
	}
	if host == "::1" {
		return fmt.Sprintf("http://[::1]:%d", port), nil
	}
	return fmt.Sprintf("http://%s:%d", host, port), nil
}

// readExternalService validates and parses OpenCode's private service.json.
// Returned errors are intentionally generic so passwords and loopback URLs
// never escape into responses or logs.
func readExternalService(path string) (externalServiceConfig, error) {
	if strings.TrimSpace(path) == "" || !filepath.IsAbs(path) {
		return externalServiceConfig{}, errExternalServiceMissing
	}
	f, err := openPrivateFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return externalServiceConfig{}, errExternalServiceMissing
	} else if err != nil {
		return externalServiceConfig{}, errExternalServiceInvalid
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxServiceDescriptorSize+1))
	if err != nil || len(raw) == 0 || len(raw) > maxServiceDescriptorSize {
		return externalServiceConfig{}, errExternalServiceInvalid
	}
	var desc struct {
		ID       string `json:"id"`
		Version  string `json:"version"`
		URL      string `json:"url"`
		PID      int    `json:"pid"`
		Password string `json:"password"`
	}
	if json.Unmarshal(raw, &desc) != nil {
		return externalServiceConfig{}, errExternalServiceInvalid
	}
	if desc.PID < 0 {
		return externalServiceConfig{}, errExternalServiceInvalid
	}
	if desc.PID > 0 && !processAlive(desc.PID) {
		return externalServiceConfig{}, errExternalServiceMissing
	}
	baseURL, err := validateExternalServiceURL(desc.URL)
	if err != nil {
		return externalServiceConfig{}, err
	}
	if desc.Password == "" || len(desc.Password) > 4096 || strings.ContainsAny(desc.Password, "\r\n\x00") {
		return externalServiceConfig{}, errExternalServiceInvalid
	}
	if desc.Version != "" && !compatibleVersion(desc.Version) {
		return externalServiceConfig{}, errors.New("OpenCode 2.4 or newer in the 2.x series is required")
	}
	fp := sha256.Sum256([]byte(desc.ID + "\x00" + baseURL + "\x00" + desc.Password))
	return externalServiceConfig{
		id:          desc.ID,
		version:     desc.Version,
		baseURL:     baseURL,
		password:    desc.Password,
		fingerprint: fp,
	}, nil
}

func (r *Router) externalServiceFile() string {
	r.mu.Lock()
	override := r.externalServicePath
	r.mu.Unlock()
	if override != "" {
		return override
	}
	return defaultExternalServicePath()
}

// SetExternalServicePath overrides the OpenCode service.json path (used by tests).
func (r *Router) SetExternalServicePath(path string) {
	r.mu.Lock()
	r.externalServicePath = path
	r.mu.Unlock()
}

// SetDiscoveryCacheTTL configures how long external OpenCode discovery results stay fresh.
func (r *Router) SetDiscoveryCacheTTL(ttl time.Duration) {
	r.discoveryMu.Lock()
	r.discoveryTTL = ttl
	r.discoveryMu.Unlock()
}

// PrepareThreadDiscovery captures discovery state in command order for background execution.
func (r *Router) PrepareThreadDiscovery() func(context.Context, string, bool) error {
	return func(ctx context.Context, workspace string, all bool) error {
		return r.DiscoverThreads(ctx, workspace, all)
	}
}

// WarmDiscovery pre-warms external OpenCode session discovery asynchronously at startup.
func (r *Router) WarmDiscovery() {
	r.mu.Lock()
	if r.closing || r.cwd == "" || r.ctx == nil || r.ctx.Err() != nil {
		r.mu.Unlock()
		return
	}
	r.discoveryMu.Lock()
	if r.discoveryTTL <= 0 || r.discoveryWarm {
		r.discoveryMu.Unlock()
		r.mu.Unlock()
		return
	}
	r.discoveryWarm = true
	workspace := r.cwd
	// Register with discoveryWG while r.mu is still held (!r.closing) so Close() cannot
	// reach discoveryWG.Wait() concurrently with discoveryWG.Add(1).
	r.discoveryWG.Add(1)
	r.discoveryMu.Unlock()
	r.mu.Unlock()
	go func() {
		defer r.discoveryWG.Done()
		defer func() {
			r.discoveryMu.Lock()
			r.discoveryWarm = false
			r.discoveryMu.Unlock()
		}()
		_ = r.DiscoverThreads(r.ctx, workspace, true)
	}()
}

func (r *Router) lockDiscovery(ctx context.Context) error {
	if r.discoveryLock == nil {
		return nil
	}
	var routerDone <-chan struct{}
	if r.ctx != nil {
		routerDone = r.ctx.Done()
	}
	select {
	case r.discoveryLock <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-routerDone:
		return r.ctx.Err()
	}
}

func (r *Router) discoveryCacheHit(workspace string, all bool, fp [sha256.Size]byte) bool {
	r.discoveryMu.Lock()
	defer r.discoveryMu.Unlock()
	if r.discoveryTTL <= 0 || r.discoveryAt.IsZero() || time.Since(r.discoveryAt) >= r.discoveryTTL {
		return false
	}
	if r.discoveryFingerprint != fp {
		return false
	}
	return r.discoveryAll || (!all && r.discoveryScope == workspace)
}

func (r *Router) markDiscoveryFresh(workspace string, all bool, fp [sha256.Size]byte) {
	r.discoveryMu.Lock()
	r.discoveryAt = time.Now()
	r.discoveryAll = all
	r.discoveryScope = workspace
	r.discoveryFingerprint = fp
	r.discoveryMu.Unlock()
}

// DiscoverThreads discovers top-level sessions from the user's external
// `opencode serve --service` descriptor and adopts new ones into the registry
// with source="external". If no service.json exists and no external sessions
// have been adopted yet, discovery returns nil cleanly.
func (r *Router) DiscoverThreads(ctx context.Context, workspace string, all bool) error {
	if r.ctx != nil && r.ctx.Err() != nil {
		return r.ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.loadErr != nil {
		return r.loadErr
	}
	if !all {
		canonical, err := canonicalWorkspace(workspace)
		if err != nil {
			return err
		}
		workspace = canonical
	} else if workspace != "" {
		if canonical, err := canonicalWorkspace(workspace); err == nil {
			workspace = canonical
		}
	}

	cfg, err := readExternalService(r.externalServiceFile())
	if errors.Is(err, errExternalServiceMissing) {
		return nil
	}
	if err != nil {
		return err
	}

	if r.discoveryCacheHit(workspace, all, cfg.fingerprint) {
		return nil
	}
	if err := r.lockDiscovery(ctx); err != nil {
		return err
	}
	if r.discoveryLock != nil {
		defer func() { <-r.discoveryLock }()
	}
	if r.discoveryCacheHit(workspace, all, cfg.fingerprint) {
		return nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	if r.ctx != nil {
		stop := context.AfterFunc(r.ctx, cancel)
		defer stop()
	}

	httpClient := &http.Client{
		Transport: &authTransport{
			base:     http.DefaultTransport,
			username: authUsername,
			password: cfg.password,
		},
	}
	client := NewClient(cfg.baseURL, httpClient, workspace)
	info, err := client.Info(reqCtx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("external OpenCode service is unavailable")
	}
	if !compatibleVersion(info.Version) {
		return errors.New("OpenCode 2.4 or newer in the 2.x series is required")
	}

	type canonicalResult struct {
		path string
		ok   bool
	}
	canonicalCache := map[string]canonicalResult{}
	resolveDir := func(raw string) (string, bool) {
		if res, ok := canonicalCache[raw]; ok {
			return res.path, res.ok
		}
		p, err := canonicalWorkspace(raw)
		res := canonicalResult{path: p, ok: err == nil}
		canonicalCache[raw] = res
		return res.path, res.ok
	}

	dirQuery := ""
	if !all {
		dirQuery = workspace
	}
	var candidates []externalCandidate
	seenCursors := map[[sha256.Size]byte]struct{}{}
	seenKeys := map[string]bool{}
	liveNative := map[string]bool{}
	var preScanExternalIDs map[string]bool
	if all {
		preScanExternalIDs = r.registry.externalIDSnapshot()
	}
	completedFullScan := false
	cursor := ""
	for pageIdx := 0; pageIdx < maxDiscoveryPages; pageIdx++ {
		if err := reqCtx.Err(); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("external OpenCode discovery timed out")
		}
		page, err := client.ListSessionsPage(reqCtx, 100, dirQuery, cursor)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("external OpenCode session listing failed")
		}
		for _, s := range page.Data {
			if s.ParentID != "" || !validRegistryText(s.ID) {
				continue
			}
			liveNative[s.ID] = true
			if s.Location.Directory == "" {
				continue
			}
			dir, ok := resolveDir(s.Location.Directory)
			if !ok || (!all && dir != workspace) {
				continue
			}
			key := dir + "\x00" + s.ID
			if seenKeys[key] {
				continue
			}
			seenKeys[key] = true
			candidates = append(candidates, externalCandidate{
				Native:    s.ID,
				Workspace: dir,
				Name:      safePreview(s.Title),
				UpdatedAt: normalizeOpenCodeTimestampMs(s.Time.Updated),
			})
			if len(candidates) >= maxDiscoveryCandidates {
				break
			}
		}
		if len(candidates) >= maxDiscoveryCandidates {
			break
		}
		if len(page.Data) == 0 || page.Cursor.Next == nil || *page.Cursor.Next == "" {
			completedFullScan = all
			break
		}
		next := *page.Cursor.Next
		digest := sha256.Sum256([]byte(next))
		if _, exists := seenCursors[digest]; exists {
			return errors.New("external OpenCode session cursor repeated")
		}
		seenCursors[digest] = struct{}{}
		cursor = next
	}

	if err := r.registry.adoptExternal(candidates); err != nil {
		return err
	}
	if completedFullScan {
		busyNative := r.busyExternalNativeIDs()
		if err := r.registry.pruneMissingExternal(liveNative, busyNative, preScanExternalIDs); err != nil {
			return err
		}
	}
	r.markDiscoveryFresh(workspace, all, cfg.fingerprint)
	return nil
}

type externalUnavailableError struct {
	cause error
}

func normalizeOpenCodeTimestampMs(raw int64) int64 {
	if raw <= 0 {
		return 0
	}
	if raw < 1_000_000_000_000 {
		return raw * 1000
	}
	return raw
}

func (e externalUnavailableError) Error() string { return "external OpenCode service is unavailable" }
func (e externalUnavailableError) Unwrap() error { return e.cause }

func (r *Router) busyExternalNativeIDs() map[string]bool {
	r.mu.Lock()
	ws := make([]*managedWorkspace, 0, len(r.externalWorkspaces))
	for _, w := range r.externalWorkspaces {
		if w != nil {
			ws = append(ws, w)
		}
	}
	r.mu.Unlock()
	busy := map[string]bool{}
	for _, w := range ws {
		if w.synth != nil {
			for _, sid := range w.synth.ActiveSessions() {
				busy[sid] = true
			}
			for _, sid := range w.synth.StartingSessions() {
				busy[sid] = true
			}
		}
		if w.decisions != nil {
			for _, dec := range w.decisions.Pending() {
				if dec.sessionID != "" {
					busy[dec.sessionID] = true
				}
			}
		}
	}
	return busy
}

func (r *Router) externalWorkspace(path string) (*managedWorkspace, error) {
	cfg, err := readExternalService(r.externalServiceFile())
	if err != nil {
		if errors.Is(err, errExternalServiceMissing) {
			return nil, externalUnavailableError{cause: errExternalServiceMissing}
		}
		return nil, errors.New("external OpenCode service is unavailable")
	}
	r.mu.Lock()
	if r.loadErr != nil {
		r.mu.Unlock()
		return nil, r.loadErr
	}
	if r.closing || (r.ctx != nil && r.ctx.Err() != nil) {
		r.mu.Unlock()
		return nil, errors.New("OpenCode runtime is closed")
	}
	var evicted []*managedWorkspace
	var coord *execution.Coordinator
	if r.externalHTTP == nil || r.externalFingerprint != cfg.fingerprint {
		if r.externalCancel != nil {
			r.externalCancel()
		}
		coord = r.coordinator
		for _, prev := range r.externalWorkspaces {
			if prev != nil && prev.synth != nil {
				evicted = append(evicted, prev)
			}
		}
		parentCtx := r.ctx
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		extCtx, extCancel := context.WithCancel(parentCtx)
		r.externalCtx = extCtx
		r.externalCancel = extCancel
		r.externalWorkspaces = map[string]*managedWorkspace{}
		r.externalFingerprint = cfg.fingerprint
		r.externalBaseURL = cfg.baseURL
		r.externalPassword = cfg.password
		r.externalHTTP = &http.Client{
			Transport: &authTransport{
				base:     http.DefaultTransport,
				username: authUsername,
				password: cfg.password,
			},
		}
	}
	if w := r.externalWorkspaces[path]; w != nil {
		r.mu.Unlock()
		clearEvictedCoordinatorEntries(coord, evicted)
		return w, nil
	}
	w := r.newWorkspaceLocked(sourceExternal, path, r.externalBaseURL, r.externalHTTP, r.externalCtx)
	r.externalWorkspaces[path] = w
	r.mu.Unlock()
	clearEvictedCoordinatorEntries(coord, evicted)
	return w, nil
}

func clearEvictedCoordinatorEntries(coord *execution.Coordinator, evicted []*managedWorkspace) {
	if coord == nil || len(evicted) == 0 {
		return
	}
	for _, w := range evicted {
		w.synth.ClearCoordinatorEntries()
	}
}
