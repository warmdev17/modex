package dev.modex

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun orchestratorBlockingReason(
    config: OrchestratorConfigState?,
    loading: Boolean,
    includePlanner: Boolean,
    includeDeployer: Boolean,
): String {
    if (loading && config == null) {
        return tr("Loading role assignments…", "Đang tải phân công vai…")
    }
    val required = buildList {
        if (includePlanner) add(OrchestratorRoleId.PLANNER)
        add(OrchestratorRoleId.IMPLEMENTER)
        add(OrchestratorRoleId.REVIEWER)
        if (includeDeployer) add(OrchestratorRoleId.DEPLOYER)
    }
    val resolved = config?.roles.orEmpty()
    for (role in required) {
        val cfg = resolved.firstOrNull { it.role == role.wireKey }
        if (cfg == null || cfg.agent.isBlank()) {
            return tr(
                "Assign a ready agent for ${roleDisplayName(role.wireKey)}.",
                "Hãy gán agent sẵn sàng cho vai ${roleDisplayName(role.wireKey)}.",
            )
        }
        if (!cfg.ready) {
            return cfg.reason.ifBlank {
                tr(
                    "${roleDisplayName(role.wireKey)} agent (${cfg.agentLabel.ifBlank { cfg.agent }}) is not ready.",
                    "Agent vai ${roleDisplayName(role.wireKey)} (${cfg.agentLabel.ifBlank { cfg.agent }}) chưa sẵn sàng.",
                )
            }
        }
    }
    return ""
}

