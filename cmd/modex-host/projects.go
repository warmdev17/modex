package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/antigravity"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/claude"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/projects"
	"github.com/warmdev/modex/internal/runtime"
	"os"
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
	seenRoots := make(map[string]struct{})
	for pageIdx := 0; pageIdx < 20; pageIdx++ {
		params := map[string]any{"limit": 100}
		if cursor != "" {
			params["cursor"] = cursor
		}
		encoded, _ := json.Marshal(params)
		value, err := bridge.HandleEvents(ctx, c.cwd, bridge.Command{Method: "projects/list", Params: encoded}, c.codex, nil)
		if err != nil {
			if len(out) > 0 {
				break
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
			break
		}
		for _, item := range page.Data {
			roots := make([]string, 0, len(item.Roots))
			for _, r := range item.Roots {
				if r.Path != "" {
					roots = append(roots, r.Path)
					if canon, err := hoststate.CanonicalPath(r.Path); err == nil {
						seenRoots[canon] = struct{}{}
					}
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
	// Also discover workspaces used by Codex CLI threads that lack a native Desktop project entry.
	threadCursor := ""
	for pageIdx := 0; pageIdx < 5; pageIdx++ {
		params := map[string]any{"all_workspaces": true, "archived": false, "limit": 100}
		if threadCursor != "" {
			params["cursor"] = threadCursor
		}
		encoded, _ := json.Marshal(params)
		value, err := bridge.HandleEvents(ctx, c.cwd, bridge.Command{Method: "threads/list", Params: encoded}, c.codex, nil)
		if err != nil {
			break
		}
		var page struct {
			Data []struct {
				CWD       string `json:"cwd"`
				Workspace string `json:"workspace"`
			} `json:"data"`
			Next *string `json:"next_cursor"`
		}
		if json.Unmarshal(mustJSON(value), &page) != nil {
			break
		}
		for _, t := range page.Data {
			rawWS := strings.TrimSpace(t.CWD)
			if rawWS == "" {
				rawWS = strings.TrimSpace(t.Workspace)
			}
			if rawWS == "" {
				continue
			}
			canon, err := hoststate.CanonicalPath(rawWS)
			if err != nil || filepath.Dir(canon) == canon || hoststate.IsStandaloneWorkspace(canon) {
				continue
			}
			if _, dup := seenRoots[canon]; dup {
				continue
			}
			st, err := os.Stat(canon)
			if err != nil || !st.IsDir() {
				continue
			}
			seenRoots[canon] = struct{}{}
			name := filepath.Base(canon)
			if name == "" || name == "." || name == string(filepath.Separator) {
				name = canon
			}
			sum := sha256.Sum256([]byte(canon))
			out = append(out, projects.ExternalProject{
				ID:     "codex-ws:" + hex.EncodeToString(sum[:12]),
				Name:   name,
				Roots:  []string{canon},
				Source: "codex",
			})
		}
		if page.Next == nil || *page.Next == "" || *page.Next == threadCursor {
			break
		}
		threadCursor = *page.Next
	}
	return out, nil
}

func (c *codexProjectProvider) DeleteProject(ctx context.Context, id string) error {
	if c == nil || c.codex == nil || strings.HasPrefix(id, "codex-ws:") {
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

type claudeProjectProvider struct {
	router *claude.Router
}

func newClaudeProjectProvider(r *claude.Router) projects.ExternalProvider {
	if r == nil {
		return nil
	}
	return &claudeProjectProvider{router: r}
}

func (c *claudeProjectProvider) Source() string { return "claude" }

func (c *claudeProjectProvider) ListProjects(ctx context.Context) ([]projects.ExternalProject, error) {
	if c == nil || c.router == nil {
		return nil, nil
	}
	items, err := c.router.DiscoverProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]projects.ExternalProject, 0, len(items))
	for _, item := range items {
		if item.Path == "" {
			continue
		}
		name := filepath.Base(item.Path)
		if name == "" || name == "." || name == string(filepath.Separator) {
			name = item.Path
		}
		sum := sha256.Sum256([]byte(item.Path))
		out = append(out, projects.ExternalProject{
			ID:     "claude:" + hex.EncodeToString(sum[:12]),
			Name:   name,
			Roots:  []string{item.Path},
			Source: "claude",
		})
	}
	return out, nil
}

func (c *claudeProjectProvider) DeleteProject(context.Context, string) error {
	return nil
}

type antigravityProjectProvider struct {
	router *antigravity.Router
}

func newAntigravityProjectProvider(r *antigravity.Router) projects.ExternalProvider {
	if r == nil {
		return nil
	}
	return &antigravityProjectProvider{router: r}
}

func (a *antigravityProjectProvider) Source() string { return "antigravity" }

func (a *antigravityProjectProvider) ListProjects(ctx context.Context) ([]projects.ExternalProject, error) {
	if a == nil || a.router == nil {
		return nil, nil
	}
	items, err := a.router.DiscoverProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]projects.ExternalProject, 0, len(items))
	for _, item := range items {
		if item.Path == "" {
			continue
		}
		name := filepath.Base(item.Path)
		if name == "" || name == "." || name == string(filepath.Separator) {
			name = item.Path
		}
		sum := sha256.Sum256([]byte(item.Path))
		out = append(out, projects.ExternalProject{
			ID:     "agy:" + hex.EncodeToString(sum[:12]),
			Name:   name,
			Roots:  []string{item.Path},
			Source: "antigravity",
		})
	}
	return out, nil
}

func (a *antigravityProjectProvider) DeleteProject(context.Context, string) error {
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

type projectDeleteContext struct {
	cwd        string
	reg        *runtime.Registry
	coord      *execution.Coordinator
	hasPending func(string) bool
	// Standalone --backend opencode hooks (unused when reg != nil).
	standaloneList   func(context.Context, bool, string) (map[string]any, error)
	standaloneActive func(string) bool
	standaloneDelete func(context.Context, string) error
}

type threadBusyChecker interface {
	IsThreadBusy(id string) bool
}

type projectThreadTarget struct {
	id           string
	cwd          string
	adapter      runtime.Adapter
	fromLiveList bool
	activeStatus bool
}

func isThreadNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "not found") ||
		strings.Contains(lower, "thread_not_found") ||
		strings.Contains(lower, "unknown conversation") ||
		strings.Contains(lower, "no such") ||
		strings.Contains(lower, "status 404")
}

func isActiveThreadStatus(item map[string]any) bool {
	if item == nil {
		return false
	}
	status, ok := item["status"].(map[string]any)
	if !ok {
		return false
	}
	typ, _ := status["type"].(string)
	return strings.EqualFold(strings.TrimSpace(typ), "active")
}

func isThreadBusyError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "session busy") ||
		strings.Contains(lower, "thread is active") ||
		strings.Contains(lower, "currently running")
}

