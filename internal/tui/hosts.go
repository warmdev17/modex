package tui

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/supervisor"
)

func isCursorOrInstanceError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "instance") ||
		strings.Contains(lower, "replay gap") ||
		strings.Contains(lower, "cursor ahead")
}

func (m *Model) isRemoteHost() bool {
	return m != nil && m.activeHostID != "" && m.activeHostID != remotehub.LocalProfileID
}

func (m *Model) notifHostKey() string {
	if m == nil {
		return remotehub.LocalProfileID
	}
	return firstNonEmpty(m.activeHostID, remotehub.LocalProfileID)
}

func (m *Model) effectiveHostDisplayName() string {
	if m != nil && m.isRemoteHost() {
		return firstNonEmpty(m.activeHostName, m.activeHostID)
	}
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		return strings.TrimSpace(hn)
	}
	return "This computer"
}

func looksLikeWindowsPath(p string) bool {
	trimmed := strings.TrimSpace(p)
	if len(trimmed) >= 3 {
		c0 := trimmed[0]
		if ((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z')) && trimmed[1] == ':' && (trimmed[2] == '\\' || trimmed[2] == '/') {
			return true
		}
	}
	return strings.HasPrefix(trimmed, `\\`) && len(trimmed) > 2
}

func isHostAbsPath(p string) bool {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "/") || looksLikeWindowsPath(trimmed) {
		return true
	}
	return filepath.IsAbs(trimmed)
}

func pathBaseNameAny(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if strings.ContainsRune(trimmed, '\\') || looksLikeWindowsPath(trimmed) {
		return hostBaseName(trimmed, true)
	}
	return filepath.Base(trimmed)
}

func normalizeWorkspaceCacheKey(ws string) string {
	trimmed := strings.TrimSpace(ws)
	if trimmed == "" {
		return ""
	}
	if looksLikeWindowsPath(trimmed) || strings.ContainsRune(trimmed, '\\') {
		norm := strings.ReplaceAll(trimmed, "\\", "/")
		if len(norm) > 3 || !strings.HasSuffix(norm, ":/") {
			norm = strings.TrimRight(norm, "/")
		}
		return strings.ToLower(norm)
	}
	return filepath.Clean(trimmed)
}

func cleanHostPath(ws string, isRemote bool) string {
	trimmed := strings.TrimSpace(ws)
	if trimmed == "" {
		return ""
	}
	if isRemote {
		return trimmed
	}
	return filepath.Clean(trimmed)
}

func (m *Model) displayWorkspace() string {
	if m == nil {
		return ""
	}
	ws := strings.TrimSpace(m.workspace)
	if ws == "" {
		return ""
	}
	if m.isRemoteHost() {
		return ws
	}
	return shortenHome(ws)
}

func hostBaseName(ws string, isRemote bool) string {
	clean := cleanHostPath(ws, isRemote)
	if clean == "" {
		return ""
	}
	if !isRemote {
		return filepath.Base(clean)
	}
	norm := strings.TrimRight(strings.ReplaceAll(clean, "\\", "/"), "/")
	if norm == "" {
		return "/"
	}
	if idx := strings.LastIndexByte(norm, '/'); idx >= 0 {
		if base := norm[idx+1:]; base != "" {
			return base
		}
	}
	return norm
}

func sameHostWorkspace(a, b string, isRemote bool) bool {
	ca := cleanHostPath(a, isRemote)
	cb := cleanHostPath(b, isRemote)
	if ca == "" || cb == "" {
		return ca == cb
	}
	if !isRemote {
		return ca == cb
	}
	na := strings.TrimRight(strings.ReplaceAll(ca, "\\", "/"), "/")
	nb := strings.TrimRight(strings.ReplaceAll(cb, "\\", "/"), "/")
	if na == nb {
		return true
	}
	if len(na) >= 2 && na[1] == ':' && len(nb) >= 2 && nb[1] == ':' {
		return strings.EqualFold(na, nb)
	}
	return false
}

// ResolveHostProfile resolves query ("local", saved host ID, or unique case-insensitive name)
// against store, returning (profile, true, nil) for a remote host or (zero, false, nil) for local.
func ResolveHostProfile(store *remotehub.Store, query string) (remotehub.HostProfile, bool, error) {
	q := strings.TrimSpace(query)
	if q == "" || strings.EqualFold(q, remotehub.LocalProfileID) {
		return remotehub.HostProfile{}, false, nil
	}
	if store == nil {
		return remotehub.HostProfile{}, false, errors.New("host profile store unavailable (specify --state-dir)")
	}
	list, err := store.List()
	if err != nil {
		return remotehub.HostProfile{}, false, err
	}
	for _, p := range list {
		if p.ID == q {
			return p, true, nil
		}
	}
	var matches []remotehub.HostProfile
	for _, p := range list {
		if strings.EqualFold(strings.TrimSpace(p.Name), q) {
			matches = append(matches, p)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], true, nil
	case 0:
		return remotehub.HostProfile{}, false, fmt.Errorf("saved host %q not found (open /hosts to add or pair)", q)
	default:
		return remotehub.HostProfile{}, false, fmt.Errorf("multiple hosts named %q; specify host ID instead", q)
	}
}

func (m *Model) reloadSavedHosts() error {
	out := []remotehub.PublicProfile{
		remotehub.LocalPublicProfile(runtime.GOOS + "/" + runtime.GOARCH),
	}
	if m.hostStore != nil {
		saved, err := m.hostStore.List()
		if err != nil {
			m.savedHosts = out
			return err
		}
		for _, p := range saved {
			out = append(out, p.ToPublic())
		}
	}
	m.savedHosts = out
	return nil
}

func (m *Model) persistLastSessionCmd(entry *tuiLastSessionEntry) tea.Cmd {
	if m == nil || entry == nil || !entry.valid() || m.isRemoteHost() {
		return nil
	}
	return saveLastSessionCmd(m.opts.StateDir, *entry)
}

func (m *Model) saveExitedSessionForHost() tea.Cmd {
	if m == nil {
		return nil
	}
	if entry := m.currentSessionEntry(); entry != nil {
		return m.rememberExitedSession(entry, false)
	}
	return nil
}

func (m *Model) switchHost(targetID string) tea.Cmd {
	return m.switchHostInternal(targetID, false)
}

