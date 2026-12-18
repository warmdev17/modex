package accounts

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	defaultReadinessTTL    = 60 * time.Second
	deviceLoginTimeout     = 15 * time.Minute
	deviceCodeWaitTimeout  = 8 * time.Second
	maxDeviceAuthOutputLen = 64 * 1024
)

var (
	ansiEscapePattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	deviceURLPattern  = regexp.MustCompile(`https://[A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=%-]+`)
	deviceCodePattern = regexp.MustCompile(`\b[A-Z0-9]{4,5}-[A-Z0-9]{4,5}\b`)
)

// AccountOption represents one selectable account entry for a runtime.
type AccountOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Active      bool   `json:"active"`
	Ready       bool   `json:"ready"`
	AuthStatus  string `json:"auth_status,omitempty"`
	AuthSummary string `json:"auth_summary,omitempty"`
	Integration string `json:"integration,omitempty"`
	Removable   bool   `json:"removable"`
	CreatedAt   int64  `json:"created_at,omitempty"`
}

// AgentAccountSummary describes live auth state and available accounts for one runtime.
type AgentAccountSummary struct {
	Agent              string          `json:"agent"`
	Label              string          `json:"label"`
	MultiAccount       bool            `json:"multi_account"`
	Installed          bool            `json:"installed"`
	Ready              bool            `json:"ready"`
	AuthStatus         string          `json:"auth_status"`
	AuthSummary        string          `json:"auth_summary,omitempty"`
	Reason             string          `json:"reason,omitempty"`
	ActiveAccountID    string          `json:"active_account_id,omitempty"`
	ActiveAccountLabel string          `json:"active_account_label,omitempty"`
	Note               string          `json:"note,omitempty"`
	Accounts           []AccountOption `json:"accounts"`
}

// LoginStartResult describes the host-mediated or device-code sign-in workflow.
type LoginStartResult struct {
	LoginID         string `json:"login_id,omitempty"`
	Mode            string `json:"mode"` // "device_code" | "host_cli" | "unsupported"
	Agent           string `json:"agent"`
	AccountID       string `json:"account_id"`
	VerificationURL string `json:"verification_url,omitempty"`
	UserCode        string `json:"user_code,omitempty"`
	ExpiresInSec    int    `json:"expires_in_sec,omitempty"`
	Command         string `json:"command,omitempty"`
	Note            string `json:"note,omitempty"`
}

// RuntimeCallbacks wires host runtime read/switch actions cleanly into Manager.
type RuntimeCallbacks struct {
	CodexBin         string
	ClaudeBin        string
	OpenCodeBin      string
	DefaultCodexHome string
	BaseEnv          []string

	ProbeOtherReadiness func(ctx context.Context, agentID, workspace string) map[string]any
	SwitchCodexHome     func(ctx context.Context, dir string) error
	SwitchClaudeDir     func(dir string) error
	OpenCodeHasActive   func() bool
	InvalidateRuntime   func(agentID string)
	Emit                func(method string, payload any)

	LookPath        LookPathFunc
	RunCommand      CommandRunner
	StartDeviceAuth DeviceAuthStarter
	ReadinessTTL    time.Duration
}

// DeviceAuthProcess abstracts a long-lived device-code login child for tests.
type DeviceAuthProcess interface {
	Output() io.Reader
	Wait() error
	Kill() error
}

// DeviceAuthStarter spawns `codex login --device-auth` cleanly.
type DeviceAuthStarter func(ctx context.Context, binary string, env []string) (DeviceAuthProcess, error)

type activeLogin struct {
	readyCh  chan struct{}
	starting bool
	result   LoginStartResult
	startErr error
	cancel   context.CancelFunc
}

type probeCacheEntry struct {
	at     time.Time
	result AuthProbeResult
}

// Manager coordinates profile persistence, readiness/auth probing, safe switching,
// and Codex device-code sign-in workflows without ever exposing secrets over RPC.
type Manager struct {
	store *Store
	cb    RuntimeCallbacks

	opMu       sync.Mutex
	mu         sync.Mutex
	probeEpoch uint64
	probeCache map[string]probeCacheEntry
	logins     map[string]*activeLogin
	wg         sync.WaitGroup
	closed     bool
}

