package dev.modex

import android.annotation.SuppressLint
import com.google.zxing.BarcodeFormat
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.LuminanceSource
import com.google.zxing.PlanarYUVLuminanceSource
import com.google.zxing.ReaderException
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader
import java.io.ByteArrayOutputStream
import java.io.EOFException
import java.io.IOException
import java.io.InputStream
import java.net.InetSocketAddress
import java.net.Socket
import java.net.URI
import java.net.URLDecoder
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.security.SecureRandom
import java.security.cert.X509Certificate
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference
import javax.net.ssl.SNIHostName
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLSocket
import javax.net.ssl.SSLSocketFactory
import javax.net.ssl.X509TrustManager
import org.json.JSONObject

private val SHA256_PIN_REGEX = Regex("^SHA256:[A-Za-z0-9+/]{43}$")
private val PAIR_TOKEN_REGEX = Regex("^[A-Za-z0-9_-]{16,128}$")
private val IPV4_LITERAL_REGEX = Regex("^[0-9]+\\.[0-9]+\\.[0-9]+\\.[0-9]+$")
private val PRIVATE_KEY_MARKERS = listOf(
    "BEGIN OPENSSH PRIVATE KEY",
    "BEGIN RSA PRIVATE KEY",
    "BEGIN EC PRIVATE KEY",
    "BEGIN DSA PRIVATE KEY",
    "BEGIN PRIVATE KEY",
    "BEGIN ENCRYPTED PRIVATE KEY",
)
private val DISALLOWED_QR_PARAMS = setOf(
    "priv", "private_key", "key", "secret", "secret_key", "pem", "password", "passphrase",
)

internal const val MAX_QR_PAIR_URI_LENGTH = 4096
internal const val MAX_PAIR_RESPONSE_BYTES = 32 * 1024
internal const val MAX_PAIR_HEADER_BYTES = 8 * 1024

internal data class QrPairingPayload(
    val host: String,
    val alternateHosts: List<String> = emptyList(),
    val port: Int = 22,
    val user: String,
    val sshPin: String,
    val platform: HostPlatform = HostPlatform.POSIX,
    val displayName: String = "",
    val binary: String = "",
    val state: String = "",
    val pairPort: Int = 0,
    val tlsPin: String = "",
    val token: String = "",
) {
    val supportsKeyExchange: Boolean
        get() = pairPort in 1..65535 && tlsPin.isNotBlank() && token.isNotBlank()

    fun allCandidateHosts(): List<String> {
        val out = mutableListOf<String>()
        val seen = mutableSetOf<String>()
        for (raw in listOf(host) + alternateHosts) {
            val clean = normalizeQrHostCandidate(raw)
            if (clean.isNotEmpty() && seen.add(clean.lowercase())) {
                out += clean
            }
        }
        return out
    }

    fun toConnection(resolvedHost: String = host): Connection {
        val chosenHost = normalizeQrHostCandidate(resolvedHost).ifEmpty { host }
        return Connection(
            host = chosenHost,
            port = port,
            user = user,
            pin = sshPin,
            binary = binary,
            state = state,
            mode = ConnectionMode.DIRECT,
            platform = platform,
        )
    }
}

internal data class QrPairingExchangeResult(
    val resolvedHost: String,
    val keyFingerprint: String,
    val warnings: List<String> = emptyList(),
)

internal class QrPairingException(
    val kind: String,
    message: String,
    cause: Throwable? = null,
) : IOException(message, cause)

private fun containsPrivateKeyMarker(raw: String): Boolean {
    val upper = raw.uppercase()
    return PRIVATE_KEY_MARKERS.any { it in upper }
}

internal fun normalizeQrHostCandidate(raw: String): String {
    val trimmed = raw.trim()
    return if (trimmed.startsWith('[') && trimmed.endsWith(']') && trimmed.length > 2) {
        val inner = trimmed.substring(1, trimmed.length - 1)
        if (':' in inner) inner else trimmed
    } else trimmed
}

