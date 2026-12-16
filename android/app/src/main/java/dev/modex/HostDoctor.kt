package dev.modex

import java.util.Locale
import org.json.JSONArray
import org.json.JSONObject

internal enum class HostDoctorStatus(val id: String) {
    OK("ok"),
    WARN("warn"),
    FAIL("fail"),
    SKIP("skip"),
    UNKNOWN("unknown"),
}

internal fun hostDoctorStatusFromId(raw: String): HostDoctorStatus {
    val clean = raw.trim().lowercase(Locale.ROOT)
    return HostDoctorStatus.entries.firstOrNull { it.id == clean } ?: HostDoctorStatus.UNKNOWN
}

internal data class HostDoctorCheck(
    val id: String = "",
    val category: String = "",
    val name: String = "",
    val status: HostDoctorStatus = HostDoctorStatus.UNKNOWN,
    val summary: String = "",
    val detail: String = "",
    val fix: String = "",
)

internal data class HostDoctorAgent(
    val id: String = "",
    val label: String = "",
    val installed: Boolean = false,
    val ready: Boolean = false,
    val authStatus: String = "",
    val authSummary: String = "",
    val version: String = "",
    val reason: String = "",
    val fix: String = "",
)

internal data class HostDoctorSummary(
    val passed: Int = 0,
    val warnings: Int = 0,
    val failed: Int = 0,
    val skipped: Int = 0,
    val readyAgents: Int = 0,
    val totalAgents: Int = 0,
)

internal data class HostDoctorReport(
    val modexVersion: String = "",
    val hostVersion: String = "",
    val os: String = "",
    val arch: String = "",
    val generatedAt: String = "",
    val summary: HostDoctorSummary = HostDoctorSummary(),
    val checks: List<HostDoctorCheck> = emptyList(),
    val agents: List<HostDoctorAgent> = emptyList(),
)

internal data class HostDoctorUiState(
    val report: HostDoctorReport? = null,
    val loading: Boolean = false,
    val unsupported: Boolean = false,
    val noNetwork: Boolean = false,
    val error: String = "",
)

internal fun isHostDoctorUnsupportedError(detail: String): Boolean {
    val clean = detail.trim().lowercase(Locale.ROOT)
    if (clean.isEmpty()) return false
    return clean.contains("unsupported modex command") ||
        clean.contains("unsupported host doctor command") ||
        clean.contains("unknown method")
}

internal fun buildHostDoctorParams(noNetwork: Boolean): JSONObject =
    JSONObject().apply {
        if (noNetwork) {
            put("no_network", true)
        }
    }

private fun sanitizeDoctorField(raw: String, maxLen: Int = 512): String =
    raw.filterNot(Char::isISOControl).trim().take(maxLen)

private fun JSONObject.optDoctorString(key: String, maxLen: Int = 512): String =
    sanitizeDoctorField(optCleanString(key), maxLen)

internal fun parseHostDoctorReport(obj: JSONObject): HostDoctorReport {
    val checks = parseHostDoctorChecks(obj.optJSONArray("checks"))
    val agents = parseHostDoctorAgents(obj.optJSONArray("agents"))
    val sumObj = obj.optJSONObject("summary")
    val summary = if (sumObj != null) {
        HostDoctorSummary(
            passed = sumObj.optInt("passed", 0).coerceAtLeast(0),
            warnings = sumObj.optInt("warnings", 0).coerceAtLeast(0),
            failed = sumObj.optInt("failed", 0).coerceAtLeast(0),
            skipped = sumObj.optInt("skipped", 0).coerceAtLeast(0),
            readyAgents = sumObj.optInt("ready_agents", 0).coerceAtLeast(0),
            totalAgents = sumObj.optInt("total_agents", 0).coerceAtLeast(0),
        )
    } else {
        HostDoctorSummary(
            passed = checks.count { it.status == HostDoctorStatus.OK },
            warnings = checks.count { it.status == HostDoctorStatus.WARN },
            failed = checks.count { it.status == HostDoctorStatus.FAIL },
            skipped = checks.count { it.status == HostDoctorStatus.SKIP },
            readyAgents = agents.count { it.ready },
            totalAgents = agents.size,
        )
    }
    return HostDoctorReport(
        modexVersion = obj.optDoctorString("modex_version", 160),
        hostVersion = obj.optDoctorString("host_version", 160),
        os = obj.optDoctorString("os", 48),
        arch = obj.optDoctorString("arch", 48),
        generatedAt = obj.optDoctorString("generated_at", 64),
        summary = summary,
        checks = checks,
        agents = agents,
    )
}

private fun parseHostDoctorChecks(arr: JSONArray?): List<HostDoctorCheck> {
    if (arr == null) return emptyList()
    val cap = arr.length().coerceAtMost(64)
    val out = ArrayList<HostDoctorCheck>(cap)
    for (i in 0 until cap) {
        val item = arr.optJSONObject(i) ?: continue
        out += HostDoctorCheck(
            id = item.optDoctorString("id", 64),
            category = item.optDoctorString("category", 48),
            name = item.optDoctorString("name", 120),
            status = hostDoctorStatusFromId(item.optDoctorString("status", 24)),
            summary = item.optDoctorString("summary", 240),
            detail = item.optDoctorString("detail", 512),
            fix = item.optDoctorString("fix", 512),
        )
    }
    return out
}

private fun parseHostDoctorAgents(arr: JSONArray?): List<HostDoctorAgent> {
    if (arr == null) return emptyList()
    val cap = arr.length().coerceAtMost(32)
    val out = ArrayList<HostDoctorAgent>(cap)
    for (i in 0 until cap) {
        val item = arr.optJSONObject(i) ?: continue
        out += HostDoctorAgent(
            id = item.optDoctorString("id", 48),
            label = item.optDoctorString("label", 80),
            installed = item.optBoolean("installed", false),
            ready = item.optBoolean("ready", false),
            authStatus = item.optDoctorString("auth_status", 48),
            authSummary = item.optDoctorString("auth_summary", 120),
            version = item.optDoctorString("version", 120),
            reason = item.optDoctorString("reason", 240),
            fix = item.optDoctorString("fix", 512),
        )
    }
    return out
}

