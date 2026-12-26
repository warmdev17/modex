package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

internal const val INITIAL_DIFF_VISIBLE_ROWS = 80
internal const val DIFF_PAGE_INCREMENT = 120

internal fun nextDiffVisibleCount(current: Int, total: Int): Int =
    minOf(total, current + DIFF_PAGE_INCREMENT)

internal enum class DiffRowKind { CONTEXT, ADD, DEL, HUNK }

internal data class DiffRow(
    val lineNumber: Int?,
    val kind: DiffRowKind,
    val text: String,
)

internal data class TurnFileDiff(
    val path: String,
    val name: String,
    val added: Int,
    val removed: Int,
    val rawDiff: String,
    val rows: List<DiffRow>,
)

internal data class TurnDiffSummary(
    val key: String,
    val files: List<TurnFileDiff>,
) {
    val totalAdded: Int get() = files.sumOf { it.added }
    val totalRemoved: Int get() = files.sumOf { it.removed }
}

private val hunkHeaderRegex = Regex("""^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@""")

internal fun parseUnifiedDiffRows(diff: String): Triple<Int, Int, List<DiffRow>> {
    if (diff.isBlank()) return Triple(0, 0, emptyList())
    var added = 0
    var removed = 0
    var newLine = 1
    var oldLine = 1
    var seenHunk = false
    val rows = mutableListOf<DiffRow>()
    for (raw in diff.lineSequence()) {
        val line = raw.removeSuffix("\r")
        if (line.startsWith("diff --git ") || line.startsWith("diff -- ") || line.startsWith("index ") ||
            line.startsWith("--- ") || line.startsWith("+++ ") || line.startsWith("\\ No newline")) {
            continue
        }
        val hunk = hunkHeaderRegex.find(line)
        if (hunk != null) {
            seenHunk = true
            oldLine = hunk.groupValues[1].toIntOrNull() ?: 1
            newLine = hunk.groupValues[2].toIntOrNull() ?: 1
            rows += DiffRow(null, DiffRowKind.HUNK, line)
            continue
        }
        when {
            line.startsWith("+") -> {
                added++
                rows += DiffRow(if (seenHunk) newLine++ else newLine++, DiffRowKind.ADD, line)
            }
            line.startsWith("-") -> {
                removed++
                rows += DiffRow(if (seenHunk) oldLine++ else oldLine++, DiffRowKind.DEL, line)
            }
            else -> {
                val n = if (seenHunk) newLine++ else newLine++
                oldLine++
                rows += DiffRow(n, DiffRowKind.CONTEXT, line)
            }
        }
        if (rows.size >= 800) break
    }
    return Triple(added, removed, rows)
}

internal fun diffRowSignAndContent(row: DiffRow): Pair<String, String> {
    if (row.kind == DiffRowKind.HUNK) return "" to row.text
    val first = row.text.firstOrNull()
    return when {
        first == '+' || first == '-' || first == ' ' -> first.toString() to row.text.substring(1)
        row.kind == DiffRowKind.ADD -> "+" to row.text
        row.kind == DiffRowKind.DEL -> "-" to row.text
        else -> " " to row.text
    }
}

internal fun highlightDiffLine(
    codeContent: String,
    languageHint: String,
    kind: DiffRowKind,
    syntax: SyntaxPalette = CatppuccinMochaSyntax,
    baseTextColor: Color = Mocha.Text,
    subtextColor: Color = Mocha.Subtext,
): AnnotatedString = highlightDiffLineResolved(
    codeContent = codeContent,
    explicitLang = detectSyntaxLanguage(languageHint),
    kind = kind,
    syntax = syntax,
    baseTextColor = baseTextColor,
    subtextColor = subtextColor,
)

