package main

import (
	"bytes"
	"context"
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
	"unicode"

	"github.com/warmdev/modex/internal/antigravity"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/claude"
	"github.com/warmdev/modex/internal/computeruse"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/gitpanel"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/preview"
	"github.com/warmdev/modex/internal/projects"
	"github.com/warmdev/modex/internal/ptybroker"
	"github.com/warmdev/modex/internal/runtime"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/worker"
	"github.com/warmdev/modex/internal/worktree"
)

type agentChatRouter interface {
	Handle(context.Context, bridge.Command, func(string, json.RawMessage)) (any, bool, error)
	Threads() []map[string]any
}

type agentArchivedLister interface {
	ThreadsFiltered(archived bool) []map[string]any
}

type agentThreadDiscoverer interface {
	DiscoverThreads(context.Context, string, bool) error
}

type agentModelLister interface {
	Models(context.Context, string) (any, error)
}

type findAgentThreads func(context.Context, string, bool) error

const (
	antigravityDiscoveryUnavailable = "antigravity_unavailable"
	opencodeDiscoveryUnavailable    = "opencode_unavailable"
	claudeDiscoveryUnavailable      = "claude_unavailable"
)

func serveAgentChatsWithHostOptions(ctx context.Context, in io.Reader, out io.Writer, cwd, agy, opencodeBinary, claudeBinary string, codex bridge.EventCaller, warmDiscovery bool, coord *execution.Coordinator, codexPending func(string) bool, hostOpts *hostRuntimeOptions) error {
	stateDir := os.Getenv("MODEX_AGENT_STATE_DIR")
	if stateDir == "" {
		return bridge.ServeEvents(ctx, in, out, cwd, codex)
	}
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		return err
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		return err
	}
	projStore, err := projects.Open(stateDir)
	if err != nil {
		return err
	}
	var cpStore *checkpoint.GitStore
	if store, cpErr := checkpoint.OpenGitStore(filepath.Join(stateDir, "checkpoints")); cpErr == nil {
		store.AddExcludedDir(stateDir)
		store.AddExcludedDir(os.Getenv("MODEX_HOST_STATE_DIR"))
		store.AddExcludedDir(os.Getenv("MODEX_PLAN_STATE_DIR"))
		cpStore = store
	}
	var emitMu sync.RWMutex
	var activeEmit func(string, json.RawMessage)
	getEmit := func() func(string, json.RawMessage) {
		emitMu.RLock()
		fn := activeEmit
		emitMu.RUnlock()
		return fn
	}
	var cpHooks execution.TurnHooks
	var ao *accountsOrchestratorHost
	if cpStore != nil {
		cpHooks = newCheckpointRuntimeHooksWithFilter(cpStore, convs, getEmit, func(tid string) bool {
			return ao != nil && ao.IsStepThread(tid)
		})
		if coord != nil {
			coord.SetHooks(cpHooks)
		}
	}

	router := antigravity.New(ctx, agy, cwd, stateDir)
	router.SetExecutionCoordinator(coord)
	router.SetDiscoveryCacheTTL(60 * time.Second)
	router.SetUsageCacheTTL(30 * time.Second)
	router.SetSkillsCacheTTL(60 * time.Second)
	router.SetModelsCacheTTL(10 * time.Minute)
	router.SetReadinessCacheTTL(5 * time.Minute)
	router.SetIdleClientTTL(15 * time.Minute)
	router.SetDiscoveryClientIdleTTL(45 * time.Second)
	oc := opencode.NewRouter(ctx, opencodeBinary, cwd, stateDir)
	oc.SetExecutionCoordinator(coord)
	oc.SetDiscoveryCacheTTL(60 * time.Second)
	oc.SetReadinessCacheTTL(5 * time.Minute)
	oc.SetIdleProcessTTL(15 * time.Minute)
	cc := claude.New(ctx, claudeBinary, cwd, stateDir)
	cc.SetExecutionCoordinator(coord)
	cc.SetDiscoveryCacheTTL(60 * time.Second)
	cc.SetReadinessCacheTTL(5 * time.Minute)
	cc.SetModelsCacheTTL(60 * time.Second)

	reg := runtime.NewRegistry()
	codexAd := newCodexAdapterWithHooks(cwd, codex, newCoordinatorTurnHooks(coord, convs, cpHooks))
	reg.Register(codexAd)
	reg.Register(newAntigravityAdapter(cwd, router))
	reg.Register(newOpenCodeAdapter(oc))
	reg.Register(newClaudeAdapter(cwd, cc))
	ao = newAccountsOrchestratorHost(stateDir, hostOpts, cwd, claudeBinary, opencodeBinary, reg, router, cc, oc, func(method string, payload any) {
		if fn := getEmit(); fn != nil {
			fn(method, mustJSON(payload))
		}
	})
	if ao != nil {
		ao.attachCheckpointStore(cpStore)
	}
	if ao != nil {
		defer ao.Close()
		if ao.accounts != nil {
			if hostOpts != nil && hostOpts.ProbeCodexReadiness {
				codexAd.readinessFn = func(pctx context.Context, _ string) map[string]any {
					p := ao.accounts.ProbeActiveCodex(pctx)
					return map[string]any{
						"id":     "codex",
						"label":  "Codex",
						"ready":  p.Ready,
						"reason": p.Reason,
					}
				}
			}
			if dir := ao.accounts.ActiveProfileDir("claude"); dir != "" {
				_ = cc.SetConfigDir(dir)
			}
		}
	}
	if warmDiscovery {
		for _, a := range reg.Adapters() {
			a.Warmup()
		}
	}
	defer func() {
		for _, a := range reg.Adapters() {
			a.Close()
		}
	}()

	hasPending := func(threadID string) bool {
		if threadID == "" {
			return false
		}
		if router.HasPendingDecision(threadID) || oc.HasPendingDecision(threadID) || cc.HasPendingDecision(threadID) {
			return true
		}
		return codexPending != nil && codexPending(threadID)
	}

	pm := projects.NewManager(
		projStore,
		newCodexProjectProvider(cwd, codex),
		newOpenCodeRouterProjectProvider(oc),
		newClaudeProjectProvider(cc),
		newAntigravityProjectProvider(router),
	)
	previewReg := preview.NewMemoryRegistry()
	previewExcludeBase := supervisorExcludedPorts()
	dynExcludedPorts := oc.ActivePorts
	if hostOpts != nil && hostOpts.DynamicExcludedPorts != nil {
		dynExtra := hostOpts.DynamicExcludedPorts
		dynExcludedPorts = func() []int {
			out := oc.ActivePorts()
			return append(out, dynExtra()...)
		}
	}
	previewExcludeFn := func() map[int]bool {
		return mergeExcludedPorts(previewExcludeBase, dynExcludedPorts)
	}
	handler := runtimeRegistryHandlerWithAccountsOrchestrator(cwd, reg, codex, convs, coord, cpStore, hasPending, pm, previewReg, previewExcludeFn, ao)
	handler = attachmentContext(func(conn string) {
		for _, a := range reg.Adapters() {
			if ssh, ok := a.(runtime.SSHContextAdapter); ok {
				ssh.SetSSHConnection(conn)
			}
		}
	}, handler)

	enricher := newNotificationContextEnricher(convs)
	if ao != nil {
		ao.attachOrchestratorServices(convs, coord, hasPending, enricher, getEmit)
	}
	safeOut := newSyncLineWriter(out)
	var wh *workerHost
	var dc *drainController
	cuMgr := computeruse.NewManager(computeruse.ManagerOptions{
		StateDir:  stateDir,
		Workspace: cwd,
		Emit: func(method string, payload any) {
			if fn := getEmit(); fn != nil {
				fn(method, mustJSON(payload))
			}
		},
		MCPCmd: computerMCPCommand,
		MCPStatusFn: func(cmd *computeruse.MCPCommandInfo) []computeruse.MCPAgentStatus {
			return computerMCPStatus(cwd, cmd)
		},
		MCPRegisterFn: func(agent string, enabled bool, cmd *computeruse.MCPCommandInfo) (computeruse.MCPRegisterResult, error) {
			return computerMCPRegister(cwd, agent, enabled, cmd)
		},
		OnChange: func() {
			if dc != nil {
				dc.NotifyChange()
			}
		},
	})
	cuMgr.CleanupStale()
	dc = newDrainController(defaultDrainSettleGrace, func() (int, []string) {
		var reasons []string
		total := 0
		if n := coord.ActiveCount(); n > 0 {
			total += n
			reasons = append(reasons, "active_turns")
		}
		if n := coord.RestoringCount(); n > 0 {
			total += n
			reasons = append(reasons, "checkpoint_restore")
		}
		codexPendingAny := hostOpts != nil && hostOpts.CodexHasPendingAll != nil && hostOpts.CodexHasPendingAll()
		if codexPendingAny || router.HasAnyPendingDecision() || oc.HasAnyPendingDecision() || cc.HasAnyPendingDecision() {
			total++
			reasons = append(reasons, "pending_decision")
		}
		if n := ao.ActiveExecutions(); n > 0 {
			total += n
			reasons = append(reasons, "orchestrator_run")
		}
		if n := wh.ActiveCount(); n > 0 {
			total += n
			reasons = append(reasons, "worker_active")
		}
		if n := cc.ActiveNativeCLICount() + oc.ActiveNativeCLICount(); n > 0 {
			total += n
			reasons = append(reasons, "native_cli_active")
		}
		if n := cuMgr.ActiveCount(); n > 0 {
			total += n
			reasons = append(reasons, "computer_use_active")
		}
		return total, reasons
	}, func(snap drainSnapshot) {
		emitDrainedNotification(safeOut, snap)
	})
	defer dc.Close()
	_, _ = cuMgr.StartIPC()
	_, _ = cuMgr.StartBrowserBridge()
	defer cuMgr.Close()
	browserTracker := newTurnBrowserTrackerWithLiveness(
		func(threadID string) bool {
			if coord != nil {
				if snap, ok := coord.Snapshot(threadID); ok && snap.Phase != execution.PhaseIdle {
					return true
				}
			}
			for _, a := range reg.Adapters() {
				if checker, ok := a.(interface{ IsThreadBusy(string) bool }); ok && checker.IsThreadBusy(threadID) {
					return true
				}
			}
			return false
		},
		func() int {
			if coord == nil {
				return -1
			}
			return coord.ActiveCount()
		},
	)
	resolveTrackerThreadID := func(raw json.RawMessage) string {
		tid := extractTurnThreadID(raw)
		if convs != nil && strings.HasPrefix(tid, "conv_") {
			if wireID, _, found := convs.ResolveThreadID(tid); found && wireID != "" {
				return wireID
			}
		}
		return tid
	}
	if coord != nil {
		coord.SetDrainGate(dc.IsDraining, func() (func(), error) {
			return dc.Admit("turn/start", nil)
		})
	}
	if hostOpts != nil && hostOpts.OnDrainGateReady != nil {
		hostOpts.OnDrainGateReady(dc)
	}
	storageStateDir := resolveSupervisorStateDirForStorage(stateDir)
	storageGate := newStorageGate()
	upgradeGate := newUpgradeGate()
	doctorGate := newDoctorGate()
	codexBin := "codex"
	if hostOpts != nil && strings.TrimSpace(hostOpts.CodexBinary) != "" {
		codexBin = hostOpts.CodexBinary
	}
	storageBusyFn := newStorageBusyChecker(coord, ao)
	gitSvc, _ := gitpanel.NewService()
	gitDeps := gitHandlerDeps{
		gitSvc:     gitSvc,
		convs:      convs,
		coord:      coord,
		hasPending: hasPending,
		ao:         ao,
	}
	ptyBroker := ptybroker.New(func(method string, payload any) {
		if fn := getEmit(); fn != nil {
			fn(method, mustJSON(payload))
		}
	})
	defer ptyBroker.CloseAll()
	wtMgr, _ := worktree.Open(stateDir)
	wStore, _ := worker.Open(stateDir)
	wh = newWorkerHost(cwd, reg, convs, pm, wtMgr, coord, ptyBroker, wStore, dc, getEmit)
	wtDeps := worktreeHandlerDeps{
		mgr:              wtMgr,
		defaultWorkspace: cwd,
		coord:            coord,
		ao:               ao,
		ptyBroker:        ptyBroker,
		workersBusy: func(wtID, wtPath string) bool {
			return wh != nil && wh.ActiveInWorktree(wtID, wtPath)
		},
	}
	return bridge.ServeCommandsWithBackgroundSlots(ctx, in, safeOut, func(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, error) {
		if cmd.ID == supervisor.DrainCommandID && cmd.Method == "supervisor/drain" {
			return handleDrainControlCommand(dc, cmd.Params)
		}
		if cmd.Method == "storage/status" || cmd.Method == "storage/cleanup" {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, admitErr
			}
			defer release()
			return handleStorageCommand(ctx, storageStateDir, cpStore, storageBusyFn, storageGate, cmd)
		}
		if cmd.Method == "host/update/check" || cmd.Method == "host/update/apply" {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, admitErr
			}
			defer release()
			return handleHostUpdateCommand(ctx, storageStateDir, upgradeGate, cmd, hostUpdateDeps{})
		}
		if cmd.Method == "host/doctor" {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, admitErr
			}
			defer release()
			return handleHostDoctorCommand(ctx, hostDoctorConfig{
				StateDir:    storageStateDir,
				Workspace:   cwd,
				CodexBin:    codexBin,
				ClaudeBin:   claudeBinary,
				OpenCodeBin: opencodeBinary,
				AgyBin:      agy,
			}, doctorGate, cmd, hostDoctorDeps{})
		}
		if bridge.IsExtensionsMethod(cmd.Method) {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, admitErr
			}
			defer release()
			return handleExtensionsCommand(cwd, cmd, extensionsDeps{})
		}
		if bridge.IsSnippetsMethod(cmd.Method) {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, admitErr
			}
			defer release()
			return handleSnippetsCommand(cmd, snippetsDeps{})
		}
		if bridge.IsGitReadMethod(cmd.Method) {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, admitErr
			}
			defer release()
			return handleGitCommandWithDeps(ctx, gitDeps, cmd)
		}
		if bridge.IsWorktreeReadMethod(cmd.Method) {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, admitErr
			}
			defer release()
			return handleWorktreeCommand(ctx, wtDeps, cmd, emit)
		}
		if bridge.IsWorkerReadMethod(cmd.Method) && wh != nil {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, admitErr
			}
			defer release()
			return wh.Handle(ctx, cmd, emit)
		}
		if bridge.IsComputerReadMethod(cmd.Method) {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, admitErr
			}
			defer release()
			return handleComputerCommand(ctx, cuMgr, cmd)
		}
		wrappedEmit := enricher.WrapEmit(emit)
		if ao != nil {
			wrappedEmit = ao.WrapEmit(wrappedEmit)
		}
		if wh != nil {
			wrappedEmit = wh.WrapEmit(wrappedEmit)
		}
		if wrappedEmit != nil {
			notifyEmit := wrappedEmit
			wrappedEmit = func(method string, params json.RawMessage) {
				notifyEmit(method, params)
				if method == "item/started" || method == "item/completed" {
					if itemEventUsesComputerTools(params) {
						browserTracker.MarkThreadUsedBrowser(extractTurnThreadID(params))
					}
				}
				if method == "turn/completed" {
					shouldRelease := browserTracker.MarkTurnEnded(extractTurnThreadID(params))
					if cuMgr != nil && (shouldRelease || (cuMgr.HasAgentControlledBrowserTabs() && coord != nil && coord.ActiveCount() == 0)) {
						go cuMgr.ReleaseAgentBrowserControl(context.Background(), "turn completed")
					}
				}
				if method == "turn/completed" || method == "decision/resolved" || method == "orchestrator/run/updated" || method == "orchestrator/run/deleted" {
					dc.NotifyChange()
				}
			}
			emitMu.Lock()
			activeEmit = wrappedEmit
			emitMu.Unlock()
		}
		if cmd.ID == supervisor.AttachmentCommandID && cmd.Method == "client/attached" {
			var p struct {
				CLISSH   bool  `json:"cli_ssh"`
				Attached *bool `json:"attached"`
			}
			if json.Unmarshal(cmd.Params, &p) == nil {
				if p.CLISSH {
					for _, a := range reg.Adapters() {
						if native, ok := a.(runtime.NativeCLIAdapter); ok {
							native.ReleaseNativeCLIs()
						}
					}
					dc.NotifyChange()
				} else if p.Attached != nil && !*p.Attached && cuMgr != nil {
					cuMgr.SetStream(false, true)
				}
			}
		}
		release, admitErr := dc.Admit(cmd.Method, cmd.Params)
		if admitErr != nil {
			return nil, admitErr
		}
		defer release()
		if bridge.IsTermMethod(cmd.Method) {
			return handleTermCommand(cwd, ptyBroker, cmd)
		}
		if bridge.IsComputerMethod(cmd.Method) {
			return handleComputerCommand(ctx, cuMgr, cmd)
		}
		if bridge.IsWorktreeMethod(cmd.Method) {
			return handleWorktreeCommand(ctx, wtDeps, cmd, wrappedEmit)
		}
		if bridge.IsWorkerMethod(cmd.Method) && wh != nil {
			return wh.Handle(ctx, cmd, wrappedEmit)
		}
		if bridge.IsGitMethod(cmd.Method) {
			return handleGitCommandWithDeps(ctx, gitDeps, cmd)
		}
		var startedThreadID string
		if cmd.Method == "turn/start" || cmd.Method == "turn/steer" {
			if lowered, lerr := lowerStructuredPromptParams(cmd.Params); lerr != nil {
				return nil, lerr
			} else if lowered != nil {
				cmd.Params = lowered
			}
			cmd.Params = injectBrowserTabReferences(cuMgr, cmd.Params)
			startedThreadID = resolveTrackerThreadID(cmd.Params)
			browserTracker.MarkTurnStarted(startedThreadID, promptRequestsBrowserControl(cmd.Params))
		}
		if cmd.Method == "turn/interrupt" && cuMgr != nil {
			if browserTracker.MarkTurnEnded(resolveTrackerThreadID(cmd.Params)) {
				go cuMgr.ReleaseAgentBrowserControl(context.Background(), "turn interrupted")
			}
		}
		enricher.ObserveCommand(cmd)
		res, callErr := handler(ctx, cmd, wrappedEmit)
		if cmd.Method == "turn/start" && callErr != nil && startedThreadID != "" {
			browserTracker.MarkTurnFailed(startedThreadID)
		}
		enricher.ObserveResult(cmd, res, callErr)
		if cmd.Method == "cli/native/end" {
			dc.NotifyChange()
		}
		return res, callErr
	}, prepareRegistryBackgroundWithAccountsOrchestrator(reg, cwd, convs, pm, previewReg, previewExcludeFn, ao))
}

