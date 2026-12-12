package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/warmdev/modex/internal/relayproto"
)

type mockPushSender struct {
	mu          sync.Mutex
	enabled     bool
	unregTokens map[string]bool
	sent        []mockSentPush
	doneCh      chan struct{}
	targetCount int
}

type mockSentPush struct {
	token string
	ev    relayproto.PushEvent
}

func (m *mockPushSender) Enabled() bool { return m.enabled }

func (m *mockPushSender) Send(ctx context.Context, token string, ev relayproto.PushEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, mockSentPush{token: token, ev: ev})
	if m.targetCount > 0 && len(m.sent) >= m.targetCount && m.doneCh != nil {
		select {
		case <-m.doneCh:
		default:
			close(m.doneCh)
		}
	}
	if m.unregTokens[token] {
		return ErrFCMUnregistered
	}
	return nil
}

func doJSONReq(t *testing.T, method, url, bearer string, body any) *http.Response {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request %s %s: %v", method, url, err)
	}
	return resp
}

func TestPushDeviceLifecycleAndStoreCap(t *testing.T) {
	store, _, ts, _, hostTok, clientTok := setupTestCloud(t)

	// Host token cannot register client push device.
	resp := doJSONReq(t, http.MethodPost, ts.URL+"/v1/account/push-devices", hostTok, map[string]any{
		"device_id": "dev-1", "platform": "android", "fcm_token": "tok-1",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for host token, got %d", resp.StatusCode)
	}

	// Client registers device (unconfigured FCM => fcm_enabled=false).
	resp = doJSONReq(t, http.MethodPost, ts.URL+"/v1/account/push-devices", clientTok, map[string]any{
		"device_id": "dev-1", "platform": "android", "label": "Pixel\n\tPhone", "fcm_token": "fcm-a",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on push device register, got %d", resp.StatusCode)
	}
	var reg relayproto.PushDeviceRegistrationResponse
	if json.NewDecoder(resp.Body).Decode(&reg) != nil {
		t.Fatal("decode registration response")
	}
	resp.Body.Close()
	if reg.DeviceID != "dev-1" || reg.FCMEnabled || reg.WSURL != "wss://test.local/v1/client/notifications/ws" {
		t.Fatalf("unexpected reg response: %+v", reg)
	}

	// Adding 17 more devices caps at 16 per owner.
	for i := 0; i < 17; i++ {
		resp = doJSONReq(t, http.MethodPost, ts.URL+"/v1/account/push-devices", clientTok, map[string]any{
			"device_id": "dev-cap-" + string(rune('a'+i)), "platform": "android",
		})
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("register cap %d: status=%d", i, resp.StatusCode)
		}
	}
	if devs := store.PushDevicesForOwner("bradar"); len(devs) != 16 {
		t.Fatalf("expected 16-device cap, got %d", len(devs))
	}

	// Cross-owner delete cannot delete bradar's device.
	_ = store.EnsureOwner("other-user", relayproto.PlanBasic)
	otherTok, _, _ := store.CreateToken(relayproto.ScopeClient, "other-user", "", "other-phone")
	resp = doJSONReq(t, http.MethodDelete, ts.URL+"/v1/account/push-devices/dev-cap-q", otherTok, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cross-owner delete status=%d", resp.StatusCode)
	}
	var crossDel struct {
		Deleted bool `json:"deleted"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&crossDel)
	resp.Body.Close()
	if crossDel.Deleted {
		t.Fatal("other owner was able to delete bradar's push device")
	}
	if devs := store.PushDevicesForOwner("bradar"); len(devs) != 16 {
		t.Fatalf("expected bradar's 16 devices untouched after cross-owner delete, got %d", len(devs))
	}

	// Owner-scoped delete removes device.
	resp = doJSONReq(t, http.MethodDelete, ts.URL+"/v1/account/push-devices/dev-cap-q", clientTok, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete device status=%d", resp.StatusCode)
	}
	resp.Body.Close()
	if devs := store.PushDevicesForOwner("bradar"); len(devs) != 15 {
		t.Fatalf("expected 15 devices after delete, got %d", len(devs))
	}
}

func TestPushHostEventSecuritySpoofingSanitizationAndFanout(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = store.EnsureOwner("bradar", relayproto.PlanPlus)
	_ = store.EnsureOwner("other", relayproto.PlanBasic)
	host, _ := store.RegisterHost("bradar", "real-host", "Desktop", relayproto.HostKindRelay)
	hostTok, _, _ := store.CreateToken(relayproto.ScopeHost, "bradar", host.ID, "home")
	clientTok, _, _ := store.CreateToken(relayproto.ScopeClient, "bradar", "", "phone")
	otherTok, _, _ := store.CreateToken(relayproto.ScopeClient, "other", "", "other-phone")

	mockFCM := &mockPushSender{
		enabled:     true,
		unregTokens: map[string]bool{"stale-token": true},
		doneCh:      make(chan struct{}),
		targetCount: 2,
	}
	srv := NewServer(store, Config{
		Mode:        "all",
		POPID:       "pop-test",
		Region:      "vn",
		PublicWSURL: "wss://test.local",
		FCM:         mockFCM,
	})
	ts := httptest.NewServer(srv.Handler())
	defer func() { srv.Close(); ts.Close() }()

	for _, dev := range []map[string]any{
		{"device_id": "dev-stale", "platform": "android", "fcm_token": "stale-token"},
		{"device_id": "dev-live", "platform": "android", "fcm_token": "live-token"},
	} {
		r := doJSONReq(t, http.MethodPost, ts.URL+"/v1/account/push-devices", clientTok, dev)
		r.Body.Close()
	}

	// Open client notification WS for bradar and other owner (ensuring owner isolation).
	wsBase := strings.Replace(ts.URL, "http://", "ws://", 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsBase+"/v1/client/notifications/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + clientTok}},
	})
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.CloseNow()

	otherConn, _, err := websocket.Dial(ctx, wsBase+"/v1/client/notifications/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + otherTok}},
	})
	if err != nil {
		t.Fatalf("other ws dial: %v", err)
	}
	defer otherConn.CloseNow()

	// Reject unknown kind, empty thread_id, and oversize body.
	for _, bad := range []any{
		map[string]any{"thread_id": "thr-1", "kind": "unknown_kind"},
		map[string]any{"thread_id": "", "kind": "turn_completed"},
		map[string]any{"thread_id": "thr-1", "kind": "decision_required"},
		map[string]any{"thread_id": "thr-1", "kind": "turn_completed", "title": strings.Repeat("x", 5000)},
	} {
		r := doJSONReq(t, http.MethodPost, ts.URL+"/v1/host/events", hostTok, bad)
		r.Body.Close()
		if r.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid host event %+v, got %d", bad, r.StatusCode)
		}
	}

	// Spoofed host_id in body MUST be overwritten by verified ScopeHost token; long/control-char title sanitized to <=80 runes.
	longTitle := "Fix\x00\n\tbug " + strings.Repeat("a", 120)
	r := doJSONReq(t, http.MethodPost, ts.URL+"/v1/host/events", hostTok, map[string]any{
		"host_id":       "evil-spoofed-host",
		"thread_id":     "thr-123",
		"agent":         "codex",
		"kind":          relayproto.PushKindDecisionRequired,
		"decision_id":   "dec-9",
		"decision_kind": "approval",
		"turn_id":       "turn-1",
		"title":         longTitle,
	})
	if r.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", r.StatusCode)
	}
	var accepted struct {
		Accepted bool   `json:"accepted"`
		EventID  string `json:"event_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&accepted)
	r.Body.Close()

	// WS subscriber receives sanitized event with real host_id and HostName fallback from Store.
	msgType, raw, err := conn.Read(ctx)
	if err != nil || msgType != websocket.MessageText {
		t.Fatalf("ws read failed: type=%v err=%v", msgType, err)
	}
	var wsEv relayproto.PushEvent
	if json.Unmarshal(raw, &wsEv) != nil {
		t.Fatalf("unmarshal ws event: %s", string(raw))
	}
	if wsEv.HostID != host.ID || wsEv.HostName != "Desktop" || wsEv.EventID != accepted.EventID {
		t.Fatalf("spoofing/normalization failed: %+v", wsEv)
	}
	if len([]rune(wsEv.Title)) != relayproto.MaxPushTitleRunes || strings.ContainsAny(wsEv.Title, "\x00\n\t") {
		t.Fatalf("title not sanitized cleanly: %q", wsEv.Title)
	}

	// Post a second event so we can verify ?since= replay.
	r2 := doJSONReq(t, http.MethodPost, ts.URL+"/v1/host/events", hostTok, map[string]any{
		"thread_id": "thr-123",
		"agent":     "codex",
		"kind":      relayproto.PushKindTurnCompleted,
		"turn_id":   "turn-1",
		"title":     "Short title",
	})
	r2.Body.Close()

	// New subscriber with ?since=<first event_id> receives ONLY the second event.
	connSince, _, err := websocket.Dial(ctx, wsBase+"/v1/client/notifications/ws?since="+accepted.EventID, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + clientTok}},
	})
	if err != nil {
		t.Fatalf("ws since dial: %v", err)
	}
	defer connSince.CloseNow()
	_, raw2, err := connSince.Read(ctx)
	if err != nil {
		t.Fatalf("ws since read: %v", err)
	}
	var ev2 relayproto.PushEvent
	_ = json.Unmarshal(raw2, &ev2)
	if ev2.Kind != relayproto.PushKindTurnCompleted || ev2.EventID == accepted.EventID {
		t.Fatalf("unexpected ?since replay event: %+v", ev2)
	}

	// Verify other owner did NOT receive anything.
	shortCtx, shortCancel := context.WithTimeout(ctx, 120*time.Millisecond)
	defer shortCancel()
	if _, _, err := otherConn.Read(shortCtx); err == nil {
		t.Fatal("cross-owner leak on notifications WS")
	}

	// Wait for FCM async fan-out and verify unregistered token was pruned while live token stayed.
	select {
	case <-mockFCM.doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async FCM dispatch")
	}
	deadline := time.Now().Add(2 * time.Second)
	pruned := false
	for time.Now().Before(deadline) {
		devs := store.PushDevicesForOwner("bradar")
		staleCleared, liveKept := false, false
		for _, d := range devs {
			if d.ID == "dev-stale" && d.FCMToken == "" {
				staleCleared = true
			}
			if d.ID == "dev-live" && d.FCMToken == "live-token" {
				liveKept = true
			}
		}
		if staleCleared && liveKept {
			pruned = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !pruned {
		t.Fatalf("expected stale FCM token pruned and live token kept: %+v", store.PushDevicesForOwner("bradar"))
	}
}

func TestNotificationsWSPingTimeoutClosesDeadClient(t *testing.T) {
	_, srv, ts, _, _, clientTok := setupTestCloud(t)
	srv.clientPingInterval = 30 * time.Millisecond
	srv.clientPingTimeout = 40 * time.Millisecond
	srv.clientPingMaxMisses = 2

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	wsBase := strings.Replace(ts.URL, "http://", "ws://", 1)
	// Dial without reading so the client never answers WebSocket Ping frames.
	conn, _, err := websocket.Dial(ctx, wsBase+"/v1/client/notifications/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + clientTok}},
	})
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.CloseNow()

	// Wait for the server's ping loop to detect consecutive misses and unsubscribe the dead subscriber.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		srv.pushMu.Lock()
		remaining := len(srv.pushSubs["bradar"])
		srv.pushMu.Unlock()
		if remaining == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("notifications WS subscriber was not cleaned up after client stopped answering pings")
}