private fun parseIpv4Bytes(host: String): ByteArray? {
    val parts = host.split('.')
    if (parts.size != 4) return null
    val out = ByteArray(4)
    for (i in 0 until 4) {
        val part = parts[i]
        if (part.isEmpty() || part.length > 3 || part.any { it !in '0'..'9' }) return null
        if (part.length > 1 && part[0] == '0') return null
        val n = part.toIntOrNull() ?: return null
        if (n !in 0..255) return null
        out[i] = n.toByte()
    }
    return out
}

private fun parseIpv6Bytes(host: String): ByteArray? {
    if (host.length < 2 || host.startsWith(':') && !host.startsWith("::") || host.endsWith(':') && !host.endsWith("::")) {
        return null
    }
    val dblIndex = host.indexOf("::")
    if (dblIndex >= 0 && host.indexOf("::", dblIndex + 2) >= 0) return null

    fun parseGroups(segment: String, ipv4Allowed: Boolean): List<Int>? {
        if (segment.isEmpty()) return emptyList()
        val rawParts = segment.split(':')
        val groups = mutableListOf<Int>()
        for (i in rawParts.indices) {
            val part = rawParts[i]
            if (part.isEmpty()) return null
            if ('.' in part) {
                if (!ipv4Allowed || i != rawParts.lastIndex) return null
                val v4 = parseIpv4Bytes(part) ?: return null
                groups += ((v4[0].toInt() and 0xFF) shl 8) or (v4[1].toInt() and 0xFF)
                groups += ((v4[2].toInt() and 0xFF) shl 8) or (v4[3].toInt() and 0xFF)
            } else {
                if (part.length !in 1..4 || part.any { it !in '0'..'9' && it !in 'a'..'f' && it !in 'A'..'F' }) return null
                groups += part.toInt(16)
            }
        }
        return groups
    }

    val allGroups = if (dblIndex >= 0) {
        val left = parseGroups(host.substring(0, dblIndex), ipv4Allowed = false) ?: return null
        val right = parseGroups(host.substring(dblIndex + 2), ipv4Allowed = true) ?: return null
        val missing = 8 - (left.size + right.size)
        if (missing < 1) return null
        left + List(missing) { 0 } + right
    } else {
        val groups = parseGroups(host, ipv4Allowed = true) ?: return null
        if (groups.size != 8) return null
        groups
    }
    val bytes = ByteArray(16)
    for (i in 0 until 8) {
        bytes[i * 2] = (allGroups[i] shr 8).toByte()
        bytes[i * 2 + 1] = (allGroups[i] and 0xFF).toByte()
    }
    return bytes
}

private fun isValidQrHostCandidate(host: String): Boolean {
    if (host.isEmpty() || host.length > 253 || host.any { it.isWhitespace() || it.isISOControl() }) return false
    if (host.any { it in "/\\?#@[]" }) return false
    if (':' in host) {
        val bytes = parseIpv6Bytes(host) ?: return false
        val unspecified = bytes.all { it == 0.toByte() }
        val multicast = (bytes[0].toInt() and 0xFF) == 0xFF
        return !unspecified && !multicast
    }
    if (host.startsWith('.') || host.endsWith('.') || ".." in host) return false
    if (IPV4_LITERAL_REGEX.matches(host)) {
        val bytes = parseIpv4Bytes(host) ?: return false
        val unspecified = bytes.all { it == 0.toByte() }
        val multicast = (bytes[0].toInt() and 0xF0) == 0xE0
        return !unspecified && !multicast
    }
    return true
}

