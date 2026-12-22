package dev.modex

import java.io.ByteArrayInputStream
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

class AppUpdaterTest {
    @get:Rule
    val tmp = TemporaryFolder()

    @Test
    fun versionComparisonHandlesNumericPrereleasesAndDebugDefault() {
        assertTrue(compareModexVersions("v0.1.0-dev.100", "0.1.0-dev.99") > 0)
        assertTrue(compareModexVersions("v0.1.0", "0.1.0-dev.99") > 0)
        assertEquals(0, compareModexVersions("0.1.0-dev.94", "v0.1.0-dev.94"))

        // Unsigned local debug build defaults (0.1.0, versionCode 1) always allow updating to published release.
        assertTrue(isNewerAndroidRelease("0.1.0", 1L, "v0.1.0-dev.94"))
        // Real installed release version only updates when candidate > installed.
        assertFalse(isNewerAndroidRelease("0.1.0-dev.94", 1004L, "v0.1.0-dev.94"))
        assertTrue(isNewerAndroidRelease("0.1.0-dev.94", 1004L, "v0.1.0-dev.95"))
        // Real signed stable release (versionCode >= 2) stays newer than dev prerelease.
        assertFalse(isNewerAndroidRelease("0.1.0", 2000L, "v0.1.0-dev.95"))

        // Local -preview.* builds sort strictly below the official matching release tag.
        assertTrue(compareModexVersions("v0.1.0-dev.110", "0.1.0-dev.110-preview.1-defaults-autosend") > 0)
        assertTrue(compareModexVersions("v0.1.0-dev.109", "0.1.0-dev.110-preview.1-defaults-autosend") < 0)
        assertTrue(compareModexVersions("v0.1.0-dev.110-preview.2", "0.1.0-dev.110-preview.1") > 0)
        assertTrue(compareModexVersions("v0.1.0-dev.111", "0.1.0-dev.110-preview.1") > 0)
        assertTrue(compareModexVersions("v0.1.0", "0.1.0-preview.1") > 0)
        assertTrue(isNewerAndroidRelease("0.1.0-dev.110-preview.1-defaults-autosend", 1019L, "v0.1.0-dev.110", 1020L))
        assertTrue(isNewerAndroidRelease("0.1.0-dev.110", 1019L, "v0.1.0-dev.110", 1020L))
        assertFalse(isNewerAndroidRelease("0.1.0-dev.110", 1020L, "v0.1.0-dev.110", 1019L))
        assertEquals(1020L, parseAndroidVersionCode(" 1020\n"))
        assertNull(parseAndroidVersionCode("0"))
        assertNull(parseAndroidVersionCode("invalid"))
    }

    @Test
    fun checkForUpdatesDetectsOfficialReleaseFromLocalPreviewBuildAndReadsVersionCode() = runBlocking {
        val cache = tmp.newFolder("cache-preview")
        val releasesJson = """
        [
          {
            "tag_name": "v0.1.0-dev.110",
            "draft": false,
            "prerelease": true,
            "body": "Official v0.1.0-dev.110",
            "assets": [
              {"name": "modex-0.1.0-dev.110.apk", "size": 17000000},
              {"name": "checksums.txt", "size": 1200},
              {"name": "android-version-code.txt", "size": 5}
            ]
          }
        ]
        """.trimIndent().toByteArray()
        val versionCodeBytes = "1020\n".toByteArray()
        val stateLock = Any()
        val host = object : AppUpdateHost {
            override val cacheDir: File = cache
            override fun dispatchState(block: () -> Unit) {
                synchronized(stateLock) { block() }
            }
            override fun readInstalledVersion(): Pair<String, Long> =
                "0.1.0-dev.110-preview.1-defaults-autosend" to 1019L
            override fun canRequestPackageInstalls(): Boolean = true
            override fun readLastCheckedAtMs(): Long = 0L
            override fun writeLastCheckedAtMs(timestampMs: Long) {}
            override fun openConnection(url: URL): HttpURLConnection {
                val urlStr = url.toString()
                return when {
                    urlStr == MODEX_GITHUB_RELEASES_API -> fixedConn(url, releasesJson)
                    urlStr.endsWith("/android-version-code.txt") -> fixedConn(url, versionCodeBytes)
                    else -> throw IOException("unexpected URL $urlStr")
                }
            }
        }
        val manager = AppUpdateManager(null, host)
        manager.checkForUpdates(force = true)
        manager.awaitIdleForTest()
        assertEquals(AppUpdatePhase.AVAILABLE, manager.state.phase)
        assertEquals("v0.1.0-dev.110", manager.state.release?.tagName)
        assertEquals(1020L, manager.state.release?.versionCode)
    }

