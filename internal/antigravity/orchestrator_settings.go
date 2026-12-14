package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/acp"
)

const (
	orchestratorPlannerOption        = "orchestrator_planner"
	orchestratorExecutorOption       = "orchestrator_executor"
	canonicalOrchestratorModelID     = "gemini-pro-orchestrator"
	canonicalOrchestratorDisplayName = "Orchestrator"
	maxAGYSettingsBytes              = 1 << 20
)

type agyOrchestratorConfig struct {
	Planner  string `json:"planner,omitempty"`
	Executor string `json:"executor,omitempty"`
}

var (
	plannerRoleFamilies  = []string{"gemini-4-neon", "gemini-4-carbon", "gemini-4-argon", "claude-opus-5-5"}
	executorRoleFamilies = []string{"gemini-4-hydrogen", "gemini-4-neon", "claude-sonnet-5-5"}
)

func isOrchestratorModel(modelID string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(modelID)), "orchestrator")
}

func resolveNativeOrchestratorID(offered []acp.OptionValue, plannerLabel, fallbackCurrent string) string {
	var orchIDs []string
	for _, v := range offered {
		if isOrchestratorModel(v.Value) {
			orchIDs = append(orchIDs, v.Value)
		}
	}
	if len(orchIDs) == 0 {
		return ""
	}
	hint := strings.ToLower(strings.TrimSpace(plannerLabel))
	if hint != "" {
		switch {
		case strings.Contains(hint, "neon"):
			if slices.Contains(orchIDs, "gemini-pro-orchestrator-neon") {
				return "gemini-pro-orchestrator-neon"
			}
		case strings.Contains(hint, "argon"):
			if slices.Contains(orchIDs, "gemini-pro-orchestrator-argon") {
				return "gemini-pro-orchestrator-argon"
			}
		case strings.Contains(hint, "carbon"):
			if slices.Contains(orchIDs, canonicalOrchestratorModelID) {
				return canonicalOrchestratorModelID
			}
		}
	}
	if isOrchestratorModel(fallbackCurrent) && slices.Contains(orchIDs, fallbackCurrent) {
		return fallbackCurrent
	}
	if slices.Contains(orchIDs, canonicalOrchestratorModelID) {
		return canonicalOrchestratorModelID
	}
	return orchIDs[0]
}

func collapseOrchestratorModelOption(opt acp.Option) acp.Option {
	if opt.ID != modelOption {
		return opt
	}
	values := make([]acp.OptionValue, 0, len(opt.Values))
	seenOrch := false
	for _, v := range opt.Values {
		if isOrchestratorModel(v.Value) {
			if seenOrch {
				continue
			}
			seenOrch = true
			values = append(values, acp.OptionValue{
				Value: canonicalOrchestratorModelID,
				Name:  canonicalOrchestratorDisplayName,
			})
			continue
		}
		values = append(values, v)
	}
	opt.Values = values
	if seenOrch && isOrchestratorModel(opt.CurrentValue) {
		opt.CurrentValue = canonicalOrchestratorModelID
	}
	return opt
}

func isOrchestratorRoleOption(id string) bool {
	return id == orchestratorPlannerOption || id == orchestratorExecutorOption
}

func cleanSettingsString(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 256 || !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
		return ""
	}
	return s
}

func resolveEnvHome(env []string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], "HOME="); ok && filepath.IsAbs(v) {
			return v
		}
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		return home
	}
	return ""
}

func (r *Router) effectiveSettingsPath() string {
	r.mu.Lock()
	custom := r.settingsPath
	env := r.childEnvironment()
	r.mu.Unlock()
	if custom != "" {
		return custom
	}
	home := resolveEnvHome(env)
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
}

