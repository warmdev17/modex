package extensions

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Options configures host extension discovery and toggle boundaries.
type Options struct {
	HomeDir   string
	Workspace string
	LookPath  func(string) (string, error)
}

// StdioMCPAgentStatus reports installation and registration status for a single stdio MCP server
// across a supported agent runtime.
type StdioMCPAgentStatus struct {
	Agent       string `json:"agent"`
	Label       string `json:"label"`
	Installed   bool   `json:"installed"`
	Registered  bool   `json:"registered"`
	Disabled    bool   `json:"disabled,omitempty"`
	NeedsUpdate bool   `json:"needs_update,omitempty"`
	ConfigPath  string `json:"config_path,omitempty"`
	Error       string `json:"error,omitempty"`
}

// RegisterStdioMCPResult is returned after registering or removing a stdio MCP server.
type RegisterStdioMCPResult struct {
	OK      bool                  `json:"ok"`
	Agent   string                `json:"agent"`
	Enabled bool                  `json:"enabled"`
	Changed []string              `json:"changed"`
	Note    string                `json:"note"`
	Agents  []StdioMCPAgentStatus `json:"agents"`
}

// MCPServer is a secret-free summary of a configured MCP server.
type MCPServer struct {
	ID              string `json:"id"`
	Runtime         string `json:"runtime"`
	Name            string `json:"name"`
	Scope           string `json:"scope"`
	Transport       string `json:"transport"`
	Summary         string `json:"summary"`
	Enabled         bool   `json:"enabled"`
	Mutable         bool   `json:"mutable"`
	ImmutableReason string `json:"immutable_reason,omitempty"`
	Source          string `json:"source"`
	HasEnv          bool   `json:"has_env"`
}

// SkillItem is a summary of a discovered SKILL.md entry.
type SkillItem struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	DirName         string `json:"dir_name"`
	Description     string `json:"description"`
	Scope           string   `json:"scope"`
	Scopes          []string `json:"scopes,omitempty"`
	Enabled         bool     `json:"enabled"`
	Mutable         bool   `json:"mutable"`
	ImmutableReason string `json:"immutable_reason,omitempty"`
	Symlink         bool   `json:"symlink"`
	Source          string `json:"source"`
}

// Snapshot bundles discovered MCP servers and skills for a host and optional workspace.
type Snapshot struct {
	Workspace  string      `json:"workspace"`
	MCPServers []MCPServer `json:"mcp_servers"`
	Skills     []SkillItem `json:"skills"`
	Warnings   []string    `json:"warnings,omitempty"`
}

// ToggleMCPResult is returned after toggling a single MCP server.
type ToggleMCPResult struct {
	Item       MCPServer   `json:"item"`
	MCPServers []MCPServer `json:"mcp_servers"`
	Note       string      `json:"note"`
}

// ToggleSkillResult is returned after toggling a single skill directory.
type ToggleSkillResult struct {
	Item   SkillItem   `json:"item"`
	Skills []SkillItem `json:"skills"`
	Note   string      `json:"note"`
}

// List discovers all MCP servers and skills across supported runtimes without exposing secrets.
func List(opts Options) Snapshot {
	home, ws := resolveOptions(opts)
	norm := Options{HomeDir: home, Workspace: ws}
	mcps, mcpWarnings := ListMCPServers(norm)
	skills, skillWarnings := ListSkills(norm)
	var warnings []string
	warnings = append(warnings, mcpWarnings...)
	warnings = append(warnings, skillWarnings...)
	if mcps == nil {
		mcps = []MCPServer{}
	}
	if skills == nil {
		skills = []SkillItem{}
	}
	return Snapshot{
		Workspace:  ws,
		MCPServers: mcps,
		Skills:     skills,
		Warnings:   warnings,
	}
}

func resolveOptions(opts Options) (home, ws string) {
	home = strings.TrimSpace(opts.HomeDir)
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = h
		}
	}
	if home != "" {
		home = filepath.Clean(home)
	}
	ws = strings.TrimSpace(opts.Workspace)
	if ws != "" {
		ws = filepath.Clean(ws)
	}
	return home, ws
}

func sanitizeText(raw string, maxLen int) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxLen))
	for _, r := range raw {
		if r == '\r' || r == '\n' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	s := strings.Join(strings.Fields(b.String()), " ")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if len(s) <= maxLen {
		return s
	}
	n := maxLen
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.TrimSpace(s[:n])
}

