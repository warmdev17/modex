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
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shape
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
        !enhancedEffects -> if (strong) 0.94f else 0.90f
        palette.isDark -> if (strong) 0.88f else 0.78f
        else -> if (strong) 0.92f else 0.82f
    }
    val sheen = if (enhancedEffects) {
        if (palette.isDark) {
            if (strong) 0.06f else 0.035f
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

internal fun modexGlassBorder(
    palette: ModexPalette,
    uiStyle: ModexUiStyle,
    accent: Color? = null,
    enhancedEffects: Boolean = true,
): BorderStroke {
    if (accent != null && accent != Color.Unspecified) {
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
    val topSpecular = uiStyle == ModexUiStyle.GLASSY && enhanced && palette.isDark
    return this
        .clip(shape)
        .background(fill, shape)
        .then(
            if (topSpecular) {
                Modifier.drawWithContent {
                    drawContent()
                    val h = size.height.coerceAtLeast(1f)
                    drawRect(
                        brush = Brush.verticalGradient(
                            0f to Color.White.copy(alpha = 0.06f),
                            0.32f to Color.Transparent,
                            endY = h,
                        ),
                    )
                }
            } else Modifier,
        )
        .border(borderStroke, shape)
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
                LocalRippleConfiguration provides null,
                LocalIndication provides pressIndication,
                content = content,
            )
        }
    }
}
