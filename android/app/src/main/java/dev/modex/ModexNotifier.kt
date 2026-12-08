package dev.modex

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import org.json.JSONObject

internal const val ACTION_REQUIRED_CHANNEL_ID = "modex_action_required"
internal const val TURN_UPDATES_CHANNEL_ID = "modex_turn_updates"

internal const val PUSH_KIND_DECISION_REQUIRED = "decision_required"
internal const val PUSH_KIND_DECISION_RESOLVED = "decision_resolved"
internal const val PUSH_KIND_TURN_COMPLETED = "turn_completed"
internal const val PUSH_KIND_TURN_FAILED = "turn_failed"

internal const val EXTRA_NOTIFY_HOST_ID = "modex.notify.host_id"
internal const val EXTRA_NOTIFY_RELAY_HOST_ID = "modex.notify.relay_host_id"
internal const val EXTRA_NOTIFY_THREAD_ID = "modex.notify.thread_id"

internal data class NotificationTarget(
    val profileId: String,
    val relayHostId: String,
    val threadId: String,
)

internal data class NotificationPrefs(
    val actionRequired: Boolean = true,
    val turnUpdates: Boolean = true,
    val hideTitlesOnLockScreen: Boolean = false,
)

internal data class PushNotificationEvent(
    val eventId: String,
    val hostId: String,
    val hostName: String,
    val threadId: String,
    val agent: String,
    val kind: String,
    val decisionId: String = "",
    val decisionKind: String = "",
    val turnId: String = "",
    val title: String = "",
    val timestampMs: Long = 0L,
)

internal fun sanitizePushTitle(raw: String, maxCodePoints: Int = 80): String {
    if (raw.isEmpty()) return ""
    val sb = StringBuilder(raw.length)
    var i = 0
    while (i < raw.length) {
        val cp = raw.codePointAt(i)
        val count = Character.charCount(cp)
        when {
            cp == '\n'.code || cp == '\r'.code || cp == '\t'.code -> sb.append(' ')
            cp < 0x20 || cp == 0x7f || Character.isISOControl(cp) -> Unit
            else -> sb.appendCodePoint(cp)
        }
        i += count
    }
    val collapsed = sb.toString().trim().replace(Regex("\\s+"), " ")
    if (maxCodePoints <= 0 || collapsed.isEmpty()) return collapsed
    var idx = 0
    var seen = 0
    while (idx < collapsed.length && seen < maxCodePoints) {
        idx = collapsed.offsetByCodePoints(idx, 1)
        seen++
    }
    return collapsed.substring(0, idx).trimEnd()
}

private fun isSubagentThreadId(threadId: String, explicitFlag: Boolean = false): Boolean =
    explicitFlag || legacyIsSubagentThreadId(threadId)

private fun explicitSubagentFlag(json: JSONObject): Boolean =
    json.optBoolean("is_subagent", false) || json.optBoolean("subagent", false)

private fun explicitSubagentFlag(data: Map<String, String>): Boolean =
    data["is_subagent"].equals("true", ignoreCase = true) || data["subagent"].equals("true", ignoreCase = true)

internal fun inferAgentFromThreadId(threadId: String, fallback: String = CODEX_AGENT): String =
    legacyInferAgentFromThreadId(threadId, fallback)

private fun resolveEventAgent(threadId: String, explicit: String, fallback: String = CODEX_AGENT): String =
    explicit.trim().lowercase().takeIf(::validRuntimeId) ?: inferAgentFromThreadId(threadId, fallback)

private fun validPushKind(kind: String): Boolean = kind in setOf(
    PUSH_KIND_DECISION_REQUIRED,
    PUSH_KIND_DECISION_RESOLVED,
    PUSH_KIND_TURN_COMPLETED,
    PUSH_KIND_TURN_FAILED,
)

