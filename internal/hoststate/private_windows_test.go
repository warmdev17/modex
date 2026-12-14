//go:build windows

package hoststate

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func addAllowedACEForTest(t *testing.T, path string, isDir bool, sidType windows.WELL_KNOWN_SID_TYPE) {
	t.Helper()
	sid, err := windows.CreateWellKnownSid(sidType)
	if err != nil {
		t.Fatalf("CreateWellKnownSid(%d): %v", sidType, err)
	}
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if isDir {
		flags |= windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	h, err := windows.CreateFile(ptr, windows.READ_CONTROL|windows.WRITE_DAC, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		t.Fatalf("CreateFile(%s): %v", path, err)
	}
	defer windows.CloseHandle(h)

	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetSecurityInfo(%s): %v", path, err)
	}
	curDACL, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	entries := []windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.FILE_GENERIC_READ,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
			TrusteeValue: windows.TrusteeValueFromSID(sid),
		},
	}}
	newDACL, err := windows.ACLFromEntries(entries, curDACL)
	if err != nil {
		t.Fatalf("ACLFromEntries: %v", err)
	}
	if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, newDACL, nil); err != nil {
		t.Fatalf("SetSecurityInfo: %v", err)
	}
}

func assertStrictProtectedACL(t *testing.T, path string, isDir bool) {
	t.Helper()
	ids, err := currentWindowsIdentity()
	if err != nil {
		t.Fatal(err)
	}
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if isDir {
		flags |= windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	h, err := windows.CreateFile(ptr, windows.READ_CONTROL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)

	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	ctrl, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	if ctrl&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("%s missing SE_DACL_PROTECTED control bit: %#x", path, ctrl)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(ids.userSID) {
		t.Fatalf("%s owner=%v want %v", path, owner, ids.userSID)
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		t.Fatalf("%s dacl=%v err=%v", path, dacl, err)
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			t.Fatal(err)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !sid.Equals(ids.userSID) && !sid.Equals(ids.systemSID) {
			t.Fatalf("%s unexpected ACE SID %v (want strictly current user or SYSTEM)", path, sid)
		}
	}
}

func TestWindowsPrivateStateAndACLValidation(t *testing.T) {
	root := t.TempDir()
	privDir := filepath.Join(root, "private-state", "nested")
	if err := EnsurePrivateDir(privDir); err != nil {
		t.Fatalf("EnsurePrivateDir: %v", err)
	}
	assertStrictProtectedACL(t, privDir, true)
	if err := Validate(privDir, true); err != nil {
		t.Fatalf("Validate(privDir): %v", err)
	}
	if err := ValidatePrivateDir(privDir, "test state dir"); err != nil {
		t.Fatalf("ValidatePrivateDir(privDir): %v", err)
	}

	privFile := filepath.Join(privDir, "secret.json")
	if err := WritePrivateFileAtomic(privFile, []byte(`{"ok":true}`)); err != nil {
		t.Fatalf("WritePrivateFileAtomic: %v", err)
	}
	assertStrictProtectedACL(t, privFile, false)
	f, err := OpenPrivateFile(privFile, "secret file")
	if err != nil {
		t.Fatalf("OpenPrivateFile: %v", err)
	}
	_ = f.Close()

	// Granting Everyone or BUILTIN\Users must fail closed across Validate/ValidatePrivateDir/OpenPrivateFile,
	// and EnsurePrivateDir must not silently strip unsafe permissions from a pre-existing directory.
	for _, sidType := range []windows.WELL_KNOWN_SID_TYPE{windows.WinWorldSid, windows.WinBuiltinUsersSid} {
		badFile := filepath.Join(root, fmt.Sprintf("bad-file-%d.json", sidType))
		if err := WritePrivateFileAtomic(badFile, []byte("secret")); err != nil {
			t.Fatal(err)
		}
		addAllowedACEForTest(t, badFile, false, sidType)
		if err := Validate(badFile, false); err == nil {
			t.Fatalf("expected file with SID %d to fail Validate", sidType)
		}
		if f, err := OpenPrivateFile(badFile, "secret"); err == nil {
			_ = f.Close()
			t.Fatalf("expected file with SID %d to fail OpenPrivateFile", sidType)
		}
		if f, err := OpenExternalPrivateFile(badFile, "external secret"); err == nil {
			_ = f.Close()
			t.Fatalf("expected file with SID %d to fail OpenExternalPrivateFile", sidType)
		}

		badDir := filepath.Join(root, fmt.Sprintf("bad-dir-%d", sidType))
		if err := EnsurePrivateDir(badDir); err != nil {
			t.Fatal(err)
		}
		addAllowedACEForTest(t, badDir, true, sidType)
		if err := ValidatePrivateDir(badDir, "bad dir"); err == nil {
			t.Fatalf("expected dir with SID %d to fail ValidatePrivateDir", sidType)
		}
		if err := EnsurePrivateDir(badDir); err == nil {
			t.Fatalf("expected EnsurePrivateDir to reject unsafe pre-existing dir with SID %d", sidType)
		}
		if err := ValidateExternalPrivateDir(badDir, "bad external dir"); err == nil {
			t.Fatalf("expected dir with SID %d to fail ValidateExternalPrivateDir", sidType)
		}
	}

	// Missing paths preserve expected error contracts.
	if err := Validate(filepath.Join(root, "does-not-exist"), false); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("expected missing Validate error, got %v", err)
	}
	if _, err := OpenPrivateFile(filepath.Join(root, "does-not-exist"), "secret"); !os.IsNotExist(err) {
		t.Fatalf("expected os.IsNotExist from OpenPrivateFile, got %v", err)
	}
}

