package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.interaction.Interaction
import androidx.compose.foundation.interaction.InteractionSource
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.PressInteraction
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.ButtonColors
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ButtonElevation
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.IconButtonColors
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.InputChipDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.MenuDefaults
import androidx.compose.material3.MenuItemColors
import androidx.compose.material3.SelectableChipColors
import androidx.compose.material3.SelectableChipElevation
import androidx.compose.material3.contentColorFor
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.State
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.flow.Flow

/**
 * Collects press state for [interactions], always clearing pressed feedback on cancellation so
 * controls inside LazyColumn or dialog-covered windows never get stuck in pressed state.
 */
internal suspend fun collectModexPressed(
    interactions: Flow<Interaction>,
    onPressedChange: (Boolean) -> Unit,
) {
    val active = mutableListOf<PressInteraction.Press>()
    onPressedChange(false)
    try {
        interactions.collect { interaction ->
            when (interaction) {
                is PressInteraction.Press -> active.add(interaction)
                is PressInteraction.Release -> active.remove(interaction.press)
                is PressInteraction.Cancel -> active.remove(interaction.press)
            }
            onPressedChange(active.isNotEmpty())
        }
    } finally {
        onPressedChange(false)
    }
}

/**
 * Cancellation-safe replacement for Compose's `collectIsPressedAsState()` that resets pressed
 * state when disabled, when the window loses focus, or when the effect is disposed/restarted.
 */
@Composable
internal fun InteractionSource.collectModexPressedAsState(enabled: Boolean = true): State<Boolean> {
    val windowFocused = LocalWindowInfo.current.isWindowFocused
    val isPressed = remember(this) { mutableStateOf(false) }
    LaunchedEffect(this, enabled, windowFocused) {
        if (!enabled || !windowFocused) {
            isPressed.value = false
            return@LaunchedEffect
        }
        collectModexPressed(interactions) { isPressed.value = it }
    }
    return isPressed
}

/**
 * App-wide button, chip, menu-item, and clickable-surface wrappers that replace Material's
 * flashing ripple with an instant, shape-bounded color shift (or content dim on borderless
 * text/icon controls) on press.
 */
private val ModexButtonShape = CircleShape

@Composable
internal fun Button(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    shape: Shape = ModexButtonShape,
    colors: ButtonColors = ButtonDefaults.buttonColors(),
    elevation: ButtonElevation? = ButtonDefaults.buttonElevation(),
    border: BorderStroke? = null,
    contentPadding: PaddingValues = ButtonDefaults.ContentPadding,
    interactionSource: MutableInteractionSource? = null,
    content: @Composable RowScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val effectiveColors = if (pressed && enabled) {
        colors.copy(containerColor = pressedContainerColor(colors.containerColor, palette))
    } else colors
    androidx.compose.material3.Button(
        onClick = onClick,
        modifier = modifier,
        enabled = enabled,
        shape = shape,
        colors = effectiveColors,
        elevation = elevation,
        border = border,
        contentPadding = contentPadding,
        interactionSource = interaction,
        content = content,
    )
}

@Composable
internal fun FilledTonalButton(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    shape: Shape = ModexButtonShape,
    colors: ButtonColors = ButtonDefaults.filledTonalButtonColors(),
    elevation: ButtonElevation? = ButtonDefaults.filledTonalButtonElevation(),
    border: BorderStroke? = null,
    contentPadding: PaddingValues = ButtonDefaults.ContentPadding,
    interactionSource: MutableInteractionSource? = null,
    content: @Composable RowScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val effectiveColors = if (pressed && enabled) {
        colors.copy(containerColor = pressedContainerColor(colors.containerColor, palette))
    } else colors
    androidx.compose.material3.FilledTonalButton(
        onClick = onClick,
        modifier = modifier,
        enabled = enabled,
        shape = shape,
        colors = effectiveColors,
        elevation = elevation,
        border = border,
        contentPadding = contentPadding,
        interactionSource = interaction,
        content = content,
    )
}

