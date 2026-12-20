// Package editor resolves and safely launches terminal ($VISUAL/$EDITOR) and
// desktop editors without invoking a shell.
package editor

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Preset allowlist values accepted from configuration and UI requests.
const (
	PresetAuto        = "auto"
	PresetCode        = "code"
	PresetCursor      = "cursor"
	PresetZed         = "zed"
	PresetWindsurf    = "windsurf"
	PresetAntigravity = "antigravity"
	PresetSubl        = "subl"
	PresetTerminal    = "terminal"
	PresetSystem      = "system"
)

var guiPresetOrder = []string{
	"code", "cursor", "zed", "windsurf", "antigravity", "subl", "codium",
}

var knownGUIEditors = map[string]bool{
	"code": true, "cursor": true, "zed": true, "windsurf": true,
	"antigravity": true, "subl": true, "codium": true, "fleet": true,
	"kate": true, "gedit": true, "goland": true, "idea": true, "webstorm": true,
}

var knownTerminalEditors = map[string]bool{
	"nvim": true, "vim": true, "vi": true, "hx": true, "helix": true,
	"nano": true, "micro": true, "emacs": true, "kak": true,
}

var noDashDashEditors = map[string]bool{
	"notepad":   true,
	"notepad++": true,
}

// ParseEditorPreset validates raw against the editor preset allowlist.
func ParseEditorPreset(raw string) (string, bool) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	switch mode {
	case PresetAuto, PresetCode, PresetCursor, PresetZed, PresetWindsurf, PresetAntigravity, PresetSubl, PresetTerminal, PresetSystem:
		return mode, true
	default:
		return "", false
	}
}

// NormalizeEditorPreset validates an editor preset string against the allowlist.
func NormalizeEditorPreset(raw string) string {
	if mode, ok := ParseEditorPreset(raw); ok {
		return mode
	}
	return PresetAuto
}

// SplitCommand tokenizes a command string into argv without invoking a shell.
// Supports OS-appropriate quoting/escaping and rejects control bytes (NUL/CR/LF)
// and unmatched quotes.
func SplitCommand(raw string) ([]string, error) {
	return splitCommandForOS(raw, runtime.GOOS)
}

func splitCommandForOS(raw, goos string) ([]string, error) {
	if strings.ContainsAny(raw, "\r\n\x00") {
		return nil, errors.New("editor command contains invalid control characters")
	}
	isWin := goos == "windows"
	runes := []rune(raw)
	var (
		args    []string
		cur     strings.Builder
		inToken bool
		quote   rune
	)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quote == '\'' {
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			continue
		}
		if quote == '"' {
			if r == '\\' {
				if i+1 >= len(runes) {
					return nil, errors.New("editor command ends with trailing escape")
				}
				next := runes[i+1]
				if isWin {
					if next == '"' {
						cur.WriteRune('"')
						i++
						continue
					}
					cur.WriteRune('\\')
					continue
				}
				if next == '"' || next == '\\' || next == '$' || next == '`' {
					cur.WriteRune(next)
					i++
					continue
				}
				cur.WriteRune('\\')
				cur.WriteRune(next)
				i++
				continue
			}
			if r == '"' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			continue
		}
		if !isWin && r == '\\' {
			if i+1 >= len(runes) {
				return nil, errors.New("editor command ends with trailing escape")
			}
			cur.WriteRune(runes[i+1])
			i++
			inToken = true
			continue
		}
		if r == '"' || (!isWin && r == '\'') {
			quote = r
			inToken = true
			continue
		}
		if r == ' ' || r == '\t' {
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteRune(r)
		inToken = true
	}
	if quote != 0 {
		return nil, errors.New("editor command has unmatched quote")
	}
	if inToken {
		args = append(args, cur.String())
	}
	if len(args) == 0 {
		return nil, errors.New("editor command is empty")
	}
	return args, nil
}

func validateFilePath(filePath string) error {
	if strings.TrimSpace(filePath) == "" || strings.ContainsAny(filePath, "\r\n\x00") {
		return errors.New("invalid file path")
	}
	return nil
}

