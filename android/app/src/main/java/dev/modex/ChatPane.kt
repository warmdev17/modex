package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.flow.distinctUntilChangedBy
import kotlinx.coroutines.launch
import org.json.JSONObject

internal data class TranscriptScrollOverlayState(
    val followLatest: Boolean = true,
    val allowAutoLoadEarlier: Boolean = false,
    val showPreviousPrompt: Boolean = false,
)

internal fun onTranscriptDiffExpanded(
    state: TranscriptScrollOverlayState,
): TranscriptScrollOverlayState = state.copy(
    followLatest = false,
    showPreviousPrompt = false,
)

internal fun reduceTranscriptScrollState(
    state: TranscriptScrollOverlayState,
    inProgress: Boolean,
    wasInProgress: Boolean,
    canScrollForward: Boolean,
    scrolledUp: Boolean,
    scrolledDown: Boolean,
    atTop: Boolean,
    promptJumpActive: Boolean,
): TranscriptScrollOverlayState {
    val activeGesture = inProgress || wasInProgress
    val nextShow = when {
        !canScrollForward -> false
        activeGesture && scrolledUp -> true
        activeGesture && scrolledDown -> false
        else -> state.showPreviousPrompt
    }
    if (promptJumpActive) {
        val nextAllow = if (activeGesture && (scrolledUp || atTop)) true else state.allowAutoLoadEarlier
        return state.copy(
            followLatest = if (inProgress) false else state.followLatest,
            allowAutoLoadEarlier = nextAllow,
            showPreviousPrompt = nextShow,
        )
    }
    return when {
        inProgress -> state.copy(
            followLatest = !canScrollForward,
            allowAutoLoadEarlier = canScrollForward,
            showPreviousPrompt = nextShow,
        )
        wasInProgress -> if (!canScrollForward) {
            TranscriptScrollOverlayState(
                followLatest = true,
                allowAutoLoadEarlier = false,
                showPreviousPrompt = false,
            )
        } else {
            state.copy(
                followLatest = false,
                allowAutoLoadEarlier = true,
                showPreviousPrompt = nextShow,
            )
        }
        else -> state.copy(showPreviousPrompt = nextShow)
    }
}

internal sealed class PreviousPromptTarget {
    data class Local(val index: Int, val entry: ChatEntry) : PreviousPromptTarget()
    data class Remote(val anchor: PromptAnchor) : PreviousPromptTarget()
}

