package dev.modex

import androidx.core.content.edit

import android.app.Application
import android.content.Context
import android.content.Intent
import android.util.Base64
import androidx.compose.runtime.snapshotFlow
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.concurrent.atomic.AtomicReference

private val UNCERTAIN_WRITE_METHODS = setOf(
    "turn/start", "turn/steer", "turn/interrupt",
    "decision/respond", "plans/respond", "threads/permissions",
    "threads/goal/set", "threads/goal/clear", "checkpoints/restore",
    "git/stage", "git/stage_hunk", "git/discard", "git/discard_hunk",
    "git/checkout", "git/stash", "git/commit", "git/push",
    "snippets/upsert", "snippets/delete",
    "accounts/switch", "accounts/create", "accounts/delete", "orchestrator/config/set",
    "orchestrator/run/start", "orchestrator/run/approve", "orchestrator/run/retry", "orchestrator/run/followup", "orchestrator/run/cleanup", "orchestrator/run/delete",
)

internal data class HubReconnectPlan(
    val clearDecisions: Boolean,
    val clearPending: Boolean,
    val uncertainWrite: Boolean,
    val uncertainOrchestrator: Boolean,
    val resumeThread: String,
)

internal fun planHubReconnect(
    recovering: Boolean,
    hubMode: Boolean,
    resynced: Boolean,
    pendingMethods: Collection<String>,
    reconnectThread: String,
): HubReconnectPlan {
    if (recovering) {
        return HubReconnectPlan(
            clearDecisions = true,
            clearPending = true,
            uncertainWrite = pendingMethods.any { it in UNCERTAIN_WRITE_METHODS },
            uncertainOrchestrator = pendingMethods.any { it.startsWith("orchestrator/run/") },
            resumeThread = "",
        )
    }
    if (!hubMode) {
        return HubReconnectPlan(
            clearDecisions = false,
            clearPending = false,
            uncertainWrite = false,
            uncertainOrchestrator = false,
            resumeThread = reconnectThread,
        )
    }
    val hasPending = pendingMethods.isNotEmpty()
    val uncertainWrite = hasPending && pendingMethods.any { it in UNCERTAIN_WRITE_METHODS }
    val uncertainOrch = hasPending && pendingMethods.any { it.startsWith("orchestrator/run/") }
    return HubReconnectPlan(
        clearDecisions = resynced,
        clearPending = hasPending,
        uncertainWrite = uncertainWrite,
        uncertainOrchestrator = uncertainOrch,
        resumeThread = if (uncertainWrite) "" else reconnectThread,
    )
}

internal sealed class StreamSignal {
    data class Hello(val capabilities: BackendCapabilities, val journal: JournalState, val recovering: Boolean) : StreamSignal()
    data class Frame(val frame: JSONObject, val journal: JournalState) : StreamSignal()
}

internal data class OutboundRpc(
    val id: Long,
    val method: String,
    val tag: String,
    val command: JSONObject,
)

