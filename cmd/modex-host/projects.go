package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/projects"
)

type codexProjectProvider struct {
	cwd   string
	codex bridge.EventCaller
}

func newCodexProjectProvider(cwd string, codex bridge.EventCaller) projects.ExternalProvider {
	if codex == nil {
		return nil
	}
	return &codexProjectProvider{cwd: cwd, codex: codex}
}

func (c *codexProjectProvider) Source() string { return "codex" }

func (c *codexProjectProvider) ListProjects(ctx context.Context) ([]projects.ExternalProject, error) {
	if c == nil || c.codex == nil {
		return nil, nil
	}
	cursor := ""
	var out []projects.ExternalProject
	for pageIdx := 0; pageIdx < 20; pageIdx++ {
		params := map[string]any{"limit": 100}
		if cursor != "" {
			params["cursor"] = cursor
		}
		encoded, _ := json.Marshal(params)
		value, err := bridge.HandleEvents(ctx, c.cwd, bridge.Command{Method: "projects/list", Params: encoded}, c.codex, nil)
		if err != nil {
			if len(out) > 0 {
				return out, nil
			}
			return nil, err
		}
		var page struct {
			Data []struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Roots []struct {
					Path string `json:"path"`
				} `json:"roots"`
			} `json:"data"`
			Next *string `json:"next_cursor"`
		}
		if json.Unmarshal(mustJSON(value), &page) != nil {
			return out, nil
		}
		for _, item := range page.Data {
			roots := make([]string, 0, len(item.Roots))
			for _, r := range item.Roots {
				if r.Path != "" {
					roots = append(roots, r.Path)
				}
			}
			if item.ID != "" && len(roots) > 0 {
				out = append(out, projects.ExternalProject{
					ID:     item.ID,
					Name:   item.Name,
					Roots:  roots,
					Source: "codex",
				})
			}
		}
		if page.Next == nil || *page.Next == "" || *page.Next == cursor {
			break
		}
		cursor = *page.Next
	}
	return out, nil
}

func (c *codexProjectProvider) DeleteProject(ctx context.Context, id string) error {
	if c == nil || c.codex == nil {
		return nil
	}
	encoded, _ := json.Marshal(map[string]any{"project_id": id, "confirm": true})
	_, err := bridge.HandleEvents(ctx, c.cwd, bridge.Command{Method: "projects/delete", Params: encoded}, c.codex, nil)
	return err
}

type openCodeProjectProvider struct {
	list func(context.Context) ([]opencode.DiscoveredProject, error)
}

func newOpenCodeRouterProjectProvider(r *opencode.Router) projects.ExternalProvider {
	if r == nil {
		return nil
	}
	return &openCodeProjectProvider{list: r.ListProjects}
}

func newOpenCodeClientProjectProvider(c *opencode.Client) projects.ExternalProvider {
	if c == nil {
		return nil
	}
	return &openCodeProjectProvider{list: c.ListProjects}
}

func (o *openCodeProjectProvider) Source() string { return "opencode" }

func (o *openCodeProjectProvider) ListProjects(ctx context.Context) ([]projects.ExternalProject, error) {
	if o == nil || o.list == nil {
		return nil, nil
	}
	items, err := o.list(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]projects.ExternalProject, 0, len(items))
	for _, item := range items {
		if item.ID != "" && len(item.Roots) > 0 {
			out = append(out, projects.ExternalProject{
				ID:     item.ID,
				Name:   item.Name,
				Roots:  item.Roots,
				Source: "opencode",
			})
		}
	}
	return out, nil
}

func (o *openCodeProjectProvider) DeleteProject(context.Context, string) error {
	return nil
}

func decodeStrictObject(raw json.RawMessage, allowed map[string]bool) (map[string]json.RawMessage, error) {
	p := map[string]json.RawMessage{}
	if len(raw) == 0 || string(raw) == "null" {
		return p, nil
	}
	if json.Unmarshal(raw, &p) != nil || p == nil {
		return nil, errors.New("params must be an object")
	}
	for k := range p {
		if !allowed[k] {
			return nil, errors.New("unsupported parameter: " + k)
		}
	}
	return p, nil
}

