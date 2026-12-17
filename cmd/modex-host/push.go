package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/relayproto"
)

const (
	pushQueueCap       = 64
	pushTitleCacheCap  = 512
	pushFailedTurnCap  = 128
	pushStatInterval   = 5 * time.Second
	pushHTTPTimeout    = 5 * time.Second
	pushRetryDelay     = 500 * time.Millisecond
)

type decisionMeta struct {
	threadID string
	turnID   string
	agent    string
}

type queuedPushItem struct {
	cfg relayclient.Config
	ev  relayproto.PushEvent
}

// hostPushEmitter observes supervisor-published JSON frames and asynchronously sends
// metadata-only notification events to the configured Modex Cloud Relay control plane.
type hostPushEmitter struct {
	ctx            context.Context
	cancel         context.CancelFunc
	relayPath      string
	instanceID     string
	defaultBackend string
	statInterval   time.Duration
	retryDelay     time.Duration
	seq            atomic.Uint64
	notifyCh       chan struct{}
	wg             sync.WaitGroup

	mu                sync.Mutex
	closed            bool
	lastStatAt        time.Time
	hasCached         bool
	cachedModTime     time.Time
	cachedCfg         relayclient.Config
	titles            map[string]string
	titleOrder        []string
	threadAgents      map[string]string
	agentOrder        []string
	subagents         map[string]struct{}
	subagentOrder     []string
	emittedDecisions  map[string]decisionMeta
	recentFailedTurns map[string]struct{}
	failedTurnOrder   []string
	queue             []queuedPushItem
	clientURL         string
	clientPin         string
	httpClient        *http.Client
}

type pushDecisionSnapshot struct {
	ThreadID string `json:"thread_id,omitempty"`
	TurnID   string `json:"turn_id,omitempty"`
	Agent    string `json:"agent,omitempty"`
}

type pushSnapshot struct {
	EmittedDecisions map[string]pushDecisionSnapshot `json:"emitted_decisions,omitempty"`
	Titles           map[string]string               `json:"titles,omitempty"`
	TitleOrder       []string                        `json:"title_order,omitempty"`
	ThreadAgents     map[string]string               `json:"thread_agents,omitempty"`
	AgentOrder       []string                        `json:"agent_order,omitempty"`
	Subagents        []string                        `json:"subagents,omitempty"`
}

// ExportSnapshot captures deduplication and display metadata so a hot-swapped
// Gateway does not re-push already-emitted pending decisions or lose thread titles.
func (e *hostPushEmitter) ExportSnapshot() json.RawMessage {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.emittedDecisions) == 0 && len(e.titles) == 0 && len(e.threadAgents) == 0 && len(e.subagents) == 0 {
		return nil
	}
	snap := pushSnapshot{
		Titles:       make(map[string]string, len(e.titles)),
		TitleOrder:   append([]string(nil), e.titleOrder...),
		ThreadAgents: make(map[string]string, len(e.threadAgents)),
		AgentOrder:   append([]string(nil), e.agentOrder...),
	}
	for k, v := range e.titles {
		snap.Titles[k] = v
	}
	for k, v := range e.threadAgents {
		snap.ThreadAgents[k] = v
	}
	if len(e.emittedDecisions) > 0 {
		snap.EmittedDecisions = make(map[string]pushDecisionSnapshot, len(e.emittedDecisions))
		for id, meta := range e.emittedDecisions {
			snap.EmittedDecisions[id] = pushDecisionSnapshot{
				ThreadID: meta.threadID,
				TurnID:   meta.turnID,
				Agent:    meta.agent,
			}
		}
	}
	if len(e.subagentOrder) > 0 {
		snap.Subagents = append([]string(nil), e.subagentOrder...)
	} else {
		for id := range e.subagents {
			snap.Subagents = append(snap.Subagents, id)
		}
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return nil
	}
	return raw
}

