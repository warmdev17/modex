package dev.modex

internal class ConnectionFailure(
    message: String,
    val recoverJournal: Boolean = false,
    val retryable: Boolean = false,
) : Exception(message)

// Faster early retries with a 10s ceiling across 10 foreground attempts (57.5s total) so handoffs
// recover promptly without 15s silent waits or infinite retry loops.
internal val AUTO_RECONNECT_DELAYS_MS = longArrayOf(500L, 1_000L, 2_000L, 3_000L, 5_000L, 8_000L, 8_000L, 10_000L, 10_000L, 10_000L)

internal fun nextAutoReconnectDelayMs(attempt: Int): Long? =
    AUTO_RECONNECT_DELAYS_MS.getOrNull(attempt)

internal fun shouldAutoReconnect(
    appInForeground: Boolean,
    reconnectAllowed: Boolean,
    manualDisconnect: Boolean,
    wasConnectedOrRetrying: Boolean,
    retryable: Boolean,
    attempt: Int,
): Boolean = appInForeground && reconnectAllowed && !manualDisconnect &&
    wasConnectedOrRetrying && retryable && nextAutoReconnectDelayMs(attempt) != null

internal fun nextUnexpectedDropState(
    wasConnectedOrRetrying: Boolean,
    reconnectAllowed: Boolean,
    manualDisconnect: Boolean,
    retryable: Boolean,
    pendingError: String,
): Boolean = when {
    manualDisconnect || !reconnectAllowed -> false
    pendingError.isNotBlank() && !retryable -> false
    wasConnectedOrRetrying && retryable -> true
    else -> false
}

internal const val BACKGROUND_IDLE_SLEEP_DELAY_MS = 180_000L

internal fun canSleepBackgroundSession(
    appInForeground: Boolean,
    idleSleepEnabled: Boolean,
    connected: Boolean,
    hasRunningTurns: Boolean,
    hasActiveOrchestratorRuns: Boolean,
    hasPendingDecisions: Boolean,
    hasInFlightRequests: Boolean,
    hasActiveAttachments: Boolean,
    hasActiveHostOps: Boolean = false,
): Boolean = !appInForeground &&
    idleSleepEnabled &&
    connected &&
    !hasRunningTurns &&
    !hasActiveOrchestratorRuns &&
    !hasPendingDecisions &&
    !hasInFlightRequests &&
    !hasActiveAttachments &&
    !hasActiveHostOps

internal fun shouldRecoverSessionOnForeground(
    reconnectAllowed: Boolean,
    manualDisconnect: Boolean,
    hadUnexpectedDrop: Boolean,
    reconnecting: Boolean,
    sleptForBackgroundIdle: Boolean = false,
): Boolean = reconnectAllowed && !manualDisconnect && (hadUnexpectedDrop || reconnecting || sleptForBackgroundIdle)

internal fun shouldSuppressTransportError(
    closed: Boolean,
    abortedByProbe: Boolean,
    abortedByTimeout: Boolean = false,
): Boolean = closed && !abortedByProbe && !abortedByTimeout

internal const val NETWORK_HANDOFF_RESTART_COOLDOWN_MS = 2_500L

internal fun shouldRestartConnectingOnNetworkChange(
    appInForeground: Boolean,
    connected: Boolean,
    connecting: Boolean,
    reconnectAllowed: Boolean,
    manualDisconnect: Boolean,
    elapsedSinceLastRestartMs: Long,
    cooldownMs: Long = NETWORK_HANDOFF_RESTART_COOLDOWN_MS,
): Boolean = appInForeground &&
    !connected &&
    connecting &&
    reconnectAllowed &&
    !manualDisconnect &&
    (elapsedSinceLastRestartMs < 0L || elapsedSinceLastRestartMs >= cooldownMs)

internal fun shouldShowReconnectNowBanner(
    connected: Boolean,
    connecting: Boolean,
    reconnecting: Boolean,
    errorBlank: Boolean,
    slowElapsed: Boolean,
): Boolean = !connected &&
    errorBlank &&
    ((reconnecting && !connecting) || ((connecting || reconnecting) && slowElapsed))

internal fun shouldKickCloudHostReconnect(
    connected: Boolean,
    connecting: Boolean,
    reconnecting: Boolean,
): Boolean = !connected && reconnecting && !connecting

