package dev.modex

import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Surface
import androidx.compose.runtime.Composable
import androidx.compose.runtime.State
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

@Composable
internal fun rememberSkeletonPulse(label: String = "modexSkeleton"): State<Float> {
    val transition = rememberInfiniteTransition(label = label)
    return transition.animateFloat(
        initialValue = 0.42f,
        targetValue = 0.88f,
        animationSpec = infiniteRepeatable(
            animation = tween(durationMillis = 920),
            repeatMode = RepeatMode.Reverse,
        ),
        label = "${label}Alpha",
    )
}

@Composable
internal fun SkeletonBox(
    modifier: Modifier = Modifier,
    height: Dp = 14.dp,
    shape: Shape = RoundedCornerShape(6.dp),
) {
    val palette = LocalModexPalette.current
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    if (!glassy) {
        Box(
            modifier
                .height(height)
                .clip(shape)
                .background(palette.surface),
        )
        return
    }
    val enhanced = LocalModexEnhancedEffects.current
    val harmony = remember(palette.accent, palette.isDark) {
        deriveAccentHarmony(palette.accent, palette.isDark)
    }
    val baseTint = if (palette.isDark) {
        lerp(palette.surface, palette.accent, 0.14f).copy(alpha = 0.56f)
    } else {
        lerp(palette.surface, palette.accent, 0.10f).copy(alpha = 0.68f)
    }
    val shimmerMod = if (enhanced) {
        val transition = rememberInfiniteTransition(label = "skeletonAuroraShimmer")
        val phase by transition.animateFloat(
            initialValue = 0f,
            targetValue = 1f,
            animationSpec = infiniteRepeatable(
                animation = tween(durationMillis = 1400, easing = LinearEasing),
                repeatMode = RepeatMode.Restart,
            ),
            label = "skeletonAuroraPhase",
        )
        val auroraMid = lerp(palette.accent, harmony.first, 0.45f)
            .copy(alpha = if (palette.isDark) 0.30f else 0.22f)
        val specularPeak = Color.White.copy(alpha = if (palette.isDark) 0.24f else 0.48f)
        Modifier.drawBehind {
            drawRect(color = baseTint)
            val w = size.width.coerceAtLeast(1f)
            val h = size.height.coerceAtLeast(1f)
            val sweepStartX = -w * 0.65f + (w * 2.30f) * phase
            drawRect(
                brush = Brush.linearGradient(
                    0.0f to Color.Transparent,
                    0.32f to auroraMid,
                    0.50f to specularPeak,
                    0.68f to auroraMid,
                    1.0f to Color.Transparent,
                    start = Offset(sweepStartX, 0f),
                    end = Offset(sweepStartX + w * 0.65f, h),
                ),
            )
        }
    } else {
        Modifier.background(baseTint)
    }
    Box(
        modifier
            .height(height)
            .clip(shape)
            .then(shimmerMod),
    )
}

@Composable
internal fun SkeletonLine(
    fraction: Float = 1f,
    height: Dp = 12.dp,
    modifier: Modifier = Modifier,
) {
    SkeletonBox(
        modifier = modifier.fillMaxWidth(fraction.coerceIn(0.1f, 1f)),
        height = height,
        shape = CircleShape,
    )
}

@Composable
internal fun SkeletonListRow(
    leadingSize: Dp = 0.dp,
    showTrailing: Boolean = false,
    pulseAlpha: Float? = null,
    modifier: Modifier = Modifier,
) {
    val ownedPulse = if (pulseAlpha == null) rememberSkeletonPulse("skeletonRow") else null
    val alpha = pulseAlpha ?: ownedPulse!!.value
    Row(
        modifier
            .fillMaxWidth()
            .heightIn(min = 48.dp)
            .padding(horizontal = 12.dp, vertical = 8.dp)
            .graphicsLayer { this.alpha = alpha },
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        if (leadingSize > 0.dp) {
            SkeletonBox(Modifier.size(leadingSize), height = leadingSize, shape = CircleShape)
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            SkeletonLine(0.68f, height = 13.dp)
            SkeletonLine(0.42f, height = 10.dp)
        }
        if (showTrailing) {
            SkeletonBox(Modifier.width(44.dp), height = 22.dp, shape = CircleShape)
        }
    }
}

