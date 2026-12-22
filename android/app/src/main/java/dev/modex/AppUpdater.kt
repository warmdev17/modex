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
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.isActive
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
    val versionCodeUrl: String = "",
    val versionCode: Long? = null,
)

internal fun parseAndroidVersionCode(raw: String): Long? =
    raw.trim().toLongOrNull()?.takeIf { it > 0L }

internal fun pruneInstalledUpdateApks(
    updatesDir: File,
    installedVersionName: String,
    installedVersionCode: Long,
    keepFileName: String = "",
): Int {
    if (!updatesDir.isDirectory) return 0
    var deleted = 0
    updatesDir.listFiles().orEmpty().forEach { file ->
        if (!file.isFile) return@forEach
        if (keepFileName.isNotEmpty() && file.name == keepFileName) return@forEach
        val shouldDelete = when {
            file.name.endsWith(".part") -> true
            file.name.startsWith("modex-") && file.name.endsWith(".apk") -> {
                val ver = file.name.removePrefix("modex-").removeSuffix(".apk")
                !isNewerAndroidRelease(installedVersionName, installedVersionCode, "v$ver")
            }
            else -> false
        }
        if (shouldDelete && file.delete()) deleted++
    }
    return deleted
}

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
    val basePre: List<String>,
    val previewPre: List<String>,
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
    val rawPre = if ('-' in withoutBuild) withoutBuild.substringAfter('-') else ""
    val nums = core.split('.')
    if (nums.size != 3) return null
    val maj = nums[0].toIntOrNull() ?: return null
    val min = nums[1].toIntOrNull() ?: return null
    val pat = nums[2].toIntOrNull() ?: return null
    if (maj < 0 || min < 0 || pat < 0) return null
    val (basePre, previewPre) = when {
        rawPre.isEmpty() -> emptyList<String>() to emptyList()
        rawPre.equals("preview", ignoreCase = true) ||
            rawPre.startsWith("preview.", ignoreCase = true) ||
            rawPre.startsWith("preview-", ignoreCase = true) -> emptyList<String>() to rawPre.split('.')
        else -> {
            val idx = generateSequence(rawPre.indexOf("-preview", ignoreCase = true).takeIf { it >= 0 }) { prev ->
                rawPre.indexOf("-preview", startIndex = prev + 1, ignoreCase = true).takeIf { it >= 0 }
            }.firstOrNull { pos ->
                val end = pos + "-preview".length
                end == rawPre.length || rawPre[end] == '.' || rawPre[end] == '-'
            }
            if (idx != null) {
                rawPre.substring(0, idx).split('.') to rawPre.substring(idx + 1).split('.')
            } else {
                rawPre.split('.') to emptyList()
            }
        }
    }
    return ParsedModexSemver(maj, min, pat, basePre, previewPre)
}

