package dev.modex

import android.app.Activity
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.speech.RecognizerIntent
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerInputChange
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalLifecycleOwner
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.LocalTextToolbar
import androidx.compose.ui.platform.TextToolbarStatus
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.flow.distinctUntilChangedBy
import kotlinx.coroutines.launch
import org.json.JSONObject

internal enum class ChatIcon {
    Menu, New, Send, More, Close, ModelChoice, Folder, Attach, File, Image, Phone, Computer, Cloud,
    Skill, Plugin, ChevronRight, ChevronDown, Down, Stop, Error, Terminal, Settings, Activity,
    Archive, Restore, Fork, Delete, Edit, Copy, SelectText, Disconnect, Account,
    Mic, Search, Filter, Back, At, Check, Refresh,
}

@Composable
internal fun ChatGlyph(icon: ChatIcon, description: String? = null, color: Color = LocalContentColor.current, glyphSize: androidx.compose.ui.unit.Dp = 20.dp) {
    Canvas(Modifier.size(glyphSize).semantics { if (description != null) contentDescription = description }) {
        val u = size.width / 24
        fun line(x: Float, y: Float, x2: Float, y2: Float) = drawLine(color, Offset(x * u, y * u), Offset(x2 * u, y2 * u), 1.8f * u, StrokeCap.Round)
        when (icon) {
            ChatIcon.Menu -> { line(4f, 6f, 20f, 6f); line(4f, 12f, 16f, 12f); line(4f, 18f, 20f, 18f) }
            ChatIcon.Back -> { line(15f, 5f, 8f, 12f); line(8f, 12f, 15f, 19f) }
            ChatIcon.New -> { line(10f, 4f, 5f, 4f); line(5f, 4f, 4f, 5f); line(4f, 5f, 4f, 19f); line(4f, 19f, 5f, 20f); line(5f, 20f, 19f, 20f); line(19f, 20f, 20f, 19f); line(20f, 19f, 20f, 14f); line(10f, 14f, 14f, 13f); line(14f, 13f, 21f, 6f); line(21f, 6f, 18f, 3f); line(18f, 3f, 11f, 10f); line(11f, 10f, 10f, 14f); line(16f, 5f, 19f, 8f) }
            ChatIcon.Send -> { line(12f, 19f, 12f, 5f); line(6f, 11f, 12f, 5f); line(12f, 5f, 18f, 11f) }
            ChatIcon.ChevronRight -> { line(9f, 6f, 15f, 12f); line(15f, 12f, 9f, 18f) }
            ChatIcon.ChevronDown -> { line(6f, 9f, 12f, 15f); line(12f, 15f, 18f, 9f) }
            ChatIcon.Down -> { line(12f, 5f, 12f, 19f); line(6f, 13f, 12f, 19f); line(12f, 19f, 18f, 13f) }
            ChatIcon.Stop -> drawRoundRect(color, Offset(6.5f * u, 6.5f * u), Size(11f * u, 11f * u), CornerRadius(2f * u, 2f * u))
            ChatIcon.Error -> {
                drawCircle(color, 9.5f * u, style = Stroke(1.8f * u))
                line(12f, 7f, 12f, 12f)
                drawCircle(color, 1.1f * u, Offset(12f * u, 16f * u))
            }
            ChatIcon.Close -> { line(6f, 6f, 18f, 18f); line(18f, 6f, 6f, 18f) }
            ChatIcon.More -> for (x in listOf(6f, 12f, 18f)) drawCircle(color, 1.4f * u, Offset(x * u, 12f * u))
            ChatIcon.Folder -> { line(3f, 7f, 3f, 19f); line(3f, 19f, 21f, 19f); line(21f, 19f, 21f, 8f); line(21f, 8f, 11f, 8f); line(11f, 8f, 9f, 5f); line(9f, 5f, 3f, 5f); line(3f, 5f, 3f, 7f) }
            ChatIcon.Plugin -> { line(8f, 3f, 8f, 8f); line(16f, 3f, 16f, 8f); line(5f, 8f, 19f, 8f); line(5f, 8f, 5f, 13f); line(19f, 8f, 19f, 13f); line(5f, 13f, 9f, 17f); line(19f, 13f, 15f, 17f); line(9f, 17f, 15f, 17f); line(12f, 17f, 12f, 22f) }
            ChatIcon.Skill -> { line(4f, 4f, 10f, 4f); line(10f, 4f, 12f, 6f); line(12f, 6f, 14f, 4f); line(14f, 4f, 20f, 4f); line(20f, 4f, 20f, 19f); line(20f, 19f, 14f, 19f); line(14f, 19f, 12f, 21f); line(12f, 21f, 10f, 19f); line(10f, 19f, 4f, 19f); line(4f, 19f, 4f, 4f); line(12f, 6f, 12f, 21f) }
            ChatIcon.Activity -> { line(3f, 12f, 7f, 12f); line(7f, 12f, 10f, 5f); line(10f, 5f, 14f, 19f); line(14f, 19f, 17f, 12f); line(17f, 12f, 21f, 12f) }
            ChatIcon.Terminal -> { line(3f, 4f, 21f, 4f); line(21f, 4f, 21f, 20f); line(21f, 20f, 3f, 20f); line(3f, 20f, 3f, 4f); line(7f, 8f, 11f, 12f); line(11f, 12f, 7f, 16f); line(13f, 16f, 17f, 16f) }
            ChatIcon.Settings -> { line(4f, 6f, 8f, 6f); line(12f, 6f, 20f, 6f); line(4f, 12f, 14f, 12f); line(18f, 12f, 20f, 12f); line(4f, 18f, 6f, 18f); line(10f, 18f, 20f, 18f); for ((x, y) in listOf(10f to 6f, 16f to 12f, 8f to 18f)) drawCircle(color, 2f * u, Offset(x * u, y * u), style = Stroke(width = 1.8f * u)) }
            ChatIcon.ModelChoice -> { line(6f, 6f, 18f, 6f); line(18f, 6f, 18f, 18f); line(18f, 18f, 6f, 18f); line(6f, 18f, 6f, 6f); for (v in listOf(9f, 12f, 15f)) { line(v, 3f, v, 6f); line(v, 18f, v, 21f); line(3f, v, 6f, v); line(18f, v, 21f, v) } }
            ChatIcon.Attach -> { line(5f, 12f, 19f, 12f); line(12f, 5f, 12f, 19f) }
            ChatIcon.File -> { line(5f, 3f, 14f, 3f); line(14f, 3f, 19f, 8f); line(19f, 8f, 19f, 21f); line(19f, 21f, 5f, 21f); line(5f, 21f, 5f, 3f); line(14f, 3f, 14f, 8f); line(14f, 8f, 19f, 8f) }
            ChatIcon.Image -> { line(3f, 4f, 21f, 4f); line(21f, 4f, 21f, 20f); line(21f, 20f, 3f, 20f); line(3f, 20f, 3f, 4f); line(3f, 17f, 9f, 11f); line(9f, 11f, 15f, 17f); line(13f, 15f, 17f, 11f); line(17f, 11f, 21f, 15f); drawCircle(color, 1.5f * u, Offset(16f * u, 8f * u)) }
            ChatIcon.Phone -> { line(7f, 3f, 17f, 3f); line(17f, 3f, 17f, 21f); line(17f, 21f, 7f, 21f); line(7f, 21f, 7f, 3f); line(11f, 18f, 13f, 18f) }
            ChatIcon.Computer -> { line(3f, 4f, 21f, 4f); line(21f, 4f, 21f, 16f); line(21f, 16f, 3f, 16f); line(3f, 16f, 3f, 4f); line(12f, 16f, 12f, 21f); line(8f, 21f, 16f, 21f) }
            ChatIcon.Cloud -> {
                val path = androidx.compose.ui.graphics.Path().apply {
                    moveTo(6.5f * u, 18.5f * u)
                    cubicTo(3.5f * u, 18.5f * u, 2f * u, 16.3f * u, 2f * u, 14f * u)
                    cubicTo(2f * u, 11.7f * u, 3.8f * u, 9.9f * u, 6.2f * u, 9.7f * u)
                    cubicTo(7.1f * u, 6.6f * u, 9.9f * u, 4.8f * u, 13f * u, 5.2f * u)
                    cubicTo(16f * u, 5.6f * u, 18.2f * u, 8f * u, 18.5f * u, 10.8f * u)
                    cubicTo(20.6f * u, 11.2f * u, 22f * u, 12.8f * u, 22f * u, 14.7f * u)
                    cubicTo(22f * u, 16.9f * u, 20.2f * u, 18.5f * u, 17.8f * u, 18.5f * u)
                    close()
                }
                drawPath(path, color, style = Stroke(width = 1.8f * u, cap = StrokeCap.Round, join = androidx.compose.ui.graphics.StrokeJoin.Round))
            }
            ChatIcon.Archive -> { line(4f, 7f, 20f, 7f); line(5f, 7f, 6f, 20f); line(6f, 20f, 18f, 20f); line(18f, 20f, 19f, 7f); line(3f, 4f, 21f, 4f); line(10f, 11f, 14f, 11f) }
            ChatIcon.Restore -> { line(4f, 7f, 20f, 7f); line(5f, 7f, 6f, 20f); line(6f, 20f, 18f, 20f); line(18f, 20f, 19f, 7f); line(3f, 4f, 21f, 4f); line(12f, 16f, 12f, 10f); line(9f, 13f, 12f, 10f); line(12f, 10f, 15f, 13f) }
            ChatIcon.Fork -> { line(7f, 4f, 7f, 9f); line(17f, 4f, 17f, 8f); line(17f, 8f, 12f, 13f); line(12f, 13f, 12f, 20f); line(7f, 9f, 12f, 14f); drawCircle(color, 1.7f * u, Offset(7f * u, 4f * u)); drawCircle(color, 1.7f * u, Offset(17f * u, 4f * u)); drawCircle(color, 1.7f * u, Offset(12f * u, 20f * u)) }
            ChatIcon.Delete -> { line(5f, 7f, 19f, 7f); line(8f, 7f, 8f, 20f); line(8f, 20f, 16f, 20f); line(16f, 20f, 16f, 7f); line(9f, 4f, 15f, 4f); line(11f, 10f, 11f, 17f); line(13f, 10f, 13f, 17f) }
            ChatIcon.Edit -> { line(5f, 19f, 9f, 18f); line(9f, 18f, 20f, 7f); line(20f, 7f, 17f, 4f); line(17f, 4f, 6f, 15f); line(6f, 15f, 5f, 19f); line(15f, 6f, 18f, 9f) }
            ChatIcon.Copy -> { line(8f, 7f, 20f, 7f); line(20f, 7f, 20f, 20f); line(20f, 20f, 8f, 20f); line(8f, 20f, 8f, 7f); line(4f, 16f, 4f, 4f); line(4f, 4f, 16f, 4f) }
            ChatIcon.SelectText -> { line(5f, 4f, 5f, 20f); line(5f, 4f, 8f, 4f); line(5f, 20f, 8f, 20f); line(19f, 4f, 19f, 20f); line(16f, 4f, 19f, 4f); line(16f, 20f, 19f, 20f); line(9f, 8f, 15f, 8f); line(9f, 12f, 15f, 12f); line(9f, 16f, 15f, 16f) }
            ChatIcon.Disconnect -> { line(4f, 4f, 11f, 4f); line(4f, 4f, 4f, 20f); line(4f, 20f, 11f, 20f); line(12f, 12f, 21f, 12f); line(17f, 8f, 21f, 12f); line(21f, 12f, 17f, 16f) }
            ChatIcon.Account -> {
                drawCircle(color, 3.6f * u, Offset(12f * u, 8f * u), style = Stroke(1.8f * u))
                drawArc(color, startAngle = 195f, sweepAngle = 150f, useCenter = false, topLeft = Offset(4.5f * u, 14f * u), size = Size(15f * u, 11f * u), style = Stroke(1.8f * u, cap = StrokeCap.Round))
            }
            ChatIcon.Mic -> {
                drawRoundRect(color, Offset(9f * u, 3.5f * u), Size(6f * u, 10.5f * u), CornerRadius(3f * u, 3f * u), style = Stroke(1.8f * u))
                drawArc(color, startAngle = 0f, sweepAngle = 180f, useCenter = false, topLeft = Offset(5.5f * u, 8f * u), size = Size(13f * u, 9.5f * u), style = Stroke(1.8f * u, cap = StrokeCap.Round))
                line(12f, 17.5f, 12f, 21f)
                line(8.5f, 21f, 15.5f, 21f)
            }
            ChatIcon.Search -> {
                drawCircle(color, 6.5f * u, Offset(10.5f * u, 10.5f * u), style = Stroke(1.8f * u))
                line(15.5f, 15.5f, 20.5f, 20.5f)
            }
            ChatIcon.Filter -> {
                line(4f, 6f, 20f, 6f)
                line(7f, 12f, 17f, 12f)
                line(10f, 18f, 14f, 18f)
            }
            ChatIcon.At -> {
                drawCircle(color, 3.4f * u, Offset(12f * u, 12f * u), style = Stroke(1.7f * u))
                drawArc(color, startAngle = 35f, sweepAngle = 295f, useCenter = false, topLeft = Offset(4f * u, 4f * u), size = Size(16f * u, 16f * u), style = Stroke(1.7f * u, cap = StrokeCap.Round))
                line(15.4f, 9f, 15.4f, 14f)
                drawArc(color, startAngle = 0f, sweepAngle = 150f, useCenter = false, topLeft = Offset(15.4f * u, 11.5f * u), size = Size(4.6f * u, 4.2f * u), style = Stroke(1.7f * u, cap = StrokeCap.Round))
            }
            ChatIcon.Check -> {
                line(5f, 12.5f, 10f, 17.5f)
                line(10f, 17.5f, 19.5f, 7f)
            }
            ChatIcon.Refresh -> {
                val path = androidx.compose.ui.graphics.Path().apply {
                    arcTo(
                        rect = androidx.compose.ui.geometry.Rect(5f * u, 5f * u, 19f * u, 19f * u),
                        startAngleDegrees = 20f,
                        sweepAngleDegrees = 305f,
                        forceMoveTo = true,
                    )
                    lineTo(18.6f * u, 8.6f * u)
                }
                val arrow = androidx.compose.ui.graphics.Path().apply {
                    moveTo(18.6f * u, 4.6f * u)
                    lineTo(18.6f * u, 8.6f * u)
                    lineTo(14.6f * u, 8.6f * u)
                }
                val stroke = Stroke(width = 1.8f * u, cap = StrokeCap.Round, join = androidx.compose.ui.graphics.StrokeJoin.Round)
                drawPath(path, color, style = stroke)
                drawPath(arrow, color, style = stroke)
            }
        }
    }
}

