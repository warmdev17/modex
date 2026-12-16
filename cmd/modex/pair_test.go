package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/pair"
	"github.com/warmdev/modex/internal/relayproto"
)

func testCLIKeyPair(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
}

func TestRunPairNoExchangeTextAndJSON(t *testing.T) {
	sshPin := "SHA256:" + strings.Repeat("K", 43)
	var out bytes.Buffer
	err := runPairWithDeps([]string{"--no-exchange", "--ascii", "--host", "100.77.1.9", "--port", "2222"}, &out, pairDeps{
		GOOS:             "windows",
		Hostname:         func() (string, error) { return "WINBOX", nil },
		CurrentSSHUser:   func() string { return "bradar" },
		DetectHostIPs:    pair.DetectHostCandidates,
		DetectSSHHostPin: func(string) string { return sshPin },
	})
	if err != nil {
		t.Fatalf("runPair --no-exchange text: %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "modex://pair/v1?") || !strings.Contains(text, "os=windows") || !strings.Contains(text, "##") {
		t.Fatalf("unexpected text banner output:\n%s", text)
	}

	out.Reset()
	err = runPairWithDeps([]string{"--no-exchange", "--json", "--host", "192.168.1.25"}, &out, pairDeps{
		GOOS:             "linux",
		Hostname:         func() (string, error) { return "devbox", nil },
		CurrentSSHUser:   func() string { return "alice" },
		DetectHostIPs:    pair.DetectHostCandidates,
		DetectSSHHostPin: func(string) string { return sshPin },
	})
	if err != nil {
		t.Fatalf("runPair --no-exchange --json: %v", err)
	}
	var ev pairJSONEvent
	if err := json.Unmarshal(out.Bytes(), &ev); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, out.String())
	}
	if ev.Event != "ready" || ev.Mode != "prefill_only" || ev.Payload == nil || ev.Payload.SupportsExchange() {
		t.Fatalf("unexpected prefill JSON event: %+v", ev)
	}
}

func TestRunPairEndToEndNDJSONExchange(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	sshPin := "SHA256:" + strings.Repeat("M", 43)
	pubKey := testCLIKeyPair(t)

	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		defer pw.Close()
		errCh <- runPairWithDeps(
			[]string{"--json", "--host", "127.0.0.1", "--bind", "127.0.0.1", "--ttl", "10s"},
			pw,
			pairDeps{
				GOOS:             "linux",
				Hostname:         func() (string, error) { return "workbox", nil },
				UserHomeDir:      func() (string, error) { return home, nil },
				CurrentSSHUser:   func() string { return "warmdev" },
				DetectHostIPs:    pair.DetectHostCandidates,
				DetectSSHHostPin: func(string) string { return sshPin },
				SignalContext:    func() (context.Context, context.CancelFunc) { return ctx, func() {} },
				AllowShortTTL:    true,
			},
		)
	}()

	scanner := bufio.NewScanner(pr)
	if !scanner.Scan() {
		t.Fatalf("missing initial ready NDJSON event: err=%v runErr=%v", scanner.Err(), <-errCh)
	}
	var readyEv pairJSONEvent
	if err := json.Unmarshal(scanner.Bytes(), &readyEv); err != nil {
		t.Fatalf("parse ready event: %v", err)
	}
	if readyEv.Event != "ready" || readyEv.Payload == nil || !readyEv.Payload.SupportsExchange() {
		t.Fatalf("unexpected ready event: %+v", readyEv)
	}

	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify:    true,
				VerifyPeerCertificate: relayproto.VerifyPinnedCert(readyEv.Payload.TLSPin),
			},
		},
	}
	body, _ := json.Marshal(map[string]string{
		"token":       readyEv.Payload.Token,
		"public_key":  pubKey,
		"device_name": "Pixel 9",
	})
	resp, err := client.Post("https://"+readyEv.ListenAddr+"/v1/pair", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST /v1/pair: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	if !scanner.Scan() {
		t.Fatalf("missing paired NDJSON event: %v", scanner.Err())
	}
	var pairedEv pairJSONEvent
	if err := json.Unmarshal(scanner.Bytes(), &pairedEv); err != nil {
		t.Fatalf("parse paired event: %v", err)
	}
	if pairedEv.Event != "paired" || !strings.HasPrefix(pairedEv.KeyFingerprint, "SHA256:") {
		t.Fatalf("unexpected paired event: %+v", pairedEv)
	}

	if runErr := <-errCh; runErr != nil {
		t.Fatalf("runPairWithDeps failed: %v", runErr)
	}
	rawAuth, err := os.ReadFile(filepath.Join(home, ".ssh", "authorized_keys"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawAuth), pubKey+" # modex-pair:pixel-9:") {
		t.Fatalf("authorized_keys missing paired key:\n%s", string(rawAuth))
	}
}