internal class TransportRpcQueue(
    private val sendFn: (JSONObject) -> Unit,
    scope: CoroutineScope,
    ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
    private val onSendFailed: (OutboundRpc) -> Unit,
) {
    private val channel = Channel<OutboundRpc>(Channel.UNLIMITED)

    init {
        scope.launch(ioDispatcher) {
            for (item in channel) {
                try {
                    sendFn(item.command)
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (_: Exception) {
                    onSendFailed(item)
                }
            }
        }
    }

    fun enqueue(id: Long, method: String, tag: String, command: JSONObject): Boolean =
        channel.trySend(OutboundRpc(id, method, tag, command)).isSuccess

    fun close() {
        channel.close()
    }
}

private const val MAX_HANDLED_PLANS = 256
private const val MAX_TRACKED_THREAD_METADATA = 512

internal fun appendBoundedSet(current: Set<String>, value: String, maxSize: Int = MAX_HANDLED_PLANS): Set<String> {
    val clean = value.trim()
    if (clean.isEmpty()) return current
    val next = LinkedHashSet<String>(current.size + 1)
    for (entry in current) {
        if (entry != clean) next.add(entry)
    }
    next.add(clean)
    while (next.size > maxSize) {
        val it = next.iterator()
        if (!it.hasNext()) break
        it.next()
        it.remove()
    }
    return next
}

internal fun <V> putBoundedMap(
    current: Map<String, V>,
    key: String,
    value: V,
    maxSize: Int = MAX_TRACKED_THREAD_METADATA,
): Map<String, V> {
    if (key.isBlank()) return current
    val next = LinkedHashMap<String, V>(current.size + 1)
    for ((k, v) in current) {
        if (k != key) next[k] = v
    }
    next[key] = value
    while (next.size > maxSize) {
        val it = next.entries.iterator()
        if (!it.hasNext()) break
        it.next()
        it.remove()
    }
    return next
}

internal fun putBoundedMutableMap(
    target: MutableMap<String, Long>,
    key: String,
    value: Long,
    maxSize: Int = MAX_TRACKED_THREAD_METADATA,
) {
    if (key.isBlank()) return
    target.remove(key)
    target[key] = value
    while (target.size > maxSize) {
        val it = target.entries.iterator()
        if (!it.hasNext()) break
        it.next()
        it.remove()
    }
}

internal fun ModexViewModel.restoreSavedState() {
    try {
        saved.load()?.let { data ->
            val c = data.getJSONObject("connection")
            config = connectionFromJson(c)
            savedConnection = config
            getApplication<ModexApplication>().connections.updateHostMeta(storageName, connection = config)
            key = Base64.decode(data.getString("key"), Base64.NO_WRAP); keyLoaded = true
            journal = JournalState(data.optString("instance").ifEmpty { null }, data.optLong("cursor"))
            clientId = data.optString("client_id").takeIf(::validClientId) ?: generateClientId()
            var loadedPlans = emptySet<String>()
            data.optJSONArray("handled_plans")?.let { a ->
                for (i in 0 until a.length()) {
                    loadedPlans = appendBoundedSet(loadedPlans, a.getString(i))
                }
            }
            handledPlans = loadedPlans
            var loadedChoices = emptyMap<String, ModelChoice>()
            readModelChoices(data.optJSONObject("model_choices")).forEach { (k, v) ->
                loadedChoices = putBoundedMap(loadedChoices, k, v)
            }
            modelChoices = loadedChoices
            hostChoice = readModelChoice(data.optJSONObject("host_choice")) ?: ModelChoice()
            data.optJSONObject("chat_agents")?.let { rawAgents ->
                val restoredAgents = readChatAgents(rawAgents)
                if (restoredAgents.isNotEmpty()) chatAgents = restoredAgents
            }
            modelCatalogueCache.restore(data.optJSONArray("model_catalogue_cache"))
            lastThread = data.optString("last_thread").ifBlank { data.optString("selected") }
            lastProjectParent = data.optString("last_project_parent")
            expandedProjects = readExpandedProjects(data.optJSONArray("expanded_projects"))
            projectsCollapsed = data.optBoolean("projects_collapsed", false)
            pinnedThreads = readPinnedThreads(data.optJSONArray("pinned_threads"))
            historyCache.restore(data.optJSONObject("history_cache"))
            readSidebarCache(data.optJSONObject("sidebar_cache"))?.let { sidebar ->
                projects = sidebar.projects
                threads = sidebar.threads
                titles = sidebar.titles
                threadWorkspaces = sidebar.workspaces
                threadAgents = sidebar.agents
                projectMembership = sidebar.membership
                val seedAgents = (sidebar.agents.values + LEGACY_ROUTED_AGENTS).filter(::validRuntimeId).distinct()
                seedAgents.forEach { agentId ->
                    val grouped = sidebar.threads.filter { id ->
                        (sidebar.agents[id] ?: threadAgent(JSONObject().put("id", id))) == agentId
                    }
                    if (grouped.isNotEmpty()) sharedThreadPages.seed(agentId, grouped, sidebar.updatedAtMs)
                }
                if (sidebar.updatedAtMs.isNotEmpty()) threads = sharedThreadPages.ids
            }
            val prefAgent = runCatching { getApplication<ModexApplication>().appPrefs.defaultAgent }.getOrDefault("")
            val seedAgent = prefAgent.takeIf { id -> id.isNotBlank() && chatAgents.any { it.id == id && it.ready } }
                ?: lastThread.takeIf(String::isNotBlank)?.let { threadAgents[it] }
                ?: defaultChatAgent(backendCapabilities)
            val seedCaps = runtimeCapabilities(backendCapabilities, chatAgents, seedAgent)
            val seedScope = modelCatalogueCacheScope(seedAgent, "", seedCaps)
            modelCatalogueCache.get(seedScope)?.let { cached ->
                models = cached.models
                modelCatalogStatus = cached.status
                newChatModels = cached.models
                newChatModelCatalogStatus = cached.status
                newChatModelsScope = seedScope
            }
            // A stored selection is display data, not a remote writer lease.
            sessions.clearSelection()
            sessions.restoreActivity(data.optJSONObject("active_turns"), data.optJSONObject("active_turn_starts"))
            selectedWorkspace = data.optString("selected_workspace")
            attachments.restoreDirectories(data.optJSONObject("attachment_directories"))

            decisions = data.optJSONArray("decisions")?.let { list ->
                (0 until list.length()).mapNotNull { i ->
                    list.optJSONObject(i)?.takeIf { d -> !d.isNull("decision_id") && d.optString("decision_id").isNotBlank() }
                }
            } ?: emptyList()
            val requests = data.optJSONArray("pending") ?: JSONArray()
            for (i in 0 until requests.length()) {
                val r = requests.getJSONObject(i); pending[r.getLong("id")] = r.getString("method") to r.getString("tag")
                val storedDraft = r.optJSONObject("steering_draft")
                if (r.getString("method") == "turn/steer" || (r.getString("method") == "turn/start" && storedDraft != null)) {
                    val draft = storedDraft?.let { PromptDraft(it.getString("text"), readReferenceDraft(it.optString("references"))) }
                    steeringDrafts[r.getLong("id")] = SteeringDraft(r.getString("tag"), draft, r.optString("expected_turn_id"))
                }
                if (r.getString("method") == "plans/respond") handledPlans = appendBoundedSet(handledPlans, r.getString("tag"))
                if (r.getString("method") == "decision/respond") answeringDecisionIds += r.getString("tag")
                if (r.getString("method") == "threads/mode") modeChanging = true
                if (r.getString("method") in setOf("threads/goal/set", "threads/goal/clear")) goalUncertain = true
            }
        }
    } catch (_: Exception) {
        error = "Saved host could not be unlocked. Open Edit host to enter the details and import the SSH key again."
    }
}

internal const val PERSIST_URGENT_DELAY_MS = 200L
internal const val PERSIST_STREAMING_FOREGROUND_DELAY_MS = 4_000L
internal const val PERSIST_STREAMING_BACKGROUND_DELAY_MS = 10_000L

internal fun nextPersistDelayMs(urgent: Boolean, appInForeground: Boolean): Long = when {
    urgent -> PERSIST_URGENT_DELAY_MS
    appInForeground -> PERSIST_STREAMING_FOREGROUND_DELAY_MS
    else -> PERSIST_STREAMING_BACKGROUND_DELAY_MS
}

internal fun ModexViewModel.schedulePersistImpl(urgent: Boolean) {
    if (config == null || key == null) return
    if (urgent) saveUrgent = true
    if (saveJob?.isActive == true) {
        if (urgent && !saveJobUrgent && !saveWriting) {
            saveJob?.cancel()
        } else {
            saveDirty = true
            return
        }
    }
    val mySeq = ++saveJobSeq
    var nextDelay = nextPersistDelayMs(saveUrgent, getApplication<ModexApplication>().appInForeground)
    saveJobUrgent = saveUrgent
    saveJob = viewModelScope.launch {
        try {
            do {
                delay(nextDelay)
                saveDirty = false
                saveUrgent = false
                saveJobUrgent = false
                val c = config ?: return@launch
                val privateKey = key?.copyOf() ?: return@launch
                val revision = saved.revision()
                // Capture cheap immutable references on Main, then run heavy JSON/Base64 serialization on IO.
                val cachedPages = historyCache.pages().toMutableList()
                val selectedSnap = selected
                val messagesSnap = messages
                val visibleSnap = visibleHistory
                val archivedSnap = archived
                val projectsSnap = projects
                val threadsSnap = threads
                val titlesSnap = titles
                val workspacesSnap = threadWorkspaces
                val agentsSnap = threadAgents
                val membershipSnap = projectMembership
                val updatedAtMsSnap = sharedThreadPages.timestampsSnapshot()
                val instanceSnap = journal.instance.orEmpty()
                val cursorSnap = journal.cursor
                val clientIdSnap = clientId
                val modelChoicesSnap = modelChoices
                val hostChoiceSnap = hostChoice
                val chatAgentsSnap = chatAgents
                val catalogueCacheSnap = modelCatalogueCache.entriesSnapshot()
                val selectedWorkspaceSnap = selectedWorkspace
                val attachmentDirsJson = attachments.directoriesJson()
                val activeTurnsJson = sessions.activityJson()
                val activeTurnStartsJson = sessions.activityStartsJson()
                val lastThreadSnap = lastThread
                val lastProjectParentSnap = lastProjectParent
                val expandedProjectsSnap = expandedProjects
                val projectsCollapsedSnap = projectsCollapsed
                val pinnedThreadsSnap = pinnedThreads
                val handledPlansSnap = handledPlans.toList()
                val decisionsSnap = decisions
                val pendingSnap = pending.entries.map { (id, op) ->
                    Triple(id, op, steeringDrafts[id])
                }
                saveWriting = true
                try {
                    withContext(Dispatchers.IO) {
                        try {
                            if (selectedSnap.isNotBlank()) {
                                cachedPages.removeAll { it.first == selectedSnap }
                                cachedPages += selectedSnap to (visibleSnap ?: CachedHistory(emptyList(), "", "")).copy(entries = messagesSnap, revision = "")
                            }
                            val sidebarJson = if (!archivedSnap && (projectsSnap.isNotEmpty() || threadsSnap.isNotEmpty())) {
                                sidebarCacheToJson(projectsSnap, threadsSnap, titlesSnap, workspacesSnap, agentsSnap, membershipSnap, updatedAtMsSnap)
                            } else null
                            val snapshot = JSONObject().put("connection", c.toJson())
                                .put("key", Base64.encodeToString(privateKey, Base64.NO_WRAP)).put("instance", instanceSnap).put("cursor", cursorSnap).put("client_id", clientIdSnap).put("selected", selectedSnap)
                                .put("model_choices", modelChoicesJson(modelChoicesSnap)).put("host_choice", hostChoiceSnap.toJson()).put("selected_workspace", selectedWorkspaceSnap).put("attachment_directories", attachmentDirsJson)
                                .put("chat_agents", chatAgentsToJson(chatAgentsSnap))
                                .put("model_catalogue_cache", modelCatalogueCacheSnapshotToJson(catalogueCacheSnap))
                                .put("active_turns", activeTurnsJson).put("active_turn_starts", activeTurnStartsJson).put("last_thread", lastThreadSnap).put("last_project_parent", lastProjectParentSnap).put("expanded_projects", JSONArray(expandedProjectsSnap)).put("projects_collapsed", projectsCollapsedSnap).put("pinned_threads", JSONArray(pinnedThreadsSnap))
                                .apply { if (sidebarJson != null) put("sidebar_cache", sidebarJson) }
                                .put("handled_plans", JSONArray(handledPlansSnap)).put("decisions", JSONArray(decisionsSnap))
                                .put("pending", JSONArray().apply {
                                    pendingSnap.forEach { (id, op, steerMeta) ->
                                        val entry = JSONObject().put("id", id).put("method", op.first).put("tag", op.second)
                                        steerMeta?.draft?.let { draft ->
                                            entry.put("steering_draft", JSONObject().put("text", draft.text).put("references", referenceDraftJson(draft.references)))
                                        }
                                        steerMeta?.expectedTurn?.takeIf(String::isNotBlank)?.let { entry.put("expected_turn_id", it) }
                                        put(entry)
                                    }
                                })
                            val bounded = HistoryCache()
                            for ((id, page) in cachedPages) {
                                currentCoroutineContext().ensureActive()
                                bounded.remember(id, page)
                            }
                            snapshot.put("history_cache", bounded.toJson())
                            currentCoroutineContext().ensureActive()
                            saved.save(snapshot, revision)
                        } catch (cancelled: CancellationException) {
                            throw cancelled
                        } catch (_: Exception) {
                            withContext(Dispatchers.Main) { error = "Could not save connection securely. Keep the app open or import again next time." }
                        } finally {
                            privateKey.fill(0)
                        }
                    }
                } finally {
                    if (saveJobSeq == mySeq) saveWriting = false
                }
                val fg = getApplication<ModexApplication>().appInForeground
                nextDelay = nextPersistDelayMs(saveUrgent, fg)
                saveJobUrgent = saveUrgent
            } while (saveDirty)
        } finally {
            if (saveJobSeq == mySeq) {
                saveWriting = false
                saveJobUrgent = false
            }
        }
    }
}

internal fun ModexViewModel.cacheVisibleHistoryImpl() {
    if (selected.isNotBlank()) {
        val page = visibleHistory ?: CachedHistory(emptyList(), "", "")
        historyCache.remember(selected, page.copy(entries = messages, revision = ""))
    }
}

internal suspend fun ModexViewModel.attachmentFileImpl(file: Attachment): File = withContext(Dispatchers.IO) {
    val cache = File(getApplication<Application>().cacheDir, "attachment-preview")
    val cachedHost = config ?: savedConnection
    if (cachedHost != null) {
        findUploadedAttachmentCache(cache, cachedHost.toString(), file)?.let { return@withContext it }
    }
    if (connecting) withTimeout(20000) {
        snapshotFlow { connected || !connecting }.first { it }
    }
    check(connected) { "Reconnect to open this attachment." }
    val host = config ?: error("Reconnect to open this attachment.")
    findUploadedAttachmentCache(cache, host.toString(), file)?.let { return@withContext it }
    transport?.downloadAttachment(file, cache, host.toString(), currentCoroutineContext().let { job -> { job.ensureActive() } }) ?: error("Reconnect to open this attachment.")
}

internal fun ModexViewModel.cancelAutoReconnectImpl(
    stopServiceIfIdle: Boolean = true,
    resetAttempts: Boolean = true,
) {
    autoReconnectJob?.cancel()
    autoReconnectJob = null
    if (resetAttempts) autoReconnectAttempts = 0
    reconnecting = false
    if (stopServiceIfIdle) getApplication<ModexApplication>().stopConnectionServiceIfIdle()
}

internal fun ModexViewModel.probeActiveTransportImpl(timeoutMs: Long, refreshAfter: Boolean) {
    val active = transport ?: return
    if (refreshAfter) probeNeedsRefresh.set(true)
    if (!probedTransport.compareAndSet(null, active)) return
    viewModelScope.launch(Dispatchers.IO) {
        var alive = false
        try {
            alive = active.probeAlive(timeoutMs)
            if (alive && probeNeedsRefresh.getAndSet(false)) {
                withContext(Dispatchers.Main) {
                    if (transport === active && connected) {
                        (runningThreads + selected).filter { it.isNotBlank() }.take(32).forEach(::observe)
                        if (selected.isNotBlank() && ownedThread == selected && sessionCapabilities.sessionStatus) {
                            refreshSessionStatus(force = false, silent = true)
                        }
                    }
                }
            }
        } finally {
            if (!alive) probeNeedsRefresh.set(false)
            probedTransport.compareAndSet(active, null)
        }
    }
}

internal fun ModexViewModel.detachConnectingTransportImpl() {
    val staleJob = connectJob
    connectJob = null
    val stale = transport
    transport = null
    rpcQueue?.close()
    rpcQueue = null
    connecting = false
    staleJob?.cancel()
    stale?.close()
}

internal fun ModexViewModel.retryConnectNowImpl(value: Connection? = savedConnection) {
    if (connected) return
    val target = value ?: savedConnection ?: return
    val recovering = reconnecting || hadUnexpectedDrop || sleptForBackgroundIdle
    cancelBackgroundIdleSleepImpl()
    cancelAutoReconnectImpl(stopServiceIfIdle = false)
    if (connecting || transport != null || connectJob != null) {
        detachConnectingTransportImpl()
    }
    RelayClient.clearCache()
    hadUnexpectedDrop = false
    sleptForBackgroundIdle = false
    error = ""
    if (recovering) reconnecting = true
    if (value != null && savedConnection != null && value != savedConnection &&
        value.pin == savedConnection?.pin && value.user == savedConnection?.user && value.state == savedConnection?.state
    ) {
        config = value
        savedConnection = value
        schedulePersistImpl(urgent = true)
    }
    connectInternalImpl(target, fromAutoReconnect = recovering)
}

internal fun ModexViewModel.onNetworkChangedImpl() {
    if (!getApplication<ModexApplication>().appInForeground) return
    if (connected) {
        probeActiveTransportImpl(timeoutMs = 5_000L, refreshAfter = false)
        return
    }
    if (connecting) {
        val nowNs = System.nanoTime()
        val elapsedMs = lastNetworkRestartAtNs?.let { (nowNs - it) / 1_000_000L } ?: Long.MAX_VALUE
        if (shouldRestartConnectingOnNetworkChange(
                appInForeground = true,
                connected = false,
                connecting = true,
                reconnectAllowed = reconnectAllowed,
                manualDisconnect = manualDisconnect,
                elapsedSinceLastRestartMs = elapsedMs,
            )
        ) {
            savedConnection?.let { saved ->
                lastNetworkRestartAtNs = nowNs
                val recovering = reconnecting || hadUnexpectedDrop || sleptForBackgroundIdle
                cancelAutoReconnectImpl(stopServiceIfIdle = false, resetAttempts = false)
                detachConnectingTransportImpl()
                if (recovering) reconnecting = true
                connectInternalImpl(saved, fromAutoReconnect = recovering)
            }
        }
        return
    }
    if (shouldRecoverOnForeground) {
        savedConnection?.let { saved ->
            cancelAutoReconnectImpl(stopServiceIfIdle = false)
            reconnecting = true
            connectInternalImpl(saved, fromAutoReconnect = true)
        }
    }
}

internal fun ModexViewModel.cancelBackgroundIdleSleepImpl() {
    backgroundSleepJob?.cancel()
    backgroundSleepJob = null
}

internal fun ModexViewModel.onAppForegroundedImpl() {
    cancelBackgroundIdleSleepImpl()
    transport?.notifyForegroundChanged()
}

internal fun ModexViewModel.onAppBackgroundedImpl() {
    flushDraftsAsync()
    if (saveJob?.isActive == true || saveDirty) {
        schedulePersistImpl(urgent = true)
    }
    transport?.notifyForegroundChanged()
    scheduleBackgroundIdleSleepImpl()
}

internal fun ModexViewModel.scheduleBackgroundIdleSleepImpl() {
    cancelBackgroundIdleSleepImpl()
    val app = getApplication<ModexApplication>()
    if (app.appInForeground || !app.appPrefs.backgroundIdleSleep || !connected) return
    backgroundSleepJob = viewModelScope.launch {
        while (isActive) {
            delay(BACKGROUND_IDLE_SLEEP_DELAY_MS)
            if (app.appInForeground || !app.appPrefs.backgroundIdleSleep || !connected) return@launch
            if (canSleepBackgroundSession(
                    appInForeground = app.appInForeground,
                    idleSleepEnabled = app.appPrefs.backgroundIdleSleep,
                    connected = connected,
                    hasRunningTurns = runningThreads.isNotEmpty() || busy,
                    hasActiveOrchestratorRuns = orchestratorState.orchestratorRuns.any { !it.isTerminal },
                    hasPendingDecisions = decisions.isNotEmpty(),
                    hasInFlightRequests = pending.isNotEmpty(),
                    hasActiveAttachments = attachments.working,
                    hasActiveHostOps = hostOps.isBusyForBackground(),
                )
            ) {
                sleepForBackgroundIdleImpl()
                return@launch
            }
        }
    }
}

internal fun ModexViewModel.sleepForBackgroundIdleImpl() {
    cancelBackgroundIdleSleepImpl()
    cancelAutoReconnectImpl()
    cancelExternalThreadsRefreshImpl()
    val resumeThread = selected.ifBlank { reconnectThread }
    sleptForBackgroundIdle = true
    hadUnexpectedDrop = false
    manualDisconnect = false
    reconnectAllowed = true
    error = ""
    attachSynced = false
    rpcQueue?.close()
    rpcQueue = null
    attachments.cancelActiveOperations()
    val current = transport
    transport = null
    connected = false
    usingRelay = false
    connecting = false
    reconnecting = false
    threadListLoading = false
    projectCreating = false
    agentsLoading = false
    agentsDiscovered = false
    agentsDiscoverAttempted = false
    projectCreateRequests.clear()
    snippetRequests.clear()
    snippetSyncSeq++
    hostSnippetsError = ""
    hostOps.resetHostReloadState()
    hostOps.resetHostStorageState()
    hostOps.resetHostUpdateState()
    hostOps.resetHostDoctorState()
    hostOps.resetHostExtensionsState()
    computerState.resetOnDisconnect()
    invalidateSessionRequestsImpl()
    failPendingNotificationCallbacksImpl("Background idle sleep")
    leaveSessionImpl()
    if (resumeThread.isNotBlank()) reconnectThread = resumeThread
    current?.close()
    schedulePersistImpl(urgent = true)
    getApplication<ModexApplication>().stopConnectionServiceIfIdle()
}

internal fun ModexViewModel.foregroundImpl() {
    cancelBackgroundIdleSleepImpl()
    transport?.notifyForegroundChanged()
    if (connected) {
        // Actively probe half-open sockets before firing observe() so blackholed tunnels recover fast.
        probeActiveTransportImpl(timeoutMs = 5_000L, refreshAfter = true)
        return
    }
    if (reconnectAllowed && !connected && !connecting) {
        savedConnection?.let { saved ->
            val recoveringDrop = reconnecting || hadUnexpectedDrop || sleptForBackgroundIdle
            sleptForBackgroundIdle = false
            cancelAutoReconnectImpl()
            if (recoveringDrop) reconnecting = true
            connectInternalImpl(saved, fromAutoReconnect = recoveringDrop)
        }
    }
}

internal fun ModexViewModel.forgetImpl() {
    hadUnexpectedDrop = false
    sleptForBackgroundIdle = false
    cancelBackgroundIdleSleepImpl()
    cancelAutoReconnectImpl()
    clientId = generateClientId()
    promptDrafts.clear()
    if (followUpQueues.isNotEmpty()) clearFollowUpsFor(followUpQueues.keys.toSet())
    runCatching {
        getApplication<Application>()
            .getSharedPreferences(followUpQueuesPrefsName(storageName), Context.MODE_PRIVATE)
            .edit { clear() }
    }
    pendingAutoSend = null
    attachments.clear(); sentAttachmentPaths.clear(); steeringDrafts.clear(); turnStartDrafts.clear(); modelChoices = emptyMap(); hostChoice = ModelChoice()
    disconnectImpl(); transport = null; connected = false; connecting = false; projectCreating = false; reconnectAllowed = false; saveDirty = false; saveUrgent = false; saveJobUrgent = false; saveWriting = false; saveJobSeq++; saveJob?.cancel()
    historyCache.clear(); lastThread = ""; ownedThread = ""; loadedTurnActivities = emptyMap(); loadingTurnActivityKeys = emptySet(); turnActivityErrors = emptyMap(); turnActivityRequests.clear(); sessionPromptIndex = emptyList()
    saved.clear(); key?.fill(0); key = null; keyLoaded = false; savedConnection = null
    attachSynced = false
    projectsListGeneration++; projectListRequests.clear()
    threadWorkspaces = emptyMap(); selectedWorkspace = ""; titles = emptyMap(); antigravityTitleEventRequests.clear(); projects = emptyList(); projectMembership = emptyMap(); projectStatus = ""; defaultProjectsDir = ""; lastProjectParent = ""; expandedProjects = emptyList(); projectsCollapsed = false; pinnedThreads = emptyList(); unreadThreads = emptySet(); recentVisitedThreads = emptyList(); projectCreateError = ""; createdProjectEvent = null; projectCreateRequests.clear()
    sharedThreadPages.reset(); lastThreadsRefreshedAtMs = 0L; threadAgents = emptyMap()
    resetCatalogueCacheImpl(clearVisible = true)
    chatAgents = listOf(ChatAgent(CODEX_AGENT, "Codex", true))
    journal = JournalState(); config = null; savedConnection = null; pending.clear(); handledPlans = emptySet(); planSending = false; sessions.reset(); decisions = emptyList(); answeringDecisionIds = emptySet(); threads = emptyList()
    snippetRequests.clear(); snippetSyncSeq++; hostSnippetsSupported = true; hostSnippetsError = ""
}

internal fun ModexViewModel.importKeyImpl(bytes: ByteArray) {
    require(!connected && !connecting && bytes.size in 1..(256 * 1024))
    key?.fill(0); key = bytes; keyLoaded = true
}

internal fun ModexViewModel.failPendingNotificationCallbacksImpl(reason: String = "Connection closed") {
    notificationRouter.failAll(reason)
}

internal fun ModexViewModel.clearJournalStateImpl(replacement: JournalState = JournalState()) {
    failPendingNotificationCallbacksImpl("Connection reset")
    cancelExternalThreadsRefreshImpl()
    leaveSessionImpl()
    loadedTurnActivities = emptyMap()
    loadingTurnActivityKeys = emptySet()
    turnActivityErrors = emptyMap()
    turnActivityRequests.clear()
    sessionPromptIndex = emptyList()
    reconnectThread = ""
    pendingSelectedThread = ""
    offlineViewingThread = ""
    hadUnexpectedDrop = false
    sleptForBackgroundIdle = false
    journal = replacement
    pending.clear()
    pendingAutoSend = null
    projectsListGeneration++
    projectListRequests.clear()
    snippetRequests.clear()
    snippetSyncSeq++
    hostSnippetsSupported = true
    hostSnippetsError = ""
    antigravityTitleEventRequests.clear()
    queuedAnswerRequests.clear()
    sentAttachmentPaths.clear(); steeringDrafts.clear(); turnStartDrafts.clear()
    threadListLoading = false
    threadListStatus = ""
    lastThreadsRefreshedAtMs = 0L
    pendingProjects = null
    sharedThreadPages.reset()
    resetCatalogueCacheImpl(clearVisible = true)
    chatAgents = listOf(ChatAgent(CODEX_AGENT, "Codex", true))
    agentsLoading = false
    agentsDiscovered = false
    agentsDiscoverAttempted = false
    titles = emptyMap()
    threads = emptyList()
    sessions.reset()
    selectedWorkspace = ""
    threadWorkspaces = emptyMap()
    decisions = emptyList()
    answeringDecisionIds = emptySet()
    error = ""
}

internal fun ModexViewModel.configureImpl(value: Connection): Boolean {
    if (!value.isValid()) { error = INVALID_CONNECTION; return false }
    if (!keyLoaded) { error = "Import an unencrypted SSH private key first."; return false }
    val previous = config
    if (previous != value) {
        cancelAutoReconnectImpl()
        if (connected || connecting) disconnectImpl()
    }
    if (previous != null && (previous.pin != value.pin || previous.user != value.user || previous.state != value.state)) {
        clearJournalStateImpl(); handledPlans = emptySet(); planSending = false; historyCache.clear(); lastThread = ""; modelChoices = emptyMap(); hostChoice = ModelChoice()
        promptDrafts.clear()
        attachments.clear(); projects = emptyList(); projectMembership = emptyMap(); threadAgents = emptyMap(); defaultProjectsDir = ""; lastProjectParent = ""; expandedProjects = emptyList(); projectsCollapsed = false; pinnedThreads = emptyList(); unreadThreads = emptySet(); recentVisitedThreads = emptyList(); projectCreateError = ""; createdProjectEvent = null; projectCreateRequests.clear()
        orchestratorState.resetState()
        snippetRequests.clear()
        snippetSyncSeq++
        hostSnippetsSupported = true
        hostSnippetsError = ""
        hostOps.resetHostReloadState()
        hostOps.resetHostStorageState()
        hostOps.resetHostUpdateState()
        hostOps.resetHostDoctorState()
        hostOps.resetHostExtensionsState()
    computerState.resetOnDisconnect()
    }
    config = value; savedConnection = value; error = ""; schedulePersistImpl(urgent = true)
    getApplication<ModexApplication>().apply {
        connections.updateHostMeta(storageName, connection = value)
        pushManager.sync()
    }
    return true
}

internal fun ModexViewModel.connectImpl(value: Connection) {
    cancelAutoReconnectImpl()
    connectInternalImpl(value, fromAutoReconnect = false)
}

internal fun ModexViewModel.connectInternalImpl(value: Connection, fromAutoReconnect: Boolean) {
    if (connected || connecting) return
    cancelBackgroundIdleSleepImpl()
    sleptForBackgroundIdle = false
    connectFailure = ""
    if (key == null) {
        reconnecting = false
        error = "Import an unencrypted SSH private key first."
        connectFailure = error
        return
    }
    if (!configureImpl(value)) { reconnecting = false; connectFailure = error; return }
    invalidateSessionRequestsImpl()
    leaveSessionImpl()
    config = value; savedConnection = value; reconnectAllowed = true; manualDisconnect = false; error = ""; connecting = true
    connectAttemptSeq++
    if (fromAutoReconnect) reconnecting = true
    backendCapabilities = BackendCapabilities.LegacyCodex
    try {
        getApplication<Application>().startForegroundService(Intent(getApplication(), ConnectionService::class.java))
    } catch (_: Exception) {
        error = "Android could not start the connection service. Open Modex and connect again."
        connectFailure = error; connecting = false; reconnecting = false
        return
    }
    schedulePersistImpl(urgent = true)
    val current = SshTransport(); transport = current
    rpcQueue?.close()
    rpcQueue = TransportRpcQueue(current::send, viewModelScope) { failed ->
        viewModelScope.launch(Dispatchers.Main) {
            if (transport === current) dispatchRpcSendFailure(failed)
        }
    }
    val copy = key!!.copyOf()
    val originalJournal = journal
    val attachClientId = clientId
    connectJob?.cancel()
    connectJob = viewModelScope.launch(Dispatchers.IO) {
        var everConnected = false
        var retryableFailure = false
        var pendingError = ""
        val signalChannel = Channel<StreamSignal>(capacity = 256)
        val consumerError = AtomicReference<Exception?>(null)
        val consumerJob = viewModelScope.launch(Dispatchers.Main.immediate) {
            try {
                for (signal in signalChannel) {
                    if (transport !== current) break
                    when (signal) {
                        is StreamSignal.Hello -> {
                            val capabilities = signal.capabilities
                            val recovering = signal.recovering
                            everConnected = true
                            hadUnexpectedDrop = false
                            autoReconnectJob?.cancel()
                            autoReconnectJob = null
                            autoReconnectAttempts = 0
                            reconnecting = false
                            attachSynced = false
                            backendCapabilities = capabilities
                            if (capabilities.runtimes.isNotEmpty()) sharedThreadPages.setAgents(capabilities.runtimes)
                            if (!capabilities.sessionLifecycle) archived = false
                            val reconnectPlan = planHubReconnect(
                                recovering = recovering,
                                hubMode = signal.journal.hubMode,
                                resynced = signal.journal.lastHelloResynced,
                                pendingMethods = pending.values.map { it.first },
                                reconnectThread = reconnectThread,
                            )
                            if (recovering) {
                                invalidateSessionRequestsImpl()
                                clearJournalStateImpl(signal.journal)
                                if (hadActiveTurnBeforeDrop) {
                                    hostRestartNotice = trNow(
                                        "Host restarted while a turn was running. Review the last message before retrying.",
                                        "Máy chủ vừa khởi động lại khi phiên đang chạy dở. Hãy kiểm tra tin nhắn cuối trước khi gửi tiếp.",
                                    )
                                    hadActiveTurnBeforeDrop = false
                                }
                                if (reconnectPlan.uncertainWrite) error = "Session reconnected. Review the conversation before repeating any action whose result was unclear."
                                schedulePersistImpl(urgent = true)
                                orchestratorState.resetState(preserveActiveRun = capabilities.orchestratorRuns)
                                if (reconnectPlan.uncertainOrchestrator) {
                                    orchestratorState.orchestratorRunError = "Session reconnected. Refresh the Orchestrator run before repeating an action whose result was unclear."
                                }
                            } else {
                                hadActiveTurnBeforeDrop = false
                                journal = signal.journal
                                orchestratorState.resetState(preserveActiveRun = false)
                                if (reconnectPlan.clearDecisions) {
                                    decisions = emptyList()
                                    answeringDecisionIds = emptySet()
                                }
                                if (reconnectPlan.clearPending) {
                                    pending.clear()
                                    pendingAutoSend = null
                                    queuedAnswerRequests.clear()
                                    answeringDecisionIds = emptySet()
                                    sentAttachmentPaths.clear()
                                    steeringDrafts.clear()
                                    turnStartDrafts.clear()
                                    planSending = false
                                    modeChanging = false
                                    goalUncertain = false
                                    if (reconnectPlan.uncertainWrite) error = "Session reconnected. Review the conversation before repeating any action whose result was unclear."
                                    if (reconnectPlan.uncertainOrchestrator) {
                                        orchestratorState.orchestratorRunError = "Session reconnected. Refresh the Orchestrator run before repeating an action whose result was unclear."
                                    }
                                    schedulePersistImpl(urgent = true)
                                }
                            }
                            val hostWasReloading = hostOps.hostReloadState.status?.committing == true ||
                                hostOps.hostReloadState.status?.draining == true ||
                                hostOps.hostOpsRefreshing
                            if (hostWasReloading) {
                                hostOps.beginTransientReconnect()
                            } else {
                                hostOps.resetHostReloadState()
                                hostOps.resetHostStorageState()
                                hostOps.resetHostUpdateState()
                                hostOps.resetHostDoctorState()
                                hostOps.resetHostExtensionsState()
    computerState.resetOnDisconnect()
                            }
                            if (isHostDrainingError(error)) error = ""
                            val resumeThread = reconnectPlan.resumeThread
                            if (resumeThread.isEmpty()) reconnectThread = ""
                            connecting = false; connected = true; usingRelay = current.usingRelay; threadListLoading = false
                            if (hostWasReloading) {
                                hostOps.endTransientReconnect()
                            }
                            invalidateCatalogueRequestsImpl()
                            val defaultAgent = defaultChatAgent(capabilities)
                            if (chatAgents.isEmpty()) {
                                chatAgents = listOf(ChatAgent(defaultAgent, capabilities.label, true))
                            }
                            agentsLoading = false
                            agentsDiscovered = false
                            agentsDiscoverAttempted = false
                            snippetRequests.clear()
                            snippetSyncSeq++
                            hostSnippetsSupported = true
                            hostSnippetsError = ""
                            // Prioritize project and session lists ahead of slower readiness probes.
                            refreshThreads()
                            if (capabilities.orchestratorRuns) orchestratorState.refreshRuns()
                            if (capabilities.computerUse) computerState.refreshStatus()
                            request("status", JSONObject())
                            val preferredSeed = runCatching { getApplication<ModexApplication>().appPrefs.defaultAgent }.getOrDefault("")
                                .takeIf { id -> id.isNotBlank() && chatAgents.any { it.id == id && it.ready } }
                                ?: defaultAgent
                            scopeNewChat(preferredSeed, "")
                            runningThreads.filterNot { orchestratorState.isStepThread(it) }.take(32).forEach(::observe)
                            if (resumeThread.isNotBlank()) {
                                select(resumeThread)
                                reconnectThread = resumeThread
                            }
                        }
                        is StreamSignal.Frame -> {
                            signal.journal.frame(signal.frame) { applyIncomingFrame(it) }
                            if (!signal.frame.optBoolean("ephemeral")) {
                                schedulePersistImpl(urgent = !isStreamingDeltaFrame(signal.frame))
                            }
                        }
                    }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (err: Exception) {
                consumerError.compareAndSet(null, err)
                signalChannel.close(err)
                current.close()
            } finally {
                signalChannel.close()
            }
        }
        fun enqueueSignal(signal: StreamSignal) {
            while (true) {
                if (!isActive || current.isClosed) {
                    throw (consumerError.get() ?: IOException("Stream closed"))
                }
                val sent = signalChannel.trySend(signal)
                if (sent.isSuccess) return
                if (sent.isClosed) {
                    throw (consumerError.get() ?: IOException("Stream consumer stopped"))
                }
                if (Thread.currentThread().isInterrupted) throw InterruptedException("Stream interrupted")
                Thread.sleep(5)
            }
        }
        try {
            fun attach(targetJournal: JournalState, recovering: Boolean) = current.open(
                value,
                copy,
                targetJournal,
                onHello = { capabilities ->
                    enqueueSignal(StreamSignal.Hello(capabilities, targetJournal, recovering))
                },
                onFrame = { frame ->
                    enqueueSignal(StreamSignal.Frame(frame, targetJournal))
                },
                clientId = attachClientId,
                isForeground = { getApplication<ModexApplication>().appInForeground },
            )
            try {
                try {
                    attach(JournalState(originalJournal.instance, originalJournal.cursor), recovering = false)
                } catch (rejected: ConnectionFailure) {
                    if (!rejected.recoverJournal || originalJournal.instance == null) throw rejected
                    withContext(Dispatchers.Main) { check(transport === current && connecting) }
                    attach(JournalState(), recovering = true)
                }
            } finally {
                signalChannel.close()
                consumerJob.join()
            }
            consumerError.get()?.let { throw it }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            val effective = consumerError.get() ?: failure
            val classified = effective as? ConnectionFailure
            retryableFailure = classified?.retryable == true
            pendingError = classified?.message ?: "Connection stopped while applying session data. Reconnect to observe; do not resend uncertain prompts."
        } finally {
            copy.fill(0)
            withContext(Dispatchers.Main) { if (transport === current) {
                val wasConnecting = connecting
                val wasConnectedOrRetrying = everConnected || fromAutoReconnect
                val droppedThread = if ((connected || wasConnectedOrRetrying) && reconnectAllowed) selected.ifBlank { reconnectThread } else ""
                val app = getApplication<ModexApplication>()
                val hasInternet = app.networkStatus.hasValidatedInternet
                val wasTurnRunning = busy || (droppedThread.isNotBlank() && droppedThread in runningThreads)
                if (wasTurnRunning && reconnectAllowed && !manualDisconnect) {
                    hadActiveTurnBeforeDrop = true
                }
                val willRetry = pendingError.isNotBlank() && shouldAutoReconnect(
                    appInForeground = app.appInForeground,
                    reconnectAllowed = reconnectAllowed,
                    manualDisconnect = manualDisconnect,
                    wasConnectedOrRetrying = wasConnectedOrRetrying,
                    retryable = retryableFailure,
                    attempt = autoReconnectAttempts,
                    hasValidatedInternet = hasInternet,
                )
                val pausedForOffline = !willRetry && pendingError.isNotBlank() &&
                    reconnectAllowed && !manualDisconnect && !hasInternet
                val wasProjectCreating = projectCreating
                rpcQueue?.close()
                rpcQueue = null
                attachments.cancelActiveOperations()
                connected = false; usingRelay = false; connecting = false; transport = null; threadListLoading = false; projectCreating = false; agentsLoading = false; agentsDiscovered = false; agentsDiscoverAttempted = false; attachSynced = false
                projectCreateRequests.clear()
                if (wasProjectCreating) {
                    projectCreateError = "Connection dropped before creation was confirmed. Reconnect and tap Create project again to safely retry."
                }
                invalidateSessionRequestsImpl(); failPendingNotificationCallbacksImpl("Connection dropped"); leaveSessionImpl()
                if (droppedThread.isNotBlank() && reconnectAllowed && !manualDisconnect && historyCache.get(droppedThread)?.entries?.isNotEmpty() == true) {
                    offlineViewingThread = droppedThread
                }
                if (willRetry || pausedForOffline || hostOps.hostReloadState.status?.draining == true || hostOps.hostReloadState.status?.committing == true) {
                    hostOps.beginTransientReconnect()
                } else {
                    hostOps.resetHostReloadState()
                    hostOps.resetHostStorageState()
                    hostOps.resetHostUpdateState()
                    hostOps.resetHostDoctorState()
                    hostOps.resetHostExtensionsState()
    computerState.resetOnDisconnect()
                }
                if (droppedThread.isNotBlank()) reconnectThread = droppedThread
                hadUnexpectedDrop = pausedForOffline || nextUnexpectedDropState(
                    wasConnectedOrRetrying = wasConnectedOrRetrying,
                    reconnectAllowed = reconnectAllowed,
                    manualDisconnect = manualDisconnect,
                    retryable = retryableFailure,
                    pendingError = pendingError,
                )
                if (willRetry) {
                    val delayMs = nextAutoReconnectDelayMs(autoReconnectAttempts)!!
                    autoReconnectAttempts++
                    reconnecting = true
                    error = ""
                    autoReconnectJob?.cancel()
                    autoReconnectJob = viewModelScope.launch {
                        delay(delayMs)
                        if (!connected && !connecting && reconnectAllowed && !manualDisconnect && app.appInForeground) {
                            savedConnection?.let { connectInternalImpl(it, fromAutoReconnect = true) }
                        } else if (!connected && !connecting) {
                            reconnecting = false
                            app.stopConnectionServiceIfIdle()
                        }
                    }
                } else if (pausedForOffline) {
                    reconnecting = false
                    autoReconnectAttempts = 0
                    error = ""
                } else {
                    reconnecting = false
                    autoReconnectAttempts = 0
                    if (pendingError.isNotBlank() && reconnectAllowed) {
                        error = pendingError
                        if (wasConnecting && !fromAutoReconnect) connectFailure = pendingError
                    }
                }
                schedulePersistImpl(urgent = true)
                app.stopConnectionServiceIfIdle()
            } }
        }
    }
}

internal fun ModexViewModel.prepareKeyImportImpl() {
    cancelAutoReconnectImpl()
    if (connected || connecting) disconnectImpl()
    else reconnectAllowed = false
}

internal fun ModexViewModel.disconnectImpl() {
    hadUnexpectedDrop = false
    sleptForBackgroundIdle = false
    hadActiveTurnBeforeDrop = false
    hostRestartNotice = ""
    cancelBackgroundIdleSleepImpl()
    cancelAutoReconnectImpl()
    reconnectAllowed = false
    attachSynced = false
    manualDisconnect = true
    pendingAutoSend = null
    reconnectThread = ""
    connectFailure = ""
    knownSubagentIds.clear()
    antigravityTitleEventRequests.clear()
    orchestratorState.clearKnownStepIds()
    rpcQueue?.close()
    rpcQueue = null
    attachments.cancelActiveOperations()
    val staleConnectJob = connectJob
    connectJob = null
    staleConnectJob?.cancel()
    val current = transport; transport = null; connected = false; usingRelay = false; connecting = false; projectCreating = false; agentsLoading = false; agentsDiscovered = false; agentsDiscoverAttempted = false
    orchestratorState.resetState()
    snippetRequests.clear()
    snippetSyncSeq++
    hostSnippetsSupported = true
    hostSnippetsError = ""
    hostOps.resetHostReloadState()
    hostOps.resetHostStorageState()
    hostOps.resetHostUpdateState()
    hostOps.resetHostDoctorState()
    hostOps.resetHostExtensionsState()
    computerState.resetOnDisconnect()
    invalidateSessionRequestsImpl(); failPendingNotificationCallbacksImpl("Disconnected"); leaveSessionImpl(); current?.close(); schedulePersistImpl(urgent = true)
    getApplication<ModexApplication>().stopConnectionServiceIfIdle()
}

internal fun ModexViewModel.dispatchRpcSendFailure(item: OutboundRpc) {
    val errFrame = JSONObject()
        .put("id", item.id)
        .put("error", JSONObject().put("message", "Request could not be sent."))
    applyResponseFrame(
        errFrame,
        IncomingFrame.Response(
            id = item.id,
            result = null,
            hasError = true,
            errorMessage = "Request could not be sent.",
        ),
        sendFailure = true,
    )
}

internal fun ModexViewModel.sendRpcRequest(method: String, params: JSONObject, tag: String = "", capabilities: BackendCapabilities? = null): Long? {
    if (!connected || (!backendCapabilities.supports(method) && !sessionCapabilities.supports(method) && capabilities?.supports(method) != true)) return null
    val id = sequence++; pending[id] = method to tag
    schedulePersistImpl(urgent = true)
    val command = JSONObject().put("id", id).put("method", method).put("params", params)
    val destination = transport ?: return id
    val queue = rpcQueue ?: TransportRpcQueue(destination::send, viewModelScope) { failed ->
        viewModelScope.launch(Dispatchers.Main) {
            if (transport === destination) dispatchRpcSendFailure(failed)
        }
    }.also { rpcQueue = it }
    if (!queue.enqueue(id, method, tag, command)) {
        if (rpcQueue === queue) rpcQueue = null
        viewModelScope.launch(Dispatchers.Main) {
            if (transport === destination) {
                dispatchRpcSendFailure(OutboundRpc(id, method, tag, command))
            }
        }
    }
    return id
}
