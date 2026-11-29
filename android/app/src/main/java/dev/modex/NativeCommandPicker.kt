package dev.modex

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
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun NativeCommandPicker(
    commands: List<NativeCommand>,
    loading: Boolean,
    status: String,
    onRefresh: () -> Unit,
    onDismiss: () -> Unit,
    onSelect: (NativeCommand) -> Unit,
    inlineQuery: String? = null,
) {
    var search by remember { mutableStateOf("") }
    var kindFilter by remember { mutableStateOf("all") }
    val activeQuery = inlineQuery ?: search
    val hasSkills = commands.any { it.kind == "skill" }
    val hasCommands = commands.any { it.kind != "skill" }
    val matches = commands.filter { cmd ->
        (kindFilter == "all" || (kindFilter == "skill" && cmd.kind == "skill") || (kindFilter == "command" && cmd.kind != "skill")) &&
            (activeQuery.isBlank() || cmd.name.contains(activeQuery, true) || cmd.description.contains(activeQuery, true))
    }
    Column(Modifier.fillMaxWidth().semantics { contentDescription = "Native commands" }) {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Text("Commands & skills", Modifier.weight(1f), style = MaterialTheme.typography.labelLarge, color = Mocha.Subtext)
            TextButton(onClick = onRefresh, enabled = !loading) { Text("Refresh") }
            IconButton(onClick = onDismiss) { ChatGlyph(ChatIcon.Close, "Close commands") }
        }
        if (inlineQuery == null) {
            OutlinedTextField(search, { search = it }, Modifier.fillMaxWidth(), placeholder = { Text("Search commands") }, singleLine = true)
        }
        if (hasSkills && hasCommands) {
            Row(Modifier.fillMaxWidth().padding(top = 6.dp, bottom = 4.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf("all" to "All", "skill" to "Skills", "command" to "Commands").forEach { (id, label) ->
                    FilterChip(selected = kindFilter == id, onClick = { kindFilter = id }, label = { Text(label) })
                }
            }
        }
        if (loading) LinearProgressIndicator(Modifier.fillMaxWidth(), color = Mocha.Blue, trackColor = Mocha.Surface)
        if (status.isNotEmpty()) Text(status, Modifier.padding(vertical = 8.dp), style = MaterialTheme.typography.bodySmall, color = Mocha.Subtext)
        if (matches.isEmpty() && !loading && status.isEmpty()) Text(if (commands.isEmpty()) "No commands offered for this chat." else "No matching commands.", Modifier.padding(vertical = 12.dp), color = Mocha.Subtext, style = MaterialTheme.typography.bodySmall)
        LazyColumn(Modifier.fillMaxWidth().heightIn(max = 180.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            items(matches, key = { it.name }) { command ->
                Surface(onClick = { onSelect(command) }, color = Mocha.Mantle, shape = RoundedCornerShape(6.dp), modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Select command ${command.name}" }) {
                    Row(Modifier.padding(horizontal = 4.dp, vertical = 8.dp).heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        if (command.kind == "skill") {
                            ChatGlyph(ChatIcon.Skill, color = Mocha.Blue)
                        }
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                Text("/${command.name}", style = MaterialTheme.typography.bodyMedium, color = Mocha.Blue, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
                                if (command.kind == "skill") {
                                    Text(if (command.builtin) "Built-in skill" else "Skill", style = MaterialTheme.typography.labelSmall, color = Mocha.Subtext)
                                }
                            }
                            if (command.description.isNotBlank()) Text(command.description, style = MaterialTheme.typography.bodySmall, color = Mocha.Subtext, maxLines = 2, overflow = TextOverflow.Ellipsis)
                        }
                    }
                }
            }
        }
    }
}
