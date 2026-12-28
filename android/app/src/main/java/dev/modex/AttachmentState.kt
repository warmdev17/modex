package dev.modex

import android.content.ContentResolver
import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.io.InputStream
import java.util.Locale
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

private const val MAX_PREPARED_WAVE_ITEMS = 4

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

internal fun uploadProgressFraction(uploadedBytes: Long, totalBytes: Long?): Float? {
    if (totalBytes == null || totalBytes <= 0L) return null
    return (uploadedBytes.toDouble() / totalBytes.toDouble()).toFloat().coerceIn(0f, 1f)
}

internal fun formatUploadBytes(bytes: Long): String {
    val safe = bytes.coerceAtLeast(0L)
    return when {
        safe < 1024L -> "$safe B"
        safe < 1024L * 1024L -> "${safe / 1024L} KB"
        else -> String.format(Locale.US, "%.1f MB", safe / (1024.0 * 1024.0))
    }
}

internal fun formatTransferRate(bytesPerSecond: Long): String = "${formatUploadBytes(bytesPerSecond)}/s"

internal class UploadSpeedTracker(
    startTimeMs: Long,
    private val smoothingAlpha: Double = 0.35,
) {
    private var lastTimeMs: Long = startTimeMs
    private var lastBytes: Long = 0L
    var smoothedBytesPerSecond: Long? = null
        private set

    fun record(totalBytes: Long, nowMs: Long): Long? {
        val deltaBytes = totalBytes - lastBytes
        val deltaMs = nowMs - lastTimeMs
        if (deltaBytes <= 0L || deltaMs < 50L) return smoothedBytesPerSecond
        val instantBps = (deltaBytes.toDouble() * 1000.0) / deltaMs.toDouble()
        val prev = smoothedBytesPerSecond
        val next = if (prev == null) {
            instantBps
        } else {
            smoothingAlpha * instantBps + (1.0 - smoothingAlpha) * prev.toDouble()
        }
        lastBytes = totalBytes
        lastTimeMs = nowMs
        smoothedBytesPerSecond = next.toLong().coerceAtLeast(0L)
        return smoothedBytesPerSecond
    }
}

internal fun shouldRetryBatchUploadOnChannelDrop(
    failure: Exception,
    sshClosed: Boolean,
    sftpClosed: Boolean,
    bytesWritten: Long,
    alreadyReopened: Boolean,
): Boolean {
    if (alreadyReopened || sshClosed || !sftpClosed || bytesWritten > 0L) return false
    if (failure is java.io.FileNotFoundException || failure is IllegalArgumentException) return false
    return failure is com.jcraft.jsch.JSchException ||
        failure is com.jcraft.jsch.SftpException ||
        failure is java.io.IOException
}

internal fun formatUploadBatchProgress(
    fileName: String,
    completedIndex: Int,
    totalCount: Int,
    uploadedBytes: Long? = null,
    totalBytes: Long? = null,
    bytesPerSecond: Long? = null,
): String {
    val verb = trNow("Uploading $fileName", "Đang tải $fileName")
    val hasTotal = totalBytes != null && totalBytes > 0L
    val hasRate = bytesPerSecond != null && bytesPerSecond > 0L
    if (uploadedBytes == null) {
        return if (totalCount > 1) "$verb ($completedIndex/$totalCount)…" else "$verb…"
    }
    if (!hasTotal && !hasRate) {
        val prefix = if (totalCount > 1) "$verb ($completedIndex/$totalCount)" else verb
        return "$prefix · ${uploadedBytes / 1024} KiB"
    }
    val parts = mutableListOf<String>()
    if (totalCount > 1) parts += "$completedIndex/$totalCount"
    if (hasTotal) {
        val pct = ((uploadedBytes.coerceIn(0L, totalBytes!!) * 100L) / totalBytes).toInt()
        parts += "$pct%"
    } else {
        parts += formatUploadBytes(uploadedBytes)
    }
    if (hasRate) parts += formatTransferRate(bytesPerSecond!!)
    return "$verb (${parts.joinToString(" · ")})"
}

