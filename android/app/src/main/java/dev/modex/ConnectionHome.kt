package dev.modex

import androidx.core.content.edit

import android.Manifest
import android.app.Activity
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectVerticalDragGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.contentDescription
import androidx.core.app.NotificationManagerCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner

internal enum class CloudHostsSectionState { LOADING_SKELETON, LOAD_ERROR, EMPTY, HOSTS }

internal fun resolveCloudHostsSectionState(
    hostsEmpty: Boolean,
    syncing: Boolean,
    hasSyncedHosts: Boolean,
    error: String,
): CloudHostsSectionState = when {
    !hostsEmpty -> CloudHostsSectionState.HOSTS
    syncing || (!hasSyncedHosts && error.isBlank()) -> CloudHostsSectionState.LOADING_SKELETON
    error.isNotBlank() -> CloudHostsSectionState.LOAD_ERROR
    else -> CloudHostsSectionState.EMPTY
}

internal fun shouldHideSavedHostUnderCloud(
    relayHostId: String,
    relayUrl: String,
    cloudSessionServerUrl: String?,
    cloudHostIds: Set<String>,
    hasSyncedHosts: Boolean,
    syncing: Boolean,
    error: String = "",
): Boolean {
    if (relayHostId.isBlank() || cloudSessionServerUrl.isNullOrBlank()) return false
    if (relayHostId in cloudHostIds) return true
    val awaitingFirstSync = syncing || (!hasSyncedHosts && error.isBlank())
    if (awaitingFirstSync) {
        return normalizeCloudServerUrl(relayUrl) == normalizeCloudServerUrl(cloudSessionServerUrl)
    }
    return false
}

internal enum class HomeFloatingNoticeTone { WARNING, DANGER }

internal data class HomeFloatingNotice(
    val key: String,
    val tone: HomeFloatingNoticeTone,
    val title: String,
    val message: String,
    val retryable: Boolean = false,
    val dismissible: Boolean = true,
)

internal fun resolveHomeFloatingNotice(
    page: String,
    networkStatus: DeviceNetworkStatus,
    offlineDismissedForStatus: DeviceNetworkStatus?,
    cloudError: String,
    cloudHostError: String,
    managerError: String,
): HomeFloatingNotice? {
    if (!networkStatus.hasValidatedInternet) {
        if (offlineDismissedForStatus == networkStatus) return null
        val (title, message) = when (networkStatus) {
            DeviceNetworkStatus.CAPTIVE_PORTAL -> trNow("Network login required", "Mạng cần đăng nhập") to trNow(
                "Mobile data may be out or Wi-Fi needs sign-in.",
                "Gói 4G/5G có thể đã hết hoặc Wi-Fi cần đăng nhập.",
            )
            DeviceNetworkStatus.NO_NETWORK -> trNow("No network connection", "Không có kết nối mạng") to trNow(
                "Turn on Wi-Fi or mobile data to sync and connect.",
                "Bật Wi-Fi hoặc dữ liệu di động để đồng bộ và kết nối.",
            )
            DeviceNetworkStatus.NO_INTERNET, DeviceNetworkStatus.ONLINE -> trNow("No internet access", "Không có truy cập Internet") to trNow(
                "Connected without internet. Check your data plan or Wi-Fi.",
                "Đang kết nối mạng nhưng không có Internet. Kiểm tra 4G/5G hoặc Wi-Fi.",
            )
        }
        return HomeFloatingNotice(
            key = "offline:${networkStatus.name}",
            tone = HomeFloatingNoticeTone.WARNING,
            title = title,
            message = message,
            retryable = true,
            dismissible = true,
        )
    }
    return when {
        page == "Hosts" && managerError.isNotBlank() -> HomeFloatingNotice(
            key = "manager-error",
            tone = HomeFloatingNoticeTone.DANGER,
            title = "",
            message = managerError,
            retryable = false,
            dismissible = false,
        )
        page == "Hosts" && cloudHostError.isNotBlank() -> HomeFloatingNotice(
            key = "cloud-host-error",
            tone = HomeFloatingNoticeTone.DANGER,
            title = "",
            message = cloudHostError,
            retryable = false,
            dismissible = true,
        )
        (page == "Hosts" || page == "Account") && cloudError.isNotBlank() -> HomeFloatingNotice(
            key = "cloud-error",
            tone = HomeFloatingNoticeTone.DANGER,
            title = "",
            message = cloudError,
            retryable = true,
            dismissible = true,
        )
        else -> null
    }
}

