package dev.modex

import com.jcraft.jsch.ChannelSftp
import com.jcraft.jsch.ChannelExec
import com.jcraft.jsch.HostKey
import com.jcraft.jsch.HostKeyRepository
import com.jcraft.jsch.JSch
import com.jcraft.jsch.Session
import com.jcraft.jsch.UserInfo
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.nio.charset.StandardCharsets
import org.json.JSONObject

enum class ConnectionMode(val id: String) {
    DIRECT("direct"),
    RELAY("relay"),
    AUTO("auto"),
}

internal fun connectionModeFromId(value: String): ConnectionMode = when (value.trim().lowercase()) {
    "relay" -> ConnectionMode.RELAY
    "auto" -> ConnectionMode.AUTO
    else -> ConnectionMode.DIRECT
}

enum class HostPlatform(val id: String) {
    POSIX("posix"),
    WINDOWS("windows"),
}

internal fun hostPlatformFromId(value: String): HostPlatform = when (value.trim().lowercase()) {
    "windows" -> HostPlatform.WINDOWS
    else -> HostPlatform.POSIX
}

internal fun isWindowsDrivePath(value: String): Boolean {
    if (value.length < 3) return false
    val drive = value[0]
    val validDrive = (drive in 'A'..'Z') || (drive in 'a'..'z')
    return validDrive && value[1] == ':' && (value[2] == '\\' || value[2] == '/')
}

internal fun isWindowsHostTarget(binary: String, state: String): Boolean {
    val cleanBinary = binary.trim()
    val cleanState = state.trim()
    return isWindowsDrivePath(cleanBinary) || isWindowsDrivePath(cleanState) || cleanBinary.endsWith(".exe", ignoreCase = true)
}

private val windowsUnsafeShellChars = setOf(';', '|', '&', '<', '>', '$', '`', '%', '"', '\'', '^', '!', '{', '}', '@', '#')

internal fun windowsBinaryNeedsQuote(binary: String): Boolean =
    binary.any { it.isWhitespace() || it == '(' || it == ')' || it == ',' }

internal fun isSafeRemotePath(value: String, platform: HostPlatform = HostPlatform.POSIX): Boolean {
    if (value.isEmpty()) return true
    if (value.any { it.isISOControl() }) return false
    if (value.startsWith("\\\\")) return false
    val effective = if (platform == HostPlatform.WINDOWS || isWindowsDrivePath(value)) HostPlatform.WINDOWS else HostPlatform.POSIX
    return if (effective == HostPlatform.WINDOWS) {
        if (platform == HostPlatform.WINDOWS && value.startsWith('/')) return false
        isWindowsDrivePath(value) && value.none { it in windowsUnsafeShellChars }
    } else {
        value.startsWith('/')
    }
}

data class Connection(
    val host: String,
    val port: Int,
    val user: String,
    val pin: String,
    val binary: String,
    val state: String,
    val mode: ConnectionMode = ConnectionMode.DIRECT,
    val relayUrl: String = "",
    val relayTlsPin: String = "",
    val relayHostId: String = "",
    val relayToken: String = "",
    val platform: HostPlatform = HostPlatform.POSIX,
)

internal fun Connection.effectivePlatform(): HostPlatform =
    if (platform == HostPlatform.WINDOWS || isWindowsHostTarget(binary, state)) HostPlatform.WINDOWS else HostPlatform.POSIX

internal fun Connection.isCloudHost(): Boolean =
    mode == ConnectionMode.RELAY || relayHostId.isNotBlank() || relayUrl.isNotBlank()

internal const val INVALID_CONNECTION = "Check the address, port, fingerprint and any custom paths."

internal data class HostFormErrors(
    val host: String = "",
    val port: String = "",
    val user: String = "",
    val pin: String = "",
    val binary: String = "",
    val state: String = "",
    val key: String = "",
    val relayUrl: String = "",
    val relayHostId: String = "",
    val relayToken: String = "",
    val relayTlsPin: String = "",
) {
    fun isEmpty() = listOf(host, port, user, pin, binary, state, key, relayUrl, relayHostId, relayToken, relayTlsPin).all(String::isEmpty)
}

internal fun validRelayUrl(raw: String): Boolean {
    val trimmed = raw.trim()
    if (trimmed.isEmpty() || trimmed.length > 512 || trimmed.any { it.isWhitespace() || it.isISOControl() }) return false
    return try {
        val uri = java.net.URI(trimmed)
        val scheme = uri.scheme?.lowercase()
        val host = uri.host.orEmpty()
        if (host.isBlank()) return false
        when (scheme) {
            "https", "wss" -> true
            "http", "ws" -> isLoopbackHost(host)
            else -> false
        }
    } catch (_: Exception) {
        false
    }
}

