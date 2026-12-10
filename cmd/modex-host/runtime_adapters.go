package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/claude"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/runtime"
)

// codexAdapter adapts the Codex app-server bridge to the uniform runtime.Adapter SPI.
type codexAdapter struct {
	cwd             string
	call            bridge.EventCaller
	beforeTurnStart execution.TurnHooks
	readinessFn     func(context.Context, string) map[string]any
}

func newCodexAdapter(cwd string, call bridge.EventCaller) *codexAdapter {
	return &codexAdapter{cwd: cwd, call: call}
}

func newCodexAdapterWithHooks(cwd string, call bridge.EventCaller, hooks execution.TurnHooks) *codexAdapter {
	return &codexAdapter{cwd: cwd, call: call, beforeTurnStart: hooks}
}

func (a *codexAdapter) Descriptor() runtime.Descriptor {
	entry, _ := runtimeCatalogEntryByID("codex")
	return runtime.Descriptor{
		ID:                   entry.ID,
		Label:                entry.Label,
		Capabilities:         append([]string(nil), entry.Capabilities...),
		SupportsArchivedList: entry.SupportsArchivedList,
		AttachOrder:          entry.AttachOrder,
	}
}

func (a *codexAdapter) SupportsGoals() bool { return true }

func (a *codexAdapter) Readiness(ctx context.Context, workspace string) map[string]any {
	if a.readinessFn != nil {
		if entry := a.readinessFn(ctx, workspace); entry != nil {
			entry["capabilities"] = runtimeCapabilitiesForID("codex")
			return entry
		}
	}
	return map[string]any{
		"id":           "codex",
		"label":        "Codex",
		"ready":        true,
		"capabilities": runtimeCapabilitiesForID("codex"),
	}
}

func (a *codexAdapter) Warmup()                        {}
func (a *codexAdapter) Close()                         {}
func (a *codexAdapter) MatchesThread(id string) bool   { return id != "" }
func (a *codexAdapter) IsSubagentThread(string) bool   { return false }
func (a *codexAdapter) MatchesDecision(id string) bool { return id != "" }

func (a *codexAdapter) PrepareDiscovery(map[string]json.RawMessage, string) (string, func(context.Context, bool) (any, error)) {
	return "", nil
}

func (a *codexAdapter) ListThreads(ctx context.Context, params map[string]json.RawMessage, cwd string, emit func(string, json.RawMessage)) (any, error) {
	cleaned := cloneRawParams(params)
	delete(cleaned, "agent")
	encoded, _ := json.Marshal(cleaned)
	value, err := bridge.HandleEvents(ctx, cwd, bridge.Command{Method: "threads/list", Params: encoded}, a.call, emit)
	if err != nil {
		return nil, err
	}
	var page struct {
		Data []map[string]any `json:"data"`
		Next any              `json:"next_cursor"`
	}
	if err := json.Unmarshal(mustJSON(value), &page); err != nil {
		return nil, err
	}
	for _, thread := range page.Data {
		thread["agent"] = "codex"
	}
	return page, nil
}

func (a *codexAdapter) ListModels(ctx context.Context, _ string, params map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, error) {
	cleaned := cloneRawParams(params)
	if _, err := validatedOptionalWorkspace(cleaned); err != nil {
		return nil, err
	}
	delete(cleaned, "workspace")
	delete(cleaned, "agent")
	encoded, _ := json.Marshal(cleaned)
	return bridge.HandleEvents(ctx, a.cwd, bridge.Command{Method: "models/list", Params: encoded}, a.call, emit)
}

func (a *codexAdapter) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	explicitCodexStart := false
	if cmd.Method == "threads/start" {
		var p map[string]json.RawMessage
		if len(cmd.Params) > 0 && json.Unmarshal(cmd.Params, &p) == nil {
			var agent string
			if raw, ok := p["agent"]; ok && json.Unmarshal(raw, &agent) == nil && agent == "codex" {
				explicitCodexStart = true
				delete(p, "agent")
				cmd.Params, _ = json.Marshal(p)
			}
		}
	}
	value, err := bridge.HandleEventsWithHooks(ctx, a.cwd, cmd, a.call, emit, a.beforeTurnStart)
	if err != nil {
		return nil, true, err
	}
	if explicitCodexStart {
		var result map[string]any
		if json.Unmarshal(mustJSON(value), &result) != nil {
			return nil, true, errors.New("invalid thread response")
		}
		thread, ok := result["thread"].(map[string]any)
		if !ok {
			return nil, true, errors.New("invalid thread response")
		}
		thread["agent"] = "codex"
		return result, true, nil
	}
	return value, true, nil
}

