package dev.modex

import com.jcraft.jsch.ChannelSftp
import com.jcraft.jsch.SftpException
import java.io.InputStream
import java.util.UUID

private val sftpWindowsDriveRegex = Regex("^/[A-Za-z]:(/.*)?$")
private val sftpWindowsDriveRootRegex = Regex("^/[A-Za-z]:/?$")

internal fun isSftpWindowsPath(path: String): Boolean = sftpWindowsDriveRegex.matches(path.trim())

internal fun toSftpPath(path: String): String {
    val trimmed = path.trim()
    val slashNormalized = trimmed.replace('\\', '/')
    if (isWindowsDrivePath(slashNormalized)) {
        return "/$slashNormalized"
    }
    return trimmed
}

internal fun fromSftpPath(path: String): String {
    val trimmed = path.trim()
    if (!isSftpWindowsPath(trimmed)) return trimmed
    val withoutLeading = trimmed.drop(1)
    return if (withoutLeading.length == 2) "$withoutLeading/" else withoutLeading
}

internal fun shouldIgnoreSftpChmodFailure(windowsHost: Boolean, errorId: Int): Boolean =
    windowsHost && errorId == ChannelSftp.SSH_FX_OP_UNSUPPORTED

private fun tryChmodPrivate(sftp: ChannelSftp, sftpPath: String, mode: Int, windowsHost: Boolean) {
    try {
        sftp.chmod(mode, literalSftpPath(sftpPath))
    } catch (e: SftpException) {
        if (!shouldIgnoreSftpChmodFailure(windowsHost, e.id)) throw e
    }
}

internal fun SshTransport.listRemoteDirectory(path: String): RemoteDirectory = withFiles { sftp ->
    val target = when {
        path.isBlank() || path == "~" -> "."
        path.startsWith("~/") -> toSftpPath(sftp.home).trimEnd('/') + path.drop(1)
        else -> toSftpPath(path)
    }
    val currentWire = sftp.realpath(target)
    require(sftp.stat(literalSftpPath(currentWire)).isDir) { "Select a folder" }
    val currentHost = fromSftpPath(currentWire)
    val parentHost = sftp.realpath("$currentWire/..")
        .let(::fromSftpPath)
        .takeUnless { it == currentHost }
    val entries = mutableListOf<RemoteFile>()
    var truncated = false
    sftp.ls(literalSftpPath(currentWire), ChannelSftp.LsEntrySelector { entry ->
        val name = entry.filename
        if (name == "." || name == ".." || name.any { it.isISOControl() } || (!entry.attrs.isDir && !entry.attrs.isReg)) ChannelSftp.LsEntrySelector.CONTINUE
        else if (entries.size >= 500) { truncated = true; ChannelSftp.LsEntrySelector.BREAK }
        else {
            val childWire = currentWire.trimEnd('/') + "/" + name
            entries += RemoteFile(name, fromSftpPath(childWire), entry.attrs.isDir, entry.attrs.size, entry.attrs.mTime.toLong())
            ChannelSftp.LsEntrySelector.CONTINUE
        }
    })
    RemoteDirectory(currentHost, parentHost, entries.sortedWith(compareBy<RemoteFile> { !it.directory }.thenBy { it.name.lowercase() }), truncated)
}

internal fun uploadAttachmentsRoot(state: String, home: String): String {
    val trimmed = state.trim()
    val base = when {
        trimmed.isEmpty() -> {
            val cleanHome = toSftpPath(home).trimEnd('/')
            require(cleanHome.startsWith('/') && !sftpWindowsDriveRootRegex.matches(cleanHome)) { "Invalid SFTP home directory" }
            "$cleanHome/.local/state/modex-phone"
        }
        trimmed == "~" -> toSftpPath(home).trimEnd('/')
        trimmed.startsWith("~/") -> toSftpPath(home).trimEnd('/') + trimmed.drop(1)
        else -> toSftpPath(trimmed)
    }
    val normalized = base.trimEnd('/')
    require(
        normalized.startsWith('/') &&
            normalized.isNotEmpty() &&
            !normalized.startsWith("//") &&
            !sftpWindowsDriveRootRegex.matches(normalized),
    ) { "Invalid state directory" }
    return "$normalized/attachments"
}

internal const val SFTP_WRITE_CHUNK_BYTES = 31 * 1024

internal class StaleAttachmentsRootException(val sftpCause: SftpException) : RuntimeException(sftpCause)

