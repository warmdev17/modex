package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
	"github.com/warmdev/modex/internal/pair"
	"github.com/warmdev/modex/internal/relayclient"
)

const minPairCLIWindow = 15 * time.Second

type pairDeps struct {
	GOOS             string
	Hostname         func() (string, error)
	UserHomeDir      func() (string, error)
	CurrentSSHUser   func() string
	DetectHostIPs    func(override string) (string, []string, error)
	DetectSSHHostPin func(targetAddr string) string
	InstallKey       func(rawPublicKey, deviceName string) (pair.KeyInstallResult, error)
	SignalContext    func() (context.Context, context.CancelFunc)
	Now              func() time.Time
	AllowShortTTL    bool
}

func (d pairDeps) withDefaults() pairDeps {
	if d.GOOS == "" {
		d.GOOS = runtime.GOOS
	}
	if d.Hostname == nil {
		d.Hostname = os.Hostname
	}
	if d.UserHomeDir == nil {
		d.UserHomeDir = os.UserHomeDir
	}
	if d.CurrentSSHUser == nil {
		d.CurrentSSHUser = relayclient.CurrentSSHUsername
	}
	if d.DetectHostIPs == nil {
		d.DetectHostIPs = pair.DetectHostCandidates
	}
	if d.DetectSSHHostPin == nil {
		d.DetectSSHHostPin = relayclient.DetectLocalSSHHostPin
	}
	if d.SignalContext == nil {
		d.SignalContext = func() (context.Context, context.CancelFunc) {
			return signal.NotifyContext(context.Background(), os.Interrupt)
		}
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return d
}

type pairJSONEvent struct {
	Event              string       `json:"event"`
	Mode               string       `json:"mode,omitempty"`
	URI                string       `json:"uri,omitempty"`
	ListenAddr         string       `json:"listen_addr,omitempty"`
	ExpiresAt          string       `json:"expires_at,omitempty"`
	Payload            *pair.Payload `json:"payload,omitempty"`
	AuthorizedKeysPath string       `json:"authorized_keys_path,omitempty"`
	KeyFingerprint     string       `json:"key_fingerprint,omitempty"`
	DeviceName         string       `json:"device_name,omitempty"`
	RemoteAddr         string       `json:"remote_addr,omitempty"`
	Warnings           []string     `json:"warnings,omitempty"`
	Error              string       `json:"error,omitempty"`
}

func runPair(args []string, out io.Writer) error {
	return runPairWithDeps(args, out, pairDeps{})
}

func runPairWithDeps(args []string, out io.Writer, deps pairDeps) error {
	deps = deps.withDefaults()
	f := flag.NewFlagSet("modex pair", flag.ContinueOnError)
	f.SetOutput(out)

	hostOverride := f.String("host", "", "Override primary hostname, Tailscale IP, or LAN IP")
	sshPort := f.Int("port", pair.DefaultSSHPort, "SSH server port on this host")
	sshUser := f.String("user", "", "SSH username override (defaults to current OS user)")
	displayName := f.String("name", "", "Display name shown on Android (defaults to hostname)")
	sshPin := f.String("ssh-pin", "", "Override local SSH host-key SHA256:... fingerprint")
	hostBinary := f.String("host-binary", "", "Optional absolute path to modex-host on this machine")
	stateDir := f.String("state-dir", "", "Optional absolute path to supervisor state directory")
	bindHost := f.String("bind", "", "Bind IP for temporary pairing server (default all interfaces)")
	pairPort := f.Int("pair-port", 0, "TCP port for temporary pairing server (0 = ephemeral)")
	ttl := f.Duration("ttl", pair.DefaultTTL, "One-time pairing window duration (15s..15m)")
	noExchange := f.Bool("no-exchange", false, "Print QR/URI only without launching temporary public-key registration")
	asciiQR := f.Bool("ascii", false, "Render QR code using plain ASCII blocks")
	noColor := f.Bool("no-color", false, "Omit ANSI black-on-white escape codes around QR code")
	jsonOut := f.Bool("json", false, "Emit NDJSON pairing events")

	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional arguments; use modex pair --help")
	}
	if *sshPort < 1 || *sshPort > 65535 {
		return fmt.Errorf("--port must be between 1 and 65535, got %d", *sshPort)
	}
	if *pairPort < 0 || *pairPort > 65535 {
		return fmt.Errorf("--pair-port must be between 0 and 65535, got %d", *pairPort)
	}
	if !*noExchange {
		minTTL := minPairCLIWindow
		if deps.AllowShortTTL {
			minTTL = 10 * time.Millisecond
		}
		if *ttl < minTTL || *ttl > pair.MaxTTL {
			return fmt.Errorf("--ttl must be between %s and %s", minTTL, pair.MaxTTL)
		}
	}

	resolvedUser := strings.TrimSpace(*sshUser)
	if resolvedUser == "" {
		resolvedUser = strings.TrimSpace(deps.CurrentSSHUser())
	}
	if resolvedUser == "" {
		return errors.New("could not determine current SSH username; pass --user explicitly")
	}

	resolvedName := strings.TrimSpace(*displayName)
	if resolvedName == "" {
		if h, err := deps.Hostname(); err == nil {
			resolvedName = strings.TrimSpace(h)
		}
	}

	primaryHost, alternates, err := deps.DetectHostIPs(*hostOverride)
	if err != nil {
		return err
	}

	resolvedPin := strings.TrimSpace(*sshPin)
	if resolvedPin == "" {
		probeAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(*sshPort))
		resolvedPin = strings.TrimSpace(deps.DetectSSHHostPin(probeAddr))
	}
	if resolvedPin == "" {
		return fmt.Errorf("could not detect local SSH host-key SHA256 fingerprint (checked system host keys and %s); verify SSH server is installed/running or pass --ssh-pin SHA256:...", net.JoinHostPort("127.0.0.1", strconv.Itoa(*sshPort)))
	}

	platform := pair.PlatformPOSIX
	if deps.GOOS == "windows" {
		platform = pair.PlatformWin
	}

	basePayload := pair.Payload{
		Host:        primaryHost,
		Alternates:  alternates,
		SSHPort:     *sshPort,
		SSHUser:     resolvedUser,
		SSHPin:      resolvedPin,
		Platform:    platform,
		DisplayName: resolvedName,
		HostBinary:  strings.TrimSpace(*hostBinary),
		StateDir:    strings.TrimSpace(*stateDir),
	}

	if *noExchange {
		uri, err := basePayload.Encode()
		if err != nil {
			return err
		}
		norm, _ := basePayload.Normalized()
		if *jsonOut {
			return writeJSONEvent(out, pairJSONEvent{
				Event:   "ready",
				Mode:    "prefill_only",
				URI:     uri,
				Payload: &norm,
			})
		}
		return printPairBanner(out, uri, norm, "", time.Time{}, *asciiQR, *noColor)
	}

	homeDir, err := deps.UserHomeDir()
	if err != nil || strings.TrimSpace(homeDir) == "" {
		if deps.InstallKey == nil {
			return errors.New("cannot resolve user home directory for ~/.ssh/authorized_keys")
		}
	}

	ctx, cancel := deps.SignalContext()
	defer cancel()

	srv, err := pair.StartServer(ctx, pair.ServerConfig{
		Payload:    basePayload,
		BindHost:   strings.TrimSpace(*bindHost),
		PairPort:   *pairPort,
		TTL:        *ttl,
		HomeDir:    homeDir,
		InstallKey: deps.InstallKey,
	})
	if err != nil {
		return err
	}
	defer srv.Close()

	fullPayload := srv.Payload()
	uri, err := srv.URI()
	if err != nil {
		return err
	}

	if *jsonOut {
		if err := writeJSONEvent(out, pairJSONEvent{
			Event:      "ready",
			Mode:       "key_exchange",
			URI:        uri,
			ListenAddr: srv.ListenAddr().String(),
			ExpiresAt:  srv.ExpiresAt().UTC().Format(time.RFC3339),
			Payload:    &fullPayload,
		}); err != nil {
			return err
		}
	} else {
		if err := printPairBanner(out, uri, fullPayload, srv.ListenAddr().String(), srv.ExpiresAt(), *asciiQR, *noColor); err != nil {
			return err
		}
	}

	res, waitErr := srv.Wait(ctx)
	if waitErr != nil {
		if *jsonOut {
			eventName := "error"
			switch {
			case errors.Is(waitErr, pair.ErrExpired):
				eventName = "expired"
			case errors.Is(waitErr, pair.ErrTooManyAttempts):
				eventName = "aborted"
			case errors.Is(waitErr, context.Canceled):
				eventName = "cancelled"
			}
			_ = writeJSONEvent(out, pairJSONEvent{
				Event: eventName,
				Error: waitErr.Error(),
			})
			return &cliExitError{code: 1}
		}
		if errors.Is(waitErr, pair.ErrExpired) {
			return errors.New("pairing session timed out before a phone completed registration; run modex pair again")
		}
		if errors.Is(waitErr, pair.ErrTooManyAttempts) {
			return errors.New("pairing aborted after too many invalid attempts")
		}
		if errors.Is(waitErr, context.Canceled) {
			fmt.Fprintln(out, "\nPairing cancelled.")
			return &cliExitError{code: 130}
		}
		return waitErr
	}

	if *jsonOut {
		return writeJSONEvent(out, pairJSONEvent{
			Event:              "paired",
			AuthorizedKeysPath: res.AuthorizedKeysPath,
			KeyFingerprint:     res.KeyFingerprint,
			DeviceName:         res.DeviceName,
			RemoteAddr:         res.RemoteAddr,
			Warnings:           res.Warnings,
		})
	}

	fmt.Fprintln(out)
	fmt.Fprintf(out, "Paired device %q cleanly.\n", fallbackLabel(res.DeviceName, "Android"))
	fmt.Fprintf(out, "  Authorized key: %s\n", res.KeyFingerprint)
	if res.AuthorizedKeysPath != "" {
		fmt.Fprintf(out, "  Saved into:     %s\n", res.AuthorizedKeysPath)
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(out, "\nWARNING: %s\n", w)
	}
	return nil
}

