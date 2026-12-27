package dev.modex

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import java.text.Normalizer
import java.util.Locale

internal data class TranscriptSearchHighlight(
    val query: String = "",
    val isActiveMatch: Boolean = false,
)

internal val LocalTranscriptSearchHighlight = compositionLocalOf { TranscriptSearchHighlight() }

internal fun searchHighlightSpanStyle(palette: ModexPalette, isActiveMatch: Boolean): SpanStyle =
    SpanStyle(
        background = palette.warning.copy(
            alpha = if (isActiveMatch) {
                if (palette.isDark) 0.42f else 0.55f
            } else {
                if (palette.isDark) 0.24f else 0.35f
            },
        ),
        color = palette.text,
        fontWeight = if (isActiveMatch) FontWeight.SemiBold else null,
    )

private val viToneMarks = charArrayOf('\u0300', '\u0301', '\u0309', '\u0303', '\u0323')

private class SearchCluster(
    var origStart: Int,
    var origEnd: Int,
    var nfd: String,
)

private class NormalizedSearchText(
    val text: String,
    val starts: IntArray,
    val ends: IntArray,
)

private fun isAsciiOnly(raw: String): Boolean {
    for (ch in raw) {
        if (ch.code > 0x7f) return false
    }
    return true
}

private fun normalizeSearchClusters(raw: String): NormalizedSearchText {
    val clusters = mutableListOf<SearchCluster>()
    var i = 0
    while (i < raw.length) {
        val origStart = i
        val cp = Character.codePointAt(raw, i)
        i += Character.charCount(cp)
        while (i < raw.length && raw[i] in '\u0300'..'\u036f') {
            i += 1
        }
        val slice = raw.substring(origStart, i)
        val nfd = Normalizer.normalize(slice, Normalizer.Form.NFD).lowercase(Locale.ROOT)
        clusters += SearchCluster(origStart, i, nfd)
    }

    for (k in 0 until clusters.size - 1) {
        val cur = clusters[k]
        val next = clusters[k + 1]
        if (cur.nfd.length != 2) continue
        val base = cur.nfd[0]
        val tone = cur.nfd[1]
        if (tone !in viToneMarks) continue
        val isOaOe = base == 'o' && (next.nfd == "a" || next.nfd == "e")
        val isUy = base == 'u' && next.nfd == "y"
        if (!isOaOe && !isUy) continue
        cur.nfd = base.toString()
        next.nfd = "${next.nfd}$tone"
        val spanStart = cur.origStart
        val spanEnd = next.origEnd
        cur.origStart = spanStart
        cur.origEnd = spanEnd
        next.origStart = spanStart
        next.origEnd = spanEnd
    }

    val out = StringBuilder(clusters.size)
    val starts = mutableListOf<Int>()
    val ends = mutableListOf<Int>()
    for (cluster in clusters) {
        val nfc = Normalizer.normalize(cluster.nfd, Normalizer.Form.NFC)
        for (ch in nfc) {
            out.append(ch)
            starts += cluster.origStart
            ends += cluster.origEnd
        }
    }
    return NormalizedSearchText(out.toString(), starts.toIntArray(), ends.toIntArray())
}

internal fun normalizeSearchText(raw: String): String {
    if (raw.isEmpty()) return ""
    return if (isAsciiOnly(raw)) raw.lowercase(Locale.ROOT) else normalizeSearchClusters(raw).text
}

internal fun findNormalizedMatchRanges(text: String, query: String): List<IntRange> {
    val needle = normalizeSearchText(query.trim())
    if (text.isEmpty() || needle.isEmpty()) return emptyList()
    if (isAsciiOnly(text) && isAsciiOnly(query)) {
        val lowerText = text.lowercase(Locale.ROOT)
        val ranges = mutableListOf<IntRange>()
        var cursor = 0
        while (cursor <= lowerText.length - needle.length) {
            val idx = lowerText.indexOf(needle, cursor)
            if (idx < 0) break
            val endExclusive = idx + needle.length
            ranges += idx until endExclusive
            cursor = endExclusive
        }
        return ranges
    }
    val normalized = normalizeSearchClusters(text)
    val ranges = mutableListOf<IntRange>()
    var cursor = 0
    while (cursor <= normalized.text.length - needle.length) {
        val idx = normalized.text.indexOf(needle, cursor)
        if (idx < 0) break
        val normEnd = idx + needle.length
        val origStart = normalized.starts[idx]
        val origEnd = normalized.ends[normEnd - 1]
        if (ranges.isNotEmpty() && origStart < ranges.last().last + 1) {
            val prev = ranges.removeAt(ranges.lastIndex)
            ranges += prev.first until maxOf(prev.last + 1, origEnd)
        } else {
            ranges += origStart until origEnd
        }
        cursor = normEnd
    }
    return ranges
}

