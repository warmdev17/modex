package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/warmdev/modex/internal/acp"
)

const modelOption = "model"
const thinkingOption = "thought_level"
const modeOption = "mode"

func offeredMode(native []acp.Option, value string) (acp.Option, bool) {
	for _, option := range native {
		if option.ID == modeOption && slices.ContainsFunc(option.Values, func(v acp.OptionValue) bool { return v.Value == value }) {
			return option, true
		}
	}
	return acp.Option{}, false
}

func (r *Router) requireModeRecoveryLocked(c *chat) error {
	if c.ModeRestoreRequired && !c.optionsDirty {
		return nil
	}
	c.ModeRestoreRequired = true
	c.optionsDirty = true
	return r.saveLocked()
}

func (r *Router) saveConfirmedModeLocked(c *chat, value string) error {
	previous := c.Mode
	c.Mode, c.ModeRestoreRequired = value, false
	c.optionsDirty = true
	if err := r.saveLocked(); err != nil {
		c.Mode, c.ModeRestoreRequired = previous, true
		return err
	}
	return nil
}

func (r *Router) restoreMode(ctx context.Context, c *chat, client *acp.Client, value string) error {
	option, offered := offeredMode(client.Options(c.Native), value)
	if offered && option.CurrentValue == value {
		return nil
	}
	r.mu.Lock()
	err := r.requireModeRecoveryLocked(c)
	r.mu.Unlock()
	if err != nil || !offered {
		return err
	}
	if err := client.SetOption(ctx, c.Native, modeOption, value); err == nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if option, _ := offeredMode(client.Options(c.Native), value); option.CurrentValue == value {
			return r.saveConfirmedModeLocked(c, value)
		}
		return nil
	}
	if !client.SessionLoaded(c.Native) {
		r.mu.Lock()
		c.resetReplayLocked()
		r.mu.Unlock()
		if err := client.Load(ctx, c.Native); err != nil {
			r.retire(c.Workspace, client)
			return err
		}
	}
	return nil
}

