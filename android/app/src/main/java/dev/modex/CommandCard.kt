package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext

@Composable
internal fun LiveThinkingDots(color: Color, modifier: Modifier = Modifier) {
    var step by remember { mutableIntStateOf(0) }
    LaunchedEffect(Unit) {
        while (true) {
            delay(100L)
            step = (step + 1) % 12
        }
    }
    Canvas(modifier.size(12.dp)) {
        val phase = (step / 12f) * 4f
        val radius = 1.35.dp.toPx()
        val near = 3.2.dp.toPx()
        val far = 8.8.dp.toPx()
        for (idx in 0..3) {
            val cx = if (idx == 0 || idx == 3) near else far
            val cy = if (idx == 0 || idx == 1) near else far
            val dist = kotlin.math.abs((phase - idx + 4f) % 4f)
            val wave = if (dist < 1f) 1f - dist else if (dist > 3f) dist - 3f else 0f
            val alpha = 0.28f + 0.72f * wave
            drawCircle(color = color.copy(alpha = alpha), radius = radius, center = Offset(cx, cy))
        }
    }
}

internal fun formatLiveTurnActionLabel(
    action: String,
    defaultFallback: String,
): String {
    val trimmed = action.trim()
    if (trimmed.isBlank()) {
        return if (defaultFallback.endsWith("…") || defaultFallback.endsWith(".")) defaultFallback else "$defaultFallback…"
    }
    val isGenericStatus = trimmed == "Working" ||
        trimmed == "Đang làm việc" ||
        trimmed == "Stopping" ||
        trimmed == "Đang dừng" ||
        trimmed.startsWith("Waiting for ") ||
        trimmed.startsWith("Đang chờ ")
    if (isGenericStatus && !trimmed.endsWith("…") && !trimmed.endsWith(".")) {
        return "$trimmed…"
    }
    return trimmed
}

