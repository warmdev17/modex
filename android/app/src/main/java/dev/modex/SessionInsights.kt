package dev.modex

import android.content.ClipData
import android.content.ClipboardManager
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import java.text.NumberFormat
import java.util.Locale
import kotlin.math.roundToInt
import kotlinx.coroutines.delay

internal enum class InsightToolCategory(val labelEn: String, val labelVi: String) {
    READ("Read", "Đọc"),
    EDIT("Edit", "Sửa"),
    SHELL("Shell", "Shell"),
    SEARCH("Search", "Tìm"),
    MCP("MCP", "MCP"),
    OTHER("Other", "Khác"),
}

private val insightConversationRoles = setOf("You", "Codex", "plan")
private val insightToolRoles = setOf("command", "web", "file_change")
private const val MAX_SPARK_BARS = 24
private val shellWrapperRegex = Regex("""^(?:(?:/\S*/)?(?:bash|sh|zsh|dash)\s+-[a-z]*c\s+)(['"])(.+)\1$""", RegexOption.DOT_MATCHES_ALL)
private val mcpMarkerRegex = Regex("""(^|[\s._/-])mcp([:._/-]|__|$)""")

private fun unwrapInsightShellCommand(raw: String): String {
    val trimmed = raw.trim()
    val match = shellWrapperRegex.matchEntire(trimmed)
    return (match?.groupValues?.get(2) ?: trimmed).trim()
}

internal fun classifyInsightToolEntry(entry: ChatEntry): InsightToolCategory = when (entry.role) {
    "file_change" -> InsightToolCategory.EDIT
    "web" -> InsightToolCategory.SEARCH
    "command" -> {
        val unwrapped = unwrapInsightShellCommand(entry.command).lowercase(Locale.US)
        val activity = entry.activity.trim().lowercase(Locale.US)
        val firstToken = unwrapped.substringBefore(' ').substringAfterLast('/')
        when {
            mcpMarkerRegex.containsMatchIn(unwrapped) ||
                mcpMarkerRegex.containsMatchIn(activity) ||
                unwrapped.startsWith("call_mcp") ||
                unwrapped.startsWith("read_resource") ||
                unwrapped.startsWith("list_resources") -> InsightToolCategory.MCP
            activity.startsWith("search") ||
                activity.startsWith("find") ||
                activity.startsWith("grep") ||
                firstToken in setOf("rg", "grep", "egrep", "fgrep", "ag", "ack", "find", "fd", "locate", "glob", "search", "code_search", "grep_search", "find_by_name") ||
                unwrapped.startsWith("git grep") -> InsightToolCategory.SEARCH
            activity.startsWith("read ") ||
                activity.startsWith("list files") ||
                activity.startsWith("view ") ||
                firstToken in setOf("cat", "head", "tail", "less", "more", "nl", "bat", "ls", "tree", "stat", "wc", "file", "readlink", "read_file", "view_file", "list_dir") ||
                unwrapped.startsWith("sed -n") ||
                unwrapped.startsWith("git show") ||
                unwrapped.startsWith("git status") ||
                unwrapped.startsWith("git log") ||
                unwrapped.startsWith("git diff") -> InsightToolCategory.READ
            firstToken in setOf("edit", "edit_file", "write_file", "apply_patch", "patch", "replace", "tee", "mv", "rm", "mkdir", "touch", "cp") ||
                unwrapped.startsWith("sed -i") -> InsightToolCategory.EDIT
            unwrapped.isNotEmpty() || activity.isNotEmpty() -> InsightToolCategory.SHELL
            else -> InsightToolCategory.OTHER
        }
    }
    else -> InsightToolCategory.OTHER
}

internal data class SessionInsights(
    val contextUsedTokens: Long? = null,
    val contextWindowTokens: Long? = null,
    val totalTokens: Long? = null,
    val contextUsagePercent: Float? = null,
    val turnCount: Int = 0,
    val messageCount: Int = 0,
    val turnDurationsMs: List<Long> = emptyList(),
    val avgTurnDurationMs: Long? = null,
    val toolSuccessCount: Int = 0,
    val toolFailedCount: Int = 0,
    val toolOtherCount: Int = 0,
    val diffAddedLines: Int = 0,
    val diffDeletedLines: Int = 0,
    val diffFilesCount: Int = 0,
    val toolCategoryCounts: Map<InsightToolCategory, Int> = emptyMap(),
) {
    val totalToolCalls: Int get() = toolSuccessCount + toolFailedCount + toolOtherCount
    val hasDiff: Boolean get() = diffFilesCount > 0 || diffAddedLines > 0 || diffDeletedLines > 0
    val isEmpty: Boolean
        get() = contextUsagePercent == null &&
            turnCount == 0 &&
            messageCount == 0 &&
            turnDurationsMs.isEmpty() &&
            totalToolCalls == 0 &&
            !hasDiff
}

