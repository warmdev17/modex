package dev.modex

import java.io.BufferedInputStream
import android.annotation.SuppressLint
import java.io.ByteArrayOutputStream
import java.io.EOFException
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.Socket
import java.net.URI
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.security.SecureRandom
import java.security.cert.X509Certificate
import java.util.Base64
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import javax.net.ssl.SNIHostName
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLSocket
import javax.net.ssl.SSLSocketFactory
import javax.net.ssl.X509TrustManager
import org.json.JSONObject

internal data class RelayPop(
    val id: String,
    val region: String,
    val wsUrl: String,
    val pingUrl: String,
    val tlsPin: String,
    val healthy: Boolean,
)

internal class RelayConnectException(val code: String, message: String) : IOException(message)

internal fun classifyRelaySocketConnectFailure(
    err: Throwable,
    networkStatus: DeviceNetworkStatus,
): RelayConnectException {
    if (!networkStatus.hasValidatedInternet) {
        return RelayConnectException("offline_network", "No internet access.")
    }
    val msg = err.message.orEmpty().lowercase()
    if (err is java.net.SocketTimeoutException || "timed out" in msg) {
        return RelayConnectException("timeout", "Relay connection timed out.")
    }
    return RelayConnectException("connect", "Could not connect to Modex Cloud Relay.")
}

internal fun classifyTlsHandshakeFailure(
    err: Throwable,
    networkStatus: DeviceNetworkStatus,
): RelayConnectException {
    val chain = generateSequence(err) { it.cause }.take(12).toList()
    chain.firstOrNull { it is RelayConnectException }?.let { return it as RelayConnectException }
    val networkLike = chain.any { cause ->
        cause is java.net.SocketTimeoutException ||
            cause is EOFException ||
            cause is java.net.SocketException ||
            cause is java.net.UnknownHostException ||
            cause is java.net.ConnectException ||
            cause is java.net.NoRouteToHostException ||
            cause.message.orEmpty().lowercase().let { m ->
                "timed out" in m ||
                    "connection reset" in m ||
                    "broken pipe" in m ||
                    "connection abort" in m ||
                    "network is unreachable" in m ||
                    "software caused" in m
            }
    }
    if (networkLike) {
        return if (!networkStatus.hasValidatedInternet) {
            RelayConnectException("offline_network", "No internet access.")
        } else {
            RelayConnectException("timeout", "Relay connection timed out.")
        }
    }
    if (!networkStatus.hasValidatedInternet) {
        return RelayConnectException("offline_network", "No internet access or network login page blocked the connection.")
    }
    return RelayConnectException("tls", "Relay TLS handshake failed.")
}

internal fun certFingerprint(der: ByteArray): String {
    val digest = MessageDigest.getInstance("SHA-256").digest(der)
    return "SHA256:" + Base64.getEncoder().withoutPadding().encodeToString(digest)
}

internal fun selectBestPop(
    clientRtts: Map<String, Int>,
    hostRtts: Map<String, Int>,
    homePop: String,
    pops: List<RelayPop>,
): RelayPop? {
    val healthy = pops.filter { it.healthy && it.id.isNotBlank() && it.wsUrl.isNotBlank() }
    if (healthy.isEmpty()) return null
    if (healthy.size == 1) return healthy.first()
    val missingPenalty = 10_000
    val homeBonus = 10
    fun score(pop: RelayPop): Int {
        val c = clientRtts[pop.id]?.takeIf { it >= 0 } ?: missingPenalty
        val h = hostRtts[pop.id]?.takeIf { it >= 0 } ?: if (hostRtts.isEmpty()) 0 else 500
        val total = c + h
        return if (pop.id == homePop && total >= homeBonus) total - homeBonus else total
    }
    return healthy.minWith(compareBy<RelayPop> { score(it) }.thenBy { it.id })
}

internal fun isLoopbackHost(host: String): Boolean {
    val normalized = host.trim().lowercase().removePrefix("[").removeSuffix("]")
    if (normalized == "localhost" || normalized == "127.0.0.1" || normalized == "::1") return true
    return try {
        InetAddress.getByName(normalized).isLoopbackAddress
    } catch (_: Exception) {
        false
    }
}

internal fun probeTcpReachable(host: String, port: Int, timeoutMs: Int = 800): Boolean {
    if (host.isBlank() || port !in 1..65535) return false
    return try {
        Socket().use { s ->
            s.tcpNoDelay = true
            s.connect(InetSocketAddress(host, port), timeoutMs)
            true
        }
    } catch (_: Exception) {
        false
    }
}

