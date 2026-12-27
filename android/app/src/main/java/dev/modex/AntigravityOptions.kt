package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.key
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import org.json.JSONObject

internal data class AntigravityOption(
    val id: String,
    val current: String,
    val values: Map<String, String>,
    val descriptions: Map<String, String> = emptyMap(),
    val groups: Map<String, String> = emptyMap(),
) {
    val currentLabel get() = values[current] ?: current
}

internal data class AntigravityOptionsSnapshot(
    val options: List<AntigravityOption>,
    val modeRestoreRequired: Boolean,
)

internal fun readAntigravityOptions(result: JSONObject): List<AntigravityOption> {
    val options = result.optJSONArray("options") ?: return emptyList()
    return (0 until minOf(options.length(), 8)).mapNotNull { index ->
        val item = options.optJSONObject(index) ?: return@mapNotNull null
        val id = item.optString("id").takeIf {
            it == "model" || it == "thought_level" || it == "mode" ||
                it == "orchestrator_planner" || it == "orchestrator_executor"
        } ?: return@mapNotNull null
        val values = item.optJSONArray("options") ?: return@mapNotNull null
        val choices = linkedMapOf<String, String>()
        val descriptions = linkedMapOf<String, String>()
        val groups = linkedMapOf<String, String>()
        for (i in 0 until minOf(values.length(), 100)) {
            val entry = values.optJSONObject(i) ?: continue
            val value = (entry.opt("value") as? String)?.takeIf { it.isNotBlank() && it.length <= 256 } ?: continue
            choices[value] = (entry.opt("name") as? String).orEmpty().take(128).ifBlank { value }
            descriptions.remove(value)
            groups.remove(value)
            (entry.opt("description") as? String)?.take(512)?.takeIf(String::isNotBlank)?.let { descriptions[value] = it }
            (entry.opt("group") as? String)?.take(128)?.takeIf(String::isNotBlank)?.let { groups[value] = it }
        }
        val reported = (item.opt("currentValue") as? String).orEmpty()
        val current = if (id == "mode") reported else reported.take(256)
        AntigravityOption(id, current, choices, descriptions, groups).takeIf {
            choices.isNotEmpty() && (id != "mode" || current in choices)
        }
    }.distinctBy { it.id }
}

internal data class OrchestratorRoleModelChoice(
    val family: String,
    val effortToValue: Map<String, String>,
)

internal fun orchestratorRolePickerModel(
    option: AntigravityOption,
): Pair<List<OrchestratorRoleModelChoice>, Pair<String, String>> {
    val byFamily = linkedMapOf<String, LinkedHashMap<String, String>>()
    for (value in option.values.keys) {
        val family = option.groups[value]?.trim()?.ifBlank { null } ?: value
        val rawEffort = option.descriptions[value].orEmpty().trim().lowercase()
        val effortKey = if (rawEffort == "default") "" else rawEffort
        byFamily.getOrPut(family) { linkedMapOf() }.putIfAbsent(effortKey, value)
    }
    val choices = byFamily.entries.map { (family, map) -> OrchestratorRoleModelChoice(family, map) }
    var currentFamily = ""
    var currentEffort = ""
    for (choice in choices) {
        val match = choice.effortToValue.entries.firstOrNull { it.value == option.current }
        if (match != null) {
            currentFamily = choice.family
            currentEffort = match.key
            break
        }
    }
    if (currentFamily.isEmpty()) {
        currentFamily = option.groups[option.current]?.trim()?.ifBlank { null }
            ?: choices.firstOrNull()?.family.orEmpty()
        val raw = option.descriptions[option.current].orEmpty().trim().lowercase()
        currentEffort = if (raw == "default") "" else raw
    }
    return choices to (currentFamily to currentEffort)
}

internal fun pickOrchestratorFamilyValue(
    choice: OrchestratorRoleModelChoice,
    preferredEffort: String,
): String {
    val cleanEffort = preferredEffort.trim().lowercase()
    if (cleanEffort.isNotEmpty()) {
        choice.effortToValue[cleanEffort]?.let { return it }
    }
    choice.effortToValue["high"]?.let { return it }
    return choice.effortToValue.values.lastOrNull().orEmpty()
}

