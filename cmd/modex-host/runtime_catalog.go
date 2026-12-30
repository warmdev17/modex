package main

import (
	"strings"
)

// runtimeCatalogEntry holds static metadata for a built-in runtime so
// supervisor readiness, runtime adapters, push classification, and CLI picker
// all share one source of truth instead of duplicating provider switches.
type runtimeCatalogEntry struct {
	ID                       string
	Label                    string
	ThreadPrefix             string
	SubagentPrefix           string
	DiscoveryWarning         string
	DiscoveryUnavailableText string
	CLIIconUTF8              string
	CLIIconPlain             string
	CLIDescription           string
	SupportsArchivedList     bool
	SupportsGoals            bool
	AttachOrder              int
	Capabilities             []string
}

var builtinRuntimeCatalog = []runtimeCatalogEntry{
	{
		ID:                   "codex",
		Label:                "Codex",
		CLIIconUTF8:          "◇",
		CLIIconPlain:         "[C]",
		CLIDescription:       "Codex terminal · shared native sessions",
		SupportsArchivedList: true,
		SupportsGoals:        true,
		AttachOrder:          10,
		Capabilities: []string{
			"session_lifecycle",
			"session_rename",
			"session_status",
			"plan_mode",
			"goals",
			"permission_profiles",
			"references",
			"takeover",
			"attachments",
			"steer",
			"steer_attachments",
			"context_usage",
			"live_token_usage",
			"turn_model_override",
			"custom_model_input",
			"archived_list",
			"subagents",
			"workspace_files",
		},
	},
	{
		ID:                       "antigravity",
		Label:                    "Antigravity",
		ThreadPrefix:             "agy:",
		SubagentPrefix:           "agy-sub:",
		DiscoveryWarning:         antigravityDiscoveryUnavailable,
		DiscoveryUnavailableText: cliDiscoveryUnavailable,
		CLIIconUTF8:              "✦",
		CLIIconPlain:             "[A]",
		CLIDescription:           "Antigravity terminal · saved conversations",
		SupportsArchivedList:     true,
		SupportsGoals:            true,
		AttachOrder:              20,
		Capabilities: []string{
			"session_lifecycle",
			"session_rename",
			"session_status",
			"session_options",
			"session_modes",
			"start_options",
			"goals",
			"attachments",
			"steer",
			"steer_attachments",
			"context_usage",
			"slash_commands",
			"queued_questions",
			"reply_as_plan",
			"archived_list",
			"subagents",
			"workspace_files",
		},
	},
	{
		ID:                       "opencode",
		Label:                    "OpenCode",
		ThreadPrefix:             "oc:",
		SubagentPrefix:           "oc-sub:",
		DiscoveryWarning:         opencodeDiscoveryUnavailable,
		DiscoveryUnavailableText: "OpenCode discovery unavailable.",
		CLIIconUTF8:              "▣",
		CLIIconPlain:             "[O]",
		CLIDescription:           "OpenCode terminal · managed local server",
		SupportsArchivedList:     true,
		SupportsGoals:            true,
		AttachOrder:              25,
		Capabilities: []string{
			"session_lifecycle",
			"session_rename",
			"session_status",
			"plan_mode",
			"session_modes",
			"goals",
			"permission_profiles",
			"slash_commands",
			"native_commands",
			"attachments",
			"steer",
			"steer_attachments",
			"context_usage",
			"live_token_usage",
			"turn_model_override",
			"requires_start_model",
			"provider_model_disambiguation",
			"archived_list",
			"subagents",
			"workspace_files",
		},
	},
	{
		ID:                       "claude",
		Label:                    "Claude Code",
		ThreadPrefix:             "cc:",
		SubagentPrefix:           "cc-sub:",
		DiscoveryWarning:         claudeDiscoveryUnavailable,
		DiscoveryUnavailableText: "Claude Code discovery unavailable.",
		CLIIconUTF8:              "✳",
		CLIIconPlain:             "[CC]",
		CLIDescription:           "Claude Code terminal · shared realtime sessions",
		SupportsArchivedList:     true,
		SupportsGoals:            true,
		AttachOrder:              28,
		Capabilities: []string{
			"session_lifecycle",
			"session_rename",
			"session_status",
			"plan_mode",
			"goals",
			"permission_profiles",
			"slash_commands",
			"native_commands",
			"attachments",
			"steer",
			"steer_attachments",
			"context_usage",
			"live_token_usage",
			"turn_model_override",
			"archived_list",
			"subagents",
			"workspace_files",
		},
	},
}

func runtimeCatalogEntryByID(id string) (runtimeCatalogEntry, bool) {
	for _, entry := range builtinRuntimeCatalog {
		if entry.ID == id {
			return entry, true
		}
	}
	return runtimeCatalogEntry{}, false
}

func runtimeCapabilitiesForID(id string) []string {
	if entry, ok := runtimeCatalogEntryByID(id); ok {
		return append([]string(nil), entry.Capabilities...)
	}
	return nil
}

// runtimeCatalogIDs returns the host runtime IDs advertised in the supervisor
// ready frame for the given backend mode.
func runtimeCatalogIDs(kind string) []string {
	if kind == "opencode" {
		return []string{"opencode"}
	}
	ids := make([]string, 0, len(builtinRuntimeCatalog))
	for _, entry := range builtinRuntimeCatalog {
		ids = append(ids, entry.ID)
	}
	return ids
}