func decodeThreadListPage(raw any) ([]map[string]any, string) {
	var page struct {
		Data []map[string]any `json:"data"`
		Next *string          `json:"next_cursor"`
	}
	if err := json.Unmarshal(mustJSON(raw), &page); err != nil {
		return nil, ""
	}
	next := ""
	if page.Next != nil {
		next = *page.Next
	}
	return page.Data, next
}

func collectProjectThreadsForRegistry(
	ctx context.Context,
	pm *projects.Manager,
	convs *conversation.Store,
	dctx *projectDeleteContext,
	projectID string,
) ([]projectThreadTarget, error) {
	seen := map[string]struct{}{}
	var targets []projectThreadTarget

	for _, adapter := range dctx.reg.Adapters() {
		archivedModes := []bool{false}
		if adapter.Descriptor().SupportsArchivedList {
			archivedModes = append(archivedModes, true)
		}
		for _, archived := range archivedModes {
			cursor := ""
			seenCursors := map[string]struct{}{}
			for pageIdx := 0; pageIdx < 50; pageIdx++ {
				params := map[string]json.RawMessage{
					"all_workspaces": mustJSON(true),
					"limit":          mustJSON(100),
				}
				if archived {
					params["archived"] = mustJSON(true)
				}
				if cursor != "" {
					params["cursor"] = mustJSON(cursor)
				}
				rawPage, err := adapter.ListThreads(ctx, params, dctx.cwd, nil)
				if err != nil {
					return nil, fmt.Errorf("could not list %s conversations before deleting project: %w", adapter.Descriptor().ID, err)
				}
				items, nextCursor := decodeThreadListPage(rawPage)
				for _, item := range items {
					tid, _ := item["id"].(string)
					if tid == "" || dctx.reg.IsSubagent(tid) {
						continue
					}
					if _, dup := seen[tid]; dup {
						continue
					}
					copied := make(map[string]any, len(item)+1)
					for k, v := range item {
						copied[k] = v
					}
					storedProjectID := ""
					if convs != nil {
						if _, rec, found := convs.ResolveThreadID(tid); found {
							storedProjectID = rec.ProjectID
						}
					}
					applyProjectAnnotation(ctx, pm, storedProjectID, copied)
					if pid, _ := copied["projectId"].(string); pid == projectID {
						ws, _ := item["cwd"].(string)
						if ws == "" {
							ws, _ = item["workspace"].(string)
						}
						seen[tid] = struct{}{}
						targets = append(targets, projectThreadTarget{
							id:           tid,
							cwd:          ws,
							adapter:      adapter,
							fromLiveList: true,
							activeStatus: isActiveThreadStatus(item),
						})
					}
				}
				if nextCursor == "" {
					cursor = ""
					break
				}
				if _, dupCursor := seenCursors[nextCursor]; dupCursor {
					return nil, fmt.Errorf("could not enumerate all %s conversations safely before deleting project: repeated cursor", adapter.Descriptor().ID)
				}
				seenCursors[nextCursor] = struct{}{}
				cursor = nextCursor
			}
			if cursor != "" {
				return nil, fmt.Errorf("too many %s conversations to enumerate safely before deleting project", adapter.Descriptor().ID)
			}
		}
	}

	if convs != nil {
		for _, rec := range convs.ByProjectID(projectID) {
			tid := rec.LegacyID
			if tid == "" || dctx.reg.IsSubagent(tid) {
				continue
			}
			if _, dup := seen[tid]; dup {
				continue
			}
			adapter, ok := dctx.reg.ForThread(tid)
			if !ok {
				continue
			}
			seen[tid] = struct{}{}
			targets = append(targets, projectThreadTarget{
				id:           tid,
				cwd:          rec.Workspace,
				adapter:      adapter,
				fromLiveList: false,
			})
		}
	}
	return targets, nil
}