internal fun antigravitySecondaryModelLabel(
    options: List<AntigravityOption>,
    displayedModelId: String,
    lang: ResolvedLanguage,
): String {
    val model = options.firstOrNull { it.id == "model" }
    val activeId = displayedModelId.ifBlank { model?.current.orEmpty() }
    val planner = options.firstOrNull { it.id == "orchestrator_planner" }
    if (activeId.contains("orchestrator", ignoreCase = true)) {
        if (planner == null) return ""
        return planner.groups[planner.current]?.trim()?.ifBlank { null }
            ?: planner.currentLabel.substringBefore(" (").trim()
    }
    val thinking = options.firstOrNull { it.id == "thought_level" } ?: return ""
    return effortDisplayLabel(thinking.current, thinking.currentLabel, lang = lang)
}

internal fun antigravitySheetModelAndEffortLabels(
    options: List<AntigravityOption>,
    displayedModelId: String,
    modelLabel: String,
    defaultLabel: String,
    lang: ResolvedLanguage,
): Pair<String, String> {
    val base = modelLabel.ifBlank { defaultLabel }
    val secondary = antigravitySecondaryModelLabel(options, displayedModelId, lang)
    val activeId = displayedModelId.ifBlank { options.firstOrNull { it.id == "model" }?.current.orEmpty() }
    if (activeId.contains("orchestrator", ignoreCase = true)) {
        return listOfNotNull(base, secondary.takeIf { it.isNotBlank() }).joinToString(" · ") to ""
    }
    return base to secondary
}

internal fun readAntigravityOptionsSnapshot(result: JSONObject): AntigravityOptionsSnapshot? {
    val raw = result.optJSONArray("options") ?: return null
    val options = readAntigravityOptions(result)
    val rawMode = (0 until raw.length()).any { raw.optJSONObject(it)?.optString("id") == "mode" }
    if (rawMode && options.none { it.id == "mode" }) return null
    val recovery = if (!result.has("mode_restore_required")) false
        else (result.opt("mode_restore_required") as? Boolean ?: return null)
    return AntigravityOptionsSnapshot(options, recovery)
}

internal fun executionModeIcon(modeId: String): ChatIcon = when (modeId.trim().lowercase()) {
    "plan" -> ChatIcon.ModePlan
    "auto", "bypasspermissions", "bypass", "yolo", "full-auto" -> ChatIcon.ModeBolt
    "accept_edits", "acceptedits", "accept-edits", "edit", "edits" -> ChatIcon.Edit
    "build", "code", "agent" -> ChatIcon.Terminal
    "default", "ask", "safe" -> ChatIcon.ModeShield
    else -> ChatIcon.ModeShield
}

