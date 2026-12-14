//go:build windows

package hoststate

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	fileAllAccess       windows.ACCESS_MASK = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF
	fileDeleteChild     windows.ACCESS_MASK = 0x00000040
	ioReparseTagAFUnix  uint32              = 0xA0000023
	trustedInstallerSID string              = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
)

type fileAttributeTagInfo struct {
	FileAttributes uint32
	ReparseTag     uint32
}

type tokenOwnerInfo struct {
	Owner *windows.SID
}

type windowsIdentity struct {
	userSID             *windows.SID
	tokenOwnerSID       *windows.SID
	systemSID           *windows.SID
	adminsSID           *windows.SID
	trustedInstallerSID *windows.SID
}

func currentWindowsIdentity() (*windowsIdentity, error) {
	tok := windows.GetCurrentProcessToken()
	tu, err := tok.GetTokenUser()
	if err != nil || tu == nil || tu.User.Sid == nil {
		return nil, fmt.Errorf("query process user SID: %w", err)
	}
	userSID, err := tu.User.Sid.Copy()
	if err != nil {
		return nil, err
	}
	tokenOwnerSID := userSID
	buf := make([]byte, 256)
	var retLen uint32
	if err := windows.GetTokenInformation(tok, windows.TokenOwner, &buf[0], uint32(len(buf)), &retLen); err == nil {
		if to := (*tokenOwnerInfo)(unsafe.Pointer(&buf[0])); to != nil && to.Owner != nil {
			if cp, cpErr := to.Owner.Copy(); cpErr == nil {
				tokenOwnerSID = cp
			}
		}
	} else if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) && retLen > 0 {
		buf = make([]byte, retLen)
		if err2 := windows.GetTokenInformation(tok, windows.TokenOwner, &buf[0], uint32(len(buf)), &retLen); err2 == nil {
			if to := (*tokenOwnerInfo)(unsafe.Pointer(&buf[0])); to != nil && to.Owner != nil {
				if cp, cpErr := to.Owner.Copy(); cpErr == nil {
					tokenOwnerSID = cp
				}
			}
		}
	}
	systemSID, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return nil, err
	}
	adminsSID, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return nil, err
	}
	tiSID, _ := windows.StringToSid(trustedInstallerSID)
	return &windowsIdentity{
		userSID:             userSID,
		tokenOwnerSID:       tokenOwnerSID,
		systemSID:           systemSID,
		adminsSID:           adminsSID,
		trustedInstallerSID: tiSID,
	}, nil
}

func buildPrivateSD(ids *windowsIdentity, isDir bool) (*windows.SECURITY_DESCRIPTOR, *windows.ACL, error) {
	var inherit uint32 = windows.NO_INHERITANCE
	if isDir {
		inherit = windows.CONTAINER_INHERIT_ACE | windows.OBJECT_INHERIT_ACE
	}
	entries := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: fileAllAccess,
			AccessMode:        windows.SET_ACCESS,
			Inheritance:       inherit,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_USER,
				TrusteeValue: windows.TrusteeValueFromSID(ids.userSID),
			},
		},
	}
	if !ids.systemSID.Equals(ids.userSID) {
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: fileAllAccess,
			AccessMode:        windows.SET_ACCESS,
			Inheritance:       inherit,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(ids.systemSID),
			},
		})
	}
	dacl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return nil, nil, err
	}
	sd, err := windows.NewSecurityDescriptor()
	if err != nil {
		return nil, nil, err
	}
	if err := sd.SetOwner(ids.userSID, false); err != nil {
		return nil, nil, err
	}
	if err := sd.SetDACL(dacl, true, false); err != nil {
		return nil, nil, err
	}
	if err := sd.SetControl(windows.SE_DACL_PROTECTED, windows.SE_DACL_PROTECTED); err != nil {
		return nil, nil, err
	}
	relSD, err := sd.ToSelfRelative()
	if err != nil {
		return nil, nil, err
	}
	return relSD, dacl, nil
}

type handlePolicy int

const (
	policyPrivate handlePolicy = iota
	policyExternalPrivate
	policyRegularNoFollow
	policyExecutable
	policyUnixSocket
)

