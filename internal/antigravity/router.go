// Package antigravity adapts ACP sessions to the Modex chat protocol.
package antigravity

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/diagnostic"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/goal"
	"github.com/warmdev/modex/internal/hoststate"
)

const prefix = "agy:"
const maxState = 4 << 20

type record struct {
	ID                  string `json:"id"`
	Native              string `json:"native_id"`
	Workspace           string `json:"workspace"`
	Project             string `json:"project_id,omitempty"`
	Projectless         bool   `json:"projectless,omitempty"`
	Model               string `json:"model,omitempty"`
	Thinking            string `json:"thinking,omitempty"`
	Mode                string `json:"mode,omitempty"`
	ModeRestoreRequired bool   `json:"mode_restore_required,omitempty"`
	Name                string `json:"name,omitempty"`
	CustomName          bool   `json:"custom_name,omitempty"`
	Archived            bool         `json:"archived,omitempty"`
	Deleted             bool         `json:"deleted,omitempty"`
	ForkContext         string       `json:"fork_context,omitempty"`
	Goal                *goal.Record `json:"goal,omitempty"`
}
type message struct {
	ID              string                 `json:"id"`
	NativeMessageID string                 `json:"native_message_id,omitempty"`
	Role            string                 `json:"role"`
	Text            string                 `json:"text"`
	Command      string                 `json:"command,omitempty"`
	ExitCode     *int                   `json:"exit_code,omitempty"`
	Turn         string                 `json:"turn_id,omitempty"`
	Status       string                 `json:"status,omitempty"`
	StartedAtMs  *int64                 `json:"started_at_ms,omitempty"`
	ElapsedMs    *int64                 `json:"elapsed_ms,omitempty"`
	DurationMs   *int64                 `json:"duration_ms,omitempty"`
	PlanProposal bool                   `json:"plan_proposal,omitempty"`
	PlanHandled  bool                   `json:"plan_handled,omitempty"`
	Notice       *diagnostic.TurnNotice `json:"turn_notice,omitempty"`
	Activity     *invocationItem        `json:"activity_item,omitempty"`
	Attachments  []attachment           `json:"attachments,omitempty"`
}
type contextUsage struct {
	Last struct {
		TotalTokens int64 `json:"totalTokens"`
	} `json:"last"`
	ModelContextWindow int64 `json:"modelContextWindow"`
}
type loadWait struct {
	done chan struct{}
	err  error
}
type chat struct {
	usage      *contextUsage
	usageModel string
	record
	loaded                bool
	loading               bool
	loadWait              *loadWait
	active                string
	turnMode              string
	turnStartedAt         time.Time
	turnStartTokens       int64
	messages              []message
	calls                 map[string]invocationTarget
	replayCalls           map[string]int
	deferredSubagents     map[string]string
	claimedSubagents      map[string]bool
	commandCalls          map[string]commandState
	webCalls              map[string]commandState
	exploreCalls          map[string]commandState
	diffCalls             map[string]bool
	reasoningOpen         string
	setting, optionsDirty bool
	titleDirty            bool
	emit                  func(string, json.RawMessage)
	admitting             bool
	queued                []acp.Update
	stagedDecisions       []string
	segment               int
	finishPending         *turnOutcome
	queuedBytes           int
	queueOverflow         bool
	transcriptSize        int64
	transcriptModTime     time.Time
	lastModexTurnEnd      time.Time
}
type pending struct {
	request  acp.PermissionRequest
	question *acp.QuestionRequest
	thread   string
	client   *acp.Client
	event    map[string]any
	staged   bool
}
type discoveryCacheKey struct {
	workspace string
	all       bool
}
type discoveryCacheEntry struct {
	at     time.Time
	envKey string
}
type readinessCacheKey struct {
	workspace string
	envKey    string
}
type readinessCacheEntry struct {
	at    time.Time
	entry map[string]any
}
type Router struct {
	ctx                      context.Context
	cancel                   context.CancelFunc
	binary, workspace, state string
	mu                       sync.Mutex
	chats                    map[string]*chat
	clients                  map[string]*acp.Client
	pending                  map[string]pending
	handledPlans             map[string]bool
	registration             chan struct{}
	loadErr                  error
	sshConnection            string
	discoveryTTL             time.Duration
	discoveryAt              map[discoveryCacheKey]discoveryCacheEntry
	discoveryRefreshing      bool
	discoveryWG              sync.WaitGroup
	discoveryLock            chan struct{}
	discoveryClient          *acp.Client
	discoveryWorkspace       string
	discoveryEnvKey          string
	quotaTTL                 time.Duration
	quotaMu                  sync.Mutex
	quotaGroups              []quotaGroup
	quotaCredits             *creditsInfo
	quotaAt                  time.Time
	creditsAt                time.Time
	quotaRefreshing          bool
	quotaWait                chan struct{}
	activeQuotaModel         string
	lastQuotaJSON            string
	quotaEmit                func(string, json.RawMessage)
	quotaWG                  sync.WaitGroup
	closing                  bool
	skillsTTL                time.Duration
	skillsMu                 sync.Mutex
	skillsCached             []installedSkill
	skillsWorkspace          string
	skillsAt                 time.Time
	modelsTTL                time.Duration
	modelsMu                 sync.Mutex
	modelsCached             []modelEntry
	modelsWorkspace          string
	modelsAt                 time.Time
	modelsRefreshing         bool
	modelsWG                 sync.WaitGroup
	readinessTTL             time.Duration
	readinessMu              sync.Mutex
	readinessCache           map[readinessCacheKey]readinessCacheEntry
	readinessInflight        map[readinessCacheKey]chan struct{}
	readinessWarm            bool
	readinessWG              sync.WaitGroup
	brainDirs                []string
	subagents                map[string]subagentRef
	subagentWatching         map[string]bool
	subagentWG               sync.WaitGroup
	subagentPoll             time.Duration
	goalWG                   sync.WaitGroup
	coordinator              *execution.Coordinator
	settingsMu               sync.Mutex
	settingsPath             string
	cachedOrchCfg            agyOrchestratorConfig
	lastModels               []modelEntry
	lastModelsWS             string
	staleClients             map[*acp.Client]bool
}

// SetExecutionCoordinator attaches a shared cross-runtime execution coordinator.
func (r *Router) SetExecutionCoordinator(c *execution.Coordinator) {
	r.mu.Lock()
	r.coordinator = c
	r.mu.Unlock()
}

// HasPendingDecision reports whether threadID currently has an unresolved Antigravity permission or question.
func (r *Router) HasPendingDecision(threadID string) bool {
	if r == nil || threadID == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.pending {
		if p.thread == threadID {
			return true
		}
	}
	return false
}

func (r *Router) SetDiscoveryCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.discoveryTTL = ttl
	r.mu.Unlock()
}

func (r *Router) SetUsageCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.quotaTTL = ttl
	r.mu.Unlock()
}

func (r *Router) SetSkillsCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.skillsTTL = ttl
	r.mu.Unlock()
}

func (r *Router) SetReadinessCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.readinessTTL = ttl
	r.mu.Unlock()
}

// InvalidateReadinessCache drops cached readiness results cleanly.
func (r *Router) InvalidateReadinessCache() {
	r.readinessMu.Lock()
	r.readinessCache = map[readinessCacheKey]readinessCacheEntry{}
	r.readinessMu.Unlock()
}

func (r *Router) WarmReadiness() {
	r.mu.Lock()
	if r.closing || r.readinessTTL <= 0 || r.workspace == "" || r.readinessWarm || r.ctx == nil || r.ctx.Err() != nil {
		r.mu.Unlock()
		return
	}
	r.readinessWarm = true
	workspace := r.workspace
	r.readinessWG.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.readinessWG.Done()
		defer func() {
			r.mu.Lock()
			r.readinessWarm = false
			r.mu.Unlock()
		}()
		_ = r.Readiness(r.ctx, workspace)
	}()
}

func (r *Router) SetSSHConnection(value string) {
	r.mu.Lock()
	r.sshConnection = value
	r.mu.Unlock()
}

// childEnvironment is called with r.mu held.
func (r *Router) childEnvironment() []string {
	env := os.Environ()
	if r.sshConnection != "" {
		env = append(env, "SSH_CONNECTION="+r.sshConnection)
	}
	return acp.Environment(env)
}

