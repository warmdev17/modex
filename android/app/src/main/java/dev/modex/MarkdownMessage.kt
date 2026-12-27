package dev.modex

import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.*
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerInputChange
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.*
import androidx.compose.ui.text.font.*
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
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
        Column(
            Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(if (inSurfaceBubble || compactLists) 8.dp else 12.dp),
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
    }
    if (selectable) SelectionContainer { content() } else content()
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
    val palette = LocalModexPalette.current
    for (node in parent.children()) when (node) {
        is org.commonmark.node.Paragraph -> InlineText(
            node,
            style = bodyStyle,
            workspace = workspace,
            onOpenFile = onOpenFile,
            onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
            inSurfaceBubble = inSurfaceBubble,
            onMantleCard = onMantleCard,
        )
        is Heading -> InlineText(
            node,
            when (node.level) {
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
                MermaidDiagramCard(
                    code = node.literal,
                    modifier = Modifier.fillMaxWidth(),
                )
            } else {
                CodeBlock(
                    code = node.literal,
                    language = fencedLang,
                    inSurfaceBubble = inSurfaceBubble,
                    onMantleCard = onMantleCard,
                )
            }
        }
        is IndentedCodeBlock -> CodeBlock(
            code = node.literal,
            language = "",
            inSurfaceBubble = inSurfaceBubble,
            onMantleCard = onMantleCard,
        )
        is BulletList -> MarkdownList(node, null, workspace, onOpenFile, onOpenLocalPreviewUrl, inSurfaceBubble, onMantleCard, bodyStyle, compactLists)
        is OrderedList -> MarkdownList(node, node.markerStartNumber, workspace, onOpenFile, onOpenLocalPreviewUrl, inSurfaceBubble, onMantleCard, bodyStyle, compactLists)
        is BlockQuote -> {
            val quoteShape = RoundedCornerShape(10.dp)
            val uiStyle = LocalModexUiStyle.current
            val quoteFill = if (uiStyle == ModexUiStyle.GLASSY) {
                modexGlassSurfaceColor(if (onMantleCard) palette.surface else palette.mantle, palette, strong = false)
            } else {
                if (onMantleCard) palette.surface.copy(alpha = 0.6f) else palette.mantle
            }
            Surface(
                color = quoteFill,
                shape = quoteShape,
                border = modexGlassBorder(palette),
            ) {
                Column(
                    Modifier
                        .modexGlassSheen(quoteShape, palette, strong = false)
                        .padding(12.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    MarkdownBlocks(node, workspace, onOpenFile, onOpenLocalPreviewUrl, inSurfaceBubble = false, onMantleCard = false, bodyStyle = bodyStyle, compactLists = compactLists)
                }
            }
        }
        is ThematicBreak -> HorizontalDivider(color = if (inSurfaceBubble || onMantleCard) palette.hairline else palette.surface)
        is TableBlock -> MarkdownTable(node, workspace, onOpenFile, onOpenLocalPreviewUrl, inSurfaceBubble, onMantleCard)
        is HtmlBlock -> {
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
        node.children().forEach { appendNode(it) }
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
) {
    val uri = LocalUriHandler.current
    val palette = LocalModexPalette.current
    val currentOnOpenFile by rememberUpdatedState(onOpenFile)
    val currentOnOpenLocalPreviewUrl by rememberUpdatedState(onOpenLocalPreviewUrl)
    val hasOpenFile = onOpenFile != null
    val hasLocalPreview = onOpenLocalPreviewUrl != null
    val content = remember(node, palette, workspace, inSurfaceBubble, onMantleCard, hasOpenFile, hasLocalPreview, uri) {
        buildInlineMarkdown(
            node = node,
            palette = palette,
            workspace = workspace,
            onOpenFile = if (hasOpenFile) ({ path -> currentOnOpenFile?.invoke(path) }) else null,
            onOpenUrl = { dest -> runCatching { uri.openUri(dest) } },
            onOpenLocalPreviewUrl = if (hasLocalPreview) ({ link -> currentOnOpenLocalPreviewUrl?.invoke(link) }) else null,
            inSurfaceBubble = inSurfaceBubble,
            onMantleCard = onMantleCard,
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
            else -> inferSyntaxLanguage(trimmed).ifBlank { "code" }
        }
    }
    val highlighted = remember(trimmed, language, syntax) { highlightCode(trimmed, language, syntax) }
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
    val palette = LocalModexPalette.current
    val rows = table.children().flatMap { it.children() }
    val columns = rows.firstOrNull()?.children()?.size ?: return
    val headerBg = if (inSurfaceBubble) palette.base else palette.surface
    val cellBg = if (onMantleCard) palette.crust else palette.mantle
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
                            border = BorderStroke(0.5.dp, softHairline(palette)),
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
