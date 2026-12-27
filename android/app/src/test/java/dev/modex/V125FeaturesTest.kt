package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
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
}
