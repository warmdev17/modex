package extensions

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const (
	maxConfigFileBytes = 8 * 1024 * 1024
	applySessionNote   = "Applies to new sessions."
)

var writeMu sync.Mutex

// ListMCPServers discovers MCP servers across Codex, Claude Code, OpenCode, and Antigravity.
func ListMCPServers(opts Options) ([]MCPServer, []string) {
	home, ws := resolveOptions(opts)
	var out []MCPServer
	var warnings []string

	if home == "" {
		return []MCPServer{}, []string{"home directory unavailable"}
	}

	if items, warn := listCodexMCP(home); warn != "" {
		warnings = append(warnings, warn)
	} else {
		out = append(out, items...)
	}

	if items, warn := listClaudeMCP(home, ws); warn != "" {
		warnings = append(warnings, warn)
	} else {
		out = append(out, items...)
	}

	if items, warn := listOpenCodeMCP(home); warn != "" {
		warnings = append(warnings, warn)
	} else {
		out = append(out, items...)
	}

	if items, warn := listAntigravityMCP(home); warn != "" {
		warnings = append(warnings, warn)
	} else {
		out = append(out, items...)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Runtime != out[j].Runtime {
			return out[i].Runtime < out[j].Runtime
		}
		if out[i].Scope != out[j].Scope {
			return out[i].Scope < out[j].Scope
		}
		return out[i].Name < out[j].Name
	})
	return out, warnings
}

// ToggleMCP enables or disables a single MCP server identified by its opaque id.
func ToggleMCP(opts Options, id string, enabled bool) (ToggleMCPResult, error) {
	home, ws := resolveOptions(opts)
	if home == "" {
		return ToggleMCPResult{}, errors.New("home directory unavailable")
	}
	parts := strings.SplitN(strings.TrimSpace(id), ":", 3)
	if len(parts) != 3 {
		return ToggleMCPResult{}, errors.New("invalid MCP server id")
	}
	runtimeID, scope, name := parts[0], parts[1], parts[2]
	if !validMCPName(name) {
		return ToggleMCPResult{}, errors.New("invalid MCP server name")
	}

	writeMu.Lock()
	defer writeMu.Unlock()

	var err error
	switch runtimeID {
	case "codex":
		if scope != "user" {
			return ToggleMCPResult{}, errors.New("unsupported Codex MCP scope")
		}
		err = toggleCodexMCP(filepath.Join(home, ".codex", "config.toml"), name, enabled)
	case "opencode":
		if scope != "user" {
			return ToggleMCPResult{}, errors.New("unsupported OpenCode MCP scope")
		}
		err = toggleOpenCodeMCP(filepath.Join(home, ".config", "opencode", "opencode.json"), name, enabled)
	case "antigravity":
		if scope != "user" {
			return ToggleMCPResult{}, errors.New("unsupported Antigravity MCP scope")
		}
		err = toggleAntigravityMCP(resolveAntigravityMCPPath(home), name, enabled)
	case "claude":
		if scope != "user" && scope != "project" {
			return ToggleMCPResult{}, errors.New("unsupported Claude Code MCP scope")
		}
		err = toggleClaudeMCP(filepath.Join(home, ".claude.json"), ws, scope, name, enabled)
	default:
		return ToggleMCPResult{}, errors.New("unsupported MCP runtime")
	}
	if err != nil {
		return ToggleMCPResult{}, err
	}

	list, _ := ListMCPServers(Options{HomeDir: home, Workspace: ws})
	var matched MCPServer
	found := false
	for _, it := range list {
		if it.ID == id {
			matched = it
			found = true
			break
		}
	}
	if !found {
		return ToggleMCPResult{}, errors.New("MCP server not found after update")
	}
	return ToggleMCPResult{
		Item:       matched,
		MCPServers: list,
		Note:       applySessionNote,
	}, nil
}

