package dev.modex

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import org.junit.Assert.assertEquals
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

class TranscriptSearchTest {
    @Test fun findMatchesCoversEntriesGroupsSummariesDiffsAndReturnsReversedIndices() {
        val u1 = ChatEntry(id = "u1", role = "You", text = "Inspect Alpha endpoint", status = "completed", turnId = "t1")
        val cmd1 = ChatEntry(id = "c1", role = "command", command = "rg alpha src/", text = "hit one", status = "completed", turnId = "t1")
        val cmd2 = ChatEntry(id = "c2", role = "command", command = "ls", activity = "Checking ALPHA docs", text = "", status = "completed", turnId = "t1")
        val r1 = ChatEntry(id = "r1", role = "reasoning", text = "Plan for alpha patch", status = "completed", turnId = "t2")
        val u2 = ChatEntry(id = "u2", role = "You", text = "Unrelated prompt", status = "completed", turnId = "t2")
        val a2 = ChatEntry(id = "a2", role = "Codex", text = "Patched alpha handler.", status = "completed", turnId = "t2")
        val fc = ChatEntry(id = "f1", role = "file_change", command = "alpha_service.kt", text = "+alpha()", status = "completed", turnId = "t3")

        val bundle = extractTurnActivities(listOf(u2, r1), ResolvedLanguage.EN).forPrompt(u2)!!
        val diffSummary = summarizeTurnFileChanges(listOf(fc))!!

        val items = listOf(
            TranscriptDisplayItem.Entry("k-u1", u1),
            TranscriptDisplayItem.ActivityGroup("k-grp", listOf(cmd1, cmd2), running = false, hasError = false),
            TranscriptDisplayItem.Entry("k-u2", u2),
            TranscriptDisplayItem.TurnSummary("k-sum", bundle.turnKey, "t2", bundle, focusStepKey = null),
            TranscriptDisplayItem.DiffSummary("k-diff", diffSummary, listOf(fc)),
            TranscriptDisplayItem.Entry("k-a2", a2),
            TranscriptDisplayItem.LiveTurn("k-live", "tk", "t3", focusStepKey = null, hasSteps = true),
        )

        val matches = findTranscriptSearchMatches(items, "  ALPHA ")
        // Newest-first order skipping u2 (no match) and LiveTurn (no searchable content).
        assertEquals(listOf("k-a2", "k-diff", "k-sum", "k-grp", "k-u1"), matches.map { it.key })
        assertEquals(listOf(5, 4, 3, 1, 0), matches.map { it.displayIndex })
        assertEquals(listOf(1, 2, 3, 5, 6), matches.map { it.reversedIndex })

        // Command output stored in entry.text is searchable too.
        val outputMatches = findTranscriptSearchMatches(items, "HIT ONE")
        assertEquals(listOf("k-grp"), outputMatches.map { it.key })

        // Blank query returns empty list.
        assertTrue(findTranscriptSearchMatches(items, "   ").isEmpty())
        assertTrue(findTranscriptSearchMatches(emptyList(), "alpha").isEmpty())
    }

    @Test fun findMatchesChecksEntryCommandAndActivityFields() {
        val items = listOf(
            TranscriptDisplayItem.Entry("e-cmd", ChatEntry(id = "1", role = "command", command = "git status --short")),
            TranscriptDisplayItem.Entry("e-act", ChatEntry(id = "2", role = "command", activity = "Inspecting relay logs")),
            TranscriptDisplayItem.Entry("e-out", ChatEntry(id = "3", role = "command", text = "FATAL: timeout reached")),
        )
        assertEquals(listOf("e-cmd"), findTranscriptSearchMatches(items, "STATUS").map { it.key })
        assertEquals(listOf("e-act"), findTranscriptSearchMatches(items, "relay").map { it.key })
        assertEquals(listOf("e-out"), findTranscriptSearchMatches(items, "timeout").map { it.key })
    }

    @Test fun steppingAndCounterWrapCleanly() {
        assertEquals(0, stepTranscriptSearchMatch(0, 0, +1))
        assertEquals(0, stepTranscriptSearchMatch(0, 0, -1))
        assertEquals(1, stepTranscriptSearchMatch(0, 5, +1))
        assertEquals(0, stepTranscriptSearchMatch(4, 5, +1))
        assertEquals(4, stepTranscriptSearchMatch(0, 5, -1))
        assertEquals(2, stepTranscriptSearchMatch(3, 5, -1))

        assertEquals("", formatTranscriptSearchCounter("", 0, 0))
        assertEquals("", formatTranscriptSearchCounter("   ", 0, 3))
        assertEquals("0", formatTranscriptSearchCounter("missing", 0, 0))
        assertEquals("2/5", formatTranscriptSearchCounter("alpha", 1, 5))
        assertEquals("5/5", formatTranscriptSearchCounter("alpha", 9, 5))
    }

    @Test fun applySearchHighlightMarksAllMatchesAndPreservesExistingSpans() {
        val baseSpan = SpanStyle(color = Color.Cyan, fontWeight = FontWeight.Bold)
        val source = buildAnnotatedString {
            append("Alpha beta ")
            pushStyle(baseSpan)
            append("ALPHA")
            pop()
            append(" gamma")
        }
        val hlSpan = SpanStyle(background = Color.Yellow, color = Color.Black)

        // Blank or missing queries return the exact same AnnotatedString instance untouched.
        assertSame(source, applySearchHighlight(source, "   ", hlSpan))
        assertSame(source, applySearchHighlight(source, "omega", hlSpan))

        val highlighted = applySearchHighlight(source, " alpha ", hlSpan)
        assertEquals(source.text, highlighted.text)
        assertEquals(
            listOf(0 to 5, 11 to 16),
            highlighted.spanStyles.filter { it.item == hlSpan }.map { it.start to it.end },
        )
        assertTrue(highlighted.spanStyles.any { it.item == baseSpan && it.start == 11 && it.end == 16 })

        val plain = highlightPlainText("Relay one, relay two", "RELAY", hlSpan)
        assertEquals(
            listOf(0 to 5, 11 to 16),
            plain.spanStyles.filter { it.item == hlSpan }.map { it.start to it.end },
        )
    }

    @Test fun vietnameseToneOrderAndNfdVariantsMatchAndHighlightAccurately() {
        val hlSpan = SpanStyle(background = Color.Yellow, color = Color.Black)
        val decomposed = "ho\u0300a"
        val items = listOf(
            TranscriptDisplayItem.Entry("e1", ChatEntry(id = "1", role = "You", text = "Tìm chữ hòa và khoẻ và thuỷ")),
            TranscriptDisplayItem.Entry("e2", ChatEntry(id = "2", role = "Codex", text = "Chuẩn $decomposed HÒA")),
        )

        assertEquals(listOf("e2", "e1"), findTranscriptSearchMatches(items, "hoà").map { it.key })
        assertEquals(listOf("e1"), findTranscriptSearchMatches(items, "khỏe").map { it.key })
        assertEquals(listOf("e1"), findTranscriptSearchMatches(items, "thủy").map { it.key })

        val highlighted = highlightPlainText("Chuẩn hòa và $decomposed", "hoà", hlSpan)
        assertEquals(
            listOf(6 to 9, 13 to 17),
            highlighted.spanStyles.filter { it.item == hlSpan }.map { it.start to it.end },
        )
        assertEquals("hòa", highlighted.text.substring(6, 9))
        assertEquals(decomposed, highlighted.text.substring(13, 17))
    }
}
