package dev.modex

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

internal const val DEFAULT_GLOBAL_SEARCH_MAX_HITS_PER_THREAD = 5
internal const val DEFAULT_GLOBAL_SEARCH_MAX_TOTAL_HITS = 100
internal const val DEFAULT_GLOBAL_SEARCH_SNIPPET_CHARS = 140

internal data class GlobalSearchThread(
    val id: String,
    val title: String,
    val projectId: String = "",
)

internal data class GlobalSearchHit(
    val threadId: String,
    val threadTitle: String,
    val projectName: String,
    val messageId: String,
    val role: String,
    val snippet: String,
    val matchCount: Int,
    val matchedInTitle: Boolean,
)

private val conversationSearchRoles = setOf("You", "Codex", "plan")

private val whitespaceCollapseRegex = Regex("\\s+")

internal fun collapseSearchWhitespace(raw: String): String =
    raw.trim().replace(whitespaceCollapseRegex, " ")

private fun adjustWindowStart(text: String, index: Int): Int {
    var pos = index.coerceIn(0, text.length)
    while (pos > 0 && Character.isLowSurrogate(text[pos])) {
        pos--
    }
    while (pos > 0 && text[pos] in '\u0300'..'\u036f') {
        pos--
        while (pos > 0 && Character.isLowSurrogate(text[pos])) {
            pos--
        }
    }
    return pos
}

private fun adjustWindowEnd(text: String, index: Int): Int {
    var pos = index.coerceIn(0, text.length)
    while (pos < text.length && Character.isLowSurrogate(text[pos])) {
        pos++
    }
    while (pos < text.length && text[pos] in '\u0300'..'\u036f') {
        pos++
    }
    if (pos > 0 && pos == text.length && Character.isHighSurrogate(text[pos - 1])) {
        pos--
    }
    return pos
}

internal fun buildGlobalSearchSnippet(
    rawText: String,
    query: String,
    maxChars: Int = DEFAULT_GLOBAL_SEARCH_SNIPPET_CHARS,
): String {
    val collapsed = collapseSearchWhitespace(rawText)
    if (collapsed.isEmpty()) return ""
    val safeMax = maxChars.coerceAtLeast(16)
    if (collapsed.length <= safeMax) return collapsed

    val firstRange = findNormalizedMatchRanges(collapsed, query).firstOrNull()
    if (firstRange == null) {
        val cut = adjustWindowEnd(collapsed, (safeMax - 1).coerceAtLeast(1))
        return collapsed.substring(0, cut).trimEnd() + "…"
    }

    val matchStart = firstRange.first.coerceIn(0, collapsed.length)
    val matchEnd = (firstRange.last + 1).coerceIn(matchStart, collapsed.length)
    val leadContext = ((safeMax - (matchEnd - matchStart)).coerceAtLeast(0) / 3).coerceAtMost(44)
    var start = (matchStart - leadContext).coerceAtLeast(0)
    var end = (start + safeMax).coerceAtMost(collapsed.length)
    if (end - start < safeMax && start > 0) {
        start = (end - safeMax).coerceAtLeast(0)
    }

    // Snap left boundary forward to a space when it stays well before the match.
    if (start > 0) {
        val nextSpace = collapsed.indexOf(' ', start)
        if (nextSpace in (start + 1) until (matchStart - 4).coerceAtLeast(start + 1) && nextSpace - start <= 14) {
            start = nextSpace + 1
        }
    }
    start = adjustWindowStart(collapsed, start)
    if (start > matchStart) {
        start = adjustWindowStart(collapsed, matchStart)
    }
    end = adjustWindowEnd(collapsed, end.coerceAtLeast(matchEnd))
    if (end < matchEnd) {
        end = adjustWindowEnd(collapsed, matchEnd)
    }

    val prefix = if (start > 0) "…" else ""
    val suffix = if (end < collapsed.length) "…" else ""
    val body = collapsed.substring(start, end).trim()
    return "$prefix$body$suffix"
}

private data class RankedGlobalHit(
    val hit: GlobalSearchHit,
    val threadOrder: Int,
    val messageOrder: Int,
    val isConversationMessage: Boolean,
    val isTitleOrProjectOnly: Boolean,
)

/**
 * Searches across cached session titles, project names, and messages using Modex's NFC/NFD
 * and Vietnamese tone-order normalizer from [TranscriptSearch.kt].
 */
