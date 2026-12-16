package pair

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/relayproto"
)

func pinnedTestClient(pin string) *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify:    true,
				VerifyPeerCertificate: relayproto.VerifyPinnedCert(pin),
				MinVersion:            tls.VersionTLS12,
			},
		},
	}
}

func TestServerSingleUsePinnedExchangeAndReplayProtection(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	sshPin := testSHA256Pin("F")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	srv, err := StartServer(ctx, ServerConfig{
		Payload: Payload{
			Host:        "127.0.0.1",
			SSHPort:     22,
			SSHUser:     "warmdev",
			SSHPin:      sshPin,
			Platform:    PlatformPOSIX,
			DisplayName: "DevBox",
		},
		BindHost: "127.0.0.1",
		TTL:      30 * time.Second,
		HomeDir:  home,
	})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer srv.Close()

	p := srv.Payload()
	if !p.SupportsExchange() || p.PairPort <= 0 || !relayproto.ValidTLSPin(p.TLSPin) {
		t.Fatalf("expected populated exchange payload, got %+v", p)
	}
	uri, err := srv.URI()
	if err != nil {
		t.Fatalf("URI: %v", err)
	}
	if _, err := Parse(uri); err != nil {
		t.Fatalf("Parse server URI: %v", err)
	}

	endpoint := "https://" + srv.ListenAddr().String() + "/v1/pair"
	pubKey := genPairTestPubKey(t)

	// Wrong TLS pin must fail TLS verification before reaching handler.
	wrongTLS := pinnedTestClient(testSHA256Pin("Z"))
	if _, err := wrongTLS.Post(endpoint, "application/json", strings.NewReader(`{}`)); err == nil {
		t.Fatal("expected TLS pin mismatch to fail")
	}

	// Wrong token returns 401.
	client := pinnedTestClient(p.TLSPin)
	badBody, _ := json.Marshal(pairRequest{Token: "wrong-token-value", PublicKey: pubKey, DeviceName: "Phone"})
	resp, err := client.Post(endpoint, "application/json", bytes.NewReader(badBody))
	if err != nil {
		t.Fatalf("POST wrong token: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong token, got %d", resp.StatusCode)
	}

	// GET returns 405 Method Not Allowed.
	getResp, err := client.Get(endpoint)
	if err != nil {
		t.Fatalf("GET /v1/pair: %v", err)
	}
	getResp.Body.Close()
	if getResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET, got %d", getResp.StatusCode)
	}

	// Valid pairing request installs key and returns 200 OK.
	okBody, _ := json.Marshal(pairRequest{Token: p.Token, PublicKey: pubKey, DeviceName: "My Phone"})
	okResp, err := client.Post(endpoint, "application/json", bytes.NewReader(okBody))
	if err != nil {
		t.Fatalf("POST valid pair: %v", err)
	}
	var parsedResp pairResponse
	if err := json.NewDecoder(okResp.Body).Decode(&parsedResp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK || !parsedResp.OK || parsedResp.SSHPin != sshPin || !strings.HasPrefix(parsedResp.KeyFingerprint, "SHA256:") {
		t.Fatalf("unexpected success response (%d): %+v", okResp.StatusCode, parsedResp)
	}

	res, err := srv.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if res.KeyFingerprint != parsedResp.KeyFingerprint || res.DeviceName != "My Phone" {
		t.Fatalf("unexpected Wait result: %+v", res)
	}

	rawAuth, err := os.ReadFile(filepath.Join(home, ".ssh", "authorized_keys"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawAuth), pubKey+" # modex-pair:my-phone:") {
		t.Fatalf("authorized_keys missing paired key:\n%s", string(rawAuth))
	}

	// Replay after pairing must fail (410 Gone if racing before close, or connection closed).
	if replayResp, err := client.Post(endpoint, "application/json", bytes.NewReader(okBody)); err == nil {
		replayResp.Body.Close()
		if replayResp.StatusCode != http.StatusGone {
			t.Fatalf("expected 410 Gone or closed connection on replay, got %d", replayResp.StatusCode)
		}
	}
}