// readyCapabilities returns the exact legacy supervisor ready capability list
// expected by older Android APKs and supervisor integration tests.
func readyCapabilities(kind string) []string {
	if kind == "codex" {
		return []string{
			"goals",
			"session_status",
			"plan_mode",
			"permission_profiles",
			"session_lifecycle",
			"session_rename",
			"projects",
			"project_deletion",
			"project_init",
			"references",
			"takeover",
			"agent_discovery",
			"agent_accounts",
			"orchestrator_config",
			"orchestrator_runs",
			"runtime_routing",
			"antigravity_session_options",
			"antigravity_session_modes",
			"antigravity_attachments",
			"antigravity_steer",
			"antigravity_steer_attachments",
			"antigravity_start_options",
			"antigravity_context_usage",
			"antigravity_commands",
			"workspace_files",
			"preview_tunnel",
		}
	}
	return []string{"projects_read", "projects", "project_deletion", "project_init", "session_status", "plan_mode", "permission_profiles", "native_commands"}
}

// readyCapabilitiesWithCheckpoints extends readyCapabilities with "checkpoints"
// for the unified multi-agent host when shadow Git checkpoints are initialized.
func readyCapabilitiesWithCheckpoints(kind string, checkpoints bool) []string {
	return readyCapabilitiesWithFeatures(kind, checkpoints, false)
}

// readyCapabilitiesWithFeatures extends readyCapabilities with optional host capabilities
// such as shadow Git checkpoints, the workspace Git panel, Event Hub, PTYs, worktrees, and workers.
func readyCapabilitiesWithFeatures(kind string, checkpoints, workspaceGit bool) []string {
	base := readyCapabilities(kind)
	out := make([]string, len(base), len(base)+6)
	copy(out, base)
	if kind == "codex" && checkpoints {
		out = append(out, "checkpoints")
	}
	if workspaceGit {
		out = append(out, "workspace_git")
	}
	out = append(out, "multi_client", "pty", "compact_history")
	if workspaceGit {
		out = append(out, "worktrees")
	}
	if kind == "codex" {
		out = append(out, "workers", "computer_use")
	}
	return out
}

func catalogIsSubagent(threadID string) bool {
	if threadID == "" {
		return false
	}
	for _, entry := range builtinRuntimeCatalog {
		if entry.SubagentPrefix != "" && strings.HasPrefix(threadID, entry.SubagentPrefix) {
			return true
		}
	}
	return false
}

func catalogInferAgent(threadID, fallback string) string {
	for _, entry := range builtinRuntimeCatalog {
		if entry.ThreadPrefix != "" && strings.HasPrefix(threadID, entry.ThreadPrefix) {
			return entry.ID
		}
		if entry.SubagentPrefix != "" && strings.HasPrefix(threadID, entry.SubagentPrefix) {
			return entry.ID
		}
	}
	if fallback != "" {
		return fallback
	}
	return "codex"
}

func catalogMatchesDiscoveryWarning(agentID, warning string) bool {
	if warning == "" {
		return false
	}
	if entry, ok := runtimeCatalogEntryByID(agentID); ok && entry.DiscoveryWarning != "" {
		return warning == entry.DiscoveryWarning
	}
	return strings.HasSuffix(warning, "_unavailable")
}

func catalogDiscoveryMessage(agentID string) string {
	if entry, ok := runtimeCatalogEntryByID(agentID); ok && entry.DiscoveryUnavailableText != "" {
		return entry.DiscoveryUnavailableText
	}
	if entry, ok := runtimeCatalogEntryByID(agentID); ok && entry.Label != "" {
		return entry.Label + " discovery unavailable."
	}
	return cliDiscoveryUnavailable
}

func catalogValidCLISessionID(agentID, id string) bool {
	entry, ok := runtimeCatalogEntryByID(agentID)
	if !ok {
		return false
	}
	if entry.ThreadPrefix == "" {
		return validTakeoverThread(id)
	}
	return strings.HasPrefix(id, entry.ThreadPrefix) && validCLIIdentity(id)
}

func catalogCLIAgentDefaults() []cliAgent {
	out := make([]cliAgent, 0, len(builtinRuntimeCatalog))
	for _, entry := range builtinRuntimeCatalog {
		if entry.AttachOrder <= 10 {
			out = append(out, cliAgent{ID: entry.ID, Label: entry.Label, Ready: true})
		} else {
			out = append(out, cliAgent{ID: entry.ID, Label: entry.Label, Checking: true})
		}
	}
	return out
}

func catalogCLIThreadAgent(id string) (cliAgent, bool) {
	for _, entry := range builtinRuntimeCatalog {
		if entry.ThreadPrefix != "" && strings.HasPrefix(id, entry.ThreadPrefix) {
			return cliAgent{ID: entry.ID, Label: entry.Label}, true
		}
	}
	return cliAgent{}, false
}

func catalogHasCapability(agentID, capability string) bool {
	entry, ok := runtimeCatalogEntryByID(agentID)
	if !ok {
		return false
	}
	for _, capName := range entry.Capabilities {
		if capName == capability {
			return true
		}
	}
	return false
}
