package dev.modex

import org.json.JSONObject

internal enum class OrchestratorRoleId(val wireKey: String) {
    PLANNER("planner"),
    IMPLEMENTER("implementer"),
    REVIEWER("reviewer"),
    DEPLOYER("deployer"),
    ;

    companion object {
        fun fromWireKey(raw: String): OrchestratorRoleId? =
            entries.firstOrNull { it.wireKey == raw.trim().lowercase() }
    }
}

internal data class AgentAccountOption(
    val id: String,
    val label: String,
    val active: Boolean = false,
    val ready: Boolean = false,
    val authStatus: String = "",
    val authSummary: String = "",
    val integration: String = "",
    val removable: Boolean = false,
    val createdAt: Long = 0L,
)

internal data class AgentAccountSummary(
    val agent: String,
    val label: String,
    val multiAccount: Boolean = false,
    val installed: Boolean = false,
    val ready: Boolean = false,
    val authStatus: String = "",
    val authSummary: String = "",
    val reason: String = "",
    val activeAccountId: String = "",
    val activeAccountLabel: String = "",
    val note: String = "",
    val accounts: List<AgentAccountOption> = emptyList(),
)

internal data class AccountLoginPrompt(
    val loginId: String = "",
    val mode: String,
    val agent: String,
    val accountId: String = "",
    val verificationUrl: String = "",
    val userCode: String = "",
    val expiresInSec: Int = 0,
    val command: String = "",
    val note: String = "",
    val status: String = "pending",
    val error: String = "",
)

internal data class OrchestratorRoleConfig(
    val role: String,
    val agent: String,
    val agentLabel: String = "",
    val accountId: String = "default",
    val accountLabel: String = "",
    val model: String = "",
    val effort: String = "",
    val ready: Boolean = false,
    val reason: String = "",
    val isDefault: Boolean = false,
)

internal data class OrchestratorRoleDraft(
    val agent: String,
    val accountId: String = "default",
    val model: String = "",
    val effort: String = "",
)

internal data class OrchestratorConfigState(
    val version: Int = 1,
    val roles: List<OrchestratorRoleConfig> = emptyList(),
    val worktreeIsolation: Boolean = true,
    val requirePlanApproval: Boolean = true,
    val requireDeployApproval: Boolean = true,
    val reuseRoleThreads: Boolean = true,
    val softTokenBudget: Long = 0L,
)

private fun readAccountOption(obj: JSONObject): AgentAccountOption? {
    val id = obj.optCleanString("id")
    if (id.isEmpty()) return null
    val label = obj.optCleanString("label").ifBlank { id }
    return AgentAccountOption(
        id = id,
        label = label,
        active = obj.optBoolean("active", false),
        ready = obj.optBoolean("ready", false),
        authStatus = obj.optCleanString("auth_status"),
        authSummary = obj.optCleanString("auth_summary"),
        integration = obj.optCleanString("integration"),
        removable = obj.optBoolean("removable", false),
        createdAt = obj.optLong("created_at", 0L).coerceAtLeast(0L),
    )
}

internal fun readAgentAccountSummary(obj: JSONObject?): AgentAccountSummary? {
    if (obj == null) return null
    val agent = obj.optCleanString("agent").ifBlank { obj.optCleanString("id") }
    if (!validRuntimeId(agent)) return null
    val rawAccounts = obj.optJSONArray("accounts")
    val accounts = if (rawAccounts == null) {
        emptyList()
    } else {
        (0 until rawAccounts.length()).mapNotNull { idx ->
            rawAccounts.optJSONObject(idx)?.let(::readAccountOption)
        }.distinctBy { it.id }
    }
    val label = obj.optCleanString("label").ifBlank { formatRuntimeLabel(agent) }
    return AgentAccountSummary(
        agent = agent,
        label = label,
        multiAccount = obj.optBoolean("multi_account", false),
        installed = obj.optBoolean("installed", false),
        ready = obj.optBoolean("ready", false),
        authStatus = obj.optCleanString("auth_status"),
        authSummary = obj.optCleanString("auth_summary"),
        reason = obj.optCleanString("reason"),
        activeAccountId = obj.optCleanString("active_account_id"),
        activeAccountLabel = obj.optCleanString("active_account_label"),
        note = obj.optCleanString("note"),
        accounts = accounts,
    )
}

internal fun readAgentAccountSummaries(result: JSONObject?): List<AgentAccountSummary> {
    val data = result?.optJSONArray("data") ?: return emptyList()
    return (0 until data.length()).mapNotNull { idx ->
        readAgentAccountSummary(data.optJSONObject(idx))
    }.distinctBy { it.agent }
}

internal fun readAccountLoginPrompt(obj: JSONObject?): AccountLoginPrompt? {
    if (obj == null) return null
    val agent = obj.optCleanString("agent")
    if (!validRuntimeId(agent)) return null
    val mode = obj.optCleanString("mode").ifBlank { return null }
    val safeUrl = sanitizeHttpsUrl(obj.optCleanString("verification_url"))
    val status = obj.optCleanString("status").ifBlank {
        if (mode == "device_code") "pending" else "info"
    }
    return AccountLoginPrompt(
        loginId = obj.optCleanString("login_id"),
        mode = mode,
        agent = agent,
        accountId = obj.optCleanString("account_id"),
        verificationUrl = safeUrl,
        userCode = obj.optCleanString("user_code"),
        expiresInSec = obj.optInt("expires_in_sec", 0).coerceAtLeast(0),
        command = obj.optCleanString("command"),
        note = obj.optCleanString("note"),
        status = status,
        error = obj.optCleanString("error"),
    )
}

