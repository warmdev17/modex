package dev.modex

import android.os.Build
import android.util.Base64
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject

/** Manages the signed-in Modex Cloud account, on-device Ed25519 SSH key, and synced Cloud hosts. */
internal class CloudAccountManager(private val app: ModexApplication) {
    private val store = SavedHost(app, "cloud_account")
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    var session by mutableStateOf<CloudSession?>(null); private set
    var hosts by mutableStateOf<List<CloudHostInfo>>(emptyList()); private set
    var providers by mutableStateOf(CloudAuthProviders()); private set
    var loading by mutableStateOf(false); private set
    var syncing by mutableStateOf(false); private set
    var error by mutableStateOf(""); private set
    var pendingOAuthServerUrl by mutableStateOf(""); private set

    private var devicePrivateKey: ByteArray? = null
    private var devicePublicKeyLine: String = ""

    val defaultServerUrl: String
        get() = session?.serverUrl?.ifBlank { null } ?: BuildConfig.MODEX_CLOUD_URL

    init {
        runCatching {
            store.load()?.let { data ->
                val loaded = readCloudSession(data)
                val keyB64 = data.optString("device_private_key")
                val pub = data.optString("device_public_key")
                if (keyB64.isNotBlank()) {
                    devicePrivateKey = Base64.decode(keyB64, Base64.NO_WRAP)
                    devicePublicKeyLine = pub
                }
                session = loaded
            }
        }
        if (session != null) {
            refresh()
        } else if (defaultServerUrl.isNotBlank()) {
            loadProviders(defaultServerUrl)
        }
    }

    private fun deviceLabel(): String {
        val model = listOf(Build.MANUFACTURER, Build.MODEL)
            .map { it.orEmpty().trim() }
            .filter { it.isNotEmpty() }
            .distinct()
            .joinToString(" ")
        return if (model.isNotEmpty()) "Modex Android ($model)" else "Modex Android"
    }

    private fun ensureDeviceKey(): GeneratedSshKey {
        val existingPriv = devicePrivateKey
        val existingPub = devicePublicKeyLine
        if (existingPriv != null && existingPriv.isNotEmpty() && existingPub.isNotBlank()) {
            val fp = session?.deviceKeyFingerprint.orEmpty()
            return GeneratedSshKey(existingPriv, existingPub, fp)
        }
        val fresh = generateDeviceEd25519Key("modex-android")
        devicePrivateKey = fresh.privateKeyPem
        devicePublicKeyLine = fresh.publicKeyLine
        return fresh
    }

    private fun persist(next: CloudSession) {
        val payload = next.toJson()
        devicePrivateKey?.let {
            payload.put("device_private_key", Base64.encodeToString(it, Base64.NO_WRAP))
            payload.put("device_public_key", devicePublicKeyLine)
        }
        store.save(payload)
        session = next
    }

    fun loadProviders(serverUrl: String) {
        val normalized = normalizeCloudServerUrl(serverUrl)
        if (!validCloudServerUrl(normalized)) return
        scope.launch {
            runCatching { withContext(Dispatchers.IO) { CloudApiClient.fetchProviders(normalized) } }
                .onSuccess { providers = it }
        }
    }

    fun signIn(serverUrl: String, email: String, password: String) {
        authenticate(serverUrl) { base ->
            CloudApiClient.login(base, email, password, deviceLabel())
        }
    }

    fun register(serverUrl: String, email: String, password: String, displayName: String) {
        authenticate(serverUrl) { base ->
            CloudApiClient.register(base, email, password, displayName, deviceLabel())
        }
    }

    fun prepareOAuth(serverUrl: String): String? {
        val base = normalizeCloudServerUrl(serverUrl)
        if (!validCloudServerUrl(base)) {
            error = "Enter a valid https:// Modex Cloud URL."
            return null
        }
        pendingOAuthServerUrl = base
        error = ""
        return base
    }

    fun completeOAuthTicket(ticket: String) {
        val base = pendingOAuthServerUrl.ifBlank { defaultServerUrl }
        if (ticket.isBlank() || !validCloudServerUrl(base)) return
        authenticate(base) { resolved ->
            CloudApiClient.exchangeOAuthTicket(resolved, ticket, deviceLabel())
        }
    }

