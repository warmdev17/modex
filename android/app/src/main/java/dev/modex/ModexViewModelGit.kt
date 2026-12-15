package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.json.JSONArray
import org.json.JSONObject

internal val GIT_MUTATING_METHODS = setOf(
    "git/stage",
    "git/discard",
    "git/checkout",
    "git/stash",
    "git/commit",
    "git/push",
)

internal val GIT_RPC_METHODS = setOf(
    "git/status",
    "git/diff",
    "git/branches",
    "git/stashes",
) + GIT_MUTATING_METHODS

internal data class GitRequest(
    val thread: String,
    val generation: Long,
    val revision: Long,
    val method: String,
    val path: String = "",
    val staged: Boolean = false,
    val paths: List<String> = emptyList(),
    val all: Boolean = false,
    val action: String = "",
    val silent: Boolean = false,
)

internal class GitStateHolder(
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
) {
    private val requests = mutableMapOf<Long, GitRequest>()
    private var statusRevision = 0L
    private var diffRevision = 0L
    private var branchesRevision = 0L
    private var stashesRevision = 0L

    var status by mutableStateOf<WorkspaceGitStatus?>(null)
        private set
    var statusLoading by mutableStateOf(false)
        private set
    var statusError by mutableStateOf("")
        private set
    var activeDiff by mutableStateOf<WorkspaceGitDiff?>(null)
        private set
    var diffLoading by mutableStateOf(false)
        private set
    var diffError by mutableStateOf("")
        private set
    var diffTargetPath by mutableStateOf("")
        private set
    var diffTargetStaged by mutableStateOf(false)
        private set
    var branchesResult by mutableStateOf<WorkspaceGitBranchesResult?>(null)
        private set
    var branchesLoading by mutableStateOf(false)
        private set
    var branchesError by mutableStateOf("")
        private set
    var stashesResult by mutableStateOf<WorkspaceGitStashesResult?>(null)
        private set
    var stashesLoading by mutableStateOf(false)
        private set
    var stashesError by mutableStateOf("")
        private set
    var mutating by mutableStateOf(false)
        private set
    var mutatingAction by mutableStateOf("")
        private set
    var actionError by mutableStateOf("")
        private set
    var actionSuccess by mutableStateOf("")
        private set
    var commitSuccessNonce by mutableIntStateOf(0)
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
        if (scopeThread.startsWith("orch:")) backendCapabilities().workspaceGit else sessionCapabilities().workspaceGit

    private fun busyForScope(scopeThread: String): Boolean {
        if (scopeThread.startsWith("orch:")) {
            val runId = scopeThread.removePrefix("orch:").trim()
            val run = orchestratorRuns().firstOrNull { it.id == runId }
            return run == null || run.isActive || isOrchestratorActionBusy()
        }
        return isSwitching() || isSessionBusy() || hasPendingSessionDecision()
    }

    private fun canMutate(scopeThread: String): Boolean = canMutateGit(
        connected = isConnected(),
        supported = supportedForScope(scopeThread),
        switching = !scopeThread.startsWith("orch:") && isSwitching(),
        sessionBusy = busyForScope(scopeThread),
        hasPendingDecision = if (scopeThread.startsWith("orch:")) false else hasPendingSessionDecision(),
        mutating = mutating,
        status = status,
    )

    private fun syncFlags(scopeThread: String = currentScopeThread(), scopeGen: Long = currentGeneration()) {
        statusLoading = requests.values.any {
            it.method == "git/status" && it.thread == scopeThread && it.generation == scopeGen &&
                it.revision == statusRevision && (!it.silent || status == null)
        }
        diffLoading = requests.values.any {
            it.method == "git/diff" && it.thread == scopeThread && it.generation == scopeGen && it.revision == diffRevision
        }
        branchesLoading = requests.values.any {
            it.method == "git/branches" && it.thread == scopeThread && it.generation == scopeGen &&
                it.revision == branchesRevision && (!it.silent || branchesResult == null)
        }
        stashesLoading = requests.values.any {
            it.method == "git/stashes" && it.thread == scopeThread && it.generation == scopeGen &&
                it.revision == stashesRevision && (!it.silent || stashesResult == null)
        }
        val activeMutation = requests.values.lastOrNull {
            it.method in GIT_MUTATING_METHODS && it.thread == scopeThread && it.generation == scopeGen
        }
        mutating = activeMutation != null
        mutatingAction = activeMutation?.action.orEmpty()
    }

    fun takeRequest(id: Long): GitRequest? = requests.remove(id)

    fun clearFeedback() {
        actionError = ""
        actionSuccess = ""
    }

    fun onWorkspaceMutatedExternally() {
        if (status != null) refreshStatus(silent = true)
        if (branchesResult != null) refreshBranches(silent = true)
        if (stashesResult != null) refreshStashes(silent = true)
    }

    fun clearActiveDiff() {
        diffRevision++
        activeDiff = null
        diffLoading = false
        diffError = ""
        diffTargetPath = ""
        diffTargetStaged = false
    }

    fun resetTransientState(clearScopeRunId: Boolean = false) {
        status = null
        statusLoading = false
        statusError = ""
        activeDiff = null
        diffLoading = false
        diffError = ""
        diffTargetPath = ""
        diffTargetStaged = false
        branchesResult = null
        branchesLoading = false
        branchesError = ""
        stashesResult = null
        stashesLoading = false
        stashesError = ""
        mutating = false
        mutatingAction = ""
        actionError = ""
        actionSuccess = ""
        commitSuccessNonce = 0
        if (clearScopeRunId) orchestratorRunId = ""
        statusRevision++
        diffRevision++
        branchesRevision++
        stashesRevision++
        requests.clear()
    }

    fun refreshStatus(silent: Boolean = false) {
        val scopeThread = currentScopeThread()
        val isOrch = scopeThread.startsWith("orch:")
        if (!supportedForScope(scopeThread) || !isConnected() || scopeThread.isBlank() || (!isOrch && isSwitching())) return
        val rev = ++statusRevision
        val gen = currentGeneration()
        if (!silent) statusError = ""
        if (!silent || status == null) statusLoading = true
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread), currentScopeWorkspace())
        onRequest("git/status", params, scopeThread)?.let { id ->
            requests[id] = GitRequest(scopeThread, gen, revision = rev, method = "git/status", silent = silent)
            syncFlags(scopeThread, gen)
        } ?: run { syncFlags(scopeThread, gen) }
    }

    fun loadFileDiff(path: String, staged: Boolean) {
        val cleanPath = path.trim()
        val scopeThread = currentScopeThread()
        val isOrch = scopeThread.startsWith("orch:")
        if (!supportedForScope(scopeThread) || !isConnected() || scopeThread.isBlank() || cleanPath.isBlank() || (!isOrch && isSwitching())) return
        val rev = ++diffRevision
        val gen = currentGeneration()
        diffTargetPath = cleanPath
        diffTargetStaged = staged
        activeDiff = null
        diffLoading = true
        diffError = ""
        val params = withWorkspace(
            JSONObject()
                .put("thread_id", scopeThread)
                .put("path", cleanPath)
                .put("staged", staged),
            currentScopeWorkspace(),
        )
        onRequest("git/diff", params, scopeThread)?.let { id ->
            requests[id] = GitRequest(scopeThread, gen, revision = rev, method = "git/diff", path = cleanPath, staged = staged)
            syncFlags(scopeThread, gen)
        } ?: run { syncFlags(scopeThread, gen) }
    }

    fun refreshBranches(silent: Boolean = false) {
        val scopeThread = currentScopeThread()
        val isOrch = scopeThread.startsWith("orch:")
        if (!supportedForScope(scopeThread) || !isConnected() || scopeThread.isBlank() || (!isOrch && isSwitching())) return
        val rev = ++branchesRevision
        val gen = currentGeneration()
        if (!silent) branchesError = ""
        if (!silent || branchesResult == null) branchesLoading = true
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread), currentScopeWorkspace())
        onRequest("git/branches", params, scopeThread)?.let { id ->
            requests[id] = GitRequest(scopeThread, gen, revision = rev, method = "git/branches", silent = silent)
            syncFlags(scopeThread, gen)
        } ?: run { syncFlags(scopeThread, gen) }
    }

    fun refreshStashes(silent: Boolean = false) {
        val scopeThread = currentScopeThread()
        val isOrch = scopeThread.startsWith("orch:")
        if (!supportedForScope(scopeThread) || !isConnected() || scopeThread.isBlank() || (!isOrch && isSwitching())) return
        val rev = ++stashesRevision
        val gen = currentGeneration()
        if (!silent) stashesError = ""
        if (!silent || stashesResult == null) stashesLoading = true
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread), currentScopeWorkspace())
        onRequest("git/stashes", params, scopeThread)?.let { id ->
            requests[id] = GitRequest(scopeThread, gen, revision = rev, method = "git/stashes", silent = silent)
            syncFlags(scopeThread, gen)
        } ?: run { syncFlags(scopeThread, gen) }
    }

    fun stageFiles(paths: List<String> = emptyList(), all: Boolean = false, unstage: Boolean = false) {
        val scopeThread = currentScopeThread()
        if (!canMutate(scopeThread)) return
        val cleanPaths = paths.map { it.trim() }.filter { it.isNotEmpty() }.distinct()
        if (!all && cleanPaths.isEmpty()) return
        val gen = currentGeneration()
        val rev = statusRevision
        val actionKey = if (unstage) "unstage" else "stage"
        actionError = ""
        actionSuccess = ""
        mutating = true
        mutatingAction = actionKey
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread), currentScopeWorkspace()).apply {
            if (cleanPaths.isNotEmpty()) put("paths", JSONArray(cleanPaths))
            if (all) put("all", true)
            if (unstage) put("unstage", true)
        }
        onRequest("git/stage", params, scopeThread)?.let { id ->
            requests[id] = GitRequest(
                thread = scopeThread,
                generation = gen,
                revision = rev,
                method = "git/stage",
                paths = cleanPaths,
                all = all,
                action = actionKey,
            )
            syncFlags(scopeThread, gen)
        } ?: run { syncFlags(scopeThread, gen) }
    }

    fun discardFile(path: String, untracked: Boolean) {
        val cleanPath = path.trim()
        val scopeThread = currentScopeThread()
        if (!canMutate(scopeThread) || cleanPath.isEmpty()) return
        val gen = currentGeneration()
        val rev = statusRevision
        actionError = ""
        actionSuccess = ""
        mutating = true
        mutatingAction = "discard"
        val params = withWorkspace(
            JSONObject()
                .put("thread_id", scopeThread)
                .put("path", cleanPath)
                .put("untracked", untracked)
                .put("confirm", true),
            currentScopeWorkspace(),
        )
        onRequest("git/discard", params, scopeThread)?.let { id ->
            requests[id] = GitRequest(
                thread = scopeThread,
                generation = gen,
                revision = rev,
                method = "git/discard",
                path = cleanPath,
                action = "discard",
            )
            syncFlags(scopeThread, gen)
        } ?: run { syncFlags(scopeThread, gen) }
    }

    fun checkoutBranch(branch: String, create: Boolean = false) {
        val cleanBranch = branch.trim()
        val scopeThread = currentScopeThread()
        if (!canMutate(scopeThread) || cleanBranch.isEmpty()) return
        if (create && !isValidLocalBranchName(cleanBranch)) {
            actionError = trNow(
                "Invalid branch name. Avoid spaces, '..', or special ref characters.",
                "Tên nhánh không hợp lệ. Tránh khoảng trắng, '..' và ký tự đặc biệt của Git ref.",
            )
            return
        }
        val gen = currentGeneration()
        val rev = statusRevision
        val actionKey = if (create) "create_branch" else "checkout"
        actionError = ""
        actionSuccess = ""
        mutating = true
        mutatingAction = actionKey
        val params = withWorkspace(
            JSONObject()
                .put("thread_id", scopeThread)
                .put("branch", cleanBranch)
                .apply { if (create) put("create", true) },
            currentScopeWorkspace(),
        )
        onRequest("git/checkout", params, scopeThread)?.let { id ->
            requests[id] = GitRequest(
                thread = scopeThread,
                generation = gen,
                revision = rev,
                method = "git/checkout",
                path = cleanBranch,
                action = actionKey,
            )
            syncFlags(scopeThread, gen)
        } ?: run { syncFlags(scopeThread, gen) }
    }

    fun stashAction(
        action: String,
        message: String = "",
        ref: String = "",
        includeUntracked: Boolean = false,
        confirm: Boolean = false,
    ) {
        val cleanAction = action.trim().lowercase()
        val cleanRef = ref.trim()
        val cleanMsg = message.trim()
        val scopeThread = currentScopeThread()
        if (!canMutate(scopeThread) || cleanAction !in setOf("save", "pop", "apply", "drop")) return
        if (cleanAction != "save" && cleanRef.isEmpty()) return
        if (cleanAction == "drop" && !confirm) return
        val gen = currentGeneration()
        val rev = statusRevision
        val actionKey = "stash_$cleanAction"
        actionError = ""
        actionSuccess = ""
        mutating = true
        mutatingAction = actionKey
        val params = withWorkspace(
            JSONObject()
                .put("thread_id", scopeThread)
                .put("action", cleanAction)
                .apply {
                    if (cleanMsg.isNotEmpty() && cleanAction == "save") put("message", cleanMsg)
                    if (includeUntracked && cleanAction == "save") put("include_untracked", true)
                    if (cleanRef.isNotEmpty() && cleanAction != "save") put("ref", cleanRef)
                    if (cleanAction == "drop" && confirm) put("confirm", true)
                },
            currentScopeWorkspace(),
        )
        onRequest("git/stash", params, scopeThread)?.let { id ->
            requests[id] = GitRequest(
                thread = scopeThread,
                generation = gen,
                revision = rev,
                method = "git/stash",
                path = cleanRef,
                action = actionKey,
            )
            syncFlags(scopeThread, gen)
        } ?: run { syncFlags(scopeThread, gen) }
    }

    fun commitStaged(message: String, signoff: Boolean = false) {
        val cleanMsg = message.trim()
        val scopeThread = currentScopeThread()
        if (!canMutate(scopeThread)) return
        if (cleanMsg.isEmpty()) {
            actionError = trNow("Enter a commit message first.", "Hãy nhập nội dung commit trước.")
            return
        }
        val gen = currentGeneration()
        val rev = statusRevision
        actionError = ""
        actionSuccess = ""
        mutating = true
        mutatingAction = "commit"
        val params = withWorkspace(
            JSONObject()
                .put("thread_id", scopeThread)
                .put("message", cleanMsg)
                .apply { if (signoff) put("signoff", true) },
            currentScopeWorkspace(),
        )
        onRequest("git/commit", params, scopeThread)?.let { id ->
            requests[id] = GitRequest(
                thread = scopeThread,
                generation = gen,
                revision = rev,
                method = "git/commit",
                action = "commit",
            )
            syncFlags(scopeThread, gen)
        } ?: run { syncFlags(scopeThread, gen) }
    }

    fun pushCurrentBranch(setUpstream: Boolean = false) {
        val scopeThread = currentScopeThread()
        if (!canMutate(scopeThread)) return
        val gen = currentGeneration()
        val rev = statusRevision
        actionError = ""
        actionSuccess = ""
        mutating = true
        mutatingAction = "push"
        val params = withWorkspace(
            JSONObject()
                .put("thread_id", scopeThread)
                .apply { if (setUpstream) put("set_upstream", true) },
            currentScopeWorkspace(),
        )
        onRequest("git/push", params, scopeThread)?.let { id ->
            requests[id] = GitRequest(
                thread = scopeThread,
                generation = gen,
                revision = rev,
                method = "git/push",
                action = "push",
            )
            syncFlags(scopeThread, gen)
        } ?: run { syncFlags(scopeThread, gen) }
    }

    fun applyResponse(method: String, req: GitRequest?, frame: JSONObject) {
        val scopeThread = currentScopeThread()
        val scopeGen = currentGeneration()
        val active = req != null && isConnected() && req.thread == scopeThread && req.generation == scopeGen
        syncFlags(scopeThread, scopeGen)
        if (!active) return

        when (method) {
            "git/status" -> if (req!!.revision != statusRevision) return
            "git/diff" -> if (req!!.revision != diffRevision) return
            "git/branches" -> if (req!!.revision != branchesRevision) return
            "git/stashes" -> if (req!!.revision != stashesRevision) return
        }

        val errObj = frame.optJSONObject("error")
        if (frame.has("error") || errObj != null) {
            val errMsg = errObj?.optString("message").orEmpty()
            val friendly = explainGitError(errMsg, method)
            when (method) {
                "git/status" -> statusError = friendly
                "git/diff" -> diffError = friendly
                "git/branches" -> branchesError = friendly
                "git/stashes" -> stashesError = friendly
                else -> {
                    actionError = friendly
                    actionSuccess = ""
                    if ("workspace_busy" in errMsg.lowercase()) {
                        refreshStatus(silent = true)
                    }
                }
            }
            return
        }

        val result = frame.optJSONObject("result")
        if (result == null) {
            val friendly = explainGitError("", method)
            when (method) {
                "git/status" -> statusError = friendly
                "git/diff" -> diffError = friendly
                "git/branches" -> branchesError = friendly
                "git/stashes" -> stashesError = friendly
                else -> {
                    actionError = friendly
                    actionSuccess = ""
                }
            }
            return
        }

        when (method) {
            "git/status" -> {
                status = readWorkspaceGitStatus(result)
                statusError = ""
            }
            "git/diff" -> {
                val parsed = readWorkspaceGitDiff(result)
                if (parsed == null) {
                    diffError = explainGitError("", method)
                } else {
                    activeDiff = parsed
                    diffError = ""
                }
            }
            "git/branches" -> {
                branchesResult = readWorkspaceGitBranches(result)
                branchesError = ""
            }
            "git/stashes" -> {
                stashesResult = readWorkspaceGitStashes(result)
                stashesError = ""
            }
            "git/stage" -> {
                status = readWorkspaceGitStatus(result)
                statusRevision++
                statusError = ""
                actionError = ""
                val affectedCurrent = activeDiff?.let { current ->
                    req!!.all || current.path in req.paths
                } ?: false
                if (affectedCurrent) clearActiveDiff()
                actionSuccess = if (req!!.action == "unstage") {
                    trNow("Unstaged changes", "Đã bỏ stage thay đổi")
                } else {
                    trNow("Staged changes", "Đã stage thay đổi")
                }
            }
            "git/discard" -> {
                status = readWorkspaceGitStatus(result)
                statusRevision++
                statusError = ""
                actionError = ""
                clearActiveDiff()
                actionSuccess = trNow("Discarded changes in ${req!!.path}", "Đã hủy thay đổi ở ${req!!.path}")
            }
            "git/checkout" -> {
                status = readWorkspaceGitStatus(result)
                statusRevision++
                statusError = ""
                actionError = ""
                clearActiveDiff()
                refreshBranches(silent = true)
                actionSuccess = if (req!!.action == "create_branch") {
                    trNow("Created & checked out ${req.path}", "Đã tạo và chuyển sang ${req.path}")
                } else {
                    trNow("Switched to branch ${req.path}", "Đã chuyển sang nhánh ${req.path}")
                }
            }
            "git/stash" -> {
                status = readWorkspaceGitStatus(result)
                statusRevision++
                statusError = ""
                actionError = ""
                clearActiveDiff()
                refreshStashes(silent = true)
                actionSuccess = when (req!!.action) {
                    "stash_save" -> trNow("Saved stash", "Đã lưu stash")
                    "stash_pop" -> trNow("Applied & dropped ${req.path}", "Đã pop ${req.path}")
                    "stash_apply" -> trNow("Applied ${req.path}", "Đã áp dụng ${req.path}")
                    else -> trNow("Dropped ${req.path}", "Đã xóa ${req.path}")
                }
            }
            "git/commit" -> {
                val outcome = readGitCommitOutcome(result)
                if (outcome?.status != null) {
                    status = outcome.status
                    statusRevision++
                } else {
                    refreshStatus(silent = true)
                }
                if (branchesResult != null) {
                    refreshBranches(silent = true)
                }
                statusError = ""
                actionError = ""
                clearActiveDiff()
                commitSuccessNonce++
                val shortSha = outcome?.commitSha.orEmpty().take(7)
                actionSuccess = if (shortSha.isNotEmpty()) {
                    trNow("Committed $shortSha", "Đã commit $shortSha")
                } else {
                    trNow("Commit created", "Đã tạo commit")
                }
            }
            "git/push" -> {
                val outcome = readGitPushOutcome(result)
                if (outcome?.status != null) {
                    status = outcome.status
                    statusRevision++
                } else {
                    refreshStatus(silent = true)
                }
                if (branchesResult != null) {
                    refreshBranches(silent = true)
                }
                statusError = ""
                actionError = ""
                val branchName = outcome?.branch.orEmpty().ifBlank { status?.branch.orEmpty() }
                val remoteName = outcome?.remote.orEmpty().ifBlank { "origin" }
                actionSuccess = if (branchName.isNotEmpty()) {
                    trNow("Pushed $branchName to $remoteName", "Đã push $branchName lên $remoteName")
                } else {
                    trNow("Pushed to $remoteName", "Đã push lên $remoteName")
                }
            }
        }
        syncFlags(scopeThread, scopeGen)
    }
}
