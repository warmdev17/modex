package dev.modex

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.*
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerInputChange
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.*
import androidx.compose.ui.text.font.*
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.commonmark.node.*
import org.commonmark.parser.Parser
import org.commonmark.ext.gfm.tables.*

private val markdownParser = Parser.builder().extensions(listOf(TablesExtension.create())).build()
internal fun markdownDocument(text: String): Node = markdownParser.parse(text)

internal fun markdownPlainPreview(text: String): String {
    if (text.isBlank()) return ""
    val prefixEnd = if (text.length > 2048 && Character.isHighSurrogate(text[2047])) 2047 else minOf(text.length, 2048)
    val doc = markdownDocument(text.substring(0, prefixEnd))
    val out = StringBuilder()
    fun appendPlain(node: Node) {
        when (node) {
            is org.commonmark.node.Text -> out.append(node.literal)
            is Code -> out.append(node.literal)
            is FencedCodeBlock -> out.append(node.literal).append('\n')
            is IndentedCodeBlock -> out.append(node.literal).append('\n')
            is HtmlBlock -> out.append(node.literal).append('\n')
            is HtmlInline -> out.append(node.literal)
            is SoftLineBreak, is HardLineBreak -> out.append('\n')
            is Image -> node.children().forEach(::appendPlain)
            else -> {
                node.children().forEach(::appendPlain)
                if (node is Block && out.isNotEmpty() && out.last() != '\n') out.append('\n')
            }
        }
    }
    doc.children().forEach { child ->
        appendPlain(child)
        val first = out.toString().lineSequence().firstOrNull { it.isNotBlank() }?.trim()
        if (!first.isNullOrBlank()) return first
    }
    return text.lineSequence().firstOrNull { it.isNotBlank() }?.trim().orEmpty()
}

internal fun isSafeMarkdownLink(url: String): Boolean = try {
    val uri = java.net.URI(url)
    (uri.scheme.equals("https", true) || uri.scheme.equals("http", true)) && !uri.host.isNullOrBlank()
} catch (_: Exception) { false }

private val TEXT_URL_EXTRACT_REGEX = Regex(
    """(?i)(?:\bhttps?://[^\s<>'"`]+|(?<![\w@./-])www\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+(?::\d{1,5})?(?:[/?#][^\s<>'"`]*)?)""",
)
private val HOST_LABEL_REGEX = Regex("""^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$""")

internal fun trimAutolinkCandidate(raw: String): String {
    var end = raw.length
    while (end > 0) {
        val c = raw[end - 1]
        val drop = when (c) {
            '.', ',', ';', ':', '!', '?', '"', '\'', '’', '”' -> true
            ')' -> raw.take(end).count { it == ')' } > raw.take(end).count { it == '(' }
            ']' -> raw.take(end).count { it == ']' } > raw.take(end).count { it == '[' }
            '}' -> raw.take(end).count { it == '}' } > raw.take(end).count { it == '{' }
            else -> false
        }
        if (!drop) break
        end--
    }
    return raw.substring(0, end)
}

/** Normalizes bare http(s):// or www.<domain> links into safe external URLs, excluding loopback hosts. */
internal fun resolveExternalWebUrl(raw: String): String? {
    val trimmed = raw.trim()
    if (trimmed.isEmpty() || trimmed.length > 2048 || trimmed.any { it.isWhitespace() || it.isISOControl() }) return null
    val hasExplicitScheme = trimmed.startsWith("https://", ignoreCase = true) || trimmed.startsWith("http://", ignoreCase = true)
    val normalized = when {
        trimmed.startsWith("https://", ignoreCase = true) -> "https://" + trimmed.substring(8)
        trimmed.startsWith("http://", ignoreCase = true) -> "http://" + trimmed.substring(7)
        trimmed.startsWith("www.", ignoreCase = true) -> "https://www." + trimmed.substring(4)
        else -> return null
    }
    if (!isSafeMarkdownLink(normalized)) return null
    val uri = runCatching { java.net.URI(normalized) }.getOrNull() ?: return null
    if (uri.rawUserInfo != null) return null
    if (uri.port != -1 && uri.port !in 1..65535) return null
    val rawHost = uri.host?.trim()?.removePrefix("[")?.removeSuffix("]")?.trimEnd('.')?.lowercase(java.util.Locale.ROOT) ?: return null
    if (rawHost.isEmpty() || isLocalDeviceHost(rawHost)) return null
    val labels = rawHost.split('.')
    if (labels.size < 2) return null
    val tld = labels.last()
    val isValidDomain = labels.all { HOST_LABEL_REGEX.matches(it) } && tld.length >= 2 && tld.any { it in 'a'..'z' }
    val isPublicIpv4WithScheme = hasExplicitScheme &&
        labels.size == 4 &&
        labels.all { label -> label.toIntOrNull()?.let { it in 0..255 } == true } &&
        labels.first() != "0" &&
        labels.first() != "127"
    if (!isValidDomain && !isPublicIpv4WithScheme) return null
    return normalized
}

private val filePathExtensionPattern = Regex(
    """^(?:\./)?(?:[\w.\-]+/)*[\w.\-]+\.(?:kt|kts|java|go|rs|py|js|jsx|ts|tsx|mjs|cjs|sh|bash|zsh|json|ya?ml|toml|xml|md|mdx|rst|txt|sql|css|scss|html|c|cc|cpp|h|hpp|swift|rb|php|proto|gradle|properties|cfg|conf|ini|env|lock|png|jpe?g|webp|gif|svg|ico|mp4|webm|mov|mp3|wav|ogg|pdf|apk|vue|svelte|astro|cs|dart|tf|hcl|nix|zig|lua|ex|exs|erl|r|scala|groovy|cmake|mk|diff|patch|csv|tsv|graphql|gql|prisma)$""",
    RegexOption.IGNORE_CASE,
)

private val knownExtensionlessFiles = setOf(
    "makefile", "gnumakefile", "dockerfile", "readme", "changelog", "license",
    ".gitignore", ".gitattributes", ".editorconfig", ".env",
)

private fun isKnownExtensionlessFile(path: String): Boolean {
    val base = path.substringAfterLast('/').substringAfterLast('\\').lowercase()
    return base in knownExtensionlessFiles
}

private fun decodePercentEscapes(raw: String): String? = runCatching {
    java.net.URLDecoder.decode(raw.replace("+", "%2B"), Charsets.UTF_8.name())
}.getOrNull()

private val fragmentLineRangeRegex = Regex("""^[Ll]?(\d+)(?:[Cc]\d+)?(?:-[Ll]?(\d+)(?:[Cc]\d+)?)?$""")
private val trailingColonLineRangeRegex = Regex("""^(.+?):(\d+)(?:-(\d+)|:(\d+))?$""")

private fun stripTrailingColonLineRange(raw: String): Pair<String, IntRange?> {
    if (raw.startsWith("file://", ignoreCase = true) || raw.contains("://")) return raw to null
    val match = trailingColonLineRangeRegex.matchEntire(raw) ?: return raw to null
    val base = match.groupValues[1]
    if (base.isBlank() || base.endsWith(":")) return raw to null
    // Guard against matching Windows drive letter paths like C: or schemes like mailto:
    if (base.length == 1 && base[0].isLetter()) return raw to null
    val start = match.groupValues[2].toIntOrNull()?.takeIf { it > 0 } ?: return raw to null
    val endGroup = match.groupValues[3]
    val end = if (endGroup.isNotEmpty()) {
        endGroup.toIntOrNull()?.takeIf { it >= start } ?: start
    } else {
        start
    }
    return base to (start..end)
}

internal fun parseMarkdownFileLineRange(destination: String): IntRange? {
    val trimmed = destination.trim()
    val fragment = trimmed.substringAfter('#', "").substringBefore('?').trim()
    if (fragment.isNotEmpty()) {
        val match = fragmentLineRangeRegex.matchEntire(fragment)
        if (match != null) {
            val start = match.groupValues[1].toIntOrNull()?.takeIf { it > 0 } ?: return null
            val end = match.groupValues[2].toIntOrNull()?.takeIf { it >= start } ?: start
            return start..end
        }
    }
    val beforeQuery = trimmed.substringBefore('#').substringBefore('?')
    val restForColon = if (beforeQuery.startsWith("file://", ignoreCase = true)) {
        beforeQuery.substring(7).removePrefix("localhost")
    } else {
        beforeQuery
    }
    if (!beforeQuery.startsWith("file://", ignoreCase = true) && beforeQuery.contains("://")) return null
    val match = trailingColonLineRangeRegex.matchEntire(restForColon) ?: return null
    val base = match.groupValues[1]
    if (base.length == 1 && base[0].isLetter()) return null
    val start = match.groupValues[2].toIntOrNull()?.takeIf { it > 0 } ?: return null
    val endGroup = match.groupValues[3]
    val end = if (endGroup.isNotEmpty()) {
        endGroup.toIntOrNull()?.takeIf { it >= start } ?: start
    } else {
        start
    }
    return start..end
}