internal fun validateHostForm(
    host: String,
    port: String,
    user: String,
    pin: String,
    binary: String,
    state: String,
    keyLoaded: Boolean,
    mode: ConnectionMode = ConnectionMode.DIRECT,
    relayUrl: String = "",
    relayHostId: String = "",
    relayToken: String = "",
    relayTlsPin: String = "",
    platform: HostPlatform = HostPlatform.POSIX,
): HostFormErrors {
    val cleanBinary = binary.trim()
    val cleanState = state.trim()
    val effectivePlatform = if (platform == HostPlatform.WINDOWS || isWindowsHostTarget(cleanBinary, cleanState)) {
        HostPlatform.WINDOWS
    } else {
        HostPlatform.POSIX
    }
    fun invalidPath(value: String) = !isSafeRemotePath(value, effectivePlatform)
    val address = host.trim()
    val portNumber = port.trim().takeIf { it.all(Char::isDigit) }?.toIntOrNull()
    val needsDirect = mode == ConnectionMode.DIRECT || mode == ConnectionMode.AUTO
    val needsRelay = mode == ConnectionMode.RELAY || mode == ConnectionMode.AUTO
    val cleanRelayPin = relayTlsPin.trim()
    val cleanRelayHostId = relayHostId.trim()
    val cleanRelayToken = relayToken.trim()
    return HostFormErrors(
        host = if (needsDirect && (address.isEmpty() || address.length > 253 || address.any { it.isWhitespace() || it.isISOControl() })) "Enter a hostname or IP address without spaces." else "",
        port = if (needsDirect && portNumber !in 1..65535) "Enter a port from 1 to 65535." else "",
        user = if (user.trim().isEmpty()) "Enter the SSH username." else "",
        pin = if (!pin.trim().matches(Regex("SHA256:[A-Za-z0-9+/]{43}"))) "Paste the verified SHA256 fingerprint." else "",
        binary = if (invalidPath(cleanBinary)) "Use an absolute path or leave blank." else "",
        state = if (invalidPath(cleanState)) "Use an absolute path or leave blank." else "",
        key = if (keyLoaded) "" else "Import an unencrypted SSH private key.",
        relayUrl = if (needsRelay && !validRelayUrl(relayUrl)) "Enter an https:// or wss:// relay URL." else "",
        relayHostId = if (needsRelay && (cleanRelayHostId.isEmpty() || cleanRelayHostId.length > 128 || cleanRelayHostId.any { it.isWhitespace() || it.isISOControl() })) "Enter the Relay Host ID." else "",
        relayToken = if (needsRelay && (cleanRelayToken.isEmpty() || cleanRelayToken.any { it.isWhitespace() || it.isISOControl() })) "Paste the Relay client token." else "",
        relayTlsPin = if (needsRelay && cleanRelayPin.isNotEmpty() && !cleanRelayPin.matches(Regex("SHA256:[A-Za-z0-9+/]{43}"))) "Leave blank for HTTPS CA, or paste a SHA256 TLS pin." else "",
    )
}

internal fun Connection.isValid(): Boolean = validateHostForm(
    host = host,
    port = port.toString(),
    user = user,
    pin = pin,
    binary = binary,
    state = state,
    keyLoaded = true,
    mode = mode,
    relayUrl = relayUrl,
    relayHostId = relayHostId,
    relayToken = relayToken,
    relayTlsPin = relayTlsPin,
    platform = platform,
).isEmpty()

private fun JSch.loadIdentity(key: ByteArray) {
    addIdentity("modex-memory-key", key, null, null)
    require(identityRepository.identities.any { !it.isEncrypted })
}

internal fun isUnencryptedSshKey(key: ByteArray): Boolean {
    if (key.size !in 1..(256 * 1024)) return false
    val copy = key.copyOf()
    val jsch = JSch()
    return try {
        jsch.loadIdentity(copy)
        true
    } catch (_: Exception) {
        false
    } finally {
        copy.fill(0)
        jsch.removeAllIdentity()
    }
}

internal fun validateImportedKey(key: ByteArray): String? {
    if (isUnencryptedSshKey(key)) return null
    key.fill(0)
    return "Import a supported unencrypted SSH private key."
}

