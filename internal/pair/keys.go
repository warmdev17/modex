package pair

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/relayclient"
)

// PairKeyMarker tags SSH authorized_keys lines inserted by `modex pair`.
const PairKeyMarker = "# modex-pair:"

// ErrInvalidPublicKey indicates the submitted SSH public key failed validation.
var ErrInvalidPublicKey = errors.New("invalid SSH public key")

// KeyInstallResult summarizes an authorized_keys installation on the host.
type KeyInstallResult struct {
	AuthorizedKeysPath string   `json:"authorized_keys_path"`
	KeyFingerprint     string   `json:"key_fingerprint"`
	CanonicalKey       string   `json:"canonical_key"`
	EntryLine          string   `json:"entry_line"`
	Warnings           []string `json:"warnings,omitempty"`
}

// UpsertAuthorizedKey validates rawPublicKey, appends or updates a `# modex-pair:` line inside
// `<homeDir>/.ssh/authorized_keys` preserving all existing user and cloud keys, and handles
// Windows OpenSSH administrators_authorized_keys when required.
func UpsertAuthorizedKey(homeDir, rawPublicKey, deviceName string) (KeyInstallResult, error) {
	homeDir = strings.TrimSpace(homeDir)
	if homeDir == "" {
		return KeyInstallResult{}, errors.New("home directory is required")
	}
	rawKey := strings.TrimSpace(rawPublicKey)
	if rawKey == "" || len(rawKey) > 16*1024 || strings.ContainsAny(rawKey, "\r\n\x00") {
		return KeyInstallResult{}, fmt.Errorf("%w: must be a single non-empty key line", ErrInvalidPublicKey)
	}
	pub, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(rawKey))
	if err != nil || len(options) > 0 || len(strings.TrimSpace(string(rest))) > 0 {
		return KeyInstallResult{}, fmt.Errorf("%w: unsupported or malformed SSH key entry", ErrInvalidPublicKey)
	}
	if pub.Type() != ssh.KeyAlgoED25519 && pub.Type() != ssh.KeyAlgoRSA {
		return KeyInstallResult{}, fmt.Errorf("%w: only ssh-ed25519 and ssh-rsa are accepted", ErrInvalidPublicKey)
	}

	canonical := pub.Type() + " " + base64.StdEncoding.EncodeToString(pub.Marshal())
	fp := ssh.FingerprintSHA256(pub)
	tag := fmt.Sprintf("%s%s:%s", PairKeyMarker, sanitizeDeviceSlug(deviceName), shortFingerprintSuffix(fp))
	entryLine := canonical + " " + tag

	sshDir := filepath.Join(homeDir, ".ssh")
	if _, err := os.Lstat(sshDir); err == nil {
		if err := hoststate.ValidateExternalPrivateDir(sshDir, ".ssh directory"); err != nil {
			return KeyInstallResult{}, err
		}
	} else if os.IsNotExist(err) {
		if err := hoststate.EnsurePrivateDir(sshDir); err != nil {
			return KeyInstallResult{}, err
		}
	} else {
		return KeyInstallResult{}, err
	}

	authPath := filepath.Join(sshDir, "authorized_keys")
	var existing string
	if f, err := hoststate.OpenExternalPrivateFile(authPath, "authorized_keys"); err == nil {
		raw, readErr := io.ReadAll(io.LimitReader(f, 4<<20))
		_ = f.Close()
		if readErr != nil {
			return KeyInstallResult{}, readErr
		}
		existing = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return KeyInstallResult{}, err
	}

	updated := relayclient.MergeAppendAuthorizedKeyContent(existing, canonical, entryLine)
	if err := hoststate.WritePrivateFileAtomic(authPath, []byte(updated)); err != nil {
		return KeyInstallResult{}, err
	}

	warnings := relayclient.AppendWindowsAdminAuthorizedKey(canonical, entryLine)
	return KeyInstallResult{
		AuthorizedKeysPath: authPath,
		KeyFingerprint:     fp,
		CanonicalKey:       canonical,
		EntryLine:          entryLine,
		Warnings:           warnings,
	}, nil
}

func sanitizeDeviceSlug(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
		if b.Len() >= 24 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-._")
	if slug == "" {
		return "android"
	}
	return strings.ToLower(slug)
}

func shortFingerprintSuffix(fp string) string {
	trimmed := strings.TrimPrefix(strings.TrimSpace(fp), "SHA256:")
	var b strings.Builder
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			if b.Len() >= 8 {
				break
			}
		}
	}
	if b.Len() == 0 {
		return "key"
	}
	return b.String()
}