@Composable
internal fun LiveTurnActivityRow(
    action: String,
    work: ChatEntry,
    onOpenTurnActivity: (() -> Unit)?,
) {
    val palette = LocalModexPalette.current
    val actionRaw = action.trim().ifBlank { tr("Working", "Đang làm việc") }
    val displayAction = formatLiveTurnActionLabel(action, tr("Working", "Đang làm việc"))
    var now by remember(work.id, work.startedAtMs) { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(work.id, work.status, work.startedAtMs) {
        while (work.status == "inProgress" && work.startedAtMs != null) {
            now = System.currentTimeMillis()
            delay(1000)
        }
    }
    val duration = work.startedAtMs?.let { (now - it).coerceAtLeast(0) }
    val durationText = duration?.let(::formatWorkDuration)
    val durationSuffix = durationText?.let { " ($it)" } ?: ""
    val turnActivityDesc = tr("Turn activity: $actionRaw$durationSuffix", "Hoạt động lượt chạy: $actionRaw$durationSuffix")

    if (onOpenTurnActivity != null) {
        val interaction = remember { MutableInteractionSource() }
        val pressed by interaction.collectModexPressedAsState()
        Box(
            Modifier
                .fillMaxWidth()
                .heightIn(min = 48.dp)
                .clip(RoundedCornerShape(8.dp))
                .background(if (pressed) palette.surface.copy(alpha = 0.55f) else Color.Transparent)
                .clickable(
                    interactionSource = interaction,
                    indication = null,
                    role = Role.Button,
                    onClick = onOpenTurnActivity,
                )
                .semantics(mergeDescendants = true) {
                    contentDescription = turnActivityDesc
                },
            contentAlignment = Alignment.TopStart,
        ) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .padding(start = 2.dp, end = 2.dp, top = 8.dp, bottom = 0.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                LiveThinkingDots(color = palette.subtext)
                Text(
                    displayAction,
                    style = MaterialTheme.typography.bodyMedium,
                    color = palette.subtext,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (durationText != null) {
                    Text(
                        durationText,
                        style = MaterialTheme.typography.labelSmall.copy(letterSpacing = 0.sp),
                        color = palette.subtext.copy(alpha = 0.78f),
                        maxLines = 1,
                        softWrap = false,
                    )
                }
                ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext, glyphSize = 15.dp)
            }
        }
    } else {
        Box(
            Modifier
                .fillMaxWidth()
                .heightIn(min = 48.dp)
                .semantics(mergeDescendants = true) {
                    contentDescription = turnActivityDesc
                },
            contentAlignment = Alignment.TopStart,
        ) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .padding(start = 2.dp, end = 2.dp, top = 8.dp, bottom = 0.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                LiveThinkingDots(color = palette.subtext)
                Text(
                    displayAction,
                    style = MaterialTheme.typography.bodyMedium,
                    color = palette.subtext,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (durationText != null) {
                    Text(
                        durationText,
                        style = MaterialTheme.typography.labelSmall.copy(letterSpacing = 0.sp),
                        color = palette.subtext.copy(alpha = 0.78f),
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }
        }
    }
}

@Composable
internal fun TurnSummaryRow(
    summary: TranscriptDisplayItem.TurnSummary,
    browserPreview: TurnBrowserPreviewState? = null,
    onOpenTurnActivity: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val lang = LocalAppLanguage.current
    val bundle = summary.bundle
    val (headlineKind, headline) = remember(bundle, lang) {
        formatTurnActivityRowHeadline(bundle, lang)
    }
    val failedCount = remember(bundle) {
        if (bundle.steps.isNotEmpty()) bundle.steps.count { it.failed } else (bundle.summaryMeta?.failedCount ?: 0)
    }
    val leadEntry = remember(bundle) {
        bundle.steps.firstOrNull { it.failed }?.entry
            ?: bundle.steps.firstOrNull { it.kind != TurnStepKind.THOUGHT }?.entry
    }
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState()
    val openDesc = tr("Open turn activity: $headline", "Mở hoạt động: $headline")
    val stateDesc = buildString {
        append(if (bundle.running) tr("running", "đang chạy") else tr("completed", "hoàn tất"))
        if (failedCount > 0) append(", ").append(tr("$failedCount failed", "$failedCount lỗi"))
    }
    val textColor = if (bundle.hasError) palette.danger else palette.subtext
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
        if (summary.showPromptWorkTimer && bundle.promptEntry != null) {
            WorkTimer(bundle.promptEntry, modifier = Modifier.padding(start = 2.dp))
        }
        Row(
            Modifier
                .fillMaxWidth()
                .heightIn(min = 48.dp)
                .clip(RoundedCornerShape(8.dp))
                .background(if (pressed) palette.surface.copy(alpha = 0.55f) else Color.Transparent)
                .clickable(
                    interactionSource = interaction,
                    indication = null,
                    role = Role.Button,
                    onClick = onOpenTurnActivity,
                )
                .semantics {
                    contentDescription = openDesc
                    stateDescription = stateDesc
                }
                .padding(horizontal = 2.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            when {
                bundle.hasError -> Box(
                    Modifier.size(7.dp).clip(CircleShape).background(palette.danger),
                )
                headlineKind == TurnStepKind.THOUGHT -> Box(
                    Modifier.size(6.dp).clip(CircleShape).background(palette.overlay),
                )
                headlineKind == TurnStepKind.FILE_CHANGE -> ChatGlyph(ChatIcon.Edit, color = palette.subtext, glyphSize = 16.dp)
                headlineKind == TurnStepKind.WEB -> ChatGlyph(ChatIcon.Computer, color = palette.subtext, glyphSize = 16.dp)
                leadEntry?.activity?.isNotBlank() == true || (bundle.steps.isEmpty() && bundle.summaryMeta?.leadKind == "read") -> ChatGlyph(ChatIcon.Folder, color = palette.subtext, glyphSize = 16.dp)
                else -> ChatGlyph(ChatIcon.Terminal, color = palette.subtext, glyphSize = 16.dp)
            }
            val searchHighlight = LocalTranscriptSearchHighlight.current
            val displayHeadline = remember(headline, searchHighlight, palette) {
                if (searchHighlight.query.isEmpty()) AnnotatedString(headline)
                else highlightPlainText(headline, searchHighlight.query, searchHighlightSpanStyle(palette, searchHighlight.isActiveMatch))
            }
            Text(
                displayHeadline,
                style = MaterialTheme.typography.bodyMedium,
                color = textColor,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f, fill = false),
            )
            if (!bundle.hasError && (summary.diffAdded > 0 || summary.diffRemoved > 0)) {
                Text(
                    "+${summary.diffAdded}",
                    style = MaterialTheme.typography.labelSmall,
                    color = syntax.diffAdd,
                    fontFamily = FontFamily.Monospace,
                    maxLines = 1,
                    softWrap = false,
                )
                Text(
                    "-${summary.diffRemoved}",
                    style = MaterialTheme.typography.labelSmall,
                    color = syntax.diffDel,
                    fontFamily = FontFamily.Monospace,
                    maxLines = 1,
                    softWrap = false,
                )
            }
            if (failedCount > 0) {
                Text(
                    tr("· $failedCount failed", "· $failedCount lỗi"),
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.Medium,
                    color = palette.danger,
                    maxLines = 1,
                    softWrap = false,
                )
            }
            if (browserPreview != null) {
                TurnSummaryBrowserThumb(
                    preview = browserPreview,
                    onClick = onOpenTurnActivity,
                )
            }
            ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext, glyphSize = 15.dp)
        }
        if (summary.emptyReply) {
            Text(
                tr("Agent finished without a text reply", "Tác nhân đã kết thúc mà không trả về nội dung chữ"),
                style = MaterialTheme.typography.bodySmall,
                color = palette.subtext.copy(alpha = 0.8f),
                fontStyle = androidx.compose.ui.text.font.FontStyle.Italic,
                modifier = Modifier.padding(start = 2.dp, top = 2.dp),
            )
        }
    }
}