func deleteProjectSessions(
	ctx context.Context,
	pm *projects.Manager,
	convs *conversation.Store,
	dctx *projectDeleteContext,
	projectID string,
) ([]string, error) {
	if dctx == nil {
		return nil, nil
	}
	if dctx.reg != nil {
		targets, err := collectProjectThreadsForRegistry(ctx, pm, convs, dctx, projectID)
		if err != nil {
			return nil, err
		}
		for _, t := range targets {
			if t.activeStatus {
				return nil, errors.New("stop active conversations in this project before deleting it")
			}
			if dctx.coord != nil {
				if snap, ok := dctx.coord.Snapshot(t.id); ok && snap.Phase != execution.PhaseIdle {
					return nil, errors.New("stop active conversations in this project before deleting it")
				}
			}
			if dctx.hasPending != nil && dctx.hasPending(t.id) {
				return nil, errors.New("stop active conversations in this project before deleting it")
			}
			if checker, ok := t.adapter.(threadBusyChecker); ok && checker.IsThreadBusy(t.id) {
				return nil, errors.New("stop active conversations in this project before deleting it")
			}
		}
		remaining := targets
		deletedIDs := make([]string, 0, len(targets))
		var firstErr error
		anyBusyErr := false
		for len(remaining) > 0 {
			next := make([]projectThreadTarget, 0, len(remaining))
			firstErr = nil
			anyBusyErr = false
			progressed := false
			for _, t := range remaining {
				params := map[string]any{"thread_id": t.id, "confirm": true}
				if filepath.IsAbs(t.cwd) {
					params["workspace"] = t.cwd
				}
				encoded, _ := json.Marshal(params)
				_, _, err := t.adapter.Handle(ctx, bridge.Command{Method: "threads/delete", Params: encoded}, nil)
				if err == nil || (!t.fromLiveList && isThreadNotFoundError(err)) {
					if err == nil {
						deletedIDs = append(deletedIDs, t.id)
					}
					if convs != nil {
						convs.Delete(t.id)
					}
					progressed = true
					continue
				}
				if isThreadBusyError(err) {
					anyBusyErr = true
				}
				if firstErr == nil {
					firstErr = err
				}
				next = append(next, t)
			}
			remaining = next
			if !progressed {
				break
			}
		}
		if len(remaining) > 0 {
			if anyBusyErr {
				return deletedIDs, errors.New("stop active conversations in this project before deleting it")
			}
			return deletedIDs, fmt.Errorf("could not delete %d project conversation(s): %w", len(remaining), firstErr)
		}
		return deletedIDs, nil
	}

	if dctx.standaloneList != nil && dctx.standaloneDelete != nil {
		seen := map[string]struct{}{}
		var targets []string
		cursor := ""
		seenCursors := map[string]struct{}{}
		for pageIdx := 0; pageIdx < 50; pageIdx++ {
			page, err := dctx.standaloneList(ctx, false, cursor)
			if err != nil {
				return nil, fmt.Errorf("could not list conversations before deleting project: %w", err)
			}
			items, nextCursor := decodeThreadListPage(page)
			for _, item := range items {
				tid, _ := item["id"].(string)
				if tid == "" {
					continue
				}
				if _, dup := seen[tid]; dup {
					continue
				}
				copied := make(map[string]any, len(item)+1)
				for k, v := range item {
					copied[k] = v
				}
				applyProjectAnnotation(ctx, pm, "", copied)
				if pid, _ := copied["projectId"].(string); pid == projectID {
					seen[tid] = struct{}{}
					targets = append(targets, tid)
				}
			}
			if nextCursor == "" {
				cursor = ""
				break
			}
			if _, dupCursor := seenCursors[nextCursor]; dupCursor {
				return nil, errors.New("could not enumerate all conversations safely before deleting project: repeated cursor")
			}
			seenCursors[nextCursor] = struct{}{}
			cursor = nextCursor
		}
		if cursor != "" {
			return nil, errors.New("too many conversations to enumerate safely before deleting project")
		}
		for _, tid := range targets {
			if dctx.standaloneActive != nil && dctx.standaloneActive(tid) {
				return nil, errors.New("stop active conversations in this project before deleting it")
			}
		}
		deletedIDs := make([]string, 0, len(targets))
		for _, tid := range targets {
			if err := dctx.standaloneDelete(ctx, tid); err != nil {
				return deletedIDs, fmt.Errorf("could not delete project conversation: %w", err)
			}
			deletedIDs = append(deletedIDs, tid)
		}
		return deletedIDs, nil
	}
	return nil, nil
}