internal fun parsePushNotificationEvent(json: JSONObject): PushNotificationEvent? {
    val kind = json.optString("kind").trim()
    val threadId = json.optString("thread_id").trim()
    val decisionId = json.optString("decision_id").trim()
    if (!validPushKind(kind) || threadId.isBlank() || isSubagentThreadId(threadId, explicitSubagentFlag(json))) return null
    if ((kind == PUSH_KIND_DECISION_REQUIRED || kind == PUSH_KIND_DECISION_RESOLVED) && decisionId.isBlank()) return null
    val decKind = json.optString("decision_kind").trim().let {
        when (it) {
            "approval", "question" -> it
            else -> if (kind == PUSH_KIND_DECISION_REQUIRED) "approval" else ""
        }
    }
    return PushNotificationEvent(
        eventId = json.optString("event_id").trim(),
        hostId = json.optString("host_id").trim(),
        hostName = sanitizePushTitle(json.optString("host_name"), 40),
        threadId = threadId,
        agent = resolveEventAgent(threadId, json.optString("agent")),
        kind = kind,
        decisionId = decisionId,
        decisionKind = decKind,
        turnId = json.optString("turn_id").trim(),
        title = sanitizePushTitle(json.optString("title"), 80),
        timestampMs = json.optLong("timestamp_ms", 0L),
    )
}

internal fun parsePushNotificationMap(data: Map<String, String>): PushNotificationEvent? {
    val kind = data["kind"].orEmpty().trim()
    val threadId = data["thread_id"].orEmpty().trim()
    val decisionId = data["decision_id"].orEmpty().trim()
    if (!validPushKind(kind) || threadId.isBlank() || isSubagentThreadId(threadId, explicitSubagentFlag(data))) return null
    if ((kind == PUSH_KIND_DECISION_REQUIRED || kind == PUSH_KIND_DECISION_RESOLVED) && decisionId.isBlank()) return null
    val rawDecKind = data["decision_kind"].orEmpty().trim()
    val decKind = when (rawDecKind) {
        "approval", "question" -> rawDecKind
        else -> if (kind == PUSH_KIND_DECISION_REQUIRED) "approval" else ""
    }
    return PushNotificationEvent(
        eventId = data["event_id"].orEmpty().trim(),
        hostId = data["host_id"].orEmpty().trim(),
        hostName = sanitizePushTitle(data["host_name"].orEmpty(), 40),
        threadId = threadId,
        agent = resolveEventAgent(threadId, data["agent"].orEmpty()),
        kind = kind,
        decisionId = decisionId,
        decisionKind = decKind,
        turnId = data["turn_id"].orEmpty().trim(),
        title = sanitizePushTitle(data["title"].orEmpty(), 80),
        timestampMs = data["timestamp_ms"]?.trim()?.toLongOrNull() ?: 0L,
    )
}

internal fun parseDecisionRequiredEvent(
    hostKey: String,
    hostName: String,
    params: JSONObject,
    agent: String,
    title: String,
    timestampMs: Long,
): PushNotificationEvent? {
    val decisionId = params.optString("decision_id").trim()
    val threadId = params.optString("thread_id").ifBlank { params.optString("threadId") }.trim()
    if (decisionId.isBlank() || threadId.isBlank() || isSubagentThreadId(threadId, explicitSubagentFlag(params))) return null
    val method = params.optString("method").trim()
    val decisionKind = if (method == "item/tool/requestUserInput" || method == "elicitation/create") "question" else "approval"
    val explicitAgent = params.optString("agent").trim()
    return PushNotificationEvent(
        eventId = "local:$hostKey:$decisionId",
        hostId = hostKey,
        hostName = sanitizePushTitle(hostName, 40),
        threadId = threadId,
        agent = resolveEventAgent(threadId, explicitAgent, agent),
        kind = PUSH_KIND_DECISION_REQUIRED,
        decisionId = decisionId,
        decisionKind = decisionKind,
        turnId = params.optString("turn_id").ifBlank { params.optString("turnId") }.trim(),
        title = sanitizePushTitle(title, 80),
        timestampMs = timestampMs,
    )
}

