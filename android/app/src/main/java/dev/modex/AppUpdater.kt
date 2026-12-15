package dev.modex

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.core.content.FileProvider
import androidx.core.content.pm.PackageInfoCompat
import java.io.File
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.Locale
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import org.json.JSONArray
import org.json.JSONObject

internal const val MODEX_GITHUB_RELEASES_API = "https://api.github.com/repos/warmdev17/modex/releases?per_page=20"
internal const val MODEX_GITHUB_DOWNLOAD_BASE = "https://github.com/warmdev17/modex/releases/download"

private const val MAX_RELEASES_JSON_BYTES = 2 * 1024 * 1024
private const val MAX_CHECKSUM_BYTES = 1024 * 1024
private const val MAX_APK_BYTES = 128 * 1024 * 1024
private const val MAX_HTTPS_REDIRECTS = 10
private const val AUTO_CHECK_THROTTLE_MS = 6L * 60L * 60L * 1000L
private const val APP_UPDATES_DIR = "app-updates"
private val VALID_RELEASE_TAG_RE = Regex("^v[0-9]+\\.[0-9]+\\.[0-9]+(?:-[0-9A-Za-z.+-]+)?$")

internal enum class AppUpdatePhase {
    IDLE,
    CHECKING,
    UP_TO_DATE,
    AVAILABLE,
    DOWNLOADING,
    VERIFYING,
    READY_TO_INSTALL,
    PERMISSION_REQUIRED,
    ERROR,
}

internal data class AppReleaseInfo(
    val tagName: String,
    val versionName: String,
    val prerelease: Boolean,
    val htmlUrl: String,
    val publishedAt: String,
    val releaseNotes: String,
    val apkAssetName: String,
    val apkSizeBytes: Long,
    val apkDownloadUrl: String,
    val checksumUrl: String,
)

internal data class AppUpdateUiState(
    val installedVersion: String = "",
    val installedVersionCode: Long = 0L,
    val phase: AppUpdatePhase = AppUpdatePhase.IDLE,
    val release: AppReleaseInfo? = null,
    val downloadedBytes: Long = 0L,
    val totalBytes: Long = 0L,
    val verifiedSha256: String = "",
    val downloadedFilePath: String = "",
    val error: String = "",
)

private data class ParsedModexSemver(
    val major: Int,
    val minor: Int,
    val patch: Int,
    val pre: List<String>,
)

internal fun extractModexVersionTag(raw: String): String {
    var s = raw.trim()
    if (s.isEmpty() || s == "dev" || s == "unknown") return ""
    if (!s.startsWith("v")) s = "v$s"
    return if (VALID_RELEASE_TAG_RE.matches(s)) s else ""
}

private fun parseModexSemver(raw: String): ParsedModexSemver? {
    val clean = extractModexVersionTag(raw).removePrefix("v")
    if (clean.isEmpty()) return null
    val withoutBuild = clean.substringBefore('+')
    val core = withoutBuild.substringBefore('-')
    val prePart = if ('-' in withoutBuild) withoutBuild.substringAfter('-') else ""
    val nums = core.split('.')
    if (nums.size != 3) return null
    val maj = nums[0].toIntOrNull() ?: return null
    val min = nums[1].toIntOrNull() ?: return null
    val pat = nums[2].toIntOrNull() ?: return null
    if (maj < 0 || min < 0 || pat < 0) return null
    val pre = if (prePart.isEmpty()) emptyList() else prePart.split('.')
    return ParsedModexSemver(maj, min, pat, pre)
}

