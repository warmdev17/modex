package dev.modex

import android.content.ContentResolver
import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

internal suspend fun <T> runAttachmentUploadBatch(
    items: List<T>,
    isStillValid: () -> Boolean,
    isTransportError: (Exception) -> Boolean,
    itemLabel: (T) -> String,
    uploadOne: suspend (Int, T) -> Attachment,
    onUploaded: (Attachment) -> Unit,
): String {
    var uploaded = 0
    val failedNames = mutableListOf<String>()
    var interrupted = false
    for ((index, item) in items.withIndex()) {
        if (!isStillValid()) {
            interrupted = true
            break
        }
        try {
            val file = uploadOne(index, item)
            if (!isStillValid()) {
                interrupted = true
                break
            }
            uploaded++
            onUploaded(file)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            if (!isStillValid() || isTransportError(failure)) {
                interrupted = true
                break
            }
            failedNames += itemLabel(item).ifBlank { "file ${index + 1}" }
        }
    }
    if (interrupted) {
        return if (uploaded > 0) {
            trNow(
                "Uploaded $uploaded of ${items.size} files before the connection dropped. Reconnect and select the remaining files again.",
                "Đã tải lên $uploaded/${items.size} tệp trước khi mất kết nối. Hãy kết nối lại rồi chọn các tệp còn lại.",
            )
        } else {
            trNow(
                "Connection dropped during upload. Reconnect and select the files again.",
                "Mất kết nối khi đang tải lên. Hãy kết nối lại và chọn lại tệp.",
            )
        }
    }
    if (failedNames.isNotEmpty()) {
        val sample = failedNames.take(2).joinToString(", ") + if (failedNames.size > 2) ", …" else ""
        return if (uploaded > 0) {
            trNow(
                "Uploaded $uploaded of ${items.size} files. Skipped ${failedNames.size} ($sample): check file access and size limits (20 MiB images / 100 MiB files).",
                "Đã tải lên $uploaded/${items.size} tệp. Bỏ qua ${failedNames.size} tệp ($sample): kiểm tra quyền truy cập và giới hạn dung lượng (20 MiB ảnh / 100 MiB tệp).",
            )
        } else {
            trNow(
                "Could not upload $sample. Check file access, SFTP, and size limits (20 MiB images / 100 MiB files).",
                "Không thể tải lên $sample. Kiểm tra quyền truy cập tệp, SFTP và giới hạn dung lượng (20 MiB ảnh / 100 MiB tệp).",
            )
        }
    }
    return ""
}

internal fun canQueueAttachments(
    existingDraftCount: Int,
    queuedForThreadCount: Int,
    incomingCount: Int,
    maxAttachments: Int = MAX_ATTACHMENTS,
): Boolean = incomingCount >= 0 &&
    existingDraftCount >= 0 &&
    queuedForThreadCount >= 0 &&
    existingDraftCount + queuedForThreadCount + incomingCount <= maxAttachments

internal fun formatUploadBatchProgress(
    fileName: String,
    completedIndex: Int,
    totalCount: Int,
    uploadedBytes: Long? = null,
): String {
    val prefix = if (totalCount > 1) {
        trNow("Uploading $fileName ($completedIndex/$totalCount)", "Đang tải $fileName ($completedIndex/$totalCount)")
    } else {
        trNow("Uploading $fileName", "Đang tải $fileName")
    }
    return if (uploadedBytes != null) {
        "$prefix · ${uploadedBytes / 1024} KiB"
    } else {
        "$prefix…"
    }
}

