package extensions

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type mcpAgentSpec struct {
	id       string
	label    string
	binaries []string
}

var canonicalMCPAgents = []mcpAgentSpec{
	{id: "antigravity", label: "Antigravity", binaries: []string{"agy", "antigravity"}},
	{id: "codex", label: "Codex", binaries: []string{"codex"}},
	{id: "claude", label: "Claude Code", binaries: []string{"claude"}},
	{id: "opencode", label: "OpenCode", binaries: []string{"opencode"}},
}

func normalizeMCPAgentID(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "antigravity", "agy":
		return "antigravity"
	case "codex":
		return "codex"
	case "claude", "claude-code":
		return "claude"
	case "opencode":
		return "opencode"
	case "all":
		return "all"
	default:
		return ""
	}
}

func agentConfigPath(home, agentID string) string {
	switch agentID {
	case "antigravity":
		return resolveAntigravityMCPPath(home)
	case "codex":
		return filepath.Join(home, ".codex", "config.toml")
	case "claude":
		return filepath.Join(home, ".claude.json")
	case "opencode":
		return filepath.Join(home, ".config", "opencode", "opencode.json")
	default:
		return ""
	}
}

func agentInstalled(opts Options, home string, spec mcpAgentSpec) bool {
	look := opts.LookPath
	if look == nil {
		look = exec.LookPath
	}
	for _, bin := range spec.binaries {
		if p, err := look(bin); err == nil && strings.TrimSpace(p) != "" {
			return true
		}
	}
	if home == "" {
		return false
	}
	var probes []string
	switch spec.id {
	case "antigravity":
		probes = []string{
			filepath.Join(home, ".gemini", "antigravity"),
			filepath.Join(home, ".gemini", "config", "mcp_config.json"),
		}
	case "codex":
		probes = []string{filepath.Join(home, ".codex")}
	case "claude":
		probes = []string{
			filepath.Join(home, ".claude.json"),
			filepath.Join(home, ".claude"),
		}
	case "opencode":
		probes = []string{filepath.Join(home, ".config", "opencode")}
	}
	for _, p := range probes {
		if _, err := os.Lstat(p); err == nil {
			return true
		}
	}
	return false
}

// InspectStdioMCPServer reports install and registration status for serverName across
// Antigravity, Codex, Claude Code, and OpenCode without mutating any configuration file.
func InspectStdioMCPServer(opts Options, serverName, command string, args []string) []StdioMCPAgentStatus {
	home, ws := resolveOptions(opts)
	out := make([]StdioMCPAgentStatus, 0, len(canonicalMCPAgents))
	for _, spec := range canonicalMCPAgents {
		st := StdioMCPAgentStatus{
			Agent:     spec.id,
			Label:     spec.label,
			Installed: agentInstalled(opts, home, spec),
		}
		if home == "" {
			st.Error = "home directory unavailable"
			out = append(out, st)
			continue
		}
		cfgPath := agentConfigPath(home, spec.id)
		st.ConfigPath = abbreviateHome(home, cfgPath)
		inspectSingleAgentMCP(&st, cfgPath, ws, serverName, command, args)
		out = append(out, st)
	}
	return out
}

func inspectSingleAgentMCP(st *StdioMCPAgentStatus, cfgPath, ws, serverName, command string, args []string) {
	data, exists, err := readBoundedFile(cfgPath)
	if err != nil {
		st.Error = err.Error()
		return
	}
	if !exists || len(bytes.TrimSpace(data)) == 0 {
		return
	}
	switch st.Agent {
	case "antigravity":
		root, err := decodeJSONObject(data)
		if err != nil {
			st.Error = "malformed mcp_config.json"
			return
		}
		rawMap, _ := root["mcpServers"].(map[string]any)
		entry, ok := rawMap[serverName].(map[string]any)
		if !ok {
			return
		}
		disabled, _ := entry["disabled"].(bool)
		st.Registered = !disabled
		st.Disabled = disabled
		gotCmd, _ := entry["command"].(string)
		gotArgs := anyToStringSlice(entry["args"])
		if command != "" && (gotCmd != command || !slices.Equal(gotArgs, args)) {
			st.NeedsUpdate = true
		}

	case "codex":
		lines, _, _, _ := splitLinesPreserveEOL(data)
		entries := parseCodexMCP(lines)
		entry := entries[serverName]
		if entry == nil {
			return
		}
		if entry.ambiguous {
			st.Error = "unsupported multi-line TOML syntax in existing server block"
			st.Registered = entry.enabled
			st.Disabled = !entry.enabled
			return
		}
		st.Registered = entry.enabled
		st.Disabled = !entry.enabled
		if command != "" && (entry.command != command || !slices.Equal(entry.args, args)) {
			st.NeedsUpdate = true
		}

	case "claude":
		root, err := decodeJSONObject(data)
		if err != nil {
			st.Error = "malformed .claude.json"
			return
		}
		rawMap, _ := root["mcpServers"].(map[string]any)
		entry, ok := rawMap[serverName].(map[string]any)
		if !ok {
			return
		}
		disabled := false
		if ws != "" {
			if projs, ok := root["projects"].(map[string]any); ok {
				projKey := resolveClaudeProjectKey(projs, ws)
				if projObj, ok := projs[projKey].(map[string]any); ok {
					disabled = readDisabledStringSet(projObj)[serverName]
				}
			}
		}
		st.Registered = !disabled
		st.Disabled = disabled
		gotCmd, _ := entry["command"].(string)
		gotArgs := anyToStringSlice(entry["args"])
		if command != "" && (gotCmd != command || !slices.Equal(gotArgs, args)) {
			st.NeedsUpdate = true
		}

	case "opencode":
		root, err := decodeJSONObject(data)
		if err != nil {
			st.Error = "malformed opencode.json"
			return
		}
		rawMap, _ := root["mcp"].(map[string]any)
		entry, ok := rawMap[serverName].(map[string]any)
		if !ok {
			return
		}
		enabled := true
		if b, ok := entry["enabled"].(bool); ok {
			enabled = b
		}
		st.Registered = enabled
		st.Disabled = !enabled
		if command != "" {
			wantCmd := append([]string{command}, args...)
			gotCmd := anyToStringSlice(entry["command"])
			if !slices.Equal(gotCmd, wantCmd) {
				st.NeedsUpdate = true
			}
		}
	}
}

func anyToStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		if ss, ok2 := v.([]string); ok2 {
			return ss
		}
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			return nil
		}
		out = append(out, s)
	}
	return out
}

// RegisterStdioMCPServer registers (enabled=true) or removes (enabled=false) a stdio MCP server
// across one runtime ("antigravity", "codex", "claude", "opencode") or "all".
func RegisterStdioMCPServer(opts Options, agent, serverName, command string, args []string, enabled bool) (RegisterStdioMCPResult, error) {
	home, ws := resolveOptions(opts)
	if home == "" {
		return RegisterStdioMCPResult{}, errors.New("home directory unavailable")
	}
	normAgent := normalizeMCPAgentID(agent)
	if normAgent == "" {
		return RegisterStdioMCPResult{}, fmt.Errorf("unsupported agent runtime: %s", agent)
	}
	if !validMCPName(serverName) {
		return RegisterStdioMCPResult{}, errors.New("invalid MCP server name")
	}
	if enabled && strings.TrimSpace(command) == "" {
		return RegisterStdioMCPResult{}, errors.New("MCP command is required")
	}

	writeMu.Lock()
	defer writeMu.Unlock()

	var targets []mcpAgentSpec
	if normAgent == "all" {
		statuses := InspectStdioMCPServer(opts, serverName, command, args)
		byID := make(map[string]StdioMCPAgentStatus, len(statuses))
		for _, s := range statuses {
			byID[s.Agent] = s
		}
		for _, spec := range canonicalMCPAgents {
			st := byID[spec.id]
			if enabled {
				if st.Installed {
					targets = append(targets, spec)
				}
			} else if st.Registered || st.Disabled || st.NeedsUpdate {
				targets = append(targets, spec)
			}
		}
		if enabled && len(targets) == 0 {
			return RegisterStdioMCPResult{}, errors.New("no supported agent runtimes detected on this host")
		}
	} else {
		for _, spec := range canonicalMCPAgents {
			if spec.id == normAgent {
				targets = append(targets, spec)
				break
			}
		}
	}

	changed := make([]string, 0, len(targets))
	for _, spec := range targets {
		cfgPath := agentConfigPath(home, spec.id)
		var didChange bool
		var err error
		switch spec.id {
		case "antigravity":
			didChange, err = upsertOrRemoveAntigravityMCP(cfgPath, serverName, command, args, enabled)
		case "codex":
			didChange, err = upsertOrRemoveCodexMCP(cfgPath, serverName, command, args, enabled)
		case "claude":
			didChange, err = upsertOrRemoveClaudeMCP(cfgPath, ws, serverName, command, args, enabled)
		case "opencode":
			didChange, err = upsertOrRemoveOpenCodeMCP(cfgPath, serverName, command, args, enabled)
		}
		if err != nil {
			return RegisterStdioMCPResult{}, fmt.Errorf("%s: %w", spec.label, err)
		}
		if didChange {
			changed = append(changed, spec.id)
		}
	}

	return RegisterStdioMCPResult{
		OK:      true,
		Agent:   normAgent,
		Enabled: enabled,
		Changed: changed,
		Note:    applySessionNote,
		Agents:  InspectStdioMCPServer(opts, serverName, command, args),
	}, nil
}