// NewManager creates an account Manager backed by Store and runtime callbacks.
func NewManager(store *Store, cb RuntimeCallbacks) *Manager {
	if cb.CodexBin == "" {
		cb.CodexBin = "codex"
	}
	if cb.ClaudeBin == "" {
		cb.ClaudeBin = "claude"
	}
	if cb.OpenCodeBin == "" {
		cb.OpenCodeBin = "opencode"
	}
	if len(cb.BaseEnv) == 0 {
		cb.BaseEnv = os.Environ()
	}
	if cb.LookPath == nil {
		cb.LookPath = exec.LookPath
	}
	if cb.RunCommand == nil {
		cb.RunCommand = defaultCommandRunner
	}
	if cb.StartDeviceAuth == nil {
		cb.StartDeviceAuth = defaultDeviceAuthStarter
	}
	if cb.ReadinessTTL <= 0 {
		cb.ReadinessTTL = defaultReadinessTTL
	}
	return &Manager{
		store:      store,
		cb:         cb,
		probeCache: map[string]probeCacheEntry{},
		logins:     map[string]*activeLogin{},
	}
}

func (m *Manager) isClosed() bool {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	return closed
}

// Close cancels active device-code logins and waits for goroutines to exit cleanly.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.probeEpoch++
	cancels := make([]context.CancelFunc, 0, len(m.logins))
	for _, entry := range m.logins {
		if entry.cancel != nil {
			cancels = append(cancels, entry.cancel)
		}
	}
	m.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	m.wg.Wait()
}

// InvalidateCache drops cached probe status for an agent (or all agents if "").
func (m *Manager) InvalidateCache(agent string) {
	m.mu.Lock()
	m.probeEpoch++
	if agent == "" {
		m.probeCache = map[string]probeCacheEntry{}
	} else {
		prefix := agent + ":"
		for k := range m.probeCache {
			if strings.HasPrefix(k, prefix) || k == agent {
				delete(m.probeCache, k)
			}
		}
	}
	m.mu.Unlock()
	if m.cb.InvalidateRuntime != nil {
		if agent == "" {
			for _, id := range []string{"codex", "claude", "opencode", "antigravity"} {
				m.cb.InvalidateRuntime(id)
			}
		} else {
			m.cb.InvalidateRuntime(agent)
		}
	}
}

// ActiveProfileDir returns the host directory for the active profile of agent,
// or "" if using host defaults or if Store is nil.
func (m *Manager) ActiveProfileDir(agent string) string {
	if m == nil || m.store == nil {
		return ""
	}
	dir, err := m.store.ActiveProfileDir(agent)
	if err != nil {
		return ""
	}
	return dir
}

// ProbeActiveCodex returns cached/live Codex auth readiness for the active profile.
func (m *Manager) ProbeActiveCodex(ctx context.Context) AuthProbeResult {
	activeID := DefaultAccountID
	if m.store != nil {
		activeID = m.store.ActiveAccountID("codex")
	}
	return m.probeIsolated(ctx, "codex", activeID)
}

// ListAccounts returns account summaries for agentID (or all 4 built-in runtimes if empty).
func (m *Manager) ListAccounts(ctx context.Context, agentID, workspace string) ([]AgentAccountSummary, error) {
	if agentID != "" {
		if !validAgentID(agentID) {
			return nil, errors.New("unknown agent")
		}
		return []AgentAccountSummary{m.SummarizeAgent(ctx, agentID, workspace)}, nil
	}
	order := []string{"codex", "antigravity", "opencode", "claude"}
	out := make([]AgentAccountSummary, len(order))
	var wg sync.WaitGroup
	for i, id := range order {
		wg.Add(1)
		go func(idx int, rt string) {
			defer wg.Done()
			out[idx] = m.SummarizeAgent(ctx, rt, workspace)
		}(i, id)
	}
	wg.Wait()
	return out, nil
}

