package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/gitpanel"
	opencode "github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/projects"
	"github.com/warmdev/modex/internal/ptybroker"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/worktree"
)

// serveOpenCodeHost starts an isolated OpenCode server and serves the Modex
// read/turn surface over stdio for the lifetime of this connection.
func serveOpenCodeHost(cwd string, b backendSpec) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serveOpenCodeHostWithIO(ctx, cwd, b, os.Stdin, os.Stdout, nil)
}

func serveOpenCodeHostWithIO(ctx context.Context, cwd string, b backendSpec, in io.Reader, out io.Writer, onReady func() error) error {
	p, err := opencode.StartProcess(ctx, b.opencode, cwd, os.Environ())
	if err != nil {
		return err
	}
	defer p.Close()
	return serveOpenCodeBridgeWithBinaryAndReady(ctx, p, in, out, cwd, b.opencode, onReady)
}

func wrapOpenCodeDecisionEmit(emit func(string, json.RawMessage), onResolved func()) func(string, json.RawMessage) {
	return func(method string, params json.RawMessage) {
		emit(method, params)
		if method == "decision/resolved" && onResolved != nil {
			onResolved()
		}
	}
}

func serveOpenCodeBridge(ctx context.Context, p *opencode.Process, in io.Reader, out io.Writer, cwd string) error {
	return serveOpenCodeBridgeWithBinary(ctx, p, in, out, cwd, "opencode")
}

func serveOpenCodeBridgeWithBinary(ctx context.Context, p *opencode.Process, in io.Reader, out io.Writer, cwd, opencodeBin string) error {
	return serveOpenCodeBridgeWithBinaryAndReady(ctx, p, in, out, cwd, opencodeBin, nil)
}

