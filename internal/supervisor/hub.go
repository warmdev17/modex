package supervisor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/bridge"
)

const (
	maxHubClients          = 32
	maxHubPendingPerClient = 128
	hubReplyQueueCap       = 64
	hubEphemeralQueueCap   = 128
)

type hubSession struct {
	seqID       uint64
	clientID    string
	kind        string
	cli         bool
	heartbeat   bool
	sshConn     string
	connectedAt int64
	cancel      context.CancelFunc
	done        chan struct{}
	replies     chan json.RawMessage
	ephemeral   chan json.RawMessage
	pending     map[int]struct{}
}

type hubPendingRoute struct {
	sess   *hubSession
	origID int
}

// ValidClientKind normalizes and validates optional client_kind labels.
func ValidClientKind(raw string) (string, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "other", true
	}
	switch trimmed {
	case "tui", "cli", "desktop", "web", "android", "other":
		return trimmed, true
	default:
		return "", false
	}
}

func (s *Server) preferredSSHLocked() string {
	if s.attached && s.attachedSSH != "" {
		return s.attachedSSH
	}
	for _, sess := range s.hubSessions {
		if sess.sshConn != "" {
			return sess.sshConn
		}
	}
	return ""
}

// syncAttachmentState serializes OnAttachment transitions outside s.mu while
// keeping ref-counted 0->1 and 1->0 semantics across Legacy Primary and Hub sessions.
func (s *Server) syncAttachmentState(forceReplay bool, hintSSH string) error {
	s.attachMu.Lock()
	defer s.attachMu.Unlock()

	s.mu.Lock()
	want := s.attached || len(s.hubSessions) > 0
	sshConn := validSSHConnection(hintSSH)
	if want && sshConn == "" {
		sshConn = s.preferredSSHLocked()
	}
	s.mu.Unlock()

	if !want {
		sshConn = ""
	}
	if want == s.attachReported && !(want && forceReplay) {
		return nil
	}
	if s.OnAttachment == nil || s.ctx.Err() != nil {
		s.attachReported = want
		return nil
	}
	s.childMu.Lock()
	err := s.OnAttachment(want, sshConn)
	s.childMu.Unlock()
	if err != nil {
		return err
	}
	s.attachReported = want
	return nil
}

func (s *Server) clientCountLocked() int {
	count := len(s.hubSessions)
	if s.attached {
		count++
	}
	if s.cli != nil {
		count++
	}
	return count
}

// ClientCount reports the total number of active attached clients (legacy + hub).
func (s *Server) ClientCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clientCountLocked()
}

// ClientsSnapshot returns a sorted, non-secret snapshot of all active supervisor clients.
func (s *Server) ClientsSnapshot() []ClientInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ClientInfo, 0, s.clientCountLocked())
	if s.attached {
		out = append(out, ClientInfo{
			ClientID:    s.attachedClientID,
			Kind:        "android",
			Legacy:      true,
			Heartbeat:   s.attachedHeartbeat,
			ConnectedAt: s.attachedAt,
		})
	}
	if s.cli != nil {
		out = append(out, ClientInfo{
			Kind:        "cli",
			Legacy:      true,
			ConnectedAt: s.cli.connectedAt,
		})
	}
	for _, sess := range s.hubSessions {
		out = append(out, ClientInfo{
			ClientID:    sess.clientID,
			Kind:        sess.kind,
			Heartbeat:   sess.heartbeat,
			ConnectedAt: sess.connectedAt,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ConnectedAt != out[j].ConnectedAt {
			return out[i].ConnectedAt < out[j].ConnectedAt
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].Legacy != out[j].Legacy {
			return out[i].Legacy
		}
		return out[i].ClientID < out[j].ClientID
	})
	return out
}

func (s *Server) hubClientsControlReply() (map[string]any, error) {
	list := s.ClientsSnapshot()
	return map[string]any{
		"instance": s.instance,
		"count":    len(list),
		"clients":  list,
	}, nil
}

func (s *Server) allocHubIDLocked(local bool) (int, bool) {
	start, end := hubRemoteIDStart, hubRemoteIDEnd
	next := &s.nextHubRemoteID
	if local {
		start, end = hubLocalIDStart, hubLocalIDEnd
		next = &s.nextHubLocalID
	}
	span := end - start + 1
	cand := *next
	if cand < start || cand > end {
		cand = start
	}
	for i := 0; i < span; i++ {
		if s.hubPending == nil {
			*next = cand + 1
			if *next > end {
				*next = start
			}
			return cand, true
		}
		if _, used := s.hubPending[cand]; !used {
			*next = cand + 1
			if *next > end {
				*next = start
			}
			return cand, true
		}
		cand++
		if cand > end {
			cand = start
		}
	}
	return 0, false
}