func handleProjectCommand(ctx context.Context, pm *projects.Manager, convs *conversation.Store, dctx *projectDeleteContext, cmd bridge.Command, emit func(string, json.RawMessage)) (any, error) {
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
		emitThreadsUpdated(emit, threadsUpdatedEvent{
			Action:    "project_created",
			ProjectID: res.Project.ID,
			Workspace: res.Project.Root,
		})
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
		if _, found := pm.Lookup(ctx, id); !found {
			return nil, errors.New("project not found")
		}
		deletedThreads, err := deleteProjectSessions(ctx, pm, convs, dctx, id)
		if err != nil {
			return nil, err
		}
		if err := pm.Delete(ctx, id); err != nil {
			return nil, err
		}
		if convs != nil {
			_ = convs.ClearProjectID(id)
		}
		if deletedThreads == nil {
			deletedThreads = []string{}
		}
		emitThreadsUpdated(emit, threadsUpdatedEvent{
			Action:         "project_deleted",
			ProjectID:      id,
			DeletedThreads: deletedThreads,
		})
		return map[string]any{"deleted": true, "project_id": id, "deleted_threads": deletedThreads}, nil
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
	var matched string
	var hasMatch bool
	if ws != "" {
		matched, hasMatch = pm.MatchWorkspace(ctx, ws)
	}
	if existingID != "" {
		if (ws != "" && pm.IsHiddenWorkspace(ws)) || !pm.KnowsProject(existingID) {
			delete(thread, "projectId")
			existingID = ""
		} else if ws != "" {
			if strings.HasPrefix(existingID, "proj_") {
				if hasMatch && strings.HasPrefix(matched, "proj_") {
					thread["projectId"] = matched
				}
				return
			}
			if hasMatch && (strings.HasPrefix(matched, "proj_") || !pm.ProjectMatchesWorkspace(existingID, ws)) {
				thread["projectId"] = matched
				return
			}
			if !pm.ProjectMatchesWorkspace(existingID, ws) {
				delete(thread, "projectId")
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
	if hasMatch {
		thread["projectId"] = matched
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

// newOpenCodeProjectInterceptorWithActivity wires Modex's agent-neutral ProjectManager into
// standalone --backend opencode without modifying raw opencode.HandleEvents.
func newOpenCodeProjectInterceptorWithActivity(
	pm *projects.Manager,
	cwd string,
	call opencode.EventCaller,
	isActive func(string) bool,
	deleteSession func(context.Context, string) error,
	listPage ...func(context.Context, string) (map[string]any, error),
) opencode.CommandInterceptor {
	if pm == nil {
		return nil
	}
	var customList func(context.Context, string) (map[string]any, error)
	if len(listPage) > 0 {
		customList = listPage[0]
	}
	var dctx *projectDeleteContext
	if deleteSession != nil {
		dctx = &projectDeleteContext{
			cwd: cwd,
			standaloneList: func(ctx context.Context, _ bool, cursor string) (map[string]any, error) {
				if customList != nil {
					return customList(ctx, cursor)
				}
				params := map[string]any{"all_workspaces": true, "limit": 100}
				if cursor != "" {
					params["cursor"] = cursor
				}
				encoded, _ := json.Marshal(params)
				res, err := opencode.HandleEvents(ctx, cwd, bridge.Command{Method: "threads/list", Params: encoded}, call, nil)
				if err != nil {
					return nil, err
				}
				page, ok := decodeToMapPreservingNumbers(res)
				if !ok {
					return map[string]any{"data": []any{}}, nil
				}
				return page, nil
			},
			standaloneActive: isActive,
			standaloneDelete: deleteSession,
		}
	}
	return func(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
		switch cmd.Method {
		case "projects/list", "projects/create", "projects/delete":
			res, err := handleProjectCommand(ctx, pm, nil, dctx, cmd, emit)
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
			if source != "modex" && !strings.HasPrefix(projectID, "opencode-ws:") {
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
			res = stampThreadProjectID(res, projectID)
			tid, ws, _ := extractResultThreadMeta(res)
			if ws == "" {
				ws = workspace
			}
			if tid != "" {
				emitThreadsUpdated(emit, threadsUpdatedEvent{
					Action:    "started",
					Agent:     "opencode",
					ThreadID:  tid,
					Workspace: ws,
					ProjectID: projectID,
				})
			}
			return res, true, nil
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
