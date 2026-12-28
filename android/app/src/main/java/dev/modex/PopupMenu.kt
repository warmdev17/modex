package dev.modex

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.DpOffset
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import kotlin.math.roundToInt

private val ModexPopoverShape = RoundedCornerShape(20.dp)

@Composable
internal fun ModexDropdownMenu(
    expanded: Boolean,
    onDismissRequest: () -> Unit,
    modifier: Modifier = Modifier,
    offset: DpOffset = DpOffset(0.dp, 0.dp),
    content: @Composable ColumnScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val baseBg = if (palette.isDark) palette.surface else palette.base
    val menuBg = modexFloatingGlassOverlayColor(baseBg, palette, uiStyle, enhancedEffects = enhanced)
    val menuBorder = modexGlassBorder(palette, uiStyle, enhancedEffects = enhanced)
    DropdownMenu(
        expanded = expanded,
        onDismissRequest = onDismissRequest,
        modifier = modifier,
        offset = offset,
        shape = ModexPopoverShape,
        containerColor = Color.Transparent,
        tonalElevation = 0.dp,
        shadowElevation = 0.dp,
        border = null,
    ) {
        Surface(
            shape = ModexPopoverShape,
            color = menuBg,
            contentColor = palette.text,
            border = menuBorder,
            tonalElevation = 0.dp,
            shadowElevation = 0.dp,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .modexGlassSheen(ModexPopoverShape, palette, uiStyle, enhancedEffects = enhanced, strong = true)
                    .padding(vertical = 4.dp),
                content = content,
            )
        }
    }
}

@Composable
internal fun ModexFloatingMenu(
    expanded: Boolean,
    onDismissRequest: () -> Unit,
    modifier: Modifier = Modifier,
    offset: DpOffset = DpOffset(0.dp, 4.dp),
    content: @Composable ColumnScope.() -> Unit,
) {
    ModexDropdownMenu(
        expanded = expanded,
        onDismissRequest = onDismissRequest,
        modifier = modifier.widthIn(min = 216.dp, max = 280.dp),
        offset = offset,
        content = content,
    )
}

@Composable
internal fun ModexPopoverHeader(
    title: String,
    loading: Boolean = false,
    loadingDesc: String = "",
) {
    val palette = LocalModexPalette.current
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Text(
            text = title,
            color = palette.subtext,
            style = MaterialTheme.typography.labelSmall,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
        if (loading) {
            CircularProgressIndicator(
                modifier = Modifier.size(14.dp).semantics {
                    if (loadingDesc.isNotBlank()) contentDescription = loadingDesc
                },
                strokeWidth = 2.dp,
                color = palette.accent,
            )
        }
    }
}

@Composable
internal fun ModexPopoverActionRow(
    title: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    subtitle: String? = null,
    icon: ChatIcon? = null,
    leading: (@Composable () -> Unit)? = null,
    trailing: (@Composable () -> Unit)? = null,
    destructive: Boolean = false,
    selected: Boolean = false,
    accentColor: Color? = null,
    enabled: Boolean = true,
) {
    val palette = LocalModexPalette.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val activeAccent = accentColor ?: palette.accent
    val contentColor = when {
        destructive -> palette.danger
        selected -> activeAccent
        else -> palette.text
    }
    val baseMenuBg = if (palette.isDark) palette.surface else palette.base
    val menuBg = modexFloatingGlassOverlayColor(baseMenuBg, palette)
    val selectedBg = activeAccent.copy(alpha = if (palette.isDark) 0.14f else 0.10f)
    val rowBg = when {
        pressed && enabled && selected -> pressedContainerColor(selectedBg, palette)
        pressed && enabled -> pressedContainerColor(menuBg, palette)
        selected -> selectedBg
        else -> Color.Transparent
    }
    Row(
        modifier = modifier
            .fillMaxWidth()
            .heightIn(min = 48.dp)
            .background(rowBg)
            .clickable(
                enabled = enabled,
                interactionSource = interaction,
                indication = null,
                role = Role.Button,
                onClick = onClick,
            )
            .alpha(if (enabled) 1f else 0.45f)
            .padding(horizontal = 16.dp, vertical = if (subtitle.isNullOrBlank()) 10.dp else 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        when {
            leading != null -> Box(Modifier.size(20.dp), contentAlignment = Alignment.Center) { leading() }
            icon != null -> ChatGlyph(icon, color = contentColor, glyphSize = 18.dp)
        }
        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(
                text = title,
                color = contentColor,
                style = MaterialTheme.typography.bodyMedium,
                fontWeight = if (selected || destructive) FontWeight.Medium else FontWeight.Normal,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (!subtitle.isNullOrBlank()) {
                Text(
                    text = subtitle,
                    color = palette.subtext,
                    style = MaterialTheme.typography.labelSmall,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        trailing?.invoke()
    }
}

@Composable
internal fun ModexPopoverDivider(modifier: Modifier = Modifier) {
    val palette = LocalModexPalette.current
    HorizontalDivider(
        modifier = modifier.padding(horizontal = 12.dp, vertical = 2.dp),
        thickness = 0.5.dp,
        color = softHairline(palette),
    )
}

@Composable
internal fun Modifier.trackPopoverAnchor(onDown: (Offset) -> Unit): Modifier {
    val latestOnDown by rememberUpdatedState(onDown)
    return pointerInput(Unit) {
        awaitEachGesture {
            val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
            latestOnDown(down.position)
        }
    }
}

internal fun resolvePopoverAnchorIntOffset(
    touchOffset: Offset?,
    density: Density,
): IntOffset = with(density) {
    if (touchOffset == null) {
        IntOffset(12.dp.roundToPx(), 8.dp.roundToPx())
    } else {
        IntOffset(
            touchOffset.x.roundToInt().coerceAtLeast(0),
            touchOffset.y.roundToInt().coerceAtLeast(0),
        )
    }
}

@Composable
internal fun ModexTouchAnchoredFloatingMenu(
    expanded: Boolean,
    onDismissRequest: () -> Unit,
    touchOffset: Offset?,
    modifier: Modifier = Modifier,
    content: @Composable ColumnScope.() -> Unit,
) {
    val density = LocalDensity.current
    Box(Modifier.offset { resolvePopoverAnchorIntOffset(touchOffset, density) }) {
        ModexFloatingMenu(
            expanded = expanded,
            onDismissRequest = onDismissRequest,
            modifier = modifier,
            offset = DpOffset(0.dp, 4.dp),
            content = content,
        )
    }
}