// SummarizeAgent builds the full non-secret account & auth state for one runtime.
func (m *Manager) SummarizeAgent(ctx context.Context, agentID, workspace string) AgentAccountSummary {
	switch agentID {
	case "codex", "claude":
		return m.summarizeIsolatedAgent(ctx, agentID)
	case "opencode":
		return m.summarizeOpenCodeAgent(ctx, workspace)
	case "antigravity":
		return m.summarizeOtherAgent(ctx, "antigravity", "Antigravity", workspace,
			"Antigravity uses the host Google account login (~/.gemini).")
	default:
		return AgentAccountSummary{Agent: agentID, Label: agentID, AuthStatus: "unavailable", Reason: "Unknown agent"}
	}
}

func (m *Manager) summarizeIsolatedAgent(ctx context.Context, agentID string) AgentAccountSummary {
	label := "Codex"
	note := "Profiles use isolated host directories; switch accounts cleanly when no turn or approval is active."
	if agentID == "claude" {
		label = "Claude Code"
	}
	activeID := DefaultAccountID
	var custom []ProfileRecord
	if m.store != nil {
		activeID = m.store.ActiveAccountID(agentID)
		custom = m.store.ListProfiles(agentID)
	}
	options := make([]AccountOption, 0, 1+len(custom))
	defaultProbe := m.probeIsolated(ctx, agentID, DefaultAccountID)
	options = append(options, AccountOption{
		ID:          DefaultAccountID,
		Label:       "Host default",
		Active:      activeID == DefaultAccountID,
		Ready:       defaultProbe.Ready,
		AuthStatus:  defaultProbe.AuthStatus,
		AuthSummary: defaultProbe.AuthSummary,
		Removable:   false,
	})
	activeProbe := defaultProbe
	activeLabel := "Host default"
	for _, rec := range custom {
		p := m.probeIsolated(ctx, agentID, rec.ID)
		isActive := rec.ID == activeID
		if isActive {
			activeProbe = p
			activeLabel = rec.Label
		}
		options = append(options, AccountOption{
			ID:          rec.ID,
			Label:       rec.Label,
			Active:      isActive,
			Ready:       p.Ready,
			AuthStatus:  p.AuthStatus,
			AuthSummary: p.AuthSummary,
			Removable:   !isActive,
			CreatedAt:   rec.CreatedAt,
		})
	}
	return AgentAccountSummary{
		Agent:              agentID,
		Label:              label,
		MultiAccount:       true,
		Installed:          activeProbe.Installed,
		Ready:              activeProbe.Ready,
		AuthStatus:         activeProbe.AuthStatus,
		AuthSummary:        activeProbe.AuthSummary,
		Reason:             activeProbe.Reason,
		ActiveAccountID:    activeID,
		ActiveAccountLabel: activeLabel,
		Note:               note,
		Accounts:           options,
	}
}

func (m *Manager) summarizeOpenCodeAgent(ctx context.Context, workspace string) AgentAccountSummary {
	ready := false
	installed := true
	reason := ""
	if m.cb.ProbeOtherReadiness != nil {
		entry := m.cb.ProbeOtherReadiness(ctx, "opencode", workspace)
		ready, _ = entry["ready"].(bool)
		if r, ok := entry["reason"].(string); ok {
			reason = r
		}
	}
	creds, found, credErr := ListOpenCodeCredentials(ctx, m.cb.OpenCodeBin, m.cb.BaseEnv, m.cb.LookPath, m.cb.RunCommand)
	if !found {
		installed = false
	}
	recordedActive := ""
	if m.store != nil {
		recordedActive = m.store.ActiveAccountID("opencode")
	}
	explicitIntegActive := map[string]bool{}
	hasLiveRecorded := false
	for _, c := range creds {
		if c.Type == "credential" && c.Active {
			explicitIntegActive[c.Integration] = true
		}
		if recordedActive != "" && c.ID == recordedActive {
			hasLiveRecorded = true
		}
	}
	options := make([]AccountOption, 0, len(creds))
	activeID := ""
	activeLabel := ""
	credCount := 0
	for _, c := range creds {
		if c.Type == "credential" {
			credCount++
		}
		isAct := c.Active || (c.Type == "credential" && hasLiveRecorded && c.ID == recordedActive && !explicitIntegActive[c.Integration])
		if c.Type == "credential" && isAct && activeID == "" {
			activeID = c.ID
			activeLabel = c.Label
		}
		options = append(options, AccountOption{
			ID:          c.ID,
			Label:       c.Label,
			Active:      isAct,
			Ready:       true,
			AuthStatus:  "authenticated",
			AuthSummary: c.Method,
			Integration: c.Integration,
			Removable:   false,
		})
	}
	if activeID == "" {
		for _, opt := range options {
			if opt.Active {
				activeID = opt.ID
				activeLabel = opt.Label
				break
			}
		}
	}
	if activeID == "" && len(options) > 0 {
		options[0].Active = true
		activeID = options[0].ID
		activeLabel = options[0].Label
	}
	authStatus := "unavailable"
	authSummary := ""
	switch {
	case !installed:
		authStatus = "unavailable"
	case ready || len(options) > 0:
		authStatus = "authenticated"
		if len(options) > 0 {
			authSummary = fmt.Sprintf("%d integration(s)", len(options))
		} else {
			authSummary = "Configured"
		}
	case credErr != nil:
		authStatus = "unknown"
	default:
		authStatus = "signed_out"
	}
	if activeLabel == "" {
		activeLabel = "Host OpenCode"
	}
	return AgentAccountSummary{
		Agent:              "opencode",
		Label:              "OpenCode",
		MultiAccount:       credCount > 1,
		Installed:          installed,
		Ready:              ready,
		AuthStatus:         authStatus,
		AuthSummary:        authSummary,
		Reason:             reason,
		ActiveAccountID:    activeID,
		ActiveAccountLabel: activeLabel,
		Note:               "OpenCode credentials are discovered from 'opencode auth list'. Run 'opencode auth login' on the host to add more accounts.",
		Accounts:           options,
	}
}

