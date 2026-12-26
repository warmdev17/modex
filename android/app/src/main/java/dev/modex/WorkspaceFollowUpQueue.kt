package dev.modex

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import kotlinx.coroutines.delay

internal class WorkspaceFollowUpQueueController(
    val activeQueue: ThreadFollowUpQueue,
    val queueAllowedOnThread: Boolean,
    val queueEnabledNow: Boolean,
    val queueCanDispatchNow: Boolean,
    val onEnqueue: (String) -> Boolean,
    val onMove: (String, Int) -> Unit,
    val onRemove: (String) -> Unit,
    val onEdit: (String) -> Unit,
    val onClear: () -> Unit,
    val onDispatchNext: () -> Unit,
)

@Composable
internal fun rememberWorkspaceFollowUpQueueState(
    host: String,
    selected: String,
    isEmptyChat: Boolean,
    connected: Boolean,
    chat: WorkspaceChatFeedBindings,
    composer: WorkspaceComposerBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    connectionError: String,
    selectedDecisionsEmpty: Boolean,
    hasActivePlan: Boolean,
    optionsBlocked: Boolean,
    attachmentsVisible: Boolean,
    agyAttachmentWarning: String,
    turnModelOverride: Boolean,
    defaultEffort: (String) -> String,
    prompt: String,
    onApplyEdit: (String) -> Unit,
): WorkspaceFollowUpQueueController {
    var followUpQueues by remember(host) { mutableStateOf<Map<String, ThreadFollowUpQueue>>(emptyMap()) }
    var lastBusySnapshot by remember(host) { mutableStateOf("" to false) }
    val activeQueue = if (selected.isNotBlank()) followUpQueues[selected] ?: ThreadFollowUpQueue() else ThreadFollowUpQueue()
    val status = FollowUpQueueStatus(
        busy = chat.busy,
        stopping = chat.stopping,
        error = connectionError,
        hasPendingDecision = !selectedDecisionsEmpty,
        hasActivePlan = hasActivePlan,
        connected = connected,
        historyLoading = chat.historyLoading,
        steerSending = chat.steerSending,
        modeChanging = runtime.modeChanging,
        permissionsWorking = runtime.permissionsWorking,
        planResponding = chat.planResponding,
        optionsBlocked = optionsBlocked,
    )
    val queueAllowedOnThread = !isEmptyChat &&
        connected &&
        selected.isNotBlank() &&
        !chat.historyLoading &&
        !chat.steerSending &&
        !composer.attachmentWorking &&
        agyAttachmentWarning.isEmpty()
    val queueEnabledNow = queueAllowedOnThread &&
        activeQueue.items.size < MAX_FOLLOW_UP_QUEUE &&
        (!attachmentsVisible || composer.attachments.isEmpty())
    val queueCanDispatchNow = selected.isNotBlank() &&
        activeQueue.items.isNotEmpty() &&
        connected &&
        !chat.busy &&
        !chat.stopping &&
        !chat.historyLoading &&
        !chat.steerSending &&
        !runtime.modeChanging &&
        !runtime.permissionsWorking &&
        !chat.planResponding &&
        selectedDecisionsEmpty &&
        !hasActivePlan &&
        !status.optionsBlocked

    val dispatchQueueHead: () -> Unit = {
        if (selected.isNotBlank()) {
            val cur = followUpQueues[selected] ?: ThreadFollowUpQueue()
            val (head, nextQueue) = dequeueFollowUp(cur)
            if (head != null) {
                val dispatchedQueue = if (nextQueue.items.isEmpty()) nextQueue else nextQueue.copy(paused = false)
                followUpQueues = if (dispatchedQueue.items.isEmpty()) followUpQueues - selected else followUpQueues + (selected to dispatchedQueue)
                val accepted = composer.onSend(
                    head.text,
                    if (!turnModelOverride) "" else runtime.sessionModel,
                    if (!turnModelOverride) "" else runtime.sessionEffort.ifBlank { defaultEffort(runtime.sessionModel) },
                    emptyList(),
                )
                if (!accepted) {
                    followUpQueues = followUpQueues + (selected to cur.copy(paused = true))
                }
            }
        }
    }

    val latestStatus by rememberUpdatedState(status)
    val latestActiveQueue by rememberUpdatedState(activeQueue)
    val latestDispatchHead by rememberUpdatedState(dispatchQueueHead)

    LaunchedEffect(selected, status, activeQueue.items.size, activeQueue.paused) {
        if (selected.isBlank()) return@LaunchedEffect
        if (activeQueue.items.isNotEmpty() && !activeQueue.paused && shouldPauseFollowUpQueueOnStatus(status)) {
            followUpQueues = followUpQueues + (selected to setQueuePaused(activeQueue, true))
        }
    }
    LaunchedEffect(selected, chat.busy) {
        val (prevThread, prevBusy) = lastBusySnapshot
        lastBusySnapshot = selected to chat.busy
        if (selected.isBlank()) return@LaunchedEffect
        if (prevThread == selected && prevBusy && !chat.busy) {
            delay(120)
            if (canAutoDispatchFollowUp(latestActiveQueue, latestStatus)) {
                latestDispatchHead()
            }
        }
    }

    return WorkspaceFollowUpQueueController(
        activeQueue = activeQueue,
        queueAllowedOnThread = queueAllowedOnThread,
        queueEnabledNow = queueEnabledNow,
        queueCanDispatchNow = queueCanDispatchNow,
        onEnqueue = { liveText ->
            if (selected.isBlank()) false
            else {
                val cur = followUpQueues[selected] ?: ThreadFollowUpQueue()
                val next = enqueueFollowUp(cur, liveText)
                if (next == null) false
                else {
                    followUpQueues = followUpQueues + (selected to next)
                    true
                }
            }
        },
        onMove = { id, delta ->
            if (selected.isNotBlank()) {
                val cur = followUpQueues[selected] ?: ThreadFollowUpQueue()
                val next = moveFollowUp(cur, id, delta)
                if (next != cur) {
                    followUpQueues = followUpQueues + (selected to next)
                }
            }
        },
        onRemove = { id ->
            if (selected.isNotBlank()) {
                val next = removeFollowUp(followUpQueues[selected] ?: ThreadFollowUpQueue(), id)
                followUpQueues = if (next.items.isEmpty()) followUpQueues - selected else followUpQueues + (selected to next)
            }
        },
        onEdit = { id ->
            if (selected.isNotBlank()) {
                val cur = followUpQueues[selected] ?: ThreadFollowUpQueue()
                val item = cur.items.firstOrNull { it.id == id }
                if (item != null) {
                    val next = removeFollowUp(cur, id)
                    followUpQueues = if (next.items.isEmpty()) followUpQueues - selected else followUpQueues + (selected to next)
                    val merged = if (prompt.isNotBlank() && prompt != item.text) "$prompt\n${item.text}" else item.text
                    onApplyEdit(merged)
                }
            }
        },
        onClear = {
            if (selected.isNotBlank()) {
                followUpQueues = followUpQueues - selected
            }
        },
        onDispatchNext = dispatchQueueHead,
    )
}