func TestWindowsSymlinkRejection(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := WritePrivateFileAtomic(target, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	f, err := OpenRegularNoFollow(target)
	if err != nil {
		t.Fatalf("OpenRegularNoFollow regular file failed: %v", err)
	}
	_ = f.Close()

	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		if os.IsPermission(err) || errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
			t.Skipf("symlinks require developer mode or elevated privilege: %v", err)
		}
		t.Fatal(err)
	}
	if err := Validate(link, false); err == nil {
		t.Fatal("expected symlink to fail Validate")
	}
	if f, err := OpenPrivateFile(link, "secret"); err == nil {
		_ = f.Close()
		t.Fatal("expected symlink to fail OpenPrivateFile")
	}
	if f, err := OpenRegularNoFollow(link); err == nil {
		_ = f.Close()
		t.Fatal("expected symlink to fail OpenRegularNoFollow")
	}
	if err := ValidateUnixSocket(link); err == nil {
		t.Fatal("expected symlink to be rejected by ValidateUnixSocket")
	}
}

func TestWindowsAFUnixSocketValidation(t *testing.T) {
	// AF_UNIX sockets use IO_REPARSE_TAG_AF_UNIX (0x80000023): allowed ONLY by ValidateUnixSocket.
	root := t.TempDir()
	sockDir := filepath.Join(root, "sockdir")
	if err := EnsurePrivateDir(sockDir); err != nil {
		t.Fatal(err)
	}
	sockPath := filepath.Join(sockDir, "codex.sock")
	l, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("net.Listen(unix) on Windows: %v", err)
	}
	defer l.Close()
	if err := ValidateUnixSocket(sockPath); err != nil {
		t.Fatalf("ValidateUnixSocket failed on real AF_UNIX socket: %v", err)
	}
	if err := Validate(sockPath, false); err == nil {
		t.Fatal("expected AF_UNIX socket reparse point to be rejected as a regular state file")
	}
	regular := filepath.Join(sockDir, "regular.txt")
	if err := WritePrivateFileAtomic(regular, []byte("not a socket")); err != nil {
		t.Fatal(err)
	}
	if err := ValidateUnixSocket(regular); err == nil {
		t.Fatal("expected regular file to be rejected by ValidateUnixSocket")
	}
}