internal const val ATTACH_HEARTBEAT_FOREGROUND_MS = 25_000L
internal const val ATTACH_HEARTBEAT_BACKGROUND_MS = 45_000L
internal const val CONNECT_HANDSHAKE_TIMEOUT_MS = 20_000L

internal fun nextAttachHeartbeatDelayMs(
    appInForeground: Boolean,
    lastOutboundAtMs: Long,
    nowMs: Long,
): Long {
    val targetMs = if (appInForeground) ATTACH_HEARTBEAT_FOREGROUND_MS else ATTACH_HEARTBEAT_BACKGROUND_MS
    val elapsed = (nowMs - lastOutboundAtMs).coerceAtLeast(0L)
    if (elapsed >= targetMs) return 0L
    return (targetMs - elapsed).coerceAtLeast(1L)
}

class SshTransport {
    @Volatile private var session: Session? = null
    @Volatile private var channel: ChannelExec? = null
    @Volatile private var relayProxy: RelayProxy? = null
    @Volatile private var closed = false
    @Volatile private var abortedByProbe = false
    @Volatile private var openThread: Thread? = null
    internal val isClosed: Boolean get() = closed
    internal val usingRelay: Boolean get() = relayProxy != null
    private val inboundFrames = java.util.concurrent.atomic.AtomicLong(0L)
    private val lastOutboundAtMs = java.util.concurrent.atomic.AtomicLong(0L)
    private val inboundSignal = Object()
    private val heartbeatWake = Object()
    private val writeLock = Any()
    private val handshakeLock = Object()
    // 0 = pending, 1 = done/closed, 2 = timed out
    private var handshakeState = 0
    @Volatile private var abortedByTimeout = false

    internal fun notifyForegroundChanged() {
        synchronized(heartbeatWake) { heartbeatWake.notifyAll() }
        relayProxy?.notifyForegroundChanged()
    }
    private val fileLock = Any()
    private val tunnelLock = Any()
    private val controlLock = Any()
    @Volatile private var fileChannel: ChannelSftp? = null
    @Volatile internal var preparedAttachmentsRootCache: Pair<String, String>? = null
    @Volatile private var controlChannel: ChannelExec? = null
    @Volatile internal var useWindowsSftp = false
    @Volatile private var previewLocalPort: Int? = null
    @Volatile private var previewRemoteKey: String = ""
    private val closeDispatched = java.util.concurrent.atomic.AtomicBoolean(false)

