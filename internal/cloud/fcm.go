package cloud

import (
	"bytes"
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
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/relayproto"
)

const (
	defaultFCMBaseURL   = "https://fcm.googleapis.com"
	defaultOAuthToken   = "https://oauth2.googleapis.com/token"
	fcmMessagingScope   = "https://www.googleapis.com/auth/firebase.messaging"
	fcmMaxResponseBytes = 64 * 1024
)

var ErrFCMUnregistered = errors.New("fcm token unregistered")

type PushSender interface {
	Enabled() bool
	Send(ctx context.Context, token string, ev relayproto.PushEvent) error
}

type serviceAccountJSON struct {
	Type        string `json:"type"`
	ProjectID   string `json:"project_id"`
	PrivateKey  string `json:"private_key"`
	ClientEmail string `json:"client_email"`
	TokenURI    string `json:"token_uri"`
}

// FCMSender sends data-only high-priority Android messages via Firebase Cloud Messaging HTTP v1
// using a Google Service Account and Go's standard library crypto (zero external dependencies).
type FCMSender struct {
	projectID    string
	clientEmail  string
	tokenURI     string
	endpointBase string
	privateKey   *rsa.PrivateKey
	httpClient   *http.Client

	mu          sync.Mutex
	accessToken string
	expiresAt   time.Time
	nowFunc     func() time.Time
}

func LoadFCMSender(path string) (*FCMSender, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("empty FCM credentials path")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read FCM credentials: %w", err)
	}
	return NewFCMSenderFromJSON(raw, nil, "")
}

func NewFCMSenderFromJSON(raw []byte, httpClient *http.Client, endpointBase string) (*FCMSender, error) {
	var sa serviceAccountJSON
	if err := json.Unmarshal(raw, &sa); err != nil {
		return nil, fmt.Errorf("parse FCM service account JSON: %w", err)
	}
	sa.ProjectID = strings.TrimSpace(sa.ProjectID)
	sa.ClientEmail = strings.TrimSpace(sa.ClientEmail)
	sa.TokenURI = strings.TrimSpace(sa.TokenURI)
	if sa.TokenURI == "" {
		sa.TokenURI = defaultOAuthToken
	}
	if sa.ProjectID == "" || sa.ClientEmail == "" || strings.TrimSpace(sa.PrivateKey) == "" {
		return nil, errors.New("FCM service account missing project_id, client_email, or private_key")
	}
	privKey, err := parseRSAPrivateKeyPEM([]byte(sa.PrivateKey))
	if err != nil {
		return nil, err
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	endpointBase = strings.TrimRight(strings.TrimSpace(endpointBase), "/")
	if endpointBase == "" {
		endpointBase = defaultFCMBaseURL
	}
	return &FCMSender{
		projectID:    sa.ProjectID,
		clientEmail:  sa.ClientEmail,
		tokenURI:     sa.TokenURI,
		endpointBase: endpointBase,
		privateKey:   privKey,
		httpClient:   httpClient,
		nowFunc:      time.Now,
	}, nil
}

func parseRSAPrivateKeyPEM(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("invalid FCM private key PEM")
	}
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("FCM private key is not RSA")
		}
		return rsaKey, nil
	}
	if rsaKey, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return rsaKey, nil
	}
	return nil, errors.New("unable to parse FCM RSA private key")
}

func (f *FCMSender) Enabled() bool {
	return f != nil && f.privateKey != nil && f.projectID != ""
}

func (f *FCMSender) now() time.Time {
	if f.nowFunc != nil {
		return f.nowFunc()
	}
	return time.Now()
}

