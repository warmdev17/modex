package dev.modex

import android.animation.ValueAnimator
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.OutlinedIconButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp

internal suspend fun LazyListState.returnToLatest() {
    val layout = layoutInfo
    if (layout.totalItemsCount == 0) return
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
internal fun BoxScope.ScrollToLatestButton(visible: Boolean, onClick: () -> Unit) {
    if (!visible) return
    val palette = LocalModexPalette.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectIsPressedAsState()
    OutlinedIconButton(
        onClick = onClick,
        interactionSource = interaction,
        modifier = Modifier.align(Alignment.BottomCenter).padding(bottom = 8.dp).size(48.dp),
        shape = RoundedCornerShape(12.dp),
        border = BorderStroke(1.dp, palette.overlay),
        colors = IconButtonDefaults.outlinedIconButtonColors(
            containerColor = if (pressed) pressedContainerColor(palette.mantle, palette) else palette.mantle,
            contentColor = palette.text,
        ),
    ) { ChatGlyph(ChatIcon.Down, tr("Scroll to latest", "Cuộn xuống mới nhất")) }
}
