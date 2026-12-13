// Package acp connects Modex Host to the Antigravity ACP subprocess.
package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/diagnostic"
)

var ErrRequestRejected = errors.New("Antigravity rejected the ACP request")

type sessionNotFoundError struct{}

func (sessionNotFoundError) Error() string { return ErrRequestRejected.Error() }
func (sessionNotFoundError) Unwrap() error { return ErrRequestRejected }

var errSessionNotFound error = sessionNotFoundError{}

var ErrAuthenticationRequired = errors.New("Antigravity requires sign-in on the host with agy acp --login")

type Info struct {
	Name            string `json:"name"`
	Version         string `json:"version"`
	ProtocolVersion int    `json:"protocolVersion"`
	ListSessions    bool   `json:"listSessions"`
	LoadSession     bool   `json:"loadSession"`
	ResumeSession   bool   `json:"resumeSession,omitempty"`
	ForkSession     bool   `json:"forkSession,omitempty"`
	CloseSession    bool   `json:"closeSession,omitempty"`
	Image           bool   `json:"image"`
	Audio           bool   `json:"audio,omitempty"`
	EmbeddedContext bool   `json:"embeddedContext"`
	AutoReview      bool   `json:"autoReview,omitempty"`
	TurnUsage       bool   `json:"turnUsage,omitempty"`
}

type Session struct {
	ID    string `json:"sessionId"`
	CWD   string `json:"cwd"`
	Title string `json:"title,omitempty"`
}

type Page struct {
	Sessions   []Session `json:"sessions"`
	NextCursor string    `json:"nextCursor,omitempty"`
}

type OptionValue struct {
	Value, Name, Group, Description string
}

type Option struct {
	ID, Name, Category, CurrentValue string
	Values                           []OptionValue
}

type nativeOption struct {
	ID, Name, Category, Type, CurrentValue string
	Options                                []struct {
		Value, Name, Group, Description string
		Options                         []struct{ Value, Name, Description string }
	}
}