func New(ctx context.Context, binary, defaultWorkspace, stateDir string) *Router {
	c, cancel := context.WithCancel(ctx)
	r := &Router{ctx: c, cancel: cancel, binary: binary, workspace: defaultWorkspace, state: filepath.Join(stateDir, "antigravity-threads.json"), chats: map[string]*chat{}, clients: map[string]*acp.Client{}, pending: map[string]pending{}, registration: make(chan struct{}, 1), discoveryLock: make(chan struct{}, 1)}
	data, err := os.ReadFile(r.state)
	if err != nil && !os.IsNotExist(err) {
		r.loadErr = errors.New("cannot read Antigravity session state")
	}
	if err == nil {
		var records []record
		if len(data) > maxState || json.Unmarshal(data, &records) != nil {
			r.loadErr = errors.New("invalid Antigravity session state")
		} else {
			for _, v := range records {
				if !strings.HasPrefix(v.ID, prefix) || !valid(v.ID) || !valid(v.Native) || !filepath.IsAbs(v.Workspace) || r.chats[v.ID] != nil {
					r.loadErr = errors.New("invalid Antigravity session state")
					break
				}
				goal.NormalizeOnLoad(v.Goal)
				r.chats[v.ID] = &chat{record: v}
			}
		}
	}
	return r
}
func (r *Router) Close() {
	r.cancel()
	r.mu.Lock()
	r.closing = true
	clients := r.clients
	r.clients = map[string]*acp.Client{}
	for id, p := range r.pending {
		r.resolveDecisionLocked(id, p)
	}
	r.mu.Unlock()
	for _, c := range clients {
		c.Close()
	}
	r.closeDiscoveryClient()
	r.discoveryWG.Wait()
	r.quotaWG.Wait()
	r.subagentWG.Wait()
	r.readinessWG.Wait()
	r.goalWG.Wait()
	r.modelsWG.Wait()
}
func valid(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 4096 && !strings.ContainsAny(s, "\r\n\x00")
}
func title(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 512 || !utf8.ValidString(s) {
		return ""
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return ""
		}
	}
	return s
}
func uid() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}
func canonical(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("workspace must be absolute")
	}
	p, e := filepath.EvalSymlinks(path)
	if e != nil {
		return "", errors.New("workspace is unavailable")
	}
	info, e := os.Stat(p)
	if e != nil || !info.IsDir() {
		return "", errors.New("workspace is unavailable")
	}
	return p, nil
}

func canonicalAllowDeleted(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	cur := filepath.Clean(path)
	var suffix []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{filepath.Clean(resolved)}, suffix...)
			return filepath.Join(parts...)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(path)
		}
		suffix = append([]string{filepath.Base(cur)}, suffix...)
		cur = parent
	}
}
func (r *Router) saveLocked() error {
	if r.loadErr != nil {
		return r.loadErr
	}
	records := make([]record, 0, len(r.chats))
	for _, c := range r.chats {
		records = append(records, c.record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].ID < records[j].ID })
	data, e := json.Marshal(records)
	if e != nil || len(data) > maxState {
		return errors.New("Antigravity session state exceeds limit")
	}
	f, e := os.CreateTemp(filepath.Dir(r.state), ".antigravity-*")
	if e != nil {
		return errors.New("cannot save Antigravity session")
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(data)
	}
	if e == nil {
		e = f.Sync()
	}
	if e2 := f.Close(); e == nil {
		e = e2
	}
	if e == nil {
		e = os.Rename(name, r.state)
	}
	if e != nil {
		return errors.New("cannot save Antigravity session")
	}
	for _, c := range r.chats {
		c.optionsDirty = false
		c.titleDirty = false
	}
	return nil
}
func thread(c *chat) map[string]any {
	m := map[string]any{"id": c.ID, "cwd": c.Workspace, "agent": "antigravity", "modelProvider": "antigravity", "status": map[string]any{"type": "idle"}}
	if name := title(c.Name); name != "" {
		m["name"] = name
	}
	if c.Project != "" {
		m["projectId"] = c.Project
	} else if c.Projectless {
		m["projectless"] = true
	}
	if c.active != "" {
		m["status"] = map[string]any{"type": "active"}
	}
	return m
}
func session(c *chat) map[string]any {
	modelID := c.Model
	if isOrchestratorModel(modelID) {
		modelID = canonicalOrchestratorModelID
	}
	m := map[string]any{"thread": thread(c), "model": modelID}
	if c.Thinking != "" {
		m["effort"] = c.Thinking
	}
	if c.Mode != "" {
		m["collaboration_mode"] = c.Mode
	}
	return m
}
func effectiveChatModeLocked(c *chat, client *acp.Client) string {
	if c != nil && c.Mode != "" {
		return c.Mode
	}
	if client != nil && c != nil && c.Native != "" {
		for _, opt := range client.Options(c.Native) {
			if opt.ID == modeOption && opt.CurrentValue != "" {
				return opt.CurrentValue
			}
		}
	}
	return "default"
}
func (r *Router) Threads() []map[string]any {
	return r.ThreadsFiltered(false)
}
// IsThreadBusy reports whether an Antigravity conversation is currently active,
// mutating options, or awaiting a pending decision.
func (r *Router) IsThreadBusy(id string) bool {
	if r == nil || id == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.chats[id]
	if c == nil || c.Deleted {
		return false
	}
	return c.active != "" || c.setting || r.hasPendingDecisionsLocked(c.ID)
}

func (r *Router) ThreadsFiltered(archived bool) []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]map[string]any, 0, len(r.chats))
	for _, c := range r.chats {
		if c.Deleted || c.Archived != archived {
			continue
		}
		out = append(out, thread(c))
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["id"].(string) < out[j]["id"].(string) })
	return out
}
func emitEvent(emit func(string, json.RawMessage), method string, params any) {
	if emit == nil {
		return
	}
	b, e := json.Marshal(params)
	if e == nil {
		emit(method, b)
	}
}
func (r *Router) client(workspace string) (*acp.Client, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c := r.clients[workspace]; c != nil {
		return c, nil
	}
	var c *acp.Client
	var e error
	c, e = acp.StartWithChatHandlers(r.ctx, r.binary, workspace, r.childEnvironment(),
		func(u acp.Update) { r.update(workspace, &c, u) },
		func(p acp.PermissionRequest) bool { return r.permission(workspace, &c, p) },
		func(q acp.QuestionRequest) bool { return r.question(workspace, &c, q) },
	)
	if e != nil {
		return nil, e
	}
	r.clients[workspace] = c
	return c, nil
}
func (r *Router) update(workspace string, source **acp.Client, u acp.Update) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var client *acp.Client
	if source != nil {
		client = *source
	}
	if r.clients[workspace] != client {
		return
	}
	var c *chat
	for _, candidate := range r.chats {
		if candidate.Workspace == workspace && candidate.Native == u.SessionID {
			c = candidate
			break
		}
	}
	if c == nil {
		return
	}
	if c.admitting {
		for _, d := range u.Diffs {
			c.queuedBytes += len(d.Path) + len(d.OldText) + len(d.NewText)
		}
		c.queuedBytes += len(u.Text) + len(u.URI) + len(u.ToolCallID) + len(u.Command) + len(u.Output) + 256
		if c.queuedBytes > 4<<20 || len(c.queued) >= 1024 {
			if !c.queueOverflow {
				c.queueOverflow = true
				if client := r.clients[workspace]; client != nil {
					go client.Close()
				}
			}
			return
		}
		c.queued = append(c.queued, u)
		return
	}
	r.updateLocked(c, u)
}

func (r *Router) setTitleLocked(c *chat, value string) {
	if c.CustomName {
		return
	}
	name := title(value)
	if name == "" {
		return
	}
	if name == c.Name {
		if c.titleDirty {
			_ = r.saveLocked()
		}
		return
	}
	c.Name = name
	c.titleDirty = true
	_ = r.saveLocked()
	emitEvent(c.emit, "thread/name/updated", map[string]any{"threadId": c.ID, "threadName": name})
}

const maxReasoningSummaryBytes = 65536
const reasoningTruncatedMarker = "\n[Summary truncated]"

func boundedReasoningAppend(current, delta string) string {
	if strings.HasSuffix(current, reasoningTruncatedMarker) {
		return current
	}
	combined := current + delta
	if len(combined) <= maxReasoningSummaryBytes && utf8.ValidString(combined) {
		return combined
	}
	if !utf8.ValidString(combined) {
		combined = strings.ToValidUTF8(combined, "")
	}
	if len(combined) <= maxReasoningSummaryBytes {
		return combined
	}
	limit := maxReasoningSummaryBytes
	for limit > 0 && !utf8.RuneStart(combined[limit]) {
		limit--
	}
	return combined[:limit] + reasoningTruncatedMarker
}

func (c *chat) closeReasoningLocked(turn string) {
	id := c.reasoningOpen
	if id == "" {
		return
	}
	c.reasoningOpen = ""
	c.segment++
	var summary []string
	for i := len(c.messages) - 1; i >= 0; i-- {
		if c.messages[i].ID == id && c.messages[i].Role == "reasoning" {
			c.messages[i].Status = "completed"
			if c.messages[i].Text != "" {
				summary = []string{c.messages[i].Text}
			}
			break
		}
	}
	if summary == nil {
		summary = []string{}
	}
	emitEvent(c.emit, "item/completed", map[string]any{
		"threadId": c.ID,
		"turnId":   turn,
		"item":     map[string]any{"id": id, "type": "reasoning", "summary": summary},
	})
}

