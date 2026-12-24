package dev.modex

import com.jcraft.jsch.Proxy
import com.jcraft.jsch.SocketFactory
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.io.PipedInputStream
import java.io.PipedOutputStream
import java.net.Socket
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference

/**
 * JSch Proxy that tunnels an end-to-end encrypted SSH session (exec + SFTP)
 * through a Modex Cloud Edge Relay binary WebSocket.
 *
 * Inbound WebSocket frames are decoupled from the JSch PipedInputStream via a
 * bounded queue + dedicated pipe writer thread so control frames (OP_PING/OP_CLOSE)
 * are never head-of-line blocked by a momentarily full pipe, and a bounded socket
 * read timeout detects half-open/blackholed relay tunnels (where JSch's
 * serverAliveInterval cannot apply because [getSocket] returns null).
 */
internal fun nextRelayPingDelayMs(
    appInForeground: Boolean,
    basePingMs: Int,
    backgroundPingMs: Int,
    lastTrafficAtMs: Long,
    nowMs: Long,
): Long {
    val targetMs = (if (appInForeground) basePingMs else maxOf(basePingMs, backgroundPingMs))
        .toLong()
        .coerceAtLeast(1L)
    val elapsed = (nowMs - lastTrafficAtMs).coerceAtLeast(0L)
    if (elapsed >= targetMs) return 0L
    return (targetMs - elapsed).coerceAtLeast(1L)
}