func TestServerExpiresAndAbortsOnTooManyInvalidAttempts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	expSrv, err := StartServer(ctx, ServerConfig{
		Payload: Payload{
			Host:    "127.0.0.1",
			SSHUser: "alice",
			SSHPin:  testSHA256Pin("G"),
		},
		BindHost: "127.0.0.1",
		TTL:      60 * time.Millisecond,
		HomeDir:  t.TempDir(),
	})
	if err != nil {
		t.Fatalf("StartServer TTL: %v", err)
	}
	defer expSrv.Close()
	if _, err := expSrv.Wait(ctx); !errors.Is(err, ErrExpired) {
		t.Fatalf("expected ErrExpired, got %v", err)
	}

	bruteSrv, err := StartServer(ctx, ServerConfig{
		Payload: Payload{
			Host:    "127.0.0.1",
			SSHUser: "alice",
			SSHPin:  testSHA256Pin("H"),
		},
		BindHost: "127.0.0.1",
		TTL:      15 * time.Second,
		HomeDir:  t.TempDir(),
	})
	if err != nil {
		t.Fatalf("StartServer brute: %v", err)
	}
	defer bruteSrv.Close()

	client := pinnedTestClient(bruteSrv.Payload().TLSPin)
	endpoint := "https://" + bruteSrv.ListenAddr().String() + "/v1/pair"
	pubKey := genPairTestPubKey(t)
	badBody, _ := json.Marshal(pairRequest{Token: "bad-token-attempt", PublicKey: pubKey})
	for i := 0; i < maxFailedAttempts; i++ {
		if resp, err := client.Post(endpoint, "application/json", bytes.NewReader(badBody)); err == nil {
			resp.Body.Close()
		}
	}
	if _, err := bruteSrv.Wait(ctx); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("expected ErrTooManyAttempts, got %v", err)
	}
}

func TestServerTTLDoesNotSplitCommittedInstallKey(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	inInstall := make(chan struct{})
	releaseInstall := make(chan struct{})
	pubKey := genPairTestPubKey(t)

	srv, err := StartServer(ctx, ServerConfig{
		Payload: Payload{
			Host:    "127.0.0.1",
			SSHUser: "alice",
			SSHPin:  testSHA256Pin("J"),
		},
		BindHost: "127.0.0.1",
		TTL:      80 * time.Millisecond,
		InstallKey: func(rawPublicKey, deviceName string) (KeyInstallResult, error) {
			close(inInstall)
			<-releaseInstall
			return KeyInstallResult{
				AuthorizedKeysPath: "/tmp/authorized_keys",
				KeyFingerprint:     testSHA256Pin("K"),
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer srv.Close()

	p := srv.Payload()
	client := pinnedTestClient(p.TLSPin)
	endpoint := "https://" + srv.ListenAddr().String() + "/v1/pair"
	okBody, _ := json.Marshal(pairRequest{Token: p.Token, PublicKey: pubKey, DeviceName: "Phone"})

	type httpOutcome struct {
		status int
		err    error
	}
	respCh := make(chan httpOutcome, 1)
	go func() {
		resp, err := client.Post(endpoint, "application/json", bytes.NewReader(okBody))
		if err != nil {
			respCh <- httpOutcome{err: err}
			return
		}
		resp.Body.Close()
		respCh <- httpOutcome{status: resp.StatusCode}
	}()

	<-inInstall
	// Hold install past the 80ms TTL, then let commit complete.
	time.Sleep(140 * time.Millisecond)
	close(releaseInstall)

	out := <-respCh
	if out.err != nil || out.status != http.StatusOK {
		t.Fatalf("expected committed key install to complete with 200 OK instead of split 410 Gone, got status=%d err=%v", out.status, out.err)
	}
	if _, err := srv.Wait(ctx); err != nil {
		t.Fatalf("expected clean nil Wait result, got %v", err)
	}
}
