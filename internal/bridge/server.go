package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/diagnostic"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/hoststate"
)

type Caller func(context.Context, string, any) (json.RawMessage, error)
type EventCaller func(context.Context, string, any, func(string, json.RawMessage)) (json.RawMessage, error)
type CommandHandler func(context.Context, Command, func(string, json.RawMessage)) (any, error)

type Thread struct {
	ID        string        `json:"id"`
	Cwd       string        `json:"cwd"`
	Provider  string        `json:"modelProvider"`
	Model     string        `json:"model,omitempty"`
	Effort    string        `json:"reasoningEffort,omitempty"`
	ProjectID *string       `json:"projectId,omitempty"`
	UpdatedAt int64         `json:"updatedAt,omitempty"`
	Status    *threadStatus `json:"status,omitempty"`
}

type threadListItem struct {
	Thread
	ProjectID   *string `json:"projectId"`
	Projectless bool    `json:"projectless,omitempty"`
	Preview     string  `json:"preview,omitempty"`
	Name        string  `json:"name,omitempty"`
}

func safePreview(value string) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) > 160 {
		return string(runes[:160]) + "…"
	}
	return value
}

func firstInputText(input []map[string]string) string {
	for _, item := range input {
		if item["type"] == "text" && strings.TrimSpace(item["text"]) != "" {
			return item["text"]
		}
	}
	return ""
}

func Handle(ctx context.Context, cwd string, cmd Command, call Caller) (any, error) {
	return HandleEvents(ctx, cwd, cmd, func(ctx context.Context, method string, params any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		return call(ctx, method, params)
	}, nil)
}

func HandleEvents(ctx context.Context, cwd string, cmd Command, call EventCaller, emit func(string, json.RawMessage)) (any, error) {
	return HandleEventsWithHooks(ctx, cwd, cmd, call, emit, nil)
}