private fun prepareAttachmentsRoot(sftp: ChannelSftp, state: String, windowsHost: Boolean): String {
    val root = uploadAttachmentsRoot(state, sftp.home)
    val attrs = try {
        sftp.lstat(literalSftpPath(root))
    } catch (e: SftpException) {
        if (e.id != ChannelSftp.SSH_FX_NO_SUCH_FILE) throw e
        sftp.mkdir(root)
        sftp.lstat(literalSftpPath(root))
    }
    require(attrs.isDir && !attrs.isLink)
    if ((attrs.permissions and 0x1FF) != 0x1C0) {
        tryChmodPrivate(sftp, root, 448, windowsHost) // 0700; uploads are private to the SSH account.
    }
    return runCatching { sftp.realpath(root) }.getOrDefault(root).trimEnd('/')
}

internal fun uploadAttachmentOnChannel(
    sftp: ChannelSftp,
    root: String,
    name: String,
    input: InputStream,
    progress: (Long) -> Unit,
    windowsHost: Boolean = false,
    signalStaleRoot: Boolean = false,
): Attachment {
    val safeName = attachmentName(name)
    val kind = attachmentKind(safeName)
    val limit = maxAttachmentBytesFor(kind)
    val wireRoot = toSftpPath(root).trimEnd('/')
    val directory = wireRoot + "/" + UUID.randomUUID().toString()
    try {
        sftp.mkdir(directory)
    } catch (e: SftpException) {
        if (signalStaleRoot && e.id == ChannelSftp.SSH_FX_NO_SUCH_FILE) {
            throw StaleAttachmentsRootException(e)
        }
        throw e
    }
    tryChmodPrivate(sftp, directory, 448, windowsHost)
    val partial = "$directory/.upload"
    val target = "$directory/$safeName"
    val isCanonicalRoot = wireRoot.startsWith('/') && !wireRoot.contains("/../") && !wireRoot.endsWith("/..")
    try {
        val size = sftp.put(literalSftpPath(partial)).use {
            copyAttachment(input, it, limit = limit, bufferSize = SFTP_WRITE_CHUNK_BYTES, progress = progress)
        }
        tryChmodPrivate(sftp, partial, 384, windowsHost) // 0600 before publication.
        sftp.rename(literalSftpPath(partial), literalSftpPath(target))
        val remoteReal = if (isCanonicalRoot) target else sftp.realpath(target)
        return Attachment(if (windowsHost || isSftpWindowsPath(remoteReal)) fromSftpPath(remoteReal) else remoteReal, safeName, kind, size)
    } catch (failure: Exception) {
        runCatching { sftp.rm(literalSftpPath(partial)) }
        runCatching { sftp.rmdir(literalSftpPath(directory)) }
        throw failure
    }
    // Completed uploads are retained for stored sessions and pruned explicitly via host storage/cleanup or `modex cleanup`.
}

internal fun SshTransport.refreshAttachmentsRoot(sftp: ChannelSftp, state: String): Pair<String, Boolean> {
    preparedAttachmentsRootCache = null
    val freshWinHost = useWindowsSftp || isWindowsDrivePath(state) || isSftpWindowsPath(sftp.home)
    val freshRoot = prepareAttachmentsRoot(sftp, state, freshWinHost).also { canonical ->
        preparedAttachmentsRootCache = state.trim() to canonical
    }
    return freshRoot to freshWinHost
}

internal fun <T> SshTransport.withAttachmentUploadChannel(state: String, action: (ChannelSftp, String, Boolean) -> T): T =
    withFiles { sftp ->
        val stateKey = state.trim()
        val cachedRoot = preparedAttachmentsRootCache?.takeIf { it.first == stateKey }?.second
        val winHost = useWindowsSftp || isWindowsDrivePath(state) || isSftpWindowsPath(cachedRoot ?: sftp.home)
        val root = cachedRoot ?: prepareAttachmentsRoot(sftp, state, winHost).also { canonical ->
            preparedAttachmentsRootCache = stateKey to canonical
        }
        try {
            action(sftp, root, winHost)
        } catch (stale: StaleAttachmentsRootException) {
            if (cachedRoot == null) throw stale.sftpCause
            preparedAttachmentsRootCache = null
            val freshWinHost = useWindowsSftp || isWindowsDrivePath(state) || isSftpWindowsPath(sftp.home)
            val freshRoot = prepareAttachmentsRoot(sftp, state, freshWinHost).also { canonical ->
                preparedAttachmentsRootCache = stateKey to canonical
            }
            try {
                action(sftp, freshRoot, freshWinHost)
            } catch (retryStale: StaleAttachmentsRootException) {
                throw retryStale.sftpCause
            }
        }
    }

