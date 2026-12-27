package dev.modex

import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.spring
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.interaction.Interaction
import androidx.compose.foundation.interaction.InteractionSource
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.PressInteraction
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.ButtonColors
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ButtonElevation
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.IconButtonColors
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.InputChipDefaults
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.MenuDefaults
import androidx.compose.material3.MenuItemColors
import androidx.compose.material3.ProvideTextStyle
import androidx.compose.material3.SelectableChipColors
import androidx.compose.material3.SelectableChipElevation
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.contentColorFor
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.State
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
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

private fun isSolidNeutralSurface(color: Color, palette: ModexPalette): Boolean =
    color == palette.base ||
        color == palette.mantle ||
        color == palette.crust ||
        color == palette.surface ||
        color == palette.overlay

@Composable
private fun ModexGlassPillButton(
    onClick: () -> Unit,
    modifier: Modifier,
    enabled: Boolean,
    shape: Shape,
    containerColor: Color,
    contentColor: Color,
    border: BorderStroke?,
    contentPadding: PaddingValues,
    interactionSource: MutableInteractionSource,
    isAccent: Boolean,
    content: @Composable RowScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val useSculptedAccent = uiStyle == ModexUiStyle.GLASSY && enhanced && isAccent && enabled
    androidx.compose.material3.Surface(
        onClick = onClick,
        modifier = modifier.semantics { role = Role.Button },
        enabled = enabled,
        shape = shape,
        color = if (useSculptedAccent) Color.Transparent else containerColor,
        contentColor = contentColor,
        tonalElevation = 0.dp,
        shadowElevation = 0.dp,
        border = border,
        interactionSource = interactionSource,
    ) {
        Box(
            modifier = Modifier
                .defaultMinSize(
                    minWidth = ButtonDefaults.MinWidth,
                    minHeight = ButtonDefaults.MinHeight,
                )
                .then(
                    if (uiStyle == ModexUiStyle.GLASSY && enabled) {
                        Modifier.modexLiquidGlassButtonLook(
                            shape = shape,
                            fill = containerColor,
                            contentColor = contentColor,
                            isAccent = isAccent,
                            enabled = enabled,
                        )
                    } else {
                        Modifier.modexGlassSheen(
                            shape = shape,
                            palette = palette,
                            uiStyle = uiStyle,
                            enhancedEffects = enhanced,
                            strong = isAccent,
                        )
                    },
                ),
            contentAlignment = Alignment.Center,
        ) {
            CompositionLocalProvider(LocalContentColor provides contentColor) {
                ProvideTextStyle(value = MaterialTheme.typography.labelLarge) {
                    Row(
                        modifier = Modifier.padding(contentPadding),
                        horizontalArrangement = Arrangement.Center,
                        verticalAlignment = Alignment.CenterVertically,
                        content = content,
                    )
                }
            }
        }
    }
}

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
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    if (uiStyle == ModexUiStyle.GLASSY) {
        val rawBg = if (enabled) colors.containerColor else colors.disabledContainerColor
        val hasFill = rawBg != Color.Unspecified && rawBg != Color.Transparent && rawBg.alpha > 0f
        val isAccentSolid = rawBg.alpha >= 0.85f && !isSolidNeutralSurface(rawBg, palette)
        val glassBg = if (rawBg.alpha >= 0.85f && !isAccentSolid) {
            modexGlassSurfaceColor(rawBg, palette, uiStyle, strong = false, enhancedEffects = enhanced)
        } else {
            rawBg
        }
        val effectiveBg = if (pressed && enabled && hasFill) pressedContainerColor(glassBg, palette) else glassBg
        val effectiveContent = if (enabled) colors.contentColor else colors.disabledContentColor
        ModexGlassPillButton(
            onClick = onClick,
            modifier = modifier,
            enabled = enabled,
            shape = shape,
            containerColor = effectiveBg,
            contentColor = effectiveContent,
            border = null,
            contentPadding = contentPadding,
            interactionSource = interaction,
            isAccent = enabled && isAccentSolid,
            content = content,
        )
        return
    }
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
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    if (uiStyle == ModexUiStyle.GLASSY) {
        val rawBg = if (enabled) colors.containerColor else colors.disabledContainerColor
        val hasFill = rawBg != Color.Unspecified && rawBg != Color.Transparent && rawBg.alpha > 0f
        val isAccentSolid = rawBg.alpha >= 0.85f && !isSolidNeutralSurface(rawBg, palette)
        val glassBg = if (hasFill && rawBg.alpha >= 0.85f && !isAccentSolid) {
            modexGlassSurfaceColor(rawBg, palette, uiStyle, strong = false, enhancedEffects = enhanced)
        } else {
            rawBg
        }
        val effectiveBg = if (pressed && enabled && hasFill) pressedContainerColor(glassBg, palette) else glassBg
        val effectiveContent = if (enabled) colors.contentColor else colors.disabledContentColor
        ModexGlassPillButton(
            onClick = onClick,
            modifier = modifier,
            enabled = enabled,
            shape = shape,
            containerColor = effectiveBg,
            contentColor = effectiveContent,
            border = null,
            contentPadding = contentPadding,
            interactionSource = interaction,
            isAccent = enabled && isAccentSolid,
            content = content,
        )
        return
    }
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
    border: BorderStroke? = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) {
        null
    } else {
        BorderStroke(
            0.5.dp,
            if (enabled) softHairline(LocalModexPalette.current) else softHairline(LocalModexPalette.current).copy(alpha = 0.45f),
        )
    },
    contentPadding: PaddingValues = ButtonDefaults.ContentPadding,
    interactionSource: MutableInteractionSource? = null,
    content: @Composable RowScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    if (uiStyle == ModexUiStyle.GLASSY) {
        val rawBg = if (enabled) colors.containerColor else colors.disabledContainerColor
        val hasFill = rawBg != Color.Unspecified && rawBg.alpha > 0f
        val defaultSecondary = cardControlSurfaceColor(palette)
        val glassBg = when {
            !enabled && rawBg.alpha < 0.85f -> modexLiquidGlassSecondaryFill(palette, enhanced).copy(alpha = 0.28f)
            !hasFill || isSolidNeutralSurface(rawBg, palette) && rawBg == defaultSecondary ->
                modexLiquidGlassSecondaryFill(palette, enhanced)
            rawBg.alpha >= 0.85f ->
                modexGlassSurfaceColor(rawBg, palette, uiStyle, strong = false, enhancedEffects = enhanced)
            else -> rawBg
        }
        val effectiveBg = if (pressed && enabled) {
            pressedContainerColor(glassBg, palette)
        } else {
            glassBg
        }
        val effectiveContent = if (enabled) colors.contentColor else colors.disabledContentColor
        ModexGlassPillButton(
            onClick = onClick,
            modifier = modifier,
            enabled = enabled,
            shape = shape,
            containerColor = effectiveBg,
            contentColor = effectiveContent,
            border = null,
            contentPadding = contentPadding,
            interactionSource = interaction,
            isAccent = false,
            content = content,
        )
        return
    }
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
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val rawBg = if (enabled) colors.containerColor else colors.disabledContainerColor
    val hasBg = colors.containerColor != Color.Unspecified && colors.containerColor.alpha > 0f
    if (uiStyle == ModexUiStyle.GLASSY && hasBg) {
        val isAccentSolid = rawBg.alpha >= 0.85f && !isSolidNeutralSurface(rawBg, palette)
        val glassBg = if (rawBg.alpha >= 0.85f && !isAccentSolid) {
            modexGlassSurfaceColor(rawBg, palette, uiStyle, strong = false, enhancedEffects = enhanced)
        } else {
            rawBg
        }
        val effectiveBg = if (pressed && enabled) pressedContainerColor(glassBg, palette) else glassBg
        val effectiveContent = if (enabled) colors.contentColor else colors.disabledContentColor
        val useSculptedAccent = enhanced && enabled && isAccentSolid
        androidx.compose.material3.Surface(
            onClick = onClick,
            modifier = modifier
                .semantics { role = Role.Button }
                .minimumInteractiveComponentSize()
                .size(40.dp),
            enabled = enabled,
            shape = CircleShape,
            color = if (useSculptedAccent) Color.Transparent else effectiveBg,
            contentColor = effectiveContent,
            tonalElevation = 0.dp,
            shadowElevation = 0.dp,
            interactionSource = interaction,
        ) {
            Box(
                modifier = if (enabled) {
                    Modifier.modexLiquidGlassButtonLook(
                        shape = CircleShape,
                        fill = effectiveBg,
                        contentColor = effectiveContent,
                        isAccent = isAccentSolid,
                        enabled = enabled,
                    )
                } else {
                    Modifier
                },
                contentAlignment = Alignment.Center,
            ) {
                CompositionLocalProvider(LocalContentColor provides effectiveContent, content = content)
            }
        }
        return
    }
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
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    if (uiStyle == ModexUiStyle.GLASSY) {
        val rawBg = if (enabled) colors.containerColor else colors.disabledContainerColor
        val isAccentSolid = rawBg.alpha >= 0.85f && !isSolidNeutralSurface(rawBg, palette)
        val glassBg = if (rawBg.alpha >= 0.85f && !isAccentSolid) {
            modexGlassSurfaceColor(rawBg, palette, uiStyle, strong = false, enhancedEffects = enhanced)
        } else {
            rawBg
        }
        val effectiveBg = if (pressed && enabled) pressedContainerColor(glassBg, palette) else glassBg
        val effectiveContent = if (enabled) colors.contentColor else colors.disabledContentColor
        val useSculptedAccent = enhanced && enabled && isAccentSolid
        androidx.compose.material3.Surface(
            onClick = onClick,
            modifier = modifier
                .semantics { role = Role.Button }
                .minimumInteractiveComponentSize()
                .size(40.dp),
            enabled = enabled,
            shape = shape,
            color = if (useSculptedAccent) Color.Transparent else effectiveBg,
            contentColor = effectiveContent,
            tonalElevation = 0.dp,
            shadowElevation = 0.dp,
            interactionSource = interaction,
        ) {
            Box(
                modifier = if (enabled) {
                    Modifier.modexLiquidGlassButtonLook(
                        shape = shape,
                        fill = effectiveBg,
                        contentColor = effectiveContent,
                        isAccent = isAccentSolid,
                        enabled = enabled,
                    )
                } else {
                    Modifier
                },
                contentAlignment = Alignment.Center,
            ) {
                CompositionLocalProvider(LocalContentColor provides effectiveContent, content = content)
            }
        }
        return
    }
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
    colors: SelectableChipColors = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) {
        val palette = LocalModexPalette.current
        val enhanced = LocalModexEnhancedEffects.current
        val chipBg = modexLiquidGlassSecondaryFill(palette, enhanced)
        FilterChipDefaults.filterChipColors(
            containerColor = chipBg,
            labelColor = palette.text,
            iconColor = palette.subtext,
            selectedContainerColor = palette.accent.copy(alpha = if (palette.isDark) 0.22f else 0.16f),
            selectedLabelColor = palette.accent,
            selectedLeadingIconColor = palette.accent,
            selectedTrailingIconColor = palette.subtext,
            disabledContainerColor = chipBg.copy(alpha = 0.50f),
            disabledLabelColor = palette.subtext.copy(alpha = 0.55f),
            disabledLeadingIconColor = palette.subtext.copy(alpha = 0.45f),
            disabledTrailingIconColor = palette.subtext.copy(alpha = 0.45f),
        )
    } else {
        FilterChipDefaults.filterChipColors()
    },
    elevation: SelectableChipElevation? = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) {
        null
    } else {
        FilterChipDefaults.filterChipElevation()
    },
    border: BorderStroke? = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) {
        null
    } else {
        BorderStroke(
            0.5.dp,
            if (selected) LocalModexPalette.current.accent.copy(alpha = 0.45f) else softHairline(LocalModexPalette.current),
        )
    },
    interactionSource: MutableInteractionSource? = null,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val effectiveColors = if (pressed && enabled) {
        if (selected) {
            val baseSelected = if (uiStyle == ModexUiStyle.GLASSY) {
                modexGlassSurfaceColor(MaterialTheme.colorScheme.secondaryContainer, palette, uiStyle, strong = false, enhancedEffects = enhanced)
            } else {
                MaterialTheme.colorScheme.secondaryContainer
            }
            colors.copy(selectedContainerColor = pressedContainerColor(baseSelected, palette))
        } else {
            val baseUnselected = if (uiStyle == ModexUiStyle.GLASSY) {
                modexGlassSurfaceColor(cardControlSurfaceColor(palette), palette, uiStyle, strong = false, enhancedEffects = enhanced)
            } else {
                cardControlSurfaceColor(palette)
            }
            colors.copy(containerColor = pressedContainerColor(baseUnselected, palette))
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
    colors: SelectableChipColors = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) {
        val palette = LocalModexPalette.current
        val enhanced = LocalModexEnhancedEffects.current
        val chipBg = modexLiquidGlassSecondaryFill(palette, enhanced)
        InputChipDefaults.inputChipColors(
            containerColor = chipBg,
            labelColor = palette.text,
            leadingIconColor = palette.subtext,
            trailingIconColor = palette.subtext,
            selectedContainerColor = palette.accent.copy(alpha = if (palette.isDark) 0.22f else 0.16f),
            selectedLabelColor = palette.accent,
            selectedLeadingIconColor = palette.accent,
            selectedTrailingIconColor = palette.subtext,
            disabledContainerColor = chipBg.copy(alpha = 0.50f),
            disabledLabelColor = palette.subtext.copy(alpha = 0.55f),
            disabledLeadingIconColor = palette.subtext.copy(alpha = 0.45f),
            disabledTrailingIconColor = palette.subtext.copy(alpha = 0.45f),
        )
    } else {
        InputChipDefaults.inputChipColors()
    },
    elevation: SelectableChipElevation? = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) {
        null
    } else {
        InputChipDefaults.inputChipElevation()
    },
    border: BorderStroke? = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) {
        null
    } else {
        BorderStroke(
            0.5.dp,
            if (selected) LocalModexPalette.current.accent.copy(alpha = 0.45f) else softHairline(LocalModexPalette.current),
        )
    },
    interactionSource: MutableInteractionSource? = null,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val effectiveColors = if (pressed && enabled) {
        if (selected) {
            val baseSelected = if (uiStyle == ModexUiStyle.GLASSY) {
                modexGlassSurfaceColor(MaterialTheme.colorScheme.secondaryContainer, palette, uiStyle, strong = false, enhancedEffects = enhanced)
            } else {
                MaterialTheme.colorScheme.secondaryContainer
            }
            colors.copy(selectedContainerColor = pressedContainerColor(baseSelected, palette))
        } else {
            val baseUnselected = if (uiStyle == ModexUiStyle.GLASSY) {
                modexGlassSurfaceColor(cardControlSurfaceColor(palette), palette, uiStyle, strong = false, enhancedEffects = enhanced)
            } else {
                cardControlSurfaceColor(palette)
            }
            colors.copy(containerColor = pressedContainerColor(baseUnselected, palette))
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

@Composable
internal fun ModexSwitch(
    checked: Boolean,
    onCheckedChange: ((Boolean) -> Unit)?,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    interactionSource: MutableInteractionSource? = null,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    if (uiStyle == ModexUiStyle.BASIC) {
        androidx.compose.material3.Switch(
            checked = checked,
            onCheckedChange = onCheckedChange,
            modifier = modifier,
            enabled = enabled,
            interactionSource = interactionSource,
            colors = SwitchDefaults.colors(
                checkedThumbColor = palette.onAccent,
                checkedTrackColor = palette.accent,
                uncheckedThumbColor = palette.subtext,
                uncheckedTrackColor = controlTrackColor(palette),
                uncheckedBorderColor = softHairline(palette),
                disabledCheckedThumbColor = palette.onAccent.copy(alpha = 0.92f),
                disabledCheckedTrackColor = palette.accent.copy(alpha = 0.46f),
                disabledUncheckedThumbColor = palette.subtext.copy(alpha = 0.75f),
                disabledUncheckedTrackColor = controlTrackColor(palette).copy(alpha = 0.72f),
                disabledUncheckedBorderColor = softHairline(palette).copy(alpha = 0.78f),
            ),
        )
        return
    }

    val interaction = interactionSource ?: remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled = enabled)
    val colors = modexLiquidGlassSwitchColors(palette, enhanced)
    val progress by animateFloatAsState(
        targetValue = if (checked) 1f else 0f,
        animationSpec = if (enhanced) {
            spring(dampingRatio = 0.78f, stiffness = Spring.StiffnessMedium)
        } else {
            snap()
        },
        label = "switchProgress",
    )
    val thumbWidth by animateDpAsState(
        targetValue = if (pressed && enabled && enhanced) 31.dp else 26.dp,
        animationSpec = if (enhanced) {
            spring(dampingRatio = 0.72f, stiffness = Spring.StiffnessMediumLow)
        } else {
            snap()
        },
        label = "switchThumbWidth",
    )

    val trackWidth = 54.dp
    val trackHeight = 32.dp
    val thumbInset = 3.dp
    val thumbHeight = 26.dp

    val interactiveMod = if (onCheckedChange != null) {
        Modifier
            .minimumInteractiveComponentSize()
            .toggleable(
                value = checked,
                enabled = enabled,
                role = Role.Switch,
                interactionSource = interaction,
                indication = null,
                onValueChange = onCheckedChange,
            )
    } else {
        Modifier
    }

    Box(
        modifier = modifier
            .then(interactiveMod)
            .alpha(if (enabled) 1f else 0.45f),
        contentAlignment = Alignment.Center,
    ) {
        Canvas(modifier = Modifier.size(width = trackWidth, height = trackHeight)) {
            val w = size.width
            val h = size.height
            val trackCorner = CornerRadius(h / 2f, h / 2f)
            val clampedProgress = progress.coerceIn(0f, 1f)

            val trackTop = lerp(colors.uncheckedTrackTop, colors.checkedTrackTop, clampedProgress)
            val trackBottom = lerp(colors.uncheckedTrackBottom, colors.checkedTrackBottom, clampedProgress)
            drawRoundRect(
                brush = Brush.verticalGradient(
                    0.0f to trackTop,
                    1.0f to trackBottom,
                    startY = 0f,
                    endY = h,
                ),
                cornerRadius = trackCorner,
            )

            val insetPx = thumbInset.toPx()
            val tHeightPx = thumbHeight.toPx()
            val tWidthPx = thumbWidth.toPx().coerceAtMost(w - insetPx * 2f)
            val thumbX = insetPx + (w - tWidthPx - insetPx * 2f) * clampedProgress
            val thumbY = (h - tHeightPx) / 2f
            val thumbCenterX = thumbX + tWidthPx / 2f
            val thumbCenterY = thumbY + tHeightPx / 2f

            if (clampedProgress > 0.01f) {
                drawRoundRect(
                    brush = Brush.radialGradient(
                        0.0f to colors.checkedTrackGlow.copy(alpha = colors.checkedTrackGlow.alpha * clampedProgress),
                        1.0f to Color.Transparent,
                        center = Offset(thumbCenterX, thumbCenterY),
                        radius = h * 0.95f,
                    ),
                    cornerRadius = trackCorner,
                )
            }

            if (enhanced) {
                drawRoundRect(
                    brush = Brush.verticalGradient(
                        0.0f to Color.White.copy(alpha = if (palette.isDark) 0.14f else 0.20f),
                        0.52f to Color.Transparent,
                        startY = 0f,
                        endY = h,
                    ),
                    cornerRadius = trackCorner,
                )
            }

            val rimTint = lerp(colors.uncheckedRimTint, colors.checkedRimTint, clampedProgress)
            val rimTopAlpha = if (palette.isDark) 0.50f else 0.75f
            val rimStrokePx = 1.dp.toPx()
            drawRoundRect(
                brush = Brush.linearGradient(
                    0.0f to rimTint.copy(alpha = rimTopAlpha),
                    0.46f to Color.Transparent,
                    0.66f to Color.Transparent,
                    1.0f to rimTint.copy(alpha = 0.18f),
                    start = Offset.Zero,
                    end = Offset(w, h),
                ),
                topLeft = Offset(rimStrokePx / 2f, rimStrokePx / 2f),
                size = Size((w - rimStrokePx).coerceAtLeast(1f), (h - rimStrokePx).coerceAtLeast(1f)),
                cornerRadius = CornerRadius((h - rimStrokePx) / 2f, (h - rimStrokePx) / 2f),
                style = Stroke(width = rimStrokePx),
            )

            // Soft contact shadow directly underneath the glass droplet.
            val thumbCorner = CornerRadius(tHeightPx / 2f, tHeightPx / 2f)
            val shadowOffsetY = 1.dp.toPx()
            drawRoundRect(
                color = Color.Black.copy(alpha = if (palette.isDark) 0.28f else 0.15f),
                topLeft = Offset(thumbX, thumbY + shadowOffsetY),
                size = Size(tWidthPx, tHeightPx),
                cornerRadius = thumbCorner,
            )

            val thumbCenterColor = lerp(colors.uncheckedThumbCenter, colors.checkedThumbCenter, clampedProgress)
            val thumbEdgeColor = lerp(colors.uncheckedThumbEdge, colors.checkedThumbEdge, clampedProgress)
            drawRoundRect(
                brush = Brush.radialGradient(
                    0.0f to thumbCenterColor,
                    0.78f to lerp(thumbCenterColor, thumbEdgeColor, 0.55f),
                    1.0f to thumbEdgeColor,
                    center = Offset(thumbX + tWidthPx * 0.36f, thumbY + tHeightPx * 0.30f),
                    radius = maxOf(tWidthPx, tHeightPx) * 0.85f,
                ),
                topLeft = Offset(thumbX, thumbY),
                size = Size(tWidthPx, tHeightPx),
                cornerRadius = thumbCorner,
            )

            if (enhanced) {
                val glossAlpha = if (thumbCenterColor.luminance() < 0.35f) {
                    0.28f
                } else if (palette.isDark) {
                    0.52f
                } else {
                    0.72f
                }
                drawRoundRect(
                    brush = Brush.verticalGradient(
                        0.0f to Color.White.copy(alpha = glossAlpha),
                        0.42f to Color.Transparent,
                        startY = thumbY,
                        endY = thumbY + tHeightPx,
                    ),
                    topLeft = Offset(thumbX, thumbY),
                    size = Size(tWidthPx, tHeightPx),
                    cornerRadius = thumbCorner,
                )
            }

            val thumbRimAlpha = if (thumbCenterColor.luminance() < 0.35f) 0.42f else 0.85f
            val thumbRimPx = 0.85.dp.toPx()
            drawRoundRect(
                brush = Brush.linearGradient(
                    0.0f to Color.White.copy(alpha = thumbRimAlpha),
                    0.50f to Color.Transparent,
                    1.0f to Color.White.copy(alpha = 0.20f),
                    start = Offset(thumbX, thumbY),
                    end = Offset(thumbX + tWidthPx, thumbY + tHeightPx),
                ),
                topLeft = Offset(thumbX + thumbRimPx / 2f, thumbY + thumbRimPx / 2f),
                size = Size((tWidthPx - thumbRimPx).coerceAtLeast(1f), (tHeightPx - thumbRimPx).coerceAtLeast(1f)),
                cornerRadius = CornerRadius((tHeightPx - thumbRimPx) / 2f, (tHeightPx - thumbRimPx) / 2f),
                style = Stroke(width = thumbRimPx),
            )
        }
    }
}
