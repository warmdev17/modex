// Package service manages only current-user registrations; it never installs SSH or credentials.
package service

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
)

type Config struct{ Binary, Workspace, Codex, State, Path, CodexHome string }

// RegistrationInfo identifies the host binary and private state directory configured for a user service.
type RegistrationInfo struct {
	Binary string
	State  string
}

const Name = "dev.modex.host"

func Render(platform string, c Config) (string, error) {
	for _, s := range []string{c.Binary, c.Workspace, c.Codex, c.State, c.Path, c.CodexHome} {
		if strings.IndexFunc(s, func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
			return "", fmt.Errorf("service paths/environment must be single-line")
		}
	}
	args := []string{c.Binary, "--supervise", "--workspace", c.Workspace, "--codex", c.Codex, "--state-dir", c.State}
	if c.CodexHome != "" {
		args = append(args, "--codex-home", c.CodexHome)
	}
	switch platform {
	case "linux":
		quote := func(s string) string {
			return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(s) + `"`
		}
		quoted := make([]string, len(args))
		for i, s := range args {
			quoted[i] = quote(strings.ReplaceAll(s, "$", "$$"))
		}
		return "[Unit]\nDescription=Modex Codex host\nStartLimitIntervalSec=60\nStartLimitBurst=5\n[Service]\nType=simple\nExecStart=" + strings.Join(quoted, " ") + "\nEnvironment=" + quote("PATH="+c.Path) + "\nUMask=0077\nRestart=on-failure\nRestartSec=5\nTimeoutStopSec=30\n[Install]\nWantedBy=default.target\n", nil
	case "darwin":
		escape := func(s string) string { var b bytes.Buffer; _ = xml.EscapeText(&b, []byte(s)); return b.String() }
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict><key>Label</key><string>` + Name + `</string><key>ProgramArguments</key><array>`)
		for _, s := range args {
			b.WriteString("<string>" + escape(s) + "</string>")
		}
		b.WriteString("</array><key>EnvironmentVariables</key><dict><key>PATH</key><string>" + escape(c.Path) + "</string></dict><key>RunAtLoad</key><true/><key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict><key>ThrottleInterval</key><integer>10</integer><key>Umask</key><integer>63</integer></dict></plist>\n")
		return b.String(), nil
	default:
		return "", fmt.Errorf("native services require Linux/systemd or macOS/launchd; on Windows use WSL2")
	}
}

// ParseRegistration extracts the configured host binary and state directory from a rendered service file.
func ParseRegistration(platform, content string) (RegistrationInfo, error) {
	var args []string
	var err error
	switch platform {
	case "linux":
		args, err = parseLinuxExecStart(content)
	case "darwin":
		args, err = parseDarwinProgramArguments(content)
	default:
		return RegistrationInfo{}, fmt.Errorf("native services require Linux/systemd or macOS/launchd; on Windows use WSL2")
	}
	if err != nil {
		return RegistrationInfo{}, err
	}
	if len(args) == 0 {
		return RegistrationInfo{}, errors.New("service registration is missing command arguments")
	}
	info := RegistrationInfo{Binary: args[0]}
	for i := 1; i < len(args); i++ {
		if args[i] == "--state-dir" && i+1 < len(args) {
			info.State = args[i+1]
			i++
		} else if strings.HasPrefix(args[i], "--state-dir=") {
			info.State = strings.TrimPrefix(args[i], "--state-dir=")
		}
	}
	if !strings.HasPrefix(info.Binary, "/") || !strings.HasPrefix(info.State, "/") {
		return RegistrationInfo{}, errors.New("service registration must define absolute host binary and --state-dir paths")
	}
	return info, nil
}

func parseLinuxExecStart(content string) ([]string, error) {
	inService := false
	found := false
	execVal := ""
	for _, rawLine := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inService = line == "[Service]"
			continue
		}
		if !inService {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 || strings.TrimSpace(line[:eq]) != "ExecStart" {
			continue
		}
		val := strings.TrimSpace(line[eq+1:])
		found = true
		if val == "" {
			// Systemd treats an empty ExecStart= as clearing earlier ExecStart declarations.
			execVal = ""
			continue
		}
		execVal = val
	}
	if !found || execVal == "" {
		return nil, errors.New("systemd registration missing [Service] ExecStart")
	}
	return splitSystemdArgs(execVal)
}

func splitSystemdArgs(raw string) ([]string, error) {
	var args []string
	i := 0
	for i < len(raw) {
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if i >= len(raw) {
			break
		}
		var tok strings.Builder
		var quote byte
		for i < len(raw) {
			ch := raw[i]
			if quote != 0 {
				if ch == quote {
					quote = 0
					i++
					continue
				}
				if ch == '\\' && quote == '"' {
					if i+1 >= len(raw) {
						return nil, errors.New("unterminated escape in systemd ExecStart")
					}
					next := raw[i+1]
					if next == '\\' || next == '"' {
						tok.WriteByte(next)
					} else {
						tok.WriteByte('\\')
						tok.WriteByte(next)
					}
					i += 2
					continue
				}
				tok.WriteByte(ch)
				i++
				continue
			}
			if ch == ' ' || ch == '\t' {
				break
			}
			if ch == '"' || ch == '\'' {
				quote = ch
				i++
				continue
			}
			if ch == '\\' {
				if i+1 >= len(raw) {
					return nil, errors.New("unterminated escape in systemd ExecStart")
				}
				tok.WriteByte(raw[i+1])
				i += 2
				continue
			}
			tok.WriteByte(ch)
			i++
		}
		if quote != 0 {
			return nil, errors.New("unterminated quote in systemd ExecStart")
		}
		args = append(args, strings.NewReplacer("%%", "%", "$$", "$").Replace(tok.String()))
	}
	return args, nil
}

func parseDarwinProgramArguments(content string) ([]string, error) {
	dec := xml.NewDecoder(strings.NewReader(content))
	expectArray := false
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, errors.New("launchd registration missing ProgramArguments")
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if se.Name.Local == "key" {
			var key string
			if err := dec.DecodeElement(&key, &se); err != nil {
				return nil, errors.New("invalid launchd property list key")
			}
			expectArray = key == "ProgramArguments"
			continue
		}
		if expectArray {
			if se.Name.Local != "array" {
				expectArray = false
				continue
			}
			var arr struct {
				Items []string `xml:"string"`
			}
			if err := dec.DecodeElement(&arr, &se); err != nil {
				return nil, errors.New("invalid launchd ProgramArguments array")
			}
			return arr.Items, nil
		}
	}
}