func (m *Model) switchHostInternal(targetID string, forceReconnect bool) tea.Cmd {
	prof, isRemote, err := ResolveHostProfile(m.hostStore, targetID)
	if err != nil {
		m.setErrorToast(err.Error())
		return nil
	}
	nextID := remotehub.LocalProfileID
	nextName := "This computer"
	nextTransport := "local"
	var nextProfPtr *remotehub.HostProfile
	if isRemote {
		cp := prof
		nextProfPtr = &cp
		nextID = prof.ID
		nextName = prof.Name
		nextTransport = prof.Mode
	}

	if nextID == m.activeHostID && !forceReconnect {
		if m.connected && m.hub != nil {
			m.overlay = OverlayNone
			m.ovFilter = ""
			m.ovSelected = 0
			m.setToast("Already connected to " + nextName)
			return nil
		}
		if m.dialCancel != nil {
			m.dialCancel()
			m.dialCancel = nil
		}
		m.overlay = OverlayNone
		m.ovFilter = ""
		m.ovSelected = 0
		m.backoff = 250 * time.Millisecond
		m.connErr = "Connecting to " + nextName + "…"
		m.setToast("Connecting to " + nextName + "…")
		return m.dialHubCmd()
	}

	// Preserve active host's last session before flipping activeHostID.
	saveCmd := m.saveExitedSessionForHost()

	if m.dialCancel != nil {
		m.dialCancel()
		m.dialCancel = nil
	}
	if m.hub != nil {
		_ = m.hub.Close()
		m.hub = nil
	}

	m.hostGen++
	m.dialGen++
	m.openGen++
	m.forking = false
	m.bootstrapGen++
	m.modeReqGen++
	m.optionReqGen++
	m.sessionsRefreshGen++
	m.sessionsRefreshSeq++
	m.orchOpenGen++
	m.checkpointGen++
	m.checkpointRestoreGen++
	m.resetFileBrowserState()

	m.activeHostID = nextID
	m.activeHostName = nextName
	m.activeHostTransport = nextTransport
	m.activeHostProfile = nextProfPtr

	m.connected = false
	m.connErr = "Connecting to " + nextName + "…"
	m.instance = ""
	m.cursor = 0
	m.historySeq = 0
	m.backoff = 250 * time.Millisecond
	m.attachSynced = false
	m.bootstrapLoaded = false
	m.pendingBootstrapOpen = true
	m.pendingResume = false

	m.flushStreamPacer()
	m.resetTransientChatState()
	m.clearNotice()
	m.clearThreadLoading()
	m.hasOpenedThread = false
	m.threadID = ""
	m.activeOrchRunID = ""
	m.orchLoadingRunID = ""
	m.orchReplanMode = false
	m.activeTurn = ""
	m.pendingTurn = false
	m.stoppingTurn = false
	m.turnStartedAt = time.Time{}
	m.stopSpinner()
	m.historyCursor = ""
	m.loadingOlder = false
	m.scrollOffset = 0
	m.prevTotalLines = 0

	m.messages = nil
	clear(m.threadMessagesCache)
	m.overlay = OverlayNone
	m.ovFilter = ""
	m.ovSelected = 0
	m.globalSearchHits = nil
	m.globalSearchQuery = ""
	m.globalSearchSelected = 0
	m.pendingJumpThreadID = ""
	m.pendingJumpMsgID = ""
	m.txCache.reset()
	m.agents = nil
	m.agentsFromCache = false
	m.homeAgentAutoPicked = false
	m.sessions = nil
	m.sessionsLoading = false
	m.agentsLoading = false
	m.modelsLoading = false
	m.permissionsLoading = false
	m.accountsLoading = false
	m.orchOverviewLoading = false
	m.stashesLoading = false
	m.filesLoading = false
	m.orchRuns = nil
	m.orchConfig = nil
	m.workers = nil
	m.worktrees = nil
	m.accounts = nil
	m.activeLogin = nil
	m.stashes = nil
	m.hostUpdate = nil
	m.remoteProjects = nil
	m.hostTestingID = ""
	m.decisions = nil
	m.allDecisions = nil
	m.qIdx = 0
	m.qInput = ""
	m.qAnswers = nil
	clear(m.streamed)
	clear(m.overlap)
	clear(m.historyUsers)
	clear(m.historyAsst)
	clear(m.historyTools)
	clear(m.knownDecs)
	clear(m.knownDecThreads)
	clear(m.modelsCache)
	clear(m.slashCache)
	clear(m.usageCache)
	clear(m.localDeletingThreads)
	clear(m.expandedSteps)
	clear(m.stepHitRows)
	clear(m.linkHitRows)
	clear(m.orchExpandedSteps)

	m.models = nil
	m.slashCmds = nil
	m.usage = nil
	m.usageLoading = false
	m.usageErr = ""
	m.attachments = nil
	m.atFiles = nil
	m.slashMatches = nil
	m.agentID = ""
	m.modelID = ""
	m.effort = ""
	m.mode = "default"
	m.planMode = false
	m.availableModes = nil
	m.modeOptions = nil
	m.thoughtOptions = nil
	m.plannerOption = nil
	m.executorOption = nil
	m.permissionProfiles = nil
	m.permissionProfile = ""
	m.permissionSandbox = ""
	m.approvalPolicy = ""
	m.approvalsReviewer = ""
	m.userSetModel = false
	m.userSetMode = false
	m.userSetEffort = false
	m.orchChainStep = 0
	m.lastAlertThreadID = ""
	m.lastAlertOrchRunID = ""
	m.lastAlertAgent = ""
	m.lastAlertWorkspace = ""
	m.lastBlockedThreadID = ""
	m.lastBlockedAgent = ""
	m.lastBlockedWorkspace = ""
	m.confirmAction = nil

	if m.lastExitedByHost != nil {
		if prev, ok := m.lastExitedByHost[nextID]; ok && prev != nil {
			cp := *prev
			m.lastExitedSession = &cp
		} else {
			m.lastExitedSession = nil
		}
	} else {
		m.lastExitedSession = nil
	}

	if isRemote {
		m.workspace = ""
		m.repoWorkspace = ""
	} else {
		m.workspace = m.localWorkspace
		m.repoWorkspace = m.localWorkspace
		if m.lastExitedSession == nil {
			m.lastExitedSession = loadLastSession(m.opts.StateDir, m.localWorkspace)
		}
	}

	m.overlay = OverlayNone
	m.ovFilter = ""
	m.ovSelected = 0
	m.hostForm = nil
	m.setToast("Switching to " + nextName + "…")
	return batchNonNil(saveCmd, m.dialHubCmd())
}

func (m *Model) openHostsOverlay() tea.Cmd {
	m.pendingResume = false
	if err := m.reloadSavedHosts(); err != nil {
		m.setErrorToast("Failed loading saved hosts: " + err.Error())
	}
	m.overlay = OverlayHostPicker
	m.ovFilter = ""
	m.ovSelected = 0
	opts := m.hostPickerOptions()
	for i, o := range opts {
		if o.ID == m.activeHostID {
			m.ovSelected = i
			break
		}
	}
	return nil
}