func isNotFoundWinErr(err error) bool {
	return errors.Is(err, windows.ERROR_FILE_NOT_FOUND) ||
		errors.Is(err, windows.ERROR_PATH_NOT_FOUND) ||
		os.IsNotExist(err)
}

func openHandleNoFollow(path string, access uint32, shareMode uint32, isDirHint bool) (windows.Handle, error) {
	if !IsSafeWindowsAbs(path) {
		return windows.InvalidHandle, errors.New("path must be a clean local Windows drive path")
	}
	clean := filepath.Clean(path)
	ptr, err := windows.UTF16PtrFromString(clean)
	if err != nil {
		return windows.InvalidHandle, err
	}
	flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT | windows.FILE_FLAG_BACKUP_SEMANTICS)
	h, err := windows.CreateFile(ptr, access, shareMode, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return h, nil
}

func validateHandleSecurity(h windows.Handle, expectDir bool, policy handlePolicy, label string) error {
	ft, err := windows.GetFileType(h)
	if err != nil {
		return err
	}
	if ft != windows.FILE_TYPE_DISK {
		return errors.New(label + " must reside on a local disk file")
	}

	var tagInfo fileAttributeTagInfo
	if err := windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tagInfo)), uint32(unsafe.Sizeof(tagInfo))); err != nil {
		return err
	}
	isReparse := tagInfo.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
	isDir := tagInfo.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0

	if policy == policyUnixSocket {
		if isDir {
			return errors.New(label + " must be a Unix domain socket, not a directory")
		}
		if !isReparse || tagInfo.ReparseTag != ioReparseTagAFUnix {
			return errors.New(label + " must be a native AF_UNIX socket")
		}
	} else {
		if isReparse {
			return errors.New(label + " must not be a symlink, junction, or reparse point")
		}
		if isDir != expectDir {
			if expectDir {
				return errors.New(label + " must be a directory")
			}
			return errors.New(label + " must be a regular file")
		}
	}

	if policy == policyRegularNoFollow {
		return nil
	}

	ids, err := currentWindowsIdentity()
	if err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	ownerSID, _, err := sd.Owner()
	if err != nil || ownerSID == nil {
		return errors.New(label + " is missing an NTFS owner")
	}
	ownerAllowed := ownerSID.Equals(ids.userSID) ||
		ownerSID.Equals(ids.tokenOwnerSID) ||
		((policy == policyExternalPrivate || policy == policyExecutable) && ownerSID.Equals(ids.adminsSID)) ||
		(policy == policyExecutable && (ownerSID.Equals(ids.systemSID) || (ids.trustedInstallerSID != nil && ownerSID.Equals(ids.trustedInstallerSID))))
	if !ownerAllowed {
		return errors.New(label + " has an untrusted NTFS owner")
	}

	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if dacl == nil {
		return errors.New(label + " must not have an unrestricted NULL DACL")
	}

	const writeRights windows.ACCESS_MASK = windows.FILE_WRITE_DATA |
		windows.FILE_APPEND_DATA |
		windows.FILE_WRITE_EA |
		windows.FILE_WRITE_ATTRIBUTES |
		fileDeleteChild |
		windows.DELETE |
		windows.WRITE_DAC |
		windows.WRITE_OWNER |
		windows.GENERIC_WRITE |
		windows.GENERIC_ALL

	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return err
		}
		if ace == nil {
			return errors.New(label + " contains invalid ACE")
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			if policy == policyExecutable {
				// System-managed directories can hold SYSTEM/callback ACEs we do not grant write rights through.
				if ace.Header.AceFlags&windows.INHERITED_ACE == 0 {
					return errors.New(label + " contains unsupported ACL entry type")
				}
				continue
			}
			return errors.New(label + " contains unsupported ACL entry type")
		}
		minSize := uint16(unsafe.Offsetof(ace.SidStart)) + 8
		if ace.Header.AceSize < minSize {
			return errors.New(label + " contains malformed ACL entry")
		}
		aceSID := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !aceSID.IsValid() || uint16(unsafe.Offsetof(ace.SidStart))+uint16(aceSID.Len()) > ace.Header.AceSize {
			return errors.New(label + " contains malformed ACL SID")
		}

		privileged := aceSID.Equals(ids.userSID) ||
			aceSID.Equals(ids.tokenOwnerSID) ||
			aceSID.Equals(ids.systemSID) ||
			aceSID.Equals(ids.adminsSID) ||
			(policy == policyExecutable && ids.trustedInstallerSID != nil && aceSID.Equals(ids.trustedInstallerSID))
		if privileged {
			continue
		}
		if policy == policyExecutable {
			if ace.Mask&writeRights != 0 {
				return errors.New(label + " must not grant write permissions to unprivileged users or groups")
			}
			continue
		}
		return errors.New(label + " grants access to an unauthorized Windows user or group")
	}
	return nil
}