internal fun compareModexVersions(a: String, b: String): Int {
    val pa = parseModexSemver(a)
    val pb = parseModexSemver(b)
    if (pa == null && pb == null) return 0
    if (pa == null) return -1
    if (pb == null) return 1
    if (pa.major != pb.major) return pa.major.compareTo(pb.major)
    if (pa.minor != pb.minor) return pa.minor.compareTo(pb.minor)
    if (pa.patch != pb.patch) return pa.patch.compareTo(pb.patch)
    if (pa.pre.isEmpty() && pb.pre.isEmpty()) return 0
    if (pa.pre.isEmpty()) return 1
    if (pb.pre.isEmpty()) return -1
    val n = minOf(pa.pre.size, pb.pre.size)
    for (i in 0 until n) {
        val ai = pa.pre[i]
        val bi = pb.pre[i]
        val aAllDigits = ai.isNotEmpty() && ai.all { it in '0'..'9' }
        val bAllDigits = bi.isNotEmpty() && bi.all { it in '0'..'9' }
        val cmp = when {
            aAllDigits && bAllDigits -> {
                val an = ai.toLongOrNull()
                val bn = bi.toLongOrNull()
                if (an != null && bn != null) an.compareTo(bn) else ai.compareTo(bi)
            }
            aAllDigits -> -1
            bAllDigits -> 1
            else -> ai.compareTo(bi)
        }
        if (cmp != 0) return cmp
    }
    return pa.pre.size.compareTo(pb.pre.size)
}

internal fun isNewerAndroidRelease(
    installedVersionName: String,
    installedVersionCode: Long,
    candidateTag: String,
): Boolean {
    val candidate = extractModexVersionTag(candidateTag)
    if (candidate.isEmpty()) return false
    val installedTag = extractModexVersionTag(installedVersionName)
    // Unsigned local Gradle debug defaults to versionName="0.1.0" and versionCode=1; treat as dev build.
    val isLocalDebugDefault = installedVersionCode <= 1L && !installedVersionName.contains('-')
    if (installedTag.isEmpty() || isLocalDebugDefault) return true
    return compareModexVersions(candidate, installedTag) > 0
}

private fun cleanInlineReleaseText(raw: String, maxChars: Int): String =
    raw.replace(Regex("[\\r\\t\\u0000-\\u0009\\u000B-\\u001F\\u007F]+"), " ")
        .trim()
        .take(maxChars)

internal fun parseLatestAndroidRelease(
    rawJson: String,
    downloadBase: String = MODEX_GITHUB_DOWNLOAD_BASE,
): AppReleaseInfo? {
    val cleanBase = downloadBase.trim().trimEnd('/')
    if (!cleanBase.startsWith("https://", ignoreCase = true)) return null
    val arr = JSONArray(rawJson)
    var best: AppReleaseInfo? = null
    for (i in 0 until arr.length()) {
        val rel = arr.optJSONObject(i) ?: continue
        if (rel.optBoolean("draft", false)) continue
        val tag = rel.optCleanString("tag_name")
        if (!VALID_RELEASE_TAG_RE.matches(tag)) continue
        val ver = tag.removePrefix("v")
        val wantApk = "modex-$ver.apk"
        val assets = rel.optJSONArray("assets") ?: continue
        var apkSize = -1L
        var checksumAsset = ""
        for (j in 0 until assets.length()) {
            val a = assets.optJSONObject(j) ?: continue
            val name = a.optCleanString("name")
            when {
                name == wantApk -> apkSize = a.optLong("size", 0L).coerceAtLeast(0L)
                name == "checksums.txt" -> checksumAsset = name
                name == "SHA256SUMS.txt" && checksumAsset.isEmpty() -> checksumAsset = name
            }
        }
        if (apkSize < 0L || checksumAsset.isEmpty()) continue
        if (best != null && compareModexVersions(tag, best.tagName) <= 0) continue

        val rawHtml = rel.optCleanString("html_url")
        val htmlUrl = if (rawHtml.startsWith("https://", ignoreCase = true)) {
            rawHtml
        } else {
            "https://github.com/warmdev17/modex/releases/tag/$tag"
        }
        best = AppReleaseInfo(
            tagName = tag,
            versionName = ver,
            prerelease = rel.optBoolean("prerelease", tag.contains('-')),
            htmlUrl = htmlUrl,
            publishedAt = rel.optCleanString("published_at"),
            releaseNotes = cleanInlineReleaseText(rel.optString("body"), 800),
            apkAssetName = wantApk,
            apkSizeBytes = apkSize,
            apkDownloadUrl = "$cleanBase/$tag/$wantApk",
            checksumUrl = "$cleanBase/$tag/$checksumAsset",
        )
    }
    return best
}