func (m *Manager) summarizeOtherAgent(ctx context.Context, agentID, label, workspace, note string) AgentAccountSummary {
	ready := false
	reason := ""
	if m.cb.ProbeOtherReadiness != nil {
		entry := m.cb.ProbeOtherReadiness(ctx, agentID, workspace)
		ready, _ = entry["ready"].(bool)
		if r, ok := entry["reason"].(string); ok {
			reason = r
		}
	}
	authStatus := "signed_out"
	authSummary := ""
	installed := true
	if ready {
		authStatus = "authenticated"
		authSummary = "Host Google login"
	} else if strings.Contains(strings.ToLower(reason), "install") {
		installed = false
		authStatus = "unavailable"
	}
	return AgentAccountSummary{
		Agent:              agentID,
		Label:              label,
		MultiAccount:       false,
		Installed:          installed,
		Ready:              ready,
		AuthStatus:         authStatus,
		AuthSummary:        authSummary,
		Reason:             reason,
		ActiveAccountID:    DefaultAccountID,
		ActiveAccountLabel: "Host Google login",
		Note:               note,
		Accounts: []AccountOption{{
			ID:          DefaultAccountID,
			Label:       "Host Google login",
			Active:      true,
			Ready:       ready,
			AuthStatus:  authStatus,
			AuthSummary: authSummary,
			Removable:   false,
		}},
	}
}

func (m *Manager) probeIsolated(ctx context.Context, agentID, accountID string) AuthProbeResult {
	key := agentID + ":" + accountID
	m.mu.Lock()
	epoch := m.probeEpoch
	if cached, ok := m.probeCache[key]; ok && time.Since(cached.at) < m.cb.ReadinessTTL {
		res := cached.result
		m.mu.Unlock()
		return res
	}
	m.mu.Unlock()

	var dir string
	if accountID == DefaultAccountID && agentID == "codex" && m.cb.DefaultCodexHome != "" {
		dir = m.cb.DefaultCodexHome
	} else if m.store != nil && accountID != DefaultAccountID {
		resolved, err := m.store.ProfileDir(agentID, accountID)
		if err != nil {
			return AuthProbeResult{
				Installed:  true,
				Ready:      false,
				AuthStatus: "unavailable",
				Reason:     err.Error(),
			}
		}
		dir = resolved
	}
	var res AuthProbeResult
	switch agentID {
	case "codex":
		env := EnvWithProfile(m.cb.BaseEnv, "CODEX_HOME", dir)
		res = ProbeCodex(ctx, m.cb.CodexBin, env, m.cb.LookPath, m.cb.RunCommand)
	case "claude":
		env := EnvWithProfile(m.cb.BaseEnv, "CLAUDE_CONFIG_DIR", dir)
		res = ProbeClaude(ctx, m.cb.ClaudeBin, env, m.cb.LookPath, m.cb.RunCommand)
	}
	if ctx.Err() == nil && res.AuthStatus != "unknown" {
		m.mu.Lock()
		if !m.closed && m.probeEpoch == epoch {
			m.probeCache[key] = probeCacheEntry{at: time.Now(), result: res}
		}
		m.mu.Unlock()
	}
	return res
}