func HandleEventsWithHooks(ctx context.Context, cwd string, cmd Command, call EventCaller, emit func(string, json.RawMessage), hooks execution.TurnHooks) (any, error) {
	if cmd.Method == "workspace/files" {
		return ListWorkspaceFiles(ctx, cwd, cmd.Params)
	}
	p := map[string]json.RawMessage{}
	if len(cmd.Params) > 0 && string(cmd.Params) != "null" {
		if json.Unmarshal(cmd.Params, &p) != nil || p == nil {
			return nil, errors.New("params must be an object")
		}
	}
	allowed := map[string]bool{}
	switch cmd.Method {
	case "threads/goal/get", "threads/goal/set", "threads/goal/clear":
		allowed["thread_id"], allowed["workspace"] = true, true
		if cmd.Method == "threads/goal/set" {
			allowed["objective"], allowed["status"], allowed["token_budget"] = true, true, true
		}
	case "threads/permissions":
		allowed["thread_id"], allowed["workspace"], allowed["profile"] = true, true, true
	case "threads/mode", "threads/status":
		allowed["workspace"] = true
		allowed["thread_id"] = true
		if cmd.Method == "threads/status" {
			allowed["force_reload"] = true
		}
		if cmd.Method == "threads/mode" {
			for _, key := range []string{"mode", "model", "effort"} {
				allowed[key] = true
			}
		}
	case "plans/respond":
		for _, key := range []string{"workspace", "thread_id", "turn_id", "item_id", "action", "model", "effort"} {
			allowed[key] = true
		}
	case "references/list":
		allowed["workspace"] = true
		allowed["force_reload"] = true
	case "client/attached":
		allowed["attached"] = true
	case "status":
	case "projects/create":
		allowed["workspace"] = true
		allowed["name"] = true
		allowed["idempotency_key"] = true
		allowed["create_dir"] = true
		allowed["init_git"] = true
	case "projects/delete":
		allowed["project_id"] = true
		allowed["confirm"] = true
	case "threads/start":
		allowed["standalone"] = true
		allowed["project_id"] = true
		allowed["model"] = true
		allowed["permission_mode"] = true
		allowed["workspace"] = true
	case "threads/list", "models/list", "projects/list":
		if cmd.Method == "threads/list" {
			allowed["workspace"] = true
			allowed["all_workspaces"] = true
			allowed["archived"] = true
		}
		allowed["limit"] = true
		allowed["cursor"] = true
	case "threads/archive", "threads/unarchive", "threads/delete", "threads/fork", "threads/rename":
		allowed["workspace"] = true
		allowed["thread_id"] = true
		if cmd.Method == "threads/delete" {
			allowed["confirm"] = true
		}
		if cmd.Method == "threads/rename" {
			allowed["name"] = true
		}
	case "threads/read", "threads/resume", "threads/takeover":
		if cmd.Method == "threads/takeover" {
			allowed["confirm"] = true
		}
		allowed["workspace"] = true
		allowed["thread_id"] = true
		if cmd.Method == "threads/read" {
			allowed["include_turns"] = true
			allowed["limit"] = true
			allowed["cursor"] = true
		}
	case "turn/interrupt":
		allowed["thread_id"] = true
		allowed["turn_id"] = true
		allowed["workspace"] = true
	case "turn/start", "turn/steer":
		allowed["turn_id"] = cmd.Method == "turn/steer"
		allowed["references"] = true
		allowed["attachments"] = true
		allowed["thread_id"] = true
		allowed["text"] = true
		allowed["model"] = true
		allowed["effort"] = true
		allowed["workspace"] = true
	case "decision/respond":
		allowed["decision_id"] = true
		allowed["result"] = true
	default:
		return nil, errors.New("unsupported Modex command")
	}
	for k := range p {
		if !allowed[k] {
			return nil, errors.New("unknown parameter")
		}
	}
	if raw, ok := p["workspace"]; ok {
		var workspace string
		if json.Unmarshal(raw, &workspace) != nil || !filepath.IsAbs(workspace) || strings.ContainsAny(workspace, "\r\n\x00") || len(workspace) > 32768 {
			return nil, errors.New("workspace must be an absolute path")
		}
		if cmd.Method == "threads/list" {
			var err error
			workspace, err = filepath.EvalSymlinks(workspace)
			if err != nil {
				return nil, errors.New("workspace is unavailable")
			}
			info, err := os.Stat(workspace)
			if err != nil || !info.IsDir() {
				return nil, errors.New("workspace is unavailable")
			}
		}
		cwd = workspace
	}
	safeError := func(err error) error {
		if err == nil || errors.Is(err, ErrSessionNotOwned) || errors.Is(err, ErrSessionBusy) {
			return err
		}
		if errors.Is(err, errUpstreamFrameTooLarge) {
			return errors.New("response_too_large: history exceeds host transfer limit; open this session on the computer")
		}
		var rejection *diagnostic.RPCError
		if errors.As(err, &rejection) {
			return errors.New("Codex request failed: " + rejection.Category())
		}
		return errors.New("Codex request failed; raw error suppressed")
	}
	fetch := func(method string, params any) (json.RawMessage, error) {
		r, err := call(ctx, method, params, emit)
		if err != nil {
			return nil, safeError(err)
		}
		return r, nil
	}
	if cmd.Method == "threads/takeover" {
		var confirm bool
		if json.Unmarshal(p["confirm"], &confirm) != nil || !confirm {
			return nil, errors.New("takeover requires explicit confirmation")
		}
	}
	switch cmd.Method {
	case "threads/goal/get", "threads/goal/set", "threads/goal/clear":
		return threadGoal(cmd.Method, p, cwd, fetch)
	case "threads/permissions":
		return sessionPermissions(p, cwd, fetch)
	case "threads/archive", "threads/unarchive", "threads/delete", "threads/fork", "threads/rename":
		return threadLifecycle(cmd.Method, p, cwd, fetch)
	case "plans/respond":
		params := map[string]any{"cwd": cwd}
		for _, pair := range [][2]string{{"thread_id", "threadId"}, {"turn_id", "turnId"}, {"item_id", "itemId"}, {"action", "action"}, {"model", "model"}, {"effort", "effort"}} {
			if raw, ok := p[pair[0]]; ok {
				var value string
				if json.Unmarshal(raw, &value) != nil || strings.TrimSpace(value) == "" || len(value) > 256 || strings.ContainsAny(value, "\r\n\x00") {
					return nil, errors.New("invalid plan action parameter")
				}
				params[pair[1]] = value
			}
		}
		return fetch("modex/plan/respond", params)
	case "references/list":
		force := false
		if raw, ok := p["force_reload"]; ok {
			if string(raw) == "null" || json.Unmarshal(raw, &force) != nil {
				return nil, errors.New("force_reload must be boolean")
			}
		}
		return listReferences(fetch, cwd, force)
	case "client/attached":
		var attached bool
		if raw, ok := p["attached"]; !ok || string(raw) == "null" || json.Unmarshal(raw, &attached) != nil {
			return nil, errors.New("attached must be boolean")
		}
		return fetch("client/attached", map[string]any{"attached": attached})
	case "projects/create":
		return createProject(p, fetch)
	case "projects/delete":
		return deleteProject(p, fetch)
	case "threads/start":
		standalone := false
		if raw, ok := p["standalone"]; ok {
			if string(raw) == "null" || json.Unmarshal(raw, &standalone) != nil {
				return nil, errors.New("standalone must be boolean")
			}
		}
		if standalone {
			if _, ok := p["workspace"]; ok {
				return nil, errors.New("standalone cannot specify workspace")
			}
			if _, ok := p["project_id"]; ok {
				return nil, errors.New("standalone cannot specify project_id")
			}
			var err error
			cwd, err = hoststate.StandaloneDir()
			if err != nil {
				return nil, err
			}
		}
		params := map[string]any{"cwd": cwd}
		if standalone {
			params["projectId"] = nil
		}
		if raw, ok := p["project_id"]; ok {
			var project string
			if json.Unmarshal(raw, &project) != nil || !validProjectText(project) {
				return nil, errors.New("invalid project_id")
			}
			params["projectId"] = project
		}
		if raw, ok := p["permission_mode"]; ok {
			var mode string
			if json.Unmarshal(raw, &mode) != nil {
				return nil, errors.New("invalid permission_mode")
			}
			switch mode {
			case "host-default":
			case "read-only", "workspace-write", "full-access":
				params["sandbox"] = mode
				params["approvalPolicy"] = "on-request"
				params["approvalsReviewer"] = "user"
				if mode == "full-access" {
					params["sandbox"] = "danger-full-access"
					params["approvalPolicy"] = "never"
				}
			default:
				return nil, errors.New("invalid permission_mode")
			}
		}
		if raw, ok := p["model"]; ok {
			var model string
			if json.Unmarshal(raw, &model) != nil || strings.TrimSpace(model) == "" || len(model) > 256 || strings.ContainsAny(model, "\r\n\x00") {
				return nil, errors.New("model must be a nonempty single-line string up to 256 bytes")
			}
			params["model"] = model
		}
		if standalone {
			if err := os.MkdirAll(cwd, 0700); err != nil {
				return nil, err
			}
		}
		raw, err := fetch("thread/start", params)
		if err != nil {
			return nil, err
		}
		result, err := projectSession(raw)
		if err != nil || result.Thread.ID == "" {
			return nil, errors.New("invalid thread response")
		}
		if result.Thread.Cwd != cwd {
			return nil, errors.New("thread outside workspace")
		}
		return result, nil
	case "threads/mode", "threads/status":
		var id string
		if json.Unmarshal(p["thread_id"], &id) != nil || id == "" {
			return nil, errors.New("thread_id is required")
		}
		if cmd.Method == "threads/status" {
			if raw, ok := p["force_reload"]; ok && string(raw) != "null" {
				var force bool
				if json.Unmarshal(raw, &force) != nil {
					return nil, errors.New("force_reload must be a boolean")
				}
			}
		}
		params := map[string]any{"threadId": id}
		if cmd.Method == "threads/mode" {
			var mode, model, effort string
			if json.Unmarshal(p["mode"], &mode) != nil || (mode != "plan" && mode != "default") {
				return nil, errors.New("invalid collaboration mode")
			}
			if json.Unmarshal(p["model"], &model) != nil || strings.TrimSpace(model) == "" || len(model) > 256 || strings.ContainsAny(model, "\r\n\x00") {
				return nil, errors.New("invalid model")
			}
			if raw, ok := p["effort"]; ok {
				if json.Unmarshal(raw, &effort) != nil || strings.TrimSpace(effort) == "" || len(effort) > 64 || strings.ContainsAny(effort, "\r\n\x00") {
					return nil, errors.New("invalid reasoning effort")
				}
			}
			params["mode"], params["model"], params["effort"] = mode, model, effort
		}
		metadata, err := fetch("thread/read", map[string]any{"threadId": id, "includeTurns": false})
		if err != nil {
			return nil, err
		}
		var source struct {
			Thread Thread `json:"thread"`
		}
		if json.Unmarshal(metadata, &source) != nil || source.Thread.ID != id {
			return nil, errors.New("invalid thread response")
		}
		if source.Thread.Cwd != cwd {
			return nil, errors.New("thread outside workspace")
		}
		if source.Thread.Status != nil && source.Thread.Status.Type == "notLoaded" {
			return nil, ErrSessionNotOwned
		}
		method := "modex/thread/status"
		if cmd.Method == "threads/mode" {
			method = "modex/thread/mode"
		}
		raw, err := fetch(method, params)
		if err != nil {
			return nil, err
		}
		var result struct {
			Session    sessionResult   `json:"session"`
			TokenUsage json.RawMessage `json:"token_usage"`
		}
		if json.Unmarshal(raw, &result) != nil || result.Session.Thread.ID != id {
			return nil, errors.New("invalid session response")
		}
		result.Session.Thread = source.Thread
		if cmd.Method == "threads/mode" {
			return result.Session, nil
		}
		var limits any
		if raw, err := fetch("account/rateLimits/read", map[string]any{}); err == nil {
			limits = safeRateLimits(raw)
		}
		return map[string]any{"session": result.Session, "token_usage": result.TokenUsage, "rate_limits": limits}, nil
	case "status":
		raw, err := fetch("config/read", map[string]any{"cwd": cwd, "includeLayers": false})
		if err != nil {
			return nil, err
		}
		summary, err := diagnostic.Summarize(raw)
		if err != nil {
			return nil, err
		}
		return map[string]any{"workspace": cwd, "config": summary}, nil
	case "models/list", "projects/list":
		limit := 100
		if raw, ok := p["limit"]; ok {
			if json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > 100 {
				return nil, errors.New("invalid model limit")
			}
		}
		params := map[string]any{"limit": limit, "includeHidden": false}
		if raw, ok := p["cursor"]; ok {
			var cursor string
			if string(raw) == "null" || json.Unmarshal(raw, &cursor) != nil || len(cursor) > 4096 {
				return nil, errors.New("invalid model cursor")
			}
			if cursor != "" {
				params["cursor"] = cursor
			}
		}
		if cmd.Method == "projects/list" {
			delete(params, "includeHidden")
			raw, err := fetch("project/list", params)
			if err != nil {
				return nil, err
			}
			var page struct {
				Data []projectEntry `json:"data"`
				Next *string        `json:"nextCursor"`
			}
			if json.Unmarshal(raw, &page) != nil || page.Data == nil {
				return nil, errors.New("invalid project list response")
			}
			return struct {
				Data []projectEntry `json:"data"`
				Next *string        `json:"next_cursor"`
			}{page.Data, page.Next}, nil
		}
		raw, err := fetch("model/list", params)
		if err != nil {
			return nil, err
		}
		var page struct {
			Data []modelEntry `json:"data"`
			Next *string      `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &page) != nil || page.Data == nil {
			return nil, errors.New("invalid model list response")
		}
		return struct {
			Data []modelEntry `json:"data"`
			Next *string      `json:"next_cursor"`
		}{page.Data, page.Next}, nil
	case "threads/list":
		limit := 20
		cursor := ""
		if v, ok := p["limit"]; ok {
			if json.Unmarshal(v, &limit) != nil || limit < 1 || limit > 100 {
				return nil, errors.New("limit must be an integer from 1 to 100")
			}
		}
		if v, ok := p["cursor"]; ok {
			if string(v) == "null" || json.Unmarshal(v, &cursor) != nil {
				return nil, errors.New("cursor must be a string")
			}
		}
		all := false
		if raw, ok := p["all_workspaces"]; ok {
			if string(raw) == "null" || json.Unmarshal(raw, &all) != nil {
				return nil, errors.New("all_workspaces must be boolean")
			}
		}
		archived := false
		if raw, ok := p["archived"]; ok {
			if string(raw) == "null" || json.Unmarshal(raw, &archived) != nil {
				return nil, errors.New("archived must be boolean")
			}
		}
		params := map[string]any{"archived": archived, "limit": limit, "modelProviders": []string{}, "sourceKinds": []string{"cli", "vscode", "appServer"}, "sortKey": "updated_at"}
		if !all {
			params["cwd"] = cwd
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := fetch("thread/list", params)
		if err != nil {
			return nil, err
		}
		var page struct {
			Data []threadListItem `json:"data"`
			Next *string          `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &page) != nil || page.Data == nil {
			return nil, errors.New("invalid thread list response")
		}
		for _, thread := range page.Data {
			if !all && thread.Cwd != cwd {
				return nil, errors.New("thread outside workspace")
			}
		}
		for i := range page.Data {
			page.Data[i].Preview = safePreview(page.Data[i].Preview)
			page.Data[i].Name = safePreview(page.Data[i].Name)
		}
		return struct {
			Data []threadListItem `json:"data"`
			Next *string          `json:"next_cursor"`
		}{page.Data, page.Next}, nil
	case "turn/interrupt":
		var id, turn string
		for key, dest := range map[string]*string{"thread_id": &id, "turn_id": &turn} {
			if json.Unmarshal(p[key], dest) != nil || strings.TrimSpace(*dest) == "" || len(*dest) > 256 || strings.ContainsAny(*dest, "\r\n\x00") {
				return nil, errors.New("thread_id and turn_id must be nonempty single-line strings")
			}
		}
		raw, err := fetch("thread/read", map[string]any{"threadId": id, "includeTurns": false})
		if err != nil {
			return nil, err
		}
		var metadata struct {
			Thread Thread `json:"thread"`
		}
		if json.Unmarshal(raw, &metadata) != nil || metadata.Thread.ID != id {
			return nil, errors.New("invalid thread response")
		}
		if metadata.Thread.Cwd != cwd {
			return nil, errors.New("thread outside workspace")
		}
		return fetch("turn/interrupt", map[string]any{"threadId": id, "turnId": turn})
	case "turn/start", "turn/steer":
		var id, text, turn string
		if json.Unmarshal(p["thread_id"], &id) != nil || id == "" {
			return nil, errors.New("thread_id is required")
		}
		if cmd.Method == "turn/steer" && (json.Unmarshal(p["turn_id"], &turn) != nil || strings.TrimSpace(turn) == "" || len(turn) > 256 || strings.ContainsAny(turn, "\r\n\x00")) {
			return nil, errors.New("turn_id must be a nonempty single-line string")
		}
		if string(p["text"]) == "null" || json.Unmarshal(p["text"], &text) != nil {
			return nil, errors.New("text must be a string")
		}
		input, err := turnInput(text, p["attachments"])
		if err != nil {
			return nil, err
		}
		var model string
		if raw, ok := p["model"]; ok {
			if json.Unmarshal(raw, &model) != nil || strings.TrimSpace(model) == "" || len(model) > 256 || strings.ContainsAny(model, "\r\n\x00") {
				return nil, errors.New("model must be a nonempty single-line string up to 256 bytes")
			}
		}
		var effort string
		if raw, ok := p["effort"]; ok {
			if json.Unmarshal(raw, &effort) != nil || strings.TrimSpace(effort) == "" || len(effort) > 64 || strings.ContainsAny(effort, "\r\n\x00") {
				return nil, errors.New("invalid reasoning effort")
			}
		}
		raw, err := fetch("thread/read", map[string]any{"threadId": id, "includeTurns": false})
		if err != nil {
			return nil, err
		}
		var metadata struct {
			Thread Thread `json:"thread"`
		}
		if json.Unmarshal(raw, &metadata) != nil || metadata.Thread.ID != id {
			return nil, errors.New("invalid thread response")
		}
		if metadata.Thread.Cwd != cwd {
			return nil, errors.New("thread outside workspace")
		}
		input, err = appendReferences(fetch, cwd, input, p["references"])
		if err != nil {
			return nil, err
		}
		if turn != "" {
			target := map[string]any{"threadId": id, "expectedTurnId": turn, "input": input}
			raw, err := call(ctx, "turn/steer", target, emit)
			var rejection *diagnostic.RPCError
			if errors.As(err, &rejection) && rejection.SteerTarget() != "" && rejection.SteerTarget() != turn {
				target["expectedTurnId"] = rejection.SteerTarget()
				rejection = nil
				raw, err = call(ctx, "turn/steer", target, emit)
			}
			// Codex CLI starts a fresh turn only after the native API confirms there is no active turn.
			if !errors.As(err, &rejection) || rejection.Category() != "no_active_turn_to_steer" {
				return raw, safeError(err)
			}
			if admitter, ok := hooks.(interface{ AdmitAutoTurn() (func(), error) }); ok && admitter != nil {
				releaseFallback, admitErr := admitter.AdmitAutoTurn()
				if admitErr != nil {
					return nil, admitErr
				}
				defer releaseFallback()
			}
		}
		var beforeEv execution.TurnEvent
		beforeStarted := false
		if hooks != nil {
			beforeEv = execution.TurnEvent{
				ThreadID:  id,
				Runtime:   "codex",
				Workspace: metadata.Thread.Cwd,
				Summary:   firstInputText(input),
			}
			if err := hooks.BeforeTurnStart(ctx, beforeEv); err != nil {
				return nil, err
			}
			beforeStarted = true
		}
		params := map[string]any{"threadId": id, "input": input}
		if model != "" {
			params["model"] = model
		}
		if effort != "" {
			params["effort"] = effort
		}
		res, err := fetch("turn/start", params)
		if err != nil && beforeStarted {
			if canceller, ok := hooks.(execution.PendingTurnCanceller); ok && canceller != nil {
				canceller.CancelBeforeStart(beforeEv)
			}
		}
		return res, err
	case "decision/respond":
		var id string
		if json.Unmarshal(p["decision_id"], &id) != nil || id == "" {
			return nil, errors.New("decision_id is required")
		}
		if len(p["result"]) == 0 || string(p["result"]) == "null" {
			return nil, errors.New("result is required")
		}
		return fetch("decision/respond", map[string]any{"decisionId": id, "result": json.RawMessage(p["result"])})
	default:
		var id string
		if json.Unmarshal(p["thread_id"], &id) != nil || id == "" {
			return nil, errors.New("thread_id is required")
		}

		include := false
		if raw, ok := p["include_turns"]; ok {
			if string(raw) == "null" || json.Unmarshal(raw, &include) != nil {
				return nil, errors.New("include_turns must be boolean")
			}
		}
		pageLimit, pageCursor, err := historyPageOptions(p, include)
		if err != nil {
			return nil, err
		}
		if include {
			var raw json.RawMessage
			var nextCursor, revision string
			if pageLimit > 0 {
				raw, nextCursor, revision, err = fetchHistoryPage(fetch, cwd, id, pageLimit, pageCursor)
			} else {
				raw, err = fetch("thread/read", map[string]any{"threadId": id, "includeTurns": true})
			}
			if err != nil {
				return nil, err
			}
			var response struct {
				Thread struct {
					Thread
					Turns []struct {
						turnMetadata
						Items []struct {
							toolActivity
							nativeAgentActivity
							ID        string          `json:"id"`
							Command   string          `json:"command"`
							Cwd       string          `json:"cwd"`
							Status    string          `json:"status"`
							Output    string          `json:"aggregatedOutput"`
							ExitCode  *int            `json:"exitCode"`
							Type      string          `json:"type"`
							Text      string          `json:"text"`
							Summary   []string        `json:"summary"`
							Content   json.RawMessage `json:"content"`
							Questions []struct {
								Title   string   `json:"title"`
								Options []string `json:"options,omitempty"`
							} `json:"questions"`
						} `json:"items"`
					} `json:"turns"`
				} `json:"thread"`
			}
			if json.Unmarshal(raw, &response) != nil || response.Thread.ID != id {
				return nil, errors.New("invalid thread response")
			}
			if response.Thread.Cwd != cwd {
				return nil, errors.New("thread outside workspace")
			}
			messages := []map[string]any{}
			active := response.Thread.Status != nil && response.Thread.Status.Type == "active"
			outputBudget := 1024 * 1024
			for _, turn := range response.Thread.Turns {
				first := len(messages)
				if turn.Status == "inProgress" {
					active = true
				}
				for _, item := range turn.Items {
					if isAgentActivity(item.Type) {
						activity := item.nativeAgentActivity.project(item.ID, item.Type, item.Status)
						if len(activity.Targets) > 0 {
							messages = append(messages, map[string]any{"id": item.ID, "role": "agent_activity", "activity_item": activity})
						}
						continue
					}
					if item.Type == "commandExecution" {
						output := item.Output
						limit := min(65536, outputBudget)
						if len(output) > limit {
							output = strings.ToValidUTF8(output[:limit], "") + "\n[Output truncated; view full log on host]"
						}
						outputBudget -= min(len(item.Output), limit)
						message := map[string]any{"id": item.ID, "role": "command", "text": output, "command": item.Command, "cwd": item.Cwd, "status": item.Status, "exit_code": item.ExitCode}
						if len(item.CommandActions) > 0 {
							message["activity_item"] = toolActivity{CommandActions: item.CommandActions}
						}
						messages = append(messages, message)
						continue
					}
					if item.Type == "webSearch" || item.Type == "fileChange" {
						role, status := "web", "completed"
						if item.Type == "fileChange" {
							role, status = "file_change", item.Status
						}
						messages = append(messages, map[string]any{"id": item.ID, "role": role, "status": status, "activity_item": item.toolActivity.boundChanges(&outputBudget)})
						continue
					}
					role, text, displayText := "", "", ""
					attachments := []map[string]string{}
					switch item.Type {
					case "userMessage":
						role = "user"
						var content []struct {
							Type string `json:"type"`
							Text string `json:"text"`
							Path string `json:"path"`
						}
						if json.Unmarshal(item.Content, &content) != nil {
							return nil, errors.New("invalid user message content")
						}
						for _, part := range content {
							if part.Type == "text" {
								if index := strings.LastIndex(part.Text, "Attached files selected by the user (JSON paths):\n"); index >= 0 && len(historyFileReferences(part.Text[index:])) > 0 {
									text += part.Text[:index]
									displayText += part.Text[:index]
									files := historyFileReferences(part.Text[index:])
									for _, file := range files {
										attachments = append(attachments, file)
										text += "\n[File: " + file["name"] + "]"
									}
								} else {
									text += part.Text
									displayText += part.Text
								}
							} else if part.Type == "localImage" {
								text += "\n[Image: " + filepath.Base(part.Path) + "]"
								if filepath.IsAbs(part.Path) {
									attachments = append(attachments, map[string]string{"path": part.Path, "name": filepath.Base(part.Path), "kind": "image"})
								} else {
									displayText += "\n[Image: " + filepath.Base(part.Path) + "]"
								}
							} else if part.Type == "image" {
								text += "\n[Image]"
								displayText += "\n[Image]"
							}
						}
					case "reasoning":
						role = "reasoning"
						text = strings.Join(item.Summary, "\n\n")
						if len(text) > 65536 {
							text = strings.ToValidUTF8(text[:65536], "") + "\n[Summary truncated]"
						}
						displayText = text
					case "plan":
						role = "plan"
						text = item.Text
						displayText = item.Text
					case "agentMessage":
						role = "assistant"
						text = item.Text
						displayText = item.Text
					}
					if role != "" && (text != "" || role == "assistant" && len(item.Questions) > 0) {
						message := map[string]any{"id": item.ID, "role": role, "text": text, "display_text": displayText, "attachments": attachments}
						if role == "assistant" && len(item.Questions) > 0 {
							message["questions"] = item.Questions
						}
						if role == "plan" {
							state, stateErr := fetch("modex/plan/state", map[string]any{"threadId": id, "turnId": turn.ID, "itemId": item.ID})
							if stateErr == nil {
								var handled struct {
									Handled bool `json:"handled"`
								}
								if json.Unmarshal(state, &handled) == nil {
									message["plan_handled"] = handled.Handled
								}
							}
						}
						messages = append(messages, message)
					}
				}
				for _, message := range messages[first:] {
					turn.project(message)
				}
			}
			activeID := ""
			var activeElapsedMs *int64
			nowSec := time.Now().Unix()
			for _, turn := range response.Thread.Turns {
				if turn.Status == "inProgress" {
					activeID = turn.ID
					if turn.StartedAt != nil && *turn.StartedAt >= 0 && *turn.StartedAt <= nowSec {
						elapsed := (nowSec - *turn.StartedAt) * 1000
						activeElapsedMs = &elapsed
					}
				}
			}
			result := map[string]any{"thread": response.Thread.Thread, "messages": messages}
			phase := execution.PhaseIdle
			if active {
				phase = execution.PhaseWorking
			}
			execution.AnnotateReadResult(result, active, activeID, activeElapsedMs, phase)
			if pageLimit > 0 {
				result["next_cursor"] = nextCursor
				result["history_revision"] = revision
			}
			return result, nil
		}
		read := func(method string, params any) (Thread, error) {
			raw, err := fetch(method, params)
			if err != nil {
				return Thread{}, err
			}
			var r struct {
				Thread Thread `json:"thread"`
			}
			if json.Unmarshal(raw, &r) != nil || r.Thread.ID != id {
				return Thread{}, errors.New("invalid thread response")
			}
			if r.Thread.Cwd != cwd {
				return Thread{}, errors.New("thread outside workspace")
			}
			return r.Thread, nil
		}
		thread, err := read("thread/read", map[string]any{"threadId": id, "includeTurns": false})
		if err != nil {
			return nil, err
		}
		if cmd.Method == "threads/takeover" {
			if _, err := fetch("client/takeover", map[string]any{"threadId": id}); err != nil {
				return nil, err
			}
		}
		if cmd.Method == "threads/resume" || cmd.Method == "threads/takeover" {
			params := map[string]any{"threadId": id, "excludeTurns": true}
			if _, explicit := p["workspace"]; explicit {
				params["cwd"] = cwd
			}
			raw, err := fetch("thread/resume", params)
			if err != nil {
				return nil, err
			}
			result, err := projectSession(raw)
			if err != nil || result.Thread.ID != id {
				return nil, errors.New("invalid thread response")
			}
			if result.Thread.Cwd != cwd {
				return nil, errors.New("thread outside workspace")
			}
			return result, nil
		}
		return map[string]any{"thread": thread}, nil
	}
}

