package dev.modex

import org.json.JSONArray
import org.json.JSONObject

internal enum class OrchestratorRunStatus(val wire: String) {
    PENDING("pending"),
    RUNNING("running"),
    AWAITING_PLAN_APPROVAL("awaiting_plan_approval"),
    AWAITING_DEPLOY_APPROVAL("awaiting_deploy_approval"),
    AWAITING_BUDGET_APPROVAL("awaiting_budget_approval"),
    WAITING_DECISION("waiting_decision"),
    COMPLETED("completed"),
    FAILED("failed"),
    CANCELLED("cancelled");

    val isActive: Boolean
        get() = this == PENDING || this == RUNNING || this == WAITING_DECISION

    val isAwaitingApproval: Boolean
        get() = this == AWAITING_PLAN_APPROVAL || this == AWAITING_DEPLOY_APPROVAL || this == AWAITING_BUDGET_APPROVAL

    val isTerminal: Boolean
        get() = this == COMPLETED || this == FAILED || this == CANCELLED

    companion object {
        fun fromWire(value: String): OrchestratorRunStatus =
            entries.firstOrNull { it.wire == value.trim() } ?: PENDING
    }
}

internal enum class OrchestratorStepStatus(val wire: String) {
    PENDING("pending"),
    RUNNING("running"),
    WAITING_DECISION("waiting_decision"),
    COMPLETED("completed"),
    FAILED("failed"),
    SKIPPED("skipped"),
    CANCELLED("cancelled");

    companion object {
        fun fromWire(value: String): OrchestratorStepStatus =
            entries.firstOrNull { it.wire == value.trim() } ?: PENDING
    }
}

internal data class OrchestratorHandoffBrief(
    val sourceThreadId: String = "",
    val sourceConversationId: String = "",
    val sourceAgent: String = "",
    val sourceTitle: String = "",
    val goal: String = "",
    val planSummary: String = "",
    val gitBranch: String = "",
    val gitStatusSummary: String = "",
    val skipPlanner: Boolean = false,
)

internal data class OrchestratorPendingGate(
    val gate: String,
    val stepId: String = "",
    val title: String = "",
    val summary: String = "",
    val promptedAt: Long = 0L,
)

internal data class OrchestratorTokenUsage(
    val inputTokens: Long = 0L,
    val cachedInputTokens: Long = 0L,
    val cacheWriteTokens: Long = 0L,
    val outputTokens: Long = 0L,
    val reasoningTokens: Long = 0L,
    val totalTokens: Long = 0L,
    val contextTokens: Long = 0L,
    val contextWindow: Long = 0L,
    val estimated: Boolean = false,
) {
    val cacheHitPercent: Int?
        get() {
            if (estimated) return null
            val denom = inputTokens + cachedInputTokens + cacheWriteTokens
            if (denom <= 0L) return null
            return ((cachedInputTokens * 100L) / denom).toInt().coerceIn(0, 100)
        }
}

internal fun readOrchestratorTokenUsage(raw: JSONObject?): OrchestratorTokenUsage {
    if (raw == null) return OrchestratorTokenUsage()
    return OrchestratorTokenUsage(
        inputTokens = raw.optLong("input_tokens", 0L).coerceAtLeast(0L),
        cachedInputTokens = raw.optLong("cached_input_tokens", 0L).coerceAtLeast(0L),
        cacheWriteTokens = raw.optLong("cache_write_tokens", 0L).coerceAtLeast(0L),
        outputTokens = raw.optLong("output_tokens", 0L).coerceAtLeast(0L),
        reasoningTokens = raw.optLong("reasoning_tokens", 0L).coerceAtLeast(0L),
        totalTokens = raw.optLong("total_tokens", 0L).coerceAtLeast(0L),
        contextTokens = raw.optLong("context_tokens", 0L).coerceAtLeast(0L),
        contextWindow = raw.optLong("context_window", 0L).coerceAtLeast(0L),
        estimated = raw.optBoolean("estimated", false),
    )
}