internal fun resolveMarkdownFileTarget(destination: String, workspace: String): String? {
    val rawBeforeFragment = destination.trim().substringBefore('#').substringBefore('?')
    if (rawBeforeFragment.isBlank() || rawBeforeFragment.any { it.isISOControl() }) return null
    if (rawBeforeFragment.startsWith("file://", ignoreCase = true)) {
        var rest = rawBeforeFragment.substring(7)
        if (rest.startsWith("localhost/", ignoreCase = true)) {
            rest = rest.substring("localhost".length)
        }
        val decoded = decodePercentEscapes(rest) ?: return null
        if (decoded.any { it.isISOControl() }) return null
        val (colonStripped, _) = stripTrailingColonLineRange(decoded)
        val normalizedWin = if (colonStripped.length >= 4 && colonStripped[0] == '/' && colonStripped[1].isLetter() && colonStripped[2] == ':' && colonStripped[3] == '/') {
            colonStripped.substring(1)
        } else {
            colonStripped
        }
        val isWinAbs = normalizedWin.length >= 3 && normalizedWin[0].isLetter() && normalizedWin[1] == ':' && normalizedWin[2] == '/'
        if (!normalizedWin.startsWith("/") && !isWinAbs) return null
        if (normalizedWin.contains("/../") || normalizedWin.endsWith("/..") || normalizedWin.contains("\\..\\")) return null
        return normalizedWin
    }
    if (rawBeforeFragment.contains("://") || rawBeforeFragment.startsWith("mailto:", true)) return null
    val (raw, _) = stripTrailingColonLineRange(rawBeforeFragment)
    if (raw.startsWith("/")) {
        return raw.takeIf { !it.contains("/../") && !it.endsWith("/..") && it.length > 1 }
    }
    val cleanRoot = workspace.trim().trimEnd('/')
    if (cleanRoot.isBlank()) return null
    val normalized = raw.removePrefix("./")
    if (normalized.isBlank() || normalized.startsWith("../") || normalized.contains("/../") || normalized == "..") return null
    if (!filePathExtensionPattern.matches(normalized) && !isKnownExtensionlessFile(normalized) && !normalized.contains('/')) return null
    return "$cleanRoot/$normalized"
}

internal fun resolveMarkdownFileOpenSpec(destination: String, workspace: String): String? {
    val path = resolveMarkdownFileTarget(destination, workspace) ?: return null
    val range = parseMarkdownFileLineRange(destination) ?: return path
    return if (range.last > range.first) "$path#L${range.first}-L${range.last}" else "$path#L${range.first}"
}

internal fun decodeFileOpenSpec(spec: String): Triple<String, Int?, Int?> {
    val trimmed = spec.trim()
    val range = parseMarkdownFileLineRange(trimmed)
    val base = trimmed.substringBefore('#').substringBefore('?')
    val (cleanPath, _) = stripTrailingColonLineRange(base)
    return Triple(cleanPath, range?.first, range?.last)
}

internal fun resolveInlineFileCode(code: String, workspace: String): String? {
    val trimmed = code.trim()
    if (trimmed.isBlank() || trimmed.length > 240 || trimmed.any { it.isWhitespace() || it.isISOControl() }) return null
    val withoutFragment = trimmed.substringBefore('#').substringBefore('?')
    val (bare, _) = stripTrailingColonLineRange(withoutFragment)
    if (!filePathExtensionPattern.matches(bare) && !isKnownExtensionlessFile(bare)) return null
    return resolveMarkdownFileOpenSpec(trimmed, workspace)
}

private fun Node.children(): List<Node> = buildList { var child = firstChild; while (child != null) { add(child); child = child.next } }

private const val MAX_DETAILS_DEPTH = 8
private const val MAX_HTML_TAG_SCAN_LEN = 2048

internal enum class MarkdownCalloutKind(
    val marker: String,
    val labelEn: String,
    val labelVi: String,
) {
    NOTE("NOTE", "Note", "Lưu ý"),
    TIP("TIP", "Tip", "Mẹo"),
    IMPORTANT("IMPORTANT", "Important", "Quan trọng"),
    WARNING("WARNING", "Warning", "Cảnh báo"),
    CAUTION("CAUTION", "Caution", "Thận trọng"),
}

internal data class GitHubCallout(
    val kind: MarkdownCalloutKind,
    val body: String,
)

internal data class BlockQuoteCalloutHeader(
    val kind: MarkdownCalloutKind,
    val skipFirstParagraph: Boolean,
    val firstParagraphSkipCount: Int,
    val firstParagraphLeadingText: String?,
)

private val GITHUB_CALLOUT_HEADER_REGEX = Regex(
    """^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\](?:[ \t]+(.*)|[ \t]*)$""",
    RegexOption.IGNORE_CASE,
)

private fun calloutKindFromMarker(marker: String): MarkdownCalloutKind? = when (marker.uppercase(java.util.Locale.ROOT)) {
    "NOTE" -> MarkdownCalloutKind.NOTE
    "TIP" -> MarkdownCalloutKind.TIP
    "IMPORTANT" -> MarkdownCalloutKind.IMPORTANT
    "WARNING" -> MarkdownCalloutKind.WARNING
    "CAUTION" -> MarkdownCalloutKind.CAUTION
    else -> null
}

/** Parses an unwrapped blockquote string starting with a GitHub `[!KIND]` alert marker. */
internal fun parseGitHubCallout(rawBlockQuoteText: String): GitHubCallout? {
    if (rawBlockQuoteText.isEmpty()) return null
    val nlIdx = rawBlockQuoteText.indexOf('\n')
    val firstLine = (if (nlIdx == -1) rawBlockQuoteText else rawBlockQuoteText.substring(0, nlIdx)).trimEnd('\r')
    val match = GITHUB_CALLOUT_HEADER_REGEX.matchEntire(firstLine) ?: return null
    val kind = calloutKindFromMarker(match.groupValues[1]) ?: return null
    val sameLineBody = match.groupValues[2]
    val rest = if (nlIdx == -1) "" else rawBlockQuoteText.substring(nlIdx + 1)
    val body = if (sameLineBody.isNotEmpty()) {
        if (rest.isEmpty()) sameLineBody else "$sameLineBody\n$rest"
    } else {
        rest.trimStart('\r', '\n')
    }
    return GitHubCallout(kind = kind, body = body)
}

internal fun extractBlockQuoteCallout(blockQuote: BlockQuote): BlockQuoteCalloutHeader? {
    val firstParagraph = blockQuote.firstChild as? org.commonmark.node.Paragraph ?: return null
    val firstText = firstParagraph.firstChild as? org.commonmark.node.Text ?: return null
    val literal = firstText.literal
    val match = GITHUB_CALLOUT_HEADER_REGEX.matchEntire(literal) ?: return null
    val kind = calloutKindFromMarker(match.groupValues[1]) ?: return null
    val sameLineBody = match.groupValues[2]
    val next = firstText.next
    val hasTrailingSpace = literal.isNotEmpty() && literal.last().let { it == ' ' || it == '\t' }
    if (next != null && next !is SoftLineBreak && next !is HardLineBreak && sameLineBody.isEmpty() && !hasTrailingSpace) {
        return null
    }
    return when {
        sameLineBody.isNotEmpty() -> BlockQuoteCalloutHeader(
            kind = kind,
            skipFirstParagraph = false,
            firstParagraphSkipCount = 1,
            firstParagraphLeadingText = sameLineBody,
        )
        next == null -> BlockQuoteCalloutHeader(
            kind = kind,
            skipFirstParagraph = true,
            firstParagraphSkipCount = 0,
            firstParagraphLeadingText = null,
        )
        next is SoftLineBreak || next is HardLineBreak -> {
            if (next.next == null) {
                BlockQuoteCalloutHeader(
                    kind = kind,
                    skipFirstParagraph = true,
                    firstParagraphSkipCount = 0,
                    firstParagraphLeadingText = null,
                )
            } else {
                BlockQuoteCalloutHeader(
                    kind = kind,
                    skipFirstParagraph = false,
                    firstParagraphSkipCount = 2,
                    firstParagraphLeadingText = null,
                )
            }
        }
        else -> BlockQuoteCalloutHeader(
            kind = kind,
            skipFirstParagraph = false,
            firstParagraphSkipCount = 1,
            firstParagraphLeadingText = null,
        )
    }
}

internal sealed class MarkdownSegment {
    data class Markdown(val text: String) : MarkdownSegment()
    data class Details(
        val summary: String,
        val body: String,
        val openByDefault: Boolean = false,
        val isClosed: Boolean = true,
    ) : MarkdownSegment()
}

private fun findHtmlTagEnd(text: String, openBracketIdx: Int): Int {
    val limit = minOf(text.length, openBracketIdx + MAX_HTML_TAG_SCAN_LEN)
    var quote: Char? = null
    var i = openBracketIdx + 1
    while (i < limit) {
        val ch = text[i]
        if (quote != null) {
            if (ch == quote) quote = null
        } else {
            when (ch) {
                '"', '\'' -> quote = ch
                '>' -> return i
            }
        }
        i++
    }
    return -1
}

private fun isTagBoundaryChar(ch: Char): Boolean = ch == '>' || ch == '/' || ch.isWhitespace()

private fun findDetailsOpenTagEnd(text: String, idx: Int): Int? {
    val prefixLen = 8 // "<details"
    if (idx + prefixLen >= text.length) return null
    if (!text.regionMatches(idx, "<details", 0, prefixLen, ignoreCase = true)) return null
    if (!isTagBoundaryChar(text[idx + prefixLen])) return null
    val end = findHtmlTagEnd(text, idx)
    return if (end == -1) null else end
}

private fun findDetailsCloseTagEnd(text: String, idx: Int): Int? {
    val prefixLen = 9 // "</details"
    if (idx + prefixLen >= text.length) return null
    if (!text.regionMatches(idx, "</details", 0, prefixLen, ignoreCase = true)) return null
    var i = idx + prefixLen
    while (i < text.length && text[i].isWhitespace() && text[i] != '\n') i++
    return if (i < text.length && text[i] == '>') i else null
}

private fun isSelfClosingHtmlTag(text: String, openIdx: Int, closeIdx: Int): Boolean {
    var i = closeIdx - 1
    while (i > openIdx && text[i].isWhitespace()) i--
    return i > openIdx && text[i] == '/'
}

