package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun NativeCommandPicker(
    commands: List<NativeCommand>,
    mode: SlashPickerMode,
    loading: Boolean,
    status: String,
    onRefresh: () -> Unit,
    onDismiss: () -> Unit,
    onSelect: (NativeCommand) -> Unit,
    inlineQuery: String = "",
) {
    val palette = LocalModexPalette.current
    val isSkills = mode == SlashPickerMode.SKILLS_ONLY
    val headerLabel = if (isSkills) "SKILLS" else "COMMANDS"
    val matches = remember(commands, mode, inlineQuery) { filterNativeCommands(commands, mode, inlineQuery) }
    Surface(
        color = palette.mantle,
        shape = RoundedCornerShape(14.dp),
        border = BorderStroke(1.dp, palette.hairline),
        modifier = Modifier.fillMaxWidth().padding(bottom = 8.dp).semantics { contentDescription = if (isSkills) "Skills picker" else "Commands picker" },
    ) {
        Column(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp)) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(
                    headerLabel,
                    Modifier.weight(1f),
                    style = MaterialTheme.typography.labelSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.subtext,
                )
                TextButton(onClick = onRefresh, enabled = !loading, contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp)) {
                    Text("Refresh", style = MaterialTheme.typography.labelSmall)
                }
                IconButton(onClick = onDismiss, modifier = Modifier.size(36.dp)) {
                    ChatGlyph(ChatIcon.Close, "Close commands", color = palette.subtext)
                }
            }
            if (loading) LinearProgressIndicator(Modifier.fillMaxWidth().padding(vertical = 4.dp), color = palette.accent, trackColor = palette.surface)
            if (status.isNotEmpty()) Text(status, Modifier.padding(vertical = 6.dp), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
            if (matches.isEmpty() && !loading && status.isEmpty()) {
                Text(
                    if (isSkills) "No matching skills." else "No matching commands.",
                    Modifier.padding(vertical = 12.dp),
                    color = palette.subtext,
                    style = MaterialTheme.typography.bodySmall,
                )
            }
            LazyColumn(Modifier.fillMaxWidth().weight(1f, fill = false).heightIn(max = 200.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                items(matches, key = { it.name }) { command ->
                    Surface(
                        onClick = { onSelect(command) },
                        color = palette.mantle,
                        shape = RoundedCornerShape(8.dp),
                        modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Select command ${command.name}" },
                    ) {
                        Row(
                            Modifier.padding(horizontal = 6.dp, vertical = 8.dp).heightIn(min = 48.dp),
                            verticalAlignment = Alignment.Top,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Box(Modifier.padding(top = 2.dp)) {
                                ChatGlyph(
                                    if (command.kind == "skill") ChatIcon.Skill else ChatIcon.Terminal,
                                    color = palette.subtext,
                                )
                            }
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                    Text(
                                        "/${command.name}",
                                        fontFamily = FontFamily.Monospace,
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                        color = palette.text,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f, fill = false),
                                    )
                                    if (command.kind == "skill" && command.builtin) {
                                        Text("Built-in", style = MaterialTheme.typography.labelSmall, color = palette.accent)
                                    }
                                }
                                if (command.description.isNotBlank()) {
                                    Text(
                                        command.description,
                                        style = MaterialTheme.typography.bodySmall,
                                        color = palette.subtext,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
