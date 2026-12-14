package antigravity

import (
	"context"
	"encoding/json"
	"errors"
)

func (r *Router) handleCommands(ctx context.Context, c *chat, params map[string]json.RawMessage) (any, bool, error) {
	for key := range params {
		if key != "thread_id" && key != "workspace" {
			return nil, true, errors.New("unknown Antigravity command catalog parameter")
		}
	}
	client, err := r.loadWithOptions(ctx, c, false)
	if err != nil {
		return nil, true, err
	}
	acpCommands, acpAvailable := client.Commands(c.Native)
	skills := r.readInstalledSkills(ctx, c.Workspace)
	entries, available := mergeCommandsAndSkills(acpCommands, acpAvailable, skills)
	return map[string]any{"thread_id": c.ID, "available": available, "commands": entries}, true, nil
}
