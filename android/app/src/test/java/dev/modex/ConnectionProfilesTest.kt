package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class ConnectionProfilesTest {
    @Test fun legacyProfileRetainsStorageIdentity() {
        val data = connectionProfiles(null, legacy = true)
        assertEquals(listOf(HostProfile("host", "My computer")), data)
        assertEquals(emptyList<HostProfile>(), connectionProfiles(null, legacy = false))
    }
    @Test fun roundTripNamesAndIndependentIds() {
        val profiles = listOf(HostProfile("host", "Laptop"), HostProfile("29ac3da8-6120-4420-b152-eb0225b09dbc", "VPS"))
        assertEquals(profiles, connectionProfiles(profilesJson(profiles), false))
        assertNotEquals(profiles[0].id, profiles[1].id)
    }
    @Test fun rejectInvalidAndDuplicateStorageIdsRatherThanOverwriteCredentials() {
        for (id in listOf("../host", "connections", "", "host.enc")) {
            try { connectionProfiles(JSONObject("""{"hosts":[{"id":"$id","name":"Remote"}]}"""), false); fail(id) }
            catch (_: IllegalArgumentException) { }
        }
        try { connectionProfiles(JSONObject("""{"hosts":[{"id":"host","name":"A"},{"id":"host","name":"B"}]}"""), false); fail() }
        catch (_: IllegalArgumentException) { }
    }
    @Test fun foregroundServiceBelongsToAllActiveRemotes() {
        assertTrue(keepConnectionService(listOf(false to false, true to false)))
        assertTrue(keepConnectionService(listOf(false to true, false to false)))
        assertFalse(keepConnectionService(listOf(false to false)))
        assertFalse(keepConnectionService(emptyList()))
    }
    @Test fun cloudManagedFlagRoundTripsAndDefaultsFalseForLegacyProfiles() {
        val legacyJson = JSONObject("""{"hosts":[{"id":"host","name":"Legacy"}]}""")
        assertEquals(listOf(HostProfile("host", "Legacy", cloudManaged = false)), connectionProfiles(legacyJson, false))

        val profiles = listOf(
            HostProfile("host", "Direct Box", cloudManaged = false),
            HostProfile("29ac3da8-6120-4420-b152-eb0225b09dbc", "arch", cloudManaged = true),
        )
        val encoded = profilesJson(profiles)
        assertFalse(encoded.getJSONArray("hosts").getJSONObject(0).has("cloud_managed"))
        assertTrue(encoded.getJSONArray("hosts").getJSONObject(1).getBoolean("cloud_managed"))
        assertEquals(profiles, connectionProfiles(encoded, false))
    }
    @Test fun cloudSignOutAndUnlinkRevokeOnlyMatchingCloudProfiles() {
        val directConn = Connection("192.168.1.5", 22, "dev", "SHA256:abc", "", "")
        val relayConn = Connection(
            host = "",
            port = 22,
            user = "warmdev",
            pin = "SHA256:abc",
            binary = "",
            state = "",
            mode = ConnectionMode.RELAY,
            relayUrl = "https://relay.modex.io.vn/",
            relayTlsPin = "",
            relayHostId = "host-arch",
            relayToken = "tok-active",
        )
        val otherServerConn = relayConn.copy(relayUrl = "https://other.modex.example", relayHostId = "host-arch", relayToken = "tok-other")

        val directProfile = HostProfile("host", "Direct")
        val legacyRelayProfile = HostProfile("29ac3da8-6120-4420-b152-eb0225b09dbc", "arch")
        val managedProfile = HostProfile("29ac3da8-6120-4420-b152-eb0225b09dbd", "managed", cloudManaged = true)

        assertTrue(shouldRevokeProfileOnCloudSignOut(managedProfile, null, "", emptySet(), ""))
        assertFalse(shouldRevokeProfileOnCloudSignOut(directProfile, directConn, "https://relay.modex.io.vn", setOf("host-arch"), "tok-active"))
        assertTrue(shouldRevokeProfileOnCloudSignOut(legacyRelayProfile, relayConn, "", emptySet(), "tok-active"))
        assertTrue(shouldRevokeProfileOnCloudSignOut(legacyRelayProfile, relayConn, "https://relay.modex.io.vn", setOf("host-arch"), "tok-different"))
        assertFalse(shouldRevokeProfileOnCloudSignOut(legacyRelayProfile, otherServerConn, "https://relay.modex.io.vn", setOf("host-arch"), "tok-active"))

        assertTrue(shouldRevokeProfileOnCloudHostUnlink(relayConn, "https://relay.modex.io.vn", "host-arch"))
        assertFalse(shouldRevokeProfileOnCloudHostUnlink(relayConn, "https://relay.modex.io.vn", "host-other"))
        assertFalse(shouldRevokeProfileOnCloudHostUnlink(otherServerConn, "https://relay.modex.io.vn", "host-arch"))
        assertFalse(shouldRevokeProfileOnCloudHostUnlink(directConn, "https://relay.modex.io.vn", "host-arch"))
        assertFalse(shouldRevokeProfileOnCloudHostUnlink(relayConn, "https://relay.modex.io.vn", ""))
    }
}
