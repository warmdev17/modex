package cloud

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/warmdev/modex/internal/relayproto"
)

const (
	ownerPushRingCap       = 100
	ownerPushRetention     = 24 * time.Hour
	unknownSinceReplayMax  = 20
	unknownSinceLookback   = 15 * time.Minute
	pushSubBufferCap       = 64
	hostEventLimitPerMin   = 60
	fcmFanoutWorkerTimeout = 10 * time.Second
)

var ErrPushSubLimitReached = errors.New("too many active notification subscribers for this account")

type pushSubscriber struct {
	ch chan relayproto.PushEvent
}

type storedPushEvent struct {
	event     relayproto.PushEvent
	createdAt time.Time
}

type ownerPushHistory struct {
	events []storedPushEvent
}

func randomEventID(hostID string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hostID + ":" + hex.EncodeToString(b[:])
	}
	return hostID + ":" + time.Now().UTC().Format("20060102150405.000000000")
}

func (s *Server) fcmEnabled() bool {
	return s.fcm != nil && s.fcm.Enabled()
}

func (s *Server) pushWSURL(r *http.Request) string {
	if base := strings.TrimRight(strings.TrimSpace(s.cfg.PublicWSURL), "/"); base != "" {
		return base + "/v1/client/notifications/ws"
	}
	scheme := "wss"
	if r.TLS == nil && (strings.HasPrefix(r.Host, "127.0.0.1") || strings.HasPrefix(r.Host, "localhost") || strings.HasPrefix(r.Host, "[::1]")) {
		scheme = "ws"
	}
	if r.Host != "" {
		return scheme + "://" + r.Host + "/v1/client/notifications/ws"
	}
	return ""
}

func (s *Server) handlePushDevices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeClient)
	if !ok {
		return
	}
	if !s.limiter.Allow("acctmut:"+tok.OwnerID, 60, 5*time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many requests; try again later"})
		return
	}
	var req relayproto.PushDeviceRegistrationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid push device payload"})
		return
	}
	rec, err := s.store.UpsertPushDevice(PushDeviceRecord{
		ID:       req.DeviceID,
		OwnerID:  tok.OwnerID,
		Platform: req.Platform,
		Label:    req.Label,
		FCMToken: req.FCMToken,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, relayproto.PushDeviceRegistrationResponse{
		DeviceID:   rec.ID,
		FCMEnabled: s.fcmEnabled(),
		WSURL:      s.pushWSURL(r),
	})
}

func (s *Server) handlePushDeviceByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeClient)
	if !ok {
		return
	}
	if !s.limiter.Allow("acctmut:"+tok.OwnerID, 60, 5*time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many requests; try again later"})
		return
	}
	deviceID := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/v1/account/push-devices/"))
	if !validPushDeviceID(deviceID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid device_id"})
		return
	}
	deleted := s.store.DeletePushDevice(tok.OwnerID, deviceID)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (s *Server) handleHostEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeHost)
	if !ok {
		return
	}
	if tok.HostID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !s.pushLimiter.Allow("host:"+tok.HostID, hostEventLimitPerMin, time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "push event rate limit exceeded"})
		return
	}
	var ev relayproto.PushEvent
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, relayproto.MaxPushEventBodyBytes))
	if err := dec.Decode(&ev); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid push event payload"})
		return
	}
	// Never trust client-supplied host_id: pin unconditionally to authenticated host token.
	ev.HostID = tok.HostID
	if hostRec, exists := s.store.Host(tok.HostID); exists && strings.TrimSpace(ev.HostName) == "" {
		ev.HostName = hostRec.Name
	}
	if err := relayproto.ValidatePushEvent(&ev); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if ev.EventID == "" {
		ev.EventID = randomEventID(tok.HostID)
	}

	subs := s.recordAndCollectSubscribers(tok.OwnerID, ev)
	for _, sub := range subs {
		select {
		case sub.ch <- ev:
		default:
			// Slow WebSocket subscriber drops rather than blocking ingestion or other clients.
		}
	}

	if s.fcmEnabled() {
		devices := s.store.PushDevicesForOwner(tok.OwnerID)
		var tokens []string
		for _, d := range devices {
			if d.FCMToken != "" {
				tokens = append(tokens, d.FCMToken)
			}
		}
		if len(tokens) > 0 {
			s.dispatchFCMAsync(tok.OwnerID, tokens, ev)
		}
	}

	writeJSON(w, http.StatusAccepted, map[string]any{
		"accepted": true,
		"event_id": ev.EventID,
	})
}

func (s *Server) recordAndCollectSubscribers(ownerID string, ev relayproto.PushEvent) []*pushSubscriber {
	now := time.Now()
	cutoff := now.Add(-ownerPushRetention)
	s.pushMu.Lock()
	defer s.pushMu.Unlock()

	hist := s.pushHistory[ownerID]
	if hist == nil {
		hist = &ownerPushHistory{}
		s.pushHistory[ownerID] = hist
	}
	kept := hist.events[:0]
	for _, item := range hist.events {
		if item.createdAt.After(cutoff) {
			kept = append(kept, item)
		}
	}
	kept = append(kept, storedPushEvent{event: ev, createdAt: now})
	if len(kept) > ownerPushRingCap {
		copy(kept, kept[len(kept)-ownerPushRingCap:])
		kept = kept[:ownerPushRingCap]
	}
	hist.events = kept

	var subs []*pushSubscriber
	for sub := range s.pushSubs[ownerID] {
		subs = append(subs, sub)
	}
	return subs
}