type nativeModes struct {
	CurrentModeID  string `json:"currentModeId"`
	AvailableModes []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"availableModes"`
}

type configMeta struct {
	Antigravity *struct {
		Tier json.RawMessage `json:"tier"`
	} `json:"antigravity"`
}

type configResult struct {
	ConfigOptions []nativeOption `json:"configOptions"`
	Modes         *nativeModes   `json:"modes,omitempty"`
	Meta          *configMeta    `json:"_meta,omitempty"`
}

func parseTier(result configResult) string {
	if result.Meta == nil || result.Meta.Antigravity == nil || len(result.Meta.Antigravity.Tier) == 0 {
		return ""
	}
	var rawTier string
	var obj struct {
		Name string `json:"name"`
		ID   string `json:"id"`
	}
	switch {
	case json.Unmarshal(result.Meta.Antigravity.Tier, &rawTier) == nil:
	case json.Unmarshal(result.Meta.Antigravity.Tier, &obj) == nil:
		rawTier = strings.TrimSpace(obj.Name)
		if rawTier == "" {
			rawTier = obj.ID
		}
	default:
		return ""
	}
	tier := strings.TrimSpace(optionDescription(rawTier))
	if len(tier) > 128 {
		tier = strings.TrimSpace(boundedUTF8(tier, 128))
	}
	return tier
}

func parseConfigResult(result configResult) []Option {
	options := parseOptions(result.ConfigOptions)
	if result.Modes == nil || len(result.Modes.AvailableModes) == 0 {
		return options
	}
	for _, opt := range options {
		if opt.ID == "mode" {
			return options
		}
	}
	mode := Option{ID: "mode", Name: "Mode", Category: "mode", CurrentValue: result.Modes.CurrentModeID}
	for _, m := range result.Modes.AvailableModes {
		if validID(m.ID) {
			name := m.Name
			if name == "" {
				name = m.ID
			}
			mode.Values = append(mode.Values, OptionValue{Value: m.ID, Name: name, Description: optionDescription(m.Description)})
		}
	}
	if len(mode.Values) > 0 && slices.ContainsFunc(mode.Values, func(v OptionValue) bool { return v.Value == mode.CurrentValue }) {
		options = append(options, mode)
	}
	return options
}

type Diff struct{ Path, OldText, NewText string }

type Update struct {
	Options        []Option
	Used, Size     int64
	Model          string
	SessionID      string
	TurnID         string
	MessageID      string
	Kind           string
	Text           string
	ToolCallID     string
	ToolName       string
	ToolKind       string
	ToolTitle      string
	ToolPath       string
	ToolQuery      string
	ToolURL        string
	Status         string
	Subagent       bool
	Role           string
	CommandTool    bool
	ForeignTool    bool
	Command        string
	Output         string
	ExitCode       *int
	URI            string
	MIME           string
	Diffs          []Diff
	DiffsTruncated bool
}

type PermissionRequest struct {
	ID                string
	SessionID         string
	TurnID            string
	Title             string
	AllowOption       string
	DenyOption        string
	Command           string
	CWD               string
	Kind              string
	Diffs             []Diff
	DiffsTruncated    bool
	AutoReviewOutcome string
	AutoReviewTrigger string
	AutoReviewDetails string
}

type PromptUsage struct {
	InputTokens       int64 `json:"inputTokens"`
	OutputTokens      int64 `json:"outputTokens"`
	CachedReadTokens  int64 `json:"cachedReadTokens"`
	CachedWriteTokens int64 `json:"cachedWriteTokens"`
	ThoughtTokens     int64 `json:"thoughtTokens"`
	TotalTokens       int64 `json:"totalTokens"`
}

type pendingPermission struct {
	nativeID json.RawMessage
	request  PermissionRequest
	turn     *promptTurn
}

type Client struct {
	process *bridge.Process
	cwd     string
	info    Info

	mu             sync.Mutex
	sessions       map[string]*sessionState
	permissions    map[string]pendingPermission
	nextPermission uint64
	questions      map[string]pendingQuestion
	nativeRequests map[string]nativeRequest
	nextQuestion   uint64
	questionWrites sync.Mutex
	closed         bool
	creating       int
	stagedCommands map[string]commandCatalog
	replyQueue     chan func()
	done           chan struct{}
	stopOnce       sync.Once
	overflowOnce   sync.Once
}

type sessionState struct {
	loaded, loading, closing bool
	commands                 commandCatalog
	turn            *promptTurn
	setting         bool
	options         []Option
	optionsVersion  uint64
	tier            string
	modeTarget      string
	modeConflict    bool
}

const maxActiveTurnPrompts = 16

type promptTurn struct {
	id            string
	sent          chan struct{}
	done          chan struct{}
	cancelling    bool
	stopRequested bool
	active        int
	steerWriting  bool
	steerSent     chan struct{}
	result        string
	usage         *PromptUsage
	err           error
}

// Start launches Antigravity using the host user's credentials. onUpdate runs on
// the RPC reader and must return promptly without calling back into the client.
func Start(ctx context.Context, binary, cwd string, onUpdate func(Update)) (*Client, error) {
	return StartWithPermissions(ctx, binary, cwd, onUpdate, nil)
}

// StartWithPermissions delivers permission requests on the RPC reader; callbacks must return promptly and must not call the client.
func StartWithPermissions(ctx context.Context, binary, cwd string, onUpdate func(Update), onPermission func(PermissionRequest) bool) (*Client, error) {
	return StartWithEnvironment(ctx, binary, cwd, os.Environ(), onUpdate, onPermission)
}

func StartWithEnvironment(ctx context.Context, binary, cwd string, env []string, onUpdate func(Update), onPermission func(PermissionRequest) bool) (*Client, error) {
	return StartWithChatHandlers(ctx, binary, cwd, env, onUpdate, onPermission, nil)
}

// StartWithChatHandlers enables form elicitation only when onQuestion is installed.
// Question callbacks run outside the RPC reader and must return promptly.
func StartWithChatHandlers(ctx context.Context, binary, cwd string, env []string, onUpdate func(Update), onPermission func(PermissionRequest) bool, onQuestion func(QuestionRequest) bool) (*Client, error) {
	return startWithHandlers(ctx, binary, []string{"acp", "--disable-telemetry"}, cwd, Environment(env), onUpdate, onPermission, onQuestion)
}

func start(ctx context.Context, binary string, args []string, cwd string, env []string, onUpdate func(Update)) (*Client, error) {
	return startWithPermissions(ctx, binary, args, cwd, env, onUpdate, nil)
}

func startWithPermissions(ctx context.Context, binary string, args []string, cwd string, env []string, onUpdate func(Update), onPermission func(PermissionRequest) bool) (*Client, error) {
	return startWithHandlers(ctx, binary, args, cwd, env, onUpdate, onPermission, nil)
}

func startWithHandlers(ctx context.Context, binary string, args []string, cwd string, env []string, onUpdate func(Update), onPermission func(PermissionRequest) bool, onQuestion func(QuestionRequest) bool) (*Client, error) {
	canonical, err := filepath.EvalSymlinks(cwd)
	if err != nil || !filepath.IsAbs(canonical) {
		return nil, errors.New("Antigravity requires an existing absolute workspace")
	}
	process, err := bridge.StartJSONRPCProcess(ctx, binary, args, canonical, env)
	if err != nil {
		return nil, errors.New("cannot start Antigravity CLI; check the agy executable on the host")
	}
	c := &Client{process: process, cwd: canonical, sessions: map[string]*sessionState{}, permissions: map[string]pendingPermission{}, questions: map[string]pendingQuestion{},
		nativeRequests: map[string]nativeRequest{}, replyQueue: make(chan func(), 128), done: make(chan struct{})}
	go func() {
		for {
			select {
			case reply := <-c.replyQueue:
				c.runReply(reply, 20*time.Second)
			case <-c.done:
				return
			}
		}
	}()
	process.SetRequestHandler(func(id json.RawMessage, method string, params json.RawMessage) {
		if onQuestion != nil && !c.reserveNativeRequest(id) {
			return
		}
		switch method {
		case "session/request_permission":
			c.handlePermission(ctx, id, params, onPermission)
		case "elicitation/create":
			c.handleQuestion(id, params, onQuestion)
		default:
			c.queueReply(func() { c.rejectNativeRequest(id) })
		}
	})
	process.SetNotificationHandler(func(method string, raw json.RawMessage) {
		if method == "session/update" {
			c.handleUpdate(raw, onUpdate)
		}
	})
	initCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var initialized struct {
		Version int `json:"protocolVersion"`
		Agent   struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"agentInfo"`
		Capabilities struct {
			LoadSession bool `json:"loadSession"`
			Prompt      struct {
				Image           bool `json:"image"`
				Audio           bool `json:"audio"`
				EmbeddedContext bool `json:"embeddedContext"`
			} `json:"promptCapabilities"`
			Sessions struct {
				List   *struct{} `json:"list"`
				Resume *struct{} `json:"resume"`
				Fork   *struct{} `json:"fork"`
				Close  *struct{} `json:"close"`
			} `json:"sessionCapabilities"`
			Meta *struct {
				Antigravity *struct {
					AutoReview bool `json:"autoReview"`
					TurnUsage  bool `json:"turnUsage"`
				} `json:"antigravity"`
			} `json:"_meta"`
		} `json:"agentCapabilities"`
	}
	capabilities := map[string]any{}
	if onQuestion != nil {
		capabilities["elicitation"] = map[string]any{"form": struct{}{}}
	}
	if err := c.call(initCtx, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": capabilities}, &initialized); err != nil {
		c.Close()
		return nil, err
	}
	if initialized.Version != 1 || initialized.Agent.Name != "Antigravity ACP Server" || initialized.Agent.Version == "" {
		c.Close()
		return nil, errors.New("host executable did not negotiate Antigravity ACP v1")
	}
	autoReview := false
	turnUsage := false
	if initialized.Capabilities.Meta != nil && initialized.Capabilities.Meta.Antigravity != nil {
		autoReview = initialized.Capabilities.Meta.Antigravity.AutoReview
		turnUsage = initialized.Capabilities.Meta.Antigravity.TurnUsage
	}
	c.info = Info{
		Name: initialized.Agent.Name, Version: initialized.Agent.Version, ProtocolVersion: initialized.Version,
		ListSessions:    initialized.Capabilities.Sessions.List != nil,
		LoadSession:     initialized.Capabilities.LoadSession,
		ResumeSession:   initialized.Capabilities.Sessions.Resume != nil,
		ForkSession:     initialized.Capabilities.Sessions.Fork != nil,
		CloseSession:    initialized.Capabilities.Sessions.Close != nil,
		Image:           initialized.Capabilities.Prompt.Image,
		Audio:           initialized.Capabilities.Prompt.Audio,
		EmbeddedContext: initialized.Capabilities.Prompt.EmbeddedContext,
		AutoReview:      autoReview,
		TurnUsage:       turnUsage,
	}
	return c, nil
}

func (c *Client) closeWithMode(immediate bool) {
	c.stopOnce.Do(func() { close(c.done) })
	c.mu.Lock()
	c.closed = true
	clear(c.permissions)
	clear(c.questions)
	clear(c.nativeRequests)
	c.mu.Unlock()
	if immediate {
		c.process.Close()
		return
	}
	c.process.CloseIdle()
}

func (c *Client) Close() {
	c.closeWithMode(false)
}

