package relayproto

import (
	"bytes"
	"testing"
)

func TestFrameEncodeDecode(t *testing.T) {
	orig := Frame{
		Type:     FrameData,
		StreamID: 0x01020304,
		Payload:  []byte("encrypted-ssh-payload"),
	}
	raw, err := Encode(orig)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	got, err := Decode(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Type != orig.Type || got.StreamID != orig.StreamID || !bytes.Equal(got.Payload, orig.Payload) {
		t.Fatalf("roundtrip mismatch: got %+v want %+v", got, orig)
	}
	authFrame := Frame{Type: FrameAuthorizedKeys, Payload: []byte(`{"keys":[]}`)}
	authRaw, err := Encode(authFrame)
	if err != nil {
		t.Fatalf("encode authorized keys: %v", err)
	}
	authGot, err := Decode(authRaw)
	if err != nil || authGot.Type != FrameAuthorizedKeys {
		t.Fatalf("decode authorized keys: got=%+v err=%v", authGot, err)
	}
	if p := PlanEntitlements(PlanBasic); p.Tier != PlanBasic || p.MaxConcurrentAgents != 1 || !p.MultiAgentOrchestration || p.ManagedCloudHosts {
		t.Fatalf("unexpected basic entitlements: %+v", p)
	}
	if p := PlanEntitlements(PlanPlus); p.Tier != PlanPlus || p.MaxConcurrentAgents != 5 || !p.MultiAgentOrchestration || p.ManagedCloudHosts {
		t.Fatalf("unexpected plus entitlements: %+v", p)
	}
	if p := PlanEntitlements(PlanTier("pro")); p.Tier != PlanPlus || p.MaxConcurrentAgents != 5 || !p.MultiAgentOrchestration || p.ManagedCloudHosts {
		t.Fatalf("unexpected legacy pro normalization: %+v", p)
	}
}

func TestFrameValidation(t *testing.T) {
	if _, err := Decode([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected truncated frame error")
	}
	if _, err := Decode([]byte{0x99, 0, 0, 0, 1}); err == nil {
		t.Fatal("expected unknown frame type error")
	}
	if _, err := Encode(Frame{Type: FrameData, StreamID: 1, Payload: make([]byte, MaxPayload+1)}); err == nil {
		t.Fatal("expected oversize payload error")
	}
}

func TestSelectBestPOP(t *testing.T) {
	pops := []RelayPOP{
		{ID: "sgp-1", WSURL: "wss://sgp.example", Healthy: true},
		{ID: "vn-1", WSURL: "wss://vn.example", Healthy: true},
		{ID: "us-1", WSURL: "wss://us.example", Healthy: false},
	}

	best, ok := SelectBestPOP(
		map[string]int{"sgp-1": 40, "vn-1": 15},
		map[string]int{"sgp-1": 35, "vn-1": 10},
		"sgp-1",
		pops,
	)
	if !ok || best.ID != "vn-1" {
		t.Fatalf("expected vn-1, got %+v ok=%v", best, ok)
	}

	// Home POP wins within 10ms hysteresis to keep 0-handshake multiplexing.
	best, ok = SelectBestPOP(
		map[string]int{"sgp-1": 22, "vn-1": 20},
		map[string]int{"sgp-1": 20, "vn-1": 18},
		"sgp-1",
		pops,
	)
	if !ok || best.ID != "sgp-1" {
		t.Fatalf("expected home POP sgp-1 tie-break, got %+v ok=%v", best, ok)
	}
}

func TestVerifyPinnedCert(t *testing.T) {
	cert := []byte("fake-der-certificate")
	pin := CertFingerprint(cert)
	if !ValidTLSPin(pin) {
		t.Fatalf("generated pin %q failed validation", pin)
	}
	if err := VerifyPinnedCert(pin)([][]byte{cert}, nil); err != nil {
		t.Fatalf("expected valid pin match: %v", err)
	}
	if err := VerifyPinnedCert(pin)([][]byte{[]byte("other-cert")}, nil); err == nil {
		t.Fatal("expected pin mismatch error")
	}
}