// CreateAccount creates an isolated host account profile for codex or claude.
func (m *Manager) CreateAccount(ctx context.Context, agentID, label string) (ProfileRecord, AgentAccountSummary, error) {
	if m.store == nil {
		return ProfileRecord{}, AgentAccountSummary{}, errors.New("account store unavailable")
	}
	rec, err := m.store.CreateProfile(agentID, label)
	if err != nil {
		return ProfileRecord{}, AgentAccountSummary{}, err
	}
	m.InvalidateCache(agentID)
	sum := m.SummarizeAgent(ctx, agentID, "")
	m.emitAccountsUpdated(ctx)
	return rec, sum, nil
}

// DeleteAccount deletes a non-default, non-active isolated profile.
func (m *Manager) DeleteAccount(ctx context.Context, agentID, accountID string) (AgentAccountSummary, error) {
	if m.store == nil {
		return AgentAccountSummary{}, errors.New("account store unavailable")
	}
	m.opMu.Lock()
	m.mu.Lock()
	activeLoginRunning := m.logins[agentID+":"+accountID] != nil
	m.mu.Unlock()
	if activeLoginRunning {
		m.opMu.Unlock()
		return AgentAccountSummary{}, errors.New("Cancel active sign-in before deleting this profile")
	}
	if err := m.store.DeleteProfile(agentID, accountID); err != nil {
		m.opMu.Unlock()
		return AgentAccountSummary{}, err
	}
	m.opMu.Unlock()
	m.InvalidateCache(agentID)
	sum := m.SummarizeAgent(ctx, agentID, "")
	m.emitAccountsUpdated(ctx)
	return sum, nil
}

