package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

class V125FeaturesTest {
    @Test
    fun filterGitFileEntriesAndCountsMatchAllStatusBuckets() {
        val staged = listOf(
            GitFileEntry(path = "a.kt", status = "M", staged = true),
            GitFileEntry(path = "b.kt", status = "A", staged = true),
        )
        val unstaged = listOf(
            GitFileEntry(path = "c.kt", status = "M", staged = false, untracked = false),
            GitFileEntry(path = "d.kt", status = "D", staged = false, untracked = false),
            GitFileEntry(path = "e.kt", status = "?", staged = false, untracked = true),
            GitFileEntry(path = "f.kt", status = "?", staged = false, untracked = false),
        )

        assertEquals(staged to unstaged, filterGitFileEntries(staged, unstaged, GitStatusFilter.ALL))
        assertEquals(staged to emptyList<GitFileEntry>(), filterGitFileEntries(staged, unstaged, GitStatusFilter.STAGED))
        assertEquals(
            emptyList<GitFileEntry>() to listOf(unstaged[0], unstaged[1]),
            filterGitFileEntries(staged, unstaged, GitStatusFilter.MODIFIED),
        )
        assertEquals(
            emptyList<GitFileEntry>() to listOf(unstaged[2], unstaged[3]),
            filterGitFileEntries(staged, unstaged, GitStatusFilter.UNTRACKED),
        )

        assertEquals(6, countGitFilesForFilter(staged, unstaged, GitStatusFilter.ALL))
        assertEquals(2, countGitFilesForFilter(staged, unstaged, GitStatusFilter.STAGED))
        assertEquals(2, countGitFilesForFilter(staged, unstaged, GitStatusFilter.MODIFIED))
        assertEquals(2, countGitFilesForFilter(staged, unstaged, GitStatusFilter.UNTRACKED))
    }

    @Test
    fun findDiffHunkIndicesAndStepCursorHandleEmptyAndMultiHunkDiffs() {
        assertTrue(findDiffHunkIndices(emptyList()).isEmpty())
        assertEquals(0, stepDiffHunkCursor(0, 0, 1))
        assertEquals(0, stepDiffHunkCursor(2, 0, -1))

        val diff = """
            diff --git a/App.kt b/App.kt
            index 111..222 100644
            --- a/App.kt
            +++ b/App.kt
            @@ -1,3 +1,3 @@ fun one()
             line1
            -old1
            +new1
            @@ -20,2 +20,3 @@ fun two()
             line20
            +added21
             line22
            @@ -50,2 +51,2 @@ fun three()
            -old50
            +new50
        """.trimIndent()
        val rows = parseUnifiedDiffRows(diff).third
        val hunks = findDiffHunkIndices(rows)
        assertEquals(3, hunks.size)
        assertTrue(hunks.all { rows[it].kind == DiffRowKind.HUNK })
        assertEquals(listOf(0, 4, 8), hunks)

        assertEquals(0, stepDiffHunkCursor(0, 3, -1))
        assertEquals(1, stepDiffHunkCursor(0, 3, 1))
        assertEquals(2, stepDiffHunkCursor(1, 3, 1))
        assertEquals(2, stepDiffHunkCursor(2, 3, 1))
        assertEquals(1, stepDiffHunkCursor(2, 3, -1))
        assertEquals(0, stepDiffHunkCursor(9, 3, -5))
    }

