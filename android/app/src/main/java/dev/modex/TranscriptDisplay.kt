package dev.modex

import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.text.TextRange

internal sealed class TranscriptDisplayItem {
    abstract val key: String
    data class Entry(override val key: String, val entry: ChatEntry) : TranscriptDisplayItem()
    data class DiffSummary(
        override val key: String,
        val summary: TurnDiffSummary,
        val sourceEntries: List<ChatEntry> = emptyList(),
    ) : TranscriptDisplayItem()
    data class ActivityGroup(
        override val key: String,
        val entries: List<ChatEntry>,
        val running: Boolean,
        val hasError: Boolean,
    ) : TranscriptDisplayItem() {
        val errorCount: Int get() = entries.count(::isWorkEntryFailed)
    }
    data class TurnSummary(
        override val key: String,
        val turnKey: String,
        val turnId: String,
        val bundle: TurnActivityBundle,
        val focusStepKey: String?,
        val showPromptWorkTimer: Boolean = false,
        val diffAdded: Int = 0,
        val diffRemoved: Int = 0,
        val emptyReply: Boolean = false,
    ) : TranscriptDisplayItem()
    data class LiveTurn(
        override val key: String,
        val turnKey: String,
        val turnId: String,
        val focusStepKey: String?,
        val hasSteps: Boolean = false,
    ) : TranscriptDisplayItem()
}

internal fun isWorkEntryFailed(entry: ChatEntry): Boolean {
    val interrupted = entry.status in listOf("interrupted", "cancelled", "canceled")
    return !interrupted && (entry.status in listOf("failed", "declined") || (entry.exitCode != null && entry.exitCode != 0))
}

private fun transcriptKey(namespace: String, vararg parts: String): String = buildString {
    append(namespace)
    parts.forEach { part -> append(':').append(part.length).append(':').append(part) }
}

internal fun shouldAutoLoadEarlier(
    totalItemsCount: Int,
    lastVisibleItemIndex: Int,
    displayItemsEmpty: Boolean,
    openAtLatest: Boolean,
    followLatest: Boolean,
    allowAutoLoadEarlier: Boolean,
    requestingOlder: Boolean,
    prefetchThreshold: Int = 12,
): Boolean {
    if (requestingOlder || totalItemsCount <= 0) return false
    if (displayItemsEmpty) return true
    val remainingBeforeTop = (totalItemsCount - 1) - lastVisibleItemIndex
    return !openAtLatest && !followLatest && allowAutoLoadEarlier && remainingBeforeTop <= prefetchThreshold
}

internal fun resolveReversedDisplayIndex(
    displayItemsSize: Int,
    footerItemCount: Int,
    displayItemIndex: Int,
): Int {
    if (displayItemsSize <= 0) return 0
    val clamped = displayItemIndex.coerceIn(0, displayItemsSize - 1)
    return footerItemCount + (displayItemsSize - 1 - clamped)
}