func (r *Router) updateLocked(c *chat, u acp.Update) {
	if u.Kind == "options_update" {
		if !c.loading {
			emitEvent(c.emit, "thread/options/updated", r.sessionOptionSnapshotLocked(c, u.Options))
		}
		return
	}
	if u.Kind == "model_update" {
		if c.usageModel != "" && c.usageModel != u.Model {
			r.clearUsageLocked(c)
		}
		c.usageModel = u.Model
		return
	}
	if u.Kind == "usage_update" {
		if u.Model != "" {
			if c.usageModel != "" && c.usageModel != u.Model {
				r.clearUsageLocked(c)
			}
			c.usageModel = u.Model
		}
		if u.Used < 0 || u.Size <= 0 {
			return
		}
		if c.usage != nil && c.usage.Last.TotalTokens == u.Used && c.usage.ModelContextWindow == u.Size {
			return
		}
		usage := &contextUsage{ModelContextWindow: u.Size}
		usage.Last.TotalTokens = u.Used
		c.usage = usage
		params := map[string]any{"threadId": c.ID, "tokenUsage": usage}
		if u.TurnID != "" {
			params["turnId"] = u.TurnID
		}
		emitEvent(c.emit, "thread/tokenUsage/updated", params)
		return
	}
	if u.Kind == "session_info_update" {
		r.setTitleLocked(c, u.Text)
		return
	}
	if u.ToolCallID != "" {
		if !c.loading && c.active != "" && c.active == u.TurnID && u.Kind == "tool_call" {
			c.closeReasoningLocked(u.TurnID)
		}
		c.updateDiff(u)
		c.updateCommand(u)
		c.updateWeb(u)
		c.updateExplore(u)
		r.updateInvocationLocked(c, u)
		return
	}
	if c.loading {
		role := ""
		switch u.Kind {
		case "user_message_chunk":
			role = "user"
		case "agent_thought_chunk":
			role = "reasoning"
		case "agent_message_chunk":
			role = "assistant"
		}
		if role == "user" && u.URI != "" {
			a := replayAttachment(u.URI, u.MIME)
			if a != nil {
				if len(c.messages) == 0 || c.messages[len(c.messages)-1].Role != "user" {
					clear(c.replayCalls)
					clear(c.commandCalls)
					clear(c.webCalls)
					clear(c.exploreCalls)
					clear(c.diffCalls)
					c.messages = append(c.messages, message{ID: fmt.Sprintf("history-%d", len(c.messages)), Role: "user"})
				}
				c.messages[len(c.messages)-1].Attachments = append(c.messages[len(c.messages)-1].Attachments, *a)
			}
			return
		}
		if role != "" {
			splitForNativeID := false
			if role == "assistant" && len(c.messages) > 0 && c.messages[len(c.messages)-1].Role == "assistant" &&
				u.MessageID != "" && c.messages[len(c.messages)-1].NativeMessageID != "" &&
				c.messages[len(c.messages)-1].NativeMessageID != u.MessageID {
				splitForNativeID = true
			}
			if !splitForNativeID && len(c.messages) > 0 && c.messages[len(c.messages)-1].Role == role {
				last := &c.messages[len(c.messages)-1]
				if role == "reasoning" {
					last.Text = boundedReasoningAppend(last.Text, u.Text)
				} else {
					if role == "assistant" && u.MessageID != "" && last.NativeMessageID == "" {
						last.NativeMessageID = u.MessageID
					}
					last.Text += u.Text
				}
			} else {
				if role == "user" {
					clear(c.replayCalls)
					clear(c.diffCalls)
					clear(c.commandCalls)
					clear(c.webCalls)
					clear(c.exploreCalls)
				}
				text := u.Text
				status := ""
				if role == "reasoning" {
					if strings.TrimSpace(text) == "" {
						return
					}
					text = boundedReasoningAppend("", text)
					status = "completed"
				}
				m := message{ID: fmt.Sprintf("history-%d", len(c.messages)), Role: role, Text: text, Status: status}
				if role == "assistant" && u.MessageID != "" {
					m.NativeMessageID = u.MessageID
				}
				c.messages = append(c.messages, m)
			}
		}
		return
	}
	if c.active == "" || c.active != u.TurnID {
		return
	}
	if u.Kind == "agent_thought_chunk" {
		if u.Text == "" {
			return
		}
		item := fmt.Sprintf("reasoning-%s-%d", u.TurnID, c.segment)
		if c.reasoningOpen != item {
			if c.reasoningOpen != "" {
				c.closeReasoningLocked(u.TurnID)
				item = fmt.Sprintf("reasoning-%s-%d", u.TurnID, c.segment)
			}
			text := boundedReasoningAppend("", u.Text)
			c.messages = append(c.messages, message{ID: item, Role: "reasoning", Turn: u.TurnID, Status: "inProgress", Text: text})
			c.reasoningOpen = item
			emitEvent(c.emit, "item/started", map[string]any{
				"threadId": c.ID,
				"turnId":   u.TurnID,
				"item":     map[string]any{"id": item, "type": "reasoning", "summary": []string{}},
			})
			emitEvent(c.emit, "item/reasoning/summaryPartAdded", map[string]any{
				"threadId":     c.ID,
				"turnId":       u.TurnID,
				"itemId":       item,
				"summaryIndex": 0,
			})
			emitEvent(c.emit, "item/reasoning/summaryTextDelta", map[string]any{
				"threadId":     c.ID,
				"turnId":       u.TurnID,
				"itemId":       item,
				"summaryIndex": 0,
				"delta":        u.Text,
			})
			return
		}
		for i := len(c.messages) - 1; i >= 0; i-- {
			if c.messages[i].ID == item {
				c.messages[i].Text = boundedReasoningAppend(c.messages[i].Text, u.Text)
				break
			}
		}
		emitEvent(c.emit, "item/reasoning/summaryTextDelta", map[string]any{
			"threadId":     c.ID,
			"turnId":       u.TurnID,
			"itemId":       item,
			"summaryIndex": 0,
			"delta":        u.Text,
		})
		return
	}
	if u.Kind != "agent_message_chunk" {
		return
	}
	c.closeReasoningLocked(u.TurnID)
	item := fmt.Sprintf("assistant-%s-%d", u.TurnID, c.segment)
	index := len(c.messages) - 1
	for index >= 0 && c.messages[index].Role == "agent_activity" && c.messages[index].Turn == u.TurnID {
		index--
	}
	if index >= 0 && c.messages[index].ID == item {
		if u.MessageID != "" && c.messages[index].NativeMessageID != "" && c.messages[index].NativeMessageID != u.MessageID {
			c.segment++
			item = fmt.Sprintf("assistant-%s-%d", u.TurnID, c.segment)
			c.messages = append(c.messages, message{ID: item, Role: "assistant", Turn: u.TurnID, Text: u.Text, NativeMessageID: u.MessageID})
		} else {
			if u.MessageID != "" && c.messages[index].NativeMessageID == "" {
				c.messages[index].NativeMessageID = u.MessageID
			}
			c.messages[index].Text += u.Text
		}
	} else {
		c.messages = append(c.messages, message{ID: item, Role: "assistant", Turn: u.TurnID, Text: u.Text, NativeMessageID: u.MessageID})
	}
	deltaParams := map[string]any{"threadId": c.ID, "turnId": u.TurnID, "itemId": item, "delta": u.Text}
	if u.MessageID != "" {
		deltaParams["nativeMessageId"] = u.MessageID
	}
	emitEvent(c.emit, "item/agentMessage/delta", deltaParams)
}
func (r *Router) clearUsageLocked(c *chat) {
	if c.usage == nil {
		return
	}
	c.usage = nil
	emitEvent(c.emit, "thread/tokenUsage/updated", map[string]any{"threadId": c.ID, "tokenUsage": nil})
}
func (r *Router) flushUpdates(c *chat) {
	c.admitting = false
	queued := c.queued
	c.queued = nil
	c.queuedBytes = 0
	c.queueOverflow = false
	for _, u := range queued {
		r.updateLocked(c, u)
	}
	if c.finishPending != nil {
		outcome := *c.finishPending
		c.finishPending = nil
		if notify := r.finishLocked(c, c.active, outcome); notify != nil && !r.closing {
			r.quotaWG.Add(1)
			go func() {
				defer r.quotaWG.Done()
				notify()
			}()
		}
	}
}

func (c *chat) resetReplayLocked() {
	c.messages = nil
	c.calls = nil
	c.replayCalls = nil
	c.commandCalls = nil
	c.webCalls = nil
	c.exploreCalls = nil
	c.diffCalls = nil
	c.reasoningOpen = ""
}

func (r *Router) recordTranscriptStatLocked(c *chat, markTurnEnd bool) {
	if _, p := findTranscript(r.effectiveBrainDirsLocked(), c.Native); p != "" {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			c.transcriptSize = info.Size()
			c.transcriptModTime = info.ModTime()
		}
	}
	if markTurnEnd {
		c.lastModexTurnEnd = time.Now()
	}
}

func (r *Router) workspaceIdleLocked(ws string) bool {
	for _, ch := range r.chats {
		if ch.Workspace == ws && (ch.active != "" || ch.loading || ch.setting) {
			return false
		}
	}
	for _, p := range r.pending {
		if ch := r.chats[p.thread]; ch != nil && ch.Workspace == ws {
			return false
		}
		if p.client != nil && r.clients[ws] == p.client {
			return false
		}
	}
	return true
}

func (r *Router) transcriptChangedExternallyLocked(c *chat) bool {
	_, p := findTranscript(r.effectiveBrainDirsLocked(), c.Native)
	if p == "" {
		return false
	}
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	changed := ((c.transcriptSize > 0 || !c.transcriptModTime.IsZero()) &&
		(info.Size() != c.transcriptSize || !info.ModTime().Equal(c.transcriptModTime))) ||
		(c.transcriptSize == 0 && c.transcriptModTime.IsZero() && info.Size() > 0)
	if !changed {
		return false
	}
	// Ignore Modex's own delayed post-turn disk flush.
	if !c.lastModexTurnEnd.IsZero() && !info.ModTime().After(c.lastModexTurnEnd.Add(2*time.Second)) {
		c.transcriptSize = info.Size()
		c.transcriptModTime = info.ModTime()
		return false
	}
	return true
}