internal fun computeSessionInsights(
    messages: List<ChatEntry>,
    sessionStatus: SessionStatus?,
    turnActivities: TurnActivityIndex = TurnActivityIndex.EMPTY,
): SessionInsights {
    val used = sessionStatus?.contextTokens?.takeIf { it >= 0L }
    val window = sessionStatus?.contextWindow?.takeIf { it > 0L }
    val totalTokens = sessionStatus?.totalTokens?.takeIf { it >= 0L }
    val contextPct = if (used != null && window != null) {
        ((used.toDouble() / window.toDouble()) * 100.0).coerceIn(0.0, 100.0).toFloat()
    } else {
        null
    }

    val resolvedActivities = if (turnActivities.byKey.isNotEmpty() || messages.isEmpty()) {
        turnActivities
    } else {
        extractTurnActivities(messages)
    }

    val bundles = resolvedActivities.byKey.values.toList()
    val turnCount = bundles.size
    val messageCount = messages.count { it.role in insightConversationRoles }

    val turnDurations = bundles.mapNotNull { bundle ->
        val promptDur = bundle.promptEntry?.durationMs?.takeIf { it > 0L }
        if (promptDur != null) {
            promptDur
        } else {
            val stepDurs = bundle.steps.mapNotNull { it.durationMs?.takeIf { d -> d > 0L } }
            if (stepDurs.isNotEmpty()) stepDurs.sum() else null
        }
    }
    val avgDuration = if (turnDurations.isEmpty()) null else turnDurations.sum() / turnDurations.size

    val toolEntries = messages.filter { it.role in insightToolRoles }.ifEmpty {
        bundles.flatMap { bundle -> bundle.steps.map { it.entry } }.filter { it.role in insightToolRoles }
    }
    var toolSuccess = 0
    var toolFailed = 0
    var toolOther = 0
    val rawCategories = LinkedHashMap<InsightToolCategory, Int>()
    for (entry in toolEntries) {
        when {
            isWorkEntryFailed(entry) -> toolFailed++
            entry.status == "completed" -> toolSuccess++
            else -> toolOther++
        }
        val cat = classifyInsightToolEntry(entry)
        rawCategories[cat] = (rawCategories[cat] ?: 0) + 1
    }
    val orderedCategories = linkedMapOf<InsightToolCategory, Int>()
    for (cat in InsightToolCategory.entries) {
        val count = rawCategories[cat] ?: 0
        if (count > 0) orderedCategories[cat] = count
    }

    val fileEntries = messages.filter { it.role == "file_change" && it.status != "inProgress" }.ifEmpty {
        bundles.flatMap { bundle -> bundle.steps.map { it.entry } }
            .filter { it.role == "file_change" && it.status != "inProgress" }
    }
    val diffSummary = summarizeTurnFileChanges(fileEntries)

    return SessionInsights(
        contextUsedTokens = used,
        contextWindowTokens = window,
        totalTokens = totalTokens,
        contextUsagePercent = contextPct,
        turnCount = turnCount,
        messageCount = messageCount,
        turnDurationsMs = turnDurations,
        avgTurnDurationMs = avgDuration,
        toolSuccessCount = toolSuccess,
        toolFailedCount = toolFailed,
        toolOtherCount = toolOther,
        diffAddedLines = diffSummary?.totalAdded ?: 0,
        diffDeletedLines = diffSummary?.totalRemoved ?: 0,
        diffFilesCount = diffSummary?.files?.size ?: 0,
        toolCategoryCounts = orderedCategories,
    )
}