internal fun buildTranscriptDisplayItems(
    timeline: List<ChatEntry>,
): List<TranscriptDisplayItem> {
    val result = mutableListOf<TranscriptDisplayItem>()
    val pendingFileChanges = mutableListOf<ChatEntry>()
    val pendingWork = mutableListOf<ChatEntry>()
    val keyCounts = mutableMapOf<String, Int>()
    var workStartedFirst: Boolean? = null

    fun uniqueKey(base: String): String {
        val occurrence = keyCounts.getOrDefault(base, 0)
        keyCounts[base] = occurrence + 1
        return if (occurrence == 0) base else "$base:duplicate:$occurrence"
    }

    fun entryIdentity(entry: ChatEntry): Pair<String, String> {
        val identity = if (entry.id.isBlank()) entry.toJson().toString().hashCode().toString() else entry.id
        val ns = if (entry.id.isBlank()) "legacy" else "message"
        return ns to identity
    }

    fun entryKey(entry: ChatEntry): String {
        val (ns, identity) = entryIdentity(entry)
        return uniqueKey(transcriptKey(ns, entry.turnId, identity))
    }

    fun flushWorkGroup() {
        if (pendingWork.isEmpty()) return
        val first = pendingWork.first()
        val (_, firstIdentity) = entryIdentity(first)
        result += TranscriptDisplayItem.ActivityGroup(
            key = uniqueKey(transcriptKey("actgrp", first.turnId, firstIdentity)),
            entries = pendingWork.toList(),
            running = pendingWork.any { it.status == "inProgress" },
            hasError = pendingWork.any(::isWorkEntryFailed),
        )
        pendingWork.clear()
    }

    fun flushDiffs() {
        if (pendingFileChanges.isEmpty()) return
        val summary = summarizeTurnFileChanges(pendingFileChanges)
        if (summary != null) {
            result += TranscriptDisplayItem.DiffSummary(
                key = uniqueKey(transcriptKey("diff", summary.key)),
                summary = summary,
                sourceEntries = pendingFileChanges.toList(),
            )
        } else {
            pendingFileChanges.forEach { entry ->
                result += TranscriptDisplayItem.Entry(entryKey(entry), entry)
            }
        }
        pendingFileChanges.clear()
    }

    fun flushSpan() {
        val workRunning = pendingWork.any { it.status == "inProgress" }
        if (workRunning || workStartedFirst == false) {
            flushDiffs()
            flushWorkGroup()
        } else {
            flushWorkGroup()
            flushDiffs()
        }
        workStartedFirst = null
    }

    timeline.forEach { entry ->
        when {
            entry.role == "command" || entry.role == "web" -> {
                if (pendingFileChanges.isNotEmpty()) flushDiffs()
                if (workStartedFirst == null) workStartedFirst = true
                pendingWork += entry
            }
            entry.role == "file_change" && entry.status != "inProgress" -> {
                if (pendingWork.isNotEmpty()) flushWorkGroup()
                if (workStartedFirst == null) workStartedFirst = false
                pendingFileChanges += entry
            }
            else -> {
                flushSpan()
                result += TranscriptDisplayItem.Entry(entryKey(entry), entry)
            }
        }
    }
    flushSpan()
    return result
}

private data class ConsolidatedTurnBucket(
    val prompt: ChatEntry?,
    val promptEntryKey: String?,
    val entries: MutableList<ChatEntry> = mutableListOf(),
    val workEntryKeys: MutableList<String> = mutableListOf(),
)

