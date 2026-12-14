//go:build windows

package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/warmdev/modex/internal/hoststate"
)

func buildTinyWinExe(t *testing.T, outExe, versionOut string, mode int, watchMarkerPath string) {
	t.Helper()
	srcDir := t.TempDir()
	src := fmt.Sprintf(`package main
import (
	"fmt"
	"os"
	"strings"
)
func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(%q)
		os.Exit(%d)
	}
	marker := %q
	if marker != "" {
		raw, _ := os.ReadFile(marker)
		count := strings.TrimSpace(string(raw))
		if count == "" {
			_ = os.WriteFile(marker, []byte("first\n"+os.Getenv("MODEX_SERVICE_WATCH")), 0o600)
			os.Exit(75)
		}
		_ = os.WriteFile(marker, []byte(count+"\nsecond\n"+os.Getenv("MODEX_SERVICE_WATCH")), 0o600)
		os.Exit(0)
	}
}
`, versionOut, mode, watchMarkerPath)
	mainFile := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(mainFile, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-o", outExe, mainFile).CombinedOutput(); err != nil {
		t.Fatalf("build fixture exe %s: %v\n%s", outExe, err, out)
	}
}

func grantUsersWriteForTest(t *testing.T, path string, isDir bool) {
	t.Helper()
	sid, err := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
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
	h, err := windows.CreateFile(ptr, windows.READ_CONTROL|windows.WRITE_DAC, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, flags, 0)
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
		AccessPermissions: windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
			TrusteeValue: windows.TrusteeValueFromSID(sid),
		},
	}}, curDACL)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, newDACL, nil); err != nil {
		t.Fatal(err)
	}
	_ = unsafe.Sizeof(0)
}

func TestValidateReloadExecutableWindows(t *testing.T) {
	if !reloadSupported() {
		t.Fatal("reloadSupported must be true on Windows")
	}
	root := t.TempDir()
	safeDir := filepath.Join(root, "safe-bin")
	if err := hoststate.EnsurePrivateDir(safeDir); err != nil {
		t.Fatal(err)
	}
	goodExe := filepath.Join(safeDir, "modex-host.exe")
	buildTinyWinExe(t, goodExe, "modex-host win-test-v1", 0, "")

	ver, err := validateReloadExecutable(goodExe)
	if err != nil || ver != "modex-host win-test-v1" {
		t.Fatalf("valid exe failed: ver=%q err=%v", ver, err)
	}

	if _, err := validateReloadExecutable(filepath.Join(safeDir, "not-exe.bin")); err == nil {
		t.Fatal("accepted non-.exe binary")
	}
	if _, err := validateReloadExecutable(`\\server\share\modex-host.exe`); err == nil {
		t.Fatal("accepted UNC binary path")
	}
	if _, err := validateReloadExecutable("modex-host.exe"); err == nil {
		t.Fatal("accepted relative binary path")
	}

	wrongVer := filepath.Join(safeDir, "wrong.exe")
	buildTinyWinExe(t, wrongVer, "other-tool 1.0", 0, "")
	if _, err := validateReloadExecutable(wrongVer); err == nil {
		t.Fatal("accepted non-modex-host version output")
	}

	failVer := filepath.Join(safeDir, "fail.exe")
	buildTinyWinExe(t, failVer, "modex-host fail", 2, "")
	if _, err := validateReloadExecutable(failVer); err == nil {
		t.Fatal("accepted non-zero --version probe")
	}

	usersWritableExe := filepath.Join(safeDir, "writable.exe")
	buildTinyWinExe(t, usersWritableExe, "modex-host writable", 0, "")
	grantUsersWriteForTest(t, usersWritableExe, false)
	if _, err := validateReloadExecutable(usersWritableExe); err == nil {
		t.Fatal("accepted Users-writable executable")
	}

	badDir := filepath.Join(root, "writable-dir")
	if err := hoststate.EnsurePrivateDir(badDir); err != nil {
		t.Fatal(err)
	}
	inBadDir := filepath.Join(badDir, "modex-host.exe")
	buildTinyWinExe(t, inBadDir, "modex-host bad-dir", 0, "")
	grantUsersWriteForTest(t, badDir, true)
	if _, err := validateReloadExecutable(inBadDir); err == nil {
		t.Fatal("accepted executable inside Users-writable directory")
	}
}

func TestWindowsCleanupOldAndServiceWatchRespawn(t *testing.T) {
	root := t.TempDir()
	safeDir := filepath.Join(root, "bin")
	if err := hoststate.EnsurePrivateDir(safeDir); err != nil {
		t.Fatal(err)
	}
	targetExe := filepath.Join(safeDir, "modex-host.exe")
	oldFile := targetExe + ".old.12345"
	unrelated := filepath.Join(safeDir, "keep.txt")
	if err := os.WriteFile(oldFile, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unrelated, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	cleanupStaleOldBinaries(targetExe)
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("stale .old binary remained: %v", err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("unrelated file deleted: %v", err)
	}

	// Verify watched mode triggers dedicated reload exit code 75 via exitForReload seam.
	origExit := exitForReload
	t.Cleanup(func() { exitForReload = origExit })
	gotCode := 0
	exitForReload = func(code int) { gotCode = code }
	t.Setenv(serviceWatchEnvVar, "1")
	if err := execReplaceOS(targetExe, []string{targetExe, "--supervise"}, os.Environ()); err != nil {
		t.Fatalf("execReplaceOS watched mode failed: %v", err)
	}
	if gotCode != reloadExitCode {
		t.Fatalf("expected reload exit code %d, got %d", reloadExitCode, gotCode)
	}

	// End-to-end --service-watch Job Object + exit 75 respawn -> clean exit 0.
	marker := filepath.Join(root, "watch-marker.txt")
	buildTinyWinExe(t, targetExe, "modex-host watch-e2e", 0, marker)
	ws := filepath.Join(root, "ws")
	state := filepath.Join(root, "state")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runServiceWatchTarget(targetExe, ws, backendSpec{kind: "codex", codex: "codex.exe"}, state); err != nil {
		t.Fatalf("runServiceWatchTarget failed: %v", err)
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "first\n1") || !strings.Contains(text, "second\n1") {
		t.Fatalf("expected exit-75 respawn with %s=1 on both launches, got %q", serviceWatchEnvVar, text)
	}
}

func TestIsTransientReloadErrorWindowsConnRefused(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	conn, dialErr := net.DialTimeout("tcp4", addr, time.Second)
	if conn != nil {
		_ = conn.Close()
		t.Skip("port unexpectedly accepted connection")
	}
	if !isTransientReloadError(dialErr) {
		t.Fatalf("expected Windows closed-port dial error to be transient, got false for %v", dialErr)
	}
}