func readRegularFileLimited(path string, maxBytes int64) ([]byte, error) {
	linfo, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() || linfo.Size() > maxBytes {
		return nil, errors.New("Antigravity settings file cannot be accessed safely")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil || !os.SameFile(linfo, finfo) || !finfo.Mode().IsRegular() || finfo.Size() > maxBytes {
		return nil, errors.New("Antigravity settings file changed unsafely")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, errors.New("Antigravity settings file exceeds size limit")
	}
	return raw, nil
}

func readOrchestratorConfigFile(path string) agyOrchestratorConfig {
	if path == "" {
		return agyOrchestratorConfig{}
	}
	raw, err := readRegularFileLimited(path, maxAGYSettingsBytes)
	if err != nil {
		return agyOrchestratorConfig{}
	}
	var root struct {
		Orchestrator *agyOrchestratorConfig `json:"orchestrator"`
	}
	if json.Unmarshal(raw, &root) != nil || root.Orchestrator == nil {
		return agyOrchestratorConfig{}
	}
	return agyOrchestratorConfig{
		Planner:  cleanSettingsString(root.Orchestrator.Planner),
		Executor: cleanSettingsString(root.Orchestrator.Executor),
	}
}

func writeOrchestratorConfigFile(path, optionID, value string) error {
	if path == "" {
		return errors.New("Antigravity settings path is unavailable")
	}
	cleanVal := cleanSettingsString(value)
	if cleanVal == "" || !isOrchestratorRoleOption(optionID) {
		return errors.New("invalid Antigravity orchestrator option")
	}
	root := map[string]json.RawMessage{}
	raw, readErr := readRegularFileLimited(path, maxAGYSettingsBytes)
	if readErr == nil {
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := json.Unmarshal(raw, &root); err != nil || root == nil {
				return errors.New("Antigravity settings file is malformed JSON")
			}
		}
	} else if !os.IsNotExist(readErr) {
		return errors.New("Antigravity settings file cannot be modified safely")
	}

	orchMap := map[string]any{}
	if existing, ok := root["orchestrator"]; ok && len(existing) > 0 && string(existing) != "null" {
		if err := json.Unmarshal(existing, &orchMap); err != nil || orchMap == nil {
			orchMap = map[string]any{}
		}
	}
	if optionID == orchestratorPlannerOption {
		orchMap["planner"] = cleanVal
	} else {
		orchMap["executor"] = cleanVal
	}
	encodedOrch, err := json.Marshal(orchMap)
	if err != nil {
		return err
	}
	root["orchestrator"] = encodedOrch
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return errors.New("cannot create Antigravity settings directory")
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.json")
	if err != nil {
		return errors.New("cannot write Antigravity settings file")
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return errors.New("cannot write Antigravity settings file")
	}
	if _, err := tmp.Write(out); err != nil {
		_ = tmp.Close()
		return errors.New("cannot write Antigravity settings file")
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return errors.New("cannot flush Antigravity settings file")
	}
	if err := tmp.Close(); err != nil {
		return errors.New("cannot write Antigravity settings file")
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return errors.New("cannot save Antigravity settings file")
	}
	return nil
}

// Lock ordering: settingsMu -> mu (effectiveSettingsPath reads under mu and unlocks before locking settingsMu).
func (r *Router) refreshOrchestratorConfig() agyOrchestratorConfig {
	path := r.effectiveSettingsPath()
	r.settingsMu.Lock()
	cfg := readOrchestratorConfigFile(path)
	r.mu.Lock()
	r.cachedOrchCfg = cfg
	r.mu.Unlock()
	r.settingsMu.Unlock()
	return cfg
}

func (r *Router) ensureOrchestratorCatalog(ctx context.Context, workspace, activeModel string) ([]modelEntry, agyOrchestratorConfig) {
	cfg := r.refreshOrchestratorConfig()
	if !isOrchestratorModel(activeModel) {
		r.mu.Lock()
		models := cloneModelEntries(r.lastModels)
		r.mu.Unlock()
		return models, cfg
	}
	ws := workspace
	if cws, err := canonical(workspace); err == nil {
		ws = cws
	}

	r.mu.Lock()
	cached := cloneModelEntries(r.lastModels)
	cachedWS := r.lastModelsWS
	ttl := r.modelsTTL
	closing := r.closing
	refreshing := r.modelsRefreshing
	r.mu.Unlock()

	if len(cached) > 0 && (cachedWS == "" || cachedWS == ws) {
		if !closing && ttl > 0 && !refreshing && r.modelsMu.TryLock() {
			expired := r.modelsAt.IsZero() || r.modelsWorkspace != ws || time.Since(r.modelsAt) >= ttl
			r.modelsMu.Unlock()
			if expired {
				r.mu.Lock()
				if !r.closing && !r.modelsRefreshing && r.ctx != nil && r.ctx.Err() == nil {
					r.modelsRefreshing = true
					modelsCtx := r.ctx
					r.modelsWG.Add(1)
					go func() {
						defer r.modelsWG.Done()
						defer func() {
							r.mu.Lock()
							r.modelsRefreshing = false
							r.mu.Unlock()
						}()
						res, err := r.Models(modelsCtx, ws)
						if err == nil {
							if m, ok := res.(map[string]any); ok {
								if list, ok := m["data"].([]modelEntry); ok {
									r.mu.Lock()
									r.lastModels = cloneModelEntries(list)
									r.lastModelsWS = ws
									r.mu.Unlock()
								}
							}
						}
					}()
				}
				r.mu.Unlock()
			}
		}
		return cached, cfg
	}

	res, err := r.Models(ctx, workspace)
	if err == nil {
		if m, ok := res.(map[string]any); ok {
			if list, ok := m["data"].([]modelEntry); ok {
				r.mu.Lock()
				r.lastModels = cloneModelEntries(list)
				r.lastModelsWS = ws
				r.mu.Unlock()
				return list, cfg
			}
		}
	}
	r.mu.Lock()
	models := cloneModelEntries(r.lastModels)
	r.mu.Unlock()
	return models, cfg
}

func effortLabelSuffix(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "low":
		return "Low"
	case "medium":
		return "Medium"
	case "high":
		return "High"
	case "xhigh":
		return "XHigh"
	default:
		clean := strings.TrimSpace(effort)
		if clean == "" {
			return ""
		}
		runes := []rune(clean)
		runes[0] = unicode.ToUpper(runes[0])
		return string(runes)
	}
}