@Composable
internal fun roleDisplayName(roleKey: String): String = when (roleKey) {
    OrchestratorRoleId.PLANNER.wireKey -> tr("Planner", "Lập kế hoạch")
    OrchestratorRoleId.IMPLEMENTER.wireKey -> tr("Implementer", "Triển khai")
    OrchestratorRoleId.REVIEWER.wireKey -> tr("Reviewer", "Đánh giá")
    OrchestratorRoleId.DEPLOYER.wireKey -> tr("Deployer", "Phát hành")
    "user" -> tr("You", "Bạn")
    else -> roleKey
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun OrchestratorRolesPreviewCard(
    config: OrchestratorConfigState?,
    loading: Boolean,
    includePlanner: Boolean,
    includeDeployer: Boolean,
    enabled: Boolean = true,
    onConfigureRoles: () -> Unit,
    onConfigureRole: ((String) -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val appLang = LocalAppLanguage.current
    val requiredSet = remember(includePlanner, includeDeployer) {
        buildSet {
            if (includePlanner) add(OrchestratorRoleId.PLANNER)
            add(OrchestratorRoleId.IMPLEMENTER)
            add(OrchestratorRoleId.REVIEWER)
            if (includeDeployer) add(OrchestratorRoleId.DEPLOYER)
        }
    }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Text(
                tr("Role pipeline", "Chuỗi phân vai"),
                style = MaterialTheme.typography.labelMedium,
                color = palette.subtext,
                modifier = Modifier.weight(1f),
            )
            TextButton(
                enabled = enabled,
                onClick = onConfigureRoles,
                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp),
                modifier = Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp),
            ) {
                Text(tr("Configure roles", "Cấu hình vai"), style = MaterialTheme.typography.labelMedium)
            }
        }
        SheetGroupCard {
            val roles = config?.roles.orEmpty()
            if (loading && roles.isEmpty()) {
                val pulse = rememberSkeletonPulse("handoffRolesSkeleton")
                val loadingDesc = tr("Checking role readiness", "Đang kiểm tra agent các vai")
                Column(
                    Modifier
                        .fillMaxWidth()
                        .semantics { contentDescription = loadingDesc },
                ) {
                    repeat(requiredSet.size) { idx ->
                        if (idx > 0) HorizontalDivider(color = palette.hairline)
                        SkeletonListRow(leadingSize = 16.dp, showTrailing = true, pulseAlpha = pulse.value)
                    }
                }
            } else {
                Column(Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OrchestratorRoleId.entries.filter { it in requiredSet }.forEachIndexed { idx, roleId ->
                        if (idx > 0) HorizontalDivider(color = palette.hairline)
                        val cfg = roles.firstOrNull { it.role == roleId.wireKey }
                        val rowClickable = enabled && onConfigureRole != null
                        val modelText = cfg?.takeIf { it.agent.isNotBlank() && it.ready }?.let {
                            formatRoleModelSummary(it.model, it.effort, appLang).ifBlank {
                                tr("Host default", "Mặc định")
                            }
                        }.orEmpty()
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .heightIn(min = 48.dp)
                                .clip(RoundedCornerShape(8.dp))
                                .then(
                                    if (rowClickable) {
                                        Modifier.clickable(role = Role.Button) {
                                            onConfigureRole?.invoke(roleId.wireKey)
                                        }
                                    } else Modifier,
                                )
                                .padding(vertical = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            if (cfg != null && cfg.agent.isNotBlank()) {
                                AgentLogo(
                                    cfg.agent,
                                    size = 16.dp,
                                    tint = if (cfg.ready) palette.text else palette.subtext.copy(alpha = 0.5f),
                                )
                            } else {
                                ChatGlyph(ChatIcon.Plugin, color = palette.subtext, glyphSize = 16.dp)
                            }
                            Column(Modifier.weight(1f)) {
                                Text(
                                    roleDisplayName(roleId.wireKey),
                                    style = MaterialTheme.typography.bodySmall,
                                    fontWeight = FontWeight.Medium,
                                    color = palette.text,
                                )
                                Text(
                                    when {
                                        cfg == null || cfg.agent.isBlank() -> tr("Unassigned", "Chưa gán")
                                        !cfg.ready && cfg.reason.isNotBlank() -> cfg.reason
                                        else -> listOfNotNull(
                                            cfg.agentLabel.ifBlank { cfg.agent },
                                            cfg.accountLabel.ifBlank { null },
                                            modelText.ifBlank { null },
                                        ).joinToString(" · ")
                                    },
                                    style = MaterialTheme.typography.labelSmall,
                                    color = if (cfg?.ready == true) palette.subtext else palette.danger,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            val readyTint = if (cfg?.ready == true) palette.accent else palette.danger
                            val badgeShape = RoundedCornerShape(8.dp)
                            Surface(
                                color = readyTint.copy(alpha = 0.16f),
                                shape = badgeShape,
                                border = modexGlassBorder(
                                    palette,
                                    accent = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) readyTint.copy(alpha = 0.38f) else null,
                                ),
                            ) {
                                Text(
                                    if (cfg?.ready == true) tr("Ready", "Sẵn sàng") else tr("Blocked", "Chưa sẵn sàng"),
                                    Modifier
                                        .modexGlassSheen(badgeShape, palette)
                                        .padding(horizontal = 8.dp, vertical = 3.dp),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = readyTint,
                                    maxLines = 1,
                                    softWrap = false,
                                )
                            }
                            if (rowClickable) {
                                ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext, glyphSize = 14.dp)
                            }
                        }
                    }
                }
            }
        }
        if (config != null) {
            FlowRow(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                OrchestratorChip(
                    label = if (config.worktreeIsolation) tr("Isolated worktree", "Worktree cô lập") else tr("Shared workspace", "Chung workspace"),
                    accent = config.worktreeIsolation,
                )
                if (config.requirePlanApproval) {
                    OrchestratorChip(label = tr("Plan approval", "Duyệt kế hoạch"), accent = true)
                }
                if (config.requireDeployApproval && includeDeployer) {
                    OrchestratorChip(label = tr("Deploy gate", "Duyệt phát hành"), accent = true)
                }
            }
        }
    }
}

