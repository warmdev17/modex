package dev.modex

import android.content.Context
import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onLongClick
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import kotlinx.coroutines.delay
import kotlinx.coroutines.withTimeoutOrNull

internal fun copyMessage(context: Context, text: String): Boolean =
    copyToClipboard(context, "Message", text)

@Composable
internal fun MessageActions(
    text: String,
    onEdit: (() -> Unit)? = null,
    onForkFromHere: (() -> Unit)? = null,
    content: @Composable () -> Unit,
) {
    var menu by remember { mutableStateOf(false) }
    var selection by remember { mutableStateOf<String?>(null) }
    var anchorOffset by remember { mutableStateOf<Offset?>(null) }
    var boxSize by remember { mutableStateOf(IntSize.Zero) }
    val context = LocalContext.current
    val density = LocalDensity.current
    val haptic = LocalHapticFeedback.current
    val messageActionsLabel = tr("Message actions", "Tác vụ tin nhắn")
    val latestOpenMenu by rememberUpdatedState { pos: Offset? ->
        anchorOffset = pos
        haptic.performHapticFeedback(HapticFeedbackType.LongPress)
        menu = true
    }
    Box(
        Modifier
            .fillMaxWidth()
            .onSizeChanged { boxSize = it }
            .semantics {
                onLongClick(label = messageActionsLabel) {
                    latestOpenMenu(null)
                    true
                }
            }
            .pointerInput(Unit) {
                awaitEachGesture {
                    val down = awaitFirstDown(requireUnconsumed = true, pass = PointerEventPass.Main)
                    val downPos = down.position
                    val aborted = withTimeoutOrNull(viewConfiguration.longPressTimeoutMillis) {
                        while (true) {
                            val event = awaitPointerEvent(PointerEventPass.Main)
                            if (event.changes.size > 1) return@withTimeoutOrNull true
                            val change = event.changes.firstOrNull { it.id == down.id } ?: return@withTimeoutOrNull true
                            if (change.isConsumed) return@withTimeoutOrNull true
                            if ((change.position - downPos).getDistance() > viewConfiguration.touchSlop) return@withTimeoutOrNull true
                            if (!change.pressed) return@withTimeoutOrNull true
                        }
                        @Suppress("UNREACHABLE_CODE")
                        false
                    }
                    if (aborted == null) {
                        latestOpenMenu(downPos)
                        while (true) {
                            val event = awaitPointerEvent(PointerEventPass.Main)
                            event.changes.forEach { it.consume() }
                            if (event.changes.none { it.pressed }) break
                        }
                    }
                }
            },
    ) {
        content()
        ModexFloatingMenu(
            expanded = menu,
            onDismissRequest = { menu = false },
            offset = resolvePopoverOffset(anchorOffset, boxSize, density),
        ) {
            if (onEdit != null) {
                ModexPopoverActionRow(
                    icon = ChatIcon.Edit,
                    title = tr("Edit", "Chỉnh sửa"),
                    onClick = { menu = false; onEdit() },
                )
            }
            if (onForkFromHere != null) {
                ModexPopoverActionRow(
                    icon = ChatIcon.Fork,
                    title = tr("Fork from here", "Tạo nhánh từ đây"),
                    onClick = { menu = false; onForkFromHere() },
                )
            }
            if (onEdit != null || onForkFromHere != null) {
                ModexPopoverDivider()
            }
            ModexPopoverActionRow(
                icon = ChatIcon.Copy,
                title = tr("Copy", "Sao chép"),
                onClick = { copyMessage(context, text); menu = false },
            )
            ModexPopoverActionRow(
                icon = ChatIcon.SelectText,
                title = tr("Select text", "Chọn văn bản"),
                onClick = { selection = text; menu = false },
            )
        }
    }
    selection?.let { snapshot ->
        Dialog(onDismissRequest = { selection = null }, properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
            SyncDialogSystemBars(LocalModexPalette.current, clearDimBehind = true)
            Surface(Modifier.fillMaxSize(), color = LocalModexPalette.current.base) {
                Column(Modifier.fillMaxSize().safeDrawingPadding()) {
                    Row(Modifier.fillMaxWidth().padding(8.dp)) {
                        IconButton(onClick = { selection = null }) { ChatGlyph(ChatIcon.Close, tr("Close text selection", "Đóng chọn văn bản")) }
                        Text(tr("Select text", "Chọn văn bản"), modifier = Modifier.weight(1f).padding(12.dp), style = MaterialTheme.typography.titleMedium)
                        TextButton(onClick = { copyMessage(context, snapshot) }) { Text(tr("Copy all", "Sao chép tất cả")) }
                    }
                    HorizontalDivider(thickness = 0.5.dp, color = softHairline(LocalModexPalette.current))
                    SelectionContainer { Text(snapshot, style = MaterialTheme.typography.bodyLarge, modifier = Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp)) }
                }
            }
        }
    }
}

@Composable
internal fun WorkTimer(entry: ChatEntry, action: String? = null, modifier: Modifier = Modifier) {
    var now by remember(entry.id, entry.startedAtMs) { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(entry.id, entry.status, entry.startedAtMs) {
        while (entry.status == "inProgress" && entry.startedAtMs != null) {
            now = System.currentTimeMillis()
            delay(1000)
        }
    }
    val duration = if (entry.status == "inProgress") entry.startedAtMs?.let { (now - it).coerceAtLeast(0) } else entry.durationMs
    val palette = LocalModexPalette.current
    if (action != null) {
        val durationSuffix = duration?.let { " (${formatWorkDuration(it)})" } ?: ""
        val turnActivityDesc = tr("Turn activity: $action$durationSuffix", "Hoạt động lượt chạy: $action$durationSuffix")
        Row(
            modifier.semantics(mergeDescendants = true) {
                contentDescription = turnActivityDesc
            },
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Text(action, modifier = Modifier.weight(1f, fill = false), maxLines = 1, overflow = TextOverflow.Ellipsis, color = palette.subtext, style = MaterialTheme.typography.labelSmall)
            if (duration != null) Text("· ${formatWorkDuration(duration)}", color = palette.subtext, style = MaterialTheme.typography.labelSmall)
        }
    } else if (entry.status.isNotBlank()) {
        val statusText = when (val raw = workStatusLabel(entry.status)) {
            "Working" -> tr("Working", "Đang làm việc")
            "Worked" -> tr("Worked", "Đã làm việc")
            "Interrupted" -> tr("Interrupted", "Đã gián đoạn")
            "Cancelled" -> tr("Cancelled", "Đã hủy")
            "Failed" -> tr("Failed", "Thất bại")
            "Ended" -> tr("Ended", "Đã kết thúc")
            else -> raw
        }
        Text(
            statusText + (duration?.let { " · ${formatWorkDuration(it)}" } ?: ""),
            modifier = modifier, maxLines = 1, overflow = TextOverflow.Ellipsis,
            color = palette.subtext, style = MaterialTheme.typography.labelSmall,
        )
    }
}