internal object WsFrame {
    const val OP_CONTINUATION = 0x0
    const val OP_TEXT = 0x1
    const val OP_BINARY = 0x2
    const val OP_CLOSE = 0x8
    const val OP_PING = 0x9
    const val OP_PONG = 0xA

    fun write(
        out: OutputStream,
        opcode: Int,
        payload: ByteArray,
        offset: Int = 0,
        length: Int = payload.size - offset,
        masked: Boolean = true,
    ) {
        val lenHeaderSize = when {
            length < 126 -> 2
            length <= 0xFFFF -> 4
            else -> 10
        }
        val headerSize = lenHeaderSize + if (masked) 4 else 0
        val frame = ByteArray(headerSize + length)
        var pos = 0
        frame[pos++] = (0x80 or (opcode and 0x0F)).toByte()
        val maskBit = if (masked) 0x80 else 0
        when {
            length < 126 -> frame[pos++] = (maskBit or length).toByte()
            length <= 0xFFFF -> {
                frame[pos++] = (maskBit or 126).toByte()
                frame[pos++] = ((length ushr 8) and 0xFF).toByte()
                frame[pos++] = (length and 0xFF).toByte()
            }
            else -> {
                frame[pos++] = (maskBit or 127).toByte()
                val len64 = length.toLong()
                for (shift in 56 downTo 0 step 8) {
                    frame[pos++] = ((len64 ushr shift) and 0xFFL).toByte()
                }
            }
        }
        if (masked) {
            val maskInt = java.util.concurrent.ThreadLocalRandom.current().nextInt()
            val m0 = (maskInt ushr 24) and 0xFF
            val m1 = (maskInt ushr 16) and 0xFF
            val m2 = (maskInt ushr 8) and 0xFF
            val m3 = maskInt and 0xFF
            frame[pos++] = m0.toByte()
            frame[pos++] = m1.toByte()
            frame[pos++] = m2.toByte()
            frame[pos++] = m3.toByte()
            val maskBytes = intArrayOf(m0, m1, m2, m3)
            for (i in 0 until length) {
                frame[pos + i] = (payload[offset + i].toInt() xor maskBytes[i and 3]).toByte()
            }
        } else if (length > 0) {
            System.arraycopy(payload, offset, frame, pos, length)
        }
        out.write(frame)
        out.flush()
    }

    private fun readFully(input: InputStream, buf: ByteArray): Boolean {
        var read = 0
        while (read < buf.size) {
            val n = input.read(buf, read, buf.size - read)
            if (n < 0) {
                if (read == 0) return false
                throw EOFException("Truncated WebSocket frame")
            }
            read += n
        }
        return true
    }

    fun readMessage(
        input: InputStream,
        maxBytes: Int = 4 * 1024 * 1024,
        onControl: ((Int, ByteArray) -> Unit)? = null,
    ): Pair<Int, ByteArray>? {
        var messageOpcode = -1
        var accumulated: ByteArrayOutputStream? = null
        val hdr = ByteArray(2)
        while (true) {
            if (!readFully(input, hdr)) return null
            val b0 = hdr[0].toInt() and 0xFF
            val b1 = hdr[1].toInt() and 0xFF
            val fin = (b0 and 0x80) != 0
            val opcode = b0 and 0x0F
            val masked = (b1 and 0x80) != 0
            var length = (b1 and 0x7F).toLong()
            if (length == 126L) {
                val ext = ByteArray(2)
                if (!readFully(input, ext)) throw EOFException("Truncated length")
                length = (((ext[0].toInt() and 0xFF) shl 8) or (ext[1].toInt() and 0xFF)).toLong()
            } else if (length == 127L) {
                val ext = ByteArray(8)
                if (!readFully(input, ext)) throw EOFException("Truncated 64-bit length")
                length = 0L
                for (i in 0 until 8) {
                    length = (length shl 8) or (ext[i].toLong() and 0xFFL)
                }
            }
            if (length < 0 || length > maxBytes) {
                throw IOException("WebSocket frame exceeds limit")
            }
            val mask = if (masked) ByteArray(4).also { if (!readFully(input, it)) throw EOFException("Truncated mask") } else null
            val data = ByteArray(length.toInt())
            if (data.isNotEmpty() && !readFully(input, data)) throw EOFException("Truncated payload")
            if (mask != null) {
                for (i in data.indices) {
                    data[i] = (data[i].toInt() xor mask[i and 3].toInt()).toByte()
                }
            }
            // RFC 6455 §5.4–5.5: control frames must be unfragmented (<= 125 bytes) and may be
            // interleaved inside fragmented data messages without discarding accumulated fragments.
            if (opcode >= 0x8) {
                if (!fin || length > 125) throw IOException("Invalid WebSocket control frame")
                if (opcode == OP_CLOSE || messageOpcode == -1) return opcode to data
                onControl?.invoke(opcode, data)
                continue
            }
            if (messageOpcode == -1) {
                if (opcode == OP_CONTINUATION) throw IOException("Unexpected continuation frame")
                if (fin) return opcode to data
                messageOpcode = opcode
                accumulated = ByteArrayOutputStream(data.size * 2).apply { write(data) }
            } else {
                if (opcode != OP_CONTINUATION) throw IOException("Expected continuation frame")
                val acc = accumulated ?: throw IOException("Unexpected continuation frame")
                if (acc.size() + data.size > maxBytes) throw IOException("WebSocket message exceeds limit")
                acc.write(data)
                if (fin) return messageOpcode to acc.toByteArray()
            }
        }
    }
}