// RestoreSnapshot merges previously exported deduplication and display metadata into e.
func (e *hostPushEmitter) RestoreSnapshot(raw json.RawMessage) {
	if e == nil || len(raw) == 0 {
		return
	}
	var snap pushSnapshot
	if json.Unmarshal(raw, &snap) != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, tid := range snap.TitleOrder {
		if title := snap.Titles[tid]; title != "" {
			e.setTitleLocked(tid, title)
		}
	}
	for tid, title := range snap.Titles {
		if _, exists := e.titles[tid]; !exists {
			e.setTitleLocked(tid, title)
		}
	}
	for _, tid := range snap.AgentOrder {
		if agent := snap.ThreadAgents[tid]; agent != "" {
			e.setAgentLocked(tid, agent)
		}
	}
	for tid, agent := range snap.ThreadAgents {
		if _, exists := e.threadAgents[tid]; !exists {
			e.setAgentLocked(tid, agent)
		}
	}
	for _, tid := range snap.Subagents {
		if tid = strings.TrimSpace(tid); tid != "" {
			rememberSubagentInCap(e.subagents, &e.subagentOrder, tid)
		}
	}
	for id, meta := range snap.EmittedDecisions {
		if id == "" || len(e.emittedDecisions) >= 512 {
			continue
		}
		e.emittedDecisions[id] = decisionMeta{
			threadID: meta.ThreadID,
			turnID:   meta.TurnID,
			agent:    meta.Agent,
		}
	}
}

func newHostPushEmitter(parent context.Context, stateDir, instanceID, defaultBackend string) *hostPushEmitter {
	ctx, cancel := context.WithCancel(parent)
	relayPath := ""
	if strings.TrimSpace(stateDir) != "" {
		relayPath = filepath.Join(stateDir, "relay.json")
	}
	e := &hostPushEmitter{
		ctx:               ctx,
		cancel:            cancel,
		relayPath:         relayPath,
		instanceID:        instanceID,
		defaultBackend:    defaultBackend,
		statInterval:      pushStatInterval,
		retryDelay:        pushRetryDelay,
		notifyCh:          make(chan struct{}, 1),
		titles:            map[string]string{},
		threadAgents:      map[string]string{},
		subagents:         map[string]struct{}{},
		emittedDecisions:  map[string]decisionMeta{},
		recentFailedTurns: map[string]struct{}{},
	}
	e.wg.Add(1)
	go e.run()
	return e
}

var pushCloseFlushTimeout = 2 * time.Second

