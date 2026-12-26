package dev.modex

import java.nio.file.Files
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class TranscriptExportTest {
    @Test fun formatTranscriptMarkdownMatchesDesktopParity() {
        val entries = listOf(
            ChatEntry(
                id = "u1",
                role = "You",
                text = "Inspect the build failure.   \n",
                attachments = listOf(Attachment("/tmp/error.log", "error.log", "file", 42)),
            ),
            ChatEntry(id = "r1", role = "reasoning", text = "Thinking privately…"),
            ChatEntry(
                id = "t1",
                role = "command",
                command = "pnpm test",
                status = "failed",
                exitCode = 1,
            ),
            ChatEntry(
                id = "t2",
                role = "file_change",
                command = "src/app.ts",
                status = "completed",
            ),
            ChatEntry(
                id = "a1",
                role = "Codex",
                text = "Here is the fix:\n\n```ts\nexport const ok = true;\n```",
                status = "completed",
            ),
            ChatEntry(id = "empty", role = "system", text = "   "),
            ChatEntry(
                id = "act1",
                role = "agent_activity",
                agentActivity = AgentActivity("started", emptyList()),
            ),
        )

        val md = formatTranscriptMarkdown(
            title = "Fix\nBuild\u0000",
            agent = "codex",
            workspace = "/home/dev/`modex`",
            exportedAt = "2026-12-25T08:00:00Z",
            entries = entries,
        )

        assertTrue(md.startsWith("# Fix Build\n\n"))
        assertTrue(md.contains("- **Agent:** codex\n"))
        assertTrue(md.contains("- **Workspace:** `/home/dev/'modex'`\n"))
        assertTrue(md.contains("- **Exported:** 2026-12-25T08:00:00Z\n"))
        assertTrue(md.contains("\n---\n\n## User\n\n"))
        assertTrue(md.contains("**Attachments:** `error.log`\n"))
        assertTrue(md.contains("Inspect the build failure.\n"))
        assertTrue(md.contains("## Assistant\n\n<details>\n<summary>Tools (2)</summary>\n\n"))
        assertTrue(md.contains("- [failed] **command** — `pnpm test` (exit 1)\n"))
        assertTrue(md.contains("- [completed] **file** — `src/app.ts`\n"))
        assertTrue(md.contains("\n</details>\n\nHere is the fix:\n\n```ts\nexport const ok = true;\n```\n"))
        assertFalse(md.contains("Thinking privately"))
        assertFalse(md.contains("## System"))
        assertTrue(md.endsWith("\n"))
    }

    @Test fun formatTranscriptMarkdownFlushesOrphanToolsAndOmitsBlankMetadata() {
        val entries = listOf(
            ChatEntry(id = "w1", role = "web", command = "Searched the web for kotlin", status = "completed"),
            ChatEntry(id = "u1", role = "You", text = "Check errors"),
            ChatEntry(id = "e1", role = "error", text = "Boom"),
            ChatEntry(id = "c1", role = "command", command = "echo `hi`", status = "completed", exitCode = 0),
        )

        val md = formatTranscriptMarkdown(
            title = "   ",
            agent = "",
            workspace = "  ",
            exportedAt = "2026-12-25T09:00:00Z",
            entries = entries,
        )

        assertTrue(md.startsWith("# Modex Conversation\n\n- **Exported:** 2026-12-25T09:00:00Z\n\n---"))
        assertFalse(md.contains("**Agent:**"))
        assertFalse(md.contains("**Workspace:**"))
        val webIdx = md.indexOf("- [completed] **web** — `Searched the web for kotlin`")
        val userIdx = md.indexOf("## User")
        val errIdx = md.indexOf("## Error")
        val echoIdx = md.indexOf("- [completed] **command** — `echo 'hi'`")
        assertTrue(webIdx in 0 until userIdx)
        assertTrue(userIdx < errIdx)
        assertTrue(errIdx < echoIdx)
        assertFalse(md.contains("(exit 0)"))
    }

    @Test fun hasExportableTranscriptEntriesIgnoresReasoningAndWhitespaceOnlyEntries() {
        assertFalse(hasExportableTranscriptEntries(emptyList()))
        assertFalse(
            hasExportableTranscriptEntries(
                listOf(
                    ChatEntry(id = "r1", role = "reasoning", text = "hmm"),
                    ChatEntry(id = "s1", role = "system", text = "   "),
                ),
            ),
        )
        assertTrue(hasExportableTranscriptEntries(listOf(ChatEntry(id = "u1", role = "You", text = "hi"))))
        assertTrue(
            hasExportableTranscriptEntries(
                listOf(ChatEntry(id = "t1", role = "command", command = "ls", status = "completed")),
            ),
        )
    }

    @Test fun sanitizeTranscriptFilenameGuardsTraversalControlsAndWindowsReservedNames() {
        assertEquals("evilname.txt.md", sanitizeTranscriptFilename("../../evil:name*?.txt"))
        assertEquals("conversation.md", sanitizeTranscriptFilename("   ///   "))
        assertEquals("chatname.md", sanitizeTranscriptFilename("chat\u0000\u001Fname\n.md"))
        assertEquals("chat-CON.md", sanitizeTranscriptFilename("CON"))
        assertEquals("chat-nul.md", sanitizeTranscriptFilename("nul"))
        assertEquals("chat-COM1.md", sanitizeTranscriptFilename("COM1.md"))
        assertEquals("chat-aux.log.md", sanitizeTranscriptFilename("aux.log"))
        assertEquals("chat-PRN.md", sanitizeTranscriptFilename("PRN"))
        assertEquals("chat-lpt9.md", sanitizeTranscriptFilename("lpt9"))
        assertEquals("conversation.md", sanitizeTranscriptFilename("conversation"))
        assertEquals("COM10.md", sanitizeTranscriptFilename("COM10"))
        assertEquals("My-Chat-v2-2026-12-25.md", buildTranscriptFilename("My Chat: v2", "2026-12-25T10:20:30Z"))
        assertEquals("conversation-2026-12-25.md", buildTranscriptFilename("   ", "2026-12-25T10:20:30Z"))

        val longName = sanitizeTranscriptFilename("a".repeat(200))
        assertTrue(longName.endsWith(".md"))
        assertTrue("Expected clamped length <= 83, got ${longName.length}", longName.length <= 83)
    }

    @Test fun pruneTranscriptExportsRemovesOnlyExpiredUnkeptFiles() {
        val dir = Files.createTempDirectory("modex-tx-export").toFile()
        try {
            val stale = dir.resolve("old.md").apply {
                writeText("old")
                setLastModified(1_000L)
            }
            val keepStale = dir.resolve("active.md").apply {
                writeText("active")
                setLastModified(1_000L)
            }
            val fresh = dir.resolve("new.md").apply {
                writeText("new")
                setLastModified(100_000L)
            }
            pruneTranscriptExports(dir, keepFile = keepStale, maxAgeMs = 10_000L, nowMs = 105_000L)
            assertFalse(stale.exists())
            assertTrue(keepStale.exists())
            assertTrue(fresh.exists())
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test fun pruneTranscriptExportsEnforcesCountAndByteCapsWhilePreservingKeepFile() {
        val dir = Files.createTempDirectory("modex-tx-export-caps").toFile()
        try {
            val f1 = dir.resolve("a.md").apply { writeText("1234567890"); setLastModified(10_000L) }
            val f2 = dir.resolve("b.md").apply { writeText("1234567890"); setLastModified(20_000L) }
            val f3 = dir.resolve("c.md").apply { writeText("1234567890"); setLastModified(30_000L) }
            val kept = dir.resolve("keep.md").apply { writeText("12345"); setLastModified(5_000L) }
            pruneTranscriptExports(
                dir = dir,
                keepFile = kept,
                maxAgeMs = 1_000_000L,
                maxFiles = 2,
                maxTotalBytes = 100L,
                nowMs = 50_000L,
            )
            assertFalse(f1.exists())
            assertFalse(f2.exists())
            assertTrue(f3.exists())
            assertTrue(kept.exists())

            // Byte cap trims oldest unkept survivor while keeping keepFile.
            val f4 = dir.resolve("d.md").apply { writeText("1234567890"); setLastModified(40_000L) }
            pruneTranscriptExports(
                dir = dir,
                keepFile = kept,
                maxAgeMs = 1_000_000L,
                maxFiles = 20,
                maxTotalBytes = 16L,
                nowMs = 50_000L,
            )
            assertFalse(f3.exists())
            assertTrue(f4.exists())
            assertTrue(kept.exists())
        } finally {
            dir.deleteRecursively()
        }
    }
}
