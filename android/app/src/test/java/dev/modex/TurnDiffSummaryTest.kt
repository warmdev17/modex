package dev.modex

import org.junit.Assert.*
import org.junit.Test

class TurnDiffSummaryTest {
    @Test fun parsesUnifiedDiffRowsAndCountsAdditionsAndDeletions() {
        val diff = """
            --- a/taolao.sh
            +++ b/taolao.sh
            @@ -1,3 +1,4 @@
             #!/usr/bin/env bash
            -echo old
            +set -euo pipefail
            +echo new
             exit 0
        """.trimIndent()
        val (added, removed, rows) = parseUnifiedDiffRows(diff)
        assertEquals(2, added)
        assertEquals(1, removed)
        assertEquals(2, rows.count { it.kind == DiffRowKind.ADD })
        assertEquals(1, rows.count { it.kind == DiffRowKind.DEL })
        assertEquals(1, rows.count { it.kind == DiffRowKind.HUNK })
        val addedLines = rows.filter { it.kind == DiffRowKind.ADD }
        assertEquals(2, addedLines[0].lineNumber)
        assertEquals(3, addedLines[1].lineNumber)
    }

    @Test fun summarizesMultipleFileChangesAcrossTurn() {
        val entries = listOf(
            ChatEntry(
                id = "fc1",
                role = "file_change",
                status = "completed",
                command = "taolao.sh",
                text = "+line 1\n+line 2\n+line 3",
            ),
            ChatEntry(
                id = "fc2",
                role = "file_change",
                status = "completed",
                command = "README.md",
                text = "-old\n+new",
            ),
        )
        val summary = summarizeTurnFileChanges(entries)!!
        assertEquals(2, summary.files.size)
        assertEquals(4, summary.totalAdded)
        assertEquals(1, summary.totalRemoved)
        assertEquals("taolao.sh", summary.files[0].path)
        assertEquals(3, summary.files[0].added)
        assertEquals(0, summary.files[0].removed)
        assertEquals("README.md", summary.files[1].path)
        assertEquals(1, summary.files[1].added)
        assertEquals(1, summary.files[1].removed)
    }

    @Test fun syntaxHighlighterPreservesExactSourceTextAndHandlesOversizedInput() {
        val kotlin = "fun greet(name: String) = \"Hello \$name\" // comment\nval count = 42"
        val highlighted = highlightCode(kotlin, "kotlin")
        assertEquals(kotlin, highlighted.text)
        assertTrue(highlighted.spanStyles.isNotEmpty())

        val bash = "#!/usr/bin/env bash\nset -euo pipefail\necho \"hi\""
        val bashHighlighted = highlightCode(bash, "taolao.sh")
        assertEquals(bash, bashHighlighted.text)
        assertTrue(bashHighlighted.spanStyles.isNotEmpty())

        val oversized = "a".repeat(70_000)
        val safe = highlightCode(oversized, "kt")
        assertEquals(oversized, safe.text)
        assertTrue(safe.spanStyles.isEmpty())
    }

    @Test fun summaryKeyStaysStableAsMoreFileChangesJoinSameBatch() {
        val first = ChatEntry(id = "fc1", role = "file_change", status = "completed", turnId = "t1", command = "a.go", text = "+a")
        val second = ChatEntry(id = "fc2", role = "file_change", status = "completed", turnId = "t1", command = "b.go", text = "+b")
        val third = ChatEntry(id = "fc3", role = "file_change", status = "completed", turnId = "t1", command = "a.go", text = "+a2")

        val s1 = summarizeTurnFileChanges(listOf(first))!!
        val s2 = summarizeTurnFileChanges(listOf(first, second))!!
        val s3 = summarizeTurnFileChanges(listOf(first, second, third))!!

        assertEquals(s1.key, s2.key)
        assertEquals(s1.key, s3.key)
        assertEquals(2, s3.files.size)
        assertEquals(3, s3.totalAdded)
    }

    @Test fun highlightsUnifiedDiffLinesByFileExtensionWithPlainFallback() {
        val syntax = CatppuccinMochaSyntax
        val ktLine = highlightDiffLine("fun render(name: String) = \"hi\"", "ui/Sample.kt", DiffRowKind.ADD, syntax)
        assertEquals("fun render(name: String) = \"hi\"", ktLine.text)
        assertTrue(ktLine.spanStyles.any { it.item.color == syntax.keyword })
        assertTrue(ktLine.spanStyles.any { it.item.color == syntax.string })

        val goDeleted = highlightDiffLine("return nil // dropped", "internal/git.go", DiffRowKind.DEL, syntax)
        assertTrue(goDeleted.spanStyles.any { it.start == 0 && it.end >= 6 && it.item.color != syntax.diffDel })

        val hunk = highlightDiffLine("@@ -10,4 +10,5 @@ fun render()", "ui/Sample.kt", DiffRowKind.HUNK, syntax)
        assertTrue(hunk.spanStyles.any { it.start == 0 && it.item.color == syntax.diffHunk })

        val plainAdd = highlightDiffLine("plain readme line", "NOTES.txt", DiffRowKind.ADD, syntax)
        assertEquals(1, plainAdd.spanStyles.size)
        assertEquals(syntax.diffAdd, plainAdd.spanStyles.single().item.color)
    }

    @Test fun formatsDiffRowTextAndPaginatesLargeDiffs() {
        val syntax = CatppuccinMochaSyntax
        val addRow = DiffRow(lineNumber = 42, kind = DiffRowKind.ADD, text = "+val x = \"ok\"")
        val formattedAdd = buildFormattedDiffRowText(
            row = addRow,
            lineNumWidth = 3,
            languageHint = "ui/Sample.kt",
            syntax = syntax,
            baseTextColor = Mocha.Text,
            subtextColor = Mocha.Subtext,
        )
        assertEquals(" 42 + val x = \"ok\"", formattedAdd.text)
        assertTrue(formattedAdd.spanStyles.any { it.item.color == syntax.diffAdd })
        assertTrue(formattedAdd.spanStyles.any { it.item.color == syntax.keyword })
        assertTrue(formattedAdd.spanStyles.any { it.item.color == syntax.string })

        val delRow = DiffRow(lineNumber = 7, kind = DiffRowKind.DEL, text = "-return nil")
        val formattedDel = buildFormattedDiffRowText(
            row = delRow,
            lineNumWidth = 3,
            languageHint = "internal/git.go",
            syntax = syntax,
            baseTextColor = Mocha.Text,
            subtextColor = Mocha.Subtext,
        )
        assertEquals("  7 - return nil", formattedDel.text)
        assertTrue(formattedDel.spanStyles.any { it.item.color == syntax.diffDel })

        val hunkRow = DiffRow(lineNumber = null, kind = DiffRowKind.HUNK, text = "@@ -1,2 +1,3 @@ fun demo()")
        val formattedHunk = buildFormattedDiffRowText(
            row = hunkRow,
            lineNumWidth = 4,
            languageHint = "ui/Sample.kt",
            syntax = syntax,
            baseTextColor = Mocha.Text,
            subtextColor = Mocha.Subtext,
        )
        assertEquals("     @@ -1,2 +1,3 @@ fun demo()", formattedHunk.text)
        assertTrue(formattedHunk.spanStyles.any { it.item.color == syntax.diffHunk })

        assertEquals(INITIAL_DIFF_VISIBLE_ROWS + DIFF_PAGE_INCREMENT, nextDiffVisibleCount(INITIAL_DIFF_VISIBLE_ROWS, 800))
        assertEquals(800, nextDiffVisibleCount(750, 800))
    }
}