internal fun SshTransport.uploadAttachment(state: String, name: String, input: InputStream, progress: (Long) -> Unit): Attachment =
    withAttachmentUploadChannel(state) { sftp, root, winHost ->
        uploadAttachmentOnChannel(sftp, root, name, input, progress, winHost, signalStaleRoot = true)
    }

internal const val ATTACHMENT_PREVIEW_CACHE_MAX_BYTES = 150L * 1024L * 1024L

internal fun touchAttachmentPreviewEntry(
    directory: java.io.File,
    file: java.io.File,
    nowMs: Long = System.currentTimeMillis(),
) {
    runCatching { file.setLastModified(nowMs) }
    runCatching { directory.setLastModified(nowMs) }
}

internal fun pruneAttachmentPreviewCache(
    cacheDir: java.io.File,
    keepDir: java.io.File? = null,
    maxBytes: Long = ATTACHMENT_PREVIEW_CACHE_MAX_BYTES,
) {
    if (!cacheDir.isDirectory) return
    val entries = cacheDir.listFiles().orEmpty()
    val stats = entries.map { entry ->
        var size = 0L
        var lastUsed = entry.lastModified()
        if (entry.isDirectory) {
            entry.walkTopDown().forEach { node ->
                val m = node.lastModified()
                if (m > lastUsed) lastUsed = m
                if (node.isFile) size += node.length()
            }
        } else if (entry.isFile) {
            size = entry.length()
        }
        Triple(entry, size, lastUsed)
    }
    var total = stats.sumOf { it.second }
    if (total <= maxBytes) return
    stats.asSequence()
        .filter { (entry, _, _) -> keepDir == null || entry != keepDir }
        .sortedBy { it.third }
        .forEach { (entry, size, _) ->
            if (total > maxBytes && entry.deleteRecursively()) {
                total -= size
            }
        }
}

internal fun attachmentCacheHostTag(host: String): String =
    java.security.MessageDigest.getInstance("SHA-256")
        .digest(host.toByteArray(Charsets.UTF_8))
        .take(6)
        .joinToString("") { "%02x".format(it) }

internal fun uploadedAttachmentCacheDir(
    cache: java.io.File,
    host: String,
    remotePath: String,
): java.io.File {
    val tag = attachmentCacheHostTag(host)
    val digest = java.security.MessageDigest.getInstance("SHA-256")
        .digest(("uploaded\n$host\n$remotePath").toByteArray(Charsets.UTF_8))
        .joinToString("") { "%02x".format(it) }
    // Direct child directory with `up-<hostTag>-` prefix so pruneAttachmentPreviewCache evicts each entry independently
    // and host removal can wipe only that host's cached files.
    return java.io.File(cache, "up-$tag-$digest")
}

internal fun evictHostAttachmentPreviewCache(cacheDir: java.io.File, host: String): Int {
    if (!cacheDir.isDirectory || host.isBlank()) return 0
    val tag = attachmentCacheHostTag(host)
    val upPrefix = "up-$tag-"
    val dlPrefix = "dl-$tag-"
    var removed = 0
    cacheDir.listFiles().orEmpty().forEach { entry ->
        if (entry.name.startsWith(upPrefix) || entry.name.startsWith(dlPrefix)) {
            if (entry.deleteRecursively()) removed++
        }
    }
    return removed
}

internal fun clearTransientHostCaches(cacheRoot: java.io.File) {
    listOf("transcript-exports", "modex-upload-tmp").forEach { name ->
        runCatching { java.io.File(cacheRoot, name).deleteRecursively() }
    }
}

internal fun findUploadedAttachmentCache(
    cache: java.io.File,
    host: String,
    file: Attachment,
): java.io.File? {
    if (host.isBlank() || file.path.isBlank()) return null
    val directory = uploadedAttachmentCacheDir(cache, host, file.path)
    val target = java.io.File(directory, attachmentName(file.name))
    if (!target.isFile) return null
    if (file.size > 0L && target.length() != file.size) return null
    touchAttachmentPreviewEntry(directory, target)
    return target
}