func TestRunPairValidationAndMissingHostPin(t *testing.T) {
	var out bytes.Buffer
	err := runPairWithDeps([]string{"--host", "127.0.0.1"}, &out, pairDeps{
		GOOS:             "linux",
		CurrentSSHUser:   func() string { return "alice" },
		DetectHostIPs:    pair.DetectHostCandidates,
		DetectSSHHostPin: func(string) string { return "" },
	})
	if err == nil || !strings.Contains(err.Error(), "could not detect local SSH host-key") {
		t.Fatalf("expected missing SSH pin error, got %v", err)
	}

	var exitErr *cliExitError
	out.Reset()
	err = runPairWithDeps([]string{"--json", "--ttl", "50ms", "--host", "127.0.0.1", "--bind", "127.0.0.1"}, &out, pairDeps{
		GOOS:             "linux",
		UserHomeDir:      func() (string, error) { return t.TempDir(), nil },
		CurrentSSHUser:   func() string { return "alice" },
		DetectHostIPs:    pair.DetectHostCandidates,
		DetectSSHHostPin: func(string) string { return "SHA256:" + strings.Repeat("N", 43) },
		SignalContext:    func() (context.Context, context.CancelFunc) { return context.WithTimeout(context.Background(), 5*time.Second) },
		AllowShortTTL:    true,
	})
	if !errors.As(err, &exitErr) || exitErr.code != 1 {
		t.Fatalf("expected exit code 1 on expired JSON session, got %v", err)
	}
	if !strings.Contains(out.String(), `"event":"expired"`) {
		t.Fatalf("expected expired NDJSON event, got:\n%s", out.String())
	}
}

