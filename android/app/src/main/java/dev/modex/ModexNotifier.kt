package dev.modex

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.media.AudioAttributes
import android.media.MediaPlayer
import android.net.Uri
import androidx.core.content.edit
import androidx.core.net.toUri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.OpenableColumns
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.toArgb
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.app.RemoteInput
import androidx.core.content.FileProvider
import org.json.JSONObject
import java.io.File
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicLong

internal const val LEGACY_ACTION_REQUIRED_CHANNEL_ID = "modex_action_required"
internal const val ACTION_REQUIRED_CHANNEL_ID = "modex_action_required_v2"
internal const val MAX_TRACKED_ACTIVE_ALERTS = 256
internal const val DEDUP_MAX_ENTRIES = 256
internal const val DEDUP_TTL_MS = 24L * 60L * 60L * 1000L
internal const val DEDUP_FUTURE_SKEW_MS = 60_000L
internal const val PREF_DEDUP_CACHE = "dedup_cache_v1"
internal const val TURN_DEDUP_WINDOW_MS = 15_000L
internal const val LEGACY_TURN_UPDATES_CHANNEL_ID = "modex_turn_updates"
internal const val LEGACY_TURN_UPDATES_V2_CHANNEL_ID = "modex_turn_updates_v2"
internal const val TURN_UPDATES_CHANNEL_ID = "modex_turn_updates_v3"
internal const val CONNECTION_NOTIFICATION_GROUP = "modex_connection_service"

internal fun alertNotificationGroupKey(tag: String): String {
    val normalized = tag.trim()
    return if (normalized.isNotEmpty()) "modex_alert:$normalized" else "modex_alert:default"
}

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
    val inAppBanners: Boolean = true,
    val sound: Boolean = true,
    val customSoundPath: String = "",
    val customSoundName: String = "",
    val soundChannelVersion: Int = 0,
)

internal fun actionChannelIdForVersion(version: Int): String =
    if (version <= 0) ACTION_REQUIRED_CHANNEL_ID else "${ACTION_REQUIRED_CHANNEL_ID}_c$version"

internal fun turnChannelIdForVersion(version: Int): String =
    if (version <= 0) TURN_UPDATES_CHANNEL_ID else "${TURN_UPDATES_CHANNEL_ID}_c$version"

internal enum class NotificationDelivery {
    SUPPRESS,
    IN_APP_BANNER,
    SYSTEM_HEADS_UP,
}

internal fun resolveNotificationDelivery(
    isActivityResumed: Boolean,
    foregroundHostId: String,
    foregroundThreadId: String,
    targetHostId: String,
    targetThreadId: String,
    inAppBannersEnabled: Boolean,
    suppressIfForeground: Boolean = false,
    sameHostAlias: Boolean = false,
): NotificationDelivery {
    if (suppressIfForeground || shouldSuppressNotification(isActivityResumed, foregroundHostId, foregroundThreadId, targetHostId, targetThreadId, sameHostAlias)) {
        return NotificationDelivery.SUPPRESS
    }
    return if (isActivityResumed && inAppBannersEnabled) {
        NotificationDelivery.IN_APP_BANNER
    } else {
        NotificationDelivery.SYSTEM_HEADS_UP
    }
}

internal fun orchestratorRunNavThreadId(runId: String): String {
    val clean = runId.trim()
    return if (clean.isBlank()) "" else "orch:$clean"
}

internal fun orchestratorRunNotificationTag(hostKey: String, runId: String): String =
    "modex:orch:$hostKey:${runId.trim()}"

internal fun orchestratorRunAlertKey(
    hostKey: String,
    runId: String,
    status: String,
    alertSeq: Long = 0L,
): String {
    val suffix = if (alertSeq > 0L) "|$alertSeq" else ""
    return "orch|$hostKey|$runId|$status$suffix"
}

internal fun threadNotificationTagToCancel(hostKey: String, threadId: String): String {
    val clean = threadId.trim()
    return if (clean.startsWith("orch:")) {
        orchestratorRunNotificationTag(hostKey, clean.removePrefix("orch:"))
    } else {
        "modex:turn:$hostKey:$clean"
    }
}

internal class InAppBannerQueue(private val maxQueued: Int = 4) {
    private val items = ArrayDeque<InAppNotification>()

    val current: InAppNotification?
        get() = items.firstOrNull()

    fun enqueue(item: InAppNotification): InAppNotification? {
        if (!item.isTest) {
            items.removeAll { existing ->
                !existing.isTest &&
                    existing.threadId == item.threadId &&
                    existing.kind == item.kind &&
                    existing.decisionId == item.decisionId &&
                    (existing.hostKey == item.hostKey || item.threadId.isNotBlank())
            }
        }
        items.addLast(item)
        while (items.size > maxQueued) {
            items.removeFirst()
        }
        return current
    }

    fun dismiss(id: Long): InAppNotification? {
        items.removeAll { it.id == id }
        return current
    }

    fun dismissForThread(hostKey: String, threadId: String, anyHostAlias: Boolean = false): InAppNotification? {
        if (threadId.isBlank()) return current
        items.removeAll {
            !it.isTest &&
                (anyHostAlias || it.hostKey == hostKey) &&
                (it.threadId == threadId || (it.trackingThreadId.isNotBlank() && it.trackingThreadId == threadId))
        }
        return current
    }

    fun dismissForDecision(hostKey: String, decisionId: String, anyHostAlias: Boolean = false): InAppNotification? {
        if (decisionId.isBlank()) return current
        items.removeAll { !it.isTest && (anyHostAlias || it.hostKey == hostKey) && it.decisionId == decisionId }
        return current
    }

    fun dismissDecisionsForTurn(hostKey: String, threadId: String, turnId: String): InAppNotification? {
        if (threadId.isBlank()) return current
        items.removeAll { item ->
            !item.isTest &&
                item.kind == PUSH_KIND_DECISION_REQUIRED &&
                item.hostKey == hostKey &&
                (item.threadId == threadId || (item.trackingThreadId.isNotBlank() && item.trackingThreadId == threadId)) &&
                (turnId.isBlank() || item.turnId.isBlank() || item.turnId == turnId)
        }
        return current
    }

    fun dismissForHost(hostKey: String): InAppNotification? {
        if (hostKey.isBlank()) return current
        items.removeAll { !it.isTest && it.hostKey == hostKey }
        return current
    }

    fun clear(): InAppNotification? {
        items.clear()
        return null
    }
}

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