func readBoundedFile(path string) ([]byte, bool, error) {
	// Stat before Open so a FIFO/special file cannot block the shared OOB pool indefinitely.
	st, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, errors.New("failed inspecting config file")
	}
	if !st.Mode().IsRegular() {
		return nil, true, errors.New("config path is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, errors.New("failed opening config file")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxConfigFileBytes+1))
	if err != nil {
		return nil, true, errors.New("failed reading config file")
	}
	if len(data) > maxConfigFileBytes {
		return nil, true, fmt.Errorf("config exceeds %d MiB limit", maxConfigFileBytes/(1024*1024))
	}
	return data, true, nil
}

func decodeJSONObject(data []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var root map[string]any
	if err := dec.Decode(&root); err != nil {
		return nil, err
	}
	if root == nil {
		return nil, errors.New("config root must be a JSON object")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("unexpected trailing data in JSON config")
	}
	return root, nil
}

func encodeJSONObject(root map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(root); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func resolveAntigravityMCPPath(home string) string {
	primary := filepath.Join(home, ".gemini", "antigravity", "mcp_config.json")
	if _, err := os.Lstat(primary); err == nil {
		return primary
	}
	fallback := filepath.Join(home, ".gemini", "config", "mcp_config.json")
	if _, err := os.Lstat(fallback); err == nil {
		return fallback
	}
	return primary
}

// --- OpenCode (~/.config/opencode/opencode.json) ---

func listOpenCodeMCP(home string) ([]MCPServer, string) {
	path := filepath.Join(home, ".config", "opencode", "opencode.json")
	data, exists, err := readBoundedFile(path)
	if err != nil {
		return nil, "opencode: failed reading config"
	}
	if !exists || len(bytes.TrimSpace(data)) == 0 {
		return nil, ""
	}
	root, err := decodeJSONObject(data)
	if err != nil {
		return nil, "opencode: malformed opencode.json"
	}
	rawMap, ok := root["mcp"].(map[string]any)
	if !ok || len(rawMap) == 0 {
		return nil, ""
	}
	source := abbreviateHome(home, path)
	var out []MCPServer
	for name, val := range rawMap {
		if !validMCPName(name) {
			continue
		}
		entry, ok := val.(map[string]any)
		if !ok {
			continue
		}
		enabled := true
		if b, ok := entry["enabled"].(bool); ok {
			enabled = b
		}
		transport := "stdio"
		summary := ""
		if rawType, ok := entry["type"].(string); ok {
			switch strings.ToLower(strings.TrimSpace(rawType)) {
			case "remote", "http", "sse":
				transport = "remote"
			case "local", "stdio":
				transport = "stdio"
			}
		}
		if cmdStr, ok := entry["command"].(string); ok {
			summary = sanitizeCommandSummary(cmdStr)
		} else if cmdArr, ok := entry["command"].([]any); ok && len(cmdArr) > 0 {
			if first, ok := cmdArr[0].(string); ok {
				summary = sanitizeCommandSummary(first)
			}
		}
		if rawURL, ok := entry["url"].(string); ok && strings.TrimSpace(rawURL) != "" {
			transport = "remote"
			summary = sanitizeURLSummary(rawURL)
		}
		if summary == "" {
			summary = transport
		}
		out = append(out, MCPServer{
			ID:        "opencode:user:" + name,
			Runtime:   "opencode",
			Name:      name,
			Scope:     "user",
			Transport: transport,
			Summary:   summary,
			Enabled:   enabled,
			Mutable:   true,
			Source:    source,
			HasEnv:    hasNonEmptySecretField(entry, "environment", "env", "headers", "oauth"),
		})
	}
	return out, ""
}

func toggleOpenCodeMCP(path, name string, enabled bool) error {
	data, exists, err := readBoundedFile(path)
	if err != nil || !exists {
		return errors.New("OpenCode config not found")
	}
	root, err := decodeJSONObject(data)
	if err != nil {
		return errors.New("OpenCode config is malformed")
	}
	mcpMap, ok := root["mcp"].(map[string]any)
	if !ok {
		return errors.New("MCP server not found")
	}
	entry, ok := mcpMap[name].(map[string]any)
	if !ok {
		return errors.New("MCP server not found")
	}
	entry["enabled"] = enabled
	encoded, err := encodeJSONObject(root)
	if err != nil {
		return errors.New("failed encoding OpenCode config")
	}
	return writeFileAtomicFollowSymlink(path, encoded)
}

// --- Antigravity (~/.gemini/antigravity/mcp_config.json -> ~/.gemini/config/mcp_config.json) ---

func listAntigravityMCP(home string) ([]MCPServer, string) {
	path := resolveAntigravityMCPPath(home)
	data, exists, err := readBoundedFile(path)
	if err != nil {
		return nil, "antigravity: failed reading config"
	}
	if !exists || len(bytes.TrimSpace(data)) == 0 {
		return nil, ""
	}
	root, err := decodeJSONObject(data)
	if err != nil {
		return nil, "antigravity: malformed mcp_config.json"
	}
	rawMap, ok := root["mcpServers"].(map[string]any)
	if !ok || len(rawMap) == 0 {
		return nil, ""
	}
	source := abbreviateHome(home, path)
	var out []MCPServer
	for name, val := range rawMap {
		if !validMCPName(name) {
			continue
		}
		entry, ok := val.(map[string]any)
		if !ok {
			continue
		}
		disabled := false
		if b, ok := entry["disabled"].(bool); ok {
			disabled = b
		}
		transport := "stdio"
		summary := ""
		if cmdStr, ok := entry["command"].(string); ok {
			summary = sanitizeCommandSummary(cmdStr)
		}
		if rawURL, ok := entry["serverUrl"].(string); ok && strings.TrimSpace(rawURL) != "" {
			transport = "remote"
			summary = sanitizeURLSummary(rawURL)
		} else if rawURL, ok := entry["url"].(string); ok && strings.TrimSpace(rawURL) != "" {
			transport = "remote"
			summary = sanitizeURLSummary(rawURL)
		}
		if summary == "" {
			summary = transport
		}
		out = append(out, MCPServer{
			ID:        "antigravity:user:" + name,
			Runtime:   "antigravity",
			Name:      name,
			Scope:     "user",
			Transport: transport,
			Summary:   summary,
			Enabled:   !disabled,
			Mutable:   true,
			Source:    source,
			HasEnv:    hasNonEmptySecretField(entry, "env", "headers", "oauth"),
		})
	}
	return out, ""
}

func toggleAntigravityMCP(path, name string, enabled bool) error {
	data, exists, err := readBoundedFile(path)
	if err != nil || !exists {
		return errors.New("Antigravity MCP config not found")
	}
	root, err := decodeJSONObject(data)
	if err != nil {
		return errors.New("Antigravity MCP config is malformed")
	}
	mcpMap, ok := root["mcpServers"].(map[string]any)
	if !ok {
		return errors.New("MCP server not found")
	}
	entry, ok := mcpMap[name].(map[string]any)
	if !ok {
		return errors.New("MCP server not found")
	}
	entry["disabled"] = !enabled
	encoded, err := encodeJSONObject(root)
	if err != nil {
		return errors.New("failed encoding Antigravity MCP config")
	}
	return writeFileAtomicFollowSymlink(path, encoded)
}

// --- Claude Code (~/.claude.json) ---

func workspaceIsDir(ws string) bool {
	if ws == "" || !filepath.IsAbs(ws) {
		return false
	}
	st, err := os.Stat(ws)
	return err == nil && st.IsDir()
}

func readDisabledStringSet(proj map[string]any) map[string]bool {
	set := map[string]bool{}
	if proj == nil {
		return set
	}
	arr, ok := proj["disabledMcpServers"].([]any)
	if !ok {
		return set
	}
	for _, item := range arr {
		if s, ok := item.(string); ok {
			set[s] = true
		}
	}
	return set
}

func resolveClaudeProjectKey(projs map[string]any, ws string) string {
	if projs == nil || ws == "" {
		return ws
	}
	if _, ok := projs[ws]; ok {
		return ws
	}
	if slashWs := filepath.ToSlash(ws); slashWs != ws {
		if _, ok := projs[slashWs]; ok {
			return slashWs
		}
	}
	evalWs := ""
	if resolved, err := filepath.EvalSymlinks(ws); err == nil {
		evalWs = filepath.Clean(resolved)
		if _, ok := projs[evalWs]; ok {
			return evalWs
		}
		if slashEval := filepath.ToSlash(evalWs); slashEval != evalWs {
			if _, ok := projs[slashEval]; ok {
				return slashEval
			}
		}
	}
	if evalWs != "" {
		evalWsSlash := filepath.ToSlash(evalWs)
		keys := make([]string, 0, len(projs))
		for k := range projs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			kClean := filepath.Clean(filepath.FromSlash(k))
			evalK := kClean
			if resolved, err := filepath.EvalSymlinks(kClean); err == nil {
				evalK = filepath.Clean(resolved)
			}
			if evalK == evalWs || filepath.ToSlash(evalK) == evalWsSlash {
				return k
			}
		}
	}
	return ws
}

func listClaudeMCP(home, ws string) ([]MCPServer, string) {
	path := filepath.Join(home, ".claude.json")
	data, exists, err := readBoundedFile(path)
	if err != nil {
		return nil, "claude: failed reading config"
	}
	if !exists || len(bytes.TrimSpace(data)) == 0 {
		return nil, ""
	}
	root, err := decodeJSONObject(data)
	if err != nil {
		return nil, "claude: malformed .claude.json"
	}
	var projObj map[string]any
	if ws != "" {
		if projs, ok := root["projects"].(map[string]any); ok {
			projKey := resolveClaudeProjectKey(projs, ws)
			projObj, _ = projs[projKey].(map[string]any)
		}
	}
	disabledSet := readDisabledStringSet(projObj)
	canMutate := workspaceIsDir(ws)
	immutableReason := ""
	if !canMutate {
		immutableReason = "Open a workspace to toggle Claude Code MCP servers per project"
	}
	source := abbreviateHome(home, path)
	var out []MCPServer

	appendServers := func(scope string, rawMap map[string]any) {
		for name, val := range rawMap {
			if !validMCPName(name) {
				continue
			}
			entry, ok := val.(map[string]any)
			if !ok {
				continue
			}
			transport := "stdio"
			summary := ""
			if rawType, ok := entry["type"].(string); ok {
				switch strings.ToLower(strings.TrimSpace(rawType)) {
				case "http", "sse", "ws", "remote":
					transport = strings.ToLower(strings.TrimSpace(rawType))
				case "stdio":
					transport = "stdio"
				}
			}
			if cmdStr, ok := entry["command"].(string); ok {
				summary = sanitizeCommandSummary(cmdStr)
			}
			if rawURL, ok := entry["url"].(string); ok && strings.TrimSpace(rawURL) != "" {
				if transport == "stdio" {
					transport = "http"
				}
				summary = sanitizeURLSummary(rawURL)
			}
			if summary == "" {
				summary = transport
			}
			out = append(out, MCPServer{
				ID:              "claude:" + scope + ":" + name,
				Runtime:         "claude",
				Name:            name,
				Scope:           scope,
				Transport:       transport,
				Summary:         summary,
				Enabled:         !disabledSet[name],
				Mutable:         canMutate,
				ImmutableReason: immutableReason,
				Source:          source,
				HasEnv:          hasNonEmptySecretField(entry, "env", "headers", "oauth"),
			})
		}
	}

	if userMap, ok := root["mcpServers"].(map[string]any); ok {
		appendServers("user", userMap)
	}
	if projObj != nil {
		if projMap, ok := projObj["mcpServers"].(map[string]any); ok {
			appendServers("project", projMap)
		}
	}
	return out, ""
}

func toggleClaudeMCP(path, ws, scope, name string, enabled bool) error {
	if !workspaceIsDir(ws) {
		return errors.New("open a workspace to toggle Claude Code MCP servers per project")
	}
	data, exists, err := readBoundedFile(path)
	if err != nil || !exists {
		return errors.New("Claude Code config not found")
	}
	root, err := decodeJSONObject(data)
	if err != nil {
		return errors.New("Claude Code config is malformed")
	}
	var projs map[string]any
	if rawProjs, exists := root["projects"]; exists && rawProjs != nil {
		var ok bool
		projs, ok = rawProjs.(map[string]any)
		if !ok {
			return errors.New("Claude Code projects field is not an object")
		}
	} else {
		projs = map[string]any{}
		root["projects"] = projs
	}
	projKey := resolveClaudeProjectKey(projs, ws)
	projObj, ok := projs[projKey].(map[string]any)
	if !ok {
		projObj = map[string]any{}
		projs[projKey] = projObj
	}
	var targetMap map[string]any
	if scope == "user" {
		targetMap, _ = root["mcpServers"].(map[string]any)
	} else {
		targetMap, _ = projObj["mcpServers"].(map[string]any)
	}
	if _, found := targetMap[name]; !found {
		return errors.New("MCP server not found")
	}

	disabledSet := readDisabledStringSet(projObj)
	if enabled {
		delete(disabledSet, name)
	} else {
		disabledSet[name] = true
	}
	disabledList := make([]string, 0, len(disabledSet))
	for k := range disabledSet {
		disabledList = append(disabledList, k)
	}
	sort.Strings(disabledList)
	projObj["disabledMcpServers"] = disabledList

	encoded, err := encodeJSONObject(root)
	if err != nil {
		return errors.New("failed encoding Claude Code config")
	}
	return writeFileAtomicFollowSymlink(path, encoded)
}

// --- Codex (~/.codex/config.toml) surgical line-preserving parser/editor ---

type codexMCPEntry struct {
	name      string
	enabled   bool
	command   string
	args      []string
	url       string
	hasEnv    bool
	ambiguous bool
	headerIdx int
	endIdx    int // exclusive line index of section body
}

func isTOMLArrayHeader(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "[[")
}