    @Test
    fun buildDraftReviewPromptsAreNonEmptyBoundedAndReviewOnly() {
        val hugeDiff = buildString {
            appendLine("@@ -1,1 +1,100 @@")
            repeat(400) { idx -> appendLine("+val line$idx = \"${"x".repeat(20)}\"") }
        }
        val boundedPrompt = buildDraftDiffReviewPrompt(
            path = "android/app/src/Foo.kt",
            staged = true,
            untracked = false,
            diffText = hugeDiff,
            maxDiffChars = 600,
        )
        assertTrue(boundedPrompt.isNotBlank())
        assertTrue(boundedPrompt.contains("android/app/src/Foo.kt"))
        assertTrue(boundedPrompt.contains("staged"))
        assertTrue(boundedPrompt.contains("…[truncated]"))
        assertTrue(boundedPrompt.contains("do not edit files"))
        assertTrue(boundedPrompt.length < 950)

        val emptyStaged = buildDraftDiffReviewPrompt(" ", staged = true, untracked = false, diffText = "")
        assertTrue(emptyStaged.contains("`file`"))
        assertTrue(emptyStaged.contains("git diff --cached -- file"))

        val emptyUntracked = buildDraftDiffReviewPrompt("new.kt", staged = false, untracked = true, diffText = "")
        assertTrue(emptyUntracked.contains("untracked"))
        assertTrue(emptyUntracked.contains("Read `new.kt`"))

        val manyFiles = (1..30).map { i ->
            GitFileEntry(
                path = "src/File$i.kt",
                status = if (i % 3 == 0) "?" else "M",
                staged = i <= 5,
                untracked = i % 3 == 0,
            )
        }
        val changesPrompt = buildDraftChangesReviewPrompt("feat/diff-pro", manyFiles)
        assertTrue(changesPrompt.contains("feat/diff-pro"))
        assertTrue(changesPrompt.contains("src/File1.kt"))
        assertTrue(changesPrompt.contains("src/File25.kt"))
        assertFalse(changesPrompt.contains("src/File26.kt"))
        assertTrue(changesPrompt.contains("…and 5 more files"))
        assertTrue(changesPrompt.contains("do not edit files"))

        val emptyChanges = buildDraftChangesReviewPrompt("", emptyList())
        assertTrue(emptyChanges.isNotBlank())
        assertTrue(emptyChanges.contains("git status"))
    }

    @Test
    fun expandPromptSnippetExpandsKnownVariablesAndPreservesLiterals() {
        assertEquals("plain prompt", expandPromptSnippet("plain prompt", branch = "main"))
        assertEquals(
            "Review main in /repo/modex with Codex (keep {{ticket}})",
            expandPromptSnippet(
                "Review {{branch}} in {{ workspace }} with {{agent}} (keep {{ticket}})",
                branch = "main",
                workspace = "/repo/modex",
                agent = "Codex",
            ),
        )
        assertEquals(
            "Review {{branch}} in /repo/modex with {{agent}}",
            expandPromptSnippet(
                "Review {{branch}} in {{workspace}} with {{agent}}",
                branch = "   ",
                workspace = "/repo/modex",
                agent = "",
            ),
        )
        assertEquals(
            "Path is /tmp/\$1\\dir",
            expandPromptSnippet("Path is {{workspace}}", workspace = "/tmp/\$1\\dir"),
        )
    }

    @Test
    fun promptSnippetPinnedBackwardCompatSortingToggleAndMovePreserveOrder() {
        val legacyJson = """
            [
              {"name":"alpha","title":"Alpha","body":"First body","tags":["one"],"updated_at_ms":10},
              {"name":"beta","title":"Beta","body":"Second body","tags":[],"updated_at_ms":20}
            ]
        """.trimIndent()
        val legacyParsed = parsePromptSnippets(legacyJson)
        assertEquals(2, legacyParsed.size)
        assertFalse(legacyParsed[0].pinned)
        assertFalse(legacyParsed[1].pinned)

        val mixed = listOf(
            PromptSnippet("a", body = "A", pinned = false),
            PromptSnippet("b", body = "B", pinned = true),
            PromptSnippet("c", body = "C", pinned = false),
            PromptSnippet("d", body = "D", pinned = true),
        )
        val roundTripped = parsePromptSnippets(serializePromptSnippets(mixed))
        assertEquals(mixed, roundTripped)

        // Stable pin-first sorting preserves relative order inside both groups.
        assertEquals(listOf("b", "d", "a", "c"), sortPromptSnippets(mixed).map { it.name })

        // Toggle pin promotes newly pinned item into pinned group and keeps unpinned relative order.
        val afterPinC = togglePromptSnippetPin(sortPromptSnippets(mixed), "c")
        assertEquals(listOf("b", "d", "c", "a"), afterPinC.map { it.name })
        assertTrue(afterPinC.first { it.name == "c" }.pinned)

        // Toggle pin off returns item to unpinned group.
        val afterUnpinB = togglePromptSnippetPin(afterPinC, "b")
        assertEquals(listOf("d", "c", "b", "a"), afterUnpinB.map { it.name })
        assertFalse(afterUnpinB.first { it.name == "b" }.pinned)

        // Unknown slug or zero delta is a safe no-op.
        assertSame(afterUnpinB, togglePromptSnippetPin(afterUnpinB, "missing"))
        assertSame(afterUnpinB, movePromptSnippet(afterUnpinB, "d", 0))
        assertSame(afterUnpinB, movePromptSnippet(afterUnpinB, "missing", 1))

        // Reorder within pinned group without leaking into unpinned group.
        val pinnedMovedDown = movePromptSnippet(afterUnpinB, "d", 1)
        assertEquals(listOf("c", "d", "b", "a"), pinnedMovedDown.map { it.name })
        assertSame(pinnedMovedDown, movePromptSnippet(pinnedMovedDown, "d", 1))
        assertSame(pinnedMovedDown, movePromptSnippet(pinnedMovedDown, "c", -1))

        // Reorder within unpinned group without crossing above pinned items.
        assertSame(pinnedMovedDown, movePromptSnippet(pinnedMovedDown, "b", -1))
        val unpinnedMovedUp = movePromptSnippet(pinnedMovedDown, "a", -1)
        assertEquals(listOf("c", "d", "a", "b"), unpinnedMovedUp.map { it.name })
        assertSame(unpinnedMovedUp, movePromptSnippet(unpinnedMovedUp, "b", 1))
    }