internal class RelayWebSocket(
    private val socket: Socket,
    val input: InputStream,
    val output: OutputStream,
    private val underlyingSocket: Socket? = null,
) {
    private val writeLock = Any()

    fun sendBinary(bytes: ByteArray, offset: Int, length: Int) = synchronized(writeLock) {
        WsFrame.write(output, WsFrame.OP_BINARY, bytes, offset, length, masked = true)
    }

    fun setReadTimeout(timeoutMs: Int) {
        runCatching { socket.soTimeout = timeoutMs }
    }

    fun readMessage(maxBytes: Int = 512 * 1024, onControl: ((Int, ByteArray) -> Unit)? = null): Pair<Int, ByteArray>? =
        WsFrame.readMessage(input, maxBytes, onControl)

    fun sendPing(payload: ByteArray = ByteArray(0)) = synchronized(writeLock) {
        WsFrame.write(output, WsFrame.OP_PING, payload, 0, payload.size, masked = true)
    }

    fun sendPong(payload: ByteArray) = synchronized(writeLock) {
        WsFrame.write(output, WsFrame.OP_PONG, payload, 0, payload.size, masked = true)
    }

    fun sendClose() = synchronized(writeLock) {
        runCatching { WsFrame.write(output, WsFrame.OP_CLOSE, ByteArray(0), 0, 0, masked = true) }
    }

    fun closeSocketQuietly() {
        // Close the raw TCP fd first when wrapping TLS so a stalled SSLSocket write / close_notify
        // cannot block teardown or contend on SSL record locks.
        val raw = underlyingSocket
        if (raw != null && raw !== socket) {
            runCatching { raw.close() }
        }
        runCatching { socket.close() }
    }

    fun close() {
        sendClose()
        closeSocketQuietly()
    }
}

internal object RelayClient {
    private const val WS_GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
    private data class CachedPops(val pops: List<RelayPop>, val clientRtts: Map<String, Int>, val expiresAtMs: Long)
    private val popCache = ConcurrentHashMap<String, CachedPops>()

    internal fun clearCache() = popCache.clear()

    // Intentional custom TrustManager for SHA-256 leaf-cert SPKI pinning when tlsPin is supplied;
    // falls back to the platform default SSLSocketFactory when tlsPin is blank.
    @SuppressLint("CustomX509TrustManager")
    private fun sslFactory(tlsPin: String): SSLSocketFactory {
        val cleanPin = tlsPin.trim()
        if (cleanPin.isEmpty()) return SSLSocketFactory.getDefault() as SSLSocketFactory
        val tm = object : X509TrustManager {
            override fun checkClientTrusted(chain: Array<out X509Certificate>?, authType: String?) = Unit
            override fun checkServerTrusted(chain: Array<out X509Certificate>?, authType: String?) {
                val leaf = chain?.firstOrNull() ?: throw RelayConnectException("tls", "Relay server sent no TLS certificate.")
                val actual = certFingerprint(leaf.encoded)
                if (!MessageDigest.isEqual(actual.toByteArray(StandardCharsets.UTF_8), cleanPin.toByteArray(StandardCharsets.UTF_8))) {
                    throw RelayConnectException("tls", "Relay TLS fingerprint does not match.")
                }
            }
            override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
        }
        return SSLContext.getInstance("TLS").apply { init(null, arrayOf(tm), SecureRandom()) }.socketFactory
    }

