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
	client, err := r.load(ctx, c)
	if err != nil {
		return nil, true, err
	}
	commands, available := client.Commands(c.Native)
	return map[string]any{"thread_id": c.ID, "available": available, "commands": commands}, true, nil
}