internal fun formatCompactTokens(tokens: Long, estimated: Boolean = false): String {
    val safe = tokens.coerceAtLeast(0L)
    val prefix = if (estimated) "~" else ""
    val body = when {
        safe >= 1_000_000L -> {
            val tenths = (safe + 50_000L) / 100_000L
            if (tenths % 10L == 0L) "${tenths / 10L}M" else "${tenths / 10L}.${tenths % 10L}M"
        }
        safe >= 1_000L -> {
            val tenths = (safe + 50L) / 100L
            if (tenths >= 10_000L) {
                val mTenths = (safe + 50_000L) / 100_000L
                if (mTenths % 10L == 0L) "${mTenths / 10L}M" else "${mTenths / 10L}.${mTenths % 10L}M"
            } else if (tenths % 10L == 0L) {
                "${tenths / 10L}k"
            } else {
                "${tenths / 10L}.${tenths % 10L}k"
            }
        }
        else -> safe.toString()
    }
    return "$prefix$body"
}

internal data class OrchestratorStepAttachment(
    val path: String,
    val kind: String = "file",
)

internal data class OrchestratorRunStep(
    val id: String,
    val role: String,
    val round: Int,
    val agent: String,
    val agentLabel: String = "",
    val accountId: String = "",
    val accountLabel: String = "",
    val model: String = "",
    val effort: String = "",
    val threadId: String = "",
    val turnId: String = "",
    val worktreePath: String = "",
    val reusedThread: Boolean = false,
    val status: OrchestratorStepStatus = OrchestratorStepStatus.PENDING,
    val verdict: String = "",
    val summary: String = "",
    val output: String = "",
    val error: String = "",
    val attachments: List<OrchestratorStepAttachment> = emptyList(),
    val usage: OrchestratorTokenUsage? = null,
    val startedAt: Long = 0L,
    val finishedAt: Long = 0L,
)

internal data class OrchestratorRun(
    val id: String,
    val conversationId: String,
    val sourceThreadId: String = "",
    val sourceAgent: String = "",
    val entryMode: String = "new",
    val workspace: String = "",
    val projectId: String = "",
    val title: String = "",
    val goal: String = "",
    val status: OrchestratorRunStatus = OrchestratorRunStatus.PENDING,
    val currentStepId: String = "",
    val maxReviewRounds: Int = 3,
    val reviewRound: Int = 0,
    val worktreeIsolation: Boolean = true,
    val worktreePath: String = "",
    val worktreeBranch: String = "",
    val worktreeFallbackNote: String = "",
    val requirePlanApproval: Boolean = true,
    val requireDeployApproval: Boolean = true,
    val skipDeployer: Boolean = false,
    val reuseRoleThreads: Boolean = true,
    val softTokenBudget: Long = 0L,
    val budgetAlertCount: Int = 0,
    val tokenUsage: OrchestratorTokenUsage = OrchestratorTokenUsage(),
    val brief: OrchestratorHandoffBrief = OrchestratorHandoffBrief(),
    val pendingGate: OrchestratorPendingGate? = null,
    val steps: List<OrchestratorRunStep> = emptyList(),
    val planText: String = "",
    val finalSummary: String = "",
    val error: String = "",
    val createdAt: Long = 0L,
    val updatedAt: Long = 0L,
    val finishedAt: Long = 0L,
) {
    val isActive: Boolean get() = status.isActive
    val isAwaitingApproval: Boolean get() = status.isAwaitingApproval
    val isTerminal: Boolean get() = status.isTerminal
    val stepThreadIds: Set<String>
        get() = steps.mapNotNull { it.threadId.takeIf(String::isNotBlank) }.toSet()
}