    internal fun open(
        config: Connection,
        key: ByteArray,
        journal: JournalState,
        onHello: (BackendCapabilities) -> Unit,
        onFrame: (JSONObject) -> Unit,
        clientId: String = "",
        isForeground: () -> Boolean = { true },
        handshakeTimeoutMs: Long = CONNECT_HANDSHAKE_TIMEOUT_MS,
        relayProxyFactory: (Connection, () -> Boolean, () -> Unit) -> RelayProxy = { cfg, fg, onReady ->
            RelayProxy(config = cfg, isForeground = fg, onTunnelReady = onReady)
        },
    ) {
        synchronized(handshakeLock) {
            if (closed) return
            handshakeState = 0
            abortedByTimeout = false
            openThread = Thread.currentThread()
        }
        var stage = "config"
        var heartbeat: Thread? = null
        var handshakeWatchdog: Thread? = null
        var lastAttachStderr = ""
        try {
            require(config.isValid()) { INVALID_CONNECTION }
            val targetPlatform = config.effectivePlatform()
            useWindowsSftp = targetPlatform == HostPlatform.WINDOWS
            val jsch = JSch()
            jsch.setHostKeyRepository(object : HostKeyRepository {
                override fun check(host: String?, key: ByteArray?): Int {
                    val matches = key != null && MessageDigestEqual(config.pin, fingerprint(key))
                    if (!matches) stage = "fingerprint"
                    return if (matches) HostKeyRepository.OK else HostKeyRepository.CHANGED
                }
                override fun add(hostkey: HostKey?, ui: UserInfo?) = Unit
                override fun remove(host: String?, type: String?) = Unit
                override fun remove(host: String?, type: String?, key: ByteArray?) = Unit
                override fun getKnownHostsRepositoryID() = "Modex pinned host key"
                override fun getHostKey(): Array<HostKey> = emptyArray()
                override fun getHostKey(host: String?, type: String?): Array<HostKey> = emptyArray()
            })
            stage = "key"
            try { jsch.loadIdentity(key) }
            catch (failure: Exception) { jsch.removeAllIdentity(); throw failure }
            val useRelay = when (config.mode) {
                ConnectionMode.DIRECT -> false
                ConnectionMode.RELAY -> true
                ConnectionMode.AUTO -> !probeTcpReachable(config.host, config.port, 800)
            }
            val sshHost = if (useRelay) "127.0.0.1" else config.host
            val sshPort = if (useRelay) 22 else config.port
            val ssh = jsch.getSession(config.user, sshHost, sshPort)
            session = ssh
            try {
                ssh.setConfig("StrictHostKeyChecking", "yes")
                ssh.setConfig("PreferredAuthentications", "publickey")
                ssh.setConfig(
                    "cipher.c2s",
                    "aes128-gcm@openssh.com,aes256-gcm@openssh.com,aes128-ctr,aes192-ctr,aes256-ctr,aes128-cbc,3des-ctr,3des-cbc",
                )
                ssh.setConfig(
                    "cipher.s2c",
                    "aes128-gcm@openssh.com,aes256-gcm@openssh.com,aes128-ctr,aes192-ctr,aes256-ctr,aes128-cbc,3des-ctr,3des-cbc",
                )
                if (useRelay) {
                    ssh.serverAliveInterval = 0
                } else {
                    ssh.serverAliveInterval = 45_000
                    ssh.serverAliveCountMax = 2
                }
                check(!closed)
                val callerThread = Thread.currentThread()
                val effectiveHandshakeTimeoutMs = handshakeTimeoutMs.coerceAtLeast(100L)
                val handshakeDeadlineNs = System.nanoTime() + effectiveHandshakeTimeoutMs * 1_000_000L
                handshakeWatchdog = Thread({
                    try {
                        var timedOutNow = false
                        synchronized(handshakeLock) {
                            while (handshakeState == 0) {
                                val remMs = (handshakeDeadlineNs - System.nanoTime()) / 1_000_000L
                                if (remMs <= 0L) {
                                    handshakeState = 2
                                    abortedByTimeout = true
                                    timedOutNow = true
                                    // Mark closed + interrupt under handshakeLock so post-hello/finally
                                    // completion can never race with a late openThread.interrupt().
                                    closed = true
                                    if (openThread === callerThread) callerThread.interrupt()
                                    break
                                }
                                handshakeLock.wait(remMs)
                            }
                        }
                        if (timedOutNow) {
                            close()
                        }
                    } catch (_: InterruptedException) {
                    }
                }, "modex-ssh-handshake-timeout").apply { isDaemon = true; start() }
                if (useRelay) {
                    stage = "relay"
                    val proxy = relayProxyFactory(config, isForeground) { stage = "ssh" }
                    relayProxy = proxy
                    check(!closed)
                    ssh.setProxy(proxy)
                } else {
                    relayProxy = null
                    stage = "ssh"
                }
                ssh.connect(15000)
                check(!closed)
                stage = "attach"
                fun launchAttach(execCmd: String): Triple<ChannelExec, java.io.BufferedInputStream, JSONObject> {
                    val attemptErr = BoundedRemoteOutputStream(4096)
                    val exec = ssh.openChannel("exec") as ChannelExec
                    channel = exec
                    exec.setPty(false)
                    exec.setCommand(execCmd)
                    exec.setErrStream(attemptErr, true)
                    val stream = exec.inputStream.buffered()
                    try {
                        check(!closed)
                        exec.connect(15000)
                        check(!closed)
                        val firstFrame = readFrame(stream) ?: run {
                            val deadline = System.nanoTime() + 300_000_000L
                            while (!exec.isClosed && !closed && System.nanoTime() < deadline) {
                                Thread.sleep(10)
                            }
                            error("Supervisor closed before attach")
                        }
                        lastAttachStderr = ""
                        return Triple(exec, stream, firstFrame)
                    } catch (attemptFailure: Exception) {
                        val capturedStderr = attemptErr.text()
                        lastAttachStderr = capturedStderr
                        throw AttachAttemptException(capturedStderr, attemptFailure)
                    }
                }
                fun launchWithHubFallback(powerShellCallOperator: Boolean): Triple<ChannelExec, java.io.BufferedInputStream, JSONObject> {
                    val hubCmd = remoteCommand(
                        config.binary,
                        config.state,
                        journal.cursor,
                        journal.instance,
                        clientId,
                        platform = targetPlatform,
                        powerShellCallOperator = powerShellCallOperator,
                        useHub = true,
                    )
                    return try {
                        launchAttach(hubCmd)
                    } catch (hubErr: Exception) {
                        val hubStderr = (hubErr as? AttachAttemptException)?.stderr ?: lastAttachStderr
                        if (!closed && shouldRetryLegacyAttach(hubStderr, hubErr.message.orEmpty())) {
                            runCatching { channel?.disconnect() }
                            channel = null
                            val legacyCmd = remoteCommand(
                                config.binary,
                                config.state,
                                journal.cursor,
                                journal.instance,
                                clientId,
                                platform = targetPlatform,
                                powerShellCallOperator = powerShellCallOperator,
                                useHub = false,
                            )
                            launchAttach(legacyCmd)
                        } else {
                            throw hubErr
                        }
                    }
                }
                val (exec, input, first) = try {
                    launchWithHubFallback(false)
                } catch (firstErr: Exception) {
                    val firstStderr = (firstErr as? AttachAttemptException)?.stderr ?: lastAttachStderr
                    val needsPsCallQuote = targetPlatform == HostPlatform.WINDOWS && windowsBinaryNeedsQuote(config.binary.trim())
                    if (!closed && needsPsCallQuote && shouldRetryWindowsPowerShellAttach(firstStderr)) {
                        runCatching { channel?.disconnect() }
                        channel = null
                        try {
                            launchWithHubFallback(true)
                        } catch (retryErr: Exception) {
                            val retryStderr = (retryErr as? AttachAttemptException)?.stderr ?: lastAttachStderr
                            if (shouldKeepFirstWindowsAttachError(firstStderr, retryStderr)) {
                                lastAttachStderr = firstStderr
                                throw firstErr
                            }
                            throw retryErr
                        }
                    } else {
                        throw firstErr
                    }
                }
                journal.hello(first)
                synchronized(handshakeLock) {
                    if (handshakeState == 0) {
                        handshakeState = 1
                        handshakeLock.notifyAll()
                    }
                }
                handshakeWatchdog.interrupt()
                if (abortedByTimeout) {
                    Thread.interrupted()
                    throw java.net.SocketTimeoutException("Connection handshake timed out")
                }
                stage = "stream"
                lastOutboundAtMs.set(System.currentTimeMillis())
                heartbeat = Thread({
                    try {
                        while (!closed && exec.isConnected) {
                            val waitMs = nextAttachHeartbeatDelayMs(
                                appInForeground = isForeground(),
                                lastOutboundAtMs = lastOutboundAtMs.get(),
                                nowMs = System.currentTimeMillis(),
                            )
                            if (waitMs > 0L) {
                                synchronized(heartbeatWake) {
                                    if (!closed && exec.isConnected) heartbeatWake.wait(waitMs)
                                }
                                continue
                            }
                            if (closed || !exec.isConnected) break
                            if (!sendHeartbeat()) break
                        }
                    } catch (_: InterruptedException) {
                    }
                }, "modex-attach-heartbeat").apply { isDaemon = true; start() }
                onHello(journal.backendCapabilities)
                while (!Thread.currentThread().isInterrupted) {
                    val frame = readFrame(input) ?: error("Supervisor stream closed")
                    inboundFrames.incrementAndGet()
                    synchronized(inboundSignal) { inboundSignal.notifyAll() }
                    onFrame(frame)
                }
            } finally {
                synchronized(handshakeLock) {
                    if (handshakeState == 0) {
                        handshakeState = 1
                        handshakeLock.notifyAll()
                    }
                }
                handshakeWatchdog?.interrupt()
                synchronized(heartbeatWake) { heartbeatWake.notifyAll() }
                heartbeat?.interrupt()
                synchronized(inboundSignal) { inboundSignal.notifyAll() }
                runCatching { closePreviewTunnel() }
                runCatching { relayProxy?.close() }
                relayProxy = null
                runCatching { channel?.disconnect() }
                channel = null
                runCatching { ssh.disconnect() }
                if (session === ssh) session = null
                jsch.removeAllIdentity()
            }
        } catch (error: ConnectionFailure) {
            throw error
        } catch (error: Exception) {
            val timedOut = abortedByTimeout
            if (timedOut) {
                synchronized(handshakeLock) {
                    // Synchronizing with the watchdog ensures any openThread.interrupt() already happened.
                    Thread.interrupted()
                }
            }
            if (shouldSuppressTransportError(closed, abortedByProbe, timedOut)) return
            val effectiveStage = if (abortedByProbe) "stream" else stage
            val cause = when {
                timedOut && !abortedByProbe -> java.net.SocketTimeoutException("Connection handshake timed out")
                error is AttachAttemptException -> error.cause as? Exception ?: error
                else -> error
            }
            val stderr = if (timedOut && !abortedByProbe) "" else ((error as? AttachAttemptException)?.stderr ?: lastAttachStderr)
            throw connectionFailure(effectiveStage, cause, stderr)
        } finally {
            synchronized(handshakeLock) {
                if (openThread === Thread.currentThread()) {
                    openThread = null
                    if (closed || abortedByTimeout) {
                        Thread.interrupted()
                    }
                }
            }
        }
    }

