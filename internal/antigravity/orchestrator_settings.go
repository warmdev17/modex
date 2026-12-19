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
	"github.com/warmdev/modex/internal/hoststate"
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
	defaultPlannerPreferences  = []string{"gemini-4-neon", "gemini-4-carbon", "gemini-4-argon", "claude-opus-5-5"}
	defaultExecutorPreferences = []string{"gemini-helium", "gemini-4-hydrogen", "gemini-4-neon", "claude-sonnet-5-5"}
)

var orchestratorQualifierStopWords = map[string]bool{
	"gemini": true, "claude": true, "orchestrator": true, "pro": true,
	"model": true, "thinking": true, "preview": true,
	"none": true, "minimal": true, "low": true, "medium": true,
	"high": true, "xhigh": true, "extra": true, "max": true, "ultra": true,
}

func isOrchestratorModel(modelID string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(modelID)), "orchestrator")
}

func extractQualifierTokens(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, tok := range strings.Fields(normalizeFamilyKey(raw)) {
		if tok == "" || orchestratorQualifierStopWords[tok] || isAllDigits(tok) || seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
	}
	return out
}

func orchestratorOptionQualifiers(v acp.OptionValue) (valueQuals, nameQuals []string) {
	lowerVal := strings.ToLower(strings.TrimSpace(v.Value))
	if idx := strings.Index(lowerVal, "orchestrator-"); idx >= 0 {
		valueQuals = extractQualifierTokens(lowerVal[idx+len("orchestrator-"):])
	}
	trimmedName := strings.TrimSpace(v.Name)
	if open := strings.LastIndex(trimmedName, "("); open >= 0 && strings.HasSuffix(trimmedName, ")") {
		nameQuals = extractQualifierTokens(trimmedName[open+1 : len(trimmedName)-1])
	}
	return valueQuals, nameQuals
}