internal fun parseQrPairingUri(raw: String): Result<QrPairingPayload> = runCatching {
    val trimmed = raw.trim()
    require(trimmed.isNotEmpty() && trimmed.length <= MAX_QR_PAIR_URI_LENGTH) {
        "Paste or scan a valid modex://pair/v1 code."
    }
    require(!containsPrivateKeyMarker(trimmed)) {
        "Unsafe pairing code: private keys are never permitted in QR codes."
    }
    val uri = try {
        URI(trimmed)
    } catch (_: Exception) {
        throw IllegalArgumentException("Malformed pairing URI.")
    }
    require(uri.scheme?.equals("modex", ignoreCase = true) == true &&
        uri.host?.equals("pair", ignoreCase = true) == true &&
        uri.port == -1 &&
        uri.path == "/v1" &&
        uri.rawUserInfo == null
    ) {
        "Not a supported Modex Direct SSH pairing QR code."
    }

    val rawQuery = uri.rawQuery.orEmpty()
    require(rawQuery.isNotEmpty()) { "Pairing QR code is missing connection parameters." }

    val params = linkedMapOf<String, String>()
    for (segment in rawQuery.split('&')) {
        if (segment.isEmpty()) continue
        val eq = segment.indexOf('=')
        val rawKey = if (eq >= 0) segment.substring(0, eq) else segment
        val rawVal = if (eq >= 0) segment.substring(eq + 1) else ""
        val key = URLDecoder.decode(rawKey, StandardCharsets.UTF_8.name())
        val value = URLDecoder.decode(rawVal, StandardCharsets.UTF_8.name())
        require(key.lowercase() !in DISALLOWED_QR_PARAMS) {
            "Unsafe pairing parameter '$key' is not allowed."
        }
        require(!containsPrivateKeyMarker(value)) {
            "Unsafe pairing code: private keys are never permitted in QR codes."
        }
        params[key] = value
    }

    val primaryHost = normalizeQrHostCandidate(params["h"].orEmpty())
    require(isValidQrHostCandidate(primaryHost)) { "Pairing QR code contains an invalid host address." }

    val alternates = mutableListOf<String>()
    val seenHosts = mutableSetOf(primaryHost.lowercase())
    val rawAddrs = params["addrs"].orEmpty().trim()
    if (rawAddrs.isNotEmpty()) {
        for (rawAlt in rawAddrs.split(',')) {
            val alt = normalizeQrHostCandidate(rawAlt)
            if (alt.isEmpty()) continue
            require(isValidQrHostCandidate(alt)) { "Pairing QR code contains an invalid alternate host address." }
            if (seenHosts.add(alt.lowercase())) {
                require(alternates.size < 3) { "Too many alternate host addresses." }
                alternates += alt
            }
        }
    }

    val sshPort = params["p"]?.trim()?.takeIf { it.isNotEmpty() }?.let { rawPort ->
        rawPort.toIntOrNull()?.takeIf { it in 1..65535 }
            ?: throw IllegalArgumentException("Invalid SSH port in pairing code.")
    } ?: 22

    val sshUser = params["u"].orEmpty().trim()
    require(sshUser.isNotEmpty() && sshUser.length <= 128 && sshUser.none { it.isWhitespace() || it.isISOControl() }) {
        "Pairing QR code is missing a valid SSH username."
    }

    val sshPin = params["k"].orEmpty().trim()
    require(SHA256_PIN_REGEX.matches(sshPin)) {
        "Pairing QR code contains an invalid SSH host-key SHA256 fingerprint."
    }

    val platform = when (val rawOs = params["os"].orEmpty().trim().lowercase()) {
        "", "posix", "linux", "darwin", "macos" -> HostPlatform.POSIX
        "windows" -> HostPlatform.WINDOWS
        else -> throw IllegalArgumentException("Unsupported host platform '$rawOs'.")
    }

    val displayName = params["n"].orEmpty().trim()
    require(displayName.length <= 80 && displayName.none { it.isISOControl() }) {
        "Invalid display name in pairing code."
    }

    val binary = params["b"].orEmpty().trim()
    require(isSafeRemotePath(binary, platform)) {
        "Invalid host binary path in pairing code."
    }
    val state = params["s"].orEmpty().trim()
    require(isSafeRemotePath(state, platform)) {
        "Invalid state directory path in pairing code."
    }

    val rawPairPort = params["ep"].orEmpty().trim()
    val rawTlsPin = params["tp"].orEmpty().trim()
    val rawToken = params["t"].orEmpty().trim()
    val hasAnyExchange = rawPairPort.isNotEmpty() || rawTlsPin.isNotEmpty() || rawToken.isNotEmpty()
    val pairPort = if (hasAnyExchange) {
        val parsedPort = rawPairPort.toIntOrNull()?.takeIf { it in 1..65535 }
            ?: throw IllegalArgumentException("Invalid pairing port in pairing code.")
        require(SHA256_PIN_REGEX.matches(rawTlsPin)) {
            "Invalid pairing TLS fingerprint in pairing code."
        }
        require(PAIR_TOKEN_REGEX.matches(rawToken)) {
            "Invalid one-time pairing token in pairing code."
        }
        parsedPort
    } else 0

    QrPairingPayload(
        host = primaryHost,
        alternateHosts = alternates,
        port = sshPort,
        user = sshUser,
        sshPin = sshPin,
        platform = platform,
        displayName = displayName,
        binary = binary,
        state = state,
        pairPort = pairPort,
        tlsPin = rawTlsPin,
        token = rawToken,
    )
}