    @Test
    fun classifyInsightToolEntryCoversAllSixCategories() {
        assertEquals(InsightToolCategory.READ, classifyInsightToolEntry(ChatEntry(role = "command", command = "cat src/Main.kt")))
        assertEquals(InsightToolCategory.READ, classifyInsightToolEntry(ChatEntry(role = "command", command = "bash -lc 'head -n 20 app.go'")))
        assertEquals(InsightToolCategory.READ, classifyInsightToolEntry(ChatEntry(role = "command", command = "git diff --stat")))
        assertEquals(InsightToolCategory.READ, classifyInsightToolEntry(ChatEntry(role = "command", activity = "Read Main.kt")))
        assertEquals(InsightToolCategory.READ, classifyInsightToolEntry(ChatEntry(role = "command", activity = "List files in src")))

        assertEquals(InsightToolCategory.EDIT, classifyInsightToolEntry(ChatEntry(role = "file_change", command = "a.kt")))
        assertEquals(InsightToolCategory.EDIT, classifyInsightToolEntry(ChatEntry(role = "command", command = "sed -i 's/a/b/' file.txt")))
        assertEquals(InsightToolCategory.EDIT, classifyInsightToolEntry(ChatEntry(role = "command", command = "apply_patch patch.diff")))

        assertEquals(InsightToolCategory.SHELL, classifyInsightToolEntry(ChatEntry(role = "command", command = "go test ./...")))
        assertEquals(InsightToolCategory.SHELL, classifyInsightToolEntry(ChatEntry(role = "command", command = "pytest -q")))

        assertEquals(InsightToolCategory.SEARCH, classifyInsightToolEntry(ChatEntry(role = "web", command = "Searched docs")))
        assertEquals(InsightToolCategory.SEARCH, classifyInsightToolEntry(ChatEntry(role = "command", command = "rg 'foo' src")))
        assertEquals(InsightToolCategory.SEARCH, classifyInsightToolEntry(ChatEntry(role = "command", command = "bash -lc \"find . -name '*.kt'\"")))
        assertEquals(InsightToolCategory.SEARCH, classifyInsightToolEntry(ChatEntry(role = "command", activity = "Search foo in src")))

        assertEquals(InsightToolCategory.MCP, classifyInsightToolEntry(ChatEntry(role = "command", command = "mcp__github__list_issues")))
        assertEquals(InsightToolCategory.MCP, classifyInsightToolEntry(ChatEntry(role = "command", command = "call_mcp_tool context")))
        assertEquals(InsightToolCategory.MCP, classifyInsightToolEntry(ChatEntry(role = "command", command = "read_resource uri")))
        assertEquals(InsightToolCategory.MCP, classifyInsightToolEntry(ChatEntry(role = "command", activity = "mcp:context")))

        assertEquals(InsightToolCategory.OTHER, classifyInsightToolEntry(ChatEntry(role = "command", command = "   ", activity = "")))
        assertEquals(InsightToolCategory.OTHER, classifyInsightToolEntry(ChatEntry(role = "Codex", text = "hello")))

        val insights = computeSessionInsights(
            messages = listOf(
                ChatEntry(id = "c1", role = "command", command = "cat a.kt", status = "completed", turnId = "t1"),
                ChatEntry(id = "f1", role = "file_change", command = "a.kt", text = "@@ -1 +1 @@\n-a\n+b", status = "completed", turnId = "t1"),
                ChatEntry(id = "c2", role = "command", command = "go test", status = "completed", turnId = "t1"),
                ChatEntry(id = "w1", role = "web", command = "docs", status = "completed", turnId = "t1"),
                ChatEntry(id = "c3", role = "command", command = "mcp__repo__query", status = "completed", turnId = "t1"),
                ChatEntry(id = "c4", role = "command", command = "", status = "completed", turnId = "t1"),
            ),
            sessionStatus = null,
        )
        assertEquals(
            listOf(
                InsightToolCategory.READ,
                InsightToolCategory.EDIT,
                InsightToolCategory.SHELL,
                InsightToolCategory.SEARCH,
                InsightToolCategory.MCP,
                InsightToolCategory.OTHER,
            ),
            insights.toolCategoryCounts.keys.toList(),
        )
        assertTrue(insights.toolCategoryCounts.values.all { it == 1 })
    }