internal fun readOrchestratorRun(raw: JSONObject?): OrchestratorRun? {
    if (raw == null) return null
    val id = raw.optString("id").trim()
    if (id.isBlank()) return null
    val briefRaw = raw.optJSONObject("brief")
    val brief = if (briefRaw != null) {
        OrchestratorHandoffBrief(
            sourceThreadId = briefRaw.optString("source_thread_id").trim(),
            sourceConversationId = briefRaw.optString("source_conversation_id").trim(),
            sourceAgent = briefRaw.optString("source_agent").trim(),
            sourceTitle = briefRaw.optString("source_title").trim(),
            goal = briefRaw.optString("goal").trim(),
            planSummary = briefRaw.optString("plan_summary").trim(),
            gitBranch = briefRaw.optString("git_branch").trim(),
            gitStatusSummary = briefRaw.optString("git_status_summary").trim(),
            skipPlanner = briefRaw.optBoolean("skip_planner", false),
        )
    } else OrchestratorHandoffBrief()

    val gateRaw = raw.optJSONObject("pending_gate")
    val gate = if (gateRaw != null && gateRaw.optString("gate").isNotBlank()) {
        OrchestratorPendingGate(
            gate = gateRaw.optString("gate").trim(),
            stepId = gateRaw.optString("step_id").trim(),
            title = gateRaw.optString("title").trim(),
            summary = gateRaw.optString("summary").trim(),
            promptedAt = gateRaw.optLong("prompted_at", 0L),
        )
    } else null

    val stepsArr = raw.optJSONArray("steps") ?: JSONArray()
    val steps = buildList {
        for (i in 0 until stepsArr.length()) {
            val item = stepsArr.optJSONObject(i) ?: continue
            val stepId = item.optString("id").trim()
            if (stepId.isBlank()) continue
            val usageObj = item.optJSONObject("usage")?.let(::readOrchestratorTokenUsage)
            val attArr = item.optJSONArray("attachments")
            val parsedAttachments = if (attArr != null) {
                buildList {
                    for (j in 0 until attArr.length()) {
                        val attObj = attArr.optJSONObject(j) ?: continue
                        val attPath = attObj.optString("path").trim()
                        if (attPath.isNotBlank()) {
                            val attKind = attObj.optString("kind").trim().lowercase().takeIf { it == "image" } ?: "file"
                            add(OrchestratorStepAttachment(path = attPath, kind = attKind))
                        }
                    }
                }
            } else emptyList()
            add(
                OrchestratorRunStep(
                    id = stepId,
                    role = item.optString("role").trim(),
                    round = item.optInt("round", 1),
                    agent = item.optString("agent").trim(),
                    agentLabel = item.optString("agent_label").trim(),
                    accountId = item.optString("account_id").trim(),
                    accountLabel = item.optString("account_label").trim(),
                    model = item.optString("model").trim(),
                    effort = item.optString("effort").trim(),
                    threadId = item.optString("thread_id").trim(),
                    turnId = item.optString("turn_id").trim(),
                    worktreePath = item.optString("worktree_path").trim(),
                    reusedThread = item.optBoolean("reused_thread", false),
                    status = OrchestratorStepStatus.fromWire(item.optString("status")),
                    verdict = item.optString("verdict").trim(),
                    summary = item.optString("summary").trim(),
                    output = item.optString("output").trim(),
                    error = item.optString("error").trim(),
                    attachments = parsedAttachments,
                    usage = usageObj,
                    startedAt = item.optLong("started_at", 0L),
                    finishedAt = item.optLong("finished_at", 0L),
                ),
            )
        }
    }

    val parsedRunUsage = readOrchestratorTokenUsage(raw.optJSONObject("token_usage"))
    return OrchestratorRun(
        id = id,
        conversationId = raw.optString("conversation_id").trim(),
        sourceThreadId = raw.optString("source_thread_id").trim(),
        sourceAgent = raw.optString("source_agent").trim(),
        entryMode = raw.optString("entry_mode").trim().ifBlank { "new" },
        workspace = raw.optString("workspace").trim(),
        projectId = raw.optString("project_id").trim(),
        title = raw.optString("title").trim(),
        goal = raw.optString("goal").trim(),
        status = OrchestratorRunStatus.fromWire(raw.optString("status")),
        currentStepId = raw.optString("current_step_id").trim(),
        maxReviewRounds = raw.optInt("max_review_rounds", 3),
        reviewRound = raw.optInt("review_round", 0),
        worktreeIsolation = raw.optBoolean("worktree_isolation", true),
        worktreePath = raw.optString("worktree_path").trim(),
        worktreeBranch = raw.optString("worktree_branch").trim(),
        worktreeFallbackNote = raw.optString("worktree_fallback_note").trim(),
        requirePlanApproval = raw.optBoolean("require_plan_approval", true),
        requireDeployApproval = raw.optBoolean("require_deploy_approval", true),
        skipDeployer = raw.optBoolean("skip_deployer", false),
        reuseRoleThreads = if (raw.has("reuse_role_threads") && !raw.isNull("reuse_role_threads")) {
            raw.optBoolean("reuse_role_threads", true)
        } else true,
        softTokenBudget = raw.optLong("soft_token_budget", 0L).coerceAtLeast(0L),
        budgetAlertCount = raw.optInt("budget_alert_count", 0).coerceAtLeast(0),
        tokenUsage = parsedRunUsage,
        brief = brief,
        pendingGate = gate,
        steps = steps,
        planText = raw.optString("plan_text").trim(),
        finalSummary = raw.optString("final_summary").trim(),
        error = raw.optString("error").trim(),
        createdAt = raw.optLong("created_at", 0L),
        updatedAt = raw.optLong("updated_at", 0L),
        finishedAt = raw.optLong("finished_at", 0L),
    )
}