func (s *Server) unregisterHubSessionLocked(sess *hubSession) {
	if s.hubSessions != nil {
		delete(s.hubSessions, sess.seqID)
	}
	if sess.clientID != "" && s.hubByClientID != nil && s.hubByClientID[sess.clientID] == sess {
		delete(s.hubByClientID, sess.clientID)
	}
	if s.hubPending != nil {
		for muxID := range sess.pending {
			delete(s.hubPending, muxID)
		}
	}
	clear(sess.pending)
}

func (s *Server) publishHubReply(muxID int, raw json.RawMessage) error {
	s.mu.Lock()
	route, ok := s.hubPending[muxID]
	if ok {
		delete(s.hubPending, muxID)
		delete(route.sess.pending, muxID)
	}
	s.mu.Unlock()
	if !ok || route.sess == nil {
		return nil
	}
	var result map[string]json.RawMessage
	if json.Unmarshal(raw, &result) != nil {
		return errors.New("invalid response")
	}
	result["id"], _ = json.Marshal(route.origID)
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	select {
	case route.sess.replies <- data:
	default:
		route.sess.cancel()
	}
	return nil
}

func (s *Server) publishEphemeral(raw json.RawMessage) {
	copied := append(json.RawMessage(nil), raw...)
	s.mu.Lock()
	for _, sess := range s.hubSessions {
		select {
		case sess.ephemeral <- copied:
		default:
			// High-volume ephemeral PTY frames drop on slow readers without stalling Publish;
			// clients detect offset gaps and recover cleanly via term/read.
		}
	}
	s.mu.Unlock()
}

func hubAllowed(method string, localCLI bool) bool {
	switch method {
	case "client/attached", "supervisor/drain":
		return false
	case "cli/native", "cli/native/end", "cli/agents/check":
		return localCLI
	default:
		return true
	}
}