func restoreOptions(ctx context.Context, client *acp.Client, saved record) error {
	for _, choice := range []struct{ id, value string }{
		{modelOption, saved.Model}, {thinkingOption, saved.Thinking},
	} {
		if choice.value == "" {
			continue
		}
		for _, option := range client.Options(saved.Native) {
			if option.ID != choice.id || option.CurrentValue == choice.value {
				continue
			}
			target := ""
			if slices.ContainsFunc(option.Values, func(v acp.OptionValue) bool { return v.Value == choice.value }) {
				target = choice.value
			} else if choice.id == modelOption && isOrchestratorModel(choice.value) {
				target = resolveNativeOrchestratorID(option.Values, "", choice.value)
			}
			if target != "" && option.CurrentValue != target {
				if err := client.SetOption(ctx, saved.Native, choice.id, target); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (r *Router) handleOptions(ctx context.Context, c *chat, method string, params map[string]json.RawMessage) (any, bool, error) {
	set := method == "threads/options/set"
	for key := range params {
		if key != "thread_id" && key != "workspace" && (!set || (key != "id" && key != "value")) {
			return nil, true, errors.New("unknown Antigravity option parameter")
		}
	}
	var id, value string
	if set && (json.Unmarshal(params["id"], &id) != nil ||
		(id != modelOption && id != thinkingOption && id != modeOption && !isOrchestratorRoleOption(id)) ||
		json.Unmarshal(params["value"], &value) != nil || !valid(value)) {
		return nil, true, errors.New("invalid Antigravity option")
	}
	if set && isOrchestratorRoleOption(id) {
		return r.handleOrchestratorRoleSet(ctx, c, id, value)
	}
	client, err := r.load(ctx, c)
	if err != nil {
		return nil, true, err
	}
	if set {
		var orchCfg agyOrchestratorConfig
		if id == modelOption && isOrchestratorModel(value) {
			orchCfg = r.refreshOrchestratorConfig()
		}
		setValue := value
		skipSetOption := false
		r.mu.Lock()
		before := client.Options(c.Native)
		if c.usageModel == "" {
			for _, option := range before {
				if option.ID == modelOption {
					c.usageModel = option.CurrentValue
				}
			}
		}
		if (c.active != "" && id == modeOption) || c.setting || c.nativeTerminal || c.optionsDirty || !c.loaded || (c.ModeRestoreRequired && id != modeOption) {
			r.mu.Unlock()
			return nil, true, errors.New("Antigravity session is unavailable for changing options")
		}
		if id == modelOption && isOrchestratorModel(value) {
			var offered []acp.OptionValue
			var currentNative string
			for _, option := range before {
				if option.ID == modelOption {
					offered = option.Values
					currentNative = option.CurrentValue
					break
				}
			}
			target := resolveNativeOrchestratorID(offered, orchCfg.Planner, currentNative)
			if target == "" {
				r.mu.Unlock()
				return nil, true, errors.New("Antigravity configuration option is unavailable")
			}
			setValue = target
			skipSetOption = currentNative == target
		}
		if id == modeOption {
			if _, offered := offeredMode(before, value); !offered {
				r.mu.Unlock()
				return nil, true, errors.New("Antigravity configuration option is unavailable")
			}
			if err := r.requireModeRecoveryLocked(c); err != nil {
				r.mu.Unlock()
				return nil, true, err
			}
		}
		c.setting = true
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			c.setting = false
			r.mu.Unlock()
		}()
		if !skipSetOption {
			if err := client.SetOption(ctx, c.Native, id, setValue); err != nil {
				if !client.SessionLoaded(c.Native) {
					r.mu.Lock()
					c.loaded = false
					r.clearUsageLocked(c)
					c.usageModel = ""
					r.mu.Unlock()
				}
				return nil, true, err
			}
		}
	}
	r.mu.Lock()
	native := client.Options(c.Native)
	activeModel := r.resolvedModelLocked(c)
	for _, option := range native {
		if option.ID == modelOption && option.CurrentValue != "" {
			activeModel = option.CurrentValue
		}
	}
	ws := c.Workspace
	r.mu.Unlock()

	if isOrchestratorModel(activeModel) {
		r.ensureOrchestratorCatalog(ctx, ws, activeModel)
	}

	r.mu.Lock()
	native = client.Options(c.Native)
	updatedModel := ""
	if set {
		if id == modeOption {
			if option, _ := offeredMode(native, value); option.CurrentValue != value {
				r.mu.Unlock()
				return nil, true, errors.New("Antigravity mode changed before confirmation; refresh the session")
			}
		}
		for _, option := range native {
			if option.ID == modelOption && c.usageModel != "" && c.usageModel != option.CurrentValue {
				r.clearUsageLocked(c)
			}
			if option.ID == modelOption {
				c.usageModel = option.CurrentValue
				updatedModel = option.CurrentValue
			}
			switch option.ID {
			case modelOption:
				c.Model = option.CurrentValue
			case thinkingOption:
				c.Thinking = option.CurrentValue
			}
		}
		if id == modeOption {
			err = r.saveConfirmedModeLocked(c, value)
		} else {
			c.optionsDirty = true
			err = r.saveLocked()
		}
		if err != nil {
			r.mu.Unlock()
			return nil, true, err
		}
	}
	snapshot := r.sessionOptionSnapshotLocked(c, native)
	if set {
		emitEvent(c.emit, "thread/options/updated", snapshot)
	}
	r.mu.Unlock()
	if updatedModel != "" {
		r.setActiveQuotaModel(updatedModel)
	}
	return snapshot, true, nil
}

func (r *Router) workspaceIdleExceptLocked(ws string, self *chat) bool {
	for _, ch := range r.chats {
		if ch.Workspace == ws && (ch.active != "" || ch.loading || (ch != self && ch.setting)) {
			return false
		}
	}
	for _, p := range r.pending {
		if ch := r.chats[p.thread]; ch != nil && ch.Workspace == ws {
			return false
		}
		if p.client != nil && r.clients[ws] == p.client {
			return false
		}
	}
	return true
}

func (r *Router) handleOrchestratorRoleSet(ctx context.Context, c *chat, id, value string) (any, bool, error) {
	client, err := r.load(ctx, c)
	if err != nil {
		return nil, true, err
	}
	r.mu.Lock()
	ws := c.Workspace
	activeModel := r.resolvedModelLocked(c)
	r.mu.Unlock()
	if !isOrchestratorModel(activeModel) {
		return nil, true, errors.New("Antigravity configuration option is unavailable")
	}
	models, cfg := r.ensureOrchestratorCatalog(ctx, ws, activeModel)
	roleOpts := buildOrchestratorOptions(models, activeModel, cfg)
	cleanVal := cleanSettingsString(value)
	offered := false
	for _, opt := range roleOpts {
		if opt.ID != id {
			continue
		}
		for _, v := range opt.Values {
			if v.Value == cleanVal {
				offered = true
				break
			}
		}
	}
	if !offered {
		return nil, true, errors.New("Antigravity configuration option is unavailable")
	}

	r.mu.Lock()
	if c.active != "" || c.setting || c.nativeTerminal || c.optionsDirty || !c.loaded || c.ModeRestoreRequired {
		r.mu.Unlock()
		return nil, true, errors.New("Antigravity session is unavailable for changing options")
	}
	currentActive := r.resolvedModelLocked(c)
	if !isOrchestratorModel(currentActive) {
		r.mu.Unlock()
		return nil, true, errors.New("Antigravity configuration option is unavailable")
	}
	c.setting = true
	native := client.Options(c.Native)
	var curNativeModel, targetNativeModel string
	if id == orchestratorPlannerOption {
		for _, opt := range native {
			if opt.ID == modelOption {
				curNativeModel = opt.CurrentValue
				targetNativeModel = resolveNativeOrchestratorID(opt.Values, cleanVal, currentActive)
				break
			}
		}
	}
	r.mu.Unlock()

	path := r.effectiveSettingsPath()
	r.settingsMu.Lock()
	writeErr := writeOrchestratorConfigFile(path, id, cleanVal)
	var updatedCfg agyOrchestratorConfig
	if writeErr == nil {
		updatedCfg = readOrchestratorConfigFile(path)
	}
	if writeErr != nil {
		r.mu.Lock()
		c.setting = false
		r.mu.Unlock()
		r.settingsMu.Unlock()
		return nil, true, writeErr
	}

	r.mu.Lock()
	r.cachedOrchCfg = updatedCfg
	if id == orchestratorPlannerOption && targetNativeModel != "" && c.Model != targetNativeModel {
		c.Model = targetNativeModel
		c.usageModel = targetNativeModel
		c.optionsDirty = true
		_ = r.saveLocked()
	}
	canRecycle := r.workspaceIdleExceptLocked(ws, c)
	oldClient := r.clients[ws]
	oldNative := c.Native
	var retired bool
	if canRecycle && oldClient != nil {
		retired = r.retireLocked(ws, oldClient)
	} else if oldClient != nil {
		if r.staleClients == nil {
			r.staleClients = map[*acp.Client]bool{}
		}
		r.staleClients[oldClient] = true
	}
	needsDeferredOptionSync := !retired && id == orchestratorPlannerOption && targetNativeModel != "" && curNativeModel != targetNativeModel
	if !retired && !needsDeferredOptionSync {
		c.setting = false
	}
	r.mu.Unlock()
	r.settingsMu.Unlock()

	if retired {
		closeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = oldClient.CloseSession(closeCtx, oldNative)
		cancel()
		oldClient.Close()
		r.mu.Lock()
		c.setting = false
		r.mu.Unlock()
		reloaded, loadErr := r.load(ctx, c)
		if loadErr != nil {
			return nil, true, loadErr
		}
		r.mu.Lock()
		snapshot := r.sessionOptionSnapshotLocked(c, reloaded.Options(c.Native))
		emitEvent(c.emit, "thread/options/updated", snapshot)
		r.mu.Unlock()
		return snapshot, true, nil
	}

	if needsDeferredOptionSync {
		if client.SetOption(ctx, c.Native, modelOption, targetNativeModel) == nil {
			native = client.Options(c.Native)
		}
		r.mu.Lock()
		c.setting = false
		r.mu.Unlock()
	}

	r.mu.Lock()
	snapshot := r.sessionOptionSnapshotLocked(c, native)
	emitEvent(c.emit, "thread/options/updated", snapshot)
	r.mu.Unlock()
	return snapshot, true, nil
}

func (r *Router) sessionOptionSnapshotLocked(c *chat, native []acp.Option) map[string]any {
	return optionSnapshotWithOrchestrator(c.ID, native, c.ModeRestoreRequired, r.lastModels, r.cachedOrchCfg)
}

func optionSnapshot(id string, native []acp.Option, recovery bool) map[string]any {
	return optionSnapshotWithOrchestrator(id, native, recovery, nil, agyOrchestratorConfig{})
}

func optionSnapshotWithOrchestrator(id string, native []acp.Option, recovery bool, models []modelEntry, orchCfg agyOrchestratorConfig) map[string]any {
	payload := make([]map[string]any, 0, len(native)+2)
	activeModel := ""
	for _, option := range native {
		if option.ID == modelOption && option.CurrentValue != "" {
			activeModel = option.CurrentValue
		}
	}
	combined := make([]acp.Option, 0, len(native)+2)
	for _, option := range native {
		switch option.ID {
		case modelOption:
			combined = append(combined, collapseOrchestratorModelOption(option))
		case thinkingOption, modeOption:
			combined = append(combined, option)
		}
	}
	combined = append(combined, buildOrchestratorOptions(models, activeModel, orchCfg)...)
	for _, option := range combined {
		values := make([]map[string]string, 0, len(option.Values))
		for _, value := range option.Values {
			item := map[string]string{"value": value.Value, "name": value.Name, "group": value.Group}
			if value.Description != "" {
				item["description"] = value.Description
			}
			values = append(values, item)
		}
		payload = append(payload, map[string]any{"id": option.ID, "name": option.Name, "currentValue": option.CurrentValue, "options": values})
	}
	return map[string]any{"thread_id": id, "options": payload, "mode_restore_required": recovery}
}
