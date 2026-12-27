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
    val uiStyle = LocalModexUiStyle.current
    val isSkills = mode == SlashPickerMode.SKILLS_ONLY
    val headerLabel = if (isSkills) tr("SKILLS", "KỸ NĂNG") else tr("COMMANDS", "LỆNH")
    val pickerDesc = if (isSkills) tr("Skills picker", "Trình chọn kỹ năng") else tr("Commands picker", "Trình chọn lệnh")
    val matches = remember(commands, mode, inlineQuery) { filterNativeCommands(commands, mode, inlineQuery) }
    val pickerShape = RoundedCornerShape(20.dp)
    val rowBg = if (uiStyle == ModexUiStyle.GLASSY) androidx.compose.ui.graphics.Color.Transparent else palette.mantle
    Surface(
        color = modexGlassSurfaceColor(palette.mantle, palette, strong = true),
        shape = pickerShape,
        border = modexGlassBorder(palette),
        modifier = Modifier.fillMaxWidth().padding(bottom = 8.dp).semantics { contentDescription = pickerDesc },
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(pickerShape, palette, strong = true)
                .padding(horizontal = 12.dp, vertical = 8.dp),
        ) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(
                    headerLabel,
                    Modifier.weight(1f),
                    style = MaterialTheme.typography.labelSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.subtext,
                )
                IconButton(onClick = onRefresh, enabled = !loading, modifier = Modifier.size(36.dp)) {
                    ChatGlyph(
                        ChatIcon.Refresh,
                        tr("Refresh commands", "Làm mới danh sách lệnh"),
                        color = if (loading) palette.subtext.copy(alpha = 0.5f) else palette.subtext,
                        glyphSize = 18.dp,
                    )
                }
                IconButton(onClick = onDismiss, modifier = Modifier.size(36.dp)) {
                    ChatGlyph(ChatIcon.Close, tr("Close commands", "Đóng danh sách lệnh"), color = palette.subtext)
                }
            }
            if (loading && matches.isEmpty()) {
                val pulse = rememberSkeletonPulse("commandsPickerSkeleton")
                Column(Modifier.fillMaxWidth().padding(vertical = 4.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    repeat(3) { SkeletonListRow(leadingSize = 20.dp, pulseAlpha = pulse.value) }
                }
            }
            if (status.isNotEmpty()) Text(status, Modifier.padding(vertical = 6.dp), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
            if (matches.isEmpty() && !loading && status.isEmpty()) {
                Text(
                    if (isSkills) tr("No matching skills.", "Không có kỹ năng phù hợp.") else tr("No matching commands.", "Không có lệnh phù hợp."),
                    Modifier.padding(vertical = 12.dp),
                    color = palette.subtext,
                    style = MaterialTheme.typography.bodySmall,
                )
            }
            LazyColumn(Modifier.fillMaxWidth().weight(1f, fill = false).heightIn(max = 200.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                items(matches, key = { it.name }) { command ->
                    val selectCommandDesc = tr("Select command ${command.name}", "Chọn lệnh ${command.name}")
                    Surface(
                        onClick = { onSelect(command) },
                        color = rowBg,
                        shape = RoundedCornerShape(10.dp),
                        modifier = Modifier.fillMaxWidth().semantics { contentDescription = selectCommandDesc },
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
                                        Text(tr("Built-in", "Tích hợp"), style = MaterialTheme.typography.labelSmall, color = palette.accent)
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
