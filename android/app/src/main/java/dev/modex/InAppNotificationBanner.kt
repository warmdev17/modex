package dev.modex

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectVerticalDragGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay

internal data class InAppNotification(
    val id: Long,
    val hostKey: String,
    val profileId: String,
    val relayHostId: String,
    val threadId: String,
    val decisionId: String,
    val turnId: String = "",
    val agent: String,
    val kind: String,
    val decisionKind: String,
    val heading: String,
    val body: String,
    val isTest: Boolean = false,
    val createdAtMs: Long = System.currentTimeMillis(),
    val trackingThreadId: String = "",
)

internal fun inAppBannerAutoDismissMs(kind: String): Long =
    if (kind == PUSH_KIND_DECISION_REQUIRED) 8_000L else 5_000L

internal fun inAppBannerBaseSurfaceColor(palette: ModexPalette): Color =
    if (!palette.isDark) palette.base else palette.mantle

internal fun inAppBannerBorderColor(statusColor: Color, palette: ModexPalette): Color {
    val bannerSurface = inAppBannerBaseSurfaceColor(palette)
    val minTarget = 3.05f
    val opaque = statusColor.copy(alpha = 1f)
    fun passes(candidate: Color): Boolean =
        contrastRatio(candidate, bannerSurface) >= minTarget &&
            contrastRatio(candidate, palette.base) >= minTarget &&
            contrastRatio(candidate, palette.mantle) >= minTarget
    if (passes(opaque)) return opaque
    val target = if (palette.isDark) Color.White else Color.Black
    for (step in 1..20) {
        val candidate = lerp(opaque, target, step * 0.04f)
        if (passes(candidate)) return candidate
    }
    return lerp(opaque, target, 0.85f)
}

@Composable
internal fun InAppNotificationOverlay(
    banner: InAppNotification?,
    onOpen: (InAppNotification) -> Unit,
    onDismiss: (Long) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val dismissSwipeThresholdPx = with(LocalDensity.current) { 24.dp.toPx() }
    var displayedBanner by remember { mutableStateOf(banner) }
    if (banner != null) displayedBanner = banner

    LaunchedEffect(banner?.id) {
        val current = banner ?: return@LaunchedEffect
        delay(inAppBannerAutoDismissMs(current.kind))
        onDismiss(current.id)
    }

    AnimatedVisibility(
        visible = banner != null,
        enter = slideInVertically(initialOffsetY = { -it }) + fadeIn(),
        exit = slideOutVertically(targetOffsetY = { -it }) + fadeOut(),
        modifier = modifier
            .fillMaxWidth()
            .modexTopBarInsets(extraHorizontal = 12.dp)
            .padding(vertical = 8.dp),
    ) {
        val item = displayedBanner ?: return@AnimatedVisibility
        val isActive = banner?.id == item.id
        val statusColor = when (item.kind) {
            PUSH_KIND_DECISION_REQUIRED -> palette.warning
            PUSH_KIND_TURN_FAILED -> palette.danger
            else -> palette.success
        }
        val baseSurface = inAppBannerBaseSurfaceColor(palette)
        val containerColor = modexGlassSurfaceColor(baseSurface, palette, strong = true)
        val borderColor = inAppBannerBorderColor(statusColor, palette)
        var dragAccumulated by remember(item.id) { mutableFloatStateOf(0f) }
        var dismissedThisGesture by remember(item.id) { mutableStateOf(false) }

        val bannerShape = RoundedCornerShape(16.dp)
        Surface(
            onClick = { if (isActive) onOpen(item) },
            enabled = isActive,
            color = containerColor,
            shape = bannerShape,
            border = BorderStroke(1.dp, borderColor),
            modifier = Modifier
                .fillMaxWidth()
                .pointerInput(item.id, dismissSwipeThresholdPx) {
                    detectVerticalDragGestures(
                        onDragEnd = {
                            dragAccumulated = 0f
                            dismissedThisGesture = false
                        },
                        onDragCancel = {
                            dragAccumulated = 0f
                            dismissedThisGesture = false
                        },
                        onVerticalDrag = { _, dragAmount ->
                            dragAccumulated += dragAmount
                            if (!dismissedThisGesture && dragAccumulated < -dismissSwipeThresholdPx) {
                                dismissedThisGesture = true
                                onDismiss(item.id)
                            }
                        },
                    )
                }
                .semantics { contentDescription = "In-app notification banner" },
        ) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .modexGlassSheen(bannerShape, palette, strong = true)
                    .padding(start = 14.dp, end = 4.dp, top = 6.dp, bottom = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Box(contentAlignment = Alignment.BottomEnd) {
                    AgentLogo(item.agent, size = 22.dp)
                    Box(
                        Modifier
                            .size(11.dp)
                            .clip(CircleShape)
                            .background(baseSurface)
                            .padding(1.5.dp)
                            .clip(CircleShape)
                            .background(borderColor),
                    )
                }
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(
                        item.heading,
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        item.body,
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                IconButton(
                    onClick = { if (isActive) onDismiss(item.id) },
                    enabled = isActive,
                    modifier = Modifier.size(48.dp),
                ) {
                    ChatGlyph(
                        ChatIcon.Close,
                        description = tr("Dismiss notification", "Đóng thông báo"),
                        color = palette.subtext,
                        glyphSize = 18.dp,
                    )
                }
            }
        }
    }
}