internal class RelayProxy(
    private val config: Connection,
    private val readTimeoutMs: Int = DEFAULT_READ_TIMEOUT_MS,
    private val pingIntervalMs: Int = DEFAULT_PING_INTERVAL_MS,
    private val backgroundPingIntervalMs: Int =
        if (pingIntervalMs == DEFAULT_PING_INTERVAL_MS) DEFAULT_BACKGROUND_PING_INTERVAL_MS else pingIntervalMs,
    private val maxQueuedBytes: Int = DEFAULT_MAX_QUEUED_BYTES,
    private val openWebSocketFn: ((Connection, Int) -> RelayWebSocket)? = null,
    private val isForeground: () -> Boolean = { true },
    private val onTunnelReady: () -> Unit = {},
) : Proxy {
    @Volatile private var ws: RelayWebSocket? = null
    private val activeConnectingSocket = AtomicReference<Socket?>(null)
    @Volatile private var closed = false
    @Volatile private var readerStopped = false
    @Volatile private var pipeIn: PipedInputStream? = null
    @Volatile private var pipeOut: PipedOutputStream? = null
    @Volatile private var readerThread: Thread? = null
    @Volatile private var pipeThread: Thread? = null
    @Volatile private var pingThread: Thread? = null
    @Volatile private var outStream: OutputStream? = null
    @Volatile private var inboundQueue: LinkedBlockingQueue<ByteArray>? = null
    private val inboundFrames = AtomicLong(0L)
    private val lastTrafficAtMs = AtomicLong(0L)
    private val inboundSignal = Object()
    private val pingWake = Object()

    private fun markInboundActivity() {
        lastTrafficAtMs.set(System.currentTimeMillis())
        inboundFrames.incrementAndGet()
        synchronized(inboundSignal) { inboundSignal.notifyAll() }
    }

    internal fun notifyForegroundChanged() {
        synchronized(pingWake) { pingWake.notifyAll() }
    }

    override fun connect(socketFactory: SocketFactory?, host: String?, port: Int, timeout: Int) {
        if (closed) throw IOException("Relay closed before connect")
        val effectiveTimeout = if (timeout > 0) timeout else 15_000
        val socket = if (openWebSocketFn != null) {
            openWebSocketFn.invoke(config, effectiveTimeout)
        } else {
            defaultOpenWebSocket(config, effectiveTimeout) { candidate ->
                activeConnectingSocket.set(candidate)
                if (closed) runCatching { candidate.close() }
            }
        }
        activeConnectingSocket.set(null)
        if (closed) {
            socket.closeSocketQuietly()
            throw IOException("Relay closed during connect")
        }
        if (readTimeoutMs > 0) {
            socket.setReadTimeout(readTimeoutMs)
        }
        ws = socket

        val incoming = PipedInputStream(PIPE_BUFFER_BYTES)
        val writer = PipedOutputStream(incoming)
        val queue = LinkedBlockingQueue<ByteArray>()
        val queuedBytes = AtomicInteger(0)
        pipeIn = incoming
        pipeOut = writer
        inboundQueue = queue

        outStream = object : OutputStream() {
            private val single = ByteArray(1)
            override fun write(b: Int) {
                single[0] = b.toByte()
                write(single, 0, 1)
            }

            override fun write(b: ByteArray, off: Int, len: Int) {
                if (closed) throw IOException("Relay stream closed")
                var pos = off
                var remaining = len
                while (remaining > 0) {
                    val chunk = minOf(remaining, 32 * 1024)
                    socket.sendBinary(b, pos, chunk)
                    lastTrafficAtMs.set(System.currentTimeMillis())
                    pos += chunk
                    remaining -= chunk
                }
            }

            override fun close() = this@RelayProxy.close()
        }

        pipeThread = Thread({
            try {
                while (!closed) {
                    val chunk = queue.take()
                    if (chunk === END_OF_STREAM || closed) break
                    queuedBytes.addAndGet(-chunk.size)
                    writer.write(chunk)
                    if (queue.isEmpty()) writer.flush()
                }
            } catch (_: Exception) {
            } finally {
                closed = true
                synchronized(pingWake) { pingWake.notifyAll() }
                pingThread?.interrupt()
                runCatching { writer.close() }
                runCatching { socket.closeSocketQuietly() }
            }
        }, "modex-relay-pipe").apply { isDaemon = true; start() }

        readerThread = Thread({
            var abnormal = false
            try {
                while (!closed) {
                    val frame = WsFrame.readMessage(socket.input) { ctrlOp, ctrlPayload ->
                        if (ctrlOp == WsFrame.OP_PING) {
                            markInboundActivity()
                            socket.sendPong(ctrlPayload)
                        } else if (ctrlOp == WsFrame.OP_PONG) {
                            markInboundActivity()
                        }
                    } ?: break
                    when (frame.first) {
                        WsFrame.OP_BINARY -> {
                            markInboundActivity()
                            val payload = frame.second
                            if (payload.isNotEmpty()) {
                                if (queuedBytes.addAndGet(payload.size) > maxQueuedBytes) {
                                    abnormal = true
                                    break
                                }
                                queue.put(payload)
                            }
                        }
                        WsFrame.OP_PING -> {
                            markInboundActivity()
                            socket.sendPong(frame.second)
                        }
                        WsFrame.OP_PONG -> markInboundActivity()
                        WsFrame.OP_CLOSE -> break
                    }
                }
            } catch (_: Exception) {
                abnormal = true
            } finally {
                readerStopped = true
                synchronized(pingWake) { pingWake.notifyAll() }
                pingThread?.interrupt()
                if (abnormal) {
                    closed = true
                    pipeThread?.interrupt()
                }
                queue.offer(END_OF_STREAM)
                socket.closeSocketQuietly()
                synchronized(inboundSignal) { inboundSignal.notifyAll() }
            }
        }, "modex-relay-reader").apply { isDaemon = true; start() }

        if (pingIntervalMs > 0) {
            lastTrafficAtMs.set(System.currentTimeMillis())
            pingThread = Thread({
                try {
                    while (!closed) {
                        val waitMs = nextRelayPingDelayMs(
                            appInForeground = isForeground(),
                            basePingMs = pingIntervalMs,
                            backgroundPingMs = backgroundPingIntervalMs,
                            lastTrafficAtMs = lastTrafficAtMs.get(),
                            nowMs = System.currentTimeMillis(),
                        )
                        if (waitMs > 0L) {
                            synchronized(pingWake) {
                                if (!closed) pingWake.wait(waitMs)
                            }
                            continue
                        }
                        if (closed) break
                        socket.sendPing()
                        lastTrafficAtMs.set(System.currentTimeMillis())
                    }
                } catch (_: InterruptedException) {
                } catch (_: Exception) {
                    if (!closed) {
                        closed = true
                        socket.closeSocketQuietly()
                        readerThread?.interrupt()
                        pipeThread?.interrupt()
                    }
                }
            }, "modex-relay-ping").apply { isDaemon = true; start() }
        }

        onTunnelReady()
    }

    override fun getInputStream(): InputStream = pipeIn ?: throw IOException("Relay not connected")

    override fun getOutputStream(): OutputStream = outStream ?: throw IOException("Relay not connected")

    override fun getSocket(): Socket? = null

    /**
     * Actively verifies the relay tunnel by sending an immediate WebSocket OP_PING and waiting
     * up to [timeoutMs] for an inbound PONG/frame. If the old network interface is silently
     * blackholed (common on 5G <-> Wi-Fi handoffs), closes the dead socket immediately so
     * auto-reconnect can re-establish on the new network without waiting for the 25s-75s timers.
     */
    internal fun probeAlive(timeoutMs: Long = 4_000L): Boolean {
        val socket = ws ?: return false
        if (closed || readerStopped) return false
        val before = inboundFrames.get()
        val pingFailed = AtomicBoolean(false)
        // Dispatch OP_PING asynchronously so a wedged writeLock or full TCP send window
        // can never block probeAlive past timeoutMs.
        Thread({
            if (runCatching { socket.sendPing() }.isFailure) {
                pingFailed.set(true)
                close()
            }
        }, "modex-relay-probe-ping").apply { isDaemon = true; start() }
        val deadline = System.nanoTime() + timeoutMs.coerceAtLeast(100L) * 1_000_000L
        synchronized(inboundSignal) {
            while (!closed && !readerStopped && !pingFailed.get() && inboundFrames.get() == before) {
                val remainingMs = (deadline - System.nanoTime()) / 1_000_000L
                if (remainingMs <= 0L) break
                try {
                    inboundSignal.wait(remainingMs)
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                    return !closed && !readerStopped && inboundFrames.get() > before
                }
            }
        }
        if (closed || readerStopped || pingFailed.get()) {
            close()
            return false
        }
        if (inboundFrames.get() > before) return true
        close()
        return false
    }

    override fun close() {
        closed = true
        inboundQueue?.offer(END_OF_STREAM)
        synchronized(inboundSignal) { inboundSignal.notifyAll() }
        synchronized(pingWake) { pingWake.notifyAll() }
        activeConnectingSocket.getAndSet(null)?.let { runCatching { it.close() } }
        runCatching { ws?.closeSocketQuietly() }
        runCatching { pipeOut?.close() }
        runCatching { pipeIn?.close() }
        pingThread?.interrupt()
        readerThread?.interrupt()
        pipeThread?.interrupt()
    }

    companion object {
        // Activity-aware pings run every 35s in foreground / 50s in background (RFC 6455 PONG keeps
        // idle relays alive); 110s read timeout tolerates 2 missed probes while aborting dead sockets.
        internal const val DEFAULT_READ_TIMEOUT_MS = 110_000
        internal const val DEFAULT_PING_INTERVAL_MS = 35_000
        internal const val DEFAULT_BACKGROUND_PING_INTERVAL_MS = 50_000
        internal const val DEFAULT_MAX_QUEUED_BYTES = 4 * 1024 * 1024
        private const val PIPE_BUFFER_BYTES = 256 * 1024
        private val END_OF_STREAM = ByteArray(0)

        private fun defaultOpenWebSocket(
            config: Connection,
            effectiveTimeout: Int,
            onSocketCreated: ((Socket) -> Unit)? = null,
        ): RelayWebSocket {
            val (wsUri, tlsPin) = RelayClient.resolveConnectTarget(
                controlUrl = config.relayUrl,
                tlsPin = config.relayTlsPin,
                hostId = config.relayHostId,
                token = config.relayToken,
                timeoutMs = minOf(effectiveTimeout, 8_000),
                onSocketCreated = onSocketCreated,
            )
            return RelayClient.openWebSocket(wsUri, tlsPin, config.relayToken, effectiveTimeout, onSocketCreated)
        }
    }
}