func (s *Server) subscribePush(ownerID, since string) (*pushSubscriber, []relayproto.PushEvent, error) {
	now := time.Now()
	cutoff := now.Add(-ownerPushRetention)
	sub := &pushSubscriber{ch: make(chan relayproto.PushEvent, pushSubBufferCap)}

	s.pushMu.Lock()
	defer s.pushMu.Unlock()

	if maxSubs := s.cfg.MaxPushSubsPerOwner; maxSubs > 0 && len(s.pushSubs[ownerID]) >= maxSubs {
		return nil, nil, ErrPushSubLimitReached
	}
	if s.pushSubs[ownerID] == nil {
		s.pushSubs[ownerID] = map[*pushSubscriber]struct{}{}
	}
	s.pushSubs[ownerID][sub] = struct{}{}

	var backlog []relayproto.PushEvent
	if hist := s.pushHistory[ownerID]; hist != nil {
		var valid []storedPushEvent
		for _, item := range hist.events {
			if item.createdAt.After(cutoff) {
				valid = append(valid, item)
			}
		}
		since = strings.TrimSpace(since)
		if since != "" {
			foundIdx := -1
			for i, item := range valid {
				if item.event.EventID == since {
					foundIdx = i
				}
			}
			if foundIdx >= 0 {
				for _, item := range valid[foundIdx+1:] {
					backlog = append(backlog, item.event)
				}
			} else {
				recentCutoff := now.Add(-unknownSinceLookback)
				for _, item := range valid {
					if item.createdAt.After(recentCutoff) {
						backlog = append(backlog, item.event)
					}
				}
				if len(backlog) > unknownSinceReplayMax {
					backlog = backlog[len(backlog)-unknownSinceReplayMax:]
				}
			}
		}
	}
	return sub, backlog, nil
}

func (s *Server) sweepPushHistory(now time.Time) {
	cutoff := now.Add(-ownerPushRetention)
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	for ownerID, hist := range s.pushHistory {
		kept := hist.events[:0]
		for _, item := range hist.events {
			if item.createdAt.After(cutoff) {
				kept = append(kept, item)
			}
		}
		if len(kept) == 0 {
			delete(s.pushHistory, ownerID)
		} else {
			hist.events = kept
		}
	}
}

func (s *Server) unsubscribePush(ownerID string, sub *pushSubscriber) {
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	if set := s.pushSubs[ownerID]; set != nil {
		delete(set, sub)
		if len(set) == 0 {
			delete(s.pushSubs, ownerID)
		}
	}
}

func (s *Server) dispatchFCMAsync(ownerID string, tokens []string, ev relayproto.PushEvent) {
	s.pushMu.Lock()
	if s.closed {
		s.pushMu.Unlock()
		return
	}
	s.pushWG.Add(1)
	s.pushMu.Unlock()

	go func() {
		defer s.pushWG.Done()
		ctx, cancel := context.WithTimeout(s.pushCtx, fcmFanoutWorkerTimeout)
		defer cancel()
		for _, tok := range tokens {
			if ctx.Err() != nil {
				return
			}
			err := s.fcm.Send(ctx, tok, ev)
			if errors.Is(err, ErrFCMUnregistered) {
				s.store.RemoveFCMToken(ownerID, tok)
			}
		}
	}()
}

func (s *Server) handleClientNotificationsWS(w http.ResponseWriter, r *http.Request) {
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeClient)
	if !ok {
		return
	}
	if !s.limiter.Allow("pushws:"+tok.OwnerID, 30, time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many notification stream requests; retry shortly"})
		return
	}
	since := r.URL.Query().Get("since")
	sub, backlog, err := s.subscribePush(tok.OwnerID, since)
	if err != nil {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
		return
	}
	defer s.unsubscribePush(tok.OwnerID, sub)

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(16 * 1024)
	ctx, cancel := context.WithCancel(r.Context())
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
		_ = conn.Close(websocket.StatusNormalClosure, "done")
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-s.done:
			cancel()
		case <-ctx.Done():
		}
	}()

	// Drain incoming frames so websocket.Conn processes Ping/Pong and Close frames cleanly.
	readDone := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(readDone)
		defer cancel()
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}()

	if s.clientPingInterval > 0 && s.clientPingTimeout > 0 {
		pingInterval, pingTimeout, maxMisses := s.clientPingInterval, s.clientPingTimeout, s.clientPingMaxMisses
		wg.Add(1)
		go func() {
			defer wg.Done()
			runClientPingLoop(ctx, cancel, conn.Ping, pingInterval, pingTimeout, maxMisses)
		}()
	}

	writePush := func(ev relayproto.PushEvent) error {
		raw, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, raw)
	}

	sentIDs := map[string]struct{}{}
	for _, ev := range backlog {
		if err := writePush(ev); err != nil {
			return
		}
		sentIDs[ev.EventID] = struct{}{}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-readDone:
			return
		case ev := <-sub.ch:
			if _, dup := sentIDs[ev.EventID]; dup {
				continue
			}
			if err := writePush(ev); err != nil {
				return
			}
		}
	}
}