internal fun buildConsolidatedTranscriptItems(
    entries: List<ChatEntry>,
    turnActivities: TurnActivityIndex,
    activeTurnId: String,
    busy: Boolean,
): List<TranscriptDisplayItem> {
    val result = mutableListOf<TranscriptDisplayItem>()
    val keyCounts = mutableMapOf<String, Int>()
    val entryKeyOccurrences = mutableMapOf<String, Int>()
    val buckets = mutableListOf<ConsolidatedTurnBucket>()

    fun uniqueKey(base: String): String {
        val occurrence = keyCounts.getOrDefault(base, 0)
        keyCounts[base] = occurrence + 1
        return if (occurrence == 0) base else "$base:duplicate:$occurrence"
    }

    fun entryKey(entry: ChatEntry): String {
        val identity = if (entry.id.isBlank()) entry.toJson().toString().hashCode().toString() else entry.id
        val ns = if (entry.id.isBlank()) "legacy" else "message"
        return uniqueKey(transcriptKey(ns, entry.turnId, identity))
    }

    fun nextActivityEntryKey(entry: ChatEntry): String {
        val base = turnActivityEntryBaseKey(entry)
        val seen = entryKeyOccurrences.getOrDefault(base, 0)
        entryKeyOccurrences[base] = seen + 1
        return if (seen == 0) base else "$base:occ:$seen"
    }

    for (entry in entries) {
        if (entry.role == "agent_activity") continue
        when (entry.role) {
            "You" -> {
                buckets += ConsolidatedTurnBucket(
                    prompt = entry,
                    promptEntryKey = nextActivityEntryKey(entry),
                )
            }
            "reasoning", "command", "web", "file_change", "turn_summary" -> {
                if (entry.role == "reasoning" && entry.text.isBlank()) continue
                if (buckets.isEmpty()) {
                    buckets += ConsolidatedTurnBucket(prompt = null, promptEntryKey = null)
                }
                val bucket = buckets.last()
                bucket.entries += entry
                bucket.workEntryKeys += nextActivityEntryKey(entry)
            }
            else -> {
                if (buckets.isEmpty()) {
                    buckets += ConsolidatedTurnBucket(prompt = null, promptEntryKey = null)
                }
                buckets.last().entries += entry
            }
        }
    }

    val lastBucketIdx = buckets.lastIndex
    var emittedLiveTurn = false
    buckets.forEachIndexed { idx, bucket ->
        val isLastBucket = idx == lastBucketIdx
        val prompt = bucket.prompt
        val hasInProgressWork = bucket.entries.any {
            it.status == "inProgress" && it.role in listOf("reasoning", "command", "web", "file_change")
        }
        val hasCompletedResponse = bucket.entries.any {
            it.role in listOf("Codex", "Assistant", "plan") && it.status == "completed"
        }
        val isActiveBucket = if (!busy || !isLastBucket) {
            false
        } else if (prompt != null) {
            prompt.status == "inProgress" ||
                (activeTurnId.isNotBlank() && prompt.turnId == activeTurnId) ||
                hasInProgressWork ||
                (prompt.status.isBlank() && !hasCompletedResponse)
        } else {
            hasInProgressWork ||
                (activeTurnId.isNotBlank() && bucket.entries.any { it.turnId == activeTurnId })
        }

        if (prompt != null) {
            result += TranscriptDisplayItem.Entry(entryKey(prompt), prompt)
        }

        val bundle = bucket.promptEntryKey?.let { turnActivities.byEntryKey[it] }
            ?: bucket.workEntryKeys.firstNotNullOfOrNull { turnActivities.byEntryKey[it] }
            ?: prompt?.let { turnActivities.forPrompt(it) }
            ?: bucket.entries.firstOrNull { it.turnId.isNotBlank() }?.turnId?.let { turnActivities.byTurnId[it] }

        if (!isActiveBucket && bundle != null && (bundle.steps.isNotEmpty() || bundle.summaryMeta != null)) {
            val (diffAdded, diffRemoved) = resolveBundleDiffTotals(bundle)
            val resolvedTurnId = prompt?.turnId?.takeIf(String::isNotBlank)
                ?: bucket.entries.firstOrNull { it.role == "turn_summary" && it.turnId.isNotBlank() }?.turnId
                ?: bundle.steps.firstOrNull { it.entry.turnId.isNotBlank() }?.entry?.turnId.orEmpty()
            val hasVisibleReply = bucket.entries.any {
                it.role !in listOf("reasoning", "command", "web", "file_change", "agent_activity", "turn_summary") &&
                    (it.text.isNotBlank() || it.attachments.isNotEmpty())
            }
            result += TranscriptDisplayItem.TurnSummary(
                key = uniqueKey("turn-act:${bundle.turnKey}"),
                turnKey = bundle.turnKey,
                turnId = resolvedTurnId,
                bundle = bundle,
                focusStepKey = bundle.steps.firstOrNull { it.failed }?.key,
                showPromptWorkTimer = prompt != null && prompt.status != "inProgress" && prompt.status.isNotBlank(),
                diffAdded = diffAdded,
                diffRemoved = diffRemoved,
                emptyReply = prompt != null && !hasVisibleReply,
            )
        }

        bucket.entries.forEach { entry ->
            if (entry.role !in listOf("reasoning", "command", "web", "file_change", "turn_summary")) {
                result += TranscriptDisplayItem.Entry(entryKey(entry), entry)
            }
        }

        if (isActiveBucket) {
            val resolvedTurnId = prompt?.turnId?.takeIf(String::isNotBlank)
                ?: activeTurnId.takeIf(String::isNotBlank)
                ?: bundle?.steps?.firstOrNull { it.entry.turnId.isNotBlank() }?.entry?.turnId.orEmpty()
            val resolvedTurnKey = bundle?.turnKey.orEmpty()
            val liveKeyId = resolvedTurnKey.ifBlank { resolvedTurnId.ifBlank { "active" } }
            result += TranscriptDisplayItem.LiveTurn(
                key = uniqueKey("live-turn:$liveKeyId"),
                turnKey = resolvedTurnKey,
                turnId = resolvedTurnId,
                focusStepKey = bundle?.steps?.lastOrNull { it.running }?.key ?: bundle?.steps?.lastOrNull()?.key,
                hasSteps = bundle?.steps?.isNotEmpty() == true,
            )
            emittedLiveTurn = true
        }
    }

    if (busy && !emittedLiveTurn) {
        val fallbackBundle = activeTurnId.takeIf(String::isNotBlank)?.let { turnActivities.byTurnId[it] }
        val fallbackTurnKey = fallbackBundle?.turnKey.orEmpty()
        val liveKeyId = fallbackTurnKey.ifBlank { activeTurnId.ifBlank { "active" } }
        result += TranscriptDisplayItem.LiveTurn(
            key = uniqueKey("live-turn:$liveKeyId"),
            turnKey = fallbackTurnKey,
            turnId = activeTurnId,
            focusStepKey = fallbackBundle?.steps?.lastOrNull { it.running }?.key ?: fallbackBundle?.steps?.lastOrNull()?.key,
            hasSteps = fallbackBundle?.steps?.isNotEmpty() == true,
        )
    }

    return result
}

