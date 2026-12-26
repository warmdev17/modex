package dev.modex

import android.os.Build
import android.view.View
import android.view.Window
import android.view.WindowManager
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
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.drawOutline
import androidx.compose.ui.graphics.drawscope.ContentDrawScope
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.window.DialogWindowProvider
import androidx.core.view.WindowCompat
import kotlin.math.max
import kotlin.math.min
import androidx.compose.ui.node.DelegatableNode
import androidx.compose.ui.node.DrawModifierNode
import androidx.compose.ui.node.invalidateDraw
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

internal val LocalModexPalette = staticCompositionLocalOf { CatppuccinMochaPalette }
internal val LocalSyntaxPalette = staticCompositionLocalOf { CatppuccinMochaSyntax }
internal val LocalModexUiStyle = staticCompositionLocalOf { ModexUiStyle.GLASSY }
internal val LocalModexEnhancedEffects = staticCompositionLocalOf { true }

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
) {
    val view = LocalView.current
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
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            window.isStatusBarContrastEnforced = false
            window.isNavigationBarContrastEnforced = false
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
        !enhancedEffects && palette.isDark -> if (strong) 0.94f else 0.91f
        !enhancedEffects -> if (strong) 0.95f else 0.93f
        palette.isDark -> if (strong) 0.89f else 0.80f
        else -> if (strong) 0.91f else 0.85f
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
        !enhancedEffects -> lerp(palette.base, Color.White, 0.55f).copy(alpha = 0.70f)
        palette.isDark -> lerp(palette.surface, Color.White, 0.20f).copy(alpha = 0.22f)
        else -> lerp(palette.base, Color.White, 0.72f).copy(alpha = 0.50f)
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

private fun ambientBackdropPoolAlphas(
    palette: ModexPalette,
    enhancedEffects: Boolean,
): Triple<Float, Float, Float> {
    val isOled = palette.isDark && palette.base == Color.Black
    val topLeftAccentAlpha = when {
        !enhancedEffects -> if (palette.isDark) 0.05f else 0.04f
        isOled -> 0.10f
        palette.isDark -> 0.13f
        else -> 0.09f
    }
    val bottomRightOperatorAlpha = when {
        !enhancedEffects -> 0.03f
        isOled -> 0.06f
        palette.isDark -> 0.09f
        else -> 0.06f
    }
    val midLeftNeutralAlpha = when {
        !enhancedEffects -> if (palette.isDark) 0.02f else 0.08f
        palette.isDark -> 0.05f
        else -> 0.16f
    }
    return Triple(topLeftAccentAlpha, bottomRightOperatorAlpha, midLeftNeutralAlpha)
}

internal fun ambientBackdropPeakColor(
    base: Color,
    palette: ModexPalette,
    syntax: SyntaxPalette,
    enhancedEffects: Boolean = true,
): Color {
    val (accentAlpha, operatorAlpha, neutralAlpha) = ambientBackdropPoolAlphas(palette, enhancedEffects)
    val neutralColor = if (palette.isDark) palette.overlay else Color.White
    val accentPeak = palette.accent.copy(alpha = accentAlpha).compositeOver(base)
    val operatorPeak = syntax.operator.copy(alpha = operatorAlpha).compositeOver(base)
    val neutralPeak = neutralColor.copy(alpha = neutralAlpha).compositeOver(base)
    val accentOperatorOverlap = syntax.operator.copy(alpha = operatorAlpha).compositeOver(accentPeak)
    val fullOverlap = neutralColor.copy(alpha = neutralAlpha).compositeOver(accentOperatorOverlap)
    return listOf(accentPeak, operatorPeak, neutralPeak, accentOperatorOverlap, fullOverlap)
        .minBy { contrastRatio(palette.text, it) }
}

internal fun Modifier.modexAmbientGlassBackdrop(
    palette: ModexPalette,
    syntax: SyntaxPalette,
    uiStyle: ModexUiStyle,
    enhancedEffects: Boolean,
): Modifier {
    if (uiStyle == ModexUiStyle.BASIC) return this.background(palette.base)
    val (accentAlpha, operatorAlpha, neutralAlpha) = ambientBackdropPoolAlphas(palette, enhancedEffects)
    val topLeftColor = palette.accent.copy(alpha = accentAlpha)
    val bottomRightColor = syntax.operator.copy(alpha = operatorAlpha)
    val midLeftColor = (if (palette.isDark) palette.overlay else Color.White).copy(alpha = neutralAlpha)
    return this.drawBehind {
        drawRect(color = palette.base)
        val w = size.width
        val h = size.height
        val maxDim = max(w, h).coerceAtLeast(1f)
        drawRect(
            brush = Brush.radialGradient(
                colorStops = arrayOf(
                    0f to topLeftColor,
                    0.55f to topLeftColor.copy(alpha = accentAlpha * 0.35f),
                    1f to Color.Transparent,
                ),
                center = Offset(w * 0.14f, h * 0.08f),
                radius = maxDim * 0.72f,
            ),
        )
        drawRect(
            brush = Brush.radialGradient(
                colorStops = arrayOf(
                    0f to bottomRightColor,
                    0.55f to bottomRightColor.copy(alpha = operatorAlpha * 0.32f),
                    1f to Color.Transparent,
                ),
                center = Offset(w * 0.88f, h * 0.90f),
                radius = maxDim * 0.76f,
            ),
        )
        drawRect(
            brush = Brush.radialGradient(
                colorStops = arrayOf(
                    0f to midLeftColor,
                    1f to Color.Transparent,
                ),
                center = Offset(w * 0.10f, h * 0.52f),
                radius = maxDim * 0.56f,
            ),
        )
    }
}

@Composable
internal fun Modifier.modexAmbientGlassBackdrop(): Modifier = modexAmbientGlassBackdrop(
    palette = LocalModexPalette.current,
    syntax = LocalSyntaxPalette.current,
    uiStyle = LocalModexUiStyle.current,
    enhancedEffects = LocalModexEnhancedEffects.current,
)

internal fun Modifier.modexGlassSheen(
    shape: Shape,
    palette: ModexPalette,
    uiStyle: ModexUiStyle,
    enhancedEffects: Boolean,
    strong: Boolean = false,
): Modifier {
    if (uiStyle == ModexUiStyle.BASIC || !enhancedEffects) return this
    val peakAlpha = if (palette.isDark) {
        if (strong) 0.09f else 0.065f
    } else {
        if (strong) 0.55f else 0.42f
    }
    return this.drawBehind {
        val h = size.height.coerceAtLeast(1f)
        drawOutline(
            outline = shape.createOutline(size, layoutDirection, this),
            brush = Brush.verticalGradient(
                0f to Color.White.copy(alpha = peakAlpha),
                0.38f to Color.Transparent,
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
        val edge = softHairline(palette)
        val peak = if (palette.isDark) Color.White.copy(alpha = 0.20f) else Color.White.copy(alpha = 0.85f)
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
    val fill = if (glassy) {
        modexGlassSurfaceColor(palette.mantle, palette, uiStyle, strong = true, enhancedEffects = enhanced)
    } else {
        palette.base
    }
    Surface(
        color = fill,
        contentColor = palette.text,
        tonalElevation = 0.dp,
        shadowElevation = 0.dp,
        modifier = modifier.fillMaxWidth(),
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(RectangleShape, palette, uiStyle, enhancedEffects = enhanced, strong = true),
        ) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .let { if (applyStatusBarPadding) it.statusBarsPadding() else it }
                    .let { if (applyHorizontalCutoutPadding) it.modexSymmetricCutoutHorizontalPadding() else it },
                content = content,
            )
            if (showDivider) {
                ModexGlassTopBarDivider(palette, uiStyle, enhanced)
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