@Composable
internal fun OutlinedButton(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    shape: Shape = ModexButtonShape,
    colors: ButtonColors = ButtonDefaults.outlinedButtonColors(
        containerColor = cardControlSurfaceColor(LocalModexPalette.current),
        contentColor = LocalModexPalette.current.accent,
        disabledContainerColor = cardControlSurfaceColor(LocalModexPalette.current).copy(alpha = 0.5f),
        disabledContentColor = LocalModexPalette.current.subtext.copy(alpha = 0.55f),
    ),
    elevation: ButtonElevation? = null,
    border: BorderStroke? = BorderStroke(
        0.5.dp,
        if (enabled) softHairline(LocalModexPalette.current) else softHairline(LocalModexPalette.current).copy(alpha = 0.45f),
    ),
    contentPadding: PaddingValues = ButtonDefaults.ContentPadding,
    interactionSource: MutableInteractionSource? = null,
    content: @Composable RowScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val effectiveColors = if (pressed && enabled) {
        val nextBg = if (colors.containerColor == Color.Unspecified || colors.containerColor.alpha == 0f) {
            pressedContainerColor(cardControlSurfaceColor(palette), palette)
        } else {
            pressedContainerColor(colors.containerColor, palette)
        }
        colors.copy(containerColor = nextBg)
    } else colors
    androidx.compose.material3.OutlinedButton(
        onClick = onClick,
        modifier = modifier,
        enabled = enabled,
        shape = shape,
        colors = effectiveColors,
        elevation = elevation,
        border = border,
        contentPadding = contentPadding,
        interactionSource = interaction,
        content = content,
    )
}

@Composable
internal fun TextButton(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    shape: Shape = ModexButtonShape,
    colors: ButtonColors = ButtonDefaults.textButtonColors(),
    elevation: ButtonElevation? = null,
    border: BorderStroke? = null,
    contentPadding: PaddingValues = ButtonDefaults.TextButtonContentPadding,
    interactionSource: MutableInteractionSource? = null,
    content: @Composable RowScope.() -> Unit,
) {
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    // Keep modifier chain structurally stable across press state so PointerInput nodes never reset mid-tap.
    val pressMod = modifier
        .heightIn(min = 48.dp)
        .alpha(if (pressed && enabled) 0.52f else 1f)
    androidx.compose.material3.TextButton(
        onClick = onClick,
        modifier = pressMod,
        enabled = enabled,
        shape = shape,
        colors = colors,
        elevation = elevation,
        border = border,
        contentPadding = contentPadding,
        interactionSource = interaction,
        content = content,
    )
}

@Composable
internal fun IconButton(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    colors: IconButtonColors = IconButtonDefaults.iconButtonColors(),
    interactionSource: MutableInteractionSource? = null,
    content: @Composable () -> Unit,
) {
    val palette = LocalModexPalette.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val hasBg = colors.containerColor != Color.Unspecified && colors.containerColor.alpha > 0f
    val effectiveColors = if (pressed && enabled && hasBg) {
        colors.copy(containerColor = pressedContainerColor(colors.containerColor, palette))
    } else colors
    val pressMod = modifier.alpha(if (pressed && enabled && !hasBg) 0.52f else 1f)
    androidx.compose.material3.IconButton(
        onClick = onClick,
        modifier = pressMod,
        enabled = enabled,
        colors = effectiveColors,
        interactionSource = interaction,
        content = content,
    )
}

@Composable
internal fun FilledIconButton(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    shape: Shape = IconButtonDefaults.filledShape,
    colors: IconButtonColors = IconButtonDefaults.filledIconButtonColors(),
    interactionSource: MutableInteractionSource? = null,
    content: @Composable () -> Unit,
) {
    val palette = LocalModexPalette.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val effectiveColors = if (pressed && enabled) {
        colors.copy(containerColor = pressedContainerColor(colors.containerColor, palette))
    } else colors
    androidx.compose.material3.FilledIconButton(
        onClick = onClick,
        modifier = modifier,
        enabled = enabled,
        shape = shape,
        colors = effectiveColors,
        interactionSource = interaction,
        content = content,
    )
}

