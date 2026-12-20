package webui

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/relayproto"
	"github.com/warmdev/modex/internal/remotehub"
)

type pendingCloudLoginState struct {
	gen             uint64
	status          string // "idle" | "pending" | "approved" | "denied" | "expired" | "error" | "cancelled"
	serverURL       string
	tlsPin          string
	deviceLabel     string
	userCode        string
	verificationURL string
	expiresIn       int
	browserOpened   bool
	errorMsg        string
	cloudStatus     *remotehub.PublicCloudStatus
	cancel          context.CancelFunc
}

type pendingHostLinkState struct {
	gen             uint64
	status          string // "idle" | "pending" | "approved" | "denied" | "expired" | "error" | "cancelled"
	serverURL       string
	autoApproved    bool
	userCode        string
	verificationURL string
	expiresIn       int
	browserOpened   bool
	errorMsg        string
	warnings        []string
	localRelay      remotehub.LocalRelayLinkInfo
	cancel          context.CancelFunc
}

func (s *Server) cancelPendingCloudOps() {
	s.cloudOpMu.Lock()
	var loginCancel, linkCancel context.CancelFunc
	if s.pendingCloudLogin != nil && s.pendingCloudLogin.cancel != nil {
		loginCancel = s.pendingCloudLogin.cancel
		s.pendingCloudLogin.cancel = nil
	}
	if s.pendingHostLink != nil && s.pendingHostLink.cancel != nil {
		linkCancel = s.pendingHostLink.cancel
		s.pendingHostLink.cancel = nil
	}
	s.cloudOpMu.Unlock()
	if loginCancel != nil {
		loginCancel()
	}
	if linkCancel != nil {
		linkCancel()
	}
}

func (s *Server) switchToLocalIfActiveMissing() string {
	s.hostOpMu.Lock()
	defer s.hostOpMu.Unlock()
	activeID, _, _ := s.activeHostSnapshot()
	if activeID != "" && activeID != remotehub.LocalProfileID {
		if _, err := s.hostStore.Get(activeID); errors.Is(err, remotehub.ErrHostNotFound) {
			_, _, _, _ = s.switchHostLocked(remotehub.LocalProfileID)
			return remotehub.LocalProfileID
		}
	}
	return activeID
}

func (s *Server) handleCloudStatus(w http.ResponseWriter, r *http.Request) {
	refresh := r.URL.Query().Get("refresh") != "0"
	providersURL := strings.TrimSpace(r.URL.Query().Get("server_url"))
	providersPin := strings.TrimSpace(r.URL.Query().Get("tls_pin"))
	if providersURL != "" && !remotehub.ValidRelayControlURL(providersURL) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Cloud Relay URL"})
		return
	}
	if providersPin != "" && !remotehub.ValidFingerprint(providersPin) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Relay TLS pin"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	status := s.cloudStore.Status(ctx, s.hostStore, refresh, providersURL, providersPin)
	if status.SessionExpired {
		s.switchToLocalIfActiveMissing()
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleCloudProviders(w http.ResponseWriter, r *http.Request) {
	serverURL := strings.TrimSpace(r.URL.Query().Get("server_url"))
	if serverURL == "" {
		serverURL = remotehub.DefaultCloudURL
	}
	tlsPin := strings.TrimSpace(r.URL.Query().Get("tls_pin"))
	if !remotehub.ValidRelayControlURL(serverURL) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Cloud Relay URL"})
		return
	}
	if tlsPin != "" && !remotehub.ValidFingerprint(tlsPin) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Relay TLS pin"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	prov, err := remotehub.FetchAuthProviders(ctx, serverURL, tlsPin)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, prov)
}

func (s *Server) loginStatusResponseLocked(st *pendingCloudLoginState) map[string]any {
	if st == nil {
		return map[string]any{"status": "idle"}
	}
	resp := map[string]any{
		"status":           st.status,
		"server_url":       st.serverURL,
		"user_code":        st.userCode,
		"verification_url": st.verificationURL,
		"expires_in":       st.expiresIn,
		"browser_opened":   st.browserOpened,
	}
	if st.errorMsg != "" {
		resp["error"] = st.errorMsg
	}
	if st.cloudStatus != nil {
		resp["cloud"] = st.cloudStatus
	}
	return resp
}