internal class NotificationDeduplicator(
    private val maxEntries: Int = DEDUP_MAX_ENTRIES,
    private val ttlMs: Long = DEDUP_TTL_MS,
    private val onPersist: ((snapshotJson: String) -> Unit)? = null,
) {
    private data class RecentTurnAlert(val receiptMs: Long, val turnId: String)

    private val seen = LinkedHashMap<String, Long>()
    private val resolvedTombstones = LinkedHashMap<String, Long>()
    private val recentTurnByKindThread = LinkedHashMap<String, RecentTurnAlert>()

    fun loadSnapshot(rawJson: String?, nowMs: Long = System.currentTimeMillis()) {
        if (rawJson.isNullOrBlank()) return
        synchronized(this) {
            runCatching {
                val root = JSONObject(rawJson)
                root.optJSONObject("seen")?.let { obj ->
                    obj.keys().forEach { key ->
                        val ts = obj.optLong(key, 0L)
                        if (key.isNotBlank() && isFresh(ts, nowMs)) {
                            seen[key] = ts
                        }
                    }
                }
                root.optJSONObject("resolved")?.let { obj ->
                    obj.keys().forEach { key ->
                        val ts = obj.optLong(key, 0L)
                        if (key.isNotBlank() && isFresh(ts, nowMs)) {
                            resolvedTombstones[key] = ts
                            seen.putIfAbsent(key, ts)
                        }
                    }
                }
                trimMap(seen)
                trimMap(resolvedTombstones)
            }
        }
    }

    fun exportSnapshot(nowMs: Long = System.currentTimeMillis()): String = synchronized(this) {
        pruneExpiredLocked(nowMs)
        exportSnapshotLocked()
    }

    private fun exportSnapshotLocked(): String {
        val seenJson = JSONObject()
        seen.forEach { (k, ts) -> seenJson.put(k, ts) }
        val resolvedJson = JSONObject()
        resolvedTombstones.forEach { (k, ts) -> resolvedJson.put(k, ts) }
        return JSONObject()
            .put("seen", seenJson)
            .put("resolved", resolvedJson)
            .toString()
    }

    private fun persistSnapshot(snapshot: String?) {
        if (snapshot != null) onPersist?.invoke(snapshot)
    }

    private fun isFresh(ts: Long, nowMs: Long): Boolean =
        ts > 0L && (nowMs - ts) in -DEDUP_FUTURE_SKEW_MS..ttlMs

    private fun pruneExpiredLocked(nowMs: Long) {
        seen.entries.removeIf { !isFresh(it.value, nowMs) }
        resolvedTombstones.entries.removeIf { !isFresh(it.value, nowMs) }
        recentTurnByKindThread.entries.removeIf { (nowMs - it.value.receiptMs) !in 0L..TURN_DEDUP_WINDOW_MS }
    }

    private fun recordSeenLocked(key: String, nowMs: Long) {
        if (key.isBlank()) return
        seen.remove(key)
        seen[key] = nowMs
        trimMap(seen)
    }

    fun shouldAlert(key: String, nowMs: Long = System.currentTimeMillis()): Boolean {
        val snapshot: String?
        val alert = synchronized(this) {
            pruneExpiredLocked(nowMs)
            if (key.isBlank() || key in resolvedTombstones || key in seen) {
                snapshot = null
                false
            } else {
                recordSeenLocked(key, nowMs)
                snapshot = if (onPersist != null) exportSnapshotLocked() else null
                true
            }
        }
        persistSnapshot(snapshot)
        return alert
    }

    fun recordSeen(key: String, nowMs: Long = System.currentTimeMillis()) {
        val snapshot = synchronized(this) {
            pruneExpiredLocked(nowMs)
            if (key.isBlank()) return
            recordSeenLocked(key, nowMs)
            if (onPersist != null) exportSnapshotLocked() else null
        }
        persistSnapshot(snapshot)
    }

    fun recordSeenEvent(
        hostKey: String,
        ev: PushNotificationEvent,
        nowMs: Long = System.currentTimeMillis(),
    ) {
        val snapshot = synchronized(this) {
            pruneExpiredLocked(nowMs)
            val key = canonicalDedupKey(hostKey, ev)
            if (key.isBlank()) return
            recordSeenLocked(key, nowMs)
            if (ev.kind == PUSH_KIND_DECISION_REQUIRED && ev.threadId.isNotBlank() && ev.decisionId.isNotBlank()) {
                recordSeenLocked("dec-any:${ev.threadId}:${ev.decisionId}", nowMs)
            } else if (ev.kind != PUSH_KIND_DECISION_REQUIRED && ev.threadId.isNotBlank() && ev.turnId.isNotBlank()) {
                recordSeenLocked("turn-any:${ev.kind}:${ev.threadId}:${ev.turnId}", nowMs)
            }
            if (onPersist != null) exportSnapshotLocked() else null
        }
        persistSnapshot(snapshot)
    }

    fun shouldAlertEvent(
        hostKey: String,
        ev: PushNotificationEvent,
        nowMs: Long = System.currentTimeMillis(),
    ): Boolean {
        val snapshot: String?
        val alert = synchronized(this) {
            pruneExpiredLocked(nowMs)
            val key = canonicalDedupKey(hostKey, ev)
            if (key.isBlank() || key in resolvedTombstones || key in seen) {
                snapshot = null
                false
            } else if (ev.kind == PUSH_KIND_DECISION_REQUIRED) {
                val anyDecKey = if (ev.threadId.isNotBlank() && ev.decisionId.isNotBlank()) {
                    "dec-any:${ev.threadId}:${ev.decisionId}"
                } else ""
                if (anyDecKey.isNotEmpty() && (anyDecKey in resolvedTombstones || anyDecKey in seen)) {
                    snapshot = null
                    false
                } else {
                    recordSeenLocked(key, nowMs)
                    if (anyDecKey.isNotEmpty()) recordSeenLocked(anyDecKey, nowMs)
                    snapshot = if (onPersist != null) exportSnapshotLocked() else null
                    true
                }
            } else {
                val turnSlot = if (ev.threadId.isNotBlank()) "${ev.kind}:${ev.threadId}" else ""
                val anyTurnKey = if (ev.threadId.isNotBlank() && ev.turnId.isNotBlank()) {
                    "turn-any:${ev.kind}:${ev.threadId}:${ev.turnId}"
                } else ""
                if (anyTurnKey.isNotEmpty() && (anyTurnKey in resolvedTombstones || anyTurnKey in seen)) {
                    snapshot = null
                    false
                } else {
                    val suppressedByRecent = if (turnSlot.isNotEmpty()) {
                        val prev = recentTurnByKindThread[turnSlot]
                        prev != null &&
                            nowMs - prev.receiptMs in 0L..TURN_DEDUP_WINDOW_MS &&
                            (ev.turnId.isBlank() || prev.turnId.isBlank() || ev.turnId == prev.turnId)
                    } else false
                    recordSeenLocked(key, nowMs)
                    if (anyTurnKey.isNotEmpty()) recordSeenLocked(anyTurnKey, nowMs)
                    if (suppressedByRecent) {
                        snapshot = if (onPersist != null) exportSnapshotLocked() else null
                        false
                    } else {
                        if (turnSlot.isNotEmpty()) {
                            recentTurnByKindThread.remove(turnSlot)
                            recentTurnByKindThread[turnSlot] = RecentTurnAlert(nowMs, ev.turnId)
                            while (recentTurnByKindThread.size > maxEntries) {
                                val first = recentTurnByKindThread.entries.iterator()
                                if (!first.hasNext()) break
                                first.next()
                                first.remove()
                            }
                        }
                        snapshot = if (onPersist != null) exportSnapshotLocked() else null
                        true
                    }
                }
            }
        }
        persistSnapshot(snapshot)
        return alert
    }

    fun markResolved(key: String, nowMs: Long = System.currentTimeMillis()) {
        val snapshot = synchronized(this) {
            pruneExpiredLocked(nowMs)
            if (key.isBlank()) return
            recordSeenLocked(key, nowMs)
            resolvedTombstones.remove(key)
            resolvedTombstones[key] = nowMs
            trimMap(resolvedTombstones)
            if (onPersist != null) exportSnapshotLocked() else null
        }
        persistSnapshot(snapshot)
    }

    fun markDecisionResolved(
        hostKey: String,
        threadId: String,
        decisionId: String,
        nowMs: Long = System.currentTimeMillis(),
        extraKey: String = "",
    ) {
        val snapshot = synchronized(this) {
            pruneExpiredLocked(nowMs)
            var changed = false
            if (hostKey.isNotBlank() && threadId.isNotBlank() && decisionId.isNotBlank()) {
                val key = "dec:$hostKey:$threadId:$decisionId"
                recordSeenLocked(key, nowMs)
                resolvedTombstones.remove(key)
                resolvedTombstones[key] = nowMs
                changed = true
            }
            if (threadId.isNotBlank() && decisionId.isNotBlank()) {
                val key = "dec-any:$threadId:$decisionId"
                recordSeenLocked(key, nowMs)
                resolvedTombstones.remove(key)
                resolvedTombstones[key] = nowMs
                changed = true
            }
            if (extraKey.isNotBlank()) {
                recordSeenLocked(extraKey, nowMs)
                resolvedTombstones.remove(extraKey)
                resolvedTombstones[extraKey] = nowMs
                changed = true
            }
            if (!changed) return
            trimMap(resolvedTombstones)
            if (onPersist != null) exportSnapshotLocked() else null
        }
        persistSnapshot(snapshot)
    }

    private fun trimMap(target: LinkedHashMap<String, Long>) {
        while (target.size > maxEntries) {
            val first = target.entries.iterator()
            if (!first.hasNext()) break
            first.next()
            first.remove()
        }
    }
}

private val uuidPattern = Regex("[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}")

