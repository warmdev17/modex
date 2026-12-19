package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/acp"
)

type catalogEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Kind        string `json:"kind,omitempty"`
	Builtin     bool   `json:"builtin,omitempty"`
}

type installedSkill struct {
	Name        string
	Description string
	Builtin     bool
}

type agySkillsPayload struct {
	Status  string `json:"status"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Skills []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Builtin     bool   `json:"builtin"`
			} `json:"skills"`
		} `json:"data"`
	} `json:"command"`
}

func validSkillName(name string) bool {
	return name != "" && len(name) <= 128 && !strings.HasPrefix(name, "/") && utf8.ValidString(name) &&
		!strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func cleanSkillDescription(desc string) string {
	desc = strings.ReplaceAll(desc, "\x00", "")
	if len(desc) <= 4096 && utf8.ValidString(desc) {
		return desc
	}
	if !utf8.ValidString(desc) {
		desc = strings.ToValidUTF8(desc, "")
	}
	if len(desc) <= 4096 {
		return desc
	}
	// Truncate on a valid UTF-8 rune boundary within 4096 bytes.
	n := 4093
	for n > 0 && !utf8.RuneStart(desc[n]) {
		n--
	}
	return desc[:n] + "..."
}

func parseSkillsOutput(raw []byte) []installedSkill {
	var payload agySkillsPayload
	if err := json.Unmarshal(bytes.TrimSpace(raw), &payload); err != nil {
		return nil
	}
	if payload.Status != "SUCCESS" || len(payload.Command.Data.Skills) == 0 {
		return nil
	}
	out := make([]installedSkill, 0, len(payload.Command.Data.Skills))
	seen := make(map[string]bool, len(payload.Command.Data.Skills))
	for _, s := range payload.Command.Data.Skills {
		name := strings.TrimSpace(s.Name)
		if !validSkillName(name) || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, installedSkill{
			Name:        name,
			Description: cleanSkillDescription(s.Description),
			Builtin:     s.Builtin,
		})
		if len(out) >= 512 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeCommandsAndSkills(acpCmds []acp.Command, acpAvailable bool, skills []installedSkill) ([]catalogEntry, bool) {
	if len(skills) == 0 {
		entries := make([]catalogEntry, len(acpCmds))
		for i, c := range acpCmds {
			entries[i] = catalogEntry{Name: c.Name, Description: c.Description}
		}
		return entries, acpAvailable
	}

	skillByName := make(map[string]installedSkill, len(skills))
	for _, s := range skills {
		skillByName[s.Name] = s
	}

	entries := make([]catalogEntry, 0, len(acpCmds)+len(skills))
	seen := make(map[string]bool, len(acpCmds)+len(skills))
	approxBytes := 0
	const maxCatalogBytes = 115 * 1024

	appendBounded := func(entry catalogEntry) {
		if len(entries) >= 512 || seen[entry.Name] {
			return
		}
		est := len(entry.Name) + len(entry.Description) + 64
		if approxBytes+est > maxCatalogBytes {
			return
		}
		seen[entry.Name] = true
		approxBytes += est
		entries = append(entries, entry)
	}

	for _, c := range acpCmds {
		if sk, ok := skillByName[c.Name]; ok {
			desc := c.Description
			if desc == "" {
				desc = sk.Description
			}
			appendBounded(catalogEntry{Name: c.Name, Description: cleanSkillDescription(desc), Kind: "skill", Builtin: sk.Builtin})
		} else {
			appendBounded(catalogEntry{Name: c.Name, Description: cleanSkillDescription(c.Description), Kind: "command"})
		}
	}
	for _, s := range skills {
		if !seen[s.Name] {
			appendBounded(catalogEntry{Name: s.Name, Description: s.Description, Kind: "skill", Builtin: s.Builtin})
		}
	}
	return entries, true
}

func (r *Router) readInstalledSkills(ctx context.Context, workspace string) []installedSkill {
	r.checkBinaryUpdated()
	r.mu.Lock()
	ttl := r.skillsTTL
	binary := r.binary
	env := r.childEnvironment()
	startEpoch := r.binaryEpoch
	if workspace == "" {
		workspace = r.workspace
	}
	r.mu.Unlock()

	ws := workspace
	if resolved, err := canonical(workspace); err == nil {
		ws = resolved
	}

	r.skillsMu.Lock()
	defer r.skillsMu.Unlock()

	if ttl > 0 && r.skillsEpoch == startEpoch && !r.skillsAt.IsZero() && r.skillsWorkspace == ws && time.Since(r.skillsAt) < ttl {
		return append([]installedSkill(nil), r.skillsCached...)
	}

	path, err := exec.LookPath(binary)
	if err != nil {
		return nil
	}
	sctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()

	cmd := exec.CommandContext(sctx, path, "-p", "/skills", "--output-format", "json")
	cmd.Dir = ws
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{dst: &stdout, remaining: 256 * 1024}
	cmd.Stderr = &limitedWriter{dst: &stderr, remaining: 4096}
	if err := cmd.Run(); err != nil {
		return nil
	}
	skills := parseSkillsOutput(stdout.Bytes())
	if len(skills) == 0 {
		return nil
	}
	if ttl > 0 && r.currentBinaryEpoch() == startEpoch {
		r.skillsCached = append([]installedSkill(nil), skills...)
		r.skillsWorkspace = ws
		r.skillsAt = time.Now()
		r.skillsEpoch = startEpoch
	}
	return skills
}
