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
<meta name="color-scheme" content="dark light">
<title>{{.Title}} · Modex Cloud</title>
<style>
:root{
  --base:#1e1e2e;--mantle:#181825;--crust:#11111b;--surface:#313244;--surface1:#45475a;
  --text:#cdd6f4;--subtext:#bac2de;--muted:#a6adc8;
  --blue:#89b4fa;--blue-hover:#a4c6fc;--blue-ink:#11111b;--blue-soft:rgba(137,180,250,.16);
  --green:#a6e3a1;--green-soft:rgba(166,227,161,.16);
  --red:#f38ba8;--red-soft:rgba(243,139,168,.14);
  --glass-bg:rgba(24,24,37,.72);--glass-well:rgba(17,17,27,.56);--input-bg:rgba(17,17,27,.62);
  --btn-secondary:rgba(49,50,68,.78);--btn-secondary-hover:rgba(69,71,90,.88);
  --hairline:rgba(205,214,244,.14);--hairline-strong:rgba(205,214,244,.24);
  --specular:rgba(255,255,255,.09);--shadow:0 20px 44px -26px rgba(0,0,0,.72);
  --aura-a:rgba(137,180,250,.28);--aura-b:rgba(203,166,247,.23);--aura-c:rgba(166,227,161,.16);--aura-d:rgba(245,194,231,.15);
  --mark-bg:#313244;--mark-stroke:#89b4fa;
  --code-bg:rgba(137,180,250,.12);
}
@media (prefers-color-scheme: light){
  :root{
    --base:#eff1f5;--mantle:#e6e9ef;--crust:#dce0e8;--surface:#ccd0da;--surface1:#bcc0cc;
    --text:#4c4f69;--subtext:#5c5f77;--muted:#6c6f85;
    --blue:#1e66f5;--blue-hover:#1754cc;--blue-ink:#ffffff;--blue-soft:rgba(30,102,245,.12);
    --green:#2d7d20;--green-soft:rgba(64,160,43,.14);
    --red:#c20e36;--red-soft:rgba(210,15,57,.11);
    --glass-bg:rgba(255,255,255,.72);--glass-well:rgba(230,233,239,.66);--input-bg:rgba(255,255,255,.78);
    --btn-secondary:rgba(204,208,218,.72);--btn-secondary-hover:rgba(188,192,204,.84);
    --hairline:rgba(76,79,105,.14);--hairline-strong:rgba(76,79,105,.24);
    --specular:rgba(255,255,255,.88);--shadow:0 20px 40px -24px rgba(76,79,105,.26);
    --aura-a:rgba(30,102,245,.22);--aura-b:rgba(136,57,239,.18);--aura-c:rgba(64,160,43,.13);--aura-d:rgba(234,118,203,.14);
    --mark-bg:#dce0e8;--mark-stroke:#1e66f5;
    --code-bg:rgba(30,102,245,.10);
  }
}
*{box-sizing:border-box}
html{color-scheme:dark light;background:var(--base)}
body{
  position:relative;isolation:isolate;margin:0;min-height:100vh;color:var(--text);background:transparent;
  font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,Inter,sans-serif;
  display:flex;justify-content:center;align-items:flex-start;padding:40px 16px 48px;
  -webkit-font-smoothing:antialiased;text-rendering:optimizeLegibility;
}
body::before{
  content:"";position:fixed;inset:0;z-index:-1;pointer-events:none;
  background:
    radial-gradient(64% 38% at 88% 8%,var(--aura-a) 0%,transparent 72%),
    radial-gradient(72% 40% at 12% 94%,var(--aura-b) 0%,transparent 74%),
    radial-gradient(54% 30% at 90% 88%,var(--aura-c) 0%,transparent 72%),
    radial-gradient(40% 24% at 6% 24%,var(--aura-d) 0%,transparent 72%);
}
::selection{background:var(--blue-soft);color:var(--text)}
.wrap{width:100%;max-width:448px;margin-top:clamp(0px,4vh,36px)}
.wrap.wide{max-width:720px;margin-top:0}
.brand{display:flex;align-items:center;justify-content:space-between;gap:12px;margin-bottom:20px;padding:0 2px}
.brand-id{display:inline-flex;align-items:center;gap:10px;text-decoration:none;color:var(--text)}
.brand-mark{width:28px;height:28px;flex:none;display:block}
.brand h1{font-size:16px;margin:0;font-weight:600;letter-spacing:-0.015em;line-height:1.2}
.badge{
  display:inline-flex;align-items:center;gap:6px;padding:4px 11px;border-radius:999px;
  font-size:12px;font-weight:600;background:var(--blue-soft);color:var(--blue);white-space:nowrap;
}
.badge.online{background:var(--green-soft);color:var(--green)}
.badge.online::before{content:"";width:7px;height:7px;border-radius:999px;background:var(--green)}
.badge.offline{background:var(--btn-secondary);color:var(--subtext)}
.card{
  background:var(--glass-bg);
  -webkit-backdrop-filter:blur(18px) saturate(1.25);
  backdrop-filter:blur(18px) saturate(1.25);
  border:0.5px solid var(--hairline);
  border-radius:18px;
  padding:22px;
  margin-bottom:14px;
  box-shadow:inset 0 1px 0 var(--specular),var(--shadow);
}
.well{
  background:var(--glass-well);
  border:0.5px solid var(--hairline);
  border-radius:14px;
  padding:14px 15px;
  margin-bottom:16px;
}
h2{font-size:17px;margin:0 0 8px 0;font-weight:600;letter-spacing:-0.015em;line-height:1.3}
p.muted{color:var(--subtext);font-size:13.5px;line-height:1.55;margin:0 0 16px 0}
code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12.5px;padding:2px 6px;border-radius:6px;background:var(--code-bg);color:var(--text)}
label{display:block;font-size:12.5px;font-weight:500;color:var(--subtext);margin-bottom:6px}
input[type=email],input[type=password],input[type=text]{
  width:100%;min-height:44px;padding:10px 14px;border-radius:14px;
  border:0.5px solid var(--hairline-strong);background:var(--input-bg);color:var(--text);
  font-size:14px;margin-bottom:14px;outline:none;caret-color:var(--blue);
  transition:border-color 160ms ease,background-color 160ms ease;
}
input:focus-visible{border-color:var(--blue);box-shadow:0 0 0 3px var(--blue-soft)}
.code-input{text-transform:uppercase;letter-spacing:0.2em;font-family:ui-monospace,SFMono-Regular,Menlo,monospace;text-align:center;font-size:19px;font-weight:600}
button,.btn{
  display:inline-flex;align-items:center;justify-content:center;gap:8px;width:100%;min-height:44px;
  padding:10px 18px;border-radius:999px;border:none;font-size:14px;font-weight:600;
  cursor:pointer;text-decoration:none;background:var(--blue);color:var(--blue-ink);
  transition:background-color 140ms ease,transform 120ms ease;
}
button:hover,.btn:hover{background:var(--blue-hover)}
button:active,.btn:active{transform:scale(0.99)}
button:focus-visible,.btn:focus-visible{outline:2px solid var(--blue);outline-offset:2px}
.btn.secondary,button.secondary{background:var(--btn-secondary);color:var(--text)}
.btn.secondary:hover,button.secondary:hover{background:var(--btn-secondary-hover)}
.btn.danger,button.danger{background:var(--red-soft);color:var(--red)}
.btn.danger:hover,button.danger:hover{background:rgba(243,139,168,.24)}
.btn.sm,button.sm{width:auto;min-height:36px;padding:6px 14px;font-size:12.5px}
.row{display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap}
.row-nowrap{display:flex;align-items:center;justify-content:space-between;gap:12px}
.stack{display:flex;flex-direction:column;gap:10px}
.alert{padding:11px 14px;border-radius:14px;font-size:13px;line-height:1.45;margin-bottom:14px;background:var(--red-soft);border:0.5px solid rgba(243,139,168,.35);color:var(--red)}
.alert.ok{background:var(--green-soft);border-color:rgba(166,227,161,.35);color:var(--green)}
.item{padding:13px 0;border-top:0.5px solid var(--hairline)}
.item:first-of-type{border-top:none;padding-top:4px}
.item:last-of-type{padding-bottom:2px}
.mono{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px;color:var(--muted);overflow-wrap:anywhere;margin-top:3px}
.footer{text-align:center;font-size:12.5px;color:var(--subtext);margin-top:14px;line-height:1.5}
.footer.meta{color:var(--muted);margin-top:8px}
a{color:var(--blue);text-decoration:none;text-underline-offset:3px}
a:hover{text-decoration:underline}
.divider{display:flex;align-items:center;gap:10px;color:var(--muted);font-size:12px;margin:16px 0}
.divider::before,.divider::after{content:"";flex:1;height:0.5px;background:var(--hairline)}
@media (max-width:480px){
  body{padding:24px 12px 36px}
  .card{padding:18px;border-radius:16px}
}
</style>
</head>
<body>
{{end}}

