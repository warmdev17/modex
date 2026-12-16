//go:build windows

package relayclient

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/relayproto"
)

const adminFileAllAccess windows.ACCESS_MASK = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF

func currentUserIsWindowsAdmin() bool {
	adminsSID, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return false
	}
	tok := windows.GetCurrentProcessToken()
	if ok, err := tok.IsMember(adminsSID); err == nil && ok {
		return true
	}
	// Non-elevated UAC tokens keep BUILTIN\Administrators as a deny-only group in TokenGroups;
	// OpenSSH still evaluates full account admin group membership on incoming SSH logins.
	if groups, err := tok.GetTokenGroups(); err == nil && groups != nil {
		for _, g := range groups.AllGroups() {
			if g.Sid != nil && g.Sid.Equals(adminsSID) {
				return true
			}
		}
	}
	if linked, err := tok.GetLinkedToken(); err == nil {
		defer linked.Close()
		if ok, lerr := linked.IsMember(adminsSID); lerr == nil && ok {
			return true
		}
	}
	return false
}

func windowsProgramDataDir() string {
	if pd := strings.TrimSpace(os.Getenv("ProgramData")); pd != "" {
		return pd
	}
	return `C:\ProgramData`
}

func buildAdminOnlySD() (*windows.SECURITY_DESCRIPTOR, *windows.ACL, *windows.SID, error) {
	adminsSID, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return nil, nil, nil, err
	}
	systemSID, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return nil, nil, nil, err
	}
	entries := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: adminFileAllAccess,
			AccessMode:        windows.SET_ACCESS,
			Inheritance:       windows.NO_INHERITANCE,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(adminsSID),
			},
		},
		{
			AccessPermissions: adminFileAllAccess,
			AccessMode:        windows.SET_ACCESS,
			Inheritance:       windows.NO_INHERITANCE,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(systemSID),
			},
		},
	}
	dacl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return nil, nil, nil, err
	}
	sd, err := windows.NewSecurityDescriptor()
	if err != nil {
		return nil, nil, nil, err
	}
	if err := sd.SetOwner(adminsSID, false); err != nil {
		return nil, nil, nil, err
	}
	if err := sd.SetDACL(dacl, true, false); err != nil {
		return nil, nil, nil, err
	}
	if err := sd.SetControl(windows.SE_DACL_PROTECTED, windows.SE_DACL_PROTECTED); err != nil {
		return nil, nil, nil, err
	}
	rel, err := sd.ToSelfRelative()
	if err != nil {
		return nil, nil, nil, err
	}
	return rel, dacl, adminsSID, nil
}

func writeWindowsAdminAuthorizedKeys(path, content string) error {
	sd, dacl, adminsSID, err := buildAdminOnlySD()
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	var randBytes [8]byte
	if _, err := rand.Read(randBytes[:]); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.modex.tmp-%s", path, hex.EncodeToString(randBytes[:]))
	tmpPtr, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	targetPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(
		tmpPtr,
		windows.GENERIC_WRITE|windows.READ_CONTROL|windows.WRITE_DAC|windows.WRITE_OWNER,
		0,
		sa,
		windows.CREATE_NEW,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return err
	}
	cleanup := func() { _ = windows.DeleteFile(tmpPtr) }
	if err := windows.SetSecurityInfo(
		h,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		adminsSID,
		nil,
		dacl,
		nil,
	); err != nil {
		_ = windows.CloseHandle(h)
		cleanup()
		return err
	}
	f := os.NewFile(uintptr(h), tmp)
	_, werr := io.WriteString(f, content)
	ferr := windows.FlushFileBuffers(h)
	cerr := f.Close()
	if werr != nil || ferr != nil || cerr != nil {
		cleanup()
		if werr != nil {
			return werr
		}
		if ferr != nil {
			return ferr
		}
		return cerr
	}
	if err := windows.MoveFileEx(tmpPtr, targetPtr, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		cleanup()
		return err
	}
	return nil
}

func updateWindowsAdminAuthorizedKeys(entries []string, merge func(existing string) string) []string {
	if len(entries) == 0 || !currentUserIsWindowsAdmin() {
		return nil
	}
	sshRoot := filepath.Join(windowsProgramDataDir(), "ssh")
	sshdCfgPath := filepath.Join(sshRoot, "sshd_config")
	rawCfg, err := os.ReadFile(sshdCfgPath)
	if err != nil || !hasAdminAuthorizedKeysRule(string(rawCfg)) {
		return nil
	}
	adminKeysPath := filepath.Join(sshRoot, "administrators_authorized_keys")
	psSnippet := formatWindowsAdminKeysPowerShellSnippet(entries)
	elevatedHint := fmt.Sprintf(
		"Windows OpenSSH reads %s for Administrator accounts when sshd_config enables 'Match Group administrators', which requires an elevated shell to update. Run this in an Administrator PowerShell (or comment out 'Match Group administrators' in %s and restart sshd):\n  %s",
		adminKeysPath,
		sshdCfgPath,
		psSnippet,
	)

	var existing string
	if f, err := hoststate.OpenExternalPrivateFile(adminKeysPath, "administrators_authorized_keys"); err == nil {
		raw, readErr := io.ReadAll(io.LimitReader(f, 4<<20))
		_ = f.Close()
		if readErr != nil {
			return []string{fmt.Sprintf("Could not read %s cleanly (%v); left untouched.\n  %s", adminKeysPath, readErr, elevatedHint)}
		}
		existing = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		if errors.Is(err, os.ErrPermission) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return []string{elevatedHint}
		}
		return []string{fmt.Sprintf("Skipped updating %s because its existing file permissions or reparse type failed safety verification (%v). Fix or update manually:\n  %s", adminKeysPath, err, elevatedHint)}
	}

	content := merge(existing)
	if err := writeWindowsAdminAuthorizedKeys(adminKeysPath, content); err == nil {
		return nil
	}
	return []string{elevatedHint}
}

func syncWindowsAdminAuthorizedKeys(keys []relayproto.SSHKeySummary) []string {
	entries := formatAuthorizedKeyEntries(keys)
	return updateWindowsAdminAuthorizedKeys(entries, func(existing string) string {
		return mergeAuthorizedKeysContent(existing, keys)
	})
}

// AppendWindowsAdminAuthorizedKey preserves existing administrators_authorized_keys lines
// and inserts/updates a single paired public key line when sshd_config uses Match Group administrators.
func AppendWindowsAdminAuthorizedKey(canonicalKey, commentLine string) []string {
	canonicalKey = strings.TrimSpace(canonicalKey)
	commentLine = strings.TrimSpace(commentLine)
	if canonicalKey == "" || commentLine == "" || strings.ContainsAny(commentLine, "\r\n\x00") {
		return nil
	}
	return updateWindowsAdminAuthorizedKeys([]string{commentLine}, func(existing string) string {
		return MergeAppendAuthorizedKeyContent(existing, canonicalKey, commentLine)
	})
}