internal fun isGloballyUniqueThreadId(threadId: String): Boolean {
    val clean = threadId.trim()
    if (clean.length < 16) return false
    if (uuidPattern.containsMatchIn(clean)) return true
    return (clean.startsWith("agy:") || clean.startsWith("cc:") || clean.startsWith("oc:")) &&
        clean.substringAfter(':').length >= 12
}

internal fun shouldSuppressNotification(
    isActivityResumed: Boolean,
    foregroundHostId: String,
    foregroundThreadId: String,
    targetHostId: String,
    targetThreadId: String,
    sameHostAlias: Boolean = false,
): Boolean = isActivityResumed &&
    foregroundHostId.isNotBlank() &&
    foregroundThreadId.isNotBlank() &&
    foregroundThreadId == targetThreadId &&
    (sameHostAlias || targetHostId.isBlank() || foregroundHostId == targetHostId || isGloballyUniqueThreadId(targetThreadId))

internal fun notificationIdForTag(tag: String): Int =
    1000 + ((tag.hashCode() and 0x7fffffff) % 1_000_000)

internal fun formatNotificationContent(
    ev: PushNotificationEvent,
    hostLabel: String,
    hideTitle: Boolean,
    lang: ResolvedLanguage = ModexI18n.current(),
    notifCtx: NotificationContextMeta = NotificationContextMeta(),
    decParams: JSONObject? = null,
): Pair<String, String> {
    val agentLabel = formatRuntimeLabel(ev.agent)
    val heading = when (ev.kind) {
        PUSH_KIND_DECISION_REQUIRED -> if (ev.decisionKind == "question") {
            trNow("$agentLabel needs an answer", "$agentLabel cần câu trả lời", lang)
        } else {
            trNow("$agentLabel needs approval", "$agentLabel cần duyệt", lang)
        }
        PUSH_KIND_TURN_FAILED -> trNow("$agentLabel turn failed", "$agentLabel gặp lỗi", lang)
        else -> when {
            notifCtx.pendingPlan != null -> trNow("$agentLabel proposed a plan", "$agentLabel đề xuất kế hoạch", lang)
            notifCtx.queuedQuestions.isNotEmpty() -> trNow("$agentLabel has a question", "$agentLabel có câu hỏi", lang)
            else -> trNow("$agentLabel finished", "$agentLabel đã chạy xong", lang)
        }
    }
    val cleanHost = sanitizePushTitle(hostLabel.ifBlank { ev.hostName }, 40)
    val cleanTitle = if (hideTitle) "" else sanitizePushTitle(ev.title, 80)
    val metaLine = listOf(cleanHost, cleanTitle).filter { it.isNotBlank() }.joinToString(" · ")
        .ifBlank { trNow("Tap to open in Modex", "Chạm để mở trong Modex", lang) }
    val detail = if (hideTitle) "" else notificationBodyDetail(ev, decParams, notifCtx, lang)
    val body = if (detail.isNotBlank() && detail != cleanTitle) "$metaLine\n$detail" else metaLine
    return heading to body
}

internal fun notificationTargetFromIntent(intent: Intent?): NotificationTarget? {
    val threadId = intent?.getStringExtra(EXTRA_NOTIFY_THREAD_ID).orEmpty().trim()
    val hostId = intent?.getStringExtra(EXTRA_NOTIFY_HOST_ID).orEmpty().trim()
    val relayHostId = intent?.getStringExtra(EXTRA_NOTIFY_RELAY_HOST_ID).orEmpty().trim()
    if (threadId.isBlank() && hostId.isBlank() && relayHostId.isBlank()) return null
    return NotificationTarget(hostId, relayHostId, threadId)
}

internal fun resolveSystemNotificationAccentArgb(systemDark: Boolean, accentId: String): Int {
    parseHexColor(accentId)?.let { return it.toArgb() }
    val preset = accentPresetById(accentId)
    return (if (systemDark) preset.darkColor else preset.lightColor).toArgb()
}

internal fun systemNotificationAccentArgb(context: Context, accentId: String): Int = runCatching {
    val systemDark = isSystemDarkConfiguration(context.resources.configuration)
    resolveSystemNotificationAccentArgb(systemDark, accentId)
}.getOrDefault(
    if (isSystemDarkConfiguration(context.resources.configuration)) CatppuccinMochaPalette.accent.toArgb()
    else 0xFF1E66F5.toInt(),
)

internal class ModexNotifier(private val app: ModexApplication) {
    private val store = app.getSharedPreferences("modex-notifications", Context.MODE_PRIVATE)
    private val manager by lazy { NotificationManagerCompat.from(app) }
    private val mainHandler by lazy { Handler(Looper.getMainLooper()) }
    private val dedup = NotificationDeduplicator(
        onPersist = { snapshot -> store.edit { putString(PREF_DEDUP_CACHE, snapshot) } },
    )

    init {
        dedup.loadSnapshot(store.getString(PREF_DEDUP_CACHE, null))
    }
    private val activeLock = Any()
    private val bannerSeq = AtomicLong(1L)
    private val actionReqSeq = AtomicInteger(10_000)
    private val bannerQueue = InAppBannerQueue()
    private val actionStore = PendingNotificationActionStore()
    private val soundPlayer by lazy { ModexSoundPlayer(app) }

    private data class ActiveDecisionAlert(
        val tag: String,
        val id: Int,
        val dedupKey: String,
        val turnId: String,
        val decisionId: String,
    )

    private val activeDecisionsByHostDec = LinkedHashMap<String, ActiveDecisionAlert>()
    private val activeDecisionsByThread = LinkedHashMap<String, MutableList<ActiveDecisionAlert>>()
    private val activeTurnAlertsByThread = LinkedHashMap<String, Pair<String, Int>>()

    private fun trimAlertTrackingMapsLocked() {
        while (activeDecisionsByHostDec.size > MAX_TRACKED_ACTIVE_ALERTS) {
            val oldest = activeDecisionsByHostDec.entries.iterator()
            if (!oldest.hasNext()) break
            val entry = oldest.next()
            oldest.remove()
            val prefix = entry.key.substringBefore('|') + "|"
            val removedId = entry.value.decisionId
            activeDecisionsByThread.entries.removeIf { threadEntry ->
                if (!threadEntry.key.startsWith(prefix)) false
                else {
                    threadEntry.value.removeIf { it.decisionId == removedId }
                    threadEntry.value.isEmpty()
                }
            }
        }
        while (activeDecisionsByThread.size > MAX_TRACKED_ACTIVE_ALERTS) {
            val oldest = activeDecisionsByThread.entries.iterator()
            if (!oldest.hasNext()) break
            val entry = oldest.next()
            oldest.remove()
            val hostKey = entry.key.substringBefore('|')
            entry.value.forEach { activeDecisionsByHostDec.remove("$hostKey|${it.decisionId}") }
        }
        while (activeTurnAlertsByThread.size > MAX_TRACKED_ACTIVE_ALERTS) {
            val oldest = activeTurnAlertsByThread.entries.iterator()
            if (!oldest.hasNext()) break
            oldest.next()
            oldest.remove()
        }
    }

    var prefs by mutableStateOf(loadPrefs()); private set
    var activeInAppBanner by mutableStateOf<InAppNotification?>(null); private set

    private fun activeNotificationAccentArgb(): Int =
        systemNotificationAccentArgb(app, app.appPrefs.accentId)

    private fun publishCurrentBanner() {
        val syncToMain = {
            activeInAppBanner = synchronized(activeLock) { bannerQueue.current }
        }
        if (Looper.myLooper() == Looper.getMainLooper()) {
            syncToMain()
        } else {
            mainHandler.post(syncToMain)
        }
    }

    private fun loadPrefs(): NotificationPrefs = NotificationPrefs(
        actionRequired = store.getBoolean("action_required", true),
        turnUpdates = store.getBoolean("turn_updates", true),
        hideTitlesOnLockScreen = store.getBoolean("hide_titles_lock", false),
        inAppBanners = store.getBoolean("in_app_banners", true),
        sound = store.getBoolean("sound", true),
        customSoundPath = store.getString("custom_sound_path", "").orEmpty(),
        customSoundName = store.getString("custom_sound_name", "").orEmpty(),
        soundChannelVersion = store.getInt("sound_channel_version", 0).coerceAtLeast(0),
    )