func validatePathWithPolicy(path string, expectDir bool, policy handlePolicy, label string) error {
	h, err := openHandleNoFollow(path, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, expectDir)
	if err != nil {
		if isNotFoundWinErr(err) {
			return &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
		}
		return err
	}
	defer windows.CloseHandle(h)
	return validateHandleSecurity(h, expectDir, policy, label)
}

func openFileWithPolicy(path string, policy handlePolicy, label string) (*os.File, error) {
	if !IsSafeWindowsAbs(path) {
		return nil, errors.New(label + " path must be a clean local Windows drive path")
	}
	clean := filepath.Clean(path)
	ptr, err := windows.UTF16PtrFromString(clean)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		ptr,
		windows.GENERIC_READ|windows.READ_CONTROL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		if isNotFoundWinErr(err) {
			return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
		}
		return nil, err
	}
	if err := validateHandleSecurity(h, false, policy, label); err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), clean), nil
}

// Validate checks that path exists as a non-reparse directory/file with a private NTFS ACL.
func Validate(path string, directory bool) error {
	err := validatePathWithPolicy(path, directory, policyPrivate, "supervisor state")
	if err != nil && os.IsNotExist(err) {
		return errors.New("private supervisor state does not exist")
	}
	return err
}

// ValidatePrivateDir verifies dir is a non-reparse directory with a private NTFS ACL.
func ValidatePrivateDir(dir, label string) error {
	return validatePathWithPolicy(dir, true, policyPrivate, label)
}

// OpenPrivateFile opens path without following reparse points and verifies a private regular file ACL.
func OpenPrivateFile(path, label string) (*os.File, error) {
	return openFileWithPolicy(path, policyPrivate, label)
}

// ValidateExternalPrivateDir verifies an external tool directory (such as ~/.ssh) blocks Everyone/Users.
func ValidateExternalPrivateDir(dir, label string) error {
	return validatePathWithPolicy(dir, true, policyExternalPrivate, label)
}

// OpenExternalPrivateFile opens an external tool file (such as OpenCode service.json) without Users/Everyone access.
func OpenExternalPrivateFile(path, label string) (*os.File, error) {
	return openFileWithPolicy(path, policyExternalPrivate, label)
}

// OpenRegularNoFollow opens an existing regular file without following symlinks/junctions.
func OpenRegularNoFollow(path string) (*os.File, error) {
	return openFileWithPolicy(path, policyRegularNoFollow, "regular file")
}

// ValidateExecutablePath verifies an executable or its parent directory cannot be modified by unprivileged users.
func ValidateExecutablePath(path string, isDir bool) error {
	label := "executable"
	if isDir {
		label = "executable parent directory"
	}
	return validatePathWithPolicy(path, isDir, policyExecutable, label)
}

// ValidateUnixSocket verifies path is an owned non-symlink AF_UNIX socket with private ACLs.
func ValidateUnixSocket(path string) error {
	return validatePathWithPolicy(path, false, policyUnixSocket, "native socket")
}

func applyPrivateSecurityToHandle(h windows.Handle, ids *windowsIdentity, isDir bool) error {
	_, dacl, err := buildPrivateSD(ids, isDir)
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(
		h,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		ids.userSID,
		nil,
		dacl,
		nil,
	)
}

