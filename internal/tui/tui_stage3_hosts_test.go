package tui

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/notify"
	"github.com/warmdev/modex/internal/pair"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/supervisor"
	"golang.org/x/crypto/ssh"
)

func generateTestSSHMaterial(t *testing.T) (pemStr string, hostFP string, keyPath string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "tui-stage3-test")
	if err != nil {
		t.Fatalf("MarshalPrivateKey: %v", err)
	}
	pemBytes := pem.EncodeToMemory(block)
	signer, err := ssh.ParsePrivateKey(pemBytes)
	if err != nil {
		t.Fatalf("ParsePrivateKey: %v", err)
	}
	dir := t.TempDir()
	keyPath = filepath.Join(dir, "id_ed25519")
	if err := os.WriteFile(keyPath, pemBytes, 0o600); err != nil {
		t.Fatalf("write key file: %v", err)
	}
	return string(pemBytes), ssh.FingerprintSHA256(signer.PublicKey()), keyPath
}

type fakeRemoteUploadRecord struct {
	SafeName string
	Payload  []byte
	MaxBytes int64
}

type fakeRemoteHubTransport struct {
	*fakeHubTransport
	transport string

	uploadMu  sync.Mutex
	uploads   []fakeRemoteUploadRecord
	uploadErr error
}

func (r *fakeRemoteHubTransport) Transport() string { return r.transport }

func (r *fakeRemoteHubTransport) UploadAttachment(_ context.Context, safeName string, head []byte, rest io.Reader, maxBytes int64) (string, int64, error) {
	r.uploadMu.Lock()
	defer r.uploadMu.Unlock()
	if r.uploadErr != nil {
		return "", 0, r.uploadErr
	}
	tail, err := io.ReadAll(rest)
	if err != nil {
		return "", 0, err
	}
	full := append(append([]byte(nil), head...), tail...)
	r.uploads = append(r.uploads, fakeRemoteUploadRecord{
		SafeName: safeName,
		Payload:  full,
		MaxBytes: maxBytes,
	})
	return "/remote/state/attachments/" + safeName, int64(len(full)), nil
}

func (r *fakeRemoteHubTransport) ReadWorkspaceFile(_ context.Context, allowedRoot, workspaceRoot, reqPath string, maxBytes int64, allowTruncate bool) ([]byte, string, int64, bool, error) {
	if strings.Contains(reqPath, "..") {
		return nil, "", 0, false, remotehub.ErrForbiddenPath
	}
	content := []byte("package remote\nfunc Hello() {}\n")
	if int64(len(content)) > maxBytes && allowTruncate {
		return content[:maxBytes], workspaceRoot + "/" + reqPath, int64(len(content)), true, nil
	}
	_ = allowedRoot
	return content, workspaceRoot + "/" + reqPath, int64(len(content)), false, nil
}

func driveTestCmd(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			driveTestCmd(m, sub)
		}
		return
	}
	_, next := m.Update(msg)
	if next != nil {
		// Only drive synchronous/immediate data msgs, avoid blocking listen/tick loops.
		if _, isDisconnected := msg.(hubDisconnectedMsg); !isDisconnected {
			_ = next
		}
	}
}

