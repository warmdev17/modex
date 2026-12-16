package pair

import (
	"net/url"
	"strings"
	"testing"
)

func testSHA256Pin(ch string) string {
	return "SHA256:" + strings.Repeat(ch, 43)
}

func TestPayloadEncodeDecodeRoundTrip(t *testing.T) {
	token, err := GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	if len(token) != 32 {
		t.Fatalf("expected 32-char token, got %d (%q)", len(token), token)
	}

	orig := Payload{
		Host:        "100.80.1.2",
		Alternates:  []string{"192.168.1.50", "[2001:db8::42]", "100.80.1.2"},
		SSHPort:     2222,
		SSHUser:     "warmdev",
		SSHPin:      testSHA256Pin("A"),
		Platform:    PlatformWin,
		DisplayName: "Workstation",
		HostBinary:  `C:\Users\warmdev\bin\modex-host.exe`,
		StateDir:    `C:\Users\warmdev\.modex`,
		PairPort:    49152,
		TLSPin:      "SHA256:AbCd+/0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ0",
		Token:       token,
	}

	uri, err := orig.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !strings.HasPrefix(uri, "modex://pair/v1?") {
		t.Fatalf("unexpected URI prefix: %s", uri)
	}
	if !strings.Contains(uri, "tp=SHA256%3AAbCd%2B%2F") {
		t.Fatalf("expected percent-encoded base64 pin in URI: %s", uri)
	}

	parsed, err := Parse(uri)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.Host != "100.80.1.2" {
		t.Fatalf("host mismatch: %q", parsed.Host)
	}
	if len(parsed.Alternates) != 2 || parsed.Alternates[0] != "192.168.1.50" || parsed.Alternates[1] != "2001:db8::42" {
		t.Fatalf("alternates mismatch: %#v", parsed.Alternates)
	}
	if parsed.SSHPort != 2222 || parsed.SSHUser != "warmdev" || parsed.SSHPin != orig.SSHPin {
		t.Fatalf("SSH fields mismatch: %+v", parsed)
	}
	if parsed.Platform != PlatformWin || parsed.DisplayName != "Workstation" {
		t.Fatalf("metadata mismatch: %+v", parsed)
	}
	if parsed.HostBinary != orig.HostBinary || parsed.StateDir != orig.StateDir {
		t.Fatalf("path fields mismatch: %+v", parsed)
	}
	if !parsed.SupportsExchange() || parsed.PairPort != 49152 || parsed.TLSPin != orig.TLSPin || parsed.Token != token {
		t.Fatalf("exchange fields mismatch: %+v", parsed)
	}
}

func TestPayloadOmitsDefaultsAndAllowsNoExchange(t *testing.T) {
	orig := Payload{
		Host:    "192.168.1.10",
		SSHUser: "alice",
		SSHPin:  testSHA256Pin("B"),
	}
	uri, err := orig.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	u, err := url.Parse(uri)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	for _, omitted := range []string{"p", "os", "ep", "tp", "t", "addrs", "b", "s", "n"} {
		if q.Has(omitted) {
			t.Fatalf("expected default/empty query param %q omitted in %s", omitted, uri)
		}
	}
	parsed, err := Parse(uri)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.SSHPort != DefaultSSHPort || parsed.Platform != PlatformPOSIX || parsed.SupportsExchange() {
		t.Fatalf("unexpected normalized defaults: %+v", parsed)
	}
}

func TestPayloadRejectsPrivateKeysAndInvalidInputs(t *testing.T) {
	validBase := Payload{
		Host:    "192.168.1.20",
		SSHUser: "alice",
		SSHPin:  testSHA256Pin("C"),
	}
	validURI, err := validBase.Encode()
	if err != nil {
		t.Fatal(err)
	}

	invalidURIs := []string{
		"",
		"https://example.com/pair",
		"modex://pair/v2?h=1.2.3.4&u=a&k=" + testSHA256Pin("C"),
		validURI + "&key=-----BEGIN+OPENSSH+PRIVATE+KEY-----",
		validURI + "&extra=-----BEGIN+OPENSSH+PRIVATE+KEY-----",
		validURI + "&extra=-----BEGIN%20RSA%20PRIVATE%20KEY-----",
		validURI + "&private_key=secret",
		validURI + "&passphrase=oops",
		validURI + "&ep=8080", // half-populated exchange
		validURI + "&ep=8080&tp=" + url.QueryEscape(testSHA256Pin("D")) + "&t=short",
		strings.Replace(validURI, url.QueryEscape(testSHA256Pin("C")), "SHA256:bad", 1),
		validURI + "&b=relative/path",
		validURI + "&s=/tmp/bad%0Anext",
	}
	for _, raw := range invalidURIs {
		if _, err := Parse(raw); err == nil {
			t.Fatalf("expected Parse failure for %q", raw)
		}
	}

	if _, err := (Payload{
		Host:        "192.168.1.1",
		SSHUser:     "alice",
		SSHPin:      testSHA256Pin("E"),
		DisplayName: "-----BEGIN OPENSSH PRIVATE KEY-----",
	}).Encode(); err == nil {
		t.Fatal("expected Encode to refuse private key marker")
	}

	if _, err := (Payload{
		Host:       "192.168.1.1",
		SSHUser:    "alice",
		SSHPin:     testSHA256Pin("E"),
		Platform:   PlatformWin,
		HostBinary: `C:\Users\alice\bad|cmd.exe`,
	}).Encode(); err == nil {
		t.Fatal("expected Encode to reject unsafe Windows shell chars")
	}
}
