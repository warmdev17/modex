package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class HostSettingsBottomBarTest {
    private val baseSaved = Connection(
        host = "10.0.0.5",
        port = 22,
        user = "dev",
        pin = "SHA256:abc",
        binary = "",
        state = "",
        mode = ConnectionMode.AUTO,
        relayUrl = "https://relay.example.com",
        relayTlsPin = "",
        relayHostId = "host-1",
        relayToken = "tok-1",
        platform = HostPlatform.POSIX,
    )

    @Test
    fun resolvesAllFiveBottomBarModes() {
        assertEquals(
            HostSettingsBottomMode.DISCONNECTED,
            resolveHostSettingsBottomMode(newHost = true, connected = false, connecting = false, nameChanged = false, connectionChanged = false),
        )
        assertEquals(
            HostSettingsBottomMode.DISCONNECTED,
            resolveHostSettingsBottomMode(newHost = false, connected = false, connecting = false, nameChanged = false, connectionChanged = false),
        )
        assertEquals(
            HostSettingsBottomMode.CONNECTING,
            resolveHostSettingsBottomMode(newHost = false, connected = false, connecting = true, nameChanged = false, connectionChanged = false),
        )
        assertEquals(
            HostSettingsBottomMode.CONNECTED_CLEAN,
            resolveHostSettingsBottomMode(newHost = false, connected = true, connecting = false, nameChanged = false, connectionChanged = false),
        )
        assertEquals(
            HostSettingsBottomMode.CONNECTED_NAME_ONLY,
            resolveHostSettingsBottomMode(newHost = false, connected = true, connecting = false, nameChanged = true, connectionChanged = false),
        )
        assertEquals(
            HostSettingsBottomMode.CONNECTED_DIRTY_CONN,
            resolveHostSettingsBottomMode(newHost = false, connected = true, connecting = false, nameChanged = true, connectionChanged = true),
        )
    }

    @Test
    fun detectsConnectionChangesIncludingInvalidPortEdits() {
        assertFalse(
            hasHostConnectionFormChanges(
                saved = baseSaved,
                mode = ConnectionMode.AUTO,
                platform = HostPlatform.POSIX,
                host = " 10.0.0.5 ",
                port = "22",
                user = "dev",
                pin = "SHA256:abc",
                binary = "",
                state = "",
                relayUrl = "https://relay.example.com",
                relayTlsPin = "",
                relayHostId = "host-1",
                relayToken = "tok-1",
            ),
        )
        // Invalid port text must still mark form dirty when not in RELAY-only mode.
        assertTrue(
            hasHostConnectionFormChanges(
                saved = baseSaved,
                mode = ConnectionMode.AUTO,
                platform = HostPlatform.POSIX,
                host = "10.0.0.5",
                port = "22abc",
                user = "dev",
                pin = "SHA256:abc",
                binary = "",
                state = "",
                relayUrl = "https://relay.example.com",
                relayTlsPin = "",
                relayHostId = "host-1",
                relayToken = "tok-1",
            ),
        )
        // Saved == null is always dirty.
        assertTrue(
            hasHostConnectionFormChanges(
                saved = null,
                mode = ConnectionMode.DIRECT,
                platform = HostPlatform.POSIX,
                host = "",
                port = "22",
                user = "",
                pin = "",
                binary = "",
                state = "",
                relayUrl = "",
                relayTlsPin = "",
                relayHostId = "",
                relayToken = "",
            ),
        )
        // Switching to RELAY ignores host/port differences when relay fields match.
        val relaySaved = baseSaved.copy(mode = ConnectionMode.RELAY, host = "stale", port = 2222)
        assertFalse(
            hasHostConnectionFormChanges(
                saved = relaySaved,
                mode = ConnectionMode.RELAY,
                platform = HostPlatform.POSIX,
                host = "",
                port = "9999",
                user = "dev",
                pin = "SHA256:abc",
                binary = "",
                state = "",
                relayUrl = "https://relay.example.com",
                relayTlsPin = "",
                relayHostId = "host-1",
                relayToken = "tok-1",
            ),
        )
    }
}
