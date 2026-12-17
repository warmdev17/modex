package dev.modex

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.isActive
import kotlin.math.ceil

internal data class StreamingMarkdownSplit(
    val stableBlocks: List<String>,
    val activeTail: String,
)

private const val STREAM_UNBROKEN_THRESHOLD = 2048
private const val STREAM_UNBROKEN_CHUNK_TARGET = 1500

private val TABLE_SEP_LINE_REGEX = Regex("""^:?-{2,}:?(?:\s*\|\s*:?-{2,}:?)+$""")

/** Advances the visual reveal length smoothly based on queue backlog and elapsed frame time. */
internal fun advanceStreamingReveal(target: String, currentLength: Int, elapsedMs: Long): Int {
    if (target.isEmpty()) return 0
    val cur = currentLength.coerceIn(0, target.length)
    if (cur >= target.length) return target.length
    // When Compose layout drops below ~8 fps (e.g., giant zero-newline dumps on low-end devices),
    // snap to target instead of compounding multi-hundred-ms re-layouts across extra frames.
    if (elapsedMs >= 120L) return target.length

    val backlog = target.length - cur
    val dt = elapsedMs.coerceIn(1L, 100L)
    val frames = dt / 16.0

    val minStep = maxOf(3, ceil(3.0 * frames).toInt())
    val proportional = ceil(backlog * (dt / 120.0)).toInt()
    val baseCap = ceil(48.0 * frames).toInt()
    val cap = if (backlog <= 1200) {
        baseCap
    } else {
        maxOf(baseCap, ceil(backlog * (dt / 180.0)).toInt())
    }
    val step = maxOf(minStep, proportional).coerceAtMost(cap)

    var next = (cur + step).coerceAtMost(target.length)

    if (step >= 4 && next < target.length) {
        val lookahead = minOf(4, target.length - next)
        for (offset in 0 until lookahead) {
            val ch = target[next + offset]
            if (ch == ' ' || ch == '\n' || ch == '\t') {
                next = minOf(next + offset + 1, target.length)
                break
            }
        }
    }

    while (next < target.length && next > cur && Character.isHighSurrogate(target[next - 1])) {
        next++
    }
    while (next < target.length) {
        if (next > 0 && target[next - 1] == '\u200D') {
            val joinedCp = Character.codePointAt(target, next)
            next += Character.charCount(joinedCp)
            continue
        }
        val cp = Character.codePointAt(target, next)
        val cpLen = Character.charCount(cp)
        if (cp == 0x200D) {
            next++
            if (next < target.length) {
                val joinedCp = Character.codePointAt(target, next)
                next += Character.charCount(joinedCp)
            }
            continue
        }
        val type = Character.getType(cp).toByte()
        if (type == Character.NON_SPACING_MARK ||
            type == Character.COMBINING_SPACING_MARK ||
            type == Character.ENCLOSING_MARK ||
            cp in 0x1F3FB..0x1F3FF
        ) {
            next += cpLen
            continue
        }
        if (cp in 0x1F1E6..0x1F1FF && next >= 2) {
            var riBefore = 0
            var scan = next
            while (scan >= 2) {
                val prevCp = Character.codePointBefore(target, scan)
                if (prevCp in 0x1F1E6..0x1F1FF) {
                    riBefore++
                    scan -= Character.charCount(prevCp)
                } else {
                    break
                }
            }
            if (riBefore % 2 == 1) {
                next += cpLen
                continue
            }
        }
        break
    }

    return next.coerceAtMost(target.length)
}

private data class MarkdownLineSpan(
    val start: Int,
    val contentEnd: Int,
    val end: Int,
    val blank: Boolean,
    val leadingIndent: Int,
    val inFenceAfter: Boolean,
    val tableLike: Boolean,
)

private fun countLeadingSpaces(text: String, start: Int, contentEnd: Int): Int {
    var count = 0
    var i = start
    while (i < contentEnd && text[i] == ' ') {
        count++
        i++
    }
    return count
}

private fun isTableLikeLine(trimmed: String): Boolean {
    if (trimmed.isEmpty() || !trimmed.contains('|')) return false
    return trimmed.startsWith('|') || trimmed.endsWith('|') || TABLE_SEP_LINE_REGEX.matches(trimmed)
}