func resolveNativeOrchestratorID(offered []acp.OptionValue, plannerLabel, fallbackCurrent string) string {
	var orchOpts []acp.OptionValue
	var orchIDs []string
	for _, v := range offered {
		if isOrchestratorModel(v.Value) {
			orchOpts = append(orchOpts, v)
			orchIDs = append(orchIDs, v.Value)
		}
	}
	if len(orchIDs) == 0 {
		return ""
	}
	hintBase, _ := splitRoleValueParts(plannerLabel)
	hintTokens := extractQualifierTokens(hintBase)
	if len(hintTokens) > 0 {
		hintSet := make(map[string]bool, len(hintTokens))
		for _, tok := range hintTokens {
			hintSet[tok] = true
		}
		// Prefer explicit ID suffix match (e.g. gemini-pro-orchestrator-neon / -helium),
		// then display-name parenthetical match (e.g. Orchestrator (Carbon) -> gemini-pro-orchestrator).
		for _, v := range orchOpts {
			valueQuals, _ := orchestratorOptionQualifiers(v)
			for _, q := range valueQuals {
				if hintSet[q] {
					return v.Value
				}
			}
		}
		for _, v := range orchOpts {
			_, nameQuals := orchestratorOptionQualifiers(v)
			for _, q := range nameQuals {
				if hintSet[q] {
					return v.Value
				}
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
	if err := hoststate.EnsureDirIfMissing(filepath.Dir(path)); err != nil {
		return errors.New("cannot create Antigravity settings directory")
	}
	if err := hoststate.WritePrivateFileAtomic(path, out); err != nil {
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
	r.checkBinaryUpdated()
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
	curEpoch := r.binaryEpoch
	var cached []modelEntry
	if r.lastModelsEpoch == curEpoch {
		cached = cloneModelEntries(r.lastModels)
	}
	cachedWS := r.lastModelsWS
	ttl := r.modelsTTL
	closing := r.closing
	refreshing := r.modelsRefreshing
	r.mu.Unlock()

	if len(cached) > 0 && (cachedWS == "" || cachedWS == ws) {
		if !closing && ttl > 0 && !refreshing && r.modelsMu.TryLock() {
			expired := r.modelsEpoch != curEpoch || r.modelsAt.IsZero() || r.modelsWorkspace != ws || time.Since(r.modelsAt) >= ttl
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
						list, fetchEpoch, err := r.modelsWithEpoch(modelsCtx, ws)
						if err == nil {
							r.mu.Lock()
							if r.binaryEpoch == fetchEpoch {
								r.lastModels = cloneModelEntries(list)
								r.lastModelsWS = ws
								r.lastModelsEpoch = fetchEpoch
							}
							r.mu.Unlock()
						}
					}()
				}
				r.mu.Unlock()
			}
		}
		return cached, cfg
	}

	list, fetchEpoch, err := r.modelsWithEpoch(ctx, workspace)
	if err == nil {
		r.mu.Lock()
		if r.binaryEpoch == fetchEpoch {
			r.lastModels = cloneModelEntries(list)
			r.lastModelsWS = ws
			r.lastModelsEpoch = fetchEpoch
		}
		r.mu.Unlock()
		return list, cfg
	}
	r.mu.Lock()
	var models []modelEntry
	if r.lastModelsEpoch == r.binaryEpoch {
		models = cloneModelEntries(r.lastModels)
	}
	r.mu.Unlock()
	return models, cfg
}

func effortLabelSuffix(effort string) string {
	switch canonicalEffortKey(effort) {
	case "none":
		return "None"
	case "minimal":
		return "Minimal"
	case "low":
		return "Low"
	case "medium":
		return "Medium"
	case "high":
		return "High"
	case "xhigh":
		return "XHigh"
	case "max":
		return "Max"
	case "ultra":
		return "Ultra"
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

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func normalizeFamilyKey(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastSpace := false
	for _, r := range lower {
		switch {
		case r == '-' || r == '_' || r == '/' || unicode.IsSpace(r):
			if b.Len() > 0 && !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.':
			b.WriteRune(r)
			lastSpace = false
		}
	}
	return strings.TrimSpace(b.String())
}

func hasGenerationToken(norm string) bool {
	for _, p := range strings.Fields(norm) {
		if isAllDigits(p) && len(p) <= 2 {
			return true
		}
	}
	return false
}

// stripGenerationTokens drops standalone 1-2 digit generation tokens (e.g. "4"
// in "gemini 4 neon") while preserving decimal model versions like "5.5".
func stripGenerationTokens(norm string) string {
	parts := strings.Fields(norm)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if isAllDigits(p) && len(p) <= 2 {
			continue
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return norm
	}
	return strings.Join(out, " ")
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
	if open := strings.LastIndex(trimmed, "("); open > 0 && strings.HasSuffix(trimmed, ")") {
		inner := strings.TrimSpace(trimmed[open+1 : len(trimmed)-1])
		fam := strings.TrimSpace(trimmed[:open])
		if fam != "" && inner != "" {
			return fam, canonicalEffortKey(inner)
		}
	}
	return trimmed, ""
}

func roleOptionLabel(group string, eff reasoningEffortEntry) string {
	if lbl := strings.TrimSpace(eff.nativeLabel); lbl != "" {
		return lbl
	}
	return fmt.Sprintf("%s (%s)", group, effortLabelSuffix(eff.Effort))
}

func entryGroupName(entry modelEntry) string {
	if g := strings.TrimSpace(entry.DisplayName); g != "" {
		return g
	}
	return entry.Model
}

func preferredRoleValueForEntry(entry modelEntry) string {
	group := entryGroupName(entry)
	if len(entry.SupportedReasoningEfforts) == 0 {
		return group
	}
	if def := canonicalEffortKey(entry.DefaultReasoningEffort); def != "" {
		for _, eff := range entry.SupportedReasoningEfforts {
			if canonicalEffortKey(eff.Effort) == def {
				return roleOptionLabel(group, eff)
			}
		}
	}
	for _, eff := range entry.SupportedReasoningEfforts {
		if canonicalEffortKey(eff.Effort) == "high" {
			return roleOptionLabel(group, eff)
		}
	}
	last := entry.SupportedReasoningEfforts[len(entry.SupportedReasoningEfforts)-1]
	return roleOptionLabel(group, last)
}

func defaultRoleChoice(entries []modelEntry, preferredFamilies []string) string {
	for _, pref := range preferredFamilies {
		prefNorm := normalizeFamilyKey(pref)
		prefStripped := stripGenerationTokens(prefNorm)
		for _, entry := range entries {
			if entry.Model == pref || normalizeFamilyKey(entry.Model) == prefNorm || normalizeFamilyKey(entry.DisplayName) == prefNorm {
				return preferredRoleValueForEntry(entry)
			}
		}
		for _, entry := range entries {
			if stripGenerationTokens(normalizeFamilyKey(entry.Model)) == prefStripped ||
				stripGenerationTokens(normalizeFamilyKey(entry.DisplayName)) == prefStripped {
				return preferredRoleValueForEntry(entry)
			}
		}
	}
	if len(entries) == 0 {
		return ""
	}
	return preferredRoleValueForEntry(entries[0])
}

func matchEntryEffortLabel(entry modelEntry, effKey string) string {
	group := entryGroupName(entry)
	if effKey != "" {
		for _, eff := range entry.SupportedReasoningEfforts {
			if canonicalEffortKey(eff.Effort) == effKey {
				return roleOptionLabel(group, eff)
			}
		}
	}
	return preferredRoleValueForEntry(entry)
}

func resolveSavedRoleValue(saved string, eligible []modelEntry, values []acp.OptionValue, seen map[string]bool) string {
	if saved == "" {
		return ""
	}
	if seen[saved] {
		return saved
	}
	for _, v := range values {
		if strings.EqualFold(v.Value, saved) {
			return v.Value
		}
	}
	// Match raw native variant ID (e.g. "gemini-4-neon-xhigh") or synthetic "<model>-<effort>".
	for _, entry := range eligible {
		group := entryGroupName(entry)
		for _, eff := range entry.SupportedReasoningEfforts {
			if eff.nativeID != "" && strings.EqualFold(eff.nativeID, saved) {
				return roleOptionLabel(group, eff)
			}
			if eff.Effort != "" && strings.EqualFold(entry.Model+"-"+eff.Effort, saved) {
				return roleOptionLabel(group, eff)
			}
		}
		if strings.EqualFold(entry.Model, saved) {
			return preferredRoleValueForEntry(entry)
		}
	}
	// Match normalized family + effort (exact normalized pass first so distinct live
	// generations never collide, then generation-stripped alias pass so "Gemini 4 Neon"
	// resolves cleanly to live "Gemini Neon").
	savedFam, savedEff := splitRoleValueParts(saved)
	savedEffKey := canonicalEffortKey(savedEff)
	savedNorm := normalizeFamilyKey(savedFam)
	if savedNorm != "" {
		for _, entry := range eligible {
			if normalizeFamilyKey(entry.DisplayName) == savedNorm || normalizeFamilyKey(entry.Model) == savedNorm {
				return matchEntryEffortLabel(entry, savedEffKey)
			}
		}
		savedStripped := stripGenerationTokens(savedNorm)
		savedHasGen := hasGenerationToken(savedNorm)
		if savedStripped != "" {
			for _, entry := range eligible {
				dispNorm := normalizeFamilyKey(entry.DisplayName)
				modelNorm := normalizeFamilyKey(entry.Model)
				// Allow dropped-generation rename matching (e.g. "Gemini 4 Neon" <-> "Gemini Neon")
				// only when at most one side specifies an explicit standalone generation digit;
				// never silently rebind retired "Gemini 2 Pro" to live "Gemini 3 Pro".
				if !(savedHasGen && hasGenerationToken(dispNorm)) && stripGenerationTokens(dispNorm) == savedStripped {
					return matchEntryEffortLabel(entry, savedEffKey)
				}
				if !(savedHasGen && hasGenerationToken(modelNorm)) && stripGenerationTokens(modelNorm) == savedStripped {
					return matchEntryEffortLabel(entry, savedEffKey)
				}
			}
		}
	}
	return saved
}

func buildRoleOption(id, name, saved, activeModel string, models []modelEntry) (acp.Option, bool) {
	// Expose ALL live non-orchestrator models returned by `agy models` for both
	// Planner and Executor without hardcoded allowlists.
	var eligible []modelEntry
	for _, entry := range models {
		if !isOrchestratorModel(entry.Model) {
			eligible = append(eligible, entry)
		}
	}

	var values []acp.OptionValue
	seen := map[string]bool{}
	for _, entry := range eligible {
		group := entryGroupName(entry)
		if len(entry.SupportedReasoningEfforts) == 0 {
			if !seen[group] {
				seen[group] = true
				values = append(values, acp.OptionValue{Value: group, Name: group, Group: group, Description: "default"})
			}
			continue
		}
		for _, eff := range entry.SupportedReasoningEfforts {
			label := roleOptionLabel(group, eff)
			if !seen[label] {
				seen[label] = true
				values = append(values, acp.OptionValue{Value: label, Name: label, Group: group, Description: eff.Effort})
			}
		}
	}

	current := resolveSavedRoleValue(cleanSettingsString(saved), eligible, values, seen)
	if current == "" {
		preferred := defaultExecutorPreferences
		if id == orchestratorPlannerOption {
			preferred = defaultPlannerPreferences
			if qual := extractQualifierTokens(activeModel); len(qual) > 0 {
				var activePref []string
				for _, entry := range eligible {
					entryNorm := " " + normalizeFamilyKey(entry.Model) + " " + normalizeFamilyKey(entry.DisplayName) + " "
					for _, q := range qual {
						if strings.Contains(entryNorm, " "+q+" ") {
							activePref = append(activePref, entry.Model)
							break
						}
					}
				}
				if len(activePref) > 0 {
					preferred = append(activePref, defaultPlannerPreferences...)
				}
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
	if opt, ok := buildRoleOption(orchestratorPlannerOption, "Planner", cfg.Planner, activeModel, models); ok {
		out = append(out, opt)
	}
	if opt, ok := buildRoleOption(orchestratorExecutorOption, "Executor", cfg.Executor, activeModel, models); ok {
		out = append(out, opt)
	}
	return out
}
