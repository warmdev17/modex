package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/warmdev/modex/internal/accounts"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/execution"
)

func serveHostWithSocket(cwd string, b backendSpec, socket string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serveHostWithIO(ctx, cwd, b, socket, os.Stdin, os.Stdout, nil, nil)
}

func serveHostWithIO(
	ctx context.Context,
	cwd string,
	b backendSpec,
	socket string,
	in io.Reader,
	out io.Writer,
	dynamicExcludedPorts func() []int,
	onReady func() error,
) error {
	if b.kind == "opencode" {
		return serveOpenCodeHostWithIO(ctx, cwd, b, in, out, onReady)
	}
	stateDir := os.Getenv("MODEX_AGENT_STATE_DIR")
	initialHome := b.home
	if initialHome == "" && socket != "" && stateDir != "" {
		if dir, ok := savedActiveProfileDir(stateDir, "codex"); ok {
			initialHome = dir
		}
	}
	absHome := ""
	if initialHome != "" {
		absolute, err := filepath.Abs(initialHome)
		if err != nil {
			return err
		}
		absHome = absolute
	}
	env := accounts.EnvWithProfile(os.Environ(), "CODEX_HOME", absHome)
	initialIdentity, hasCodex := resolveBinaryIdentity(b.codex)
	isDefaultCodex := strings.TrimSpace(b.codex) == "" || strings.TrimSpace(b.codex) == "codex"
	var p *bridge.Process
	var err error
	if socket != "" {
		if !isDefaultCodex || hasCodex {
			p, err = bridge.StartProcess(ctx, b.codex, []string{"app-server", "--listen", "stdio://"}, cwd, env)
			if err != nil {
				if !isDefaultCodex {
					return err
				}
				p = nil
			}
		}
		if p != nil {
			p.SetListCacheTTL(60 * time.Second)
		}
		if err := checkPrivatePath(filepath.Dir(socket), true); err != nil {
			if p != nil {
				p.Close()
			}
			return err
		}
		coord := execution.NewCoordinator()
		backend, err := newSharedBackendWithCoordinator(ctx, p, nil, coord)
		if err != nil {
			if p != nil {
				p.Close()
			}
			if !isDefaultCodex {
				return err
			}
			p = nil
			backend, err = newSharedBackendWithCoordinator(ctx, nil, nil, coord)
			if err != nil {
				return err
			}
		}
		backend.codexBin = b.codex
		backend.codexIdentity = initialIdentity
		backend.cwd = cwd
		backend.home = absHome
		backend.SetIdleTTL(15 * time.Minute)
		defer backend.Close()
		closeGateway, err := backend.listen(socket)
		if err != nil {
			return err
		}
		defer closeGateway()
		if p != nil {
			p.WarmListCache(ctx)
		}
		if onReady != nil {
			if err := onReady(); err != nil {
				return err
			}
		}
		return serveAgentChatsWithHostOptions(ctx, in, out, cwd, b.agy, b.opencode, b.claude, backend.call, true, coord, backend.HasPendingDecision, &hostRuntimeOptions{
			CodexBinary:          b.codex,
			DefaultCodexHome:     b.home,
			ProbeCodexReadiness:  true,
			SwitchCodexHome:      backend.SwitchHome,
			CodexHasPendingAll:   backend.HasAnyPendingDecision,
			OnDrainGateReady:     backend.SetDrainGate,
			DynamicExcludedPorts: dynamicExcludedPorts,
		})
	}
	p, err = bridge.StartProcess(ctx, b.codex, []string{"app-server", "--listen", "stdio://"}, cwd, env)
	if err != nil {
		return err
	}
	p.SetListCacheTTL(60 * time.Second)
	defer p.Close()
	if onReady != nil {
		if err := onReady(); err != nil {
			return err
		}
	}
	return serveBridge(ctx, p, in, out, cwd, absHome)
}

func serveBridge(ctx context.Context, p *bridge.Process, in io.Reader, out io.Writer, cwd, home string) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	decisions := bridge.NewDecisions(func(ctx context.Context, id, result json.RawMessage) error {
		return p.Respond(ctx, id, result)
	})

	var emitMu sync.RWMutex
	var currentEmit func(string, json.RawMessage)
	p.SetRequestHandler(func(id json.RawMessage, method string, params json.RawMessage) {
		event, err := decisions.Add(id, method, params)
		if err != nil {
			if p.Reject(id) != nil {
				stop()
			}
			return
		}
		emitMu.RLock()
		emit := currentEmit
		emitMu.RUnlock()
		if emit != nil {
			if raw, encodeErr := json.Marshal(event); encodeErr == nil {
				emit("decision/required", raw)
			}
		}
	})
	initCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	err := p.Initialize(initCtx)
	cancel()
	if err != nil {
		return err
	}
	sessions := newThreadProcesses(ctx, p, func(method string, params json.RawMessage) {
		emitMu.RLock()
		emit := currentEmit
		emitMu.RUnlock()
		if emit != nil {
			emit(method, params)
		}
	})
	defer sessions.Close()
	plans := bridge.NewPlanActions(os.Getenv("MODEX_PLAN_STATE_DIR"), sessions.Call)
	call := func(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
		if method == "modex/plan/state" {
			values, _ := params.(map[string]any)
			handled, err := plans.Handled(stringValue(values, "threadId"), stringValue(values, "turnId"), stringValue(values, "itemId"))
			return mustJSON(map[string]bool{"handled": handled}), err
		}
		if method == "modex/plan/respond" {
			values, _ := params.(map[string]any)
			raw, err := plans.Respond(ctx, values)
			if err == nil && emit != nil {
				emit("plan/resolved", raw)
			}
			return raw, err
		}
		if method == "client/takeover" {
			values, ok := params.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid takeover")
			}
			id, _ := values["threadId"].(string)
			return requestTakeover(ctx, home, id)
		}
		if method == "decision/respond" {
			p, ok := params.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid decision response")
			}
			id, ok := p["decisionId"].(string)
			result, resultOK := p["result"].(json.RawMessage)
			if !ok || !resultOK {
				return nil, fmt.Errorf("invalid decision response")
			}
			var answerErr error
			if strings.Contains(id, "/") {
				answerErr = sessions.Answer(ctx, id, result)
			} else {
				answerErr = decisions.Answer(ctx, id, result)
			}
			if err := answerErr; err != nil {
				return nil, err
			}
			return json.RawMessage(`{"delivered":true}`), nil
		}
		emitMu.Lock()
		currentEmit = emit
		emitMu.Unlock()
		requestCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		p.SetNotificationHandler(func(eventMethod string, eventParams json.RawMessage) {
			decisions.Resolve(eventMethod, eventParams)
			emit(eventMethod, eventParams)
		})
		return sessions.Call(requestCtx, method, params)
	}
	return bridge.ServeEvents(ctx, in, out, cwd, call)
}
