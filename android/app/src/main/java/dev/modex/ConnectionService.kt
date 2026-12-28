package dev.modex

import android.annotation.SuppressLint
import android.app.*
import android.content.ComponentCallbacks2
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.core.content.pm.PackageInfoCompat
import androidx.lifecycle.ViewModelStore
import androidx.lifecycle.ViewModelStoreOwner
import java.io.File

internal enum class DeviceNetworkStatus {
    ONLINE,
    NO_NETWORK,
    NO_INTERNET,
    CAPTIVE_PORTAL,
    ;

    val hasValidatedInternet: Boolean get() = this == ONLINE
    val hasAnyNetwork: Boolean get() = this != NO_NETWORK
}

internal fun resolveDeviceNetworkStatus(
    hasActiveNetwork: Boolean,
    hasInternetCapability: Boolean,
    isValidated: Boolean,
    isCaptivePortal: Boolean,
): DeviceNetworkStatus = when {
    !hasActiveNetwork || !hasInternetCapability -> DeviceNetworkStatus.NO_NETWORK
    isCaptivePortal -> DeviceNetworkStatus.CAPTIVE_PORTAL
    !isValidated -> DeviceNetworkStatus.NO_INTERNET
    else -> DeviceNetworkStatus.ONLINE
}

internal object NetworkStatusSnapshot {
    @Volatile var current: DeviceNetworkStatus = DeviceNetworkStatus.ONLINE
}

class ModexApplication : Application(), ViewModelStoreOwner {
    var session: ModexViewModel? = null
    internal val sessions = java.util.concurrent.ConcurrentHashMap<String, ModexViewModel>()
    internal val appPrefs by lazy { AppPreferences(this) }
    internal val promptSnippets by lazy { PromptSnippetStore(this) }
    internal val messageBookmarks by lazy { MessageBookmarkStore(this) }
    internal val connections by lazy { ConnectionManager(this) }
    internal val cloudAccount by lazy { CloudAccountManager(this) }
    internal val appUpdater by lazy { AppUpdateManager(this) }
    internal val notifier by lazy { ModexNotifier(this) }
    internal val pushManager by lazy { CloudPushManager(this) }
    var activityResumed by mutableStateOf(false)
    var foregroundHostId by mutableStateOf("")
    var foregroundThreadId by mutableStateOf("")
    internal var networkStatus by mutableStateOf(DeviceNetworkStatus.ONLINE); private set
    internal val hasValidatedInternet: Boolean get() = NetworkStatusSnapshot.current.hasValidatedInternet
    internal var pendingNotificationTarget by mutableStateOf<NotificationTarget?>(null)

    @Volatile internal var appInForeground: Boolean = false
    @Volatile internal var foregroundActivityResumed: Boolean = false
    @Volatile internal var currentForegroundHostId: String = ""
    @Volatile internal var currentForegroundThreadId: String = ""

    internal fun updateForegroundPresence(resumed: Boolean = foregroundActivityResumed, hostId: String = currentForegroundHostId, threadId: String = currentForegroundThreadId) {
        foregroundActivityResumed = resumed
        currentForegroundHostId = hostId
        currentForegroundThreadId = threadId
        activityResumed = resumed
        foregroundHostId = hostId
        foregroundThreadId = threadId
    }

    @SuppressLint("ImplicitSamInstance") // Lint false positive: stopService matches Intent by component, not object identity.
    internal fun stopConnectionServiceIfIdle() {
        if (!keepConnectionService(sessions.values.map { it.connected to (it.connecting || it.reconnecting) }))
            stopService(Intent(this, ConnectionService::class.java))
    }

    private val mainHandler by lazy { Handler(Looper.getMainLooper()) }
    private val connectionNotificationLock = Any()
    private var nextServiceToken: Long = 0L
    private var activeServiceToken: Long = 0L
    private var connectionServiceRunning = false
    private var lastConnectionNotificationFingerprint: String? = null
    private var lastConnectionNotificationState: LiveTurnNotificationState? = null
    private var lastConnectionChannelLang: ResolvedLanguage? = null
    private var pendingNotificationFlushScheduled = false
    private val notificationFlushRunnable = Runnable { flushConnectionNotificationOnMain() }

