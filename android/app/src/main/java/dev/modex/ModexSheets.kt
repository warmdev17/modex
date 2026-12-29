package dev.modex

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.snap
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.dismiss
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

@Composable
internal fun modexOutlinedTextFieldColors(
    transparentContainer: Boolean = false,
): TextFieldColors {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val glassy = uiStyle == ModexUiStyle.GLASSY
    val fill = when {
        transparentContainer -> Color.Transparent
        glassy -> modexGlassSurfaceColor(palette.mantle, palette, uiStyle, strong = false, enhancedEffects = enhanced)
        else -> palette.mantle
    }
    val disabledFill = when {
        transparentContainer -> Color.Transparent
        glassy -> fill.copy(alpha = (fill.alpha * 0.65f).coerceAtLeast(0.45f))
        else -> palette.mantle.copy(alpha = 0.6f)
    }
    val unfocusedBorder = if (glassy) softHairline(palette) else palette.hairline
    return OutlinedTextFieldDefaults.colors(
        focusedContainerColor = fill,
        unfocusedContainerColor = fill,
        disabledContainerColor = disabledFill,
        errorContainerColor = fill,
        focusedBorderColor = palette.accent,
        unfocusedBorderColor = unfocusedBorder,
        disabledBorderColor = unfocusedBorder.copy(alpha = 0.5f),
        errorBorderColor = palette.danger,
        focusedTextColor = palette.text,
        unfocusedTextColor = palette.text,
        disabledTextColor = palette.subtext,
        errorTextColor = palette.text,
        focusedPlaceholderColor = palette.subtext.copy(alpha = 0.7f),
        unfocusedPlaceholderColor = palette.subtext.copy(alpha = 0.7f),
        disabledPlaceholderColor = palette.subtext.copy(alpha = 0.45f),
        focusedLabelColor = palette.accent,
        unfocusedLabelColor = palette.subtext,
        disabledLabelColor = palette.subtext.copy(alpha = 0.5f),
        errorLabelColor = palette.danger,
        cursorColor = palette.accent,
        errorCursorColor = palette.danger,
    )
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
internal fun ModexAlertDialog(
    onDismissRequest: () -> Unit,
    title: @Composable () -> Unit,
    text: (@Composable () -> Unit)? = null,
    confirmButton: @Composable () -> Unit,
    dismissButton: (@Composable () -> Unit)? = null,
    icon: (@Composable () -> Unit)? = null,
    titleContentColor: Color = LocalModexPalette.current.text,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val dialogShape = RoundedCornerShape(20.dp)
    if (uiStyle == ModexUiStyle.BASIC) {
        AlertDialog(
            onDismissRequest = onDismissRequest,
            containerColor = palette.base,
            titleContentColor = titleContentColor,
            textContentColor = palette.text,
            tonalElevation = 0.dp,
            shape = dialogShape,
            icon = icon,
            title = {
                ProvideTextStyle(MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold)) {
                    title()
                }
            },
            text = text,
            confirmButton = confirmButton,
            dismissButton = dismissButton,
        )
        return
    }
    BasicAlertDialog(onDismissRequest = onDismissRequest) {
        SyncDialogSystemBars(palette, clearDimBehind = false)
        androidx.compose.material3.Surface(
            color = modexFloatingGlassOverlayColor(palette.base, palette, uiStyle, enhancedEffects = enhanced),
            contentColor = palette.text,
            tonalElevation = 0.dp,
            shadowElevation = 0.dp,
            shape = dialogShape,
            border = modexGlassBorder(palette, uiStyle, enhancedEffects = enhanced),
        ) {
            Column(
                modifier = Modifier
                    .widthIn(min = 280.dp, max = 560.dp)
                    .modexGlassSheen(
                        shape = dialogShape,
                        palette = palette,
                        uiStyle = uiStyle,
                        enhancedEffects = enhanced,
                        strong = true,
                    )
                    .padding(24.dp),
            ) {
                if (icon != null) {
                    Box(
                        modifier = Modifier
                            .align(Alignment.CenterHorizontally)
                            .padding(bottom = 16.dp),
                    ) {
                        icon()
                    }
                }
                Box(
                    modifier = Modifier
                        .align(if (icon != null) Alignment.CenterHorizontally else Alignment.Start)
                        .padding(bottom = 16.dp),
                ) {
                    androidx.compose.runtime.CompositionLocalProvider(LocalContentColor provides titleContentColor) {
                        ProvideTextStyle(MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold)) {
                            title()
                        }
                    }
                }
                if (text != null) {
                    Box(
                        modifier = Modifier
                            .weight(1f, fill = false)
                            .padding(bottom = 24.dp),
                    ) {
                        androidx.compose.runtime.CompositionLocalProvider(LocalContentColor provides palette.text) {
                            ProvideTextStyle(MaterialTheme.typography.bodyMedium) {
                                text()
                            }
                        }
                    }
                }
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    dismissButton?.invoke()
                    confirmButton()
                }
            }
        }
    }
}