internal fun extractLuminancePlane(
    buffer: java.nio.ByteBuffer,
    width: Int,
    height: Int,
    rowStride: Int,
): ByteArray {
    if (width <= 0 || height <= 0 || rowStride < width) return ByteArray(0)
    val view = buffer.duplicate()
    val basePos = view.position()
    val requiredMin = (height - 1) * rowStride + width
    if (view.remaining() < requiredMin) return ByteArray(0)
    if (rowStride == width) {
        return ByteArray(width * height).also { view.get(it) }
    }
    val out = ByteArray(width * height)
    for (row in 0 until height) {
        view.position(basePos + row * rowStride)
        view.get(out, row * width, width)
    }
    return out
}

internal fun decodeQrLuminance(luminance: ByteArray, width: Int, height: Int): String? {
    if (width <= 0 || height <= 0 || luminance.size < width * height) return null
    val hints = mapOf(
        DecodeHintType.POSSIBLE_FORMATS to listOf(BarcodeFormat.QR_CODE),
        DecodeHintType.TRY_HARDER to true,
    )
    fun tryDecode(source: LuminanceSource): String? {
        val reader = QRCodeReader()
        return try {
            reader.decode(BinaryBitmap(HybridBinarizer(source)), hints).text
        } catch (_: ReaderException) {
            null
        } finally {
            reader.reset()
        }
    }
    val source = PlanarYUVLuminanceSource(luminance, width, height, 0, 0, width, height, false)
    return tryDecode(source) ?: tryDecode(source.invert())
}

internal object QrPairingClient {
    // Ephemeral LAN pairing certificates are self-signed in memory and pinned via
    // constant-time SHA-256 leaf digest verification against the QR code's `tp` param.
    @SuppressLint("CustomX509TrustManager")
    private fun pinnedSslFactory(tlsPin: String): SSLSocketFactory {
        val expected = tlsPin.trim()
        val tm = object : X509TrustManager {
            @SuppressLint("TrustAllX509TrustManager")
            override fun checkClientTrusted(chain: Array<out X509Certificate>?, authType: String?) = Unit
            override fun checkServerTrusted(chain: Array<out X509Certificate>?, authType: String?) {
                val leaf = chain?.firstOrNull()
                    ?: throw QrPairingException("tls", "Pairing server did not present a TLS certificate.")
                val actual = certFingerprint(leaf.encoded)
                if (!MessageDigest.isEqual(
                        actual.toByteArray(StandardCharsets.UTF_8),
                        expected.toByteArray(StandardCharsets.UTF_8),
                    )
                ) {
                    throw QrPairingException("tls", "Pairing TLS fingerprint does not match the scanned QR code.")
                }
            }
            override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
        }
        return SSLContext.getInstance("TLS").apply { init(null, arrayOf(tm), SecureRandom()) }.socketFactory
    }

