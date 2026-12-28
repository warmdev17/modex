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
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONObject

/** Manages the signed-in Modex Cloud account, on-device Ed25519 SSH key, and synced Cloud hosts. */
internal class CloudAccountManager(private val app: ModexApplication) {
    private val store = SavedHost(app, "cloud_account")
    private val oauthPendingStore = SavedHost(app, "cloud_oauth_pending")
    private var pendingOAuthState: PendingOAuthState? = null
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val persistDispatcher = Dispatchers.IO.limitedParallelism(1)

    private var authJob: Job? = null
    private var refreshJob: Job? = null
    private var providersJob: Job? = null
    private var signOutJob: Job? = null
    @Volatile private var sessionGeneration = 0L
    private var lastRequestedProvidersUrl = ""

    var session by mutableStateOf<CloudSession?>(null); private set
    var hosts by mutableStateOf<List<CloudHostInfo>>(emptyList()); private set
    var sshKeys by mutableStateOf<List<CloudSshKeyInfo>>(emptyList()); private set
    var revokingKeys by mutableStateOf(false); private set
    var hasSyncedHosts by mutableStateOf(false); private set
    var hostsFromCache by mutableStateOf(false); private set
    var providers by mutableStateOf(CloudAuthProviders()); private set
    var loading by mutableStateOf(false); private set
    var syncing by mutableStateOf(false); private set
    var error by mutableStateOf(""); private set
    var errorIsOffline by mutableStateOf(false); private set
    var pendingOAuthServerUrl by mutableStateOf(""); private set
    internal var sessionStoreReadable by mutableStateOf(false); private set

    fun clearError() {
        error = ""
        errorIsOffline = false
    }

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

    fun prepareOAuth(serverUrl: String, provider: String = ""): String? {
        val base = normalizeCloudServerUrl(serverUrl)
        if (!validCloudServerUrl(base)) {
            error = "Enter a valid https:// Modex Cloud URL."
            return null
        }
        val state = PendingOAuthState(
            serverUrl = base,
            nonce = generateOAuthClientState(),
            expiresAtMs = System.currentTimeMillis() + 10L * 60L * 1000L,
        )
        pendingOAuthState = state
        pendingOAuthServerUrl = base
        runCatching { oauthPendingStore.save(state.toJson()) }
        error = ""
        return if (provider.isNotBlank()) buildOAuthStartUrl(base, provider, state.nonce) else base
    }

    fun completeOAuthTicket(ticket: String, returnedClientState: String = "") {
        if (ticket.isBlank()) return
        val pending = pendingOAuthState ?: runCatching {
            readPendingOAuthState(oauthPendingStore.load())
        }.getOrNull()
        pendingOAuthState = null
        pendingOAuthServerUrl = ""
        runCatching { oauthPendingStore.clear() }
        val base = verifyPendingOAuthCallback(
            pending = pending,
            hasActiveSession = session != null,
            returnedClientState = returnedClientState,
        )
        if (base == null) {
            errorIsOffline = false
            error = if (session != null) {
                trNow("Sign out before switching Modex Cloud accounts.", "Hãy đăng xuất trước khi đổi tài khoản Modex Cloud.")
            } else {
                trNow("OAuth sign-in request expired or did not match. Please try again.", "Phiên đăng nhập OAuth đã hết hạn hoặc không khớp. Vui lòng thử lại.")
            }
            return
        }
        authenticate(base) { resolved ->
            CloudApiClient.exchangeOAuthTicket(resolved, ticket, deviceLabel())
        }
    }

