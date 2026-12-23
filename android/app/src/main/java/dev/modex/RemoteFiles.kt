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

private fun prepareAttachmentsRoot(sftp: ChannelSftp, state: String, windowsHost: Boolean): String {
    val root = uploadAttachmentsRoot(state, sftp.home)
    try { sftp.lstat(literalSftpPath(root)) } catch (e: SftpException) {
        if (e.id != ChannelSftp.SSH_FX_NO_SUCH_FILE) throw e
        sftp.mkdir(root)
    }
    val attrs = sftp.lstat(literalSftpPath(root))
    require(attrs.isDir && !attrs.isLink)
    tryChmodPrivate(sftp, root, 448, windowsHost) // 0700; uploads are private to the SSH account.
    return root
}

internal fun uploadAttachmentOnChannel(
    sftp: ChannelSftp,
    root: String,
    name: String,
    input: InputStream,
    progress: (Long) -> Unit,
    windowsHost: Boolean = false,
): Attachment {
    val safeName = attachmentName(name)
    val kind = attachmentKind(safeName)
    val limit = maxAttachmentBytesFor(kind)
    val wireRoot = toSftpPath(root).trimEnd('/')
    val directory = wireRoot + "/" + UUID.randomUUID().toString()
    sftp.mkdir(directory)
    tryChmodPrivate(sftp, directory, 448, windowsHost)
    val partial = "$directory/.upload"
    val target = "$directory/$safeName"
    try {
        val size = sftp.put(literalSftpPath(partial)).use { copyAttachment(input, it, limit = limit, progress = progress) }
        tryChmodPrivate(sftp, partial, 384, windowsHost) // 0600 before publication.
        sftp.rename(literalSftpPath(partial), literalSftpPath(target))
        val remoteReal = sftp.realpath(target)
        return Attachment(if (windowsHost || isSftpWindowsPath(remoteReal)) fromSftpPath(remoteReal) else remoteReal, safeName, kind, size)
    } catch (failure: Exception) {
        runCatching { sftp.rm(literalSftpPath(partial)) }
        runCatching { sftp.rmdir(literalSftpPath(directory)) }
        throw failure
    }
    // Completed uploads are retained for stored sessions and pruned explicitly via host storage/cleanup or `modex cleanup`.
}

internal fun <T> SshTransport.withAttachmentUploadChannel(state: String, action: (ChannelSftp, String, Boolean) -> T): T =
    withFiles { sftp ->
        val winHost = useWindowsSftp || isWindowsDrivePath(state) || isSftpWindowsPath(sftp.home)
        action(sftp, prepareAttachmentsRoot(sftp, state, winHost), winHost)
    }

internal fun SshTransport.uploadAttachment(state: String, name: String, input: InputStream, progress: (Long) -> Unit): Attachment =
    withAttachmentUploadChannel(state) { sftp, root, winHost -> uploadAttachmentOnChannel(sftp, root, name, input, progress, winHost) }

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

internal fun SshTransport.downloadAttachment(file: Attachment, cache: java.io.File, host: String, checkCancelled: () -> Unit = {}): java.io.File = withFiles { sftp ->
    checkCancelled()
    val path = literalSftpPath(toSftpPath(file.path))
    val attrs = sftp.lstat(path)
    require(attrs.isReg && !attrs.isLink && attrs.size <= MAX_PREVIEW_DOWNLOAD_BYTES) { "File unavailable or over 100 MiB." }
    val key = java.security.MessageDigest.getInstance("SHA-256").digest((host + "\n" + file.path + "\n" + attrs.mTime + "\n" + attrs.size).toByteArray()).joinToString("") { "%02x".format(it) }
    val directory = java.io.File(cache, key).apply { mkdirs() }
    val target = java.io.File(directory, attachmentName(file.name))
    if (target.isFile && target.length() == attrs.size) {
        touchAttachmentPreviewEntry(directory, target)
        return@withFiles target
    }
    val partial = java.io.File(directory, ".download")
    try {
        sftp.get(path).use { input -> partial.outputStream().use { copyAttachment(input, it, limit = MAX_PREVIEW_DOWNLOAD_BYTES, progress = { checkCancelled() }) } }
        check(partial.length() == attrs.size && partial.renameTo(target))
        touchAttachmentPreviewEntry(directory, target)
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
