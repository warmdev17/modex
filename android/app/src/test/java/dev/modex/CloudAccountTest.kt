package dev.modex

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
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
    fun parsesAccountProfileSubscriptionAndCloudSessionRoundTrip() {
        val profileJson = JSONObject()
            .put("owner_id", "usr_123")
            .put("email", "bradar@example.com")
            .put("display_name", "Bradar")
            .put("plan", "plus")
            .put("hosts_count", 2)
            .put("ssh_keys_count", 1)
            .put(
                "subscription",
                JSONObject()
                    .put("tier", "plus")
                    .put("status", "active")
                    .put("max_concurrent_agents", 5)
                    .put("multi_agent_orchestration", false)
                    .put("managed_cloud_hosts", false),
            )
        val profile = readCloudAccountProfile(profileJson)
        assertEquals("Modex Plus", planDisplayName(profile.plan))
        assertEquals(5, profile.subscription.maxConcurrentAgents)
        assertFalse(profile.subscription.multiAgentOrchestration)
        assertEquals(2, profile.hostsCount)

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
}
