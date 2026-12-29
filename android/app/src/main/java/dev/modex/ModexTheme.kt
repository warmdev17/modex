package dev.modex

import android.os.Build
import android.view.View
import android.view.Window
import android.view.WindowManager
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.IndicationNodeFactory
import androidx.compose.foundation.LocalIndication
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.interaction.InteractionSource
import androidx.compose.foundation.interaction.PressInteraction
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.State
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.drawOutline
import androidx.compose.ui.graphics.drawscope.ContentDrawScope
import androidx.compose.ui.graphics.drawscope.withTransform
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.window.DialogWindowProvider
import androidx.core.view.WindowCompat
import kotlin.math.cos
import kotlin.math.max
import kotlin.math.min
import kotlin.math.sin
import androidx.compose.ui.node.DelegatableNode
import androidx.compose.ui.node.DrawModifierNode
import androidx.compose.ui.node.invalidateDraw
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch

internal object Mocha {
    val Base = Color(0xFF1E1E2E)
    val Mantle = Color(0xFF181825)
    val Crust = Color(0xFF11111B)
    val Surface = Color(0xFF313244)
    val Surface1 = Color(0xFF45475A)
    val Overlay = Color(0xFF585B70)
    val Overlay0 = Color(0xFF6C7086)
    val Text = Color(0xFFCDD6F4)
    val Subtext = Color(0xFFBAC2DE)
    val Blue = Color(0xFF89B4FA)
    val Sky = Color(0xFF89DCEB)
    val Green = Color(0xFFA6E3A1)
    val Yellow = Color(0xFFF9E2AF)
    val Peach = Color(0xFFFAB387)
    val Mauve = Color(0xFFCBA6F7)
    val Pink = Color(0xFFF5C2E7)
    val Red = Color(0xFFF38BA8)
}

internal data class ModexPalette(
    val id: String,
    val name: String,
    val isDark: Boolean,
    val base: Color,
    val mantle: Color,
    val crust: Color,
    val surface: Color,
    val overlay: Color,
    val hairline: Color,
    val text: Color,
    val subtext: Color,
    val accent: Color,
    val planAccent: Color,
    val danger: Color,
    val success: Color,
    val warning: Color,
    val caution: Color = Mocha.Peach,
    val diffAddBg: Color,
    val diffDelBg: Color,
    val onAccent: Color = contrastInkFor(accent),
)

internal data class SyntaxPalette(
    val id: String,
    val name: String,
    val keyword: Color,
    val string: Color,
    val number: Color,
    val comment: Color,
    val type: Color,
    val diffAdd: Color,
    val diffDel: Color,
    val diffHunk: Color,
    val function: Color = Mocha.Blue,
    val annotation: Color = Mocha.Pink,
    val operator: Color = Mocha.Sky,
)

internal val CatppuccinMochaPalette = ModexPalette(
    id = "catppuccin-mocha",
    name = "Catppuccin Mocha",
    isDark = true,
    base = Mocha.Base,
    mantle = Mocha.Mantle,
    crust = Mocha.Crust,
    surface = Mocha.Surface,
    overlay = Mocha.Overlay,
    hairline = Mocha.Surface1,
    text = Mocha.Text,
    subtext = Mocha.Subtext,
    accent = Mocha.Blue,
    planAccent = Mocha.Pink,
    danger = Mocha.Red,
    success = Mocha.Green,
    warning = Mocha.Yellow,
    diffAddBg = Color(0x26A6E3A1),
    diffDelBg = Color(0x26F38BA8),
)

internal val CatppuccinMochaSyntax = SyntaxPalette(
    id = "catppuccin-mocha",
    name = "Catppuccin Mocha",
    keyword = Mocha.Mauve,
    string = Mocha.Green,
    number = Mocha.Peach,
    comment = Mocha.Overlay0,
    type = Mocha.Yellow,
    diffAdd = Mocha.Green,
    diffDel = Mocha.Red,
    diffHunk = Mocha.Mauve,
    function = Mocha.Blue,
    annotation = Mocha.Pink,
    operator = Mocha.Sky,
)

internal enum class ModexUiStyle { GLASSY, BASIC }

internal enum class ModexBackdropIntensity { OFF, SUBTLE, VIVID }

internal val LocalModexPalette = staticCompositionLocalOf { CatppuccinMochaPalette }
internal val LocalSyntaxPalette = staticCompositionLocalOf { CatppuccinMochaSyntax }
internal val LocalModexUiStyle = staticCompositionLocalOf { ModexUiStyle.GLASSY }
internal val LocalModexEnhancedEffects = staticCompositionLocalOf { true }
internal val LocalModexBackdropIntensity = staticCompositionLocalOf { ModexBackdropIntensity.VIVID }

internal fun shouldUseLightSystemBars(palette: ModexPalette): Boolean = !palette.isDark

private tailrec fun findDialogWindow(view: View?): Window? {
    if (view == null) return null
    if (view is DialogWindowProvider) return view.window
    return findDialogWindow(view.parent as? View)
}

@Composable
internal fun SyncDialogSystemBars(
    palette: ModexPalette = LocalModexPalette.current,
    clearDimBehind: Boolean = false,
    blurBehindRadius: Dp = 0.dp,
) {
    val view = LocalView.current
    val density = LocalDensity.current
    val lightBars = shouldUseLightSystemBars(palette)
    SideEffect {
        val window = findDialogWindow(view) ?: return@SideEffect
        if (clearDimBehind) {
            window.clearFlags(WindowManager.LayoutParams.FLAG_DIM_BEHIND)
            WindowCompat.setDecorFitsSystemWindows(window, false)
        }
        window.addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS)
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.VANILLA_ICE_CREAM) {
            @Suppress("DEPRECATION")
            window.statusBarColor = android.graphics.Color.TRANSPARENT
            @Suppress("DEPRECATION")
            window.navigationBarColor = android.graphics.Color.TRANSPARENT
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q && Build.VERSION.SDK_INT < Build.VERSION_CODES.VANILLA_ICE_CREAM) {
            @Suppress("DEPRECATION")
            window.isStatusBarContrastEnforced = false
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            window.isNavigationBarContrastEnforced = false
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            val blurPx = with(density) { blurBehindRadius.roundToPx() }.coerceIn(0, 150)
            val lp = window.attributes
            if (blurPx > 0) {
                window.addFlags(WindowManager.LayoutParams.FLAG_BLUR_BEHIND)
                if (lp.blurBehindRadius != blurPx) {
                    lp.blurBehindRadius = blurPx
                    window.attributes = lp
                }
            } else {
                window.clearFlags(WindowManager.LayoutParams.FLAG_BLUR_BEHIND)
                if (lp.blurBehindRadius != 0) {
                    lp.blurBehindRadius = 0
                    window.attributes = lp
                }
            }
        }
        val controller = WindowCompat.getInsetsController(window, window.decorView)
        controller.isAppearanceLightStatusBars = lightBars
        controller.isAppearanceLightNavigationBars = lightBars
    }
}

internal fun contrastRatio(a: Color, b: Color): Float {
    val la = a.luminance()
    val lb = b.luminance()
    return (max(la, lb) + 0.05f) / (min(la, lb) + 0.05f)
}

internal fun contrastInkFor(
    background: Color,
    darkCandidate: Color = Color(0xFF11111B),
    lightCandidate: Color = Color(0xFFFFFFFF),
): Color = if (contrastRatio(background, darkCandidate) >= contrastRatio(background, lightCandidate)) {
    darkCandidate
} else {
    lightCandidate
}

internal fun controlTrackColor(palette: ModexPalette): Color =
    if (!palette.isDark) palette.crust else if (palette.crust == palette.base) palette.base else palette.crust

