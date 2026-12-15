package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/warmdev/modex/internal/cloud"
	"github.com/warmdev/modex/internal/relayproto"
	"github.com/warmdev/modex/internal/version"
)

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	switch v {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	default:
		return fallback
	}
}

func envInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func envDuration(key string, fallback time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	if v == "0" {
		return 0
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}

func cfgLimit(v int) int {
	if v <= 0 {
		return -1
	}
	return v
}

func cfgDuration(d time.Duration) time.Duration {
	if d <= 0 {
		return -1
	}
	return d
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "modex-cloud:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: modex-cloud <serve|init|token|account|--version> [flags]")
	}
	switch args[0] {
	case "--version", "version":
		fmt.Println(version.String("modex-cloud"))
		return nil
	case "init":
		return runInit(args[1:])
	case "serve":
		return runServe(args[1:])
	case "token":
		return runToken(args[1:])
	case "account":
		return runAccount(args[1:])
	default:
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "/var/lib/modex-cloud", "Private state directory")
	owner := fs.String("owner", "default", "Owner ID")
	hostID := fs.String("host-id", "", "Optional explicit host ID")
	hostName := fs.String("host-name", "My computer", "Initial host display name")
	selfSignedIP := fs.String("tls-self-signed-ip", "", "Optional IP or hostname to generate a self-signed TLS cert and print its SHA256 pin")
	if err := fs.Parse(args); err != nil {
		return err
	}

	store, err := cloud.OpenStore(*stateDir)
	if err != nil {
		return err
	}
	if err := store.EnsureOwner(*owner); err != nil {
		return err
	}
	host, err := store.RegisterHost(*owner, *hostID, *hostName, relayproto.HostKindRelay)
	if err != nil {
		return err
	}
	hostToken, _, err := store.CreateToken(relayproto.ScopeHost, *owner, host.ID, host.Name)
	if err != nil {
		return err
	}
	clientToken, _, err := store.CreateToken(relayproto.ScopeClient, *owner, "", "android")
	if err != nil {
		return err
	}

	out := map[string]any{
		"owner_id":     *owner,
		"host_id":      host.ID,
		"host_name":    host.Name,
		"host_token":   hostToken,
		"client_token": clientToken,
	}
	if strings.TrimSpace(*selfSignedIP) != "" {
		_, pin, err := cloud.LoadOrCreateSelfSignedCert(*stateDir, *selfSignedIP)
		if err != nil {
			return err
		}
		out["tls_pin"] = pin
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

type serveFlags struct {
	stateDir                  string
	mode                      string
	listen                    string
	plainListen               string
	popID                     string
	region                    string
	publicURL                 string
	tlsCert                   string
	tlsKey                    string
	selfSignedIP              string
	extraPOPsFile             string
	maxStreams                int
	maxStreamsPerOwner        int
	maxTotalStreams           int
	maxPushSubsPerOwner       int
	clientIdleTimeout         time.Duration
	streamBackpressureTimeout time.Duration
	allowReg                  bool
	disablePasswordReg        bool
	disablePasswordAuth       bool
	requireVerifiedOAuthEmail bool
	trustCFConnectingIP       bool
	maxOwners                 int
	maxHostsPerOwner          int
	maxTokensPerOwner         int
	maxWebSessionsPerOwner    int
	fcmCredsFile              string
}

func parseServeFlags(args []string) (serveFlags, error) {
	var o serveFlags
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.StringVar(&o.stateDir, "state-dir", "/var/lib/modex-cloud", "Private state directory")
	fs.StringVar(&o.mode, "mode", "all", "Server mode: all, control, or edge")
	fs.StringVar(&o.listen, "listen", ":443", "TLS listen address (leave empty if only using --plain-listen behind a reverse proxy)")
	fs.StringVar(&o.plainListen, "plain-listen", "", "Optional loopback-only HTTP listen address for reverse proxies (e.g. 127.0.0.1:8443)")
	fs.StringVar(&o.popID, "pop-id", "pop-1", "Edge POP identifier")
	fs.StringVar(&o.region, "region", "default", "Edge POP region label")
	fs.StringVar(&o.publicURL, "public-url", "", "Public base URL (e.g. https://cloud.example.com or https://203.0.113.10:443)")
	fs.StringVar(&o.tlsCert, "tls-cert", "", "Path to TLS certificate PEM")
	fs.StringVar(&o.tlsKey, "tls-key", "", "Path to TLS private key PEM")
	fs.StringVar(&o.selfSignedIP, "tls-self-signed-ip", "", "Auto-generate/load self-signed TLS cert for this IP or hostname")
	fs.StringVar(&o.extraPOPsFile, "extra-pops-file", "", "Optional JSON file listing peer Edge POPs for multi-POP routing")
	fs.IntVar(&o.maxStreams, "max-streams-per-host", envInt("MODEX_CLOUD_MAX_STREAMS_PER_HOST", 16), "Maximum concurrent relayed streams per host (0 = unlimited)")
	fs.IntVar(&o.maxStreamsPerOwner, "max-streams-per-owner", envInt("MODEX_CLOUD_MAX_STREAMS_PER_OWNER", 32), "Maximum concurrent relayed streams per owner across all hosts (0 = unlimited)")
	fs.IntVar(&o.maxTotalStreams, "max-total-streams", envInt("MODEX_CLOUD_MAX_TOTAL_STREAMS", 512), "Maximum total concurrent relayed streams across the relay (0 = unlimited)")
	fs.IntVar(&o.maxPushSubsPerOwner, "max-push-subs-per-owner", envInt("MODEX_CLOUD_MAX_PUSH_SUBS_PER_OWNER", 8), "Maximum concurrent notification WebSocket subscribers per owner (0 = unlimited)")
	fs.DurationVar(&o.clientIdleTimeout, "client-idle-timeout", envDuration("MODEX_CLOUD_CLIENT_IDLE_TIMEOUT", 15*time.Minute), "Idle timeout before closing silent client WebSocket tunnels (0 = disabled)")
	fs.DurationVar(&o.streamBackpressureTimeout, "stream-backpressure-timeout", envDuration("MODEX_CLOUD_STREAM_BACKPRESSURE_TIMEOUT", 15*time.Second), "Max time a client stream may remain backed up before eviction (0 = cap-only)")
	fs.BoolVar(&o.allowReg, "allow-registration", true, "Allow public account registration on web and mobile")
	fs.BoolVar(&o.disablePasswordReg, "disable-password-registration", envBool("MODEX_CLOUD_DISABLE_PASSWORD_REGISTRATION", false), "Disable email/password registration while keeping OAuth signups open")
	fs.BoolVar(&o.disablePasswordAuth, "disable-password-auth", envBool("MODEX_CLOUD_DISABLE_PASSWORD_AUTH", false), "Disable all email/password sign-in and registration (OAuth-only)")
	fs.BoolVar(&o.requireVerifiedOAuthEmail, "require-verified-oauth-email", envBool("MODEX_CLOUD_REQUIRE_VERIFIED_OAUTH_EMAIL", false), "Require a verified email address on OAuth signups for new accounts")
	fs.BoolVar(&o.trustCFConnectingIP, "trust-cf-connecting-ip", envBool("MODEX_CLOUD_TRUST_CF_CONNECTING_IP", false), "Trust CF-Connecting-IP header ahead of X-Forwarded-For from loopback reverse proxies")
	fs.IntVar(&o.maxOwners, "max-owners", envInt("MODEX_CLOUD_MAX_OWNERS", 0), "Maximum registered owner accounts (0 = unlimited)")
	fs.IntVar(&o.maxHostsPerOwner, "max-hosts-per-owner", envInt("MODEX_CLOUD_MAX_HOSTS_PER_OWNER", 0), "Maximum linked hosts per owner (0 = unlimited)")
	fs.IntVar(&o.maxTokensPerOwner, "max-tokens-per-owner", envInt("MODEX_CLOUD_MAX_TOKENS_PER_OWNER", 24), "Maximum active client tokens per owner (0 = unlimited)")
	fs.IntVar(&o.maxWebSessionsPerOwner, "max-web-sessions-per-owner", envInt("MODEX_CLOUD_MAX_WEB_SESSIONS_PER_OWNER", 16), "Maximum active browser sessions per owner (0 = unlimited)")
	fs.StringVar(&o.fcmCredsFile, "fcm-credentials-file", os.Getenv("MODEX_CLOUD_FCM_CREDENTIALS_FILE"), "Optional path to Firebase Service Account JSON for FCM HTTP v1 push")
	if err := fs.Parse(args); err != nil {
		return serveFlags{}, err
	}
	return o, nil
}

func (o serveFlags) storeLimits() cloud.StoreLimits {
	return cloud.StoreLimits{
		MaxOwners:               o.maxOwners,
		MaxHostsPerOwner:        o.maxHostsPerOwner,
		MaxClientTokensPerOwner: o.maxTokensPerOwner,
		MaxHostTokensPerHost:    4,
		MaxWebSessionsPerOwner:  o.maxWebSessionsPerOwner,
	}
}

func (o serveFlags) serverConfig(wsURL, pingURL, advertisedPin, base string, extraPOPs []relayproto.RelayPOP, fcm cloud.PushSender, googleCfg, githubCfg cloud.OAuthProviderConfig) cloud.Config {
	return cloud.Config{
		Mode:                      o.mode,
		POPID:                     o.popID,
		Region:                    o.region,
		PublicWSURL:               wsURL,
		PublicPingURL:             pingURL,
		TLSPin:                    advertisedPin,
		ExtraPOPs:                 extraPOPs,
		MaxStreamsPerHost:         cfgLimit(o.maxStreams),
		MaxStreamsPerOwner:        cfgLimit(o.maxStreamsPerOwner),
		MaxTotalStreams:           cfgLimit(o.maxTotalStreams),
		MaxPushSubsPerOwner:       cfgLimit(o.maxPushSubsPerOwner),
		ClientIdleTimeout:         cfgDuration(o.clientIdleTimeout),
		StreamBackpressureTimeout: cfgDuration(o.streamBackpressureTimeout),
		FCM:                       fcm,
		Auth: cloud.AuthConfig{
			PublicBaseURL:               base,
			AllowRegistration:           o.allowReg,
			DisablePasswordRegistration: o.disablePasswordReg,
			DisablePasswordAuth:         o.disablePasswordAuth,
			RequireVerifiedOAuthEmail:   o.requireVerifiedOAuthEmail,
			TrustCFConnectingIP:         o.trustCFConnectingIP,
			Google:                      googleCfg,
			GitHub:                      githubCfg,
		},
	}
}

func runServe(args []string) error {
	opts, err := parseServeFlags(args)
	if err != nil {
		return err
	}
	stateDir := &opts.stateDir
	mode := &opts.mode
	listen := &opts.listen
	plainListen := &opts.plainListen
	popID := &opts.popID
	region := &opts.region
	publicURL := &opts.publicURL
	tlsCert := &opts.tlsCert
	tlsKey := &opts.tlsKey
	selfSignedIP := &opts.selfSignedIP
	extraPOPsFile := &opts.extraPOPsFile
	disablePasswordAuth := &opts.disablePasswordAuth
	fcmCredsFile := &opts.fcmCredsFile
	if *mode != "all" && *mode != "control" && *mode != "edge" {
		return fmt.Errorf("invalid --mode %q", *mode)
	}

	googleCfg := cloud.OAuthProviderConfig{
		ClientID:     os.Getenv("MODEX_GOOGLE_CLIENT_ID"),
		ClientSecret: os.Getenv("MODEX_GOOGLE_CLIENT_SECRET"),
	}
	githubCfg := cloud.OAuthProviderConfig{
		ClientID:     os.Getenv("MODEX_GITHUB_CLIENT_ID"),
		ClientSecret: os.Getenv("MODEX_GITHUB_CLIENT_SECRET"),
	}
	if *disablePasswordAuth && !githubCfg.Enabled() && !googleCfg.Enabled() {
		return errors.New("--disable-password-auth requires at least one OAuth provider (MODEX_GITHUB_CLIENT_ID/SECRET or MODEX_GOOGLE_CLIENT_ID/SECRET)")
	}

	store, err := cloud.OpenStore(*stateDir)
	if err != nil {
		return err
	}
	store.SetLimits(opts.storeLimits())

	if strings.TrimSpace(*listen) == "" && strings.TrimSpace(*plainListen) == "" {
		return errors.New("at least one of --listen or --plain-listen is required")
	}
	if strings.TrimSpace(*plainListen) != "" {
		h, _, err := net.SplitHostPort(strings.TrimSpace(*plainListen))
		if err != nil {
			return fmt.Errorf("invalid --plain-listen: %w", err)
		}
		if ip := net.ParseIP(h); ip == nil || !ip.IsLoopback() {
			return errors.New("--plain-listen must bind to a loopback IP (127.0.0.1 or ::1)")
		}
	}

	var tlsCfg *tls.Config
	var tlsPin string
	if strings.TrimSpace(*listen) != "" {
		switch {
		case *tlsCert != "" && *tlsKey != "":
			cert, err := tls.LoadX509KeyPair(*tlsCert, *tlsKey)
			if err != nil {
				return fmt.Errorf("load TLS keypair: %w", err)
			}
			tlsCfg = &tls.Config{
				MinVersion:   tls.VersionTLS12,
				Certificates: []tls.Certificate{cert},
			}
		case strings.TrimSpace(*selfSignedIP) != "":
			cert, pin, err := cloud.LoadOrCreateSelfSignedCert(*stateDir, *selfSignedIP)
			if err != nil {
				return fmt.Errorf("self-signed TLS: %w", err)
			}
			tlsPin = pin
			tlsCfg = &tls.Config{
				MinVersion:   tls.VersionTLS12,
				Certificates: []tls.Certificate{cert},
			}
		default:
			return errors.New("TLS is required for --listen: specify --tls-cert/--tls-key or --tls-self-signed-ip")
		}
	}

	var extraPOPs []relayproto.RelayPOP
	if strings.TrimSpace(*extraPOPsFile) != "" {
		raw, err := os.ReadFile(*extraPOPsFile)
		if err != nil {
			return fmt.Errorf("read extra-pops-file: %w", err)
		}
		if err := json.Unmarshal(raw, &extraPOPs); err != nil {
			return fmt.Errorf("parse extra-pops-file: %w", err)
		}
	}

	base := strings.TrimRight(strings.TrimSpace(*publicURL), "/")
	if base == "" && strings.TrimSpace(*selfSignedIP) != "" {
		_, port, _ := net.SplitHostPort(*listen)
		if port == "" || port == "443" {
			base = "https://" + strings.TrimSpace(*selfSignedIP)
		} else {
			base = fmt.Sprintf("https://%s:%s", strings.TrimSpace(*selfSignedIP), port)
		}
	}
	wsURL := strings.Replace(base, "https://", "wss://", 1)
	wsURL = strings.Replace(wsURL, "http://", "ws://", 1)
	pingURL := ""
	if base != "" {
		pingURL = base + "/v1/ping"
	}

	advertisedPin := tlsPin
	if strings.TrimSpace(*plainListen) != "" && strings.TrimSpace(*publicURL) != "" {
		// When public-url terminates TLS at a reverse proxy/CDN in front of --plain-listen,
		// do not advertise the local self-signed fallback cert pin on that public URL.
		advertisedPin = ""
	}
	var fcmSender cloud.PushSender
	if strings.TrimSpace(*fcmCredsFile) != "" {
		loaded, err := cloud.LoadFCMSender(*fcmCredsFile)
		if err != nil {
			return fmt.Errorf("load FCM credentials: %w", err)
		}
		fcmSender = loaded
		fmt.Fprintf(os.Stderr, "modex-cloud FCM HTTP v1 push enabled\n")
	}
	srv := cloud.NewServer(store, opts.serverConfig(wsURL, pingURL, advertisedPin, base, extraPOPs, fcmSender, googleCfg, githubCfg))
	defer srv.Close()

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 2)
	if strings.TrimSpace(*listen) != "" {
		ln, err := net.Listen("tcp", *listen)
		if err != nil {
			return err
		}
		tlsListener := tls.NewListener(cloud.NoDelayListener{Listener: ln}, tlsCfg)
		go func() {
			fmt.Fprintf(os.Stderr, "modex-cloud TLS listening on %s (mode=%s pop=%s region=%s)\n", *listen, *mode, *popID, *region)
			if tlsPin != "" {
				fmt.Fprintf(os.Stderr, "modex-cloud TLS pin: %s\n", tlsPin)
			}
			errCh <- httpServer.Serve(tlsListener)
		}()
	}
	if strings.TrimSpace(*plainListen) != "" {
		pln, err := net.Listen("tcp", strings.TrimSpace(*plainListen))
		if err != nil {
			return err
		}
		go func() {
			fmt.Fprintf(os.Stderr, "modex-cloud loopback HTTP listening on %s (mode=%s pop=%s region=%s)\n", *plainListen, *mode, *popID, *region)
			errCh <- httpServer.Serve(cloud.NoDelayListener{Listener: pln})
		}()
	}

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func runToken(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: modex-cloud token <create|list|revoke> [flags]")
	}
	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("token create", flag.ContinueOnError)
		stateDir := fs.String("state-dir", "/var/lib/modex-cloud", "Private state directory")
		scope := fs.String("scope", string(relayproto.ScopeClient), "Token scope: client, host, or edge")
		owner := fs.String("owner", "default", "Owner ID")
		hostID := fs.String("host-id", "", "Host ID (for host scope)")
		hostName := fs.String("host-name", "", "Optional host name to register if host-id is new")
		label := fs.String("label", "", "Human-readable token label")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		store, err := cloud.OpenStore(*stateDir)
		if err != nil {
			return err
		}
		if *scope == string(relayproto.ScopeHost) {
			if _, ok := store.Host(*hostID); !ok {
				if err := store.EnsureOwner(*owner); err != nil {
					return err
				}
				rec, err := store.RegisterHost(*owner, *hostID, *hostName, relayproto.HostKindRelay)
				if err != nil {
					return err
				}
				*hostID = rec.ID
			}
		}
		raw, rec, err := store.CreateToken(relayproto.TokenScope(*scope), *owner, *hostID, *label)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{
			"id":       rec.ID,
			"scope":    rec.Scope,
			"owner_id": rec.OwnerID,
			"host_id":  rec.HostID,
			"token":    raw,
		})
	case "list":
		fs := flag.NewFlagSet("token list", flag.ContinueOnError)
		stateDir := fs.String("state-dir", "/var/lib/modex-cloud", "Private state directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		store, err := cloud.OpenStore(*stateDir)
		if err != nil {
			return err
		}
		tokens := store.ListTokens()
		// Never print raw hashes in list output.
		type safeToken struct {
			ID        string                `json:"id"`
			Scope     relayproto.TokenScope `json:"scope"`
			OwnerID   string                `json:"owner_id"`
			HostID    string                `json:"host_id,omitempty"`
			Label     string                `json:"label,omitempty"`
			Revoked   bool                  `json:"revoked,omitempty"`
			CreatedAt string                `json:"created_at"`
		}
		out := make([]safeToken, 0, len(tokens))
		for _, t := range tokens {
			out = append(out, safeToken{
				ID: t.ID, Scope: t.Scope, OwnerID: t.OwnerID, HostID: t.HostID,
				Label: t.Label, Revoked: t.Revoked, CreatedAt: t.CreatedAt,
			})
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	case "revoke":
		fs := flag.NewFlagSet("token revoke", flag.ContinueOnError)
		stateDir := fs.String("state-dir", "/var/lib/modex-cloud", "Private state directory")
		id := fs.String("id", "", "Token ID to revoke")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if strings.TrimSpace(*id) == "" {
			return errors.New("--id is required")
		}
		store, err := cloud.OpenStore(*stateDir)
		if err != nil {
			return err
		}
		return store.RevokeToken(*id)
	default:
		return fmt.Errorf("unknown token subcommand %q", args[0])
	}
}