var ansiCSIRegex = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func terminalWidth(out io.Writer) int {
	f, ok := out.(*os.File)
	if !ok || !term.IsTerminal(f.Fd()) {
		return 0
	}
	if w, _, err := term.GetSize(f.Fd()); err == nil && w > 0 {
		return w
	}
	if cols, err := strconv.Atoi(strings.TrimSpace(os.Getenv("COLUMNS"))); err == nil && cols > 0 {
		return cols
	}
	return 0
}

func visibleColumns(s string) int {
	return utf8.RuneCountInString(ansiCSIRegex.ReplaceAllString(s, ""))
}

func printPairBanner(out io.Writer, uri string, p pair.Payload, listenAddr string, expiresAt time.Time, asciiQR, noColor bool) error {
	banner, err := formatPairBanner(uri, p, listenAddr, expiresAt, asciiQR, noColor, terminalWidth(out))
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, banner)
	return err
}

func formatPairBanner(uri string, p pair.Payload, listenAddr string, expiresAt time.Time, asciiQR, noColor bool, termCols int) (string, error) {
	renderedQR, err := pair.RenderTerminal(uri, pair.RenderOptions{
		ASCII:   asciiQR,
		NoColor: noColor,
	})
	if err != nil {
		return "", err
	}

	qrRows := strings.Split(strings.TrimSuffix(renderedQR, "\n"), "\n")
	qrCols := 0
	if len(qrRows) > 0 {
		qrCols = visibleColumns(qrRows[0])
	}

	var b strings.Builder
	info := []string{
		"Modex Direct SSH Pairing",
		"========================",
		"Open Modex on Android -> Add host -> Scan QR",
		"",
		fmt.Sprintf("Host:        %s", p.Host),
	}
	if len(p.Alternates) > 0 {
		info = append(info, fmt.Sprintf("Alternates:  %s", strings.Join(p.Alternates, ", ")))
	}
	info = append(info,
		fmt.Sprintf("SSH target:  %s@%s:%d (%s)", p.SSHUser, p.Host, p.SSHPort, p.Platform),
		fmt.Sprintf("SSH pin:     %s", p.SSHPin),
	)
	if p.SupportsExchange() {
		info = append(info,
			fmt.Sprintf("Pair HTTPS:  %s", listenAddr),
			fmt.Sprintf("TLS pin:     %s", p.TLSPin),
			fmt.Sprintf("Expires at:  %s", expiresAt.Local().Format("15:04:05")),
		)
	} else {
		info = append(info,
			"Mode:        Connection details only (--no-exchange)",
			"             Add Android's SSH key manually",
		)
	}
	info = append(info,
		"",
		"No private key is included in this QR code;",
		"Android generates its own keypair locally.",
	)
	if p.SupportsExchange() {
		info = append(info,
			"",
			"Waiting for Android scan & TLS-pinned key",
			"registration (Ctrl+C to cancel)...",
		)
	}
	maxInfoCols := 0
	for _, line := range info {
		if cols := visibleColumns(line); cols > maxInfoCols {
			maxInfoCols = cols
		}
	}

	if !asciiQR && len(qrRows) > 0 && maxInfoCols > 0 && termCols >= qrCols+3+maxInfoCols {
		topPad := 0
		if len(info) < len(qrRows) {
			topPad = (len(qrRows) - len(info)) / 2
		}
		totalRows := len(qrRows)
		if topPad+len(info) > totalRows {
			totalRows = topPad + len(info)
		}
		blankQR := strings.Repeat(" ", qrCols)
		for rowIdx := 0; rowIdx < totalRows; rowIdx++ {
			infoIdx := rowIdx - topPad
			hasInfo := infoIdx >= 0 && infoIdx < len(info) && info[infoIdx] != ""
			if rowIdx < len(qrRows) {
				b.WriteString(qrRows[rowIdx])
			} else if hasInfo {
				b.WriteString(blankQR)
			}
			if hasInfo {
				b.WriteString("   ")
				b.WriteString(info[infoIdx])
			}
			b.WriteByte('\n')
		}
		b.WriteString("\nFallback URI (paste in Android if camera is unavailable):\n")
		b.WriteString("  ")
		b.WriteString(uri)
		b.WriteByte('\n')
		return b.String(), nil
	}

	b.WriteString("Modex Direct SSH Pairing\n")
	b.WriteString(strings.Repeat("=", 24))
	b.WriteString("\nOpen Modex on Android -> Add host -> Scan QR code:\n\n")
	b.WriteString(renderedQR)
	b.WriteString("\n")
	fmt.Fprintf(&b, "  Host:        %s\n", p.Host)
	if len(p.Alternates) > 0 {
		fmt.Fprintf(&b, "  Alternates:  %s\n", strings.Join(p.Alternates, ", "))
	}
	fmt.Fprintf(&b, "  SSH target:  %s@%s:%d (%s)\n", p.SSHUser, p.Host, p.SSHPort, p.Platform)
	fmt.Fprintf(&b, "  SSH pin:     %s\n", p.SSHPin)
	if p.SupportsExchange() {
		fmt.Fprintf(&b, "  Pair HTTPS:  %s (TLS pin %s)\n", listenAddr, p.TLSPin)
		fmt.Fprintf(&b, "  Expires at:  %s\n", expiresAt.Local().Format("15:04:05"))
	} else {
		b.WriteString("  Mode:        Connection details only (--no-exchange; add Android's SSH key manually)\n")
	}
	b.WriteString("\nNo private key is included in this QR code; Android generates its own keypair locally.\n")
	b.WriteString("Fallback pairing URI (paste in Android if camera is unavailable):\n")
	fmt.Fprintf(&b, "  %s\n", uri)
	if p.SupportsExchange() {
		b.WriteString("\nWaiting for Android scan & TLS-pinned key registration (Ctrl+C to cancel)...\n")
	}
	return b.String(), nil
}

func writeJSONEvent(out io.Writer, ev pairJSONEvent) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return enc.Encode(ev)
}

func fallbackLabel(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return strings.TrimSpace(v)
}