private fun scanMarkdownLines(text: String): List<MarkdownLineSpan> {
    val lines = ArrayList<MarkdownLineSpan>()
    var inFence = false
    var fenceChar = '\u0000'
    var fenceLen = 0
    var i = 0
    val len = text.length

    while (i < len) {
        val lineStart = i
        var nlIdx = text.indexOf('\n', i)
        val lineEnd = if (nlIdx >= 0) nlIdx + 1 else len
        var contentEnd = if (nlIdx >= 0) nlIdx else len
        if (contentEnd > lineStart && text[contentEnd - 1] == '\r') {
            contentEnd--
        }

        val spaces = countLeadingSpaces(text, lineStart, contentEnd)
        val firstNonSpace = lineStart + spaces
        val hasTabIndent = firstNonSpace < contentEnd && text[firstNonSpace] == '\t'
        val effectiveIndent = if (hasTabIndent) 4 else spaces

        val trimmedStart = text.substring(firstNonSpace, contentEnd)
        val blank = trimmedStart.isBlank()

        if (!blank && effectiveIndent <= 3) {
            val ch = trimmedStart[0]
            if (ch == '`' || ch == '~') {
                var run = 0
                while (run < trimmedStart.length && trimmedStart[run] == ch) {
                    run++
                }
                if (!inFence) {
                    if (run >= 3) {
                        val info = trimmedStart.substring(run)
                        if (ch != '`' || !info.contains('`')) {
                            inFence = true
                            fenceChar = ch
                            fenceLen = run
                        }
                    }
                } else if (ch == fenceChar && run >= fenceLen) {
                    val trailing = trimmedStart.substring(run)
                    if (trailing.isBlank()) {
                        inFence = false
                        fenceChar = '\u0000'
                        fenceLen = 0
                    }
                }
            }
        }

        val trimmed = trimmedStart.trimEnd()
        lines += MarkdownLineSpan(
            start = lineStart,
            contentEnd = contentEnd,
            end = lineEnd,
            blank = blank,
            leadingIndent = effectiveIndent,
            inFenceAfter = inFence,
            tableLike = !inFence && !blank && isTableLikeLine(trimmed),
        )
        i = lineEnd
    }
    return lines
}

/**
 * Splits streaming Markdown into immutable completed top-level blocks and a mutable tail
 * so stable preceding blocks do not get re-parsed on every streaming frame.
 */
internal fun splitStreamingMarkdown(text: String): StreamingMarkdownSplit {
    if (text.isEmpty()) return StreamingMarkdownSplit(emptyList(), "")

    val lines = scanMarkdownLines(text)
    if (lines.isEmpty()) return StreamingMarkdownSplit(emptyList(), text)

    val stableBlocks = ArrayList<String>()
    var regionStart = lines.first().start
    var regionStartLineIdx = 0

    fun emitBoundedRegion(startLineIdx: Int, endLineIdxInclusive: Int, startChar: Int, endChar: Int, isFinal: Boolean): String {
        var curLineIdx = startLineIdx
        var curStart = startChar

        while (endChar - curStart > STREAM_UNBROKEN_THRESHOLD && curLineIdx < endLineIdxInclusive) {
            val targetOffset = curStart + STREAM_UNBROKEN_CHUNK_TARGET
            var chosenIdx = -1
            var firstSafeAfterTarget = -1

            var k = curLineIdx
            while (k < endLineIdxInclusive) {
                val curLine = lines[k]
                val nextLine = lines[k + 1]
                val safeBoundary = !curLine.inFenceAfter && !(curLine.tableLike && nextLine.tableLike)
                if (safeBoundary) {
                    if (curLine.end <= targetOffset) {
                        chosenIdx = k
                    } else if (firstSafeAfterTarget < 0) {
                        firstSafeAfterTarget = k
                    }
                }
                if (curLine.end > targetOffset && chosenIdx >= 0) break
                k++
            }

            val splitIdx = when {
                chosenIdx >= 0 -> chosenIdx
                firstSafeAfterTarget >= 0 -> firstSafeAfterTarget
                else -> -1
            }
            if (splitIdx < 0) break

            val chunk = text.substring(curStart, lines[splitIdx].contentEnd).trimEnd('\r', '\n')
            if (chunk.isNotEmpty()) {
                stableBlocks += chunk
            }
            curLineIdx = splitIdx + 1
            curStart = lines[curLineIdx].start
        }

        return if (isFinal) {
            text.substring(curStart, endChar)
        } else {
            val block = text.substring(curStart, endChar).trimEnd('\r', '\n')
            if (block.isNotEmpty()) stableBlocks += block
            ""
        }
    }

    var idx = 0
    while (idx < lines.size) {
        val line = lines[idx]
        if (line.blank && !line.inFenceAfter && idx > regionStartLineIdx) {
            // Find the previous non-blank line in this region and next non-blank line ahead.
            var prevContentIdx = idx - 1
            while (prevContentIdx >= regionStartLineIdx && lines[prevContentIdx].blank) {
                prevContentIdx--
            }
            var nextNonBlankIdx = idx + 1
            while (nextNonBlankIdx < lines.size && lines[nextNonBlankIdx].blank) {
                nextNonBlankIdx++
            }
            if (prevContentIdx >= regionStartLineIdx && nextNonBlankIdx < lines.size) {
                val nextLine = lines[nextNonBlankIdx]
                if (nextLine.leadingIndent < 4) {
                    emitBoundedRegion(
                        startLineIdx = regionStartLineIdx,
                        endLineIdxInclusive = prevContentIdx,
                        startChar = regionStart,
                        endChar = lines[prevContentIdx].contentEnd,
                        isFinal = false,
                    )
                    regionStartLineIdx = nextNonBlankIdx
                    regionStart = nextLine.start
                    idx = nextNonBlankIdx
                    continue
                }
            }
        }
        idx++
    }

    val activeTail = emitBoundedRegion(
        startLineIdx = regionStartLineIdx,
        endLineIdxInclusive = lines.lastIndex,
        startChar = regionStart,
        endChar = text.length,
        isFinal = true,
    )
    return StreamingMarkdownSplit(stableBlocks, activeTail)
}