func ensureSinglePrivateDir(dir string, ids *windowsIdentity, sa *windows.SecurityAttributes) error {
	ptr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	err = windows.CreateDirectory(ptr, sa)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		// Validate existing object is a real directory before applying ACLs so junctions/files are rejected first.
		hCheck, openErr := openHandleNoFollow(dir, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, true)
		if openErr != nil {
			return openErr
		}
		var tagInfo fileAttributeTagInfo
		tagErr := windows.GetFileInformationByHandleEx(hCheck, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tagInfo)), uint32(unsafe.Sizeof(tagInfo)))
		_ = windows.CloseHandle(hCheck)
		if tagErr != nil {
			return tagErr
		}
		if tagInfo.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || tagInfo.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
			return errors.New("private state directory cannot be a symlink, junction, or file")
		}
	}
	h, err := windows.CreateFile(
		ptr,
		windows.READ_CONTROL|windows.WRITE_DAC|windows.WRITE_OWNER|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var tagInfo fileAttributeTagInfo
	if err := windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tagInfo)), uint32(unsafe.Sizeof(tagInfo))); err != nil {
		return err
	}
	if tagInfo.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || tagInfo.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return errors.New("private state directory cannot be a symlink, junction, or file")
	}
	if err := applyPrivateSecurityToHandle(h, ids, true); err != nil {
		return err
	}
	return validateHandleSecurity(h, true, policyPrivate, "private state directory")
}

func ensureDirTree(dir string, hardenExisting bool) error {
	if !IsSafeWindowsAbs(dir) {
		return errors.New("private directory path must be a clean local Windows drive path")
	}
	clean := filepath.Clean(dir)
	ids, err := currentWindowsIdentity()
	if err != nil {
		return err
	}
	sd, _, err := buildPrivateSD(ids, true)
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}

	// Collect missing tail directories without mutating pre-existing ancestors (e.g. %TEMP% or %APPDATA%).
	var toCreate []string
	cur := clean
	for {
		h, openErr := openHandleNoFollow(cur, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, true)
		if openErr == nil {
			var tagInfo fileAttributeTagInfo
			tagErr := windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tagInfo)), uint32(unsafe.Sizeof(tagInfo)))
			_ = windows.CloseHandle(h)
			if tagErr != nil {
				return tagErr
			}
			if tagInfo.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || tagInfo.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
				return errors.New("private state ancestor cannot be a symlink, junction, or file")
			}
			break
		}
		if !isNotFoundWinErr(openErr) {
			return openErr
		}
		toCreate = append(toCreate, cur)
		parent := filepath.Dir(cur)
		if parent == cur {
			return errors.New("private directory volume root unavailable")
		}
		cur = parent
	}
	if len(toCreate) == 0 {
		if hardenExisting {
			return ensureSinglePrivateDir(clean, ids, sa)
		}
		return ValidatePrivateDir(clean, "private state directory")
	}
	for i := len(toCreate) - 1; i >= 0; i-- {
		if err := ensureSinglePrivateDir(toCreate[i], ids, sa); err != nil {
			return err
		}
	}
	return ValidatePrivateDir(clean, "private state directory")
}

// EnsurePrivateDir creates dir (if missing) with a protected per-user + SYSTEM NTFS DACL.
// If dir already exists, its DACL is validated fail-closed rather than overwritten.
func EnsurePrivateDir(dir string) error {
	return ensureDirTree(dir, false)
}

// HardenNewPrivateDir enforces a protected per-user + SYSTEM NTFS DACL on a newly created directory
// (such as one returned by os.MkdirTemp) and validates it.
func HardenNewPrivateDir(dir string) error {
	return ensureDirTree(dir, true)
}

