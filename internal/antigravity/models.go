package antigravity

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type reasoningEffortEntry struct {
	Effort      string `json:"reasoningEffort"`
	Description string `json:"description"`
	nativeID    string
	nativeLabel string
}

type modelEntry struct {
	Model                     string                 `json:"model"`
	DisplayName               string                 `json:"displayName"`
	DefaultReasoningEffort    string                 `json:"defaultReasoningEffort,omitempty"`
	SupportedReasoningEfforts []reasoningEffortEntry `json:"supportedReasoningEfforts"`
}

type effortSpec struct {
	idSuffix    string
	labelSuffix string
	effort      string
	rank        int
	description string
}

var modelEffortSpecs = []effortSpec{
	{idSuffix: "-none", labelSuffix: "(None)", effort: "none", rank: 0, description: "Fastest responses with minimal extra reasoning"},
	{idSuffix: "-minimal", labelSuffix: "(Minimal)", effort: "minimal", rank: 1, description: "Minimal reasoning for quick, straightforward tasks"},
	{idSuffix: "-low", labelSuffix: "(Low)", effort: "low", rank: 2, description: "Fast responses with light reasoning"},
	{idSuffix: "-medium", labelSuffix: "(Medium)", effort: "medium", rank: 3, description: "Balanced speed and reasoning depth"},
	{idSuffix: "-extra-high", labelSuffix: "(Extra High)", effort: "xhigh", rank: 5, description: "Extra high reasoning depth"},
	{idSuffix: "-extra-high", labelSuffix: "(XHigh)", effort: "xhigh", rank: 5, description: "Extra high reasoning depth"},
	{idSuffix: "-xhigh", labelSuffix: "(Extra High)", effort: "xhigh", rank: 5, description: "Extra high reasoning depth"},
	{idSuffix: "-xhigh", labelSuffix: "(Extra)", effort: "xhigh", rank: 5, description: "Extra high reasoning depth"},
	{idSuffix: "-xhigh", labelSuffix: "(XHigh)", effort: "xhigh", rank: 5, description: "Extra high reasoning depth"},
	{idSuffix: "-extra", labelSuffix: "(Extra High)", effort: "xhigh", rank: 5, description: "Extra high reasoning depth"},
	{idSuffix: "-extra", labelSuffix: "(Extra)", effort: "xhigh", rank: 5, description: "Extra high reasoning depth"},
	{idSuffix: "-high", labelSuffix: "(High)", effort: "high", rank: 4, description: "Deeper reasoning for complex tasks"},
	{idSuffix: "-max", labelSuffix: "(Max)", effort: "max", rank: 6, description: "Maximum reasoning depth"},
	{idSuffix: "-ultra", labelSuffix: "(Ultra)", effort: "ultra", rank: 7, description: "Maximum reasoning depth"},
}

func canonicalEffortKey(raw string) string {
	clean := strings.ToLower(strings.TrimSpace(raw))
	clean = strings.ReplaceAll(clean, "_", "-")
	clean = strings.Join(strings.Fields(clean), "-")
	switch clean {
	case "extra-high", "extrahigh", "extra", "x-high", "xhigh":
		return "xhigh"
	case "med":
		return "medium"
	case "min":
		return "minimal"
	default:
		return clean
	}
}

func normalizeEffortSlug(raw string) string {
	clean := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for _, r := range clean {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case r == ' ' || r == '-' || r == '_':
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		default:
			return ""
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" || len(slug) > 32 {
		return ""
	}
	return slug
}

func effortRank(effort string) int {
	canonical := canonicalEffortKey(effort)
	for _, spec := range modelEffortSpecs {
		if spec.effort == canonical {
			return spec.rank
		}
	}
	return 99
}

