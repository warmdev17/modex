//go:build windows

package hoststate

import (
	"errors"
	"io"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const ownershipFormat = "modex-flock-v1\n"

// Acquire validates/initializes dir with protected per-user + SYSTEM NTFS DACLs
// and obtains a non-blocking exclusive Win32 LockFileEx lock on owner.lock.
func Acquire(dir string) (func(), error) {
	if err := EnsurePrivateDir(dir); err != nil {
		return nil, err
	}
	if err := Validate(dir, true); err != nil {
		return nil, err
	}
	clean := filepath.Clean(dir)
	lockPath := filepath.Join(clean, "owner.lock")
	endpointPath := filepath.Join(clean, "endpoint.json")

	// Unknown state without owner.lock is never treated as stale.
	if hEp, epErr := openHandleNoFollow(endpointPath, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, false); epErr == nil {
		_ = windows.CloseHandle(hEp)
		if hLk, lkErr := openHandleNoFollow(lockPath, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, false); lkErr != nil && isNotFoundWinErr(lkErr) {
			return nil, errors.New("existing legacy endpoint; stop old supervisor before recovery")
		} else if lkErr == nil {
			_ = windows.CloseHandle(hLk)
		}
	} else if !isNotFoundWinErr(epErr) {
		return nil, epErr
	}

	ids, err := currentWindowsIdentity()
	if err != nil {
		return nil, err
	}
	sd, _, err := buildPrivateSD(ids, false)
	if err != nil {
		return nil, err
	}
	sa := &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	lockPtr, err := windows.UTF16PtrFromString(lockPath)
	if err != nil {
		return nil, err
	}

	h, err := windows.CreateFile(
		lockPtr,
		windows.GENERIC_READ|windows.GENERIC_WRITE|windows.READ_CONTROL|windows.WRITE_DAC|windows.WRITE_OWNER,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		sa,
		windows.CREATE_NEW,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	created := err == nil
	if !created && (errors.Is(err, windows.ERROR_FILE_EXISTS) || errors.Is(err, windows.ERROR_ALREADY_EXISTS)) {
		h, err = windows.CreateFile(
			lockPtr,
			windows.GENERIC_READ|windows.GENERIC_WRITE|windows.READ_CONTROL,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_OPEN_REPARSE_POINT,
			0,
		)
	}
	if err != nil {
		return nil, err
	}

	fail := func(cause error) (func(), error) {
		_ = windows.CloseHandle(h)
		return nil, cause
	}
	if created {
		if err := applyPrivateSecurityToHandle(h, ids, false); err != nil {
			return fail(err)
		}
	}
	if err := validateHandleSecurity(h, false, policyPrivate, "supervisor owner lock"); err != nil {
		return fail(err)
	}

	var ov windows.Overlapped
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ov); err != nil {
		return fail(errors.New("supervisor already owns this state directory"))
	}

	failLocked := func(cause error) (func(), error) {
		var uov windows.Overlapped
		_ = windows.UnlockFileEx(h, 0, 1, 0, &uov)
		_ = windows.CloseHandle(h)
		return nil, cause
	}

	writeMarker := func() (func(), error) {
		if _, seekErr := windows.Seek(h, 0, io.SeekStart); seekErr != nil {
			return failLocked(seekErr)
		}
		var written uint32
		data := []byte(ownershipFormat)
		if err := windows.WriteFile(h, data, &written, nil); err != nil || written != uint32(len(data)) {
			if err == nil {
				err = io.ErrShortWrite
			}
			return failLocked(err)
		}
		if err := windows.FlushFileBuffers(h); err != nil {
			return failLocked(err)
		}
		return nil, nil
	}

	if !created {
		buf := make([]byte, 64)
		var read uint32
		if err := windows.ReadFile(h, buf, &read, nil); err != nil && !errors.Is(err, io.EOF) {
			return failLocked(errors.New("legacy owner marker; explicitly stop the old supervisor before migrating"))
		}
		if read == 0 {
			// Concurrent startup race on a fresh directory where owner.lock was created moments
			// earlier before its marker was flushed; initialize only if endpoint.json is absent.
			if hEp, epErr := openHandleNoFollow(endpointPath, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, false); epErr == nil {
				_ = windows.CloseHandle(hEp)
				return failLocked(errors.New("legacy owner marker; explicitly stop the old supervisor before migrating"))
			} else if !isNotFoundWinErr(epErr) {
				return failLocked(epErr)
			}
			if _, werr := writeMarker(); werr != nil {
				return nil, werr
			}
		} else if string(buf[:read]) != ownershipFormat {
			return failLocked(errors.New("legacy owner marker; explicitly stop the old supervisor before migrating"))
		}
	} else {
		if _, werr := writeMarker(); werr != nil {
			return nil, werr
		}
	}

	return func() {
		var uov windows.Overlapped
		_ = windows.UnlockFileEx(h, 0, 1, 0, &uov)
		_ = windows.CloseHandle(h)
	}, nil
}
