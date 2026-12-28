package dev.modex

import org.junit.Assert.*
import org.junit.Test

class ConnectionFailureTest {
    @Test fun distinguishesAuthFromNetworkWithoutLeakingDetails() {
        assertTrue(connectionFailure("ssh", Exception("Auth fail for private-user")).message!!.contains("authentication"))
        val message = connectionFailure("ssh", Exception("connect failed secret-host")).message!!
        assertTrue(message.contains("IP"))
        assertFalse(message.contains("secret-host"))
    }
    @Test fun identifiesRemoteFailuresWithoutShowingStderr() {
        assertTrue(connectionFailure("attach", Exception(), "modex-host: another client is attached\nsecret").message!!.contains("another client"))
        assertTrue(connectionFailure("attach", Exception(), "modex-host: supervisor instance changed; do not reuse cursor").recoverJournal)
        assertTrue(connectionFailure("attach", Exception(), "sh: /tmp/secret: not found").message!!.contains("binary"))
        assertTrue(connectionFailure("attach", Exception(), "'modex-host.exe' is not recognized as an internal or external command").message!!.contains("binary"))
        assertFalse(connectionFailure("attach", Exception(), "unrecognized secret").message!!.contains("secret"))
    }
    @Test fun identifiesJournalGapAndFingerprint() {
        assertFalse(connectionFailure("stream", Exception("Journal gap. Do not resend the previous prompt.")).recoverJournal)
        assertTrue(connectionFailure("fingerprint", Exception("private detail")).message!!.contains("fingerprint"))
    }
    @Test fun doesNotMisclassifyCallbackErrorsAsNetworkFailure() {
        assertTrue(connectionFailure("stream", Exception("Auth fail callback")).message!!.contains("invalid frame"))
        assertTrue(connectionFailure("attach", Exception(), "modex-host: supervisor is unavailable").message!!.contains("supervisor is unavailable"))
    }
    @Test fun detectsExpiredReplayFromRemoteHost() {
        for (detail in listOf("replay gap: cursor older than retained events", "cursor ahead of supervisor journal")) {
            assertTrue(connectionFailure("attach", Exception(), "modex-host: $detail").recoverJournal)
        }
    }
    @Test fun missingBinaryCommandWithCursorFlagIsNotReplayGap() {
        val stderr = "fish: Unknown command: /tmp/missing\nexec /tmp/missing --attach --cursor 0 --instance private-value"
        val message = connectionFailure("attach", Exception(), stderr).message!!
        assertTrue(message.contains("binary") || message.contains("attach failed"))
        assertFalse(connectionFailure("attach", Exception(), stderr).recoverJournal)
        assertFalse(message.contains("private-value"))
    }
    @Test fun onlyManualDisconnectReturnsHomeFromChat() {
        // Manual disconnect -> return home.
        assertTrue(shouldReturnHomeAfterDisconnect(wasConnected = true, connected = false, connecting = false, manualDisconnect = true, connectFailure = ""))
        // Unexpected network drop while connected -> stay in chat so draft is preserved.
        assertFalse(shouldReturnHomeAfterDisconnect(wasConnected = true, connected = false, connecting = false, manualDisconnect = false, connectFailure = ""))
        // Preparing key import after unexpected disconnect pauses auto-reconnect without setting manualDisconnect -> stay in settings.
        assertFalse(shouldReturnHomeAfterDisconnect(wasConnected = true, connected = false, connecting = false, manualDisconnect = false, connectFailure = ""))
        // Failed reconnect attempt while staying in chat -> stay in chat.
        assertFalse(shouldReturnHomeAfterDisconnect(wasConnected = true, connected = false, connecting = false, manualDisconnect = false, connectFailure = "Supervisor connection stopped."))
        // Active or connecting sessions never return home.
        assertFalse(shouldReturnHomeAfterDisconnect(wasConnected = true, connected = true, connecting = false, manualDisconnect = true, connectFailure = ""))
        assertFalse(shouldReturnHomeAfterDisconnect(wasConnected = true, connected = false, connecting = true, manualDisconnect = true, connectFailure = ""))
        assertFalse(shouldReturnHomeAfterDisconnect(wasConnected = false, connected = false, connecting = false, manualDisconnect = true, connectFailure = ""))
    }
    @Test fun classifiesRetryableVsFatalFailures() {
        assertTrue(connectionFailure("stream", Exception("Supervisor stream closed")).retryable)
        assertTrue(connectionFailure("attach", Exception(), "modex-host: another client is attached").retryable)
        assertTrue(connectionFailure("attach", Exception("Supervisor closed before attach")).retryable)
        assertTrue(connectionFailure("attach", java.io.EOFException("EOF")).retryable)
        assertTrue(connectionFailure("attach", Exception("Truncated frame")).retryable)
        assertTrue(connectionFailure("attach", com.jcraft.jsch.JSchException("channel closed")).retryable)
        assertTrue(connectionFailure("attach", Exception(), "modex-host: supervisor handshake failed").retryable)
        assertTrue(connectionFailure("attach", Exception(), "modex-host: supervisor is unavailable").retryable)
        assertTrue(connectionFailure("relay", RelayConnectException("connect", "Could not open")).retryable)
        assertTrue(connectionFailure("relay", RelayConnectException("target", "sshd busy")).retryable)
        assertTrue(connectionFailure("ssh", Exception("socket timeout")).retryable)

        assertFalse(connectionFailure("stream", Exception("Frame limit exceeded")).retryable)
        assertFalse(connectionFailure("fingerprint", Exception("changed")).retryable)
        assertFalse(connectionFailure("key", Exception("bad key")).retryable)
        assertFalse(connectionFailure("config", Exception("bad config")).retryable)
        assertFalse(connectionFailure("ssh", Exception("Auth fail")).retryable)
        assertFalse(connectionFailure("attach", Exception(), "sh: /tmp/missing: not found").retryable)
        assertFalse(connectionFailure("attach", Exception(), "'modex-host.exe' is not recognized as an internal or external command").retryable)
        assertFalse(connectionFailure("attach", Exception(), "modex-host: permission denied").retryable)
        assertFalse(connectionFailure("attach", Exception(), "modex-host: authentication failed").retryable)
        assertFalse(connectionFailure("relay", RelayConnectException("auth", "401")).retryable)
        assertFalse(connectionFailure("relay", RelayConnectException("tls", "pin mismatch")).retryable)
        assertTrue(connectionFailure("relay", RelayConnectException("offline", "503")).retryable)
        assertFalse(connectionFailure("relay", RelayConnectException("limit", "429")).retryable)
    }
    @Test fun classifiesHubAttachErrors() {
        val tooMany = connectionFailure("attach", Exception(), "modex-host: too many clients attached")
        assertTrue(tooMany.message!!.contains("concurrent client limit"))
        assertFalse(tooMany.retryable)

        val stillClosing = connectionFailure("attach", Exception(), "modex-host: previous client did not disconnect in time")
        assertTrue(stillClosing.message!!.contains("still closing"))
        assertTrue(stillClosing.retryable)

        val overflow = connectionFailure("attach", Exception(), "modex-host: pending decisions exceed relay limit")
        assertTrue(overflow.message!!.contains("pending decisions"))
        assertFalse(overflow.retryable)
    }
    @Test fun autoReconnectBoundedToForegroundAndTransientDrops() {
        assertEquals(500L, nextAutoReconnectDelayMs(0))
        assertEquals(1_000L, nextAutoReconnectDelayMs(1))
        assertEquals(2_000L, nextAutoReconnectDelayMs(2))
        assertEquals(3_000L, nextAutoReconnectDelayMs(3))
        assertEquals(5_000L, nextAutoReconnectDelayMs(4))
        assertEquals(8_000L, nextAutoReconnectDelayMs(5))
        assertEquals(8_000L, nextAutoReconnectDelayMs(6))
        assertEquals(10_000L, nextAutoReconnectDelayMs(7))
        assertEquals(10_000L, nextAutoReconnectDelayMs(8))
        assertEquals(10_000L, nextAutoReconnectDelayMs(9))
        assertNull(nextAutoReconnectDelayMs(10))
        assertTrue(AUTO_RECONNECT_DELAYS_MS.maxOrNull()!! <= 10_000L)
        assertTrue(AUTO_RECONNECT_DELAYS_MS.sum() >= 55_000L)

        assertTrue(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = true, retryable = true, attempt = 0))
        assertTrue(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = true, retryable = true, attempt = AUTO_RECONNECT_DELAYS_MS.lastIndex))
        assertFalse(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = true, retryable = true, attempt = AUTO_RECONNECT_DELAYS_MS.size))
        assertFalse(shouldAutoReconnect(appInForeground = false, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = true, retryable = true, attempt = 0))
        assertFalse(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = true, wasConnectedOrRetrying = true, retryable = true, attempt = 0))
        assertFalse(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = false, retryable = true, attempt = 0))
        assertFalse(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = true, retryable = false, attempt = 0))
        assertFalse(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = true, retryable = true, attempt = 0, hasValidatedInternet = false))
    }
    @Test fun probeAbortDoesNotSuppressRetryableFailureAndFatalErrorsClearRecovery() {
        // Deliberate close() suppresses ConnectionFailure; probe or timeout abort must throw so auto-reconnect runs.
        assertTrue(shouldSuppressTransportError(closed = true, abortedByProbe = false))
        assertTrue(shouldSuppressTransportError(closed = true, abortedByProbe = false, abortedByTimeout = false))
        assertFalse(shouldSuppressTransportError(closed = true, abortedByProbe = true))
        assertFalse(shouldSuppressTransportError(closed = true, abortedByProbe = false, abortedByTimeout = true))
        assertFalse(shouldSuppressTransportError(closed = false, abortedByProbe = false))

        // Transient drop sets unexpected-drop recovery flag; fatal/security failure clears it.
        assertTrue(
            nextUnexpectedDropState(
                wasConnectedOrRetrying = true,
                reconnectAllowed = true,
                manualDisconnect = false,
                retryable = true,
                pendingError = "Connection dropped",
            ),
        )
        assertFalse(
            nextUnexpectedDropState(
                wasConnectedOrRetrying = true,
                reconnectAllowed = true,
                manualDisconnect = false,
                retryable = false,
                pendingError = "SSH authentication failed.",
            ),
        )
        assertFalse(
            nextUnexpectedDropState(
                wasConnectedOrRetrying = true,
                reconnectAllowed = true,
                manualDisconnect = true,
                retryable = true,
                pendingError = "Connection dropped",
            ),
        )
        assertTrue(shouldRecoverSessionOnForeground(reconnectAllowed = true, manualDisconnect = false, hadUnexpectedDrop = true, reconnecting = false))
        assertFalse(shouldRecoverSessionOnForeground(reconnectAllowed = true, manualDisconnect = false, hadUnexpectedDrop = false, reconnecting = false))
        assertFalse(shouldRecoverSessionOnForeground(reconnectAllowed = true, manualDisconnect = true, hadUnexpectedDrop = true, reconnecting = true))
    }

    @Test fun networkHandoffAndRetryControlsBehavePredictably() {
        // Network handoff restarts an in-flight connect only in foreground and outside cooldown.
        assertTrue(shouldRestartConnectingOnNetworkChange(true, false, true, true, false, 2_500L))
        assertTrue(shouldRestartConnectingOnNetworkChange(true, false, true, true, false, -5L))
        assertFalse(shouldRestartConnectingOnNetworkChange(true, false, true, true, false, 2_499L))
        assertFalse(shouldRestartConnectingOnNetworkChange(false, false, true, true, false, 5_000L))
        assertFalse(shouldRestartConnectingOnNetworkChange(true, true, false, true, false, 5_000L))
        assertFalse(shouldRestartConnectingOnNetworkChange(true, false, false, true, false, 5_000L))
        assertFalse(shouldRestartConnectingOnNetworkChange(true, false, true, false, false, 5_000L))
        assertFalse(shouldRestartConnectingOnNetworkChange(true, false, true, true, true, 5_000L))

        // Retry banner appears immediately during backoff sleep, after slowElapsed while dialing, never over errors or connected.
        assertTrue(shouldShowReconnectNowBanner(connected = false, connecting = false, reconnecting = true, errorBlank = true, slowElapsed = false))
        assertFalse(shouldShowReconnectNowBanner(connected = false, connecting = true, reconnecting = false, errorBlank = true, slowElapsed = false))
        assertFalse(shouldShowReconnectNowBanner(connected = false, connecting = true, reconnecting = true, errorBlank = true, slowElapsed = false))
        assertFalse(shouldShowReconnectNowBanner(connected = false, connecting = false, reconnecting = false, errorBlank = true, slowElapsed = true))
        assertTrue(shouldShowReconnectNowBanner(connected = false, connecting = true, reconnecting = false, errorBlank = true, slowElapsed = true))
        assertTrue(shouldShowReconnectNowBanner(connected = false, connecting = true, reconnecting = true, errorBlank = true, slowElapsed = true))
        assertFalse(shouldShowReconnectNowBanner(connected = false, connecting = false, reconnecting = true, errorBlank = false, slowElapsed = true))
        assertFalse(shouldShowReconnectNowBanner(connected = true, connecting = false, reconnecting = false, errorBlank = true, slowElapsed = true))

        // Cloud host row kicks reconnect immediately only while waiting in backoff sleep.
        assertTrue(shouldKickCloudHostReconnect(connected = false, connecting = false, reconnecting = true))
        assertFalse(shouldKickCloudHostReconnect(connected = false, connecting = true, reconnecting = true))
        assertFalse(shouldKickCloudHostReconnect(connected = true, connecting = false, reconnecting = false))
        assertFalse(shouldKickCloudHostReconnect(connected = false, connecting = false, reconnecting = false))
    }
}