    @Test
    fun formatSessionInsightsMarkdownHandlesEmptyAndPopulatedInsights() {
        val emptyMd = formatSessionInsightsMarkdown(SessionInsights())
        assertTrue(emptyMd.startsWith("## Session insights"))
        assertTrue(emptyMd.contains("No activity metrics recorded yet"))

        val populated = SessionInsights(
            contextUsedTokens = 150_000L,
            contextWindowTokens = 200_000L,
            totalTokens = 320_000L,
            contextUsagePercent = 75f,
            turnCount = 2,
            messageCount = 4,
            turnDurationsMs = listOf(12_000L, 10_000L),
            avgTurnDurationMs = 11_000L,
            toolSuccessCount = 5,
            toolFailedCount = 1,
            toolOtherCount = 0,
            diffAddedLines = 12,
            diffDeletedLines = 4,
            diffFilesCount = 1,
            toolCategoryCounts = linkedMapOf(
                InsightToolCategory.READ to 2,
                InsightToolCategory.EDIT to 1,
                InsightToolCategory.SHELL to 3,
            ),
        )
        val md = formatSessionInsightsMarkdown(populated)
        assertTrue(md.contains("## Session insights"))
        assertTrue(md.contains("**Context:** 75% (150,000 / 200,000)"))
        assertTrue(md.contains("**Total tokens:** 320k"))
        assertTrue(md.contains("**Turns:** 2 (avg 11s)"))
        assertTrue(md.contains("**Tools:** 6 (5 ok, 1 failed, 0 other)"))
        assertTrue(md.contains("**Tool categories:** Read: 2, Edit: 1, Shell: 3"))
        assertTrue(md.contains("**Diff:** 1 file (+12 -4)"))
        assertTrue(md.contains("**Max turn duration:** 12s"))

        val noContext = formatSessionInsightsMarkdown(SessionInsights(turnCount = 1, messageCount = 2))
        assertTrue(noContext.contains("**Context:** Unavailable"))
        assertTrue(noContext.contains("**Turns:** 1 (2 messages)"))
        assertTrue(noContext.contains("**Diff:** 0 files (+0 -0)"))
    }

    private fun assertWordDiffPartitionInvariant(line: String, spans: List<WordDiffSpan>) {
        if (line.isEmpty()) {
            assertTrue("Expected empty spans for empty line", spans.isEmpty())
            return
        }
        assertTrue("Expected non-empty spans for non-empty line", spans.isNotEmpty())
        assertEquals(0, spans.first().start)
        assertEquals(line.length, spans.last().end)
        for (i in spans.indices) {
            assertTrue("Span end must exceed start: ${spans[i]}", spans[i].end > spans[i].start)
            if (i > 0) {
                assertEquals("Spans must be contiguous", spans[i - 1].end, spans[i].start)
                assertTrue("Adjacent spans must alternate changed flag", spans[i - 1].changed != spans[i].changed)
            }
        }
        assertEquals(line, spans.joinToString("") { line.substring(it.start, it.end) })
    }