/** Shared flat circular top-bar button meeting the 48 dp touch-target rule. */
@Composable
internal fun ModexHeaderCircleButton(
    icon: ChatIcon,
    description: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    tint: Color? = null,
    buttonSize: Dp = 48.dp,
    circleSize: Dp = 40.dp,
    glyphSize: Dp = 20.dp,
    showActivityDot: Boolean = false,
) {
    val palette = LocalModexPalette.current
    val liquidGlassActive = LocalLiquidGlassBackdrop.current?.active == true
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val baseFill = modexGlassInnerControlColor(palette.surface, palette)
    val buttonFill = if (pressed && enabled) pressedContainerColor(baseFill, palette) else baseFill
    val lensTint = if (liquidGlassActive) {
        modexLiquidGlassLensTintColor(palette, LiquidGlassRole.HEADER_CIRCLE, pressed = pressed && enabled)
    } else {
        Color.Transparent
    }
    val iconColor = if (enabled) (tint ?: palette.text) else palette.subtext.copy(alpha = 0.5f)
    Box(
        modifier
            .size(buttonSize)
            .clip(CircleShape)
            .clickable(
                enabled = enabled,
                interactionSource = interaction,
                indication = null,
                role = Role.Button,
                onClick = onClick,
            )
            .semantics { contentDescription = description },
        contentAlignment = Alignment.Center,
    ) {
        Box(modifier = Modifier.size(circleSize)) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .let { base ->
                        if (liquidGlassActive) {
                            base.modexLiquidGlassLens(
                                shape = CircleShape,
                                cornerRadius = circleSize / 2,
                                tintColor = lensTint,
                                fallbackBase = palette.base,
                                blurRadius = 14.dp,
                                refractStrength = 9.dp,
                                bevelWidth = 10.dp,
                                rimIntensity = 0.90f,
                            )
                        } else {
                            base
                                .clip(CircleShape)
                                .background(buttonFill, CircleShape)
                                .modexGlassSheen(CircleShape, palette, strong = false)
                        }
                    },
                contentAlignment = Alignment.Center,
            ) {
                ChatGlyph(
                    icon,
                    color = iconColor,
                    glyphSize = glyphSize,
                )
            }
            if (showActivityDot) {
                Box(
                    modifier = Modifier
                        .align(Alignment.TopEnd)
                        .offset(x = 1.dp, y = (-1).dp)
                        .size(10.dp)
                        .background(palette.base, CircleShape)
                        .padding(1.5.dp)
                        .background(palette.accent, CircleShape),
                )
            }
        }
    }
}