func TestFormatPairBannerWideAndStackedLayouts(t *testing.T) {
	payload := pair.Payload{
		Host:        "100.74.16.128",
		Alternates:  []string{"192.168.1.203"},
		SSHPort:     22,
		SSHUser:     "warmdev",
		SSHPin:      "SHA256:" + strings.Repeat("K", 43),
		Platform:    pair.PlatformPOSIX,
		DisplayName: "arch",
		PairPort:    41234,
		TLSPin:      "SHA256:" + strings.Repeat("T", 43),
		Token:       strings.Repeat("a", 24),
	}
	uri, err := payload.Encode()
	if err != nil {
		t.Fatalf("Encode payload: %v", err)
	}
	renderedQR, err := pair.RenderTerminal(uri, pair.RenderOptions{})
	if err != nil {
		t.Fatalf("RenderTerminal: %v", err)
	}
	qrLines := len(strings.Split(strings.TrimSuffix(renderedQR, "\n"), "\n"))
	expiresAt := time.Date(2026, 12, 16, 15, 36, 0, 0, time.Local)

	wide, err := formatPairBanner(uri, payload, "0.0.0.0:41234", expiresAt, false, false, 160)
	if err != nil {
		t.Fatalf("formatPairBanner wide: %v", err)
	}
	wideLines := strings.Split(strings.TrimSuffix(wide, "\n"), "\n")
	if len(wideLines) > qrLines+4 {
		t.Fatalf("wide banner height = %d lines, expected <= %d (qrLines=%d):\n%s", len(wideLines), qrLines+4, qrLines, wide)
	}
	if !strings.Contains(wide, "\x1b[0m   Modex Direct SSH Pairing") {
		t.Fatalf("wide layout missing ANSI reset before side-by-side title:\n%s", wide)
	}
	for _, want := range []string{"Host:", "Alternates:", "SSH pin:", "TLS pin:", "Waiting for Android scan", "\n  " + uri + "\n"} {
		if !strings.Contains(wide, want) {
			t.Fatalf("wide banner missing %q:\n%s", want, wide)
		}
	}
	// Verify every combined QR+info row strictly fits within termCols=160 so no wrapping splits the QR.
	for i := 0; i < qrLines && i < len(wideLines); i++ {
		if cols := visibleColumns(wideLines[i]); cols > 160 {
			t.Fatalf("wide QR row %d exceeds 160 visible cols (%d): %q", i, cols, wideLines[i])
		}
	}

	// 120 cols: SSH pin (63 cols) + 3 gutter + qrCols (~61+) > 120, so must fall back to stacked (no QR bisection).
	mid120, err := formatPairBanner(uri, payload, "0.0.0.0:41234", expiresAt, false, false, 120)
	if err != nil {
		t.Fatalf("formatPairBanner 120 cols: %v", err)
	}
	mid120Lines := strings.Split(strings.TrimSuffix(mid120, "\n"), "\n")
	if len(mid120Lines) <= qrLines+8 {
		t.Fatalf("expected 120-col terminal to fall back to stacked when pin line would wrap, got %d lines:\n%s", len(mid120Lines), mid120)
	}

	// Wide --no-exchange and --no-color also render side-by-side cleanly, while --ascii stays stacked.
	noExWide, err := formatPairBanner(uri, pair.Payload{
		Host:        "100.74.16.128",
		SSHPort:     22,
		SSHUser:     "warmdev",
		SSHPin:      payload.SSHPin,
		Platform:    pair.PlatformPOSIX,
		DisplayName: "arch",
	}, "", expiresAt, false, true, 160)
	if err != nil {
		t.Fatalf("formatPairBanner no-exchange wide: %v", err)
	}
	noExLines := strings.Split(strings.TrimSuffix(noExWide, "\n"), "\n")
	if len(noExLines) > qrLines+4 || !strings.Contains(noExWide, "Connection details only (--no-exchange)") {
		t.Fatalf("unexpected no-exchange wide output:\n%s", noExWide)
	}

	asciiWide, err := formatPairBanner(uri, payload, "0.0.0.0:41234", expiresAt, true, false, 200)
	if err != nil {
		t.Fatalf("formatPairBanner ascii wide: %v", err)
	}
	if len(strings.Split(strings.TrimSuffix(asciiWide, "\n"), "\n")) <= qrLines+8 {
		t.Fatalf("expected --ascii to stay stacked even at 200 cols:\n%s", asciiWide)
	}

	if w := terminalWidth(&bytes.Buffer{}); w != 0 {
		t.Fatalf("expected terminalWidth == 0 for non-TTY bytes.Buffer, got %d", w)
	}

	stacked, err := formatPairBanner(uri, payload, "0.0.0.0:41234", expiresAt, false, false, 80)
	if err != nil {
		t.Fatalf("formatPairBanner narrow: %v", err)
	}
	stackedLines := strings.Split(strings.TrimSuffix(stacked, "\n"), "\n")
	if len(stackedLines) <= qrLines+8 {
		t.Fatalf("expected stacked banner (> %d lines) at 80 cols, got %d:\n%s", qrLines+8, len(stackedLines), stacked)
	}
	if !strings.Contains(stacked, "\n  "+uri+"\n") {
		t.Fatalf("stacked banner missing unwrapped URI:\n%s", stacked)
	}
}
