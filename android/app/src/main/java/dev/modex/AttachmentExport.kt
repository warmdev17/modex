package dev.modex

import android.content.ContentUris
import android.content.ContentValues
import android.content.Context
import android.net.Uri
import androidx.core.content.edit
import androidx.core.net.toUri
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import androidx.annotation.RequiresApi
import java.io.File
import java.io.InputStream
import java.io.OutputStream
import java.net.URLConnection
import java.security.MessageDigest
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject

private const val ATTACHMENT_DOWNLOADS_PREFS = "modex_attachment_downloads"
private const val ATTACHMENT_DOWNLOADS_KEY = "records"
private const val MAX_SAVED_DOWNLOAD_RECORDS = 128

internal enum class AttachmentDownloadStatus {
    SAVED,
    ALREADY_SAVED,
}

internal data class AttachmentDownloadResult(
    val uri: Uri,
    val mime: String,
    val status: AttachmentDownloadStatus,
)

internal data class SavedDownloadRecord(
    val uriString: String,
    val displayName: String,
    val size: Long,
    val sha256: String,
    val mime: String,
)

internal const val APK_MIME_TYPE = "application/vnd.android.package-archive"

internal fun isApkAttachmentName(name: String): Boolean {
    val trimmed = name.trim()
    val dot = trimmed.lastIndexOf('.')
    return dot >= 0 && trimmed.substring(dot + 1).equals("apk", ignoreCase = true)
}

internal enum class AttachmentOpenStrategy {
    INSTALL_APK,
    OPEN_DIRECT,
    OPEN_CHOOSER,
}

internal fun resolveAttachmentOpenStrategy(fileName: String, chooser: Boolean): AttachmentOpenStrategy = when {
    isApkAttachmentName(fileName) -> AttachmentOpenStrategy.INSTALL_APK
    chooser -> AttachmentOpenStrategy.OPEN_CHOOSER
    else -> AttachmentOpenStrategy.OPEN_DIRECT
}

internal enum class ApkInstallLaunchAction {
    OPEN_PERMISSION_SETTINGS,
    LAUNCH_INSTALLER,
}

internal fun resolveApkInstallLaunchAction(
    sdkInt: Int,
    canRequestPackageInstalls: Boolean,
): ApkInstallLaunchAction =
    if (sdkInt >= Build.VERSION_CODES.O && !canRequestPackageInstalls) {
        ApkInstallLaunchAction.OPEN_PERMISSION_SETTINGS
    } else {
        ApkInstallLaunchAction.LAUNCH_INSTALLER
    }

internal fun attachmentMime(name: String): String {
    val ext = name.trim().substringAfterLast('.', "").lowercase(java.util.Locale.ROOT)
    return when {
        isApkAttachmentName(name) -> APK_MIME_TYPE
        ext == "md" || ext == "markdown" -> "text/markdown"
        else -> URLConnection.guessContentTypeFromName(name) ?: "application/octet-stream"
    }
}

/** Computes a lowercase SHA-256 hex digest from [stream] without buffering the entire file in memory. */
internal fun sha256Hex(stream: InputStream): String {
    val digest = MessageDigest.getInstance("SHA-256")
    val buffer = ByteArray(8192)
    while (true) {
        val read = stream.read(buffer)
        if (read <= 0) break
        digest.update(buffer, 0, read)
    }
    return digest.digest().joinToString("") { "%02x".format(it) }
}

/** Computes a lowercase SHA-256 hex digest for [file]. */
internal fun sha256Hex(file: File): String = file.inputStream().use(::sha256Hex)

internal fun parseSavedDownloadRecords(raw: String): List<SavedDownloadRecord> {
    if (raw.isBlank()) return emptyList()
    return runCatching {
        val array = JSONArray(raw)
        buildList(array.length()) {
            for (i in 0 until array.length()) {
                val obj = array.optJSONObject(i) ?: continue
                val uri = obj.optString("uri").trim()
                val name = obj.optString("name").trim()
                val size = obj.optLong("size", -1L)
                val sha = obj.optString("sha256").trim()
                val mime = obj.optString("mime").trim()
                if (uri.isNotEmpty() && name.isNotEmpty() && size >= 0L && sha.isNotEmpty()) {
                    add(SavedDownloadRecord(uri, name, size, sha, mime))
                }
            }
        }
    }.getOrDefault(emptyList())
}

internal fun encodeSavedDownloadRecords(entries: List<SavedDownloadRecord>): String {
    val array = JSONArray()
    entries.forEach { entry ->
        array.put(
            JSONObject()
                .put("uri", entry.uriString)
                .put("name", entry.displayName)
                .put("size", entry.size)
                .put("sha256", entry.sha256)
                .put("mime", entry.mime),
        )
    }
    return array.toString()
}

