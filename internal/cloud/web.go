package cloud

import (
	"crypto/subtle"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/relayproto"
)

const sessionCookieName = "modex_session"

func sanitizeNextPath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\r\n") {
		return ""
	}
	return p
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, raw string) {
	secure := r.TLS != nil || strings.HasPrefix(strings.ToLower(s.publicBaseURL(r)), "https://")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    raw,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((7 * 24 * time.Hour).Seconds()),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	secure := r.TLS != nil || strings.HasPrefix(strings.ToLower(s.publicBaseURL(r)), "https://")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (s *Server) currentWebSession(r *http.Request) (WebSessionRecord, bool) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return WebSessionRecord{}, false
	}
	return s.store.ValidateWebSession(c.Value)
}

func setWebSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
}

func parseFormLimited(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
	return r.ParseForm()
}

func formErrorStatus(err error) int {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

type webPageData struct {
	Title                    string
	Error                    string
	Success                  string
	Next                     string
	Email                    string
	DisplayName              string
	PasswordEnabled          bool
	PasswordRegistrationOpen bool
	RegistrationOpen         bool
	GoogleEnabled            bool
	GitHubEnabled            bool
	CSRF                     string
	UserCode                 string
	IsClientDevice           bool
	PendingHost              *deviceAuthEntry
	Account                  *relayproto.AccountProfile
	Hosts                    []relayproto.HostSummary
	MaxHostsPerOwner         int
	SSHKeys                  []relayproto.SSHKeySummary
}

var webTemplates = template.Must(template.New("base").Parse(`
{{define "head"}}<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}} · Modex Cloud</title>
<style>
:root{--base:#1e1e2e;--mantle:#181825;--crust:#11111b;--surface:#313244;--surface1:#45475a;--text:#cdd6f4;--subtext:#a6adc8;--blue:#89b4fa;--green:#a6e3a1;--red:#f38ba8;--yellow:#f9e2af;}
*{box-sizing:border-box}
body{margin:0;background:var(--base);color:var(--text);font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,Inter,sans-serif;min-height:100vh;display:flex;justify-content:center;padding:24px 16px}
.wrap{width:100%;max-width:460px}
.wrap.wide{max-width:680px}
.brand{display:flex;align-items:center;justify-content:space-between;margin-bottom:20px}
.brand h1{font-size:18px;margin:0;font-weight:600;letter-spacing:-0.01em}
.badge{display:inline-flex;align-items:center;padding:3px 10px;border-radius:999px;font-size:12px;font-weight:600;background:rgba(137,180,250,.15);color:var(--blue)}
.badge.online{background:rgba(166,227,161,.15);color:var(--green)}
.badge.offline{background:var(--surface);color:var(--subtext)}
.card{background:var(--mantle);border:1px solid var(--surface);border-radius:12px;padding:20px;margin-bottom:14px}
h2{font-size:16px;margin:0 0 12px 0;font-weight:600}
p.muted{color:var(--subtext);font-size:13px;line-height:1.5;margin:0 0 14px 0}
label{display:block;font-size:13px;color:var(--subtext);margin-bottom:6px}
input[type=email],input[type=password],input[type=text]{width:100%;padding:11px 12px;border-radius:8px;border:1px solid var(--surface1);background:var(--crust);color:var(--text);font-size:14px;margin-bottom:14px;outline:none}
input:focus{border-color:var(--blue)}
.code-input{text-transform:uppercase;letter-spacing:0.18em;font-family:ui-monospace,SFMono-Regular,Menlo,monospace;text-align:center;font-size:18px;font-weight:600}
button,.btn{display:inline-flex;align-items:center;justify-content:center;gap:8px;width:100%;min-height:44px;padding:10px 16px;border-radius:10px;border:none;font-size:14px;font-weight:600;cursor:pointer;text-decoration:none;background:var(--blue);color:var(--crust)}
.btn.secondary,button.secondary{background:var(--surface);color:var(--text)}
.btn.danger,button.danger{background:transparent;border:1px solid rgba(243,139,168,.4);color:var(--red)}
.btn.sm,button.sm{width:auto;min-height:34px;padding:6px 12px;font-size:12px;border-radius:8px}
.row{display:flex;align-items:center;justify-content:space-between;gap:12px}
.stack{display:flex;flex-direction:column;gap:10px}
.alert{padding:11px 13px;border-radius:8px;font-size:13px;margin-bottom:14px;background:rgba(243,139,168,.12);border:1px solid rgba(243,139,168,.35);color:var(--red)}
.alert.ok{background:rgba(166,227,161,.12);border-color:rgba(166,227,161,.35);color:var(--green)}
.item{padding:12px 0;border-top:1px solid var(--surface)}
.item:first-of-type{border-top:none;padding-top:4px}
.mono{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px;color:var(--subtext);word-break:break-all}
.footer{text-align:center;font-size:13px;color:var(--subtext);margin-top:12px}
a{color:var(--blue);text-decoration:none}
.divider{display:flex;align-items:center;gap:10px;color:var(--subtext);font-size:12px;margin:14px 0}
.divider::before,.divider::after{content:"";flex:1;height:1px;background:var(--surface)}
</style>
</head>
<body>
{{end}}

{{define "login"}}
{{template "head" .}}
<div class="wrap">
  <div class="brand"><h1>Modex Cloud</h1><span class="badge">Sign in</span></div>
  <div class="card">
    <h2>Sign in to your account</h2>
    <p class="muted">Connect your computers and Android app with zero-knowledge end-to-end SSH.</p>
    {{if .Error}}<div class="alert">{{.Error}}</div>{{end}}
    {{if .Success}}<div class="alert ok">{{.Success}}</div>{{end}}
    {{if .PasswordEnabled}}
      <form method="post" action="/login">
        <input type="hidden" name="next" value="{{.Next}}">
        <label for="email">Email</label>
        <input id="email" name="email" type="email" value="{{.Email}}" autocomplete="email" required autofocus>
        <label for="password">Password</label>
        <input id="password" name="password" type="password" autocomplete="current-password" required>
        <button type="submit">Sign in</button>
      </form>
      {{if or .GoogleEnabled .GitHubEnabled}}
        <div class="divider">or continue with</div>
        {{if and (not .PasswordRegistrationOpen) .RegistrationOpen}}
          <p class="muted" style="margin-bottom:10px">New accounts can sign in directly with GitHub or Google.</p>
        {{end}}
        <div class="stack">
          {{if .GoogleEnabled}}<a class="btn secondary" href="/v1/auth/oauth/google/start?next={{.Next}}">Continue with Google</a>{{end}}
          {{if .GitHubEnabled}}<a class="btn secondary" href="/v1/auth/oauth/github/start?next={{.Next}}">Continue with GitHub</a>{{end}}
        </div>
      {{end}}
    {{else}}
      {{if or .GoogleEnabled .GitHubEnabled}}
        <div class="stack">
          {{if .GitHubEnabled}}<a class="btn" href="/v1/auth/oauth/github/start?next={{.Next}}">Continue with GitHub</a>{{end}}
          {{if .GoogleEnabled}}<a class="btn{{if .GitHubEnabled}} secondary{{end}}" href="/v1/auth/oauth/google/start?next={{.Next}}">Continue with Google</a>{{end}}
        </div>
      {{else}}
        <p class="muted" style="margin-bottom:0">No sign-in methods are configured on this server.</p>
      {{end}}
    {{end}}
  </div>
  {{if .PasswordRegistrationOpen}}
    <div class="footer">New to Modex Cloud? <a href="/register{{if .Next}}?next={{.Next}}{{end}}">Create an account</a></div>
  {{end}}
  <div class="footer">Zero-Trust BYO Host · End-to-end encrypted SSH · Self-host anytime</div>
</div>
</body></html>
{{end}}

{{define "register"}}
{{template "head" .}}
<div class="wrap">
  <div class="brand"><h1>Modex Cloud</h1><span class="badge">Create account</span></div>
  <div class="card">
    <h2>Create your Modex account</h2>
    <p class="muted">Link your computers via <code>modex-host --login</code> and sign in on Android.</p>
    {{if .Error}}<div class="alert">{{.Error}}</div>{{end}}
    <form method="post" action="/register">
      <input type="hidden" name="next" value="{{.Next}}">
      <label for="name">Display name</label>
      <input id="name" name="display_name" type="text" value="{{.DisplayName}}" placeholder="Your name">
      <label for="email">Email</label>
      <input id="email" name="email" type="email" value="{{.Email}}" autocomplete="email" required>
      <label for="password">Password (at least 8 characters)</label>
      <input id="password" name="password" type="password" autocomplete="new-password" minlength="8" required>
      <button type="submit">Create account</button>
    </form>
  </div>
  <div class="footer">Already have an account? <a href="/login{{if .Next}}?next={{.Next}}{{end}}">Sign in</a></div>
</div>
</body></html>
{{end}}

{{define "device"}}
{{template "head" .}}
<div class="wrap">
  <div class="brand"><h1>Modex Cloud</h1><span class="badge">{{if .IsClientDevice}}Sign in client{{else}}Authorize computer{{end}}</span></div>
  <div class="card">
    <h2>{{if .IsClientDevice}}Sign in to Modex Cloud{{else}}Link a computer{{end}}</h2>
    {{if .Error}}<div class="alert">{{.Error}}</div>{{end}}
    {{if .Success}}
      <div class="alert ok">{{.Success}}</div>
      <p class="muted">{{if .IsClientDevice}}You can return to Modex now.{{else}}You can return to your terminal now. Your computer will finish configuring itself automatically.{{end}}</p>
      <a class="btn secondary" href="/account">Open Account Dashboard</a>
    {{else}}
      <p class="muted">Signed in as <strong>{{if .Account.Email}}{{.Account.Email}}{{else}}{{.Account.DisplayName}}{{end}}</strong>. {{if .IsClientDevice}}Confirm the code shown in Modex to authorize this client to access your linked computers.{{else}}Confirm the code shown in your terminal to link this computer.{{end}}</p>
      {{if .PendingHost}}
        <div class="card" style="background:var(--crust);margin-bottom:14px">
          {{if .IsClientDevice}}
            <div class="row"><strong>{{if .PendingHost.DeviceLabel}}{{.PendingHost.DeviceLabel}}{{else}}Modex Client{{end}}</strong><span class="badge">{{.UserCode}}</span></div>
            <div class="mono" style="margin-top:6px">Client access: view linked computers &amp; manage device SSH keys</div>
          {{else}}
            <div class="row"><strong>{{.PendingHost.HostName}}</strong><span class="badge">{{.UserCode}}</span></div>
            {{if .PendingHost.SSHUser}}<div class="mono" style="margin-top:6px">SSH user: {{.PendingHost.SSHUser}}</div>{{end}}
            {{if .PendingHost.SSHHostPin}}<div class="mono" style="margin-top:4px">Host pin: {{.PendingHost.SSHHostPin}}</div>{{end}}
          {{end}}
        </div>
      {{end}}
      <form method="post" action="/auth/device" class="stack">
        <input type="hidden" name="csrf" value="{{.CSRF}}">
        {{if and .PendingHost .IsClientDevice}}<input type="hidden" name="confirm_client" value="1">{{end}}
        <div>
          <label for="code">Device verification code</label>
          <input id="code" name="code" type="text" class="code-input" value="{{.UserCode}}" placeholder="ABCD-EFGH" required>
        </div>
        <button type="submit" name="action" value="approve">{{if .IsClientDevice}}Approve sign-in{{else}}Approve computer{{end}}</button>
        <button type="submit" name="action" value="deny" class="danger">Deny</button>
      </form>
    {{end}}
  </div>
  <div class="footer"><a href="/account">Back to account</a></div>
</div>
</body></html>
{{end}}

{{define "account"}}
{{template "head" .}}
<div class="wrap wide">
  <div class="brand">
    <h1>Modex Cloud</h1>
    <div class="row">
      <span class="badge">Zero-Trust Relay</span>
      <form method="post" action="/logout" style="margin:0">
        <input type="hidden" name="csrf" value="{{.CSRF}}">
        <button type="submit" class="secondary sm">Sign out</button>
      </form>
    </div>
  </div>
  {{if .Error}}<div class="alert">{{.Error}}</div>{{end}}
  {{if .Success}}<div class="alert ok">{{.Success}}</div>{{end}}
  <div class="card">
    <div class="row">
      <div>
        <h2 style="margin-bottom:4px">{{.Account.DisplayName}}</h2>
        {{if .Account.Email}}<div class="mono">{{.Account.Email}}</div>{{end}}
      </div>
      <span class="badge">Zero-Trust · AGPLv3</span>
    </div>
    <p class="muted" style="margin-top:12px;margin-bottom:0">
      Zero-Trust Modex Cloud Relay — SSH transport, provider credentials, and agent execution stay strictly on your own machines.
    </p>
  </div>
  <div class="card">
    <div class="row" style="margin-bottom:8px">
      <h2 style="margin:0">Linked computers ({{len .Hosts}}{{if gt .MaxHostsPerOwner 0}} / {{.MaxHostsPerOwner}}{{end}})</h2>
      <a class="btn secondary sm" href="/auth/device">Link via code</a>
    </div>
    {{if not .Hosts}}
      <p class="muted" style="margin-bottom:0">No computers linked yet. Run <code>modex-host --login</code> on your machine to link it automatically.</p>
    {{end}}
    {{range .Hosts}}
      <div class="item row">
        <div>
          <div class="row" style="justify-content:flex-start;gap:8px">
            <strong>{{.Name}}</strong>
            {{if .Online}}<span class="badge online">Online</span>{{else}}<span class="badge offline">Offline</span>{{end}}
          </div>
          <div class="mono">{{if .SSHUser}}{{.SSHUser}} · {{end}}ID: {{.HostID}}</div>
        </div>
        <form method="post" action="/account/unlink-host" style="margin:0">
          <input type="hidden" name="csrf" value="{{$.CSRF}}">
          <input type="hidden" name="host_id" value="{{.HostID}}">
          <button type="submit" class="danger sm">Unlink</button>
        </form>
      </div>
    {{end}}
  </div>
  <div class="card">
    <h2>Authorized device keys ({{len .SSHKeys}})</h2>
    {{if not .SSHKeys}}
      <p class="muted" style="margin-bottom:0">Sign in on Modex Android, Desktop, or CLI to register this device's automatic Ed25519 key.</p>
    {{end}}
    {{range .SSHKeys}}
      <div class="item row">
        <div>
          <strong>{{.Label}}</strong>
          <div class="mono">{{.Fingerprint}}</div>
        </div>
        <form method="post" action="/account/revoke-key" style="margin:0">
          <input type="hidden" name="csrf" value="{{$.CSRF}}">
          <input type="hidden" name="key_id" value="{{.ID}}">
          <button type="submit" class="danger sm">Revoke</button>
        </form>
      </div>
    {{end}}
  </div>
</div>
</body></html>
{{end}}
`))

func (s *Server) renderPage(w http.ResponseWriter, status int, name string, data webPageData) {
	setWebSecurityHeaders(w)
	data.PasswordEnabled = s.passwordAuthAllowed()
	data.PasswordRegistrationOpen = s.passwordRegistrationAllowed()
	data.RegistrationOpen = s.cfg.Auth.AllowRegistration
	data.GoogleEnabled = s.cfg.Auth.Google.Enabled()
	data.GitHubEnabled = s.cfg.Auth.GitHub.Enabled()
	w.WriteHeader(status)
	_ = webTemplates.ExecuteTemplate(w, name, data)
}

func (s *Server) handleWebRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if _, ok := s.currentWebSession(r); ok {
		http.Redirect(w, r, "/account", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/login", http.StatusFound)
}

func (s *Server) handleWebLogin(w http.ResponseWriter, r *http.Request) {
	next := sanitizeNextPath(r.URL.Query().Get("next"))
	if r.Method == http.MethodGet {
		if _, ok := s.currentWebSession(r); ok {
			if next != "" {
				http.Redirect(w, r, next, http.StatusFound)
				return
			}
			http.Redirect(w, r, "/account", http.StatusFound)
			return
		}
		s.renderPage(w, http.StatusOK, "login", webPageData{Title: "Sign in", Next: next})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.passwordAuthAllowed() {
		s.renderPage(w, http.StatusForbidden, "login", webPageData{
			Title: "Sign in", Next: next, Error: "Password sign-in is disabled on this server.",
		})
		return
	}
	if !s.limiter.Allow("login:"+s.requestIP(r), 20, 5*time.Minute) {
		s.renderPage(w, http.StatusTooManyRequests, "login", webPageData{
			Title: "Sign in", Next: next, Error: "Too many sign-in attempts. Wait a few minutes.",
		})
		return
	}
	if err := parseFormLimited(w, r); err != nil {
		s.renderPage(w, formErrorStatus(err), "login", webPageData{
			Title: "Sign in", Next: next, Error: "Request body is invalid or too large.",
		})
		return
	}
	email := r.FormValue("email")
	password := r.FormValue("password")
	next = sanitizeNextPath(r.FormValue("next"))
	owner, err := s.store.AuthenticatePassword(email, password)
	if err != nil {
		s.renderPage(w, http.StatusUnauthorized, "login", webPageData{
			Title: "Sign in", Email: email, Next: next, Error: "Invalid email or password.",
		})
		return
	}
	raw, _, err := s.store.CreateWebSession(owner.ID, 7*24*time.Hour)
	if err != nil {
		s.renderPage(w, http.StatusInternalServerError, "login", webPageData{
			Title: "Sign in", Email: email, Next: next, Error: "Could not start session.",
		})
		return
	}
	s.setSessionCookie(w, r, raw)
	if next == "" {
		next = "/account"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) handleWebRegister(w http.ResponseWriter, r *http.Request) {
	next := sanitizeNextPath(r.URL.Query().Get("next"))
	if !s.passwordRegistrationAllowed() {
		msg := "Self-registration is disabled on this server."
		if s.cfg.Auth.AllowRegistration {
			msg = "Password registration is disabled on this server; sign in with GitHub or Google."
		}
		s.renderPage(w, http.StatusForbidden, "login", webPageData{
			Title: "Sign in", Next: next, Error: msg,
		})
		return
	}
	if r.Method == http.MethodGet {
		s.renderPage(w, http.StatusOK, "register", webPageData{Title: "Create account", Next: next})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.limiter.Allow("reg:"+s.requestIP(r), 10, 5*time.Minute) {
		s.renderPage(w, http.StatusTooManyRequests, "register", webPageData{
			Title: "Create account", Next: next, Error: "Too many requests. Try again later.",
		})
		return
	}
	if err := parseFormLimited(w, r); err != nil {
		s.renderPage(w, formErrorStatus(err), "register", webPageData{
			Title: "Create account", Next: next, Error: "Request body is invalid or too large.",
		})
		return
	}
	email := r.FormValue("email")
	password := r.FormValue("password")
	displayName := r.FormValue("display_name")
	next = sanitizeNextPath(r.FormValue("next"))
	owner, err := s.store.RegisterAccount(email, password, displayName)
	if err != nil {
		status := http.StatusBadRequest
		errMsg := err.Error()
		if errors.Is(err, ErrOwnerLimitReached) {
			status = http.StatusServiceUnavailable
			errMsg = "This relay has reached its account capacity. Self-host modex-cloud to continue."
		}
		s.renderPage(w, status, "register", webPageData{
			Title: "Create account", Email: email, DisplayName: displayName, Next: next, Error: errMsg,
		})
		return
	}
	raw, _, err := s.store.CreateWebSession(owner.ID, 7*24*time.Hour)
	if err != nil {
		s.renderPage(w, http.StatusInternalServerError, "register", webPageData{
			Title: "Create account", Email: email, DisplayName: displayName, Next: next, Error: "Could not start session.",
		})
		return
	}
	s.setSessionCookie(w, r, raw)
	if next == "" {
		next = "/account"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) handleWebDevice(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.currentWebSession(r)
	if !ok {
		target := "/auth/device"
		if q := r.URL.RawQuery; q != "" {
			target += "?" + q
		}
		http.Redirect(w, r, "/login?next="+url.QueryEscape(target), http.StatusFound)
		return
	}
	profile, ok := s.store.AccountProfile(sess.OwnerID)
	if !ok {
		s.clearSessionCookie(w, r)
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}

	lookupPending := func(raw string) *deviceAuthEntry {
		code := normalizeUserCode(raw)
		if code == "" {
			return nil
		}
		s.mu.RLock()
		defer s.mu.RUnlock()
		e := s.deviceAuths[code]
		if e == nil || e.Status != "pending" || time.Now().After(e.ExpiresAt) {
			return nil
		}
		cp := *e
		return &cp
	}

	if r.Method == http.MethodGet {
		code := normalizeUserCode(r.URL.Query().Get("code"))
		pending := lookupPending(code)
		isClient := pending != nil && pending.Mode == "client"
		title := "Authorize computer"
		if isClient {
			title = "Sign in client"
		}
		s.renderPage(w, http.StatusOK, "device", webPageData{
			Title:          title,
			CSRF:           sess.CSRFToken,
			UserCode:       code,
			IsClientDevice: isClient,
			PendingHost:    pending,
			Account:        &profile,
		})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := parseFormLimited(w, r); err != nil {
		s.renderPage(w, formErrorStatus(err), "device", webPageData{
			Title: "Authorize computer", CSRF: sess.CSRFToken, Account: &profile, Error: "Request body is invalid or too large.",
		})
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(sess.CSRFToken)) != 1 {
		s.renderPage(w, http.StatusForbidden, "device", webPageData{
			Title: "Authorize computer", CSRF: sess.CSRFToken, Account: &profile, Error: "Session token expired. Reload and try again.",
		})
		return
	}
	if !s.limiter.Allow("devapprove:"+sess.OwnerID, 20, 5*time.Minute) {
		s.renderPage(w, http.StatusTooManyRequests, "device", webPageData{
			Title: "Authorize computer", CSRF: sess.CSRFToken, Account: &profile, Error: "Too many approval attempts. Try again later.",
		})
		return
	}
	code := normalizeUserCode(r.FormValue("code"))
	pending := lookupPending(code)
	isClient := pending != nil && pending.Mode == "client"
	title := "Authorize computer"
	if isClient {
		title = "Sign in client"
	}
	approve := r.FormValue("action") != "deny"
	if approve && isClient && r.FormValue("confirm_client") != "1" {
		s.renderPage(w, http.StatusOK, "device", webPageData{
			Title:          title,
			CSRF:           sess.CSRFToken,
			UserCode:       code,
			IsClientDevice: true,
			PendingHost:    pending,
			Account:        &profile,
		})
		return
	}
	if err := s.approveOrDenyDevice(sess.OwnerID, code, approve); err != nil {
		status := http.StatusBadRequest
		errMsg := err.Error()
		if errors.Is(err, ErrHostLimitReached) {
			status = http.StatusTooManyRequests
			errMsg = "Host limit reached for this account. Unlink an unused computer or self-host modex-cloud."
		}
		s.renderPage(w, status, "device", webPageData{
			Title: title, CSRF: sess.CSRFToken, UserCode: code, IsClientDevice: isClient, PendingHost: lookupPending(code), Account: &profile, Error: errMsg,
		})
		return
	}
	msg := "Computer approved and linked to your Modex account."
	if isClient {
		msg = "Client signed in to your Modex account."
	}
	if !approve {
		msg = "Login request denied."
	}
	s.renderPage(w, http.StatusOK, "device", webPageData{
		Title: title, CSRF: sess.CSRFToken, IsClientDevice: isClient, Account: &profile, Success: msg,
	})
}

func (s *Server) handleWebAccount(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.currentWebSession(r)
	if !ok {
		http.Redirect(w, r, "/login?next=/account", http.StatusFound)
		return
	}
	profile, ok := s.store.AccountProfile(sess.OwnerID)
	if !ok {
		s.clearSessionCookie(w, r)
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	hosts := s.hostSummariesForOwner(sess.OwnerID)
	keys := s.store.ListSSHKeys(sess.OwnerID)
	s.renderPage(w, http.StatusOK, "account", webPageData{
		Title:            "Account",
		CSRF:             sess.CSRFToken,
		Account:          &profile,
		Hosts:            hosts,
		MaxHostsPerOwner: s.store.Limits().MaxHostsPerOwner,
		SSHKeys:          keys,
		Success:          r.URL.Query().Get("msg"),
	})
}

func (s *Server) handleWebLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if sess, ok := s.currentWebSession(r); ok {
		if err := parseFormLimited(w, r); err != nil {
			http.Error(w, "invalid request", formErrorStatus(err))
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(sess.CSRFToken)) != 1 {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		if c, err := r.Cookie(sessionCookieName); err == nil {
			s.store.DeleteWebSession(c.Value)
		}
	}
	s.clearSessionCookie(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) handleWebUnlinkHost(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sess, ok := s.currentWebSession(r)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	if err := parseFormLimited(w, r); err != nil {
		http.Error(w, "invalid request", formErrorStatus(err))
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(sess.CSRFToken)) != 1 {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	hostID := strings.TrimSpace(r.FormValue("host_id"))
	if err := s.store.DeleteHost(sess.OwnerID, hostID); err == nil {
		s.mu.Lock()
		hs := s.hosts[hostID]
		delete(s.hosts, hostID)
		s.mu.Unlock()
		if hs != nil {
			hs.closeAll()
		}
	}
	http.Redirect(w, r, "/account?msg="+url.QueryEscape("Computer unlinked."), http.StatusSeeOther)
}

func (s *Server) handleWebRevokeKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sess, ok := s.currentWebSession(r)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	if err := parseFormLimited(w, r); err != nil {
		http.Error(w, "invalid request", formErrorStatus(err))
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(sess.CSRFToken)) != 1 {
		http.Error(w, "invalid CSRF token", http.StatusForbidden)
		return
	}
	keyID := strings.TrimSpace(r.FormValue("key_id"))
	if err := s.store.DeleteSSHKey(sess.OwnerID, keyID); err == nil {
		s.pushAuthorizedKeysToOwner(sess.OwnerID)
	}
	http.Redirect(w, r, "/account?msg="+url.QueryEscape("Device key revoked."), http.StatusSeeOther)
}

func (s *Server) hostSummariesForOwner(ownerID string) []relayproto.HostSummary {
	records := s.store.HostsForOwner(ownerID)
	summaries := make([]relayproto.HostSummary, 0, len(records))
	s.mu.RLock()
	for _, rec := range records {
		item := relayproto.HostSummary{
			HostID:       rec.ID,
			Name:         rec.Name,
			Kind:         rec.Kind,
			Capabilities: rec.Capabilities,
			SSHUser:      rec.SSHUser,
			SSHHostPin:   rec.SSHHostPin,
			StateDir:     rec.StateDir,
			LastSeen:     rec.LastSeen,
		}
		if hs, online := s.hosts[rec.ID]; online {
			hs.mu.Lock()
			item.Online = true
			item.HomePOP = hs.popID
			if len(hs.popRTTs) > 0 {
				item.POPRTTs = make(map[string]int, len(hs.popRTTs))
				for k, v := range hs.popRTTs {
					item.POPRTTs[k] = v
				}
			}
			if len(hs.capabilities) > 0 {
				item.Capabilities = append([]string(nil), hs.capabilities...)
			}
			hs.mu.Unlock()
		}
		summaries = append(summaries, item)
	}
	s.mu.RUnlock()
	sort.Slice(summaries, func(i, j int) bool { return summaries[i].HostID < summaries[j].HostID })
	return summaries
}
