package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun FollowUpQueueStrip(
    items: List<QueuedFollowUp>,
    paused: Boolean,
    canDispatchNow: Boolean,
    onDispatchNext: () -> Unit,
    onMove: ((String, Int) -> Unit)? = null,
    onEdit: (String) -> Unit,
    onRemove: (String) -> Unit,
    onClear: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val showReorder = items.size > 1 && onMove != null
    val stripShape = RoundedCornerShape(14.dp)
    val rowShape = RoundedCornerShape(10.dp)
    Surface(
        shape = stripShape,
        color = modexGlassSurfaceColor(palette.mantle, palette, strong = true),
        border = modexGlassBorder(palette),
        modifier = Modifier.fillMaxWidth().blockSidebarSwipe(),
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(stripShape, palette, strong = true)
                .padding(horizontal = 10.dp, vertical = 6.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                ChatGlyph(ChatIcon.Queue, color = palette.accent, glyphSize = 15.dp)
                Text(
                    tr("Queued (${items.size})", "Hàng đợi (${items.size})"),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.text,
                )
                if (paused) {
                    Surface(
                        shape = CircleShape,
                        color = palette.warning.copy(alpha = if (palette.isDark) 0.18f else 0.14f),
                        border = modexGlassBorder(palette, accent = palette.warning.copy(alpha = 0.45f)),
                    ) {
                        Text(
                            tr("Paused", "Tạm dừng"),
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.warning,
                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp),
                        )
                    }
                }
                Spacer(Modifier.weight(1f))
                if (canDispatchNow) {
                    Button(
                        onClick = onDispatchNext,
                        shape = CircleShape,
                        colors = ButtonDefaults.buttonColors(
                            containerColor = palette.accent,
                            contentColor = contrastInkFor(palette.accent),
                        ),
                        elevation = null,
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 0.dp),
                        modifier = Modifier.heightIn(min = 36.dp),
                    ) {
                        Text(
                            tr("Send", "Gửi ngay"),
                            style = MaterialTheme.typography.labelSmall,
                        )
                    }
                }
                TextButton(
                    onClick = onClear,
                    contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp),
                    modifier = Modifier.heightIn(min = 36.dp),
                ) {
                    Text(
                        tr("Clear", "Xoá hết"),
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.subtext,
                    )
                }
            }
            Column(
                Modifier.fillMaxWidth().heightIn(max = 152.dp).verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                items.forEachIndexed { idx, item ->
                    Row(
                        Modifier.fillMaxWidth()
                            .clip(rowShape)
                            .background(palette.surface.copy(alpha = if (uiStyle == ModexUiStyle.GLASSY) 0.40f else 0.55f))
                            .modexGlassSheen(rowShape, palette, strong = false)
                            .padding(start = 8.dp, end = 2.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        Text(
                            "#${idx + 1}",
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                        )
                        Text(
                            item.text.replace('\n', ' '),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.text,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        if (showReorder) {
                            IconButton(
                                onClick = { onMove?.invoke(item.id, -1) },
                                enabled = idx > 0,
                                modifier = Modifier.size(48.dp),
                            ) {
                                ChatGlyph(
                                    ChatIcon.ChevronUp,
                                    tr("Move up", "Đẩy lên"),
                                    color = if (idx > 0) palette.subtext else palette.subtext.copy(alpha = 0.35f),
                                    glyphSize = 15.dp,
                                )
                            }
                            IconButton(
                                onClick = { onMove?.invoke(item.id, 1) },
                                enabled = idx < items.lastIndex,
                                modifier = Modifier.size(48.dp),
                            ) {
                                ChatGlyph(
                                    ChatIcon.ChevronDown,
                                    tr("Move down", "Đẩy xuống"),
                                    color = if (idx < items.lastIndex) palette.subtext else palette.subtext.copy(alpha = 0.35f),
                                    glyphSize = 15.dp,
                                )
                            }
                        }
                        IconButton(
                            onClick = { onEdit(item.id) },
                            modifier = Modifier.size(48.dp),
                        ) {
                            ChatGlyph(ChatIcon.Edit, tr("Edit queued prompt", "Sửa prompt trong hàng đợi"), color = palette.subtext, glyphSize = 15.dp)
                        }
                        IconButton(
                            onClick = { onRemove(item.id) },
                            modifier = Modifier.size(48.dp),
                        ) {
                            ChatGlyph(ChatIcon.Close, tr("Remove queued prompt", "Gỡ prompt khỏi hàng đợi"), color = palette.subtext, glyphSize = 15.dp)
                        }
                    }
                }
            }
        }
    }
}
