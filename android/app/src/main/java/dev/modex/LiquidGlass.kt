package dev.modex

import android.graphics.RenderEffect as AndroidRenderEffect
import android.graphics.RuntimeShader
import android.graphics.Shader
import android.os.Build
import android.view.WindowManager
import androidx.annotation.RequiresApi
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.Paint
import androidx.compose.ui.graphics.RenderEffect as ComposeRenderEffect
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.asComposeRenderEffect
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.drawOutline
import androidx.compose.ui.graphics.drawscope.ContentDrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.layer.GraphicsLayer
import androidx.compose.ui.graphics.layer.drawLayer
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.graphics.rememberGraphicsLayer
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.node.DrawModifierNode
import androidx.compose.ui.node.GlobalPositionAwareModifierNode
import androidx.compose.ui.node.ModifierNodeElement
import androidx.compose.ui.node.invalidateDraw
import androidx.compose.ui.platform.InspectorInfo
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import java.util.function.Consumer
import kotlin.math.ceil
import kotlin.math.roundToInt

internal enum class LiquidGlassRole {
    COMPOSER,
    FLOATING_PILL,
    HEADER_CIRCLE,
}

internal fun supportsNativeBackdropBlur(sdkInt: Int = Build.VERSION.SDK_INT): Boolean =
    sdkInt >= Build.VERSION_CODES.S

internal fun supportsLiquidGlassShader(sdkInt: Int = Build.VERSION_CODES.TIRAMISU): Boolean =
    sdkInt >= Build.VERSION_CODES.TIRAMISU

internal fun modexSheetLiquidGlassColor(palette: ModexPalette): Color =
    if (palette.isDark) {
        lerp(palette.base, palette.surface, 0.24f).copy(alpha = 0.70f)
    } else {
        lerp(palette.base, Color.White, 0.26f).copy(alpha = 0.78f)
    }

internal data class LiquidGlassAccentGradient(
    val top: Color,
    val mid: Color,
    val bottom: Color,
)

internal fun modexLiquidGlassAccentGradient(
    fill: Color,
    contentColor: Color,
    palette: ModexPalette,
): LiquidGlassAccentGradient {
    val opaque = fill.copy(alpha = 1f)
    val darkInk = contentColor.luminance() < 0.35f
    return if (darkInk) {
        // Keep gradient strictly on the contrast-safe bright side of opaque fill for dark ink,
        // letting the curved Fresnel rim + upper gloss deliver sculpted Liquid Glass depth.
        LiquidGlassAccentGradient(
            top = lerp(opaque, Color.White, 0.16f).copy(alpha = 0.96f),
            mid = lerp(opaque, Color.White, 0.04f).copy(alpha = 0.96f),
            bottom = opaque.copy(alpha = if (palette.isDark) 0.98f else 0.96f),
        )
    } else {
        // Keep gradient strictly on the contrast-safe deep side of opaque fill for light/white ink.
        LiquidGlassAccentGradient(
            top = opaque.copy(alpha = if (palette.isDark) 0.96f else 0.98f),
            mid = lerp(opaque, Color.Black, 0.05f).copy(alpha = 0.98f),
            bottom = lerp(opaque, Color.Black, 0.16f).copy(alpha = 0.98f),
        )
    }
}

internal fun modexLiquidGlassSecondaryFill(
    palette: ModexPalette,
    enhancedEffects: Boolean = true,
): Color = when {
    !enhancedEffects && palette.isDark -> lerp(palette.surface, Color.White, 0.10f).copy(alpha = 0.48f)
    !enhancedEffects -> lerp(palette.mantle, palette.surface, 0.38f).copy(alpha = 0.64f)
    palette.isDark -> lerp(palette.surface, Color.White, 0.14f).copy(alpha = 0.38f)
    else -> lerp(palette.mantle, palette.surface, 0.32f).copy(alpha = 0.54f)
}

@Composable
internal fun Modifier.modexLiquidGlassButtonLook(
    shape: Shape,
    fill: Color,
    contentColor: Color,
    isAccent: Boolean,
    enabled: Boolean = true,
): Modifier {
    if (LocalModexUiStyle.current != ModexUiStyle.GLASSY ||
        !enabled ||
        fill == Color.Unspecified ||
        fill == Color.Transparent ||
        fill.alpha <= 0f
    ) {
        return this
    }
    val palette = LocalModexPalette.current
    val enhanced = LocalModexEnhancedEffects.current
    val accentGrad = if (isAccent && enhanced) {
        modexLiquidGlassAccentGradient(fill, contentColor, palette)
    } else {
        null
    }
    val glossPeakAlpha = when {
        isAccent -> 0.22f
        palette.isDark -> 0.08f
        else -> 0.14f
    }
    val glossStop = if (!isAccent && !palette.isDark) 0.34f else 0.48f
    val rimTopLeftAlpha = when {
        isAccent -> 0.56f
        palette.isDark -> 0.30f
        else -> 0.68f
    }
    val rimBotRightAlpha = when {
        isAccent -> 0.18f
        palette.isDark -> 0.10f
        else -> 0.09f
    }
    val rimBotRightColor = if (!isAccent && !palette.isDark) Color.Black else Color.White
    val rimWidth = if (!isAccent && !palette.isDark) 0.85.dp else 1.1.dp
    return this.drawWithContent {
        val outline = shape.createOutline(size, layoutDirection, this)
        if (accentGrad != null) {
            drawOutline(
                outline = outline,
                brush = Brush.verticalGradient(
                    0.0f to accentGrad.top,
                    0.46f to accentGrad.mid,
                    1.0f to accentGrad.bottom,
                    startY = 0f,
                    endY = size.height.coerceAtLeast(1f),
                ),
            )
        }
        drawContent()
        if (enhanced) {
            val h = size.height.coerceAtLeast(1f)
            drawOutline(
                outline = outline,
                brush = Brush.verticalGradient(
                    0.0f to Color.White.copy(alpha = glossPeakAlpha),
                    glossStop to Color.Transparent,
                    startY = 0f,
                    endY = h,
                ),
            )
            drawOutline(
                outline = outline,
                brush = Brush.linearGradient(
                    0.0f to Color.White.copy(alpha = rimTopLeftAlpha),
                    0.44f to Color.Transparent,
                    0.60f to Color.Transparent,
                    1.0f to rimBotRightColor.copy(alpha = rimBotRightAlpha),
                    start = Offset.Zero,
                    end = Offset(size.width.coerceAtLeast(1f), h),
                ),
                style = Stroke(width = rimWidth.toPx()),
            )
        }
    }
}