    private fun authenticate(serverUrl: String, call: (String) -> Pair<String, CloudAccountProfile>) {
        if (loading) return
        val base = normalizeCloudServerUrl(serverUrl)
        if (!validCloudServerUrl(base)) {
            error = "Enter a valid https:// Modex Cloud URL."
            return
        }
        loading = true
        error = ""
        scope.launch {
            try {
                val result = withContext(Dispatchers.IO) {
                    val (token, profile) = call(base)
                    val key = ensureDeviceKey()
                    val (keyId, fp) = CloudApiClient.uploadSshKey(base, token, deviceLabel(), key.publicKeyLine)
                    val freshProfile = runCatching { CloudApiClient.fetchAccount(base, token) }.getOrDefault(profile)
                    val cloudHosts = runCatching { CloudApiClient.fetchHosts(base, token) }.getOrDefault(emptyList())
                    Triple(CloudSession(base, token, freshProfile, keyId, fp), cloudHosts, Unit)
                }
                persist(result.first)
                hosts = result.second
                error = ""
                app.pushManager.sync()
            } catch (e: Exception) {
                error = e.message?.takeIf { it.isNotBlank() } ?: "Could not sign in to Modex Cloud."
            } finally {
                loading = false
            }
        }
    }

    fun refresh() {
        val current = session ?: return
        if (syncing) return
        syncing = true
        error = ""
        scope.launch {
            try {
                val (updatedSession, updatedHosts) = withContext(Dispatchers.IO) {
                    var keyId = current.deviceKeyId
                    var fp = current.deviceKeyFingerprint
                    if (keyId.isBlank() || devicePrivateKey == null) {
                        val key = ensureDeviceKey()
                        val uploaded = CloudApiClient.uploadSshKey(current.serverUrl, current.token, deviceLabel(), key.publicKeyLine)
                        keyId = uploaded.first
                        fp = uploaded.second
                    }
                    val profile = CloudApiClient.fetchAccount(current.serverUrl, current.token)
                    val list = CloudApiClient.fetchHosts(current.serverUrl, current.token)
                    current.copy(profile = profile, deviceKeyId = keyId, deviceKeyFingerprint = fp) to list
                }
                persist(updatedSession)
                hosts = updatedHosts
                app.pushManager.sync()
            } catch (e: CloudApiException) {
                if (e.status == 401) {
                    clearLocalSession()
                    app.pushManager.sync()
                    error = "Your Modex Cloud session expired. Sign in again."
                } else {
                    error = e.message ?: "Could not refresh Modex Cloud account."
                }
            } catch (e: Exception) {
                error = e.message?.takeIf { it.isNotBlank() } ?: "Could not reach Modex Cloud."
            } finally {
                syncing = false
            }
        }
    }

    fun unlinkHost(hostId: String) {
        val current = session ?: return
        if (syncing) return
        syncing = true
        error = ""
        scope.launch {
            try {
                val nextHosts = withContext(Dispatchers.IO) {
                    CloudApiClient.unlinkHost(current.serverUrl, current.token, hostId)
                    CloudApiClient.fetchHosts(current.serverUrl, current.token)
                }
                hosts = nextHosts
            } catch (e: Exception) {
                error = e.message?.takeIf { it.isNotBlank() } ?: "Could not unlink computer."
            } finally {
                syncing = false
            }
        }
    }

    fun signOut() {
        val current = session
        clearLocalSession()
        if (current != null) {
            scope.launch(Dispatchers.IO) {
                app.pushManager.unregisterEndpointNow(current.serverUrl, current.token)
                CloudApiClient.deleteSshKey(current.serverUrl, current.token, current.deviceKeyId)
                CloudApiClient.logout(current.serverUrl, current.token)
                app.pushManager.sync()
            }
        }
    }

    private fun clearLocalSession() {
        session = null
        hosts = emptyList()
        error = ""
        devicePrivateKey?.fill(0)
        devicePrivateKey = null
        devicePublicKeyLine = ""
        runCatching { store.clear() }
    }

    /**
     * Provisions or updates a local HostProfile bound to this Cloud host using the
     * phone's on-device Ed25519 private key and the host's advertised SSH user & pin.
     */
    fun prepareCloudHostConnection(host: CloudHostInfo, manager: ConnectionManager): Result<Pair<String, Connection>> {
        val current = session ?: return Result.failure(IllegalStateException("Sign in to Modex Cloud first."))
        val privKey = devicePrivateKey ?: return Result.failure(IllegalStateException("Device SSH key unavailable. Sign in again."))
        if (host.sshUser.isBlank() || host.sshHostPin.isBlank()) {
            return Result.failure(IllegalStateException("Run modex-host --login on \"${host.name}\" so it publishes its SSH user and host fingerprint."))
        }
        val connection = Connection(
            host = "",
            port = 22,
            user = host.sshUser,
            pin = host.sshHostPin,
            binary = "",
            state = host.stateDir,
            mode = ConnectionMode.RELAY,
            relayUrl = current.serverUrl,
            relayTlsPin = "",
            relayHostId = host.hostId,
            relayToken = current.token,
            platform = cloudHostPlatform(host.stateDir),
        )
        return manager.upsertCloudHost(host.name, connection, privKey).map { profileId ->
            profileId to connection
        }
    }
}

internal fun cloudHostPlatform(stateDir: String): HostPlatform =
    if (isWindowsDrivePath(stateDir.trim())) HostPlatform.WINDOWS else HostPlatform.POSIX