func unquoteTOMLKey(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	if s[0] == '"' || s[0] == '\'' {
		return unquoteTOMLString(s)
	}
	return s, true
}

func advanceTOMLScanState(line, multiQuote string, delimDepth int) (string, int) {
	for i := 0; i < len(line); {
		if multiQuote != "" {
			if strings.HasPrefix(line[i:], multiQuote) {
				i += 3
				multiQuote = ""
				continue
			}
			if multiQuote == `"""` && line[i] == '\\' && i+1 < len(line) {
				i += 2
				continue
			}
			i++
			continue
		}
		c := line[i]
		if c == '#' {
			break
		}
		if strings.HasPrefix(line[i:], `"""`) {
			multiQuote = `"""`
			i += 3
			continue
		}
		if strings.HasPrefix(line[i:], `'''`) {
			multiQuote = `'''`
			i += 3
			continue
		}
		if c == '"' {
			i++
			for i < len(line) {
				if line[i] == '\\' && i+1 < len(line) {
					i += 2
					continue
				}
				if line[i] == '"' {
					i++
					break
				}
				i++
			}
			continue
		}
		if c == '\'' {
			i++
			for i < len(line) {
				if line[i] == '\'' {
					i++
					break
				}
				i++
			}
			continue
		}
		if c == '[' || c == '{' {
			delimDepth++
		} else if (c == ']' || c == '}') && delimDepth > 0 {
			delimDepth--
		}
		i++
	}
	return multiQuote, delimDepth
}

