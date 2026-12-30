package dev.modex

import androidx.compose.ui.text.TextRange
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ClipboardImagePasteTest {
    @Test
    fun safeClipboardImageUriRequiresContentSchemeAndImageType() {
        assertTrue(isSafeClipboardImageUri("content", "image/png", emptyList(), "img"))
        assertTrue(isSafeClipboardImageUri("content", "image/jpeg", emptyList(), null))
        assertTrue(isSafeClipboardImageUri("content", null, listOf("image/webp"), null))
        assertTrue(isSafeClipboardImageUri("content", "application/octet-stream", emptyList(), "screenshot.png"))

        // Security: reject file:// and network schemes even when claiming image/png.
        assertFalse(isSafeClipboardImageUri("file", "image/png", listOf("image/png"), "host.enc"))
        assertFalse(isSafeClipboardImageUri("https", "image/png", listOf("image/png"), "pic.png"))
        assertFalse(isSafeClipboardImageUri(null, "image/png", listOf("image/png"), "pic.png"))

        // Reject non-image MIME types even on content://.
        assertFalse(isSafeClipboardImageUri("content", "text/plain", listOf("text/plain"), "note.txt"))
        assertFalse(isSafeClipboardImageUri("content", "application/pdf", listOf("image/png"), "doc.pdf"))
    }

    @Test
    fun resolveUploadFileNamePreservesOrAppendsImageExtension() {
        assertEquals("pasted-image.png", resolveUploadFileName(null, "pasted-image", "image/png", null))
        assertEquals("pasted-image.jpg", resolveUploadFileName("  ", "pasted-image", null, "image/jpeg"))
        assertEquals("clip.webp", resolveUploadFileName("clip", "pasted-image", "image/webp", null))
        assertEquals("photo.png", resolveUploadFileName("photo.png", "pasted-image", "image/jpeg", null))
        assertEquals("attachment.gif", resolveUploadFileName(null, "attachment", "image/gif", null))
        assertEquals("pasted-image.heic", resolveUploadFileName(null, "pasted-image", "image/heic", null))
        assertEquals("photo.heic", resolveUploadFileName("photo.heic", "pasted-image", "image/heic", null))
        assertEquals("pasted-image", resolveUploadFileName(null, "pasted-image", "application/octet-stream", null))
    }

    @Test
    fun hasClipboardImageDescriptionMatchesImageMimeTypesOnly() {
        assertTrue(hasClipboardImageDescription(listOf("image/png")))
        assertTrue(hasClipboardImageDescription(listOf("text/plain", "IMAGE/JPEG")))
        assertFalse(hasClipboardImageDescription(emptyList()))
        assertFalse(hasClipboardImageDescription(listOf("text/plain", "text/html")))
    }

    @Test
    fun composerTextSyncIgnoresDelayedEchoesWithoutDroppingExternalClears() {
        val sync = ComposerTextSync("")
        // Rapid local keystrokes before recomposition catches up.
        sync.recordLocalEmit("a", androidx.compose.ui.text.TextRange(1))
        sync.recordLocalEmit("ab", androidx.compose.ui.text.TextRange(2))
        // Delayed echo of "a" must NOT clobber "ab".
        assertFalse(sync.shouldApplyExternal("a", "ab"))
        // Caught-up echo of "ab" clears pending echoes.
        assertFalse(sync.shouldApplyExternal("ab", "ab"))
        // External clear after Send MUST apply.
        assertTrue(sync.shouldApplyExternal("", "ab"))
        assertEquals("", sync.lastText)

        // Type -> erase -> retype within one frame, then recomposition catches up, then Send clears.
        sync.recordLocalEmit("x", androidx.compose.ui.text.TextRange(1))
        sync.recordLocalEmit("", androidx.compose.ui.text.TextRange(0))
        sync.recordLocalEmit("x", androidx.compose.ui.text.TextRange(1))
        assertFalse(sync.shouldApplyExternal("x", "x"))
        assertTrue(sync.shouldApplyExternal("", "x"))
    }

    @Test
    fun composerTextSyncApplyExternalClearsQueuedEmptyEcho() {
        val sync = ComposerTextSync("hello")
        // Simulate local clear echo queued before prompt bounced back to non-empty and then cleared externally.
        sync.recordLocalEmit("", TextRange(0))
        sync.recordLocalEmit("hello", TextRange(5))
        assertFalse(sync.shouldApplyExternal("", "hello"))

        // Forced external application must clear queued echoes and update tracked text/selection.
        sync.applyExternal("")
        assertEquals("", sync.lastText)
        assertEquals(TextRange(0), sync.lastSelection)
        // Subsequent non-empty external restore applies immediately without echo suppression.
        assertTrue(sync.shouldApplyExternal("restored", ""))
        assertEquals("restored", sync.lastText)
        assertEquals(TextRange(8), sync.lastSelection)
    }

    @Test
    fun promptDraftsExternalClearAndRestoreAlwaysBumpRevision() {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        var persisted: JSONObject? = null
        try {
            val drafts = PromptDrafts(
                loadFn = { persisted },
                saveFn = { persisted = JSONObject(it.toString()) },
                clearFn = { persisted = null },
                scope = scope,
            )
            assertEquals(0L, drafts.externalRevision)

            // Calling clearExternally even when thread has no draft must still bump revision.
            drafts.clearExternally("t-empty")
            assertEquals(1L, drafts.externalRevision)
            assertNull(drafts["t-empty"])

            // Restoring a draft stores it and bumps revision again.
            val saved = PromptDraft("sent before error")
            drafts.restoreExternally("t1", saved)
            assertEquals(2L, drafts.externalRevision)
            assertEquals(saved, drafts["t1"])

            // Clearing the restored draft removes it and bumps revision.
            drafts.clearExternally("t1")
            assertEquals(3L, drafts.externalRevision)
            assertNull(drafts["t1"])
        } finally {
            scope.cancel()
        }
    }
}
