package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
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
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

@Composable
internal fun ActivityGroupCard(
    group: TranscriptDisplayItem.ActivityGroup,
    onExpandGroup: () -> Unit = {},
    onOpenTurnActivity: (() -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    var expanded by rememberSaveable(group.key) { mutableStateOf(false) }
    val count = group.entries.size
    val stepLabel = if (count == 1) tr("1 step", "1 bước") else tr("$count steps", "$count bước")
    val statusLabel = if (group.running) {
        tr("Working · $stepLabel", "Đang xử lý · $stepLabel")
    } else {
        tr("Worked · $stepLabel", "Đã xử lý · $stepLabel")
    }
    val errorCount = group.errorCount
    val errorLabel = if (errorCount > 0) tr("· $errorCount failed", "· $errorCount lỗi") else ""
    val toggleDesc = if (expanded) {
        tr("Collapse $statusLabel", "Thu gọn $statusLabel")
    } else {
        tr("Expand $statusLabel", "Mở rộng $statusLabel")
    }
    val stateDesc = buildString {
        append(if (expanded) tr("expanded", "đang mở rộng") else tr("collapsed", "đang thu gọn"))
        if (errorLabel.isNotEmpty()) append(", ").append(errorLabel.removePrefix("· "))
    }
    Column(Modifier.fillMaxWidth()) {
        Surface(
            onClick = {
                val next = !expanded
                if (next) onExpandGroup()
                expanded = next
            },
            color = palette.mantle,
            shape = RoundedCornerShape(14.dp),
            border = BorderStroke(0.5.dp, softHairline(palette)),
            modifier = Modifier.fillMaxWidth().semantics {
                contentDescription = toggleDesc
                stateDescription = stateDesc
            },
        ) {
            Row(
                Modifier.fillMaxWidth().heightIn(min = 48.dp).padding(horizontal = 12.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                when {
                    group.running -> CircularProgressIndicator(
                        Modifier.size(14.dp),
                        strokeWidth = 1.8.dp,
                        color = palette.accent,
                    )
                    group.hasError -> Box(
                        Modifier.size(8.dp).clip(CircleShape).background(palette.danger),
                    )
                    else -> ChatGlyph(ChatIcon.Terminal, color = palette.subtext, glyphSize = 15.dp)
                }
                Row(
                    Modifier.weight(1f),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        statusLabel,
                        style = MaterialTheme.typography.bodyMedium,
                        color = palette.text,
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
                }
                ChatGlyph(if (expanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight, color = palette.subtext)
            }
        }
        if (expanded) {
            Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min).padding(start = 6.dp, top = 6.dp)) {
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
                    if (onOpenTurnActivity != null) {
                        TextButton(onClick = onOpenTurnActivity) {
                            Text(
                                tr("Open full turn activity", "Mở toàn bộ hoạt động"),
                                color = palette.accent,
                                style = MaterialTheme.typography.labelMedium,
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
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    var expanded by rememberSaveable(expandKey) { mutableStateOf(false) }
    val running = entry.status == "inProgress"
    val interrupted = entry.status in listOf("interrupted", "cancelled", "canceled")
    val failed = isWorkEntryFailed(entry)
    val status = when {
        running -> tr("Running", "Đang chạy")
        interrupted -> when (val raw = workStatusLabel(entry.status)) {
            "Interrupted" -> tr("Interrupted", "Đã gián đoạn")
            "Cancelled" -> tr("Cancelled", "Đã hủy")
            else -> raw
        }
        failed -> tr("Failed", "Thất bại")
        entry.status == "completed" -> tr("Completed", "Hoàn tất")
        else -> tr("Status unknown", "Chưa rõ trạng thái")
    }
    val color = when { failed -> palette.danger; running -> palette.accent; else -> palette.subtext }
    val lang = LocalAppLanguage.current
    val summary = remember(entry.command, entry.activity, entry.role, running, failed, interrupted, lang, palette, syntax) {
        when (entry.role) {
            "web" -> AnnotatedString(entry.command)
            "file_change" -> {
                val paths = entry.command.lines().filter { it.isNotBlank() }
                AnnotatedString(
                    when (paths.size) {
                        0 -> trNow("File changes", "Thay đổi tệp", lang)
                        1 -> {
                            val path = paths.single()
                            when {
                                running -> trNow("Editing $path", "Đang sửa $path", lang)
                                failed || interrupted -> trNow("File changes $path", "Thay đổi tệp $path", lang)
                                else -> trNow("Edited $path", "Đã sửa $path", lang)
                            }
                        }
                        else -> when {
                            running -> trNow("Editing ${paths.size} files", "Đang sửa ${paths.size} tệp", lang)
                            failed || interrupted -> trNow("File changes ${paths.size} files", "Thay đổi ${paths.size} tệp", lang)
                            else -> trNow("Edited ${paths.size} files", "Đã sửa ${paths.size} tệp", lang)
                        }
                    },
                )
            }
            else -> if (entry.activity.isBlank()) commandSummary(entry.command, running, palette, syntax) else {
                val prefix = if (running) trNow("Exploring", "Đang khám phá", lang) else trNow("Explored", "Đã khám phá", lang)
                AnnotatedString(prefix + " · " + entry.activity.lineSequence().joinToString(" · "))
            }
        }
    }
    val toggleDesc = when (entry.role) {
        "web" -> if (expanded) tr("Collapse web activity", "Thu gọn hoạt động web") else tr("Expand web activity", "Mở rộng hoạt động web")
        "file_change" -> if (expanded) tr("Collapse file diff", "Thu gọn khác biệt tệp") else tr("Expand file diff", "Mở rộng khác biệt tệp")
        else -> if (expanded) tr("Collapse command", "Thu gọn lệnh") else tr("Expand command", "Mở rộng lệnh")
    }
    val expandedState = if (expanded) tr("expanded", "đang mở rộng") else tr("collapsed", "đang thu gọn")
    val toggleStateDesc = "$status, $expandedState"
    val exitSuffix = entry.exitCode?.let { tr(" · exit $it", " · mã thoát $it") } ?: ""
    Column(Modifier.fillMaxWidth()) {
        Surface(
            onClick = {
                val next = !expanded
                expanded = next
                onExpandChange(next)
            },
            color = MaterialTheme.colorScheme.background,
            shape = RoundedCornerShape(6.dp), modifier = Modifier.fillMaxWidth().semantics {
                    contentDescription = toggleDesc
                    stateDescription = toggleStateDesc
            }) {
            Row(Modifier.heightIn(min = 48.dp).padding(horizontal = 2.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (entry.role != "command" || entry.activity.isNotBlank()) {
                    ChatGlyph(when (entry.role) { "file_change" -> ChatIcon.Edit; "web" -> ChatIcon.Computer; else -> ChatIcon.Folder }, color = palette.subtext)
                } else Canvas(Modifier.size(18.dp)) {
                    val stroke = 1.6.dp.toPx()
                    drawLine(palette.subtext, Offset(2.dp.toPx(), 4.dp.toPx()), Offset(7.dp.toPx(), 9.dp.toPx()), stroke, StrokeCap.Round)
                    drawLine(palette.subtext, Offset(7.dp.toPx(), 9.dp.toPx()), Offset(2.dp.toPx(), 14.dp.toPx()), stroke, StrokeCap.Round)
                    drawLine(palette.subtext, Offset(9.dp.toPx(), 14.dp.toPx()), Offset(16.dp.toPx(), 14.dp.toPx()), stroke, StrokeCap.Round)
                }
                if (running) CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 1.5.dp, color = color)
                Column(Modifier.weight(1f)) {
                    Text(summary, color = palette.text, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodyMedium)
                    Text(status + exitSuffix, color = color, style = MaterialTheme.typography.labelSmall)
                }
                ChatGlyph(if (expanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight, color = palette.subtext)
            }
        }
        if (expanded) {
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
                        title = summary.text,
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
