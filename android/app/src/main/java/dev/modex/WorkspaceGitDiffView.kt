package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.lerp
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
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

internal enum class GitStatusFilter {
    ALL,
    STAGED,
    MODIFIED,
    UNTRACKED,
}

internal val LocalGitDraftReviewHandler = staticCompositionLocalOf<((String) -> Unit)?> { null }

internal fun filterGitFileEntries(
    stagedFiles: List<GitFileEntry>,
    unstagedFiles: List<GitFileEntry>,
    filter: GitStatusFilter,
): Pair<List<GitFileEntry>, List<GitFileEntry>> = when (filter) {
    GitStatusFilter.ALL -> stagedFiles to unstagedFiles
    GitStatusFilter.STAGED -> stagedFiles to emptyList()
    GitStatusFilter.MODIFIED -> emptyList<GitFileEntry>() to unstagedFiles.filter { !it.untracked && it.status != "?" }
    GitStatusFilter.UNTRACKED -> emptyList<GitFileEntry>() to unstagedFiles.filter { it.untracked || it.status == "?" }
}

internal fun countGitFilesForFilter(
    stagedFiles: List<GitFileEntry>,
    unstagedFiles: List<GitFileEntry>,
    filter: GitStatusFilter,
): Int {
    val (staged, unstaged) = filterGitFileEntries(stagedFiles, unstagedFiles, filter)
    return staged.size + unstaged.size
}

internal fun findDiffHunkIndices(rows: List<DiffRow>): List<Int> = buildList {
    for (i in rows.indices) {
        if (rows[i].kind == DiffRowKind.HUNK) add(i)
    }
}

internal fun computeHunkIndexByRow(rows: List<DiffRow>): Map<Int, Int> {
    val map = HashMap<Int, Int>()
    var nextHunk = 0
    for (i in rows.indices) {
        if (rows[i].kind == DiffRowKind.HUNK) {
            map[i] = nextHunk++
        }
    }
    return map
}

internal fun stepDiffHunkCursor(currentIdx: Int, hunkCount: Int, delta: Int): Int {
    if (hunkCount <= 0) return 0
    return (currentIdx.coerceIn(0, hunkCount - 1) + delta).coerceIn(0, hunkCount - 1)
}

internal fun buildDraftDiffReviewPrompt(
    path: String,
    staged: Boolean,
    untracked: Boolean,
    diffText: String,
    maxDiffChars: Int = 6_000,
): String {
    val safePath = path.trim().ifBlank { "file" }
    val limit = maxDiffChars.coerceAtLeast(200)
    val stateLabel = when {
        untracked -> "untracked"
        staged -> "staged"
        else -> "unstaged"
    }
    val trimmedDiff = diffText.trim()
    if (trimmedDiff.isEmpty()) {
        val inspectHint = when {
            untracked -> "Read `$safePath`"
            staged -> "Inspect `git diff --cached -- $safePath`"
            else -> "Inspect `git diff -- $safePath`"
        }
        return "Review the $stateLabel changes in `$safePath` for bugs, edge cases, and regressions. $inspectHint and reply with actionable findings only — do not edit files or run `git commit`."
    }
    val suffix = "\n…[truncated]"
    val bounded = if (trimmedDiff.length <= limit) {
        trimmedDiff
    } else {
        trimmedDiff.take((limit - suffix.length).coerceAtLeast(1)).trimEnd() + suffix
    }
    val longestFence = Regex("`{3,}").findAll(bounded).maxOfOrNull { it.value.length } ?: 0
    val fence = "`".repeat(maxOf(3, longestFence + 1))
    return buildString {
        appendLine("Review the $stateLabel diff for `$safePath` for bugs, edge cases, and regressions. Reply with actionable findings only — do not edit files or run `git commit`.")
        appendLine()
        appendLine("${fence}diff")
        appendLine(bounded)
        append(fence)
    }
}

private fun formatInlineMarkdownCode(value: String): String {
    val maxRun = Regex("`+").findAll(value).maxOfOrNull { it.value.length } ?: 0
    val delim = "`".repeat(maxRun + 1)
    val needsPad = value.startsWith('`') || value.endsWith('`') || (value.startsWith(' ') && value.endsWith(' '))
    return if (needsPad) "$delim $value $delim" else "$delim$value$delim"
}

internal fun buildDiffLineCommentDraft(
    path: String,
    lineNumber: Int?,
    kind: DiffRowKind,
    lineText: String,
): String {
    val safePath = path.replace("\r", " ").replace("\n", " ").trim().ifBlank { "file" }
    val location = if (lineNumber != null && lineNumber > 0) "$safePath:$lineNumber" else safePath
    val trimmedLine = lineText.removeSuffix("\r")
    val longestFence = Regex("`{3,}").findAll(trimmedLine).maxOfOrNull { it.value.length } ?: 0
    val fence = "`".repeat(maxOf(3, longestFence + 1))
    val kindLabel = when (kind) {
        DiffRowKind.ADD -> "added"
        DiffRowKind.DEL -> "removed"
        DiffRowKind.CONTEXT -> "context"
        DiffRowKind.HUNK -> "hunk"
    }
    return buildString {
        appendLine("Review ${formatInlineMarkdownCode(location)} ($kindLabel line):")
        appendLine()
        appendLine(fence)
        appendLine(trimmedLine)
        appendLine(fence)
        appendLine()
        append("Comment: ")
    }
}