func hiddenThreadsForHost(convs *conversation.Store, ao *accountsOrchestratorHost) map[string]struct{} {
	if ao != nil {
		return ao.StepThreadIDs()
	}
	if convs != nil {
		return convs.StepNativeIDs()
	}
	return nil
}

func isHiddenThreadID(id string, hiddenThreads map[string]struct{}) bool {
	if id == "" || len(hiddenThreads) == 0 {
		return false
	}
	_, hidden := hiddenThreads[id]
	return hidden
}

func prepareRegistryBackgroundWithAccountsOrchestrator(
	reg *runtime.Registry,
	cwd string,
	convs *conversation.Store,
	pm *projects.Manager,
	previewReg *preview.MemoryRegistry,
	previewExclude func() map[int]bool,
	ao *accountsOrchestratorHost,
) func(bridge.Command) (string, func(context.Context, bool) (any, error)) {
	return func(cmd bridge.Command) (string, func(context.Context, bool) (any, error)) {
		if cmd.Method == "preview/list" && previewReg != nil {
			return "preview", func(ctx context.Context, available bool) (any, error) {
				_, updatedParams, err := resolveInboundConversationParam(convs, cmd.Params)
				if err != nil {
					return nil, err
				}
				if updatedParams != nil {
					cmd.Params = updatedParams
				}
				var excl map[int]bool
				if previewExclude != nil {
					excl = previewExclude()
				}
				return handlePreviewCommandModeWithOrchestrator(ctx, cwd, convs, previewReg, excl, ao, cmd, available)
			}
		}
		if cmd.Method != "threads/list" || reg == nil {
			return "", nil
		}
		var params map[string]json.RawMessage
		if json.Unmarshal(cmd.Params, &params) != nil || params["cursor"] != nil {
			return "", nil
		}
		var agent string
		if json.Unmarshal(params["agent"], &agent) != nil || agent == "" {
			return "", nil
		}
		var archived bool
		if raw, ok := params["archived"]; ok && json.Unmarshal(raw, &archived) == nil && archived {
			return "", nil
		}
		adapter, ok := reg.ByID(agent)
		if !ok {
			return "", nil
		}
		slotKey, run := adapter.PrepareDiscovery(params, cwd)
		if slotKey == "" || run == nil {
			return "", nil
		}
		return slotKey, func(ctx context.Context, available bool) (any, error) {
			res, err := run(ctx, available)
			if err != nil {
				return res, err
			}
			hidden := hiddenThreadsForHost(convs, ao)
			return annotateAndBackfillThreadList(ctx, convs, pm, reg, agent, res, hidden, func(cursor string) (any, error) {
				nextParams := make(map[string]json.RawMessage, len(params)+1)
				for k, v := range params {
					nextParams[k] = v
				}
				nextParams["cursor"] = mustJSON(cursor)
				return adapter.ListThreads(ctx, nextParams, cwd, nil)
			})
		}
	}
}

