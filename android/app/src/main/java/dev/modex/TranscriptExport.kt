package dev.modex

import android.app.Activity
import android.content.ClipData
import android.content.Context
import android.content.Intent
import android.os.Build
import androidx.annotation.RequiresApi
import androidx.core.content.FileProvider
import java.io.File
import java.time.Instant
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

private const val TRANSCRIPT_EXPORT_DIR = "transcript-exports"
private const val TRANSCRIPT_EXPORT_MAX_AGE_MS = 60L * 60L * 1000L
private const val TRANSCRIPT_FILENAME_MAX_BASE = 80

private val singleLineControlRegex = Regex("""[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F-\u009F\u200B-\u200F\u202A-\u202E\u2066-\u2069]""")
private val whitespaceRunRegex = Regex("""\s+""")
private val filenameControlRegex = Regex("""[\u0000-\u001F\u007F-\u009F\u200B-\u200F\u202A-\u202E\u2066-\u2069]""")
private val filenameSlashRegex = Regex("""[\\/]+""")
private val filenameMultiDotRegex = Regex("""\.\.+""")
private val filenameForbiddenRegex = Regex("""[:*?"<>|]+""")
private val filenameDashRunRegex = Regex("""-+""")
private val filenameEdgeTrimRegex = Regex("""^[.\-_]+|[.\-_]+$""")
private val filenameTrailingTrimRegex = Regex("""[.\-_]+$""")
private val filenameMdExtRegex = Regex("""\.md$""", RegexOption.IGNORE_CASE)
private val isoDatePrefixRegex = Regex("""^\d{4}-\d{2}-\d{2}$""")
private val windowsReservedStemRegex = Regex("""^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$""", RegexOption.IGNORE_CASE)

private val toolEntryRoles = setOf("command", "web", "file_change")

private fun sanitizeTranscriptSingleLine(raw: String): String =
    singleLineControlRegex.replace(raw, "").replace(whitespaceRunRegex, " ").trim()

private fun formatTranscriptTimestamp(raw: String): String {
    val clean = sanitizeTranscriptSingleLine(raw)
    return clean.ifBlank { Instant.now().toString() }
}

private fun transcriptRoleHeading(role: String): String? = when (role) {
    "You", "user" -> "## User"
    "Codex", "Assistant", "assistant", "plan" -> "## Assistant"
    "error" -> "## Error"
    "system" -> "## System"
    else -> null
}

private fun formatTranscriptToolBullet(entry: ChatEntry): String {
    val kind = when (entry.role) {
        "command" -> "command"
        "web" -> "web"
        "file_change" -> "file"
        else -> sanitizeTranscriptSingleLine(entry.role).ifBlank { "tool" }
    }
    val rawTitle = when (entry.role) {
        "command" -> entry.command.ifBlank { entry.activity }
        "web" -> entry.command.ifBlank { entry.text }
        "file_change" -> entry.command
        else -> entry.command.ifBlank { entry.text }
    }
    val title = sanitizeTranscriptSingleLine(rawTitle).ifBlank { kind }.replace('`', '\'')
    val status = sanitizeTranscriptSingleLine(entry.status).ifBlank { "completed" }
    val exitSuffix = if (entry.exitCode != null && entry.exitCode != 0) " (exit ${entry.exitCode})" else ""
    return "- [$status] **$kind** — `$title`$exitSuffix"
}

private fun appendToolDetails(lines: MutableList<String>, tools: List<ChatEntry>, hasBody: Boolean) {
    lines += "<details>"
    lines += "<summary>Tools (${tools.size})</summary>"
    lines += ""
    for (tool in tools) {
        lines += formatTranscriptToolBullet(tool)
    }
    lines += ""
    lines += "</details>"
    if (hasBody) {
        lines += ""
    }
}

/** Returns true when at least one message, attachment, or tool entry would be included in Markdown export. */
internal fun hasExportableTranscriptEntries(entries: List<ChatEntry>): Boolean = entries.any { entry ->
    when (entry.role) {
        in toolEntryRoles -> true
        "You", "user", "Codex", "Assistant", "assistant", "plan", "error", "system" ->
            entry.text.isNotBlank() || entry.attachments.isNotEmpty()
        else -> false
    }
}

/**
 * Formats an Android conversation transcript into Markdown matching Desktop's `transcriptExport.ts` output.
 */
