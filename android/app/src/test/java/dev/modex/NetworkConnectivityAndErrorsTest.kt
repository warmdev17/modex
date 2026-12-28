package dev.modex

import java.io.EOFException
import java.net.SocketTimeoutException
import java.net.UnknownHostException
import javax.net.ssl.SSLException
import javax.net.ssl.SSLHandshakeException
import javax.net.ssl.SSLPeerUnverifiedException
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class NetworkConnectivityAndErrorsTest {
    @Test
    fun `resolveDeviceNetworkStatus maps all four states accurately`() {
        assertEquals(
            DeviceNetworkStatus.NO_NETWORK,
            resolveDeviceNetworkStatus(hasActiveNetwork = false, hasInternetCapability = false, isValidated = false, isCaptivePortal = false),
        )
        assertEquals(
            DeviceNetworkStatus.NO_NETWORK,
            resolveDeviceNetworkStatus(hasActiveNetwork = true, hasInternetCapability = false, isValidated = false, isCaptivePortal = false),
        )
        assertEquals(
            DeviceNetworkStatus.CAPTIVE_PORTAL,
            resolveDeviceNetworkStatus(hasActiveNetwork = true, hasInternetCapability = true, isValidated = false, isCaptivePortal = true),
        )
        assertEquals(
            DeviceNetworkStatus.NO_INTERNET,
            resolveDeviceNetworkStatus(hasActiveNetwork = true, hasInternetCapability = true, isValidated = false, isCaptivePortal = false),
        )
        assertEquals(
            DeviceNetworkStatus.ONLINE,
            resolveDeviceNetworkStatus(hasActiveNetwork = true, hasInternetCapability = true, isValidated = true, isCaptivePortal = false),
        )
    }

    @Test
    fun `classifyTlsHandshakeFailure distinguishes timeout and offline from real TLS errors`() {
        val timeoutErr = SocketTimeoutException("Read timed out")
        assertEquals("timeout", classifyTlsHandshakeFailure(timeoutErr, DeviceNetworkStatus.ONLINE).code)
        assertEquals("offline_network", classifyTlsHandshakeFailure(timeoutErr, DeviceNetworkStatus.NO_INTERNET).code)

        val eofHandshake = SSLHandshakeException("Handshake aborted").apply { initCause(EOFException("EOF")) }
        assertEquals("timeout", classifyTlsHandshakeFailure(eofHandshake, DeviceNetworkStatus.ONLINE).code)

        val captiveSsl = SSLPeerUnverifiedException("Hostname mismatch")
        assertEquals("offline_network", classifyTlsHandshakeFailure(captiveSsl, DeviceNetworkStatus.CAPTIVE_PORTAL).code)
        assertEquals("offline_network", classifyTlsHandshakeFailure(captiveSsl, DeviceNetworkStatus.NO_INTERNET).code)
        assertEquals("tls", classifyTlsHandshakeFailure(captiveSsl, DeviceNetworkStatus.ONLINE).code)

        val pinMismatch = RelayConnectException("tls", "Relay TLS fingerprint does not match.")
        assertEquals("tls", classifyTlsHandshakeFailure(pinMismatch, DeviceNetworkStatus.NO_INTERNET).code)
    }

    @Test
    fun `connectionFailure maps offline_network and timeout cleanly as retryable`() {
        val offlineFail = connectionFailure(
            stage = "relay",
            error = RelayConnectException("offline_network", "No internet access."),
            networkStatus = DeviceNetworkStatus.NO_INTERNET,
        )
        val offlineMsg = offlineFail.message.orEmpty()
        assertTrue(offlineFail.retryable)
        assertTrue(offlineMsg.contains("internet", ignoreCase = true) || offlineMsg.contains("Internet"))
        assertFalse(offlineMsg.contains("TLS verification failed"))

        val captiveFail = connectionFailure(
            stage = "relay",
            error = RelayConnectException("offline_network", "Captive portal"),
            networkStatus = DeviceNetworkStatus.CAPTIVE_PORTAL,
        )
        val captiveMsg = captiveFail.message.orEmpty()
        assertTrue(captiveFail.retryable)
        assertTrue(captiveMsg.contains("data plan", ignoreCase = true) || captiveMsg.contains("4G/5G"))

        val timeoutFail = connectionFailure(
            stage = "relay",
            error = RelayConnectException("timeout", "Relay connection timed out."),
            networkStatus = DeviceNetworkStatus.ONLINE,
        )
        val timeoutMsg = timeoutFail.message.orEmpty()
        assertTrue(timeoutFail.retryable)
        assertTrue(timeoutMsg.contains("timed out", ignoreCase = true) || timeoutMsg.contains("quá thời gian"))

        val relayOffline = connectionFailure(
            stage = "relay",
            error = RelayConnectException("offline", "503"),
            networkStatus = DeviceNetworkStatus.ONLINE,
        )
        assertTrue(relayOffline.retryable)
        val offlineHostMsg = relayOffline.message.orEmpty()
        assertTrue(offlineHostMsg.contains("offline", ignoreCase = true) || offlineHostMsg.contains("ngoại tuyến"))
    }

    @Test
    fun `formatCloudError never leaks raw Read timed out or Java exception strings`() {
        val onlineTimeout = formatCloudError(
            SocketTimeoutException("Read timed out"),
            DeviceNetworkStatus.ONLINE,
            "Fallback",
        )
        assertFalse(onlineTimeout.contains("Read timed out"))
        assertTrue(onlineTimeout.contains("too long", ignoreCase = true) || onlineTimeout.contains("quá lâu"))

        val noInternet = formatCloudError(
            SocketTimeoutException("Read timed out"),
            DeviceNetworkStatus.NO_INTERNET,
            "Fallback",
        )
        assertFalse(noInternet.contains("Read timed out"))
        assertTrue(noInternet.contains("internet", ignoreCase = true) || noInternet.contains("Internet"))

        val captive = formatCloudError(null, DeviceNetworkStatus.CAPTIVE_PORTAL, "Fallback")
        assertTrue(captive.contains("data plan", ignoreCase = true) || captive.contains("4G/5G"))

        val noNet = formatCloudError(null, DeviceNetworkStatus.NO_NETWORK, "Fallback")
        assertTrue(noNet.contains("network", ignoreCase = true) || noNet.contains("kết nối mạng"))

        val apiErr = formatCloudError(CloudApiException(400, "Invalid password"), DeviceNetworkStatus.ONLINE, "Fallback")
        assertEquals("Invalid password", apiErr)

        val dnsErr = formatCloudError(UnknownHostException("secret.internal.example"), DeviceNetworkStatus.ONLINE, "Fallback")
        assertFalse(dnsErr.contains("secret.internal.example"))

        val sslErr = formatCloudError(SSLException("javax.net.ssl.SSLHandshakeException"), DeviceNetworkStatus.ONLINE, "Fallback")
        assertFalse(sslErr.contains("javax.net.ssl"))
    }

    @Test
    fun `resolveHomeFloatingNotice prioritizes offline, respects dismissal, and scopes cloud errors to Hosts and Account`() {
        val offline = resolveHomeFloatingNotice(
            page = "Hosts",
            networkStatus = DeviceNetworkStatus.NO_INTERNET,
            offlineDismissedForStatus = null,
            cloudError = "Some stale cloud error",
            cloudHostError = "",
            managerError = "",
        )
        assertEquals("offline:NO_INTERNET", offline?.key)
        assertEquals(HomeFloatingNoticeTone.WARNING, offline?.tone)
        assertEquals(true, offline?.retryable)
        assertEquals(true, offline?.dismissible)

        val captive = resolveHomeFloatingNotice(
            page = "Account",
            networkStatus = DeviceNetworkStatus.CAPTIVE_PORTAL,
            offlineDismissedForStatus = null,
            cloudError = "Some cloud error",
            cloudHostError = "",
            managerError = "",
        )
        assertEquals("offline:CAPTIVE_PORTAL", captive?.key)
        assertEquals(HomeFloatingNoticeTone.WARNING, captive?.tone)

        val dismissed = resolveHomeFloatingNotice(
            page = "Hosts",
            networkStatus = DeviceNetworkStatus.NO_INTERNET,
            offlineDismissedForStatus = DeviceNetworkStatus.NO_INTERNET,
            cloudError = "Some stale cloud error",
            cloudHostError = "",
            managerError = "",
        )
        assertEquals(null, dismissed)

        val differentStatus = resolveHomeFloatingNotice(
            page = "Hosts",
            networkStatus = DeviceNetworkStatus.NO_NETWORK,
            offlineDismissedForStatus = DeviceNetworkStatus.NO_INTERNET,
            cloudError = "",
            cloudHostError = "",
            managerError = "",
        )
        assertEquals("offline:NO_NETWORK", differentStatus?.key)

        val managerErr = resolveHomeFloatingNotice(
            page = "Hosts",
            networkStatus = DeviceNetworkStatus.ONLINE,
            offlineDismissedForStatus = null,
            cloudError = "Cloud fail",
            cloudHostError = "Host fail",
            managerError = "Keystore error",
        )
        assertEquals("manager-error", managerErr?.key)
        assertEquals(false, managerErr?.dismissible)
        assertEquals(HomeFloatingNoticeTone.DANGER, managerErr?.tone)

        val hostErr = resolveHomeFloatingNotice(
            page = "Hosts",
            networkStatus = DeviceNetworkStatus.ONLINE,
            offlineDismissedForStatus = null,
            cloudError = "Cloud fail",
            cloudHostError = "Could not connect",
            managerError = "",
        )
        assertEquals("cloud-host-error", hostErr?.key)
        assertEquals(false, hostErr?.retryable)

        val cloudOnHosts = resolveHomeFloatingNotice(
            page = "Hosts",
            networkStatus = DeviceNetworkStatus.ONLINE,
            offlineDismissedForStatus = null,
            cloudError = "Server busy",
            cloudHostError = "",
            managerError = "",
        )
        assertEquals("cloud-error", cloudOnHosts?.key)
        assertEquals(true, cloudOnHosts?.retryable)

        val cloudOnAccount = resolveHomeFloatingNotice(
            page = "Account",
            networkStatus = DeviceNetworkStatus.ONLINE,
            offlineDismissedForStatus = null,
            cloudError = "Server busy",
            cloudHostError = "",
            managerError = "",
        )
        assertEquals("cloud-error", cloudOnAccount?.key)

        assertEquals(
            null,
            resolveHomeFloatingNotice(
                page = "Activity",
                networkStatus = DeviceNetworkStatus.ONLINE,
                offlineDismissedForStatus = null,
                cloudError = "Server busy",
                cloudHostError = "Host fail",
                managerError = "Keystore error",
            ),
        )
        assertEquals(
            null,
            resolveHomeFloatingNotice(
                page = "Settings",
                networkStatus = DeviceNetworkStatus.ONLINE,
                offlineDismissedForStatus = null,
                cloudError = "Server busy",
                cloudHostError = "Host fail",
                managerError = "Keystore error",
            ),
        )
    }
}
