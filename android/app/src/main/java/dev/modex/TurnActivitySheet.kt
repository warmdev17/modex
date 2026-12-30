package dev.modex

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext

internal enum class TurnCodeHighlight { NONE, COMMAND_OUTPUT, FILE_DIFF }

internal data class TurnFullscreenContent(
    val title: String,
    val langLabel: String,
    val copyText: String,
    val isCode: Boolean,
    val highlightKind: TurnCodeHighlight = TurnCodeHighlight.NONE,
    val commandPrefix: String = "",
    val bodyText: String,
)

internal fun resolveAutoExpandStepKey(
    bundle: TurnActivityBundle,
    initialStepKey: String?,
    autoExpandSteps: Boolean,
): String? {
    if (!autoExpandSteps) return null
    val focused = initialStepKey?.takeIf(String::isNotBlank)?.let { key ->
        bundle.steps.firstOrNull { it.key == key }?.key
    }
    return when {
        focused != null -> focused
        bundle.steps.size == 1 -> bundle.steps.single().key
        bundle.running -> bundle.steps.lastOrNull { it.running }?.key
        else -> null
    }
}

internal fun resolveTurnSheetWorkEntry(
    bundle: TurnActivityBundle,
    allEntries: List<ChatEntry>,
    liveWork: ChatEntry?,
    activeTurnId: String,
): ChatEntry? {
    val prompt = bundle.promptEntry
    val bundleTurnId = prompt?.turnId?.takeIf(String::isNotBlank)
        ?: bundle.steps.firstOrNull { it.entry.turnId.isNotBlank() }?.entry?.turnId.orEmpty()
    val isActiveTurn = liveWork != null && (
        (activeTurnId.isNotBlank() && bundleTurnId == activeTurnId) ||
            prompt?.status == "inProgress" ||
            bundle.running
    )
    if (isActiveTurn) return liveWork
    if (prompt == null || prompt.status.isBlank()) return null
    val originPrompt = if (bundleTurnId.isNotBlank()) {
        allEntries.firstOrNull { it.role == "You" && it.turnId == bundleTurnId }
    } else {
        null
    }
    if (originPrompt == null || originPrompt.id == prompt.id) return prompt
    val originStart = originPrompt.startedAtMs
        ?.takeIf { prompt.startedAtMs == null || it < prompt.startedAtMs }
        ?: prompt.startedAtMs
    val originDuration = maxOf(prompt.durationMs ?: 0L, originPrompt.durationMs ?: 0L)
        .takeIf { it > 0L }
        ?: prompt.durationMs
    return prompt.copy(startedAtMs = originStart, durationMs = originDuration)
}

