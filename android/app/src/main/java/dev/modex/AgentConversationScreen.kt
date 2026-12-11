package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import kotlinx.coroutines.flow.distinctUntilChangedBy
import java.io.File
import kotlinx.coroutines.launch

@Composable
internal fun AgentConversationScreen(
    host: String,
    conversation: AgentConversation,
    agent: AgentTimeline,
    onHistory: (Boolean) -> Unit,
    loadAttachment: suspend (Attachment) -> File,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    var preview by rememberSaveable(host, agent.id, saver = AttachmentPreviewStateSaver) { mutableStateOf<Attachment?>(null) }
    val timeline = remember(conversation.messages) {
        thinkingTimeline(conversation.messages).filterNot { it.role == "agent_activity" }
    }
    val effectiveStatus = if (conversation.busy) "running" else agent.status
    val statusColor = when (effectiveStatus) {
        "running", "pendingInit" -> palette.accent
        "completed", "invocationCompleted" -> palette.success
        "errored", "notFound" -> palette.danger
        else -> palette.subtext
    }
    Dialog(
        onDismissRequest = conversation::close,
        properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false),
    ) {
        Surface(Modifier.fillMaxSize(), color = palette.base) {
            Column(Modifier.fillMaxSize().safeDrawingPadding()) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .heightIn(min = 52.dp)
                        .padding(horizontal = 8.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    val backDesc = if (conversation.isOrchestratorStep) {
                        tr("Back to Orchestrator", "Quay lại Điều phối")
                    } else {
                        tr("Back to agents", "Quay lại danh sách agent")
                    }
                    val backInteraction = remember { MutableInteractionSource() }
                    val backPressed by backInteraction.collectIsPressedAsState()
                    Box(
                        Modifier
                            .size(48.dp)
                            .clip(CircleShape)
                            .clickable(
                                interactionSource = backInteraction,
                                indication = null,
                                role = Role.Button,
                                onClick = conversation::close,
                            )
                            .semantics { contentDescription = backDesc },
                        contentAlignment = Alignment.Center,
                    ) {
                        Surface(
                            color = if (backPressed) pressedContainerColor(palette.surface, palette) else palette.surface,
                            shape = CircleShape,
                            modifier = Modifier.size(40.dp),
                        ) {
                            Box(contentAlignment = Alignment.Center) {
                                ChatGlyph(ChatIcon.Back, color = palette.text)
                            }
                        }
                    }
                    if (conversation.agentRuntimeId.isNotBlank()) {
                        AgentLogo(conversation.agentRuntimeId, size = 18.dp)
                    }
                    Column(Modifier.weight(1f).padding(horizontal = 6.dp)) {
                        Text(
                            agent.label,
                            Modifier.semantics { heading() },
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Box(Modifier.size(7.dp).clip(CircleShape).background(statusColor))
                            Text(
                                agentStatusLabel(effectiveStatus, LocalAppLanguage.current),
                                style = MaterialTheme.typography.labelSmall,
                                color = statusColor,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    Surface(
                        color = palette.mantle,
                        shape = RoundedCornerShape(8.dp),
                        border = BorderStroke(0.5.dp, palette.hairline),
                        modifier = Modifier.padding(end = 6.dp),
                    ) {
                        Text(
                            tr("Read only", "Chỉ đọc"),
                            Modifier.padding(horizontal = 8.dp, vertical = 4.dp),
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                        )
                    }
                }
                HorizontalDivider(color = palette.hairline)
                val scroll = rememberLazyListState()
                val scope = rememberCoroutineScope()
                var openAtLatest by remember(agent.id) { mutableStateOf(true) }
                var following by remember(agent.id) { mutableStateOf(true) }
                var autoScrolling by remember(agent.id) { mutableStateOf(false) }
                LaunchedEffect(agent.id) {
                    snapshotFlow { if (autoScrolling) null else scroll.isScrollInProgress to scroll.canScrollForward }.collect {
                        if (it?.first == true) following = !it.second
                    }
                }
                LaunchedEffect(agent.id) {
                    snapshotFlow { Triple(scroll.layoutInfo, following, scroll.isScrollInProgress) }
                        .distinctUntilChangedBy { (layout, follow, scrolling) ->
                            Triple(
                                layout.totalItemsCount to layout.viewportSize,
                                layout.visibleItemsInfo.map { Triple(it.index, it.offset, it.size) },
                                follow to scrolling,
                            )
                        }
                        .collect { (layout, follow, scrolling) ->
                            if ((openAtLatest || follow) && !scrolling && layout.totalItemsCount > 0 &&
                                (openAtLatest || scroll.canScrollForward)
                            ) {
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
                if (timeline.isEmpty() && conversation.loading) {
                    Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator(Modifier.size(24.dp), strokeWidth = 2.dp, color = palette.accent)
                    }
                } else Box(Modifier.weight(1f).fillMaxWidth()) {
                    val historyDesc = tr("Agent conversation history", "Lịch sử trò chuyện của agent")
                    LazyColumn(
                        state = scroll,
                        modifier = Modifier.fillMaxSize().semantics { contentDescription = historyDesc },
                        contentPadding = PaddingValues(horizontal = 20.dp, vertical = 16.dp),
                        verticalArrangement = Arrangement.spacedBy(16.dp),
                    ) {
                        if (conversation.cursor.isNotBlank()) item(key = "agent-older") {
                            TextButton(onClick = { following = false; onHistory(true) }, enabled = !conversation.loading) {
                                Text(if (conversation.loading) tr("Loading earlier activity…", "Đang tải hoạt động cũ hơn…") else tr("Load earlier activity", "Tải hoạt động cũ hơn"))
                            }
                        }
                        if (timeline.isEmpty()) item(key = "agent-empty") {
                            Text(tr("No activity yet", "Chưa có hoạt động nào"), color = palette.subtext)
                        }
                        itemsIndexed(timeline, key = { index, entry ->
                            if (entry.id.isBlank()) "legacy-$index" else "${entry.turnId}/${entry.role}/${entry.id}"
                        }) { _, entry ->
                            if (entry.role == "reasoning") {
                                val summary = reasoningLabel(entry.summaryParts.lastOrNull { it.isNotBlank() } ?: entry.text)
                                if (summary.isNotBlank()) Text(summary, color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                            } else {
                                ChatTranscriptEntry(
                                    entry = entry,
                                    showWork = true,
                                    loadAttachment = loadAttachment,
                                    onPreview = { preview = it },
                                    workspace = conversation.fileWorkspace.ifBlank { conversation.workspace },
                                    onOpenFile = { path ->
                                        if (path.isNotBlank()) {
                                            preview = Attachment(path, attachmentName(path), attachmentKind(path), 0L)
                                        }
                                    },
                                    onOpenLocalPreviewUrl = onOpenLocalPreviewUrl?.let { openPreview ->
                                        { link ->
                                            conversation.close()
                                            openPreview(link)
                                        }
                                    },
                                )
                            }
                        }
                        item(key = "agent-end") { Spacer(Modifier.height(1.dp)) }
                    }
                    ScrollToLatestButton(!openAtLatest && !autoScrolling && scroll.canScrollForward) {
                        scope.launch {
                            if (autoScrolling) return@launch
                            autoScrolling = true
                            try {
                                scroll.returnToLatest()
                                following = true
                            } finally {
                                autoScrolling = false
                            }
                        }
                    }
                }
                if (conversation.error) {
                    Row(Modifier.fillMaxWidth().padding(horizontal = 20.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text(tr("Couldn’t load agent history", "Không thể tải lịch sử agent"), Modifier.weight(1f), color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                        TextButton(onClick = { onHistory(conversation.cursor.isNotBlank()) }) { Text(tr("Retry", "Thử lại")) }
                    }
                }
            }
        }
    }
    preview?.let { AttachmentViewer(it, loadAttachment, host) { preview = null } }
}
