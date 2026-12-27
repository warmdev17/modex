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
    isBookmarked: Boolean = false,
    onToggleBookmark: (() -> Unit)? = null,
    workspace: String = "",
    onOpenFile: ((String) -> Unit)? = null,
    onOpenLocalPreviewUrl: ((PreviewLoopbackLink) -> Unit)? = null,
    turnTarget: TurnActivityTarget? = null,
    onOpenTurnActivity: ((TurnActivityTarget) -> Unit)? = null,
    suppressWorkTimer: Boolean = false,
) {
    val palette = LocalModexPalette.current
    MessageActions(
        text = entry.text,
        onEdit = onEdit,
        onForkFromHere = onForkFromHere,
        isBookmarked = isBookmarked,
        onToggleBookmark = onToggleBookmark,
    ) {
        val bookmarkDesc = tr("Saved message", "Tin nhắn đã lưu")
        when (entry.role) {
            "You" -> Column(Modifier.fillMaxWidth()) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                    ModexGlassCard(
                        shape = RoundedCornerShape(16.dp),
                        baseColor = palette.surface,
                        modifier = Modifier.fillMaxWidth(0.9f),
                    ) {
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
                val showUserTimer = showWork && !suppressWorkTimer && entry.status != "inProgress" && entry.status.isNotBlank()
                if (showUserTimer || isBookmarked) {
                    Row(
                        Modifier.fillMaxWidth().padding(top = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        if (showUserTimer) {
                            val canOpenActivity = turnTarget != null && onOpenTurnActivity != null
                            if (canOpenActivity) {
                                val target = turnTarget!!
                                val interaction = remember { MutableInteractionSource() }
                                val pressed by interaction.collectModexPressedAsState()
                                val openLabel = tr("Open turn activity", "Mở hoạt động lượt chạy")
                                Box(
                                    Modifier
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
                                Box(Modifier.padding(top = 2.dp, start = 2.dp)) {
                                    WorkTimer(entry)
                                }
                            }
                        } else {
                            Spacer(Modifier.width(1.dp))
                        }
                        if (isBookmarked) {
                            Box(Modifier.padding(end = 4.dp)) {
                                BookmarkStarGlyph(
                                    filled = true,
                                    color = palette.warning,
                                    glyphSize = 13.dp,
                                    description = bookmarkDesc,
                                )
                            }
                        }
                    }
                }
            }
            "command", "web", "file_change" -> Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                if (isBookmarked) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                        BookmarkStarGlyph(
                            filled = true,
                            color = palette.warning,
                            glyphSize = 13.dp,
                            description = bookmarkDesc,
                        )
                    }
                }
                CommandCard(
                    entry = entry,
                    onOpenTurnActivity = turnTarget?.let { target ->
                        onOpenTurnActivity?.let { open -> { open(target) } }
                    },
                )
            }
            else -> {
                val isStreaming = entry.status == "inProgress" && (entry.role == "Codex" || entry.role == "plan")
                val displayText = rememberPacedStreamingText("${entry.turnId}:${entry.id}", entry.text, isStreaming)
                Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    if (isBookmarked) {
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                            BookmarkStarGlyph(
                                filled = true,
                                color = palette.warning,
                                glyphSize = 13.dp,
                                description = bookmarkDesc,
                            )
                        }
                    }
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
}