// EnsurePrivateFile applies a protected per-user + SYSTEM NTFS DACL to an existing non-reparse file.
func EnsurePrivateFile(path string) error {
	if !IsSafeWindowsAbs(path) {
		return errors.New("private file path must be a clean local Windows drive path")
	}
	clean := filepath.Clean(path)
	ids, err := currentWindowsIdentity()
	if err != nil {
		return err
	}
	ptr, err := windows.UTF16PtrFromString(clean)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(
		ptr,
		windows.READ_CONTROL|windows.WRITE_DAC|windows.WRITE_OWNER|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		if isNotFoundWinErr(err) {
			return &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
		}
		return err
	}
	defer windows.CloseHandle(h)
	if err := validateHandleSecurity(h, false, policyRegularNoFollow, "private file"); err != nil {
		return err
	}
	if err := applyPrivateSecurityToHandle(h, ids, false); err != nil {
		return err
	}
	return validateHandleSecurity(h, false, policyPrivate, "private file")
}

func randomTempSuffix() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func writePrivateFile(path string, data []byte, replaceExisting bool) error {
	if !IsSafeWindowsAbs(path) {
		return errors.New("private file path must be a clean local Windows drive path")
	}
	clean := filepath.Clean(path)
	if !replaceExisting {
		if h, err := openHandleNoFollow(clean, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, false); err == nil {
			_ = windows.CloseHandle(h)
			return os.ErrExist
		} else if !isNotFoundWinErr(err) {
			return err
		}
	}
	parent := filepath.Dir(clean)
	if hParent, pErr := openHandleNoFollow(parent, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, true); pErr != nil {
		if !isNotFoundWinErr(pErr) {
			return pErr
		}
		if err := EnsurePrivateDir(parent); err != nil {
			return err
		}
	} else {
		var tagInfo fileAttributeTagInfo
		tagErr := windows.GetFileInformationByHandleEx(hParent, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tagInfo)), uint32(unsafe.Sizeof(tagInfo)))
		_ = windows.CloseHandle(hParent)
		if tagErr != nil {
			return tagErr
		}
		if tagInfo.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || tagInfo.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
			return errors.New("private file parent cannot be a symlink, junction, or file")
		}
	}
	ids, err := currentWindowsIdentity()
	if err != nil {
		return err
	}
	sd, _, err := buildPrivateSD(ids, false)
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	tmp := filepath.Join(parent, "."+filepath.Base(clean)+".tmp-"+randomTempSuffix())
	tmpPtr, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	targetPtr, err := windows.UTF16PtrFromString(clean)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(
		tmpPtr,
		windows.GENERIC_WRITE|windows.READ_CONTROL|windows.WRITE_DAC|windows.WRITE_OWNER|windows.FILE_READ_ATTRIBUTES,
		0,
		sa,
		windows.CREATE_NEW,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return err
	}
	cleanupTmp := func() { _ = windows.DeleteFile(tmpPtr) }
	if err := applyPrivateSecurityToHandle(h, ids, false); err != nil {
		_ = windows.CloseHandle(h)
		cleanupTmp()
		return err
	}
	if err := validateHandleSecurity(h, false, policyPrivate, "private temp file"); err != nil {
		_ = windows.CloseHandle(h)
		cleanupTmp()
		return err
	}
	f := os.NewFile(uintptr(h), tmp)
	_, writeErr := f.Write(data)
	flushErr := windows.FlushFileBuffers(h)
	closeErr := f.Close()
	if writeErr != nil {
		cleanupTmp()
		return writeErr
	}
	if flushErr != nil {
		cleanupTmp()
		return flushErr
	}
	if closeErr != nil {
		cleanupTmp()
		return closeErr
	}
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if replaceExisting {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	if err := windows.MoveFileEx(tmpPtr, targetPtr, flags); err != nil {
		cleanupTmp()
		if !replaceExisting && (errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS)) {
			return os.ErrExist
		}
		return err
	}
	return nil
}

// WritePrivateFileAtomic writes data with protected NTFS ACLs and atomically replaces path.
func WritePrivateFileAtomic(path string, data []byte) error {
	return writePrivateFile(path, data, true)
}

// WritePrivateFileIfAbsent writes data with protected NTFS ACLs only if path does not already exist.
func WritePrivateFileIfAbsent(path string, data []byte) error {
	return writePrivateFile(path, data, false)
}
