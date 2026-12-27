package dev.modex

import android.os.Build
import android.util.Base64
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject

/** Manages the signed-in Modex Cloud account, on-device Ed25519 SSH key, and synced Cloud hosts. */
internal class CloudAccountManager(private val app: ModexApplication) {
    private val store = SavedHost(app, "cloud_account")
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val persistDispatcher = Dispatchers.IO.limitedParallelism(1)

    private var authJob: Job? = null
    private var refreshJob: Job? = null
    private var providersJob: Job? = null
    @Volatile private var sessionGeneration = 0L
    private var lastRequestedProvidersUrl = ""

    var session by mutableStateOf<CloudSession?>(null); private set
    var hosts by mutableStateOf<List<CloudHostInfo>>(emptyList()); private set
    var hasSyncedHosts by mutableStateOf(false); private set
    var hostsFromCache by mutableStateOf(false); private set
    var providers by mutableStateOf(CloudAuthProviders()); private set
    var loading by mutableStateOf(false); private set
    var syncing by mutableStateOf(false); private set
    var error by mutableStateOf(""); private set
    var pendingOAuthServerUrl by mutableStateOf(""); private set
    internal var sessionStoreReadable by mutableStateOf(false); private set

    private var devicePrivateKey: ByteArray? = null
    private var devicePublicKeyLine: String = ""

    val defaultServerUrl: String
        get() = session?.serverUrl?.ifBlank { null } ?: BuildConfig.MODEX_CLOUD_URL