// Classify locally; never display raw SSH errors, stderr, keys or endpoint tokens.
internal fun connectionFailure(
    stage: String,
    error: Exception,
    stderr: String = "",
    networkStatus: DeviceNetworkStatus = NetworkStatusSnapshot.current,
): ConnectionFailure {
    val detail = (stderr + "\n" + error.message.orEmpty()).lowercase()
    val recoverJournal = stage == "attach" && stderr.lineSequence().any {
        it.trim() in setOf(
            "modex-host: supervisor instance changed; do not reuse cursor",
            "modex-host: replay gap: cursor older than retained events",
            "modex-host: cursor ahead of supervisor journal",
        )
    }
    val relayCause = (error as? RelayConnectException) ?: (error.cause as? RelayConnectException)
    val offlineRelay = stage == "relay" &&
        relayCause?.code != "config" &&
        (relayCause?.code == "offline_network" || !networkStatus.hasValidatedInternet)
    val message = when {
        "frame limit exceeded" in detail -> "Host sent more history than this app supports. Update Modex and modex-host, then reconnect."
        offlineRelay && networkStatus == DeviceNetworkStatus.CAPTIVE_PORTAL ->
            trNow(
                "Your mobile data plan may be out or Wi-Fi requires a login page. Restore internet access and try again.",
                "Gói cước 4G/5G có thể đã hết hoặc Wi-Fi yêu cầu trang đăng nhập. Hãy khôi phục Internet rồi thử lại.",
            )
        offlineRelay ->
            trNow(
                "No internet access. Check your mobile data plan or Wi-Fi, then try again.",
                "Không có truy cập Internet. Kiểm tra gói cước 4G/5G hoặc Wi-Fi rồi thử lại.",
            )
        stage == "relay" && relayCause?.code == "timeout" ->
            trNow(
                "Connection to Modex Cloud Relay timed out. Check your internet connection and try again.",
                "Kết nối tới Modex Cloud Relay bị quá thời gian. Kiểm tra lại mạng rồi thử lại.",
            )
        stage == "relay" && relayCause?.code == "tls" ->
            trNow(
                "Relay TLS verification failed. If your mobile data plan ran out or Wi-Fi needs sign-in, restore internet first; otherwise verify the Relay URL and TLS fingerprint.",
                "Xác minh TLS của Relay thất bại. Nếu gói cước 4G/5G đã hết hoặc Wi-Fi cần đăng nhập, hãy khôi phục mạng trước; nếu không hãy kiểm tra URL Relay và dấu vân tay TLS.",
            )
        stage == "relay" && relayCause?.code == "auth" -> "Relay authentication failed. Check the Modex Cloud client token."
        stage == "relay" && relayCause?.code == "forbidden" -> "This relay token cannot access the configured Host ID."
        stage == "relay" && relayCause?.code == "offline" -> "Remote host is offline on Modex Cloud Relay. Check that modex-host --relay is running on the computer."
        stage == "relay" && relayCause?.code == "target" -> "Relay reached your computer, but its local SSH service did not respond on loopback."
        stage == "relay" && relayCause?.code == "limit" -> "Relay stream limit reached for this host. Disconnect unused sessions and try again."
        stage == "relay" ->
            trNow(
                "Could not reach Modex Cloud Relay. Check your internet connection and relay server status.",
                "Không thể kết nối tới Modex Cloud Relay. Kiểm tra kết nối Internet và trạng thái máy chủ Relay.",
            )
        stage == "fingerprint" -> "SSH host fingerprint does not match. Verify the negotiated host key on the target."
        stage == "key" -> "SSH key could not be loaded. Import a supported unencrypted private key."
        stage == "config" -> "Invalid connection settings. Check hostname, port, SHA256 fingerprint and absolute host/state paths."
        stage == "ssh" && ("auth fail" in detail || "authentication" in detail) -> "SSH authentication failed. Check SSH username and whether this key is authorized on the target."
        stage == "ssh" -> "SSH connection failed. Check the current host IP, port, network, sshd and SSH algorithm compatibility."
        stage == "attach" && "another client is attached" in detail -> "Supervisor already has another client attached. Disconnect that client, then reconnect here."
        stage == "attach" && "too many clients attached" in detail -> "Supervisor reached its concurrent client limit. Close unused Modex clients, then reconnect."
        stage == "attach" && "previous client did not disconnect in time" in detail -> "Previous connection from this device is still closing. Reconnect in a moment."
        stage == "attach" && "pending decisions exceed relay limit" in detail -> "Host has too many pending decisions to replay. Resolve them on your computer, then reconnect."
        recoverJournal -> "Session sync was interrupted. Reconnect to refresh it and review any uncertain actions."
        stage == "attach" && "supervisor is unavailable" in detail -> "SSH connected, but the supervisor is unavailable. Check the host state directory and start the supervisor."
        stage == "attach" && ("not found" in detail || "no such file" in detail || "unknown command:" in detail || "is not recognized" in detail || "permission denied" in detail) -> "SSH connected, but the remote host binary could not run. Check its absolute path and executable permission; /tmp files may disappear after reboot."
        stage == "attach" -> "SSH connected, but supervisor attach failed. Check the remote binary, private state directory and running supervisor."
        else -> "Supervisor connection stopped or returned an invalid frame. Reconnect to observe; do not resend uncertain prompts."
    }
    val permanentAttachError = "not found" in detail ||
        "no such file" in detail ||
        "unknown command:" in detail ||
        "is not recognized" in detail ||
        "permission denied" in detail ||
        "authentication failed" in detail ||
        "invalid supervisor reply" in detail ||
        "too many clients attached" in detail ||
        "pending decisions exceed relay limit" in detail ||
        recoverJournal
    val retryable = when {
        "frame limit exceeded" in detail -> false
        stage == "stream" -> true
        stage == "attach" && !permanentAttachError ->
            "another client is attached" in detail ||
                "previous client did not disconnect in time" in detail ||
                "supervisor closed before attach" in detail ||
                "supervisor handshake failed" in detail ||
                "supervisor is unavailable" in detail ||
                "supervisor connection closed" in detail ||
                "truncated frame" in detail ||
                error is java.io.IOException ||
                error is com.jcraft.jsch.JSchException
        stage == "relay" ->
            offlineRelay ||
                relayCause == null ||
                relayCause.code == "connect" ||
                relayCause.code == "target" ||
                relayCause.code == "timeout" ||
                relayCause.code == "offline_network"
        stage == "ssh" -> "auth fail" !in detail && "authentication" !in detail
        else -> false
    }
    return ConnectionFailure(message, recoverJournal, retryable)
}
