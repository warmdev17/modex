package dev.modex

import org.junit.Assert.*
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.IOException
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking

class AttachmentTest {
    @Test fun oldHostJoinedFileReferencesRestoreClickableFilesWithoutChangingPrompt() {
        val marker = "Attached files selected by the user (JSON paths):\n"
        val source = "Please inspect this" + marker + """[{"name":"notes.json","path":"/work/notes.json"},{"name":"manual.pdf","path":"/work/manual.pdf"}]"""
        val restored = readChat(org.json.JSONArray().put(org.json.JSONObject().put("role", "user").put("text", source))).single()
        assertEquals("Please inspect this", restored.text)
        assertEquals(listOf("notes.json", "manual.pdf"), restored.attachments.map { it.name })
        assertEquals(restored, readChat(org.json.JSONArray().put(restored.toJson())).single())
        val trailing = source + " preserve this sentence"
        assertEquals(trailing, readChat(org.json.JSONArray().put(org.json.JSONObject().put("role", "user").put("text", trailing))).single().text)
    }
    @Test fun previewTextIsBoundedAndBinaryIsNotRenderedAsText() {
        val f = java.io.File.createTempFile("modex-preview", ".txt")
        try {
            f.writeText("hello\nworld")
            assertEquals("hello\nworld", attachmentTextPreview(f))
            f.writeBytes(byteArrayOf(0, 1, 2))
            assertNull(attachmentTextPreview(f))
            f.writeBytes(ByteArray(300 * 1024) { 97 })
            val preview = attachmentTextPreview(f)!!
            assertTrue(preview.contains("Preview limited"))
            assertTrue(preview.length < 263000)
        } finally { f.delete() }
    }
    @Test fun readHistoryRemovesOnlyAttachmentDisplayLabelsAndKeepsPaths() {
        val m = org.json.JSONObject().put("role", "user").put("display_text", "please inspect").put("text", "please inspect\n[Image: photo.png]\n[File: notes.txt]")
            .put("attachments", org.json.JSONArray("""[{"path":"/work/photo.png","name":"photo.png","kind":"image"},{"path":"/work/notes.txt","kind":"file"}]"""))
        val read = readChat(org.json.JSONArray().put(m)).single()
        assertEquals("please inspect", read.text)
        assertEquals("notes.txt", read.attachments.last().name)
    }
    @Test fun historyKeepsPreviewMetadataThroughEncryptedSnapshotSerialization() {
        val files = listOf(Attachment("/home/me/p.png", "p.png", "image"), Attachment("/home/me/n.txt", "n.txt", "file"))
        val entry = ChatEntry(role = "You", text = "see these\n[Image: p.png]", attachments = files)
        val restored = readChat(org.json.JSONArray().put(entry.toJson())).single()
        assertEquals(files, restored.attachments)
        assertEquals("see these\n[Image: p.png]", restored.text)
    }
    @Test fun attachmentOnlyTurnAndTextTurnKeepNativeKinds() {
        val files = listOf(Attachment("/state/picture.png", "picture.png", "image"), Attachment("/work/notes.txt", "notes.txt", "file"))
        val p = turnStartParams("t", "", "", attachments = files)
        assertEquals("image", p.getJSONArray("attachments").getJSONObject(0).getString("kind"))
        assertEquals("/work/notes.txt", p.getJSONArray("attachments").getJSONObject(1).getString("path"))
        assertFalse(turnStartParams("t", "hello", "").has("attachments"))
    }
    @Test fun antigravityKnownSizesUseNativeLimitsBeforeSending() {
        assertEquals(ANTIGRAVITY_ATTACHMENTS_UNAVAILABLE, antigravityAttachmentError(listOf(Attachment("/work/note.txt", "note.txt", "file", 4)), supported = false))
        assertEquals("", antigravityAttachmentError(listOf(Attachment("/work/note.txt", "note.txt", "file", 256L * 1024))))
        assertEquals("", antigravityAttachmentError(listOf(Attachment("/work/Record_2026.mp4", "Record_2026.mp4", "file", 25L * 1024 * 1024))))
        assertEquals("Attachments for Antigravity must be at most 20 MiB per image and 100 MiB per file.", antigravityAttachmentError(listOf(Attachment("/work/huge.mp4", "huge.mp4", "file", MAX_FILE_ATTACHMENT_BYTES + 1))))
        assertEquals("Attachments for Antigravity must be at most 20 MiB per image and 100 MiB per file.", antigravityAttachmentError(listOf(Attachment("/work/huge.png", "huge.png", "image", MAX_IMAGE_ATTACHMENT_BYTES + 1))))
        assertEquals(MAX_IMAGE_ATTACHMENT_BYTES, maxAttachmentBytesFor("image"))
        assertEquals(MAX_FILE_ATTACHMENT_BYTES, maxAttachmentBytesFor("file"))
        assertEquals("Antigravity images must be at most 8 MiB total.", antigravityAttachmentError(listOf(
            Attachment("/work/a.jpg", "a.jpg", "image", 5L * 1024 * 1024),
            Attachment("/work/b.png", "b.png", "image", 3L * 1024 * 1024 + 1),
        )))
    }

