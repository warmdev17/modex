package dev.modex

import androidx.compose.ui.text.LinkAnnotation
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test
import java.io.File
import java.nio.file.Files

class CrashLogTest {
    @Test
    fun formatCrashReportIncludesMetadataAndStackTrace() {
        val error = IllegalStateException("boom")
        val report = formatCrashReport(
            threadName = "main",
            throwable = error,
            versionName = "0.1.0-preview.74",
            versionCode = 74L,
            timestampMs = 1_764_587_881_000L,
        )
        assertTrue(report.contains("Time: 2025-12-01T11:18:01Z"))
        assertTrue(report.contains("Version: 0.1.0-preview.74 (74)"))
        assertTrue(report.contains("Thread: main"))
        assertTrue(report.contains("java.lang.IllegalStateException: boom"))
        assertTrue(report.contains("CrashLogTest"))
        assertFalse(report.contains("[Crash log truncated]"))
    }

    @Test
    fun formatCrashReportTruncatesAt16KiBOnValidUtf8AndSurrogateBoundaries() {
        val suffix = "\n[Crash log truncated]"
        // Test every byte alignment (0..3) around the cutoff with 4-byte emoji (UTF-16 surrogate pair)
        // and 3-byte UTF-8 characters.
        for (pad in 0..3) {
            val payload = "a".repeat(pad) + "🚀TiếngViệt".repeat(3_000)
            val report = formatCrashReport(
                threadName = "worker-$pad",
                throwable = RuntimeException(payload),
                versionName = "0.1.0",
                versionCode = 1L,
                timestampMs = 0L,
            )
            val utf8 = report.toByteArray(Charsets.UTF_8)
            assertTrue("pad=$pad exceeded 16 KiB: ${utf8.size}", utf8.size <= 16_384)
            assertTrue("pad=$pad missing truncation suffix", report.endsWith(suffix))
            assertFalse("pad=$pad contains replacement char", report.contains('\uFFFD'))
            // Verify zero unpaired UTF-16 surrogates.
            var i = 0
            while (i < report.length) {
                val c = report[i]
                if (Character.isHighSurrogate(c)) {
                    assertTrue("pad=$pad lone high surrogate at $i", i + 1 < report.length && Character.isLowSurrogate(report[i + 1]))
                    i += 2
                } else {
                    assertFalse("pad=$pad lone low surrogate at $i", Character.isLowSurrogate(c))
                    i++
                }
            }
        }
    }

    @Test
    fun writeReadClearCrashFileRoundtrip() {
        val dir = Files.createTempDirectory("modex-crash-test").toFile()
        try {
            val file = File(dir, "last-crash.txt")
            assertNull(readCrashFile(file))

            val first = "Time: 2026-12-01T11:18:01Z\nCrash 1"
            writeCrashFile(file, first)
            assertEquals(first, readCrashFile(file))
            assertFalse(File(dir, "last-crash.txt.tmp").exists())

            val second = "Time: 2026-12-01T11:19:00Z\nCrash 2 🚀"
            writeCrashFile(file, second)
            assertEquals(second, readCrashFile(file))

            clearCrashFile(file)
            assertNull(readCrashFile(file))
            assertFalse(file.exists())

            // Idempotent clear & blank-file handling.
            clearCrashFile(file)
            writeCrashFile(file, "   \n\t  ")
            assertNull(readCrashFile(file))

            // Oversized raw file is capped cleanly to <= 16 KiB without corrupting trailing UTF-8.
            file.writeText("🚀".repeat(5_000), Charsets.UTF_8)
            val capped = readCrashFile(file)
            assertNotNull(capped)
            assertTrue(capped!!.toByteArray(Charsets.UTF_8).size <= 16_384)
            assertFalse(capped.contains('\uFFFD'))
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test
    fun markdownLinkContainingInlineFileCodeDoesNotNestLinks() {
        val doc = markdownDocument("[`foo.kt`](file:///workspace/foo.kt)")
        val paragraph = doc.firstChild
        assertNotNull(paragraph)
        val built = buildInlineMarkdown(
            node = paragraph,
            palette = CatppuccinMochaPalette,
            workspace = "/workspace",
            onOpenFile = {},
        )
        assertEquals("foo.kt", built.text)
        val links = built.getLinkAnnotations(0, built.length)
        assertEquals(1, links.size)
        assertEquals("file:/workspace/foo.kt", (links.single().item as LinkAnnotation.Clickable).tag)

        // Nested formatting inside a URL link with inline file code must also avoid nested LinkAnnotation.
        val boldDoc = markdownDocument("[**`foo.kt`**](https://example.com/foo.kt)")
        val boldBuilt = buildInlineMarkdown(
            node = boldDoc.firstChild,
            palette = CatppuccinMochaPalette,
            workspace = "/workspace",
            onOpenFile = {},
        )
        assertEquals("foo.kt", boldBuilt.text)
        val boldLinks = boldBuilt.getLinkAnnotations(0, boldBuilt.length)
        assertEquals(1, boldLinks.size)
        assertEquals("https://example.com/foo.kt", (boldLinks.single().item as LinkAnnotation.Url).url)

        // Standalone inline file code outside a link remains clickable.
        val standalone = buildInlineMarkdown(
            node = markdownDocument("`foo.kt`").firstChild,
            palette = CatppuccinMochaPalette,
            workspace = "/workspace",
            onOpenFile = {},
        )
        val standaloneLinks = standalone.getLinkAnnotations(0, standalone.length)
        assertEquals(1, standaloneLinks.size)
        assertEquals("file:/workspace/foo.kt", (standaloneLinks.single().item as LinkAnnotation.Clickable).tag)
    }

    @Test
    fun readChatHandlesEmptyAndNullMessagesPayload() {
        assertTrue(readChat(JSONArray()).isEmpty())
        val payload = JSONObject("""{"messages": null, "history_revision": "1"}""")
        val entries = readChat(payload.optJSONArray("messages") ?: JSONArray())
        assertTrue(entries.isEmpty())
    }
}