/**
 * Tracks Modex-exported `MediaStore.Downloads` entries keyed by display name, byte size, and SHA-256
 * so repeated saves reuse identical copies while pruning user-deleted rows cleanly.
 */
internal class SavedDownloadLedger(
    private val loadEntries: () -> List<SavedDownloadRecord>,
    private val saveEntries: (List<SavedDownloadRecord>) -> Unit,
    private val maxEntries: Int = MAX_SAVED_DOWNLOAD_RECORDS,
) {
    fun findMatching(
        displayName: String,
        size: Long,
        sha256: String,
        isLive: (SavedDownloadRecord) -> Boolean,
    ): SavedDownloadRecord? {
        val entries = loadEntries()
        if (entries.isEmpty()) return null
        val deadUris = HashSet<String>()
        var found: SavedDownloadRecord? = null
        for (entry in entries) {
            if (entry.displayName == displayName && entry.size == size && entry.sha256 == sha256) {
                if (isLive(entry)) {
                    found = entry
                    break
                } else {
                    deadUris.add(entry.uriString)
                }
            }
        }
        if (deadUris.isNotEmpty()) {
            saveEntries(entries.filterNot { it.uriString in deadUris })
        }
        return found
    }

    fun record(entry: SavedDownloadRecord) {
        val updated = buildList(maxEntries) {
            add(entry)
            for (existing in loadEntries()) {
                if (size >= maxEntries) break
                if (existing.uriString != entry.uriString) add(existing)
            }
        }
        saveEntries(updated)
    }
}

private fun contextDownloadLedger(context: Context): SavedDownloadLedger {
    val prefs = context.getSharedPreferences(ATTACHMENT_DOWNLOADS_PREFS, Context.MODE_PRIVATE)
    return SavedDownloadLedger(
        loadEntries = { parseSavedDownloadRecords(prefs.getString(ATTACHMENT_DOWNLOADS_KEY, "").orEmpty()) },
        saveEntries = { entries ->
            prefs.edit { putString(ATTACHMENT_DOWNLOADS_KEY, encodeSavedDownloadRecords(entries)) }
        },
    )
}

internal fun clearDownloadLedger(context: Context) {
    runCatching {
        context.getSharedPreferences(ATTACHMENT_DOWNLOADS_PREFS, Context.MODE_PRIVATE)
            .edit { clear() }
    }
}

internal suspend fun <T> exportAttachment(
    source: File,
    create: () -> T,
    open: (T) -> OutputStream,
    publish: (T) -> Unit,
    cleanup: (T) -> Unit,
    checkCancellation: () -> Unit = {},
): T = withContext(Dispatchers.IO) {
    require(source.length() <= MAX_PREVIEW_DOWNLOAD_BYTES) { "File exceeds 100 MiB." }
    val destination = create()
    try {
        checkCancellation()
        source.inputStream().use { input -> open(destination).use { output ->
            copyAttachment(input, output, limit = MAX_PREVIEW_DOWNLOAD_BYTES) { checkCancellation() }
        } }
        checkCancellation()
        publish(destination)
        destination
    } catch (failure: Throwable) {
        runCatching { cleanup(destination) }
        throw failure
    }
}

@RequiresApi(Build.VERSION_CODES.Q)
internal suspend fun saveAttachmentToDownloads(context: Context, source: File, name: String): Uri {
    val resolver = context.contentResolver
    val coroutine = currentCoroutineContext()
    return exportAttachment(source, {
        val values = ContentValues().apply {
            put(MediaStore.MediaColumns.DISPLAY_NAME, attachmentName(name))
            put(MediaStore.MediaColumns.MIME_TYPE, attachmentMime(name))
            put(MediaStore.MediaColumns.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS)
            put(MediaStore.MediaColumns.IS_PENDING, 1)
        }
        resolver.insert(MediaStore.Downloads.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY), values)
            ?: error("Downloads could not create the file.")
    }, { uri -> resolver.openOutputStream(uri, "w") ?: error("Downloads could not open the file.") }, { uri ->
        check(resolver.update(uri, ContentValues().apply { put(MediaStore.MediaColumns.IS_PENDING, 0) }, null, null) == 1) {
            "Downloads could not finish the file."
        }
    }, { uri -> resolver.delete(uri, null, null) }, { coroutine.ensureActive() })
}

