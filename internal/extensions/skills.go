package extensions

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	skillActiveFile   = "SKILL.md"
	skillDisabledFile = "SKILL.md.disabled"
	maxFrontmatterBuf = 16 * 1024
)

type skillRoot struct {
	scope string
	dir   string
}

func skillRootsForOptions(home, ws string) []skillRoot {
	var roots []skillRoot
	if workspaceIsDir(ws) {
		roots = append(roots,
			skillRoot{scope: "workspace", dir: filepath.Join(ws, ".agents", "skills")},
			skillRoot{scope: "workspace-codex", dir: filepath.Join(ws, ".codex", "skills")},
			skillRoot{scope: "workspace-claude", dir: filepath.Join(ws, ".claude", "skills")},
		)
	}
	if home != "" {
		roots = append(roots,
			skillRoot{scope: "shared", dir: filepath.Join(home, ".agents", "skills")},
			skillRoot{scope: "codex", dir: filepath.Join(home, ".codex", "skills")},
			skillRoot{scope: "claude", dir: filepath.Join(home, ".claude", "skills")},
			skillRoot{scope: "opencode", dir: filepath.Join(home, ".config", "opencode", "skills")},
			skillRoot{scope: "antigravity", dir: filepath.Join(home, ".gemini", "config", "skills")},
		)
	}
	return roots
}

func resolveSkillRootDir(home, ws, scope string) (string, bool) {
	for _, r := range skillRootsForOptions(home, ws) {
		if r.scope == scope {
			return r.dir, true
		}
	}
	return "", false
}

// ListSkills discovers SKILL.md entries across workspace and global runtime roots,
// deduplicating symlink aliases onto their canonical target directory.
func ListSkills(opts Options) ([]SkillItem, []string) {
	home, ws := resolveOptions(opts)
	type skillGroup struct {
		items  []SkillItem
		scopes []string
		seen   map[string]bool
	}
	groups := make(map[string]*skillGroup)
	var groupOrder []string
	var warnings []string

	for _, root := range skillRootsForOptions(home, ws) {
		rootInfo, rerr := os.Lstat(root.dir)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				continue
			}
			warnings = append(warnings, root.scope+": failed listing skills")
			continue
		}
		rootSymlink := rootInfo.Mode()&os.ModeSymlink != 0
		entries, err := os.ReadDir(root.dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			warnings = append(warnings, root.scope+": failed listing skills")
			continue
		}
		for _, de := range entries {
			dirName := de.Name()
			if !validSingleSegment(dirName) {
				continue
			}
			skillDir := filepath.Join(root.dir, dirName)
			item, ok := inspectSkillDir(home, ws, root.scope, dirName, skillDir, rootSymlink)
			if !ok {
				continue
			}
			canonKey := filepath.Clean(skillDir)
			if resolved, rerr := filepath.EvalSymlinks(skillDir); rerr == nil && resolved != "" {
				canonKey = filepath.Clean(resolved)
			}
			grp := groups[canonKey]
			if grp == nil {
				grp = &skillGroup{seen: make(map[string]bool)}
				groups[canonKey] = grp
				groupOrder = append(groupOrder, canonKey)
			}
			grp.items = append(grp.items, item)
			if !grp.seen[item.Scope] {
				grp.seen[item.Scope] = true
				grp.scopes = append(grp.scopes, item.Scope)
			}
		}
	}

	out := make([]SkillItem, 0, len(groups))
	for _, key := range groupOrder {
		grp := groups[key]
		bestIdx := 0
		for i := 1; i < len(grp.items); i++ {
			if betterCanonicalSkill(grp.items[i], grp.items[bestIdx]) {
				bestIdx = i
			}
		}
		chosen := grp.items[bestIdx]
		if chosen.Symlink && len(grp.items) > 0 &&
			(chosen.ImmutableReason == "" || strings.Contains(strings.ToLower(chosen.ImmutableReason), "symlink")) {
			// All entries in this group are symlinks pointing outside managed skill folders.
			chosen.Mutable = false
			chosen.ImmutableReason = "External symlink — managed outside Modex skill folders"
		}
		scopes := make([]string, len(grp.scopes))
		copy(scopes, grp.scopes)
		sort.SliceStable(scopes, func(i, j int) bool {
			if scopes[i] == chosen.Scope {
				return true
			}
			if scopes[j] == chosen.Scope {
				return false
			}
			pi, pj := scopePriority(scopes[i]), scopePriority(scopes[j])
			if pi != pj {
				return pi < pj
			}
			return scopes[i] < scopes[j]
		})
		chosen.Scopes = scopes
		out = append(out, chosen)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Mutable != out[j].Mutable {
			return out[i].Mutable
		}
		pi, pj := scopePriority(out[i].Scope), scopePriority(out[j].Scope)
		if pi != pj {
			return pi < pj
		}
		ni, nj := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if ni != nj {
			return ni < nj
		}
		return out[i].ID < out[j].ID
	})
	return out, warnings
}

