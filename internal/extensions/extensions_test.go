package extensions

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexTOMLParsingAndSurgicalToggle(t *testing.T) {
	home := t.TempDir()
	codexDir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(codexDir, "config.toml")
	orig := "# top comment\r\n" +
		"[mcp_servers.gitnexus]\r\n" +
		"command = \"/usr/sbin/gitnexus\"\r\n" +
		"args = [\"--token=SUPER_SECRET_TOKEN\"]\r\n" +
		"\r\n" +
		"[mcp_servers.gitnexus.env]\r\n" +
		"API_KEY = \"SUPER_SECRET_TOKEN\"\r\n" +
		"\r\n" +
		"[mcp_servers.\"my-docs\"]\r\n" +
		"url = \"https://user:pass@api.example.com/secret/path?api_key=TOP_SECRET\"\r\n" +
		"enabled = false # parked by user\r\n" +
		"\r\n" +
		"[mcp_servers.\"my-docs\".tools.search]\r\n" +
		"enabled = true\r\n"
	if err := os.WriteFile(cfgPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := Options{HomeDir: home}
	list, warns := ListMCPServers(opts)
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings: %v", warns)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 codex MCP servers, got %d (%+v)", len(list), list)
	}

	// Verify secret redaction across marshaled JSON output.
	rawJSON, err := json.Marshal(List(opts))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rawJSON)
	for _, secret := range []string{"SUPER_SECRET_TOKEN", "TOP_SECRET", "pass", "/secret/path"} {
		if strings.Contains(text, secret) {
			t.Fatalf("secret %q leaked in JSON snapshot: %s", secret, text)
		}
	}

	byName := map[string]MCPServer{}
	for _, s := range list {
		byName[s.Name] = s
	}
	if gn := byName["gitnexus"]; !gn.Enabled || !gn.HasEnv || gn.Summary != "gitnexus" {
		t.Fatalf("unexpected gitnexus summary: %+v", gn)
	}
	if md := byName["my-docs"]; md.Enabled || md.Summary != "https://api.example.com" {
		t.Fatalf("unexpected my-docs summary: %+v", md)
	}

	// Insert enabled = false into gitnexus section.
	res, err := ToggleMCP(opts, "codex:user:gitnexus", false)
	if err != nil {
		t.Fatalf("ToggleMCP gitnexus off: %v", err)
	}
	if res.Item.Enabled {
		t.Fatalf("expected gitnexus disabled, got %+v", res.Item)
	}

	// Flip existing enabled = false -> enabled = true preserving comment and CRLF.
	res2, err := ToggleMCP(opts, "codex:user:my-docs", true)
	if err != nil {
		t.Fatalf("ToggleMCP my-docs on: %v", err)
	}
	if !res2.Item.Enabled {
		t.Fatalf("expected my-docs enabled, got %+v", res2.Item)
	}

	updatedBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	updated := string(updatedBytes)
	if !strings.Contains(updated, "\r\n") {
		t.Fatalf("expected CRLF line endings preserved:\n%s", updated)
	}
	if !strings.Contains(updated, "enabled = true # parked by user") {
		t.Fatalf("expected inline comment preserved:\n%s", updated)
	}
	if !strings.Contains(updated, "[mcp_servers.\"my-docs\".tools.search]\r\nenabled = true") {
		t.Fatalf("expected sub-table untouched:\n%s", updated)
	}
}