func (m *Model) clampHostOverlaySelection() {
	if m.overlay != OverlayHostPicker {
		return
	}
	opts := m.activeOverlayOptions()
	if len(opts) == 0 {
		m.ovSelected = 0
	} else if m.ovSelected >= len(opts) {
		m.ovSelected = len(opts) - 1
	}
}

func (m *Model) hostPickerOptions() []PickerOption {
	if len(m.savedHosts) == 0 {
		_ = m.reloadSavedHosts()
	}
	opts := make([]PickerOption, 0, len(m.savedHosts)+1)
	for _, h := range m.savedHosts {
		var subParts []string
		if h.Local {
			subParts = append(subParts, firstNonEmpty(h.Platform, runtime.GOOS+"/"+runtime.GOARCH)+" · Direct local UNIX/pipe socket")
		} else {
			if h.Host != "" {
				port := h.Port
				if port == 0 {
					port = 22
				}
				subParts = append(subParts, fmt.Sprintf("%s@%s:%d", firstNonEmpty(h.User, "?"), h.Host, port))
			} else if h.RelayHostID != "" {
				subParts = append(subParts, "relay host "+h.RelayHostID)
			}
			if h.KeySource == "managed" {
				subParts = append(subParts, "managed key")
			} else if h.IdentityPath != "" {
				subParts = append(subParts, h.IdentityPath)
			}
		}
		if res, tested := m.hostTestResults[h.ID]; tested {
			if res.OK {
				ver := strings.TrimSpace(hubclient.SanitizeTerminalText(res.RemoteVersion))
				if ver != "" {
					subParts = append(subParts, fmt.Sprintf("✓ %dms · %s", res.LatencyMS, ver))
				} else {
					subParts = append(subParts, fmt.Sprintf("✓ %dms reachable", res.LatencyMS))
				}
			} else if res.Error != "" {
				subParts = append(subParts, "✗ "+singleLineTruncate(hubclient.SanitizeTerminalText(res.Error), 52))
			}
		}

		badge := h.Mode
		if m.hostTestingID == h.ID {
			badge = "testing…"
		} else if h.ID == m.activeHostID {
			if m.connected {
				badge = "active · " + firstNonEmpty(m.activeHostTransport, h.Mode)
			} else {
				badge = "connecting · " + h.Mode
			}
		}
		opts = append(opts, PickerOption{
			ID:       h.ID,
			Title:    h.Name,
			Subtitle: strings.Join(subParts, " · "),
			Badge:    badge,
		})
	}
	opts = append(opts, PickerOption{
		ID:       "__host_cloud__",
		Title:    "Modex Cloud…",
		Subtitle: "Sign in via browser, discover Cloud computers & link this host",
		Badge:    "/cloud",
	})
	opts = append(opts, PickerOption{
		ID:       "__host_add__",
		Title:    "+ Add or Pair Remote Host…",
		Subtitle: "Paste modex://pair/v1 URI or configure Direct SSH / Cloud Relay",
		Badge:    "Ctrl+A",
	})
	return opts
}

func (m *Model) testHostCmd(hostGen uint64, targetID string) tea.Cmd {
	cleanID := strings.TrimSpace(targetID)
	if cleanID == "" {
		cleanID = m.activeHostID
	}
	if cleanID == "" {
		cleanID = remotehub.LocalProfileID
	}
	m.hostTestingID = cleanID
	ctx := m.ctx

	if cleanID == remotehub.LocalProfileID {
		dial := m.opts.Dialer
		stateDir := m.opts.StateDir
		probeID := m.clientID + "-probe"
		return func() tea.Msg {
			tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			start := time.Now()
			hc, _, err := dial(tctx, stateDir, supervisor.HubDialOptions{
				ClientID:     probeID,
				ClientKind:   "tui",
				IgnoreEvents: true,
			})
			lat := time.Since(start).Milliseconds()
			if err != nil {
				return hostTestedMsg{
					hostGen: hostGen,
					hostID:  remotehub.LocalProfileID,
					res: remotehub.TestResult{
						OK:        false,
						Transport: "local",
						LatencyMS: lat,
						Error:     err.Error(),
					},
				}
			}
			inst := hc.Ready().Instance
			_ = hc.Close()
			return hostTestedMsg{
				hostGen: hostGen,
				hostID:  remotehub.LocalProfileID,
				res: remotehub.TestResult{
					OK:            true,
					Transport:     "local",
					LatencyMS:     lat,
					RemoteVersion: inst,
				},
			}
		}
	}

	store := m.hostStore
	tester := m.remoteTester
	return func() tea.Msg {
		tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if store == nil || tester == nil {
			return hostTestedMsg{
				hostGen: hostGen,
				hostID:  cleanID,
				res:     remotehub.TestResult{OK: false, Error: "remote host store unavailable"},
			}
		}
		prof, err := store.Get(cleanID)
		if err != nil {
			return hostTestedMsg{
				hostGen: hostGen,
				hostID:  cleanID,
				res:     remotehub.TestResult{OK: false, Error: err.Error()},
			}
		}
		return hostTestedMsg{
			hostGen: hostGen,
			hostID:  cleanID,
			res:     tester(tctx, prof),
		}
	}
}

func (m *Model) confirmDeleteHost(targetID, displayName string) tea.Cmd {
	cleanID := strings.TrimSpace(targetID)
	if cleanID == "" || cleanID == remotehub.LocalProfileID {
		return m.showNotice(remotehub.ErrCannotDeleteLocal.Error(), true)
	}
	name := firstNonEmpty(strings.TrimSpace(displayName), cleanID)
	m.confirmAction = &PendingConfirmAction{
		Kind:     "host_delete",
		Title:    "Delete host " + name + "?",
		Subtitle: "Removes saved host profile and managed SSH key (if any) from " + shortenHome(m.opts.StateDir),
		Target:   cleanID,
	}
	m.overlay = OverlayConfirmAction
	m.ovFilter = ""
	m.ovSelected = 0
	return nil
}

func (m *Model) deleteHost(targetID string) tea.Cmd {
	cleanID := strings.TrimSpace(targetID)
	if cleanID == "" || cleanID == remotehub.LocalProfileID {
		m.setErrorToast(remotehub.ErrCannotDeleteLocal.Error())
		return nil
	}
	if m.hostStore == nil {
		m.setErrorToast("Host profile store unavailable")
		return nil
	}
	if err := m.hostStore.Delete(cleanID); err != nil {
		m.setErrorToast("Delete host failed: " + err.Error())
		return nil
	}
	delete(m.hostTestResults, cleanID)
	if m.lastExitedByHost != nil {
		delete(m.lastExitedByHost, cleanID)
	}
	_ = m.reloadSavedHosts()
	if cleanID == m.activeHostID {
		cmd := m.switchHost(remotehub.LocalProfileID)
		m.setToast("Deleted active host; switched to local")
		return cmd
	}
	m.setToast("Deleted host profile")
	return nil
}

