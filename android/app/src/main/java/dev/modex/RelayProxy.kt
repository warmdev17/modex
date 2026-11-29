package dev.modex

import com.jcraft.jsch.Proxy
import com.jcraft.jsch.SocketFactory
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.io.PipedInputStream
import java.io.PipedOutputStream
import java.net.Socket

/**
 * JSch Proxy that tunnels an end-to-end encrypted SSH session (exec + SFTP)
 * through a Modex Cloud Edge Relay binary WebSocket.
 */
internal class RelayProxy(
    private val config: Connection,
    private val onTunnelReady: () -> Unit = {},
) : Proxy {
    @Volatile private var ws: RelayWebSocket? = null
    @Volatile private var closed = false
    private var pipeIn: PipedInputStream? = null
    private var pipeOut: PipedOutputStream? = null
    private var readerThread: Thread? = null
    private var outStream: OutputStream? = null

    override fun connect(socketFactory: SocketFactory?, host: String?, port: Int, timeout: Int) {
        val effectiveTimeout = if (timeout > 0) timeout else 15_000
        val (wsUri, tlsPin) = RelayClient.resolveConnectTarget(
            controlUrl = config.relayUrl,
            tlsPin = config.relayTlsPin,
            hostId = config.relayHostId,
            token = config.relayToken,
            timeoutMs = minOf(effectiveTimeout, 8_000),
        )
        val socket = RelayClient.openWebSocket(wsUri, tlsPin, config.relayToken, effectiveTimeout)
        ws = socket

        val incoming = PipedInputStream(64 * 1024)
        val writer = PipedOutputStream(incoming)
        pipeIn = incoming
        pipeOut = writer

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
                    pos += chunk
                    remaining -= chunk
                }
            }

            override fun close() = this@RelayProxy.close()
        }

        readerThread = Thread({
            try {
                while (!closed) {
                    val frame = WsFrame.readMessage(socket.input) ?: break
                    when (frame.first) {
                        WsFrame.OP_BINARY -> {
                            if (frame.second.isNotEmpty()) {
                                writer.write(frame.second)
                                writer.flush()
                            }
                        }
                        WsFrame.OP_PING -> socket.sendPong(frame.second)
                        WsFrame.OP_CLOSE -> break
                    }
                }
            } catch (_: Exception) {
            } finally {
                runCatching { writer.close() }
                runCatching { socket.close() }
            }
        }, "modex-relay-reader").apply { isDaemon = true; start() }

        onTunnelReady()
    }

    override fun getInputStream(): InputStream = pipeIn ?: throw IOException("Relay not connected")

    override fun getOutputStream(): OutputStream = outStream ?: throw IOException("Relay not connected")

    override fun getSocket(): Socket? = null

    override fun close() {
        closed = true
        runCatching { ws?.close() }
        runCatching { pipeOut?.close() }
        runCatching { pipeIn?.close() }
        readerThread?.interrupt()
    }
}