func (s *Server) handleCloudLoginStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ServerURL   string `json:"server_url"`
		TLSPin      string `json:"tls_pin"`
		DeviceLabel string `json:"device_label"`
		OpenBrowser *bool  `json:"open_browser"`
	}
	if r.ContentLength > 0 {
		if err := decodeBoundedJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request payload"})
			return
		}
	}
	serverURL := strings.TrimSpace(body.ServerURL)
	if serverURL == "" {
		serverURL = remotehub.DefaultCloudURL
	}
	tlsPin := strings.TrimSpace(body.TLSPin)
	if !remotehub.ValidRelayControlURL(serverURL) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Cloud Relay URL"})
		return
	}
	if tlsPin != "" && !remotehub.ValidFingerprint(tlsPin) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Relay TLS pin"})
		return
	}
	label := strings.TrimSpace(body.DeviceLabel)
	if label == "" {
		prefix := "Modex Desktop"
		if s.clientKind == "web" {
			prefix = "Modex Web"
		}
		label = remotehub.DefaultDeviceLabel(prefix)
	}

	// Reserve generation and cancel any prior login before calling the relay or opening a browser.
	s.cloudOpMu.Lock()
	var prevCancel context.CancelFunc
	if s.pendingCloudLogin != nil && s.pendingCloudLogin.cancel != nil {
		prevCancel = s.pendingCloudLogin.cancel
	}
	s.cloudLoginGen++
	gen := s.cloudLoginGen
	s.pendingCloudLogin = &pendingCloudLoginState{
		gen:         gen,
		status:      "pending",
		serverURL:   remotehub.NormalizeControlHTTPBase(serverURL),
		tlsPin:      tlsPin,
		deviceLabel: label,
	}
	s.cloudOpMu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	started, err := remotehub.StartClientDeviceLogin(ctx, serverURL, tlsPin, label)
	if err != nil {
		s.cloudOpMu.Lock()
		if s.cloudLoginGen == gen && s.pendingCloudLogin != nil {
			s.pendingCloudLogin.status = "error"
			s.pendingCloudLogin.errorMsg = err.Error()
		}
		s.cloudOpMu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	// Abort if superseded or cancelled while /v1/auth/device/start was in flight.
	s.cloudOpMu.Lock()
	if s.cloudLoginGen != gen {
		s.cloudOpMu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Sign-in request was cancelled."})
		return
	}
	s.cloudOpMu.Unlock()

	shouldOpen := body.OpenBrowser == nil || *body.OpenBrowser
	browserOpened := false
	if shouldOpen && s.openBrowser != nil {
		if err := s.openBrowser(started.VerificationURL); err == nil {
			browserOpened = true
		}
	}

	ttl := time.Duration(started.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	interval := s.cloudPollInterval
	if interval <= 0 {
		if started.Interval > 0 {
			interval = time.Duration(started.Interval) * time.Second
		} else {
			interval = 2 * time.Second
		}
	}

	pollCtx, pollCancel := context.WithTimeout(s.ctx, ttl)

	s.cloudOpMu.Lock()
	if s.cloudLoginGen != gen {
		s.cloudOpMu.Unlock()
		pollCancel()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Sign-in request was cancelled."})
		return
	}
	st := &pendingCloudLoginState{
		gen:             gen,
		status:          "pending",
		serverURL:       remotehub.NormalizeControlHTTPBase(serverURL),
		tlsPin:          tlsPin,
		deviceLabel:     label,
		userCode:        started.UserCode,
		verificationURL: started.VerificationURL,
		expiresIn:       started.ExpiresIn,
		browserOpened:   browserOpened,
		cancel:          pollCancel,
	}
	s.pendingCloudLogin = st
	resp := s.loginStatusResponseLocked(st)
	s.cloudOpMu.Unlock()

	s.wg.Add(1)
	go s.runCloudLoginPoll(pollCtx, gen, st.serverURL, tlsPin, label, started.DeviceCode, interval)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) runCloudLoginPoll(
	ctx context.Context,
	gen uint64,
	serverURL, tlsPin, label, deviceCode string,
	interval time.Duration,
) {
	defer s.wg.Done()
	update := func(fn func(st *pendingCloudLoginState)) {
		s.cloudOpMu.Lock()
		defer s.cloudOpMu.Unlock()
		if s.cloudLoginGen != gen || s.pendingCloudLogin == nil {
			return
		}
		fn(s.pendingCloudLogin)
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			update(func(st *pendingCloudLoginState) {
				if st.status == "pending" {
					if errors.Is(ctx.Err(), context.DeadlineExceeded) {
						st.status = "expired"
						st.errorMsg = "Sign-in code expired. Try again."
					} else {
						st.status = "cancelled"
					}
					st.cancel = nil
				}
			})
			return
		case <-ticker.C:
			pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
			polled, err := remotehub.PollClientDeviceLogin(pctx, serverURL, tlsPin, deviceCode)
			pcancel()
			if err != nil {
				if ctx.Err() != nil {
					continue
				}
				if remotehub.IsPermanentPollError(err) {
					update(func(st *pendingCloudLoginState) {
						st.status = "error"
						st.errorMsg = err.Error()
						st.cancel = nil
					})
					return
				}
				continue
			}
			switch polled.Status {
			case "pending":
				continue
			case "denied":
				update(func(st *pendingCloudLoginState) {
					st.status = "denied"
					st.errorMsg = "Sign-in request was denied in the browser."
					st.cancel = nil
				})
				return
			case "expired":
				update(func(st *pendingCloudLoginState) {
					st.status = "expired"
					st.errorMsg = "Sign-in code expired. Try again."
					st.cancel = nil
				})
				return
			case "approved":
				if strings.TrimSpace(polled.ClientToken) == "" {
					update(func(st *pendingCloudLoginState) {
						st.status = "error"
						st.errorMsg = "Relay did not return a client session token."
						st.cancel = nil
					})
					return
				}
				cleanupToken := func() {
					cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cleanCancel()
					_ = remotehub.LogoutToken(cleanCtx, serverURL, tlsPin, polled.ClientToken)
				}
				s.cloudOpMu.Lock()
				stale := s.cloudLoginGen != gen
				s.cloudOpMu.Unlock()
				if stale {
					cleanupToken()
					return
				}
				cctx, ccancel := context.WithTimeout(ctx, 15*time.Second)
				status, cErr := s.cloudStore.CompleteSignIn(cctx, serverURL, tlsPin, polled.ClientToken, polled.Account, label, s.hostStore)
				ccancel()
				if cErr != nil {
					cleanupToken()
					update(func(st *pendingCloudLoginState) {
						st.status = "error"
						st.errorMsg = cErr.Error()
						st.cancel = nil
					})
					return
				}
				s.switchToLocalIfActiveMissing()
				update(func(st *pendingCloudLoginState) {
					st.status = "approved"
					st.cloudStatus = &status
					st.cancel = nil
				})
				return
			}
		}
	}
}