    internal fun exchangeKey(
        payload: QrPairingPayload,
        publicKeyLine: String,
        deviceName: String,
        connectTimeoutMs: Int = 3500,
        readTimeoutMs: Int = 8000,
        staggerMs: Long = 500L,
    ): QrPairingExchangeResult {
        if (!payload.supportsKeyExchange) {
            throw QrPairingException("invalid", "This QR code does not include an automatic key-exchange endpoint.")
        }
        val candidates = payload.allCandidateHosts()
        if (candidates.isEmpty()) {
            throw QrPairingException("unreachable", "No host addresses available in pairing QR code.")
        }

        val (winningHost, rawSocket) = raceTcpConnect(candidates, payload.pairPort, connectTimeoutMs, readTimeoutMs, staggerMs)
        var sslSocket: SSLSocket? = null
        return try {
            val ssl = pinnedSslFactory(payload.tlsPin).createSocket(rawSocket, winningHost, payload.pairPort, true) as SSLSocket
            sslSocket = ssl
            ssl.tcpNoDelay = true
            ssl.soTimeout = readTimeoutMs
            if (':' !in winningHost && !IPV4_LITERAL_REGEX.matches(winningHost)) {
                val params = ssl.sslParameters
                params.serverNames = listOf(SNIHostName(winningHost))
                ssl.sslParameters = params
            }
            try {
                ssl.startHandshake()
            } catch (err: Exception) {
                unwrapPairingException(err)?.let { throw it }
                throw QrPairingException("tls", "TLS handshake with host failed.", err)
            }

            val reqJson = JSONObject()
                .put("token", payload.token)
                .put("public_key", publicKeyLine.trim())
                .put("device_name", deviceName.trim().take(48))
                .toString()
                .toByteArray(StandardCharsets.UTF_8)
            val hostHeader = if (':' in winningHost) "[$winningHost]:${payload.pairPort}" else "$winningHost:${payload.pairPort}"
            val headers = buildString {
                append("POST /v1/pair HTTP/1.1\r\n")
                append("Host: ").append(hostHeader).append("\r\n")
                append("Content-Type: application/json\r\n")
                append("Content-Length: ").append(reqJson.size).append("\r\n")
                append("Connection: close\r\n\r\n")
            }.toByteArray(StandardCharsets.US_ASCII)

            val out = ssl.outputStream
            out.write(headers)
            out.write(reqJson)
            out.flush()

            val (status, bodyText) = parseHttpResponse(ssl.inputStream, MAX_PAIR_RESPONSE_BYTES)
            val bodyJson = runCatching { JSONObject(bodyText) }.getOrNull()
            if (status == 200 && bodyJson?.optBoolean("ok", false) == true) {
                val warningsArr = bodyJson.optJSONArray("warnings")
                val warnings = buildList {
                    if (warningsArr != null) {
                        for (i in 0 until warningsArr.length()) {
                            val w = warningsArr.optString(i).trim()
                            if (w.isNotEmpty()) add(w)
                        }
                    }
                }
                QrPairingExchangeResult(
                    resolvedHost = winningHost,
                    keyFingerprint = bodyJson.optString("key_fingerprint"),
                    warnings = warnings,
                )
            } else {
                val msg = bodyJson?.optString("error").orEmpty().trim()
                when (status) {
                    401, 403 -> throw QrPairingException("auth", msg.ifEmpty { "Pairing token rejected by host." })
                    409, 410 -> throw QrPairingException("expired", msg.ifEmpty { "Pairing session expired or was already used." })
                    400 -> throw QrPairingException("invalid", msg.ifEmpty { "Host rejected the SSH public key request." })
                    else -> throw QrPairingException("server", msg.ifEmpty { "Host pairing returned HTTP $status." })
                }
            }
        } catch (err: QrPairingException) {
            throw err
        } catch (err: Exception) {
            throw QrPairingException("unreachable", "Could not finish pairing with host.", err)
        } finally {
            runCatching { sslSocket?.close() }
            runCatching { rawSocket.close() }
        }
    }