internal fun controlThumbColor(palette: ModexPalette): Color =
    if (!palette.isDark) palette.base else palette.surface

internal fun cardControlSurfaceColor(palette: ModexPalette): Color =
    if (!palette.isDark) palette.base else palette.surface

internal fun softHairline(palette: ModexPalette): Color {
    val alpha = when {
        palette.isDark && palette.base == Color.Black -> 0.80f
        palette.isDark -> 0.65f
        else -> 0.72f
    }
    return palette.hairline.copy(alpha = alpha)
}

internal fun pressedContainerColor(color: Color, palette: ModexPalette): Color = when {
    color == Color.Unspecified || color == Color.Transparent || color.alpha == 0f -> color
    color.alpha < 0.30f -> color.copy(alpha = (color.alpha + 0.14f).coerceAtMost(0.45f))
    color.alpha < 0.85f -> {
        val boostedAlpha = (color.alpha + 0.14f).coerceAtMost(0.96f)
        val opaque = color.copy(alpha = 1f)
        val shifted = when {
            !palette.isDark && opaque.luminance() >= 0.45f -> lerp(opaque, Color.Black, 0.11f)
            !palette.isDark -> lerp(opaque, Color.Black, 0.20f)
            opaque.luminance() >= 0.25f -> lerp(opaque, palette.crust, 0.22f)
            else -> {
                val target = if (palette.overlay == opaque) palette.subtext else palette.overlay
                lerp(opaque, target, 0.30f)
            }
        }
        shifted.copy(alpha = boostedAlpha)
    }
    !palette.isDark && color.luminance() >= 0.45f -> lerp(color, Color.Black, 0.11f)
    !palette.isDark -> lerp(color, Color.Black, 0.20f)
    color.luminance() >= 0.25f -> lerp(color, palette.crust, 0.24f)
    else -> {
        val target = if (palette.overlay == color) palette.subtext else palette.overlay
        lerp(color, target, 0.35f)
    }
}

internal fun modexGlassSurfaceColor(
    base: Color,
    palette: ModexPalette,
    uiStyle: ModexUiStyle,
    strong: Boolean = false,
    enhancedEffects: Boolean = true,
): Color {
    if (uiStyle == ModexUiStyle.BASIC || base == Color.Unspecified || base == Color.Transparent) return base
    val alpha = when {
        !enhancedEffects && palette.isDark -> if (strong) 0.82f else 0.72f
        !enhancedEffects -> if (strong) 0.86f else 0.78f
        palette.isDark -> if (strong) 0.72f else 0.56f
        else -> if (strong) 0.78f else 0.66f
    }
    val sheen = if (enhancedEffects) {
        if (palette.isDark) {
            0.035f
        } else {
            if (strong) 0.14f else 0.10f
        }
    } else {
        if (palette.isDark) 0.02f else 0.05f
    }
    return lerp(base.copy(alpha = 1f), Color.White, sheen).copy(alpha = alpha)
}

@Composable
internal fun modexGlassSurfaceColor(
    base: Color,
    palette: ModexPalette = LocalModexPalette.current,
    strong: Boolean = false,
): Color = modexGlassSurfaceColor(
    base = base,
    palette = palette,
    uiStyle = LocalModexUiStyle.current,
    strong = strong,
    enhancedEffects = LocalModexEnhancedEffects.current,
)

internal fun modexFloatingGlassOverlayColor(
    base: Color,
    palette: ModexPalette,
    uiStyle: ModexUiStyle,
    enhancedEffects: Boolean = true,
): Color {
    if (uiStyle == ModexUiStyle.BASIC || base == Color.Unspecified || base == Color.Transparent) return base
    val alpha = when {
        !enhancedEffects && palette.isDark -> 0.98f
        !enhancedEffects -> 0.99f
        palette.isDark -> 0.96f
        else -> 0.97f
    }
    val sheen = if (enhancedEffects) {
        if (palette.isDark) 0.045f else 0.16f
    } else {
        if (palette.isDark) 0.02f else 0.06f
    }
    return lerp(base.copy(alpha = 1f), Color.White, sheen).copy(alpha = alpha)
}

@Composable
internal fun modexFloatingGlassOverlayColor(
    base: Color,
    palette: ModexPalette = LocalModexPalette.current,
): Color = modexFloatingGlassOverlayColor(
    base = base,
    palette = palette,
    uiStyle = LocalModexUiStyle.current,
    enhancedEffects = LocalModexEnhancedEffects.current,
)

internal data class ChromeEdgeFadeStops(
    val topZeroFrac: Float,
    val topFullFrac: Float,
    val botFullFrac: Float,
    val botZeroFrac: Float,
)

internal fun computeChromeEdgeFadeStops(
    heightPx: Float,
    topClearPx: Float,
    bottomClearPx: Float,
    topFadeSpanPx: Float,
    bottomFadeLeadPx: Float,
    bottomFadeInsetPx: Float = 0f,
): ChromeEdgeFadeStops {
    val clampedTop = topClearPx.coerceIn(0f, heightPx * 0.45f)
    val topZero = if (clampedTop > 0f) (clampedTop / heightPx).coerceIn(0f, 0.45f) else 0f
    val topFull = if (clampedTop > 0f) {
        ((clampedTop + topFadeSpanPx.coerceAtLeast(0f)) / heightPx).coerceIn(topZero, 0.50f)
    } else {
        0f
    }
    val maxBottom = (heightPx - topFull * heightPx).coerceAtLeast(0f)
    val clampedBottom = bottomClearPx.coerceIn(0f, maxBottom)
    val botZero = if (clampedBottom > 0f) {
        ((heightPx - clampedBottom + bottomFadeInsetPx) / heightPx).coerceIn(topFull, 1f)
    } else {
        1f
    }
    val botFull = if (clampedBottom > 0f) {
        ((heightPx - clampedBottom - bottomFadeLeadPx.coerceAtLeast(0f)) / heightPx).coerceIn(topFull, botZero)
    } else {
        1f
    }
    return ChromeEdgeFadeStops(
        topZeroFrac = topZero,
        topFullFrac = topFull,
        botFullFrac = botFull,
        botZeroFrac = botZero,
    )
}

internal data class ChromeEdgeFadePeekAlphas(
    val innerPeekAlpha: Float,
    val outerEdgeAlpha: Float,
)

internal fun chromeEdgeFadePeekAlphas(
    palette: ModexPalette,
    enhancedEffects: Boolean = true,
): ChromeEdgeFadePeekAlphas = when {
    !enhancedEffects && palette.isDark -> ChromeEdgeFadePeekAlphas(innerPeekAlpha = 0.16f, outerEdgeAlpha = 0.03f)
    !enhancedEffects -> ChromeEdgeFadePeekAlphas(innerPeekAlpha = 0.20f, outerEdgeAlpha = 0.04f)
    palette.isDark -> ChromeEdgeFadePeekAlphas(innerPeekAlpha = 0.24f, outerEdgeAlpha = 0.05f)
    else -> ChromeEdgeFadePeekAlphas(innerPeekAlpha = 0.30f, outerEdgeAlpha = 0.07f)
}