private fun compareSemverIdentifiers(a: List<String>, b: List<String>): Int {
    if (a.isEmpty() && b.isEmpty()) return 0
    if (a.isEmpty()) return 1
    if (b.isEmpty()) return -1
    val n = minOf(a.size, b.size)
    for (i in 0 until n) {
        val ai = a[i]
        val bi = b[i]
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
    return a.size.compareTo(b.size)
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
    val baseCmp = compareSemverIdentifiers(pa.basePre, pb.basePre)
    if (baseCmp != 0) return baseCmp
    return compareSemverIdentifiers(pa.previewPre, pb.previewPre)
}

internal fun isNewerAndroidRelease(
    installedVersionName: String,
    installedVersionCode: Long,
    candidateTag: String,
    candidateVersionCode: Long? = null,
): Boolean {
    val candidate = extractModexVersionTag(candidateTag)
    if (candidate.isEmpty()) return false
    if (candidateVersionCode != null && installedVersionCode > 1L && candidateVersionCode < installedVersionCode) {
        return false
    }
    val installedTag = extractModexVersionTag(installedVersionName)
    // Unsigned local Gradle debug defaults to versionName="0.1.0" and versionCode=1; treat as dev build.
    val isLocalDebugDefault = installedVersionCode <= 1L && !installedVersionName.contains('-')
    if (installedTag.isEmpty() || isLocalDebugDefault) return true
    val versionCmp = compareModexVersions(candidate, installedTag)
    if (versionCmp > 0) return true
    if (versionCmp == 0 && candidateVersionCode != null && installedVersionCode > 0L) {
        return candidateVersionCode > installedVersionCode
    }
    return false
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
        var versionCodeAsset = ""
        for (j in 0 until assets.length()) {
            val a = assets.optJSONObject(j) ?: continue
            val name = a.optCleanString("name")
            when {
                name == wantApk -> apkSize = a.optLong("size", 0L).coerceAtLeast(0L)
                name == "checksums.txt" -> checksumAsset = name
                name == "SHA256SUMS.txt" && checksumAsset.isEmpty() -> checksumAsset = name
                name == "android-version-code.txt" -> versionCodeAsset = name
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
            releaseNotes = cleanInlineReleaseText(rel.optCleanString("body"), 800),
            apkAssetName = wantApk,
            apkSizeBytes = apkSize,
            apkDownloadUrl = "$cleanBase/$tag/$wantApk",
            checksumUrl = "$cleanBase/$tag/$checksumAsset",
            versionCodeUrl = if (versionCodeAsset.isNotEmpty()) "$cleanBase/$tag/$versionCodeAsset" else "",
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

internal fun computeFileSha256(file: File, isCancelled: () -> Boolean = { false }): String {
    val digest = MessageDigest.getInstance("SHA-256")
    val buf = ByteArray(16 * 1024)
    file.inputStream().use { input ->
        while (true) {
            if (isCancelled()) throw CancellationException()
            val n = input.read(buf)
            if (n <= 0) break
            digest.update(buf, 0, n)
        }
    }
    return digest.digest().joinToString("") { "%02x".format(it) }
}

internal fun openHttpsConnectionFollowingRedirects(
    rawUrl: String,
    accept: String,
    isCancelled: () -> Boolean = { false },
    onConnection: (HttpURLConnection?) -> Unit = {},
    openConnection: (URL) -> HttpURLConnection = { it.openConnection() as HttpURLConnection },
): HttpURLConnection {
    var current = rawUrl.trim()
    repeat(MAX_HTTPS_REDIRECTS + 1) { hop ->
        if (isCancelled()) throw CancellationException()
        if (!current.startsWith("https://", ignoreCase = true)) {
            throw SecurityException("Refusing non-HTTPS update URL: $current")
        }
        val url = URL(current)
        val conn = openConnection(url).apply {
            instanceFollowRedirects = false
            connectTimeout = 15_000
            readTimeout = 20_000
            setRequestProperty("User-Agent", "modex-android-updater")
            if (accept.isNotEmpty() && hop == 0) {
                setRequestProperty("Accept", accept)
            }
        }
        onConnection(conn)
        val code = try {
            conn.responseCode
        } catch (err: IOException) {
            onConnection(null)
            runCatching { conn.disconnect() }
            if (isCancelled()) throw CancellationException()
            throw err
        }
        if (isCancelled()) {
            onConnection(null)
            runCatching { conn.disconnect() }
            throw CancellationException()
        }
        if (code in 300..399) {
            val loc = conn.getHeaderField("Location").orEmpty().trim()
            onConnection(null)
            runCatching { conn.disconnect() }
            if (loc.isEmpty()) throw IOException("Empty redirect location")
            current = URL(url, loc).toString()
            return@repeat
        }
        if (code !in 200..299) {
            onConnection(null)
            runCatching { conn.disconnect() }
            throw IOException("HTTP $code")
        }
        return conn
    }
    throw IOException("Too many redirects")
}

internal fun openHttpsBytes(
    rawUrl: String,
    accept: String,
    maxBytes: Int,
    isCancelled: () -> Boolean = { false },
    onConnection: (HttpURLConnection?) -> Unit = {},
    openConnection: (URL) -> HttpURLConnection = { it.openConnection() as HttpURLConnection },
): ByteArray {
    val conn = openHttpsConnectionFollowingRedirects(rawUrl, accept, isCancelled, onConnection, openConnection)
    try {
        val out = java.io.ByteArrayOutputStream()
        val buf = ByteArray(8192)
        var total = 0
        conn.inputStream.use { input ->
            while (true) {
                if (isCancelled()) throw CancellationException()
                val n = try {
                    input.read(buf)
                } catch (err: IOException) {
                    if (isCancelled()) throw CancellationException()
                    throw err
                }
                if (n < 0) break
                total += n
                if (total > maxBytes) throw IOException("Response exceeds size budget")
                out.write(buf, 0, n)
            }
        }
        if (isCancelled()) throw CancellationException()
        return out.toByteArray()
    } finally {
        onConnection(null)
        runCatching { conn.disconnect() }
    }
}

internal fun downloadHttpsToFile(
    rawUrl: String,
    dst: File,
    maxBytes: Int,
    isCancelled: () -> Boolean = { false },
    onConnection: (HttpURLConnection?) -> Unit = {},
    openConnection: (URL) -> HttpURLConnection = { it.openConnection() as HttpURLConnection },
    onProgress: (Long, Long) -> Unit,
) {
    val conn = openHttpsConnectionFollowingRedirects(rawUrl, "", isCancelled, onConnection, openConnection)
    try {
        val contentLength = conn.contentLengthLong
        if (contentLength > maxBytes) throw IOException("APK exceeds maximum size budget")
        val buf = ByteArray(16 * 1024)
        var total = 0L
        var lastReported = 0L
        conn.inputStream.use { input ->
            dst.outputStream().use { out ->
                while (true) {
                    if (isCancelled()) throw CancellationException()
                    val n = try {
                        input.read(buf)
                    } catch (err: IOException) {
                        if (isCancelled()) throw CancellationException()
                        throw err
                    }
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
        if (isCancelled()) throw CancellationException()
        onProgress(total, contentLength)
    } finally {
        onConnection(null)
        runCatching { conn.disconnect() }
    }
}

internal interface AppUpdateHost {
    val cacheDir: File
    fun dispatchState(block: () -> Unit)
    fun readInstalledVersion(): Pair<String, Long>
    fun canRequestPackageInstalls(): Boolean
    fun readLastCheckedAtMs(): Long
    fun writeLastCheckedAtMs(timestampMs: Long)
    fun openConnection(url: URL): HttpURLConnection = url.openConnection() as HttpURLConnection
}

private class AndroidAppUpdateHost(private val appContext: Context) : AppUpdateHost {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val prefs = appContext.getSharedPreferences("modex_app_update", Context.MODE_PRIVATE)

    override val cacheDir: File
        get() = appContext.cacheDir

    override fun dispatchState(block: () -> Unit) {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            block()
        } else {
            mainHandler.post(block)
        }
    }

    override fun readInstalledVersion(): Pair<String, Long> =
        runCatching {
            val info = appContext.packageManager.getPackageInfo(appContext.packageName, 0)
            info.versionName.orEmpty().ifBlank { BuildConfig.VERSION_NAME } to PackageInfoCompat.getLongVersionCode(info)
        }.getOrDefault(BuildConfig.VERSION_NAME to BuildConfig.VERSION_CODE.toLong())

    override fun canRequestPackageInstalls(): Boolean =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            appContext.packageManager.canRequestPackageInstalls()
        } else {
            true
        }

    override fun readLastCheckedAtMs(): Long = prefs.getLong("last_checked_at_ms", 0L)

    override fun writeLastCheckedAtMs(timestampMs: Long) {
        prefs.edit().putLong("last_checked_at_ms", timestampMs).apply()
    }
}

internal class AppUpdateManager internal constructor(
    private val appContext: Context?,
    private val host: AppUpdateHost,
) {
    constructor(context: Context) : this(context.applicationContext, AndroidAppUpdateHost(context.applicationContext))

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val downloadSeq = AtomicLong(0L)
    @Volatile private var activeDownloadToken = 0L
    @Volatile private var activeDownloadConn: HttpURLConnection? = null
    private var checkJob: Job? = null
    private var downloadJob: Job? = null
    @Volatile private var pendingInstallAfterGrant = false

    var state by mutableStateOf(initialState())
        private set

    private fun initialState(): AppUpdateUiState {
        val (verName, verCode) = host.readInstalledVersion()
        return AppUpdateUiState(installedVersion = verName, installedVersionCode = verCode)
    }

    private fun postState(transform: (AppUpdateUiState) -> AppUpdateUiState) {
        host.dispatchState { state = transform(state) }
    }

    fun checkForUpdates(force: Boolean = false) {
        val (verName, verCode) = host.readInstalledVersion()
        val now = System.currentTimeMillis()
        val lastCheckedAt = host.readLastCheckedAtMs()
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
                val raw = openHttpsBytes(
                    rawUrl = MODEX_GITHUB_RELEASES_API,
                    accept = "application/vnd.github+json",
                    maxBytes = MAX_RELEASES_JSON_BYTES,
                    isCancelled = { !isActive },
                    openConnection = host::openConnection,
                )
                val latest = parseLatestAndroidRelease(raw.toString(Charsets.UTF_8))
                host.writeLastCheckedAtMs(System.currentTimeMillis())
                if (!isActive) return@launch
                if (latest == null) {
                    postState { cur ->
                        if (cur.phase == AppUpdatePhase.DOWNLOADING || cur.phase == AppUpdatePhase.VERIFYING) cur
                        else cur.copy(
                            phase = AppUpdatePhase.UP_TO_DATE,
                            release = null,
                            error = "",
                        )
                    }
                    return@launch
                }
                val fetchedCode = if (latest.versionCodeUrl.isNotEmpty()) {
                    try {
                        val codeRaw = openHttpsBytes(
                            rawUrl = latest.versionCodeUrl,
                            accept = "text/plain",
                            maxBytes = 64,
                            isCancelled = { !isActive },
                            openConnection = host::openConnection,
                        ).toString(Charsets.UTF_8)
                        parseAndroidVersionCode(codeRaw)
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (_: Exception) {
                        null
                    }
                } else {
                    null
                }
                val resolvedLatest = latest.copy(versionCode = fetchedCode)
                if (!isActive) return@launch
                val hasUpdate = isNewerAndroidRelease(verName, verCode, resolvedLatest.tagName, resolvedLatest.versionCode)
                val updatesDir = File(host.cacheDir, APP_UPDATES_DIR)
                if (state.phase != AppUpdatePhase.DOWNLOADING && state.phase != AppUpdatePhase.VERIFYING) {
                    pruneInstalledUpdateApks(
                        updatesDir = updatesDir,
                        installedVersionName = verName,
                        installedVersionCode = verCode,
                        keepFileName = if (hasUpdate) resolvedLatest.apkAssetName else "",
                    )
                }
                val readyApk = File(updatesDir, resolvedLatest.apkAssetName)
                val readyApkFileExists = readyApk.isFile
                val canInstall = if (hasUpdate && readyApkFileExists) host.canRequestPackageInstalls() else false
                if (!isActive) return@launch
                postState { cur ->
                    if (cur.phase == AppUpdatePhase.DOWNLOADING || cur.phase == AppUpdatePhase.VERIFYING) {
                        return@postState cur
                    }
                    val alreadyDownloaded = hasUpdate &&
                        readyApkFileExists &&
                        cur.downloadedFilePath == readyApk.absolutePath &&
                        cur.verifiedSha256.length == 64
                    val nextPhase = when {
                        !hasUpdate -> AppUpdatePhase.UP_TO_DATE
                        alreadyDownloaded -> {
                            if (canInstall) AppUpdatePhase.READY_TO_INSTALL else AppUpdatePhase.PERMISSION_REQUIRED
                        }
                        else -> AppUpdatePhase.AVAILABLE
                    }
                    cur.copy(
                        installedVersion = verName,
                        installedVersionCode = verCode,
                        phase = nextPhase,
                        release = resolvedLatest,
                        downloadedFilePath = if (alreadyDownloaded) readyApk.absolutePath else "",
                        verifiedSha256 = if (alreadyDownloaded) cur.verifiedSha256 else "",
                        downloadedBytes = 0L,
                        totalBytes = resolvedLatest.apkSizeBytes,
                        error = "",
                    )
                }
            } catch (_: CancellationException) {
            } catch (err: Exception) {
                if (!isActive) return@launch
                postState { cur ->
                    if (cur.phase == AppUpdatePhase.DOWNLOADING || cur.phase == AppUpdatePhase.VERIFYING) cur
                    else cur.copy(
                        phase = AppUpdatePhase.ERROR,
                        error = cleanError(err.message, "Could not check for Modex updates."),
                    )
                }
            }
        }
    }

    @Synchronized
    fun downloadAndVerifyUpdate() {
        val rel = state.release ?: return
        if (downloadJob?.isActive == true) return
        checkJob?.cancel()
        checkJob = null
        val previousJob = downloadJob
        val token = downloadSeq.incrementAndGet()
        activeDownloadToken = token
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
            previousJob?.cancelAndJoin()
            if (activeDownloadToken != token) throw CancellationException()
            val isStillActive = { isActive && activeDownloadToken == token }
            val updatesDir = File(host.cacheDir, APP_UPDATES_DIR).apply { mkdirs() }
            val partFile = File(updatesDir, "${rel.apkAssetName}.part")
            val finalFile = File(updatesDir, rel.apkAssetName)
            try {
                // Clean older APKs first so cache remains bounded.
                updatesDir.listFiles()?.forEach { f ->
                    if (f.name != finalFile.name) f.delete()
                }
                val checksumRaw = openHttpsBytes(
                    rawUrl = rel.checksumUrl,
                    accept = "",
                    maxBytes = MAX_CHECKSUM_BYTES,
                    isCancelled = { !isStillActive() },
                    onConnection = { conn ->
                        if (activeDownloadToken == token) {
                            activeDownloadConn = conn
                        } else if (conn != null) {
                            runCatching { conn.disconnect() }
                        }
                    },
                    openConnection = host::openConnection,
                ).toString(Charsets.UTF_8)
                val expectedSha256 = parseChecksumForAsset(checksumRaw, rel.apkAssetName)

                downloadHttpsToFile(
                    rawUrl = rel.apkDownloadUrl,
                    dst = partFile,
                    maxBytes = MAX_APK_BYTES,
                    isCancelled = { !isStillActive() },
                    onConnection = { conn ->
                        if (activeDownloadToken == token) {
                            activeDownloadConn = conn
                        } else if (conn != null) {
                            runCatching { conn.disconnect() }
                        }
                    },
                    openConnection = host::openConnection,
                ) { done, total ->
                    if (!isStillActive()) return@downloadHttpsToFile
                    postState { cur ->
                        if (activeDownloadToken == token && cur.phase == AppUpdatePhase.DOWNLOADING) {
                            cur.copy(downloadedBytes = done, totalBytes = if (total > 0L) total else rel.apkSizeBytes)
                        } else {
                            cur
                        }
                    }
                }
                if (!isStillActive()) throw CancellationException()
                postState { cur ->
                    if (activeDownloadToken == token) cur.copy(phase = AppUpdatePhase.VERIFYING) else cur
                }
                val actualSha256 = computeFileSha256(partFile) { !isStillActive() }
                if (!actualSha256.equals(expectedSha256, ignoreCase = true)) {
                    partFile.delete()
                    throw SecurityException("Downloaded APK checksum mismatch; update discarded.")
                }
                if (!isStillActive()) throw CancellationException()
                if (finalFile.exists()) finalFile.delete()
                if (!partFile.renameTo(finalFile)) {
                    partFile.copyTo(finalFile, overwrite = true)
                    partFile.delete()
                }
                val nextPhase = if (host.canRequestPackageInstalls()) {
                    AppUpdatePhase.READY_TO_INSTALL
                } else {
                    AppUpdatePhase.PERMISSION_REQUIRED
                }
                postState { cur ->
                    if (activeDownloadToken == token) {
                        cur.copy(
                            phase = nextPhase,
                            verifiedSha256 = expectedSha256,
                            downloadedFilePath = finalFile.absolutePath,
                            error = "",
                        )
                    } else {
                        cur
                    }
                }
            } catch (_: CancellationException) {
                partFile.delete()
                postState { cur ->
                    if (activeDownloadToken == token) {
                        cur.copy(
                            phase = if (cur.release != null) AppUpdatePhase.AVAILABLE else AppUpdatePhase.IDLE,
                            downloadedBytes = 0L,
                            error = "",
                        )
                    } else {
                        cur
                    }
                }
            } catch (err: Exception) {
                partFile.delete()
                if (isStillActive()) {
                    postState { cur ->
                        if (activeDownloadToken == token) {
                            cur.copy(
                                phase = AppUpdatePhase.ERROR,
                                downloadedBytes = 0L,
                                verifiedSha256 = "",
                                downloadedFilePath = "",
                                error = cleanError(err.message, "Failed to download or verify APK update."),
                            )
                        } else {
                            cur
                        }
                    }
                }
            } finally {
                if (activeDownloadToken == token) {
                    activeDownloadConn = null
                }
            }
        }
    }

    @Synchronized
    fun cancelDownload() {
        val job = downloadJob
        val conn = activeDownloadConn
        activeDownloadToken = 0L
        activeDownloadConn = null
        job?.cancel()
        if (conn != null) {
            scope.launch { runCatching { conn.disconnect() } }
        }
        postState { cur ->
            if (cur.phase == AppUpdatePhase.DOWNLOADING || cur.phase == AppUpdatePhase.VERIFYING) {
                cur.copy(
                    phase = if (cur.release != null) AppUpdatePhase.AVAILABLE else AppUpdatePhase.IDLE,
                    downloadedBytes = 0L,
                    error = "",
                )
            } else {
                cur
            }
        }
    }

    fun installDownloadedUpdate(activityContext: Context) {
        val ctx = appContext ?: return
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
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !ctx.packageManager.canRequestPackageInstalls()) {
            pendingInstallAfterGrant = true
            postState { it.copy(phase = AppUpdatePhase.PERMISSION_REQUIRED, error = "") }
            val permIntent = Intent(
                Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                Uri.parse("package:${ctx.packageName}"),
            ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            runCatching { activityContext.startActivity(permIntent) }.onFailure { err ->
                postState { it.copy(phase = AppUpdatePhase.ERROR, error = cleanError(err.message, "Could not open install permission settings.")) }
            }
            return
        }
        pendingInstallAfterGrant = false
        val uri = FileProvider.getUriForFile(ctx, "${ctx.packageName}.attachments", apkFile)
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
        val granted = host.canRequestPackageInstalls()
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

    internal suspend fun awaitIdleForTest() {
        checkJob?.join()
        downloadJob?.join()
    }

    private fun cleanError(raw: String?, fallback: String): String =
        raw.orEmpty()
            .lineSequence()
            .map { it.filterNot(Char::isISOControl).trim() }
            .firstOrNull { it.isNotEmpty() }
            ?.take(160)
            ?: fallback
}
