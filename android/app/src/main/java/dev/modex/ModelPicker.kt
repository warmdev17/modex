package dev.modex

import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import kotlin.math.roundToInt

internal fun reasoningColor(
    effort: String,
    palette: ModexPalette = CatppuccinMochaPalette,
    syntax: SyntaxPalette = CatppuccinMochaSyntax,
): Color = when (effort) {
    "none", "minimal", "low" -> palette.success
    "medium" -> palette.accent
    "high" -> palette.warning
    "xhigh" -> palette.caution
    "max" -> syntax.keyword
    "ultra" -> palette.danger
    "" -> palette.subtext
    else -> syntax.keyword
}

internal fun effortDisplayLabel(
    id: String,
    customLabel: String = "",
    lang: ResolvedLanguage = ModexI18n.current(),
): String {
    val cleanCustom = customLabel.trim()
    val normalized = id.trim().lowercase()
    if (cleanCustom.isNotEmpty() && cleanCustom != normalized) return cleanCustom
    return when (normalized) {
        "none" -> trNow("None", "Không", lang)
        "minimal" -> trNow("Minimal", "Tối thiểu", lang)
        "low" -> trNow("Low", "Thấp", lang)
        "medium" -> trNow("Medium", "Trung bình", lang)
        "high" -> trNow("High", "Cao", lang)
        "xhigh" -> trNow("Extra high", "Rất cao", lang)
        "max" -> trNow("Max", "Tối đa", lang)
        "ultra" -> trNow("Ultra", "Cực đại", lang)
        "" -> ""
        else -> id.trim().replaceFirstChar { it.uppercaseChar() }
    }
}

internal fun defaultEffortDescription(
    id: String,
    lang: ResolvedLanguage = ModexI18n.current(),
): String = when (id.trim().lowercase()) {
    "none" -> trNow("Fastest responses with minimal extra reasoning", "Phản hồi nhanh nhất với rất ít suy luận thêm", lang)
    "minimal" -> trNow("Minimal reasoning for quick, straightforward tasks", "Suy luận tối thiểu cho tác vụ nhanh, đơn giản", lang)
    "low" -> trNow("Fast responses with lighter reasoning", "Phản hồi nhanh với mức suy luận nhẹ", lang)
    "medium" -> trNow("Balanced speed and reasoning depth for everyday tasks", "Cân bằng tốc độ và độ sâu suy luận cho công việc hằng ngày", lang)
    "high" -> trNow("Greater reasoning depth for complex problems", "Suy luận sâu hơn cho bài toán phức tạp", lang)
    "xhigh" -> trNow("Extra high reasoning depth for demanding tasks", "Suy luận rất sâu cho tác vụ đòi hỏi cao", lang)
    "max", "ultra" -> trNow("Maximum reasoning depth for the hardest problems", "Độ sâu suy luận tối đa cho bài toán khó nhất", lang)
    else -> ""
}

@Composable
internal fun ModelSettingsDialog(
    onClose: () -> Unit,
    actions: @Composable () -> Unit,
    dismiss: (@Composable () -> Unit)? = null,
    loading: Boolean = false,
    content: @Composable ColumnScope.() -> Unit,
) {
    var showSpinner by remember { mutableStateOf(false) }
    LaunchedEffect(loading) {
        if (loading) {
            delay(250L)
            showSpinner = true
        } else {
            showSpinner = false
        }
    }
    ModexAlertDialog(
        onDismissRequest = onClose,
        title = {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(tr("Model settings", "Cài đặt mô hình"), modifier = Modifier.weight(1f, fill = false))
                if (showSpinner) {
                    val syncingDesc = tr("Syncing session settings", "Đang đồng bộ cài đặt phiên")
                    CircularProgressIndicator(
                        modifier = Modifier.size(16.dp).semantics { contentDescription = syncingDesc },
                        strokeWidth = 2.dp,
                        color = LocalModexPalette.current.accent,
                    )
                }
            }
        },
        text = { Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(10.dp), content = content) },
        confirmButton = actions,
        dismissButton = dismiss,
    )
}

