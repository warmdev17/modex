package dev.modex

import com.jcraft.jsch.JSchException
import java.io.FileNotFoundException
import java.io.IOException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AttachmentStateTest {
    @Test fun uploadProgressFractionHandlesKnownUnknownAndOutOfRangeValues() {
        assertNull(uploadProgressFraction(500L, null))
        assertNull(uploadProgressFraction(500L, 0L))
        assertNull(uploadProgressFraction(500L, -10L))
        assertEquals(0f, uploadProgressFraction(0L, 1000L)!!, 0.0001f)
        assertEquals(0.48f, uploadProgressFraction(480L, 1000L)!!, 0.0001f)
        assertEquals(1f, uploadProgressFraction(1500L, 1000L)!!, 0.0001f)
    }

    @Test fun formatUploadBatchProgressFormatsPercentBytesAndTransferRate() {
        assertEquals(
            "Uploading photo.jpg (1/3 · 48% · 2.1 MB/s)",
            formatUploadBatchProgress(
                fileName = "photo.jpg",
                completedIndex = 1,
                totalCount = 3,
                uploadedBytes = 480L,
                totalBytes = 1000L,
                bytesPerSecond = (2.1 * 1024.0 * 1024.0).toLong(),
            ),
        )
        assertEquals(
            "Uploading photo.jpg (48% · 2.1 MB/s)",
            formatUploadBatchProgress(
                fileName = "photo.jpg",
                completedIndex = 1,
                totalCount = 1,
                uploadedBytes = 480L,
                totalBytes = 1000L,
                bytesPerSecond = (2.1 * 1024.0 * 1024.0).toLong(),
            ),
        )
        assertEquals(
            "Uploading photo.jpg (1/3 · 840 KB · 1.4 MB/s)",
            formatUploadBatchProgress(
                fileName = "photo.jpg",
                completedIndex = 1,
                totalCount = 3,
                uploadedBytes = 840L * 1024L,
                totalBytes = null,
                bytesPerSecond = (1.4 * 1024.0 * 1024.0).toLong(),
            ),
        )
        assertEquals(
            "Uploading photo.jpg (840 KB · 1.4 MB/s)",
            formatUploadBatchProgress(
                fileName = "photo.jpg",
                completedIndex = 1,
                totalCount = 1,
                uploadedBytes = 840L * 1024L,
                totalBytes = null,
                bytesPerSecond = (1.4 * 1024.0 * 1024.0).toLong(),
            ),
        )
        assertEquals(
            "Uploading photo.jpg (2/3 · 100%)",
            formatUploadBatchProgress(
                fileName = "photo.jpg",
                completedIndex = 2,
                totalCount = 3,
                uploadedBytes = 1200L,
                totalBytes = 1000L,
                bytesPerSecond = null,
            ),
        )
    }

    @Test fun uploadSpeedTrackerUsesEmaAndIgnoresTinyIntervals() {
        val tracker = UploadSpeedTracker(startTimeMs = 1_000L, smoothingAlpha = 0.5)
        // Too short (< 50 ms) or zero bytes -> no sample yet.
        assertNull(tracker.record(totalBytes = 10_000L, nowMs = 1_020L))
        assertNull(tracker.record(totalBytes = 0L, nowMs = 2_000L))

        // First valid sample: 100 KB over 1s -> 100_000 B/s.
        assertEquals(100_000L, tracker.record(totalBytes = 100_000L, nowMs = 2_000L))

        // Second valid sample: +300 KB over 1s -> instant 300_000, EMA(0.5) = 200_000 B/s.
        assertEquals(200_000L, tracker.record(totalBytes = 400_000L, nowMs = 3_000L))
        assertEquals(200_000L, tracker.smoothedBytesPerSecond)

        // Non-advancing sample retains previous EMA.
        assertEquals(200_000L, tracker.record(totalBytes = 400_000L, nowMs = 4_000L))
    }

    @Test fun shouldRetryBatchUploadOnChannelDropRequiresCleanZeroByteDrop() {
        assertTrue(shouldRetryBatchUploadOnChannelDrop(IOException("closed"), sshClosed = false, sftpClosed = true, bytesWritten = 0L, alreadyReopened = false))
        assertTrue(shouldRetryBatchUploadOnChannelDrop(JSchException("channel down"), sshClosed = false, sftpClosed = true, bytesWritten = 0L, alreadyReopened = false))
        assertFalse(shouldRetryBatchUploadOnChannelDrop(IOException("closed"), sshClosed = true, sftpClosed = true, bytesWritten = 0L, alreadyReopened = false))
        assertFalse(shouldRetryBatchUploadOnChannelDrop(IOException("closed"), sshClosed = false, sftpClosed = false, bytesWritten = 0L, alreadyReopened = false))
        assertFalse(shouldRetryBatchUploadOnChannelDrop(IOException("closed"), sshClosed = false, sftpClosed = true, bytesWritten = 31 * 1024L, alreadyReopened = false))
        assertFalse(shouldRetryBatchUploadOnChannelDrop(IOException("closed"), sshClosed = false, sftpClosed = true, bytesWritten = 0L, alreadyReopened = true))
        assertFalse(shouldRetryBatchUploadOnChannelDrop(FileNotFoundException("missing"), sshClosed = false, sftpClosed = true, bytesWritten = 0L, alreadyReopened = false))
        assertFalse(shouldRetryBatchUploadOnChannelDrop(IllegalArgumentException("too big"), sshClosed = false, sftpClosed = true, bytesWritten = 0L, alreadyReopened = false))
    }

    @Test fun runQueuedAttachmentUploadsPreservesInitialUploadedAcrossReopen() = runBlocking {
        val queue = ArrayDeque(listOf("b.jpg", "c.jpg"))
        var connected = true
        val err = runQueuedAttachmentUploads(
            takeNext = { if (queue.isEmpty()) null else queue.removeFirst() to 3 },
            remainingQueuedCount = { queue.size },
            clearRemaining = { queue.toList().also { queue.clear() } },
            isStillValid = { connected },
            isTransportError = { it is IOException },
            itemLabel = { it },
            uploadOne = { _, _, name ->
                if (name == "b.jpg") {
                    connected = false
                    throw IOException("dropped after reopen")
                }
                Attachment("/att/$name", name, "image", 10)
            },
            onUploaded = { _, _ -> },
            initialUploaded = 1,
        )
        assertTrue("Expected count preserving item uploaded on first channel, got: $err", err.contains("1 of 3"))
        assertTrue(queue.isEmpty())
    }

    @Test fun cancelUploadsResetsUploadStateWithoutBumpingGenerationOrClosingTransport() {
        val transport = SshTransport()
        val state = AttachmentState(CoroutineScope(Dispatchers.Unconfined), { transport }, { null })
        val genBefore = state.generation
        state.addRemote("thr-1", RemoteFile("oversize.mp4", "/work/oversize.mp4", false, MAX_FILE_ATTACHMENT_BYTES + 1))
        assertTrue(state.error.isNotEmpty())

        state.cancelUploads()

        assertEquals(genBefore, state.generation)
        assertFalse(transport.isClosed)
        assertFalse(state.uploading)
        assertEquals("", state.progress)
        assertNull(state.uploadProgressFraction)
        assertEquals("", state.error)
        assertEquals(0, state.pendingUploadCountFor("thr-1"))
    }

    @Test fun formatBatchUploadSummaryPreservesSkippedNamesAcrossInterruptedAndCompletedBatches() {
        val skippedSummary = formatBatchUploadSummary(
            uploaded = 2,
            total = 3,
            failedNames = listOf("bad.mov"),
            interrupted = false,
        )
        assertTrue(skippedSummary.contains("2 of 3"))
        assertTrue(skippedSummary.contains("bad.mov"))

        val droppedSummary = formatBatchUploadSummary(
            uploaded = 1,
            total = 3,
            failedNames = listOf("bad.mov"),
            interrupted = true,
        )
        assertTrue(droppedSummary.contains("1 of 3"))
        assertTrue(droppedSummary.contains("before the connection dropped"))
    }
}