func attachmentContext(set func(string), next bridge.CommandHandler) bridge.CommandHandler {
	// The bridge serializes lifecycle commands before normal client requests.
	var phone, terminal string
	return func(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, error) {
		if cmd.ID == supervisor.AttachmentCommandID && cmd.Method == "client/attached" {
			var p struct {
				Attached      bool   `json:"attached"`
				SSHConnection string `json:"ssh_connection"`
				CLISSH        bool   `json:"cli_ssh"`
			}
			if json.Unmarshal(cmd.Params, &p) != nil {
				set("")
				return nil, errors.New("invalid attachment context")
			}
			if p.CLISSH {
				terminal = p.SSHConnection
			} else {
				phone = ""
				if p.Attached {
					phone = p.SSHConnection
				}
			}
			selected := phone
			if selected == "" {
				selected = terminal
			}
			set(selected)
			if p.CLISSH {
				return map[string]bool{"updated": true}, nil
			}
			cmd.Params, _ = json.Marshal(struct {
				Attached bool `json:"attached"`
			}{p.Attached})
		}
		return next(ctx, cmd, emit)
	}
}

func primaryAdapter(reg *runtime.Registry) runtime.Adapter {
	if reg == nil {
		return nil
	}
	ordered := reg.AttachOrdered()
	if len(ordered) == 0 {
		return nil
	}
	return ordered[0]
}

