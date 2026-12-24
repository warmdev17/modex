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
    onEdit: (() -> Unit)? = null,
    onForkFromHere: (() -> Unit)? = null,
    workspace: String = "",
    onOpenFile: ((String) -> Unit)? = null,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)? = null,
    turnActivity: TurnActivityBundle? = null,
    agentLogMode: AgentLogMode = AgentLogMode.DETAILED,
    onOpenTurnActivity: ((String) -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val appLang = LocalAppLanguage.current
    MessageActions(entry.text, onEdit, onForkFromHere) {
        when (entry.role) {
            "You" -> Column(Modifier.fillMaxWidth()) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                    Surface(color = palette.surface, shape = RoundedCornerShape(14.dp), modifier = Modifier.fillMaxWidth(0.9f)) {
                        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            if (entry.attachments.isNotEmpty()) {
                                val attachScroll = rememberScrollState()
                                Row(Modifier.fillMaxWidth().yieldSidebarSwipe(attachScroll).horizontalScroll(attachScroll), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    entry.attachments.forEach { file -> AttachmentTile(file, loadAttachment, { onPreview(file) }) }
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
                if (showWork && entry.status != "inProgress") {
                    val canOpenActivity = turnActivity != null &&
                        turnActivity.steps.isNotEmpty() &&
                        agentLogMode != AgentLogMode.HIDDEN &&
                        onOpenTurnActivity != null
                    if (canOpenActivity) {
                        val bundle = turnActivity!!
                        val countsText = remember(bundle, appLang) { formatTurnActivitySummaryCounts(bundle, appLang) }
                        val interaction = remember { MutableInteractionSource() }
                        val pressed by interaction.collectModexPressedAsState()
                        val openLabel = tr("Open turn activity", "Mở hoạt động lượt chạy")
                        Row(
                            Modifier.padding(top = 4.dp)
                                .heightIn(min = 48.dp)
                                .clip(RoundedCornerShape(10.dp))
                                .background(if (pressed) palette.surface.copy(alpha = 0.65f) else Color.Transparent)
                                .clickable(
                                    interactionSource = interaction,
                                    indication = null,
                                    role = Role.Button,
                                    onClickLabel = openLabel,
                                    onClick = { onOpenTurnActivity?.invoke(bundle.turnKey) },
                                )
                                .padding(horizontal = 4.dp, vertical = 6.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            if (entry.status.isNotBlank()) {
                                WorkTimer(entry)
                                Text("·", color = palette.subtext, style = MaterialTheme.typography.labelSmall)
                            }
                            Text(
                                countsText,
                                color = palette.subtext,
                                style = MaterialTheme.typography.labelSmall,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                            ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext, glyphSize = 14.dp)
                        }
                    } else if (entry.status.isNotBlank()) {
                        Box(Modifier.padding(top = 6.dp, start = 4.dp)) {
                            WorkTimer(entry)
                        }
                    }
                }
            }
            "command", "web", "file_change" -> CommandCard(entry)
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