    private fun raceTcpConnect(
        candidates: List<String>,
        port: Int,
        connectTimeoutMs: Int,
        readTimeoutMs: Int,
        staggerMs: Long,
    ): Pair<String, Socket> {
        if (candidates.size == 1) {
            val host = candidates.first()
            val sock = Socket()
            return try {
                sock.tcpNoDelay = true
                sock.soTimeout = readTimeoutMs
                sock.connect(InetSocketAddress(host, port), connectTimeoutMs)
                host to sock
            } catch (err: Exception) {
                runCatching { sock.close() }
                throw QrPairingException(
                    "unreachable",
                    "Could not reach $host:$port on LAN or Tailscale. Ensure both devices are on the same network.",
                    err,
                )
            }
        }

        val winner = AtomicReference<Pair<String, Socket>?>(null)
        val cancelled = AtomicBoolean(false)
        val done = CountDownLatch(1)
        val allFinished = CountDownLatch(candidates.size)

        val dispatcher = Thread {
            try {
                for (host in candidates) {
                    if (cancelled.get() || winner.get() != null) {
                        allFinished.countDown()
                        continue
                    }
                    val stepGate = CountDownLatch(1)
                    Thread {
                        var released = false
                        val sock = Socket()
                        try {
                            sock.tcpNoDelay = true
                            sock.soTimeout = readTimeoutMs
                            sock.connect(InetSocketAddress(host, port), connectTimeoutMs)
                            val candidate = host to sock
                            if (cancelled.get() || !winner.compareAndSet(null, candidate)) {
                                runCatching { sock.close() }
                            } else if (cancelled.get()) {
                                // Timeout fired concurrently; close only if we still own the slot.
                                if (winner.compareAndSet(candidate, null)) {
                                    runCatching { sock.close() }
                                }
                            } else {
                                done.countDown()
                            }
                        } catch (_: Exception) {
                            runCatching { sock.close() }
                        } finally {
                            if (!released) {
                                released = true
                                stepGate.countDown()
                            }
                            allFinished.countDown()
                        }
                    }.apply {
                        isDaemon = true
                        name = "modex-qr-dial-$host"
                        start()
                    }
                    stepGate.await(staggerMs.coerceAtLeast(1L), TimeUnit.MILLISECONDS)
                }
                allFinished.await()
                done.countDown()
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
            }
        }.apply {
            isDaemon = true
            name = "modex-qr-race"
            start()
        }

        try {
            done.await(connectTimeoutMs.toLong() + (candidates.size * staggerMs) + 500L, TimeUnit.MILLISECONDS)
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
        }
        cancelled.set(true)
        val result = winner.getAndSet(null)
        if (result == null) {
            dispatcher.interrupt()
            throw QrPairingException(
                "unreachable",
                "Could not reach ${candidates.joinToString(", ")} on port $port. Ensure both devices share a LAN or Tailscale network.",
            )
        }
        return result
    }

    internal fun parseHttpResponse(input: InputStream, maxBytes: Int = MAX_PAIR_RESPONSE_BYTES): Pair<Int, String> {
        val headerBuf = ByteArrayOutputStream()
        var matched = 0
        val sep = byteArrayOf('\r'.code.toByte(), '\n'.code.toByte(), '\r'.code.toByte(), '\n'.code.toByte())
        while (matched < sep.size) {
            val b = input.read()
            if (b < 0) throw EOFException("Unexpected end of HTTP response headers")
            headerBuf.write(b)
            if (headerBuf.size() > MAX_PAIR_HEADER_BYTES) {
                throw QrPairingException("server", "Pairing response headers exceeded limit.")
            }
            matched = if (b.toByte() == sep[matched]) matched + 1 else if (b.toByte() == sep[0]) 1 else 0
        }
        val headerText = headerBuf.toString(StandardCharsets.ISO_8859_1.name())
        val lines = headerText.split("\r\n").filter { it.isNotEmpty() }
        val statusParts = lines.firstOrNull()?.split(' ', limit = 3)
            ?: throw QrPairingException("server", "Empty HTTP status line from host.")
        val status = statusParts.getOrNull(1)?.toIntOrNull()
            ?: throw QrPairingException("server", "Malformed HTTP status line from host.")

        var contentLength = -1
        var chunked = false
        for (line in lines.drop(1)) {
            val colon = line.indexOf(':')
            if (colon <= 0) continue
            val name = line.substring(0, colon).trim().lowercase()
            val value = line.substring(colon + 1).trim()
            when (name) {
                "content-length" -> contentLength = value.toIntOrNull() ?: -1
                "transfer-encoding" -> if ("chunked" in value.lowercase()) chunked = true
            }
        }
        if (contentLength > maxBytes) {
            throw QrPairingException("server", "Pairing server response exceeded $maxBytes bytes.")
        }

        val bodyBytes = when {
            chunked -> readChunkedBody(input, maxBytes)
            contentLength >= 0 -> readExactBounded(input, contentLength)
            else -> readUntilEofBounded(input, maxBytes)
        }
        return status to String(bodyBytes, StandardCharsets.UTF_8)
    }

