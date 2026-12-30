package dev.modex

import androidx.compose.animation.EnterTransition
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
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
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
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

internal data class PreviousPromptScrollDecision(
    val accumulatedPx: Int,
    val scrolledUp: Boolean,
    val scrolledDown: Boolean,
)

internal fun computeReversedScrollDeltaPx(
    prevIndex: Int,
    prevOffset: Int,
    prevItemSize: Int,
    curIndex: Int,
    curOffset: Int,
    curItemSize: Int,
    fallbackJumpPx: Int,
): Int {
    val safeFallback = fallbackJumpPx.coerceAtLeast(1)
    return when {
        curIndex == prevIndex -> curOffset - prevOffset
        curIndex == prevIndex + 1 ->
            if (prevItemSize > 0) ((prevItemSize - prevOffset).coerceAtLeast(0) + curOffset).coerceAtLeast(1) else safeFallback
        curIndex == prevIndex - 1 ->
            if (curItemSize > 0) -(((curItemSize - curOffset).coerceAtLeast(0) + prevOffset).coerceAtLeast(1)) else -safeFallback
        curIndex > prevIndex + 1 -> safeFallback
        else -> -safeFallback
    }
}

internal fun advancePreviousPromptScrollHysteresis(
    currentlyShown: Boolean,
    accumulatedPx: Int,
    deltaPx: Int,
    showUpThresholdPx: Int,
    hideDownThresholdPx: Int,
): PreviousPromptScrollDecision {
    if (deltaPx == 0) {
        return PreviousPromptScrollDecision(accumulatedPx, scrolledUp = false, scrolledDown = false)
    }
    if (!currentlyShown) {
        val next = (accumulatedPx.coerceAtLeast(0) + deltaPx).coerceAtLeast(0)
        return if (next >= showUpThresholdPx.coerceAtLeast(1)) {
            PreviousPromptScrollDecision(accumulatedPx = 0, scrolledUp = true, scrolledDown = false)
        } else {
            PreviousPromptScrollDecision(accumulatedPx = next, scrolledUp = false, scrolledDown = false)
        }
    }
    val next = (accumulatedPx.coerceAtMost(0) + deltaPx).coerceAtMost(0)
    return if (next <= -hideDownThresholdPx.coerceAtLeast(1)) {
        PreviousPromptScrollDecision(accumulatedPx = 0, scrolledUp = false, scrolledDown = true)
    } else {
        PreviousPromptScrollDecision(accumulatedPx = next, scrolledUp = false, scrolledDown = false)
    }
}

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
    promptIndex: List<PromptIndexEntry> = emptyList(),
): PreviousPromptTarget? {
    val first = (firstVisibleItemIndex - headerOffset).coerceIn(0, displayItems.size)
    if ((displayItems.getOrNull(first) as? TranscriptDisplayItem.Entry)?.entry?.role == "You") return null
    val localIndex = (first - 1 downTo 0).firstOrNull {
        (displayItems[it] as? TranscriptDisplayItem.Entry)?.entry?.role == "You"
    }
    if (localIndex != null) {
        return PreviousPromptTarget.Local(localIndex, (displayItems[localIndex] as TranscriptDisplayItem.Entry).entry)
    }
    val anchor = remoteAnchor?.takeIf { hasOlderHistory && it.cursor.isNotBlank() }
    if (anchor != null && (anchor.id.isBlank() || displayItems.none { it is TranscriptDisplayItem.Entry && it.entry.id == anchor.id })) {
        return PreviousPromptTarget.Remote(anchor)
    }
    if (promptIndex.isNotEmpty()) {
        val loadedIds = displayItems.mapNotNullTo(mutableSetOf()) {
            (it as? TranscriptDisplayItem.Entry)?.entry?.takeIf { e -> e.role == "You" && e.id.isNotBlank() }?.id
        }
        var firstLoadedIdx = promptIndex.indexOfFirst { it.id in loadedIds }
        if (firstLoadedIdx < 0) {
            val loadedTurnIds = displayItems.mapNotNullTo(mutableSetOf()) { item ->
                when (item) {
                    is TranscriptDisplayItem.Entry -> item.entry.turnId.takeIf(String::isNotBlank)
                    is TranscriptDisplayItem.TurnSummary -> item.turnId.takeIf(String::isNotBlank)
                    else -> null
                }
            }
            firstLoadedIdx = promptIndex.indexOfFirst { it.turnId in loadedTurnIds }
        }
        if (firstLoadedIdx > 0) {
            val prev = promptIndex[firstLoadedIdx - 1]
            if (prev.cursor.isNotBlank()) {
                return PreviousPromptTarget.Remote(PromptAnchor(id = prev.id, preview = prev.preview, cursor = prev.cursor))
            }
        }
    }
    return null
}

internal fun computeScrollToLatestVisible(
    currentlyVisible: Boolean,
    historyLoading: Boolean,
    autoScrolling: Boolean,
    promptJumpActive: Boolean,
    openAtLatest: Boolean,
    firstVisibleItemIndex: Int,
    firstVisibleItemScrollOffset: Int,
    showThresholdPx: Int,
    hideThresholdPx: Int,
): Boolean {
    if (historyLoading || autoScrolling) return false
    if (promptJumpActive) return true
    if (openAtLatest) return false
    if (firstVisibleItemIndex > 0 || firstVisibleItemScrollOffset > showThresholdPx) return true
    if (firstVisibleItemIndex == 0 && firstVisibleItemScrollOffset <= hideThresholdPx) return false
    return currentlyVisible
}

internal fun shouldShowTranscriptLoadingScreen(
    historyLoading: Boolean,
    olderHistoryLoading: Boolean,
    hasOlderHistory: Boolean,
    connecting: Boolean,
    reconnecting: Boolean,
    hasTargetThread: Boolean,
    displayItemsEmpty: Boolean,
    selectedDecisionsEmpty: Boolean,
    promptJumpActive: Boolean,
): Boolean {
    if (!displayItemsEmpty || !selectedDecisionsEmpty) return false
    if (historyLoading) return true
    if (olderHistoryLoading && hasOlderHistory && !promptJumpActive) return true
    if ((connecting || reconnecting) && hasTargetThread) return true
    return false
}