func (r *Router) load(ctx context.Context, c *chat) (retClient *acp.Client, retErr error) {
	return r.loadWithOptions(ctx, c, true)
}

func (r *Router) loadWithOptions(ctx context.Context, c *chat, recycleStale bool) (retClient *acp.Client, retErr error) {
	var client *acp.Client
	var saved record
	var lw *loadWait
	for {
		var e error
		client, e = r.client(c.Workspace)
		if e != nil {
			return nil, e
		}
		r.mu.Lock()
		if c.Deleted {
			r.mu.Unlock()
			return nil, errors.New("Antigravity session not found")
		}
		if c.titleDirty {
			_ = r.saveLocked()
		}
		if c.setting {
			r.mu.Unlock()
			return nil, errors.New("session options are being updated")
		}
		if !c.loading && r.staleClients[client] && r.workspaceIdleLocked(c.Workspace) && (recycleStale || !c.loaded || !client.SessionLoaded(c.Native)) {
			retired := r.retireLocked(c.Workspace, client)
			nativeID := c.Native
			r.mu.Unlock()
			if retired {
				if nativeID != "" {
					closeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
					_ = client.CloseSession(closeCtx, nativeID)
					cancel()
				}
				client.Close()
			}
			continue
		}
		if c.loading {
			wait := c.loadWait
			r.mu.Unlock()
			if wait == nil {
				return nil, errors.New("session is loading")
			}
			select {
			case <-wait.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if wait.err != nil {
				return nil, wait.err
			}
			continue
		}
		if c.optionsDirty {
			if err := r.saveLocked(); err != nil {
				r.mu.Unlock()
				return nil, err
			}
		}
		if c.loaded && client.SessionLoaded(c.Native) {
			staleNeedsRecycle := recycleStale && r.staleClients[client]
			if !r.workspaceIdleLocked(c.Workspace) || (!r.transcriptChangedExternallyLocked(c) && !staleNeedsRecycle) {
				r.mu.Unlock()
				return client, nil
			}
			// Retire under lock so no sibling turn can attach to the retiring process.
			retired := r.retireLocked(c.Workspace, client)
			nativeID := c.Native
			r.mu.Unlock()
			if retired {
				if nativeID != "" {
					closeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
					_ = client.CloseSession(closeCtx, nativeID)
					cancel()
				}
				client.Close()
			}
			client, e = r.client(c.Workspace)
			if e != nil {
				return nil, e
			}
			r.mu.Lock()
			if c.Deleted {
				r.mu.Unlock()
				return nil, errors.New("Antigravity session not found")
			}
			if c.setting {
				r.mu.Unlock()
				return nil, errors.New("session options are being updated")
			}
			if c.loading {
				wait := c.loadWait
				r.mu.Unlock()
				if wait == nil {
					return nil, errors.New("session is loading")
				}
				select {
				case <-wait.done:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				if wait.err != nil {
					return nil, wait.err
				}
				continue
			}
			if c.optionsDirty {
				if err := r.saveLocked(); err != nil {
					r.mu.Unlock()
					return nil, err
				}
			}
			if c.loaded && client.SessionLoaded(c.Native) {
				r.mu.Unlock()
				return client, nil
			}
		}
		r.clearUsageLocked(c)
		c.usageModel = ""
		c.loaded = false
		c.loading = true
		lw = &loadWait{done: make(chan struct{})}
		c.loadWait = lw
		c.resetReplayLocked()
		saved = c.record
		r.mu.Unlock()
		break
	}
	ready := false
	defer func() {
		r.mu.Lock()
		lw.err = retErr
		c.loading = false
		if c.loadWait == lw {
			c.loadWait = nil
		}
		c.replayCalls = nil
		if ready {
			c.loaded = true
			r.recordTranscriptStatLocked(c, false)
			emitEvent(c.emit, "thread/options/updated", r.sessionOptionSnapshotLocked(c, client.Options(c.Native)))
		}
		close(lw.done)
		r.mu.Unlock()
	}()
	cursor := ""
	found := false
	for i := 0; i < 100; i++ {
		page, err := client.List(ctx, cursor)
		if err != nil {
			r.retire(c.Workspace, client)
			return nil, err
		}
		for _, s := range page.Sessions {
			if s.ID == c.Native {
				r.mu.Lock()
				if c.Name == saved.Name {
					r.setTitleLocked(c, s.Title)
				}
				r.mu.Unlock()
				found = true
				break
			}
		}
		if found || page.NextCursor == "" {
			break
		}
		if page.NextCursor == cursor {
			return nil, errors.New("invalid Antigravity session cursor")
		}
		cursor = page.NextCursor
	}
	if !found {
		return nil, errors.New("Antigravity session was not found in workspace")
	}
	if err := client.Load(ctx, c.Native); err != nil {
		r.retire(c.Workspace, client)
		return nil, err
	}
	if err := restoreOptions(ctx, client, saved); err != nil {
		r.retire(c.Workspace, client)
		return nil, errors.New("Antigravity could not restore chat options; refresh before sending")
	}
	if !saved.ModeRestoreRequired && saved.Mode != "" {
		if err := r.restoreMode(ctx, c, client, saved.Mode); err != nil {
			return nil, err
		}
	}
	activeModel := saved.Model
	for _, opt := range client.Options(saved.Native) {
		if opt.ID == modelOption && opt.CurrentValue != "" {
			activeModel = opt.CurrentValue
		}
	}
	if isOrchestratorModel(activeModel) {
		r.ensureOrchestratorCatalog(ctx, saved.Workspace, activeModel)
	}
	ready = true
	return client, nil
}
func promptAnchorPreview(text string, files []attachment) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	if collapsed != "" {
		return boundedUTF8(collapsed, 200)
	}
	if len(files) > 0 && strings.TrimSpace(files[0].Name) != "" {
		return boundedUTF8(strings.TrimSpace(files[0].Name), 200)
	}
	return "Previous prompt"
}

func promptAnchorBefore(msgs []message, start, limit int) map[string]any {
	if start <= 0 || limit <= 0 || start > len(msgs) {
		return nil
	}
	for i := start - 1; i >= 0; i-- {
		if msgs[i].Role != "user" {
			continue
		}
		jumpEnd := i + limit
		if jumpEnd > len(msgs) {
			jumpEnd = len(msgs)
		}
		return map[string]any{
			"id":      msgs[i].ID,
			"preview": promptAnchorPreview(msgs[i].Text, msgs[i].Attachments),
			"cursor":  strconv.Itoa(jumpEnd),
		}
	}
	return nil
}

func cloneReadiness(entry map[string]any) map[string]any {
	out := make(map[string]any, len(entry))
	for k, v := range entry {
		if s, ok := v.([]string); ok {
			out[k] = append([]string(nil), s...)
		} else {
			out[k] = v
		}
	}
	return out
}

func (r *Router) Readiness(ctx context.Context, workspace string) map[string]any {
	r.mu.Lock()
	env := r.childEnvironment()
	ttl := r.readinessTTL
	defaultWS := r.workspace
	r.mu.Unlock()
	entry := map[string]any{
		"id":    "antigravity",
		"label": "Antigravity",
		"ready": false,
		"capabilities": []string{
			"session_lifecycle",
			"session_rename",
			"session_status",
			"session_options",
			"session_modes",
			"start_options",
			"goals",
			"attachments",
			"steer",
			"steer_attachments",
			"context_usage",
			"slash_commands",
			"queued_questions",
			"reply_as_plan",
			"archived_list",
			"subagents",
			"workspace_files",
		},
	}
	if workspace == "" {
		workspace = defaultWS
	}
	var cacheKey readinessCacheKey
	cacheEnabled := false
	if ttl > 0 {
		if ws, err := canonical(workspace); err == nil {
			cacheKey = readinessCacheKey{workspace: ws, envKey: strings.Join(env, "\x00")}
			cacheEnabled = true
			r.readinessMu.Lock()
			if cached, ok := r.readinessCache[cacheKey]; ok && time.Since(cached.at) < ttl {
				out := cloneReadiness(cached.entry)
				r.readinessMu.Unlock()
				return out
			}
			waitCh := r.readinessInflight[cacheKey]
			if waitCh == nil {
				waitCh = make(chan struct{})
				if r.readinessInflight == nil {
					r.readinessInflight = map[readinessCacheKey]chan struct{}{}
				}
				r.readinessInflight[cacheKey] = waitCh
				r.readinessMu.Unlock()
				defer func() {
					r.readinessMu.Lock()
					if r.readinessInflight[cacheKey] == waitCh {
						delete(r.readinessInflight, cacheKey)
					}
					r.readinessMu.Unlock()
					close(waitCh)
				}()
			} else {
				r.readinessMu.Unlock()
				select {
				case <-waitCh:
					r.readinessMu.Lock()
					if cached, ok := r.readinessCache[cacheKey]; ok && time.Since(cached.at) < ttl {
						out := cloneReadiness(cached.entry)
						r.readinessMu.Unlock()
						return out
					}
					r.readinessMu.Unlock()
				case <-ctx.Done():
					entry["reason"] = "Antigravity model discovery timed out"
					return entry
				}
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	path, e := exec.LookPath(r.binary)
	if e != nil {
		entry["reason"] = "Install the agy CLI on the host"
		return entry
	}
	workspace, e = canonical(workspace)
	if e != nil {
		entry["reason"] = "Host workspace is unavailable"
		return entry
	}
	// The models command reports a missing login without starting OAuth.
	cmd := exec.CommandContext(ctx, path, "models")
	cmd.Dir = workspace
	cmd.Env = env
	var output, problems bytes.Buffer
	cmd.Stdout = &limitedWriter{dst: &output, remaining: 65536}
	cmd.Stderr = &limitedWriter{dst: &problems, remaining: 4096}
	if e = cmd.Run(); e != nil {
		entry["reason"] = "Antigravity model discovery failed"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			entry["reason"] = "Antigravity model discovery timed out"
		} else if bytes.Contains(bytes.ToLower(problems.Bytes()), []byte("sign in")) {
			entry["reason"] = "Run agy acp --login on the host"
		}
		return entry
	}
	if len(bytes.TrimSpace(output.Bytes())) == 0 {
		entry["reason"] = "Antigravity returned no models"
		return entry
	}
	c, e := acp.StartWithEnvironment(ctx, path, workspace, env, nil, nil)
	if e != nil {
		entry["reason"] = "Antigravity ACP is unavailable"
		return entry
	}
	info := c.Info()
	c.Close()
	if !info.LoadSession || !info.ListSessions {
		entry["reason"] = "Antigravity ACP does not support session recovery"
		return entry
	}
	entry["ready"] = true
	if cacheEnabled {
		r.readinessMu.Lock()
		if r.readinessCache == nil {
			r.readinessCache = map[readinessCacheKey]readinessCacheEntry{}
		}
		r.readinessCache[cacheKey] = readinessCacheEntry{at: time.Now(), entry: cloneReadiness(entry)}
		r.readinessMu.Unlock()
	}
	return entry
}

func (r *Router) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	p := map[string]json.RawMessage{}
	if len(cmd.Params) > 0 && string(cmd.Params) != "null" {
		if json.Unmarshal(cmd.Params, &p) != nil || p == nil {
			return nil, true, errors.New("params must be an object")
		}
	}
	str := func(key string) string { var s string; _ = json.Unmarshal(p[key], &s); return s }
	if cmd.Method == "agents/list" {
		return map[string]any{"data": []any{map[string]any{"id": "codex", "label": "Codex", "ready": true}, r.Readiness(ctx, r.workspace)}}, true, nil
	}
	if cmd.Method == "client/attached" {
		if string(p["attached"]) == "true" {
			r.mu.Lock()
			for id, v := range r.pending {
				if !r.decisionActiveLocked(v) {
					r.resolveDecisionLocked(id, v)
				} else if !v.staged {
					emitEvent(emit, "decision/required", v.event)
				}
			}
			r.mu.Unlock()
		}
		return nil, false, nil
	}
	if cmd.Method == "decision/respond" {
		id := str("decision_id")
		if !strings.HasPrefix(id, prefix) {
			return nil, false, nil
		}
		r.mu.Lock()
		v, ok := r.pending[id]
		if !ok {
			r.mu.Unlock()
			return nil, true, errors.New("decision is missing or already resolved")
		}
		if v.question != nil {
			return map[string]any{}, true, r.respondQuestionLocked(ctx, id, v, p["result"])
		}
		var answer struct {
			Decision string `json:"decision"`
		}
		decoder := json.NewDecoder(bytes.NewReader(p["result"]))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&answer) != nil || decoder.Decode(new(any)) != io.EOF {
			r.mu.Unlock()
			return nil, true, errors.New("invalid decision response")
		}
		option := ""
		switch answer.Decision {
		case "accept":
			option = v.request.AllowOption
		case "decline":
			option = v.request.DenyOption
		}
		if option == "" {
			r.mu.Unlock()
			return nil, true, errors.New("decision was not offered")
		}
		if !r.decisionActiveLocked(v) {
			r.resolveDecisionLocked(id, v)
			r.mu.Unlock()
			return nil, true, errors.New("decision is missing or already resolved")
		}
		if v.staged {
			r.mu.Unlock()
			return nil, true, errors.New("decision is unavailable")
		}
		r.resolveDecisionLocked(id, v)
		r.mu.Unlock()
		if v.client == nil {
			return nil, true, errors.New("decision delivery could not be confirmed")
		}
		if err := v.client.ReplyPermission(ctx, v.request.ID, option); err != nil {
			return nil, true, err
		}
		return map[string]any{}, true, nil
	}
	if cmd.Method == "threads/start" && str("agent") == "antigravity" {
		for key := range p {
			switch key {
			case "agent", "workspace", "project_id", "standalone", "model", "effort", "mode":
			default:
				return nil, true, errors.New("unsupported Antigravity session option")
			}
		}
		parseStartOpt := func(key string, maxLen int) (string, error) {
			raw, ok := p[key]
			if !ok {
				return "", nil
			}
			var val string
			if string(raw) == "null" || json.Unmarshal(raw, &val) != nil || strings.TrimSpace(val) == "" || len(val) > maxLen || !valid(val) {
				return "", errors.New("invalid Antigravity session option")
			}
			return strings.TrimSpace(val), nil
		}
		reqModel, err := parseStartOpt("model", 256)
		if err != nil {
			return nil, true, err
		}
		reqEffort, err := parseStartOpt("effort", 64)
		if err != nil {
			return nil, true, err
		}
		reqMode, err := parseStartOpt("mode", 64)
		if err != nil {
			return nil, true, err
		}
		workspace := r.workspace
		standalone := false
		if raw, ok := p["standalone"]; ok && (string(raw) == "null" || json.Unmarshal(raw, &standalone) != nil) {
			return nil, true, errors.New("standalone must be boolean")
		}
		if standalone {
			if _, ok := p["workspace"]; ok {
				return nil, true, errors.New("standalone cannot specify workspace")
			}
			if _, ok := p["project_id"]; ok {
				return nil, true, errors.New("standalone cannot specify project_id")
			}
			var err error
			workspace, err = hoststate.StandaloneDir()
			if err != nil {
				return nil, true, errors.New("home directory unavailable")
			}
			if err := os.MkdirAll(workspace, 0700); err != nil {
				return nil, true, errors.New("standalone workspace unavailable")
			}
		} else if _, ok := p["workspace"]; ok {
			workspace = str("workspace")
		}
		workspace, err = canonical(workspace)
		if err != nil {
			return nil, true, err
		}
		project := str("project_id")
		if _, ok := p["project_id"]; ok && !valid(project) {
			return nil, true, errors.New("invalid project_id")
		}
		r.mu.Lock()
		loadErr := r.loadErr
		r.mu.Unlock()
		if loadErr != nil {
			return nil, true, loadErr
		}
		client, err := r.client(workspace)
		if err != nil {
			return nil, true, err
		}
		var orchCfg agyOrchestratorConfig
		if isOrchestratorModel(reqModel) {
			orchCfg = r.refreshOrchestratorConfig()
		}
		if err := r.lockRegistration(ctx); err != nil {
			return nil, true, err
		}
		defer func() { <-r.registration }()
		native, err := client.NewSession(ctx)
		if err != nil {
			r.retire(workspace, client)
			return nil, true, err
		}
		applyStartOpt := func(optionID, desired string, skipIfMissing bool) error {
			if desired == "" {
				return nil
			}
			for _, opt := range client.Options(native) {
				if opt.ID != optionID {
					continue
				}
				target := ""
				if optionID == modelOption && isOrchestratorModel(desired) {
					target = resolveNativeOrchestratorID(opt.Values, orchCfg.Planner, opt.CurrentValue)
				} else {
					for _, v := range opt.Values {
						if v.Value == desired {
							target = desired
							break
						}
					}
				}
				if target == "" {
					return errors.New("unsupported Antigravity session option")
				}
				if opt.CurrentValue == target {
					return nil
				}
				if err := client.SetOption(ctx, native, optionID, target); err != nil {
					if !client.SessionLoaded(native) {
						r.retire(workspace, client)
					}
					return err
				}
				return nil
			}
			if skipIfMissing {
				return nil
			}
			return errors.New("unsupported Antigravity session option")
		}
		if err := applyStartOpt(modelOption, reqModel, false); err != nil {
			return nil, true, err
		}
		if err := applyStartOpt(thinkingOption, reqEffort, true); err != nil {
			return nil, true, err
		}
		if err := applyStartOpt(modeOption, reqMode, false); err != nil {
			return nil, true, err
		}
		rec := record{Native: native, Workspace: workspace, Project: project, Projectless: standalone}
		var usageModel string
		for _, opt := range client.Options(native) {
			switch opt.ID {
			case modelOption:
				if reqModel != "" {
					rec.Model = opt.CurrentValue
				}
				usageModel = opt.CurrentValue
			case thinkingOption:
				if reqEffort != "" || reqModel != "" {
					rec.Thinking = opt.CurrentValue
				}
			case modeOption:
				if reqMode != "" {
					rec.Mode = opt.CurrentValue
				}
			}
		}
		id, err := uid()
		if err != nil {
			return nil, true, err
		}
		rec.ID = prefix + id
		c := &chat{record: rec, usageModel: usageModel, loaded: true, emit: emit}
		r.mu.Lock()
		r.chats[c.ID] = c
		err = r.saveLocked()
		if err != nil {
			delete(r.chats, c.ID)
		} else {
			r.recordTranscriptStatLocked(c, false)
		}
		result := session(c)
		r.mu.Unlock()
		if err != nil {
			return nil, true, err
		}
		return result, true, nil
	}
	id := str("thread_id")
	if strings.HasPrefix(id, subagentPrefix) {
		if cmd.Method == "threads/read" {
			return r.handleSubagentRead(id, p, emit)
		}
		return nil, true, errors.New("Antigravity subagent conversations are read-only")
	}
	if !strings.HasPrefix(id, prefix) {
		return nil, false, nil
	}
	r.mu.Lock()
	c := r.chats[id]
	deleted := c != nil && c.Deleted
	r.mu.Unlock()
	if c == nil || deleted {
		return nil, true, errors.New("Antigravity session not found")
	}
	workspace := r.workspace
	hasSuppliedWorkspace := false
	if _, ok := p["workspace"]; ok {
		workspace = str("workspace")
		hasSuppliedWorkspace = true
	}
	canonicalWS, err := canonical(workspace)
	if err != nil {
		cleanWS := canonicalAllowDeleted(workspace)
		if (cmd.Method == "threads/delete" || cmd.Method == "threads/read") &&
			(!hasSuppliedWorkspace || filepath.Clean(workspace) == filepath.Clean(c.Workspace) || (cleanWS != "" && cleanWS == filepath.Clean(c.Workspace))) {
			canonicalWS = c.Workspace
		} else {
			return nil, true, err
		}
	}
	if canonicalWS != c.Workspace {
		return nil, true, errors.New("thread outside workspace")
	}
	switch cmd.Method {
	case "threads/rename", "threads/archive", "threads/unarchive", "threads/delete", "threads/fork":
		return r.handleLifecycle(ctx, c, cmd.Method, p, emit)
	case "threads/goal/get", "threads/goal/set", "threads/goal/clear":
		return r.handleGoalCommand(ctx, c, cmd.Method, p, emit)
	case "plans/respond":
		return r.handlePlanRespond(ctx, c, p, emit)
	case "threads/commands":
		return r.handleCommands(ctx, c, p)
	case "threads/options", "threads/options/set":
		r.mu.Lock()
		if emit != nil {
			c.emit = emit
		}
		r.mu.Unlock()
		return r.handleOptions(ctx, c, cmd.Method, p)
	case "threads/resume":
		r.mu.Lock()
		if emit != nil {
			c.emit = emit
			r.quotaEmit = emit
		}
		r.mu.Unlock()
		_, err := r.loadWithOptions(ctx, c, false)
		if err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		ws := c.Workspace
		model := r.resolvedModelLocked(c)
		result := session(c)
		r.mu.Unlock()
		r.setActiveQuotaModel(model)
		r.triggerUsageRefreshIfStale(ws, model, emit)
		return result, true, nil
	case "threads/status":
		force := false
		if raw, ok := p["force_reload"]; ok && string(raw) != "null" {
			if json.Unmarshal(raw, &force) != nil {
				return nil, true, errors.New("force_reload must be boolean")
			}
		}
		r.mu.Lock()
		if emit != nil {
			c.emit = emit
			r.quotaEmit = emit
		}
		ws := c.Workspace
		model := r.resolvedModelLocked(c)
		mode := c.Mode
		tier := ""
		if client := r.clients[ws]; client != nil && c.loaded {
			tier = client.Tier(c.Native)
			for _, opt := range client.Options(c.Native) {
				if opt.ID == modeOption && opt.CurrentValue != "" {
					mode = opt.CurrentValue
				}
			}
		}
		r.mu.Unlock()
		limits := r.readUsageQuota(ctx, ws, model, force)
		if tier != "" {
			if limits == nil {
				limitID := "antigravity"
				limits = &rateLimits{ID: &limitID}
			}
			limits.PlanType = tier
		}
		r.mu.Lock()
		sess := session(c)
		statusModel := model
		if isOrchestratorModel(statusModel) {
			statusModel = canonicalOrchestratorModelID
		}
		if statusModel != "" {
			sess["model"] = statusModel
		}
		if mode != "" {
			sess["collaboration_mode"] = mode
		}
		result := map[string]any{"session": sess, "token_usage": c.usage, "rate_limits": limits}
		r.mu.Unlock()
		return result, true, nil
	case "threads/read":
		include := false
		if raw, ok := p["include_turns"]; ok && (string(raw) == "null" || json.Unmarshal(raw, &include) != nil) {
			return nil, true, errors.New("include_turns must be boolean")
		}
		if !include {
			r.mu.Lock()
			result := map[string]any{"thread": thread(c)}
			r.mu.Unlock()
			return result, true, nil
		}
		if _, err := r.loadWithOptions(ctx, c, false); err != nil {
			return nil, true, err
		}
		r.reconcileParentSubagents(c)
		limit := 0
		if raw, ok := p["limit"]; ok {
			if json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > 50 {
				return nil, true, errors.New("history limit must be 1..50")
			}
		} else if _, ok := p["cursor"]; ok {
			return nil, true, errors.New("history cursor requires limit")
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		msgs := make([]message, len(c.messages))
		copy(msgs, c.messages)
		for i := range msgs {
			if msgs[i].PlanProposal && !msgs[i].PlanHandled && r.handledPlans != nil {
				if r.handledPlans[c.ID+"\x00"+msgs[i].Turn+"\x00"+msgs[i].ID] || r.handledPlans[c.ID+"\x00\x00"+msgs[i].ID] {
					msgs[i].PlanHandled = true
				}
			}
		}
		phase := execution.PhaseIdle
		if c.active != "" {
			phase = execution.PhaseWorking
			if snap, ok := r.coordinator.Snapshot(c.ID); ok && snap.Phase != execution.PhaseIdle {
				phase = snap.Phase
			}
		}
		var revision string
		if limit > 0 {
			// Compute history_revision before stamping volatile per-millisecond elapsed_ms
			// so active turns keep a stable revision across reconnect/observe polls, while
			// still invalidating cached pages whenever active/phase or messages change.
			h := sha256.New()
			h.Write([]byte("agy-history-v2\x00"))
			if c.active != "" {
				h.Write([]byte("active:1\x00"))
			} else {
				h.Write([]byte("active:0\x00"))
			}
			h.Write([]byte(string(phase)))
			h.Write([]byte{0})
			b, _ := json.Marshal(msgs)
			h.Write(b)
			revision = fmt.Sprintf("%x", h.Sum(nil))
		}
		var activeElapsedMs *int64
		if c.active != "" && !c.turnStartedAt.IsZero() {
			elapsed := time.Since(c.turnStartedAt).Milliseconds()
			if elapsed < 0 {
				elapsed = 0
			}
			activeElapsedMs = &elapsed
			for i := len(msgs) - 1; i >= 0; i-- {
				if msgs[i].Turn == c.active && msgs[i].Role == "user" {
					e := elapsed
					msgs[i].ElapsedMs = &e
				}
			}
		}
		end := len(msgs)
		cursor := str("cursor")
		if cursor != "" {
			n, e := strconv.Atoi(cursor)
			if e != nil || n < 0 || n > end {
				return nil, true, errors.New("invalid history cursor")
			}
			end = n
		}
		start := 0
		if limit > 0 && end > limit {
			start = end - limit
		}
		pageMsgs := cloneMessages(msgs[start:end])
		if cursor == "" && start > 0 {
			pageMsgs = carryOlderAgentActivities(msgs[:start], pageMsgs)
		}
		result := map[string]any{"thread": thread(c), "messages": pageMsgs}
		execution.AnnotateReadResult(result, c.active != "", c.active, activeElapsedMs, phase)
		if limit > 0 {
			result["history_revision"] = revision
			result["next_cursor"] = nil
			if start > 0 {
				result["next_cursor"] = strconv.Itoa(start)
				if anchor := promptAnchorBefore(msgs, start, limit); anchor != nil {
					result["prompt_anchor"] = anchor
				}
			}
		}
		return result, true, nil
	case "turn/start":
		return r.startTurn(ctx, c, p, emit, false, 0)
	case "turn/steer":
		for _, key := range []string{"references", "model", "effort", "reasoning"} {
			if _, ok := p[key]; ok {
				return nil, true, errors.New("unsupported Antigravity steer option")
			}
		}
		text, turn := str("text"), str("turn_id")
		if len(text) > 1024*1024 || turn == "" {
			return nil, true, errors.New("invalid Antigravity steer")
		}
		r.mu.Lock()
		client := r.clients[c.Workspace]
		if client == nil || c.active != turn || c.admitting || c.setting || c.optionsDirty || c.ModeRestoreRequired {
			r.mu.Unlock()
			return nil, true, errors.New("Antigravity turn is unavailable for steering")
		}
		r.mu.Unlock()
		blocks, attachments, err := prepareAttachments(p["attachments"], client.Info())
		if err != nil {
			return nil, true, err
		}
		if strings.TrimSpace(text) != "" {
			blocks = append([]acp.PromptBlock{{Type: "text", Text: text}}, blocks...)
		}
		if len(blocks) == 0 {
			return nil, true, errors.New("invalid Antigravity steer")
		}
		r.mu.Lock()
		if r.clients[c.Workspace] != client || c.active != turn || c.admitting || c.setting || c.optionsDirty || c.ModeRestoreRequired {
			r.mu.Unlock()
			return nil, true, errors.New("Antigravity turn is unavailable for steering")
		}
		c.admitting = true
		r.mu.Unlock()
		sent := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			promptCtx, cancelPrompt := context.WithCancel(r.ctx)
			defer cancelPrompt()
			timer := time.AfterFunc(20*time.Second, cancelPrompt)
			defer timer.Stop()
			e := client.SteerBlocksWithSent(promptCtx, c.Native, turn, blocks, func() {
				timer.Stop()
				now := time.Now()
				startedMs := now.UnixMilli()
				r.mu.Lock()
				c.closeReasoningLocked(turn)
				c.segment++
				itemID := fmt.Sprintf("user-%s-%d", turn, c.segment)
				c.messages = append(c.messages, message{ID: itemID, Role: "user", Text: text, Turn: turn, Status: "inProgress", StartedAtMs: &startedMs, Attachments: attachments})
				item := map[string]any{"id": itemID, "type": "userMessage", "content": []any{map[string]any{"type": "text", "text": text}}}
				if len(attachments) > 0 {
					item["attachments"] = attachments
				}
				emitEvent(c.emit, "item/completed", map[string]any{"threadId": id, "turnId": turn, "item": item})
				r.flushUpdates(c)
				r.publishDecisionsLocked(c)
				r.mu.Unlock()
				close(sent)
			})
			if e != nil {
				select {
				case <-sent:
				default:
					r.mu.Lock()
					if c.admitting {
						r.flushUpdates(c)
						r.publishDecisionsLocked(c)
					}
					r.mu.Unlock()
					done <- e
				}
			}
		}()
		select {
		case <-sent:
			return map[string]any{"turnId": turn, "turn": map[string]any{"id": turn, "status": "inProgress"}}, true, nil
		case e := <-done:
			return nil, true, e
		case <-ctx.Done():
			return nil, true, errors.New("Antigravity steer delivery is uncertain; refresh before retrying")
		}

	case "turn/interrupt":
		turn := str("turn_id")
		r.mu.Lock()
		active := c.active
		r.mu.Unlock()
		if turn == "" || turn != active {
			return nil, true, errors.New("Antigravity turn is no longer active")
		}
		client, err := r.client(c.Workspace)
		if err != nil {
			return nil, true, err
		}
		err = client.Cancel(ctx, c.Native, turn)
		r.mu.Lock()
		for decisionID, p := range r.pending {
			if p.thread == c.ID && !r.decisionActiveLocked(p) {
				r.resolveDecisionLocked(decisionID, p)
			}
		}
		r.mu.Unlock()
		if err != nil {
			return nil, true, err
		}
		return map[string]any{}, true, nil
	default:
		return nil, true, errors.New("operation is not supported for Antigravity sessions")
	}
}

func (r *Router) startTurn(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage), autoGoal bool, expectedGoalGen uint64) (any, bool, error) {
	str := func(key string) string { var s string; _ = json.Unmarshal(p[key], &s); return s }
	id := c.ID
	for _, key := range []string{"references", "model", "effort"} {
		if _, ok := p[key]; ok {
			return nil, true, errors.New("unsupported Antigravity turn option")
		}
	}
	text := str("text")
	if len(text) > 1024*1024 {
		return nil, true, errors.New("invalid text prompt")
	}
	client, err := r.load(ctx, c)
	if err != nil {
		return nil, true, err
	}
	blocks, attachments, err := prepareAttachments(p["attachments"], client.Info())
	if err != nil {
		return nil, true, err
	}
	if strings.TrimSpace(text) != "" {
		blocks = append([]acp.PromptBlock{{Type: "text", Text: text}}, blocks...)
	}
	if len(blocks) == 0 {
		return nil, true, errors.New("text or attachments are required")
	}
	r.mu.Lock()
	coord := r.coordinator
	if autoGoal {
		if r.closing || c.Deleted || c.Archived || c.active != "" || c.setting || c.optionsDirty || c.ModeRestoreRequired || !c.loaded || !client.SessionLoaded(c.Native) ||
			r.hasPendingDecisionsLocked(c.ID) || c.Goal == nil || c.Goal.Status != "active" || c.Goal.Gen != expectedGoalGen {
			r.mu.Unlock()
			return nil, true, goal.ErrSuperseded
		}
	} else if c.active != "" || c.setting || c.optionsDirty || c.ModeRestoreRequired || !c.loaded || !client.SessionLoaded(c.Native) {
		r.mu.Unlock()
		return nil, true, errors.New("session busy")
	}
	r.mu.Unlock()
	var beforeEv execution.TurnEvent
	beforeStarted := false
	if coord != nil {
		beforeEv = execution.TurnEvent{
			ThreadID:  id,
			Runtime:   "antigravity",
			Workspace: c.Workspace,
			Summary:   text,
		}
		if err := coord.CheckAndBeforeStart(ctx, beforeEv); err != nil {
			return nil, true, err
		}
		beforeStarted = true
	}
	turn, err := uid()
	if err != nil {
		if beforeStarted && coord != nil {
			coord.CancelBeforeStart(beforeEv)
		}
		return nil, true, err
	}
	r.mu.Lock()
	if autoGoal {
		if r.closing || c.Deleted || c.Archived || c.active != "" || c.setting || c.optionsDirty || c.ModeRestoreRequired || !c.loaded || !client.SessionLoaded(c.Native) ||
			r.hasPendingDecisionsLocked(c.ID) || c.Goal == nil || c.Goal.Status != "active" || c.Goal.Gen != expectedGoalGen {
			r.mu.Unlock()
			if beforeStarted && coord != nil {
				coord.CancelBeforeStart(beforeEv)
			}
			return nil, true, goal.ErrSuperseded
		}
		c.Goal.AutoTurns++
	} else {
		if c.active != "" || c.setting || c.optionsDirty || c.ModeRestoreRequired || !c.loaded || !client.SessionLoaded(c.Native) {
			r.mu.Unlock()
			if beforeStarted && coord != nil {
				coord.CancelBeforeStart(beforeEv)
			}
			return nil, true, errors.New("session busy")
		}
		if c.Goal != nil && c.Goal.Status == "active" {
			c.Goal.AutoTurns = 0
			c.Goal.Gen++
		}
	}
	forkContext := c.ForkContext
	c.active = turn
	c.turnMode = effectiveChatModeLocked(c, client)
	c.turnStartedAt = time.Time{}
	c.turnStartTokens = 0
	if c.usage != nil {
		c.turnStartTokens = c.usage.Last.TotalTokens
	}
	c.emit = emit
	c.calls = nil
	c.commandCalls = nil
	c.webCalls = nil
	c.exploreCalls = nil
	c.diffCalls = nil
	c.reasoningOpen = ""
	c.admitting = true
	c.segment = 0
	r.mu.Unlock()
	if forkContext != "" {
		blocks = append([]acp.PromptBlock{{Type: "text", Text: forkContext}}, blocks...)
	}
	sent := make(chan struct{})
	done := make(chan error, 1)
	var startedInCoord atomic.Bool
	go func() {
		promptCtx, cancelPrompt := context.WithCancel(r.ctx)
		defer cancelPrompt()
		timer := time.AfterFunc(20*time.Second, cancelPrompt)
		defer timer.Stop()
		stop, usage, e := client.PromptBlocksWithSentUsage(promptCtx, c.Native, turn, blocks, func() {
			timer.Stop()
			now := time.Now()
			startedMs := now.UnixMilli()
			r.mu.Lock()
			if c.ForkContext != "" {
				c.ForkContext = ""
				_ = r.saveLocked()
			}
			c.turnStartedAt = now
			if r.coordinator != nil {
				startedInCoord.Store(true)
				r.coordinator.StartInWorkspace(id, "antigravity", turn, c.Workspace, now)
			}
			c.messages = append(c.messages, message{ID: "user-" + turn, Role: "user", Text: text, Turn: turn, Status: "inProgress", StartedAtMs: &startedMs, Attachments: attachments})
			emitEvent(emit, "turn/started", map[string]any{"threadId": id, "turn": map[string]any{"id": turn, "status": "inProgress"}})
			item := map[string]any{"id": "user-" + turn, "type": "userMessage", "content": []any{map[string]any{"type": "text", "text": text}}}
			if len(attachments) > 0 {
				item["attachments"] = attachments
			}
			emitEvent(emit, "item/completed", map[string]any{"threadId": id, "turnId": turn, "item": item})
			r.flushUpdates(c)
			r.publishDecisionsLocked(c)
			r.mu.Unlock()
			close(sent)
		})
		if e != nil {
			r.mu.Lock()
			if c.admitting {
				r.flushUpdates(c)
			}
			r.mu.Unlock()
			if !errors.Is(e, acp.ErrRequestRejected) && !errors.Is(e, acp.ErrAuthenticationRequired) {
				r.retire(c.Workspace, client)
			}
			r.finish(c, turn, antigravityOutcome("", nil, e))
			if beforeStarted && !startedInCoord.Load() && coord != nil {
				coord.CancelBeforeStart(beforeEv)
			}
			select {
			case <-sent:
			default:
				done <- e
			}
			return
		}
		r.finish(c, turn, antigravityOutcome(stop, usage, nil))
	}()
	select {
	case <-sent:
		return map[string]any{"turn": map[string]any{"id": turn, "status": "inProgress"}}, true, nil
	case e := <-done:
		return nil, true, e
	case <-ctx.Done():
		return nil, true, errors.New("Antigravity turn delivery is uncertain; refresh before retrying")
	}
}

