package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.io.ByteArrayInputStream
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import org.json.JSONObject

internal data class PreviewRequest(
    val thread: String,
    val generation: Long,
    val revision: Long,
    val method: String,
    val targetId: String = "",
    val autoOpen: Boolean = false,
    val silent: Boolean = false,
    val initialPath: String = "/",
    val switchToPane: Boolean = false,
)

internal class PreviewHostBridge(
    val scope: CoroutineScope,
    val isConnected: () -> Boolean,
    val activeTransport: () -> SshTransport?,
    val activeConfig: () -> Connection?,
    val selectedThread: () -> String,
    val ownedThread: () -> String,
    val selectedWorkspace: () -> String,
    val selectionGeneration: () -> Long,
    val connectionGeneration: () -> Long,
    val isSwitching: () -> Boolean,
    val isBusy: () -> Boolean,
    val isStopping: () -> Boolean,
    val isSteerSending: () -> Boolean,
    val isHistoryLoading: () -> Boolean,
    val isModeChanging: () -> Boolean,
    val isPermissionsWorking: () -> Boolean,
    val isPlanResponding: () -> Boolean,
    val isAttachmentWorking: () -> Boolean,
    val activeTurnId: () -> String,
    val messages: () -> List<ChatEntry>,
    val decisions: () -> List<JSONObject>,
    val backendCapabilities: () -> BackendCapabilities,
    val sessionCapabilities: () -> BackendCapabilities,
    val sessionAgent: () -> String,
    val sessionModel: () -> String,
    val sessionEffort: () -> String,
    val models: () -> List<ModelOption>,
    val runtimeDefaultModel: (String) -> ModelChoice,
    val agyOptionsUncertain: () -> Boolean,
    val agyModeRestoreRequired: () -> Boolean,
    val agyOptionsLoading: () -> Boolean,
    val hasJumpedHistory: () -> Boolean,
    val returnToLatestHistory: () -> Unit,
    val onRequest: (method: String, params: JSONObject, tag: String) -> Long?,
    val onRecordLocalPromptAndSteering: (reqId: Long, steerTurnId: String?, displayText: String, attachments: List<Attachment>) -> Unit,
    val onSetMainError: (String) -> Unit,
    val orchestratorRuns: () -> List<OrchestratorRun>,
    val isOrchestratorRunActionBusy: () -> Boolean,
    val sendOrchestratorFollowUp: (runId: String, message: String, replan: Boolean) -> Unit,
    val sendOrchestratorAnnotationFollowUp: (params: JSONObject) -> Long?,
    val onSetOrchestratorActionBusy: (Boolean) -> Unit,
    val onSetOrchestratorRunError: (String) -> Unit,
    val previewCacheDir: () -> java.io.File? = { null },
)