private fun hasBooleanOpenAttribute(attrSlice: String): Boolean {
    var i = 0
    val len = attrSlice.length
    while (i < len) {
        while (i < len && (attrSlice[i].isWhitespace() || attrSlice[i] == '/')) i++
        if (i >= len) break
        val nameStart = i
        while (i < len && !attrSlice[i].isWhitespace() && attrSlice[i] != '=' && attrSlice[i] != '/') i++
        val name = attrSlice.substring(nameStart, i)
        if (name.equals("open", ignoreCase = true)) return true
        while (i < len && attrSlice[i].isWhitespace()) i++
        if (i < len && attrSlice[i] == '=') {
            i++
            while (i < len && attrSlice[i].isWhitespace()) i++
            if (i < len && (attrSlice[i] == '"' || attrSlice[i] == '\'')) {
                val quote = attrSlice[i++]
                while (i < len && attrSlice[i] != quote) i++
                if (i < len) i++
            } else {
                while (i < len && !attrSlice[i].isWhitespace() && attrSlice[i] != '/') i++
            }
        }
    }
    return false
}

private fun updateFenceState(
    text: String,
    lineStart: Int,
    lineEnd: Int,
    currentChar: Char?,
    currentLen: Int,
): Pair<Char?, Int> {
    var i = lineStart
    var spaces = 0
    while (i < lineEnd && text[i] == ' ' && spaces < 4) {
        i++
        spaces++
    }
    if (spaces >= 4 || i >= lineEnd) return currentChar to currentLen
    val ch = text[i]
    if (ch != '`' && ch != '~') return currentChar to currentLen
    var count = 0
    while (i < lineEnd && text[i] == ch) {
        count++
        i++
    }
    if (count < 3) return currentChar to currentLen
    return if (currentChar == null) {
        if (ch == '`') {
            var j = i
            while (j < lineEnd) {
                if (text[j] == '`') return null to 0
                j++
            }
        }
        ch to count
    } else if (ch == currentChar && count >= currentLen) {
        var j = i
        while (j < lineEnd && (text[j] == ' ' || text[j] == '\t' || text[j] == '\r')) j++
        if (j == lineEnd) null to 0 else currentChar to currentLen
    } else {
        currentChar to currentLen
    }
}

private fun extractSummaryAndBody(rawBody: String): Pair<String, String> {
    var start = 0
    while (start < rawBody.length && rawBody[start].isWhitespace()) start++
    val prefixLen = 8 // "<summary"
    if (start + prefixLen >= rawBody.length ||
        !rawBody.regionMatches(start, "<summary", 0, prefixLen, ignoreCase = true) ||
        !isTagBoundaryChar(rawBody[start + prefixLen])
    ) {
        return "" to rawBody.trim('\r', '\n')
    }
    val openEnd = findHtmlTagEnd(rawBody, start)
    if (openEnd == -1) return "" to rawBody.trim('\r', '\n')
    if (isSelfClosingHtmlTag(rawBody, start, openEnd)) {
        return "" to rawBody.substring(openEnd + 1).trim('\r', '\n')
    }
    var search = openEnd + 1
    while (search < rawBody.length) {
        val closeIdx = rawBody.indexOf("</summary", startIndex = search, ignoreCase = true)
        if (closeIdx == -1) break
        var j = closeIdx + 9
        while (j < rawBody.length && rawBody[j].isWhitespace() && rawBody[j] != '\n') j++
        if (j < rawBody.length && rawBody[j] == '>') {
            val summary = rawBody.substring(openEnd + 1, closeIdx).trim()
            val body = rawBody.substring(j + 1).trim('\r', '\n')
            return summary to body
        }
        search = closeIdx + 9
    }
    val nlIdx = rawBody.indexOf('\n', startIndex = openEnd + 1)
    return if (nlIdx == -1) {
        rawBody.substring(openEnd + 1).trim() to ""
    } else {
        rawBody.substring(openEnd + 1, nlIdx).trim() to rawBody.substring(nlIdx + 1).trim('\r', '\n')
    }
}

/** Pre-scans the current block up to the next blank line, fence opener, or line-leading `<details>` tag. */
private fun scanTickRunsInBlock(
    markdown: String,
    startCol: Int,
    currentLineEnd: Int,
    outLastRunStart: MutableMap<Int, Int>,
): Int {
    outLastRunStart.clear()
    var lineEnd = currentLineEnd
    var scanCol = startCol
    var isFirstLine = true
    while (true) {
        if (!isFirstLine) {
            val lineStart = scanCol
            val nlIdx = markdown.indexOf('\n', startIndex = lineStart)
            lineEnd = if (nlIdx == -1) markdown.length else nlIdx
            var firstNonSpace = lineStart
            while (firstNonSpace < lineEnd &&
                (markdown[firstNonSpace] == ' ' || markdown[firstNonSpace] == '\t' || markdown[firstNonSpace] == '\r')
            ) {
                firstNonSpace++
            }
            if (firstNonSpace == lineEnd) return lineStart
            if (updateFenceState(markdown, lineStart, lineEnd, null, 0).first != null) return lineStart
            if (markdown[firstNonSpace] == '<' &&
                (findDetailsOpenTagEnd(markdown, firstNonSpace) != null ||
                    findDetailsCloseTagEnd(markdown, firstNonSpace) != null)
            ) {
                return lineStart
            }
        }
        var i = scanCol
        while (i < lineEnd) {
            if (markdown[i] == '`') {
                val runStart = i
                while (i < lineEnd && markdown[i] == '`') i++
                outLastRunStart[i - runStart] = runStart
            } else {
                i++
            }
        }
        if (lineEnd >= markdown.length) return markdown.length
        scanCol = lineEnd + 1
        isFirstLine = false
    }
}

/** Linear stack scanner splitting top-level HTML `<details>` blocks outside fenced/inline code. */
internal fun splitDetailsBlocks(markdown: String): List<MarkdownSegment> {
    if (!markdown.contains("<details", ignoreCase = true)) {
        return if (markdown.isEmpty()) emptyList() else listOf(MarkdownSegment.Markdown(markdown))
    }
    val segments = mutableListOf<MarkdownSegment>()
    var plainStart = 0
    var depth = 0
    var bodyStart = 0
    var openByDefault = false
    var fenceChar: Char? = null
    var fenceLen = 0
    var inlineTickLen = 0
    // Block-scoped map of backtick run length -> last start index so unmatched lookaheads stay strictly O(n).
    val lastTickRunStart = HashMap<Int, Int>()
    var tickBlockScannedUntil = -1
    var pos = 0

    fun flushPlain(endExclusive: Int) {
        if (endExclusive <= plainStart) return
        val slice = markdown.substring(plainStart, endExclusive)
        if (slice.isNotBlank()) segments += MarkdownSegment.Markdown(slice)
    }

    while (pos < markdown.length) {
        val nlIdx = markdown.indexOf('\n', startIndex = pos)
        val lineEnd = if (nlIdx == -1) markdown.length else nlIdx
        val nextFence = updateFenceState(markdown, pos, lineEnd, fenceChar, fenceLen)
        val skipLineForFence = fenceChar != null || nextFence.first != null
        fenceChar = nextFence.first
        fenceLen = nextFence.second

        if (!skipLineForFence) {
            var onlyWhitespaceBefore = true
            var col = pos
            while (col < lineEnd) {
                val ch = markdown[col]
                if (ch == '`') {
                    var tickEnd = col
                    while (tickEnd < lineEnd && markdown[tickEnd] == '`') tickEnd++
                    val runLen = tickEnd - col
                    if (inlineTickLen == 0) {
                        if (col >= tickBlockScannedUntil) {
                            tickBlockScannedUntil = scanTickRunsInBlock(
                                markdown = markdown,
                                startCol = col,
                                currentLineEnd = lineEnd,
                                outLastRunStart = lastTickRunStart,
                            )
                        }
                        val lastMatch = lastTickRunStart[runLen]
                        if (lastMatch != null && lastMatch > col) {
                            inlineTickLen = runLen
                        }
                    } else if (inlineTickLen == runLen) {
                        inlineTickLen = 0
                    }
                    onlyWhitespaceBefore = false
                    col = tickEnd
                    continue
                }
                if (inlineTickLen == 0 && ch == '<') {
                    if (depth == 0) {
                        if (onlyWhitespaceBefore) {
                            val tagEnd = findDetailsOpenTagEnd(markdown, col)
                            if (tagEnd != null && !isSelfClosingHtmlTag(markdown, col, tagEnd)) {
                                flushPlain(col)
                                val attrs = markdown.substring(col + 8, tagEnd)
                                openByDefault = hasBooleanOpenAttribute(attrs)
                                bodyStart = tagEnd + 1
                                depth = 1
                                col = tagEnd + 1
                                onlyWhitespaceBefore = false
                                continue
                            }
                        }
                    } else {
                        val openEnd = findDetailsOpenTagEnd(markdown, col)
                        if (openEnd != null) {
                            if (!isSelfClosingHtmlTag(markdown, col, openEnd)) depth++
                            col = openEnd + 1
                            onlyWhitespaceBefore = false
                            continue
                        }
                        val closeEnd = findDetailsCloseTagEnd(markdown, col)
                        if (closeEnd != null) {
                            depth--
                            if (depth == 0) {
                                val rawBody = markdown.substring(bodyStart, col)
                                val (summary, body) = extractSummaryAndBody(rawBody)
                                segments += MarkdownSegment.Details(
                                    summary = summary,
                                    body = body,
                                    openByDefault = openByDefault,
                                    isClosed = true,
                                )
                                plainStart = closeEnd + 1
                                col = closeEnd + 1
                                onlyWhitespaceBefore = true
                                continue
                            }
                            col = closeEnd + 1
                            onlyWhitespaceBefore = false
                            continue
                        }
                    }
                }
                if (!ch.isWhitespace()) onlyWhitespaceBefore = false
                col++
            }
        }
        pos = if (nlIdx == -1) markdown.length else nlIdx + 1
    }

    if (depth > 0) {
        val rawBody = markdown.substring(bodyStart)
        val (summary, body) = extractSummaryAndBody(rawBody)
        segments += MarkdownSegment.Details(
            summary = summary,
            body = body,
            openByDefault = openByDefault,
            isClosed = false,
        )
    } else {
        flushPlain(markdown.length)
    }
    return segments
}