@Composable
internal fun TurnActivitySheet(
    bundle: TurnActivityBundle,
    workEntry: ChatEntry? = bundle.promptEntry,
    initialStepKey: String? = null,
    autoExpandSteps: Boolean = false,
    loading: Boolean = false,
    loadError: String = "",
    onRetryLoad: (() -> Unit)? = null,
    browserPreview: TurnBrowserPreviewState? = null,
    onOpenComputerView: (() -> Unit)? = null,
    onOpenFile: ((String) -> Unit)? = null,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val expandedMap = remember(bundle.turnKey) { mutableStateMapOf<String, Boolean>() }
    val userToggled = remember(bundle.turnKey) { mutableSetOf<String>() }
    val listState = rememberLazyListState()
    var scrolledToInitial by remember(bundle.turnKey, initialStepKey) { mutableStateOf(false) }
    var fullscreenTarget by remember(bundle.turnKey) { mutableStateOf<TurnFullscreenContent?>(null) }

    LaunchedEffect(bundle.turnKey, initialStepKey, bundle.steps.size, bundle.running, autoExpandSteps) {
        val focusedIdx = initialStepKey?.takeIf(String::isNotBlank)?.let { key ->
            bundle.steps.indexOfFirst { it.key == key }
        }?.takeIf { it >= 0 }
        if (focusedIdx != null && !scrolledToInitial) {
            scrolledToInitial = true
            listState.scrollToItem(focusedIdx)
        }
        val autoKey = resolveAutoExpandStepKey(bundle, initialStepKey, autoExpandSteps)
        if (autoKey != null && autoKey !in userToggled && autoKey !in expandedMap) {
            expandedMap[autoKey] = true
        }
    }

    ModexBottomSheet(
        title = tr("Turn activity", "Hoạt động lượt chạy"),
        onDismiss = onDismiss,
    ) {
        workEntry?.takeIf { it.status.isNotBlank() }?.let { prompt ->
            Box(Modifier.fillMaxWidth().padding(horizontal = 2.dp)) {
                WorkTimer(prompt)
            }
        }
        browserPreview?.takeIf { it.steps.isNotEmpty() }?.let { bp ->
            TurnActivityBrowserFilmstrip(
                preview = bp,
                onOpenComputerView = onOpenComputerView,
            )
        }

        val screenHeightDp = rememberContainerDpSize().height
        val maxListHeight = (screenHeightDp - 148.dp).coerceAtLeast(220.dp)
        Box(
            Modifier
                .fillMaxWidth()
                .animateContentSize(
                    animationSpec = spring(
                        dampingRatio = Spring.DampingRatioNoBouncy,
                        stiffness = Spring.StiffnessMediumLow,
                    ),
                ),
        ) {
            if (bundle.steps.isEmpty() && loading) {
                val pulse = rememberSkeletonPulse("turnActivityLoading")
                val countsSubtitle = remember(bundle) { formatTurnActivitySummaryCounts(bundle) }
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 180.dp, max = maxListHeight)
                        .padding(vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Text(
                        countsSubtitle,
                        style = MaterialTheme.typography.labelMedium,
                        color = palette.subtext,
                        modifier = Modifier.padding(horizontal = 4.dp),
                    )
                    repeat(3) {
                        SkeletonBox(
                            modifier = Modifier.fillMaxWidth().graphicsLayer { alpha = pulse.value },
                            height = 48.dp,
                            shape = RoundedCornerShape(12.dp),
                        )
                    }
                }
            } else if (bundle.steps.isEmpty() && loadError.isNotBlank()) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 140.dp)
                        .padding(horizontal = 8.dp, vertical = 16.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    Text(
                        loadError,
                        style = MaterialTheme.typography.bodyMedium,
                        color = palette.danger,
                    )
                    if (onRetryLoad != null) {
                        OutlinedButton(onClick = onRetryLoad) {
                            Text(tr("Retry", "Thử lại"))
                        }
                    }
                }
            } else {
                LazyColumn(
                    state = listState,
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = maxListHeight)
                        .modexScrollEdgeFeather(topFade = 14.dp, bottomFade = 14.dp),
                    contentPadding = PaddingValues(top = 4.dp, bottom = 10.dp),
                ) {
                    itemsIndexed(bundle.steps, key = { _, step -> step.key }) { idx, step ->
                        val expanded = expandedMap[step.key] == true
                        TurnActivityTimelineRow(
                            step = step,
                            isFirst = idx == 0,
                            isLast = idx == bundle.steps.lastIndex,
                            expanded = expanded,
                            onOpenFile = onOpenFile,
                            onToggle = {
                                userToggled.add(step.key)
                                expandedMap[step.key] = !expanded
                            },
                            onExpandFullscreen = { fullscreenTarget = it },
                        )
                    }
                }
            }
        }
    }

    fullscreenTarget?.let { target ->
        TurnActivityFullscreenDialog(target = target, onDismiss = { fullscreenTarget = null })
    }
}