internal fun formatSessionInsightsMarkdown(insights: SessionInsights): String {
    if (insights.isEmpty) {
        return "## Session insights\n\nNo activity metrics recorded yet for this session."
    }
    val numberFmt = NumberFormat.getIntegerInstance(Locale.US)
    return buildString {
        appendLine("## Session insights")
        appendLine()
        val pctInt = insights.contextUsagePercent?.roundToInt()
        val contextLine = if (pctInt != null && insights.contextUsedTokens != null && insights.contextWindowTokens != null) {
            "$pctInt% (${numberFmt.format(insights.contextUsedTokens)} / ${numberFmt.format(insights.contextWindowTokens)})"
        } else {
            "Unavailable"
        }
        appendLine("- **Context:** $contextLine")
        insights.totalTokens?.let { total ->
            appendLine("- **Total tokens:** ${formatCompactTokenCount(total)}")
        }
        val turnTail = insights.avgTurnDurationMs?.let { "avg ${formatWorkDuration(it)}" }
            ?: "${insights.messageCount} messages"
        appendLine("- **Turns:** ${insights.turnCount} ($turnTail)")
        appendLine("- **Tools:** ${insights.totalToolCalls} (${insights.toolSuccessCount} ok, ${insights.toolFailedCount} failed, ${insights.toolOtherCount} other)")
        if (insights.toolCategoryCounts.isNotEmpty()) {
            val breakdown = InsightToolCategory.entries.mapNotNull { cat ->
                val count = insights.toolCategoryCounts[cat] ?: 0
                if (count > 0) "${cat.labelEn}: $count" else null
            }.joinToString(", ")
            if (breakdown.isNotEmpty()) {
                appendLine("- **Tool categories:** $breakdown")
            }
        }
        val filesLabel = if (insights.diffFilesCount == 1) "1 file" else "${insights.diffFilesCount} files"
        appendLine("- **Diff:** $filesLabel (+${insights.diffAddedLines} -${insights.diffDeletedLines})")
        insights.turnDurationsMs.maxOrNull()?.let { maxDur ->
            appendLine("- **Max turn duration:** ${formatWorkDuration(maxDur)}")
        }
    }.trimEnd()
}

