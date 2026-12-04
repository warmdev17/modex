package dev.modex

import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.key
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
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
        val id = item.optString("id").takeIf { it == "model" || it == "thought_level" || it == "mode" } ?: return@mapNotNull null
        val values = item.optJSONArray("options") ?: return@mapNotNull null
        val choices = linkedMapOf<String, String>()
        val descriptions = linkedMapOf<String, String>()
        for (i in 0 until minOf(values.length(), 100)) {
            val entry = values.optJSONObject(i) ?: continue
            val value = (entry.opt("value") as? String)?.takeIf { it.isNotBlank() && it.length <= 256 } ?: continue
            choices[value] = (entry.opt("name") as? String).orEmpty().take(128).ifBlank { value }
            descriptions.remove(value)
            (entry.opt("description") as? String)?.take(512)?.takeIf(String::isNotBlank)?.let { descriptions[value] = it }
        }
        val reported = (item.opt("currentValue") as? String).orEmpty()
        val current = if (id == "mode") reported else reported.take(256)
        AntigravityOption(id, current, choices, descriptions).takeIf {
            choices.isNotEmpty() && (id != "mode" || current in choices)
        }
    }.distinctBy { it.id }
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

@Composable
internal fun AntigravityModeButton(
    mode: AntigravityOption?, loading: Boolean, changing: Boolean, needsAttention: Boolean,
    enabled: Boolean, onClick: () -> Unit,
) {
    val label = mode?.currentLabel ?: "Execution mode"
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectIsPressedAsState()
    val buttonEnabled = enabled && !loading
    Row(
        Modifier.widthIn(min = 48.dp, max = 160.dp).heightIn(min = 48.dp)
            .clickable(
                interactionSource = interaction, indication = null, role = Role.Button,
                enabled = buttonEnabled, onClick = onClick,
            )
            .alpha(if (pressed && buttonEnabled) 0.52f else 1f)
            .padding(horizontal = 8.dp)
            .semantics {
                stateDescription = when {
                    changing -> "Changing mode"
                    loading -> "Checking session settings"
                    needsAttention -> "Execution mode needs attention"
                    mode != null -> "Current execution mode"
                    else -> "Execution mode unavailable"
                }
            },
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        if (changing) CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = Mocha.Subtext)
        else if (!loading && needsAttention) ChatGlyph(ChatIcon.Error, color = Mocha.Red)
        Text(
            label, style = MaterialTheme.typography.labelSmall, maxLines = 1, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f, fill = false),
            color = when {
                mode?.current == "plan" -> Mocha.Pink
                mode != null -> Mocha.Blue
                else -> Mocha.Subtext
            },
        )
    }
}

