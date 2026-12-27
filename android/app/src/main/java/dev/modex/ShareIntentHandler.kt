package dev.modex

import android.content.Intent
import android.net.Uri
import android.os.Build
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue

internal const val MAX_SHARED_TEXT_CHARS = 32_000
internal const val MAX_SHARED_URIS = 8
internal const val ACTION_SEND_WIRE = "android.intent.action.SEND"
internal const val ACTION_SEND_MULTIPLE_WIRE = "android.intent.action.SEND_MULTIPLE"

internal data class PendingSharePayload(
    val text: String = "",
    val uris: List<Uri> = emptyList(),
)

internal data class ParsedShareStrings(
    val text: String = "",
    val uriStrings: List<String> = emptyList(),
)

/**
 * Process-scoped holder for incoming Android share intents so `ConnectionService.kt`
 * (which hosts `ModexApplication`) remains untouched when coordinating parallel changes.
 */
internal object ModexShareQueue {
    var pendingSharePayload by mutableStateOf<PendingSharePayload?>(null)
}

internal fun isSafeSharedContentUriScheme(scheme: String?): Boolean =
    scheme != null && scheme.equals("content", ignoreCase = true)

internal fun isSafeSharedContentUriString(rawUri: String?): Boolean {
    val trimmed = rawUri?.trim().orEmpty()
    if (trimmed.isEmpty() || trimmed.any { it.isISOControl() }) return false
    val schemeEnd = trimmed.indexOf("://")
    if (schemeEnd <= 0) return false
    val scheme = trimmed.substring(0, schemeEnd)
    if (!isSafeSharedContentUriScheme(scheme)) return false
    val afterScheme = trimmed.substring(schemeEnd + 3)
    val authority = afterScheme.substringBefore('/').substringBefore('?').substringBefore('#')
    return authority.isNotBlank() && authority.none { it.isWhitespace() }
}

internal fun isSafeSharedContentUri(uri: Uri?): Boolean =
    uri != null &&
        isSafeSharedContentUriScheme(uri.scheme) &&
        !uri.authority.isNullOrBlank()

internal fun combineSharedText(
    subject: String?,
    text: String?,
    maxChars: Int = MAX_SHARED_TEXT_CHARS,
): String {
    val cleanSubject = subject?.trim().orEmpty()
    val cleanText = text?.trim().orEmpty()
    val merged = when {
        cleanSubject.isNotEmpty() && cleanText.isNotEmpty() -> {
            if (cleanText.startsWith(cleanSubject)) cleanText else "$cleanSubject\n$cleanText"
        }
        cleanSubject.isNotEmpty() -> cleanSubject
        else -> cleanText
    }
    return merged.trim().take(maxChars.coerceAtLeast(0))
}

internal fun filterSafeSharedUriStrings(
    rawUris: List<String?>,
    maxUris: Int = MAX_SHARED_URIS,
): List<String> = rawUris.asSequence()
    .mapNotNull { it?.trim()?.takeIf(::isSafeSharedContentUriString) }
    .distinct()
    .take(maxUris.coerceAtLeast(0))
    .toList()

internal fun parseSharePayloadStrings(
    action: String?,
    subject: String?,
    text: String?,
    uriStrings: List<String?>,
): ParsedShareStrings? {
    if (action != ACTION_SEND_WIRE && action != ACTION_SEND_MULTIPLE_WIRE) return null
    val effectiveSubject = if (action == ACTION_SEND_WIRE) subject else null
    val combinedText = combineSharedText(effectiveSubject, text)
    val safeUris = filterSafeSharedUriStrings(uriStrings)
    if (combinedText.isBlank() && safeUris.isEmpty()) return null
    return ParsedShareStrings(text = combinedText, uriStrings = safeUris)
}

internal fun parseShareIntent(intent: Intent?): PendingSharePayload? {
    if (intent == null) return null
    val action = intent.action ?: return null
    if (action != Intent.ACTION_SEND && action != Intent.ACTION_SEND_MULTIPLE) return null

    val rawText = intent.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString()
        ?: intent.getStringExtra(Intent.EXTRA_TEXT)
    val rawSubject = if (action == Intent.ACTION_SEND) {
        intent.getCharSequenceExtra(Intent.EXTRA_SUBJECT)?.toString()
            ?: intent.getStringExtra(Intent.EXTRA_SUBJECT)
    } else {
        null
    }
    val rawUris: List<Uri?> = when (action) {
        Intent.ACTION_SEND -> listOf(readSingleStreamUri(intent))
        Intent.ACTION_SEND_MULTIPLE -> readMultipleStreamUris(intent)
        else -> emptyList()
    }
    val safeUris = rawUris.asSequence()
        .filterNotNull()
        .filter(::isSafeSharedContentUri)
        .distinctBy { it.toString() }
        .take(MAX_SHARED_URIS)
        .toList()
    val combinedText = combineSharedText(rawSubject, rawText)
    if (combinedText.isBlank() && safeUris.isEmpty()) return null
    return PendingSharePayload(text = combinedText, uris = safeUris)
}

private fun readSingleStreamUri(intent: Intent): Uri? =
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
        intent.getParcelableExtra(Intent.EXTRA_STREAM, Uri::class.java)
    } else {
        @Suppress("DEPRECATION")
        intent.getParcelableExtra(Intent.EXTRA_STREAM)
    }

private fun readMultipleStreamUris(intent: Intent): List<Uri?> =
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
        intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM, Uri::class.java).orEmpty()
    } else {
        @Suppress("DEPRECATION")
        intent.getParcelableArrayListExtra<Uri>(Intent.EXTRA_STREAM).orEmpty()
    }

internal fun mergeSharedTextIntoDraft(currentDraft: String, sharedText: String): String {
    val incoming = sharedText.trim()
    if (incoming.isEmpty()) return currentDraft
    val existing = currentDraft.trimEnd()
    return if (existing.isBlank()) incoming else "$existing\n\n$incoming"
}