internal fun readOrchestratorRuns(result: JSONObject?): List<OrchestratorRun> {
    val arr = result?.optJSONArray("data") ?: return emptyList()
    return buildList {
        for (i in 0 until arr.length()) {
            readOrchestratorRun(arr.optJSONObject(i))?.let(::add)
        }
    }
}

internal fun encodeOrchestratorStartParams(
    goal: String,
    workspace: String = "",
    projectId: String = "",
    sourceThreadId: String = "",
    planSummary: String = "",
    skipPlanner: Boolean = false,
    skipDeployer: Boolean = false,
    maxReviewRounds: Int = 3,
): JSONObject = JSONObject().apply {
    put("goal", goal.trim())
    if (workspace.isNotBlank()) put("workspace", workspace.trim())
    if (projectId.isNotBlank()) put("project_id", projectId.trim())
    if (sourceThreadId.isNotBlank()) put("source_thread_id", sourceThreadId.trim())
    if (planSummary.isNotBlank()) put("plan_summary", planSummary.trim())
    if (skipPlanner) put("skip_planner", true)
    if (skipDeployer) put("skip_deployer", true)
    put("max_review_rounds", maxReviewRounds)
}

internal fun encodeOrchestratorApproveParams(
    runId: String,
    action: String,
    feedback: String = "",
): JSONObject = JSONObject().apply {
    put("run_id", runId.trim())
    put("action", action.trim().lowercase())
    if (feedback.isNotBlank()) put("feedback", feedback.trim())
}

internal fun encodeOrchestratorFollowUpParams(
    runId: String,
    message: String,
    replan: Boolean = false,
): JSONObject = JSONObject().apply {
    put("run_id", runId.trim())
    put("message", message.trim())
    if (replan) put("replan", true)
}

internal fun latestAssistantSummaryForHandoff(messages: List<ChatEntry>): String {
    val candidate = messages.lastOrNull {
        (it.role == "plan" || it.role == "Codex") && it.text.isNotBlank()
    } ?: return ""
    return candidate.text.trim().take(12_000)
}

internal fun activeOrchestratorRunForThread(runs: List<OrchestratorRun>, threadId: String): OrchestratorRun? {
    val clean = threadId.trim()
    if (clean.isBlank()) return null
    return runs.firstOrNull { !it.isTerminal && (it.sourceThreadId == clean || it.conversationId == clean) }
}

internal fun orchestratorRunForStepThread(runs: List<OrchestratorRun>, threadId: String): OrchestratorRun? {
    val clean = threadId.trim()
    if (clean.isBlank()) return null
    return runs.firstOrNull { clean in it.stepThreadIds }
}

internal fun isOrchestratorStepThread(
    threadId: String,
    knownStepIds: Set<String>,
    runs: List<OrchestratorRun>,
    explicitFlag: Boolean = false,
): Boolean {
    val clean = threadId.trim()
    if (clean.isBlank()) return false
    return explicitFlag || clean in knownStepIds || orchestratorRunForStepThread(runs, clean) != null
}

internal enum class OrchestratorStageState {
    PENDING,
    ACTIVE,
    GATE,
    DONE,
    FAILED,
}