@Composable
internal fun Modifier.modexChromeEdgeFade(
    topClearance: Dp = 0.dp,
    bottomClearance: Dp = 0.dp,
    topFadeSpan: Dp = 16.dp,
    bottomFadeLead: Dp = 16.dp,
    bottomFadeInset: Dp = 0.dp,
): Modifier {
    if (LocalModexUiStyle.current != ModexUiStyle.GLASSY) return this
    if (topClearance <= 0.dp && bottomClearance <= 0.dp) return this
    val palette = LocalModexPalette.current
    val enhancedEffects = LocalModexEnhancedEffects.current
    val liveBlur = LocalLiquidGlassBackdrop.current?.active == true
    val peek = if (liveBlur) {
        ChromeEdgeFadePeekAlphas(innerPeekAlpha = 0.92f, outerEdgeAlpha = 0.25f)
    } else {
        chromeEdgeFadePeekAlphas(palette = palette, enhancedEffects = enhancedEffects)
    }
    return this
        .graphicsLayer { compositingStrategy = CompositingStrategy.Offscreen }
        .drawWithContent {
            drawContent()
            val h = size.height
            if (h <= 1f) return@drawWithContent
            val topClearPx = topClearance.toPx()
            val bottomClearPx = bottomClearance.toPx()
            val s = computeChromeEdgeFadeStops(
                heightPx = h,
                topClearPx = topClearPx,
                bottomClearPx = bottomClearPx,
                topFadeSpanPx = topFadeSpan.toPx(),
                bottomFadeLeadPx = bottomFadeLead.toPx(),
                bottomFadeInsetPx = bottomFadeInset.toPx(),
            )
            val stops = ArrayList<Pair<Float, Color>>(6)
            if (topClearPx > 0f) {
                stops.add(0f to Color.Black.copy(alpha = peek.outerEdgeAlpha))
                stops.add(s.topZeroFrac to Color.Black.copy(alpha = peek.innerPeekAlpha))
                stops.add(s.topFullFrac to Color.Black)
            } else {
                stops.add(0f to Color.Black)
            }
            if (bottomClearPx > 0f) {
                stops.add(s.botFullFrac to Color.Black)
                stops.add(s.botZeroFrac to Color.Black.copy(alpha = peek.innerPeekAlpha))
                stops.add(1f to Color.Black.copy(alpha = peek.outerEdgeAlpha))
            } else {
                stops.add(1f to Color.Black)
            }
            drawRect(
                brush = Brush.verticalGradient(colorStops = stops.toTypedArray(), startY = 0f, endY = h),
                blendMode = BlendMode.DstIn,
            )
        }
}

internal fun modexGlassInnerControlColor(
    basicFallback: Color,
    palette: ModexPalette,
    uiStyle: ModexUiStyle,
    enhancedEffects: Boolean = true,
    accent: Color? = null,
): Color {
    if (uiStyle == ModexUiStyle.BASIC || basicFallback == Color.Unspecified || basicFallback == Color.Transparent) {
        return basicFallback
    }
    if (accent != null && accent != Color.Unspecified) {
        val opaqueAccent = accent.copy(alpha = 1f)
        return when {
            !enhancedEffects && palette.isDark -> lerp(palette.surface, opaqueAccent, 0.20f).copy(alpha = 0.26f)
            !enhancedEffects -> lerp(palette.base, opaqueAccent, 0.14f).copy(alpha = 0.68f)
            palette.isDark -> lerp(palette.surface, opaqueAccent, 0.24f).copy(alpha = 0.20f)
            else -> lerp(Color.White, opaqueAccent, 0.16f).copy(alpha = 0.50f)
        }
    }
    return when {
        !enhancedEffects && palette.isDark -> lerp(palette.surface, Color.White, 0.14f).copy(alpha = 0.34f)
        !enhancedEffects -> lerp(palette.mantle, palette.surface, 0.38f).copy(alpha = 0.54f)
        palette.isDark -> lerp(palette.surface, Color.White, 0.20f).copy(alpha = 0.22f)
        else -> lerp(palette.mantle, palette.surface, 0.30f).copy(alpha = 0.44f)
    }
}

@Composable
internal fun modexGlassInnerControlColor(
    basicFallback: Color,
    palette: ModexPalette = LocalModexPalette.current,
    accent: Color? = null,
): Color = modexGlassInnerControlColor(
    basicFallback = basicFallback,
    palette = palette,
    uiStyle = LocalModexUiStyle.current,
    enhancedEffects = LocalModexEnhancedEffects.current,
    accent = accent,
)

private data class AuroraPoolAlphas(
    val primary: Float,
    val companion: Float,
    val triadic: Float,
    val neutral: Float,
)

internal fun modexGlassCardBase(
    palette: ModexPalette,
    uiStyle: ModexUiStyle = ModexUiStyle.GLASSY,
): Color = if (uiStyle == ModexUiStyle.GLASSY && palette.isDark) palette.surface else palette.mantle

@Composable
internal fun modexGlassCardBase(
    palette: ModexPalette = LocalModexPalette.current,
): Color = modexGlassCardBase(palette = palette, uiStyle = LocalModexUiStyle.current)

internal fun modexGlassEdgeBarPeakColor(
    palette: ModexPalette,
    uiStyle: ModexUiStyle,
    enhancedEffects: Boolean = true,
): Color {
    if (uiStyle == ModexUiStyle.BASIC) return palette.base
    val alpha = when {
        !enhancedEffects && palette.isDark -> 0.56f
        !enhancedEffects -> 0.70f
        palette.isDark -> 0.36f
        else -> 0.54f
    }
    return palette.base.copy(alpha = alpha)
}

internal fun modexGlassEdgeBarBrush(
    palette: ModexPalette,
    uiStyle: ModexUiStyle,
    enhancedEffects: Boolean = true,
    fromTop: Boolean = true,
): Brush {
    if (uiStyle == ModexUiStyle.BASIC) {
        return Brush.verticalGradient(listOf(palette.base, palette.base))
    }
    val (peakAlpha, midAlpha, edgeAlpha) = if (fromTop) {
        when {
            !enhancedEffects && palette.isDark -> Triple(0.54f, 0.30f, 0.06f)
            !enhancedEffects -> Triple(0.68f, 0.44f, 0.10f)
            palette.isDark -> Triple(0.36f, 0.16f, 0.0f)
            else -> Triple(0.54f, 0.28f, 0.0f)
        }
    } else {
        when {
            !enhancedEffects && palette.isDark -> Triple(0.60f, 0.34f, 0.06f)
            !enhancedEffects -> Triple(0.72f, 0.48f, 0.10f)
            palette.isDark -> Triple(0.42f, 0.20f, 0.0f)
            else -> Triple(0.60f, 0.32f, 0.0f)
        }
    }
    return if (fromTop) {
        Brush.verticalGradient(
            0.0f to palette.base.copy(alpha = peakAlpha),
            0.66f to palette.base.copy(alpha = midAlpha),
            1.0f to palette.base.copy(alpha = edgeAlpha),
        )
    } else {
        Brush.verticalGradient(
            0.0f to palette.base.copy(alpha = edgeAlpha),
            0.34f to palette.base.copy(alpha = midAlpha),
            1.0f to palette.base.copy(alpha = peakAlpha),
        )
    }
}

internal fun modexGlassComposerColor(
    palette: ModexPalette,
    uiStyle: ModexUiStyle,
    isPlanMode: Boolean,
    expanded: Boolean,
    enhancedEffects: Boolean = true,
): Color {
    if (uiStyle == ModexUiStyle.BASIC) {
        return if (isPlanMode) {
            lerp(
                palette.mantle,
                palette.planAccent,
                if (!expanded) {
                    if (palette.isDark) 0.14f else 0.12f
                } else {
                    if (palette.isDark) 0.08f else 0.07f
                },
            )
        } else {
            palette.mantle
        }
    }
    val lifted = lerp(
        palette.surface,
        palette.base,
        when {
            !palette.isDark -> 0.55f
            isPlanMode -> 0.62f
            else -> 0.25f
        },
    )
    val base = if (isPlanMode) {
        val planPigment = auroraBloomPigment(palette.planAccent, palette.isDark)
        val mix = if (!expanded) {
            if (palette.isDark) 0.14f else 0.12f
        } else {
            if (palette.isDark) 0.09f else 0.08f
        }
        lerp(lifted, planPigment, mix)
    } else {
        lifted
    }
    val alpha = when {
        !enhancedEffects && palette.isDark -> 0.64f
        !enhancedEffects -> 0.74f
        palette.isDark -> 0.46f
        else -> 0.60f
    }
    val sheen = if (palette.isDark) (if (enhancedEffects) 0.05f else 0.03f) else (if (enhancedEffects) 0.18f else 0.10f)
    return lerp(base, Color.White, sheen).copy(alpha = alpha)
}

