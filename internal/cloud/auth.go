package cloud

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/relayproto"
)

type OAuthProviderConfig struct {
	ClientID     string
	ClientSecret string
}

func (c OAuthProviderConfig) Enabled() bool {
	return strings.TrimSpace(c.ClientID) != "" && strings.TrimSpace(c.ClientSecret) != ""
}

type AuthConfig struct {
	PublicBaseURL               string
	AllowRegistration           bool
	DisablePasswordRegistration bool
	DisablePasswordAuth         bool
	RequireVerifiedOAuthEmail   bool
	TrustCFConnectingIP         bool
	Google                      OAuthProviderConfig
	GitHub                      OAuthProviderConfig
}

const (
	maxDeviceAuthEntries  = 1024
	maxOAuthStateEntries  = 2048
	maxOAuthTicketEntries = 2048
)

var (
	githubOAuthTokenURL = "https://github.com/login/oauth/access_token"
	githubUserURL       = "https://api.github.com/user"
	githubUserEmailsURL = "https://api.github.com/user/emails"
)

type deviceAuthEntry struct {
	DeviceCodeHash string
	UserCode       string
	Mode           string // "host" | "client"
	DeviceLabel    string
	HostName       string
	SSHUser        string
	SSHHostPin     string
	StateDir       string
	Status         string // "pending" | "approved" | "denied"
	OwnerID        string
	HostID         string
	HostToken      string
	ClientToken    string
	TokenID        string
	ExpiresAt      time.Time
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) ||
			r == 0x061C ||
			r == 0x200E || r == 0x200F ||
			(r >= 0x202A && r <= 0x202E) ||
			(r >= 0x2066 && r <= 0x2069) {
			return true
		}
	}
	return false
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

type oauthStateEntry struct {
	Provider     string
	Mobile       bool
	NextPath     string
	CookieHash   string
	PKCEVerifier string
	ClientState  string
	ExpiresAt    time.Time
}

const oauthBindCookieName = "modex_oauth_bind"

func validClientState(raw string) bool {
	if len(raw) < 16 || len(raw) > 128 {
		return false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func generatePKCE() (verifier, challenge string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func hashOAuthBind(nonce string) string {
	sum := sha256.Sum256([]byte(nonce))
	return hex.EncodeToString(sum[:])
}

type oauthTicketEntry struct {
	OwnerID   string
	ExpiresAt time.Time
}

var cgnatCIDR = func() *net.IPNet {
	_, n, _ := net.ParseCIDR("100.64.0.0/10")
	return n
}()

func isPublicRoutableIP(ip net.IP) bool {
	if ip == nil ||
		ip.IsPrivate() ||
		ip.IsLoopback() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		if ip4.Equal(net.IPv4bcast) || cgnatCIDR.Contains(ip4) {
			return false
		}
	}
	return true
}

func rightmostXFFIP(r *http.Request) string {
	vals := r.Header.Values("X-Forwarded-For")
	fallback := ""
	for vi := len(vals) - 1; vi >= 0; vi-- {
		parts := strings.Split(vals[vi], ",")
		for i := len(parts) - 1; i >= 0; i-- {
			parsed := net.ParseIP(strings.TrimSpace(parts[i]))
			if parsed == nil {
				continue
			}
			if fallback == "" {
				fallback = parsed.String()
			}
			if isPublicRoutableIP(parsed) {
				return parsed.String()
			}
		}
	}
	return fallback
}

func clientIP(r *http.Request) string {
	return clientIPWithTrust(r, false)
}

func clientIPWithTrust(r *http.Request, trustCF bool) string {
	peer, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil || peer == "" {
		peer = strings.TrimSpace(r.RemoteAddr)
	}
	if ip := net.ParseIP(peer); ip != nil && ip.IsLoopback() {
		if trustCF {
			if parsed := net.ParseIP(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); parsed != nil {
				return parsed.String()
			}
		}
		if xffIP := rightmostXFFIP(r); xffIP != "" {
			return xffIP
		}
		for _, cand := range []string{
			r.Header.Get("CF-Connecting-IP"),
			r.Header.Get("X-Real-IP"),
		} {
			if parsed := net.ParseIP(strings.TrimSpace(cand)); parsed != nil {
				return parsed.String()
			}
		}
	}
	return peer
}

func (s *Server) requestIP(r *http.Request) string {
	return clientIPWithTrust(r, s.cfg.Auth.TrustCFConnectingIP)
}

func (s *Server) authenticateBearer(w http.ResponseWriter, r *http.Request, scopes ...relayproto.TokenScope) (TokenRecord, bool) {
	ip := s.requestIP(r)
	if !s.authFailLimiter.Check("authfail:"+ip, 60, 5*time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many failed authentication attempts; try again later"})
		return TokenRecord{}, false
	}
	tok, ok := s.store.Authenticate(bearerToken(r), scopes...)
	if !ok {
		s.authFailLimiter.Record("authfail:"+ip, 5*time.Minute)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return TokenRecord{}, false
	}
	return tok, true
}

func (s *Server) passwordAuthAllowed() bool {
	return !s.cfg.Auth.DisablePasswordAuth
}

func (s *Server) passwordRegistrationAllowed() bool {
	return s.cfg.Auth.AllowRegistration && !s.cfg.Auth.DisablePasswordAuth && !s.cfg.Auth.DisablePasswordRegistration
}

func isSafeStateDir(sd string) bool {
	if sd == "" || strings.ContainsAny(sd, "\r\n\x00") || strings.HasPrefix(sd, "//") {
		return false
	}
	for _, seg := range strings.FieldsFunc(sd, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return false
		}
	}
	return strings.HasPrefix(sd, "/") || hoststate.IsSafeWindowsAbs(sd)
}

func generateUserCode() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	var b strings.Builder
	b.Grow(9)
	for i := 0; i < 8; i++ {
		if i == 4 {
			b.WriteByte('-')
		}
		b.WriteByte(alphabet[int(raw[i])%len(alphabet)])
	}
	return b.String(), nil
}

