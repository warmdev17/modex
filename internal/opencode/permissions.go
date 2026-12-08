package opencode

import (
	"strings"
)

// permissionRule matches OpenCode v2's Permission.Rule schema used on
// POST /api/session and PATCH /api/session/{sessionID}.
type permissionRule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

// PermissionProfile matches the Modex session permission profile list schema.
type PermissionProfile struct {
	ID          string `json:"id"`
	Description string `json:"description,omitempty"`
	Allowed     bool   `json:"allowed"`
}

func builtinPermissionProfiles() []PermissionProfile {
	return []PermissionProfile{
		{
			ID:          ":default",
			Description: "Use OpenCode's agent and host default permission rules.",
			Allowed:     true,
		},
		{
			ID:          ":read-only",
			Description: "Read and search only; deny file edits, shell commands, and external directories.",
			Allowed:     true,
		},
		{
			ID:          ":workspace",
			Description: "Auto-approve workspace file edits; ask before shell commands and external directories.",
			Allowed:     true,
		},
		{
			ID:          ":danger-full-access",
			Description: "Allow all tool actions in this session without approval prompts.",
			Allowed:     true,
		},
	}
}

func startPermissionModeToProfile(mode string) (string, bool) {
	switch strings.TrimSpace(mode) {
	case "", "host-default":
		return ":default", true
	case "read-only":
		return ":read-only", true
	case "workspace-write":
		return ":workspace", true
	case "full-access":
		return ":danger-full-access", true
	default:
		return "", false
	}
}

func profileToRuleset(profile string) ([]permissionRule, bool) {
	switch strings.TrimSpace(profile) {
	case ":default":
		return []permissionRule{}, true
	case ":read-only":
		return []permissionRule{
			{Action: "edit", Resource: "*", Effect: "deny"},
			{Action: "shell", Resource: "*", Effect: "deny"},
			{Action: "external_directory", Resource: "*", Effect: "deny"},
		}, true
	case ":workspace":
		return []permissionRule{
			{Action: "edit", Resource: "*", Effect: "allow"},
			{Action: "shell", Resource: "*", Effect: "ask"},
			{Action: "external_directory", Resource: "*", Effect: "ask"},
		}, true
	case ":danger-full-access":
		return []permissionRule{
			{Action: "*", Resource: "*", Effect: "allow"},
		}, true
	default:
		return nil, false
	}
}

func inferPermissionProfile(rules []permissionRule) string {
	if len(rules) == 0 {
		return ":default"
	}
	var editEff, shellEff, wildEff string
	for _, r := range rules {
		if r.Resource != "*" {
			continue
		}
		switch r.Action {
		case "*":
			wildEff = r.Effect
			editEff = r.Effect
			shellEff = r.Effect
		case "edit":
			editEff = r.Effect
		case "shell":
			shellEff = r.Effect
		}
	}
	switch {
	case wildEff == "allow" && editEff == "allow" && shellEff == "allow":
		return ":danger-full-access"
	case editEff == "deny" && shellEff == "deny":
		return ":read-only"
	case editEff == "allow" && shellEff == "ask":
		return ":workspace"
	default:
		return ":default"
	}
}

func profileMetadata(profile string) (sandbox, approvalPolicy, reviewer string) {
	switch profile {
	case ":read-only":
		return "readOnly", "never", "user"
	case ":workspace":
		return "workspaceWrite", "on-request", "user"
	case ":danger-full-access":
		return "dangerFullAccess", "never", "user"
	default:
		return "workspaceWrite", "on-request", "user"
	}
}

func annotateSessionPermissions(out map[string]any, rules []permissionRule, always bool) {
	if !always && len(rules) == 0 {
		return
	}
	profile := inferPermissionProfile(rules)
	sandbox, approval, reviewer := profileMetadata(profile)
	out["permission_profile"] = profile
	out["sandbox"] = sandbox
	out["approval_policy"] = approval
	out["approvals_reviewer"] = reviewer
}

func threadSettingsEvent(threadID string, s session, activeMode string) map[string]any {
	profile := inferPermissionProfile(s.Permissions)
	sandbox, approval, reviewer := profileMetadata(profile)
	settings := map[string]any{
		"approvalPolicy":          approval,
		"approvalsReviewer":       reviewer,
		"sandboxPolicy":           map[string]string{"type": sandbox},
		"activePermissionProfile": map[string]string{"id": profile},
	}
	if activeMode != "" {
		settings["collaborationMode"] = map[string]string{"mode": activeMode}
	}
	if m := modelChoiceID(s.Model.ProviderID, s.Model.ID); m != "" {
		settings["model"] = m
	}
	if v := reportedEffort(s.Model.Variant); v != "" {
		settings["effort"] = v
	}
	return map[string]any{
		"threadId":       threadID,
		"threadSettings": settings,
	}
}