// SwitchAccount switches the active host account for codex, claude, or opencode.
func (m *Manager) SwitchAccount(ctx context.Context, agentID, accountID, integration string) (AgentAccountSummary, error) {
	if m.store == nil {
		return AgentAccountSummary{}, errors.New("account store unavailable")
	}
	m.opMu.Lock()
	switch agentID {
	case "codex":
		if m.store.ActiveAccountID("codex") == normalizeAccountID(accountID) {
			m.opMu.Unlock()
			return m.SummarizeAgent(ctx, "codex", ""), nil
		}
		dir, err := m.store.ProfileDir("codex", accountID)
		if err != nil {
			m.opMu.Unlock()
			return AgentAccountSummary{}, err
		}
		if m.cb.SwitchCodexHome != nil {
			if err := m.cb.SwitchCodexHome(ctx, dir); err != nil {
				m.opMu.Unlock()
				return AgentAccountSummary{}, err
			}
		}
		if err := m.store.SetActive("codex", accountID); err != nil {
			m.opMu.Unlock()
			return AgentAccountSummary{}, err
		}
		m.opMu.Unlock()
	case "claude":
		if m.store.ActiveAccountID("claude") == normalizeAccountID(accountID) {
			m.opMu.Unlock()
			return m.SummarizeAgent(ctx, "claude", ""), nil
		}
		dir, err := m.store.ProfileDir("claude", accountID)
		if err != nil {
			m.opMu.Unlock()
			return AgentAccountSummary{}, err
		}
		if m.cb.SwitchClaudeDir != nil {
			if err := m.cb.SwitchClaudeDir(dir); err != nil {
				m.opMu.Unlock()
				return AgentAccountSummary{}, err
			}
		}
		if err := m.store.SetActive("claude", accountID); err != nil {
			m.opMu.Unlock()
			return AgentAccountSummary{}, err
		}
		m.opMu.Unlock()
	case "opencode":
		if m.cb.OpenCodeHasActive != nil && m.cb.OpenCodeHasActive() {
			m.opMu.Unlock()
			return AgentAccountSummary{}, errors.New("cannot switch OpenCode account while a turn is running")
		}
		if strings.HasPrefix(accountID, "env:") {
			m.opMu.Unlock()
			return AgentAccountSummary{}, errors.New("environment variable credentials are always active")
		}
		creds, found, err := ListOpenCodeCredentials(ctx, m.cb.OpenCodeBin, m.cb.BaseEnv, m.cb.LookPath, m.cb.RunCommand)
		if !found || err != nil {
			m.opMu.Unlock()
			return AgentAccountSummary{}, errors.New("OpenCode CLI authentication is unavailable")
		}
		var target *OpenCodeCredential
		for i := range creds {
			c := &creds[i]
			if c.ID == accountID && (integration == "" || c.Integration == integration) {
				target = c
				break
			}
		}
		if target == nil || target.Type != "credential" {
			m.opMu.Unlock()
			return AgentAccountSummary{}, errors.New("OpenCode credential not found")
		}
		ocBin, err := m.cb.LookPath(m.cb.OpenCodeBin)
		if err != nil {
			m.opMu.Unlock()
			return AgentAccountSummary{}, errors.New("opencode binary unavailable")
		}
		pctx, cancel := context.WithTimeout(ctx, openCodeTimeout)
		defer cancel()
		_, _, exitCode, runErr := m.cb.RunCommand(pctx, ocBin, []string{"auth", "switch", target.Integration, target.ID}, m.cb.BaseEnv, "", maxProbeOutputBytes)
		if runErr != nil || exitCode != 0 {
			m.opMu.Unlock()
			return AgentAccountSummary{}, errors.New("opencode auth switch failed; inspect 'opencode auth list' on the host")
		}
		if err := m.store.SetActive("opencode", target.ID); err != nil {
			m.opMu.Unlock()
			return AgentAccountSummary{}, err
		}
		m.opMu.Unlock()
	case "antigravity":
		m.opMu.Unlock()
		return AgentAccountSummary{}, errors.New("Antigravity uses the host Google login directly")
	default:
		m.opMu.Unlock()
		return AgentAccountSummary{}, errors.New("unknown agent")
	}

	m.InvalidateCache(agentID)
	sum := m.SummarizeAgent(ctx, agentID, "")
	m.emitAccountsUpdated(ctx)
	return sum, nil
}

// StartLogin initiates in-app device code login (Codex) or returns safe host CLI guidance.
func (m *Manager) StartLogin(ctx context.Context, agentID, accountID string) (LoginStartResult, error) {
	if accountID == "" {
		accountID = DefaultAccountID
	}
	switch agentID {
	case "antigravity":
		return LoginStartResult{
			Mode:      "unsupported",
			Agent:     "antigravity",
			AccountID: DefaultAccountID,
			Note:      "Antigravity manages Google authentication directly on the host.",
		}, nil
	case "opencode":
		return LoginStartResult{
			Mode:      "host_cli",
			Agent:     "opencode",
			AccountID: accountID,
			Command:   "opencode auth login",
			Note:      "Run this command on the host computer to connect another OpenCode account, then tap Refresh.",
		}, nil
	case "claude":
		if m.store == nil {
			return LoginStartResult{}, errors.New("account store unavailable")
		}
		dir, err := m.store.ProfileDir("claude", accountID)
		if err != nil {
			return LoginStartResult{}, err
		}
		cmd := "claude auth login"
		if dir != "" {
			if strings.ContainsAny(dir, "\r\n\x00") {
				return LoginStartResult{}, errors.New("unsafe profile directory")
			}
			cmd = claudeLoginCommand(dir)
		}
		return LoginStartResult{
			Mode:      "host_cli",
			Agent:     "claude",
			AccountID: accountID,
			Command:   cmd,
			Note:      "Run this command on the host computer to sign in this Claude profile, then tap Refresh.",
		}, nil
	case "codex":
		return m.startCodexDeviceLogin(ctx, accountID)
	default:
		return LoginStartResult{}, errors.New("unknown agent")
	}
}