    private fun collectLiveTurnCandidates(): List<LiveTurnCandidate> {
        val fgHost = currentForegroundHostId
        val fgThread = currentForegroundThreadId
        return sessions.entries.flatMap { (profileId, vm) ->
            val running = vm.runningThreads
            if (running.isEmpty()) return@flatMap emptyList()
            val conn = vm.savedConnection
            val relayHostId = conn?.relayHostId.orEmpty()
            val hostName = connections.hostDisplayName(profileId, relayHostId, conn?.host.orEmpty())
            val fallbackAgent = defaultChatAgent(vm.backendCapabilities)
            val selectedThread = vm.selected
            val titlesSnap = vm.titles
            val agentsSnap = vm.threadAgents
            val isFgHost = fgHost.isNotBlank() &&
                connections.isSameOrAliasForegroundHost(fgHost, profileId, relayHostId)
            val isConnected = vm.connected
            val isBusy = vm.busy
            val isStoppingSelected = vm.stopping
            val isHistoryLoading = vm.historyLoading
            val isSwitching = vm.switching()
            running.mapNotNull { threadId ->
                val exec = vm.sessions.executionFor(threadId) ?: return@mapNotNull null
                val isSelected = threadId == selectedThread
                val isStopping = isSelected && isStoppingSelected
                val canStop = shouldAllowNotificationStop(
                    connected = isConnected,
                    selectedThreadId = selectedThread,
                    targetThreadId = threadId,
                    busy = isBusy,
                    stopping = isStopping,
                    historyLoading = isHistoryLoading,
                    switching = isSwitching,
                    activeTurnId = exec.turnId,
                    expectedTurnId = exec.turnId,
                )
                LiveTurnCandidate(
                    profileId = profileId,
                    hostName = hostName,
                    relayHostId = relayHostId,
                    threadId = threadId,
                    turnId = exec.turnId,
                    title = titlesSnap[threadId].orEmpty(),
                    agent = agentsSnap[threadId] ?: legacyInferAgentFromThreadId(threadId, fallbackAgent),
                    phase = exec.phase,
                    activeSubagents = exec.activeSubagents,
                    startedAtMs = exec.startedAtMs ?: 0L,
                    isForeground = isFgHost && fgThread.isNotBlank() && fgThread == threadId,
                    stopping = isStopping,
                    canStop = canStop,
                )
            }
        }
    }

    internal fun prepareConnectionNotification(
        context: Context,
        lang: ResolvedLanguage = ModexI18n.current(),
    ): Pair<Notification, LiveTurnNotificationState> = synchronized(connectionNotificationLock) {
        val accentArgb = systemNotificationAccentArgb(this, appPrefs.accentId)
        val state = buildLiveTurnNotificationState(collectLiveTurnCandidates(), lang, accentArgb)
        buildConnectionNotification(context, state, lang, accentArgb) to state
    }

    internal fun markConnectionServiceStarted(
        lang: ResolvedLanguage,
        state: LiveTurnNotificationState,
    ): Long {
        val token: Long
        synchronized(connectionNotificationLock) {
            token = ++nextServiceToken
            activeServiceToken = token
            connectionServiceRunning = true
            lastConnectionChannelLang = lang
            lastConnectionNotificationFingerprint = state.fingerprint
            lastConnectionNotificationState = state
        }
        refreshConnectionNotification()
        return token
    }

    internal fun markConnectionServiceStopped(token: Long) {
        synchronized(connectionNotificationLock) {
            if (token == 0L || token != activeServiceToken) return
            activeServiceToken = 0L
            connectionServiceRunning = false
            lastConnectionNotificationFingerprint = null
            lastConnectionNotificationState = null
            lastConnectionChannelLang = null
            if (pendingNotificationFlushScheduled) {
                pendingNotificationFlushScheduled = false
                mainHandler.removeCallbacks(notificationFlushRunnable)
            }
        }
    }

