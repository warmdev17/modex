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

    @Test fun clearThreadBumpsEpochPreventsInFlightReAppendAndPreservesOtherThreads() {
        val state = AttachmentState(CoroutineScope(Dispatchers.Unconfined), { null }, { null })
        state.addRemote("thr-1", RemoteFile("a.txt", "/work/a.txt", false, 12))
        state.addRemote("thr-2", RemoteFile("b.txt", "/work/b.txt", false, 24))
        val epoch1 = state.threadClearEpoch("thr-1")
        val epoch2 = state.threadClearEpoch("thr-2")

        state.clearThread("thr-1")

        assertNull(state.drafts["thr-1"])
        assertEquals(listOf("/work/b.txt"), state.drafts["thr-2"]?.map { it.path })
        assertTrue(state.threadClearEpoch("thr-1") > epoch1)
        assertEquals(epoch2, state.threadClearEpoch("thr-2"))

        // Stale in-flight upload captured before clearThread must NOT re-append.
        assertFalse(state.appendUploadedDraft("thr-1", Attachment("/att/stale.png", "stale.png", "image", 99), epoch1))
        assertNull(state.drafts["thr-1"])

        // Other thread's in-flight upload captured at its original epoch still appends.
        assertTrue(state.appendUploadedDraft("thr-2", Attachment("/att/ok.png", "ok.png", "image", 55), epoch2))
        assertEquals(listOf("/work/b.txt", "/att/ok.png"), state.drafts["thr-2"]?.map { it.path })

        // New upload started after clearThread captures the bumped epoch and appends normally.
        val freshEpoch1 = state.threadClearEpoch("thr-1")
        assertTrue(state.appendUploadedDraft("thr-1", Attachment("/att/new.png", "new.png", "image", 77), freshEpoch1))
        assertEquals(listOf("/att/new.png"), state.drafts["thr-1"]?.map { it.path })

        state.clear()
        assertEquals(0L, state.threadClearEpoch("thr-1"))
        assertEquals(0L, state.threadClearEpoch("thr-2"))
    }

    @Test fun removeThreadItemsDrainsQueueAndPreparedWithoutDoubleSubtractingInFlight() {
        val queued1 = "thr-1" to "q1"
        val queued2 = "thr-2" to "q2"
        val inFlight1 = "thr-1" to "p1-inflight"
        val prep1b = "thr-1" to "p1-next"
        val prep2 = "thr-2" to "p2"
        val queue = ArrayDeque(listOf(queued1, queued2))
        val prepared = mutableListOf(inFlight1, prep1b, prep2)

        val result = removeThreadItems(
            queue = queue,
            prepared = prepared,
            inFlight = inFlight1,
            threadOf = { it.first },
            thread = "thr-1",
        )

        assertEquals(listOf(queued2), queue.toList())
        assertEquals(listOf(prep2), prepared)
        assertTrue(result.clearedInFlight)
        assertEquals(3, result.distinctBatchDelta)
        assertEquals(setOf(queued1, inFlight1, prep1b), result.removed.toSet())
    }
}