    internal fun openSocket(
        uri: URI,
        tlsPin: String,
        timeoutMs: Int,
        onSocketCreated: ((Socket) -> Unit)? = null,
    ): Socket = openSocketPair(uri, tlsPin, timeoutMs, onSocketCreated).first

    private fun openSocketPair(
        uri: URI,
        tlsPin: String,
        timeoutMs: Int,
        onSocketCreated: ((Socket) -> Unit)? = null,
    ): Pair<Socket, Socket?> {
        val scheme = uri.scheme?.lowercase() ?: throw RelayConnectException("config", "Relay URL must include https:// or wss://.")
        val secure = when (scheme) {
            "https", "wss" -> true
            "http", "ws" -> {
                if (!isLoopbackHost(uri.host.orEmpty())) {
                    throw RelayConnectException("config", "Relay URL must use https:// or wss://.")
                }
                false
            }
            else -> throw RelayConnectException("config", "Relay URL must use https:// or wss://.")
        }
        val host = uri.host?.takeIf { it.isNotBlank() } ?: throw RelayConnectException("config", "Invalid relay host.")
        val port = if (uri.port > 0) uri.port else if (secure) 443 else 80
        val raw = Socket()
        raw.tcpNoDelay = true
        raw.keepAlive = true
        raw.soTimeout = timeoutMs
        onSocketCreated?.invoke(raw)
        try {
            raw.connect(InetSocketAddress(host, port), timeoutMs)
        } catch (err: IOException) {
            runCatching { raw.close() }
            throw classifyRelaySocketConnectFailure(err, NetworkStatusSnapshot.current)
        }
        if (!secure) return raw to null

        val ssl = sslFactory(tlsPin).createSocket(raw, host, port, true) as SSLSocket
        ssl.tcpNoDelay = true
        ssl.keepAlive = true
        ssl.soTimeout = timeoutMs
        val params = ssl.sslParameters
        if (tlsPin.isBlank()) {
            params.endpointIdentificationAlgorithm = "HTTPS"
        }
        if (host.any { it.isLetter() }) {
            params.serverNames = listOf(SNIHostName(host))
        }
        ssl.sslParameters = params
        try {
            ssl.startHandshake()
        } catch (err: Exception) {
            runCatching { raw.close() }
            runCatching { ssl.close() }
            throw classifyTlsHandshakeFailure(err, NetworkStatusSnapshot.current)
        }
        return ssl to raw
    }

    private fun readHttpHeaders(input: BufferedInputStream): Pair<Int, Map<String, String>> {
        val headerBuf = ByteArrayOutputStream()
        var matched = 0
        while (headerBuf.size() < 16 * 1024) {
            val b = input.read()
            if (b < 0) throw EOFException("Relay closed connection during HTTP response")
            headerBuf.write(b)
            matched = when {
                (matched == 0 || matched == 2) && b == '\r'.code -> matched + 1
                (matched == 1 || matched == 3) && b == '\n'.code -> matched + 1
                b == '\r'.code -> 1
                else -> 0
            }
            if (matched == 4) break
        }
        if (matched != 4) throw IOException("Relay HTTP header too large")
        val text = headerBuf.toString("ISO-8859-1")
        val lines = text.split("\r\n").filter { it.isNotEmpty() }
        if (lines.isEmpty()) throw IOException("Empty HTTP status line")
        val statusParts = lines[0].split(" ", limit = 3)
        val status = statusParts.getOrNull(1)?.toIntOrNull() ?: throw IOException("Invalid HTTP status line")
        val headers = linkedMapOf<String, String>()
        for (i in 1 until lines.size) {
            val idx = lines[i].indexOf(':')
            if (idx > 0) {
                headers[lines[i].substring(0, idx).trim().lowercase()] = lines[i].substring(idx + 1).trim()
            }
        }
        return status to headers
    }

    private fun hostHeader(uri: URI): String {
        val defaultPort = if (uri.scheme.equals("https", true) || uri.scheme.equals("wss", true)) 443 else 80
        return if (uri.port > 0 && uri.port != defaultPort) "${uri.host}:${uri.port}" else uri.host
    }