func (e *hostPushEmitter) Close() {
	e.mu.Lock()
	if !e.closed {
		e.closed = true
	}
	e.mu.Unlock()
	select {
	case e.notifyCh <- struct{}{}:
	default:
	}
	done := make(chan struct{})
	go func() {
		e.wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(pushCloseFlushTimeout)
	defer timer.Stop()
	select {
	case <-done:
		e.cancel()
		return
	case <-timer.C:
		e.cancel()
		<-done
	}
}

func (e *hostPushEmitter) loadRelayConfigLocked(now time.Time) (relayclient.Config, bool) {
	if e.relayPath == "" {
		return relayclient.Config{}, false
	}
	if !e.lastStatAt.IsZero() && now.Sub(e.lastStatAt) < e.statInterval {
		return e.cachedCfg, e.hasCached
	}
	e.lastStatAt = now
	info, err := os.Stat(e.relayPath)
	if err != nil {
		e.hasCached = false
		e.cachedCfg = relayclient.Config{}
		e.cachedModTime = time.Time{}
		return relayclient.Config{}, false
	}
	if e.hasCached && info.ModTime().Equal(e.cachedModTime) {
		return e.cachedCfg, true
	}
	cfg, err := relayclient.LoadConfig(e.relayPath)
	if err != nil {
		e.hasCached = false
		e.cachedCfg = relayclient.Config{}
		return relayclient.Config{}, false
	}
	e.cachedCfg = cfg
	e.cachedModTime = info.ModTime()
	e.hasCached = true
	return cfg, true
}

func (e *hostPushEmitter) setTitleLocked(threadID, title string) {
	threadID = strings.TrimSpace(threadID)
	title = relayproto.SanitizePushTitle(title)
	if threadID == "" || title == "" {
		return
	}
	if _, exists := e.titles[threadID]; !exists {
		if len(e.titleOrder) >= pushTitleCacheCap {
			evict := e.titleOrder[0]
			e.titleOrder = e.titleOrder[1:]
			delete(e.titles, evict)
		}
		e.titleOrder = append(e.titleOrder, threadID)
	}
	e.titles[threadID] = title
}

func (e *hostPushEmitter) setAgentLocked(threadID, agent string) {
	threadID = strings.TrimSpace(threadID)
	agent = strings.TrimSpace(agent)
	if threadID == "" || agent == "" {
		return
	}
	if _, exists := e.threadAgents[threadID]; !exists {
		if len(e.agentOrder) >= pushTitleCacheCap {
			evict := e.agentOrder[0]
			e.agentOrder = e.agentOrder[1:]
			delete(e.threadAgents, evict)
		}
		e.agentOrder = append(e.agentOrder, threadID)
	}
	e.threadAgents[threadID] = agent
}

func (e *hostPushEmitter) updateTitlesLocked(id int, resultRaw json.RawMessage, eventName string, paramsRaw json.RawMessage) {
	if id != 0 && len(resultRaw) > 0 {
		var listRes struct {
			Data []struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Title string `json:"title"`
				Agent string `json:"agent"`
			} `json:"data"`
			Thread *struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Title string `json:"title"`
				Agent string `json:"agent"`
			} `json:"thread"`
		}
		if json.Unmarshal(resultRaw, &listRes) == nil {
			for _, item := range listRes.Data {
				if title := firstNonBlank(item.Name, item.Title); title != "" {
					e.setTitleLocked(item.ID, title)
				}
				if item.Agent != "" {
					e.setAgentLocked(item.ID, item.Agent)
				}
			}
			if listRes.Thread != nil {
				if title := firstNonBlank(listRes.Thread.Name, listRes.Thread.Title); title != "" {
					e.setTitleLocked(listRes.Thread.ID, title)
				}
				if listRes.Thread.Agent != "" {
					e.setAgentLocked(listRes.Thread.ID, listRes.Thread.Agent)
				}
			}
		}
		if tid, _, isSub := parseThreadMetaForSubagent(resultRaw); tid != "" && isSub {
			rememberSubagentInCap(e.subagents, &e.subagentOrder, tid)
		}
		var readMsgs struct {
			Messages []struct {
				ActivityItem json.RawMessage `json:"activity_item"`
			} `json:"messages"`
		}
		if json.Unmarshal(resultRaw, &readMsgs) == nil {
			for _, m := range readMsgs.Messages {
				for _, subID := range extractSubagentIDsFromItem(m.ActivityItem) {
					rememberSubagentInCap(e.subagents, &e.subagentOrder, subID)
				}
			}
		}
	}
	switch eventName {
	case "thread/name/updated":
		var p struct {
			ThreadID   string `json:"threadId"`
			ThreadIDUS string `json:"thread_id"`
			ThreadName string `json:"threadName"`
			ThreadUS   string `json:"thread_name"`
			Name       string `json:"name"`
			Title      string `json:"title"`
		}
		if json.Unmarshal(paramsRaw, &p) == nil {
			e.setTitleLocked(firstNonBlank(p.ThreadID, p.ThreadIDUS), firstNonBlank(p.ThreadName, p.ThreadUS, p.Name, p.Title))
		}
	case "item/started", "item/completed":
		var p struct {
			Item json.RawMessage `json:"item"`
		}
		if json.Unmarshal(paramsRaw, &p) == nil {
			for _, subID := range extractSubagentIDsFromItem(p.Item) {
				rememberSubagentInCap(e.subagents, &e.subagentOrder, subID)
			}
		}
	case "thread/started", "thread/updated":
		if tid, _, isSub := parseThreadMetaForSubagent(paramsRaw); tid != "" && isSub {
			rememberSubagentInCap(e.subagents, &e.subagentOrder, tid)
		}
		var p struct {
			ThreadID string `json:"threadId"`
			Name     string `json:"name"`
			Title    string `json:"title"`
			Agent    string `json:"agent"`
			Thread   *struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Title string `json:"title"`
				Agent string `json:"agent"`
			} `json:"thread"`
		}
		if json.Unmarshal(paramsRaw, &p) == nil {
			if p.Thread != nil {
				e.setTitleLocked(p.Thread.ID, firstNonBlank(p.Thread.Name, p.Thread.Title))
				if p.Thread.Agent != "" {
					e.setAgentLocked(p.Thread.ID, p.Thread.Agent)
				}
			} else {
				if title := firstNonBlank(p.Name, p.Title); title != "" {
					e.setTitleLocked(p.ThreadID, title)
				}
				if p.Agent != "" {
					e.setAgentLocked(p.ThreadID, p.Agent)
				}
			}
		}
	}
}