internal suspend fun <T> runQueuedAttachmentUploads(
    takeNext: () -> Pair<T, Int>?,
    remainingQueuedCount: () -> Int,
    clearRemaining: () -> List<T>,
    isStillValid: () -> Boolean,
    isTransportError: (Exception) -> Boolean,
    itemLabel: (T) -> String,
    uploadOne: suspend (completedSoFar: Int, totalCount: Int, item: T) -> Attachment,
    onUploaded: (T, Attachment) -> Unit,
    onItemFinished: (T) -> Unit = {},
): String {
    var completedSoFar = 0
    var uploaded = 0
    var lastTotal = 0
    val failedNames = mutableListOf<String>()
    var interrupted = false
    var droppedRemaining = 0
    while (true) {
        if (!isStillValid()) {
            interrupted = true
            val drained = clearRemaining()
            drained.forEach(onItemFinished)
            droppedRemaining = drained.size
            break
        }
        val (item, totalCount) = takeNext() ?: break
        lastTotal = maxOf(lastTotal, totalCount)
        try {
            val file = uploadOne(completedSoFar, totalCount, item)
            if (!isStillValid()) {
                interrupted = true
                val drained = clearRemaining()
                drained.forEach(onItemFinished)
                droppedRemaining = 1 + drained.size
                break
            }
            uploaded++
            onUploaded(item, file)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            if (!isStillValid() || isTransportError(failure)) {
                interrupted = true
                val drained = clearRemaining()
                drained.forEach(onItemFinished)
                droppedRemaining = 1 + drained.size
                break
            }
            failedNames += itemLabel(item).ifBlank { "file ${completedSoFar + 1}" }
        } finally {
            completedSoFar++
            onItemFinished(item)
        }
    }
    if (interrupted) {
        val total = maxOf(lastTotal, uploaded + failedNames.size + droppedRemaining + remainingQueuedCount())
        return if (uploaded > 0) {
            trNow(
                "Uploaded $uploaded of $total files before the connection dropped. Reconnect and select the remaining files again.",
                "Đã tải lên $uploaded/$total tệp trước khi mất kết nối. Hãy kết nối lại rồi chọn các tệp còn lại.",
            )
        } else {
            trNow(
                "Connection dropped during upload. Reconnect and select the files again.",
                "Mất kết nối khi đang tải lên. Hãy kết nối lại và chọn lại tệp.",
            )
        }
    }
    if (failedNames.isNotEmpty()) {
        val total = maxOf(lastTotal, uploaded + failedNames.size)
        val sample = failedNames.take(2).joinToString(", ") + if (failedNames.size > 2) ", …" else ""
        return if (uploaded > 0) {
            trNow(
                "Uploaded $uploaded of $total files. Skipped ${failedNames.size} ($sample): check file access and size limits (20 MiB images / 100 MiB files).",
                "Đã tải lên $uploaded/$total tệp. Bỏ qua ${failedNames.size} tệp ($sample): kiểm tra quyền truy cập và giới hạn dung lượng (20 MiB ảnh / 100 MiB tệp).",
            )
        } else {
            trNow(
                "Could not upload $sample. Check file access, SFTP, and size limits (20 MiB images / 100 MiB files).",
                "Không thể tải lên $sample. Kiểm tra quyền truy cập tệp, SFTP và giới hạn dung lượng (20 MiB ảnh / 100 MiB tệp).",
            )
        }
    }
    return ""
}

/** Draft metadata stays in the app ViewModel, scoped to its host and originating thread. */
internal class AttachmentState(private val scope: CoroutineScope, private val transport: () -> SshTransport?, private val connection: () -> Connection?, private val changed: () -> Unit = {}) {
    private data class QueuedPhoneUpload(
        val thread: String,
        val uri: Uri,
        val resolver: ContentResolver,
        val defaultName: String,
        val fallbackMimeType: String?,
        val keepAlive: Any?,
        val appContext: Context?,
        val sendOriginal: Boolean,
    )

    private var lastDirectories = emptyMap<String,String>()
    fun directoryFor(thread: String): String = lastDirectories[thread] ?: "."
    fun directoriesJson() = org.json.JSONObject(lastDirectories)
    fun restoreDirectories(data: org.json.JSONObject?) { lastDirectories = data?.keys()?.asSequence()?.associateWith { data.getString(it) }.orEmpty() }
    var drafts by mutableStateOf(mapOf<String,List<Attachment>>()); private set
    var directory by mutableStateOf<RemoteDirectory?>(null); private set
    var uploading by mutableStateOf(false); private set
    var browsing by mutableStateOf(false); private set
    val working: Boolean get() = uploading || browsing
    private var pendingUploadCounts by mutableStateOf<Map<String, Int>>(emptyMap())
    fun pendingUploadCountFor(thread: String): Int = pendingUploadCounts[thread] ?: 0
    var error by mutableStateOf(""); private set
    var attemptedPath by mutableStateOf(""); private set
    var progress by mutableStateOf(""); private set
    @Volatile var generation = 0; private set
    private var browseContext = ""
    private var uploadJob: Job? = null
    private var browseJob: Job? = null
    private var activeUploadId = 0L
    private val uploadQueueLock = Any()
    private val uploadQueue = ArrayDeque<QueuedPhoneUpload>()
    private var inFlightUpload: QueuedPhoneUpload? = null
    private var uploadBatchTotal = 0

    private fun computePendingUploadCountsLocked(): Map<String, Int> {
        val counts = mutableMapOf<String, Int>()
        inFlightUpload?.let { counts[it.thread] = (counts[it.thread] ?: 0) + 1 }
        for (item in uploadQueue) {
            counts[item.thread] = (counts[item.thread] ?: 0) + 1
        }
        return counts
    }