func handleProjectCommand(ctx context.Context, pm *projects.Manager, convs *conversation.Store, cmd bridge.Command) (any, error) {
	if pm == nil {
		return nil, errors.New("project manager unavailable")
	}
	switch cmd.Method {
	case "projects/list":
		p, err := decodeStrictObject(cmd.Params, map[string]bool{"limit": true, "cursor": true})
		if err != nil {
			return nil, err
		}
		limit := 100
		if raw, ok := p["limit"]; ok && string(raw) != "null" {
			var v int
			if json.Unmarshal(raw, &v) != nil || v < 1 || v > 200 {
				return nil, errors.New("limit must be between 1 and 200")
			}
			limit = v
		}
		cursor := ""
		if raw, ok := p["cursor"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &cursor) != nil || strings.ContainsAny(cursor, "\r\n\x00") || len(cursor) > 1024 {
				return nil, errors.New("invalid cursor")
			}
		}
		return pm.List(ctx, limit, cursor)

	case "projects/create":
		p, err := decodeStrictObject(cmd.Params, map[string]bool{
			"name":            true,
			"workspace":       true,
			"idempotency_key": true,
			"create_dir":      true,
			"init_git":        true,
		})
		if err != nil {
			return nil, err
		}
		var name, workspace, key string
		if raw, ok := p["name"]; !ok || string(raw) == "null" || json.Unmarshal(raw, &name) != nil {
			return nil, errors.New("project requires name, workspace and idempotency_key")
		}
		if raw, ok := p["workspace"]; !ok || string(raw) == "null" || json.Unmarshal(raw, &workspace) != nil {
			return nil, errors.New("project requires name, workspace and idempotency_key")
		}
		if raw, ok := p["idempotency_key"]; !ok || string(raw) == "null" || json.Unmarshal(raw, &key) != nil {
			return nil, errors.New("project requires name, workspace and idempotency_key")
		}
		var createDir, initGit bool
		if raw, ok := p["create_dir"]; ok {
			if string(raw) == "null" || json.Unmarshal(raw, &createDir) != nil {
				return nil, errors.New("create_dir must be boolean")
			}
		}
		if raw, ok := p["init_git"]; ok {
			if string(raw) == "null" || json.Unmarshal(raw, &initGit) != nil {
				return nil, errors.New("init_git must be boolean")
			}
		}
		res, err := pm.Create(ctx, projects.CreateOptions{
			Name:           name,
			Workspace:      workspace,
			IdempotencyKey: key,
			CreateDir:      createDir,
			InitGit:        initGit,
		})
		if err != nil {
			return nil, err
		}
		isGit := res.IsGitRepo
		return map[string]any{
			"project": projects.ListedProject{
				ID:        res.Project.ID,
				Name:      res.Project.Name,
				Roots:     []projects.ProjectRoot{{Path: res.Project.Root}},
				Source:    "modex",
				IsGitRepo: &isGit,
			},
		}, nil

	case "projects/delete":
		p, err := decodeStrictObject(cmd.Params, map[string]bool{"project_id": true, "confirm": true})
		if err != nil {
			return nil, err
		}
		var confirm bool
		if raw, ok := p["confirm"]; !ok || string(raw) == "null" || json.Unmarshal(raw, &confirm) != nil || !confirm {
			return nil, errors.New("deleting a project requires confirm")
		}
		var id string
		if raw, ok := p["project_id"]; !ok || string(raw) == "null" || json.Unmarshal(raw, &id) != nil || id == "" || id != strings.TrimSpace(id) {
			return nil, errors.New("invalid project_id")
		}
		if err := pm.Delete(ctx, id); err != nil {
			return nil, err
		}
		if convs != nil {
			_ = convs.ClearProjectID(id)
		}
		return map[string]any{"deleted": true, "project_id": id}, nil
	default:
		return nil, errors.New("unsupported project method")
	}
}