private fun formatCompactTokenCount(tokens: Long): String {
    return when {
        tokens >= 1_000_000L -> String.format(Locale.US, "%.1fM", tokens / 1_000_000.0)
        tokens >= 10_000L -> String.format(Locale.US, "%.0fk", tokens / 1_000.0)
        tokens >= 1_000L -> String.format(Locale.US, "%.1fk", tokens / 1_000.0)
        else -> tokens.toString()
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun SessionInsightsCard(
    insights: SessionInsights,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val context = LocalContext.current
    val cardBase = if (palette.isDark) palette.surface else palette.mantle
    val tileBg = if (palette.isDark) palette.mantle.copy(alpha = 0.65f) else palette.base.copy(alpha = 0.72f)
    val trackColor = controlTrackColor(palette)
    val border = softHairline(palette)
    var copiedSummary by remember(insights) { mutableStateOf(false) }

    LaunchedEffect(copiedSummary) {
        if (copiedSummary) {
            delay(1500)
            copiedSummary = false
        }
    }

    ModexGlassCard(
        shape = RoundedCornerShape(16.dp),
        baseColor = cardBase,
        modifier = modifier.fillMaxWidth(),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text(
                    tr("Session insights", "Thống kê phiên"),
                    style = MaterialTheme.typography.titleSmall,
                    color = palette.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                insights.totalTokens?.let { total ->
                    Text(
                        tr("${formatCompactTokenCount(total)} tok", "${formatCompactTokenCount(total)} tok"),
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = FontFamily.Monospace,
                        color = palette.subtext,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }

            if (insights.isEmpty) {
                Text(
                    tr(
                        "No activity metrics recorded yet for this session.",
                        "Chưa có số liệu hoạt động cho phiên này.",
                    ),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
                return@Column
            }

            // Context usage bar
            val pct = insights.contextUsagePercent
            val pctInt = pct?.roundToInt()
            val barColor = when {
                pct == null -> palette.overlay
                pct >= 90f -> palette.danger
                pct >= 70f -> palette.warning
                else -> palette.accent
            }
            val numberFmt = NumberFormat.getIntegerInstance(Locale.US)
            val contextDetail = if (insights.contextUsedTokens != null && insights.contextWindowTokens != null) {
                "${numberFmt.format(insights.contextUsedTokens)} / ${numberFmt.format(insights.contextWindowTokens)}"
            } else {
                tr("Unavailable", "Chưa có")
            }
            val contextDesc = if (pctInt != null) {
                tr("Context usage $pctInt percent", "Ngữ cảnh đã dùng $pctInt phần trăm")
            } else {
                tr("Context usage unavailable", "Chưa có thông tin ngữ cảnh")
            }
            Column(verticalArrangement = Arrangement.spacedBy(5.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(
                        tr("Context used", "Ngữ cảnh đã dùng"),
                        style = MaterialTheme.typography.labelMedium,
                        color = palette.subtext,
                    )
                    Text(
                        if (pctInt != null) "$pctInt% · $contextDetail" else contextDetail,
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = FontFamily.Monospace,
                        color = if (pctInt != null) barColor else palette.subtext,
                        maxLines = 1,
                        softWrap = false,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Canvas(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(8.dp)
                        .clip(CircleShape)
                        .semantics { contentDescription = contextDesc },
                ) {
                    val corner = CornerRadius(size.height / 2f, size.height / 2f)
                    drawRoundRect(color = trackColor, size = size, cornerRadius = corner)
                    if (pct != null && pct > 0f) {
                        val frac = (pct / 100f).coerceIn(0f, 1f)
                        val fillW = (size.width * frac).coerceAtLeast(size.height)
                        drawRoundRect(
                            color = barColor,
                            size = Size(fillW.coerceAtMost(size.width), size.height),
                            cornerRadius = corner,
                        )
                    }
                }
            }

            // KPI row
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                InsightKpiTile(
                    label = tr("Turns", "Lượt"),
                    value = insights.turnCount.toString(),
                    sublabel = insights.avgTurnDurationMs?.let {
                        tr("avg ${formatWorkDuration(it)}", "TB ${formatWorkDuration(it)}")
                    } ?: tr("${insights.messageCount} msgs", "${insights.messageCount} tin"),
                    subColor = palette.subtext,
                    background = tileBg,
                    borderColor = border,
                    modifier = Modifier.weight(1f),
                )
                InsightKpiTile(
                    label = tr("Tools", "Công cụ"),
                    value = insights.totalToolCalls.toString(),
                    sublabel = if (insights.toolFailedCount > 0) {
                        tr("${insights.toolFailedCount} failed", "${insights.toolFailedCount} lỗi")
                    } else {
                        tr("${insights.toolSuccessCount} ok", "${insights.toolSuccessCount} đạt")
                    },
                    subColor = if (insights.toolFailedCount > 0) palette.danger else palette.success,
                    background = tileBg,
                    borderColor = border,
                    modifier = Modifier.weight(1f),
                )
                InsightKpiTile(
                    label = tr("Diff", "Thay đổi"),
                    value = if (insights.diffFilesCount == 1) {
                        tr("1 file", "1 tệp")
                    } else {
                        tr("${insights.diffFilesCount} files", "${insights.diffFilesCount} tệp")
                    },
                    sublabel = "+${insights.diffAddedLines} -${insights.diffDeletedLines}",
                    subColor = when {
                        insights.diffAddedLines > 0 && insights.diffDeletedLines == 0 -> syntax.diffAdd
                        insights.diffDeletedLines > insights.diffAddedLines -> syntax.diffDel
                        else -> palette.subtext
                    },
                    subMonospace = true,
                    background = tileBg,
                    borderColor = border,
                    modifier = Modifier.weight(1f),
                )
            }

            // Tool outcome stacked bar
            if (insights.totalToolCalls > 0) {
                val total = insights.totalToolCalls.toFloat()
                val okColor = palette.success
                val failColor = palette.danger
                val otherColor = palette.overlay
                val toolsDesc = tr(
                    "Tool outcomes: ${insights.toolSuccessCount} succeeded, ${insights.toolFailedCount} failed, ${insights.toolOtherCount} other",
                    "Kết quả công cụ: ${insights.toolSuccessCount} thành công, ${insights.toolFailedCount} lỗi, ${insights.toolOtherCount} khác",
                )
                Column(verticalArrangement = Arrangement.spacedBy(5.dp)) {
                    Canvas(
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(6.dp)
                            .clip(CircleShape)
                            .semantics { contentDescription = toolsDesc },
                    ) {
                        drawRect(color = trackColor, size = size)
                        var x = 0f
                        val okW = size.width * (insights.toolSuccessCount / total)
                        val failW = size.width * (insights.toolFailedCount / total)
                        val otherW = (size.width - okW - failW).coerceAtLeast(0f)
                        if (okW > 0f) {
                            drawRect(color = okColor, topLeft = Offset(x, 0f), size = Size(okW, size.height))
                            x += okW
                        }
                        if (failW > 0f) {
                            drawRect(color = failColor, topLeft = Offset(x, 0f), size = Size(failW, size.height))
                            x += failW
                        }
                        if (otherW > 0f) {
                            drawRect(color = otherColor, topLeft = Offset(x, 0f), size = Size(otherW, size.height))
                        }
                    }
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        InsightLegendDot(
                            color = okColor,
                            label = tr("Done ${insights.toolSuccessCount}", "Đạt ${insights.toolSuccessCount}"),
                        )
                        if (insights.toolFailedCount > 0) {
                            InsightLegendDot(
                                color = failColor,
                                label = tr("Failed ${insights.toolFailedCount}", "Lỗi ${insights.toolFailedCount}"),
                            )
                        }
                        if (insights.toolOtherCount > 0) {
                            InsightLegendDot(
                                color = otherColor,
                                label = tr("Other ${insights.toolOtherCount}", "Khác ${insights.toolOtherCount}"),
                            )
                        }
                    }
                }
            }

            // Tool category breakdown bar & chips
            val categoryTotal = insights.toolCategoryCounts.values.sum()
            if (categoryTotal > 0) {
                val categoryOrder = InsightToolCategory.entries.filter { (insights.toolCategoryCounts[it] ?: 0) > 0 }
                val categoryColor: (InsightToolCategory) -> Color = { cat ->
                    when (cat) {
                        InsightToolCategory.READ -> palette.accent
                        InsightToolCategory.EDIT -> syntax.diffAdd
                        InsightToolCategory.SHELL -> palette.warning
                        InsightToolCategory.SEARCH -> palette.planAccent
                        InsightToolCategory.MCP -> syntax.keyword
                        InsightToolCategory.OTHER -> palette.overlay
                    }
                }
                val appLang = LocalAppLanguage.current
                val breakdownDesc = categoryOrder.joinToString(", ") { cat ->
                    "${trNow(cat.labelEn, cat.labelVi, appLang)} ${insights.toolCategoryCounts[cat] ?: 0}"
                }
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        tr("Tool breakdown", "Phân loại công cụ"),
                        style = MaterialTheme.typography.labelMedium,
                        color = palette.subtext,
                    )
                    Canvas(
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(6.dp)
                            .clip(CircleShape)
                            .semantics { contentDescription = breakdownDesc },
                    ) {
                        drawRect(color = trackColor, size = size)
                        var x = 0f
                        categoryOrder.forEachIndexed { idx, cat ->
                            val count = insights.toolCategoryCounts[cat] ?: 0
                            val segW = if (idx == categoryOrder.lastIndex) {
                                (size.width - x).coerceAtLeast(0f)
                            } else {
                                size.width * (count.toFloat() / categoryTotal.toFloat())
                            }
                            if (segW > 0f) {
                                drawRect(color = categoryColor(cat), topLeft = Offset(x, 0f), size = Size(segW, size.height))
                                x += segW
                            }
                        }
                    }
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        categoryOrder.forEach { cat ->
                            val count = insights.toolCategoryCounts[cat] ?: 0
                            InsightCategoryChip(
                                color = categoryColor(cat),
                                label = "${tr(cat.labelEn, cat.labelVi)} $count",
                                background = tileBg,
                                borderColor = border,
                            )
                        }
                    }
                }
            }

            // Turn duration spark-bars
            if (insights.turnDurationsMs.isNotEmpty()) {
                HorizontalDivider(thickness = 0.5.dp, color = border)
                val series = insights.turnDurationsMs.takeLast(MAX_SPARK_BARS)
                val maxDur = series.maxOrNull()?.coerceAtLeast(1L) ?: 1L
                val sparkDesc = tr(
                    "Recent ${series.size} turn durations, max ${formatWorkDuration(maxDur)}",
                    "${series.size} lượt gần nhất, lâu nhất ${formatWorkDuration(maxDur)}",
                )
                val barLatest = palette.accent
                val barOlder = palette.accent.copy(alpha = if (palette.isDark) 0.45f else 0.38f)
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Text(
                            if (series.size == 1) {
                                tr("Turn duration", "Thời lượng lượt")
                            } else {
                                tr("Last ${series.size} turns", "${series.size} lượt gần nhất")
                            },
                            style = MaterialTheme.typography.labelMedium,
                            color = palette.subtext,
                        )
                        Text(
                            tr("max ${formatWorkDuration(maxDur)}", "tối đa ${formatWorkDuration(maxDur)}"),
                            style = MaterialTheme.typography.labelSmall,
                            fontFamily = FontFamily.Monospace,
                            color = palette.subtext,
                        )
                    }
                    Canvas(
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(44.dp)
                            .semantics { contentDescription = sparkDesc },
                    ) {
                        val count = series.size
                        val gap = 3.dp.toPx()
                        val rawBarW = (size.width - gap * (count - 1)) / count.toFloat()
                        val barW = rawBarW.coerceAtLeast(2.dp.toPx()).coerceAtMost(18.dp.toPx())
                        val totalW = barW * count + gap * (count - 1)
                        val startX = (size.width - totalW).coerceAtLeast(0f)
                        val minBarH = 3.dp.toPx()
                        series.forEachIndexed { idx, dur ->
                            val frac = (dur.toFloat() / maxDur.toFloat()).coerceIn(0f, 1f)
                            val barH = (size.height * frac).coerceAtLeast(minBarH)
                            val left = startX + idx * (barW + gap)
                            val top = size.height - barH
                            val radius = (barW / 2f).coerceAtMost(3.dp.toPx())
                            drawRoundRect(
                                color = if (idx == count - 1) barLatest else barOlder,
                                topLeft = Offset(left, top),
                                size = Size(barW, barH),
                                cornerRadius = CornerRadius(radius, radius),
                            )
                        }
                    }
                }
            }

            // Copy Markdown summary footer (fixed min width for Zero-Layout-Shift)
            HorizontalDivider(thickness = 0.5.dp, color = border)
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.End,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                OutlinedButton(
                    onClick = {
                        val markdown = formatSessionInsightsMarkdown(insights)
                        val copied = runCatching {
                            val clip = context.getSystemService(ClipboardManager::class.java) ?: return@runCatching false
                            clip.setPrimaryClip(ClipData.newPlainText("Session insights", markdown))
                            true
                        }.getOrDefault(false)
                        if (copied) copiedSummary = true
                    },
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 0.dp),
                    modifier = Modifier.heightIn(min = 48.dp).widthIn(min = 148.dp),
                ) {
                    ChatGlyph(
                        if (copiedSummary) ChatIcon.Check else ChatIcon.Copy,
                        color = if (copiedSummary) palette.success else palette.accent,
                        glyphSize = 15.dp,
                    )
                    Spacer(Modifier.width(6.dp))
                    Text(
                        if (copiedSummary) tr("Copied", "Đã sao chép") else tr("Copy summary", "Chép tóm tắt"),
                        style = MaterialTheme.typography.labelMedium,
                        color = if (copiedSummary) palette.success else palette.text,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }
        }
    }
}