func normalizeUserCode(raw string) string {
	cleaned := strings.ToUpper(strings.TrimSpace(raw))
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	cleaned = strings.ReplaceAll(cleaned, "-", "")
	if len(cleaned) == 8 {
		return cleaned[:4] + "-" + cleaned[4:]
	}
	return strings.ToUpper(strings.TrimSpace(raw))
}

func (s *Server) publicBaseURL(r *http.Request) string {
	if base := strings.TrimRight(strings.TrimSpace(s.cfg.Auth.PublicBaseURL), "/"); base != "" {
		return base
	}
	if base := strings.TrimRight(strings.TrimSpace(s.cfg.PublicPingURL), "/"); base != "" {
		return strings.TrimSuffix(base, "/v1/ping")
	}
	scheme := "https"
	if r.TLS == nil && (strings.HasPrefix(r.Host, "127.0.0.1") || strings.HasPrefix(r.Host, "localhost") || strings.HasPrefix(r.Host, "[::1]")) {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

func (s *Server) pushAuthorizedKeysToOwner(ownerID string) {
	keys := s.store.ListSSHKeys(ownerID)
	payload, err := json.Marshal(relayproto.AuthorizedKeysPayload{Keys: keys})
	if err != nil {
		return
	}
	s.mu.RLock()
	targets := make([]*hostSession, 0)
	for _, hs := range s.hosts {
		if hs.ownerID == ownerID {
			targets = append(targets, hs)
		}
	}
	s.mu.RUnlock()
	for _, hs := range targets {
		go func(sess *hostSession) {
			_ = sess.writeFrame(sess.ctx, relayproto.Frame{
				Type:    relayproto.FrameAuthorizedKeys,
				Payload: payload,
			})
		}(hs)
	}
}

func (s *Server) handleAuthProviders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, relayproto.AuthProvidersResponse{
		Password:             s.passwordAuthAllowed(),
		PasswordRegistration: s.passwordRegistrationAllowed(),
		Google:               s.cfg.Auth.Google.Enabled(),
		GitHub:               s.cfg.Auth.GitHub.Enabled(),
		RegistrationOpen:     s.cfg.Auth.AllowRegistration,
	})
}

