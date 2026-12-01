package opencode

import "strings"

func opencodeEffortDescription(id string) string {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "none":
		return "No extended reasoning"
	case "minimal":
		return "Minimal reasoning for fastest responses"
	case "low":
		return "Fast responses with light reasoning"
	case "medium":
		return "Balanced speed and reasoning depth"
	case "high":
		return "Deeper reasoning for complex tasks"
	case "xhigh":
		return "Extra-high reasoning depth"
	case "max", "ultra":
		return "Maximum reasoning depth"
	default:
		return ""
	}
}

// projectModels maps OpenCode provider/model pairs (and any advertised variants)
// to the Modex picker shape.
func projectModels(models []modelRef) []map[string]any {
	data := make([]map[string]any, 0, len(models))
	seen := map[string]bool{}
	for _, model := range models {
		if model.ProviderID == "" || model.ModelID == "" {
			continue
		}
		id := modelChoiceID(model.ProviderID, model.ModelID)
		if seen[id] {
			continue
		}
		seen[id] = true
		efforts := make([]any, 0, len(model.Variants))
		hasVariant := make(map[string]bool, len(model.Variants))
		for _, v := range model.Variants {
			if v == "" || hasVariant[v] {
				continue
			}
			hasVariant[v] = true
			efforts = append(efforts, map[string]any{
				"reasoningEffort": v,
				"description":     opencodeEffortDescription(v),
			})
		}
		defaultEffort := ""
		if len(efforts) > 0 {
			for _, preferred := range []string{"medium", "high", "low", "none", "minimal", "xhigh", "max"} {
				if hasVariant[preferred] {
					defaultEffort = preferred
					break
				}
			}
			if defaultEffort == "" {
				defaultEffort = efforts[0].(map[string]any)["reasoningEffort"].(string)
			}
		}
		data = append(data, map[string]any{
			"id":                        id,
			"model":                     id,
			"displayName":               model.ModelID,
			"defaultReasoningEffort":    defaultEffort,
			"supportedReasoningEfforts": efforts,
		})
	}
	return data
}

func modelChoiceID(provider, model string) string {
	if provider == "" || model == "" {
		return model
	}
	return provider + "/" + model
}

func projectModelList(models []modelRef) map[string]any {
	return map[string]any{"data": projectModels(models), "next_cursor": nil}
}