internal fun parseChecksumForAsset(checksumsText: String, assetName: String): String {
    val target = assetName.trim()
    require(target.isNotEmpty()) { "Asset name required" }
    val matches = mutableListOf<String>()
    for (line in checksumsText.lineSequence()) {
        val trimmed = line.trim()
        if (trimmed.isEmpty() || trimmed.startsWith("#")) continue
        val parts = trimmed.split(Regex("\\s+"), limit = 2)
        if (parts.size < 2) continue
        val hash = parts[0].trim().lowercase(Locale.ROOT)
        val file = parts[1].trim().removePrefix("*")
        if (file != target) continue
        if (hash.length != 64 || !hash.all { it in '0'..'9' || it in 'a'..'f' }) {
            throw IllegalArgumentException("Invalid SHA-256 entry for $target")
        }
        matches += hash
    }
    if (matches.size != 1) {
        throw IllegalArgumentException("Expected 1 checksum entry for $target, found ${matches.size}")
    }
    return matches[0]
}

internal fun computeFileSha256(file: File): String {
    val digest = MessageDigest.getInstance("SHA-256")
    val buf = ByteArray(16 * 1024)
    file.inputStream().use { input ->
        while (true) {
            val n = input.read(buf)
            if (n <= 0) break
            digest.update(buf, 0, n)
        }
    }
    return digest.digest().joinToString("") { "%02x".format(it) }
}

internal class AppUpdateManager(private val context: Context) {
    private val appContext = context.applicationContext
    private val mainHandler = Handler(Looper.getMainLooper())
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val prefs = appContext.getSharedPreferences("modex_app_update", Context.MODE_PRIVATE)
    private var checkJob: Job? = null
    private var downloadJob: Job? = null
    @Volatile private var pendingInstallAfterGrant = false

    var state by mutableStateOf(initialState())
        private set

    private fun initialState(): AppUpdateUiState {
        val (verName, verCode) = readInstalledVersion()
        return AppUpdateUiState(installedVersion = verName, installedVersionCode = verCode)
    }

    private fun readInstalledVersion(): Pair<String, Long> =
        runCatching {
            val info = appContext.packageManager.getPackageInfo(appContext.packageName, 0)
            info.versionName.orEmpty().ifBlank { BuildConfig.VERSION_NAME } to PackageInfoCompat.getLongVersionCode(info)
        }.getOrDefault(BuildConfig.VERSION_NAME to BuildConfig.VERSION_CODE.toLong())

