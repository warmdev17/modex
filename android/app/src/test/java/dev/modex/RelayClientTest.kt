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
    fun wsFrameWriteCoalescesHeaderAndPayloadIntoSingleWriteCall() {
        val sizes = listOf(10, 31 * 1024, 64 * 1024)
        for (masked in listOf(true, false)) {
            for (size in sizes) {
                val payload = ByteArray(size) { ((it * 73 + 11) and 0xFF).toByte() }
                var writeCalls = 0
                val backing = ByteArrayOutputStream()
                val countingOut = object : java.io.OutputStream() {
                    override fun write(b: Int) {
                        writeCalls++
                        backing.write(b)
                    }
                    override fun write(b: ByteArray, off: Int, len: Int) {
                        writeCalls++
                        backing.write(b, off, len)
                    }
                }
                WsFrame.write(countingOut, WsFrame.OP_BINARY, payload, masked = masked)
                assertEquals("Expected single coalesced write (masked=$masked, size=$size)", 1, writeCalls)
                val decoded = WsFrame.readMessage(ByteArrayInputStream(backing.toByteArray()))
                assertNotNull(decoded)
                assertEquals(WsFrame.OP_BINARY, decoded!!.first)
                assertArrayEquals(payload, decoded.second)
            }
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
        assertEquals(HostPlatform.POSIX, parsedLegacy.platform)
        assertFalse(legacy.has("platform"))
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
            platform = HostPlatform.WINDOWS,
        )
        val json = relay.toJson()
        assertEquals("windows", json.getString("platform"))
        val roundtrip = connectionFromJson(json)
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

    @Test
    fun relayProxyAnswersPingWhilePipeIsFullAndPreservesBytes() {
        val server = java.net.ServerSocket(0, 1, java.net.InetAddress.getByName("127.0.0.1"))
        val accepted = java.util.concurrent.CompletableFuture<java.net.Socket>()
        val acceptThread = Thread {
            try { accepted.complete(server.accept()) } catch (t: Throwable) { accepted.completeExceptionally(t) }
        }.apply { isDaemon = true; start() }
        val dummyConn = Connection("", 22, "dev", validPin, "", "", ConnectionMode.RELAY, "https://cloud.example", "", "h1", "tok")
        val proxy = RelayProxy(
            config = dummyConn,
            readTimeoutMs = 5_000,
            pingIntervalMs = 0,
            maxQueuedBytes = 1024 * 1024,
            openWebSocketFn = { _, _ ->
                val clientSock = java.net.Socket("127.0.0.1", server.localPort)
                RelayWebSocket(clientSock, clientSock.getInputStream().buffered(), clientSock.getOutputStream())
            },
        )
        try {
            proxy.connect(null, "127.0.0.1", 22, 5_000)
            val peer = accepted.get(3, java.util.concurrent.TimeUnit.SECONDS)
            peer.soTimeout = 3_000
            val peerOut = peer.getOutputStream()
            val peerIn = peer.getInputStream().buffered()

            // Flood >320 KiB of binary frames without reading proxy.inputStream (exceeds 256 KiB pipe buffer).
            val totalPayload = ByteArray(350 * 1024) { ((it * 29 + 7) and 0xFF).toByte() }
            var off = 0
            while (off < totalPayload.size) {
                val n = minOf(16 * 1024, totalPayload.size - off)
                WsFrame.write(peerOut, WsFrame.OP_BINARY, totalPayload, off, n, masked = false)
                off += n
            }

            // Send OP_PING while consumer has NOT drained a single byte from pipeIn — reader MUST still answer OP_PONG!
            val pingBody = "keepalive-check".toByteArray()
            WsFrame.write(peerOut, WsFrame.OP_PING, pingBody, masked = false)
            val pong = WsFrame.readMessage(peerIn)
            assertNotNull("OP_PONG must arrive even when pipe consumer is stalled", pong)
            assertEquals(WsFrame.OP_PONG, pong!!.first)
            assertArrayEquals(pingBody, pong.second)

            // Now drain proxy.inputStream and confirm every byte arrives intact.
            WsFrame.write(peerOut, WsFrame.OP_CLOSE, ByteArray(0), masked = false)
            val drained = proxy.inputStream.readBytes()
            assertArrayEquals(totalPayload, drained)
            peer.close()
        } finally {
            proxy.close()
            server.close()
            acceptThread.join(1000)
        }
    }

    @Test
    fun relayProxyAbortsHalfOpenSocketOnReadTimeout() {
        val server = java.net.ServerSocket(0, 1, java.net.InetAddress.getByName("127.0.0.1"))
        val accepted = java.util.concurrent.CompletableFuture<java.net.Socket>()
        val acceptThread = Thread {
            try { accepted.complete(server.accept()) } catch (t: Throwable) { accepted.completeExceptionally(t) }
        }.apply { isDaemon = true; start() }
        val dummyConn = Connection("", 22, "dev", validPin, "", "", ConnectionMode.RELAY, "https://cloud.example", "", "h1", "tok")
        val proxy = RelayProxy(
            config = dummyConn,
            readTimeoutMs = 250,
            pingIntervalMs = 0,
            openWebSocketFn = { _, _ ->
                val clientSock = java.net.Socket("127.0.0.1", server.localPort)
                RelayWebSocket(clientSock, clientSock.getInputStream().buffered(), clientSock.getOutputStream())
            },
        )
        try {
            proxy.connect(null, "127.0.0.1", 22, 2_000)
            val peer = accepted.get(3, java.util.concurrent.TimeUnit.SECONDS)
            // Peer stays completely silent (simulating blackholed half-open NAT socket).
            val startMs = System.currentTimeMillis()
            val eof = proxy.inputStream.read()
            val elapsedMs = System.currentTimeMillis() - startMs
            assertEquals(-1, eof)
            assertTrue("Expected timeout <= 3000ms, got ${elapsedMs}ms", elapsedMs in 150..3000)
            peer.close()
        } finally {
            proxy.close()
            server.close()
            acceptThread.join(1000)
        }
    }

    @Test
    fun relayProxyClientPingKeepsIdleTunnelAliveWhenServerAnswersPong() {
        val server = java.net.ServerSocket(0, 1, java.net.InetAddress.getByName("127.0.0.1"))
        val accepted = java.util.concurrent.CompletableFuture<java.net.Socket>()
        val acceptThread = Thread {
            try { accepted.complete(server.accept()) } catch (t: Throwable) { accepted.completeExceptionally(t) }
        }.apply { isDaemon = true; start() }
        val dummyConn = Connection("", 22, "dev", validPin, "", "", ConnectionMode.RELAY, "https://cloud.example", "", "h1", "tok")
        val proxy = RelayProxy(
            config = dummyConn,
            readTimeoutMs = 350,
            pingIntervalMs = 100,
            openWebSocketFn = { _, _ ->
                val clientSock = java.net.Socket("127.0.0.1", server.localPort)
                RelayWebSocket(clientSock, clientSock.getInputStream().buffered(), clientSock.getOutputStream())
            },
        )
        var pongResponder: Thread? = null
        try {
            proxy.connect(null, "127.0.0.1", 22, 2_000)
            val peer = accepted.get(3, java.util.concurrent.TimeUnit.SECONDS)
            peer.soTimeout = 2_000
            val peerIn = peer.getInputStream().buffered()
            val peerOut = peer.getOutputStream()
            val pingsAnswered = java.util.concurrent.atomic.AtomicInteger(0)
            pongResponder = Thread {
                try {
                    while (pingsAnswered.get() < 6) {
                        val frame = WsFrame.readMessage(peerIn) ?: break
                        if (frame.first == WsFrame.OP_PING) {
                            WsFrame.write(peerOut, WsFrame.OP_PONG, frame.second, masked = false)
                            pingsAnswered.incrementAndGet()
                        }
                    }
                    // After staying alive well past readTimeoutMs (6 * 100ms = 600ms > 350ms), send payload + CLOSE.
                    WsFrame.write(peerOut, WsFrame.OP_BINARY, "still-alive".toByteArray(), masked = false)
                    WsFrame.write(peerOut, WsFrame.OP_CLOSE, ByteArray(0), masked = false)
                } catch (_: Exception) {
                }
            }.apply { isDaemon = true; start() }

            val received = proxy.inputStream.readBytes().toString(Charsets.UTF_8)
            assertEquals("still-alive", received)
            assertTrue("Expected at least 6 client pings answered, got ${pingsAnswered.get()}", pingsAnswered.get() >= 6)
            peer.close()
        } finally {
            proxy.close()
            server.close()
            pongResponder?.join(1000)
            acceptThread.join(1000)
        }
    }

    @Test
    fun relayProxyCloseDoesNotDeadlockWhenWriteLockIsStalled() {
        val server = java.net.ServerSocket(0, 1, java.net.InetAddress.getByName("127.0.0.1"))
        val accepted = java.util.concurrent.CompletableFuture<java.net.Socket>()
        val acceptThread = Thread {
            try { accepted.complete(server.accept()) } catch (t: Throwable) { accepted.completeExceptionally(t) }
        }.apply { isDaemon = true; start() }
        val writeEntered = java.util.concurrent.CountDownLatch(1)
        val releaseWrite = java.util.concurrent.CountDownLatch(1)
        val dummyConn = Connection("", 22, "dev", validPin, "", "", ConnectionMode.RELAY, "https://cloud.example", "", "h1", "tok")
        val proxy = RelayProxy(
            config = dummyConn,
            readTimeoutMs = 5_000,
            pingIntervalMs = 0,
            openWebSocketFn = { _, _ ->
                val clientSock = java.net.Socket("127.0.0.1", server.localPort)
                val stalledOut = object : java.io.OutputStream() {
                    override fun write(b: Int) {
                        writeEntered.countDown()
                        releaseWrite.await(5, java.util.concurrent.TimeUnit.SECONDS)
                    }
                    override fun write(b: ByteArray, off: Int, len: Int) {
                        writeEntered.countDown()
                        releaseWrite.await(5, java.util.concurrent.TimeUnit.SECONDS)
                    }
                }
                RelayWebSocket(clientSock, clientSock.getInputStream().buffered(), stalledOut)
            },
        )
        var writerThread: Thread? = null
        try {
            proxy.connect(null, "127.0.0.1", 22, 2_000)
            val peer = accepted.get(3, java.util.concurrent.TimeUnit.SECONDS)
            writerThread = Thread {
                runCatching { proxy.outputStream.write(byteArrayOf(1, 2, 3)) }
            }.apply { isDaemon = true; start() }
            assertTrue("Writer thread must hold writeLock", writeEntered.await(2, java.util.concurrent.TimeUnit.SECONDS))

            val startMs = System.currentTimeMillis()
            proxy.close()
            val closeElapsedMs = System.currentTimeMillis() - startMs
            assertTrue("RelayProxy.close() must not block on stalled writeLock (took ${closeElapsedMs}ms)", closeElapsedMs < 500)
            peer.close()
        } finally {
            releaseWrite.countDown()
            writerThread?.join(1000)
            proxy.close()
            server.close()
            acceptThread.join(1000)
        }
    }

    @Test
    fun relayWebSocketCloseSocketQuietlyClosesUnderlyingTcpBeforeTlsWrapper() {
        val server = java.net.ServerSocket(0, 1, java.net.InetAddress.getByName("127.0.0.1"))
        val accepted = java.util.concurrent.CompletableFuture<java.net.Socket>()
        val acceptThread = Thread {
            try { accepted.complete(server.accept()) } catch (t: Throwable) { accepted.completeExceptionally(t) }
        }.apply { isDaemon = true; start() }
        val closeOrder = mutableListOf<String>()
        val raw = java.net.Socket("127.0.0.1", server.localPort)
        val observedRaw = object : java.net.Socket() {
            override fun close() {
                closeOrder += "raw"
                raw.close()
            }
            override fun isClosed(): Boolean = raw.isClosed
        }
        val tlsWrapper = object : java.net.Socket() {
            private var closedFlag = false
            override fun close() {
                assertTrue("Raw TCP socket must close before SSLSocket wrapper", observedRaw.isClosed)
                closeOrder += "tls"
                closedFlag = true
            }
            override fun isClosed(): Boolean = closedFlag
        }
        try {
            val peer = accepted.get(3, java.util.concurrent.TimeUnit.SECONDS)
            val ws = RelayWebSocket(tlsWrapper, ByteArrayInputStream(ByteArray(0)), ByteArrayOutputStream(), underlyingSocket = observedRaw)
            ws.closeSocketQuietly()
            assertEquals(listOf("raw", "tls"), closeOrder)
            assertTrue(raw.isClosed)
            assertTrue(tlsWrapper.isClosed)
            peer.close()
        } finally {
            runCatching { raw.close() }
            server.close()
            acceptThread.join(1000)
        }
    }

    @Test
    fun relayProxyConnectAbortsAndClosesSocketIfClosedDuringHandshake() {
        val server = java.net.ServerSocket(0, 1, java.net.InetAddress.getByName("127.0.0.1"))
        val accepted = java.util.concurrent.CompletableFuture<java.net.Socket>()
        val acceptThread = Thread {
            try { accepted.complete(server.accept()) } catch (t: Throwable) { accepted.completeExceptionally(t) }
        }.apply { isDaemon = true; start() }
        val dummyConn = Connection("", 22, "dev", validPin, "", "", ConnectionMode.RELAY, "https://cloud.example", "", "h1", "tok")
        var returnedSocket: java.net.Socket? = null
        lateinit var proxy: RelayProxy
        proxy = RelayProxy(
            config = dummyConn,
            readTimeoutMs = 5_000,
            pingIntervalMs = 0,
            openWebSocketFn = { _, _ ->
                val clientSock = java.net.Socket("127.0.0.1", server.localPort)
                returnedSocket = clientSock
                // Simulate user calling close() right before openWebSocket returns.
                proxy.close()
                RelayWebSocket(clientSock, clientSock.getInputStream().buffered(), clientSock.getOutputStream())
            },
        )
        try {
            var threw = false
            try {
                proxy.connect(null, "127.0.0.1", 22, 2_000)
            } catch (_: java.io.IOException) {
                threw = true
            }
            assertTrue("connect() must abort when closed mid-handshake", threw)
            assertNotNull(returnedSocket)
            assertTrue("Socket returned after close() must be closed immediately", returnedSocket!!.isClosed)
            accepted.get(3, java.util.concurrent.TimeUnit.SECONDS).close()
        } finally {
            proxy.close()
            server.close()
            acceptThread.join(1000)
        }
    }

    @Test
    fun closeTransportResourcesClosesProxyFirstAndOffCallerThread() {
        val order = mutableListOf<String>()
        closeTransportResources(
            closeProxy = { order += "proxy"; throw RuntimeException("proxy boom") },
            closeFiles = { order += "files" },
            closeExec = { order += "exec"; throw RuntimeException("exec boom") },
            closeSession = { order += "session" },
        )
        assertEquals(listOf("proxy", "files", "exec", "session"), order)

        val callerName = Thread.currentThread().name
        val workerName = java.util.concurrent.CompletableFuture<String>()
        val gate = java.util.concurrent.CountDownLatch(1)
        val startMs = System.currentTimeMillis()
        val worker = dispatchCloseAsync {
            workerName.complete(Thread.currentThread().name)
            gate.await(5, java.util.concurrent.TimeUnit.SECONDS)
        }
        val elapsedMs = System.currentTimeMillis() - startMs
        assertTrue("dispatchCloseAsync must return immediately without waiting on teardown (took ${elapsedMs}ms)", elapsedMs < 200)
        val actualWorker = workerName.get(2, java.util.concurrent.TimeUnit.SECONDS)
        assertEquals("modex-ssh-close", actualWorker)
        assertFalse("Teardown must not run on caller thread", actualWorker == callerName)
        gate.countDown()
        worker.join(1000)
    }

    @Test
    fun wsFramePreservesFragmentedBinaryAcrossInterleavedPingAndPong() {
        // RFC 6455 §5.4: control frames (OP_PING / OP_PONG) may be interleaved between fragments.
        val part1 = "SSH-2.0-PartOne-".toByteArray()
        val part2 = "PartTwo-Complete".toByteArray()
        val pingPayload = "keepalive".toByteArray()
        val wire = ByteArrayOutputStream().apply {
            // Fragment 1: FIN=0, OP_BINARY
            write(WsFrame.OP_BINARY)
            write(part1.size)
            write(part1)
            // Interleaved OP_PING (FIN=1)
            WsFrame.write(this, WsFrame.OP_PING, pingPayload, masked = false)
            // Interleaved OP_PONG (FIN=1)
            WsFrame.write(this, WsFrame.OP_PONG, ByteArray(0), masked = false)
            // Fragment 2: FIN=1, OP_CONTINUATION
            write(0x80 or WsFrame.OP_CONTINUATION)
            write(part2.size)
            write(part2)
        }
        val controls = mutableListOf<Pair<Int, String>>()
        val decoded = WsFrame.readMessage(
            ByteArrayInputStream(wire.toByteArray()),
            onControl = { op, data -> controls += op to data.decodeToString() },
        )
        assertNotNull(decoded)
        assertEquals(WsFrame.OP_BINARY, decoded!!.first)
        assertArrayEquals(part1 + part2, decoded.second)
        assertEquals(listOf(WsFrame.OP_PING to "keepalive", WsFrame.OP_PONG to ""), controls)
    }

    @Test
    fun relayProxyAnswersInterleavedPingInsideFragmentedBinaryWithoutDroppingBytes() {
        val server = java.net.ServerSocket(0, 1, java.net.InetAddress.getByName("127.0.0.1"))
        val accepted = java.util.concurrent.CompletableFuture<java.net.Socket>()
        val acceptThread = Thread {
            try { accepted.complete(server.accept()) } catch (t: Throwable) { accepted.completeExceptionally(t) }
        }.apply { isDaemon = true; start() }
        val dummyConn = Connection("", 22, "dev", validPin, "", "", ConnectionMode.RELAY, "https://cloud.example", "", "h1", "tok")
        val proxy = RelayProxy(
            config = dummyConn,
            readTimeoutMs = 5_000,
            pingIntervalMs = 0,
            openWebSocketFn = { _, _ ->
                val clientSock = java.net.Socket("127.0.0.1", server.localPort)
                RelayWebSocket(clientSock, clientSock.getInputStream().buffered(), clientSock.getOutputStream())
            },
        )
        try {
            proxy.connect(null, "127.0.0.1", 22, 5_000)
            val peer = accepted.get(3, java.util.concurrent.TimeUnit.SECONDS)
            peer.soTimeout = 3_000
            val peerOut = peer.getOutputStream()
            val peerIn = peer.getInputStream().buffered()

            val part1 = "FIRST_HALF_".toByteArray()
            val part2 = "SECOND_HALF".toByteArray()
            val pingBytes = "mid-frag".toByteArray()
            // Send fragmented binary with OP_PING interleaved in the middle.
            peerOut.write(WsFrame.OP_BINARY)
            peerOut.write(part1.size)
            peerOut.write(part1)
            WsFrame.write(peerOut, WsFrame.OP_PING, pingBytes, masked = false)
            peerOut.write(0x80 or WsFrame.OP_CONTINUATION)
            peerOut.write(part2.size)
            peerOut.write(part2)
            peerOut.flush()

            // Proxy must echo OP_PONG AND deliver complete part1 + part2 to SSH input stream.
            val pong = WsFrame.readMessage(peerIn)
            assertNotNull(pong)
            assertEquals(WsFrame.OP_PONG, pong!!.first)
            assertArrayEquals(pingBytes, pong.second)

            val received = ByteArray(part1.size + part2.size)
            var off = 0
            while (off < received.size) {
                val n = proxy.inputStream.read(received, off, received.size - off)
                assertTrue("Unexpected EOF at $off", n > 0)
                off += n
            }
            assertArrayEquals(part1 + part2, received)
            peer.close()
        } finally {
            proxy.close()
            server.close()
            acceptThread.join(1000)
        }
    }

    @Test
    fun wsFrameRejectsFragmentedControlAndUnexpectedContinuationFrames() {
        // Fragmented PING (fin=0, opcode=0x9) violates RFC 6455 §5.5.
        val fragPing = byteArrayOf(WsFrame.OP_PING.toByte(), 0)
        try {
            WsFrame.readMessage(java.io.ByteArrayInputStream(fragPing))
            org.junit.Assert.fail("Expected IOException for fragmented control frame")
        } catch (_: java.io.IOException) {
            // expected
        }

        // Unexpected OP_CONTINUATION without an open fragmented message.
        val strayCont = byteArrayOf((0x80 or WsFrame.OP_CONTINUATION).toByte(), 1, 'x'.code.toByte())
        try {
            WsFrame.readMessage(java.io.ByteArrayInputStream(strayCont))
            org.junit.Assert.fail("Expected IOException for stray continuation frame")
        } catch (_: java.io.IOException) {
            // expected
        }
    }

    @Test
    fun relayProxyProbeAliveDetectsHealthyAndBlackholedSocketsFast() {
        // 1. Healthy peer answers OP_PING with OP_PONG -> probeAlive returns true quickly.
        val healthyServer = java.net.ServerSocket(0, 1, java.net.InetAddress.getByName("127.0.0.1"))
        val healthyAccepted = java.util.concurrent.CompletableFuture<java.net.Socket>()
        val healthyAccept = Thread {
            try { healthyAccepted.complete(healthyServer.accept()) } catch (t: Throwable) { healthyAccepted.completeExceptionally(t) }
        }.apply { isDaemon = true; start() }
        val dummyConn = Connection("", 22, "dev", validPin, "", "", ConnectionMode.RELAY, "https://cloud.example", "", "h1", "tok")
        val healthyProxy = RelayProxy(
            config = dummyConn,
            readTimeoutMs = 5_000,
            pingIntervalMs = 0,
            openWebSocketFn = { _, _ ->
                val s = java.net.Socket("127.0.0.1", healthyServer.localPort)
                RelayWebSocket(s, s.getInputStream().buffered(), s.getOutputStream())
            },
        )
        var pongThread: Thread? = null
        try {
            healthyProxy.connect(null, "127.0.0.1", 22, 2_000)
            val peer = healthyAccepted.get(3, java.util.concurrent.TimeUnit.SECONDS)
            pongThread = Thread {
                try {
                    val pin = peer.getInputStream().buffered()
                    val pout = peer.getOutputStream()
                    while (true) {
                        val f = WsFrame.readMessage(pin) ?: break
                        if (f.first == WsFrame.OP_PING) WsFrame.write(pout, WsFrame.OP_PONG, f.second, masked = false)
                    }
                } catch (_: Exception) {}
            }.apply { isDaemon = true; start() }
            assertTrue("Expected probeAlive true when peer answers PONG", healthyProxy.probeAlive(timeoutMs = 1_500))
            peer.close()
        } finally {
            healthyProxy.close()
            healthyServer.close()
            healthyAccept.join(1000)
            pongThread?.join(1000)
        }

        // 2. Silently blackholed peer ignores OP_PING -> probeAlive returns false and closes proxy within timeout.
        val deadServer = java.net.ServerSocket(0, 1, java.net.InetAddress.getByName("127.0.0.1"))
        val deadAccepted = java.util.concurrent.CompletableFuture<java.net.Socket>()
        val deadAccept = Thread {
            try { deadAccepted.complete(deadServer.accept()) } catch (t: Throwable) { deadAccepted.completeExceptionally(t) }
        }.apply { isDaemon = true; start() }
        val deadProxy = RelayProxy(
            config = dummyConn,
            readTimeoutMs = 30_000,
            pingIntervalMs = 0,
            openWebSocketFn = { _, _ ->
                val s = java.net.Socket("127.0.0.1", deadServer.localPort)
                RelayWebSocket(s, s.getInputStream().buffered(), s.getOutputStream())
            },
        )
        try {
            deadProxy.connect(null, "127.0.0.1", 22, 2_000)
            val peer = deadAccepted.get(3, java.util.concurrent.TimeUnit.SECONDS)
            val t0 = System.currentTimeMillis()
            assertFalse("Expected probeAlive false on blackholed socket", deadProxy.probeAlive(timeoutMs = 300))
            val elapsed = System.currentTimeMillis() - t0
            assertTrue("Expected fast timeout around 300ms, got ${elapsed}ms", elapsed in 250..2000)
            assertEquals(-1, runCatching { deadProxy.inputStream.read() }.getOrDefault(-1))
            assertFalse("Closed proxy must fail subsequent probe immediately", deadProxy.probeAlive(timeoutMs = 100))
            peer.close()
        } finally {
            deadProxy.close()
            deadServer.close()
            deadAccept.join(1000)
        }
    }

    @Test
    fun relayProxyProbeAliveReturnsFalseOnServerCloseFrame() {
        val server = java.net.ServerSocket(0, 1, java.net.InetAddress.getByName("127.0.0.1"))
        val accepted = java.util.concurrent.CompletableFuture<java.net.Socket>()
        val acceptThread = Thread {
            try { accepted.complete(server.accept()) } catch (t: Throwable) { accepted.completeExceptionally(t) }
        }.apply { isDaemon = true; start() }
        val dummyConn = Connection("", 22, "dev", validPin, "", "", ConnectionMode.RELAY, "https://cloud.example", "", "h1", "tok")
        val proxy = RelayProxy(
            config = dummyConn,
            readTimeoutMs = 5_000,
            pingIntervalMs = 0,
            openWebSocketFn = { _, _ ->
                val s = java.net.Socket("127.0.0.1", server.localPort)
                RelayWebSocket(s, s.getInputStream().buffered(), s.getOutputStream())
            },
        )
        var closeResponder: Thread? = null
        try {
            proxy.connect(null, "127.0.0.1", 22, 2_000)
            val peer = accepted.get(3, java.util.concurrent.TimeUnit.SECONDS)
            closeResponder = Thread {
                try {
                    val pin = peer.getInputStream().buffered()
                    val pout = peer.getOutputStream()
                    val f = WsFrame.readMessage(pin)
                    if (f != null && f.first == WsFrame.OP_PING) {
                        WsFrame.write(pout, WsFrame.OP_CLOSE, ByteArray(0), masked = false)
                    }
                } catch (_: Exception) {}
            }.apply { isDaemon = true; start() }
            assertFalse("OP_CLOSE must NOT be treated as healthy PONG", proxy.probeAlive(timeoutMs = 1_500))
            peer.close()
        } finally {
            proxy.close()
            server.close()
            acceptThread.join(1000)
            closeResponder?.join(1000)
        }
    }
}