func isNonEmptyTOMLValue(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if u, ok := unquoteTOMLString(s); ok {
		return strings.TrimSpace(u) != ""
	}
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		return strings.TrimSpace(s[1:len(s)-1]) != ""
	}
	return true
}

func parseTOMLHeader(line string) ([]string, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "[[") {
		return nil, false
	}
	// Find matching ']' outside quotes.
	quote := byte(0)
	escaped := false
	closeIdx := -1
	for i := 1; i < len(trimmed); i++ {
		c := trimmed[i]
		if quote != 0 {
			if quote == '"' && escaped {
				escaped = false
				continue
			}
			if quote == '"' && c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == ']' {
			closeIdx = i
			break
		}
		if c == '#' {
			return nil, false
		}
	}
	if closeIdx < 0 {
		return nil, false
	}
	rest := strings.TrimSpace(trimmed[closeIdx+1:])
	if rest != "" && !strings.HasPrefix(rest, "#") {
		return nil, false
	}
	inner := strings.TrimSpace(trimmed[1:closeIdx])
	if inner == "" {
		return nil, false
	}
	return splitTOMLKeyPath(inner)
}

func splitTOMLKeyPath(s string) ([]string, bool) {
	var parts []string
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		if s[i] == '"' || s[i] == '\'' {
			q := s[i]
			i++
			var b strings.Builder
			closed := false
			for i < len(s) {
				c := s[i]
				i++
				if q == '"' && c == '\\' && i < len(s) {
					esc := s[i]
					i++
					b.WriteByte(esc)
					continue
				}
				if c == q {
					closed = true
					break
				}
				b.WriteByte(c)
			}
			if !closed {
				return nil, false
			}
			parts = append(parts, b.String())
		} else {
			start := i
			for i < len(s) && s[i] != '.' && s[i] != ' ' && s[i] != '\t' {
				i++
			}
			seg := s[start:i]
			if seg == "" {
				return nil, false
			}
			parts = append(parts, seg)
		}
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i < len(s) {
			if s[i] != '.' {
				return nil, false
			}
			i++
			if i >= len(s) {
				return nil, false
			}
		}
	}
	return parts, len(parts) > 0
}

