package tui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/theme"
)

func (m *Model) activeOverlayOptions() []PickerOption {
	switch m.overlay {
	case OverlayPalette:
		actions := filterPaletteActions(builtInPaletteActionsWithKeybinds(m.activeKeybinds()), m.ovFilter)
		opts := make([]PickerOption, 0, len(actions))
		for _, a := range actions {
			opts = append(opts, PickerOption{ID: a.ID, Title: a.Title, Subtitle: a.Description, Badge: a.Shortcut})
		}
		return opts
	case OverlayAgentPicker:
		if m.isActiveOverlayLoading() {
			return nil
		}
		var opts []PickerOption
		for _, ag := range m.agents {
			badge := "ready"
			sub := ag.AuthSummary
			if !ag.Ready {
				badge = "unavailable"
				sub = ag.Reason
			}
			if ag.ID != "" && strings.EqualFold(ag.ID, m.sharedCfg.DefaultAgent) {
				badge += " · default"
			}
			opts = append(opts, PickerOption{ID: ag.ID, Title: ag.Label, Subtitle: sub, Badge: badge, Disabled: !ag.Ready})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlaySessionPicker:
		now := time.Now()
		var opts []PickerOption
		if len(m.orchRuns) > 0 {
			for _, r := range m.orchRuns {
				badge := "orch · " + formatOrchStatusLabelTUI(r.Status)
				if rel := formatRelativeTime(r.UpdatedAt, now); rel != "" {
					badge += " · " + rel
				}
				opts = append(opts, PickerOption{
					ID:          "__orch__:" + r.ID,
					Title:       firstNonEmpty(r.Title, r.Goal, r.ID),
					Subtitle:    "",
					Badge:       badge,
					PayloadText: "orch\x00" + r.Workspace,
				})
			}
		}
		for _, s := range m.visibleSessions() {
			title := s.Title
			badge := s.Agent
			if m.isPinnedThread(s.ID) {
				title = "★ " + title
				badge = "pinned · " + badge
			}
			if rel := formatRelativeTime(s.UpdatedAt, now); rel != "" {
				badge += " · " + rel
			}
			opts = append(opts, PickerOption{
				ID:          s.ID,
				Title:       title,
				Subtitle:    "",
				Badge:       badge,
				PayloadText: s.Agent + "\x00" + s.Workspace,
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayModelPicker:
		if m.isActiveOverlayLoading() {
			return nil
		}
		userDef := m.userDefaultChoiceFor(m.agentID)
		var opts []PickerOption
		for _, md := range m.models {
			badge := ""
			isActive := md.ID == m.modelID
			isUserDef := userDef.Model != "" && md.ID == userDef.Model
			switch {
			case isActive && isUserDef:
				badge = "active · default"
			case isUserDef:
				badge = "your default"
			case isActive:
				badge = "active"
			case md.IsDefault && userDef.Model == "":
				badge = "default"
			}
			sub := ""
			if isOrchestratorModel(md.ID, md.DisplayName) && m.threadID != "" && m.findAgent(m.agentID).HasCapability("session_options") {
				sub = "Configure Planner & Executor next"
			}
			opts = append(opts, PickerOption{ID: md.ID, Title: md.DisplayName, Subtitle: sub, Badge: badge})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayModePicker:
		modes := m.effectiveModeOptions()
		opts := make([]PickerOption, 0, len(modes))
		for _, mo := range modes {
			badge := ""
			if strings.EqualFold(mo.ID, m.mode) {
				badge = "active"
			}
			opts = append(opts, PickerOption{
				ID:       mo.ID,
				Title:    firstNonEmpty(mo.Label, formatEffortLabel(mo.ID), mo.ID),
				Subtitle: mo.Description,
				Badge:    badge,
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayEffortPicker:
		userDef := m.userDefaultChoiceFor(m.agentID)
		effs := m.effectiveEffortOptions()
		opts := make([]PickerOption, 0, len(effs))
		for _, ef := range effs {
			badge := ""
			isActive := strings.EqualFold(ef.Value, m.effort)
			isUserDef := userDef.Model != "" && userDef.Model == m.modelID && strings.EqualFold(ef.Value, userDef.Effort)
			switch {
			case isActive && isUserDef:
				badge = "active · default"
			case isUserDef:
				badge = "your default"
			case isActive:
				badge = "active"
			}
			opts = append(opts, PickerOption{
				ID:       ef.Value,
				Title:    firstNonEmpty(ef.Label, formatEffortLabel(ef.Value), ef.Value),
				Subtitle: ef.Description,
				Badge:    badge,
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayPlannerPicker, OverlayExecutorPicker:
		opt := m.plannerOption
		if m.overlay == OverlayExecutorPicker {
			opt = m.executorOption
		}
		if opt == nil {
			return nil
		}
		opts := make([]PickerOption, 0, len(opt.Options))
		for _, ch := range opt.Options {
			badge := ""
			if ch.Value == opt.CurrentValue {
				badge = "active"
			}
			sub := firstNonEmpty(ch.Group, formatEffortLabel(ch.Description))
			if ch.Group != "" && ch.Description != "" {
				sub = ch.Group + " · " + formatEffortLabel(ch.Description)
			}
			opts = append(opts, PickerOption{
				ID:       ch.Value,
				Title:    firstNonEmpty(ch.Label, ch.Value),
				Subtitle: sub,
				Badge:    badge,
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayPermissionsPicker:
		if m.isActiveOverlayLoading() {
			return nil
		}
		if m.threadID == "" {
			cur := firstNonEmpty(m.permissionMode, "host-default")
			presets := []struct{ id, title, desc string }{
				{"host-default", "Host default", "Use host configured sandbox and approvals"},
				{"read-only", "Read-only", "Inspect files and answer without edits or commands"},
				{"workspace-write", "Workspace write", "Edit files in workspace; ask on sensitive actions"},
				{"full-access", "Full access", "Unrestricted commands and workspace writes"},
			}
			var opts []PickerOption
			for _, pr := range presets {
				badge := ""
				if cur == pr.id {
					badge = "active"
				}
				opts = append(opts, PickerOption{ID: pr.id, Title: pr.title, Subtitle: pr.desc, Badge: badge})
			}
			return filterPickerOptions(opts, m.ovFilter)
		}
		var opts []PickerOption
		for _, pr := range m.permissionProfiles {
			badge := ""
			if pr.ID == m.permissionProfile {
				badge = "active"
			} else if !pr.Allowed {
				badge = "locked"
			}
			opts = append(opts, PickerOption{
				ID:       pr.ID,
				Title:    firstNonEmpty(pr.Label, permissionProfileLabel(pr.ID), pr.ID),
				Subtitle: pr.Description,
				Badge:    badge,
				Disabled: !pr.Allowed,
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayAccountsPicker:
		if m.isActiveOverlayLoading() {
			return nil
		}
		var opts []PickerOption
		if m.activeLogin != nil && m.activeLogin.Mode == "device_code" && m.activeLogin.LoginID != "" {
			opts = append(opts, PickerOption{
				ID:       "login-cancel:" + m.activeLogin.LoginID,
				Title:    "Cancel active login · " + firstNonEmpty(m.activeLogin.UserCode, m.activeLogin.AccountID),
				Subtitle: m.activeLogin.VerificationURL,
				Badge:    "cancel",
			})
		}
		opts = append(opts, PickerOption{
			ID:       "accounts-refresh",
			Title:    "Refresh host accounts",
			Subtitle: "/accounts switch|create|delete|login <agent> <id>",
			Badge:    "refresh",
		})
		for _, sum := range m.accounts {
			if len(sum.Accounts) == 0 {
				badge := "unavailable"
				if sum.Ready {
					badge = "ready"
				}
				opts = append(opts, PickerOption{
					ID:       "info:" + sum.Agent,
					Title:    firstNonEmpty(sum.Label, sum.Agent),
					Subtitle: firstNonEmpty(sum.AuthSummary, sum.Reason, sum.Note),
					Badge:    badge,
					Disabled: true,
				})
				continue
			}
			for _, acc := range sum.Accounts {
				switchable := !acc.Active && !strings.HasPrefix(acc.ID, "env:") && sum.Agent != "antigravity"
				switch {
				case switchable:
					opts = append(opts, PickerOption{
						ID:       "switch:" + sum.Agent + "\x00" + acc.ID + "\x00" + acc.Integration,
						Title:    firstNonEmpty(sum.Label, sum.Agent) + " · " + acc.Label,
						Subtitle: firstNonEmpty(acc.AuthSummary, "Inactive profile — Enter to switch"),
						Badge:    "switch",
					})
					if sum.Agent == "codex" || sum.Agent == "claude" || sum.Agent == "opencode" {
						opts = append(opts, PickerOption{
							ID:       "login:" + sum.Agent + "\x00" + acc.ID,
							Title:    firstNonEmpty(sum.Label, sum.Agent) + " · " + acc.Label + " (Sign in)",
							Subtitle: firstNonEmpty(acc.AuthSummary, sum.Note, "Start host/device sign-in before switching"),
							Badge:    "sign-in",
						})
					}
				case sum.Agent != "antigravity":
					badge := "sign-in"
					if acc.Active {
						badge = "active · sign-in"
					}
					opts = append(opts, PickerOption{
						ID:       "login:" + sum.Agent + "\x00" + acc.ID,
						Title:    firstNonEmpty(sum.Label, sum.Agent) + " · " + acc.Label,
						Subtitle: firstNonEmpty(acc.AuthSummary, sum.Note, "Start host/device sign-in"),
						Badge:    badge,
					})
				default:
					opts = append(opts, PickerOption{
						ID:       "info:" + sum.Agent + ":" + acc.ID,
						Title:    firstNonEmpty(sum.Label, sum.Agent) + " · " + acc.Label,
						Subtitle: firstNonEmpty(acc.AuthSummary, sum.Note),
						Badge:    "host auth",
						Disabled: true,
					})
				}
			}
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayStashPicker:
		if m.isActiveOverlayLoading() {
			return nil
		}
		opts := []PickerOption{{
			ID:       "stash-save",
			Title:    "Save working changes (git stash -u)",
			Subtitle: m.displayWorkspace(),
			Badge:    "save",
		}}
		for _, st := range m.stashes {
			opts = append(opts, PickerOption{
				ID:       "stash-pop:" + st.Ref,
				Title:    firstNonEmpty(st.Message, st.Ref),
				Subtitle: st.Ref + " · Enter to pop",
				Badge:    "pop",
			})
			opts = append(opts, PickerOption{
				ID:       "stash-apply:" + st.Ref,
				Title:    "Apply " + st.Ref + " (keep stash)",
				Subtitle: st.Message,
				Badge:    "apply",
			})
			opts = append(opts, PickerOption{
				ID:       "stash-drop:" + st.Ref,
				Title:    "Drop " + st.Ref,
				Subtitle: st.Message,
				Badge:    "drop",
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayOrchOverview:
		if m.isActiveOverlayLoading() {
			return nil
		}
		opts := []PickerOption{{
			ID:       "orch-refresh",
			Title:    "Refresh Orchestrator roles & runs",
			Subtitle: "/orch start <goal> · /orch role <role> <agent> [model]",
			Badge:    "refresh",
		}}
		for _, r := range m.orchRuns {
			title := firstNonEmpty(r.Title, r.Goal, r.ID)
			opts = append(opts, PickerOption{
				ID:       "orch-open:" + r.ID,
				Title:    "Open run: " + title,
				Subtitle: r.Goal,
				Badge:    formatOrchStatusLabelTUI(r.Status),
			})
			if strings.HasPrefix(r.Status, "awaiting_") {
				opts = append(opts, PickerOption{
					ID:       "orch-approve:" + r.ID,
					Title:    "Approve: " + title,
					Subtitle: r.Goal,
					Badge:    "approve",
				})
				opts = append(opts, PickerOption{
					ID:       "orch-reject:" + r.ID,
					Title:    "Reject: " + title,
					Subtitle: r.Goal,
					Badge:    "reject",
				})
			} else if r.Status == "failed" || r.Status == "cancelled" {
				opts = append(opts, PickerOption{
					ID:       "orch-retry:" + r.ID,
					Title:    "Retry: " + title,
					Subtitle: firstNonEmpty(r.Error, r.Goal),
					Badge:    "retry",
				})
			} else if r.Status == "pending" || r.Status == "running" || r.Status == "waiting_decision" {
				opts = append(opts, PickerOption{
					ID:       "orch-cancel:" + r.ID,
					Title:    "Cancel: " + title,
					Subtitle: r.Goal,
					Badge:    "stop",
				})
			}
			if (r.Status == "completed" || r.Status == "failed" || r.Status == "cancelled") && r.WorktreePath != "" {
				opts = append(opts, PickerOption{
					ID:       "orch-cleanup:" + r.ID,
					Title:    "Cleanup worktree: " + firstNonEmpty(r.WorktreeBranch, r.WorktreePath),
					Subtitle: title,
					Badge:    "cleanup",
				})
			}
			if orchRunIsTerminal(r.Status) {
				opts = append(opts, PickerOption{
					ID:       "orch-delete:" + r.ID,
					Title:    "Delete run: " + title,
					Subtitle: r.Goal,
					Badge:    "delete",
				})
			}
		}
		if m.orchConfig != nil {
			for _, rr := range m.orchConfig.Roles {
				modeBadge := "pinned"
				if rr.IsDefault {
					modeBadge = "auto"
				}
				opts = append(opts, PickerOption{
					ID:       "orch-role-info:" + rr.Role,
					Title:    rr.Role + " -> " + firstNonEmpty(rr.AgentLabel, rr.Agent, "unassigned"),
					Subtitle: firstNonEmpty(rr.Model, rr.AccountLabel, rr.Reason, "Run /orch role "+rr.Role+" <agent>"),
					Badge:    modeBadge,
				})
			}
		}
		opts = append(opts, PickerOption{
			ID:       "orch-auto",
			Title:    "Reset all Orchestrator roles to Auto defaults",
			Subtitle: "Uses smart cross-provider routing",
			Badge:    "auto",
		})
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayCheckpoints:
		return m.checkpointPickerOptions()
	case OverlayPromptJump:
		return m.promptJumpOptions()
	case OverlayHostPicker:
		return filterPickerOptions(m.hostPickerOptions(), m.ovFilter)
	case OverlayCloud:
		return m.cloudOverlayOptions()
	case OverlayWorkspacePicker:
		return m.workspacePickerOptions()
	case OverlaySnippetPicker:
		return m.snippetPickerOptions()
	case OverlayFilePicker:
		return m.filePickerOptions()
	case OverlaySubagents:
		return m.subagentOverlayOptions()
	case OverlayBookmarks:
		return m.bookmarkOverlayOptions()
	case OverlayConfirmAction:
		if m.confirmAction == nil {
			return nil
		}
		return []PickerOption{
			{
				ID:       "confirm-yes",
				Title:    "Confirm: " + firstNonEmpty(m.confirmAction.Title, "Proceed"),
				Subtitle: m.confirmAction.Subtitle,
				Badge:    "confirm",
			},
			{
				ID:       "confirm-no",
				Title:    "Cancel",
				Subtitle: "Leave current state unchanged",
				Badge:    "esc",
			},
		}
	case OverlayTheme:
		sysBadge := ""
		if m.sharedCfg.ThemeMode == "system" {
			sysBadge = "active"
		}
		opts := []PickerOption{
			{
				ID:       "mode:system",
				Title:    "Follow System Theme",
				Subtitle: "Auto-switch between Dark (" + m.sharedCfg.DarkTheme + ") and Light (" + m.sharedCfg.LightTheme + ")",
				Badge:    sysBadge,
			},
		}
		for _, spec := range theme.DarkThemes() {
			badge := "dark"
			if m.sharedCfg.DarkTheme == spec.ID {
				if m.sharedCfg.ThemeMode == "dark" {
					badge = "active · dark"
				} else if m.sharedCfg.ThemeMode == "system" {
					badge = "dark default"
				}
			}
			opts = append(opts, PickerOption{
				ID:           "theme:" + spec.ID,
				Title:        spec.NameEn,
				Subtitle:     spec.SubtitleEn,
				Badge:        badge,
				SwatchColors: []string{spec.Palette.Base, spec.Palette.Surface, spec.Palette.Accent, spec.Palette.PlanAccent, spec.Palette.Success},
			})
		}
		for _, spec := range theme.LightThemes() {
			badge := "light"
			if m.sharedCfg.LightTheme == spec.ID {
				if m.sharedCfg.ThemeMode == "light" {
					badge = "active · light"
				} else if m.sharedCfg.ThemeMode == "system" {
					badge = "light default"
				}
			}
			opts = append(opts, PickerOption{
				ID:           "theme:" + spec.ID,
				Title:        spec.NameEn,
				Subtitle:     spec.SubtitleEn,
				Badge:        badge,
				SwatchColors: []string{spec.Palette.Base, spec.Palette.Surface, spec.Palette.Accent, spec.Palette.PlanAccent, spec.Palette.Success},
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayAccent:
		var opts []PickerOption
		curAccent := firstNonEmpty(m.sharedCfg.Accent, "theme")
		for _, preset := range theme.Accents() {
			res := theme.Resolve(m.sharedCfg.ThemeMode, m.sharedCfg.DarkTheme, m.sharedCfg.LightTheme, preset.ID, m.systemDark)
			badge := ""
			if strings.EqualFold(curAccent, preset.ID) {
				badge = "active"
			}
			sub := "Accent " + res.Palette.Accent + " · Plan " + res.Palette.PlanAccent
			if preset.ID == "theme" {
				sub = "Use active theme default accent (" + res.Palette.Accent + ")"
			}
			opts = append(opts, PickerOption{
				ID:           "accent:" + preset.ID,
				Title:        preset.NameEn,
				Subtitle:     sub,
				Badge:        badge,
				SwatchColors: []string{res.Palette.Accent, res.Palette.PlanAccent},
			})
		}
		return filterPickerOptions(opts, m.ovFilter)
	case OverlayKeys:
		kb := m.activeKeybinds()
		var opts []PickerOption
		for _, a := range tuiKeyActions {
			badge := keyDisplayLabel(a.Get(kb))
			if m.keyCaptureAction == a.ID {
				badge = "press key…"
			}
			opts = append(opts, PickerOption{
				ID:       "keybind:" + a.ID,
				Title:    a.Title,
				Subtitle: a.Description + " (default: " + a.Default + ")",
				Badge:    badge,
			})
		}
		opts = append(opts, PickerOption{
			ID:       "keys:reset",
			Title:    "Reset all keybindings to defaults",
			Subtitle: "Restore ctrl+p, ctrl+b, ctrl+d, ctrl+o, ctrl+y, ctrl+v, shift+tab, alt+enter",
			Badge:    "reset",
		})
		return filterPickerOptions(opts, m.ovFilter)
	case OverlaySettings:
		onOff := func(v bool) string {
			if v {
				return "ON"
			}
			return "OFF"
		}
		subRecent := "Display up to 3 recent workspace chats below the Home composer"
		if m.settingsStatus != "" {
			subRecent = m.settingsStatus
		}
		sidePos := "LEFT"
		if m.isSidebarRight() {
			sidePos = "RIGHT"
		}
		sideDef := strings.ToUpper(firstNonEmpty(m.cfg.SidebarDefault, "auto"))
		detailLbl := strings.ToUpper(string(m.detail))
		pal := m.p()
		opts := []PickerOption{
			{
				ID:       "toggle_home_recent",
				Title:    "Show recent sessions on Home",
				Subtitle: subRecent,
				Badge:    onOff(m.cfg.ShowHomeRecent),
			},
			{
				ID:           "open_theme",
				Title:        "UI Theme",
				Subtitle:     "Browse all 19 Dark & Light palettes with live preview (/theme)",
				Badge:        pal.ThemeName,
				SwatchColors: []string{string(pal.Base), string(pal.Accent), string(pal.PlanAccent)},
			},
			{
				ID:           "open_accent",
				Title:        "Global Accent Color",
				Subtitle:     "Choose accent preset with Plan collision safety (/accent)",
				Badge:        firstNonEmpty(m.sharedCfg.Accent, "theme"),
				SwatchColors: []string{string(pal.Accent), string(pal.PlanAccent)},
			},
			{
				ID:       "cycle_theme_mode",
				Title:    "Theme Mode",
				Subtitle: "Cycle Dark, Light, or Follow System",
				Badge:    strings.ToUpper(firstNonEmpty(m.sharedCfg.ThemeMode, "dark")),
			},
			{
				ID:       "cycle_detail_mode",
				Title:    "Default Detail Mode",
				Subtitle: "Synced Vibe (clean chat) vs Tech (tool traces) saved in config.json",
				Badge:    detailLbl,
			},
			{
				ID:       "toggle_transparent_prompt",
				Title:    "Transparent glass UI",
				Subtitle: "Omit background fills on prompt, bubbles, menus, modals & code",
				Badge:    onOff(m.cfg.TransparentPrompt),
			},
			{
				ID:       "toggle_sidebar_position",
				Title:    "Sidebar position",
				Subtitle: "Dock sessions/quota sidebar on Left or Right side",
				Badge:    sidePos,
			},
			{
				ID:       "cycle_sidebar_default",
				Title:    "Sidebar startup visibility",
				Subtitle: "Choose AUTO (Tech=open), OPEN, or HIDDEN on TUI launch",
				Badge:    sideDef,
			},
			{
				ID:       "cycle_sidebar_width",
				Title:    "Sidebar width",
				Subtitle: "Cycle sidebar column width (26 / 28 / 32 / 36 / 40 cols)",
				Badge:    fmt.Sprintf("%d cols", firstNonZero(m.cfg.SidebarWidth, 32)),
			},
			{
				ID:       "toggle_header_meta",
				Title:    "Show header model & mode badges",
				Subtitle: "Display runtime/model/detail badges in chat top header",
				Badge:    onOff(m.cfg.ShowHeaderMeta),
			},
			{
				ID:       "toggle_footer_hints",
				Title:    "Show footer & prompt shortcut hints",
				Subtitle: "Display keyboard shortcut hints beneath composer and footer",
				Badge:    onOff(m.cfg.ShowFooterHints),
			},
			{
				ID:       "toggle_workspace_path",
				Title:    "Show workspace path in footer",
				Subtitle: "Display repo path & git branch in Home/Chat/Orch footer",
				Badge:    onOff(m.cfg.ShowWorkspacePath),
			},
			{
				ID:       "toggle_sidebar_quota",
				Title:    "Show quota meters in sidebar",
				Subtitle: "Include context & provider 5h/7d rate bars in cockpit sidebar",
				Badge:    onOff(m.cfg.ShowQuotaInSidebar),
			},
			{
				ID:       "toggle_compact_messages",
				Title:    "Compact chat message spacing",
				Subtitle: "Remove extra vertical padding inside user message bubbles",
				Badge:    onOff(m.cfg.CompactMessages),
			},
			{
				ID:       "toggle_notif_in_app",
				Title:    "Notifications: In-app banner",
				Subtitle: "Show top-right glass toast for background turns & gates (config.json)",
				Badge:    onOff(m.sharedCfg.Notifications.InApp),
			},
			{
				ID:       "toggle_notif_os",
				Title:    "Notifications: OS desktop alerts",
				Subtitle: "Send native desktop alerts when background turns or gates need attention",
				Badge:    onOff(m.sharedCfg.Notifications.OS),
			},
			{
				ID:       "toggle_notif_completed",
				Title:    "Notifications: Turn completed",
				Subtitle: "Alert when a background conversation finishes a turn",
				Badge:    onOff(m.sharedCfg.Notifications.OnTurnCompleted),
			},
			{
				ID:       "toggle_notif_failed",
				Title:    "Notifications: Turn failed / error",
				Subtitle: "Alert when a background turn or command fails with an error",
				Badge:    onOff(m.sharedCfg.Notifications.OnTurnFailed),
			},
			{
				ID:       "toggle_notif_decision",
				Title:    "Notifications: Approvals & questions",
				Subtitle: "Alert immediately when a permission gate or user question waits",
				Badge:    onOff(m.sharedCfg.Notifications.OnDecisionRequired),
			},
			{
				ID:       "toggle_notif_sound",
				Title:    "Notifications: Alert sound",
				Subtitle: "Request a system chime when OS notifications fire",
				Badge:    onOff(m.sharedCfg.Notifications.Sound),
			},
			func() PickerOption {
				customPath := strings.TrimSpace(m.sharedCfg.Notifications.CustomSoundPath)
				if customPath == "" {
					return PickerOption{
						ID:       "reset_notif_custom_sound",
						Title:    "Notifications: Custom sound",
						Subtitle: "Using default system chime · set via /sound <path>",
						Badge:    "default",
					}
				}
				base := filepath.Base(customPath)
				badge := base
				if len(badge) > 18 {
					badge = truncateUTF8Bytes(badge, 17) + "…"
				}
				return PickerOption{
					ID:       "reset_notif_custom_sound",
					Title:    "Notifications: Custom sound",
					Subtitle: "Using " + base + " · select to reset to default (or use /sound <path>)",
					Badge:    badge,
				}
			}(),
			{
				ID:       "toggle_notif_unfocused",
				Title:    "Notifications: OS only when unfocused",
				Subtitle: "Suppress native OS popups while this cockpit window is focused",
				Badge:    onOff(m.sharedCfg.Notifications.WhenUnfocusedOnly),
			},
			{
				ID:       "toggle_notif_osc",
				Title:    "Notifications: Terminal OSC alerts",
				Subtitle: "Send SSH-safe OSC 777 / OSC 9 escapes when native OS alerts are unavailable",
				Badge:    onOff(m.cfg.OSCNotifications),
			},
			{
				ID:       "send_test_notification",
				Title:    "Notifications: Send test alert",
				Subtitle: "Fire a sample in-app toast and OS/OSC notification now",
				Badge:    "test",
			},
			{
				ID:       "open_keybindings",
				Title:    "Customize keybindings",
				Subtitle: "Inspect or rebind keyboard shortcuts (/keys)",
				Badge:    "/keys",
			},
			{
				ID:       "reset_all_settings",
				Title:    "Reset TUI & shared defaults",
				Subtitle: "Restore default Catppuccin Mocha palette, layout & shortcuts",
				Badge:    "reset",
			},
		}
		return filterPickerOptions(opts, m.ovFilter)
	}
	return nil
}

func (m *Model) executeOverlayChoice(chosen PickerOption) (tea.Model, tea.Cmd) {
	mode := m.overlay
	prevFilter := m.ovFilter
	prevSelected := m.ovSelected
	m.overlay = OverlayNone
	m.ovFilter = ""
	m.ovSelected = 0

	switch mode {
	case OverlayPalette:
		return m.executePaletteAction(chosen.ID)
	case OverlayAgentPicker:
		ag := m.findAgent(chosen.ID)
		m.homeAgentAutoPicked = false
		m.beginThreadLoading(ag.ID, "__new__", "New "+firstNonEmpty(ag.Label, ag.ID)+" session")
		return m, tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(ag, "", m.orchWorkspace(), true))
	case OverlaySessionPicker:
		if strings.HasPrefix(chosen.ID, "__orch__:") {
			return m, m.openOrchRun(strings.TrimPrefix(chosen.ID, "__orch__:"))
		}
		agID := chosen.Badge
		ws := m.orchWorkspace()
		if parts := strings.SplitN(chosen.PayloadText, "\x00", 2); len(parts) == 2 {
			agID = parts[0]
			ws = firstNonEmpty(parts[1], ws)
		} else if chosen.PayloadText != "" {
			ws = chosen.PayloadText
		}
		ag := m.findAgent(agID)
		m.beginThreadLoading(ag.ID, chosen.ID, chosen.Title)
		return m, tea.Batch(m.ensureSpinnerCmd(), m.openThreadCmd(ag, chosen.ID, ws, false))
	case OverlayModelPicker:
		if m.turnBlocksOptionChange() && m.findAgent(m.agentID).HasCapability("session_options") {
			return m, m.showNotice("Cannot change model while a turn is running — press Esc to stop first", true)
		}
		prev := m.modelID
		m.modelID = chosen.ID
		m.userSetModel = true
		m.syncEffortForSelectedModel()
		if m.threadID != "" && m.findAgent(m.agentID).HasCapability("session_options") {
			if isOrchestratorModel(chosen.ID, chosen.Title) {
				if chosen.ID == prev {
					if m.plannerOption != nil && len(m.plannerOption.Options) > 0 {
						m.overlay = OverlayPlannerPicker
						m.ovSelected = indexOfCurrentChoice(m.plannerOption)
						m.orchChainStep = 2
						return m, nil
					}
					if m.executorOption != nil && len(m.executorOption.Options) > 0 {
						m.overlay = OverlayExecutorPicker
						m.ovSelected = indexOfCurrentChoice(m.executorOption)
						m.orchChainStep = 0
						return m, nil
					}
				}
				m.orchChainStep = 1
				return m, m.setOptionCmd("model", prev, chosen.ID, chosen.Title)
			}
			m.orchChainStep = 0
			m.setToast("Model selected: " + chosen.Title)
			return m, m.setOptionCmd("model", prev, chosen.ID, chosen.Title)
		}
		m.orchChainStep = 0
		m.setToast("Model selected: " + chosen.Title)
		return m, nil
	case OverlayEffortPicker:
		prev := m.effort
		m.effort = chosen.ID
		m.userSetEffort = true
		m.setToast("Effort set to " + chosen.Title)
		if m.threadID != "" && m.findAgent(m.agentID).HasCapability("session_options") {
			return m, m.setOptionCmd("thought_level", prev, chosen.ID, chosen.Title)
		}
		return m, nil
	case OverlayPlannerPicker:
		wasChain := m.orchChainStep == 2
		m.orchChainStep = 0
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change planner while a turn is running — press Esc to stop first", true)
		}
		prev := ""
		if m.plannerOption != nil {
			prev = m.plannerOption.CurrentValue
		}
		changed := chosen.ID != prev || prev == ""
		if !changed {
			if wasChain && m.executorOption != nil && len(m.executorOption.Options) > 0 {
				m.overlay = OverlayExecutorPicker
				m.ovFilter = ""
				m.ovSelected = indexOfCurrentChoice(m.executorOption)
			}
			return m, nil
		}
		if m.plannerOption != nil {
			m.plannerOption.CurrentValue = chosen.ID
		}
		if wasChain && m.executorOption != nil && len(m.executorOption.Options) > 0 {
			m.orchChainStep = 3
			m.setToast("Updating planner…")
		}
		return m, m.setOptionCmd("orchestrator_planner", prev, chosen.ID, chosen.Title)
	case OverlayExecutorPicker:
		m.orchChainStep = 0
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change executor while a turn is running — press Esc to stop first", true)
		}
		prev := ""
		if m.executorOption != nil {
			prev = m.executorOption.CurrentValue
		}
		if chosen.ID == prev && prev != "" {
			return m, nil
		}
		if m.executorOption != nil {
			m.executorOption.CurrentValue = chosen.ID
		}
		return m, m.setOptionCmd("orchestrator_executor", prev, chosen.ID, chosen.Title)
	case OverlayPermissionsPicker:
		if m.threadID == "" {
			m.permissionMode = chosen.ID
			m.setToast("Start permission: " + chosen.Title)
			return m, nil
		}
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change permissions while a turn is running — press Esc to stop first", true)
		}
		return m, m.loadPermissionsCmd(chosen.ID)
	case OverlayModePicker:
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change mode while a turn is running — press Esc to stop first", true)
		}
		prevMode := m.mode
		m.mode = chosen.ID
		m.planMode = strings.EqualFold(chosen.ID, "plan")
		m.userSetMode = true
		if m.threadID == "" {
			return m, nil
		}
		return m, m.setModeCmd(prevMode, chosen.ID)
	case OverlayAccountsPicker:
		switch {
		case chosen.ID == "accounts-refresh":
			m.overlay = OverlayAccountsPicker
			return m, m.loadAccountsCmd(true)
		case strings.HasPrefix(chosen.ID, "login-cancel:"):
			loginID := strings.TrimPrefix(chosen.ID, "login-cancel:")
			return m, m.cancelAccountLoginCmd(loginID)
		case strings.HasPrefix(chosen.ID, "switch:"):
			parts := strings.SplitN(strings.TrimPrefix(chosen.ID, "switch:"), "\x00", 3)
			if len(parts) >= 2 {
				integ := ""
				if len(parts) == 3 {
					integ = parts[2]
				}
				return m, m.switchAccountCmd(parts[0], parts[1], integ)
			}
		case strings.HasPrefix(chosen.ID, "login:"):
			parts := strings.SplitN(strings.TrimPrefix(chosen.ID, "login:"), "\x00", 2)
			if len(parts) == 2 {
				return m, m.startAccountLoginCmd(parts[0], parts[1])
			}
		}
	case OverlayStashPicker:
		switch {
		case chosen.ID == "stash-save":
			return m, m.gitStashCmd("save", "", "", true, false)
		case strings.HasPrefix(chosen.ID, "stash-pop:"):
			ref := strings.TrimPrefix(chosen.ID, "stash-pop:")
			return m, m.gitStashCmd("pop", "", ref, false, false)
		case strings.HasPrefix(chosen.ID, "stash-apply:"):
			ref := strings.TrimPrefix(chosen.ID, "stash-apply:")
			return m, m.gitStashCmd("apply", "", ref, false, false)
		case strings.HasPrefix(chosen.ID, "stash-drop:"):
			ref := strings.TrimPrefix(chosen.ID, "stash-drop:")
			m.confirmAction = &PendingConfirmAction{
				Kind:     "stash_drop",
				Title:    "Drop " + ref + "?",
				Subtitle: "Permanently discard " + ref + " (" + chosen.Subtitle + ")",
				Target:   ref,
			}
			m.overlay = OverlayConfirmAction
			return m, nil
		}
	case OverlayOrchOverview:
		switch {
		case chosen.ID == "orch-refresh":
			m.overlay = OverlayOrchOverview
			return m, m.loadOrchOverviewCmd()
		case chosen.ID == "orch-auto":
			return m, m.setOrchAutoCmd()
		case strings.HasPrefix(chosen.ID, "orch-open:"):
			return m, m.openOrchRun(strings.TrimPrefix(chosen.ID, "orch-open:"))
		case strings.HasPrefix(chosen.ID, "orch-approve:"):
			return m, m.orchRunActionCmd("orchestrator/run/approve", strings.TrimPrefix(chosen.ID, "orch-approve:"), "approve")
		case strings.HasPrefix(chosen.ID, "orch-reject:"):
			return m, m.orchRunActionCmd("orchestrator/run/approve", strings.TrimPrefix(chosen.ID, "orch-reject:"), "reject")
		case strings.HasPrefix(chosen.ID, "orch-retry:"):
			return m, m.orchRunActionCmd("orchestrator/run/retry", strings.TrimPrefix(chosen.ID, "orch-retry:"), "")
		case strings.HasPrefix(chosen.ID, "orch-cancel:"):
			return m, m.orchRunActionCmd("orchestrator/run/cancel", strings.TrimPrefix(chosen.ID, "orch-cancel:"), "")
		case strings.HasPrefix(chosen.ID, "orch-cleanup:"):
			runID := strings.TrimPrefix(chosen.ID, "orch-cleanup:")
			m.confirmAction = &PendingConfirmAction{
				Kind:     "orch_cleanup",
				Title:    "Cleanup orchestrator worktree?",
				Subtitle: "Force-remove isolated worktree for " + runID + " (" + chosen.Subtitle + ")",
				Target:   runID,
			}
			m.overlay = OverlayConfirmAction
			return m, nil
		case strings.HasPrefix(chosen.ID, "orch-delete:"):
			runID := strings.TrimPrefix(chosen.ID, "orch-delete:")
			m.confirmAction = &PendingConfirmAction{
				Kind:     "orch_delete",
				Title:    "Delete orchestrator run?",
				Subtitle: "Permanently remove " + runID + " (and its isolated worktree if any); workspace files and source chat stay intact.",
				Target:   runID,
			}
			m.overlay = OverlayConfirmAction
			return m, nil
		case strings.HasPrefix(chosen.ID, "orch-role-info:"):
			role := strings.TrimPrefix(chosen.ID, "orch-role-info:")
			return m, m.showNotice("Run /orch role "+role+" <codex|claude|opencode|antigravity|auto> [model]", false)
		}
	case OverlayCheckpoints:
		switch {
		case chosen.ID == "cp-refresh":
			return m, m.openCheckpointsOverlay()
		case strings.HasPrefix(chosen.ID, "cp:"):
			cpID := strings.TrimPrefix(chosen.ID, "cp:")
			tid, ws := m.checkpointTarget()
			m.overlay = OverlayCheckpointPreview
			m.ovFilter = prevFilter
			m.ovSelected = prevSelected
			m.checkpointPreview = nil
			m.checkpointPreviewLoading = true
			m.checkpointPreviewTitle = chosen.Title
			m.checkpointGen++
			return m, m.previewCheckpointCmd(m.openGen, m.checkpointGen, tid, ws, cpID, chosen.Title)
		case strings.HasPrefix(chosen.ID, "cp-undo:"):
			cpID := strings.TrimPrefix(chosen.ID, "cp-undo:")
			tid, ws := m.checkpointTarget()
			m.overlay = OverlayCheckpointPreview
			m.ovFilter = prevFilter
			m.ovSelected = prevSelected
			m.checkpointPreview = nil
			m.checkpointPreviewLoading = true
			m.checkpointPreviewTitle = chosen.Title
			m.checkpointGen++
			return m, m.previewCheckpointCmd(m.openGen, m.checkpointGen, tid, ws, cpID, chosen.Title)
		}
	case OverlaySubagents:
		m.overlay = OverlaySubagents
		m.ovFilter = prevFilter
		m.ovSelected = prevSelected
		switch {
		case chosen.ID == "__subagent_toggle_all__":
			m.subagentShowAll = !m.subagentShowAll
			nextItems := m.activeOverlayOptions()
			if m.ovSelected >= len(nextItems) {
				m.ovSelected = max(0, len(nextItems)-1)
			}
		case chosen.ID == "__subagent_show_done__":
			m.subagentFilter = SubagentFilterDone
			m.subagentShowAll = false
			m.ovFilter = ""
			m.ovSelected = 0
		case strings.HasPrefix(chosen.ID, "sub:"):
			id := strings.TrimPrefix(chosen.ID, "sub:")
			for _, it := range m.subagents {
				if it.ID == id {
					m.setToast(fmt.Sprintf("%s · %s", it.Label, subagentStatusLabel(it.Status)))
					break
				}
			}
		}
		return m, nil
	case OverlayBookmarks:
		if strings.HasPrefix(chosen.ID, "bm:") {
			parts := strings.SplitN(chosen.PayloadText, "\x00", 2)
			if len(parts) == 2 {
				return m, m.jumpToThreadMessage(parts[0], parts[1])
			}
		}
		return m, nil
	case OverlayFilePicker:
		switch {
		case chosen.ID == "file-retry":
			return m, m.openFilePickerOverlay(m.ovFilter)
		case strings.HasPrefix(chosen.ID, "filelink:"):
			idx, err := strconv.Atoi(strings.TrimPrefix(chosen.ID, "filelink:"))
			links := m.recentReplyFileLinks()
			if err != nil || idx < 0 || idx >= len(links) {
				return m, nil
			}
			fl := links[idx]
			ws := m.resolveFileLinkWorkspace(fl)
			if ws == "" {
				return m, m.showNotice("Open a workspace first to view files", true)
			}
			m.ovFilter = prevFilter
			m.ovSelected = prevSelected
			return m, m.startFileViewerAtLine(ws, fl.Path, fl.LineStart, fl.LineEnd, true)
		case strings.HasPrefix(chosen.ID, "file:"):
			rel := strings.TrimPrefix(chosen.ID, "file:")
			ws := m.activeFileWorkspace()
			if ws == "" {
				return m, m.showNotice("Open a workspace first to view files", true)
			}
			m.ovFilter = prevFilter
			m.ovSelected = prevSelected
			return m, m.startFileViewer(ws, rel, true)
		}
	case OverlayPromptJump:
		switch {
		case chosen.ID == "jump-live":
			m.exitPromptJump()
			m.setToast("Returned to live transcript")
			return m, nil
		case strings.HasPrefix(chosen.ID, "prompt:"):
			var idx int
			if _, err := fmt.Sscanf(strings.TrimPrefix(chosen.ID, "prompt:"), "%d", &idx); err == nil {
				if m.jumpToPromptMessage(idx) {
					m.setToast("Jumped to prompt (" + chosen.Badge + ")")
				}
			}
			return m, nil
		case strings.HasPrefix(chosen.ID, "anchor:"):
			if m.jumpingPrompt {
				m.setToast("Already jumping to earlier prompt…")
				return m, nil
			}
			cursor := strings.TrimPrefix(chosen.ID, "anchor:")
			m.jumpingPrompt = true
			return m, m.jumpPromptAnchorCmd(m.openGen, m.threadID, m.workspace, cursor, chosen.PayloadText)
		}
	case OverlayConfirmAction:
		act := m.confirmAction
		m.confirmAction = nil
		if chosen.ID != "confirm-yes" || act == nil {
			m.setToast("Cancelled")
			return m, nil
		}
		switch act.Kind {
		case "takeover":
			m.lastBlockedThreadID = ""
			m.lastBlockedAgent = ""
			m.lastBlockedWorkspace = ""
			ag := m.findAgent(act.Agent)
			m.beginThreadLoading(ag.ID, act.ThreadID, "Taking over session")
			return m, tea.Batch(m.ensureSpinnerCmd(), m.takeoverThreadCmd(ag, act.ThreadID, act.Workspace))
		case "stash_drop":
			return m, m.gitStashCmd("drop", "", act.Target, false, true)
		case "host_update_apply":
			return m, m.applyHostUpdateCmd(act.Target)
		case "account_delete":
			return m, m.deleteAccountCmd(act.Agent, act.Target)
		case "orch_cleanup":
			return m, m.orchRunActionCmd("orchestrator/run/cleanup", act.Target, "")
		case "orch_delete":
			return m, m.orchRunDeleteCmd(act.Target)
		case "orch_cancel":
			return m, m.orchRunActionCmd("orchestrator/run/cancel", act.Target, "")
		case "checkpoint_restore":
			m.checkpointRestoring = true
			m.checkpointRestoreGen++
			return m, m.restoreCheckpointCmd(m.openGen, m.checkpointRestoreGen, act.ThreadID, act.Workspace, act.Target)
		case "session_delete":
			return m, m.deleteSessionCmd(act.ThreadID, act.Workspace)
		case "host_delete":
			return m, m.deleteHost(act.Target)
		case "snippet_delete":
			deleted, err := m.removeSnippetByName(act.Target)
			if err != nil {
				return m, m.showNotice(err.Error(), true)
			}
			if !deleted {
				m.setToast("Snippet /" + act.Target + " was already removed")
			} else {
				m.setToast("Deleted snippet /" + act.Target)
			}
			return m, nil
		}
	case OverlayHostPicker:
		if chosen.ID == "__host_cloud__" {
			return m, m.openCloudOverlay()
		}
		if chosen.ID == "__host_add__" {
			m.openHostFormNew()
			return m, nil
		}
		return m, m.switchHost(chosen.ID)
	case OverlayCloud:
		return m, m.handleCloudOverlaySelection(chosen)
	case OverlayWorkspacePicker:
		return m, m.applyWorkspaceChange(chosen.ID)
	case OverlaySnippetPicker:
		if chosen.ID == snippetAddChoiceID {
			m.openSnippetFormNew("")
			return m, nil
		}
		slug := strings.TrimPrefix(chosen.ID, "snip:")
		m.reloadSnippets()
		if snip, ok := m.findSnippetByName(slug); ok {
			m.insertSnippetIntoComposer(snip, "")
			return m, nil
		}
		return m, m.showNotice("Snippet not found: "+slug, true)
	case OverlayTheme:
		m.themePreviewPrev = nil
		if chosen.ID == "mode:system" {
			m.sharedCfg.ThemeMode = "system"
			m.refreshPalette()
			return m, m.saveSharedAndToast("Theme mode: system (" + m.p().ThemeName + ")")
		}
		if id := strings.TrimPrefix(chosen.ID, "theme:"); id != chosen.ID {
			if spec, ok := theme.ByID(id); ok {
				if spec.Palette.IsDark {
					m.sharedCfg.DarkTheme = spec.ID
					m.sharedCfg.ThemeMode = "dark"
				} else {
					m.sharedCfg.LightTheme = spec.ID
					m.sharedCfg.ThemeMode = "light"
				}
				m.refreshPalette()
				return m, m.saveSharedAndToast("Theme: " + spec.NameEn)
			}
		}
	case OverlayAccent:
		m.themePreviewPrev = nil
		if id := strings.TrimPrefix(chosen.ID, "accent:"); id != chosen.ID {
			if preset, ok := theme.AccentByID(id); ok {
				m.sharedCfg.Accent = preset.ID
				m.refreshPalette()
				return m, m.saveSharedAndToast("Accent: " + preset.NameEn)
			}
		}
	case OverlayKeys:
		m.overlay = OverlayKeys
		m.ovFilter = prevFilter
		m.ovSelected = prevSelected
		if chosen.ID == "keys:reset" {
			m.keyCaptureAction = ""
			m.cfg.Keybindings = clientconfig.DefaultTUIKeybindings()
			return m, m.saveTUIConfigAndToast("All keybindings reset to defaults")
		}
		if actID := strings.TrimPrefix(chosen.ID, "keybind:"); actID != chosen.ID {
			m.keyCaptureAction = actID
			return m, nil
		}
	case OverlaySettings:
		var cmd tea.Cmd
		switch chosen.ID {
		case "toggle_home_recent":
			cmd = m.setHomeRecentConfig(!m.cfg.ShowHomeRecent)
		case "open_theme":
			return m.openThemePicker(), nil
		case "open_accent":
			return m.openAccentPicker(), nil
		case "cycle_theme_mode":
			switch m.sharedCfg.ThemeMode {
			case "dark":
				m.sharedCfg.ThemeMode = "light"
			case "light":
				m.sharedCfg.ThemeMode = "system"
			default:
				m.sharedCfg.ThemeMode = "dark"
			}
			m.refreshPalette()
			cmd = m.saveSharedAndToast("Theme mode: " + m.sharedCfg.ThemeMode + " (" + m.p().ThemeName + ")")
		case "cycle_detail_mode":
			if m.detail == DetailVibe {
				m.setDetailLevel(DetailTech)
				m.settingsStatus = "Default detail: TECH"
			} else {
				m.setDetailLevel(DetailVibe)
				m.settingsStatus = "Default detail: VIBE"
			}
		case "toggle_transparent_prompt":
			m.cfg.TransparentPrompt = !m.cfg.TransparentPrompt
			lbl := "OFF"
			if m.cfg.TransparentPrompt {
				lbl = "ON"
			}
			cmd = m.saveTUIConfigAndToast("Transparent UI " + lbl)
		case "toggle_sidebar_position":
			if m.isSidebarRight() {
				m.cfg.SidebarPosition = "left"
			} else {
				m.cfg.SidebarPosition = "right"
			}
			cmd = m.saveTUIConfigAndToast("Sidebar position: " + strings.ToUpper(m.cfg.SidebarPosition))
		case "cycle_sidebar_default":
			switch strings.ToLower(strings.TrimSpace(m.cfg.SidebarDefault)) {
			case "auto":
				m.cfg.SidebarDefault = "open"
				m.sidebarOpen = true
			case "open":
				m.cfg.SidebarDefault = "hidden"
				m.sidebarOpen = false
			default:
				m.cfg.SidebarDefault = "auto"
				m.sidebarOpen = m.detail == DetailTech
			}
			cmd = m.saveTUIConfigAndToast("Sidebar default: " + strings.ToUpper(m.cfg.SidebarDefault))
		case "cycle_sidebar_width":
			widths := []int{26, 28, 32, 36, 40}
			cur := firstNonZero(m.cfg.SidebarWidth, 32)
			nextW := widths[0]
			for i, candidate := range widths {
				if cur == candidate {
					nextW = widths[(i+1)%len(widths)]
					break
				}
			}
			m.cfg.SidebarWidth = nextW
			cmd = m.saveTUIConfigAndToast(fmt.Sprintf("Sidebar width: %d cols", nextW))
		case "toggle_header_meta":
			m.cfg.ShowHeaderMeta = !m.cfg.ShowHeaderMeta
			cmd = m.saveTUIConfigAndToast("Header badges updated")
		case "toggle_footer_hints":
			m.cfg.ShowFooterHints = !m.cfg.ShowFooterHints
			cmd = m.saveTUIConfigAndToast("Footer hints updated")
		case "toggle_workspace_path":
			m.cfg.ShowWorkspacePath = !m.cfg.ShowWorkspacePath
			cmd = m.saveTUIConfigAndToast("Footer workspace path updated")
		case "toggle_sidebar_quota":
			m.cfg.ShowQuotaInSidebar = !m.cfg.ShowQuotaInSidebar
			cmd = m.saveTUIConfigAndToast("Sidebar quota updated")
		case "toggle_compact_messages":
			m.cfg.CompactMessages = !m.cfg.CompactMessages
			cmd = m.saveTUIConfigAndToast("Compact spacing updated")
		case "toggle_notif_in_app":
			m.sharedCfg.Notifications.InApp = !m.sharedCfg.Notifications.InApp
			cmd = m.saveSharedAndToast("In-app alerts " + onOffWord(m.sharedCfg.Notifications.InApp))
		case "toggle_notif_os":
			m.sharedCfg.Notifications.OS = !m.sharedCfg.Notifications.OS
			cmd = m.saveSharedAndToast("OS notifications " + onOffWord(m.sharedCfg.Notifications.OS))
		case "toggle_notif_completed":
			m.sharedCfg.Notifications.OnTurnCompleted = !m.sharedCfg.Notifications.OnTurnCompleted
			cmd = m.saveSharedAndToast("Turn-completed alerts " + onOffWord(m.sharedCfg.Notifications.OnTurnCompleted))
		case "toggle_notif_failed":
			m.sharedCfg.Notifications.OnTurnFailed = !m.sharedCfg.Notifications.OnTurnFailed
			cmd = m.saveSharedAndToast("Turn-failed alerts " + onOffWord(m.sharedCfg.Notifications.OnTurnFailed))
		case "toggle_notif_decision":
			m.sharedCfg.Notifications.OnDecisionRequired = !m.sharedCfg.Notifications.OnDecisionRequired
			cmd = m.saveSharedAndToast("Approval & question alerts " + onOffWord(m.sharedCfg.Notifications.OnDecisionRequired))
		case "toggle_notif_sound":
			m.sharedCfg.Notifications.Sound = !m.sharedCfg.Notifications.Sound
			cmd = m.saveSharedAndToast("Notification sound " + onOffWord(m.sharedCfg.Notifications.Sound))
		case "reset_notif_custom_sound":
			if strings.TrimSpace(m.sharedCfg.Notifications.CustomSoundPath) == "" {
				m.setToast("Use /sound <path> to pick a custom audio file")
			} else {
				m.sharedCfg.Notifications.CustomSoundPath = ""
				cmd = m.saveSharedAndToast("Notification sound reset to default")
			}
		case "toggle_notif_unfocused":
			m.sharedCfg.Notifications.WhenUnfocusedOnly = !m.sharedCfg.Notifications.WhenUnfocusedOnly
			cmd = m.saveSharedAndToast("OS unfocused-only " + onOffWord(m.sharedCfg.Notifications.WhenUnfocusedOnly))
		case "toggle_notif_osc":
			m.cfg.OSCNotifications = !m.cfg.OSCNotifications
			cmd = m.saveTUIConfigAndToast("Terminal OSC alerts " + onOffWord(m.cfg.OSCNotifications))
		case "send_test_notification":
			m.sendTestNotification()
		case "open_keybindings":
			m.overlay = OverlayKeys
			m.ovFilter = ""
			m.ovSelected = 0
			m.keyCaptureAction = ""
			return m, nil
		case "reset_all_settings":
			cmd = m.resetAllSettingsCmd()
		}
		m.overlay = OverlaySettings
		m.ovFilter = prevFilter
		m.ovSelected = prevSelected
		return m, cmd
	}
	return m, nil
}

func (m *Model) executePaletteAction(actionID string) (tea.Model, tea.Cmd) {
	switch actionID {
	case "new_chat":
		m.pendingResume = false
		m.overlay = OverlayAgentPicker
		if len(m.agents) == 0 && !m.agentsLoading && m.hub != nil && m.connected {
			return m, m.loadAgentsFastCmd()
		}
	case "go_home":
		return m, m.resetToHome()
	case "switch_session":
		return m, m.openSessionPicker()
	case "switch_host":
		return m, m.openHostsOverlay()
	case "start_local_host":
		return m, m.startLocalHostManual()
	case "cloud_account":
		return m, m.openCloudOverlay()
	case "resume_last":
		return m, m.resumeLastSession()
	case "rename_session":
		if strings.TrimSpace(m.threadID) == "" {
			m.setToast("Open a conversation first or press Ctrl+R inside /sessions")
			return m, nil
		}
		m.renameTargetID = m.threadID
		m.renameTargetWS = m.workspace
		m.renameInput = m.sessionTitleByID(m.threadID)
		m.renameReturnToSessions = false
		m.overlay = OverlayRenameSession
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	case "export_transcript":
		return m.handleExportSlash("")
	case "fork_session":
		return m.handleForkSlash()
	case "pin_session":
		return m.handlePinSlash()
	case "queue_list":
		return m.handleQueueSlash("list")
	case "delete_session":
		if strings.TrimSpace(m.threadID) == "" {
			m.setToast("Open a conversation first or press Ctrl+X inside /sessions")
			return m, nil
		}
		m.confirmAction = &PendingConfirmAction{
			Kind:      "session_delete",
			Title:     "Delete conversation?",
			Subtitle:  firstNonEmpty(m.sessionTitleByID(m.threadID), m.threadID) + " · Workspace files stay untouched",
			ThreadID:  m.threadID,
			Workspace: m.workspace,
		}
		m.overlay = OverlayConfirmAction
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	case "checkpoints":
		return m, m.openCheckpointsOverlay()
	case "browse_files":
		return m, m.openFilePickerOverlay("")
	case "subagents":
		m.openSubagentsOverlay("")
		return m, nil
	case "find_in_chat":
		m.openSearch("")
		return m, nil
	case "global_search":
		m.openGlobalSearch("")
		return m, nil
	case "bookmarks":
		m.openBookmarksOverlay()
		return m, nil
	case "insights":
		m.openInsightsOverlay()
		return m, nil
	case "jump_prompt":
		return m, m.openPromptJumpOverlay()
	case "switch_model":
		if m.turnBlocksOptionChange() && m.findAgent(m.agentID).HasCapability("session_options") {
			return m, m.showNotice("Cannot change model while a turn is running — press Esc to stop first", true)
		}
		m.overlay = OverlayModelPicker
		if len(m.models) == 0 && !m.modelsLoading && m.hub != nil && m.connected && m.agentID != "" {
			return m, m.loadModelsCmd(m.agentID)
		}
	case "set_default_model":
		return m, m.setDefaultModelForAgent(m.agentID, m.modelID, m.effort)
	case "clear_default_model":
		return m, m.clearDefaultModelForAgent(m.agentID)
	case "set_default_agent":
		if strings.TrimSpace(m.agentID) == "" {
			return m, m.showNotice("No active agent selected", true)
		}
		return m, m.setDefaultAgent(m.agentID)
	case "switch_effort":
		if len(m.effectiveEffortOptions()) == 0 {
			return m, m.showNotice("No reasoning/thinking effort choices for this model", true)
		}
		m.overlay = OverlayEffortPicker
	case "switch_planner":
		if m.plannerOption == nil || len(m.plannerOption.Options) == 0 {
			return m, m.showNotice("Orchestrator Planner option is only available when Orchestrator is active", true)
		}
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change planner while a turn is running — press Esc to stop first", true)
		}
		m.overlay = OverlayPlannerPicker
	case "switch_executor":
		if m.executorOption == nil || len(m.executorOption.Options) == 0 {
			return m, m.showNotice("Orchestrator Executor option is only available when Orchestrator is active", true)
		}
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change executor while a turn is running — press Esc to stop first", true)
		}
		m.overlay = OverlayExecutorPicker
	case "switch_permissions":
		return m.openPermissionsOverlay()
	case "accounts":
		m.overlay = OverlayAccountsPicker
		m.ovFilter = ""
		m.ovSelected = 0
		return m, m.loadAccountsCmd(false)
	case "orch":
		m.pendingResume = false
		m.overlay = OverlayOrchOverview
		m.ovFilter = ""
		m.ovSelected = 0
		return m, m.loadOrchOverviewCmd()
	case "stash":
		if m.threadID == "" || m.workspace == "" {
			return m, m.showNotice("Open a workspace session first to view stashes", true)
		}
		m.overlay = OverlayStashPicker
		m.ovFilter = ""
		m.ovSelected = 0
		return m, m.loadStashesCmd()
	case "takeover":
		return m.triggerTakeoverCommand(false)
	case "update":
		return m, m.checkHostUpdateCmd()
	case "load_older":
		if cmd := m.triggerLoadOlderCommand(); cmd != nil {
			return m, cmd
		}
	case "switch_mode":
		if m.turnBlocksOptionChange() {
			return m, m.showNotice("Cannot change mode while a turn is running — press Esc to stop first", true)
		}
		m.overlay = OverlayModePicker
	case "show_usage":
		m.overlay = OverlayUsage
		m.usageLoading = true
		m.usageErr = ""
		return m, batchNonNil(m.ensureSpinnerCmd(), m.refreshUsageCmd(true))
	case "paste_clipboard":
		return m, m.pasteClipboardCmd()
	case "toggle_detail":
		if m.detail == DetailVibe {
			m.setDetailLevel(DetailTech)
		} else {
			m.setDetailLevel(DetailVibe)
		}
	case "toggle_sidebar":
		m.sidebarOpen = !m.sidebarOpen
	case "switch_theme":
		return m.openThemePicker(), nil
	case "switch_accent":
		return m.openAccentPicker(), nil
	case "show_keybindings":
		m.overlay = OverlayKeys
		m.ovFilter = ""
		m.ovSelected = 0
		m.keyCaptureAction = ""
		return m, nil
	case "tui_settings":
		m.overlay = OverlaySettings
		m.ovFilter = ""
		m.ovSelected = 0
		m.settingsStatus = ""
	case "snippets":
		m.openSnippetPickerOverlay("")
		return m, nil
	case "jump_last_alert":
		return m, m.jumpToLastAlert()
	case "copy_last":
		m.copyLastAssistantReply()
	case "stop_turn":
		if m.activeOrchRunID != "" {
			return m, m.requestStopOrchRun()
		}
		return m, m.requestStopTurn()
	case "quit":
		m.flushLastSessionOnExit()
		m.quitting = true
		m.closeHub()
		return m, tea.Quit
	}
	return m, nil
}

func (m *Model) openSessionPicker() tea.Cmd {
	m.pendingResume = false
	m.overlay = OverlaySessionPicker
	m.ovFilter = ""
	m.ovSelected = 0
	if m.hub != nil && m.connected {
		if len(m.visibleSessions()) == 0 && len(m.orchRuns) == 0 {
			m.sessionsLoading = true
		}
		return m.refreshSessionsCmd()
	}
	return nil
}