internal fun formatTranscriptMarkdown(
    title: String,
    agent: String,
    workspace: String,
    exportedAt: String = Instant.now().toString(),
    entries: List<ChatEntry>,
): String {
    val safeTitle = sanitizeTranscriptSingleLine(title).ifBlank { "Modex Conversation" }
    val safeAgent = sanitizeTranscriptSingleLine(agent)
    val safeWorkspace = sanitizeTranscriptSingleLine(workspace)
    val isoExported = formatTranscriptTimestamp(exportedAt)

    val lines = mutableListOf("# $safeTitle", "")
    if (safeAgent.isNotBlank()) {
        lines += "- **Agent:** $safeAgent"
    }
    if (safeWorkspace.isNotBlank()) {
        lines += "- **Workspace:** `${safeWorkspace.replace('`', '\'')}`"
    }
    lines += "- **Exported:** $isoExported"
    lines += ""
    lines += "---"

    val pendingTools = mutableListOf<ChatEntry>()
    fun flushPendingToolsAsAssistant() {
        if (pendingTools.isEmpty()) return
        lines += ""
        lines += "## Assistant"
        lines += ""
        appendToolDetails(lines, pendingTools, hasBody = false)
        pendingTools.clear()
    }

    for (entry in entries) {
        if (entry.role in toolEntryRoles) {
            pendingTools += entry
            continue
        }
        val heading = transcriptRoleHeading(entry.role) ?: continue
        val body = entry.text.trimEnd()
        val hasBody = body.isNotBlank()
        val hasAttachments = entry.attachments.isNotEmpty()
        val isAssistant = heading == "## Assistant"

        if (!isAssistant) {
            flushPendingToolsAsAssistant()
        }

        val attachedTools = if (isAssistant && pendingTools.isNotEmpty()) pendingTools.toList().also { pendingTools.clear() } else emptyList()
        if (!hasBody && !hasAttachments && attachedTools.isEmpty()) {
            continue
        }

        lines += ""
        lines += heading
        lines += ""

        if (hasAttachments) {
            val attNames = entry.attachments.joinToString(", ") { att ->
                val cleanName = sanitizeTranscriptSingleLine(att.name.ifBlank { att.path }).ifBlank { "attachment" }
                "`${cleanName.replace('`', '\'')}`"
            }
            lines += "**Attachments:** $attNames"
            lines += ""
        }

        if (attachedTools.isNotEmpty()) {
            appendToolDetails(lines, attachedTools, hasBody = hasBody)
        }

        if (hasBody) {
            lines += body
        }
    }

    flushPendingToolsAsAssistant()
    return lines.joinToString("\n") + "\n"
}

/**
 * Sanitizes a Markdown transcript filename across Linux, Android, and Windows filesystems,
 * guarding reserved Windows device names and enforcing a clamped `.md` suffix.
 */
internal fun sanitizeTranscriptFilename(rawName: String): String {
    val cleaned = rawName
        .replace(filenameControlRegex, "")
        .replace(filenameSlashRegex, "-")
        .replace(filenameMultiDotRegex, ".")
        .replace(filenameForbiddenRegex, "")
        .replace(whitespaceRunRegex, "-")
        .replace(filenameDashRunRegex, "-")
        .replace(filenameEdgeTrimRegex, "")
    val withoutExt = cleaned.replace(filenameMdExtRegex, "").replace(filenameEdgeTrimRegex, "")
    val base = withoutExt.ifBlank { "conversation" }
    val stem = base.substringBefore('.')
    val guarded = if (windowsReservedStemRegex.matches(stem)) "chat-$base" else base
    val clamped = guarded.take(TRANSCRIPT_FILENAME_MAX_BASE).replace(filenameTrailingTrimRegex, "").ifBlank { "conversation" }
    return "$clamped.md"
}

/** Builds a dated, sanitized `.md` filename for an exported conversation transcript. */
internal fun buildTranscriptFilename(title: String, exportedAt: String = Instant.now().toString()): String {
    val safeTitle = sanitizeTranscriptSingleLine(title).ifBlank { "conversation" }
    val datePart = formatTranscriptTimestamp(exportedAt).take(10)
    val stamp = if (isoDatePrefixRegex.matches(datePart)) "-$datePart" else ""
    return sanitizeTranscriptFilename("$safeTitle$stamp.md")
}

internal const val TRANSCRIPT_EXPORT_MAX_FILES = 20
internal const val TRANSCRIPT_EXPORT_MAX_TOTAL_BYTES = 10L * 1024L * 1024L