    @Test
    fun computeWordDiffHandlesIdenticalEmptySingleMultiUnicodeAndBounds() {
        assertEquals(600, MAX_WORD_DIFF_LINE_CHARS)
        assertEquals(220, MAX_WORD_DIFF_TOKENS)

        // Identical and empty pairs.
        val same = computeWordDiff("same line", "same line")
        assertNotNull(same)
        assertWordDiffPartitionInvariant("same line", same!!.left)
        assertWordDiffPartitionInvariant("same line", same.right)
        assertEquals(listOf(WordDiffSpan(0, 9, changed = false)), same.left)
        assertEquals(listOf(WordDiffSpan(0, 9, changed = false)), same.right)

        val emptyToAdded = computeWordDiff("", "added")
        assertNotNull(emptyToAdded)
        assertTrue(emptyToAdded!!.left.isEmpty())
        assertEquals(listOf(WordDiffSpan(0, 5, changed = true)), emptyToAdded.right)

        val removedToEmpty = computeWordDiff("removed", "")
        assertNotNull(removedToEmpty)
        assertEquals(listOf(WordDiffSpan(0, 7, changed = true)), removedToEmpty!!.left)
        assertTrue(removedToEmpty.right.isEmpty())

        val bothEmpty = computeWordDiff("", "")
        assertNotNull(bothEmpty)
        assertTrue(bothEmpty!!.left.isEmpty())
        assertTrue(bothEmpty.right.isEmpty())

        // Single-token change.
        val oldSingle = "const oldValue = 42;"
        val newSingle = "const newValue = 42;"
        val single = computeWordDiff(oldSingle, newSingle)
        assertNotNull(single)
        assertWordDiffPartitionInvariant(oldSingle, single!!.left)
        assertWordDiffPartitionInvariant(newSingle, single.right)
        assertEquals(listOf("oldValue"), single.left.filter { it.changed }.map { oldSingle.substring(it.start, it.end) })
        assertEquals(listOf("newValue"), single.right.filter { it.changed }.map { newSingle.substring(it.start, it.end) })

        // Multi-token change with preserved interior token via LCS.
        val oldMulti = "foo alpha bar beta baz"
        val newMulti = "foo omega bar delta baz"
        val multi = computeWordDiff(oldMulti, newMulti)
        assertNotNull(multi)
        assertWordDiffPartitionInvariant(oldMulti, multi!!.left)
        assertWordDiffPartitionInvariant(newMulti, multi.right)
        assertEquals(listOf("alpha", "beta"), multi.left.filter { it.changed }.map { oldMulti.substring(it.start, it.end) })
        assertEquals(listOf("omega", "delta"), multi.right.filter { it.changed }.map { newMulti.substring(it.start, it.end) })

        // Unicode / Vietnamese NFC & NFD combining-mark tokens stay intact.
        val oldVi = "xin chào bạn cũ"
        val newVi = "xin chào bạn mới"
        val viPair = computeWordDiff(oldVi, newVi)
        assertNotNull(viPair)
        assertWordDiffPartitionInvariant(oldVi, viPair!!.left)
        assertWordDiffPartitionInvariant(newVi, viPair.right)
        assertEquals(listOf("cũ"), viPair.left.filter { it.changed }.map { oldVi.substring(it.start, it.end) })
        assertEquals(listOf("mới"), viPair.right.filter { it.changed }.map { newVi.substring(it.start, it.end) })

        val oldNfd = "a\u0300 giữ"
        val newNfd = "a\u0301 giữ"
        val nfdPair = computeWordDiff(oldNfd, newNfd)
        assertNotNull(nfdPair)
        assertWordDiffPartitionInvariant(oldNfd, nfdPair!!.left)
        assertWordDiffPartitionInvariant(newNfd, nfdPair.right)
        assertEquals(listOf("a\u0300"), nfdPair.left.filter { it.changed }.map { oldNfd.substring(it.start, it.end) })
        assertEquals(listOf("a\u0301"), nfdPair.right.filter { it.changed }.map { newNfd.substring(it.start, it.end) })

        // Exact 600-char boundary passes; > 600-char minified line falls back gracefully.
        val exactMaxA = "a".repeat(MAX_WORD_DIFF_LINE_CHARS)
        val exactMaxB = "b".repeat(MAX_WORD_DIFF_LINE_CHARS)
        assertNotNull(computeWordDiff(exactMaxA, exactMaxB))
        assertNull(computeWordDiff(exactMaxA + "x", exactMaxB))
        assertNull(computeWordDiff(exactMaxA, exactMaxB + "y"))

        // Dense punctuation under 600 chars: 220x220 passes, > 220 token product returns null.
        val okDenseA = (0 until MAX_WORD_DIFF_TOKENS).joinToString("") { if (it % 2 == 0) "(" else ")" }
        val okDenseB = (0 until MAX_WORD_DIFF_TOKENS).joinToString("") { if (it % 2 == 0) "[" else "]" }
        assertNotNull(computeWordDiff(okDenseA, okDenseB))

        val tooDenseA = (0 until MAX_WORD_DIFF_TOKENS + 1).joinToString("") { if (it % 2 == 0) "(" else ")" }
        val tooDenseB = (0 until MAX_WORD_DIFF_TOKENS + 1).joinToString("") { if (it % 2 == 0) "[" else "]" }
        assertTrue(tooDenseA.length < MAX_WORD_DIFF_LINE_CHARS)
        assertNull(computeWordDiff(tooDenseA, tooDenseB))
    }

