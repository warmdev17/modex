package dev.modex

import androidx.compose.foundation.text.input.OutputTransformation
import androidx.compose.foundation.text.input.TextFieldBuffer
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration

internal const val COMPOSER_MARKDOWN_LIMIT = 16_384

internal data class ComposerStyleSpan(
    val start: Int,
    val end: Int,
    val style: SpanStyle,
)

internal class MarkdownComposerOutputTransformation(
    private val palette: ModexPalette,
    private val syntax: SyntaxPalette,
) : OutputTransformation {
    @Volatile
    private var cache: Pair<String, List<ComposerStyleSpan>> = "" to emptyList()

    override fun TextFieldBuffer.transformOutput() {
        val len = length
        if (len == 0 || len > COMPOSER_MARKDOWN_LIMIT) return
        val snapshot = asCharSequence().toString()
        val current = cache
        val spans = if (snapshot == current.first) {
            current.second
        } else {
            computeComposerMarkdownSpans(snapshot, palette, syntax).also {
                cache = snapshot to it
            }
        }
        for (span in spans) {
            if (span.start >= 0 && span.end > span.start && span.end <= len) {
                addStyle(span.style, span.start, span.end)
            }
        }
    }
}

internal fun computeComposerMarkdownSpans(
    text: String,
    palette: ModexPalette = CatppuccinMochaPalette,
    syntax: SyntaxPalette = CatppuccinMochaSyntax,
): List<ComposerStyleSpan> {
    if (text.isEmpty() || text.length > COMPOSER_MARKDOWN_LIMIT) return emptyList()

    val syntaxDim = SpanStyle(color = palette.overlay)
    val headingMarker = SpanStyle(color = palette.overlay, fontWeight = FontWeight.SemiBold)
    val headingBody = SpanStyle(color = palette.accent, fontWeight = FontWeight.Bold)
    val quoteMarker = SpanStyle(color = palette.accent, fontWeight = FontWeight.SemiBold)
    val quoteBody = SpanStyle(color = palette.subtext, fontStyle = FontStyle.Italic)
    val listMarker = SpanStyle(color = palette.accent, fontWeight = FontWeight.SemiBold)
    val checkboxDone = SpanStyle(color = palette.success, fontFamily = FontFamily.Monospace, fontWeight = FontWeight.SemiBold)
    val checkboxOpen = SpanStyle(color = palette.overlay, fontFamily = FontFamily.Monospace)
    val fenceMarker = SpanStyle(color = palette.overlay, fontFamily = FontFamily.Monospace)
    val fenceCode = SpanStyle(color = palette.text, fontFamily = FontFamily.Monospace, background = palette.crust)
    val inlineCodeMarker = SpanStyle(color = palette.overlay, fontFamily = FontFamily.Monospace, fontStyle = FontStyle.Normal, background = palette.surface)
    val inlineCodeBody = SpanStyle(color = palette.text, fontFamily = FontFamily.Monospace, fontStyle = FontStyle.Normal, background = palette.surface)
    val boldStyle = SpanStyle(fontWeight = FontWeight.Bold)
    val italicStyle = SpanStyle(fontStyle = FontStyle.Italic)
    val boldItalicStyle = SpanStyle(fontWeight = FontWeight.Bold, fontStyle = FontStyle.Italic)
    val strikeStyle = SpanStyle(color = palette.subtext, textDecoration = TextDecoration.LineThrough)
    val linkLabel = SpanStyle(color = palette.accent, textDecoration = TextDecoration.Underline)
    val linkUrl = SpanStyle(color = palette.subtext)

    val out = ArrayList<ComposerStyleSpan>(24)
    fun emit(start: Int, end: Int, style: SpanStyle) {
        if (start >= 0 && end > start && end <= text.length) {
            out.add(ComposerStyleSpan(start, end, style))
        }
    }

    fun scanInline(
        start: Int,
        end: Int,
        depth: Int = 0,
        failedTicks: MutableSet<Int>? = null,
        failedDelims: MutableSet<Int>? = null,
    ) {
        var lineFailedTicks = failedTicks
        var lineFailedDelims = failedDelims
        var i = start
        while (i < end) {
            val ch = text[i]
            if (ch == '\\' && i + 1 < end) {
                i += 2
                continue
            }
            if (ch == '`') {
                var ticks = 0
                while (i + ticks < end && text[i + ticks] == '`') ticks++
                val close = if (lineFailedTicks?.contains(ticks) == true) {
                    -1
                } else {
                    findClosingTicks(text, i + ticks, end, ticks).also { found ->
                        if (found < 0) {
                            if (lineFailedTicks == null) lineFailedTicks = HashSet(4)
                            lineFailedTicks!!.add(ticks)
                        }
                    }
                }
                if (close > i + ticks) {
                    emit(i, i + ticks, inlineCodeMarker)
                    emit(i + ticks, close, inlineCodeBody)
                    emit(close, close + ticks, inlineCodeMarker)
                    i = close + ticks
                    continue
                }
                i += ticks.coerceAtLeast(1)
                continue
            }
            if (ch == '[') {
                val link = parseInlineLink(text, i, end)
                if (link != null) {
                    emit(i, i + 1, syntaxDim)
                    emit(i + 1, link.closeBracket, linkLabel)
                    emit(link.closeBracket, link.closeBracket + 2, syntaxDim)
                    emit(link.closeBracket + 2, link.closeParen, linkUrl)
                    emit(link.closeParen, link.closeParen + 1, syntaxDim)
                    i = link.closeParen + 1
                    continue
                }
            }
            if (ch == '~' && i + 1 < end && text[i + 1] == '~') {
                val key = ('~'.code shl 3) or 2
                val close = if (lineFailedDelims?.contains(key) == true) {
                    DELIM_SCANNED_MISS
                } else {
                    findClosingDelimiter(text, i, end, '~', 2, requireWordBoundary = false, failedTicks = lineFailedTicks) { miss ->
                        if (lineFailedTicks == null) lineFailedTicks = HashSet(4)
                        lineFailedTicks!!.add(miss)
                    }.also { found ->
                        if (found == DELIM_SCANNED_MISS) {
                            if (lineFailedDelims == null) lineFailedDelims = HashSet(6)
                            lineFailedDelims!!.add(key)
                        }
                    }
                }
                if (close > i + 2) {
                    emit(i, i + 2, syntaxDim)
                    emit(i + 2, close, strikeStyle)
                    if (depth < 2) scanInline(i + 2, close, depth + 1)
                    emit(close, close + 2, syntaxDim)
                    i = close + 2
                    continue
                }
                i += 2
                continue
            }
            if (ch == '*' || ch == '_') {
                var runLen = 0
                while (i + runLen < end && text[i + runLen] == ch) runLen++
                if (runLen in 1..3) {
                    val key = (ch.code shl 3) or runLen
                    val close = if (lineFailedDelims?.contains(key) == true) {
                        DELIM_SCANNED_MISS
                    } else {
                        findClosingDelimiter(text, i, end, ch, runLen, requireWordBoundary = ch == '_', failedTicks = lineFailedTicks) { miss ->
                            if (lineFailedTicks == null) lineFailedTicks = HashSet(4)
                            lineFailedTicks!!.add(miss)
                        }.also { found ->
                            if (found == DELIM_SCANNED_MISS) {
                                if (lineFailedDelims == null) lineFailedDelims = HashSet(6)
                                lineFailedDelims!!.add(key)
                            }
                        }
                    }
                    if (close > i + runLen) {
                        val contentStyle = when (runLen) {
                            3 -> boldItalicStyle
                            2 -> boldStyle
                            else -> italicStyle
                        }
                        emit(i, i + runLen, syntaxDim)
                        emit(i + runLen, close, contentStyle)
                        if (depth < 2) scanInline(i + runLen, close, depth + 1)
                        emit(close, close + runLen, syntaxDim)
                        i = close + runLen
                        continue
                    }
                }
                i += runLen.coerceAtLeast(1)
                continue
            }
            i++
        }
    }

    var inFence = false
    var fenceChar = '`'
    var fenceLen = 0
    var fenceLanguage = ""
    var fenceBodyStart = -1
    var prevLineEnd = 0

    fun emitFencedCode(bodyStart: Int, bodyEnd: Int, language: String) {
        if (bodyStart !in 0 until bodyEnd) return
        emit(bodyStart, bodyEnd, fenceCode)
        if (language.isNotEmpty()) {
            for (token in tokenizeCode(text.substring(bodyStart, bodyEnd), language, syntax)) {
                emit(bodyStart + token.start, bodyStart + token.end, token.style)
            }
        }
    }

    var lineStart = 0
    while (lineStart <= text.length) {
        val nl = text.indexOf('\n', lineStart)
        val rawLineEnd = if (nl < 0) text.length else nl
        val lineEnd = if (rawLineEnd > lineStart && text[rawLineEnd - 1] == '\r') rawLineEnd - 1 else rawLineEnd
        val nextLineStart = if (nl < 0) text.length + 1 else nl + 1

        var indent = 0
        while (indent < 3 && lineStart + indent < lineEnd && text[lineStart + indent] == ' ') indent++
        val content = lineStart + indent

        if (!inFence) {
            val fence = parseFenceOpening(text, content, lineEnd)
            if (fence != null) {
                emit(lineStart, lineEnd, fenceMarker)
                inFence = true
                fenceChar = fence.char
                fenceLen = fence.length
                fenceLanguage = fence.language
                fenceBodyStart = nextLineStart.coerceAtMost(text.length)
                prevLineEnd = lineEnd
                lineStart = nextLineStart
                continue
            }
        } else {
            if (isFenceClosing(text, content, lineEnd, fenceChar, fenceLen)) {
                emitFencedCode(fenceBodyStart, prevLineEnd, fenceLanguage)
                emit(lineStart, lineEnd, fenceMarker)
                inFence = false
                fenceLanguage = ""
                fenceBodyStart = -1
                prevLineEnd = lineEnd
                lineStart = nextLineStart
                continue
            }
            prevLineEnd = lineEnd
            lineStart = nextLineStart
            continue
        }

        if (content < lineEnd) {
            when {
                isThematicBreak(text, content, lineEnd) -> {
                    emit(lineStart, lineEnd, syntaxDim)
                }
                else -> {
                    val headingEnd = parseAtxHeadingMarkerEnd(text, content, lineEnd)
                    val quoteEnd = if (headingEnd < 0) parseBlockquoteMarkerEnd(text, content, lineEnd) else -1
                    val listEnd = if (headingEnd < 0 && quoteEnd < 0) parseListMarkerEnd(text, content, lineEnd) else -1
                    when {
                        headingEnd > content -> {
                            emit(lineStart, headingEnd, headingMarker)
                            emit(headingEnd, lineEnd, headingBody)
                            scanInline(headingEnd, lineEnd)
                        }
                        quoteEnd > content -> {
                            emit(content, quoteEnd, quoteMarker)
                            val bodyStart = if (quoteEnd < lineEnd && text[quoteEnd] == ' ') quoteEnd + 1 else quoteEnd
                            emit(bodyStart, lineEnd, quoteBody)
                            scanInline(bodyStart, lineEnd)
                        }
                        listEnd > content -> {
                            emit(content, listEnd, listMarker)
                            var bodyStart = listEnd
                            while (bodyStart < lineEnd && (text[bodyStart] == ' ' || text[bodyStart] == '\t')) bodyStart++
                            if (bodyStart + 3 <= lineEnd &&
                                text[bodyStart] == '[' &&
                                text[bodyStart + 2] == ']' &&
                                (bodyStart + 3 == lineEnd || text[bodyStart + 3] == ' ')
                            ) {
                                val flag = text[bodyStart + 1]
                                if (flag == 'x' || flag == 'X' || flag == ' ') {
                                    emit(bodyStart, bodyStart + 3, if (flag == ' ') checkboxOpen else checkboxDone)
                                    bodyStart = (bodyStart + 4).coerceAtMost(lineEnd)
                                }
                            }
                            scanInline(bodyStart, lineEnd)
                        }
                        else -> scanInline(lineStart, lineEnd)
                    }
                }
            }
        }

        prevLineEnd = lineEnd
        lineStart = nextLineStart
    }

    if (inFence) {
        emitFencedCode(fenceBodyStart, text.length, fenceLanguage)
    }

    return out
}

