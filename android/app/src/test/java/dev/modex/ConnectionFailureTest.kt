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
        assertTrue(connectionFailure("relay", RelayConnectException("connect", "Could not open")).retryable)
        assertTrue(connectionFailure("ssh", Exception("socket timeout")).retryable)

        assertFalse(connectionFailure("stream", Exception("Frame limit exceeded")).retryable)
        assertFalse(connectionFailure("fingerprint", Exception("changed")).retryable)
        assertFalse(connectionFailure("key", Exception("bad key")).retryable)
        assertFalse(connectionFailure("config", Exception("bad config")).retryable)
        assertFalse(connectionFailure("ssh", Exception("Auth fail")).retryable)
        assertFalse(connectionFailure("relay", RelayConnectException("auth", "401")).retryable)
        assertFalse(connectionFailure("relay", RelayConnectException("tls", "pin mismatch")).retryable)
        assertFalse(connectionFailure("relay", RelayConnectException("offline", "503")).retryable)
        assertFalse(connectionFailure("relay", RelayConnectException("limit", "429")).retryable)
    }
    @Test fun autoReconnectBoundedToForegroundAndTransientDrops() {
        assertEquals(500L, nextAutoReconnectDelayMs(0))
        assertEquals(1_500L, nextAutoReconnectDelayMs(1))
        assertEquals(3_000L, nextAutoReconnectDelayMs(2))
        assertEquals(5_000L, nextAutoReconnectDelayMs(3))
        assertEquals(6_000L, nextAutoReconnectDelayMs(4))
        assertNull(nextAutoReconnectDelayMs(5))
        assertTrue(AUTO_RECONNECT_DELAYS_MS.sum() > 15_000L)

        assertTrue(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = true, retryable = true, attempt = 0))
        assertTrue(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = true, retryable = true, attempt = 4))
        assertFalse(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = true, retryable = true, attempt = 5))
        assertFalse(shouldAutoReconnect(appInForeground = false, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = true, retryable = true, attempt = 0))
        assertFalse(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = true, wasConnectedOrRetrying = true, retryable = true, attempt = 0))
        assertFalse(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = false, retryable = true, attempt = 0))
        assertFalse(shouldAutoReconnect(appInForeground = true, reconnectAllowed = true, manualDisconnect = false, wasConnectedOrRetrying = true, retryable = false, attempt = 0))
    }
}