private fun highlightDiffLineResolved(
    codeContent: String,
    explicitLang: String,
    kind: DiffRowKind,
    syntax: SyntaxPalette,
    baseTextColor: Color,
    subtextColor: Color,
): AnnotatedString {
    if (kind == DiffRowKind.HUNK) {
        val markerClose = codeContent.indexOf(" @@", startIndex = 2)
        return buildAnnotatedString {
            append(codeContent)
            if (markerClose > 0 && markerClose + 3 < codeContent.length) {
                addStyle(SpanStyle(color = syntax.diffHunk, fontWeight = FontWeight.Medium), 0, markerClose + 3)
                addStyle(SpanStyle(color = subtextColor), markerClose + 3, codeContent.length)
            } else {
                addStyle(SpanStyle(color = syntax.diffHunk, fontWeight = FontWeight.Medium), 0, codeContent.length)
            }
        }
    }
    if (explicitLang.isEmpty()) {
        val plainColor = when (kind) {
            DiffRowKind.ADD -> syntax.diffAdd
            DiffRowKind.DEL -> syntax.diffDel
            DiffRowKind.CONTEXT -> baseTextColor
            DiffRowKind.HUNK -> syntax.diffHunk
        }
        return buildAnnotatedString {
            append(codeContent)
            if (codeContent.isNotEmpty()) {
                addStyle(SpanStyle(color = plainColor), 0, codeContent.length)
            }
        }
    }
    val defaultInk = when (kind) {
        DiffRowKind.DEL -> baseTextColor.copy(alpha = 0.88f)
        else -> baseTextColor
    }
    val spans = tokenizeCode(codeContent, explicitLang, syntax)
    return buildAnnotatedString {
        append(codeContent)
        if (codeContent.isNotEmpty()) {
            addStyle(SpanStyle(color = defaultInk), 0, codeContent.length)
        }
        for (span in spans) {
            val style = if (kind == DiffRowKind.DEL && span.style.color != Color.Unspecified) {
                span.style.copy(color = span.style.color.copy(alpha = 0.90f))
            } else {
                span.style
            }
            addStyle(style, span.start, span.end)
        }
    }
}

internal fun buildFormattedDiffRowText(
    row: DiffRow,
    lineNumWidth: Int,
    languageHint: String,
    syntax: SyntaxPalette = CatppuccinMochaSyntax,
    baseTextColor: Color = Mocha.Text,
    subtextColor: Color = Mocha.Subtext,
    resolvedLanguage: String = detectSyntaxLanguage(languageHint),
): AnnotatedString {
    val lineNumStr = row.lineNumber?.toString()?.padStart(lineNumWidth, ' ') ?: " ".repeat(lineNumWidth)
    val (sign, codeContent) = diffRowSignAndContent(row)
    val highlighted = highlightDiffLineResolved(
        codeContent = codeContent,
        explicitLang = resolvedLanguage,
        kind = row.kind,
        syntax = syntax,
        baseTextColor = baseTextColor,
        subtextColor = subtextColor,
    )
    return buildAnnotatedString {
        withStyle(SpanStyle(color = subtextColor.copy(alpha = 0.65f), fontSize = 11.sp)) {
            append(lineNumStr)
        }
        append(" ")
        if (row.kind != DiffRowKind.HUNK) {
            val signColor = when (row.kind) {
                DiffRowKind.ADD -> syntax.diffAdd
                DiffRowKind.DEL -> syntax.diffDel
                DiffRowKind.CONTEXT, DiffRowKind.HUNK -> Color.Transparent
            }
            withStyle(SpanStyle(color = signColor, fontWeight = FontWeight.Bold)) {
                append(sign)
            }
            append(" ")
        }
        append(highlighted)
    }
}

internal fun summarizeTurnFileChanges(entries: List<ChatEntry>): TurnDiffSummary? {
    val changes = entries.filter { it.role == "file_change" && it.status != "inProgress" }
    if (changes.isEmpty()) return null
    val parsed = mutableListOf<TurnFileDiff>()
    for (entry in changes) {
        val paths = entry.command.lines().map(String::trim).filter(String::isNotBlank)
        val sections = splitMultiFileDiff(entry.text, paths)
        for ((path, diffText) in sections) {
            val (added, removed, rows) = parseUnifiedDiffRows(diffText)
            val cleanName = path.substringAfterLast('/').substringAfterLast('\\').ifBlank { "file" }
            parsed += TurnFileDiff(path, cleanName, added, removed, diffText, rows)
        }
    }
    if (parsed.isEmpty()) return null
    val merged = linkedMapOf<String, TurnFileDiff>()
    for (item in parsed) {
        val prev = merged[item.path]
        merged[item.path] = if (prev == null) item else item.copy(
            added = prev.added + item.added,
            removed = prev.removed + item.removed,
            rawDiff = listOf(prev.rawDiff, item.rawDiff).filter(String::isNotBlank).joinToString("\n"),
            rows = (prev.rows + item.rows).take(400),
        )
    }
    val first = changes.first()
    val stableKey = if (first.id.isNotBlank()) {
        "fc:${first.turnId}/${first.id}"
    } else {
        "fc:${first.turnId}/${first.command.lineSequence().firstOrNull().orEmpty()}"
    }
    return TurnDiffSummary(
        key = stableKey,
        files = merged.values.toList(),
    )
}