internal fun computePipelineStageStates(run: OrchestratorRun): List<Pair<String, OrchestratorStageState>> {
    val activeSteps = run.steps.indexOfLast { it.role == "user" }.let { idx ->
        if (idx >= 0) run.steps.drop(idx + 1) else run.steps
    }
    fun stageFor(roleKey: String): OrchestratorStageState {
        val roleSteps = activeSteps.filter { it.role == roleKey }
        val latest = roleSteps.lastOrNull()
        return when {
            roleKey == OrchestratorRoleId.PLANNER.wireKey && run.brief.skipPlanner && roleSteps.isEmpty() -> OrchestratorStageState.DONE
            roleKey == OrchestratorRoleId.PLANNER.wireKey && run.status == OrchestratorRunStatus.AWAITING_PLAN_APPROVAL -> OrchestratorStageState.GATE
            roleKey == OrchestratorRoleId.DEPLOYER.wireKey && run.status == OrchestratorRunStatus.AWAITING_DEPLOY_APPROVAL -> OrchestratorStageState.GATE
            latest == null -> OrchestratorStageState.PENDING
            latest.status == OrchestratorStepStatus.RUNNING || latest.status == OrchestratorStepStatus.WAITING_DECISION -> OrchestratorStageState.ACTIVE
            latest.status == OrchestratorStepStatus.FAILED -> OrchestratorStageState.FAILED
            latest.status == OrchestratorStepStatus.COMPLETED || latest.status == OrchestratorStepStatus.SKIPPED -> {
                if (roleKey == OrchestratorRoleId.REVIEWER.wireKey && latest.verdict == "changes_requested" && !run.isTerminal) {
                    OrchestratorStageState.PENDING
                } else {
                    OrchestratorStageState.DONE
                }
            }
            else -> OrchestratorStageState.PENDING
        }
    }
    return buildList {
        add(OrchestratorRoleId.PLANNER.wireKey to stageFor(OrchestratorRoleId.PLANNER.wireKey))
        add(OrchestratorRoleId.IMPLEMENTER.wireKey to stageFor(OrchestratorRoleId.IMPLEMENTER.wireKey))
        add(OrchestratorRoleId.REVIEWER.wireKey to stageFor(OrchestratorRoleId.REVIEWER.wireKey))
        if (!run.skipDeployer) {
            add(OrchestratorRoleId.DEPLOYER.wireKey to stageFor(OrchestratorRoleId.DEPLOYER.wireKey))
        }
    }
}

internal fun stripMarkdownForPreview(text: String): String {
    if (text.isBlank()) return ""
    return text
        .replace(Regex("!\\[([^\\]]*)\\]\\([^)]*\\)"), "$1")
        .replace(Regex("\\[([^\\]]+)\\]\\([^)]*\\)"), "$1")
        .replace(Regex("`{1,3}([^`]+)`{1,3}"), "$1")
        .replace(Regex("\\*\\*([^*]+)\\*\\*"), "$1")
        .replace(Regex("__([^_]+)__"), "$1")
        .replace(Regex("(?m)^\\s{0,3}#{1,6}\\s*"), "")
        .replace(Regex("(?m)^\\s*[-*+]\\s+"), "")
        .replace(Regex("\\s+"), " ")
        .trim()
}

internal fun formatElapsedDuration(durationMs: Long): String {
    if (durationMs <= 0L) return ""
    val totalSec = durationMs / 1000L
    val hours = totalSec / 3600L
    val mins = (totalSec % 3600L) / 60L
    val secs = totalSec % 60L
    return when {
        hours > 0L -> "${hours}h ${mins.toString().padStart(2, '0')}m"
        mins > 0L -> "${mins}m ${secs.toString().padStart(2, '0')}s"
        else -> "${secs}s"
    }
}

internal fun orchestratorStepFileWorkspace(run: OrchestratorRun, step: OrchestratorRunStep): String =
    if (run.worktreePath.isNotBlank()) step.worktreePath.ifBlank { run.workspace } else run.workspace