private fun sanitizeHttpsUrl(raw: String): String {
    val clean = raw.trim()
    if (clean.isEmpty() || clean.any { it.isWhitespace() || it.isISOControl() }) return ""
    val parsed = runCatching { java.net.URI(clean) }.getOrNull() ?: return ""
    if (parsed.scheme != "https" || parsed.host.isNullOrBlank()) return ""
    return clean
}

internal fun applyAccountLoginUpdate(
    current: AccountLoginPrompt?,
    event: JSONObject?,
): AccountLoginPrompt? {
    if (current == null || event == null) return current
    val loginId = event.optCleanString("login_id")
    val agent = event.optCleanString("agent")
    if (loginId.isNotBlank() && current.loginId.isNotBlank() && loginId != current.loginId) {
        return current
    }
    if (agent.isNotBlank() && agent != current.agent) return current
    val nextStatus = event.optCleanString("status").ifBlank { current.status }
    val nextErr = event.optCleanString("error")
    return current.copy(
        status = nextStatus,
        error = nextErr.ifBlank { if (nextStatus == "completed") "" else current.error },
    )
}

internal fun readOrchestratorConfig(obj: JSONObject?): OrchestratorConfigState? {
    if (obj == null) return null
    val rawRoles = obj.optJSONArray("roles") ?: return null
    val roles = (0 until rawRoles.length()).mapNotNull { idx ->
        val item = rawRoles.optJSONObject(idx) ?: return@mapNotNull null
        val role = item.optCleanString("role").lowercase()
        if (OrchestratorRoleId.fromWireKey(role) == null) return@mapNotNull null
        val agent = item.optCleanString("agent")
        val sanitizedAgent = if (agent.isNotBlank() && validRuntimeId(agent)) agent else ""
        OrchestratorRoleConfig(
            role = role,
            agent = sanitizedAgent,
            agentLabel = item.optCleanString("agent_label").ifBlank {
                sanitizedAgent.takeIf { it.isNotBlank() }?.let(::formatRuntimeLabel).orEmpty()
            },
            accountId = item.optCleanString("account_id").ifBlank { "default" },
            accountLabel = item.optCleanString("account_label"),
            model = item.optCleanString("model"),
            effort = item.optCleanString("effort"),
            ready = item.optBoolean("ready", false),
            reason = item.optCleanString("reason"),
            isDefault = item.optBoolean("is_default", false),
        )
    }.distinctBy { it.role }
    return OrchestratorConfigState(
        version = obj.optInt("version", 1).coerceAtLeast(1),
        roles = roles,
        worktreeIsolation = obj.optBoolean("worktree_isolation", true),
        requirePlanApproval = obj.optBoolean("require_plan_approval", true),
        requireDeployApproval = obj.optBoolean("require_deploy_approval", true),
        reuseRoleThreads = if (obj.has("reuse_role_threads") && !obj.isNull("reuse_role_threads")) {
            obj.optBoolean("reuse_role_threads", true)
        } else true,
        softTokenBudget = obj.optLong("soft_token_budget", 0L).coerceAtLeast(0L),
    )
}

internal fun encodeOrchestratorConfigSetParams(
    roles: Map<String, OrchestratorRoleDraft>,
    worktreeIsolation: Boolean,
    requirePlanApproval: Boolean,
    requireDeployApproval: Boolean,
    reuseRoleThreads: Boolean = true,
    softTokenBudget: Long = 0L,
    workspace: String = "",
): JSONObject {
    val rolesObj = JSONObject()
    for (roleId in OrchestratorRoleId.entries) {
        val draft = roles[roleId.wireKey] ?: continue
        val trimmedAgent = draft.agent.trim()
        if (!validRuntimeId(trimmedAgent)) continue
        val entry = JSONObject().put("agent", trimmedAgent)
        val trimmedAccount = draft.accountId.trim().ifBlank { "default" }
        entry.put("account_id", trimmedAccount)
        val trimmedModel = draft.model.trim()
        if (trimmedModel.isNotBlank()) {
            entry.put("model", trimmedModel)
        }
        val trimmedEffort = draft.effort.trim()
        if (trimmedEffort.isNotBlank()) {
            entry.put("effort", trimmedEffort)
        }
        rolesObj.put(roleId.wireKey, entry)
    }
    return JSONObject()
        .put("roles", rolesObj)
        .put("worktree_isolation", worktreeIsolation)
        .put("require_plan_approval", requirePlanApproval)
        .put("require_deploy_approval", requireDeployApproval)
        .put("reuse_role_threads", reuseRoleThreads)
        .put("soft_token_budget", softTokenBudget.coerceAtLeast(0L))
        .apply {
            val cleanWs = workspace.trim()
            if (cleanWs.isNotEmpty()) put("workspace", cleanWs)
        }
}

internal fun formatRoleModelSummary(
    model: String,
    effort: String,
    lang: ResolvedLanguage = ModexI18n.current(),
): String {
    val cleanModel = model.trim()
    if (cleanModel.isEmpty()) return ""
    val cleanEffort = effort.trim()
    val effortText = if (cleanEffort.isNotEmpty()) effortDisplayLabel(cleanEffort, lang = lang) else ""
    return listOf(cleanModel, effortText)
        .filter { it.isNotBlank() }
        .joinToString(" · ")
}
