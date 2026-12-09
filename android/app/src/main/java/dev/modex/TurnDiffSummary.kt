package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

internal enum class DiffRowKind { CONTEXT, ADD, DEL, HUNK }

internal data class DiffRow(
    val lineNumber: Int?,
    val kind: DiffRowKind,
    val text: String,
)

internal data class TurnFileDiff(
    val path: String,
    val name: String,
    val added: Int,
    val removed: Int,
    val rawDiff: String,
    val rows: List<DiffRow>,
)

internal data class TurnDiffSummary(
    val key: String,
    val files: List<TurnFileDiff>,
) {
    val totalAdded: Int get() = files.sumOf { it.added }
    val totalRemoved: Int get() = files.sumOf { it.removed }
}

private val hunkHeaderRegex = Regex("""^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@""")

internal fun parseUnifiedDiffRows(diff: String): Triple<Int, Int, List<DiffRow>> {
    if (diff.isBlank()) return Triple(0, 0, emptyList())
    var added = 0
    var removed = 0
    var newLine = 1
    var oldLine = 1
    var seenHunk = false
    val rows = mutableListOf<DiffRow>()
    for (raw in diff.lineSequence()) {
        val line = raw.removeSuffix("\r")
        if (line.startsWith("diff --git ") || line.startsWith("diff -- ") || line.startsWith("index ") ||
            line.startsWith("--- ") || line.startsWith("+++ ") || line.startsWith("\\ No newline")) {
            continue
        }
        val hunk = hunkHeaderRegex.find(line)
        if (hunk != null) {
            seenHunk = true
            oldLine = hunk.groupValues[1].toIntOrNull() ?: 1
            newLine = hunk.groupValues[2].toIntOrNull() ?: 1
            rows += DiffRow(null, DiffRowKind.HUNK, line)
            continue
        }
        when {
            line.startsWith("+") -> {
                added++
                rows += DiffRow(if (seenHunk) newLine++ else newLine++, DiffRowKind.ADD, line)
            }
            line.startsWith("-") -> {
                removed++
                rows += DiffRow(if (seenHunk) oldLine++ else oldLine++, DiffRowKind.DEL, line)
            }
            else -> {
                val n = if (seenHunk) newLine++ else newLine++
                oldLine++
                rows += DiffRow(n, DiffRowKind.CONTEXT, line)
            }
        }
        if (rows.size >= 400) break
    }
    return Triple(added, removed, rows)
}

internal fun summarizeTurnFileChanges(entries: List<ChatEntry>): TurnDiffSummary? {
    val changes = entries.filter { it.role == "file_change" && it.status != "inProgress" }
    if (changes.isEmpty()) return null
    val parsed = mutableListOf<TurnFileDiff>()
    for (entry in changes) {
        val paths = entry.command.lines().map(String::trim).filter(String::isNotBlank)
        val sections = splitMultiFileDiff(entry.text, paths)
        for ((path, diffText) in sections) {
            val (added, removed, rows) = parseUnifiedDiffRows(diffText)
            val cleanName = path.substringAfterLast('/').substringAfterLast('\\').ifBlank { "file" }
            parsed += TurnFileDiff(path, cleanName, added, removed, diffText, rows)
        }
    }
    if (parsed.isEmpty()) return null
    val merged = linkedMapOf<String, TurnFileDiff>()
    for (item in parsed) {
        val prev = merged[item.path]
        merged[item.path] = if (prev == null) item else item.copy(
            added = prev.added + item.added,
            removed = prev.removed + item.removed,
            rawDiff = listOf(prev.rawDiff, item.rawDiff).filter(String::isNotBlank).joinToString("\n"),
            rows = (prev.rows + item.rows).take(400),
        )
    }
    val first = changes.first()
    val stableKey = if (first.id.isNotBlank()) {
        "fc:${first.turnId}/${first.id}"
    } else {
        "fc:${first.turnId}/${first.command.lineSequence().firstOrNull().orEmpty()}"
    }
    return TurnDiffSummary(
        key = stableKey,
        files = merged.values.toList(),
    )
}

private fun splitMultiFileDiff(raw: String, fallbackPaths: List<String>): List<Pair<String, String>> {
    if (raw.contains("diff -- ")) {
        val out = mutableListOf<Pair<String, String>>()
        val lines = raw.lines()
        var currentPath = ""
        val buf = StringBuilder()
        for (line in lines) {
            if (line.startsWith("diff -- ")) {
                if (currentPath.isNotBlank()) out += currentPath to buf.toString().trimEnd()
                currentPath = line.removePrefix("diff -- ").trim()
                buf.clear()
            } else {
                buf.appendLine(line)
            }
        }
        if (currentPath.isNotBlank()) out += currentPath to buf.toString().trimEnd()
        if (out.isNotEmpty()) return out
    }
    if (fallbackPaths.isEmpty()) return if (raw.isNotBlank()) listOf("changes" to raw) else emptyList()
    if (fallbackPaths.size == 1) return listOf(fallbackPaths.single() to raw)
    return fallbackPaths.mapIndexed { idx, path -> path to if (idx == 0) raw else "" }
}