func upsertOrRemoveAntigravityMCP(path, serverName, command string, args []string, enabled bool) (bool, error) {
	data, exists, err := readBoundedFile(path)
	if err != nil {
		return false, err
	}
	var root map[string]any
	if !exists || len(bytes.TrimSpace(data)) == 0 {
		if !enabled {
			return false, nil
		}
		root = map[string]any{}
	} else {
		root, err = decodeJSONObject(data)
		if err != nil {
			return false, errors.New("malformed mcp_config.json")
		}
	}
	var mcpMap map[string]any
	if raw, ok := root["mcpServers"]; ok && raw != nil {
		mcpMap, ok = raw.(map[string]any)
		if !ok {
			return false, errors.New("mcpServers field is not an object")
		}
	} else {
		if !enabled {
			return false, nil
		}
		mcpMap = map[string]any{}
		root["mcpServers"] = mcpMap
	}

	if enabled {
		mcpMap[serverName] = map[string]any{
			"command": command,
			"args":    append([]string(nil), args...),
		}
	} else {
		if _, found := mcpMap[serverName]; !found {
			return false, nil
		}
		delete(mcpMap, serverName)
	}
	encoded, err := encodeJSONObject(root)
	if err != nil {
		return false, errors.New("failed encoding Antigravity MCP config")
	}
	if err := writeFileAtomicFollowSymlink(path, encoded); err != nil {
		return false, err
	}
	return true, nil
}

func upsertOrRemoveOpenCodeMCP(path, serverName, command string, args []string, enabled bool) (bool, error) {
	data, exists, err := readBoundedFile(path)
	if err != nil {
		return false, err
	}
	var root map[string]any
	if !exists || len(bytes.TrimSpace(data)) == 0 {
		if !enabled {
			return false, nil
		}
		root = map[string]any{
			"$schema": "https://opencode.ai/config.json",
		}
	} else {
		root, err = decodeJSONObject(data)
		if err != nil {
			return false, errors.New("malformed opencode.json")
		}
	}
	var mcpMap map[string]any
	if raw, ok := root["mcp"]; ok && raw != nil {
		mcpMap, ok = raw.(map[string]any)
		if !ok {
			return false, errors.New("mcp field is not an object")
		}
	} else {
		if !enabled {
			return false, nil
		}
		mcpMap = map[string]any{}
		root["mcp"] = mcpMap
	}

	if enabled {
		fullCmd := make([]string, 0, 1+len(args))
		fullCmd = append(fullCmd, command)
		fullCmd = append(fullCmd, args...)
		mcpMap[serverName] = map[string]any{
			"type":    "local",
			"command": fullCmd,
			"enabled": true,
		}
	} else {
		if _, found := mcpMap[serverName]; !found {
			return false, nil
		}
		delete(mcpMap, serverName)
	}
	encoded, err := encodeJSONObject(root)
	if err != nil {
		return false, errors.New("failed encoding OpenCode config")
	}
	if err := writeFileAtomicFollowSymlink(path, encoded); err != nil {
		return false, err
	}
	return true, nil
}

func upsertOrRemoveClaudeMCP(path, ws, serverName, command string, args []string, enabled bool) (bool, error) {
	data, exists, err := readBoundedFile(path)
	if err != nil {
		return false, err
	}
	var root map[string]any
	if !exists || len(bytes.TrimSpace(data)) == 0 {
		if !enabled {
			return false, nil
		}
		root = map[string]any{}
	} else {
		root, err = decodeJSONObject(data)
		if err != nil {
			return false, errors.New("malformed .claude.json")
		}
	}

	var mcpMap map[string]any
	if raw, ok := root["mcpServers"]; ok && raw != nil {
		mcpMap, ok = raw.(map[string]any)
		if !ok {
			return false, errors.New("mcpServers field is not an object")
		}
	} else {
		if !enabled {
			return false, nil
		}
		mcpMap = map[string]any{}
		root["mcpServers"] = mcpMap
	}

	changed := false
	if enabled {
		mcpMap[serverName] = map[string]any{
			"type":    "stdio",
			"command": command,
			"args":    append([]string(nil), args...),
			"env":     map[string]any{},
		}
		changed = true
	} else if _, found := mcpMap[serverName]; found {
		delete(mcpMap, serverName)
		changed = true
	}

	// Keep project-level disabledMcpServers consistent when a workspace is known.
	if ws != "" {
		if projs, ok := root["projects"].(map[string]any); ok {
			projKey := resolveClaudeProjectKey(projs, ws)
			if projObj, ok := projs[projKey].(map[string]any); ok {
				disabledSet := readDisabledStringSet(projObj)
				if disabledSet[serverName] {
					delete(disabledSet, serverName)
					list := make([]string, 0, len(disabledSet))
					for k := range disabledSet {
						list = append(list, k)
					}
					sort.Strings(list)
					projObj["disabledMcpServers"] = list
					changed = true
				}
			}
		}
	}

	if !changed {
		return false, nil
	}
	encoded, err := encodeJSONObject(root)
	if err != nil {
		return false, errors.New("failed encoding Claude Code config")
	}
	if err := writeFileAtomicFollowSymlink(path, encoded); err != nil {
		return false, err
	}
	return true, nil
}