    private fun readLineCrlf(input: BufferedInputStream): String {
        val buf = ByteArrayOutputStream()
        while (buf.size() < 4096) {
            val b = input.read()
            if (b < 0) break
            if (b == '\n'.code) break
            if (b != '\r'.code) buf.write(b)
        }
        return buf.toString("ISO-8859-1")
    }

    private fun readHttpBody(input: BufferedInputStream, headers: Map<String, String>, limit: Int = 256 * 1024): String {
        val bodyBytes = ByteArrayOutputStream()
        if (headers["transfer-encoding"]?.contains("chunked", ignoreCase = true) == true) {
            while (bodyBytes.size() < limit) {
                val sizeLine = readLineCrlf(input).substringBefore(';').trim()
                val chunkLen = sizeLine.toIntOrNull(16) ?: break
                if (chunkLen <= 0) break
                var rem = minOf(chunkLen, limit - bodyBytes.size())
                val buf = ByteArray(minOf(rem, 8192))
                while (rem > 0) {
                    val n = input.read(buf, 0, minOf(buf.size, rem))
                    if (n < 0) break
                    bodyBytes.write(buf, 0, n)
                    rem -= n
                }
                readLineCrlf(input)
            }
            return bodyBytes.toString("UTF-8")
        }
        val contentLen = headers["content-length"]?.toIntOrNull()
        if (contentLen != null && contentLen >= 0) {
            val buf = ByteArray(minOf(contentLen, 8192).coerceAtLeast(1))
            var rem = minOf(contentLen, limit)
            while (rem > 0) {
                val n = input.read(buf, 0, minOf(buf.size, rem))
                if (n < 0) break
                bodyBytes.write(buf, 0, n)
                rem -= n
            }
        } else {
            val buf = ByteArray(4096)
            while (bodyBytes.size() < limit) {
                val n = input.read(buf, 0, minOf(buf.size, limit - bodyBytes.size()))
                if (n < 0) break
                bodyBytes.write(buf, 0, n)
            }
        }
        return bodyBytes.toString("UTF-8")
    }

    internal fun httpJson(
        method: String,
        url: String,
        tlsPin: String,
        token: String?,
        bodyJson: String? = null,
        timeoutMs: Int = 10_000,
        onSocketCreated: ((Socket) -> Unit)? = null,
    ): Pair<Int, String> {
        val uri = URI(url)
        val path = buildString {
            append(uri.rawPath.ifBlank { "/" })
            if (!uri.rawQuery.isNullOrBlank()) append("?").append(uri.rawQuery)
        }
        val bodyBytes = bodyJson?.toByteArray(StandardCharsets.UTF_8)
        openSocket(uri, tlsPin, timeoutMs, onSocketCreated).use { socket ->
            val out = socket.getOutputStream()
            val req = buildString {
                append(method).append(' ').append(path).append(" HTTP/1.1\r\n")
                append("Host: ").append(hostHeader(uri)).append("\r\n")
                append("Accept: application/json\r\n")
                if (!token.isNullOrBlank()) append("Authorization: Bearer ").append(token).append("\r\n")
                if (bodyBytes != null) {
                    append("Content-Type: application/json; charset=utf-8\r\n")
                    append("Content-Length: ").append(bodyBytes.size).append("\r\n")
                }
                append("Connection: close\r\n\r\n")
            }
            out.write(req.toByteArray(StandardCharsets.ISO_8859_1))
            if (bodyBytes != null) out.write(bodyBytes)
            out.flush()
            val input = BufferedInputStream(socket.getInputStream(), 8192)
            val (status, headers) = readHttpHeaders(input)
            return status to readHttpBody(input, headers)
        }
    }

    internal fun httpGetJson(
        url: String,
        tlsPin: String,
        token: String?,
        timeoutMs: Int,
        onSocketCreated: ((Socket) -> Unit)? = null,
    ): Pair<Int, String> = httpJson("GET", url, tlsPin, token, null, timeoutMs, onSocketCreated)

    internal fun openNotificationWebSocket(
        url: String,
        tlsPin: String,
        token: String,
        connectTimeoutMs: Int = 15_000,
        readTimeoutMs: Int = 45_000,
    ): RelayWebSocket {
        val wsUrl = url.trim()
            .replaceFirst("https://", "wss://", true)
            .replaceFirst("http://", "ws://", true)
        return openWebSocket(URI(wsUrl), tlsPin, token, connectTimeoutMs).apply { setReadTimeout(readTimeoutMs) }
    }