private data class FenceOpening(val char: Char, val length: Int, val language: String)
private data class InlineLinkMatch(val closeBracket: Int, val closeParen: Int)

private fun parseFenceOpening(text: String, start: Int, end: Int): FenceOpening? {
    if (start >= end) return null
    val ch = text[start]
    if (ch != '`' && ch != '~') return null
    var len = 0
    while (start + len < end && text[start + len] == ch) len++
    if (len < 3) return null
    if (ch == '`') {
        for (i in start + len until end) {
            if (text[i] == '`') return null
        }
    }
    var infoStart = start + len
    while (infoStart < end && (text[infoStart] == ' ' || text[infoStart] == '\t')) infoStart++
    var infoEnd = infoStart
    while (infoEnd < end && text[infoEnd] != ' ' && text[infoEnd] != '\t') infoEnd++
    val language = if (infoEnd > infoStart) text.substring(infoStart, infoEnd) else ""
    return FenceOpening(ch, len, language)
}

private fun isFenceClosing(text: String, start: Int, end: Int, ch: Char, minLen: Int): Boolean {
    var len = 0
    while (start + len < end && text[start + len] == ch) len++
    if (len < minLen) return false
    for (i in start + len until end) {
        if (text[i] != ' ' && text[i] != '\t') return false
    }
    return true
}