@Composable
internal fun modexGlassComposerColor(
    isPlanMode: Boolean,
    expanded: Boolean,
    palette: ModexPalette = LocalModexPalette.current,
): Color = modexGlassComposerColor(
    palette = palette,
    uiStyle = LocalModexUiStyle.current,
    isPlanMode = isPlanMode,
    expanded = expanded,
    enhancedEffects = LocalModexEnhancedEffects.current,
)

internal fun auroraBloomPigment(color: Color, isDark: Boolean): Color {
    val hsl = colorToHsl(color)
    if (hsl.saturation < 0.08f) {
        return hslToColor(
            hue = 218f,
            saturation = if (isDark) 0.24f else 0.20f,
            lightness = if (isDark) 0.36f else 0.62f,
        )
    }
    return if (isDark) {
        hslToColor(
            hue = hsl.hue,
            saturation = (hsl.saturation * 1.18f).coerceIn(0.76f, 0.96f),
            lightness = hsl.lightness.coerceIn(0.32f, 0.44f),
        )
    } else {
        hslToColor(
            hue = hsl.hue,
            saturation = (hsl.saturation * 1.05f).coerceIn(0.58f, 0.84f),
            lightness = hsl.lightness.coerceIn(0.54f, 0.66f),
        )
    }
}

private fun rawAuroraPoolAlphas(
    palette: ModexPalette,
    enhancedEffects: Boolean,
    intensity: ModexBackdropIntensity,
): AuroraPoolAlphas {
    if (intensity == ModexBackdropIntensity.OFF) {
        return AuroraPoolAlphas(0f, 0f, 0f, 0f)
    }
    val isOled = palette.isDark && palette.base == Color.Black
    return when (intensity) {
        ModexBackdropIntensity.OFF -> AuroraPoolAlphas(0f, 0f, 0f, 0f)
        ModexBackdropIntensity.SUBTLE -> when {
            !enhancedEffects && palette.isDark -> AuroraPoolAlphas(0.12f, 0.09f, 0.06f, 0.03f)
            !enhancedEffects -> AuroraPoolAlphas(0.08f, 0.06f, 0.04f, 0.03f)
            isOled -> AuroraPoolAlphas(0.20f, 0.16f, 0.10f, 0.04f)
            palette.isDark -> AuroraPoolAlphas(0.22f, 0.17f, 0.11f, 0.05f)
            else -> AuroraPoolAlphas(0.13f, 0.10f, 0.07f, 0.05f)
        }
        ModexBackdropIntensity.VIVID -> when {
            !enhancedEffects && palette.isDark -> AuroraPoolAlphas(0.28f, 0.22f, 0.15f, 0.06f)
            !enhancedEffects -> AuroraPoolAlphas(0.16f, 0.12f, 0.08f, 0.06f)
            isOled -> AuroraPoolAlphas(0.39f, 0.31f, 0.21f, 0.09f)
            palette.isDark -> AuroraPoolAlphas(0.48f, 0.40f, 0.28f, 0.12f)
            else -> AuroraPoolAlphas(0.28f, 0.22f, 0.15f, 0.10f)
        }
    }
}

private fun worstAuroraComposite(
    base: Color,
    primary: Color,
    companion: Color,
    triadic: Color,
    neutral: Color,
    alphas: AuroraPoolAlphas,
    text: Color,
): Color {
    val p1 = primary.copy(alpha = alphas.primary).compositeOver(base)
    val p2 = companion.copy(alpha = alphas.companion).compositeOver(base)
    val p3 = triadic.copy(alpha = alphas.triadic).compositeOver(base)
    val p4 = neutral.copy(alpha = alphas.neutral).compositeOver(base)
    val p12 = companion.copy(alpha = alphas.companion).compositeOver(p1)
    val p13 = triadic.copy(alpha = alphas.triadic).compositeOver(p1)
    val p123 = triadic.copy(alpha = alphas.triadic).compositeOver(p12)
    val pAll = neutral.copy(alpha = alphas.neutral).compositeOver(p123)
    return listOf(base, p1, p2, p3, p4, p12, p13, p123, pAll)
        .minBy { contrastRatio(text, it) }
}

private fun auroraPoolAlphasForContrast(
    base: Color,
    palette: ModexPalette,
    primary: Color,
    companion: Color,
    triadic: Color,
    neutral: Color,
    enhancedEffects: Boolean,
    intensity: ModexBackdropIntensity,
): AuroraPoolAlphas {
    val raw = rawAuroraPoolAlphas(palette, enhancedEffects, intensity)
    if (intensity == ModexBackdropIntensity.OFF) return raw
    val minBackdropText = 4.7f
    val rawSubBase = contrastRatio(palette.subtext, base)
    val minBackdropSub = if (rawSubBase >= 4.55f) 4.55f else (rawSubBase - 0.05f).coerceAtLeast(3.0f)
    val softSurfaceFill = modexGlassSurfaceColor(
        base = palette.surface,
        palette = palette,
        uiStyle = ModexUiStyle.GLASSY,
        strong = false,
        enhancedEffects = enhancedEffects,
    )
    fun passes(scale: Float): Boolean {
        val scaled = AuroraPoolAlphas(
            primary = raw.primary * scale,
            companion = raw.companion * scale,
            triadic = raw.triadic * scale,
            neutral = raw.neutral * scale,
        )
        val worstTextBg = worstAuroraComposite(base, primary, companion, triadic, neutral, scaled, palette.text)
        if (contrastRatio(palette.text, worstTextBg) < minBackdropText) return false
        val worstSubBg = worstAuroraComposite(base, primary, companion, triadic, neutral, scaled, palette.subtext)
        if (contrastRatio(palette.subtext, worstSubBg) < minBackdropSub) return false
        val cardEffective = softSurfaceFill.compositeOver(worstSubBg)
        return contrastRatio(palette.subtext, cardEffective) >= 4.55f
    }
    if (passes(1f)) return raw
    var lo = 0.0f
    var hi = 1.0f
    repeat(10) {
        val mid = (lo + hi) * 0.5f
        if (passes(mid)) lo = mid else hi = mid
    }
    return AuroraPoolAlphas(
        primary = raw.primary * lo,
        companion = raw.companion * lo,
        triadic = raw.triadic * lo,
        neutral = raw.neutral * lo,
    )
}

internal fun sessionAuroraOffset(sessionKey: String): Pair<Float, Float> {
    if (sessionKey.isBlank()) return 0f to 0f
    var hash = -2128831035
    for (ch in sessionKey) {
        hash = hash xor ch.code
        hash *= 16777619
    }
    val u1 = ((hash ushr 0) and 0xFFFF) / 65535f
    val u2 = ((hash ushr 16) and 0xFFFF) / 65535f
    return ((u1 * 2f - 1f) * 0.08f) to ((u2 * 2f - 1f) * 0.08f)
}