func (s *Server) handleCloudLoginStatus(w http.ResponseWriter, _ *http.Request) {
	s.cloudOpMu.Lock()
	resp := s.loginStatusResponseLocked(s.pendingCloudLogin)
	s.cloudOpMu.Unlock()
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCloudLoginCancel(w http.ResponseWriter, _ *http.Request) {
	s.cloudOpMu.Lock()
	var cancel context.CancelFunc
	s.cloudLoginGen++
	if s.pendingCloudLogin != nil {
		cancel = s.pendingCloudLogin.cancel
		s.pendingCloudLogin.cancel = nil
		s.pendingCloudLogin.status = "cancelled"
	}
	s.cloudOpMu.Unlock()
	if cancel != nil {
		cancel()
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "cancelled"})
}

func (s *Server) handleCloudLoginPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ServerURL   string `json:"server_url"`
		TLSPin      string `json:"tls_pin"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		DeviceLabel string `json:"device_label"`
	}
	if err := decodeBoundedJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request payload"})
		return
	}
	serverURL := strings.TrimSpace(body.ServerURL)
	if serverURL == "" {
		serverURL = remotehub.DefaultCloudURL
	}
	tlsPin := strings.TrimSpace(body.TLSPin)
	if !remotehub.ValidRelayControlURL(serverURL) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Cloud Relay URL"})
		return
	}
	if tlsPin != "" && !remotehub.ValidFingerprint(tlsPin) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Relay TLS pin"})
		return
	}
	if strings.TrimSpace(body.Email) == "" || body.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Email and password are required."})
		return
	}
	label := strings.TrimSpace(body.DeviceLabel)
	if label == "" {
		prefix := "Modex Desktop"
		if s.clientKind == "web" {
			prefix = "Modex Web"
		}
		label = remotehub.DefaultDeviceLabel(prefix)
	}

	// Cancel any pending browser login flow before signing in with password.
	s.cloudOpMu.Lock()
	var prevCancel context.CancelFunc
	s.cloudLoginGen++
	gen := s.cloudLoginGen
	if s.pendingCloudLogin != nil {
		prevCancel = s.pendingCloudLogin.cancel
		s.pendingCloudLogin.cancel = nil
		s.pendingCloudLogin = nil
	}
	s.cloudOpMu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	token, account, err := remotehub.LoginWithPassword(ctx, serverURL, tlsPin, body.Email, body.Password, label)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.cloudOpMu.Lock()
	stale := s.cloudLoginGen != gen
	s.cloudOpMu.Unlock()
	if stale {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		_ = remotehub.LogoutToken(cleanCtx, serverURL, tlsPin, token)
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Sign-in was superseded by another action."})
		return
	}
	status, err := s.cloudStore.CompleteSignIn(ctx, serverURL, tlsPin, token, &account, label, s.hostStore)
	if err != nil {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		_ = remotehub.LogoutToken(cleanCtx, serverURL, tlsPin, token)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.switchToLocalIfActiveMissing()
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleCloudLogout(w http.ResponseWriter, r *http.Request) {
	s.cloudOpMu.Lock()
	var prevCancel context.CancelFunc
	s.cloudLoginGen++
	if s.pendingCloudLogin != nil {
		prevCancel = s.pendingCloudLogin.cancel
		s.pendingCloudLogin.cancel = nil
		s.pendingCloudLogin = nil
	}
	s.cloudOpMu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	removed, err := s.cloudStore.SignOut(ctx, s.hostStore)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	activeID, _, _ := s.activeHostSnapshot()
	for _, id := range removed {
		if id == activeID {
			_, _, _, _ = s.switchHost(remotehub.LocalProfileID)
			activeID = remotehub.LocalProfileID
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"active_host_id": activeID,
	})
}

func (s *Server) lookupCloudHostForAction(ctx context.Context, hostID string) (remotehub.RelayHostInfo, int, error) {
	cleanID := strings.TrimSpace(hostID)
	if cleanID == "" || strings.Contains(cleanID, "/") {
		return remotehub.RelayHostInfo{}, http.StatusBadRequest, errors.New("invalid Cloud host id")
	}
	status := s.cloudStore.Status(ctx, s.hostStore, true, "", "")
	if status.SessionExpired {
		s.switchToLocalIfActiveMissing()
		return remotehub.RelayHostInfo{}, http.StatusUnauthorized, remotehub.ErrCloudUnauthorized
	}
	if !status.SignedIn {
		return remotehub.RelayHostInfo{}, http.StatusUnauthorized, errors.New("Sign in to Modex Cloud first.")
	}
	if status.HostsError != "" && len(status.Hosts) == 0 {
		return remotehub.RelayHostInfo{}, http.StatusBadGateway, errors.New(status.HostsError)
	}
	for _, h := range status.Hosts {
		if h.HostID == cleanID {
			return h, http.StatusOK, nil
		}
	}
	return remotehub.RelayHostInfo{}, http.StatusNotFound, errors.New("Cloud host not found")
}

func (s *Server) handleCloudConnectHost(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("hostId"))
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	target, code, err := s.lookupCloudHostForAction(ctx, hostID)
	if err != nil {
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	prof, err := s.cloudStore.PrepareHostProfile(s.hostStore, target)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	resolvedID, name, tr, err := s.switchHost(prof.ID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"host_id":        resolvedID,
		"host_name":      name,
		"host_transport": tr,
		"profile":        prof.ToPublic(),
	})
}

func (s *Server) handleCloudTestHost(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("hostId"))
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	target, code, err := s.lookupCloudHostForAction(ctx, hostID)
	if err != nil {
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	prof, err := s.cloudStore.PrepareHostProfile(s.hostStore, target)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	res := s.remoteTester(ctx, prof)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCloudUnlinkHost(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("hostId"))
	if hostID == "" || strings.Contains(hostID, "/") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Cloud host id"})
		return
	}
	sess, err := s.cloudStore.Load()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if sess == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Sign in to Modex Cloud first."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	if err := remotehub.UnlinkCloudHost(ctx, sess.ServerURL, sess.TLSPin, sess.ClientToken, hostID); err != nil {
		if errors.Is(err, remotehub.ErrCloudUnauthorized) {
			_, _ = s.cloudStore.SignOut(ctx, s.hostStore)
			s.switchToLocalIfActiveMissing()
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	profileID := remotehub.CloudProfileID(hostID)
	s.hostOpMu.Lock()
	activeID, _, _ := s.activeHostSnapshot()
	if delErr := s.hostStore.Delete(profileID); delErr == nil && activeID == profileID {
		_, _, _, _ = s.switchHostLocked(remotehub.LocalProfileID)
		activeID = remotehub.LocalProfileID
	}
	s.hostOpMu.Unlock()

	status := s.cloudStore.Status(ctx, s.hostStore, true, "", "")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"active_host_id": activeID,
		"hosts":          status.Hosts,
	})
}

func (s *Server) hostLinkStatusResponseLocked(st *pendingHostLinkState) map[string]any {
	if st == nil {
		return map[string]any{
			"status":      "idle",
			"local_relay": s.cloudStore.InspectLocalRelay(),
		}
	}
	resp := map[string]any{
		"status":           st.status,
		"server_url":       st.serverURL,
		"auto_approved":    st.autoApproved,
		"user_code":        st.userCode,
		"verification_url": st.verificationURL,
		"expires_in":       st.expiresIn,
		"browser_opened":   st.browserOpened,
		"local_relay":      st.localRelay,
	}
	if len(st.warnings) > 0 {
		resp["warnings"] = st.warnings
	}
	if st.errorMsg != "" {
		resp["error"] = st.errorMsg
	}
	return resp
}

func (s *Server) handleCloudHostLinkStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ServerURL   string `json:"server_url"`
		TLSPin      string `json:"tls_pin"`
		HostName    string `json:"host_name"`
		OpenBrowser *bool  `json:"open_browser"`
	}
	if r.ContentLength > 0 {
		if err := decodeBoundedJSON(r, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request payload"})
			return
		}
	}
	sess, _ := s.cloudStore.Load()
	serverURL := strings.TrimSpace(body.ServerURL)
	if serverURL == "" {
		if sess != nil && sess.ServerURL != "" {
			serverURL = sess.ServerURL
		} else {
			serverURL = remotehub.DefaultCloudURL
		}
	}
	tlsPin := strings.TrimSpace(body.TLSPin)
	if tlsPin != "" && sess != nil && strings.EqualFold(remotehub.NormalizeControlHTTPBase(serverURL), sess.ServerURL) && sess.TLSPin != "" && tlsPin != sess.TLSPin {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Relay TLS pin does not match the signed-in Cloud session."})
		return
	}
	if tlsPin == "" && sess != nil && strings.EqualFold(remotehub.NormalizeControlHTTPBase(serverURL), sess.ServerURL) {
		tlsPin = sess.TLSPin
	}
	if !remotehub.ValidRelayControlURL(serverURL) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Cloud Relay URL"})
		return
	}
	if tlsPin != "" && !remotehub.ValidFingerprint(tlsPin) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Relay TLS pin"})
		return
	}
	normURL := remotehub.NormalizeControlHTTPBase(serverURL)
	hostName := strings.TrimSpace(body.HostName)
	if hostName == "" {
		hostName = strings.TrimSpace(s.hostname)
	}
	relayConfigPath := filepath.Join(s.stateDir, "relay.json")

	// If already signed in to the same Cloud Relay, auto-approve in one click!
	if sess != nil && strings.EqualFold(sess.ServerURL, normURL) && sess.ClientToken != "" && tlsPin == sess.TLSPin {
		lctx, lcancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer lcancel()
		res, err := relayclient.LoginAndConfigure(lctx, relayclient.LoginOptions{
			ControlURL:       normURL,
			TLSPin:           tlsPin,
			HostName:         hostName,
			StateDir:         s.stateDir,
			RelayConfig:      relayConfigPath,
			NoBrowser:        true,
			AutoApproveToken: sess.ClientToken,
			PollInterval:     s.cloudPollInterval,
		})
		if err != nil {
			if errors.Is(err, relayclient.ErrAutoApproveUnauthorized) {
				s.cloudStore.HandleExpiredIfTokenMatches(sess.ClientToken, s.hostStore)
				s.switchToLocalIfActiveMissing()
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": remotehub.ErrCloudUnauthorized.Error()})
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		localRelay := s.cloudStore.InspectLocalRelay()
		s.cloudOpMu.Lock()
		var prevCancel context.CancelFunc
		s.hostLinkGen++
		if s.pendingHostLink != nil {
			prevCancel = s.pendingHostLink.cancel
		}
		s.pendingHostLink = &pendingHostLinkState{
			gen:          s.hostLinkGen,
			status:       "approved",
			serverURL:    normURL,
			autoApproved: true,
			warnings:     res.Warnings,
			localRelay:   localRelay,
		}
		resp := s.hostLinkStatusResponseLocked(s.pendingHostLink)
		s.cloudOpMu.Unlock()
		if prevCancel != nil {
			prevCancel()
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}

	// Not signed in yet: start browser-based host device authorization.
	linkCtx, linkCancel := context.WithTimeout(s.ctx, 10*time.Minute)
	shouldOpen := body.OpenBrowser == nil || *body.OpenBrowser

	s.cloudOpMu.Lock()
	var prevCancel context.CancelFunc
	if s.pendingHostLink != nil {
		prevCancel = s.pendingHostLink.cancel
	}
	s.hostLinkGen++
	gen := s.hostLinkGen
	st := &pendingHostLinkState{
		gen:        gen,
		status:     "pending",
		serverURL:  normURL,
		localRelay: s.cloudStore.InspectLocalRelay(),
		cancel:     linkCancel,
	}
	s.pendingHostLink = st
	s.cloudOpMu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	startedCh := make(chan struct {
		userCode  string
		verifyURL string
		expiresIn int
		opened    bool
	}, 1)
	errCh := make(chan error, 1)

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		sentPrompt := false
		res, err := relayclient.LoginAndConfigure(linkCtx, relayclient.LoginOptions{
			ControlURL:   normURL,
			TLSPin:       tlsPin,
			HostName:     hostName,
			StateDir:     s.stateDir,
			RelayConfig:  relayConfigPath,
			NoBrowser:    true,
			PollInterval: s.cloudPollInterval,
			OnPrompt: func(started relayproto.DeviceStartResponse) {
				opened := false
				if shouldOpen && s.openBrowser != nil {
					if bErr := s.openBrowser(started.VerificationURL); bErr == nil {
						opened = true
					}
				}
				s.cloudOpMu.Lock()
				if s.hostLinkGen == gen && s.pendingHostLink != nil {
					s.pendingHostLink.userCode = started.UserCode
					s.pendingHostLink.verificationURL = started.VerificationURL
					s.pendingHostLink.expiresIn = started.ExpiresIn
					s.pendingHostLink.browserOpened = opened
				}
				s.cloudOpMu.Unlock()
				sentPrompt = true
				startedCh <- struct {
					userCode  string
					verifyURL string
					expiresIn int
					opened    bool
				}{
					userCode:  started.UserCode,
					verifyURL: started.VerificationURL,
					expiresIn: started.ExpiresIn,
					opened:    opened,
				}
			},
		})
		s.cloudOpMu.Lock()
		if s.hostLinkGen == gen && s.pendingHostLink != nil {
			s.pendingHostLink.cancel = nil
			if err != nil {
				if errors.Is(err, context.Canceled) {
					s.pendingHostLink.status = "cancelled"
				} else if errors.Is(err, context.DeadlineExceeded) {
					s.pendingHostLink.status = "expired"
					s.pendingHostLink.errorMsg = "Host link code expired. Try again."
				} else {
					s.pendingHostLink.status = "error"
					s.pendingHostLink.errorMsg = err.Error()
				}
			} else {
				s.pendingHostLink.status = "approved"
				s.pendingHostLink.warnings = res.Warnings
				s.pendingHostLink.localRelay = s.cloudStore.InspectLocalRelay()
			}
		}
		s.cloudOpMu.Unlock()
		if !sentPrompt && err != nil {
			errCh <- err
		}
	}()

	select {
	case <-startedCh:
		s.cloudOpMu.Lock()
		resp := s.hostLinkStatusResponseLocked(s.pendingHostLink)
		s.cloudOpMu.Unlock()
		writeJSON(w, http.StatusOK, resp)
	case err := <-errCh:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case <-r.Context().Done():
		linkCancel()
		writeJSON(w, http.StatusRequestTimeout, map[string]string{"error": "request cancelled"})
	}
}

func (s *Server) handleCloudHostLinkStatus(w http.ResponseWriter, _ *http.Request) {
	s.cloudOpMu.Lock()
	resp := s.hostLinkStatusResponseLocked(s.pendingHostLink)
	s.cloudOpMu.Unlock()
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCloudHostLinkCancel(w http.ResponseWriter, _ *http.Request) {
	s.cloudOpMu.Lock()
	var cancel context.CancelFunc
	s.hostLinkGen++
	if s.pendingHostLink != nil {
		cancel = s.pendingHostLink.cancel
		s.pendingHostLink.cancel = nil
		s.pendingHostLink.status = "cancelled"
	}
	s.cloudOpMu.Unlock()
	if cancel != nil {
		cancel()
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "cancelled"})
}