internal fun searchAcrossSessions(
    query: String,
    threads: List<GlobalSearchThread>,
    messagesByThread: Map<String, List<ChatEntry>>,
    projectNameById: Map<String, String> = emptyMap(),
    maxHitsPerThread: Int = DEFAULT_GLOBAL_SEARCH_MAX_HITS_PER_THREAD,
    maxTotalHits: Int = DEFAULT_GLOBAL_SEARCH_MAX_TOTAL_HITS,
): List<GlobalSearchHit> {
    val needle = query.trim()
    if (needle.isEmpty() || threads.isEmpty() || maxHitsPerThread <= 0 || maxTotalHits <= 0) {
        return emptyList()
    }

    val perThreadBest = ArrayList<Pair<Int, List<RankedGlobalHit>>>()
    threads.forEachIndexed { threadIdx, thread ->
        val threadId = thread.id.trim()
        if (threadId.isEmpty()) return@forEachIndexed
        val threadTitle = thread.title.trim().ifBlank { threadId.take(8) }
        val projectName = projectNameById[thread.projectId]?.trim().orEmpty()
        val titleMatchCount = findNormalizedMatchRanges(threadTitle, needle).size
        val projectMatchCount = if (projectName.isNotEmpty()) {
            findNormalizedMatchRanges(projectName, needle).size
        } else {
            0
        }
        val matchedInTitle = titleMatchCount > 0

        val messages = messagesByThread[threadId].orEmpty()
        val messageHits = ArrayList<RankedGlobalHit>()
        messages.forEachIndexed { msgIdx, entry ->
            if (entry.role == "agent_activity") return@forEachIndexed
            val textRanges = findNormalizedMatchRanges(entry.text, needle)
            val cmdRanges = findNormalizedMatchRanges(entry.command, needle)
            val actRanges = findNormalizedMatchRanges(entry.activity, needle)
            val totalMatches = textRanges.size + cmdRanges.size + actRanges.size
            if (totalMatches == 0) return@forEachIndexed
            val snippetSource = when {
                textRanges.isNotEmpty() -> entry.text
                cmdRanges.isNotEmpty() -> entry.command
                else -> entry.activity
            }
            messageHits += RankedGlobalHit(
                hit = GlobalSearchHit(
                    threadId = threadId,
                    threadTitle = threadTitle,
                    projectName = projectName,
                    messageId = entry.id,
                    role = entry.role,
                    snippet = buildGlobalSearchSnippet(snippetSource, needle),
                    matchCount = totalMatches + titleMatchCount,
                    matchedInTitle = matchedInTitle,
                ),
                threadOrder = threadIdx,
                messageOrder = msgIdx,
                isConversationMessage = entry.role in conversationSearchRoles,
                isTitleOrProjectOnly = false,
            )
        }

        if (messageHits.isNotEmpty()) {
            val ranked = messageHits
                .sortedWith(
                    compareByDescending<RankedGlobalHit> { it.hit.matchCount }
                        .thenByDescending { it.isConversationMessage }
                        .thenByDescending { it.messageOrder },
                )
                .take(maxHitsPerThread)
            perThreadBest += threadIdx to ranked
        } else if (matchedInTitle || projectMatchCount > 0) {
            perThreadBest += threadIdx to listOf(
                RankedGlobalHit(
                    hit = GlobalSearchHit(
                        threadId = threadId,
                        threadTitle = threadTitle,
                        projectName = projectName,
                        messageId = "",
                        role = "",
                        snippet = "",
                        matchCount = titleMatchCount + projectMatchCount,
                        matchedInTitle = matchedInTitle,
                    ),
                    threadOrder = threadIdx,
                    messageOrder = -1,
                    isConversationMessage = false,
                    isTitleOrProjectOnly = true,
                ),
            )
        }
    }

    if (perThreadBest.isEmpty()) return emptyList()

    val orderedThreads = perThreadBest.sortedWith(
        compareByDescending<Pair<Int, List<RankedGlobalHit>>> { pair ->
            pair.second.first().hit.matchedInTitle
        }.thenByDescending { pair ->
            pair.second.maxOf { it.hit.matchCount }
        }.thenBy { pair ->
            pair.second.first().isTitleOrProjectOnly
        }.thenByDescending { pair ->
            pair.second.any { it.isConversationMessage }
        }.thenBy { pair ->
            pair.first
        },
    )

    val out = ArrayList<GlobalSearchHit>(minOf(maxTotalHits, orderedThreads.sumOf { it.second.size }))
    for ((_, group) in orderedThreads) {
        for (item in group) {
            out += item.hit
            if (out.size >= maxTotalHits) return out
        }
    }
    return out
}