internal fun resolvePreviousPromptTarget(
    displayItems: List<TranscriptDisplayItem>,
    firstVisibleItemIndex: Int,
    headerOffset: Int,
    remoteAnchor: PromptAnchor?,
    hasOlderHistory: Boolean = true,
): PreviousPromptTarget? {
    val first = (firstVisibleItemIndex - headerOffset).coerceIn(0, displayItems.size)
    if ((displayItems.getOrNull(first) as? TranscriptDisplayItem.Entry)?.entry?.role == "You") return null
    val localIndex = (first - 1 downTo 0).firstOrNull {
        (displayItems[it] as? TranscriptDisplayItem.Entry)?.entry?.role == "You"
    }
    if (localIndex != null) {
        return PreviousPromptTarget.Local(localIndex, (displayItems[localIndex] as TranscriptDisplayItem.Entry).entry)
    }
    val anchor = remoteAnchor?.takeIf { hasOlderHistory && it.cursor.isNotBlank() } ?: return null
    if (anchor.id.isNotBlank() && displayItems.any { it is TranscriptDisplayItem.Entry && it.entry.id == anchor.id }) {
        return null
    }
    return PreviousPromptTarget.Remote(anchor)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ChatPane(
    modifier: Modifier,
    selected: String,
    activeDraftThread: String,
    connected: Boolean,
    canSwitch: Boolean,
    historyLoading: Boolean,
    olderHistoryLoading: Boolean,
    hasOlderHistory: Boolean,
    error: String,
    busy: Boolean,
    stopping: Boolean,
    steerSending: Boolean,
    activeTurnId: String,
    agentLabel: String,
    activeWorkspace: String,
    displayItems: List<TranscriptDisplayItem>,
    completedWork: ChatEntry?,
    selectedDecisions: List<JSONObject>,
    queuedQuestions: List<JSONObject>,
    answeringDecisionIds: Set<String>,
    activePlan: ChatEntry?,
    planResponding: Boolean,
    replyAsPlan: Boolean,
    loadAttachment: suspend (Attachment) -> java.io.File,
    onOlderHistory: () -> Unit,
    onPreview: (Attachment) -> Unit,
    onPreviewGallery: ((Attachment, List<Attachment>) -> Unit)? = null,
    onOpenFile: (String) -> Unit,
    onEditPrompt: (String) -> Unit,
    onAnswer: (JSONObject, JSONObject) -> Unit,
    onPlanAction: (ChatEntry, String) -> Unit,
    onNewChat: () -> Unit,
    onDismissFocus: () -> Unit,
    checkpointSlot: (@Composable () -> Unit)? = null,
    promptJump: PromptJumpState = PromptJumpState(),
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)? = null,
    orchestratorHandoffEnabled: Boolean = true,
    onRunPlanWithOrchestrator: ((ChatEntry) -> Unit)? = null,
    onForkFromMessage: ((String) -> Unit)? = null,
    diffDisplayMode: DiffDisplayMode = DiffDisplayMode.COMPACT,
    emptyChatAgents: List<ChatAgent> = emptyList(),
    selectedEmptyAgent: String = "",
    onSelectEmptyAgent: ((String) -> Unit)? = null,
    turnActivities: TurnActivityIndex = TurnActivityIndex.EMPTY,
    agentLogMode: AgentLogMode = AgentLogMode.DETAILED,
    onOpenTurnActivity: ((TurnActivityTarget) -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val scope = rememberCoroutineScope()
    val scroll = rememberLazyListState()
    var openAtLatest by remember(activeDraftThread) { mutableStateOf(true) }
    var scrollState by remember(activeDraftThread) { mutableStateOf(TranscriptScrollOverlayState()) }
    var prependAnchorKey by remember(activeDraftThread) { mutableStateOf<String?>(null) }
    var autoScrolling by remember(activeDraftThread) { mutableStateOf(false) }
    var requestingOlder by remember(selected) { mutableStateOf(false) }
    var wasJumped by remember(activeDraftThread) { mutableStateOf(promptJump.active) }
    val displayTurnTargets = remember(displayItems, turnActivities) {
        resolveDisplayTurnTargets(displayItems, turnActivities)
    }

    fun loadEarlier() {
        if (!connected || !hasOlderHistory || historyLoading || olderHistoryLoading || requestingOlder || promptJump.loading) return
        // When index 0 ("history-top") is the first visible item, Compose would keep
        // "history-top" pinned at index 0 after prepending older items. Remember the
        // first visible content key so we restore the reading anchor after prepend.
        prependAnchorKey = if (scroll.firstVisibleItemIndex == 0) {
            scroll.layoutInfo.visibleItemsInfo
                .firstOrNull { it.key != "history-top" }
                ?.key as? String
                ?: displayItems.firstOrNull()?.key
        } else null
        scrollState = scrollState.copy(allowAutoLoadEarlier = false)
        requestingOlder = true
        onOlderHistory()
    }

    LaunchedEffect(activeDraftThread, promptJump.active) {
        if (wasJumped && !promptJump.active) {
            openAtLatest = true
            scrollState = TranscriptScrollOverlayState(followLatest = true, allowAutoLoadEarlier = false, showPreviousPrompt = false)
            prependAnchorKey = null
            requestingOlder = false
        }
        wasJumped = promptJump.active
    }
    LaunchedEffect(activeDraftThread, promptJump.scrollGeneration) {
        if (promptJump.scrollGeneration <= 0 || !promptJump.active) return@LaunchedEffect
        scrollState = scrollState.copy(followLatest = false, allowAutoLoadEarlier = false, showPreviousPrompt = false)
        openAtLatest = false
        prependAnchorKey = null
        requestingOlder = false
        if (displayItems.isEmpty()) return@LaunchedEffect
        autoScrolling = true
        try {
            val targetIdx = promptJump.scrollTargetId
                .takeIf(String::isNotBlank)
                ?.let { targetId ->
                    displayItems.indexOfFirst { it is TranscriptDisplayItem.Entry && it.entry.id == targetId }
                }
                ?.takeIf { it >= 0 }
                ?: 0
            val targetHeaderOffset = if (hasOlderHistory) 1 else 0
            scroll.scrollToItem(targetIdx + targetHeaderOffset)
        } finally {
            autoScrolling = false
        }
    }
    LaunchedEffect(selected, connected, hasOlderHistory, historyLoading, olderHistoryLoading, promptJump.loading, error, displayItems.size) {
        if (connected && hasOlderHistory && !historyLoading && !olderHistoryLoading && !promptJump.loading && error.isBlank()) {
            snapshotFlow {
                shouldAutoLoadEarlier(
                    totalItemsCount = scroll.layoutInfo.totalItemsCount,
                    firstVisibleItemIndex = scroll.firstVisibleItemIndex,
                    displayItemsEmpty = displayItems.isEmpty(),
                    openAtLatest = openAtLatest,
                    followLatest = scrollState.followLatest,
                    allowAutoLoadEarlier = scrollState.allowAutoLoadEarlier,
                    requestingOlder = requestingOlder,
                )
            }.collect { nearTop -> if (nearTop) loadEarlier() }
        }
    }
    LaunchedEffect(olderHistoryLoading, displayItems.size, error, hasOlderHistory) {
        if (!olderHistoryLoading) {
            val pendingAnchor = prependAnchorKey
            prependAnchorKey = null
            val target = if (error.isBlank() && scroll.firstVisibleItemIndex == 0) {
                resolvePrependAnchorTarget(displayItems, pendingAnchor, hasOlderHistory)
            } else null
            if (target != null) {
                autoScrolling = true
                try {
                    scroll.scrollToItem(target)
                } finally {
                    autoScrolling = false
                }
            }
            withFrameNanos { }
            requestingOlder = false
        }
    }
    LaunchedEffect(selected, promptJump.active) {
        var prevIndex = scroll.firstVisibleItemIndex
        var prevOffset = scroll.firstVisibleItemScrollOffset
        var wasInProgress = false
        snapshotFlow {
            if (autoScrolling) null else Triple(
                scroll.isScrollInProgress,
                scroll.canScrollForward,
                scroll.firstVisibleItemIndex to scroll.firstVisibleItemScrollOffset,
            )
        }.collect { gesture ->
            if (gesture == null) {
                prevIndex = scroll.firstVisibleItemIndex
                prevOffset = scroll.firstVisibleItemScrollOffset
                wasInProgress = false
                return@collect
            }
            val (inProgress, canForward, pos) = gesture
            val (curIndex, curOffset) = pos
            val scrolledUp = curIndex < prevIndex || (curIndex == prevIndex && curOffset < prevOffset)
            val scrolledDown = curIndex > prevIndex || (curIndex == prevIndex && curOffset > prevOffset)
            scrollState = reduceTranscriptScrollState(
                state = scrollState,
                inProgress = inProgress,
                wasInProgress = wasInProgress,
                canScrollForward = canForward,
                scrolledUp = scrolledUp,
                scrolledDown = scrolledDown,
                atTop = curIndex == 0,
                promptJumpActive = promptJump.active,
            )
            prevIndex = curIndex
            prevOffset = curOffset
            wasInProgress = inProgress
        }
    }
    LaunchedEffect(selected, historyLoading, olderHistoryLoading, requestingOlder, promptJump.active) {
        if (promptJump.active) return@LaunchedEffect
        if (historyLoading) {
            openAtLatest = true
            scrollState = TranscriptScrollOverlayState(followLatest = true, allowAutoLoadEarlier = false, showPreviousPrompt = false)
            prependAnchorKey = null
            return@LaunchedEffect
        }
        if (olderHistoryLoading || requestingOlder) return@LaunchedEffect
        snapshotFlow { Triple(scroll.layoutInfo, scrollState.followLatest, scroll.isScrollInProgress) }
            .distinctUntilChangedBy { (layout, following, scrolling) ->
                Triple(
                    layout.totalItemsCount to layout.viewportSize,
                    layout.visibleItemsInfo.map { Triple(it.index, it.offset, it.size) },
                    following to scrolling,
                )
            }
            .collect { (layout, following, scrolling) ->
                if ((openAtLatest || following) && !scrolling && layout.totalItemsCount > 0 &&
                    (openAtLatest || scroll.canScrollForward)) {
                    autoScrolling = true
                    try {
                        scroll.scrollToItem(layout.totalItemsCount - 1)
                        openAtLatest = false
                    } finally {
                        autoScrolling = false
                    }
                }
            }
    }

    Column(modifier) {
        if (!promptJump.active && displayItems.isEmpty() && selectedDecisions.isEmpty() && !hasOlderHistory) {
            BoxWithConstraints(
                Modifier.weight(1f).fillMaxWidth().observeQuickTap(onDismissFocus),
            ) {
                Column(
                    Modifier
                        .fillMaxWidth()
                        .heightIn(min = maxHeight)
                        .verticalScroll(rememberScrollState())
                        .padding(horizontal = 28.dp, vertical = 20.dp),
                    verticalArrangement = Arrangement.Center,
                ) {
                    Text(tr("Your workspace.\nWithin reach.", "Workspace của bạn.\nNgay trong tầm tay."), style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.Medium)
                    Text(
                        if (selected.isBlank()) {
                            tr(
                                "Type a message below to start a new chat, or tap New chat to choose options.",
                                "Gõ tin nhắn bên dưới để tự tạo cuộc trò chuyện mới, hoặc bấm Cuộc trò chuyện mới để tùy chỉnh.",
                            )
                        } else {
                            tr("Ask $agentLabel to explore, build or fix something.", "Nhờ $agentLabel tìm hiểu, xây dựng hoặc sửa lỗi.")
                        },
                        color = palette.subtext,
                        style = MaterialTheme.typography.bodyLarge,
                        modifier = Modifier.padding(top = 16.dp),
                    )
                    if (selected.isBlank() && onSelectEmptyAgent != null && emptyChatAgents.count { it.ready } > 1) {
                        FlowRow(
                            modifier = Modifier.fillMaxWidth().padding(top = 18.dp).selectableGroup(),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            emptyChatAgents.filter { it.ready }.forEach { agent ->
                                val isChosen = agent.id == selectedEmptyAgent
                                val agentInteraction = remember(agent.id) { MutableInteractionSource() }
                                val agentPressed by agentInteraction.collectModexPressedAsState(canSwitch)
                                val pillBg = if (isChosen) {
                                    palette.accent.copy(alpha = if (palette.isDark) 0.18f else 0.12f)
                                } else {
                                    palette.mantle
                                }
                                Box(
                                    Modifier
                                        .heightIn(min = 48.dp)
                                        .clickable(
                                            interactionSource = agentInteraction,
                                            indication = null,
                                            enabled = canSwitch,
                                            role = Role.RadioButton,
                                            onClick = { onSelectEmptyAgent(agent.id) },
                                        )
                                        .semantics { this.selected = isChosen },
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Surface(
                                        shape = CircleShape,
                                        color = if (agentPressed && canSwitch) pressedContainerColor(pillBg, palette) else pillBg,
                                        border = BorderStroke(
                                            0.5.dp,
                                            if (isChosen) palette.accent.copy(alpha = 0.55f) else softHairline(palette),
                                        ),
                                        modifier = Modifier.heightIn(min = 38.dp),
                                    ) {
                                        Row(
                                            Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                                        ) {
                                            AgentLogo(agent.id, size = 16.dp)
                                            Text(
                                                agent.label,
                                                style = MaterialTheme.typography.labelMedium,
                                                fontWeight = if (isChosen) FontWeight.SemiBold else FontWeight.Medium,
                                                color = if (isChosen) palette.accent else palette.text,
                                                maxLines = 1,
                                                softWrap = false,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }
                    if (selected.isBlank()) Button(
                        onClick = onNewChat,
                        enabled = canSwitch,
                        colors = ButtonDefaults.buttonColors(containerColor = palette.accent, contentColor = palette.onAccent),
                        contentPadding = PaddingValues(horizontal = 18.dp, vertical = 12.dp),
                        modifier = Modifier.padding(top = 16.dp).heightIn(min = 48.dp),
                    ) { Text(tr("New chat", "Cuộc trò chuyện mới"), maxLines = 1, softWrap = false) }
                }
            }
        } else Box(Modifier.weight(1f).fillMaxWidth().observeQuickTap(onDismissFocus)) {
            LazyColumn(
                state = scroll,
                modifier = Modifier.fillMaxSize(),
                contentPadding = PaddingValues(start = 18.dp, end = 18.dp, top = 16.dp, bottom = 24.dp),
                verticalArrangement = Arrangement.spacedBy(14.dp),
            ) {
                if (hasOlderHistory) {
                    item(key = "history-top") {
                        Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                            when {
                                olderHistoryLoading -> Row(
                                    Modifier.padding(vertical = 4.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = palette.subtext)
                                    Text(tr("Loading earlier messages…", "Đang tải tin nhắn cũ hơn…"), color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                                }
                                error.isNotBlank() -> TextButton(enabled = connected && !historyLoading && !promptJump.loading, onClick = ::loadEarlier) {
                                    Text(tr("Retry loading earlier messages", "Thử tải lại tin nhắn cũ hơn"))
                                }
                                else -> TextButton(
                                    enabled = connected && !historyLoading && !requestingOlder && !promptJump.loading,
                                    onClick = {
                                        scrollState = scrollState.copy(followLatest = false)
                                        openAtLatest = false
                                        loadEarlier()
                                    },
                                ) {
                                    Text(tr("Load earlier messages", "Tải tin nhắn cũ hơn"), color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                                }
                            }
                        }
                    }
                }
                itemsIndexed(displayItems, key = { _, item -> item.key }) { _, item ->
                    when (item) {
                        is TranscriptDisplayItem.Entry -> {
                            val entry = item.entry
                            val forkAction = if (
                                onForkFromMessage != null &&
                                (entry.role == "Codex" || entry.role == "Assistant") &&
                                entry.nativeMessageId.isNotBlank() &&
                                connected && !busy && !historyLoading && !promptJump.active
                            ) {
                                { onForkFromMessage(entry.nativeMessageId) }
                            } else null
                            ChatTranscriptEntry(
                                entry = entry,
                                showWork = true,
                                loadAttachment = loadAttachment,
                                onPreview = onPreview,
                                onPreviewGallery = onPreviewGallery,
                                onEdit = if (entry.role == "You") ({ onEditPrompt(entry.text) }) else null,
                                onForkFromHere = forkAction,
                                workspace = activeWorkspace,
                                onOpenFile = onOpenFile,
                                onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                                turnTarget = if (entry.role in listOf("You", "command", "web", "file_change")) displayTurnTargets[item.key] else null,
                                agentLogMode = agentLogMode,
                                onOpenTurnActivity = onOpenTurnActivity,
                            )
                        }
                        is TranscriptDisplayItem.ActivityGroup -> {
                            val groupTarget = displayTurnTargets[item.key]
                            ActivityGroupCard(
                                group = item,
                                onExpandGroup = {
                                    scrollState = onTranscriptDiffExpanded(scrollState)
                                    openAtLatest = false
                                },
                                onOpenTurnActivity = groupTarget?.takeIf { agentLogMode != AgentLogMode.HIDDEN }?.let { target ->
                                    onOpenTurnActivity?.let { open -> { open(target) } }
                                },
                            )
                        }
                        is TranscriptDisplayItem.DiffSummary -> {
                            val diffTarget = displayTurnTargets[item.key]
                            TurnDiffSummaryCard(
                                summary = item.summary,
                                workspace = activeWorkspace,
                                defaultExpanded = diffDisplayMode == DiffDisplayMode.EXPANDED,
                                onOpenFile = { path -> onOpenFile(resolveMarkdownFileTarget(path, activeWorkspace) ?: path) },
                                onExpandDiff = {
                                    scrollState = onTranscriptDiffExpanded(scrollState)
                                    openAtLatest = false
                                },
                                onOpenTurnActivity = diffTarget?.takeIf { agentLogMode != AgentLogMode.HIDDEN }?.let { target ->
                                    onOpenTurnActivity?.let { open -> { open(target) } }
                                },
                            )
                        }
                    }
                }
                if (!promptJump.active) {
                    items(selectedDecisions, key = { "decision-${it.optString("decision_id")}" }) { decision ->
                        InlineDecisionCard(decision, decision.optString("decision_id") in answeringDecisionIds, connected) { onAnswer(decision, it) }
                    }
                    items(queuedQuestions, key = { it.getString("decision_id") }) { question ->
                        val canAnswer = connected && !historyLoading && !stopping && !steerSending && (!busy || activeTurnId.isNotBlank())
                        InlineDecisionCard(question, question.getString("decision_id") in answeringDecisionIds, canAnswer) { onAnswer(question, it) }
                    }
                    if (activePlan != null) {
                        item(key = "plan-review-${planKey(activePlan)}") {
                            PlanReviewCard(
                                enabled = connected && !historyLoading,
                                pending = planResponding,
                                antigravity = replyAsPlan,
                                orchestratorHandoffEnabled = orchestratorHandoffEnabled,
                                onRunWithOrchestrator = onRunPlanWithOrchestrator?.let { cb -> { cb(activePlan) } },
                            ) { onPlanAction(activePlan, it) }
                        }
                    }
                }
                item(key = "history-bottom") { Spacer(Modifier.height(1.dp)) }
            }
            ScrollToLatestButton(!historyLoading && !autoScrolling && (promptJump.active || (!openAtLatest && scroll.canScrollForward))) {
                if (promptJump.active) {
                    openAtLatest = true
                    scrollState = TranscriptScrollOverlayState(followLatest = true, allowAutoLoadEarlier = false, showPreviousPrompt = false)
                    prependAnchorKey = null
                    requestingOlder = false
                    promptJump.onReturnToLatest()
                } else {
                    scope.launch {
                        if (autoScrolling) return@launch
                        autoScrolling = true
                        try {
                            scroll.returnToLatest()
                            scrollState = TranscriptScrollOverlayState(followLatest = true, allowAutoLoadEarlier = false, showPreviousPrompt = false)
                        } finally { autoScrolling = false }
                    }
                }
            }
            val headerOffset = if (hasOlderHistory) 1 else 0
            if (selected.isNotBlank() && !historyLoading && !olderHistoryLoading && !openAtLatest && !autoScrolling &&
                scrollState.showPreviousPrompt && ((!scrollState.followLatest && scroll.canScrollForward) || promptJump.active)) {
                val previousPrompt by remember(displayItems, scroll, headerOffset, promptJump.anchor, hasOlderHistory) {
                    derivedStateOf {
                        resolvePreviousPromptTarget(
                            displayItems = displayItems,
                            firstVisibleItemIndex = scroll.firstVisibleItemIndex,
                            headerOffset = headerOffset,
                            remoteAnchor = promptJump.anchor,
                            hasOlderHistory = hasOlderHistory,
                        )
                    }
                }
                previousPrompt?.let { target ->
                    val previousPromptFallback = tr("Previous prompt", "Lời nhắc trước đó")
                    val jumpToPreviousPromptDesc = tr("Jump to previous prompt", "Nhảy tới lời nhắc trước đó")
                    val previewText = when (target) {
                        is PreviousPromptTarget.Local -> remember(target.entry.text) { markdownPlainPreview(target.entry.text) }
                            .ifBlank { target.entry.attachments.firstOrNull()?.name ?: previousPromptFallback }
                        is PreviousPromptTarget.Remote -> remember(target.anchor.preview) { markdownPlainPreview(target.anchor.preview) }
                            .ifBlank { previousPromptFallback }
                    }
                    val remoteLoading = target is PreviousPromptTarget.Remote && promptJump.loading
                    val canTap = when (target) {
                        is PreviousPromptTarget.Local -> true
                        is PreviousPromptTarget.Remote -> connected && !promptJump.loading
                    }
                    Surface(
                        color = if (palette.isDark) palette.surface else palette.base,
                        shape = RoundedCornerShape(10.dp),
                        border = BorderStroke(0.5.dp, softHairline(palette)),
                        shadowElevation = 0.dp,
                        modifier = Modifier.align(Alignment.TopCenter).fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
                    ) {
                        Row(
                            Modifier.fillMaxWidth().heightIn(min = 44.dp)
                                .semantics { contentDescription = jumpToPreviousPromptDesc }
                                .clickable(enabled = canTap, role = Role.Button) {
                                    scrollState = scrollState.copy(showPreviousPrompt = false)
                                    when (target) {
                                        is PreviousPromptTarget.Local -> scope.launch {
                                            if (autoScrolling) return@launch
                                            autoScrolling = true
                                            try {
                                                scroll.scrollToItem(target.index + headerOffset)
                                            } finally {
                                                autoScrolling = false
                                            }
                                        }
                                        is PreviousPromptTarget.Remote -> promptJump.onJump(target.anchor)
                                    }
                                }
                                .padding(horizontal = 12.dp, vertical = 6.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            if (remoteLoading) {
                                CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = palette.accent)
                            } else {
                                Box(Modifier.rotate(180f)) { ChatGlyph(ChatIcon.Down, color = palette.accent) }
                            }
                            Text(previewText, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodySmall, color = palette.text)
                        }
                    }
                }
            }
        }
        checkpointSlot?.invoke()
    }
}