// antigravityAdapter wraps an Antigravity agentChatRouter behind runtime.Adapter.
type antigravityAdapter struct {
	cwd    string
	router agentChatRouter
}

func newAntigravityAdapter(cwd string, router agentChatRouter) *antigravityAdapter {
	return &antigravityAdapter{cwd: cwd, router: router}
}

func (a *antigravityAdapter) Descriptor() runtime.Descriptor {
	entry, _ := runtimeCatalogEntryByID("antigravity")
	return runtime.Descriptor{
		ID:                   entry.ID,
		Label:                entry.Label,
		Capabilities:         append([]string(nil), entry.Capabilities...),
		DiscoveryWarning:     entry.DiscoveryWarning,
		SubagentPrefix:       entry.SubagentPrefix,
		SupportsArchivedList: entry.SupportsArchivedList,
		AttachOrder:          entry.AttachOrder,
	}
}

func (a *antigravityAdapter) Readiness(ctx context.Context, workspace string) map[string]any {
	probe, ok := a.router.(interface {
		Readiness(context.Context, string) map[string]any
	})
	if !ok {
		return nil
	}
	return probe.Readiness(ctx, workspace)
}

func (a *antigravityAdapter) Warmup() {
	if w, ok := a.router.(interface {
		WarmDiscovery()
		WarmReadiness()
	}); ok {
		w.WarmDiscovery()
		w.WarmReadiness()
	}
}

func (a *antigravityAdapter) Close() {
	if c, ok := a.router.(interface{ Close() }); ok {
		c.Close()
	}
}

func (a *antigravityAdapter) SupportsGoals() bool {
	return true
}

func (a *antigravityAdapter) MatchesThread(id string) bool {
	return strings.HasPrefix(id, "agy:") || strings.HasPrefix(id, "agy-sub:")
}

func (a *antigravityAdapter) IsSubagentThread(id string) bool {
	return strings.HasPrefix(id, "agy-sub:")
}

func (a *antigravityAdapter) MatchesDecision(id string) bool {
	return strings.HasPrefix(id, "agy:")
}

func (a *antigravityAdapter) PrepareDiscovery(params map[string]json.RawMessage, cwd string) (string, func(context.Context, bool) (any, error)) {
	prep, ok := a.router.(interface {
		PrepareThreadDiscovery() func(context.Context, string, bool) error
	})
	if !ok {
		return "", nil
	}
	discover := prep.PrepareThreadDiscovery()
	return "antigravity", func(ctx context.Context, available bool) (any, error) {
		return agentChatPageWithWarning(ctx, params, cwd, a.router, discover, available, antigravityDiscoveryUnavailable)
	}
}

func (a *antigravityAdapter) ListThreads(ctx context.Context, params map[string]json.RawMessage, cwd string, _ func(string, json.RawMessage)) (any, error) {
	var discover findAgentThreads
	if discoverer, ok := a.router.(agentThreadDiscoverer); ok {
		discover = discoverer.DiscoverThreads
	}
	return agentChatPageWithWarning(ctx, params, cwd, a.router, discover, true, antigravityDiscoveryUnavailable)
}

func (a *antigravityAdapter) ListModels(ctx context.Context, workspace string, params map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, error) {
	cleaned := cloneRawParams(params)
	modelsWS, err := validatedOptionalWorkspace(cleaned)
	if err != nil {
		return nil, err
	}
	if modelsWS == "" {
		modelsWS = workspace
	}
	if modelsWS == "" {
		modelsWS = a.cwd
	}
	delete(cleaned, "workspace")
	delete(cleaned, "agent")
	if lister, ok := a.router.(agentModelLister); ok {
		for k := range cleaned {
			if k != "limit" && k != "cursor" {
				return nil, errors.New("unknown parameter")
			}
		}
		return lister.Models(ctx, modelsWS)
	}
	encoded, _ := json.Marshal(cleaned)
	return bridge.HandleEvents(ctx, a.cwd, bridge.Command{Method: "models/list", Params: encoded}, func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error) {
		return json.RawMessage(`{"data":[]}`), nil
	}, emit)
}

func (a *antigravityAdapter) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	return a.router.Handle(ctx, cmd, emit)
}

func (a *antigravityAdapter) NativeCLI(ctx context.Context, workspace, threadID string) (map[string]string, error) {
	native, ok := a.router.(interface {
		NativeCLI(context.Context, string, string) (map[string]string, error)
	})
	if !ok {
		return nil, errors.New("native terminal runtime is unavailable")
	}
	return native.NativeCLI(ctx, workspace, threadID)
}

