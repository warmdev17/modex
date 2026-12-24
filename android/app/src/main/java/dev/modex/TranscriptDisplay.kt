package dev.modex

import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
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
    firstVisibleItemIndex: Int,
    displayItemsEmpty: Boolean,
    openAtLatest: Boolean,
    followLatest: Boolean,
    allowAutoLoadEarlier: Boolean,
    requestingOlder: Boolean,
): Boolean {
    if (requestingOlder || totalItemsCount <= 0) return false
    if (displayItemsEmpty) return true
    return !openAtLatest && !followLatest && allowAutoLoadEarlier && firstVisibleItemIndex <= 3
}

internal fun resolvePrependAnchorTarget(
    displayItems: List<TranscriptDisplayItem>,
    anchorKey: String?,
    hasOlderHistory: Boolean,
): Int? {
    if (anchorKey.isNullOrBlank()) return null
    val anchorIdx = displayItems.indexOfFirst { it.key == anchorKey }
    if (anchorIdx <= 0) return null
    val headerOffset = if (hasOlderHistory) 1 else 0
    return anchorIdx + headerOffset
}

internal fun buildTranscriptDisplayItems(
    timeline: List<ChatEntry>,
    agentLogMode: AgentLogMode = AgentLogMode.DETAILED,
    diffDisplayMode: DiffDisplayMode = DiffDisplayMode.COMPACT,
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
        if (diffDisplayMode != DiffDisplayMode.HIDDEN) {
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
        when (agentLogMode) {
            AgentLogMode.DETAILED -> {
                if (entry.role == "file_change" && entry.status != "inProgress") {
                    pendingFileChanges += entry
                } else {
                    flushDiffs()
                    result += TranscriptDisplayItem.Entry(entryKey(entry), entry)
                }
            }
            AgentLogMode.GROUPED -> {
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
            AgentLogMode.HIDDEN -> {
                when {
                    entry.role == "command" || entry.role == "web" -> Unit
                    entry.role == "file_change" && entry.status != "inProgress" -> {
                        pendingFileChanges += entry
                    }
                    else -> {
                        flushDiffs()
                        result += TranscriptDisplayItem.Entry(entryKey(entry), entry)
                    }
                }
            }
        }
    }
    flushSpan()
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

internal fun Modifier.observeQuickTap(onTap: () -> Unit): Modifier = pointerInput(onTap) {
    awaitEachGesture {
        val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
        val downPos = down.position
        val downTime = down.uptimeMillis
        var moved = false
        var multiTouch = false
        var upTime = downTime
        while (true) {
            val event = awaitPointerEvent(PointerEventPass.Initial)
            if (event.changes.size > 1) multiTouch = true
            val change = event.changes.firstOrNull { it.id == down.id }
            if (change != null) {
                if ((change.position - downPos).getDistance() > viewConfiguration.touchSlop) {
                    moved = true
                }
                if (!change.pressed) {
                    upTime = change.uptimeMillis
                }
            }
            if (event.changes.none { it.pressed }) break
        }
        if (!moved && !multiTouch && (upTime - downTime) <= 280L) {
            onTap()
        }
    }
}