internal fun parseTurnCompletedEvent(
    hostKey: String,
    hostName: String,
    params: JSONObject,
    agent: String,
    title: String,
    timestampMs: Long,
): PushNotificationEvent? {
    val threadId = params.optString("threadId").ifBlank { params.optString("thread_id") }.trim()
    if (threadId.isBlank() || isSubagentThreadId(threadId, explicitSubagentFlag(params))) return null
    val turn = params.optJSONObject("turn")
    val status = turn?.optString("status").orEmpty().trim()
    if (status == "interrupted") return null
    val kind = if (status == "failed") PUSH_KIND_TURN_FAILED else PUSH_KIND_TURN_COMPLETED
    val explicitAgent = params.optString("agent").trim()
    return PushNotificationEvent(
        eventId = "",
        hostId = hostKey,
        hostName = sanitizePushTitle(hostName, 40),
        threadId = threadId,
        agent = resolveEventAgent(threadId, explicitAgent, agent),
        kind = kind,
        turnId = turn?.optString("id").orEmpty().trim(),
        title = sanitizePushTitle(title, 80),
        timestampMs = timestampMs,
    )
}

internal fun parseTurnFailedErrorEvent(
    hostKey: String,
    hostName: String,
    params: JSONObject,
    agent: String,
    title: String,
    timestampMs: Long,
): PushNotificationEvent? {
    if (params.optBoolean("willRetry", false)) return null
    val threadId = params.optString("threadId").ifBlank { params.optString("thread_id") }.trim()
    if (threadId.isBlank() || isSubagentThreadId(threadId, explicitSubagentFlag(params))) return null
    val explicitAgent = params.optString("agent").trim()
    return PushNotificationEvent(
        eventId = "",
        hostId = hostKey,
        hostName = sanitizePushTitle(hostName, 40),
        threadId = threadId,
        agent = resolveEventAgent(threadId, explicitAgent, agent),
        kind = PUSH_KIND_TURN_FAILED,
        turnId = params.optString("turnId").ifBlank { params.optString("turn_id") }.trim(),
        title = sanitizePushTitle(title, 80),
        timestampMs = timestampMs,
    )
}

internal fun canonicalDedupKey(hostKey: String, ev: PushNotificationEvent): String {
    val hk = hostKey.ifBlank { ev.hostId }
    return when (ev.kind) {
        PUSH_KIND_DECISION_REQUIRED, PUSH_KIND_DECISION_RESOLVED ->
            "dec:$hk:${ev.threadId}:${ev.decisionId}"
        else -> {
            val suffix = ev.turnId.ifBlank { (ev.timestampMs / 5000L).toString() }
            "turn:$hk:${ev.threadId}:$suffix"
        }
    }
}

internal class NotificationDeduplicator(private val maxEntries: Int = 256) {
    private val seen = LinkedHashSet<String>()
    private val resolvedTombstones = LinkedHashSet<String>()

    @Synchronized
    fun shouldAlert(key: String): Boolean {
        if (key.isBlank() || key in resolvedTombstones) return false
        if (!seen.add(key)) return false
        trimSet(seen)
        return true
    }

    @Synchronized
    fun markResolved(key: String) {
        if (key.isBlank()) return
        seen.add(key)
        trimSet(seen)
        resolvedTombstones.add(key)
        trimSet(resolvedTombstones)
    }

    @Synchronized
    fun isResolved(key: String): Boolean = key in resolvedTombstones

    private fun trimSet(target: LinkedHashSet<String>) {
        while (target.size > maxEntries) {
            val first = target.iterator().next()
            target.remove(first)
        }
    }
}

internal fun shouldSuppressNotification(
    isActivityResumed: Boolean,
    foregroundHostId: String,
    foregroundThreadId: String,
    targetHostId: String,
    targetThreadId: String,
): Boolean = isActivityResumed &&
    foregroundHostId.isNotBlank() &&
    targetHostId.isNotBlank() &&
    foregroundHostId == targetHostId &&
    foregroundThreadId.isNotBlank() &&
    foregroundThreadId == targetThreadId

internal fun notificationIdForTag(tag: String): Int =
    1000 + ((tag.hashCode() and 0x7fffffff) % 1_000_000)