@Composable
internal fun rememberCrossWindowBlurEnabled(): Boolean {
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.S) return false
    val context = LocalContext.current
    val wm = remember(context) { context.getSystemService(WindowManager::class.java) }
    var enabled by remember(wm) {
        mutableStateOf(runCatching { wm?.isCrossWindowBlurEnabled == true }.getOrDefault(false))
    }
    DisposableEffect(wm, context) {
        if (wm == null) return@DisposableEffect onDispose { }
        val listener = Consumer<Boolean> { isEnabled -> enabled = isEnabled }
        val registered = runCatching {
            wm.addCrossWindowBlurEnabledListener(context.mainExecutor, listener)
            true
        }.getOrDefault(false)
        onDispose {
            if (registered) {
                runCatching { wm.removeCrossWindowBlurEnabledListener(listener) }
            }
        }
    }
    return enabled
}

@Composable
internal fun Modifier.modexScrollEdgeFeather(
    topFade: Dp = 14.dp,
    bottomFade: Dp = 14.dp,
): Modifier {
    if (LocalModexUiStyle.current != ModexUiStyle.GLASSY) return this
    if (topFade <= 0.dp && bottomFade <= 0.dp) return this
    return this
        .graphicsLayer { compositingStrategy = CompositingStrategy.Offscreen }
        .drawWithContent {
            drawContent()
            val h = size.height
            if (h <= 1f) return@drawWithContent
            val topFrac = if (topFade > 0.dp) (topFade.toPx() / h).coerceIn(0f, 0.25f) else 0f
            val botSpan = if (bottomFade > 0.dp) (bottomFade.toPx() / h).coerceIn(0f, 0.25f) else 0f
            val botFrac = (1f - botSpan).coerceIn(topFrac, 1f)
            val stops = ArrayList<Pair<Float, Color>>(4)
            if (topFrac > 0f) {
                stops.add(0f to Color.Transparent)
                stops.add(topFrac to Color.Black)
            } else {
                stops.add(0f to Color.Black)
            }
            if (botFrac < 1f) {
                stops.add(botFrac to Color.Black)
                stops.add(1f to Color.Transparent)
            } else {
                stops.add(1f to Color.Black)
            }
            drawRect(
                brush = Brush.verticalGradient(colorStops = stops.toTypedArray(), startY = 0f, endY = h),
                blendMode = BlendMode.DstIn,
            )
        }
}

internal fun modexLiquidGlassLensTintColor(
    palette: ModexPalette,
    role: LiquidGlassRole,
    pressed: Boolean = false,
    isPlanMode: Boolean = false,
    expanded: Boolean = false,
): Color {
    val base = when (role) {
        LiquidGlassRole.COMPOSER -> {
            val lifted = if (palette.isDark) {
                lerp(palette.mantle, palette.surface, if (isPlanMode) 0.24f else 0.36f)
            } else {
                lerp(Color.White, palette.base, 0.32f)
            }
            val tinted = if (isPlanMode) {
                val planPigment = auroraBloomPigment(palette.planAccent, palette.isDark)
                val mix = if (palette.isDark) {
                    if (!expanded) 0.14f else 0.09f
                } else {
                    if (!expanded) 0.10f else 0.06f
                }
                lerp(lifted, planPigment, mix)
            } else {
                lifted
            }
            val alpha = when {
                palette.isDark && expanded -> 0.60f
                palette.isDark -> 0.50f
                expanded -> 0.74f
                else -> 0.66f
            }
            tinted.copy(alpha = alpha)
        }
        LiquidGlassRole.FLOATING_PILL -> {
            if (palette.isDark) {
                lerp(palette.mantle, palette.surface, 0.40f).copy(alpha = 0.52f)
            } else {
                lerp(Color.White, palette.mantle, 0.24f).copy(alpha = 0.70f)
            }
        }
        LiquidGlassRole.HEADER_CIRCLE -> {
            if (palette.isDark) {
                lerp(palette.base, palette.surface, 0.45f).copy(alpha = 0.44f)
            } else {
                lerp(Color.White, palette.mantle, 0.28f).copy(alpha = 0.68f)
            }
        }
    }
    return if (pressed) pressedContainerColor(base, palette) else base
}

internal data class EdgeCurtainHoldFractions(
    val holdEndTop: Float,
    val holdStartBottom: Float,
)

internal fun computeEdgeCurtainHoldFractions(
    barHeightPx: Float,
    bleedPx: Float,
    innerInsetPx: Float = 0f,
): EdgeCurtainHoldFractions {
    val totalH = (barHeightPx + bleedPx).coerceAtLeast(1f)
    return if (bleedPx > 0f) {
        EdgeCurtainHoldFractions(
            holdEndTop = ((barHeightPx - innerInsetPx).coerceAtLeast(barHeightPx * 0.85f) / totalH)
                .coerceIn(0.65f, 0.98f),
            holdStartBottom = ((bleedPx + innerInsetPx).coerceAtMost(bleedPx + barHeightPx * 0.15f) / totalH)
                .coerceIn(0.02f, 0.35f),
        )
    } else {
        EdgeCurtainHoldFractions(holdEndTop = 0.85f, holdStartBottom = 0.15f)
    }
}