func splitTOMLKeyValue(line string) (key, rawVal, comment string, ok bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "[") {
		return "", "", "", false
	}
	eq := -1
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if quote == '"' && c == '\\' && i+1 < len(line) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '#' {
			return "", "", "", false
		}
		if c == '=' {
			eq = i
			break
		}
	}
	if eq < 0 {
		return "", "", "", false
	}
	key, ok = unquoteTOMLKey(line[:eq])
	if !ok {
		return "", "", "", false
	}
	after := line[eq+1:]
	quote = 0
	commentIdx := -1
	for i := 0; i < len(after); i++ {
		c := after[i]
		if quote != 0 {
			if quote == '"' && c == '\\' && i+1 < len(after) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '#' {
			commentIdx = i
			break
		}
	}
	if commentIdx >= 0 {
		comment = after[commentIdx:]
		after = after[:commentIdx]
	}
	return key, strings.TrimSpace(after), comment, key != ""
}

func unquoteTOMLString(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if u, err := strconv.Unquote(s); err == nil {
			return u, true
		}
		return s[1 : len(s)-1], true
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return s[1 : len(s)-1], true
	}
	return "", false
}

func parseTOMLStringArray(raw string) ([]string, bool) {
	s := strings.TrimSpace(raw)
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil, false
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return []string{}, true
	}
	var out []string
	i := 0
	for i < len(inner) {
		for i < len(inner) && (inner[i] == ' ' || inner[i] == '\t') {
			i++
		}
		if i >= len(inner) {
			break
		}
		q := inner[i]
		if q != '"' && q != '\'' {
			return nil, false
		}
		start := i
		i++
		closed := false
		for i < len(inner) {
			c := inner[i]
			if q == '"' && c == '\\' && i+1 < len(inner) {
				i += 2
				continue
			}
			if c == q {
				i++
				closed = true
				break
			}
			i++
		}
		if !closed {
			return nil, false
		}
		val, ok := unquoteTOMLString(inner[start:i])
		if !ok {
			return nil, false
		}
		out = append(out, val)
		for i < len(inner) && (inner[i] == ' ' || inner[i] == '\t') {
			i++
		}
		if i < len(inner) {
			if inner[i] != ',' {
				return nil, false
			}
			i++
		}
	}
	return out, true
}