internal fun truncateMarkdownPreview(text: String, maxChars: Int = 360): Pair<String, Boolean> {
    val clean = text.trim()
    if (clean.length <= maxChars) return clean to false
    val lines = clean.lines()
    val out = StringBuilder()
    var inFence = false
    for (line in lines) {
        val togglesFence = line.trimStart().startsWith("```")
        if (out.isNotEmpty() && out.length + line.length + 1 > maxChars) {
            if (inFence) out.append("\n```")
            return out.toString().trimEnd() + "\n…" to true
        }
        if (out.isNotEmpty()) out.append('\n')
        if (out.isEmpty() && line.length > maxChars) {
            if (togglesFence) {
                return line.take(maxChars).trimEnd() + "…\n```" to true
            }
            val linkRegex = Regex("\\[[^\\]]+]\\([^)]+\\)")
            val linkSpans = linkRegex.findAll(line).map { it.range }.toList()
            var cut = line.lastIndexOf(' ', startIndex = maxChars).takeIf { it > maxChars / 2 } ?: maxChars
            val crossing = linkSpans.firstOrNull { cut in (it.first + 1)..it.last }
            if (crossing != null) {
                cut = when {
                    crossing.first >= maxChars / 3 -> crossing.first
                    crossing.last + 1 <= maxChars + 120 && crossing.last + 1 < line.length -> crossing.last + 1
                    else -> {
                        val stripped = stripMarkdownForPreview(line)
                        val safeCut = stripped.lastIndexOf(' ', startIndex = maxChars.coerceAtMost(stripped.length - 1))
                            .takeIf { it > maxChars / 2 } ?: maxChars.coerceAtMost(stripped.length)
                        return stripped.substring(0, safeCut).trimEnd() + "…" to true
                    }
                }
            }
            val head = line.substring(0, cut).trimEnd()
            val suffix = if (head.isEmpty()) stripMarkdownForPreview(line).take(maxChars) + "…" else "$head…"
            return suffix to true
        }
        out.append(line)
        if (togglesFence) inFence = !inFence
    }
    return clean to false
}

internal fun filterSidebarThreads(
    threads: List<String>,
    runs: List<OrchestratorRun>,
    extraHiddenIds: Set<String> = emptySet(),
): List<String> {
    if (extraHiddenIds.isEmpty() && runs.isEmpty()) return threads
    val protectedSources = runs.mapNotNull { it.sourceThreadId.takeIf(String::isNotBlank) }.toSet()
    val hidden = (extraHiddenIds + runs.flatMap { it.stepThreadIds }) - protectedSources
    if (hidden.isEmpty()) return threads
    return threads.filterNot { it in hidden }
}

internal data class OrchestratorWorkspaceState(
    val runs: List<OrchestratorRun> = emptyList(),
    val activeRunId: String = "",
    val runLoading: Boolean = false,
    val runActionBusy: Boolean = false,
    val runError: String = "",
    val openPaneNonce: Int = 0,
    val pendingOpenPane: Boolean = false,
    val hiddenStepThreadIds: Set<String> = emptySet(),
    val onConsumeOpenPane: () -> Unit = {},
    val onSetViewingPane: (Boolean) -> Unit = {},
    val onClearRunError: () -> Unit = {},
    val onRefreshRuns: () -> Unit = {},
    val onOpenRun: (String) -> Unit = {},
    val onOpenStepConversation: (step: OrchestratorRunStep, runWorkspace: String, fileWorkspace: String) -> Unit = { _, _, _ -> },
    val onStartRun: (goal: String, workspace: String, projectId: String, sourceThreadId: String, planSummary: String, skipPlanner: Boolean, skipDeployer: Boolean, onSuccess: () -> Unit) -> Unit = { _, _, _, _, _, _, _, _ -> },
    val onApproveGate: (runId: String, action: String, feedback: String) -> Unit = { _, _, _ -> },
    val onCancelRun: (String) -> Unit = {},
    val onRetryRun: (String) -> Unit = {},
    val onSendFollowUp: (runId: String, message: String, replan: Boolean, onSuccess: () -> Unit) -> Unit = { _, _, _, _ -> },
    val onCleanupWorktree: (String) -> Unit = {},
    val onBindRunScope: (String) -> Unit = {},
    val onClearScopes: () -> Unit = {},
)
