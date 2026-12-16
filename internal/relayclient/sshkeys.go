package relayclient

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/relayproto"
)

const modexKeyMarker = "# modex-cloud-key:"

func formatAuthorizedKeyEntries(keys []relayproto.SSHKeySummary) []string {
	sorted := append([]relayproto.SSHKeySummary(nil), keys...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })

	var managed []string
	seen := map[string]struct{}{}
	for _, k := range sorted {
		id := strings.TrimSpace(k.ID)
		if id == "" || strings.ContainsAny(id, " \t\r\n\x00") {
			continue
		}
		rawKey := strings.TrimSpace(k.PublicKey)
		if rawKey == "" || strings.ContainsAny(rawKey, "\r\n\x00") {
			continue
		}
		pub, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(rawKey))
		if err != nil || len(options) > 0 || len(strings.TrimSpace(string(rest))) > 0 {
			continue
		}
		if pub.Type() != ssh.KeyAlgoED25519 && pub.Type() != ssh.KeyAlgoRSA {
			continue
		}
		canonical := pub.Type() + " " + base64.StdEncoding.EncodeToString(pub.Marshal())
		if _, dup := seen[canonical]; dup {
			continue
		}
		seen[canonical] = struct{}{}
		managed = append(managed, canonical+" "+modexKeyMarker+id)
	}
	return managed
}

func formatWindowsAdminKeysPowerShellSnippet(entries []string) string {
	quotedLines := make([]string, len(entries))
	for i, line := range entries {
		quotedLines[i] = "'" + strings.ReplaceAll(line, "'", "''") + "'"
	}
	return fmt.Sprintf(
		`Add-Content -Path "$env:ProgramData\ssh\administrators_authorized_keys" -Value @(%s); icacls.exe "$env:ProgramData\ssh\administrators_authorized_keys" /inheritance:r /grant "Administrators:F" /grant "SYSTEM:F"`,
		strings.Join(quotedLines, ", "),
	)
}

func mergeAuthorizedKeysContent(existing string, keys []relayproto.SSHKeySummary) string {
	var preserved []string
	for _, line := range strings.Split(strings.ReplaceAll(existing, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.Contains(trimmed, modexKeyMarker) {
			continue
		}
		preserved = append(preserved, line)
	}
	all := append(preserved, formatAuthorizedKeyEntries(keys)...)
	if len(all) == 0 {
		return ""
	}
	return strings.Join(all, "\n") + "\n"
}

// MergeAppendAuthorizedKeyContent preserves all existing authorized_keys lines
// (including user keys, "# modex-cloud-key:", and other "# modex-pair:" entries),
// replacing any optionless entry matching canonicalKey in place or appending entryLine.
func MergeAppendAuthorizedKeyContent(existing, canonicalKey, entryLine string) string {
	canonicalKey = strings.TrimSpace(canonicalKey)
	entryLine = strings.TrimSpace(entryLine)
	var lines []string
	replaced := false
	for _, rawLine := range strings.Split(strings.ReplaceAll(existing, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			continue
		}
		if canonicalKey != "" {
			if pub, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(trimmed)); err == nil && len(options) == 0 && len(strings.TrimSpace(string(rest))) == 0 {
				lineCanonical := pub.Type() + " " + base64.StdEncoding.EncodeToString(pub.Marshal())
				if lineCanonical == canonicalKey {
					if !replaced && entryLine != "" {
						lines = append(lines, entryLine)
						replaced = true
					}
					continue
				}
			}
		}
		lines = append(lines, rawLine)
	}
	if !replaced && entryLine != "" {
		lines = append(lines, entryLine)
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// HasAdminAuthorizedKeysRule reports whether sshd_config routes Administrators group SSH keys to administrators_authorized_keys.
func HasAdminAuthorizedKeysRule(sshdConfig string) bool {
	for _, rawLine := range strings.Split(strings.ReplaceAll(sshdConfig, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.Contains(strings.ToLower(line), "administrators_authorized_keys") {
			return true
		}
	}
	return false
}

func hasAdminAuthorizedKeysRule(sshdConfig string) bool {
	return HasAdminAuthorizedKeysRule(sshdConfig)
}

// SyncAuthorizedKeys atomically updates ONLY Modex-managed lines (tagged with
// "# modex-cloud-key:<id>") inside <homeDir>/.ssh/authorized_keys, preserving
// all existing user entries verbatim.
func SyncAuthorizedKeys(homeDir string, keys []relayproto.SSHKeySummary) error {
	homeDir = strings.TrimSpace(homeDir)
	if homeDir == "" {
		return errors.New("home directory is required")
	}
	sshDir := filepath.Join(homeDir, ".ssh")
	if _, err := os.Lstat(sshDir); err == nil {
		if err := hoststate.ValidateExternalPrivateDir(sshDir, ".ssh directory"); err != nil {
			return err
		}
	} else if os.IsNotExist(err) {
		if err := hoststate.EnsurePrivateDir(sshDir); err != nil {
			return err
		}
	} else {
		return err
	}
	authPath := filepath.Join(sshDir, "authorized_keys")

	var existing string
	if f, err := hoststate.OpenExternalPrivateFile(authPath, "authorized_keys"); err == nil {
		raw, readErr := io.ReadAll(io.LimitReader(f, 4<<20))
		_ = f.Close()
		if readErr != nil {
			return readErr
		}
		existing = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	content := mergeAuthorizedKeysContent(existing, keys)
	return hoststate.WritePrivateFileAtomic(authPath, []byte(content))
}