internal sealed class TranscriptDisplayItem {
    abstract val key: String
    data class Entry(override val key: String, val entry: ChatEntry, val timelineIndex: Int) : TranscriptDisplayItem()
    data class DiffSummary(override val key: String, val summary: TurnDiffSummary) : TranscriptDisplayItem()
}

private fun transcriptKey(namespace: String, vararg parts: String): String = buildString {
    append(namespace)
    parts.forEach { part -> append(':').append(part.length).append(':').append(part) }
}

internal fun shouldAutoLoadEarlier(
    totalItemsCount: Int,
    firstVisibleItemIndex: Int,
    displayItemsEmpty: Boolean,
    openAtLatest: Boolean,
    followLatest: Boolean,
    allowAutoLoadEarlier: Boolean,
    requestingOlder: Boolean,
): Boolean {
    if (requestingOlder || totalItemsCount <= 0) return false
    if (displayItemsEmpty) return true
    return !openAtLatest && !followLatest && allowAutoLoadEarlier && firstVisibleItemIndex <= 3
}

internal fun resolvePrependAnchorTarget(
    displayItems: List<TranscriptDisplayItem>,
    anchorKey: String?,
    hasOlderHistory: Boolean,
): Int? {
    if (anchorKey.isNullOrBlank()) return null
    val anchorIdx = displayItems.indexOfFirst { it.key == anchorKey }
    if (anchorIdx <= 0) return null
    val headerOffset = if (hasOlderHistory) 1 else 0
    return anchorIdx + headerOffset
}

internal fun buildTranscriptDisplayItems(timeline: List<ChatEntry>): List<TranscriptDisplayItem> {
    val result = mutableListOf<TranscriptDisplayItem>()
    val pendingFileChanges = mutableListOf<ChatEntry>()
    val keyCounts = mutableMapOf<String, Int>()

    fun uniqueKey(base: String): String {
        val occurrence = keyCounts.getOrDefault(base, 0)
        keyCounts[base] = occurrence + 1
        return if (occurrence == 0) base else "$base:duplicate:$occurrence"
    }

    fun entryKey(entry: ChatEntry): String {
        val identity = if (entry.id.isBlank()) entry.toJson().toString().hashCode().toString() else entry.id
        return uniqueKey(transcriptKey(if (entry.id.isBlank()) "legacy" else "message", entry.turnId, entry.role, identity))
    }

    fun flushDiffs() {
        if (pendingFileChanges.isEmpty()) return
        val summary = summarizeTurnFileChanges(pendingFileChanges)
        if (summary != null) {
            result += TranscriptDisplayItem.DiffSummary(uniqueKey(transcriptKey("diff", summary.key)), summary)
        } else {
            pendingFileChanges.forEach { entry ->
                result += TranscriptDisplayItem.Entry(entryKey(entry), entry, -1)
            }
        }
        pendingFileChanges.clear()
    }

    timeline.forEachIndexed { index, entry ->
        if (entry.role == "file_change" && entry.status != "inProgress") {
            pendingFileChanges += entry
        } else {
            flushDiffs()
            result += TranscriptDisplayItem.Entry(entryKey(entry), entry, index)
        }
    }
    flushDiffs()
    return result
}