internal fun formatNotificationContent(
    ev: PushNotificationEvent,
    hostLabel: String,
    hideTitle: Boolean,
): Pair<String, String> {
    val agentLabel = formatRuntimeLabel(ev.agent)
    val heading = when (ev.kind) {
        PUSH_KIND_DECISION_REQUIRED -> if (ev.decisionKind == "question") "$agentLabel needs an answer" else "$agentLabel needs approval"
        PUSH_KIND_TURN_FAILED -> "$agentLabel turn failed"
        else -> "$agentLabel finished"
    }
    val cleanHost = sanitizePushTitle(hostLabel.ifBlank { ev.hostName }, 40)
    val cleanTitle = if (hideTitle) "" else sanitizePushTitle(ev.title, 80)
    val body = listOf(cleanHost, cleanTitle).filter { it.isNotBlank() }.joinToString(" · ")
        .ifBlank { "Tap to open in Modex" }
    return heading to body
}

internal fun notificationTargetFromIntent(intent: Intent?): NotificationTarget? {
    val threadId = intent?.getStringExtra(EXTRA_NOTIFY_THREAD_ID).orEmpty().trim()
    val hostId = intent?.getStringExtra(EXTRA_NOTIFY_HOST_ID).orEmpty().trim()
    val relayHostId = intent?.getStringExtra(EXTRA_NOTIFY_RELAY_HOST_ID).orEmpty().trim()
    if (threadId.isBlank() && hostId.isBlank() && relayHostId.isBlank()) return null
    return NotificationTarget(hostId, relayHostId, threadId)
}

internal class ModexNotifier(private val app: ModexApplication) {
    private val store = app.getSharedPreferences("modex-notifications", Context.MODE_PRIVATE)
    private val manager by lazy { NotificationManagerCompat.from(app) }
    private val dedup = NotificationDeduplicator()
    private val activeLock = Any()

    private data class ActiveDecisionAlert(
        val tag: String,
        val id: Int,
        val dedupKey: String,
        val turnId: String,
        val decisionId: String,
    )

    private val activeDecisionsByHostDec = HashMap<String, ActiveDecisionAlert>()
    private val activeDecisionsByThread = HashMap<String, MutableList<ActiveDecisionAlert>>()
    private val activeTurnAlertsByThread = HashMap<String, Pair<String, Int>>()

    var prefs by mutableStateOf(loadPrefs()); private set

    private fun loadPrefs(): NotificationPrefs = NotificationPrefs(
        actionRequired = store.getBoolean("action_required", true),
        turnUpdates = store.getBoolean("turn_updates", true),
        hideTitlesOnLockScreen = store.getBoolean("hide_titles_lock", false),
    )

    fun updatePrefs(next: NotificationPrefs) {
        prefs = next
        store.edit()
            .putBoolean("action_required", next.actionRequired)
            .putBoolean("turn_updates", next.turnUpdates)
            .putBoolean("hide_titles_lock", next.hideTitlesOnLockScreen)
            .apply()
    }

    fun ensureChannels() {
        val sys = app.getSystemService(NotificationManager::class.java) ?: return
        sys.createNotificationChannel(
            NotificationChannel(ACTION_REQUIRED_CHANNEL_ID, "Action required", NotificationManager.IMPORTANCE_HIGH).apply {
                description = "Approvals and questions waiting on your response"
            },
        )
        sys.createNotificationChannel(
            NotificationChannel(TURN_UPDATES_CHANNEL_ID, "Turn updates", NotificationManager.IMPORTANCE_DEFAULT).apply {
                description = "Completed or failed agent runs"
            },
        )
    }

    private fun canPostNotifications(): Boolean {
        if (Build.VERSION.SDK_INT >= 33 &&
            app.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            return false
        }
        return manager.areNotificationsEnabled()
    }

    fun onLocalDecisionRequired(
        profileId: String,
        hostKey: String,
        hostName: String,
        params: JSONObject,
        agent: String,
        title: String,
    ) {
        val ev = parseDecisionRequiredEvent(hostKey, hostName, params, agent, title, System.currentTimeMillis()) ?: return
        dispatch(ev, resolvedProfileId = profileId, resolvedRelayHostId = hostKey.takeIf { it != profileId }.orEmpty(), hostKey = hostKey, hostLabel = hostName)
    }

    fun onLocalDecisionResolved(hostKey: String, decisionId: String, threadId: String = "") {
        val cleanDec = decisionId.trim()
        if (cleanDec.isBlank()) return
        cancelDecision(hostKey, threadId.trim(), cleanDec)
    }