func (f *FCMSender) mintJWT(now time.Time) (string, error) {
	headerRaw, err := json.Marshal(map[string]string{
		"alg": "RS256",
		"typ": "JWT",
	})
	if err != nil {
		return "", err
	}
	iat := now.Unix()
	claimsRaw, err := json.Marshal(map[string]any{
		"iss":   f.clientEmail,
		"scope": fcmMessagingScope,
		"aud":   f.tokenURI,
		"iat":   iat,
		"exp":   iat + 3600,
	})
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(headerRaw) + "." +
		base64.RawURLEncoding.EncodeToString(claimsRaw)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.privateKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign FCM JWT: %w", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func (f *FCMSender) bearerToken(ctx context.Context, forceRefresh bool) (string, error) {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !forceRefresh && f.accessToken != "" && now.Add(5*time.Minute).Before(f.expiresAt) {
		return f.accessToken, nil
	}

	assertion, err := f.mintJWT(now)
	if err != nil {
		return "", err
	}
	form := url.Values{}
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
	form.Set("assertion", assertion)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.tokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("oauth token request failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, fcmMaxResponseBytes))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("oauth token exchange status %d", resp.StatusCode)
	}
	var tokResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tokResp); err != nil || strings.TrimSpace(tokResp.AccessToken) == "" {
		return "", errors.New("oauth token response missing access_token")
	}
	ttl := time.Duration(tokResp.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = time.Hour
	}
	f.accessToken = tokResp.AccessToken
	f.expiresAt = now.Add(ttl)
	return f.accessToken, nil
}

func fcmDataPayload(ev relayproto.PushEvent) map[string]string {
	data := map[string]string{
		"event_id":     ev.EventID,
		"host_id":      ev.HostID,
		"thread_id":    ev.ThreadID,
		"kind":         ev.Kind,
		"timestamp_ms": strconv.FormatInt(ev.TimestampMS, 10),
	}
	if ev.HostName != "" {
		data["host_name"] = ev.HostName
	}
	if ev.Agent != "" {
		data["agent"] = ev.Agent
	}
	if ev.DecisionID != "" {
		data["decision_id"] = ev.DecisionID
	}
	if ev.DecisionKind != "" {
		data["decision_kind"] = ev.DecisionKind
	}
	if ev.TurnID != "" {
		data["turn_id"] = ev.TurnID
	}
	if ev.Title != "" {
		data["title"] = ev.Title
	}
	return data
}

func (f *FCMSender) Send(ctx context.Context, deviceToken string, ev relayproto.PushEvent) error {
	if !f.Enabled() {
		return errors.New("FCM sender not configured")
	}
	deviceToken = strings.TrimSpace(deviceToken)
	if deviceToken == "" {
		return errors.New("empty FCM device token")
	}

	ttl := "3600s"
	if ev.Kind == relayproto.PushKindDecisionRequired {
		ttl = "86400s"
	}
	payload, err := json.Marshal(map[string]any{
		"message": map[string]any{
			"token": deviceToken,
			"data":  fcmDataPayload(ev),
			"android": map[string]any{
				"priority": "HIGH",
				"ttl":      ttl,
			},
		},
	})
	if err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s/v1/projects/%s/messages:send", f.endpointBase, url.PathEscape(f.projectID))
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := f.bearerToken(ctx, attempt > 0)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")

		resp, err := f.httpClient.Do(req)
		if err != nil {
			return err
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, fcmMaxResponseBytes))
		_ = resp.Body.Close()

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return nil
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			continue
		}
		if isFCMUnregisteredResponse(resp.StatusCode, respBody) {
			return ErrFCMUnregistered
		}
		return fmt.Errorf("FCM send status %d", resp.StatusCode)
	}
	return errors.New("FCM authentication failed")
}

func isFCMUnregisteredResponse(status int, body []byte) bool {
	if status == http.StatusNotFound {
		return true
	}
	var fcmErr struct {
		Error struct {
			Status  string `json:"status"`
			Details []struct {
				ErrorCode string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &fcmErr) != nil {
		return false
	}
	if fcmErr.Error.Status == "NOT_FOUND" {
		return true
	}
	for _, d := range fcmErr.Error.Details {
		if d.ErrorCode == "UNREGISTERED" {
			return true
		}
	}
	return false
}