@Composable
internal fun ActivityGroupCard(
    group: TranscriptDisplayItem.ActivityGroup,
    onExpandGroup: () -> Unit = {},
    onOpenTurnActivity: (() -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val lang = LocalAppLanguage.current
    var expanded by rememberSaveable(group.key) { mutableStateOf(false) }
    val count = group.entries.size
    val primaryEntry = group.entries.firstOrNull { it.status == "inProgress" }
        ?: group.entries.firstOrNull(::isWorkEntryFailed)
        ?: group.entries.firstOrNull()
    val leadTitle = remember(primaryEntry, lang) {
        primaryEntry?.let { compactActivityEntryTitle(it, lang) }.orEmpty()
            .ifBlank { if (count == 1) trNow("1 step", "1 bước", lang) else trNow("$count steps", "$count bước", lang) }
    }
    val statusLabel = if (count > 1) "$leadTitle · +${count - 1}" else leadTitle
    val errorCount = group.errorCount
    val errorLabel = if (errorCount > 0) tr("· $errorCount failed", "· $errorCount lỗi") else ""
    val toggleDesc = if (onOpenTurnActivity != null) {
        tr("Open turn activity: $statusLabel", "Mở hoạt động: $statusLabel")
    } else if (expanded) {
        tr("Collapse $statusLabel", "Thu gọn $statusLabel")
    } else {
        tr("Expand $statusLabel", "Mở rộng $statusLabel")
    }
    val stateDesc = buildString {
        if (onOpenTurnActivity == null) {
            append(if (expanded) tr("expanded", "đang mở rộng") else tr("collapsed", "đang thu gọn"))
        } else {
            append(if (group.running) tr("running", "đang chạy") else tr("completed", "hoàn tất"))
        }
        if (errorLabel.isNotEmpty()) append(", ").append(errorLabel.removePrefix("· "))
    }
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState()
    val textColor = when {
        group.hasError -> palette.danger
        group.running -> palette.text
        else -> palette.subtext
    }
    val iconGlyph = when (primaryEntry?.role) {
        "web" -> ChatIcon.Computer
        "file_change" -> ChatIcon.Edit
        else -> if (primaryEntry?.activity?.isNotBlank() == true) ChatIcon.Folder else ChatIcon.Terminal
    }
    Column(Modifier.fillMaxWidth()) {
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
                    onClick = {
                        if (onOpenTurnActivity != null) {
                            onOpenTurnActivity()
                        } else {
                            val next = !expanded
                            if (next) onExpandGroup()
                            expanded = next
                        }
                    },
                )
                .semantics {
                    contentDescription = toggleDesc
                    stateDescription = stateDesc
                }
                .padding(horizontal = 2.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            when {
                group.running -> CircularProgressIndicator(
                    Modifier.size(14.dp),
                    strokeWidth = 1.6.dp,
                    color = palette.accent,
                )
                group.hasError -> Box(
                    Modifier.size(7.dp).clip(CircleShape).background(palette.danger),
                )
                else -> ChatGlyph(iconGlyph, color = palette.subtext, glyphSize = 16.dp)
            }
            Text(
                statusLabel,
                style = MaterialTheme.typography.bodyMedium,
                color = textColor,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f, fill = false),
            )
            if (errorLabel.isNotEmpty()) {
                Text(
                    errorLabel,
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.Medium,
                    color = palette.danger,
                    maxLines = 1,
                    softWrap = false,
                )
            }
            ChatGlyph(
                if (onOpenTurnActivity != null || !expanded) ChatIcon.ChevronRight else ChatIcon.ChevronDown,
                color = palette.subtext,
                glyphSize = 15.dp,
            )
        }
        if (onOpenTurnActivity == null && expanded) {
            Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min).padding(start = 6.dp, top = 4.dp)) {
                Box(Modifier.width(12.dp).fillMaxHeight()) {
                    Canvas(Modifier.fillMaxSize()) {
                        val x = size.width / 2f
                        drawLine(
                            color = softHairline(palette),
                            start = Offset(x, 0f),
                            end = Offset(x, size.height),
                            strokeWidth = 1.dp.toPx(),
                        )
                    }
                }
                Column(
                    Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    group.entries.forEachIndexed { idx, entry ->
                        val stableKey = "${group.key}:$idx:${entry.id.ifBlank { entry.role }}"
                        key(stableKey) {
                            CommandCard(
                                entry = entry,
                                expandKey = stableKey,
                                onExpandChange = { childExpanded -> if (childExpanded) onExpandGroup() },
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun CommandCard(
    entry: ChatEntry,
    expandKey: String = entry.id,
    onExpandChange: (Boolean) -> Unit = {},
    onOpenTurnActivity: (() -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    var expanded by rememberSaveable(expandKey) { mutableStateOf(false) }
    val running = entry.status == "inProgress"
    val interrupted = entry.status in listOf("interrupted", "cancelled", "canceled")
    val failed = isWorkEntryFailed(entry)
    val lang = LocalAppLanguage.current
    val summary = remember(entry.command, entry.activity, entry.role, entry.status, entry.exitCode, lang) {
        compactActivityEntryTitle(entry, lang)
    }
    val nonOkTag = when {
        failed -> buildString {
            append(tr("Failed", "Thất bại"))
            entry.exitCode?.let { append(tr(" · exit $it", " · mã thoát $it")) }
        }
        interrupted -> when (val raw = workStatusLabel(entry.status)) {
            "Interrupted" -> tr("Interrupted", "Đã gián đoạn")
            "Cancelled" -> tr("Cancelled", "Đã hủy")
            else -> raw
        }
        else -> ""
    }
    val textColor = when {
        failed -> palette.danger
        running -> palette.text
        else -> palette.subtext
    }
    val toggleDesc = if (onOpenTurnActivity != null) {
        tr("Open activity: $summary", "Mở hoạt động: $summary")
    } else when (entry.role) {
        "web" -> if (expanded) tr("Collapse web activity", "Thu gọn hoạt động web") else tr("Expand web activity", "Mở rộng hoạt động web")
        "file_change" -> if (expanded) tr("Collapse file diff", "Thu gọn khác biệt tệp") else tr("Expand file diff", "Mở rộng khác biệt tệp")
        else -> if (expanded) tr("Collapse command", "Thu gọn lệnh") else tr("Expand command", "Mở rộng lệnh")
    }
    val statusLabel = when {
        running -> tr("Running", "Đang chạy")
        failed -> tr("Failed", "Thất bại")
        interrupted -> nonOkTag
        else -> tr("Completed", "Hoàn tất")
    }
    val expandedState = if (onOpenTurnActivity != null) statusLabel else "$statusLabel, " + if (expanded) tr("expanded", "đang mở rộng") else tr("collapsed", "đang thu gọn")
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState()
    Column(Modifier.fillMaxWidth()) {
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
                    onClick = {
                        if (onOpenTurnActivity != null) {
                            onOpenTurnActivity()
                        } else {
                            val next = !expanded
                            expanded = next
                            onExpandChange(next)
                        }
                    },
                )
                .semantics {
                    contentDescription = toggleDesc
                    stateDescription = expandedState
                }
                .padding(horizontal = 2.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            when {
                running -> CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 1.5.dp, color = palette.accent)
                entry.role == "file_change" -> ChatGlyph(ChatIcon.Edit, color = textColor, glyphSize = 16.dp)
                entry.role == "web" -> ChatGlyph(ChatIcon.Computer, color = textColor, glyphSize = 16.dp)
                entry.activity.isNotBlank() -> ChatGlyph(ChatIcon.Folder, color = textColor, glyphSize = 16.dp)
                else -> ChatGlyph(ChatIcon.Terminal, color = textColor, glyphSize = 16.dp)
            }
            Text(
                summary,
                color = textColor,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                style = MaterialTheme.typography.bodyMedium,
                modifier = Modifier.weight(1f, fill = false),
            )
            if (nonOkTag.isNotEmpty()) {
                Text(
                    nonOkTag,
                    color = if (failed) palette.danger else palette.subtext,
                    style = MaterialTheme.typography.labelSmall,
                    maxLines = 1,
                    softWrap = false,
                )
            }
            ChatGlyph(
                if (onOpenTurnActivity != null || !expanded) ChatIcon.ChevronRight else ChatIcon.ChevronDown,
                color = palette.subtext,
                glyphSize = 15.dp,
            )
        }
        if (onOpenTurnActivity == null && expanded) {
            var fullscreen by remember(expandKey) { mutableStateOf<TurnFullscreenContent?>(null) }
            val unwrappedCommand = remember(entry.command) { unwrapShellCommand(entry.command).trim() }
            val copyText = remember(entry.role, unwrappedCommand, entry.command, entry.text) {
                when (entry.role) {
                    "web" -> entry.command
                    "file_change" -> entry.text.ifEmpty { entry.command }
                    else -> buildString {
                        if (unwrappedCommand.isNotBlank()) append("$ ").append(unwrappedCommand)
                        if (entry.text.isNotBlank()) {
                            if (isNotEmpty()) append("\n\n")
                            append(entry.text)
                        }
                    }
                }
            }
            val langLabel = when (entry.role) {
                "web" -> "web"
                "file_change" -> "diff"
                else -> "sh"
            }
            val emptyDiffText = if (running) tr("Waiting for diff…", "Đang chờ diff…") else tr("No diff reported", "Không có diff")
            val emptyOutputText = if (running) tr("Waiting for output…", "Đang chờ đầu ra…") else tr("No output", "Không có đầu ra")
            val commandPrefix = if (entry.role == "command" && unwrappedCommand.isNotBlank()) "$ $unwrappedCommand" else ""
            TurnCodeBox(
                langLabel = langLabel,
                copyText = copyText,
                exitCode = entry.exitCode,
                onExpand = if (copyText.isNotBlank()) ({
                    fullscreen = TurnFullscreenContent(
                        title = summary,
                        langLabel = langLabel,
                        copyText = copyText,
                        isCode = entry.role != "web",
                        highlightKind = when (entry.role) {
                            "file_change" -> if (entry.text.isNotEmpty()) TurnCodeHighlight.FILE_DIFF else TurnCodeHighlight.NONE
                            "web" -> TurnCodeHighlight.NONE
                            else -> if (running || entry.text.isEmpty()) TurnCodeHighlight.NONE else TurnCodeHighlight.COMMAND_OUTPUT
                        },
                        commandPrefix = commandPrefix,
                        bodyText = when (entry.role) {
                            "web" -> entry.command
                            "file_change" -> entry.text.ifEmpty { emptyDiffText }
                            else -> entry.text.ifEmpty { emptyOutputText }
                        },
                    )
                }) else null,
                modifier = Modifier.padding(start = 26.dp, top = 4.dp),
            ) {
                if (entry.cwd.isNotBlank()) Text(entry.cwd, color = palette.subtext, style = MaterialTheme.typography.labelSmall)
                when (entry.role) {
                    "web" -> Text(entry.command, color = palette.text, style = MaterialTheme.typography.bodySmall)
                    "file_change" -> {
                        if (entry.command.isNotBlank()) Text(entry.command, color = palette.subtext, style = MaterialTheme.typography.labelSmall)
                        ToolDetailText(entry.text.ifEmpty { emptyDiffText }) { styledFileDiff(it, palette, syntax) }
                    }
                    else -> {
                        if (entry.activity.isNotBlank()) Text(entry.activity, color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                        if (commandPrefix.isNotBlank()) ToolDetailText(commandPrefix) { styledToolCommand(it, palette, syntax) }
                        ToolDetailText(
                            entry.text.ifEmpty { emptyOutputText },
                            if (running || entry.text.isEmpty()) null else ({ styledToolOutput(it, palette, syntax) }),
                        )
                    }
                }
            }
            fullscreen?.let { target ->
                TurnActivityFullscreenDialog(target = target, onDismiss = { fullscreen = null })
            }
        }
    }
}

@Composable
private fun ToolDetailText(text: String, highlight: ((String) -> AnnotatedString)?) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    var styled by remember(text, highlight, palette, syntax) { mutableStateOf(AnnotatedString(text)) }
    LaunchedEffect(text, highlight, palette, syntax) {
        if (highlight != null) styled = withContext(Dispatchers.Default) { highlight(text) }
    }
    val detailScroll = rememberScrollState()
    Text(
        styled, color = palette.text, fontFamily = FontFamily.Monospace,
        style = MaterialTheme.typography.bodySmall, modifier = Modifier.yieldSidebarSwipe(detailScroll).horizontalScroll(detailScroll),
    )
}