private fun isThematicBreak(text: String, start: Int, end: Int): Boolean {
    val ch = text[start]
    if (ch != '-' && ch != '*' && ch != '_') return false
    var count = 0
    for (i in start until end) {
        val c = text[i]
        when {
            c == ch -> count++
            c == ' ' || c == '\t' -> Unit
            else -> return false
        }
    }
    return count >= 3
}

private fun parseAtxHeadingMarkerEnd(text: String, start: Int, end: Int): Int {
    var hashes = 0
    while (start + hashes < end && text[start + hashes] == '#' && hashes <= 6) hashes++
    if (hashes !in 1..6) return -1
    val afterHashes = start + hashes
    if (afterHashes >= end || (text[afterHashes] != ' ' && text[afterHashes] != '\t')) return -1
    var bodyStart = afterHashes
    while (bodyStart < end && (text[bodyStart] == ' ' || text[bodyStart] == '\t')) bodyStart++
    return bodyStart
}

private fun parseBlockquoteMarkerEnd(text: String, start: Int, end: Int): Int {
    if (start >= end || text[start] != '>') return -1
    var idx = start
    while (idx < end && text[idx] == '>') idx++
    return idx
}

private fun parseListMarkerEnd(text: String, start: Int, end: Int): Int {
    val ch = text[start]
    if ((ch == '-' || ch == '*' || ch == '+') && start + 1 < end && (text[start + 1] == ' ' || text[start + 1] == '\t')) {
        return start + 1
    }
    if (ch.isDigit()) {
        var idx = start
        while (idx < end && text[idx].isDigit() && idx - start < 9) idx++
        if (idx < end && (text[idx] == '.' || text[idx] == ')') && idx + 1 < end && (text[idx + 1] == ' ' || text[idx + 1] == '\t')) {
            return idx + 1
        }
    }
    return -1
}

