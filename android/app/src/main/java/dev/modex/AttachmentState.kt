package dev.modex

import android.content.ContentResolver
import android.net.Uri
import android.provider.OpenableColumns
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

internal fun <T> runAttachmentUploadBatch(
    items: List<T>,
    isStillValid: () -> Boolean,
    isTransportError: (Exception) -> Boolean,
    itemLabel: (T) -> String,
    uploadOne: (Int, T) -> Attachment,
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
            "Uploaded $uploaded of ${items.size} files before the connection dropped. Reconnect and select the remaining files again."
        } else {
            "Connection dropped during upload. Reconnect and select the files again."
        }
    }
    if (failedNames.isNotEmpty()) {
        val sample = failedNames.take(2).joinToString(", ") + if (failedNames.size > 2) ", …" else ""
        return if (uploaded > 0) {
            "Uploaded $uploaded of ${items.size} files. Skipped ${failedNames.size} ($sample): check file access and the 20 MiB limit."
        } else {
            "Could not upload $sample. Check file access, SFTP, and the 20 MiB file limit."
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
    var generation = 0; private set
    private var browseContext = ""

    fun clear() { generation++; lastDirectories = emptyMap(); drafts = emptyMap(); directory = null; error = ""; attemptedPath = ""; progress = ""; working = false; browseContext = "" }
    fun remove(thread: String, path: String) { drafts = drafts + (thread to drafts[thread].orEmpty().filter { it.path != path }) }
    fun sent(thread: String, paths: Set<String>) { drafts = drafts + (thread to drafts[thread].orEmpty().filter { it.path !in paths }) }
    fun clearThread(thread: String) { drafts = drafts - thread; lastDirectories = lastDirectories - thread }
    fun addRemote(thread: String, file: RemoteFile) {
        if (working || thread.isBlank() || file.directory) return
        if (file.size > MAX_ATTACHMENT_BYTES) { error = "Select files up to 20 MiB."; return }
        append(thread, Attachment(file.path, file.name, attachmentKind(file.name), file.size))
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
        scope.launch {
            try {
                val result = withContext(Dispatchers.IO) { current.listRemoteDirectory(path) }
                if (generation == revision && browseContext == context && transport() === current) {
                    directory = result
                    if (thread.isNotBlank()) { lastDirectories = lastDirectories + (thread to result.path); changed() }
                }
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
        scope.launch {
            try {
                withContext(Dispatchers.IO) { current.createRemoteDirectory(parent, name) }
                if (generation == revision) {
                    working = false
                    if (transport() === current) browse(parent.trimEnd('/') + "/" + name)
                }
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
    ) {
        val uniqueUris = uris.distinct()
        if (revision != generation || working || thread.isBlank() || uniqueUris.isEmpty()) return
        if (drafts[thread].orEmpty().size + uniqueUris.size > MAX_ATTACHMENTS) { error = "Attach up to 8 files per message."; return }
        val current = transport() ?: return
        val host = connection() ?: return
        working = true; error = ""; progress = "Preparing upload…"
        scope.launch {
            val uploaded = java.util.Collections.synchronizedList(mutableListOf<Attachment>())
            var batchError = ""
            try {
                batchError = withContext(Dispatchers.IO) {
                    current.withAttachmentUploadChannel(host.state) { sftp, root ->
                        val resolvedNames = mutableMapOf<Uri, String>()
                        runAttachmentUploadBatch(
                            items = uniqueUris,
                            isStillValid = { generation == revision && transport() === current && !current.isClosed },
                            isTransportError = { failure ->
                                failure !is java.io.FileNotFoundException &&
                                    (failure is com.jcraft.jsch.JSchException || failure is com.jcraft.jsch.SftpException || current.isClosed)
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
                                val name = resolveUploadFileName(queriedName, defaultName, resolver.getType(uri), fallbackMimeType)
                                resolvedNames[uri] = name
                                require(declaredSize == null || declaredSize!! <= MAX_ATTACHMENT_BYTES) { "File exceeds 20 MiB." }
                                var lastUpdate = 0L
                                val prefix = if (uniqueUris.size > 1) "Uploading $name (${index + 1}/${uniqueUris.size})" else "Uploading $name"
                                scope.launch { if (generation == revision && working) progress = "$prefix…" }
                                resolver.openInputStream(uri)?.use { input ->
                                    uploadAttachmentOnChannel(sftp, root, name, input) { bytes ->
                                        val now = System.currentTimeMillis()
                                        if (now - lastUpdate >= 150) {
                                            lastUpdate = now
                                            scope.launch { if (generation == revision && working) progress = "$prefix · ${bytes / 1024} KiB" }
                                        }
                                    }
                                } ?: error("Document unavailable")
                            },
                            onUploaded = { file ->
                                uploaded += file
                                scope.launch { if (generation == revision && transport() === current) append(thread, file, clearError = false) }
                            },
                        )
                    }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                if (generation == revision) {
                    batchError = if (uploaded.isNotEmpty()) {
                        "Uploaded ${uploaded.size} of ${uniqueUris.size} files before the connection dropped. Reconnect and select the remaining files again."
                    } else {
                        "Upload stopped. Check SFTP access and the 20 MiB file limit. Select the file again to retry."
                    }
                }
            } finally {
                // Keep platform TransferableContent / InputContentInfo referenced until upload completes.
                keepAlive?.hashCode()
                if (generation == revision) {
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