var nonEffortQualifiers = map[string]bool{
	"preview": true, "beta": true, "alpha": true, "experimental": true, "exp": true,
	"latest": true, "legacy": true, "stable": true, "deprecated": true,
	"thinking": true, "reasoning": true, "instruct": true, "chat": true,
	"vision": true, "code": true, "lite": true, "mini": true, "nano": true,
	"flash": true, "pro": true, "turbo": true, "fast": true, "default": true, "base": true,
}

func splitModelVariant(id, label string) (baseID, displayName, effort string) {
	trimmedLabel := strings.TrimSpace(label)
	lowerLabel := strings.ToLower(trimmedLabel)
	for _, spec := range modelEffortSpecs {
		if strings.HasSuffix(id, spec.idSuffix) && strings.HasSuffix(lowerLabel, strings.ToLower(spec.labelSuffix)) {
			base := strings.TrimSuffix(id, spec.idSuffix)
			name := strings.TrimSpace(trimmedLabel[:len(trimmedLabel)-len(spec.labelSuffix)])
			if base != "" && name != "" {
				return base, name, spec.effort
			}
		}
	}
	// Generic fallback for unseen future effort tiers (e.g., `gemini-5-next-deep\tGemini Next (Deep)`),
	// excluding non-effort release/modality qualifiers like `(Preview)` or `(Thinking)`.
	if open := strings.LastIndex(trimmedLabel, "("); open > 0 && strings.HasSuffix(trimmedLabel, ")") {
		inner := strings.TrimSpace(trimmedLabel[open+1 : len(trimmedLabel)-1])
		prefixName := strings.TrimSpace(trimmedLabel[:open])
		slug := normalizeEffortSlug(inner)
		if prefixName != "" && slug != "" && !nonEffortQualifiers[slug] && strings.HasSuffix(id, "-"+slug) {
			base := strings.TrimSuffix(id, "-"+slug)
			if base != "" && strings.TrimRight(base, "-") == base {
				return base, prefixName, canonicalEffortKey(slug)
			}
		}
	}
	if trimmedLabel == "" {
		return id, id, ""
	}
	return id, trimmedLabel, ""
}

func splitModelLine(line string) []string {
	if strings.ContainsRune(line, '\t') {
		return strings.SplitN(line, "\t", 2)
	}
	for i := 0; i < len(line)-1; i++ {
		if line[i] == ' ' && line[i+1] == ' ' {
			id := strings.TrimSpace(line[:i])
			label := strings.TrimSpace(line[i+2:])
			if id != "" && label != "" {
				return []string{id, label}
			}
			break
		}
	}
	return []string{line}
}

