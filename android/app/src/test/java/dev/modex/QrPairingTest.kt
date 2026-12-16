package dev.modex

import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter
import java.io.ByteArrayInputStream
import java.io.File
import java.net.InetAddress
import java.net.URLDecoder
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.security.KeyStore
import java.util.concurrent.TimeUnit
import javax.net.ssl.KeyManagerFactory
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLServerSocket
import javax.net.ssl.SSLSocket
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

class QrPairingTest {
    private val validPin = "SHA256:AbCd+/0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ0"
    private val validToken = "AbCdEfGhIjKlMnOpQrStUvWxYz012345"

    private fun enc(value: String): String = URLEncoder.encode(value, StandardCharsets.UTF_8.name())

    private fun createTempTlsServer(): Triple<SSLServerSocket, String, File> {
        val keystoreFile = File.createTempFile("modex-qr-test-", ".p12")
        keystoreFile.delete()
        val javaHome = System.getProperty("java.home")
        val keytool = File(javaHome, "bin/keytool").takeIf { it.exists() }?.absolutePath ?: "keytool"
        val pass = "testpass"
        val proc = ProcessBuilder(
            keytool,
            "-genkeypair",
            "-alias", "pairtest",
            "-keyalg", "EC",
            "-groupname", "secp256r1",
            "-validity", "1",
            "-keystore", keystoreFile.absolutePath,
            "-storetype", "PKCS12",
            "-storepass", pass,
            "-keypass", pass,
            "-dname", "CN=ModexPairTest",
        ).redirectErrorStream(true).start()
        val out = proc.inputStream.bufferedReader().readText()
        val finished = proc.waitFor(15, TimeUnit.SECONDS)
        if (!finished || proc.exitValue() != 0) {
            error("keytool failed (exit=${if (finished) proc.exitValue() else -1}): $out")
        }

        val ks = KeyStore.getInstance("PKCS12")
        keystoreFile.inputStream().use { ks.load(it, pass.toCharArray()) }
        val cert = ks.getCertificate("pairtest")
        val tlsPin = certFingerprint(cert.encoded)

        val kmf = KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm())
        kmf.init(ks, pass.toCharArray())
        val sslCtx = SSLContext.getInstance("TLS")
        sslCtx.init(kmf.keyManagers, null, null)
        val server = sslCtx.serverSocketFactory.createServerSocket(
            0,
            4,
            InetAddress.getByName("127.0.0.1"),
        ) as SSLServerSocket
        return Triple(server, tlsPin, keystoreFile)
    }

    private fun findFreeClosedPort(): Int {
        java.net.ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { return it.localPort }
    }

    @Test
    fun parsesGoEncodedUriWithAlternatesWindowsPathsAndPrefillOnly() {
        val tlsPin = "SHA256:" + "Z".repeat(43)
        val uri = buildString {
            append("modex://pair/v1?addrs=").append(enc("192.168.1.50,[2001:db8::42]"))
            append("&b=").append(enc("""C:\Users\warmdev\bin\modex-host.exe"""))
            append("&ep=49152")
            append("&h=").append(enc("100.80.1.2"))
            append("&k=").append(enc(validPin))
            append("&n=").append(enc("Workstation"))
            append("&os=windows")
            append("&p=2222")
            append("&s=").append(enc("""C:\Users\warmdev\.modex"""))
            append("&t=").append(enc(validToken))
            append("&tp=").append(enc(tlsPin))
            append("&u=").append(enc("warmdev"))
        }

        val parsed = parseQrPairingUri(uri).getOrThrow()
        assertEquals("100.80.1.2", parsed.host)
        assertEquals(listOf("192.168.1.50", "2001:db8::42"), parsed.alternateHosts)
        assertEquals(listOf("100.80.1.2", "192.168.1.50", "2001:db8::42"), parsed.allCandidateHosts())
        assertEquals(2222, parsed.port)
        assertEquals("warmdev", parsed.user)
        assertEquals(validPin, parsed.sshPin)
        assertEquals(HostPlatform.WINDOWS, parsed.platform)
        assertEquals("Workstation", parsed.displayName)
        assertEquals("""C:\Users\warmdev\bin\modex-host.exe""", parsed.binary)
        assertEquals("""C:\Users\warmdev\.modex""", parsed.state)
        assertTrue(parsed.supportsKeyExchange)
        assertEquals(49152, parsed.pairPort)
        assertEquals(tlsPin, parsed.tlsPin)
        assertEquals(validToken, parsed.token)

        val conn = parsed.toConnection("192.168.1.50")
        assertEquals("192.168.1.50", conn.host)
        assertEquals(ConnectionMode.DIRECT, conn.mode)
        assertEquals(HostPlatform.WINDOWS, conn.platform)
        assertTrue(conn.isValid())

        val prefillUri = "modex://pair/v1?h=192.168.1.10&u=alice&k=${enc(validPin)}"
        val prefill = parseQrPairingUri(prefillUri).getOrThrow()
        assertEquals(22, prefill.port)
        assertEquals(HostPlatform.POSIX, prefill.platform)
        assertFalse(prefill.supportsKeyExchange)
        assertTrue(prefill.toConnection().isValid())
    }

    @Test
    fun rejectsPrivateKeysHalfExchangeAndInvalidPins() {
        val base = "modex://pair/v1?h=192.168.1.10&u=alice&k=${enc(validPin)}"
        val invalid = listOf(
            "",
            "https://example.com/pair",
            "modex://pair/v2?h=192.168.1.10&u=alice&k=${enc(validPin)}",
            "modex://pair:8080/v1?h=192.168.1.10&u=alice&k=${enc(validPin)}",
            "modex://pair/v1?h=0.0.0.0&u=alice&k=${enc(validPin)}",
            "modex://pair/v1?h=224.0.0.1&u=alice&k=${enc(validPin)}",
            "modex://pair/v1?h=999.0.0.1&u=alice&k=${enc(validPin)}",
            "modex://pair/v1?h=::&u=alice&k=${enc(validPin)}",
            "modex://pair/v1?h=:::&u=alice&k=${enc(validPin)}",
            "modex://pair/v1?h=ff02::1&u=alice&k=${enc(validPin)}",
            "$base&key=${enc("-----BEGIN OPENSSH PRIVATE KEY-----")}",
            "$base&extra=${enc("-----BEGIN OPENSSH PRIVATE KEY-----")}",
            "$base&private_key=abc",
            "$base&n=${enc("-----BEGIN RSA PRIVATE KEY-----")}",
            "$base&ep=8080",
            "$base&ep=8080&tp=${enc(validPin)}&t=short",
            "modex://pair/v1?h=192.168.1.10&u=alice&k=SHA256:bad",
            "$base&b=relative/path",
            "$base&os=windows&b=${enc("""C:\Users\alice\bad""" + "\t" + "bin.exe")}",
            "$base&os=windows&b=${enc("""C:\Users\alice\bad|cmd.exe""")}",
        )
        for (raw in invalid) {
            assertTrue("Expected failure for: $raw", parseQrPairingUri(raw).isFailure)
        }
    }

    @Test
    fun zxingDecodeQrLuminanceHandlesNormalAndInvertedTerminalMatrices() {
        val text = "modex://pair/v1?h=100.80.1.2&u=warmdev&k=${enc(validPin)}&ep=45001&tp=${enc(validPin)}&t=$validToken"
        val size = 240
        val matrix = QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, size, size, mapOf(EncodeHintType.MARGIN to 4))

        val normal = ByteArray(size * size) { idx ->
            val x = idx % size
            val y = idx / size
            if (matrix.get(x, y)) 0x10.toByte() else 0xF0.toByte()
        }
        assertEquals(text, decodeQrLuminance(normal, size, size))

        val inverted = ByteArray(size * size) { idx ->
            val x = idx % size
            val y = idx / size
            if (matrix.get(x, y)) 0xF0.toByte() else 0x10.toByte()
        }
        assertEquals(text, decodeQrLuminance(inverted, size, size))

        // CameraX Y planes may use rowStride > width with final-row trailing padding omitted.
        val stride = size + 32
        val padded = ByteArray((size - 1) * stride + size) { 0x55.toByte() }
        for (y in 0 until size) {
            for (x in 0 until size) {
                padded[y * stride + x] = if (matrix.get(x, y)) 0x10.toByte() else 0xF0.toByte()
            }
        }
        val extracted = extractLuminancePlane(java.nio.ByteBuffer.wrap(padded), size, size, stride)
        assertEquals(size * size, extracted.size)
        assertEquals(text, decodeQrLuminance(extracted, size, size))
    }

    @Test
    fun exchangeKeySucceedsEnforcesTlsPinHandlesErrorsAndFallsBackToAlternateHost() {
        val (server, tlsPin, ksFile) = createTempTlsServer()
        val seenTokens = mutableListOf<String>()
        val serveThread = Thread {
            while (!server.isClosed) {
                val sock = try {
                    server.accept() as SSLSocket
                } catch (_: Exception) {
                    break
                }
                Thread {
                    try {
                        val reader = sock.inputStream.bufferedReader()
                        var contentLen = 0
                        while (true) {
                            val line = reader.readLine() ?: break
                            if (line.isEmpty()) break
                            if (line.startsWith("Content-Length:", ignoreCase = true)) {
                                contentLen = line.substringAfter(':').trim().toIntOrNull() ?: 0
                            }
                        }
                        val bodyChars = CharArray(contentLen)
                        var read = 0
                        while (read < contentLen) {
                            val n = reader.read(bodyChars, read, contentLen - read)
                            if (n < 0) break
                            read += n
                        }
                        val reqJson = JSONObject(String(bodyChars, 0, read))
                        val tok = reqJson.optString("token")
                        synchronized(seenTokens) { seenTokens += tok }
                        val (status, respObj) = when (tok) {
                            validToken -> 200 to JSONObject()
                                .put("ok", true)
                                .put("key_fingerprint", validPin)
                                .put("warnings", JSONArray().put("Check administrators_authorized_keys"))
                            "expired_token_123456" -> 410 to JSONObject().put("ok", false).put("error", "expired")
                            else -> 401 to JSONObject().put("ok", false).put("error", "bad token")
                        }
                        val payloadBytes = respObj.toString().toByteArray(StandardCharsets.UTF_8)
                        val headers = "HTTP/1.1 $status OK\r\nContent-Type: application/json\r\nContent-Length: ${payloadBytes.size}\r\nConnection: close\r\n\r\n"
                        sock.outputStream.write(headers.toByteArray(StandardCharsets.US_ASCII))
                        sock.outputStream.write(payloadBytes)
                        sock.outputStream.flush()
                    } catch (_: Exception) {
                    } finally {
                        runCatching { sock.close() }
                    }
                }.start()
            }
        }.apply { isDaemon = true; start() }

        try {
            val generated = generateDeviceEd25519Key("modex-test")
            assertTrue(isUnencryptedSshKey(generated.privateKeyPem))

            // 1. Primary 127.0.0.2 refused -> staggered fallback connects to 127.0.0.1 seamlessly.
            val payload = QrPairingPayload(
                host = "127.0.0.2",
                alternateHosts = listOf("127.0.0.1"),
                port = 22,
                user = "warmdev",
                sshPin = validPin,
                platform = HostPlatform.WINDOWS,
                displayName = "Desk",
                pairPort = server.localPort,
                tlsPin = tlsPin,
                token = validToken,
            )
            val ok = QrPairingClient.exchangeKey(payload, generated.publicKeyLine, "Pixel 9", staggerMs = 50L)
            assertEquals("127.0.0.1", ok.resolvedHost)
            assertEquals(validPin, ok.keyFingerprint)
            assertEquals(listOf("Check administrators_authorized_keys"), ok.warnings)

            // 2. Wrong TLS pin rejects before HTTP token is ever sent.
            val beforeMismatch = synchronized(seenTokens) { seenTokens.size }
            try {
                QrPairingClient.exchangeKey(
                    payload.copy(host = "127.0.0.1", alternateHosts = emptyList(), tlsPin = "SHA256:" + "B".repeat(43)),
                    generated.publicKeyLine,
                    "Pixel 9",
                )
                fail("Expected TLS pin rejection")
            } catch (e: QrPairingException) {
                assertEquals("tls", e.kind)
            }
            assertEquals(beforeMismatch, synchronized(seenTokens) { seenTokens.size })

            // 3. Invalid token maps cleanly to "auth".
            try {
                QrPairingClient.exchangeKey(
                    payload.copy(host = "127.0.0.1", alternateHosts = emptyList(), token = "wrong_token_0123456789"),
                    generated.publicKeyLine,
                    "Pixel 9",
                )
                fail("Expected auth rejection")
            } catch (e: QrPairingException) {
                assertEquals("auth", e.kind)
            }

            // 4. Expired session maps cleanly to "expired".
            try {
                QrPairingClient.exchangeKey(
                    payload.copy(host = "127.0.0.1", alternateHosts = emptyList(), token = "expired_token_123456"),
                    generated.publicKeyLine,
                    "Pixel 9",
                )
                fail("Expected expired rejection")
            } catch (e: QrPairingException) {
                assertEquals("expired", e.kind)
            }

            // 5. Dead port maps to "unreachable".
            try {
                QrPairingClient.exchangeKey(
                    payload.copy(host = "127.0.0.1", alternateHosts = emptyList(), pairPort = findFreeClosedPort()),
                    generated.publicKeyLine,
                    "Pixel 9",
                    connectTimeoutMs = 400,
                )
                fail("Expected unreachable error")
            } catch (e: QrPairingException) {
                assertEquals("unreachable", e.kind)
            }

            generated.privateKeyPem.fill(0)
        } finally {
            server.close()
            serveThread.join(1000)
            ksFile.delete()
        }
    }

    @Test
    fun parseHttpResponseHandlesChunkedAndRejectsOversizedPayloads() {
        val chunked = "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n12\r\n{\"ok\":true,\"k\":12}\r\n0\r\n\r\n"
        val (status, body) = QrPairingClient.parseHttpResponse(ByteArrayInputStream(chunked.toByteArray()))
        assertEquals(200, status)
        assertEquals("""{"ok":true,"k":12}""", body)

        val oversized = "HTTP/1.1 200 OK\r\nContent-Length: ${MAX_PAIR_RESPONSE_BYTES + 1}\r\n\r\n"
        try {
            QrPairingClient.parseHttpResponse(ByteArrayInputStream(oversized.toByteArray()))
            fail("Expected oversized response rejection")
        } catch (e: QrPairingException) {
            assertEquals("server", e.kind)
        }

        val negChunk = "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n-1\r\n"
        try {
            QrPairingClient.parseHttpResponse(ByteArrayInputStream(negChunk.toByteArray()))
            fail("Expected negative chunk size rejection")
        } catch (e: QrPairingException) {
            assertEquals("server", e.kind)
        }

        val eofTooBig = "HTTP/1.1 200 OK\r\n\r\n" + "a".repeat(MAX_PAIR_RESPONSE_BYTES + 1)
        try {
            QrPairingClient.parseHttpResponse(ByteArrayInputStream(eofTooBig.toByteArray()))
            fail("Expected EOF-bounded oversized response rejection")
        } catch (e: QrPairingException) {
            assertEquals("server", e.kind)
        }

        val truncated = "HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nhi"
        try {
            QrPairingClient.parseHttpResponse(ByteArrayInputStream(truncated.toByteArray()))
            fail("Expected EOFException for truncated body")
        } catch (_: java.io.EOFException) {
            // expected
        }
    }

    @Test
    fun extractLuminancePlaneGuardsAndExtractWindowsCommandSnippet() {
        assertEquals(0, extractLuminancePlane(java.nio.ByteBuffer.allocate(4), 0, 2, 2).size)
        assertEquals(0, extractLuminancePlane(java.nio.ByteBuffer.allocate(4), 2, 2, 1).size)
        assertEquals(0, extractLuminancePlane(java.nio.ByteBuffer.allocate(2), 2, 2, 2).size)

        val snippet = extractWindowsPowerShellCommand(
            listOf(
                "Windows OpenSSH reads C:\\ProgramData\\ssh\\administrators_authorized_keys...\n  Add-Content -Path \"\$env:ProgramData\\ssh\\administrators_authorized_keys\" -Value @('ssh-ed25519 AAA # modex-pair:p:1')",
            ),
        )
        assertTrue(snippet != null && snippet.startsWith("Add-Content "))
        assertEquals(null, extractWindowsPowerShellCommand(listOf("No command here")))
    }

    @Test
    fun multiCandidateTimeoutDoesNotThrowUncaughtExceptionAndUnreachableCleansUp() {
        val prevHandler = Thread.getDefaultUncaughtExceptionHandler()
        val uncaught = java.util.concurrent.atomic.AtomicReference<Throwable?>(null)
        Thread.setDefaultUncaughtExceptionHandler { _, t -> uncaught.compareAndSet(null, t) }
        try {
            // Blackholed / slow connect with tight stagger + connectTimeout triggers dispatcher interrupt cleanly.
            val payload = QrPairingPayload(
                host = "127.0.0.2",
                alternateHosts = listOf("127.0.0.3"),
                port = 22,
                user = "warmdev",
                sshPin = validPin,
                pairPort = findFreeClosedPort(),
                tlsPin = validPin,
                token = validToken,
            )
            try {
                QrPairingClient.exchangeKey(
                    payload = payload,
                    publicKeyLine = generateDeviceEd25519Key("test").publicKeyLine,
                    deviceName = "Pixel",
                    connectTimeoutMs = 20,
                    readTimeoutMs = 50,
                    staggerMs = 500,
                )
                fail("Expected unreachable error")
            } catch (e: QrPairingException) {
                assertEquals("unreachable", e.kind)
            }
            Thread.sleep(80)
            val err = uncaught.get()
            if (err != null) {
                fail("Unexpected uncaught background exception: ${err.javaClass.simpleName}: ${err.message}")
            }
        } finally {
            Thread.setDefaultUncaughtExceptionHandler(prevHandler)
        }
    }
}