func TestWindowsLockFileExAndLegacyGuard(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")

	release, err := Acquire(stateDir)
	if err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	assertStrictProtectedACL(t, stateDir, true)
	assertStrictProtectedACL(t, filepath.Join(stateDir, "owner.lock"), false)

	// Re-acquiring while held must fail immediately.
	if second, err := Acquire(stateDir); err == nil {
		second()
		t.Fatal("expected second Acquire on locked state directory to fail")
	}
	release()

	// Re-acquiring after release succeeds.
	release2, err := Acquire(stateDir)
	if err != nil {
		t.Fatalf("re-Acquire after release failed: %v", err)
	}
	release2()

	// Legacy endpoint.json without owner.lock must refuse recovery.
	legacyDir := filepath.Join(root, "legacy")
	if err := EnsurePrivateDir(legacyDir); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivateFileIfAbsent(filepath.Join(legacyDir, "endpoint.json"), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivateFileIfAbsent(filepath.Join(legacyDir, "endpoint.json"), []byte("{}")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected WritePrivateFileIfAbsent second call os.ErrExist, got %v", err)
	}
	if rel, err := Acquire(legacyDir); err == nil {
		rel()
		t.Fatal("expected Acquire to refuse legacy endpoint without owner.lock")
	}
}

func TestValidateExecutableDirAllowsCreatorOwnerInheritOnlyACE(t *testing.T) {
	root := t.TempDir()
	progDir := filepath.Join(root, "ProgramFilesStyle")
	if err := EnsurePrivateDir(progDir); err != nil {
		t.Fatalf("EnsurePrivateDir: %v", err)
	}
	creatorOwnerSID, err := windows.CreateWellKnownSid(windows.WinCreatorOwnerSid)
	if err != nil {
		t.Fatalf("CreateWellKnownSid(CreatorOwner): %v", err)
	}
	ptr, err := windows.UTF16PtrFromString(progDir)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(ptr, windows.READ_CONTROL|windows.WRITE_DAC, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		_ = windows.CloseHandle(h)
		t.Fatal(err)
	}
	curDACL, _, err := sd.DACL()
	if err != nil {
		_ = windows.CloseHandle(h)
		t.Fatal(err)
	}
	newDACL, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.GENERIC_ALL,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE | windows.INHERIT_ONLY_ACE,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
			TrusteeValue: windows.TrusteeValueFromSID(creatorOwnerSID),
		},
	}}, curDACL)
	if err != nil {
		_ = windows.CloseHandle(h)
		t.Fatal(err)
	}
	err = windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, newDACL, nil)
	_ = windows.CloseHandle(h)
	if err != nil {
		t.Fatalf("SetSecurityInfo: %v", err)
	}

	if err := ValidateExecutablePath(progDir, true); err != nil {
		t.Fatalf("ValidateExecutablePath rejected INHERIT_ONLY_ACE CREATOR OWNER: %v", err)
	}
	addAllowedACEForTest(t, progDir, true, windows.WinBuiltinUsersSid)
	// Non-write read ACE for BUILTIN\Users on executable dirs is allowed; granting write must fail.
	usersSID, err := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := windows.CreateFile(ptr, windows.READ_CONTROL|windows.WRITE_DAC, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	sd2, err := windows.GetSecurityInfo(h2, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		_ = windows.CloseHandle(h2)
		t.Fatal(err)
	}
	curDACL2, _, err := sd2.DACL()
	if err != nil {
		_ = windows.CloseHandle(h2)
		t.Fatal(err)
	}
	badDACL, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.FILE_GENERIC_WRITE,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
			TrusteeValue: windows.TrusteeValueFromSID(usersSID),
		},
	}}, curDACL2)
	if err != nil {
		_ = windows.CloseHandle(h2)
		t.Fatal(err)
	}
	err = windows.SetSecurityInfo(h2, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, badDACL, nil)
	_ = windows.CloseHandle(h2)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateExecutablePath(progDir, true); err == nil {
		t.Fatal("ValidateExecutablePath accepted non-inherit-only Users write ACE")
	}
}
