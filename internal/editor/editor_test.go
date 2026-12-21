package editor

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeFakeExec(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSplitCommand(t *testing.T) {
	gotPOSIX, err := splitCommandForOS(`nvim -u NONE --cmd "set number" 'a b'`, "linux")
	if err != nil {
		t.Fatal(err)
	}
	wantPOSIX := []string{"nvim", "-u", "NONE", "--cmd", "set number", "a b"}
	if !reflect.DeepEqual(gotPOSIX, wantPOSIX) {
		t.Fatalf("splitCommandForOS(linux) got %v, want %v", gotPOSIX, wantPOSIX)
	}
	gotWin, err := splitCommandForOS(`"C:\Program Files\Neovim\nvim.exe" -u NONE --cmd "set number" 'a b'`, "windows")
	if err != nil {
		t.Fatal(err)
	}
	wantWin := []string{`C:\Program Files\Neovim\nvim.exe`, "-u", "NONE", "--cmd", "set number", "'a", "b'"}
	if !reflect.DeepEqual(gotWin, wantWin) {
		t.Fatalf("splitCommandForOS(windows) got %v, want %v", gotWin, wantWin)
	}
	for _, bad := range []string{"", "   ", `nvim "unterminated`, "nvim\necho hi", "nvim\\"} {
		if _, err := splitCommandForOS(bad, "linux"); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestNormalizeEditorPreset(t *testing.T) {
	for input, want := range map[string]string{
		"":            "auto",
		"AUTO":        "auto",
		"cursor":      "cursor",
		"antigravity": "antigravity",
		"terminal":    "terminal",
		"system":      "system",
		"rm -rf /":    "auto",
	} {
		if got := NormalizeEditorPreset(input); got != want {
			t.Errorf("NormalizeEditorPreset(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestResolveTerminalEditor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake script test")
	}
	binDir := t.TempDir()
	nvim := writeFakeExec(t, binDir, "nvim")
	nano := writeFakeExec(t, binDir, "nano")
	t.Setenv("PATH", binDir)
	t.Setenv("VISUAL", "nvim -u NONE")
	t.Setenv("EDITOR", "nano")

	cmd, lbl, err := ResolveTerminalEditor("-dash.txt")
	if err != nil {
		t.Fatal(err)
	}
	if lbl != "nvim" || cmd.Path != nvim {
		t.Fatalf("expected VISUAL nvim (%s), got %s (%s)", nvim, lbl, cmd.Path)
	}
	wantArgs := []string{nvim, "-u", "NONE", "--", "-dash.txt"}
	if !reflect.DeepEqual(cmd.Args, wantArgs) {
		t.Fatalf("args got %v, want %v", cmd.Args, wantArgs)
	}

	// Falls back to $EDITOR when $VISUAL is empty.
	t.Setenv("VISUAL", "")
	cmd, lbl, err = ResolveTerminalEditor("notes.md")
	if err != nil || lbl != "nano" || cmd.Path != nano {
		t.Fatalf("expected EDITOR nano, got lbl=%q path=%q err=%v", lbl, cmd.Path, err)
	}

	// Rejects control bytes.
	if _, _, err := ResolveTerminalEditor("bad\nfile.go"); err == nil {
		t.Fatal("expected error for newline in file path")
	}

	// Unlisted POSIX terminal editor still receives -- before dash-prefixed filename.
	ed := writeFakeExec(t, binDir, "ed")
	t.Setenv("VISUAL", "ed")
	cmd, lbl, err = ResolveTerminalEditor("-dash.txt")
	if err != nil || lbl != "ed" || cmd.Path != ed {
		t.Fatalf("expected ed, got lbl=%q cmd=%v err=%v", lbl, cmd, err)
	}
	wantEd := []string{ed, "--", "-dash.txt"}
	if !reflect.DeepEqual(cmd.Args, wantEd) {
		t.Fatalf("unlisted terminal editor args got %v, want %v", cmd.Args, wantEd)
	}
}

func TestSplitCommandForOSAndBatchGuard(t *testing.T) {
	gotWin, err := splitCommandForOS(`"C:\Program Files\Neovim\bin\nvim.exe" -u NONE`, "windows")
	if err != nil {
		t.Fatal(err)
	}
	wantWin := []string{`C:\Program Files\Neovim\bin\nvim.exe`, "-u", "NONE"}
	if !reflect.DeepEqual(gotWin, wantWin) {
		t.Fatalf("windows quoted got %v, want %v", gotWin, wantWin)
	}
	gotWinUnquoted, err := splitCommandForOS(`C:\Tools\nvim.exe --clean`, "windows")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotWinUnquoted, []string{`C:\Tools\nvim.exe`, "--clean"}) {
		t.Fatalf("windows unquoted got %v", gotWinUnquoted)
	}

	gotPosix, err := splitCommandForOS(`nvim --cmd "echo \"hi\" \z \$HOME"`, "linux")
	if err != nil {
		t.Fatal(err)
	}
	wantPosix := []string{"nvim", "--cmd", `echo "hi" \z $HOME`}
	if !reflect.DeepEqual(gotPosix, wantPosix) {
		t.Fatalf("posix double-quote got %v, want %v", gotPosix, wantPosix)
	}

	for _, badArg := range []string{"a&b.txt", "a|b.txt", "%TEMP%.txt", "a^b.txt", "a;b.txt", "a(b).txt"} {
		if err := validateBatchArgs(`C:\bin\code.cmd`, []string{badArg}); err == nil {
			t.Errorf("expected .cmd metachar rejection for %q", badArg)
		}
		if err := validateBatchArgs(`C:\bin\code.bat`, []string{badArg}); err == nil {
			t.Errorf("expected .bat metachar rejection for %q", badArg)
		}
	}
	if err := validateBatchArgs(`C:\bin\code.cmd`, []string{`C:\repo\main.go`}); err != nil {
		t.Errorf("expected clean .cmd arg allowed, got %v", err)
	}
	if err := validateBatchArgs(`C:\bin\nvim.exe`, []string{"a&b.txt"}); err != nil {
		t.Errorf("expected .exe arg allowed, got %v", err)
	}
}

func TestResolveDesktopEditor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake script test")
	}
	binDir := t.TempDir()
	codeBin := writeFakeExec(t, binDir, "code")
	nvimBin := writeFakeExec(t, binDir, "nvim")
	kittyBin := writeFakeExec(t, binDir, "kitty")
	xdgBin := writeFakeExec(t, binDir, "xdg-open")
	t.Setenv("PATH", binDir)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	t.Setenv("TERMINAL", "")

	// Explicit GUI preset.
	cmd, lbl, err := ResolveDesktopEditor("code", "/repo/a.go")
	if err != nil || lbl != "code" || cmd.Path != codeBin || cmd.Args[1] != "/repo/a.go" {
		t.Fatalf("explicit code failed: lbl=%q cmd=%v err=%v", lbl, cmd, err)
	}

	// Missing explicit preset returns clear error.
	if _, _, err := ResolveDesktopEditor("cursor", "/repo/a.go"); err == nil || !strings.Contains(err.Error(), "cursor") {
		t.Fatalf("expected missing cursor error, got %v", err)
	}

	// Auto prefers $EDITOR terminal editor wrapped in kitty when set.
	t.Setenv("EDITOR", "nvim")
	cmd, lbl, err = ResolveDesktopEditor("auto", "/repo/-weird.go")
	if err != nil || lbl != "nvim" || cmd.Path != kittyBin {
		t.Fatalf("expected auto->kitty->nvim, got lbl=%q cmd=%v err=%v", lbl, cmd, err)
	}
	want := []string{kittyBin, "-e", nvimBin, "--", "/repo/-weird.go"}
	if !reflect.DeepEqual(cmd.Args, want) {
		t.Fatalf("wrapped args got %v, want %v", cmd.Args, want)
	}

	// Auto with no $EDITOR picks first GUI editor in PATH.
	t.Setenv("EDITOR", "")
	cmd, lbl, err = ResolveDesktopEditor("auto", "/repo/a.go")
	if err != nil || lbl != "code" || cmd.Path != codeBin {
		t.Fatalf("expected auto->code, got lbl=%q cmd=%v err=%v", lbl, cmd, err)
	}

	// System preset uses xdg-open on Linux without '--'.
	if runtime.GOOS == "linux" {
		cmd, lbl, err = ResolveDesktopEditor("system", "-dash.txt")
		if err != nil || lbl != "system" || cmd.Path != xdgBin {
			t.Fatalf("expected system->xdg-open, got lbl=%q cmd=%v err=%v", lbl, cmd, err)
		}
		if !reflect.DeepEqual(cmd.Args, []string{xdgBin, "./-dash.txt"}) {
			t.Fatalf("expected guarded system path without --, got %v", cmd.Args)
		}
	}

	// Leading-dash filename passed to GUI preset is guarded with ./ prefix.
	cmd, lbl, err = ResolveDesktopEditor("code", "--install-extension=x")
	if err != nil || lbl != "code" || !reflect.DeepEqual(cmd.Args, []string{codeBin, "./--install-extension=x"}) {
		t.Fatalf("expected guarded GUI path, lbl=%q cmd=%v err=%v", lbl, cmd, err)
	}

	// $TERMINAL overrides handle each terminal emulator's execute syntax.
	t.Setenv("EDITOR", "nvim")
	for _, tc := range []struct {
		name     string
		wantFlag []string
	}{
		{"wezterm", []string{"start", "--"}},
		{"gnome-terminal", []string{"--"}},
		{"xdg-terminal-exec", nil},
		{"xfce4-terminal", []string{"-x"}},
	} {
		termBin := writeFakeExec(t, binDir, tc.name)
		t.Setenv("TERMINAL", tc.name)
		cmd, lbl, err = ResolveDesktopEditor("terminal", "/repo/a.go")
		if err != nil || lbl != "nvim" || cmd.Path != termBin {
			t.Fatalf("TERMINAL=%s failed: lbl=%q cmd=%v err=%v", tc.name, lbl, cmd, err)
		}
		want := append([]string{termBin}, tc.wantFlag...)
		want = append(want, nvimBin, "--", "/repo/a.go")
		if !reflect.DeepEqual(cmd.Args, want) {
			t.Fatalf("TERMINAL=%s args got %v, want %v", tc.name, cmd.Args, want)
		}
	}

	// LaunchDetached starts and reaps a real process cleanly.
	marker := filepath.Join(t.TempDir(), "ran")
	probe := filepath.Join(binDir, "probe")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\necho ok > '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", "")
	t.Setenv("TERMINAL", "")
	cmd, err = safeExecCommand(probe)
	if err != nil {
		t.Fatal(err)
	}
	if err := LaunchDetached(cmd); err != nil {
		t.Fatalf("LaunchDetached failed: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("LaunchDetached probe did not create marker %s", marker)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