private fun appendCellPlainText(node: Node, out: StringBuilder) {
    when (node) {
        is org.commonmark.node.Text -> out.append(node.literal)
        is Code -> out.append(node.literal)
        is HtmlInline -> out.append(node.literal)
        is SoftLineBreak -> out.append(' ')
        is HardLineBreak -> out.append('\n')
        else -> node.children().forEach { appendCellPlainText(it, out) }
    }
}

internal fun extractTableRows(table: TableBlock): List<List<String>> = buildList {
    for (section in table.children()) {
        for (row in section.children()) {
            add(
                row.children().map { cell ->
                    val sb = StringBuilder()
                    appendCellPlainText(cell, sb)
                    sb.toString().trim()
                },
            )
        }
    }
}

private fun escapeMarkdownTableCell(value: String): String =
    value.replace("\r\n", "\n")
        .replace('\r', '\n')
        .replace("\\", "\\\\")
        .replace("|", "\\|")
        .replace("\n", "<br>")

internal fun serializeTableMarkdown(rows: List<List<String>>): String {
    if (rows.isEmpty()) return ""
    val colCount = rows.maxOf { it.size }
    if (colCount == 0) return ""
    fun formatRow(cells: List<String>): String =
        (0 until colCount).joinToString(prefix = "| ", separator = " | ", postfix = " |") { i ->
            escapeMarkdownTableCell(cells.getOrElse(i) { "" })
        }
    val lines = mutableListOf<String>()
    lines += formatRow(rows[0])
    lines += (0 until colCount).joinToString(prefix = "| ", separator = " | ", postfix = " |") { "---" }
    for (r in 1 until rows.size) {
        lines += formatRow(rows[r])
    }
    return lines.joinToString("\n")
}

private fun escapeCsvField(value: String): String {
    val needsQuote = value.any { it == ',' || it == '"' || it == '\n' || it == '\r' }
    return if (needsQuote) "\"${value.replace("\"", "\"\"")}\"" else value
}

internal fun serializeTableCsv(rows: List<List<String>>): String {
    if (rows.isEmpty()) return ""
    val colCount = rows.maxOf { it.size }
    if (colCount == 0) return ""
    return rows.joinToString("\r\n") { row ->
        (0 until colCount).joinToString(",") { i -> escapeCsvField(row.getOrElse(i) { "" }) }
    }
}

@Composable
internal fun MarkdownMessage(
    text: String,
    selectable: Boolean = true,
    workspace: String = "",
    onOpenFile: ((String) -> Unit)? = null,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)? = null,
    inSurfaceBubble: Boolean = false,
    onMantleCard: Boolean = false,
    bodyStyle: TextStyle = MaterialTheme.typography.bodyLarge,
    compactLists: Boolean = false,
    isStreaming: Boolean = false,
) {
    val content: @Composable () -> Unit = {
        MarkdownMessageBody(
            text = text,
            workspace = workspace,
            onOpenFile = onOpenFile,
            onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
            inSurfaceBubble = inSurfaceBubble,
            onMantleCard = onMantleCard,
            bodyStyle = bodyStyle,
            compactLists = compactLists,
            isStreaming = isStreaming,
            detailsDepth = 0,
        )
    }
    if (selectable) SelectionContainer { content() } else content()
}