internal fun ambientBackdropPeakColor(
    base: Color,
    palette: ModexPalette,
    syntax: SyntaxPalette,
    enhancedEffects: Boolean = true,
    intensity: ModexBackdropIntensity = ModexBackdropIntensity.VIVID,
): Color {
    if (intensity == ModexBackdropIntensity.OFF) return base
    val harmony = deriveAccentHarmony(palette.accent, palette.isDark)
    val bloomPrimary = auroraBloomPigment(palette.accent, palette.isDark)
    val bloomCompanion = auroraBloomPigment(harmony.first, palette.isDark)
    val bloomTriadic = auroraBloomPigment(harmony.third, palette.isDark)
    val neutralColor = if (palette.isDark) palette.overlay else Color.White
    val alphas = auroraPoolAlphasForContrast(
        base = base,
        palette = palette,
        primary = bloomPrimary,
        companion = bloomCompanion,
        triadic = bloomTriadic,
        neutral = neutralColor,
        enhancedEffects = enhancedEffects,
        intensity = intensity,
    )
    return worstAuroraComposite(
        base = base,
        primary = bloomPrimary,
        companion = bloomCompanion,
        triadic = bloomTriadic,
        neutral = neutralColor,
        alphas = alphas,
        text = palette.text,
    )
}

private class AuroraBrushCache {
    private val poolStops = Array(4) {
        arrayOf(
            0f to Color.Transparent,
            0.36f to Color.Transparent,
            0.72f to Color.Transparent,
            1f to Color.Transparent,
        )
    }
    private val poolColors = Array(4) { Color.Unspecified }
    private val poolMidColors = Array(4) { Color.Unspecified }
    private val poolBrushes = arrayOfNulls<Brush>(4)

    fun brushFor(index: Int, centerColor: Color, mid1Color: Color, mid2Color: Color): Brush {
        val cached = poolBrushes[index]
        if (cached != null && poolColors[index] == centerColor && poolMidColors[index] == mid1Color) {
            return cached
        }
        val stops = poolStops[index]
        stops[0] = 0f to centerColor
        stops[1] = 0.36f to mid1Color
        stops[2] = 0.72f to mid2Color
        stops[3] = 1f to Color.Transparent
        val brush = Brush.radialGradient(
            colorStops = stops,
            center = Offset.Zero,
            radius = 1f,
        )
        poolColors[index] = centerColor
        poolMidColors[index] = mid1Color
        poolBrushes[index] = brush
        return brush
    }
}

private fun androidx.compose.ui.graphics.drawscope.DrawScope.drawAuroraPool(
    brush: Brush,
    cx: Float,
    cy: Float,
    rx: Float,
    ry: Float,
    w: Float,
    h: Float,
) {
    val safeRx = rx.coerceAtLeast(1f)
    val safeRy = ry.coerceAtLeast(1f)
    withTransform({
        translate(left = cx, top = cy)
        scale(scaleX = safeRx, scaleY = safeRy, pivot = Offset.Zero)
    }) {
        drawRect(
            brush = brush,
            topLeft = Offset(-cx / safeRx, -cy / safeRy),
            size = Size(w / safeRx, h / safeRy),
        )
    }
}

private fun androidx.compose.ui.graphics.drawscope.DrawScope.drawAuroraBackdrop(
    palette: ModexPalette,
    primary: Color,
    companion: Color,
    companionEdge: Color,
    triadic: Color,
    neutralColor: Color,
    alphas: AuroraPoolAlphas,
    brushCache: AuroraBrushCache,
    intensity: ModexBackdropIntensity,
    offsetX: Float,
    offsetY: Float,
    phase: Float,
) {
    drawRect(color = palette.base)
    if (intensity == ModexBackdropIntensity.OFF) return
    val w = size.width
    val h = size.height
    if (w <= 0f || h <= 0f) return
    val sinP = sin(phase)
    val cosP = cos(phase)
    val sinP2 = sin(phase * 0.8f + 1.3f)
    val cosP2 = cos(phase * 0.9f + 2.1f)
    val driftScale = if (phase == 0f) 0f else 1f
    val rBreath = 1f + sinP * 0.05f * driftScale

    val p1Color = primary.copy(alpha = alphas.primary)
    val p1Mid1 = p1Color.copy(alpha = alphas.primary * 0.52f)
    val p1Mid2 = p1Color.copy(alpha = alphas.primary * 0.12f)
    val p2Color = companion.copy(alpha = alphas.companion)
    val p2Mid1 = p2Color.copy(alpha = alphas.companion * 0.52f)
    val p2Mid2 = p2Color.copy(alpha = alphas.companion * 0.12f)
    val p3Color = companionEdge.copy(alpha = alphas.triadic)
    val p3Mid1 = p3Color.copy(alpha = alphas.triadic * 0.52f)
    val p3Mid2 = p3Color.copy(alpha = alphas.triadic * 0.12f)
    val p4Color = triadic.copy(alpha = alphas.neutral)
    val p4Mid1 = p4Color.copy(alpha = alphas.neutral * 0.52f)
    val p4Mid2 = p4Color.copy(alpha = alphas.neutral * 0.12f)

    // Pool 1: Primary — Upper-Right Crown Crescent
    drawAuroraPool(
        brush = brushCache.brushFor(0, p1Color, p1Mid1, p1Mid2),
        cx = w * (0.90f + offsetX * 0.7f + sinP * 0.04f * driftScale).coerceIn(-0.10f, 1.10f),
        cy = h * (0.04f + offsetY * 0.5f + cosP * 0.03f * driftScale).coerceIn(-0.10f, 1.10f),
        rx = w * 0.96f * rBreath,
        ry = h * 0.30f * rBreath,
        w = w,
        h = h,
    )
    // Pool 2: Companion — Lower-Left & Bottom Horizon Wave
    drawAuroraPool(
        brush = brushCache.brushFor(1, p2Color, p2Mid1, p2Mid2),
        cx = w * (0.12f - offsetX * 0.7f - sinP * 0.04f * driftScale).coerceIn(-0.10f, 1.10f),
        cy = h * (0.98f - offsetY * 0.4f - cosP2 * 0.03f * driftScale).coerceIn(-0.10f, 1.10f),
        rx = w * 1.15f * (1f - sinP * 0.04f * driftScale),
        ry = h * 0.34f,
        w = w,
        h = h,
    )
    // Pool 3: Opposite-Analogous companionEdge — Lower-Right Horizon Kiss
    drawAuroraPool(
        brush = brushCache.brushFor(2, p3Color, p3Mid1, p3Mid2),
        cx = w * (0.94f + offsetY * 0.6f + cosP2 * 0.03f * driftScale).coerceIn(-0.10f, 1.10f),
        cy = h * (0.90f - offsetX * 0.4f + sinP2 * 0.03f * driftScale).coerceIn(-0.10f, 1.10f),
        rx = w * 0.76f,
        ry = h * 0.25f,
        w = w,
        h = h,
    )
    // Pool 4: Subtle Upper-Left Rim Whisper
    drawAuroraPool(
        brush = brushCache.brushFor(3, p4Color, p4Mid1, p4Mid2),
        cx = w * (0.04f - offsetY * 0.5f + sinP2 * 0.02f * driftScale).coerceIn(-0.10f, 1.10f),
        cy = h * (0.24f + offsetX * 0.4f + cosP * 0.02f * driftScale).coerceIn(-0.10f, 1.10f),
        rx = w * 0.52f,
        ry = h * 0.19f,
        w = w,
        h = h,
    )
}