@Composable
internal fun OrchestratorChip(
    label: String,
    tint: Color? = null,
    accent: Boolean = false,
) {
    val palette = LocalModexPalette.current
    val resolvedTint = tint ?: if (accent) palette.accent else palette.subtext
    val chipShape = RoundedCornerShape(8.dp)
    Surface(
        color = resolvedTint.copy(alpha = 0.14f),
        shape = chipShape,
        border = modexGlassBorder(palette, accent = resolvedTint.copy(alpha = 0.35f)),
    ) {
        Text(
            label,
            Modifier
                .modexGlassSheen(chipShape, palette)
                .padding(horizontal = 8.dp, vertical = 4.dp),
            style = MaterialTheme.typography.labelSmall,
            fontWeight = FontWeight.Medium,
            color = resolvedTint,
            maxLines = 1,
            softWrap = false,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun OrchestratorHandoffSheet(
    sourceAgent: String,
    sourceTitle: String,
    initialGoal: String,
    initialPlanSummary: String,
    workspace: String,
    orchestratorConfig: OrchestratorConfigState?,
    orchestratorLoading: Boolean,
    launching: Boolean,
    error: String,
    onClearError: () -> Unit = {},
    onConfigureRoles: () -> Unit,
    onConfigureRole: ((String) -> Unit)? = null,
    onLaunch: (goal: String, planSummary: String, skipPlanner: Boolean, skipDeployer: Boolean) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val isVi = LocalAppLanguage.current == ResolvedLanguage.VI
    var goal by remember(initialGoal) { mutableStateOf(initialGoal) }
    var planBrief by remember(initialPlanSummary) { mutableStateOf(initialPlanSummary) }
    var skipPlanner by remember(initialPlanSummary) { mutableStateOf(initialPlanSummary.isNotBlank()) }
    var includeDeployer by remember { mutableStateOf(true) }
    var selectedPresetId by remember(initialGoal) { mutableStateOf<OrchestratorPresetId?>(null) }

    val blocking = orchestratorBlockingReason(
        config = orchestratorConfig,
        loading = orchestratorLoading,
        includePlanner = !skipPlanner,
        includeDeployer = includeDeployer,
    )
    val canLaunch = !launching && blocking.isBlank() && (goal.isNotBlank() || planBrief.isNotBlank())

    ModexBottomSheet(
        title = tr("Hand off to Orchestrator", "Chuyển sang Điều phối"),
        leading = { ChatGlyph(ChatIcon.Plugin, color = palette.accent) },
        trailing = {
            TextButton(onClick = { if (!launching) onDismiss() }, enabled = !launching) {
                Text(tr("Cancel", "Hủy"), color = palette.subtext, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
            }
        },
        onDismiss = { if (!launching) onDismiss() },
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .weight(1f, fill = false)
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            SheetGroupCard {
                Row(
                    Modifier.fillMaxWidth().padding(12.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    AgentLogo(sourceAgent.ifBlank { CODEX_AGENT }, size = 18.dp)
                    Column(Modifier.weight(1f)) {
                        Text(
                            tr("Keeping conversation intact", "Giữ nguyên cuộc trò chuyện hiện tại"),
                            style = MaterialTheme.typography.bodySmall,
                            fontWeight = FontWeight.Medium,
                            color = palette.text,
                        )
                        Text(
                            buildString {
                                append(formatRuntimeLabel(sourceAgent))
                                if (sourceTitle.isNotBlank()) append(" · ").append(sourceTitle)
                                if (workspace.isNotBlank()) append(" · ").append(workspace.substringAfterLast('/').ifBlank { workspace })
                            },
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }

            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(
                    tr("Workflow presets", "Mẫu quy trình"),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.subtext,
                )
                FlowRow(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    ORCHESTRATOR_PRESETS.forEach { preset ->
                        val selected = selectedPresetId == preset.id
                        FilterChip(
                            selected = selected,
                            onClick = {
                                selectedPresetId = preset.id
                                goal = preset.goal(isVi)
                                skipPlanner = !preset.includePlanner
                                includeDeployer = preset.includeDeployer
                                if (error.isNotBlank()) onClearError()
                            },
                            enabled = !launching,
                            label = {
                                Text(
                                    preset.label(isVi),
                                    style = MaterialTheme.typography.labelMedium,
                                    fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                                    maxLines = 1,
                                    softWrap = false,
                                )
                            },
                            colors = FilterChipDefaults.filterChipColors(
                                containerColor = cardControlSurfaceColor(palette),
                                labelColor = palette.text,
                                selectedContainerColor = palette.accent.copy(alpha = if (palette.isDark) 0.22f else 0.14f),
                                selectedLabelColor = palette.accent,
                                disabledContainerColor = cardControlSurfaceColor(palette).copy(alpha = 0.50f),
                                disabledLabelColor = palette.subtext.copy(alpha = 0.55f),
                            ),
                            elevation = null,
                            border = null,
                            modifier = Modifier.heightIn(min = 48.dp),
                        )
                    }
                }
            }

            ModexTextField(
                label = tr("Task goal", "Mục tiêu tác vụ"),
                value = goal,
                onValueChange = {
                    goal = it
                    val activePreset = ORCHESTRATOR_PRESETS.firstOrNull { p -> p.id == selectedPresetId }
                    if (activePreset != null && it != activePreset.goal(isVi)) {
                        selectedPresetId = null
                    }
                    if (error.isNotBlank()) onClearError()
                },
                placeholder = tr("What should the agents build, review, and verify?", "Các agent cần làm, review và kiểm tra những gì?"),
                enabled = !launching,
                singleLine = false,
                maxLines = 4,
            )

            ModexTextField(
                label = tr("Plan / brief summary", "Tóm tắt kế hoạch bàn giao"),
                value = planBrief,
                onValueChange = {
                    planBrief = it
                    if (error.isNotBlank()) onClearError()
                },
                placeholder = tr("Approved plan or key conclusions from the current chat", "Kế hoạch đã chốt hoặc kết luận chính từ đoạn chat này"),
                enabled = !launching,
                singleLine = false,
                maxLines = 6,
            )

            SheetGroupCard {
                SheetSwitchRow(
                    title = tr("Skip Planner", "Bỏ qua bước Planner"),
                    subtitle = tr(
                        "Use the handoff brief as the plan and start directly with Implementer",
                        "Dùng thẳng tóm tắt bàn giao làm kế hoạch và vào luôn Implementer",
                    ),
                    checked = skipPlanner,
                    enabled = !launching,
                    onCheckedChange = {
                        skipPlanner = it
                        val activePreset = ORCHESTRATOR_PRESETS.firstOrNull { p -> p.id == selectedPresetId }
                        if (activePreset != null && it != !activePreset.includePlanner) {
                            selectedPresetId = null
                        }
                        if (error.isNotBlank()) onClearError()
                    },
                )
                HorizontalDivider(color = palette.hairline)
                SheetSwitchRow(
                    title = tr("Include Deployer", "Chạy thêm bước Deployer"),
                    subtitle = tr(
                        "Run final build & verification summary after Reviewer approves",
                        "Chạy bước kiểm tra / đóng gói cuối sau khi Reviewer duyệt",
                    ),
                    checked = includeDeployer,
                    enabled = !launching,
                    onCheckedChange = {
                        includeDeployer = it
                        val activePreset = ORCHESTRATOR_PRESETS.firstOrNull { p -> p.id == selectedPresetId }
                        if (activePreset != null && it != activePreset.includeDeployer) {
                            selectedPresetId = null
                        }
                        if (error.isNotBlank()) onClearError()
                    },
                )
            }

            OrchestratorRolesPreviewCard(
                config = orchestratorConfig,
                loading = orchestratorLoading,
                includePlanner = !skipPlanner,
                includeDeployer = includeDeployer,
                enabled = !launching,
                onConfigureRoles = onConfigureRoles,
                onConfigureRole = onConfigureRole,
            )

            if (blocking.isNotBlank()) {
                Text(blocking, style = MaterialTheme.typography.bodySmall, color = palette.danger)
            }
        }

        if (error.isNotBlank()) {
            SheetErrorBox(error)
        }

        Button(
            enabled = canLaunch,
            onClick = {
                val effectiveGoal = goal.trim().ifBlank {
                    planBrief.lineSequence().firstOrNull { it.isNotBlank() }?.trim().orEmpty().take(180)
                }
                onLaunch(effectiveGoal, planBrief.trim(), skipPlanner, !includeDeployer)
            },
            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
        ) {
            if (launching) {
                CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.onAccent)
                Spacer(Modifier.width(8.dp))
                Text(tr("Launching…", "Đang khởi chạy…"))
            } else {
                Text(tr("Launch Orchestrator", "Bắt đầu Điều phối"))
            }
        }
    }
}
