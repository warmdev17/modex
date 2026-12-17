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
    fun advanceStreamingRevealNeverSplitsSurrogatePairsOrCombiningMarks() {
        // Rocket emoji (\uD83D\uDE80) at indices 3..4, Vietnamese decomposed combining acute at 6..7
        val text = "ab \uD83D\uDE80 e\u0301 fghijkl"
        val afterEmoji = advanceStreamingReveal(text, 0, 16)
        assertFalse(
            "cut must not leave high surrogate alone",
            afterEmoji > 0 && afterEmoji < text.length && Character.isHighSurrogate(text[afterEmoji - 1]),
        )

        val curAtBase = text.indexOf('e')
        val next = advanceStreamingReveal(text, curAtBase, 1)
        assertFalse(
            "cut must not split combining mark from base letter",
            next < text.length && Character.getType(text[next]).toByte() == Character.NON_SPACING_MARK,
        )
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