// --- Host Add / Edit / Pair Form (OverlayHostForm) ---

type hostFormState struct {
	editingID     string
	hasManagedKey bool
	hasRelayToken bool
	pairURI       string
	name          string
	mode          string // "direct" | "relay" | "auto"
	platform      string // "posix" | "windows"
	host          string
	port          string
	user          string
	fingerprint   string
	identity      string
	relayURL      string
	relayHostID   string
	relayToken    string
	relayTLSPin   string
	hostBinary    string
	stateDir      string
	focus         int
	errMsg        string
}

type hostFormFieldSpec struct {
	key      string
	label    string
	hint     string
	isChoice bool
	isSecret bool
	isAction bool
}

func newEmptyHostForm() *hostFormState {
	return &hostFormState{
		mode:     remotehub.ModeDirect,
		platform: remotehub.PlatformPOSIX,
		port:     "22",
		identity: "~/.ssh/id_ed25519",
		relayURL: "https://relay.modex.io.vn",
	}
}

func newHostFormFromProfile(p remotehub.HostProfile) *hostFormState {
	portStr := "22"
	if p.Port > 0 {
		portStr = strconv.Itoa(p.Port)
	}
	mode := p.Mode
	if mode != remotehub.ModeDirect && mode != remotehub.ModeRelay && mode != remotehub.ModeAuto {
		mode = remotehub.ModeDirect
	}
	platform := p.Platform
	if platform != remotehub.PlatformWindows {
		platform = remotehub.PlatformPOSIX
	}
	return &hostFormState{
		editingID:     p.ID,
		hasManagedKey: p.HasManagedKey,
		hasRelayToken: strings.TrimSpace(p.RelayToken) != "",
		name:          p.Name,
		mode:          mode,
		platform:      platform,
		host:          p.Host,
		port:          portStr,
		user:          p.User,
		fingerprint:   p.HostFingerprint,
		identity:      p.IdentityPath,
		relayURL:      firstNonEmpty(p.RelayURL, "https://relay.modex.io.vn"),
		relayHostID:   p.RelayHostID,
		relayTLSPin:   p.RelayTLSPin,
		hostBinary:    p.HostBinary,
		stateDir:      p.StateDir,
	}
}

func (f *hostFormState) fields() []hostFormFieldSpec {
	var list []hostFormFieldSpec
	if f.editingID == "" {
		list = append(list, hostFormFieldSpec{
			key:   "pair_uri",
			label: "Pair URI (optional)",
			hint:  "Paste modex://pair/v1?... and press Enter to autofill",
		})
	}
	list = append(list,
		hostFormFieldSpec{key: "name", label: "Display Name", hint: "e.g. Workstation"},
		hostFormFieldSpec{key: "mode", label: "Mode", hint: "Left/Right/Space: direct · relay · auto", isChoice: true},
		hostFormFieldSpec{key: "platform", label: "Platform", hint: "Left/Right/Space: posix · windows", isChoice: true},
	)
	if f.mode == remotehub.ModeDirect || f.mode == remotehub.ModeAuto {
		list = append(list,
			hostFormFieldSpec{key: "host", label: "SSH Host / IP", hint: "hostname or IP"},
			hostFormFieldSpec{key: "port", label: "SSH Port", hint: "22"},
		)
	}
	keyHint := "~/.ssh/id_ed25519"
	if f.hasManagedKey && strings.TrimSpace(f.identity) == "" {
		keyHint = "<managed key kept — type path to replace>"
	}
	list = append(list,
		hostFormFieldSpec{key: "user", label: "SSH User", hint: "username"},
		hostFormFieldSpec{key: "fingerprint", label: "SSH Host Fingerprint", hint: "SHA256:..."},
		hostFormFieldSpec{key: "identity", label: "SSH Private Key Path", hint: keyHint},
	)
	if f.mode == remotehub.ModeRelay || f.mode == remotehub.ModeAuto {
		tokHint := "paste relay client token"
		if f.hasRelayToken && strings.TrimSpace(f.relayToken) == "" {
			tokHint = "<saved token kept>"
		}
		list = append(list,
			hostFormFieldSpec{key: "relay_url", label: "Relay URL", hint: "https://relay.modex.io.vn"},
			hostFormFieldSpec{key: "relay_host_id", label: "Relay Host ID", hint: "host ID"},
			hostFormFieldSpec{key: "relay_token", label: "Relay Client Token", hint: tokHint, isSecret: true},
			hostFormFieldSpec{key: "relay_tls_pin", label: "Relay TLS Pin (optional)", hint: "SHA256:... or blank"},
		)
	}
	list = append(list,
		hostFormFieldSpec{key: "host_binary", label: "Remote modex-host Path (opt)", hint: "default ~/.local/bin/modex-host"},
		hostFormFieldSpec{key: "state_dir", label: "Remote State Dir (opt)", hint: "default ~/.local/state/modex-phone"},
		hostFormFieldSpec{key: "save", label: "Save Host Profile", hint: "Enter or Ctrl+S to save", isAction: true},
	)
	return list
}

func (f *hostFormState) clampFocus() []hostFormFieldSpec {
	fields := f.fields()
	if f.focus < 0 {
		f.focus = 0
	}
	if f.focus >= len(fields) {
		f.focus = len(fields) - 1
	}
	return fields
}

func (f *hostFormState) focusKey(key string) {
	fields := f.fields()
	for i, fs := range fields {
		if fs.key == key {
			f.focus = i
			return
		}
	}
}

func (f *hostFormState) valuePtr(key string) *string {
	switch key {
	case "pair_uri":
		return &f.pairURI
	case "name":
		return &f.name
	case "mode":
		return &f.mode
	case "platform":
		return &f.platform
	case "host":
		return &f.host
	case "port":
		return &f.port
	case "user":
		return &f.user
	case "fingerprint":
		return &f.fingerprint
	case "identity":
		return &f.identity
	case "relay_url":
		return &f.relayURL
	case "relay_host_id":
		return &f.relayHostID
	case "relay_token":
		return &f.relayToken
	case "relay_tls_pin":
		return &f.relayTLSPin
	case "host_binary":
		return &f.hostBinary
	case "state_dir":
		return &f.stateDir
	default:
		return nil
	}
}