func readPasswordInput(explicit string, fromStdin bool) (string, error) {
	if fromStdin {
		raw, err := os.ReadFile("/dev/stdin")
		if err != nil {
			return "", err
		}
		return strings.TrimRight(string(raw), "\r\n"), nil
	}
	if explicit == "" {
		return "", errors.New("specify --password or --password-stdin")
	}
	return explicit, nil
}

func runAccount(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: modex-cloud account <create|link-owner|list> [flags]")
	}
	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("account create", flag.ContinueOnError)
		stateDir := fs.String("state-dir", "/var/lib/modex-cloud", "Private state directory")
		email := fs.String("email", "", "Account email")
		name := fs.String("name", "", "Display name")
		password := fs.String("password", "", "Password (prefer --password-stdin)")
		passwordStdin := fs.Bool("password-stdin", false, "Read password from stdin")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		pw, err := readPasswordInput(*password, *passwordStdin)
		if err != nil {
			return err
		}
		store, err := cloud.OpenStore(*stateDir)
		if err != nil {
			return err
		}
		rec, err := store.RegisterAccount(*email, pw, *name)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"owner_id": rec.ID, "email": rec.Email, "display_name": rec.DisplayName})
	case "link-owner":
		fs := flag.NewFlagSet("account link-owner", flag.ContinueOnError)
		stateDir := fs.String("state-dir", "/var/lib/modex-cloud", "Private state directory")
		ownerID := fs.String("owner", "", "Existing owner ID in state.json")
		email := fs.String("email", "", "Account email")
		name := fs.String("name", "", "Display name")
		password := fs.String("password", "", "Password (prefer --password-stdin)")
		passwordStdin := fs.Bool("password-stdin", false, "Read password from stdin")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		pw, err := readPasswordInput(*password, *passwordStdin)
		if err != nil {
			return err
		}
		store, err := cloud.OpenStore(*stateDir)
		if err != nil {
			return err
		}
		rec, err := store.LinkOwnerAccount(*ownerID, *email, pw, *name)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"owner_id": rec.ID, "email": rec.Email, "display_name": rec.DisplayName})
	case "list":
		fs := flag.NewFlagSet("account list", flag.ContinueOnError)
		stateDir := fs.String("state-dir", "/var/lib/modex-cloud", "Private state directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		store, err := cloud.OpenStore(*stateDir)
		if err != nil {
			return err
		}
		owners := store.ListOwners()
		type safeOwner struct {
			ID          string `json:"owner_id"`
			Email       string `json:"email,omitempty"`
			DisplayName string `json:"display_name,omitempty"`
			CreatedAt   string `json:"created_at"`
		}
		out := make([]safeOwner, 0, len(owners))
		for _, o := range owners {
			out = append(out, safeOwner{ID: o.ID, Email: o.Email, DisplayName: o.DisplayName, CreatedAt: o.CreatedAt})
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	default:
		return fmt.Errorf("unknown account subcommand %q", args[0])
	}
}
