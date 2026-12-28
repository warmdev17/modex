package dev.modex

import android.animation.ValueAnimator
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.EnterTransition
import androidx.compose.animation.ExitTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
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
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp

internal fun computeReversedTopAlignScrollOffset(
    viewportHeightPx: Int,
    beforeContentPaddingPx: Int,
    afterContentPaddingPx: Int,
    itemSizePx: Int,
    topGapPx: Int = 0,
): Int {
    val usableHeight = (viewportHeightPx - beforeContentPaddingPx - afterContentPaddingPx).coerceAtLeast(0)
    return itemSizePx + topGapPx - usableHeight
}

internal suspend fun LazyListState.scrollToItemAtTop(
    reversedIndex: Int,
    topGapPx: Int = 0,
) {
    val initialLayout = layoutInfo
    if (initialLayout.totalItemsCount == 0) return
    val targetIdx = reversedIndex.coerceIn(0, initialLayout.totalItemsCount - 1)
    if (!initialLayout.reverseLayout) {
        scrollToItem(targetIdx, -topGapPx)
        return
    }
    val usableHeight = (
        initialLayout.viewportSize.height -
            initialLayout.beforeContentPadding -
            initialLayout.afterContentPadding
        ).coerceAtLeast(0)
    val initialSize = initialLayout.visibleItemsInfo.firstOrNull { it.index == targetIdx }?.size
    if (initialSize != null) {
        scrollToItem(
            targetIdx,
            computeReversedTopAlignScrollOffset(
                viewportHeightPx = initialLayout.viewportSize.height,
                beforeContentPaddingPx = initialLayout.beforeContentPadding,
                afterContentPaddingPx = initialLayout.afterContentPadding,
                itemSizePx = initialSize,
                topGapPx = topGapPx,
            ),
        )
        return
    }
    scrollToItem(targetIdx, -(usableHeight * 3 / 4))
    withFrameNanos {}
    val updatedLayout = layoutInfo
    val measuredSize = updatedLayout.visibleItemsInfo.firstOrNull { it.index == targetIdx }?.size ?: return
    scrollToItem(
        targetIdx,
        computeReversedTopAlignScrollOffset(
            viewportHeightPx = updatedLayout.viewportSize.height,
            beforeContentPaddingPx = updatedLayout.beforeContentPadding,
            afterContentPaddingPx = updatedLayout.afterContentPadding,
            itemSizePx = measuredSize,
            topGapPx = topGapPx,
        ),
    )
}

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
    val enhanced = LocalModexEnhancedEffects.current
    val enter = if (enhanced) {
        fadeIn(tween(150)) + scaleIn(initialScale = 0.88f, animationSpec = tween(150))
    } else {
        EnterTransition.None
    }
    val exit = if (enhanced) {
        fadeOut(tween(120)) + scaleOut(targetScale = 0.88f, animationSpec = tween(120))
    } else {
        ExitTransition.None
    }
    AnimatedVisibility(
        visible = visible,
        enter = enter,
        exit = exit,
        modifier = modifier,
    ) {
        val palette = LocalModexPalette.current
        val liquidGlassActive = LocalLiquidGlassBackdrop.current?.active == true
        val interaction = remember { MutableInteractionSource() }
        val pressed by interaction.collectModexPressedAsState()
        val scrollDesc = tr("Scroll to latest", "Cuộn xuống mới nhất")
        val baseBg = palette.surface
        val restBg = modexFloatingGlassOverlayColor(baseBg, palette)
        val containerBg = if (pressed) pressedContainerColor(restBg, palette) else restBg
        val lensTint = if (liquidGlassActive) {
            modexLiquidGlassLensTintColor(palette, LiquidGlassRole.FLOATING_PILL, pressed = pressed)
        } else {
            Color.Transparent
        }
        Box(
            modifier = Modifier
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
                color = if (liquidGlassActive) Color.Transparent else containerBg,
                shape = CircleShape,
                modifier = Modifier
                    .size(38.dp)
                    .then(
                        if (liquidGlassActive) {
                            Modifier.modexLiquidGlassLens(
                                shape = CircleShape,
                                cornerRadius = 19.dp,
                                tintColor = lensTint,
                                fallbackBase = palette.base,
                                blurRadius = 14.dp,
                                refractStrength = 10.dp,
                                bevelWidth = 10.dp,
                                rimIntensity = 0.95f,
                            )
                        } else {
                            Modifier
                        },
                    ),
            ) {
                Box(
                    modifier = if (liquidGlassActive) Modifier else Modifier.modexGlassSheen(CircleShape, palette, strong = true),
                    contentAlignment = Alignment.Center,
                ) {
                    ChatGlyph(ChatIcon.Down, null, color = palette.text, glyphSize = 18.dp)
                }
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
            .padding(end = 12.dp, bottom = 8.dp),
    )
}