func (f *hostFormState) applyPairURI() (string, error) {
	parsed, err := remotehub.ParsePairURI(strings.TrimSpace(f.pairURI))
	if err != nil {
		return "", err
	}
	host := strings.TrimSpace(parsed.Host)
	if host == "" && len(parsed.Alternates) > 0 {
		host = strings.TrimSpace(parsed.Alternates[0])
	}
	if strings.TrimSpace(f.name) == "" {
		f.name = firstNonEmpty(parsed.Name, host, "Paired Host")
	}
	f.host = host
	if parsed.Port > 0 {
		f.port = strconv.Itoa(parsed.Port)
	}
	f.user = parsed.User
	f.fingerprint = parsed.HostFingerprint
	if parsed.Platform == remotehub.PlatformWindows {
		f.platform = remotehub.PlatformWindows
	} else {
		f.platform = remotehub.PlatformPOSIX
	}
	if parsed.HostBinary != "" {
		f.hostBinary = parsed.HostBinary
	}
	if parsed.StateDir != "" {
		f.stateDir = parsed.StateDir
	}
	f.errMsg = ""
	if strings.TrimSpace(f.identity) == "" {
		f.focusKey("identity")
	} else if strings.TrimSpace(f.name) == "" {
		f.focusKey("name")
	} else {
		f.focusKey("identity")
	}
	return f.name, nil
}

func (f *hostFormState) cycleChoice(key string, delta int) {
	if key == "mode" {
		modes := []string{remotehub.ModeDirect, remotehub.ModeRelay, remotehub.ModeAuto}
		idx := 0
		for i, v := range modes {
			if v == f.mode {
				idx = i
				break
			}
		}
		idx = ((idx+delta)%len(modes) + len(modes)) % len(modes)
		f.mode = modes[idx]
		f.clampFocus()
		return
	}
	if key == "platform" {
		if f.platform == remotehub.PlatformWindows {
			f.platform = remotehub.PlatformPOSIX
		} else {
			f.platform = remotehub.PlatformWindows
		}
	}
}

func (f *hostFormState) toSaveInput() (remotehub.SaveHostInput, error) {
	port := 0
	if pStr := strings.TrimSpace(f.port); pStr != "" {
		p, err := strconv.Atoi(pStr)
		if err != nil {
			return remotehub.SaveHostInput{}, errors.New("SSH port must be a valid number (1–65535)")
		}
		port = p
	}
	return remotehub.SaveHostInput{
		ID:              f.editingID,
		Name:            strings.TrimSpace(f.name),
		Mode:            f.mode,
		Platform:        f.platform,
		Host:            strings.TrimSpace(f.host),
		Port:            port,
		User:            strings.TrimSpace(f.user),
		HostFingerprint: strings.TrimSpace(f.fingerprint),
		HostBinary:      strings.TrimSpace(f.hostBinary),
		StateDir:        strings.TrimSpace(f.stateDir),
		IdentityPath:    strings.TrimSpace(f.identity),
		ClearManagedKey: f.hasManagedKey && strings.TrimSpace(f.identity) != "",
		RelayURL:        strings.TrimSpace(f.relayURL),
		RelayTLSPin:     strings.TrimSpace(f.relayTLSPin),
		RelayHostID:     strings.TrimSpace(f.relayHostID),
		RelayToken:      strings.TrimSpace(f.relayToken),
	}, nil
}

func (m *Model) openHostFormNew() {
	m.hostForm = newEmptyHostForm()
	m.overlay = OverlayHostForm
	m.ovFilter = ""
	m.ovSelected = 0
}

func (m *Model) openHostFormEdit(id string) {
	if m.hostStore == nil {
		m.setErrorToast("Host profile store unavailable")
		return
	}
	prof, err := m.hostStore.Get(id)
	if err != nil {
		m.setErrorToast("Host lookup failed: " + err.Error())
		return
	}
	m.hostForm = newHostFormFromProfile(prof)
	m.overlay = OverlayHostForm
	m.ovFilter = ""
	m.ovSelected = 0
}

func (m *Model) saveHostForm() (tea.Model, tea.Cmd) {
	f := m.hostForm
	if f == nil {
		m.overlay = OverlayHostPicker
		return m, nil
	}
	if m.hostStore == nil {
		f.errMsg = "Host profile store unavailable"
		return m, nil
	}
	in, err := f.toSaveInput()
	if err != nil {
		f.errMsg = err.Error()
		return m, nil
	}
	saved, err := m.hostStore.Upsert(in)
	if err != nil {
		f.errMsg = err.Error()
		return m, nil
	}
	if m.hostTestResults != nil {
		delete(m.hostTestResults, saved.ID)
	}
	_ = m.reloadSavedHosts()
	m.hostForm = nil
	if saved.ID == m.activeHostID {
		cmd := m.switchHostInternal(saved.ID, true)
		m.setToast("Saved & reconnecting " + saved.Name + "…")
		return m, cmd
	}
	m.overlay = OverlayHostPicker
	m.ovFilter = ""
	opts := m.hostPickerOptions()
	m.ovSelected = 0
	for i, o := range opts {
		if o.ID == saved.ID {
			m.ovSelected = i
			break
		}
	}
	m.setToast("Saved host " + saved.Name)
	return m, nil
}

