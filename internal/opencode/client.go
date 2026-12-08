package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	requestTimeout = 20 * time.Second
	maxResponse    = 8 << 20
)

var (
	errRequestFailed   = errors.New("opencode request failed")
	errInvalidResponse = errors.New("invalid opencode response")
)

// Client is the typed OpenCode HTTP surface. It always talks to the loopback
// child through the authenticated client owned by Process.
type Client struct {
	baseURL string
	http    *http.Client
	cwd     string

	mu               sync.Mutex
	modelContext     map[string]int64
	sessionModels    map[string]string
	cachedCommands   []nativeCommand
	commandsCachedAt time.Time
	commandsGen      uint64
	commandsWarmed   bool
	cachedSkills     []nativeSkill
	skillsCachedAt   time.Time
	skillsGen        uint64
	skillsWarmed     bool
	waitInbox        func(sessionID string) (<-chan string, func())
	commandColdDelay time.Duration
	commandWait      time.Duration
	commandPoll      time.Duration
}

func NewClient(baseURL string, httpClient *http.Client, cwd string) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		baseURL:       strings.TrimRight(baseURL, "/"),
		http:          httpClient,
		cwd:           cwd,
		modelContext:  map[string]int64{},
		sessionModels: map[string]string{},
	}
}

func (c *Client) RememberSessionModel(sessionID, providerID, modelID string) {
	if sessionID == "" || modelID == "" {
		return
	}
	choice := modelChoiceID(providerID, modelID)
	if choice == "" {
		return
	}
	c.mu.Lock()
	if c.sessionModels == nil {
		c.sessionModels = map[string]string{}
	}
	c.sessionModels[sessionID] = choice
	c.mu.Unlock()
}