internal fun chatRoleDisplayLabel(
    role: String,
    lang: ResolvedLanguage = ModexI18n.current(),
): String = when (role) {
    "You", "user" -> trNow("You", "Bạn", lang)
    "Codex", "assistant" -> trNow("Assistant", "Trợ lý", lang)
    "plan" -> trNow("Plan", "Kế hoạch", lang)
    "command" -> trNow("Command", "Lệnh", lang)
    "file_change" -> trNow("File edit", "Sửa tệp", lang)
    "web" -> trNow("Web", "Web", lang)
    "reasoning" -> trNow("Thought", "Suy nghĩ", lang)
    else -> role
}

@Composable
internal fun GlobalSearchSheet(
    query: String,
    onQueryChange: (String) -> Unit,
    threads: List<GlobalSearchThread>,
    messagesByThread: Map<String, List<ChatEntry>>,
    projectNameById: Map<String, String> = emptyMap(),
    onOpenHit: (GlobalSearchHit) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val lang = LocalAppLanguage.current
    val hits = remember(query, threads, messagesByThread, projectNameById) {
        searchAcrossSessions(
            query = query,
            threads = threads,
            messagesByThread = messagesByThread,
            projectNameById = projectNameById,
        )
    }
    val grouped = remember(hits) { hits.groupBy { it.threadId }.entries.toList() }
    val hlStyle = remember(palette) { searchHighlightSpanStyle(palette, isActiveMatch = true) }
    val trimmedQuery = query.trim()

    ModexBottomSheet(
        title = tr("Search chats", "Tìm trong các đoạn chat"),
        onDismiss = onDismiss,
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            ModexTextField(
                label = tr("Search chats", "Tìm trong các đoạn chat"),
                value = query,
                onValueChange = onQueryChange,
                placeholder = tr("Search titles & cached messages…", "Tìm tiêu đề & tin nhắn đã lưu…"),
                singleLine = true,
                showLabel = false,
                modifier = Modifier.weight(1f),
            )
            // Keep slot mounted so clearing/typing never shifts the input horizontally.
            Box(
                modifier = Modifier
                    .size(48.dp)
                    .alpha(if (query.isNotEmpty()) 1f else 0f),
                contentAlignment = Alignment.Center,
            ) {
                IconButton(
                    onClick = { onQueryChange("") },
                    enabled = query.isNotEmpty(),
                    modifier = Modifier.size(48.dp),
                ) {
                    ChatGlyph(
                        ChatIcon.Close,
                        description = tr("Clear search", "Xóa tìm kiếm"),
                        color = palette.subtext,
                        glyphSize = 18.dp,
                    )
                }
            }
        }

        // Reserved status slot avoids vertical reflow between empty/result states.
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 20.dp)
                .padding(horizontal = 4.dp),
            contentAlignment = Alignment.CenterStart,
        ) {
            val statusText = when {
                trimmedQuery.isEmpty() -> tr(
                    "Searches titles and messages cached on this phone",
                    "Tìm tiêu đề và tin nhắn đã lưu trên điện thoại",
                )
                hits.isEmpty() -> tr("0 matches", "0 kết quả")
                grouped.size == 1 -> tr(
                    "${hits.size} result in 1 chat",
                    "${hits.size} kết quả trong 1 đoạn chat",
                )
                else -> tr(
                    "${hits.size} results in ${grouped.size} chats",
                    "${hits.size} kết quả trong ${grouped.size} đoạn chat",
                )
            }
            Text(
                statusText,
                style = MaterialTheme.typography.labelSmall,
                color = if (trimmedQuery.isNotEmpty() && hits.isEmpty()) palette.danger else palette.subtext,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }

        when {
            trimmedQuery.isEmpty() -> {
                ModexGlassCard(
                    shape = RoundedCornerShape(16.dp),
                    baseColor = if (palette.isDark) palette.surface else palette.mantle,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(16.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        ChatGlyph(ChatIcon.Search, color = palette.subtext, glyphSize = 20.dp)
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                tr("Find any conversation", "Tìm nhanh mọi hội thoại"),
                                style = MaterialTheme.typography.titleSmall,
                                color = palette.text,
                            )
                            Text(
                                tr(
                                    "Type a keyword to jump across sessions. Supports Vietnamese tone variants.",
                                    "Nhập từ khóa để nhảy giữa các phiên. Hỗ trợ bỏ dấu tiếng Việt linh hoạt.",
                                ),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                        }
                    }
                }
            }
            hits.isEmpty() -> {
                ModexGlassCard(
                    shape = RoundedCornerShape(16.dp),
                    baseColor = if (palette.isDark) palette.surface else palette.mantle,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(16.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        ChatGlyph(ChatIcon.Search, color = palette.overlay, glyphSize = 20.dp)
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                tr("No matching chats", "Không tìm thấy đoạn chat phù hợp"),
                                style = MaterialTheme.typography.titleSmall,
                                color = palette.text,
                            )
                            Text(
                                tr(
                                    "Try a shorter keyword or open a session to cache its messages.",
                                    "Thử từ khóa ngắn hơn hoặc mở phiên chat để lưu tin nhắn về máy.",
                                ),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                        }
                    }
                }
            }
            else -> {
                LazyColumn(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = 420.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                    contentPadding = PaddingValues(bottom = 4.dp),
                ) {
                    items(grouped, key = { it.key }) { (_, threadHits) ->
                        val head = threadHits.first()
                        val messageHits = threadHits.filter { it.messageId.isNotEmpty() || it.snippet.isNotEmpty() }
                        val headerTitle = remember(head.threadTitle, trimmedQuery, hlStyle) {
                            highlightPlainText(head.threadTitle, trimmedQuery, hlStyle)
                        }
                        val headerProject = remember(head.projectName, trimmedQuery, hlStyle) {
                            if (head.projectName.isNotEmpty()) {
                                highlightPlainText(head.projectName, trimmedQuery, hlStyle)
                            } else {
                                null
                            }
                        }
                        ModexGlassCard(
                            shape = RoundedCornerShape(16.dp),
                            baseColor = if (palette.isDark) palette.surface else palette.mantle,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Column(modifier = Modifier.fillMaxWidth()) {
                                val headerInteraction = remember { MutableInteractionSource() }
                                val headerPressed by headerInteraction.collectModexPressedAsState()
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .heightIn(min = 50.dp)
                                        .background(
                                            if (headerPressed) palette.overlay.copy(alpha = 0.22f) else Color.Transparent,
                                        )
                                        .clickable(
                                            interactionSource = headerInteraction,
                                            indication = null,
                                            role = Role.Button,
                                            onClick = { onOpenHit(head) },
                                        )
                                        .padding(horizontal = 14.dp, vertical = 10.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Column(
                                        modifier = Modifier.weight(1f),
                                        verticalArrangement = Arrangement.spacedBy(2.dp),
                                    ) {
                                        Text(
                                            headerTitle,
                                            style = MaterialTheme.typography.titleSmall,
                                            color = palette.text,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                        if (headerProject != null) {
                                            Text(
                                                headerProject,
                                                style = MaterialTheme.typography.labelSmall,
                                                color = palette.subtext,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                        }
                                    }
                                    Box(
                                        modifier = Modifier
                                            .clip(CircleShape)
                                            .background(palette.accent.copy(alpha = if (palette.isDark) 0.16f else 0.12f))
                                            .padding(horizontal = 8.dp, vertical = 3.dp),
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        Text(
                                            "${threadHits.sumOf { it.matchCount }}",
                                            style = MaterialTheme.typography.labelSmall,
                                            color = palette.accent,
                                            fontWeight = FontWeight.SemiBold,
                                            maxLines = 1,
                                            softWrap = false,
                                        )
                                    }
                                    ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext, glyphSize = 15.dp)
                                }
                                messageHits.forEach { hit ->
                                    HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                                    val rowInteraction = remember(hit.threadId, hit.messageId, hit.snippet) {
                                        MutableInteractionSource()
                                    }
                                    val rowPressed by rowInteraction.collectModexPressedAsState()
                                    val highlightedSnippet = remember(hit.snippet, trimmedQuery, hlStyle) {
                                        highlightPlainText(hit.snippet, trimmedQuery, hlStyle)
                                    }
                                    val roleLabel = chatRoleDisplayLabel(hit.role, lang)
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .heightIn(min = 48.dp)
                                            .background(
                                                if (rowPressed) palette.overlay.copy(alpha = 0.22f) else Color.Transparent,
                                            )
                                            .clickable(
                                                interactionSource = rowInteraction,
                                                indication = null,
                                                role = Role.Button,
                                                onClick = { onOpenHit(hit) },
                                            )
                                            .semantics {
                                                contentDescription = "$roleLabel: ${hit.snippet}"
                                            }
                                            .padding(horizontal = 14.dp, vertical = 10.dp),
                                        verticalAlignment = Alignment.Top,
                                    ) {
                                        Text(
                                            roleLabel,
                                            style = MaterialTheme.typography.labelSmall,
                                            color = if (hit.role == "You") palette.accent else palette.subtext,
                                            maxLines = 1,
                                            softWrap = false,
                                            modifier = Modifier
                                                .padding(top = 2.dp)
                                                .width(64.dp),
                                        )
                                        Spacer(Modifier.width(6.dp))
                                        Text(
                                            highlightedSnippet,
                                            style = MaterialTheme.typography.bodySmall,
                                            color = palette.text,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f),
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