internal fun pruneTranscriptExports(
    dir: File,
    keepFile: File? = null,
    maxAgeMs: Long = TRANSCRIPT_EXPORT_MAX_AGE_MS,
    maxFiles: Int = TRANSCRIPT_EXPORT_MAX_FILES,
    maxTotalBytes: Long = TRANSCRIPT_EXPORT_MAX_TOTAL_BYTES,
    nowMs: Long = System.currentTimeMillis(),
) {
    if (!dir.isDirectory) return
    val keepCanonical = runCatching { keepFile?.canonicalPath }.getOrNull()
    val cutoff = nowMs - maxAgeMs.coerceAtLeast(0L)
    val survivors = mutableListOf<File>()
    dir.listFiles()?.forEach { child ->
        if (!child.isFile) return@forEach
        val childCanonical = runCatching { child.canonicalPath }.getOrNull()
        val isKept = keepCanonical != null && childCanonical == keepCanonical
        if (!isKept && child.lastModified() < cutoff) {
            runCatching { child.delete() }
        } else {
            survivors += child
        }
    }
    val safeMaxFiles = maxFiles.coerceAtLeast(0)
    val safeMaxBytes = maxTotalBytes.coerceAtLeast(0L)
    var totalCount = survivors.size
    var totalBytes = survivors.sumOf { it.length() }
    if (totalCount <= safeMaxFiles && totalBytes <= safeMaxBytes) return
    val deletable = survivors
        .filter { f -> keepCanonical == null || runCatching { f.canonicalPath }.getOrNull() != keepCanonical }
        .sortedWith(compareBy<File>({ it.lastModified() }, { it.name }))
    for (file in deletable) {
        if (totalCount <= safeMaxFiles && totalBytes <= safeMaxBytes) break
        val len = file.length()
        if (runCatching { file.delete() }.getOrDefault(false)) {
            totalCount -= 1
            totalBytes -= len
        }
    }
}

private fun writeTranscriptExportFile(context: Context, filename: String, content: String): Pair<String, File> {
    val safeName = sanitizeTranscriptFilename(filename)
    val dir = File(context.cacheDir, TRANSCRIPT_EXPORT_DIR)
    check(dir.isDirectory || dir.mkdirs()) { "Could not prepare export cache directory." }
    val dirCanonical = dir.canonicalPath + File.separator
    val target = File(dir, safeName)
    check(target.canonicalPath.startsWith(dirCanonical)) { "Unsafe export destination path." }
    val tmp = File.createTempFile(".export-", ".tmp", dir)
    try {
        tmp.writeText(content, Charsets.UTF_8)
        if (!tmp.renameTo(target)) {
            tmp.copyTo(target, overwrite = true)
            tmp.delete()
        }
    } catch (e: Exception) {
        tmp.delete()
        throw e
    }
    pruneTranscriptExports(dir, keepFile = target)
    return safeName to target
}

/** Writes the Markdown transcript into the FileProvider cache subdir and opens Android's native Share sheet. */
internal suspend fun shareTranscriptMarkdown(
    context: Context,
    filename: String,
    content: String,
): String {
    val (safeName, target) = withContext(Dispatchers.IO) {
        writeTranscriptExportFile(context, filename, content)
    }
    val uri = FileProvider.getUriForFile(context, "${context.packageName}.attachments", target)
    val sendIntent = Intent(Intent.ACTION_SEND).apply {
        type = "text/markdown"
        putExtra(Intent.EXTRA_STREAM, uri)
        putExtra(Intent.EXTRA_SUBJECT, safeName.removeSuffix(".md"))
        clipData = ClipData.newRawUri(safeName, uri)
        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    }
    val chooser = Intent.createChooser(sendIntent, trNow("Export Markdown", "Xuất Markdown")).apply {
        if (context !is Activity) addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
    context.startActivity(chooser)
    return safeName
}

/** Saves the Markdown transcript to `Downloads` using an isolated temp file so active Share URIs are untouched. */
@RequiresApi(Build.VERSION_CODES.Q)
internal suspend fun saveTranscriptMarkdownToDownloads(
    context: Context,
    filename: String,
    content: String,
): Pair<String, AttachmentDownloadResult> = withContext(Dispatchers.IO) {
    val safeName = sanitizeTranscriptFilename(filename)
    val tmpDir = File(context.cacheDir, "$TRANSCRIPT_EXPORT_DIR-tmp")
    check(tmpDir.isDirectory || tmpDir.mkdirs()) { "Could not prepare export temp directory." }
    val tmpFile = File.createTempFile("dl-", ".md", tmpDir)
    try {
        tmpFile.writeText(content, Charsets.UTF_8)
        safeName to saveOrReuseAttachmentInDownloads(context, tmpFile, safeName)
    } finally {
        runCatching { tmpFile.delete() }
    }
}
