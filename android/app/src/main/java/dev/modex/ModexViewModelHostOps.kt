package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject

internal class HostOpsHolder(
    private val scope: CoroutineScope,
    private val isConnected: () -> Boolean,
    private val activeTransport: () -> SshTransport?,
    private val activeConfig: () -> Connection?,
    private val onRequest: (method: String, params: JSONObject, tag: String) -> Long?,
    private val onClearDrainingBannerError: () -> Unit,
) {
    var hostReloadState by mutableStateOf(HostReloadUiState())
        private set
    private var hostReloadJob: Job? = null
    private var hostReloadPollJob: Job? = null
    private var hostReloadGeneration = 0L

    private val hostStorageController = HostStorageStateController()
    var hostStorageState by mutableStateOf(hostStorageController.state)
        private set

    private val hostUpdateController = HostUpdateStateController()
    var hostUpdateState by mutableStateOf(hostUpdateController.state)
        private set

    private val hostDoctorController = HostDoctorStateController()
    var hostDoctorState by mutableStateOf(hostDoctorController.state)
        private set

    private val hostExtensionsController = HostExtensionsStateController()
    var hostExtensionsState by mutableStateOf(hostExtensionsController.state)
        private set

    var hostOpsRefreshing by mutableStateOf(false)
        private set
    val hasSnapshot: Boolean
        get() = hostReloadState.status != null ||
            hostUpdateState.checkResult != null ||
            hostStorageState.status != null ||
            hostDoctorState.report != null ||
            hostExtensionsState.snapshot != null

    fun beginTransientReconnect() {
        hostReloadJob?.cancel()
        hostReloadJob = null
        hostReloadPollJob?.cancel()
        hostReloadPollJob = null
        hostReloadGeneration++
        hostOpsRefreshing = true
    }

    fun endTransientReconnect() {
        hostOpsRefreshing = false
    }

    fun resetHostReloadState() {
        hostReloadJob?.cancel()
        hostReloadJob = null
        hostReloadPollJob?.cancel()
        hostReloadPollJob = null
        hostReloadGeneration++
        hostOpsRefreshing = false
        hostReloadState = HostReloadUiState()
    }

    fun resetHostStorageState() {
        hostStorageController.reset()
        hostStorageState = hostStorageController.state
    }

    fun resetHostUpdateState() {
        hostUpdateController.reset()
        hostUpdateState = hostUpdateController.state
    }

    fun resetHostDoctorState() {
        hostDoctorController.reset()
        hostDoctorState = hostDoctorController.state
    }

    fun resetHostExtensionsState() {
        hostExtensionsController.reset()
        hostExtensionsState = hostExtensionsController.state
    }

    fun isBusyForBackground(): Boolean =
        hostReloadState.acting ||
            hostReloadState.status?.draining == true ||
            hostReloadState.status?.committing == true ||
            hostUpdateState.updating ||
            hostStorageState.cleaning ||
            hostDoctorState.loading ||
            hostExtensionsState.togglingIds.isNotEmpty()

    fun onHostDrainingObserved() {
        if (!isConnected()) return
        val cur = hostReloadState
        if (cur.status?.draining != true && cur.status?.committing != true) {
            hostReloadState = cur.copy(
                status = (cur.status ?: HostReloadStatus()).copy(draining = true),
            )
            if (!cur.acting) {
                refreshHostReloadStatus(silent = true, forceCancelInFlight = true)
            }
            ensureHostReloadPolling()
        }
    }

    fun refreshHostReloadStatus(silent: Boolean = false, forceCancelInFlight: Boolean = false) {
        val currentTransport = activeTransport()
        val currentConfig = activeConfig()
        if (!isConnected() || currentTransport == null || currentConfig == null) return
        if (hostReloadState.acting) return
        if (silent && hostReloadState.loading && !forceCancelInFlight) return
        val gen = hostReloadGeneration
        hostReloadJob?.cancel()
        if (!silent) {
            hostReloadState = hostReloadState.copy(loading = true, error = "")
        } else if (forceCancelInFlight && hostReloadState.loading) {
            hostReloadState = hostReloadState.copy(loading = false)
        }
        hostReloadJob = scope.launch {
            try {
                val res = withContext(Dispatchers.IO) {
                    currentTransport.execHostReload(currentConfig, HostReloadAction.STATUS, timeoutMs = 10_000L)
                }
                if (gen != hostReloadGeneration || !isConnected() || activeTransport() !== currentTransport) return@launch
                if (res.exitCode == 0) {
                    val parsed = runCatching { parseHostReloadStatus(res.stdout) }.getOrNull()
                    if (parsed != null) {
                        val merged = mergeHostReloadStatus(hostReloadState.status, parsed)
                        val nextError = if (merged.lastError.isNotBlank() && !merged.draining && !merged.committing) {
                            merged.lastError
                        } else ""
                        val nextNotice = if (!merged.draining && !merged.committing || merged.lastError.isNotBlank()) {
                            ""
                        } else {
                            hostReloadState.notice
                        }
                        hostReloadState = hostReloadState.copy(
                            status = merged,
                            loading = false,
                            unsupported = false,
                            error = nextError,
                            notice = nextNotice,
                        )
                        if (merged.draining || merged.committing) {
                            ensureHostReloadPolling()
                        } else {
                            hostReloadPollJob?.cancel()
                            hostReloadPollJob = null
                        }
                    } else if (!silent) {
                        hostReloadState = hostReloadState.copy(
                            loading = false,
                            error = "Supervisor returned an invalid reload status.",
                        )
                    } else {
                        hostReloadState = hostReloadState.copy(loading = false)
                    }
                } else {
                    val failure = classifyHostReloadFailure(res.exitCode, res.stderr, res.stdout)
                    hostReloadState = hostReloadState.copy(
                        loading = false,
                        unsupported = hostReloadState.unsupported || failure.unsupported,
                        error = if (silent) hostReloadState.error else failure.message,
                    )
                    if (failure.unsupported) {
                        hostReloadPollJob?.cancel()
                        hostReloadPollJob = null
                    }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (failure: Exception) {
                if (gen != hostReloadGeneration || !isConnected() || activeTransport() !== currentTransport) return@launch
                hostReloadState = hostReloadState.copy(
                    loading = false,
                    error = if (silent) hostReloadState.error else (failure.message?.take(180).orEmpty().ifBlank { "Could not query host reload status." }),
                )
            }
        }
    }

    fun startHostReload() {
        runHostReloadMutation(HostReloadAction.START)
    }

    fun cancelHostReload() {
        runHostReloadMutation(HostReloadAction.CANCEL)
    }

    private fun runHostReloadMutation(action: HostReloadAction) {
        val currentTransport = activeTransport()
        val currentConfig = activeConfig()
        if (!isConnected() || currentTransport == null || currentConfig == null || hostReloadState.acting) return
        if (action == HostReloadAction.START && hostReloadState.unsupported) return
        val gen = hostReloadGeneration
        hostReloadJob?.cancel()
        hostReloadState = hostReloadState.copy(loading = false, acting = true, error = "", notice = "")
        hostReloadJob = scope.launch {
            try {
                val res = withContext(Dispatchers.IO) {
                    currentTransport.execHostReload(currentConfig, action, timeoutMs = 12_000L)
                }
                if (gen != hostReloadGeneration || !isConnected() || activeTransport() !== currentTransport) return@launch
                if (res.exitCode == 0) {
                    val parsed = runCatching { parseHostReloadStatus(res.stdout) }.getOrNull()
                    if (action == HostReloadAction.START) {
                        val next = parsed ?: (hostReloadState.status ?: HostReloadStatus()).copy(draining = true)
                        hostReloadState = hostReloadState.copy(
                            status = next,
                            acting = false,
                            unsupported = false,
                            error = "",
                            notice = if (next.activeCount == 0 && !next.committing) {
                                "Host ready to reload. Finishing flush…"
                            } else {
                                "Drain armed. Waiting for active work to finish…"
                            },
                        )
                        ensureHostReloadPolling()
                    } else {
                        hostReloadPollJob?.cancel()
                        hostReloadPollJob = null
                        onClearDrainingBannerError()
                        val next = mergeHostReloadStatus(
                            hostReloadState.status,
                            parsed ?: hostReloadState.status ?: HostReloadStatus(),
                        ).copy(
                            draining = false,
                            committing = false,
                        )
                        hostReloadState = hostReloadState.copy(
                            status = next,
                            acting = false,
                            error = "",
                            notice = "Host reload cancelled.",
                        )
                    }
                } else {
                    val failure = classifyHostReloadFailure(res.exitCode, res.stderr, res.stdout)
                    val committingHint = failure.message.contains("already committing", ignoreCase = true)
                    val nextStatus = if (committingHint) {
                        (hostReloadState.status ?: HostReloadStatus()).copy(committing = true, draining = false)
                    } else {
                        hostReloadState.status
                    }
                    hostReloadState = hostReloadState.copy(
                        status = nextStatus,
                        acting = false,
                        unsupported = hostReloadState.unsupported || failure.unsupported,
                        error = failure.message,
                    )
                    if (committingHint) ensureHostReloadPolling()
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (failure: Exception) {
                if (gen != hostReloadGeneration || !isConnected() || activeTransport() !== currentTransport) return@launch
                hostReloadState = hostReloadState.copy(
                    acting = false,
                    error = failure.message?.take(180).orEmpty().ifBlank { "Host reload command failed." },
                )
            }
        }
    }

    private fun ensureHostReloadPolling() {
        if (hostReloadPollJob?.isActive == true) return
        val gen = hostReloadGeneration
        hostReloadPollJob = scope.launch {
            repeat(90) {
                delay(2_000L)
                val currentTransport = activeTransport()
                val currentConfig = activeConfig()
                val cur = hostReloadState
                if (
                    gen != hostReloadGeneration ||
                    !isConnected() ||
                    currentTransport == null ||
                    currentConfig == null ||
                    cur.unsupported ||
                    (cur.status?.draining != true && cur.status?.committing != true)
                ) {
                    return@launch
                }
                if (cur.acting || cur.loading) return@repeat
                val res = runCatching {
                    withContext(Dispatchers.IO) {
                        currentTransport.execHostReload(currentConfig, HostReloadAction.STATUS, timeoutMs = 8_000L)
                    }
                }.getOrNull() ?: return@repeat
                if (gen != hostReloadGeneration || !isConnected() || activeTransport() !== currentTransport) return@launch
                if (res.exitCode == 0) {
                    val parsed = runCatching { parseHostReloadStatus(res.stdout) }.getOrNull() ?: return@repeat
                    val merged = mergeHostReloadStatus(hostReloadState.status, parsed)
                    val clearNotice = !merged.draining && !merged.committing || merged.lastError.isNotBlank()
                    hostReloadState = hostReloadState.copy(
                        status = merged,
                        error = merged.lastError.takeIf { it.isNotBlank() && !merged.draining && !merged.committing }
                            ?: hostReloadState.error.takeUnless { merged.draining || merged.committing }.orEmpty(),
                        notice = if (clearNotice) "" else hostReloadState.notice,
                    )
                    if (!merged.draining && !merged.committing) return@launch
                } else {
                    val failure = classifyHostReloadFailure(res.exitCode, res.stderr, res.stdout)
                    if (failure.unsupported) {
                        hostReloadState = hostReloadState.copy(unsupported = true, error = failure.message)
                        return@launch
                    }
                }
            }
        }
    }

    fun refreshHostStorage() {
        hostStorageController.beginStatusRefresh(isConnected()) {
            onRequest("storage/status", JSONObject(), "host-storage")
        }
        hostStorageState = hostStorageController.state
    }

    fun previewHostStorageCleanup(options: HostStorageCleanupOptions) {
        hostStorageController.beginPreview(options, isConnected()) { params ->
            onRequest("storage/cleanup", params, "host-storage")
        }
        hostStorageState = hostStorageController.state
    }

    fun runHostStorageCleanup(options: HostStorageCleanupOptions) {
        hostStorageController.beginCleanup(options, isConnected()) { params ->
            onRequest("storage/cleanup", params, "host-storage")
        }
        hostStorageState = hostStorageController.state
    }

    fun clearHostStoragePreview() {
        hostStorageController.clearPreview()
        hostStorageState = hostStorageController.state
    }

    fun applyHostStorageResponse(id: Long, method: String, frame: JSONObject) {
        val shouldRefresh = hostStorageController.onResponse(id, method, isConnected(), frame)
        hostStorageState = hostStorageController.state
        if (shouldRefresh) {
            refreshHostStorage()
        }
    }

    fun checkHostUpdate() {
        hostUpdateController.beginCheck(isConnected()) {
            onRequest("host/update/check", JSONObject(), "host-update")
        }
        hostUpdateState = hostUpdateController.state
    }

    fun applyHostUpdate(version: String = "", reload: Boolean = true) {
        hostUpdateController.beginApply(version, reload, isConnected()) { params ->
            onRequest("host/update/apply", params, "host-update")
        }
        hostUpdateState = hostUpdateController.state
    }

    fun applyHostUpdateResponse(id: Long, method: String, frame: JSONObject) {
        hostUpdateController.onResponse(id, method, isConnected(), frame)
        hostUpdateState = hostUpdateController.state
    }

    fun runHostDoctor(noNetwork: Boolean = false) {
        hostDoctorController.beginRun(noNetwork, isConnected()) { params ->
            onRequest("host/doctor", params, "host-doctor")
        }
        hostDoctorState = hostDoctorController.state
    }

    fun applyHostDoctorResponse(id: Long, frame: JSONObject) {
        hostDoctorController.onResponse(id, isConnected(), frame)
        hostDoctorState = hostDoctorController.state
    }

    fun refreshHostExtensions(workspace: String) {
        hostExtensionsController.beginList(workspace, isConnected()) { params ->
            onRequest("extensions/list", params, "host-extensions")
        }
        hostExtensionsState = hostExtensionsController.state
    }

    fun toggleHostMcp(itemId: String, enabled: Boolean, workspace: String) {
        hostExtensionsController.beginToggleMcp(itemId, enabled, workspace, isConnected()) { params ->
            onRequest("extensions/mcp/toggle", params, "host-extensions")
        }
        hostExtensionsState = hostExtensionsController.state
    }

    fun toggleHostSkill(itemId: String, enabled: Boolean, workspace: String) {
        hostExtensionsController.beginToggleSkill(itemId, enabled, workspace, isConnected()) { params ->
            onRequest("extensions/skill/toggle", params, "host-extensions")
        }
        hostExtensionsState = hostExtensionsController.state
    }

    fun applyHostExtensionsResponse(id: Long, method: String, frame: JSONObject) {
        hostExtensionsController.onResponse(id, method, isConnected(), frame)
        hostExtensionsState = hostExtensionsController.state
    }
}