// CloseImmediate forcibly terminates the child process without waiting for the idle reap window.
func (c *Client) CloseImmediate() {
	c.closeWithMode(true)
}
func (c *Client) Info() Info { return c.info }

func (c *Client) runReply(reply func(), timeout time.Duration) {
	timer := time.AfterFunc(timeout, c.Close)
	defer timer.Stop()
	reply()
}

func (c *Client) queueReply(reply func()) {
	select {
	case <-c.done:
	case c.replyQueue <- reply:
	default:
		c.overflowOnce.Do(func() { go c.Close() })
	}
}

func (c *Client) List(ctx context.Context, cursor string) (Page, error) {
	page, err := c.list(ctx, c.cwd, cursor)
	if err != nil {
		return Page{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	for _, session := range page.Sessions {
		if c.sessions[session.ID] == nil {
			c.sessions[session.ID] = &sessionState{}
		}
	}
	return page, nil
}

// ListAll reads native metadata without authorizing any session for Load.
func (c *Client) ListAll(ctx context.Context, cursor string) (Page, error) {
	return c.list(ctx, "", cursor)
}

func (c *Client) list(ctx context.Context, workspace, cursor string) (Page, error) {
	if !c.info.ListSessions {
		return Page{}, errors.New("Antigravity ACP does not advertise session listing")
	}
	params := map[string]string{}
	if workspace != "" {
		params["cwd"] = workspace
	}
	if cursor != "" {
		params["cursor"] = cursor
	}
	var result struct {
		Sessions   json.RawMessage `json:"sessions"`
		NextCursor string          `json:"nextCursor"`
	}
	if err := c.call(ctx, "session/list", params, &result); err != nil {
		return Page{}, err
	}
	return decodeSessionPage(ctx, result.Sessions, result.NextCursor, workspace)
}

func decodeSessionPage(ctx context.Context, rows json.RawMessage, cursor, workspace string) (Page, error) {
	const (
		maxPageRows         = 100_000
		maxPageSessions     = 10_000
		maxPageSessionBytes = 4 << 20
	)
	decoder := json.NewDecoder(bytes.NewReader(rows))
	if token, err := decoder.Token(); err != nil || token != json.Delim('[') {
		return Page{}, errors.New("invalid Antigravity session page")
	}
	page := Page{Sessions: []Session{}, NextCursor: cursor}
	acceptedBytes := 0
	for index := 0; decoder.More(); index++ {
		if err := ctx.Err(); err != nil {
			return Page{}, err
		}
		if index == maxPageRows {
			return Page{}, errors.New("Antigravity session page exceeds the row limit")
		}
		var session Session
		if err := decoder.Decode(&session); err != nil {
			var malformed *json.UnmarshalTypeError
			if errors.As(err, &malformed) {
				continue
			}
			return Page{}, errors.New("invalid Antigravity session page")
		}
		if !validID(session.ID) || len(session.CWD) > 32*1024 || !filepath.IsAbs(session.CWD) {
			continue
		}
		if workspace != "" {
			cwd, err := filepath.EvalSymlinks(session.CWD)
			if err != nil || cwd != workspace {
				continue
			}
			session.CWD = cwd
		}
		name := strings.TrimSpace(session.Title)
		if len(name) > 512 {
			name = ""
		}
		if name != session.Title {
			session.Title = strings.Clone(name)
		}
		acceptedBytes += len(session.ID) + len(session.CWD) + len(session.Title)
		if len(page.Sessions) == maxPageSessions || acceptedBytes > maxPageSessionBytes {
			return Page{}, errors.New("Antigravity session page exceeds the metadata limit")
		}
		page.Sessions = append(page.Sessions, session)
	}
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	return page, nil
}

func (c *Client) NewSession(ctx context.Context) (string, error) {
	var session struct {
		Session
		configResult
	}
	c.mu.Lock()
	c.creating++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.creating--
		if c.creating == 0 {
			c.stagedCommands = nil
		}
		c.mu.Unlock()
	}()
	params := map[string]any{"cwd": c.cwd, "mcpServers": []any{}}
	if err := c.call(ctx, "session/new", params, &session); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.registerCreatedSessionLocked(session.ID, session.configResult, "")
}

func (c *Client) registerCreatedSessionLocked(newID string, res configResult, fallbackFrom string) (string, error) {
	if !validID(newID) || c.sessions[newID] != nil {
		return "", errors.New("invalid or duplicate Antigravity session ID")
	}
	cmds := c.stagedCommands[newID]
	if !cmds.available && fallbackFrom != "" {
		if latestSrc := c.sessions[fallbackFrom]; latestSrc != nil && latestSrc.commands.available {
			cmds = commandCatalog{
				commands:  append([]Command(nil), latestSrc.commands.commands...),
				available: true,
			}
		}
	}
	c.sessions[newID] = &sessionState{
		loaded:   true,
		options:  parseConfigResult(res),
		tier:     parseTier(res),
		commands: cmds,
	}
	return newID, nil
}

// ValidForkMessageID reports whether messageID satisfies ACP's scalar fork-target format.
func ValidForkMessageID(value string) bool {
	return safeScalar(value, 128)
}

// Fork branches an existing loaded ACP session natively, optionally at messageID.
func (c *Client) Fork(ctx context.Context, sessionID, messageID string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !c.info.ForkSession {
		return "", fmt.Errorf("%w: Antigravity ACP does not advertise session forking", ErrRequestRejected)
	}
	if !validID(sessionID) || (messageID != "" && !safeScalar(messageID, 128)) {
		return "", fmt.Errorf("%w: invalid Antigravity fork target", ErrRequestRejected)
	}
	c.mu.Lock()
	src := c.sessions[sessionID]
	if c.closed || src == nil || !src.loaded || src.loading || src.closing || src.setting || src.turn != nil {
		c.mu.Unlock()
		return "", fmt.Errorf("%w: Antigravity session is unavailable to fork", ErrRequestRejected)
	}
	c.creating++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.creating--
		if c.creating == 0 {
			c.stagedCommands = nil
		}
		c.mu.Unlock()
	}()
	params := map[string]any{"sessionId": sessionID, "cwd": c.cwd, "mcpServers": []any{}}
	if messageID != "" {
		params["_meta"] = map[string]any{
			"jetbrains": map[string]any{
				"air": map[string]any{
					"fork": map[string]any{
						"messageId": messageID,
					},
				},
			},
		}
	}
	var session struct {
		Session
		configResult
	}
	if err := c.call(ctx, "session/fork", params, &session); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.registerCreatedSessionLocked(session.ID, session.configResult, sessionID)
}

