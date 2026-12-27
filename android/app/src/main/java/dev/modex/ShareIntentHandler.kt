package dev.modex

import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ProviderInfo
import android.net.Uri
import android.os.Build
import android.os.Process
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue

internal const val MAX_SHARED_TEXT_CHARS = 32_000
internal const val MAX_SHARED_URIS = 8
internal const val MAX_SHARE_PAYLOAD_AGE_MS = 15 * 60 * 1000L
internal const val ACTION_SEND_WIRE = "android.intent.action.SEND"
internal const val ACTION_SEND_MULTIPLE_WIRE = "android.intent.action.SEND_MULTIPLE"

internal data class PendingSharePayload(
    val text: String = "",
    val uris: List<Uri> = emptyList(),
    val receivedAtMs: Long = System.currentTimeMillis(),
) {
    fun isExpired(nowMs: Long = System.currentTimeMillis()): Boolean =
        nowMs - receivedAtMs > MAX_SHARE_PAYLOAD_AGE_MS
}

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

internal fun isOwnAppContentAuthority(authority: String?, appPackageName: String): Boolean {
    val cleanAuth = authority?.trim()?.lowercase().orEmpty()
    val cleanPkg = appPackageName.trim().lowercase()
    if (cleanAuth.isEmpty() || cleanPkg.isEmpty()) return false
    return cleanAuth == cleanPkg || cleanAuth == "$cleanPkg.attachments"
}

private fun extractAuthorityFromUriString(trimmed: String): String {
    val schemeEnd = trimmed.indexOf("://")
    if (schemeEnd <= 0) return ""
    val afterScheme = trimmed.substring(schemeEnd + 3)
    return afterScheme.substringBefore('/').substringBefore('?').substringBefore('#')
}

internal fun isSafeSharedContentUriString(rawUri: String?): Boolean {
    val trimmed = rawUri?.trim().orEmpty()
    if (trimmed.isEmpty() || trimmed.any { it.isISOControl() }) return false
    val schemeEnd = trimmed.indexOf("://")
    if (schemeEnd <= 0) return false
    val scheme = trimmed.substring(0, schemeEnd)
    if (!isSafeSharedContentUriScheme(scheme)) return false
    val authority = extractAuthorityFromUriString(trimmed)
    return authority.isNotBlank() &&
        !authority.contains('@') &&
        authority.none { it.isWhitespace() }
}

internal fun isSafeSharedContentUri(uri: Uri?): Boolean {
    if (uri == null || !isSafeSharedContentUriScheme(uri.scheme)) return false
    if (uri.userInfo != null) return false
    val authority = uri.authority ?: return false
    return authority.isNotBlank() &&
        !authority.contains('@') &&
        authority.none { it.isWhitespace() || it.isISOControl() }
}

private fun resolveContentProviderCompat(pm: PackageManager, authority: String): ProviderInfo? =
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
        pm.resolveContentProvider(authority, PackageManager.ComponentInfoFlags.of(0))
    } else {
        @Suppress("DEPRECATION")
        pm.resolveContentProvider(authority, 0)
    }

internal fun isSafeExternalSharedUri(uri: Uri?, context: Context, intent: Intent?): Boolean {
    if (!isSafeSharedContentUri(uri)) return false
    val validUri = uri ?: return false
    val authority = validUri.authority.orEmpty()
    if (isOwnAppContentAuthority(authority, context.packageName)) return false
    val provider = runCatching { resolveContentProviderCompat(context.packageManager, authority) }.getOrNull()
    if (provider?.packageName == context.packageName) return false
    val hasIntentGrant = ((intent?.flags ?: 0) and Intent.FLAG_GRANT_READ_URI_PERMISSION) != 0
    val hasUriPerm = runCatching {
        context.checkUriPermission(
            validUri,
            Process.myPid(),
            Process.myUid(),
            Intent.FLAG_GRANT_READ_URI_PERMISSION,
        ) == PackageManager.PERMISSION_GRANTED
    }.getOrDefault(false)
    return hasIntentGrant || hasUriPerm
}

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

internal fun filterSafeSharedUriStringsForPackage(
    rawUris: List<String?>,
    ownPackageName: String,
    maxUris: Int = MAX_SHARED_URIS,
): List<String> = rawUris.asSequence()
    .mapNotNull { it?.trim()?.takeIf(::isSafeSharedContentUriString) }
    .filterNot { isOwnAppContentAuthority(extractAuthorityFromUriString(it), ownPackageName) }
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

internal fun parseShareIntent(intent: Intent?, context: Context): PendingSharePayload? {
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
        .filter { isSafeExternalSharedUri(it, context, intent) }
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
