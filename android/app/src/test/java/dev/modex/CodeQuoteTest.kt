package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class CodeQuoteTest {
    @Test
    fun formatCodeQuoteSingleAndRangeAndLanguageDetection() {
        val sample = (1..10).joinToString("\n") { "val x$it = $it" }
        val single = formatCodeQuote("src\\main\\Foo.kt", 3, 3, sample)
        assertEquals("@src/main/Foo.kt#L3\n```kt\nval x3 = 3\n```", single)

        val range = formatCodeQuote("./app/Main.kt", 5, 2, sample)
        assertTrue(range.startsWith("@app/Main.kt#L2-L5\n```kt\n"))
        assertTrue(range.contains("val x2 = 2\nval x3 = 3\nval x4 = 4\nval x5 = 5"))
        assertTrue(range.endsWith("\n```"))

        // Backticks inside quoted code bump outer fence length so Markdown stays intact.
        val fenced = formatCodeQuote("README.md", 1, 2, "```kt\nhello()")
        assertTrue(fenced.startsWith("@README.md#L1-L2\n````md\n"))
        assertTrue(fenced.endsWith("\n````"))

        assertEquals("tsx", detectQuoteLanguage("ui/Button.tsx"))
        assertEquals("python", detectQuoteLanguage("scripts/run.py"))
        assertEquals("dockerfile", detectQuoteLanguage("deploy/Dockerfile"))
        assertEquals("", detectQuoteLanguage("notes.unknownext"))
        assertEquals("", formatCodeQuote("empty.kt", 1, 1, ""))
    }

    @Test
    fun formatCodeQuoteEnforcesLineAndCharCaps() {
        val manyLines = (1..80).joinToString("\n") { "line $it" }
        val lineCapped = formatCodeQuote("big.txt", 1, 80, manyLines)
        assertTrue(lineCapped.startsWith("@big.txt#L1-L80\n"))
        assertTrue(lineCapped.contains("line 1"))
        assertTrue(lineCapped.contains("line $MAX_QUOTE_LINES"))
        assertFalse(lineCapped.contains("line ${MAX_QUOTE_LINES + 1}"))
        assertTrue(lineCapped.contains("… (truncated)"))
        assertTrue(lineCapped.length <= MAX_QUOTE_CHARS)

        val hugeLine = "a".repeat(6_000)
        val charCapped = formatCodeQuote("huge.kt", 1, 1, hugeLine)
        assertTrue("Expected length <= $MAX_QUOTE_CHARS, got ${charCapped.length}", charCapped.length <= MAX_QUOTE_CHARS)
        assertTrue(charCapped.contains("… (truncated)"))

        val emojiLine = "🚀".repeat(3_000)
        val emojiCapped = formatCodeQuote("emoji.txt", 1, 1, emojiLine)
        assertTrue(emojiCapped.length <= MAX_QUOTE_CHARS)
        assertTrue(emojiCapped.contains("… (truncated)"))
        for (i in emojiCapped.indices) {
            val ch = emojiCapped[i]
            if (Character.isHighSurrogate(ch)) {
                assertTrue("Lone high surrogate at $i", i + 1 < emojiCapped.length && Character.isLowSurrogate(emojiCapped[i + 1]))
            } else if (Character.isLowSurrogate(ch)) {
                assertTrue("Lone low surrogate at $i", i > 0 && Character.isHighSurrogate(emojiCapped[i - 1]))
            }
        }
    }

    @Test
    fun formatDiffQuoteSupportsStagedUnstagedAndCaps() {
        val rows = listOf("@@ -1,3 +1,4 @@", " keep", "-old", "+new", "+extra")
        val staged = formatDiffQuote("src/a.go", staged = true, rows, startIdx = 3, endIdx = 1)
        assertTrue(staged.startsWith("@src/a.go (staged diff)\n```diff\n"))
        assertTrue(staged.contains(" keep\n-old\n+new"))
        assertFalse(staged.contains("+extra"))

        val unstaged = formatDiffQuote("src/a.go", staged = false, rows, startIdx = 0, endIdx = 0)
        assertTrue(unstaged.startsWith("@src/a.go (unstaged diff)\n```diff\n@@ -1,3 +1,4 @@\n```"))

        val longDiff = (1..65).map { "+line $it" }
        val capped = formatDiffQuote("src/huge.diff", staged = false, longDiff, 0, longDiff.lastIndex)
        assertTrue(capped.contains("+line $MAX_QUOTE_LINES"))
        assertFalse(capped.contains("+line ${MAX_QUOTE_LINES + 1}"))
        assertTrue(capped.contains("… (truncated)"))
        assertTrue(capped.length <= MAX_QUOTE_CHARS)

        assertEquals("", formatDiffQuote("empty.diff", false, emptyList(), 0, 0))
    }

    @Test
    fun appendQuoteAndToggleSelectionBehaveCleanly() {
        val q = formatCodeQuote("a.kt", 1, 1, "val x = 1")
        assertEquals("$q\n\n", appendQuoteToDraft("", q))
        assertEquals("$q\n\n", appendQuoteToDraft("   ", q))
        assertEquals("Explain this\n\n$q\n\n", appendQuoteToDraft("Explain this   ", q))
        assertEquals("Keep draft", appendQuoteToDraft("Keep draft", "   "))

        assertEquals(5 to 5, toggleQuoteSelection(null, 5))
        assertNull(toggleQuoteSelection(5 to 5, 5))
        assertEquals(2 to 5, toggleQuoteSelection(5 to 5, 2))
        assertEquals(2 to 7, toggleQuoteSelection(2 to 2, 7))
        assertEquals(9 to 9, toggleQuoteSelection(2 to 7, 9))
    }

    @Test
    fun normalizeQuotePathStripsCarriageReturnsAndNewlines() {
        assertEquals("src/main/Foo.kt", normalizeQuotePath("  ./src\\main\r\n/Foo\n.kt\r  "))
        val quoted = formatCodeQuote("src/a\r\n_dir/b\n.kt\r", 1, 1, "val ok = true")
        assertEquals("@src/a_dir/b.kt#L1\n```kt\nval ok = true\n```", quoted)
        val injected = formatCodeQuote("src/a\r\n.kt\n#injected", 1, 1, "val ok = true")
        assertEquals("@src/a.kt#injected#L1\n```\nval ok = true\n```", injected)
        val diffQuoted = formatDiffQuote("src/b\n.go\r", staged = true, listOf("+hi"), 0, 0)
        assertEquals("@src/b.go (staged diff)\n```diff\n+hi\n```", diffQuoted)
    }
}