// CloseSession releases a loaded session on the ACP server when session/close is supported.
func (c *Client) CloseSession(ctx context.Context, sessionID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.info.CloseSession || !validID(sessionID) {
		return nil
	}
	c.mu.Lock()
	session := c.sessions[sessionID]
	if c.closed || session == nil || !session.loaded || session.loading || session.closing || session.setting || session.turn != nil {
		c.mu.Unlock()
		return nil
	}
	session.loaded = false
	session.closing = true
	c.mu.Unlock()
	_, err := c.request(ctx, "session/close", map[string]string{"sessionId": sessionID}, nil)
	c.mu.Lock()
	session.closing = false
	if err == nil && c.sessions[sessionID] == session && !session.loaded && !session.loading {
		delete(c.sessions, sessionID)
	}
	c.mu.Unlock()
	return err
}

// Load replays history through onUpdate for a session discovered in this workspace.
func (c *Client) Load(ctx context.Context, sessionID string) error {
	if !c.info.LoadSession {
		return errors.New("Antigravity ACP does not advertise session loading")
	}
	c.mu.Lock()
	session := c.sessions[sessionID]
	if session == nil || session.loading || session.closing || session.setting || session.turn != nil {
		c.mu.Unlock()
		return fmt.Errorf("%w: Antigravity session is unavailable to load", ErrRequestRejected)
	}
	session.loading = true
	session.commands = commandCatalog{}
	c.mu.Unlock()
	params := map[string]any{"sessionId": sessionID, "cwd": c.cwd, "mcpServers": []any{}}
	var result configResult
	err := c.call(ctx, "session/load", params, &result)
	if errors.Is(err, errSessionNotFound) && c.info.ResumeSession {
		// IDE/protobuf-backed sessions appear in session/list but reject session/load with -32002.
		result = configResult{}
		err = c.call(ctx, "session/resume", params, &result)
	}
	c.mu.Lock()
	session.loading = false
	session.loaded = err == nil
	if err == nil {
		session.options = parseConfigResult(result)
		if tier := parseTier(result); tier != "" {
			session.tier = tier
		}
	}
	c.mu.Unlock()
	return err
}

// SessionLoaded reports whether the session is usable on this connection.
func (c *Client) SessionLoaded(sessionID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	session := c.sessions[sessionID]
	return !c.closed && session != nil && session.loaded
}

// Tier returns the subscription tier reported by ACP metadata for a loaded session.
func (c *Client) Tier(sessionID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	session := c.sessions[sessionID]
	if session == nil {
		return ""
	}
	return session.tier
}

// Options returns a snapshot of the latest supported session selectors.
func (c *Client) Options(sessionID string) []Option {
	c.mu.Lock()
	defer c.mu.Unlock()
	session := c.sessions[sessionID]
	if session == nil || !session.loaded {
		return nil
	}
	result := append([]Option(nil), session.options...)
	for i := range result {
		result[i].Values = append([]OptionValue(nil), result[i].Values...)
	}
	return result
}

func parseOptions(native []nativeOption) []Option {
	counts := make(map[string]int, len(native))
	for _, option := range native {
		counts[option.ID]++
	}
	var result []Option
	for _, n := range native {
		if counts[n.ID] != 1 || n.Type != "select" || (n.ID != "model" && n.ID != "thought_level" && n.ID != "mode" && n.Category != "model" && n.Category != "thought_level") || !validID(n.ID) {
			continue
		}
		option := Option{ID: n.ID, Name: n.Name, Category: n.Category, CurrentValue: n.CurrentValue}
		for _, v := range n.Options {
			if validID(v.Value) {
				option.Values = append(option.Values, OptionValue{Value: v.Value, Name: v.Name, Group: v.Group, Description: optionDescription(v.Description)})
			}
			for _, item := range v.Options {
				if validID(item.Value) {
					option.Values = append(option.Values, OptionValue{Value: item.Value, Name: item.Name, Group: v.Name, Description: optionDescription(item.Description)})
				}
			}
		}
		if len(option.Values) > 0 && (n.ID != "mode" || slices.ContainsFunc(option.Values, func(v OptionValue) bool { return v.Value == option.CurrentValue })) {
			result = append(result, option)
		}
	}
	return result
}

func optionDescription(value string) string {
	var out []rune
	for _, r := range value {
		if r >= 32 && r != 127 {
			out = append(out, r)
		}
		if len(out) == 512 {
			break
		}
	}
	return string(out)
}

// SetOption accepts values currently offered for a loaded session.
// Model and thinking level can be switched live during an active turn;
// execution mode remains gated on an idle session.
func (c *Client) SetOption(ctx context.Context, sessionID, configID, value string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	session := c.sessions[sessionID]
	allowed := false
	turnAllowed := session != nil && (session.turn == nil || configID == "model" || configID == "thought_level")
	if session != nil && session.loaded && !session.loading && !session.setting && turnAllowed {
		for _, option := range session.options {
			if option.ID == configID {
				for _, v := range option.Values {
					if v.Value == value {
						allowed = true
					}
				}
			}
		}
	}
	if !allowed {
		c.mu.Unlock()
		return errors.New("Antigravity session or configuration option is unavailable")
	}
	session.setting = true
	if configID == "mode" {
		session.modeTarget = value
		session.modeConflict = false
	}
	version := session.optionsVersion
	c.mu.Unlock()
	raw, err := c.request(ctx, "session/set_config_option", map[string]string{"sessionId": sessionID, "configId": configID, "value": value}, nil)
	c.mu.Lock()
	defer c.mu.Unlock()
	session.setting = false
	conflict := session.modeConflict
	session.modeTarget = ""
	session.modeConflict = false
	if err != nil {
		return err
	}
	var result configResult
	validResponse := json.Unmarshal(raw, &result) == nil
	acknowledged := parseOptions(result.ConfigOptions)
	confirmed := false
	for _, option := range acknowledged {
		if option.ID == configID && option.CurrentValue == value {
			confirmed = true
		}
	}
	if !validResponse || !confirmed {
		session.options = nil
		session.loaded = false
		return errors.New("invalid Antigravity configuration response; reload the session")
	}
	if conflict || (session.optionsVersion != version && !reflect.DeepEqual(session.options, acknowledged)) {
		session.options = nil
		session.loaded = false
		return errors.New("conflicting Antigravity configuration updates; reload the session")
	}
	session.options = acknowledged
	return nil
}

// Prompt runs one turn. The caller assigns a fresh turnID for each submission.
func (c *Client) Prompt(ctx context.Context, sessionID, turnID, text string) (string, error) {
	return c.PromptWithSent(ctx, sessionID, turnID, text, nil)
}

type PromptBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	Data     string          `json:"data,omitempty"`
	MimeType string          `json:"mimeType,omitempty"`
	URI      string          `json:"uri,omitempty"`
	Resource *PromptResource `json:"resource,omitempty"`
}
type PromptResource struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
}