func truncateWords(raw string, maxLen int) string {
	s := sanitizeText(raw, maxLen+64)
	if len(s) <= maxLen {
		return s
	}
	const ellipsis = "…"
	limit := maxLen - len(ellipsis)
	if limit <= 0 {
		return ellipsis
	}
	n := limit
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	prefix := s[:n]
	if idx := strings.LastIndexByte(prefix, ' '); idx >= limit/2 {
		prefix = prefix[:idx]
	}
	prefix = strings.TrimRight(prefix, " ,;:-·/")
	if prefix == "" {
		return strings.TrimSpace(s[:n]) + ellipsis
	}
	return prefix + ellipsis
}

func sanitizeCommandSummary(cmd string) string {
	clean := strings.TrimSpace(cmd)
	if clean == "" {
		return ""
	}
	// Extract only the executable token so shell-style inline args/flags cannot leak secrets.
	token := clean
	if clean[0] == '"' || clean[0] == '\'' {
		q := clean[0]
		if end := strings.IndexByte(clean[1:], q); end >= 0 {
			token = clean[1 : end+1]
		} else {
			return "stdio"
		}
	} else if idx := strings.IndexAny(clean, " \t\r\n"); idx >= 0 {
		token = clean[:idx]
	}
	token = strings.TrimSpace(token)
	if token == "" || strings.HasPrefix(token, "-") {
		return "stdio"
	}
	// Use both separators so Windows-style commands redact directory prefixes on POSIX too.
	base := token
	if idx := strings.LastIndexAny(base, `/\`); idx >= 0 {
		base = base[idx+1:]
	}
	out := sanitizeText(base, 96)
	if out == "" {
		return "stdio"
	}
	return out
}

func sanitizeURLSummary(raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return "remote"
	}
	u, err := url.Parse(clean)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "remote"
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" && scheme != "ws" && scheme != "wss" {
		return "remote"
	}
	return sanitizeText(scheme+"://"+u.Host, 128)
}

func abbreviateHome(home, path string) string {
	if path == "" {
		return ""
	}
	cleanPath := filepath.Clean(path)
	if home == "" {
		return cleanPath
	}
	cleanHome := filepath.Clean(home)
	if cleanPath == cleanHome {
		return "~"
	}
	sep := string(filepath.Separator)
	if strings.HasPrefix(cleanPath, cleanHome+sep) {
		return "~" + cleanPath[len(cleanHome):]
	}
	return cleanPath
}

func validSingleSegment(s string) bool {
	if s == "" || len(s) > 128 || s == "." || s == ".." || strings.HasPrefix(s, ".") {
		return false
	}
	if strings.ContainsAny(s, `/\`) {
		return false
	}
	for _, r := range s {
		if r == 0 || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validMCPName(s string) bool {
	if s == "" || len(s) > 128 || strings.Contains(s, ":") {
		return false
	}
	for _, r := range s {
		if r == 0 || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func writeFileAtomicFollowSymlink(path string, data []byte) error {
	target := filepath.Clean(path)
	mode := os.FileMode(0o600)
	if _, lerr := os.Lstat(target); lerr == nil {
		resolved, rerr := filepath.EvalSymlinks(target)
		if rerr != nil {
			return errors.New("failed resolving config target")
		}
		target = resolved
		st, serr := os.Stat(target)
		if serr != nil {
			return errors.New("failed inspecting config target")
		}
		if !st.Mode().IsRegular() {
			return errors.New("config target is not a regular file")
		}
		mode = st.Mode().Perm()
	} else if !errors.Is(lerr, os.ErrNotExist) {
		return errors.New("failed inspecting config path")
	}

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return errors.New("failed preparing config directory")
	}
	tmp, err := os.CreateTemp(dir, ".modex-ext-*.tmp")
	if err != nil {
		return errors.New("failed creating temporary config file")
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return errors.New("failed writing temporary config file")
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return errors.New("failed syncing temporary config file")
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return errors.New("failed closing temporary config file")
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		cleanup()
		return errors.New("failed setting config permissions")
	}
	if err := os.Rename(tmpPath, target); err != nil {
		cleanup()
		return errors.New("failed replacing config file")
	}
	if df, derr := os.Open(dir); derr == nil {
		_ = df.Sync()
		_ = df.Close()
	}
	return nil
}

func hasNonEmptySecretField(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case map[string]any:
			if len(t) > 0 {
				return true
			}
		case string:
			if strings.TrimSpace(t) != "" {
				return true
			}
		case []any:
			if len(t) > 0 {
				return true
			}
		}
	}
	return false
}
