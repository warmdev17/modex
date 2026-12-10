package dev.modex

import java.io.InputStream
import java.io.OutputStream
import java.io.InterruptedIOException
import org.json.JSONObject

internal const val MAX_IMAGE_ATTACHMENT_BYTES = 20L * 1024 * 1024
internal const val MAX_FILE_ATTACHMENT_BYTES = 100L * 1024 * 1024
internal const val MAX_PREVIEW_DOWNLOAD_BYTES = 20L * 1024 * 1024
internal const val MAX_RAW_UPLOAD_INPUT_BYTES = 500L * 1024 * 1024
internal const val MAX_ATTACHMENT_BYTES = MAX_FILE_ATTACHMENT_BYTES
internal const val MAX_ATTACHMENTS = 8
internal const val MAX_ANTIGRAVITY_ATTACHMENT_BYTES = 8L * 1024 * 1024
internal const val MAX_ANTIGRAVITY_TEXT_BYTES = 256L * 1024
internal const val ANTIGRAVITY_ATTACHMENTS_UNAVAILABLE = "Update modex-host before sending attachments to Antigravity. Your selected files are still here."

internal fun maxAttachmentBytesFor(kind: String): Long =
    if (kind == "image") MAX_IMAGE_ATTACHMENT_BYTES else MAX_FILE_ATTACHMENT_BYTES

internal fun antigravityAttachmentError(files: List<Attachment>, supported: Boolean = true): String = when {
    files.isNotEmpty() && !supported -> ANTIGRAVITY_ATTACHMENTS_UNAVAILABLE
    files.any { it.size > maxAttachmentBytesFor(it.kind) } -> "Attachments for Antigravity must be at most 20 MiB per image and 100 MiB per file."
    files.filter { it.kind == "image" }.sumOf { it.size.coerceAtLeast(0) } > MAX_ANTIGRAVITY_ATTACHMENT_BYTES -> "Antigravity images must be at most 8 MiB total."
    else -> ""
}

internal data class Attachment(val path: String, val name: String, val kind: String, val size: Long = 0) {
    fun toJson() = JSONObject().put("path", path).put("kind", kind)
}
internal data class RemoteFile(
    val name: String,
    val path: String,
    val directory: Boolean,
    val size: Long,
    val modifiedAt: Long = 0L,
)
internal data class RemoteDirectory(val path: String, val parent: String?, val files: List<RemoteFile>, val truncated: Boolean)

internal enum class RemoteFileSort(val shortLabel: String, val menuLabel: String) {
    NAME_ASC("Name ↑", "Name (A–Z)"),
    NAME_DESC("Name ↓", "Name (Z–A)"),
    MODIFIED_DESC("Modified ↓", "Modified (newest)"),
    MODIFIED_ASC("Modified ↑", "Modified (oldest)"),
}

internal fun visibleRemoteFiles(
    files: List<RemoteFile>,
    folderMode: Boolean,
    query: String,
    sort: RemoteFileSort,
): List<RemoteFile> {
    val cleanQuery = query.trim()
    val filtered = files.filter { file ->
        (!folderMode || file.directory) &&
            (cleanQuery.isEmpty() || file.name.contains(cleanQuery, ignoreCase = true))
    }
    val comparator = when (sort) {
        RemoteFileSort.NAME_ASC -> compareBy<RemoteFile>({ !it.directory }, { it.name.lowercase() }, { it.name })
        RemoteFileSort.NAME_DESC -> compareBy<RemoteFile> { !it.directory }
            .thenByDescending { it.name.lowercase() }
            .thenByDescending { it.name }
        RemoteFileSort.MODIFIED_DESC -> compareBy<RemoteFile> { !it.directory }
            .thenByDescending { it.modifiedAt }
            .thenBy { it.name.lowercase() }
        RemoteFileSort.MODIFIED_ASC -> compareBy<RemoteFile> { !it.directory }
            .thenBy { it.modifiedAt }
            .thenBy { it.name.lowercase() }
    }
    return filtered.sortedWith(comparator)
}

internal fun formatRemoteModified(
    epochSeconds: Long,
    zone: java.util.TimeZone = java.util.TimeZone.getDefault(),
    locale: java.util.Locale = java.util.Locale.US,
): String {
    if (epochSeconds <= 0L) return ""
    val fmt = java.text.SimpleDateFormat("MMM d, HH:mm", locale)
    fmt.timeZone = zone
    return fmt.format(java.util.Date(epochSeconds * 1000L))
}

internal fun attachmentName(value: String): String = value.replace('\\','/').substringAfterLast('/')
    .filter { !it.isISOControl() }.take(128).trim().takeUnless { it.isBlank() || it == "." || it == ".." } ?: "attachment"

internal fun attachmentKind(name: String): String = if (name.substringAfterLast('.').lowercase() in setOf("png","jpg","jpeg","gif","webp")) "image" else "file"