@Composable
internal fun ModelPicker(
    models: List<ModelOption>, status: String, value: String,
    enabled: Boolean = true, allowCustom: Boolean = true, keepVisualEnabled: Boolean = false,
    loading: Boolean = false,
    onChange: (String) -> Unit,
) {
    val palette = LocalModexPalette.current
    var expanded by remember { mutableStateOf(false) }
    var custom by remember { mutableStateOf(value.isNotEmpty() && models.none { it.model == value }) }
    val selected = models.firstOrNull { it.model == value }
    val showLoadingPlaceholder = loading && models.isEmpty()
    val loadingModelsLabel = tr("Loading models…", "Đang tải mô hình…")
    LaunchedEffect(enabled, showLoadingPlaceholder) {
        if (!enabled || showLoadingPlaceholder) expanded = false
    }
    LaunchedEffect(models, loading) {
        if (loading || (value.isNotEmpty() && models.any { it.model == value })) custom = false
    }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (showLoadingPlaceholder) {
            val pulse = rememberSkeletonPulse("modelPickerSkeleton")
            Surface(
                color = modexGlassSurfaceColor(palette.mantle, palette),
                shape = CircleShape,
                border = modexGlassBorder(palette),
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(min = 48.dp)
                    .semantics { contentDescription = loadingModelsLabel },
            ) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .modexGlassSheen(CircleShape, palette)
                        .padding(horizontal = 16.dp, vertical = 12.dp)
                        .graphicsLayer { alpha = pulse.value },
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    SkeletonBox(Modifier.size(18.dp), height = 18.dp, shape = CircleShape)
                    Box(Modifier.weight(1f)) {
                        SkeletonLine(0.58f, height = 13.dp)
                    }
                    SkeletonBox(Modifier.size(14.dp), height = 14.dp, shape = CircleShape)
                }
            }
        } else {
            Box {
                ModexPickerButton(
                    text = when {
                        selected != null -> selected.name
                        value.isNotBlank() -> value
                        else -> tr("Choose model", "Chọn mô hình")
                    },
                    leading = { ModelLogo(modelBrand(value, selected?.name.orEmpty())) },
                    enabled = enabled && (models.isNotEmpty() || allowCustom),
                    keepVisualEnabled = keepVisualEnabled,
                    maxLines = 2,
                    onClick = { expanded = true },
                )
                ModexFloatingMenu(expanded && enabled, { expanded = false }, modifier = Modifier.widthIn(min = 240.dp, max = 320.dp).heightIn(max = 280.dp)) {
                    models.forEach { model ->
                        val isSelected = model.model == value
                        ModexPopoverActionRow(
                            title = model.name,
                            subtitle = if (allowCustom && !model.name.equals(model.model, ignoreCase = true)) model.model else null,
                            leading = { ModelLogo(modelBrand(model.model, model.name)) },
                            selected = isSelected,
                            trailing = if (isSelected) ({ ChatGlyph(ChatIcon.Check, color = palette.accent, glyphSize = 16.dp) }) else null,
                            onClick = { custom = false; expanded = false; onChange(model.model) },
                        )
                    }
                    if (allowCustom) {
                        if (models.isNotEmpty()) ModexPopoverDivider()
                        ModexPopoverActionRow(
                            icon = ChatIcon.Edit,
                            title = tr("Custom model ID…", "Mã mô hình tùy chỉnh…"),
                            onClick = { custom = true; expanded = false },
                        )
                    }
                }
            }
        }
        if (status.isNotEmpty() && !(showLoadingPlaceholder && (status == "Loading models…" || status == loadingModelsLabel))) {
            Text(status, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
        }
        if (allowCustom && custom && !showLoadingPlaceholder) OutlinedTextField(
            value,
            onChange,
            enabled = enabled,
            singleLine = true,
            label = { Text(tr("Model ID", "Mã mô hình")) },
            isError = !validModelId(value),
            shape = RoundedCornerShape(10.dp),
            colors = modexOutlinedTextFieldColors(),
            modifier = Modifier.fillMaxWidth(),
        )
    }
}

