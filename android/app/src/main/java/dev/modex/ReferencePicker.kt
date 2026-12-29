package dev.modex

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun ReferencePicker(
    catalog: ReferenceCatalog, query: String, loading: Boolean, status: String,
    selected: List<PromptReference>, onRefresh: () -> Unit, onDismiss: () -> Unit,
    onSelect: (PromptReference) -> Unit
) {
    val matches = catalog.entries
        .filter { matchesPromptReferenceQuery(it, query) }
        .sortedBy { if (it.kind == "browser_tab") 0 else 1 }
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val refsDesc = tr("Prompt references", "Tham chiếu prompt")
    val pickerShape = RoundedCornerShape(20.dp)
    val rowBg = if (uiStyle == ModexUiStyle.GLASSY) androidx.compose.ui.graphics.Color.Transparent else palette.mantle
    Surface(
        color = modexFloatingGlassOverlayColor(palette.mantle, palette),
        shape = pickerShape,
        border = modexGlassBorder(palette),
        modifier = Modifier.fillMaxWidth().semantics { contentDescription = refsDesc },
    ) {
    Column(
        Modifier
            .fillMaxWidth()
            .modexGlassSheen(pickerShape, palette, strong = true)
            .padding(horizontal = 12.dp, vertical = 8.dp),
    ) {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Text(tr("Add to prompt", "Thêm vào prompt"), style = MaterialTheme.typography.labelLarge, color = palette.subtext, modifier = Modifier.weight(1f))
            IconButton(onClick = onRefresh, enabled = !loading) {
                ChatGlyph(
                    ChatIcon.Refresh,
                    tr("Refresh references", "Làm mới tham chiếu"),
                    color = if (loading) palette.subtext.copy(alpha = 0.5f) else palette.subtext,
                    glyphSize = 18.dp,
                )
            }
            IconButton(onClick = onDismiss) { ChatGlyph(ChatIcon.Close, tr("Close reference suggestions", "Đóng gợi ý tham chiếu")) }
        }
        if (loading && matches.isEmpty()) {
            val pulse = rememberSkeletonPulse("refsPickerSkeleton")
            Column(Modifier.fillMaxWidth().padding(vertical = 4.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                repeat(3) { SkeletonListRow(leadingSize = 20.dp, pulseAlpha = pulse.value) }
            }
        }
        if (status.isNotEmpty()) Text(status, Modifier.padding(vertical = 8.dp), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
        if (matches.isEmpty() && !loading && status.isEmpty()) Text(
            if (catalog.entries.isEmpty()) tr("No skills or plugins found for this project.", "Không tìm thấy kỹ năng hoặc plugin nào cho dự án này.")
            else tr("No matching skills or plugins.", "Không có kỹ năng hoặc plugin phù hợp."),
            Modifier.padding(vertical = 12.dp), color = palette.subtext, style = MaterialTheme.typography.bodySmall,
        )
        LazyColumn(Modifier.fillMaxWidth().weight(1f, fill = false).heightIn(max = 160.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            matches.groupBy { it.kind }.forEach { (kind, entries) ->
                item(key = "kind:$kind") {
                    Text(
                        when (kind) {
                            "browser_tab" -> tr("Browser tabs", "Tab trình duyệt")
                            "skill" -> tr("Skills", "Kỹ năng")
                            "plugin" -> tr("Plugins", "Plugin")
                            else -> kind.replaceFirstChar { it.titlecase() }
                        },
                        Modifier.padding(vertical = 6.dp),
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.subtext,
                    )
                }
                items(entries, key = { it.kind + ":" + it.path }) { entry ->
                    val enabled = entry.enabled && (selected.size < 8 || selected.any { it.kind == entry.kind && it.name == entry.name })
                    val kindVi = when (entry.kind) {
                        "browser_tab" -> "tab trình duyệt"
                        "skill" -> "kỹ năng"
                        "plugin" -> "plugin"
                        else -> entry.kind
                    }
                    val selectEntryDesc = tr("Select ${entry.kind} ${entry.name}", "Chọn $kindVi ${entry.name}")
                    Surface(onClick = { onSelect(entry) }, enabled = enabled, color = rowBg, shape = RoundedCornerShape(10.dp), modifier = Modifier.fillMaxWidth().semantics { contentDescription = selectEntryDesc }) {
                        Row(Modifier.padding(horizontal = 4.dp, vertical = 8.dp).heightIn(min = 48.dp), horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                            if (entry.kind == "browser_tab") {
                                BrowserBrandLogo(entry.pluginId.ifBlank { "internal" }, size = 18.dp)
                            } else {
                                val icon = if (entry.kind == "plugin") ChatIcon.Plugin else ChatIcon.Skill
                                CompositionLocalProvider(LocalContentColor provides if (enabled) palette.accent else palette.subtext) { ChatGlyph(icon) }
                            }
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                if (entry.kind == "browser_tab") {
                                    Text(
                                        browserTabDisplayName(entry.title, entry.description, entry.name),
                                        style = MaterialTheme.typography.bodyMedium,
                                        color = if (enabled) palette.text else palette.subtext,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    val sub = compactBrowserTabSubtitle(entry.scope, entry.description)
                                    if (sub.isNotBlank()) {
                                        Text(sub, style = MaterialTheme.typography.bodySmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    }
                                } else {
                                    Text(entry.title, style = MaterialTheme.typography.bodyMedium, color = if (enabled) palette.text else palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    if (entry.description.isNotBlank()) Text(entry.description, style = MaterialTheme.typography.bodySmall, color = palette.subtext, maxLines = 2, overflow = TextOverflow.Ellipsis)
                                    Text(if (!entry.enabled) tr("Disabled on host", "Đã tắt trên máy chủ") else listOf(entry.marker, entry.scope, entry.path).filter { it.isNotBlank() }.joinToString(" · "), style = MaterialTheme.typography.labelSmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        }
                    }
                }
            }
        }
        if (selected.size >= 8) Text(tr("Up to 8 references per prompt. Remove one to add another.", "Tối đa 8 tham chiếu mỗi prompt. Hãy gỡ bớt một mục để thêm mục mới."), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
        if (catalog.issues > 0) Text(tr("${catalog.issues} reference discovery issues on host. Refresh after fixing them.", "Có ${catalog.issues} sự cố phát hiện tham chiếu trên máy chủ. Hãy làm mới sau khi khắc phục."), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
    }
    }
}
