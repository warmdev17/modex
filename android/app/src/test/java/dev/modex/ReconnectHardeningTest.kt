package dev.modex

import com.jcraft.jsch.JSch
import com.jcraft.jsch.KeyPair
import java.io.ByteArrayOutputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.CompletableFuture
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

class ReconnectHardeningTest {
    private fun generateTestKeyPair(): Pair<ByteArray, String> {
        val jsch = JSch()
        val kp = KeyPair.genKeyPair(jsch, KeyPair.RSA, 1024)
        try {
            val priv = ByteArrayOutputStream().also { kp.writePrivateKey(it) }.toByteArray()
            val fp = certFingerprint(kp.publicKeyBlob)
            return priv to fp
        } finally {
            kp.dispose()
        }
    }

    private fun testRelayConn(pin: String): Connection = Connection(
        host = "",
        port = 22,
        user = "dev",
        pin = pin,
        binary = "",
        state = "",
        mode = ConnectionMode.RELAY,
        relayUrl = "https://relay.example",
        relayHostId = "h1",
        relayToken = "tok",
    )

    @Test
    fun stalledRelayHandshakeWithLiveEdgePongsAbortsAsRetryableTimeout() {
        val (privKey, pin) = generateTestKeyPair()
        val server = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1"))
        val accepted = CompletableFuture<Socket>()
        val pongSeen = CountDownLatch(1)
        val acceptThread = Thread {
            try {
                accepted.complete(server.accept())
            } catch (t: Throwable) {
                accepted.completeExceptionally(t)
            }
        }.apply { isDaemon = true; start() }
        var peerThread: Thread? = null
        val transport = SshTransport()
        try {
            val startedNs = System.nanoTime()
            try {
                transport.open(
                    config = testRelayConn(pin),
                    key = privKey,
                    journal = JournalState(),
                    onHello = { fail("Unexpected hello on stalled SSH handshake") },
                    onFrame = { fail("Unexpected frame on stalled SSH handshake") },
                    handshakeTimeoutMs = 450L,
                    relayProxyFactory = { cfg, isFg, onReady ->
                        RelayProxy(
                            config = cfg,
                            readTimeoutMs = 30_000,
                            pingIntervalMs = 80,
                            backgroundPingIntervalMs = 80,
                            openWebSocketFn = { _, _ ->
                                val sock = Socket("127.0.0.1", server.localPort)
                                val peer = accepted.get(3, TimeUnit.SECONDS)
                                peerThread = Thread {
                                    try {
                                        val pinStream = peer.getInputStream().buffered()
                                        val pout = peer.getOutputStream()
                                        while (true) {
                                            val f = WsFrame.readMessage(pinStream) ?: break
                                            // Edge relay stays alive answering OP_PING with OP_PONG,
                                            // while sending ZERO SSH bytes back.
                                            if (f.first == WsFrame.OP_PING) {
                                                pongSeen.countDown()
                                                WsFrame.write(pout, WsFrame.OP_PONG, f.second, masked = false)
                                            } else if (f.first == WsFrame.OP_CLOSE) {
                                                break
                                            }
                                        }
                                    } catch (_: Exception) {
                                    }
                                }.apply { isDaemon = true; start() }
                                RelayWebSocket(sock, sock.getInputStream().buffered(), sock.getOutputStream())
                            },
                            isForeground = isFg,
                            onTunnelReady = onReady,
                        )
                    },
                )
                fail("Expected retryable ConnectionFailure after handshake deadline")
            } catch (failure: ConnectionFailure) {
                val elapsedMs = (System.nanoTime() - startedNs) / 1_000_000L
                assertTrue("Expected retryable failure on stalled handshake, got ${failure.message}", failure.retryable)
                assertTrue("Expected abort well under default 20s timeout, got ${elapsedMs}ms", elapsedMs in 350..6_000)
                assertTrue("Expected live edge relay PONG during stalled SSH handshake", pongSeen.await(1, TimeUnit.SECONDS))
                assertFalse("Caller thread interrupt flag must be cleared", Thread.currentThread().isInterrupted)
            }
        } finally {
            privKey.fill(0)
            transport.close()
            runCatching { accepted.getNow(null)?.close() }
            server.close()
            acceptThread.join(1_000)
            peerThread?.join(1_000)
        }
    }