func (c *Client) PromptWithSent(ctx context.Context, sessionID, turnID, text string, sent func()) (string, error) {
	return c.PromptBlocksWithSent(ctx, sessionID, turnID, []PromptBlock{{Type: "text", Text: text}}, sent)
}

func supportsSteeringVersion(version string) bool {
	if i := strings.IndexAny(version, "-+"); i >= 0 {
		version = version[:i]
	}
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return false
	}
	var nums [3]int
	for i, part := range parts {
		if part == "" {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return false
		}
		nums[i] = n
	}
	if nums[0] != 1 {
		return nums[0] > 1
	}
	if nums[1] != 5 {
		return nums[1] > 5
	}
	return nums[2] >= 17
}

func validatePromptBlocks(info Info, blocks []PromptBlock) error {
	if len(blocks) == 0 {
		return errors.New("invalid Antigravity turn or text prompt")
	}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if strings.TrimSpace(b.Text) == "" || len(b.Text) > 1024*1024 {
				return errors.New("invalid Antigravity turn or text prompt")
			}
		case "image":
			if !info.Image {
				return errors.New("Antigravity does not support image attachments")
			}
		case "audio":
			if !info.Audio {
				return errors.New("Antigravity does not support audio attachments")
			}
			if strings.TrimSpace(b.Data) == "" || strings.TrimSpace(b.MimeType) == "" {
				return errors.New("invalid Antigravity audio attachment")
			}
		case "resource":
			if !info.EmbeddedContext {
				return errors.New("Antigravity does not support text attachments")
			}
			if b.Resource == nil {
				return errors.New("invalid Antigravity resource attachment")
			}
			hasText := b.Resource.Text != ""
			hasBlob := b.Resource.Blob != ""
			if hasText == hasBlob {
				return errors.New("invalid Antigravity resource attachment")
			}
			if hasBlob && !info.Audio {
				return errors.New("Antigravity does not support media resource attachments")
			}
		default:
			return errors.New("invalid Antigravity prompt block")
		}
	}
	return nil
}

func (c *Client) PromptBlocksWithSent(ctx context.Context, sessionID, turnID string, blocks []PromptBlock, sent func()) (string, error) {
	stop, _, err := c.PromptBlocksWithSentUsage(ctx, sessionID, turnID, blocks, sent)
	return stop, err
}

// PromptBlocksWithSentUsage executes a turn and returns stop reason plus summed ACP turn usage if reported.
func (c *Client) PromptBlocksWithSentUsage(ctx context.Context, sessionID, turnID string, blocks []PromptBlock, sent func()) (string, *PromptUsage, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if !validID(turnID) {
		return "", nil, errors.New("invalid Antigravity turn or text prompt")
	}
	if err := validatePromptBlocks(c.info, blocks); err != nil {
		return "", nil, err
	}
	c.mu.Lock()
	session := c.sessions[sessionID]
	if c.closed || session == nil || !session.loaded || session.loading || session.setting || session.turn != nil {
		c.mu.Unlock()
		return "", nil, errors.New("Antigravity session is unavailable for a new prompt")
	}
	turn := &promptTurn{id: turnID, sent: make(chan struct{}), done: make(chan struct{}), active: 1}
	session.turn = turn
	c.mu.Unlock()
	stop, usage, err := c.promptRequest(ctx, sessionID, blocks, func() {
		close(turn.sent)
		if sent != nil {
			sent()
		}
	})
	c.finishPrompt(session, turn, stop, usage, err)
	<-turn.done
	c.mu.Lock()
	result, finalErr := turn.result, turn.err
	var finalUsage *PromptUsage
	if turn.usage != nil {
		u := *turn.usage
		finalUsage = &u
	}
	c.mu.Unlock()
	return result, finalUsage, finalErr
}

// SteerWithSent submits a single additional text prompt under an existing local turn.
func (c *Client) SteerWithSent(ctx context.Context, sessionID, turnID, text string, sent func()) error {
	return c.SteerBlocksWithSent(ctx, sessionID, turnID, []PromptBlock{{Type: "text", Text: text}}, sent)
}

// SteerBlocksWithSent submits an additional prompt with optional attachment blocks under an existing local turn.
func (c *Client) SteerBlocksWithSent(ctx context.Context, sessionID, turnID string, blocks []PromptBlock, sent func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !supportsSteeringVersion(c.info.Version) || validatePromptBlocks(c.info, blocks) != nil {
		return errors.New("Antigravity steering is unavailable")
	}
	c.mu.Lock()
	session := c.sessions[sessionID]
	if c.closed || session == nil || session.turn == nil || session.turn.id != turnID || session.turn.steerWriting || session.turn.stopRequested || session.turn.active == 0 || session.turn.active >= maxActiveTurnPrompts {
		c.mu.Unlock()
		return errors.New("Antigravity turn is unavailable for steering")
	}
	turn := session.turn
	select {
	case <-turn.sent:
	default:
		c.mu.Unlock()
		return errors.New("Antigravity turn is not yet sent")
	}
	turn.active++
	turn.steerWriting = true
	turn.steerSent = make(chan struct{})
	steerSent := turn.steerSent
	c.mu.Unlock()
	var once sync.Once
	markSent := func() {
		once.Do(func() {
			c.mu.Lock()
			turn.steerWriting = false
			c.mu.Unlock()
			close(steerSent)
		})
	}
	written := func() {
		markSent()
		if sent != nil {
			sent()
		}
	}
	stop, usage, err := c.promptRequest(ctx, sessionID, blocks, written)
	markSent()
	c.finishPrompt(session, turn, stop, usage, err)
	return err
}