    fun onLocalTurnCompleted(
        profileId: String,
        hostKey: String,
        hostName: String,
        params: JSONObject,
        agent: String,
        title: String,
    ) {
        val ev = parseTurnCompletedEvent(hostKey, hostName, params, agent, title, System.currentTimeMillis()) ?: return
        dispatch(ev, resolvedProfileId = profileId, resolvedRelayHostId = hostKey.takeIf { it != profileId }.orEmpty(), hostKey = hostKey, hostLabel = hostName)
    }

    fun onLocalTurnError(
        profileId: String,
        hostKey: String,
        hostName: String,
        params: JSONObject,
        agent: String,
        title: String,
    ) {
        val ev = parseTurnFailedErrorEvent(hostKey, hostName, params, agent, title, System.currentTimeMillis()) ?: return
        dispatch(ev, resolvedProfileId = profileId, resolvedRelayHostId = hostKey.takeIf { it != profileId }.orEmpty(), hostKey = hostKey, hostLabel = hostName)
    }

    fun onRemotePushEvent(ev: PushNotificationEvent) {
        val resolvedProfileId = app.connections.resolveHostProfileId("", ev.hostId)
        val hostKey = ev.hostId.ifBlank { resolvedProfileId }
        val hostLabel = app.connections.hostDisplayName(resolvedProfileId, ev.hostId, ev.hostName)
        if (ev.kind == PUSH_KIND_DECISION_RESOLVED) {
            cancelDecision(hostKey, ev.threadId, ev.decisionId)
            return
        }
        if (ev.kind == PUSH_KIND_TURN_COMPLETED || ev.kind == PUSH_KIND_TURN_FAILED) {
            cancelTurnDecisions(hostKey, ev.threadId, ev.turnId)
        }
        dispatch(ev, resolvedProfileId = resolvedProfileId, resolvedRelayHostId = ev.hostId, hostKey = hostKey, hostLabel = hostLabel)
    }

    fun cancelTurnDecisions(hostKey: String, threadId: String, turnId: String) {
        if (threadId.isBlank()) return
        val threadKey = "$hostKey|$threadId"
        val toCancel = mutableListOf<ActiveDecisionAlert>()
        synchronized(activeLock) {
            val list = activeDecisionsByThread[threadKey] ?: return
            val iter = list.iterator()
            while (iter.hasNext()) {
                val item = iter.next()
                if (turnId.isBlank() || item.turnId.isBlank() || item.turnId == turnId) {
                    toCancel += item
                    iter.remove()
                    activeDecisionsByHostDec.remove("$hostKey|${item.decisionId}")
                }
            }
            if (list.isEmpty()) activeDecisionsByThread.remove(threadKey)
        }
        toCancel.forEach {
            dedup.markResolved(it.dedupKey)
            manager.cancel(it.tag, it.id)
        }
    }

    fun cancelThreadNotifications(hostKey: String, threadId: String) {
        if (threadId.isBlank()) return
        cancelTurnDecisions(hostKey, threadId, "")
        val turnTagPair = synchronized(activeLock) { activeTurnAlertsByThread.remove("$hostKey|$threadId") }
        if (turnTagPair != null) {
            manager.cancel(turnTagPair.first, turnTagPair.second)
        } else {
            val tag = "modex:turn:$hostKey:$threadId"
            manager.cancel(tag, notificationIdForTag(tag))
        }
    }

    private fun cancelDecision(hostKey: String, threadId: String, decisionId: String) {
        val tracked = synchronized(activeLock) {
            activeDecisionsByHostDec.remove("$hostKey|$decisionId")?.also { item ->
                val prefix = "$hostKey|"
                activeDecisionsByThread.entries.removeIf { entry ->
                    if (!entry.key.startsWith(prefix)) false
                    else {
                        entry.value.removeIf { it.decisionId == decisionId }
                        entry.value.isEmpty()
                    }
                }
            }
        }
        val keyToMark = tracked?.dedupKey ?: if (threadId.isNotBlank()) "dec:$hostKey:$threadId:$decisionId" else ""
        if (keyToMark.isNotBlank()) dedup.markResolved(keyToMark)
        if (tracked != null) {
            manager.cancel(tracked.tag, tracked.id)
        } else if (threadId.isNotBlank()) {
            val tag = "modex:dec:$hostKey:$threadId:$decisionId"
            manager.cancel(tag, notificationIdForTag(tag))
        }
    }