private data class ReverseAnchorSnapshot(
    val key: Any,
    val index: Int,
    val size: Int,
    val offset: Int,
    val followLatest: Boolean,
    val openAtLatest: Boolean,
    val inProgress: Boolean,
    val autoScrolling: Boolean,
)

internal fun computeReverseLayoutAnchorOffset(
    prevKey: Any?,
    prevIndex: Int,
    prevSize: Int,
    curKey: Any?,
    curIndex: Int,
    curSize: Int,
    curOffset: Int,
    followLatest: Boolean,
    openAtLatest: Boolean,
    isScrollInProgress: Boolean,
    autoScrolling: Boolean,
): Int? {
    if (followLatest || openAtLatest || isScrollInProgress || autoScrolling) return null
    if (curKey == null || curKey != prevKey || curIndex != prevIndex) return null
    if (curIndex == 0 && curOffset <= 0) return null
    val delta = curSize - prevSize
    if (delta == 0) return null
    return (curOffset + delta).coerceAtLeast(0)
}

internal fun resolveTopVisibleDisplayIndex(
    visibleKeys: List<Any>,
    indexByKey: Map<String, Int>,
    displayItemsSize: Int,
): Int {
    if (displayItemsSize <= 0) return 0
    for (i in visibleKeys.lastIndex downTo 0) {
        indexByKey[visibleKeys[i]]?.let { return it }
    }
    return displayItemsSize.coerceAtLeast(0)
}

@Stable
internal data class ChatPaneChromeConfig(
    val topClearance: Dp = 0.dp,
    val composerBottomClearance: Dp = 0.dp,
    val backdropSessionKey: String = "",
    val backdropIsPlanMode: Boolean = false,
    val backdropIsWorking: Boolean = false,
    val connecting: Boolean = false,
    val reconnecting: Boolean = false,
    val sessionTitle: String = "",
)

@Stable
internal data class ChatPaneSearchAndBookmarksConfig(
    val activeSearchMatch: TranscriptSearchMatch? = null,
    val searchQuery: String = "",
    val searchMatchKeys: Set<String> = emptySet(),
    val searchScrollGeneration: Int = 0,
    val bookmarkedIds: Set<String> = emptySet(),
    val onToggleBookmark: ((ChatEntry) -> Unit)? = null,
    val highlightedMessageId: String = "",
    val messageScrollGeneration: Int = 0,
    val onMessageScrollHandled: ((Boolean) -> Unit)? = null,
)

