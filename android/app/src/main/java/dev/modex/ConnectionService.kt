package dev.modex

import android.app.*
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.Network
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

class ModexApplication : Application(), ViewModelStoreOwner {
    var session: ModexViewModel? = null
    internal val sessions = java.util.concurrent.ConcurrentHashMap<String, ModexViewModel>()
    internal val appPrefs by lazy { AppPreferences(this) }
    internal val promptSnippets by lazy { PromptSnippetStore(this) }
    internal val connections by lazy { ConnectionManager(this) }
    internal val cloudAccount by lazy { CloudAccountManager(this) }
    internal val appUpdater by lazy { AppUpdateManager(this) }
    internal val notifier by lazy { ModexNotifier(this) }
    internal val pushManager by lazy { CloudPushManager(this) }
    var activityResumed by mutableStateOf(false)
    var foregroundHostId by mutableStateOf("")
    var foregroundThreadId by mutableStateOf("")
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

    internal fun stopConnectionServiceIfIdle() {
        if (!keepConnectionService(sessions.values.map { it.connected to (it.connecting || it.reconnecting) }))
            stopService(Intent(this, ConnectionService::class.java))
    }
    private var networkCallback: ConnectivityManager.NetworkCallback? = null

    private fun installNetworkMonitor() {
        runCatching {
            val cm = getSystemService(ConnectivityManager::class.java) ?: return
            val mainHandler = Handler(Looper.getMainLooper())
            val initialHandle = cm.activeNetwork?.networkHandle ?: -1L
            val callback = object : ConnectivityManager.NetworkCallback() {
                @Volatile private var activeHandle: Long = initialHandle
                override fun onAvailable(network: Network) {
                    val handle = network.networkHandle
                    val previous = activeHandle
                    activeHandle = handle
                    if (previous != handle && appInForeground) {
                        mainHandler.post { if (appInForeground && sessions.isNotEmpty()) connections.onNetworkChanged() }
                    }
                }
                override fun onLost(network: Network) {
                    if (activeHandle == network.networkHandle) {
                        activeHandle = -1L
                    }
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
    override val viewModelStore = ViewModelStore()
}

class ConnectionService : Service() {
    override fun onCreate() {
        super.onCreate()
        val lang = ModexI18n.current()
        val manager = getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(
            NotificationChannel("connection", trNow("Host connection", "Kết nối máy chủ", lang), NotificationManager.IMPORTANCE_LOW),
        )
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val disconnect = PendingIntent.getService(this, 1, Intent(this, ConnectionService::class.java).setAction("disconnect"), PendingIntent.FLAG_IMMUTABLE)
        val app = application as? ModexApplication
        val notifAccent = if (app != null) systemNotificationAccentArgb(app, app.appPrefs.accentId) else 0xFF1E66F5.toInt()
        val notification = Notification.Builder(this, "connection").setSmallIcon(R.drawable.ic_stat_modex)
            .setColor(notifAccent)
            .setCategory(Notification.CATEGORY_SERVICE)
            .setGroup(CONNECTION_NOTIFICATION_GROUP)
            .setGroupAlertBehavior(Notification.GROUP_ALERT_SUMMARY)
            .setContentTitle(trNow("Modex connections", "Kết nối Modex", lang))
            .setContentText(trNow("Your host keeps working. Tap to return to chat.", "Máy chủ vẫn đang chạy nền. Chạm để quay lại phiên chat.", lang))
            .setContentIntent(open).setOngoing(true)
            .addAction(Notification.Action.Builder(null, trNow("Disconnect all", "Ngắt tất cả", lang), disconnect).build()).build()
        if (Build.VERSION.SDK_INT >= 29) startForeground(1, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
        else startForeground(1, notification)
    }
    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == "disconnect") (application as ModexApplication).disconnectAll()
        return START_NOT_STICKY
    }
    override fun onBind(intent: Intent?): IBinder? = null
    override fun onTimeout(startId: Int, fgsType: Int) { (application as ModexApplication).disconnectAll(); stopSelf() }
}