internal fun seedUploadedAttachmentCache(
    cache: java.io.File,
    host: String,
    file: Attachment,
    sourceFile: java.io.File,
): java.io.File? {
    if (host.isBlank() || file.path.isBlank() || !sourceFile.isFile) return null
    val length = sourceFile.length()
    if (length <= 0L || length > MAX_PREVIEW_DOWNLOAD_BYTES) return null
    if (file.size > 0L && length != file.size) return null
    val directory = uploadedAttachmentCacheDir(cache, host, file.path).apply { mkdirs() }
    val target = java.io.File(directory, attachmentName(file.name))
    val partial = java.io.File(directory, ".seed-${UUID.randomUUID()}")
    return try {
        sourceFile.inputStream().use { input ->
            partial.outputStream().use { output ->
                copyAttachment(input, output, limit = MAX_PREVIEW_DOWNLOAD_BYTES)
            }
        }
        if (partial.length() != length) {
            partial.delete()
            return null
        }
        if (target.exists()) target.delete()
        if (!partial.renameTo(target)) {
            partial.delete()
            return null
        }
        touchAttachmentPreviewEntry(directory, target)
        pruneAttachmentPreviewCache(cache, keepDir = directory)
        target
    } catch (_: Exception) {
        partial.delete()
        null
    }
}

internal fun seedUploadedAttachmentCacheBytes(
    cache: java.io.File,
    host: String,
    file: Attachment,
    bytes: ByteArray,
): java.io.File? {
    if (host.isBlank() || file.path.isBlank() || bytes.isEmpty()) return null
    val length = bytes.size.toLong()
    if (length > MAX_PREVIEW_DOWNLOAD_BYTES) return null
    if (file.size > 0L && length != file.size) return null
    val directory = uploadedAttachmentCacheDir(cache, host, file.path).apply { mkdirs() }
    val target = java.io.File(directory, attachmentName(file.name))
    val partial = java.io.File(directory, ".seed-${UUID.randomUUID()}")
    return try {
        partial.writeBytes(bytes)
        if (target.exists()) target.delete()
        if (!partial.renameTo(target)) {
            partial.delete()
            return null
        }
        touchAttachmentPreviewEntry(directory, target)
        pruneAttachmentPreviewCache(cache, keepDir = directory)
        target
    } catch (_: Exception) {
        partial.delete()
        null
    }
}

internal fun SshTransport.downloadAttachment(file: Attachment, cache: java.io.File, host: String, checkCancelled: () -> Unit = {}): java.io.File = withFiles { sftp ->
    checkCancelled()
    val path = literalSftpPath(toSftpPath(file.path))
    val attrs = sftp.lstat(path)
    require(attrs.isReg && !attrs.isLink && attrs.size <= MAX_PREVIEW_DOWNLOAD_BYTES) { "File unavailable or over 100 MiB." }
    val hostTag = attachmentCacheHostTag(host)
    val key = java.security.MessageDigest.getInstance("SHA-256").digest((host + "\n" + file.path + "\n" + attrs.mTime + "\n" + attrs.size).toByteArray()).joinToString("") { "%02x".format(it) }
    val directory = java.io.File(cache, "dl-$hostTag-$key").apply { mkdirs() }
    val target = java.io.File(directory, attachmentName(file.name))
    if (target.isFile && target.length() == attrs.size) {
        touchAttachmentPreviewEntry(directory, target)
        if (file.path.contains("/attachments/")) {
            runCatching { seedUploadedAttachmentCache(cache, host, file.copy(size = attrs.size), target) }
        }
        return@withFiles target
    }
    val partial = java.io.File(directory, ".download")
    try {
        sftp.get(path).use { input -> partial.outputStream().use { copyAttachment(input, it, limit = MAX_PREVIEW_DOWNLOAD_BYTES, progress = { checkCancelled() }) } }
        check(partial.length() == attrs.size && partial.renameTo(target))
        touchAttachmentPreviewEntry(directory, target)
        if (file.path.contains("/attachments/")) {
            runCatching { seedUploadedAttachmentCache(cache, host, file.copy(size = attrs.size), target) }
        }
        pruneAttachmentPreviewCache(cache, keepDir = directory)
        target
    } catch (e: Exception) { partial.delete(); throw e }
}

internal fun validDirectoryName(name: String): Boolean = name.isNotBlank() && name != "." && name != ".." &&
    name.toByteArray(Charsets.UTF_8).size <= 255 && name.none { it == '/' || it == '\\' || it.isISOControl() }

internal fun SshTransport.createRemoteDirectory(parent: String, name: String): Unit = withFiles { sftp ->
    require(validDirectoryName(name))
    val root = sftp.realpath(toSftpPath(parent))
    require(sftp.stat(literalSftpPath(root)).isDir)
    sftp.mkdir(root.trimEnd('/') + "/" + name)
}