internal fun modexLiquidGlassEdgeCurtainTintBrush(
    palette: ModexPalette,
    fromTop: Boolean,
    subtle: Boolean = false,
    startY: Float = 0f,
    endY: Float = Float.POSITIVE_INFINITY,
    holdFrac: Float = if (fromTop) 0.82f else 0.18f,
): Brush = when {
    fromTop -> {
        val span = (1f - holdFrac).coerceAtLeast(0.01f)
        val mid = (holdFrac + span * 0.5f).coerceIn(holdFrac, 1f)
        Brush.verticalGradient(
            0.0f to palette.base.copy(alpha = if (palette.isDark) 0.42f else 0.56f),
            holdFrac to palette.base.copy(alpha = if (palette.isDark) 0.22f else 0.32f),
            mid to palette.base.copy(alpha = if (palette.isDark) 0.08f else 0.12f),
            1.0f to palette.base.copy(alpha = 0.0f),
            startY = startY,
            endY = endY,
        )
    }
    !subtle -> {
        val mid = (holdFrac * 0.5f).coerceIn(0f, holdFrac)
        Brush.verticalGradient(
            0.0f to palette.base.copy(alpha = 0.0f),
            mid to palette.base.copy(alpha = if (palette.isDark) 0.08f else 0.12f),
            holdFrac to palette.base.copy(alpha = if (palette.isDark) 0.22f else 0.32f),
            1.0f to palette.base.copy(alpha = if (palette.isDark) 0.44f else 0.58f),
            startY = startY,
            endY = endY,
        )
    }
    else -> {
        val mid = (holdFrac * 0.5f).coerceIn(0f, holdFrac)
        Brush.verticalGradient(
            0.0f to palette.base.copy(alpha = 0.0f),
            mid to palette.base.copy(alpha = if (palette.isDark) 0.05f else 0.08f),
            holdFrac to palette.base.copy(alpha = if (palette.isDark) 0.12f else 0.20f),
            1.0f to palette.base.copy(alpha = if (palette.isDark) 0.28f else 0.40f),
            startY = startY,
            endY = endY,
        )
    }
}

internal const val LIQUID_GLASS_LENS_AGSL = """
uniform shader content;
uniform float2 size;
uniform float2 pad;
uniform float2 totalSize;
uniform float cornerRadius;
uniform float bevelWidth;
uniform float refractStrength;
uniform float chromaticSpread;
uniform float4 tintColor;
uniform float isDark;
uniform float rimIntensity;

float roundedBoxSdf(float2 p, float2 halfSize, float radius) {
    float2 q = abs(p) - halfSize + radius;
    return length(max(q, float2(0.0))) + min(max(q.x, q.y), 0.0) - radius;
}

float2 roundedBoxGrad(float2 p, float2 halfSize, float radius) {
    float2 s = float2(p.x < 0.0 ? -1.0 : 1.0, p.y < 0.0 ? -1.0 : 1.0);
    float2 q = abs(p) - halfSize + radius;
    float2 qPos = max(q, float2(0.0));
    float qLen = length(qPos);
    if (qLen > 0.001) {
        return s * (qPos / qLen);
    }
    if (q.x > q.y) {
        return float2(s.x, 0.0);
    }
    return float2(0.0, s.y);
}

half4 main(float2 fragCoord) {
    float2 local = fragCoord - pad;
    float2 halfSize = max(size * 0.5, float2(1.0));
    float radius = clamp(cornerRadius, 1.0, min(halfSize.x, halfSize.y));
    float2 centered = local - halfSize;

    float sd = roundedBoxSdf(centered, halfSize, radius);
    float insideDist = max(-sd, 0.0);
    float safeBevel = max(bevelWidth, 1.0);
    float t = clamp(1.0 - insideDist / safeBevel, 0.0, 1.0);
    float bend = t * t * (3.0 - 2.0 * t);

    float2 grad = roundedBoxGrad(centered, halfSize, radius);
    float2 safeMin = float2(1.0);
    float2 safeMax = max(totalSize - float2(1.0), safeMin);

    float2 baseUv = clamp(fragCoord - grad * bend * refractStrength, safeMin, safeMax);
    float2 disp = grad * bend * chromaticSpread;
    float2 rUv = clamp(baseUv + disp, safeMin, safeMax);
    float2 bUv = clamp(baseUv - disp, safeMin, safeMax);

    float r = float(content.eval(rUv).r);
    float g = float(content.eval(baseUv).g);
    float b = float(content.eval(bUv).b);
    float3 refracted = float3(r, g, b);

    // Slight jewel-like vibrancy lift beneath the glass before applying theme tint.
    float luma = dot(refracted, float3(0.2126, 0.7152, 0.0722));
    float3 vibrant = clamp(mix(float3(luma), refracted, 1.18), 0.0, 1.0);
    float3 glassRgb = mix(vibrant, tintColor.rgb, clamp(tintColor.a, 0.0, 1.0));

    // Directional Fresnel specular rim + soft upper inner gloss.
    float2 lightDir = normalize(float2(-0.62, -0.78));
    float topLeftAlign = max(dot(grad, lightDir), 0.0);
    float botRightAlign = max(dot(grad, -lightDir), 0.0);
    if (isDark > 0.5) {
        float rimThin = 1.0 - smoothstep(0.0, 2.2, insideDist);
        float rimGlow = 1.0 - smoothstep(0.0, safeBevel * 0.72, insideDist);
        float topBand = 1.0 - smoothstep(0.0, 0.42, clamp(local.y / max(size.y, 1.0), 0.0, 1.0));
        float specStrength = 0.28 * rimIntensity;
        float spec = rimThin * (0.28 + 0.72 * pow(max(topLeftAlign, 0.0001), 1.45)) * specStrength;
        float bounce = rimThin * pow(max(botRightAlign, 0.0001), 1.8) * (0.13 * rimIntensity);
        float innerSheen = rimGlow * topLeftAlign * (0.06 * rimIntensity);
        float topGloss = topBand * (0.032 * rimIntensity);
        float3 lit = glassRgb + float3(spec + bounce + innerSheen + topGloss);
        return half4(half3(clamp(lit, 0.0, 1.0)), 1.0);
    }
    // Light mode: crisp subtle outer refraction edge + non-clipping specular highlight blend.
    float outerEdge = 1.0 - smoothstep(0.0, 1.8, insideDist);
    float edgeShadow = outerEdge * (0.048 + 0.052 * botRightAlign) * rimIntensity;
    float3 edged = glassRgb * (1.0 - edgeShadow);
    float innerRim = smoothstep(0.8, 2.0, insideDist) * (1.0 - smoothstep(2.0, 4.4, insideDist));
    float innerBevel = 1.0 - smoothstep(0.0, safeBevel * 0.46, insideDist);
    float topBandLight = 1.0 - smoothstep(0.0, 0.26, clamp(local.y / max(size.y, 1.0), 0.0, 1.0));
    float rimSpec = innerRim * (0.24 + 0.76 * pow(max(topLeftAlign, 0.0001), 1.5)) * (0.34 * rimIntensity);
    float rimBounce = innerRim * pow(max(botRightAlign, 0.0001), 1.8) * (0.14 * rimIntensity);
    float bevelSheen = innerBevel * topLeftAlign * (0.06 * rimIntensity);
    float topGlossLight = topBandLight * (0.045 * rimIntensity);
    float highlight = clamp(rimSpec + rimBounce + bevelSheen + topGlossLight, 0.0, 0.48);
    float3 litLight = mix(edged, float3(1.0), highlight);
    return half4(half3(clamp(litLight, 0.0, 1.0)), 1.0);
}
"""