func splitLinesPreserveEOL(data []byte) (lines []string, eol string, hasTrailingNL, hasBOM bool) {
	raw := string(data)
	if strings.HasPrefix(raw, "\xef\xbb\xbf") {
		hasBOM = true
		raw = raw[3:]
	}
	eol = "\n"
	if strings.Contains(raw, "\r\n") {
		eol = "\r\n"
	}
	hasTrailingNL = strings.HasSuffix(raw, "\n")
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	if hasTrailingNL {
		norm = strings.TrimSuffix(norm, "\n")
	}
	if norm == "" {
		return nil, eol, hasTrailingNL, hasBOM
	}
	return strings.Split(norm, "\n"), eol, hasTrailingNL, hasBOM
}

func parseCodexMCP(lines []string) map[string]*codexMCPEntry {
	entries := map[string]*codexMCPEntry{}
	pendingEnv := map[string]bool{}
	var active *codexMCPEntry
	multiQuote := ""
	delimDepth := 0

	for i, line := range lines {
		inTopLevel := multiQuote == "" && delimDepth == 0
		if inTopLevel {
			if isTOMLArrayHeader(line) {
				if active != nil && active.endIdx == 0 {
					active.endIdx = i
				}
				active = nil
				multiQuote, delimDepth = advanceTOMLScanState(line, multiQuote, delimDepth)
				continue
			}
			if segs, ok := parseTOMLHeader(line); ok {
				if active != nil && active.endIdx == 0 {
					active.endIdx = i
				}
				active = nil
				if len(segs) == 2 && segs[0] == "mcp_servers" && validMCPName(segs[1]) {
					e := entries[segs[1]]
					if e == nil {
						e = &codexMCPEntry{name: segs[1], enabled: true, hasEnv: pendingEnv[segs[1]]}
						entries[segs[1]] = e
					}
					e.headerIdx = i
					e.endIdx = 0
					active = e
				} else if len(segs) >= 3 && segs[0] == "mcp_servers" {
					sub := strings.ToLower(segs[2])
					if sub == "env" || sub == "headers" || sub == "http_headers" || sub == "env_http_headers" || sub == "oauth" {
						pendingEnv[segs[1]] = true
						if e := entries[segs[1]]; e != nil {
							e.hasEnv = true
						}
					}
				}
				continue
			}
		}
		if active != nil && inTopLevel {
			if key, val, _, ok := splitTOMLKeyValue(line); ok {
				switch {
				case key == "enabled":
					if val == "true" {
						active.enabled = true
					} else if val == "false" {
						active.enabled = false
					}
				case key == "command":
					if u, ok := unquoteTOMLString(val); ok {
						active.command = u
					}
				case key == "args":
					if arr, ok := parseTOMLStringArray(val); ok {
						active.args = arr
					}
				case key == "url":
					if u, ok := unquoteTOMLString(val); ok {
						active.url = u
					}
				case key == "env" || key == "headers" || key == "http_headers" || key == "env_http_headers" || key == "bearer_token_env_var" || key == "oauth" ||
					strings.HasPrefix(key, "env.") || strings.HasPrefix(key, "headers.") || strings.HasPrefix(key, "http_headers.") || strings.HasPrefix(key, "env_http_headers.") || strings.HasPrefix(key, "oauth."):
					if isNonEmptyTOMLValue(val) {
						active.hasEnv = true
					}
				}
			}
		}
		multiQuote, delimDepth = advanceTOMLScanState(line, multiQuote, delimDepth)
	}
	if active != nil && active.endIdx == 0 {
		active.endIdx = len(lines)
		if multiQuote != "" || delimDepth != 0 {
			active.ambiguous = true
		}
	}
	return entries
}