func (s *Server) handleAuthRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.cfg.Auth.AllowRegistration {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "account registration is disabled on this server"})
		return
	}
	if !s.passwordRegistrationAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "password registration is disabled on this server; sign in with GitHub or Google"})
		return
	}
	if !s.limiter.Allow("reg:"+s.requestIP(r), 10, 5*time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many requests; try again later"})
		return
	}
	var req struct {
		Email       string `json:"email"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
		DeviceLabel string `json:"device_label"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	owner, err := s.store.RegisterAccount(req.Email, req.Password, req.DisplayName)
	if err != nil {
		if errors.Is(err, ErrOwnerLimitReached) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "this relay has reached its account capacity; self-host modex-cloud to continue"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	label := strings.TrimSpace(req.DeviceLabel)
	if label == "" {
		label = "client"
	}
	token, _, err := s.store.CreateToken(relayproto.ScopeClient, owner.ID, "", label)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create session token"})
		return
	}
	profile, _ := s.store.AccountProfile(owner.ID)
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":   token,
		"account": profile,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.passwordAuthAllowed() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "password sign-in is disabled on this server; sign in with GitHub or Google"})
		return
	}
	ip := s.requestIP(r)
	if !s.limiter.Allow("login:"+ip, 20, 5*time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many sign-in attempts; wait a few minutes"})
		return
	}
	var req struct {
		Email       string `json:"email"`
		Password    string `json:"password"`
		DeviceLabel string `json:"device_label"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	owner, err := s.store.AuthenticatePassword(req.Email, req.Password)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid email or password"})
		return
	}
	label := strings.TrimSpace(req.DeviceLabel)
	if label == "" {
		label = "client"
	}
	token, _, err := s.store.CreateToken(relayproto.ScopeClient, owner.ID, "", label)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create session token"})
		return
	}
	profile, _ := s.store.AccountProfile(owner.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":   token,
		"account": profile,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeClient)
	if !ok {
		return
	}
	_ = s.store.RevokeToken(tok.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeviceStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.limiter.Allow("devstart:"+s.requestIP(r), 15, 5*time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many login requests; try again later"})
		return
	}
	var req relayproto.DeviceStartRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "host"
	}
	if mode != "host" && mode != "client" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid device flow mode"})
		return
	}

	var (
		deviceLabel string
		hostName    string
		sshUser     string
		sshPin      string
		stateDir    string
	)
	if mode == "client" {
		deviceLabel = strings.TrimSpace(req.DeviceLabel)
		if deviceLabel == "" {
			deviceLabel = strings.TrimSpace(req.HostName)
		}
		if deviceLabel == "" {
			deviceLabel = "Modex Client"
		}
		if hasControlChar(deviceLabel) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid device_label"})
			return
		}
		deviceLabel = truncateRunes(deviceLabel, 80)
	} else {
		hostName = strings.TrimSpace(req.HostName)
		if hostName == "" {
			hostName = "My computer"
		}
		if len(hostName) > 80 {
			hostName = hostName[:80]
		}
		sshUser = strings.TrimSpace(req.SSHUser)
		if len(sshUser) > 64 || strings.ContainsAny(sshUser, " \t\r\n\x00") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid ssh_user"})
			return
		}
		sshPin = strings.TrimSpace(req.SSHHostPin)
		if sshPin != "" && !relayproto.ValidTLSPin(sshPin) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid ssh_host_pin"})
			return
		}
		stateDir = strings.TrimSpace(req.StateDir)
		if stateDir != "" && !isSafeStateDir(stateDir) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid state_dir"})
			return
		}
	}

	deviceCode, err := randomHex(24)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	userCode, err := generateUserCode()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
		return
	}
	now := time.Now()
	ttl := 10 * time.Minute
	entry := &deviceAuthEntry{
		DeviceCodeHash: hashToken(deviceCode),
		UserCode:       userCode,
		Mode:           mode,
		DeviceLabel:    deviceLabel,
		HostName:       hostName,
		SSHUser:        sshUser,
		SSHHostPin:     sshPin,
		StateDir:       stateDir,
		Status:         "pending",
		ExpiresAt:      now.Add(ttl),
	}

	s.mu.Lock()
	var expiredTokenIDs []string
	for k, v := range s.deviceAuths {
		if now.After(v.ExpiresAt) {
			if v.TokenID != "" {
				expiredTokenIDs = append(expiredTokenIDs, v.TokenID)
			}
			delete(s.deviceAuths, k)
		}
	}
	if _, dup := s.deviceAuths[userCode]; !dup && len(s.deviceAuths) >= maxDeviceAuthEntries {
		s.mu.Unlock()
		for _, id := range expiredTokenIDs {
			_ = s.store.RevokeToken(id)
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "too many pending login requests; try again shortly"})
		return
	}
	s.deviceAuths[userCode] = entry
	s.mu.Unlock()
	for _, id := range expiredTokenIDs {
		_ = s.store.RevokeToken(id)
	}

	verifyURL := s.publicBaseURL(r) + "/auth/device?code=" + url.QueryEscape(userCode)
	writeJSON(w, http.StatusOK, relayproto.DeviceStartResponse{
		Mode:            mode,
		DeviceCode:      deviceCode,
		UserCode:        userCode,
		VerificationURL: verifyURL,
		ExpiresIn:       int(ttl.Seconds()),
		Interval:        2,
	})
}

func (s *Server) approveOrDenyDevice(ownerID, rawUserCode string, approve bool) error {
	code := normalizeUserCode(rawUserCode)
	now := time.Now()

	s.mu.Lock()
	entry := s.deviceAuths[code]
	if entry == nil || now.After(entry.ExpiresAt) {
		delete(s.deviceAuths, code)
		s.mu.Unlock()
		return errors.New("verification code is invalid or expired")
	}
	if entry.Status != "pending" {
		s.mu.Unlock()
		return errors.New("this login request was already handled")
	}
	if !approve {
		entry.Status = "denied"
		s.mu.Unlock()
		return nil
	}
	mode := entry.Mode
	if mode == "" {
		mode = "host"
	}
	deviceLabel := entry.DeviceLabel
	hostName := entry.HostName
	sshUser := entry.SSHUser
	sshPin := entry.SSHHostPin
	stateDir := entry.StateDir
	s.mu.Unlock()

	if mode == "client" {
		label := strings.TrimSpace(deviceLabel)
		if label == "" {
			label = "Modex Client"
		}
		clientToken, tokRec, err := s.store.CreateToken(relayproto.ScopeClient, ownerID, "", label)
		if err != nil {
			return err
		}
		s.mu.Lock()
		if cur := s.deviceAuths[code]; cur == entry && cur.Status == "pending" && !time.Now().After(cur.ExpiresAt) {
			cur.Status = "approved"
			cur.OwnerID = ownerID
			cur.ClientToken = clientToken
			cur.TokenID = tokRec.ID
			s.mu.Unlock()
			return nil
		}
		s.mu.Unlock()
		_ = s.store.RevokeToken(tokRec.ID)
		return errors.New("verification code expired before approval completed")
	}

	// Reuse an existing host record if the same owner already registered a host with the exact same SSH host pin and user.
	var host HostRecord
	var err error
	if sshPin != "" {
		for _, existing := range s.store.HostsForOwner(ownerID) {
			if existing.SSHHostPin == sshPin && (sshUser == "" || existing.SSHUser == sshUser) {
				host = existing
				_ = s.store.TouchHostMetadata(existing.ID, hostName, relayproto.HostKindRelay, nil, sshUser, sshPin, stateDir)
				break
			}
		}
	}
	if host.ID == "" {
		host, err = s.store.RegisterHostWithSSH(ownerID, "", hostName, relayproto.HostKindRelay, sshUser, sshPin, stateDir)
		if err != nil {
			return err
		}
	}
	hostToken, tokRec, err := s.store.CreateToken(relayproto.ScopeHost, ownerID, host.ID, hostName)
	if err != nil {
		return err
	}

	s.mu.Lock()
	if cur := s.deviceAuths[code]; cur == entry && cur.Status == "pending" && !time.Now().After(cur.ExpiresAt) {
		cur.Status = "approved"
		cur.OwnerID = ownerID
		cur.HostID = host.ID
		cur.HostToken = hostToken
		cur.TokenID = tokRec.ID
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	_ = s.store.RevokeToken(tokRec.ID)
	return errors.New("verification code expired before approval completed")
}

func (s *Server) handleDeviceApproveAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeClient)
	if !ok {
		return
	}
	if !s.limiter.Allow("devapprove:"+tok.OwnerID, 20, 5*time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many approval attempts; try again later"})
		return
	}
	var req struct {
		UserCode string `json:"user_code"`
		Deny     bool   `json:"deny"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	if err := s.approveOrDenyDevice(tok.OwnerID, req.UserCode, !req.Deny); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrHostLimitReached) {
			status = http.StatusTooManyRequests
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDevicePoll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.limiter.Allow("devpoll:"+s.requestIP(r), 120, time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many requests; try again later"})
		return
	}
	var req struct {
		DeviceCode string `json:"device_code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024)).Decode(&req); err != nil || strings.TrimSpace(req.DeviceCode) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "device_code is required"})
		return
	}
	wantHash := []byte(hashToken(strings.TrimSpace(req.DeviceCode)))
	now := time.Now()

	s.mu.Lock()
	var matchedCode string
	var matched *deviceAuthEntry
	for code, entry := range s.deviceAuths {
		if subtle.ConstantTimeCompare([]byte(entry.DeviceCodeHash), wantHash) == 1 {
			matchedCode = code
			matched = entry
			break
		}
	}
	if matched == nil || now.After(matched.ExpiresAt) {
		var orphanTokID string
		if matchedCode != "" {
			if matched != nil {
				orphanTokID = matched.TokenID
			}
			delete(s.deviceAuths, matchedCode)
		}
		s.mu.Unlock()
		if orphanTokID != "" {
			_ = s.store.RevokeToken(orphanTokID)
		}
		writeJSON(w, http.StatusOK, relayproto.DevicePollResponse{Status: "expired"})
		return
	}
	switch matched.Status {
	case "pending":
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, relayproto.DevicePollResponse{Status: "pending"})
		return
	case "denied":
		delete(s.deviceAuths, matchedCode)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, relayproto.DevicePollResponse{Status: "denied"})
		return
	case "approved":
		mode := matched.Mode
		if mode == "" {
			mode = "host"
		}
		resp := relayproto.DevicePollResponse{
			Status:      "approved",
			Mode:        mode,
			HostID:      matched.HostID,
			HostToken:   matched.HostToken,
			HostName:    matched.HostName,
			ClientToken: matched.ClientToken,
		}
		ownerID := matched.OwnerID
		// One-time delivery of the minted token.
		delete(s.deviceAuths, matchedCode)
		s.mu.Unlock()
		if profile, ok := s.store.AccountProfile(ownerID); ok {
			resp.Account = &profile
		}
		writeJSON(w, http.StatusOK, resp)
		return
	default:
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, relayproto.DevicePollResponse{Status: "expired"})
	}
}

func (s *Server) handleAccountMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeClient)
	if !ok {
		return
	}
	profile, ok := s.store.AccountProfile(tok.OwnerID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "account not found"})
		return
	}
	writeJSON(w, http.StatusOK, profile)
}

func (s *Server) handleAccountSSHKeys(w http.ResponseWriter, r *http.Request) {
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeClient)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, relayproto.AuthorizedKeysPayload{Keys: s.store.ListSSHKeys(tok.OwnerID)})
	case http.MethodPost:
		if !s.limiter.Allow("acctmut:"+tok.OwnerID, 60, 5*time.Minute) {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many requests; try again later"})
			return
		}
		var req struct {
			Label     string `json:"label"`
			PublicKey string `json:"public_key"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}
		rec, err := s.store.AddSSHKey(tok.OwnerID, req.Label, req.PublicKey)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		s.pushAuthorizedKeysToOwner(tok.OwnerID)
		writeJSON(w, http.StatusCreated, relayproto.SSHKeySummary{
			ID:          rec.ID,
			Label:       rec.Label,
			PublicKey:   rec.PublicKey,
			Fingerprint: rec.Fingerprint,
			CreatedAt:   rec.CreatedAt,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAccountSSHKeyByID(w http.ResponseWriter, r *http.Request) {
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
	keyID := strings.TrimPrefix(r.URL.Path, "/v1/account/ssh-keys/")
	keyID = strings.TrimSpace(keyID)
	if keyID == "" || strings.Contains(keyID, "/") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid key id"})
		return
	}
	if err := s.store.DeleteSSHKey(tok.OwnerID, keyID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	s.pushAuthorizedKeysToOwner(tok.OwnerID)
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleHostAuthorizedKeys(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeHost)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, relayproto.AuthorizedKeysPayload{Keys: s.store.ListSSHKeys(tok.OwnerID)})
}

func (s *Server) handleHostByID(w http.ResponseWriter, r *http.Request) {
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
	hostID := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/v1/hosts/"))
	if hostID == "" || strings.Contains(hostID, "/") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid host id"})
		return
	}
	if err := s.store.DeleteHost(tok.OwnerID, hostID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	s.mu.Lock()
	hs := s.hosts[hostID]
	delete(s.hosts, hostID)
	s.mu.Unlock()
	if hs != nil {
		hs.closeAll()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// Optional OAuth2 hooks (Google & GitHub) — enabled automatically when configured via env/flags.
func (s *Server) handleOAuthStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.limiter.Allow("oauth:"+s.requestIP(r), 30, 5*time.Minute) {
		http.Error(w, "too many sign-in attempts; try again later", http.StatusTooManyRequests)
		return
	}
	provider := strings.TrimPrefix(r.URL.Path, "/v1/auth/oauth/")
	provider = strings.TrimSuffix(provider, "/start")
	clientState := r.URL.Query().Get("client_state")
	if clientState != "" && !validClientState(clientState) {
		http.Error(w, "invalid client_state parameter", http.StatusBadRequest)
		return
	}
	var authURL string
	redirectURI := s.publicBaseURL(r) + "/v1/auth/oauth/" + provider + "/callback"
	state, err := randomHex(20)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	bindNonce, err := randomHex(24)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	pkceVerifier, pkceChallenge, err := generatePKCE()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	switch provider {
	case "google":
		if !s.cfg.Auth.Google.Enabled() {
			http.Error(w, "Google OAuth is not configured on this server", http.StatusNotImplemented)
			return
		}
		q := url.Values{
			"client_id":             {s.cfg.Auth.Google.ClientID},
			"redirect_uri":          {redirectURI},
			"response_type":         {"code"},
			"scope":                 {"openid email profile"},
			"state":                 {state},
			"code_challenge":        {pkceChallenge},
			"code_challenge_method": {"S256"},
		}
		authURL = "https://accounts.google.com/o/oauth2/v2/auth?" + q.Encode()
	case "github":
		if !s.cfg.Auth.GitHub.Enabled() {
			http.Error(w, "GitHub OAuth is not configured on this server", http.StatusNotImplemented)
			return
		}
		q := url.Values{
			"client_id":             {s.cfg.Auth.GitHub.ClientID},
			"redirect_uri":          {redirectURI},
			"scope":                 {"read:user user:email"},
			"state":                 {state},
			"code_challenge":        {pkceChallenge},
			"code_challenge_method": {"S256"},
		}
		authURL = "https://github.com/login/oauth/authorize?" + q.Encode()
	default:
		http.NotFound(w, r)
		return
	}
	next := sanitizeNextPath(r.URL.Query().Get("next"))
	mobile := r.URL.Query().Get("mobile") == "1"
	s.mu.Lock()
	now := time.Now()
	for k, v := range s.oauthStates {
		if now.After(v.ExpiresAt) {
			delete(s.oauthStates, k)
		}
	}
	if len(s.oauthStates) >= maxOAuthStateEntries {
		s.mu.Unlock()
		http.Error(w, "too many pending sign-in flows; try again shortly", http.StatusServiceUnavailable)
		return
	}
	s.oauthStates[state] = oauthStateEntry{
		Provider:     provider,
		Mobile:       mobile,
		NextPath:     next,
		CookieHash:   hashOAuthBind(bindNonce),
		PKCEVerifier: pkceVerifier,
		ClientState:  clientState,
		ExpiresAt:    now.Add(10 * time.Minute),
	}
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     oauthBindCookieName,
		Value:    bindNonce,
		Path:     "/v1/auth/oauth/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.HasPrefix(s.publicBaseURL(r), "https://"),
		MaxAge:   600,
	})
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (s *Server) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.Allow("oauthcb:"+s.requestIP(r), 30, 5*time.Minute) {
		http.Error(w, "too many sign-in attempts; try again later", http.StatusTooManyRequests)
		return
	}
	provider := strings.TrimPrefix(r.URL.Path, "/v1/auth/oauth/")
	provider = strings.TrimSuffix(provider, "/callback")
	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	bindCookie, bindErr := r.Cookie(oauthBindCookieName)
	http.SetCookie(w, &http.Cookie{
		Name:     oauthBindCookieName,
		Value:    "",
		Path:     "/v1/auth/oauth/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.HasPrefix(s.publicBaseURL(r), "https://"),
		MaxAge:   -1,
	})
	s.mu.Lock()
	entry, ok := s.oauthStates[state]
	delete(s.oauthStates, state)
	s.mu.Unlock()
	if !ok || entry.Provider != provider || time.Now().After(entry.ExpiresAt) || code == "" {
		http.Error(w, "OAuth sign-in state expired or invalid. Please try again.", http.StatusBadRequest)
		return
	}
	if bindErr != nil || bindCookie == nil || bindCookie.Value == "" || entry.CookieHash == "" ||
		subtle.ConstantTimeCompare([]byte(hashOAuthBind(bindCookie.Value)), []byte(entry.CookieHash)) != 1 {
		http.Error(w, "OAuth sign-in session binding mismatch. Please try again.", http.StatusBadRequest)
		return
	}
	redirectURI := s.publicBaseURL(r) + "/v1/auth/oauth/" + provider + "/callback"
	var subject, email, name string
	var err error
	switch provider {
	case "google":
		subject, email, name, err = exchangeGoogleOAuth(r, s.cfg.Auth.Google, code, redirectURI, entry.PKCEVerifier)
	case "github":
		subject, email, name, err = exchangeGitHubOAuth(r, s.cfg.Auth.GitHub, code, redirectURI, entry.PKCEVerifier)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "OAuth verification failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	normalizedEmail, normErr := normalizeEmail(email)
	if s.cfg.Auth.RequireVerifiedOAuthEmail && (normErr != nil || normalizedEmail == "") && !s.store.HasOAuthIdentity(provider, subject) {
		http.Error(w, "a verified email address on your OAuth account is required on this server", http.StatusForbidden)
		return
	}
	owner, err := s.store.FindOrCreateOAuthOwner(provider, subject, email, name, s.cfg.Auth.AllowRegistration)
	if err != nil {
		if errors.Is(err, ErrOwnerLimitReached) {
			http.Error(w, "this relay has reached its account capacity; self-host modex-cloud to continue", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if entry.Mobile {
		ticket, err := randomHex(24)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		now := time.Now()
		s.mu.Lock()
		for k, v := range s.oauthTickets {
			if now.After(v.ExpiresAt) {
				delete(s.oauthTickets, k)
			}
		}
		if len(s.oauthTickets) >= maxOAuthTicketEntries {
			s.mu.Unlock()
			http.Error(w, "too many pending sign-in tickets; try again shortly", http.StatusServiceUnavailable)
			return
		}
		s.oauthTickets[ticket] = oauthTicketEntry{OwnerID: owner.ID, ExpiresAt: now.Add(2 * time.Minute)}
		s.mu.Unlock()
		destURL := "modex://auth/callback?ticket=" + url.QueryEscape(ticket)
		if entry.ClientState != "" {
			destURL += "&client_state=" + url.QueryEscape(entry.ClientState)
		}
		http.Redirect(w, r, destURL, http.StatusFound)
		return
	}
	rawSess, _, err := s.store.CreateWebSession(owner.ID, 7*24*time.Hour)
	if err != nil {
		http.Error(w, "could not create web session", http.StatusInternalServerError)
		return
	}
	s.setSessionCookie(w, r, rawSess)
	dest := entry.NextPath
	if dest == "" {
		dest = "/account"
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

func (s *Server) handleOAuthExchange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.limiter.Allow("oauthex:"+s.requestIP(r), 30, 5*time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many requests; try again later"})
		return
	}
	var req struct {
		Ticket      string `json:"ticket"`
		DeviceLabel string `json:"device_label"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024)).Decode(&req); err != nil || strings.TrimSpace(req.Ticket) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ticket is required"})
		return
	}
	s.mu.Lock()
	tk, ok := s.oauthTickets[req.Ticket]
	delete(s.oauthTickets, req.Ticket)
	s.mu.Unlock()
	if !ok || time.Now().After(tk.ExpiresAt) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "OAuth sign-in ticket expired"})
		return
	}
	label := strings.TrimSpace(req.DeviceLabel)
	if label == "" {
		label = "android"
	}
	token, _, err := s.store.CreateToken(relayproto.ScopeClient, tk.OwnerID, "", label)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create token"})
		return
	}
	profile, _ := s.store.AccountProfile(tk.OwnerID)
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "account": profile})
}

func exchangeGoogleOAuth(r *http.Request, cfg OAuthProviderConfig, code, redirectURI, pkceVerifier string) (string, string, string, error) {
	hc := &http.Client{Timeout: 10 * time.Second}
	form := url.Values{
		"code":          {code},
		"client_id":     {cfg.ClientID},
		"client_secret": {cfg.ClientSecret},
		"redirect_uri":  {redirectURI},
		"grant_type":    {"authorization_code"},
	}
	if pkceVerifier != "" {
		form.Set("code_verifier", pkceVerifier)
	}
	treq, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, "https://oauth2.googleapis.com/token", strings.NewReader(form.Encode()))
	treq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(treq)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("token exchange HTTP %d", resp.StatusCode)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&tok); err != nil || tok.AccessToken == "" {
		return "", "", "", errors.New("missing access_token")
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, "https://www.googleapis.com/oauth2/v3/userinfo", nil)
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	uresp, err := hc.Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer uresp.Body.Close()
	if uresp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("userinfo HTTP %d", uresp.StatusCode)
	}
	var info struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(uresp.Body, 64*1024)).Decode(&info); err != nil || info.Sub == "" {
		return "", "", "", errors.New("invalid userinfo response")
	}
	email := ""
	if info.EmailVerified {
		email = info.Email
	}
	return info.Sub, email, info.Name, nil
}

func exchangeGitHubOAuth(r *http.Request, cfg OAuthProviderConfig, code, redirectURI, pkceVerifier string) (string, string, string, error) {
	hc := &http.Client{Timeout: 10 * time.Second}
	form := url.Values{
		"code":          {code},
		"client_id":     {cfg.ClientID},
		"client_secret": {cfg.ClientSecret},
		"redirect_uri":  {redirectURI},
	}
	if pkceVerifier != "" {
		form.Set("code_verifier", pkceVerifier)
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, githubOAuthTokenURL, strings.NewReader(form.Encode()))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("token exchange HTTP %d", resp.StatusCode)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&tok); err != nil || tok.AccessToken == "" {
		return "", "", "", errors.New("missing access_token")
	}
	ureq, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, githubUserURL, nil)
	ureq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	ureq.Header.Set("Accept", "application/vnd.github+json")
	ureq.Header.Set("User-Agent", "modex-cloud")
	uresp, err := hc.Do(ureq)
	if err != nil {
		return "", "", "", err
	}
	defer uresp.Body.Close()
	if uresp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("github user HTTP %d", uresp.StatusCode)
	}
	var info struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(uresp.Body, 64*1024)).Decode(&info); err != nil || info.ID == 0 {
		return "", "", "", errors.New("invalid github user response")
	}
	name := strings.TrimSpace(info.Name)
	if name == "" {
		name = strings.TrimSpace(info.Login)
	}
	// Resolve only verified emails from /user/emails (never trust unverified profile emails for account linking).
	verifiedEmail := ""
	ereq, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, githubUserEmailsURL, nil)
	ereq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	ereq.Header.Set("Accept", "application/vnd.github+json")
	ereq.Header.Set("User-Agent", "modex-cloud")
	if eresp, err := hc.Do(ereq); err == nil {
		defer eresp.Body.Close()
		if eresp.StatusCode == http.StatusOK {
			var emails []struct {
				Email    string `json:"email"`
				Primary  bool   `json:"primary"`
				Verified bool   `json:"verified"`
			}
			if json.NewDecoder(io.LimitReader(eresp.Body, 64*1024)).Decode(&emails) == nil {
				for _, e := range emails {
					if e.Verified && e.Primary && strings.TrimSpace(e.Email) != "" {
						verifiedEmail = strings.TrimSpace(e.Email)
						break
					}
				}
				if verifiedEmail == "" {
					for _, e := range emails {
						if e.Verified && strings.TrimSpace(e.Email) != "" {
							verifiedEmail = strings.TrimSpace(e.Email)
							break
						}
					}
				}
			}
		}
	}
	return fmt.Sprintf("%d", info.ID), verifiedEmail, name, nil
}
