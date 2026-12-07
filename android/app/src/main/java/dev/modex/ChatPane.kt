package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.flow.distinctUntilChangedBy
import kotlinx.coroutines.launch
import org.json.JSONObject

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
    onOpenFile: (String) -> Unit,
    onEditPrompt: (String) -> Unit,
    onAnswer: (JSONObject, JSONObject) -> Unit,
    onPlanAction: (ChatEntry, String) -> Unit,
    onNewChat: () -> Unit,
    onDismissFocus: () -> Unit,
    checkpointSlot: (@Composable () -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val scope = rememberCoroutineScope()
    val scroll = rememberLazyListState()
    var openAtLatest by remember(activeDraftThread) { mutableStateOf(true) }
    var followLatest by remember(activeDraftThread) { mutableStateOf(true) }
    var allowAutoLoadEarlier by remember(activeDraftThread) { mutableStateOf(false) }
    var prependAnchorKey by remember(activeDraftThread) { mutableStateOf<String?>(null) }
    var autoScrolling by remember(activeDraftThread) { mutableStateOf(false) }
    var requestingOlder by remember(selected) { mutableStateOf(false) }

    fun loadEarlier() {
        if (!connected || !hasOlderHistory || historyLoading || olderHistoryLoading || requestingOlder) return
        // When index 0 ("history-top") is the first visible item, Compose would keep
        // "history-top" pinned at index 0 after prepending older items. Remember the
        // first visible content key so we restore the reading anchor after prepend.
        prependAnchorKey = if (scroll.firstVisibleItemIndex == 0) {
            scroll.layoutInfo.visibleItemsInfo
                .firstOrNull { it.key != "history-top" }
                ?.key as? String
                ?: displayItems.firstOrNull()?.key
        } else null
        allowAutoLoadEarlier = false
        requestingOlder = true
        onOlderHistory()
    }

    LaunchedEffect(selected, connected, hasOlderHistory, historyLoading, olderHistoryLoading, error, displayItems.size) {
        if (connected && hasOlderHistory && !historyLoading && !olderHistoryLoading && error.isBlank()) {
            snapshotFlow {
                shouldAutoLoadEarlier(
                    totalItemsCount = scroll.layoutInfo.totalItemsCount,
                    firstVisibleItemIndex = scroll.firstVisibleItemIndex,
                    displayItemsEmpty = displayItems.isEmpty(),
                    openAtLatest = openAtLatest,
                    followLatest = followLatest,
                    allowAutoLoadEarlier = allowAutoLoadEarlier,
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
    LaunchedEffect(selected) {
        snapshotFlow {
            if (autoScrolling) null else scroll.isScrollInProgress to scroll.canScrollForward
        }.collect { gesture ->
            if (gesture?.first == true) {
                followLatest = !gesture.second
                allowAutoLoadEarlier = gesture.second
            }
        }
    }
    LaunchedEffect(selected, historyLoading, olderHistoryLoading, requestingOlder) {
        if (historyLoading) {
            openAtLatest = true
            followLatest = true
            allowAutoLoadEarlier = false
            prependAnchorKey = null
            return@LaunchedEffect
        }
        if (olderHistoryLoading || requestingOlder) return@LaunchedEffect
        snapshotFlow { Triple(scroll.layoutInfo, followLatest, scroll.isScrollInProgress) }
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
        if (displayItems.isEmpty() && selectedDecisions.isEmpty() && !hasOlderHistory) {
            Column(Modifier.weight(1f).fillMaxWidth().observeQuickTap(onDismissFocus).padding(32.dp), verticalArrangement = Arrangement.Center) {
                Text("Your workspace.\nWithin reach.", style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.Medium)
                Text(
                    if (selected.isBlank()) "Open a conversation from Sessions, or start a new chat." else "Ask $agentLabel to explore, build or fix something.",
                    color = palette.subtext,
                    style = MaterialTheme.typography.bodyLarge,
                    modifier = Modifier.padding(top = 16.dp),
                )
                if (selected.isBlank()) Button(
                    onClick = onNewChat,
                    enabled = canSwitch,
                    shape = RoundedCornerShape(10.dp),
                    colors = ButtonDefaults.buttonColors(containerColor = palette.accent, contentColor = palette.base),
                    modifier = Modifier.padding(top = 12.dp),
                ) { Text("New chat") }
            }
        } else Box(Modifier.weight(1f).fillMaxWidth().observeQuickTap(onDismissFocus)) {
            LazyColumn(
                state = scroll,
                modifier = Modifier.fillMaxSize(),
                contentPadding = PaddingValues(horizontal = 18.dp, vertical = 16.dp),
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
                                    Text("Loading earlier messages…", color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                                }
                                error.isNotBlank() -> TextButton(enabled = connected && !historyLoading, onClick = ::loadEarlier) {
                                    Text("Retry loading earlier messages")
                                }
                                else -> TextButton(
                                    enabled = connected && !historyLoading && !requestingOlder,
                                    onClick = {
                                        followLatest = false
                                        openAtLatest = false
                                        loadEarlier()
                                    },
                                ) {
                                    Text("Load earlier messages", color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                                }
                            }
                        }
                    }
                }
                itemsIndexed(displayItems, key = { _, item -> item.key }) { _, item ->
                    when (item) {
                        is TranscriptDisplayItem.Entry -> {
                            val entry = item.entry
                            ChatTranscriptEntry(
                                entry = entry,
                                showWork = entry !== completedWork,
                                loadAttachment = loadAttachment,
                                onPreview = onPreview,
                                onEdit = if (entry.role == "You") ({ onEditPrompt(entry.text) }) else null,
                                workspace = activeWorkspace,
                                onOpenFile = onOpenFile,
                            )
                        }
                        is TranscriptDisplayItem.DiffSummary -> {
                            TurnDiffSummaryCard(
                                summary = item.summary,
                                workspace = activeWorkspace,
                                onOpenFile = { path -> onOpenFile(resolveMarkdownFileTarget(path, activeWorkspace) ?: path) },
                                onExpandDiff = {
                                    followLatest = false
                                    openAtLatest = false
                                },
                            )
                        }
                    }
                }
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
                        ) { onPlanAction(activePlan, it) }
                    }
                }
                item(key = "history-bottom") { Spacer(Modifier.height(1.dp)) }
            }
            ScrollToLatestButton(!historyLoading && !openAtLatest && !autoScrolling && scroll.canScrollForward) {
                scope.launch {
                    if (autoScrolling) return@launch
                    autoScrolling = true
                    try {
                        scroll.returnToLatest()
                        followLatest = true
                        allowAutoLoadEarlier = false
                    } finally { autoScrolling = false }
                }
            }
            val headerOffset = if (hasOlderHistory) 1 else 0
            if (selected.isNotBlank() && !historyLoading && !olderHistoryLoading && !openAtLatest && !followLatest && !autoScrolling && scroll.canScrollForward) {
                val previousPrompt by remember(displayItems, scroll, headerOffset) {
                    derivedStateOf {
                        val first = (scroll.firstVisibleItemIndex - headerOffset).coerceIn(0, displayItems.size)
                        if ((displayItems.getOrNull(first) as? TranscriptDisplayItem.Entry)?.entry?.role == "You") null
                        else (first - 1 downTo 0).firstOrNull { (displayItems[it] as? TranscriptDisplayItem.Entry)?.entry?.role == "You" }
                    }
                }
                previousPrompt?.let { index ->
                    val entry = (displayItems[index] as TranscriptDisplayItem.Entry).entry
                    val previewText = remember(entry.text) { markdownPlainPreview(entry.text) }
                        .ifBlank { entry.attachments.firstOrNull()?.name ?: "Previous prompt" }
                    Surface(
                        color = palette.mantle,
                        shape = RoundedCornerShape(10.dp),
                        border = BorderStroke(1.dp, palette.hairline),
                        shadowElevation = 4.dp,
                        modifier = Modifier.align(Alignment.TopCenter).fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
                    ) {
                        Row(
                            Modifier.fillMaxWidth().heightIn(min = 44.dp)
                                .semantics { contentDescription = "Jump to previous prompt" }
                                .clickable(role = Role.Button) { scroll.requestScrollToItem(index + headerOffset) }
                                .padding(horizontal = 12.dp, vertical = 6.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Box(Modifier.rotate(180f)) { ChatGlyph(ChatIcon.Down, color = palette.accent) }
                            Text(previewText, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodySmall, color = palette.text)
                        }
                    }
                }
            }
        }
        checkpointSlot?.invoke()
    }
}