func (s *Server) handleHub(
	ctx context.Context,
	cancel context.CancelFunc,
	conn net.Conn,
	input *leaseReader,
	scanner *bufio.Scanner,
	hello Hello,
	send func(any) error,
	reject func(string),
) {
	kind, ok := ValidClientKind(hello.ClientKind)
	if !ok {
		reject("invalid client_kind")
		return
	}
	if (hello.Cursor > 0 && hello.Instance != s.instance) || (hello.Instance != "" && hello.Instance != s.instance) {
		reject("supervisor instance changed; do not reuse cursor")
		return
	}
	if hello.Cursor > 0 {
		if _, _, err := s.Journal.After(hello.Cursor); err != nil {
			reject(err.Error())
			return
		}
	}

	incomingID := ValidClientID(hello.ClientID)
	sshConn := validSSHConnection(hello.SSHConnection)
	sess := &hubSession{
		clientID:    incomingID,
		kind:        kind,
		cli:         hello.CLI,
		heartbeat:   hello.Heartbeat,
		sshConn:     sshConn,
		connectedAt: time.Now().Unix(),
		cancel:      cancel,
		done:        make(chan struct{}),
		replies:     make(chan json.RawMessage, hubReplyQueueCap),
		ephemeral:   make(chan json.RawMessage, hubEphemeralQueueCap),
		pending:     make(map[int]struct{}),
	}

	var (
		cursor           uint64
		resynced         bool
		clientCount      int
		pendingDecisions []json.RawMessage
		preemptDeadline  time.Time
	)
	if incomingID != "" {
		preemptDeadline = time.Now().Add(2 * time.Second)
	}

	for {
		s.mu.Lock()
		if s.committingReload {
			s.mu.Unlock()
			reject("supervisor is unavailable; reload in progress")
			return
		}
		var old *hubSession
		if incomingID != "" && s.hubByClientID != nil {
			old = s.hubByClientID[incomingID]
		}
		if old != nil {
			s.mu.Unlock()
			old.cancel()
			rem := time.Until(preemptDeadline)
			if rem <= 0 {
				reject("previous client did not disconnect in time")
				return
			}
			timer := time.NewTimer(rem)
			select {
			case <-old.done:
				timer.Stop()
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				reject("previous client did not disconnect in time")
				return
			}
			continue
		}
		if len(s.hubSessions) >= maxHubClients {
			s.mu.Unlock()
			reject("too many clients attached")
			return
		}
		if hello.Cursor == 0 {
			if s.decisionOverflow {
				s.mu.Unlock()
				reject("pending decisions exceed relay limit")
				return
			}
			cursor = s.Journal.Checkpoint()
			resynced = true
			if len(s.decisions) > 0 {
				keys := make([]string, 0, len(s.decisions))
				for k := range s.decisions {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				pendingDecisions = make([]json.RawMessage, 0, len(keys))
				for _, k := range keys {
					pendingDecisions = append(pendingDecisions, append(json.RawMessage(nil), s.decisions[k]...))
				}
			}
		} else {
			if _, _, err := s.Journal.After(hello.Cursor); err != nil {
				s.mu.Unlock()
				reject(err.Error())
				return
			}
			cursor = hello.Cursor
		}
		s.nextHubSeq++
		sess.seqID = s.nextHubSeq
		if s.hubSessions == nil {
			s.hubSessions = make(map[uint64]*hubSession)
		}
		s.hubSessions[sess.seqID] = sess
		if incomingID != "" {
			if s.hubByClientID == nil {
				s.hubByClientID = make(map[string]*hubSession)
			}
			s.hubByClientID[incomingID] = sess
		}
		clientCount = s.clientCountLocked()
		s.mu.Unlock()
		break
	}

	var readerDone chan struct{}
	defer func() {
		if readerDone != nil {
			select {
			case <-readerDone:
			default:
				cancel()
				<-readerDone
			}
		}
		s.mu.Lock()
		s.unregisterHubSessionLocked(sess)
		s.mu.Unlock()
		if err := s.syncAttachmentState(false, ""); err != nil {
			s.stop()
		}
		close(sess.done)
	}()

	if err := s.syncAttachmentState(false, sshConn); err != nil {
		s.stop()
		return
	}

	ready := map[string]any{
		"ready":    true,
		"hub":      true,
		"instance": s.instance,
		"cursor":   cursor,
		"resynced": resynced,
		"clients":  clientCount,
	}
	if s.Backend != "" {
		ready["backend"] = s.Backend
		ready["capabilities"] = s.Capabilities
	}
	if len(s.Runtimes) > 0 {
		ready["runtimes"] = s.Runtimes
	}
	if send(ready) != nil {
		return
	}
	for _, raw := range pendingDecisions {
		if send(struct {
			Snapshot bool            `json:"snapshot"`
			Message  json.RawMessage `json:"message"`
		}{Snapshot: true, Message: raw}) != nil {
			return
		}
	}

	input.enabled = hello.Heartbeat
	if hello.Heartbeat {
		_ = conn.SetReadDeadline(time.Now().Add(s.leaseTimeout))
	} else {
		_ = conn.SetReadDeadline(time.Time{})
	}

	readerDone = make(chan struct{})
	go func() {
		defer close(readerDone)
		defer cancel()
		for scanner.Scan() {
			rawLine := bytes.TrimSpace(scanner.Bytes())
			if len(rawLine) == 0 {
				continue
			}
			if hello.Heartbeat && bytes.Equal(rawLine, []byte(`{"heartbeat":true}`)) {
				continue
			}
			command, err := bridge.DecodeCommand(rawLine)
			if err != nil || !hubAllowed(command.Method, hello.CLI) {
				return
			}

			s.mu.Lock()
			if len(sess.pending) >= maxHubPendingPerClient {
				s.mu.Unlock()
				return
			}
			muxID, ok := s.allocHubIDLocked(hello.CLI)
			if !ok {
				s.mu.Unlock()
				return
			}
			if s.hubPending == nil {
				s.hubPending = make(map[int]hubPendingRoute)
			}
			s.hubPending[muxID] = hubPendingRoute{sess: sess, origID: command.ID}
			sess.pending[muxID] = struct{}{}
			s.mu.Unlock()

			command.ID = muxID
			encoded, err := json.Marshal(command)
			if err != nil {
				s.mu.Lock()
				delete(s.hubPending, muxID)
				delete(sess.pending, muxID)
				s.mu.Unlock()
				return
			}
			if err := s.WriteChildLine(encoded); err != nil {
				s.mu.Lock()
				delete(s.hubPending, muxID)
				delete(sess.pending, muxID)
				s.mu.Unlock()
				if s.ctx.Err() == nil {
					s.stop()
				}
				return
			}
		}
	}()

	for {
		entries, wake, err := s.Journal.After(cursor)
		if err != nil {
			reject(err.Error())
			return
		}
		for _, entry := range entries {
			var frame struct {
				Event string `json:"event"`
			}
			if json.Unmarshal(entry.Message, &frame) == nil && frame.Event != "" {
				if send(struct {
					Seq     uint64          `json:"seq"`
					Message json.RawMessage `json:"message"`
				}{Seq: entry.Seq, Message: entry.Message}) != nil {
					return
				}
			}
			cursor = entry.Seq
		}
		select {
		case <-ctx.Done():
			return
		case <-readerDone:
			return
		case raw := <-sess.replies:
			if send(json.RawMessage(raw)) != nil {
				return
			}
		case eph := <-sess.ephemeral:
			if send(struct {
				Ephemeral bool            `json:"ephemeral"`
				Message   json.RawMessage `json:"message"`
			}{Ephemeral: true, Message: eph}) != nil {
				return
			}
		case <-wake:
		}
	}
}