    private fun normalizeControlBase(rawUrl: String): String {
        val trimmed = rawUrl.trim().trimEnd('/')
        return when {
            trimmed.startsWith("wss://", true) -> "https://" + trimmed.substring(6)
            trimmed.startsWith("ws://", true) -> "http://" + trimmed.substring(5)
            else -> trimmed
        }
    }

    private fun probePops(pops: List<RelayPop>, fallbackPin: String): Map<String, Int> {
        val results = ConcurrentHashMap<String, Int>()
        val targets = pops.filter { it.healthy && it.pingUrl.isNotBlank() }
        if (targets.size <= 1) return results
        val latch = CountDownLatch(targets.size)
        targets.forEach { pop ->
            Thread({
                try {
                    val pin = pop.tlsPin.ifBlank { fallbackPin }
                    val start = System.nanoTime()
                    val (status, _) = httpGetJson(pop.pingUrl, pin, null, 2500)
                    if (status == 200) {
                        val ms = ((System.nanoTime() - start) / 1_000_000L).toInt().coerceAtLeast(1)
                        results[pop.id] = ms
                    }
                } catch (_: Exception) {
                } finally {
                    latch.countDown()
                }
            }, "modex-pop-probe-${pop.id}").apply { isDaemon = true; start() }
        }
        latch.await(3, TimeUnit.SECONDS)
        return results
    }

    internal fun resolveConnectTarget(
        controlUrl: String,
        tlsPin: String,
        hostId: String,
        token: String,
        timeoutMs: Int = 8000,
        onSocketCreated: ((Socket) -> Unit)? = null,
    ): Pair<URI, String> {
        val base = normalizeControlBase(controlUrl)
        val cacheKey = "$base|$tlsPin"
        val now = System.currentTimeMillis()
        var cached = popCache[cacheKey]?.takeIf { it.expiresAtMs > now }
        if (cached == null) {
            try {
                val (status, body) = httpGetJson("$base/v1/relays", tlsPin, token, timeoutMs, onSocketCreated)
                if (status == 401) throw RelayConnectException("auth", "Relay token was rejected.")
                if (status == 200) {
                    val json = JSONObject(body)
                    val arr = json.optJSONArray("relays")
                    val pops = buildList {
                        if (arr != null) {
                            for (i in 0 until arr.length()) {
                                val item = arr.getJSONObject(i)
                                add(
                                    RelayPop(
                                        id = item.optString("id"),
                                        region = item.optString("region"),
                                        wsUrl = item.optString("ws_url"),
                                        pingUrl = item.optString("ping_url"),
                                        tlsPin = item.optString("tls_pin"),
                                        healthy = item.optBoolean("healthy", true),
                                    )
                                )
                            }
                        }
                    }
                    val ttlMs = (json.optInt("ttl_seconds", 300).coerceIn(30, 3600)) * 1000L
                    val rtts = probePops(pops, tlsPin)
                    cached = CachedPops(pops, rtts, now + ttlMs)
                    popCache[cacheKey] = cached
                }
            } catch (err: RelayConnectException) {
                throw err
            } catch (_: Exception) {
                // Fall back to direct control URL as POP when catalog fetch fails transiently.
            }
        }

        var chosenWsBase = base.replaceFirst("https://", "wss://", true).replaceFirst("http://", "ws://", true)
        var effectivePin = tlsPin
        fun pinFor(popUrl: String, popPin: String): String {
            if (popPin.isNotBlank()) return popPin
            val popHost = runCatching { URI(popUrl).host.orEmpty() }.getOrDefault("")
            val baseHost = runCatching { URI(base).host.orEmpty() }.getOrDefault("")
            return if (popHost.isNotBlank() && popHost.equals(baseHost, ignoreCase = true)) tlsPin else ""
        }
        val pops = cached?.pops.orEmpty()
        if (pops.size == 1 && pops[0].healthy && pops[0].wsUrl.isNotBlank()) {
            chosenWsBase = pops[0].wsUrl.trimEnd('/')
            effectivePin = pinFor(pops[0].wsUrl, pops[0].tlsPin)
        } else if (pops.size > 1) {
            var hostRtts = emptyMap<String, Int>()
            var homePop = ""
            runCatching {
                val (status, body) = httpGetJson("$base/v1/hosts", tlsPin, token, timeoutMs, onSocketCreated)
                if (status == 200) {
                    val hosts = JSONObject(body).optJSONArray("hosts")
                    if (hosts != null) {
                        for (i in 0 until hosts.length()) {
                            val h = hosts.getJSONObject(i)
                            if (h.optString("host_id") == hostId) {
                                homePop = h.optString("home_pop")
                                val rttObj = h.optJSONObject("pop_rtts_ms")
                                if (rttObj != null) {
                                    hostRtts = buildMap {
                                        rttObj.keys().forEach { k -> put(k, rttObj.optInt(k, -1)) }
                                    }
                                }
                                break
                            }
                        }
                    }
                }
            }
            val best = selectBestPop(cached?.clientRtts.orEmpty(), hostRtts, homePop, pops)
            if (best != null) {
                chosenWsBase = best.wsUrl.trimEnd('/')
                effectivePin = pinFor(best.wsUrl, best.tlsPin)
            }
        }

        val encodedHost = URLEncoder.encode(hostId.trim(), "UTF-8")
        return URI("$chosenWsBase/v1/client/ws?host_id=$encodedHost") to effectivePin
    }