// runtimeRegistryHandlerWithAccountsOrchestrator routes Modex commands generically across all registered
// runtime.Adapter instances without hardcoded provider switches.
func runtimeRegistryHandlerWithAccountsOrchestrator(
	cwd string,
	reg *runtime.Registry,
	codex bridge.EventCaller,
	convs *conversation.Store,
	coord *execution.Coordinator,
	cpStore *checkpoint.GitStore,
	hasPending func(string) bool,
	pm *projects.Manager,
	previewReg *preview.MemoryRegistry,
	previewExclude func() map[int]bool,
	ao *accountsOrchestratorHost,
) bridge.CommandHandler {
	if previewReg == nil {
		previewReg = preview.NewMemoryRegistry()
	}
	fallbackGitSvc, _ := gitpanel.NewService()
	return func(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, error) {
		if cmd.Method == "workspace/files" {
			return bridge.ListWorkspaceFiles(ctx, cwd, cmd.Params)
		}
		if cmd.Method == "cli/agents/check" {
			return handleCLIAgentsCheck(ctx, reg, cmd)
		}
		if cmd.Method == "cli/native" || cmd.Method == "cli/native/end" {
			return handleCLINative(ctx, reg, convs, cmd)
		}
		if cmd.Method == "agents/list" {
			res, err := handleAgentsList(ctx, reg, cmd)
			if err == nil && ao != nil {
				return ao.enrichAgentsList(ctx, res), nil
			}
			return res, err
		}
		if ao != nil && ao.Handles(cmd.Method) {
			return ao.Handle(ctx, cmd)
		}
		if pm != nil && (cmd.Method == "projects/list" || cmd.Method == "projects/create" || cmd.Method == "projects/delete") {
			return handleProjectCommand(ctx, pm, convs, &projectDeleteContext{
				cwd:        cwd,
				reg:        reg,
				coord:      coord,
				hasPending: hasPending,
			}, cmd, emit)
		}

		// Resolve inbound neutral conv_* identifiers transparently before routing.
		resolvedThreadID, updatedParams, err := resolveInboundConversationParam(convs, cmd.Params)
		if err != nil {
			return nil, err
		}
		if updatedParams != nil {
			cmd.Params = updatedParams
		}

		if cmd.Method == "checkpoints/list" || cmd.Method == "checkpoints/preview" || cmd.Method == "checkpoints/restore" {
			return handleCheckpointCommandWithOrchestrator(ctx, cwd, convs, coord, cpStore, hasPending, ao, cmd, emit)
		}
		if bridge.IsGitMethod(cmd.Method) {
			return handleGitCommandWithDeps(ctx, gitHandlerDeps{
				gitSvc:     fallbackGitSvc,
				convs:      convs,
				coord:      coord,
				hasPending: hasPending,
				ao:         ao,
			}, cmd)
		}
		if cmd.Method == "preview/list" || cmd.Method == "preview/register" || cmd.Method == "preview/unregister" {
			var excl map[int]bool
			if previewExclude != nil {
				excl = previewExclude()
			}
			return handlePreviewCommandModeWithOrchestrator(ctx, cwd, convs, previewReg, excl, ao, cmd, true)
		}

		// Lower structured multimodal InputPart payloads (Vibe Code Studio annotations,
		// voice notes, etc.) into legacy text/attachments/references when "parts" is sent.
		if cmd.Method == "turn/start" || cmd.Method == "turn/steer" {
			loweredParams, err := lowerStructuredPromptParams(cmd.Params)
			if err != nil {
				return nil, err
			}
			if loweredParams != nil {
				cmd.Params = loweredParams
			}
		}

		if strings.HasPrefix(cmd.Method, "threads/goal/") {
			var p struct {
				ThreadID string `json:"thread_id"`
			}
			if json.Unmarshal(cmd.Params, &p) == nil && p.ThreadID != "" {
				if !threadSupportsGoals(reg, p.ThreadID) {
					return nil, errors.New("goals are unsupported by this agent")
				}
			}
		}

		if cmd.Method == "threads/start" {
			return handleRegistryThreadStart(ctx, cwd, reg, codex, convs, pm, hiddenThreadsForHost(convs, ao), cmd, emit)
		}
		if cmd.Method == "models/list" {
			return handleRegistryModelsList(ctx, cwd, reg, cmd, emit)
		}
		if cmd.Method == "threads/list" {
			return handleRegistryThreadsList(ctx, cwd, reg, convs, pm, hiddenThreadsForHost(convs, ao), cmd, emit)
		}
		if cmd.Method == "client/attached" {
			return handleRegistryAttach(ctx, reg, cmd, emit)
		}

		// Dispatch thread- or decision-scoped commands via Registry.
		var scope struct {
			ThreadID   string `json:"thread_id"`
			DecisionID string `json:"decision_id"`
		}
		_ = json.Unmarshal(cmd.Params, &scope)
		if resolvedThreadID != "" && scope.ThreadID == "" {
			scope.ThreadID = resolvedThreadID
		}
		if (cmd.Method == "threads/read" || cmd.Method == "threads/turn_activity") && ao != nil && scope.ThreadID != "" {
			if rewritten := normalizeOrchStepReadWorkspace(cmd.Params, scope.ThreadID, ao); rewritten != nil {
				cmd.Params = rewritten
			}
		}

		var target runtime.Adapter
		if scope.DecisionID != "" {
			if a, ok := reg.ForDecision(scope.DecisionID); ok && a.Descriptor().AttachOrder > 10 {
				target = a
			}
		}
		if target == nil && scope.ThreadID != "" {
			if a, ok := reg.ForThread(scope.ThreadID); ok && a.Descriptor().AttachOrder > 10 {
				target = a
			}
		}

		var value any
		var handled bool
		if target != nil {
			value, handled, err = target.Handle(ctx, cmd, emit)
			if err != nil {
				return nil, err
			}
			if !handled {
				return nil, fmt.Errorf("operation is not supported for %s sessions", target.Descriptor().Label)
			}
		}
		if !handled {
			// Fallback check for secondary adapters when command had no explicit scope,
			// then dispatch to primary adapter (Codex).
			if target == nil {
				for _, a := range reg.Adapters() {
					if a.Descriptor().AttachOrder <= 10 {
						continue
					}
					v, ok, hErr := a.Handle(ctx, cmd, emit)
					if hErr != nil {
						return nil, hErr
					}
					if ok {
						value = v
						target = a
						handled = true
						break
					}
				}
			}
			if !handled {
				primary := primaryAdapter(reg)
				if primary == nil {
					return nil, errors.New("no primary runtime registered")
				}
				value, _, err = primary.Handle(ctx, cmd, emit)
				if err != nil {
					return nil, err
				}
				target = primary
			}
		}

		var runtimeID string
		if target != nil {
			runtimeID = target.Descriptor().ID
		}
		var hiddenThreads map[string]struct{}
		switch cmd.Method {
		case "threads/read", "threads/fork", "threads/rename", "threads/archive", "threads/unarchive", "threads/delete", "plans/respond":
			hiddenThreads = hiddenThreadsForHost(convs, ao)
		}
		if convs != nil || pm != nil {
			value = syncConversationPostHandle(ctx, convs, pm, reg, hiddenThreads, runtimeID, cmd, scope.ThreadID, value)
		}
		emitThreadsUpdatedPostHandle(emit, reg, hiddenThreads, runtimeID, cmd, scope.ThreadID, value)
		return value, nil
	}
}

func handleCLIAgentsCheck(ctx context.Context, reg *runtime.Registry, cmd bridge.Command) (any, error) {
	if !supervisor.CLIRequest(cmd.ID) {
		return nil, errors.New("agent check requires the local CLI")
	}
	var p map[string]json.RawMessage
	if json.Unmarshal(cmd.Params, &p) != nil || len(p) != 2 {
		return nil, errors.New("invalid agent check")
	}
	var workspace, agent string
	if json.Unmarshal(p["workspace"], &workspace) != nil || !validCLIWorkspace(workspace) || json.Unmarshal(p["agent"], &agent) != nil {
		return nil, errors.New("invalid agent check")
	}
	workspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return nil, errors.New("workspace is unavailable")
	}
	info, err := os.Stat(workspace)
	if err != nil || !info.IsDir() {
		return nil, errors.New("workspace is unavailable")
	}
	adapter, ok := reg.ByID(agent)
	if !ok {
		if entry, known := runtimeCatalogEntryByID(agent); known {
			return nil, fmt.Errorf("%s runtime is unavailable", entry.Label)
		}
		return nil, errors.New("unknown agent")
	}
	entry := adapter.Readiness(ctx, workspace)
	if entry == nil {
		return nil, fmt.Errorf("%s runtime is unavailable", adapter.Descriptor().Label)
	}
	return map[string]any{"data": []any{entry}}, nil
}

func handleCLINative(ctx context.Context, reg *runtime.Registry, convs *conversation.Store, cmd bridge.Command) (any, error) {
	if !supervisor.CLIRequest(cmd.ID) {
		return nil, errors.New("native terminal access requires the local CLI")
	}
	var p struct {
		ThreadID  string `json:"thread_id"`
		Workspace string `json:"workspace"`
	}
	if json.Unmarshal(cmd.Params, &p) != nil || !validCLIWorkspace(p.Workspace) {
		return nil, errors.New("invalid native terminal request")
	}
	threadID := p.ThreadID
	if convs != nil && strings.HasPrefix(threadID, "conv_") {
		if wireID, _, ok := convs.ResolveThreadID(threadID); ok {
			threadID = wireID
		} else {
			return nil, errors.New("unknown conversation")
		}
	}
	adapter, ok := reg.ForThread(threadID)
	if !ok {
		return nil, errors.New("native terminal runtime is unavailable")
	}
	native, ok := adapter.(runtime.NativeCLIAdapter)
	if !ok {
		return nil, errors.New("native terminal runtime is unavailable")
	}
	if cmd.Method == "cli/native/end" {
		native.ReleaseNativeCLI(p.Workspace, threadID)
		return map[string]bool{"released": true}, nil
	}
	return native.NativeCLI(ctx, p.Workspace, threadID)
}

func handleAgentsList(ctx context.Context, reg *runtime.Registry, cmd bridge.Command) (any, error) {
	var p struct {
		Workspace string `json:"workspace"`
	}
	if len(cmd.Params) > 0 && string(cmd.Params) != "null" && json.Unmarshal(cmd.Params, &p) != nil {
		return nil, errors.New("invalid workspace")
	}
	adapters := reg.Adapters()
	entries := make([]map[string]any, len(adapters))
	var wg sync.WaitGroup
	for i, adapter := range adapters {
		wg.Add(1)
		go func(idx int, a runtime.Adapter) {
			defer wg.Done()
			entries[idx] = a.Readiness(ctx, p.Workspace)
		}(i, adapter)
	}
	wg.Wait()
	data := make([]any, 0, len(entries))
	for _, entry := range entries {
		if entry != nil {
			data = append(data, entry)
		}
	}
	return map[string]any{"data": data}, nil
}