    private fun authenticate(serverUrl: String, call: (String) -> Pair<String, CloudAccountProfile>) {
        if (loading) return
        val base = normalizeCloudServerUrl(serverUrl)
        if (!validCloudServerUrl(base)) {
            errorIsOffline = false
            error = "Enter a valid https:// Modex Cloud URL."
            return
        }
        val initialNet = app.refreshNetworkStatusNow()
        if (!initialNet.hasValidatedInternet) {
            errorIsOffline = true
            error = formatCloudError(null, initialNet, trNow("No internet access.", "Không có truy cập Internet."))
            return
        }
        var activeGen = sessionGeneration
        val existingPriv = devicePrivateKey?.copyOf()
        val existingPub = devicePublicKeyLine
        val existingFp = session?.deviceKeyFingerprint.orEmpty()
        loading = true
        error = ""
        errorIsOffline = false
        authJob?.cancel()
        val pendingSignOut = signOutJob
        authJob = scope.launch {
            var keyForIo: GeneratedSshKey? = null
            try {
                if (pendingSignOut != null && pendingSignOut.isActive) {
                    withTimeoutOrNull(5_000L) { pendingSignOut.join() }
                }
                val outcome = withContext(Dispatchers.IO) {
                    val (token, profile) = call(base)
                    val resolvedKey = resolveOrGenerateDeviceKey(existingPriv, existingPub, existingFp)
                    keyForIo = resolvedKey.first
                    val (keyId, fp) = CloudApiClient.uploadSshKey(base, token, deviceLabel(), resolvedKey.first.publicKeyLine)
                    val freshProfile = runCatching { CloudApiClient.fetchAccount(base, token) }.getOrDefault(profile)
                    val fetchedKeys = runCatching { CloudApiClient.fetchSshKeys(base, token) }.getOrNull()
                    val hostsResult = runCatching { CloudApiClient.fetchHosts(base, token) }
                    hostsResult.exceptionOrNull()?.let { if (it is CancellationException) throw it }
                    Triple(CloudSession(base, token, freshProfile, keyId, fp) to hostsResult, resolvedKey, fetchedKeys)
                }
                val (resolvedSession, hostsResult) = outcome.first
                val (resolvedKey, generatedFresh) = outcome.second
                val fetchedKeys = outcome.third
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
                if (fetchedKeys != null) {
                    sshKeys = fetchedKeys
                }
                val syncedHosts = hostsResult.getOrNull()
                if (syncedHosts != null) {
                    hosts = syncedHosts
                    hostsFromCache = false
                    hasSyncedHosts = true
                    error = ""
                    errorIsOffline = false
                    persistSessionAsync(resolvedSession, persistCopy, devicePublicKeyLine, syncedHosts, activeGen)
                } else {
                    hosts = emptyList()
                    hostsFromCache = false
                    hasSyncedHosts = false
                    val errNet = app.refreshNetworkStatusNow()
                    errorIsOffline = !errNet.hasValidatedInternet
                    error = formatCloudError(
                        hostsResult.exceptionOrNull(),
                        errNet,
                        trNow("Could not load your linked computers.", "Không thể tải danh sách máy tính đã liên kết."),
                    )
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
                    val errNet = app.refreshNetworkStatusNow()
                    errorIsOffline = !errNet.hasValidatedInternet
                    error = formatCloudError(
                        e,
                        errNet,
                        trNow("Could not sign in to Modex Cloud.", "Không thể đăng nhập Modex Cloud."),
                    )
                }
            } finally {
                existingPriv?.fill(0)
                if (activeGen == sessionGeneration) loading = false
            }
        }
    }