{{define "mark"}}<svg class="brand-mark" viewBox="0 0 28 28" width="28" height="28" fill="none" aria-hidden="true"><rect width="28" height="28" rx="8" fill="var(--mark-bg)"/><g transform="translate(2 2)" stroke="var(--mark-stroke)" stroke-width="2.55" stroke-linecap="round" stroke-linejoin="round"><path d="M4.3 5.2L7.5 8.4L4.3 11.6"/><path d="M4.3 15.6V18.7"/><path d="M8.9 18.7H15.1"/><path d="M11.1 11.9L12.8 13.6L19.7 5.2V18.7"/></g></svg>{{end}}

{{define "login"}}
{{template "head" .}}
<div class="wrap">
  <div class="brand"><div class="brand-id">{{template "mark"}}<h1>Modex Cloud</h1></div><span class="badge">Sign in</span></div>
  <div class="card">
    <h2>Sign in to your account</h2>
    <p class="muted">Connect your computers, desktop app, and phone with zero-knowledge end-to-end SSH.</p>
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
  <div class="footer meta">Zero-Trust BYO Host · End-to-end encrypted SSH · Self-host anytime</div>
</div>
</body></html>
{{end}}

{{define "register"}}
{{template "head" .}}
<div class="wrap">
  <div class="brand"><div class="brand-id">{{template "mark"}}<h1>Modex Cloud</h1></div><span class="badge">Create account</span></div>
  <div class="card">
    <h2>Create your Modex account</h2>
    <p class="muted">Link your computers via <code>modex-host --login</code> and sign in from Android, Desktop, or TUI.</p>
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
  <div class="brand"><div class="brand-id">{{template "mark"}}<h1>Modex Cloud</h1></div><span class="badge">{{if .IsClientDevice}}Sign in client{{else}}Authorize computer{{end}}</span></div>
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
        <div class="well">
          {{if .IsClientDevice}}
            <div class="row-nowrap"><strong>{{if .PendingHost.DeviceLabel}}{{.PendingHost.DeviceLabel}}{{else}}Modex Client{{end}}</strong><span class="badge">{{.UserCode}}</span></div>
            <div class="mono" style="margin-top:6px">Client access: view linked computers &amp; manage device SSH keys</div>
          {{else}}
            <div class="row-nowrap"><strong>{{.PendingHost.HostName}}</strong><span class="badge">{{.UserCode}}</span></div>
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
    <div class="brand-id">{{template "mark"}}<h1>Modex Cloud</h1></div>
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
    <div class="row" style="margin-bottom:10px">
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
    <h2 style="margin-bottom:10px">Authorized device keys ({{len .SSHKeys}})</h2>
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