func handleRegistryThreadStart(ctx context.Context, cwd string, reg *runtime.Registry, codex bridge.EventCaller, convs *conversation.Store, pm *projects.Manager, hiddenThreads map[string]struct{}, cmd bridge.Command, emit func(string, json.RawMessage)) (any, error) {
	var p map[string]json.RawMessage
	if len(cmd.Params) > 0 && json.Unmarshal(cmd.Params, &p) != nil {
		return nil, errors.New("params must be an object")
	}
	var adapter runtime.Adapter
	if raw, ok := p["agent"]; ok {
		var agent string
		if json.Unmarshal(raw, &agent) != nil {
			return nil, errors.New("invalid agent")
		}
		var found bool
		adapter, found = reg.ByID(agent)
		if !found {
			return nil, errors.New("unknown agent")
		}
	} else {
		adapter = primaryAdapter(reg)
	}
	if adapter == nil {
		return nil, errors.New("no primary runtime registered")
	}

	var requestedProjectID string
	var standalone bool
	if rawSt, ok := p["standalone"]; ok {
		_ = json.Unmarshal(rawSt, &standalone)
	}
	if pm != nil {
		if rawPID, hasPID := p["project_id"]; hasPID && !standalone {
			if strings.TrimSpace(string(rawPID)) == "null" {
				delete(p, "project_id")
				if cleaned, err := json.Marshal(p); err == nil {
					cmd.Params = cleaned
				}
			} else {
				var projectID, workspace string
				if json.Unmarshal(rawPID, &projectID) != nil || projectID == "" || len(projectID) > 256 || strings.ContainsAny(projectID, "\r\n\x00") {
					return nil, errors.New("invalid project_id")
				}
				if json.Unmarshal(p["workspace"], &workspace) != nil || !filepath.IsAbs(workspace) {
					return nil, errors.New("project_id requires an explicit project workspace")
				}
				source, canonRoot, err := pm.ValidateWorkspace(ctx, projectID, workspace)
				if err != nil {
					return nil, err
				}
				requestedProjectID = projectID
				paramsChanged := false
				if canonRoot != "" && canonRoot != workspace {
					p["workspace"] = mustJSON(canonRoot)
					paramsChanged = true
				}
				// Codex app-server and OpenCode only accept their native project IDs; strip Modex or
				// derived workspace IDs upstream (preserving canonical cwd) and re-bind via conversations.json.
				adapterID := adapter.Descriptor().ID
				if (adapterID == "codex" && (source != "codex" || strings.HasPrefix(projectID, "codex-ws:"))) ||
					(adapterID == "opencode" && (source != "opencode" || strings.HasPrefix(projectID, "opencode-ws:"))) {
					delete(p, "project_id")
					paramsChanged = true
				}
				if paramsChanged {
					if updated, err := json.Marshal(p); err == nil {
						cmd.Params = updated
					}
				}
			}
		}
	} else if adapter.Descriptor().AttachOrder > 10 && codex != nil {
		if err := validateAgentProject(ctx, cwd, p, codex, emit); err != nil {
			return nil, err
		}
	}

	value, handled, err := adapter.Handle(ctx, cmd, emit)
	if err != nil {
		return nil, err
	}
	if !handled {
		return nil, errors.New("runtime rejected threads/start")
	}
	if requestedProjectID != "" {
		value = stampThreadProjectID(value, requestedProjectID)
	}
	if convs != nil || pm != nil {
		value = attachConversationToThreadResultWithProjects(ctx, convs, pm, reg, adapter.Descriptor().ID, value, false, requestedProjectID)
	}
	if convs != nil {
		if tid := extractResultThreadID(value); tid != "" {
			convs.TouchActivity(tid)
		}
	}
	tid, ws, pid := extractResultThreadMeta(value)
	if ws == "" {
		if rawWS, ok := p["workspace"]; ok {
			var pws string
			if json.Unmarshal(rawWS, &pws) == nil {
				ws = strings.TrimSpace(pws)
			}
		}
	}
	if pid == "" {
		pid = requestedProjectID
	}
	if !isSubagentOrHiddenThread(reg, hiddenThreads, tid, value) {
		emitThreadsUpdated(emit, threadsUpdatedEvent{
			Action:    "started",
			Agent:     adapter.Descriptor().ID,
			ThreadID:  tid,
			Workspace: ws,
			ProjectID: pid,
		})
	}
	return value, nil
}

func handleRegistryModelsList(ctx context.Context, cwd string, reg *runtime.Registry, cmd bridge.Command, emit func(string, json.RawMessage)) (any, error) {
	var p map[string]json.RawMessage
	if len(cmd.Params) > 0 && json.Unmarshal(cmd.Params, &p) != nil {
		return nil, errors.New("params must be an object")
	}
	if raw, ok := p["agent"]; ok {
		var agent string
		if json.Unmarshal(raw, &agent) != nil {
			return nil, errors.New("unknown agent")
		}
		adapter, found := reg.ByID(agent)
		if !found {
			return nil, errors.New("unknown agent")
		}
		return adapter.ListModels(ctx, cwd, p, emit)
	}
	primary := primaryAdapter(reg)
	if primary == nil {
		return nil, errors.New("no primary runtime registered")
	}
	value, _, err := primary.Handle(ctx, cmd, emit)
	return value, err
}

func handleRegistryThreadsList(ctx context.Context, cwd string, reg *runtime.Registry, convs *conversation.Store, pm *projects.Manager, hiddenThreads map[string]struct{}, cmd bridge.Command, emit func(string, json.RawMessage)) (any, error) {
	var p map[string]json.RawMessage
	if len(cmd.Params) > 0 && json.Unmarshal(cmd.Params, &p) != nil {
		return nil, errors.New("params must be an object")
	}
	if raw, ok := p["agent"]; ok {
		var agent string
		if json.Unmarshal(raw, &agent) != nil {
			return nil, errors.New("invalid agent")
		}
		adapter, found := reg.ByID(agent)
		if !found {
			return nil, errors.New("unknown agent")
		}
		value, err := adapter.ListThreads(ctx, p, cwd, emit)
		if err != nil {
			return nil, err
		}
		return annotateAndBackfillThreadList(ctx, convs, pm, reg, agent, value, hiddenThreads, func(cursor string) (any, error) {
			nextParams := make(map[string]json.RawMessage, len(p)+1)
			for k, v := range p {
				nextParams[k] = v
			}
			nextParams["cursor"] = mustJSON(cursor)
			return adapter.ListThreads(ctx, nextParams, cwd, emit)
		})
	}
	primary := primaryAdapter(reg)
	if primary == nil {
		return nil, errors.New("no primary runtime registered")
	}
	value, _, err := primary.Handle(ctx, cmd, emit)
	if err != nil {
		return nil, err
	}
	value, err = appendLegacyAdapterChats(value, cmd.Params, cwd, reg)
	if err != nil {
		return nil, err
	}
	return annotateAndBackfillThreadList(ctx, convs, pm, reg, primary.Descriptor().ID, value, hiddenThreads, func(cursor string) (any, error) {
		nextParams := make(map[string]json.RawMessage, len(p)+1)
		for k, v := range p {
			nextParams[k] = v
		}
		nextParams["cursor"] = mustJSON(cursor)
		encoded, mErr := json.Marshal(nextParams)
		if mErr != nil {
			return nil, mErr
		}
		nextCmd := cmd
		nextCmd.Params = encoded
		nextVal, _, hErr := primary.Handle(ctx, nextCmd, emit)
		return nextVal, hErr
	})
}

const maxHiddenBackfillPages = 8

func countPageDataItems(rawData any) int {
	switch items := rawData.(type) {
	case []map[string]any:
		return len(items)
	case []any:
		return len(items)
	default:
		return 0
	}
}

func annotateAndBackfillThreadList(
	ctx context.Context,
	convs *conversation.Store,
	pm *projects.Manager,
	reg *runtime.Registry,
	fallbackRuntime string,
	initial any,
	hiddenThreads map[string]struct{},
	fetchNext func(cursor string) (any, error),
) (any, error) {
	curVal := initial
	seenCursors := make(map[string]struct{})
	for pageIdx := 0; pageIdx <= maxHiddenBackfillPages; pageIdx++ {
		rawCount := 0
		if rawPage, ok := decodeToMapPreservingNumbers(curVal); ok {
			rawCount = countPageDataItems(rawPage["data"])
		}
		annotated := curVal
		if convs != nil || pm != nil || len(hiddenThreads) > 0 {
			annotated = annotateConversationList(ctx, convs, pm, reg, fallbackRuntime, curVal, hiddenThreads)
		}
		if len(hiddenThreads) == 0 || fetchNext == nil {
			return annotated, nil
		}
		filteredPage, ok := decodeToMapPreservingNumbers(annotated)
		if !ok {
			return annotated, nil
		}
		filteredCount := countPageDataItems(filteredPage["data"])
		nextCur, _ := filteredPage["next_cursor"].(string)
		if rawCount == 0 || filteredCount > 0 || nextCur == "" {
			return annotated, nil
		}
		if _, seen := seenCursors[nextCur]; seen || pageIdx == maxHiddenBackfillPages {
			return annotated, nil
		}
		seenCursors[nextCur] = struct{}{}
		nextVal, err := fetchNext(nextCur)
		if err != nil {
			return annotated, nil
		}
		curVal = nextVal
	}
	return initial, nil
}

func normalizeOrchStepReadWorkspace(raw json.RawMessage, threadID string, ao *accountsOrchestratorHost) json.RawMessage {
	stepWS, runWS, ok := ao.StepWorkspaceLookup(threadID)
	if !ok || stepWS == "" {
		return nil
	}
	p := map[string]json.RawMessage{}
	if len(raw) > 0 && string(raw) != "null" && json.Unmarshal(raw, &p) != nil {
		return nil
	}
	var supplied string
	hasWS := false
	if rawWS, present := p["workspace"]; present && string(rawWS) != "null" {
		if json.Unmarshal(rawWS, &supplied) != nil {
			return nil
		}
		hasWS = true
	}
	matchesAllowed := !hasWS || strings.TrimSpace(supplied) == "" ||
		sameOrchPath(supplied, runWS) ||
		sameOrchPath(supplied, stepWS)
	if !matchesAllowed {
		return nil
	}
	if supplied == stepWS && hasWS {
		return nil
	}
	p["workspace"] = mustJSON(stepWS)
	encoded, err := json.Marshal(p)
	if err != nil {
		return nil
	}
	return encoded
}

