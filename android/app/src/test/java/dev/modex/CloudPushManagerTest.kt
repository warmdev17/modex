package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class CloudPushManagerTest {
    @Test
    fun `collectPushEndpoints combines CloudAccount and manual Relay or Auto profiles without duplicates`() {
        val conn1 = Connection(
            host = "192.168.1.5",
            port = 22,
            user = "warmdev",
            pin = "SHA256:ssh",
            binary = "",
            state = "",
            mode = ConnectionMode.AUTO,
            relayUrl = "https://modex.codjingrank.io.vn/",
            relayTlsPin = "SHA256:pinA",
            relayHostId = "h_1",
            relayToken = "tok_manual",
        )
        val connDupAccount = conn1.copy(relayTlsPin = "", relayToken = "tok_account")
        val endpoints = collectPushEndpoints(
            cloudUrl = "https://modex.codjingrank.io.vn",
            cloudToken = "tok_account",
            extraEndpoints = listOfNotNull(endpointFromConnection(conn1), endpointFromConnection(connDupAccount)),
        )
        assertEquals(2, endpoints.size)
        assertEquals("https://modex.codjingrank.io.vn", endpoints[0].baseUrl)
        assertEquals("tok_account", endpoints[0].token)
        assertEquals("tok_manual", endpoints[1].token)
        assertEquals("SHA256:pinA", endpoints[1].tlsPin)
    }

    @Test
    fun `deriveNotificationsWsUrl appends since safely`() {
        assertEquals(
            "wss://modex.codjingrank.io.vn/v1/client/notifications/ws?since=h_1%3Ainst%3A9",
            deriveNotificationsWsUrl("https://modex.codjingrank.io.vn", "", "h_1:inst:9"),
        )
        assertEquals(
            "wss://edge.example/v1/client/notifications/ws",
            deriveNotificationsWsUrl("https://edge.example", "wss://edge.example/v1/client/notifications/ws", ""),
        )
    }

    @Test
    fun `computePushDeliveryStatus reports all states clearly`() {
        val ep = listOf(PushEndpoint("https://modex.codjingrank.io.vn", "tok"))
        assertEquals(
            "Off · enable system notifications",
            computePushDeliveryStatus(false, ep, true, true, false),
        )
        assertEquals(
            "Local SSH only (link Modex Cloud for background push)",
            computePushDeliveryStatus(true, emptyList(), false, false, false),
        )
        assertEquals(
            "FCM push active",
            computePushDeliveryStatus(true, ep, fcmClientReady = true, fcmServerEnabled = true, socketConnected = false),
        )
        assertEquals(
            "Cloud stream active (no FCM in build)",
            computePushDeliveryStatus(true, ep, fcmClientReady = false, fcmServerEnabled = false, socketConnected = true),
        )
        assertEquals(
            "Cloud stream active (server FCM disabled)",
            computePushDeliveryStatus(true, ep, fcmClientReady = true, fcmServerEnabled = false, socketConnected = true),
        )
        assertEquals(
            "Auth error · sign in again or update relay token",
            computePushDeliveryStatus(true, ep, fcmClientReady = true, fcmServerEnabled = false, socketConnected = false, allUnauthorized = true),
        )
    }

    @Test
    fun `parsePushRegistration reads device_id fcm_enabled and ws_url`() {
        val parsed = parsePushRegistration(
            JSONObject("""{"device_id":"d1","fcm_enabled":true,"ws_url":"wss://modex.codjingrank.io.vn/v1/client/notifications/ws"}"""),
        )
        assertEquals("d1", parsed.deviceId)
        assertTrue(parsed.fcmEnabled)
        assertEquals("wss://modex.codjingrank.io.vn/v1/client/notifications/ws", parsed.wsUrl)
    }
}