@Composable
internal fun ChatWorkspace(
    host: String, connected: Boolean, connecting: Boolean, selected: String,
    threads: List<String>, titles: Map<String, String>, messages: List<ChatEntry>,
    busy: Boolean, historyLoading: Boolean, hasMore: Boolean, error: String, sessionSettings: String,
    sessionModel: String, decisions: List<JSONObject>, answeringDecisionIds: Set<String>,
    onSelect: (String) -> Unit, onRefresh: () -> Unit, onMore: () -> Unit,
    onCreate: (String, String, String) -> Unit, onSend: (String, String, String, List<PromptReference>) -> Boolean, onAnswer: (JSONObject, JSONObject) -> Unit,
    onConnection: () -> Unit, onDisconnect: () -> Unit, onHome: (() -> Unit)? = null,
    hasOlderHistory: Boolean = false, olderHistoryLoading: Boolean = false, onOlderHistory: () -> Unit = {},
    handledPlans: Set<String> = emptySet(), planResponding: Boolean = false, onPlanAction: (ChatEntry, String) -> Unit = { _, _ -> },
    stopping: Boolean = false, onStop: () -> Unit = {},
    runningThreads: Set<String> = emptySet(),
    archived: Boolean = false, onArchived: (Boolean) -> Unit = {}, actionThreads: Set<String> = emptySet(),
    onSessionAction: (String, String, Boolean) -> Unit = { _, _, _ -> },
    takeoverSession: String = "", onTakeover: () -> Unit = {},
    models: List<ModelOption> = emptyList(), modelCatalogStatus: String = "",
    newChatModels: List<ModelOption> = models, newChatModelCatalogStatus: String = modelCatalogStatus,
    chatAgents: List<ChatAgent> = listOf(ChatAgent(CODEX_AGENT, "Codex", true)),
    sessionAgent: String = CODEX_AGENT, threadAgents: Map<String, String> = emptyMap(),
    nativeCommands: List<NativeCommand> = emptyList(), commandsLoading: Boolean = false,
    commandsStatus: String = "", onRefreshCommands: () -> Unit = {},
    referenceCatalog: ReferenceCatalog = ReferenceCatalog(), referencesLoading: Boolean = false,
    referenceStatus: String = "", onRefreshReferences: () -> Unit = {},
    sessionEffort: String = "", hostModel: String = "", hostEffort: String = "", onModelChoice: (String, String) -> Unit = { _, _ -> },
    sessionStatus: SessionStatus? = null, sessionStatusLoading: Boolean = false, sessionStatusError: String = "", modeChanging: Boolean = false, modeUncertain: Boolean = false,
    onSessionStatus: () -> Unit = {}, onSessionMode: (String) -> Unit = {},
    permissionProfiles: List<SessionPermissionProfile> = emptyList(), permissionsWorking: Boolean = false,
    permissionsMessage: String = "", onSessionPermissions: (String) -> Unit = {},
    usageWarning: String = "",
    threadWorkspaces: Map<String, String> = emptyMap(), threadListLoading: Boolean = false, threadListStatus: String = "",
    registeredProjects: List<RemoteProject> = emptyList(), projectMembership: Map<String, String> = emptyMap(), projectStatus: String = "",
    attachments: List<Attachment> = emptyList(), attachmentWorking: Boolean = false,
    attachmentProgress: String = "", attachmentError: String = "",
    loadAttachment: suspend (Attachment) -> java.io.File = { error("Reconnect to open attachment") },
    onNewProject: () -> Unit = {},
    actionProjects: Set<String> = emptySet(),
    onDeleteProject: (String) -> Unit = {},
    onCreateInProject: (String, String, String, String, String) -> Unit = { model, mode, effort, _, _ -> onCreate(model, mode, effort) },
    onCreateWithAgent: (String, String, String, String, String, String) -> Unit = { _, model, mode, effort, workspace, project -> onCreateInProject(model, mode, effort, workspace, project) },
    onNewChatScope: (String, String) -> Unit = { _, _ -> },
    onPhoneFiles: () -> Unit = {}, onPhotos: () -> Unit = onPhoneFiles, onRemoteFiles: () -> Unit = {}, onRemoveAttachment: (String) -> Unit = {},
    promptDrafts: PromptDrafts? = null, activeTurnId: String = "", activeTurnStartedAtMs: Long? = null, steerSending: Boolean = false,
    executionPhase: ExecutionPhase = if (busy) ExecutionPhase.WORKING else ExecutionPhase.IDLE,
    activeSubagentsCount: Int = 0,
    agentConversation: AgentConversation? = null, onOpenAgent: (AgentTimeline) -> Unit = {},
    onAgentHistory: (Boolean) -> Unit = {},
    backendCapabilities: BackendCapabilities = BackendCapabilities.LegacyCodex,
    agyOptions: List<AntigravityOption> = emptyList(), agyOptionsLoading: Boolean = false,
    agyOptionsError: String = "", agyOptionsUncertain: Boolean = false,
    agyModeChanging: Boolean = false, agyModeRestoreRequired: Boolean = false,
    agyPendingModel: String = "", agyPendingMode: String = "",
    onRefreshAgyOptions: () -> Unit = {}, onSetAgyOption: (String, String) -> Unit = { _, _ -> },
    sessionCapabilities: BackendCapabilities = backendCapabilities,
    goal: Goal? = null, goalLoading: Boolean = false, goalWorking: Boolean = false,
    goalUncertain: Boolean = false, goalError: String = "",
    onGoalRefresh: () -> Unit = {}, onGoalSet: (String, String, String) -> Unit = { _, _, _ -> }, onGoalClear: () -> Unit = {},
    onOpenSessions: () -> Unit = onRefresh,
    onRefreshSessionStatus: () -> Unit = onSessionStatus,
    onSilentSessionStatus: () -> Unit = onSessionStatus,
    selectedWorkspace: String = "",
    workspaceFiles: List<WorkspaceFile> = emptyList(),
    workspaceFilesLoading: Boolean = false,
    workspaceFilesStatus: String = "",
    onQueryWorkspaceFiles: (String) -> Unit = {},
    onAttachWorkspaceFile: (WorkspaceFile) -> Unit = {},
    onRenameSession: (String, String) -> Unit = { _, _ -> },
    draftThread: String = selected,
    onReconnect: (() -> Unit)? = null,
    reconnecting: Boolean = false,
) {
    val palette = LocalModexPalette.current
    val activeDraftThread = draftThread.ifBlank { selected }
    val activeHeaderAgent = if (selected.isNotBlank()) sessionAgent else threadAgents[activeDraftThread] ?: sessionAgent
    val usesSessionOptions = sessionCapabilities.sessionOptions
    val usesOptionsModel = usesSessionOptions && !sessionCapabilities.turnModelOverride
    val usesNamedModes = !usesSessionOptions && sessionCapabilities.planMode &&
        (sessionCapabilities.sessionModes || sessionStatus?.availableModes.orEmpty().isNotEmpty())
    val attachmentsEnabled = sessionCapabilities.attachments
    val attachmentsVisible = attachmentsEnabled || attachments.isNotEmpty()
    val agyAttachmentWarning = if (usesSessionOptions || sessionAgent == ANTIGRAVITY_AGENT) antigravityAttachmentError(attachments, attachmentsEnabled) else ""
    val waitingToSendFiles = busy && attachments.isNotEmpty() && !sessionCapabilities.steerAttachments
    val agyModel = agyOptions.firstOrNull { it.id == "model" }
    val agyDisplayedModelId = if (agyOptionsLoading && agyOptionsError.isBlank() && agyPendingModel.isNotBlank()) agyPendingModel else agyModel?.current.orEmpty()
    val agyModelLabel = agyModel?.values?.get(agyDisplayedModelId) ?: agyModel?.currentLabel.orEmpty()
    val agyThinking = agyOptions.firstOrNull { it.id == "thought_level" }
    val agyModesSupported = usesSessionOptions && sessionCapabilities.sessionModes
    val agyMode = agyOptions.firstOrNull { agyModesSupported && it.id == "mode" }
    val agyModeNeedsAttention = agyModeRestoreRequired || agyOptionsUncertain || agyOptionsError.isNotBlank()
    val showAgyModeControl = agyModesSupported && (agyMode != null || agyModeNeedsAttention)
    val agentLabel = chatAgents.firstOrNull { it.id == activeHeaderAgent }?.label ?: runtimeCapabilities(backendCapabilities, chatAgents, activeHeaderAgent).label
    val activeWorkspace = selectedWorkspace.ifBlank { threadWorkspaces[activeDraftThread].orEmpty() }.ifBlank { sessionStatus?.workspace.orEmpty() }
    val activeProjectName = remember(activeWorkspace, registeredProjects, projectMembership, activeDraftThread) {
        val memberId = projectMembership[activeDraftThread]
        registeredProjects.firstOrNull { it.id == memberId }?.name
            ?: activeWorkspace.takeIf { it.isNotBlank() }?.let(::projectName)
            ?: ""
    }

    fun targetCapabilities(threadId: String): BackendCapabilities {
        val runtime = threadAgents[threadId] ?: connectionThreadAgent(backendCapabilities, JSONObject().put("id", threadId))
        return runtimeCapabilities(backendCapabilities, chatAgents, runtime)
    }

    var deletingProject by remember(host, archived) { mutableStateOf<RemoteProject?>(null) }
    deletingProject?.let { target ->
        if (backendCapabilities.projectDeletion) {
            val label = target.name.ifBlank { projectName(target.roots.firstOrNull().orEmpty()) }
            val root = target.roots.firstOrNull().orEmpty()
            val detail = if (root.isNotBlank()) " ($root)" else ""
            AlertDialog(
                onDismissRequest = { deletingProject = null },
                title = { Text("Delete project?") },
                text = { Text("Remove project “$label”$detail from Codex? Conversations in this project are kept and moved to Recents.") },
                confirmButton = {
                    TextButton(
                        enabled = connected && target.id !in actionProjects,
                        onClick = { onDeleteProject(target.id); deletingProject = null },
                    ) { Text("Delete project", color = palette.danger) }
                },
                dismissButton = { TextButton(onClick = { deletingProject = null }) { Text("Cancel") } },
            )
        }
    }
    var deleting by remember(host, archived) { mutableStateOf("") }
    if (deleting.isNotBlank() && targetCapabilities(deleting).sessionLifecycle) AlertDialog(
        onDismissRequest = { deleting = "" }, title = { Text("Delete conversation?") },
        text = { Text("Permanently delete “${titles[deleting] ?: deleting}” and its history? This cannot be undone. Conversations required by a fork cannot be deleted.") },
        confirmButton = { TextButton(enabled = connected && deleting !in actionThreads, onClick = { onSessionAction("delete", deleting, true); deleting = "" }) { Text("Delete permanently", color = palette.danger) } },
        dismissButton = { TextButton(onClick = { deleting = "" }) { Text("Cancel") } },
    )
    var renaming by remember(host, archived) { mutableStateOf("") }
    var renameInput by remember(renaming) { mutableStateOf(titles[renaming].orEmpty()) }
    if (renaming.isNotBlank() && targetCapabilities(renaming).sessionRename) {
        val trimmedRename = renameInput.trim()
        val renameValid = trimmedRename.isNotEmpty() && trimmedRename.toByteArray(Charsets.UTF_8).size <= 256 && trimmedRename.none { it.isISOControl() }
        AlertDialog(
            onDismissRequest = { renaming = "" },
            title = { Text("Rename conversation") },
            text = {
                OutlinedTextField(
                    value = renameInput,
                    onValueChange = { value -> renameInput = value.replace('\n', ' ').replace('\r', ' ') },
                    singleLine = true,
                    placeholder = { Text("Conversation title") },
                    isError = renameInput.isNotEmpty() && !renameValid,
                    modifier = Modifier.fillMaxWidth(),
                )
            },
            confirmButton = {
                TextButton(
                    enabled = connected && renameValid && renaming !in actionThreads,
                    onClick = { onRenameSession(renaming, trimmedRename); renaming = "" },
                ) { Text("Save") }
            },
            dismissButton = { TextButton(onClick = { renaming = "" }) { Text("Cancel") } },
        )
    }
    fun sessionAction(action: String, id: String) {
        when (action) {
            "delete" -> deleting = id
            "rename" -> { renaming = id; renameInput = titles[id].orEmpty() }
            else -> onSessionAction(action, id, false)
        }
    }
    var showTakeover by remember(takeoverSession) { mutableStateOf(false) }
    if (sessionCapabilities.takeover && showTakeover && takeoverSession.isNotBlank()) AlertDialog(
        onDismissRequest = { showTakeover = false },
        title = { Text("Take over on phone?") },
        text = { Text("Close the registered CLI for “${titles[takeoverSession] ?: takeoverSession}” on your computer. Running work can be interrupted; background commands may continue. Modex reopens the same session without resending prompts.") },
        confirmButton = { TextButton(onClick = { showTakeover = false; onTakeover() }) { Text("Close CLI and take over") } },
        dismissButton = { TextButton(onClick = { showTakeover = false }) { Text("Cancel") } },
    )
    var preview by rememberSaveable(host, selected, saver = AttachmentPreviewStateSaver) { mutableStateOf<Attachment?>(null) }
    preview?.let { file -> AttachmentViewer(file, loadAttachment, host) { preview = null } }
    fun openRemoteFile(path: String) {
        if (path.isBlank()) return
        preview = Attachment(path, attachmentName(path), attachmentKind(path), 0L)
    }

    var sessionsOpen by rememberSaveable { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    var collapsedProjects by rememberSaveable { mutableStateOf(arrayListOf<String>()) }
    var search by rememberSaveable { mutableStateOf("") }
    var agentFilter by rememberSaveable { mutableStateOf(ALL_AGENTS) }
    val localDrafts = remember(host) { mutableStateMapOf<String, PromptDraft>() }
    val focus = remember { FocusRequester() }
    val focusManager = LocalFocusManager.current
    val keyboard = LocalSoftwareKeyboardController.current
    fun dismissComposerFocus() {
        focusManager.clearFocus()
        keyboard?.hide()
    }
    fun openSessions() {
        dismissComposerFocus()
        sessionsOpen = true
        if (connected) onOpenSessions()
    }
    var editing by remember(activeDraftThread) { mutableStateOf<String?>(null) }
    val draft = (promptDrafts?.get(activeDraftThread) ?: localDrafts[activeDraftThread]) ?: PromptDraft()
    val prompt = draft.text
    val chosenReferences = draft.references
    fun updatePrompt(text: String, added: PromptReference? = null) {
        val current = (promptDrafts?.get(activeDraftThread) ?: localDrafts[activeDraftThread])?.references.orEmpty()
        val references = if (added == null) current else {
            current.filterNot { it.kind == added.kind && it.name == added.name } + added
        }
        val next = PromptDraft(text, referencesInText(text, references.take(8)))
        if (promptDrafts != null) promptDrafts.update(activeDraftThread, next)
        else if (text.isEmpty()) localDrafts.remove(activeDraftThread) else localDrafts[activeDraftThread] = next
    }
    fun applyEdit(text: String) { updatePrompt(text); scope.launch { focus.requestFocus(); keyboard?.show() } }
    editing?.let { text ->
        AlertDialog(
            onDismissRequest = { editing = null },
            title = { Text("Replace draft?") },
            text = { Text("Your current draft will be replaced. Press Send when you’re ready.") },
            confirmButton = { TextButton(onClick = { applyEdit(text); editing = null }) { Text("Replace") } },
            dismissButton = { TextButton(onClick = { editing = null }) { Text("Cancel") } },
        )
    }
    var newChat by rememberSaveable { mutableStateOf(false) }
    var newWorkspace by rememberSaveable { mutableStateOf("") }
    var newProjectId by rememberSaveable { mutableStateOf("") }
    var projectMenu by remember { mutableStateOf(false) }
    val defaultAgent = defaultChatAgent(backendCapabilities)
    var newAgent by rememberSaveable { mutableStateOf(defaultAgent) }
    val agentChoicesAvailable = backendCapabilities.agentDiscovery && chatAgents.map { it.id }.distinct().size > 1
    val newChatAgent = if (agentChoicesAvailable) safeChatAgent(newAgent, defaultAgent, chatAgents) else defaultAgent
    val newChatCapabilities = runtimeCapabilities(backendCapabilities, chatAgents, newChatAgent)
    fun openNewChat(workspace: String = "", projectId: String = "") {
        newWorkspace = workspace; newProjectId = projectId; newChat = true
    }
    var permissionMode by rememberSaveable { mutableStateOf("host-default") }
    var agyStartMode by rememberSaveable { mutableStateOf("default") }
    LaunchedEffect(newChat) {
        if (newChat) {
            permissionMode = "host-default"
            agyStartMode = "default"
            newAgent = defaultAgent
        }
    }
    LaunchedEffect(newChat, chatAgents, newChatAgent) {
        if (newChat && newAgent != newChatAgent) newAgent = newChatAgent
    }
    LaunchedEffect(newChat, newChatAgent, newWorkspace) {
        if (newChat) onNewChatScope(newChatAgent, newWorkspace)
    }
    var showSettings by rememberSaveable { mutableStateOf(false) }
    var model by rememberSaveable { mutableStateOf("") }
    var effortInput by rememberSaveable { mutableStateOf("") }
    var newEffort by rememberSaveable { mutableStateOf("") }
    fun defaultEffort(id: String, catalogue: List<ModelOption> = models) =
        if (id == hostModel && hostEffort.isNotBlank()) hostEffort else catalogue.firstOrNull { it.model == id }?.defaultEffort.orEmpty()
    LaunchedEffect(newChat, newChatAgent, newChatModels) {
        val optionsOnlyNew = newChatCapabilities.sessionOptions && !newChatCapabilities.turnModelOverride
        if (newChat && (!optionsOnlyNew || newChatCapabilities.startOptions)) {
            val preferred = model.takeIf { optionsOnlyNew && newChatModels.any { option -> option.model == it } }
                ?: hostModel.takeIf { newChatAgent == backendCapabilities.backend && newChatModels.any { option -> option.model == it } }
                ?: newChatModels.firstOrNull()?.model.orEmpty()
            val keepAgyEffort = optionsOnlyNew && model == preferred && newEffort.isNotBlank() &&
                newChatModels.firstOrNull { it.model == preferred }?.efforts?.any { it.first == newEffort } == true
            model = preferred
            if (!keepAgyEffort) newEffort = defaultEffort(preferred, newChatModels)
        } else if (newChat && optionsOnlyNew) {
            model = ""
            newEffort = ""
        }
    }
    var showModel by rememberSaveable(host, selected) { mutableStateOf(false) }
    var showAgyMode by remember(host, selected, sessionAgent, connected) { mutableStateOf(false) }
    var modelInput by rememberSaveable { mutableStateOf("") }
    fun openModel() {
        keyboard?.hide()
        if (usesOptionsModel) {
            if (sessionCapabilities.sessionOptions) {
                if (agyOptions.isEmpty() || agyOptionsUncertain || agyOptionsError.isNotBlank()) {
                    onRefreshAgyOptions()
                }
                showModel = true
            }
            return
        }
        modelInput = sessionModel; effortInput = sessionEffort.ifBlank { defaultEffort(sessionModel) }; showModel = true
    }
    var showSessionSheet by remember(selected) { mutableStateOf(false) }
    var showGoal by remember(host, selected) { mutableStateOf(false) }
    val reasoningTimeline = remember(messages) { thinkingTimeline(messages) }
    val timeline = remember(reasoningTimeline) { reasoningTimeline.filterNot { it.role == "reasoning" || it.role == "agent_activity" } }
    val displayItems = remember(timeline) { buildTranscriptDisplayItems(timeline) }
    val agents = remember(messages, activeTurnId, connected, historyLoading) {
        agentTimeline(messages, activeTurnId, connected && !historyLoading)
    }
    val runningSubagents = remember(agents) { agents.count { it.status in setOf("running", "pendingInit") } }
    val effectiveSubagents = maxOf(activeSubagentsCount, runningSubagents)
    var showAgentActivity by remember(host, selected) { mutableStateOf(false) }
    val openedAgent = agentConversation?.agent
    if (openedAgent != null) {
        AgentConversationScreen(
            host, agentConversation, agents.firstOrNull { it.id == openedAgent.id } ?: openedAgent,
            onAgentHistory, loadAttachment,
        )
    } else if (showAgentActivity && agents.isNotEmpty()) {
        AgentActivitySheet(
            agents, hasOlderHistory, olderHistoryLoading, onOlderHistory,
            onOpenAgent.takeIf { agentConversation != null },
            canOpenAgent = { canOpenAgentConversation(sessionAgent, it) },
        ) { showAgentActivity = false }
    }
    val latestPromptIndex = remember(reasoningTimeline) { reasoningTimeline.indexOfLast { it.role == "You" } }
    val latestPrompt = reasoningTimeline.getOrNull(latestPromptIndex)
    val showWorkStatus = !historyLoading && selected.isNotBlank()
    val completedWork = latestPrompt?.takeIf { showWorkStatus && !busy && it.status != "inProgress" }
    val selectedDecisions = decisions.filter { selected.isNotBlank() && it.optString("thread_id") == selected }
    val queuedQuestions = remember(messages, sessionAgent, backendCapabilities.backend) {
        if (sessionAgent == CODEX_AGENT && backendCapabilities.backend == "codex") queuedQuestionCards(messages) else emptyList()
    }
    val agyInPlanMode = sessionCapabilities.replyAsPlan && agyModesSupported && agyMode?.current == "plan"
    val activePlan = remember(messages, busy, handledPlans, agyInPlanMode, sessionCapabilities.planMode, sessionCapabilities.sessionModes) {
        when {
            agyInPlanMode -> pendingAntigravityPlan(messages, busy, handledPlans, inPlanMode = true)
            sessionCapabilities.planMode && !sessionCapabilities.sessionModes -> pendingPlan(messages, busy, handledPlans)
            else -> null
        }
    }
    var showOpenCodeMode by remember(selected) { mutableStateOf(false) }
    LaunchedEffect(selected) { if (selected.isBlank()) { showSettings = false; showModel = false; showGoal = false; showSessionSheet = false; showOpenCodeMode = false } }
    val canSwitch = connected && !historyLoading
    val modeActionEnabled = canSwitch && selected.isNotBlank() && selectedDecisions.isEmpty() && !modeChanging && !sessionStatusLoading && (!busy || modeUncertain)
    val agyOptionsCanChange = canSwitch && selected.isNotBlank() && !busy && selectedDecisions.isEmpty() && !agyOptionsUncertain
    fun openSessionSheet() {
        dismissComposerFocus()
        showSessionSheet = true
        if (selected.isNotBlank() && sessionCapabilities.sessionStatus) {
            if (sessionStatus == null) onSessionStatus() else onSilentSessionStatus()
        }
        if (selected.isNotBlank() && usesSessionOptions && agyOptions.isEmpty()) onRefreshAgyOptions()
    }
    val lifecycleOwner = LocalLifecycleOwner.current
    var lifecycleStarted by remember(lifecycleOwner) {
        mutableStateOf(lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED))
    }
    DisposableEffect(lifecycleOwner) {
        val observer = LifecycleEventObserver { _, _ ->
            lifecycleStarted = lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }
    val pollSessionStatus = lifecycleStarted && connected && selected.isNotBlank() && sessionCapabilities.sessionStatus && (showSessionSheet || busy)
    LaunchedEffect(pollSessionStatus, selected) {
        if (!pollSessionStatus) return@LaunchedEffect
        while (true) {
            delay(5_000L)
            onSilentSessionStatus()
        }
    }
    val connectionStatus = when {
        reconnecting -> "Reconnecting…"
        connecting -> "Connecting…"
        !connected -> "Disconnected"
        else -> "Connected · SSH"
    }
    val status = when {
        reconnecting || connecting || !connected -> connectionStatus
        historyLoading -> "Loading history…"
        busy && executionPhase == ExecutionPhase.WAITING_SUBAGENTS ->
            if (effectiveSubagents <= 1) "Waiting for subagent…" else "Waiting for $effectiveSubagents subagents…"
        busy && executionPhase == ExecutionPhase.WAITING_DECISION -> "Waiting for approval…"
        busy -> "Working…"
        else -> connectionStatus
    }

    Box(Modifier.fillMaxSize()) {
        Column(Modifier.fillMaxSize().safeDrawingPadding().imePadding()) {
            val scroll = rememberLazyListState()
            var openAtLatest by remember(activeDraftThread) { mutableStateOf(true) }
            var followLatest by remember(activeDraftThread) { mutableStateOf(true) }
            var allowAutoLoadEarlier by remember(activeDraftThread) { mutableStateOf(false) }
            var prependAnchorKey by remember(activeDraftThread) { mutableStateOf<String?>(null) }
            var autoScrolling by remember(activeDraftThread) { mutableStateOf(false) }

            // Compact centered chat header (52–56dp high, AGENTS.md compliant).
            Row(
                Modifier.fillMaxWidth().heightIn(min = 52.dp).padding(horizontal = 8.dp, vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Surface(
                    onClick = ::openSessions,
                    color = palette.surface,
                    shape = CircleShape,
                    modifier = Modifier.size(40.dp).semantics { contentDescription = "Open sessions" },
                ) {
                    Box(contentAlignment = Alignment.Center) {
                        ChatGlyph(ChatIcon.Back, color = palette.text)
                    }
                }
                Column(
                    Modifier.weight(1f)
                        .padding(horizontal = 8.dp)
                        .clickable(enabled = selected.isNotBlank(), onClick = ::openSessionSheet)
                        .semantics { if (sessionCapabilities.sessionStatus && selected.isNotBlank()) contentDescription = "Open session status" },
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        if (activeDraftThread.isNotBlank()) AgentLogo(activeHeaderAgent, size = 16.dp)
                        Text(
                            if (activeDraftThread.isBlank()) "modex" else titles[activeDraftThread] ?: "Conversation",
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    val subtitle = buildList {
                        if (activeProjectName.isNotBlank()) add(activeProjectName)
                        else if (onHome != null && host.isNotBlank()) add(host)
                        if (!connected || connecting || reconnecting || historyLoading || busy) add(status)
                    }.joinToString(" · ").ifBlank { if (onHome != null) "$host · $agentLabel" else agentLabel }
                    Text(
                        subtitle,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        style = MaterialTheme.typography.labelSmall,
                        color = when {
                            connected -> palette.subtext
                            connecting || reconnecting -> palette.accent
                            else -> palette.danger
                        },
                    )
                    if (sessionCapabilities.sessionStatus && selected.isNotBlank() && (sessionStatus?.contextTokens != null || sessionStatus?.primaryLimit != null)) {
                        Text(
                            headerStatusSummary(sessionStatus),
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.accent,
                        )
                    }
                }
                Surface(
                    onClick = ::openSessionSheet,
                    color = palette.surface,
                    shape = CircleShape,
                    modifier = Modifier.size(40.dp).semantics { contentDescription = "Connection menu" },
                ) {
                    Box(contentAlignment = Alignment.Center) {
                        ChatGlyph(ChatIcon.More, color = palette.text)
                    }
                }
            }
            HorizontalDivider(color = palette.surface)
            if (error.isNotBlank()) Surface(color = MaterialTheme.colorScheme.errorContainer, shape = RoundedCornerShape(10.dp), modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp)) {
                Column(Modifier.padding(12.dp)) {
                    SelectionContainer { Text(error, style = MaterialTheme.typography.bodySmall) }
                    if (!connected && !connecting && !reconnecting && onReconnect != null) TextButton(onClick = onReconnect) { Text("Reconnect") }
                    if (sessionCapabilities.takeover && takeoverSession.isNotBlank()) TextButton(onClick = { showTakeover = true }, enabled = connected && !historyLoading) { Text("Take over on phone") }
                }
            }
            val showUsageWarning = sessionCapabilities.sessionStatus && usageWarning.isNotBlank() && selected.isNotBlank() &&
                if (usesSessionOptions) usageWarning.startsWith("Antigravity") else !usageWarning.startsWith("Antigravity")
            if (showUsageWarning) {
                Surface(
                    color = palette.mantle,
                    shape = RoundedCornerShape(10.dp),
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp).clickable(onClick = ::openSessionSheet),
                ) {
                    Text(usageWarning, Modifier.padding(12.dp), color = palette.danger, style = MaterialTheme.typography.bodyMedium)
                }
            }
            if (historyLoading || connecting || reconnecting) LinearProgressIndicator(Modifier.fillMaxWidth(), color = palette.accent, trackColor = palette.surface)
            var requestingOlder by remember(selected) { mutableStateOf(false) }
            fun loadEarlier() {
                if (!connected || !hasOlderHistory || historyLoading || olderHistoryLoading || requestingOlder) return
                // When index 0 ("history-top") is the first visible item, Compose would keep
                // "history-top" pinned at index 0 after prepending older items. Remember the
                // first visible content key so we restore the reading anchor after prepend.
                prependAnchorKey = if (scroll.firstVisibleItemIndex == 0) {
                    scroll.layoutInfo.visibleItemsInfo
                        .firstOrNull { it.key != "history-top" }
                        ?.key as? String
                        ?: displayItems.firstOrNull()?.key
                } else null
                allowAutoLoadEarlier = false
                requestingOlder = true
                onOlderHistory()
            }
            LaunchedEffect(selected, connected, hasOlderHistory, historyLoading, olderHistoryLoading, error, displayItems.size) {
                if (connected && hasOlderHistory && !historyLoading && !olderHistoryLoading && error.isBlank()) {
                    snapshotFlow {
                        shouldAutoLoadEarlier(
                            totalItemsCount = scroll.layoutInfo.totalItemsCount,
                            firstVisibleItemIndex = scroll.firstVisibleItemIndex,
                            displayItemsEmpty = displayItems.isEmpty(),
                            openAtLatest = openAtLatest,
                            followLatest = followLatest,
                            allowAutoLoadEarlier = allowAutoLoadEarlier,
                            requestingOlder = requestingOlder,
                        )
                    }.collect { nearTop -> if (nearTop) loadEarlier() }
                }
            }
            LaunchedEffect(olderHistoryLoading, displayItems.size, error, hasOlderHistory) {
                if (!olderHistoryLoading) {
                    val pendingAnchor = prependAnchorKey
                    prependAnchorKey = null
                    val target = if (error.isBlank() && scroll.firstVisibleItemIndex == 0) {
                        resolvePrependAnchorTarget(displayItems, pendingAnchor, hasOlderHistory)
                    } else null
                    if (target != null) {
                        autoScrolling = true
                        try {
                            scroll.scrollToItem(target)
                        } finally {
                            autoScrolling = false
                        }
                    }
                    withFrameNanos { }
                    requestingOlder = false
                }
            }
            LaunchedEffect(selected) {
                snapshotFlow {
                    if (autoScrolling) null else scroll.isScrollInProgress to scroll.canScrollForward
                }.collect { gesture ->
                    if (gesture?.first == true) {
                        followLatest = !gesture.second
                        allowAutoLoadEarlier = gesture.second
                    }
                }
            }
            LaunchedEffect(selected, historyLoading, olderHistoryLoading, requestingOlder) {
                if (historyLoading) {
                    openAtLatest = true
                    followLatest = true
                    allowAutoLoadEarlier = false
                    prependAnchorKey = null
                    return@LaunchedEffect
                }
                if (olderHistoryLoading || requestingOlder) return@LaunchedEffect
                snapshotFlow { Triple(scroll.layoutInfo, followLatest, scroll.isScrollInProgress) }
                    .distinctUntilChangedBy { (layout, following, scrolling) ->
                        Triple(
                            layout.totalItemsCount to layout.viewportSize,
                            layout.visibleItemsInfo.map { Triple(it.index, it.offset, it.size) },
                            following to scrolling,
                        )
                    }
                    .collect { (layout, following, scrolling) ->
                        if ((openAtLatest || following) && !scrolling && layout.totalItemsCount > 0 &&
                            (openAtLatest || scroll.canScrollForward)) {
                            autoScrolling = true
                            try {
                                scroll.scrollToItem(layout.totalItemsCount - 1)
                                openAtLatest = false
                            } finally {
                                autoScrolling = false
                            }
                        }
                    }
            }

            if (displayItems.isEmpty() && selectedDecisions.isEmpty() && !hasOlderHistory) {
                Column(Modifier.weight(1f).fillMaxWidth().observeQuickTap(::dismissComposerFocus).padding(32.dp), verticalArrangement = Arrangement.Center) {
                    Text("Your workspace.\nWithin reach.", style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.Medium)
                    Text(
                        if (selected.isBlank()) "Open a conversation from Sessions, or start a new chat." else "Ask $agentLabel to explore, build or fix something.",
                        color = palette.subtext,
                        style = MaterialTheme.typography.bodyLarge,
                        modifier = Modifier.padding(top = 16.dp),
                    )
                    if (selected.isBlank()) Button(
                        onClick = { openNewChat() },
                        enabled = canSwitch,
                        shape = RoundedCornerShape(10.dp),
                        colors = ButtonDefaults.buttonColors(containerColor = palette.accent, contentColor = palette.base),
                        modifier = Modifier.padding(top = 12.dp),
                    ) { Text("New chat") }
                }
            } else Box(Modifier.weight(1f).fillMaxWidth().observeQuickTap(::dismissComposerFocus)) {
                LazyColumn(
                    state = scroll,
                    modifier = Modifier.fillMaxSize(),
                    contentPadding = PaddingValues(horizontal = 18.dp, vertical = 16.dp),
                    verticalArrangement = Arrangement.spacedBy(14.dp),
                ) {
                    if (hasOlderHistory) {
                        item(key = "history-top") {
                            Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                                when {
                                    olderHistoryLoading -> Row(
                                        Modifier.padding(vertical = 4.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = palette.subtext)
                                        Text("Loading earlier messages…", color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                                    }
                                    error.isNotBlank() -> TextButton(enabled = connected && !historyLoading, onClick = ::loadEarlier) {
                                        Text("Retry loading earlier messages")
                                    }
                                    else -> TextButton(
                                        enabled = connected && !historyLoading && !requestingOlder,
                                        onClick = {
                                            followLatest = false
                                            openAtLatest = false
                                            loadEarlier()
                                        },
                                    ) {
                                        Text("Load earlier messages", color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                                    }
                                }
                            }
                        }
                    }
                    itemsIndexed(displayItems, key = { _, item -> item.key }) { _, item ->
                        when (item) {
                            is TranscriptDisplayItem.Entry -> {
                                val entry = item.entry
                                ChatTranscriptEntry(
                                    entry = entry,
                                    showWork = entry !== completedWork,
                                    loadAttachment = loadAttachment,
                                    onPreview = { preview = it },
                                    onEdit = if (entry.role == "You") ({
                                        if (prompt.isNotBlank() && prompt != entry.text) editing = entry.text else applyEdit(entry.text)
                                    }) else null,
                                    workspace = activeWorkspace,
                                    onOpenFile = ::openRemoteFile,
                                )
                            }
                            is TranscriptDisplayItem.DiffSummary -> {
                                TurnDiffSummaryCard(
                                    summary = item.summary,
                                    workspace = activeWorkspace,
                                    onOpenFile = { path -> openRemoteFile(resolveMarkdownFileTarget(path, activeWorkspace) ?: path) },
                                    onExpandDiff = {
                                        followLatest = false
                                        openAtLatest = false
                                    },
                                )
                            }
                        }
                    }
                    items(selectedDecisions, key = { "decision-${it.optString("decision_id")}" }) { decision ->
                        InlineDecisionCard(decision, decision.optString("decision_id") in answeringDecisionIds, connected) { onAnswer(decision, it) }
                    }
                    items(queuedQuestions, key = { it.getString("decision_id") }) { question ->
                        val canAnswer = connected && !historyLoading && !stopping && !steerSending && (!busy || activeTurnId.isNotBlank())
                        InlineDecisionCard(question, question.getString("decision_id") in answeringDecisionIds, canAnswer) { onAnswer(question, it) }
                    }
                    if (activePlan != null) {
                        item(key = "plan-review-${planKey(activePlan)}") {
                            PlanReviewCard(
                                enabled = connected && !historyLoading,
                                pending = planResponding,
                                antigravity = sessionCapabilities.replyAsPlan,
                            ) { onPlanAction(activePlan, it) }
                        }
                    }
                    item(key = "history-bottom") { Spacer(Modifier.height(1.dp)) }
                }
                ScrollToLatestButton(!historyLoading && !openAtLatest && !autoScrolling && scroll.canScrollForward) {
                    scope.launch {
                        if (autoScrolling) return@launch
                        autoScrolling = true
                        try {
                            scroll.returnToLatest()
                            followLatest = true
                            allowAutoLoadEarlier = false
                        } finally { autoScrolling = false }
                    }
                }
                val headerOffset = if (hasOlderHistory) 1 else 0
                if (selected.isNotBlank() && !historyLoading && !olderHistoryLoading && !openAtLatest && !followLatest && !autoScrolling && scroll.canScrollForward) {
                    val previousPrompt by remember(displayItems, scroll, headerOffset) {
                        derivedStateOf {
                            val first = (scroll.firstVisibleItemIndex - headerOffset).coerceIn(0, displayItems.size)
                            if ((displayItems.getOrNull(first) as? TranscriptDisplayItem.Entry)?.entry?.role == "You") null
                            else (first - 1 downTo 0).firstOrNull { (displayItems[it] as? TranscriptDisplayItem.Entry)?.entry?.role == "You" }
                        }
                    }
                    previousPrompt?.let { index ->
                        val entry = (displayItems[index] as TranscriptDisplayItem.Entry).entry
                        val previewText = entry.text.lineSequence().firstOrNull { it.isNotBlank() }?.trim()
                            ?: entry.attachments.firstOrNull()?.name ?: "Previous prompt"
                        Surface(
                            color = palette.mantle,
                            shape = RoundedCornerShape(10.dp),
                            border = BorderStroke(1.dp, palette.hairline),
                            shadowElevation = 4.dp,
                            modifier = Modifier.align(Alignment.TopCenter).fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
                        ) {
                            Row(
                                Modifier.fillMaxWidth().heightIn(min = 44.dp)
                                    .semantics { contentDescription = "Jump to previous prompt" }
                                    .clickable(role = Role.Button) { scroll.requestScrollToItem(index + headerOffset) }
                                    .padding(horizontal = 12.dp, vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Box(Modifier.rotate(180f)) { ChatGlyph(ChatIcon.Down, color = palette.accent) }
                                Text(previewText, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodySmall, color = palette.text)
                            }
                        }
                    }
                }
            }

            val running = busy && showWorkStatus
            val activeWork = latestPrompt?.takeIf { running && (it.status == "inProgress" || (activeTurnId.isNotBlank() && it.turnId == activeTurnId)) }
            val workAction = when {
                running && stopping -> "Stopping"
                running && executionPhase == ExecutionPhase.WAITING_SUBAGENTS ->
                    if (effectiveSubagents <= 1) "Waiting for subagent" else "Waiting for $effectiveSubagents subagents"
                running && executionPhase == ExecutionPhase.WAITING_DECISION -> "Waiting for approval"
                running -> {
                    val reasoning = if (activeWork != null) {
                        reasoningTimeline.drop(latestPromptIndex + 1).lastOrNull { it.role == "reasoning" }
                    } else {
                        activeTurnId.takeIf(String::isNotBlank)?.let { turnId ->
                            reasoningTimeline.lastOrNull { it.role == "reasoning" && it.turnId == turnId }
                        } ?: reasoningTimeline.lastOrNull {
                            it.role == "reasoning" && it.status == "inProgress" && (activeTurnId.isBlank() || it.turnId.isBlank() || it.turnId == activeTurnId)
                        }
                    }
                    reasoning?.let { reasoningLabel(it.summaryParts.lastOrNull { part -> part.isNotBlank() }.orEmpty().ifBlank { it.text }) }
                        .orEmpty().ifBlank { "Working" }
                }
                else -> null
            }
            val work = when {
                running -> {
                    val promptWork = activeWork?.let { promptEntry ->
                        reasoningTimeline.firstOrNull { it.role == "You" && it.turnId == promptEntry.turnId && it.startedAtMs != null } ?: promptEntry
                    }
                    val resolvedStart = activeTurnStartedAtMs ?: promptWork?.startedAtMs
                    (promptWork ?: ChatEntry(id = activeTurnId.ifBlank { "active-$selected" }, role = "You", status = "inProgress", turnId = activeTurnId))
                        .copy(status = "inProgress", startedAtMs = resolvedStart)
                }
                else -> completedWork
            }

            val codexModelLabel = models.firstOrNull { it.model == sessionModel }?.name?.ifBlank { null } ?: sessionModel
            val codexEffortLabel = effortDisplayLabel(sessionEffort.ifBlank { defaultEffort(sessionModel) })
            val agyEffortLabel = agyThinking?.let { effortDisplayLabel(it.current, it.currentLabel) }.orEmpty()

            PromptComposer(
                prompt = prompt,
                onChange = ::updatePrompt,
                busy = busy,
                model = if (usesOptionsModel) listOfNotNull(agyModelLabel.ifBlank { "Default model" }, agyEffortLabel.takeIf { it.isNotBlank() }).joinToString(" · ")
                else listOfNotNull(codexModelLabel.ifBlank { "Model" }, codexEffortLabel.takeIf { it.isNotBlank() }).joinToString(" · "),
                modelEnabled = connected && selected.isNotBlank() && (!usesOptionsModel || sessionCapabilities.sessionOptions),
                onModel = ::openModel,
                enabled = connected && !historyLoading && selected.isNotBlank() && (!busy || (activeTurnId.isNotBlank() && !stopping && sessionCapabilities.steer)) &&
                    !waitingToSendFiles && agyAttachmentWarning.isEmpty() &&
                    !steerSending && !attachmentWorking && !modeChanging && !permissionsWorking && !planResponding &&
                    (!usesSessionOptions || !(agyOptionsUncertain || agyModeRestoreRequired || (agyModesSupported && agyOptionsLoading))),
                attachments = if (attachmentsVisible) attachments else emptyList(),
                attachmentWorking = attachmentsEnabled && attachmentWorking,
                attachmentProgress = attachmentProgress,
                attachmentError = agyAttachmentWarning.ifEmpty { if (attachmentsVisible) attachmentError else "" },
                attachEnabled = attachmentsEnabled && connected && selected.isNotBlank() && !steerSending && !attachmentWorking,
                removeEnabled = connected && selected.isNotBlank() && !steerSending && !attachmentWorking,
                onPhotos = onPhotos,
                onPhoneFiles = onPhoneFiles,
                onRemoteFiles = onRemoteFiles,
                onRemove = onRemoveAttachment,
                loadAttachment = loadAttachment,
                onPreview = { preview = it },
                modelBrand = if (usesOptionsModel) modelBrand(agyModel?.current.orEmpty(), agyModelLabel)
                else modelBrand(sessionModel, models.firstOrNull { it.model == sessionModel }?.name.orEmpty()),
                modelColor = reasoningColor(if (usesOptionsModel) agyThinking?.current.orEmpty() else sessionEffort.ifBlank { defaultEffort(sessionModel) }),
                focus = focus,
                steerSending = steerSending,
                stopping = stopping,
                stopEnabled = connected && !historyLoading && busy,
                onStop = onStop,
                nativeCommands = nativeCommands,
                commandsLoading = commandsLoading,
                commandsStatus = commandsStatus,
                onRefreshCommands = onRefreshCommands,
                commandsAvailable = sessionCapabilities.supportsCommands,
                commandsEnabled = sessionCapabilities.supportsCommands && connected && selected.isNotBlank() && !historyLoading,
                draftKey = activeDraftThread,
                referenceCatalog = referenceCatalog,
                referencesLoading = referencesLoading,
                referenceStatus = referenceStatus,
                referencesAvailable = sessionCapabilities.references,
                referenceEnabled = sessionCapabilities.references && connected && selected.isNotBlank() && !historyLoading,
                chosenReferences = if (sessionCapabilities.references) chosenReferences else emptyList(),
                onRemoveReference = { updatePrompt(removeReferenceMarkers(prompt, it)) },
                onRefreshReferences = onRefreshReferences,
                workspaceFilesAvailable = sessionCapabilities.workspaceFiles && activeWorkspace.isNotBlank() && attachmentsEnabled,
                workspaceFiles = workspaceFiles,
                workspaceFilesLoading = workspaceFilesLoading,
                workspaceFilesStatus = workspaceFilesStatus,
                onQueryWorkspaceFiles = onQueryWorkspaceFiles,
                onAttachWorkspaceFile = onAttachWorkspaceFile,
                suggestionsEnabled = !sessionsOpen,
                mode = if (usesSessionOptions) agyMode?.current.orEmpty() else sessionStatus?.mode.orEmpty(),
                modeChanging = modeChanging,
                modeUncertain = modeUncertain,
                showMode = !usesSessionOptions && !usesNamedModes && sessionCapabilities.planMode,
                modeEnabled = sessionCapabilities.planMode && modeActionEnabled,
                agyModeControl = when {
                    showAgyModeControl -> ({
                        AntigravityModeButton(agyMode, agyOptionsLoading, agyModeChanging, agyModeNeedsAttention, connected) {
                            keyboard?.hide()
                            showAgyMode = true
                        }
                    })
                    usesNamedModes && selected.isNotBlank() -> ({
                        val palette = LocalModexPalette.current
                        val activeModeId = sessionStatus?.mode.orEmpty()
                        val label = when {
                            modeChanging -> "Changing agent…"
                            modeUncertain -> "Agent unknown · Refresh"
                            else -> primaryAgentLabel(sessionStatus, activeModeId)
                        }
                        val available = modeActionEnabled && !modeChanging
                        Row(
                            Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp)
                                .clickable(
                                    interactionSource = null, indication = null, enabled = available, role = Role.Button,
                                    onClick = {
                                        if (modeUncertain) {
                                            onSessionStatus()
                                        } else {
                                            keyboard?.hide()
                                            if (sessionStatus == null || sessionStatus.availableModes.isEmpty()) {
                                                onSessionStatus()
                                            }
                                            showOpenCodeMode = true
                                        }
                                    },
                                )
                                .padding(horizontal = 8.dp)
                                .semantics {
                                    stateDescription = when {
                                        modeChanging -> "Changing primary agent"
                                        modeUncertain -> "Primary agent unknown"
                                        activeModeId.isNotBlank() -> "Primary agent $label"
                                        else -> "Primary agent unavailable"
                                    }
                                },
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            if (modeChanging) CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = palette.subtext)
                            Text(
                                label,
                                style = MaterialTheme.typography.labelSmall,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                color = when {
                                    !available -> palette.subtext
                                    modeUncertain -> palette.danger
                                    activeModeId == "plan" -> palette.planAccent
                                    else -> palette.accent
                                },
                            )
                        }
                    })
                    else -> null
                },
                onMode = onSessionMode,
                onModeRefresh = onSessionStatus,
                work = work,
                workAction = workAction,
                agentCount = agents.takeIf { showAgentActivityButton(sessionCapabilities, it) }?.count { it.status in setOf("running", "pendingInit") },
                onAgentActivity = { keyboard?.hide(); showAgentActivity = true },
                agentLabel = agentLabel,
            ) {
                if (onSend(prompt, if (!sessionCapabilities.turnModelOverride) "" else sessionModel, if (!sessionCapabilities.turnModelOverride) "" else sessionEffort.ifBlank { defaultEffort(sessionModel) }, if (!sessionCapabilities.references) emptyList() else chosenReferences)) {
                    updatePrompt("")
                }
            }
        }

        if (sessionsOpen) {
            SessionsScreen(
                host = host,
                status = connectionStatus,
                connected = connected,
                canSwitch = canSwitch,
                selected = selected,
                threads = threads,
                titles = titles,
                runningThreads = runningThreads,
                actionThreads = actionThreads,
                decisions = decisions,
                archived = archived,
                onArchived = onArchived,
                hasMore = hasMore,
                error = error,
                threadListLoading = threadListLoading,
                threadListStatus = threadListStatus,
                threadWorkspaces = threadWorkspaces,
                threadAgents = threadAgents,
                chatAgents = chatAgents,
                registeredProjects = registeredProjects,
                projectMembership = projectMembership,
                projectStatus = projectStatus,
                backendCapabilities = backendCapabilities,
                attachmentWorking = attachmentWorking,
                search = search,
                onSearch = { search = it },
                agentFilter = agentFilter,
                onAgentFilter = { agentFilter = it },
                collapsedProjects = collapsedProjects,
                onToggleProject = { path ->
                    collapsedProjects = ArrayList(collapsedProjects).apply { if (path in this) remove(path) else add(path) }
                },
                onSelect = onSelect,
                onRefresh = onRefresh,
                onMore = onMore,
                onNewChat = ::openNewChat,
                onNewProject = onNewProject,
                actionProjects = actionProjects,
                onDeleteProject = { deletingProject = it },
                onSessionAction = ::sessionAction,
                onHome = onHome,
                onConnection = onConnection,
                onClose = { sessionsOpen = false },
            )
        }
    }

    if (showSessionSheet) {
        SessionConfigSheet(
            agentId = sessionAgent,
            agentLabel = agentLabel,
            host = host,
            connected = connected,
            connecting = connecting,
            selected = selected,
            modelLabel = if (usesOptionsModel) agyModelLabel.ifBlank { "Default" } else (models.firstOrNull { it.model == sessionModel }?.name?.ifBlank { null } ?: sessionModel),
            effortLabel = if (usesOptionsModel) agyThinking?.let { effortDisplayLabel(it.current, it.currentLabel) }.orEmpty() else effortDisplayLabel(sessionEffort.ifBlank { defaultEffort(sessionModel) }),
            modelEnabled = connected && selected.isNotBlank() && (!usesOptionsModel || sessionCapabilities.sessionOptions),
            onOpenModel = ::openModel,
            antigravity = usesSessionOptions,
            agyMode = agyMode,
            agyPendingMode = agyPendingMode,
            agyOptionsLoading = agyOptionsLoading,
            agyOptionsError = agyOptionsError,
            agyOptionsUncertain = agyOptionsUncertain,
            agyModeRestoreRequired = agyModeRestoreRequired,
            agyCanChange = agyOptionsCanChange,
            onSelectAgyMode = { value -> onSetAgyOption("mode", value) },
            onRefreshAgyOptions = onRefreshAgyOptions,
            showCodexMode = !usesSessionOptions && sessionCapabilities.planMode,
            codexMode = sessionStatus?.mode.orEmpty(),
            codexModeEnabled = sessionCapabilities.planMode && modeActionEnabled,
            codexModeUncertain = modeUncertain,
            onCodexMode = onSessionMode,
            showPermissions = sessionCapabilities.permissionProfiles,
            onOpenPermissions = { showSettings = true; onSessionPermissions("") },
            showGoal = sessionCapabilities.goals,
            onOpenGoal = { showGoal = true; onGoalRefresh() },
            showSessionStatus = sessionCapabilities.sessionStatus,
            status = sessionStatus,
            statusLoading = sessionStatusLoading,
            statusError = sessionStatusError,
            onRefreshStatus = onRefreshSessionStatus,
            onHome = onHome,
            onConnection = onConnection,
            onDisconnect = onDisconnect,
            onDismiss = { showSessionSheet = false },
        )
    }

    if (sessionCapabilities.goals && showGoal) GoalDialog(
        goal, goalLoading, goalWorking, goalUncertain, goalError, connected,
        onGoalRefresh, onGoalSet, onGoalClear,
    ) { showGoal = false }

    if (newChat) AlertDialog(
        onDismissRequest = { newChat = false }, title = { Text("New conversation") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                if (agentChoicesAvailable) {
                    Text("Agent", style = MaterialTheme.typography.labelLarge, color = palette.subtext)
                    Column(Modifier.selectableGroup()) {
                        chatAgents.forEach { agent ->
                            Row(
                                Modifier.fillMaxWidth().selectable(
                                    selected = newAgent == agent.id,
                                    enabled = agent.ready,
                                    role = Role.RadioButton,
                                    onClick = { newAgent = agent.id },
                                ).heightIn(min = 48.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                RadioButton(selected = newAgent == agent.id, onClick = null, enabled = agent.ready)
                                Spacer(Modifier.width(8.dp))
                                AgentLogo(agent.id, size = 18.dp, tint = if (agent.ready) palette.text else palette.subtext)
                                Spacer(Modifier.width(10.dp))
                                Column(Modifier.weight(1f)) {
                                    Text(agent.label, color = if (agent.ready) palette.text else palette.subtext)
                                    if (!agent.ready && agent.reason.isNotBlank()) Text(agent.reason, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                                }
                            }
                        }
                    }
                }
                val optionsOnlyNew = newChatCapabilities.sessionOptions && !newChatCapabilities.turnModelOverride
                val showStartOptions = optionsOnlyNew && newChatCapabilities.startOptions
                Text(
                    when {
                        optionsOnlyNew -> if (showStartOptions) "Uses your host’s ${newChatCapabilities.label} CLI." else "Uses ${newChatCapabilities.label}’s default model on your host."
                        newChatCapabilities.requiresStartModel -> "Uses ${newChatCapabilities.label} models available in the selected workspace."
                        else -> "Uses your host’s ${newChatCapabilities.label} provider."
                    },
                    color = palette.subtext,
                )
                if (backendCapabilities.projects) Box {
                    OutlinedButton(onClick = { projectMenu = true }, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(10.dp)) {
                        ChatGlyph(ChatIcon.Folder)
                        Text(registeredProjects.firstOrNull { it.id == newProjectId }?.name ?: newWorkspace.ifBlank { "Outside projects" }, Modifier.weight(1f).padding(horizontal = 8.dp), maxLines = 1, overflow = TextOverflow.Ellipsis)
                        ChatGlyph(ChatIcon.ChevronDown)
                    }
                    ModexDropdownMenu(expanded = projectMenu, onDismissRequest = { projectMenu = false }) {
                        DropdownMenuItem(text = { Text("Outside projects") }, leadingIcon = { ChatGlyph(ChatIcon.Folder) }, onClick = { newWorkspace = ""; newProjectId = ""; projectMenu = false })
                        registeredProjects.forEach { project ->
                            project.roots.forEach { root ->
                                DropdownMenuItem(
                                    text = { Column { Text(project.name); Text(root, style = MaterialTheme.typography.labelSmall, color = palette.subtext) } },
                                    leadingIcon = { ChatGlyph(ChatIcon.Folder) },
                                    onClick = { newWorkspace = root; newProjectId = project.id; projectMenu = false },
                                )
                            }
                        }
                    }
                }
                if (backendCapabilities.projects) Text(newWorkspace.ifBlank { "Outside projects" }, style = MaterialTheme.typography.labelSmall, color = palette.subtext)
                if (!optionsOnlyNew || showStartOptions) {
                    ModelPicker(newChatModels, newChatModelCatalogStatus, model, allowCustom = !optionsOnlyNew && newChatCapabilities.customModelInput) { model = it; newEffort = defaultEffort(it, newChatModels) }
                    if (!optionsOnlyNew || model.isNotBlank() || newChatModels.isNotEmpty()) {
                        ReasoningControl(newChatModels.firstOrNull { it.model == model }, newEffort) { newEffort = it }
                    }
                    if (newChatCapabilities.permissionProfiles) Column(Modifier.selectableGroup()) {
                        permissionModes.forEach { (mode, label) ->
                            Row(Modifier.fillMaxWidth().selectable(selected = permissionMode == mode, role = Role.RadioButton, onClick = { permissionMode = mode }).heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                                RadioButton(selected = permissionMode == mode, onClick = null)
                                Spacer(Modifier.width(12.dp))
                                Text(label)
                            }
                        }
                    }
                    if (newChatCapabilities.permissionProfiles) Text(
                        when (permissionMode) {
                            "full-access" -> "Unrestricted access with no command approval prompts."
                            "host-default" -> "Inherits your host configuration, which may allow full access."
                            else -> "Requests user approval when sandbox restrictions need to be lifted. Host policy may restrict this mode."
                        },
                        style = MaterialTheme.typography.bodySmall,
                        color = if (permissionMode == "full-access") MaterialTheme.colorScheme.error else palette.subtext,
                    )
                    if (showStartOptions && newChatCapabilities.sessionModes) {
                        Text("Execution mode", style = MaterialTheme.typography.labelLarge, color = palette.subtext)
                        Column(Modifier.selectableGroup()) {
                            antigravityStartModes.forEach { (mode, meta) ->
                                val (title, description) = meta
                                val selectedMode = agyStartMode == mode
                                Row(
                                    Modifier.fillMaxWidth().selectable(selected = selectedMode, role = Role.RadioButton, onClick = { agyStartMode = mode }).padding(vertical = 6.dp).heightIn(min = 48.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    RadioButton(selected = selectedMode, onClick = null)
                                    Spacer(Modifier.width(12.dp))
                                    Column {
                                        Text(title, color = if (selectedMode && mode == "plan") Mocha.Pink else palette.text)
                                        Text(description, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        },
        confirmButton = {
            val optionsOnlyNew = newChatCapabilities.sessionOptions && !newChatCapabilities.turnModelOverride
            val useStartOptions = optionsOnlyNew && newChatCapabilities.startOptions
            TextButton(
                enabled = canSwitch && (!backendCapabilities.agentDiscovery || chatAgents.any { it.id == newChatAgent && it.ready }) && (optionsOnlyNew || (model.isNotBlank() && validModelId(model))),
                onClick = {
                    onCreateWithAgent(
                        newChatAgent,
                        if (optionsOnlyNew && !useStartOptions) "" else model.trim(),
                        when {
                            useStartOptions && newChatCapabilities.sessionModes -> agyStartMode
                            newChatCapabilities.permissionProfiles -> permissionMode
                            else -> "host-default"
                        },
                        if (optionsOnlyNew && !useStartOptions) "" else newEffort,
                        if (backendCapabilities.projects) newWorkspace else "",
                        if (backendCapabilities.projects) newProjectId else "",
                    )
                    newChat = false; sessionsOpen = false
                },
            ) { Text("Create chat") }
        },
        dismissButton = { TextButton(onClick = { newChat = false }) { Text("Cancel") } },
    )
    if (sessionCapabilities.permissionProfiles && showSettings) SessionPermissionsDialog(
        status = sessionStatus,
        profiles = permissionProfiles,
        working = permissionsWorking,
        message = permissionsMessage,
        canApply = connected && !busy && !historyLoading && !modeChanging && selectedDecisions.isEmpty() && !planResponding,
        onRequest = onSessionPermissions,
        onClose = { showSettings = false },
    )
    val agyBlockedReason = when {
        agyModeRestoreRequired -> "Choose an execution mode first before changing model or effort."
        busy -> "Wait for the current turn to finish before changing model."
        selectedDecisions.isNotEmpty() -> "Answer the pending request before changing model."
        agyOptionsUncertain -> "Session settings need refresh before changing."
        else -> ""
    }
    if (showModel && usesOptionsModel && sessionCapabilities.sessionOptions) AntigravityOptionsDialog(
        agyOptions, agyOptionsLoading, agyOptionsError, agyOptionsCanChange && !agyModeRestoreRequired,
        onSetAgyOption, onRefreshAgyOptions, onClose = { showModel = false },
        blockedReason = agyBlockedReason,
        canRefresh = connected,
        showRefreshWhenBlocked = agyOptionsUncertain && !busy && !agyModeRestoreRequired && selectedDecisions.isEmpty(),
        pendingModel = agyPendingModel,
    )
    if (showAgyMode && agyModesSupported) AntigravityModeDialog(
        agyMode, agyOptionsLoading, agyOptionsError, agyOptionsUncertain, agyModeRestoreRequired,
        canChange = agyOptionsCanChange, canRefresh = connected,
        onSelect = { value -> onSetAgyOption("mode", value); showAgyMode = false },
        onRefresh = onRefreshAgyOptions, onClose = { showAgyMode = false },
    )
    if (showOpenCodeMode && usesNamedModes) {
        val palette = LocalModexPalette.current
        val modes = sessionStatus?.availableModes.orEmpty()
        val currentMode = sessionStatus?.mode.orEmpty()
        ModexBottomSheet(title = "Primary agent", onDismiss = { showOpenCodeMode = false }) {
            Column(
                Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                SheetGroupCard {
                    if (sessionStatusError.isNotBlank()) {
                        Text(sessionStatusError, Modifier.padding(14.dp), style = MaterialTheme.typography.bodySmall, color = palette.danger)
                    }
                    if (sessionStatusLoading) {
                        LinearProgressIndicator(Modifier.fillMaxWidth(), color = palette.accent, trackColor = palette.base)
                    }
                    if (modes.isEmpty()) {
                        if (!sessionStatusLoading) {
                            Text(
                                "No primary agents reported for this workspace yet.",
                                Modifier.padding(14.dp),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                        }
                    } else {
                        modes.forEachIndexed { idx, option ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            val isSelected = currentMode == option.id
                            val canSelect = modeActionEnabled && !isSelected
                            SheetActionRow(
                                title = option.label,
                                subtitle = option.subtitleText(),
                                enabled = canSelect || isSelected,
                                selected = isSelected,
                                accentColor = if (option.id == "plan") palette.planAccent else palette.accent,
                                onClick = {
                                    if (canSelect) {
                                        onSessionMode(option.id)
                                        showOpenCodeMode = false
                                    }
                                },
                            )
                        }
                    }
                    if (modes.isEmpty() || sessionStatusError.isNotBlank() || modeUncertain) {
                        HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            icon = ChatIcon.Refresh,
                            title = "Refresh agents",
                            enabled = connected && !sessionStatusLoading,
                            onClick = onRefreshSessionStatus,
                        )
                    }
                }
            }
        }
    }
    if (showModel && !usesOptionsModel) ModelSettingsDialog(
        onClose = { showModel = false },
        actions = {
            TextButton(
                enabled = modelInput.isNotBlank() && validModelId(modelInput),
                onClick = {
                    onModelChoice(modelInput.trim(), effortInput)
                    showModel = false
                },
            ) { Text("Use model") }
        },
        dismiss = { TextButton(onClick = { showModel = false }) { Text("Cancel") } },
    ) {
        ModelPicker(models, modelCatalogStatus, modelInput) { modelInput = it; effortInput = defaultEffort(it) }
        ReasoningControl(models.firstOrNull { it.model == modelInput.trim() }, effortInput) { effortInput = it }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PromptComposer(
    prompt: String, onChange: (String, PromptReference?) -> Unit, busy: Boolean, model: String, modelEnabled: Boolean, onModel: () -> Unit, enabled: Boolean,
    attachments: List<Attachment>, attachmentWorking: Boolean, attachmentProgress: String, attachmentError: String,
    attachEnabled: Boolean, removeEnabled: Boolean, onPhotos: () -> Unit, onPhoneFiles: () -> Unit, onRemoteFiles: () -> Unit, onRemove: (String) -> Unit,
    loadAttachment: suspend (Attachment) -> java.io.File, onPreview: (Attachment) -> Unit,
    modelBrand: ModelBrand, modelColor: Color, focus: FocusRequester, steerSending: Boolean, stopping: Boolean, stopEnabled: Boolean, onStop: () -> Unit,
    nativeCommands: List<NativeCommand>, commandsLoading: Boolean, commandsStatus: String, onRefreshCommands: () -> Unit,
    commandsAvailable: Boolean, commandsEnabled: Boolean,
    draftKey: String, referenceCatalog: ReferenceCatalog, referencesLoading: Boolean, referenceStatus: String,
    referencesAvailable: Boolean, referenceEnabled: Boolean, chosenReferences: List<PromptReference>,
    onRemoveReference: (PromptReference) -> Unit, onRefreshReferences: () -> Unit,
    workspaceFilesAvailable: Boolean, workspaceFiles: List<WorkspaceFile>, workspaceFilesLoading: Boolean,
    workspaceFilesStatus: String, onQueryWorkspaceFiles: (String) -> Unit, onAttachWorkspaceFile: (WorkspaceFile) -> Unit,
    suggestionsEnabled: Boolean, mode: String, modeChanging: Boolean, modeUncertain: Boolean, showMode: Boolean, modeEnabled: Boolean,
    agyModeControl: (@Composable () -> Unit)?,
    onMode: (String) -> Unit, onModeRefresh: () -> Unit, work: ChatEntry?, workAction: String?,
    agentCount: Int?, onAgentActivity: () -> Unit, agentLabel: String, onSend: () -> Unit,
) {
    val palette = LocalModexPalette.current
    var addSheetOpen by remember { mutableStateOf(false) }
    var editor by remember(draftKey) { mutableStateOf(TextFieldValue(prompt, TextRange(prompt.length))) }
    var fieldFocused by remember { mutableStateOf(false) }
    var dismissedAt by remember(draftKey) { mutableStateOf<Pair<String, Int>?>(null) }
    var dismissedSlash by remember(draftKey) { mutableStateOf<Pair<String, Int>?>(null) }
    var manualSlashMode by remember(draftKey) { mutableStateOf(SlashPickerMode.NONE) }
    var manualReferences by remember(draftKey) { mutableStateOf(false) }
    var voiceNotice by remember(draftKey) { mutableStateOf("") }

    LaunchedEffect(prompt, draftKey) {
        if (editor.text != prompt) editor = TextFieldValue(prompt, TextRange(prompt.length))
    }

    val voiceLauncher = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        if (result.resultCode == Activity.RESULT_OK) {
            val spoken = result.data?.getStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS)?.firstOrNull()?.trim().orEmpty()
            if (spoken.isNotBlank()) {
                voiceNotice = ""
                val next = if (editor.text.isBlank()) spoken else editor.text.trimEnd() + " " + spoken
                editor = TextFieldValue(next, TextRange(next.length))
                onChange(next, null)
                runCatching { focus.requestFocus() }
            }
        }
    }

    val atQuery = referenceQuery(editor.text, editor.selection.start, editor.selection.end)
    val slashQuery = if (commandsAvailable) nativeCommandQuery(editor.text, editor.selection.start, editor.selection.end) else null

    // If the user removes the leading `/`, reset manual Skills/Commands override so normal `/` returns to Commands only.
    LaunchedEffect(slashQuery) {
        if (slashQuery == null && manualSlashMode != SlashPickerMode.NONE) {
            manualSlashMode = SlashPickerMode.NONE
        }
    }

    val activeSlashMode = when {
        !suggestionsEnabled || !commandsEnabled -> SlashPickerMode.NONE
        slashQuery == null -> SlashPickerMode.NONE
        dismissedSlash == (editor.text to editor.selection.start) -> SlashPickerMode.NONE
        manualSlashMode != SlashPickerMode.NONE -> manualSlashMode
        fieldFocused -> SlashPickerMode.COMMANDS_ONLY // Direct `/` typing shows ONLY commands, never skills.
        else -> SlashPickerMode.NONE
    }
    val showCommandsPicker = activeSlashMode != SlashPickerMode.NONE

    val atActive = suggestionsEnabled && atQuery != null && dismissedAt != (editor.text to editor.selection.start) && (fieldFocused || manualReferences)
    val showWorkspacePicker = workspaceFilesAvailable && atActive && !showCommandsPicker
    val showReferencesPicker = !showWorkspacePicker && suggestionsEnabled && referenceEnabled && (manualReferences || (fieldFocused && atQuery != null && dismissedAt != (editor.text to editor.selection.start))) && !showCommandsPicker

    fun closeCommands() {
        manualSlashMode = SlashPickerMode.NONE
        dismissedSlash = editor.text to editor.selection.start
    }
    fun closeAt() {
        manualReferences = false
        dismissedAt = editor.text to editor.selection.start
    }
    LaunchedEffect(showCommandsPicker) {
        if (showCommandsPicker && nativeCommands.isEmpty() && !commandsLoading && commandsStatus.isEmpty()) {
            onRefreshCommands()
        }
    }
    LaunchedEffect(showWorkspacePicker, atQuery?.query) {
        if (showWorkspacePicker) {
            val queryText = atQuery?.query.orEmpty()
            if (queryText.isNotEmpty()) delay(140)
            onQueryWorkspaceFiles(queryText)
        }
    }
    LaunchedEffect(suggestionsEnabled, commandsEnabled) {
        if (!suggestionsEnabled || !commandsEnabled) manualSlashMode = SlashPickerMode.NONE
    }
    BackHandler(showCommandsPicker) { closeCommands() }
    BackHandler(showWorkspacePicker || showReferencesPicker) { closeAt() }

    fun changeEditor(value: TextFieldValue, reference: PromptReference? = null) {
        if (value.text != editor.text || value.selection != editor.selection) {
            dismissedAt = null
            dismissedSlash = null
            voiceNotice = ""
        }
        editor = value
        onChange(value.text, reference)
    }

    fun launchSlashPicker(mode: SlashPickerMode) {
        val (text, cursor) = spawnLeadingSlash(editor.text)
        manualSlashMode = mode
        dismissedSlash = null
        editor = TextFieldValue(text, TextRange(cursor))
        onChange(text, null)
        onRefreshCommands()
        runCatching { focus.requestFocus() }
    }

    fun launchAtMention() {
        val start = editor.selection.min
        val end = editor.selection.max
        val marker = (if (start > 0 && !editor.text[start - 1].isWhitespace()) " " else "") + "@"
        changeEditor(TextFieldValue(editor.text.replaceRange(start, end, marker), TextRange(start + marker.length)))
        runCatching { focus.requestFocus() }
    }

    val focusManager = LocalFocusManager.current
    val composerScope = rememberCoroutineScope()
    val context = LocalContext.current
    val haptic = LocalHapticFeedback.current
    val textToolbar = LocalTextToolbar.current
    val hasContent = prompt.isNotBlank() || attachments.isNotEmpty()
    val sendEnabled = enabled && hasContent
    val density = LocalDensity.current
    val keyboardVisible = WindowInsets.ime.getBottom(density) > 0
    val imeTargetVisible = WindowInsets.imeAnimationTarget.getBottom(density) > 0
    var hadKeyboard by remember(draftKey) { mutableStateOf(false) }
    LaunchedEffect(imeTargetVisible) {
        if (imeTargetVisible) {
            hadKeyboard = true
        } else if (hadKeyboard) {
            hadKeyboard = false
            if (fieldFocused && !showCommandsPicker && !showWorkspacePicker && !showReferencesPicker) {
                focusManager.clearFocus()
            }
        }
    }
    LaunchedEffect(editor.selection, fieldFocused) {
        if (editor.selection.collapsed || !fieldFocused) {
            if (textToolbar.status == TextToolbarStatus.Shown) textToolbar.hide()
        }
    }
    val imeClosing = hadKeyboard && !imeTargetVisible
    val expanded = (fieldFocused && !imeClosing) || imeTargetVisible || attachments.isNotEmpty() || chosenReferences.isNotEmpty() || showCommandsPicker || showWorkspacePicker || showReferencesPicker || attachmentWorking || attachmentError.isNotEmpty()
    val control = modeControl(mode, modeUncertain, modeChanging)
    val modeColor = if (mode == "plan") palette.planAccent else palette.accent
    var textLayout by remember(draftKey) { mutableStateOf<TextLayoutResult?>(null) }
    var textCoords by remember(draftKey) { mutableStateOf<LayoutCoordinates?>(null) }
    val currentEditor by rememberUpdatedState(editor)
    val currentTextLayout by rememberUpdatedState(textLayout)
    val currentTextCoords by rememberUpdatedState(textCoords)
    fun showWordSelectionMenu(snapshot: TextFieldValue, range: TextRange, layout: TextLayoutResult) {
        val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
        val origin = currentTextCoords?.positionInRoot() ?: Offset.Zero
        val startBox = layout.getBoundingBox(range.start.coerceIn(0, (snapshot.text.length - 1).coerceAtLeast(0)))
        val endBox = layout.getBoundingBox((range.end - 1).coerceIn(0, (snapshot.text.length - 1).coerceAtLeast(0)))
        val rect = Rect(
            left = origin.x + minOf(startBox.left, endBox.left),
            top = origin.y + minOf(startBox.top, endBox.top),
            right = origin.x + maxOf(startBox.right, endBox.right),
            bottom = origin.y + maxOf(startBox.bottom, endBox.bottom),
        )
        textToolbar.showMenu(
            rect = rect,
            onCopyRequested = {
                val cur = currentEditor
                if (!cur.selection.collapsed) {
                    clipboard.setPrimaryClip(ClipData.newPlainText("Prompt", cur.text.substring(cur.selection.min, cur.selection.max)))
                }
                textToolbar.hide()
            },
            onCutRequested = {
                val cur = currentEditor
                if (!cur.selection.collapsed) {
                    val start = cur.selection.min
                    val end = cur.selection.max
                    clipboard.setPrimaryClip(ClipData.newPlainText("Prompt", cur.text.substring(start, end)))
                    val nextText = cur.text.removeRange(start, end)
                    changeEditor(TextFieldValue(nextText, TextRange(start)))
                }
                textToolbar.hide()
            },
            onPasteRequested = {
                val clipText = clipboard.primaryClip?.getItemAt(0)?.coerceToText(context)?.toString().orEmpty()
                if (clipText.isNotEmpty()) {
                    val cur = currentEditor
                    val start = cur.selection.min
                    val end = cur.selection.max
                    val nextText = cur.text.replaceRange(start, end, clipText)
                    changeEditor(TextFieldValue(nextText, TextRange(start + clipText.length)))
                }
                textToolbar.hide()
            },
            onSelectAllRequested = {
                val cur = currentEditor
                changeEditor(cur.copy(selection = TextRange(0, cur.text.length)))
            },
        )
    }

    Column(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, bottom = 10.dp)) {
        // Mode + Worked timer (kept at bottom for long tasks) + Agent activity row
        if (showMode || agyModeControl != null || work != null || agentCount != null) {
            Row(Modifier.fillMaxWidth().padding(end = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                agyModeControl?.invoke()
                val modeAvailable = modeEnabled && control.enabled
                if (showMode) Row(
                    Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp)
                        .clickable(
                            interactionSource = null, indication = null, enabled = modeAvailable, role = Role.Button,
                            onClick = { if (control.refresh) onModeRefresh() else onMode(control.target) },
                        )
                        .padding(horizontal = 8.dp)
                        .semantics { stateDescription = if (mode == "plan") "Plan mode enabled" else if (mode == "default") "Default mode enabled" else "Mode unavailable" },
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    if (modeChanging) CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = palette.subtext)
                    Text(
                        control.label,
                        style = MaterialTheme.typography.labelSmall,
                        color = if (!modeAvailable) palette.subtext else if (control.refresh) palette.danger else modeColor,
                    )
                }
                if (work != null) Box(Modifier.weight(1f).padding(start = 8.dp), contentAlignment = Alignment.CenterEnd) {
                    WorkTimer(work, workAction)
                } else if (agentCount != null) {
                    Spacer(Modifier.weight(1f))
                }
                if (agentCount != null) {
                    Spacer(Modifier.width(8.dp))
                    AgentActivityButton(agentCount, onAgentActivity)
                }
            }
        }

        // Inline popovers right above the composer pill
        if (showCommandsPicker) {
            Box(Modifier.weight(1f, fill = false)) {
                NativeCommandPicker(
                    commands = nativeCommands,
                    mode = activeSlashMode,
                    loading = commandsLoading,
                    status = commandsStatus,
                    onRefresh = onRefreshCommands,
                    onDismiss = ::closeCommands,
                    onSelect = { command ->
                        val text = insertNativeCommand(editor.text, command.name)
                        manualSlashMode = SlashPickerMode.NONE
                        changeEditor(TextFieldValue(text, TextRange(text.length)))
                        runCatching { focus.requestFocus() }
                    },
                    inlineQuery = slashQuery.orEmpty(),
                )
            }
        }
        if (showWorkspacePicker && atQuery != null) {
            Box(Modifier.weight(1f, fill = false)) {
                WorkspaceFilePicker(
                    files = workspaceFiles,
                    loading = workspaceFilesLoading,
                    status = workspaceFilesStatus,
                    query = atQuery.query,
                    references = if (referencesAvailable) referenceCatalog.entries else emptyList(),
                    onRefresh = { onQueryWorkspaceFiles(atQuery.query) },
                    onDismiss = ::closeAt,
                    onSelectFile = { file ->
                        onAttachWorkspaceFile(file)
                        val (text, cursor) = insertWorkspaceFileMention(editor.text, atQuery, file.relative)
                        changeEditor(TextFieldValue(text, TextRange(cursor.coerceAtMost(text.length))))
                        runCatching { focus.requestFocus() }
                    },
                    onSelectReference = if (referencesAvailable) ({ reference ->
                        val (text, cursor) = insertReference(editor.text, atQuery, reference)
                        manualReferences = false
                        changeEditor(TextFieldValue(text, TextRange(cursor.coerceAtMost(text.length))), reference)
                        runCatching { focus.requestFocus() }
                    }) else null,
                )
            }
        }
        if (showReferencesPicker) {
            Box(Modifier.weight(1f, fill = false).padding(bottom = 8.dp)) {
                ReferencePicker(
                    referenceCatalog, atQuery?.query.orEmpty(), referencesLoading, referenceStatus, chosenReferences, onRefreshReferences,
                    onDismiss = ::closeAt,
                    onSelect = { reference ->
                        val range = atQuery ?: ReferenceQuery(editor.selection.min, editor.selection.max, "")
                        val (text, cursor) = insertReference(editor.text, range, reference)
                        manualReferences = false
                        changeEditor(TextFieldValue(text, TextRange(cursor)), reference)
                        runCatching { focus.requestFocus() }
                    },
                )
            }
        }

        // 2-state pill composer with ONE persistent BasicTextField (never unmounted on expand)
        // and a single compact circular right action button (Send / Stop / Voice).
        val triggerVoice: () -> Unit = {
            val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH).apply {
                putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
                putExtra(RecognizerIntent.EXTRA_PROMPT, "Speak your prompt")
            }
            runCatching { voiceLauncher.launch(intent) }
                .onFailure { voiceNotice = "Voice input is unavailable on this device." }
        }
        val composerCorner by animateDpAsState(if (expanded) 18.dp else 26.dp, tween(220, easing = FastOutSlowInEasing), label = "composerCorner")
        Surface(
            shape = RoundedCornerShape(composerCorner),
            color = palette.mantle,
            border = BorderStroke(1.dp, if (fieldFocused) palette.accent.copy(alpha = 0.45f) else palette.hairline),
            modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Message input container" },
        ) {
            Column(
                Modifier.fillMaxWidth().padding(
                    start = if (expanded) 12.dp else 6.dp,
                    end = if (expanded) 8.dp else 6.dp,
                    top = if (expanded) 8.dp else 4.dp,
                    bottom = if (expanded) 6.dp else 4.dp,
                ),
                verticalArrangement = Arrangement.spacedBy(if (expanded) 6.dp else 0.dp),
            ) {
                if (expanded && chosenReferences.isNotEmpty()) Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    chosenReferences.forEach { reference ->
                        InputChip(
                            selected = true,
                            colors = InputChipDefaults.inputChipColors(selectedContainerColor = palette.surface, selectedLabelColor = palette.accent, selectedLeadingIconColor = palette.accent, selectedTrailingIconColor = palette.subtext),
                            shape = RoundedCornerShape(8.dp),
                            onClick = { onRemoveReference(reference) },
                            label = { Text(reference.marker, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                            leadingIcon = { ChatGlyph(if (reference.kind == "plugin") ChatIcon.Plugin else ChatIcon.Skill) },
                            trailingIcon = { ChatGlyph(ChatIcon.Close) },
                            modifier = Modifier.heightIn(min = 40.dp).widthIn(max = 260.dp).semantics { contentDescription = "Remove ${reference.kind} ${reference.name}" },
                        )
                    }
                }
                if (expanded && attachments.isNotEmpty() && !showReferencesPicker && !showWorkspacePicker) Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    attachments.forEach { file ->
                        if (keyboardVisible) InputChip(
                            selected = false,
                            onClick = { onPreview(file) },
                            label = { Text(file.name, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                            leadingIcon = { ChatGlyph(if (file.kind == "image") ChatIcon.Image else ChatIcon.File) },
                            trailingIcon = { if (removeEnabled) IconButton(onClick = { onRemove(file.path) }) { ChatGlyph(ChatIcon.Close, "Remove ${file.name}") } },
                            modifier = Modifier.heightIn(min = 44.dp).widthIn(max = 260.dp),
                            shape = RoundedCornerShape(8.dp),
                        ) else AttachmentTile(file, loadAttachment, { onPreview(file) }, if (removeEnabled) ({ onRemove(file.path) }) else null)
                    }
                }
                if (expanded && attachmentWorking) Row(verticalAlignment = Alignment.CenterVertically) {
                    CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = palette.accent)
                    Text(attachmentProgress, Modifier.padding(start = 8.dp), style = MaterialTheme.typography.labelSmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                if (expanded && attachmentError.isNotEmpty()) Text(attachmentError, style = MaterialTheme.typography.bodySmall, color = palette.danger)
                if (voiceNotice.isNotEmpty()) Text(voiceNotice, style = MaterialTheme.typography.bodySmall, color = palette.subtext)

                // Single persistent Box with BasicTextField ALWAYS at child index 0 so expanding
                // never unmounts, reparents, or shifts the text field's slot/focus node.
                Box(Modifier.fillMaxWidth()) {
                    BasicTextField(
                        value = editor,
                        onValueChange = { changeEditor(it) },
                        onTextLayout = { textLayout = it },
                        textStyle = MaterialTheme.typography.bodyLarge.copy(color = palette.text),
                        cursorBrush = SolidColor(palette.accent),
                        maxLines = if (expanded) 6 else 2,
                        modifier = Modifier.fillMaxWidth()
                            .padding(
                                start = if (expanded) 0.dp else 48.dp,
                                end = if (expanded) 0.dp else 50.dp,
                            )
                            .focusRequester(focus)
                            .onFocusChanged { fieldFocused = it.isFocused }
                            .heightIn(min = 44.dp)
                            .semantics { contentDescription = "Message $agentLabel" },
                        decorationBox = { inner ->
                            Box(
                                Modifier.fillMaxWidth()
                                    .padding(vertical = if (expanded) 6.dp else 10.dp)
                                    .onGloballyPositioned { textCoords = it }
                                    .pointerInput(draftKey) {
                                        var lastTapTime = 0L
                                        var lastTapPos = Offset.Zero
                                        awaitEachGesture {
                                            val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
                                            val downPos = down.position
                                            val downTime = down.uptimeMillis
                                            var moved = false
                                            var upChange: PointerInputChange? = null
                                            var multiTouch = false
                                            while (true) {
                                                val event = awaitPointerEvent(PointerEventPass.Initial)
                                                if (event.changes.size > 1) multiTouch = true
                                                val change = event.changes.firstOrNull { it.id == down.id }
                                                if (change != null) {
                                                    if ((change.position - downPos).getDistance() > viewConfiguration.touchSlop) {
                                                        moved = true
                                                    }
                                                    if (!change.pressed) {
                                                        upChange = change
                                                    }
                                                }
                                                if (event.changes.none { it.pressed }) break
                                            }
                                            val up = upChange ?: return@awaitEachGesture
                                            val upTime = up.uptimeMillis
                                            if (moved || multiTouch || (upTime - downTime) > 280L) {
                                                lastTapTime = 0L
                                                return@awaitEachGesture
                                            }
                                            val isDoubleTap = lastTapTime > 0L &&
                                                (upTime - lastTapTime) <= viewConfiguration.doubleTapTimeoutMillis &&
                                                (up.position - lastTapPos).getDistance() <= viewConfiguration.touchSlop * 2.5f
                                            if (isDoubleTap) {
                                                val layout = currentTextLayout
                                                val snapshot = currentEditor
                                                if (layout != null && snapshot.text.isNotEmpty()) {
                                                    val offset = layout.getOffsetForPosition(up.position)
                                                    val range = wordRangeAt(snapshot.text, offset)
                                                    if (!range.collapsed) {
                                                        up.consume()
                                                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                                        val updated = snapshot.copy(selection = range)
                                                        changeEditor(updated)
                                                        runCatching { focus.requestFocus() }
                                                        composerScope.launch {
                                                            withFrameNanos { }
                                                            val latest = currentEditor
                                                            val latestLayout = currentTextLayout
                                                            if (!latest.selection.collapsed && latestLayout != null) {
                                                                showWordSelectionMenu(latest, latest.selection, latestLayout)
                                                            }
                                                        }
                                                    }
                                                }
                                                lastTapTime = 0L
                                            } else {
                                                lastTapTime = upTime
                                                lastTapPos = up.position
                                            }
                                        }
                                    },
                                contentAlignment = Alignment.CenterStart,
                            ) {
                                if (prompt.isEmpty()) Text("Ask anything", color = palette.subtext, style = MaterialTheme.typography.bodyLarge)
                                inner()
                            }
                        },
                    )
                    if (!expanded) {
                        IconButton(
                            onClick = { addSheetOpen = true },
                            enabled = attachEnabled || commandsEnabled || referenceEnabled,
                            modifier = Modifier.align(Alignment.CenterStart).size(44.dp),
                        ) {
                            ChatGlyph(ChatIcon.Attach, "Attach files", color = palette.text)
                        }
                        Box(Modifier.align(Alignment.CenterEnd)) {
                            ComposerPrimaryCircleButton(
                                hasContent = hasContent,
                                busy = busy,
                                sendEnabled = sendEnabled,
                                steerSending = steerSending,
                                stopping = stopping,
                                stopEnabled = stopEnabled,
                                modeColor = modeColor,
                                onSend = onSend,
                                onStop = onStop,
                                onVoice = triggerVoice,
                            )
                        }
                    }
                }

                AnimatedVisibility(
                    visible = expanded,
                    enter = expandVertically(animationSpec = tween(220, easing = FastOutSlowInEasing), expandFrom = Alignment.Top) + fadeIn(tween(160)),
                    exit = shrinkVertically(animationSpec = tween(220, easing = FastOutSlowInEasing), shrinkTowards = Alignment.Top) + fadeOut(tween(140)),
                ) {
                    Row(
                        Modifier.fillMaxWidth().then(if (!expanded) Modifier.clearAndSetSemantics {} else Modifier),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Surface(
                            onClick = { addSheetOpen = true },
                            enabled = expanded && (attachEnabled || commandsEnabled || referenceEnabled),
                            color = palette.surface,
                            shape = CircleShape,
                            modifier = Modifier.size(38.dp).semantics { contentDescription = "Attach files" },
                        ) {
                            Box(contentAlignment = Alignment.Center) {
                                ChatGlyph(ChatIcon.Attach, color = palette.text)
                            }
                        }
                        Box(Modifier.weight(1f), contentAlignment = Alignment.CenterStart) {
                            Surface(
                                onClick = onModel,
                                enabled = expanded && modelEnabled,
                                color = palette.surface,
                                shape = RoundedCornerShape(18.dp),
                                modifier = Modifier.heightIn(min = 38.dp).semantics { contentDescription = "Choose model" },
                            ) {
                                Row(
                                    Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    ModelLogo(modelBrand)
                                    Text(
                                        model,
                                        color = modelColor,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        style = MaterialTheme.typography.labelMedium,
                                        modifier = Modifier.weight(1f, fill = false),
                                    )
                                    ChatGlyph(ChatIcon.ChevronDown, color = palette.subtext)
                                }
                            }
                        }
                        ComposerPrimaryCircleButton(
                            hasContent = hasContent,
                            busy = busy,
                            sendEnabled = expanded && sendEnabled,
                            steerSending = steerSending,
                            stopping = stopping,
                            stopEnabled = expanded && stopEnabled,
                            modeColor = modeColor,
                            onSend = onSend,
                            onStop = onStop,
                            onVoice = triggerVoice,
                        )
                    }
                }
            }
        }
    }

    if (addSheetOpen) {
        AddToMessageSheet(
            attachEnabled = attachEnabled,
            workspaceFilesEnabled = workspaceFilesAvailable,
            commandsAvailable = commandsAvailable,
            commandsEnabled = commandsEnabled,
            referencesAvailable = referencesAvailable,
            referenceEnabled = referenceEnabled,
            onPhotos = onPhotos,
            onPhoneFiles = onPhoneFiles,
            onRemoteFiles = onRemoteFiles,
            onWorkspaceFile = ::launchAtMention,
            onSkills = {
                if (commandsAvailable) launchSlashPicker(SlashPickerMode.SKILLS_ONLY)
                else if (referencesAvailable) {
                    manualReferences = true
                    onRefreshReferences()
                    runCatching { focus.requestFocus() }
                }
            },
            onCommands = { launchSlashPicker(SlashPickerMode.COMMANDS_ONLY) },
            onDismiss = { addSheetOpen = false },
        )
    }
}

/**
 * Single compact circular action button on the right of the composer:
 * - Has prompt text or attachments -> Send (↑) in accent/plan pink color (even while busy for follow-up/steer)
 * - Busy with empty prompt -> Stop/Pause in red
 * - Idle with empty prompt -> Voice mic
 */
@Composable
private fun ComposerPrimaryCircleButton(
    hasContent: Boolean,
    busy: Boolean,
    sendEnabled: Boolean,
    steerSending: Boolean,
    stopping: Boolean,
    stopEnabled: Boolean,
    modeColor: Color,
    onSend: () -> Unit,
    onStop: () -> Unit,
    onVoice: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val (description, containerColor, contentColor, enabled, onClick) = when {
        hasContent -> arrayOf(
            if (busy) "Send follow-up" else "Send message",
            if (sendEnabled) modeColor else palette.surface,
            if (sendEnabled) palette.base else palette.subtext,
            sendEnabled,
            onSend,
        )
        busy -> arrayOf(
            "Stop response",
            if (stopEnabled && !stopping) palette.danger else palette.danger.copy(alpha = 0.7f),
            palette.base,
            stopEnabled && !stopping,
            onStop,
        )
        else -> arrayOf(
            "Voice input",
            palette.surface,
            palette.text,
            true,
            onVoice,
        )
    }
    @Suppress("UNCHECKED_CAST")
    Box(
        Modifier.size(48.dp)
            .clickable(enabled = enabled as Boolean, role = Role.Button, onClick = onClick as () -> Unit)
            .semantics { contentDescription = description as String },
        contentAlignment = Alignment.Center,
    ) {
        Surface(
            color = containerColor as Color,
            contentColor = contentColor as Color,
            shape = CircleShape,
            modifier = Modifier.size(40.dp),
        ) {
            Box(contentAlignment = Alignment.Center) {
                when {
                    hasContent && steerSending -> CircularProgressIndicator(
                        Modifier.size(18.dp).semantics { contentDescription = "Sending follow-up" },
                        strokeWidth = 2.dp,
                        color = palette.base,
                    )
                    hasContent -> ChatGlyph(ChatIcon.Send)
                    busy && stopping -> CircularProgressIndicator(
                        Modifier.size(18.dp).semantics { contentDescription = "Stopping" },
                        strokeWidth = 2.dp,
                        color = palette.base,
                    )
                    busy -> ChatGlyph(ChatIcon.Stop)
                    else -> ChatGlyph(ChatIcon.Mic)
                }
            }
        }
    }
}

internal fun wordRangeAt(text: String, offset: Int): TextRange {
    if (text.isEmpty()) return TextRange.Zero
    val clamped = offset.coerceIn(0, text.length)
    fun isWordChar(c: Char) = c.isLetterOrDigit() || c == '_'
    val index = when {
        clamped < text.length && isWordChar(text[clamped]) -> clamped
        clamped > 0 && isWordChar(text[clamped - 1]) -> clamped - 1
        clamped < text.length && !text[clamped].isWhitespace() -> clamped
        clamped > 0 && !text[clamped - 1].isWhitespace() -> clamped - 1
        else -> return TextRange(clamped, clamped)
    }
    val matchWord = isWordChar(text[index])
    var start = index
    while (start > 0 && if (matchWord) isWordChar(text[start - 1]) else (!text[start - 1].isWhitespace() && !isWordChar(text[start - 1]))) {
        start--
    }
    var end = index + 1
    while (end < text.length && if (matchWord) isWordChar(text[end]) else (!text[end].isWhitespace() && !isWordChar(text[end]))) {
        end++
    }
    return TextRange(start, end)
}

private fun Modifier.observeQuickTap(onTap: () -> Unit): Modifier = pointerInput(onTap) {
    awaitEachGesture {
        val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
        val downPos = down.position
        val downTime = down.uptimeMillis
        var moved = false
        var multiTouch = false
        var upTime = downTime
        while (true) {
            val event = awaitPointerEvent(PointerEventPass.Initial)
            if (event.changes.size > 1) multiTouch = true
            val change = event.changes.firstOrNull { it.id == down.id }
            if (change != null) {
                if ((change.position - downPos).getDistance() > viewConfiguration.touchSlop) {
                    moved = true
                }
                if (!change.pressed) {
                    upTime = change.uptimeMillis
                }
            }
            if (event.changes.none { it.pressed }) break
        }
        if (!moved && !multiTouch && (upTime - downTime) <= 280L) {
            onTap()
        }
    }
}