    @Test fun attachmentStateClearErrorClearsRemoteLimitError() {
        val state = AttachmentState(kotlinx.coroutines.CoroutineScope(kotlinx.coroutines.Dispatchers.Unconfined), { null }, { null })
        state.addRemote("thr-1", RemoteFile("too-big.mp4", "/work/too-big.mp4", false, MAX_FILE_ATTACHMENT_BYTES + 1))
        assertTrue(state.error.contains("100 MiB"))
        state.clearError()
        assertEquals("", state.error)
    }

    @Test fun onlyANonBlankTurnAcknowledgementMayClearSubmittedAttachments() {
        assertTrue(validTurnAcknowledgement(org.json.JSONObject("""{"turn":{"id":"turn-1"}}""")))
        assertFalse(validTurnAcknowledgement(org.json.JSONObject("""{"turn":{}}""")))
        assertFalse(validTurnAcknowledgement(org.json.JSONObject("""{"turn":{"id":7}}""")))
        assertFalse(validTurnAcknowledgement(org.json.JSONObject()))
    }
    @Test fun literalSftpPathEscapesGlobsWithoutChangingSlashesOrSpaces() {
        assertEquals("/work/a\\*b\\?c\\\\d.txt", literalSftpPath("/work/a*b?c\\d.txt"))
        assertEquals("/work/a file.txt", literalSftpPath("/work/a file.txt"))
    }
    @Test fun documentNamesCannotEscapeUploadDirectory() {
        assertEquals("photo.png", attachmentName("../../photo.png"))
        assertEquals("report.txt", attachmentName("C:\\temp\\report.txt"))
        assertFalse(attachmentName("a\nb.txt").contains('\n'))
        assertNotEquals("..", attachmentName(".."))
    }
    @Test fun streamingBoundEnforcedEvenIfDocumentProviderLies() {
        val out = ByteArrayOutputStream()
        assertEquals(4L, copyAttachment(ByteArrayInputStream(byteArrayOf(1,2,3,4)),out,4))
        assertArrayEquals(byteArrayOf(1,2,3,4),out.toByteArray())
        try { copyAttachment(ByteArrayInputStream(ByteArray(5)), ByteArrayOutputStream(),4); fail("oversized stream accepted") } catch (_: IllegalArgumentException) { }
    }
    @Test fun copyAttachmentHonorsCustomAndSftpWriteChunkBufferSizes() {
        val data = ByteArray(100 * 1024) { ((it * 37 + 5) and 0xFF).toByte() }
        assertEquals(31 * 1024, SFTP_WRITE_CHUNK_BYTES)
        for (bufSize in listOf(SFTP_WRITE_CHUNK_BYTES, 4096)) {
            val chunkSizes = mutableListOf<Int>()
            val out = object : ByteArrayOutputStream() {
                override fun write(b: ByteArray, off: Int, len: Int) {
                    chunkSizes += len
                    super.write(b, off, len)
                }
            }
            val written = copyAttachment(ByteArrayInputStream(data), out, limit = 1024 * 1024, bufferSize = bufSize)
            assertEquals(data.size.toLong(), written)
            assertArrayEquals(data, out.toByteArray())
            assertTrue("All chunks must be <= $bufSize, saw $chunkSizes", chunkSizes.all { it in 1..bufSize })
            assertEquals(bufSize, chunkSizes.first())
        }
    }
    @Test fun exportKeepsOriginalBinaryBytesAndPublishesOnlyAfterClose() = runBlocking {
        val source = java.io.File.createTempFile("modex-export", ".apk")
        val bytes = byteArrayOf(0, 1, 2, 3, 127, -1)
        val output = object : ByteArrayOutputStream() { var closed = false; override fun close() { closed = true; super.close() } }
        try {
            source.writeBytes(bytes)
            val destination = exportAttachment(source, { "download-1" }, { output }, { check(output.closed) }, {})
            assertEquals("download-1", destination)
            assertArrayEquals(bytes, output.toByteArray())
            assertEquals("application/vnd.android.package-archive", attachmentMime("app.APK"))
            assertEquals("application/octet-stream", attachmentMime("archive.unknown"))
        } finally { source.delete() }
    }
    @Test fun apkAttachmentHelpersClassifyNamesAndLaunchStrategy() {
        assertTrue(isApkAttachmentName("modex-0.1.0-dev.118-preview.2.apk"))
        assertTrue(isApkAttachmentName("  app.APK  "))
        assertFalse(isApkAttachmentName("apk"))
        assertFalse(isApkAttachmentName("file.apks"))
        assertFalse(isApkAttachmentName("notes.txt"))

        assertEquals(AttachmentOpenStrategy.INSTALL_APK, resolveAttachmentOpenStrategy("app.apk", chooser = true))
        assertEquals(AttachmentOpenStrategy.INSTALL_APK, resolveAttachmentOpenStrategy("app.APK", chooser = false))
        assertEquals(AttachmentOpenStrategy.OPEN_CHOOSER, resolveAttachmentOpenStrategy("doc.pdf", chooser = true))
        assertEquals(AttachmentOpenStrategy.OPEN_DIRECT, resolveAttachmentOpenStrategy("doc.pdf", chooser = false))

        assertEquals(
            ApkInstallLaunchAction.OPEN_PERMISSION_SETTINGS,
            resolveApkInstallLaunchAction(sdkInt = 26, canRequestPackageInstalls = false),
        )
        assertEquals(
            ApkInstallLaunchAction.LAUNCH_INSTALLER,
            resolveApkInstallLaunchAction(sdkInt = 26, canRequestPackageInstalls = true),
        )
        assertEquals(
            ApkInstallLaunchAction.LAUNCH_INSTALLER,
            resolveApkInstallLaunchAction(sdkInt = 25, canRequestPackageInstalls = false),
        )
    }
    @Test fun eachExportCreatesANewDestinationInsteadOfOverwriting() = runBlocking {
        val source = java.io.File.createTempFile("modex-export", ".txt").apply { writeText("same bytes") }
        var next = 0
        val created = mutableListOf<Int>()
        try {
            repeat(2) { exportAttachment(source, { (++next).also(created::add) }, { ByteArrayOutputStream() }, {}, {}) }
            assertEquals(listOf(1, 2), created)
        } finally { source.delete() }
    }
    @Test fun failedOrCancelledExportCleansOnlyItsOwnedDestination() = runBlocking {
        val source = java.io.File.createTempFile("modex-export", ".bin").apply { writeBytes(byteArrayOf(4,5,6)) }
        val cleaned = mutableListOf<String>()
        var published = false
        try {
            try {
                exportAttachment(source, { "failed" }, { throw IOException("provider failed") }, { published = true }, cleaned::add)
                fail("write failure accepted")
            } catch (_: IOException) { }
            try {
                exportAttachment(source, { "cancelled" }, { ByteArrayOutputStream() }, {}, cleaned::add) { throw CancellationException() }
                fail("cancellation accepted")
            } catch (_: CancellationException) { }
            assertEquals(listOf("failed", "cancelled"), cleaned)
            assertFalse(published)
        } finally { source.delete() }
    }
    @Test fun pendingLegacyExportStaysBoundToItsHostAndAttachment() {
        val original = Attachment("/work/original.bin", "original.bin", "file", 6)
        val pending = PendingAttachmentExport("host-a", original, "/cache/original.bin", "application/octet-stream")
        assertEquals("/cache/original.bin", pending.sourceFor("host-a", original)?.path)
        assertNull(pending.sourceFor("host-b", original))
        assertNull(pending.sourceFor("host-a", original.copy(path = "/work/other.bin")))
    }
    @Test fun uploadAttachmentsRootResolvesDefaultAndExplicitStateDirectories() {
        assertEquals("/home/warmdev/.local/state/modex-phone/attachments", uploadAttachmentsRoot("", "/home/warmdev"))
        assertEquals("/home/warmdev/.local/state/modex-phone/attachments", uploadAttachmentsRoot("   ", "/home/warmdev/"))
        assertEquals("/var/lib/modex/attachments", uploadAttachmentsRoot("/var/lib/modex/", "/home/warmdev"))
        assertEquals("/home/warmdev/.local/state/custom/attachments", uploadAttachmentsRoot("~/.local/state/custom", "/home/warmdev"))
        assertEquals("/C:/Users/alice/.local/state/modex-phone/attachments", uploadAttachmentsRoot("", "/C:/Users/alice"))
        assertEquals("/C:/Users/alice/.local/state/custom/attachments", uploadAttachmentsRoot("~/.local/state/custom", "/C:/Users/alice/"))
        assertEquals("/D:/Modex/state/attachments", uploadAttachmentsRoot("""D:\Modex\state\""", "/C:/Users/alice"))
        assertEquals("/C:/Users/alice/Work", toSftpPath("""C:\Users\alice\Work"""))
        assertEquals("C:/Users/alice/Work", fromSftpPath("/C:/Users/alice/Work"))
        assertEquals("C:/", fromSftpPath("/C:/"))
        assertEquals("C:/", fromSftpPath("/C:"))
        assertEquals("/home/alice/Work", fromSftpPath("/home/alice/Work"))
        assertTrue(shouldIgnoreSftpChmodFailure(windowsHost = true, errorId = com.jcraft.jsch.ChannelSftp.SSH_FX_OP_UNSUPPORTED))
        assertFalse(shouldIgnoreSftpChmodFailure(windowsHost = false, errorId = com.jcraft.jsch.ChannelSftp.SSH_FX_OP_UNSUPPORTED))
        assertFalse(shouldIgnoreSftpChmodFailure(windowsHost = true, errorId = com.jcraft.jsch.ChannelSftp.SSH_FX_PERMISSION_DENIED))
        try { uploadAttachmentsRoot("/", "/home/warmdev"); fail("root directory accepted") } catch (_: IllegalArgumentException) { }
        try { uploadAttachmentsRoot("""C:\""", "/C:/Users/alice"); fail("Windows drive root accepted") } catch (_: IllegalArgumentException) { }
        try { uploadAttachmentsRoot("", ""); fail("blank home accepted") } catch (_: IllegalArgumentException) { }
    }
    @Test fun remoteFilesSortByNameAndModifiedWithFoldersFirstAndCaseInsensitiveSearch() {
        val entries = listOf(
            RemoteFile("beta.apk", "/p/beta.apk", directory = false, size = 100, modifiedAt = 1_700_000_200L),
            RemoteFile("Alpha.apk", "/p/Alpha.apk", directory = false, size = 200, modifiedAt = 1_700_000_100L),
            RemoteFile("gamma.apk", "/p/gamma.apk", directory = false, size = 300, modifiedAt = 1_700_000_300L),
            RemoteFile("z-dir", "/p/z-dir", directory = true, size = 0, modifiedAt = 1_700_000_050L),
            RemoteFile("a-dir", "/p/a-dir", directory = true, size = 0, modifiedAt = 1_700_000_500L),
        )
        assertEquals(
            listOf("a-dir", "z-dir", "Alpha.apk", "beta.apk", "gamma.apk"),
            visibleRemoteFiles(entries, folderMode = false, query = "", sort = RemoteFileSort.NAME_ASC).map { it.name },
        )
        assertEquals(
            listOf("z-dir", "a-dir", "gamma.apk", "beta.apk", "Alpha.apk"),
            visibleRemoteFiles(entries, folderMode = false, query = "", sort = RemoteFileSort.NAME_DESC).map { it.name },
        )
        assertEquals(
            listOf("a-dir", "z-dir", "gamma.apk", "beta.apk", "Alpha.apk"),
            visibleRemoteFiles(entries, folderMode = false, query = "", sort = RemoteFileSort.MODIFIED_DESC).map { it.name },
        )
        assertEquals(
            listOf("z-dir", "a-dir", "Alpha.apk", "beta.apk", "gamma.apk"),
            visibleRemoteFiles(entries, folderMode = false, query = "", sort = RemoteFileSort.MODIFIED_ASC).map { it.name },
        )
        assertEquals(
            listOf("Alpha.apk"),
            visibleRemoteFiles(entries, folderMode = false, query = "  alpha ", sort = RemoteFileSort.NAME_ASC).map { it.name },
        )
        assertEquals(
            listOf("z-dir"),
            visibleRemoteFiles(entries, folderMode = true, query = "Z", sort = RemoteFileSort.MODIFIED_DESC).map { it.name },
        )
        assertEquals("", formatRemoteModified(0L))
        assertEquals("", formatRemoteModified(-10L))
        assertTrue(formatRemoteModified(1_700_000_000L, java.util.TimeZone.getTimeZone("UTC"), java.util.Locale.US).contains("Nov 14"))
    }

    @Test fun batchUploadContinuesPastPerFileErrorsAndSurfacesMidBatchDisconnect() = runBlocking {
        assertEquals(MAX_FILE_ATTACHMENT_BYTES, MAX_PREVIEW_DOWNLOAD_BYTES)
        assertEquals(100L * 1024 * 1024, MAX_PREVIEW_DOWNLOAD_BYTES)
        // 1. Per-file error on item #2 must NOT abort items #3 and #4.
        val uploaded = mutableListOf<String>()
        val partialError = runAttachmentUploadBatch(
            items = listOf("a.jpg", "huge.mp4", "c.jpg", "d.jpg"),
            isStillValid = { true },
            isTransportError = { false },
            itemLabel = { it },
            uploadOne = { _, name ->
                if (name == "huge.mp4") throw IllegalArgumentException("File exceeds 100 MiB.")
                Attachment("/att/$name", name, attachmentKind(name), 100)
            },
            onUploaded = { uploaded += it.name },
        )
        assertEquals(listOf("a.jpg", "c.jpg", "d.jpg"), uploaded)
        assertTrue("Expected partial upload summary mentioning huge.mp4, got: $partialError",
            partialError.contains("3 of 4") && partialError.contains("huge.mp4"))

        // 2. Mid-batch transport drop must surface a clear error instead of aborting silently.
        val uploadedBeforeDrop = mutableListOf<String>()
        var stillConnected = true
        val dropError = runAttachmentUploadBatch(
            items = listOf("1.jpg", "2.jpg", "3.jpg", "4.jpg"),
            isStillValid = { stillConnected },
            isTransportError = { it is IOException },
            itemLabel = { it },
            uploadOne = { index, name ->
                if (index == 2) {
                    stillConnected = false
                    throw IOException("SFTP channel closed")
                }
                Attachment("/att/$name", name, "image", 50)
            },
            onUploaded = { uploadedBeforeDrop += it.name },
        )
        assertEquals(listOf("1.jpg", "2.jpg"), uploadedBeforeDrop)
        assertTrue("Expected explicit disconnect message, got: $dropError",
            dropError.contains("2 of 4") && dropError.contains("Connection", ignoreCase = true))

        // 3. Clean batch produces empty error.
        val allUploaded = mutableListOf<String>()
        val cleanError = runAttachmentUploadBatch(
            items = listOf("x.png", "y.png", "z.png"),
            isStillValid = { true },
            isTransportError = { false },
            itemLabel = { it },
            uploadOne = { _, name -> Attachment("/att/$name", name, "image", 42) },
            onUploaded = { allUploaded += it.name },
        )
        assertEquals(listOf("x.png", "y.png", "z.png"), allUploaded)
        assertEquals("", cleanError)
    }

    @Test fun savedDownloadLedgerMatchesByContentPrunesDeadEntriesAndDistinguishesUpdatedFiles() {
        val fileA = java.io.File.createTempFile("modex-sha", ".txt").apply { writeText("v1-content") }
        val fileB = java.io.File.createTempFile("modex-sha", ".txt").apply { writeText("v2-content") }
        try {
            val hashA1 = sha256Hex(fileA)
            val hashA2 = sha256Hex(ByteArrayInputStream("v1-content".toByteArray()))
            val hashB = sha256Hex(fileB)
            assertEquals(hashA1, hashA2)
            assertNotEquals(hashA1, hashB)

            var rawStore = ""
            val ledger = SavedDownloadLedger(
                loadEntries = { parseSavedDownloadRecords(rawStore) },
                saveEntries = { rawStore = encodeSavedDownloadRecords(it) },
                maxEntries = 3,
            )
            val liveUris = mutableSetOf("content://downloads/1")
            val r1 = SavedDownloadRecord("content://downloads/1", "notes.txt", fileA.length(), hashA1, "text/plain")
            ledger.record(r1)

            // Identical name + size + hash & live URI -> reused.
            val hit = ledger.findMatching("notes.txt", fileA.length(), hashA1) { it.uriString in liveUris }
            assertEquals(r1, hit)

            // Same filename, updated content hash -> miss so a new copy is saved instead of returning stale file.
            assertNull(ledger.findMatching("notes.txt", fileB.length(), hashB) { it.uriString in liveUris })

            // Same name + hash, different size -> miss.
            assertNull(ledger.findMatching("notes.txt", fileA.length() + 1L, hashA1) { it.uriString in liveUris })

            // Dead URI (user deleted from Files app) -> pruned and returns null.
            liveUris.clear()
            assertNull(ledger.findMatching("notes.txt", fileA.length(), hashA1) { it.uriString in liveUris })
            assertTrue(parseSavedDownloadRecords(rawStore).isEmpty())

            // Max entries and URI deduplication.
            val r2 = SavedDownloadRecord("content://downloads/2", "a.bin", 10L, "ha", "application/octet-stream")
            val r3 = SavedDownloadRecord("content://downloads/3", "b.bin", 20L, "hb", "application/octet-stream")
            val r4 = SavedDownloadRecord("content://downloads/4", "c.bin", 30L, "hc", "application/octet-stream")
            ledger.record(r2)
            ledger.record(r3)
            ledger.record(r4)
            ledger.record(r2.copy(size = 11L))
            val stored = parseSavedDownloadRecords(rawStore)
            assertEquals(listOf("content://downloads/2", "content://downloads/4", "content://downloads/3"), stored.map { it.uriString })
            assertEquals(11L, stored.first().size)
        } finally {
            fileA.delete()
            fileB.delete()
        }
    }

    @Test fun queuedUploadHelpersEnforceCapAndFormatDynamicProgress() {
        assertTrue(canQueueAttachments(existingDraftCount = 2, queuedForThreadCount = 3, incomingCount = 3))
        assertFalse(canQueueAttachments(existingDraftCount = 2, queuedForThreadCount = 3, incomingCount = 4))
        assertFalse(canQueueAttachments(existingDraftCount = 8, queuedForThreadCount = 0, incomingCount = 1))

        assertTrue(formatUploadBatchProgress("a.jpg", 1, 1).contains("a.jpg"))
        assertFalse(formatUploadBatchProgress("a.jpg", 1, 1).contains("(1/1)"))
        assertTrue(formatUploadBatchProgress("a.jpg", 1, 3).contains("(1/3)"))
        assertTrue(formatUploadBatchProgress("a.jpg", 2, 3, 2048L).contains("(2/3) · 2 KiB"))
        assertTrue(formatUploadBatchProgress("a.jpg", 1, 1, 4096L).contains("4 KiB"))
    }

    @Test fun queuedUploadsDrainDynamicallyAddedItemsHandlePartialErrorsAndCleanupOnDrop() = runBlocking {
        // 1. Items added while the first upload is in flight drain in FIFO order with dynamic denominator.
        val queue = ArrayDeque(listOf("a.jpg"))
        var total = 1
        val progressSeen = mutableListOf<String>()
        val uploaded = mutableListOf<String>()
        val finished = mutableListOf<String>()
        val cleanErr = runQueuedAttachmentUploads(
            takeNext = {
                val next = if (queue.isEmpty()) null else queue.removeFirst()
                next?.let { it to total }
            },
            remainingQueuedCount = { queue.size },
            clearRemaining = { queue.toList().also { queue.clear() } },
            isStillValid = { true },
            isTransportError = { false },
            itemLabel = { it },
            uploadOne = { completedSoFar, _, name ->
                if (name == "a.jpg") {
                    // User selects two more photos while a.jpg is uploading.
                    queue.addLast("b.jpg")
                    queue.addLast("c.jpg")
                    total += 2
                }
                progressSeen += "(${completedSoFar + 1}/$total)"
                Attachment("/att/$name", name, "image", 10)
            },
            onUploaded = { _, att -> uploaded += att.name },
            onItemFinished = { finished += it },
        )
        assertEquals("", cleanErr)
        assertEquals(listOf("a.jpg", "b.jpg", "c.jpg"), uploaded)
        assertEquals(listOf("(1/3)", "(2/3)", "(3/3)"), progressSeen)
        assertEquals(listOf("a.jpg", "b.jpg", "c.jpg"), finished)

        // 2. Per-file failure skips only the bad file; transport drop drains & finishes remaining items.
        val queue2 = ArrayDeque(listOf("ok.jpg", "bad.mp4", "drop.jpg", "queued1.jpg", "queued2.jpg"))
        val uploaded2 = mutableListOf<String>()
        val finished2 = mutableListOf<String>()
        var connected = true
        val partialErr = runQueuedAttachmentUploads(
            takeNext = {
                val next = if (queue2.isEmpty()) null else queue2.removeFirst()
                next?.let { it to 5 }
            },
            remainingQueuedCount = { queue2.size },
            clearRemaining = { queue2.toList().also { queue2.clear() } },
            isStillValid = { connected },
            isTransportError = { it is IOException },
            itemLabel = { it },
            uploadOne = { _, _, name ->
                when (name) {
                    "bad.mp4" -> throw IllegalArgumentException("too big")
                    "drop.jpg" -> {
                        connected = false
                        throw IOException("SFTP dropped")
                    }
                    else -> Attachment("/att/$name", name, "image", 10)
                }
            },
            onUploaded = { _, att -> uploaded2 += att.name },
            onItemFinished = { finished2 += it },
        )
        assertEquals(listOf("ok.jpg"), uploaded2)
        assertTrue(partialErr.contains("1 of 5"))
        // Every queued item must receive onItemFinished so keepAlive references never leak.
        assertEquals(setOf("ok.jpg", "bad.mp4", "drop.jpg", "queued1.jpg", "queued2.jpg"), finished2.toSet())
        assertTrue(queue2.isEmpty())

        // 3. Per-file error alone (no disconnect) finishes remaining queued items and reports summary.
        val queue3 = ArrayDeque(listOf("good1.jpg", "oversize.mp4", "good2.jpg"))
        val uploaded3 = mutableListOf<String>()
        val err3 = runQueuedAttachmentUploads(
            takeNext = {
                val next = if (queue3.isEmpty()) null else queue3.removeFirst()
                next?.let { it to 3 }
            },
            remainingQueuedCount = { queue3.size },
            clearRemaining = { queue3.toList().also { queue3.clear() } },
            isStillValid = { true },
            isTransportError = { false },
            itemLabel = { it },
            uploadOne = { _, _, name ->
                if (name == "oversize.mp4") throw IllegalArgumentException("limit")
                Attachment("/att/$name", name, attachmentKind(name), 10)
            },
            onUploaded = { _, att -> uploaded3 += att.name },
        )
        assertEquals(listOf("good1.jpg", "good2.jpg"), uploaded3)
        assertTrue(err3.contains("2 of 3") && err3.contains("oversize.mp4"))
    }

    @Test fun attachmentStateAllowsAddRemoteWhenNotBrowsingAndTracksWorkingFlag() {
        val state = AttachmentState(kotlinx.coroutines.CoroutineScope(kotlinx.coroutines.Dispatchers.Unconfined), { null }, { null })
        assertFalse(state.uploading)
        assertFalse(state.browsing)
        assertFalse(state.working)
        state.addRemote("thr-1", RemoteFile("notes.txt", "/work/notes.txt", false, 128))
        assertEquals(1, state.drafts["thr-1"].orEmpty().size)
        assertEquals(0, state.pendingUploadCountFor("thr-1"))
    }

    @Test fun attachmentPreviewCachePrunesLeastRecentlyUsedTo150MiBCapAndHonorsKeepDir() {
        assertEquals(150L * 1024L * 1024L, ATTACHMENT_PREVIEW_CACHE_MAX_BYTES)
        val root = java.nio.file.Files.createTempDirectory("modex-preview-lru").toFile()
        try {
            val dirA = java.io.File(root, "a").apply { mkdirs() }
            val dirB = java.io.File(root, "b").apply { mkdirs() }
            val dirC = java.io.File(root, "c").apply { mkdirs() }
            val chunk = ByteArray(20 * 1024)
            val fileA = java.io.File(dirA, "a.bin").apply { writeBytes(chunk) }
            val fileB = java.io.File(dirB, "b.bin").apply { writeBytes(chunk) }
            val fileC = java.io.File(dirC, "c.bin").apply { writeBytes(chunk) }

            // Initially a is oldest, b is middle, c is newest. Touch a so b becomes LRU.
            touchAttachmentPreviewEntry(dirA, fileA, nowMs = 1_000L)
            touchAttachmentPreviewEntry(dirB, fileB, nowMs = 2_000L)
            touchAttachmentPreviewEntry(dirC, fileC, nowMs = 3_000L)
            touchAttachmentPreviewEntry(dirA, fileA, nowMs = 4_000L)

            pruneAttachmentPreviewCache(root, maxBytes = 45L * 1024L)
            assertTrue("Touched entry a must survive LRU eviction", dirA.exists())
            assertFalse("Least-recently-used entry b must be evicted", dirB.exists())
            assertTrue("Recent entry c must survive LRU eviction", dirC.exists())

            // keepDir must survive even when its own size exceeds maxBytes.
            pruneAttachmentPreviewCache(root, keepDir = dirA, maxBytes = 10L * 1024L)
            assertTrue("keepDir a must never be deleted", dirA.exists())
            assertFalse("Older non-kept entry c must be evicted", dirC.exists())
        } finally {
            root.deleteRecursively()
        }
    }

    @Test fun uploadedAttachmentCacheSeedsFindsIsolatesHostsAndPrunesIndependently() {
        val root = java.nio.file.Files.createTempDirectory("modex-uploaded-cache").toFile()
        val source = java.io.File.createTempFile("modex-src", ".png")
        try {
            val payload = ByteArray(16 * 1024) { (it * 13 and 0xFF).toByte() }
            source.writeBytes(payload)
            val attA = Attachment("/state/attachments/1/photo.png", "photo.png", "image", payload.size.toLong())
            val attB = Attachment("/state/attachments/2/other.png", "other.png", "image", payload.size.toLong())

            val seededA = seedUploadedAttachmentCache(root, "host-a", attA, source)
            assertNotNull(seededA)
            assertTrue(seededA!!.isFile)
            assertArrayEquals(payload, seededA.readBytes())

            // Direct hit for matching host + path + size.
            assertEquals(seededA.absolutePath, findUploadedAttachmentCache(root, "host-a", attA)?.absolutePath)
            // Isolated per host.
            assertNull(findUploadedAttachmentCache(root, "host-b", attA))
            // Rejects mismatched size metadata.
            assertNull(findUploadedAttachmentCache(root, "host-a", attA.copy(size = payload.size.toLong() + 1L)))
            // Byte-array seed helper works identically (used by annotated screenshots).
            val seededB = seedUploadedAttachmentCacheBytes(root, "host-a", attB, payload)
            assertNotNull(seededB)
            assertEquals(seededB!!.absolutePath, findUploadedAttachmentCache(root, "host-a", attB)?.absolutePath)
            assertTrue(uploadedAttachmentCacheDir(root, "host-a", attA.path).name.startsWith("up-"))
            assertTrue(uploadedAttachmentCacheDir(root, "host-a", attB.path).name.startsWith("up-"))

            // Each uploaded image is an independent LRU dir, so pruning evicts only the older one.
            touchAttachmentPreviewEntry(seededA.parentFile!!, seededA, nowMs = 1_000L)
            touchAttachmentPreviewEntry(seededB.parentFile!!, seededB, nowMs = 2_000L)
            pruneAttachmentPreviewCache(root, maxBytes = 20L * 1024L)
            assertNull("Older uploaded entry A must be evicted", findUploadedAttachmentCache(root, "host-a", attA))
            assertNotNull("Newer uploaded entry B must survive LRU prune", findUploadedAttachmentCache(root, "host-a", attB))

            // Host-scoped eviction removes only host-a entries and preserves host-b.
            val seededHostB = seedUploadedAttachmentCacheBytes(root, "host-b", attA, payload)
            assertNotNull(seededHostB)
            evictHostAttachmentPreviewCache(root, "host-a")
            assertNull("host-a entry must be wiped", findUploadedAttachmentCache(root, "host-a", attB))
            assertNotNull("host-b entry must survive host-a eviction", findUploadedAttachmentCache(root, "host-b", attA))
        } finally {
            source.delete()
            root.deleteRecursively()
        }
    }
}