func TestJSONRuntimesAntigravitySymlinkOpenCodeAndClaude(t *testing.T) {
	home := t.TempDir()
	ws := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}

	// OpenCode config with large numeric value preserved by UseNumber.
	ocDir := filepath.Join(home, ".config", "opencode")
	if err := os.MkdirAll(ocDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ocPath := filepath.Join(ocDir, "opencode.json")
	if err := os.WriteFile(ocPath, []byte(`{"mcp":{"gitnexus":{"type":"local","command":["/usr/bin/gitnexus","--secret=TOP_SECRET"],"environment":{"TOK":"SUPER_SECRET_TOKEN"}}},"bigId":9007199254740993}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Antigravity symlink pointing to shared config.
	realDir := filepath.Join(home, ".gemini", "config")
	linkDir := filepath.Join(home, ".gemini", "antigravity")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(linkDir, 0o700); err != nil {
		t.Fatal(err)
	}
	realPath := filepath.Join(realDir, "mcp_config.json")
	linkPath := filepath.Join(linkDir, "mcp_config.json")
	if err := os.WriteFile(realPath, []byte(`{"mcpServers":{"gitnexus":{"command":"npx","args":["-y","--key=SUPER_SECRET_TOKEN"],"headers":{"Authorization":"Bearer TOP_SECRET"}}},"keep":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Skipf("symlink unavailable in test env: %v", err)
	}

	// Claude Code config.
	claudePath := filepath.Join(home, ".claude.json")
	if err := os.WriteFile(claudePath, []byte(`{"mcpServers":{"brave":{"type":"stdio","command":"npx","args":["--key=TOP_SECRET"],"env":{"KEY":"SUPER_SECRET_TOKEN"}}},"userID":"keep-me","projects":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Without workspace, Claude server is immutable.
	noWsList, _ := ListMCPServers(Options{HomeDir: home})
	for _, s := range noWsList {
		if s.Runtime == "claude" && s.Mutable {
			t.Fatalf("expected claude server immutable without workspace: %+v", s)
		}
	}

	opts := Options{HomeDir: home, Workspace: ws}
	rawJSON, _ := json.Marshal(List(opts))
	for _, secret := range []string{"SUPER_SECRET_TOKEN", "TOP_SECRET"} {
		if strings.Contains(string(rawJSON), secret) {
			t.Fatalf("secret %q leaked: %s", secret, string(rawJSON))
		}
	}

	// Toggle OpenCode off and confirm large int preserved.
	if res, err := ToggleMCP(opts, "opencode:user:gitnexus", false); err != nil || res.Item.Enabled {
		t.Fatalf("toggle opencode failed: res=%+v err=%v", res, err)
	}
	ocUpdated, _ := os.ReadFile(ocPath)
	if !strings.Contains(string(ocUpdated), "9007199254740993") {
		t.Fatalf("expected exact large integer preserved:\n%s", string(ocUpdated))
	}

	// Toggle Antigravity off and confirm symlink preserved.
	if res, err := ToggleMCP(opts, "antigravity:user:gitnexus", false); err != nil || res.Item.Enabled {
		t.Fatalf("toggle antigravity failed: res=%+v err=%v", res, err)
	}
	linfo, err := os.Lstat(linkPath)
	if err != nil || linfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected antigravity mcp_config.json symlink to remain intact: err=%v mode=%v", err, linfo.Mode())
	}
	agyReal, _ := os.ReadFile(realPath)
	if !strings.Contains(string(agyReal), `"disabled": true`) || !strings.Contains(string(agyReal), `"keep": true`) {
		t.Fatalf("unexpected antigravity target file:\n%s", string(agyReal))
	}

	// Toggle Claude off per workspace and back on.
	if res, err := ToggleMCP(opts, "claude:user:brave", false); err != nil || res.Item.Enabled {
		t.Fatalf("toggle claude off failed: res=%+v err=%v", res, err)
	}
	if res, err := ToggleMCP(opts, "claude:user:brave", true); err != nil || !res.Item.Enabled {
		t.Fatalf("toggle claude on failed: res=%+v err=%v", res, err)
	}
	claudeUpdated, _ := os.ReadFile(claudePath)
	if !strings.Contains(string(claudeUpdated), `"userID": "keep-me"`) {
		t.Fatalf("expected unrelated claude.json keys preserved:\n%s", string(claudeUpdated))
	}
}

func TestSkillsDiscoveryToggleSymlinksAndTraversalGuards(t *testing.T) {
	home := t.TempDir()
	ws := filepath.Join(t.TempDir(), "proj")
	sharedRoot := filepath.Join(home, ".agents", "skills")
	claudeRoot := filepath.Join(home, ".claude", "skills")
	for _, d := range []string{
		filepath.Join(sharedRoot, "real-skill"),
		filepath.Join(sharedRoot, "conflict-skill"),
		filepath.Join(sharedRoot, ".system"),
		claudeRoot,
		ws,
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	front := "---\nname: Real Skill\ndescription: \"Helps test things\"\n---\n# Body\n"
	if err := os.WriteFile(filepath.Join(sharedRoot, "real-skill", "SKILL.md"), []byte(front), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedRoot, ".system", "SKILL.md"), []byte(front), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedRoot, "conflict-skill", "SKILL.md"), []byte(front), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedRoot, "conflict-skill", "SKILL.md.disabled"), []byte(front), 0o600); err != nil {
		t.Fatal(err)
	}
	hasSymlink := os.Symlink(filepath.Join(sharedRoot, "real-skill"), filepath.Join(claudeRoot, "alias-skill")) == nil

	opts := Options{HomeDir: home, Workspace: ws}
	skills, warns := ListSkills(opts)
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings: %v", warns)
	}
	byID := map[string]SkillItem{}
	for _, s := range skills {
		byID[s.ID] = s
	}
	if _, hidden := byID["shared:.system"]; hidden {
		t.Fatalf("hidden .system skill must be skipped: %+v", byID)
	}
	if rs, ok := byID["shared:real-skill"]; !ok || !rs.Enabled || !rs.Mutable || rs.Name != "Real Skill" || rs.Description != "Helps test things" {
		t.Fatalf("unexpected real-skill: %+v", rs)
	}
	if cs, ok := byID["shared:conflict-skill"]; !ok || cs.Mutable {
		t.Fatalf("expected conflict-skill immutable: %+v", cs)
	}
	if hasSymlink {
		if _, exists := byID["claude:alias-skill"]; exists {
			t.Fatalf("expected symlink alias merged into canonical skill, got %+v", byID)
		}
		rs := byID["shared:real-skill"]
		if !rs.Mutable || rs.Symlink || len(rs.Scopes) != 2 || rs.Scopes[0] != "shared" || rs.Scopes[1] != "claude" {
			t.Fatalf("expected real-skill to carry merged scopes [shared claude]: %+v", rs)
		}
		if _, err := ToggleSkill(opts, "claude:alias-skill", false); err == nil {
			t.Fatal("expected symlink skill toggle to fail")
		}
	}

	// Atomic toggle off and back on.
	resOff, err := ToggleSkill(opts, "shared:real-skill", false)
	if err != nil || resOff.Item.Enabled {
		t.Fatalf("toggle skill off failed: res=%+v err=%v", resOff, err)
	}
	if _, err := os.Stat(filepath.Join(sharedRoot, "real-skill", "SKILL.md.disabled")); err != nil {
		t.Fatalf("expected SKILL.md.disabled: %v", err)
	}
	resOn, err := ToggleSkill(opts, "shared:real-skill", true)
	if err != nil || !resOn.Item.Enabled {
		t.Fatalf("toggle skill on failed: res=%+v err=%v", resOn, err)
	}

	// Traversal & invalid ID rejection.
	for _, badID := range []string{"shared:../etc", "shared:.system", "unknown:foo", "shared:a/b", "badid"} {
		if _, err := ToggleSkill(opts, badID, false); err == nil {
			t.Fatalf("expected error for invalid skill id %q", badID)
		}
	}
}

func TestExtensionsSecurityAndEdgeCases(t *testing.T) {
	home := t.TempDir()
	realWs := filepath.Join(t.TempDir(), "real-repo")
	linkWs := filepath.Join(t.TempDir(), "link-repo")
	if err := os.MkdirAll(realWs, 0o700); err != nil {
		t.Fatal(err)
	}
	hasSymlink := os.Symlink(realWs, linkWs) == nil

	// 1. Codex: [[hooks]] terminator, quoted "enabled", multi-line string containing fake header/key,
	//    and shell-style command string redaction.
	codexDir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	codexPath := filepath.Join(codexDir, "config.toml")
	codexOrig := "[mcp_servers.alpha.env]\n" +
		"TOKEN = \"SUPER_SECRET\"\n\n" +
		"[mcp_servers.alpha]\n" +
		"command = \"npx -y some-pkg --token=LEAKED_FLAG\"\n" +
		"note = \"\"\"\n" +
		"[mcp_servers.fake]\n" +
		"enabled = false\n" +
		"\"\"\"\n\n" +
		"[[hooks]]\n" +
		"enabled = true\n\n" +
		"[mcp_servers.quoted]\n" +
		"\"enabled\" = false\n" +
		"command = \"/usr/bin/my-mcp\"\n"
	if err := os.WriteFile(codexPath, []byte(codexOrig), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. OpenCode: URL containing & must not be HTML-escaped on write; trailing JSON rejected.
	ocDir := filepath.Join(home, ".config", "opencode")
	if err := os.MkdirAll(ocDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ocPath := filepath.Join(ocDir, "opencode.json")
	if err := os.WriteFile(ocPath, []byte(`{"mcp":{"docs":{"type":"remote","url":"https://api.example.com/mcp?a=1&b=2"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Symlinked skills root directory must be read-only.
	realSkills := filepath.Join(home, ".agents", "skills", "shared-one")
	if err := os.MkdirAll(realSkills, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realSkills, "SKILL.md"), []byte("---\nname: Shared One\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	codexSkillsRoot := filepath.Join(home, ".codex", "skills")
	rootSymlinked := os.Symlink(filepath.Join(home, ".agents", "skills"), codexSkillsRoot) == nil

	// 4. Claude Code project keyed by realWs even if opened via linkWs.
	claudePath := filepath.Join(home, ".claude.json")
	realWsJSON, err := json.Marshal(realWs)
	if err != nil {
		t.Fatal(err)
	}
	claudeJSON := `{"mcpServers":{"brave":{"type":"stdio","command":"npx"}},"projects":{` + string(realWsJSON) + `:{"mcpServers":{"proj-mcp":{"type":"stdio","command":"node"}},"disabledMcpServers":[]}}}`
	if err := os.WriteFile(claudePath, []byte(claudeJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := Options{HomeDir: home, Workspace: realWs}
	if hasSymlink {
		opts.Workspace = linkWs
	}
	snap := List(opts)
	rawSnap, _ := json.Marshal(snap)
	if strings.Contains(string(rawSnap), "LEAKED_FLAG") || strings.Contains(string(rawSnap), "SUPER_SECRET") {
		t.Fatalf("secret leaked in snapshot: %s", string(rawSnap))
	}

	byID := map[string]MCPServer{}
	for _, m := range snap.MCPServers {
		byID[m.ID] = m
	}
	if a, ok := byID["codex:user:alpha"]; !ok || !a.Enabled || !a.HasEnv || a.Summary != "npx" {
		t.Fatalf("unexpected alpha: %+v", a)
	}
	if _, fakeFound := byID["codex:user:fake"]; fakeFound {
		t.Fatalf("fake header inside multiline string must be ignored: %+v", byID)
	}
	if q, ok := byID["codex:user:quoted"]; !ok || q.Enabled {
		t.Fatalf("expected quoted enabled=false respected: %+v", q)
	}
	if pm, ok := byID["claude:project:proj-mcp"]; !ok || !pm.Mutable {
		t.Fatalf("expected Claude project MCP found across symlinked workspace: %+v", pm)
	}

	// Toggle alpha off; [[hooks]] must stay enabled = true.
	if _, err := ToggleMCP(opts, "codex:user:alpha", false); err != nil {
		t.Fatalf("toggle alpha off: %v", err)
	}
	codexAfter, _ := os.ReadFile(codexPath)
	if !strings.Contains(string(codexAfter), "[[hooks]]\nenabled = true") {
		t.Fatalf("[[hooks]] section must remain untouched:\n%s", string(codexAfter))
	}
	// Toggle quoted on; must not insert duplicate key.
	if _, err := ToggleMCP(opts, "codex:user:quoted", true); err != nil {
		t.Fatalf("toggle quoted on: %v", err)
	}
	codexAfter2, _ := os.ReadFile(codexPath)
	if strings.Count(string(codexAfter2), "enabled = ") < 2 || strings.Contains(string(codexAfter2), `"enabled"`) {
		t.Fatalf("expected quoted enabled line replaced in place:\n%s", string(codexAfter2))
	}

	// OpenCode write preserves literal '&' without \u0026 escaping.
	if _, err := ToggleMCP(opts, "opencode:user:docs", false); err != nil {
		t.Fatalf("toggle opencode docs: %v", err)
	}
	ocAfter, _ := os.ReadFile(ocPath)
	if !strings.Contains(string(ocAfter), "a=1&b=2") || strings.Contains(string(ocAfter), `\u0026`) {
		t.Fatalf("expected unescaped URL query in opencode.json:\n%s", string(ocAfter))
	}
	if _, err := decodeJSONObject([]byte(`{"a":1} trailing`)); err == nil {
		t.Fatal("expected trailing JSON data rejected")
	}

	// Symlinked skills root merges into canonical shared entry while direct toggle stays rejected.
	if rootSymlinked {
		if _, err := ToggleSkill(opts, "codex:shared-one", false); err == nil {
			t.Fatal("expected toggle inside symlinked skills root rejected")
		}
		foundShared := false
		for _, sk := range snap.Skills {
			if sk.ID == "codex:shared-one" {
				t.Fatalf("expected codex:shared-one deduplicated into shared:shared-one: %+v", sk)
			}
			if sk.ID == "shared:shared-one" {
				foundShared = true
				if !sk.Mutable || sk.Symlink || len(sk.Scopes) != 2 || sk.Scopes[0] != "shared" || sk.Scopes[1] != "codex" {
					t.Fatalf("unexpected canonical shared:shared-one: %+v", sk)
				}
			}
		}
		if !foundShared {
			t.Fatalf("expected shared:shared-one present in %+v", snap.Skills)
		}
	}
}

func TestSkillsFrontmatterBlockScalarsAndExternalSymlinkSorting(t *testing.T) {
	home := t.TempDir()
	extDir := filepath.Join(t.TempDir(), "external-plugin-skill")
	sharedDir := filepath.Join(home, ".agents", "skills", "aaa-local")
	claudeRoot := filepath.Join(home, ".claude", "skills")
	agyRoot := filepath.Join(home, ".gemini", "config", "skills")
	for _, d := range []string{extDir, sharedDir, claudeRoot, agyRoot} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	folded := "---\nname: Folded Skill\ndescription: >-\n  Drives the local app window\n  without stealing focus.\nmetadata:\n  name: Wrong Nested Name\n  description: Wrong Nested Desc\n---\n# Body\n"
	if err := os.WriteFile(filepath.Join(sharedDir, "SKILL.md"), []byte(folded), 0o600); err != nil {
		t.Fatal(err)
	}
	literalLong := "---\nname: Literal Skill\ndescription: |\n  " + strings.Repeat("word ", 60) + "\n---\n"
	if err := os.WriteFile(filepath.Join(extDir, "SKILL.md"), []byte(literalLong), 0o600); err != nil {
		t.Fatal(err)
	}

	emptyIndentedDir := filepath.Join(home, ".codex", "skills", "empty-desc")
	if err := os.MkdirAll(emptyIndentedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	emptyIndented := "---\nname: Indented Skill\ndescription:\n  First folded line\n  second line.\n---\n"
	if err := os.WriteFile(filepath.Join(emptyIndentedDir, "SKILL.md"), []byte(emptyIndented), 0o600); err != nil {
		t.Fatal(err)
	}

	quotedDir := filepath.Join(home, ".codex", "skills", "quoted-desc")
	if err := os.MkdirAll(quotedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(quotedDir, "SKILL.md"), []byte("---\nname: 'Quoted Skill'\ndescription: \"Single line value\"\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Empty block scalar should yield empty description rather than literal ">-".
	blankBlockDir := filepath.Join(home, ".codex", "skills", "blank-block")
	if err := os.MkdirAll(blankBlockDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blankBlockDir, "SKILL.md"), []byte("---\nname: Blank Block\ndescription: >2- # note\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Literal text starting with '>' (e.g. ">2025") must NOT be misclassified as a block scalar.
	literalArrowDir := filepath.Join(home, ".codex", "skills", "literal-arrow")
	if err := os.MkdirAll(literalArrowDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(literalArrowDir, "SKILL.md"), []byte("---\nname: Literal Arrow\ndescription: >2025 release guide\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Quoted block scalar text keeps its literal quotes.
	quotedBlockDir := filepath.Join(home, ".codex", "skills", "quoted-block")
	if err := os.MkdirAll(quotedBlockDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(quotedBlockDir, "SKILL.md"), []byte("---\nname: Quoted Block\ndescription: |-\n  \"Keep literal quotes\"\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	hasExtLink := os.Symlink(extDir, filepath.Join(claudeRoot, "ext-skill")) == nil &&
		os.Symlink(extDir, filepath.Join(agyRoot, "ext-skill")) == nil

	skills, warns := ListSkills(Options{HomeDir: home})
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings: %v", warns)
	}
	byID := map[string]SkillItem{}
	for _, sk := range skills {
		byID[sk.ID] = sk
	}

	if got := byID["shared:aaa-local"]; got.Name != "Folded Skill" || got.Description != "Drives the local app window without stealing focus." {
		t.Fatalf("unexpected folded skill: %+v", got)
	}
	if got := byID["codex:empty-desc"]; got.Description != "First folded line second line." {
		t.Fatalf("unexpected indented skill: %+v", got)
	}
	if got := byID["codex:quoted-desc"]; got.Name != "Quoted Skill" || got.Description != "Single line value" {
		t.Fatalf("unexpected quoted skill: %+v", got)
	}
	if got := byID["codex:blank-block"]; got.Description != "" {
		t.Fatalf("expected empty description for blank block scalar, got %+v", got)
	}
	if got := byID["codex:literal-arrow"]; got.Description != ">2025 release guide" {
		t.Fatalf("expected literal >2025 description preserved, got %+v", got)
	}
	if got := byID["codex:quoted-block"]; got.Description != "\"Keep literal quotes\"" {
		t.Fatalf("expected literal quotes inside block scalar preserved, got %+v", got)
	}

	if hasExtLink {
		extCount := 0
		var extItem SkillItem
		for _, sk := range skills {
			if sk.Name == "Literal Skill" {
				extCount++
				extItem = sk
			}
		}
		if extCount != 1 {
			t.Fatalf("expected external symlink deduplicated to 1 row, got %d (%+v)", extCount, skills)
		}
		if extItem.Mutable || !extItem.Symlink || !strings.Contains(extItem.ImmutableReason, "External symlink") {
			t.Fatalf("unexpected external symlink metadata: %+v", extItem)
		}
		if len(extItem.Scopes) != 2 || extItem.Scopes[0] != "claude" || extItem.Scopes[1] != "antigravity" {
			t.Fatalf("unexpected external symlink scopes: %+v", extItem.Scopes)
		}
		if !strings.HasSuffix(extItem.Description, "…") || len(extItem.Description) > 220 {
			t.Fatalf("expected word-boundary truncated description <= 220 bytes ending in ellipsis, got len=%d %q", len(extItem.Description), extItem.Description)
		}
		if last := skills[len(skills)-1]; last.ID != extItem.ID {
			t.Fatalf("expected read-only external symlink sorted last after mutable skills, got last=%+v all=%+v", last, skills)
		}
	}
}

func TestRegisterStdioMCPServerAllRuntimes(t *testing.T) {
	home := t.TempDir()
	ws := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}

	// Pretend only codex, claude, opencode, and antigravity are installed via LookPath.
	installed := map[string]string{
		"agy":      "/usr/local/bin/agy",
		"codex":    "/usr/local/bin/codex",
		"claude":   "/usr/local/bin/claude",
		"opencode": "/usr/local/bin/opencode",
	}
	look := func(name string) (string, error) {
		if p, ok := installed[name]; ok {
			return p, nil
		}
		return "", errors.New("not found")
	}

	// Antigravity symlink -> ~/.gemini/config/mcp_config.json
	agRealDir := filepath.Join(home, ".gemini", "config")
	agLinkDir := filepath.Join(home, ".gemini", "antigravity")
	if err := os.MkdirAll(agRealDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(agLinkDir, 0o700); err != nil {
		t.Fatal(err)
	}
	agReal := filepath.Join(agRealDir, "mcp_config.json")
	if err := os.WriteFile(agReal, []byte(`{"mcpServers":{"existing":{"command":"foo","args":["bar"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	agLink := filepath.Join(agLinkDir, "mcp_config.json")
	if err := os.Symlink(agReal, agLink); err != nil {
		t.Fatal(err)
	}

	// OpenCode existing config with big numeric id.
	ocDir := filepath.Join(home, ".config", "opencode")
	if err := os.MkdirAll(ocDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ocPath := filepath.Join(ocDir, "opencode.json")
	if err := os.WriteFile(ocPath, []byte(`{"$schema":"https://opencode.ai/config.json","mcp":{"other":{"type":"local","command":["other"],"enabled":true}},"bigId":9007199254740993}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Claude existing config with modex-computer marked disabled for ws.
	ccPath := filepath.Join(home, ".claude.json")
	if err := os.WriteFile(ccPath, []byte(`{"mcpServers":{"other":{"type":"stdio","command":"x"}},"projects":{"`+filepath.ToSlash(ws)+`":{"disabledMcpServers":["modex-computer","other"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Codex existing CRLF config with comments and sibling table + subtable.
	cxDir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(cxDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cxPath := filepath.Join(cxDir, "config.toml")
	origToml := "# header\r\n[mcp_servers.gitnexus]\r\ncommand = \"/usr/bin/gitnexus\"\r\nargs = [\"mcp\"] # keep comment\r\n\r\n[mcp_servers.gitnexus.tools.query]\r\nenabled = true\r\n"
	if err := os.WriteFile(cxPath, []byte(origToml), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := Options{HomeDir: home, Workspace: ws, LookPath: look}
	cmd := "/home/user/.local/bin/modex"
	args := []string{"__computer-mcp", "--socket", "/tmp/agent-chats/computeruse.sock"}

	res, err := RegisterStdioMCPServer(opts, "all", "modex-computer", cmd, args, true)
	if err != nil {
		t.Fatalf("RegisterStdioMCPServer(all, true): %v", err)
	}
	if !res.OK || len(res.Changed) != 4 || res.Note != applySessionNote {
		t.Fatalf("unexpected register result: %+v", res)
	}
	for _, a := range res.Agents {
		if !a.Installed || !a.Registered || a.Disabled || a.NeedsUpdate || a.Error != "" {
			t.Fatalf("unexpected agent status after register: %+v", a)
		}
	}

	// Verify Antigravity symlink was preserved and target received entry.
	fi, err := os.Lstat(agLink)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected antigravity symlink preserved, mode=%v err=%v", fi.Mode(), err)
	}
	agRaw, _ := os.ReadFile(agReal)
	if !strings.Contains(string(agRaw), `"existing"`) || !strings.Contains(string(agRaw), `"modex-computer"`) {
		t.Fatalf("unexpected antigravity target: %s", agRaw)
	}

	// Verify OpenCode kept bigId and used array command syntax.
	ocRaw, _ := os.ReadFile(ocPath)
	if !strings.Contains(string(ocRaw), `9007199254740993`) || !strings.Contains(string(ocRaw), `"type": "local"`) {
		t.Fatalf("unexpected opencode config: %s", ocRaw)
	}
	var ocParsed map[string]any
	_ = json.Unmarshal(ocRaw, &ocParsed)
	ocEntry := ocParsed["mcp"].(map[string]any)["modex-computer"].(map[string]any)
	ocCmdArr, ok := ocEntry["command"].([]any)
	if !ok || len(ocCmdArr) != 4 || ocCmdArr[0] != cmd || ocCmdArr[3] != args[2] {
		t.Fatalf("expected opencode command array [bin, ...args], got %#v", ocEntry["command"])
	}

	// Verify Claude cleared modex-computer from disabledMcpServers while keeping "other".
	ccRaw, _ := os.ReadFile(ccPath)
	if strings.Contains(string(ccRaw), `"disabledMcpServers": [\n      "modex-computer"`) || !strings.Contains(string(ccRaw), `"other"`) {
		t.Fatalf("unexpected claude config: %s", ccRaw)
	}

	// Verify Codex preserved CRLF, comment, and gitnexus block + subtable.
	cxRaw, _ := os.ReadFile(cxPath)
	cxStr := string(cxRaw)
	if !strings.Contains(cxStr, "\r\n") || !strings.Contains(cxStr, "# keep comment") || !strings.Contains(cxStr, "[mcp_servers.gitnexus.tools.query]") || !strings.Contains(cxStr, "[mcp_servers.modex-computer]") {
		t.Fatalf("unexpected codex config:\n%s", cxStr)
	}

	// Changing socket triggers NeedsUpdate across all 4 runtimes.
	newArgs := []string{"__computer-mcp", "--socket", "/tmp/other/computeruse.sock"}
	inspected := InspectStdioMCPServer(opts, "modex-computer", cmd, newArgs)
	for _, a := range inspected {
		if !a.NeedsUpdate {
			t.Fatalf("expected NeedsUpdate=true for %s after socket change: %+v", a.Agent, a)
		}
	}

	// Remove codex only and verify gitnexus remains intact while modex-computer is gone.
	rmRes, err := RegisterStdioMCPServer(opts, "codex", "modex-computer", cmd, args, false)
	if err != nil {
		t.Fatalf("remove codex: %v", err)
	}
	if len(rmRes.Changed) != 1 || rmRes.Changed[0] != "codex" {
		t.Fatalf("unexpected codex remove result: %+v", rmRes)
	}
	cxAfter, _ := os.ReadFile(cxPath)
	if strings.Contains(string(cxAfter), "modex-computer") || !strings.Contains(string(cxAfter), "[mcp_servers.gitnexus]") {
		t.Fatalf("unexpected codex config after removal:\n%s", cxAfter)
	}

	// "all" with zero installed agents returns clear error.
	emptyHome := t.TempDir()
	noLook := func(string) (string, error) { return "", errors.New("not found") }
	if _, err := RegisterStdioMCPServer(Options{HomeDir: emptyHome, LookPath: noLook}, "all", "modex-computer", cmd, args, true); err == nil {
		t.Fatal("expected error when no agents installed for agent=all")
	}
}