func (c *Client) promptRequest(ctx context.Context, sessionID string, blocks []PromptBlock, sent func()) (string, *PromptUsage, error) {
	raw, err := c.request(ctx, "session/prompt", map[string]any{"sessionId": sessionID, "prompt": blocks}, sent)
	if err != nil {
		return "", nil, err
	}
	var result struct {
		Stop  string       `json:"stopReason"`
		Usage *PromptUsage `json:"usage"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Stop == "" {
		c.process.Close()
		return "", nil, errors.New("invalid Antigravity turn result")
	}
	var usage *PromptUsage
	if result.Usage != nil {
		u := *result.Usage
		if u.InputTokens < 0 {
			u.InputTokens = 0
		}
		if u.OutputTokens < 0 {
			u.OutputTokens = 0
		}
		if u.CachedReadTokens < 0 {
			u.CachedReadTokens = 0
		}
		if u.CachedWriteTokens < 0 {
			u.CachedWriteTokens = 0
		}
		if u.ThoughtTokens < 0 {
			u.ThoughtTokens = 0
		}
		if u.TotalTokens < 0 {
			u.TotalTokens = 0
		}
		usage = &u
	}
	return result.Stop, usage, nil
}

func (c *Client) finishPrompt(session *sessionState, turn *promptTurn, stop string, usage *PromptUsage, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		turn.err = err
	}
	if stop == "cancelled" || turn.result == "" || (turn.result == "end_turn" && stop != "") {
		turn.result = stop
	}
	if usage != nil {
		if turn.usage == nil {
			u := *usage
			turn.usage = &u
		} else {
			turn.usage.InputTokens += usage.InputTokens
			turn.usage.OutputTokens += usage.OutputTokens
			turn.usage.CachedReadTokens += usage.CachedReadTokens
			turn.usage.CachedWriteTokens += usage.CachedWriteTokens
			turn.usage.ThoughtTokens += usage.ThoughtTokens
			turn.usage.TotalTokens += usage.TotalTokens
		}
	}
	turn.active--
	if turn.active == 0 {
		c.clearTurnPermissions(turn)
		c.clearTurnQuestions(turn)
		if !turn.cancelling {
			session.turn = nil
		}
		close(turn.done)
	}
}

func (c *Client) Cancel(ctx context.Context, sessionID, turnID string) error {
	c.mu.Lock()
	session := c.sessions[sessionID]
	if session == nil || session.turn == nil || session.turn.id != turnID {
		c.mu.Unlock()
		return errors.New("Antigravity turn is no longer active")
	}
	turn := session.turn
	c.mu.Unlock()
	select {
	case <-turn.sent:
	case <-turn.done:
		return errors.New("Antigravity turn is no longer active")
	case <-ctx.Done():
		return ctx.Err()
	}
	c.mu.Lock()
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return err
	}
	if session.turn != turn || turn.stopRequested {
		c.mu.Unlock()
		return errors.New("Antigravity turn is no longer active")
	}
	// Keep the session reserved until cancel is written, even if prompt finishes.
	turn.cancelling = true
	turn.stopRequested = true
	steerSent := turn.steerSent
	c.clearTurnPermissions(turn)
	c.clearPendingQuestions(turn)
	c.mu.Unlock()
	if steerSent != nil {
		select {
		case <-steerSent:
		case <-ctx.Done():
			c.process.Close()
			return errors.New("Antigravity cancellation delivery could not be confirmed")
		}
	}
	stop := context.AfterFunc(ctx, c.process.Close)
	c.questionWrites.Lock()
	err := ctx.Err()
	if err == nil {
		err = c.process.Notify("session/cancel", map[string]string{"sessionId": sessionID})
	}
	c.questionWrites.Unlock()
	stop()
	if err != nil {
		c.process.Close()
	}
	c.mu.Lock()
	turn.cancelling = false
	select {
	case <-turn.done:
		session.turn = nil
	default:
	}
	c.mu.Unlock()
	if err != nil {
		return errors.New("Antigravity cancellation delivery could not be confirmed")
	}
	return nil
}

func (c *Client) handleUpdate(raw json.RawMessage, emit func(Update)) {
	var event struct {
		ID     string `json:"sessionId"`
		Update struct {
			Kind              string          `json:"sessionUpdate"`
			MessageID         string          `json:"messageId"`
			AvailableCommands json.RawMessage `json:"availableCommands"`
			CurrentModeID     string          `json:"currentModeId"`
			Content           json.RawMessage `json:"content"`
			ConfigOptions     []nativeOption  `json:"configOptions"`
			Used              json.RawMessage `json:"used"`
			Size              json.RawMessage `json:"size"`
			Name              string          `json:"name"`
			Title             string          `json:"title"`
			ToolCallID        string          `json:"toolCallId"`
			Status            string          `json:"status"`
			ToolKind          string          `json:"kind"`
			Locations         json.RawMessage `json:"locations"`
			RawInput          json.RawMessage `json:"rawInput"`
			RawOutput         json.RawMessage `json:"rawOutput"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &event) != nil {
		return
	}
	if event.Update.Kind == "available_commands_update" {
		c.updateCommands(event.ID, event.Update.AvailableCommands)
		return
	}
	if event.Update.Kind == "current_mode_update" {
		c.mu.Lock()
		session := c.sessions[event.ID]
		var snapshot []Option
		if session != nil && session.loaded {
			for i := range session.options {
				option := &session.options[i]
				if option.ID == "mode" && slices.ContainsFunc(option.Values, func(v OptionValue) bool { return v.Value == event.Update.CurrentModeID }) {
					if session.modeTarget != "" && session.modeTarget != event.Update.CurrentModeID {
						session.modeConflict = true
					}
					if option.CurrentValue != event.Update.CurrentModeID {
						option.CurrentValue = event.Update.CurrentModeID
						session.optionsVersion++
					}
					for _, value := range session.options {
						value.Values = append([]OptionValue(nil), value.Values...)
						snapshot = append(snapshot, value)
					}
					break
				}
			}
		}
		c.mu.Unlock()
		if snapshot != nil && emit != nil {
			emit(Update{SessionID: event.ID, Kind: "options_update", Options: snapshot})
		}
		return
	}
	if event.Update.Kind == "config_option_update" {
		c.mu.Lock()
		session := c.sessions[event.ID]
		if session != nil && event.Update.ConfigOptions != nil {
			options := parseOptions(event.Update.ConfigOptions)
			// AGY can echo the previous acknowledgement during the next change.
			if !reflect.DeepEqual(session.options, options) {
				session.options = options
				session.optionsVersion++
			}
		}
		var model string
		if session != nil {
			for _, option := range session.options {
				if option.ID == "model" {
					model = option.CurrentValue
				}
			}
		}
		var snapshot []Option
		if session != nil {
			for _, option := range session.options {
				option.Values = append([]OptionValue(nil), option.Values...)
				snapshot = append(snapshot, option)
			}
		}
		c.mu.Unlock()
		if session != nil && emit != nil {
			emit(Update{SessionID: event.ID, Kind: "options_update", Options: snapshot})
		}
		if model != "" && emit != nil {
			emit(Update{SessionID: event.ID, Kind: "model_update", Model: model})
		}
		return
	}
	update := Update{SessionID: event.ID, Kind: event.Update.Kind}
	switch event.Update.Kind {
	case "usage_update":
		if len(event.Update.Used) == 0 || len(event.Update.Size) == 0 || json.Unmarshal(event.Update.Used, &update.Used) != nil || json.Unmarshal(event.Update.Size, &update.Size) != nil || string(event.Update.Used) == "null" || string(event.Update.Size) == "null" || update.Used < 0 || update.Size <= 0 {
			return
		}
	case "session_info_update":
		update.Text = event.Update.Title
	case "agent_message_chunk", "agent_thought_chunk", "user_message_chunk":
		if (event.Update.Kind == "agent_message_chunk" || event.Update.Kind == "agent_thought_chunk") && safeScalar(event.Update.MessageID, 128) {
			update.MessageID = event.Update.MessageID
		}
		var content struct {
			Type, Text, URI, MimeType string
			Resource                  struct{ URI, MimeType string }
		}
		if json.Unmarshal(event.Update.Content, &content) != nil {
			return
		}
		switch content.Type {
		case "text":
			update.Text = content.Text
		case "image", "audio", "resource_link":
			if event.Update.Kind != "user_message_chunk" {
				return
			}
			update.URI = content.URI
			update.MIME = content.MimeType
		case "resource":
			if event.Update.Kind != "user_message_chunk" {
				return
			}
			update.URI = content.Resource.URI
			update.MIME = content.Resource.MimeType
		default:
			return
		}
		if content.Type != "text" && update.URI == "" {
			return
		}
	case "tool_call", "tool_call_update":
		if !safeScalar(event.Update.ToolCallID, 256) {
			return
		}
		update.ToolCallID = event.Update.ToolCallID
		if safeScalar(event.Update.Name, 64) {
			update.ToolName = event.Update.Name
		}
		if safeScalar(event.Update.ToolKind, 32) {
			update.ToolKind = event.Update.ToolKind
		}
		update.ToolTitle = cleanSingleLine(event.Update.Title, 256)
		if event.Update.Status == "completed" {
			update.Diffs, update.DiffsTruncated = decodeDiffs(event.Update.Content)
		}
		switch event.Update.Status {
		case "pending", "in_progress", "completed", "failed", "cancelled":
			update.Status = event.Update.Status
		}
		update.Subagent = event.Update.Name == "invoke_subagent"
		var input struct{ Role, CommandLine string }
		_ = json.Unmarshal(event.Update.RawInput, &input)
		if update.Subagent && safeScalar(input.Role, 64) {
			update.Role = input.Role
		}
		update.CommandTool = event.Update.Name == "run_command" && event.Update.ToolKind == "execute"
		update.ForeignTool = (event.Update.Name != "" && event.Update.Name != "run_command") || (event.Update.ToolKind != "" && event.Update.ToolKind != "execute")
		if update.CommandTool {
			update.Command = boundedUTF8(input.CommandLine, 4<<10)
		} else if !update.Subagent {
			update.ToolPath, update.ToolQuery, update.ToolURL = extractToolMetadata(event.Update.RawInput, event.Update.Locations)
		}
		if !update.ForeignTool {
			var output struct {
				Output   string `json:"output"`
				ExitCode *int   `json:"exit_code"`
			}
			if json.Unmarshal(event.Update.RawOutput, &output) == nil {
				update.Output = boundedOutput(output.Output)
				update.ExitCode = output.ExitCode
			}
		}
	default:
		return
	}
	c.mu.Lock()
	session := c.sessions[event.ID]
	if session == nil || (event.Update.Kind != "session_info_update" && event.Update.Kind != "usage_update" && !session.loading && session.turn == nil) {
		c.mu.Unlock()
		return
	}
	if update.Kind == "usage_update" {
		for _, option := range session.options {
			if option.ID == "model" {
				update.Model = option.CurrentValue
			}
		}
	}
	if session.turn != nil {
		update.TurnID = session.turn.id
	}
	c.mu.Unlock()
	if emit != nil {
		emit(update)
	}
}