func (m *Manager) startCodexDeviceLogin(ctx context.Context, accountID string) (LoginStartResult, error) {
	if m.store == nil {
		return LoginStartResult{}, errors.New("account store unavailable")
	}
	m.opMu.Lock()
	dir, err := m.store.ProfileDir("codex", accountID)
	if err != nil {
		m.opMu.Unlock()
		return LoginStartResult{}, err
	}
	key := "codex:" + accountID

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		m.opMu.Unlock()
		return LoginStartResult{}, errors.New("account manager closing")
	}
	if existing, ok := m.logins[key]; ok {
		readyCh := existing.readyCh
		starting := existing.starting
		res := existing.result
		m.mu.Unlock()
		m.opMu.Unlock()
		if !starting || readyCh == nil {
			return res, nil
		}
		select {
		case <-readyCh:
			if existing.startErr != nil {
				return LoginStartResult{}, existing.startErr
			}
			return existing.result, nil
		case <-ctx.Done():
			return LoginStartResult{}, ctx.Err()
		}
	}
	pendingEntry := &activeLogin{readyCh: make(chan struct{}), starting: true}
	m.logins[key] = pendingEntry
	m.mu.Unlock()
	m.opMu.Unlock()

	failStart := func(err error) (LoginStartResult, error) {
		m.mu.Lock()
		if m.logins[key] == pendingEntry {
			delete(m.logins, key)
		}
		pendingEntry.startErr = err
		pendingEntry.starting = false
		m.mu.Unlock()
		close(pendingEntry.readyCh)
		return LoginStartResult{}, err
	}

	codexPath, err := m.cb.LookPath(m.cb.CodexBin)
	if err != nil {
		return failStart(errors.New("Install Codex CLI ('codex') on the host first."))
	}
	env := EnvWithProfile(m.cb.BaseEnv, "CODEX_HOME", dir)
	loginCtx, cancel := context.WithTimeout(context.Background(), deviceLoginTimeout)
	proc, err := m.cb.StartDeviceAuth(loginCtx, codexPath, env)
	if err != nil {
		cancel()
		return failStart(fmt.Errorf("failed to start Codex login: %w", err))
	}

	parsedCh := make(chan LoginStartResult, 1)
	readErrCh := make(chan error, 1)
	waitDone := make(chan error, 1)

	go func() {
		defer close(waitDone)
		waitDone <- proc.Wait()
	}()

	go func() {
		if closer, ok := proc.Output().(io.Closer); ok {
			defer closer.Close()
		}
		var buf strings.Builder
		reader := bufio.NewReader(io.LimitReader(proc.Output(), maxDeviceAuthOutputLen))
		var url, code string
		for {
			line, rerr := reader.ReadString('\n')
			if line != "" {
				clean := ansiEscapePattern.ReplaceAllString(line, "")
				buf.WriteString(clean)
				text := buf.String()
				if url == "" {
					if mURL := deviceURLPattern.FindString(text); mURL != "" {
						url = mURL
					}
				}
				if code == "" {
					if mCode := deviceCodePattern.FindString(text); mCode != "" {
						code = mCode
					}
				}
				if url != "" && code != "" {
					parsedCh <- LoginStartResult{
						VerificationURL: url,
						UserCode:        code,
						ExpiresInSec:    int(deviceLoginTimeout.Seconds()),
					}
					_, _ = io.Copy(io.Discard, reader)
					return
				}
			}
			if rerr != nil {
				if url != "" && code != "" {
					parsedCh <- LoginStartResult{
						VerificationURL: url,
						UserCode:        code,
						ExpiresInSec:    int(deviceLoginTimeout.Seconds()),
					}
				} else {
					readErrCh <- errors.New("Codex did not emit a device login code")
				}
				return
			}
		}
	}()

	waitCtx, waitCancel := context.WithTimeout(ctx, deviceCodeWaitTimeout)
	defer waitCancel()

	var parsed LoginStartResult
	select {
	case parsed = <-parsedCh:
	case rerr := <-readErrCh:
		cancel()
		_ = proc.Kill()
		<-waitDone
		return failStart(rerr)
	case werr := <-waitDone:
		cancel()
		if werr == nil {
			res := LoginStartResult{
				Mode:      "completed",
				Agent:     "codex",
				AccountID: accountID,
				Note:      "Codex profile is already signed in.",
			}
			m.mu.Lock()
			if m.logins[key] == pendingEntry {
				delete(m.logins, key)
			}
			pendingEntry.result = res
			pendingEntry.starting = false
			m.mu.Unlock()
			close(pendingEntry.readyCh)
			m.InvalidateCache("codex")
			m.emitAccountsUpdated(context.Background())
			return res, nil
		}
		return failStart(errors.New("Codex device login exited early"))
	case <-waitCtx.Done():
		cancel()
		_ = proc.Kill()
		<-waitDone
		return failStart(errors.New("Timed out waiting for Codex device login code"))
	}

	loginID := randomLoginID()
	parsed.LoginID = loginID
	parsed.Mode = "device_code"
	parsed.Agent = "codex"
	parsed.AccountID = accountID
	parsed.Note = "Open the verification URL in your browser and enter this one-time code."

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		_ = proc.Kill()
		<-waitDone
		return failStart(errors.New("account manager closing"))
	}
	pendingEntry.result = parsed
	pendingEntry.cancel = cancel
	pendingEntry.starting = false
	m.logins[loginID] = pendingEntry
	m.wg.Add(1)
	m.mu.Unlock()
	close(pendingEntry.readyCh)

	go func() {
		defer m.wg.Done()
		var runErr error
		select {
		case runErr = <-waitDone:
		case <-loginCtx.Done():
			_ = proc.Kill()
			<-waitDone
			runErr = loginCtx.Err()
		}
		cancel()

		m.mu.Lock()
		closed := m.closed
		if m.logins[key] == pendingEntry {
			delete(m.logins, key)
		}
		if m.logins[loginID] == pendingEntry {
			delete(m.logins, loginID)
		}
		m.mu.Unlock()

		status := "completed"
		errMsg := ""
		if runErr != nil {
			if errors.Is(loginCtx.Err(), context.Canceled) {
				status = "cancelled"
			} else {
				status = "failed"
				errMsg = "Codex device login did not complete."
			}
		}
		m.InvalidateCache("codex")
		if !closed && m.cb.Emit != nil {
			m.cb.Emit("accounts/login/updated", map[string]any{
				"login_id":   loginID,
				"agent":      "codex",
				"account_id": accountID,
				"status":     status,
				"error":      errMsg,
			})
			m.emitAccountsUpdated(context.Background())
		}
	}()

	return parsed, nil
}

