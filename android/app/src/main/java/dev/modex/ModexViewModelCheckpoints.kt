package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.json.JSONObject

internal data class CheckpointRequest(
    val thread: String,
    val generation: Long,
    val revision: Long,
    val checkpointId: String = "",
    val method: String,
)

internal class CheckpointStateHolder(
    private val isConnected: () -> Boolean,
    private val selectedThread: () -> String,
    private val selectedWorkspace: () -> String,
    private val threadWorkspaces: () -> Map<String, String>,
    private val backendCapabilities: () -> BackendCapabilities,
    private val sessionCapabilities: () -> BackendCapabilities,
    private val selectionGeneration: () -> Long,
    private val connectionGeneration: () -> Long,
    private val isSwitching: () -> Boolean,
    private val isSessionBusy: () -> Boolean,
    private val hasPendingSessionDecision: () -> Boolean,
    private val orchestratorRuns: () -> List<OrchestratorRun>,
    private val isOrchestratorActionBusy: () -> Boolean,
    private val onRequest: (method: String, params: JSONObject, tag: String) -> Long?,
    private val onCheckpointRestored: (outcome: CheckpointRestoreOutcome, isOrchThread: Boolean) -> Unit,
) {
    private val requests = mutableMapOf<Long, CheckpointRequest>()
    private var listRevision = 0L
    private var previewRevision = 0L

    var checkpoints by mutableStateOf(emptyList<CheckpointItem>())
        private set
    var currentCheckpointId by mutableStateOf("")
        private set
    var checkpointsLoading by mutableStateOf(false)
        private set
    var checkpointsError by mutableStateOf("")
        private set
    var checkpointsUnsupportedReason by mutableStateOf("")
        private set
    var checkpointPreview by mutableStateOf<CheckpointPreview?>(null)
        private set
    var checkpointPreviewLoading by mutableStateOf(false)
        private set
    var checkpointPreviewError by mutableStateOf("")
        private set
    var checkpointRestoring by mutableStateOf(false)
        private set
    var restoredBanner by mutableStateOf<RestoredBanner?>(null)
        private set
    var orchestratorRunId by mutableStateOf("")

    fun currentScopeThread(): String =
        orchestratorRunId.trim().takeIf { it.isNotBlank() }?.let(::orchestratorRunNavThreadId) ?: selectedThread()

    private fun currentScopeWorkspace(): String {
        val runId = orchestratorRunId.trim()
        if (runId.isNotBlank()) {
            return orchestratorRuns().firstOrNull { it.id == runId }?.workspace.orEmpty()
        }
        return selectedWorkspace().ifBlank { threadWorkspaces()[selectedThread()].orEmpty() }
    }

    private fun currentGeneration(): Long =
        if (orchestratorRunId.isNotBlank()) connectionGeneration() else selectionGeneration()

    fun supportedForScope(scopeThread: String): Boolean =
        if (scopeThread.startsWith("orch:")) backendCapabilities().checkpoints else sessionCapabilities().checkpoints

    private fun busyForScope(scopeThread: String): Boolean {
        if (scopeThread.startsWith("orch:")) {
            val runId = scopeThread.removePrefix("orch:").trim()
            val run = orchestratorRuns().firstOrNull { it.id == runId }
            return run == null || run.isActive || isOrchestratorActionBusy()
        }
        return isSwitching() || isSessionBusy() || hasPendingSessionDecision()
    }

    fun takeRequest(id: Long): CheckpointRequest? = requests.remove(id)

    fun resetTransientState(clearScopeRunId: Boolean = false) {
        checkpoints = emptyList()
        currentCheckpointId = ""
        checkpointsLoading = false
        checkpointsError = ""
        checkpointsUnsupportedReason = ""
        checkpointPreview = null
        checkpointPreviewLoading = false
        checkpointPreviewError = ""
        checkpointRestoring = false
        restoredBanner = null
        if (clearScopeRunId) orchestratorRunId = ""
        listRevision++
        previewRevision++
        requests.clear()
    }

    fun refreshCheckpoints() {
        val scopeThread = currentScopeThread()
        val isOrch = scopeThread.startsWith("orch:")
        if (!supportedForScope(scopeThread) || !isConnected() || scopeThread.isBlank() || (!isOrch && isSwitching())) return
        val rev = ++listRevision
        val gen = currentGeneration()
        checkpointsLoading = true
        checkpointsError = ""
        val workspace = currentScopeWorkspace()
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread).put("limit", 30), workspace)
        onRequest("checkpoints/list", params, scopeThread)?.let {
            requests[it] = CheckpointRequest(scopeThread, gen, revision = rev, method = "checkpoints/list")
        } ?: run { checkpointsLoading = false }
    }

    fun previewCheckpoint(checkpointId: String) {
        val scopeThread = currentScopeThread()
        val isOrch = scopeThread.startsWith("orch:")
        if (!supportedForScope(scopeThread) || !isConnected() || scopeThread.isBlank() || checkpointId.isBlank() || (!isOrch && isSwitching())) return
        val rev = ++previewRevision
        val gen = currentGeneration()
        checkpointPreview = null
        checkpointPreviewLoading = true
        checkpointPreviewError = ""
        val workspace = currentScopeWorkspace()
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread).put("checkpoint_id", checkpointId), workspace)
        onRequest("checkpoints/preview", params, scopeThread)?.let {
            requests[it] = CheckpointRequest(scopeThread, gen, revision = rev, checkpointId = checkpointId, method = "checkpoints/preview")
        } ?: run { checkpointPreviewLoading = false }
    }

    fun clearCheckpointPreview() {
        previewRevision++
        checkpointPreview = null
        checkpointPreviewLoading = false
        checkpointPreviewError = ""
    }

    fun restoreCheckpoint(checkpointId: String) {
        val scopeThread = currentScopeThread()
        if (!supportedForScope(scopeThread) || !isConnected() || scopeThread.isBlank() || checkpointId.isBlank() ||
            checkpointRestoring || busyForScope(scopeThread)) return
        val rev = previewRevision
        val gen = currentGeneration()
        checkpointRestoring = true
        checkpointPreviewError = ""
        val workspace = currentScopeWorkspace()
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread).put("checkpoint_id", checkpointId), workspace)
        onRequest("checkpoints/restore", params, scopeThread)?.let {
            requests[it] = CheckpointRequest(scopeThread, gen, revision = rev, checkpointId = checkpointId, method = "checkpoints/restore")
        } ?: run { checkpointRestoring = false }
    }

    fun dismissRestoredBanner() {
        restoredBanner = null
    }

    fun applyResponse(method: String, req: CheckpointRequest?, frame: JSONObject) {
        val scopeThread = currentScopeThread()
        val scopeGen = currentGeneration()
        val active = req != null && isConnected() && req.thread == scopeThread && req.generation == scopeGen
        fun syncFlags() {
            checkpointsLoading = requests.values.any {
                it.method == "checkpoints/list" && it.thread == scopeThread && it.generation == scopeGen && it.revision == listRevision
            }
            checkpointPreviewLoading = requests.values.any {
                it.method == "checkpoints/preview" && it.thread == scopeThread && it.generation == scopeGen && it.revision == previewRevision
            }
            checkpointRestoring = requests.values.any {
                it.method == "checkpoints/restore" && it.thread == scopeThread && it.generation == scopeGen
            }
        }
        syncFlags()
        if (!active) return
        if (method == "checkpoints/list" && !shouldApplyCheckpointListResponse(
                connected = isConnected(),
                requestThread = req!!.thread,
                selectedThread = scopeThread,
                requestGeneration = req.generation,
                currentGeneration = scopeGen,
                requestRevision = req.revision,
                currentListRevision = listRevision,
            )
        ) return
        if (method == "checkpoints/preview" && req!!.revision != previewRevision) return
        val errMsg = frame.optJSONObject("error")?.optString("message").orEmpty()
        if (frame.has("error")) {
            when (method) {
                "checkpoints/list" -> checkpointsError = explainCheckpointError(errMsg, restoring = false)
                "checkpoints/preview" -> checkpointPreviewError = explainCheckpointError(errMsg, restoring = false)
                "checkpoints/restore" -> checkpointPreviewError = explainCheckpointError(errMsg, restoring = true)
            }
            return
        }
        val result = frame.optJSONObject("result")
        if (result == null) {
            when (method) {
                "checkpoints/list" -> checkpointsError = explainCheckpointError("", restoring = false)
                "checkpoints/preview" -> checkpointPreviewError = explainCheckpointError("", restoring = false)
                "checkpoints/restore" -> checkpointPreviewError = explainCheckpointError("", restoring = true)
            }
            return
        }
        when (method) {
            "checkpoints/list" -> {
                val parsed = readCheckpointsList(result)
                checkpoints = parsed.items
                checkpointsUnsupportedReason = parsed.unsupportedReason
                currentCheckpointId = parsed.currentCheckpointId
                checkpointsError = ""
            }
            "checkpoints/preview" -> {
                val parsed = readCheckpointPreview(result)
                if (parsed == null) {
                    checkpointPreviewError = explainCheckpointError("", restoring = false)
                } else {
                    checkpointPreview = parsed
                    checkpointPreviewError = ""
                }
            }
            "checkpoints/restore" -> {
                val outcome = readCheckpointRestoreOutcome(result)
                if (outcome == null) {
                    checkpointPreviewError = explainCheckpointError("", restoring = true)
                } else {
                    val targetTitle = checkpoints.firstOrNull { it.id == outcome.restoredId }?.localizedTitle() ?: "checkpoint"
                    val synced = applyCheckpointRestoredToState(
                        items = checkpoints,
                        currentCheckpointId = currentCheckpointId,
                        listRevision = listRevision,
                        restoredId = outcome.restoredId,
                        safetyCheckpoint = outcome.safetyCheckpoint,
                    )
                    checkpoints = synced.items
                    currentCheckpointId = synced.currentCheckpointId
                    listRevision = synced.listRevision
                    syncFlags()
                    previewRevision++
                    checkpointPreview = null
                    checkpointPreviewError = ""
                    restoredBanner = RestoredBanner(
                        restoredId = outcome.restoredId,
                        restoredTitle = targetTitle,
                        safetyCheckpointId = outcome.undoCheckpointId,
                        filesAdded = outcome.filesAdded,
                        filesModified = outcome.filesModified,
                        filesDeleted = outcome.filesDeleted,
                        restoredAtMs = System.currentTimeMillis(),
                    )
                    onCheckpointRestored(outcome, req.thread.startsWith("orch:"))
                }
            }
        }
    }

    fun onEvent(event: String, params: JSONObject) {
        val scopeThread = currentScopeThread()
        val scopeGen = currentGeneration()
        if (!supportedForScope(scopeThread) || extractEventThreadId(params) != scopeThread || scopeThread.isBlank()) return
        when (event) {
            "thread/checkpoint/created" -> {
                readCheckpointItem(params.optJSONObject("checkpoint"))?.let { created ->
                    val synced = applyCheckpointCreatedToState(
                        items = checkpoints,
                        currentCheckpointId = currentCheckpointId,
                        listRevision = listRevision,
                        created = created,
                    )
                    checkpoints = synced.items
                    currentCheckpointId = synced.currentCheckpointId
                    listRevision = synced.listRevision
                    checkpointsLoading = requests.values.any {
                        it.method == "checkpoints/list" && it.thread == scopeThread && it.generation == scopeGen && it.revision == listRevision
                    }
                    checkpointsUnsupportedReason = ""
                }
            }
            "thread/checkpoint/restored" -> {
                val safety = readCheckpointItem(params.optJSONObject("safety_checkpoint"))
                val restoredId = params.optString("restored_id").trim()
                val synced = applyCheckpointRestoredToState(
                    items = checkpoints,
                    currentCheckpointId = currentCheckpointId,
                    listRevision = listRevision,
                    restoredId = restoredId,
                    safetyCheckpoint = safety,
                )
                checkpoints = synced.items
                currentCheckpointId = synced.currentCheckpointId
                listRevision = synced.listRevision
                checkpointsLoading = requests.values.any {
                    it.method == "checkpoints/list" && it.thread == scopeThread && it.generation == scopeGen && it.revision == listRevision
                }
            }
        }
    }
}