func Serve(ctx context.Context, in io.Reader, out io.Writer, cwd string, call Caller) error {
	return ServeEvents(ctx, in, out, cwd, func(ctx context.Context, method string, params any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		return call(ctx, method, params)
	})
}

func ServeEvents(ctx context.Context, in io.Reader, out io.Writer, cwd string, call EventCaller) error {
	return ServeCommands(ctx, in, out, func(ctx context.Context, cmd Command, emit func(string, json.RawMessage)) (any, error) {
		return HandleEvents(ctx, cwd, cmd, call, emit)
	})
}

func ServeCommands(ctx context.Context, in io.Reader, out io.Writer, handler CommandHandler) error {
	return ServeCommandsWithBackground(ctx, in, out, handler, nil)
}

// ServeCommandsWithBackground prepares opted-in commands in ordinary queue order.
// A prepared command runs in the single background slot, or with available=false on saturation.
func ServeCommandsWithBackground(ctx context.Context, in io.Reader, out io.Writer, handler CommandHandler, prepare func(Command) func(context.Context, bool) (any, error)) error {
	var slotted func(Command) (string, func(context.Context, bool) (any, error))
	if prepare != nil {
		slotted = func(cmd Command) (string, func(context.Context, bool) (any, error)) {
			return "", prepare(cmd)
		}
	}
	return ServeCommandsWithBackgroundSlots(ctx, in, out, handler, slotted)
}

