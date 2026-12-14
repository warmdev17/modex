//go:build windows

package relayclient

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestLoadConfigRejectsWorldReadableACLWindows(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "relay.json")
	cfg := Config{ControlURL: "https://modex.example", HostID: "h1", HostToken: "tok"}
	if err := SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	everyoneSID, err := windows.CreateWellKnownSid(windows.WinWorldSid)
	if err != nil {
		t.Fatal(err)
	}
	ptr, err := windows.UTF16PtrFromString(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(ptr, windows.READ_CONTROL|windows.WRITE_DAC, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)

	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	curDACL, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	newDACL, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.FILE_GENERIC_READ,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
			TrusteeValue: windows.TrusteeValueFromSID(everyoneSID),
		},
	}}, curDACL)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, newDACL, nil); err != nil {
		t.Fatal(err)
	}
	_ = windows.CloseHandle(h)

	if _, err := LoadConfig(cfgPath); err == nil {
		t.Fatal("expected world-readable relay.json on Windows to be rejected")
	}

	// Re-writing via SaveConfig restores protected DACL so LoadConfig succeeds again.
	_ = os.Remove(cfgPath)
	if err := SaveConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(cfgPath); err != nil {
		t.Fatalf("expected restored private relay.json to load: %v", err)
	}
}