func listCodexMCP(home string) ([]MCPServer, string) {
	path := filepath.Join(home, ".codex", "config.toml")
	data, exists, err := readBoundedFile(path)
	if err != nil {
		return nil, "codex: failed reading config"
	}
	if !exists || len(bytes.TrimSpace(data)) == 0 {
		return nil, ""
	}
	lines, _, _, _ := splitLinesPreserveEOL(data)
	entries := parseCodexMCP(lines)
	source := abbreviateHome(home, path)
	out := make([]MCPServer, 0, len(entries))
	for _, e := range entries {
		transport := "stdio"
		summary := sanitizeCommandSummary(e.command)
		if strings.TrimSpace(e.url) != "" {
			transport = "http"
			summary = sanitizeURLSummary(e.url)
		}
		if summary == "" {
			summary = transport
		}
		mutable := !e.ambiguous
		reason := ""
		if e.ambiguous {
			reason = "Unsupported multi-line TOML syntax in this server block"
		}
		out = append(out, MCPServer{
			ID:              "codex:user:" + e.name,
			Runtime:         "codex",
			Name:            e.name,
			Scope:           "user",
			Transport:       transport,
			Summary:         summary,
			Enabled:         e.enabled,
			Mutable:         mutable,
			ImmutableReason: reason,
			Source:          source,
			HasEnv:          e.hasEnv,
		})
	}
	return out, ""
}