    private fun readExactBounded(input: InputStream, length: Int): ByteArray {
        val out = ByteArray(length)
        var off = 0
        while (off < length) {
            val n = input.read(out, off, length - off)
            if (n < 0) throw EOFException("Truncated HTTP pairing response")
            off += n
        }
        return out
    }

    private fun readUntilEofBounded(input: InputStream, maxBytes: Int): ByteArray {
        val out = ByteArrayOutputStream()
        val buf = ByteArray(4096)
        while (true) {
            val n = input.read(buf)
            if (n < 0) break
            if (out.size() + n > maxBytes) {
                throw QrPairingException("server", "Pairing server response exceeded $maxBytes bytes.")
            }
            out.write(buf, 0, n)
        }
        return out.toByteArray()
    }

    private fun readChunkedBody(input: InputStream, maxBytes: Int): ByteArray {
        val out = ByteArrayOutputStream()
        while (true) {
            val line = readAsciiLine(input)
            val semi = line.indexOf(';')
            val sizeHex = (if (semi >= 0) line.substring(0, semi) else line).trim()
            val chunkSize = sizeHex.toIntOrNull(16)
                ?: throw QrPairingException("server", "Malformed chunked pairing response.")
            if (chunkSize < 0) {
                throw QrPairingException("server", "Malformed chunked pairing response.")
            }
            if (chunkSize == 0) break
            if (out.size() + chunkSize > maxBytes) {
                throw QrPairingException("server", "Pairing server response exceeded $maxBytes bytes.")
            }
            val chunk = readExactBounded(input, chunkSize)
            out.write(chunk)
            val cr = input.read()
            val lf = input.read()
            if (cr != '\r'.code || lf != '\n'.code) {
                throw QrPairingException("server", "Malformed chunk terminator in pairing response.")
            }
        }
        return out.toByteArray()
    }

    private fun readAsciiLine(input: InputStream): String {
        val out = ByteArrayOutputStream()
        while (true) {
            val b = input.read()
            if (b < 0) throw EOFException("Unexpected end of chunk header")
            if (b == '\r'.code) {
                val next = input.read()
                if (next == '\n'.code) break
                throw QrPairingException("server", "Malformed CR line ending in pairing response.")
            }
            if (out.size() > 256) throw QrPairingException("server", "Chunk header too long.")
            out.write(b)
        }
        return out.toString(StandardCharsets.US_ASCII.name())
    }

    private fun unwrapPairingException(err: Throwable?): QrPairingException? {
        var cur = err
        var depth = 0
        while (cur != null && depth < 12) {
            if (cur is QrPairingException) return cur
            cur = cur.cause
            depth++
        }
        return null
    }
}

internal fun performQrHostPairing(
    payload: QrPairingPayload,
    deviceName: String,
    connectTimeoutMs: Int = 3500,
    readTimeoutMs: Int = 8000,
): Pair<ByteArray, QrPairingExchangeResult> {
    val generated = generateDeviceEd25519Key("modex-android-pair")
    return try {
        val res = QrPairingClient.exchangeKey(
            payload = payload,
            publicKeyLine = generated.publicKeyLine,
            deviceName = deviceName,
            connectTimeoutMs = connectTimeoutMs,
            readTimeoutMs = readTimeoutMs,
        )
        generated.privateKeyPem to res
    } catch (failure: Throwable) {
        generated.privateKeyPem.fill(0)
        throw failure
    }
}
