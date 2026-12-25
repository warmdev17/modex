package dev.modex

import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.calculateEndPadding
import androidx.compose.foundation.layout.calculateStartPadding
import androidx.compose.foundation.layout.displayCutout
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.systemBars
import androidx.compose.foundation.layout.union
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

/**
 * Returns symmetric horizontal safe-drawing padding in landscape so punch-hole cameras
 * never push the entire UI lopsidedly right or crush the trailing edge into rounded corners.
 */
@Composable
internal fun symmetricCutoutHorizontalPadding(extra: Dp = 0.dp): PaddingValues {
    val layoutDir = LocalLayoutDirection.current
    val config = LocalConfiguration.current
    val isLandscape = config.screenWidthDp > config.screenHeightDp
    val safe = WindowInsets.safeDrawing.asPaddingValues()
    val start = safe.calculateStartPadding(layoutDir)
    val end = safe.calculateEndPadding(layoutDir)
    return if (isLandscape) {
        val balanced = maxOf(start, end) + extra
        PaddingValues(start = balanced, end = balanced)
    } else {
        PaddingValues(start = start + extra, end = end + extra)
    }
}

@Composable
internal fun Modifier.modexSymmetricCutoutHorizontalPadding(extra: Dp = 0.dp): Modifier =
    padding(symmetricCutoutHorizontalPadding(extra))

/**
 * Replaces redundant `.safeDrawingPadding().imePadding()` chains with balanced landscape
 * horizontal cutout margins plus vertical status/nav/IME insets.
 */
@Composable
internal fun Modifier.modexScreenContentInsets(
    extraHorizontal: Dp = 0.dp,
    includeIme: Boolean = true,
): Modifier {
    val layoutDir = LocalLayoutDirection.current
    val verticalInsets = if (includeIme) {
        WindowInsets.safeDrawing.union(WindowInsets.ime)
    } else {
        WindowInsets.systemBars.union(WindowInsets.displayCutout)
    }
    val vertPad = verticalInsets.asPaddingValues()
    val horizPad = symmetricCutoutHorizontalPadding(extraHorizontal)
    return padding(
        start = horizPad.calculateStartPadding(layoutDir),
        end = horizPad.calculateEndPadding(layoutDir),
        top = vertPad.calculateTopPadding(),
        bottom = vertPad.calculateBottomPadding(),
    )
}

@Composable
internal fun Modifier.modexTopBarInsets(extraHorizontal: Dp = 0.dp): Modifier {
    val layoutDir = LocalLayoutDirection.current
    val top = WindowInsets.statusBars.asPaddingValues().calculateTopPadding()
    val horizPad = symmetricCutoutHorizontalPadding(extraHorizontal)
    return padding(
        start = horizPad.calculateStartPadding(layoutDir),
        end = horizPad.calculateEndPadding(layoutDir),
        top = top,
    )
}