@Composable
private fun TurnActivityTimelineRow(
    step: TurnActivityStep,
    isFirst: Boolean,
    isLast: Boolean,
    expanded: Boolean,
    onOpenFile: ((String) -> Unit)?,
    onToggle: () -> Unit,
    onExpandFullscreen: (TurnFullscreenContent) -> Unit,
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState()
    val railColor = softHairline(palette)
    val nodeColor = when {
        step.failed -> palette.danger
        step.running -> palette.accent
        step.kind == TurnStepKind.THOUGHT -> palette.overlay
        else -> palette.subtext
    }

    Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min)) {
        Box(
            Modifier.width(24.dp).fillMaxHeight(),
            contentAlignment = Alignment.TopCenter,
        ) {
            Canvas(Modifier.fillMaxSize()) {
                val centerX = size.width / 2f
                val nodeY = 24.dp.toPx()
                val strokePx = 1.dp.toPx()
                val gapHalf = if (step.kind == TurnStepKind.THOUGHT) 6.dp.toPx() else 12.dp.toPx()
                if (!isFirst) {
                    drawLine(
                        color = railColor,
                        start = Offset(centerX, 0f),
                        end = Offset(centerX, (nodeY - gapHalf).coerceAtLeast(0f)),
                        strokeWidth = strokePx,
                    )
                }
                if (!isLast) {
                    drawLine(
                        color = railColor,
                        start = Offset(centerX, (nodeY + gapHalf).coerceAtMost(size.height)),
                        end = Offset(centerX, size.height),
                        strokeWidth = strokePx,
                    )
                }
                if (step.kind == TurnStepKind.THOUGHT) {
                    drawCircle(
                        color = nodeColor,
                        radius = 3.5.dp.toPx(),
                        center = Offset(centerX, nodeY),
                    )
                }
            }
            if (step.kind != TurnStepKind.THOUGHT) {
                Box(Modifier.padding(top = 16.dp)) {
                    ChatGlyph(
                        icon = when (step.kind) {
                            TurnStepKind.COMMAND -> ChatIcon.Terminal
                            TurnStepKind.FILE_CHANGE -> ChatIcon.Edit
                            TurnStepKind.WEB -> ChatIcon.Computer
                            TurnStepKind.THOUGHT -> ChatIcon.Activity
                        },
                        color = nodeColor,
                        glyphSize = 16.dp,
                    )
                }
            }
        }

        Column(
            Modifier.weight(1f).padding(start = 6.dp, bottom = if (isLast) 4.dp else 10.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            val pressBg = if (pressed) palette.surface.copy(alpha = 0.65f) else Color.Transparent
            Row(
                Modifier.fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .clip(RoundedCornerShape(10.dp))
                    .background(pressBg)
                    .clickable(
                        interactionSource = interaction,
                        indication = null,
                        role = Role.Button,
                        onClick = onToggle,
                    )
                    .padding(horizontal = 6.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    if (step.kind == TurnStepKind.THOUGHT) {
                        Text(
                            step.title.ifBlank { step.body },
                            style = MaterialTheme.typography.bodyMedium,
                            color = if (step.running) palette.text else palette.subtext,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    } else {
                        Text(
                            step.title,
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = if (step.failed) palette.danger else palette.text,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (step.subtitle.isNotBlank()) {
                            Text(
                                step.subtitle,
                                style = MaterialTheme.typography.bodySmall,
                                fontFamily = FontFamily.Monospace,
                                color = palette.subtext,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
                StepTrailingMeta(step = step)
                ChatGlyph(
                    if (expanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight,
                    color = palette.subtext,
                    glyphSize = 16.dp,
                )
            }

            AnimatedVisibility(
                visible = expanded,
                enter = expandVertically(tween(180)) + fadeIn(tween(140)),
                exit = shrinkVertically(tween(150)) + fadeOut(tween(110)),
            ) {
                when (step.kind) {
                    TurnStepKind.THOUGHT -> {
                        val thoughtLabel = tr("Thought", "Suy nghĩ")
                        val inlineLimit = 4000
                        val truncated = step.body.length > inlineLimit
                        val displayThought = if (truncated) step.body.take(inlineLimit).trimEnd() + "…" else step.body
                        val openFullThought = {
                            onExpandFullscreen(
                                TurnFullscreenContent(
                                    title = step.title.ifBlank { thoughtLabel },
                                    langLabel = thoughtLabel,
                                    copyText = step.body,
                                    isCode = false,
                                    highlightKind = TurnCodeHighlight.NONE,
                                    bodyText = step.body,
                                ),
                            )
                        }
                        val thoughtShape = RoundedCornerShape(14.dp)
                        Surface(
                            color = modexGlassSurfaceColor(palette.mantle, palette, strong = false),
                            shape = thoughtShape,
                            border = modexGlassBorder(palette),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Column(
                                Modifier
                                    .fillMaxWidth()
                                    .modexGlassSheen(thoughtShape, palette, strong = false),
                            ) {
                                Row(
                                    Modifier.fillMaxWidth().padding(start = 12.dp, end = 2.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(2.dp),
                                ) {
                                    Text(
                                        thoughtLabel,
                                        style = MaterialTheme.typography.labelSmall,
                                        color = palette.subtext,
                                        modifier = Modifier.weight(1f),
                                    )
                                    CopyChipButton(text = step.body, label = thoughtLabel)
                                    IconButton(onClick = openFullThought) {
                                        ChatGlyph(
                                            ChatIcon.Expand,
                                            description = tr("Expand fullscreen", "Mở toàn màn hình"),
                                            color = palette.subtext,
                                            glyphSize = 15.dp,
                                        )
                                    }
                                }
                                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                                SelectionContainer {
                                    Text(
                                        displayThought,
                                        style = MaterialTheme.typography.bodyMedium,
                                        color = palette.text,
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .padding(14.dp),
                                    )
                                }
                                if (truncated) {
                                    HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                                    Box(
                                        Modifier.fillMaxWidth().padding(horizontal = 8.dp, vertical = 2.dp),
                                        contentAlignment = Alignment.CenterStart,
                                    ) {
                                        TextButton(onClick = openFullThought) {
                                            Text(tr("Open full text", "Mở toàn bộ"), color = palette.accent)
                                        }
                                    }
                                }
                            }
                        }
                    }
                    TurnStepKind.COMMAND -> {
                        val cmdPrefix = if (step.commandText.isNotBlank()) "$ ${step.commandText}" else ""
                        val fullCopy = listOf(cmdPrefix, step.body).filter { it.isNotBlank() }.joinToString("\n\n")
                        val emptyOut = if (step.running) tr("Waiting for output…", "Đang chờ đầu ra…") else tr("No output", "Không có đầu ra")
                        TurnCodeBox(
                            langLabel = "sh",
                            copyText = fullCopy,
                            exitCode = step.entry.exitCode,
                            onExpand = {
                                onExpandFullscreen(
                                    TurnFullscreenContent(
                                        title = step.title,
                                        langLabel = "sh",
                                        copyText = fullCopy,
                                        isCode = true,
                                        highlightKind = if (step.running || step.body.isEmpty()) TurnCodeHighlight.NONE else TurnCodeHighlight.COMMAND_OUTPUT,
                                        commandPrefix = cmdPrefix,
                                        bodyText = step.body.ifEmpty { emptyOut },
                                    ),
                                )
                            },
                        ) {
                            if (step.entry.cwd.isNotBlank()) {
                                Text(step.entry.cwd, color = palette.subtext, style = MaterialTheme.typography.labelSmall)
                            }
                            if (step.entry.activity.isNotBlank()) {
                                Text(step.entry.activity, color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                            }
                            if (cmdPrefix.isNotBlank()) {
                                StyledCommandLineText(cmdPrefix)
                            }
                            StyledTurnCodeText(
                                text = step.body.ifEmpty { emptyOut },
                                highlightKind = if (step.running || step.body.isEmpty()) TurnCodeHighlight.NONE else TurnCodeHighlight.COMMAND_OUTPUT,
                            )
                        }
                    }
                    TurnStepKind.FILE_CHANGE -> {
                        val emptyDiff = if (step.running) tr("Waiting for diff…", "Đang chờ diff…") else tr("No diff reported", "Không có diff")
                        val diffBody = step.body.ifEmpty { emptyDiff }
                        val hlKind = if (step.body.isNotEmpty()) TurnCodeHighlight.FILE_DIFF else TurnCodeHighlight.NONE
                        TurnCodeBox(
                            langLabel = "diff",
                            copyText = step.body.ifEmpty { step.subtitle },
                            onExpand = {
                                onExpandFullscreen(
                                    TurnFullscreenContent(
                                        title = step.title,
                                        langLabel = "diff",
                                        copyText = step.body.ifEmpty { step.subtitle },
                                        isCode = true,
                                        highlightKind = hlKind,
                                        bodyText = diffBody,
                                    ),
                                )
                            },
                        ) {
                            if (step.subtitle.isNotBlank()) {
                                val paths = remember(step.entry.command) {
                                    step.entry.command.lines().map { it.trim() }.filter { it.isNotBlank() }
                                }
                                if (onOpenFile != null && paths.isNotEmpty()) {
                                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        paths.take(8).forEach { path ->
                                            Text(
                                                path,
                                                color = palette.accent,
                                                style = MaterialTheme.typography.labelSmall,
                                                fontFamily = FontFamily.Monospace,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                                modifier = Modifier
                                                    .clip(RoundedCornerShape(6.dp))
                                                    .clickable(role = Role.Button) { onOpenFile(path) }
                                                    .padding(vertical = 2.dp),
                                            )
                                        }
                                    }
                                } else {
                                    Text(step.subtitle, color = palette.subtext, style = MaterialTheme.typography.labelSmall)
                                }
                            }
                            StyledTurnCodeText(text = diffBody, highlightKind = hlKind)
                        }
                    }
                    TurnStepKind.WEB -> {
                        val webText = listOf(step.title, step.body).filter { it.isNotBlank() }.joinToString("\n\n")
                        val webTitle = tr("Web activity", "Hoạt động web")
                        TurnCodeBox(
                            langLabel = "web",
                            copyText = webText,
                            onExpand = if (webText.isNotBlank()) ({
                                onExpandFullscreen(
                                    TurnFullscreenContent(
                                        title = webTitle,
                                        langLabel = "web",
                                        copyText = webText,
                                        isCode = false,
                                        highlightKind = TurnCodeHighlight.NONE,
                                        bodyText = webText,
                                    ),
                                )
                            }) else null,
                        ) {
                            Text(webText, color = palette.text, style = MaterialTheme.typography.bodySmall)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun StepTrailingMeta(step: TurnActivityStep) {
    val palette = LocalModexPalette.current
    var now by remember(step.key, step.startedAtMs) { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(step.key, step.running, step.startedAtMs) {
        while (step.running && step.startedAtMs != null) {
            now = System.currentTimeMillis()
            delay(1000)
        }
    }
    val duration = if (step.running) {
        step.startedAtMs?.let { (now - it).coerceAtLeast(0L) }
    } else {
        step.durationMs
    }
    when {
        step.failed && step.entry.exitCode != null && step.entry.exitCode != 0 -> Text(
            tr("exit ${step.entry.exitCode}", "mã ${step.entry.exitCode}"),
            color = palette.danger,
            style = MaterialTheme.typography.labelSmall,
        )
        step.running && duration != null && duration >= 1000L -> Text(
            formatWorkDuration(duration),
            color = palette.accent,
            style = MaterialTheme.typography.labelSmall,
        )
        step.running -> Text(
            tr("Running", "Đang chạy"),
            color = palette.accent,
            style = MaterialTheme.typography.labelSmall,
        )
        duration != null -> Text(
            formatWorkDuration(duration),
            color = palette.subtext,
            style = MaterialTheme.typography.labelSmall,
        )
    }
}

@Composable
internal fun TurnCodeBox(
    langLabel: String,
    copyText: String,
    modifier: Modifier = Modifier,
    exitCode: Int? = null,
    onExpand: (() -> Unit)? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    val vScroll = rememberScrollState()
    val codeBoxShape = RoundedCornerShape(14.dp)
    Surface(
        color = modexGlassSurfaceColor(palette.crust, palette, strong = true),
        shape = codeBoxShape,
        border = modexGlassBorder(palette),
        modifier = modifier.fillMaxWidth(),
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(codeBoxShape, palette, strong = true),
        ) {
            Row(
                Modifier.fillMaxWidth().padding(start = 12.dp, end = 2.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Text(
                    langLabel,
                    style = MaterialTheme.typography.labelSmall,
                    fontFamily = FontFamily.Monospace,
                    color = palette.subtext,
                )
                if (exitCode != null && exitCode != 0) {
                    Text(
                        tr("exit $exitCode", "mã $exitCode"),
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.danger,
                    )
                }
                Spacer(Modifier.weight(1f))
                if (copyText.isNotBlank()) {
                    CopyChipButton(text = copyText, label = langLabel)
                }
                if (onExpand != null) {
                    IconButton(onClick = onExpand) {
                        ChatGlyph(
                            ChatIcon.Expand,
                            description = tr("Expand fullscreen", "Mở toàn màn hình"),
                            color = palette.subtext,
                            glyphSize = 15.dp,
                        )
                    }
                }
            }
            HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
            SelectionContainer {
                Column(
                    Modifier.fillMaxWidth()
                        .heightIn(max = 420.dp)
                        .verticalScroll(vScroll)
                        .padding(12.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                    content = content,
                )
            }
        }
    }
}

@Composable
private fun StyledCommandLineText(text: String) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    var styled by remember(text, palette, syntax) { mutableStateOf(AnnotatedString(text)) }
    LaunchedEffect(text, palette, syntax) {
        styled = withContext(Dispatchers.Default) { styledToolCommand(text, palette, syntax) }
    }
    val detailScroll = rememberScrollState()
    Text(
        styled,
        color = palette.text,
        fontFamily = FontFamily.Monospace,
        style = MaterialTheme.typography.bodySmall,
        modifier = Modifier.yieldSidebarSwipe(detailScroll).horizontalScroll(detailScroll),
    )
}

@Composable
private fun StyledTurnCodeText(
    text: String,
    highlightKind: TurnCodeHighlight,
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    var styled by remember(text, highlightKind, palette, syntax) { mutableStateOf(AnnotatedString(text)) }
    LaunchedEffect(text, highlightKind, palette, syntax) {
        if (highlightKind != TurnCodeHighlight.NONE) {
            styled = withContext(Dispatchers.Default) {
                when (highlightKind) {
                    TurnCodeHighlight.COMMAND_OUTPUT -> styledToolOutput(text, palette, syntax)
                    TurnCodeHighlight.FILE_DIFF -> styledFileDiff(text, palette, syntax)
                    TurnCodeHighlight.NONE -> AnnotatedString(text)
                }
            }
        }
    }
    val detailScroll = rememberScrollState()
    Text(
        styled,
        color = palette.text,
        fontFamily = FontFamily.Monospace,
        style = MaterialTheme.typography.bodySmall,
        modifier = Modifier.yieldSidebarSwipe(detailScroll).horizontalScroll(detailScroll),
    )
}

@Composable
private fun CopyChipButton(text: String, label: String) {
    val context = LocalContext.current
    val palette = LocalModexPalette.current
    var copied by remember(text) { mutableStateOf(false) }
    LaunchedEffect(copied) {
        if (copied) {
            delay(1800)
            copied = false
        }
    }
    val copyDesc = if (copied) tr("Copied", "Đã chép") else tr("Copy", "Sao chép")
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState()
    Box(
        Modifier.heightIn(min = 48.dp)
            .clickable(
                interactionSource = interaction,
                indication = null,
                role = Role.Button,
                onClickLabel = "$copyDesc $label",
                onClick = {
                    if (copyToClipboard(context, label, text)) copied = true else notifyCopyFailed(context)
                },
            )
            .semantics { contentDescription = "$copyDesc $label" },
        contentAlignment = Alignment.Center,
    ) {
        Row(
            Modifier.clip(RoundedCornerShape(10.dp))
                .background(if (pressed) palette.surface else Color.Transparent)
                .padding(horizontal = 8.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            ChatGlyph(
                if (copied) ChatIcon.Check else ChatIcon.Copy,
                color = if (copied) palette.accent else palette.subtext,
                glyphSize = 14.dp,
            )
            Text(
                copyDesc,
                style = MaterialTheme.typography.labelSmall,
                color = if (copied) palette.accent else palette.subtext,
            )
        }
    }
}

@Composable
internal fun TurnActivityFullscreenDialog(
    target: TurnFullscreenContent,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val context = LocalContext.current
    var copied by remember(target.copyText) { mutableStateOf(false) }
    LaunchedEffect(copied) {
        if (copied) {
            delay(1800)
            copied = false
        }
    }
    var styledCmd by remember(target.commandPrefix, palette, syntax) { mutableStateOf(AnnotatedString(target.commandPrefix)) }
    LaunchedEffect(target.commandPrefix, palette, syntax) {
        if (target.commandPrefix.isNotBlank()) {
            styledCmd = withContext(Dispatchers.Default) { styledToolCommand(target.commandPrefix, palette, syntax) }
        }
    }
    var styledBody by remember(target.bodyText, target.highlightKind, palette, syntax) { mutableStateOf(AnnotatedString(target.bodyText)) }
    LaunchedEffect(target.bodyText, target.highlightKind, palette, syntax) {
        if (target.highlightKind != TurnCodeHighlight.NONE) {
            styledBody = withContext(Dispatchers.Default) {
                when (target.highlightKind) {
                    TurnCodeHighlight.COMMAND_OUTPUT -> styledToolOutput(target.bodyText, palette, syntax)
                    TurnCodeHighlight.FILE_DIFF -> styledFileDiff(target.bodyText, palette, syntax)
                    TurnCodeHighlight.NONE -> AnnotatedString(target.bodyText)
                }
            }
        }
    }
    val vScroll = rememberScrollState()
    val hScroll = rememberScrollState()
    Dialog(
        onDismissRequest = onDismiss,
        properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false),
    ) {
        SyncDialogSystemBars(palette, clearDimBehind = true)
        val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
        val navBarBottom = WindowInsets.safeDrawing.only(WindowInsetsSides.Bottom).asPaddingValues().calculateBottomPadding()
        Surface(Modifier.fillMaxSize(), color = Color.Transparent, contentColor = palette.text, tonalElevation = 0.dp) {
            ModexLiquidGlassScaffold(
                defaultTopClearance = 88.dp,
                topBar = {
                    ModexGlassTopBar(applyStatusBarPadding = true, applyHorizontalCutoutPadding = true, showDivider = !glassy) {
                        Row(
                            Modifier.fillMaxWidth().heightIn(min = 56.dp).padding(horizontal = 8.dp, vertical = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            IconButton(onClick = onDismiss) {
                                ChatGlyph(ChatIcon.Close, tr("Close fullscreen view", "Đóng toàn màn hình"), color = palette.text)
                            }
                            Column(Modifier.weight(1f).padding(horizontal = 4.dp)) {
                                Text(
                                    target.title,
                                    style = MaterialTheme.typography.titleMedium,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    color = palette.text,
                                )
                                if (target.langLabel.isNotBlank()) {
                                    Text(
                                        target.langLabel,
                                        style = MaterialTheme.typography.labelSmall,
                                        fontFamily = FontFamily.Monospace,
                                        color = palette.subtext,
                                    )
                                }
                            }
                            TextButton(onClick = {
                                if (copyToClipboard(context, target.langLabel, target.copyText)) copied = true else notifyCopyFailed(context)
                            }) {
                                Text(if (copied) tr("Copied", "Đã chép") else tr("Copy", "Sao chép"))
                            }
                        }
                    }
                },
            ) { scaffoldPadding ->
                SelectionContainer {
                    Column(
                        Modifier.fillMaxSize()
                            .modexSymmetricCutoutHorizontalPadding()
                            .verticalScroll(vScroll)
                            .then(if (target.isCode) Modifier.horizontalScroll(hScroll) else Modifier)
                            .padding(
                                start = 16.dp,
                                end = 16.dp,
                                top = scaffoldPadding.calculateTopPadding() + 16.dp,
                                bottom = navBarBottom + 16.dp,
                            ),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        if (target.commandPrefix.isNotBlank()) {
                            Text(
                                styledCmd,
                                style = MaterialTheme.typography.bodySmall,
                                fontFamily = FontFamily.Monospace,
                                color = palette.text,
                            )
                        }
                        Text(
                            styledBody,
                            style = if (target.isCode) MaterialTheme.typography.bodySmall else MaterialTheme.typography.bodyLarge,
                            fontFamily = if (target.isCode) FontFamily.Monospace else FontFamily.Default,
                            color = palette.text,
                        )
                    }
                }
            }
        }
    }
}