@RequiresApi(Build.VERSION_CODES.Q)
private fun isDownloadUriLive(context: Context, uri: Uri, expectedSize: Long): Boolean = runCatching {
    val resolver = context.contentResolver
    resolver.query(
        uri,
        arrayOf(MediaStore.MediaColumns._ID, MediaStore.MediaColumns.SIZE, MediaStore.MediaColumns.IS_PENDING),
        null,
        null,
        null,
    )?.use { cursor ->
        if (!cursor.moveToFirst()) return@runCatching false
        val sizeCol = cursor.getColumnIndex(MediaStore.MediaColumns.SIZE)
        val pendingCol = cursor.getColumnIndex(MediaStore.MediaColumns.IS_PENDING)
        val rowSize = if (sizeCol >= 0 && !cursor.isNull(sizeCol)) cursor.getLong(sizeCol) else -1L
        val isPending = if (pendingCol >= 0 && !cursor.isNull(pendingCol)) cursor.getInt(pendingCol) else 0
        if (isPending != 0 || rowSize != expectedSize) return@runCatching false
    } ?: return@runCatching false
    resolver.openAssetFileDescriptor(uri, "r")?.use { true } == true
}.getOrDefault(false)

@RequiresApi(Build.VERSION_CODES.Q)
private suspend fun findExistingMediaStoreDownload(
    context: Context,
    displayName: String,
    expectedSize: Long,
    expectedSha256: String,
): Uri? {
    val resolver = context.contentResolver
    val collection = MediaStore.Downloads.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY)
    val selection = "${MediaStore.MediaColumns.DISPLAY_NAME} = ? AND ${MediaStore.MediaColumns.SIZE} = ? AND ${MediaStore.MediaColumns.IS_PENDING} = 0"
    val args = arrayOf(displayName, expectedSize.toString())
    val coroutine = currentCoroutineContext()
    return runCatching {
        resolver.query(collection, arrayOf(MediaStore.MediaColumns._ID), selection, args, null)?.use { cursor ->
            val idCol = cursor.getColumnIndexOrThrow(MediaStore.MediaColumns._ID)
            while (cursor.moveToNext()) {
                coroutine.ensureActive()
                val candidate = ContentUris.withAppendedId(collection, cursor.getLong(idCol))
                val candidateHash = runCatching {
                    resolver.openInputStream(candidate)?.use(::sha256Hex)
                }.getOrNull()
                if (candidateHash == expectedSha256) return@runCatching candidate
            }
            null
        }
    }.getOrNull()
}

/**
 * Reuses an identical Modex-owned download if it is still live and byte-identical in `Downloads`;
 * otherwise writes a fresh copy and records its fingerprint in [SavedDownloadLedger].
 */
@RequiresApi(Build.VERSION_CODES.Q)
internal suspend fun saveOrReuseAttachmentInDownloads(
    context: Context,
    source: File,
    name: String,
): AttachmentDownloadResult = withContext(Dispatchers.IO) {
    require(source.length() <= MAX_PREVIEW_DOWNLOAD_BYTES) { "File exceeds 100 MiB." }
    val sanitizedName = attachmentName(name)
    val expectedSize = source.length()
    val fallbackMime = attachmentMime(name)
    val hash = sha256Hex(source)
    currentCoroutineContext().ensureActive()

    val ledger = contextDownloadLedger(context)
    val resolver = context.contentResolver
    val cached = ledger.findMatching(sanitizedName, expectedSize, hash) { entry ->
        runCatching { entry.uriString.toUri() }.getOrNull()?.let { uri ->
            isDownloadUriLive(context, uri, expectedSize)
        } ?: false
    }
    if (cached != null) {
        val uri = cached.uriString.toUri()
        val mime = resolver.getType(uri) ?: cached.mime.ifBlank { fallbackMime }
        return@withContext AttachmentDownloadResult(uri, mime, AttachmentDownloadStatus.ALREADY_SAVED)
    }

    val mediaMatch = findExistingMediaStoreDownload(context, sanitizedName, expectedSize, hash)
    if (mediaMatch != null) {
        val mime = resolver.getType(mediaMatch) ?: fallbackMime
        ledger.record(SavedDownloadRecord(mediaMatch.toString(), sanitizedName, expectedSize, hash, mime))
        return@withContext AttachmentDownloadResult(mediaMatch, mime, AttachmentDownloadStatus.ALREADY_SAVED)
    }

    currentCoroutineContext().ensureActive()
    val writtenUri = saveAttachmentToDownloads(context, source, name)
    val mime = resolver.getType(writtenUri) ?: fallbackMime
    ledger.record(SavedDownloadRecord(writtenUri.toString(), sanitizedName, expectedSize, hash, mime))
    AttachmentDownloadResult(writtenUri, mime, AttachmentDownloadStatus.SAVED)
}

internal suspend fun saveAttachmentToUri(context: Context, source: File, uri: Uri): Uri {
    val resolver = context.contentResolver
    val coroutine = currentCoroutineContext()
    return exportAttachment(source, { uri }, { target ->
        resolver.openOutputStream(target, "w") ?: error("The selected location could not open the file.")
    }, {}, { target -> resolver.delete(target, null, null) }, { coroutine.ensureActive() })
}