    @Test
    fun deliberateCloseDuringStalledHandshakeSuppressesErrorAndClearsInterrupt() {
        val (privKey, pin) = generateTestKeyPair()
        val server = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1"))
        val accepted = CompletableFuture<Socket>()
        val tunnelOpened = CountDownLatch(1)
        val acceptThread = Thread {
            try {
                accepted.complete(server.accept())
            } catch (t: Throwable) {
                accepted.completeExceptionally(t)
            }
        }.apply { isDaemon = true; start() }
        val transport = SshTransport()
        val closer = Thread {
            if (tunnelOpened.await(3, TimeUnit.SECONDS)) {
                Thread.sleep(50L)
                transport.close()
            }
        }.apply { isDaemon = true; start() }
        try {
            // Deliberate close() must exit quietly with no ConnectionFailure and no leaked interrupt flag.
            transport.open(
                config = testRelayConn(pin),
                key = privKey,
                journal = JournalState(),
                onHello = { fail("Unexpected hello after deliberate close") },
                onFrame = { fail("Unexpected frame after deliberate close") },
                handshakeTimeoutMs = 5_000L,
                relayProxyFactory = { cfg, isFg, onReady ->
                    RelayProxy(
                        config = cfg,
                        readTimeoutMs = 30_000,
                        pingIntervalMs = 0,
                        openWebSocketFn = { _, _ ->
                            val sock = Socket("127.0.0.1", server.localPort)
                            tunnelOpened.countDown()
                            RelayWebSocket(sock, sock.getInputStream().buffered(), sock.getOutputStream())
                        },
                        isForeground = isFg,
                        onTunnelReady = onReady,
                    )
                },
            )
            assertFalse("Caller thread interrupt flag must remain clear after deliberate close", Thread.currentThread().isInterrupted)
            assertFalse("probeAlive on closed transport must return false", transport.probeAlive(200L))
        } finally {
            privKey.fill(0)
            transport.close()
            runCatching { accepted.getNow(null)?.close() }
            server.close()
            closer.join(1_000)
            acceptThread.join(1_000)
        }
    }

    @Test
    fun deliberateCloseNeverLeaksInterruptAcrossTightRaces() {
        val (privKey, pin) = generateTestKeyPair()
        val delaysMs = listOf(0L, 0L, 5L, 5L, 15L, 15L, 30L, 30L)
        try {
            delaysMs.forEachIndexed { attempt, delayMs ->
                val server = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1"))
                val accepted = CompletableFuture<Socket>()
                val tunnelOpened = CountDownLatch(1)
                val acceptThread = Thread {
                    try {
                        accepted.complete(server.accept())
                    } catch (t: Throwable) {
                        accepted.completeExceptionally(t)
                    }
                }.apply { isDaemon = true; start() }
                val transport = SshTransport()
                val closer = Thread {
                    if (tunnelOpened.await(3, TimeUnit.SECONDS)) {
                        if (delayMs > 0L) Thread.sleep(delayMs)
                        transport.close()
                    }
                }.apply { isDaemon = true; start() }
                try {
                    transport.open(
                        config = testRelayConn(pin),
                        key = privKey,
                        journal = JournalState(),
                        onHello = { fail("Unexpected hello after deliberate close (attempt $attempt)") },
                        onFrame = { fail("Unexpected frame after deliberate close (attempt $attempt)") },
                        handshakeTimeoutMs = 5_000L,
                        relayProxyFactory = { cfg, isFg, onReady ->
                            RelayProxy(
                                config = cfg,
                                readTimeoutMs = 30_000,
                                pingIntervalMs = 0,
                                openWebSocketFn = { _, _ ->
                                    val sock = Socket("127.0.0.1", server.localPort)
                                    tunnelOpened.countDown()
                                    RelayWebSocket(sock, sock.getInputStream().buffered(), sock.getOutputStream())
                                },
                                isForeground = isFg,
                                onTunnelReady = onReady,
                            )
                        },
                    )
                    assertFalse(
                        "Caller thread interrupt flag leaked on attempt $attempt (delay=${delayMs}ms)",
                        Thread.currentThread().isInterrupted,
                    )
                } finally {
                    transport.close()
                    runCatching { accepted.getNow(null)?.close() }
                    server.close()
                    closer.join(1_000)
                    acceptThread.join(1_000)
                }
            }
        } finally {
            privKey.fill(0)
        }
    }
}
