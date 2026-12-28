package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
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
    onSendFollowUp: (message: String, replan: Boolean, onSuccess: () -> Unit) -> Unit = { _, _, _ -> },
    onCleanupWorktree: () -> Unit,
    onDeleteRun: () -> Unit = {},
    onOpenStepConversation: (OrchestratorRunStep) -> Unit = {},
    onOpenFile: ((String) -> Unit)? = null,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)? = null,
    supportsPreview: Boolean = false,
    supportsCheckpoints: Boolean = false,
    supportsGit: Boolean = false,
    previewBadge: String? = null,
    checkpointsCount: Int = 0,
    gitBadge: String? = null,
    activePreviewTunnel: PreviewTunnel? = null,
    previewCodeUpdated: Boolean = false,
    previewSuggestion: PreviewSuggestion? = null,
    restoredBanner: RestoredBanner? = null,
    canUndoRestore: Boolean = false,
    onOpenPreview: () -> Unit = {},
    onClosePreviewTunnel: () -> Unit = {},
    onOpenPreviewSuggestion: (PreviewSuggestion) -> Unit = {},
    onDismissPreviewSuggestion: (Int) -> Unit = {},
    onOpenCheckpoints: () -> Unit = {},
    onOpenGit: () -> Unit = {},
    onUndoRestore: (String) -> Unit = {},
    onDismissRestoredBanner: () -> Unit = {},
) {
    val palette = LocalModexPalette.current
    val appLang = LocalAppLanguage.current
    val listState = rememberLazyListState()
    val stepDecisions = remember(run?.steps, decisions) {
        val threadIds = run?.stepThreadIds.orEmpty()
        if (threadIds.isEmpty()) emptyList()
        else decisions.filter { it.optString("thread_id") in threadIds }
    }
    var expandedSteps by remember(run?.id) { mutableStateOf<Set<String>>(emptySet()) }
    var goalExpanded by remember(run?.id) { mutableStateOf(false) }
    var summaryCollapsed by remember(run?.id) { mutableStateOf(false) }
    var summaryFullExpanded by remember(run?.id) { mutableStateOf(false) }
    var gateFeedback by remember(run?.id, run?.pendingGate?.gate, run?.pendingGate?.promptedAt) { mutableStateOf("") }
    var pendingCancelMode by remember(run?.id) { mutableStateOf<String?>(null) }
    var followUpDraft by remember(run?.id) { mutableStateOf("") }
    var followUpReplan by remember(run?.id) { mutableStateOf(false) }
    var prevStepCount by remember(run?.id) { mutableIntStateOf(run?.steps?.size ?: 0) }
    var prevCompleted by remember(run?.id) { mutableStateOf(run?.status == OrchestratorRunStatus.COMPLETED) }
    val gateKeyNow = if (run?.isAwaitingApproval == true && run.pendingGate != null) {
        "${run.pendingGate.gate}:${run.pendingGate.promptedAt}"
    } else ""
    var prevGateKey by remember(run?.id) { mutableStateOf(gateKeyNow) }
    LaunchedEffect(run?.id, run?.steps?.size, run?.status, gateKeyNow) {
        val count = run?.steps?.size ?: 0
        val completedNow = run?.status == OrchestratorRunStatus.COMPLETED && !run.finalSummary.isBlank()
        if ((completedNow && !prevCompleted) || (gateKeyNow.isNotBlank() && gateKeyNow != prevGateKey)) {
            withFrameNanos { }
            listState.animateScrollToItem(0)
        } else if (run?.isActive == true && count > prevStepCount) {
            withFrameNanos { }
            val total = listState.layoutInfo.totalItemsCount
            if (total > 0) {
                listState.animateScrollToItem(total - 1)
            }
        }
        prevStepCount = count
        prevCompleted = completedNow
        prevGateKey = gateKeyNow
    }

    val hasRunningWork = run?.isActive == true ||
        run?.steps?.any { it.status == OrchestratorStepStatus.RUNNING || it.status == OrchestratorStepStatus.WAITING_DECISION } == true
    var nowMs by remember(run?.id) { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(run?.id, hasRunningWork) {
        while (hasRunningWork) {
            nowMs = System.currentTimeMillis()
            delay(1000L)
        }
    }

    val runStatusColor = orchestratorRunStatusColor(run?.status, palette)
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val bottomInsets = WindowInsets.safeDrawing.union(WindowInsets.ime).only(WindowInsetsSides.Bottom).asPaddingValues().calculateBottomPadding()
    val runElapsedText = remember(run?.createdAt, run?.finishedAt, run?.updatedAt, run?.isTerminal, nowMs) {
        if (run == null || run.createdAt <= 0L) ""
        else if (run.isTerminal) {
            val endMs = run.finishedAt.takeIf { it > run.createdAt } ?: run.updatedAt.takeIf { it > run.createdAt } ?: 0L
            if (endMs > run.createdAt) formatElapsedDuration(endMs - run.createdAt) else ""
        } else if (run.createdAt >= 1_577_836_800_000L && nowMs >= run.createdAt) {
            formatElapsedDuration(nowMs - run.createdAt)
        } else ""
    }

    ModexLiquidGlassScaffold(
        modifier = Modifier.semantics { contentDescription = "Orchestrator workflow timeline" },
        defaultTopClearance = 88.dp,
        defaultBottomClearance = if (run != null && (run.isActive || run.isTerminal)) 76.dp else 0.dp,
        topBar = {
            // Compact 56dp top app bar matching DESIGN.md
            ModexGlassTopBar(applyStatusBarPadding = true, applyHorizontalCutoutPadding = true, showDivider = !glassy) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .heightIn(min = 56.dp)
                        .padding(horizontal = 8.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    val openSessionsDesc = tr("Open sessions", "Mở danh sách phiên")
                    ModexHeaderCircleButton(
                        icon = ChatIcon.Back,
                        description = openSessionsDesc,
                        onClick = onOpenSessions,
                    )
                    Column(
                        Modifier
                            .weight(1f)
                            .padding(horizontal = 8.dp),
                    ) {
                        Text(
                            run?.title?.ifBlank { run.goal }.orEmpty().ifBlank { tr("Orchestrator", "Điều phối") },
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Box(Modifier.size(7.dp).clip(CircleShape).background(runStatusColor))
                            Text(
                                run?.let { orchestratorRunStatusLabel(it.status) } ?: tr("Loading workflow…", "Đang tải luồng…"),
                                style = MaterialTheme.typography.labelSmall,
                                color = runStatusColor,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    IconButton(
                        onClick = onRefresh,
                        enabled = connected && !loading,
                        modifier = Modifier.size(48.dp),
                    ) {
                        if (loading) CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.accent)
                        else ChatGlyph(ChatIcon.Refresh, tr("Refresh", "Làm mới"), color = palette.subtext)
                    }
                    IconButton(
                        onClick = onOpenConfig,
                        enabled = connected,
                        modifier = Modifier.size(48.dp),
                    ) {
                        ChatGlyph(ChatIcon.Settings, tr("Roles & accounts", "Vai & tài khoản"), color = palette.subtext)
                    }
                }
            }
        },
        bottomBar = if (run != null && (run.isActive || run.isTerminal)) {
            {
                ModexGlassBottomBar(
                    applyNavigationBarPadding = true,
                    applyImePadding = true,
                    applyHorizontalCutoutPadding = true,
                    showDivider = !glassy,
                ) {
                    if (run.isActive) {
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 16.dp, vertical = 8.dp),
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            val activeStep = run.steps.firstOrNull {
                                it.role != "user" && (
                                    it.id == run.currentStepId ||
                                        it.status == OrchestratorStepStatus.RUNNING ||
                                        it.status == OrchestratorStepStatus.WAITING_DECISION
                                    )
                            }
                            Column(Modifier.weight(1f)) {
                                Text(
                                    activeStep?.let {
                                        val rSuffix = if (it.round > 1 || it.role == OrchestratorRoleId.IMPLEMENTER.wireKey || it.role == OrchestratorRoleId.REVIEWER.wireKey) {
                                            " R${it.round}"
                                        } else ""
                                        "${roleDisplayName(it.role)}$rSuffix · ${it.agentLabel.ifBlank { formatRuntimeLabel(it.agent) }}"
                                    } ?: orchestratorRunStatusLabel(run.status),
                                    style = MaterialTheme.typography.labelMedium,
                                    fontWeight = FontWeight.Medium,
                                    color = palette.text,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                val activeElapsed = activeStep?.takeIf { it.startedAt > 0L }?.let {
                                    val end = if (it.finishedAt > it.startedAt) it.finishedAt else nowMs
                                    formatElapsedDuration((end - it.startedAt).coerceAtLeast(0L))
                                }.orEmpty().ifBlank { runElapsedText }
                                if (activeElapsed.isNotBlank()) {
                                    Text(
                                        activeElapsed,
                                        style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                        color = palette.subtext,
                                    )
                                }
                            }
                            OutlinedButton(
                                enabled = connected && !actionBusy,
                                onClick = { pendingCancelMode = "stop" },
                                border = if (LocalModexUiStyle.current == ModexUiStyle.BASIC) {
                                    BorderStroke(0.5.dp, palette.danger.copy(alpha = 0.6f))
                                } else null,
                                contentPadding = PaddingValues(horizontal = 18.dp, vertical = 10.dp),
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                ChatGlyph(ChatIcon.Stop, color = palette.danger, glyphSize = 14.dp)
                                Spacer(Modifier.width(6.dp))
                                Text(tr("Stop", "Dừng"), color = palette.danger, fontWeight = FontWeight.SemiBold)
                            }
                        }
                    } else if (run.isTerminal) {
                        Column(
                            Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 12.dp, vertical = 8.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            val canRetry = run.status == OrchestratorRunStatus.FAILED || run.status == OrchestratorRunStatus.CANCELLED
                            val hasWorktree = run.worktreePath.isNotBlank()
                            val actionCount = (if (canRetry) 1 else 0) + (if (hasWorktree) 1 else 0) + 1
                            val fontScale = LocalDensity.current.fontScale
                            BoxWithConstraints(Modifier.fillMaxWidth()) {
                                val stackActions = actionCount > 2 || (actionCount == 2 && (maxWidth < 360.dp || fontScale > 1.15f))
                                @Composable
                                fun retryBtn(btnModifier: Modifier) {
                                    OutlinedButton(
                                        enabled = connected && !actionBusy,
                                        onClick = onRetryRun,
                                        border = if (LocalModexUiStyle.current == ModexUiStyle.BASIC) {
                                            BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.6f))
                                        } else null,
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                                        modifier = btnModifier.heightIn(min = 48.dp),
                                    ) {
                                        Text(
                                            tr("Retry run", "Chạy lại"),
                                            color = palette.accent,
                                            fontWeight = FontWeight.SemiBold,
                                            maxLines = 1,
                                            softWrap = false,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                                @Composable
                                fun cleanupBtn(btnModifier: Modifier) {
                                    OutlinedButton(
                                        enabled = connected && !actionBusy,
                                        onClick = onCleanupWorktree,
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                                        modifier = btnModifier.heightIn(min = 48.dp),
                                    ) {
                                        Text(
                                            tr("Clean up worktree", "Dọn worktree"),
                                            maxLines = 1,
                                            softWrap = false,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                                @Composable
                                fun deleteBtn(btnModifier: Modifier) {
                                    OutlinedButton(
                                        enabled = connected && !actionBusy,
                                        onClick = { pendingCancelMode = "delete_run" },
                                        border = if (LocalModexUiStyle.current == ModexUiStyle.BASIC) {
                                            BorderStroke(0.5.dp, palette.danger.copy(alpha = 0.6f))
                                        } else null,
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                                        modifier = btnModifier.heightIn(min = 48.dp),
                                    ) {
                                        Text(
                                            tr("Delete run", "Xóa phiên"),
                                            color = palette.danger,
                                            fontWeight = FontWeight.SemiBold,
                                            maxLines = 1,
                                            softWrap = false,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                                if (stackActions) {
                                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                        if (canRetry) retryBtn(Modifier.fillMaxWidth())
                                        if (hasWorktree) cleanupBtn(Modifier.fillMaxWidth())
                                        deleteBtn(Modifier.fillMaxWidth())
                                    }
                                } else {
                                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                        if (canRetry) retryBtn(Modifier.weight(1f))
                                        if (hasWorktree) cleanupBtn(Modifier.weight(1f))
                                        deleteBtn(Modifier.weight(1f))
                                    }
                                }
                            }

                            ModexSegmentedControl(
                                options = listOf(
                                    false to tr("Direct", "Làm thẳng"),
                                    true to tr("Re-plan", "Kế hoạch lại"),
                                ),
                                selected = followUpReplan,
                                onSelect = { followUpReplan = it },
                                enabled = connected && !actionBusy,
                                compact = true,
                                selectedAccent = { replan -> if (replan) palette.planAccent else palette.accent },
                            )

                            val canSend = connected && !actionBusy && followUpDraft.trim().isNotEmpty()
                            val sendAccent = if (followUpReplan) palette.planAccent else palette.accent
                            val followUpFieldDesc = tr("Follow-up prompt", "Ô nhập tin nhắn tiếp nối")
                            val sendFollowUpDesc = tr("Send follow-up", "Gửi tin nhắn tiếp nối")
                            val followUpPlaceholder = if (followUpReplan) {
                                tr("Ask Orchestrator (with Planner)…", "Nhắn tiếp & lập kế hoạch lại…")
                            } else {
                                tr("Send follow-up to Orchestrator…", "Nhắn tiếp cho Điều phối…")
                            }
                            val dockShape = RoundedCornerShape(22.dp)
                            Surface(
                                shape = dockShape,
                                color = modexGlassSurfaceColor(palette.mantle, palette, strong = true),
                                border = modexGlassBorder(
                                    palette,
                                    accent = if (followUpDraft.isNotBlank()) sendAccent.copy(alpha = 0.45f) else null,
                                ),
                                modifier = Modifier.fillMaxWidth().blockSidebarSwipe(),
                            ) {
                                Row(
                                    Modifier
                                        .fillMaxWidth()
                                        .modexGlassSheen(dockShape, palette, strong = true)
                                        .padding(start = 14.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Box(
                                        Modifier
                                            .weight(1f)
                                            .heightIn(min = 44.dp)
                                            .padding(vertical = 8.dp),
                                        contentAlignment = Alignment.CenterStart,
                                    ) {
                                        BasicTextField(
                                            value = followUpDraft,
                                            onValueChange = { followUpDraft = it },
                                            enabled = connected && !actionBusy,
                                            maxLines = 4,
                                            textStyle = MaterialTheme.typography.bodyLarge.copy(color = palette.text),
                                            cursorBrush = SolidColor(sendAccent),
                                            modifier = Modifier
                                                .fillMaxWidth()
                                                .semantics { contentDescription = followUpFieldDesc },
                                            decorationBox = { inner ->
                                                Box(Modifier.fillMaxWidth()) {
                                                    if (followUpDraft.isEmpty()) {
                                                        Text(
                                                            followUpPlaceholder,
                                                            style = MaterialTheme.typography.bodyLarge,
                                                            color = palette.subtext,
                                                            maxLines = 1,
                                                            overflow = TextOverflow.Ellipsis,
                                                        )
                                                    }
                                                    inner()
                                                }
                                            },
                                        )
                                    }
                                    IconButton(
                                        enabled = canSend,
                                        onClick = {
                                            val payload = followUpDraft.trim()
                                            if (payload.isNotEmpty()) {
                                                onSendFollowUp(payload, followUpReplan) {
                                                    followUpDraft = ""
                                                }
                                            }
                                        },
                                        modifier = Modifier
                                            .size(48.dp)
                                            .semantics { contentDescription = sendFollowUpDesc },
                                    ) {
                                        Surface(
                                            color = if (canSend) sendAccent else modexGlassSurfaceColor(palette.surface, palette),
                                            shape = CircleShape,
                                            border = if (canSend) modexGlassActionButtonBorder(sendAccent, palette) else modexGlassBorder(palette),
                                            modifier = Modifier.size(38.dp),
                                        ) {
                                            val sendFg = contrastInkFor(sendAccent)
                                            Box(
                                                Modifier.modexGlassSheen(CircleShape, palette, strong = canSend),
                                                contentAlignment = Alignment.Center,
                                            ) {
                                                if (actionBusy) {
                                                    CircularProgressIndicator(
                                                        Modifier.size(18.dp),
                                                        strokeWidth = 2.dp,
                                                        color = sendFg,
                                                    )
                                                } else {
                                                    ChatGlyph(
                                                        ChatIcon.Send,
                                                        color = if (canSend) sendFg else palette.subtext.copy(alpha = 0.5f),
                                                    )
                                                }
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        } else null,
    ) { scaffoldPadding ->
        Box(
            Modifier
                .fillMaxSize()
                .modexSymmetricCutoutHorizontalPadding(),
        ) {
        if (run == null) {
            Box(
                Modifier
                    .fillMaxSize()
                    .padding(top = scaffoldPadding.calculateTopPadding(), bottom = bottomInsets),
                contentAlignment = Alignment.Center,
            ) {
                if (loading) {
                    CircularProgressIndicator(color = palette.accent)
                } else {
                    Text(
                        tr("Select an Orchestrator run from Sessions.", "Hãy chọn một phiên Điều phối từ danh sách phiên."),
                        style = MaterialTheme.typography.bodyMedium,
                        color = palette.subtext,
                        textAlign = TextAlign.Center,
                        modifier = Modifier.padding(horizontal = 24.dp),
                    )
                }
            }
        } else {
        val stages = remember(run.steps, run.status, run.brief.skipPlanner, run.skipDeployer) {
            computePipelineStageStates(run)
        }

        LazyColumn(
            state = listState,
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(
                start = 12.dp,
                end = 12.dp,
                top = scaffoldPadding.calculateTopPadding() + 12.dp,
                bottom = maxOf(scaffoldPadding.calculateBottomPadding(), bottomInsets) + 16.dp,
            ),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (error.isNotBlank() || run.error.isNotBlank()) {
                item(key = "orch-error-banner") {
                    val errShape = RoundedCornerShape(10.dp)
                    Surface(
                        color = modexGlassSurfaceColor(MaterialTheme.colorScheme.errorContainer, palette),
                        shape = errShape,
                        border = modexGlassBorder(palette, accent = palette.danger.copy(alpha = 0.45f)),
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Box(Modifier.modexGlassSheen(errShape, palette)) {
                            SelectionContainer {
                                Text(
                                    error.ifBlank { run.error },
                                    Modifier.padding(12.dp),
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.text,
                                )
                            }
                        }
                    }
                }
            }
            if (supportsPreview && activePreviewTunnel != null) {
                item(key = "orch-preview-active") {
                    PreviewActiveBar(
                        tunnel = activePreviewTunnel,
                        codeUpdated = previewCodeUpdated,
                        onOpen = onOpenPreview,
                        onClose = onClosePreviewTunnel,
                    )
                }
            } else if (supportsPreview && previewSuggestion != null) {
                item(key = "orch-preview-ready") {
                    PreviewReadyCard(
                        suggestion = previewSuggestion,
                        onOpen = { onOpenPreviewSuggestion(previewSuggestion) },
                        onDismiss = { onDismissPreviewSuggestion(previewSuggestion.target.port) },
                    )
                }
            }
            if (supportsCheckpoints && restoredBanner != null) {
                item(key = "orch-checkpoint-restored") {
                    CheckpointRestoredBanner(
                        banner = restoredBanner,
                        canUndo = canUndoRestore,
                        onUndo = onUndoRestore,
                        onDismiss = onDismissRestoredBanner,
                    )
                }
            }
            item(key = "header-meta") {
                val cardShape = RoundedCornerShape(12.dp)
                Surface(
                    color = modexGlassSurfaceColor(palette.mantle, palette),
                    shape = cardShape,
                    border = modexGlassBorder(palette),
                ) {
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .modexGlassSheen(cardShape, palette)
                            .padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        val longGoal = run.goal.length > 160 || run.goal.lines().size > 3
                        Text(
                            run.goal,
                            style = MaterialTheme.typography.bodyMedium,
                            color = palette.text,
                            maxLines = if (longGoal && !goalExpanded) 3 else Int.MAX_VALUE,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (longGoal) {
                            val goalToggleInteraction = remember { MutableInteractionSource() }
                            val goalTogglePressed by goalToggleInteraction.collectModexPressedAsState(true)
                            Box(
                                Modifier
                                    .heightIn(min = 48.dp)
                                    .clip(RoundedCornerShape(8.dp))
                                    .clickable(
                                        interactionSource = goalToggleInteraction,
                                        indication = null,
                                        role = Role.Button,
                                    ) { goalExpanded = !goalExpanded }
                                    .padding(horizontal = 4.dp),
                                contentAlignment = Alignment.CenterStart,
                            ) {
                                Text(
                                    if (goalExpanded) tr("Show less", "Thu gọn") else tr("Show full goal", "Xem đầy đủ"),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = palette.accent,
                                    modifier = Modifier.alpha(if (goalTogglePressed) 0.52f else 1f),
                                )
                            }
                        }

                        OrchestratorProgressRail(stages = stages)

                        FlowRow(
                            Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            val wsShort = run.workspace.substringAfterLast('/').ifBlank { run.workspace }
                            if (wsShort.isNotBlank()) {
                                OrchestratorChip(label = wsShort)
                            }
                            if (run.worktreeBranch.isNotBlank()) {
                                OrchestratorChip(label = run.worktreeBranch, accent = true)
                            }
                            if (run.reviewRound > 0) {
                                OrchestratorChip(
                                    label = tr(
                                        "Round ${run.reviewRound}/${run.maxReviewRounds}",
                                        "Vòng ${run.reviewRound}/${run.maxReviewRounds}",
                                    ),
                                )
                            }
                            if (run.entryMode == "handoff") {
                                OrchestratorChip(
                                    label = tr(
                                        "From ${formatRuntimeLabel(run.sourceAgent)}",
                                        "Từ ${formatRuntimeLabel(run.sourceAgent)}",
                                    ),
                                )
                            }
                            if (runElapsedText.isNotBlank()) {
                                OrchestratorChip(label = runElapsedText)
                            }
                            if (run.tokenUsage.totalTokens > 0L) {
                                val spent = formatCompactTokens(run.tokenUsage.totalTokens, run.tokenUsage.estimated)
                                if (run.softTokenBudget > 0L) {
                                    val capVal = run.softTokenBudget * (run.budgetAlertCount + 1L)
                                    val capText = formatCompactTokens(capVal)
                                    val label = "$spent / $capText tok"
                                    val ratioPct = (run.tokenUsage.totalTokens * 100L) / capVal.coerceAtLeast(1L)
                                    val tint = when {
                                        run.tokenUsage.totalTokens >= capVal -> palette.danger
                                        ratioPct >= 80L -> palette.warning
                                        else -> Color.Unspecified
                                    }
                                    if (tint != Color.Unspecified) {
                                        OrchestratorChip(label = label, tint = tint)
                                    } else {
                                        OrchestratorChip(label = label)
                                    }
                                } else {
                                    val cachePct = run.tokenUsage.cacheHitPercent?.takeIf { it > 0 }
                                    val label = if (cachePct != null) {
                                        tr("$spent tok · $cachePct% cached", "$spent tok · $cachePct% cache")
                                    } else {
                                        "$spent tok"
                                    }
                                    OrchestratorChip(label = label)
                                }
                            }
                        }
                        if (run.worktreeFallbackNote.isNotBlank()) {
                            Text(
                                run.worktreeFallbackNote,
                                style = MaterialTheme.typography.labelSmall,
                                color = palette.subtext,
                            )
                        }
                        if (run.sourceThreadId.isNotBlank() && onBackToSourceChat != null) {
                            Surface(
                                onClick = { onBackToSourceChat(run.sourceThreadId) },
                                color = modexGlassSurfaceColor(palette.surface, palette),
                                shape = CircleShape,
                                border = modexGlassBorder(palette),
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) {
                                Row(
                                    Modifier
                                        .modexGlassSheen(CircleShape, palette)
                                        .padding(horizontal = 14.dp, vertical = 10.dp),
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    ChatGlyph(ChatIcon.Back, color = palette.accent, glyphSize = 16.dp)
                                    Text(
                                        tr("Source chat", "Đoạn chat gốc"),
                                        style = MaterialTheme.typography.labelMedium,
                                        fontWeight = FontWeight.Medium,
                                        color = palette.text,
                                        maxLines = 1,
                                        softWrap = false,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f),
                                    )
                                    ChatGlyph(ChatIcon.Forward, color = palette.subtext, glyphSize = 14.dp)
                                }
                            }
                        }
                        if (supportsPreview || supportsCheckpoints || supportsGit) {
                            val fontScale = LocalDensity.current.fontScale
                            val enabledCount = (if (supportsPreview) 1 else 0) +
                                (if (supportsCheckpoints) 1 else 0) +
                                (if (supportsGit) 1 else 0)
                            BoxWithConstraints(Modifier.fillMaxWidth()) {
                                val stackQuickActions = enabledCount >= 2 &&
                                    maxWidth < 340.dp && fontScale > 1.15f
                                @Composable
                                fun previewQuickBtn(btnModifier: Modifier) {
                                    val liveDesc = tr("Open Live Preview", "Mở xem trước trực tiếp")
                                    val hasLivePort = !previewBadge.isNullOrBlank()
                                    val liveTint = when {
                                        previewCodeUpdated -> palette.success
                                        hasLivePort -> palette.accent
                                        else -> palette.text
                                    }
                                    Surface(
                                        onClick = onOpenPreview,
                                        enabled = connected,
                                        color = modexGlassSurfaceColor(palette.surface, palette),
                                        shape = CircleShape,
                                        border = modexGlassBorder(
                                            palette,
                                            accent = if (previewCodeUpdated) palette.success.copy(alpha = 0.65f) else null,
                                        ),
                                        modifier = btnModifier
                                            .heightIn(min = 48.dp)
                                            .semantics { contentDescription = liveDesc },
                                    ) {
                                        Row(
                                            Modifier
                                                .modexGlassSheen(CircleShape, palette)
                                                .padding(horizontal = 14.dp, vertical = 8.dp),
                                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                        ) {
                                            ChatGlyph(ChatIcon.Preview, color = if (connected) liveTint else palette.subtext, glyphSize = 16.dp)
                                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                                                Text(
                                                    tr("Preview", "Xem thử"),
                                                    style = MaterialTheme.typography.labelMedium,
                                                    fontWeight = FontWeight.Medium,
                                                    color = if (connected) palette.text else palette.subtext,
                                                    maxLines = 1,
                                                    softWrap = false,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                                if (hasLivePort) {
                                                    Text(
                                                        previewBadge!!,
                                                        style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                                        color = palette.success,
                                                        maxLines = 1,
                                                        overflow = TextOverflow.Ellipsis,
                                                    )
                                                }
                                            }
                                        }
                                    }
                                }
                                @Composable
                                fun checkpointsQuickBtn(btnModifier: Modifier) {
                                    val cpDesc = tr("Open Checkpoints", "Mở điểm khôi phục")
                                    Surface(
                                        onClick = onOpenCheckpoints,
                                        enabled = connected,
                                        color = modexGlassSurfaceColor(palette.surface, palette),
                                        shape = CircleShape,
                                        border = modexGlassBorder(palette),
                                        modifier = btnModifier
                                            .heightIn(min = 48.dp)
                                            .semantics { contentDescription = cpDesc },
                                    ) {
                                        Row(
                                            Modifier
                                                .modexGlassSheen(CircleShape, palette)
                                                .padding(horizontal = 14.dp, vertical = 8.dp),
                                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                        ) {
                                            ChatGlyph(ChatIcon.Restore, color = if (connected) palette.accent else palette.subtext, glyphSize = 16.dp)
                                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                                                Text(
                                                    tr("Checkpoints", "Khôi phục"),
                                                    style = MaterialTheme.typography.labelMedium,
                                                    fontWeight = FontWeight.Medium,
                                                    color = if (connected) palette.text else palette.subtext,
                                                    maxLines = 1,
                                                    softWrap = false,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                                if (checkpointsCount > 0) {
                                                    Text(
                                                        tr("$checkpointsCount saved", "Đã lưu $checkpointsCount"),
                                                        style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                                        color = palette.subtext,
                                                        maxLines = 1,
                                                        overflow = TextOverflow.Ellipsis,
                                                    )
                                                }
                                            }
                                        }
                                    }
                                }
                                @Composable
                                fun gitQuickBtn(btnModifier: Modifier) {
                                    val gitDesc = tr("Open Git", "Mở Git")
                                    Surface(
                                        onClick = onOpenGit,
                                        enabled = connected,
                                        color = modexGlassSurfaceColor(palette.surface, palette),
                                        shape = CircleShape,
                                        border = modexGlassBorder(palette),
                                        modifier = btnModifier
                                            .heightIn(min = 48.dp)
                                            .semantics { contentDescription = gitDesc },
                                    ) {
                                        Row(
                                            Modifier
                                                .modexGlassSheen(CircleShape, palette)
                                                .padding(horizontal = 14.dp, vertical = 8.dp),
                                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                        ) {
                                            ChatGlyph(ChatIcon.Fork, color = if (connected) palette.accent else palette.subtext, glyphSize = 16.dp)
                                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                                                Text(
                                                    tr("Git", "Git"),
                                                    style = MaterialTheme.typography.labelMedium,
                                                    fontWeight = FontWeight.Medium,
                                                    color = if (connected) palette.text else palette.subtext,
                                                    maxLines = 1,
                                                    softWrap = false,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                                if (!gitBadge.isNullOrBlank()) {
                                                    Text(
                                                        gitBadge,
                                                        style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                                        color = palette.subtext,
                                                        maxLines = 1,
                                                        overflow = TextOverflow.Ellipsis,
                                                    )
                                                }
                                            }
                                        }
                                    }
                                }
                                if (stackQuickActions) {
                                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                        if (supportsPreview) previewQuickBtn(Modifier.fillMaxWidth())
                                        if (supportsCheckpoints) checkpointsQuickBtn(Modifier.fillMaxWidth())
                                        if (supportsGit) gitQuickBtn(Modifier.fillMaxWidth())
                                    }
                                } else if (enabledCount == 3) {
                                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                        Row(
                                            Modifier.fillMaxWidth(),
                                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                        ) {
                                            previewQuickBtn(Modifier.weight(1f))
                                            checkpointsQuickBtn(Modifier.weight(1f))
                                        }
                                        gitQuickBtn(Modifier.fillMaxWidth())
                                    }
                                } else {
                                    Row(
                                        Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        if (supportsPreview) previewQuickBtn(Modifier.weight(1f))
                                        if (supportsCheckpoints) checkpointsQuickBtn(Modifier.weight(1f))
                                        if (supportsGit) gitQuickBtn(Modifier.weight(1f))
                                    }
                                }
                            }
                        }
                    }
                }
            }

            if (run.status == OrchestratorRunStatus.COMPLETED && run.finalSummary.isNotBlank()) {
                item(key = "final-summary") {
                    OrchestratorDeliverySummaryCard(
                        summary = run.finalSummary,
                        workspace = run.workspace,
                        collapsed = summaryCollapsed,
                        fullExpanded = summaryFullExpanded,
                        onToggleCollapsed = { summaryCollapsed = !summaryCollapsed },
                        onToggleFull = { summaryFullExpanded = !summaryFullExpanded },
                        onOpenFile = onOpenFile,
                        onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                    )
                }
            }

            if (run.isAwaitingApproval && run.pendingGate != null) {
                item(key = "pending-gate-${run.pendingGate.gate}-${run.pendingGate.promptedAt}") {
                    OrchestratorApprovalGateCard(
                        gate = run.pendingGate,
                        planText = run.planText,
                        softTokenBudget = run.softTokenBudget,
                        totalTokens = run.tokenUsage.totalTokens,
                        budgetAlertCount = run.budgetAlertCount,
                        workspace = run.workspace,
                        feedback = gateFeedback,
                        onFeedbackChange = { gateFeedback = it },
                        busy = actionBusy || !connected,
                        onApprove = { onApproveGate("approve", gateFeedback) },
                        onRevise = { onApproveGate("revise", gateFeedback) },
                        onRequestCancel = { pendingCancelMode = "reject_gate" },
                        onOpenFile = onOpenFile,
                        onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                    )
                }
            }

            itemsIndexed(stepDecisions, key = { _, dec -> "orch-dec-${dec.optString("decision_id")}" }) { _, decision ->
                InlineDecisionCard(
                    decision = decision,
                    responding = decision.optString("decision_id") in answeringDecisionIds,
                    enabled = connected,
                    respond = { payload -> onAnswerDecision(decision, payload) },
                )
            }

            if (run.steps.isEmpty()) {
                item(key = "steps-empty") {
                    val emptyShape = RoundedCornerShape(12.dp)
                    Surface(
                        color = modexGlassSurfaceColor(palette.mantle, palette),
                        shape = emptyShape,
                        border = modexGlassBorder(palette),
                    ) {
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .modexGlassSheen(emptyShape, palette)
                                .padding(14.dp),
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

            if (run.steps.isNotEmpty()) {
                val agentStepCount = run.steps.count { it.role != "user" }
                item(key = "pipeline-section-label") {
                    Row(
                        Modifier.fillMaxWidth().padding(top = 4.dp, bottom = 2.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            tr("EXECUTION TIMELINE", "DÒNG THỜI GIAN THỰC THI"),
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.subtext,
                            modifier = Modifier.weight(1f),
                        )
                        if (agentStepCount > 0) {
                            Text(
                                if (agentStepCount == 1) tr("1 step", "1 bước")
                                else tr("$agentStepCount steps", "$agentStepCount bước"),
                                style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                color = palette.subtext,
                            )
                        }
                    }
                }
            }

            itemsIndexed(run.steps, key = { _, step -> step.id }) { index, step ->
                if (step.role == "user") {
                    val followUpMsgDesc = tr("Follow-up message", "Tin nhắn tiếp nối")
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .semantics { contentDescription = followUpMsgDesc },
                        horizontalArrangement = Arrangement.End,
                    ) {
                        val bubbleShape = RoundedCornerShape(14.dp)
                        Surface(
                            color = modexGlassSurfaceColor(palette.surface, palette),
                            shape = bubbleShape,
                            border = modexGlassBorder(palette),
                            modifier = Modifier.fillMaxWidth(0.9f),
                        ) {
                            Column(
                                Modifier
                                    .modexGlassSheen(bubbleShape, palette)
                                    .padding(14.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                MarkdownMessage(
                                    text = step.output.ifBlank { step.summary },
                                    selectable = true,
                                    workspace = run.workspace,
                                    onOpenFile = onOpenFile,
                                    onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                                    inSurfaceBubble = true,
                                )
                                if (step.attachments.isNotEmpty()) {
                                    FlowRow(
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                        verticalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        step.attachments.forEach { att ->
                                            val fileName = att.path.substringAfterLast('/').ifBlank { att.path }
                                            val attShape = RoundedCornerShape(8.dp)
                                            Surface(
                                                onClick = { onOpenFile?.invoke(att.path) },
                                                enabled = onOpenFile != null,
                                                color = modexGlassSurfaceColor(palette.mantle, palette),
                                                shape = attShape,
                                                border = modexGlassBorder(palette),
                                                modifier = Modifier.heightIn(min = 48.dp),
                                            ) {
                                                Row(
                                                    Modifier
                                                        .modexGlassSheen(attShape, palette)
                                                        .padding(horizontal = 10.dp, vertical = 6.dp),
                                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                                    verticalAlignment = Alignment.CenterVertically,
                                                ) {
                                                    ChatGlyph(
                                                        if (att.kind == "image") ChatIcon.Image else ChatIcon.Attach,
                                                        color = palette.accent,
                                                        glyphSize = 14.dp,
                                                    )
                                                    Text(
                                                        fileName,
                                                        style = MaterialTheme.typography.labelSmall,
                                                        color = palette.text,
                                                        maxLines = 1,
                                                        overflow = TextOverflow.Ellipsis,
                                                    )
                                                }
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                } else {
                    val isCurrent = step.id == run.currentStepId ||
                        step.status == OrchestratorStepStatus.RUNNING ||
                        step.status == OrchestratorStepStatus.WAITING_DECISION
                    val expanded = step.id in expandedSteps || isCurrent || step.status == OrchestratorStepStatus.FAILED
                    val hasPrevAgentStep = index > 0 && run.steps[index - 1].role != "user"
                    val hasNextAgentStep = index < run.steps.lastIndex && run.steps[index + 1].role != "user"
                    OrchestratorTimelineStepRow(
                        step = step,
                        isFirst = !hasPrevAgentStep,
                        isLast = !hasNextAgentStep,
                        expanded = expanded,
                        workspace = orchestratorStepFileWorkspace(run, step),
                        nowMs = nowMs,
                        appLang = appLang,
                        onToggleExpand = {
                            expandedSteps = if (step.id in expandedSteps) expandedSteps - step.id else expandedSteps + step.id
                        },
                        onOpenConversation = { onOpenStepConversation(step) },
                        onOpenFile = onOpenFile,
                        onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                    )
                }
            }
        }
        }
        }
    }

    if (pendingCancelMode == "delete_run") {
        ModexAlertDialog(
            onDismissRequest = { pendingCancelMode = null },
            title = { Text(tr("Delete Orchestrator run?", "Xóa phiên Điều phối?")) },
            text = {
                Text(
                    tr(
                        "Permanently remove this Orchestrator run record from history. Its isolated worktree (if any) will also be removed, while your workspace files and source chat remain untouched.",
                        "Xóa vĩnh viễn lịch sử phiên Điều phối này. Worktree cách ly (nếu còn) cũng sẽ bị dọn, còn mã nguồn trong workspace và cuộc trò chuyện gốc vẫn được giữ nguyên.",
                    ),
                )
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        pendingCancelMode = null
                        onDeleteRun()
                    },
                ) {
                    Text(
                        tr("Delete run", "Xóa phiên"),
                        color = palette.danger,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingCancelMode = null }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    } else if (pendingCancelMode != null) {
        ModexAlertDialog(
            onDismissRequest = { pendingCancelMode = null },
            title = { Text(tr("Stop Orchestrator run?", "Dừng phiên Điều phối?")) },
            text = {
                Text(
                    tr(
                        "This interrupts the active agent step and marks the workflow as cancelled. Completed changes in the workspace or worktree are kept.",
                        "Thao tác này sẽ ngắt bước agent đang chạy và đánh dấu phiên là đã hủy. Các thay đổi đã hoàn tất trong workspace hoặc worktree vẫn được giữ lại.",
                    ),
                )
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        val mode = pendingCancelMode
                        pendingCancelMode = null
                        if (mode == "reject_gate") {
                            onApproveGate("reject", gateFeedback)
                        } else {
                            onCancelRun()
                        }
                    },
                ) {
                    Text(
                        tr("Stop run", "Dừng phiên"),
                        color = palette.danger,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingCancelMode = null }) {
                    Text(tr("Keep running", "Tiếp tục chạy"), color = palette.subtext)
                }
            },
        )
    }
}

@Composable
private fun OrchestratorProgressRail(stages: List<Pair<String, OrchestratorStageState>>) {
    val palette = LocalModexPalette.current
    Row(
        Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        stages.forEach { (roleKey, stageState) ->
            val color = when (stageState) {
                OrchestratorStageState.DONE -> palette.success
                OrchestratorStageState.ACTIVE -> palette.accent
                OrchestratorStageState.GATE -> if (roleKey == OrchestratorRoleId.PLANNER.wireKey) palette.planAccent else palette.accent
                OrchestratorStageState.FAILED -> palette.danger
                OrchestratorStageState.PENDING -> palette.surface
            }
            val labelColor = when (stageState) {
                OrchestratorStageState.PENDING -> palette.subtext.copy(alpha = 0.7f)
                else -> color
            }
            Column(
                Modifier.weight(1f),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Box(
                    Modifier
                        .fillMaxWidth()
                        .height(3.dp)
                        .clip(RoundedCornerShape(999.dp))
                        .background(color),
                )
                Text(
                    orchestratorRailStageLabel(roleKey),
                    style = MaterialTheme.typography.labelSmall,
                    color = labelColor,
                    maxLines = 2,
                    textAlign = TextAlign.Center,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

@Composable
private fun OrchestratorDeliverySummaryCard(
    summary: String,
    workspace: String,
    collapsed: Boolean,
    fullExpanded: Boolean,
    onToggleCollapsed: () -> Unit,
    onToggleFull: () -> Unit,
    onOpenFile: ((String) -> Unit)?,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)?,
) {
    val palette = LocalModexPalette.current
    val (previewText, hasMore) = remember(summary) { truncateMarkdownPreview(summary, maxChars = 360) }
    val renderedText = if (fullExpanded) summary else previewText
    val summaryShape = RoundedCornerShape(12.dp)
    Surface(
        color = modexGlassSurfaceColor(palette.mantle, palette),
        shape = summaryShape,
        border = modexGlassBorder(palette, accent = palette.success.copy(alpha = 0.45f)),
    ) {
        Column(Modifier.fillMaxWidth().modexGlassSheen(summaryShape, palette)) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clickable(role = Role.Button, onClick = onToggleCollapsed)
                    .padding(horizontal = 14.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                ChatGlyph(ChatIcon.Check, color = palette.success, glyphSize = 18.dp)
                Text(
                    tr("Delivery Summary", "Tổng kết hoàn tất"),
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.success,
                    modifier = Modifier.weight(1f),
                )
                ChatGlyph(
                    if (collapsed) ChatIcon.ChevronRight else ChatIcon.ChevronDown,
                    description = if (collapsed) tr("Expand summary", "Mở rộng tổng kết") else tr("Collapse summary", "Thu gọn tổng kết"),
                    color = palette.subtext,
                    glyphSize = 16.dp,
                )
            }
            if (!collapsed) {
                HorizontalDivider(color = palette.hairline)
                Column(
                    Modifier.fillMaxWidth().padding(14.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    MarkdownMessage(
                        text = renderedText,
                        selectable = true,
                        workspace = workspace,
                        onOpenFile = onOpenFile,
                        onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                        inSurfaceBubble = false,
                        onMantleCard = true,
                        bodyStyle = MaterialTheme.typography.bodyMedium,
                        compactLists = true,
                    )
                    if (hasMore) {
                        val summaryToggleInteraction = remember { MutableInteractionSource() }
                        val summaryTogglePressed by summaryToggleInteraction.collectModexPressedAsState(true)
                        Box(
                            Modifier
                                .heightIn(min = 48.dp)
                                .clip(RoundedCornerShape(8.dp))
                                .clickable(
                                    interactionSource = summaryToggleInteraction,
                                    indication = null,
                                    role = Role.Button,
                                    onClick = onToggleFull,
                                )
                                .padding(horizontal = 4.dp),
                            contentAlignment = Alignment.CenterStart,
                        ) {
                            Text(
                                if (fullExpanded) tr("Collapse summary", "Thu gọn tổng kết")
                                else tr("View full summary", "Xem toàn bộ tổng kết"),
                                style = MaterialTheme.typography.labelMedium,
                                fontWeight = FontWeight.Medium,
                                color = palette.accent,
                                modifier = Modifier.alpha(if (summaryTogglePressed) 0.52f else 1f),
                            )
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
    planText: String,
    softTokenBudget: Long,
    totalTokens: Long,
    budgetAlertCount: Int,
    workspace: String,
    feedback: String,
    onFeedbackChange: (String) -> Unit,
    busy: Boolean,
    onApprove: () -> Unit,
    onRevise: () -> Unit,
    onRequestCancel: () -> Unit,
    onOpenFile: ((String) -> Unit)?,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)?,
) {
    val palette = LocalModexPalette.current
    val isPlanGate = gate.gate == "plan_approval"
    val isBudgetGate = gate.gate == "budget_approval"
    val primaryColor = when {
        isBudgetGate -> palette.warning
        isPlanGate -> palette.planAccent
        else -> palette.accent
    }
    val rawGateBody = if (isPlanGate) planText.ifBlank { gate.summary } else gate.summary.ifBlank { planText }
    var bodyExpanded by remember(gate.gate, gate.promptedAt) { mutableStateOf(false) }
    val (previewBody, hasMore) = remember(rawGateBody) { truncateMarkdownPreview(rawGateBody, maxChars = 480) }
    val shownBody = if (bodyExpanded) rawGateBody else previewBody

    val gateShape = RoundedCornerShape(12.dp)
    Surface(
        color = modexGlassSurfaceColor(palette.mantle, palette),
        shape = gateShape,
        border = modexGlassBorder(palette, accent = primaryColor.copy(alpha = 0.55f)),
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(gateShape, palette)
                .padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                ChatGlyph(
                    when {
                        isBudgetGate -> ChatIcon.Error
                        isPlanGate -> ChatIcon.File
                        else -> ChatIcon.Plugin
                    },
                    color = primaryColor,
                )
                Text(
                    when {
                        isBudgetGate -> tr("Token budget check", "Kiểm tra ngưỡng token")
                        isPlanGate -> tr("Plan approval required", "Cần duyệt kế hoạch")
                        else -> tr("Deploy & verification approval", "Cần duyệt kiểm tra / phát hành")
                    },
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = primaryColor,
                    modifier = Modifier.weight(1f),
                )
            }
            if (shownBody.isNotBlank()) {
                MarkdownMessage(
                    text = shownBody,
                    selectable = true,
                    workspace = workspace,
                    onOpenFile = onOpenFile,
                    onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                    inSurfaceBubble = false,
                    onMantleCard = true,
                    bodyStyle = MaterialTheme.typography.bodyMedium,
                    compactLists = true,
                )
                if (hasMore) {
                    val planToggleInteraction = remember { MutableInteractionSource() }
                    val planTogglePressed by planToggleInteraction.collectModexPressedAsState(true)
                    Box(
                        Modifier
                            .heightIn(min = 48.dp)
                            .clip(RoundedCornerShape(8.dp))
                            .clickable(
                                interactionSource = planToggleInteraction,
                                indication = null,
                                role = Role.Button,
                            ) { bodyExpanded = !bodyExpanded }
                            .padding(horizontal = 4.dp),
                        contentAlignment = Alignment.CenterStart,
                    ) {
                        Text(
                            if (bodyExpanded) tr("Show less", "Thu gọn")
                            else if (isPlanGate) tr("View full plan", "Xem toàn bộ kế hoạch")
                            else tr("View full details", "Xem chi tiết"),
                            style = MaterialTheme.typography.labelMedium,
                            fontWeight = FontWeight.Medium,
                            color = primaryColor,
                            modifier = Modifier.alpha(if (planTogglePressed) 0.52f else 1f),
                        )
                    }
                }
            }
            if (!isBudgetGate) {
                ModexTextField(
                    label = tr("Revision note (optional)", "Ghi chú chỉnh sửa (tuỳ chọn)"),
                    value = feedback,
                    onValueChange = onFeedbackChange,
                    placeholder = tr("Add feedback if requesting a revision…", "Nhập góp ý nếu muốn agent sửa lại…"),
                    singleLine = false,
                )
            }
            val approveText = if (isBudgetGate) {
                if (softTokenBudget > 0L) {
                    val nextCount = maxOf(budgetAlertCount + 1, (totalTokens / softTokenBudget).toInt())
                    val nextCap = formatCompactTokens(softTokenBudget * (nextCount + 1L))
                    tr("Continue (limit $nextCap)", "Tiếp tục (mức $nextCap)")
                } else {
                    tr("Continue running", "Tiếp tục chạy")
                }
            } else {
                tr("Approve & continue", "Duyệt & chạy tiếp")
            }
            Button(
                enabled = !busy,
                onClick = onApprove,
                colors = ButtonDefaults.buttonColors(containerColor = primaryColor, contentColor = contrastInkFor(primaryColor)),
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
            ) {
                Text(approveText, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            val fontScale = LocalDensity.current.fontScale
            BoxWithConstraints(Modifier.fillMaxWidth()) {
                val stackSecondary = !isBudgetGate && (maxWidth < 340.dp || fontScale > 1.15f)
                @Composable
                fun reviseBtn(btnModifier: Modifier) {
                    OutlinedButton(
                        enabled = !busy,
                        onClick = onRevise,
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                        modifier = btnModifier.heightIn(min = 48.dp),
                    ) {
                        Text(
                            tr("Request revision", "Yêu cầu sửa"),
                            maxLines = 1,
                            softWrap = false,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                @Composable
                fun stopBtn(btnModifier: Modifier) {
                    TextButton(
                        enabled = !busy,
                        onClick = onRequestCancel,
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                        modifier = btnModifier.heightIn(min = 48.dp),
                    ) {
                        Text(
                            tr("Stop run", "Dừng phiên"),
                            color = palette.danger,
                            maxLines = 1,
                            softWrap = false,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                if (stackSecondary) {
                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        reviseBtn(Modifier.fillMaxWidth())
                        stopBtn(Modifier.fillMaxWidth())
                    }
                } else {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (!isBudgetGate) reviseBtn(Modifier.weight(1f))
                        stopBtn(if (isBudgetGate) Modifier.fillMaxWidth() else Modifier)
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun OrchestratorTimelineStepRow(
    step: OrchestratorRunStep,
    isFirst: Boolean,
    isLast: Boolean,
    expanded: Boolean,
    workspace: String,
    nowMs: Long,
    appLang: ResolvedLanguage,
    onToggleExpand: () -> Unit,
    onOpenConversation: () -> Unit,
    onOpenFile: ((String) -> Unit)?,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)?,
) {
    val palette = LocalModexPalette.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState()
    val dotColor = when {
        step.status == OrchestratorStepStatus.FAILED -> palette.danger
        step.status == OrchestratorStepStatus.WAITING_DECISION -> palette.warning
        step.status == OrchestratorStepStatus.RUNNING -> palette.accent
        step.status == OrchestratorStepStatus.COMPLETED && step.verdict == "changes_requested" -> palette.caution
        step.status == OrchestratorStepStatus.COMPLETED -> palette.success
        else -> palette.hairline
    }
    val hairlineColor = palette.hairline

    Box(
        Modifier
            .fillMaxWidth()
            .drawBehind {
                val railX = 7.dp.toPx()
                val nodeY = 26.dp.toPx()
                val stroke = 1.dp.toPx()
                if (!isFirst) {
                    drawLine(
                        color = hairlineColor,
                        start = Offset(railX, 0f),
                        end = Offset(railX, (nodeY - 7.dp.toPx()).coerceAtLeast(0f)),
                        strokeWidth = stroke,
                    )
                }
                if (!isLast) {
                    drawLine(
                        color = hairlineColor,
                        start = Offset(railX, (nodeY + 7.dp.toPx()).coerceAtMost(size.height)),
                        end = Offset(railX, size.height),
                        strokeWidth = stroke,
                    )
                }
            },
    ) {
        // Node dot / live spinner on the vertical timeline rail
        Box(
            Modifier
                .padding(top = 18.dp)
                .size(14.dp),
            contentAlignment = Alignment.Center,
        ) {
            if (step.status == OrchestratorStepStatus.RUNNING) {
                CircularProgressIndicator(
                    Modifier.size(13.dp),
                    strokeWidth = 2.dp,
                    color = palette.accent,
                )
            } else {
                Box(
                    Modifier
                        .size(9.dp)
                        .clip(CircleShape)
                        .background(dotColor),
                )
            }
        }

        val stepShape = RoundedCornerShape(12.dp)
        val stepBaseFill = modexGlassSurfaceColor(palette.mantle, palette)
        Surface(
            color = if (pressed) pressedContainerColor(stepBaseFill, palette) else stepBaseFill,
            shape = stepShape,
            border = modexGlassBorder(
                palette,
                accent = if (step.status == OrchestratorStepStatus.RUNNING) palette.accent.copy(alpha = 0.55f) else null,
            ),
            modifier = Modifier
                .fillMaxWidth()
                .padding(start = 20.dp, bottom = if (isLast) 0.dp else 4.dp),
        ) {
            Column(Modifier.fillMaxWidth().modexGlassSheen(stepShape, palette)) {
                val stepDuration = remember(step.startedAt, step.finishedAt, step.status, nowMs) {
                    if (step.startedAt <= 0L) ""
                    else if (step.status == OrchestratorStepStatus.RUNNING || step.status == OrchestratorStepStatus.WAITING_DECISION) {
                        formatElapsedDuration((nowMs - step.startedAt).coerceAtLeast(0L))
                    } else if (step.finishedAt > step.startedAt) {
                        formatElapsedDuration(step.finishedAt - step.startedAt)
                    } else ""
                }
                val statusText = when (step.status) {
                    OrchestratorStepStatus.RUNNING -> stepDuration.ifBlank { orchestratorStepStatusLabel(step.status) }
                    OrchestratorStepStatus.COMPLETED -> stepDuration.ifBlank { orchestratorStepStatusLabel(step.status) }
                    else -> orchestratorStepStatusLabel(step.status)
                }
                val modelMeta = formatRoleModelSummary(step.model, step.effort, appLang)
                val stepTokMeta = step.usage?.takeIf { it.totalTokens > 0L }?.let {
                    "${formatCompactTokens(it.totalTokens, it.estimated)} tok"
                }.orEmpty()
                val metaLine = buildList {
                    add(step.agentLabel.ifBlank { formatRuntimeLabel(step.agent) })
                    if (modelMeta.isNotBlank()) add(modelMeta)
                    else if (step.accountLabel.isNotBlank()) add(step.accountLabel)
                    if (stepTokMeta.isNotBlank()) add(stepTokMeta)
                }.joinToString(" · ")

                Column(
                    Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clickable(
                            interactionSource = interaction,
                            indication = null,
                            role = Role.Button,
                            onClick = onToggleExpand,
                        )
                        .padding(horizontal = 12.dp, vertical = 10.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        AgentLogo(step.agent.ifBlank { CODEX_AGENT }, size = 20.dp)
                        Row(
                            Modifier.weight(1f),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                roleDisplayName(step.role),
                                style = MaterialTheme.typography.titleSmall,
                                fontWeight = FontWeight.SemiBold,
                                color = palette.text,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                            if (step.round > 1 || step.role == OrchestratorRoleId.IMPLEMENTER.wireKey || step.role == OrchestratorRoleId.REVIEWER.wireKey) {
                                Text(
                                    "R${step.round}",
                                    style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                    color = palette.subtext,
                                    maxLines = 1,
                                    softWrap = false,
                                )
                            }
                        }
                        Text(
                            statusText,
                            style = if (stepDuration.isNotBlank() && (step.status == OrchestratorStepStatus.RUNNING || step.status == OrchestratorStepStatus.COMPLETED)) {
                                MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace)
                            } else {
                                MaterialTheme.typography.labelSmall
                            },
                            color = dotColor.takeIf { step.status != OrchestratorStepStatus.PENDING } ?: palette.subtext,
                            maxLines = 1,
                            softWrap = false,
                        )
                        ChatGlyph(
                            if (expanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight,
                            color = palette.subtext,
                            glyphSize = 14.dp,
                        )
                    }
                    Text(
                        metaLine,
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.subtext,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.fillMaxWidth().padding(start = 30.dp),
                    )
                    if (step.verdict.isNotBlank() || step.reusedThread) {
                        FlowRow(
                            modifier = Modifier.fillMaxWidth().padding(start = 30.dp, top = 2.dp),
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            if (step.verdict.isNotBlank()) {
                                val approved = step.verdict == "approved"
                                val verdictTint = if (approved) palette.success else palette.caution
                                OrchestratorChip(
                                    label = if (approved) tr("Approved", "Đã duyệt") else tr("Changes requested", "Cần sửa"),
                                    tint = verdictTint,
                                )
                            }
                            if (step.reusedThread) {
                                OrchestratorChip(
                                    label = tr("Warm", "Cache"),
                                    tint = palette.success,
                                )
                            }
                        }
                    }
                    if (!expanded) {
                        val previewText = remember(step.summary, step.output) {
                            stripMarkdownForPreview(step.summary.ifBlank { step.output })
                        }
                        if (previewText.isNotBlank()) {
                            Text(
                                previewText,
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .padding(top = 2.dp),
                            )
                        }
                    }
                }

                if (expanded) {
                    HorizontalDivider(color = palette.hairline)
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        val stepUsageLine = step.usage?.takeIf { it.totalTokens > 0L }?.let {
                            formatStepUsageBreakdownLine(it, appLang)
                        }.orEmpty()
                        if (stepUsageLine.isNotBlank()) {
                            Text(
                                stepUsageLine,
                                style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                color = palette.subtext,
                            )
                        }
                        if (step.error.isNotBlank()) {
                            SelectionContainer {
                                Text(
                                    step.error,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.danger,
                                )
                            }
                        }
                        val contentText = step.output.ifBlank { step.summary }
                        if (contentText.isNotBlank()) {
                            MarkdownMessage(
                                text = contentText,
                                selectable = true,
                                workspace = workspace,
                                onOpenFile = onOpenFile,
                                onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                                inSurfaceBubble = false,
                                onMantleCard = true,
                                bodyStyle = MaterialTheme.typography.bodyMedium,
                                compactLists = true,
                            )
                        } else if (step.status == OrchestratorStepStatus.RUNNING) {
                            Text(
                                tr("Agent is working…", "Agent đang xử lý…"),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                        }
                        if (step.threadId.isNotBlank()) {
                            val isLive = step.status == OrchestratorStepStatus.RUNNING ||
                                step.status == OrchestratorStepStatus.WAITING_DECISION
                            OutlinedButton(
                                onClick = onOpenConversation,
                                border = if (LocalModexUiStyle.current == ModexUiStyle.BASIC) {
                                    BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.45f))
                                } else null,
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) {
                                Text(
                                    if (isLive) tr("Live view", "Xem trực tiếp")
                                    else tr("View full conversation", "Xem hội thoại đầy đủ"),
                                    color = palette.accent,
                                    style = MaterialTheme.typography.labelLarge,
                                    fontWeight = FontWeight.Medium,
                                )
                                Spacer(Modifier.width(6.dp))
                                ChatGlyph(ChatIcon.Forward, color = palette.accent, glyphSize = 15.dp)
                            }
                        }
                    }
                }
            }
        }
    }
}

private fun orchestratorRunStatusColor(status: OrchestratorRunStatus?, palette: ModexPalette): Color = when (status) {
    OrchestratorRunStatus.COMPLETED -> palette.success
    OrchestratorRunStatus.FAILED -> palette.danger
    OrchestratorRunStatus.AWAITING_PLAN_APPROVAL -> palette.planAccent
    OrchestratorRunStatus.AWAITING_DEPLOY_APPROVAL -> palette.accent
    OrchestratorRunStatus.AWAITING_BUDGET_APPROVAL -> palette.warning
    OrchestratorRunStatus.WAITING_DECISION -> palette.warning
    OrchestratorRunStatus.RUNNING -> palette.accent
    else -> palette.subtext
}

private fun formatStepUsageBreakdownLine(usage: OrchestratorTokenUsage, lang: ResolvedLanguage): String {
    if (usage.totalTokens <= 0L) return ""
    if (usage.estimated) {
        return "${formatCompactTokens(usage.totalTokens, estimated = true)} ctx Δ"
    }
    val parts = mutableListOf<String>()
    if (usage.inputTokens > 0L) {
        parts += "In ${formatCompactTokens(usage.inputTokens)}"
    }
    if (usage.cachedInputTokens > 0L) {
        val pct = usage.cacheHitPercent?.let { " ($it%)" }.orEmpty()
        val label = if (lang == ResolvedLanguage.VI) "Cache" else "Cached"
        parts += "$label ${formatCompactTokens(usage.cachedInputTokens)}$pct"
    }
    if (usage.outputTokens > 0L) {
        parts += "Out ${formatCompactTokens(usage.outputTokens)}"
    }
    if (parts.isEmpty()) {
        parts += "${formatCompactTokens(usage.totalTokens)} tok"
    }
    return parts.joinToString(" · ")
}

@Composable
private fun orchestratorRailStageLabel(roleKey: String): String = when (roleKey) {
    OrchestratorRoleId.PLANNER.wireKey -> tr("Plan", "Kế hoạch")
    OrchestratorRoleId.IMPLEMENTER.wireKey -> tr("Build", "Triển khai")
    OrchestratorRoleId.REVIEWER.wireKey -> tr("Review", "Đánh giá")
    OrchestratorRoleId.DEPLOYER.wireKey -> tr("Deploy", "Phát hành")
    else -> roleDisplayName(roleKey)
}

@Composable
internal fun orchestratorRunStatusLabel(status: OrchestratorRunStatus): String = when (status) {
    OrchestratorRunStatus.PENDING -> tr("Pending", "Đang chờ")
    OrchestratorRunStatus.RUNNING -> tr("Running", "Đang chạy")
    OrchestratorRunStatus.AWAITING_PLAN_APPROVAL -> tr("Awaiting plan approval", "Chờ duyệt kế hoạch")
    OrchestratorRunStatus.AWAITING_DEPLOY_APPROVAL -> tr("Awaiting deploy approval", "Chờ duyệt phát hành")
    OrchestratorRunStatus.AWAITING_BUDGET_APPROVAL -> tr("Budget check", "Chạm ngưỡng token")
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