func (m *Model) handleHostFormKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.hostForm
	if f == nil {
		m.overlay = OverlayHostPicker
		return m, nil
	}
	fields := f.clampFocus()
	cur := fields[f.focus]

	switch msg.Type {
	case tea.KeyEsc:
		m.hostForm = nil
		m.overlay = OverlayHostPicker
		m.clampHostOverlaySelection()
		return m, nil
	case tea.KeyCtrlS:
		return m.saveHostForm()
	case tea.KeyTab, tea.KeyDown:
		f.focus = (f.focus + 1) % len(fields)
		return m, nil
	case tea.KeyShiftTab, tea.KeyUp:
		f.focus = (f.focus - 1 + len(fields)) % len(fields)
		return m, nil
	case tea.KeyLeft:
		if cur.isChoice {
			f.cycleChoice(cur.key, -1)
			return m, nil
		}
	case tea.KeyRight:
		if cur.isChoice {
			f.cycleChoice(cur.key, 1)
			return m, nil
		}
	case tea.KeyEnter:
		if cur.key == "pair_uri" {
			name, err := f.applyPairURI()
			if err != nil {
				f.errMsg = err.Error()
				return m, nil
			}
			m.setToast("Parsed pairing URI for " + name)
			return m, nil
		}
		if cur.isAction {
			return m.saveHostForm()
		}
		if cur.isChoice {
			f.cycleChoice(cur.key, 1)
			return m, nil
		}
		f.focus = (f.focus + 1) % len(fields)
		return m, nil
	case tea.KeyCtrlU:
		if ptr := f.valuePtr(cur.key); ptr != nil && !cur.isChoice {
			*ptr = ""
			f.errMsg = ""
		}
		return m, nil
	case tea.KeyCtrlW:
		if ptr := f.valuePtr(cur.key); ptr != nil && !cur.isChoice {
			r := []rune(strings.TrimRight(*ptr, " "))
			for len(r) > 0 && r[len(r)-1] != ' ' {
				r = r[:len(r)-1]
			}
			*ptr = string(r)
			f.errMsg = ""
		}
		return m, nil
	case tea.KeyBackspace:
		if ptr := f.valuePtr(cur.key); ptr != nil && !cur.isChoice {
			r := []rune(*ptr)
			if len(r) > 0 {
				*ptr = string(r[:len(r)-1])
				f.errMsg = ""
			}
		}
		return m, nil
	case tea.KeySpace:
		if cur.isChoice {
			f.cycleChoice(cur.key, 1)
			return m, nil
		}
		if cur.isAction {
			return m.saveHostForm()
		}
		if ptr := f.valuePtr(cur.key); ptr != nil {
			*ptr += " "
			f.errMsg = ""
		}
		return m, nil
	case tea.KeyRunes:
		if cur.isChoice || cur.isAction {
			return m, nil
		}
		if ptr := f.valuePtr(cur.key); ptr != nil {
			clean := strings.ReplaceAll(strings.ReplaceAll(string(msg.Runes), "\r", ""), "\n", "")
			*ptr += clean
			f.errMsg = ""
			if cur.key == "pair_uri" && msg.Paste && strings.HasPrefix(strings.ToLower(strings.TrimSpace(*ptr)), "modex://pair/") {
				if name, err := f.applyPairURI(); err == nil {
					m.setToast("Parsed pairing URI for " + name)
				}
			}
		}
		return m, nil
	}
	return m, nil
}

func maskSecretRunes(v string) string {
	n := len([]rune(v))
	if n <= 0 {
		return ""
	}
	if n > 20 {
		n = 20
	}
	return strings.Repeat("•", n)
}

func renderHostFormModalWithPalette(m *Model, termWidth, maxHeight int, accent lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	f := m.hostForm
	if f == nil {
		return ""
	}
	transparent := pal.Transparent
	optBg := func(st lipgloss.Style, bg lipgloss.Color) lipgloss.Style {
		if bg == "" {
			return st
		}
		return st.Background(bg)
	}
	modalW := min(76, max(42, termWidth-8))
	boxW := modalW
	innerW := modalW - 4
	bg := pal.Surface0
	if transparent {
		boxW = max(24, modalW-2)
		innerW = max(20, boxW-4)
		bg = ""
	}

	title := "Add / Pair Remote Host"
	if f.editingID != "" {
		title = "Edit Remote Host"
	}
	titleLeft := optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), bg).Render(title)
	titleRight := optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), bg).Render("Tab next · Ctrl+S save · Esc back")
	gap := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleRight)
	var titleBar string
	if gap >= 1 {
		spc := strings.Repeat(" ", gap)
		if bg != "" {
			spc = lipgloss.NewStyle().Background(bg).Render(spc)
		}
		titleBar = titleLeft + spc + titleRight
	} else {
		titleBar = ansi.Truncate(titleLeft, innerW, "…")
	}

	sep := ""
	if transparent {
		sep = lipgloss.NewStyle().Foreground(pal.Surface1).Width(innerW).Render(strings.Repeat("─", innerW))
	} else if bg != "" {
		sep = lipgloss.NewStyle().Background(bg).Width(innerW).Render("")
	}

	fields := f.clampFocus()
	maxRows := max(6, maxHeight-9)
	start := 0
	if f.focus >= maxRows {
		start = f.focus - maxRows + 1
	}
	end := min(len(fields), start+maxRows)

	labelW := min(26, max(16, innerW/3))
	valW := max(10, innerW-labelW-5)
	var rows []string
	for i := start; i < end; i++ {
		fld := fields[i]
		focused := i == f.focus
		rowBg := bg
		if focused && !transparent {
			rowBg = pal.Surface1
		}
		if fld.isAction {
			lbl := "  [ " + fld.label + " ]"
			st := optBg(lipgloss.NewStyle().Foreground(pal.Text).Bold(true), rowBg).Width(innerW).Padding(0, 1)
			if focused {
				st = optBg(lipgloss.NewStyle().Foreground(pal.contrastInk(accent, false)).Background(accent).Bold(true), accent).Width(innerW).Padding(0, 1)
				lbl = "▸ [ " + fld.label + " ]"
			}
			rows = append(rows, st.Render(ansi.Truncate(lbl, innerW-2, "…")))
			continue
		}

		valStr := ""
		if ptr := f.valuePtr(fld.key); ptr != nil {
			valStr = *ptr
		}
		isPlaceholder := false
		if fld.isSecret && valStr != "" {
			valStr = maskSecretRunes(valStr)
		} else if valStr == "" {
			valStr = fld.hint
			isPlaceholder = true
		}
		if focused && !fld.isChoice {
			if isPlaceholder {
				valStr = "_ " + valStr
			} else {
				valStr += "_"
			}
		}
		mark := "  "
		lblFg := pal.Subtext
		if focused {
			mark = "▸ "
			lblFg = accent
		}
		lblSpan := optBg(lipgloss.NewStyle().Foreground(lblFg).Bold(focused), rowBg).Render(
			fmt.Sprintf("%s%-*s", mark, labelW, ansi.Truncate(fld.label, labelW, "…")),
		)
		valFg := pal.Text
		if isPlaceholder && !focused {
			valFg = pal.Overlay0
		} else if fld.isChoice {
			valFg = accent
		}
		valSpan := optBg(lipgloss.NewStyle().Foreground(valFg), rowBg).Render(" " + ansi.Truncate(hubclient.SanitizeTerminalText(valStr), valW, "…"))
		row := optBg(lipgloss.NewStyle(), rowBg).Width(innerW).Padding(0, 1).Render(ansi.Truncate(lblSpan+valSpan, innerW-2, "…"))
		rows = append(rows, row)
	}

	footerMsg := "Saved profiles share desktop-hosts.json with Modex Desktop"
	footerFg := pal.Overlay0
	if f.errMsg != "" {
		footerMsg = "Error: " + hubclient.SanitizeTerminalText(f.errMsg)
		footerFg = pal.Red
	}
	hint := optBg(lipgloss.NewStyle().Foreground(footerFg), bg).Width(innerW).Render(ansi.Truncate(footerMsg, innerW, "…"))

	content := titleBar + "\n" + sep + "\n" + strings.Join(rows, "\n") + "\n" + sep + "\n" + hint
	if transparent {
		return lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(pal.Surface1).
			Foreground(pal.Text).
			Padding(1, 2).
			Width(boxW).
			Render(content)
	}
	topRule := lipgloss.NewStyle().Foreground(accent).Background(bg).Render(strings.Repeat("━", modalW))
	box := lipgloss.NewStyle().
		Background(bg).
		Foreground(pal.Text).
		Padding(1, 2).
		Width(modalW)
	return lipgloss.JoinVertical(lipgloss.Left, topRule, box.Render(content))
}