func sameOrchPath(a, b string) bool {
	ca := strings.TrimSpace(a)
	cb := strings.TrimSpace(b)
	if ca == "" || cb == "" {
		return false
	}
	if filepath.Clean(ca) == filepath.Clean(cb) {
		return true
	}
	ra := canonicalOrchPathAllowDeleted(ca)
	rb := canonicalOrchPathAllowDeleted(cb)
	return ra != "" && rb != "" && ra == rb
}

func canonicalOrchPathAllowDeleted(path string) string {
	cur := filepath.Clean(path)
	var suffix []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{filepath.Clean(resolved)}, suffix...)
			return filepath.Join(parts...)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(path)
		}
		suffix = append([]string{filepath.Base(cur)}, suffix...)
		cur = parent
	}
}

func handleRegistryAttach(ctx context.Context, reg *runtime.Registry, cmd bridge.Command, emit func(string, json.RawMessage)) (any, error) {
	// Ordered ascending by AttachOrder so Codex resets decisions before secondary runtimes replay theirs.
	ordered := reg.AttachOrdered()
	var primaryResult any
	for i, adapter := range ordered {
		val, _, err := adapter.Handle(ctx, cmd, emit)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			primaryResult = val
		}
	}
	return primaryResult, nil
}

func threadSupportsGoals(reg *runtime.Registry, threadID string) bool {
	if adapter, ok := reg.ForThread(threadID); ok {
		gc, isGoal := adapter.(runtime.GoalCapable)
		if !isGoal || !gc.SupportsGoals() {
			return false
		}
		// Never leak a thread belonging to an unregistered built-in runtime into the catch-all adapter.
		if inferred := catalogInferAgent(threadID, ""); inferred != "" && inferred != adapter.Descriptor().ID {
			return false
		}
		return true
	}
	return false
}

func resolveInboundConversationParam(convs *conversation.Store, raw json.RawMessage) (string, json.RawMessage, error) {
	if convs == nil || len(raw) == 0 {
		return "", nil, nil
	}
	var p map[string]json.RawMessage
	if json.Unmarshal(raw, &p) != nil || p == nil {
		return "", nil, nil
	}
	rawID, ok := p["thread_id"]
	if !ok {
		return "", nil, nil
	}
	var threadID string
	if json.Unmarshal(rawID, &threadID) != nil || !strings.HasPrefix(threadID, "conv_") {
		return threadID, nil, nil
	}
	wireID, _, found := convs.ResolveThreadID(threadID)
	if !found {
		return "", nil, errors.New("unknown conversation")
	}
	p["thread_id"] = mustJSON(wireID)
	encoded, err := json.Marshal(p)
	if err != nil {
		return "", nil, err
	}
	return wireID, encoded, nil
}

func lowerStructuredPromptParams(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var p map[string]json.RawMessage
	if json.Unmarshal(raw, &p) != nil || p == nil {
		return nil, nil
	}
	rawParts, hasParts := p["parts"]
	if !hasParts {
		return nil, nil
	}
	if strings.TrimSpace(string(rawParts)) == "null" {
		delete(p, "parts")
		return json.Marshal(p)
	}
	if _, hasText := p["text"]; hasText {
		return nil, errors.New("parts cannot be combined with legacy text parameter")
	}
	if _, hasAtt := p["attachments"]; hasAtt {
		return nil, errors.New("parts cannot be combined with legacy attachments parameter")
	}
	if _, hasRef := p["references"]; hasRef {
		return nil, errors.New("parts cannot be combined with legacy references parameter")
	}
	parts, usedParts, err := runtime.ParsePromptInput(p)
	if err != nil {
		return nil, err
	}
	if !usedParts {
		delete(p, "parts")
		return json.Marshal(p)
	}
	if len(parts) == 0 {
		return nil, errors.New("parts must not be empty")
	}
	text, attachments, refs := runtime.LowerPartsToLegacy(parts)
	delete(p, "parts")
	delete(p, "attachments")
	delete(p, "references")
	p["text"] = mustJSON(text)
	if len(attachments) > 0 {
		p["attachments"] = mustJSON(attachments)
	}
	if len(refs) > 0 {
		p["references"] = mustJSON(refs)
	}
	return json.Marshal(p)
}

func syncConversationPostHandle(ctx context.Context, convs *conversation.Store, pm *projects.Manager, reg *runtime.Registry, hiddenThreads map[string]struct{}, runtimeID string, cmd bridge.Command, wireThreadID string, value any) any {
	switch cmd.Method {
	case "threads/read":
		if isHiddenThreadID(wireThreadID, hiddenThreads) {
			return value
		}
		return attachConversationToThreadResultWithProjects(ctx, convs, pm, reg, runtimeID, value, true, "")
	case "threads/resume":
		res := attachConversationToThreadResultWithProjects(ctx, convs, pm, reg, runtimeID, value, false, "")
		return res
	case "threads/fork":
		res := attachConversationToThreadResultWithProjects(ctx, convs, pm, reg, runtimeID, value, false, "")
		if convs != nil {
			if forkedID := extractResultThreadID(res); forkedID != "" {
				convs.TouchActivity(forkedID)
			} else if wireThreadID != "" {
				convs.TouchActivity(wireThreadID)
			}
		}
		return res
	case "turn/start", "turn/steer":
		if convs != nil && wireThreadID != "" && !isHiddenThreadID(wireThreadID, hiddenThreads) {
			convs.TouchActivity(wireThreadID)
		}
	case "threads/rename":
		var p struct {
			Name string `json:"name"`
		}
		if convs != nil && json.Unmarshal(cmd.Params, &p) == nil && wireThreadID != "" {
			convs.UpdateMetadata(wireThreadID, p.Name, nil)
		}
	case "threads/archive":
		if convs != nil && wireThreadID != "" {
			archived := true
			convs.UpdateMetadata(wireThreadID, "", &archived)
		}
	case "threads/unarchive":
		if convs != nil && wireThreadID != "" {
			archived := false
			convs.UpdateMetadata(wireThreadID, "", &archived)
		}
	case "threads/delete":
		if convs != nil && wireThreadID != "" {
			convs.Delete(wireThreadID)
		}
	}
	return value
}

