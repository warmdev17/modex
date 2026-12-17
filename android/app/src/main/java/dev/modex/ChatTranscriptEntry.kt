package dev.modex

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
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
) {
    val palette = LocalModexPalette.current
    MessageActions(entry.text, onEdit, onForkFromHere) {
        when (entry.role) {
            "You" -> Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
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
                        if (showWork && entry.status != "inProgress") WorkTimer(entry)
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