    /**
     * Tears down a dead/blackholed transport discovered by an active liveness probe without
     * suppressing the retryable "stream" ConnectionFailure in [open], so auto-reconnect runs immediately.
     */
    internal fun abortUnexpectedly() {
        abortedByProbe = true
        close()
    }

    internal fun probeAlive(timeoutMs: Long = 4_000L): Boolean {
        if (closed) return false
        val startedNs = System.nanoTime()
        val proxy = relayProxy
        if (proxy != null) {
            val edgeBudgetMs = minOf(timeoutMs / 2, 2_000L).coerceAtLeast(100L)
            if (!proxy.probeAlive(edgeBudgetMs)) {
                if (!closed) abortUnexpectedly()
                return false
            }
        }
        val effectiveTimeoutMs = if (proxy != null) {
            (timeoutMs - (System.nanoTime() - startedNs) / 1_000_000L).coerceAtLeast(100L)
        } else {
            timeoutMs.coerceAtLeast(100L)
        }
        if (closed) return false
        val before = inboundFrames.get()
        val sendFailed = java.util.concurrent.atomic.AtomicBoolean(false)
        // Dispatch a lightweight status probe asynchronously so a wedged Direct SSH or Relay send buffer
        // cannot block past timeoutMs; reply id 2147483645 is ignored by ModexViewModel.applyResponse.
        Thread({
            val ok = runCatching {
                send(JSONObject().put("id", DIRECT_PROBE_COMMAND_ID).put("method", "status").put("params", JSONObject()))
                true
            }.getOrDefault(false)
            if (!ok && !closed) {
                sendFailed.set(true)
                abortUnexpectedly()
            }
        }, "modex-ssh-probe").apply { isDaemon = true; start() }
        val deadline = System.nanoTime() + effectiveTimeoutMs * 1_000_000L
        synchronized(inboundSignal) {
            while (!closed && !sendFailed.get() && inboundFrames.get() == before) {
                val remainingMs = (deadline - System.nanoTime()) / 1_000_000L
                if (remainingMs <= 0L) break
                try {
                    inboundSignal.wait(remainingMs)
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                    return !closed && !sendFailed.get() && inboundFrames.get() > before
                }
            }
        }
        if (closed || sendFailed.get()) {
            if (!abortedByProbe && !closed && sendFailed.get()) abortUnexpectedly()
            return false
        }
        if (inboundFrames.get() > before) return true
        if (!closed) abortUnexpectedly()
        return false
    }

