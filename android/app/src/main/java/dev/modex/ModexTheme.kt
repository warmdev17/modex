package dev.modex

import android.os.Build
import android.view.View
import android.view.Window
import android.view.WindowManager
import androidx.compose.foundation.IndicationNodeFactory
import androidx.compose.foundation.LocalIndication
import androidx.compose.foundation.interaction.InteractionSource
import androidx.compose.foundation.interaction.PressInteraction
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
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

internal val LocalModexPalette = staticCompositionLocalOf { CatppuccinMochaPalette }
internal val LocalSyntaxPalette = staticCompositionLocalOf { CatppuccinMochaSyntax }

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
    color.alpha < 0.85f -> color.copy(alpha = (color.alpha + 0.14f).coerceAtMost(0.45f))
    !palette.isDark && color.luminance() >= 0.45f -> lerp(color, palette.hairline, 0.32f)
    !palette.isDark -> lerp(color, Color.Black, 0.20f)
    color.luminance() >= 0.25f -> lerp(color, palette.crust, 0.24f)
    else -> {
        val target = if (palette.overlay == color) palette.subtext else palette.overlay
        lerp(color, target, 0.35f)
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
    content: @Composable () -> Unit,
) {
    val scheme = if (palette.isDark) {
        val primaryContainerBg = lerp(palette.base, palette.accent, 0.22f)
        val errorContainerBg = lerp(palette.base, palette.danger, 0.22f)
        darkColorScheme(
            primary = palette.accent, onPrimary = palette.onAccent,
            primaryContainer = primaryContainerBg, onPrimaryContainer = palette.text,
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