internal fun containsNormalizedSearch(text: String, query: String): Boolean {
    val needle = normalizeSearchText(query.trim())
    if (needle.isEmpty()) return true
    if (text.isEmpty()) return false
    return normalizeSearchText(text).contains(needle)
}

internal fun applySearchHighlight(
    source: AnnotatedString,
    query: String,
    highlightStyle: SpanStyle,
): AnnotatedString {
    val needle = query.trim()
    if (needle.isEmpty() || source.isEmpty()) return source
    val ranges = findNormalizedMatchRanges(source.text, needle)
    if (ranges.isEmpty()) return source
    return buildAnnotatedString {
        append(source)
        for (range in ranges) {
            addStyle(highlightStyle, range.first, range.last + 1)
        }
    }
}

internal fun highlightPlainText(
    text: String,
    query: String,
    highlightStyle: SpanStyle,
): AnnotatedString = applySearchHighlight(AnnotatedString(text), query, highlightStyle)

internal data class TranscriptSearchMatch(
    val displayIndex: Int,
    val reversedIndex: Int,
    val key: String,
)

private fun entryMatchesSearchQuery(entry: ChatEntry, needle: String): Boolean =
    containsNormalizedSearch(entry.text, needle) ||
        containsNormalizedSearch(entry.command, needle) ||
        containsNormalizedSearch(entry.activity, needle)

private fun turnSummaryMatchesSearchQuery(summary: TranscriptDisplayItem.TurnSummary, needle: String): Boolean =
    summary.bundle.steps.any { step ->
        containsNormalizedSearch(step.title, needle) ||
            containsNormalizedSearch(step.subtitle, needle) ||
            containsNormalizedSearch(step.body, needle) ||
            containsNormalizedSearch(step.commandText, needle) ||
            entryMatchesSearchQuery(step.entry, needle)
    }

/**
 * Finds transcript items matching [query] case-insensitively and returns them in newest-first
 * order matching the chat `LazyColumn`'s `reverseLayout = true` ordering.
 */
internal fun findTranscriptSearchMatches(
    displayItems: List<TranscriptDisplayItem>,
    query: String,
): List<TranscriptSearchMatch> {
    val needle = query.trim()
    if (needle.isEmpty() || displayItems.isEmpty()) return emptyList()
    val matches = mutableListOf<TranscriptSearchMatch>()
    for (index in displayItems.lastIndex downTo 0) {
        val item = displayItems[index]
        val matched = when (item) {
            is TranscriptDisplayItem.Entry -> entryMatchesSearchQuery(item.entry, needle)
            is TranscriptDisplayItem.ActivityGroup -> item.entries.any { entryMatchesSearchQuery(it, needle) }
            is TranscriptDisplayItem.TurnSummary -> turnSummaryMatchesSearchQuery(item, needle)
            is TranscriptDisplayItem.DiffSummary ->
                item.summary.files.any { containsNormalizedSearch(it.path, needle) || containsNormalizedSearch(it.rawDiff, needle) } ||
                    item.sourceEntries.any { entryMatchesSearchQuery(it, needle) }
            is TranscriptDisplayItem.LiveTurn -> false
        }
        if (matched) {
            matches += TranscriptSearchMatch(
                displayIndex = index,
                reversedIndex = displayItems.lastIndex - index,
                key = item.key,
            )
        }
    }
    return matches
}

internal fun stepTranscriptSearchMatch(currentIndex: Int, matchCount: Int, delta: Int): Int {
    if (matchCount <= 0) return 0
    return Math.floorMod(currentIndex + delta, matchCount)
}