@Composable
internal fun TurnDiffSummaryCard(
    summary: TurnDiffSummary,
    workspace: String = "",
    onOpenFile: ((String) -> Unit)? = null,
    onExpandDiff: () -> Unit = {},
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val context = LocalContext.current
    var expanded by rememberSaveable(summary.key) { mutableStateOf(false) }
    val fileCountLabel = if (summary.files.size == 1) {
        tr("Changed 1 file", "Đã thay đổi 1 tệp")
    } else {
        tr("Changed ${summary.files.size} files", "Đã thay đổi ${summary.files.size} tệp")
    }
    val toggleDesc = if (expanded) {
        tr("Collapse $fileCountLabel", "Thu gọn $fileCountLabel")
    } else {
        tr("Expand $fileCountLabel", "Mở rộng $fileCountLabel")
    }

    Column(Modifier.fillMaxWidth()) {
        Surface(
            onClick = {
                val next = !expanded
                if (next) onExpandDiff()
                expanded = next
            },
            color = palette.base,
            shape = RoundedCornerShape(10.dp),
            modifier = Modifier.fillMaxWidth().semantics {
                contentDescription = toggleDesc
            },
        ) {
            Row(
                Modifier.fillMaxWidth().heightIn(min = 44.dp).padding(horizontal = 4.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(fileCountLabel, style = MaterialTheme.typography.bodyMedium, color = palette.subtext)
                Text("+${summary.totalAdded}", style = MaterialTheme.typography.labelMedium, color = syntax.diffAdd, fontFamily = FontFamily.Monospace)
                Text("-${summary.totalRemoved}", style = MaterialTheme.typography.labelMedium, color = syntax.diffDel, fontFamily = FontFamily.Monospace)
                Spacer(Modifier.weight(1f))
                ChatGlyph(if (expanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight, color = palette.subtext)
            }
        }
        if (expanded) {
            Column(Modifier.fillMaxWidth().padding(top = 4.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                summary.files.forEach { file ->
                    key(file.path) {
                    var fileExpanded by rememberSaveable(summary.key, file.path) { mutableStateOf(summary.files.size == 1) }
                    val displayRel = if (workspace.isNotBlank() && file.path.startsWith(workspace.trimEnd('/') + "/")) {
                        file.path.removePrefix(workspace.trimEnd('/') + "/")
                    } else file.path
                    Surface(
                        color = palette.mantle,
                        shape = RoundedCornerShape(12.dp),
                        border = BorderStroke(1.dp, palette.hairline),
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Column(Modifier.fillMaxWidth()) {
                            Row(
                                Modifier.fillMaxWidth().clickable {
                                    val next = !fileExpanded
                                    if (next) onExpandDiff()
                                    fileExpanded = next
                                }.padding(horizontal = 12.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                ChatGlyph(ChatIcon.File, color = palette.subtext)
                                Column(Modifier.weight(1f)) {
                                    Text(
                                        file.name,
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                        color = palette.text,
                                        textDecoration = if (onOpenFile != null) TextDecoration.Underline else TextDecoration.None,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = if (onOpenFile != null) Modifier.clip(RoundedCornerShape(6.dp)).clickable { onOpenFile(file.path) } else Modifier,
                                    )
                                    if (displayRel != file.name) {
                                        Text(displayRel, style = MaterialTheme.typography.labelSmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                Text("+${file.added}", style = MaterialTheme.typography.labelSmall, color = syntax.diffAdd, fontFamily = FontFamily.Monospace)
                                Text("-${file.removed}", style = MaterialTheme.typography.labelSmall, color = syntax.diffDel, fontFamily = FontFamily.Monospace)
                                if (file.rawDiff.isNotBlank()) {
                                    IconButton(
                                        onClick = { copyMessage(context, file.rawDiff) },
                                        modifier = Modifier.size(32.dp),
                                    ) { ChatGlyph(ChatIcon.Copy, tr("Copy diff", "Sao chép diff"), color = palette.subtext) }
                                }
                                ChatGlyph(if (fileExpanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight, color = palette.subtext)
                            }
                            if (fileExpanded && file.rows.isNotEmpty()) {
                                HorizontalDivider(color = palette.hairline)
                                val diffScroll = rememberScrollState()
                                Column(
                                    Modifier.fillMaxWidth()
                                        .yieldSidebarSwipe(diffScroll)
                                        .horizontalScroll(diffScroll)
                                        .padding(vertical = 6.dp),
                                ) {
                                    file.rows.forEach { row ->
                                        val bg = when (row.kind) {
                                            DiffRowKind.ADD -> palette.diffAddBg
                                            DiffRowKind.DEL -> palette.diffDelBg
                                            DiffRowKind.HUNK -> palette.surface.copy(alpha = 0.5f)
                                            DiffRowKind.CONTEXT -> palette.mantle
                                        }
                                        val fg = when (row.kind) {
                                            DiffRowKind.ADD -> syntax.diffAdd
                                            DiffRowKind.DEL -> syntax.diffDel
                                            DiffRowKind.HUNK -> syntax.diffHunk
                                            DiffRowKind.CONTEXT -> palette.text
                                        }
                                        Row(
                                            Modifier.fillMaxWidth().background(bg).padding(horizontal = 10.dp, vertical = 1.dp),
                                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                                        ) {
                                            Text(
                                                row.lineNumber?.toString()?.padStart(3, ' ') ?: "   ",
                                                fontFamily = FontFamily.Monospace,
                                                style = MaterialTheme.typography.bodySmall,
                                                color = palette.subtext.copy(alpha = 0.7f),
                                            )
                                            Text(
                                                row.text,
                                                fontFamily = FontFamily.Monospace,
                                                style = MaterialTheme.typography.bodySmall,
                                                color = fg,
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
        }
    }
}