internal interface LiquidGlassInvalidatable {
    fun invalidateLiquidGlass()
}

@Stable
internal class LiquidGlassBackdropState internal constructor(
    val layer: GraphicsLayer,
    initialActive: Boolean,
) {
    var active: Boolean by mutableStateOf(initialActive)
        internal set

    internal var sourceOriginInRoot: Offset = Offset.Zero
    internal var sourceSize: IntSize = IntSize.Zero
    internal var hasRecordedContent: Boolean = false

    private val observers = LinkedHashSet<LiquidGlassInvalidatable>()
    private var observerSnapshot: Array<LiquidGlassInvalidatable> = emptyArray()
    internal var sourceInvalidator: (() -> Unit)? = null
    private var notifying = false

    internal val hasObservers: Boolean
        get() = observerSnapshot.isNotEmpty()

    internal fun register(observer: LiquidGlassInvalidatable) {
        val wasEmpty = observers.isEmpty()
        if (observers.add(observer)) {
            observerSnapshot = observers.toTypedArray()
            if (wasEmpty) {
                sourceInvalidator?.invoke()
            }
        }
    }

    internal fun unregister(observer: LiquidGlassInvalidatable) {
        if (observers.remove(observer)) {
            observerSnapshot = observers.toTypedArray()
            if (observers.isEmpty()) {
                hasRecordedContent = false
            }
        }
    }

    internal fun notifySourceDrawn() {
        val snapshot = observerSnapshot
        if (notifying || snapshot.isEmpty()) return
        notifying = true
        try {
            for (observer in snapshot) {
                observer.invalidateLiquidGlass()
            }
        } finally {
            notifying = false
        }
    }
}

internal val LocalLiquidGlassBackdrop = staticCompositionLocalOf<LiquidGlassBackdropState?> { null }

@Composable
internal fun rememberLiquidGlassBackdropState(): LiquidGlassBackdropState {
    val layer = rememberGraphicsLayer()
    val shouldBeActive = supportsNativeBackdropBlur() &&
        LocalModexUiStyle.current == ModexUiStyle.GLASSY &&
        LocalModexEnhancedEffects.current
    val state = remember(layer) { LiquidGlassBackdropState(layer, shouldBeActive) }
    SideEffect {
        if (state.active != shouldBeActive) {
            state.active = shouldBeActive
            if (!shouldBeActive) {
                state.hasRecordedContent = false
            }
            state.notifySourceDrawn()
        }
    }
    return state
}

internal fun Modifier.liquidGlassBackdropSource(state: LiquidGlassBackdropState?): Modifier {
    if (state == null) return this
    return this
        .graphicsLayer()
        .then(LiquidGlassSourceElement(state))
}

private data class LiquidGlassSourceElement(
    val state: LiquidGlassBackdropState,
) : ModifierNodeElement<LiquidGlassSourceNode>() {
    override fun create(): LiquidGlassSourceNode = LiquidGlassSourceNode(state)

    override fun update(node: LiquidGlassSourceNode) {
        node.replaceState(state)
    }

    override fun InspectorInfo.inspectableProperties() {
        name = "liquidGlassBackdropSource"
    }
}

private class LiquidGlassSourceNode(
    var state: LiquidGlassBackdropState,
) : Modifier.Node(), DrawModifierNode, GlobalPositionAwareModifierNode {
    private val invalidator: () -> Unit = {
        if (isAttached) invalidateDraw()
    }

    override fun onAttach() {
        state.sourceInvalidator = invalidator
    }

    override fun onDetach() {
        if (state.sourceInvalidator === invalidator) {
            state.sourceInvalidator = null
        }
    }

    fun replaceState(nextState: LiquidGlassBackdropState) {
        if (state !== nextState) {
            if (state.sourceInvalidator === invalidator) {
                state.sourceInvalidator = null
            }
            state = nextState
            if (isAttached) {
                state.sourceInvalidator = invalidator
                if (state.hasObservers) invalidateDraw()
            }
        }
    }

    override fun onGloballyPositioned(coordinates: LayoutCoordinates) {
        state.sourceOriginInRoot = coordinates.positionInRoot()
        state.sourceSize = coordinates.size
    }

    override fun ContentDrawScope.draw() {
        if (!state.active || !state.hasObservers) {
            drawContent()
            return
        }
        val w = size.width.roundToInt()
        val h = size.height.roundToInt()
        if (w <= 0 || h <= 0) {
            drawContent()
            return
        }
        state.layer.record(size = IntSize(w, h)) {
            this@draw.drawContent()
        }
        state.hasRecordedContent = true
        drawLayer(state.layer)
        state.notifySourceDrawn()
    }
}