    internal fun sendHeartbeat(): Boolean = try {
        synchronized(writeLock) {
            val exec = channel ?: return false
            if (closed || !exec.isConnected) return false
            val output = exec.outputStream
            output.write("{\"heartbeat\":true}\n".toByteArray(StandardCharsets.UTF_8))
            output.flush()
            lastOutboundAtMs.set(System.currentTimeMillis())
            true
        }
    } catch (_: Exception) {
        runCatching { channel?.disconnect() }
        false
    }

    fun send(command: JSONObject) = synchronized(writeLock) {
        val exec = channel ?: error("Disconnected")
        require(exec.isConnected) { "Disconnected" }
        val bytes = (command.toString() + "\n").toByteArray(StandardCharsets.UTF_8)
        require(bytes.size < 4 * 1024 * 1024) { "Message too large" }
        val output = exec.outputStream // JSch creates a new buffered stream on each getter call.
        output.write(bytes)
        output.flush()
        lastOutboundAtMs.set(System.currentTimeMillis())
    }

    internal fun <T> withFiles(action: (ChannelSftp) -> T): T = synchronized(fileLock) {
        check(!closed)
        val ssh = session ?: error("Disconnected")
        // Session.isConnected becomes true before the SSH handshake finishes.
        check(ssh.isConnected && channel?.isConnected == true) { "SSH attach is not ready" }
        val files = ssh.openChannel("sftp") as ChannelSftp
        fileChannel = files
        try {
            files.connect(15000)
            runCatching { files.setBulkRequests(64) }
            check(!closed)
            action(files)
        } finally { files.disconnect(); fileChannel = null }
    }