func isSubagentThreadID(threadID string) bool {
	return catalogIsSubagent(threadID)
}

func (e *hostPushEmitter) isSubagentLocked(threadID string, explicit bool) bool {
	if explicit {
		return true
	}
	if _, ok := e.subagents[threadID]; ok {
		return true
	}
	return isSubagentThreadID(threadID)
}

func (e *hostPushEmitter) inferAgentLocked(threadID, explicitAgent string) string {
	if trimmed := strings.TrimSpace(explicitAgent); trimmed != "" {
		return trimmed
	}
	if known := e.threadAgents[threadID]; known != "" {
		return known
	}
	return catalogInferAgent(threadID, e.defaultBackend)
}

func (e *hostPushEmitter) recordFailedTurnLocked(threadID, turnID string) bool {
	if turnID == "" {
		return true
	}
	key := threadID + "\x00" + turnID
	if _, seen := e.recentFailedTurns[key]; seen {
		return false
	}
	if len(e.failedTurnOrder) >= pushFailedTurnCap {
		oldest := e.failedTurnOrder[0]
		e.failedTurnOrder = e.failedTurnOrder[1:]
		delete(e.recentFailedTurns, oldest)
	}
	e.failedTurnOrder = append(e.failedTurnOrder, key)
	e.recentFailedTurns[key] = struct{}{}
	return true
}

func isDecisionPushKind(kind string) bool {
	return kind == relayproto.PushKindDecisionRequired || kind == relayproto.PushKindDecisionResolved
}

func (e *hostPushEmitter) enqueueLocked(cfg relayclient.Config, ev relayproto.PushEvent) {
	if e.closed {
		return
	}
	ev.EventID = fmt.Sprintf("%s:%s:%d", cfg.HostID, e.instanceID, e.seq.Add(1))
	ev.HostID = cfg.HostID
	if ev.HostName == "" {
		ev.HostName = relayproto.SanitizePushTitle(cfg.HostName)
	}
	if ev.TimestampMS <= 0 {
		ev.TimestampMS = time.Now().UnixMilli()
	}
	if len(e.queue) >= pushQueueCap {
		// Evict the oldest non-decision event first so approvals/questions survive burst load.
		evictIdx := 0
		for i, item := range e.queue {
			if !isDecisionPushKind(item.ev.Kind) {
				evictIdx = i
				break
			}
		}
		e.queue = append(e.queue[:evictIdx], e.queue[evictIdx+1:]...)
	}
	e.queue = append(e.queue, queuedPushItem{cfg: cfg, ev: ev})
	select {
	case e.notifyCh <- struct{}{}:
	default:
	}
}