@Composable
internal fun Modifier.modexLiquidGlassLens(
    shape: Shape,
    cornerRadius: Dp,
    tintColor: Color,
    fallbackBase: Color,
    blurRadius: Dp = 16.dp,
    refractStrength: Dp = 11.dp,
    bevelWidth: Dp = 13.dp,
    rimIntensity: Float = 1.0f,
    chromaticSpreadPx: Float = 1.35f,
): Modifier {
    val backdrop = LocalLiquidGlassBackdrop.current ?: return this
    if (!backdrop.active) return this
    val palette = LocalModexPalette.current
    val overlayLayer = rememberGraphicsLayer()
    // Leading graphicsLayer() isolates invalidateDraw() strictly to this overlay sibling's
    // OwnedLayer so source notifications never propagate upward into the backdrop source.
    return this
        .graphicsLayer()
        .clip(shape)
        .then(
            LiquidGlassLensElement(
                backdrop = backdrop,
                overlayLayer = overlayLayer,
                cornerRadius = cornerRadius,
                tintColor = tintColor,
                fallbackBase = fallbackBase,
                blurRadius = blurRadius,
                refractStrength = refractStrength,
                bevelWidth = bevelWidth,
                isDark = palette.isDark,
                rimIntensity = rimIntensity,
                chromaticSpreadPx = chromaticSpreadPx,
            ),
        )
}

private data class LensEffectKey(
    val widthPx: Int,
    val heightPx: Int,
    val padPx: Int,
    val cornerRadiusPx: Float,
    val blurPx: Float,
    val refractPx: Float,
    val bevelPx: Float,
    val tintArgb: Int,
    val isDark: Boolean,
    val rimIntensity: Float,
    val chromaticSpreadPx: Float,
)

private data class LiquidGlassLensElement(
    val backdrop: LiquidGlassBackdropState,
    val overlayLayer: GraphicsLayer,
    val cornerRadius: Dp,
    val tintColor: Color,
    val fallbackBase: Color,
    val blurRadius: Dp,
    val refractStrength: Dp,
    val bevelWidth: Dp,
    val isDark: Boolean,
    val rimIntensity: Float,
    val chromaticSpreadPx: Float,
) : ModifierNodeElement<LiquidGlassLensNode>() {
    override fun create(): LiquidGlassLensNode = LiquidGlassLensNode(
        backdrop = backdrop,
        overlayLayer = overlayLayer,
        cornerRadius = cornerRadius,
        tintColor = tintColor,
        fallbackBase = fallbackBase,
        blurRadius = blurRadius,
        refractStrength = refractStrength,
        bevelWidth = bevelWidth,
        isDark = isDark,
        rimIntensity = rimIntensity,
        chromaticSpreadPx = chromaticSpreadPx,
    )

    override fun update(node: LiquidGlassLensNode) {
        val oldBackdrop = node.backdrop
        if (oldBackdrop !== backdrop) {
            oldBackdrop.unregister(node)
            node.backdrop = backdrop
            if (node.isAttached) backdrop.register(node)
        }
        node.overlayLayer = overlayLayer
        node.cornerRadius = cornerRadius
        node.tintColor = tintColor
        node.fallbackBase = fallbackBase
        node.blurRadius = blurRadius
        node.refractStrength = refractStrength
        node.bevelWidth = bevelWidth
        node.isDark = isDark
        node.rimIntensity = rimIntensity
        node.chromaticSpreadPx = chromaticSpreadPx
        node.invalidateDraw()
    }

    override fun InspectorInfo.inspectableProperties() {
        name = "modexLiquidGlassLens"
    }
}