@Composable
internal fun AntigravityModeDialog(
    mode: AntigravityOption?, loading: Boolean, error: String, uncertain: Boolean, recovery: Boolean,
    canChange: Boolean, canRefresh: Boolean, onSelect: (String) -> Unit, onRefresh: () -> Unit, onClose: () -> Unit,
) {
    AlertDialog(
        onDismissRequest = onClose,
        title = {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("Execution mode", modifier = Modifier.weight(1f, fill = false))
                if (loading) CircularProgressIndicator(
                    modifier = Modifier.size(16.dp).semantics { contentDescription = "Syncing session settings" },
                    strokeWidth = 2.dp,
                    color = Mocha.Blue,
                )
            }
        },
        text = {
            Column(
                Modifier.verticalScroll(rememberScrollState()).selectableGroup(),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                if (error.isNotBlank()) Text(error, color = MaterialTheme.colorScheme.error)
                if (recovery) Text(
                    if (mode == null) "Antigravity did not provide any execution modes. Update Antigravity and refresh."
                    else "Choose an execution mode to resume sending. You can choose the current mode.",
                    color = Mocha.Subtext,
                )
                if (!loading && mode == null && !recovery && error.isBlank()) {
                    Text("This Antigravity session has no available execution modes.", color = Mocha.Subtext)
                }
                mode?.values?.forEach { (value, label) ->
                    val selected = value == mode.current
                    val enabled = canChange && !loading && !uncertain && (!selected || recovery)
                    Column(
                        Modifier.fillMaxWidth().heightIn(min = 48.dp)
                            .selectable(
                                selected = selected, interactionSource = null, indication = null,
                                // Compose removes accessibility clicks from selected radio buttons.
                                enabled = enabled, role = if (selected && recovery) Role.Button else Role.RadioButton,
                                onClick = { onSelect(value) },
                            )
                            .padding(horizontal = 8.dp, vertical = 8.dp),
                        verticalArrangement = Arrangement.Center,
                    ) {
                        Text(label, style = MaterialTheme.typography.labelLarge, color = when {
                            selected && value == "plan" -> Mocha.Pink
                            selected -> Mocha.Blue
                            !enabled -> Mocha.Subtext
                            else -> Mocha.Text
                        })
                        mode.descriptions[value]?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = Mocha.Subtext) }
                    }
                }
            }
        },
        confirmButton = { TextButton(onClick = onClose) { Text("Close") } },
        dismissButton = {
            if (error.isNotBlank() || (!loading && (mode == null || recovery || uncertain))) {
                TextButton(enabled = canRefresh && !loading, onClick = onRefresh) { Text("Refresh") }
            }
        },
    )
}

@Composable
internal fun AntigravityOptionsDialog(
    options: List<AntigravityOption>, loading: Boolean, error: String, canChange: Boolean,
    onSelect: (String, String) -> Unit, onRefresh: () -> Unit, onClose: () -> Unit,
    blockedReason: String = "", canRefresh: Boolean = true, showRefreshWhenBlocked: Boolean = false,
    pendingModel: String = "",
) {
    val model = options.firstOrNull { it.id == "model" }
    val thinking = options.firstOrNull { it.id == "thought_level" }
    val models = remember(model?.values) {
        model?.values.orEmpty().map { (id, label) -> ModelOption(id, label, "", emptyList()) }
    }
    val enabled = canChange && !loading && error.isBlank()
    ModelSettingsDialog(onClose, loading = loading, actions = { TextButton(onClick = onClose) { Text("Done") } }) {
        if (error.isNotBlank()) {
            Text(error, color = MaterialTheme.colorScheme.error)
            TextButton(onClick = onRefresh, enabled = canRefresh && !loading) { Text("Refresh") }
        } else if (!canChange && !loading && blockedReason.isNotBlank()) {
            Text(blockedReason, style = MaterialTheme.typography.bodySmall, color = Mocha.Subtext)
            if (showRefreshWhenBlocked) {
                TextButton(onClick = onRefresh, enabled = canRefresh) { Text("Refresh") }
            }
        }
        if (model != null) {
            val displayedModel = if (loading && error.isBlank() && pendingModel.isNotBlank()) pendingModel else model.current
            ModelPicker(models, "", displayedModel, enabled = enabled, allowCustom = false, keepVisualEnabled = loading && error.isBlank()) {
                if (it != model.current) onSelect(model.id, it)
            }
        } else if (!loading && error.isBlank()) {
            Text("This session uses Antigravity’s default model.", color = Mocha.Subtext)
        }
        if (thinking != null || (!loading && error.isBlank())) key(model?.current) {
            val effortChoices = remember(thinking?.values, thinking?.descriptions) {
                thinking?.values.orEmpty().keys.map { id ->
                    id to (thinking?.descriptions?.get(id)?.ifBlank { null } ?: defaultEffortDescription(id))
                }
            }
            ModelLevelControl(
                "Effort", "Effort",
                effortChoices, thinking?.current.orEmpty(),
                labels = thinking?.values.orEmpty(), enabled = enabled, commitOnRelease = true,
                holdPending = loading && error.isBlank(),
            ) {
                if (thinking != null) onSelect(thinking.id, it)
            }
        }
    }
}
