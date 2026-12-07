package dev.modex

import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ComposerMarkdownTest {
    private val palette = CatppuccinMochaPalette
    private val syntax = CatppuccinMochaSyntax

    private fun spansFor(text: String) = computeComposerMarkdownSpans(text, palette, syntax)

    @Test
    fun headingsStyleMarkersAndTitleWhileIgnoringHashWithoutSpace() {
        val text = "## Fix **bold** `code`\n#NotHeading"
        val spans = spansFor(text)
        assertAllWithinBounds(text, spans)

        val markerRange = 0 until 3 // "## "
        assertTrue(spans.any { it.start == markerRange.first && it.end == markerRange.last + 1 && it.style.color == palette.overlay })
        val headingTitleStart = 3
        val headingLineEnd = text.indexOf('\n')
        assertTrue(spans.any { it.start == headingTitleStart && it.end == headingLineEnd && it.style.fontWeight == FontWeight.Bold && it.style.color == palette.accent })
        // Inline code inside heading is still monospace.
        val codeStart = text.indexOf("code")
        assertTrue(spans.any { it.start <= codeStart && it.end >= codeStart + 4 && it.style.fontFamily == FontFamily.Monospace })
        // "#NotHeading" without trailing space must NOT be styled as a heading.
        val notHeadingStart = text.indexOf("#NotHeading")
        assertFalse(spans.any { it.start >= notHeadingStart && it.style.fontWeight == FontWeight.Bold })
    }

    @Test
    fun inlineEmphasisStrikeCodeAndLinksPreserveExactOffsets() {
        val text = "Use **bold**, *italic*, ***both***, ~~strike~~, `val x = 1`, and [Modex](https://example.com)"
        val spans = spansFor(text)
        assertAllWithinBounds(text, spans)

        fun hasSpan(sub: String, predicate: (ComposerStyleSpan) -> Boolean): Boolean {
            val s = text.indexOf(sub)
            val e = s + sub.length
            return spans.any { it.start == s && it.end == e && predicate(it) }
        }

        assertTrue(hasSpan("bold") { it.style.fontWeight == FontWeight.Bold })
        assertTrue(hasSpan("italic") { it.style.fontStyle == FontStyle.Italic })
        assertTrue(hasSpan("both") { it.style.fontWeight == FontWeight.Bold && it.style.fontStyle == FontStyle.Italic })
        assertTrue(hasSpan("strike") { it.style.textDecoration == TextDecoration.LineThrough })
        assertTrue(hasSpan("val x = 1") { it.style.fontFamily == FontFamily.Monospace && it.style.background == palette.surface })
        assertTrue(hasSpan("Modex") { it.style.color == palette.accent && it.style.textDecoration == TextDecoration.Underline })
        assertTrue(hasSpan("https://example.com") { it.style.color == palette.subtext })
    }

    @Test
    fun intrawordUnderscoresDoNotTriggerItalicWhileStandaloneUnderscoresDo() {
        val text = "check foo_bar_baz and @path/my_file_name.kt plus _real italic_"
        val spans = spansFor(text)
        assertAllWithinBounds(text, spans)

        val snakeStart = text.indexOf("foo_bar_baz")
        val snakeEnd = text.indexOf("plus")
        assertFalse(spans.any { it.start in snakeStart until snakeEnd && it.style.fontStyle == FontStyle.Italic })

        val realStart = text.indexOf("real italic")
        assertTrue(spans.any { it.start == realStart && it.end == realStart + "real italic".length && it.style.fontStyle == FontStyle.Italic })

        val mathAndItalic = "2 * 3 + *emphasized*"
        val mathSpans = spansFor(mathAndItalic)
        assertAllWithinBounds(mathAndItalic, mathSpans)
        val empStart = mathAndItalic.indexOf("emphasized")
        assertTrue(mathSpans.any { it.start == empStart && it.end == empStart + "emphasized".length && it.style.fontStyle == FontStyle.Italic })
    }

    @Test
    fun fencedCodeBlocksSuppressInnerMarkdownEvenWhileUnclosed() {
        val closed = "```kotlin\n# not heading\n**not bold**\n```"
        val closedSpans = spansFor(closed)
        assertAllWithinBounds(closed, closedSpans)
        val bodyStart = closed.indexOf("# not heading")
        val bodyEnd = closed.lastIndexOf("\n```")
        assertTrue(closedSpans.any { it.start <= bodyStart && it.end >= bodyEnd && it.style.fontFamily == FontFamily.Monospace })
        assertFalse(closedSpans.any { it.start in bodyStart until bodyEnd && it.style.fontWeight == FontWeight.Bold })

        val unclosed = "```sh\necho **raw**"
        val unclosedSpans = spansFor(unclosed)
        assertAllWithinBounds(unclosed, unclosedSpans)
        val rawStart = unclosed.indexOf("echo")
        assertTrue(unclosedSpans.any { it.start <= rawStart && it.end == unclosed.length && it.style.fontFamily == FontFamily.Monospace })
        assertFalse(unclosedSpans.any { it.start >= rawStart && it.style.fontWeight == FontWeight.Bold })
    }

    @Test
    fun inlineCodeSuppressesInnerEmphasis() {
        val text = "Run `**not bold**` now"
        val spans = spansFor(text)
        assertAllWithinBounds(text, spans)
        assertFalse(spans.any { it.style.fontWeight == FontWeight.Bold })
        val innerStart = text.indexOf("**not bold**")
        assertTrue(spans.any { it.start == innerStart && it.end == innerStart + "**not bold**".length && it.style.fontFamily == FontFamily.Monospace })
    }

    @Test
    fun quotesListsCheckboxesAndDividersAreStyledCleanly() {
        val text = "> Quote text\n- Bullet\n1. Ordered\n- [x] Done\n---"
        val spans = spansFor(text)
        assertAllWithinBounds(text, spans)

        assertTrue(spans.any { it.start == 0 && it.end == 1 && it.style.color == palette.accent })
        val quoteBodyStart = text.indexOf("Quote text")
        assertTrue(spans.any { it.start == quoteBodyStart && it.end == quoteBodyStart + "Quote text".length && it.style.fontStyle == FontStyle.Italic })
        val bulletPos = text.indexOf("- Bullet")
        assertTrue(spans.any { it.start == bulletPos && it.end == bulletPos + 1 && it.style.color == palette.accent })
        val orderedPos = text.indexOf("1. Ordered")
        assertTrue(spans.any { it.start == orderedPos && it.end == orderedPos + 2 && it.style.color == palette.accent })
        val checkPos = text.indexOf("[x]")
        assertTrue(spans.any { it.start == checkPos && it.end == checkPos + 3 && it.style.color == palette.success })
        val hrPos = text.indexOf("---")
        assertTrue(spans.any { it.start == hrPos && it.end == hrPos + 3 && it.style.color == palette.overlay })
    }

    @Test
    fun emptyAndOversizedInputsBailOutSafely() {
        assertEquals(emptyList<ComposerStyleSpan>(), spansFor(""))
        val huge = "**bold** ".repeat(COMPOSER_MARKDOWN_LIMIT / 4)
        assertEquals(emptyList<ComposerStyleSpan>(), spansFor(huge))
    }

    @Test
    fun fourBackticksAndInlineCodeInsideBlockquoteStyleCorrectly() {
        val text = "> Quote with `upright` and ````four````"
        val spans = spansFor(text)
        assertAllWithinBounds(text, spans)

        val uprightStart = text.indexOf("upright")
        assertTrue(spans.any { it.start == uprightStart && it.end == uprightStart + 7 && it.style.fontFamily == FontFamily.Monospace && it.style.fontStyle == FontStyle.Normal })
        val fourStart = text.indexOf("four")
        assertTrue(spans.any { it.start == fourStart && it.end == fourStart + 4 && it.style.fontFamily == FontFamily.Monospace })
    }

    @Test
    fun adversarialUnclosedDelimitersAndBackticksStayLinearAndFast() {
        val evil = "*a ".repeat(1000) + "````x".repeat(1000) + "_b ".repeat(1000) + "~~c ".repeat(1000)
        assertTrue(evil.length <= COMPOSER_MARKDOWN_LIMIT)
        val startNs = System.nanoTime()
        val spans = spansFor(evil)
        val elapsedMs = (System.nanoTime() - startNs) / 1_000_000L
        assertAllWithinBounds(evil, spans)
        assertTrue("Adversarial markdown scan took ${elapsedMs}ms (must be linear)", elapsedMs < 250L)
    }

    @Test
    fun fencedCodeBlocksInComposerReceiveLanguageSyntaxHighlighting() {
        val text = "```go\nfunc main() {\n\tfmt.Println(\"hi\")\n\treturn\n}\n```"
        val spans = spansFor(text)
        assertAllWithinBounds(text, spans)

        val funcPos = text.indexOf("func")
        assertTrue(spans.any { it.start == funcPos && it.end == funcPos + 4 && it.style.color == syntax.keyword })
        val printlnPos = text.indexOf("Println")
        assertTrue(spans.any { it.start == printlnPos && it.end == printlnPos + 7 && it.style.color == syntax.function })
        val hiPos = text.indexOf("\"hi\"")
        assertTrue(spans.any { it.start == hiPos && it.end == hiPos + 4 && it.style.color == syntax.string })

        // Unclosed fence while actively typing also highlights live.
        val typing = "```go\nreturn nil"
        val typingSpans = spansFor(typing)
        assertAllWithinBounds(typing, typingSpans)
        val nilPos = typing.indexOf("nil")
        assertTrue(typingSpans.any { it.start == nilPos && it.end == nilPos + 3 && it.style.color == syntax.number })
    }

    private fun assertAllWithinBounds(text: String, spans: List<ComposerStyleSpan>) {
        spans.forEach { span ->
            assertTrue("Invalid span $span for length ${text.length}", span.start >= 0 && span.end > span.start && span.end <= text.length)
        }
    }
}