// --- Slash Command Handlers (/hosts & /workspace) ---

func splitQuotedArgs(raw string) ([]string, error) {
	var args []string
	var cur strings.Builder
	var quote rune
	inTok := false
	for _, r := range raw {
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			inTok = true
			continue
		}
		switch {
		case r == '"' || r == '\'':
			quote = r
			inTok = true
		case unicode.IsSpace(r):
			if inTok {
				args = append(args, cur.String())
				cur.Reset()
				inTok = false
			}
		default:
			cur.WriteRune(r)
			inTok = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unclosed quote in /hosts arguments")
	}
	if inTok {
		args = append(args, cur.String())
	}
	return args, nil
}

func (m *Model) startLocalHostManual() tea.Cmd {
	if m.isRemoteHost() {
		return m.showNotice("Switch to the local host (/hosts) before running /host start", true)
	}
	if m.connected {
		m.setToast("Local modex-host is already connected")
		return nil
	}
	if m.localHostStarting {
		m.setToast("Local modex-host is already starting…")
		return nil
	}
	m.localHostStarting = true
	m.localHostErr = ""
	m.connErr = "Starting local modex-host…"
	m.setToast("Starting local modex-host…")
	return m.startLocalHostCmd()
}

func (m *Model) startLocalHostCmd() tea.Cmd {
	starter := m.localHostStarter
	if starter == nil {
		starter = defaultStartLocalHost
	}
	ctx := m.ctx
	ws := firstNonEmpty(m.localWorkspace, m.workspace)
	stateDir := m.opts.StateDir
	hostGen := m.hostGen
	return func() tea.Msg {
		runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		err := starter(runCtx, ws, stateDir)
		return localHostStartedMsg{hostGen: hostGen, err: err}
	}
}

func defaultStartLocalHost(ctx context.Context, workspace, stateDir string) error {
	hostName := "modex-host"
	if runtime.GOOS == "windows" {
		hostName += ".exe"
	}
	var binPath string
	if envBin := strings.TrimSpace(os.Getenv("MODEX_HOST_BINARY")); envBin != "" {
		if info, err := os.Stat(envBin); err == nil && !info.IsDir() {
			binPath = envBin
		}
	}
	if binPath == "" {
		if exe, err := os.Executable(); err == nil {
			if resolved, symErr := filepath.EvalSymlinks(exe); symErr == nil {
				exe = resolved
			}
			cand := filepath.Join(filepath.Dir(exe), hostName)
			if info, statErr := os.Stat(cand); statErr == nil && !info.IsDir() {
				binPath = cand
			}
		}
	}
	if binPath == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cand := filepath.Join(home, ".local", "bin", hostName)
			if info, statErr := os.Stat(cand); statErr == nil && !info.IsDir() {
				binPath = cand
			}
		}
	}
	if binPath == "" {
		if looked, err := exec.LookPath(hostName); err == nil {
			binPath = looked
		}
	}
	if binPath == "" {
		return errors.New("modex-host binary not found")
	}
	args := []string{"--background", "--state-dir", stateDir}
	if strings.TrimSpace(workspace) != "" {
		args = append(args, "--workspace", workspace)
	}
	cmd := exec.CommandContext(ctx, binPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			if len(msg) > 512 {
				msg = msg[:512]
			}
			return errors.New(msg)
		}
		return err
	}
	return nil
}

func (m *Model) handleHostsSlash(arg string) (tea.Model, tea.Cmd) {
	fields, qerr := splitQuotedArgs(strings.TrimSpace(arg))
	if qerr != nil {
		return m, m.showNotice(qerr.Error(), true)
	}
	if len(fields) == 0 {
		return m, m.openHostsOverlay()
	}
	sub := strings.ToLower(fields[0])
	switch sub {
	case "start":
		return m, m.startLocalHostManual()
	case "test":
		target := ""
		if len(fields) > 1 {
			prof, isRemote, err := ResolveHostProfile(m.hostStore, strings.Join(fields[1:], " "))
			if err != nil {
				return m, m.showNotice(err.Error(), true)
			}
			if isRemote {
				target = prof.ID
			} else {
				target = remotehub.LocalProfileID
			}
		} else {
			target = firstNonEmpty(m.activeHostID, remotehub.LocalProfileID)
		}
		m.setToast("Testing host connectivity…")
		return m, m.testHostCmd(m.hostGen, target)
	case "delete", "rm", "remove":
		if len(fields) < 2 {
			return m, m.showNotice("Usage: /hosts delete <id-or-name>", true)
		}
		prof, isRemote, err := ResolveHostProfile(m.hostStore, strings.Join(fields[1:], " "))
		if err != nil {
			return m, m.showNotice(err.Error(), true)
		}
		if !isRemote {
			return m, m.showNotice(remotehub.ErrCannotDeleteLocal.Error(), true)
		}
		return m, m.confirmDeleteHost(prof.ID, prof.Name)
	case "pair", "add":
		if len(fields) < 2 {
			m.openHostFormNew()
			return m, nil
		}
		rawURI := fields[1]
		var keyPath, nameOverride string
		for i := 2; i < len(fields); i++ {
			switch fields[i] {
			case "--key":
				if i+1 >= len(fields) {
					return m, m.showNotice("--key requires a private key file path", true)
				}
				keyPath = fields[i+1]
				i++
			case "--name":
				if i+1 >= len(fields) {
					return m, m.showNotice("--name requires a display name", true)
				}
				nameOverride = fields[i+1]
				i++
			default:
				return m, m.showNotice("Unknown /hosts pair flag: "+fields[i], true)
			}
		}
		f := newEmptyHostForm()
		f.pairURI = rawURI
		if nameOverride != "" {
			f.name = nameOverride
		}
		if _, err := f.applyPairURI(); err != nil {
			return m, m.showNotice("Invalid pairing URI: "+err.Error(), true)
		}
		if keyPath != "" {
			f.identity = keyPath
			if m.hostStore == nil {
				return m, m.showNotice("Host profile store unavailable", true)
			}
			in, err := f.toSaveInput()
			if err != nil {
				return m, m.showNotice(err.Error(), true)
			}
			saved, err := m.hostStore.Upsert(in)
			if err != nil {
				return m, m.showNotice("Save host failed: "+err.Error(), true)
			}
			_ = m.reloadSavedHosts()
			m.setToast("Saved paired host " + saved.Name + " (/hosts " + saved.Name + " to connect)")
			return m, nil
		}
		f.identity = "~/.ssh/id_ed25519"
		f.focusKey("identity")
		m.hostForm = f
		m.overlay = OverlayHostForm
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	default:
		return m, m.switchHost(strings.Join(fields, " "))
	}
}

