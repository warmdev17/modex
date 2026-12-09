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
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ButtonDefaults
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
)

internal fun inAppBannerAutoDismissMs(kind: String): Long =
    if (kind == PUSH_KIND_DECISION_REQUIRED) 8_000L else 5_000L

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
            .statusBarsPadding()
            .padding(horizontal = 12.dp, vertical = 8.dp),
    ) {
        val item = displayedBanner ?: return@AnimatedVisibility
        val isActive = banner?.id == item.id
        val statusColor = when (item.kind) {
            PUSH_KIND_DECISION_REQUIRED -> palette.warning
            PUSH_KIND_TURN_FAILED -> palette.danger
            else -> palette.success
        }
        var dragAccumulated by remember(item.id) { mutableFloatStateOf(0f) }
        var dismissedThisGesture by remember(item.id) { mutableStateOf(false) }

        Surface(
            onClick = { if (isActive) onOpen(item) },
            enabled = isActive,
            color = palette.surface,
            shape = RoundedCornerShape(12.dp),
            border = BorderStroke(1.dp, statusColor.copy(alpha = 0.7f)),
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
                    .padding(start = 12.dp, end = 4.dp, top = 6.dp, bottom = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Box(contentAlignment = Alignment.BottomEnd) {
                    AgentLogo(item.agent, size = 22.dp)
                    Box(
                        Modifier
                            .size(8.dp)
                            .clip(CircleShape)
                            .background(statusColor),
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
                if (!item.isTest) {
                    FilledTonalButton(
                        onClick = { if (isActive) onOpen(item) },
                        enabled = isActive,
                        shape = RoundedCornerShape(10.dp),
                        colors = ButtonDefaults.filledTonalButtonColors(
                            containerColor = palette.mantle,
                            contentColor = palette.accent,
                        ),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 6.dp),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(tr("Open", "Xem"), style = MaterialTheme.typography.labelLarge)
                    }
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