private fun findClosingTicks(text: String, start: Int, end: Int, ticks: Int): Int {
    var i = start
    while (i < end) {
        if (text[i] == '`') {
            var run = 0
            while (i + run < end && text[i + run] == '`') run++
            if (run == ticks) return i
            i += run
        } else {
            i++
        }
    }
    return -1
}

private fun parseInlineLink(text: String, start: Int, end: Int): InlineLinkMatch? {
    var closeBracket = -1
    var i = start + 1
    while (i < end) {
        when (text[i]) {
            '\\' -> i += 2
            '[' -> return null
            ']' -> {
                closeBracket = i
                break
            }
            else -> i++
        }
    }
    if (closeBracket <= start + 1) return null
    if (closeBracket + 2 >= end || text[closeBracket + 1] != '(') return null
    var closeParen = -1
    var j = closeBracket + 2
    while (j < end) {
        val c = text[j]
        if (c == ')') {
            closeParen = j
            break
        }
        if (c.isWhitespace()) return null
        j++
    }
    if (closeParen <= closeBracket + 2) return null
    return InlineLinkMatch(closeBracket, closeParen)
}

private fun matchesRepeat(text: String, start: Int, ch: Char, len: Int): Boolean {
    for (k in 0 until len) {
        if (text[start + k] != ch) return false
    }
    return true
}

private const val DELIM_SCANNED_MISS = -1
private const val DELIM_INVALID_OPENER = -2

private fun findClosingDelimiter(
    text: String,
    openStart: Int,
    end: Int,
    ch: Char,
    len: Int,
    requireWordBoundary: Boolean,
    failedTicks: Set<Int>? = null,
    onTickMiss: (Int) -> Unit = {},
): Int {
    val innerStart = openStart + len
    if (innerStart >= end || text[innerStart].isWhitespace() || text[innerStart] == ch) return DELIM_INVALID_OPENER
    if (requireWordBoundary && openStart > 0 && text[openStart - 1].isLetterOrDigit()) return DELIM_INVALID_OPENER

    var i = innerStart
    while (i + len <= end) {
        if (text[i] == '\\' && i + 1 < end) {
            i += 2
            continue
        }
        if (text[i] == '`') {
            var ticks = 0
            while (i + ticks < end && text[i + ticks] == '`') ticks++
            val closeTick = if (failedTicks?.contains(ticks) == true) {
                -1
            } else {
                findClosingTicks(text, i + ticks, end, ticks).also { found ->
                    if (found < 0) onTickMiss(ticks)
                }
            }
            if (closeTick > i + ticks) {
                i = closeTick + ticks
                continue
            }
            i += ticks.coerceAtLeast(1)
            continue
        }
        if (text[i] == ch && matchesRepeat(text, i, ch, len)) {
            val prevOk = i > innerStart && !text[i - 1].isWhitespace() && text[i - 1] != ch
            val nextNotSame = i + len == end || text[i + len] != ch
            val boundaryOk = !requireWordBoundary || i + len == end || !text[i + len].isLetterOrDigit()
            if (prevOk && nextNotSame && boundaryOk) return i
            while (i < end && text[i] == ch) i++
            continue
        }
        i++
    }
    return DELIM_SCANNED_MISS
}