    private fun syncPendingUploadCounts(fromBackground: Boolean = false) {
        val snapshot = synchronized(uploadQueueLock) { computePendingUploadCountsLocked() }
        if (fromBackground) {
            scope.launch { pendingUploadCounts = snapshot }
        } else {
            pendingUploadCounts = snapshot
        }
    }

    private fun drainUploadQueueLocked(): List<QueuedPhoneUpload> {
        if (uploadQueue.isEmpty()) return emptyList()
        val drained = uploadQueue.toList()
        uploadQueue.clear()
        return drained
    }

    fun cancelActiveOperations() {
        generation++
        activeUploadId++
        uploadJob?.cancel()
        uploadJob = null
        browseJob?.cancel()
        browseJob = null
        val dropped = synchronized(uploadQueueLock) {
            val all = mutableListOf<QueuedPhoneUpload>()
            inFlightUpload?.let { all += it }
            all += drainUploadQueueLocked()
            inFlightUpload = null
            uploadBatchTotal = 0
            all
        }
        dropped.forEach { it.keepAlive?.hashCode() }
        pendingUploadCounts = emptyMap()
        uploading = false
        browsing = false
        progress = ""
    }

    fun clear() {
        cancelActiveOperations()
        lastDirectories = emptyMap()
        drafts = emptyMap()
        directory = null
        error = ""
        attemptedPath = ""
        browseContext = ""
    }
    fun clearError() { if (error.isNotEmpty()) error = "" }
    fun remove(thread: String, path: String) {
        drafts = drafts + (thread to drafts[thread].orEmpty().filter { it.path != path })
        clearError()
    }
    fun sent(thread: String, paths: Set<String>) { drafts = drafts + (thread to drafts[thread].orEmpty().filter { it.path !in paths }) }
    fun clearThread(thread: String) {
        drafts = drafts - thread
        lastDirectories = lastDirectories - thread
        val removed = synchronized(uploadQueueLock) {
            val kept = mutableListOf<QueuedPhoneUpload>()
            val dropped = mutableListOf<QueuedPhoneUpload>()
            for (item in uploadQueue) {
                if (item.thread == thread) dropped += item else kept += item
            }
            uploadQueue.clear()
            uploadQueue.addAll(kept)
            if (dropped.isNotEmpty()) {
                uploadBatchTotal = (uploadBatchTotal - dropped.size).coerceAtLeast(0)
            }
            dropped
        }
        removed.forEach { it.keepAlive?.hashCode() }
        if (removed.isNotEmpty()) syncPendingUploadCounts()
    }
    fun addRemote(thread: String, file: RemoteFile) {
        if (thread.isBlank() || file.directory) return
        val kind = attachmentKind(file.name)
        val limit = maxAttachmentBytesFor(kind)
        if (file.size > limit) {
            error = if (kind == "image") trNow("Select images up to 20 MiB.", "Chọn ảnh tối đa 20 MiB.")
            else trNow("Select files up to 100 MiB.", "Chọn tệp tối đa 100 MiB.")
            return
        }
        append(thread, Attachment(file.path, file.name, kind, file.size), clearError = true, countQueued = true)
    }
    private fun append(thread: String, file: Attachment, clearError: Boolean = true, countQueued: Boolean = true) {
        val existing = drafts[thread].orEmpty()
        if (existing.any { it.path == file.path }) return
        val reserved = existing.size + (if (countQueued) pendingUploadCountFor(thread) else 0)
        if (reserved >= MAX_ATTACHMENTS) { error = trNow("Attach up to 8 files per message.", "Đính kèm tối đa 8 tệp mỗi tin nhắn."); return }
        drafts = drafts + (thread to (existing + file))
        if (clearError) error = ""
    }
    fun browse(path: String, thread: String = "") {
        val context = if (thread.isBlank()) "project" else "thread:$thread"
        if (context != browseContext) {
            browseContext = context
            directory = null
            error = ""
        }
        attemptedPath = path
        if (browsing) return
        val current = transport() ?: return
        val revision = generation
        browsing = true; error = ""
        if (!uploading) progress = "Loading files…"
        browseJob?.cancel()
        browseJob = scope.launch {
            try {
                val result = withContext(Dispatchers.IO) { current.listRemoteDirectory(path) }
                if (generation == revision && browseContext == context && transport() === current) {
                    directory = result
                    if (thread.isNotBlank()) { lastDirectories = lastDirectories + (thread to result.path); changed() }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                if (generation == revision && browseContext == context) error = "Could not open this folder. Check its path, read permission and SFTP availability."
            } finally {
                if (generation == revision) {
                    browsing = false
                    if (!uploading) progress = ""
                }
            }
        }
    }
    fun createDirectory(name: String) {
        if (browsing || !validDirectoryName(name)) return
        val current = transport() ?: return
        val parent = directory?.path ?: return
        val revision = generation
        browsing = true; error = ""
        browseJob?.cancel()
        browseJob = scope.launch {
            try {
                withContext(Dispatchers.IO) { current.createRemoteDirectory(parent, name) }
                if (generation == revision) {
                    browsing = false
                    if (transport() === current) browse(parent.trimEnd('/') + "/" + name)
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                if (generation == revision) { browsing = false; error = "Could not create folder. Check its name and write permission; refresh before retrying." }
            }
        }
    }
    fun fromPhone(
        thread: String,
        uris: List<Uri>,
        revision: Int,
        resolver: ContentResolver,
        defaultName: String = "attachment",
        fallbackMimeType: String? = null,
        keepAlive: Any? = null,
        appContext: Context? = null,
        sendOriginal: Boolean = false,
    ) {
        if (revision != generation || thread.isBlank() || uris.isEmpty()) return
        val uniqueUris = uris.distinct()
        val (freshUris, queuedForThread) = synchronized(uploadQueueLock) {
            val activeUris = mutableSetOf<Uri>()
            var threadQueued = 0
            inFlightUpload?.takeIf { it.thread == thread }?.let {
                activeUris += it.uri
                threadQueued++
            }
            for (item in uploadQueue) {
                if (item.thread == thread) {
                    activeUris += item.uri
                    threadQueued++
                }
            }
            uniqueUris.filterNot { it in activeUris } to threadQueued
        }
        if (freshUris.isEmpty()) return
        if (!canQueueAttachments(drafts[thread].orEmpty().size, queuedForThread, freshUris.size)) {
            error = trNow("Attach up to 8 files per message.", "Đính kèm tối đa 8 tệp mỗi tin nhắn.")
            return
        }
        val current = transport() ?: return
        val host = connection() ?: return
        synchronized(uploadQueueLock) {
            freshUris.forEach { uri ->
                uploadQueue.addLast(
                    QueuedPhoneUpload(
                        thread = thread,
                        uri = uri,
                        resolver = resolver,
                        defaultName = defaultName,
                        fallbackMimeType = fallbackMimeType,
                        keepAlive = keepAlive,
                        appContext = appContext,
                        sendOriginal = sendOriginal,
                    ),
                )
            }
            uploadBatchTotal += freshUris.size
        }
        syncPendingUploadCounts()
        error = ""
        if (uploadJob?.isActive != true) {
            startUploadWorker(revision, current, host)
        }
    }

    private fun startUploadWorker(revision: Int, current: SshTransport, host: Connection) {
        uploading = true
        progress = trNow("Preparing upload…", "Đang chuẩn bị tải lên…")
        val uploadId = ++activeUploadId
        uploadJob = scope.launch {
            var batchError = ""
            try {
                batchError = withContext(Dispatchers.IO) {
                    val resolvedNames = mutableMapOf<QueuedPhoneUpload, String>()
                    runQueuedAttachmentUploads(
                        takeNext = {
                            synchronized(uploadQueueLock) {
                                val next = if (uploadQueue.isEmpty()) null else uploadQueue.removeFirst()
                                inFlightUpload = next
                                next?.let { it to uploadBatchTotal }
                            }
                        },
                        remainingQueuedCount = { synchronized(uploadQueueLock) { uploadQueue.size } },
                        clearRemaining = { synchronized(uploadQueueLock) { drainUploadQueueLocked() } },
                        isStillValid = { generation == revision && activeUploadId == uploadId && transport() === current && !current.isClosed },
                        isTransportError = { failure ->
                            failure !is java.io.FileNotFoundException &&
                                (failure is com.jcraft.jsch.JSchException || current.isClosed)
                        },
                        itemLabel = { item -> resolvedNames[item] ?: attachmentName(item.uri.lastPathSegment ?: item.defaultName) },
                        uploadOne = { completedSoFar, _, item ->
                            var queriedName: String? = null
                            var declaredSize: Long? = null
                            runCatching {
                                item.resolver.query(item.uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { cursor ->
                                    if (cursor.moveToFirst()) {
                                        val n = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                                        if (n >= 0 && !cursor.isNull(n)) queriedName = cursor.getString(n)
                                        val size = cursor.getColumnIndex(OpenableColumns.SIZE)
                                        if (size >= 0 && !cursor.isNull(size)) declaredSize = cursor.getLong(size)
                                    }
                                }
                            }
                            val declaredMime = item.resolver.getType(item.uri)
                            val name = resolveUploadFileName(queriedName, item.defaultName, declaredMime, item.fallbackMimeType)
                            resolvedNames[item] = name
                            var lastCompressUpdate = 0L
                            val prepared = if (item.appContext != null) {
                                prepareUploadMedia(
                                    appContext = item.appContext,
                                    resolver = item.resolver,
                                    uri = item.uri,
                                    name = name,
                                    declaredMime = declaredMime,
                                    declaredSize = declaredSize,
                                    sendOriginal = item.sendOriginal,
                                ) { label ->
                                    val now = System.currentTimeMillis()
                                    if (now - lastCompressUpdate >= 120) {
                                        lastCompressUpdate = now
                                        scope.launch { if (generation == revision && uploading) progress = label }
                                    }
                                }
                            } else {
                                val kind = attachmentKind(name)
                                val limit = maxAttachmentBytesFor(kind)
                                require(declaredSize == null || declaredSize!! <= limit) {
                                    if (kind == "image") trNow("Image exceeds 20 MiB.", "Ảnh vượt quá 20 MiB.")
                                    else trNow("File exceeds 100 MiB.", "Tệp vượt quá 100 MiB.")
                                }
                                PreparedUploadMedia(
                                    name = name,
                                    openStream = { item.resolver.openInputStream(item.uri) ?: error(trNow("Document unavailable.", "Không thể mở tài liệu.")) },
                                    sizeBytes = declaredSize,
                                )
                            }
                            resolvedNames[item] = prepared.name
                            try {
                                if (generation != revision || transport() !== current || current.isClosed) {
                                    throw java.io.IOException("Upload cancelled")
                                }
                                var lastUpdate = 0L
                                val initialTotal = synchronized(uploadQueueLock) { uploadBatchTotal }
                                scope.launch {
                                    if (generation == revision && uploading) {
                                        progress = formatUploadBatchProgress(prepared.name, completedSoFar + 1, initialTotal)
                                    }
                                }
                                prepared.openStream().use { input ->
                                    current.uploadAttachment(host.state, prepared.name, input) { bytes ->
                                        val now = System.currentTimeMillis()
                                        if (now - lastUpdate >= 150) {
                                            lastUpdate = now
                                            val liveTotal = synchronized(uploadQueueLock) { uploadBatchTotal }
                                            scope.launch {
                                                if (generation == revision && uploading) {
                                                    progress = formatUploadBatchProgress(prepared.name, completedSoFar + 1, liveTotal, bytes)
                                                }
                                            }
                                        }
                                    }
                                }
                            } finally {
                                prepared.cleanup()
                            }
                        },
                        onUploaded = { item, file ->
                            scope.launch {
                                if (generation == revision && transport() === current) {
                                    append(item.thread, file, clearError = false, countQueued = false)
                                }
                            }
                        },
                        onItemFinished = { item ->
                            // Keep platform TransferableContent / InputContentInfo referenced until upload completes.
                            item.keepAlive?.hashCode()
                            synchronized(uploadQueueLock) {
                                if (inFlightUpload === item) inFlightUpload = null
                            }
                            syncPendingUploadCounts(fromBackground = true)
                        },
                    )
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                if (generation == revision) {
                    batchError = trNow(
                        "Upload stopped. Check SFTP access and size limits (20 MiB images / 100 MiB files).",
                        "Tải lên đã dừng. Kiểm tra SFTP và giới hạn dung lượng (20 MiB ảnh / 100 MiB tệp).",
                    )
                }
            } finally {
                if (generation == revision && activeUploadId == uploadId) {
                    val hasMore = synchronized(uploadQueueLock) { uploadQueue.isNotEmpty() }
                    if (hasMore && transport() === current && !current.isClosed && batchError.isEmpty()) {
                        startUploadWorker(revision, current, host)
                    } else {
                        val dropped = synchronized(uploadQueueLock) {
                            inFlightUpload = null
                            uploadBatchTotal = 0
                            drainUploadQueueLocked()
                        }
                        dropped.forEach { it.keepAlive?.hashCode() }
                        syncPendingUploadCounts()
                        error = batchError
                        uploading = false
                        progress = ""
                    }
                }
            }
        }
    }
}
