package dev.modex

import android.animation.ValueAnimator
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Surface
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp

internal suspend fun LazyListState.returnToLatest() {
    val layout = layoutInfo
    if (layout.totalItemsCount == 0) return
    if (layout.reverseLayout) {
        val travel = layout.viewportSize.height / 2
        val firstVisible = layout.visibleItemsInfo.firstOrNull()
        if (firstVisible == null || firstVisible.index > 2 || firstVisible.offset > travel) {
            if (layout.totalItemsCount > 1) scrollToItem(1, 0)
        }
        if (ValueAnimator.areAnimatorsEnabled()) animateScrollToItem(0) else scrollToItem(0)
        if (canScrollBackward) scrollToItem(0)
        return
    }
    val bottom = layout.totalItemsCount - 1
    val travel = layout.viewportSize.height / 2
    val lastVisible = layout.visibleItemsInfo.lastOrNull()
    if (lastVisible == null || lastVisible.index < bottom - 1 ||
        lastVisible.offset + lastVisible.size > layout.viewportEndOffset + travel
    ) {
        scrollToItem(bottom, -(layout.viewportEndOffset + travel))
    }
    if (ValueAnimator.areAnimatorsEnabled()) animateScrollToItem(bottom) else scrollToItem(bottom)
    if (canScrollForward) {
        val latest = layoutInfo.totalItemsCount - 1
        if (latest >= 0) scrollToItem(latest)
    }
}

@Composable
internal fun ScrollToLatestButtonPill(
    visible: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    if (!visible) return
    val palette = LocalModexPalette.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState()
    val scrollDesc = tr("Scroll to latest", "Cuộn xuống mới nhất")
    val baseBg = if (palette.isDark) palette.surface else palette.base
    val containerBg = if (pressed) pressedContainerColor(baseBg, palette) else baseBg
    Box(
        modifier = modifier
            .size(48.dp)
            .clip(CircleShape)
            .clickable(
                interactionSource = interaction,
                indication = null,
                role = Role.Button,
                onClick = onClick,
            )
            .semantics { contentDescription = scrollDesc },
        contentAlignment = Alignment.Center,
    ) {
        Surface(
            color = containerBg,
            shape = CircleShape,
            border = BorderStroke(0.5.dp, palette.hairline),
            modifier = Modifier.size(38.dp),
        ) {
            Box(contentAlignment = Alignment.Center) {
                ChatGlyph(ChatIcon.Down, null, color = palette.text, glyphSize = 18.dp)
            }
        }
    }
}

@Composable
internal fun BoxScope.ScrollToLatestButton(visible: Boolean, onClick: () -> Unit) {
    ScrollToLatestButtonPill(
        visible = visible,
        onClick = onClick,
        modifier = Modifier
            .align(Alignment.BottomEnd)
            .padding(end = 14.dp, bottom = 10.dp),
    )
}