internal class PreviewStateHolder(
    private val host: PreviewHostBridge,
) {
    private val requests = mutableMapOf<Long, PreviewRequest>()
    private var listRevision = 0L
    private var tunnelGeneration = 0L
    private var annotationGeneration = 0L
    private var autoProbeJob: Job? = null
    private var pendingListRetry = false
    private val tunnelMutex = Mutex()

    var orchestratorRunId by mutableStateOf("")
    var targets by mutableStateOf(emptyList<PreviewTarget>())
        private set
    var targetsLoading by mutableStateOf(false)
        private set
    var targetsError by mutableStateOf("")
        private set
    var activeTunnel by mutableStateOf<PreviewTunnel?>(null)
        private set
    var tunnelConnecting by mutableStateOf(false)
        private set
    var tunnelError by mutableStateOf("")
        private set
    var annotationSending by mutableStateOf(false)
        private set
    var annotationError by mutableStateOf("")
        private set
    var annotationSentNonce by mutableIntStateOf(0)
        private set
    var codeUpdated by mutableStateOf(false)
    var dismissedPorts by mutableStateOf(emptySet<Int>())
        private set
    var openPaneNonce by mutableIntStateOf(0)
        private set

    fun currentScopeThread(): String =
        orchestratorRunId.trim().takeIf { it.isNotBlank() }?.let(::orchestratorRunNavThreadId) ?: host.selectedThread()

    private fun currentRpcWorkspace(): String {
        val runId = orchestratorRunId.trim()
        if (runId.isNotBlank()) {
            return host.orchestratorRuns().firstOrNull { it.id == runId }?.workspace.orEmpty()
        }
        return host.selectedWorkspace()
    }

    private fun currentGeneration(): Long =
        if (orchestratorRunId.isNotBlank()) host.connectionGeneration() else host.selectionGeneration()

    private fun supportedForScope(scopeThread: String): Boolean =
        if (scopeThread.startsWith("orch:")) host.backendCapabilities().previewTunnel else host.sessionCapabilities().previewTunnel

    fun takeRequest(id: Long): PreviewRequest? = requests.remove(id)

    fun clearJobs() {
        autoProbeJob?.cancel()
        autoProbeJob = null
    }

    fun markAnnotationFollowUpDone() {
        annotationSending = false
        annotationError = ""
        annotationSentNonce++
    }

    fun failAnnotationFollowUp(msg: String) {
        annotationSending = false
        annotationError = msg
    }

    fun resetTransientState(closeTunnel: Boolean, clearScopeRunId: Boolean = false) {
        if (closeTunnel) {
            closeTunnel()
        } else {
            tunnelGeneration++
            tunnelConnecting = false
        }
        clearJobs()
        pendingListRetry = false
        codeUpdated = false
        if (clearScopeRunId) {
            orchestratorRunId = ""
        }
        targets = emptyList()
        targetsLoading = false
        targetsError = ""
        dismissedPorts = emptySet()
        listRevision++
        annotationGeneration++
        annotationSending = false
        annotationError = ""
        requests.clear()
    }

    fun refreshTargets(silent: Boolean = false) {
        val scopeThread = currentScopeThread()
        val scopeGen = currentGeneration()
        if (!supportedForScope(scopeThread) || !host.isConnected() || scopeThread.isBlank()) return
        val inFlight = requests.values.any {
            it.method == "preview/list" && it.thread == scopeThread && it.generation == scopeGen
        }
        if (inFlight) {
            if (!silent) {
                targetsLoading = true
                targetsError = ""
                pendingListRetry = true
            }
            return
        }
        listRevision++
        val rev = listRevision
        if (!silent) {
            targetsLoading = true
            targetsError = ""
        }
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread), currentRpcWorkspace())
        host.onRequest("preview/list", params, scopeThread)?.let {
            requests[it] = PreviewRequest(
                thread = scopeThread,
                generation = scopeGen,
                revision = rev,
                method = "preview/list",
                silent = silent,
            )
        } ?: run {
            if (!silent) targetsLoading = false
        }
    }

    fun schedulePostTurnProbe() {
        val originThread = currentScopeThread()
        if (!supportedForScope(originThread) || !host.isConnected() || originThread.isBlank()) return
        autoProbeJob?.cancel()
        refreshTargets(silent = true)
        val originGen = currentGeneration()
        autoProbeJob = host.scope.launch {
            delay(2000L)
            if (!host.isConnected() || currentScopeThread() != originThread || currentGeneration() != originGen || activeTunnel != null) {
                return@launch
            }
            val recentLinks = if (originThread.startsWith("orch:")) {
                val runId = originThread.removePrefix("orch:").trim()
                latestOrchestratorPreviewLinks(host.orchestratorRuns().firstOrNull { it.id == runId })
            } else {
                latestAssistantPreviewLinks(host.messages())
            }
            if (resolveAutoPreviewSuggestion(targets, activeTunnel, dismissedPorts, recentLinks) == null) {
                refreshTargets(silent = true)
            }
        }
    }

    fun registerPort(
        port: Int,
        label: String = "",
        autoOpen: Boolean = true,
        initialPath: String = "/",
        switchToPane: Boolean = false,
    ) {
        val scopeThread = currentScopeThread()
        val scopeGen = currentGeneration()
        if (!supportedForScope(scopeThread) || !host.isConnected() || scopeThread.isBlank() || port !in 1..65535) return
        if (switchToPane) openPaneNonce++
        targetsLoading = true
        targetsError = ""
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread).put("port", port), currentRpcWorkspace()).apply {
            val cleanLabel = label.trim().take(80)
            if (cleanLabel.isNotEmpty()) put("label", cleanLabel)
        }
        host.onRequest("preview/register", params, scopeThread)?.let {
            requests[it] = PreviewRequest(
                thread = scopeThread,
                generation = scopeGen,
                revision = listRevision,
                method = "preview/register",
                autoOpen = autoOpen,
                initialPath = sanitizePreviewPath(initialPath),
                switchToPane = switchToPane,
            )
        } ?: run {
            targetsLoading = false
        }
    }

    fun unregisterTarget(targetId: String) {
        val cleanId = targetId.trim()
        val scopeThread = currentScopeThread()
        val scopeGen = currentGeneration()
        if (!supportedForScope(scopeThread) || !host.isConnected() || scopeThread.isBlank() || cleanId.isEmpty()) return
        if (activeTunnel?.target?.id == cleanId) {
            closeTunnel()
        }
        targetsError = ""
        host.onRequest("preview/unregister", JSONObject().put("id", cleanId), scopeThread)?.let {
            requests[it] = PreviewRequest(scopeThread, scopeGen, listRevision, "preview/unregister", targetId = cleanId)
        }
    }

    fun openTarget(
        target: PreviewTarget,
        initialPath: String = "/",
        switchToPane: Boolean = false,
    ) {
        val originThread = currentScopeThread()
        if (!supportedForScope(originThread) || !host.isConnected() || originThread.isBlank()) return
        if (target.port in 1..65535 && target.port in dismissedPorts) {
            dismissedPorts = dismissedPorts - target.port
        }
        val safePath = sanitizePreviewPath(initialPath)
        if (switchToPane) openPaneNonce++
        val existing = activeTunnel
        if (existing != null && !tunnelConnecting &&
            existing.target.port == target.port && existing.target.host == target.host
        ) {
            activeTunnel = existing.copy(
                target = target,
                initialPath = safePath,
                navigationNonce = existing.navigationNonce + 1,
            )
            tunnelError = ""
            codeUpdated = false
            return
        }
        val currentTransport = host.activeTransport() ?: return
        val gen = ++tunnelGeneration
        val originGen = currentGeneration()
        tunnelConnecting = true
        tunnelError = ""
        codeUpdated = false
        host.scope.launch {
            tunnelMutex.withLock {
                if (tunnelGeneration != gen || host.activeTransport() !== currentTransport || !host.isConnected() ||
                    currentScopeThread() != originThread || currentGeneration() != originGen
                ) {
                    if (tunnelGeneration == gen) tunnelConnecting = false
                    return@withLock
                }
                val result = withContext(Dispatchers.IO) {
                    runCatching { currentTransport.openPreviewTunnel(target.host, target.port) }
                }
                if (tunnelGeneration != gen || host.activeTransport() !== currentTransport || !host.isConnected() ||
                    currentScopeThread() != originThread || currentGeneration() != originGen
                ) {
                    if (tunnelGeneration == gen) tunnelConnecting = false
                    if (result.isSuccess && host.activeTransport() === currentTransport) {
                        withContext(Dispatchers.IO) { runCatching { currentTransport.closePreviewTunnel() } }
                    }
                    return@withLock
                }
                tunnelConnecting = false
                result.onSuccess { localPort ->
                    activeTunnel = PreviewTunnel(
                        target = target,
                        localPort = localPort,
                        initialPath = safePath,
                    )
                    tunnelError = ""
                    codeUpdated = false
                }.onFailure { failure ->
                    activeTunnel = null
                    tunnelError = explainPreviewError(failure.message.orEmpty())
                }
            }
        }
    }

    fun openLocalUrl(link: PreviewLoopbackLink) {
        val scopeThread = currentScopeThread()
        if (!supportedForScope(scopeThread) || !host.isConnected() || scopeThread.isBlank()) return
        val existing = targets.firstOrNull { it.port == link.port }
        if (existing != null) {
            openTarget(existing, initialPath = link.path, switchToPane = true)
        } else {
            registerPort(
                port = link.port,
                label = "",
                autoOpen = true,
                initialPath = link.path,
                switchToPane = true,
            )
        }
    }

    fun dismissSuggestion(port: Int) {
        if (port in 1..65535) {
            dismissedPorts = dismissedPorts + port
        }
    }

    fun markReloaded() {
        codeUpdated = false
    }

    fun askAgentToStartApp(): Boolean {
        val orchRunId = orchestratorRunId.trim()
        if (orchRunId.isNotEmpty()) {
            if (!host.backendCapabilities().previewTunnel || !host.backendCapabilities().orchestratorRuns ||
                !host.isConnected() || host.isOrchestratorRunActionBusy()
            ) {
                return false
            }
            val run = host.orchestratorRuns().firstOrNull { it.id == orchRunId } ?: return false
            if (!run.isTerminal) return false
            host.sendOrchestratorFollowUp(run.id, ASK_AGENT_START_APP_PROMPT, false)
            return true
        }
        val capabilities = host.sessionCapabilities()
        val selected = host.selectedThread()
        if (!capabilities.previewTunnel || !host.isConnected() || host.isBusy() || host.isStopping() || host.isSteerSending() ||
            host.isModeChanging() || host.isPermissionsWorking() || host.isPlanResponding() || host.isAttachmentWorking() ||
            host.isHistoryLoading() || host.isSwitching() || selected.isBlank() || host.ownedThread() != selected
        ) {
            return false
        }
        if (host.decisions().any { it.optString("thread_id") == selected }) return false
        if (capabilities.sessionOptions &&
            (host.agyOptionsUncertain() || host.agyModeRestoreRequired() || (capabilities.sessionModes && host.agyOptionsLoading()))
        ) {
            return false
        }
        val agent = host.sessionAgent()
        val allModels = host.models()
        val choice = resolveModelChoice(ModelChoice(host.sessionModel(), host.sessionEffort()), null, host.runtimeDefaultModel(agent), allModels)
        if (capabilities.providerModelDisambiguation && ambiguousOpenCodeModel(choice.model, allModels)) {
            host.onSetMainError(CHOOSE_OPENCODE_PROVIDER)
            return false
        }
        val params = withWorkspace(
            capabilities.supportedTurnStartParams(selected, ASK_AGENT_START_APP_PROMPT, choice.model, choice.effort, emptyList(), emptyList()),
            host.selectedWorkspace(),
        )
        val reqId = host.onRequest("turn/start", params, selected) ?: return false
        if (host.hasJumpedHistory()) host.returnToLatestHistory()
        host.onRecordLocalPromptAndSteering(
            reqId,
            if (capabilities.sessionOptions) "" else null,
            ASK_AGENT_START_APP_PROMPT,
            emptyList(),
        )
        return true
    }

    fun closeTunnel(dismissPort: Boolean = false) {
        val gen = ++tunnelGeneration
        val previous = activeTunnel
        dismissedPorts = dismissPortOnTunnelClose(dismissedPorts, previous, dismissPort)
        activeTunnel = null
        tunnelConnecting = false
        tunnelError = ""
        codeUpdated = false
        val currentTransport = host.activeTransport() ?: return
        host.scope.launch {
            tunnelMutex.withLock {
                if (tunnelGeneration != gen) return@withLock
                withContext(Dispatchers.IO) {
                    runCatching { currentTransport.closePreviewTunnel() }
                }
            }
        }
    }

    fun clearAnnotationError() {
        annotationError = ""
    }

    fun sendAnnotation(submission: PreviewAnnotationSubmission) {
        val orchRunId = orchestratorRunId.trim()
        if (orchRunId.isNotEmpty()) {
            sendOrchestratorAnnotation(orchRunId, submission)
            return
        }
        val capabilities = host.sessionCapabilities()
        val selected = host.selectedThread()
        if (!capabilities.previewTunnel || selected.isBlank() || annotationSending) return
        if (!host.isConnected()) {
            annotationError = "Reconnect to the host before sending visual feedback."
            return
        }
        if (host.ownedThread() != selected || host.isHistoryLoading() || host.isSwitching()) {
            annotationError = "Wait for this conversation to finish loading before sending."
            return
        }
        if (host.isModeChanging() || host.isPermissionsWorking() || host.isPlanResponding()) {
            annotationError = "Wait for the current session change to finish before sending."
            return
        }
        if (!capabilities.attachments) {
            annotationError = "This agent does not accept image attachments on this host."
            return
        }
        val turnIdAtStart = host.activeTurnId()
        if (host.isBusy() && (turnIdAtStart.isBlank() || host.isStopping() || !capabilities.steer || !capabilities.steerAttachments)) {
            annotationError = "Wait for the current turn to finish before sending a visual annotation."
            return
        }
        if (capabilities.sessionOptions &&
            (host.agyOptionsUncertain() || host.agyModeRestoreRequired() || (capabilities.sessionModes && host.agyOptionsLoading()))
        ) {
            annotationError = "Refresh session settings before sending."
            return
        }
        val agent = host.sessionAgent()
        val allModels = host.models()
        val choice = resolveModelChoice(ModelChoice(host.sessionModel(), host.sessionEffort()), null, host.runtimeDefaultModel(agent), allModels)
        if (capabilities.providerModelDisambiguation && ambiguousOpenCodeModel(choice.model, allModels)) {
            annotationError = CHOOSE_OPENCODE_PROVIDER
            return
        }
        val currentTransport = host.activeTransport() ?: return
        val currentConn = host.activeConfig() ?: return
        val originWorkspace = host.selectedWorkspace()
        val originSelection = host.selectionGeneration()
        val sendGen = ++annotationGeneration
        val bounds = computeAnnotationBounds(submission.strokes)
        val normalizedElement = submission.inspectedElement?.let { el ->
            if (submission.isReference) el.copy(isReference = true)
            else el.copy(source = shortenInspectSource(el.source, originWorkspace))
        }
        annotationSending = true
        annotationError = ""
        host.scope.launch {
            try {
                val (bytes, fileName) = withContext(Dispatchers.Default) {
                    composeAnnotatedBitmapBytes(submission.bitmap, submission.strokes)
                }
                val uploaded = withContext(Dispatchers.IO) {
                    val result = currentTransport.uploadAttachment(currentConn.state, fileName, ByteArrayInputStream(bytes)) {}
                    host.previewCacheDir()?.let { cache ->
                        runCatching { seedUploadedAttachmentCacheBytes(cache, currentConn.toString(), result, bytes) }
                    }
                    result
                }
                if (annotationGeneration != sendGen || host.activeTransport() !== currentTransport || !host.isConnected() ||
                    host.selectedThread() != selected || host.ownedThread() != selected ||
                    host.selectionGeneration() != originSelection || host.isSwitching()
                ) {
                    if (annotationGeneration == sendGen) annotationSending = false
                    return@launch
                }
                val liveCapabilities = host.sessionCapabilities()
                val liveTurnId = host.activeTurnId()
                if (host.isBusy() && (liveTurnId.isBlank() || host.isStopping() || !liveCapabilities.steer || !liveCapabilities.steerAttachments)) {
                    annotationSending = false
                    annotationError = "Turn state changed while uploading. Try sending again."
                    return@launch
                }
                val payload = PreviewAnnotationPayload(
                    uploadedPath = uploaded.path,
                    pageUrl = submission.pageUrl,
                    viewport = submission.viewport,
                    bounds = bounds,
                    comment = submission.comment,
                    voiceTranscript = submission.voiceTranscript,
                    consoleErrors = if (submission.isReference) emptyList() else submission.consoleErrors,
                    networkErrors = if (submission.isReference) emptyList() else submission.networkErrors,
                    inspectedElement = normalizedElement,
                    isReference = submission.isReference,
                )
                val parts = buildPreviewAnnotationParts(payload)
                val displayText = formatLocalPreviewDisplayText(payload)
                val params = withWorkspace(JSONObject().put("thread_id", selected).put("parts", parts), originWorkspace).apply {
                    if (liveCapabilities.turnModelOverride) {
                        if (choice.model.isNotBlank()) put("model", choice.model.trim())
                        if (choice.effort.isNotBlank()) put("effort", choice.effort)
                    }
                }
                val method = if (liveTurnId.isNotEmpty()) {
                    params.put("turn_id", liveTurnId)
                    "turn/steer"
                } else {
                    "turn/start"
                }
                val reqId = host.onRequest(method, params, selected)
                if (reqId == null) {
                    annotationSending = false
                    annotationError = "Could not send visual feedback. Reconnect and try again."
                    return@launch
                }
                if (host.hasJumpedHistory()) host.returnToLatestHistory()
                val steerTarget = when {
                    method == "turn/steer" -> liveTurnId
                    liveCapabilities.sessionOptions -> ""
                    else -> null
                }
                host.onRecordLocalPromptAndSteering(reqId, steerTarget, displayText, listOf(uploaded))
                annotationSending = false
                annotationError = ""
                annotationSentNonce++
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                if (annotationGeneration == sendGen && host.selectedThread() == selected && host.selectionGeneration() == originSelection) {
                    annotationSending = false
                    annotationError = "Could not upload annotated screenshot. Check SFTP access and try again."
                }
            }
        }
    }

    private fun sendOrchestratorAnnotation(orchRunId: String, submission: PreviewAnnotationSubmission) {
        if (!host.backendCapabilities().previewTunnel || !host.backendCapabilities().orchestratorRuns || annotationSending) return
        if (!host.isConnected()) {
            annotationError = "Reconnect to the host before sending visual feedback."
            return
        }
        val run = host.orchestratorRuns().firstOrNull { it.id == orchRunId }
        if (run == null) {
            annotationError = "Orchestrator run not found. Refresh and try again."
            return
        }
        if (!run.isTerminal || host.isOrchestratorRunActionBusy()) {
            annotationError = if (run.isAwaitingApproval) {
                "Resolve the pending Orchestrator approval gate before sending a visual annotation."
            } else {
                "Wait for the current Orchestrator step to finish before sending a visual annotation."
            }
            return
        }
        val currentTransport = host.activeTransport() ?: return
        val currentConn = host.activeConfig() ?: return
        val originWorkspace = run.worktreePath.ifBlank { run.workspace }
        val sendGen = ++annotationGeneration
        val originConnGen = host.connectionGeneration()
        val bounds = computeAnnotationBounds(submission.strokes)
        val normalizedElement = submission.inspectedElement?.let { el ->
            if (submission.isReference) el.copy(isReference = true)
            else el.copy(source = shortenInspectSource(el.source, originWorkspace))
        }
        annotationSending = true
        annotationError = ""
        host.scope.launch {
            try {
                val (bytes, fileName) = withContext(Dispatchers.Default) {
                    composeAnnotatedBitmapBytes(submission.bitmap, submission.strokes)
                }
                val uploaded = withContext(Dispatchers.IO) {
                    val result = currentTransport.uploadAttachment(currentConn.state, fileName, ByteArrayInputStream(bytes)) {}
                    host.previewCacheDir()?.let { cache ->
                        runCatching { seedUploadedAttachmentCacheBytes(cache, currentConn.toString(), result, bytes) }
                    }
                    result
                }
                if (annotationGeneration != sendGen || host.activeTransport() !== currentTransport || !host.isConnected() ||
                    host.connectionGeneration() != originConnGen || orchestratorRunId != orchRunId
                ) {
                    if (annotationGeneration == sendGen) annotationSending = false
                    return@launch
                }
                val liveRun = host.orchestratorRuns().firstOrNull { it.id == orchRunId }
                if (liveRun == null || !liveRun.isTerminal || host.isOrchestratorRunActionBusy()) {
                    annotationSending = false
                    annotationError = if (liveRun?.isAwaitingApproval == true) {
                        "Resolve the pending Orchestrator approval gate before sending a visual annotation."
                    } else {
                        "Orchestrator run state changed while uploading. Try sending again."
                    }
                    return@launch
                }
                val payload = PreviewAnnotationPayload(
                    uploadedPath = uploaded.path,
                    pageUrl = submission.pageUrl,
                    viewport = submission.viewport,
                    bounds = bounds,
                    comment = submission.comment,
                    voiceTranscript = submission.voiceTranscript,
                    consoleErrors = if (submission.isReference) emptyList() else submission.consoleErrors,
                    networkErrors = if (submission.isReference) emptyList() else submission.networkErrors,
                    inspectedElement = normalizedElement,
                    isReference = submission.isReference,
                )
                val parts = buildPreviewAnnotationParts(payload)
                host.onSetOrchestratorActionBusy(true)
                host.onSetOrchestratorRunError("")
                val params = JSONObject()
                    .put("run_id", orchRunId)
                    .put("replan", false)
                    .put("parts", parts)
                val reqId = host.sendOrchestratorAnnotationFollowUp(params)
                if (reqId == null) {
                    host.onSetOrchestratorActionBusy(false)
                    annotationSending = false
                    annotationError = "Could not send visual feedback. Reconnect and try again."
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                if (annotationGeneration == sendGen && host.connectionGeneration() == originConnGen && orchestratorRunId == orchRunId) {
                    annotationSending = false
                    annotationError = "Could not upload annotated screenshot. Check SFTP access and try again."
                }
            }
        }
    }

    fun applyResponse(method: String, req: PreviewRequest?, frame: JSONObject) {
        val scopeThread = currentScopeThread()
        val scopeGen = currentGeneration()
        val active = req != null && host.isConnected() && req.thread == scopeThread && req.generation == scopeGen
        val retryAfterList = active && method == "preview/list" && pendingListRetry
        if (retryAfterList) pendingListRetry = false
        targetsLoading = pendingListRetry || requests.values.any {
            it.thread == scopeThread && it.generation == scopeGen && !it.silent &&
                (it.method == "preview/list" && it.revision == listRevision || it.method == "preview/register")
        }
        if (!active) return
        if (method == "preview/list" && req!!.revision != listRevision) {
            if (retryAfterList) refreshTargets(silent = false)
            return
        }
        val errMsg = frame.optJSONObject("error")?.optString("message").orEmpty()
        if (frame.has("error")) {
            if (!req!!.silent) targetsError = explainPreviewError(errMsg)
            if (retryAfterList) refreshTargets(silent = false)
            return
        }
        val result = frame.optJSONObject("result")
        if (result == null) {
            if (!req!!.silent) targetsError = explainPreviewError("")
            if (retryAfterList) refreshTargets(silent = false)
            return
        }
        when (method) {
            "preview/list" -> {
                targets = readPreviewTargets(result)
                if (!req!!.silent) targetsError = ""
                if (retryAfterList) refreshTargets(silent = false)
            }
            "preview/register" -> {
                val created = readPreviewTarget(result.optJSONObject("target"))
                if (created == null) {
                    targetsError = explainPreviewError("")
                    return
                }
                targets = listOf(created) + targets.filterNot { it.id == created.id || it.port == created.port }
                targetsError = ""
                if (req!!.autoOpen) {
                    openTarget(created, initialPath = req.initialPath, switchToPane = req.switchToPane)
                }
            }
            "preview/unregister" -> {
                val removedId = req!!.targetId
                targets = targets.filterNot { it.id == removedId }
                targetsError = ""
            }
        }
    }
}