func validModelToken(s string) bool {
	return s != "" && len(s) <= 256 && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

func parseModelsOutput(raw []byte) []modelEntry {
	lines := strings.Split(string(raw), "\n")
	order := []string{}
	byModel := map[string]*modelEntry{}
	seenEfforts := map[string]map[string]bool{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.ContainsFunc(line, func(r rune) bool { return unicode.IsControl(r) && r != '\t' }) {
			continue
		}
		parts := splitModelLine(line)
		id := strings.TrimSpace(parts[0])
		if !validModelToken(id) || strings.ContainsFunc(id, unicode.IsSpace) {
			continue
		}
		label := id
		if len(parts) == 2 {
			candidate := strings.TrimSpace(parts[1])
			if !validModelToken(candidate) {
				continue
			}
			label = candidate
		}
		baseID, displayName, effort := splitModelVariant(id, label)
		if isOrchestratorModel(baseID) {
			baseID = canonicalOrchestratorModelID
			displayName = canonicalOrchestratorDisplayName
			effort = ""
		}
		if !validModelToken(baseID) {
			continue
		}
		entry, ok := byModel[baseID]
		if !ok {
			if len(order) >= 128 {
				continue
			}
			entry = &modelEntry{
				Model:                     baseID,
				DisplayName:               displayName,
				SupportedReasoningEfforts: []reasoningEffortEntry{},
			}
			byModel[baseID] = entry
			seenEfforts[baseID] = map[string]bool{}
			order = append(order, baseID)
		}
		if effort != "" && !seenEfforts[baseID][effort] {
			seenEfforts[baseID][effort] = true
			desc := ""
			for _, spec := range modelEffortSpecs {
				if spec.effort == effort {
					desc = spec.description
					break
				}
			}
			entry.SupportedReasoningEfforts = append(entry.SupportedReasoningEfforts, reasoningEffortEntry{
				Effort:      effort,
				Description: desc,
				nativeID:    id,
				nativeLabel: label,
			})
		}
	}
	result := make([]modelEntry, 0, len(order))
	for _, id := range order {
		entry := byModel[id]
		sort.Slice(entry.SupportedReasoningEfforts, func(i, j int) bool {
			return effortRank(entry.SupportedReasoningEfforts[i].Effort) < effortRank(entry.SupportedReasoningEfforts[j].Effort)
		})
		for _, pref := range []string{"high", "medium", "low", "xhigh", "max", "ultra", "minimal", "none"} {
			if seenEfforts[id][pref] {
				entry.DefaultReasoningEffort = pref
				break
			}
		}
		if entry.DefaultReasoningEffort == "" && len(entry.SupportedReasoningEfforts) > 0 {
			entry.DefaultReasoningEffort = entry.SupportedReasoningEfforts[len(entry.SupportedReasoningEfforts)-1].Effort
		}
		result = append(result, *entry)
	}
	return result
}

func cloneModelEntries(entries []modelEntry) []modelEntry {
	out := make([]modelEntry, len(entries))
	for i, e := range entries {
		e.SupportedReasoningEfforts = append([]reasoningEffortEntry(nil), e.SupportedReasoningEfforts...)
		out[i] = e
	}
	return out
}

func (r *Router) SetModelsCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.modelsTTL = ttl
	r.mu.Unlock()
}

// Models returns the host's Antigravity model catalog in Codex models/list shape.
func (r *Router) Models(ctx context.Context, workspace string) (any, error) {
	data, _, err := r.modelsWithEpoch(ctx, workspace)
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": data, "next_cursor": nil}, nil
}

func (r *Router) modelsWithEpoch(ctx context.Context, workspace string) ([]modelEntry, uint64, error) {
	r.checkBinaryUpdated()
	r.mu.Lock()
	ttl := r.modelsTTL
	binary := r.binary
	env := r.childEnvironment()
	startEpoch := r.binaryEpoch
	if workspace == "" {
		workspace = r.workspace
	}
	r.mu.Unlock()

	ws, err := canonical(workspace)
	if err != nil {
		return nil, startEpoch, err
	}

	r.modelsMu.Lock()
	defer r.modelsMu.Unlock()
	if ttl > 0 && r.modelsEpoch == startEpoch && !r.modelsAt.IsZero() && r.modelsWorkspace == ws && time.Since(r.modelsAt) < ttl {
		return cloneModelEntries(r.modelsCached), r.modelsEpoch, nil
	}

	path, err := exec.LookPath(binary)
	if err != nil {
		return nil, startEpoch, errors.New("Install the agy CLI on the host")
	}
	mctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()

	cmd := exec.CommandContext(mctx, path, "models")
	cmd.Dir = ws
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{dst: &stdout, remaining: 128 * 1024}
	cmd.Stderr = &limitedWriter{dst: &stderr, remaining: 4096}
	if err := cmd.Run(); err != nil {
		return nil, startEpoch, errors.New("Antigravity model discovery failed")
	}

	entries := parseModelsOutput(stdout.Bytes())
	if ttl > 0 && r.currentBinaryEpoch() == startEpoch {
		r.modelsCached = cloneModelEntries(entries)
		r.modelsWorkspace = ws
		r.modelsAt = time.Now()
		r.modelsEpoch = startEpoch
	}
	return entries, startEpoch, nil
}