internal fun Modifier.modexAmbientGlassBackdrop(
    palette: ModexPalette,
    syntax: SyntaxPalette,
    uiStyle: ModexUiStyle,
    enhancedEffects: Boolean,
    intensity: ModexBackdropIntensity = ModexBackdropIntensity.VIVID,
    sessionKey: String = "",
    isPlanMode: Boolean = false,
    isWorking: Boolean = false,
): Modifier {
    if (uiStyle == ModexUiStyle.BASIC || intensity == ModexBackdropIntensity.OFF) {
        return this.background(palette.base)
    }
    val harmony = deriveAccentHarmony(palette.accent, palette.isDark)
    val primary = auroraBloomPigment(
        if (isPlanMode) lerp(palette.accent, palette.planAccent, 0.55f) else palette.accent,
        palette.isDark,
    )
    val companion = auroraBloomPigment(
        if (isPlanMode) lerp(harmony.first, palette.planAccent, 0.72f) else harmony.first,
        palette.isDark,
    )
    val companionEdge = auroraBloomPigment(
        if (isPlanMode) lerp(harmony.second, palette.planAccent, 0.52f) else harmony.second,
        palette.isDark,
    )
    val triadic = auroraBloomPigment(
        if (isPlanMode) lerp(harmony.third, harmony.second, 0.50f) else harmony.third,
        palette.isDark,
    )
    val neutralColor = if (palette.isDark) palette.overlay else Color.White
    val alphas = auroraPoolAlphasForContrast(
        base = palette.base,
        palette = palette,
        primary = primary,
        companion = companion,
        triadic = triadic,
        neutral = neutralColor,
        enhancedEffects = enhancedEffects,
        intensity = intensity,
    )
    val brushCache = AuroraBrushCache()
    val (offsetX, offsetY) = sessionAuroraOffset(sessionKey)
    val staticPhase = if (isWorking && enhancedEffects) 0.45f else 0f
    return this.drawBehind {
        drawAuroraBackdrop(
            palette = palette,
            primary = primary,
            companion = companion,
            companionEdge = companionEdge,
            triadic = triadic,
            neutralColor = neutralColor,
            alphas = alphas,
            brushCache = brushCache,
            intensity = intensity,
            offsetX = offsetX,
            offsetY = offsetY,
            phase = staticPhase,
        )
    }
}

@Composable
internal fun Modifier.modexAmbientGlassBackdrop(
    sessionKey: String = "",
    isPlanMode: Boolean = false,
    isWorking: Boolean = false,
): Modifier {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhancedEffects = LocalModexEnhancedEffects.current
    val intensity = LocalModexBackdropIntensity.current
    if (uiStyle == ModexUiStyle.BASIC || intensity == ModexBackdropIntensity.OFF) {
        return this.background(palette.base)
    }
    val harmony = remember(palette.accent, palette.isDark) {
        deriveAccentHarmony(palette.accent, palette.isDark)
    }
    val (offsetX, offsetY) = remember(sessionKey) { sessionAuroraOffset(sessionKey) }
    val normalPrimary = remember(palette.accent, palette.isDark) {
        auroraBloomPigment(palette.accent, palette.isDark)
    }
    val normalCompanion = remember(harmony.first, palette.isDark) {
        auroraBloomPigment(harmony.first, palette.isDark)
    }
    val normalCompanionEdge = remember(harmony.second, palette.isDark) {
        auroraBloomPigment(harmony.second, palette.isDark)
    }
    val normalTriadic = remember(harmony.third, palette.isDark) {
        auroraBloomPigment(harmony.third, palette.isDark)
    }
    val targetPrimary = remember(palette.accent, palette.planAccent, palette.isDark, isPlanMode) {
        if (isPlanMode) auroraBloomPigment(lerp(palette.accent, palette.planAccent, 0.55f), palette.isDark)
        else normalPrimary
    }
    val targetCompanion = remember(harmony.first, palette.planAccent, palette.isDark, isPlanMode) {
        if (isPlanMode) auroraBloomPigment(lerp(harmony.first, palette.planAccent, 0.72f), palette.isDark)
        else normalCompanion
    }
    val targetCompanionEdge = remember(harmony.second, palette.planAccent, palette.isDark, isPlanMode) {
        if (isPlanMode) auroraBloomPigment(lerp(harmony.second, palette.planAccent, 0.52f), palette.isDark)
        else normalCompanionEdge
    }
    val targetTriadic = remember(harmony.third, harmony.second, palette.isDark, isPlanMode) {
        if (isPlanMode) auroraBloomPigment(lerp(harmony.third, harmony.second, 0.50f), palette.isDark)
        else normalTriadic
    }
    val colorSpec = if (enhancedEffects) {
        tween<Color>(durationMillis = 520, easing = FastOutSlowInEasing)
    } else {
        snap()
    }
    val primaryState: State<Color> = animateColorAsState(targetPrimary, colorSpec, label = "auroraPrimary")
    val companionState: State<Color> = animateColorAsState(targetCompanion, colorSpec, label = "auroraCompanion")
    val companionEdgeState: State<Color> = animateColorAsState(targetCompanionEdge, colorSpec, label = "auroraCompanionEdge")
    val triadicState: State<Color> = animateColorAsState(targetTriadic, colorSpec, label = "auroraTriadic")
    val neutralColor = if (palette.isDark) palette.overlay else Color.White
    val alphas = remember(palette, syntax, intensity, enhancedEffects, isPlanMode) {
        val normal = auroraPoolAlphasForContrast(
            base = palette.base,
            palette = palette,
            primary = normalPrimary,
            companion = normalCompanion,
            triadic = normalTriadic,
            neutral = neutralColor,
            enhancedEffects = enhancedEffects,
            intensity = intensity,
        )
        if (!isPlanMode) {
            normal
        } else {
            val plan = auroraPoolAlphasForContrast(
                base = palette.base,
                palette = palette,
                primary = targetPrimary,
                companion = targetCompanion,
                triadic = targetTriadic,
                neutral = neutralColor,
                enhancedEffects = enhancedEffects,
                intensity = intensity,
            )
            AuroraPoolAlphas(
                primary = min(normal.primary, plan.primary),
                companion = min(normal.companion, plan.companion),
                triadic = min(normal.triadic, plan.triadic),
                neutral = min(normal.neutral, plan.neutral),
            )
        }
    }
    val brushCache = remember { AuroraBrushCache() }
    val breathePhase: State<Float>? = if (isWorking && enhancedEffects) {
        val transition = rememberInfiniteTransition(label = "auroraBreathe")
        transition.animateFloat(
            initialValue = 0f,
            targetValue = (2.0 * Math.PI).toFloat(),
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 16000, easing = LinearEasing),
                repeatMode = RepeatMode.Restart,
            ),
            label = "auroraBreathePhase",
        )
    } else {
        null
    }
    return this.drawBehind {
        // Read animated State values strictly inside drawBehind for 0 recomposition per frame.
        drawAuroraBackdrop(
            palette = palette,
            primary = primaryState.value,
            companion = companionState.value,
            companionEdge = companionEdgeState.value,
            triadic = triadicState.value,
            neutralColor = neutralColor,
            alphas = alphas,
            brushCache = brushCache,
            intensity = intensity,
            offsetX = offsetX,
            offsetY = offsetY,
            phase = breathePhase?.value ?: 0f,
        )
    }
}

internal fun Modifier.modexGlassSheen(
    shape: Shape,
    palette: ModexPalette,
    uiStyle: ModexUiStyle,
    enhancedEffects: Boolean,
    strong: Boolean = false,
): Modifier {
    if (uiStyle == ModexUiStyle.BASIC || !enhancedEffects) return this
    val peakAlpha = if (palette.isDark) {
        if (strong) 0.055f else 0.038f
    } else {
        if (strong) 0.22f else 0.14f
    }
    val endStop = if (palette.isDark) 0.38f else 0.32f
    return this.drawBehind {
        val h = size.height.coerceAtLeast(1f)
        drawOutline(
            outline = shape.createOutline(size, layoutDirection, this),
            brush = Brush.verticalGradient(
                0f to Color.White.copy(alpha = peakAlpha),
                endStop to Color.Transparent,
                endY = h,
            ),
        )
    }
}