    internal fun openWebSocket(
        wsUri: URI,
        tlsPin: String,
        token: String,
        timeoutMs: Int = 15000,
        onSocketCreated: ((Socket) -> Unit)? = null,
    ): RelayWebSocket {
        val (socket, underlying) = openSocketPair(wsUri, tlsPin, timeoutMs, onSocketCreated)
        try {
            val nonce = ByteArray(16).also { SecureRandom().nextBytes(it) }
            val wsKey = Base64.getEncoder().encodeToString(nonce)
            val expectedAccept = Base64.getEncoder().encodeToString(
                MessageDigest.getInstance("SHA-1").digest((wsKey + WS_GUID).toByteArray(StandardCharsets.ISO_8859_1))
            )
            val path = buildString {
                append(wsUri.rawPath.ifBlank { "/" })
                if (!wsUri.rawQuery.isNullOrBlank()) append("?").append(wsUri.rawQuery)
            }
            val request = buildString {
                append("GET ").append(path).append(" HTTP/1.1\r\n")
                append("Host: ").append(hostHeader(wsUri)).append("\r\n")
                append("Upgrade: websocket\r\n")
                append("Connection: Upgrade\r\n")
                append("Sec-WebSocket-Key: ").append(wsKey).append("\r\n")
                append("Sec-WebSocket-Version: 13\r\n")
                append("Authorization: Bearer ").append(token).append("\r\n\r\n")
            }
            val output = socket.getOutputStream()
            output.write(request.toByteArray(StandardCharsets.ISO_8859_1))
            output.flush()

            val input = BufferedInputStream(socket.getInputStream(), 32 * 1024)
            val (status, headers) = readHttpHeaders(input)
            if (status != 101) {
                val (code, msg) = when (status) {
                    401 -> "auth" to "Relay token was rejected."
                    403 -> "forbidden" to "This relay token cannot access the selected host."
                    429 -> "limit" to "Relay stream limit reached for this host."
                    503 -> "offline" to "Remote host is offline on Modex Cloud Relay."
                    502, 504 -> "target" to "Remote host is online on relay, but its local SSH service did not answer."
                    else -> "connect" to "Relay rejected connection (HTTP $status)."
                }
                throw RelayConnectException(code, msg)
            }
            val accept = headers["sec-websocket-accept"].orEmpty()
            if (!MessageDigest.isEqual(accept.toByteArray(StandardCharsets.ISO_8859_1), expectedAccept.toByteArray(StandardCharsets.ISO_8859_1))) {
                throw RelayConnectException("connect", "Relay returned an invalid WebSocket handshake.")
            }
            // Clear connect timeout for long-lived interactive SSH sessions; SSH keepalive & heartbeat guard liveness.
            socket.soTimeout = 0
            return RelayWebSocket(socket, input, output, underlying)
        } catch (err: Exception) {
            runCatching { underlying?.close() }
            runCatching { socket.close() }
            if (err is RelayConnectException) throw err
            throw RelayConnectException("connect", "Could not open Modex Cloud Relay tunnel.")
        }
    }
}
