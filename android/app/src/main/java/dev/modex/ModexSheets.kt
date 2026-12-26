package dev.modex

import android.os.Build
import android.widget.Toast
import androidx.activity.compose.BackHandler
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
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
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
            color = modexGlassSurfaceColor(palette.base, palette, uiStyle, strong = true, enhancedEffects = enhanced),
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
    val uiStyle = LocalModexUiStyle.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val baseFill = modexGlassInnerControlColor(palette.surface, palette)
    val buttonFill = if (pressed && enabled) pressedContainerColor(baseFill, palette) else baseFill
    val buttonBorder = if (uiStyle == ModexUiStyle.GLASSY) modexGlassBorder(palette) else null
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
                    .clip(CircleShape)
                    .background(buttonFill, CircleShape)
                    .modexGlassSheen(CircleShape, palette, strong = false)
                    .then(if (buttonBorder != null) Modifier.border(buttonBorder, CircleShape) else Modifier),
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
        Switch(
            checked = checked,
            onCheckedChange = onCheckedChange,
            enabled = enabled,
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
    val topCornerRadius = 22.dp
    val sheetShape = RoundedCornerShape(topStart = topCornerRadius, topEnd = topCornerRadius)
    val sheetContainerColor = modexGlassSurfaceColor(palette.base, palette, strong = true)
    val sheetGlassBorder = if (uiStyle == ModexUiStyle.GLASSY) modexGlassBorder(palette) else null
    val sheetRimModifier = if (sheetGlassBorder != null) {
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
            drawPath(path = path, brush = sheetGlassBorder.brush, style = Stroke(width = strokePx))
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
        contentColor = palette.text,
        tonalElevation = 0.dp,
        shape = sheetShape,
        contentWindowInsets = { WindowInsets(0, 0, 0, 0) },
        dragHandle = null,
    ) {
        SyncDialogSystemBars(palette, clearDimBehind = false)
        Column(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(
                    shape = sheetShape,
                    palette = palette,
                    uiStyle = uiStyle,
                    enhancedEffects = LocalModexEnhancedEffects.current,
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
        if (!value.isNullOrBlank()) {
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
        references.filter { ref ->
            query.isBlank() || ref.name.contains(query, true) || ref.title.contains(query, true)
        }.take(6)
    } else emptyList()
    val pickerShape = RoundedCornerShape(20.dp)
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val rowBg = if (uiStyle == ModexUiStyle.GLASSY) Color.Transparent else palette.mantle
    Surface(
        color = modexGlassSurfaceColor(palette.mantle, palette, uiStyle, strong = true, enhancedEffects = enhanced),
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
                if (filteredRefs.isNotEmpty() && onSelectReference != null) {
                    item(key = "refs-header") {
                        Text(
                            tr("SKILLS & PLUGINS", "KỸ NĂNG & PLUGIN"),
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.subtext,
                            modifier = Modifier.padding(top = 8.dp, bottom = 4.dp, start = 4.dp),
                        )
                    }
                    items(filteredRefs, key = { "${it.kind}:${it.path}" }) { ref ->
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
                                ChatGlyph(if (ref.kind == "plugin") ChatIcon.Plugin else ChatIcon.Skill, color = palette.subtext)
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

internal fun compactSessionStatusSummary(
    status: SessionStatus?,
    unavailableLabel: String,
    antigravity: Boolean = false,
    nowLang: ResolvedLanguage = ResolvedLanguage.EN,
): String {
    if (status == null) return unavailableLabel
    val parts = mutableListOf<String>()
    val remainingPct = contextRemaining(status)
    if (remainingPct != null) {
        parts += if (nowLang == ResolvedLanguage.VI) "Còn $remainingPct%" else "$remainingPct% left"
    }
    val fiveHourRemaining = when {
        status.quotaGroups.isNotEmpty() -> status.quotaGroups.firstOrNull()?.primary?.remainingPercent()
        !antigravity -> status.usageWindow(5 * 60L)?.remainingPercent()
        else -> status.primaryLimit?.remainingPercent()
    }
    if (fiveHourRemaining != null) {
        parts += "5h $fiveHourRemaining%"
    }
    return if (parts.isEmpty()) unavailableLabel else parts.joinToString(" · ")
}

internal fun compactSessionModeSummary(
    antigravity: Boolean,
    agyMode: AntigravityOption?,
    agyPendingMode: String,
    agyOptionsLoading: Boolean,
    agyOptionsError: String,
    namedModes: Boolean,
    availableModes: List<SessionModeOption>,
    codexMode: String,
    unavailableLabel: String,
    defaultLabel: String,
    planLabel: String,
): Pair<String, Boolean> = when {
    antigravity -> {
        val active = if (agyPendingMode.isNotBlank() && agyOptionsLoading && agyOptionsError.isBlank()) {
            agyPendingMode
        } else {
            agyMode?.current.orEmpty()
        }
        val label = agyMode?.values?.get(active)?.takeIf { it.isNotBlank() }
            ?: agyMode?.currentLabel?.ifBlank { null }
            ?: active.ifBlank { unavailableLabel }
        label to (active == "plan")
    }
    namedModes || availableModes.isNotEmpty() -> {
        val label = availableModes.firstOrNull { it.id == codexMode }?.label?.ifBlank { null }
            ?: codexMode.ifBlank { unavailableLabel }
        label to (codexMode == "plan")
    }
    else -> {
        val label = when (codexMode) {
            "plan" -> planLabel
            "default" -> defaultLabel
            else -> codexMode.ifBlank { unavailableLabel }
        }
        label to (codexMode == "plan")
    }
}

@Composable
internal fun SessionConfigDrawer(
    agentId: String,
    agentLabel: String,
    host: String,
    connected: Boolean,
    connecting: Boolean,
    selected: String,
    modelLabel: String,
    effortLabel: String,
    modelEnabled: Boolean,
    onOpenModel: () -> Unit,
    antigravity: Boolean,
    agyMode: AntigravityOption?,
    agyPendingMode: String = "",
    agyOptionsLoading: Boolean,
    agyOptionsError: String,
    agyOptionsUncertain: Boolean,
    agyModeRestoreRequired: Boolean,
    agyCanChange: Boolean,
    onSelectAgyMode: (String) -> Unit,
    onRefreshAgyOptions: () -> Unit,
    showCodexMode: Boolean,
    namedModes: Boolean = false,
    codexMode: String,
    codexModeEnabled: Boolean,
    codexModeUncertain: Boolean = false,
    onCodexMode: (String) -> Unit,
    showPermissions: Boolean,
    onOpenPermissions: () -> Unit,
    showGoal: Boolean,
    onOpenGoal: () -> Unit,
    showCheckpoints: Boolean = false,
    checkpointsCount: Int = 0,
    onOpenCheckpoints: () -> Unit = {},
    showGit: Boolean = false,
    gitBadge: String? = null,
    onOpenGit: () -> Unit = {},
    showPreview: Boolean = false,
    previewBadge: String? = null,
    onOpenPreview: () -> Unit = {},
    showHandoffOrchestrator: Boolean = false,
    handoffEnabled: Boolean = false,
    handoffActiveRun: OrchestratorRun? = null,
    onOpenHandoffOrchestrator: () -> Unit = {},
    showExportTranscript: Boolean = false,
    exportTranscriptFilename: () -> String = { "conversation.md" },
    onShareTranscript: (suspend () -> String)? = null,
    onSaveTranscript: (suspend () -> Pair<String, AttachmentDownloadResult>)? = null,
    showSessionStatus: Boolean,
    status: SessionStatus?,
    statusLoading: Boolean,
    statusError: String,
    onRefreshStatus: () -> Unit,
    showSubagentsRow: Boolean = false,
    subagentsBadge: String? = null,
    onOpenSubagents: () -> Unit = {},
    showAgentsOrchestrator: Boolean = false,
    agentsOrchestratorBadge: String? = null,
    onOpenAgentsOrchestrator: () -> Unit = {},
    onHome: (() -> Unit)?,
    onConnection: () -> Unit,
    onAppSettings: (() -> Unit)? = null,
    onDisconnect: () -> Unit,
    initialExpandStatus: Boolean = false,
    openNonce: Int = 0,
    backEnabled: Boolean = true,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val context = LocalContext.current
    val appLang = LocalAppLanguage.current
    val exportScope = rememberCoroutineScope()
    val hairline = softHairline(palette)
    var crashLog by remember { mutableStateOf(CrashLog.read(context)) }
    var showCrashLog by remember { mutableStateOf(false) }
    var showExportDialog by remember(selected) { mutableStateOf(false) }
    var exportBusy by remember(selected) { mutableStateOf(false) }
    val supportsDownloadExport = Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q && onSaveTranscript != null
    fun launchShareExport() {
        val action = onShareTranscript ?: return
        if (exportBusy) return
        exportBusy = true
        showExportDialog = false
        exportScope.launch {
            try {
                action()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                Toast.makeText(
                    context,
                    trNow("Could not share transcript.", "Không thể chia sẻ hội thoại."),
                    Toast.LENGTH_SHORT,
                ).show()
            } finally {
                exportBusy = false
            }
        }
    }
    fun launchDownloadExport() {
        val action = onSaveTranscript ?: return
        if (exportBusy) return
        exportBusy = true
        showExportDialog = false
        exportScope.launch {
            try {
                val (savedName, result) = action()
                val msg = when (result.status) {
                    AttachmentDownloadStatus.SAVED -> trNow("Saved to Downloads: $savedName", "Đã lưu vào Tải xuống: $savedName")
                    AttachmentDownloadStatus.ALREADY_SAVED -> trNow("Already in Downloads: $savedName", "Đã có trong Tải xuống: $savedName")
                }
                Toast.makeText(context, msg, Toast.LENGTH_SHORT).show()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                Toast.makeText(
                    context,
                    trNow("Could not save transcript to Downloads.", "Không thể lưu hội thoại vào Tải xuống."),
                    Toast.LENGTH_SHORT,
                ).show()
            } finally {
                exportBusy = false
            }
        }
    }
    var statusExpanded by remember(selected, openNonce) { mutableStateOf(initialExpandStatus) }
    val unavailableLabel = tr("Unavailable", "Không khả dụng")
    val sessionMenuDesc = tr("Session menu", "Menu phiên")
    val modeNeedsAttention = (antigravity && (agyModeRestoreRequired || agyOptionsError.isNotBlank() || agyOptionsUncertain)) ||
        (!antigravity && codexModeUncertain)
    var modeExpanded by remember(selected, openNonce) { mutableStateOf(modeNeedsAttention) }
    LaunchedEffect(modeNeedsAttention) {
        if (modeNeedsAttention) modeExpanded = true
    }
    fun number(value: Long?) = value?.let(java.text.NumberFormat.getIntegerInstance()::format) ?: unavailableLabel
    val keyboard = LocalSoftwareKeyboardController.current
    LaunchedEffect(openNonce) {
        keyboard?.hide()
        withFrameNanos { }
        keyboard?.hide()
    }
    BackHandler(enabled = backEnabled) { onDismiss() }
    val glassyDrawer = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    Box(
        Modifier
            .fillMaxSize()
            .modexAmbientGlassBackdrop()
            .semantics { contentDescription = sessionMenuDesc },
    ) {
        Surface(
            color = if (glassyDrawer) Color.Transparent else palette.base,
            contentColor = palette.text,
            tonalElevation = 0.dp,
            modifier = Modifier.fillMaxSize(),
        ) {
            val density = LocalDensity.current
            var topBarHeightPx by remember { mutableIntStateOf(0) }
            val topClearance = if (topBarHeightPx > 0) with(density) { topBarHeightPx.toDp() } else 56.dp
            Box(Modifier.fillMaxSize()) {
                Column(
                    Modifier.fillMaxSize()
                        .windowInsetsPadding(WindowInsets.systemBars.union(WindowInsets.displayCutout).only(WindowInsetsSides.Bottom))
                        .modexSymmetricCutoutHorizontalPadding()
                        .modexChromeEdgeFade(
                            topClearance = topClearance,
                            bottomClearance = 0.dp,
                        )
                        .verticalScroll(rememberScrollState())
                        .padding(start = 14.dp, end = 14.dp, top = topClearance + 12.dp, bottom = 12.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                if (selected.isNotBlank()) {
                    SheetGroupCard {
                        SheetActionRow(
                            icon = ChatIcon.ModelChoice,
                            title = tr("Model", "Mô hình"),
                            value = modelLabel.ifBlank { tr("Default", "Mặc định") },
                            enabled = modelEnabled,
                            showChevron = true,
                            onClick = onOpenModel,
                        )
                        if (effortLabel.isNotBlank()) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            SheetActionRow(
                                icon = ChatIcon.Activity,
                                title = tr("Effort", "Mức suy luận"),
                                value = effortLabel,
                                enabled = modelEnabled,
                                showChevron = true,
                                onClick = onOpenModel,
                            )
                        }
                        if (showPermissions) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            SheetActionRow(
                                icon = ChatIcon.Settings,
                                title = tr("Session settings", "Quyền phiên"),
                                value = status?.permissionProfile?.ifBlank { null }?.let(::permissionProfileLabel),
                                enabled = selected.isNotBlank(),
                                showChevron = true,
                                onClick = { onDismiss(); onOpenPermissions() },
                            )
                        }
                        if (showGoal) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            SheetActionRow(
                                icon = ChatIcon.Activity,
                                title = tr("Goal", "Mục tiêu"),
                                enabled = selected.isNotBlank(),
                                showChevron = true,
                                onClick = { onDismiss(); onOpenGoal() },
                            )
                        }
                        if (showCheckpoints) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            SheetActionRow(
                                icon = ChatIcon.Restore,
                                title = tr("Checkpoints", "Điểm khôi phục"),
                                value = if (checkpointsCount > 0) tr("$checkpointsCount saved", "Đã lưu $checkpointsCount") else null,
                                enabled = selected.isNotBlank(),
                                showChevron = true,
                                onClick = { onDismiss(); onOpenCheckpoints() },
                            )
                        }
                        if (showGit) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            SheetActionRow(
                                icon = ChatIcon.Fork,
                                title = tr("Git", "Git"),
                                subtitle = tr("Status, diff, branches, commit & push", "Trạng thái, diff, nhánh, commit & push"),
                                value = gitBadge,
                                enabled = selected.isNotBlank(),
                                showChevron = true,
                                onClick = { onDismiss(); onOpenGit() },
                            )
                        }
                        if (showPreview) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            SheetActionRow(
                                icon = ChatIcon.Preview,
                                title = tr("Preview", "Bản xem trước"),
                                subtitle = tr("Live localhost preview & annotate", "Xem trước localhost trực tiếp & khoanh sửa"),
                                value = previewBadge,
                                enabled = selected.isNotBlank(),
                                showChevron = true,
                                onClick = { onDismiss(); onOpenPreview() },
                            )
                        }
                        if (showExportTranscript && selected.isNotBlank() && onShareTranscript != null) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            SheetActionRow(
                                icon = ChatIcon.File,
                                title = tr("Export Markdown", "Xuất Markdown"),
                                subtitle = if (supportsDownloadExport) {
                                    tr("Share or save conversation as .md", "Chia sẻ hoặc lưu hội thoại dạng .md")
                                } else {
                                    tr("Share conversation as .md", "Chia sẻ hội thoại dạng .md")
                                },
                                enabled = !exportBusy,
                                showChevron = true,
                                onClick = {
                                    if (supportsDownloadExport) showExportDialog = true else launchShareExport()
                                },
                            )
                        }
                        if (showHandoffOrchestrator) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            val activeRun = handoffActiveRun
                            SheetActionRow(
                                icon = ChatIcon.Plugin,
                                title = if (activeRun != null) tr("Orchestrator run", "Phiên Điều phối")
                                else tr("Hand off to Orchestrator", "Chuyển sang Điều phối"),
                                subtitle = when {
                                    activeRun != null -> "${orchestratorRunStatusLabel(activeRun.status)} · ${activeRun.title.ifBlank { activeRun.goal }}"
                                    !handoffEnabled -> tr(
                                        "Finish the active turn and pending approvals first",
                                        "Hãy chờ lượt hiện tại và phần duyệt hoàn tất trước",
                                    )
                                    else -> tr(
                                        "Continue this chat with multi-agent implementation & review",
                                        "Chuyển tiếp đoạn chat này qua lập trình & review đa agent",
                                    )
                                },
                                enabled = activeRun != null || handoffEnabled,
                                showChevron = true,
                                onClick = { onDismiss(); onOpenHandoffOrchestrator() },
                            )
                        }
                    }
                }

                val showAntigravityMode = antigravity && selected.isNotBlank() &&
                    (agyMode != null || agyOptionsError.isNotBlank() || agyModeRestoreRequired || agyOptionsUncertain)
                val showCodexOrNamedMode = !antigravity && showCodexMode && selected.isNotBlank()
                if (showAntigravityMode || showCodexOrNamedMode) {
                    val modes = status?.availableModes.orEmpty()
                    val isNamedModeSection = !antigravity && (namedModes || modes.isNotEmpty() || agentId == OPENCODE_AGENT)
                    val modeSectionTitle = if (isNamedModeSection) {
                        tr("Primary agent", "Agent chính")
                    } else {
                        tr("Mode", "Chế độ")
                    }
                    val (modeSummaryLabel, modeIsPlan) = compactSessionModeSummary(
                        antigravity = antigravity,
                        agyMode = agyMode,
                        agyPendingMode = agyPendingMode,
                        agyOptionsLoading = agyOptionsLoading,
                        agyOptionsError = agyOptionsError,
                        namedModes = isNamedModeSection,
                        availableModes = modes,
                        codexMode = codexMode,
                        unavailableLabel = unavailableLabel,
                        defaultLabel = tr("Default", "Mặc định"),
                        planLabel = tr("Plan", "Lập kế hoạch"),
                    )
                    SheetGroupCard {
                        val modeStateDesc = if (modeExpanded) tr("Expanded", "Đang mở rộng") else tr("Collapsed", "Đang thu gọn")
                        Row(
                            Modifier.fillMaxWidth()
                                .heightIn(min = 48.dp)
                                .clickable(role = Role.Button) { modeExpanded = !modeExpanded }
                                .semantics { stateDescription = modeStateDesc }
                                .padding(horizontal = 14.dp, vertical = 10.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            ChatGlyph(ChatIcon.Settings, color = palette.subtext, glyphSize = 18.dp)
                            Text(
                                modeSectionTitle,
                                style = MaterialTheme.typography.bodyMedium,
                                color = palette.text,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                            Text(
                                modeSummaryLabel,
                                style = MaterialTheme.typography.labelMedium,
                                color = when {
                                    modeNeedsAttention -> palette.danger
                                    modeSummaryLabel == unavailableLabel -> palette.subtext
                                    modeIsPlan -> palette.planAccent
                                    else -> palette.accent
                                },
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.widthIn(max = 160.dp),
                            )
                            ChatGlyph(
                                if (modeExpanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight,
                                color = palette.subtext,
                                glyphSize = 16.dp,
                            )
                        }
                        if (modeExpanded) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            if (showAntigravityMode) {
                                if (agyOptionsError.isNotBlank()) {
                                    Text(agyOptionsError, Modifier.padding(14.dp), style = MaterialTheme.typography.bodySmall, color = palette.danger)
                                }
                                if (agyModeRestoreRequired) {
                                    Text(
                                        tr("Choose an execution mode to resume sending.", "Chọn chế độ thực thi để tiếp tục gửi."),
                                        Modifier.padding(horizontal = 14.dp, vertical = 8.dp),
                                        style = MaterialTheme.typography.bodySmall,
                                        color = palette.subtext,
                                    )
                                }
                                agyMode?.values?.entries?.forEachIndexed { idx, (value, label) ->
                                    if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                    val isSelected = if (agyPendingMode.isNotBlank() && agyOptionsLoading && agyOptionsError.isBlank()) {
                                        value == agyPendingMode
                                    } else {
                                        value == agyMode.current
                                    }
                                    val canTap = agyCanChange && !agyOptionsLoading && !agyOptionsUncertain && (value != agyMode.current || agyModeRestoreRequired)
                                    SheetActionRow(
                                        title = label,
                                        subtitle = agyMode.descriptions[value],
                                        enabled = if (agyOptionsLoading && agyOptionsError.isBlank()) true else (canTap || isSelected),
                                        selected = isSelected,
                                        accentColor = if (value == "plan") palette.planAccent else palette.accent,
                                        onClick = { if (canTap) onSelectAgyMode(value) },
                                    )
                                }
                                if (agyOptionsError.isNotBlank() || (!agyOptionsLoading && (agyMode == null || agyOptionsUncertain))) {
                                    HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                    SheetActionRow(
                                        icon = ChatIcon.Refresh,
                                        title = tr("Refresh modes", "Làm mới chế độ"),
                                        enabled = connected && !agyOptionsLoading,
                                        onClick = onRefreshAgyOptions,
                                    )
                                }
                            } else {
                                val effectiveModeEnabled = codexModeEnabled && !codexModeUncertain
                                if (isNamedModeSection) {
                                    if (modes.isEmpty()) {
                                        Text(
                                            tr("No primary agents reported yet. Refresh status below.", "Chưa có agent chính nào được báo cáo. Hãy làm mới trạng thái bên dưới."),
                                            Modifier.padding(14.dp),
                                            style = MaterialTheme.typography.bodySmall,
                                            color = palette.subtext,
                                        )
                                    } else {
                                        modes.forEachIndexed { idx, option ->
                                            if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                            val isSelected = codexMode == option.id
                                            SheetActionRow(
                                                title = option.label,
                                                subtitle = option.subtitleText(),
                                                enabled = effectiveModeEnabled && !isSelected,
                                                selected = isSelected,
                                                accentColor = if (option.id == "plan") palette.planAccent else palette.accent,
                                                onClick = { onCodexMode(option.id) },
                                            )
                                        }
                                    }
                                    if (codexModeUncertain) {
                                        HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                        SheetActionRow(
                                            icon = ChatIcon.Refresh,
                                            title = tr("Refresh primary agent", "Làm mới agent chính"),
                                            enabled = connected && !statusLoading,
                                            onClick = onRefreshStatus,
                                        )
                                    }
                                } else {
                                    listOf("default" to tr("Default", "Mặc định"), "plan" to tr("Plan", "Lập kế hoạch")).forEachIndexed { idx, (modeId, label) ->
                                        if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                        val isSelected = codexMode == modeId
                                        SheetActionRow(
                                            title = label,
                                            enabled = effectiveModeEnabled && !isSelected,
                                            selected = isSelected,
                                            accentColor = if (modeId == "plan") palette.planAccent else palette.accent,
                                            onClick = { onCodexMode(modeId) },
                                        )
                                    }
                                    if (codexModeUncertain) {
                                        HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                        SheetActionRow(
                                            icon = ChatIcon.Refresh,
                                            title = tr("Refresh mode", "Làm mới chế độ"),
                                            enabled = connected && !statusLoading,
                                            onClick = onRefreshStatus,
                                        )
                                    }
                                }
                            }
                        }
                    }
                }

                if (showSessionStatus && selected.isNotBlank()) {
                    val compactSummary = compactSessionStatusSummary(
                        status = status,
                        unavailableLabel = unavailableLabel,
                        antigravity = antigravity,
                        nowLang = appLang,
                    )
                    val hasSummaryMetric = compactSummary != unavailableLabel
                    SheetGroupCard {
                        val statusStateDesc = if (statusExpanded) tr("Expanded", "Đang mở rộng") else tr("Collapsed", "Đang thu gọn")
                        Row(
                            Modifier.fillMaxWidth()
                                .heightIn(min = 48.dp)
                                .clickable(role = Role.Button) { statusExpanded = !statusExpanded }
                                .semantics { stateDescription = statusStateDesc }
                                .padding(horizontal = 14.dp, vertical = 10.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            ChatGlyph(ChatIcon.Activity, color = palette.subtext, glyphSize = 18.dp)
                            Text(
                                tr("Context & Quota", "Ngữ cảnh & Hạn mức"),
                                style = MaterialTheme.typography.bodyMedium,
                                color = palette.text,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                            Text(
                                compactSummary,
                                style = MaterialTheme.typography.labelMedium,
                                color = if (hasSummaryMetric) palette.accent else palette.subtext,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.widthIn(max = 160.dp),
                            )
                            ChatGlyph(
                                if (statusExpanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight,
                                color = palette.subtext,
                                glyphSize = 16.dp,
                            )
                        }
                        if (statusExpanded) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                                if (statusError.isNotBlank()) {
                                    Text(statusError, style = MaterialTheme.typography.bodySmall, color = palette.danger)
                                }
                                if (statusLoading && status == null) {
                                    SkeletonLine(0.55f, height = 12.dp)
                                    SkeletonBox(Modifier.fillMaxWidth(), height = 6.dp, shape = CircleShape)
                                    SkeletonLine(0.42f, height = 12.dp)
                                }
                                val used = status?.contextTokens
                                val window = status?.contextWindow
                                val remainingPct = status?.let(::contextRemaining)
                                val usedPct = if (used != null && window != null && window > 0) ((used * 100L) / window).toInt().coerceIn(0, 100) else null
                                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                                        Text(tr("Context window", "Cửa sổ ngữ cảnh"), style = MaterialTheme.typography.labelLarge)
                                        Text(
                                            remainingPct?.let { tr("$it% left", "Còn $it%") } ?: unavailableLabel,
                                            style = MaterialTheme.typography.labelLarge,
                                            color = if (remainingPct != null) palette.accent else palette.subtext,
                                        )
                                    }
                                    if (usedPct != null) {
                                        LinearProgressIndicator(
                                            progress = { usedPct / 100f },
                                            modifier = Modifier.fillMaxWidth(),
                                            color = palette.accent,
                                            trackColor = palette.base,
                                            gapSize = 0.dp,
                                            drawStopIndicator = {},
                                        )
                                        Text(
                                            tr("${number(used)} used / ${number(window)} tokens", "Đã dùng ${number(used)} / ${number(window)} token"),
                                            style = MaterialTheme.typography.bodySmall,
                                            color = palette.subtext,
                                        )
                                    }
                                }
                                if (status != null) {
                                    if (status.quotaGroups.isNotEmpty()) {
                                        status.quotaGroups.forEach { group ->
                                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                            Text(group.name, style = MaterialTheme.typography.labelMedium, color = palette.subtext)
                                            SheetQuotaBar(tr("5h limit", "Hạn mức 5 giờ"), group.primary)
                                            SheetQuotaBar(tr("Weekly limit", "Hạn mức tuần"), group.secondary)
                                        }
                                    } else if (!antigravity || status.primaryLimit != null || status.secondaryLimit != null) {
                                        val fiveHour = status.usageWindow(5 * 60L)
                                        val weekly = status.usageWindow(7 * 24 * 60L)
                                        if (fiveHour != null || weekly != null) {
                                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                            SheetQuotaBar(tr("5h limit", "Hạn mức 5 giờ"), fiveHour)
                                            SheetQuotaBar(tr("Weekly limit", "Hạn mức tuần"), weekly)
                                        }
                                    }
                                    if (status.planType.isNotBlank()) {
                                        HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                                            Text(tr("Plan", "Gói"), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                                            Text(status.planType, style = MaterialTheme.typography.bodySmall, color = palette.text)
                                        }
                                    }
                                    status.creditsRemaining?.let { credits ->
                                        HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                                            Text(tr("AI credits", "Tín dụng AI"), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                                            Text(tr("${number(credits.toLong())} left", "Còn ${number(credits.toLong())}"), style = MaterialTheme.typography.bodySmall, color = palette.text)
                                        }
                                    }
                                    if (status.workspace.isNotBlank()) {
                                        HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                        Text("Workspace: ${status.workspace}", style = MaterialTheme.typography.labelSmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                            }
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            SheetActionRow(
                                icon = ChatIcon.Refresh,
                                title = tr("Refresh status", "Làm mới trạng thái"),
                                enabled = connected && !statusLoading,
                                onClick = onRefreshStatus,
                            )
                        }
                    }
                }

                if (showSubagentsRow) {
                    SheetGroupCard {
                        SheetActionRow(
                            icon = ChatIcon.Activity,
                            title = tr("Subagents", "Tác nhân phụ"),
                            value = subagentsBadge,
                            showChevron = true,
                            onClick = { onDismiss(); onOpenSubagents() },
                        )
                    }
                }

                SheetGroupCard(label = host.ifBlank { tr("Host", "Máy chủ") }) {
                    if (onHome != null) {
                        SheetActionRow(
                            icon = ChatIcon.Computer,
                            title = tr("All hosts", "Tất cả máy chủ"),
                            showChevron = true,
                            onClick = { onDismiss(); onHome() },
                        )
                        HorizontalDivider(thickness = 0.5.dp, color = hairline)
                    }
                    if (showAgentsOrchestrator) {
                        SheetActionRow(
                            icon = ChatIcon.Account,
                            title = tr("Agents & Orchestrator", "Agent & Điều phối"),
                            subtitle = tr("Auth status, accounts & roles", "Trạng thái xác thực, tài khoản & vai trò"),
                            value = agentsOrchestratorBadge,
                            showChevron = true,
                            onClick = { onDismiss(); onOpenAgentsOrchestrator() },
                        )
                        HorizontalDivider(thickness = 0.5.dp, color = hairline)
                    }
                    SheetActionRow(
                        icon = ChatIcon.Settings,
                        title = tr("Connection settings", "Cài đặt kết nối"),
                        showChevron = true,
                        onClick = { onDismiss(); onConnection() },
                    )
                    if (onAppSettings != null) {
                        HorizontalDivider(thickness = 0.5.dp, color = hairline)
                        SheetActionRow(
                            icon = ChatIcon.Settings,
                            title = tr("App settings", "Cài đặt ứng dụng"),
                            showChevron = true,
                            onClick = { onDismiss(); onAppSettings() },
                        )
                    }
                    if (crashLog != null) {
                        HorizontalDivider(thickness = 0.5.dp, color = hairline)
                        SheetActionRow(
                            icon = ChatIcon.Error,
                            title = tr("Last crash log", "Nhật ký lỗi gần nhất"),
                            showChevron = true,
                            onClick = { showCrashLog = true },
                        )
                    }
                    if (connected || connecting) {
                        HorizontalDivider(thickness = 0.5.dp, color = hairline)
                        SheetActionRow(
                            icon = ChatIcon.Disconnect,
                            title = tr("Disconnect", "Ngắt kết nối"),
                            destructive = true,
                            onClick = { onDismiss(); onDisconnect() },
                        )
                    }
                }
                }
                ModexGlassTopBar(
                    modifier = Modifier
                        .align(Alignment.TopCenter)
                        .onSizeChanged { topBarHeightPx = it.height },
                    applyStatusBarPadding = true,
                    applyHorizontalCutoutPadding = true,
                ) {
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 52.dp).padding(start = 16.dp, end = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        AgentLogo(agentId, size = 20.dp)
                        Text(
                            agentLabel,
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f).semantics { heading() },
                        )
                        TextButton(onClick = onDismiss) {
                            Text(tr("Done", "Xong"), color = palette.accent)
                        }
                    }
                }
            }
        }
    }
    if (showExportDialog && supportsDownloadExport) {
        val previewName = remember(showExportDialog, selected) { exportTranscriptFilename() }
        ModexAlertDialog(
            onDismissRequest = { if (!exportBusy) showExportDialog = false },
            title = { Text(tr("Export Markdown", "Xuất Markdown")) },
            text = {
                Text(
                    previewName,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            },
            confirmButton = {
                Button(
                    enabled = !exportBusy,
                    modifier = Modifier.heightIn(min = 48.dp),
                    onClick = { launchShareExport() },
                ) {
                    Text(tr("Share", "Chia sẻ"))
                }
            },
            dismissButton = {
                OutlinedButton(
                    enabled = !exportBusy,
                    modifier = Modifier.heightIn(min = 48.dp),
                    onClick = { launchDownloadExport() },
                ) {
                    Text(tr("Save to Downloads", "Lưu vào Tải xuống"))
                }
            },
        )
    }
    val savedCrashLog = crashLog
    if (showCrashLog && savedCrashLog != null) {
        CrashLogDialog(
            log = savedCrashLog,
            onCopy = { copyCrashLog(context, savedCrashLog) },
            onClear = {
                CrashLog.clear(context)
                crashLog = null
                showCrashLog = false
            },
            onDismiss = { showCrashLog = false },
        )
    }
}

@Composable
private fun SheetQuotaBar(label: String, window: RateLimitWindow?) {
    val palette = LocalModexPalette.current
    val remaining = window?.remainingPercent()
    val reset = window?.resetsAt?.takeIf { it in 1..Long.MAX_VALUE / 1000 }?.let {
        java.text.DateFormat.getDateTimeInstance(java.text.DateFormat.SHORT, java.text.DateFormat.SHORT)
            .format(java.util.Date(it * 1000))
    }
    Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            Text(label, style = MaterialTheme.typography.bodySmall, color = palette.text)
            Text(
                remaining?.let { tr("$it% left", "Còn $it%") } ?: tr("Unavailable", "Không khả dụng"),
                style = MaterialTheme.typography.bodySmall,
                color = if (remaining != null) palette.accent else palette.subtext,
            )
        }
        if (remaining != null) {
            LinearProgressIndicator(
                progress = { remaining / 100f },
                modifier = Modifier.fillMaxWidth(),
                color = if (remaining <= 15) palette.danger else palette.accent,
                trackColor = palette.base,
                gapSize = 0.dp,
                drawStopIndicator = {},
            )
        }
        if (reset != null) {
            Text(tr("Resets $reset", "Đặt lại lúc $reset"), style = MaterialTheme.typography.labelSmall, color = palette.subtext)
        }
    }
}
