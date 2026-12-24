package dev.modex

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import java.io.File

@Composable
internal fun ChatTranscriptEntry(
    entry: ChatEntry,
    showWork: Boolean,
    loadAttachment: suspend (Attachment) -> File,
    onPreview: (Attachment) -> Unit,
    onPreviewGallery: ((Attachment, List<Attachment>) -> Unit)? = null,
    onEdit: (() -> Unit)? = null,
    onForkFromHere: (() -> Unit)? = null,
    workspace: String = "",
    onOpenFile: ((String) -> Unit)? = null,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)? = null,
    turnTarget: TurnActivityTarget? = null,
    agentLogMode: AgentLogMode = AgentLogMode.DETAILED,
    onOpenTurnActivity: ((TurnActivityTarget) -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    MessageActions(entry.text, onEdit, onForkFromHere) {
        when (entry.role) {
            "You" -> Column(Modifier.fillMaxWidth()) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                    Surface(color = palette.surface, shape = RoundedCornerShape(14.dp), modifier = Modifier.fillMaxWidth(0.9f)) {
                        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            if (entry.attachments.isNotEmpty()) {
                                val attachScroll = rememberScrollState()
                                val imageGallery = remember(entry.attachments) { entry.attachments.filter { it.kind == "image" } }
                                Row(Modifier.fillMaxWidth().yieldSidebarSwipe(attachScroll).horizontalScroll(attachScroll), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    entry.attachments.forEach { file ->
                                        AttachmentTile(
                                            file = file,
                                            load = loadAttachment,
                                            onOpen = {
                                                if (file.kind == "image" && onPreviewGallery != null && imageGallery.size > 1) {
                                                    onPreviewGallery(file, imageGallery)
                                                } else {
                                                    onPreview(file)
                                                }
                                            },
                                        )
                                    }
                                }
                            }
                            if (entry.text.isNotBlank()) {
                                MarkdownMessage(
                                    text = entry.text,
                                    selectable = false,
                                    workspace = workspace,
                                    onOpenFile = onOpenFile,
                                    onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                                    inSurfaceBubble = true,
                                )
                            }
                            entry.notice?.let { notice ->
                                val noticeDesc = tr("Turn notice: ${notice.message}", "Thông báo lượt chạy: ${notice.message}")
                                Text(
                                    notice.message,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = if (notice.retrying) palette.accent else palette.subtext,
                                    modifier = Modifier.semantics { contentDescription = noticeDesc },
                                )
                            }
                        }
                    }
                }
                if (showWork && entry.status != "inProgress" && entry.status.isNotBlank()) {
                    val canOpenActivity = turnTarget != null &&
                        agentLogMode != AgentLogMode.HIDDEN &&
                        onOpenTurnActivity != null
                    if (canOpenActivity) {
                        val target = turnTarget!!
                        val interaction = remember { MutableInteractionSource() }
                        val pressed by interaction.collectModexPressedAsState()
                        val openLabel = tr("Open turn activity", "Mở hoạt động lượt chạy")
                        Box(
                            Modifier
                                .padding(top = 4.dp)
                                .heightIn(min = 32.dp)
                                .clip(RoundedCornerShape(8.dp))
                                .background(if (pressed) palette.surface.copy(alpha = 0.55f) else Color.Transparent)
                                .clickable(
                                    interactionSource = interaction,
                                    indication = null,
                                    role = Role.Button,
                                    onClickLabel = openLabel,
                                    onClick = { onOpenTurnActivity?.invoke(target) },
                                )
                                .padding(horizontal = 2.dp, vertical = 4.dp),
                            contentAlignment = Alignment.CenterStart,
                        ) {
                            WorkTimer(entry)
                        }
                    } else {
                        Box(Modifier.padding(top = 6.dp, start = 2.dp)) {
                            WorkTimer(entry)
                        }
                    }
                }
            }
            "command", "web", "file_change" -> CommandCard(
                entry = entry,
                onOpenTurnActivity = turnTarget?.takeIf { agentLogMode != AgentLogMode.HIDDEN }?.let { target ->
                    onOpenTurnActivity?.let { open -> { open(target) } }
                },
            )
            else -> {
                val isStreaming = entry.status == "inProgress" && (entry.role == "Codex" || entry.role == "plan")
                val displayText = rememberPacedStreamingText("${entry.turnId}:${entry.id}", entry.text, isStreaming)
                MarkdownMessage(
                    text = displayText,
                    selectable = false,
                    workspace = workspace,
                    onOpenFile = onOpenFile,
                    onOpenLocalPreviewUrl = onOpenLocalPreviewUrl,
                    isStreaming = isStreaming,
                )
            }
        }
    }
}
