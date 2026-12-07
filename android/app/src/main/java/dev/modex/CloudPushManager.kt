package dev.modex

import android.content.Context
import android.os.Build
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.core.app.NotificationManagerCompat
import com.google.firebase.FirebaseApp
import com.google.firebase.messaging.FirebaseMessaging
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicReference

internal data class PushEndpoint(
    val baseUrl: String,
    val token: String,
    val tlsPin: String = "",
)

internal data class PushDeviceRegResult(
    val deviceId: String,
    val fcmEnabled: Boolean,
    val wsUrl: String,
)

internal fun normalizeControlBaseUrl(raw: String): String {
    val trimmed = raw.trim().trimEnd('/')
    return when {
        trimmed.startsWith("wss://", true) -> "https://" + trimmed.substring(6)
        trimmed.startsWith("ws://", true) -> "http://" + trimmed.substring(5)
        else -> normalizeCloudServerUrl(trimmed)
    }
}

internal fun validControlEndpointUrl(raw: String): Boolean {
    val normalized = normalizeControlBaseUrl(raw)
    return validCloudServerUrl(normalized)
}

internal fun endpointFromConnection(connection: Connection): PushEndpoint? {
    if (connection.relayUrl.isBlank() || connection.relayToken.isBlank()) return null
    val base = normalizeControlBaseUrl(connection.relayUrl)
    if (!validControlEndpointUrl(base)) return null
    return PushEndpoint(baseUrl = base, token = connection.relayToken.trim(), tlsPin = connection.relayTlsPin.trim())
}

internal fun collectPushEndpoints(
    cloudUrl: String?,
    cloudToken: String?,
    extraEndpoints: List<PushEndpoint>,
): List<PushEndpoint> {
    val byKey = LinkedHashMap<Pair<String, String>, PushEndpoint>()
    if (!cloudUrl.isNullOrBlank() && !cloudToken.isNullOrBlank()) {
        val base = normalizeControlBaseUrl(cloudUrl)
        if (validControlEndpointUrl(base)) {
            byKey[base to cloudToken.trim()] = PushEndpoint(base, cloudToken.trim(), "")
        }
    }
    extraEndpoints.forEach { ep ->
        val base = normalizeControlBaseUrl(ep.baseUrl)
        val tok = ep.token.trim()
        if (validControlEndpointUrl(base) && tok.isNotBlank()) {
            val key = base to tok
            val prev = byKey[key]
            val pin = ep.tlsPin.trim().ifBlank { prev?.tlsPin.orEmpty() }
            byKey[key] = PushEndpoint(base, tok, pin)
        }
    }
    return byKey.values.toList()
}

internal fun deriveNotificationsWsUrl(baseUrl: String, serverWsUrl: String, sinceEventId: String): String {
    val base = serverWsUrl.trim().takeIf { it.isNotBlank() }
        ?: (normalizeControlBaseUrl(baseUrl)
            .replaceFirst("https://", "wss://", true)
            .replaceFirst("http://", "ws://", true) + "/v1/client/notifications/ws")
    if (sinceEventId.isBlank()) return base
    val sep = if ('?' in base) "&" else "?"
    return base + sep + "since=" + URLEncoder.encode(sinceEventId, "UTF-8")
}

internal fun parsePushRegistration(json: JSONObject): PushDeviceRegResult = PushDeviceRegResult(
    deviceId = json.optString("device_id"),
    fcmEnabled = json.optBoolean("fcm_enabled", false),
    wsUrl = json.optString("ws_url"),
)

internal fun computePushDeliveryStatus(
    notificationsEnabled: Boolean,
    endpoints: List<PushEndpoint>,
    fcmClientReady: Boolean,
    fcmServerEnabled: Boolean,
    socketConnected: Boolean,
    allUnauthorized: Boolean = false,
): String = when {
    !notificationsEnabled -> "Off · enable system notifications"
    endpoints.isEmpty() -> "Local SSH only (link Modex Cloud for background push)"
    allUnauthorized -> "Auth error · sign in again or update relay token"
    fcmClientReady && fcmServerEnabled -> "FCM push active"
    !fcmClientReady && socketConnected -> "Cloud stream active (no FCM in build)"
    fcmClientReady && !fcmServerEnabled -> if (socketConnected) "Cloud stream active (server FCM disabled)" else "Connecting cloud stream…"
    else -> "Connecting cloud stream…"
}