func applyProjectAnnotation(ctx context.Context, pm *projects.Manager, storedProjectID string, thread map[string]any) {
	if pm == nil || thread == nil {
		return
	}
	if projectless, ok := thread["projectless"].(bool); ok && projectless {
		return
	}
	ws, _ := thread["cwd"].(string)
	if ws == "" {
		ws, _ = thread["workspace"].(string)
	}
	existingID, _ := thread["projectId"].(string)
	if existingID != "" {
		if (ws != "" && pm.IsHiddenWorkspace(ws)) || (strings.HasPrefix(existingID, "proj_") && !pm.KnowsProject(existingID)) {
			delete(thread, "projectId")
			existingID = ""
		} else if ws != "" {
			if matched, ok := pm.MatchWorkspace(ctx, ws); ok && strings.HasPrefix(matched, "proj_") {
				thread["projectId"] = matched
				return
			}
			return
		} else {
			return
		}
	}
	if storedProjectID != "" && pm.KnowsProject(storedProjectID) {
		thread["projectId"] = storedProjectID
		return
	}
	if ws != "" {
		if matched, ok := pm.MatchWorkspace(ctx, ws); ok {
			thread["projectId"] = matched
		}
	}
}

func stampThreadProjectID(value any, projectID string) any {
	if projectID == "" {
		return value
	}
	result, ok := decodeToMapPreservingNumbers(value)
	if !ok {
		return value
	}
	thread, ok := result["thread"].(map[string]any)
	if !ok {
		return value
	}
	copied := make(map[string]any, len(thread)+1)
	for k, v := range thread {
		copied[k] = v
	}
	copied["projectId"] = projectID
	result["thread"] = copied
	return result
}

// newOpenCodeProjectInterceptor wires Modex's agent-neutral ProjectManager into
// standalone --backend opencode without modifying raw opencode.HandleEvents.
func newOpenCodeProjectInterceptor(pm *projects.Manager, cwd string, call opencode.EventCaller) opencode.CommandInterceptor {
	if pm == nil {
		return nil
	}
	return func(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
		switch cmd.Method {
		case "projects/list", "projects/create", "projects/delete":
			res, err := handleProjectCommand(ctx, pm, nil, cmd)
			return res, true, err
		case "threads/start":
			var p map[string]json.RawMessage
			if len(cmd.Params) == 0 || json.Unmarshal(cmd.Params, &p) != nil || p == nil {
				return nil, false, nil
			}
			rawPID, hasPID := p["project_id"]
			if !hasPID || string(rawPID) == "null" {
				return nil, false, nil
			}
			var standalone bool
			if rawSt, ok := p["standalone"]; ok && json.Unmarshal(rawSt, &standalone) == nil && standalone {
				return nil, false, nil
			}
			var projectID, workspace string
			if json.Unmarshal(rawPID, &projectID) != nil || json.Unmarshal(p["workspace"], &workspace) != nil {
				return nil, true, errors.New("project_id requires an explicit project workspace")
			}
			source, _, err := pm.ValidateWorkspace(ctx, projectID, workspace)
			if err != nil {
				return nil, true, err
			}
			if source != "modex" {
				return nil, false, nil
			}
			// Strip Modex proj_* before delegating to standalone opencode.HandleEvents
			// so created.ProjectID (OpenCode's internal hash) doesn't trigger a mismatch.
			delete(p, "project_id")
			stripped, err := json.Marshal(p)
			if err != nil {
				return nil, true, err
			}
			cmd.Params = stripped
			res, err := opencode.HandleEvents(ctx, cwd, cmd, call, emit)
			if err != nil {
				return nil, true, err
			}
			return stampThreadProjectID(res, projectID), true, nil
		case "threads/list":
			res, err := opencode.HandleEvents(ctx, cwd, cmd, call, emit)
			if err != nil {
				return nil, true, err
			}
			page, ok := decodeToMapPreservingNumbers(res)
			if !ok {
				return res, true, nil
			}
			if items, ok := page["data"].([]any); ok {
				for _, item := range items {
					if m, ok := item.(map[string]any); ok {
						applyProjectAnnotation(ctx, pm, "", m)
					}
				}
			}
			return page, true, nil
		case "threads/read", "threads/resume":
			res, err := opencode.HandleEvents(ctx, cwd, cmd, call, emit)
			if err != nil {
				return nil, true, err
			}
			result, ok := decodeToMapPreservingNumbers(res)
			if !ok {
				return res, true, nil
			}
			if thread, ok := result["thread"].(map[string]any); ok {
				copied := make(map[string]any, len(thread)+1)
				for k, v := range thread {
					copied[k] = v
				}
				applyProjectAnnotation(ctx, pm, "", copied)
				result["thread"] = copied
			}
			return result, true, nil
		}
		return nil, false, nil
	}
}