    private fun postState(transform: (AppUpdateUiState) -> AppUpdateUiState) {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            state = transform(state)
        } else {
            mainHandler.post { state = transform(state) }
        }
    }

    private fun canRequestPackageInstalls(): Boolean =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            appContext.packageManager.canRequestPackageInstalls()
        } else {
            true
        }

    fun checkForUpdates(force: Boolean = false) {
        val (verName, verCode) = readInstalledVersion()
        val now = System.currentTimeMillis()
        val lastCheckedAt = prefs.getLong("last_checked_at_ms", 0L)
        if (!force && state.release != null && now - lastCheckedAt < AUTO_CHECK_THROTTLE_MS) {
            return
        }
        if (checkJob?.isActive == true || state.phase == AppUpdatePhase.DOWNLOADING || state.phase == AppUpdatePhase.VERIFYING) {
            return
        }
        postState {
            it.copy(
                installedVersion = verName,
                installedVersionCode = verCode,
                phase = AppUpdatePhase.CHECKING,
                error = "",
            )
        }
        checkJob = scope.launch {
            try {
                val raw = openHttpsBytes(MODEX_GITHUB_RELEASES_API, "application/vnd.github+json", MAX_RELEASES_JSON_BYTES)
                val latest = parseLatestAndroidRelease(raw.toString(Charsets.UTF_8))
                prefs.edit().putLong("last_checked_at_ms", System.currentTimeMillis()).apply()
                if (latest == null) {
                    postState {
                        it.copy(
                            phase = AppUpdatePhase.UP_TO_DATE,
                            release = null,
                            error = "",
                        )
                    }
                    return@launch
                }
                val hasUpdate = isNewerAndroidRelease(verName, verCode, latest.tagName)
                val updatesDir = File(appContext.cacheDir, APP_UPDATES_DIR)
                val readyApk = File(updatesDir, latest.apkAssetName)
                val alreadyDownloaded = hasUpdate &&
                    readyApk.isFile &&
                    state.downloadedFilePath == readyApk.absolutePath &&
                    state.verifiedSha256.length == 64
                val nextPhase = when {
                    !hasUpdate -> AppUpdatePhase.UP_TO_DATE
                    alreadyDownloaded -> {
                        if (canRequestPackageInstalls()) AppUpdatePhase.READY_TO_INSTALL else AppUpdatePhase.PERMISSION_REQUIRED
                    }
                    else -> AppUpdatePhase.AVAILABLE
                }
                postState {
                    it.copy(
                        installedVersion = verName,
                        installedVersionCode = verCode,
                        phase = nextPhase,
                        release = latest,
                        downloadedFilePath = if (alreadyDownloaded) readyApk.absolutePath else "",
                        verifiedSha256 = if (alreadyDownloaded) it.verifiedSha256 else "",
                        downloadedBytes = 0L,
                        totalBytes = latest.apkSizeBytes,
                        error = "",
                    )
                }
            } catch (_: CancellationException) {
            } catch (err: Exception) {
                postState {
                    it.copy(
                        phase = AppUpdatePhase.ERROR,
                        error = cleanError(err.message, "Could not check for Modex updates."),
                    )
                }
            }
        }
    }

    fun downloadAndVerifyUpdate() {
        val rel = state.release ?: return
        if (downloadJob?.isActive == true) return
        postState {
            it.copy(
                phase = AppUpdatePhase.DOWNLOADING,
                downloadedBytes = 0L,
                totalBytes = rel.apkSizeBytes,
                verifiedSha256 = "",
                downloadedFilePath = "",
                error = "",
            )
        }
        downloadJob = scope.launch {
            val updatesDir = File(appContext.cacheDir, APP_UPDATES_DIR).apply { mkdirs() }
            val partFile = File(updatesDir, "${rel.apkAssetName}.part")
            val finalFile = File(updatesDir, rel.apkAssetName)
            try {
                // Clean older APKs first so cache remains bounded.
                updatesDir.listFiles()?.forEach { f ->
                    if (f.name != finalFile.name) f.delete()
                }
                val checksumRaw = openHttpsBytes(rel.checksumUrl, "", MAX_CHECKSUM_BYTES).toString(Charsets.UTF_8)
                val expectedSha256 = parseChecksumForAsset(checksumRaw, rel.apkAssetName)

                downloadHttpsToFile(rel.apkDownloadUrl, partFile, MAX_APK_BYTES) { done, total ->
                    postState { cur ->
                        if (cur.phase == AppUpdatePhase.DOWNLOADING) {
                            cur.copy(downloadedBytes = done, totalBytes = if (total > 0L) total else rel.apkSizeBytes)
                        } else {
                            cur
                        }
                    }
                }
                postState { it.copy(phase = AppUpdatePhase.VERIFYING) }
                val actualSha256 = computeFileSha256(partFile)
                if (!actualSha256.equals(expectedSha256, ignoreCase = true)) {
                    partFile.delete()
                    throw SecurityException("Downloaded APK checksum mismatch; update discarded.")
                }
                if (finalFile.exists()) finalFile.delete()
                if (!partFile.renameTo(finalFile)) {
                    partFile.copyTo(finalFile, overwrite = true)
                    partFile.delete()
                }
                val nextPhase = if (canRequestPackageInstalls()) {
                    AppUpdatePhase.READY_TO_INSTALL
                } else {
                    AppUpdatePhase.PERMISSION_REQUIRED
                }
                postState {
                    it.copy(
                        phase = nextPhase,
                        verifiedSha256 = expectedSha256,
                        downloadedFilePath = finalFile.absolutePath,
                        error = "",
                    )
                }
            } catch (_: CancellationException) {
                partFile.delete()
                postState {
                    it.copy(
                        phase = if (it.release != null) AppUpdatePhase.AVAILABLE else AppUpdatePhase.IDLE,
                        downloadedBytes = 0L,
                        error = "",
                    )
                }
            } catch (err: Exception) {
                partFile.delete()
                postState {
                    it.copy(
                        phase = AppUpdatePhase.ERROR,
                        downloadedBytes = 0L,
                        verifiedSha256 = "",
                        downloadedFilePath = "",
                        error = cleanError(err.message, "Failed to download or verify APK update."),
                    )
                }
            }
        }
    }

    fun cancelDownload() {
        downloadJob?.cancel()
        downloadJob = null
    }

    fun installDownloadedUpdate(activityContext: Context) {
        val filePath = state.downloadedFilePath
        if (filePath.isBlank() || state.verifiedSha256.length != 64) {
            downloadAndVerifyUpdate()
            return
        }
        val apkFile = File(filePath)
        if (!apkFile.isFile) {
            postState {
                it.copy(
                    phase = if (it.release != null) AppUpdatePhase.AVAILABLE else AppUpdatePhase.IDLE,
                    downloadedFilePath = "",
                    verifiedSha256 = "",
                )
            }
            return
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !appContext.packageManager.canRequestPackageInstalls()) {
            pendingInstallAfterGrant = true
            postState { it.copy(phase = AppUpdatePhase.PERMISSION_REQUIRED, error = "") }
            val permIntent = Intent(
                Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                Uri.parse("package:${appContext.packageName}"),
            ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            runCatching { activityContext.startActivity(permIntent) }.onFailure { err ->
                postState { it.copy(phase = AppUpdatePhase.ERROR, error = cleanError(err.message, "Could not open install permission settings.")) }
            }
            return
        }
        pendingInstallAfterGrant = false
        val uri = FileProvider.getUriForFile(appContext, "${appContext.packageName}.attachments", apkFile)
        val installIntent = Intent(Intent.ACTION_VIEW)
            .setDataAndType(uri, "application/vnd.android.package-archive")
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
        runCatching { activityContext.startActivity(installIntent) }.onFailure { err ->
            postState { it.copy(phase = AppUpdatePhase.ERROR, error = cleanError(err.message, "Could not launch Android package installer.")) }
        }
    }

    fun refreshInstallPermission(activityContext: Context? = null) {
        val path = state.downloadedFilePath
        if (path.isBlank() || !File(path).isFile || state.verifiedSha256.length != 64) {
            pendingInstallAfterGrant = false
            return
        }
        val granted = canRequestPackageInstalls()
        if (granted && state.phase == AppUpdatePhase.PERMISSION_REQUIRED) {
            postState { it.copy(phase = AppUpdatePhase.READY_TO_INSTALL, error = "") }
            if (pendingInstallAfterGrant && activityContext != null) {
                pendingInstallAfterGrant = false
                installDownloadedUpdate(activityContext)
            }
        } else if (!granted && state.phase == AppUpdatePhase.READY_TO_INSTALL) {
            postState { it.copy(phase = AppUpdatePhase.PERMISSION_REQUIRED) }
        }
    }

    fun openReleaseInBrowser(activityContext: Context) {
        val url = state.release?.htmlUrl ?: "https://github.com/warmdev17/modex/releases"
        if (!url.startsWith("https://", ignoreCase = true)) return
        runCatching {
            activityContext.startActivity(
                Intent(Intent.ACTION_VIEW, Uri.parse(url)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            )
        }
    }

    private fun openHttpsConnectionFollowingRedirects(rawUrl: String, accept: String): HttpURLConnection {
        var current = rawUrl.trim()
        repeat(MAX_HTTPS_REDIRECTS + 1) { hop ->
            if (!current.startsWith("https://", ignoreCase = true)) {
                throw SecurityException("Refusing non-HTTPS update URL: $current")
            }
            val url = URL(current)
            val conn = (url.openConnection() as HttpURLConnection).apply {
                instanceFollowRedirects = false
                connectTimeout = 15_000
                readTimeout = 20_000
                setRequestProperty("User-Agent", "modex-android-updater")
                if (accept.isNotEmpty() && hop == 0) {
                    setRequestProperty("Accept", accept)
                }
            }
            val code = conn.responseCode
            if (code in 300..399) {
                val loc = conn.getHeaderField("Location").orEmpty().trim()
                conn.disconnect()
                if (loc.isEmpty()) throw IOException("Empty redirect location")
                current = URL(url, loc).toString()
                return@repeat
            }
            if (code !in 200..299) {
                conn.disconnect()
                throw IOException("HTTP $code")
            }
            return conn
        }
        throw IOException("Too many redirects")
    }

    private fun openHttpsBytes(rawUrl: String, accept: String, maxBytes: Int): ByteArray {
        val conn = openHttpsConnectionFollowingRedirects(rawUrl, accept)
        try {
            val out = java.io.ByteArrayOutputStream()
            val buf = ByteArray(8192)
            var total = 0
            conn.inputStream.use { input ->
                while (true) {
                    if (downloadJob?.isActive == false && checkJob?.isActive == false) break
                    val n = input.read(buf)
                    if (n < 0) break
                    total += n
                    if (total > maxBytes) throw IOException("Response exceeds size budget")
                    out.write(buf, 0, n)
                }
            }
            return out.toByteArray()
        } finally {
            conn.disconnect()
        }
    }

    private fun downloadHttpsToFile(
        rawUrl: String,
        dst: File,
        maxBytes: Int,
        onProgress: (Long, Long) -> Unit,
    ) {
        val conn = openHttpsConnectionFollowingRedirects(rawUrl, "")
        try {
            val contentLength = conn.contentLengthLong
            if (contentLength > maxBytes) throw IOException("APK exceeds maximum size budget")
            val buf = ByteArray(16 * 1024)
            var total = 0L
            var lastReported = 0L
            conn.inputStream.use { input ->
                dst.outputStream().use { out ->
                    while (true) {
                        if (downloadJob?.isActive == false) throw CancellationException()
                        val n = input.read(buf)
                        if (n < 0) break
                        total += n
                        if (total > maxBytes) throw IOException("APK exceeds maximum size budget")
                        out.write(buf, 0, n)
                        if (total - lastReported >= 64 * 1024 || (contentLength > 0 && total == contentLength)) {
                            lastReported = total
                            onProgress(total, contentLength)
                        }
                    }
                }
            }
            onProgress(total, contentLength)
        } finally {
            conn.disconnect()
        }
    }

    private fun cleanError(raw: String?, fallback: String): String =
        raw.orEmpty()
            .lineSequence()
            .map { it.filterNot(Char::isISOControl).trim() }
            .firstOrNull { it.isNotEmpty() }
            ?.take(160)
            ?: fallback
}