func (e *hostPushEmitter) Observe(raw json.RawMessage) {
	var frame struct {
		ID     int             `json:"id"`
		Result json.RawMessage `json:"result"`
		Event  string          `json:"event"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(raw, &frame) != nil {
		return
	}

	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.updateTitlesLocked(frame.ID, frame.Result, frame.Event, frame.Params)
	if frame.Event == "" {
		return
	}

	switch frame.Event {
	case "decision/reset":
		// client/attached emits decision/reset right before replaying pending decisions;
		// keep emittedDecisions intact so pending approvals/questions are not re-pushed.
		return
	case "decision/required":
		var p struct {
			DecisionID string `json:"decision_id"`
			ThreadID   string `json:"thread_id"`
			ThreadIDCC string `json:"threadId"`
			TurnID     string `json:"turn_id"`
			TurnIDCC   string `json:"turnId"`
			Method     string `json:"method"`
			Agent      string `json:"agent"`
			IsSubagent bool   `json:"is_subagent"`
			Subagent   bool   `json:"subagent"`
		}
		if json.Unmarshal(frame.Params, &p) != nil {
			return
		}
		threadID := firstNonBlank(p.ThreadID, p.ThreadIDCC)
		turnID := firstNonBlank(p.TurnID, p.TurnIDCC)
		if p.DecisionID == "" || threadID == "" || e.isSubagentLocked(threadID, p.IsSubagent || p.Subagent) {
			return
		}
		if _, dup := e.emittedDecisions[p.DecisionID]; dup {
			// Suppress replayed pending decisions across reconnect/attach.
			return
		}
		if len(e.emittedDecisions) >= 512 {
			e.emittedDecisions = map[string]decisionMeta{}
		}
		resolvedAgent := e.inferAgentLocked(threadID, p.Agent)
		e.emittedDecisions[p.DecisionID] = decisionMeta{threadID: threadID, turnID: turnID, agent: resolvedAgent}
		cfg, ok := e.loadRelayConfigLocked(now)
		if !ok {
			return
		}
		decKind := relayproto.PushDecisionApproval
		if p.Method == "item/tool/requestUserInput" || p.Method == "elicitation/create" {
			decKind = relayproto.PushDecisionQuestion
		}
		e.enqueueLocked(cfg, relayproto.PushEvent{
			HostName:     cfg.HostName,
			ThreadID:     threadID,
			Agent:        resolvedAgent,
			Kind:         relayproto.PushKindDecisionRequired,
			DecisionID:   p.DecisionID,
			DecisionKind: decKind,
			TurnID:       turnID,
			Title:        e.titles[threadID],
			TimestampMS:  now.UnixMilli(),
		})
	case "decision/resolved":
		var p struct {
			DecisionID string `json:"decision_id"`
			ThreadID   string `json:"thread_id"`
			ThreadIDCC string `json:"threadId"`
			TurnID     string `json:"turn_id"`
			TurnIDCC   string `json:"turnId"`
			Agent      string `json:"agent"`
			IsSubagent bool   `json:"is_subagent"`
			Subagent   bool   `json:"subagent"`
		}
		if json.Unmarshal(frame.Params, &p) != nil || p.DecisionID == "" {
			return
		}
		meta := e.emittedDecisions[p.DecisionID]
		delete(e.emittedDecisions, p.DecisionID)
		threadID := firstNonBlank(p.ThreadID, p.ThreadIDCC, meta.threadID)
		turnID := firstNonBlank(p.TurnID, p.TurnIDCC, meta.turnID)
		if threadID == "" || e.isSubagentLocked(threadID, p.IsSubagent || p.Subagent) {
			return
		}
		cfg, ok := e.loadRelayConfigLocked(now)
		if !ok {
			return
		}
		e.enqueueLocked(cfg, relayproto.PushEvent{
			HostName:    cfg.HostName,
			ThreadID:    threadID,
			Agent:       e.inferAgentLocked(threadID, firstNonBlank(p.Agent, meta.agent)),
			Kind:        relayproto.PushKindDecisionResolved,
			DecisionID:  p.DecisionID,
			TurnID:      turnID,
			Title:       e.titles[threadID],
			TimestampMS: now.UnixMilli(),
		})
	case "turn/completed":
		var p struct {
			ThreadID   string `json:"threadId"`
			ThreadIDUS string `json:"thread_id"`
			Agent      string `json:"agent"`
			IsSubagent bool   `json:"is_subagent"`
			Subagent   bool   `json:"subagent"`
			Turn       struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"turn"`
		}
		if json.Unmarshal(frame.Params, &p) != nil {
			return
		}
		threadID := firstNonBlank(p.ThreadID, p.ThreadIDUS)
		if threadID == "" || e.isSubagentLocked(threadID, p.IsSubagent || p.Subagent) {
			return
		}
		turnID := strings.TrimSpace(p.Turn.ID)
		for id, meta := range e.emittedDecisions {
			if meta.threadID == threadID && (turnID == "" || meta.turnID == "" || meta.turnID == turnID) {
				delete(e.emittedDecisions, id)
			}
		}
		status := strings.TrimSpace(p.Turn.Status)
		if status == "interrupted" {
			return
		}
		kind := relayproto.PushKindTurnCompleted
		if status == "failed" {
			if !e.recordFailedTurnLocked(threadID, turnID) {
				return
			}
			kind = relayproto.PushKindTurnFailed
		}
		cfg, ok := e.loadRelayConfigLocked(now)
		if !ok {
			return
		}
		e.enqueueLocked(cfg, relayproto.PushEvent{
			HostName:    cfg.HostName,
			ThreadID:    threadID,
			Agent:       e.inferAgentLocked(threadID, p.Agent),
			Kind:        kind,
			TurnID:      turnID,
			Title:       e.titles[threadID],
			TimestampMS: now.UnixMilli(),
		})
	case "error":
		var p struct {
			ThreadID   string `json:"threadId"`
			ThreadIDUS string `json:"thread_id"`
			TurnID     string `json:"turnId"`
			TurnIDUS   string `json:"turn_id"`
			WillRetry  bool   `json:"willRetry"`
			Agent      string `json:"agent"`
			IsSubagent bool   `json:"is_subagent"`
			Subagent   bool   `json:"subagent"`
		}
		if json.Unmarshal(frame.Params, &p) != nil || p.WillRetry {
			return
		}
		threadID := firstNonBlank(p.ThreadID, p.ThreadIDUS)
		if threadID == "" || e.isSubagentLocked(threadID, p.IsSubagent || p.Subagent) {
			return
		}
		turnID := firstNonBlank(p.TurnID, p.TurnIDUS)
		if !e.recordFailedTurnLocked(threadID, turnID) {
			return
		}
		cfg, ok := e.loadRelayConfigLocked(now)
		if !ok {
			return
		}
		e.enqueueLocked(cfg, relayproto.PushEvent{
			HostName:    cfg.HostName,
			ThreadID:    threadID,
			Agent:       e.inferAgentLocked(threadID, p.Agent),
			Kind:        relayproto.PushKindTurnFailed,
			TurnID:      turnID,
			Title:       e.titles[threadID],
			TimestampMS: now.UnixMilli(),
		})
	}
}