func decodeToMapPreservingNumbers(value any) (map[string]any, bool) {
	if existing, ok := value.(map[string]any); ok && existing != nil {
		copied := make(map[string]any, len(existing)+2)
		for k, v := range existing {
			copied[k] = v
		}
		return copied, true
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil || out == nil {
		return nil, false
	}
	return out, true
}

func attachConversationToThreadResultWithProjects(ctx context.Context, convs *conversation.Store, pm *projects.Manager, reg *runtime.Registry, fallbackRuntime string, value any, includeExecutions bool, explicitProjectID string) any {
	result, ok := decodeToMapPreservingNumbers(value)
	if !ok {
		return value
	}
	thread, ok := result["thread"].(map[string]any)
	if !ok {
		return value
	}
	id, _ := thread["id"].(string)
	if id == "" || reg.IsSubagent(id) {
		return value
	}
	agent, _ := thread["agent"].(string)
	if agent == "" {
		agent = reg.InferAgent(id, fallbackRuntime)
	}
	ws, _ := thread["cwd"].(string)
	if ws == "" {
		ws, _ = thread["workspace"].(string)
	}
	title, _ := thread["name"].(string)
	if title == "" {
		title, _ = thread["title"].(string)
	}
	copiedThread := make(map[string]any, len(thread)+2)
	for k, v := range thread {
		copiedThread[k] = v
	}
	storedProjectID := explicitProjectID
	if convs != nil {
		if conv, err := convs.EnsureForThread(id, agent, ws, title); err == nil {
			if explicitProjectID != "" {
				_ = convs.SetProjectID(id, explicitProjectID)
			} else if conv.ProjectID != "" {
				storedProjectID = conv.ProjectID
			}
			copiedThread["conversation_id"] = conv.ID
			result["conversation_id"] = conv.ID
			if includeExecutions && len(conv.Executions) > 1 {
				result["executions"] = conv.Executions
			}
		}
	}
	applyProjectAnnotation(ctx, pm, storedProjectID, copiedThread)
	result["thread"] = copiedThread
	return result
}

func annotateConversationList(ctx context.Context, convs *conversation.Store, pm *projects.Manager, reg *runtime.Registry, fallbackRuntime string, value any, hiddenThreads map[string]struct{}) any {
	page, ok := decodeToMapPreservingNumbers(value)
	if !ok {
		return value
	}
	var threadMaps []map[string]any
	switch rawItems := page["data"].(type) {
	case []map[string]any:
		if len(rawItems) == 0 {
			return value
		}
		threadMaps = make([]map[string]any, 0, len(rawItems))
		for _, item := range rawItems {
			id, _ := item["id"].(string)
			if isHiddenThreadID(id, hiddenThreads) {
				continue
			}
			copied := make(map[string]any, len(item)+2)
			for k, v := range item {
				copied[k] = v
			}
			threadMaps = append(threadMaps, copied)
		}
		page["data"] = threadMaps
	case []any:
		if len(rawItems) == 0 {
			return value
		}
		copiedSlice := make([]any, 0, len(rawItems))
		for _, rawItem := range rawItems {
			if m, ok := rawItem.(map[string]any); ok {
				id, _ := m["id"].(string)
				if isHiddenThreadID(id, hiddenThreads) {
					continue
				}
				copied := make(map[string]any, len(m)+2)
				for k, v := range m {
					copied[k] = v
				}
				copiedSlice = append(copiedSlice, copied)
				threadMaps = append(threadMaps, copied)
			} else {
				copiedSlice = append(copiedSlice, rawItem)
			}
		}
		page["data"] = copiedSlice
	default:
		return value
	}
	var ensured map[string]conversation.Conversation
	if convs != nil {
		ensureItems := make([]conversation.EnsureItem, 0, len(threadMaps))
		for _, thread := range threadMaps {
			id, _ := thread["id"].(string)
			if id == "" || reg.IsSubagent(id) {
				continue
			}
			agent, _ := thread["agent"].(string)
			if agent == "" {
				agent = reg.InferAgent(id, fallbackRuntime)
			}
			ws, _ := thread["cwd"].(string)
			if ws == "" {
				ws, _ = thread["workspace"].(string)
			}
			title, _ := thread["name"].(string)
			if title == "" {
				title, _ = thread["title"].(string)
			}
			ensureItems = append(ensureItems, conversation.EnsureItem{
				LegacyID:  id,
				RuntimeID: agent,
				Workspace: ws,
				Title:     title,
			})
		}
		ensured = convs.EnsureBatch(ensureItems)
	}
	for _, thread := range threadMaps {
		storedProjectID := ""
		var convLastActiveMs int64
		if id, _ := thread["id"].(string); id != "" && ensured != nil {
			if conv, ok := ensured[id]; ok {
				thread["conversation_id"] = conv.ID
				storedProjectID = conv.ProjectID
				convLastActiveMs = conv.LastActiveAt
			}
		}
		nativeUpdatedAt := extractTimestampMs(thread["updated_at"])
		nativeMs := max(
			extractTimestampMs(thread["updated_at_ms"]),
			max(nativeUpdatedAt, extractTimestampMs(thread["updatedAt"])),
		)
		effectiveMs := max(nativeMs, convLastActiveMs)
		if effectiveMs > 0 {
			thread["updated_at_ms"] = effectiveMs
			if nativeUpdatedAt == 0 {
				thread["updated_at"] = effectiveMs / 1000
			} else if effectiveMs/1000 > nativeUpdatedAt/1000 {
				if isRawMillis(thread["updated_at"]) {
					thread["updated_at"] = effectiveMs
				} else {
					thread["updated_at"] = effectiveMs / 1000
				}
			}
		}
		applyProjectAnnotation(ctx, pm, storedProjectID, thread)
	}
	return page
}

func extractResultThreadID(value any) string {
	tid, _, _ := extractResultThreadMeta(value)
	return tid
}

func extractResultThreadMeta(value any) (threadID, workspace, projectID string) {
	result, ok := decodeToMapPreservingNumbers(value)
	if !ok {
		return "", "", ""
	}
	var thread map[string]any
	if t, ok := result["thread"].(map[string]any); ok {
		thread = t
	} else if sess, ok := result["session"].(map[string]any); ok {
		if t, ok := sess["thread"].(map[string]any); ok {
			thread = t
		}
	}
	if thread != nil {
		threadID, _ = thread["id"].(string)
		workspace, _ = thread["cwd"].(string)
		if workspace == "" {
			workspace, _ = thread["workspace"].(string)
		}
		projectID, _ = thread["projectId"].(string)
		if projectID == "" {
			projectID, _ = thread["project_id"].(string)
		}
	}
	if threadID == "" {
		threadID, _ = result["thread_id"].(string)
	}
	if workspace == "" {
		workspace, _ = result["workspace"].(string)
	}
	if projectID == "" {
		projectID, _ = result["projectId"].(string)
		if projectID == "" {
			projectID, _ = result["project_id"].(string)
		}
	}
	return strings.TrimSpace(threadID), strings.TrimSpace(workspace), strings.TrimSpace(projectID)
}

func extractResultSubagent(value any) bool {
	result, ok := decodeToMapPreservingNumbers(value)
	if !ok {
		return false
	}
	hasFlag := func(m map[string]any) bool {
		if m == nil {
			return false
		}
		if b, _ := m["is_subagent"].(bool); b {
			return true
		}
		if b, _ := m["subagent"].(bool); b {
			return true
		}
		if src, _ := m["thread_source"].(string); strings.EqualFold(strings.TrimSpace(src), "subagent") {
			return true
		}
		return false
	}
	if hasFlag(result) {
		return true
	}
	if t, ok := result["thread"].(map[string]any); ok && hasFlag(t) {
		return true
	}
	if sess, ok := result["session"].(map[string]any); ok {
		if t, ok := sess["thread"].(map[string]any); ok && hasFlag(t) {
			return true
		}
	}
	return false
}

func isSubagentOrHiddenThread(reg *runtime.Registry, hiddenThreads map[string]struct{}, tid string, value any) bool {
	tid = strings.TrimSpace(tid)
	if tid == "" {
		return true
	}
	if isHiddenThreadID(tid, hiddenThreads) {
		return true
	}
	if reg != nil && reg.IsSubagent(tid) {
		return true
	}
	return extractResultSubagent(value)
}

func extractResultStringField(value any, key string) string {
	result, ok := decodeToMapPreservingNumbers(value)
	if !ok {
		return ""
	}
	s, _ := result[key].(string)
	return strings.TrimSpace(s)
}

type threadsUpdatedEvent struct {
	Action         string   `json:"action"`
	Agent          string   `json:"agent,omitempty"`
	ThreadID       string   `json:"thread_id,omitempty"`
	Title          string   `json:"title,omitempty"`
	Workspace      string   `json:"workspace,omitempty"`
	ProjectID      string   `json:"project_id,omitempty"`
	DeletedThreads []string `json:"deleted_threads,omitempty"`
}

func sanitizeThreadsEventText(s string) string {
	clean := strings.Map(func(r rune) rune {
		if r == '\t' || r == '\r' || r == '\n' {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	out := strings.Join(strings.Fields(clean), " ")
	const maxBytes = 512
	if len(out) > maxBytes {
		cut := 0
		for i := range out {
			if i > maxBytes {
				break
			}
			cut = i
		}
		out = strings.TrimSpace(out[:cut])
	}
	return out
}

func emitThreadsUpdated(emit func(string, json.RawMessage), ev threadsUpdatedEvent) {
	if emit == nil || strings.TrimSpace(ev.Action) == "" {
		return
	}
	ev.Title = sanitizeThreadsEventText(ev.Title)
	emit("threads/updated", mustJSON(ev))
}

func emitThreadsUpdatedPostHandle(emit func(string, json.RawMessage), reg *runtime.Registry, hiddenThreads map[string]struct{}, runtimeID string, cmd bridge.Command, wireThreadID string, value any) {
	if emit == nil {
		return
	}
	switch cmd.Method {
	case "threads/fork":
		tid, ws, pid := extractResultThreadMeta(value)
		if tid == "" {
			tid = strings.TrimSpace(wireThreadID)
		}
		if !isSubagentOrHiddenThread(reg, hiddenThreads, tid, value) {
			emitThreadsUpdated(emit, threadsUpdatedEvent{
				Action:    "forked",
				Agent:     runtimeID,
				ThreadID:  tid,
				Workspace: ws,
				ProjectID: pid,
			})
		}
	case "threads/rename":
		var p struct {
			Name string `json:"name"`
		}
		if !isSubagentOrHiddenThread(reg, hiddenThreads, wireThreadID, value) {
			_ = json.Unmarshal(cmd.Params, &p)
			emitThreadsUpdated(emit, threadsUpdatedEvent{
				Action:   "renamed",
				Agent:    runtimeID,
				ThreadID: wireThreadID,
				Title:    p.Name,
			})
		}
	case "threads/archive":
		if !isSubagentOrHiddenThread(reg, hiddenThreads, wireThreadID, value) {
			emitThreadsUpdated(emit, threadsUpdatedEvent{
				Action:   "archived",
				Agent:    runtimeID,
				ThreadID: wireThreadID,
			})
		}
	case "threads/unarchive":
		if !isSubagentOrHiddenThread(reg, hiddenThreads, wireThreadID, value) {
			emitThreadsUpdated(emit, threadsUpdatedEvent{
				Action:   "unarchived",
				Agent:    runtimeID,
				ThreadID: wireThreadID,
			})
		}
	case "threads/delete":
		if !isSubagentOrHiddenThread(reg, hiddenThreads, wireThreadID, value) {
			emitThreadsUpdated(emit, threadsUpdatedEvent{
				Action:   "deleted",
				Agent:    runtimeID,
				ThreadID: wireThreadID,
			})
		}
	case "plans/respond":
		target, ws, pid := extractResultThreadMeta(value)
		if target == "" {
			target = extractResultStringField(value, "thread_id")
		}
		source := extractResultStringField(value, "source_thread_id")
		if target != "" && target != source && !isSubagentOrHiddenThread(reg, hiddenThreads, target, value) {
			emitThreadsUpdated(emit, threadsUpdatedEvent{
				Action:    "started",
				Agent:     runtimeID,
				ThreadID:  target,
				Workspace: ws,
				ProjectID: pid,
			})
		}
	}
}

func rawTimestampVal(raw any) int64 {
	switch v := raw.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
		if f, err := v.Float64(); err == nil {
			return int64(f)
		}
	}
	return 0
}

func isRawMillis(raw any) bool {
	return rawTimestampVal(raw) >= 1_000_000_000_000
}

func extractTimestampMs(raw any) int64 {
	val := rawTimestampVal(raw)
	if val <= 0 {
		return 0
	}
	if val < 1_000_000_000_000 {
		return val * 1000
	}
	return val
}

func appendLegacyAdapterChats(value any, params json.RawMessage, cwd string, reg *runtime.Registry) (any, error) {
	var options struct {
		Cursor    string `json:"cursor"`
		Workspace string `json:"workspace"`
		All       bool   `json:"all_workspaces"`
		Archived  bool   `json:"archived"`
	}
	if len(params) > 0 && json.Unmarshal(params, &options) != nil {
		return value, nil
	}
	if options.Workspace != "" {
		var err error
		cwd, err = filepath.EvalSymlinks(options.Workspace)
		if err != nil {
			return nil, errors.New("workspace is unavailable")
		}
	}
	if options.Cursor != "" || options.Archived {
		return value, nil
	}
	var threads []map[string]any
	for _, adapter := range reg.Adapters() {
		if legacy, ok := adapter.(runtime.LegacyAppendAdapter); ok {
			threads = append(threads, legacy.CachedThreads()...)
		}
	}
	if len(threads) == 0 {
		return value, nil
	}
	var page struct {
		Data []json.RawMessage `json:"data"`
		Next *string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(mustJSON(value), &page); err != nil {
		return nil, err
	}
	for _, thread := range threads {
		if options.All || thread["cwd"] == cwd {
			page.Data = append(page.Data, mustJSON(thread))
		}
	}
	return page, nil
}

func agentChatPage(ctx context.Context, p map[string]json.RawMessage, cwd string, router agentChatRouter, discover findAgentThreads, discoveryAvailable bool) (any, error) {
	return agentChatPageWithWarning(ctx, p, cwd, router, discover, discoveryAvailable, antigravityDiscoveryUnavailable)
}

func agentChatPageWithWarning(ctx context.Context, p map[string]json.RawMessage, cwd string, router agentChatRouter, discover findAgentThreads, discoveryAvailable bool, unavailableWarning string) (any, error) {
	limit := 20
	cursor := ""
	all := false
	archived := false
	for key, raw := range p {
		switch key {
		case "agent":
		case "workspace":
			var path string
			if json.Unmarshal(raw, &path) != nil || !validCLIWorkspace(path) {
				return nil, errors.New("invalid workspace")
			}
			var err error
			cwd, err = filepath.EvalSymlinks(path)
			if err != nil {
				return nil, errors.New("workspace is unavailable")
			}
			info, err := os.Stat(cwd)
			if err != nil || !info.IsDir() {
				return nil, errors.New("workspace is unavailable")
			}
		case "limit":
			if json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > 100 {
				return nil, errors.New("limit must be 1..100")
			}
		case "cursor":
			if json.Unmarshal(raw, &cursor) != nil || cursor == "" || len(cursor) > 4096 || strings.ContainsAny(cursor, "\r\n\x00") {
				return nil, errors.New("invalid cursor")
			}
		case "all_workspaces":
			if string(raw) == "null" || json.Unmarshal(raw, &all) != nil {
				return nil, errors.New("all_workspaces must be boolean")
			}
		case "archived":
			if string(raw) == "null" || json.Unmarshal(raw, &archived) != nil {
				return nil, errors.New("archived must be boolean")
			}
		default:
			return nil, errors.New("unknown parameter")
		}
	}
	lister, supportsArchived := router.(agentArchivedLister)
	if archived && !supportsArchived {
		return nil, errors.New("archived is unsupported")
	}
	if discover != nil && !all && p["workspace"] == nil {
		if canonical, err := filepath.EvalSymlinks(cwd); err == nil {
			cwd = canonical
		}
	}
	result := map[string]any{}
	if !archived && cursor == "" && discover != nil {
		hasFresh := false
		if !discoveryAvailable {
			if fresh, ok := router.(interface{ HasFreshDiscovery(string, bool) bool }); ok {
				hasFresh = fresh.HasFreshDiscovery(cwd, all)
			}
		}
		if !hasFresh && (!discoveryAvailable || discover(ctx, cwd, all) != nil) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if unavailableWarning == "" {
				unavailableWarning = antigravityDiscoveryUnavailable
			}
			result["discovery_warning"] = unavailableWarning
		}
	}
	var threads []map[string]any
	if supportsArchived {
		threads = lister.ThreadsFiltered(archived)
	} else {
		threads = router.Threads()
	}
	threadTs := func(m map[string]any) int64 {
		return max(
			extractTimestampMs(m["updated_at_ms"]),
			max(extractTimestampMs(m["updated_at"]), extractTimestampMs(m["updatedAt"])),
		)
	}
	sort.SliceStable(threads, func(i, j int) bool {
		ti, tj := threadTs(threads[i]), threadTs(threads[j])
		if ti != tj {
			return ti > tj
		}
		ai, _ := threads[i]["id"].(string)
		aj, _ := threads[j]["id"].(string)
		return ai < aj
	})
	matching := make([]map[string]any, 0, len(threads))
	for _, thread := range threads {
		if !all && thread["cwd"] != cwd {
			continue
		}
		matching = append(matching, thread)
	}
	if cursor != "" {
		cursorIdx := -1
		for i, thread := range matching {
			if id, _ := thread["id"].(string); id == cursor {
				cursorIdx = i
				break
			}
		}
		if cursorIdx >= 0 {
			matching = matching[cursorIdx+1:]
		} else {
			filtered := matching[:0]
			for _, thread := range matching {
				if id, _ := thread["id"].(string); id > cursor {
					filtered = append(filtered, thread)
				}
			}
			matching = filtered
		}
	}
	data := make([]map[string]any, 0, limit)
	var next any
	for i, thread := range matching {
		if i == limit {
			next = data[len(data)-1]["id"]
			break
		}
		data = append(data, thread)
	}
	result["data"], result["next_cursor"] = data, next
	return result, nil
}

func validateAgentProject(ctx context.Context, cwd string, p map[string]json.RawMessage, codex bridge.EventCaller, emit func(string, json.RawMessage)) error {
	raw, ok := p["project_id"]
	if !ok {
		return nil
	}
	var project, workspace string
	if json.Unmarshal(raw, &project) != nil || project == "" || len(project) > 256 || strings.ContainsAny(project, "\r\n\x00") {
		return errors.New("invalid project_id")
	}
	if json.Unmarshal(p["workspace"], &workspace) != nil || !filepath.IsAbs(workspace) {
		return errors.New("project_id requires an explicit project workspace")
	}
	selected, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return errors.New("workspace is unavailable")
	}
	cursor := ""
	for i := 0; i < 100; i++ {
		params := map[string]any{"limit": 100}
		if cursor != "" {
			params["cursor"] = cursor
		}
		encoded, _ := json.Marshal(params)
		value, err := bridge.HandleEvents(ctx, cwd, bridge.Command{Method: "projects/list", Params: encoded}, codex, emit)
		if err != nil {
			return err
		}
		var page struct {
			Data []struct {
				ID    string `json:"id"`
				Roots []struct {
					Path string `json:"path"`
				} `json:"roots"`
			} `json:"data"`
			Next *string `json:"next_cursor"`
		}
		if json.Unmarshal(mustJSON(value), &page) != nil || page.Data == nil {
			return errors.New("invalid project list response")
		}
		for _, entry := range page.Data {
			if entry.ID == project {
				for _, root := range entry.Roots {
					p, err := filepath.EvalSymlinks(root.Path)
					if err == nil && p == selected {
						return nil
					}
				}
			}
		}
		if page.Next == nil || *page.Next == "" {
			break
		}
		if *page.Next == cursor {
			return errors.New("invalid project cursor")
		}
		cursor = *page.Next
	}
	return errors.New("workspace does not belong to selected project")
}
