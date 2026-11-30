package acp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestEnvironmentSharesNativeAGYCredentialSelection(t *testing.T) {
	home := t.TempDir()
	for _, setting := range []string{"", "0"} {
		env := []string{"HOME=" + home, "SSH_CONNECTION=host 100 client 22", "KEEP=value"}
		if setting != "" {
			env = append(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE="+setting)
		}
		got := Environment(env)
		if slices.Contains(got, "SSH_CONNECTION=host 100 client 22") || slices.Contains(got, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1") {
			t.Fatalf("native keyring profile forced into headless file storage: %v", got)
		}
		if !slices.Contains(got, "HOME="+home) || !slices.Contains(got, "KEEP=value") {
			t.Fatal("lost unrelated host environment")
		}
		got[0] = "changed"
		if env[0] != "HOME="+home {
			t.Fatal("environment aliases caller storage")
		}
	}
}

func TestEnvironmentPreservesExistingFileLoginAndExplicitStorage(t *testing.T) {
	home := t.TempDir()
	token := filepath.Join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token")
	if err := os.MkdirAll(filepath.Dir(token), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(token, []byte("SYNTHETIC"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, explicit := range []string{"", "1"} {
		env := []string{"HOME=" + home, "SSH_CONNECTION=host 100 client 22"}
		if explicit != "" {
			env = append(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE="+explicit)
		}
		got := Environment(env)
		if !slices.Contains(got, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1") || !slices.Contains(got, "SSH_CONNECTION=host 100 client 22") {
			t.Fatalf("changed existing legacy file profile: %v", got)
		}
	}
	override := Environment([]string{"HOME=" + home, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=0", "SSH_CONNECTION=host 100 client 22"})
	if slices.Contains(override, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1") || slices.Contains(override, "SSH_CONNECTION=host 100 client 22") {
		t.Fatal("explicit native credential storage was ignored")
	}
}
