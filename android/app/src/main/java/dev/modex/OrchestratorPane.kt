package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import org.json.JSONObject

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun OrchestratorPane(
    run: OrchestratorRun?,
    loading: Boolean,
    actionBusy: Boolean,
    error: String,
    connected: Boolean,
    decisions: List<JSONObject>,
    answeringDecisionIds: Set<String>,
    onAnswerDecision: (JSONObject, JSONObject) -> Unit,
    onOpenSessions: () -> Unit,
    onRefresh: () -> Unit,
    onOpenConfig: () -> Unit,
    onBackToSourceChat: ((String) -> Unit)?,
    onApproveGate: (action: String, feedback: String) -> Unit,
    onCancelRun: () -> Unit,
    onRetryRun: () -> Unit,
    onCleanupWorktree: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val stepDecisions = remember(run?.steps, decisions) {
        val threadIds = run?.stepThreadIds.orEmpty()
        if (threadIds.isEmpty()) emptyList()
        else decisions.filter { it.optString("thread_id") in threadIds }
    }
    var expandedSteps by remember(run?.id) { mutableStateOf<Set<String>>(emptySet()) }
    var gateFeedback by remember(run?.id, run?.pendingGate?.gate, run?.pendingGate?.promptedAt) { mutableStateOf("") }

    Column(
        Modifier
            .fillMaxSize()
            .semantics { contentDescription = "Orchestrator workflow timeline" },
    ) {
        // Compact 52dp top app bar matching DESIGN.md
        Row(
            Modifier
                .fillMaxWidth()
                .heightIn(min = 52.dp)
                .padding(horizontal = 8.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            val openSessionsDesc = tr("Open sessions", "Mở danh sách phiên")
            val sessionsInteraction = remember { MutableInteractionSource() }
            val sessionsPressed by sessionsInteraction.collectIsPressedAsState()
            Box(
                Modifier
                    .size(48.dp)
                    .clip(CircleShape)
                    .clickable(
                        interactionSource = sessionsInteraction,
                        indication = null,
                        role = Role.Button,
                        onClick = onOpenSessions,
                    )
                    .semantics { contentDescription = openSessionsDesc },
                contentAlignment = Alignment.Center,
            ) {
                Surface(
                    color = if (sessionsPressed) pressedContainerColor(palette.surface, palette) else palette.surface,
                    shape = CircleShape,
                    modifier = Modifier.size(40.dp),
                ) {
                    Box(contentAlignment = Alignment.Center) {
                        ChatGlyph(ChatIcon.Back, color = palette.text)
                    }
                }
            }
            Column(
                Modifier
                    .weight(1f)
                    .padding(horizontal = 8.dp),
            ) {
                Text(
                    run?.title?.ifBlank { run.goal }.orEmpty().ifBlank { tr("Orchestrator", "Điều phối") },
                    style = MaterialTheme.typography.titleMedium,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    run?.let { orchestratorRunStatusLabel(it.status) } ?: tr("Loading workflow…", "Đang tải luồng…"),
                    style = MaterialTheme.typography.labelSmall,
                    color = when (run?.status) {
                        OrchestratorRunStatus.COMPLETED -> palette.accent
                        OrchestratorRunStatus.FAILED -> palette.danger
                        OrchestratorRunStatus.AWAITING_PLAN_APPROVAL -> palette.planAccent
                        OrchestratorRunStatus.AWAITING_DEPLOY_APPROVAL -> palette.accent
                        OrchestratorRunStatus.RUNNING, OrchestratorRunStatus.WAITING_DECISION -> palette.accent
                        else -> palette.subtext
                    },
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (run != null && run.sourceThreadId.isNotBlank() && onBackToSourceChat != null) {
                TextButton(
                    onClick = { onBackToSourceChat(run.sourceThreadId) },
                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                    modifier = Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp),
                ) {
                    Text(tr("Chat", "Đoạn chat"), style = MaterialTheme.typography.labelMedium)
                }
            }
            IconButton(onClick = onRefresh, enabled = connected && !loading) {
                if (loading) CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.accent)
                else ChatGlyph(ChatIcon.Refresh, tr("Refresh", "Làm mới"), color = palette.subtext)
            }
            IconButton(onClick = onOpenConfig, enabled = connected) {
                ChatGlyph(ChatIcon.Settings, tr("Roles & accounts", "Vai & tài khoản"), color = palette.subtext)
            }
        }
        HorizontalDivider(color = palette.hairline)

        if (run == null) {
            Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
                if (loading) {
                    CircularProgressIndicator(color = palette.accent)
                } else {
                    Text(
                        tr("Select an Orchestrator run from Sessions.", "Hãy chọn một phiên Điều phối từ danh sách phiên."),
                        style = MaterialTheme.typography.bodyMedium,
                        color = palette.subtext,
                    )
                }
            }
            return@Column
        }

        if (error.isNotBlank() || run.error.isNotBlank()) {
            Surface(
                color = MaterialTheme.colorScheme.errorContainer,
                shape = RoundedCornerShape(10.dp),
                modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
            ) {
                SelectionContainer {
                    Text(
                        error.ifBlank { run.error },
                        Modifier.padding(12.dp),
                        style = MaterialTheme.typography.bodySmall,
                    )
                }
            }
        }

        LazyColumn(
            Modifier.weight(1f).fillMaxWidth(),
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            item(key = "header-meta") {
                Surface(
                    color = palette.mantle,
                    shape = RoundedCornerShape(12.dp),
                    border = BorderStroke(0.5.dp, palette.hairline),
                ) {
                    Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(
                            run.goal,
                            style = MaterialTheme.typography.bodyMedium,
                            color = palette.text,
                        )
                        FlowRow(
                            Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            val wsShort = run.workspace.substringAfterLast('/').ifBlank { run.workspace }
                            if (wsShort.isNotBlank()) {
                                OrchestratorMetaChip(label = wsShort)
                            }
                            if (run.worktreeBranch.isNotBlank()) {
                                OrchestratorMetaChip(label = run.worktreeBranch, accent = true)
                            }
                            if (run.reviewRound > 0) {
                                OrchestratorMetaChip(
                                    label = tr(
                                        "Round ${run.reviewRound}/${run.maxReviewRounds}",
                                        "Vòng ${run.reviewRound}/${run.maxReviewRounds}",
                                    ),
                                )
                            }
                            if (run.entryMode == "handoff") {
                                OrchestratorMetaChip(
                                    label = tr(
                                        "From ${formatRuntimeLabel(run.sourceAgent)}",
                                        "Từ ${formatRuntimeLabel(run.sourceAgent)}",
                                    ),
                                )
                            }
                        }
                        if (run.worktreeFallbackNote.isNotBlank()) {
                            Text(
                                run.worktreeFallbackNote,
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                        }
                    }
                }
            }

            if (run.status == OrchestratorRunStatus.COMPLETED && run.finalSummary.isNotBlank()) {
                item(key = "final-summary") {
                    Surface(
                        color = palette.mantle,
                        shape = RoundedCornerShape(12.dp),
                        border = BorderStroke(1.dp, palette.accent.copy(alpha = 0.45f)),
                    ) {
                        Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text(
                                tr("Delivery Summary", "Tổng kết hoàn tất"),
                                style = MaterialTheme.typography.titleSmall,
                                fontWeight = FontWeight.SemiBold,
                                color = palette.accent,
                            )
                            SelectionContainer {
                                Text(
                                    run.finalSummary,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.text,
                                )
                            }
                        }
                    }
                }
            }

            if (run.isAwaitingApproval && run.pendingGate != null) {
                item(key = "pending-gate-${run.pendingGate.gate}-${run.pendingGate.promptedAt}") {
                    OrchestratorApprovalGateCard(
                        gate = run.pendingGate,
                        feedback = gateFeedback,
                        onFeedbackChange = { gateFeedback = it },
                        busy = actionBusy || !connected,
                        onApprove = { onApproveGate("approve", gateFeedback) },
                        onRevise = { onApproveGate("revise", gateFeedback) },
                        onReject = { onApproveGate("reject", gateFeedback) },
                    )
                }
            }

            items(stepDecisions, key = { "orch-dec-${it.optString("decision_id")}" }) { decision ->
                InlineDecisionCard(
                    decision = decision,
                    responding = decision.optString("decision_id") in answeringDecisionIds,
                    enabled = connected,
                    respond = { payload -> onAnswerDecision(decision, payload) },
                )
            }

            if (run.steps.isEmpty()) {
                item(key = "steps-empty") {
                    Surface(
                        color = palette.mantle,
                        shape = RoundedCornerShape(12.dp),
                        border = BorderStroke(0.5.dp, palette.hairline),
                    ) {
                        Row(
                            Modifier.fillMaxWidth().padding(14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.accent)
                            Text(
                                tr("Starting multi-agent pipeline…", "Đang khởi động dây chuyền đa agent…"),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                        }
                    }
                }
            }

            items(run.steps, key = { it.id }) { step ->
                val isCurrent = step.id == run.currentStepId || step.status == OrchestratorStepStatus.RUNNING || step.status == OrchestratorStepStatus.WAITING_DECISION
                val expanded = step.id in expandedSteps || isCurrent || step.status == OrchestratorStepStatus.FAILED
                OrchestratorStepCard(
                    step = step,
                    expanded = expanded,
                    onToggleExpand = {
                        expandedSteps = if (step.id in expandedSteps) expandedSteps - step.id else expandedSteps + step.id
                    },
                )
            }
        }

        // Pinned operational bar at bottom
        if (run.isActive || run.isTerminal) {
            HorizontalDivider(color = palette.hairline)
            Row(
                Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp, vertical = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(10.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                if (run.isActive) {
                    OutlinedButton(
                        enabled = connected && !actionBusy,
                        onClick = onCancelRun,
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        shape = RoundedCornerShape(10.dp),
                    ) {
                        Text(tr("Stop Orchestrator run", "Dừng phiên Điều phối"), color = palette.danger)
                    }
                } else {
                    if (run.status == OrchestratorRunStatus.FAILED || run.status == OrchestratorRunStatus.CANCELLED) {
                        Button(
                            enabled = connected && !actionBusy,
                            onClick = onRetryRun,
                            modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                            shape = RoundedCornerShape(10.dp),
                        ) {
                            Text(tr("Retry run", "Chạy lại"))
                        }
                    }
                    if (run.worktreePath.isNotBlank()) {
                        OutlinedButton(
                            enabled = connected && !actionBusy,
                            onClick = onCleanupWorktree,
                            modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                            shape = RoundedCornerShape(10.dp),
                        ) {
                            Text(tr("Clean up worktree", "Dọn worktree"))
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun OrchestratorApprovalGateCard(
    gate: OrchestratorPendingGate,
    feedback: String,
    onFeedbackChange: (String) -> Unit,
    busy: Boolean,
    onApprove: () -> Unit,
    onRevise: () -> Unit,
    onReject: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val isPlanGate = gate.gate == "plan_approval"
    val primaryColor = if (isPlanGate) palette.planAccent else palette.accent
    Surface(
        color = palette.mantle,
        shape = RoundedCornerShape(12.dp),
        border = BorderStroke(1.dp, primaryColor.copy(alpha = 0.5f)),
    ) {
        Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                ChatGlyph(if (isPlanGate) ChatIcon.File else ChatIcon.Plugin, color = primaryColor)
                Text(
                    if (isPlanGate) tr("Plan approval required", "Cần duyệt kế hoạch")
                    else tr("Deploy & verification approval", "Cần duyệt kiểm tra / phát hành"),
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = primaryColor,
                    modifier = Modifier.weight(1f),
                )
            }
            if (gate.summary.isNotBlank()) {
                Text(
                    gate.summary,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.text,
                    maxLines = 6,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            ModexTextField(
                label = tr("Revision note (optional)", "Ghi chú chỉnh sửa (tuỳ chọn)"),
                value = feedback,
                onValueChange = onFeedbackChange,
                placeholder = tr("Add feedback if requesting a revision…", "Nhập góp ý nếu muốn agent sửa lại…"),
                singleLine = false,
            )
            Button(
                enabled = !busy,
                onClick = onApprove,
                colors = ButtonDefaults.buttonColors(containerColor = primaryColor, contentColor = palette.mantle),
                shape = RoundedCornerShape(10.dp),
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
            ) {
                Text(tr("Approve & continue", "Duyệt & chạy tiếp"), fontWeight = FontWeight.SemiBold)
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedButton(
                    enabled = !busy,
                    onClick = onRevise,
                    shape = RoundedCornerShape(10.dp),
                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                ) {
                    Text(tr("Request revision", "Yêu cầu sửa"))
                }
                TextButton(
                    enabled = !busy,
                    onClick = onReject,
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    Text(tr("Cancel run", "Hủy"), color = palette.danger)
                }
            }
        }
    }
}

@Composable
private fun OrchestratorStepCard(
    step: OrchestratorRunStep,
    expanded: Boolean,
    onToggleExpand: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectIsPressedAsState()
    val statusColor = when (step.status) {
        OrchestratorStepStatus.COMPLETED -> palette.accent
        OrchestratorStepStatus.FAILED -> palette.danger
        OrchestratorStepStatus.WAITING_DECISION -> palette.accent
        OrchestratorStepStatus.RUNNING -> palette.accent
        else -> palette.subtext
    }
    Surface(
        color = if (pressed) pressedContainerColor(palette.mantle, palette) else palette.mantle,
        shape = RoundedCornerShape(12.dp),
        border = BorderStroke(0.5.dp, if (step.status == OrchestratorStepStatus.RUNNING) palette.accent.copy(alpha = 0.55f) else palette.hairline),
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .clickable(
                interactionSource = interaction,
                indication = null,
                role = Role.Button,
                onClick = onToggleExpand,
            ),
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                AgentLogo(step.agent.ifBlank { CODEX_AGENT }, size = 20.dp)
                Column(Modifier.weight(1f)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(
                            roleDisplayName(step.role),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                        )
                        if (step.round > 1 || step.role == OrchestratorRoleId.IMPLEMENTER.wireKey || step.role == OrchestratorRoleId.REVIEWER.wireKey) {
                            Text(
                                "R${step.round}",
                                style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                color = palette.subtext,
                            )
                        }
                    }
                    Text(
                        buildList {
                            add(step.agentLabel.ifBlank { formatRuntimeLabel(step.agent) })
                            if (step.accountLabel.isNotBlank()) add(step.accountLabel)
                        }.joinToString(" · "),
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.subtext,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (step.verdict.isNotBlank()) {
                    val approved = step.verdict == "approved"
                    OrchestratorMetaChip(
                        label = if (approved) tr("Approved", "Đã duyệt") else tr("Changes requested", "Cần sửa"),
                        accent = approved,
                        danger = !approved,
                    )
                }
                if (step.status == OrchestratorStepStatus.RUNNING) {
                    CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = palette.accent)
                } else {
                    Text(
                        orchestratorStepStatusLabel(step.status),
                        style = MaterialTheme.typography.labelSmall,
                        color = statusColor,
                    )
                }
            }

            if (!expanded && step.summary.isNotBlank()) {
                Text(
                    step.summary,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (expanded) {
                if (step.error.isNotBlank()) {
                    Text(
                        step.error,
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.danger,
                    )
                }
                val contentText = step.output.ifBlank { step.summary }
                if (contentText.isNotBlank()) {
                    SelectionContainer {
                        Text(
                            contentText,
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.text,
                        )
                    }
                } else if (step.status == OrchestratorStepStatus.RUNNING) {
                    Text(
                        tr("Agent is working…", "Agent đang xử lý…"),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
            }
        }
    }
}

@Composable
internal fun orchestratorRunStatusLabel(status: OrchestratorRunStatus): String = when (status) {
    OrchestratorRunStatus.PENDING -> tr("Pending", "Đang chờ")
    OrchestratorRunStatus.RUNNING -> tr("Running", "Đang chạy")
    OrchestratorRunStatus.AWAITING_PLAN_APPROVAL -> tr("Awaiting plan approval", "Chờ duyệt kế hoạch")
    OrchestratorRunStatus.AWAITING_DEPLOY_APPROVAL -> tr("Awaiting deploy approval", "Chờ duyệt phát hành")
    OrchestratorRunStatus.WAITING_DECISION -> tr("Waiting approval", "Chờ xác nhận")
    OrchestratorRunStatus.COMPLETED -> tr("Completed", "Hoàn tất")
    OrchestratorRunStatus.FAILED -> tr("Failed", "Thất bại")
    OrchestratorRunStatus.CANCELLED -> tr("Cancelled", "Đã hủy")
}

@Composable
private fun orchestratorStepStatusLabel(status: OrchestratorStepStatus): String = when (status) {
    OrchestratorStepStatus.PENDING -> tr("Pending", "Chờ")
    OrchestratorStepStatus.RUNNING -> tr("Running", "Đang chạy")
    OrchestratorStepStatus.WAITING_DECISION -> tr("Waiting input", "Chờ duyệt")
    OrchestratorStepStatus.COMPLETED -> tr("Done", "Xong")
    OrchestratorStepStatus.FAILED -> tr("Failed", "Lỗi")
    OrchestratorStepStatus.SKIPPED -> tr("Skipped", "Bỏ qua")
    OrchestratorStepStatus.CANCELLED -> tr("Cancelled", "Đã hủy")
}
