package relayclient

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/relayproto"
)

func TestSyncAuthorizedKeysPreservesPairEntries(t *testing.T) {
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	userLine := genTestPubKey(t) + " personal@laptop"
	pairLine := genTestPubKey(t) + " # modex-pair:pixel-9:abcdef01"
	staleCloudLine := genTestPubKey(t) + " # modex-cloud-key:old"
	authPath := filepath.Join(sshDir, "authorized_keys")
	if err := os.WriteFile(authPath, []byte(userLine+"\n"+pairLine+"\n"+staleCloudLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	freshCloudKey := genTestPubKey(t)
	if err := SyncAuthorizedKeys(home, []relayproto.SSHKeySummary{{ID: "new", PublicKey: freshCloudKey}}); err != nil {
		t.Fatalf("SyncAuthorizedKeys: %v", err)
	}
	raw, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, userLine) {
		t.Fatalf("expected user key to survive, got:\n%s", text)
	}
	if !strings.Contains(text, pairLine) {
		t.Fatalf("expected # modex-pair entry to survive cloud key sync, got:\n%s", text)
	}
	if strings.Contains(text, "modex-cloud-key:old") {
		t.Fatalf("expected stale cloud key to be rotated out, got:\n%s", text)
	}
	if !strings.Contains(text, freshCloudKey+" # modex-cloud-key:new") {
		t.Fatalf("expected fresh cloud key to be present, got:\n%s", text)
	}
}

func TestMergeAppendAuthorizedKeyContent(t *testing.T) {
	k1 := genTestPubKey(t)
	k2 := genTestPubKey(t)
	forced := `command="/usr/bin/true" ` + k1 + " forced@box"
	existing := "# header comment\r\n" + k1 + " # modex-pair:old-phone:1111\r\n" + forced + "\r\n"

	// Updating k1 replaces only the optionless match in place, leaving forced and comments intact.
	updated := MergeAppendAuthorizedKeyContent(existing, k1, k1+" # modex-pair:new-phone:1111")
	if count := strings.Count(updated, "modex-pair:new-phone:1111"); count != 1 {
		t.Fatalf("expected 1 updated pair entry, got %d:\n%s", count, updated)
	}
	if strings.Contains(updated, "modex-pair:old-phone:1111") {
		t.Fatalf("expected old optionless pair entry replaced, got:\n%s", updated)
	}
	if !strings.Contains(updated, forced) || !strings.Contains(updated, "# header comment") {
		t.Fatalf("expected forced-command line and comments preserved, got:\n%s", updated)
	}

	// Appending a distinct key preserves both k1 and k2.
	appended := MergeAppendAuthorizedKeyContent(updated, k2, k2+" # modex-pair:tablet:2222")
	if !strings.Contains(appended, k1+" # modex-pair:new-phone:1111") || !strings.Contains(appended, k2+" # modex-pair:tablet:2222") {
		t.Fatalf("expected both pair keys preserved, got:\n%s", appended)
	}
}

func TestCurrentSSHUsernameNonEmpty(t *testing.T) {
	t.Setenv("USER", "tester")
	if got := CurrentSSHUsername(); got == "" {
		t.Fatal("expected non-empty CurrentSSHUsername")
	}
}