internal class CloudPushManager(private val app: ModexApplication) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val syncMutex = Mutex()
    private val prefs = app.getSharedPreferences("modex-notifications", Context.MODE_PRIVATE)
    private val deviceStore = SavedHost(app, "push_device")

    private data class RegisteredState(
        val endpoint: PushEndpoint,
        val reg: PushDeviceRegResult,
    )

    private val registered = LinkedHashMap<Pair<String, String>, RegisteredState>()
    private val unauthorizedEndpoints = ConcurrentHashMap.newKeySet<Pair<String, String>>()
    private val streamJobs = ConcurrentHashMap<Pair<String, String>, Job>()
    private val connectedStreams = ConcurrentHashMap.newKeySet<Pair<String, String>>()

    @Volatile private var cachedDeviceId: String = ""
    @Volatile private var lastSyncedFcmToken: String = ""

    var pushStatus by mutableStateOf("Local SSH only"); private set
    var fcmClientReady by mutableStateOf(false); private set
    var fcmServerEnabled by mutableStateOf(false); private set

    private fun deviceLabel(): String {
        val model = listOf(Build.MANUFACTURER, Build.MODEL)
            .map { it.orEmpty().trim() }
            .filter { it.isNotEmpty() }
            .distinct()
            .joinToString(" ")
        return if (model.isNotEmpty()) "Modex Android ($model)" else "Modex Android"
    }

    @Synchronized
    private fun getOrCreateDeviceId(): String {
        if (cachedDeviceId.isNotBlank()) return cachedDeviceId
        val fromStore = runCatching {
            deviceStore.load()?.optString("device_id")?.takeIf { it.isNotBlank() }
        }.getOrNull()
        val id = fromStore ?: UUID.randomUUID().toString().also { generated ->
            runCatching { deviceStore.save(JSONObject().put("device_id", generated)) }
        }
        cachedDeviceId = id
        return id
    }

    private fun lastEventIdKey(baseUrl: String): String =
        if (baseUrl.isBlank()) "last_push_event_id" else "last_push_event_id:${baseUrl.lowercase()}"

    private fun lastEventId(baseUrl: String): String =
        prefs.getString(lastEventIdKey(baseUrl), "").orEmpty()
            .ifBlank { prefs.getString("last_push_event_id", "").orEmpty() }

    fun recordReceivedEventId(eventId: String, baseUrl: String = "") {
        val clean = eventId.trim()
        if (clean.isBlank()) return
        val editor = prefs.edit()
        if (baseUrl.isNotBlank()) editor.putString(lastEventIdKey(baseUrl), clean)
        else editor.putString("last_push_event_id", clean)
        editor.apply()
    }

    fun onFcmToken(token: String) {
        val clean = token.trim()
        if (clean.isBlank()) return
        val changed = clean != lastSyncedFcmToken
        lastSyncedFcmToken = clean
        scope.launch {
            withContext(Dispatchers.Main.immediate) { fcmClientReady = true }
            if (changed) syncNow() else refreshStatus()
        }
    }

    fun sync() {
        scope.launch { syncNow() }
    }

    suspend fun unregisterEndpointNow(baseUrl: String, token: String, tlsPin: String = "") {
        val norm = normalizeControlBaseUrl(baseUrl)
        val cleanTok = token.trim()
        if (!validControlEndpointUrl(norm) || cleanTok.isBlank()) return
        withContext(Dispatchers.IO) {
            syncMutex.withLock {
                val id = getOrCreateDeviceId()
                runCatching {
                    RelayClient.httpJson(
                        method = "DELETE",
                        url = "$norm/v1/account/push-devices/${URLEncoder.encode(id, "UTF-8")}",
                        tlsPin = tlsPin,
                        token = cleanTok,
                        timeoutMs = 8_000,
                    )
                }
                val key = norm to cleanTok
                registered.remove(key)
                unauthorizedEndpoints.add(key)
                streamJobs.remove(key)?.cancel()
                connectedStreams.remove(key)
            }
            refreshStatus()
        }
    }

    private suspend fun probeFcmClientAndToken(): Boolean {
        val hasFirebaseApp = runCatching { FirebaseApp.getApps(app).isNotEmpty() }.getOrDefault(false)
        withContext(Dispatchers.Main.immediate) {
            fcmClientReady = hasFirebaseApp
        }
        if (hasFirebaseApp) {
            runCatching {
                FirebaseMessaging.getInstance().token.addOnCompleteListener { task ->
                    if (task.isSuccessful) {
                        val tok = task.result.orEmpty().trim()
                        if (tok.isNotBlank()) onFcmToken(tok)
                    }
                }
            }
        }
        return hasFirebaseApp
    }

    private suspend fun collectCurrentEndpoints(): List<PushEndpoint> = withContext(Dispatchers.Main.immediate) {
        val cloudSession = app.cloudAccount.session
        val extra = app.connections.pushEndpointsSnapshot()
        collectPushEndpoints(cloudSession?.serverUrl, cloudSession?.token, extra)
    }

    private suspend fun syncNow() {
        val hasFirebaseApp = probeFcmClientAndToken()
        syncMutex.withLock {
            val deviceId = getOrCreateDeviceId()
            val endpoints = collectCurrentEndpoints()
            val desiredKeys = endpoints.map { it.baseUrl to it.token }.toSet()
            // Prune unauthorized markers only for tokens that are no longer configured.
            unauthorizedEndpoints.retainAll(desiredKeys)

            // Remove streams & unregister endpoints no longer present.
            val removedKeys = registered.keys.filterNot { it in desiredKeys }
            for (key in removedKeys) {
                val prev = registered.remove(key)
                streamJobs.remove(key)?.cancel()
                connectedStreams.remove(key)
                if (prev != null && key !in unauthorizedEndpoints) {
                    runCatching {
                        RelayClient.httpJson(
                            method = "DELETE",
                            url = "${prev.endpoint.baseUrl}/v1/account/push-devices/${URLEncoder.encode(deviceId, "UTF-8")}",
                            tlsPin = prev.endpoint.tlsPin,
                            token = prev.endpoint.token,
                            timeoutMs = 8_000,
                        )
                    }
                }
            }

            // Register or update desired authorized endpoints.
            val tokenToRegister = lastSyncedFcmToken
            val label = deviceLabel()
            var anyServerFcm = false
            for (ep in endpoints) {
                val key = ep.baseUrl to ep.token
                if (key in unauthorizedEndpoints) continue
                val payload = JSONObject()
                    .put("device_id", deviceId)
                    .put("platform", "android")
                    .put("label", label)
                if (tokenToRegister.isNotBlank()) payload.put("fcm_token", tokenToRegister)
                val reg = runCatching {
                    val (code, body) = RelayClient.httpJson(
                        method = "POST",
                        url = "${ep.baseUrl}/v1/account/push-devices",
                        tlsPin = ep.tlsPin,
                        token = ep.token,
                        bodyJson = payload.toString(),
                        timeoutMs = 8_000,
                    )
                    when {
                        code == 401 || code == 403 -> {
                            unauthorizedEndpoints.add(key)
                            registered.remove(key)
                            null
                        }
                        code in 200..299 && body.isNotBlank() -> parsePushRegistration(JSONObject(body))
                        else -> null
                    }
                }.getOrNull()
                if (reg != null) {
                    registered[key] = RegisteredState(ep, reg)
                    if (reg.fcmEnabled) anyServerFcm = true
                }
            }

            // Reconcile fallback WSS streams for authorized endpoints where FCM is not active.
            val notifEnabled = NotificationManagerCompat.from(app).areNotificationsEnabled()
            val wantAnyPref = app.notifier.prefs.let { it.actionRequired || it.turnUpdates }
            for (ep in endpoints) {
                val key = ep.baseUrl to ep.token
                if (key in unauthorizedEndpoints) {
                    streamJobs.remove(key)?.cancel()
                    connectedStreams.remove(key)
                    continue
                }
                val state = registered[key]
                val epFcmActive = hasFirebaseApp && tokenToRegister.isNotBlank() && state?.reg?.fcmEnabled == true
                if (notifEnabled && wantAnyPref && !epFcmActive) {
                    val existing = streamJobs[key]
                    if (existing == null || !existing.isActive) {
                        val wsBase = state?.reg?.wsUrl.orEmpty()
                        streamJobs[key] = launchStreamWorker(key, ep, wsBase)
                    }
                } else {
                    streamJobs.remove(key)?.cancel()
                    connectedStreams.remove(key)
                }
            }

            withContext(Dispatchers.Main.immediate) {
                fcmServerEnabled = anyServerFcm
            }
        }
        refreshStatus()
    }

    private fun launchStreamWorker(
        key: Pair<String, String>,
        endpoint: PushEndpoint,
        serverWsUrl: String,
    ): Job = scope.launch {
        val thisJob = coroutineContext[Job]
        val socketRef = AtomicReference<RelayWebSocket?>(null)
        thisJob?.invokeOnCompletion {
            val s = socketRef.getAndSet(null) ?: return@invokeOnCompletion
            scope.launch { s.closeSocketQuietly() }
        }
        var backoffMs = 2_000L
        while (isActive) {
            var ws: RelayWebSocket? = null
            try {
                val targetUrl = deriveNotificationsWsUrl(endpoint.baseUrl, serverWsUrl, lastEventId(endpoint.baseUrl))
                ws = RelayClient.openNotificationWebSocket(
                    url = targetUrl,
                    tlsPin = endpoint.tlsPin,
                    token = endpoint.token,
                    connectTimeoutMs = 15_000,
                    readTimeoutMs = 45_000,
                )
                socketRef.set(ws)
                if (!isActive) {
                    socketRef.getAndSet(null)?.closeSocketQuietly()
                    break
                }
                connectedStreams.add(key)
                backoffMs = 2_000L
                refreshStatus()
                while (isActive) {
                    val frame = ws.readMessage { op, data ->
                        if (op == WsFrame.OP_PING) ws.sendPong(data)
                    } ?: break
                    if (!isActive) break
                    when (frame.first) {
                        WsFrame.OP_TEXT -> {
                            val text = String(frame.second, StandardCharsets.UTF_8)
                            val ev = runCatching { parsePushNotificationEvent(JSONObject(text)) }.getOrNull()
                            if (ev != null) {
                                recordReceivedEventId(ev.eventId, endpoint.baseUrl)
                                app.notifier.onRemotePushEvent(ev)
                            }
                        }
                        WsFrame.OP_PING -> ws.sendPong(frame.second)
                        WsFrame.OP_CLOSE -> break
                    }
                }
            } catch (authErr: RelayConnectException) {
                if (authErr.code == "auth" || authErr.code == "forbidden") {
                    unauthorizedEndpoints.add(key)
                    break
                }
            } catch (_: Exception) {
                // Transient disconnect/timeout reconnects with bounded exponential backoff.
            } finally {
                socketRef.getAndSet(null)?.closeSocketQuietly()
                runCatching { ws?.close() }
                if (streamJobs[key] === thisJob || streamJobs[key] == null) {
                    connectedStreams.remove(key)
                }
                refreshStatus()
            }
            if (!isActive || key in unauthorizedEndpoints) break
            delay(backoffMs)
            backoffMs = (backoffMs * 2).coerceAtMost(60_000L)
        }
    }

    private suspend fun refreshStatus() {
        val enabled = NotificationManagerCompat.from(app).areNotificationsEnabled()
        val endpoints = collectCurrentEndpoints()
        val anySocketConnected = connectedStreams.isNotEmpty()
        val allUnauth = endpoints.isNotEmpty() && endpoints.all { (it.baseUrl to it.token) in unauthorizedEndpoints }
        withContext(Dispatchers.Main.immediate) {
            pushStatus = computePushDeliveryStatus(
                notificationsEnabled = enabled,
                endpoints = endpoints,
                fcmClientReady = fcmClientReady && lastSyncedFcmToken.isNotBlank(),
                fcmServerEnabled = fcmServerEnabled,
                socketConnected = anySocketConnected,
                allUnauthorized = allUnauth,
            )
        }
    }
}