func editorBaseName(bin string) string {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(bin, `\`, `/`)))
	base = strings.TrimSuffix(base, ".exe")
	base = strings.TrimSuffix(base, ".cmd")
	base = strings.TrimSuffix(base, ".bat")
	return base
}

func isBatchScript(bin string) bool {
	ext := strings.ToLower(filepath.Ext(strings.ReplaceAll(bin, `\`, `/`)))
	return ext == ".cmd" || ext == ".bat"
}

func containsCmdMetachars(s string) bool {
	return strings.ContainsAny(s, "&|^%!<>;()\"\r\n\x00")
}

func validateBatchArgs(bin string, args []string) error {
	if !isBatchScript(bin) {
		return nil
	}
	for _, arg := range args {
		if containsCmdMetachars(arg) {
			return errors.New("refusing to pass shell metacharacters to Windows batch shim")
		}
	}
	return nil
}

func safeExecCommand(bin string, args ...string) (*exec.Cmd, error) {
	if runtime.GOOS == "windows" {
		if err := validateBatchArgs(bin, args); err != nil {
			return nil, err
		}
	}
	return exec.Command(bin, args...), nil
}

func guardLeadingDashPath(filePath string) string {
	if strings.HasPrefix(filePath, "-") {
		return "." + string(filepath.Separator) + filePath
	}
	return filePath
}

func buildEditorArgs(bin string, prefixArgs []string, filePath string) []string {
	args := make([]string, 0, len(prefixArgs)+2)
	args = append(args, prefixArgs...)
	if noDashDashEditors[editorBaseName(bin)] {
		args = append(args, guardLeadingDashPath(filePath))
		return args
	}
	if !slices.Contains(prefixArgs, "--") {
		// Prevent filenames beginning with '-' from being parsed as editor flags.
		args = append(args, "--")
	}
	args = append(args, filePath)
	return args
}

func buildGUIEditorArgs(prefixArgs []string, filePath string) []string {
	args := make([]string, 0, len(prefixArgs)+1)
	args = append(args, prefixArgs...)
	args = append(args, guardLeadingDashPath(filePath))
	return args
}

func resolveEnvEditorParts() (bin string, prefixArgs []string, base string, ok bool) {
	for _, envKey := range []string{"VISUAL", "EDITOR"} {
		raw := strings.TrimSpace(os.Getenv(envKey))
		if raw == "" {
			continue
		}
		parts, err := SplitCommand(raw)
		if err != nil || len(parts) == 0 {
			continue
		}
		resolved, lookErr := exec.LookPath(parts[0])
		if lookErr != nil {
			continue
		}
		return resolved, parts[1:], editorBaseName(parts[0]), true
	}
	return "", nil, "", false
}

// ResolveTerminalEditor resolves $VISUAL, $EDITOR, or a sensible PATH fallback
// for interactive terminal editing (e.g. Bubble Tea tea.ExecProcess).
func ResolveTerminalEditor(filePath string) (*exec.Cmd, string, error) {
	if err := validateFilePath(filePath); err != nil {
		return nil, "", err
	}
	if bin, prefixArgs, base, ok := resolveEnvEditorParts(); ok {
		cmd, err := safeExecCommand(bin, buildEditorArgs(bin, prefixArgs, filePath)...)
		if err != nil {
			return nil, "", err
		}
		return cmd, base, nil
	}
	fallbacks := []string{"nvim", "vim", "hx", "nano", "vi"}
	if runtime.GOOS == "windows" {
		fallbacks = []string{"notepad"}
	}
	for _, name := range fallbacks {
		if bin, err := exec.LookPath(name); err == nil {
			cmd, err := safeExecCommand(bin, buildEditorArgs(bin, nil, filePath)...)
			if err != nil {
				return nil, "", err
			}
			return cmd, name, nil
		}
	}
	return nil, "", errors.New("no terminal editor found; set $VISUAL or $EDITOR")
}

func wrapInTerminalEmulator(editorBin string, editorArgs []string) (*exec.Cmd, string, error) {
	label := editorBaseName(editorBin)
	if runtime.GOOS == "windows" {
		if err := validateBatchArgs(editorBin, editorArgs); err != nil {
			return nil, "", err
		}
		hasSemicolon := strings.Contains(editorBin, ";")
		if !hasSemicolon {
			for _, a := range editorArgs {
				if strings.Contains(a, ";") {
					hasSemicolon = true
					break
				}
			}
		}
		if !hasSemicolon {
			if wt, err := exec.LookPath("wt"); err == nil {
				args := append([]string{editorBin}, editorArgs...)
				return exec.Command(wt, args...), label, nil
			}
		}
		cmd := exec.Command(editorBin, editorArgs...)
		configureDetachedProcess(cmd, true)
		return cmd, label, nil
	}

	type termSpec struct {
		bin  string
		flag []string
	}
	var candidates []termSpec
	if rawTerm := strings.TrimSpace(os.Getenv("TERMINAL")); rawTerm != "" {
		if parts, err := SplitCommand(rawTerm); err == nil && len(parts) > 0 {
			if resolved, lookErr := exec.LookPath(parts[0]); lookErr == nil {
				termArgs := append([]string(nil), parts[1:]...)
				termBase := editorBaseName(parts[0])
				switch termBase {
				case "wezterm":
					termArgs = append(termArgs, "start", "--")
				case "gnome-terminal":
					termArgs = append(termArgs, "--")
				case "xfce4-terminal":
					termArgs = append(termArgs, "-x")
				case "xdg-terminal-exec":
					// takes command directly
				default:
					termArgs = append(termArgs, "-e")
				}
				termArgs = append(termArgs, editorBin)
				termArgs = append(termArgs, editorArgs...)
				return exec.Command(resolved, termArgs...), label, nil
			}
		}
	}
	candidates = []termSpec{
		{bin: "ghostty", flag: []string{"-e"}},
		{bin: "kitty", flag: []string{"-e"}},
		{bin: "alacritty", flag: []string{"-e"}},
		{bin: "foot", flag: []string{"-e"}},
		{bin: "wezterm", flag: []string{"start", "--"}},
		{bin: "xdg-terminal-exec", flag: nil},
		{bin: "gnome-terminal", flag: []string{"--"}},
		{bin: "konsole", flag: []string{"-e"}},
		{bin: "xfce4-terminal", flag: []string{"-x"}},
		{bin: "xterm", flag: []string{"-e"}},
	}
	for _, c := range candidates {
		if bin, err := exec.LookPath(c.bin); err == nil {
			args := make([]string, 0, len(c.flag)+1+len(editorArgs))
			args = append(args, c.flag...)
			args = append(args, editorBin)
			args = append(args, editorArgs...)
			return exec.Command(bin, args...), label, nil
		}
	}
	return nil, "", errors.New("no terminal emulator found to launch $EDITOR")
}

func resolveSystemOpen(filePath string) (*exec.Cmd, string, error) {
	safePath := guardLeadingDashPath(filePath)
	switch runtime.GOOS {
	case "darwin":
		bin, err := exec.LookPath("open")
		if err != nil {
			return nil, "", errors.New("macOS open command not found")
		}
		return exec.Command(bin, safePath), "system", nil
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", safePath), "system", nil
	default:
		bin, err := exec.LookPath("xdg-open")
		if err != nil {
			return nil, "", errors.New("xdg-open is not installed")
		}
		return exec.Command(bin, safePath), "system", nil
	}
}

// ResolveDesktopEditor resolves a desktop editor preset ("auto", GUI preset,
// "terminal", or "system") for launching filePath cleanly without a shell.
func ResolveDesktopEditor(pref string, filePath string) (*exec.Cmd, string, error) {
	if err := validateFilePath(filePath); err != nil {
		return nil, "", err
	}
	mode := NormalizeEditorPreset(pref)
	safeGUIPath := guardLeadingDashPath(filePath)

	switch mode {
	case PresetSystem:
		return resolveSystemOpen(filePath)
	case PresetTerminal:
		tcmd, _, err := ResolveTerminalEditor(filePath)
		if err != nil {
			return nil, "", err
		}
		return wrapInTerminalEmulator(tcmd.Path, tcmd.Args[1:])
	case PresetAuto:
		if bin, prefixArgs, base, ok := resolveEnvEditorParts(); ok {
			if knownGUIEditors[base] {
				cmd, err := safeExecCommand(bin, buildGUIEditorArgs(prefixArgs, filePath)...)
				if err != nil {
					return nil, "", err
				}
				return cmd, base, nil
			}
			if knownTerminalEditors[base] {
				if wrapped, lbl, wErr := wrapInTerminalEmulator(bin, buildEditorArgs(bin, prefixArgs, filePath)); wErr == nil {
					return wrapped, lbl, nil
				}
			}
		}
		for _, preset := range guiPresetOrder {
			if bin, err := exec.LookPath(preset); err == nil {
				cmd, err := safeExecCommand(bin, safeGUIPath)
				if err != nil {
					return nil, "", err
				}
				return cmd, preset, nil
			}
		}
		return resolveSystemOpen(filePath)
	default:
		bin, err := exec.LookPath(mode)
		if err != nil {
			return nil, "", fmt.Errorf("%s is not installed in PATH", mode)
		}
		cmd, err := safeExecCommand(bin, safeGUIPath)
		if err != nil {
			return nil, "", err
		}
		return cmd, mode, nil
	}
}

// LaunchDetached starts cmd detached from stdio and process group, and reaps it
// asynchronously to prevent zombie processes.
func LaunchDetached(cmd *exec.Cmd) error {
	if cmd == nil {
		return errors.New("nil command")
	}
	configureDetachedProcess(cmd, false)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