type turnOutcome struct {
	status string
	notice *diagnostic.TurnNotice
	usage  *acp.PromptUsage
}

func antigravityOutcome(stop string, usage *acp.PromptUsage, err error) turnOutcome {
	notice := diagnostic.TurnNotice{
		Category: "turn_failed",
		Message:  "Antigravity could not complete this turn. Review the conversation before trying again.",
	}
	if errors.Is(err, acp.ErrAuthenticationRequired) {
		notice.Category = "unauthorized"
		notice.Message = "Antigravity requires sign-in on the host. Sign in there and try again."
	}
	if err == nil {
		switch stop {
		case "end_turn":
			return turnOutcome{status: "completed", usage: usage}
		case "cancelled":
			return turnOutcome{status: "interrupted", usage: usage}
		case "max_tokens":
			notice.Category = "response_token_limit"
			notice.Message = "Antigravity reached the token limit before finishing. You can ask it to continue."
		case "max_turn_requests":
			notice.Category = "turn_request_limit"
			notice.Message = "Antigravity reached the request limit for this turn. You can continue in a new message."
		case "refusal":
			notice.Category = "agent_refusal"
			notice.Message = "Antigravity declined to continue this turn."
		}
	}
	return turnOutcome{status: "failed", notice: &notice, usage: usage}
}