private class LiquidGlassLensNode(
    var backdrop: LiquidGlassBackdropState,
    var overlayLayer: GraphicsLayer,
    var cornerRadius: Dp,
    var tintColor: Color,
    var fallbackBase: Color,
    var blurRadius: Dp,
    var refractStrength: Dp,
    var bevelWidth: Dp,
    var isDark: Boolean,
    var rimIntensity: Float,
    var chromaticSpreadPx: Float,
) : Modifier.Node(), DrawModifierNode, GlobalPositionAwareModifierNode, LiquidGlassInvalidatable {
    private var originInRoot: Offset = Offset.Zero
    private var cachedKey: LensEffectKey? = null
    private var cachedEffect: ComposeRenderEffect? = null
    private var cachedShaderUsed: Boolean = false
    private var runtimeShader: Any? = null
    private var shaderFailed: Boolean = false

    override fun onAttach() {
        backdrop.register(this)
    }

    override fun onDetach() {
        backdrop.unregister(this)
        cachedKey = null
        cachedEffect = null
    }

    override fun onGloballyPositioned(coordinates: LayoutCoordinates) {
        originInRoot = coordinates.positionInRoot()
    }

    override fun invalidateLiquidGlass() {
        if (isAttached) invalidateDraw()
    }

    override fun ContentDrawScope.draw() {
        if (!backdrop.active || !backdrop.hasRecordedContent || Build.VERSION.SDK_INT < Build.VERSION_CODES.S) {
            drawRect(color = tintColor)
            drawContent()
            return
        }
        val w = size.width.roundToInt()
        val h = size.height.roundToInt()
        if (w <= 0 || h <= 0) {
            drawContent()
            return
        }

        val blurPx = blurRadius.toPx().coerceAtLeast(1f)
        val refractPx = refractStrength.toPx().coerceAtLeast(0f)
        val bevelPx = bevelWidth.toPx().coerceAtLeast(1f)
        val cornerPx = cornerRadius.toPx().coerceAtLeast(1f)
        val padPx = ceil(blurPx + refractPx + chromaticSpreadPx).roundToInt().coerceIn(12, 96)
        val totalW = w + padPx * 2
        val totalH = h + padPx * 2

        val key = LensEffectKey(
            widthPx = w,
            heightPx = h,
            padPx = padPx,
            cornerRadiusPx = cornerPx,
            blurPx = blurPx,
            refractPx = refractPx,
            bevelPx = bevelPx,
            tintArgb = tintColor.toArgb(),
            isDark = isDark,
            rimIntensity = rimIntensity,
            chromaticSpreadPx = chromaticSpreadPx,
        )
        if (key != cachedKey) {
            cachedKey = key
            val result = buildLensEffect(key, totalW.toFloat(), totalH.toFloat())
            cachedEffect = result.first
            cachedShaderUsed = result.second
        }

        overlayLayer.clip = true
        overlayLayer.renderEffect = cachedEffect

        val dx = -(originInRoot.x - backdrop.sourceOriginInRoot.x) + padPx.toFloat()
        val dy = -(originInRoot.y - backdrop.sourceOriginInRoot.y) + padPx.toFloat()
        overlayLayer.record(size = IntSize(totalW, totalH)) {
            drawRect(color = fallbackBase)
            translate(left = dx, top = dy) {
                drawLayer(backdrop.layer)
            }
        }

        translate(left = -padPx.toFloat(), top = -padPx.toFloat()) {
            drawLayer(overlayLayer)
        }

        if (!cachedShaderUsed) {
            // API 31-32 or shader fallback: native blur is already active; paint tint + directional sheen.
            drawRect(color = tintColor)
            val sheenAlpha = if (isDark) 0.08f * rimIntensity else 0.14f * rimIntensity
            drawRect(
                brush = Brush.verticalGradient(
                    0f to Color.White.copy(alpha = sheenAlpha),
                    0.42f to Color.Transparent,
                ),
            )
        }
        drawContent()
    }

    @RequiresApi(Build.VERSION_CODES.S)
    private fun buildLensEffect(
        key: LensEffectKey,
        totalW: Float,
        totalH: Float,
    ): Pair<ComposeRenderEffect, Boolean> {
        val blurEffect = AndroidRenderEffect.createBlurEffect(
            key.blurPx,
            key.blurPx,
            Shader.TileMode.CLAMP,
        )
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU && !shaderFailed) {
            val shaderAttempt = runCatching {
                val shader = (runtimeShader as? RuntimeShader) ?: RuntimeShader(LIQUID_GLASS_LENS_AGSL).also {
                    runtimeShader = it
                }
                val tint = Color(key.tintArgb)
                shader.setFloatUniform("size", key.widthPx.toFloat(), key.heightPx.toFloat())
                shader.setFloatUniform("pad", key.padPx.toFloat(), key.padPx.toFloat())
                shader.setFloatUniform("totalSize", totalW, totalH)
                shader.setFloatUniform("cornerRadius", key.cornerRadiusPx)
                shader.setFloatUniform("bevelWidth", key.bevelPx)
                shader.setFloatUniform("refractStrength", key.refractPx)
                shader.setFloatUniform("chromaticSpread", key.chromaticSpreadPx)
                shader.setFloatUniform("tintColor", tint.red, tint.green, tint.blue, tint.alpha)
                shader.setFloatUniform("isDark", if (key.isDark) 1f else 0f)
                shader.setFloatUniform("rimIntensity", key.rimIntensity)
                val shaderEffect = AndroidRenderEffect.createRuntimeShaderEffect(shader, "content")
                AndroidRenderEffect.createChainEffect(shaderEffect, blurEffect).asComposeRenderEffect()
            }.getOrNull()
            if (shaderAttempt != null) {
                return shaderAttempt to true
            }
            shaderFailed = true
        }
        return blurEffect.asComposeRenderEffect() to false
    }
}

@Composable
internal fun Modifier.modexLiquidGlassEdgeCurtain(
    fromTop: Boolean,
    blurRadius: Dp = 20.dp,
    subtle: Boolean = false,
    edgeBleed: Dp = 20.dp,
): Modifier {
    val backdrop = LocalLiquidGlassBackdrop.current ?: return this
    if (!backdrop.active) return this
    val palette = LocalModexPalette.current
    val overlayLayer = rememberGraphicsLayer()
    return this
        .graphicsLayer()
        .then(
            LiquidGlassEdgeCurtainElement(
                backdrop = backdrop,
                overlayLayer = overlayLayer,
                palette = palette,
                fromTop = fromTop,
                blurRadius = blurRadius,
                subtle = subtle,
                edgeBleed = edgeBleed,
            ),
        )
}

private data class LiquidGlassEdgeCurtainElement(
    val backdrop: LiquidGlassBackdropState,
    val overlayLayer: GraphicsLayer,
    val palette: ModexPalette,
    val fromTop: Boolean,
    val blurRadius: Dp,
    val subtle: Boolean,
    val edgeBleed: Dp,
) : ModifierNodeElement<LiquidGlassEdgeCurtainNode>() {
    override fun create(): LiquidGlassEdgeCurtainNode = LiquidGlassEdgeCurtainNode(
        backdrop = backdrop,
        overlayLayer = overlayLayer,
        palette = palette,
        fromTop = fromTop,
        blurRadius = blurRadius,
        subtle = subtle,
        edgeBleed = edgeBleed,
    )

    override fun update(node: LiquidGlassEdgeCurtainNode) {
        val oldBackdrop = node.backdrop
        if (oldBackdrop !== backdrop) {
            oldBackdrop.unregister(node)
            node.backdrop = backdrop
            if (node.isAttached) backdrop.register(node)
        }
        node.overlayLayer = overlayLayer
        node.palette = palette
        node.fromTop = fromTop
        node.blurRadius = blurRadius
        node.subtle = subtle
        node.edgeBleed = edgeBleed
        node.invalidateDraw()
    }

    override fun InspectorInfo.inspectableProperties() {
        name = "modexLiquidGlassEdgeCurtain"
    }
}

