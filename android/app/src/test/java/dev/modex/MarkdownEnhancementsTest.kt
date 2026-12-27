package dev.modex

import org.commonmark.ext.gfm.tables.TableBlock
import org.commonmark.node.BlockQuote
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class MarkdownEnhancementsTest {
    @Test
    fun parseGitHubCalloutRecognizesAllFiveKinds() {
        val expected = listOf(
            "NOTE" to MarkdownCalloutKind.NOTE,
            "TIP" to MarkdownCalloutKind.TIP,
            "IMPORTANT" to MarkdownCalloutKind.IMPORTANT,
            "WARNING" to MarkdownCalloutKind.WARNING,
            "CAUTION" to MarkdownCalloutKind.CAUTION,
        )
        for ((marker, kind) in expected) {
            val parsed = parseGitHubCallout("[!$marker]\nBody for $marker")
            assertNotNull("Expected callout for $marker", parsed)
            assertEquals(kind, parsed!!.kind)
            assertEquals("Body for $marker", parsed.body)
        }
    }

    @Test
    fun parseGitHubCalloutIsCaseInsensitiveAndHandlesSameLineOrBlankBody() {
        val lower = parseGitHubCallout("[!note]\nLowercase body")
        assertEquals(MarkdownCalloutKind.NOTE, lower?.kind)
        assertEquals("Lowercase body", lower?.body)

        val mixed = parseGitHubCallout("[!ImPoRtAnT]   \n\nSecond line")
        assertEquals(MarkdownCalloutKind.IMPORTANT, mixed?.kind)
        assertEquals("Second line", mixed?.body)

        val sameLine = parseGitHubCallout("[!TiP] Try running the fast check first.\nThen ship.")
        assertEquals(MarkdownCalloutKind.TIP, sameLine?.kind)
        assertEquals("Try running the fast check first.\nThen ship.", sameLine?.body)

        val emptyBody = parseGitHubCallout("[!caution]")
        assertEquals(MarkdownCalloutKind.CAUTION, emptyBody?.kind)
        assertEquals("", emptyBody?.body)
    }

    @Test
    fun parseGitHubCalloutRejectsNonCalloutBlockQuotes() {
        assertNull(parseGitHubCallout("Just a regular quote"))
        assertNull(parseGitHubCallout("[!UNKNOWN]\nNope"))
        assertNull(parseGitHubCallout("Mention [!NOTE] mid-line"))
        assertNull(parseGitHubCallout("[!WARNING]attached"))
        assertNull(parseGitHubCallout(""))
        assertNull(parseGitHubCallout("   \n> [!NOTE]"))
    }

    @Test
    fun extractBlockQuoteCalloutHandlesMultiParagraphAndNonCalloutAst() {
        val calloutDoc = markdownDocument("> [!WARNING]\n>\n> Second paragraph.")
        val calloutNode = calloutDoc.firstChild as BlockQuote
        val header = extractBlockQuoteCallout(calloutNode)
        assertNotNull(header)
        assertEquals(MarkdownCalloutKind.WARNING, header!!.kind)
        assertEquals(0, header.firstParagraphSkipCount)
        assertTrue(header.skipFirstParagraph)

        val inlineDoc = markdownDocument("> [!NOTE]\n> First line with **bold**")
        val inlineHeader = extractBlockQuoteCallout(inlineDoc.firstChild as BlockQuote)
        assertNotNull(inlineHeader)
        assertEquals(MarkdownCalloutKind.NOTE, inlineHeader!!.kind)
        assertFalse(inlineHeader.skipFirstParagraph)
        assertEquals(2, inlineHeader.firstParagraphSkipCount)
        assertNull(inlineHeader.firstParagraphLeadingText)

        val sameLineDoc = markdownDocument("> [!TIP] Start here **now**")
        val sameLineHeader = extractBlockQuoteCallout(sameLineDoc.firstChild as BlockQuote)
        assertNotNull(sameLineHeader)
        assertEquals(MarkdownCalloutKind.TIP, sameLineHeader!!.kind)
        assertFalse(sameLineHeader.skipFirstParagraph)
        assertEquals(1, sameLineHeader.firstParagraphSkipCount)
        assertEquals("Start here ", sameLineHeader.firstParagraphLeadingText)

        val attachedDoc = markdownDocument("> [!NOTE]**bold**")
        assertNull(extractBlockQuoteCallout(attachedDoc.firstChild as BlockQuote))

        val plainDoc = markdownDocument("> Ordinary blockquote")
        assertNull(extractBlockQuoteCallout(plainDoc.firstChild as BlockQuote))
    }

    @Test
    fun splitDetailsBlocksParsesClosedAndOpenDetails() {
        val md = """
            Intro

            <details>
            <summary>Build logs</summary>

            All **green**.
            </details>

            Outro
        """.trimIndent()
        val segments = splitDetailsBlocks(md)
        assertEquals(3, segments.size)
        assertEquals("Intro", (segments[0] as MarkdownSegment.Markdown).text.trim())
        val details = segments[1] as MarkdownSegment.Details
        assertEquals("Build logs", details.summary)
        assertEquals("All **green**.", details.body.trim())
        assertFalse(details.openByDefault)
        assertTrue(details.isClosed)
        assertEquals("Outro", (segments[2] as MarkdownSegment.Markdown).text.trim())

        val openCases = listOf(
            "<details open><summary>A</summary>B</details>",
            "<details open=\"\"><summary>A</summary>B</details>",
            "<details class=\"x\" open=\"open\"><summary>A</summary>B</details>",
        )
        for (input in openCases) {
            val single = splitDetailsBlocks(input).single() as MarkdownSegment.Details
            assertTrue("Expected openByDefault for: $input", single.openByDefault)
            assertTrue(single.isClosed)
            assertEquals("A", single.summary)
            assertEquals("B", single.body)
        }

        val falseOpen = splitDetailsBlocks("<details data-note=\"open\"><summary>A</summary>B</details>")
            .single() as MarkdownSegment.Details
        assertFalse(falseOpen.openByDefault)
    }

    @Test
    fun splitDetailsBlocksHandlesUnclosedNestedAndMissingSummary() {
        val unclosed = splitDetailsBlocks("<details>\n<summary>Streaming</summary>\nPartial body")
        assertEquals(1, unclosed.size)
        val unclosedDetails = unclosed[0] as MarkdownSegment.Details
        assertEquals("Streaming", unclosedDetails.summary)
        assertEquals("Partial body", unclosedDetails.body.trim())
        assertFalse(unclosedDetails.isClosed)

        val unclosedSummary = splitDetailsBlocks("<details>\n<summary>Half title\nBody line")
        val partialDetails = unclosedSummary.single() as MarkdownSegment.Details
        assertEquals("Half title", partialDetails.summary)
        assertEquals("Body line", partialDetails.body)
        assertFalse(partialDetails.isClosed)

        val nested = splitDetailsBlocks(
            "<details>\n<summary>Outer</summary>\nBefore\n<details>\n<summary>Inner</summary>\nDeep\n</details>\nAfter\n</details>",
        )
        val outer = nested.single() as MarkdownSegment.Details
        assertEquals("Outer", outer.summary)
        assertTrue(outer.isClosed)
        val innerSegments = splitDetailsBlocks(outer.body)
        assertEquals(3, innerSegments.size)
        val inner = innerSegments[1] as MarkdownSegment.Details
        assertEquals("Inner", inner.summary)
        assertEquals("Deep", inner.body.trim())
        assertTrue(inner.isClosed)

        val missingSummaryWithNested = splitDetailsBlocks(
            "<details>\n<details>\n<summary>Inner Only</summary>\nDeep\n</details>\n</details>",
        )
        val outerNoSummary = missingSummaryWithNested.single() as MarkdownSegment.Details
        assertEquals("", outerNoSummary.summary)
        assertTrue(outerNoSummary.isClosed)
        val innerFromNoSummary = splitDetailsBlocks(outerNoSummary.body)
            .filterIsInstance<MarkdownSegment.Details>()
            .single()
        assertEquals("Inner Only", innerFromNoSummary.summary)
    }

    @Test
    fun splitDetailsBlocksIgnoresTagsInsideFencedCodeBlocks() {
        val md = """
            ```html
            <details>
            <summary>Example</summary>
            </details>
            ```

            <details>
            <summary>Real</summary>

            ~~~html
            </details>
            ~~~

            Still inside
            </details>
        """.trimIndent()
        val segments = splitDetailsBlocks(md)
        assertEquals(2, segments.size)
        assertTrue((segments[0] as MarkdownSegment.Markdown).text.contains("```html"))
        val real = segments[1] as MarkdownSegment.Details
        assertEquals("Real", real.summary)
        assertTrue(real.isClosed)
        assertTrue(real.body.contains("Still inside"))
        assertTrue(real.body.contains("~~~html"))
    }

    @Test
    fun splitDetailsBlocksRunsLinearlyOnManyUnclosedTags() {
        val many = "<details>\n<summary>Item</summary>\n".repeat(120)
        val startNs = System.nanoTime()
        val segments = splitDetailsBlocks(many)
        val elapsedMs = (System.nanoTime() - startNs) / 1_000_000L
        assertEquals(1, segments.size)
        assertFalse((segments[0] as MarkdownSegment.Details).isClosed)
        assertTrue("Expected linear parse (< 250ms), took ${elapsedMs}ms", elapsedMs < 250L)
    }

    @Test
    fun splitDetailsBlocksIgnoresUnmatchedBacktickBeforeDetails() {
        val withBlankLine = """
            Here is a stray ` backtick in prose.

            <details>
            <summary>Logs</summary>

            All good.
            </details>
        """.trimIndent()
        val blankSegs = splitDetailsBlocks(withBlankLine)
        assertEquals(2, blankSegs.size)
        val blankDetails = blankSegs[1] as MarkdownSegment.Details
        assertEquals("Logs", blankDetails.summary)
        assertEquals("All good.", blankDetails.body.trim())
        assertTrue(blankDetails.isClosed)

        val noBlankLineWithInnerStray = """
            Stray ` right before
            <details>
            <summary>Inner</summary>
            Another stray ` inside
            </details>
        """.trimIndent()
        val noBlankSegs = splitDetailsBlocks(noBlankLineWithInnerStray)
        assertEquals(2, noBlankSegs.size)
        val noBlankDetails = noBlankSegs[1] as MarkdownSegment.Details
        assertEquals("Inner", noBlankDetails.summary)
        assertTrue(noBlankDetails.isClosed)
        assertTrue(noBlankDetails.body.contains("Another stray ` inside"))

        val withFenceBacktick = """
            Unmatched ` before fence
            ```text
            `
            ```
            <details>
            <summary>After fence</summary>
            Done
            </details>
        """.trimIndent()
        val fenceSegs = splitDetailsBlocks(withFenceBacktick)
        assertEquals(2, fenceSegs.size)
        assertEquals("After fence", (fenceSegs[1] as MarkdownSegment.Details).summary)

        val unmatchedDouble = "Unmatched `` span\n\n<details>\n<summary>Two</summary>\nOk\n</details>"
        val doubleSegs = splitDetailsBlocks(unmatchedDouble)
        assertEquals(2, doubleSegs.size)
        assertEquals("Two", (doubleSegs[1] as MarkdownSegment.Details).summary)

        val realInlineCode = "Literal `<details><summary>Fake</summary>x</details>` and `</details>`"
        val inlineSegs = splitDetailsBlocks(realInlineCode)
        assertEquals(1, inlineSegs.size)
        assertTrue(inlineSegs[0] is MarkdownSegment.Markdown)
    }

    @Test
    fun splitDetailsBlocksRunsLinearlyOnManyUnmatchedBackticks() {
        val distinctRuns = (1..80).joinToString(" ") { "`".repeat(it) }
        val md = "$distinctRuns\n\n<details>\n<summary>Ok</summary>\nBody\n</details>"
        val startNs = System.nanoTime()
        val segments = splitDetailsBlocks(md)
        val elapsedMs = (System.nanoTime() - startNs) / 1_000_000L
        assertEquals(2, segments.size)
        assertEquals("Ok", (segments[1] as MarkdownSegment.Details).summary)
        assertTrue("Expected linear parse (< 250ms), took ${elapsedMs}ms", elapsedMs < 250L)
    }

    @Test
    fun shouldAutoExpandDetailsForSearchMatchesNormalizedBody() {
        assertFalse(shouldAutoExpandDetailsForSearch("", "query"))
        assertFalse(shouldAutoExpandDetailsForSearch("Some body", ""))
        assertFalse(shouldAutoExpandDetailsForSearch("Some body", "   "))
        assertFalse(shouldAutoExpandDetailsForSearch("Some body", "missing"))
        assertTrue(shouldAutoExpandDetailsForSearch("Build failed on step 3", "FAILED"))
        assertTrue(shouldAutoExpandDetailsForSearch("Chuẩn ho\u0300a và HÒA bình", "hoà"))
        assertTrue(shouldAutoExpandDetailsForSearch("Kiểm tra khoẻ không", "khỏe"))
    }

    @Test
    fun serializeTableMarkdownHandlesPipesNewlinesUnevenRowsAndEmpty() {
        assertEquals("", serializeTableMarkdown(emptyList()))
        assertEquals("", serializeTableMarkdown(listOf(emptyList())))

        val headerOnly = serializeTableMarkdown(listOf(listOf("Col A", "Col B")))
        assertEquals("| Col A | Col B |\n| --- | --- |", headerOnly)

        val rows = listOf(
            listOf("Name", "Notes", "Flag"),
            listOf("a|b", "line 1\r\nline 2", "c\\d"),
            listOf("e\\|f"),
        )
        assertEquals(
            "| Name | Notes | Flag |\n" +
                "| --- | --- | --- |\n" +
                "| a\\|b | line 1<br>line 2 | c\\\\d |\n" +
                "| e\\\\\\|f |  |  |",
            serializeTableMarkdown(rows),
        )
    }

    @Test
    fun serializeTableCsvFollowsRfc4180Escaping() {
        assertEquals("", serializeTableCsv(emptyList()))
        assertEquals("", serializeTableCsv(listOf(emptyList())))

        val rows = listOf(
            listOf("Name", "Note", "Empty", "Multi"),
            listOf("plain", "a,b", "", "say \"hi\""),
            listOf("lf\nbreak", "cr\rbreak", "crlf\r\nbreak", "x"),
            listOf("short"),
        )
        assertEquals(
            "Name,Note,Empty,Multi\r\n" +
                "plain,\"a,b\",,\"say \"\"hi\"\"\"\r\n" +
                "\"lf\nbreak\",\"cr\rbreak\",\"crlf\r\nbreak\",x\r\n" +
                "short,,,",
            serializeTableCsv(rows),
        )
    }

    @Test
    fun extractTableRowsReadsPlainTextFromCommonMarkTableAst() {
        val doc = markdownDocument(
            "| Key | Value |\n" +
                "| --- | --- |\n" +
                "| **name** | `modex` |\n" +
                "| link | [docs](https://example.com) |",
        )
        val table = doc.firstChild as TableBlock
        val rows = extractTableRows(table)
        assertEquals(
            listOf(
                listOf("Key", "Value"),
                listOf("name", "modex"),
                listOf("link", "docs"),
            ),
            rows,
        )
    }
}