    @Test
    fun pruneInstalledUpdateApksRemovesStaleAndPartFilesWhileKeepingNewerAndKeepTarget() {
        val updatesDir = tmp.newFolder("app-updates")
        val olderApk = File(updatesDir, "modex-0.1.0-dev.110.apk").apply { writeText("old") }
        val installedApk = File(updatesDir, "modex-0.1.0-dev.111.apk").apply { writeText("cur") }
        val partFile = File(updatesDir, "modex-0.1.0-dev.112.apk.part").apply { writeText("part") }
        val newerApk = File(updatesDir, "modex-0.1.0-dev.112.apk").apply { writeText("new") }
        val keptApk = File(updatesDir, "modex-0.1.0-dev.110-preview.1.apk").apply { writeText("keep") }

        val deleted = pruneInstalledUpdateApks(
            updatesDir = updatesDir,
            installedVersionName = "0.1.0-dev.111",
            installedVersionCode = 1021L,
            keepFileName = keptApk.name,
        )
        assertEquals(3, deleted)
        assertFalse(olderApk.exists())
        assertFalse(installedApk.exists())
        assertFalse(partFile.exists())
        assertTrue(newerApk.exists())
        assertTrue(keptApk.exists())
    }

    @Test
    fun parseLatestAndroidReleaseSkipsDraftsAndSelectsHighestMatchingApk() {
        val json = """
        [
          {
            "tag_name": "v0.1.0-dev.99",
            "draft": true,
            "prerelease": true,
            "assets": [
              {"name": "modex-0.1.0-dev.99.apk", "size": 123},
              {"name": "checksums.txt", "size": 50}
            ]
          },
          {
            "tag_name": "v0.1.0-dev.94",
            "draft": false,
            "prerelease": true,
            "html_url": "https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.94",
            "published_at": "2026-12-15T13:20:00Z",
            "body": "Host storage cleanup & UI",
            "assets": [
              {"name": "modex-0.1.0-dev.94.apk", "size": 15000000},
              {"name": "checksums.txt", "size": 1200}
            ]
          },
          {
            "tag_name": "v0.1.0-dev.95",
            "draft": false,
            "prerelease": true,
            "html_url": "http://insecure.invalid/release",
            "body": "1-tap updater",
            "assets": [
              {"name": "modex-0.1.0-dev.95.apk", "size": 15200000},
              {"name": "SHA256SUMS.txt", "size": 1200}
            ]
          }
        ]
        """.trimIndent()

        val rel = parseLatestAndroidRelease(json)
        assertNotNull(rel)
        assertEquals("v0.1.0-dev.95", rel!!.tagName)
        assertEquals("modex-0.1.0-dev.95.apk", rel.apkAssetName)
        assertEquals("https://github.com/warmdev17/modex/releases/download/v0.1.0-dev.95/modex-0.1.0-dev.95.apk", rel.apkDownloadUrl)
        assertEquals("https://github.com/warmdev17/modex/releases/download/v0.1.0-dev.95/SHA256SUMS.txt", rel.checksumUrl)
        // Non-HTTPS html_url falls back to canonical HTTPS release tag URL.
        assertEquals("https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.95", rel.htmlUrl)

        assertNull(parseLatestAndroidRelease(json, "http://insecure.invalid"))
    }

    @Test
    fun parseChecksumAndComputeSha256() {
        val sample = tmp.newFile("sample.apk")
        sample.writeBytes("modex-apk-bytes".toByteArray())
        val expected = computeFileSha256(sample)
        assertEquals(64, expected.length)

        val parsed = parseChecksumForAsset(
            """
            ${"0".repeat(64)}  other.tar.gz
            $expected  *sample.apk
            """.trimIndent(),
            "sample.apk",
        )
        assertEquals(expected, parsed)
    }

    @Test(expected = IllegalArgumentException::class)
    fun parseChecksumRejectsDuplicateEntries() {
        val h = "a".repeat(64)
        parseChecksumForAsset("$h  a.apk\n$h  *a.apk\n", "a.apk")
    }