internal fun wordRangeAt(text: String, offset: Int): TextRange {
    if (text.isEmpty()) return TextRange.Zero
    val clamped = offset.coerceIn(0, text.length)
    fun isWordChar(c: Char) = c.isLetterOrDigit() || c == '_'
    val index = when {
        clamped < text.length && isWordChar(text[clamped]) -> clamped
        clamped > 0 && isWordChar(text[clamped - 1]) -> clamped - 1
        clamped < text.length && !text[clamped].isWhitespace() -> clamped
        clamped > 0 && !text[clamped - 1].isWhitespace() -> clamped - 1
        else -> return TextRange(clamped, clamped)
    }
    val matchWord = isWordChar(text[index])
    var start = index
    while (start > 0 && if (matchWord) isWordChar(text[start - 1]) else (!text[start - 1].isWhitespace() && !isWordChar(text[start - 1]))) {
        start--
    }
    var end = index + 1
    while (end < text.length && if (matchWord) isWordChar(text[end]) else (!text[end].isWhitespace() && !isWordChar(text[end]))) {
        end++
    }
    return TextRange(start, end)
}

@Composable
internal fun Modifier.observeQuickTap(onTap: () -> Unit): Modifier {
    val currentOnTap by rememberUpdatedState(onTap)
    return pointerInput(Unit) {
        awaitEachGesture {
            val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Final)
            val downPos = down.position
            val downTime = down.uptimeMillis
            var moved = false
            var multiTouch = false
            var anyConsumed = down.isConsumed
            var upTime = downTime
            while (true) {
                val event = awaitPointerEvent(PointerEventPass.Final)
                if (event.changes.size > 1) multiTouch = true
                val change = event.changes.firstOrNull { it.id == down.id }
                if (change != null) {
                    if (change.isConsumed) anyConsumed = true
                    if ((change.position - downPos).getDistance() > viewConfiguration.touchSlop) {
                        moved = true
                    }
                    if (!change.pressed) {
                        upTime = change.uptimeMillis
                    }
                }
                if (event.changes.none { it.pressed }) break
            }
            if (!moved && !multiTouch && !anyConsumed && (upTime - downTime) <= 280L) {
                currentOnTap()
            }
        }
    }
}
