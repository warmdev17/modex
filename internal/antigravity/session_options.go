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

func restoreMode(ctx context.Context, client *acp.Client, saved record) error {
	for _, option := range client.Options(saved.Native) {
		if option.ID == modeOption && slices.ContainsFunc(option.Values, func(v acp.OptionValue) bool { return v.Value == saved.Mode }) {
			if option.CurrentValue == saved.Mode {
				return nil
			}
			return client.SetOption(ctx, saved.Native, modeOption, saved.Mode)
		}
	}
	return errors.New("saved Antigravity mode is unavailable")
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
		before := client.Options(c.Native)
		r.mu.Lock()
		if c.usageModel == "" {
			for _, option := range before {
				if option.ID == modelOption {
					c.usageModel = option.CurrentValue
				}
			}
		}
		if c.active != "" || c.setting || c.nativeTerminal || c.optionsDirty || !c.loaded || (c.ModeRestoreRequired && id != modeOption) {
			r.mu.Unlock()
			return nil, true, errors.New("Antigravity session is unavailable for changing options")
		}
		if id == modeOption {
			offered := false
			for _, option := range before {
				if option.ID == modeOption && slices.ContainsFunc(option.Values, func(v acp.OptionValue) bool { return v.Value == value }) {
					offered = true
					break
				}
			}
			if !offered {
				r.mu.Unlock()
				return nil, true, errors.New("Antigravity configuration option is unavailable")
			}
			c.ModeRestoreRequired = true
			c.optionsDirty = true
			if err := r.saveLocked(); err != nil {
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
	native := client.Options(c.Native)
	if set {
		r.mu.Lock()
		for _, option := range native {
			if option.ID == modelOption && c.usageModel != "" && c.usageModel != option.CurrentValue {
				r.clearUsageLocked(c)
			}
			if option.ID == modelOption {
				c.usageModel = option.CurrentValue
			}
			switch option.ID {
			case modelOption:
				c.Model = option.CurrentValue
			case thinkingOption:
				c.Thinking = option.CurrentValue
			case modeOption:
				if id == modeOption {
					c.Mode = option.CurrentValue
					c.ModeRestoreRequired = false
				}
			}
		}
		c.optionsDirty = true
		err = r.saveLocked()
		if err == nil {
			emitEvent(c.emit, "thread/options/updated", optionSnapshot(c.ID, native, c.ModeRestoreRequired))
		}
		r.mu.Unlock()
		if err != nil {
			return nil, true, err
		}
	}
	r.mu.Lock()
	snapshot := optionSnapshot(c.ID, native, c.ModeRestoreRequired)
	r.mu.Unlock()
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