func (r *Router) finish(c *chat, turn string, outcome turnOutcome) {
	r.mu.Lock()
	if c.active != turn {
		r.mu.Unlock()
		return
	}
	if c.admitting {
		c.finishPending = &outcome
		r.mu.Unlock()
		return
	}
	notify := r.finishLocked(c, turn, outcome)
	r.mu.Unlock()
	if notify != nil {
		notify()
	}
}

func (r *Router) finishLocked(c *chat, turn string, outcome turnOutcome) func() {
	c.closeReasoningLocked(turn)
	for _, state := range c.commandCalls {
		if !state.terminal {
			m := &c.messages[state.index]
			m.Status = "unknown"
			if outcome.status == "interrupted" {
				m.Status = "interrupted"
			}
			c.emitCommand(*m, "item/completed")
		}
	}
	c.commandCalls = nil
	for _, state := range c.exploreCalls {
		if !state.terminal {
			m := &c.messages[state.index]
			m.Status = "unknown"
			if outcome.status == "interrupted" {
				m.Status = "interrupted"
			}
			c.emitCommand(*m, "item/completed")
		}
	}
	c.exploreCalls = nil
	for _, state := range c.webCalls {
		if !state.terminal {
			m := &c.messages[state.index]
			m.Status = "unknown"
			if outcome.status == "interrupted" {
				m.Status = "interrupted"
			}
			c.emitWeb(*m, "item/completed")
		}
	}
	c.webCalls = nil
	for _, target := range c.calls {
		if target.Status == "running" || target.Status == "pendingInit" {
			target.Status = "unknown"
			if outcome.status == "interrupted" {
				target.Status = "interrupted"
			}
			c.emitInvocation(turn, "completed", target)
		}
	}
	c.calls = nil
	for id, p := range r.pending {
		if p.thread != c.ID {
			continue
		}
		if p.question != nil {
			if p.question.TurnID == turn {
				r.resolveDecisionLocked(id, p)
			}
		} else if p.request.TurnID == turn {
			r.resolveDecisionLocked(id, p)
		}
	}
	c.stagedDecisions = nil
	var durationMs *int64
	if !c.turnStartedAt.IsZero() {
		d := time.Since(c.turnStartedAt).Milliseconds()
		if d < 0 {
			d = 0
		}
		durationMs = &d
		c.turnStartedAt = time.Time{}
	}
	for i := len(c.messages) - 1; i >= 0; i-- {
		if c.messages[i].Turn == turn && c.messages[i].Role == "user" {
			c.messages[i].Status = outcome.status
			c.messages[i].Notice = outcome.notice
			if durationMs != nil {
				d := *durationMs
				c.messages[i].DurationMs = &d
			}
		}
	}
	var assistantParts []string
	lastAssistantID := ""
	lastAssistantIdx := -1
	for i, m := range c.messages {
		if m.Turn == turn && m.Role == "assistant" && strings.TrimSpace(m.Text) != "" {
			assistantParts = append(assistantParts, m.Text)
			lastAssistantID = m.ID
			lastAssistantIdx = i
		}
	}
	wasPlanTurn := c.turnMode == "plan" || (c.turnMode == "" && c.Mode == "plan")
	c.turnMode = ""
	lastAssistantText := strings.Join(assistantParts, "\n")
	var deltaTokens int64
	if outcome.usage != nil && outcome.usage.TotalTokens > 0 {
		deltaTokens = outcome.usage.TotalTokens
	} else if c.usage != nil && c.usage.Last.TotalTokens > c.turnStartTokens {
		deltaTokens = c.usage.Last.TotalTokens - c.turnStartTokens
	}
	c.turnStartTokens = 0
	var durVal int64
	if durationMs != nil {
		durVal = *durationMs
	}
	turnPayload := map[string]any{"id": turn, "status": outcome.status}
	if durationMs != nil {
		turnPayload["durationMs"] = *durationMs
	}
	params := map[string]any{"threadId": c.ID, "turn": turnPayload}
	if outcome.notice != nil {
		params["notice"] = outcome.notice
	}
	if outcome.status == "completed" {
		notifCtx := map[string]any{
			"workspace":       c.Workspace,
			"reply_supported": true,
		}
		if preview := bridge.SanitizeNotificationPreview(lastAssistantText, 140); preview != "" {
			notifCtx["preview"] = preview
		}
		if wasPlanTurn && lastAssistantIdx >= 0 && lastAssistantID != "" {
			c.messages[lastAssistantIdx].PlanProposal = true
			receiptKey := c.ID + "\x00" + turn + "\x00" + lastAssistantID
			legacyKey := c.ID + "\x00\x00" + lastAssistantID
			if r.handledPlans != nil && (r.handledPlans[receiptKey] || r.handledPlans[legacyKey]) {
				c.messages[lastAssistantIdx].PlanHandled = true
			} else {
				notifCtx["pending_plan"] = map[string]string{
					"turn_id": turn,
					"item_id": lastAssistantID,
				}
			}
		}
		params["notification_context"] = notifCtx
	}
	c.active = ""
	goalEv, shouldContinue, goalGen := r.advanceGoalAfterTurnLocked(c, turn, outcome.status, deltaTokens, durVal, lastAssistantText)
	var notifyHook func()
	if r.coordinator != nil {
		_, _, notifyHook = r.coordinator.CompleteDetached(c.ID, turn, outcome.status)
	}
	r.recordTranscriptStatLocked(c, true)
	if goalEv != nil {
		emitEvent(c.emit, "thread/goal/updated", goalEv)
	}
	emitEvent(c.emit, "turn/completed", params)
	if shouldContinue {
		r.scheduleGoalContinuationLocked(c, goalGen, false)
	}
	if !r.closing && r.quotaTTL > 0 && c.emit != nil {
		ws := c.Workspace
		model := r.resolvedModelLocked(c)
		emit := c.emit
		r.quotaWG.Add(1)
		go func() {
			defer r.quotaWG.Done()
			r.emitQuotaUpdate(ws, model, emit)
		}()
	}
	return notifyHook
}

// limitedWriter bounds probe output without retaining provider details beyond the check.
type limitedWriter struct {
	dst       io.Writer
	remaining int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	n := len(p)
	if n > w.remaining {
		return 0, errors.New("probe output exceeds limit")
	}
	written, err := w.dst.Write(p)
	w.remaining -= written
	return written, err
}

func (r *Router) retireLocked(workspace string, client *acp.Client) bool {
	delete(r.staleClients, client)
	if r.clients[workspace] != client {
		return false
	}
	delete(r.clients, workspace)
	for id, p := range r.pending {
		if p.client == client {
			r.resolveDecisionLocked(id, p)
		}
	}
	for _, c := range r.chats {
		if c.Workspace == workspace {
			c.loaded = false
			r.clearUsageLocked(c)
			c.usageModel = ""
		}
	}
	return true
}

func (r *Router) retire(workspace string, client *acp.Client) {
	r.mu.Lock()
	retired := r.retireLocked(workspace, client)
	r.mu.Unlock()
	if retired {
		client.Close()
	}
}
