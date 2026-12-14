package dev.modex

import org.junit.Assert.*
import org.junit.Test

class ToolCallTextTest {
    @Test fun summaryUnwrapsBareSingleWordCodexCommands() {
        assertEquals("Ran date", commandSummary("/usr/sbin/bash -lc date", false).text)
        val running = commandSummary("/usr/sbin/bash -lc pwd", true)
        assertEquals("Running pwd…", running.text)
        assertEquals(listOf("pwd"), running.spanStyles.map { running.text.substring(it.start, it.end) })
        for (command in listOf("bash -lc date extra", "bash -lc date; pwd", "bash -lc -x")) {
            assertEquals("Ran $command", commandSummary(command, false).text)
        }
    }

    @Test fun summaryShowsCommandAndKeepsUnexpectedWrappers() {
        assertEquals("Ran git status", commandSummary("/usr/bin/bash -lc 'git status'", false).text)
        assertEquals("Running echo \"hello\"…", commandSummary("/bin/bash -lc \"echo \\\"hello\\\"\nls\"", true).text)
        assertEquals("Ran printf '%s' hi", commandSummary("printf '%s' hi", false).text)
        val malformed = "/bin/bash -lc 'git status"
        assertEquals("Ran $malformed", commandSummary(malformed, false).text)
        val arguments = "/bin/bash -lc 'echo \$0' argument"
        assertEquals("Ran $arguments", commandSummary(arguments, false).text)
        assertEquals("Ran shell command", commandSummary("", false).text)
    }

    @Test fun collapsedSummaryColorsCommandAndLeavesStatusLabelPlain() {
        for (running in listOf(false, true)) {
            val summary = commandSummary("/bin/bash -lc \"printf '%s' 42\"", running)
            val styledTokens = summary.spanStyles.map { summary.text.substring(it.start, it.end) }
            assertEquals(listOf("printf", "'%s'", "42"), styledTokens)
        }
    }

    @Test fun commandUsesShellAndEmbeddedLanguageColorsWithoutRewritingText() {
        val plain = "git status"
        assertTrue(styledToolCommand(plain).spanStyles.any { plain.substring(it.start, it.end) == "git" })
        val command = "/usr/bin/bash -lc \"python3 - <<'PY'\nimport sys\nprint(42)\nPY\""
        val styled = styledToolCommand(command)
        assertEquals(command, styled.text)
        assertTrue(styled.spanStyles.any { command.substring(it.start, it.end) == "import" })
        assertTrue(styled.spanStyles.any { command.substring(it.start, it.end) == "42" })
        val escaped = "/bin/bash -lc 'python3 - <<'\\''PY'\\''\nimport sys\nPY'"
        assertTrue(styledToolCommand(escaped).spanStyles.any { escaped.substring(it.start, it.end) == "import" })
        val raw = "python3 - <<'PY'\nimport sys\nPY"
        val joinedQuotes = "/bin/bash -lc '" + raw.replace("'", "'\"'\"'") + "'"
        assertTrue(styledToolCommand(joinedQuotes).spanStyles.any { joinedQuotes.substring(it.start, it.end) == "import" })
        val js = "node <<'JS'\nconst value = 42;\nJS"
        assertTrue(styledToolCommand(js).spanStyles.any { js.substring(it.start, it.end) == "const" })
        val patch = "apply_patch <<'PATCH'\n*** Begin Patch\n*** Update File: a.kt\n-old\n+new\n*** End Patch\nPATCH"
        assertTrue(styledToolCommand(patch).spanStyles.any { patch.substring(it.start, it.end) == "+new" })
    }

    @Test fun outputHighlightsOnlyRecognizableCodeAndLeavesOriginalTextIntact() {
        val inputs = listOf(
            "{\"enabled\": true, \"value\": 42}",
            "--- a/file\n+++ b/file\n@@ -1 +1 @@\n-old\n+new",
            "result:\n```python\nprint(42)\n```\n"
        )
        for (input in inputs) {
            val styled = styledToolOutput(input)
            assertEquals(input, styled.text)
            assertTrue(input, styled.spanStyles.isNotEmpty())
        }
        for (input in listOf("INFO completed 42", "{\"enabled\": ", "[] followed by logs", "{enabled: true}", "[1,]", "[,]", "{\"x\":,}", "+ a log line")) {
            assertTrue(input, styledToolOutput(input).spanStyles.isEmpty())
        }
    }

    @Test fun longQuotedTokensStayReadable() {
        val output = "[\"" + "\\n".repeat(7500) + "\"]"
        val styled = styledToolOutput(output)
        assertEquals(output, styled.text)
        assertTrue(styled.spanStyles.isNotEmpty())
    }

    @Test fun diffAndToolHighlightingFollowsActivePaletteAndSyntax() {
        val (lightPalette, lightSyntax) = resolveThemeAndSyntax("github-light")
        val diff = styledFileDiff(
            "--- a/f\n+++ b/f\n@@ -1 +1 @@\n-old\n+new",
            palette = lightPalette,
            syntax = lightSyntax,
        )
        val diffColors = diff.spanStyles.map { it.item.color }.toSet()
        assertTrue(lightSyntax.diffAdd in diffColors)
        assertTrue(lightSyntax.diffDel in diffColors)
        assertTrue(lightSyntax.diffHunk in diffColors)
        assertFalse(CatppuccinMochaSyntax.diffAdd in diffColors)

        val jsonOut = styledToolOutput(
            "{\"enabled\": true, \"value\": 42}",
            palette = lightPalette,
            syntax = lightSyntax,
        )
        val jsonColors = jsonOut.spanStyles.map { it.item.color }.toSet()
        assertTrue(lightSyntax.string in jsonColors)
        assertTrue(lightSyntax.keyword in jsonColors)
        assertTrue(lightSyntax.number in jsonColors)
    }
}