    fun updatePrefs(next: NotificationPrefs) {
        prefs = next
        store.edit {
            putBoolean("action_required", next.actionRequired)
            putBoolean("turn_updates", next.turnUpdates)
            putBoolean("hide_titles_lock", next.hideTitlesOnLockScreen)
            putBoolean("in_app_banners", next.inAppBanners)
            putBoolean("sound", next.sound)
            putString("custom_sound_path", next.customSoundPath)
            putString("custom_sound_name", next.customSoundName)
            putInt("sound_channel_version", next.soundChannelVersion.coerceAtLeast(0))
        }
    }

    private fun notificationSoundsDir(): File = File(app.filesDir, "notification-sounds")

    internal fun activeActionChannelId(): String = actionChannelIdForVersion(prefs.soundChannelVersion)

    internal fun activeTurnChannelId(): String = turnChannelIdForVersion(prefs.soundChannelVersion)

    internal fun activeCustomSoundFile(): File? {
        val rawPath = prefs.customSoundPath.trim()
        if (rawPath.isBlank()) return null
        val soundsDir = notificationSoundsDir()
        val candidate = File(rawPath)
        return runCatching {
            val dirCanon = soundsDir.canonicalFile
            val fileCanon = candidate.canonicalFile
            val insideDir = fileCanon.parentFile == dirCanon
            if (insideDir && fileCanon.isFile && fileCanon.canRead() && fileCanon.length() in 1..MAX_CUSTOM_SOUND_BYTES) {
                fileCanon
            } else {
                null
            }
        }.getOrNull()
    }

    fun previewAlertSound() {
        soundPlayer.previewSound(activeCustomSoundFile())
    }

    internal data class PreparedCustomSound(
        val tempFile: File,
        val ext: String,
        val displayName: String,
    )

    fun prepareCustomSound(uri: Uri): Result<PreparedCustomSound> = runCatching {
        val resolver = app.contentResolver
        var displayName: String? = null
        runCatching {
            resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
                if (cursor.moveToFirst()) {
                    val idx = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                    if (idx >= 0) displayName = cursor.getString(idx)
                }
            }
        }
        val mimeType = runCatching { resolver.getType(uri) }.getOrNull()
        val ext = extractCustomSoundExtension(displayName, mimeType)
            ?: error("Unsupported audio format")
        val cleanName = sanitizeCustomSoundName(displayName, ext)