func (m *Model) workspacePickerOptions() []PickerOption {
	opts := make([]PickerOption, 0, len(m.remoteProjects)+1)
	seen := make(map[string]bool)
	for _, p := range m.remoteProjects {
		if strings.TrimSpace(p.Root) == "" || seen[p.Root] {
			continue
		}
		seen[p.Root] = true
		badge := ""
		if sameHostWorkspace(p.Root, m.workspace, m.isRemoteHost()) {
			badge = "active"
		}
		opts = append(opts, PickerOption{
			ID:       p.Root,
			Title:    firstNonEmpty(p.Name, hostBaseName(p.Root, m.isRemoteHost()), p.Root),
			Subtitle: p.Root,
			Badge:    badge,
		})
	}
	if cur := strings.TrimSpace(m.workspace); cur != "" && !seen[cur] {
		opts = append([]PickerOption{{
			ID:       cur,
			Title:    firstNonEmpty(hostBaseName(cur, m.isRemoteHost()), cur),
			Subtitle: cur,
			Badge:    "active",
		}}, opts...)
	}
	return filterPickerOptions(opts, m.ovFilter)
}

func (m *Model) applyWorkspaceChange(rawPath string) tea.Cmd {
	isRemote := m.isRemoteHost()
	next := cleanHostPath(rawPath, isRemote)
	if next == "" {
		return m.showNotice("Workspace path cannot be empty", true)
	}
	var cmds []tea.Cmd
	if m.threadID != "" || m.activeOrchRunID != "" {
		if resetCmd := m.resetToHome(); resetCmd != nil {
			cmds = append(cmds, resetCmd)
		}
	}
	m.repoWorkspace = next
	m.workspace = next
	if !isRemote {
		m.localWorkspace = next
	}
	m.resetFileBrowserState()
	m.overlay = OverlayNone
	m.ovFilter = ""
	m.ovSelected = 0
	m.setToast("Workspace: " + m.displayWorkspace())
	if m.hub != nil && m.connected {
		if bcmd := m.bootstrapCmd(); bcmd != nil {
			cmds = append(cmds, bcmd)
		}
	}
	return batchNonNil(cmds...)
}

func (m *Model) handleWorkspaceSlash(arg string) (tea.Model, tea.Cmd) {
	trimmed := strings.TrimSpace(arg)
	if trimmed == "" {
		if len(m.remoteProjects) > 0 {
			m.overlay = OverlayWorkspacePicker
			m.ovFilter = ""
			m.ovSelected = 0
			return m, nil
		}
		if m.workspace != "" {
			m.setToast("Workspace: " + m.displayWorkspace() + " (/workspace <path> to switch)")
		} else {
			m.setToast("No remote workspace selected yet — run /workspace <path>")
		}
		return m, nil
	}
	return m, m.applyWorkspaceChange(trimmed)
}

// --- Remote SFTP Attachment Uploads ---

func sanitizeRemoteAttachmentName(raw string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == 0 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return -1
		}
		return r
	}, base)
	clean = strings.TrimSpace(clean)
	if clean == "" || clean == "." || clean == ".." {
		var b [4]byte
		_, _ = rand.Read(b[:])
		return "attachment-" + hex.EncodeToString(b[:])
	}
	if len(clean) > 80 {
		ext := filepath.Ext(clean)
		stem := strings.TrimSuffix(clean, ext)
		if len(ext) > 12 {
			ext = ""
		}
		maxStem := 80 - len(ext)
		if maxStem < 1 {
			maxStem = 1
		}
		for len(stem) > maxStem {
			_, sz := utf8.DecodeLastRuneInString(stem)
			if sz <= 0 {
				break
			}
			stem = stem[:len(stem)-sz]
		}
		clean = stem + ext
	}
	return clean
}

func (m *Model) uploadRemoteAttachmentsCmd(hostGen uint64, items []AttachmentItem) tea.Cmd {
	if len(items) == 0 {
		return nil
	}
	hub := m.hub
	ctx := m.ctx
	cloned := make([]AttachmentItem, len(items))
	copy(cloned, items)
	return func() tea.Msg {
		rc, ok := hub.(RemoteHubTransport)
		if hub == nil || !ok {
			return remoteAttachmentsUploadedMsg{
				hostGen: hostGen,
				err:     errors.New("active host transport does not support SFTP attachment upload"),
			}
		}
		uctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()

		uploaded := make([]AttachmentItem, 0, len(cloned))
		for _, item := range cloned {
			f, err := hoststate.OpenRegularNoFollow(item.Path)
			if err != nil {
				return remoteAttachmentsUploadedMsg{hostGen: hostGen, err: fmt.Errorf("open %s: %w", item.Name, err)}
			}
			head := make([]byte, 512)
			n, rerr := io.ReadFull(f, head)
			if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
				_ = f.Close()
				return remoteAttachmentsUploadedMsg{hostGen: hostGen, err: fmt.Errorf("read %s: %w", item.Name, rerr)}
			}
			head = head[:n]
			if len(head) == 0 {
				_ = f.Close()
				return remoteAttachmentsUploadedMsg{hostGen: hostGen, err: errors.New("empty attachment is not allowed")}
			}
			safeName := sanitizeRemoteAttachmentName(firstNonEmpty(item.Name, filepath.Base(item.Path)))
			kind := item.Kind
			maxBytes := int64(maxFileAttachmentBytes)
			if _, ext, isImg := detectImageMIME(head); isImg {
				kind = "image"
				maxBytes = maxImageAttachmentBytes
				if !strings.HasSuffix(strings.ToLower(safeName), ext) {
					safeName = strings.TrimSuffix(safeName, filepath.Ext(safeName)) + ext
				}
			} else if kind == "" {
				kind = "file"
			}
			dstPath, written, upErr := rc.UploadAttachment(uctx, safeName, head, f, maxBytes)
			_ = f.Close()
			if upErr != nil {
				return remoteAttachmentsUploadedMsg{hostGen: hostGen, err: fmt.Errorf("SFTP upload %s failed: %w", safeName, upErr)}
			}
			uploaded = append(uploaded, AttachmentItem{
				Path: dstPath,
				Kind: kind,
				Name: safeName,
				Size: written,
			})
		}
		return remoteAttachmentsUploadedMsg{hostGen: hostGen, items: uploaded}
	}
}
