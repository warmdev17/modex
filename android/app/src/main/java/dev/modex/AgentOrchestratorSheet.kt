package dev.modex

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.widget.Toast
import androidx.core.net.toUri
import java.net.URI
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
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
    onSaveOrchestrator: (Map<String, Pair<String, String>>, Boolean, Boolean, Boolean) -> Unit,
    onDismiss: () -> Unit,
    initialTab: Int = 0,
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
    var pickingRoleKey by remember { mutableStateOf("") }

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
                role.role to (role.agent to role.accountId.ifBlank { "default" })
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
    LaunchedEffect(orchestratorConfig) {
        val cfg = orchestratorConfig ?: return@LaunchedEffect
        if (!draftDirty || awaitingSaveSync) {
            draftRoles = cfg.roles.associate { role ->
                role.role to (role.agent to role.accountId.ifBlank { "default" })
            }
            draftWorktrees = cfg.worktreeIsolation
            draftPlanApproval = cfg.requirePlanApproval
            draftDeployApproval = cfg.requireDeployApproval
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
            role.role to (role.agent to role.accountId.ifBlank { "default" })
        }.orEmpty()
    }
    val hasUnsavedChanges = orchestratorConfig != null && (
        draftRoles != baselineRoles ||
            draftWorktrees != orchestratorConfig.worktreeIsolation ||
            draftPlanApproval != orchestratorConfig.requirePlanApproval ||
            draftDeployApproval != orchestratorConfig.requireDeployApproval
        )

    ModexBottomSheet(
        title = tr("Agents & Orchestrator", "Agent & Điều phối"),
        leading = { ChatGlyph(ChatIcon.Account, color = palette.accent) },
        trailing = {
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
                    ChatGlyph(
                        ChatIcon.Refresh,
                        description = tr("Refresh agents and roles", "Làm mới agent và vai trò"),
                        color = if (connected) palette.text else palette.subtext.copy(alpha = 0.5f),
                    )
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
                    AgentsOrchestratorTab.AGENTS_AND_ACCOUNTS to tr("Agents & Accounts", "Agent & Tài khoản"),
                    AgentsOrchestratorTab.ORCHESTRATOR to tr("Orchestrator", "Điều phối"),
                ),
                selected = selectedTab,
                onSelect = { tab ->
                    selectedTab = tab
                    if (tab == AgentsOrchestratorTab.ORCHESTRATOR && orchestratorConfig == null && !orchestratorLoading) {
                        onRefreshOrchestrator()
                    }
                },
            )
        }

        Column(
            Modifier
                .fillMaxWidth()
                .heightIn(max = if (selectedTab == AgentsOrchestratorTab.ORCHESTRATOR) 440.dp else 520.dp)
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            when (selectedTab) {
                AgentsOrchestratorTab.AGENTS_AND_ACCOUNTS -> {
                    if (agentAccountsLoading || accountMutatingAgent.isNotBlank()) {
                        LinearProgressIndicator(
                            Modifier.fillMaxWidth(),
                            color = palette.accent,
                            trackColor = palette.surface,
                        )
                    }
                    if (agentAccountsError.isNotBlank()) {
                        SheetErrorBox(agentAccountsError)
                    }
                    if (mergedSummaries.isEmpty() && !agentAccountsLoading) {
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
                    if (orchestratorLoading || orchestratorSaving) {
                        LinearProgressIndicator(
                            Modifier.fillMaxWidth(),
                            color = palette.accent,
                            trackColor = palette.surface,
                        )
                    }
                    if (orchestratorError.isNotBlank()) {
                        SheetErrorBox(orchestratorError)
                    }
                    SheetGroupCard(label = tr("Roles", "Vai trò")) {
                        OrchestratorRoleId.entries.forEachIndexed { idx, roleId ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            val savedRole = orchestratorConfig?.roles?.firstOrNull { it.role == roleId.wireKey }
                            val pair = draftRoles[roleId.wireKey]
                            val agentId = pair?.first ?: savedRole?.agent.orEmpty()
                            val accountId = pair?.second ?: savedRole?.accountId.orEmpty()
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
                            val accountText = when {
                                agentId.isBlank() -> tr("Tap to assign an agent", "Chạm để gán agent")
                                accountMissing -> tr("Assigned account was removed or unavailable", "Tài khoản được gán đã bị xóa hoặc không còn khả dụng")
                                !isReady -> liveSummary?.reason?.ifBlank { null }
                                    ?: savedRole?.reason?.ifBlank { null }
                                    ?: tr("Profile is not signed in", "Hồ sơ này chưa đăng nhập")
                                else -> liveAccount?.label?.ifBlank { null }
                                    ?: liveSummary?.activeAccountLabel?.ifBlank { null }
                                    ?: savedRole?.accountLabel?.ifBlank { null }
                                    ?: accountId.ifBlank { tr("Default", "Mặc định") }
                            }
                            SheetActionRow(
                                leading = {
                                    if (agentId.isNotBlank()) {
                                        AgentLogo(agentId, size = 20.dp)
                                    } else {
                                        ChatGlyph(ChatIcon.Account, color = palette.subtext)
                                    }
                                },
                                title = orchestratorRoleTitle(roleId),
                                subtitle = accountText,
                                value = if (agentId.isNotBlank()) agentLabel else null,
                                accentColor = if (agentId.isNotBlank() && !isReady) palette.warning else null,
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
                    }
                }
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
                    )
                },
                enabled = connected && !orchestratorSaving && hasUnsavedChanges,
                shape = RoundedCornerShape(10.dp),
                colors = ButtonDefaults.buttonColors(
                    containerColor = palette.accent,
                    contentColor = palette.crust,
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
        val currentPair = draftRoles[pickingRole.wireKey]
        val savedRole = orchestratorConfig?.roles?.firstOrNull { it.role == pickingRole.wireKey }
        val currentAgent = currentPair?.first ?: savedRole?.agent.orEmpty()
        val currentAccount = currentPair?.second ?: savedRole?.accountId.orEmpty()
        OrchestratorRolePickerSheet(
            role = pickingRole,
            summaries = mergedSummaries,
            selectedAgent = currentAgent,
            selectedAccountId = currentAccount,
            onSelect = { agentId, accountId ->
                draftRoles = draftRoles + (pickingRole.wireKey to (agentId to accountId))
                draftDirty = true
                pickingRoleKey = ""
            },
            onDismiss = { pickingRoleKey = "" },
        )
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
                Surface(
                    color = badgeColor.copy(alpha = 0.16f),
                    shape = RoundedCornerShape(8.dp),
                    border = BorderStroke(0.5.dp, badgeColor.copy(alpha = 0.4f)),
                ) {
                    Text(
                        badgeText,
                        style = MaterialTheme.typography.labelSmall,
                        fontWeight = FontWeight.SemiBold,
                        color = badgeColor,
                        modifier = Modifier.padding(horizontal = 8.dp, vertical = 4.dp),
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
        Column(
            Modifier
                .fillMaxWidth()
                .heightIn(max = 500.dp)
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (loading || mutating) {
                LinearProgressIndicator(
                    Modifier.fillMaxWidth(),
                    color = palette.accent,
                    trackColor = palette.surface,
                )
            }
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
            if (summary.accounts.isEmpty()) {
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
                                        modifier = Modifier.heightIn(min = 48.dp),
                                    ) {
                                        Text(tr("Sign in", "Đăng nhập"), color = palette.accent)
                                    }
                                }
                                if (opt.removable && !opt.active) {
                                    TextButton(
                                        onClick = { pendingDeleteId = opt.id },
                                        enabled = connected && !mutating,
                                        modifier = Modifier.heightIn(min = 48.dp),
                                    ) {
                                        Text(tr("Remove", "Xóa"), color = palette.danger)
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
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(0.5.dp, palette.hairline),
                    colors = ButtonDefaults.outlinedButtonColors(contentColor = palette.text),
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                ) {
                    Text(tr("Add account profile", "Thêm hồ sơ tài khoản"))
                }
            } else if (summary.agent == OPENCODE_AGENT) {
                OutlinedButton(
                    onClick = { onStartLogin("") },
                    enabled = connected && !mutating,
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(0.5.dp, palette.hairline),
                    colors = ButtonDefaults.outlinedButtonColors(contentColor = palette.text),
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                ) {
                    Text(
                        if (summary.accounts.isEmpty()) tr("Sign in on host", "Đăng nhập trên máy chủ")
                        else tr("Connect another account", "Kết nối tài khoản khác"),
                    )
                }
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
                        Surface(
                            color = palette.mantle,
                            shape = RoundedCornerShape(10.dp),
                            border = BorderStroke(0.5.dp, palette.hairline),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(
                                prompt.userCode,
                                style = MaterialTheme.typography.titleLarge.copy(
                                    fontFamily = FontFamily.Monospace,
                                    fontWeight = FontWeight.Bold,
                                ),
                                color = palette.text,
                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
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
                                onClick = { copyTextToClipboard(context, "Modex code", prompt.userCode, copiedMsg) },
                                shape = RoundedCornerShape(10.dp),
                                border = BorderStroke(0.5.dp, palette.hairline),
                                modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                            ) {
                                Text(tr("Copy code", "Chép mã"), maxLines = 1, overflow = TextOverflow.Ellipsis)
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
                                shape = RoundedCornerShape(10.dp),
                                colors = ButtonDefaults.buttonColors(containerColor = palette.accent, contentColor = palette.crust),
                                modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                            ) {
                                Text(tr("Open page", "Mở trang"), maxLines = 1, overflow = TextOverflow.Ellipsis)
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
                        Surface(
                            color = palette.mantle,
                            shape = RoundedCornerShape(10.dp),
                            border = BorderStroke(0.5.dp, palette.hairline),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(
                                prompt.command,
                                style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                                color = palette.text,
                                modifier = Modifier.padding(10.dp),
                            )
                        }
                    }
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (prompt.command.isNotBlank()) {
                            OutlinedButton(
                                onClick = { copyTextToClipboard(context, "Modex CLI command", prompt.command, copiedMsg) },
                                shape = RoundedCornerShape(10.dp),
                                border = BorderStroke(0.5.dp, palette.hairline),
                                modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                            ) {
                                Text(tr("Copy command", "Chép lệnh"), maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                        TextButton(
                            onClick = { onRefresh(); onDismiss() },
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(tr("Refresh", "Làm mới"), color = palette.accent)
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

@Composable
private fun OrchestratorRolePickerSheet(
    role: OrchestratorRoleId,
    summaries: List<AgentAccountSummary>,
    selectedAgent: String,
    selectedAccountId: String,
    onSelect: (String, String) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    ModexBottomSheet(
        title = orchestratorRoleTitle(role),
        onDismiss = onDismiss,
    ) {
        Text(
            tr(
                "Only installed and signed-in agents can be assigned.",
                "Chỉ những agent đã cài đặt và đăng nhập mới có thể được chọn.",
            ),
            style = MaterialTheme.typography.bodySmall,
            color = palette.subtext,
        )
        SheetGroupCard {
            Column(
                Modifier
                    .fillMaxWidth()
                    .heightIn(max = 420.dp)
                    .verticalScroll(rememberScrollState()),
            ) {
                summaries.forEachIndexed { idx, summary ->
                    if (idx > 0) HorizontalDivider(color = palette.hairline)
                    if (!summary.ready) {
                        SheetActionRow(
                            leading = { AgentLogo(summary.agent, size = 20.dp, tint = palette.subtext.copy(alpha = 0.5f)) },
                            title = summary.label,
                            subtitle = summary.reason.ifBlank {
                                tr("Not installed or signed out on host", "Chưa cài hoặc chưa đăng nhập trên máy chủ")
                            },
                            value = tr("Unavailable", "Không khả dụng"),
                            enabled = false,
                            onClick = {},
                        )
                    } else {
                        val readyAccounts = summary.accounts.filter { it.ready }
                        if (readyAccounts.size <= 1) {
                            val accId = readyAccounts.firstOrNull()?.id
                                ?: summary.activeAccountId.ifBlank { "default" }
                            val accLabel = readyAccounts.firstOrNull()?.label
                                ?: summary.activeAccountLabel
                            SheetActionRow(
                                leading = { AgentLogo(summary.agent, size = 20.dp) },
                                title = summary.label,
                                subtitle = listOfNotNull(
                                    accLabel.ifBlank { null },
                                    summary.authSummary.ifBlank { null },
                                ).joinToString(" · ").ifBlank { tr("Ready", "Sẵn sàng") },
                                selected = selectedAgent == summary.agent,
                                onClick = { onSelect(summary.agent, accId) },
                            )
                        } else {
                            readyAccounts.forEachIndexed { accIdx, acc ->
                                if (accIdx > 0) HorizontalDivider(color = palette.hairline)
                                SheetActionRow(
                                    leading = { AgentLogo(summary.agent, size = 20.dp) },
                                    title = "${summary.label} · ${acc.label}",
                                    subtitle = acc.authSummary.ifBlank { tr("Ready", "Sẵn sàng") },
                                    selected = selectedAgent == summary.agent && selectedAccountId == acc.id,
                                    onClick = { onSelect(summary.agent, acc.id) },
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun SheetErrorBox(message: String) {
    val palette = LocalModexPalette.current
    Surface(
        color = palette.mantle,
        shape = RoundedCornerShape(10.dp),
        border = BorderStroke(0.5.dp, palette.danger.copy(alpha = 0.5f)),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Text(
            message,
            Modifier.padding(12.dp),
            style = MaterialTheme.typography.bodySmall,
            color = palette.danger,
        )
    }
}

@Composable
private fun orchestratorRoleTitle(role: OrchestratorRoleId): String = when (role) {
    OrchestratorRoleId.PLANNER -> tr("Planner / Orchestrator", "Lập kế hoạch / Điều phối")
    OrchestratorRoleId.IMPLEMENTER -> tr("Implementer", "Triển khai")
    OrchestratorRoleId.REVIEWER -> tr("Reviewer", "Đánh giá")
    OrchestratorRoleId.DEPLOYER -> tr("Deployer", "Phát hành")
}

private fun copyTextToClipboard(context: Context, label: String, text: String, toastText: String) {
    val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return
    cm.setPrimaryClip(ClipData.newPlainText(label, text))
    Toast.makeText(context, toastText, Toast.LENGTH_SHORT).show()
}