func (a *antigravityAdapter) ReleaseNativeCLI(workspace, threadID string) {
	if native, ok := a.router.(interface{ ReleaseNativeCLI(string, string) }); ok {
		native.ReleaseNativeCLI(workspace, threadID)
	}
}

func (a *antigravityAdapter) ReleaseNativeCLIs() {
	if native, ok := a.router.(interface{ ReleaseNativeCLIs() }); ok {
		native.ReleaseNativeCLIs()
	}
}

func (a *antigravityAdapter) SetSSHConnection(conn string) {
	if ssh, ok := a.router.(interface{ SetSSHConnection(string) }); ok {
		ssh.SetSSHConnection(conn)
	}
}

func (a *antigravityAdapter) CachedThreads() []map[string]any {
	return a.router.Threads()
}

func (a *antigravityAdapter) IsThreadBusy(id string) bool {
	if checker, ok := a.router.(interface{ IsThreadBusy(string) bool }); ok {
		return checker.IsThreadBusy(id)
	}
	return false
}

// opencodeAdapter wraps *opencode.Router behind runtime.Adapter.
type opencodeAdapter struct {
	router *opencode.Router
}

func newOpenCodeAdapter(router *opencode.Router) *opencodeAdapter {
	return &opencodeAdapter{router: router}
}

func (a *opencodeAdapter) Descriptor() runtime.Descriptor {
	entry, _ := runtimeCatalogEntryByID("opencode")
	return runtime.Descriptor{
		ID:                   entry.ID,
		Label:                entry.Label,
		Capabilities:         append([]string(nil), entry.Capabilities...),
		DiscoveryWarning:     entry.DiscoveryWarning,
		SubagentPrefix:       entry.SubagentPrefix,
		SupportsArchivedList: entry.SupportsArchivedList,
		AttachOrder:          entry.AttachOrder,
	}
}

func (a *opencodeAdapter) Readiness(ctx context.Context, workspace string) map[string]any {
	return a.router.Readiness(ctx, workspace)
}

func (a *opencodeAdapter) Warmup() {
	a.router.WarmDiscovery()
	a.router.WarmReadiness()
}

func (a *opencodeAdapter) Close() {
	a.router.Close()
}

func (a *opencodeAdapter) SupportsGoals() bool {
	return true
}

func (a *opencodeAdapter) MatchesThread(id string) bool {
	return strings.HasPrefix(id, "oc:") || strings.HasPrefix(id, "oc-sub:")
}

func (a *opencodeAdapter) IsSubagentThread(id string) bool {
	return strings.HasPrefix(id, "oc-sub:")
}

func (a *opencodeAdapter) MatchesDecision(id string) bool {
	return strings.HasPrefix(id, "oc:")
}

func (a *opencodeAdapter) PrepareDiscovery(params map[string]json.RawMessage, cwd string) (string, func(context.Context, bool) (any, error)) {
	discover := a.router.PrepareThreadDiscovery()
	return "opencode", func(ctx context.Context, available bool) (any, error) {
		return agentChatPageWithWarning(ctx, params, cwd, a.router, discover, available, opencodeDiscoveryUnavailable)
	}
}

func (a *opencodeAdapter) ListThreads(ctx context.Context, params map[string]json.RawMessage, cwd string, _ func(string, json.RawMessage)) (any, error) {
	return agentChatPageWithWarning(ctx, params, cwd, a.router, a.router.DiscoverThreads, true, opencodeDiscoveryUnavailable)
}

func (a *opencodeAdapter) ListModels(ctx context.Context, _ string, params map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, error) {
	encoded, _ := json.Marshal(params)
	value, _, err := a.router.Handle(ctx, bridge.Command{Method: "models/list", Params: encoded}, emit)
	return value, err
}

func (a *opencodeAdapter) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	return a.router.Handle(ctx, cmd, emit)
}

func (a *opencodeAdapter) NativeCLI(ctx context.Context, workspace, threadID string) (map[string]string, error) {
	return a.router.NativeCLI(ctx, workspace, threadID)
}

func (a *opencodeAdapter) ReleaseNativeCLI(_ string, threadID string) {
	a.router.ReleaseNativeCLI(threadID)
}

func (a *opencodeAdapter) ReleaseNativeCLIs() {
	a.router.ReleaseNativeCLIs()
}

func (a *opencodeAdapter) IsThreadBusy(id string) bool {
	if a == nil || a.router == nil {
		return false
	}
	return a.router.IsThreadBusy(id)
}

// claudeAdapter wraps *claude.Router behind runtime.Adapter.
type claudeAdapter struct {
	cwd    string
	router *claude.Router
}

