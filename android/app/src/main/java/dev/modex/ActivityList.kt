package dev.modex

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun ActivityList(
    activities: List<HostActivity>,
    hostNames: Map<String, String>,
    connectedHosts: Set<String>,
    cloudHosts: Set<String> = emptySet(),
    loading: Boolean = false,
    contentPadding: PaddingValues = PaddingValues(0.dp),
    onOpen: (String, String) -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val glassy = uiStyle == ModexUiStyle.GLASSY
    val enhanced = LocalModexEnhancedEffects.current
    val cardBase = modexGlassCardBase(palette, uiStyle)
    val iconTileBase = if (glassy) (if (palette.isDark) palette.mantle else palette.base) else palette.surface
    val cardRestFill = modexGlassSurfaceColor(cardBase, palette, uiStyle, strong = false, enhancedEffects = enhanced)
    if (activities.isEmpty() && loading) {
        Column(
            Modifier
                .fillMaxSize()
                .modexSymmetricCutoutHorizontalPadding(16.dp)
                .padding(contentPadding),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            repeat(3) {
                SkeletonCard(lines = listOf(0.5f, 0.35f), contentDesc = tr("Loading activity", "Đang tải hoạt động"))
            }
        }
    } else if (activities.isEmpty()) {
        Column(
            Modifier
                .fillMaxSize()
                .modexSymmetricCutoutHorizontalPadding(16.dp)
                .padding(contentPadding)
                .padding(horizontal = 16.dp, vertical = 40.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            ChatGlyph(ChatIcon.Activity, color = palette.subtext)
            Text(tr("Nothing needs attention", "Chưa có mục nào cần chú ý"), style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(top = 12.dp))
            Text(tr("Running sessions and questions from your remotes appear here.", "Các phiên đang chạy và câu hỏi từ máy chủ từ xa sẽ hiện tại đây."), color = palette.subtext, style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(top = 6.dp))
        }
    } else LazyColumn(
        Modifier
            .fillMaxSize()
            .modexSymmetricCutoutHorizontalPadding(16.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
        contentPadding = contentPadding,
    ) {
        items(activities, key = { it.key }) { activity ->
            val online = activity.hostId in connectedHosts
            val cardShape = RoundedCornerShape(16.dp)
            val interaction = remember(activity.key) { MutableInteractionSource() }
            val pressed by interaction.collectModexPressedAsState()
            ModexGlassCard(
                shape = cardShape,
                baseColor = cardBase,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .clip(cardShape)
                        .then(
                            if (pressed) Modifier.background(pressedContainerColor(cardRestFill, palette))
                            else Modifier
                        )
                        .clickable(
                            interactionSource = interaction,
                            indication = null,
                            role = Role.Button,
                            onClick = { onOpen(activity.hostId, activity.threadId) },
                        )
                        .padding(14.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Box(
                        Modifier
                            .size(44.dp)
                            .let { base ->
                                if (glassy) base.modexGlassChrome(
                                    base = iconTileBase,
                                    shape = RoundedCornerShape(10.dp),
                                    palette = palette,
                                    strong = false,
                                ) else base
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(palette.surface)
                            },
                        contentAlignment = Alignment.Center,
                    ) {
                        if (online && activity.waiting > 0) {
                            Text("?", color = palette.danger, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                        } else if (online && activity.running) {
                            CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = palette.accent)
                        } else {
                            ChatGlyph(if (activity.hostId in cloudHosts) ChatIcon.Cloud else ChatIcon.Computer, color = palette.subtext)
                        }
                    }
                    Column(Modifier.weight(1f).padding(horizontal = 12.dp)) {
                        Text(activity.title, style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Text(hostNames[activity.hostId].orEmpty(), style = MaterialTheme.typography.bodySmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Text(when {
                            !online -> tr("Reconnect to verify activity", "Kết nối lại để kiểm tra hoạt động")
                            activity.waiting > 0 -> tr("${activity.waiting} waiting for input", "${activity.waiting} đang chờ phản hồi")
                            else -> tr("Running", "Đang chạy")
                        }, style = MaterialTheme.typography.labelSmall, color = if (online && activity.waiting > 0) palette.danger else palette.subtext, modifier = Modifier.padding(top = 3.dp))
                    }
                    ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext)
                }
            }
        }
    }
}
