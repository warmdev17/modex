package opencode

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/historycompact"
	"github.com/warmdev/modex/internal/hoststate"
)

// EventCaller mirrors bridge.EventCaller but speaks the OpenCode call seam.
type EventCaller func(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error)

// Caller is the event-free form used by Serve.
type Caller func(ctx context.Context, method string, params any) (json.RawMessage, error)

var unsupportedMethods = map[string]bool{
	"threads/goal/get":   true,
	"threads/goal/set":   true,
	"threads/goal/clear": true,
	"threads/archive":    true,
	"threads/unarchive":  true,
	"threads/delete":     true,
	"threads/fork":       true,
	"threads/takeover":   true,
	"plans/respond":      true,
	"projects/create":    true,
	"projects/delete":    true,
	"references/list":    true,
}

func Handle(ctx context.Context, cwd string, cmd bridge.Command, call Caller) (any, error) {
	return HandleEvents(ctx, cwd, cmd, func(ctx context.Context, method string, params any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		return call(ctx, method, params)
	}, nil)
}

// HandleEvents validates a Modex command and projects the OpenCode read
// surface into the same result shapes the Codex bridge returns.
func HandleEvents(ctx context.Context, cwd string, cmd bridge.Command, call EventCaller, emit func(string, json.RawMessage)) (any, error) {
	return handleEvents(ctx, cwd, cmd, call, emit, nil)
}