func newClaudeAdapter(cwd string, router *claude.Router) *claudeAdapter {
	return &claudeAdapter{cwd: cwd, router: router}
}

func (a *claudeAdapter) Descriptor() runtime.Descriptor {
	entry, _ := runtimeCatalogEntryByID("claude")
	return runtime.Descriptor{
		ID:                   entry.ID,
		Label:                entry.Label,
		Capabilities:         append([]string(nil), entry.Capabilities...),
		DiscoveryWarning:     entry.DiscoveryWarning,
		SubagentPrefix:       entry.SubagentPrefix,
		SupportsArchivedList: entry.SupportsArchivedList,
		AttachOrder:          entry.AttachOrder,
	}
}

func (a *claudeAdapter) Readiness(ctx context.Context, workspace string) map[string]any {
	res := a.router.Readiness(ctx, workspace)
	if res != nil {
		res["capabilities"] = runtimeCapabilitiesForID("claude")
	}
	return res
}

func (a *claudeAdapter) Warmup() {
	a.router.WarmDiscovery()
	a.router.WarmReadiness()
}

func (a *claudeAdapter) Close() {
	a.router.Close()
}

func (a *claudeAdapter) SupportsGoals() bool {
	return true
}

func (a *claudeAdapter) MatchesThread(id string) bool {
	return strings.HasPrefix(id, "cc:") || strings.HasPrefix(id, "cc-sub:")
}

func (a *claudeAdapter) IsSubagentThread(id string) bool {
	return strings.HasPrefix(id, "cc-sub:")
}

func (a *claudeAdapter) MatchesDecision(id string) bool {
	return strings.HasPrefix(id, "cc:")
}

func (a *claudeAdapter) PrepareDiscovery(params map[string]json.RawMessage, cwd string) (string, func(context.Context, bool) (any, error)) {
	discover := a.router.PrepareThreadDiscovery()
	return "claude", func(ctx context.Context, available bool) (any, error) {
		return agentChatPageWithWarning(ctx, params, cwd, a.router, discover, available, claudeDiscoveryUnavailable)
	}
}

func (a *claudeAdapter) ListThreads(ctx context.Context, params map[string]json.RawMessage, cwd string, _ func(string, json.RawMessage)) (any, error) {
	return agentChatPageWithWarning(ctx, params, cwd, a.router, a.router.DiscoverThreads, true, claudeDiscoveryUnavailable)
}

func (a *claudeAdapter) ListModels(ctx context.Context, workspace string, params map[string]json.RawMessage, _ func(string, json.RawMessage)) (any, error) {
	cleaned := cloneRawParams(params)
	modelsWS, err := validatedOptionalWorkspace(cleaned)
	if err != nil {
		return nil, err
	}
	if modelsWS == "" {
		modelsWS = workspace
	}
	if modelsWS == "" {
		modelsWS = a.cwd
	}
	delete(cleaned, "workspace")
	delete(cleaned, "agent")
	for k := range cleaned {
		if k != "limit" && k != "cursor" {
			return nil, errors.New("unknown parameter")
		}
	}
	return a.router.Models(ctx, modelsWS)
}

func (a *claudeAdapter) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	return a.router.Handle(ctx, cmd, emit)
}

func (a *claudeAdapter) NativeCLI(ctx context.Context, workspace, threadID string) (map[string]string, error) {
	return a.router.NativeCLI(ctx, workspace, threadID)
}

func (a *claudeAdapter) ReleaseNativeCLI(workspace, threadID string) {
	a.router.ReleaseNativeCLI(workspace, threadID)
}

func (a *claudeAdapter) ReleaseNativeCLIs() {
	a.router.ReleaseNativeCLIs()
}

func (a *claudeAdapter) SetSSHConnection(conn string) {
	a.router.SetSSHConnection(conn)
}

func (a *claudeAdapter) IsThreadBusy(id string) bool {
	if a == nil || a.router == nil {
		return false
	}
	return a.router.IsThreadBusy(id)
}

func cloneRawParams(params map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(params))
	for k, v := range params {
		out[k] = v
	}
	return out
}

func validatedOptionalWorkspace(p map[string]json.RawMessage) (string, error) {
	raw, ok := p["workspace"]
	if !ok {
		return "", nil
	}
	var workspace string
	if json.Unmarshal(raw, &workspace) != nil || !filepath.IsAbs(workspace) || strings.ContainsAny(workspace, "\r\n\x00") || len(workspace) > 32768 {
		return "", errors.New("invalid workspace")
	}
	info, err := os.Stat(workspace)
	if err != nil || !info.IsDir() {
		return "", errors.New("workspace is unavailable")
	}
	return workspace, nil
}