    fun refresh() {
        val current = session ?: return
        if (syncing) return
        val initialNet = app.refreshNetworkStatusNow()
        if (!initialNet.hasValidatedInternet) {
            errorIsOffline = true
            error = formatCloudError(null, initialNet, trNow("No internet access.", "Không có truy cập Internet."))
            if (hosts.isNotEmpty()) hostsFromCache = true
            return
        }
        val gen = sessionGeneration
        val existingPriv = devicePrivateKey?.copyOf()
        val existingPub = devicePublicKeyLine
        val existingFp = current.deviceKeyFingerprint
        syncing = true
        error = ""
        errorIsOffline = false
        refreshJob?.cancel()
        refreshJob = scope.launch {
            var generatedKey: GeneratedSshKey? = null
            try {
                val outcome = withContext(Dispatchers.IO) {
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
                    val fetchedKeys = runCatching { CloudApiClient.fetchSshKeys(current.serverUrl, current.token) }.getOrNull()
                    val list = CloudApiClient.fetchHosts(current.serverUrl, current.token)
                    Pair(
                        Triple(current.copy(profile = profile, deviceKeyId = keyId, deviceKeyFingerprint = fp), list, maybeKey?.let { it to generatedFresh }),
                        fetchedKeys,
                    )
                }
                val (updatedSession, updatedHosts, freshKeyPair) = outcome.first
                val fetchedKeys = outcome.second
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
                if (fetchedKeys != null) {
                    sshKeys = fetchedKeys
                }
                persistSessionAsync(updatedSession, devicePrivateKey?.copyOf(), devicePublicKeyLine, updatedHosts, gen)
                hosts = updatedHosts
                hostsFromCache = false
                hasSyncedHosts = true
                error = ""
                errorIsOffline = false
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
                        errorIsOffline = false
                        error = trNow(
                            "Your Modex Cloud session expired. Sign in again.",
                            "Phiên Modex Cloud đã hết hạn. Vui lòng đăng nhập lại.",
                        )
                    } else {
                        val errNet = app.refreshNetworkStatusNow()
                        errorIsOffline = !errNet.hasValidatedInternet
                        error = formatCloudError(
                            e,
                            errNet,
                            trNow("Could not refresh Modex Cloud account.", "Không thể làm mới tài khoản Modex Cloud."),
                        )
                    }
                }
            } catch (e: Exception) {
                generatedKey?.privateKeyPem?.fill(0)
                existingPriv?.fill(0)
                if (gen == sessionGeneration) {
                    val errNet = app.refreshNetworkStatusNow()
                    errorIsOffline = !errNet.hasValidatedInternet
                    error = formatCloudError(
                        e,
                        errNet,
                        trNow("Could not reach Modex Cloud.", "Không thể kết nối tới Modex Cloud."),
                    )
                }
            } finally {
                if (gen == sessionGeneration) syncing = false
            }
        }
    }

    fun unlinkHost(hostId: String) {
        val current = session ?: return
        if (syncing) return
        val initialNet = app.refreshNetworkStatusNow()
        if (!initialNet.hasValidatedInternet) {
            errorIsOffline = true
            error = formatCloudError(null, initialNet, trNow("No internet access.", "Không có truy cập Internet."))
            return
        }
        val gen = sessionGeneration
        syncing = true
        error = ""
        errorIsOffline = false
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
                    val errNet = app.refreshNetworkStatusNow()
                    errorIsOffline = !errNet.hasValidatedInternet
                    error = formatCloudError(
                        e,
                        errNet,
                        trNow("Could not unlink computer.", "Không thể hủy liên kết máy tính."),
                    )
                }
            } finally {
                if (gen == sessionGeneration) syncing = false
            }
        }
    }

    fun revokeSshKey(keyId: String) {
        val cleanId = keyId.trim()
        if (cleanId.isEmpty()) return
        revokeSshKeysInternal(listOf(cleanId))
    }

    fun revokeOtherSshKeys() {
        val current = session ?: return
        val targets = staleAuthorizedSshKeys(sshKeys, current.deviceKeyId, current.deviceKeyFingerprint).map { it.id }
        if (targets.isEmpty()) return
        revokeSshKeysInternal(targets)
    }

    private fun revokeSshKeysInternal(targetIds: List<String>) {
        val current = session ?: return
        if (revokingKeys) return
        val initialNet = app.refreshNetworkStatusNow()
        if (!initialNet.hasValidatedInternet) {
            errorIsOffline = true
            error = formatCloudError(null, initialNet, trNow("No internet access.", "Không có truy cập Internet."))
            return
        }
        val gen = sessionGeneration
        val linkedHostIds = hosts.map { it.hostId }.toSet()
        revokingKeys = true
        error = ""
        errorIsOffline = false
        scope.launch {
            try {
                val (freshProfile, freshKeys) = withContext(Dispatchers.IO) {
                    for (id in targetIds) {
                        CloudApiClient.deleteSshKeyChecked(current.serverUrl, current.token, id)
                    }
                    val profile = CloudApiClient.fetchAccount(current.serverUrl, current.token)
                    val keys = CloudApiClient.fetchSshKeys(current.serverUrl, current.token)
                    profile to keys
                }
                if (gen == sessionGeneration) {
                    sshKeys = freshKeys
                    val updated = (session ?: current).copy(profile = freshProfile)
                    persistSessionAsync(updated, devicePrivateKey?.copyOf(), devicePublicKeyLine, hosts, gen)
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (e: CloudApiException) {
                if (gen == sessionGeneration) {
                    if (e.status == 401) {
                        revokingKeys = false
                        sessionGeneration++
                        clearLocalSession()
                        app.connections.revokeCloudHosts(current.serverUrl, linkedHostIds, current.token)
                        app.pushManager.sync()
                        errorIsOffline = false
                        error = trNow(
                            "Your Modex Cloud session expired. Sign in again.",
                            "Phiên Modex Cloud đã hết hạn. Vui lòng đăng nhập lại.",
                        )
                    } else {
                        val errNet = app.refreshNetworkStatusNow()
                        errorIsOffline = !errNet.hasValidatedInternet
                        error = formatCloudError(
                            e,
                            errNet,
                            trNow("Could not revoke SSH key.", "Không thể thu hồi khóa SSH."),
                        )
                    }
                }
            } catch (e: Exception) {
                if (gen == sessionGeneration) {
                    val errNet = app.refreshNetworkStatusNow()
                    errorIsOffline = !errNet.hasValidatedInternet
                    error = formatCloudError(
                        e,
                        errNet,
                        trNow("Could not revoke SSH key.", "Không thể thu hồi khóa SSH."),
                    )
                }
            } finally {
                if (gen == sessionGeneration) revokingKeys = false
            }
        }
    }

    fun signOut() {
        val current = session
        if (current != null) {
            val net = app.refreshNetworkStatusNow()
            if (!net.hasValidatedInternet) {
                errorIsOffline = true
                error = formatCloudError(null, net, trNow("No internet access.", "Không có truy cập Internet."))
                return
            }
        }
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
            signOutJob = scope.launch(Dispatchers.IO + NonCancellable) {
                // Revoke device SSH key FIRST (never blocked behind pushManager.syncMutex)
                // and BEFORE logout invalidates the bearer token.
                val targetKeyId = current.deviceKeyId.trim().ifEmpty {
                    val fp = current.deviceKeyFingerprint.trim()
                    if (fp.isEmpty()) "" else {
                        runCatching { CloudApiClient.fetchSshKeys(current.serverUrl, current.token) }
                            .getOrDefault(emptyList())
                            .firstOrNull { it.fingerprint == fp }
                            ?.id
                            .orEmpty()
                    }
                }
                if (targetKeyId.isNotEmpty()) {
                    CloudApiClient.deleteSshKey(current.serverUrl, current.token, targetKeyId)
                }
                withTimeoutOrNull(4_000L) {
                    app.pushManager.unregisterEndpointNow(current.serverUrl, current.token)
                }
                CloudApiClient.logout(current.serverUrl, current.token)
                app.pushManager.sync()
            }
        }
    }

    private fun clearLocalSession() {
        session = null
        hosts = emptyList()
        sshKeys = emptyList()
        revokingKeys = false
        hasSyncedHosts = false
        hostsFromCache = false
        error = ""
        errorIsOffline = false
        loading = false
        syncing = false
        devicePrivateKey?.fill(0)
        devicePrivateKey = null
        devicePublicKeyLine = ""
        pendingOAuthState = null
        pendingOAuthServerUrl = ""
        AttachmentImageMemoryCache.clear()
        clearTransientHostCaches(app.cacheDir)
        clearDownloadLedger(app)
        scope.launch(persistDispatcher + NonCancellable) {
            runCatching { store.clear() }
            runCatching { oauthPendingStore.clear() }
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