    internal fun refreshConnectionNotification() {
        if (Looper.myLooper() != Looper.getMainLooper()) {
            mainHandler.post { refreshConnectionNotification() }
            return
        }
        val lang: ResolvedLanguage
        val accentArgb: Int
        val state: LiveTurnNotificationState
        val prevLang: ResolvedLanguage?
        val token: Long
        synchronized(connectionNotificationLock) {
            if (!connectionServiceRunning) return
            val shouldKeep = keepConnectionService(
                sessions.values.map { it.connected to (it.connecting || it.reconnecting) },
            )
            if (!shouldKeep) return
            lang = ModexI18n.current()
            accentArgb = systemNotificationAccentArgb(this, appPrefs.accentId)
            state = buildLiveTurnNotificationState(collectLiveTurnCandidates(), lang, accentArgb)
            if (state.fingerprint == lastConnectionNotificationFingerprint && lang == lastConnectionChannelLang) {
                if (pendingNotificationFlushScheduled) {
                    pendingNotificationFlushScheduled = false
                    mainHandler.removeCallbacks(notificationFlushRunnable)
                }
                return
            }
            if (!isUrgentLiveTurnTransition(lastConnectionNotificationState, state)) {
                if (!pendingNotificationFlushScheduled) {
                    pendingNotificationFlushScheduled = true
                    mainHandler.postDelayed(notificationFlushRunnable, CONNECTION_NOTIFICATION_COALESCE_MS)
                }
                return
            }
            if (pendingNotificationFlushScheduled) {
                pendingNotificationFlushScheduled = false
                mainHandler.removeCallbacks(notificationFlushRunnable)
            }
            prevLang = lastConnectionChannelLang
            token = activeServiceToken
        }
        postConnectionNotification(token, state, lang, accentArgb, prevLang)
    }

    private fun flushConnectionNotificationOnMain() {
        val lang: ResolvedLanguage
        val accentArgb: Int
        val state: LiveTurnNotificationState
        val prevLang: ResolvedLanguage?
        val token: Long
        synchronized(connectionNotificationLock) {
            pendingNotificationFlushScheduled = false
            if (!connectionServiceRunning) return
            val shouldKeep = keepConnectionService(
                sessions.values.map { it.connected to (it.connecting || it.reconnecting) },
            )
            if (!shouldKeep) return
            lang = ModexI18n.current()
            accentArgb = systemNotificationAccentArgb(this, appPrefs.accentId)
            state = buildLiveTurnNotificationState(collectLiveTurnCandidates(), lang, accentArgb)
            if (state.fingerprint == lastConnectionNotificationFingerprint && lang == lastConnectionChannelLang) {
                return
            }
            prevLang = lastConnectionChannelLang
            token = activeServiceToken
        }
        postConnectionNotification(token, state, lang, accentArgb, prevLang)
    }

    private fun postConnectionNotification(
        token: Long,
        state: LiveTurnNotificationState,
        lang: ResolvedLanguage,
        accentArgb: Int,
        prevLang: ResolvedLanguage?,
    ) {
        val manager = getSystemService(NotificationManager::class.java) ?: return
        if (lang != prevLang) {
            ensureConnectionChannel(manager, lang)
        }
        val notification = buildConnectionNotification(this, state, lang, accentArgb)
        val notified = runCatching { manager.notify(CONNECTION_NOTIFICATION_ID, notification) }.isSuccess
        synchronized(connectionNotificationLock) {
            if (token == activeServiceToken && connectionServiceRunning) {
                if (lang != prevLang) lastConnectionChannelLang = lang
                if (notified) {
                    lastConnectionNotificationFingerprint = state.fingerprint
                    lastConnectionNotificationState = state
                }
            }
        }
    }
    private var networkCallback: ConnectivityManager.NetworkCallback? = null