func handleEvents(ctx context.Context, cwd string, cmd bridge.Command, call EventCaller, emit func(string, json.RawMessage), synth *Synthesizer) (any, error) {
	if unsupportedMethods[cmd.Method] {
		return nil, fmt.Errorf("%s is unsupported by the opencode backend", cmd.Method)
	}
	p := map[string]json.RawMessage{}
	if len(cmd.Params) > 0 && string(cmd.Params) != "null" {
		if json.Unmarshal(cmd.Params, &p) != nil || p == nil {
			return nil, errors.New("params must be an object")
		}
	}
	allowed := map[string]bool{}
	switch cmd.Method {
	case "status":
	case "threads/list":
		allowed["all_workspaces"] = true
		allowed["archived"] = true
		allowed["limit"] = true
		allowed["cursor"] = true
	case "threads/start":
		allowed["standalone"] = true
		allowed["project_id"] = true
		allowed["model"] = true
		allowed["effort"] = true
		allowed["permission_mode"] = true
		allowed["workspace"] = true
	case "turn/start", "turn/steer":
		if cmd.Method == "turn/steer" {
			allowed["turn_id"] = true
		}
		allowed["references"] = true
		allowed["attachments"] = true
		allowed["thread_id"] = true
		allowed["text"] = true
		allowed["model"] = true
		allowed["effort"] = true
		allowed["workspace"] = true
	case "turn/interrupt":
		allowed["thread_id"] = true
		allowed["turn_id"] = true
		allowed["workspace"] = true
	case "decision/respond":
		allowed["decision_id"] = true
		allowed["result"] = true
	case "threads/read":
		allowed["workspace"] = true
		allowed["thread_id"] = true
		allowed["include_turns"] = true
		allowed["limit"] = true
		allowed["cursor"] = true
		allowed["after_cursor"] = true
		allowed["view"] = true
		allowed["include_prompt_index"] = true
	case "threads/turn_activity":
		allowed["workspace"] = true
		allowed["thread_id"] = true
		allowed["turn_id"] = true
	case "threads/resume":
		allowed["workspace"] = true
		allowed["thread_id"] = true
	case "threads/status":
		allowed["workspace"] = true
		allowed["thread_id"] = true
		allowed["force_reload"] = true
	case "threads/mode":
		allowed["workspace"] = true
		allowed["thread_id"] = true
		allowed["mode"] = true
		allowed["model"] = true
		allowed["effort"] = true
	case "threads/permissions":
		allowed["workspace"] = true
		allowed["thread_id"] = true
		allowed["profile"] = true
	case "threads/commands":
		allowed["workspace"] = true
		allowed["thread_id"] = true
	case "models/list":
		allowed["limit"] = true
		allowed["cursor"] = true
	case "projects/list":
		allowed["limit"] = true
	case "client/attached":
		allowed["attached"] = true
	default:
		return nil, fmt.Errorf("%s is unsupported by the opencode backend", cmd.Method)
	}
	for key := range p {
		if !allowed[key] {
			return nil, errors.New("unknown parameter")
		}
	}
	standalone := false
	if raw, ok := p["standalone"]; ok {
		var err error
		standalone, err = boolParam(raw, "standalone")
		if err != nil {
			return nil, err
		}
	}
	if raw, ok := p["workspace"]; ok {
		var workspace string
		if json.Unmarshal(raw, &workspace) != nil || (!(standalone && workspace == "") && !filepath.IsAbs(workspace)) || strings.ContainsAny(workspace, "\r\n\x00") || len(workspace) > 32768 {
			return nil, errors.New("workspace must be an absolute path")
		}
		if standalone && workspace != "" {
			return nil, errors.New("standalone cannot be combined with workspace")
		}
		if workspace != "" {
			cwd = workspace
		}
	}

	switch cmd.Method {
	case "status":
		// Info() proves the server is reachable; the result itself is not
		// forwarded, and raw config documents never leave the host.
		if _, err := call(ctx, callInfo, nil, emit); err != nil {
			return nil, err
		}
		docs, err := callInto[[]configDocument](ctx, call, callConfig, nil, emit)
		if err != nil {
			return nil, err
		}
		provider, model := resolveDefaultModel(docs)
		return map[string]any{
			"workspace": cwd,
			"config":    map[string]any{"provider": provider, "model": modelChoiceID(provider, model)},
		}, nil
	case "projects/list":
		if raw, ok := p["limit"]; ok {
			if _, err := limitParam(raw); err != nil {
				return nil, err
			}
		}
		projects, err := callInto[[]nativeProject](ctx, call, callProjects, nil, emit)
		if err != nil {
			return nil, err
		}
		duplicates := make(map[string][]string)
		for _, project := range projects {
			if filepath.IsAbs(project.Canonical) && len(project.roots()) != 0 {
				root := filepath.Clean(project.Canonical)
				duplicates[root] = append(duplicates[root], project.ID)
			}
		}
		hidden := make(map[string]bool)
		for _, ids := range duplicates {
			if len(ids) < 2 {
				continue
			}
			hasChats := false
			for _, id := range ids {
				sessions, err := callInto[[]session](ctx, call, callSessionList, map[string]any{"limit": 1, "project": id}, emit)
				if err != nil {
					return nil, err
				}
				hidden[id] = len(sessions) == 0
				hasChats = hasChats || len(sessions) != 0
			}
			if !hasChats {
				delete(hidden, ids[0])
			}
		}
		// The native endpoint returns a single bounded snapshot.
		data := make([]map[string]any, 0, len(projects))
		for _, project := range projects {
			roots := project.roots()
			if len(roots) == 0 || hidden[project.ID] {
				continue
			}
			name := safePreview(project.Name)
			if name == "" {
				name = safePreview(filepath.Base(roots[0]["path"]))
			}
			data = append(data, map[string]any{"id": project.ID, "name": name, "roots": roots})
		}
		return map[string]any{"data": data, "next_cursor": nil}, nil
	case "threads/list":
		limit := 20
		if raw, ok := p["limit"]; ok {
			parsed, err := limitParam(raw)
			if err != nil {
				return nil, err
			}
			limit = parsed
		}
		if raw, ok := p["cursor"]; ok {
			if _, err := cursorParam(raw); err != nil {
				return nil, err
			}
		}
		if raw, ok := p["all_workspaces"]; ok {
			if _, err := boolParam(raw, "all_workspaces"); err != nil {
				return nil, err
			}
		}
		if raw, ok := p["archived"]; ok {
			archived, err := boolParam(raw, "archived")
			if err != nil {
				return nil, err
			}
			if archived {
				return nil, errors.New("archived is unsupported by the opencode backend")
			}
		}
		sessions, err := callInto[[]session](ctx, call, callSessionList, map[string]any{"limit": limit}, emit)
		if err != nil {
			return nil, err
		}
		return projectSessionList(sessions), nil
	case "threads/start":
		var projectID string
		if raw, ok := p["project_id"]; ok && string(raw) != "null" {
			if standalone || len(p["workspace"]) == 0 || json.Unmarshal(raw, &projectID) != nil ||
				projectID == "" || len(projectID) > 256 || strings.ContainsAny(projectID, "\r\n\x00") {
				return nil, errors.New("project_id requires an explicit project workspace")
			}
			projects, err := callInto[[]nativeProject](ctx, call, callProjects, nil, emit)
			if err != nil {
				return nil, err
			}
			belongs := false
			for _, project := range projects {
				if project.ID == projectID {
					for _, root := range project.roots() {
						belongs = belongs || root["path"] == cwd
					}
				}
			}
			if !belongs {
				return nil, errors.New("workspace does not belong to the selected OpenCode project")
			}
		}
		var startPermRules []permissionRule
		if raw, ok := p["permission_mode"]; ok && string(raw) != "null" {
			var mode string
			if json.Unmarshal(raw, &mode) != nil {
				return nil, errors.New("invalid permission_mode")
			}
			profile, ok := startPermissionModeToProfile(mode)
			if !ok {
				return nil, errors.New("invalid permission_mode")
			}
			if rules, ok := profileToRuleset(profile); ok && len(rules) > 0 {
				startPermRules = rules
			}
		}
		modelID := ""
		if raw, ok := p["model"]; ok {
			parsed, err := modelParam(raw)
			if err != nil {
				return nil, err
			}
			modelID = parsed
		}
		effort := ""
		if raw, ok := p["effort"]; ok {
			parsed, err := effortParam(raw)
			if err != nil {
				return nil, err
			}
			effort = parsed
		}
		if standalone {
			var err error
			cwd, err = hoststate.StandaloneDir()
			if err != nil {
				return nil, err
			}
			if err := os.MkdirAll(cwd, 0700); err != nil {
				return nil, err
			}
		}
		model, err := resolveModelChoice(ctx, call, modelID, emit)
		if err != nil {
			return nil, err
		}
		params := map[string]any{"directory": cwd, "agent": ""}
		if model != nil {
			params["providerID"] = model.ProviderID
			params["modelID"] = model.ModelID
			if effort != "" {
				params["variant"] = effort
			}
		}
		if len(startPermRules) > 0 {
			params["permissions"] = startPermRules
		}
		created, err := callInto[session](ctx, call, callSessionCreate, params, emit)
		if err != nil {
			return nil, err
		}
		if created.ID == "" || created.Location.Directory != cwd || (projectID != "" && created.ProjectID != projectID) {
			return nil, errors.New("invalid thread response")
		}
		result := map[string]any{"thread": projectThread(created), "model": modelChoiceID(created.Model.ProviderID, created.Model.ID)}
		if variant := reportedEffort(created.Model.Variant); variant != "" {
			result["effort"] = variant
		}
		annotateSessionPermissions(result, created.Permissions, false)
		return result, nil
	case "turn/start", "turn/steer":
		id, err := requiredThreadID(p)
		if err != nil {
			return nil, err
		}
		var turn string
		if cmd.Method == "turn/steer" {
			if raw, ok := p["turn_id"]; !ok || json.Unmarshal(raw, &turn) != nil || strings.TrimSpace(turn) == "" || len(turn) > 256 || strings.ContainsAny(turn, "\r\n\x00") {
				return nil, errors.New("turn_id must be a nonempty single-line string up to 256 bytes")
			}
		}
		var text string
		rawText, ok := p["text"]
		if !ok || string(rawText) == "null" || json.Unmarshal(rawText, &text) != nil {
			return nil, errors.New("text must be a string")
		}
		if raw, ok := p["references"]; ok && string(raw) != "null" {
			var references []json.RawMessage
			if json.Unmarshal(raw, &references) != nil {
				return nil, errors.New("invalid references")
			}
			if len(references) > 0 {
				return nil, errors.New("references are unsupported by the opencode backend")
			}
		}
		var files []promptFile
		var confirmedAttachments []chatAttachment
		content := []map[string]string{{"type": "text", "text": text}}
		if raw, ok := p["attachments"]; ok && string(raw) != "null" {
			var attachments []struct {
				Path string `json:"path"`
				Kind string `json:"kind"`
			}
			if json.Unmarshal(raw, &attachments) != nil || len(attachments) > 32 {
				return nil, errors.New("invalid attachments")
			}
			for _, attachment := range attachments {
				attachment.Path = attachmentPath(attachment.Path)
				if !validAttachmentPath(attachment.Path) {
					return nil, errors.New("attachment path must be an absolute path")
				}
				if attachment.Kind != "" && attachment.Kind != "image" && attachment.Kind != "file" {
					return nil, errors.New("invalid attachment kind")
				}
				// Live v2 PromptInput.FileAttachment takes uri/name; MIME is
				// inferred by OpenCode and is not accepted in this body.
				path := filepath.ToSlash(attachment.Path)
				uri := url.URL{Scheme: "file", Path: path}
				if filepath.VolumeName(attachment.Path) != "" && !strings.HasPrefix(path, "/") {
					uri.Path = "/" + path
				}
				files = append(files, promptFile{URI: uri.String(), Name: filepath.Base(attachment.Path)})
				kind := attachment.Kind
				if kind == "" {
					kind = "file"
				}
				confirmedAttachments = append(confirmedAttachments, chatAttachment{Path: attachment.Path, Name: filepath.Base(attachment.Path), Kind: kind})
				if attachment.Kind == "image" {
					content = append(content, map[string]string{"type": "localImage", "path": attachment.Path})
				}
			}
		}
		modelID := ""
		if raw, ok := p["model"]; ok {
			parsed, err := modelParam(raw)
			if err != nil {
				return nil, err
			}
			modelID = parsed
		}
		effort := ""
		if raw, ok := p["effort"]; ok {
			parsed, err := effortParam(raw)
			if err != nil {
				return nil, err
			}
			effort = parsed
		}
		sess, err := readSession(ctx, call, id, cwd, emit)
		if err != nil {
			return nil, err
		}
		var model *modelRef
		if cmd.Method == "turn/start" || modelID != "" || effort != "" {
			model, err = resolveModelChoice(ctx, call, modelID, emit)
			if err != nil {
				return nil, err
			}
			if effort != "" && model == nil && sess.Model.ProviderID != "" && sess.Model.ID != "" {
				model = &modelRef{ProviderID: sess.Model.ProviderID, ModelID: sess.Model.ID}
			}
		}
		params := map[string]any{"sessionID": id, "text": text, "directory": cwd}
		matchedCommand := ""
		if token, args, ok := parseLeadingSlash(text); ok {
			if commands, err := callInto[[]nativeCommand](ctx, call, callCommands, map[string]any{"force": false}, emit); err == nil {
				for _, c := range commands {
					if strings.TrimPrefix(strings.TrimSpace(c.Name), "/") == token {
						matchedCommand = token
						params["command"] = token
						params["text"] = args
						break
					}
				}
			}
			if matchedCommand == "" {
				if skills, err := callInto[[]nativeSkill](ctx, call, callSkills, map[string]any{"force": false}, emit); err == nil {
					for _, sk := range skills {
						if strings.TrimPrefix(strings.TrimSpace(sk.ID), "/") == token {
							params["skills"] = []string{sk.ID}
							if args != "" {
								params["text"] = args
							}
							break
						}
					}
				}
			}
		}
		if turn != "" {
			params["turnID"] = turn
		}
		if len(files) > 0 {
			params["files"] = files
		}
		if model != nil {
			params["providerID"] = model.ProviderID
			params["modelID"] = model.ModelID
			if effort != "" {
				params["variant"] = effort
			}
		}
		raw, err := call(ctx, cmd.Method, params, emit)
		if err != nil {
			return nil, err
		}
		var result struct {
			UserMessageID string `json:"userMessageId"`
			Turn          struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"turn"`
		}
		if json.Unmarshal(raw, &result) != nil || result.Turn.ID == "" {
			return nil, errors.New("invalid turn response")
		}
		status := result.Turn.Status
		if status == "" {
			status = "inProgress"
		}
		if cmd.Method == "turn/start" && status == "completed" {
			if emit != nil {
				if started, err := json.Marshal(map[string]any{"threadId": id, "turn": map[string]any{"id": result.Turn.ID}}); err == nil {
					emit("turn/started", started)
				}
				if result.UserMessageID != "" {
					item := map[string]any{"id": result.UserMessageID, "type": "userMessage", "content": content}
					if len(confirmedAttachments) != 0 {
						item["attachments"] = confirmedAttachments
					}
					if event, err := json.Marshal(map[string]any{"threadId": id, "turnId": result.Turn.ID, "item": item}); err == nil {
						emit("item/completed", event)
					}
				}
				if matchedCommand != "" {
					ack := map[string]any{"id": result.Turn.ID + ":result", "type": "agentMessage", "text": "Ran /" + matchedCommand + "."}
					if event, err := json.Marshal(map[string]any{"threadId": id, "turnId": result.Turn.ID, "item": ack}); err == nil {
						emit("item/completed", event)
					}
				}
				if completed, err := json.Marshal(map[string]any{"threadId": id, "turn": map[string]any{"id": result.Turn.ID, "status": "completed"}}); err == nil {
					emit("turn/completed", completed)
				}
			}
			return map[string]any{"turn": map[string]any{"id": result.Turn.ID, "status": "completed"}}, nil
		}
		if emit != nil && result.UserMessageID != "" {
			item := map[string]any{"id": result.UserMessageID, "type": "userMessage", "content": content}
			if len(confirmedAttachments) != 0 {
				item["attachments"] = confirmedAttachments
			}
			event, err := json.Marshal(map[string]any{
				"threadId": id, "turnId": result.Turn.ID,
				"item": item,
			})
			if err != nil {
				return nil, err
			}
			emit("item/completed", event)
		}
		return map[string]any{"turn": map[string]any{"id": result.Turn.ID, "status": "inProgress"}}, nil
	case "turn/interrupt":
		id, err := requiredThreadID(p)
		if err != nil {
			return nil, err
		}
		var turn string
		if raw, ok := p["turn_id"]; !ok || json.Unmarshal(raw, &turn) != nil || strings.TrimSpace(turn) == "" || len(turn) > 256 || strings.ContainsAny(turn, "\r\n\x00") {
			return nil, errors.New("turn_id must be a nonempty single-line string up to 256 bytes")
		}
		if _, err := readSession(ctx, call, id, cwd, emit); err != nil {
			return nil, err
		}
		if _, err := call(ctx, callTurnInterrupt, map[string]any{"sessionID": id, "turnID": turn}, emit); err != nil {
			return nil, err
		}
		return map[string]any{}, nil
	case "decision/respond":
		var id string
		if raw, ok := p["decision_id"]; !ok || json.Unmarshal(raw, &id) != nil || id == "" || len(id) > 256 || strings.ContainsAny(id, "\r\n\x00") {
			return nil, errors.New("decision_id is required")
		}
		if len(p["result"]) == 0 || string(p["result"]) == "null" {
			return nil, errors.New("result is required")
		}
		raw, err := call(ctx, callDecisionRespond, map[string]any{"decisionID": id, "result": json.RawMessage(p["result"])}, emit)
		if err != nil {
			return nil, err
		}
		var result map[string]any
		if json.Unmarshal(raw, &result) != nil {
			return nil, errors.New("invalid decision response")
		}
		return result, nil
	case "threads/turn_activity":
		id, err := requiredThreadID(p)
		if err != nil {
			return nil, err
		}
		var turnID string
		if raw, ok := p["turn_id"]; !ok || json.Unmarshal(raw, &turnID) != nil || strings.TrimSpace(turnID) == "" {
			return nil, errors.New("turn_id is required")
		}
		turnID = strings.TrimSpace(turnID)
		if _, err := readSession(ctx, call, id, cwd, emit); err != nil {
			return nil, err
		}
		return fetchOpenCodeTurnActivity(ctx, call, id, cwd, turnID, emit)
	case "threads/read":
		id, err := requiredThreadID(p)
		if err != nil {
			return nil, err
		}
		include := false
		if raw, ok := p["include_turns"]; ok {
			include, err = boolParam(raw, "include_turns")
			if err != nil {
				return nil, err
			}
		}
		limit := 0
		hasLimit := false
		if raw, ok := p["limit"]; ok {
			limit, err = historyLimitParam(raw)
			if err != nil {
				return nil, err
			}
			hasLimit = true
		}
		cursor := ""
		_, hasCursor := p["cursor"]
		if raw, ok := p["cursor"]; ok {
			cursor, err = cursorParam(raw)
			if err != nil {
				return nil, err
			}
		}
		if cursor != "" && !hasLimit {
			return nil, errors.New("history cursor requires limit")
		}
		if hasLimit && !include {
			return nil, errors.New("history limit must be 1..50 with include_turns")
		}
		viewRaw, hasView := p["view"]
		idxRaw, hasIdx := p["include_prompt_index"]
		afterRaw, hasAfter := p["after_cursor"]
		view, includePromptIndex, _, err := historycompact.ParseReadOptions(viewRaw, idxRaw, afterRaw, hasView, hasIdx, hasAfter, hasCursor, hasLimit)
		if err != nil {
			return nil, err
		}
		thread, err := readSession(ctx, call, id, cwd, emit)
		if err != nil {
			return nil, err
		}
		if !include {
			return map[string]any{"thread": projectThread(thread)}, nil
		}
		messages, next, err := fetchMessages(ctx, call, id, limit, hasLimit, cursor, emit)
		if err != nil {
			return nil, err
		}
		entries, active, activeID := projectMessages(id, cwd, messages)
		phase := execution.PhaseIdle
		var children []session
		var busyChildren []session
		if thread.ParentID != "" {
			stampSubagentTurnID(entries)
			childStatus, _ := subagentStatusAndAction(thread, false)
			if subagentTerminal(childStatus) {
				active = false
				activeID = ""
			} else if cursor == "" && !active && sessionExternallyBusy(thread) {
				active = true
			}
			if active {
				activeID = subagentTurnID
				phase = execution.PhaseWorking
			}
		} else if cursor == "" {
			if fetched, cErr := callInto[[]session](ctx, call, callSessionChildren, map[string]any{"parentID": id}, emit); cErr == nil && len(fetched) > 0 {
				children = fetched
				busyChildren = busyChildSessions(children, cwd)
			}
			tracked := false
			if synth != nil {
				if turnID, running := synth.ActiveTurn(id); running {
					active, activeID = true, turnID
					tracked = true
					if _, waiting := synth.WaitingSubagents(id); waiting || (!sessionExternallyBusy(thread) && len(busyChildren) > 0) {
						phase = execution.PhaseWaitingSubagents
					} else {
						phase = execution.PhaseWorking
					}
				} else if turnID != "" {
					completedAt := synth.CompletedAt(id)
					wokeUp := sessionExternallyBusy(thread) && thread.Time.Busy != nil &&
						!completedAt.IsZero() && *thread.Time.Busy > completedAt.UnixMilli()
					terminalStatus := synth.TerminalStatus(id)
					if wokeUp {
						// Parent woke up autonomously after completing previous turn; fall through to untracked busy adoption.
					} else if len(busyChildren) > 0 && terminalStatus == "completed" {
						// Previous parent turn completed cleanly, yet a background child is still running:
						// expose a consistent oc-subwait:* active ID accepted by InterruptTurn and SteerTurn.
						active = true
						activeID = subagentWaitTurnID(busyChildren)
						phase = execution.PhaseWaitingSubagents
						tracked = true
					} else {
						active, activeID = false, ""
						tracked = true
					}
				}
			}
			if !tracked {
				if sessionExternallyBusy(thread) {
					active = true
					phase = execution.PhaseWorking
					if latest := latestPostIdleTurnAsc(messages); latest != "" {
						activeID = latest
					} else if thread.Time.Busy != nil && *thread.Time.Busy > 0 {
						activeID = fmt.Sprintf("oc-wake:%d", *thread.Time.Busy)
					} else if latest := latestUserTurnID(messages); latest != "external" {
						activeID = latest
					} else if activeID == "" {
						activeID = "external"
					}
				} else if len(busyChildren) > 0 {
					active = true
					phase = execution.PhaseWaitingSubagents
					if latest := latestUserTurnID(messages); latest != "external" {
						activeID = latest
					} else {
						activeID = subagentWaitTurnID(busyChildren)
					}
				} else if thread.Outcome != "" || thread.Time.Idle != nil || thread.Time.Busy != nil {
					active, activeID = false, ""
					phase = execution.PhaseIdle
				} else if active {
					phase = execution.PhaseWorking
				}
			}
			if !active || phase == execution.PhaseWaitingSubagents {
				settleOrphanedCommands(entries, thread.Outcome)
			}
		} else if active {
			phase = execution.PhaseWorking
		}
		if view == "compact" {
			entries = historycompact.CompactMapEntries(entries, activeID)
		}
		var subagentEntries []map[string]any
		if cursor == "" && thread.ParentID == "" && len(children) > 0 {
			parentRunning := active && phase != execution.PhaseWaitingSubagents
			subagentEntries = projectSubagentHistoryEntries(children, cwd, parentRunning, activeID)
			entries = append(entries, subagentEntries...)
		}
		result := map[string]any{
			"thread":   projectThread(thread),
			"messages": entries,
		}
		var elapsedPtr *int64
		if cursor == "" && active {
			if elapsed, ok := activeTurnElapsedMs(synth, id, thread); ok {
				v := elapsed
				elapsedPtr = &v
			} else if phase == execution.PhaseWaitingSubagents {
				if elapsed, ok := waitingSubagentElapsedMs(messages, busyChildren); ok {
					v := elapsed
					elapsedPtr = &v
				}
			} else if elapsed, ok := latestUserMessageElapsedMs(messages); ok {
				v := elapsed
				elapsedPtr = &v
			}
		}
		execution.AnnotateReadResult(result, active, activeID, elapsedPtr, phase)
		if hasLimit {
			// Android requires an opaque revision on every paged history read.
			rev := historyRevision(id, entries, active, phase)
			if view == "compact" {
				rev = "compact-v1:" + rev
			}
			result["history_revision"] = rev
		}
		if includePromptIndex {
			turns := historycompact.PartitionTurns(historycompact.MapEntriesToItems(entries))
			pidx := historycompact.BuildPromptIndex(turns, historycompact.DefaultMaxPromptIndex)
			for i := range pidx {
				pidx[i].Cursor = ""
			}
			result["prompt_index"] = pidx
		}
		if next != "" {
			result["next_cursor"] = next
			if hasLimit && thread.ParentID == "" && !hasUserEntry(entries) {
				if anchor := findOpenCodePromptAnchor(ctx, synth, call, id, next, limit, emit); anchor != nil {
					result["prompt_anchor"] = anchor
				}
			}
		} else if hasLimit || cursor != "" {
			result["next_cursor"] = nil
		}
		return result, nil
	case "threads/resume":
		id, err := requiredThreadID(p)
		if err != nil {
			return nil, err
		}
		thread, err := readSession(ctx, call, id, cwd, emit)
		if err != nil {
			return nil, err
		}
		result := map[string]any{"thread": projectThread(thread), "model": modelChoiceID(thread.Model.ProviderID, thread.Model.ID)}
		if variant := reportedEffort(thread.Model.Variant); variant != "" {
			result["effort"] = variant
		}
		annotateSessionPermissions(result, thread.Permissions, false)
		return result, nil
	case "threads/status":
		id, err := requiredThreadID(p)
		if err != nil {
			return nil, err
		}
		if raw, ok := p["force_reload"]; ok && string(raw) != "null" {
			if _, err := boolParam(raw, "force_reload"); err != nil {
				return nil, err
			}
		}
		thread, err := readSession(ctx, call, id, cwd, emit)
		if err != nil {
			return nil, err
		}
		var modes []primaryModeOption
		if agents, err := callInto[[]nativeAgent](ctx, call, callAgents, nil, emit); err == nil {
			modes = projectPrimaryModes(agents)
		}
		defaultAgent := ""
		if docs, err := callInto[[]configDocument](ctx, call, callConfig, nil, emit); err == nil {
			defaultAgent = resolveDefaultAgent(docs)
		}
		activeMode := resolveActivePrimaryAgent(thread.Agent, defaultAgent, modes)
		var lastTokens *tokenUsage
		if ctxMsgs, err := callInto[[]message](ctx, call, callSessionContext, map[string]any{"id": id}, emit); err == nil {
			lastTokens = latestContextTokens(ctxMsgs)
		}
		var contextWindow int64
		if thread.Model.ID != "" {
			if models, err := callInto[[]modelRef](ctx, call, callModels, nil, emit); err == nil {
				target := modelChoiceID(thread.Model.ProviderID, thread.Model.ID)
				for _, m := range models {
					if modelChoiceID(m.ProviderID, m.ModelID) == target && m.ContextWindow > 0 {
						contextWindow = m.ContextWindow
						break
					}
				}
			}
		}
		var usage any
		if u := projectTokenUsage(lastTokens, thread.Tokens, contextWindow); u != nil {
			usage = u
		}
		var limits any
		if rawLimits, err := callInto[*usageLimits](ctx, call, callUsageLimits, nil, emit); err == nil {
			if l := projectRateLimits(rawLimits); l != nil {
				limits = l
			}
		}
		return map[string]any{
			"session":     projectSessionObject(thread, activeMode, modes),
			"token_usage": usage,
			"rate_limits": limits,
		}, nil
	case "threads/mode":
		id, err := requiredThreadID(p)
		if err != nil {
			return nil, err
		}
		var mode string
		if raw, ok := p["mode"]; !ok || json.Unmarshal(raw, &mode) != nil || !validPrimaryAgentID(mode) {
			return nil, errors.New("invalid primary agent")
		}
		mode = strings.TrimSpace(mode)
		if raw, ok := p["model"]; ok && string(raw) != "null" {
			var model string
			if json.Unmarshal(raw, &model) != nil || len(model) > 256 || strings.ContainsAny(model, "\r\n\x00") {
				return nil, errors.New("invalid model")
			}
		}
		if raw, ok := p["effort"]; ok && string(raw) != "null" {
			var effort string
			if json.Unmarshal(raw, &effort) != nil || len(effort) > 64 || strings.ContainsAny(effort, "\r\n\x00") {
				return nil, errors.New("invalid reasoning effort")
			}
		}
		if synth != nil {
			if _, active := synth.ActiveTurn(id); active {
				return nil, errors.New("cannot change mode while a turn is active")
			}
		}
		current, err := readSession(ctx, call, id, cwd, emit)
		if err != nil {
			return nil, err
		}
		if sessionExternallyBusy(current) {
			return nil, errors.New("cannot change mode while a turn is active")
		}
		agents, err := callInto[[]nativeAgent](ctx, call, callAgents, nil, emit)
		if err != nil {
			return nil, err
		}
		modes := projectPrimaryModes(agents)
		allowedMode := false
		for _, m := range modes {
			if m.ID == mode {
				allowedMode = true
				break
			}
		}
		if !allowedMode {
			return nil, errors.New("invalid primary agent")
		}
		var chosenModel *nativeAgentModel
		for _, a := range agents {
			if !a.Hidden && (a.Mode == "primary" || a.Mode == "all") && strings.TrimSpace(a.ID) == mode {
				chosenModel = a.Model
				break
			}
		}
		if _, err := call(ctx, callSessionAgent, map[string]any{"id": id, "agent": mode}, emit); err != nil {
			return nil, err
		}
		// OpenCode's /agent endpoint switches the agent without overriding an existing
		// session.model; apply the agent's configured model when it pins one.
		if chosenModel != nil && chosenModel.ProviderID != "" && chosenModel.ID != "" {
			if _, err := call(ctx, callSessionModel, map[string]any{
				"id":         id,
				"providerID": chosenModel.ProviderID,
				"modelID":    chosenModel.ID,
				"variant":    reportedEffort(chosenModel.Variant),
			}, emit); err != nil {
				return nil, err
			}
		}
		updated, err := readSession(ctx, call, id, cwd, emit)
		if err != nil {
			return nil, err
		}
		activeMode := resolveActivePrimaryAgent(updated.Agent, mode, modes)
		return projectSessionObject(updated, activeMode, modes), nil
	case "threads/permissions":
		id, err := requiredThreadID(p)
		if err != nil {
			return nil, err
		}
		var selected string
		if raw, ok := p["profile"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &selected) != nil {
				return nil, errors.New("invalid permission profile")
			}
			selected = strings.TrimSpace(selected)
		}
		current, err := readSession(ctx, call, id, cwd, emit)
		if err != nil {
			return nil, err
		}
		if selected == "" {
			return map[string]any{"profiles": builtinPermissionProfiles()}, nil
		}
		rules, ok := profileToRuleset(selected)
		if !ok {
			return nil, errors.New("permission profile unavailable")
		}
		if synth != nil {
			if _, active := synth.ActiveTurn(id); active || synth.IsStarting(id) {
				return nil, errors.New("cannot change permissions while a turn or decision is active")
			}
		}
		if sessionExternallyBusy(current) {
			return nil, errors.New("cannot change permissions while a turn or decision is active")
		}
		if _, err := call(ctx, callSessionPermissions, map[string]any{
			"id":          id,
			"permissions": rules,
		}, emit); err != nil {
			return nil, err
		}
		updated, err := readSession(ctx, call, id, cwd, emit)
		if err != nil {
			return nil, err
		}
		var modes []primaryModeOption
		if agents, err := callInto[[]nativeAgent](ctx, call, callAgents, nil, emit); err == nil {
			modes = projectPrimaryModes(agents)
		}
		defaultAgent := ""
		if docs, err := callInto[[]configDocument](ctx, call, callConfig, nil, emit); err == nil {
			defaultAgent = resolveDefaultAgent(docs)
		}
		activeMode := resolveActivePrimaryAgent(updated.Agent, defaultAgent, modes)
		if emit != nil {
			if payload, err := json.Marshal(threadSettingsEvent(id, updated, activeMode)); err == nil {
				emit("thread/settings/updated", payload)
			}
		}
		return projectSessionObject(updated, activeMode, modes), nil
	case "threads/commands":
		id, err := requiredThreadID(p)
		if err != nil {
			return nil, err
		}
		if _, err := readSession(ctx, call, id, cwd, emit); err != nil {
			return nil, err
		}
		commands, cmdErr := callInto[[]nativeCommand](ctx, call, callCommands, map[string]any{"force": true}, emit)
		skills, skillErr := callInto[[]nativeSkill](ctx, call, callSkills, map[string]any{"force": true}, emit)
		entries, available := projectCommandsCatalog(commands, cmdErr == nil, skills, skillErr == nil)
		return map[string]any{
			"thread_id": id,
			"available": available,
			"commands":  entries,
		}, nil
	case "models/list":
		if raw, ok := p["limit"]; ok {
			if _, err := limitParam(raw); err != nil {
				return nil, err
			}
		}
		if raw, ok := p["cursor"]; ok {
			if _, err := cursorParam(raw); err != nil {
				return nil, err
			}
		}
		models, err := callInto[[]modelRef](ctx, call, callModels, nil, emit)
		if err != nil {
			return nil, err
		}
		return projectModelList(models), nil
	case "client/attached":
		attached, err := boolParam(p["attached"], "attached")
		if err != nil {
			return nil, err
		}
		// Route through the seam so the host can reset/replay pending decisions.
		raw, err := call(ctx, callClientAttached, map[string]any{"attached": attached}, emit)
		if err != nil {
			return nil, err
		}
		var result map[string]any
		if json.Unmarshal(raw, &result) != nil {
			return nil, errors.New("invalid attach response")
		}
		return result, nil
	}
	return nil, fmt.Errorf("%s is unsupported by the opencode backend", cmd.Method)
}

func callInto[T any](ctx context.Context, call EventCaller, method string, params any, emit func(string, json.RawMessage)) (T, error) {
	var value T
	raw, err := call(ctx, method, params, emit)
	if err != nil {
		return value, err
	}
	if len(raw) == 0 {
		return value, errors.New("empty opencode response")
	}
	if json.Unmarshal(raw, &value) != nil {
		return value, errors.New("invalid opencode response")
	}
	return value, nil
}

func readSession(ctx context.Context, call EventCaller, id, cwd string, emit func(string, json.RawMessage)) (session, error) {
	thread, err := callInto[session](ctx, call, callSessionRead, map[string]any{"id": id}, emit)
	if err != nil {
		return session{}, err
	}
	if thread.ID != id {
		return session{}, errors.New("invalid thread response")
	}
	if !sameWorkspaceDir(thread.Location.Directory, cwd) {
		return session{}, errors.New("thread outside workspace")
	}
	thread.Location.Directory = cwd
	return thread, nil
}

// fetchMessages mirrors the Codex history page: OpenCode is queried newest
// first, each page is reversed to chronological order, and cursor.next (which
// points toward older messages in desc order) becomes the Modex next_cursor.
func hasUserEntry(entries []map[string]any) bool {
	for _, e := range entries {
		if e["role"] == "user" {
			return true
		}
	}
	return false
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if len(s) <= maxBytes {
		return s
	}
	limit := maxBytes
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

func openCodePromptPreview(text string, attachments []chatAttachment) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	if collapsed != "" {
		return truncateUTF8Bytes(collapsed, 200)
	}
	for _, a := range attachments {
		if name := strings.TrimSpace(a.Name); name != "" {
			return truncateUTF8Bytes(name, 200)
		}
	}
	return "Previous prompt"
}

func findOpenCodePromptAnchor(ctx context.Context, synth *Synthesizer, call EventCaller, id, startCursor string, limit int, emit func(string, json.RawMessage)) map[string]any {
	const maxAnchorPages = 8
	if startCursor == "" || limit <= 0 {
		return nil
	}
	cacheKey := fmt.Sprintf("%s\x00%d\x00%s", id, limit, startCursor)
	if cached, ok := synth.lookupPromptAnchor(cacheKey); ok {
		return cached
	}
	if !synth.tryAcquireAnchorScan() {
		return nil
	}
	defer synth.releaseAnchorScan()

	subCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	seen := map[string]bool{}
	cur := startCursor
	for p := 0; p < maxAnchorPages && cur != ""; p++ {
		if seen[cur] {
			break
		}
		if subCtx.Err() != nil {
			return nil
		}
		seen[cur] = true
		pageCursor := cur
		msgs, nextCur, err := fetchMessages(subCtx, call, id, limit, true, pageCursor, emit)
		if err != nil {
			return nil
		}
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Type != "user" {
				continue
			}
			text := messageText(msgs[i])
			attachments := projectAttachments(msgs[i].Files)
			if text == "" && len(attachments) == 0 {
				continue
			}
			anchor := map[string]any{
				"id":      msgs[i].ID,
				"preview": openCodePromptPreview(text, attachments),
				"cursor":  pageCursor,
			}
			synth.storePromptAnchor(cacheKey, anchor)
			return anchor
		}
		cur = nextCur
	}
	synth.storePromptAnchor(cacheKey, nil)
	return nil
}

func fetchMessages(ctx context.Context, call EventCaller, id string, limit int, hasLimit bool, cursor string, emit func(string, json.RawMessage)) ([]message, string, error) {
	const maxPages = 32
	const maxMessages = 2000
	if hasLimit {
		page, err := callInto[messagePage](ctx, call, callSessionMessages, map[string]any{"id": id, "limit": limit, "order": "desc", "cursor": cursor}, emit)
		if err != nil {
			return nil, "", err
		}
		reverseMessages(page.Data)
		next := ""
		if page.Cursor.Next != nil {
			next = *page.Cursor.Next
		}
		return page.Data, next, nil
	}
	var all []message
	seen := map[string]bool{}
	next := ""
	for page := 0; page < maxPages; page++ {
		result, err := callInto[messagePage](ctx, call, callSessionMessages, map[string]any{"id": id, "order": "desc", "cursor": next}, emit)
		if err != nil {
			return nil, "", err
		}
		all = append(all, result.Data...)
		if result.Cursor.Next == nil || *result.Cursor.Next == "" {
			reverseMessages(all)
			return all, "", nil
		}
		if seen[*result.Cursor.Next] {
			return nil, "", errors.New("opencode message cursor did not advance")
		}
		seen[*result.Cursor.Next] = true
		next = *result.Cursor.Next
		if len(all) >= maxMessages {
			reverseMessages(all)
			return all, next, nil
		}
	}
	reverseMessages(all)
	return all, next, nil
}

func reverseMessages(messages []message) {
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
}

func settleOrphanedCommands(entries []map[string]any, outcome string) {
	settled := "interrupted"
	if outcome == "failed" || outcome == "error" {
		settled = "failed"
	}
	for _, entry := range entries {
		if entry["role"] == "command" && entry["status"] == "inProgress" {
			entry["status"] = settled
		}
	}
}

func latestPostIdleTurnAsc(messages []message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Type == "idle" {
			break
		}
		if m.Type == "user" || m.Type == "synthetic" {
			if m.Metadata.TurnID != "" {
				return m.Metadata.TurnID
			}
			if m.ID != "" {
				return m.ID
			}
		}
	}
	return ""
}

func latestUserTurnID(messages []message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Type == "user" || m.Type == "synthetic" {
			if m.Metadata.TurnID != "" {
				return m.Metadata.TurnID
			}
			if m.ID != "" {
				return m.ID
			}
		}
	}
	return "external"
}

// historyRevision is an opaque, content-addressed cache token. It is stable
// for identical pages and changes whenever the thread id, execution active/phase
// state, settled/projected entries (text, tool status/output, outcome, timing),
// or projected subagent status changes.
func historyRevision(threadID string, entries []map[string]any, active bool, phase execution.Phase) string {
	hash := sha256.New()
	// Bump the prefix when the projection changes so Android invalidates its
	// cached pages even if the upstream content is identical.
	hash.Write([]byte("opencode-history-v4\x00"))
	hash.Write([]byte(threadID))
	hash.Write([]byte{0})
	if active {
		hash.Write([]byte("active:1\x00"))
	} else {
		hash.Write([]byte("active:0\x00"))
	}
	hash.Write([]byte(string(phase)))
	hash.Write([]byte{0})
	for _, item := range entries {
		if raw, err := json.Marshal(item); err == nil {
			hash.Write(raw)
		}
		hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func requiredThreadID(p map[string]json.RawMessage) (string, error) {
	var id string
	raw, ok := p["thread_id"]
	if !ok || json.Unmarshal(raw, &id) != nil || strings.TrimSpace(id) == "" || len(id) > 256 || strings.ContainsAny(id, "\r\n\x00") {
		return "", errors.New("thread_id must be a nonempty single-line string up to 256 bytes")
	}
	return id, nil
}

func boolParam(raw json.RawMessage, name string) (bool, error) {
	var value bool
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &value) != nil {
		return false, fmt.Errorf("%s must be boolean", name)
	}
	return value, nil
}

func limitParam(raw json.RawMessage) (int, error) {
	var limit int
	if json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > 100 {
		return 0, errors.New("limit must be an integer from 1 to 100")
	}
	return limit, nil
}

// historyLimitParam mirrors bridge history paging (1..50).
func historyLimitParam(raw json.RawMessage) (int, error) {
	var limit int
	if json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > 50 {
		return 0, errors.New("history limit must be an integer from 1 to 50")
	}
	return limit, nil
}

func cursorParam(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var cursor string
	if json.Unmarshal(raw, &cursor) != nil || len(cursor) > 8192 || strings.ContainsAny(cursor, "\r\n\x00") {
		return "", errors.New("cursor must be a string")
	}
	return cursor, nil
}

func modelParam(raw json.RawMessage) (string, error) {
	var model string
	if json.Unmarshal(raw, &model) != nil || strings.TrimSpace(model) == "" || len(model) > 256 || strings.ContainsAny(model, "\r\n\x00") {
		return "", errors.New("model must be a nonempty single-line string up to 256 bytes")
	}
	return model, nil
}

func effortParam(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var effort string
	if json.Unmarshal(raw, &effort) != nil || strings.TrimSpace(effort) == "" || len(effort) > 64 || strings.ContainsAny(effort, "\r\n\x00") {
		return "", errors.New("invalid reasoning effort")
	}
	return strings.TrimSpace(effort), nil
}

func splitModel(model string) (provider, id string) {
	if slash := strings.Index(model, "/"); slash > 0 && slash < len(model)-1 {
		return model[:slash], model[slash+1:]
	}
	return "", model
}

// resolveModelChoice accepts either provider/model or a bare model id from the
// catalogue. An empty value means "use the session/default model".
func resolveModelChoice(ctx context.Context, call EventCaller, model string, emit func(string, json.RawMessage)) (*modelRef, error) {
	if model == "" {
		return nil, nil
	}
	provider, id := splitModel(model)
	if provider == "" {
		models, err := callInto[[]modelRef](ctx, call, callModels, nil, emit)
		if err != nil {
			return nil, err
		}
		for _, candidate := range models {
			if candidate.ModelID != id || candidate.ProviderID == "" {
				continue
			}
			if provider != "" && provider != candidate.ProviderID {
				return nil, errors.New("model is offered by multiple OpenCode providers; select a provider-qualified model")
			}
			provider = candidate.ProviderID
		}
	}
	if provider == "" {
		return nil, errors.New("model is not available for the opencode backend")
	}
	return &modelRef{ProviderID: provider, ModelID: id}, nil
}

func Serve(ctx context.Context, in io.Reader, out io.Writer, cwd string, call Caller) error {
	return ServeEvents(ctx, in, out, cwd, func(ctx context.Context, method string, params any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		return call(ctx, method, params)
	})
}

// reportedEffort suppresses OpenCode's unset "default" placeholder so clients
// fall back to model catalog defaults instead of pinning a bogus effort label.
func reportedEffort(variant string) string {
	v := strings.TrimSpace(variant)
	if v == "" || strings.EqualFold(v, "default") {
		return ""
	}
	return v
}

func activeTurnElapsedMs(synth *Synthesizer, id string, thread session) (int64, bool) {
	if synth != nil {
		if elapsed, ok := synth.ActiveTurnElapsedMs(id); ok {
			return elapsed, true
		}
	}
	if thread.Time.Busy != nil && *thread.Time.Busy > 1_000_000_000_000 {
		nowMs := time.Now().UnixMilli()
		if *thread.Time.Busy <= nowMs {
			return nowMs - *thread.Time.Busy, true
		}
	}
	return 0, false
}

func latestUserMessageElapsedMs(messagesAsc []message) (int64, bool) {
	nowMs := time.Now().UnixMilli()
	for i := len(messagesAsc) - 1; i >= 0; i-- {
		m := messagesAsc[i]
		if (m.Type == "user" || m.Type == "synthetic") && m.Time.Created > 1_000_000_000_000 && m.Time.Created <= nowMs {
			return nowMs - m.Time.Created, true
		}
	}
	return 0, false
}

func waitingSubagentElapsedMs(messagesAsc []message, busyChildren []session) (int64, bool) {
	nowMs := time.Now().UnixMilli()
	for i := len(messagesAsc) - 1; i >= 0; i-- {
		m := messagesAsc[i]
		if (m.Type == "user" || m.Type == "synthetic") && m.Time.Created > 1_000_000_000_000 && m.Time.Created <= nowMs {
			return nowMs - m.Time.Created, true
		}
	}
	var earliest int64
	for _, c := range busyChildren {
		ts := c.Time.Created
		if c.Time.Busy != nil && *c.Time.Busy > 1_000_000_000_000 && (ts == 0 || *c.Time.Busy < ts) {
			ts = *c.Time.Busy
		}
		if ts > 1_000_000_000_000 && ts <= nowMs && (earliest == 0 || ts < earliest) {
			earliest = ts
		}
	}
	if earliest > 0 {
		return nowMs - earliest, true
	}
	return 0, false
}

// ServeEvents reads Modex commands from in and writes framed replies to out.
func ServeEvents(ctx context.Context, in io.Reader, out io.Writer, cwd string, call EventCaller) error {
	return ServeEventsWithWriter(ctx, in, cwd, call, NewWriter(out), nil)
}

// CommandInterceptor optionally intercepts or post-processes commands in
// ServeEventsWithInterceptor (used by modex-host to wire Modex's agent-neutral
// project manager into standalone --backend opencode without altering raw
// HandleEvents behavior).
type CommandInterceptor func(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error)

// ServeEventsWithWriter lets the host share one framed writer between command
// replies and the SSE event stream. turn/interrupt is handled out-of-band so a
// long turn/start cannot starve it, mirroring the Codex bridge.
func ServeEventsWithWriter(ctx context.Context, in io.Reader, cwd string, call EventCaller, writer *Writer, synth *Synthesizer) error {
	return ServeEventsWithInterceptor(ctx, in, cwd, call, writer, synth, nil)
}

// ServeEventsWithInterceptor behaves identically to ServeEventsWithWriter while
// allowing the caller to intercept commands (such as Modex-owned projects/*)
// before falling back to HandleEvents.
func ServeEventsWithInterceptor(ctx context.Context, in io.Reader, cwd string, call EventCaller, writer *Writer, synth *Synthesizer, intercept CommandInterceptor) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	handle := func(cmd bridge.Command) {
		if intercept != nil {
			result, handled, err := intercept(ctx, cmd, writer.Emit)
			if err != nil {
				writer.Error(cmd.ID, err)
				return
			}
			if handled {
				writer.Result(cmd.ID, result)
				return
			}
		}
		result, err := handleEvents(ctx, cwd, cmd, call, writer.Emit, synth)
		if err != nil {
			writer.Error(cmd.ID, err)
			return
		}
		writer.Result(cmd.ID, result)
	}
	commands := make(chan bridge.Command, 16)
	storageSlots := make(chan struct{}, 4)
	termSlots := make(chan struct{}, 8)
	var control sync.WaitGroup
	done := make(chan struct{})
	go func() {
		defer close(done)
		for cmd := range commands {
			handle(cmd)
		}
	}()
	for scanner.Scan() {
		cmd, err := bridge.DecodeCommand(scanner.Bytes())
		if err != nil {
			writer.Error(cmd.ID, err)
			continue
		}
		if cmd.Method == "supervisor/drain" {
			control.Add(1)
			go func(c bridge.Command) { defer control.Done(); handle(c) }(cmd)
			continue
		}
		if cmd.Method == "storage/status" || cmd.Method == "storage/cleanup" || cmd.Method == "host/update/check" || cmd.Method == "host/update/apply" || cmd.Method == "host/doctor" || cmd.Method == "snippets/list" || bridge.IsExtensionsMethod(cmd.Method) || bridge.IsGitReadMethod(cmd.Method) || bridge.IsWorktreeReadMethod(cmd.Method) {
			select {
			case storageSlots <- struct{}{}:
				control.Add(1)
				go func(c bridge.Command) { defer control.Done(); defer func() { <-storageSlots }(); handle(c) }(cmd)
			default:
				writer.Error(cmd.ID, errors.New("maintenance request queue full; retry"))
			}
			continue
		}
		if bridge.IsTermMethod(cmd.Method) {
			select {
			case termSlots <- struct{}{}:
				control.Add(1)
				go func(c bridge.Command) { defer control.Done(); defer func() { <-termSlots }(); handle(c) }(cmd)
			default:
				writer.Error(cmd.ID, errors.New("terminal request queue full; retry"))
			}
			continue
		}
		if cmd.Method == "turn/interrupt" || cmd.Method == "decision/respond" {
			handle(cmd)
			continue
		}
		select {
		case commands <- cmd:
		default:
			writer.Error(cmd.ID, errors.New("command queue full; request not dispatched"))
		}
	}
	close(commands)
	<-done
	control.Wait()
	if err := scanner.Err(); err != nil {
		return err
	}
	return writer.Err()
}