    internal fun openPreviewTunnel(remoteHost: String, remotePort: Int): Int = synchronized(tunnelLock) {
        check(!closed) { "Disconnected" }
        val normalizedHost = remoteHost.trim().removePrefix("[").removeSuffix("]").lowercase(java.util.Locale.ROOT)
        require(isValidLoopbackHost(normalizedHost)) { "Preview tunnel supports loopback hosts only" }
        require(remotePort in 1..65535) { "Preview port must be 1..65535" }
        val ssh = session ?: error("Disconnected")
        check(ssh.isConnected && channel?.isConnected == true) { "SSH attach is not ready" }
        val targetKey = "$normalizedHost:$remotePort"
        val existingPort = previewLocalPort
        if (existingPort != null && previewRemoteKey == targetKey) {
            return existingPort
        }
        if (existingPort != null) {
            runCatching { ssh.delPortForwardingL("127.0.0.1", existingPort) }
            previewLocalPort = null
            previewRemoteKey = ""
        }
        val localPort = ssh.setPortForwardingL("127.0.0.1", 0, normalizedHost, remotePort)
        if (closed) {
            runCatching { ssh.delPortForwardingL("127.0.0.1", localPort) }
            error("Disconnected")
        }
        previewLocalPort = localPort
        previewRemoteKey = targetKey
        localPort
    }

    internal fun closePreviewTunnel() = synchronized(tunnelLock) {
        val activePort = previewLocalPort ?: return@synchronized
        previewLocalPort = null
        previewRemoteKey = ""
        val ssh = session
        if (ssh != null) {
            runCatching { ssh.delPortForwardingL("127.0.0.1", activePort) }
        }
    }

    internal fun execHostReload(
        config: Connection,
        action: HostReloadAction,
        timeoutMs: Long = 10_000L,
    ): RemoteExecResult = synchronized(controlLock) {
        check(!closed) { "Disconnected" }
        val ssh = session ?: error("Disconnected")
        check(ssh.isConnected && channel?.isConnected == true) { "SSH attach is not ready" }
        val targetPlatform = config.effectivePlatform()

        fun runOnce(cmd: String): RemoteExecResult {
            check(!closed) { "Disconnected" }
            val exec = ssh.openChannel("exec") as ChannelExec
            controlChannel = exec
            val errOut = BoundedRemoteOutputStream(64 * 1024)
            val stdOut = BoundedRemoteOutputStream(64 * 1024)
            val timedOut = java.util.concurrent.atomic.AtomicBoolean(false)
            val done = java.util.concurrent.CountDownLatch(1)
            val effectiveTimeoutMs = timeoutMs.coerceAtLeast(1_000L)
            val deadlineNanos = System.nanoTime() + effectiveTimeoutMs * 1_000_000L
            val watchdog = Thread({
                try {
                    if (!done.await(effectiveTimeoutMs, java.util.concurrent.TimeUnit.MILLISECONDS)) {
                        timedOut.set(true)
                        runCatching { exec.disconnect() }
                    }
                } catch (_: InterruptedException) {
                }
            }, "modex-ssh-reload-timeout").apply { isDaemon = true; start() }
            try {
                exec.setPty(false)
                exec.setCommand(cmd)
                exec.setErrStream(errOut, false)
                val input = exec.inputStream
                check(!closed) { "Disconnected" }
                exec.connect(effectiveTimeoutMs.coerceAtMost(15_000L).toInt())
                check(!closed) { "Disconnected" }
                val buf = ByteArray(4096)
                while (!closed && !timedOut.get()) {
                    val read = input.read(buf)
                    if (read < 0) break
                    if (read > 0) stdOut.write(buf, 0, read)
                }
                val exitDeadline = minOf(deadlineNanos, System.nanoTime() + 500_000_000L)
                while (!exec.isClosed && !closed && !timedOut.get() && System.nanoTime() < exitDeadline) {
                    Thread.sleep(10)
                }
                if (timedOut.get()) throw java.net.SocketTimeoutException("Host reload command timed out")
                if (closed) error("Disconnected")
                return RemoteExecResult(
                    exitCode = exec.exitStatus,
                    stdout = stdOut.text(),
                    stderr = errOut.text(),
                )
            } finally {
                done.countDown()
                runCatching { watchdog.interrupt() }
                runCatching { exec.disconnect() }
                if (controlChannel === exec) controlChannel = null
            }
        }

        val primary = remoteReloadCommand(
            binary = config.binary,
            state = config.state,
            action = action,
            platform = targetPlatform,
            powerShellCallOperator = false,
        )
        val first = runOnce(primary)
        if (
            targetPlatform == HostPlatform.WINDOWS &&
            windowsBinaryNeedsQuote(config.binary.trim()) &&
            shouldRetryWindowsPowerShellReload(first.exitCode, first.stdout, first.stderr) &&
            !closed
        ) {
            val psCmd = remoteReloadCommand(
                binary = config.binary,
                state = config.state,
                action = action,
                platform = targetPlatform,
                powerShellCallOperator = true,
            )
            return@synchronized chooseWindowsReloadResult(first, runOnce(psCmd))
        }
        first
    }