internal fun buildDraftChangesReviewPrompt(
    branch: String,
    files: List<GitFileEntry>,
    maxFiles: Int = 25,
): String {
    val limit = maxFiles.coerceAtLeast(1)
    val distinct = files.filter { it.path.isNotBlank() }.distinctBy { "${it.staged}:${it.path}" }
    val listed = distinct.take(limit)
    val extra = distinct.size - listed.size
    val branchPart = branch.trim().takeIf { it.isNotEmpty() }?.let { " on branch `$it`" }.orEmpty()
    val fileLines = buildString {
        listed.forEach { entry ->
            val tag = when {
                entry.staged -> "staged"
                entry.untracked || entry.status == "?" -> "untracked"
                else -> "modified"
            }
            appendLine("- `${entry.path}` ($tag)")
        }
        if (extra > 0) appendLine("- …and $extra more files")
    }.trimEnd()
    return if (fileLines.isNotEmpty()) {
        "Review the current workspace changes$branchPart for bugs, edge cases, and regressions:\n$fileLines\n\nInspect the relevant diffs and reply with actionable findings only — do not edit files or run `git commit`."
    } else {
        "Review the current workspace changes$branchPart (`git status` / `git diff`) for bugs, edge cases, and regressions. Reply with actionable findings only — do not edit files or run `git commit`."
    }
}

private fun estimateDiffLineVisualWidth(text: CharSequence): Int {
    var width = 0
    for (i in 0 until text.length) {
        width += if (text[i] == '\t') 4 else 1
    }
    return width
}

private fun applyWordDiffHighlight(
    styled: AnnotatedString,
    codeStartOffset: Int,
    spans: List<WordDiffSpan>?,
    highlightColor: Color,
): AnnotatedString {
    if (spans.isNullOrEmpty() || highlightColor == Color.Transparent) return styled
    if (spans.none { it.changed && it.end > it.start }) return styled
    val textLen = styled.length
    return buildAnnotatedString {
        append(styled)
        for (span in spans) {
            if (!span.changed) continue
            val start = (codeStartOffset + span.start).coerceIn(0, textLen)
            val end = (codeStartOffset + span.end).coerceIn(0, textLen)
            if (end > start) {
                addStyle(SpanStyle(background = highlightColor), start, end)
            }
        }
    }
}

@Composable
internal fun GitStatusPill(
    label: String,
    color: Color,
    palette: ModexPalette,
    modifier: Modifier = Modifier,
) {
    val pillShape = RoundedCornerShape(8.dp)
    Surface(
        color = modexGlassSurfaceColor(palette.surface, palette),
        shape = pillShape,
        border = modexGlassBorder(palette, accent = color.copy(alpha = 0.55f)),
        modifier = modifier,
    ) {
        Text(
            label,
            Modifier
                .modexGlassSheen(pillShape, palette)
                .padding(horizontal = 7.dp, vertical = 2.dp),
            style = MaterialTheme.typography.labelSmall,
            color = color,
            maxLines = 1,
            softWrap = false,
        )
    }
}

@Composable
internal fun GitFileSectionHeader(
    title: String,
    actionLabel: String,
    enabled: Boolean,
    onAction: () -> Unit,
    palette: ModexPalette,
) {
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(title, style = MaterialTheme.typography.labelMedium, color = palette.subtext)
        TextButton(
            onClick = onAction,
            enabled = enabled,
            contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp),
        ) {
            Text(
                actionLabel,
                style = MaterialTheme.typography.labelMedium,
                color = if (enabled) palette.accent else palette.subtext.copy(alpha = 0.45f),
            )
        }
    }
}