@Composable
internal fun <T> ModexSegmentedControl(
    options: List<Pair<T, String>>,
    selected: T?,
    onSelect: (T) -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    compact: Boolean = false,
    selectedAccent: ((T) -> Color?)? = null,
) {
    if (options.isEmpty()) return
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val glassy = uiStyle == ModexUiStyle.GLASSY
    val inset = 4.dp
    val horizontalPad = if (compact) 8.dp else 10.dp
    val labelStyle = if (compact) MaterialTheme.typography.labelMedium else MaterialTheme.typography.labelLarge
    val hairline = softHairline(palette)
    val trackColor = modexGlassSurfaceColor(controlTrackColor(palette), palette, uiStyle, strong = false, enhancedEffects = enhanced)
    val trackBorder = when {
        glassy -> modexGlassBorder(palette, uiStyle, enhancedEffects = enhanced)
        palette.isDark && palette.crust == palette.base -> BorderStroke(0.5.dp, hairline)
        else -> null
    }
    Surface(
        color = trackColor,
        shape = CircleShape,
        border = trackBorder,
        modifier = modifier.fillMaxWidth(),
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .height(IntrinsicSize.Min)
                .padding(horizontal = inset)
                .selectableGroup(),
            horizontalArrangement = Arrangement.spacedBy(inset),
        ) {
            options.forEach { (value, label) ->
                val isSelected = value == selected
                val customTint = if (isSelected) selectedAccent?.invoke(value) else null
                val interaction = remember(value) { MutableInteractionSource() }
                val pressed by interaction.collectModexPressedAsState(enabled)
                val targetThumbColor = when {
                    !isSelected -> Color.Transparent
                    customTint != null -> customTint.copy(alpha = if (palette.isDark) 0.16f else 0.12f)
                    else -> modexGlassSurfaceColor(
                        controlThumbColor(palette),
                        palette,
                        uiStyle,
                        strong = true,
                        enhancedEffects = enhanced,
                    )
                }
                val animatedThumbColor by animateColorAsState(
                    targetValue = targetThumbColor,
                    animationSpec = if (enhanced) tween(durationMillis = 160) else snap(),
                    label = "segmentedThumbColor",
                )
                val pillColor = when {
                    pressed && enabled && !isSelected -> palette.surface.copy(alpha = 0.45f)
                    pressed && enabled -> pressedContainerColor(animatedThumbColor, palette)
                    else -> animatedThumbColor
                }
                val pillBorder = when {
                    customTint != null -> if (glassy) {
                        modexGlassBorder(palette, uiStyle, accent = customTint.copy(alpha = 0.65f), enhancedEffects = enhanced)
                    } else {
                        BorderStroke(0.5.dp, customTint.copy(alpha = 0.55f))
                    }
                    isSelected -> if (glassy) {
                        modexGlassBorder(palette, uiStyle, enhancedEffects = enhanced)
                    } else {
                        BorderStroke(0.5.dp, hairline.copy(alpha = 0.75f))
                    }
                    else -> null
                }
                Box(
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxHeight()
                        .heightIn(min = 48.dp)
                        .selectable(
                            selected = isSelected,
                            enabled = enabled,
                            role = Role.Tab,
                            interactionSource = interaction,
                            indication = null,
                            onClick = { if (!isSelected) onSelect(value) },
                        )
                        .padding(vertical = inset),
                    contentAlignment = Alignment.Center,
                ) {
                    Box(
                        contentAlignment = Alignment.Center,
                        modifier = Modifier
                            .fillMaxSize()
                            .clip(CircleShape)
                            .background(pillColor, CircleShape)
                            .then(
                                if (isSelected && glassy) {
                                    Modifier.modexGlassSheen(CircleShape, palette, uiStyle, enhancedEffects = enhanced, strong = true)
                                } else {
                                    Modifier
                                },
                            )
                            .then(if (pillBorder != null) Modifier.border(pillBorder, CircleShape) else Modifier)
                            .padding(horizontal = horizontalPad, vertical = 8.dp),
                    ) {
                        Text(
                            label,
                            style = labelStyle,
                            fontWeight = if (isSelected) FontWeight.SemiBold else FontWeight.Medium,
                            color = when {
                                !enabled -> palette.subtext.copy(alpha = 0.5f)
                                customTint != null -> customTint
                                isSelected -> palette.text
                                else -> palette.subtext
                            },
                            maxLines = 1,
                            softWrap = false,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        }
    }
}

@Composable
internal fun ModexTextField(
    label: String,
    value: String,
    onValueChange: (String) -> Unit,
    modifier: Modifier = Modifier,
    placeholder: String = "",
    enabled: Boolean = true,
    isError: Boolean = false,
    singleLine: Boolean = true,
    maxLines: Int = if (singleLine) 1 else Int.MAX_VALUE,
    monospace: Boolean = false,
    supportingText: String? = null,
    labelAction: (@Composable () -> Unit)? = null,
    keyboardOptions: KeyboardOptions = KeyboardOptions.Default,
    keyboardActions: KeyboardActions = KeyboardActions.Default,
    showLabel: Boolean = true,
) {
    val palette = LocalModexPalette.current
    val baseStyle: TextStyle = if (monospace) {
        MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace)
    } else {
        MaterialTheme.typography.bodyMedium
    }
    Column(modifier = modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (showLabel) {
            Row(
                Modifier.fillMaxWidth().padding(horizontal = 2.dp),
                verticalAlignment = Alignment.Bottom,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text(
                    label,
                    style = MaterialTheme.typography.labelMedium,
                    color = if (isError) palette.danger else palette.subtext,
                    modifier = Modifier
                        .weight(1f, fill = false)
                        .then(if (labelAction != null) Modifier.padding(bottom = 4.dp) else Modifier),
                )
                labelAction?.invoke()
            }
        }
        val fieldShape = RoundedCornerShape(14.dp)
        val uiStyle = LocalModexUiStyle.current
        val enhanced = LocalModexEnhancedEffects.current
        val glassy = uiStyle == ModexUiStyle.GLASSY
        val fieldFill = modexGlassSurfaceColor(palette.mantle, palette, uiStyle, strong = false, enhancedEffects = enhanced)
            .let { if (enabled) it else it.copy(alpha = (it.alpha * 0.65f).coerceAtLeast(0.45f)) }
        OutlinedTextField(
            value = value,
            onValueChange = onValueChange,
            placeholder = if (placeholder.isNotBlank()) ({
                Text(
                    placeholder,
                    style = baseStyle,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }) else null,
            textStyle = baseStyle,
            singleLine = singleLine,
            maxLines = maxLines,
            enabled = enabled,
            isError = isError,
            shape = fieldShape,
            colors = modexOutlinedTextFieldColors(transparentContainer = glassy),
            keyboardOptions = keyboardOptions,
            keyboardActions = keyboardActions,
            modifier = Modifier
                .fillMaxWidth()
                .then(
                    if (glassy) {
                        Modifier
                            .clip(fieldShape)
                            .background(fieldFill, fieldShape)
                            .modexGlassSheen(fieldShape, palette, uiStyle, enhancedEffects = enhanced, strong = false)
                    } else {
                        Modifier
                    },
                )
                .blockSidebarSwipe()
                .semantics { contentDescription = label },
        )
        if (!supportingText.isNullOrBlank()) {
            Text(
                supportingText,
                style = MaterialTheme.typography.bodySmall,
                color = if (isError) palette.danger else palette.subtext,
                modifier = Modifier.padding(horizontal = 2.dp),
            )
        }
    }
}

@Composable
internal fun ModexPickerButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    leading: (@Composable () -> Unit)? = null,
    enabled: Boolean = true,
    keepVisualEnabled: Boolean = false,
    maxLines: Int = 1,
    containerColor: Color = LocalModexPalette.current.mantle,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val visuallyEnabled = enabled || keepVisualEnabled
    val hairline = softHairline(palette)
    val pickerFill = modexGlassSurfaceColor(containerColor, palette, uiStyle, strong = false, enhancedEffects = enhanced)
    val pickerBorder = if (uiStyle == ModexUiStyle.GLASSY) {
        if (visuallyEnabled) modexGlassBorder(palette, uiStyle, enhancedEffects = enhanced)
        else BorderStroke(0.75.dp, hairline.copy(alpha = 0.45f))
    } else {
        BorderStroke(0.5.dp, if (visuallyEnabled) hairline else hairline.copy(alpha = 0.45f))
    }
    Surface(
        onClick = onClick,
        enabled = enabled,
        color = pickerFill,
        contentColor = if (visuallyEnabled) palette.text else palette.subtext,
        shape = CircleShape,
        border = pickerBorder,
        modifier = modifier.fillMaxWidth().heightIn(min = 48.dp),
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(CircleShape, palette, uiStyle, enhancedEffects = enhanced, strong = false)
                .padding(horizontal = 16.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            leading?.invoke()
            Text(
                text,
                style = MaterialTheme.typography.bodyMedium,
                color = if (visuallyEnabled) palette.text else palette.subtext,
                maxLines = maxLines,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            ChatGlyph(
                ChatIcon.ChevronDown,
                color = if (visuallyEnabled) palette.subtext else palette.subtext.copy(alpha = 0.5f),
            )
        }
    }
}

@Composable
internal fun SheetSwitchRow(
    title: String,
    checked: Boolean,
    onCheckedChange: (Boolean) -> Unit,
    subtitle: String? = null,
    enabled: Boolean = true,
    subtitleMaxLines: Int = Int.MAX_VALUE,
    subtitleOverflow: TextOverflow = TextOverflow.Ellipsis,
    metadata: (@Composable () -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    Row(
        Modifier.fillMaxWidth()
            .heightIn(min = 52.dp)
            .clickable(enabled = enabled) { onCheckedChange(!checked) }
            .padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(
                title,
                style = MaterialTheme.typography.bodyMedium,
                color = if (enabled) palette.text else palette.subtext.copy(alpha = 0.72f),
            )
            if (!subtitle.isNullOrBlank()) {
                Text(
                    subtitle,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                    maxLines = subtitleMaxLines,
                    overflow = subtitleOverflow,
                )
            }
            metadata?.invoke()
        }
        ModexSwitch(
            checked = checked,
            onCheckedChange = onCheckedChange,
            enabled = enabled,
            modifier = Modifier.semantics { contentDescription = title },
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun ModexBottomSheet(
    title: String,
    onDismiss: () -> Unit,
    leading: (@Composable () -> Unit)? = null,
    trailing: (@Composable () -> Unit)? = {
        TextButton(onClick = onDismiss) { Text(tr("Done", "Xong"), color = LocalModexPalette.current.accent) }
    },
    dismissible: Boolean = true,
    content: @Composable ColumnScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val crossWindowBlur = rememberCrossWindowBlurEnabled()
    val sheetLiquidGlass = uiStyle == ModexUiStyle.GLASSY && enhanced && crossWindowBlur
    val topCornerRadius = 22.dp
    val sheetShape = RoundedCornerShape(topStart = topCornerRadius, topEnd = topCornerRadius)
    val fallbackSheetColor = modexFloatingGlassOverlayColor(palette.base, palette)
    val sheetContainerColor = if (sheetLiquidGlass) modexSheetLiquidGlassColor(palette) else fallbackSheetColor
    val sheetGlassBorder = if (uiStyle == ModexUiStyle.GLASSY) modexGlassBorder(palette) else null
    val sheetRimBrush = if (uiStyle == ModexUiStyle.GLASSY && enhanced) {
        Brush.verticalGradient(
            0f to Color.White.copy(alpha = if (palette.isDark) 0.34f else 0.88f),
            0.35f to Color.White.copy(alpha = if (palette.isDark) 0.14f else 0.52f),
            1f to palette.hairline.copy(alpha = 0.30f),
        )
    } else {
        sheetGlassBorder?.brush
    }
    val sheetGlowModifier = if (uiStyle == ModexUiStyle.GLASSY && enhanced) {
        val glowColor = palette.accent.copy(alpha = if (palette.isDark) 0.08f else 0.05f)
        Modifier.drawWithContent {
            val radius = maxOf(size.width, size.height) * 0.72f
            if (radius > 0f) {
                drawRect(
                    brush = Brush.radialGradient(
                        colors = listOf(glowColor, Color.Transparent),
                        center = Offset(size.width * 0.88f, 0f),
                        radius = radius,
                    ),
                )
            }
            drawContent()
        }
    } else {
        Modifier
    }
    val sheetRimModifier = if (sheetGlassBorder != null && sheetRimBrush != null) {
        Modifier.drawWithContent {
            drawContent()
            val strokePx = sheetGlassBorder.width.toPx()
            if (strokePx <= 0f || size.width <= 0f || size.height <= 0f) return@drawWithContent
            val half = strokePx / 2f
            val radius = (topCornerRadius.toPx() - half)
                .coerceAtLeast(0f)
                .coerceAtMost(minOf(size.width, size.height) / 2f)
            val left = half
            val top = half
            val right = size.width - half
            val diameter = radius * 2f
            val path = Path().apply {
                moveTo(left, size.height)
                lineTo(left, top + radius)
                arcTo(
                    rect = Rect(left, top, left + diameter, top + diameter),
                    startAngleDegrees = 180f,
                    sweepAngleDegrees = 90f,
                    forceMoveTo = false,
                )
                lineTo(right - radius, top)
                arcTo(
                    rect = Rect(right - diameter, top, right, top + diameter),
                    startAngleDegrees = 270f,
                    sweepAngleDegrees = 90f,
                    forceMoveTo = false,
                )
                lineTo(right, size.height)
            }
            drawPath(path = path, brush = sheetRimBrush, style = Stroke(width = strokePx))
        }
    } else {
        Modifier
    }
    val sheetState = rememberModalBottomSheetState(
        skipPartiallyExpanded = true,
        confirmValueChange = { dismissible || it != SheetValue.Hidden },
    )
    ModalBottomSheet(
        onDismissRequest = { if (dismissible) onDismiss() },
        sheetState = sheetState,
        properties = ModalBottomSheetProperties(shouldDismissOnBackPress = dismissible),
        containerColor = sheetContainerColor,
        scrimColor = Color.Black.copy(
            alpha = if (sheetLiquidGlass) {
                if (palette.isDark) 0.38f else 0.22f
            } else {
                if (palette.isDark) 0.58f else 0.34f
            },
        ),
        contentColor = palette.text,
        tonalElevation = 0.dp,
        shape = sheetShape,
        contentWindowInsets = { WindowInsets(0, 0, 0, 0) },
        dragHandle = null,
    ) {
        SyncDialogSystemBars(
            palette = palette,
            clearDimBehind = false,
            blurBehindRadius = if (sheetLiquidGlass) 32.dp else 0.dp,
        )
        Column(
            Modifier
                .fillMaxWidth()
                .then(sheetGlowModifier)
                .modexGlassSheen(
                    shape = sheetShape,
                    palette = palette,
                    uiStyle = uiStyle,
                    enhancedEffects = enhanced,
                    strong = true,
                )
                .then(sheetRimModifier),
        ) {
            Box(
                Modifier
                    .fillMaxWidth()
                    .then(
                        if (dismissible) {
                            Modifier.semantics {
                                dismiss {
                                    onDismiss()
                                    true
                                }
                            }
                        } else {
                            Modifier
                        },
                    ),
                contentAlignment = Alignment.Center,
            ) {
                BottomSheetDefaults.DragHandle(color = palette.overlay, width = 36.dp, height = 4.dp)
            }
            Column(
                Modifier.fillMaxWidth()
                    .navigationBarsPadding()
                    .imePadding()
                    .modexSymmetricCutoutHorizontalPadding(16.dp)
                    .padding(bottom = 20.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 44.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    leading?.invoke()
                    Text(
                        title,
                        style = MaterialTheme.typography.titleMedium,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f).semantics { heading() },
                    )
                    trailing?.invoke()
                }
                content()
            }
        }
    }
}

@Composable
internal fun SheetErrorBox(message: String, modifier: Modifier = Modifier) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val boxShape = RoundedCornerShape(14.dp)
    val borderStroke = if (uiStyle == ModexUiStyle.GLASSY) {
        modexGlassBorder(palette, uiStyle, accent = palette.danger.copy(alpha = 0.55f), enhancedEffects = enhanced)
    } else {
        BorderStroke(0.5.dp, palette.danger.copy(alpha = 0.5f))
    }
    Surface(
        color = modexGlassSurfaceColor(palette.mantle, palette, uiStyle, strong = false, enhancedEffects = enhanced),
        shape = boxShape,
        border = borderStroke,
        modifier = modifier.fillMaxWidth(),
    ) {
        Box(
            modifier = Modifier.modexGlassSheen(boxShape, palette, uiStyle, enhancedEffects = enhanced, strong = false),
            propagateMinConstraints = true,
        ) {
            Text(
                message,
                Modifier.padding(12.dp),
                style = MaterialTheme.typography.bodySmall,
                color = palette.danger,
            )
        }
    }
}

@Composable
internal fun SheetGroupCard(
    label: String? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (!label.isNullOrBlank()) {
            Text(
                label,
                style = MaterialTheme.typography.labelMedium,
                color = palette.subtext,
                modifier = Modifier.padding(horizontal = 4.dp),
            )
        }
        ModexGlassCard(
            shape = RoundedCornerShape(16.dp),
            baseColor = if (palette.isDark) palette.surface else palette.mantle,
            strong = false,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(Modifier.fillMaxWidth(), content = content)
        }
    }
}

@Composable
internal fun SheetActionRow(
    icon: ChatIcon? = null,
    leading: (@Composable () -> Unit)? = null,
    title: String,
    subtitle: String? = null,
    value: String? = null,
    valueContent: (@Composable () -> Unit)? = null,
    enabled: Boolean = true,
    selected: Boolean = false,
    showChevron: Boolean = false,
    destructive: Boolean = false,
    accentColor: Color? = null,
    statusColor: Color? = null,
    valueMaxWidth: Dp = 150.dp,
    onClick: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val titleColor = when {
        !enabled && !selected -> palette.subtext.copy(alpha = 0.6f)
        destructive -> palette.danger
        selected -> accentColor ?: palette.accent
        statusColor != null -> statusColor
        else -> palette.text
    }
    val selectedState = tr("Selected", "Đã chọn")
    Row(
        Modifier.fillMaxWidth()
            .heightIn(min = 50.dp)
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .semantics { if (selected) stateDescription = selectedState }
            .padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        when {
            leading != null -> leading()
            icon != null -> ChatGlyph(
                icon,
                color = when {
                    destructive -> palette.danger
                    selected -> accentColor ?: palette.accent
                    statusColor != null && enabled -> statusColor
                    enabled -> palette.subtext
                    else -> palette.subtext.copy(alpha = 0.5f)
                },
            )
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(
                title,
                style = MaterialTheme.typography.bodyMedium,
                fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                color = titleColor,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            if (!subtitle.isNullOrBlank()) {
                Text(
                    subtitle,
                    style = MaterialTheme.typography.bodySmall,
                    color = if (statusColor != null && enabled) statusColor else palette.subtext,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (valueContent != null) {
            valueContent()
        } else if (!value.isNullOrBlank()) {
            Text(
                value,
                style = MaterialTheme.typography.bodySmall,
                color = if (statusColor != null && enabled) statusColor else palette.subtext,
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.widthIn(max = valueMaxWidth),
            )
        }
        if (selected) ChatGlyph(ChatIcon.Check, color = accentColor ?: palette.accent)
        else if (showChevron) ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext)
    }
}

@Composable
internal fun AddToMessageSheet(
    attachEnabled: Boolean,
    workspaceFilesEnabled: Boolean,
    commandsAvailable: Boolean,
    commandsEnabled: Boolean,
    referencesAvailable: Boolean,
    referenceEnabled: Boolean,
    clipboardHasImage: Boolean = false,
    sendOriginalMedia: Boolean = false,
    onToggleSendOriginalMedia: (Boolean) -> Unit = {},
    voiceLanguage: VoiceLanguage = LocalVoiceLanguage.current,
    onVoice: (() -> Unit)? = null,
    onCycleVoiceLanguage: (() -> Unit)? = null,
    onPasteClipboard: () -> Unit = {},
    onPhotos: () -> Unit,
    onPhoneFiles: () -> Unit,
    onRemoteFiles: () -> Unit,
    onWorkspaceFile: () -> Unit,
    onSkills: () -> Unit,
    onCommands: () -> Unit,
    onSnippets: (() -> Unit)? = null,
    queueActionAvailable: Boolean = false,
    queueActionEnabled: Boolean = false,
    onQueueAfterTurn: (() -> Unit)? = null,
    onSuppressKeyboardRestore: () -> Unit = {},
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val appLang = LocalAppLanguage.current
    fun dismissForAction(action: () -> Unit) {
        onSuppressKeyboardRestore()
        onDismiss()
        action()
    }
    ModexBottomSheet(title = tr("Add to message", "Thêm vào tin nhắn"), onDismiss = onDismiss) {
        Column(
            Modifier
                .fillMaxWidth()
                .weight(1f, fill = false)
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            SheetGroupCard(label = tr("Attach", "Đính kèm")) {
                if (clipboardHasImage) {
                    SheetActionRow(
                        icon = ChatIcon.Image,
                        title = tr("Paste image", "Dán ảnh"),
                        subtitle = tr("From clipboard", "Từ bộ nhớ tạm"),
                        enabled = attachEnabled,
                        onClick = { onDismiss(); onPasteClipboard() },
                    )
                    HorizontalDivider(color = palette.hairline)
                }
                SheetActionRow(
                    icon = ChatIcon.Image,
                    title = tr("Photos & videos", "Ảnh & video"),
                    subtitle = tr("Images or videos from this phone", "Ảnh hoặc video trên điện thoại này"),
                    enabled = attachEnabled,
                    onClick = { dismissForAction(onPhotos) },
                )
                HorizontalDivider(color = palette.hairline)
                SheetActionRow(
                    icon = ChatIcon.Phone,
                    title = tr("From this phone", "Từ điện thoại này"),
                    subtitle = tr("Documents or files", "Tài liệu hoặc tệp"),
                    enabled = attachEnabled,
                    onClick = { dismissForAction(onPhoneFiles) },
                )
                HorizontalDivider(color = palette.hairline)
                SheetActionRow(
                    icon = ChatIcon.Computer,
                    title = tr("From connected computer", "Từ máy tính đang kết nối"),
                    subtitle = tr("Browse remote folders over SFTP", "Duyệt thư mục từ xa qua SFTP"),
                    enabled = attachEnabled,
                    onClick = { dismissForAction(onRemoteFiles) },
                )
                HorizontalDivider(color = palette.hairline)
                SheetSwitchRow(
                    title = tr("Send original media (HD)", "Gửi ảnh & video gốc (HD)"),
                    subtitle = tr("Off auto-compresses photos & videos before upload", "Tắt để tự nén ảnh và video trước khi tải lên"),
                    checked = sendOriginalMedia,
                    onCheckedChange = onToggleSendOriginalMedia,
                    enabled = attachEnabled,
                )
            }
            if (workspaceFilesEnabled || commandsAvailable || referencesAvailable || onSnippets != null) {
                SheetGroupCard(label = tr("Insert", "Chèn")) {
                    var added = false
                    if (workspaceFilesEnabled) {
                        SheetActionRow(
                            icon = ChatIcon.At,
                            title = tr("Workspace file", "Tệp workspace"),
                            subtitle = tr("Search and attach a project file with @", "Tìm và đính kèm tệp dự án bằng @"),
                            enabled = attachEnabled,
                            showChevron = true,
                            onClick = { dismissForAction(onWorkspaceFile) },
                        )
                        added = true
                    }
                    if (commandsAvailable || referencesAvailable) {
                        if (added) HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            icon = ChatIcon.Skill,
                            title = tr("Skills", "Kỹ năng"),
                            subtitle = if (commandsAvailable) tr("Spawns / to pick a skill", "Gõ / để chọn kỹ năng") else tr("Insert skills & plugins", "Chèn kỹ năng & plugin"),
                            enabled = if (commandsAvailable) commandsEnabled else referenceEnabled,
                            showChevron = true,
                            onClick = { dismissForAction(onSkills) },
                        )
                        added = true
                    }
                    if (commandsAvailable) {
                        if (added) HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            icon = ChatIcon.Terminal,
                            title = tr("Commands", "Lệnh"),
                            subtitle = tr("Slash commands for this session", "Lệnh gạch chéo cho phiên này"),
                            enabled = commandsEnabled,
                            showChevron = true,
                            onClick = { dismissForAction(onCommands) },
                        )
                        added = true
                    }
                    if (onSnippets != null) {
                        if (added) HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            icon = ChatIcon.File,
                            title = tr("Snippets", "Mẫu prompt"),
                            subtitle = tr("Insert a saved prompt snippet", "Chèn mẫu prompt đã lưu"),
                            showChevron = true,
                            onClick = { dismissForAction(onSnippets) },
                        )
                    }
                }
            }
            if (queueActionAvailable && onQueueAfterTurn != null) {
                SheetGroupCard(label = tr("Follow-up", "Tin nhắn nối tiếp")) {
                    SheetActionRow(
                        icon = ChatIcon.Queue,
                        title = tr("Queue after turn", "Xếp hàng sau lượt này"),
                        subtitle = tr("Send automatically once this turn finishes", "Tự gửi ngay khi lượt hiện tại hoàn tất"),
                        enabled = queueActionEnabled,
                        onClick = { onDismiss(); onQueueAfterTurn() },
                    )
                }
            }
            if (onVoice != null) {
                SheetGroupCard(label = tr("Voice", "Giọng nói")) {
                    SheetActionRow(
                        icon = ChatIcon.Mic,
                        title = tr("Voice input", "Nhập giọng nói"),
                        subtitle = tr("Speak to append to your prompt", "Nói để thêm vào lời nhắc"),
                        onClick = { dismissForAction(onVoice) },
                    )
                    if (onCycleVoiceLanguage != null) {
                        HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            title = tr("Voice language", "Ngôn ngữ giọng nói"),
                            subtitle = voiceLanguage.displayLabel(appLang),
                            onClick = onCycleVoiceLanguage,
                        )
                    }
                }
            }
        }
    }
}

@Composable
internal fun WorkspaceFilePicker(
    files: List<WorkspaceFile>,
    loading: Boolean,
    status: String,
    query: String,
    references: List<PromptReference> = emptyList(),
    onRefresh: () -> Unit,
    onDismiss: () -> Unit,
    onSelectFile: (WorkspaceFile) -> Unit,
    onSelectReference: ((PromptReference) -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val pickerDesc = tr("Workspace file picker", "Trình chọn tệp workspace")
    val filteredRefs = if (onSelectReference != null) {
        references.filter { matchesPromptReferenceQuery(it, query) }
    } else emptyList()
    val tabRefs = filteredRefs.filter { it.kind == "browser_tab" }.take(8)
    val otherRefs = filteredRefs.filter { it.kind != "browser_tab" }.take(8)
    val pickerShape = RoundedCornerShape(20.dp)
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val rowBg = if (uiStyle == ModexUiStyle.GLASSY) Color.Transparent else palette.mantle
    Surface(
        color = modexFloatingGlassOverlayColor(palette.mantle, palette, uiStyle, enhancedEffects = enhanced),
        shape = pickerShape,
        border = modexGlassBorder(palette, uiStyle, enhancedEffects = enhanced),
        modifier = Modifier.fillMaxWidth().padding(bottom = 8.dp).semantics { contentDescription = pickerDesc },
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(pickerShape, palette, uiStyle, enhancedEffects = enhanced, strong = true)
                .padding(horizontal = 12.dp, vertical = 8.dp),
        ) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(
                    tr("WORKSPACE FILES", "TỆP WORKSPACE"),
                    Modifier.weight(1f),
                    style = MaterialTheme.typography.labelSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.subtext,
                )
                IconButton(onClick = onRefresh, enabled = !loading, modifier = Modifier.size(48.dp)) {
                    ChatGlyph(ChatIcon.Refresh, tr("Refresh workspace files", "Làm mới tệp workspace"), color = palette.accent)
                }
                IconButton(onClick = onDismiss, modifier = Modifier.size(48.dp)) {
                    ChatGlyph(ChatIcon.Close, tr("Close workspace files", "Đóng danh sách tệp workspace"), color = palette.subtext)
                }
            }
            if (loading && files.isEmpty() && filteredRefs.isEmpty()) {
                val pulse = rememberSkeletonPulse("wsFilesSkeleton")
                Column(Modifier.fillMaxWidth().padding(vertical = 4.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    repeat(3) { SkeletonListRow(leadingSize = 16.dp, pulseAlpha = pulse.value) }
                }
            }
            if (status.isNotEmpty()) Text(status, Modifier.padding(vertical = 6.dp), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
            if (files.isEmpty() && filteredRefs.isEmpty() && !loading && status.isEmpty()) {
                Text(
                    if (query.isBlank()) tr("No workspace files found.", "Không tìm thấy tệp nào trong workspace.") else tr("No files matching “$query”.", "Không có tệp nào khớp “$query”."),
                    Modifier.padding(vertical = 10.dp),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }
            LazyColumn(Modifier.fillMaxWidth().weight(1f, fill = false).heightIn(max = 200.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                if (tabRefs.isNotEmpty() && onSelectReference != null) {
                    item(key = "tabs-header") {
                        Text(
                            tr("BROWSER TABS", "TAB TRÌNH DUYỆT"),
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.subtext,
                            modifier = Modifier.padding(top = 4.dp, bottom = 4.dp, start = 4.dp),
                        )
                    }
                    items(tabRefs, key = { "${it.kind}:${it.path}" }) { ref ->
                        Surface(
                            onClick = { onSelectReference(ref) },
                            color = rowBg,
                            shape = RoundedCornerShape(8.dp),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Row(
                                Modifier.padding(horizontal = 6.dp, vertical = 8.dp).heightIn(min = 48.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                BrowserBrandLogo(ref.pluginId.ifBlank { "internal" }, size = 18.dp)
                                Column(Modifier.weight(1f)) {
                                    Text(
                                        browserTabDisplayName(ref.title, ref.description, ref.name),
                                        style = MaterialTheme.typography.bodySmall,
                                        color = palette.text,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    val sub = compactBrowserTabSubtitle(ref.scope, ref.description)
                                    if (sub.isNotBlank()) Text(sub, style = MaterialTheme.typography.labelSmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        }
                    }
                }
                if (tabRefs.isNotEmpty() && files.isNotEmpty()) {
                    item(key = "files-header") {
                        Text(
                            tr("WORKSPACE FILES", "TỆP WORKSPACE"),
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.subtext,
                            modifier = Modifier.padding(top = 8.dp, bottom = 4.dp, start = 4.dp),
                        )
                    }
                }
                items(files, key = { it.path }) { file ->
                    val attachFileDesc = tr("Attach workspace file ${file.relative}", "Đính kèm tệp workspace ${file.relative}")
                    Surface(
                        onClick = { onSelectFile(file) },
                        color = rowBg,
                        shape = RoundedCornerShape(8.dp),
                        modifier = Modifier.fillMaxWidth().semantics { contentDescription = attachFileDesc },
                    ) {
                        Row(
                            Modifier.padding(horizontal = 6.dp, vertical = 8.dp).heightIn(min = 48.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            ChatGlyph(ChatIcon.File, color = palette.accent)
                            Column(Modifier.weight(1f)) {
                                Text(
                                    file.relative,
                                    fontFamily = FontFamily.Monospace,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.text,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            if (file.size > 0L) {
                                Text(formatCompactFileSize(file.size), style = MaterialTheme.typography.labelSmall, color = palette.subtext)
                            }
                        }
                    }
                }
                if (otherRefs.isNotEmpty() && onSelectReference != null) {
                    item(key = "refs-header") {
                        Text(
                            tr("SKILLS & PLUGINS", "KỸ NĂNG & PLUGIN"),
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.subtext,
                            modifier = Modifier.padding(top = 8.dp, bottom = 4.dp, start = 4.dp),
                        )
                    }
                    items(otherRefs, key = { "${it.kind}:${it.path}" }) { ref ->
                        Surface(
                            onClick = { onSelectReference(ref) },
                            color = rowBg,
                            shape = RoundedCornerShape(8.dp),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Row(
                                Modifier.padding(horizontal = 6.dp, vertical = 8.dp).heightIn(min = 48.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                val glyph = when (ref.kind) {
                                    "browser_tab" -> ChatIcon.Computer
                                    "plugin" -> ChatIcon.Plugin
                                    else -> ChatIcon.Skill
                                }
                                ChatGlyph(glyph, color = palette.subtext)
                                Column(Modifier.weight(1f)) {
                                    Text(ref.marker, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall, color = palette.accent, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    if (ref.description.isNotBlank()) Text(ref.description, style = MaterialTheme.typography.bodySmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