@Stable
internal data class ChatPaneEmptyAndActivityConfig(
    val emptyChatAgents: List<ChatAgent> = emptyList(),
    val emptyChatAgentsLoading: Boolean = false,
    val emptyChatAgentsRefreshing: Boolean = false,
    val selectedEmptyAgent: String = "",
    val onSelectEmptyAgent: ((String) -> Unit)? = null,
    val turnActivities: TurnActivityIndex = TurnActivityIndex.EMPTY,
    val onOpenTurnActivity: ((TurnActivityTarget) -> Unit)? = null,
    val runningAgents: Int = 0,
    val onOpenAgentActivity: (() -> Unit)? = null,
    val liveWork: ChatEntry? = null,
    val liveWorkAction: String? = null,
    val browserPreview: TurnBrowserPreviewState? = null,
    val turnBrowserPreviews: Map<String, TurnBrowserPreviewState> = emptyMap(),
)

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
    emptyAndActivity: ChatPaneEmptyAndActivityConfig = ChatPaneEmptyAndActivityConfig(),
    searchAndBookmarks: ChatPaneSearchAndBookmarksConfig = ChatPaneSearchAndBookmarksConfig(),
    chrome: ChatPaneChromeConfig = ChatPaneChromeConfig(),
) {
    val palette = LocalModexPalette.current
    val backdrop = LocalLiquidGlassBackdrop.current
    val liquidGlassActive = backdrop?.active == true
    val showLoadingScreen = shouldShowTranscriptLoadingScreen(
        historyLoading = historyLoading,
        olderHistoryLoading = olderHistoryLoading,
        hasOlderHistory = hasOlderHistory,
        connecting = chrome.connecting,
        reconnecting = chrome.reconnecting,
        hasTargetThread = activeDraftThread.isNotBlank() || selected.isNotBlank(),
        displayItemsEmpty = displayItems.isEmpty(),
        selectedDecisionsEmpty = selectedDecisions.isEmpty(),
        promptJumpActive = promptJump.active,
    )
    val showTranscriptOverlaysNow = !showLoadingScreen &&
        !(!promptJump.active && displayItems.isEmpty() && selectedDecisions.isEmpty() && !hasOlderHistory)
    val overlayBottomClearance = if (checkpointSlot == null) chrome.composerBottomClearance else 0.dp
    val density = LocalDensity.current
    val showScrollThresholdPx = remember(density) { with(density) { 120.dp.roundToPx() } }
    val hideScrollThresholdPx = remember(density) { with(density) { 24.dp.roundToPx() } }
    val scope = rememberCoroutineScope()
    val scroll = rememberLazyListState()
    var openAtLatest by remember(activeDraftThread) { mutableStateOf(true) }
    var showScrollToLatest by remember(activeDraftThread) { mutableStateOf(false) }
    var scrollState by remember(activeDraftThread) { mutableStateOf(TranscriptScrollOverlayState()) }
    var autoScrolling by remember(activeDraftThread) { mutableStateOf(false) }
    var anchoringScroll by remember(activeDraftThread) { mutableStateOf(false) }
    var requestingOlder by remember(selected) { mutableStateOf(false) }
    var wasJumped by remember(activeDraftThread) { mutableStateOf(promptJump.active) }
    val reversedDisplayItems = remember(displayItems) { displayItems.asReversed() }
    val displayIndexByKey = remember(displayItems) {
        displayItems.withIndex().associate { (i, item) -> item.key to i }
    }
    val footerItemCount = if (!promptJump.active) {
        selectedDecisions.size + queuedQuestions.size + if (activePlan != null) 1 else 0
    } else if (promptJump.hasNewerHistory) 1 else 0
    val displayTurnTargets = remember(displayItems, emptyAndActivity.turnActivities) {
        resolveDisplayTurnTargets(displayItems, emptyAndActivity.turnActivities)
    }
    val promptKeysWithSummary = remember(displayItems) {
        buildSet {
            for (i in 0 until displayItems.lastIndex) {
                val cur = displayItems[i]
                val next = displayItems[i + 1]
                if (cur is TranscriptDisplayItem.Entry && cur.entry.role == "You" &&
                    next is TranscriptDisplayItem.TurnSummary && next.showPromptWorkTimer
                ) {
                    add(cur.key)
                }
            }
        }
    }

    fun loadEarlier() {
        if (!connected || !hasOlderHistory || historyLoading || olderHistoryLoading || requestingOlder || promptJump.loading) return
        scrollState = scrollState.copy(allowAutoLoadEarlier = false)
        requestingOlder = true
        onOlderHistory()
    }

    LaunchedEffect(activeDraftThread, promptJump.active) {
        if (wasJumped && !promptJump.active) {
            openAtLatest = true
            scrollState = TranscriptScrollOverlayState(followLatest = true, allowAutoLoadEarlier = false, showPreviousPrompt = false)
            requestingOlder = false
        }
        wasJumped = promptJump.active
    }
    LaunchedEffect(activeDraftThread, promptJump.scrollGeneration) {
        if (promptJump.scrollGeneration <= 0 || (!promptJump.active && promptJump.scrollTargetId.isBlank())) return@LaunchedEffect
        scrollState = scrollState.copy(followLatest = false, allowAutoLoadEarlier = false, showPreviousPrompt = false)
        openAtLatest = false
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
            scroll.scrollToItemAtTop(resolveReversedDisplayIndex(displayItems.size, footerItemCount, targetIdx))
        } finally {
            autoScrolling = false
        }
    }
    LaunchedEffect(selected, connected, promptJump.active, promptJump.hasNewerHistory, promptJump.loadingNewer, promptJump.loading, historyLoading) {
        if (connected && promptJump.active && promptJump.hasNewerHistory && !promptJump.loadingNewer && !promptJump.loading && !historyLoading) {
            snapshotFlow {
                scroll.firstVisibleItemIndex
            }.collect { firstVisible ->
                if (firstVisible <= 4 && scroll.isScrollInProgress) {
                    promptJump.onLoadNewer()
                }
            }
        }
    }
    var activeBookmarkHighlightKey by remember(activeDraftThread) { mutableStateOf("") }
    LaunchedEffect(activeDraftThread, searchAndBookmarks.searchScrollGeneration) {
        val target = searchAndBookmarks.activeSearchMatch ?: return@LaunchedEffect
        if (searchAndBookmarks.searchScrollGeneration <= 0 || displayItems.isEmpty()) return@LaunchedEffect
        scrollState = scrollState.copy(followLatest = false, allowAutoLoadEarlier = false, showPreviousPrompt = false)
        openAtLatest = false
        autoScrolling = true
        try {
            scroll.animateScrollToItem(resolveReversedDisplayIndex(displayItems.size, footerItemCount, target.displayIndex))
        } finally {
            autoScrolling = false
        }
    }
    LaunchedEffect(activeDraftThread, searchAndBookmarks.messageScrollGeneration, displayItems.size) {
        if (searchAndBookmarks.messageScrollGeneration <= 0 || searchAndBookmarks.highlightedMessageId.isBlank() || displayItems.isEmpty() || historyLoading) return@LaunchedEffect
        val targetIdx = displayItems.indexOfFirst { item ->
            item is TranscriptDisplayItem.Entry &&
                (item.entry.id == searchAndBookmarks.highlightedMessageId || item.entry.nativeMessageId == searchAndBookmarks.highlightedMessageId)
        }
        if (targetIdx < 0) {
            searchAndBookmarks.onMessageScrollHandled?.invoke(false)
            return@LaunchedEffect
        }
        val targetKey = displayItems[targetIdx].key
        scrollState = scrollState.copy(followLatest = false, allowAutoLoadEarlier = false, showPreviousPrompt = false)
        openAtLatest = false
        activeBookmarkHighlightKey = targetKey
        autoScrolling = true
        try {
            scroll.animateScrollToItem(resolveReversedDisplayIndex(displayItems.size, footerItemCount, targetIdx))
        } finally {
            autoScrolling = false
        }
        searchAndBookmarks.onMessageScrollHandled?.invoke(true)
        delay(2_000L)
        if (activeBookmarkHighlightKey == targetKey) {
            activeBookmarkHighlightKey = ""
        }
    }
    LaunchedEffect(selected, connected, hasOlderHistory, historyLoading, olderHistoryLoading, promptJump.loading, error, displayItems.size) {
        if (connected && hasOlderHistory && !historyLoading && !olderHistoryLoading && !promptJump.loading && error.isBlank()) {
            snapshotFlow {
                val lastVisible = scroll.layoutInfo.visibleItemsInfo.lastOrNull()?.index ?: 0
                shouldAutoLoadEarlier(
                    totalItemsCount = scroll.layoutInfo.totalItemsCount,
                    lastVisibleItemIndex = lastVisible,
                    displayItemsEmpty = displayItems.isEmpty(),
                    openAtLatest = openAtLatest,
                    followLatest = scrollState.followLatest,
                    allowAutoLoadEarlier = scrollState.allowAutoLoadEarlier,
                    requestingOlder = requestingOlder,
                )
            }.collect { nearTop -> if (nearTop) loadEarlier() }
        }
    }
    LaunchedEffect(requestingOlder, olderHistoryLoading, displayItems.size, error, hasOlderHistory) {
        if (!olderHistoryLoading) {
            withFrameNanos { }
            if (requestingOlder) withFrameNanos { }
            requestingOlder = false
        }
    }
    LaunchedEffect(activeDraftThread, historyLoading, autoScrolling, promptJump.active, openAtLatest, showScrollThresholdPx, hideScrollThresholdPx) {
        snapshotFlow {
            scroll.firstVisibleItemIndex to scroll.firstVisibleItemScrollOffset
        }.collect { (firstIndex, firstOffset) ->
            showScrollToLatest = computeScrollToLatestVisible(
                currentlyVisible = showScrollToLatest,
                historyLoading = historyLoading,
                autoScrolling = autoScrolling,
                promptJumpActive = promptJump.active,
                openAtLatest = openAtLatest,
                firstVisibleItemIndex = firstIndex,
                firstVisibleItemScrollOffset = firstOffset,
                showThresholdPx = showScrollThresholdPx,
                hideThresholdPx = hideScrollThresholdPx,
            )
        }
    }
    LaunchedEffect(selected, promptJump.active, density) {
        val showUpThresholdPx = with(density) { 64.dp.roundToPx() }
        val hideDownThresholdPx = with(density) { 48.dp.roundToPx() }
        val fallbackJumpPx = maxOf(showUpThresholdPx, hideDownThresholdPx)
        var prevIndex = scroll.firstVisibleItemIndex
        var prevOffset = scroll.firstVisibleItemScrollOffset
        var prevItemSize = scroll.layoutInfo.visibleItemsInfo.firstOrNull { it.index == prevIndex }?.size ?: 0
        var accumulatedPx = 0
        var wasInProgress = false
        snapshotFlow {
            if (autoScrolling || anchoringScroll) null else Triple(
                scroll.isScrollInProgress,
                scroll.canScrollBackward,
                scroll.firstVisibleItemIndex to scroll.firstVisibleItemScrollOffset,
            )
        }.collect { gesture ->
            if (gesture == null) {
                prevIndex = scroll.firstVisibleItemIndex
                prevOffset = scroll.firstVisibleItemScrollOffset
                prevItemSize = scroll.layoutInfo.visibleItemsInfo.firstOrNull { it.index == prevIndex }?.size ?: 0
                accumulatedPx = 0
                wasInProgress = false
                return@collect
            }
            val (inProgress, canScrollDown, pos) = gesture
            val (curIndex, curOffset) = pos
            val curItemSize = scroll.layoutInfo.visibleItemsInfo.firstOrNull { it.index == curIndex }?.size ?: 0
            // In reverseLayout = true, higher index / larger offset moves visually UP toward older history.
            val deltaPx = computeReversedScrollDeltaPx(
                prevIndex = prevIndex,
                prevOffset = prevOffset,
                prevItemSize = prevItemSize,
                curIndex = curIndex,
                curOffset = curOffset,
                curItemSize = curItemSize,
                fallbackJumpPx = fallbackJumpPx,
            )
            val decision = if (!canScrollDown || (!inProgress && !wasInProgress)) {
                PreviousPromptScrollDecision(accumulatedPx = 0, scrolledUp = false, scrolledDown = false)
            } else {
                advancePreviousPromptScrollHysteresis(
                    currentlyShown = scrollState.showPreviousPrompt,
                    accumulatedPx = accumulatedPx,
                    deltaPx = deltaPx,
                    showUpThresholdPx = showUpThresholdPx,
                    hideDownThresholdPx = hideDownThresholdPx,
                )
            }
            accumulatedPx = decision.accumulatedPx
            val lastVisible = scroll.layoutInfo.visibleItemsInfo.lastOrNull()?.index ?: 0
            val atTop = scroll.layoutInfo.totalItemsCount > 0 && lastVisible >= scroll.layoutInfo.totalItemsCount - 1
            scrollState = reduceTranscriptScrollState(
                state = scrollState,
                inProgress = inProgress,
                wasInProgress = wasInProgress,
                canScrollForward = canScrollDown,
                scrolledUp = decision.scrolledUp,
                scrolledDown = decision.scrolledDown,
                atTop = atTop,
                promptJumpActive = promptJump.active,
            )
            prevIndex = curIndex
            prevOffset = curOffset
            prevItemSize = curItemSize
            wasInProgress = inProgress
        }
    }
    LaunchedEffect(activeDraftThread, historyLoading, olderHistoryLoading, requestingOlder) {
        if (historyLoading || olderHistoryLoading || requestingOlder) return@LaunchedEffect
        var prevKey: Any? = null
        var prevIndex = -1
        var prevSize = 0
        snapshotFlow {
            val first = scroll.layoutInfo.visibleItemsInfo.firstOrNull() ?: return@snapshotFlow null
            ReverseAnchorSnapshot(
                key = first.key,
                index = first.index,
                size = first.size,
                offset = scroll.firstVisibleItemScrollOffset,
                followLatest = scrollState.followLatest,
                openAtLatest = openAtLatest,
                inProgress = scroll.isScrollInProgress,
                autoScrolling = autoScrolling,
            )
        }.collect { snap ->
            if (snap == null) {
                prevKey = null
                prevIndex = -1
                prevSize = 0
                return@collect
            }
            val targetOffset = computeReverseLayoutAnchorOffset(
                prevKey = prevKey,
                prevIndex = prevIndex,
                prevSize = prevSize,
                curKey = snap.key,
                curIndex = snap.index,
                curSize = snap.size,
                curOffset = snap.offset,
                followLatest = snap.followLatest,
                openAtLatest = snap.openAtLatest,
                isScrollInProgress = snap.inProgress,
                autoScrolling = snap.autoScrolling,
            )
            prevKey = snap.key
            prevIndex = snap.index
            prevSize = snap.size
            if (targetOffset != null) {
                anchoringScroll = true
                try {
                    scroll.scrollToItem(snap.index, targetOffset)
                } finally {
                    anchoringScroll = false
                }
            }
        }
    }
    LaunchedEffect(selected, historyLoading, olderHistoryLoading, requestingOlder, promptJump.active) {
        if (promptJump.active) return@LaunchedEffect
        if (historyLoading) {
            openAtLatest = true
            scrollState = TranscriptScrollOverlayState(followLatest = true, allowAutoLoadEarlier = false, showPreviousPrompt = false)
            return@LaunchedEffect
        }
        if (olderHistoryLoading || requestingOlder) return@LaunchedEffect
        snapshotFlow { Triple(scroll.layoutInfo.totalItemsCount to scroll.canScrollBackward, scrollState.followLatest, scroll.isScrollInProgress) }
            .distinctUntilChangedBy { (layoutFlags, following, scrolling) -> Triple(layoutFlags, following, scrolling) }
            .collect { (layoutFlags, following, scrolling) ->
                val (count, canScrollDown) = layoutFlags
                if ((openAtLatest || following) && !scrolling && count > 0 &&
                    (openAtLatest || canScrollDown)) {
                    autoScrolling = true
                    try {
                        scroll.scrollToItem(0)
                        openAtLatest = false
                    } finally {
                        autoScrolling = false
                    }
                }
            }
    }

    Box(modifier) {
        Box(
            Modifier
                .fillMaxSize()
                .then(
                    if (liquidGlassActive) {
                        Modifier
                            .liquidGlassBackdropSource(backdrop)
                            .modexAmbientGlassBackdrop(
                                sessionKey = chrome.backdropSessionKey,
                                isPlanMode = chrome.backdropIsPlanMode,
                                isWorking = chrome.backdropIsWorking,
                            )
                    } else {
                        Modifier
                    },
                ),
        ) {
        Column(
            Modifier
                .fillMaxSize()
                .windowInsetsPadding(WindowInsets.safeDrawing.union(WindowInsets.ime).only(WindowInsetsSides.Bottom))
                .modexSymmetricCutoutHorizontalPadding(),
        ) {
        Box(Modifier.weight(1f).fillMaxWidth()) {
        if (!showLoadingScreen && !promptJump.active && displayItems.isEmpty() && selectedDecisions.isEmpty() && !hasOlderHistory) {
            ChatEmptyStateHero(
                modifier = Modifier.fillMaxSize().observeQuickTap(onDismissFocus),
                selected = selected,
                agentLabel = agentLabel,
                canSwitch = canSwitch,
                emptyAndActivity = emptyAndActivity,
                topClearance = chrome.topClearance,
                bottomClearance = overlayBottomClearance,
                onNewChat = onNewChat,
            )
        } else if (displayItems.isNotEmpty() || selectedDecisions.isNotEmpty() || hasOlderHistory || promptJump.active) Box(Modifier.fillMaxSize().observeQuickTap(onDismissFocus)) {
            val bottomIsLiveTurn = footerItemCount == 0 && reversedDisplayItems.firstOrNull() is TranscriptDisplayItem.LiveTurn
            LazyColumn(
                state = scroll,
                reverseLayout = true,
                modifier = Modifier
                    .fillMaxSize()
                    .modexChromeEdgeFade(
                        topClearance = chrome.topClearance,
                        bottomClearance = overlayBottomClearance,
                    ),
                contentPadding = PaddingValues(
                    start = 18.dp,
                    end = 18.dp,
                    top = 16.dp + chrome.topClearance,
                    bottom = overlayBottomClearance + if (bottomIsLiveTurn) 0.dp else 12.dp,
                ),
                verticalArrangement = Arrangement.spacedBy(10.dp, Alignment.Top),
            ) {
                if (promptJump.active && promptJump.hasNewerHistory) {
                    item(key = "history-newer", contentType = "history-loader") {
                        Box(Modifier.fillMaxWidth().height(44.dp), contentAlignment = Alignment.Center) {
                            if (promptJump.loadingNewer) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = palette.subtext)
                                    Text(tr("Loading newer messages…", "Đang tải tin nhắn mới hơn…"), color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                                }
                            } else {
                                TextButton(
                                    enabled = connected && !historyLoading && !promptJump.loading,
                                    onClick = promptJump.onLoadNewer,
                                ) {
                                    Text(tr("Load newer messages", "Tải tin nhắn mới hơn"), color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                                }
                            }
                        }
                    }
                }
                if (!promptJump.active) {
                    if (activePlan != null) {
                        item(key = "plan-review-${planKey(activePlan)}", contentType = "plan") {
                            PlanReviewCard(
                                enabled = connected && !historyLoading,
                                pending = planResponding,
                                antigravity = replyAsPlan,
                                orchestratorHandoffEnabled = orchestratorHandoffEnabled,
                                onRunWithOrchestrator = onRunPlanWithOrchestrator?.let { cb -> { cb(activePlan) } },
                            ) { onPlanAction(activePlan, it) }
                        }
                    }
                    items(queuedQuestions.asReversed(), key = { it.getString("decision_id") }, contentType = { "decision" }) { question ->
                        val canAnswer = connected && !historyLoading && !stopping && !steerSending && (!busy || activeTurnId.isNotBlank())
                        InlineDecisionCard(question, question.getString("decision_id") in answeringDecisionIds, canAnswer) { onAnswer(question, it) }
                    }
                    items(selectedDecisions.asReversed(), key = { "decision-${it.optString("decision_id")}" }, contentType = { "decision" }) { decision ->
                        InlineDecisionCard(decision, decision.optString("decision_id") in answeringDecisionIds, connected) { onAnswer(decision, it) }
                    }
                }
                items(
                    reversedDisplayItems,
                    key = { it.key },
                    contentType = { item ->
                        when (item) {
                            is TranscriptDisplayItem.Entry -> "entry:${item.entry.role}"
                            is TranscriptDisplayItem.ActivityGroup -> "activity-group"
                            is TranscriptDisplayItem.DiffSummary -> "diff-summary"
                            is TranscriptDisplayItem.TurnSummary -> "turn-summary"
                            is TranscriptDisplayItem.LiveTurn -> "live-turn"
                        }
                    },
                ) { item ->
                    val isActiveSearch = searchAndBookmarks.activeSearchMatch != null && searchAndBookmarks.activeSearchMatch.key == item.key
                    val isAnySearchMatch = isActiveSearch || (searchAndBookmarks.searchQuery.isNotBlank() && item.key in searchAndBookmarks.searchMatchKeys)
                    val isBookmarkHighlight = activeBookmarkHighlightKey.isNotEmpty() && activeBookmarkHighlightKey == item.key
                    val rowModifier = if (isActiveSearch) {
                        val shape = RoundedCornerShape(14.dp)
                        Modifier
                            .fillMaxWidth()
                            .clip(shape)
                            .background(palette.accent.copy(alpha = if (palette.isDark) 0.14f else 0.10f))
                            .border(0.5.dp, palette.accent.copy(alpha = 0.45f), shape)
                            .padding(horizontal = 4.dp, vertical = 2.dp)
                    } else if (isBookmarkHighlight) {
                        val shape = RoundedCornerShape(14.dp)
                        Modifier
                            .fillMaxWidth()
                            .clip(shape)
                            .background(palette.warning.copy(alpha = if (palette.isDark) 0.14f else 0.12f))
                            .border(0.5.dp, palette.warning.copy(alpha = 0.55f), shape)
                            .padding(horizontal = 4.dp, vertical = 2.dp)
                    } else if (isAnySearchMatch) {
                        val shape = RoundedCornerShape(14.dp)
                        Modifier
                            .fillMaxWidth()
                            .clip(shape)
                            .background(palette.accent.copy(alpha = if (palette.isDark) 0.06f else 0.05f))
                            .padding(horizontal = 4.dp, vertical = 2.dp)
                    } else {
                        Modifier.fillMaxWidth()
                    }
                    val itemHighlight = remember(isAnySearchMatch, isActiveSearch, searchAndBookmarks.searchQuery) {
                        if (isAnySearchMatch) TranscriptSearchHighlight(searchAndBookmarks.searchQuery.trim(), isActiveSearch)
                        else TranscriptSearchHighlight()
                    }
                    CompositionLocalProvider(LocalTranscriptSearchHighlight provides itemHighlight) {
                    Box(rowModifier) {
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
                            val bookmarkMsgId = entry.id.ifBlank { entry.nativeMessageId }
                            ChatTranscriptEntry(
                                entry = entry,
                                showWork = true,
                                loadAttachment = loadAttachment,
                                onPreview = onPreview,
                                onPreviewGallery = onPreviewGallery,
                                onEdit = if (entry.role == "You") ({ onEditPrompt(entry.text) }) else null,
                                onForkFromHere = forkAction,
                                isBookmarked = bookmarkMsgId.isNotBlank() && bookmarkMsgId in searchAndBookmarks.bookmarkedIds,
                                onToggleBookmark = if (searchAndBookmarks.onToggleBookmark != null && bookmarkMsgId.isNotBlank()) {
                                    { searchAndBookmarks.onToggleBookmark.invoke(entry) }
                                } else null,
                                workspace = activeWorkspace,
                                onOpenFile = onOpenFile,
                                onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                                turnTarget = if (entry.role in listOf("You", "command", "web", "file_change")) displayTurnTargets[item.key] else null,
                                onOpenTurnActivity = emptyAndActivity.onOpenTurnActivity,
                                suppressWorkTimer = item.key in promptKeysWithSummary,
                            )
                        }
                        is TranscriptDisplayItem.TurnSummary -> {
                            TurnSummaryRow(
                                summary = item,
                                browserPreview = emptyAndActivity.turnBrowserPreviews[item.turnKey],
                                onOpenTurnActivity = {
                                    emptyAndActivity.onOpenTurnActivity?.invoke(
                                        TurnActivityTarget(item.turnKey, item.focusStepKey, item.turnId),
                                    )
                                },
                            )
                        }
                        is TranscriptDisplayItem.LiveTurn -> {
                            val workEntry = emptyAndActivity.liveWork ?: ChatEntry(
                                id = item.turnId.ifBlank { "active-$selected" },
                                role = "You",
                                status = "inProgress",
                                turnId = item.turnId,
                            )
                            val canOpen = item.hasSteps && item.turnKey.isNotBlank() && emptyAndActivity.onOpenTurnActivity != null
                            Column(modifier = Modifier.fillMaxWidth()) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.Top,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Box(Modifier.weight(1f)) {
                                        LiveTurnActivityRow(
                                            action = emptyAndActivity.liveWorkAction.orEmpty(),
                                            work = workEntry,
                                            onOpenTurnActivity = if (canOpen) {
                                                {
                                                    emptyAndActivity.onOpenTurnActivity?.invoke(
                                                        TurnActivityTarget(item.turnKey, item.focusStepKey, item.turnId),
                                                    )
                                                }
                                            } else null,
                                        )
                                    }
                                    if (emptyAndActivity.runningAgents > 0 && emptyAndActivity.onOpenAgentActivity != null) {
                                        LiveTurnAgentActivityPill(
                                            running = emptyAndActivity.runningAgents,
                                            onClick = emptyAndActivity.onOpenAgentActivity,
                                        )
                                    }
                                }
                                emptyAndActivity.browserPreview?.let { preview ->
                                    ChatInlineBrowserPreviewCard(
                                        preview = preview,
                                        modifier = Modifier.padding(top = 6.dp),
                                    )
                                }
                            }
                        }
                        is TranscriptDisplayItem.ActivityGroup -> {
                            val groupTarget = displayTurnTargets[item.key]
                            ActivityGroupCard(
                                group = item,
                                onExpandGroup = {
                                    scrollState = onTranscriptDiffExpanded(scrollState)
                                    openAtLatest = false
                                },
                                onOpenTurnActivity = groupTarget?.let { target ->
                                    emptyAndActivity.onOpenTurnActivity?.let { open -> { open(target) } }
                                },
                            )
                        }
                        is TranscriptDisplayItem.DiffSummary -> {
                            val diffTarget = displayTurnTargets[item.key]
                            TurnDiffSummaryCard(
                                summary = item.summary,
                                workspace = activeWorkspace,
                                defaultExpanded = false,
                                onOpenFile = { path -> onOpenFile(resolveMarkdownFileOpenSpec(path, activeWorkspace) ?: path) },
                                onExpandDiff = {
                                    scrollState = onTranscriptDiffExpanded(scrollState)
                                    openAtLatest = false
                                },
                                onOpenTurnActivity = diffTarget?.let { target ->
                                    emptyAndActivity.onOpenTurnActivity?.let { open -> { open(target) } }
                                },
                            )
                        }
                    }
                    }
                    }
                }
                if (hasOlderHistory) {
                    item(key = "history-top", contentType = "history-loader") {
                        Box(Modifier.fillMaxWidth().height(44.dp), contentAlignment = Alignment.Center) {
                            when {
                                olderHistoryLoading -> Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = palette.subtext)
                                    Text(tr("Loading earlier messages…", "Đang tải tin nhắn cũ hơn…"), color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                                }
                                error.isNotBlank() -> TextButton(enabled = connected && !historyLoading && !promptJump.loading, onClick = { loadEarlier() }) {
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
            }
        }
        androidx.compose.animation.AnimatedVisibility(
            visible = showLoadingScreen,
            enter = EnterTransition.None,
            exit = fadeOut(tween(durationMillis = 220, easing = FastOutSlowInEasing)),
            modifier = Modifier.fillMaxSize(),
        ) {
            TranscriptLoadingOverlay(
                modifier = Modifier.fillMaxSize().observeQuickTap(onDismissFocus),
                title = if (chrome.connecting || chrome.reconnecting) {
                    tr("Reconnecting…", "Đang kết nối lại…")
                } else {
                    tr("Loading conversation…", "Đang tải cuộc trò chuyện…")
                },
                subtitle = chrome.sessionTitle.ifBlank {
                    tr("Fetching history from host", "Đang tải lịch sử từ máy chủ")
                },
                topClearance = chrome.topClearance,
                bottomClearance = overlayBottomClearance,
            )
        }
        }
        checkpointSlot?.let { slot ->
            Box(Modifier.fillMaxWidth().padding(bottom = chrome.composerBottomClearance)) {
                slot()
            }
        }
        }
        }
        // Floating overlays sit OUTSIDE liquidGlassBackdropSource so lens invalidations never dirty the source.
        if (showTranscriptOverlaysNow) {
            ChatTranscriptFloatingOverlays(
                modifier = Modifier
                    .fillMaxSize()
                    .windowInsetsPadding(WindowInsets.safeDrawing.union(WindowInsets.ime).only(WindowInsetsSides.Bottom))
                    .modexSymmetricCutoutHorizontalPadding(),
                selected = selected,
                connected = connected,
                historyLoading = historyLoading,
                hasOlderHistory = hasOlderHistory,
                showScrollToLatest = showScrollToLatest,
                openAtLatest = openAtLatest,
                autoScrolling = autoScrolling,
                showPreviousPrompt = scrollState.showPreviousPrompt,
                followLatest = scrollState.followLatest,
                scroll = scroll,
                displayItems = displayItems,
                displayIndexByKey = displayIndexByKey,
                footerItemCount = footerItemCount,
                promptJump = promptJump,
                topClearance = chrome.topClearance,
                overlayBottomClearance = overlayBottomClearance,
                liquidGlassActive = liquidGlassActive,
                onJumpToLatest = {
                    if (promptJump.active) {
                        openAtLatest = true
                        scrollState = TranscriptScrollOverlayState(followLatest = true, allowAutoLoadEarlier = false, showPreviousPrompt = false)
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
                },
                onJumpToPrevious = { target ->
                    scrollState = scrollState.copy(showPreviousPrompt = false)
                    when (target) {
                        is PreviousPromptTarget.Local -> scope.launch {
                            if (autoScrolling) return@launch
                            autoScrolling = true
                            try {
                                scroll.scrollToItemAtTop(resolveReversedDisplayIndex(displayItems.size, footerItemCount, target.index))
                            } finally {
                                autoScrolling = false
                            }
                        }
                        is PreviousPromptTarget.Remote -> promptJump.onJump(target.anchor)
                    }
                },
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ChatEmptyStateHero(
    modifier: Modifier = Modifier,
    selected: String,
    agentLabel: String,
    canSwitch: Boolean,
    emptyAndActivity: ChatPaneEmptyAndActivityConfig,
    topClearance: Dp,
    bottomClearance: Dp,
    onNewChat: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val onSelectEmptyAgent = emptyAndActivity.onSelectEmptyAgent
    val emptyChatAgents = emptyAndActivity.emptyChatAgents
    BoxWithConstraints(modifier) {
        Column(
            Modifier
                .fillMaxWidth()
                .heightIn(min = maxHeight)
                .verticalScroll(rememberScrollState())
                .padding(start = 28.dp, end = 28.dp, top = 20.dp + topClearance, bottom = 20.dp + bottomClearance),
            verticalArrangement = Arrangement.Center,
        ) {
            Text(
                tr("Your workspace.\nWithin reach.", "Workspace của bạn.\nNgay trong tầm tay."),
                style = MaterialTheme.typography.headlineMedium,
                fontWeight = FontWeight.Medium,
                color = palette.text,
            )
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
            if (selected.isBlank() && onSelectEmptyAgent != null && emptyAndActivity.emptyChatAgentsLoading) {
                val pulse = rememberSkeletonPulse("emptyChatAgentsSkeleton")
                val loadingAgentsDesc = tr("Loading agents…", "Đang tải tác nhân…")
                FlowRow(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(top = 18.dp)
                        .semantics { contentDescription = loadingAgentsDesc },
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    listOf(92.dp, 122.dp, 112.dp, 124.dp).forEach { pillWidth ->
                        Box(
                            Modifier.heightIn(min = 48.dp),
                            contentAlignment = Alignment.Center,
                        ) {
                            SkeletonBox(
                                modifier = Modifier.width(pillWidth).graphicsLayer { alpha = pulse.value },
                                height = 38.dp,
                                shape = CircleShape,
                            )
                        }
                    }
                }
            } else if (selected.isBlank() && onSelectEmptyAgent != null && emptyChatAgents.count { it.ready } > 1) {
                FlowRow(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(top = 18.dp)
                        .graphicsLayer { alpha = if (emptyAndActivity.emptyChatAgentsRefreshing) 0.55f else 1f }
                        .selectableGroup(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    emptyChatAgents.filter { it.ready }.forEach { agent ->
                        val isChosen = agent.id == emptyAndActivity.selectedEmptyAgent
                        val agentInteraction = remember(agent.id) { MutableInteractionSource() }
                        val agentPressed by agentInteraction.collectModexPressedAsState(canSwitch)
                        val basePillBg = if (isChosen) {
                            if (uiStyle == ModexUiStyle.GLASSY) {
                                androidx.compose.ui.graphics.lerp(palette.mantle, palette.accent, if (palette.isDark) 0.18f else 0.12f)
                            } else {
                                palette.accent.copy(alpha = if (palette.isDark) 0.18f else 0.12f)
                            }
                        } else {
                            palette.mantle
                        }
                        val pillBg = modexGlassSurfaceColor(basePillBg, palette, strong = false)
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
                                modifier = Modifier.heightIn(min = 38.dp),
                            ) {
                                Row(
                                    Modifier
                                        .modexGlassSheen(CircleShape, palette, strong = false)
                                        .padding(horizontal = 12.dp, vertical = 6.dp),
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
}

@Composable
private fun ChatTranscriptFloatingOverlays(
    modifier: Modifier = Modifier,
    selected: String,
    connected: Boolean,
    historyLoading: Boolean,
    hasOlderHistory: Boolean,
    showScrollToLatest: Boolean,
    openAtLatest: Boolean,
    autoScrolling: Boolean,
    showPreviousPrompt: Boolean,
    followLatest: Boolean,
    scroll: androidx.compose.foundation.lazy.LazyListState,
    displayItems: List<TranscriptDisplayItem>,
    displayIndexByKey: Map<String, Int>,
    footerItemCount: Int,
    promptJump: PromptJumpState,
    topClearance: Dp,
    overlayBottomClearance: Dp,
    liquidGlassActive: Boolean,
    onJumpToLatest: () -> Unit,
    onJumpToPrevious: (PreviousPromptTarget) -> Unit,
) {
    val palette = LocalModexPalette.current
    Box(modifier) {
        ScrollToLatestButtonPill(
            visible = showScrollToLatest,
            modifier = Modifier
                .align(Alignment.BottomEnd)
                .padding(end = 12.dp, bottom = overlayBottomClearance + 8.dp),
            onClick = onJumpToLatest,
        )
        if (selected.isNotBlank() && !historyLoading && !openAtLatest && !autoScrolling &&
            ((showPreviousPrompt && !followLatest && scroll.canScrollBackward) || promptJump.active)
        ) {
            val previousPrompt by remember(displayItems, scroll, displayIndexByKey, promptJump.anchor, promptJump.promptIndex, hasOlderHistory) {
                derivedStateOf {
                    val topDisplayIdx = resolveTopVisibleDisplayIndex(
                        visibleKeys = scroll.layoutInfo.visibleItemsInfo.map { it.key },
                        indexByKey = displayIndexByKey,
                        displayItemsSize = displayItems.size,
                    )
                    resolvePreviousPromptTarget(
                        displayItems = displayItems,
                        firstVisibleItemIndex = topDisplayIdx,
                        headerOffset = 0,
                        remoteAnchor = promptJump.anchor,
                        hasOlderHistory = hasOlderHistory,
                        promptIndex = promptJump.promptIndex,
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
                val prevInteraction = remember { MutableInteractionSource() }
                val prevPressed by prevInteraction.collectModexPressedAsState(canTap)
                val prevBaseBg = palette.surface
                val prevRestBg = modexFloatingGlassOverlayColor(prevBaseBg, palette)
                val prevContainerBg = if (prevPressed && canTap) pressedContainerColor(prevRestBg, palette) else prevRestBg
                val prevLensTint = if (liquidGlassActive) {
                    modexLiquidGlassLensTintColor(palette, LiquidGlassRole.FLOATING_PILL, pressed = prevPressed && canTap)
                } else {
                    Color.Transparent
                }
                Box(
                    modifier = Modifier
                        .align(Alignment.TopCenter)
                        .fillMaxWidth()
                        .padding(start = 16.dp, end = 16.dp, top = topClearance + 2.dp)
                        .heightIn(min = 48.dp)
                        .clip(CircleShape)
                        .semantics { contentDescription = jumpToPreviousPromptDesc }
                        .clickable(
                            interactionSource = prevInteraction,
                            indication = null,
                            enabled = canTap,
                            role = Role.Button,
                        ) { onJumpToPrevious(target) },
                    contentAlignment = Alignment.Center,
                ) {
                    Surface(
                        color = if (liquidGlassActive) Color.Transparent else prevContainerBg,
                        contentColor = palette.text,
                        shape = CircleShape,
                        shadowElevation = 0.dp,
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 40.dp)
                            .then(
                                if (liquidGlassActive) {
                                    Modifier.modexLiquidGlassLens(
                                        shape = CircleShape,
                                        cornerRadius = 20.dp,
                                        tintColor = prevLensTint,
                                        fallbackBase = palette.base,
                                        blurRadius = 16.dp,
                                        refractStrength = 11.dp,
                                        bevelWidth = 12.dp,
                                        rimIntensity = 0.95f,
                                    )
                                } else {
                                    Modifier
                                },
                            ),
                    ) {
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .then(if (liquidGlassActive) Modifier else Modifier.modexGlassSheen(CircleShape, palette, strong = true))
                                .padding(horizontal = 14.dp, vertical = 8.dp),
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
    }
}

@Composable
private fun LiveTurnAgentActivityPill(
    running: Int,
    onClick: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState()
    val agentsDesc = tr("Agents $running", "Agent $running")
    val runningState = tr("$running running", "$running đang chạy")
    val baseFill = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) {
        androidx.compose.ui.graphics.lerp(palette.mantle, palette.accent, if (palette.isDark) 0.16f else 0.10f)
    } else {
        palette.accent.copy(alpha = if (palette.isDark) 0.16f else 0.10f)
    }
    val restBg = modexGlassInnerControlColor(baseFill, palette, accent = palette.accent)
    val containerColor = if (pressed) pressedContainerColor(restBg, palette) else restBg
    // 48dp minimum touch target; visual 28dp pill starts at top=4dp so its vertical center (18dp)
    // matches LiveTurnActivityRow's top=8dp / 20dp text line cleanly without adding row height.
    Box(
        modifier = Modifier
            .sizeIn(minWidth = 48.dp, minHeight = 48.dp)
            .clickable(
                interactionSource = interaction,
                indication = null,
                role = Role.Button,
                onClickLabel = agentsDesc,
                onClick = onClick,
            )
            .semantics {
                contentDescription = agentsDesc
                stateDescription = runningState
            },
        contentAlignment = Alignment.TopEnd,
    ) {
        Row(
            modifier = Modifier
                .padding(top = 4.dp)
                .widthIn(min = 48.dp)
                .height(28.dp)
                .clip(CircleShape)
                .background(containerColor, CircleShape)
                .modexGlassSheen(CircleShape, palette, strong = false)
                .padding(horizontal = 9.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterHorizontally),
        ) {
            ChatGlyph(ChatIcon.Activity, color = palette.accent, glyphSize = 13.dp)
            Text(
                running.toString(),
                color = palette.accent,
                style = MaterialTheme.typography.labelSmall,
                fontWeight = FontWeight.SemiBold,
                maxLines = 1,
                softWrap = false,
            )
        }
    }
}
