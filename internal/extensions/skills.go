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

// ListSkills discovers SKILL.md entries across workspace and global runtime roots.
func ListSkills(opts Options) ([]SkillItem, []string) {
	home, ws := resolveOptions(opts)
	var out []SkillItem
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
			if ok {
				out = append(out, item)
			}
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Scope != out[j].Scope {
			return out[i].Scope < out[j].Scope
		}
		return out[i].Name < out[j].Name
	})
	return out, warnings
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
	for _, line := range strings.Split(front, "\n") {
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
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		switch key {
		case "name":
			if name == "" {
				name = sanitizeText(val, 96)
			}
		case "description":
			if description == "" {
				description = sanitizeText(val, 256)
			}
		}
	}
	return name, description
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