// decodeDiffs accepts only ACP diff blocks and bounds data before it reaches the router queue.
func decodeDiffs(raw json.RawMessage) ([]Diff, bool) {
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) != nil || len(blocks) > 128 {
		return nil, false
	}
	var result []Diff
	total := 0
	for _, block := range blocks {
		var d struct {
			Type    string          `json:"type"`
			Path    string          `json:"path"`
			OldText json.RawMessage `json:"oldText"`
			NewText json.RawMessage `json:"newText"`
		}
		if json.Unmarshal(block, &d) != nil || d.Type != "diff" || !filepath.IsAbs(d.Path) || len(d.Path) > 4096 || filepath.Clean(d.Path) != d.Path || !safeDiffText(d.Path, false) {
			continue
		}
		var old, newText string
		if len(d.OldText) == 0 || (string(d.OldText) != "null" && json.Unmarshal(d.OldText, &old) != nil) || len(d.NewText) == 0 || string(d.NewText) == "null" || json.Unmarshal(d.NewText, &newText) != nil || !safeDiffText(old, true) || !safeDiffText(newText, true) {
			continue
		}
		total += len(d.Path) + len(old) + len(newText)
		if total > 128<<10 || len(result) >= 16 {
			return result, true
		}
		result = append(result, Diff{Path: d.Path, OldText: old, NewText: newText})
	}
	return result, false
}

func safeDiffText(s string, multiline bool) bool {
	if !utf8.ValidString(s) || len(s) > 64<<10 {
		return false
	}
	for _, r := range s {
		if r < 32 || r == 127 {
			if !multiline || (r != '\n' && r != '\r' && r != '\t') {
				return false
			}
		}
	}
	return true
}

func boundedUTF8(s string, max int) string {
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func cleanSingleLine(s string, max int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	var out strings.Builder
	for _, r := range s {
		if r < 32 || r == 127 {
			continue
		}
		if out.Len()+utf8.RuneLen(r) > max {
			break
		}
		out.WriteRune(r)
	}
	return strings.TrimSpace(out.String())
}

func firstStringField(fields map[string]json.RawMessage, max int, keys ...string) string {
	for _, key := range keys {
		raw, ok := fields[key]
		if !ok || len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var val string
		if json.Unmarshal(raw, &val) != nil {
			continue
		}
		if clean := cleanSingleLine(val, max); clean != "" {
			return clean
		}
	}
	return ""
}

func extractToolMetadata(rawInput, rawLocations json.RawMessage) (path, query, rawURL string) {
	if len(rawInput) > 0 && len(rawInput) <= 64*1024 && utf8.Valid(rawInput) {
		var fields map[string]json.RawMessage
		if json.Unmarshal(rawInput, &fields) == nil && fields != nil {
			path = firstStringField(fields, 4096, "Path", "path", "TargetFile", "DirectoryPath", "SearchPath")
			query = firstStringField(fields, 512, "query", "Query", "pattern", "Pattern")
			if candidate := firstStringField(fields, 1024, "url", "URL", "Url"); strings.HasPrefix(candidate, "https://") || strings.HasPrefix(candidate, "http://") {
				rawURL = candidate
			}
		}
	}
	if path == "" && len(rawLocations) > 0 && len(rawLocations) <= 32*1024 && utf8.Valid(rawLocations) {
		var locs []struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(rawLocations, &locs) == nil {
			for _, loc := range locs {
				if clean := cleanSingleLine(loc.Path, 4096); clean != "" {
					path = clean
					break
				}
			}
		}
	}
	return path, query, rawURL
}

func boundedOutput(s string) string {
	const limit = 64 << 10
	const marker = "\n[Output truncated at 64 KiB]"
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= limit {
		return s
	}
	return boundedUTF8(s, limit-len(marker)) + marker
}

func safeScalar(value string, max int) bool {
	if value == "" || len(value) > max {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-.", r)) {
			return false
		}
	}
	return true
}