@Composable
private fun MarkdownMessageBody(
    text: String,
    workspace: String,
    onOpenFile: ((String) -> Unit)?,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)?,
    inSurfaceBubble: Boolean,
    onMantleCard: Boolean,
    bodyStyle: TextStyle,
    compactLists: Boolean,
    isStreaming: Boolean,
    detailsDepth: Int,
) {
    val segments = remember(text) { splitDetailsBlocks(text) }
    Column(
        Modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(if (inSurfaceBubble || compactLists) 8.dp else 12.dp),
    ) {
        if (segments.size == 1 && segments[0] is MarkdownSegment.Markdown) {
            val mdText = (segments[0] as MarkdownSegment.Markdown).text
            RenderMarkdownSegment(
                text = mdText,
                workspace = workspace,
                onOpenFile = onOpenFile,
                onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                inSurfaceBubble = inSurfaceBubble,
                onMantleCard = onMantleCard,
                bodyStyle = bodyStyle,
                compactLists = compactLists,
                isStreaming = isStreaming,
            )
        } else {
            segments.forEachIndexed { index, segment ->
                key(index) {
                    when (segment) {
                        is MarkdownSegment.Markdown -> RenderMarkdownSegment(
                            text = segment.text,
                            workspace = workspace,
                            onOpenFile = onOpenFile,
                            onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                            inSurfaceBubble = inSurfaceBubble,
                            onMantleCard = onMantleCard,
                            bodyStyle = bodyStyle,
                            compactLists = compactLists,
                            isStreaming = isStreaming && index == segments.lastIndex,
                        )
                        is MarkdownSegment.Details -> DetailsBlockCard(
                            details = segment,
                            workspace = workspace,
                            onOpenFile = onOpenFile,
                            onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                            inSurfaceBubble = inSurfaceBubble,
                            onMantleCard = onMantleCard,
                            bodyStyle = bodyStyle,
                            compactLists = compactLists,
                            isStreaming = isStreaming && index == segments.lastIndex,
                            detailsDepth = detailsDepth,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun RenderMarkdownSegment(
    text: String,
    workspace: String,
    onOpenFile: ((String) -> Unit)?,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)?,
    inSurfaceBubble: Boolean,
    onMantleCard: Boolean,
    bodyStyle: TextStyle,
    compactLists: Boolean,
    isStreaming: Boolean,
) {
    if (isStreaming) {
        val split = remember(text) { splitStreamingMarkdown(text) }
        split.stableBlocks.forEachIndexed { index, block ->
            key(index) {
                MemoizedMarkdownBlock(
                    block = block,
                    workspace = workspace,
                    onOpenFile = onOpenFile,
                    onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                    inSurfaceBubble = inSurfaceBubble,
                    onMantleCard = onMantleCard,
                    bodyStyle = bodyStyle,
                    compactLists = compactLists,
                )
            }
        }
        if (split.activeTail.isNotEmpty()) {
            key("tail") {
                MemoizedMarkdownBlock(
                    block = split.activeTail,
                    workspace = workspace,
                    onOpenFile = onOpenFile,
                    onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                    inSurfaceBubble = inSurfaceBubble,
                    onMantleCard = onMantleCard,
                    bodyStyle = bodyStyle,
                    compactLists = compactLists,
                )
            }
        }
    } else {
        val document = remember(text) { markdownDocument(text) }
        MarkdownBlocks(
            parent = document,
            workspace = workspace,
            onOpenFile = onOpenFile,
            onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
            inSurfaceBubble = inSurfaceBubble,
            onMantleCard = onMantleCard,
            bodyStyle = bodyStyle,
            compactLists = compactLists,
        )
    }
}

@Composable
private fun MemoizedMarkdownBlock(
    block: String,
    workspace: String,
    onOpenFile: ((String) -> Unit)?,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)?,
    inSurfaceBubble: Boolean,
    onMantleCard: Boolean,
    bodyStyle: TextStyle,
    compactLists: Boolean,
) {
    val doc = remember(block) { markdownDocument(block) }
    MarkdownBlocks(
        parent = doc,
        workspace = workspace,
        onOpenFile = onOpenFile,
        onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
        inSurfaceBubble = inSurfaceBubble,
        onMantleCard = onMantleCard,
        bodyStyle = bodyStyle,
        compactLists = compactLists,
    )
}

@Composable
private fun MarkdownBlocks(
    parent: Node,
    workspace: String,
    onOpenFile: ((String) -> Unit)?,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)? = null,
    inSurfaceBubble: Boolean = false,
    onMantleCard: Boolean = false,
    bodyStyle: TextStyle = MaterialTheme.typography.bodyLarge,
    compactLists: Boolean = false,
) {
    for (node in parent.children()) {
        SingleMarkdownBlock(
            node = node,
            workspace = workspace,
            onOpenFile = onOpenFile,
            onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
            inSurfaceBubble = inSurfaceBubble,
            onMantleCard = onMantleCard,
            bodyStyle = bodyStyle,
            compactLists = compactLists,
        )
    }
}

@Composable
private fun CalloutGlyph(kind: MarkdownCalloutKind, color: Color) {
    Canvas(Modifier.size(16.dp)) {
        val u = size.width / 24f
        val stroke = Stroke(width = 1.9f * u, cap = StrokeCap.Round, join = StrokeJoin.Round)
        fun seg(x1: Float, y1: Float, x2: Float, y2: Float) =
            drawLine(color, Offset(x1 * u, y1 * u), Offset(x2 * u, y2 * u), 1.9f * u, StrokeCap.Round)
        when (kind) {
            MarkdownCalloutKind.NOTE -> {
                drawCircle(color, 9.5f * u, style = stroke)
                drawCircle(color, 1.1f * u, Offset(12f * u, 7.6f * u))
                seg(12f, 11.2f, 12f, 16.6f)
            }
            MarkdownCalloutKind.TIP -> {
                drawCircle(color, 9.5f * u, style = stroke)
                val check = Path().apply {
                    moveTo(7.8f * u, 12.4f * u)
                    lineTo(10.8f * u, 15.4f * u)
                    lineTo(16.4f * u, 9.2f * u)
                }
                drawPath(check, color, style = stroke)
            }
            MarkdownCalloutKind.IMPORTANT -> {
                val diamond = Path().apply {
                    moveTo(12f * u, 2.5f * u)
                    lineTo(21.5f * u, 12f * u)
                    lineTo(12f * u, 21.5f * u)
                    lineTo(2.5f * u, 12f * u)
                    close()
                }
                drawPath(diamond, color, style = stroke)
                seg(12f, 7.8f, 12f, 12.8f)
                drawCircle(color, 1.1f * u, Offset(12f * u, 16.4f * u))
            }
            MarkdownCalloutKind.WARNING -> {
                val tri = Path().apply {
                    moveTo(12f * u, 3.2f * u)
                    lineTo(21.2f * u, 19.6f * u)
                    lineTo(2.8f * u, 19.6f * u)
                    close()
                }
                drawPath(tri, color, style = stroke)
                seg(12f, 9.2f, 12f, 13.8f)
                drawCircle(color, 1.1f * u, Offset(12f * u, 16.8f * u))
            }
            MarkdownCalloutKind.CAUTION -> {
                val oct = Path().apply {
                    moveTo(8f * u, 2.8f * u)
                    lineTo(16f * u, 2.8f * u)
                    lineTo(21.2f * u, 8f * u)
                    lineTo(21.2f * u, 16f * u)
                    lineTo(16f * u, 21.2f * u)
                    lineTo(8f * u, 21.2f * u)
                    lineTo(2.8f * u, 16f * u)
                    lineTo(2.8f * u, 8f * u)
                    close()
                }
                drawPath(oct, color, style = stroke)
                seg(9f, 9f, 15f, 15f)
                seg(15f, 9f, 9f, 15f)
            }
        }
    }
}

@Composable
private fun CalloutCard(
    node: BlockQuote,
    callout: BlockQuoteCalloutHeader,
    workspace: String,
    onOpenFile: ((String) -> Unit)?,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)?,
    onMantleCard: Boolean,
    bodyStyle: TextStyle,
    compactLists: Boolean,
) {
    val palette = LocalModexPalette.current
    val tint = when (callout.kind) {
        MarkdownCalloutKind.NOTE -> palette.accent
        MarkdownCalloutKind.TIP -> palette.success
        MarkdownCalloutKind.IMPORTANT -> palette.planAccent
        MarkdownCalloutKind.WARNING -> palette.warning
        MarkdownCalloutKind.CAUTION -> palette.danger
    }
    val shape = RoundedCornerShape(14.dp)
    val fill = tint.copy(alpha = if (palette.isDark) 0.10f else 0.08f)
    val border = BorderStroke(0.75.dp, tint.copy(alpha = if (palette.isDark) 0.36f else 0.44f))
    val titleRaw = tr(callout.kind.labelEn, callout.kind.labelVi)
    val searchHighlight = LocalTranscriptSearchHighlight.current
    val titleText = remember(titleRaw, searchHighlight, palette) {
        if (searchHighlight.query.isEmpty()) AnnotatedString(titleRaw)
        else highlightPlainText(titleRaw, searchHighlight.query, searchHighlightSpanStyle(palette, searchHighlight.isActiveMatch))
    }
    val children = remember(node) { node.children() }
    Surface(
        color = fill,
        shape = shape,
        border = border,
        tonalElevation = 0.dp,
        shadowElevation = 0.dp,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(
            Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                CalloutGlyph(callout.kind, tint)
                Text(
                    titleText,
                    color = tint,
                    style = MaterialTheme.typography.labelLarge.copy(fontWeight = FontWeight.SemiBold),
                )
            }
            children.forEachIndexed { index, child ->
                if (index == 0) {
                    if (!callout.skipFirstParagraph && child is org.commonmark.node.Paragraph) {
                        InlineText(
                            node = child,
                            style = bodyStyle,
                            workspace = workspace,
                            onOpenFile = onOpenFile,
                            onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                            inSurfaceBubble = false,
                            onMantleCard = onMantleCard,
                            skipFirstNodes = callout.firstParagraphSkipCount,
                            leadingText = callout.firstParagraphLeadingText,
                        )
                    }
                } else {
                    SingleMarkdownBlock(
                        node = child,
                        workspace = workspace,
                        onOpenFile = onOpenFile,
                        onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                        inSurfaceBubble = false,
                        onMantleCard = onMantleCard,
                        bodyStyle = bodyStyle,
                        compactLists = compactLists,
                    )
                }
            }
        }
    }
}

@Composable
private fun SingleMarkdownBlock(
    node: Node,
    workspace: String,
    onOpenFile: ((String) -> Unit)?,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)?,
    inSurfaceBubble: Boolean,
    onMantleCard: Boolean,
    bodyStyle: TextStyle,
    compactLists: Boolean,
) {
    when (node) {
        is org.commonmark.node.Paragraph -> InlineText(
            node = node,
            style = bodyStyle,
            workspace = workspace,
            onOpenFile = onOpenFile,
            onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
            inSurfaceBubble = inSurfaceBubble,
            onMantleCard = onMantleCard,
        )
        is Heading -> InlineText(
            node = node,
            style = when (node.level) {
                1 -> MaterialTheme.typography.headlineSmall
                2 -> MaterialTheme.typography.titleLarge
                else -> MaterialTheme.typography.titleMedium
            }.copy(fontWeight = FontWeight.SemiBold),
            workspace = workspace,
            onOpenFile = onOpenFile,
            onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
            inSurfaceBubble = inSurfaceBubble,
            onMantleCard = onMantleCard,
        )
        is FencedCodeBlock -> {
            val fencedLang = node.info.trim().takeWhile { !it.isWhitespace() }
            if (fencedLang.equals("mermaid", ignoreCase = true)) {
                MermaidDiagramCard(code = node.literal, modifier = Modifier.fillMaxWidth())
            } else {
                CodeBlock(code = node.literal, language = fencedLang, inSurfaceBubble = inSurfaceBubble, onMantleCard = onMantleCard)
            }
        }
        is IndentedCodeBlock -> CodeBlock(code = node.literal, language = "", inSurfaceBubble = inSurfaceBubble, onMantleCard = onMantleCard)
        is BulletList -> MarkdownList(node, null, workspace, onOpenFile, onOpenLocalPreviewUrl, inSurfaceBubble, onMantleCard, bodyStyle, compactLists)
        is OrderedList -> MarkdownList(node, node.markerStartNumber, workspace, onOpenFile, onOpenLocalPreviewUrl, inSurfaceBubble, onMantleCard, bodyStyle, compactLists)
        is BlockQuote -> {
            val palette = LocalModexPalette.current
            val nestedCallout = remember(node) { extractBlockQuoteCallout(node) }
            if (nestedCallout != null) {
                CalloutCard(node, nestedCallout, workspace, onOpenFile, onOpenLocalPreviewUrl, onMantleCard, bodyStyle, compactLists)
            } else {
                val quoteShape = RoundedCornerShape(10.dp)
                val uiStyle = LocalModexUiStyle.current
                val quoteFill = if (uiStyle == ModexUiStyle.GLASSY) {
                    modexGlassSurfaceColor(if (onMantleCard) palette.surface else palette.mantle, palette, strong = false)
                } else {
                    if (onMantleCard) palette.surface.copy(alpha = 0.6f) else palette.mantle
                }
                Surface(color = quoteFill, shape = quoteShape, border = modexGlassBorder(palette)) {
                    Column(
                        Modifier.modexGlassSheen(quoteShape, palette, strong = false).padding(12.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        MarkdownBlocks(node, workspace, onOpenFile, onOpenLocalPreviewUrl, inSurfaceBubble = false, onMantleCard = false, bodyStyle = bodyStyle, compactLists = compactLists)
                    }
                }
            }
        }
        is ThematicBreak -> {
            val palette = LocalModexPalette.current
            HorizontalDivider(color = if (inSurfaceBubble || onMantleCard) palette.hairline else palette.surface)
        }
        is TableBlock -> MarkdownTable(node, workspace, onOpenFile, onOpenLocalPreviewUrl, inSurfaceBubble, onMantleCard)
        is HtmlBlock -> {
            val palette = LocalModexPalette.current
            val searchHighlight = LocalTranscriptSearchHighlight.current
            val htmlText = remember(node.literal, searchHighlight, palette) {
                if (searchHighlight.query.isEmpty()) AnnotatedString(node.literal)
                else highlightPlainText(node.literal, searchHighlight.query, searchHighlightSpanStyle(palette, searchHighlight.isActiveMatch))
            }
            Text(htmlText, style = MaterialTheme.typography.bodyMedium)
        }
        else -> MarkdownBlocks(node, workspace, onOpenFile, onOpenLocalPreviewUrl, inSurfaceBubble, onMantleCard, bodyStyle, compactLists)
    }
}

internal fun shouldAutoExpandDetailsForSearch(body: String, query: String): Boolean {
    val trimmed = query.trim()
    if (trimmed.isEmpty() || body.isEmpty()) return false
    return findNormalizedMatchRanges(body, trimmed).isNotEmpty()
}

@Composable
private fun DetailsBlockCard(
    details: MarkdownSegment.Details,
    workspace: String,
    onOpenFile: ((String) -> Unit)?,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)?,
    inSurfaceBubble: Boolean,
    onMantleCard: Boolean,
    bodyStyle: TextStyle,
    compactLists: Boolean,
    isStreaming: Boolean,
    detailsDepth: Int,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val searchHighlight = LocalTranscriptSearchHighlight.current
    val searchQuery = searchHighlight.query.trim()
    val matchesBody = remember(searchQuery, details.body) {
        shouldAutoExpandDetailsForSearch(details.body, searchQuery)
    }
    var expanded by remember(details.openByDefault) { mutableStateOf(details.openByDefault) }
    var searchCollapsedForQuery by remember(searchQuery) { mutableStateOf(false) }
    val isExpanded = expanded || (matchesBody && !searchCollapsedForQuery)
    val chevronRotation by animateFloatAsState(
        targetValue = if (isExpanded) 90f else 0f,
        label = "detailsChevron",
    )
    val shape = RoundedCornerShape(14.dp)
    val fill = if (uiStyle == ModexUiStyle.GLASSY) {
        modexGlassSurfaceColor(if (onMantleCard) palette.surface else palette.mantle, palette, strong = false)
    } else {
        if (onMantleCard) palette.surface.copy(alpha = 0.65f) else palette.mantle
    }
    val summaryRaw = details.summary.ifBlank { tr("Details", "Chi tiết") }
    val summaryText = remember(summaryRaw, searchHighlight, palette) {
        if (searchHighlight.query.isEmpty()) AnnotatedString(summaryRaw)
        else highlightPlainText(summaryRaw, searchHighlight.query, searchHighlightSpanStyle(palette, searchHighlight.isActiveMatch))
    }
    val stateDesc = if (isExpanded) tr("Expanded", "Đang mở") else tr("Collapsed", "Đang thu gọn")
    val borderColor = softHairline(palette)
    Surface(
        color = fill,
        shape = shape,
        border = BorderStroke(0.5.dp, borderColor),
        tonalElevation = 0.dp,
        shadowElevation = 0.dp,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(Modifier.modexGlassSheen(shape, palette, strong = false)) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clickable(role = Role.Button) {
                        if (isExpanded) {
                            expanded = false
                            if (matchesBody) searchCollapsedForQuery = true
                        } else {
                            expanded = true
                            searchCollapsedForQuery = false
                        }
                    }
                    .semantics { stateDescription = stateDesc }
                    .padding(horizontal = 12.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Box(Modifier.graphicsLayer { rotationZ = chevronRotation }) {
                    ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext, glyphSize = 16.dp)
                }
                Text(
                    summaryText,
                    color = palette.text,
                    style = MaterialTheme.typography.titleSmall.copy(fontWeight = FontWeight.SemiBold),
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
            }
            AnimatedVisibility(
                visible = isExpanded,
                enter = expandVertically() + fadeIn(),
                exit = shrinkVertically() + fadeOut(),
            ) {
                Column(Modifier.fillMaxWidth()) {
                    HorizontalDivider(color = borderColor)
                    Box(Modifier.padding(12.dp)) {
                        if (detailsDepth >= MAX_DETAILS_DEPTH) {
                            Text(
                                details.body,
                                color = palette.text,
                                style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
                            )
                        } else if (details.body.isNotEmpty()) {
                            MarkdownMessageBody(
                                text = details.body,
                                workspace = workspace,
                                onOpenFile = onOpenFile,
                                onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                                inSurfaceBubble = inSurfaceBubble,
                                onMantleCard = !onMantleCard,
                                bodyStyle = bodyStyle,
                                compactLists = compactLists,
                                isStreaming = isStreaming,
                                detailsDepth = detailsDepth + 1,
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun MarkdownList(
    node: Node,
    start: Int?,
    workspace: String,
    onOpenFile: ((String) -> Unit)?,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)? = null,
    inSurfaceBubble: Boolean = false,
    onMantleCard: Boolean = false,
    bodyStyle: TextStyle = MaterialTheme.typography.bodyLarge,
    compactLists: Boolean = false,
) {
    val palette = LocalModexPalette.current
    val spacing = if (inSurfaceBubble || compactLists) 6.dp else 8.dp
    Column(verticalArrangement = Arrangement.spacedBy(spacing)) {
        node.children().forEachIndexed { index, item ->
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(if (compactLists) 7.dp else 10.dp)) {
                Text(if (start == null) "•" else "${start + index}.", style = bodyStyle, color = palette.subtext)
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(spacing)) {
                    MarkdownBlocks(item, workspace, onOpenFile, onOpenLocalPreviewUrl, inSurfaceBubble, onMantleCard, bodyStyle, compactLists)
                }
            }
        }
    }
}

internal fun buildInlineMarkdown(
    node: Node,
    palette: ModexPalette,
    workspace: String = "",
    onOpenFile: ((String) -> Unit)? = null,
    onOpenUrl: (String) -> Unit = {},
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)? = null,
    inSurfaceBubble: Boolean = false,
    onMantleCard: Boolean = false,
    skipFirstNodes: Int = 0,
    leadingText: String? = null,
): AnnotatedString {
    val accent = palette.accent
    val codeBackground = when {
        inSurfaceBubble -> palette.mantle
        onMantleCard -> palette.surface
        else -> palette.surface
    }
    val linkStyles = TextLinkStyles(
        style = SpanStyle(color = accent, textDecoration = TextDecoration.Underline),
        pressedStyle = SpanStyle(
            color = accent,
            background = accent.copy(alpha = if (palette.isDark) 0.22f else 0.16f),
            textDecoration = TextDecoration.Underline,
        ),
    )
    val inlineCodeLinkStyles = TextLinkStyles(
        style = SpanStyle(
            fontFamily = FontFamily.Monospace,
            background = codeBackground,
            color = accent,
            textDecoration = TextDecoration.Underline,
        ),
        pressedStyle = SpanStyle(
            fontFamily = FontFamily.Monospace,
            background = accent.copy(alpha = if (palette.isDark) 0.24f else 0.18f),
            color = accent,
            textDecoration = TextDecoration.Underline,
        ),
    )
    return buildAnnotatedString {
        fun appendNode(n: Node, inLink: Boolean = false) {
            when (n) {
                is org.commonmark.node.Text -> {
                    val literal = n.literal
                    if (!inLink && (literal.contains("://") || literal.contains("www.", ignoreCase = true))) {
                        var cursor = 0
                        for (match in TEXT_URL_EXTRACT_REGEX.findAll(literal)) {
                            val start = match.range.first
                            if (start < cursor) continue
                            val cleaned = trimAutolinkCandidate(match.value)
                            if (cleaned.isEmpty()) continue
                            val local = if (onOpenLocalPreviewUrl != null) parseLocalPreviewUrl(cleaned) else null
                            val external = if (local == null) resolveExternalWebUrl(cleaned) else null
                            if (local != null && onOpenLocalPreviewUrl != null) {
                                if (start > cursor) append(literal.substring(cursor, start))
                                withLink(
                                    LinkAnnotation.Clickable(
                                        tag = "preview:${local.port}${local.path}",
                                        styles = linkStyles,
                                        linkInteractionListener = LinkInteractionListener { onOpenLocalPreviewUrl(local) },
                                    ),
                                ) { append(cleaned) }
                                cursor = start + cleaned.length
                            } else if (external != null) {
                                if (start > cursor) append(literal.substring(cursor, start))
                                withLink(
                                    LinkAnnotation.Url(
                                        external,
                                        linkStyles,
                                        LinkInteractionListener { onOpenUrl(external) },
                                    ),
                                ) { append(cleaned) }
                                cursor = start + cleaned.length
                            }
                        }
                        if (cursor < literal.length) append(literal.substring(cursor))
                    } else {
                        append(literal)
                    }
                }
                is Code -> {
                    val localLink = if (!inLink && onOpenLocalPreviewUrl != null) parseLocalPreviewUrl(n.literal) else null
                    val externalUrl = if (!inLink && localLink == null) resolveExternalWebUrl(n.literal) else null
                    val fileTarget = if (!inLink && localLink == null && externalUrl == null && onOpenFile != null) resolveInlineFileCode(n.literal, workspace) else null
                    if (!inLink && localLink != null && onOpenLocalPreviewUrl != null) {
                        withLink(
                            LinkAnnotation.Clickable(
                                tag = "preview:${localLink.port}${localLink.path}",
                                styles = inlineCodeLinkStyles,
                                linkInteractionListener = LinkInteractionListener { onOpenLocalPreviewUrl(localLink) },
                            ),
                        ) { append(n.literal) }
                    } else if (!inLink && externalUrl != null) {
                        withLink(
                            LinkAnnotation.Url(
                                externalUrl,
                                inlineCodeLinkStyles,
                                LinkInteractionListener { onOpenUrl(externalUrl) },
                            ),
                        ) { append(n.literal) }
                    } else if (!inLink && fileTarget != null && onOpenFile != null) {
                        withLink(
                            LinkAnnotation.Clickable(
                                tag = "file:$fileTarget",
                                styles = inlineCodeLinkStyles,
                                linkInteractionListener = LinkInteractionListener { onOpenFile(fileTarget) },
                            ),
                        ) { append(n.literal) }
                    } else if (inLink) {
                        withStyle(SpanStyle(fontFamily = FontFamily.Monospace, background = codeBackground)) {
                            append(n.literal)
                        }
                    } else {
                        withStyle(SpanStyle(fontFamily = FontFamily.Monospace, background = codeBackground, color = palette.text)) {
                            append(n.literal)
                        }
                    }
                }
                is SoftLineBreak -> append("\n")
                is HardLineBreak -> append("\n")
                is StrongEmphasis -> withStyle(SpanStyle(fontWeight = FontWeight.Bold)) { n.children().forEach { appendNode(it, inLink) } }
                is Emphasis -> withStyle(SpanStyle(fontStyle = FontStyle.Italic)) { n.children().forEach { appendNode(it, inLink) } }
                is Link -> {
                    val localLink = if (!inLink && onOpenLocalPreviewUrl != null) parseLocalPreviewUrl(n.destination) else null
                    val externalUrl = if (!inLink && localLink == null) resolveExternalWebUrl(n.destination) else null
                    val fileTarget = if (!inLink && localLink == null && externalUrl == null && onOpenFile != null) resolveMarkdownFileOpenSpec(n.destination, workspace) else null
                    when {
                        !inLink && localLink != null && onOpenLocalPreviewUrl != null -> withLink(
                            LinkAnnotation.Clickable(
                                tag = "preview:${localLink.port}${localLink.path}",
                                styles = linkStyles,
                                linkInteractionListener = LinkInteractionListener { onOpenLocalPreviewUrl(localLink) },
                            ),
                        ) { n.children().forEach { appendNode(it, inLink = true) } }
                        !inLink && externalUrl != null -> withLink(
                            LinkAnnotation.Url(
                                externalUrl,
                                linkStyles,
                                LinkInteractionListener { onOpenUrl(externalUrl) },
                            ),
                        ) { n.children().forEach { appendNode(it, inLink = true) } }
                        !inLink && isSafeMarkdownLink(n.destination) -> withLink(
                            LinkAnnotation.Url(
                                n.destination,
                                linkStyles,
                                LinkInteractionListener { onOpenUrl(n.destination) },
                            ),
                        ) { n.children().forEach { appendNode(it, inLink = true) } }
                        !inLink && fileTarget != null && onOpenFile != null -> withLink(
                            LinkAnnotation.Clickable(
                                tag = "file:$fileTarget",
                                styles = linkStyles,
                                linkInteractionListener = LinkInteractionListener { onOpenFile(fileTarget) },
                            ),
                        ) { n.children().forEach { appendNode(it, inLink = true) } }
                        else -> n.children().forEach { appendNode(it, inLink) }
                    }
                }
                is Image -> { append("[Image: "); n.children().forEach { appendNode(it, inLink) }; append("]") }
                is HtmlInline -> append(n.literal)
                else -> n.children().forEach { appendNode(it, inLink) }
            }
        }
        if (leadingText != null) append(leadingText)
        node.children().drop(skipFirstNodes).forEach { appendNode(it) }
    }
}

internal data class InlineLinkRange(
    val start: Int,
    val end: Int,
    val annotation: LinkAnnotation,
    val pressedBackground: Color?,
)

internal data class PreparedInlineMarkdown(
    val text: AnnotatedString,
    val links: List<InlineLinkRange>,
)

internal fun stripLinkAnnotationsForDirectHitTest(annotated: AnnotatedString): PreparedInlineMarkdown {
    val rawLinks = annotated.getLinkAnnotations(0, annotated.length)
    if (rawLinks.isEmpty()) return PreparedInlineMarkdown(annotated, emptyList())
    val stripped = buildAnnotatedString {
        append(annotated.text)
        rawLinks.forEach { range ->
            range.item.styles?.style?.let { baseStyle ->
                addStyle(baseStyle, range.start, range.end)
            }
        }
        annotated.spanStyles.forEach { span ->
            addStyle(span.item, span.start, span.end)
        }
        annotated.paragraphStyles.forEach { style ->
            addStyle(style.item, style.start, style.end)
        }
        annotated.getStringAnnotations(0, annotated.length).forEach { ann ->
            addStringAnnotation(ann.tag, ann.item, ann.start, ann.end)
        }
        annotated.getTtsAnnotations(0, annotated.length).forEach { ann ->
            addTtsAnnotation(ann.item, ann.start, ann.end)
        }
    }
    val links = rawLinks.map { range ->
        InlineLinkRange(
            start = range.start,
            end = range.end,
            annotation = range.item,
            pressedBackground = range.item.styles?.pressedStyle?.background?.takeIf { it != Color.Unspecified },
        )
    }
    return PreparedInlineMarkdown(stripped, links)
}

internal data class LinkRectHit(
    val linkIndex: Int,
    val rects: List<Rect>,
)

internal fun findNearestLinkHitIndex(
    pointX: Float,
    pointY: Float,
    candidates: List<LinkRectHit>,
    horizontalSlopPx: Float,
    verticalSlopPx: Float,
): Int? {
    for (candidate in candidates) {
        if (candidate.rects.any { rect ->
                pointX in rect.left..rect.right && pointY in rect.top..rect.bottom
            }
        ) {
            return candidate.linkIndex
        }
    }
    var bestIndex: Int? = null
    var bestDistSq = Float.POSITIVE_INFINITY
    for (candidate in candidates) {
        for (rect in candidate.rects) {
            if (pointX in (rect.left - horizontalSlopPx)..(rect.right + horizontalSlopPx) &&
                pointY in (rect.top - verticalSlopPx)..(rect.bottom + verticalSlopPx)
            ) {
                val clampedX = pointX.coerceIn(rect.left, rect.right)
                val clampedY = pointY.coerceIn(rect.top, rect.bottom)
                val dx = pointX - clampedX
                val dy = pointY - clampedY
                val distSq = dx * dx + dy * dy
                if (distSq < bestDistSq) {
                    bestDistSq = distSq
                    bestIndex = candidate.linkIndex
                }
            }
        }
    }
    return bestIndex
}

private fun linkRectsForRange(layout: TextLayoutResult, start: Int, end: Int): List<Rect> {
    val textLen = layout.layoutInput.text.length
    if (textLen <= 0 || end <= start) return emptyList()
    val s = start.coerceIn(0, textLen - 1)
    val e = end.coerceIn(s + 1, textLen)
    val firstLine = layout.getLineForOffset(s)
    val lastLine = layout.getLineForOffset(e - 1)
    return buildList {
        for (line in firstLine..lastLine) {
            val lineStart = maxOf(s, layout.getLineStart(line))
            val lineEnd = minOf(e, layout.getLineEnd(line, visibleEnd = true))
            if (lineEnd <= lineStart) continue
            val firstBox = layout.getBoundingBox(lineStart)
            val lastBox = layout.getBoundingBox(lineEnd - 1)
            var left = minOf(firstBox.left, lastBox.left)
            var right = maxOf(firstBox.right, lastBox.right)
            if (right <= left) {
                left = layout.getLineLeft(line)
                right = layout.getLineRight(line)
            }
            val top = layout.getLineTop(line)
            val bottom = layout.getLineBottom(line)
            if (right > left && bottom > top) {
                add(Rect(left, top, right, bottom))
            }
        }
    }
}

internal fun invokeMarkdownLink(annotation: LinkAnnotation, uriHandler: UriHandler) {
    when (annotation) {
        is LinkAnnotation.Clickable -> annotation.linkInteractionListener?.onClick(annotation)
        is LinkAnnotation.Url -> {
            val listener = annotation.linkInteractionListener
            if (listener != null) listener.onClick(annotation)
            else runCatching { uriHandler.openUri(annotation.url) }
        }
    }
}

@Composable
private fun InlineText(
    node: Node,
    style: TextStyle = MaterialTheme.typography.bodyLarge,
    workspace: String = "",
    onOpenFile: ((String) -> Unit)? = null,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)? = null,
    inSurfaceBubble: Boolean = false,
    onMantleCard: Boolean = false,
    skipFirstNodes: Int = 0,
    leadingText: String? = null,
) {
    val uri = LocalUriHandler.current
    val palette = LocalModexPalette.current
    val currentOnOpenFile by rememberUpdatedState(onOpenFile)
    val currentOnOpenLocalPreviewUrl by rememberUpdatedState(onOpenLocalPreviewUrl)
    val hasOpenFile = onOpenFile != null
    val hasLocalPreview = onOpenLocalPreviewUrl != null
    val content = remember(node, palette, workspace, inSurfaceBubble, onMantleCard, hasOpenFile, hasLocalPreview, uri, skipFirstNodes, leadingText) {
        buildInlineMarkdown(
            node = node,
            palette = palette,
            workspace = workspace,
            onOpenFile = if (hasOpenFile) ({ path -> currentOnOpenFile?.invoke(path) }) else null,
            onOpenUrl = { dest -> runCatching { uri.openUri(dest) } },
            onOpenLocalPreviewUrl = if (hasLocalPreview) ({ link -> currentOnOpenLocalPreviewUrl?.invoke(link) }) else null,
            inSurfaceBubble = inSurfaceBubble,
            onMantleCard = onMantleCard,
            skipFirstNodes = skipFirstNodes,
            leadingText = leadingText,
        )
    }
    val prepared = remember(content) { stripLinkAnnotationsForDirectHitTest(content) }
    val searchHighlight = LocalTranscriptSearchHighlight.current
    val displayContent = remember(prepared, searchHighlight, palette) {
        if (searchHighlight.query.isEmpty()) prepared.text
        else applySearchHighlight(prepared.text, searchHighlight.query, searchHighlightSpanStyle(palette, searchHighlight.isActiveMatch))
    }
    var textLayout by remember { mutableStateOf<TextLayoutResult?>(null) }
    var pressedLinkIndex by remember { mutableStateOf<Int?>(null) }
    LaunchedEffect(prepared) { pressedLinkIndex = null }
    val textModifier = if (prepared.links.isNotEmpty()) {
        val latestLinks by rememberUpdatedState(prepared.links)
        val latestDisplayLen by rememberUpdatedState(displayContent.length)
        val latestUri by rememberUpdatedState(uri)
        val latestPalette by rememberUpdatedState(palette)
        val linkAccessibilityActions = remember(prepared, latestUri) {
            prepared.links.mapNotNull { link ->
                val rawLabel = prepared.text.text
                    .substring(
                        link.start.coerceIn(0, prepared.text.text.length),
                        link.end.coerceIn(link.start.coerceIn(0, prepared.text.text.length), prepared.text.text.length),
                    )
                    .trim()
                if (rawLabel.isEmpty()) null
                else CustomAccessibilityAction(rawLabel) {
                    invokeMarkdownLink(link.annotation, latestUri)
                    true
                }
            }
        }
        Modifier
            .fillMaxWidth()
            .drawBehind {
                val idx = pressedLinkIndex ?: return@drawBehind
                val layout = textLayout ?: return@drawBehind
                val link = latestLinks.getOrNull(idx) ?: return@drawBehind
                if (layout.layoutInput.text.length != latestDisplayLen) return@drawBehind
                val bg = link.pressedBackground ?: latestPalette.accent.copy(alpha = if (latestPalette.isDark) 0.22f else 0.16f)
                val hPad = 2.dp.toPx()
                val radius = 4.dp.toPx()
                linkRectsForRange(layout, link.start, link.end).forEach { rect ->
                    drawRoundRect(
                        color = bg,
                        topLeft = Offset((rect.left - hPad).coerceAtLeast(0f), rect.top),
                        size = Size(rect.width + hPad * 2f, rect.height),
                        cornerRadius = CornerRadius(radius, radius),
                    )
                }
            }
            .semantics {
                if (linkAccessibilityActions.isNotEmpty()) {
                    customActions = linkAccessibilityActions
                }
            }
            .pointerInput(Unit) {
                awaitEachGesture {
                    val down = awaitFirstDown(requireUnconsumed = true, pass = PointerEventPass.Main)
                    val layout = textLayout ?: return@awaitEachGesture
                    val links = latestLinks
                    if (links.isEmpty() || layout.layoutInput.text.length != latestDisplayLen) return@awaitEachGesture
                    val candidates = links.mapIndexed { i, link ->
                        LinkRectHit(i, linkRectsForRange(layout, link.start, link.end))
                    }
                    val hitIndex = findNearestLinkHitIndex(
                        pointX = down.position.x,
                        pointY = down.position.y,
                        candidates = candidates,
                        horizontalSlopPx = 6.dp.toPx(),
                        verticalSlopPx = 10.dp.toPx(),
                    ) ?: return@awaitEachGesture
                    pressedLinkIndex = hitIndex
                    val downPos = down.position
                    val downTime = down.uptimeMillis
                    val longPressTimeoutMs = viewConfiguration.longPressTimeoutMillis
                    var lastEventTime = downTime
                    var cancelled = false
                    var upChange: PointerInputChange? = null
                    try {
                        while (true) {
                            val remaining = (longPressTimeoutMs - (lastEventTime - downTime)).coerceAtLeast(1L)
                            val event = withTimeoutOrNull(remaining) {
                                awaitPointerEvent(PointerEventPass.Main)
                            }
                            if (event == null || event.changes.size > 1) {
                                cancelled = true
                                break
                            }
                            val change = event.changes.firstOrNull { it.id == down.id }
                            if (change == null || change.isConsumed) {
                                cancelled = true
                                break
                            }
                            lastEventTime = change.uptimeMillis
                            if ((change.position - downPos).getDistance() > viewConfiguration.touchSlop) {
                                cancelled = true
                                break
                            }
                            if (!change.pressed) {
                                upChange = change
                                break
                            }
                        }
                    } finally {
                        pressedLinkIndex = null
                    }
                    val released = upChange
                    if (!cancelled && released != null && !released.isConsumed &&
                        (released.uptimeMillis - downTime) < longPressTimeoutMs
                    ) {
                        released.consume()
                        latestLinks.getOrNull(hitIndex)?.let { link ->
                            invokeMarkdownLink(link.annotation, latestUri)
                        }
                    }
                }
            }
    } else {
        Modifier.fillMaxWidth()
    }
    Text(
        displayContent,
        style = style,
        modifier = textModifier,
        onTextLayout = { textLayout = it },
    )
}

@Composable
private fun CodeBlock(
    code: String,
    language: String,
    inSurfaceBubble: Boolean = false,
    onMantleCard: Boolean = false,
) {
    val context = LocalContext.current
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    var copied by remember(code) { mutableStateOf(false) }
    LaunchedEffect(copied) {
        if (copied) {
            delay(1800L)
            copied = false
        }
    }
    val trimmed = remember(code) { code.removeSuffix("\n") }
    val displayLang = remember(trimmed, language) {
        val cleanHint = language.trim()
        when {
            cleanHint.isNotBlank() && !cleanHint.equals("code", ignoreCase = true) -> cleanHint
            else -> inferSyntaxLanguage(trimmed.take(2048)).ifBlank { "code" }
        }
    }
    val fastHighlighted = remember(trimmed, language, syntax) {
        if (trimmed.length <= 256) highlightCode(trimmed, language, syntax) else null
    }
    val cacheKey = Triple(trimmed, language, syntax)
    val lastTextRef = remember { arrayOf("") }
    var styledCache by remember { mutableStateOf<Triple<String, String, SyntaxPalette>?>(null) }
    var styledValue by remember { mutableStateOf<AnnotatedString?>(null) }
    LaunchedEffect(trimmed, language, syntax) {
        if (trimmed.length <= 256) {
            lastTextRef[0] = trimmed
            return@LaunchedEffect
        }
        val prev = lastTextRef[0]
        val isIncrementalGrowth = prev.isNotEmpty() && trimmed.length > prev.length && trimmed.startsWith(prev)
        lastTextRef[0] = trimmed
        if (isIncrementalGrowth) {
            delay(60L)
        }
        val computed = withContext(Dispatchers.Default) { highlightCode(trimmed, language, syntax) }
        styledCache = cacheKey
        styledValue = computed
    }
    val highlighted = fastHighlighted ?: if (styledCache == cacheKey && styledValue != null) {
        styledValue!!
    } else {
        AnnotatedString(trimmed)
    }
    val searchHighlight = LocalTranscriptSearchHighlight.current
    val displayCode = remember(highlighted, searchHighlight, palette) {
        if (searchHighlight.query.isEmpty()) highlighted
        else applySearchHighlight(highlighted, searchHighlight.query, searchHighlightSpanStyle(palette, searchHighlight.isActiveMatch))
    }
    val borderColor = softHairline(palette)
    val codeShape = RoundedCornerShape(12.dp)
    Surface(
        color = modexGlassSurfaceColor(if (onMantleCard) palette.crust else palette.mantle, palette, strong = true),
        shape = codeShape,
        border = modexGlassBorder(palette),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(Modifier.modexGlassSheen(codeShape, palette, strong = true)) {
            Row(
                Modifier.fillMaxWidth().padding(start = 14.dp, end = 4.dp),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = androidx.compose.ui.Alignment.CenterVertically,
            ) {
                Text(displayLang, color = palette.subtext, style = MaterialTheme.typography.labelMedium)
                TextButton(onClick = {
                    if (copyToClipboard(context, "Code", code)) copied = true else notifyCopyFailed(context)
                }) { Text(if (copied) tr("Copied", "Đã sao chép") else tr("Copy code", "Chép mã")) }
            }
            HorizontalDivider(color = borderColor)
            val codeScroll = rememberScrollState()
            Text(
                displayCode,
                fontFamily = FontFamily.Monospace,
                style = MaterialTheme.typography.bodyMedium,
                modifier = Modifier.yieldSidebarSwipe(codeScroll).horizontalScroll(codeScroll).padding(14.dp),
            )
        }
    }
}

@Composable
private fun MarkdownTable(
    table: TableBlock,
    workspace: String,
    onOpenFile: ((String) -> Unit)?,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)? = null,
    inSurfaceBubble: Boolean = false,
    onMantleCard: Boolean = false,
) {
    val context = LocalContext.current
    val palette = LocalModexPalette.current
    val rows = table.children().flatMap { it.children() }
    val columns = rows.firstOrNull()?.children()?.size ?: return
    val plainRows = remember(table) { extractTableRows(table) }
    var copiedFormat by remember(table) { mutableStateOf<String?>(null) }
    LaunchedEffect(copiedFormat) {
        if (copiedFormat != null) {
            delay(1800L)
            copiedFormat = null
        }
    }
    val headerBg = if (inSurfaceBubble) palette.base else palette.surface
    val cellBg = if (onMantleCard) palette.crust else palette.mantle
    val borderColor = softHairline(palette)
    val tableShape = RoundedCornerShape(12.dp)
    Surface(
        color = cellBg,
        shape = tableShape,
        border = BorderStroke(0.5.dp, borderColor),
        tonalElevation = 0.dp,
        shadowElevation = 0.dp,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(Modifier.fillMaxWidth()) {
            Row(
                Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    tr("Table", "Bảng") + " · ${rows.size}×$columns",
                    color = palette.subtext,
                    style = MaterialTheme.typography.labelMedium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f).padding(end = 4.dp),
                )
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    TextButton(
                        onClick = {
                            val md = serializeTableMarkdown(plainRows)
                            if (copyToClipboard(context, "Table Markdown", md)) copiedFormat = "md"
                            else notifyCopyFailed(context)
                        },
                        modifier = Modifier.defaultMinSize(minWidth = 84.dp),
                    ) {
                        Text(
                            if (copiedFormat == "md") tr("Copied", "Đã chép") else tr("Copy MD", "Chép MD"),
                            style = MaterialTheme.typography.labelMedium,
                            maxLines = 1,
                            softWrap = false,
                        )
                    }
                    TextButton(
                        onClick = {
                            val csv = serializeTableCsv(plainRows)
                            if (copyToClipboard(context, "Table CSV", csv)) copiedFormat = "csv"
                            else notifyCopyFailed(context)
                        },
                        modifier = Modifier.defaultMinSize(minWidth = 88.dp),
                    ) {
                        Text(
                            if (copiedFormat == "csv") tr("Copied", "Đã chép") else tr("Copy CSV", "Chép CSV"),
                            style = MaterialTheme.typography.labelMedium,
                            maxLines = 1,
                            softWrap = false,
                        )
                    }
                }
            }
            HorizontalDivider(color = borderColor)
            BoxWithConstraints(Modifier.fillMaxWidth()) {
                val tableWidth = if (columns <= 2) maxWidth else maxOf(maxWidth, 112.dp * columns)
                val tableScroll = rememberScrollState()
                val scroll = if (tableWidth > maxWidth) Modifier.yieldSidebarSwipe(tableScroll).horizontalScroll(tableScroll) else Modifier
                Column(scroll.width(tableWidth)) {
                    for (row in rows) {
                        Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min)) {
                            row.children().forEach { cell ->
                                val header = (cell as? TableCell)?.isHeader == true
                                Surface(
                                    color = if (header) headerBg else cellBg,
                                    border = BorderStroke(0.5.dp, borderColor),
                                    modifier = Modifier.weight(1f).fillMaxHeight(),
                                ) {
                                    Box(Modifier.padding(horizontal = 10.dp, vertical = 8.dp)) {
                                        InlineText(
                                            cell,
                                            MaterialTheme.typography.bodyMedium.copy(
                                                fontWeight = if (header) FontWeight.SemiBold else FontWeight.Normal,
                                            ),
                                            workspace = workspace,
                                            onOpenFile = onOpenFile,
                                            onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                                            inSurfaceBubble = false,
                                            onMantleCard = onMantleCard,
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