/** Pure state holder driving smooth per-frame reveal and synchronous snap resets. */
internal class StreamingRevealState(
    initialKey: String,
    initialText: String,
) {
    var entryKey: String = initialKey
        private set
    var displayedLength: Int = initialText.length
        private set
    var lastRevealedPrefix: String = initialText
        private set

    fun needsSnapReset(entryKey: String, targetText: String, isStreaming: Boolean): Boolean {
        if (entryKey != this.entryKey) return true
        val safeCur = displayedLength.coerceIn(0, targetText.length)
        val prefixMismatch = safeCur > 0 && (
            lastRevealedPrefix.length < safeCur ||
                !targetText.regionMatches(0, lastRevealedPrefix, 0, safeCur)
            )
        return !isStreaming || targetText.length < displayedLength || prefixMismatch
    }

    fun resolveRenderLength(entryKey: String, targetText: String, isStreaming: Boolean): Int {
        if (!isStreaming || needsSnapReset(entryKey, targetText, isStreaming)) {
            return targetText.length
        }
        return displayedLength.coerceIn(0, targetText.length)
    }

    fun snap(entryKey: String, targetText: String) {
        this.entryKey = entryKey
        displayedLength = targetText.length
        lastRevealedPrefix = targetText
    }

    fun advanceFrame(targetText: String, elapsedMs: Long): Boolean {
        val cur = displayedLength.coerceIn(0, targetText.length)
        if (cur >= targetText.length) return false
        val next = advanceStreamingReveal(targetText, cur, elapsedMs)
        displayedLength = next
        lastRevealedPrefix = targetText.substring(0, next)
        return next < targetText.length
    }
}

@Composable
internal fun rememberPacedStreamingText(
    entryKey: String,
    targetText: String,
    isStreaming: Boolean,
): String {
    val state = remember(entryKey) { StreamingRevealState(entryKey, targetText) }
    var renderLen by remember(entryKey) { mutableIntStateOf(targetText.length) }
    val latestTargetState = rememberUpdatedState(targetText)

    val needsSnap = state.needsSnapReset(entryKey, targetText, isStreaming)
    val effectiveLen = state.resolveRenderLength(entryKey, targetText, isStreaming)

    SideEffect {
        if (needsSnap) {
            state.snap(entryKey, targetText)
            if (renderLen != targetText.length) {
                renderLen = targetText.length
            }
        }
    }

    LaunchedEffect(entryKey, isStreaming) {
        if (!isStreaming) return@LaunchedEffect
        while (isActive) {
            val currentTarget = latestTargetState.value
            if (state.displayedLength >= currentTarget.length) {
                snapshotFlow { latestTargetState.value.length }
                    .first { len -> len > state.displayedLength }
            }
            var lastWallNanos = System.nanoTime()
            if (state.displayedLength < latestTargetState.value.length) {
                val more = state.advanceFrame(latestTargetState.value, 16L)
                renderLen = state.displayedLength
                if (!more) continue
            }
            while (isActive && state.displayedLength < latestTargetState.value.length) {
                withFrameNanos { }
                val nowNanos = System.nanoTime()
                val elapsedMs = ((nowNanos - lastWallNanos) / 1_000_000L).coerceAtLeast(1L)
                lastWallNanos = nowNanos
                val target = latestTargetState.value
                val more = state.advanceFrame(target, elapsedMs)
                renderLen = state.displayedLength
                if (!more) break
            }
        }
    }

    if (!isStreaming) return targetText
    // Read renderLen so Compose subscribes to frame-by-frame updates while effectiveLen stays synchronous on snap.
    val subscribedLen = renderLen.coerceIn(0, targetText.length)
    val finalLen = if (needsSnap) effectiveLen else subscribedLen
    return targetText.substring(0, finalLen)
}