    private fun applyNetworkStatus(next: DeviceNetworkStatus, triggerCloudRefresh: Boolean = false) {
        val prev = NetworkStatusSnapshot.current
        NetworkStatusSnapshot.current = next
        val updateUi = {
            networkStatus = next
            if (
                triggerCloudRefresh &&
                prev != DeviceNetworkStatus.ONLINE &&
                next == DeviceNetworkStatus.ONLINE &&
                appInForeground
            ) {
                if (cloudAccount.session != null && (cloudAccount.error.isNotBlank() || cloudAccount.hostsFromCache)) {
                    cloudAccount.refresh()
                }
                if (sessions.isNotEmpty()) {
                    connections.onNetworkChanged()
                }
            }
        }
        if (Looper.myLooper() == Looper.getMainLooper()) {
            updateUi()
        } else {
            mainHandler.post(updateUi)
        }
    }

    internal fun refreshNetworkStatusNow(): DeviceNetworkStatus {
        val next = runCatching {
            val cm = getSystemService(ConnectivityManager::class.java) ?: return@runCatching NetworkStatusSnapshot.current
            val active = cm.activeNetwork
            val caps = active?.let { cm.getNetworkCapabilities(it) }
            if (active == null || caps == null) {
                DeviceNetworkStatus.NO_NETWORK
            } else {
                resolveDeviceNetworkStatus(
                    hasActiveNetwork = true,
                    hasInternetCapability = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET),
                    isValidated = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED),
                    isCaptivePortal = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_CAPTIVE_PORTAL),
                )
            }
        }.getOrElse { NetworkStatusSnapshot.current }
        applyNetworkStatus(next, triggerCloudRefresh = false)
        return next
    }

    private fun installNetworkMonitor() {
        runCatching {
            val cm = getSystemService(ConnectivityManager::class.java) ?: return
            refreshNetworkStatusNow()
            val initialHandle = cm.activeNetwork?.networkHandle ?: -1L
            val callback = object : ConnectivityManager.NetworkCallback() {
                @Volatile private var activeHandle: Long = initialHandle
                override fun onAvailable(network: Network) {
                    val handle = network.networkHandle
                    val previous = activeHandle
                    activeHandle = handle
                    val caps = runCatching { cm.getNetworkCapabilities(network) }.getOrNull()
                    if (caps != null) {
                        val next = resolveDeviceNetworkStatus(
                            hasActiveNetwork = true,
                            hasInternetCapability = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET),
                            isValidated = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED),
                            isCaptivePortal = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_CAPTIVE_PORTAL),
                        )
                        applyNetworkStatus(next, triggerCloudRefresh = true)
                    } else {
                        mainHandler.post { refreshNetworkStatusNow() }
                    }
                    if (previous != handle && appInForeground) {
                        mainHandler.post { if (appInForeground && sessions.isNotEmpty()) connections.onNetworkChanged() }
                    }
                }
                override fun onCapabilitiesChanged(network: Network, networkCapabilities: NetworkCapabilities) {
                    val next = resolveDeviceNetworkStatus(
                        hasActiveNetwork = true,
                        hasInternetCapability = networkCapabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET),
                        isValidated = networkCapabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED),
                        isCaptivePortal = networkCapabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_CAPTIVE_PORTAL),
                    )
                    applyNetworkStatus(next, triggerCloudRefresh = true)
                }
                override fun onLost(network: Network) {
                    if (activeHandle == network.networkHandle) {
                        activeHandle = -1L
                    }
                    mainHandler.post { refreshNetworkStatusNow() }
                }
            }
            cm.registerDefaultNetworkCallback(callback)
            networkCallback = callback
        }
    }

    internal fun disconnectAll() { sessions.values.toList().forEach { it.disconnect() } }
    override fun onCreate() {
        super.onCreate()
        CrashLog.install(this)
        appPrefs
        notifier.ensureChannels()
        if (cloudAccount.session == null && cloudAccount.sessionStoreReadable) {
            connections.purgeOrphanedCloudManagedHosts()
        }
        installNetworkMonitor()
        Thread({
            runCatching {
                pruneAttachmentPreviewCache(File(cacheDir, "attachment-preview"))
                val info = packageManager.getPackageInfo(packageName, 0)
                val verName = info.versionName.orEmpty().ifBlank { BuildConfig.VERSION_NAME }
                val verCode = PackageInfoCompat.getLongVersionCode(info)
                pruneInstalledUpdateApks(File(cacheDir, "app-updates"), verName, verCode)
            }
        }, "modex-cache-prune").apply {
            priority = Thread.MIN_PRIORITY
            isDaemon = true
            start()
        }
    }

    override fun onTrimMemory(level: Int) {
        super.onTrimMemory(level)
        if (level >= ComponentCallbacks2.TRIM_MEMORY_BACKGROUND) {
            AttachmentImageMemoryCache.clear()
            RelayClient.clearCache()
            Thread({
                runCatching {
                    pruneAttachmentPreviewCache(File(cacheDir, "attachment-preview"))
                }
            }, "modex-memory-trim").apply {
                priority = Thread.MIN_PRIORITY
                isDaemon = true
                start()
            }
        }
    }
    override val viewModelStore = ViewModelStore()
}

