package dev.modex

import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.CompletableFuture
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class BatteryOptimizationTest {
    private val validPin = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

    @Test
    fun attachHeartbeatAdaptsToForegroundAndDefersOnOutboundTraffic() {
        assertEquals(25_000L, ATTACH_HEARTBEAT_FOREGROUND_MS)
        assertEquals(45_000L, ATTACH_HEARTBEAT_BACKGROUND_MS)

        // Fresh outbound write resets the full interval.
        assertEquals(25_000L, nextAttachHeartbeatDelayMs(appInForeground = true, lastOutboundAtMs = 10_000L, nowMs = 10_000L))
        assertEquals(45_000L, nextAttachHeartbeatDelayMs(appInForeground = false, lastOutboundAtMs = 10_000L, nowMs = 10_000L))

        // Mid-interval outbound traffic defers the next heartbeat by only the remaining window.
        assertEquals(15_000L, nextAttachHeartbeatDelayMs(appInForeground = true, lastOutboundAtMs = 10_000L, nowMs = 20_000L))
        assertEquals(30_000L, nextAttachHeartbeatDelayMs(appInForeground = false, lastOutboundAtMs = 10_000L, nowMs = 25_000L))

        // Elapsed >= interval fires immediately (0ms).
        assertEquals(0L, nextAttachHeartbeatDelayMs(appInForeground = true, lastOutboundAtMs = 10_000L, nowMs = 35_000L))
        assertEquals(0L, nextAttachHeartbeatDelayMs(appInForeground = false, lastOutboundAtMs = 10_000L, nowMs = 60_000L))

        // Backwards clock jump clamps elapsed to 0 and waits full target interval.
        assertEquals(25_000L, nextAttachHeartbeatDelayMs(appInForeground = true, lastOutboundAtMs = 50_000L, nowMs = 10_000L))
        assertEquals(45_000L, nextAttachHeartbeatDelayMs(appInForeground = false, lastOutboundAtMs = 50_000L, nowMs = 10_000L))
    }

    @Test
    fun relayPingAdaptsToForegroundAndSkipsWhenTrafficRecent() {
        assertEquals(110_000, RelayProxy.DEFAULT_READ_TIMEOUT_MS)
        assertEquals(35_000, RelayProxy.DEFAULT_PING_INTERVAL_MS)
        assertEquals(50_000, RelayProxy.DEFAULT_BACKGROUND_PING_INTERVAL_MS)

        // Foreground uses basePingMs; background uses max(basePingMs, backgroundPingMs).
        assertEquals(
            35_000L,
            nextRelayPingDelayMs(
                appInForeground = true,
                basePingMs = RelayProxy.DEFAULT_PING_INTERVAL_MS,
                backgroundPingMs = RelayProxy.DEFAULT_BACKGROUND_PING_INTERVAL_MS,
                lastTrafficAtMs = 1_000L,
                nowMs = 1_000L,
            ),
        )
        assertEquals(
            50_000L,
            nextRelayPingDelayMs(
                appInForeground = false,
                basePingMs = RelayProxy.DEFAULT_PING_INTERVAL_MS,
                backgroundPingMs = RelayProxy.DEFAULT_BACKGROUND_PING_INTERVAL_MS,
                lastTrafficAtMs = 1_000L,
                nowMs = 1_000L,
            ),
        )

        // Recent traffic defers ping to the remaining window.
        assertEquals(
            15_000L,
            nextRelayPingDelayMs(
                appInForeground = true,
                basePingMs = RelayProxy.DEFAULT_PING_INTERVAL_MS,
                backgroundPingMs = RelayProxy.DEFAULT_BACKGROUND_PING_INTERVAL_MS,
                lastTrafficAtMs = 1_000L,
                nowMs = 21_000L,
            ),
        )
        assertEquals(
            20_000L,
            nextRelayPingDelayMs(
                appInForeground = false,
                basePingMs = RelayProxy.DEFAULT_PING_INTERVAL_MS,
                backgroundPingMs = RelayProxy.DEFAULT_BACKGROUND_PING_INTERVAL_MS,
                lastTrafficAtMs = 1_000L,
                nowMs = 31_000L,
            ),
        )

        // Custom small ping interval is honored without a large hardcoded floor.
        assertEquals(
            100L,
            nextRelayPingDelayMs(
                appInForeground = true,
                basePingMs = 100,
                backgroundPingMs = 100,
                lastTrafficAtMs = 500L,
                nowMs = 500L,
            ),
        )
        assertEquals(
            0L,
            nextRelayPingDelayMs(
                appInForeground = true,
                basePingMs = 100,
                backgroundPingMs = 100,
                lastTrafficAtMs = 500L,
                nowMs = 600L,
            ),
        )
    }

    @Test
    fun backgroundSleepAllowedOnlyWhenCompletelyIdleAndEnabled() {
        assertEquals(180_000L, BACKGROUND_IDLE_SLEEP_DELAY_MS)

        assertTrue(
            canSleepBackgroundSession(
                appInForeground = false,
                idleSleepEnabled = true,
                connected = true,
                hasRunningTurns = false,
                hasActiveOrchestratorRuns = false,
                hasPendingDecisions = false,
                hasInFlightRequests = false,
                hasActiveAttachments = false,
                hasActiveHostOps = false,
            ),
        )

        // Every single blocking flag must prevent sleep.
        assertFalse(canSleepBackgroundSession(true, true, true, false, false, false, false, false, false))
        assertFalse(canSleepBackgroundSession(false, false, true, false, false, false, false, false, false))
        assertFalse(canSleepBackgroundSession(false, true, false, false, false, false, false, false, false))
        assertFalse(canSleepBackgroundSession(false, true, true, true, false, false, false, false, false))
        assertFalse(canSleepBackgroundSession(false, true, true, false, true, false, false, false, false))
        assertFalse(canSleepBackgroundSession(false, true, true, false, false, true, false, false, false))
        assertFalse(canSleepBackgroundSession(false, true, true, false, false, false, true, false, false))
        assertFalse(canSleepBackgroundSession(false, true, true, false, false, false, false, true, false))
        assertFalse(canSleepBackgroundSession(false, true, true, false, false, false, false, false, true))
    }

    @Test
    fun foregroundRecoveryIncludesBackgroundIdleSleepButRespectsManualDisconnect() {
        assertTrue(
            shouldRecoverSessionOnForeground(
                reconnectAllowed = true,
                manualDisconnect = false,
                hadUnexpectedDrop = false,
                reconnecting = false,
                sleptForBackgroundIdle = true,
            ),
        )
        assertFalse(
            shouldRecoverSessionOnForeground(
                reconnectAllowed = true,
                manualDisconnect = true,
                hadUnexpectedDrop = false,
                reconnecting = false,
                sleptForBackgroundIdle = true,
            ),
        )
        assertFalse(
            shouldRecoverSessionOnForeground(
                reconnectAllowed = false,
                manualDisconnect = false,
                hadUnexpectedDrop = false,
                reconnecting = false,
                sleptForBackgroundIdle = true,
            ),
        )
    }

    @Test
    fun persistDelaysThrottleStreamingAndKeepUrgentFast() {
        assertEquals(200L, nextPersistDelayMs(urgent = true, appInForeground = true))
        assertEquals(200L, nextPersistDelayMs(urgent = true, appInForeground = false))
        assertEquals(4_000L, nextPersistDelayMs(urgent = false, appInForeground = true))
        assertEquals(10_000L, nextPersistDelayMs(urgent = false, appInForeground = false))
    }

    @Test
    fun relayProxyDefersPingDuringActiveTrafficAndPingsWhenIdle() {
        val server = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1"))
        val accepted = CompletableFuture<Socket>()
        val acceptThread = Thread {
            try {
                accepted.complete(server.accept())
            } catch (t: Throwable) {
                accepted.completeExceptionally(t)
            }
        }.apply { isDaemon = true; start() }
        val dummyConn = Connection("", 22, "dev", validPin, "", "", ConnectionMode.RELAY, "https://cloud.example", "", "h1", "tok")
        val proxy = RelayProxy(
            config = dummyConn,
            readTimeoutMs = 1_500,
            pingIntervalMs = 150,
            backgroundPingIntervalMs = 150,
            openWebSocketFn = { _, _ ->
                val clientSock = Socket("127.0.0.1", server.localPort)
                RelayWebSocket(clientSock, clientSock.getInputStream().buffered(), clientSock.getOutputStream())
            },
        )
        val pingCount = AtomicInteger(0)
        var serverReader: Thread? = null
        try {
            proxy.connect(null, "127.0.0.1", 22, 2_000)
            val peer = accepted.get(3, TimeUnit.SECONDS)
            peer.soTimeout = 2_000
            val peerIn = peer.getInputStream().buffered()
            val peerOut = peer.getOutputStream()
            serverReader = Thread {
                try {
                    while (true) {
                        val frame = WsFrame.readMessage(peerIn) ?: break
                        if (frame.first == WsFrame.OP_PING) {
                            pingCount.incrementAndGet()
                            WsFrame.write(peerOut, WsFrame.OP_PONG, frame.second, masked = false)
                        } else if (frame.first == WsFrame.OP_CLOSE) {
                            break
                        }
                    }
                } catch (_: Exception) {
                }
            }.apply { isDaemon = true; start() }

            // Phase 1a: active outbound binary traffic every 50ms for 400ms (> 2.5x pingIntervalMs).
            val payload = byteArrayOf(1, 2, 3, 4)
            repeat(8) {
                proxy.outputStream.write(payload)
                Thread.sleep(50L)
            }
            assertEquals("Outbound traffic must suppress redundant OP_PING frames", 0, pingCount.get())

            // Phase 1b: active inbound binary traffic every 50ms for 400ms (> 2.5x pingIntervalMs).
            repeat(8) {
                WsFrame.write(peerOut, WsFrame.OP_BINARY, payload, masked = false)
                Thread.sleep(50L)
            }
            assertEquals("Inbound traffic must suppress redundant OP_PING frames", 0, pingCount.get())

            // Phase 2: silence past pingIntervalMs must trigger at least one OP_PING.
            val deadline = System.currentTimeMillis() + 600L
            while (pingCount.get() == 0 && System.currentTimeMillis() < deadline) {
                Thread.sleep(20L)
            }
            assertTrue("Idle relay tunnel must send OP_PING after silence", pingCount.get() >= 1)
            peer.close()
        } finally {
            proxy.close()
            server.close()
            serverReader?.join(1000)
            acceptThread.join(1000)
        }
    }
}