func (c *Client) call(ctx context.Context, method string, params, dst any) error {
	raw, err := c.request(ctx, method, params, nil)
	if err != nil {
		return err
	}
	if string(raw) == "null" || json.Unmarshal(raw, dst) != nil {
		return errors.New("invalid Antigravity ACP response")
	}
	return nil
}

func (c *Client) request(ctx context.Context, method string, params any, sent func()) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// The RPC deadline must also interrupt a pipe write to a stalled child.
	stop := context.AfterFunc(ctx, c.process.Close)
	defer stop()
	raw, err := c.process.CallWithSent(ctx, method, params, sent)
	if err != nil {
		return nil, c.exchangeError(err)
	}
	return raw, nil
}

func (c *Client) exchangeError(err error) error {
	var rejected *diagnostic.RPCError
	if errors.As(err, &rejected) {
		if rejected.Code() == -32000 {
			return ErrAuthenticationRequired
		}
		if rejected.Code() == -32002 {
			return errSessionNotFound
		}
		return ErrRequestRejected
	}
	// The native request may still be running. Retire this connection before
	// admitting another request that could receive the first request's updates.
	c.process.Close()
	c.Close()
	return errors.New("Antigravity ACP exchange failed; refresh the session before retrying")
}

func validID(id string) bool {
	return id != "" && len(id) <= 256 && !strings.ContainsAny(id, "\r\n\x00")
}

// clearTurnPermissions requires c.mu.
func (c *Client) clearTurnPermissions(turn *promptTurn) {
	for id, p := range c.permissions {
		if p.turn == turn {
			delete(c.permissions, id)
		}
	}
}

func (c *Client) handlePermission(ctx context.Context, nativeID, raw json.RawMessage, callback func(PermissionRequest) bool) {
	var input struct {
		SessionID string          `json:"sessionId"`
		ToolCall  json.RawMessage `json:"toolCall"`
		Options   []struct {
			ID   string `json:"optionId"`
			Kind string `json:"kind"`
		} `json:"options"`
		Meta json.RawMessage `json:"_meta"`
	}
	if validPermissionEnvelope(raw) && json.Unmarshal(raw, &input) == nil && callback != nil {
		c.mu.Lock()
		session := c.sessions[input.SessionID]
		if !c.closed && session != nil && session.turn != nil && !session.turn.stopRequested && len(c.permissions) < 128 {
			for _, pending := range c.permissions {
				if string(pending.nativeID) == string(nativeID) {
					clear(c.permissions)
					c.mu.Unlock()
					c.process.Close()
					return
				}
			}
			p, reviewable := permissionDetails(input.ToolCall, c.cwd)
			if o, trig, det := parseAutoReviewMeta(input.Meta); o != "" || trig != "" || det != "" {
				if o != "" {
					p.AutoReviewOutcome = o
				}
				if trig != "" {
					p.AutoReviewTrigger = trig
				}
				if det != "" {
					p.AutoReviewDetails = det
				}
			}
			p.SessionID = input.SessionID
			p.TurnID = session.turn.id
			var allows, denies int
			ids := make(map[string]int)
			for _, option := range input.Options {
				ids[option.ID]++
			}
			for _, option := range input.Options {
				validUnique := validID(option.ID) && ids[option.ID] == 1
				switch option.Kind {
				case "allow_once":
					allows++
					if validUnique {
						p.AllowOption = option.ID
					}
				case "reject_once":
					denies++
					if validUnique {
						p.DenyOption = option.ID
					}
				}
			}
			if allows != 1 || !reviewable {
				p.AllowOption = ""
			}
			if denies != 1 {
				p.DenyOption = ""
			}
			c.nextPermission++
			p.ID = strconv.FormatUint(c.nextPermission, 10)
			c.permissions[p.ID] = pendingPermission{nativeID: append(json.RawMessage(nil), nativeID...), request: p, turn: session.turn}
			c.bindNativeRequestLocked(nativeQuestionID(nativeID), session.turn)
			c.mu.Unlock()
			if callback(p) {
				return
			}
			c.mu.Lock()
			_, pending := c.permissions[p.ID]
			delete(c.permissions, p.ID)
			if pending {
				c.beginNativeResponseLocked(nativeQuestionID(nativeID))
			}
			c.mu.Unlock()
			if !pending {
				return
			}
			c.queuePermissionCancel(ctx, nativeID)
			return
		}
		c.mu.Unlock()
	}
	c.queuePermissionCancel(ctx, nativeID)
}

func (c *Client) queuePermissionCancel(ctx context.Context, nativeID json.RawMessage) {
	c.queueReply(func() {
		if !c.closedForResponses() {
			c.finishNativeResponse(nativeID, c.process.Respond(ctx, nativeID, json.RawMessage(`{"outcome":{"outcome":"cancelled"}}`)))
		}
	})
}

// ReplyPermission sends at most one response for an active native request.
func (c *Client) ReplyPermission(ctx context.Context, requestID, optionID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	p, ok := c.permissions[requestID]
	if c.closed || !ok || p.turn.stopRequested || (optionID != "" && optionID != p.request.AllowOption && optionID != p.request.DenyOption) {
		c.mu.Unlock()
		return errors.New("Antigravity permission is unavailable or option is invalid")
	}
	delete(c.permissions, requestID)
	c.beginNativeResponseLocked(nativeQuestionID(p.nativeID))
	c.mu.Unlock()
	outcome := map[string]string{"outcome": "cancelled"}
	if optionID != "" {
		outcome = map[string]string{"outcome": "selected", "optionId": optionID}
	}
	result, _ := json.Marshal(map[string]any{"outcome": outcome})
	stop := context.AfterFunc(ctx, c.process.Close)
	err := c.process.Respond(ctx, p.nativeID, result)
	stop()
	c.finishNativeResponse(p.nativeID, err)
	if err != nil {
		c.process.Close()
		c.mu.Lock()
		clear(c.permissions)
		c.mu.Unlock()
		return errors.New("Antigravity permission delivery could not be confirmed")
	}
	return nil
}
