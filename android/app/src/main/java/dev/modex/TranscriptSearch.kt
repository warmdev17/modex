package dev.modex

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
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

internal fun applySearchHighlight(
    source: AnnotatedString,
    query: String,
    highlightStyle: SpanStyle,
): AnnotatedString {
    val needle = query.trim()
    if (needle.isEmpty() || source.isEmpty()) return source
    val text = source.text
    var idx = text.indexOf(needle, 0, ignoreCase = true)
    if (idx < 0) return source
    return buildAnnotatedString {
        append(source)
        while (idx >= 0) {
            addStyle(highlightStyle, idx, idx + needle.length)
            idx = text.indexOf(needle, idx + needle.length, ignoreCase = true)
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
    entry.text.contains(needle, ignoreCase = true) ||
        entry.command.contains(needle, ignoreCase = true) ||
        entry.activity.contains(needle, ignoreCase = true)

private fun turnSummaryMatchesSearchQuery(summary: TranscriptDisplayItem.TurnSummary, needle: String): Boolean =
    summary.bundle.steps.any { step ->
        step.title.contains(needle, ignoreCase = true) ||
            step.subtitle.contains(needle, ignoreCase = true) ||
            step.body.contains(needle, ignoreCase = true) ||
            step.commandText.contains(needle, ignoreCase = true) ||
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
                item.summary.files.any { it.path.contains(needle, ignoreCase = true) || it.rawDiff.contains(needle, ignoreCase = true) } ||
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
        color = palette.base,
        modifier = modifier.fillMaxWidth(),
    ) {
        Row(
            Modifier
                .fillMaxWidth()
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
                    Surface(
                        color = if (prevPressed && navEnabled) pressedContainerColor(palette.surface, palette) else palette.surface,
                        shape = CircleShape,
                        modifier = Modifier.size(34.dp),
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            Box(Modifier.rotate(180f)) {
                                ChatGlyph(
                                    ChatIcon.ChevronDown,
                                    color = if (navEnabled) palette.text else palette.subtext.copy(alpha = 0.5f),
                                    glyphSize = 18.dp,
                                )
                            }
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