func toggleCodexMCP(path, name string, enabled bool) error {
	data, exists, err := readBoundedFile(path)
	if err != nil || !exists {
		return errors.New("Codex config not found")
	}
	lines, eol, hasTrailingNL, hasBOM := splitLinesPreserveEOL(data)
	entries := parseCodexMCP(lines)
	entry := entries[name]
	if entry == nil {
		return errors.New("MCP server not found")
	}
	if entry.ambiguous {
		return errors.New("cannot safely edit multi-line TOML syntax in this server block")
	}
	boolText := "false"
	if enabled {
		boolText = "true"
	}

	replaced := false
	multiQuote := ""
	delimDepth := 0
	for i := entry.headerIdx + 1; i < entry.endIdx; i++ {
		if multiQuote == "" && delimDepth == 0 {
			key, _, comment, ok := splitTOMLKeyValue(lines[i])
			if ok && key == "enabled" {
				// Preserve leading indentation and optional inline comment verbatim.
				indentEnd := 0
				for indentEnd < len(lines[i]) && (lines[i][indentEnd] == ' ' || lines[i][indentEnd] == '\t') {
					indentEnd++
				}
				updated := lines[i][:indentEnd] + "enabled = " + boolText
				if comment != "" {
					updated += " " + comment
				}
				lines[i] = updated
				replaced = true
				break
			}
		}
		multiQuote, delimDepth = advanceTOMLScanState(lines[i], multiQuote, delimDepth)
	}
	if !replaced {
		insertAt := entry.headerIdx + 1
		newLines := make([]string, 0, len(lines)+1)
		newLines = append(newLines, lines[:insertAt]...)
		newLines = append(newLines, "enabled = "+boolText)
		newLines = append(newLines, lines[insertAt:]...)
		lines = newLines
	}

	out := strings.Join(lines, eol)
	if hasTrailingNL {
		out += eol
	}
	if hasBOM {
		out = "\xef\xbb\xbf" + out
	}
	return writeFileAtomicFollowSymlink(path, []byte(out))
}