func scopePriority(scope string) int {
	switch scope {
	case "workspace":
		return 0
	case "workspace-codex":
		return 1
	case "workspace-claude":
		return 2
	case "shared":
		return 3
	case "codex":
		return 4
	case "claude":
		return 5
	case "opencode":
		return 6
	case "antigravity":
		return 7
	default:
		return 99
	}
}

func betterCanonicalSkill(candidate, current SkillItem) bool {
	if candidate.Symlink != current.Symlink {
		return !candidate.Symlink
	}
	if candidate.Mutable != current.Mutable {
		return candidate.Mutable
	}
	pc, pcur := scopePriority(candidate.Scope), scopePriority(current.Scope)
	if pc != pcur {
		return pc < pcur
	}
	return candidate.ID < current.ID
}

func inspectSkillDir(home, ws, scope, dirName, skillDir string, rootSymlink bool) (SkillItem, bool) {
	linfo, err := os.Lstat(skillDir)
	if err != nil {
		return SkillItem{}, false
	}
	isSymlink := rootSymlink || linfo.Mode()&os.ModeSymlink != 0
	if !isSymlink && !linfo.IsDir() {
		return SkillItem{}, false
	}

	activePath := filepath.Join(skillDir, skillActiveFile)
	disabledPath := filepath.Join(skillDir, skillDisabledFile)

	var (
		hasActive       bool
		hasDisabled     bool
		activeSymlink   bool
		disabledSymlink bool
	)

	if isSymlink {
		if st, serr := os.Stat(activePath); serr == nil && st.Mode().IsRegular() {
			hasActive = true
		}
		if st, serr := os.Stat(disabledPath); serr == nil && st.Mode().IsRegular() {
			hasDisabled = true
		}
	} else {
		if st, serr := os.Lstat(activePath); serr == nil {
			if st.Mode().IsRegular() {
				hasActive = true
			} else if st.Mode()&os.ModeSymlink != 0 {
				hasActive = true
				activeSymlink = true
			}
		}
		if st, serr := os.Lstat(disabledPath); serr == nil {
			if st.Mode().IsRegular() {
				hasDisabled = true
			} else if st.Mode()&os.ModeSymlink != 0 {
				hasDisabled = true
				disabledSymlink = true
			}
		}
	}

	if !hasActive && !hasDisabled {
		return SkillItem{}, false
	}

	metaPath := activePath
	if !hasActive {
		metaPath = disabledPath
	}
	name, desc := readSkillFrontmatter(metaPath)
	if name == "" {
		name = dirName
	}

	enabled := hasActive
	mutable := true
	immutableReason := ""
	switch {
	case rootSymlink:
		mutable = false
		immutableReason = "Symlinked skills folder — toggle the source skill instead"
	case isSymlink:
		mutable = false
		immutableReason = "Symlink alias — toggle the source skill instead"
	case hasActive && hasDisabled:
		mutable = false
		immutableReason = "Both SKILL.md and SKILL.md.disabled exist"
	case activeSymlink || disabledSymlink:
		mutable = false
		immutableReason = "Symlinked SKILL.md is read-only"
	}

	source := abbreviateHome(home, skillDir)
	if strings.HasPrefix(scope, "workspace") && ws != "" && strings.HasPrefix(skillDir, ws+string(filepath.Separator)) {
		source = "." + skillDir[len(ws):]
	}

	return SkillItem{
		ID:              scope + ":" + dirName,
		Name:            name,
		DirName:         dirName,
		Description:     desc,
		Scope:           scope,
		Enabled:         enabled,
		Mutable:         mutable,
		ImmutableReason: immutableReason,
		Symlink:         isSymlink,
		Source:          source,
	}, true
}

func readSkillFrontmatter(path string) (name, description string) {
	// Stat before Open so a FIFO inside a skill folder cannot wedge the OOB pool.
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return "", ""
	}
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFrontmatterBuf))
	if err != nil || len(raw) == 0 {
		return "", ""
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(content, "---\n") {
		return "", ""
	}
	rest := content[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", ""
	}
	front := rest[:end]
	lines := strings.Split(front, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		colon := strings.IndexByte(trimmed, ':')
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(trimmed[:colon]))
		val := strings.TrimSpace(trimmed[colon+1:])
		fromBlockScalar := isYAMLBlockScalar(val)
		if fromBlockScalar || val == "" {
			var parts []string
			j := i + 1
			for j < len(lines) {
				next := lines[j]
				nt := strings.TrimSpace(next)
				if nt == "" {
					j++
					continue
				}
				if !strings.HasPrefix(next, " ") && !strings.HasPrefix(next, "\t") {
					break
				}
				// Skip YAML comments and nested mapping entries when folding an empty scalar value.
				if !fromBlockScalar && (strings.HasPrefix(nt, "#") || looksLikeYAMLMappingEntry(nt)) {
					j++
					continue
				}
				parts = append(parts, nt)
				j++
			}
			if len(parts) > 0 {
				val = strings.Join(parts, " ")
				i = j - 1
			} else if fromBlockScalar {
				val = ""
			}
		}
		if !fromBlockScalar && len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		switch key {
		case "name":
			if name == "" {
				name = sanitizeText(val, 96)
			}
		case "description":
			if description == "" {
				description = truncateWords(val, 220)
			}
		}
	}
	return name, description
}