@Composable
internal fun GitFileChangeRow(
    entry: GitFileEntry,
    canOpen: Boolean,
    canToggleStage: Boolean,
    onOpen: () -> Unit,
    onToggleStage: () -> Unit,
    palette: ModexPalette,
) {
    val fileName = entry.path.substringAfterLast('/')
    val parentDir = entry.path.substringBeforeLast('/', "")
    val subtitle = when {
        entry.oldPath.isNotBlank() -> "${entry.oldPath} → ${entry.path}"
        parentDir.isNotBlank() -> parentDir
        else -> ""
    }
    val statusTint = when (entry.status) {
        "A", "?" -> palette.success
        "D", "U" -> palette.danger
        "R", "C" -> palette.accent
        else -> palette.warning
    }
    val toggleInteraction = remember { MutableInteractionSource() }
    val togglePressed by toggleInteraction.collectModexPressedAsState(canToggleStage)
    val rowInteraction = remember { MutableInteractionSource() }
    val rowPressed by rowInteraction.collectModexPressedAsState(canOpen)
    val rowBg = if (rowPressed && canOpen) pressedContainerColor(palette.surface, palette) else Color.Transparent

    Row(
        Modifier.fillMaxWidth()
            .background(rowBg)
            .clickable(
                enabled = canOpen,
                interactionSource = rowInteraction,
                indication = null,
                role = Role.Button,
                onClick = onOpen,
            )
            .padding(start = 12.dp, end = 4.dp, top = 6.dp, bottom = 6.dp)
            .heightIn(min = 44.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        val badgeShape = RoundedCornerShape(6.dp)
        Surface(
            color = statusTint.copy(alpha = if (palette.isDark) 0.18f else 0.12f),
            shape = badgeShape,
            border = modexGlassBorder(palette, accent = statusTint.copy(alpha = 0.55f)),
            modifier = Modifier.size(26.dp),
        ) {
            Box(Modifier.modexGlassSheen(badgeShape, palette), contentAlignment = Alignment.Center) {
                Text(
                    entry.status,
                    style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                    fontWeight = FontWeight.Bold,
                    color = statusTint,
                )
            }
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(
                fileName,
                style = MaterialTheme.typography.bodyMedium,
                fontWeight = FontWeight.Medium,
                color = palette.text,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (subtitle.isNotBlank()) {
                Text(
                    subtitle,
                    style = MaterialTheme.typography.labelSmall,
                    color = palette.subtext,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (entry.binary) {
            Text("BIN", style = MaterialTheme.typography.labelSmall, color = palette.subtext)
        } else if (entry.added > 0 || entry.removed > 0) {
            Row(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                if (entry.added > 0) {
                    Text("+${entry.added}", style = MaterialTheme.typography.labelSmall, color = palette.success)
                }
                if (entry.removed > 0) {
                    Text("-${entry.removed}", style = MaterialTheme.typography.labelSmall, color = palette.danger)
                }
            }
        }
        val toggleLabel = if (entry.staged) {
            tr("Unstage ${entry.path}", "Bỏ stage ${entry.path}")
        } else {
            tr("Stage ${entry.path}", "Stage ${entry.path}")
        }
        Box(
            Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp)
                .clip(RoundedCornerShape(10.dp))
                .clickable(
                    enabled = canToggleStage,
                    interactionSource = toggleInteraction,
                    indication = null,
                    role = Role.Button,
                    onClick = onToggleStage,
                )
                .semantics { contentDescription = toggleLabel },
            contentAlignment = Alignment.Center,
        ) {
            val btnColor = modexGlassSurfaceColor(cardControlSurfaceColor(palette), palette)
            val toggleShape = RoundedCornerShape(8.dp)
            Surface(
                color = if (togglePressed && canToggleStage) pressedContainerColor(btnColor, palette) else btnColor,
                shape = toggleShape,
                border = modexGlassBorder(palette),
                modifier = Modifier.size(30.dp),
            ) {
                Box(Modifier.modexGlassSheen(toggleShape, palette), contentAlignment = Alignment.Center) {
                    Text(
                        if (entry.staged) "−" else "+",
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.Bold,
                        color = if (canToggleStage) palette.accent else palette.subtext.copy(alpha = 0.45f),
                    )
                }
            }
        }
    }
}

@Composable
private fun GitHunkJumpBar(
    activeHunkIdx: Int,
    hunkCount: Int,
    onPrev: () -> Unit,
    onNext: () -> Unit,
    palette: ModexPalette,
) {
    val safeIdx = activeHunkIdx.coerceIn(0, (hunkCount - 1).coerceAtLeast(0))
    val prevEnabled = safeIdx > 0
    val nextEnabled = safeIdx < hunkCount - 1
    Row(
        Modifier
            .fillMaxWidth()
            .background(modexGlassSurfaceColor(palette.surface, palette, strong = false))
            .padding(horizontal = 10.dp, vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Text(
            tr("Hunk ${safeIdx + 1}/$hunkCount", "Đoạn ${safeIdx + 1}/$hunkCount"),
            style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
            color = palette.subtext,
            maxLines = 1,
            softWrap = false,
            modifier = Modifier.weight(1f).widthIn(min = 72.dp),
        )
        OutlinedButton(
            onClick = onPrev,
            enabled = prevEnabled,
            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 0.dp),
            modifier = Modifier.heightIn(min = 48.dp).widthIn(min = 76.dp),
        ) {
            ChatGlyph(
                ChatIcon.ChevronUp,
                color = if (prevEnabled) palette.accent else palette.subtext.copy(alpha = 0.45f),
                glyphSize = 14.dp,
            )
            Spacer(Modifier.width(4.dp))
            Text(tr("Prev", "Trước"), style = MaterialTheme.typography.labelSmall, maxLines = 1, softWrap = false)
        }
        OutlinedButton(
            onClick = onNext,
            enabled = nextEnabled,
            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 0.dp),
            modifier = Modifier.heightIn(min = 48.dp).widthIn(min = 76.dp),
        ) {
            Text(tr("Next", "Tiếp"), style = MaterialTheme.typography.labelSmall, maxLines = 1, softWrap = false)
            Spacer(Modifier.width(4.dp))
            ChatGlyph(
                ChatIcon.ChevronDown,
                color = if (nextEnabled) palette.accent else palette.subtext.copy(alpha = 0.45f),
                glyphSize = 14.dp,
            )
        }
    }
}

@Composable
private fun GitHunkActionPill(
    label: String,
    tint: Color,
    enabled: Boolean,
    contentDesc: String,
    onClick: () -> Unit,
    palette: ModexPalette,
) {
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val baseFill = tint.copy(
        alpha = when {
            !enabled -> if (palette.isDark) 0.08f else 0.06f
            palette.isDark -> 0.18f
            else -> 0.12f
        },
    )
    val fill = if (pressed && enabled) pressedContainerColor(baseFill, palette) else baseFill
    val textColor = if (enabled) tint else palette.subtext.copy(alpha = 0.45f)
    Box(
        Modifier
            .heightIn(min = 48.dp)
            .clip(CircleShape)
            .clickable(
                enabled = enabled,
                interactionSource = interaction,
                indication = null,
                role = Role.Button,
                onClick = onClick,
            )
            .padding(horizontal = 2.dp)
            .semantics { contentDescription = contentDesc },
        contentAlignment = Alignment.Center,
    ) {
        Surface(
            color = fill,
            shape = CircleShape,
            border = null,
            tonalElevation = 0.dp,
            shadowElevation = 0.dp,
        ) {
            Text(
                text = label,
                style = MaterialTheme.typography.labelSmall,
                fontWeight = FontWeight.SemiBold,
                color = textColor,
                maxLines = 1,
                softWrap = false,
                modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun GitLazyDiffView(
    rows: List<DiffRow>,
    hunkIndices: List<Int>,
    listState: LazyListState,
    filePath: String,
    diffStaged: Boolean,
    onQuoteToComposer: ((String) -> Unit)?,
    modifier: Modifier = Modifier,
    onDraftReview: ((String) -> Unit)? = null,
    onDismissAfterComment: (() -> Unit)? = null,
    hunkActionsEnabled: Boolean = true,
    onStageHunk: ((hunkIndex: Int) -> Unit)? = null,
    onDiscardHunk: ((hunkIndex: Int) -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val density = LocalDensity.current
    val textMeasurer = rememberTextMeasurer()
    val diffHScroll = rememberScrollState()
    val scope = rememberCoroutineScope()
    val resolvedLang = remember(filePath) { detectSyntaxLanguage(filePath) }
    val hunkIndexByRow = remember(rows) { computeHunkIndexByRow(rows) }
    val lineNumWidth = remember(rows) {
        maxOf(3, (rows.maxOfOrNull { it.lineNumber ?: 0 } ?: 0).toString().length)
    }
    var pendingDiscardHunk by remember(rows, filePath, diffStaged) { mutableStateOf<Int?>(null) }

    pendingDiscardHunk?.let { targetHunkIdx ->
        ModexAlertDialog(
            onDismissRequest = { pendingDiscardHunk = null },
            title = {
                Text(
                    tr(
                        "Discard hunk #${targetHunkIdx + 1}?",
                        "Hủy đoạn diff #${targetHunkIdx + 1}?",
                    ),
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        filePath.ifBlank { tr("File", "Tệp") },
                        style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
                        fontWeight = FontWeight.Medium,
                        color = palette.text,
                    )
                    Text(
                        tr(
                            "Only this hunk will be reverted in the working tree. This cannot be undone.",
                            "Chỉ đoạn diff này bị hoàn tác trong thư mục làm việc và không thể khôi phục.",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.danger,
                    )
                }
            },
            confirmButton = {
                FilledTonalButton(
                    onClick = {
                        pendingDiscardHunk = null
                        onDiscardHunk?.invoke(targetHunkIdx)
                    },
                    enabled = hunkActionsEnabled,
                    border = null,
                    colors = ButtonDefaults.filledTonalButtonColors(
                        containerColor = palette.danger.copy(alpha = if (palette.isDark) 0.22f else 0.14f),
                        contentColor = palette.danger,
                    ),
                ) {
                    Text(tr("Discard hunk", "Hủy đoạn"))
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingDiscardHunk = null }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }
    val wordDiffs = remember(rows) { computeWordDiffByRowIndex(rows) }
    val addWordHighlight = syntax.diffAdd.copy(alpha = if (palette.isDark) 0.22f else 0.20f)
    val delWordHighlight = syntax.diffDel.copy(alpha = if (palette.isDark) 0.24f else 0.20f)
    val styledCache = remember(rows, filePath, syntax, palette.text, palette.subtext, addWordHighlight, delWordHighlight, wordDiffs) {
        HashMap<Int, AnnotatedString>(minOf(rows.size, 128))
    }
    fun styledRow(idx: Int): AnnotatedString = styledCache.getOrPut(idx) {
        val row = rows[idx]
        val baseStyled = buildFormattedDiffRowText(
            row = row,
            lineNumWidth = lineNumWidth,
            languageHint = filePath,
            syntax = syntax,
            baseTextColor = palette.text,
            subtextColor = palette.subtext,
            resolvedLanguage = resolvedLang,
        )
        val wordSpans = wordDiffs[idx]
        val highlightColor = when (row.kind) {
            DiffRowKind.ADD -> addWordHighlight
            DiffRowKind.DEL -> delWordHighlight
            DiffRowKind.CONTEXT, DiffRowKind.HUNK -> Color.Transparent
        }
        if (wordSpans != null && highlightColor != Color.Transparent) {
            val codeContent = diffRowSignAndContent(row).second
            applyWordDiffHighlight(
                styled = baseStyled,
                codeStartOffset = (baseStyled.length - codeContent.length).coerceAtLeast(0),
                spans = wordSpans,
                highlightColor = highlightColor,
            )
        } else {
            baseStyled
        }
    }
    var quoteRange by remember(rows, filePath) { mutableStateOf<Pair<Int, Int>?>(null) }
    var activeHunkIdx by remember(rows, filePath, hunkIndices) { mutableIntStateOf(0) }

    val rowTextStyle = MaterialTheme.typography.bodySmall.copy(
        fontFamily = FontFamily.Monospace,
        lineHeight = 18.sp,
    )
    val lineNumStyle = rowTextStyle.copy(
        fontSize = 11.sp,
        color = palette.subtext.copy(alpha = 0.65f),
    )
    val gutterWidthPx = remember(lineNumWidth, lineNumStyle, textMeasurer) {
        textMeasurer.measure(
            text = "8".repeat(lineNumWidth),
            style = lineNumStyle,
            softWrap = false,
            maxLines = 1,
        ).size.width
    }
    val gutterWidthDp = with(density) { gutterWidthPx.toDp() }
    val maxLineWidthPx = remember(
        rows,
        filePath,
        syntax,
        palette.text,
        palette.subtext,
        addWordHighlight,
        delWordHighlight,
        wordDiffs,
        rowTextStyle,
        textMeasurer,
    ) {
        var idx1 = -1
        var idx2 = -1
        var idx3 = -1
        var len1 = -1
        var len2 = -1
        var len3 = -1
        for (idx in rows.indices) {
            val l = estimateDiffLineVisualWidth(rows[idx].text) + lineNumWidth + 3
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
            val styled = styledRow(idx)
            val measured = textMeasurer.measure(
                text = styled,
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
        if (hunkIndices.isNotEmpty()) {
            GitHunkJumpBar(
                activeHunkIdx = activeHunkIdx,
                hunkCount = hunkIndices.size,
                onPrev = {
                    val target = stepDiffHunkCursor(activeHunkIdx, hunkIndices.size, -1)
                    activeHunkIdx = target
                    scope.launch { listState.animateScrollToItem(hunkIndices[target]) }
                },
                onNext = {
                    val target = stepDiffHunkCursor(activeHunkIdx, hunkIndices.size, +1)
                    activeHunkIdx = target
                    scope.launch { listState.animateScrollToItem(hunkIndices[target]) }
                },
                palette = palette,
            )
            HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
        }

        BoxWithConstraints(Modifier.weight(1f, fill = false).fillMaxWidth()) {
            val hunkButtonReserve = if (onStageHunk != null && hunkIndexByRow.isNotEmpty()) {
                if (onDiscardHunk != null && !diffStaged) 172.dp else 96.dp
            } else {
                0.dp
            }
            val contentMinWidth = maxOf(maxWidth, with(density) { maxLineWidthPx.toDp() } + 36.dp + hunkButtonReserve)
            val listMaxHeight = if (constraints.hasBoundedHeight) maxHeight else 420.dp
            Box(
                Modifier
                    .fillMaxWidth()
                    .yieldSidebarSwipe(diffHScroll)
                    .horizontalScroll(diffHScroll),
            ) {
                LazyColumn(
                    state = listState,
                    modifier = Modifier
                        .width(contentMinWidth)
                        .heightIn(max = listMaxHeight),
                    contentPadding = PaddingValues(vertical = 6.dp),
                ) {
                    itemsIndexed(
                        items = rows,
                        key = { idx, _ -> idx },
                    ) { i, row ->
                        val styled = styledRow(i)
                        val gutterPrefixLen = (lineNumWidth + 1).coerceAtMost(styled.length)
                        val codeStyled = styled.subSequence(gutterPrefixLen, styled.length)
                        val isQuoted = quoteRange?.let { i in it.first..it.second } == true
                        val baseBg = when (row.kind) {
                            DiffRowKind.ADD -> palette.diffAddBg
                            DiffRowKind.DEL -> palette.diffDelBg
                            DiffRowKind.HUNK -> palette.surface.copy(alpha = 0.55f)
                            DiffRowKind.CONTEXT -> palette.mantle
                        }
                        val bg = if (isQuoted) {
                            lerp(baseBg, palette.accent, if (palette.isDark) 0.24f else 0.18f)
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
                        val lineNo = row.lineNumber
                        val gutterText = lineNo?.toString()?.padStart(lineNumWidth, ' ') ?: " ".repeat(lineNumWidth)
                        val canCommentLine = onDraftReview != null &&
                            row.kind != DiffRowKind.HUNK &&
                            lineNo != null &&
                            lineNo > 0
                        val gutterInteraction = remember(i) { MutableInteractionSource() }
                        val gutterPressed by gutterInteraction.collectModexPressedAsState(canCommentLine)
                        val gutterBg = if (gutterPressed && canCommentLine) {
                            pressedContainerColor(bg, palette)
                        } else {
                            Color.Transparent
                        }
                        val gutterDesc = if (lineNo != null) {
                            tr("Comment on line $lineNo", "Bình luận dòng $lineNo")
                        } else {
                            ""
                        }
                        val rowDesc = if (isQuoted) {
                            tr("Diff line ${i + 1} selected for quote", "Đã chọn dòng diff ${i + 1} để trích dẫn")
                        } else {
                            tr("Tap to quote diff line ${i + 1}", "Chạm để trích dẫn dòng diff ${i + 1}")
                        }
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .background(bg)
                                .drawBehind {
                                    if (accentStripe != Color.Transparent) {
                                        drawRect(accentStripe, size = Size(stripeWidthPx, size.height))
                                    }
                                },
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                text = gutterText,
                                style = lineNumStyle,
                                softWrap = false,
                                maxLines = 1,
                                modifier = Modifier
                                    .background(gutterBg)
                                    .let { base ->
                                        if (canCommentLine) {
                                            base
                                                .clickable(
                                                    interactionSource = gutterInteraction,
                                                    indication = null,
                                                    role = Role.Button,
                                                ) {
                                                    val commentPrompt = buildDiffLineCommentDraft(
                                                        path = filePath,
                                                        lineNumber = lineNo,
                                                        kind = row.kind,
                                                        lineText = row.text,
                                                    )
                                                    onDraftReview?.invoke(commentPrompt)
                                                    onDismissAfterComment?.invoke()
                                                }
                                                .semantics { contentDescription = gutterDesc }
                                        } else base
                                    }
                                    .padding(start = 11.dp, end = 6.dp, top = 1.dp, bottom = 1.dp)
                                    .widthIn(min = gutterWidthDp),
                            )
                            val hunkIdx = if (row.kind == DiffRowKind.HUNK) hunkIndexByRow[i] else null
                            if (hunkIdx != null && onStageHunk != null) {
                                GitHunkActionPill(
                                    label = if (diffStaged) tr("Unstage", "Bỏ stage") else tr("Stage", "Stage"),
                                    tint = palette.accent,
                                    enabled = hunkActionsEnabled,
                                    contentDesc = if (diffStaged) {
                                        tr("Unstage hunk ${hunkIdx + 1}", "Bỏ stage đoạn ${hunkIdx + 1}")
                                    } else {
                                        tr("Stage hunk ${hunkIdx + 1}", "Stage đoạn ${hunkIdx + 1}")
                                    },
                                    onClick = { onStageHunk(hunkIdx) },
                                    palette = palette,
                                )
                                if (!diffStaged && onDiscardHunk != null) {
                                    GitHunkActionPill(
                                        label = tr("Discard", "Hủy"),
                                        tint = palette.danger,
                                        enabled = hunkActionsEnabled,
                                        contentDesc = tr("Discard hunk ${hunkIdx + 1}", "Hủy đoạn ${hunkIdx + 1}"),
                                        onClick = { pendingDiscardHunk = hunkIdx },
                                        palette = palette,
                                    )
                                }
                                Spacer(Modifier.width(6.dp))
                            }
                            Text(
                                text = codeStyled,
                                style = rowTextStyle,
                                softWrap = false,
                                maxLines = 1,
                                modifier = Modifier
                                    .weight(1f)
                                    .let { base ->
                                        if (onQuoteToComposer != null) {
                                            base
                                                .clickable(role = Role.Button) {
                                                    quoteRange = toggleQuoteSelection(quoteRange, i)
                                                }
                                                .semantics { contentDescription = rowDesc }
                                        } else base
                                    }
                                    .padding(start = 2.dp, end = 12.dp, top = 1.dp, bottom = 1.dp),
                            )
                        }
                    }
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
                    .background(modexFloatingGlassOverlayColor(palette.mantle, palette))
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
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun GitFileDiffSheet(
    targetPath: String,
    targetStaged: Boolean,
    diff: WorkspaceGitDiff?,
    loading: Boolean,
    error: String,
    actionError: String = "",
    connected: Boolean,
    sessionBusy: Boolean,
    hasPendingDecision: Boolean,
    mutating: Boolean,
    status: WorkspaceGitStatus?,
    onStageFiles: (List<String>, Boolean, Boolean) -> Unit,
    onDiscardFile: (String, Boolean) -> Unit,
    onStageHunk: ((path: String, hunkIndex: Int, unstage: Boolean) -> Unit)? = null,
    onDiscardHunk: ((path: String, hunkIndex: Int) -> Unit)? = null,
    onQuoteToComposer: ((String) -> Unit)? = null,
    onDraftReview: ((String) -> Unit)? = LocalGitDraftReviewHandler.current,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val context = LocalContext.current
    val resolvedPath = diff?.path?.ifBlank { targetPath } ?: targetPath
    val resolvedStaged = diff?.staged ?: targetStaged
    val fileName = resolvedPath.substringAfterLast('/').ifBlank { tr("File diff", "Diff tệp") }
    val parentDir = resolvedPath.substringBeforeLast('/', "")
    val canWrite = canMutateGit(
        connected = connected,
        supported = true,
        switching = false,
        sessionBusy = sessionBusy,
        hasPendingDecision = hasPendingDecision,
        mutating = mutating,
        status = status,
    )

    var copied by remember(diff?.path, diff?.staged) { mutableStateOf(false) }
    var confirmDiscard by remember { mutableStateOf(false) }

    LaunchedEffect(copied) {
        if (copied) {
            delay(1500)
            copied = false
        }
    }

    if (confirmDiscard && diff != null && !diff.staged) {
        ModexAlertDialog(
            onDismissRequest = { confirmDiscard = false },
            title = {
                Text(
                    if (diff.untracked) tr("Delete untracked file?", "Xóa tệp mới chưa theo dõi?")
                    else tr("Discard file changes?", "Hủy thay đổi tệp này?"),
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        diff.path,
                        style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
                        fontWeight = FontWeight.Medium,
                        color = palette.text,
                    )
                    Text(
                        if (diff.untracked) tr(
                            "This untracked file will be permanently deleted from disk.",
                            "Tệp mới này sẽ bị xóa vĩnh viễn khỏi ổ đĩa.",
                        ) else tr(
                            "Local edits in the working tree will be reset to HEAD/index and cannot be undone.",
                            "Mọi chỉnh sửa chưa stage trong tệp sẽ bị hoàn tác và không khôi phục được.",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.danger,
                    )
                }
            },
            confirmButton = {
                FilledTonalButton(
                    onClick = {
                        confirmDiscard = false
                        onDiscardFile(diff.path, diff.untracked)
                    },
                    enabled = canWrite,
                    colors = ButtonDefaults.filledTonalButtonColors(
                        containerColor = palette.danger.copy(alpha = if (palette.isDark) 0.22f else 0.14f),
                        contentColor = palette.danger,
                    ),
                ) {
                    Text(if (diff.untracked) tr("Delete file", "Xóa tệp") else tr("Discard", "Hủy thay đổi"))
                }
            },
            dismissButton = {
                TextButton(onClick = { confirmDiscard = false }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }

    val diffText = diff?.diff.orEmpty()
    val rows: List<DiffRow> = remember(diffText) {
        parseUnifiedDiffRows(diffText).third
    }
    val hunkIndices = remember(rows) { findDiffHunkIndices(rows) }
    val diffListState = rememberLazyListState()

    ModexBottomSheet(
        title = fileName,
        onDismiss = onDismiss,
    ) {
        if (parentDir.isNotBlank()) {
            Text(
                parentDir,
                style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                color = palette.subtext,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }

        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            val stateLabel: String
            val stateColor = when {
                diff?.untracked == true -> {
                    stateLabel = tr("Untracked", "Tệp mới")
                    palette.accent
                }
                resolvedStaged -> {
                    stateLabel = tr("Staged", "Đã stage")
                    palette.success
                }
                else -> {
                    stateLabel = tr("Unstaged", "Chưa stage")
                    palette.warning
                }
            }
            GitStatusPill(stateLabel, stateColor, palette, Modifier.align(Alignment.CenterVertically))
            if (diff != null) {
                if (diff.binary) {
                    GitStatusPill("BIN", palette.subtext, palette, Modifier.align(Alignment.CenterVertically))
                } else {
                    if (diff.added > 0) {
                        GitStatusPill("+${diff.added}", palette.success, palette, Modifier.align(Alignment.CenterVertically))
                    }
                    if (diff.removed > 0) {
                        GitStatusPill("-${diff.removed}", palette.danger, palette, Modifier.align(Alignment.CenterVertically))
                    }
                }
            }
        }

        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            val copyEnabled = diff?.diff?.isNotBlank() == true
            OutlinedButton(
                onClick = {
                    val content = diff?.diff.orEmpty()
                    if (content.isNotBlank() && copyToClipboard(context, "Git diff", content)) {
                        copied = true
                    }
                },
                enabled = copyEnabled,
                modifier = Modifier.heightIn(min = 48.dp).widthIn(min = 112.dp),
            ) {
                ChatGlyph(
                    if (copied) ChatIcon.Check else ChatIcon.Copy,
                    color = if (copyEnabled) palette.accent else palette.subtext.copy(alpha = 0.45f),
                    glyphSize = 15.dp,
                )
                Spacer(Modifier.width(6.dp))
                Text(
                    if (copied) tr("Copied", "Đã chép") else tr("Copy diff", "Chép diff"),
                    maxLines = 1,
                    softWrap = false,
                )
            }
            Button(
                onClick = { diff?.let { onStageFiles(listOf(it.path), false, it.staged) } },
                enabled = canWrite && diff != null,
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text(
                    if (resolvedStaged) tr("Unstage", "Bỏ stage") else tr("Stage", "Stage"),
                    maxLines = 1,
                    softWrap = false,
                )
            }
            if (diff != null && !diff.staged) {
                OutlinedButton(
                    onClick = { confirmDiscard = true },
                    enabled = canWrite,
                    modifier = Modifier.heightIn(min = 48.dp),
                    border = if (LocalModexUiStyle.current == ModexUiStyle.BASIC) {
                        BorderStroke(
                            0.5.dp,
                            if (canWrite) palette.danger.copy(alpha = 0.6f) else softHairline(palette).copy(alpha = 0.45f),
                        )
                    } else null,
                ) {
                    Text(
                        tr("Discard", "Hủy sửa"),
                        color = if (canWrite) palette.danger else palette.subtext.copy(alpha = 0.45f),
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }
            if (onDraftReview != null && diff != null && !diff.binary) {
                OutlinedButton(
                    onClick = {
                        val reviewPrompt = buildDraftDiffReviewPrompt(
                            path = diff.path,
                            staged = resolvedStaged,
                            untracked = diff.untracked,
                            diffText = diff.diff,
                        )
                        onDraftReview(reviewPrompt)
                        onDismiss()
                    },
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    ChatGlyph(ChatIcon.Inspect, color = palette.accent, glyphSize = 15.dp)
                    Spacer(Modifier.width(6.dp))
                    Text(
                        tr("Ask agent to review diff", "Nhờ agent review diff"),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }

        Column(
            Modifier.weight(1f, fill = false).fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (actionError.isNotBlank()) {
                SheetErrorBox(actionError)
            }
            when {
                loading && diff == null -> {
                    val pulse = rememberSkeletonPulse("gitDiffSkeleton")
                    val loadingDesc = tr("Loading unified diff", "Đang tải diff")
                    val diffShape = RoundedCornerShape(10.dp)
                    Surface(
                        color = modexGlassSurfaceColor(palette.mantle, palette),
                        shape = diffShape,
                        border = modexGlassBorder(palette),
                        modifier = Modifier
                            .fillMaxWidth()
                            .semantics { contentDescription = loadingDesc },
                    ) {
                        Column(
                            Modifier
                                .fillMaxWidth()
                                .modexGlassSheen(diffShape, palette)
                                .padding(12.dp)
                                .graphicsLayer { alpha = pulse.value },
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            SkeletonLine(0.46f, height = 11.dp)
                            SkeletonLine(0.88f, height = 11.dp)
                            SkeletonLine(0.74f, height = 11.dp)
                            SkeletonLine(0.92f, height = 11.dp)
                            SkeletonLine(0.62f, height = 11.dp)
                            SkeletonLine(0.80f, height = 11.dp)
                            SkeletonLine(0.54f, height = 11.dp)
                        }
                    }
                }
                error.isNotBlank() -> Column(
                    Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
                ) {
                    SheetErrorBox(error)
                }
                diff == null -> SheetGroupCard {
                    Text(
                        tr("Diff unavailable.", "Không có dữ liệu diff."),
                        Modifier.padding(14.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
                diff.binary -> SheetGroupCard {
                    Text(
                        tr(
                            "Binary file modified (+${diff.added} / -${diff.removed}). Text diff preview is not available.",
                            "Đây là tệp nhị phân (+${diff.added} / -${diff.removed}), không thể hiển thị diff dạng văn bản.",
                        ),
                        Modifier.padding(14.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
                rows.isEmpty() -> SheetGroupCard {
                    Text(
                        tr("No textual changes to display for this entry.", "Không có nội dung diff văn bản cho tệp này."),
                        Modifier.padding(14.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
                else -> {
                    val diffHint = when {
                        onQuoteToComposer != null && onDraftReview != null -> tr(
                            "Tap a line number to comment, or tap lines to quote.",
                            "Chạm số dòng để bình luận, hoặc chạm dòng để trích dẫn.",
                        )
                        onQuoteToComposer != null -> tr(
                            "Tap a diff line (or two lines for a range) to ask about it.",
                            "Chạm vào dòng diff (hoặc hai dòng để chọn khoảng) để hỏi về đoạn đó.",
                        )
                        onDraftReview != null -> tr(
                            "Tap a line number to comment on that line.",
                            "Chạm số dòng để bình luận về dòng đó.",
                        )
                        else -> ""
                    }
                    if (diffHint.isNotEmpty()) {
                        Text(
                            diffHint,
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                            modifier = Modifier.padding(horizontal = 4.dp),
                        )
                    }
                    val stageHunkCb = onStageHunk?.takeIf { !diff.binary && !diff.untracked && !diff.truncated }
                    val discardHunkCb = onDiscardHunk?.takeIf { stageHunkCb != null && !diff.staged }
                    val diffShape = RoundedCornerShape(10.dp)
                    Surface(
                        color = modexGlassSurfaceColor(palette.mantle, palette),
                        shape = diffShape,
                        border = modexGlassBorder(palette),
                        modifier = Modifier.weight(1f, fill = false).fillMaxWidth(),
                    ) {
                        Box(Modifier.fillMaxWidth()) {
                            GitLazyDiffView(
                                rows = rows,
                                hunkIndices = hunkIndices,
                                listState = diffListState,
                                filePath = diff.path,
                                diffStaged = resolvedStaged,
                                onQuoteToComposer = onQuoteToComposer,
                                modifier = Modifier
                                    .modexGlassSheen(diffShape, palette)
                                    .graphicsLayer { alpha = if (loading) 0.55f else 1f },
                                onDraftReview = if (diff.binary) null else onDraftReview,
                                onDismissAfterComment = onDismiss,
                                hunkActionsEnabled = canWrite && !loading,
                                onStageHunk = stageHunkCb?.let { cb -> { hunkIdx -> cb(diff.path, hunkIdx, diff.staged) } },
                                onDiscardHunk = discardHunkCb?.let { cb -> { hunkIdx -> cb(diff.path, hunkIdx) } },
                            )
                            if (loading || mutating) {
                                LinearProgressIndicator(
                                    Modifier
                                        .fillMaxWidth()
                                        .height(2.dp)
                                        .align(Alignment.TopCenter),
                                    color = palette.accent,
                                    trackColor = Color.Transparent,
                                )
                            }
                        }
                    }
                    if (diff.truncated) {
                        Text(
                            tr(
                                "Diff output truncated on host for responsiveness.",
                                "Diff quá dài nên host đã cắt bớt phần cuối để giữ mượt.",
                            ),
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                            modifier = Modifier.padding(horizontal = 4.dp),
                        )
                    }
                }
            }
        }
    }
}
