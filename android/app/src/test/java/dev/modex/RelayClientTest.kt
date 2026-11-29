package dev.modex

import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import org.json.JSONObject
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test

class RelayClientTest {
    private val validPin = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

    @Test
    fun wsFrameRoundtripSmallAndMediumPayloads() {
        val payloads = listOf(
            ByteArray(0),
            "SSH-2.0-Modex".toByteArray(),
            ByteArray(4096) { (it * 31).toByte() },
        )
        for (payload in payloads) {
            val out = ByteArrayOutputStream()
            WsFrame.write(out, WsFrame.OP_BINARY, payload, masked = true)
            val decoded = WsFrame.readMessage(ByteArrayInputStream(out.toByteArray()))
            assertNotNull(decoded)
            assertEquals(WsFrame.OP_BINARY, decoded!!.first)
            assertArrayEquals(payload, decoded.second)
        }
    }

    @Test
    fun selectBestPopMinimizesCombinedRttAndHonorsHomeBonus() {
        val pops = listOf(
            RelayPop("sgp-1", "sgp", "wss://sgp.modex.example", "https://sgp.modex.example/v1/ping", "", true),
            RelayPop("vn-1", "vn", "wss://vn.modex.example", "https://vn.modex.example/v1/ping", "", true),
            RelayPop("down-1", "us", "wss://us.modex.example", "https://us.modex.example/v1/ping", "", false),
        )
        val best = selectBestPop(
            clientRtts = mapOf("sgp-1" to 45, "vn-1" to 12),
            hostRtts = mapOf("sgp-1" to 38, "vn-1" to 9),
            homePop = "sgp-1",
            pops = pops,
        )
        assertEquals("vn-1", best?.id)

        // Within 10ms hysteresis, prefer home POP to keep 0-handshake multiplexing.
        val homeWin = selectBestPop(
            clientRtts = mapOf("sgp-1" to 21, "vn-1" to 19),
            hostRtts = mapOf("sgp-1" to 19, "vn-1" to 18),
            homePop = "sgp-1",
            pops = pops,
        )
        assertEquals("sgp-1", homeWin?.id)
    }

    @Test
    fun connectionJsonPreservesLegacyAndRelayFields() {
        val legacy = JSONObject()
            .put("host", "192.168.1.5")
            .put("port", 22)
            .put("user", "warmdev")
            .put("pin", validPin)
            .put("binary", "")
            .put("state", "")
        val parsedLegacy = connectionFromJson(legacy)
        assertEquals(ConnectionMode.DIRECT, parsedLegacy.mode)
        assertEquals("", parsedLegacy.relayUrl)

        val relay = Connection(
            host = "192.168.1.5",
            port = 22,
            user = "warmdev",
            pin = validPin,
            binary = "",
            state = "",
            mode = ConnectionMode.AUTO,
            relayUrl = "https://cloud.modex.example",
            relayTlsPin = "",
            relayHostId = "home-1",
            relayToken = "mxc_client_secret",
        )
        val roundtrip = connectionFromJson(relay.toJson())
        assertEquals(relay, roundtrip)
    }

    @Test
    fun formValidationAndFailureClassificationForRelayModes() {
        // Relay mode does not require LAN host/port.
        val okRelay = validateHostForm(
            host = "",
            port = "",
            user = "warmdev",
            pin = validPin,
            binary = "",
            state = "",
            keyLoaded = true,
            mode = ConnectionMode.RELAY,
            relayUrl = "https://cloud.modex.example",
            relayHostId = "home-1",
            relayToken = "mxc_client_abc",
            relayTlsPin = "",
        )
        assertTrue(okRelay.isEmpty())

        // Auto mode requires BOTH LAN host/port and relay fields.
        val badAuto = validateHostForm(
            host = "",
            port = "22",
            user = "warmdev",
            pin = validPin,
            binary = "",
            state = "",
            keyLoaded = true,
            mode = ConnectionMode.AUTO,
            relayUrl = "http://insecure.example.com",
            relayHostId = "",
            relayToken = "",
            relayTlsPin = "bad-pin",
        )
        assertFalse(badAuto.isEmpty())
        assertTrue(badAuto.host.isNotEmpty())
        assertTrue(badAuto.relayUrl.isNotEmpty())
        assertTrue(badAuto.relayHostId.isNotEmpty())
        assertTrue(badAuto.relayToken.isNotEmpty())
        assertTrue(badAuto.relayTlsPin.isNotEmpty())

        val offline = connectionFailure("relay", RelayConnectException("offline", "raw"))
        assertTrue(offline.message!!.contains("offline", ignoreCase = true))
        val auth = connectionFailure("relay", RuntimeException("wrapped", RelayConnectException("auth", "raw")))
        assertTrue(auth.message!!.contains("authentication", ignoreCase = true))
    }

    @Test
    fun wsFrameRoundtripChunked800KiBStream() {
        val payload = ByteArray(800 * 1024) { ((it * 131 + 17) and 0xFF).toByte() }
        val wire = ByteArrayOutputStream()
        var offset = 0
        while (offset < payload.size) {
            val chunk = minOf(payload.size - offset, 32 * 1024)
            WsFrame.write(wire, WsFrame.OP_BINARY, payload, offset, chunk, masked = true)
            offset += chunk
        }
        val input = ByteArrayInputStream(wire.toByteArray())
        val reconstructed = ByteArrayOutputStream(payload.size)
        while (true) {
            val frame = WsFrame.readMessage(input) ?: break
            assertEquals(WsFrame.OP_BINARY, frame.first)
            reconstructed.write(frame.second)
        }
        assertArrayEquals(payload, reconstructed.toByteArray())
    }
}