@Composable
internal fun AntigravityModeButton(
    mode: AntigravityOption?, loading: Boolean, changing: Boolean, needsAttention: Boolean,
    enabled: Boolean, onClick: () -> Unit,
) {
    val label = mode?.currentLabel ?: tr("Execution mode", "Chế độ thực thi")
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val interaction = remember { MutableInteractionSource() }
    val buttonEnabled = enabled && !loading
    val pressed by interaction.collectModexPressedAsState(buttonEnabled)
    val stateDesc = when {
        changing -> tr("Changing mode", "Đang đổi chế độ")
        loading -> tr("Checking session settings", "Đang kiểm tra cài đặt phiên")
        needsAttention -> tr("Execution mode needs attention", "Chế độ thực thi cần xử lý")
        mode != null -> tr("Current execution mode", "Chế độ thực thi hiện tại")
        else -> tr("Execution mode unavailable", "Chế độ thực thi không khả dụng")
    }
    val modeId = mode?.current.orEmpty()
    val isPlan = modeId == "plan"
    val isAuto = modeId == "auto"
    val accentTint = when {
        needsAttention -> palette.danger
        isPlan -> palette.planAccent
        else -> null
    }
    val baseChipColor = if (accentTint != null) {
        if (uiStyle == ModexUiStyle.GLASSY) {
            androidx.compose.ui.graphics.lerp(palette.mantle, accentTint, if (palette.isDark) 0.16f else 0.12f)
        } else {
            accentTint.copy(alpha = if (palette.isDark) 0.16f else 0.12f)
        }
    } else {
        palette.surface
    }
    val chipColor = modexGlassInnerControlColor(baseChipColor, palette, accent = accentTint)
    val chipBorder = modexGlassBorder(palette, accent = accentTint?.copy(alpha = 0.45f))
    val iconColor = when {
        needsAttention -> palette.danger
        isPlan -> palette.planAccent
        isAuto -> palette.accent
        mode != null -> palette.text
        else -> palette.subtext
    }
    val activeChipColor = if (pressed && buttonEnabled) pressedContainerColor(chipColor, palette) else chipColor
    Box(
        Modifier
            .size(48.dp)
            .clickable(
                interactionSource = interaction, indication = null, role = Role.Button,
                enabled = buttonEnabled, onClick = onClick,
            )
            .semantics {
                contentDescription = label
                stateDescription = stateDesc
            },
        contentAlignment = Alignment.Center,
    ) {
        Box(
            modifier = Modifier
                .size(40.dp)
                .clip(CircleShape)
                .background(activeChipColor, CircleShape)
                .modexGlassSheen(CircleShape, palette, strong = false)
                .border(chipBorder, CircleShape),
            contentAlignment = Alignment.Center,
        ) {
            if (changing) CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 1.8.dp, color = palette.subtext)
            else if (!loading && needsAttention) ChatGlyph(ChatIcon.Error, color = palette.danger, glyphSize = 18.dp)
            else ChatGlyph(executionModeIcon(modeId), color = iconColor, glyphSize = 18.dp)
        }
    }
}

@Composable
internal fun AntigravityModePopover(
    expanded: Boolean,
    mode: AntigravityOption?,
    loading: Boolean,
    error: String,
    uncertain: Boolean,
    recovery: Boolean,
    canChange: Boolean,
    canRefresh: Boolean,
    onSelect: (String) -> Unit,
    onRefresh: () -> Unit,
    onClose: () -> Unit,
) {
    val palette = LocalModexPalette.current
    ModexFloatingMenu(
        expanded = expanded,
        onDismissRequest = onClose,
        offset = androidx.compose.ui.unit.DpOffset(0.dp, (-8).dp),
        modifier = Modifier.widthIn(min = 240.dp, max = 300.dp),
    ) {
        ModexPopoverHeader(
            title = tr("Execution mode", "Chế độ thực thi"),
            loading = loading,
            loadingDesc = tr("Syncing session settings", "Đang đồng bộ cài đặt phiên"),
        )
        if (error.isNotBlank()) {
            Text(
                error,
                style = MaterialTheme.typography.bodySmall,
                color = palette.danger,
                modifier = Modifier.padding(horizontal = 16.dp, vertical = 4.dp),
            )
        }
        if (recovery) {
            Text(
                if (mode == null) tr("Antigravity did not provide any execution modes. Update Antigravity and refresh.", "Antigravity không cung cấp chế độ thực thi nào. Hãy cập nhật Antigravity rồi làm mới.")
                else tr("Choose an execution mode to resume sending. You can choose the current mode.", "Chọn chế độ thực thi để tiếp tục gửi. Bạn có thể chọn lại chế độ hiện tại."),
                style = MaterialTheme.typography.bodySmall,
                color = palette.subtext,
                modifier = Modifier.padding(horizontal = 16.dp, vertical = 4.dp),
            )
        }
        if (!loading && mode == null && !recovery && error.isBlank()) {
            Text(
                tr("This Antigravity session has no available execution modes.", "Phiên Antigravity này không có chế độ thực thi khả dụng."),
                style = MaterialTheme.typography.bodySmall,
                color = palette.subtext,
                modifier = Modifier.padding(horizontal = 16.dp, vertical = 6.dp),
            )
        }
        val showRefresh = error.isNotBlank() || (!loading && (mode == null || recovery || uncertain))
        if (mode?.values?.isNotEmpty() == true) {
            ModexPopoverDivider()
            mode.values.entries.forEach { (value, label) ->
                val selected = value == mode.current
                val enabled = canChange && !loading && !uncertain
                val accent = if (value == "plan") palette.planAccent else palette.accent
                ModexPopoverActionRow(
                    icon = executionModeIcon(value),
                    title = label,
                    subtitle = mode.descriptions[value],
                    enabled = enabled,
                    selected = selected,
                    accentColor = accent,
                    trailing = if (selected) ({ ChatGlyph(ChatIcon.Check, color = accent, glyphSize = 16.dp) }) else null,
                    onClick = { if (selected && !recovery) onClose() else onSelect(value) },
                )
            }
        }
        if (showRefresh) {
            ModexPopoverDivider()
            ModexPopoverActionRow(
                icon = ChatIcon.Refresh,
                title = tr("Refresh", "Làm mới"),
                enabled = canRefresh && !loading,
                onClick = onRefresh,
            )
        }
    }
}