@Composable
internal fun FilterChip(
    selected: Boolean,
    onClick: () -> Unit,
    label: @Composable () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    leadingIcon: (@Composable () -> Unit)? = null,
    trailingIcon: (@Composable () -> Unit)? = null,
    shape: Shape = ModexButtonShape,
    colors: SelectableChipColors = FilterChipDefaults.filterChipColors(),
    elevation: SelectableChipElevation? = FilterChipDefaults.filterChipElevation(),
    border: BorderStroke? = BorderStroke(
        0.5.dp,
        if (selected) LocalModexPalette.current.accent.copy(alpha = 0.45f) else softHairline(LocalModexPalette.current),
    ),
    interactionSource: MutableInteractionSource? = null,
) {
    val palette = LocalModexPalette.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val effectiveColors = if (pressed && enabled) {
        if (selected) {
            colors.copy(
                selectedContainerColor = pressedContainerColor(MaterialTheme.colorScheme.secondaryContainer, palette),
            )
        } else {
            colors.copy(
                containerColor = pressedContainerColor(cardControlSurfaceColor(palette), palette),
            )
        }
    } else colors
    androidx.compose.material3.FilterChip(
        selected = selected,
        onClick = onClick,
        label = label,
        modifier = modifier,
        enabled = enabled,
        leadingIcon = leadingIcon,
        trailingIcon = trailingIcon,
        shape = shape,
        colors = effectiveColors,
        elevation = elevation,
        border = border,
        interactionSource = interaction,
    )
}

@Composable
internal fun InputChip(
    selected: Boolean,
    onClick: () -> Unit,
    label: @Composable () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    leadingIcon: (@Composable () -> Unit)? = null,
    avatar: (@Composable () -> Unit)? = null,
    trailingIcon: (@Composable () -> Unit)? = null,
    shape: Shape = ModexButtonShape,
    colors: SelectableChipColors = InputChipDefaults.inputChipColors(),
    elevation: SelectableChipElevation? = InputChipDefaults.inputChipElevation(),
    border: BorderStroke? = BorderStroke(
        0.5.dp,
        if (selected) LocalModexPalette.current.accent.copy(alpha = 0.45f) else softHairline(LocalModexPalette.current),
    ),
    interactionSource: MutableInteractionSource? = null,
) {
    val palette = LocalModexPalette.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val effectiveColors = if (pressed && enabled) {
        if (selected) {
            colors.copy(
                selectedContainerColor = pressedContainerColor(MaterialTheme.colorScheme.secondaryContainer, palette),
            )
        } else {
            colors.copy(
                containerColor = pressedContainerColor(cardControlSurfaceColor(palette), palette),
            )
        }
    } else colors
    androidx.compose.material3.InputChip(
        selected = selected,
        onClick = onClick,
        label = label,
        modifier = modifier,
        enabled = enabled,
        leadingIcon = leadingIcon,
        avatar = avatar,
        trailingIcon = trailingIcon,
        shape = shape,
        colors = effectiveColors,
        elevation = elevation,
        border = border,
        interactionSource = interaction,
    )
}

@Composable
internal fun DropdownMenuItem(
    text: @Composable () -> Unit,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    leadingIcon: (@Composable () -> Unit)? = null,
    trailingIcon: (@Composable () -> Unit)? = null,
    enabled: Boolean = true,
    colors: MenuItemColors = MenuDefaults.itemColors(),
    contentPadding: PaddingValues = MenuDefaults.DropdownMenuItemContentPadding,
    interactionSource: MutableInteractionSource? = null,
) {
    val palette = LocalModexPalette.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val bgMod = modifier.background(
        if (pressed && enabled) pressedContainerColor(cardControlSurfaceColor(palette), palette) else Color.Transparent,
    )
    androidx.compose.material3.DropdownMenuItem(
        text = text,
        onClick = onClick,
        modifier = bgMod,
        leadingIcon = leadingIcon,
        trailingIcon = trailingIcon,
        enabled = enabled,
        colors = colors,
        contentPadding = contentPadding,
        interactionSource = interaction,
    )
}

@Composable
internal fun Surface(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    shape: Shape = RectangleShape,
    color: Color = MaterialTheme.colorScheme.surface,
    contentColor: Color = contentColorFor(color),
    tonalElevation: Dp = 0.dp,
    shadowElevation: Dp = 0.dp,
    border: BorderStroke? = null,
    interactionSource: MutableInteractionSource? = null,
    content: @Composable () -> Unit,
) {
    val palette = LocalModexPalette.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val transparent = color == Color.Unspecified || color.alpha == 0f
    val effectiveColor = if (pressed && enabled && !transparent) pressedContainerColor(color, palette) else color
    val pressMod = modifier.alpha(if (pressed && enabled && transparent) 0.55f else 1f)
    androidx.compose.material3.Surface(
        onClick = onClick,
        modifier = pressMod,
        enabled = enabled,
        shape = shape,
        color = effectiveColor,
        contentColor = contentColor,
        tonalElevation = tonalElevation,
        shadowElevation = shadowElevation,
        border = border,
        interactionSource = interaction,
        content = content,
    )
}
