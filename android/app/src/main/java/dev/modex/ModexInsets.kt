package dev.modex

import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.displayCutout
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.systemBars
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.DpSize
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp

@Composable
internal fun rememberContainerDpSize(): DpSize {
    val sizePx = LocalWindowInfo.current.containerSize
    val density = LocalDensity.current
    return remember(sizePx, density) {
        with(density) { DpSize(sizePx.width.toDp(), sizePx.height.toDp()) }
    }
}

internal fun computeSymmetricHorizontalInsetPx(
    left: Int,
    right: Int,
    isLandscape: Boolean,
    extraPx: Int,
): Pair<Int, Int> = if (isLandscape) {
    val balanced = maxOf(left, right) + extraPx
    balanced to balanced
} else {
    (left + extraPx) to (right + extraPx)
}

private class SymmetricHorizontalWindowInsets(
    private val base: WindowInsets,
    private val isLandscape: Boolean,
    private val extra: Dp,
) : WindowInsets {
    override fun getLeft(density: Density, layoutDirection: LayoutDirection): Int {
        val extraPx = with(density) { extra.roundToPx() }
        return computeSymmetricHorizontalInsetPx(
            base.getLeft(density, layoutDirection),
            base.getRight(density, layoutDirection),
            isLandscape,
            extraPx,
        ).first
    }

    override fun getTop(density: Density): Int = 0

    override fun getRight(density: Density, layoutDirection: LayoutDirection): Int {
        val extraPx = with(density) { extra.roundToPx() }
        return computeSymmetricHorizontalInsetPx(
            base.getLeft(density, layoutDirection),
            base.getRight(density, layoutDirection),
            isLandscape,
            extraPx,
        ).second
    }

    override fun getBottom(density: Density): Int = 0

    override fun equals(other: Any?): Boolean {
        if (this === other) return true
        if (other !is SymmetricHorizontalWindowInsets) return false
        return base == other.base && isLandscape == other.isLandscape && extra == other.extra
    }

    override fun hashCode(): Int {
        var result = base.hashCode()
        result = 31 * result + isLandscape.hashCode()
        result = 31 * result + extra.hashCode()
        return result
    }
}

/**
 * Applies balanced landscape horizontal cutout margins in the Layout phase via
 * [windowInsetsPadding] so IME/system-bar animations never recompose full screens.
 */
@Composable
internal fun Modifier.modexSymmetricCutoutHorizontalPadding(extra: Dp = 0.dp): Modifier {
    val container = LocalWindowInfo.current.containerSize
    val isLandscape = container.width > container.height
    val safe = WindowInsets.safeDrawing
    val insets = remember(safe, isLandscape, extra) {
        SymmetricHorizontalWindowInsets(safe, isLandscape, extra)
    }
    return windowInsetsPadding(insets)
}

/**
 * Replaces redundant `.safeDrawingPadding().imePadding()` chains with Layout-phase
 * balanced landscape horizontal cutout margins plus vertical status/nav/IME insets.
 */
@Composable
internal fun Modifier.modexScreenContentInsets(
    extraHorizontal: Dp = 0.dp,
    includeIme: Boolean = true,
): Modifier {
    val container = LocalWindowInfo.current.containerSize
    val isLandscape = container.width > container.height
    val safe = WindowInsets.safeDrawing
    val verticalBase = if (includeIme) {
        safe.union(WindowInsets.ime)
    } else {
        WindowInsets.systemBars.union(WindowInsets.displayCutout)
    }
    val combined = remember(safe, verticalBase, isLandscape, extraHorizontal) {
        verticalBase.only(WindowInsetsSides.Vertical)
            .union(SymmetricHorizontalWindowInsets(safe, isLandscape, extraHorizontal))
    }
    return windowInsetsPadding(combined)
}

@Composable
internal fun Modifier.modexTopBarInsets(extraHorizontal: Dp = 0.dp): Modifier {
    val container = LocalWindowInfo.current.containerSize
    val isLandscape = container.width > container.height
    val safe = WindowInsets.safeDrawing
    val status = WindowInsets.statusBars
    val combined = remember(safe, status, isLandscape, extraHorizontal) {
        status.only(WindowInsetsSides.Top)
            .union(SymmetricHorizontalWindowInsets(safe, isLandscape, extraHorizontal))
    }
    return windowInsetsPadding(combined)
}