internal fun formatBatchUploadSummary(
    uploaded: Int,
    total: Int,
    failedNames: List<String>,
    interrupted: Boolean,
): String {
    if (interrupted) {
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
    initialUploaded: Int = 0,
): String {
    var completedSoFar = 0
    var uploaded = initialUploaded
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
    val total = if (interrupted) {
        maxOf(lastTotal, uploaded + failedNames.size + droppedRemaining + remainingQueuedCount())
    } else {
        maxOf(lastTotal, uploaded + failedNames.size)
    }
    return formatBatchUploadSummary(uploaded, total, failedNames, interrupted)
}

internal data class ThreadUploadFilterResult<T>(
    val removed: List<T>,
    val distinctBatchDelta: Int,
    val clearedInFlight: Boolean,
)

/**
 * Removes all items belonging to [thread] from both [queue] and [prepared] while reporting
 * whether [inFlight] matched and how many distinct batch entries were dropped (without
 * double-counting [inFlight] when it is also still referenced in [prepared]).
 */
internal fun <T> removeThreadItems(
    queue: ArrayDeque<T>,
    prepared: MutableList<T>,
    inFlight: T?,
    threadOf: (T) -> String,
    thread: String,
): ThreadUploadFilterResult<T> {
    val droppedQueue = mutableListOf<T>()
    val keptQueue = mutableListOf<T>()
    for (item in queue) {
        if (threadOf(item) == thread) droppedQueue += item else keptQueue += item
    }
    queue.clear()
    queue.addAll(keptQueue)

    val droppedPrepared = mutableListOf<T>()
    val keptPrepared = mutableListOf<T>()
    for (item in prepared) {
        if (threadOf(item) == thread) droppedPrepared += item else keptPrepared += item
    }
    prepared.clear()
    prepared.addAll(keptPrepared)

    val clearedInFlight = inFlight != null && threadOf(inFlight) == thread
    val inFlightInPrepared = clearedInFlight && droppedPrepared.any { it === inFlight }
    val allRemoved = buildList<T>(droppedQueue.size + droppedPrepared.size + 1) {
        addAll(droppedQueue)
        addAll(droppedPrepared)
        if (clearedInFlight && !inFlightInPrepared) {
            inFlight?.let(::add)
        }
    }
    val delta = droppedQueue.size + droppedPrepared.size + if (clearedInFlight && !inFlightInPrepared) 1 else 0
    return ThreadUploadFilterResult(
        removed = allRemoved,
        distinctBatchDelta = delta,
        clearedInFlight = clearedInFlight,
    )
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
        val clearEpoch: Long = 0L,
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
    var uploadProgressFraction by mutableStateOf<Float?>(null); private set
    @Volatile var generation = 0; private set
    private var browseContext = ""
    private var uploadJob: Job? = null
    private var browseJob: Job? = null
    @Volatile private var activeUploadId = 0L
    @Volatile private var activeUploadStream: InputStream? = null
    private val uploadQueueLock = Any()
    private val uploadQueue = ArrayDeque<QueuedPhoneUpload>()
    private val preparedWaveItems = mutableListOf<QueuedPhoneUpload>()
    private val threadClearEpochs = mutableMapOf<String, Long>()
    private var inFlightUpload: QueuedPhoneUpload? = null
    private var uploadBatchTotal = 0

    internal fun threadClearEpoch(thread: String): Long =
        synchronized(uploadQueueLock) { threadClearEpochs[thread] ?: 0L }

    private fun isThreadUploadCurrentLocked(thread: String, capturedEpoch: Long): Boolean =
        (threadClearEpochs[thread] ?: 0L) == capturedEpoch

    private fun isThreadUploadCurrent(thread: String, capturedEpoch: Long): Boolean =
        synchronized(uploadQueueLock) { isThreadUploadCurrentLocked(thread, capturedEpoch) }

    internal fun appendUploadedDraft(thread: String, file: Attachment, capturedEpoch: Long): Boolean {
        if (!isThreadUploadCurrent(thread, capturedEpoch)) return false
        append(thread, file, clearError = false, countQueued = false)
        return true
    }

    private data class PreparedWaveItem(
        val item: QueuedPhoneUpload,
        val prepared: PreparedUploadMedia,
        val displayIdx: Int,
        var cleaned: Boolean = false,
    ) {
        fun cleanupOnce() {
            if (!cleaned) {
                cleaned = true
                prepared.cleanup()
            }
        }
    }

    private class ReopenUploadChannelSignal : CancellationException("Reopen SFTP upload channel")

    private fun computePendingUploadCountsLocked(): Map<String, Int> {
        val counts = mutableMapOf<String, Int>()
        val inFlight = inFlightUpload
        inFlight?.let { counts[it.thread] = (counts[it.thread] ?: 0) + 1 }
        for (item in preparedWaveItems) {
            if (item !== inFlight) {
                counts[item.thread] = (counts[item.thread] ?: 0) + 1
            }
        }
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

    private fun abortUploadWorkerAndQueue() {
        activeUploadId++
        uploadJob?.cancel()
        uploadJob = null
        val streamToClose = activeUploadStream
        activeUploadStream = null
        if (streamToClose != null) {
            // Close off Main thread so blocked provider reads abort without risking ANR or closing the SSH session.
            scope.launch(Dispatchers.IO) { runCatching { streamToClose.close() } }
        }
        val dropped = synchronized(uploadQueueLock) {
            val all = mutableListOf<QueuedPhoneUpload>()
            inFlightUpload?.let { all += it }
            all += preparedWaveItems
            all += drainUploadQueueLocked()
            inFlightUpload = null
            preparedWaveItems.clear()
            uploadBatchTotal = 0
            all
        }
        dropped.forEach { it.keepAlive?.hashCode() }
        pendingUploadCounts = emptyMap()
        uploading = false
        progress = ""
        uploadProgressFraction = null
    }

    /** Cancels in-flight and queued uploads without closing the underlying SSH session. */
    fun cancelUploads() {
        abortUploadWorkerAndQueue()
        error = ""
    }

    fun cancelActiveOperations() {
        generation++
        abortUploadWorkerAndQueue()
        browseJob?.cancel()
        browseJob = null
        browsing = false
    }

    fun clear() {
        cancelActiveOperations()
        synchronized(uploadQueueLock) { threadClearEpochs.clear() }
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
    fun restoreDrafts(thread: String, items: List<Attachment>) {
        if (thread.isBlank() || items.isEmpty()) return
        items.forEach { append(thread, it, clearError = true, countQueued = true) }
    }
    fun clearThread(thread: String) {
        drafts = drafts - thread
        lastDirectories = lastDirectories - thread
        val result = synchronized(uploadQueueLock) {
            threadClearEpochs[thread] = (threadClearEpochs[thread] ?: 0L) + 1L
            val filtered = removeThreadItems(
                queue = uploadQueue,
                prepared = preparedWaveItems,
                inFlight = inFlightUpload,
                threadOf = { it.thread },
                thread = thread,
            )
            if (filtered.clearedInFlight) {
                inFlightUpload = null
            }
            if (filtered.distinctBatchDelta > 0) {
                uploadBatchTotal = (uploadBatchTotal - filtered.distinctBatchDelta).coerceAtLeast(0)
            }
            filtered
        }
        result.removed.forEach { it.keepAlive?.hashCode() }
        if (result.removed.isNotEmpty()) syncPendingUploadCounts()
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
            val inFlight = inFlightUpload
            inFlight?.takeIf { it.thread == thread }?.let {
                activeUris += it.uri
                threadQueued++
            }
            for (item in preparedWaveItems) {
                if (item !== inFlight && item.thread == thread) {
                    activeUris += item.uri
                    threadQueued++
                }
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
            val clearEpoch = threadClearEpochs[thread] ?: 0L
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
                        clearEpoch = clearEpoch,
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
        uploadProgressFraction = null
        val uploadId = ++activeUploadId
        uploadJob = scope.launch {
            var batchError = ""
            try {
                batchError = withContext(Dispatchers.IO) {
                    fun isValid() = generation == revision && activeUploadId == uploadId && transport() === current && !current.isClosed
                    fun isCancelledByUser() = generation != revision || activeUploadId != uploadId
                    val failedNames = mutableListOf<String>()
                    var uploaded = 0
                    var completedOffset = 0
                    var lastTotal = 0
                    var interrupted = false
                    var droppedRemaining = 0

                    fun finishItem(item: QueuedPhoneUpload) {
                        // Keep platform TransferableContent / InputContentInfo referenced until upload completes.
                        item.keepAlive?.hashCode()
                        synchronized(uploadQueueLock) {
                            if (inFlightUpload === item) inFlightUpload = null
                            preparedWaveItems.remove(item)
                        }
                        if (isValid()) syncPendingUploadCounts(fromBackground = true)
                    }

                    while (true) {
                        if (isCancelledByUser()) {
                            throw CancellationException("Upload cancelled")
                        }
                        if (!isValid()) {
                            interrupted = true
                            val drained = synchronized(uploadQueueLock) { drainUploadQueueLocked() }
                            drained.forEach(::finishItem)
                            droppedRemaining = drained.size
                            break
                        }

                        // Phase 1: Prepare up to MAX_PREPARED_WAVE_ITEMS outside fileLock so compression
                        // never starves remote browsing/previews or leaves an idle SFTP channel open.
                        val wave = mutableListOf<PreparedWaveItem>()
                        try {
                            while (wave.size < MAX_PREPARED_WAVE_ITEMS) {
                                if (isCancelledByUser()) throw CancellationException("Upload cancelled")
                                if (!isValid()) {
                                    interrupted = true
                                    break
                                }
                                val popped = synchronized(uploadQueueLock) {
                                    val next = if (uploadQueue.isEmpty()) null else uploadQueue.removeFirst()
                                    inFlightUpload = next
                                    next?.let { it to uploadBatchTotal }
                                } ?: break
                                val (item, totalCount) = popped
                                lastTotal = maxOf(lastTotal, totalCount)
                                val displayIdx = ++completedOffset
                                var fallbackLabel = attachmentName(item.uri.lastPathSegment ?: item.defaultName)
                                var isVideoItem = false
                                try {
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
                                    fallbackLabel = name
                                    isVideoItem = !item.sendOriginal && (declaredMime?.startsWith("video/") == true || attachmentKind(name) == "video")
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
                                                scope.launch {
                                                    if (isValid() && uploading) {
                                                        uploadProgressFraction = null
                                                        progress = label
                                                    }
                                                }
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
                                    val stillCurrent = synchronized(uploadQueueLock) {
                                        if (inFlightUpload === item) inFlightUpload = null
                                        if (isThreadUploadCurrentLocked(item.thread, item.clearEpoch)) {
                                            preparedWaveItems += item
                                            true
                                        } else {
                                            false
                                        }
                                    }
                                    if (!stillCurrent) {
                                        prepared.cleanup()
                                        finishItem(item)
                                        continue
                                    }
                                    wave += PreparedWaveItem(item = item, prepared = prepared, displayIdx = displayIdx)
                                    // Avoid piling up multiple transcoded video temp files before transferring.
                                    if (isVideoItem) break
                                } catch (cancelled: CancellationException) {
                                    finishItem(item)
                                    throw cancelled
                                } catch (_: Exception) {
                                    if (isCancelledByUser()) {
                                        finishItem(item)
                                        throw CancellationException("Upload cancelled")
                                    }
                                    if (!isValid()) {
                                        interrupted = true
                                        droppedRemaining += 1
                                        finishItem(item)
                                        break
                                    }
                                    if (isThreadUploadCurrent(item.thread, item.clearEpoch)) {
                                        failedNames += fallbackLabel.ifBlank { "file $displayIdx" }
                                    }
                                    finishItem(item)
                                }
                            }

                            if (interrupted) {
                                val drained = synchronized(uploadQueueLock) { drainUploadQueueLocked() }
                                drained.forEach(::finishItem)
                                droppedRemaining += wave.size + drained.size
                                break
                            }
                            if (wave.isEmpty()) {
                                val hasQueued = synchronized(uploadQueueLock) { uploadQueue.isNotEmpty() }
                                if (!hasQueued) break else continue
                            }

                            // Phase 2: Stream the already-prepared wave sequentially over one ChannelSftp.
                            var waveIdx = 0
                            var reopenedForCurrentItem = false
                            while (waveIdx < wave.size && isValid()) {
                                var reopenRequested = false
                                try {
                                    current.withAttachmentUploadChannel(host.state) { sftp, root, winHost ->
                                        var activeRoot = root
                                        var activeWinHost = winHost
                                        while (waveIdx < wave.size) {
                                            if (isCancelledByUser()) throw CancellationException("Upload cancelled")
                                            if (!isValid()) {
                                                interrupted = true
                                                return@withAttachmentUploadChannel
                                            }
                                            val entry = wave[waveIdx]
                                            val entryCurrent = synchronized(uploadQueueLock) {
                                                if (isThreadUploadCurrentLocked(entry.item.thread, entry.item.clearEpoch)) {
                                                    preparedWaveItems.remove(entry.item)
                                                    inFlightUpload = entry.item
                                                    true
                                                } else {
                                                    preparedWaveItems.remove(entry.item)
                                                    false
                                                }
                                            }
                                            if (!entryCurrent) {
                                                entry.cleanupOnce()
                                                finishItem(entry.item)
                                                reopenedForCurrentItem = false
                                                waveIdx++
                                                continue
                                            }
                                            val totalBytes = entry.prepared.sizeBytes
                                            val initialTotal = synchronized(uploadQueueLock) { uploadBatchTotal }
                                            scope.launch {
                                                if (isValid() && uploading && isThreadUploadCurrent(entry.item.thread, entry.item.clearEpoch)) {
                                                    uploadProgressFraction = uploadProgressFraction(0L, totalBytes)
                                                    progress = formatUploadBatchProgress(entry.prepared.name, entry.displayIdx, initialTotal)
                                                }
                                            }
                                            var refreshedRoot = false
                                            var uploadedResult: Attachment? = null
                                            var stagedPreviewFile: java.io.File? = null
                                            val previewCacheDir = entry.item.appContext?.let {
                                                java.io.File(it.cacheDir, "attachment-preview")
                                            }
                                            try {
                                                while (uploadedResult == null) {
                                                    stagedPreviewFile?.delete()
                                                    stagedPreviewFile = if (previewCacheDir != null && attachmentKind(entry.prepared.name) == "image") {
                                                        runCatching {
                                                            val stageDir = java.io.File(previewCacheDir, ".staging").apply { mkdirs() }
                                                            java.io.File.createTempFile("up-", ".tmp", stageDir)
                                                        }.getOrNull()
                                                    } else {
                                                        null
                                                    }
                                                    var bytesWritten = 0L
                                                    try {
                                                        val startMs = System.currentTimeMillis()
                                                        var lastUpdate = startMs
                                                        val speedTracker = UploadSpeedTracker(startMs)
                                                        val localStageOut = stagedPreviewFile?.let { f -> runCatching { f.outputStream() }.getOrNull() }
                                                        uploadedResult = try {
                                                            entry.prepared.openStream().use { rawInput ->
                                                                val input = if (localStageOut != null) {
                                                                    object : java.io.FilterInputStream(rawInput) {
                                                                        override fun read(): Int {
                                                                            val b = super.read()
                                                                            if (b >= 0) runCatching { localStageOut.write(b) }
                                                                            return b
                                                                        }
                                                                        override fun read(b: ByteArray, off: Int, len: Int): Int {
                                                                            val n = super.read(b, off, len)
                                                                            if (n > 0) runCatching { localStageOut.write(b, off, n) }
                                                                            return n
                                                                        }
                                                                    }
                                                                } else {
                                                                    rawInput
                                                                }
                                                                activeUploadStream = input
                                                                try {
                                                                    uploadAttachmentOnChannel(
                                                                        sftp = sftp,
                                                                        root = activeRoot,
                                                                        name = entry.prepared.name,
                                                                        input = input,
                                                                        progress = { bytes ->
                                                                            if (isCancelledByUser()) {
                                                                                throw CancellationException("Upload cancelled")
                                                                            }
                                                                            bytesWritten = bytes
                                                                            val now = System.currentTimeMillis()
                                                                            val bps = speedTracker.record(bytes, now)
                                                                            if (now - lastUpdate >= 150) {
                                                                                lastUpdate = now
                                                                                val fraction = uploadProgressFraction(bytes, totalBytes)
                                                                                val liveTotal = maxOf(
                                                                                    synchronized(uploadQueueLock) { uploadBatchTotal },
                                                                                    entry.displayIdx,
                                                                                )
                                                                                scope.launch {
                                                                                    if (isValid() && uploading && isThreadUploadCurrent(entry.item.thread, entry.item.clearEpoch)) {
                                                                                        uploadProgressFraction = fraction
                                                                                        progress = formatUploadBatchProgress(
                                                                                            entry.prepared.name,
                                                                                            entry.displayIdx,
                                                                                            liveTotal,
                                                                                            uploadedBytes = bytes,
                                                                                            totalBytes = totalBytes,
                                                                                            bytesPerSecond = bps,
                                                                                        )
                                                                                    }
                                                                                }
                                                                            }
                                                                        },
                                                                        windowsHost = activeWinHost,
                                                                        signalStaleRoot = !refreshedRoot,
                                                                    )
                                                                } finally {
                                                                    if (activeUploadStream === input) activeUploadStream = null
                                                                }
                                                            }
                                                        } finally {
                                                            runCatching { localStageOut?.close() }
                                                        }
                                                    } catch (stale: StaleAttachmentsRootException) {
                                                        if (refreshedRoot || isCancelledByUser() || bytesWritten > 0L) throw stale.sftpCause
                                                        val (freshRoot, freshWinHost) = current.refreshAttachmentsRoot(sftp, host.state)
                                                        activeRoot = freshRoot
                                                        activeWinHost = freshWinHost
                                                        refreshedRoot = true
                                                    } catch (failure: Exception) {
                                                        if (isCancelledByUser()) {
                                                            throw CancellationException("Upload cancelled")
                                                        }
                                                        if (shouldRetryBatchUploadOnChannelDrop(
                                                                failure = failure,
                                                                sshClosed = current.isClosed,
                                                                sftpClosed = sftp.isClosed,
                                                                bytesWritten = bytesWritten,
                                                                alreadyReopened = reopenedForCurrentItem,
                                                            )
                                                        ) {
                                                            reopenedForCurrentItem = true
                                                            reopenRequested = true
                                                            throw ReopenUploadChannelSignal()
                                                        }
                                                        if (!isValid() || failure !is java.io.FileNotFoundException &&
                                                            (failure is com.jcraft.jsch.JSchException || current.isClosed || sftp.isClosed)
                                                        ) {
                                                            interrupted = true
                                                            return@withAttachmentUploadChannel
                                                        }
                                                        if (isThreadUploadCurrent(entry.item.thread, entry.item.clearEpoch)) {
                                                            failedNames += entry.prepared.name.ifBlank { "file ${entry.displayIdx}" }
                                                        }
                                                        break
                                                    }
                                                }
                                                val file = uploadedResult
                                                if (file != null) {
                                                    if (!isValid()) {
                                                        interrupted = true
                                                        return@withAttachmentUploadChannel
                                                    }
                                                    if (previewCacheDir != null && stagedPreviewFile != null && file.kind == "image") {
                                                        runCatching {
                                                            seedUploadedAttachmentCache(previewCacheDir, host.toString(), file, stagedPreviewFile)
                                                        }
                                                    }
                                                    if (isThreadUploadCurrent(entry.item.thread, entry.item.clearEpoch)) {
                                                        uploaded++
                                                        scope.launch {
                                                            if (isValid()) {
                                                                appendUploadedDraft(entry.item.thread, file, entry.item.clearEpoch)
                                                            }
                                                        }
                                                    }
                                                }
                                            } finally {
                                                stagedPreviewFile?.delete()
                                            }
                                            entry.cleanupOnce()
                                            finishItem(entry.item)
                                            reopenedForCurrentItem = false
                                            waveIdx++
                                        }
                                    }
                                } catch (_: ReopenUploadChannelSignal) {
                                    if (reopenRequested && isValid()) continue
                                    interrupted = true
                                    break
                                } catch (cancelled: CancellationException) {
                                    throw cancelled
                                } catch (_: Exception) {
                                    if (isCancelledByUser()) throw CancellationException("Upload cancelled")
                                    interrupted = true
                                    break
                                }
                                if (interrupted) break
                            }
                            if (interrupted || !isValid()) {
                                interrupted = true
                                val remainingWave = wave.subList(waveIdx, wave.size)
                                remainingWave.forEach {
                                    it.cleanupOnce()
                                    finishItem(it.item)
                                }
                                val drained = synchronized(uploadQueueLock) { drainUploadQueueLocked() }
                                drained.forEach(::finishItem)
                                droppedRemaining += remainingWave.size + drained.size
                                break
                            }
                        } finally {
                            wave.forEach { it.cleanupOnce() }
                            synchronized(uploadQueueLock) {
                                for (entry in wave) {
                                    if (inFlightUpload === entry.item) inFlightUpload = null
                                    preparedWaveItems.remove(entry.item)
                                }
                            }
                        }
                    }

                    val total = if (interrupted) {
                        maxOf(
                            lastTotal,
                            uploaded + failedNames.size + droppedRemaining + synchronized(uploadQueueLock) { uploadQueue.size },
                        )
                    } else {
                        maxOf(lastTotal, uploaded + failedNames.size)
                    }
                    formatBatchUploadSummary(uploaded, total, failedNames, interrupted)
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                if (generation == revision && activeUploadId == uploadId) {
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
                            preparedWaveItems.clear()
                            uploadBatchTotal = 0
                            drainUploadQueueLocked()
                        }
                        dropped.forEach { it.keepAlive?.hashCode() }
                        syncPendingUploadCounts()
                        error = batchError
                        uploading = false
                        progress = ""
                        uploadProgressFraction = null
                    }
                }
            }
        }
    }
}