    @Test
    fun computeWordDiffByRowIndexPairsConsecutiveDelAddRunsAndSkipsUnpairedOrOversizedRows() {
        assertTrue(computeWordDiffByRowIndex(emptyList()).isEmpty())

        val longA = "x".repeat(MAX_WORD_DIFF_LINE_CHARS + 5)
        val longB = "y".repeat(MAX_WORD_DIFF_LINE_CHARS + 5)
        val diff = listOf(
            "@@ -1,8 +1,9 @@",
            "---oldFlag",
            "-val count = 1",
            "+++newFlag",
            "+val count = 2",
            "+orphanAdded()",
            " keep()",
            "-aloneDel()",
            " gap()",
            "+aloneAdd()",
            "-firstDel = 1",
            "+firstAdd = 1",
            "-secondDel = 2",
            "+secondAdd = 2",
            "@@ -30,1 +31,1 @@",
            "-const min = \"$longA\"",
            "+const min = \"$longB\"",
        ).joinToString("\n")

        val rows = parseUnifiedDiffRows(diff).third
        val byIndex = computeWordDiffByRowIndex(rows)

        // First DEL/ADD run: (1,3) and (2,4); row 5 (orphanAdd) stays unpaired.
        assertNotNull(byIndex[1])
        assertNotNull(byIndex[3])
        assertEquals(listOf("--oldFlag"), byIndex[1]!!.filter { it.changed }.map { diffRowSignAndContent(rows[1]).second.substring(it.start, it.end) })
        assertEquals(listOf("++newFlag"), byIndex[3]!!.filter { it.changed }.map { diffRowSignAndContent(rows[3]).second.substring(it.start, it.end) })
        assertEquals(listOf("1"), byIndex[2]!!.filter { it.changed }.map { diffRowSignAndContent(rows[2]).second.substring(it.start, it.end) })
        assertEquals(listOf("2"), byIndex[4]!!.filter { it.changed }.map { diffRowSignAndContent(rows[4]).second.substring(it.start, it.end) })
        assertNull(byIndex[5])

        // Context line separates row 7 (-aloneDel) and row 9 (+aloneAdd).
        assertNull(byIndex[7])
        assertNull(byIndex[9])

        // Adjacent DEL/ADD/DEL/ADD runs flush cleanly into two separate pairs: (10,11) and (12,13).
        assertEquals(listOf("firstDel"), byIndex[10]!!.filter { it.changed }.map { diffRowSignAndContent(rows[10]).second.substring(it.start, it.end) })
        assertEquals(listOf("firstAdd"), byIndex[11]!!.filter { it.changed }.map { diffRowSignAndContent(rows[11]).second.substring(it.start, it.end) })
        assertEquals(listOf("secondDel"), byIndex[12]!!.filter { it.changed }.map { diffRowSignAndContent(rows[12]).second.substring(it.start, it.end) })
        assertEquals(listOf("secondAdd"), byIndex[13]!!.filter { it.changed }.map { diffRowSignAndContent(rows[13]).second.substring(it.start, it.end) })

        // Oversized minified pair is skipped gracefully.
        assertNull(byIndex[15])
        assertNull(byIndex[16])

        // Leading ADD before DEL stays unpaired; HUNK flushes pending DEL.
        val edgeRows = listOf(
            DiffRow(1, DiffRowKind.ADD, "+leading"),
            DiffRow(1, DiffRowKind.DEL, "-val a = 1"),
            DiffRow(2, DiffRowKind.ADD, "+val a = 2"),
            DiffRow(2, DiffRowKind.DEL, "-beforeHunk"),
            DiffRow(null, DiffRowKind.HUNK, "@@ -10,1 +10,1 @@"),
            DiffRow(10, DiffRowKind.ADD, "+afterHunk"),
        )
        val edgeMap = computeWordDiffByRowIndex(edgeRows)
        assertNull(edgeMap[0])
        assertNotNull(edgeMap[1])
        assertNotNull(edgeMap[2])
        assertNull(edgeMap[3])
        assertNull(edgeMap[5])
    }
}