@Composable
internal fun ReasoningControl(
    model: ModelOption?,
    value: String,
    loading: Boolean = false,
    onChange: (String) -> Unit,
) {
    val lang = LocalAppLanguage.current
    val palette = LocalModexPalette.current
    if (loading && model == null) {
        val pulse = rememberSkeletonPulse("effortSkeleton")
        Column(
            Modifier.fillMaxWidth().heightIn(min = 96.dp).padding(vertical = 6.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                SkeletonBox(Modifier.width(72.dp).graphicsLayer { alpha = pulse.value }, height = 14.dp, shape = CircleShape)
                SkeletonBox(Modifier.width(56.dp).graphicsLayer { alpha = pulse.value }, height = 14.dp, shape = CircleShape)
            }
            SkeletonBox(Modifier.fillMaxWidth().graphicsLayer { alpha = pulse.value }, height = 32.dp, shape = CircleShape)
            SkeletonBox(Modifier.fillMaxWidth(0.72f).graphicsLayer { alpha = pulse.value }, height = 11.dp, shape = CircleShape)
        }
        return
    }
    val choices = remember(model?.efforts, lang) {
        model?.efforts.orEmpty().map { (id, desc) -> id to desc.ifBlank { defaultEffortDescription(id, lang) } }
    }
    val effortTitle = tr("Effort", "Mức suy luận")
    ModelLevelControl(effortTitle, effortTitle, choices, value,
        defaultValue = model?.defaultEffort.orEmpty(), onChange = onChange)
}