    @Test
    fun parseLatestAndroidReleaseCoercesNullBodyToEmpty() {
        val json = """
        [
          {
            "tag_name": "v0.1.0-dev.95",
            "draft": false,
            "prerelease": true,
            "body": null,
            "assets": [
              {"name": "modex-0.1.0-dev.95.apk", "size": 15200000},
              {"name": "checksums.txt", "size": 1200}
            ]
          }
        ]
        """.trimIndent()
        val rel = parseLatestAndroidRelease(json)
        assertNotNull(rel)
        assertEquals("", rel!!.releaseNotes)
    }

    @Test
    fun httpsRedirectGuardEnforcesHttpsStripsAcceptAndCapsHops() {
        try {
            openHttpsConnectionFollowingRedirects("http://insecure.invalid/rel.json", "application/json")
            fail("expected http rejection")
        } catch (_: SecurityException) {
        }

        val hopHeaders = mutableListOf<String?>()
        val opener: (URL) -> HttpURLConnection = { url ->
            object : HttpURLConnection(url) {
                private val headers = mutableMapOf<String, String>()
                override fun setRequestProperty(key: String, value: String?) {
                    if (value != null) headers[key] = value
                }
                override fun getResponseCode(): Int = when (url.host) {
                    "api.example" -> {
                        hopHeaders += headers["Accept"]
                        302
                    }
                    "cdn.example" -> {
                        hopHeaders += headers["Accept"]
                        200
                    }
                    "downgrade.example" -> 302
                    else -> 302
                }
                override fun getHeaderField(name: String?): String? =
                    if (!name.equals("Location", ignoreCase = true)) {
                        null
                    } else {
                        when (url.host) {
                            "api.example" -> "https://cdn.example/final"
                            "downgrade.example" -> "http://plain.example/asset.apk"
                            else -> "https://loop.example/${url.path.trimStart('/').toIntOrNull()?.plus(1) ?: 1}"
                        }
                    }
                override fun disconnect() {}
                override fun usingProxy(): Boolean = false
                override fun connect() {}
            }
        }

        val conn = openHttpsConnectionFollowingRedirects(
            rawUrl = "https://api.example/start",
            accept = "application/vnd.github+json",
            openConnection = opener,
        )
        conn.disconnect()
        assertEquals(listOf("application/vnd.github+json", null), hopHeaders)

        try {
            openHttpsConnectionFollowingRedirects("https://downgrade.example/start", "", openConnection = opener)
            fail("expected HTTPS->HTTP downgrade rejection")
        } catch (_: SecurityException) {
        }

        try {
            openHttpsConnectionFollowingRedirects("https://loop.example/0", "", openConnection = opener)
            fail("expected redirect loop limit")
        } catch (err: IOException) {
            assertTrue(err.message.orEmpty().contains("Too many redirects"))
        }
    }

    @Test
    fun openHttpsBytesThrowsCancellationInsteadOfTruncating() {
        val cancelled = AtomicBoolean(false)
        val opener: (URL) -> HttpURLConnection = { url ->
            object : HttpURLConnection(url) {
                override fun getResponseCode(): Int = 200
                override fun getInputStream(): InputStream = object : InputStream() {
                    private var reads = 0
                    override fun read(): Int = -1
                    override fun read(b: ByteArray, off: Int, len: Int): Int {
                        reads++
                        if (reads == 1) {
                            b[off] = '{'.code.toByte()
                            cancelled.set(true)
                            return 1
                        }
                        return -1
                    }
                }
                override fun disconnect() {}
                override fun usingProxy(): Boolean = false
                override fun connect() {}
            }
        }

        try {
            openHttpsBytes(
                rawUrl = "https://api.example/releases",
                accept = "application/json",
                maxBytes = 1024,
                isCancelled = { cancelled.get() },
                openConnection = opener,
            )
            fail("expected CancellationException when aborted mid-stream")
        } catch (_: CancellationException) {
        }
    }

