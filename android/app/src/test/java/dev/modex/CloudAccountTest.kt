package dev.modex

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class CloudAccountTest {
    @Test
    fun generatesValidUnencryptedDeviceEd25519Key() {
        val key = generateDeviceEd25519Key("modex-test")
        assertTrue(key.privateKeyPem.isNotEmpty())
        assertTrue("Generated key must load cleanly in JSch", isUnencryptedSshKey(key.privateKeyPem))
        assertTrue(key.publicKeyLine.startsWith("ssh-ed25519 "))
        assertTrue(key.fingerprint.matches(Regex("SHA256:[A-Za-z0-9+/]{43}")))
    }

    @Test
    fun parsesAccountProfileAndCloudSessionRoundTrip() {
        val profileJson = JSONObject()
            .put("owner_id", "usr_123")
            .put("email", "bradar@example.com")
            .put("display_name", "Bradar")
            .put("hosts_count", 2)
            .put("ssh_keys_count", 1)
        val profile = readCloudAccountProfile(profileJson)
        assertEquals("usr_123", profile.ownerId)
        assertEquals("bradar@example.com", profile.email)
        assertEquals("Bradar", profile.displayName)
        assertEquals(2, profile.hostsCount)
        assertEquals(1, profile.sshKeysCount)

        val session = CloudSession(
            serverUrl = "https://cloud.modex.example",
            token = "mxc_client_secret",
            profile = profile,
            deviceKeyId = "key_1",
            deviceKeyFingerprint = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
        )
        val restored = readCloudSession(session.toJson())
        assertNotNull(restored)
        assertEquals(session, restored)
    }

    @Test
    fun parsesCloudHostInfoWithSshMetadataAndValidatesServerUrls() {
        val host = readCloudHostInfo(
            JSONObject()
                .put("host_id", "host-1")
                .put("name", "Arch Desktop")
                .put("kind", "relay_host")
                .put("online", true)
                .put("home_pop", "vn-1")
                .put("ssh_user", "warmdev")
                .put("ssh_host_pin", "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
                .put("state_dir", "/home/warmdev/.local/state/modex-phone"),
        )
        assertNotNull(host)
        assertEquals("warmdev", host!!.sshUser)
        assertEquals("vn-1", host.homePop)
        assertTrue(host.online)

        assertTrue(validCloudServerUrl("https://cloud.modex.example"))
        assertTrue(validCloudServerUrl("cloud.modex.example"))
        assertTrue(validCloudServerUrl("http://127.0.0.1:8080"))
        assertFalse(validCloudServerUrl("http://insecure.example.com"))
        assertFalse(validCloudServerUrl(""))
    }

    @Test
    fun detectsCloudHostConnections() {
        val direct = Connection("192.168.1.5", 22, "dev", "SHA256:abc", "", "")
        val relay = Connection("", 22, "dev", "SHA256:abc", "", "", ConnectionMode.RELAY, "https://cloud.modex.example", "", "h1", "tok")
        val autoCloud = Connection("192.168.1.5", 22, "dev", "SHA256:abc", "", "", ConnectionMode.AUTO, "https://cloud.modex.example", "", "h1", "tok")
        assertFalse(direct.isCloudHost())
        assertTrue(relay.isCloudHost())
        assertTrue(autoCloud.isCloudHost())
    }

    @Test
    fun runtimeThreadPagesBeginRefreshKeepsCachedRowsVisible() {
        val pages = RuntimeThreadPages(listOf(CODEX_AGENT, ANTIGRAVITY_AGENT))
        pages.begin(1L, CODEX_AGENT)
        pages.begin(2L, ANTIGRAVITY_AGENT)
        assertTrue(pages.accept(1L, listOf("c1", "c2"), ""))
        assertTrue(pages.accept(2L, listOf("agy:1"), ""))
        assertEquals(listOf("c1", "c2", "agy:1"), pages.ids)

        // Start a refresh without blanking previously loaded rows.
        pages.beginRefresh()
        pages.begin(3L, CODEX_AGENT)
        pages.begin(4L, ANTIGRAVITY_AGENT)
        assertEquals(listOf("c1", "c2", "agy:1"), pages.ids)
        assertTrue(pages.loading)

        assertTrue(pages.accept(3L, listOf("c1", "c3"), ""))
        assertEquals(listOf("c1", "c3", "agy:1"), pages.ids)
        assertTrue(pages.accept(4L, listOf("agy:1", "agy:2"), ""))
        assertEquals(listOf("c1", "c3", "agy:1", "agy:2"), pages.ids)
        assertFalse(pages.loading)
    }

    @Test
    fun parsesAntigravityQuotaGroupsAndWarningLabel() {
        val payload = JSONObject(
            """
            {
              "session": {"thread": {"id": "agy:1", "cwd": "/work/modex"}},
              "token_usage": {"last": {"totalTokens": 12000}, "modelContextWindow": 1048576},
              "rate_limits": {
                "limitId": "antigravity",
                "limitName": "Gemini Models",
                "primary": {"usedPercent": 100.0, "windowDurationMins": 300, "resetsAt": 1900000000},
                "secondary": {"usedPercent": 34.7, "windowDurationMins": 10080, "resetsAt": 1900500000},
                "groups": [
                  {
                    "name": "Gemini Models",
                    "primary": {"usedPercent": 100.0, "windowDurationMins": 300, "resetsAt": 1900000000},
                    "secondary": {"usedPercent": 34.7, "windowDurationMins": 10080, "resetsAt": 1900500000}
                  },
                  {
                    "name": "Claude and GPT models",
                    "primary": {"usedPercent": 0.0, "windowDurationMins": 300, "resetsAt": null},
                    "secondary": {"usedPercent": 0.0, "windowDurationMins": 10080, "resetsAt": null}
                  }
                ]
              }
            }
            """.trimIndent(),
        )
        val status = readSessionStatus(payload)
        assertEquals("antigravity", status.limitId)
        assertEquals(2, status.quotaGroups.size)
        assertEquals("Gemini Models", status.quotaGroups[0].name)
        assertEquals(0, status.quotaGroups[0].primary?.remainingPercent())
        assertEquals(65, status.quotaGroups[0].secondary?.remainingPercent())
        assertEquals("Claude and GPT models", status.quotaGroups[1].name)
        assertEquals(100, status.quotaGroups[1].primary?.remainingPercent())
        assertNull(status.quotaGroups[1].primary?.resetsAt)

        val warning = usageLimitWarning(payload.getJSONObject("rate_limits"), nowSeconds = 1899999000L)
        assertTrue(warning.startsWith("Antigravity 5-hour usage limit reached."))
    }

    @Test
    fun readBoundedUtf8AcceptsWithinLimitAndRejectsOversizedBody() {
        val small = """{"ok":true}"""
        assertEquals(small, readBoundedUtf8(small.byteInputStream(), maxBytes = 64))

        val exact = "a".repeat(64)
        assertEquals(exact, readBoundedUtf8(exact.byteInputStream(), maxBytes = 64))

        // Multi-byte UTF-8 spanning the 8 KiB read chunk boundary must decode identically.
        val splitUtf8 = "a".repeat(8191) + "🔥" + "b".repeat(16)
        assertEquals(splitUtf8, readBoundedUtf8(splitUtf8.toByteArray(Charsets.UTF_8).inputStream(), maxBytes = 16 * 1024))

        val overByOne = "x".repeat(65)
        var rejected = false
        try {
            readBoundedUtf8(overByOne.byteInputStream(), maxBytes = 64)
        } catch (err: java.io.IOException) {
            rejected = err.message?.contains("exceeds limit", ignoreCase = true) == true
        }
        assertTrue("Oversized HTTP response must be rejected", rejected)
    }

    @Test
    fun ignoresLegacyPlanAndSubscriptionFieldsOnUpgrade() {
        val legacyProfileJson = JSONObject()
            .put("owner_id", "usr_legacy")
            .put("email", "legacy@example.com")
            .put("display_name", "Legacy")
            .put("hosts_count", 2)
            .put("ssh_keys_count", 3)
            .put("plan", "pro")
            .put(
                "subscription",
                JSONObject()
                    .put("tier", "pro")
                    .put("status", "active")
                    .put("max_concurrent_agents", 5)
                    .put("multi_agent_orchestration", true)
                    .put("managed_cloud_hosts", true),
            )
        val parsed = readCloudAccountProfile(legacyProfileJson)
        assertEquals("usr_legacy", parsed.ownerId)
        assertEquals("legacy@example.com", parsed.email)
        assertEquals("Legacy", parsed.displayName)
        assertEquals(2, parsed.hostsCount)
        assertEquals(3, parsed.sshKeysCount)

        val serializedProfile = parsed.toJson()
        assertFalse(serializedProfile.has("plan"))
        assertFalse(serializedProfile.has("subscription"))

        val legacySessionJson = JSONObject()
            .put("server_url", "https://cloud.modex.example")
            .put("token", "mxc_legacy_token")
            .put("profile", legacyProfileJson)
            .put("device_key_id", "key_legacy")
            .put("device_key_fingerprint", "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB")
        val restoredSession = readCloudSession(legacySessionJson)
        assertNotNull(restoredSession)
        assertEquals("https://cloud.modex.example", restoredSession!!.serverUrl)
        assertEquals("mxc_legacy_token", restoredSession.token)
        assertEquals(parsed, restoredSession.profile)
        assertEquals("key_legacy", restoredSession.deviceKeyId)
    }

    @Test
    fun parsesAuthProvidersWithPasswordRegistrationBackwardCompat() {
        val legacy = readCloudAuthProviders(
            JSONObject()
                .put("password", true)
                .put("google", false)
                .put("github", true)
                .put("registration_open", true),
        )
        assertTrue(legacy.password)
        assertTrue(legacy.passwordRegistration)
        assertTrue(legacy.github)
        assertTrue(legacy.registrationOpen)

        val closedLegacy = readCloudAuthProviders(
            JSONObject()
                .put("password", true)
                .put("registration_open", false),
        )
        assertTrue(closedLegacy.password)
        assertFalse(closedLegacy.passwordRegistration)
        assertFalse(closedLegacy.registrationOpen)

        val oauthSignupOnly = readCloudAuthProviders(
            JSONObject()
                .put("password", true)
                .put("password_registration", false)
                .put("github", true)
                .put("registration_open", true),
        )
        assertTrue(oauthSignupOnly.password)
        assertFalse(oauthSignupOnly.passwordRegistration)
        assertTrue(oauthSignupOnly.github)
        assertTrue(oauthSignupOnly.registrationOpen)

        val oauthOnly = readCloudAuthProviders(
            JSONObject()
                .put("password", false)
                .put("password_registration", false)
                .put("github", true)
                .put("registration_open", true),
        )
        assertFalse(oauthOnly.password)
        assertFalse(oauthOnly.passwordRegistration)
        assertTrue(oauthOnly.github)
        assertTrue(oauthOnly.registrationOpen)
    }

    @Test
    fun shouldUpdateCloudHostConnectionAllowsDisconnectedAndConnectingHosts() {
        assertTrue(shouldUpdateCloudHostConnection(connected = false))
        assertFalse(shouldUpdateCloudHostConnection(connected = true))
        assertEquals(HostPlatform.WINDOWS, cloudHostPlatform("""C:\Users\alice\.local\state\modex-phone"""))
        assertEquals(HostPlatform.WINDOWS, cloudHostPlatform(" D:/modex/state "))
        assertEquals(HostPlatform.POSIX, cloudHostPlatform("/home/warmdev/.local/state/modex-phone"))
        assertEquals(HostPlatform.POSIX, cloudHostPlatform(""))
    }
}
