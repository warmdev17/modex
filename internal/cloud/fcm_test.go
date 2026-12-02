package cloud

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/relayproto"
)

func testServiceAccountJSON(t *testing.T, tokenURI string) ([]byte, *rsa.PublicKey) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal pkcs8: %v", err)
	}
	privPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	raw, err := json.Marshal(map[string]any{
		"type":         "service_account",
		"project_id":   "modex-test-fcm",
		"private_key":  privPEM,
		"client_email": "fcm-test@modex-test-fcm.iam.gserviceaccount.com",
		"token_uri":    tokenURI,
	})
	if err != nil {
		t.Fatalf("marshal service account: %v", err)
	}
	return raw, &priv.PublicKey
}

func TestFCMSenderJWTOAuthCachingDataPayloadAndErrors(t *testing.T) {
	var oauthCalls atomic.Int32
	var sendCalls atomic.Int32
	var pubKey *rsa.PublicKey

	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		n := oauthCalls.Add(1)
		body, _ := io.ReadAll(r.Body)
		vals, err := url.ParseQuery(string(body))
		if err != nil {
			t.Fatalf("parse oauth form: %v", err)
		}
		if vals.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			t.Fatalf("unexpected grant_type=%q", vals.Get("grant_type"))
		}
		parts := strings.Split(vals.Get("assertion"), ".")
		if len(parts) != 3 {
			t.Fatalf("invalid JWT format")
		}
		signingInput := parts[0] + "." + parts[1]
		sig, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil {
			t.Fatalf("decode jwt sig: %v", err)
		}
		digest := sha256.Sum256([]byte(signingInput))
		if err := rsa.VerifyPKCS1v15(pubKey, crypto.SHA256, digest[:], sig); err != nil {
			t.Fatalf("JWT RS256 signature verification failed: %v", err)
		}
		claimsRaw, _ := base64.RawURLEncoding.DecodeString(parts[1])
		var claims map[string]any
		if json.Unmarshal(claimsRaw, &claims) != nil || claims["scope"] != fcmMessagingScope {
			t.Fatalf("unexpected JWT claims: %s", string(claimsRaw))
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"access_token": "tok-" + string(rune('0'+n)),
			"expires_in":   3600,
			"token_type":   "Bearer",
		})
	})

	var lastPayload map[string]any
	mux.HandleFunc("/v1/projects/modex-test-fcm/messages:send", func(w http.ResponseWriter, r *http.Request) {
		n := sendCalls.Add(1)
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer tok-") {
			t.Fatalf("missing bearer auth: %q", r.Header.Get("Authorization"))
		}
		raw, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		if json.Unmarshal(raw, &decoded) != nil {
			t.Fatalf("invalid FCM body: %s", string(raw))
		}
		lastPayload = decoded
		msg := decoded["message"].(map[string]any)
		tok := msg["token"].(string)
		switch tok {
		case "dead-token-404":
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error": map[string]any{
					"code":   404,
					"status": "NOT_FOUND",
					"details": []map[string]any{
						{"errorCode": "UNREGISTERED"},
					},
				},
			})
			return
		case "rotate-401":
			if n == 3 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": "projects/modex-test-fcm/messages/1"})
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	saJSON, key := testServiceAccountJSON(t, ts.URL+"/oauth/token")
	pubKey = key
	sender, err := NewFCMSenderFromJSON(saJSON, ts.Client(), ts.URL)
	if err != nil {
		t.Fatalf("new fcm sender: %v", err)
	}
	if !sender.Enabled() {
		t.Fatal("expected enabled sender")
	}
	now := time.Unix(1700000000, 0)
	sender.nowFunc = func() time.Time { return now }

	ev := relayproto.PushEvent{
		EventID:      "h_1:1",
		HostID:       "h_1",
		HostName:     "arch",
		ThreadID:     "thr_1",
		Agent:        "codex",
		Kind:         relayproto.PushKindDecisionRequired,
		DecisionID:   "dec_1",
		DecisionKind: relayproto.PushDecisionApproval,
		TurnID:       "turn_1",
		Title:        "Fix bug",
		TimestampMS:  1700000000000,
	}

	// Call 1 fetches OAuth token; Call 2 reuses cached OAuth token.
	if err := sender.Send(context.Background(), "good-token-1", ev); err != nil {
		t.Fatalf("send 1 failed: %v", err)
	}
	evTurn := ev
	evTurn.Kind = relayproto.PushKindTurnCompleted
	evTurn.DecisionID = ""
	evTurn.DecisionKind = ""
	if err := sender.Send(context.Background(), "dead-token-404", evTurn); !errors.Is(err, ErrFCMUnregistered) {
		t.Fatalf("expected ErrFCMUnregistered, got %v", err)
	}
	if oauthCalls.Load() != 1 {
		t.Fatalf("expected cached OAuth token across 2 calls, got %d oauth calls", oauthCalls.Load())
	}

	// Verify data-only payload (no "notification" key) and HIGH priority + 3600s ttl for turn_completed.
	msg := lastPayload["message"].(map[string]any)
	if _, hasNotif := msg["notification"]; hasNotif {
		t.Fatalf("FCM payload must be data-only, got notification=%v", msg["notification"])
	}
	androidCfg := msg["android"].(map[string]any)
	if androidCfg["priority"] != "HIGH" || androidCfg["ttl"] != "3600s" {
		t.Fatalf("unexpected android config: %+v", androidCfg)
	}
	data := msg["data"].(map[string]any)
	if data["host_id"] != "h_1" || data["thread_id"] != "thr_1" || data["kind"] != relayproto.PushKindTurnCompleted {
		t.Fatalf("unexpected data payload: %+v", data)
	}

	// Verify 401 refreshes OAuth token once and succeeds.
	if err := sender.Send(context.Background(), "rotate-401", ev); err != nil {
		t.Fatalf("expected 401 retry with fresh oauth token to succeed, got %v", err)
	}
	if oauthCalls.Load() != 2 {
		t.Fatalf("expected OAuth refresh on 401, got %d oauth calls", oauthCalls.Load())
	}
}