internal const val CONNECTION_NOTIFICATION_ID = 1
internal const val CONNECTION_NOTIFICATION_COALESCE_MS = 200L
internal const val CONNECTION_CHANNEL_ID = "connection"
internal const val ACTION_DISCONNECT_ALL = "disconnect"
internal const val ACTION_STOP_TURN = "dev.modex.action.STOP_TURN"
internal const val EXTRA_PROFILE_ID = "dev.modex.extra.PROFILE_ID"
internal const val EXTRA_THREAD_ID = "dev.modex.extra.THREAD_ID"
internal const val EXTRA_TURN_ID = "dev.modex.extra.TURN_ID"

private fun ensureConnectionChannel(manager: NotificationManager, lang: ResolvedLanguage) {
    manager.createNotificationChannel(
        NotificationChannel(
            CONNECTION_CHANNEL_ID,
            trNow("Host connection", "Kết nối máy chủ", lang),
            NotificationManager.IMPORTANCE_LOW,
        ),
    )
}

private fun buildConnectionNotification(
    context: Context,
    state: LiveTurnNotificationState,
    lang: ResolvedLanguage,
    accentArgb: Int,
): Notification {
    val openIntent = Intent(context, MainActivity::class.java).apply {
        flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
        if (state.active) {
            putExtra(EXTRA_NOTIFY_HOST_ID, state.profileId)
            putExtra(EXTRA_NOTIFY_RELAY_HOST_ID, state.relayHostId)
            putExtra(EXTRA_NOTIFY_THREAD_ID, state.threadId)
            putExtra("modex_thread", state.threadId)
        }
    }
    val openReqCode = if (state.active) {
        notificationIdForTag("conn-open:${state.profileId}:${state.threadId}")
    } else {
        0
    }
    val open = PendingIntent.getActivity(
        context,
        openReqCode,
        openIntent,
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )
    val disconnect = PendingIntent.getService(
        context,
        1,
        Intent(context, ConnectionService::class.java).setAction(ACTION_DISCONNECT_ALL),
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )
    val builder = Notification.Builder(context, CONNECTION_CHANNEL_ID)
        .setSmallIcon(R.drawable.ic_stat_modex)
        .setColor(accentArgb)
        .setCategory(if (state.active) Notification.CATEGORY_PROGRESS else Notification.CATEGORY_SERVICE)
        .setGroup(CONNECTION_NOTIFICATION_GROUP)
        .setGroupAlertBehavior(Notification.GROUP_ALERT_SUMMARY)
        .setOnlyAlertOnce(true)
        .setContentTitle(state.title)
        .setContentText(state.body)
        .setStyle(Notification.BigTextStyle().bigText(state.body))
        .setContentIntent(open)
        .setOngoing(true)
    if (state.active && state.startedAtMs > 0L && !state.stopping) {
        builder.setShowWhen(true)
            .setWhen(state.startedAtMs)
            .setUsesChronometer(true)
    } else {
        builder.setUsesChronometer(false)
            .setShowWhen(false)
    }
    if (state.active && state.indeterminateProgress && !state.stopping) {
        builder.setProgress(0, 0, true)
    }
    if (state.active && state.canStop) {
        val stopIntent = Intent(context, ConnectionService::class.java).apply {
            action = ACTION_STOP_TURN
            putExtra(EXTRA_PROFILE_ID, state.profileId)
            putExtra(EXTRA_THREAD_ID, state.threadId)
            putExtra(EXTRA_TURN_ID, state.turnId)
        }
        val stopReqCode = notificationIdForTag("conn-stop:${state.profileId}:${state.threadId}:${state.turnId}")
        val stopPending = PendingIntent.getService(
            context,
            stopReqCode,
            stopIntent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        builder.addAction(
            Notification.Action.Builder(
                null,
                trNow("Stop", "Dừng", lang),
                stopPending,
            ).build(),
        )
    }
    builder.addAction(
        Notification.Action.Builder(
            null,
            trNow("Disconnect all", "Ngắt tất cả", lang),
            disconnect,
        ).build(),
    )
    return builder.build()
}

class ConnectionService : Service() {
    private var serviceToken: Long = 0L

    override fun onCreate() {
        super.onCreate()
        val lang = ModexI18n.current()
        val manager = getSystemService(NotificationManager::class.java)
        ensureConnectionChannel(manager, lang)
        val app = application as? ModexApplication
        val (notification, state) = if (app != null) {
            app.prepareConnectionNotification(this, lang)
        } else {
            val defaultAccent = 0xFF1E66F5.toInt()
            val idleState = buildLiveTurnNotificationState(emptyList(), lang, defaultAccent)
            buildConnectionNotification(this, idleState, lang, defaultAccent) to idleState
        }
        if (Build.VERSION.SDK_INT >= 29) {
            startForeground(CONNECTION_NOTIFICATION_ID, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
        } else {
            startForeground(CONNECTION_NOTIFICATION_ID, notification)
        }
        serviceToken = app?.markConnectionServiceStarted(lang, state) ?: 0L
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val app = application as? ModexApplication ?: return START_NOT_STICKY
        when (intent?.action) {
            ACTION_DISCONNECT_ALL -> app.disconnectAll()
            ACTION_STOP_TURN -> handleStopTurnIntent(app, intent)
            else -> app.refreshConnectionNotification()
        }
        return START_NOT_STICKY
    }

    private fun handleStopTurnIntent(app: ModexApplication, intent: Intent) {
        val profileId = intent.getStringExtra(EXTRA_PROFILE_ID).orEmpty().trim()
        val threadId = intent.getStringExtra(EXTRA_THREAD_ID).orEmpty().trim()
        val turnId = intent.getStringExtra(EXTRA_TURN_ID).orEmpty().trim()
        if (profileId.isBlank() || threadId.isBlank()) {
            app.refreshConnectionNotification()
            return
        }
        val vm = app.sessions[profileId]
        if (vm != null && shouldAllowNotificationStop(
                connected = vm.connected,
                selectedThreadId = vm.selected,
                targetThreadId = threadId,
                busy = vm.busy,
                stopping = vm.stopping,
                historyLoading = vm.historyLoading,
                switching = vm.switching(),
                activeTurnId = vm.activeTurnId,
                expectedTurnId = turnId,
            )
        ) {
            vm.stop()
        }
        app.refreshConnectionNotification()
    }

    override fun onDestroy() {
        val token = serviceToken
        serviceToken = 0L
        if (token != 0L) {
            (application as? ModexApplication)?.markConnectionServiceStopped(token)
        }
        super.onDestroy()
    }

    override fun onBind(intent: Intent?): IBinder? = null
    override fun onTimeout(startId: Int, fgsType: Int) {
        (application as? ModexApplication)?.disconnectAll()
        stopSelf()
    }
}