        val soundsDir = notificationSoundsDir()
        if (!soundsDir.exists() && !soundsDir.mkdirs()) {
            error("Could not create notification sounds directory")
        }
        val tmpFile = File(soundsDir, "import-${System.currentTimeMillis()}.tmp")
        try {
            val input = resolver.openInputStream(uri) ?: error("Unable to open selected audio file")
            var totalBytes = 0L
            input.use { src ->
                tmpFile.outputStream().use { dst ->
                    val buf = ByteArray(16 * 1024)
                    while (true) {
                        val read = src.read(buf)
                        if (read <= 0) break
                        totalBytes += read
                        if (totalBytes > MAX_CUSTOM_SOUND_BYTES) {
                            error("Audio file exceeds 10 MB limit")
                        }
                        dst.write(buf, 0, read)
                    }
                }
            }
            if (totalBytes <= 0L) {
                error("Selected audio file is empty")
            }

            // Verify Android MediaPlayer can actually decode this audio before committing.
            val probe = MediaPlayer()
            try {
                probe.setDataSource(tmpFile.absolutePath)
                probe.prepare()
            } finally {
                runCatching { probe.release() }
            }
            PreparedCustomSound(tempFile = tmpFile, ext = ext, displayName = cleanName)
        } catch (t: Throwable) {
            runCatching { tmpFile.delete() }
            throw t
        }
    }

    /** Commits a prepared custom sound on the main thread so Compose state stays main-thread confined. */
    fun commitCustomSound(prepared: PreparedCustomSound): Result<String> = runCatching {
        val soundsDir = notificationSoundsDir()
        val prevActionChannel = activeActionChannelId()
        val prevTurnChannel = activeTurnChannelId()
        val nextVersion = prefs.soundChannelVersion.coerceAtLeast(0) + 1
        val finalFile = File(soundsDir, "custom_${nextVersion}.${prepared.ext}")
        try {
            if (!prepared.tempFile.renameTo(finalFile)) {
                prepared.tempFile.copyTo(finalFile, overwrite = true)
                prepared.tempFile.delete()
            }
        } catch (t: Throwable) {
            runCatching { prepared.tempFile.delete() }
            throw t
        }
        soundsDir.listFiles()?.forEach { f ->
            if (f.name.startsWith("custom_") && f.canonicalPath != finalFile.canonicalPath) {
                runCatching { f.delete() }
            }
        }

        val sys = app.getSystemService(NotificationManager::class.java)
        if (sys != null) {
            runCatching { sys.deleteNotificationChannel(prevActionChannel) }
            runCatching { sys.deleteNotificationChannel(prevTurnChannel) }
        }
        updatePrefs(
            prefs.copy(
                customSoundPath = finalFile.absolutePath,
                customSoundName = prepared.displayName,
                soundChannelVersion = nextVersion,
            ),
        )
        ensureChannels()
        prepared.displayName
    }

    fun resetCustomSound() {
        val prevActionChannel = activeActionChannelId()
        val prevTurnChannel = activeTurnChannelId()
        val nextVersion = prefs.soundChannelVersion.coerceAtLeast(0) + 1
        notificationSoundsDir().listFiles()?.forEach { f ->
            if (f.name.startsWith("custom_")) {
                runCatching { f.delete() }
            }
        }
        val sys = app.getSystemService(NotificationManager::class.java)
        if (sys != null) {
            runCatching { sys.deleteNotificationChannel(prevActionChannel) }
            runCatching { sys.deleteNotificationChannel(prevTurnChannel) }
        }
        updatePrefs(
            prefs.copy(
                customSoundPath = "",
                customSoundName = "",
                soundChannelVersion = nextVersion,
            ),
        )
        ensureChannels()
    }

    fun dismissInAppBanner(id: Long) {
        synchronized(activeLock) { bannerQueue.dismiss(id) }
        publishCurrentBanner()
    }

    fun sendTestInAppNotification() {
        val lang = ModexI18n.current()
        val item = InAppNotification(
            id = bannerSeq.getAndIncrement(),
            hostKey = "test",
            profileId = "",
            relayHostId = "",
            threadId = "",
            decisionId = "",
            agent = CLAUDE_AGENT,
            kind = PUSH_KIND_TURN_COMPLETED,
            decisionKind = "",
            heading = trNow("Claude Code finished", "Claude Code đã chạy xong", lang),
            body = trNow(
                "In-app alerts are active · Swipe up to dismiss",
                "Thông báo trong ứng dụng đang bật · Vuốt lên để đóng",
                lang,
            ),
            isTest = true,
        )
        synchronized(activeLock) { bannerQueue.enqueue(item) }
        publishCurrentBanner()
        if (prefs.sound) soundPlayer.playNotify(activeCustomSoundFile())
    }

    fun sendTestSystemNotification(): Boolean {
        if (!canPostNotifications()) return false
        ensureChannels()
        val lang = ModexI18n.current()
        val tag = "modex:test:heads_up"
        val notifyId = notificationIdForTag(tag)
        val openIntent = Intent(app, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        val pendingOpen = PendingIntent.getActivity(
            app,
            notificationIdForTag("intent:test-heads-up"),
            openIntent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val heading = trNow("Modex heads-up test", "Thử thông báo nổi Modex", lang)
        val body = trNow(
            "Tap a quick pill or use Reply right below to test OS controls.",
            "Bấm thử nút chọn nhanh hoặc ô Trả lời ngay bên dưới để kiểm tra thao tác OS.",
            lang,
        )
        val turnChannelId = activeTurnChannelId()
        val builder = NotificationCompat.Builder(app, turnChannelId)
            .setSmallIcon(R.drawable.ic_stat_modex)
            .setColor(activeNotificationAccentArgb())
            .setContentTitle(heading)
            .setContentText(body)
            .setStyle(NotificationCompat.BigTextStyle().bigText(body))
            .setAutoCancel(true)
            .setContentIntent(pendingOpen)
            .setDefaults(NotificationCompat.DEFAULT_VIBRATE or NotificationCompat.DEFAULT_LIGHTS)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setCategory(NotificationCompat.CATEGORY_STATUS)
            .setGroup(alertNotificationGroupKey(tag))
            .setGroupAlertBehavior(NotificationCompat.GROUP_ALERT_ALL)
            .setAllowSystemGeneratedContextualActions(false)
        val testActions = listOf(
            OsNotificationAction(
                id = "test_implement",
                label = trNow("Implement", "Thực thi", lang),
                payload = NotificationActionPayload.Test("implement"),
            ),
            OsNotificationAction(
                id = "test_reply",
                label = trNow("Reply", "Trả lời", lang),
                isReply = true,
                replyHint = trNow("Type anything to test…", "Gõ thử nội dung bất kỳ…", lang),
                payload = NotificationActionPayload.Test("reply"),
            ),
        )
        attachRegisteredActions(
            builder = builder,
            actions = testActions,
            tag = tag,
            notifyId = notifyId,
            channel = turnChannelId,
            openIntent = openIntent,
            heading = heading,
            profileId = "",
            relayHostId = "",
            hostKey = "test",
            threadId = "",
            agent = CODEX_AGENT,
            workspace = "",
            lang = lang,
            isTest = true,
        )
        return notifySafely(tag, notifyId, builder.build())
    }

    internal fun peekAction(token: String): RegisteredNotificationAction? =
        synchronized(activeLock) { actionStore.peek(token) }

    internal fun consumeAction(token: String): RegisteredNotificationAction? =
        synchronized(activeLock) { actionStore.consume(token) }

    internal fun cancelNotificationTag(tag: String, notifyId: Int) {
        synchronized(activeLock) { actionStore.purgeTag(tag) }
        manager.cancel(tag, notifyId)
    }

    internal fun updateNotificationStatus(
        tag: String,
        notifyId: Int,
        channel: String,
        openIntent: Intent?,
        heading: String,
        body: String,
        autoCancel: Boolean,
    ) {
        if (!canPostNotifications()) return
        ensureChannels()
        val resolvedOpen = openIntent ?: Intent(app, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        val pendingOpen = PendingIntent.getActivity(
            app,
            notificationIdForTag("status:$tag"),
            resolvedOpen,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val builder = NotificationCompat.Builder(app, channel)
            .setSmallIcon(R.drawable.ic_stat_modex)
            .setColor(activeNotificationAccentArgb())
            .setContentTitle(heading)
            .setContentText(body)
            .setStyle(NotificationCompat.BigTextStyle().bigText(body))
            .setOnlyAlertOnce(true)
            .setAutoCancel(autoCancel)
            .setContentIntent(pendingOpen)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setCategory(NotificationCompat.CATEGORY_STATUS)
            .setGroup(alertNotificationGroupKey(tag))
            .setGroupAlertBehavior(NotificationCompat.GROUP_ALERT_ALL)
            .setAllowSystemGeneratedContextualActions(false)
        notifySafely(tag, notifyId, builder.build())
    }

    private fun attachRegisteredActions(
        builder: NotificationCompat.Builder,
        actions: List<OsNotificationAction>,
        tag: String,
        notifyId: Int,
        channel: String,
        openIntent: Intent,
        heading: String,
        profileId: String,
        relayHostId: String,
        hostKey: String,
        threadId: String,
        agent: String,
        workspace: String,
        lang: ResolvedLanguage,
        isTest: Boolean,
    ) {
        if (actions.isEmpty()) {
            synchronized(activeLock) { actionStore.purgeTag(tag) }
            return
        }
        val entries = actions.take(3).map { osAction ->
            val token = newActionToken()
            RegisteredNotificationAction(
                token = token,
                tag = tag,
                notifyId = notifyId,
                channel = channel,
                openIntent = Intent(openIntent),
                heading = heading,
                profileId = profileId,
                relayHostId = relayHostId,
                hostKey = hostKey,
                threadId = threadId,
                agent = agent,
                workspace = workspace,
                lang = lang,
                osAction = osAction,
                isTest = isTest,
            )
        }
        synchronized(activeLock) { actionStore.register(entries) }
        entries.forEach { reg ->
            val osAction = reg.osAction
            val actionIntent = Intent(app, NotificationActionReceiver::class.java).apply {
                putExtra(EXTRA_ACTION_TOKEN, reg.token)
            }
            val flags = if (osAction.isReply) {
                PendingIntent.FLAG_MUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
            } else {
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
            }
            val pendingAction = PendingIntent.getBroadcast(
                app,
                actionReqSeq.getAndIncrement(),
                actionIntent,
                flags,
            )
            val actionBuilder = NotificationCompat.Action.Builder(0, osAction.label, pendingAction)
                .setShowsUserInterface(false)
            if (osAction.isReply) {
                val remoteInputBuilder = RemoteInput.Builder(EXTRA_REPLY_TEXT)
                    .setLabel(osAction.replyHint.ifBlank { osAction.label })
                if (osAction.replyChoices.isNotEmpty()) {
                    remoteInputBuilder.setChoices(osAction.replyChoices.map { it as CharSequence }.toTypedArray())
                }
                actionBuilder
                    .addRemoteInput(remoteInputBuilder.build())
                    .setSemanticAction(NotificationCompat.Action.SEMANTIC_ACTION_REPLY)
                    .setAllowGeneratedReplies(false)
            }
            builder.addAction(actionBuilder.build())
        }
    }

    private fun notifySafely(tag: String, notifyId: Int, notification: Notification): Boolean =
        try {
            if (Build.VERSION.SDK_INT < 33 ||
                app.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED
            ) {
                manager.notify(tag, notifyId, notification)
                true
            } else {
                false
            }
        } catch (_: SecurityException) {
            false
        }

    fun ensureChannels() {
        val sys = app.getSystemService(NotificationManager::class.java) ?: return
        val lang = ModexI18n.current()
        // Remove legacy channels so existing installs migrate cleanly to the active sound channels.
        runCatching { sys.deleteNotificationChannel(LEGACY_ACTION_REQUIRED_CHANNEL_ID) }
        runCatching { sys.deleteNotificationChannel(LEGACY_TURN_UPDATES_CHANNEL_ID) }
        runCatching { sys.deleteNotificationChannel(LEGACY_TURN_UPDATES_V2_CHANNEL_ID) }
        val customSound = activeCustomSoundFile()
        val soundUri = if (customSound != null) {
            runCatching {
                val uri = FileProvider.getUriForFile(app, "${app.packageName}.attachments", customSound)
                for (pkg in listOf("com.android.systemui", "android")) {
                    runCatching { app.grantUriPermission(pkg, uri, Intent.FLAG_GRANT_READ_URI_PERMISSION) }
                }
                uri
            }.getOrElse {
                "android.resource://${app.packageName}/${R.raw.modex_notify}".toUri()
            }
        } else {
            "android.resource://${app.packageName}/${R.raw.modex_notify}".toUri()
        }
        val soundAttrs = AudioAttributes.Builder()
            .setUsage(AudioAttributes.USAGE_NOTIFICATION)
            .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
            .build()
        sys.createNotificationChannel(
            NotificationChannel(
                activeActionChannelId(),
                trNow("Action required", "Cần phản hồi", lang),
                NotificationManager.IMPORTANCE_HIGH,
            ).apply {
                description = trNow(
                    "Approvals and questions waiting on your response",
                    "Yêu cầu duyệt lệnh và câu hỏi đang chờ bạn trả lời",
                    lang,
                )
                setSound(soundUri, soundAttrs)
                enableVibration(true)
                lockscreenVisibility = Notification.VISIBILITY_PRIVATE
            },
        )
        sys.createNotificationChannel(
            NotificationChannel(
                activeTurnChannelId(),
                trNow("Turn updates", "Cập nhật lượt chạy", lang),
                NotificationManager.IMPORTANCE_HIGH,
            ).apply {
                description = trNow(
                    "Heads-up alerts when an agent finishes or fails a run",
                    "Thông báo nổi trên màn hình khi agent chạy xong hoặc gặp lỗi",
                    lang,
                )
                setSound(soundUri, soundAttrs)
                enableVibration(true)
                lockscreenVisibility = Notification.VISIBILITY_PRIVATE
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
        navThreadId: String = "",
        navTitle: String = "",
        suppressIfForeground: Boolean = false,
        suppressReplay: Boolean = false,
    ) {
        val effectiveTitle = navTitle.trim().ifBlank { title }
        val ev = parseDecisionRequiredEvent(hostKey, hostName, params, agent, effectiveTitle, System.currentTimeMillis()) ?: return
        dispatch(
            ev = ev,
            resolvedProfileId = profileId,
            resolvedRelayHostId = hostKey.takeIf { it != profileId }.orEmpty(),
            hostKey = hostKey,
            hostLabel = hostName,
            decParams = params,
            navThreadId = navThreadId.trim(),
            suppressIfForeground = suppressIfForeground,
            suppressReplay = suppressReplay,
        )
    }

    fun recordOrchestratorRunEventSeen(
        hostKey: String,
        runId: String,
        status: String,
        alertSeq: Long = 0L,
    ) {
        val key = orchestratorRunAlertKey(hostKey = hostKey, runId = runId, status = status, alertSeq = alertSeq)
        dedup.recordSeen(key)
    }

    fun onLocalDecisionResolved(hostKey: String, decisionId: String, threadId: String = "") {
        val cleanDec = decisionId.trim()
        if (cleanDec.isBlank()) return
        cancelDecision(hostKey, threadId.trim(), cleanDec)
    }

    fun onLocalPlanResolved(hostKey: String, threadId: String) {
        val cleanThread = threadId.trim()
        if (cleanThread.isBlank()) return
        val fallbackTag = "modex:turn:$hostKey:$cleanThread"
        val resolvedTagPair = synchronized(activeLock) {
            val pair = activeTurnAlertsByThread.remove("$hostKey|$cleanThread")
            actionStore.purgeTag(pair?.first ?: fallbackTag)
            bannerQueue.dismissForThread(hostKey, cleanThread)
            pair
        }
        publishCurrentBanner()
        if (resolvedTagPair != null) {
            manager.cancel(resolvedTagPair.first, resolvedTagPair.second)
        } else {
            manager.cancel(fallbackTag, notificationIdForTag(fallbackTag))
        }
    }

    fun onLocalTurnCompleted(
        profileId: String,
        hostKey: String,
        hostName: String,
        params: JSONObject,
        agent: String,
        title: String,
        fallbackWorkspace: String = "",
    ) {
        val ev = parseTurnCompletedEvent(hostKey, hostName, params, agent, title, System.currentTimeMillis()) ?: return
        val parsedCtx = parseNotificationContext(params)
        val notifCtx = if (parsedCtx.workspace.isBlank() && fallbackWorkspace.isNotBlank()) {
            parsedCtx.copy(workspace = fallbackWorkspace)
        } else parsedCtx
        dispatch(
            ev = ev,
            resolvedProfileId = profileId,
            resolvedRelayHostId = hostKey.takeIf { it != profileId }.orEmpty(),
            hostKey = hostKey,
            hostLabel = hostName,
            notifCtx = notifCtx,
        )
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
        dispatch(
            ev = ev,
            resolvedProfileId = resolvedProfileId,
            resolvedRelayHostId = ev.hostId,
            hostKey = hostKey,
            hostLabel = hostLabel,
            isRemotePush = true,
        )
    }

    fun cancelTurnDecisions(hostKey: String, threadId: String, turnId: String) {
        if (threadId.isBlank()) return
        val threadKey = "$hostKey|$threadId"
        val toCancel = mutableListOf<ActiveDecisionAlert>()
        synchronized(activeLock) {
            val list = activeDecisionsByThread[threadKey]
            if (list != null) {
                val iter = list.iterator()
                while (iter.hasNext()) {
                    val item = iter.next()
                    if (turnId.isBlank() || item.turnId.isBlank() || item.turnId == turnId) {
                        toCancel += item
                        iter.remove()
                        activeDecisionsByHostDec.remove("$hostKey|${item.decisionId}")
                        actionStore.purgeTag(item.tag)
                    }
                }
                if (list.isEmpty()) activeDecisionsByThread.remove(threadKey)
            }
            bannerQueue.dismissDecisionsForTurn(hostKey, threadId, turnId)
        }
        publishCurrentBanner()
        toCancel.forEach {
            dedup.markResolved(it.dedupKey)
            manager.cancel(it.tag, it.id)
        }
    }

    fun cancelHostNotifications(hostKey: String, profileId: String = "") {
        val keys = listOf(hostKey.trim(), profileId.trim()).filter { it.isNotBlank() }.distinct()
        if (keys.isEmpty()) return
        val alertsToCancel = mutableListOf<Pair<String, Int>>()
        synchronized(activeLock) {
            keys.forEach { key ->
                bannerQueue.dismissForHost(key)
                actionStore.purgeHost(key)
                val decPrefix = "$key|"
                val hostDecIter = activeDecisionsByHostDec.entries.iterator()
                while (hostDecIter.hasNext()) {
                    val entry = hostDecIter.next()
                    if (entry.key.startsWith(decPrefix)) {
                        alertsToCancel += entry.value.tag to entry.value.id
                        actionStore.purgeTag(entry.value.tag)
                        hostDecIter.remove()
                    }
                }
                val threadDecIter = activeDecisionsByThread.entries.iterator()
                while (threadDecIter.hasNext()) {
                    val entry = threadDecIter.next()
                    if (entry.key.startsWith(decPrefix)) {
                        entry.value.forEach { alert ->
                            alertsToCancel += alert.tag to alert.id
                            actionStore.purgeTag(alert.tag)
                        }
                        threadDecIter.remove()
                    }
                }
                val turnIter = activeTurnAlertsByThread.entries.iterator()
                while (turnIter.hasNext()) {
                    val entry = turnIter.next()
                    if (entry.key.startsWith(decPrefix)) {
                        alertsToCancel += entry.value
                        actionStore.purgeTag(entry.value.first)
                        turnIter.remove()
                    }
                }
            }
        }
        publishCurrentBanner()
        alertsToCancel.distinct().forEach { (tag, id) -> manager.cancel(tag, id) }
    }

    fun cancelThreadNotifications(hostKey: String, threadId: String) {
        val cleanThread = threadId.trim()
        if (cleanThread.isBlank()) return
        if (cleanThread.startsWith("orch:")) {
            val runId = cleanThread.removePrefix("orch:").trim()
            if (runId.isBlank()) return
            val orchThread = orchestratorRunNavThreadId(runId)
            val tag = orchestratorRunNotificationTag(hostKey, runId)
            synchronized(activeLock) {
                bannerQueue.dismissForThread(hostKey, orchThread)
                actionStore.purgeTag(tag)
                actionStore.purgeThread(hostKey, orchThread)
            }
            publishCurrentBanner()
            manager.cancel(tag, notificationIdForTag(tag))
            return
        }
        cancelTurnDecisions(hostKey, cleanThread, "")
        val aliasTurnAlerts = mutableListOf<Pair<String, Int>>()
        val aliasDecAlerts = mutableListOf<ActiveDecisionAlert>()
        val turnTagPair = synchronized(activeLock) {
            actionStore.purgeThread(hostKey, cleanThread)
            bannerQueue.dismissForThread(hostKey, cleanThread, anyHostAlias = true)
            val primary = activeTurnAlertsByThread.remove("$hostKey|$cleanThread")
            val suffix = "|$cleanThread"
            val turnIter = activeTurnAlertsByThread.entries.iterator()
            while (turnIter.hasNext()) {
                val entry = turnIter.next()
                if (entry.key.endsWith(suffix)) {
                    aliasTurnAlerts += entry.value
                    actionStore.purgeTag(entry.value.first)
                    turnIter.remove()
                }
            }
            val decIter = activeDecisionsByThread.entries.iterator()
            while (decIter.hasNext()) {
                val entry = decIter.next()
                if (entry.key.endsWith(suffix)) {
                    entry.value.forEach { d ->
                        aliasDecAlerts += d
                        activeDecisionsByHostDec.remove("${entry.key.substringBefore('|')}|${d.decisionId}")
                        actionStore.purgeTag(d.tag)
                    }
                    decIter.remove()
                }
            }
            primary
        }
        publishCurrentBanner()
        if (turnTagPair != null) {
            manager.cancel(turnTagPair.first, turnTagPair.second)
        } else {
            val tag = threadNotificationTagToCancel(hostKey, cleanThread)
            synchronized(activeLock) { actionStore.purgeTag(tag) }
            manager.cancel(tag, notificationIdForTag(tag))
        }
        aliasTurnAlerts.forEach { (t, id) -> manager.cancel(t, id) }
        aliasDecAlerts.forEach { d ->
            dedup.markDecisionResolved("", cleanThread, d.decisionId)
            manager.cancel(d.tag, d.id)
        }
    }

    private fun cancelDecision(hostKey: String, threadId: String, decisionId: String) {
        val tracked = synchronized(activeLock) {
            bannerQueue.dismissForDecision(hostKey, decisionId, anyHostAlias = true)
            val exact = activeDecisionsByHostDec.remove("$hostKey|$decisionId")
            val found = exact ?: activeDecisionsByHostDec.entries
                .firstOrNull { it.value.decisionId == decisionId }
                ?.let { entry ->
                    activeDecisionsByHostDec.remove(entry.key)
                    entry.value
                }
            found?.also { alert ->
                actionStore.purgeTag(alert.tag)
                activeDecisionsByThread.entries.removeIf { entry ->
                    entry.value.removeIf { it.decisionId == decisionId }
                    entry.value.isEmpty()
                }
            }
        }
        publishCurrentBanner()
        val keyToMark = tracked?.dedupKey ?: if (threadId.isNotBlank()) "dec:$hostKey:$threadId:$decisionId" else ""
        dedup.markDecisionResolved(hostKey, threadId, decisionId, extraKey = keyToMark)
        if (tracked != null) {
            manager.cancel(tracked.tag, tracked.id)
        } else if (threadId.isNotBlank()) {
            val tag = "modex:dec:$hostKey:$threadId:$decisionId"
            synchronized(activeLock) { actionStore.purgeTag(tag) }
            manager.cancel(tag, notificationIdForTag(tag))
        }
    }

    private fun dispatch(
        ev: PushNotificationEvent,
        resolvedProfileId: String,
        resolvedRelayHostId: String,
        hostKey: String,
        hostLabel: String,
        decParams: JSONObject? = null,
        notifCtx: NotificationContextMeta = NotificationContextMeta(),
        isRemotePush: Boolean = false,
        navThreadId: String = "",
        suppressIfForeground: Boolean = false,
        suppressReplay: Boolean = false,
    ) {
        if (suppressReplay) {
            dedup.recordSeenEvent(hostKey, ev)
            return
        }
        val currentPrefs = prefs
        val isDecision = ev.kind == PUSH_KIND_DECISION_REQUIRED
        val isActionTurn = ev.kind == PUSH_KIND_TURN_COMPLETED &&
            (notifCtx.pendingPlan != null || notifCtx.queuedQuestions.isNotEmpty())
        if (isDecision && !currentPrefs.actionRequired) return
        if (isActionTurn && !currentPrefs.actionRequired && !currentPrefs.turnUpdates) return
        if (!isDecision && !isActionTurn && !currentPrefs.turnUpdates) return

        val key = canonicalDedupKey(hostKey, ev)
        if (!dedup.shouldAlertEvent(hostKey, ev)) return

        val resolvedNavThreadId = navThreadId.trim().ifBlank { ev.threadId }
        val sameHostAlias = app.connections.isSameOrAliasForegroundHost(
            app.currentForegroundHostId,
            resolvedProfileId,
            resolvedRelayHostId,
        )
        val delivery = resolveNotificationDelivery(
            isActivityResumed = app.foregroundActivityResumed,
            foregroundHostId = app.currentForegroundHostId,
            foregroundThreadId = app.currentForegroundThreadId,
            targetHostId = resolvedProfileId,
            targetThreadId = resolvedNavThreadId,
            inAppBannersEnabled = currentPrefs.inAppBanners,
            suppressIfForeground = suppressIfForeground,
            sameHostAlias = sameHostAlias,
        )
        if (delivery == NotificationDelivery.SUPPRESS) {
            if (!suppressIfForeground && app.foregroundActivityResumed && currentPrefs.sound) {
                soundPlayer.playInChatChime(activeCustomSoundFile())
            }
            return
        }

        val lang = ModexI18n.current()
        val (heading, body) = formatNotificationContent(ev, hostLabel, hideTitle = false, lang = lang, notifCtx = notifCtx, decParams = decParams)

        if (delivery == NotificationDelivery.IN_APP_BANNER) {
            val banner = InAppNotification(
                id = bannerSeq.getAndIncrement(),
                hostKey = hostKey,
                profileId = resolvedProfileId,
                relayHostId = resolvedRelayHostId,
                threadId = resolvedNavThreadId,
                decisionId = ev.decisionId,
                turnId = ev.turnId,
                agent = ev.agent,
                kind = if (isActionTurn) PUSH_KIND_DECISION_REQUIRED else ev.kind,
                decisionKind = ev.decisionKind,
                heading = heading,
                body = body,
                createdAtMs = if (ev.timestampMs > 0L) ev.timestampMs else System.currentTimeMillis(),
                trackingThreadId = ev.threadId,
            )
            val staleTurnTagPair = if (!isDecision && ev.threadId.isNotBlank()) {
                val fallbackTurnTag = "modex:turn:$hostKey:${ev.threadId}"
                synchronized(activeLock) {
                    bannerQueue.enqueue(banner)
                    val pair = activeTurnAlertsByThread.remove("$hostKey|${ev.threadId}")
                    actionStore.purgeTag(pair?.first ?: fallbackTurnTag)
                    pair ?: (fallbackTurnTag to notificationIdForTag(fallbackTurnTag))
                }
            } else {
                synchronized(activeLock) { bannerQueue.enqueue(banner) }
                null
            }
            if (staleTurnTagPair != null) {
                manager.cancel(staleTurnTagPair.first, staleTurnTagPair.second)
            }
            publishCurrentBanner()
            if (currentPrefs.sound) soundPlayer.playNotify(activeCustomSoundFile())
            return
        }

        if (!canPostNotifications()) return
        ensureChannels()

        val tag = if (isDecision) "modex:dec:$hostKey:${ev.threadId}:${ev.decisionId}" else "modex:turn:$hostKey:${ev.threadId}"
        val notifyId = notificationIdForTag(tag)
        val intentKey = "$resolvedProfileId|$resolvedRelayHostId|$resolvedNavThreadId"
        val openIntent = Intent(app, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
            putExtra(EXTRA_NOTIFY_HOST_ID, resolvedProfileId)
            putExtra(EXTRA_NOTIFY_RELAY_HOST_ID, resolvedRelayHostId)
            putExtra(EXTRA_NOTIFY_THREAD_ID, resolvedNavThreadId)
            putExtra("modex_thread", resolvedNavThreadId)
        }
        val pendingOpen = PendingIntent.getActivity(
            app,
            notificationIdForTag("intent:$intentKey"),
            openIntent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )

        val channel = if (isDecision || (isActionTurn && currentPrefs.actionRequired)) {
            activeActionChannelId()
        } else {
            activeTurnChannelId()
        }
        val builder = NotificationCompat.Builder(app, channel)
            .setSmallIcon(R.drawable.ic_stat_modex)
            .setColor(activeNotificationAccentArgb())
            .setContentTitle(heading)
            .setContentText(body)
            .setStyle(NotificationCompat.BigTextStyle().bigText(body))
            .setAutoCancel(true)
            .setContentIntent(pendingOpen)
            .setWhen(if (ev.timestampMs > 0) ev.timestampMs else System.currentTimeMillis())
            .setDefaults(NotificationCompat.DEFAULT_VIBRATE or NotificationCompat.DEFAULT_LIGHTS)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setCategory(NotificationCompat.CATEGORY_STATUS)
            .setGroup(alertNotificationGroupKey(tag))
            .setGroupAlertBehavior(NotificationCompat.GROUP_ALERT_ALL)
            .setAllowSystemGeneratedContextualActions(false)

        val actions = planOsNotificationActions(ev, decParams, notifCtx, isRemotePush, lang)
        attachRegisteredActions(
            builder = builder,
            actions = actions,
            tag = tag,
            notifyId = notifyId,
            channel = channel,
            openIntent = openIntent,
            heading = heading,
            profileId = resolvedProfileId,
            relayHostId = resolvedRelayHostId,
            hostKey = hostKey,
            threadId = ev.threadId,
            agent = ev.agent,
            workspace = notifCtx.workspace,
            lang = lang,
            isTest = false,
        )

        if (currentPrefs.hideTitlesOnLockScreen) {
            val (pubHeading, pubBody) = formatNotificationContent(ev, hostLabel, hideTitle = true, lang = lang, notifCtx = notifCtx)
            val publicVersion: Notification = NotificationCompat.Builder(app, channel)
                .setSmallIcon(R.drawable.ic_stat_modex)
                .setColor(activeNotificationAccentArgb())
                .setContentTitle(pubHeading)
                .setContentText(pubBody)
                .setAutoCancel(true)
                .setCategory(NotificationCompat.CATEGORY_STATUS)
                .setAllowSystemGeneratedContextualActions(false)
                .build()
            builder.setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            builder.setPublicVersion(publicVersion)
        }

        if (isDecision) {
            val tracked = ActiveDecisionAlert(tag, notifyId, key, ev.turnId, ev.decisionId)
            synchronized(activeLock) {
                val decKey = "$hostKey|${ev.decisionId}"
                val threadKey = "$hostKey|${ev.threadId}"
                activeDecisionsByHostDec.remove(decKey)
                activeDecisionsByHostDec[decKey] = tracked
                val list = activeDecisionsByThread.remove(threadKey) ?: mutableListOf()
                list.removeAll { it.decisionId == ev.decisionId }
                list.add(tracked)
                activeDecisionsByThread[threadKey] = list
                trimAlertTrackingMapsLocked()
            }
        } else {
            val staleAliases = mutableListOf<Pair<String, Int>>()
            synchronized(activeLock) {
                val threadKey = "$hostKey|${ev.threadId}"
                activeTurnAlertsByThread.remove(threadKey)
                val suffix = "|${ev.threadId}"
                val iter = activeTurnAlertsByThread.entries.iterator()
                while (iter.hasNext()) {
                    val entry = iter.next()
                    if (entry.key != threadKey && entry.key.endsWith(suffix)) {
                        staleAliases += entry.value
                        actionStore.purgeTag(entry.value.first)
                        iter.remove()
                    }
                }
                activeTurnAlertsByThread[threadKey] = tag to notifyId
                trimAlertTrackingMapsLocked()
            }
            staleAliases.forEach { (oldTag, oldId) -> manager.cancel(oldTag, oldId) }
        }

        notifySafely(tag, notifyId, builder.build())
    }

    fun onLocalOrchestratorRunEvent(
        profileId: String,
        hostKey: String,
        hostName: String,
        runId: String,
        title: String,
        status: String,
        agent: String,
        viewingRun: Boolean,
        alertSeq: Long = 0L,
    ) {
        val currentPrefs = prefs
        val isAction = status == "awaiting_plan_approval" || status == "awaiting_deploy_approval" || status == "awaiting_budget_approval"
        val isFailed = status == "failed"
        if (isAction && !currentPrefs.actionRequired) return
        if (!isAction && !currentPrefs.turnUpdates) return
        val lang = ModexI18n.current()
        val hostLabel = hostName.ifBlank { trNow("Host", "Máy chủ", lang = lang) }
        val cleanTitle = title.ifBlank { trNow("Orchestrator workflow", "Luồng điều phối", lang = lang) }
        val heading = when (status) {
            "awaiting_plan_approval" -> trNow("Orchestrator plan ready · $hostLabel", "Kế hoạch Orchestrator sẵn sàng · $hostLabel", lang = lang)
            "awaiting_deploy_approval" -> trNow("Orchestrator deploy approval · $hostLabel", "Chờ duyệt triển khai · $hostLabel", lang = lang)
            "awaiting_budget_approval" -> trNow("Orchestrator token budget · $hostLabel", "Ngưỡng token Orchestrator · $hostLabel", lang = lang)
            "completed" -> trNow("Orchestrator finished · $hostLabel", "Orchestrator hoàn tất · $hostLabel", lang = lang)
            "failed" -> trNow("Orchestrator failed · $hostLabel", "Orchestrator lỗi · $hostLabel", lang = lang)
            else -> return
        }
        val key = orchestratorRunAlertKey(hostKey = hostKey, runId = runId, status = status, alertSeq = alertSeq)
        if (!dedup.shouldAlert(key)) return

        if (viewingRun && app.foregroundActivityResumed &&
            app.connections.isSameOrAliasForegroundHost(app.currentForegroundHostId, profileId, hostKey)
        ) {
            if (currentPrefs.sound) soundPlayer.playInChatChime(activeCustomSoundFile())
            return
        }

        if (app.foregroundActivityResumed && currentPrefs.inAppBanners) {
            val banner = InAppNotification(
                id = bannerSeq.getAndIncrement(),
                hostKey = hostKey,
                profileId = profileId,
                relayHostId = "",
                threadId = orchestratorRunNavThreadId(runId),
                decisionId = "",
                turnId = "",
                agent = agent.ifBlank { CODEX_AGENT },
                kind = when {
                    isAction -> PUSH_KIND_DECISION_REQUIRED
                    isFailed -> PUSH_KIND_TURN_FAILED
                    else -> PUSH_KIND_TURN_COMPLETED
                },
                decisionKind = "",
                heading = heading,
                body = cleanTitle,
                createdAtMs = System.currentTimeMillis(),
            )
            synchronized(activeLock) { bannerQueue.enqueue(banner) }
            publishCurrentBanner()
            if (currentPrefs.sound) soundPlayer.playNotify(activeCustomSoundFile())
            return
        }

        if (!app.foregroundActivityResumed && canPostNotifications()) {
            ensureChannels()
            val tag = orchestratorRunNotificationTag(hostKey, runId)
            val notifyId = notificationIdForTag(tag)
            val orchThread = orchestratorRunNavThreadId(runId)
            val openIntent = Intent(app, MainActivity::class.java).apply {
                flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
                putExtra(EXTRA_NOTIFY_HOST_ID, profileId)
                putExtra(EXTRA_NOTIFY_THREAD_ID, orchThread)
                putExtra("modex_profile", profileId)
                putExtra("modex_thread", orchThread)
            }
            val pendingOpen = PendingIntent.getActivity(
                app,
                notifyId,
                openIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            val channel = if (isAction) activeActionChannelId() else activeTurnChannelId()
            val builder = NotificationCompat.Builder(app, channel)
                .setSmallIcon(R.drawable.ic_stat_modex)
                .setColor(activeNotificationAccentArgb())
                .setContentTitle(heading)
                .setContentText(cleanTitle)
                .setStyle(NotificationCompat.BigTextStyle().bigText(cleanTitle))
                .setAutoCancel(true)
                .setContentIntent(pendingOpen)
                .setDefaults(NotificationCompat.DEFAULT_VIBRATE or NotificationCompat.DEFAULT_LIGHTS)
                .setPriority(NotificationCompat.PRIORITY_HIGH)
                .setCategory(NotificationCompat.CATEGORY_STATUS)
                .setGroup(alertNotificationGroupKey(tag))
                .setGroupAlertBehavior(NotificationCompat.GROUP_ALERT_ALL)
                .setAllowSystemGeneratedContextualActions(false)
            notifySafely(tag, notifyId, builder.build())
        }
    }
}