// CancelLogin cancels an in-flight device code login session by login_id.
func (m *Manager) CancelLogin(loginID string) bool {
	if loginID == "" {
		return false
	}
	m.mu.Lock()
	entry := m.logins[loginID]
	var cancelFn context.CancelFunc
	if entry != nil {
		cancelFn = entry.cancel
	}
	m.mu.Unlock()
	if cancelFn == nil {
		return false
	}
	cancelFn()
	return true
}

func (m *Manager) emitAccountsUpdated(ctx context.Context) {
	if m.cb.Emit == nil || m.isClosed() {
		return
	}
	list, err := m.ListAccounts(ctx, "", "")
	if err != nil || m.isClosed() {
		return
	}
	m.cb.Emit("accounts/updated", map[string]any{"data": list})
}

func normalizeAccountID(id string) string {
	if id == "" {
		return DefaultAccountID
	}
	return id
}

func validAgentID(id string) bool {
	return id == "codex" || id == "antigravity" || id == "opencode" || id == "claude"
}

func randomLoginID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "login_" + hex.EncodeToString(b[:])
}

type osDeviceAuthProcess struct {
	cmd    *exec.Cmd
	reader io.ReadCloser
}

func defaultDeviceAuthStarter(ctx context.Context, binary string, env []string) (DeviceAuthProcess, error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, binary, "login", "--device-auth")
	if len(env) > 0 {
		cmd.Env = env
	}
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return nil, err
	}
	_ = pw.Close()
	return &osDeviceAuthProcess{cmd: cmd, reader: pr}, nil
}

func (p *osDeviceAuthProcess) Output() io.Reader { return p.reader }
func (p *osDeviceAuthProcess) Wait() error {
	return p.cmd.Wait()
}
func (p *osDeviceAuthProcess) Kill() error {
	var err error
	if p.cmd.Process != nil {
		err = p.cmd.Process.Kill()
	}
	_ = p.reader.Close()
	return err
}