func (e *hostPushEmitter) run() {
	defer e.wg.Done()
	for {
		var item queuedPushItem
		e.mu.Lock()
		if len(e.queue) > 0 {
			item = e.queue[0]
			e.queue = e.queue[1:]
			e.mu.Unlock()
			e.postEvent(item)
			continue
		}
		if e.closed {
			e.mu.Unlock()
			return
		}
		e.mu.Unlock()

		select {
		case <-e.ctx.Done():
			return
		case <-e.notifyCh:
		}
	}
}

func (e *hostPushEmitter) clientFor(cfg relayclient.Config) *http.Client {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.httpClient != nil && e.clientURL == cfg.ControlURL && e.clientPin == cfg.TLSPin {
		return e.httpClient
	}
	tr := &http.Transport{MaxIdleConnsPerHost: 2, IdleConnTimeout: 60 * time.Second}
	if cfg.TLSPin != "" {
		tr.TLSClientConfig = &tls.Config{
			MinVersion:            tls.VersionTLS12,
			InsecureSkipVerify:    true,
			VerifyPeerCertificate: relayproto.VerifyPinnedCert(cfg.TLSPin),
		}
	}
	e.clientURL = cfg.ControlURL
	e.clientPin = cfg.TLSPin
	e.httpClient = &http.Client{Transport: tr, Timeout: pushHTTPTimeout}
	return e.httpClient
}

func (e *hostPushEmitter) postEvent(item queuedPushItem) {
	body, err := json.Marshal(item.ev)
	if err != nil {
		return
	}
	endpoint := strings.TrimRight(item.cfg.ControlURL, "/") + "/v1/host/events"
	hc := e.clientFor(item.cfg)
	for attempt := 0; attempt < 2; attempt++ {
		if e.ctx.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(e.ctx, pushHTTPTimeout)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			cancel()
			return
		}
		req.Header.Set("Authorization", "Bearer "+item.cfg.HostToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := hc.Do(req)
		cancel()
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return
			}
			if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
				return
			}
		}
		if attempt == 0 {
			timer := time.NewTimer(e.retryDelay)
			select {
			case <-e.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
}

func firstNonBlank(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
