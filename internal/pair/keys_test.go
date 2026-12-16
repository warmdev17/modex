package pair

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func genPairTestPubKey(t *testing.T) string {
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

func TestUpsertAuthorizedKeyPreservesAndUpdatesIdempotently(t *testing.T) {
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	userKey := genPairTestPubKey(t) + " laptop@user"
	cloudKey := genPairTestPubKey(t) + " # modex-cloud-key:k1"
	authPath := filepath.Join(sshDir, "authorized_keys")
	if err := os.WriteFile(authPath, []byte(userKey+"\n"+cloudKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	phoneKey := genPairTestPubKey(t)
	res1, err := UpsertAuthorizedKey(home, phoneKey+" modex-android", "Pixel 9")
	if err != nil {
		t.Fatalf("UpsertAuthorizedKey #1: %v", err)
	}
	if !strings.HasPrefix(res1.KeyFingerprint, "SHA256:") || !strings.Contains(res1.EntryLine, "# modex-pair:pixel-9:") {
		t.Fatalf("unexpected result: %+v", res1)
	}

	// Re-upserting the same key with a new device label replaces cleanly without duplicates.
	res2, err := UpsertAuthorizedKey(home, phoneKey, "Pixel 9 Pro")
	if err != nil {
		t.Fatalf("UpsertAuthorizedKey #2: %v", err)
	}
	raw, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, userKey) || !strings.Contains(text, cloudKey) {
		t.Fatalf("existing user/cloud keys dropped:\n%s", text)
	}
	if strings.Count(text, phoneKey) != 1 || !strings.Contains(text, res2.EntryLine) {
		t.Fatalf("expected exactly one updated entry for phoneKey:\n%s", text)
	}
}

func TestUpsertAuthorizedKeyCreatesSSHDirAndRejectsOptions(t *testing.T) {
	home := t.TempDir()
	phoneKey := genPairTestPubKey(t)

	if _, err := UpsertAuthorizedKey(home, `command="/bin/sh" `+phoneKey, "phone"); !errors.Is(err, ErrInvalidPublicKey) {
		t.Fatalf("expected ErrInvalidPublicKey for options injection, got %v", err)
	}
	if _, err := UpsertAuthorizedKey(home, phoneKey+"\nextra-line", "phone"); !errors.Is(err, ErrInvalidPublicKey) {
		t.Fatalf("expected ErrInvalidPublicKey for newline injection, got %v", err)
	}
	if _, err := UpsertAuthorizedKey(home, "not-a-key", "phone"); !errors.Is(err, ErrInvalidPublicKey) {
		t.Fatalf("expected ErrInvalidPublicKey for invalid key, got %v", err)
	}

	res, err := UpsertAuthorizedKey(home, phoneKey, "Tablet")
	if err != nil {
		t.Fatalf("UpsertAuthorizedKey creating .ssh: %v", err)
	}
	if _, err := os.Stat(res.AuthorizedKeysPath); err != nil {
		t.Fatalf("expected authorized_keys to exist: %v", err)
	}
}
