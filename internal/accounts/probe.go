package accounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"time"
)

const (
	maxProbeOutputBytes = 64 * 1024
	probeTimeout        = 6 * time.Second
	openCodeTimeout     = 10 * time.Second
)

// AuthProbeResult summarizes installation and authentication state without exposing secrets.
type AuthProbeResult struct {
	Installed   bool   `json:"installed"`
	Ready       bool   `json:"ready"`
	AuthStatus  string `json:"auth_status"` // "authenticated", "signed_out", "unavailable", "unknown"
	AuthSummary string `json:"auth_summary,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// OpenCodeCredential represents a non-secret integration/account discovered by `opencode auth list --format json`.
type OpenCodeCredential struct {
	Integration      string `json:"integration"`
	IntegrationLabel string `json:"integration_label"`
	ID               string `json:"id"`
	Label            string `json:"label"`
	Method           string `json:"method"`
	Type             string `json:"type"` // "credential" | "env"
	Active           bool   `json:"active,omitempty"`
}

// CommandRunner executes bounded host probes (injectable in unit tests).
type CommandRunner func(ctx context.Context, binary string, args []string, env []string, dir string, maxBytes int) (stdout []byte, stderr []byte, exitCode int, err error)

// LookPathFunc resolves an executable path on the host (injectable in unit tests).
type LookPathFunc func(file string) (string, error)

func defaultCommandRunner(ctx context.Context, binary string, args []string, env []string, dir string, maxBytes int) ([]byte, []byte, int, error) {
	if maxBytes <= 0 {
		maxBytes = maxProbeOutputBytes
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if len(env) > 0 {
		cmd.Env = env
	}
	var stdout, stderr limitedBuffer
	stdout.remaining = maxBytes
	stderr.remaining = maxBytes
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}
	return stdout.buf.Bytes(), stderr.buf.Bytes(), exitCode, err
}

// EnvWithProfile returns a copy of baseEnv with key overridden (when dir != "")
// or left untouched (when dir == "", meaning host default environment).
func EnvWithProfile(baseEnv []string, key, dir string) []string {
	out := make([]string, 0, len(baseEnv)+1)
	if dir == "" {
		return append(out, baseEnv...)
	}
	prefix := key + "="
	for _, entry := range baseEnv {
		if len(entry) >= len(prefix) && strings.EqualFold(entry[:len(prefix)], prefix) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, key+"="+dir)
}

// ProbeCodex checks Codex CLI installation and login readiness cleanly without leaking secrets.
func ProbeCodex(ctx context.Context, binary string, env []string, lookPath LookPathFunc, run CommandRunner) AuthProbeResult {
	if strings.TrimSpace(binary) == "" {
		binary = "codex"
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if run == nil {
		run = defaultCommandRunner
	}
	path, err := lookPath(binary)
	if err != nil {
		return AuthProbeResult{
			Installed:  false,
			Ready:      false,
			AuthStatus: "unavailable",
			Reason:     "Install Codex CLI ('codex') and sign in with 'codex login' on the host.",
		}
	}
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	stdout, stderr, exitCode, runErr := run(pctx, path, []string{"login", "status"}, env, "", maxProbeOutputBytes)
	combined := strings.ToLower(string(stdout) + "\n" + string(stderr))
	if runErr == nil && exitCode == 0 && strings.Contains(combined, "logged in") {
		summary := "Signed in"
		switch {
		case strings.Contains(combined, "chatgpt"):
			summary = "ChatGPT"
		case strings.Contains(combined, "api key"):
			summary = "API key"
		}
		return AuthProbeResult{
			Installed:   true,
			Ready:       true,
			AuthStatus:  "authenticated",
			AuthSummary: summary,
		}
	}
	if errors.Is(pctx.Err(), context.DeadlineExceeded) {
		return AuthProbeResult{
			Installed:  true,
			Ready:      false,
			AuthStatus: "unknown",
			Reason:     "Timed out checking Codex login status on the host.",
		}
	}
	if ctx.Err() != nil {
		return AuthProbeResult{
			Installed:  true,
			Ready:      false,
			AuthStatus: "unknown",
			Reason:     "Codex login status check cancelled.",
		}
	}
	return AuthProbeResult{
		Installed:  true,
		Ready:      false,
		AuthStatus: "signed_out",
		Reason:     "Sign in to Codex using Device Code or 'codex login' on the host.",
	}
}

// ProbeClaude checks Claude Code installation and `claude auth status` JSON cleanly.
func ProbeClaude(ctx context.Context, binary string, env []string, lookPath LookPathFunc, run CommandRunner) AuthProbeResult {
	if strings.TrimSpace(binary) == "" {
		binary = "claude"
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if run == nil {
		run = defaultCommandRunner
	}
	path, err := lookPath(binary)
	if err != nil {
		return AuthProbeResult{
			Installed:  false,
			Ready:      false,
			AuthStatus: "unavailable",
			Reason:     "Install Claude Code CLI ('claude') and sign in with 'claude auth login' or ANTHROPIC_API_KEY.",
		}
	}
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	stdout, _, _, runErr := run(pctx, path, []string{"auth", "status"}, env, "", maxProbeOutputBytes)
	if errors.Is(pctx.Err(), context.DeadlineExceeded) {
		return AuthProbeResult{
			Installed:  true,
			Ready:      false,
			AuthStatus: "unknown",
			Reason:     "Timed out checking Claude Code auth status.",
		}
	}
	if ctx.Err() != nil {
		return AuthProbeResult{
			Installed:  true,
			Ready:      false,
			AuthStatus: "unknown",
			Reason:     "Claude Code auth status check cancelled.",
		}
	}
	var payload struct {
		LoggedIn         bool   `json:"loggedIn"`
		AuthMethod       string `json:"authMethod"`
		SubscriptionType string `json:"subscriptionType"`
	}
	if jerr := json.Unmarshal(bytes.TrimSpace(stdout), &payload); jerr != nil {
		if runErr != nil {
			return AuthProbeResult{
				Installed:  true,
				Ready:      false,
				AuthStatus: "signed_out",
				Reason:     "Run 'claude auth login' or configure ANTHROPIC_API_KEY on the host.",
			}
		}
		return AuthProbeResult{
			Installed:  true,
			Ready:      false,
			AuthStatus: "unknown",
			Reason:     "Could not parse Claude Code authentication status.",
		}
	}
	if !payload.LoggedIn {
		return AuthProbeResult{
			Installed:  true,
			Ready:      false,
			AuthStatus: "signed_out",
			Reason:     "Run 'claude auth login' or configure ANTHROPIC_API_KEY on the host.",
		}
	}
	return AuthProbeResult{
		Installed:   true,
		Ready:       true,
		AuthStatus:  "authenticated",
		AuthSummary: formatClaudeAuthSummary(payload.AuthMethod, payload.SubscriptionType),
	}
}

func formatClaudeAuthSummary(authMethod, subType string) string {
	method := strings.ToLower(strings.TrimSpace(authMethod))
	sub := strings.TrimSpace(subType)
	var base string
	switch method {
	case "claudeai", "oauth":
		base = "Claude subscription"
	case "api_key":
		base = "API key"
	case "sso":
		base = "SSO"
	case "":
		base = "Signed in"
	default:
		base = sanitizeLabel(authMethod)
	}
	if sub != "" && len(sub) <= 16 && !strings.EqualFold(sub, "none") {
		return base + " (" + sanitizeLabel(sub) + ")"
	}
	return base
}

// ListOpenCodeCredentials queries `opencode auth list --format json` cleanly without secrets.
func ListOpenCodeCredentials(ctx context.Context, binary string, env []string, lookPath LookPathFunc, run CommandRunner) ([]OpenCodeCredential, bool, error) {
	if strings.TrimSpace(binary) == "" {
		binary = "opencode"
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if run == nil {
		run = defaultCommandRunner
	}
	path, err := lookPath(binary)
	if err != nil {
		return nil, false, err
	}
	pctx, cancel := context.WithTimeout(ctx, openCodeTimeout)
	defer cancel()
	stdout, _, exitCode, runErr := run(pctx, path, []string{"auth", "list", "--format", "json"}, env, "", maxProbeOutputBytes)
	if runErr != nil || exitCode != 0 {
		return nil, true, errors.New("opencode auth list failed")
	}
	var integrations []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Connections []struct {
			ID      string `json:"id"`
			Label   string `json:"label"`
			Name    string `json:"name"`
			Method  string `json:"method"`
			Type    string `json:"type"`
			Active  bool   `json:"active"`
			Default bool   `json:"default"`
		} `json:"connections"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout), &integrations); err != nil {
		return nil, true, errors.New("invalid opencode auth list output")
	}
	var creds []OpenCodeCredential
	for _, integ := range integrations {
		integID := strings.TrimSpace(integ.ID)
		if !validOpenCodeID(integID) {
			continue
		}
		integLabel := sanitizeLabel(integ.Name)
		if integLabel == "" {
			integLabel = integID
		}
		for _, conn := range integ.Connections {
			if conn.Type == "env" {
				label := sanitizeLabel(conn.Name)
				if label == "" {
					label = integLabel + " env"
				}
				creds = append(creds, OpenCodeCredential{
					Integration:      integID,
					IntegrationLabel: integLabel,
					ID:               "env:" + integID + ":" + label,
					Label:            integLabel + " (" + label + ")",
					Method:           "env",
					Type:             "env",
					Active:           true,
				})
				continue
			}
			id := strings.TrimSpace(conn.ID)
			if !validOpenCodeID(id) {
				continue
			}
			lbl := sanitizeLabel(conn.Label)
			if lbl == "" {
				lbl = id
			}
			method := sanitizeLabel(conn.Method)
			if method != "" {
				lbl = integLabel + ": " + lbl + " (" + method + ")"
			} else {
				lbl = integLabel + ": " + lbl
			}
			creds = append(creds, OpenCodeCredential{
				Integration:      integID,
				IntegrationLabel: integLabel,
				ID:               id,
				Label:            lbl,
				Method:           method,
				Type:             "credential",
				Active:           conn.Active || conn.Default,
			})
		}
	}
	return creds, true, nil
}

type limitedBuffer struct {
	buf       bytes.Buffer
	remaining int
}

func (w *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		if w.remaining > 0 {
			_, _ = w.buf.Write(p[:w.remaining])
			w.remaining = 0
		}
		return len(p), nil
	}
	w.remaining -= len(p)
	return w.buf.Write(p)
}