internal fun imageExtensionForMime(mimeType: String?): String? = when (mimeType?.trim()?.lowercase(java.util.Locale.ROOT)) {
    "image/png" -> "png"
    "image/jpeg", "image/jpg" -> "jpg"
    "image/gif" -> "gif"
    "image/webp" -> "webp"
    "image/heic" -> "heic"
    "image/heif" -> "heif"
    "image/bmp" -> "bmp"
    else -> null
}

internal fun resolveUploadFileName(
    queriedName: String?,
    defaultBaseName: String,
    resolvedMime: String?,
    fallbackClipMime: String? = null,
): String {
    val base = queriedName?.takeIf { it.isNotBlank() }?.let(::attachmentName) ?: attachmentName(defaultBaseName)
    val extension = imageExtensionForMime(resolvedMime) ?: imageExtensionForMime(fallbackClipMime)
    val alreadyHasExt = extension != null && (attachmentKind(base) == "image" || base.endsWith(".$extension", ignoreCase = true))
    return if (extension != null && !alreadyHasExt) "$base.$extension" else base
}

internal fun hasClipboardImageDescription(mimeTypes: List<String>): Boolean =
    mimeTypes.any { it.trim().lowercase(java.util.Locale.ROOT).startsWith("image/") }

/**
 * Only accept `content://` URIs from Android's clipboard/IME providers so a forged `file://`
 * clipboard item can never coax Modex into reading and uploading its own private app files.
 */
internal fun isSafeClipboardImageUri(
    scheme: String?,
    mimeType: String?,
    clipMimeTypes: List<String>,
    uriLastPathSegment: String?,
): Boolean {
    if (!scheme.equals("content", ignoreCase = true)) return false
    val normalized = mimeType?.trim()?.lowercase(java.util.Locale.ROOT).orEmpty()
    if (normalized.startsWith("image/")) return true
    if (normalized.isNotEmpty() && normalized != "application/octet-stream" && normalized != "*/*") return false
    if (hasClipboardImageDescription(clipMimeTypes)) return true
    return attachmentKind(uriLastPathSegment.orEmpty()) == "image"
}

internal fun copyAttachment(input: InputStream, output: OutputStream, limit: Long = MAX_FILE_ATTACHMENT_BYTES, progress: (Long) -> Unit = {}): Long {
    val buffer = ByteArray(32768)
    var size = 0L
    while (true) {
        if (Thread.currentThread().isInterrupted) throw InterruptedIOException()
        val n = input.read(buffer)
        if (n < 0) break
        require(size + n <= limit) { "File exceeds ${maxOf(1L, limit / (1024 * 1024))} MiB." }
        output.write(buffer, 0, n)
        size += n
        progress(size)
    }
    return size
}

internal fun attachmentMessage(text: String, files: List<Attachment>): String =
    (listOf(text.takeIf { it.isNotBlank() }) + files.map { "[${if (it.kind == "image") "Image" else "File"}: ${it.name}]" }).filterNotNull().joinToString("\n")

// JSch expands globs in ls/stat/put/rename/chmod/rm, unlike mkdir/realpath.
internal fun literalSftpPath(path: String): String = buildString {
    path.forEach { char -> if (char == '\\' || char == '*' || char == '?') append('\\'); append(char) }
}

internal fun attachmentTextPreview(file: java.io.File): String? {
    val bytes = file.inputStream().use { input ->
        val buffer = ByteArray(256 * 1024 + 1)
        var size = 0
        while (size < buffer.size) { val n = input.read(buffer, size, buffer.size - size); if (n < 0) break; size += n }
        buffer.copyOf(size)
    }
    if (bytes.any { it == 0.toByte() }) return null
    val content = bytes.take(256 * 1024).toByteArray().decodeToString()
    if (content.any { it == '\uFFFD' || (it.isISOControl() && it !in "\n\r\t") }) return null
    return content + if (bytes.size > 256 * 1024) "\n[Preview limited to 256 KiB; use Open with for the complete file]" else ""
}

// Older hosts flatten text parts and omit attachment metadata; recover only a complete validated suffix.
internal fun legacyFileAttachments(text: String): Pair<String,List<Attachment>> {
    val marker = "Attached files selected by the user (JSON paths):\n"
    val index = text.lastIndexOf(marker)
    if (index < 0) return text to emptyList()
    return try {
        val tokener = org.json.JSONTokener(text.substring(index + marker.length))
        val array = tokener.nextValue() as? org.json.JSONArray ?: return text to emptyList()
        require(tokener.nextClean() == '\u0000' && array.length() in 1..8)
        val files = (0 until array.length()).map { n ->
            val f = array.getJSONObject(n)
            require(f.keys().asSequence().toSet() == setOf("name", "path"))
            val path = f.get("path") as String
            val name = f.get("name") as String
            require((path.startsWith("/") || Regex("^[A-Za-z]:[\\\\/].*").matches(path)) && path.length <= 32768 && path.none { it.isISOControl() })
            require(name == attachmentName(path))
            Attachment(path, name, "file")
        }
        text.substring(0,index) to files
    } catch (_: Exception) { text to emptyList() }
}