func splitRoleValueParts(label string) (family, effort string) {
	trimmed := strings.TrimSpace(label)
	for _, spec := range modelEffortSpecs {
		if len(trimmed) > len(spec.labelSuffix) && strings.EqualFold(trimmed[len(trimmed)-len(spec.labelSuffix):], spec.labelSuffix) {
			fam := strings.TrimSpace(trimmed[:len(trimmed)-len(spec.labelSuffix)])
			if fam != "" {
				return fam, spec.effort
			}
		}
	}
	return trimmed, ""
}

func defaultRoleChoice(entries []modelEntry, preferredFamilies []string) string {
	for _, pref := range preferredFamilies {
		for _, entry := range entries {
			if entry.Model != pref {
				continue
			}
			for _, eff := range entry.SupportedReasoningEfforts {
				if eff.Effort == "high" {
					return fmt.Sprintf("%s (%s)", entry.DisplayName, effortLabelSuffix(eff.Effort))
				}
			}
			if len(entry.SupportedReasoningEfforts) > 0 {
				eff := entry.SupportedReasoningEfforts[len(entry.SupportedReasoningEfforts)-1]
				return fmt.Sprintf("%s (%s)", entry.DisplayName, effortLabelSuffix(eff.Effort))
			}
			return entry.DisplayName
		}
	}
	if len(entries) == 0 {
		return ""
	}
	first := entries[0]
	for _, eff := range first.SupportedReasoningEfforts {
		if eff.Effort == "high" {
			return fmt.Sprintf("%s (%s)", first.DisplayName, effortLabelSuffix(eff.Effort))
		}
	}
	if len(first.SupportedReasoningEfforts) > 0 {
		eff := first.SupportedReasoningEfforts[len(first.SupportedReasoningEfforts)-1]
		return fmt.Sprintf("%s (%s)", first.DisplayName, effortLabelSuffix(eff.Effort))
	}
	return first.DisplayName
}

func buildRoleOption(id, name, saved, activeModel string, models []modelEntry, allowedFamilies []string) (acp.Option, bool) {
	var eligible []modelEntry
	for _, entry := range models {
		if isOrchestratorModel(entry.Model) {
			continue
		}
		if slices.Contains(allowedFamilies, entry.Model) {
			eligible = append(eligible, entry)
		}
	}
	if len(eligible) == 0 {
		for _, entry := range models {
			if !isOrchestratorModel(entry.Model) {
				eligible = append(eligible, entry)
			}
		}
	}

	var values []acp.OptionValue
	seen := map[string]bool{}
	for _, entry := range eligible {
		group := strings.TrimSpace(entry.DisplayName)
		if group == "" {
			group = entry.Model
		}
		if len(entry.SupportedReasoningEfforts) == 0 {
			if !seen[group] {
				seen[group] = true
				values = append(values, acp.OptionValue{Value: group, Name: group, Group: group, Description: "default"})
			}
			continue
		}
		for _, eff := range entry.SupportedReasoningEfforts {
			label := fmt.Sprintf("%s (%s)", group, effortLabelSuffix(eff.Effort))
			if !seen[label] {
				seen[label] = true
				values = append(values, acp.OptionValue{Value: label, Name: label, Group: group, Description: eff.Effort})
			}
		}
	}

	current := cleanSettingsString(saved)
	if current == "" {
		preferred := executorRoleFamilies
		if id == orchestratorPlannerOption {
			switch {
			case strings.Contains(activeModel, "neon"):
				preferred = []string{"gemini-4-neon", "gemini-4-carbon", "gemini-4-argon", "claude-opus-5-5"}
			case strings.Contains(activeModel, "argon"):
				preferred = []string{"gemini-4-argon", "gemini-4-carbon", "gemini-4-neon", "claude-opus-5-5"}
			default:
				preferred = []string{"gemini-4-carbon", "gemini-4-neon", "gemini-4-argon", "claude-opus-5-5"}
			}
		}
		current = defaultRoleChoice(eligible, preferred)
	}
	if current != "" && !seen[current] {
		fam, eff := splitRoleValueParts(current)
		values = append([]acp.OptionValue{{Value: current, Name: current, Group: fam, Description: eff}}, values...)
	}
	if len(values) == 0 {
		return acp.Option{}, false
	}
	return acp.Option{
		ID:           id,
		Name:         name,
		Category:     id,
		CurrentValue: current,
		Values:       values,
	}, true
}

func buildOrchestratorOptions(models []modelEntry, activeModel string, cfg agyOrchestratorConfig) []acp.Option {
	if !isOrchestratorModel(activeModel) {
		return nil
	}
	var out []acp.Option
	if opt, ok := buildRoleOption(orchestratorPlannerOption, "Planner", cfg.Planner, activeModel, models, plannerRoleFamilies); ok {
		out = append(out, opt)
	}
	if opt, ok := buildRoleOption(orchestratorExecutorOption, "Executor", cfg.Executor, activeModel, models, executorRoleFamilies); ok {
		out = append(out, opt)
	}
	return out
}
