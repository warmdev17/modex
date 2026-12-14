//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func buildFakeWinHostExe(t *testing.T, outExe string) {
	t.Helper()
	srcDir := t.TempDir()
	src := `package main

import (
	"os"
	"strconv"
	"strings"
)

func main() {
	if out := os.Getenv("MODEX_WIN_ARGS_OUT"); out != "" {
		_ = os.WriteFile(out, []byte(strings.Join(os.Args[1:], "\n")+"\n"), 0o600)
	}
	if codeStr := os.Getenv("MODEX_WIN_EXIT_CODE"); codeStr != "" {
		if code, err := strconv.Atoi(codeStr); err == nil {
			os.Exit(code)
		}
	}
}
`
	mainFile := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(mainFile, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-o", outExe, mainFile).CombinedOutput(); err != nil {
		t.Fatalf("build fake host exe %s: %v\n%s", outExe, err, out)
	}
}

func TestLaunchCLIWindowsForwardsAndPropagatesExitCode(t *testing.T) {
	dir := t.TempDir()
	fakeHost := filepath.Join(dir, "modex-host.exe")
	buildFakeWinHostExe(t, fakeHost)

	argsOut := filepath.Join(dir, "args.txt")
	t.Setenv("MODEX_WIN_ARGS_OUT", argsOut)
	t.Setenv("MODEX_WIN_EXIT_CODE", "0")

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := launchCLI([]string{
		"--host-binary", fakeHost,
		"--codex", "custom-codex",
		"--codex-home", dir,
		"--native",
	}); err != nil {
		t.Fatalf("launchCLI failed: %v", err)
	}
	gotBytes, err := os.ReadFile(argsOut)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"--cli",
		"--workspace", cwd,
		"--codex", "custom-codex",
		"--codex-home", dir,
		"--native",
	}, "\n") + "\n"
	if string(gotBytes) != want {
		t.Fatalf("forwarded args=%q want %q", string(gotBytes), want)
	}

	t.Setenv("MODEX_WIN_EXIT_CODE", "42")
	err = launchCLI([]string{"--host-binary", fakeHost})
	var exitErr *cliExitError
	if !errors.As(err, &exitErr) || exitErr.code != 42 {
		t.Fatalf("expected *cliExitError{code: 42}, got %v", err)
	}
	if strings.Contains(err.Error(), "cannot start native CLI launcher") {
		t.Fatalf("expected exit error not to be wrapped as spawn error: %v", err)
	}

	err = launchCLI([]string{"--host-binary", filepath.Join(dir, "missing-"+strconv.Itoa(1)+".exe")})
	if err == nil || !strings.Contains(err.Error(), "cannot start native CLI launcher") {
		t.Fatalf("expected spawn error message for missing host binary, got %v", err)
	}

	err = launchCLI([]string{"--host-binary", fakeHost, "unexpected"})
	if err == nil || !strings.Contains(err.Error(), "unexpected") {
		t.Fatalf("expected unexpected positional error, got %v", err)
	}
}