func serveOpenCodeBridgeWithBinaryAndReady(ctx context.Context, p *opencode.Process, in io.Reader, out io.Writer, cwd, opencodeBin string, onReady func() error) error {
	safeOut := newSyncLineWriter(out)
	writer := opencode.NewWriter(safeOut)
	var dc *drainController
	synth := opencode.NewSynthesizer(cwd, writer.Emit)
	client := opencode.NewClient(p.BaseURL(), p.Client(), cwd)
	synth.ContextWindow = client.ContextWindowForSession
	synth.OnModelSelected = client.RememberSessionModel
	client.SetInboxWaiter(synth.WaitInbox)
	emitDecision := wrapOpenCodeDecisionEmit(writer.Emit, func() {
		if dc != nil {
			dc.NotifyChange()
		}
	})
	decisions := opencode.NewDecisions(cwd, emitDecision, synth.TurnID, func(replyCtx context.Context, sessionID, requestID, decision string) error {
		return client.ReplyPermission(replyCtx, sessionID, requestID, decision)
	})
	decisions.ReplyForm = client.ReplyForm
	dc = newDrainController(defaultDrainSettleGrace, func() (int, []string) {
		var reasons []string
		total := 0
		if synth.HasActiveWork() {
			total++
			reasons = append(reasons, "active_turns")
		}
		if decisions.HasAnyPending() {
			total++
			reasons = append(reasons, "pending_decision")
		}
		return total, reasons
	}, func(snap drainSnapshot) {
		emitDrainedNotification(safeOut, snap)
	})
	defer dc.Close()
	synth.OnTurnComplete = func(sessionID, turnID string) {
		decisions.Resolve(sessionID, turnID)
		dc.NotifyChange()
	}
	decisions.OnUnsupportedInput = synth.UnsupportedInput

	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	stream := opencode.NewStream(client, synth, decisions.Handle)
	stream.OnPermissions = decisions.Reconcile
	stream.Forms = decisions
	go func() { _ = stream.Run(streamCtx) }()

	call := func(requestCtx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
		release, admitErr := dc.Admit(method, nil)
		if admitErr != nil {
			return nil, admitErr
		}
		defer release()
		ctx, cancel := context.WithTimeout(requestCtx, 20*time.Second)
		defer cancel()
		if method == "decision/respond" {
			values, _ := params.(map[string]any)
			decisionID, _ := values["decisionID"].(string)
			result, _ := values["result"].(json.RawMessage)
			if err := decisions.Answer(ctx, decisionID, result); err != nil {
				return nil, err
			}
			dc.NotifyChange()
			return json.RawMessage(`{"delivered":true}`), nil
		}
		if method == "session/agent" {
			values, _ := params.(map[string]any)
			target, _ := values["id"].(string)
			if decisions.HasPending(target) {
				return nil, errors.New("cannot change mode while a decision is pending")
			}
		}
		if method == "session/permissions" {
			values, _ := params.(map[string]any)
			target, _ := values["id"].(string)
			if decisions.HasPending(target) {
				return nil, errors.New("cannot change permissions while a turn or decision is active")
			}
		}
		raw, err := openCodeTurnCall(ctx, client, synth, method, params, emit)
		if err == nil && method == "client/attached" {
			values, _ := params.(map[string]any)
			if attached, _ := values["attached"].(bool); attached {
				decisions.Replay(true)
			}
		}
		return raw, err
	}
	projStore, err := projects.Open(os.Getenv("MODEX_AGENT_STATE_DIR"))
	if err != nil {
		return err
	}
	pm := projects.NewManager(projStore, newOpenCodeClientProjectProvider(client))
	isActive := func(id string) bool {
		if synth != nil {
			if _, active := synth.ActiveTurn(id); active || synth.IsStarting(id) {
				return true
			}
		}
		if decisions != nil && decisions.HasPending(id) {
			return true
		}
		return false
	}
	listPage := func(ctx context.Context, cursor string) (map[string]any, error) {
		return client.ListAllSessionsPage(ctx, 100, cursor)
	}
	baseIntercept := newOpenCodeProjectInterceptorWithActivity(pm, cwd, call, isActive, client.DeleteSession, listPage)
	storageStateDir := resolveSupervisorStateDirForStorage(os.Getenv("MODEX_AGENT_STATE_DIR"))
	storageGate := newStorageGate()
	upgradeGate := newUpgradeGate()
	doctorGate := newDoctorGate()
	gitSvc, _ := gitpanel.NewService()
	ptyBroker := ptybroker.New(func(method string, payload any) {
		writer.Emit(method, mustJSON(payload))
	})
	defer ptyBroker.CloseAll()
	var wtMgr *worktree.Manager
	if agentStateDir := strings.TrimSpace(os.Getenv("MODEX_AGENT_STATE_DIR")); agentStateDir != "" {
		wtMgr, _ = worktree.Open(agentStateDir)
	}
	wtDeps := worktreeHandlerDeps{
		mgr:              wtMgr,
		defaultWorkspace: cwd,
		ptyBroker:        ptyBroker,
		opencodeBusy: func() bool {
			return synth.HasActiveWork() || decisions.HasAnyPending()
		},
	}
	intercept := func(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
		if cmd.ID == supervisor.DrainCommandID && cmd.Method == "supervisor/drain" {
			snap, err := handleDrainControlCommand(dc, cmd.Params)
			return snap, true, err
		}
		if cmd.Method == "storage/status" || cmd.Method == "storage/cleanup" {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, true, admitErr
			}
			defer release()
			res, err := handleStorageCommand(ctx, storageStateDir, nil, nil, storageGate, cmd)
			return res, true, err
		}
		if cmd.Method == "host/update/check" || cmd.Method == "host/update/apply" {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, true, admitErr
			}
			defer release()
			res, err := handleHostUpdateCommand(ctx, storageStateDir, upgradeGate, cmd, hostUpdateDeps{})
			return res, true, err
		}
		if cmd.Method == "host/doctor" {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, true, admitErr
			}
			defer release()
			res, err := handleHostDoctorCommand(ctx, hostDoctorConfig{
				StateDir:    storageStateDir,
				Workspace:   cwd,
				OpenCodeBin: opencodeBin,
			}, doctorGate, cmd, hostDoctorDeps{})
			return res, true, err
		}
		if bridge.IsExtensionsMethod(cmd.Method) {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, true, admitErr
			}
			defer release()
			res, err := handleExtensionsCommand(cwd, cmd, extensionsDeps{})
			return res, true, err
		}
		if bridge.IsSnippetsMethod(cmd.Method) {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, true, admitErr
			}
			defer release()
			res, err := handleSnippetsCommand(cmd, snippetsDeps{})
			return res, true, err
		}
		if bridge.IsTermMethod(cmd.Method) {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, true, admitErr
			}
			defer release()
			res, err := handleTermCommand(cwd, ptyBroker, cmd)
			return res, true, err
		}
		if bridge.IsWorktreeMethod(cmd.Method) {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, true, admitErr
			}
			defer release()
			res, err := handleWorktreeCommand(ctx, wtDeps, cmd, emit)
			return res, true, err
		}
		if bridge.IsGitMethod(cmd.Method) {
			release, admitErr := dc.Admit(cmd.Method, cmd.Params)
			if admitErr != nil {
				return nil, true, admitErr
			}
			defer release()
			res, err := handleGitCommandWithDeps(ctx, gitHandlerDeps{
				gitSvc: gitSvc,
				opencodeBusy: func(id string) bool {
					return isActive(id) || synth.HasActiveWork() || decisions.HasAnyPending()
				},
			}, cmd)
			return res, true, err
		}
		return baseIntercept(ctx, cmd, emit)
	}
	if onReady != nil {
		if err := onReady(); err != nil {
			return err
		}
	}
	return opencode.ServeEventsWithInterceptor(ctx, in, cwd, call, writer, synth, intercept)
}

func openCodeTurnCall(ctx context.Context, client *opencode.Client, synth *opencode.Synthesizer, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
	values, _ := params.(map[string]any)
	sessionID, _ := values["sessionID"].(string)
	if method == "turn/start" {
		done := synth.BeginStart(sessionID)
		defer done()
	}
	if method == "turn/steer" {
		expected, _ := values["turnID"].(string)
		dir, _ := values["directory"].(string)
		return opencode.SteerTurn(ctx, client, synth, sessionID, expected, dir, params, emit)
	}
	if method == "turn/interrupt" {
		expected, _ := values["turnID"].(string)
		return opencode.InterruptTurn(ctx, client, synth, sessionID, expected, params, emit)
	}
	raw, err := client.Call(ctx, method, params, emit)
	if err != nil {
		return nil, err
	}
	if method == "turn/start" {
		var result struct {
			AnchorBeforeID string `json:"anchorBeforeId"`
			Turn           struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"turn"`
		}
		if json.Unmarshal(raw, &result) == nil && result.Turn.ID != "" && result.Turn.Status != "completed" {
			dir, _ := values["directory"].(string)
			synth.StartTurnWithAnchor(sessionID, result.Turn.ID, dir, result.AnchorBeforeID)
		}
	}
	return raw, nil
}