internal fun formatTranscriptSearchCounter(query: String, activeIndex: Int, matchCount: Int): String {
    if (query.isBlank()) return ""
    if (matchCount <= 0) return "0"
    val clamped = activeIndex.coerceIn(0, matchCount - 1)
    return "${clamped + 1}/$matchCount"
}

@Composable
internal fun TranscriptSearchBar(
    query: String,
    matchCount: Int,
    activeMatchIndex: Int,
    onQueryChange: (String) -> Unit,
    onPrevMatch: () -> Unit,
    onNextMatch: () -> Unit,
    onClose: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val searchLabel = tr("Search transcript", "Tìm trong hội thoại")
    val placeholder = tr("Search in chat…", "Tìm trong đoạn chat…")
    val prevDesc = tr("Older match", "Kết quả cũ hơn")
    val nextDesc = tr("Newer match", "Kết quả mới hơn")
    val closeDesc = tr("Close search", "Đóng tìm kiếm")
    val counterText = formatTranscriptSearchCounter(query, activeMatchIndex, matchCount)
    val navEnabled = matchCount > 0

    BackHandler(onBack = onClose)

    Surface(
        color = modexGlassSurfaceColor(palette.base, palette, strong = true),
        contentColor = palette.text,
        modifier = modifier.fillMaxWidth(),
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(androidx.compose.ui.graphics.RectangleShape, palette, strong = true)
                .heightIn(min = 56.dp)
                .padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            ModexTextField(
                label = searchLabel,
                value = query,
                onValueChange = onQueryChange,
                placeholder = placeholder,
                singleLine = true,
                showLabel = false,
                modifier = Modifier.weight(1f),
            )
            if (counterText.isNotEmpty()) {
                Text(
                    counterText,
                    style = MaterialTheme.typography.labelMedium,
                    color = if (matchCount == 0) palette.danger else palette.subtext,
                    maxLines = 1,
                    softWrap = false,
                    overflow = TextOverflow.Clip,
                    modifier = Modifier.padding(horizontal = 4.dp),
                )
            }
            Row(verticalAlignment = Alignment.CenterVertically) {
                val prevInteraction = remember { MutableInteractionSource() }
                val prevPressed by prevInteraction.collectModexPressedAsState(navEnabled)
                val prevRestBg = modexGlassInnerControlColor(palette.surface, palette)
                val prevFill = if (prevPressed && navEnabled) pressedContainerColor(prevRestBg, palette) else prevRestBg
                Box(
                    Modifier
                        .size(48.dp)
                        .clip(CircleShape)
                        .clickable(
                            enabled = navEnabled,
                            interactionSource = prevInteraction,
                            indication = null,
                            role = Role.Button,
                            onClick = onPrevMatch,
                        )
                        .semantics { contentDescription = prevDesc },
                    contentAlignment = Alignment.Center,
                ) {
                    Box(
                        modifier = Modifier
                            .size(34.dp)
                            .clip(CircleShape)
                            .background(prevFill, CircleShape)
                            .modexGlassSheen(CircleShape, palette, strong = false)
                            .border(modexGlassBorder(palette), CircleShape),
                        contentAlignment = Alignment.Center,
                    ) {
                        Box(Modifier.rotate(180f)) {
                            ChatGlyph(
                                ChatIcon.ChevronDown,
                                color = if (navEnabled) palette.text else palette.subtext.copy(alpha = 0.5f),
                                glyphSize = 18.dp,
                            )
                        }
                    }
                }
                ModexHeaderCircleButton(
                    icon = ChatIcon.ChevronDown,
                    description = nextDesc,
                    enabled = navEnabled,
                    buttonSize = 48.dp,
                    circleSize = 34.dp,
                    glyphSize = 18.dp,
                    onClick = onNextMatch,
                )
                ModexHeaderCircleButton(
                    icon = ChatIcon.Close,
                    description = closeDesc,
                    buttonSize = 48.dp,
                    circleSize = 34.dp,
                    glyphSize = 18.dp,
                    onClick = onClose,
                )
            }
        }
    }
    HorizontalDivider(color = palette.hairline)
}