@Composable
internal fun Modifier.modexGlassSheen(
    shape: Shape,
    palette: ModexPalette = LocalModexPalette.current,
    strong: Boolean = false,
): Modifier = modexGlassSheen(
    shape = shape,
    palette = palette,
    uiStyle = LocalModexUiStyle.current,
    enhancedEffects = LocalModexEnhancedEffects.current,
    strong = strong,
)

internal fun modexGlassBorder(
    palette: ModexPalette,
    uiStyle: ModexUiStyle,
    accent: Color? = null,
    enhancedEffects: Boolean = true,
): BorderStroke {
    if (accent != null && accent != Color.Unspecified) {
        if (uiStyle == ModexUiStyle.GLASSY && enhancedEffects) {
            val opaqueAccent = accent.copy(alpha = 1f)
            val topColor = lerp(opaqueAccent, Color.White, 0.32f).copy(alpha = accent.alpha)
            val bottomColor = (if (palette.isDark) lerp(palette.base, opaqueAccent, 0.72f) else opaqueAccent)
                .copy(alpha = accent.alpha)
            return BorderStroke(0.75.dp, Brush.verticalGradient(listOf(topColor, bottomColor)))
        }
        val borderColor = if (uiStyle == ModexUiStyle.GLASSY && palette.isDark) {
            lerp(palette.base, accent, 0.85f)
        } else {
            accent
        }
        return BorderStroke(if (uiStyle == ModexUiStyle.GLASSY) 0.75.dp else 0.5.dp, borderColor)
    }
    if (uiStyle == ModexUiStyle.BASIC) {
        return BorderStroke(0.5.dp, softHairline(palette))
    }
    if (!enhancedEffects) {
        val rim = if (palette.isDark) {
            lerp(palette.hairline, Color.White, 0.10f).copy(alpha = 0.72f)
        } else {
            lerp(palette.hairline, Color.Black, 0.06f).copy(alpha = 0.78f)
        }
        return BorderStroke(0.75.dp, rim)
    }
    val topColor = if (palette.isDark) {
        Color.White.copy(alpha = if (palette.base == Color.Black) 0.24f else 0.20f)
    } else {
        Color.White.copy(alpha = 0.88f)
    }
    val bottomColor = if (palette.isDark) {
        palette.hairline.copy(alpha = 0.55f)
    } else {
        lerp(palette.hairline, Color.Black, 0.08f).copy(alpha = 0.60f)
    }
    return BorderStroke(
        0.75.dp,
        Brush.verticalGradient(listOf(topColor, bottomColor)),
    )
}

@Composable
internal fun modexGlassBorder(
    palette: ModexPalette = LocalModexPalette.current,
    accent: Color? = null,
): BorderStroke = modexGlassBorder(
    palette = palette,
    uiStyle = LocalModexUiStyle.current,
    accent = accent,
    enhancedEffects = LocalModexEnhancedEffects.current,
)

internal fun modexGlassActionButtonBorder(
    palette: ModexPalette,
    accent: Color,
    uiStyle: ModexUiStyle,
    enhancedEffects: Boolean = true,
): BorderStroke? {
    if (uiStyle == ModexUiStyle.BASIC || accent == Color.Unspecified || accent.alpha == 0f) return null
    val opaqueAccent = accent.copy(alpha = 1f)
    if (!enhancedEffects) {
        val rim = (if (palette.isDark) lerp(opaqueAccent, Color.White, 0.16f) else lerp(opaqueAccent, Color.Black, 0.12f))
            .copy(alpha = accent.alpha)
        return BorderStroke(0.75.dp, rim)
    }
    val topColor = lerp(opaqueAccent, Color.White, if (palette.isDark) 0.38f else 0.45f)
        .copy(alpha = accent.alpha)
    val bottomColor = (if (palette.isDark) {
        lerp(palette.crust, opaqueAccent, 0.72f)
    } else {
        lerp(Color.Black, opaqueAccent, 0.80f)
    }).copy(alpha = accent.alpha)
    return BorderStroke(0.75.dp, Brush.verticalGradient(listOf(topColor, bottomColor)))
}

@Composable
internal fun modexGlassActionButtonBorder(
    accent: Color,
    palette: ModexPalette = LocalModexPalette.current,
): BorderStroke? = modexGlassActionButtonBorder(
    palette = palette,
    accent = accent,
    uiStyle = LocalModexUiStyle.current,
    enhancedEffects = LocalModexEnhancedEffects.current,
)

@Composable
internal fun Modifier.modexGlassChrome(
    base: Color = LocalModexPalette.current.mantle,
    shape: Shape = RoundedCornerShape(16.dp),
    palette: ModexPalette = LocalModexPalette.current,
    strong: Boolean = false,
    accent: Color? = null,
): Modifier {
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val fill = modexGlassSurfaceColor(base, palette, uiStyle, strong = strong, enhancedEffects = enhanced)
    val borderStroke = modexGlassBorder(palette, uiStyle, accent = accent, enhancedEffects = enhanced)
    return this
        .clip(shape)
        .background(fill, shape)
        .modexGlassSheen(shape, palette, uiStyle, enhancedEffects = enhanced, strong = strong)
        .border(borderStroke, shape)
}

@Composable
internal fun ModexGlassCard(
    modifier: Modifier = Modifier,
    shape: Shape = RoundedCornerShape(16.dp),
    baseColor: Color = if (LocalModexPalette.current.isDark) LocalModexPalette.current.surface else LocalModexPalette.current.mantle,
    accent: Color? = null,
    strong: Boolean = false,
    content: @Composable () -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val fill = modexGlassSurfaceColor(baseColor, palette, uiStyle, strong = strong, enhancedEffects = enhanced)
    val borderStroke = modexGlassBorder(palette, uiStyle, accent = accent, enhancedEffects = enhanced)
    Surface(
        color = fill,
        contentColor = palette.text,
        shape = shape,
        tonalElevation = 0.dp,
        shadowElevation = 0.dp,
        border = borderStroke,
        modifier = modifier,
    ) {
        Box(
            modifier = Modifier.modexGlassSheen(
                shape = shape,
                palette = palette,
                uiStyle = uiStyle,
                enhancedEffects = enhanced,
                strong = strong,
            ),
            propagateMinConstraints = true,
        ) {
            content()
        }
    }
}

@Composable
internal fun ModexGlassTopBarDivider(
    palette: ModexPalette = LocalModexPalette.current,
    uiStyle: ModexUiStyle = LocalModexUiStyle.current,
    enhanced: Boolean = LocalModexEnhancedEffects.current,
) {
    if (uiStyle == ModexUiStyle.GLASSY && enhanced) {
        val edge = Color.Transparent
        val peak = if (palette.isDark) Color.White.copy(alpha = 0.08f) else Color.White.copy(alpha = 0.36f)
        Box(
            Modifier
                .fillMaxWidth()
                .height(0.75.dp)
                .background(Brush.horizontalGradient(listOf(edge, peak, edge))),
        )
    } else {
        HorizontalDivider(
            thickness = 0.5.dp,
            color = if (uiStyle == ModexUiStyle.GLASSY) softHairline(palette) else palette.hairline,
        )
    }
}

