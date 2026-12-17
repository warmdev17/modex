package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class StreamingTextPacerTest {
    @Test
    fun advanceStreamingRevealHandlesEmptyAndCaughtUp() {
        assertEquals(0, advanceStreamingReveal("", 0, 16))
        assertEquals(5, advanceStreamingReveal("hello", 5, 16))
        assertEquals(5, advanceStreamingReveal("hello", 99, 16))
    }

    @Test
    fun advanceStreamingRevealPacesSmallDeltasAndConvergesOnLargeBurst() {
        val burst = "word ".repeat(2400) // 12,000 chars
        var cur = 0
        var frames = 0
        while (cur < burst.length && frames < 500) {
            val backlog = burst.length - cur
            val next = advanceStreamingReveal(burst, cur, 16)
            assertTrue("expected forward progress at frame $frames", next > cur)
            val maxExpected = if (backlog <= 1200) 52 else kotlin.math.ceil(backlog / 10.0).toInt() + 4
            assertTrue("expected bounded step on frame $frames (got ${next - cur} > $maxExpected)", next - cur <= maxExpected)
            cur = next
            frames++
        }
        assertEquals(burst.length, cur)
        assertTrue("expected multiple frames for smooth reveal, got $frames", frames in 20..120)
    }

    @Test
    fun advanceStreamingRevealSnapsOnSlowFrameToAvoidCompoundingJank() {
        val singleLine = "word **bold** `code` ".repeat(1150)
        assertTrue(singleLine.length >= 24_000)

        val normal16 = advanceStreamingReveal(singleLine, 500, 16L)
        val normal32 = advanceStreamingReveal(singleLine, 500, 32L)
        assertTrue("16ms frame should keep pacing smoothly", normal16 in 501 until singleLine.length)
        assertTrue("32ms frame should keep pacing smoothly", normal32 in (normal16 + 1) until singleLine.length)

        assertEquals(singleLine.length, advanceStreamingReveal(singleLine, 500, 120L))
        assertEquals(singleLine.length, advanceStreamingReveal(singleLine, 500, 300L))
    }

    @Test
    fun advanceStreamingRevealNeverSplitsSurrogatePairsCombiningMarksZwjOrFlags() {
        // Rocket emoji (\uD83D\uDE80), Vietnamese decomposed combining acute, ZWJ family emoji, skin tone, and VN flag
        val text = "ab \uD83D\uDE80 e\u0301 \uD83D\uDC68\u200D\uD83D\uDC69\u200D\uD83D\uDC67\uFE0F \uD83D\uDC4B\uD83C\uDFFD \uD83C\uDDFB\uD83C\uDDF3 ok"
        var cur = 0
        while (cur < text.length) {
            val next = advanceStreamingReveal(text, cur, 1)
            assertTrue(next > cur)
            if (next < text.length) {
                assertFalse("cut left orphan high surrogate", Character.isHighSurrogate(text[next - 1]))
                assertFalse("cut left trailing ZWJ", text[next - 1] == '\u200D')
                assertFalse("cut left leading ZWJ", text[next] == '\u200D')
                val nextCp = Character.codePointAt(text, next)
                val nextType = Character.getType(nextCp).toByte()
                assertFalse(
                    "cut split combining mark from base",
                    nextType == Character.NON_SPACING_MARK ||
                        nextType == Character.COMBINING_SPACING_MARK ||
                        nextType == Character.ENCLOSING_MARK,
                )
                assertFalse("cut split skin tone modifier", nextCp in 0x1F3FB..0x1F3FF)
            }
            cur = next
        }
        assertEquals(text.length, cur)

        // Supplementary variation selector (U+E0100) right after base char
        val supp = "a\uDB40\uDD00 next words"
        val afterBase = advanceStreamingReveal(supp, 0, 1)
        assertTrue("must not split supplementary combining mark from base", afterBase >= 3 || supp.startsWith(supp.substring(0, afterBase)))
        val cutAtSupp = advanceStreamingReveal("abc\uDB40\uDD00rest", 0, 16)
        assertFalse(
            "cut at supplementary variation selector must keep mark with base",
            cutAtSupp < "abc\uDB40\uDD00rest".length && Character.codePointAt("abc\uDB40\uDD00rest", cutAtSupp) == 0xE0100,
        )
    }

    @Test
    fun streamingRevealStateLifecycleAndIncrementalMarkdownParsingParity() {
        // 1. Mid-turn mount starts caught up (zero replay from 0).
        val state = StreamingRevealState("t1:a1", "Already loaded text")
        assertEquals(19, state.resolveRenderLength("t1:a1", "Already loaded text", isStreaming = true))

        // 2. New delta advances frame-by-frame cleanly.
        val expanded = "Already loaded text" + " incoming".repeat(20)
        assertEquals(19, state.resolveRenderLength("t1:a1", expanded, isStreaming = true))
        assertTrue(state.advanceFrame(expanded, 16L))
        assertTrue(state.displayedLength in 20 until expanded.length)

        // 3. Completion snaps synchronously to full length.
        assertEquals(expanded.length, state.resolveRenderLength("t1:a1", expanded, isStreaming = false))
        state.snap("t1:a1", expanded)
        assertEquals(expanded.length, state.displayedLength)

        // 4. Shrinking or diverging replacement snaps without stale prefix bleed.
        val shrunk = "Replacement"
        assertTrue(state.needsSnapReset("t1:a1", shrunk, isStreaming = true))
        assertEquals(shrunk.length, state.resolveRenderLength("t1:a1", shrunk, isStreaming = true))
        state.snap("t1:a1", shrunk)

        // 5. Key switch snaps cleanly to new entry.
        val other = "Second thread message"
        assertTrue(state.needsSnapReset("t2:a2", other, isStreaming = true))
        assertEquals(other.length, state.resolveRenderLength("t2:a2", other, isStreaming = true))

        // 6. Split markdown blocks parse via markdownDocument to identical node count as unified doc.
        val md = "## Header\n\nParagraph text.\n\n```kotlin\nval x = 1\n```\n\nActive tail"
        val split = splitStreamingMarkdown(md)
        var parsedTopLevelNodes = 0
        for (block in split.stableBlocks + split.activeTail) {
            var c = markdownDocument(block).firstChild
            while (c != null) {
                parsedTopLevelNodes++
                c = c.next
            }
        }
        var unifiedNodes = 0
        var uc = markdownDocument(md).firstChild
        while (uc != null) {
            unifiedNodes++
            uc = uc.next
        }
        assertEquals(unifiedNodes, parsedTopLevelNodes)
    }

    @Test
    fun advanceStreamingRevealSnapsShortLookaheadToWhitespace() {
        val text = "abcdefghij klmnop qrstuv"
        val next = advanceStreamingReveal(text, 0, 32)
        // At 32ms, minStep=6, target len 24 -> snap looks within +4 chars and lands right after space (idx 11)
        assertEquals(' ', text[next - 1])
    }

    @Test
    fun splitStreamingMarkdownKeepsFencesAndBlankLinesIntact() {
        val md = buildString {
            append("## Title\n\n")
            append("First paragraph with text.\n\n")
            append("```kotlin\nval a = 1\n\nval b = 2\n```\n\n")
            append("Trailing active paragraph")
        }
        val split = splitStreamingMarkdown(md)
        assertEquals(3, split.stableBlocks.size)
        assertEquals("## Title", split.stableBlocks[0])
        assertEquals("First paragraph with text.", split.stableBlocks[1])
        assertEquals("```kotlin\nval a = 1\n\nval b = 2\n```", split.stableBlocks[2])
        assertEquals("Trailing active paragraph", split.activeTail)
    }

    @Test
    fun splitStreamingMarkdownHonorsTildeFences() {
        val md = "~~~md\n# Heading\n\nParagraph inside fence\n~~~\n\nAfter"
        val split = splitStreamingMarkdown(md)
        assertEquals(listOf("~~~md\n# Heading\n\nParagraph inside fence\n~~~"), split.stableBlocks)
        assertEquals("After", split.activeTail)
    }

    @Test
    fun splitStreamingMarkdownSplitsGiantUnbrokenCargoLogWithBoundedTail() {
        val cargo = (1..260).joinToString("\n") { "   Compiling crate_example_$it v0.1.$it" }
        assertTrue(cargo.length > 9000)
        val split = splitStreamingMarkdown(cargo)
        assertTrue("expected stable chunks from unbroken log", split.stableBlocks.size >= 4)
        assertTrue("expected bounded activeTail <= 2048, was ${split.activeTail.length}", split.activeTail.length <= 2048)
        val rejoined = (split.stableBlocks + split.activeTail).joinToString("\n")
        assertEquals(cargo, rejoined)
    }

    @Test
    fun splitStreamingMarkdownDoesNotSplitInsideLargeTableRun() {
        val rows = (1..75).joinToString("\n") { "| col_a_$it | col_b_$it | col_c_value_$it |" }
        val md = "Intro line\n\n| A | B | C |\n| --- | --- | --- |\n$rows\n\nTail"
        val split = splitStreamingMarkdown(md)
        assertEquals("Intro line", split.stableBlocks.first())
        // Table run (>2048 chars) has no safe boundary inside rows, so the table remains cohesive in stableBlocks[1]
        assertTrue(split.stableBlocks.any { it.contains("| col_a_1 |") && it.contains("| col_a_75 |") })
        assertEquals("Tail", split.activeTail)
    }
}
