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

/** Draft metadata stays in the app ViewModel, scoped to its host and originating thread. */
internal class AttachmentState(private val scope: CoroutineScope, private val transport: () -> SshTransport?, private val connection: () -> Connection?, private val changed: () -> Unit = {}) {
    private var lastDirectories = emptyMap<String,String>()
    fun directoryFor(thread: String): String = lastDirectories[thread] ?: "."
    fun directoriesJson() = org.json.JSONObject(lastDirectories)
    fun restoreDirectories(data: org.json.JSONObject?) { lastDirectories = data?.keys()?.asSequence()?.associateWith { data.getString(it) }.orEmpty() }
    var drafts by mutableStateOf(mapOf<String,List<Attachment>>()); private set
    var directory by mutableStateOf<RemoteDirectory?>(null); private set
    var working by mutableStateOf(false); private set
    var error by mutableStateOf(""); private set
    var attemptedPath by mutableStateOf(""); private set
    var progress by mutableStateOf(""); private set
    @Volatile var generation = 0; private set
    private var browseContext = ""
    private var uploadJob: Job? = null
    private var browseJob: Job? = null
    private var activeUploadId = 0L

    fun cancelActiveOperations() {
        generation++
        activeUploadId++
        uploadJob?.cancel()
        uploadJob = null
        browseJob?.cancel()
        browseJob = null
        working = false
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
    fun clearThread(thread: String) { drafts = drafts - thread; lastDirectories = lastDirectories - thread }
    fun addRemote(thread: String, file: RemoteFile) {
        if (working || thread.isBlank() || file.directory) return
        val kind = attachmentKind(file.name)
        val limit = maxAttachmentBytesFor(kind)
        if (file.size > limit) {
            error = if (kind == "image") trNow("Select images up to 20 MiB.", "Chọn ảnh tối đa 20 MiB.")
            else trNow("Select files up to 100 MiB.", "Chọn tệp tối đa 100 MiB.")
            return
        }
        append(thread, Attachment(file.path, file.name, kind, file.size))
    }
    private fun append(thread: String, file: Attachment, clearError: Boolean = true) {
        val existing = drafts[thread].orEmpty()
        if (existing.any { it.path == file.path }) return
        if (existing.size >= MAX_ATTACHMENTS) { error = "Attach up to 8 files per message."; return }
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
        if (working) return
        val current = transport() ?: return
        val revision = generation
        working = true; error = ""; progress = "Loading files…"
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
            } finally { if (generation == revision) { working = false; progress = "" } }
        }
    }
    fun createDirectory(name: String) {
        if (working || !validDirectoryName(name)) return
        val current = transport() ?: return
        val parent = directory?.path ?: return
        val revision = generation
        working = true; error = ""
        browseJob?.cancel()
        browseJob = scope.launch {
            try {
                withContext(Dispatchers.IO) { current.createRemoteDirectory(parent, name) }
                if (generation == revision) {
                    working = false
                    if (transport() === current) browse(parent.trimEnd('/') + "/" + name)
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                if (generation == revision) { working = false; error = "Could not create folder. Check its name and write permission; refresh before retrying." }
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
        val uniqueUris = uris.distinct()
        if (revision != generation || working || thread.isBlank() || uniqueUris.isEmpty()) return
        if (drafts[thread].orEmpty().size + uniqueUris.size > MAX_ATTACHMENTS) { error = trNow("Attach up to 8 files per message.", "Đính kèm tối đa 8 tệp mỗi tin nhắn."); return }
        val current = transport() ?: return
        val host = connection() ?: return
        working = true; error = ""; progress = trNow("Preparing upload…", "Đang chuẩn bị tải lên…")
        val uploadId = ++activeUploadId
        uploadJob?.cancel()
        uploadJob = scope.launch {
            val uploaded = java.util.Collections.synchronizedList(mutableListOf<Attachment>())
            var batchError = ""
            try {
                batchError = withContext(Dispatchers.IO) {
                    val resolvedNames = mutableMapOf<Uri, String>()
                    runAttachmentUploadBatch(
                        items = uniqueUris,
                        isStillValid = { generation == revision && activeUploadId == uploadId && transport() === current && !current.isClosed },
                        isTransportError = { failure ->
                            failure !is java.io.FileNotFoundException &&
                                (failure is com.jcraft.jsch.JSchException || current.isClosed)
                        },
                        itemLabel = { uri -> resolvedNames[uri] ?: attachmentName(uri.lastPathSegment ?: defaultName) },
                        uploadOne = { index, uri ->
                            var queriedName: String? = null
                            var declaredSize: Long? = null
                            runCatching {
                                resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { cursor ->
                                    if (cursor.moveToFirst()) {
                                        val n = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                                        if (n >= 0 && !cursor.isNull(n)) queriedName = cursor.getString(n)
                                        val size = cursor.getColumnIndex(OpenableColumns.SIZE)
                                        if (size >= 0 && !cursor.isNull(size)) declaredSize = cursor.getLong(size)
                                    }
                                }
                            }
                            val declaredMime = resolver.getType(uri)
                            val name = resolveUploadFileName(queriedName, defaultName, declaredMime, fallbackMimeType)
                            resolvedNames[uri] = name
                            var lastCompressUpdate = 0L
                            val prepared = if (appContext != null) {
                                prepareUploadMedia(
                                    appContext = appContext,
                                    resolver = resolver,
                                    uri = uri,
                                    name = name,
                                    declaredMime = declaredMime,
                                    declaredSize = declaredSize,
                                    sendOriginal = sendOriginal,
                                ) { label ->
                                    val now = System.currentTimeMillis()
                                    if (now - lastCompressUpdate >= 120) {
                                        lastCompressUpdate = now
                                        scope.launch { if (generation == revision && working) progress = label }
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
                                    openStream = { resolver.openInputStream(uri) ?: error(trNow("Document unavailable.", "Không thể mở tài liệu.")) },
                                    sizeBytes = declaredSize,
                                )
                            }
                            resolvedNames[uri] = prepared.name
                            try {
                                if (generation != revision || transport() !== current || current.isClosed) {
                                    throw java.io.IOException("Upload cancelled")
                                }
                                var lastUpdate = 0L
                                val prefix = if (uniqueUris.size > 1) {
                                    trNow("Uploading ${prepared.name} (${index + 1}/${uniqueUris.size})", "Đang tải ${prepared.name} (${index + 1}/${uniqueUris.size})")
                                } else {
                                    trNow("Uploading ${prepared.name}", "Đang tải ${prepared.name}")
                                }
                                scope.launch { if (generation == revision && working) progress = "$prefix…" }
                                prepared.openStream().use { input ->
                                    current.uploadAttachment(host.state, prepared.name, input) { bytes ->
                                        val now = System.currentTimeMillis()
                                        if (now - lastUpdate >= 150) {
                                            lastUpdate = now
                                            scope.launch { if (generation == revision && working) progress = "$prefix · ${bytes / 1024} KiB" }
                                        }
                                    }
                                }
                            } finally {
                                prepared.cleanup()
                            }
                        },
                        onUploaded = { file ->
                            uploaded += file
                            scope.launch { if (generation == revision && transport() === current) append(thread, file, clearError = false) }
                        },
                    )
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                if (generation == revision) {
                    batchError = if (uploaded.isNotEmpty()) {
                        trNow(
                            "Uploaded ${uploaded.size} of ${uniqueUris.size} files before the connection dropped. Reconnect and select the remaining files again.",
                            "Đã tải lên ${uploaded.size}/${uniqueUris.size} tệp trước khi mất kết nối. Hãy kết nối lại rồi chọn các tệp còn lại.",
                        )
                    } else {
                        trNow(
                            "Upload stopped. Check SFTP access and size limits (20 MiB images / 100 MiB files).",
                            "Tải lên đã dừng. Kiểm tra SFTP và giới hạn dung lượng (20 MiB ảnh / 100 MiB tệp).",
                        )
                    }
                }
            } finally {
                // Keep platform TransferableContent / InputContentInfo referenced until upload completes.
                keepAlive?.hashCode()
                if (generation == revision && activeUploadId == uploadId) {
                    val snapshot = synchronized(uploaded) { uploaded.toList() }
                    snapshot.forEach { append(thread, it, clearError = false) }
                    error = batchError
                    working = false
                    progress = ""
                }
            }
        }
    }
}
