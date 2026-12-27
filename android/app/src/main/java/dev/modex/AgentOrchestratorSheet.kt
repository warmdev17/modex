package dev.modex

import android.content.Context
import android.content.Intent
import androidx.core.net.toUri
import java.net.URI
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

private enum class AgentsOrchestratorTab {
    AGENTS_AND_ACCOUNTS,
    ORCHESTRATOR,
}

@Composable
internal fun AgentOrchestratorSheet(
    connected: Boolean,
    chatAgents: List<ChatAgent>,
    agentAccounts: List<AgentAccountSummary>,
    agentAccountsLoading: Boolean,
    agentAccountsError: String,
    accountMutatingAgent: String,
    accountLoginPrompt: AccountLoginPrompt?,
    orchestratorConfig: OrchestratorConfigState?,
    orchestratorLoading: Boolean,
    orchestratorSaving: Boolean,
    orchestratorError: String,
    supportsAccounts: Boolean,
    supportsOrchestrator: Boolean,
    onRefreshAccounts: (Boolean) -> Unit,
    onCreateAccount: (String, String) -> Unit,
    onSwitchAccount: (String, String, String) -> Unit,
    onDeleteAccount: (String, String) -> Unit,
    onStartLogin: (String, String) -> Unit,
    onCancelLogin: () -> Unit,
    onDismissLogin: () -> Unit,
    onRefreshOrchestrator: () -> Unit,
    onSaveOrchestrator: (Map<String, OrchestratorRoleDraft>, Boolean, Boolean, Boolean, Boolean, Long) -> Unit,
    onDismiss: () -> Unit,
    initialTab: Int = 0,
    initialPickingRoleKey: String = "",
    backendCapabilities: BackendCapabilities = BackendCapabilities.LegacyCodex,
    roleModels: List<ModelOption> = emptyList(),
    roleModelsStatus: String = "",
    roleModelsLoading: Boolean = false,
    roleModelsScope: RuntimeScope? = null,
    workspace: String = "",
    onLoadRoleModels: (String, String) -> Unit = { _, _ -> },
) {
    val palette = LocalModexPalette.current
    var selectedTab by remember(supportsAccounts, supportsOrchestrator, initialTab) {
        mutableStateOf(
            if (initialTab == 1 && supportsOrchestrator) AgentsOrchestratorTab.ORCHESTRATOR
            else if (supportsAccounts) AgentsOrchestratorTab.AGENTS_AND_ACCOUNTS
            else AgentsOrchestratorTab.ORCHESTRATOR,
        )
    }
    var managingAgentId by remember { mutableStateOf("") }
    var pickingRoleKey by remember(initialPickingRoleKey) { mutableStateOf(initialPickingRoleKey) }

    val mergedSummaries = remember(agentAccounts, chatAgents) {
        if (agentAccounts.isNotEmpty()) {
            agentAccounts
        } else {
            chatAgents.map { chat ->
                AgentAccountSummary(
                    agent = chat.id,
                    label = chat.label,
                    multiAccount = chat.multiAccount,
                    installed = chat.ready || chat.authStatus != "unavailable",
                    ready = chat.ready,
                    authStatus = chat.authStatus.ifBlank { if (chat.ready) "authenticated" else "unavailable" },
                    authSummary = chat.authSummary,
                    reason = chat.reason,
                    activeAccountId = chat.activeAccountId.ifBlank { "default" },
                    activeAccountLabel = chat.activeAccountLabel,
                )
            }
        }
    }

    var draftDirty by remember { mutableStateOf(false) }
    var awaitingSaveSync by remember { mutableStateOf(false) }
    var draftRoles by remember {
        mutableStateOf(
            orchestratorConfig?.roles?.associate { role ->
                role.role to OrchestratorRoleDraft(
                    agent = role.agent,
                    accountId = role.accountId.ifBlank { "default" },
                    model = role.model,
                    effort = role.effort,
                )
            }.orEmpty(),
        )
    }
    var draftWorktrees by remember {
        mutableStateOf(orchestratorConfig?.worktreeIsolation ?: true)
    }
    var draftPlanApproval by remember {
        mutableStateOf(orchestratorConfig?.requirePlanApproval ?: true)
    }
    var draftDeployApproval by remember {
        mutableStateOf(orchestratorConfig?.requireDeployApproval ?: true)
    }
    var draftReuseThreads by remember {
        mutableStateOf(orchestratorConfig?.reuseRoleThreads ?: true)
    }
    var draftSoftBudget by remember {
        mutableLongStateOf(orchestratorConfig?.softTokenBudget ?: 0L)
    }
    LaunchedEffect(orchestratorConfig) {
        val cfg = orchestratorConfig ?: return@LaunchedEffect
        if (!draftDirty || awaitingSaveSync) {
            draftRoles = cfg.roles.associate { role ->
                role.role to OrchestratorRoleDraft(
                    agent = role.agent,
                    accountId = role.accountId.ifBlank { "default" },
                    model = role.model,
                    effort = role.effort,
                )
            }
            draftWorktrees = cfg.worktreeIsolation
            draftPlanApproval = cfg.requirePlanApproval
            draftDeployApproval = cfg.requireDeployApproval
            draftReuseThreads = cfg.reuseRoleThreads
            draftSoftBudget = cfg.softTokenBudget
            draftDirty = false
            awaitingSaveSync = false
        }
    }
    LaunchedEffect(orchestratorSaving, orchestratorError) {
        if (!orchestratorSaving && orchestratorError.isNotBlank()) {
            awaitingSaveSync = false
        }
    }
    val baselineRoles = remember(orchestratorConfig) {
        orchestratorConfig?.roles?.associate { role ->
            role.role to OrchestratorRoleDraft(
                agent = role.agent,
                accountId = role.accountId.ifBlank { "default" },
                model = role.model,
                effort = role.effort,
            )
        }.orEmpty()
    }
    val hasUnsavedChanges = orchestratorConfig != null && (
        draftRoles != baselineRoles ||
            draftWorktrees != orchestratorConfig.worktreeIsolation ||
            draftPlanApproval != orchestratorConfig.requirePlanApproval ||
            draftDeployApproval != orchestratorConfig.requireDeployApproval ||
            draftReuseThreads != orchestratorConfig.reuseRoleThreads ||
            draftSoftBudget != orchestratorConfig.softTokenBudget
        )

    ModexBottomSheet(
        title = tr("Agents & Orchestrator", "Agent & Điều phối"),
        leading = { ChatGlyph(ChatIcon.Account, color = palette.accent) },
        trailing = {
            val isRefreshingTab = (selectedTab == AgentsOrchestratorTab.AGENTS_AND_ACCOUNTS &&
                mergedSummaries.isNotEmpty() && agentAccountsLoading) ||
                (selectedTab == AgentsOrchestratorTab.ORCHESTRATOR &&
                    orchestratorConfig != null && (orchestratorLoading || agentAccountsLoading))
            Row(verticalAlignment = Alignment.CenterVertically) {
                IconButton(
                    onClick = {
                        if (selectedTab == AgentsOrchestratorTab.AGENTS_AND_ACCOUNTS && supportsAccounts) {
                            onRefreshAccounts(true)
                        } else if (supportsOrchestrator) {
                            if (supportsAccounts) onRefreshAccounts(true)
                            onRefreshOrchestrator()
                        }
                    },
                    enabled = connected && !agentAccountsLoading && !orchestratorLoading,
                    modifier = Modifier.size(48.dp),
                ) {
                    if (isRefreshingTab) {
                        val refreshingDesc = tr("Refreshing agents and roles", "Đang làm mới agent và vai trò")
                        CircularProgressIndicator(
                            modifier = Modifier
                                .size(18.dp)
                                .semantics { contentDescription = refreshingDesc },
                            strokeWidth = 2.dp,
                            color = palette.accent,
                        )
                    } else {
                        ChatGlyph(
                            ChatIcon.Refresh,
                            description = tr("Refresh agents and roles", "Làm mới agent và vai trò"),
                            color = if (connected) palette.text else palette.subtext.copy(alpha = 0.5f),
                        )
                    }
                }
                TextButton(
                    onClick = onDismiss,
                    modifier = Modifier.heightIn(min = 48.dp),
                ) { Text(tr("Done", "Xong"), color = palette.accent) }
            }
        },
        onDismiss = onDismiss,
    ) {
        if (supportsAccounts && supportsOrchestrator) {
            ModexSegmentedControl(
                options = listOf(
                    AgentsOrchestratorTab.AGENTS_AND_ACCOUNTS to tr("Agents", "Agent"),
                    AgentsOrchestratorTab.ORCHESTRATOR to tr("Orchestrator", "Điều phối"),
                ),
                selected = selectedTab,
                compact = true,
                onSelect = { tab ->
                    selectedTab = tab
                    if (tab == AgentsOrchestratorTab.ORCHESTRATOR && orchestratorConfig == null && !orchestratorLoading) {
                        onRefreshOrchestrator()
                    }
                },
            )
        }

        val bodyRefreshing = (selectedTab == AgentsOrchestratorTab.AGENTS_AND_ACCOUNTS &&
            mergedSummaries.isNotEmpty() && agentAccountsLoading) ||
            (selectedTab == AgentsOrchestratorTab.ORCHESTRATOR &&
                orchestratorConfig != null && orchestratorLoading)
        Box(
            Modifier
                .fillMaxWidth()
                .weight(1f, fill = false),
        ) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                when (selectedTab) {
                AgentsOrchestratorTab.AGENTS_AND_ACCOUNTS -> {
                    if (agentAccountsError.isNotBlank()) {
                        SheetErrorBox(agentAccountsError)
                    }
                    if (mergedSummaries.isEmpty() && agentAccountsLoading) {
                        Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            repeat(3) {
                                SkeletonCard(
                                    lines = listOf(0.55f, 0.80f),
                                    contentDesc = tr("Loading agents", "Đang tải agent"),
                                )
                            }
                        }
                    } else if (mergedSummaries.isEmpty()) {
                        SheetGroupCard {
                            Text(
                                tr("No agent runtimes reported by this host.", "Máy chủ này chưa báo cáo runtime agent nào."),
                                Modifier.padding(14.dp),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                        }
                    } else {
                        mergedSummaries.forEach { summary ->
                            AgentProviderSummaryCard(
                                summary = summary,
                                enabled = connected && accountMutatingAgent.isBlank(),
                                onManageAccounts = { managingAgentId = summary.agent },
                            )
                        }
                    }
                }

                AgentsOrchestratorTab.ORCHESTRATOR -> {
                    Text(
                        tr(
                            "Assign installed, signed-in agents to each orchestration role.",
                            "Gán agent đã cài và đăng nhập cho từng vai trò điều phối.",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                    if (orchestratorError.isNotBlank()) {
                        SheetErrorBox(orchestratorError)
                    }
                    if (orchestratorLoading && orchestratorConfig == null) {
                        SheetGroupCard(label = tr("Roles", "Vai trò")) {
                            val pulse = rememberSkeletonPulse("orchestratorRolesSkeleton")
                            Column {
                                repeat(4) { idx ->
                                    if (idx > 0) HorizontalDivider(color = palette.hairline)
                                    SkeletonListRow(leadingSize = 20.dp, showTrailing = true, pulseAlpha = pulse.value)
                                }
                            }
                        }
                    } else SheetGroupCard(label = tr("Roles", "Vai trò")) {
                        val appLang = LocalAppLanguage.current
                        OrchestratorRoleId.entries.forEachIndexed { idx, roleId ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            val savedRole = orchestratorConfig?.roles?.firstOrNull { it.role == roleId.wireKey }
                            val draft = draftRoles[roleId.wireKey]
                            val agentId = draft?.agent ?: savedRole?.agent.orEmpty()
                            val accountId = draft?.accountId ?: savedRole?.accountId.orEmpty()
                            val modelId = draft?.model ?: savedRole?.model.orEmpty()
                            val effortId = draft?.effort ?: savedRole?.effort.orEmpty()
                            val liveSummary = mergedSummaries.firstOrNull { it.agent == agentId }
                            val liveAccount = liveSummary?.accounts?.takeIf { it.isNotEmpty() }
                                ?.firstOrNull { it.id == accountId }
                            val accountMissing = liveSummary != null && liveSummary.accounts.isNotEmpty() && liveAccount == null
                            val agentLabel = liveSummary?.label
                                ?: savedRole?.agentLabel?.ifBlank { null }
                                ?: agentId.takeIf { it.isNotBlank() }?.let(::formatRuntimeLabel)
                                ?: tr("Unassigned", "Chưa gán")
                            val isReady = when {
                                liveSummary == null -> savedRole?.ready == true
                                !liveSummary.ready -> false
                                liveSummary.accounts.isNotEmpty() -> liveAccount?.ready == true
                                else -> true
                            }
                            val modelSummary = formatRoleModelSummary(modelId, effortId, appLang)
                                .ifBlank { tr("Host default", "Mặc định") }
                            val accountText = when {
                                agentId.isBlank() -> tr("Tap to assign an agent", "Chạm để gán agent")
                                accountMissing -> tr("Assigned account was removed or unavailable", "Tài khoản được gán đã bị xóa hoặc không còn khả dụng")
                                !isReady -> liveSummary?.reason?.ifBlank { null }
                                    ?: savedRole?.reason?.ifBlank { null }
                                    ?: tr("Profile is not signed in", "Hồ sơ này chưa đăng nhập")
                                else -> {
                                    val accLabel = liveAccount?.label?.ifBlank { null }
                                        ?: liveSummary?.activeAccountLabel?.ifBlank { null }
                                        ?: savedRole?.accountLabel?.ifBlank { null }
                                        ?: accountId.ifBlank { tr("Default", "Mặc định") }
                                    "$accLabel · $modelSummary"
                                }
                            }
                            SheetActionRow(
                                leading = {
                                    if (agentId.isNotBlank()) {
                                        AgentLogo(
                                            agentId,
                                            size = 20.dp,
                                            tint = if (isReady) palette.text else palette.warning.copy(alpha = 0.55f),
                                        )
                                    } else {
                                        ChatGlyph(ChatIcon.Account, color = palette.subtext)
                                    }
                                },
                                title = orchestratorRoleTitle(roleId),
                                subtitle = accountText,
                                value = if (agentId.isNotBlank()) agentLabel else null,
                                statusColor = if (agentId.isNotBlank() && !isReady) palette.warning else null,
                                valueMaxWidth = 108.dp,
                                enabled = connected && !orchestratorSaving,
                                showChevron = true,
                                onClick = { pickingRoleKey = roleId.wireKey },
                            )
                        }
                    }

                    SheetGroupCard(label = tr("Safety & Isolation", "An toàn & Cô lập")) {
                        SheetSwitchRow(
                            title = tr("Isolated git worktrees", "Cô lập git worktree"),
                            subtitle = tr(
                                "Run parallel or write tasks on separate git worktrees",
                                "Chạy tác vụ song song hoặc sửa mã trên worktree riêng",
                            ),
                            checked = draftWorktrees,
                            enabled = connected && !orchestratorSaving,
                            onCheckedChange = { draftWorktrees = it; draftDirty = true },
                        )
                        HorizontalDivider(color = palette.hairline)
                        SheetSwitchRow(
                            title = tr("Require plan approval", "Yêu cầu duyệt kế hoạch"),
                            subtitle = tr(
                                "Pause before implementation begins until you approve the plan",
                                "Tạm dừng trước khi triển khai cho đến khi bạn duyệt kế hoạch",
                            ),
                            checked = draftPlanApproval,
                            enabled = connected && !orchestratorSaving,
                            onCheckedChange = { draftPlanApproval = it; draftDirty = true },
                        )
                        HorizontalDivider(color = palette.hairline)
                        SheetSwitchRow(
                            title = tr("Require deploy approval", "Yêu cầu duyệt phát hành"),
                            subtitle = tr(
                                "Always ask before release/restart steps execute",
                                "Luôn hỏi trước khi thực thi bước phát hành/khởi động lại",
                            ),
                            checked = draftDeployApproval,
                            enabled = connected && !orchestratorSaving,
                            onCheckedChange = { draftDeployApproval = it; draftDirty = true },
                        )
                        HorizontalDivider(color = palette.hairline)
                        SheetSwitchRow(
                            title = tr("Reuse role threads", "Giữ thread theo từng vai"),
                            subtitle = tr(
                                "Keep prompt cache warm across review rounds & follow-ups",
                                "Giữ prompt cache ấm giữa các vòng review & nhắn tiếp",
                            ),
                            checked = draftReuseThreads,
                            enabled = connected && !orchestratorSaving,
                            onCheckedChange = { draftReuseThreads = it; draftDirty = true },
                        )
                        HorizontalDivider(color = palette.hairline)
                        SoftTokenBudgetRow(
                            selectedLimit = draftSoftBudget,
                            enabled = connected && !orchestratorSaving,
                            onSelect = { nextLimit -> draftSoftBudget = nextLimit; draftDirty = true },
                        )
                    }
                }
            }
            }
            if (bodyRefreshing) {
                LinearProgressIndicator(
                    Modifier
                        .fillMaxWidth()
                        .height(2.dp)
                        .align(Alignment.TopCenter)
                        .offset(y = (-7).dp),
                    color = palette.accent,
                    trackColor = palette.surface.copy(alpha = 0.35f),
                )
            }
        }

        if (selectedTab == AgentsOrchestratorTab.ORCHESTRATOR) {
            Button(
                onClick = {
                    awaitingSaveSync = true
                    onSaveOrchestrator(
                        draftRoles,
                        draftWorktrees,
                        draftPlanApproval,
                        draftDeployApproval,
                        draftReuseThreads,
                        draftSoftBudget,
                    )
                },
                enabled = connected && !orchestratorSaving && hasUnsavedChanges,
                colors = ButtonDefaults.buttonColors(
                    containerColor = palette.accent,
                    contentColor = palette.onAccent,
                    disabledContainerColor = palette.surface,
                    disabledContentColor = palette.subtext.copy(alpha = 0.6f),
                ),
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
            ) {
                Text(
                    if (orchestratorSaving) tr("Saving…", "Đang lưu…")
                    else tr("Save configuration", "Lưu cấu hình"),
                    fontWeight = FontWeight.SemiBold,
                )
            }
        }
    }

    val managingSummary = mergedSummaries.firstOrNull { it.agent == managingAgentId }
    if (managingSummary != null) {
        AgentAccountSwitcherSheet(
            summary = managingSummary,
            connected = connected,
            loading = agentAccountsLoading,
            mutating = accountMutatingAgent == managingSummary.agent,
            error = agentAccountsError,
            loginPrompt = accountLoginPrompt?.takeIf { it.agent == managingSummary.agent },
            onSwitchAccount = { accountId, integration ->
                onSwitchAccount(managingSummary.agent, accountId, integration)
            },
            onCreateAccount = { label -> onCreateAccount(managingSummary.agent, label) },
            onDeleteAccount = { accountId -> onDeleteAccount(managingSummary.agent, accountId) },
            onStartLogin = { accountId -> onStartLogin(managingSummary.agent, accountId) },
            onCancelLogin = onCancelLogin,
            onDismissLogin = onDismissLogin,
            onRefresh = { onRefreshAccounts(true) },
            onDismiss = { managingAgentId = "" },
        )
    }

    val pickingRole = OrchestratorRoleId.fromWireKey(pickingRoleKey)
    if (pickingRole != null) {
        val currentDraft = draftRoles[pickingRole.wireKey]
        val savedRole = orchestratorConfig?.roles?.firstOrNull { it.role == pickingRole.wireKey }
        val initialDraft = currentDraft ?: OrchestratorRoleDraft(
            agent = savedRole?.agent.orEmpty(),
            accountId = savedRole?.accountId.orEmpty().ifBlank { "default" },
            model = savedRole?.model.orEmpty(),
            effort = savedRole?.effort.orEmpty(),
        )
        OrchestratorRolePickerSheet(
            role = pickingRole,
            connected = connected,
            chatAgents = chatAgents,
            summaries = mergedSummaries,
            backendCapabilities = backendCapabilities,
            initialDraft = initialDraft,
            roleModels = roleModels,
            roleModelsStatus = roleModelsStatus,
            roleModelsLoading = roleModelsLoading,
            roleModelsScope = roleModelsScope,
            workspace = workspace,
            onLoadRoleModels = onLoadRoleModels,
            onApply = { updatedDraft ->
                draftRoles = draftRoles + (pickingRole.wireKey to updatedDraft)
                draftDirty = true
                pickingRoleKey = ""
            },
            onDismiss = { pickingRoleKey = "" },
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun SoftTokenBudgetRow(
    selectedLimit: Long,
    enabled: Boolean,
    onSelect: (Long) -> Unit,
) {
    val palette = LocalModexPalette.current
    val presets = remember { listOf(0L, 250_000L, 500_000L, 1_000_000L, 2_000_000L) }
    Column(
        Modifier
            .fillMaxWidth()
            .padding(horizontal = 14.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Text(
            tr("Soft token budget", "Ngưỡng token mềm"),
            style = MaterialTheme.typography.titleSmall,
            fontWeight = FontWeight.Medium,
            color = palette.text,
        )
        Text(
            tr(
                "Pause at stage boundaries when cumulative spend hits this limit",
                "Tạm dừng ở ranh giới bước khi tổng token chạm ngưỡng này",
            ),
            style = MaterialTheme.typography.bodySmall,
            color = palette.subtext,
        )
        FlowRow(
            Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            presets.forEach { limit ->
                val selected = selectedLimit == limit ||
                    (limit == 0L && selectedLimit !in presets && selectedLimit <= 0L)
                val label = if (limit == 0L) tr("Off", "Tắt") else formatCompactTokens(limit)
                val interaction = remember { MutableInteractionSource() }
                val pressed by interaction.collectModexPressedAsState(enabled)
                val baseBg = if (selected) palette.accent.copy(alpha = 0.16f) else modexGlassSurfaceColor(palette.mantle, palette)
                val pillShape = RoundedCornerShape(8.dp)
                val pillBorder = if (selected) {
                    BorderStroke(1.dp, palette.accent)
                } else {
                    modexGlassBorder(palette)
                }
                Box(
                    Modifier
                        .sizeIn(minWidth = 48.dp, minHeight = 48.dp)
                        .clickable(
                            interactionSource = interaction,
                            indication = null,
                            enabled = enabled,
                            role = Role.RadioButton,
                            onClick = { onSelect(limit) },
                        ),
                    contentAlignment = Alignment.Center,
                ) {
                    Surface(
                        color = if (pressed) pressedContainerColor(baseBg, palette) else baseBg,
                        shape = pillShape,
                        border = pillBorder,
                    ) {
                        Text(
                            label,
                            Modifier
                                .modexGlassSheen(pillShape, palette)
                                .padding(horizontal = 12.dp, vertical = 7.dp),
                            style = if (limit == 0L) MaterialTheme.typography.labelMedium else MaterialTheme.typography.labelMedium.copy(fontFamily = FontFamily.Monospace),
                            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                            color = if (selected) palette.accent else if (enabled) palette.text else palette.subtext,
                            maxLines = 1,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun AgentProviderSummaryCard(
    summary: AgentAccountSummary,
    enabled: Boolean,
    onManageAccounts: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val badgeText: String
    val badgeColor: Color
    when {
        summary.ready -> {
            badgeText = tr("Ready", "Sẵn sàng")
            badgeColor = palette.success
        }
        summary.authStatus == "signed_out" -> {
            badgeText = tr("Not signed in", "Chưa đăng nhập")
            badgeColor = palette.warning
        }
        else -> {
            badgeText = tr("Unavailable", "Không khả dụng")
            badgeColor = palette.danger
        }
    }
    val showManageRow = summary.multiAccount ||
        summary.accounts.size > 1 ||
        summary.agent in listOf(CODEX_AGENT, CLAUDE_AGENT, OPENCODE_AGENT)

    SheetGroupCard {
        Column(
            Modifier.fillMaxWidth().padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                AgentLogo(summary.agent, size = 22.dp)
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(
                        summary.label,
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    val summaryLine = buildString {
                        if (summary.activeAccountLabel.isNotBlank()) append(summary.activeAccountLabel)
                        if (summary.authSummary.isNotBlank()) {
                            if (isNotEmpty()) append(" · ")
                            append(summary.authSummary)
                        }
                    }
                    if (summaryLine.isNotBlank()) {
                        Text(
                            summaryLine,
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                val badgeShape = RoundedCornerShape(8.dp)
                Surface(
                    color = badgeColor.copy(alpha = 0.16f),
                    shape = badgeShape,
                    border = modexGlassBorder(palette, accent = badgeColor.copy(alpha = 0.4f)),
                ) {
                    Text(
                        badgeText,
                        style = MaterialTheme.typography.labelSmall,
                        fontWeight = FontWeight.SemiBold,
                        color = badgeColor,
                        maxLines = 1,
                        softWrap = false,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier
                            .modexGlassSheen(badgeShape, palette)
                            .padding(horizontal = 8.dp, vertical = 4.dp),
                    )
                }
            }
            if (!summary.ready && summary.reason.isNotBlank()) {
                Text(
                    summary.reason,
                    style = MaterialTheme.typography.bodySmall,
                    color = if (summary.authStatus == "signed_out") palette.warning else palette.danger,
                )
            }
            if (summary.note.isNotBlank()) {
                Text(
                    summary.note,
                    style = MaterialTheme.typography.labelSmall,
                    color = palette.subtext,
                )
            }
        }
        if (showManageRow) {
            HorizontalDivider(color = palette.hairline)
            SheetActionRow(
                icon = ChatIcon.Account,
                title = tr("Manage accounts", "Quản lý tài khoản"),
                value = if (summary.accounts.isNotEmpty()) "${summary.accounts.size}" else null,
                enabled = enabled,
                showChevron = true,
                onClick = onManageAccounts,
            )
        }
    }
}

@Composable
private fun AgentAccountSwitcherSheet(
    summary: AgentAccountSummary,
    connected: Boolean,
    loading: Boolean,
    mutating: Boolean,
    error: String,
    loginPrompt: AccountLoginPrompt?,
    onSwitchAccount: (String, String) -> Unit,
    onCreateAccount: (String) -> Unit,
    onDeleteAccount: (String) -> Unit,
    onStartLogin: (String) -> Unit,
    onCancelLogin: () -> Unit,
    onDismissLogin: () -> Unit,
    onRefresh: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val context = LocalContext.current
    var showCreateDialog by remember { mutableStateOf(false) }
    var newProfileLabel by remember { mutableStateOf("") }
    var pendingDeleteId by remember { mutableStateOf("") }
    val supportsProfileCreate = summary.agent == CODEX_AGENT || summary.agent == CLAUDE_AGENT

    ModexBottomSheet(
        title = tr("${summary.label} accounts", "Tài khoản ${summary.label}"),
        leading = { AgentLogo(summary.agent, size = 20.dp) },
        onDismiss = onDismiss,
    ) {
        val showInlineProgress = mutating || (loading && summary.accounts.isNotEmpty())
        Box(
            Modifier
                .fillMaxWidth()
                .weight(1f, fill = false),
        ) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                if (error.isNotBlank()) {
                    SheetErrorBox(error)
                }
            if (loginPrompt != null) {
                AccountLoginCard(
                    prompt = loginPrompt,
                    context = context,
                    onCancel = onCancelLogin,
                    onDismiss = onDismissLogin,
                    onRefresh = onRefresh,
                )
            }
            if (summary.accounts.isEmpty() && loading) {
                val pulse = rememberSkeletonPulse("agentAccountsSkeleton")
                val loadingDesc = tr("Loading accounts", "Đang tải danh sách tài khoản")
                SheetGroupCard(label = tr("Profiles & Credentials", "Hồ sơ & Chứng thực")) {
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .semantics { contentDescription = loadingDesc },
                    ) {
                        repeat(2) { idx ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            SkeletonListRow(showTrailing = true, pulseAlpha = pulse.value)
                        }
                    }
                }
            } else if (summary.accounts.isEmpty()) {
                SheetGroupCard {
                    Text(
                        tr("No accounts discovered on the host.", "Chưa phát hiện tài khoản nào trên máy chủ."),
                        Modifier.padding(14.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
            } else {
                SheetGroupCard(label = tr("Profiles & Credentials", "Hồ sơ & Chứng thực")) {
                    summary.accounts.forEachIndexed { idx, opt ->
                        if (idx > 0) HorizontalDivider(color = palette.hairline)
                        val statusText = buildString {
                            append(
                                if (opt.ready) tr("Signed in", "Đã đăng nhập")
                                else tr("Not signed in", "Chưa đăng nhập"),
                            )
                            if (opt.authSummary.isNotBlank()) {
                                append(" · ")
                                append(opt.authSummary)
                            }
                        }
                        SheetActionRow(
                            title = opt.label,
                            subtitle = statusText,
                            value = if (opt.active) tr("Active", "Đang dùng") else null,
                            selected = opt.active,
                            enabled = connected && !mutating && !opt.active,
                            onClick = { onSwitchAccount(opt.id, opt.integration) },
                        )
                        if ((!opt.ready && supportsProfileCreate) || (opt.removable && !opt.active)) {
                            Row(
                                Modifier
                                    .fillMaxWidth()
                                    .padding(start = 14.dp, end = 14.dp, bottom = 8.dp),
                                horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                            ) {
                                if (!opt.ready && supportsProfileCreate) {
                                    TextButton(
                                        onClick = { onStartLogin(opt.id) },
                                        enabled = connected && !mutating,
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                                        modifier = Modifier.heightIn(min = 48.dp),
                                    ) {
                                        Text(tr("Sign in", "Đăng nhập"), color = palette.accent, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                if (opt.removable && !opt.active) {
                                    TextButton(
                                        onClick = { pendingDeleteId = opt.id },
                                        enabled = connected && !mutating,
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                                        modifier = Modifier.heightIn(min = 48.dp),
                                    ) {
                                        Text(tr("Remove", "Xóa"), color = palette.danger, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                            }
                        }
                    }
                }
            }

            if (supportsProfileCreate) {
                OutlinedButton(
                    onClick = {
                        newProfileLabel = ""
                        showCreateDialog = true
                    },
                    enabled = connected && !mutating,
                    border = modexGlassBorder(palette),
                    colors = ButtonDefaults.outlinedButtonColors(
                        containerColor = cardControlSurfaceColor(palette),
                        contentColor = palette.text,
                    ),
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                ) {
                    Text(tr("Add account profile", "Thêm hồ sơ tài khoản"))
                }
            } else if (summary.agent == OPENCODE_AGENT) {
                OutlinedButton(
                    onClick = { onStartLogin("") },
                    enabled = connected && !mutating,
                    border = modexGlassBorder(palette),
                    colors = ButtonDefaults.outlinedButtonColors(
                        containerColor = cardControlSurfaceColor(palette),
                        contentColor = palette.text,
                    ),
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                ) {
                    Text(
                        if (summary.accounts.isEmpty()) tr("Sign in on host", "Đăng nhập trên máy chủ")
                        else tr("Connect another account", "Kết nối tài khoản khác"),
                    )
                }
            }
            }
            if (showInlineProgress) {
                LinearProgressIndicator(
                    Modifier
                        .fillMaxWidth()
                        .height(2.dp)
                        .align(Alignment.TopCenter)
                        .offset(y = (-7).dp),
                    color = palette.accent,
                    trackColor = palette.surface.copy(alpha = 0.35f),
                )
            }
        }
    }

    if (showCreateDialog) {
        val clean = newProfileLabel.trim()
        ModexAlertDialog(
            onDismissRequest = { showCreateDialog = false },
            title = { Text(tr("New ${summary.label} profile", "Hồ sơ ${summary.label} mới")) },
            text = {
                ModexTextField(
                    label = tr("Profile label", "Tên hồ sơ"),
                    value = newProfileLabel,
                    onValueChange = { if (it.length <= 48) newProfileLabel = it },
                    placeholder = tr("e.g. Work, Personal", "VD: Công việc, Cá nhân"),
                    supportingText = tr(
                        "Creates an isolated login directory on the host.",
                        "Tạo thư mục đăng nhập riêng biệt trên máy chủ.",
                    ),
                )
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        onCreateAccount(clean)
                        showCreateDialog = false
                    },
                    enabled = clean.isNotEmpty(),
                    modifier = Modifier.heightIn(min = 48.dp),
                ) { Text(tr("Create", "Tạo"), color = palette.accent) }
            },
            dismissButton = {
                TextButton(
                    onClick = { showCreateDialog = false },
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }

    val deleteTarget = summary.accounts.firstOrNull { it.id == pendingDeleteId }
    if (deleteTarget != null) {
        ModexAlertDialog(
            onDismissRequest = { pendingDeleteId = "" },
            title = { Text(tr("Remove profile?", "Xóa hồ sơ?")) },
            text = {
                Text(
                    tr(
                        "Delete isolated profile \"${deleteTarget.label}\" and its host login directory?",
                        "Xóa hồ sơ riêng \"${deleteTarget.label}\" và thư mục đăng nhập của nó trên máy chủ?",
                    ),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        onDeleteAccount(deleteTarget.id)
                        pendingDeleteId = ""
                    },
                    modifier = Modifier.heightIn(min = 48.dp),
                ) { Text(tr("Remove", "Xóa"), color = palette.danger) }
            },
            dismissButton = {
                TextButton(
                    onClick = { pendingDeleteId = "" },
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }
}

@Composable
private fun AccountLoginCard(
    prompt: AccountLoginPrompt,
    context: Context,
    onCancel: () -> Unit,
    onDismiss: () -> Unit,
    onRefresh: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val copiedMsg = tr("Copied", "Đã sao chép")
    SheetGroupCard(label = tr("Sign-in workflow", "Quy trình đăng nhập")) {
        Column(
            Modifier.fillMaxWidth().padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            when (prompt.mode) {
                "device_code" -> {
                    Text(
                        tr(
                            "Enter this one-time code after opening the verification page:",
                            "Nhập mã dùng một lần này sau khi mở trang xác nhận:",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                    if (prompt.userCode.isNotBlank()) {
                        val codeShape = RoundedCornerShape(10.dp)
                        Surface(
                            color = modexGlassSurfaceColor(palette.mantle, palette),
                            shape = codeShape,
                            border = modexGlassBorder(palette),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(
                                prompt.userCode,
                                style = MaterialTheme.typography.titleLarge.copy(
                                    fontFamily = FontFamily.Monospace,
                                    fontWeight = FontWeight.Bold,
                                ),
                                color = palette.text,
                                modifier = Modifier
                                    .modexGlassSheen(codeShape, palette)
                                    .padding(horizontal = 14.dp, vertical = 10.dp),
                            )
                        }
                    }
                    val statusLine = when (prompt.status) {
                        "completed" -> tr("Signed in! Account is now ready.", "Đã đăng nhập! Tài khoản đã sẵn sàng.")
                        "cancelled" -> tr("Sign-in cancelled.", "Đã hủy đăng nhập.")
                        "failed" -> prompt.error.ifBlank { tr("Sign-in failed.", "Đăng nhập thất bại.") }
                        else -> tr("Waiting for browser confirmation…", "Đang chờ xác nhận trên trình duyệt…")
                    }
                    val statusColor = when (prompt.status) {
                        "completed" -> palette.success
                        "failed" -> palette.danger
                        else -> palette.accent
                    }
                    Text(statusLine, style = MaterialTheme.typography.bodySmall, color = statusColor)
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (prompt.userCode.isNotBlank()) {
                            OutlinedButton(
                                onClick = { copyToClipboard(context, "Modex code", prompt.userCode, copiedMsg) },
                                border = modexGlassBorder(palette),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                                modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                            ) {
                                Text(tr("Copy code", "Chép mã"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                            }
                        }
                        val validHttps = runCatching {
                            val u = URI(prompt.verificationUrl)
                            u.scheme == "https" && !u.host.isNullOrBlank() &&
                                !prompt.verificationUrl.any { it.isWhitespace() || it.isISOControl() }
                        }.getOrDefault(false)
                        if (validHttps) {
                            Button(
                                onClick = {
                                    runCatching {
                                        val intent = Intent(Intent.ACTION_VIEW, prompt.verificationUrl.toUri())
                                        context.startActivity(intent)
                                    }
                                },
                                colors = ButtonDefaults.buttonColors(containerColor = palette.accent, contentColor = palette.onAccent),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                                modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                            ) {
                                Text(tr("Open page", "Mở trang"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                            }
                        }
                    }
                    TextButton(
                        onClick = if (prompt.status == "pending") onCancel else onDismiss,
                        modifier = Modifier.align(Alignment.End).heightIn(min = 48.dp),
                    ) {
                        Text(
                            if (prompt.status == "pending") tr("Cancel sign-in", "Hủy đăng nhập")
                            else tr("Dismiss", "Đóng"),
                            color = palette.subtext,
                        )
                    }
                }

                "host_cli" -> {
                    if (prompt.note.isNotBlank()) {
                        Text(prompt.note, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                    }
                    if (prompt.command.isNotBlank()) {
                        val cmdShape = RoundedCornerShape(10.dp)
                        Surface(
                            color = modexGlassSurfaceColor(palette.mantle, palette),
                            shape = cmdShape,
                            border = modexGlassBorder(palette),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(
                                prompt.command,
                                style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                                color = palette.text,
                                modifier = Modifier
                                    .modexGlassSheen(cmdShape, palette)
                                    .padding(10.dp),
                            )
                        }
                    }
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (prompt.command.isNotBlank()) {
                            OutlinedButton(
                                onClick = { copyToClipboard(context, "Modex CLI command", prompt.command, copiedMsg) },
                                border = modexGlassBorder(palette),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                                modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                            ) {
                                Text(tr("Copy command", "Chép lệnh"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                            }
                        }
                        TextButton(
                            onClick = { onRefresh(); onDismiss() },
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(tr("Refresh", "Làm mới"), color = palette.accent, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                        }
                    }
                }

                else -> {
                    Text(
                        prompt.note.ifBlank { tr("Host sign-in required.", "Cần đăng nhập trên máy chủ.") },
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                    TextButton(
                        onClick = onDismiss,
                        modifier = Modifier.align(Alignment.End).heightIn(min = 48.dp),
                    ) {
                        Text(tr("Dismiss", "Đóng"), color = palette.subtext)
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun OrchestratorRolePickerSheet(
    role: OrchestratorRoleId,
    connected: Boolean,
    chatAgents: List<ChatAgent>,
    summaries: List<AgentAccountSummary>,
    backendCapabilities: BackendCapabilities,
    initialDraft: OrchestratorRoleDraft,
    roleModels: List<ModelOption>,
    roleModelsStatus: String,
    roleModelsLoading: Boolean,
    roleModelsScope: RuntimeScope?,
    workspace: String,
    onLoadRoleModels: (String, String) -> Unit,
    onApply: (OrchestratorRoleDraft) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    var pendingAgent by remember(role.wireKey, initialDraft) { mutableStateOf(initialDraft.agent) }
    var pendingAccountId by remember(role.wireKey, initialDraft) { mutableStateOf(initialDraft.accountId.ifBlank { "default" }) }
    var pendingModel by remember(role.wireKey, initialDraft) { mutableStateOf(initialDraft.model) }
    var pendingEffort by remember(role.wireKey, initialDraft) { mutableStateOf(initialDraft.effort) }

    LaunchedEffect(connected, pendingAgent, workspace) {
        if (connected && validRuntimeId(pendingAgent)) {
            onLoadRoleModels(pendingAgent, workspace)
        }
    }

    val agentAssigned = validRuntimeId(pendingAgent)
    val selectedSummary = summaries.firstOrNull { it.agent == pendingAgent }
    val selectedAgentLabel = selectedSummary?.label ?: pendingAgent.takeIf { it.isNotBlank() }?.let(::formatRuntimeLabel) ?: ""
    val targetCaps = if (agentAssigned) runtimeCapabilities(backendCapabilities, chatAgents, pendingAgent) else backendCapabilities
    val optionsOnlyNew = agentAssigned && targetCaps.sessionOptions && !targetCaps.turnModelOverride
    val expectsModels = agentAssigned && (!optionsOnlyNew || targetCaps.startOptions)
    val allowCustom = agentAssigned && !optionsOnlyNew && targetCaps.customModelInput
    val expectedScope = if (agentAssigned) modelCatalogueCacheScope(pendingAgent, workspace, targetCaps) else null
    val scopeMatches = expectedScope != null && (roleModelsScope == null || roleModelsScope == expectedScope)
    val effectiveModels = if (expectsModels && scopeMatches) roleModels else emptyList()
    val effectiveLoading = expectsModels && (roleModelsLoading || !scopeMatches)
    val effectiveStatus = when {
        !expectsModels -> ""
        !scopeMatches -> tr("Loading models…", "Đang tải danh sách mô hình…")
        else -> roleModelsStatus
    }
    val matchedModel = effectiveModels.firstOrNull { it.model == pendingModel.trim() }

    val scrollState = rememberScrollState()
    var revealEffortForModel by remember(role.wireKey, initialDraft) { mutableStateOf("") }
    LaunchedEffect(revealEffortForModel, matchedModel?.efforts?.isNotEmpty()) {
        if (revealEffortForModel.isNotBlank() &&
            pendingModel == revealEffortForModel &&
            matchedModel?.efforts?.isNotEmpty() == true
        ) {
            withFrameNanos { }
            if (scrollState.maxValue > scrollState.value) {
                scrollState.animateScrollTo(scrollState.maxValue)
            }
            revealEffortForModel = ""
        }
    }

    ModexBottomSheet(
        title = orchestratorRoleTitle(role),
        onDismiss = onDismiss,
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .weight(1f, fill = false)
                .verticalScroll(scrollState),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(
                    tr("Agent", "Agent"),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.subtext,
                    modifier = Modifier.padding(horizontal = 2.dp),
                )
                FlowRow(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    summaries.forEach { summary ->
                        val isSelected = pendingAgent == summary.agent
                        val readyAccounts = summary.accounts.filter { it.ready }
                        val defaultAccId = readyAccounts.firstOrNull()?.id
                            ?: summary.activeAccountId.ifBlank { "default" }
                        val roleShape = RoundedCornerShape(10.dp)
                        val roleFill = when {
                            isSelected && !summary.ready -> palette.warning.copy(alpha = 0.14f)
                            isSelected -> palette.accent.copy(alpha = 0.14f)
                            summary.ready -> modexGlassSurfaceColor(palette.mantle, palette)
                            else -> modexGlassSurfaceColor(palette.mantle, palette).copy(alpha = 0.65f)
                        }
                        val roleBorder = if (isSelected) {
                            BorderStroke(
                                1.dp,
                                if (!summary.ready) palette.warning.copy(alpha = 0.7f) else palette.accent,
                            )
                        } else {
                            modexGlassBorder(
                                palette,
                                accent = if (summary.ready) null else palette.hairline.copy(alpha = 0.6f),
                            )
                        }
                        Surface(
                            color = roleFill,
                            shape = roleShape,
                            border = roleBorder,
                            modifier = Modifier
                                .heightIn(min = 48.dp)
                                .clip(roleShape)
                                .clickable(
                                    enabled = summary.ready,
                                    role = Role.RadioButton,
                                ) {
                                    if (pendingAgent != summary.agent) {
                                        pendingModel = ""
                                        pendingEffort = ""
                                    }
                                    pendingAgent = summary.agent
                                    if (readyAccounts.none { it.id == pendingAccountId }) {
                                        pendingAccountId = defaultAccId
                                    }
                                },
                        ) {
                            Row(
                                Modifier
                                    .modexGlassSheen(roleShape, palette)
                                    .padding(horizontal = 12.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                AgentLogo(
                                    summary.agent,
                                    size = 18.dp,
                                    tint = if (summary.ready) palette.text else palette.subtext.copy(alpha = 0.45f),
                                )
                                Text(
                                    summary.label,
                                    style = MaterialTheme.typography.labelLarge,
                                    fontWeight = if (isSelected) FontWeight.SemiBold else FontWeight.Medium,
                                    color = when {
                                        isSelected && !summary.ready -> palette.warning
                                        isSelected -> palette.accent
                                        summary.ready -> palette.text
                                        else -> palette.subtext.copy(alpha = 0.55f)
                                    },
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                    }
                }
                val unavailableAgents = summaries.filter { !it.ready }
                if (unavailableAgents.isNotEmpty()) {
                    val fallbackReason = tr("Unavailable", "Không khả dụng")
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        unavailableAgents.forEach { s ->
                            Row(
                                Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalAlignment = Alignment.Top,
                            ) {
                                Text(
                                    "${s.label}:",
                                    style = MaterialTheme.typography.labelSmall,
                                    fontWeight = FontWeight.Medium,
                                    color = palette.subtext,
                                )
                                Text(
                                    s.reason.ifBlank { fallbackReason },
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.subtext,
                                    modifier = Modifier.weight(1f),
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                    }
                }
            }

            if (selectedSummary != null && selectedSummary.ready) {
                val readyAccounts = selectedSummary.accounts.filter { it.ready }
                if (readyAccounts.size > 1) {
                    SheetGroupCard(label = tr("Account", "Tài khoản")) {
                        readyAccounts.forEachIndexed { accIdx, acc ->
                            if (accIdx > 0) HorizontalDivider(color = palette.hairline)
                            SheetActionRow(
                                leading = { AgentLogo(selectedSummary.agent, size = 18.dp) },
                                title = acc.label,
                                subtitle = acc.authSummary.ifBlank { tr("Ready", "Sẵn sàng") },
                                selected = pendingAccountId == acc.id,
                                onClick = { pendingAccountId = acc.id },
                            )
                        }
                    }
                } else {
                    val accLabel = readyAccounts.firstOrNull()?.label?.ifBlank { null }
                        ?: selectedSummary.activeAccountLabel.ifBlank { null }
                    val authText = readyAccounts.firstOrNull()?.authSummary?.ifBlank { null }
                        ?: selectedSummary.authSummary.ifBlank { null }
                    val summaryLine = listOfNotNull(accLabel, authText).joinToString(" · ")
                    if (summaryLine.isNotBlank()) {
                        Text(
                            tr("Account: $summaryLine", "Tài khoản: $summaryLine"),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                    }
                }
            }

            if (agentAssigned) {
                SheetGroupCard(label = tr("Model & Reasoning", "Mô hình & Suy luận")) {
                    SheetActionRow(
                        title = tr("Host default", "Mặc định của máy chủ"),
                        subtitle = tr(
                            "Let $selectedAgentLabel choose its default model and effort",
                            "Để $selectedAgentLabel tự chọn mô hình và mức suy luận mặc định",
                        ),
                        selected = pendingModel.isBlank(),
                        enabled = connected,
                        onClick = {
                            pendingModel = ""
                            pendingEffort = ""
                        },
                    )
                    if (expectsModels) {
                        HorizontalDivider(color = palette.hairline)
                        Column(
                            Modifier
                                .fillMaxWidth()
                                .padding(14.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Text(
                                tr("Or override with a specific model", "Hoặc chỉ định mô hình cụ thể"),
                                style = MaterialTheme.typography.labelMedium,
                                color = palette.subtext,
                            )
                            ModelPicker(
                                models = effectiveModels,
                                status = effectiveStatus,
                                value = pendingModel,
                                enabled = connected,
                                allowCustom = allowCustom,
                                loading = effectiveLoading,
                                onChange = { chosen ->
                                    revealEffortForModel = chosen.takeIf { it.isNotBlank() && it != pendingModel }.orEmpty()
                                    pendingModel = chosen
                                    val opt = effectiveModels.firstOrNull { it.model == chosen.trim() }
                                    if (opt == null || opt.efforts.none { it.first == pendingEffort }) {
                                        pendingEffort = ""
                                    }
                                },
                            )
                            if (pendingModel.isNotBlank() && matchedModel != null && matchedModel.efforts.isNotEmpty()) {
                                Row(
                                    Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        if (pendingEffort.isBlank()) tr("Reasoning: model default", "Suy luận: mặc định của mô hình")
                                        else tr("Reasoning override", "Mức suy luận đã chọn"),
                                        style = MaterialTheme.typography.labelSmall,
                                        color = palette.subtext,
                                        modifier = Modifier.weight(1f),
                                    )
                                    if (pendingEffort.isNotBlank()) {
                                        TextButton(
                                            onClick = { pendingEffort = "" },
                                            modifier = Modifier.heightIn(min = 48.dp),
                                        ) {
                                            Text(tr("Use default", "Dùng mặc định"), color = palette.accent)
                                        }
                                    }
                                }
                                ReasoningControl(
                                    model = matchedModel,
                                    value = pendingEffort.ifBlank { matchedModel.defaultEffort },
                                    loading = effectiveLoading,
                                    onChange = { pendingEffort = it },
                                )
                            }
                        }
                    } else {
                        HorizontalDivider(color = palette.hairline)
                        Text(
                            tr(
                                "$selectedAgentLabel uses its host-configured model here.",
                                "$selectedAgentLabel sử dụng mô hình mặc định cấu hình trên máy chủ.",
                            ),
                            Modifier.padding(14.dp),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                    }
                }
            }
        }
        Button(
            onClick = {
                val cleanModel = pendingModel.trim()
                val cleanEffort = if (cleanModel.isBlank()) "" else pendingEffort.trim()
                onApply(
                    OrchestratorRoleDraft(
                        agent = pendingAgent,
                        accountId = pendingAccountId.ifBlank { "default" },
                        model = cleanModel,
                        effort = cleanEffort,
                    ),
                )
            },
            enabled = agentAssigned && selectedSummary?.ready == true && (!allowCustom || pendingModel.isBlank() || validModelId(pendingModel)),
            colors = ButtonDefaults.buttonColors(
                containerColor = palette.accent,
                contentColor = palette.onAccent,
                disabledContainerColor = palette.surface,
                disabledContentColor = palette.subtext.copy(alpha = 0.6f),
            ),
            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
        ) {
            Text(tr("Apply", "Áp dụng"), fontWeight = FontWeight.SemiBold)
        }
    }
}

@Composable
private fun orchestratorRoleTitle(role: OrchestratorRoleId): String = when (role) {
    OrchestratorRoleId.PLANNER -> tr("Planner / Orchestrator", "Lập kế hoạch / Điều phối")
    OrchestratorRoleId.IMPLEMENTER -> tr("Implementer", "Triển khai")
    OrchestratorRoleId.REVIEWER -> tr("Reviewer", "Đánh giá")
    OrchestratorRoleId.DEPLOYER -> tr("Deployer", "Phát hành")
}