@Composable
private fun InsightCategoryChip(
    color: Color,
    label: String,
    background: Color,
    borderColor: Color,
) {
    val palette = LocalModexPalette.current
    Row(
        modifier = Modifier
            .clip(CircleShape)
            .background(background, CircleShape)
            .border(0.5.dp, borderColor, CircleShape)
            .padding(horizontal = 8.dp, vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        Box(
            modifier = Modifier
                .size(6.dp)
                .clip(CircleShape)
                .background(color, CircleShape),
        )
        Text(
            label,
            style = MaterialTheme.typography.labelSmall,
            color = palette.text,
            maxLines = 1,
            softWrap = false,
        )
    }
}

@Composable
private fun InsightKpiTile(
    label: String,
    value: String,
    sublabel: String,
    subColor: Color,
    background: Color,
    borderColor: Color,
    modifier: Modifier = Modifier,
    subMonospace: Boolean = false,
) {
    val palette = LocalModexPalette.current
    Column(
        modifier = modifier
            .heightIn(min = 66.dp)
            .clip(RoundedCornerShape(12.dp))
            .background(background, RoundedCornerShape(12.dp))
            .border(0.5.dp, borderColor, RoundedCornerShape(12.dp))
            .padding(horizontal = 10.dp, vertical = 8.dp),
        verticalArrangement = Arrangement.spacedBy(2.dp),
    ) {
        Text(
            label,
            style = MaterialTheme.typography.labelSmall,
            color = palette.subtext,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            value,
            style = MaterialTheme.typography.titleSmall,
            fontWeight = FontWeight.SemiBold,
            color = palette.text,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            sublabel,
            style = MaterialTheme.typography.labelSmall,
            fontFamily = if (subMonospace) FontFamily.Monospace else FontFamily.Default,
            color = subColor,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
private fun InsightLegendDot(color: Color, label: String) {
    val palette = LocalModexPalette.current
    Row(
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        Box(
            modifier = Modifier
                .size(6.dp)
                .clip(CircleShape)
                .background(color, CircleShape),
        )
        Text(
            label,
            style = MaterialTheme.typography.labelSmall,
            color = palette.subtext,
            maxLines = 1,
            softWrap = false,
        )
    }
}