    private fun dispatch(
        ev: PushNotificationEvent,
        resolvedProfileId: String,
        resolvedRelayHostId: String,
        hostKey: String,
        hostLabel: String,
    ) {
        val currentPrefs = prefs
        val isDecision = ev.kind == PUSH_KIND_DECISION_REQUIRED
        if (isDecision && !currentPrefs.actionRequired) return
        if (!isDecision && !currentPrefs.turnUpdates) return

        val key = canonicalDedupKey(hostKey, ev)
        if (!dedup.shouldAlert(key)) return

        if (shouldSuppressNotification(
                app.foregroundActivityResumed,
                app.currentForegroundHostId,
                app.currentForegroundThreadId,
                resolvedProfileId,
                ev.threadId,
            )
        ) {
            return
        }
        if (!canPostNotifications()) return
        ensureChannels()

        val tag = if (isDecision) "modex:dec:$hostKey:${ev.threadId}:${ev.decisionId}" else "modex:turn:$hostKey:${ev.threadId}"
        val notifyId = notificationIdForTag(tag)
        val intentKey = "$resolvedProfileId|$resolvedRelayHostId|${ev.threadId}"
        val openIntent = Intent(app, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
            putExtra(EXTRA_NOTIFY_HOST_ID, resolvedProfileId)
            putExtra(EXTRA_NOTIFY_RELAY_HOST_ID, resolvedRelayHostId)
            putExtra(EXTRA_NOTIFY_THREAD_ID, ev.threadId)
        }
        val pendingOpen = PendingIntent.getActivity(
            app,
            notificationIdForTag("intent:$intentKey"),
            openIntent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )

        val channel = if (isDecision) ACTION_REQUIRED_CHANNEL_ID else TURN_UPDATES_CHANNEL_ID
        val (heading, body) = formatNotificationContent(ev, hostLabel, hideTitle = false)
        val builder = NotificationCompat.Builder(app, channel)
            .setSmallIcon(android.R.drawable.stat_notify_chat)
            .setContentTitle(heading)
            .setContentText(body)
            .setAutoCancel(true)
            .setContentIntent(pendingOpen)
            .setWhen(if (ev.timestampMs > 0) ev.timestampMs else System.currentTimeMillis())
            .setPriority(if (isDecision) NotificationCompat.PRIORITY_HIGH else NotificationCompat.PRIORITY_DEFAULT)
            .setCategory(if (isDecision) NotificationCompat.CATEGORY_MESSAGE else NotificationCompat.CATEGORY_STATUS)

        if (currentPrefs.hideTitlesOnLockScreen) {
            val (pubHeading, pubBody) = formatNotificationContent(ev, hostLabel, hideTitle = true)
            val publicVersion: Notification = NotificationCompat.Builder(app, channel)
                .setSmallIcon(android.R.drawable.stat_notify_chat)
                .setContentTitle(pubHeading)
                .setContentText(pubBody)
                .setAutoCancel(true)
                .build()
            builder.setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            builder.setPublicVersion(publicVersion)
        }

        if (isDecision) {
            val tracked = ActiveDecisionAlert(tag, notifyId, key, ev.turnId, ev.decisionId)
            synchronized(activeLock) {
                activeDecisionsByHostDec["$hostKey|${ev.decisionId}"] = tracked
                activeDecisionsByThread.getOrPut("$hostKey|${ev.threadId}") { mutableListOf() }.add(tracked)
            }
        } else {
            synchronized(activeLock) {
                activeTurnAlertsByThread["$hostKey|${ev.threadId}"] = tag to notifyId
            }
        }

        try {
            if (Build.VERSION.SDK_INT < 33 ||
                app.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED
            ) {
                manager.notify(tag, notifyId, builder.build())
            }
        } catch (_: SecurityException) {
        }
    }
}