@Composable
internal fun ModexGlassTopBar(
    modifier: Modifier = Modifier,
    applyStatusBarPadding: Boolean = true,
    applyHorizontalCutoutPadding: Boolean = true,
    showDivider: Boolean = true,
    content: @Composable ColumnScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val glassy = uiStyle == ModexUiStyle.GLASSY
    val liveBlur = glassy && LocalLiquidGlassBackdrop.current?.active == true
    Box(
        modifier = modifier
            .fillMaxWidth()
            .let { if (liveBlur) it.modexLiquidGlassEdgeCurtain(fromTop = true) else it },
    ) {
        Surface(
            color = if (glassy) Color.Transparent else palette.base,
            contentColor = palette.text,
            tonalElevation = 0.dp,
            shadowElevation = 0.dp,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .let {
                        if (glassy && !liveBlur) {
                            it.background(modexGlassEdgeBarBrush(palette, uiStyle, enhanced, fromTop = true))
                        } else {
                            it
                        }
                    },
            ) {
                Column(
                    Modifier
                        .fillMaxWidth()
                        .let { if (applyStatusBarPadding) it.statusBarsPadding() else it }
                        .let { if (applyHorizontalCutoutPadding) it.modexSymmetricCutoutHorizontalPadding() else it },
                    content = content,
                )
                if (showDivider && !glassy) {
                    ModexGlassTopBarDivider(palette, uiStyle, enhanced)
                }
            }
        }
    }
}

@Composable
internal fun ModexGlassBottomBar(
    modifier: Modifier = Modifier,
    applyNavigationBarPadding: Boolean = true,
    applyImePadding: Boolean = false,
    applyHorizontalCutoutPadding: Boolean = true,
    showDivider: Boolean = true,
    subtle: Boolean = false,
    content: @Composable ColumnScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val glassy = uiStyle == ModexUiStyle.GLASSY
    val liveBlur = glassy && LocalLiquidGlassBackdrop.current?.active == true
    Box(
        modifier = modifier
            .fillMaxWidth()
            .let { if (liveBlur) it.modexLiquidGlassEdgeCurtain(fromTop = false, subtle = subtle) else it },
    ) {
        Surface(
            color = if (glassy) Color.Transparent else palette.mantle,
            contentColor = palette.text,
            tonalElevation = 0.dp,
            shadowElevation = 0.dp,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .let {
                        if (glassy && !liveBlur) {
                            it.background(modexGlassEdgeBarBrush(palette, uiStyle, enhanced, fromTop = false))
                        } else {
                            it
                        }
                    },
            ) {
                if (showDivider && !glassy) {
                    HorizontalDivider(thickness = 0.5.dp, color = palette.hairline)
                }
                Column(
                    Modifier
                        .fillMaxWidth()
                        .let { if (applyNavigationBarPadding) it.navigationBarsPadding() else it }
                        .let { if (applyImePadding) it.imePadding() else it }
                        .let { if (applyHorizontalCutoutPadding) it.modexSymmetricCutoutHorizontalPadding() else it },
                    content = content,
                )
            }
        }
    }
}

internal data class ModexPressIndication(private val overlayColor: Color) : IndicationNodeFactory {
    override fun create(interactionSource: InteractionSource): DelegatableNode =
        PressOverlayNode(interactionSource, overlayColor)

    private class PressOverlayNode(
        private val interactionSource: InteractionSource,
        private val overlayColor: Color,
    ) : Modifier.Node(), DrawModifierNode {
        private var pressCount = 0

        override fun onAttach() {
            pressCount = 0
            coroutineScope.launch {
                interactionSource.interactions.collect { interaction ->
                    val prev = pressCount > 0
                    when (interaction) {
                        is PressInteraction.Press -> pressCount++
                        is PressInteraction.Release, is PressInteraction.Cancel ->
                            pressCount = (pressCount - 1).coerceAtLeast(0)
                    }
                    if ((pressCount > 0) != prev) invalidateDraw()
                }
            }
        }

        override fun onDetach() {
            pressCount = 0
        }

        override fun onReset() {
            pressCount = 0
            super.onReset()
        }

        override fun ContentDrawScope.draw() {
            drawContent()
            if (pressCount > 0) {
                drawRect(color = overlayColor)
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun ModexTheme(
    palette: ModexPalette = CatppuccinMochaPalette,
    syntax: SyntaxPalette = CatppuccinMochaSyntax,
    uiStyle: ModexUiStyle = ModexUiStyle.GLASSY,
    enhancedEffects: Boolean = true,
    backdropIntensity: ModexBackdropIntensity = ModexBackdropIntensity.VIVID,
    content: @Composable () -> Unit,
) {
    val scheme = if (palette.isDark) {
        val primaryContainerBg = lerp(palette.base, palette.accent, 0.22f)
        val errorContainerBg = lerp(palette.base, palette.danger, 0.22f)
        darkColorScheme(
            primary = palette.accent, onPrimary = palette.onAccent,
            primaryContainer = primaryContainerBg, onPrimaryContainer = palette.text,
            secondary = palette.accent, onSecondary = palette.onAccent,
            secondaryContainer = primaryContainerBg, onSecondaryContainer = palette.text,
            background = palette.base, onBackground = palette.text,
            surface = palette.base, onSurface = palette.text, onSurfaceVariant = palette.subtext,
            surfaceTint = palette.base,
            surfaceContainerLowest = palette.crust,
            surfaceContainerLow = palette.base,
            surfaceContainer = palette.mantle,
            surfaceContainerHigh = palette.base,
            surfaceContainerHighest = palette.surface,
            outline = palette.overlay, outlineVariant = palette.hairline,
            error = palette.danger, onError = contrastInkFor(palette.danger),
            errorContainer = errorContainerBg, onErrorContainer = palette.text,
        )
    } else {
        val primaryContainerBg = lerp(palette.base, palette.accent, 0.14f)
        val errorContainerBg = lerp(palette.base, palette.danger, 0.14f)
        lightColorScheme(
            primary = palette.accent, onPrimary = palette.onAccent,
            primaryContainer = primaryContainerBg, onPrimaryContainer = palette.text,
            secondary = palette.accent, onSecondary = palette.onAccent,
            secondaryContainer = primaryContainerBg, onSecondaryContainer = palette.text,
            background = palette.base, onBackground = palette.text,
            surface = palette.base, onSurface = palette.text, onSurfaceVariant = palette.subtext,
            surfaceTint = palette.base,
            surfaceContainerLowest = palette.crust,
            surfaceContainerLow = palette.base,
            surfaceContainer = palette.mantle,
            surfaceContainerHigh = palette.base,
            surfaceContainerHighest = palette.surface,
            outline = palette.overlay, outlineVariant = palette.hairline,
            error = palette.danger, onError = contrastInkFor(palette.danger),
            errorContainer = errorContainerBg, onErrorContainer = palette.text,
        )
    }
    val pressIndication = ModexPressIndication(
        overlayColor = if (palette.isDark) Color.White.copy(alpha = 0.08f) else Color.Black.copy(alpha = 0.06f),
    )
    CompositionLocalProvider(
        LocalModexPalette provides palette,
        LocalSyntaxPalette provides syntax,
        LocalModexUiStyle provides uiStyle,
        LocalModexEnhancedEffects provides enhancedEffects,
        LocalModexBackdropIntensity provides backdropIntensity,
    ) {
        MaterialTheme(
            colorScheme = scheme,
            shapes = Shapes(
                small = RoundedCornerShape(10.dp),
                medium = RoundedCornerShape(14.dp),
                large = RoundedCornerShape(16.dp),
                extraLarge = RoundedCornerShape(22.dp),
            ),
        ) {
            CompositionLocalProvider(
                LocalContentColor provides palette.text,
                LocalRippleConfiguration provides null,
                LocalIndication provides pressIndication,
                content = content,
            )
        }
    }
}
