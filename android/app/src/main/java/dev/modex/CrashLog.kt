package dev.modex

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.widget.Toast
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import java.io.File
import java.io.PrintWriter
import java.io.StringWriter
import java.time.Instant
import java.util.concurrent.atomic.AtomicBoolean

private const val MAX_CRASH_BYTES = 16_384
private const val CRASH_TRUNCATED_SUFFIX = "\n[Crash log truncated]"

internal fun formatCrashReport(
    threadName: String,
    throwable: Throwable,
    versionName: String,
    versionCode: Long,
    timestampMs: Long,
): String {
    val stack = StringWriter().also { sw -> PrintWriter(sw).use { throwable.printStackTrace(it) } }.toString().trimEnd()
    val full = buildString {
        appendLine("Time: ${Instant.ofEpochMilli(timestampMs)}")
        appendLine("Version: $versionName ($versionCode)")
        appendLine("Thread: $threadName")
        appendLine()
        append(stack)
    }
    val bytes = full.toByteArray(Charsets.UTF_8)
    if (bytes.size <= MAX_CRASH_BYTES) return full
    val suffixBytes = CRASH_TRUNCATED_SUFFIX.toByteArray(Charsets.UTF_8)
    var end = (MAX_CRASH_BYTES - suffixBytes.size).coerceAtLeast(0)
    // Walk back past any UTF-8 continuation bytes so truncation stays on a codepoint boundary.
    while (end > 0 && (bytes[end].toInt() and 0xC0) == 0x80) {
        end--
    }
    return String(bytes, 0, end, Charsets.UTF_8) + CRASH_TRUNCATED_SUFFIX
}

private fun makePrivateFile(file: File) {
    file.setReadable(false, false)
    file.setReadable(true, true)
    file.setWritable(false, false)
    file.setWritable(true, true)
}

internal fun writeCrashFile(file: File, report: String) {
    runCatching {
        val parent = file.parentFile ?: file.absoluteFile.parentFile
        parent?.mkdirs()
        val temp = File(parent, "${file.name}.tmp")
        temp.writeText(report, Charsets.UTF_8)
        makePrivateFile(temp)
        if (!temp.renameTo(file)) {
            file.writeText(report, Charsets.UTF_8)
            makePrivateFile(file)
            temp.delete()
        }
    }
}

internal fun readCrashFile(file: File): String? = runCatching {
    if (!file.isFile) return null
    val bytes = file.inputStream().use { input ->
        val buf = ByteArray(MAX_CRASH_BYTES)
        var offset = 0
        while (offset < buf.size) {
            val read = input.read(buf, offset, buf.size - offset)
            if (read <= 0) break
            offset += read
        }
        if (offset == buf.size) buf else buf.copyOf(offset)
    }
    if (bytes.isEmpty()) return null
    var end = bytes.size
    if (bytes.size == MAX_CRASH_BYTES) {
        var start = end
        while (start > 0 && (bytes[start - 1].toInt() and 0xC0) == 0x80) start--
        if (start > 0) {
            val lead = bytes[start - 1].toInt() and 0xFF
            val expected = when {
                lead and 0x80 == 0 -> 1
                lead and 0xE0 == 0xC0 -> 2
                lead and 0xF0 == 0xE0 -> 3
                lead and 0xF8 == 0xF0 -> 4
                else -> 1
            }
            if (end - (start - 1) < expected) end = start - 1
        }
    }
    String(bytes, 0, end, Charsets.UTF_8).takeIf { it.isNotBlank() }
}.getOrNull()

internal fun clearCrashFile(file: File) {
    runCatching { if (file.exists()) file.delete() }
}

internal fun copyToClipboard(
    context: Context,
    label: String,
    text: String,
    toastText: String? = null,
): Boolean {
    val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return false
    val copied = runCatching { cm.setPrimaryClip(ClipData.newPlainText(label, text)) }.isSuccess
    if (copied && !toastText.isNullOrBlank()) {
        Toast.makeText(context, toastText, Toast.LENGTH_SHORT).show()
    }
    return copied
}

internal fun notifyCopyFailed(context: Context) {
    Toast.makeText(
        context,
        trNow("Could not copy to clipboard.", "Không thể sao chép vào bộ nhớ tạm."),
        Toast.LENGTH_SHORT,
    ).show()
}

internal fun copyCrashLog(context: Context, log: String): Boolean =
    copyToClipboard(context, trNow("Crash log", "Nhật ký lỗi"), log)

internal object CrashLog {
    private const val FILE_NAME = "last-crash.txt"
    private val installed = AtomicBoolean(false)

    fun install(context: Context) {
        if (!installed.compareAndSet(false, true)) return
        val appContext = context.applicationContext ?: context
        val file = File(appContext.filesDir, FILE_NAME)
        val previous = Thread.getDefaultUncaughtExceptionHandler()
        Thread.setDefaultUncaughtExceptionHandler { thread, throwable ->
            runCatching {
                val report = formatCrashReport(
                    threadName = thread.name.orEmpty(),
                    throwable = throwable,
                    versionName = BuildConfig.VERSION_NAME,
                    versionCode = BuildConfig.VERSION_CODE.toLong(),
                    timestampMs = System.currentTimeMillis(),
                )
                writeCrashFile(file, report)
            }
            previous?.uncaughtException(thread, throwable)
        }
    }

    fun read(context: Context): String? =
        readCrashFile(File((context.applicationContext ?: context).filesDir, FILE_NAME))

    fun clear(context: Context) =
        clearCrashFile(File((context.applicationContext ?: context).filesDir, FILE_NAME))
}

@Composable
internal fun CrashLogDialog(
    log: String,
    onCopy: () -> Boolean,
    onClear: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val context = LocalContext.current
    var copied by remember(log) { mutableStateOf(false) }
    ModexAlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(tr("Last crash log", "Nhật ký lỗi gần nhất")) },
        text = {
            Surface(
                color = palette.crust,
                shape = RoundedCornerShape(8.dp),
                border = BorderStroke(1.dp, palette.surface),
                modifier = Modifier.fillMaxWidth().heightIn(max = 360.dp),
            ) {
                SelectionContainer {
                    Text(
                        text = log,
                        fontFamily = FontFamily.Monospace,
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.text,
                        modifier = Modifier
                            .fillMaxWidth()
                            .verticalScroll(rememberScrollState())
                            .padding(10.dp),
                    )
                }
            }
        },
        confirmButton = {
            TextButton(onClick = { if (onCopy()) copied = true else notifyCopyFailed(context) }) {
                Text(if (copied) tr("Copied", "Đã sao chép") else tr("Copy", "Sao chép"), color = palette.accent)
            }
        },
        dismissButton = {
            Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                TextButton(onClick = onClear) { Text(tr("Clear", "Xóa"), color = palette.danger) }
                TextButton(onClick = onDismiss) { Text(tr("Close", "Đóng"), color = palette.subtext) }
            }
        },
    )
}