private class LiquidGlassEdgeCurtainNode(
    var backdrop: LiquidGlassBackdropState,
    var overlayLayer: GraphicsLayer,
    var palette: ModexPalette,
    var fromTop: Boolean,
    var blurRadius: Dp,
    var subtle: Boolean,
    var edgeBleed: Dp,
) : Modifier.Node(), DrawModifierNode, GlobalPositionAwareModifierNode, LiquidGlassInvalidatable {
    private var originInRoot: Offset = Offset.Zero
    private var cachedBlurPx: Float = -1f
    private var cachedBlurEffect: ComposeRenderEffect? = null
    private val layerPaint = Paint()

    override fun onAttach() {
        backdrop.register(this)
    }

    override fun onDetach() {
        backdrop.unregister(this)
        cachedBlurPx = -1f
        cachedBlurEffect = null
    }

    override fun onGloballyPositioned(coordinates: LayoutCoordinates) {
        originInRoot = coordinates.positionInRoot()
    }

    override fun invalidateLiquidGlass() {
        if (isAttached) invalidateDraw()
    }

    override fun ContentDrawScope.draw() {
        val bleedPx = if (edgeBleed > 0.dp) edgeBleed.toPx() else 0f
        val drawTop = if (fromTop) 0f else -bleedPx
        val drawHeight = (size.height + bleedPx).coerceAtLeast(0f)
        val holdFracs = computeEdgeCurtainHoldFractions(
            barHeightPx = size.height,
            bleedPx = bleedPx,
            innerInsetPx = 2.dp.toPx(),
        )
        val holdFrac = if (fromTop) holdFracs.holdEndTop else holdFracs.holdStartBottom
        val tintBrush = modexLiquidGlassEdgeCurtainTintBrush(
            palette = palette,
            fromTop = fromTop,
            subtle = subtle,
            startY = drawTop,
            endY = drawTop + drawHeight,
            holdFrac = holdFrac,
        )

        if (!backdrop.active || !backdrop.hasRecordedContent || Build.VERSION.SDK_INT < Build.VERSION_CODES.S) {
            if (size.width > 0f && drawHeight > 0f) {
                drawRect(
                    brush = tintBrush,
                    topLeft = Offset(0f, drawTop),
                    size = Size(size.width, drawHeight),
                )
            }
            drawContent()
            return
        }
        val w = size.width.roundToInt()
        val drawH = ceil(drawHeight).roundToInt()
        if (w <= 0 || drawH <= 0) {
            drawContent()
            return
        }

        val blurPx = blurRadius.toPx().coerceAtLeast(1f)
        val padPx = ceil(blurPx).roundToInt().coerceIn(8, 64)
        val totalW = w + padPx * 2
        val totalH = drawH + padPx * 2

        if (cachedBlurEffect == null || cachedBlurPx != blurPx) {
            cachedBlurPx = blurPx
            cachedBlurEffect = AndroidRenderEffect.createBlurEffect(
                blurPx,
                blurPx,
                Shader.TileMode.CLAMP,
            ).asComposeRenderEffect()
        }

        overlayLayer.clip = true
        overlayLayer.renderEffect = cachedBlurEffect

        val dx = -(originInRoot.x - backdrop.sourceOriginInRoot.x) + padPx.toFloat()
        val dy = -(originInRoot.y + drawTop - backdrop.sourceOriginInRoot.y) + padPx.toFloat()
        overlayLayer.record(size = IntSize(totalW, totalH)) {
            drawRect(color = palette.base)
            translate(left = dx, top = dy) {
                drawLayer(backdrop.layer)
            }
        }

        val maskBrush = if (fromTop) {
            val span = (1f - holdFrac).coerceAtLeast(0.01f)
            Brush.verticalGradient(
                0.0f to Color.Black,
                holdFrac to Color.Black,
                (holdFrac + span * 0.42f) to Color.Black.copy(alpha = 0.56f),
                (holdFrac + span * 0.76f) to Color.Black.copy(alpha = 0.16f),
                1.0f to Color.Transparent,
                startY = drawTop,
                endY = drawTop + drawHeight,
            )
        } else {
            val span = holdFrac.coerceAtLeast(0.01f)
            Brush.verticalGradient(
                0.0f to Color.Transparent,
                (span * 0.24f) to Color.Black.copy(alpha = 0.16f),
                (span * 0.58f) to Color.Black.copy(alpha = 0.56f),
                holdFrac to Color.Black,
                1.0f to Color.Black,
                startY = drawTop,
                endY = drawTop + drawHeight,
            )
        }

        val bounds = Rect(0f, drawTop, size.width, drawTop + drawHeight)
        drawContext.canvas.saveLayer(bounds, layerPaint)
        try {
            translate(left = -padPx.toFloat(), top = drawTop - padPx.toFloat()) {
                drawLayer(overlayLayer)
            }
            drawRect(
                brush = maskBrush,
                topLeft = Offset(0f, drawTop),
                size = Size(size.width, drawHeight),
                blendMode = BlendMode.DstIn,
            )
        } finally {
            drawContext.canvas.restore()
        }

        drawRect(
            brush = tintBrush,
            topLeft = Offset(0f, drawTop),
            size = Size(size.width, drawHeight),
        )
        drawContent()
    }
}

internal data class LiquidGlassSwitchColors(
    val checkedTrackTop: Color,
    val checkedTrackBottom: Color,
    val checkedTrackGlow: Color,
    val checkedThumbCenter: Color,
    val checkedThumbEdge: Color,
    val uncheckedTrackTop: Color,
    val uncheckedTrackBottom: Color,
    val uncheckedThumbCenter: Color,
    val uncheckedThumbEdge: Color,
    val checkedRimTint: Color,
    val uncheckedRimTint: Color,
)