@Composable
internal fun HomeFloatingNoticePill(
    notice: HomeFloatingNotice?,
    modifier: Modifier = Modifier,
    onRetry: (() -> Unit)? = null,
    onDismiss: (() -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val dismissSwipeThresholdPx = with(LocalDensity.current) { 24.dp.toPx() }
    var displayedNotice by remember { mutableStateOf(notice) }
    if (notice != null) displayedNotice = notice

    AnimatedVisibility(
        visible = notice != null,
        enter = fadeIn() + slideInVertically { it / 2 },
        exit = fadeOut() + slideOutVertically { it / 2 },
        modifier = modifier,
    ) {
        val item = displayedNotice ?: return@AnimatedVisibility
        val accentColor = if (item.tone == HomeFloatingNoticeTone.WARNING) palette.warning else palette.danger
        val shape = RoundedCornerShape(16.dp)
        val containerColor = modexFloatingGlassOverlayColor(
            if (palette.isDark) palette.surface else palette.mantle,
            palette,
        )
        val canDismiss = item.dismissible && onDismiss != null
        var dragAccumulated by remember(item.key) { mutableFloatStateOf(0f) }
        var dismissedThisGesture by remember(item.key) { mutableStateOf(false) }

        Surface(
            color = containerColor,
            shape = shape,
            border = BorderStroke(0.75.dp, accentColor.copy(alpha = if (palette.isDark) 0.55f else 0.45f)),
            tonalElevation = 0.dp,
            shadowElevation = 0.dp,
            modifier = Modifier
                .fillMaxWidth()
                .then(
                    if (canDismiss) {
                        Modifier.pointerInput(item.key, dismissSwipeThresholdPx) {
                            detectVerticalDragGestures(
                                onDragEnd = {
                                    dragAccumulated = 0f
                                    dismissedThisGesture = false
                                },
                                onDragCancel = {
                                    dragAccumulated = 0f
                                    dismissedThisGesture = false
                                },
                                onVerticalDrag = { _, dragAmount ->
                                    dragAccumulated += dragAmount
                                    if (!dismissedThisGesture && dragAccumulated > dismissSwipeThresholdPx) {
                                        dismissedThisGesture = true
                                        onDismiss?.invoke()
                                    }
                                },
                            )
                        }
                    } else {
                        Modifier
                    },
                ),
        ) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .modexGlassSheen(shape, palette, strong = true)
                    .padding(start = 14.dp, end = 4.dp, top = 8.dp, bottom = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                ChatGlyph(ChatIcon.Error, color = accentColor, glyphSize = 18.dp)
                Column(
                    Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    if (item.title.isNotBlank()) {
                        Text(
                            item.title,
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = accentColor,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    Text(
                        item.message,
                        style = MaterialTheme.typography.bodySmall,
                        color = if (item.title.isBlank()) palette.text else palette.subtext,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (item.retryable && onRetry != null) {
                    TextButton(
                        onClick = onRetry,
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(tr("Retry", "Thử lại"), color = palette.accent, maxLines = 1, softWrap = false)
                    }
                }
                if (canDismiss) {
                    IconButton(
                        onClick = { onDismiss?.invoke() },
                        modifier = Modifier.size(48.dp),
                    ) {
                        ChatGlyph(
                            ChatIcon.Close,
                            description = tr("Dismiss", "Ẩn"),
                            color = palette.subtext,
                            glyphSize = 16.dp,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun CloudHostSkeletonCard(palette: ModexPalette) {
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val cardBase = if (glassy && palette.isDark) palette.surface else palette.mantle
    val loadingLabel = tr("Loading linked computers", "Đang tải danh sách máy tính đã liên kết")
    val pulse = rememberSkeletonPulse("cloudHostSkeleton")
    ModexGlassCard(
        shape = RoundedCornerShape(16.dp),
        baseColor = cardBase,
        modifier = Modifier.semantics { contentDescription = loadingLabel },
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .padding(16.dp)
                .graphicsLayer { alpha = pulse.value },
        ) {
            Row(Modifier.heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                SkeletonBox(Modifier.size(44.dp), height = 44.dp, shape = RoundedCornerShape(10.dp))
                Column(
                    Modifier.weight(1f).padding(horizontal = 12.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    SkeletonBox(Modifier.width(124.dp), height = 14.dp, shape = CircleShape)
                    SkeletonBox(Modifier.width(176.dp), height = 11.dp, shape = CircleShape)
                }
                SkeletonBox(Modifier.width(46.dp), height = 10.dp, shape = CircleShape)
            }
            Row(
                Modifier.fillMaxWidth().padding(top = 12.dp).heightIn(min = 48.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Spacer(Modifier.weight(1f))
                SkeletonBox(Modifier.width(88.dp), height = 40.dp, shape = CircleShape)
            }
        }
    }
}

internal enum class NotificationSettingsAction { RequestPermission, OpenSystemSettings }

internal fun shouldOfferNotificationPermission(sdk: Int, seen: Boolean, manual: Boolean, connected: Boolean, granted: Boolean) =
    sdk >= 33 && !seen && manual && connected && !granted

internal fun notificationSettingsAction(sdk: Int, granted: Boolean, requested: Boolean, rationale: Boolean) =
    if (sdk >= 33 && !granted && (!requested || rationale)) NotificationSettingsAction.RequestPermission
    else NotificationSettingsAction.OpenSystemSettings

private fun notificationPermissionGranted(context: Context) =
    Build.VERSION.SDK_INT < 33 || context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED

@Composable
internal fun ConnectionHome(
    onReplayOnboarding: () -> Unit = {},
) {
    val context = LocalContext.current
    val app = context.applicationContext as ModexApplication
    val manager = app.connections
    val cloud = app.cloudAccount
    val notificationPreferences = remember { context.getSharedPreferences("notification-permission", Context.MODE_PRIVATE) }
    var notificationAllowed by remember { mutableStateOf(notificationPermissionGranted(context)) }
    val notifications = remember(context) { NotificationManagerCompat.from(context) }
    var notificationEnabled by remember { mutableStateOf(notifications.areNotificationsEnabled()) }
    var showNotificationPrompt by rememberSaveable { mutableStateOf(false) }
    val notificationPermission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        notificationAllowed = notificationPermissionGranted(context)
        notificationEnabled = notifications.areNotificationsEnabled()
        app.pushManager.sync()
    }
    fun requestNotificationPermission() {
        notificationPreferences.edit { putBoolean("requested", true) }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            notificationPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
    }
    fun openNotificationSettings() {
        context.startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
            .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName))
    }
    var page by rememberSaveable { mutableStateOf("Hosts") }
    var opened by rememberSaveable { mutableStateOf("") }
    var targetThread by rememberSaveable { mutableStateOf("") }
    var editor by rememberSaveable { mutableStateOf(false) }
    var appSettingsOpen by rememberSaveable { mutableStateOf(false) }
    var settingsOrchestratorHostId by rememberSaveable { mutableStateOf("") }
    var settingsOrchestratorInitialTab by rememberSaveable { mutableIntStateOf(0) }

    fun openHostAgentsOrchestrator(hostId: String, initialTab: Int = 0) {
        val controller = manager.controller(hostId)
        settingsOrchestratorInitialTab = initialTab
        settingsOrchestratorHostId = hostId
        if (controller.backendCapabilities.agentAccounts) controller.refreshAgentAccounts(false)
        if (controller.backendCapabilities.orchestratorConfig) controller.refreshOrchestratorConfig()
    }

    fun buildConnectedHostSettingsItem(host: HostProfile): ConnectedHostSettingsItem {
        val controller = manager.controller(host.id)
        val total = if (controller.agentAccounts.isNotEmpty()) controller.agentAccounts.size else controller.chatAgents.size
        val ready = if (controller.agentAccounts.isNotEmpty()) controller.agentAccounts.count { it.ready } else controller.chatAgents.count { it.ready }
        val supported = controller.backendCapabilities.agentAccounts || controller.backendCapabilities.orchestratorConfig
        return ConnectedHostSettingsItem(
            hostId = host.id,
            hostName = host.name,
            readyCount = ready,
            totalCount = total,
            supported = supported,
            onOpenAgentsOrchestrator = { openHostAgentsOrchestrator(host.id, 0) },
        )
    }
    var notificationJumpNonce by rememberSaveable { mutableIntStateOf(0) }
    var create by rememberSaveable { mutableStateOf(false) }
    var delete by rememberSaveable { mutableStateOf("") }
    var issue by remember { mutableStateOf<Pair<HostProfile, String>?>(null) }
    var manualConnectHost by rememberSaveable { mutableStateOf("") }
    var cloudHostError by remember { mutableStateOf("") }
    var homeQrPairOpen by rememberSaveable { mutableStateOf(false) }
    var createPrefillName by rememberSaveable { mutableStateOf("") }
    var createPrefillConn by remember { mutableStateOf<Connection?>(null) }

    fun closeHost() {
        opened = ""; targetThread = ""; manualConnectHost = ""; appSettingsOpen = false
    }

    fun returnToHosts() {
        closeHost()
        page = "Hosts"
    }

    fun connectHost(id: String, connection: Connection) {
        val vm = manager.controller(id)
        if (vm.connected || vm.connecting) return
        manualConnectHost = id
        vm.connect(connection)
    }

    fun savePairedHost(name: String, connection: Connection, key: ByteArray, connectNow: Boolean): String? =
        manager.add(name, connection, key).fold(
            onSuccess = { id ->
                createPrefillName = ""
                createPrefillConn = null
                create = false
                homeQrPairOpen = false
                if (connectNow) {
                    editor = false
                    targetThread = ""
                    opened = id
                    connectHost(id, connection)
                } else {
                    page = "Hosts"
                }
                null
            },
            onFailure = {
                it.message ?: trNow(
                    "Could not save this host securely. Try again.",
                    "Không thể lưu máy chủ này an toàn. Thử lại.",
                )
            },
        )

    manager.profiles.firstOrNull { it.id == manualConnectHost }?.let { host ->
        val vm = manager.controller(host.id)
        LaunchedEffect(host.id, vm.connecting, vm.connected, vm.connectFailure) {
            if (!vm.connecting) {
                if (shouldOfferNotificationPermission(Build.VERSION.SDK_INT,
                        notificationPreferences.getBoolean("seen", false), manual = true,
                        connected = vm.connected, granted = notificationAllowed)) {
                    notificationPreferences.edit { putBoolean("seen", true) }
                    showNotificationPrompt = true
                }
                manualConnectHost = ""
                if (!vm.connected && vm.connectFailure.isNotBlank()) {
                    returnToHosts()
                    issue = host to vm.connectFailure
                }
            }
        }
    }
    val owner = LocalLifecycleOwner.current
    DisposableEffect(owner) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) {
                val prevAllowed = notificationAllowed
                val prevEnabled = notificationEnabled
                notificationAllowed = notificationPermissionGranted(context)
                notificationEnabled = notifications.areNotificationsEnabled()
                if (notificationAllowed != prevAllowed || notificationEnabled != prevEnabled) {
                    app.pushManager.sync()
                }
            }
            if (event == Lifecycle.Event.ON_START) {
                manager.foreground()
                if (cloud.session != null) cloud.refresh()
                app.pushManager.sync()
            }
        }
        owner.lifecycle.addObserver(observer)
        onDispose { owner.lifecycle.removeObserver(observer) }
    }
    val activities = manager.profiles.flatMap { host ->
        val vm = manager.controller(host.id)
        val stepThreadIds = vm.allKnownOrchStepThreadIds()
        val extraTitles = mutableMapOf<String, String>()
        val remappedDecisions = vm.decisions.mapNotNull { dec ->
            val tid = dec.optString("thread_id")
            if (tid.isNotBlank() && tid in stepThreadIds) {
                val nav = vm.orchestratorRunNavTargetForStepThread(tid)
                if (nav != null) {
                    extraTitles[nav.first] = nav.second
                    org.json.JSONObject(dec.toString()).put("thread_id", nav.first)
                } else null
            } else dec
        }
        hostActivity(
            hostId = host.id,
            running = vm.runningThreads,
            decisions = remappedDecisions,
            titles = vm.titles + extraTitles,
            excludedThreads = stepThreadIds,
        )
    }.sortedWith(compareByDescending<HostActivity> { it.waiting > 0 }.thenBy { it.hostId }.thenBy { it.title })
    val connectedHosts = manager.profiles.filter { manager.controller(it.id).connected }.map { it.id }.toSet()
    val liveWaiting = activities.filter { it.hostId in connectedHosts }.sumOf { it.waiting }
    LaunchedEffect(app.pendingNotificationTarget, manager.profiles, cloud.hosts, cloud.syncing) {
        val target = app.pendingNotificationTarget ?: return@LaunchedEffect
        val matched = manager.profiles.firstOrNull { it.id == target.profileId }
            ?: manager.findProfileByRelayHostId(target.relayHostId)
        if (matched != null) {
            create = false; delete = ""; editor = false; appSettingsOpen = false; settingsOrchestratorHostId = ""; notificationJumpNonce++
            opened = matched.id
            targetThread = target.threadId
            val vm = manager.controller(matched.id)
            if (!vm.connected && !vm.connecting) {
                vm.savedConnection?.let { connectHost(matched.id, it) }
            }
            if (target.threadId.isNotBlank()) {
                app.notifier.cancelThreadNotifications(manager.hostKeyForProfile(matched.id), target.threadId)
            }
            app.pendingNotificationTarget = null
        } else if (target.relayHostId.isNotBlank()) {
            val cloudHost = cloud.hosts.firstOrNull { it.hostId == target.relayHostId }
            if (cloudHost != null) {
                create = false; delete = ""
                cloud.prepareCloudHostConnection(cloudHost, manager).fold(
                    onSuccess = { (id, conn) ->
                        editor = false; appSettingsOpen = false; settingsOrchestratorHostId = ""; notificationJumpNonce++; opened = id; targetThread = target.threadId
                        connectHost(id, conn)
                        if (target.threadId.isNotBlank()) {
                            app.notifier.cancelThreadNotifications(target.relayHostId, target.threadId)
                        }
                        app.pendingNotificationTarget = null
                    },
                    onFailure = {
                        page = "Hosts"
                        cloudHostError = it.message ?: trNow("Could not open ${cloudHost.name}.", "Không thể mở ${cloudHost.name}.")
                        app.pendingNotificationTarget = null
                    },
                )
            } else if (!cloud.syncing) {
                create = false; opened = ""; page = "Hosts"
                app.pendingNotificationTarget = null
            }
        } else {
            create = false; opened = ""; page = "Hosts"
            app.pendingNotificationTarget = null
        }
    }
    val profile = manager.profiles.firstOrNull { it.id == opened }
    LaunchedEffect(manager.profiles) {
        val validIds = manager.profiles.map { it.id }.toSet()
        if (opened.isNotBlank() && opened !in validIds) {
            editor = false
            closeHost()
            page = "Hosts"
        }
        if (delete.isNotBlank() && delete !in validIds) {
            delete = ""
        }
        if (manualConnectHost.isNotBlank() && manualConnectHost !in validIds) {
            manualConnectHost = ""
        }
        if (settingsOrchestratorHostId.isNotBlank() && settingsOrchestratorHostId !in validIds) {
            settingsOrchestratorHostId = ""
        }
    }
    LaunchedEffect(cloud.session, cloud.sessionStoreReadable) {
        if (cloud.session == null && cloud.sessionStoreReadable) {
            manager.purgeOrphanedCloudManagedHosts()
        }
    }
    Box(Modifier.fillMaxSize()) {
    if (create) {
        val draft: NewHostDraft = viewModel()
        val close = {
            draft.replaceKey(null)
            createPrefillName = ""
            createPrefillConn = null
            create = false
        }
        HostSettings(
            hostName = createPrefillName, saved = createPrefillConn, keyLoaded = draft.key != null, newHost = true,
            onImportKey = draft::replaceKey, onBack = close, onHome = close,
            onPairComplete = { name, connection, key, connectNow ->
                savePairedHost(name, connection, key, connectNow).also { err ->
                    if (err == null) draft.replaceKey(null)
                }
            },
            onSubmit = { name, connection, connect ->
                draft.key?.let { bytes ->
                    manager.add(name, connection, bytes).fold(
                        onSuccess = { id ->
                            close()
                            if (connect) {
                                editor = false
                                targetThread = ""
                                opened = id
                                connectHost(id, connection)
                            }
                            null
                        },
                        onFailure = { it.message },
                    )
                }
            },
        )
    } else if (profile != null) {
        val vm = manager.controller(profile.id)
        val activeSelectedThread = vm.selected
            .ifBlank { vm.pendingSelectedThread }
            .ifBlank { vm.reconnectThread }
            .ifBlank { vm.offlineViewingThread }
        DisposableEffect(profile.id, activeSelectedThread) {
            app.updateForegroundPresence(hostId = profile.id, threadId = activeSelectedThread)
            onDispose {
                if (app.currentForegroundHostId == profile.id && app.currentForegroundThreadId == activeSelectedThread) {
                    app.updateForegroundPresence(hostId = "", threadId = "")
                }
            }
        }
        LaunchedEffect(profile.id, activeSelectedThread, app.activityResumed) {
            if (app.activityResumed && activeSelectedThread.isNotBlank()) {
                app.notifier.cancelThreadNotifications(manager.hostKeyForProfile(profile.id), activeSelectedThread)
            }
        }
        val viewedOrchRun = vm.orchestratorRuns.firstOrNull { it.id == vm.activeOrchestratorRunId }
            ?: vm.orchestratorRuns.firstOrNull()
        val viewedOrchRunId = vm.activeOrchestratorRunId.ifBlank { viewedOrchRun?.id.orEmpty() }
        val viewedOrchStepIds = viewedOrchRun?.stepThreadIds.orEmpty()
        LaunchedEffect(profile.id, vm.orchestratorPaneVisible, viewedOrchRunId, viewedOrchStepIds, app.activityResumed) {
            if (app.activityResumed && vm.orchestratorPaneVisible && viewedOrchRunId.isNotBlank()) {
                val hostKey = manager.hostKeyForProfile(profile.id)
                app.notifier.cancelThreadNotifications(hostKey, orchestratorRunNavThreadId(viewedOrchRunId))
                viewedOrchStepIds.forEach { stepThreadId ->
                    app.notifier.cancelThreadNotifications(hostKey, stepThreadId)
                }
            }
        }
        BackHandler { closeHost() }
        LaunchedEffect(profile.id, targetThread, vm.connected, vm.threadListLoading, vm.threadWorkspaces) {
            if (targetThread.isNotBlank() && vm.connected &&
                (targetThread.startsWith("orch:") || targetThread in vm.threadWorkspaces || !vm.threadListLoading)
            ) {
                val target = targetThread; targetThread = ""
                if (target.startsWith("orch:")) {
                    appSettingsOpen = false
                    vm.openOrchestratorRun(target.removePrefix("orch:"))
                } else if (vm.selected != target) {
                    vm.select(target)
                }
            }
        }
        key(profile.id) {
            HostWorkspace(
                vm,
                profile.name,
                editor,
                onHome = ::returnToHosts,
                onName = { manager.rename(profile.id, it) },
                onConnect = { connectHost(profile.id, it) },
                onOpenAppSettings = { appSettingsOpen = true },
                notificationJumpNonce = notificationJumpNonce,
            )
        }
        if (appSettingsOpen) {
            BackHandler { appSettingsOpen = false }
            val connectedHostItems = manager.profiles
                .filter { manager.controller(it.id).connected }
                .map(::buildConnectedHostSettingsItem)
            LaunchedEffect(appSettingsOpen, connectedHostItems.map { it.hostId }) {
                connectedHostItems.forEach { item ->
                    val c = manager.controller(item.hostId)
                    if (c.backendCapabilities.agentAccounts && c.agentAccounts.isEmpty() && !c.agentAccountsLoading) {
                        c.refreshAgentAccounts(false)
                    }
                }
            }
            SettingsOverlayScreen(
                notificationAllowed = notificationAllowed,
                notificationEnabled = notificationEnabled,
                notificationRequested = notificationPreferences.getBoolean("requested", false),
                connectedHosts = connectedHostItems,
                onRequestNotificationPermission = ::requestNotificationPermission,
                onOpenNotificationSettings = ::openNotificationSettings,
                onReplayOnboarding = onReplayOnboarding,
                onBack = { appSettingsOpen = false },
            )
        }
    } else {
        val palette = LocalModexPalette.current
        val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
        val enhanced = LocalModexEnhancedEffects.current
        val uiStyle = LocalModexUiStyle.current
        val cardBase = modexGlassCardBase(palette, uiStyle)
        val iconTileBase = if (glassy) (if (palette.isDark) palette.mantle else palette.base) else palette.surface
        val pageTitle = when (page) {
            "Hosts" -> tr("Hosts", "Máy chủ")
            "Activity" -> tr("Activity", "Hoạt động")
            "Account" -> tr("Account", "Tài khoản")
            "Settings" -> tr("Settings", "Cài đặt")
            else -> page
        }
        val networkStatus = app.networkStatus
        val hasInternet = networkStatus.hasValidatedInternet
        var offlineDismissedForStatus by remember { mutableStateOf<DeviceNetworkStatus?>(null) }
        LaunchedEffect(networkStatus) {
            if (networkStatus.hasValidatedInternet || offlineDismissedForStatus != networkStatus) {
                offlineDismissedForStatus = null
            }
        }
        val homePendingShare = ModexShareQueue.pendingSharePayload
        LaunchedEffect(homePendingShare) {
            if (homePendingShare != null && (homePendingShare.isExpired() || (homePendingShare.text.isBlank() && homePendingShare.uris.isEmpty()))) {
                ModexShareQueue.pendingSharePayload = null
            }
        }
        val activeNotice = resolveHomeFloatingNotice(
            page = page,
            networkStatus = networkStatus,
            offlineDismissedForStatus = offlineDismissedForStatus,
            cloudError = cloud.error,
            cloudHostError = cloudHostError,
            managerError = manager.error,
        )
        ModexLiquidGlassScaffold(
            defaultTopClearance = 88.dp,
            defaultBottomClearance = 80.dp,
            topBar = {
                ModexGlassTopBar(applyStatusBarPadding = true, applyHorizontalCutoutPadding = true, showDivider = !glassy) {
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .height(56.dp)
                            .padding(horizontal = 16.dp)
                            .semantics { contentDescription = "Navigation toolbar" },
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            pageTitle,
                            modifier = Modifier.weight(1f),
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                        )
                        if (page == "Hosts") FilledTonalButton(
                            onClick = { create = true },
                            colors = ButtonDefaults.filledTonalButtonColors(containerColor = palette.accent, contentColor = palette.onAccent),
                        ) {
                            ChatGlyph(ChatIcon.Attach); Spacer(Modifier.width(6.dp)); Text(tr("Add host", "Thêm máy chủ"))
                        }
                    }
                }
            },
            bottomBar = {
                ModexGlassBottomBar(
                    applyNavigationBarPadding = true,
                    applyHorizontalCutoutPadding = true,
                    showDivider = !glassy,
                    subtle = true,
                ) {
                    NavigationBar(
                        containerColor = Color.Transparent,
                        tonalElevation = 0.dp,
                        windowInsets = WindowInsets(0, 0, 0, 0),
                    ) {
                        listOf(
                            Triple("Hosts", tr("Hosts", "Máy chủ"), ChatIcon.Computer),
                            Triple("Activity", tr("Activity", "Hoạt động"), ChatIcon.Activity),
                            Triple("Account", tr("Account", "Tài khoản"), ChatIcon.Account),
                            Triple("Settings", tr("Settings", "Cài đặt"), ChatIcon.Settings),
                        ).forEach { (key, label, icon) ->
                            NavigationBarItem(
                                selected = page == key,
                                onClick = { page = key },
                                icon = { BadgedBox(badge = { if (key == "Activity" && liveWaiting > 0) Badge { Text(liveWaiting.toString()) } }) { ChatGlyph(icon, label) } },
                                label = { Text(label) },
                                colors = NavigationBarItemDefaults.colors(
                                    indicatorColor = if (glassy) {
                                        palette.accent.copy(alpha = if (palette.isDark) 0.22f else 0.16f)
                                    } else {
                                        MaterialTheme.colorScheme.primaryContainer
                                    },
                                    selectedIconColor = palette.accent,
                                    selectedTextColor = palette.accent,
                                    unselectedIconColor = palette.subtext,
                                    unselectedTextColor = palette.subtext,
                                ),
                            )
                        }
                    }
                }
            },
            floatingOverlay = { scaffoldPadding ->
                val imeBottom = WindowInsets.ime.asPaddingValues().calculateBottomPadding()
                val bottomOffset = maxOf(scaffoldPadding.calculateBottomPadding(), imeBottom) + 10.dp
                Column(
                    Modifier
                        .align(Alignment.BottomCenter)
                        .fillMaxWidth()
                        .modexSymmetricCutoutHorizontalPadding(16.dp)
                        .padding(bottom = bottomOffset),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (!create && homePendingShare != null && !homePendingShare.isExpired()) {
                        Surface(
                            modifier = Modifier.fillMaxWidth(),
                            shape = RoundedCornerShape(16.dp),
                            color = modexFloatingGlassOverlayColor(palette.mantle, palette),
                            border = BorderStroke(0.5.dp, softHairline(palette)),
                        ) {
                            Row(
                                Modifier.fillMaxWidth().padding(start = 14.dp, end = 8.dp, top = 8.dp, bottom = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(
                                    tr(
                                        "Shared item ready — open a host to choose a chat",
                                        "Có nội dung chia sẻ — mở máy chủ để chọn cuộc trò chuyện",
                                    ),
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.text,
                                    modifier = Modifier.weight(1f),
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                TextButton(
                                    onClick = { ModexShareQueue.pendingSharePayload = null },
                                    modifier = Modifier.heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Discard", "Bỏ"), color = palette.danger)
                                }
                            }
                        }
                    }
                    HomeFloatingNoticePill(
                        notice = activeNotice,
                        onRetry = {
                            if (!hasInternet) {
                                val fresh = app.refreshNetworkStatusNow()
                                if (fresh.hasValidatedInternet) {
                                    offlineDismissedForStatus = null
                                    if (cloud.session != null) cloud.refresh()
                                    else if (validCloudServerUrl(cloud.defaultServerUrl)) cloud.loadProviders(cloud.defaultServerUrl)
                                }
                            } else if (cloud.error.isNotBlank()) {
                                cloud.refresh()
                            }
                        },
                        onDismiss = {
                            if (!hasInternet) {
                                offlineDismissedForStatus = networkStatus
                            } else if (cloudHostError.isNotBlank()) {
                                cloudHostError = ""
                            } else {
                                cloud.clearError()
                            }
                        },
                    )
                }
            },
        ) { scaffoldPadding ->
            val tabContentPadding = PaddingValues(
                top = scaffoldPadding.calculateTopPadding() + 10.dp,
                bottom = scaffoldPadding.calculateBottomPadding() + 10.dp,
            )
            when (page) {
                "Account" -> AccountScreen(
                    session = cloud.session,
                    providers = cloud.providers,
                    defaultServerUrl = cloud.defaultServerUrl,
                    loading = cloud.loading,
                    syncing = cloud.syncing,
                    error = "",
                    onLoadProviders = cloud::loadProviders,
                    onSignIn = cloud::signIn,
                    onRegister = cloud::register,
                    onPrepareOAuth = cloud::prepareOAuth,
                    onRefresh = {
                        if (!hasInternet) offlineDismissedForStatus = null
                        cloud.refresh()
                    },
                    onSignOut = cloud::signOut,
                    sshKeys = cloud.sshKeys,
                    revokingKeys = cloud.revokingKeys,
                    onRevokeKey = cloud::revokeSshKey,
                    onRevokeOtherKeys = cloud::revokeOtherSshKeys,
                    networkStatus = networkStatus,
                    contentPadding = tabContentPadding,
                )
                "Activity" -> ActivityList(
                    activities = activities,
                    hostNames = manager.profiles.associate { it.id to it.name },
                    connectedHosts = connectedHosts,
                    cloudHosts = manager.profiles.filter { manager.controller(it.id).savedConnection?.isCloudHost() == true }.map { it.id }.toSet(),
                    loading = manager.profiles.any { manager.controller(it.id).let { c -> c.connecting || c.reconnecting } },
                    contentPadding = tabContentPadding,
                ) { hostId, threadId ->
                    opened = hostId; targetThread = threadId; editor = false
                    val vm = manager.controller(hostId)
                    vm.savedConnection?.let { connectHost(hostId, it) }
                }
                "Settings" -> {
                    val connectedHostItems = manager.profiles
                        .filter { manager.controller(it.id).connected }
                        .map(::buildConnectedHostSettingsItem)
                    LaunchedEffect(page, connectedHostItems.map { it.hostId }) {
                        connectedHostItems.forEach { item ->
                            val c = manager.controller(item.hostId)
                            if (c.backendCapabilities.agentAccounts && c.agentAccounts.isEmpty() && !c.agentAccountsLoading) {
                                c.refreshAgentAccounts(false)
                            }
                        }
                    }
                    Box(Modifier.fillMaxSize().modexSymmetricCutoutHorizontalPadding(16.dp)) {
                        SettingsContent(
                            notificationAllowed = notificationAllowed,
                            notificationEnabled = notificationEnabled,
                            notificationRequested = notificationPreferences.getBoolean("requested", false),
                            connectedHosts = connectedHostItems,
                            onRequestNotificationPermission = ::requestNotificationPermission,
                            onOpenNotificationSettings = ::openNotificationSettings,
                            onReplayOnboarding = onReplayOnboarding,
                            contentPadding = tabContentPadding,
                        )
                    }
                }
                else -> {
                    val cloudSession = cloud.session
                    val cloudHosts = cloud.hosts
                    val cloudHostIds = cloudHosts.map { it.hostId }.toSet()
                    val cloudSectionState = resolveCloudHostsSectionState(
                        hostsEmpty = cloudHosts.isEmpty(),
                        syncing = cloud.syncing,
                        hasSyncedHosts = cloud.hasSyncedHosts,
                        error = cloud.error,
                    )
                    val visible = manager.profiles.filterNot { profile ->
                        val savedConn = manager.controller(profile.id).savedConnection
                        savedConn != null && shouldHideSavedHostUnderCloud(
                            relayHostId = savedConn.relayHostId,
                            relayUrl = savedConn.relayUrl,
                            cloudSessionServerUrl = cloudSession?.serverUrl,
                            cloudHostIds = cloudHostIds,
                            hasSyncedHosts = cloud.hasSyncedHosts,
                            syncing = cloud.syncing,
                            error = cloud.error,
                        )
                    }
                    if (cloudSession == null && visible.isEmpty()) Column(
                        Modifier
                            .fillMaxSize()
                            .verticalScroll(rememberScrollState())
                            .modexSymmetricCutoutHorizontalPadding(16.dp)
                            .padding(
                                top = tabContentPadding.calculateTopPadding() + 16.dp,
                                bottom = tabContentPadding.calculateBottomPadding() + 16.dp,
                            ),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.Center,
                    ) {
                        ChatGlyph(ChatIcon.Computer, color = palette.subtext)
                        Text(tr("Your computers, anywhere", "Máy tính của bạn, ở mọi nơi"), style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(top = 12.dp))
                        Text(tr("Sign in to Modex Cloud to link computers in one step, scan a QR code over LAN/Tailscale, or add a manual SSH host.", "Đăng nhập Modex Cloud để liên kết nhanh, quét mã QR qua LAN/Tailscale, hoặc thêm máy chủ SSH thủ công."), color = palette.subtext, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(top = 6.dp))
                        Button(
                            onClick = { page = "Account" },
                            modifier = Modifier.padding(top = 12.dp).heightIn(min = 48.dp),
                        ) { Text(tr("Sign in to Modex Cloud", "Đăng nhập Modex Cloud")) }
                        OutlinedButton(
                            onClick = { homeQrPairOpen = true },
                            modifier = Modifier.padding(top = 8.dp).heightIn(min = 48.dp),
                            contentPadding = PaddingValues(horizontal = 16.dp),
                        ) {
                            ChatGlyph(ChatIcon.QrCode, glyphSize = 18.dp)
                            Spacer(Modifier.width(8.dp))
                            Text(tr("Pair via QR code", "Ghép nối bằng mã QR"), maxLines = 1, softWrap = false)
                        }
                    } else LazyColumn(
                        Modifier
                            .fillMaxSize()
                            .modexSymmetricCutoutHorizontalPadding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                        contentPadding = PaddingValues(
                            top = tabContentPadding.calculateTopPadding(),
                            bottom = tabContentPadding.calculateBottomPadding() + 10.dp,
                        ),
                    ) {
                        if (cloudSession != null) {
                            item(key = "cloud-header") {
                                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                                    Text(
                                        "Modex Cloud",
                                        style = MaterialTheme.typography.labelLarge,
                                        color = palette.subtext,
                                        modifier = Modifier.weight(1f),
                                    )
                                    IconButton(
                                        onClick = {
                                            if (!hasInternet) offlineDismissedForStatus = null
                                            cloud.refresh()
                                        },
                                        enabled = !cloud.syncing,
                                        modifier = Modifier.size(48.dp),
                                    ) {
                                        if (cloud.syncing) {
                                            CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.accent)
                                        } else {
                                            ChatGlyph(ChatIcon.Refresh, tr("Refresh", "Làm mới"), color = palette.accent)
                                        }
                                    }
                                }
                            }
                            when (cloudSectionState) {
                                CloudHostsSectionState.LOADING_SKELETON -> {
                                    item(key = "cloud-skeleton") {
                                        CloudHostSkeletonCard(palette)
                                    }
                                }
                                CloudHostsSectionState.LOAD_ERROR -> Unit
                                CloudHostsSectionState.EMPTY -> {
                                    item(key = "cloud-empty") {
                                        ModexGlassCard(
                                            shape = RoundedCornerShape(16.dp),
                                            baseColor = cardBase,
                                            modifier = Modifier.fillMaxWidth(),
                                        ) {
                                            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                                Text(tr("No computers linked yet", "Chưa liên kết máy tính nào"), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                                                Text(tr("Run modex-host --login on your computer and approve it in your browser.", "Chạy modex-host --login trên máy tính và xác nhận trên trình duyệt."), color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                                            }
                                        }
                                    }
                                }
                                CloudHostsSectionState.HOSTS -> Unit
                            }
                            items(cloudHosts, key = { "cloud:${it.hostId}" }) { ch ->
                                val linkedProfile = manager.findProfileByRelayHostId(ch.hostId)
                                val vm = linkedProfile?.let { manager.controller(it.id) }
                                ModexGlassCard(
                                    shape = RoundedCornerShape(16.dp),
                                    baseColor = cardBase,
                                    accent = if (glassy && vm?.connected == true) palette.accent.copy(alpha = 0.50f) else null,
                                    modifier = Modifier.fillMaxWidth(),
                                ) {
                                    Column(Modifier.fillMaxWidth().padding(16.dp)) {
                                        Row(Modifier.heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                                            Box(
                                                Modifier
                                                    .size(44.dp)
                                                    .let { base ->
                                                        if (glassy) base.modexGlassChrome(
                                                            base = iconTileBase,
                                                            shape = RoundedCornerShape(10.dp),
                                                            palette = palette,
                                                            strong = false,
                                                        ) else base
                                                            .clip(RoundedCornerShape(10.dp))
                                                            .background(palette.surface)
                                                    },
                                                contentAlignment = Alignment.Center,
                                            ) {
                                                ChatGlyph(ChatIcon.Cloud, color = if (vm?.connected == true || ch.online) palette.accent else palette.subtext)
                                            }
                                            Column(Modifier.weight(1f).padding(horizontal = 12.dp)) {
                                                Text(ch.name, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                                val subtitle = listOfNotNull(
                                                    ch.sshUser.takeIf { it.isNotBlank() }?.let { "$it · Cloud Relay" } ?: "Modex Cloud Relay",
                                                    ch.homePop.takeIf { it.isNotBlank() },
                                                ).joinToString(" · ")
                                                Text(subtitle, color = palette.subtext, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                            }
                                            Box(Modifier.sizeIn(minWidth = 76.dp, minHeight = 48.dp), contentAlignment = Alignment.CenterEnd) {
                                                val busyConnecting = vm?.connecting == true || vm?.reconnecting == true
                                                when {
                                                    busyConnecting -> CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp)
                                                    vm?.connected == true -> Text(tr("Connected", "Đã kết nối"), color = palette.accent, style = MaterialTheme.typography.labelSmall, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                                    !hasInternet -> Text(tr("No internet", "Không có mạng"), color = palette.warning, style = MaterialTheme.typography.labelSmall, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                                    cloud.syncing && cloud.hostsFromCache -> Text(tr("Checking…", "Đang kiểm tra…"), color = palette.subtext, style = MaterialTheme.typography.labelSmall, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                                    cloud.hostsFromCache -> Text(tr("Unverified", "Chưa xác minh"), color = palette.subtext, style = MaterialTheme.typography.labelSmall, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                                    ch.online -> Text(tr("Online", "Trực tuyến"), color = palette.accent, style = MaterialTheme.typography.labelSmall, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                                    else -> Text(tr("Offline", "Ngoại tuyến"), color = palette.subtext, style = MaterialTheme.typography.labelSmall, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                                }
                                            }
                                        }
                                        val runningCount = vm?.runningThreads?.size ?: 0
                                        val waitingCount = vm?.decisions?.size ?: 0
                                        val hasCloudActivity = runningCount > 0 || waitingCount > 0
                                        Text(
                                            if (hasCloudActivity) {
                                                tr(
                                                    "$runningCount running · $waitingCount waiting for input",
                                                    "$runningCount đang chạy · $waitingCount chờ phản hồi",
                                                )
                                            } else {
                                                " "
                                            },
                                            color = palette.accent,
                                            style = MaterialTheme.typography.labelSmall,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier
                                                .padding(top = 8.dp)
                                                .then(if (hasCloudActivity) Modifier else Modifier.clearAndSetSemantics {}),
                                        )
                                        Row(Modifier.fillMaxWidth().padding(top = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                                            Spacer(Modifier.weight(1f))
                                            val hostActive = vm != null && (vm.connected || vm.connecting || vm.reconnecting)
                                            if (hostActive) {
                                                TextButton(onClick = vm::disconnect) { Text(tr("Disconnect", "Ngắt kết nối")) }
                                            }
                                            Button(
                                                onClick = {
                                                    cloudHostError = ""
                                                    if (!hasInternet && vm?.connected != true) {
                                                        val hasCached = linkedProfile != null && vm != null && vm.historyCache.pages().any { it.second.entries.isNotEmpty() }
                                                        if (hasCached) {
                                                            editor = false; targetThread = ""; opened = linkedProfile.id
                                                        } else {
                                                            issue = (linkedProfile ?: HostProfile(ch.hostId, ch.name)) to formatCloudError(
                                                                null,
                                                                networkStatus,
                                                                trNow("No internet access.", "Không có truy cập Internet."),
                                                            )
                                                        }
                                                    } else if (linkedProfile != null && hostActive) {
                                                        editor = false; targetThread = ""; opened = linkedProfile.id
                                                        if (!vm.connected) {
                                                            val fresh = cloud.session?.let { sess ->
                                                                val saved = vm.savedConnection
                                                                if (saved != null && ch.sshUser.isNotBlank() && ch.sshHostPin.isNotBlank()) {
                                                                    saved.copy(
                                                                        user = ch.sshUser,
                                                                        pin = ch.sshHostPin,
                                                                        state = ch.stateDir,
                                                                        relayUrl = sess.serverUrl,
                                                                        relayToken = sess.token,
                                                                        platform = cloudHostPlatform(ch.stateDir),
                                                                    )
                                                                } else saved
                                                            }
                                                            if (shouldKickCloudHostReconnect(vm.connected, vm.connecting, vm.reconnecting) || vm.connecting) {
                                                                vm.retryConnectNow(fresh)
                                                            }
                                                        }
                                                    } else {
                                                        cloud.prepareCloudHostConnection(ch, manager).fold(
                                                            onSuccess = { (profileId, connection) ->
                                                                editor = false; targetThread = ""; opened = profileId
                                                                connectHost(profileId, connection)
                                                            },
                                                            onFailure = { cloudHostError = it.message ?: trNow("Could not connect to ${ch.name}.", "Không thể kết nối tới ${ch.name}.") },
                                                        )
                                                    }
                                                },
                                            ) { Text(if (hostActive) tr("Open", "Mở") else tr("Connect", "Kết nối")) }
                                        }
                                    }
                                }
                            }
                            if (visible.isNotEmpty()) {
                                item(key = "manual-header") {
                                    Text(
                                        tr("Saved SSH hosts", "Máy chủ SSH đã lưu"),
                                        style = MaterialTheme.typography.labelLarge,
                                        color = palette.subtext,
                                        modifier = Modifier.padding(top = 8.dp),
                                    )
                                }
                            }
                        }
                        items(visible, key = { it.id }) { host ->
                            val vm = manager.controller(host.id)
                            val isConnecting = vm.connecting || vm.reconnecting
                            var actions by remember { mutableStateOf(false) }
                            ModexGlassCard(
                                shape = RoundedCornerShape(16.dp),
                                baseColor = cardBase,
                                accent = if (glassy && vm.connected) palette.accent.copy(alpha = 0.50f) else null,
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Column(Modifier.fillMaxWidth().padding(16.dp)) {
                                    Row(Modifier.heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                                        Box(
                                            Modifier
                                                .size(44.dp)
                                                .let { base ->
                                                    if (glassy) base.modexGlassChrome(
                                                        base = iconTileBase,
                                                        shape = RoundedCornerShape(10.dp),
                                                        palette = palette,
                                                        strong = false,
                                                    ) else base
                                                        .clip(RoundedCornerShape(10.dp))
                                                        .background(palette.surface)
                                                },
                                            contentAlignment = Alignment.Center,
                                        ) {
                                            ChatGlyph(
                                                if (vm.savedConnection?.isCloudHost() == true) ChatIcon.Cloud else ChatIcon.Computer,
                                                color = if (vm.connected) palette.accent else palette.subtext,
                                            )
                                        }
                                        Column(Modifier.weight(1f).padding(horizontal = 12.dp)) {
                                            Text(host.name, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                            val connSubtitle = vm.savedConnection?.let {
                                                if (it.mode == ConnectionMode.RELAY || it.host.isBlank()) "${it.user}@${it.relayUrl.removePrefix("https://")}"
                                                else "${it.user}@${it.host}:${it.port}"
                                            } ?: tr("Finish setting up this host", "Hoàn tất thiết lập máy chủ này")
                                            Text(connSubtitle, color = palette.subtext, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        }
                                        val hasIssue = !isConnecting && !vm.connected && vm.error.isNotBlank()
                                        val issueInteraction = remember { MutableInteractionSource() }
                                        val issuePressed by issueInteraction.collectModexPressedAsState(hasIssue)
                                        val statusAction = if (hasIssue) {
                                            Modifier
                                                .clip(RoundedCornerShape(8.dp))
                                                .clickable(
                                                    interactionSource = issueInteraction,
                                                    indication = null,
                                                    role = Role.Button,
                                                ) {
                                                    issue = host to vm.error
                                                }
                                        } else Modifier
                                        Box(Modifier.sizeIn(minWidth = 76.dp, minHeight = 48.dp).then(statusAction), contentAlignment = Alignment.CenterEnd) {
                                            when {
                                                isConnecting -> CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp)
                                                hasIssue -> Text(
                                                    tr("Issue", "Sự cố"),
                                                    color = palette.danger,
                                                    style = MaterialTheme.typography.labelSmall,
                                                    maxLines = 1,
                                                    softWrap = false,
                                                    overflow = TextOverflow.Ellipsis,
                                                    modifier = Modifier.alpha(if (issuePressed) 0.52f else 1f),
                                                )
                                                else -> Text(
                                                    if (vm.connected) tr("Online", "Trực tuyến") else tr("Offline", "Ngoại tuyến"),
                                                    color = if (vm.connected) palette.accent else palette.subtext,
                                                    style = MaterialTheme.typography.labelSmall,
                                                    maxLines = 1,
                                                    softWrap = false,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                            }
                                        }
                                    }
                                    val hasHostActivity = vm.runningThreads.isNotEmpty() || vm.decisions.isNotEmpty()
                                    Text(
                                        if (hasHostActivity) {
                                            tr(
                                                "${vm.runningThreads.size} running · ${vm.decisions.size} waiting for input",
                                                "${vm.runningThreads.size} đang chạy · ${vm.decisions.size} chờ phản hồi",
                                            )
                                        } else {
                                            " "
                                        },
                                        color = palette.accent,
                                        style = MaterialTheme.typography.labelSmall,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier
                                            .padding(top = 8.dp)
                                            .then(if (hasHostActivity) Modifier else Modifier.clearAndSetSemantics {}),
                                    )
                                    Row(Modifier.fillMaxWidth().padding(top = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                                        Box {
                                            IconButton(onClick = { actions = true }) { ChatGlyph(ChatIcon.More, tr("Manage ${host.name}", "Quản lý ${host.name}")) }
                                            ModexFloatingMenu(expanded = actions, onDismissRequest = { actions = false }) {
                                                ModexPopoverActionRow(
                                                    icon = ChatIcon.Edit,
                                                    title = tr("Edit host", "Sửa máy chủ"),
                                                    onClick = { actions = false; opened = host.id; editor = true },
                                                )
                                                ModexPopoverDivider()
                                                ModexPopoverActionRow(
                                                    icon = ChatIcon.Delete,
                                                    title = tr("Remove host", "Xóa máy chủ"),
                                                    destructive = true,
                                                    onClick = { actions = false; delete = host.id },
                                                )
                                            }
                                        }
                                        Spacer(Modifier.weight(1f))
                                        if (vm.connected || isConnecting) TextButton(onClick = vm::disconnect) { Text(tr("Disconnect", "Ngắt kết nối")) }
                                        Button(onClick = {
                                            editor = vm.savedConnection == null; targetThread = ""
                                            opened = host.id
                                            vm.savedConnection?.let { connectHost(host.id, it) }
                                        }) { Text(if (vm.connected || isConnecting) tr("Open", "Mở") else if (vm.savedConnection == null) tr("Set up", "Thiết lập") else tr("Connect", "Kết nối")) }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    InAppNotificationOverlay(
        banner = app.notifier.activeInAppBanner,
        onOpen = { item ->
            app.notifier.dismissInAppBanner(item.id)
            if (!item.isTest && (item.threadId.isNotBlank() || item.profileId.isNotBlank() || item.relayHostId.isNotBlank())) {
                app.pendingNotificationTarget = NotificationTarget(item.profileId, item.relayHostId, item.threadId)
            }
        },
        onDismiss = app.notifier::dismissInAppBanner,
        modifier = Modifier.align(Alignment.TopCenter),
    )
    }
    issue?.let { (host, message) ->
        val knownProfile = manager.profiles.any { it.id == host.id }
        val isCloudHost = knownProfile && manager.controller(host.id).savedConnection?.isCloudHost() == true
        val internetNow = app.networkStatus.hasValidatedInternet
        ConnectionIssueDialog(
            message = message,
            onClose = { issue = null },
            hostName = host.name,
            onEdit = if (isCloudHost || !internetNow || !knownProfile) null else ({
                issue = null; opened = host.id; editor = true
            }),
            onRetry = if (isCloudHost || !internetNow) ({
                val target = host
                issue = null
                val latestNet = app.refreshNetworkStatusNow()
                if (!latestNet.hasValidatedInternet) {
                    issue = target to formatCloudError(null, latestNet, trNow("No internet access.", "Không có truy cập Internet."))
                } else if (knownProfile) {
                    manager.controller(target.id).savedConnection?.let { connectHost(target.id, it) }
                } else if (cloud.session != null) {
                    cloud.refresh()
                }
            }) else null,
        )
    }
    val orchHostProfile = manager.profiles.firstOrNull { it.id == settingsOrchestratorHostId }
    if (orchHostProfile != null) {
        val targetVm = manager.controller(orchHostProfile.id)
        LaunchedEffect(orchHostProfile.id, targetVm.connected) {
            if (!targetVm.connected) settingsOrchestratorHostId = ""
        }
        if (targetVm.connected && (targetVm.backendCapabilities.agentAccounts || targetVm.backendCapabilities.orchestratorConfig)) {
            AgentOrchestratorSheet(
                connected = targetVm.connected,
                chatAgents = targetVm.chatAgents,
                agentAccounts = targetVm.agentAccounts,
                agentAccountsLoading = targetVm.agentAccountsLoading,
                agentAccountsError = targetVm.agentAccountsError,
                accountMutatingAgent = targetVm.accountMutatingAgent,
                accountLoginPrompt = targetVm.accountLoginPrompt,
                orchestratorConfig = targetVm.orchestratorConfig,
                orchestratorLoading = targetVm.orchestratorLoading,
                orchestratorSaving = targetVm.orchestratorSaving,
                orchestratorError = targetVm.orchestratorError,
                supportsAccounts = targetVm.backendCapabilities.agentAccounts,
                supportsOrchestrator = targetVm.backendCapabilities.orchestratorConfig,
                onRefreshAccounts = targetVm::refreshAgentAccounts,
                onCreateAccount = targetVm::createAgentAccount,
                onSwitchAccount = targetVm::switchAgentAccount,
                onDeleteAccount = targetVm::deleteAgentAccount,
                onStartLogin = targetVm::startAgentAccountLogin,
                onCancelLogin = targetVm::cancelAgentAccountLogin,
                onDismissLogin = targetVm::dismissAgentAccountLogin,
                onRefreshOrchestrator = targetVm::refreshOrchestratorConfig,
                onSaveOrchestrator = targetVm::saveOrchestratorConfig,
                onDismiss = { settingsOrchestratorHostId = "" },
                initialTab = settingsOrchestratorInitialTab,
                backendCapabilities = targetVm.backendCapabilities,
                roleModels = targetVm.orchestratorRoleModels,
                roleModelsStatus = targetVm.orchestratorRoleModelsStatus,
                roleModelsLoading = targetVm.orchestratorRoleModelsLoading,
                roleModelsScope = targetVm.orchestratorRoleModelsScope,
                workspace = targetVm.selectedWorkspace,
                onLoadRoleModels = { agent, ws -> targetVm.loadOrchestratorRoleModels(agent, ws) },
            )
        }
    }
    if (delete.isNotBlank()) ModexAlertDialog(
        onDismissRequest = { delete = "" },
        title = { Text(tr("Remove saved host?", "Xóa máy chủ đã lưu?")) },
        text = { Text(tr("Disconnect this host and remove its saved key and session state from this device. Remote files and conversations are kept.", "Ngắt kết nối máy chủ này và xóa khóa cùng trạng thái phiên đã lưu trên điện thoại. Tệp và lịch sử trò chuyện trên máy tính vẫn được giữ nguyên.")) },
        confirmButton = { TextButton(onClick = { manager.remove(delete); if (opened == delete) opened = ""; delete = "" }) { Text(tr("Remove", "Xóa"), color = LocalModexPalette.current.danger) } },
        dismissButton = { TextButton(onClick = { delete = "" }) { Text(tr("Cancel", "Hủy"), color = LocalModexPalette.current.subtext) } },
    )
    if (showNotificationPrompt) ModexAlertDialog(
        onDismissRequest = { showNotificationPrompt = false },
        title = { Text(tr("Stay connected", "Giữ kết nối ổn định")) },
        text = { Text(tr("Notifications show ongoing host connections and pop up when an agent finishes or needs your response.", "Thông báo giúp giữ kết nối nền và hiển thị nổi ngay khi agent chạy xong hoặc cần bạn duyệt.")) },
        confirmButton = { TextButton(onClick = { showNotificationPrompt = false; requestNotificationPermission() }) { Text(tr("Enable notifications", "Bật thông báo")) } },
        dismissButton = { TextButton(onClick = { showNotificationPrompt = false }) { Text(tr("Not now", "Để sau"), color = LocalModexPalette.current.subtext) } },
    )
    if (homeQrPairOpen) {
        QrPairFlow(
            onDismiss = { homeQrPairOpen = false },
            onPrefill = { payload, chosenName ->
                createPrefillName = chosenName
                createPrefillConn = payload.toConnection()
                homeQrPairOpen = false
                create = true
            },
            onPairComplete = ::savePairedHost,
        )
    }
}