@Composable
internal fun SkeletonCard(
    lines: List<Float> = listOf(0.45f, 0.85f, 0.62f),
    showButton: Boolean = false,
    contentDesc: String = "",
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val pulse = rememberSkeletonPulse("skeletonCard")
    val cardShape = RoundedCornerShape(16.dp)
    val cardFill = if (glassy) {
        modexGlassSurfaceColor(if (palette.isDark) palette.surface else palette.mantle, palette, strong = false)
    } else {
        modexGlassSurfaceColor(palette.mantle, palette, strong = false)
    }
    Surface(
        color = cardFill,
        shape = cardShape,
        border = if (glassy) null else modexGlassBorder(palette),
        modifier = modifier.fillMaxWidth().then(
            if (contentDesc.isNotBlank()) Modifier.semantics { contentDescription = contentDesc } else Modifier,
        ),
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(cardShape, palette, strong = false)
                .padding(16.dp)
                .graphicsLayer { alpha = pulse.value },
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                SkeletonLine(0.38f, height = 14.dp, modifier = Modifier.weight(1f))
                Spacer(Modifier.width(12.dp))
                SkeletonBox(Modifier.width(60.dp), height = 20.dp, shape = CircleShape)
            }
            lines.forEach { frac ->
                SkeletonLine(frac, height = 11.dp)
            }
            if (showButton) {
                SkeletonBox(
                    Modifier.fillMaxWidth().padding(top = 4.dp),
                    height = 44.dp,
                    shape = CircleShape,
                )
            }
        }
    }
}

@Composable
internal fun SkeletonBubbleList(
    modifier: Modifier = Modifier,
    contentDesc: String = tr("Loading conversation", "Đang tải cuộc trò chuyện"),
) {
    val palette = LocalModexPalette.current
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val pulse = rememberSkeletonPulse("skeletonChat")
    val bubbleShape = RoundedCornerShape(16.dp)
    val bubbleFill = if (glassy) {
        modexGlassSurfaceColor(if (palette.isDark) palette.surface else palette.mantle, palette, strong = false)
    } else {
        modexGlassSurfaceColor(palette.mantle, palette, strong = false)
    }
    val bubbleBorder = if (glassy) null else modexGlassBorder(palette)
    Column(
        modifier
            .fillMaxWidth()
            .padding(horizontal = 18.dp, vertical = 20.dp)
            .graphicsLayer { alpha = pulse.value }
            .semantics { contentDescription = contentDesc },
        verticalArrangement = Arrangement.spacedBy(18.dp),
    ) {
        Surface(
            color = bubbleFill,
            shape = bubbleShape,
            border = bubbleBorder,
            modifier = Modifier.align(Alignment.End).fillMaxWidth(0.58f),
        ) {
            Column(
                Modifier
                    .modexGlassSheen(bubbleShape, palette, strong = false)
                    .padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                SkeletonLine(0.90f, height = 12.dp)
                SkeletonLine(0.56f, height = 12.dp)
            }
        }
        Column(Modifier.fillMaxWidth(0.92f), verticalArrangement = Arrangement.spacedBy(9.dp)) {
            SkeletonLine(0.42f, height = 12.dp)
            SkeletonLine(0.96f, height = 12.dp)
            SkeletonLine(0.88f, height = 12.dp)
            SkeletonLine(0.64f, height = 12.dp)
        }
        Surface(
            color = bubbleFill,
            shape = bubbleShape,
            border = bubbleBorder,
            modifier = Modifier.align(Alignment.End).fillMaxWidth(0.46f),
        ) {
            Column(
                Modifier
                    .modexGlassSheen(bubbleShape, palette, strong = false)
                    .padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                SkeletonLine(0.82f, height = 12.dp)
            }
        }
        Column(Modifier.fillMaxWidth(0.86f), verticalArrangement = Arrangement.spacedBy(9.dp)) {
            SkeletonLine(0.52f, height = 12.dp)
            SkeletonLine(0.94f, height = 12.dp)
            SkeletonLine(0.70f, height = 12.dp)
        }
    }
}