internal fun modexLiquidGlassSwitchColors(
    palette: ModexPalette,
    enhancedEffects: Boolean = true,
): LiquidGlassSwitchColors {
    val accentGrad = modexLiquidGlassAccentGradient(palette.accent, palette.onAccent, palette)
    val checkedTrackTop = if (enhancedEffects) accentGrad.top else palette.accent.copy(alpha = 0.96f)
    val checkedTrackBottom = if (enhancedEffects) accentGrad.bottom else palette.accent.copy(alpha = 0.96f)
    val darkThumbInk = palette.onAccent.luminance() < 0.35f
    val checkedThumbCenter = if (darkThumbInk) {
        lerp(palette.onAccent, Color(0xFF334155), 0.24f)
    } else {
        Color(0xFFFAFBFD)
    }
    val checkedThumbEdge = if (darkThumbInk) {
        palette.onAccent.copy(alpha = 1f)
    } else {
        lerp(Color(0xFFEDF2FA), palette.accent, 0.14f)
    }
    val checkedTrackGlow = Color.White.copy(alpha = if (enhancedEffects) 0.20f else 0.08f)

    val uncheckedTrackTop: Color
    val uncheckedTrackBottom: Color
    val uncheckedThumbCenter: Color
    val uncheckedThumbEdge: Color
    if (palette.isDark) {
        uncheckedTrackTop = lerp(palette.crust, palette.surface, 0.28f).copy(alpha = 0.80f)
        uncheckedTrackBottom = lerp(palette.crust, palette.surface, 0.44f).copy(alpha = 0.74f)
        uncheckedThumbCenter = lerp(palette.subtext, Color.White, 0.64f)
        uncheckedThumbEdge = lerp(palette.subtext, Color.White, 0.36f)
    } else {
        var offBase = lerp(palette.crust, palette.text, 0.58f).copy(alpha = 0.82f)
        var offT = 0.26f
        while (offT <= 0.5801f) {
            val cand = lerp(palette.crust, palette.text, offT).copy(alpha = 0.82f)
            if (contrastRatio(Color.White, cand.compositeOver(palette.base)) >= 3.2f &&
                contrastRatio(Color.White, cand.compositeOver(palette.mantle)) >= 3.2f
            ) {
                offBase = cand
                break
            }
            offT += 0.04f
        }
        uncheckedTrackTop = lerp(offBase.copy(alpha = 1f), palette.text, 0.08f)
            .copy(alpha = offBase.alpha)
        uncheckedTrackBottom = offBase
        uncheckedThumbCenter = Color.White
        uncheckedThumbEdge = Color(0xFFEAEFF6)
    }

    return LiquidGlassSwitchColors(
        checkedTrackTop = checkedTrackTop,
        checkedTrackBottom = checkedTrackBottom,
        checkedTrackGlow = checkedTrackGlow,
        checkedThumbCenter = checkedThumbCenter,
        checkedThumbEdge = checkedThumbEdge,
        uncheckedTrackTop = uncheckedTrackTop,
        uncheckedTrackBottom = uncheckedTrackBottom,
        uncheckedThumbCenter = uncheckedThumbCenter,
        uncheckedThumbEdge = uncheckedThumbEdge,
        checkedRimTint = lerp(Color.White, palette.accent, 0.35f),
        uncheckedRimTint = Color.White,
    )
}

@Composable
internal fun ModexLiquidGlassScaffold(
    modifier: Modifier = Modifier,
    topBar: (@Composable () -> Unit)? = null,
    bottomBar: (@Composable () -> Unit)? = null,
    floatingOverlay: (@Composable BoxScope.(PaddingValues) -> Unit)? = null,
    defaultTopClearance: Dp = 56.dp,
    defaultBottomClearance: Dp = 0.dp,
    applyAmbientBackdrop: Boolean = true,
    applyEdgeFade: Boolean = true,
    content: @Composable BoxScope.(PaddingValues) -> Unit,
) {
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val backdrop = rememberLiquidGlassBackdropState()
    val liveBlur = glassy && backdrop.active
    val density = LocalDensity.current
    var topOverlayHeightPx by remember { mutableIntStateOf(0) }
    var bottomOverlayHeightPx by remember { mutableIntStateOf(0) }
    val topClearance = when {
        topBar == null -> 0.dp
        topOverlayHeightPx > 0 -> with(density) { topOverlayHeightPx.toDp() }
        else -> defaultTopClearance
    }
    val bottomClearance = when {
        bottomBar == null -> 0.dp
        bottomOverlayHeightPx > 0 -> with(density) { bottomOverlayHeightPx.toDp() }
        else -> defaultBottomClearance
    }
    CompositionLocalProvider(LocalLiquidGlassBackdrop provides backdrop) {
        Box(modifier.fillMaxSize()) {
            Box(
                Modifier
                    .fillMaxSize()
                    .then(if (liveBlur) Modifier.liquidGlassBackdropSource(backdrop) else Modifier)
                    .then(if (applyAmbientBackdrop) Modifier.modexAmbientGlassBackdrop() else Modifier),
            ) {
                Box(
                    Modifier
                        .fillMaxSize()
                        .then(
                            if (applyEdgeFade && glassy) {
                                Modifier.modexChromeEdgeFade(
                                    topClearance = topClearance,
                                    bottomClearance = bottomClearance,
                                )
                            } else {
                                Modifier
                            },
                        ),
                ) {
                    content(PaddingValues(top = topClearance, bottom = bottomClearance))
                }
            }
            if (topBar != null) {
                Box(
                    Modifier
                        .align(Alignment.TopCenter)
                        .fillMaxWidth()
                        .onSizeChanged { topOverlayHeightPx = it.height },
                ) {
                    topBar()
                }
            }
            if (bottomBar != null) {
                Box(
                    Modifier
                        .align(Alignment.BottomCenter)
                        .fillMaxWidth()
                        .onSizeChanged { bottomOverlayHeightPx = it.height },
                ) {
                    bottomBar()
                }
            }
            if (floatingOverlay != null) {
                floatingOverlay(PaddingValues(top = topClearance, bottom = bottomClearance))
            }
        }
    }
}