@Composable
internal fun AntigravityModeDialog(
    mode: AntigravityOption?, loading: Boolean, error: String, uncertain: Boolean, recovery: Boolean,
    canChange: Boolean, canRefresh: Boolean, onSelect: (String) -> Unit, onRefresh: () -> Unit, onClose: () -> Unit,
) {
    val palette = LocalModexPalette.current
    ModexBottomSheet(
        title = tr("Execution mode", "Chế độ thực thi"),
        leading = {
            ChatGlyph(
                executionModeIcon(mode?.current.orEmpty()),
                color = if (mode?.current == "plan") palette.planAccent else palette.accent,
            )
        },
        trailing = {
            TextButton(onClick = onClose) { Text(tr("Close", "Đóng"), color = palette.subtext) }
        },
        onDismiss = onClose,
    ) {
        Column(
            Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (error.isNotBlank()) Text(error, style = MaterialTheme.typography.bodySmall, color = palette.danger)
            if (recovery) Text(
                if (mode == null) tr("Antigravity did not provide any execution modes. Update Antigravity and refresh.", "Antigravity không cung cấp chế độ thực thi nào. Hãy cập nhật Antigravity rồi làm mới.")
                else tr("Choose an execution mode to resume sending. You can choose the current mode.", "Chọn chế độ thực thi để tiếp tục gửi. Bạn có thể chọn lại chế độ hiện tại."),
                style = MaterialTheme.typography.bodySmall,
                color = palette.subtext,
            )
            if (!loading && mode == null && !recovery && error.isBlank()) {
                Text(tr("This Antigravity session has no available execution modes.", "Phiên Antigravity này không có chế độ thực thi khả dụng."), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
            }
            val showRefresh = error.isNotBlank() || (!loading && (mode == null || recovery || uncertain))
            if (loading && (mode == null || mode.values.isEmpty())) {
                val syncingDesc = tr("Syncing session settings", "Đang đồng bộ cài đặt phiên")
                val pulse = rememberSkeletonPulse("agyModeSkeleton")
                SheetGroupCard {
                    Column(Modifier.fillMaxWidth().semantics { contentDescription = syncingDesc }) {
                        repeat(3) { idx ->
                            if (idx > 0) HorizontalDivider(color = softHairline(palette))
                            SkeletonListRow(leadingSize = 20.dp, pulseAlpha = pulse.value)
                        }
                    }
                }
            } else if (mode != null || showRefresh) {
                SheetGroupCard {
                    Box(Modifier.fillMaxWidth()) {
                        Column(Modifier.fillMaxWidth()) {
                            mode?.values?.entries?.forEachIndexed { idx, (value, label) ->
                                if (idx > 0) HorizontalDivider(color = palette.hairline)
                                val selected = value == mode.current
                                val enabled = canChange && !loading && !uncertain && (!selected || recovery)
                                SheetActionRow(
                                    icon = executionModeIcon(value),
                                    title = label,
                                    subtitle = mode.descriptions[value],
                                    enabled = enabled,
                                    selected = selected,
                                    accentColor = if (value == "plan") palette.planAccent else palette.accent,
                                    onClick = { onSelect(value) },
                                )
                            }
                            if (showRefresh) {
                                if (mode?.values?.isNotEmpty() == true) HorizontalDivider(color = palette.hairline)
                                SheetActionRow(
                                    icon = ChatIcon.Refresh,
                                    title = tr("Refresh", "Làm mới"),
                                    enabled = canRefresh && !loading,
                                    onClick = onRefresh,
                                )
                            }
                        }
                        if (loading) {
                            val syncingDesc = tr("Syncing session settings", "Đang đồng bộ cài đặt phiên")
                            LinearProgressIndicator(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .height(2.dp)
                                    .align(Alignment.TopCenter)
                                    .semantics { contentDescription = syncingDesc },
                                color = palette.accent,
                                trackColor = palette.base.copy(alpha = 0.35f),
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun OrchestratorRoleControl(
    label: String,
    option: AntigravityOption,
    enabled: Boolean,
    loading: Boolean,
    onSelect: (String) -> Unit,
) {
    val lang = LocalAppLanguage.current
    val palette = LocalModexPalette.current
    val (choices, currentPair) = remember(option) { orchestratorRolePickerModel(option) }
    val (currentFamily, currentEffort) = currentPair
    val familyModels = remember(choices) {
        choices.map { ModelOption(it.family, it.family, "", emptyList()) }
    }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(label, style = MaterialTheme.typography.labelMedium, color = palette.subtext)
        ModelPicker(
            familyModels, "", currentFamily,
            enabled = enabled, allowCustom = false, keepVisualEnabled = loading,
        ) { nextFamily ->
            val targetChoice = choices.firstOrNull { it.family == nextFamily } ?: return@ModelPicker
            val nextValue = pickOrchestratorFamilyValue(targetChoice, currentEffort)
            if (nextValue.isNotBlank() && nextValue != option.current) onSelect(nextValue)
        }
        val activeChoice = choices.firstOrNull { it.family == currentFamily }
        val effortKeys = activeChoice?.effortToValue?.keys?.filter { it.isNotBlank() }.orEmpty()
        if (effortKeys.isNotEmpty()) key(currentFamily) {
            val effortChoices = remember(activeChoice, lang) {
                effortKeys.map { id -> id to defaultEffortDescription(id, lang) }
            }
            val effortLabels = remember(activeChoice, lang) {
                effortKeys.associateWith { id -> effortDisplayLabel(id, "", lang) }
            }
            val effortTitle = tr("Effort", "Mức suy luận")
            ModelLevelControl(
                effortTitle, "$label $effortTitle",
                effortChoices, currentEffort,
                labels = effortLabels, enabled = enabled, commitOnRelease = true,
                holdPending = loading,
            ) { nextEffort ->
                val targetValue = activeChoice?.effortToValue?.get(nextEffort).orEmpty()
                if (targetValue.isNotBlank() && targetValue != option.current) onSelect(targetValue)
            }
        }
    }
}

@Composable
internal fun AntigravityOptionsDialog(
    options: List<AntigravityOption>, loading: Boolean, error: String, canChange: Boolean,
    onSelect: (String, String) -> Unit, onRefresh: () -> Unit, onClose: () -> Unit,
    blockedReason: String = "", canRefresh: Boolean = true, showRefreshWhenBlocked: Boolean = false,
    pendingModel: String = "",
    canChangeOrchestratorRoles: Boolean = canChange,
) {
    val lang = LocalAppLanguage.current
    val palette = LocalModexPalette.current
    val model = options.firstOrNull { it.id == "model" }
    val thinking = options.firstOrNull { it.id == "thought_level" }
    val planner = options.firstOrNull { it.id == "orchestrator_planner" }
    val executor = options.firstOrNull { it.id == "orchestrator_executor" }
    val hasOrchestratorRoles = planner != null || executor != null
    val models = remember(model?.values) {
        model?.values.orEmpty().map { (id, label) -> ModelOption(id, label, "", emptyList()) }
    }
    val enabled = canChange && !loading && error.isBlank()
    val roleEnabled = canChangeOrchestratorRoles && !loading && error.isBlank()
    ModelSettingsDialog(onClose, loading = loading, actions = { TextButton(onClick = onClose) { Text(tr("Done", "Xong")) } }) {
        if (error.isNotBlank()) {
            Text(error, color = MaterialTheme.colorScheme.error)
            TextButton(onClick = onRefresh, enabled = canRefresh && !loading) { Text(tr("Refresh", "Làm mới")) }
        } else if (!canChange && !loading && blockedReason.isNotBlank()) {
            Text(blockedReason, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
            if (showRefreshWhenBlocked) {
                TextButton(onClick = onRefresh, enabled = canRefresh) { Text(tr("Refresh", "Làm mới")) }
            }
        }
        if (model != null) {
            val displayedModel = if (loading && error.isBlank() && pendingModel.isNotBlank()) pendingModel else model.current
            ModelPicker(models, "", displayedModel, enabled = enabled, allowCustom = false, keepVisualEnabled = loading && error.isBlank()) {
                if (it != model.current) onSelect(model.id, it)
            }
        } else if (loading && error.isBlank()) {
            ModelPicker(emptyList(), "", "", enabled = false, allowCustom = false, loading = true) {}
            ReasoningControl(null, "", loading = true) {}
        } else if (!loading && error.isBlank()) {
            Text(tr("This session uses Antigravity’s default model.", "Phiên này dùng mô hình mặc định của Antigravity."), color = palette.subtext)
        }
        if (thinking != null || (!hasOrchestratorRoles && !loading && error.isBlank())) key(model?.current) {
            val effortChoices = remember(thinking?.values, thinking?.descriptions, lang) {
                thinking?.values.orEmpty().keys.map { id ->
                    id to (thinking?.descriptions?.get(id)?.ifBlank { null } ?: defaultEffortDescription(id, lang))
                }
            }
            val effortTitle = tr("Effort", "Mức suy luận")
            ModelLevelControl(
                effortTitle, effortTitle,
                effortChoices, thinking?.current.orEmpty(),
                labels = thinking?.values.orEmpty(), enabled = enabled, commitOnRelease = true,
                holdPending = loading && error.isBlank(),
            ) {
                if (thinking != null) onSelect(thinking.id, it)
            }
        }
        if (hasOrchestratorRoles) {
            HorizontalDivider(color = LocalModexPalette.current.hairline)
            if (canChange && !canChangeOrchestratorRoles && !loading && error.isBlank()) {
                Text(
                    tr("Planner & Executor models can be changed when the chat is idle.", "Có thể đổi mô hình Lập kế hoạch & Thực thi khi cuộc trò chuyện đang rảnh."),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }
            if (planner != null) {
                OrchestratorRoleControl(
                    label = tr("Planner", "Lập kế hoạch"),
                    option = planner,
                    enabled = roleEnabled,
                    loading = loading && error.isBlank(),
                    onSelect = { onSelect(planner.id, it) },
                )
            }
            if (executor != null) {
                OrchestratorRoleControl(
                    label = tr("Executor", "Thực thi"),
                    option = executor,
                    enabled = roleEnabled,
                    loading = loading && error.isBlank(),
                    onSelect = { onSelect(executor.id, it) },
                )
            }
        }
        val activeModelId = if (loading && error.isBlank() && pendingModel.isNotBlank()) pendingModel else model?.current.orEmpty()
        val activeEffortId = thinking?.current.orEmpty()
    }
}