    init {
        val loadedCleanly = runCatching {
            store.load()?.let { data ->
                val loaded = readCloudSession(data)
                val keyB64 = data.optString("device_private_key")
                val pub = data.optString("device_public_key")
                if (keyB64.isNotBlank()) {
                    devicePrivateKey = Base64.decode(keyB64, Base64.NO_WRAP)
                    devicePublicKeyLine = pub
                }
                session = loaded
                if (loaded != null) {
                    val cached = readCachedCloudHosts(data.optJSONArray("cached_hosts"))
                    if (cached.isNotEmpty()) {
                        hosts = cached
                        hostsFromCache = true
                    }
                }
            }
        }.isSuccess
        sessionStoreReadable = loadedCleanly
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

    private fun resolveOrGenerateDeviceKey(
        existingPriv: ByteArray?,
        existingPub: String,
        existingFp: String,
    ): Pair<GeneratedSshKey, Boolean> {
        if (existingPriv != null && existingPriv.isNotEmpty() && existingPub.isNotBlank()) {
            return GeneratedSshKey(existingPriv, existingPub, existingFp) to false
        }
        return generateDeviceEd25519Key("modex-android") to true
    }

    private fun persistSessionAsync(
        next: CloudSession,
        privCopy: ByteArray?,
        pubLine: String,
        cachedHosts: List<CloudHostInfo>,
        expectedGen: Long,
    ) {
        session = next
        val payload = next.toJson()
            .put("cached_hosts", writeCachedCloudHosts(cachedHosts))
        scope.launch(persistDispatcher + NonCancellable) {
            try {
                if (expectedGen != sessionGeneration) return@launch
                if (privCopy != null) {
                    payload.put("device_private_key", Base64.encodeToString(privCopy, Base64.NO_WRAP))
                    payload.put("device_public_key", pubLine)
                }
                store.save(payload)
            } catch (_: Exception) {
            } finally {
                privCopy?.fill(0)
            }
        }
    }

    fun loadProviders(serverUrl: String) {
        val normalized = normalizeCloudServerUrl(serverUrl)
        if (!validCloudServerUrl(normalized)) return
        lastRequestedProvidersUrl = normalized
        providersJob?.cancel()
        providersJob = scope.launch {
            val loaded = try {
                withContext(Dispatchers.IO) { CloudApiClient.fetchProviders(normalized) }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                return@launch
            }
            if (normalized == lastRequestedProvidersUrl) {
                providers = loaded
            }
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
        var activeGen = sessionGeneration
        val existingPriv = devicePrivateKey?.copyOf()
        val existingPub = devicePublicKeyLine
        val existingFp = session?.deviceKeyFingerprint.orEmpty()
        loading = true
        error = ""
        authJob?.cancel()
        authJob = scope.launch {
            var keyForIo: GeneratedSshKey? = null
            try {
                val outcome = withContext(Dispatchers.IO) {
                    val (token, profile) = call(base)
                    val resolvedKey = resolveOrGenerateDeviceKey(existingPriv, existingPub, existingFp)
                    keyForIo = resolvedKey.first
                    val (keyId, fp) = CloudApiClient.uploadSshKey(base, token, deviceLabel(), resolvedKey.first.publicKeyLine)
                    val freshProfile = runCatching { CloudApiClient.fetchAccount(base, token) }.getOrDefault(profile)
                    val hostsResult = runCatching { CloudApiClient.fetchHosts(base, token) }
                    hostsResult.exceptionOrNull()?.let { if (it is CancellationException) throw it }
                    Pair(CloudSession(base, token, freshProfile, keyId, fp) to hostsResult, resolvedKey)
                }
                val (resolvedSession, hostsResult) = outcome.first
                val (resolvedKey, generatedFresh) = outcome.second
                if (activeGen != sessionGeneration) {
                    resolvedKey.privateKeyPem.fill(0)
                    return@launch
                }
                // Cancel any older account refresh and fence it out before committing the new session.
                refreshJob?.cancel()
                refreshJob = null
                syncing = false
                sessionGeneration++
                activeGen = sessionGeneration
                if (generatedFresh || devicePrivateKey == null) {
                    devicePrivateKey?.fill(0)
                    devicePrivateKey = resolvedKey.privateKeyPem.copyOf()
                    devicePublicKeyLine = resolvedKey.publicKeyLine
                }
                val persistCopy = devicePrivateKey?.copyOf()
                resolvedKey.privateKeyPem.fill(0)
                val syncedHosts = hostsResult.getOrNull()
                if (syncedHosts != null) {
                    hosts = syncedHosts
                    hostsFromCache = false
                    hasSyncedHosts = true
                    error = ""
                    persistSessionAsync(resolvedSession, persistCopy, devicePublicKeyLine, syncedHosts, activeGen)
                } else {
                    hosts = emptyList()
                    hostsFromCache = false
                    hasSyncedHosts = false
                    error = hostsResult.exceptionOrNull()?.message?.takeIf { it.isNotBlank() }
                        ?: "Could not load your linked computers."
                    persistSessionAsync(resolvedSession, persistCopy, devicePublicKeyLine, emptyList(), activeGen)
                }
                app.pushManager.sync()
            } catch (cancelled: CancellationException) {
                keyForIo?.privateKeyPem?.fill(0)
                existingPriv?.fill(0)
                throw cancelled
            } catch (e: Exception) {
                keyForIo?.privateKeyPem?.fill(0)
                existingPriv?.fill(0)
                if (activeGen == sessionGeneration) {
                    error = e.message?.takeIf { it.isNotBlank() } ?: "Could not sign in to Modex Cloud."
                }
            } finally {
                if (activeGen == sessionGeneration) loading = false
            }
        }
    }

    fun refresh() {
        val current = session ?: return
        if (syncing) return
        val gen = sessionGeneration
        val existingPriv = devicePrivateKey?.copyOf()
        val existingPub = devicePublicKeyLine
        val existingFp = current.deviceKeyFingerprint
        syncing = true
        error = ""
        refreshJob?.cancel()
        refreshJob = scope.launch {
            var generatedKey: GeneratedSshKey? = null
            try {
                val (updatedSession, updatedHosts, freshKeyPair) = withContext(Dispatchers.IO) {
                    var keyId = current.deviceKeyId
                    var fp = current.deviceKeyFingerprint
                    var maybeKey: GeneratedSshKey? = null
                    var generatedFresh = false
                    if (keyId.isBlank() || existingPriv == null) {
                        val (resolved, isFresh) = resolveOrGenerateDeviceKey(existingPriv, existingPub, existingFp)
                        maybeKey = resolved
                        generatedFresh = isFresh
                        generatedKey = resolved
                        val uploaded = CloudApiClient.uploadSshKey(current.serverUrl, current.token, deviceLabel(), resolved.publicKeyLine)
                        keyId = uploaded.first
                        fp = uploaded.second
                    } else {
                        existingPriv.fill(0)
                    }
                    val profile = CloudApiClient.fetchAccount(current.serverUrl, current.token)
                    val list = CloudApiClient.fetchHosts(current.serverUrl, current.token)
                    Triple(current.copy(profile = profile, deviceKeyId = keyId, deviceKeyFingerprint = fp), list, maybeKey?.let { it to generatedFresh })
                }
                if (gen != sessionGeneration) {
                    freshKeyPair?.first?.privateKeyPem?.fill(0)
                    return@launch
                }
                if (freshKeyPair != null) {
                    val (resolvedKey, generatedFresh) = freshKeyPair
                    if (generatedFresh || devicePrivateKey == null) {
                        devicePrivateKey?.fill(0)
                        devicePrivateKey = resolvedKey.privateKeyPem.copyOf()
                        devicePublicKeyLine = resolvedKey.publicKeyLine
                    }
                    resolvedKey.privateKeyPem.fill(0)
                }
                persistSessionAsync(updatedSession, devicePrivateKey?.copyOf(), devicePublicKeyLine, updatedHosts, gen)
                hosts = updatedHosts
                hostsFromCache = false
                hasSyncedHosts = true
                app.pushManager.sync()
            } catch (cancelled: CancellationException) {
                generatedKey?.privateKeyPem?.fill(0)
                existingPriv?.fill(0)
                throw cancelled
            } catch (e: CloudApiException) {
                generatedKey?.privateKeyPem?.fill(0)
                existingPriv?.fill(0)
                if (gen == sessionGeneration) {
                    if (e.status == 401) {
                        val linkedHostIds = hosts.map { it.hostId }.toSet()
                        syncing = false
                        sessionGeneration++
                        clearLocalSession()
                        app.connections.revokeCloudHosts(current.serverUrl, linkedHostIds, current.token)
                        app.pushManager.sync()
                        error = "Your Modex Cloud session expired. Sign in again."
                    } else {
                        error = e.message ?: "Could not refresh Modex Cloud account."
                    }
                }
            } catch (e: Exception) {
                generatedKey?.privateKeyPem?.fill(0)
                existingPriv?.fill(0)
                if (gen == sessionGeneration) {
                    error = e.message?.takeIf { it.isNotBlank() } ?: "Could not reach Modex Cloud."
                }
            } finally {
                if (gen == sessionGeneration) syncing = false
            }
        }
    }

    fun unlinkHost(hostId: String) {
        val current = session ?: return
        if (syncing) return
        val gen = sessionGeneration
        syncing = true
        error = ""
        refreshJob?.cancel()
        refreshJob = scope.launch {
            try {
                val nextHosts = withContext(Dispatchers.IO) {
                    CloudApiClient.unlinkHost(current.serverUrl, current.token, hostId)
                    CloudApiClient.fetchHosts(current.serverUrl, current.token)
                }
                if (gen == sessionGeneration) {
                    hosts = nextHosts
                    hostsFromCache = false
                    hasSyncedHosts = true
                    persistSessionAsync(current, devicePrivateKey?.copyOf(), devicePublicKeyLine, nextHosts, gen)
                    app.connections.revokeCloudHostById(current.serverUrl, hostId)
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (e: Exception) {
                if (gen == sessionGeneration) {
                    error = e.message?.takeIf { it.isNotBlank() } ?: "Could not unlink computer."
                }
            } finally {
                if (gen == sessionGeneration) syncing = false
            }
        }
    }

    fun signOut() {
        val current = session
        val linkedHostIds = hosts.map { it.hostId }.toSet()
        sessionGeneration++
        authJob?.cancel()
        authJob = null
        refreshJob?.cancel()
        refreshJob = null
        providersJob?.cancel()
        providersJob = null
        loading = false
        syncing = false
        clearLocalSession()
        app.connections.revokeCloudHosts(
            serverUrl = current?.serverUrl.orEmpty(),
            linkedHostIds = linkedHostIds,
            revokedToken = current?.token.orEmpty(),
        )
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
        hasSyncedHosts = false
        hostsFromCache = false
        error = ""
        loading = false
        syncing = false
        devicePrivateKey?.fill(0)
        devicePrivateKey = null
        devicePublicKeyLine = ""
        scope.launch(persistDispatcher + NonCancellable) {
            runCatching { store.clear() }
        }
    }

    internal fun copyDevicePrivateKey(): ByteArray? = devicePrivateKey?.copyOf()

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
