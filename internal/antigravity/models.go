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
	{idSuffix: "-low", labelSuffix: "(Low)", effort: "low", rank: 0, description: "Fast responses with light reasoning"},
	{idSuffix: "-medium", labelSuffix: "(Medium)", effort: "medium", rank: 1, description: "Balanced speed and reasoning depth"},
	{idSuffix: "-high", labelSuffix: "(High)", effort: "high", rank: 2, description: "Deeper reasoning for complex tasks"},
	{idSuffix: "-xhigh", labelSuffix: "(XHigh)", effort: "xhigh", rank: 3, description: "Maximum reasoning depth"},
}

func effortRank(effort string) int {
	for _, spec := range modelEffortSpecs {
		if spec.effort == effort {
			return spec.rank
		}
	}
	return 99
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
	if trimmedLabel == "" {
		return id, id, ""
	}
	return id, trimmedLabel, ""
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
		parts := strings.SplitN(line, "\t", 2)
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
			})
		}
	}
	result := make([]modelEntry, 0, len(order))
	for _, id := range order {
		entry := byModel[id]
		sort.Slice(entry.SupportedReasoningEfforts, func(i, j int) bool {
			return effortRank(entry.SupportedReasoningEfforts[i].Effort) < effortRank(entry.SupportedReasoningEfforts[j].Effort)
		})
		for _, pref := range []string{"high", "medium", "low", "xhigh"} {
			if seenEfforts[id][pref] {
				entry.DefaultReasoningEffort = pref
				break
			}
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
	r.mu.Lock()
	ttl := r.modelsTTL
	binary := r.binary
	env := r.childEnvironment()
	if workspace == "" {
		workspace = r.workspace
	}
	r.mu.Unlock()

	ws, err := canonical(workspace)
	if err != nil {
		return nil, err
	}

	r.modelsMu.Lock()
	defer r.modelsMu.Unlock()
	if ttl > 0 && !r.modelsAt.IsZero() && r.modelsWorkspace == ws && time.Since(r.modelsAt) < ttl {
		return map[string]any{"data": cloneModelEntries(r.modelsCached), "next_cursor": nil}, nil
	}

	path, err := exec.LookPath(binary)
	if err != nil {
		return nil, errors.New("Install the agy CLI on the host")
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
		return nil, errors.New("Antigravity model discovery failed")
	}

	entries := parseModelsOutput(stdout.Bytes())
	if ttl > 0 {
		r.modelsCached = cloneModelEntries(entries)
		r.modelsWorkspace = ws
		r.modelsAt = time.Now()
	}
	return map[string]any{"data": entries, "next_cursor": nil}, nil
}
