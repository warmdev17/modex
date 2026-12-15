package dev.modex

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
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
}
