package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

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
			if slices.ContainsFunc(option.Values, func(v acp.OptionValue) bool { return v.Value == choice.value }) {
				if err := client.SetOption(ctx, saved.Native, choice.id, choice.value); err != nil {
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
		(id != modelOption && id != thinkingOption && id != modeOption) ||
		json.Unmarshal(params["value"], &value) != nil || !valid(value)) {
		return nil, true, errors.New("invalid Antigravity option")
	}
	client, err := r.load(ctx, c)
	if err != nil {
		return nil, true, err
	}
	if set {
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
		if err := client.SetOption(ctx, c.Native, id, value); err != nil {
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
	r.mu.Lock()
	native := client.Options(c.Native)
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
	snapshot := optionSnapshot(c.ID, native, c.ModeRestoreRequired)
	if set {
		emitEvent(c.emit, "thread/options/updated", snapshot)
	}
	r.mu.Unlock()
	if updatedModel != "" {
		r.setActiveQuotaModel(updatedModel)
	}
	return snapshot, true, nil
}

func optionSnapshot(id string, native []acp.Option, recovery bool) map[string]any {
	payload := make([]map[string]any, 0, len(native))
	for _, option := range native {
		if option.ID != modelOption && option.ID != thinkingOption && option.ID != modeOption {
			continue
		}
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
