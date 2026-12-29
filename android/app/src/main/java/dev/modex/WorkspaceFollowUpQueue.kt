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
    val queuedCountsByThread: Map<String, Int>,
    val queueAllowedOnThread: Boolean,
    val queueEnabledNow: Boolean,
    val queueCanDispatchNow: Boolean,
    val onEnqueue: (String) -> Boolean,
    val onMove: (String, Int) -> Unit,
    val onRemove: (String) -> Unit,
    val onTogglePause: () -> Unit,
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
    viewModel: ModexViewModel? = null,
    chosenReferences: List<PromptReference> = emptyList(),
    onRestoreBrowserTabs: ((List<PromptReference>) -> Unit)? = null,
): WorkspaceFollowUpQueueController {
    var localFollowUpQueues by remember(host) { mutableStateOf<Map<String, ThreadFollowUpQueue>>(emptyMap()) }
    var lastBusySnapshot by remember(host) { mutableStateOf("" to false) }
    val followUpQueues = viewModel?.followUpQueues ?: localFollowUpQueues
    val activeQueue = if (selected.isNotBlank()) followUpQueues[selected] ?: ThreadFollowUpQueue() else ThreadFollowUpQueue()
    val queuedCountsByThread = remember(followUpQueues) {
        followUpQueues.mapValues { it.value.items.size }.filterValues { it > 0 }
    }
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
        activeQueue.items.size < MAX_FOLLOW_UP_QUEUE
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
            val cur = (viewModel?.followUpQueues ?: localFollowUpQueues)[selected] ?: ThreadFollowUpQueue()
            val head = if (viewModel != null) {
                viewModel.dequeueFollowUpFor(selected)
            } else {
                val (popped, nextQueue) = dequeueFollowUp(cur)
                if (popped != null) {
                    val dispatchedQueue = if (nextQueue.items.isEmpty()) nextQueue else nextQueue.copy(paused = false)
                    localFollowUpQueues = if (dispatchedQueue.items.isEmpty()) localFollowUpQueues - selected else localFollowUpQueues + (selected to dispatchedQueue)
                }
                popped
            }
            if (head != null) {
                val nextModel = if (!turnModelOverride) "" else runtime.sessionModel
                val nextEffort = if (!turnModelOverride) "" else runtime.sessionEffort.ifBlank { defaultEffort(runtime.sessionModel) }
                val accepted = if (viewModel != null) {
                    viewModel.sendQueuedFollowUp(head, nextModel, nextEffort)
                } else {
                    composer.onSend(head.text, nextModel, nextEffort, head.references)
                }
                if (!accepted) {
                    val restored = cur.copy(paused = true)
                    if (viewModel != null) {
                        viewModel.restoreFollowUpQueueFor(selected, restored)
                    } else {
                        localFollowUpQueues = localFollowUpQueues + (selected to restored)
                    }
                }
            }
        }
    }

    val latestStatus by rememberUpdatedState(status)
    val latestActiveQueue by rememberUpdatedState(activeQueue)
    val latestDispatchHead by rememberUpdatedState(dispatchQueueHead)

    LaunchedEffect(selected, status, activeQueue.items.size, activeQueue.paused, viewModel) {
        if (selected.isBlank()) return@LaunchedEffect
        if (activeQueue.items.isNotEmpty() && !activeQueue.paused && shouldPauseFollowUpQueueOnStatus(status)) {
            if (viewModel != null) {
                viewModel.setFollowUpPausedFor(selected, true)
            } else {
                localFollowUpQueues = localFollowUpQueues + (selected to setQueuePaused(activeQueue, true))
            }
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
        queuedCountsByThread = queuedCountsByThread,
        queueAllowedOnThread = queueAllowedOnThread,
        queueEnabledNow = queueEnabledNow,
        queueCanDispatchNow = queueCanDispatchNow,
        onEnqueue = { liveText ->
            if (selected.isBlank()) false
            else {
                val queuedFiles = if (attachmentsVisible) composer.attachments else emptyList()
                val queuedRefs = chosenReferences.filter { it.kind == "browser_tab" }
                val enqueued = if (viewModel != null) {
                    viewModel.enqueueFollowUpFor(selected, liveText, queuedFiles, queuedRefs)
                } else {
                    val cur = localFollowUpQueues[selected] ?: ThreadFollowUpQueue()
                    val next = enqueueFollowUp(cur, liveText, attachments = queuedFiles, references = queuedRefs)
                    if (next == null) false
                    else {
                        localFollowUpQueues = localFollowUpQueues + (selected to next)
                        true
                    }
                }
                if (enqueued && queuedFiles.isNotEmpty()) {
                    if (viewModel != null) {
                        viewModel.attachments.sent(selected, queuedFiles.map { it.path }.toSet())
                    } else {
                        queuedFiles.forEach { composer.onRemoveAttachment(it.path) }
                    }
                }
                enqueued
            }
        },
        onMove = { id, delta ->
            if (selected.isNotBlank()) {
                if (viewModel != null) {
                    viewModel.moveFollowUpFor(selected, id, delta)
                } else {
                    val cur = localFollowUpQueues[selected] ?: ThreadFollowUpQueue()
                    val next = moveFollowUp(cur, id, delta)
                    if (next != cur) {
                        localFollowUpQueues = localFollowUpQueues + (selected to next)
                    }
                }
            }
        },
        onRemove = { id ->
            if (selected.isNotBlank()) {
                if (viewModel != null) {
                    viewModel.removeFollowUpFor(selected, id)
                } else {
                    val next = removeFollowUp(localFollowUpQueues[selected] ?: ThreadFollowUpQueue(), id)
                    localFollowUpQueues = if (next.items.isEmpty()) localFollowUpQueues - selected else localFollowUpQueues + (selected to next)
                }
            }
        },
        onTogglePause = {
            if (selected.isNotBlank()) {
                if (viewModel != null) {
                    viewModel.toggleFollowUpPausedFor(selected)
                } else {
                    val cur = localFollowUpQueues[selected] ?: ThreadFollowUpQueue()
                    val next = toggleQueuePaused(cur)
                    if (next != cur) {
                        localFollowUpQueues = localFollowUpQueues + (selected to next)
                    }
                }
            }
        },
        onEdit = { id ->
            if (selected.isNotBlank()) {
                val cur = (viewModel?.followUpQueues ?: localFollowUpQueues)[selected] ?: ThreadFollowUpQueue()
                val item = cur.items.firstOrNull { it.id == id }
                if (item != null) {
                    if (viewModel != null) {
                        viewModel.removeFollowUpFor(selected, id)
                        if (item.attachments.isNotEmpty()) {
                            viewModel.attachments.restoreDrafts(selected, item.attachments)
                        }
                    } else {
                        val next = removeFollowUp(cur, id)
                        localFollowUpQueues = if (next.items.isEmpty()) localFollowUpQueues - selected else localFollowUpQueues + (selected to next)
                    }
                    val merged = if (item.text.isBlank()) {
                        prompt
                    } else if (prompt.isNotBlank() && prompt != item.text) {
                        "$prompt\n${item.text}"
                    } else {
                        item.text
                    }
                    if (item.references.isNotEmpty()) {
                        onRestoreBrowserTabs?.invoke(item.references)
                    }
                    onApplyEdit(merged)
                }
            }
        },
        onClear = {
            if (selected.isNotBlank()) {
                if (viewModel != null) {
                    viewModel.clearFollowUpFor(selected)
                } else {
                    localFollowUpQueues = localFollowUpQueues - selected
                }
            }
        },
        onDispatchNext = dispatchQueueHead,
    )
}
