package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.core.content.edit
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.ViewModelStore
import java.io.File
import java.io.IOException
import android.util.Base64
import org.json.JSONObject
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap

internal data class ProfileHostMeta(
    val profileId: String,
    val name: String,
    val relayHostId: String,
    val relayEndpoint: PushEndpoint? = null,
)

/** Reconfigures synced Cloud hosts even while stuck connecting on a stale relay URL. */
internal fun shouldUpdateCloudHostConnection(connected: Boolean): Boolean = !connected

/** Retains independent chat controllers while the user moves between hosts and Home. */
internal class ConnectionManager(private val app: ModexApplication) {
    private val store = SavedHost(app, "connections")
    var profiles by mutableStateOf(emptyList<HostProfile>()); private set
    var reconnectOnOpen by mutableStateOf(true); private set
    var error by mutableStateOf(""); private set
    private var catalogLocked = false
    private val hostMeta = ConcurrentHashMap<String, ProfileHostMeta>()
    private val stores = ConcurrentHashMap<String, ViewModelStore>()
    init {
        try {
            val data = store.load()
            profiles = connectionProfiles(data, File(app.noBackupFilesDir, "host.enc").exists())
            reconnectOnOpen = data?.optBoolean("reconnect_on_open", true) ?: true
            if (data == null && profiles.isNotEmpty()) save(profiles)
            refreshHostMeta()
        } catch (_: Exception) {
            catalogLocked = true
            error = "Saved hosts could not be unlocked. Existing credentials have not been changed."
        }
    }
    private fun refreshHostMeta() {
        val currentIds = profiles.map { it.id }.toSet()
        hostMeta.keys.retainAll(currentIds)
        profiles.forEach { profile ->
            val existing = hostMeta[profile.id]
            val loadedConn = if (existing?.relayHostId.isNullOrBlank() || existing?.relayEndpoint == null) {
                runCatching { SavedHost(app, profile.id).load()?.optJSONObject("connection")?.let(::connectionFromJson) }.getOrNull()
            } else null
            val relayId = existing?.relayHostId?.takeIf { it.isNotBlank() } ?: loadedConn?.relayHostId.orEmpty()
            val endpoint = existing?.relayEndpoint ?: loadedConn?.let(::endpointFromConnection)
            hostMeta[profile.id] = ProfileHostMeta(profile.id, profile.name, relayId, endpoint)
        }
    }
    fun updateHostMeta(profileId: String, name: String? = null, relayHostId: String? = null, connection: Connection? = null) {
        val prev = hostMeta[profileId]
        val resolvedName = name ?: prev?.name ?: profiles.firstOrNull { it.id == profileId }?.name.orEmpty()
        val resolvedRelay = relayHostId ?: connection?.relayHostId ?: prev?.relayHostId.orEmpty()
        val resolvedEp = if (connection != null) endpointFromConnection(connection) else prev?.relayEndpoint
        hostMeta[profileId] = ProfileHostMeta(profileId, resolvedName, resolvedRelay, resolvedEp)
    }
    fun pushEndpointsSnapshot(): List<PushEndpoint> = hostMeta.values.mapNotNull { it.relayEndpoint }
    fun resolveHostProfileId(profileId: String, relayHostId: String): String {
        if (profileId.isNotBlank() && hostMeta.containsKey(profileId)) return profileId
        if (relayHostId.isNotBlank()) {
            hostMeta.values.firstOrNull { it.relayHostId == relayHostId }?.let { return it.profileId }
        }
        return profileId
    }
    fun hostKeyForProfile(profileId: String): String =
        hostMeta[profileId]?.relayHostId?.takeIf { it.isNotBlank() } ?: profileId
    fun isSameOrAliasForegroundHost(foregroundProfileId: String, targetProfileId: String, targetRelayHostId: String): Boolean {
        if (foregroundProfileId.isBlank()) return false
        if (targetProfileId.isBlank() || foregroundProfileId == targetProfileId) return true
        val fgRelay = hostMeta[foregroundProfileId]?.relayHostId.orEmpty()
        val tgtRelay = targetRelayHostId.ifBlank { hostMeta[targetProfileId]?.relayHostId.orEmpty() }
        if (fgRelay.isNotBlank() && tgtRelay.isNotBlank() && fgRelay == tgtRelay) return true
        if (fgRelay.isBlank() != tgtRelay.isBlank()) return true
        return false
    }
    fun hostDisplayName(profileId: String, relayHostId: String, fallback: String): String {
        hostMeta[profileId]?.name?.takeIf { it.isNotBlank() }?.let { return it }
        if (relayHostId.isNotBlank()) {
            hostMeta.values.firstOrNull { it.relayHostId == relayHostId }?.name?.takeIf { it.isNotBlank() }?.let { return it }
        }
        return fallback
    }
    private fun save(next: List<HostProfile>, reconnect: Boolean = reconnectOnOpen): Boolean {
        return try {
            if (catalogLocked) return false
            store.save(profilesJson(next).put("reconnect_on_open", reconnect))
            profiles = next; reconnectOnOpen = reconnect; error = ""
            refreshHostMeta()
            true
        } catch (_: Exception) { error = "Could not save hosts securely. Existing credentials have not been removed."; false }
    }
    fun controller(id: String): ModexViewModel {
        require(profiles.any { it.id == id })
        val store = stores.computeIfAbsent(id) { ViewModelStore() }
        return ViewModelProvider(store, object : ViewModelProvider.Factory {
            @Suppress("UNCHECKED_CAST")
            override fun <T : ViewModel> create(modelClass: Class<T>): T = ModexViewModel(app, id) as T
        })["remote:$id", ModexViewModel::class.java]
    }
    fun add(name: String, connection: Connection, key: ByteArray, cloudManaged: Boolean = false): Result<String> = runCatching {
        require(connection.isValid()) { INVALID_CONNECTION }
        val cleaned = name.trim()
        require(cleaned.length <= 80 && cleaned.none { it.isISOControl() }) { "Enter a valid display name." }
        require(isUnencryptedSshKey(key)) { "Import an unencrypted SSH private key." }
        check(!catalogLocked) { error }
        val id = UUID.randomUUID().toString()
        val credentials = SavedHost(app, id)
        try {
            credentials.save(JSONObject().put("connection", connection.toJson())
                .put("key", Base64.encodeToString(key, Base64.NO_WRAP)))
            check(
                save(
                    profiles + HostProfile(
                        id = id,
                        name = cleaned.ifBlank { connection.host.ifBlank { connection.relayHostId } },
                        cloudManaged = cloudManaged,
                    ),
                ),
            )
            updateHostMeta(id, connection = connection)
            app.pushManager.sync()
        } catch (failure: Exception) {
            runCatching { credentials.clear() }
            throw IOException("Could not save this host securely. Try again.", failure)
        }
        id
    }
    fun findProfileByRelayHostId(relayHostId: String): HostProfile? {
        if (relayHostId.isBlank()) return null
        return profiles.firstOrNull { profile ->
            savedConnectionForProfile(profile.id)?.relayHostId == relayHostId
        }
    }
    private fun savedConnectionForProfile(id: String): Connection? =
        app.sessions[id]?.savedConnection
            ?: runCatching { SavedHost(app, id).load()?.optJSONObject("connection")?.let(::connectionFromJson) }.getOrNull()
    fun upsertCloudHost(name: String, connection: Connection, key: ByteArray): Result<String> = runCatching {
        require(connection.isValid() && connection.relayHostId.isNotBlank()) { INVALID_CONNECTION }
        require(isUnencryptedSshKey(key)) { "Device SSH key is invalid." }
        val existing = findProfileByRelayHostId(connection.relayHostId)
        if (existing != null) {
            val vm = controller(existing.id)
            if (shouldUpdateCloudHostConnection(vm.connected)) {
                vm.importKey(key.copyOf())
                require(vm.configure(connection)) { vm.error.ifBlank { INVALID_CONNECTION } }
            }
            val nextName = name.trim().takeIf { it.isNotBlank() && it.length <= 80 && it.none { ch -> ch.isISOControl() } } ?: existing.name
            if (nextName != existing.name || !existing.cloudManaged) {
                save(profiles.map { if (it.id == existing.id) it.copy(name = nextName, cloudManaged = true) else it })
            }
            existing.id
        } else {
            add(name, connection, key, cloudManaged = true).getOrThrow()
        }
    }
    private fun revokeMatchingProfiles(predicate: (HostProfile, Connection?) -> Boolean) {
        if (catalogLocked) return
        val targets = profiles.mapNotNull { profile ->
            val conn = savedConnectionForProfile(profile.id)
            if (predicate(profile, conn)) {
                Triple(profile.id, hostKeyForProfile(profile.id), conn?.relayHostId.orEmpty())
            } else null
        }
        if (targets.isEmpty()) return
        val removedIds = targets.map { it.first }.toSet()
        val removedRelayIds = targets.map { it.third }.filter { it.isNotBlank() }.toSet()
        targets.forEach { (id, hostKey, _) ->
            remove(id)
            app.notifier.cancelHostNotifications(hostKey, id)
        }
        val pendingTarget = app.pendingNotificationTarget
        if (pendingTarget != null && (pendingTarget.profileId in removedIds || (pendingTarget.relayHostId.isNotBlank() && pendingTarget.relayHostId in removedRelayIds))) {
            app.pendingNotificationTarget = null
        }
        app.refreshConnectionNotification()
        app.stopConnectionServiceIfIdle()
    }
    fun revokeCloudHosts(serverUrl: String, linkedHostIds: Set<String>, revokedToken: String) {
        revokeMatchingProfiles { profile, conn ->
            shouldRevokeProfileOnCloudSignOut(profile, conn, serverUrl, linkedHostIds, revokedToken)
        }
    }
    fun revokeCloudHostById(serverUrl: String, hostId: String) {
        if (hostId.isBlank()) return
        revokeMatchingProfiles { _, conn ->
            shouldRevokeProfileOnCloudHostUnlink(conn, serverUrl, hostId)
        }
    }
    fun purgeOrphanedCloudManagedHosts() {
        revokeMatchingProfiles { profile, _ -> profile.cloudManaged }
    }
    fun rename(id: String, name: String) {
        val cleaned = name.trim()
        if (cleaned.isNotBlank() && cleaned.length <= 80 && cleaned.none { it.isISOControl() })
            save(profiles.map { if (it.id == id) it.copy(name = cleaned) else it })
    }
    fun remove(id: String) {
        val removedHostKey = hostKeyForProfile(id)
        val removedConnStr = savedConnectionForProfile(id)?.toString().orEmpty()
        // Persist the index first: a failed catalog write must not destroy credentials.
        if (save(profiles.filterNot { it.id == id })) {
            val existing = app.sessions.remove(id)
            if (existing != null) {
                existing.forget()
                if (app.session === existing) app.session = null
            } else {
                runCatching { SavedHost(app, id).clear() }
                runCatching { SavedHost(app, "$id-prompts").clear() }
                runCatching {
                    app.getSharedPreferences(followUpQueuesPrefsName(id), android.content.Context.MODE_PRIVATE)
                        .edit { clear() }
                }
            }
            if (removedConnStr.isNotBlank()) {
                AttachmentImageMemoryCache.evictHost(removedConnStr)
                evictHostAttachmentPreviewCache(java.io.File(app.cacheDir, "attachment-preview"), removedConnStr)
            }
            clearTransientHostCaches(app.cacheDir)
            if (removedHostKey.isNotBlank()) {
                runCatching { app.messageBookmarks.pruneHost(removedHostKey) }
            }
            runCatching { app.messageBookmarks.pruneHost(id) }
            if (profiles.isEmpty()) {
                clearDownloadLedger(app)
            }
            stores.remove(id)?.clear()
            app.pushManager.sync()
        }
    }
    fun reconnectOnOpen(value: Boolean) { save(profiles, value) }
    fun foreground() {
        profiles.forEach {
            controller(it.id).let { vm ->
                if (vm.connected || reconnectOnOpen || vm.shouldRecoverOnForeground) vm.foreground()
            }
        }
    }
    internal fun onNetworkChanged() {
        profiles.forEach { profile ->
            app.sessions[profile.id]?.onNetworkChanged()
        }
    }
}