    @Test
    fun cancelDownloadAbortsInFlightConnectionDeletesPartAndSerializesRetry() = runBlocking {
        val cache = tmp.newFolder("cache")
        val apkBytes = "modex-valid-apk-payload-0.1.0-dev.95".toByteArray()
        val apkSha256 = MessageDigest.getInstance("SHA-256").digest(apkBytes).joinToString("") { "%02x".format(it) }
        val releasesJson = """
        [
          {
            "tag_name": "v0.1.0-dev.95",
            "draft": false,
            "prerelease": true,
            "body": "Retryable update",
            "assets": [
              {"name": "modex-0.1.0-dev.95.apk", "size": ${apkBytes.size}},
              {"name": "checksums.txt", "size": 120}
            ]
          }
        ]
        """.trimIndent().toByteArray()
        val checksumBytes = "$apkSha256  modex-0.1.0-dev.95.apk\n".toByteArray()

        val firstApkReadStarted = CountDownLatch(1)
        val firstApkDisconnected = CountDownLatch(1)
        val apkAttempt = AtomicInteger(0)
        val stateLock = Any()

        val host = object : AppUpdateHost {
            override val cacheDir: File = cache
            override fun dispatchState(block: () -> Unit) {
                synchronized(stateLock) { block() }
            }
            override fun readInstalledVersion(): Pair<String, Long> = "0.1.0-dev.94" to 1004L
            override fun canRequestPackageInstalls(): Boolean = true
            override fun readLastCheckedAtMs(): Long = 0L
            override fun writeLastCheckedAtMs(timestampMs: Long) {}
            override fun openConnection(url: URL): HttpURLConnection {
                val urlStr = url.toString()
                return when {
                    urlStr == MODEX_GITHUB_RELEASES_API -> fixedConn(url, releasesJson)
                    urlStr.endsWith("/checksums.txt") -> fixedConn(url, checksumBytes)
                    urlStr.endsWith("/modex-0.1.0-dev.95.apk") -> {
                        val attempt = apkAttempt.incrementAndGet()
                        if (attempt == 1) {
                            blockingConn(url, firstApkReadStarted, firstApkDisconnected)
                        } else {
                            // Verify previous job already finished cleaning up before retry opens APK stream.
                            assertTrue(firstApkDisconnected.count == 0L)
                            fixedConn(url, apkBytes)
                        }
                    }
                    else -> throw IOException("unexpected URL $urlStr")
                }
            }
        }

        val manager = AppUpdateManager(null, host)
        manager.checkForUpdates(force = true)
        manager.awaitIdleForTest()
        assertEquals(AppUpdatePhase.AVAILABLE, manager.state.phase)

        manager.downloadAndVerifyUpdate()
        assertTrue("first APK download should reach blocking read", firstApkReadStarted.await(5, TimeUnit.SECONDS))
        manager.cancelDownload()
        assertTrue("cancelDownload must disconnect active connection", firstApkDisconnected.await(5, TimeUnit.SECONDS))
        assertEquals(AppUpdatePhase.AVAILABLE, manager.state.phase)
        manager.awaitIdleForTest()
        val partFile = File(cache, "app-updates/modex-0.1.0-dev.95.apk.part")
        assertFalse("part file must be deleted on cancel", partFile.exists())
        assertEquals(AppUpdatePhase.AVAILABLE, manager.state.phase)

        // Rapid retry after cancel downloads cleanly and reaches READY_TO_INSTALL.
        manager.downloadAndVerifyUpdate()
        manager.awaitIdleForTest()
        assertEquals(AppUpdatePhase.READY_TO_INSTALL, manager.state.phase)
        assertEquals(apkSha256, manager.state.verifiedSha256)
        assertTrue(File(manager.state.downloadedFilePath).isFile)
    }

    private fun fixedConn(url: URL, payload: ByteArray): HttpURLConnection = object : HttpURLConnection(url) {
        override fun getResponseCode(): Int = 200
        override fun getContentLengthLong(): Long = payload.size.toLong()
        override fun getInputStream(): InputStream = ByteArrayInputStream(payload)
        override fun disconnect() {}
        override fun usingProxy(): Boolean = false
        override fun connect() {}
    }

    private fun blockingConn(url: URL, readStarted: CountDownLatch, disconnected: CountDownLatch): HttpURLConnection {
        val gate = CountDownLatch(1)
        val aborted = AtomicBoolean(false)
        return object : HttpURLConnection(url) {
            override fun getResponseCode(): Int = 200
            override fun getContentLengthLong(): Long = 1024L * 1024L
            override fun getInputStream(): InputStream = object : InputStream() {
                override fun read(): Int = -1
                override fun read(b: ByteArray, off: Int, len: Int): Int {
                    readStarted.countDown()
                    gate.await(10, TimeUnit.SECONDS)
                    if (aborted.get()) throw IOException("socket closed")
                    return -1
                }
            }
            override fun disconnect() {
                aborted.set(true)
                gate.countDown()
                disconnected.countDown()
            }
            override fun usingProxy(): Boolean = false
            override fun connect() {}
        }
    }
}