const maxDiscoverySlotWaiters = 4

// discoverySlotWaitTimeout bounds how long a concurrent discovery refresh waits
// for an in-flight scan of the same runtime slot before degrading to cached rows.
var discoverySlotWaitTimeout = 1500 * time.Millisecond

// ServeCommandsWithBackgroundSlots behaves like ServeCommandsWithBackground,
// giving each returned slot key its own capacity-1 concurrency slot so
// independent agent runtimes (e.g. Antigravity and OpenCode) never contend.
func ServeCommandsWithBackgroundSlots(ctx context.Context, in io.Reader, out io.Writer, handler CommandHandler, prepare func(Command) (string, func(context.Context, bool) (any, error))) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	var outputMu sync.Mutex
	var outputErr error
	write := func(response []byte) {
		outputMu.Lock()
		defer outputMu.Unlock()
		if outputErr == nil {
			_, outputErr = out.Write(append(response, '\n'))
		}
	}
	emit := func(method string, params json.RawMessage) {
		if response, err := EncodeEvent(method, params); err == nil {
			write(response)
		}
	}
	respond := func(cmd Command, result any, err error) {
		var response []byte
		if err == nil {
			response, err = EncodeResult(cmd.ID, result)
		}
		if err != nil {
			response, _ = EncodeError(cmd.ID, err.Error())
		}
		write(response)
	}
	handle := func(cmd Command) {
		result, err := handler(ctx, cmd, emit)
		respond(cmd, result, err)
	}
	// Stop and decision replies must reach Codex even while an ordinary RPC is pending.
	commands := make(chan Command, 64)
	done := make(chan struct{})
	var background sync.WaitGroup
	type backgroundSlotState struct {
		slot    chan struct{}
		waiters chan struct{}
	}
	backgroundSlots := map[string]*backgroundSlotState{}
	slotFor := func(key string) *backgroundSlotState {
		if st, ok := backgroundSlots[key]; ok {
			return st
		}
		if len(backgroundSlots) >= 8 {
			if fallback, ok := backgroundSlots[""]; ok {
				return fallback
			}
			st := &backgroundSlotState{
				slot:    make(chan struct{}, 1),
				waiters: make(chan struct{}, maxDiscoverySlotWaiters),
			}
			backgroundSlots[""] = st
			return st
		}
		st := &backgroundSlotState{
			slot:    make(chan struct{}, 1),
			waiters: make(chan struct{}, maxDiscoverySlotWaiters),
		}
		backgroundSlots[key] = st
		return st
	}
	var checks sync.WaitGroup
	checkSlots := make(chan struct{}, 3)
	storageSlots := make(chan struct{}, 4)
	termSlots := make(chan struct{}, 8)
	readSlots := make(chan struct{}, 6)
	resumeDone := make(map[string]chan struct{})
	activeResume := func(tid string) <-chan struct{} {
		if tid == "" {
			return nil
		}
		ch := resumeDone[tid]
		if ch == nil {
			return nil
		}
		select {
		case <-ch:
			delete(resumeDone, tid)
			return nil
		default:
			return ch
		}
	}
	pruneResumes := func() {
		if len(resumeDone) <= 64 {
			return
		}
		for k, ch := range resumeDone {
			select {
			case <-ch:
				delete(resumeDone, k)
			default:
			}
		}
	}
	go func() {
		defer close(done)
		for cmd := range commands {
			if cmd.Method == "agents/list" || cmd.Method == "threads/status" || cmd.Method == "accounts/list" || cmd.Method == "orchestrator/config/get" || cmd.Method == "accounts/login/start" || cmd.Method == "orchestrator/run/list" || cmd.Method == "orchestrator/run/get" {
				var prev <-chan struct{}
				if cmd.Method == "threads/status" {
					prev = activeResume(commandThreadID(cmd.Params))
				}
				select {
				case checkSlots <- struct{}{}:
					checks.Add(1)
					go func(c Command, wait <-chan struct{}) {
						defer checks.Done()
						defer func() { <-checkSlots }()
						if wait != nil {
							select {
							case <-wait:
							case <-ctx.Done():
								respond(c, nil, ctx.Err())
								return
							}
						}
						handle(c)
					}(cmd, prev)
				default:
					if prev != nil {
						select {
						case <-prev:
						case <-ctx.Done():
							respond(cmd, nil, ctx.Err())
							continue
						}
					}
					handle(cmd)
				}
				continue
			}
			if cmd.Method == "threads/resume" {
				tid := commandThreadID(cmd.Params)
				prev := activeResume(tid)
				select {
				case readSlots <- struct{}{}:
					cur := make(chan struct{})
					if tid != "" {
						resumeDone[tid] = cur
						pruneResumes()
					}
					checks.Add(1)
					go func(c Command, wait <-chan struct{}, doneCh chan struct{}) {
						defer checks.Done()
						defer func() { <-readSlots }()
						defer close(doneCh)
						if wait != nil {
							select {
							case <-wait:
							case <-ctx.Done():
								respond(c, nil, ctx.Err())
								return
							}
						}
						handle(c)
					}(cmd, prev, cur)
				default:
					respond(cmd, nil, errors.New("session read queue full; retry"))
				}
				continue
			}
			if cmd.Method == "threads/read" {
				prev := activeResume(commandThreadID(cmd.Params))
				select {
				case readSlots <- struct{}{}:
					checks.Add(1)
					go func(c Command, wait <-chan struct{}) {
						defer checks.Done()
						defer func() { <-readSlots }()
						if wait != nil {
							select {
							case <-wait:
							case <-ctx.Done():
								respond(c, nil, ctx.Err())
								return
							}
						}
						handle(c)
					}(cmd, prev)
				default:
					respond(cmd, nil, errors.New("session read queue full; retry"))
				}
				continue
			}
			if prev := activeResume(commandThreadID(cmd.Params)); prev != nil {
				select {
				case <-prev:
				case <-ctx.Done():
					respond(cmd, nil, ctx.Err())
					continue
				}
			}
			if prepare != nil {
				if slotKey, run := prepare(cmd); run != nil {
					st := slotFor(slotKey)
					select {
					case st.slot <- struct{}{}:
						background.Add(1)
						go func(s chan struct{}, c Command, fn func(context.Context, bool) (any, error)) {
							defer background.Done()
							defer func() { <-s }()
							result, err := fn(ctx, true)
							respond(c, result, err)
						}(st.slot, cmd, run)
					default:
						select {
						case st.waiters <- struct{}{}:
							waitTimeout := discoverySlotWaitTimeout
							background.Add(1)
							go func(state *backgroundSlotState, c Command, fn func(context.Context, bool) (any, error), timeout time.Duration) {
								defer background.Done()
								timer := time.NewTimer(timeout)
								defer timer.Stop()
								select {
								case state.slot <- struct{}{}:
									<-state.waiters
									defer func() { <-state.slot }()
									result, err := fn(ctx, true)
									respond(c, result, err)
								case <-timer.C:
									<-state.waiters
									result, err := fn(ctx, false)
									respond(c, result, err)
								case <-ctx.Done():
									<-state.waiters
									respond(c, nil, ctx.Err())
								}
							}(st, cmd, run, waitTimeout)
						default:
							result, err := run(ctx, false)
							respond(cmd, result, err)
						}
					}
					continue
				}
			}
			handle(cmd)
		}
	}()
	prioritySlots := make(chan struct{}, 4)
	var priority sync.WaitGroup
	for scanner.Scan() {
		cmd, err := DecodeCommand(scanner.Bytes())
		if err != nil {
			respond(cmd, nil, err)
			continue
		}
		if cmd.Method == "cli/agents/check" || IsWorkerReadMethod(cmd.Method) {
			select {
			case checkSlots <- struct{}{}:
				checks.Add(1)
				go func(c Command) { defer checks.Done(); defer func() { <-checkSlots }(); handle(c) }(cmd)
			default:
				respond(cmd, nil, errors.New("agent check queue full; request not dispatched"))
			}
			continue
		}
		if IsTermMethod(cmd.Method) {
			select {
			case termSlots <- struct{}{}:
				checks.Add(1)
				go func(c Command) { defer checks.Done(); defer func() { <-termSlots }(); handle(c) }(cmd)
			default:
				respond(cmd, nil, errors.New("terminal request queue full; retry"))
			}
			continue
		}
		if cmd.Method == "storage/status" || cmd.Method == "storage/cleanup" || cmd.Method == "host/update/check" || cmd.Method == "host/update/apply" || cmd.Method == "host/doctor" || cmd.Method == "snippets/list" || IsExtensionsMethod(cmd.Method) || IsGitReadMethod(cmd.Method) || IsWorktreeReadMethod(cmd.Method) {
			select {
			case storageSlots <- struct{}{}:
				checks.Add(1)
				go func(c Command) { defer checks.Done(); defer func() { <-storageSlots }(); handle(c) }(cmd)
			default:
				respond(cmd, nil, errors.New("maintenance request queue full; retry"))
			}
			continue
		}
		if cmd.Method == "supervisor/drain" {
			priority.Add(1)
			go func(c Command) { defer priority.Done(); handle(c) }(cmd)
			continue
		}
		if cmd.Method == "decision/respond" || cmd.Method == "turn/interrupt" || cmd.Method == "orchestrator/run/cancel" || cmd.Method == "workers/stop" {
			select {
			case prioritySlots <- struct{}{}:
				priority.Add(1)
				go func(c Command) { defer priority.Done(); defer func() { <-prioritySlots }(); handle(c) }(cmd)
			default:
				handle(cmd)
			}
			continue
		}
		select {
		case commands <- cmd:
		default:
			respond(cmd, nil, errors.New("command queue full; request not dispatched"))
		}
	}
	close(commands)
	<-done
	priority.Wait()
	checks.Wait()
	background.Wait()
	if err := scanner.Err(); err != nil {
		return err
	}
	outputMu.Lock()
	defer outputMu.Unlock()
	return outputErr
}

func commandThreadID(params json.RawMessage) string {
	if len(params) == 0 {
		return ""
	}
	var p struct {
		ThreadID      string `json:"thread_id"`
		CamelThreadID string `json:"threadId"`
	}
	if json.Unmarshal(params, &p) != nil {
		return ""
	}
	if p.ThreadID != "" {
		return p.ThreadID
	}
	return p.CamelThreadID
}