func (c *Client) ContextWindowForModel(providerID, modelID string) int64 {
	choice := modelChoiceID(providerID, modelID)
	if choice == "" {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.modelContext[choice]
}

func (c *Client) ContextWindowForSession(sessionID string) int64 {
	if sessionID == "" {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	choice := c.sessionModels[sessionID]
	if choice == "" {
		return 0
	}
	return c.modelContext[choice]
}

type info struct {
	Version string `json:"version"`
}

type configDocument struct {
	Type string     `json:"type"`
	Path string     `json:"path"`
	Info configInfo `json:"info"`
}

type configInfo struct {
	DefaultAgent string                 `json:"default_agent"`
	Agents       map[string]configAgent `json:"agents"`
}

type configAgent struct {
	Model json.RawMessage `json:"model"`
}

type sessionsPage struct {
	Data   []session `json:"data"`
	Cursor struct {
		Previous *string `json:"previous"`
		Next     *string `json:"next"`
	} `json:"cursor"`
}

type messagePage struct {
	Data   []message `json:"data"`
	Cursor struct {
		Previous *string `json:"previous"`
		Next     *string `json:"next"`
	} `json:"cursor"`
}

// Call names are the internal method seam between server.go and the HTTP
// client. They are not Modex method names.
const (
	callInfo             = "info"
	callConfig           = "config"
	callSessionList      = "session/list"
	callSessionChildren  = "session/children"
	callSessionCreate    = "session/create"
	callSessionRead      = "session/read"
	callSessionMessages  = "session/messages"
	callSessionContext   = "session/context"
	callSessionAgent       = "session/agent"
	callSessionModel       = "session/model"
	callSessionPermissions = "session/permissions"
	callSessionInterrupt   = "session/interrupt"
	callModels           = "models"
	callAgents           = "agents"
	callCommands         = "commands"
	callSkills           = "skills"
	callUsageLimits      = "usage/limits"
	callProjects         = "project/list"
	callClientAttached   = "client/attached"
	callTurnStart        = "turn/start"
	callTurnInterrupt    = "turn/interrupt"
	callDecisionRespond  = "decision/respond"
)

// promptFile is the v2 prompt attachment input. OpenCode 2.4.x takes the file
// URI directly; MIME is inferred server-side and is not accepted in this body.
type promptFile struct {
	URI  string `json:"uri"`
	Name string `json:"name,omitempty"`
}

// Call adapts the typed client to the bridge EventCaller seam. It returns
// native OpenCode shapes as JSON; server.go performs the Modex projection.
func (c *Client) Call(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
	values, _ := params.(map[string]any)
	var value any
	var err error
	switch method {
	case callInfo:
		value, err = c.Info(ctx)
	case callConfig:
		value, err = c.Config(ctx)
	case callSessionList:
		value, err = c.ListSessions(ctx, intParam(values, "limit", 20), stringParam(values, "project"))
	case callSessionChildren:
		value, err = c.ListChildSessions(ctx, stringParam(values, "parentID"))
	case callSessionCreate:
		var model *modelRef
		providerID := stringParam(values, "providerID")
		modelID := stringParam(values, "modelID")
		if providerID != "" && modelID != "" {
			model = &modelRef{ProviderID: providerID, ModelID: modelID, Variant: stringParam(values, "variant")}
		}
		var perms []permissionRule
		if rawPerms, ok := values["permissions"]; ok && rawPerms != nil {
			if typed, ok := rawPerms.([]permissionRule); ok {
				perms = typed
			} else if encoded, err := json.Marshal(rawPerms); err == nil {
				_ = json.Unmarshal(encoded, &perms)
			}
		}
		value, err = c.CreateSessionWithPermissions(ctx, stringParam(values, "directory"), model, stringParam(values, "agent"), perms)
	case callSessionRead:
		value, err = c.ReadSession(ctx, stringParam(values, "id"))
	case callSessionMessages:
		order := stringParam(values, "order")
		if order == "" {
			order = "desc"
		}
		value, err = c.ListMessagesPage(ctx, stringParam(values, "id"), intParam(values, "limit", 0), order, stringParam(values, "cursor"))
	case callSessionContext:
		value, err = c.SessionContext(ctx, stringParam(values, "id"))
	case callSessionAgent:
		err = c.SwitchAgent(ctx, stringParam(values, "id"), stringParam(values, "agent"))
		value = map[string]any{}
	case callSessionModel:
		err = c.SwitchModel(ctx, stringParam(values, "id"), modelRef{
			ProviderID: stringParam(values, "providerID"),
			ModelID:    stringParam(values, "modelID"),
			Variant:    stringParam(values, "variant"),
		})
		value = map[string]any{}
	case callSessionPermissions:
		var perms []permissionRule
		if rawPerms, ok := values["permissions"]; ok && rawPerms != nil {
			if typed, ok := rawPerms.([]permissionRule); ok {
				perms = typed
			} else if encoded, err := json.Marshal(rawPerms); err == nil {
				_ = json.Unmarshal(encoded, &perms)
			}
		}
		if perms == nil {
			perms = []permissionRule{}
		}
		value, err = c.UpdateSessionPermissions(ctx, stringParam(values, "id"), perms)
	case callSessionInterrupt:
		err = c.Abort(ctx, stringParam(values, "id"))
		value = map[string]any{}
	case callModels:
		value, err = c.ListModels(ctx)
	case callAgents:
		value, err = c.ListAgents(ctx)
	case callCommands:
		force, _ := values["force"].(bool)
		value, err = c.ListCommandsCached(ctx, force)
	case callSkills:
		force, _ := values["force"].(bool)
		value, err = c.ListSkillsCached(ctx, force)
	case callUsageLimits:
		value, err = c.UsageLimits(ctx)
	case callProjects:
		var projects []nativeProject
		err = c.request(ctx, http.MethodGet, "/api/project", nil, nil, &projects)
		value = projects
	case callTurnStart, "turn/steer":
		rawParams, _ := json.Marshal(params)
		var input struct {
			SessionID  string       `json:"sessionID"`
			Text       string       `json:"text"`
			Command    string       `json:"command"`
			Skills     []string     `json:"skills"`
			Files      []promptFile `json:"files"`
			ProviderID string       `json:"providerID"`
			ModelID    string       `json:"modelID"`
			Variant    string       `json:"variant"`
			Agent      string       `json:"agent"`
		}
		if json.Unmarshal(rawParams, &input) != nil {
			return nil, errors.New("invalid turn request")
		}
		var model *modelRef
		if input.ProviderID != "" && input.ModelID != "" {
			variant := input.Variant
			if variant == "" {
				variant = stringParam(values, "variant")
			}
			model = &modelRef{ProviderID: input.ProviderID, ModelID: input.ModelID, Variant: variant}
		}
		expectedTurn := ""
		promptExpected := ""
		if method == "turn/steer" {
			expectedTurn = stringParam(values, "turnID")
			promptExpected = expectedTurn
			if omit, _ := values["omitDelivery"].(bool); omit {
				promptExpected = ""
			}
		}
		if input.Command != "" {
			res, runErr := c.runCommand(ctx, input.SessionID, input.Command, input.Text, input.Files, model, input.Agent, promptExpected)
			if runErr != nil {
				return nil, runErr
			}
			status := res.Status
			if method == "turn/steer" {
				status = "inProgress"
			}
			turnID := res.TurnID
			if method == "turn/steer" && expectedTurn != "" {
				turnID = expectedTurn
			}
			out := map[string]any{
				"turn":          map[string]any{"id": turnID, "status": status},
				"userMessageId": res.UserMessageID,
			}
			if res.AnchorBeforeID != "" {
				out["anchorBeforeId"] = res.AnchorBeforeID
			}
			value = out
		} else {
			userID, promptErr := c.prompt(ctx, input.SessionID, input.Text, input.Files, input.Skills, model, input.Agent, promptExpected)
			if promptErr != nil {
				return nil, promptErr
			}
			if method == "turn/steer" {
				value = map[string]any{"turn": map[string]any{"id": expectedTurn, "status": "inProgress"}, "userMessageId": userID}
			} else {
				value = map[string]any{"turn": map[string]any{"id": userID, "status": "inProgress"}, "userMessageId": userID}
			}
		}
	case callTurnInterrupt:
		interrupted, err := c.Interrupt(ctx, stringParam(values, "sessionID"))
		if err != nil {
			return nil, err
		}
		value = map[string]any{"interrupted": interrupted}
	case callClientAttached:
		return json.RawMessage(`{"updated":true}`), nil
	default:
		return nil, fmt.Errorf("unsupported opencode call %q", method)
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, errInvalidResponse
	}
	return raw, nil
}

func (c *Client) Info(ctx context.Context) (info, error) {
	var out info
	err := c.request(ctx, http.MethodGet, "/api/info", nil, nil, &out)
	return out, err
}

func (c *Client) Config(ctx context.Context) ([]configDocument, error) {
	var out []configDocument
	err := c.request(ctx, http.MethodGet, "/api/config", c.locationQuery(), nil, &out)
	return out, err
}

func (c *Client) ListSessionsPage(ctx context.Context, limit int, directory, cursor string) (sessionsPage, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	query := url.Values{}
	query.Set("limit", strconv.Itoa(limit))
	query.Set("order", "desc")
	query.Set("parentID", "null")
	if directory != "" {
		query.Set("directory", directory)
	}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	var response sessionsPage
	if err := c.request(ctx, http.MethodGet, "/api/session", query, nil, &response); err != nil {
		return sessionsPage{}, err
	}
	return response, nil
}

// ListAllSessionsPage returns one paginated page of top-level sessions projected
// in Modex thread-list shape with next_cursor preserved for callers that enumerate
// beyond 100 sessions (such as standalone project cascade deletion).
func (c *Client) ListAllSessionsPage(ctx context.Context, limit int, cursor string) (map[string]any, error) {
	page, err := c.ListSessionsPage(ctx, limit, "", cursor)
	if err != nil {
		return nil, err
	}
	topLevel := make([]session, 0, len(page.Data))
	for _, item := range page.Data {
		if item.ID != "" && item.ParentID == "" {
			topLevel = append(topLevel, item)
		}
	}
	out := projectSessionList(topLevel)
	if page.Cursor.Next != nil && *page.Cursor.Next != "" {
		out["next_cursor"] = *page.Cursor.Next
	}
	return out, nil
}

// ListSessions collects newest top-level sessions, up to the requested limit.
func (c *Client) ListSessions(ctx context.Context, limit int, project string) ([]session, error) {
	if limit <= 0 {
		limit = 20
	}
	var all []session
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < 20; page++ {
		query := url.Values{}
		query.Set("limit", "100")
		query.Set("order", "desc")
		query.Set("parentID", "null")
		if project != "" {
			query.Set("project", project)
		}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		var response sessionsPage
		if err := c.request(ctx, http.MethodGet, "/api/session", query, nil, &response); err != nil {
			return nil, err
		}
		for _, item := range response.Data {
			if item.ID == "" || item.ParentID != "" || seen[item.ID] || (project != "" && item.ProjectID != project) {
				continue
			}
			seen[item.ID] = true
			all = append(all, item)
			if len(all) == limit {
				return all, nil
			}
		}
		if response.Cursor.Next == nil || *response.Cursor.Next == "" {
			break
		}
		cursor = *response.Cursor.Next
	}
	return all, nil
}

// ListChildSessions collects child subagent sessions spawned under parentID in chronological order.
func (c *Client) ListChildSessions(ctx context.Context, parentID string) ([]session, error) {
	if parentID == "" {
		return nil, nil
	}
	var all []session
	seen := map[string]bool{}
	seenCursors := map[string]bool{}
	cursor := ""
	for page := 0; page < 5; page++ {
		query := url.Values{}
		query.Set("limit", "100")
		query.Set("order", "asc")
		query.Set("parentID", parentID)
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		var response sessionsPage
		if err := c.request(ctx, http.MethodGet, "/api/session", query, nil, &response); err != nil {
			return nil, err
		}
		for _, item := range response.Data {
			if !validSubagentNativeID(item.ID) || item.ParentID != parentID || seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			all = append(all, item)
			if len(all) >= subagentMaxChildren {
				return all, nil
			}
		}
		if response.Cursor.Next == nil || *response.Cursor.Next == "" || seenCursors[*response.Cursor.Next] {
			break
		}
		cursor = *response.Cursor.Next
		seenCursors[cursor] = true
	}
	return all, nil
}

func (c *Client) CreateSession(ctx context.Context, cwd string, model *modelRef, agent string) (session, error) {
	return c.CreateSessionWithPermissions(ctx, cwd, model, agent, nil)
}

func (c *Client) CreateSessionWithPermissions(ctx context.Context, cwd string, model *modelRef, agent string, permissions []permissionRule) (session, error) {
	body := map[string]any{"location": map[string]string{"directory": cwd}}
	if model != nil && model.ProviderID != "" && model.ModelID != "" {
		// OpenCode's Model.Ref uses id/providerID (and optional variant); the task's modelID maps to id.
		modelBody := map[string]string{"id": model.ModelID, "providerID": model.ProviderID}
		if model.Variant != "" {
			modelBody["variant"] = model.Variant
		}
		body["model"] = modelBody
	}
	if agent != "" {
		body["agent"] = agent
	}
	if len(permissions) > 0 {
		body["permissions"] = permissions
	}
	var response struct {
		Data session `json:"data"`
	}
	err := c.request(ctx, http.MethodPost, "/api/session", nil, body, &response)
	if err == nil && response.Data.ID != "" {
		c.RememberSessionModel(response.Data.ID, response.Data.Model.ProviderID, response.Data.Model.ID)
	}
	return response.Data, err
}

func (c *Client) UpdateSessionPermissions(ctx context.Context, id string, permissions []permissionRule) (session, error) {
	if permissions == nil {
		permissions = []permissionRule{}
	}
	var response struct {
		Data session `json:"data"`
	}
	err := c.request(ctx, http.MethodPatch, "/api/session/"+url.PathEscape(id), nil, map[string]any{"permissions": permissions}, &response)
	if err == nil && response.Data.ID != "" {
		c.RememberSessionModel(response.Data.ID, response.Data.Model.ProviderID, response.Data.Model.ID)
	}
	return response.Data, err
}

func (c *Client) ReadSession(ctx context.Context, id string) (session, error) {
	var response struct {
		Data session `json:"data"`
	}
	err := c.request(ctx, http.MethodGet, "/api/session/"+url.PathEscape(id), nil, nil, &response)
	if err == nil && response.Data.ID != "" {
		c.RememberSessionModel(response.Data.ID, response.Data.Model.ProviderID, response.Data.Model.ID)
	}
	return response.Data, err
}

func (c *Client) SessionContext(ctx context.Context, id string) ([]message, error) {
	var response struct {
		Data []message `json:"data"`
	}
	err := c.request(ctx, http.MethodGet, "/api/session/"+url.PathEscape(id)+"/context", nil, nil, &response)
	return response.Data, err
}

func (c *Client) SwitchAgent(ctx context.Context, id, agent string) error {
	if !validPrimaryAgentID(agent) {
		return errors.New("invalid primary agent")
	}
	return c.request(ctx, http.MethodPost, "/api/session/"+url.PathEscape(id)+"/agent", nil, map[string]string{"agent": strings.TrimSpace(agent)}, nil)
}

func (c *Client) SwitchModel(ctx context.Context, id string, model modelRef) error {
	if model.ProviderID == "" || model.ModelID == "" {
		return errors.New("invalid model")
	}
	modelBody := map[string]string{"id": model.ModelID, "providerID": model.ProviderID}
	if variant := reportedEffort(model.Variant); variant != "" {
		modelBody["variant"] = variant
	}
	if err := c.request(ctx, http.MethodPost, "/api/session/"+url.PathEscape(id)+"/model", nil, map[string]any{"model": modelBody}, nil); err != nil {
		return err
	}
	c.RememberSessionModel(id, model.ProviderID, model.ModelID)
	return nil
}

func (c *Client) ListAgents(ctx context.Context) ([]nativeAgent, error) {
	// OpenCode discovers workspace agents lazily right after startup; retry
	// briefly when the first call returns empty so cold sessions still see
	// built-in and configured primary agents.
	var agents []nativeAgent
	for attempt := 0; attempt < 4; attempt++ {
		var err error
		agents, err = c.listAgentsOnce(ctx)
		if err != nil {
			return nil, err
		}
		if len(agents) > 0 || attempt == 3 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, errRequestFailed
		case <-time.After(250 * time.Millisecond):
		}
	}
	return agents, nil
}

func (c *Client) listAgentsOnce(ctx context.Context) ([]nativeAgent, error) {
	var response struct {
		Data []nativeAgent `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, "/api/agent", c.locationDeepQuery(), nil, &response); err != nil {
		return nil, err
	}
	return response.Data, nil
}

func (c *Client) UsageLimits(ctx context.Context) (*usageLimits, error) {
	var response struct {
		Data *usageLimits `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, "/api/experimental/usage/limits", c.locationDeepQuery(), nil, &response); err != nil {
		return nil, err
	}
	return response.Data, nil
}

func (c *Client) UpdateSessionTitle(ctx context.Context, id, title string) error {
	return c.request(ctx, http.MethodPatch, "/api/session/"+url.PathEscape(id), nil, map[string]string{"title": title}, nil)
}

func (c *Client) ForkSession(ctx context.Context, id string) (session, error) {
	var response struct {
		Data session `json:"data"`
	}
	err := c.request(ctx, http.MethodPost, "/api/session/"+url.PathEscape(id)+"/fork", nil, map[string]any{}, &response)
	if err != nil {
		if strings.Contains(err.Error(), "status 400") {
			return session{}, errors.New("cannot fork an empty OpenCode session")
		}
		return session{}, err
	}
	if response.Data.ID == "" {
		return session{}, errInvalidResponse
	}
	return response.Data, nil
}

func (c *Client) DeleteSession(ctx context.Context, id string) error {
	return c.request(ctx, http.MethodDelete, "/api/session/"+url.PathEscape(id), nil, nil, nil)
}

func (c *Client) ListMessages(ctx context.Context, id string, limit int, order string) ([]message, error) {
	page, err := c.ListMessagesPage(ctx, id, limit, order, "")
	return page.Data, err
}

func (c *Client) ListMessagesPage(ctx context.Context, id string, limit int, order, cursor string) (messagePage, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	query := url.Values{}
	// OpenCode encodes the order in the cursor and rejects a cursor combined
	// with order, so only the first page may specify one.
	if order != "" && cursor == "" {
		query.Set("order", order)
	}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	for {
		var page messagePage
		err := c.request(ctx, http.MethodGet, "/api/session/"+url.PathEscape(id)+"/message", query, nil, &page, historyAttachmentPath)
		if !errors.Is(err, errResponseTooLarge) || limit == 1 {
			return page, err
		}
		if limit <= 0 {
			limit = 10
		} else {
			limit /= 2
		}
		query.Set("limit", strconv.Itoa(limit))
	}
}

// Interrupt stops the active execution and reports whether one was running.
// OpenCode v2 exposes /interrupt; the planned /abort path does not exist in
// 2.4.x.
func (c *Client) Interrupt(ctx context.Context, id string) (bool, error) {
	var response struct {
		Interrupted bool `json:"interrupted"`
	}
	if err := c.request(ctx, http.MethodPost, "/api/session/"+url.PathEscape(id)+"/interrupt", nil, nil, &response); err != nil {
		return false, err
	}
	return response.Interrupted, nil
}

// Abort keeps the M2 API; callers that need the result use Interrupt.
func (c *Client) Abort(ctx context.Context, id string) error {
	_, err := c.Interrupt(ctx, id)
	return err
}

// Prompt sends a user prompt. The live v2 body is text/files (not the v1
// parts/model/agent shape); a requested model or agent is applied to the
// session first. It returns the accepted user message id used as the Modex
// turn id.
func (c *Client) Prompt(ctx context.Context, sessionID, text string, files []promptFile, model *modelRef, agent string) (string, error) {
	return c.prompt(ctx, sessionID, text, files, nil, model, agent, "")
}

func (c *Client) prompt(ctx context.Context, sessionID, text string, files []promptFile, skills []string, model *modelRef, agent, expectedTurn string) (string, error) {
	path := "/api/session/" + url.PathEscape(sessionID)
	if model != nil && model.ProviderID != "" && model.ModelID != "" {
		modelBody := map[string]string{"id": model.ModelID, "providerID": model.ProviderID}
		if model.Variant != "" {
			modelBody["variant"] = model.Variant
		}
		body := map[string]any{"model": modelBody}
		if err := c.request(ctx, http.MethodPost, path+"/model", nil, body, nil); err != nil {
			return "", err
		}
		c.RememberSessionModel(sessionID, model.ProviderID, model.ModelID)
	}
	if agent != "" {
		if err := c.request(ctx, http.MethodPost, path+"/agent", nil, map[string]string{"agent": agent}, nil); err != nil {
			return "", err
		}
	}
	body := map[string]any{"text": text}
	if expectedTurn != "" {
		body["delivery"] = "steer"
		body["metadata"] = map[string]string{"modex_turn_id": expectedTurn}
	}
	if len(files) > 0 {
		body["files"] = files
	}
	if len(skills) > 0 {
		attachments := make([]map[string]string, 0, len(skills))
		for _, sid := range skills {
			if sid != "" {
				attachments = append(attachments, map[string]string{"id": sid})
			}
		}
		if len(attachments) > 0 {
			body["skills"] = attachments
		}
	}
	var response struct {
		Data struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"data"`
	}
	if err := c.request(ctx, http.MethodPost, path+"/prompt", nil, body, &response, promptAttachmentPath); err != nil {
		return "", err
	}
	if response.Data.ID != "" {
		return response.Data.ID, nil
	}
	if expectedTurn != "" {
		return "", errors.New("opencode did not confirm the follow-up; check the conversation before resending")
	}
	return "", errors.New("opencode did not confirm the prompt; check the conversation before resending")
}

// ListPermissions returns the pending permission requests for a session.
func (c *Client) ListPermissions(ctx context.Context, sessionID string) (json.RawMessage, error) {
	var response json.RawMessage
	err := c.request(ctx, http.MethodGet, "/api/session/"+url.PathEscape(sessionID)+"/permission", nil, nil, &response)
	return response, err
}

// ReplyPermission answers a pending permission. OpenCode v2 accepts
// once/always/reject; Modex only ever sends once or reject.
func (c *Client) ReplyPermission(ctx context.Context, sessionID, requestID, decision string) error {
	switch decision {
	case "once", "always", "reject":
	default:
		return errors.New("invalid opencode permission decision")
	}
	body := map[string]string{"decision": decision}
	return c.request(ctx, http.MethodPost, "/api/session/"+url.PathEscape(sessionID)+"/permission/"+url.PathEscape(requestID)+"/reply", nil, body, nil)
}

func (c *Client) ListModels(ctx context.Context) ([]modelRef, error) {
	// OpenCode discovers provider models lazily: the first /api/model call for
	// a directory can return an empty catalogue while discovery runs. Retry
	// briefly so a cold session does not look model-less.
	var models []modelRef
	for attempt := 0; attempt < 4; attempt++ {
		var err error
		models, err = c.listModelsOnce(ctx)
		if err != nil {
			return nil, err
		}
		if len(models) > 0 || attempt == 3 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, errRequestFailed
		case <-time.After(250 * time.Millisecond):
		}
	}
	return models, nil
}

func (c *Client) listModelsOnce(ctx context.Context) ([]modelRef, error) {
	var response struct {
		Data []struct {
			ID         string `json:"id"`
			ModelID    string `json:"modelID"`
			ProviderID string `json:"providerID"`
			Name       string `json:"name"`
			Limit      struct {
				Context int64 `json:"context"`
			} `json:"limit"`
			Variants []struct {
				ID string `json:"id"`
			} `json:"variants"`
		} `json:"data"`
	}
	if err := c.request(ctx, http.MethodGet, "/api/model", c.locationQuery(), nil, &response); err != nil {
		return nil, err
	}
	models := make([]modelRef, 0, len(response.Data))
	contexts := make(map[string]int64, len(response.Data))
	for _, item := range response.Data {
		modelID := item.ModelID
		if modelID == "" {
			modelID = item.ID
		}
		if modelID == "" || item.ProviderID == "" {
			continue
		}
		var variants []string
		if len(item.Variants) > 0 {
			seen := make(map[string]bool, len(item.Variants))
			for _, v := range item.Variants {
				id := strings.TrimSpace(v.ID)
				if id == "" || len(id) > 64 || strings.ContainsAny(id, "\r\n\x00") || seen[id] {
					continue
				}
				seen[id] = true
				variants = append(variants, id)
			}
		}
		var ctxWindow int64
		if item.Limit.Context > 0 {
			ctxWindow = item.Limit.Context
			contexts[modelChoiceID(item.ProviderID, modelID)] = ctxWindow
		}
		models = append(models, modelRef{
			ProviderID:    item.ProviderID,
			ModelID:       modelID,
			Variants:      variants,
			ContextWindow: ctxWindow,
		})
	}
	if len(contexts) > 0 {
		c.mu.Lock()
		if c.modelContext == nil {
			c.modelContext = map[string]int64{}
		}
		for k, v := range contexts {
			c.modelContext[k] = v
		}
		c.mu.Unlock()
	}
	return models, nil
}

func (c *Client) locationQuery() url.Values {
	query := url.Values{}
	if c.cwd != "" {
		query.Set("directory", c.cwd)
	}
	return query
}

func (c *Client) locationDeepQuery() url.Values {
	query := url.Values{}
	if c.cwd != "" {
		query.Set("location[directory]", c.cwd)
	}
	return query
}

func (c *Client) request(ctx context.Context, method, path string, query url.Values, body, out any, attachmentPath ...[]string) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	endpoint := c.baseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return errInvalidResponse
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, payload)
	if err != nil {
		return errRequestFailed
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errRequestFailed
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		// Never echo the upstream body: it may contain credentials or prompts.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%w (status %d)", errRequestFailed, resp.StatusCode)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponse))
		return nil
	}
	var raw []byte
	if len(attachmentPath) > 0 {
		if resp.ContentLength > maxAttachmentWire {
			return errResponseTooLarge
		}
		raw, err = readAttachmentResponse(resp.Body, attachmentPath[0], maxAttachmentWire)
		if err != nil {
			return err
		}
	} else {
		raw, err = io.ReadAll(io.LimitReader(resp.Body, maxResponse))
		if err != nil {
			return errRequestFailed
		}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return errInvalidResponse
	}
	if json.Unmarshal(raw, out) != nil {
		return errInvalidResponse
	}
	return nil
}

func stringParam(values map[string]any, key string) string {
	value, _ := values[key].(string)
	return value
}

func intParam(values map[string]any, key string, fallback int) int {
	switch value := values[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case json.Number:
		if parsed, err := value.Int64(); err == nil {
			return int(parsed)
		}
	}
	return fallback
}

func resolveDefaultAgent(docs []configDocument) string {
	agent := ""
	for _, doc := range docs {
		if doc.Type != "" && doc.Type != "document" {
			continue
		}
		if doc.Info.DefaultAgent != "" {
			agent = doc.Info.DefaultAgent
		}
	}
	return agent
}

// resolveDefaultModel finds default_agent in the layered config documents and
// returns that agent's configured model. Later documents win. If no agent or
// model is configured the result is empty, matching the documented fallback.
func resolveDefaultModel(docs []configDocument) (provider, model string) {
	agent := ""
	agents := map[string]json.RawMessage{}
	for _, doc := range docs {
		if doc.Type != "" && doc.Type != "document" {
			continue
		}
		if doc.Info.DefaultAgent != "" {
			agent = doc.Info.DefaultAgent
		}
		for name, configured := range doc.Info.Agents {
			agents[name] = configured.Model
		}
	}
	if agent == "" {
		return "", ""
	}
	return resolveModelRef(agents[agent])
}

func resolveModelRef(raw json.RawMessage) (provider, model string) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", ""
	}
	var ref struct {
		ProviderID string `json:"providerID"`
		Model      string `json:"model"`
		ModelID    string `json:"modelID"`
	}
	if json.Unmarshal(raw, &ref) == nil && ref.ProviderID != "" {
		model = ref.Model
		if model == "" {
			model = ref.ModelID
		}
		return ref.ProviderID, model
	}
	var compact string
	if json.Unmarshal(raw, &compact) == nil {
		if slash := strings.Index(compact, "/"); slash > 0 {
			provider = compact[:slash]
			model = compact[slash+1:]
			if hash := strings.Index(model, "#"); hash >= 0 {
				model = model[:hash]
			}
			return provider, model
		}
	}
	return "", ""
}