@Composable
internal fun ModelLevelControl(
    title: String, accessibilityLabel: String, choices: List<Pair<String, String>>, value: String,
    defaultValue: String = "", labels: Map<String, String> = emptyMap(), enabled: Boolean = true,
    commitOnRelease: Boolean = false, holdPending: Boolean = false, onChange: (String) -> Unit,
) {
    val lang = LocalAppLanguage.current
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val acknowledged = choices.indexOfFirst { it.first == value }
    val currentLabel = effortDisplayLabel(value, labels[value].orEmpty(), lang)
    if (choices.isEmpty()) {
        Text("$title · ${currentLabel.ifBlank { tr("Unavailable for this model", "Không khả dụng cho mô hình này") }}",
            style = MaterialTheme.typography.bodySmall, color = palette.subtext)
        return
    }
    if (commitOnRelease && acknowledged < 0) {
        // A slider thumb would imply the host acknowledged one of these choices.
        var expanded by remember(value, enabled) { mutableStateOf(false) }
        Box {
            ModexPickerButton(
                text = "$title · ${currentLabel.ifBlank { tr("Choose a level", "Chọn mức") }}",
                enabled = enabled,
                onClick = { expanded = true },
            )
            ModexFloatingMenu(expanded && enabled, { expanded = false }, modifier = Modifier.heightIn(max = 280.dp)) {
                choices.forEach { (id, _) ->
                    ModexPopoverActionRow(
                        title = effortDisplayLabel(id, labels[id].orEmpty(), lang),
                        selected = id == value,
                        trailing = if (id == value) ({ ChatGlyph(ChatIcon.Check, color = palette.accent, glyphSize = 16.dp) }) else null,
                        onClick = { expanded = false; onChange(id) },
                    )
                }
            }
        }
        return
    }
    val index = acknowledged.takeIf { it >= 0 } ?: choices.indexOfFirst { it.first == defaultValue }.coerceAtLeast(0)
    var dragIndex by remember(choices, value, enabled) { mutableStateOf<Int?>(null) }
    var pendingIndex by remember(choices, value) { mutableStateOf<Int?>(null) }
    LaunchedEffect(holdPending) {
        if (!holdPending) pendingIndex = null
    }
    val displayIndex = dragIndex ?: (pendingIndex?.takeIf { holdPending } ?: index)
    val displayValue = choices[displayIndex].first
    val visuallyEnabled = enabled || holdPending
    val color = if (visuallyEnabled) reasoningColor(displayValue, palette, syntax) else palette.subtext
    val sliderColors = if (holdPending && !enabled) {
        val activeDefaults = SliderDefaults.colors(thumbColor = color, activeTrackColor = color)
        SliderDefaults.colors(
            thumbColor = color,
            activeTrackColor = color,
            disabledThumbColor = color,
            disabledActiveTrackColor = color,
            disabledInactiveTrackColor = activeDefaults.inactiveTrackColor,
            disabledActiveTickColor = activeDefaults.activeTickColor,
            disabledInactiveTickColor = activeDefaults.inactiveTickColor,
        )
    } else {
        SliderDefaults.colors(thumbColor = color, activeTrackColor = color)
    }
    Column {
        Text("$title · ${effortDisplayLabel(displayValue, labels[displayValue].orEmpty(), lang)}", color = color, style = MaterialTheme.typography.labelLarge)
        if (choices.size > 1) Slider(value = displayIndex.toFloat(), enabled = enabled, onValueChange = {
            val next = it.roundToInt().coerceIn(choices.indices)
            if (commitOnRelease) dragIndex = next else onChange(choices[next].first)
        }, onValueChangeFinished = if (commitOnRelease) ({
            val next = dragIndex
            dragIndex = null
            if (enabled && next != null && next != index) {
                pendingIndex = next
                onChange(choices[next].first)
            }
        }) else null,
            valueRange = 0f..choices.lastIndex.toFloat(), steps = (choices.size - 2).coerceAtLeast(0),
            colors = sliderColors,
            modifier = Modifier.semantics { contentDescription = accessibilityLabel })
        if (choices.any { it.second.isNotBlank() }) Box(Modifier.fillMaxWidth()) {
            // Reserve the tallest description at the current width and font scale.
            choices.forEach { (_, description) ->
                Text(description, style = MaterialTheme.typography.bodySmall, color = Color.Transparent, modifier = Modifier.clearAndSetSemantics {})
            }
            Text(choices[displayIndex].second, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
        }
        if (defaultValue.isNotBlank()) {
            val defaultLabel = effortDisplayLabel(defaultValue, lang = lang)
            Text(tr("Model default: $defaultLabel", "Mặc định của mô hình: $defaultLabel"), style = MaterialTheme.typography.labelSmall, color = palette.subtext)
        }
    }
}

@Composable
internal fun DefaultModelControlRow(
    agentLabel: String,
    isDefault: Boolean,
    enabled: Boolean = true,
    setLabel: String = tr("Set as default for $agentLabel", "Đặt làm mặc định cho $agentLabel"),
    defaultLabel: String = tr("Default for $agentLabel", "Mặc định cho $agentLabel"),
    onSetDefault: () -> Unit,
    onClearDefault: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val shape = RoundedCornerShape(10.dp)
    if (isDefault) {
        val clearInteraction = remember { MutableInteractionSource() }
        val clearPressed by clearInteraction.collectModexPressedAsState(enabled)
        Surface(
            color = modexGlassSurfaceColor(palette.mantle, palette),
            shape = shape,
            border = modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.45f)),
            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
        ) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .modexGlassSheen(shape, palette)
                    .padding(horizontal = 12.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                ChatGlyph(ChatIcon.Check, color = palette.accent, glyphSize = 16.dp)
                Text(
                    defaultLabel,
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.accent,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                Text(
                    tr("Clear", "Bỏ"),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.subtext,
                    modifier = Modifier
                        .heightIn(min = 36.dp)
                        .clickable(
                            interactionSource = clearInteraction,
                            indication = null,
                            enabled = enabled,
                            role = Role.Button,
                            onClick = onClearDefault,
                        )
                        .alpha(if (clearPressed && enabled) 0.52f else 1f)
                        .padding(horizontal = 8.dp, vertical = 8.dp),
                )
            }
        }
    } else {
        val interaction = remember { MutableInteractionSource() }
        val pressed by interaction.collectModexPressedAsState(enabled)
        Surface(
            color = modexGlassSurfaceColor(palette.mantle, palette),
            shape = shape,
            border = modexGlassBorder(palette),
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 48.dp)
                .clickable(
                    interactionSource = interaction,
                    indication = null,
                    enabled = enabled,
                    role = Role.Button,
                    onClick = onSetDefault,
                )
                .alpha(if (pressed && enabled) 0.52f else if (enabled) 1f else 0.5f),
        ) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .modexGlassSheen(shape, palette)
                    .padding(horizontal = 12.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.Center,
            ) {
                ChatGlyph(ChatIcon.ModelChoice, color = palette.accent, glyphSize = 16.dp)
                Spacer(Modifier.width(8.dp))
                Text(
                    setLabel,
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.accent,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}