    fun close() {
        synchronized(handshakeLock) {
            closed = true
            preparedAttachmentsRootCache = null
            val opening = openThread
            if (opening != null && opening !== Thread.currentThread()) {
                opening.interrupt()
            }
            if (handshakeState == 0) {
                handshakeState = 1
                handshakeLock.notifyAll()
            }
        }
        synchronized(inboundSignal) { inboundSignal.notifyAll() }
        synchronized(heartbeatWake) { heartbeatWake.notifyAll() }
        val activeProxy = relayProxy
        val activeFiles = fileChannel
        val activeControl = controlChannel
        val activeChannel = channel
        val activeSession = session
        val activePreviewPort = previewLocalPort
        if (activeProxy == null && activeFiles == null && activeControl == null && activeChannel == null && activeSession == null && activePreviewPort == null) return
        if (!closeDispatched.compareAndSet(false, true)) return
        // JSch Channel.disconnect() writes SSH_MSG_CHANNEL_CLOSE synchronously before closing the
        // underlying socket/proxy. Offload teardown off the caller (Main) thread and close the relay
        // socket first so stalled writes/locks can never cause a Main-thread ANR or NetworkOnMainThreadException.
        dispatchCloseAsync {
            runCatching { closePreviewTunnel() }
            closeTransportResources(
                closeProxy = { activeProxy?.close() },
                closeFiles = { activeFiles?.disconnect(); activeControl?.disconnect() },
                closeExec = { activeChannel?.disconnect() },
                closeSession = { activeSession?.disconnect() },
            )
        }
    }
}

internal fun closeTransportResources(
    closeProxy: () -> Unit,
    closeFiles: () -> Unit,
    closeExec: () -> Unit,
    closeSession: () -> Unit,
) {
    runCatching(closeProxy)
    runCatching(closeFiles)
    runCatching(closeExec)
    runCatching(closeSession)
}

internal fun dispatchCloseAsync(task: () -> Unit): Thread =
    Thread(task, "modex-ssh-close").apply { isDaemon = true; start() }

internal data class RemoteExecResult(
    val exitCode: Int,
    val stdout: String,
    val stderr: String,
)

private class AttachAttemptException(
    val stderr: String,
    cause: Throwable,
) : Exception(cause.message, cause)

private class BoundedRemoteOutputStream(private val maxBytes: Int) : java.io.OutputStream() {
    private val bytes = ByteArrayOutputStream()

    @Synchronized
    override fun write(value: Int) {
        if (bytes.size() < maxBytes) bytes.write(value)
    }

    @Synchronized
    override fun write(buffer: ByteArray, offset: Int, len: Int) {
        val remaining = maxBytes - bytes.size()
        if (remaining > 0) bytes.write(buffer, offset, minOf(len, remaining))
    }

    @Synchronized
    fun text(): String = bytes.toString("UTF-8")
}

internal const val DIRECT_PROBE_COMMAND_ID = 2147483645L

private fun MessageDigestEqual(expected: String, actual: String) = java.security.MessageDigest.isEqual(expected.toByteArray(), actual.toByteArray())

internal fun readFrame(input: InputStream): JSONObject? {
    val bytes = ByteArrayOutputStream()
    while (true) {
        val next = input.read()
        if (next < 0) { require(bytes.size() == 0) { "Truncated frame" }; return null }
        if (next == 10) return JSONObject(bytes.toString("UTF-8"))
        require(bytes.size() < 32 * 1024 * 1024) { "Frame limit exceeded" }
        bytes.write(next)
    }
}