func isYAMLBlockScalar(val string) bool {
	if val == "" {
		return false
	}
	if val[0] != '|' && val[0] != '>' {
		return false
	}
	rest := val[1:]
	if idx := strings.IndexByte(rest, '#'); idx >= 0 {
		// Trailing YAML comment requires whitespace before '#'.
		if idx == 0 || (rest[idx-1] != ' ' && rest[idx-1] != '\t') {
			return false
		}
		rest = rest[:idx]
	}
	rest = strings.TrimSpace(rest)
	switch len(rest) {
	case 0:
		return true
	case 1:
		c := rest[0]
		return c == '-' || c == '+' || (c >= '1' && c <= '9')
	case 2:
		a, b := rest[0], rest[1]
		return ((a == '-' || a == '+') && b >= '1' && b <= '9') ||
			(a >= '1' && a <= '9' && (b == '-' || b == '+'))
	default:
		return false
	}
}

func looksLikeYAMLMappingEntry(trimmedLine string) bool {
	colon := strings.IndexByte(trimmedLine, ':')
	if colon <= 0 {
		return false
	}
	if colon+1 < len(trimmedLine) && trimmedLine[colon+1] != ' ' && trimmedLine[colon+1] != '\t' {
		return false
	}
	key := trimmedLine[:colon]
	for _, r := range key {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

// ToggleSkill atomically renames SKILL.md <-> SKILL.md.disabled inside a validated non-symlink skill dir.
func ToggleSkill(opts Options, id string, enabled bool) (ToggleSkillResult, error) {
	home, ws := resolveOptions(opts)
	parts := strings.SplitN(strings.TrimSpace(id), ":", 2)
	if len(parts) != 2 {
		return ToggleSkillResult{}, errors.New("invalid skill id")
	}
	scope, dirName := parts[0], parts[1]
	if !validSingleSegment(dirName) {
		return ToggleSkillResult{}, errors.New("invalid skill name")
	}
	rootDir, ok := resolveSkillRootDir(home, ws, scope)
	if !ok {
		return ToggleSkillResult{}, errors.New("unsupported or unavailable skill scope")
	}
	skillDir := filepath.Join(rootDir, dirName)

	writeMu.Lock()
	defer writeMu.Unlock()

	if rootInfo, rerr := os.Lstat(rootDir); rerr != nil {
		return ToggleSkillResult{}, errors.New("skills directory not found")
	} else if rootInfo.Mode()&os.ModeSymlink != 0 {
		return ToggleSkillResult{}, errors.New("cannot toggle skill inside symlinked skills folder")
	}

	linfo, err := os.Lstat(skillDir)
	if err != nil {
		return ToggleSkillResult{}, errors.New("skill directory not found")
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return ToggleSkillResult{}, errors.New("cannot toggle symlinked skill alias")
	}
	if !linfo.IsDir() {
		return ToggleSkillResult{}, errors.New("skill path is not a directory")
	}

	activePath := filepath.Join(skillDir, skillActiveFile)
	disabledPath := filepath.Join(skillDir, skillDisabledFile)

	activeInfo, aErr := os.Lstat(activePath)
	hasActive := aErr == nil && (activeInfo.Mode().IsRegular() || activeInfo.Mode()&os.ModeSymlink != 0)
	disabledInfo, dErr := os.Lstat(disabledPath)
	hasDisabled := dErr == nil && (disabledInfo.Mode().IsRegular() || disabledInfo.Mode()&os.ModeSymlink != 0)

	if !hasActive && !hasDisabled {
		return ToggleSkillResult{}, errors.New("SKILL.md not found in skill directory")
	}
	if hasActive && hasDisabled {
		return ToggleSkillResult{}, errors.New("both SKILL.md and SKILL.md.disabled exist")
	}
	if hasActive && activeInfo.Mode()&os.ModeSymlink != 0 {
		return ToggleSkillResult{}, errors.New("cannot toggle symlinked SKILL.md")
	}
	if hasDisabled && disabledInfo.Mode()&os.ModeSymlink != 0 {
		return ToggleSkillResult{}, errors.New("cannot toggle symlinked SKILL.md.disabled")
	}

	if enabled && hasDisabled {
		if err := os.Rename(disabledPath, activePath); err != nil {
			return ToggleSkillResult{}, errors.New("failed enabling skill")
		}
	} else if !enabled && hasActive {
		if err := os.Rename(activePath, disabledPath); err != nil {
			return ToggleSkillResult{}, errors.New("failed disabling skill")
		}
	}

	list, _ := ListSkills(Options{HomeDir: home, Workspace: ws})
	var matched SkillItem
	found := false
	for _, it := range list {
		if it.ID == id {
			matched = it
			found = true
			break
		}
	}
	if !found {
		return ToggleSkillResult{}, errors.New("skill not found after update")
	}
	return ToggleSkillResult{
		Item:   matched,
		Skills: list,
		Note:   applySessionNote,
	}, nil
}