private fun splitMultiFileDiff(raw: String, fallbackPaths: List<String>): List<Pair<String, String>> {
    if (raw.contains("diff -- ")) {
        val out = mutableListOf<Pair<String, String>>()
        val lines = raw.lines()
        var currentPath = ""
        val buf = StringBuilder()
        for (line in lines) {
            if (line.startsWith("diff -- ")) {
                if (currentPath.isNotBlank()) out += currentPath to buf.toString().trimEnd()
                currentPath = line.removePrefix("diff -- ").trim()
                buf.clear()
            } else {
                buf.appendLine(line)
            }
        }
        if (currentPath.isNotBlank()) out += currentPath to buf.toString().trimEnd()
        if (out.isNotEmpty()) return out
    }
    if (fallbackPaths.isEmpty()) return if (raw.isNotBlank()) listOf("changes" to raw) else emptyList()
    if (fallbackPaths.size == 1) return listOf(fallbackPaths.single() to raw)
    return fallbackPaths.mapIndexed { idx, path -> path to if (idx == 0) raw else "" }
}

private fun estimateVisualColumns(text: CharSequence): Int {
    var cols = 0
    var i = 0
    while (i < text.length) {
        val cp = Character.codePointAt(text, i)
        i += Character.charCount(cp)
        cols += when {
            cp == '\t'.code -> 4
            cp >= 0x1100 && (
                cp in 0x1100..0x115F ||
                    cp in 0x2E80..0x9FFF ||
                    cp in 0xAC00..0xD7AF ||
                    cp in 0xF900..0xFAFF ||
                    cp in 0xFE10..0xFE6F ||
                    cp in 0xFF00..0xFF60 ||
                    cp >= 0x1F300
                ) -> 2
            else -> 1
        }
    }
    return cols
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun DiffRowsBox(
    rows: List<DiffRow>,
    modifier: Modifier = Modifier,
    filePath: String = "",
    diffStaged: Boolean = false,
    onQuoteToComposer: ((String) -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val density = LocalDensity.current
    val textMeasurer = rememberTextMeasurer()
    val diffScroll = rememberScrollState()
    val resolvedLang = remember(filePath) { detectSyntaxLanguage(filePath) }
    val lineNumWidth = remember(rows) {
        maxOf(3, (rows.maxOfOrNull { it.lineNumber ?: 0 } ?: 0).toString().length)
    }
    var visibleCount by remember(rows, filePath) {
        mutableIntStateOf(minOf(rows.size, INITIAL_DIFF_VISIBLE_ROWS))
    }
    var quoteRange by remember(rows, filePath) { mutableStateOf<Pair<Int, Int>?>(null) }
    val effectiveVisible = visibleCount.coerceAtMost(rows.size)
    val styledCache = remember(rows, filePath, syntax, palette.text, palette.subtext) {
        ArrayList<AnnotatedString>(minOf(rows.size, INITIAL_DIFF_VISIBLE_ROWS))
    }
    while (styledCache.size < effectiveVisible) {
        styledCache.add(
            buildFormattedDiffRowText(
                row = rows[styledCache.size],
                lineNumWidth = lineNumWidth,
                languageHint = filePath,
                syntax = syntax,
                baseTextColor = palette.text,
                subtextColor = palette.subtext,
                resolvedLanguage = resolvedLang,
            ),
        )
    }
    val rowTextStyle = MaterialTheme.typography.bodySmall.copy(
        fontFamily = FontFamily.Monospace,
        lineHeight = 18.sp,
    )
    val maxLineWidthPx = remember(
        rows,
        effectiveVisible,
        styledCache.size,
        rowTextStyle,
        textMeasurer,
        filePath,
        syntax,
        palette.text,
        palette.subtext,
    ) {
        var idx1 = -1
        var idx2 = -1
        var idx3 = -1
        var len1 = -1
        var len2 = -1
        var len3 = -1
        for (idx in 0 until effectiveVisible) {
            val l = estimateVisualColumns(styledCache[idx])
            if (l > len1) {
                idx3 = idx2; len3 = len2
                idx2 = idx1; len2 = len1
                idx1 = idx; len1 = l
            } else if (l > len2) {
                idx3 = idx2; len3 = len2
                idx2 = idx; len2 = l
            } else if (l > len3) {
                idx3 = idx; len3 = l
            }
        }
        var best = 0
        for (idx in intArrayOf(idx1, idx2, idx3)) {
            if (idx < 0) continue
            val measured = textMeasurer.measure(
                text = styledCache[idx],
                style = rowTextStyle,
                softWrap = false,
                maxLines = 1,
            ).size.width
            if (measured > best) best = measured
        }
        best
    }
    val stripeWidthPx = with(density) { 3.dp.toPx() }

    Column(modifier.fillMaxWidth()) {
        BoxWithConstraints(Modifier.fillMaxWidth()) {
            val contentMinWidth = maxOf(maxWidth, with(density) { maxLineWidthPx.toDp() } + 24.dp)
            Column(
                Modifier
                    .fillMaxWidth()
                    .yieldSidebarSwipe(diffScroll)
                    .horizontalScroll(diffScroll)
                    .padding(vertical = 6.dp),
            ) {
                for (i in 0 until effectiveVisible) {
                    val row = rows[i]
                    val isQuoted = quoteRange?.let { i in it.first..it.second } == true
                    val baseBg = when (row.kind) {
                        DiffRowKind.ADD -> palette.diffAddBg
                        DiffRowKind.DEL -> palette.diffDelBg
                        DiffRowKind.HUNK -> palette.surface.copy(alpha = 0.55f)
                        DiffRowKind.CONTEXT -> palette.mantle
                    }
                    val bg = if (isQuoted) {
                        androidx.compose.ui.graphics.lerp(baseBg, palette.accent, if (palette.isDark) 0.24f else 0.18f)
                    } else {
                        baseBg
                    }
                    val accentStripe = when {
                        isQuoted -> palette.accent
                        row.kind == DiffRowKind.ADD -> syntax.diffAdd
                        row.kind == DiffRowKind.DEL -> syntax.diffDel
                        row.kind == DiffRowKind.HUNK -> syntax.diffHunk.copy(alpha = 0.65f)
                        else -> Color.Transparent
                    }
                    val rowDesc = if (isQuoted) {
                        tr("Diff line ${i + 1} selected for quote", "Đã chọn dòng diff ${i + 1} để trích dẫn")
                    } else {
                        tr("Tap to quote diff line ${i + 1}", "Chạm để trích dẫn dòng diff ${i + 1}")
                    }
                    Text(
                        text = styledCache[i],
                        style = rowTextStyle,
                        softWrap = false,
                        maxLines = 1,
                        modifier = Modifier
                            .widthIn(min = contentMinWidth)
                            .background(bg)
                            .let { base ->
                                if (onQuoteToComposer != null) {
                                    base
                                        .clickable(role = Role.Button) {
                                            quoteRange = toggleQuoteSelection(quoteRange, i)
                                        }
                                        .semantics { contentDescription = rowDesc }
                                } else base
                            }
                            .drawBehind {
                                if (accentStripe != Color.Transparent) {
                                    drawRect(accentStripe, size = Size(stripeWidthPx, size.height))
                                }
                            }
                            .padding(start = 11.dp, end = 12.dp, top = 1.dp, bottom = 1.dp),
                    )
                }
            }
        }
        val activeQuote = quoteRange
        if (onQuoteToComposer != null && activeQuote != null) {
            val selectedCount = (activeQuote.second - activeQuote.first + 1).coerceAtLeast(1)
            HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
            FlowRow(
                Modifier
                    .fillMaxWidth()
                    .background(modexGlassSurfaceColor(palette.mantle, palette, strong = true))
                    .padding(horizontal = 10.dp, vertical = 6.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Button(
                    onClick = {
                        val formatted = formatDiffQuote(
                            path = filePath.ifBlank { "diff" },
                            staged = diffStaged,
                            lines = rows.map { it.text },
                            startIdx = activeQuote.first,
                            endIdx = activeQuote.second,
                        )
                        if (formatted.isNotBlank()) {
                            quoteRange = null
                            onQuoteToComposer(formatted)
                        }
                    },
                    shape = CircleShape,
                    colors = ButtonDefaults.buttonColors(
                        containerColor = palette.accent,
                        contentColor = contrastInkFor(palette.accent),
                    ),
                    elevation = null,
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 0.dp),
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    Text(
                        if (selectedCount == 1) {
                            tr("Ask about diff", "Hỏi về đoạn diff")
                        } else {
                            tr("Ask about diff ($selectedCount)", "Hỏi về đoạn diff ($selectedCount)")
                        },
                        style = MaterialTheme.typography.labelMedium,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
                TextButton(
                    onClick = { quoteRange = null },
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    Text(
                        tr("Clear", "Bỏ chọn"),
                        style = MaterialTheme.typography.labelMedium,
                        color = palette.subtext,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }
        }
        if (effectiveVisible < rows.size) {
            val remaining = rows.size - effectiveVisible
            val nextStep = minOf(DIFF_PAGE_INCREMENT, remaining)
            HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
            Column(
                Modifier
                    .fillMaxWidth()
                    .background(palette.mantle)
                    .padding(horizontal = 12.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Text(
                    tr("Showing $effectiveVisible of ${rows.size} lines", "Đang hiện $effectiveVisible / ${rows.size} dòng"),
                    style = MaterialTheme.typography.labelSmall,
                    color = palette.subtext,
                )
                FlowRow(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    FilledTonalButton(
                        onClick = { visibleCount = nextDiffVisibleCount(effectiveVisible, rows.size) },
                        colors = ButtonDefaults.filledTonalButtonColors(
                            containerColor = palette.surface,
                            contentColor = palette.accent,
                        ),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(tr("Show +$nextStep", "Hiện thêm $nextStep"), maxLines = 1, softWrap = false)
                    }
                    if (remaining > DIFF_PAGE_INCREMENT) {
                        OutlinedButton(
                            onClick = { visibleCount = rows.size },
                            border = BorderStroke(0.5.dp, softHairline(palette)),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(tr("Show all", "Hiện tất cả"), color = palette.text, maxLines = 1, softWrap = false)
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun TurnDiffSummaryCard(
    summary: TurnDiffSummary,
    workspace: String = "",
    defaultExpanded: Boolean = false,
    onOpenFile: ((String) -> Unit)? = null,
    onExpandDiff: () -> Unit = {},
    onOpenTurnActivity: (() -> Unit)? = null,
    onQuoteToComposer: ((String) -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val context = LocalContext.current
    var expanded by rememberSaveable(summary.key, defaultExpanded) { mutableStateOf(defaultExpanded) }
    val fileCountLabel = if (summary.files.size == 1) {
        val fileName = summary.files.single().name
        tr("Edited $fileName", "Đã sửa $fileName")
    } else {
        tr("Edited ${summary.files.size} files", "Đã sửa ${summary.files.size} tệp")
    }
    if (!defaultExpanded && onOpenTurnActivity != null) {
        val interaction = remember { MutableInteractionSource() }
        val pressed by interaction.collectModexPressedAsState()
        val openDesc = tr("Open turn activity: $fileCountLabel", "Mở hoạt động: $fileCountLabel")
        Row(
            Modifier
                .fillMaxWidth()
                .heightIn(min = 44.dp)
                .clip(RoundedCornerShape(8.dp))
                .background(if (pressed) palette.surface.copy(alpha = 0.55f) else Color.Transparent)
                .clickable(
                    interactionSource = interaction,
                    indication = null,
                    role = Role.Button,
                    onClick = onOpenTurnActivity,
                )
                .semantics { contentDescription = openDesc }
                .padding(horizontal = 2.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            ChatGlyph(ChatIcon.Edit, color = palette.subtext, glyphSize = 16.dp)
            Text(
                fileCountLabel,
                style = MaterialTheme.typography.bodyMedium,
                color = palette.subtext,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f, fill = false),
            )
            if (summary.totalAdded > 0 || summary.totalRemoved > 0) {
                Text(
                    "+${summary.totalAdded}",
                    style = MaterialTheme.typography.labelSmall,
                    color = syntax.diffAdd,
                    fontFamily = FontFamily.Monospace,
                    maxLines = 1,
                    softWrap = false,
                )
                Text(
                    "-${summary.totalRemoved}",
                    style = MaterialTheme.typography.labelSmall,
                    color = syntax.diffDel,
                    fontFamily = FontFamily.Monospace,
                    maxLines = 1,
                    softWrap = false,
                )
            }
            ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext, glyphSize = 15.dp)
        }
        return
    }
    val toggleDesc = if (expanded) {
        tr("Collapse $fileCountLabel", "Thu gọn $fileCountLabel")
    } else {
        tr("Expand $fileCountLabel", "Mở rộng $fileCountLabel")
    }

    Column(Modifier.fillMaxWidth()) {
        val headerShape = RoundedCornerShape(12.dp)
        Surface(
            onClick = {
                val next = !expanded
                if (next) onExpandDiff()
                expanded = next
            },
            color = modexGlassSurfaceColor(palette.mantle, palette, strong = false),
            shape = headerShape,
            border = modexGlassBorder(palette),
            modifier = Modifier.fillMaxWidth().semantics {
                contentDescription = toggleDesc
            },
        ) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .modexGlassSheen(headerShape, palette, strong = false)
                    .padding(horizontal = 12.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                ChatGlyph(ChatIcon.File, color = palette.subtext, glyphSize = 15.dp)
                Text(fileCountLabel, style = MaterialTheme.typography.bodyMedium, color = palette.text)
                Text("+${summary.totalAdded}", style = MaterialTheme.typography.labelMedium, color = syntax.diffAdd, fontFamily = FontFamily.Monospace)
                Text("-${summary.totalRemoved}", style = MaterialTheme.typography.labelMedium, color = syntax.diffDel, fontFamily = FontFamily.Monospace)
                Spacer(Modifier.weight(1f))
                ChatGlyph(if (expanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight, color = palette.subtext)
            }
        }
        if (expanded) {
            Column(Modifier.fillMaxWidth().padding(top = 6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                summary.files.forEach { file ->
                    key(file.path) {
                    var fileExpanded by rememberSaveable(summary.key, file.path, defaultExpanded) {
                        mutableStateOf(defaultExpanded || summary.files.size == 1)
                    }
                    val displayRel = if (workspace.isNotBlank() && file.path.startsWith(workspace.trimEnd('/') + "/")) {
                        file.path.removePrefix(workspace.trimEnd('/') + "/")
                    } else file.path
                    val fileCardShape = RoundedCornerShape(12.dp)
                    Surface(
                        color = modexGlassSurfaceColor(palette.mantle, palette, strong = false),
                        shape = fileCardShape,
                        border = modexGlassBorder(palette),
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Column(
                            Modifier
                                .fillMaxWidth()
                                .modexGlassSheen(fileCardShape, palette, strong = false),
                        ) {
                            Row(
                                Modifier.fillMaxWidth().clickable {
                                    val next = !fileExpanded
                                    if (next) onExpandDiff()
                                    fileExpanded = next
                                }.padding(horizontal = 12.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                ChatGlyph(ChatIcon.File, color = palette.subtext)
                                Column(Modifier.weight(1f)) {
                                    Text(
                                        file.name,
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                        color = palette.text,
                                        textDecoration = if (onOpenFile != null) TextDecoration.Underline else TextDecoration.None,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = if (onOpenFile != null) Modifier.clip(RoundedCornerShape(6.dp)).clickable { onOpenFile(file.path) } else Modifier,
                                    )
                                    if (displayRel != file.name) {
                                        Text(displayRel, style = MaterialTheme.typography.labelSmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                Text("+${file.added}", style = MaterialTheme.typography.labelSmall, color = syntax.diffAdd, fontFamily = FontFamily.Monospace)
                                Text("-${file.removed}", style = MaterialTheme.typography.labelSmall, color = syntax.diffDel, fontFamily = FontFamily.Monospace)
                                if (file.rawDiff.isNotBlank()) {
                                    IconButton(
                                        onClick = { copyMessage(context, file.rawDiff) },
                                        modifier = Modifier.size(32.dp),
                                    ) { ChatGlyph(ChatIcon.Copy, tr("Copy diff", "Sao chép diff"), color = palette.subtext) }
                                }
                                ChatGlyph(if (fileExpanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight, color = palette.subtext)
                            }
                            if (fileExpanded && file.rows.isNotEmpty()) {
                                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                                DiffRowsBox(
                                    rows = file.rows,
                                    filePath = file.path,
                                    diffStaged = false,
                                    onQuoteToComposer = onQuoteToComposer,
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
