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
    commands: List<NativeCommand>, loading: Boolean, status: String,
    onRefresh: () -> Unit, onDismiss: () -> Unit, onSelect: (NativeCommand) -> Unit
) {
    var query by remember { mutableStateOf("") }
    val matches = commands.filter { query.isBlank() || it.name.contains(query, true) || it.description.contains(query, true) }
    Column(Modifier.fillMaxWidth().semantics { contentDescription = "Native commands" }) {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Text("Commands & skills", Modifier.weight(1f), style = MaterialTheme.typography.labelLarge, color = Mocha.Subtext)
            TextButton(onClick = onRefresh, enabled = !loading) { Text("Refresh") }
            IconButton(onClick = onDismiss) { ChatGlyph(ChatIcon.Close, "Close commands") }
        }
        OutlinedTextField(query, { query = it }, Modifier.fillMaxWidth(), placeholder = { Text("Search commands") }, singleLine = true)
        if (loading) LinearProgressIndicator(Modifier.fillMaxWidth(), color = Mocha.Blue, trackColor = Mocha.Surface)
        if (status.isNotEmpty()) Text(status, Modifier.padding(vertical = 8.dp), style = MaterialTheme.typography.bodySmall, color = Mocha.Subtext)
        if (matches.isEmpty() && !loading && status.isEmpty()) Text(if (commands.isEmpty()) "No commands offered for this chat." else "No matching commands.", Modifier.padding(vertical = 12.dp), color = Mocha.Subtext, style = MaterialTheme.typography.bodySmall)
        LazyColumn(Modifier.fillMaxWidth().heightIn(max = 160.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            items(matches, key = { it.name }) { command ->
                Surface(onClick = { onSelect(command) }, color = Mocha.Mantle, shape = RoundedCornerShape(6.dp), modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Select command ${command.name}" }) {
                    Column(Modifier.padding(horizontal = 4.dp, vertical = 8.dp).heightIn(min = 48.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text("/${command.name}", style = MaterialTheme.typography.bodyMedium, color = Mocha.Blue, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        if (command.description.isNotBlank()) Text(command.description, style = MaterialTheme.typography.bodySmall, color = Mocha.Subtext, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
        }
    }
}