internal fun explainHostDoctorError(raw: String): String {
    val clean = raw.lineSequence()
        .map { it.filterNot(Char::isISOControl).trim() }
        .firstOrNull { it.isNotEmpty() }
        .orEmpty()
    if (clean.isBlank()) {
        return "Could not run Host Doctor diagnostics."
    }
    if (isHostDrainingError(clean)) {
        return "Host reload is in progress. Wait for reconnect before running diagnostics."
    }
    if (clean.contains("already in progress", ignoreCase = true)) {
        return "A Host Doctor check is already running on this host."
    }
    return clean.take(180)
}

internal fun formatHostDoctorReportText(report: HostDoctorReport): String =
    buildString {
        val platform = listOf(report.os, report.arch).filter { it.isNotBlank() }.joinToString("/")
        val ver = report.modexVersion.ifBlank { report.hostVersion.ifBlank { "modex" } }
        append("Modex Doctor (")
        append(ver)
        if (platform.isNotBlank()) {
            append(' ')
            append(platform)
        }
        appendLine(")")
        if (report.hostVersion.isNotBlank() && report.hostVersion != report.modexVersion) {
            append("Host: ")
            appendLine(report.hostVersion)
        }
        val s = report.summary
        appendLine(
            "Summary: ${s.passed} ok, ${s.warnings} warn, ${s.failed} fail, ${s.skipped} skip · " +
                "${s.readyAgents}/${s.totalAgents} agents ready",
        )
        if (report.generatedAt.isNotBlank()) {
            append("Generated: ")
            appendLine(report.generatedAt)
        }
        appendLine()
        for (c in report.checks) {
            val tag = when (c.status) {
                HostDoctorStatus.OK -> "OK  "
                HostDoctorStatus.WARN -> "WARN"
                HostDoctorStatus.FAIL -> "FAIL"
                HostDoctorStatus.SKIP -> "SKIP"
                HostDoctorStatus.UNKNOWN -> "INFO"
            }
            val title = c.name.ifBlank { c.id }
            append('[').append(tag).append("] ").append(title)
            if (c.summary.isNotBlank()) {
                append(" — ").append(c.summary)
            }
            appendLine()
            if (c.detail.isNotBlank()) {
                append("       ").appendLine(c.detail)
            }
            if (c.fix.isNotBlank()) {
                append("       Fix: ").appendLine(c.fix)
            }
        }
        if (report.agents.isNotEmpty()) {
            appendLine()
            appendLine("Agent Runtimes:")
            for (a in report.agents) {
                val tag = when {
                    a.ready -> "OK  "
                    a.installed -> "WARN"
                    else -> "MISS"
                }
                val state = when {
                    a.ready -> a.authSummary.ifBlank { "Ready" }
                    a.installed -> a.reason.ifBlank { a.authStatus.ifBlank { "Attention required" } }
                    else -> a.reason.ifBlank { "Not installed" }
                }
                val label = a.label.ifBlank { a.id }
                val verPart = if (a.version.isNotBlank()) " (${a.version})" else ""
                append("  [").append(tag).append("] ").append(label).append(verPart).append(" — ").appendLine(state)
                if (!a.ready && a.fix.isNotBlank()) {
                    append("         Fix: ").appendLine(a.fix)
                }
            }
        }
    }.trimEnd()

internal class HostDoctorStateController {
    private data class PendingRequest(
        val generation: Long,
        val revision: Long,
        val noNetwork: Boolean,
    )

    var state: HostDoctorUiState = HostDoctorUiState()
        private set

    private val pending = mutableMapOf<Long, PendingRequest>()
    private var generation = 0L
    private var runRevision = 0L

    fun reset() {
        generation++
        runRevision++
        pending.clear()
        state = HostDoctorUiState()
    }

    fun beginRun(noNetwork: Boolean, connected: Boolean, send: (JSONObject) -> Long?) {
        if (!connected || state.unsupported) return
        val rev = ++runRevision
        val gen = generation
        state = state.copy(loading = true, noNetwork = noNetwork, error = "")
        val id = send(buildHostDoctorParams(noNetwork))
        if (id != null) {
            pending[id] = PendingRequest(gen, rev, noNetwork)
        } else {
            state = state.copy(loading = false)
        }
    }

    fun onResponse(id: Long, connected: Boolean, frame: JSONObject) {
        val req = pending.remove(id)
        val stillLoading = pending.values.any { it.generation == generation && it.revision == runRevision }
        if (req == null || !connected || req.generation != generation || req.revision != runRevision) {
            state = state.copy(loading = stillLoading)
            return
        }
        val errMsg = frame.optJSONObject("error")?.optString("message").orEmpty()
        if (frame.has("error")) {
            if (isHostDoctorUnsupportedError(errMsg)) {
                state = state.copy(
                    loading = stillLoading,
                    unsupported = true,
                    error = "",
                )
                return
            }
            state = state.copy(
                loading = stillLoading,
                error = explainHostDoctorError(errMsg),
            )
            return
        }
        val result = frame.optJSONObject("result")
        if (result == null) {
            state = state.copy(
                loading = stillLoading,
                error = explainHostDoctorError(""),
            )
            return
        }
        state = state.copy(
            report = parseHostDoctorReport(result),
            loading = stillLoading,
            unsupported = false,
            noNetwork = req.noNetwork,
            error = "",
        )
    }
}
