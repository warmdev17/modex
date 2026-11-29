package relayclient

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/relayproto"
)

const modexKeyMarker = "# modex-cloud-key:"

// SyncAuthorizedKeys atomically updates ONLY Modex-managed lines (tagged with
// "# modex-cloud-key:<id>") inside <homeDir>/.ssh/authorized_keys, preserving
// all existing user entries verbatim.
func SyncAuthorizedKeys(homeDir string, keys []relayproto.SSHKeySummary) error {
	homeDir = strings.TrimSpace(homeDir)
	if homeDir == "" {
		return errors.New("home directory is required")
	}
	sshDir := filepath.Join(homeDir, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		return err
	}
	authPath := filepath.Join(sshDir, "authorized_keys")

	var preserved []string
	if raw, err := os.ReadFile(authPath); err == nil {
		for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			if strings.Contains(trimmed, modexKeyMarker) {
				continue
			}
			preserved = append(preserved, line)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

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

	all := append(preserved, managed...)
	content := ""
	if len(all) > 0 {
		content = strings.Join(all, "\n") + "\n"
	}

	tmp := authPath + ".modex.tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, authPath)
}