func TestTUIHostsSwitchLifecycleAndSessionIsolation(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatalf("EnsurePrivateDir: %v", err)
	}
	localWS := t.TempDir()
	pemStr, hostFP, _ := generateTestSSHMaterial(t)
	store := remotehub.NewStore(stateDir)
	savedRemote, err := store.Upsert(remotehub.SaveHostInput{
		Name:            "Workstation",
		Mode:            remotehub.ModeDirect,
		Platform:        remotehub.PlatformPOSIX,
		Host:            "10.20.30.40",
		Port:            2222,
		User:            "dev",
		HostFingerprint: hostFP,
		PrivateKeyPEM:   pemStr,
	})
	if err != nil {
		t.Fatalf("Upsert remote: %v", err)
	}

	localHub1 := newFakeHubTransport("inst-local-1")
	defer localHub1.Close()
	localHub1.handler = func(method string, _ map[string]any) (json.RawMessage, error) {
		switch method {
		case "agents/list":
			return json.RawMessage(`{"data":[{"id":"codex","label":"Codex","ready":true}]}`), nil
		case "threads/list":
			return json.RawMessage(`{"data":[{"id":"cx:local-1","agent":"codex","name":"Local Work","workspace":` + mustJSONLiteral(localWS) + `,"updated_at":1000}]}`), nil
		case "worktrees/list":
			return json.RawMessage(`{"is_repo":true,"worktrees":[{"worktree_id":"main","path":` + mustJSONLiteral(localWS) + `,"branch":"main"}]}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}
	localHub2 := newFakeHubTransport("inst-local-2")
	defer localHub2.Close()
	localHub2.handler = localHub1.handler

	remoteHub := &fakeRemoteHubTransport{
		fakeHubTransport: newFakeHubTransport("inst-remote-1"),
		transport:        "relay",
	}
	defer remoteHub.Close()
	remoteHub.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "agents/list":
			return json.RawMessage(`{"data":[{"id":"claude","label":"Claude Remote","ready":true}]}`), nil
		case "projects/list":
			return json.RawMessage(`{"data":[{"id":"p1","name":"RemoteApp","root":"/srv/remote/app"},{"id":"p2","name":"WinApp","root":"C:\\Users\\dev\\winapp"}]}`), nil
		case "threads/list":
			return json.RawMessage(`{"data":[{"id":"cc:rem-1","agent":"claude","name":"Remote Session","workspace":"/srv/remote/app","updated_at":2000}]}`), nil
		case "threads/read":
			return json.RawMessage(`{"active_turn":false,"mode":"default","messages":[{"id":"u1","role":"user","text":"Hi remote"}]}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	var localDials int
	var remoteDialOpts []supervisor.HubDialOptions
	m := NewModel(context.Background(), Options{
		Workspace: localWS,
		StateDir:  stateDir,
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
			localDials++
			if localDials == 1 {
				return localHub1, supervisor.Endpoint{Instance: "inst-local-1"}, nil
			}
			return localHub2, supervisor.Endpoint{Instance: "inst-local-2"}, nil
		},
		RemoteDialer: func(_ context.Context, prof remotehub.HostProfile, _ string, opts supervisor.HubDialOptions) (HubTransport, error) {
			if prof.ID != savedRemote.ID {
				return nil, errors.New("unexpected host id")
			}
			remoteDialOpts = append(remoteDialOpts, opts)
			return remoteHub, nil
		},
	})
	defer m.closeHub()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})

	// Connect local hub and bootstrap + open a local conversation.
	driveTestCmd(m, m.dialHubCmd())
	driveTestCmd(m, m.bootstrapCmd())
	m.threadID = "cx:local-1"
	m.agentID = "codex"
	m.sessions = []SessionItem{{ID: "cx:local-1", Agent: "codex", Title: "Local Work", Workspace: localWS, UpdatedAt: 1000}}
	m.messages = []ChatMessage{{ID: "u-loc", Role: "user", Text: "local prompt"}}

	// Open /hosts overlay and verify Local + Workstation + Add row appear and active is selected.
	submitComposerLine(m, "/hosts")
	if m.overlay != OverlayHostPicker {
		t.Fatalf("expected OverlayHostPicker, got %v", m.overlay)
	}
	hostOpts := m.activeOverlayOptions()
	if len(hostOpts) != 4 || hostOpts[0].ID != remotehub.LocalProfileID || hostOpts[1].ID != savedRemote.ID || hostOpts[2].ID != "__host_cloud__" || hostOpts[3].ID != "__host_add__" {
		t.Fatalf("unexpected /hosts options: %+v", hostOpts)
	}
	if m.ovSelected != 0 || !strings.Contains(hostOpts[0].Badge, "active") {
		t.Fatalf("expected active local host selected first, sel=%d badge=%q", m.ovSelected, hostOpts[0].Badge)
	}

	// Switch to Workstation -> closes localHub1, bumps hostGen, clears local chat/caches/workspace,
	// persists cx:local-1 into tui-last-session.json before switching, and dials remote with ClientKind="tui".
	m.ovSelected = 1
	_, switchCmd := m.handleOverlayKey(tea.KeyMsg{Type: tea.KeyEnter})
	select {
	case <-localHub1.Done():
	default:
		t.Fatal("expected previous local hub closed on host switch")
	}
	if m.activeHostID != savedRemote.ID || m.hostGen != 2 || m.threadID != "" || len(m.messages) != 0 || m.workspace != "" {
		t.Fatalf("expected isolated remote state after switch, host=%q gen=%d tid=%q msgs=%d ws=%q", m.activeHostID, m.hostGen, m.threadID, len(m.messages), m.workspace)
	}
	driveTestCmd(m, switchCmd)
	if len(remoteDialOpts) != 1 || remoteDialOpts[0].ClientKind != "tui" {
		t.Fatalf("expected RemoteDialer called with ClientKind=tui, got %+v", remoteDialOpts)
	}
	if !m.connected || m.activeHostTransport != "relay" {
		t.Fatalf("expected connected remote with relay transport override, connected=%v tr=%q", m.connected, m.activeHostTransport)
	}
	if loadedLocal := loadLastSession(stateDir, localWS); loadedLocal == nil || loadedLocal.ThreadID != "cx:local-1" {
		t.Fatalf("expected local session persisted to disk before switch, got %+v", loadedLocal)
	}

	// Bootstrap on remote: calls projects/list + threads/list{all_workspaces:true}, auto-picks remote project,
	// and never writes remote agent/session caches to local disk.
	driveTestCmd(m, m.bootstrapCmd())
	var sawProjects, sawAllWorkspaces bool
	for _, c := range remoteHub.snapshotCalls() {
		if c.Method == "projects/list" {
			sawProjects = true
		}
		if c.Method == "threads/list" {
			if aw, ok := c.Params["all_workspaces"].(bool); ok && aw {
				sawAllWorkspaces = true
			}
		}
	}
	if !sawProjects || !sawAllWorkspaces {
		t.Fatalf("expected projects/list (%v) and threads/list all_workspaces (%v)", sawProjects, sawAllWorkspaces)
	}
	if m.workspace != "/srv/remote/app" {
		t.Fatalf("expected auto-picked remote project root /srv/remote/app, got %q", m.workspace)
	}

	// Open remote thread and verify local tui-last-session.json still holds cx:local-1 (not cc:rem-1).
	m.applyOpenedThread(threadOpenedMsg{
		gen:       m.openGen,
		readOK:    true,
		threadID:  "cc:rem-1",
		agent:     "claude",
		workspace: "/srv/remote/app",
		messages:  []ChatMessage{{ID: "u1", Role: "user", Text: "Remote work"}},
	})
	m.flushLastSessionOnExit()
	if diskLocal := loadLastSession(stateDir, localWS); diskLocal == nil || diskLocal.ThreadID != "cx:local-1" {
		t.Fatalf("remote activity must NOT overwrite local tui-last-session.json, got %+v", diskLocal)
	}
	cachedAgents, _ := loadAgentsCache(stateDir)
	for _, ag := range cachedAgents {
		if ag.ID == "claude" {
			t.Fatalf("remote agent cache leaked onto local disk: %+v", cachedAgents)
		}
	}

	// /workspace opens remote project picker, and selecting/typing Windows path preserves backslashes verbatim.
	submitComposerLine(m, "/workspace")
	if m.overlay != OverlayWorkspacePicker || len(m.activeOverlayOptions()) != 2 {
		t.Fatalf("expected OverlayWorkspacePicker with 2 remote projects, overlay=%v opts=%+v", m.overlay, m.activeOverlayOptions())
	}
	submitComposerLine(m, `/workspace C:\Users\dev\winapp`)
	if m.workspace != `C:\Users\dev\winapp` {
		t.Fatalf("expected verbatim Windows remote workspace without POSIX Clean, got %q", m.workspace)
	}
	if base := hostBaseName(m.workspace, true); base != "winapp" {
		t.Fatalf("expected hostBaseName=winapp, got %q", base)
	}
	// Previous remote session remembered under original remote workspace in memory.
	if remEntry := m.lastExitedByHost[savedRemote.ID]; remEntry == nil || remEntry.Workspace != "/srv/remote/app" {
		t.Fatalf("expected remote lastExitedByHost to preserve original workspace /srv/remote/app, got %+v", remEntry)
	}

	// Home rename/delete keeps lastExitedByHost synchronized.
	m.sessions = []SessionItem{{ID: "cc:rem-1", Agent: "claude", Title: "Remote Session", Workspace: "/srv/remote/app"}}
	m.updateSessionTitle("cc:rem-1", "Renamed Remote")
	if remEntry := m.lastExitedByHost[savedRemote.ID]; remEntry == nil || remEntry.Title != "Renamed Remote" {
		t.Fatalf("expected lastExitedByHost updated on rename, got %+v", remEntry)
	}
	m.pruneLocalSessions([]string{"cc:rem-1"})
	if m.lastExitedByHost[savedRemote.ID] != nil {
		t.Fatalf("expected lastExitedByHost pruned on delete, got %+v", m.lastExitedByHost[savedRemote.ID])
	}

	// Remote Windows path helpers, orchestrator matching & slashCacheKey normalization.
	m.Update(hubEventMsg{
		hostGen: m.hostGen,
		ev: supervisor.HubEvent{
			Event:  "orchestrator/run/updated",
			Params: json.RawMessage(`{"run":{"id":"orch-win","title":"Win Run","goal":"Ship","status":"running","workspace":"c:/Users/dev/winapp/"}}`),
		},
	})
	if len(m.orchRuns) != 1 || m.orchRuns[0].ID != "orch-win" {
		t.Fatalf("expected Windows remote orchestrator update matched via sameHostWorkspace, got %+v", m.orchRuns)
	}
	if !isHostAbsPath(`C:\Users\dev\shot.png`) || pathBaseNameAny(`C:\Users\dev\shot.png`) != "shot.png" {
		t.Fatal("expected Windows remote attachment path & basename recognized on all OSes")
	}
	if slashCacheKey("codex", `C:\Users\Dev\Repo\`) != slashCacheKey("codex", `c:/users/dev/repo`) {
		t.Fatal("expected consistent slashCacheKey across Windows separator/case variants")
	}

	// Switch back to local -> closes remoteHub and restores localWorkspace + local last session.
	submitComposerLine(m, "/hosts local")
	select {
	case <-remoteHub.Done():
	default:
		t.Fatal("expected remote hub closed when switching back to local")
	}
	if m.activeHostID != remotehub.LocalProfileID || m.workspace != filepath.Clean(localWS) {
		t.Fatalf("expected local workspace restored, host=%q ws=%q", m.activeHostID, m.workspace)
	}
	if m.lastExitedSession == nil || m.lastExitedSession.ThreadID != "cx:local-1" {
		t.Fatalf("expected local lastExitedSession restored for /resume, got %+v", m.lastExitedSession)
	}
}

func TestTUIHostGenerationFencing(t *testing.T) {
	m := NewModel(context.Background(), Options{Workspace: t.TempDir(), StateDir: t.TempDir()})
	defer m.closeHub()

	activeHub := newFakeHubTransport("inst-cur")
	defer activeHub.Close()
	m.hub = activeHub
	m.connected = true
	m.hostGen = 4
	m.openGen = 4
	m.bootstrapGen = 4
	m.sessionsRefreshGen = 4
	m.agentID = "codex"
	m.threadID = "cx:cur"
	m.workspace = "/cur/ws"
	m.hostTestingID = remotehub.LocalProfileID

	staleGen := uint64(3)
	lateHub := newFakeHubTransport("inst-stale")

	// 1. Stale hubConnectedMsg must close its late client without touching activeHub.
	m.Update(hubConnectedMsg{hostGen: staleGen, hostID: "host_old", client: lateHub})
	select {
	case <-lateHub.Done():
	default:
		t.Fatal("expected stale hubConnectedMsg client to be closed immediately")
	}
	if m.hub != activeHub || !m.connected {
		t.Fatal("stale hubConnectedMsg replaced active hub")
	}

	// 2. Stale disconnect, reconnect tick, event, and async RPC responses must all be dropped.
	m.Update(hubDisconnectedMsg{hostGen: staleGen, err: errors.New("old socket EOF")})
	if !m.connected || m.hub != activeHub {
		t.Fatal("stale hubDisconnectedMsg tore down active connection")
	}
	if _, cmd := m.Update(reconnectTickMsg{hostGen: staleGen}); cmd != nil {
		t.Fatal("expected stale reconnectTickMsg ignored")
	}
	m.Update(hubEventMsg{hostGen: staleGen, ev: supervisor.HubEvent{Event: "threads/updated", Params: json.RawMessage(`{"action":"deleted","thread_id":"cx:cur"}`)}})
	m.Update(agentsLoadedMsg{hostGen: staleGen, agents: []AgentInfo{{ID: "stale-agent", Ready: true}}})
	m.Update(bootstrapDataMsg{hostGen: staleGen, agents: []AgentInfo{{ID: "stale-agent", Ready: true}}})
	m.Update(modelsLoadedMsg{hostGen: staleGen, agent: "codex", models: []ModelInfo{{ID: "stale-model"}}})
	m.Update(usageLoadedMsg{hostGen: staleGen, threadID: "cx:cur", agent: "codex", usage: &SessionUsage{PlanType: "StalePlan"}})
	m.Update(sessionsRefreshedMsg{hostGen: staleGen, gen: m.sessionsRefreshGen, sessions: []SessionItem{{ID: "stale-s"}}})
	m.Update(workspaceFilesMsg{hostGen: staleGen, files: []FileEntry{{RelativePath: "stale.go"}}})
	m.Update(accountsLoadedMsg{hostGen: staleGen, summaries: []AccountSummary{{Agent: "stale"}}})
	m.Update(orchLoadedMsg{hostGen: staleGen, runs: []OrchRunSummary{{ID: "orch-stale"}}})
	m.Update(hostUpdateCheckMsg{hostGen: staleGen, info: HostUpdateInfo{LatestVersion: "9.9.9", UpdateAvailable: true}})
	m.Update(hostUpdateApplyMsg{hostGen: staleGen, res: HostUpdateApplyInfo{TargetVersion: "9.9.9"}})
	m.Update(sessionActionMsg{hostGen: staleGen, action: "rename", threadID: "cx:cur", newTitle: "Stale"})
	m.Update(accountActionMsg{hostGen: staleGen, toast: "stale account"})
	m.Update(orchActionMsg{hostGen: staleGen, toast: "stale orch"})
	m.Update(decisionAckMsg{hostGen: staleGen, decisionID: "dec-1", err: errors.New("stale dec")})
	m.Update(hostTestedMsg{hostGen: staleGen, hostID: remotehub.LocalProfileID, res: remotehub.TestResult{OK: true, LatencyMS: 99}})
	m.Update(remoteAttachmentsUploadedMsg{hostGen: staleGen, items: []AttachmentItem{{Path: "/stale/img.png", Kind: "image"}}})
	m.Update(clipboardPasteMsg{hostGen: staleGen, attachments: []AttachmentItem{{Path: "/stale/paste.png", Kind: "image"}}, text: "stale text"})
	m.Update(threadMetaHydratedMsg{
		hostGen:   staleGen,
		gen:       m.openGen,
		threadID:  m.threadID,
		agent:     "codex",
		workspace: m.workspace,
		models:    []ModelInfo{{ID: "stale-hydrated-model"}},
		slashCmds: []SlashItem{{Name: "stale-cmd"}},
		usage:     &SessionUsage{PlanType: "StaleHydratedPlan"},
	})
	m.Update(threadMetaHydratedMsg{
		hostGen:   m.hostGen,
		gen:       m.openGen - 1,
		threadID:  m.threadID,
		agent:     "codex",
		workspace: m.workspace,
		models:    []ModelInfo{{ID: "stale-open-model"}},
		slashCmds: []SlashItem{{Name: "stale-open-cmd"}},
		usage:     &SessionUsage{PlanType: "StaleOpenPlan"},
	})

	if m.threadID != "cx:cur" || len(m.agents) != 0 || len(m.models) != 0 || m.usage != nil ||
		len(m.sessions) != 0 || len(m.accounts) != 0 || len(m.orchRuns) != 0 ||
		m.hostUpdate != nil || len(m.attachments) != 0 || len(m.hostTestResults) != 0 ||
		len(m.modelsCache) != 0 || len(m.slashCache) != 0 || len(m.usageCache) != 0 {
		t.Fatalf("stale hostGen/openGen messages leaked into active host state: agents=%v models=%v usage=%v caches=(%d,%d,%d)",
			m.agents, m.models, m.usage, len(m.modelsCache), len(m.slashCache), len(m.usageCache))
	}

	// 3. Same-host reconnect while disconnected bumps dialGen so canceled old dial & stale tick cannot overlap.
	m.connected = false
	m.hub = nil
	oldCtxCanceled := 0
	m.dialCancel = func() { oldCtxCanceled++ }
	m.dialGen = 10
	oldDialGen := m.dialGen
	m.switchHost(remotehub.LocalProfileID)
	if oldCtxCanceled != 1 || m.dialGen != 11 {
		t.Fatalf("expected same-host reconnect to cancel old dial and bump dialGen, canceled=%d dialGen=%d", oldCtxCanceled, m.dialGen)
	}
	sentinelCancelCalled := 0
	m.dialCancel = func() { sentinelCancelCalled++ }
	if _, cmd := m.Update(hubConnectedMsg{hostGen: m.hostGen, dialGen: oldDialGen, err: context.Canceled}); cmd != nil {
		t.Fatal("expected canceled old-dialGen hubConnectedMsg to be ignored")
	}
	if sentinelCancelCalled != 0 || m.dialCancel == nil {
		t.Fatal("stale dialGen hubConnectedMsg cleared active dialCancel")
	}
	if _, cmd := m.Update(reconnectTickMsg{hostGen: m.hostGen, dialGen: oldDialGen}); cmd != nil {
		t.Fatal("expected stale dialGen reconnectTickMsg to be ignored")
	}
}

func TestTUIHostManagementFormPairMaskingProbeAndDelete(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatalf("EnsurePrivateDir: %v", err)
	}
	pemStr, hostFP, keyFile := generateTestSSHMaterial(t)
	store := remotehub.NewStore(stateDir)
	managedHost, err := store.Upsert(remotehub.SaveHostInput{
		Name:            "ManagedHost",
		Mode:            remotehub.ModeDirect,
		Platform:        remotehub.PlatformPOSIX,
		Host:            "192.168.1.50",
		Port:            22,
		User:            "modex",
		HostFingerprint: hostFP,
		PrivateKeyPEM:   pemStr,
	})
	if err != nil {
		t.Fatalf("Upsert managed host: %v", err)
	}

	localHub := newFakeHubTransport("inst-local-mgmt")
	defer localHub.Close()
	remoteHub := newFakeHubTransport("inst-remote-mgmt")
	defer remoteHub.Close()

	var dialCalls int
	m := NewModel(context.Background(), Options{
		Workspace: t.TempDir(),
		StateDir:  stateDir,
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
			return localHub, supervisor.Endpoint{Instance: "inst-local-mgmt"}, nil
		},
		RemoteDialer: func(_ context.Context, _ remotehub.HostProfile, _ string, _ supervisor.HubDialOptions) (HubTransport, error) {
			dialCalls++
			return remoteHub, nil
		},
		RemoteTester: func(_ context.Context, p remotehub.HostProfile) remotehub.TestResult {
			return remotehub.TestResult{OK: true, Transport: p.Mode, LatencyMS: 12, RemoteVersion: "modex-host 0.1.0-test"}
		},
	})
	defer m.closeHub()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 34})
	m.hub = localHub
	m.connected = true

	// 1. Ctrl+T reachability probe updates inline badge without dropping active hub.
	submitComposerLine(m, "/hosts")
	m.ovSelected = 1 // ManagedHost
	_, testCmd := m.handleOverlayKey(tea.KeyMsg{Type: tea.KeyCtrlT})
	if testCmd == nil || m.hub != localHub {
		t.Fatal("expected Ctrl+T to start non-disruptive host test")
	}
	driveTestCmd(m, testCmd)
	if res := m.hostTestResults[managedHost.ID]; !res.OK || res.LatencyMS != 12 {
		t.Fatalf("expected cached host test result, got %+v", res)
	}
	if !strings.Contains(m.hostPickerOptions()[1].Subtitle, "12ms") {
		t.Fatalf("expected test latency badge in host row subtitle: %+v", m.hostPickerOptions()[1])
	}

	// 2. Ctrl+X on Local is blocked; Local Ctrl+E warns.
	m.ovSelected = 0
	m.handleOverlayKey(tea.KeyMsg{Type: tea.KeyCtrlE})
	if m.overlay != OverlayHostPicker {
		t.Fatal("expected local host edit to stay on OverlayHostPicker")
	}
	m.handleOverlayKey(tea.KeyMsg{Type: tea.KeyCtrlX})
	if m.overlay != OverlayHostPicker || !strings.Contains(m.noticeText, "local") {
		t.Fatalf("expected deleting local host blocked cleanly, overlay=%v notice=%q", m.overlay, m.noticeText)
	}

	// 3. Ctrl+A opens Add/Pair form; paste modex://pair URI + mask RelayToken in rendered View().
	m.handleOverlayKey(tea.KeyMsg{Type: tea.KeyCtrlA})
	if m.overlay != OverlayHostForm || m.hostForm == nil {
		t.Fatalf("expected OverlayHostForm, got %v", m.overlay)
	}
	pairURI, err := pair.Payload{
		Host:        "10.0.0.99",
		SSHPort:     2222,
		SSHUser:     "boxuser",
		SSHPin:      hostFP,
		Platform:    "posix",
		DisplayName: "StudioBox",
	}.Encode()
	if err != nil {
		t.Fatalf("pair.Payload.Encode: %v", err)
	}
	m.handleHostFormKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(pairURI), Paste: true})
	if m.hostForm.name != "StudioBox" || m.hostForm.host != "10.0.0.99" || m.hostForm.port != "2222" {
		t.Fatalf("expected PairURI autofill, got %+v", m.hostForm)
	}
	m.hostForm.focusKey("mode")
	m.handleHostFormKey(tea.KeyMsg{Type: tea.KeyRight})
	m.handleHostFormKey(tea.KeyMsg{Type: tea.KeyRight}) // auto
	m.hostForm.relayURL = "https://relay.example.com"
	m.hostForm.relayHostID = "h-relay-1"
	secretTok := "super-secret-relay-tok-999"
	m.hostForm.focusKey("relay_token")
	m.handleHostFormKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(secretTok)})
	formView := ansi.Strip(m.View())
	if strings.Contains(formView, secretTok) {
		t.Fatalf("security bug: raw RelayToken leaked into TUI view:\n%s", formView)
	}
	if !strings.Contains(formView, "••") {
		t.Fatalf("expected masked RelayToken in TUI view:\n%s", formView)
	}
	m.hostForm.identity = keyFile
	m.handleHostFormKey(tea.KeyMsg{Type: tea.KeyCtrlS})
	if m.overlay != OverlayHostPicker {
		t.Fatalf("expected form save returning to OverlayHostPicker, got overlay=%v form=%+v", m.overlay, m.hostForm)
	}
	if _, ok, _ := ResolveHostProfile(store, "StudioBox"); !ok {
		t.Fatal("expected StudioBox saved in shared remotehub.Store")
	}

	// 4. Quote-aware /hosts pair with --name and --key saves profile directly.
	submitComposerLine(m, `/hosts pair `+pairURI+` --name "Prod VPS" --key "`+keyFile+`"`)
	if _, ok, err := ResolveHostProfile(store, "Prod VPS"); !ok || err != nil {
		t.Fatalf("expected quote-aware /hosts pair --name \"Prod VPS\" to save profile, ok=%v err=%v", ok, err)
	}

	// 5. Switch to ManagedHost, edit via Ctrl+E replacing managed key with file path -> ClearManagedKey + reconnect!
	driveTestCmd(m, m.switchHost(managedHost.ID))
	if dialCalls != 1 || m.activeHostID != managedHost.ID {
		t.Fatalf("expected connected to ManagedHost, dialCalls=%d host=%q", dialCalls, m.activeHostID)
	}
	submitComposerLine(m, "/hosts")
	m.openHostFormEdit(managedHost.ID)
	if m.hostForm == nil || !m.hostForm.hasManagedKey {
		t.Fatalf("expected hostForm initialized with hasManagedKey=true, got %+v", m.hostForm)
	}
	m.hostForm.identity = keyFile
	_, editSaveCmd := m.handleHostFormKey(tea.KeyMsg{Type: tea.KeyCtrlS})
	driveTestCmd(m, editSaveCmd)
	if dialCalls != 2 {
		t.Fatalf("expected editing active host to trigger reconnect (2nd dial), got dialCalls=%d", dialCalls)
	}
	if _, stillHasOldProbe := m.hostTestResults[managedHost.ID]; stillHasOldProbe {
		t.Fatalf("expected editing host profile to clear stale hostTestResults badge")
	}
	updated, _ := store.Get(managedHost.ID)
	if updated.HasManagedKey || updated.IdentityPath != keyFile {
		t.Fatalf("expected ClearManagedKey=true when file path provided, got HasManagedKey=%v IdentityPath=%q", updated.HasManagedKey, updated.IdentityPath)
	}

	// 6. Ctrl+X on active remote host confirms and falls back to local.
	submitComposerLine(m, "/hosts")
	for i, o := range m.activeOverlayOptions() {
		if o.ID == managedHost.ID {
			m.ovSelected = i
			break
		}
	}
	m.handleOverlayKey(tea.KeyMsg{Type: tea.KeyCtrlX})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "host_delete" {
		t.Fatalf("expected OverlayConfirmAction host_delete, got overlay=%v act=%+v", m.overlay, m.confirmAction)
	}
	m.ovSelected = 0 // Confirm
	_, delCmd := m.handleOverlayKey(tea.KeyMsg{Type: tea.KeyEnter})
	driveTestCmd(m, delCmd)
	if m.activeHostID != remotehub.LocalProfileID {
		t.Fatalf("expected deleting active remote host to switch back to local, got %q", m.activeHostID)
	}
	if _, err := store.Get(managedHost.ID); !errors.Is(err, remotehub.ErrHostNotFound) {
		t.Fatalf("expected deleted host gone from store, got err=%v", err)
	}
}

func TestTUIRemoteSFTPAttachmentsChromeAndNotifications(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatalf("EnsurePrivateDir: %v", err)
	}
	pemStr, hostFP, _ := generateTestSSHMaterial(t)
	store := remotehub.NewStore(stateDir)
	remoteProf, err := store.Upsert(remotehub.SaveHostInput{
		Name:            "BuildBox",
		Mode:            remotehub.ModeRelay,
		Platform:        remotehub.PlatformPOSIX,
		User:            "ci",
		HostFingerprint: hostFP,
		PrivateKeyPEM:   pemStr,
		RelayURL:        "https://relay.example.com",
		RelayHostID:     "h-build",
		RelayToken:      "tok-secret",
	})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	remoteHub := &fakeRemoteHubTransport{
		fakeHubTransport: newFakeHubTransport("inst-rem-sftp"),
		transport:        "relay",
	}
	defer remoteHub.Close()

	// Create tiny valid PNG local file for /attach and paste upload tests.
	pngPath := filepath.Join(t.TempDir(), "shot.png")
	pngBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0x0d, 'I', 'H', 'D', 'R'}
	if err := os.WriteFile(pngPath, pngBytes, 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}

	var oscOut bytes.Buffer
	m := NewModel(context.Background(), Options{
		Workspace:         `C:\Users\dev\modex`,
		WorkspaceExplicit: true,
		StateDir:          stateDir,
		HostID:            remoteProf.ID,
		ClipboardOut:      &oscOut,
		ClipboardPaste: func(_ context.Context, _, _ string) ([]AttachmentItem, string, error) {
			return []AttachmentItem{{Path: pngPath, Kind: "image", Name: "clip.png", Size: int64(len(pngBytes))}}, "", nil
		},
	})
	defer m.closeHub()
	if cwd, err := os.Getwd(); err == nil && cwd != "" && m.localWorkspace != filepath.Clean(cwd) {
		t.Fatalf("expected --host remote --workspace not to pollute localWorkspace; got %q vs cwd %q", m.localWorkspace, filepath.Clean(cwd))
	}
	if m.workspace != `C:\Users\dev\modex` {
		t.Fatalf("expected explicit Windows remote workspace preserved, got %q", m.workspace)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	m.hub = remoteHub
	m.connected = true
	m.attachSynced = true

	// 1. Remote SFTP upload via Ctrl+V paste (clipboardPasteMsg -> uploadRemoteAttachmentsCmd -> remoteAttachmentsUploadedMsg) and /attach.
	_, pasteCmd := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlV})
	if pasteCmd == nil {
		t.Fatal("expected Ctrl+V to return clipboardPasteCmd")
	}
	_, uploadCmd := m.Update(pasteCmd())
	driveTestCmd(m, uploadCmd)
	if len(m.attachments) != 1 || m.attachments[0].Path != "/remote/state/attachments/clip.png" {
		t.Fatalf("expected Ctrl+V image uploaded over SFTP to remote path, got %+v", m.attachments)
	}
	attachCmd := submitComposerLine(m, "/attach "+pngPath)
	driveTestCmd(m, attachCmd)
	if len(m.attachments) != 2 || m.attachments[1].Path != "/remote/state/attachments/shot.png" {
		t.Fatalf("expected /attach image uploaded over SFTP, got %+v", m.attachments)
	}

	// 2. Remote Host Identity Chrome across Home, Loading, Chat, Orch, and Sidebar.
	homeView := ansi.Strip(m.View())
	if !strings.Contains(homeView, "BuildBox · relay") {
		t.Fatalf("expected remote host footer badge on Home view, got:\n%s", homeView)
	}

	m.beginThreadLoading("claude", "cc:1", "Build task")
	loadingView := ansi.Strip(m.View())
	if !strings.Contains(loadingView, "@BuildBox") || !strings.Contains(loadingView, "Opening Build task") || !strings.Contains(loadingView, "esc cancel") {
		t.Fatalf("expected remote host identity and pinned loading state on Loading view, got:\n%s", loadingView)
	}
	m.clearThreadLoading()

	m.threadID = "cc:1"
	m.agentID = "claude"
	m.workspace = `C:\Users\dev\modex`
	m.sidebarOpen = true
	chatView := ansi.Strip(m.View())
	if !strings.Contains(chatView, "@BuildBox") {
		t.Fatalf("expected @BuildBox identity in Chat header & sidebar, got:\n%s", chatView)
	}

	m.threadID = ""
	m.activeOrchRunID = "orch-1"
	m.orchRuns = []OrchRunSummary{{ID: "orch-1", Title: "Remote Deploy", Status: "running", Workspace: `C:\Users\dev\modex`}}
	orchView := ansi.Strip(m.View())
	if !strings.Contains(orchView, "@BuildBox") {
		t.Fatalf("expected @BuildBox identity in Orchestrator header & sidebar, got:\n%s", orchView)
	}
	m.activeOrchRunID = ""

	// 3. Notifications use remote HostName in OS/OSC payload and notifHostKey in dedup.
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("SSH_CONNECTION", "1")
	m.sharedCfg.Notifications.InApp = true
	m.sharedCfg.Notifications.OS = true
	m.cfg.OSCNotifications = true
	m.windowFocused = false
	m.sessions = []SessionItem{{ID: "cc:other", Agent: "claude", Title: "Background Run", Workspace: "/srv/app"}}
	m.maybeNotifyHubEvent(supervisor.HubEvent{
		Event:  "turn/completed",
		Params: json.RawMessage(`{"thread_id":"cc:other","turn":{"id":"t1","status":"completed"}}`),
	})
	if !strings.Contains(m.toast, "Background Run") {
		t.Fatalf("expected notification toast rendered on remote host event, got %q", m.toast)
	}
	if !strings.Contains(oscOut.String(), "BuildBox") {
		t.Fatalf("expected remote HostName BuildBox in OSC notification payload, got %q", oscOut.String())
	}
	// Decision dedup key isolates local vs remote HostKey across decision/required and decision/resolved.
	m.maybeNotifyHubEvent(supervisor.HubEvent{
		Event:  "decision/required",
		Params: json.RawMessage(`{"decision_id":"dec-x","thread_id":"cc:other","reason":"Approve"}`),
	})
	if m.notifDedup.ShouldAlert(notify.CanonicalDedupKey(m.notifHostKey(), notify.KindDecisionRequired, "cc:other", "dec-x", "", 0)) {
		t.Fatal("expected remote decision/required entry to suppress repeat remote alert")
	}
	if !m.notifDedup.ShouldAlert(notify.CanonicalDedupKey(remotehub.LocalProfileID, notify.KindDecisionRequired, "cc:other", "dec-x", "", 0)) {
		t.Fatal("expected local host key NOT to collide with remote decision/required dedup entry")
	}
	m.Update(hubEventMsg{
		hostGen: m.hostGen,
		ev: supervisor.HubEvent{
			Event:  "decision/resolved",
			Params: json.RawMessage(`{"decision_id":"dec-y","thread_id":"cc:other"}`),
		},
	})
	if m.notifDedup.ShouldAlert(notify.CanonicalDedupKey(m.notifHostKey(), notify.KindDecisionRequired, "cc:other", "dec-y", "", 0)) {
		t.Fatal("expected remote decision/resolved event to suppress matching remote decision alerts")
	}
	if !m.notifDedup.ShouldAlert(notify.CanonicalDedupKey(remotehub.LocalProfileID, notify.KindDecisionRequired, "cc:other", "dec-y", "", 0)) {
		t.Fatal("expected local host key NOT to collide with remote decision/resolved tombstone")
	}

	// 4. Local host keeps exact clean local chrome without '@' remote prefix.
	m.activeHostID = remotehub.LocalProfileID
	m.activeHostName = "This computer"
	m.activeHostProfile = nil
	m.workspace = t.TempDir()
	localHomeView := ansi.Strip(m.View())
	if strings.Contains(localHomeView, "BuildBox") || !strings.Contains(localHomeView, "◉ synced") {
		t.Fatalf("expected clean local Home footer without remote host badge, got:\n%s", localHomeView)
	}
}

func mustJSONLiteral(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