func formatTOMLStringArray(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = strconv.Quote(v)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func formatCodexMCPHeader(serverName string) string {
	for i := 0; i < len(serverName); i++ {
		c := serverName[i]
		isBare := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
		if !isBare {
			return "[mcp_servers." + strconv.Quote(serverName) + "]"
		}
	}
	return "[mcp_servers." + serverName + "]"
}

func buildCodexMCPSection(serverName, command string, args []string) []string {
	return []string{
		formatCodexMCPHeader(serverName),
		"command = " + strconv.Quote(command),
		"args = " + formatTOMLStringArray(args),
		"enabled = true",
	}
}

func upsertOrRemoveCodexMCP(path, serverName, command string, args []string, enabled bool) (bool, error) {
	data, exists, err := readBoundedFile(path)
	if err != nil {
		return false, err
	}
	if !exists || len(bytes.TrimSpace(data)) == 0 {
		if !enabled {
			return false, nil
		}
		block := buildCodexMCPSection(serverName, command, args)
		content := strings.Join(block, "\n") + "\n"
		if err := writeFileAtomicFollowSymlink(path, []byte(content)); err != nil {
			return false, err
		}
		return true, nil
	}

	lines, eol, hasTrailingNL, hasBOM := splitLinesPreserveEOL(data)
	entries := parseCodexMCP(lines)
	existing := entries[serverName]
	if existing != nil && existing.ambiguous {
		return false, errors.New("cannot safely edit multi-line TOML syntax in existing server block")
	}

	if enabled {
		block := buildCodexMCPSection(serverName, command, args)
		if existing != nil {
			trailingBlank := existing.endIdx > existing.headerIdx+1 &&
				existing.endIdx < len(lines) &&
				strings.TrimSpace(lines[existing.endIdx-1]) == ""
			newLines := make([]string, 0, len(lines)+len(block)+1)
			newLines = append(newLines, lines[:existing.headerIdx]...)
			newLines = append(newLines, block...)
			if trailingBlank {
				newLines = append(newLines, "")
			}
			newLines = append(newLines, lines[existing.endIdx:]...)
			lines = newLines
		} else {
			newLines := make([]string, 0, len(lines)+len(block)+1)
			newLines = append(newLines, lines...)
			if len(newLines) > 0 && strings.TrimSpace(newLines[len(newLines)-1]) != "" {
				newLines = append(newLines, "")
			}
			newLines = append(newLines, block...)
			lines = newLines
		}
	} else {
		// Remove [mcp_servers.<name>] and any [mcp_servers.<name>.*] subtables.
		filtered := make([]string, 0, len(lines))
		skip := false
		removed := false
		multiQuote := ""
		delimDepth := 0
		for _, line := range lines {
			inTopLevel := multiQuote == "" && delimDepth == 0
			if inTopLevel {
				if isTOMLArrayHeader(line) {
					skip = false
				} else if segs, ok := parseTOMLHeader(line); ok {
					if len(segs) >= 2 && segs[0] == "mcp_servers" && segs[1] == serverName {
						skip = true
						removed = true
						continue
					}
					skip = false
				}
			}
			multiQuote, delimDepth = advanceTOMLScanState(line, multiQuote, delimDepth)
			if skip {
				continue
			}
			filtered = append(filtered, line)
		}
		if !removed {
			return false, nil
		}
		// Collapse consecutive blank lines left behind by section removal and trim trailing blank lines.
		cleaned := make([]string, 0, len(filtered))
		prevBlank := false
		for _, line := range filtered {
			isBlank := strings.TrimSpace(line) == ""
			if isBlank && prevBlank {
				continue
			}
			cleaned = append(cleaned, line)
			prevBlank = isBlank
		}
		for len(cleaned) > 0 && strings.TrimSpace(cleaned[len(cleaned)-1]) == "" {
			cleaned = cleaned[:len(cleaned)-1]
		}
		lines = cleaned
	}

	var out string
	if len(lines) > 0 {
		out = strings.Join(lines, eol)
		if hasTrailingNL {
			out += eol
		}
	}
	if hasBOM {
		out = "\xef\xbb\xbf" + out
	}
	if err := writeFileAtomicFollowSymlink(path, []byte(out)); err != nil {
		return false, err
	}
	return true, nil
}
