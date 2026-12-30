package dev.modex

import android.content.res.Configuration
import android.os.Bundle
import androidx.activity.enableEdgeToEdge
import androidx.activity.SystemBarStyle
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import java.util.Locale
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

internal fun isSystemDarkConfiguration(configuration: Configuration): Boolean =
    (configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES

class MainActivity : ComponentActivity() {
    private fun applyThemeEdgeToEdge(palette: ModexPalette, uiStyle: ModexUiStyle) {
        val glassy = uiStyle == ModexUiStyle.GLASSY
        val statusScrim = if (glassy) Color.Transparent.toArgb() else palette.base.toArgb()
        val navScrim = if (glassy) Color.Transparent.toArgb() else palette.mantle.toArgb()
        val statusBar = if (palette.isDark) {
            SystemBarStyle.dark(statusScrim)
        } else {
            SystemBarStyle.light(
                statusScrim,
                if (glassy) Color.Transparent.toArgb() else palette.mantle.toArgb(),
            )
        }
        val navBar = if (palette.isDark) {
            SystemBarStyle.dark(navScrim)
        } else {
            SystemBarStyle.light(
                navScrim,
                if (glassy) Color.Transparent.toArgb() else palette.surface.toArgb(),
            )
        }
        enableEdgeToEdge(statusBarStyle = statusBar, navigationBarStyle = navBar)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (android.os.Build.VERSION.SDK_INT >= android.os.Build.VERSION_CODES.S) {
            runCatching {
                splashScreen.setOnExitAnimationListener { splashView ->
                    ContextCompat.getDrawable(this, R.drawable.modex_launch_backdrop)?.let { bg ->
                        splashView.background = bg
                    }
                    splashView.animate()
                        .alpha(0f)
                        .setDuration(90L)
                        .withEndAction { runCatching { splashView.remove() } }
                        .start()
                }
            }
        }
        handleLaunchIntent(intent, consumeShare = savedInstanceState == null, consumeAuth = savedInstanceState == null)
        val app = application as ModexApplication
        val initialSystemDark = isSystemDarkConfiguration(resources.configuration)
        val initialPalette = resolveThemeAndSyntax(
            app.appPrefs.activeThemeId(initialSystemDark),
            app.appPrefs.accentId,
        ).first
        val initialUiStyle = uiStyleToEnum(app.appPrefs.uiStyle)
        applyThemeEdgeToEdge(initialPalette, initialUiStyle)
        setContent {
            val config = LocalConfiguration.current
            val systemLocale = config.locales[0] ?: Locale.getDefault()
            val resolvedLanguage = resolveAppLanguage(app.appPrefs.language, systemLocale)
            val systemDark = isSystemDarkConfiguration(config)
            val activeThemeId = app.appPrefs.activeThemeId(systemDark)
            val (activePalette, activeSyntax) = resolveThemeAndSyntax(activeThemeId, app.appPrefs.accentId)
            val activeUiStyle = uiStyleToEnum(app.appPrefs.uiStyle)
            val activeEnhancedEffects = app.appPrefs.enhancedEffects
            val activeBackdropIntensity = backdropIntensityToEnum(app.appPrefs.backdropIntensity)
            var replayOnboarding by rememberSaveable { mutableStateOf(false) }
            var showLaunchAurora by rememberSaveable { mutableStateOf(savedInstanceState == null) }
            SideEffect {
                applyThemeEdgeToEdge(activePalette, activeUiStyle)
            }
            LaunchedEffect(resolvedLanguage, app.appPrefs.accentId) {
                app.refreshConnectionNotification()
            }
            CompositionLocalProvider(
                LocalAppLanguage provides resolvedLanguage,
                LocalVoiceLanguage provides app.appPrefs.voiceLanguage,
            ) {
                ModexTheme(
                    palette = activePalette,
                    syntax = activeSyntax,
                    uiStyle = activeUiStyle,
                    enhancedEffects = activeEnhancedEffects,
                    backdropIntensity = activeBackdropIntensity,
                ) {
                    val glassy = activeUiStyle == ModexUiStyle.GLASSY
                    Box(Modifier.fillMaxSize().modexAmbientGlassBackdrop()) {
                        Surface(
                            Modifier.fillMaxSize(),
                            color = if (glassy) Color.Transparent else activePalette.base,
                            contentColor = activePalette.text,
                        ) {
                            if (!app.appPrefs.onboardingCompleted || replayOnboarding) {
                                OnboardingScreen(
                                    appPrefs = app.appPrefs,
                                    snippetStore = app.promptSnippets,
                                    isReplay = replayOnboarding,
                                    onComplete = { finalGoals ->
                                        app.appPrefs.updateUserGoals(finalGoals)
                                        app.appPrefs.updateOnboardingCompleted(true)
                                        replayOnboarding = false
                                    },
                                    onSkip = {
                                        app.appPrefs.updateOnboardingCompleted(true)
                                        replayOnboarding = false
                                    },
                                )
                            } else {
                                ConnectionHome(onReplayOnboarding = { replayOnboarding = true })
                            }
                        }
                        if (showLaunchAurora && glassy) {
                            ModexLaunchAuroraOverlay(
                                palette = activePalette,
                                onFinished = { showLaunchAurora = false },
                            )
                        }
                    }
                }
            }
        }
    }

    override fun onNewIntent(intent: android.content.Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleLaunchIntent(intent, consumeShare = true)
    }

    override fun onStart() {
        (application as ModexApplication).apply {
            appInForeground = true
            sessions.values.forEach { it.onAppForegrounded() }
        }
        super.onStart()
    }

    override fun onResume() {
        super.onResume()
        val app = application as ModexApplication
        app.refreshNetworkStatusNow()
        app.updateForegroundPresence(resumed = true)
        app.appUpdater.refreshInstallPermission(this)
    }

    override fun onPause() {
        (application as ModexApplication).updateForegroundPresence(resumed = false)
        super.onPause()
    }

    private val consumedOAuthTickets = object : LinkedHashSet<String>() {
        override fun toString(): String = super.toString()
    }

    private fun handleLaunchIntent(
        intent: android.content.Intent?,
        consumeShare: Boolean = true,
        consumeAuth: Boolean = true,
    ) {
        val app = application as ModexApplication
        notificationTargetFromIntent(intent)?.let { target ->
            app.pendingNotificationTarget = target
        }
        if (consumeShare) {
            parseShareIntent(intent, this)?.let { payload ->
                ModexShareQueue.pendingSharePayload = payload
            }
        }
        if (!consumeAuth) return
        val data = intent?.data ?: return
        if (data.scheme == "modex" && data.host == "auth") {
            val ticket = data.getQueryParameter("ticket").orEmpty()
            val clientState = data.getQueryParameter("client_state").orEmpty()
            intent.data = null
            if (ticket.isNotBlank() && consumedOAuthTickets.add(ticket)) {
                while (consumedOAuthTickets.size > 32) {
                    val it = consumedOAuthTickets.iterator()
                    if (it.hasNext()) { it.next(); it.remove() } else break
                }
                app.cloudAccount.completeOAuthTicket(ticket, clientState)
            }
        }
    }

    override fun onStop() {
        (application as ModexApplication).apply {
            appInForeground = false
            sessions.values.forEach { it.onAppBackgrounded() }
        }
        super.onStop()
    }
}

internal fun shouldReturnHomeAfterDisconnect(
    wasConnected: Boolean,
    connected: Boolean,
    connecting: Boolean,
    manualDisconnect: Boolean,
    connectFailure: String,
): Boolean = wasConnected && !connected && !connecting && manualDisconnect && connectFailure.isBlank()

@Composable
private fun ModexLaunchAuroraOverlay(
    palette: ModexPalette,
    onFinished: () -> Unit,
) {
    val overlayAlpha = remember { Animatable(1f) }
    val logoScale = remember { Animatable(0.94f) }
    LaunchedEffect(Unit) {
        delay(160L)
        val fadeJob = launch {
            overlayAlpha.animateTo(
                targetValue = 0f,
                animationSpec = tween(durationMillis = 240, easing = FastOutSlowInEasing),
            )
        }
        val scaleJob = launch {
            logoScale.animateTo(
                targetValue = 1.04f,
                animationSpec = tween(durationMillis = 240, easing = FastOutSlowInEasing),
            )
        }
        fadeJob.join()
        scaleJob.join()
        onFinished()
    }
    Box(
        modifier = Modifier
            .fillMaxSize()
            .graphicsLayer { alpha = overlayAlpha.value }
            .modexAmbientGlassBackdrop(),
        contentAlignment = Alignment.Center,
    ) {
        Box(
            modifier = Modifier
                .size(164.dp)
                .graphicsLayer {
                    scaleX = logoScale.value
                    scaleY = logoScale.value
                }
                .background(
                    brush = Brush.radialGradient(
                        0.0f to palette.accent.copy(alpha = if (palette.isDark) 0.28f else 0.20f),
                        0.55f to palette.accent.copy(alpha = if (palette.isDark) 0.08f else 0.06f),
                        1.0f to Color.Transparent,
                    ),
                ),
            contentAlignment = Alignment.Center,
        ) {
            Image(
                painter = painterResource(R.drawable.ic_launcher_foreground),
                contentDescription = null,
                colorFilter = ColorFilter.tint(palette.accent),
                modifier = Modifier.size(108.dp),
            )
        }
    }
}

@Composable
internal fun HostWorkspace(
    vm: ModexViewModel,
    hostName: String,
    initiallyEditing: Boolean,
    onHome: () -> Unit,
    onName: (String) -> Unit,
    onConnect: (Connection) -> Unit = vm::connect,
    onOpenAppSettings: () -> Unit = {},
    notificationJumpNonce: Int = 0,
) {
    val context = LocalContext.current
    val appPrefs = (context.applicationContext as? ModexApplication)?.appPrefs
    var wasConnected by remember { mutableStateOf(vm.connected) }
    LaunchedEffect(vm.connected, vm.connecting, vm.manualDisconnect, vm.connectFailure) {
        if (shouldReturnHomeAfterDisconnect(wasConnected, vm.connected, vm.connecting, vm.manualDisconnect, vm.connectFailure)) onHome()
        if (vm.connected) wasConnected = true
    }
    val settingsState = rememberSaveableStateHolder()
    var connectionSettings by rememberSaveable { mutableStateOf(initiallyEditing) }
    var pendingOpenComputerNonce by remember { mutableIntStateOf(0) }
    var openAfterConnect by rememberSaveable { mutableStateOf(false) }
    var lastHandledJumpNonce by rememberSaveable { mutableIntStateOf(notificationJumpNonce) }
    LaunchedEffect(notificationJumpNonce) {
        if (notificationJumpNonce > lastHandledJumpNonce) {
            lastHandledJumpNonce = notificationJumpNonce
            connectionSettings = false
        }
    }
    LaunchedEffect(vm.connected, vm.connecting) {
        if (vm.connected && openAfterConnect) connectionSettings = false
        if (!vm.connecting) openAfterConnect = false
    }
    val pendingShare = ModexShareQueue.pendingSharePayload
    val activeShareThread = vm.selected.ifBlank { vm.offlineViewingThread.ifBlank { vm.reconnectThread } }
    LaunchedEffect(pendingShare) {
        val payload = pendingShare ?: return@LaunchedEffect
        if (payload.isExpired() || (payload.text.isBlank() && payload.uris.isEmpty())) {
            ModexShareQueue.pendingSharePayload = null
        }
    }
    var phoneThread by rememberSaveable { mutableStateOf("") }
    var phoneGeneration by rememberSaveable { mutableIntStateOf(0) }
    var phoneTarget by rememberSaveable { mutableStateOf("") }
    var remoteThread by rememberSaveable { mutableStateOf("") }
    var remotePreview by rememberSaveable(remoteThread, saver = AttachmentPreviewStateSaver) {
        mutableStateOf<Attachment?>(null)
    }
    val documentPicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
        if (phoneTarget == vm.savedConnection.toString()) vm.attachments.fromPhone(
            thread = phoneThread,
            uris = uris,
            revision = phoneGeneration,
            resolver = context.contentResolver,
            appContext = context.applicationContext,
            sendOriginal = appPrefs?.sendOriginalMedia == true,
        )
    }
    val photoPicker = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(MAX_ATTACHMENTS)) { uris ->
        if (phoneTarget == vm.savedConnection.toString()) vm.attachments.fromPhone(
            thread = phoneThread,
            uris = uris,
            revision = phoneGeneration,
            resolver = context.contentResolver,
            appContext = context.applicationContext,
            sendOriginal = appPrefs?.sendOriginalMedia == true,
        )
    }
    var projectBrowser by rememberSaveable { mutableStateOf(false) }
    var projectFolder by rememberSaveable { mutableStateOf("") }
    var projectNameInput by rememberSaveable { mutableStateOf("") }
    var createProjectSheetOpen by rememberSaveable { mutableStateOf(false) }
    var createProjectBrowseOpen by rememberSaveable { mutableStateOf(false) }
    var createProjectBrowseStart by rememberSaveable { mutableStateOf("~") }
    var createProjectPickedFolder by rememberSaveable { mutableStateOf("") }
    var createProjectPickedToken by rememberSaveable { mutableLongStateOf(0L) }
    var pendingOpenNewChatProject by remember { mutableStateOf<Pair<Long, RemoteProject>?>(null) }
    LaunchedEffect(vm.connected) {
        if (!vm.connected) {
            projectBrowser = false
            projectFolder = ""
            createProjectBrowseOpen = false
            remotePreview = null
        }
    }
    LaunchedEffect(vm.createdProjectEvent?.nonce) {
        val event = vm.createdProjectEvent ?: return@LaunchedEffect
        vm.consumeCreatedProjectEvent(event.nonce)
        createProjectSheetOpen = false
        createProjectBrowseOpen = false
        if (event.openNewChat) {
            pendingOpenNewChatProject = event.nonce to event.project
        }
    }
    LaunchedEffect(vm.connected, vm.connecting, vm.reconnecting, vm.backendCapabilities.projectInit) {
        if (vm.connected && !vm.connecting && !vm.reconnecting && !vm.backendCapabilities.projectInit) {
            createProjectSheetOpen = false
            createProjectBrowseOpen = false
        }
    }
    if (shouldKeepCreateProjectSheetOpen(
            sheetOpen = createProjectSheetOpen,
            connected = vm.connected,
            connecting = vm.connecting,
            reconnecting = vm.reconnecting,
            projectInit = vm.backendCapabilities.projectInit,
        )
    ) {
        CreateProjectSheet(
            connected = vm.connected,
            creating = vm.projectCreating,
            error = vm.projectCreateError,
            defaultParentDir = vm.defaultProjectsDir,
            lastParentDir = vm.lastProjectParent,
            pickedFolder = createProjectPickedFolder,
            pickedFolderToken = createProjectPickedToken,
            onClearError = vm::clearProjectCreateError,
            onRefreshDefaults = vm::refreshProjects,
            onBrowseFolder = { start ->
                createProjectBrowseStart = start
                vm.attachments.browse(start)
                createProjectBrowseOpen = true
            },
            onCreate = { name, workspace, createDir, initGit, openNewChat, idempotencyKey, rememberParent ->
                vm.createProject(
                    name = name,
                    workspace = workspace,
                    createDir = createDir,
                    initGit = initGit,
                    openNewChat = openNewChat,
                    idempotencyKey = idempotencyKey,
                    rememberParent = rememberParent,
                )
            },
            onDismiss = {
                vm.clearProjectCreateError()
                createProjectSheetOpen = false
                createProjectBrowseOpen = false
            },
        )
    }
    if (createProjectBrowseOpen) RemoteFilePicker(
        createProjectBrowseStart, vm.attachments.directory, vm.attachments.browsing, vm.attachments.error, vm.connected,
        0, { vm.attachments.browse(it) }, {}, { createProjectBrowseOpen = false },
        onChooseDirectory = { path ->
            createProjectPickedFolder = path
            createProjectPickedToken++
            createProjectBrowseOpen = false
        },
        onCreateDirectory = vm.attachments::createDirectory,
        retryPath = vm.attachments.attemptedPath,
    )
    if (projectBrowser) RemoteFilePicker(
        "~", vm.attachments.directory, vm.attachments.browsing, vm.attachments.error, vm.connected,
        0, { vm.attachments.browse(it) }, {}, { projectBrowser = false },
        onChooseDirectory = { path -> projectFolder = path; projectNameInput = projectName(path); projectBrowser = false },
        onCreateDirectory = vm.attachments::createDirectory,
        retryPath = vm.attachments.attemptedPath,
    )
    if (projectFolder.isNotBlank()) ModexAlertDialog(
        onDismissRequest = { projectFolder = "" }, title = { Text(tr("New project", "Dự án mới")) },
        text = { Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
            OutlinedTextField(projectNameInput, { projectNameInput = it }, label = { Text(tr("Project name", "Tên dự án")) }, singleLine = true, shape = androidx.compose.foundation.shape.RoundedCornerShape(10.dp), colors = modexOutlinedTextFieldColors())
            Text(projectFolder, color = LocalModexPalette.current.subtext, style = MaterialTheme.typography.bodySmall)
        } },
        confirmButton = { TextButton(enabled = vm.backendCapabilities.projectCreation && vm.connected && !vm.projectCreating && projectNameInput.isNotBlank() && projectNameInput.toByteArray().size <= 256 && projectNameInput.none { it.isISOControl() }, onClick = { vm.createProject(projectNameInput, projectFolder); projectFolder = "" }) { Text(tr("Create project", "Tạo dự án")) } },
        dismissButton = { TextButton(onClick = { projectFolder = "" }) { Text(tr("Cancel", "Hủy"), color = LocalModexPalette.current.subtext) } },
    )
    if (remoteThread.isNotEmpty()) RemoteFilePicker(
        vm.attachments.directoryFor(remoteThread), vm.attachments.directory, vm.attachments.browsing, vm.attachments.error, vm.connected,
        (MAX_ATTACHMENTS - vm.attachments.drafts[remoteThread].orEmpty().size - vm.attachments.pendingUploadCountFor(remoteThread)).coerceAtLeast(0), { vm.attachments.browse(it, remoteThread) },
        { files -> files.forEach { vm.attachments.addRemote(remoteThread, it) }; remoteThread = "" }, { remoteThread = "" },
        retryPath = vm.attachments.attemptedPath,
        onPreview = { remotePreview = Attachment(it.path, it.name, attachmentKind(it.name), it.size) },
    )
    remotePreview?.let { file -> AttachmentViewer(file, vm::attachmentFile) { remotePreview = null } }
    if ((vm.connected || vm.connecting || vm.savedConnection != null) && !connectionSettings) {
        ChatWorkspace(
            activeHostVm = vm,
            connection = WorkspaceConnectionBindings(
                host = hostName,
                connected = vm.connected,
                connecting = vm.connecting,
                reconnecting = vm.reconnecting,
                connectAttemptSeq = vm.connectAttemptSeq,
                usingRelay = vm.usingRelay,
                error = vm.error,
                hostRestartNotice = vm.hostRestartNotice,
                onDismissHostRestartNotice = vm::dismissHostRestartNotice,
                takeoverSession = vm.takeoverThread,
                onConnection = { connectionSettings = true },
                onDisconnect = vm::disconnect,
                onHome = onHome,
                onAppSettings = onOpenAppSettings,
                onReconnect = vm.savedConnection?.let { saved ->
                    {
                        val app = context.applicationContext as? ModexApplication
                        val freshCloudConn = if (saved.isCloudHost() && app != null) {
                            val cloud = app.cloudAccount
                            val ch = cloud.hosts.firstOrNull { it.hostId == saved.relayHostId }
                            val sess = cloud.session
                            if (ch != null && sess != null && ch.sshUser.isNotBlank() && ch.sshHostPin.isNotBlank()) {
                                cloud.copyDevicePrivateKey()?.let { key ->
                                    if (isUnencryptedSshKey(key) && !vm.connected && !vm.connecting) {
                                        vm.importKey(key)
                                    } else {
                                        key.fill(0)
                                    }
                                }
                                saved.copy(
                                    user = ch.sshUser,
                                    pin = ch.sshHostPin,
                                    state = ch.stateDir,
                                    relayUrl = sess.serverUrl,
                                    relayToken = sess.token,
                                    platform = cloudHostPlatform(ch.stateDir),
                                )
                            } else null
                        } else null
                        vm.retryConnectNow(freshCloudConn ?: saved)
                    }
                },
                onTakeover = vm::takeOver,
            ),
            sessions = WorkspaceSessionListBindings(
                selected = vm.selected,
                draftThread = vm.selected.ifBlank { vm.pendingSelectedThread.ifBlank { vm.offlineViewingThread.ifBlank { vm.reconnectThread } } },
                offlineViewingThread = vm.offlineViewingThread,
                cachedThreadIds = vm.historyCache.pages().filter { it.second.entries.isNotEmpty() }.map { it.first }.toSet(),
                threads = vm.threads,
                titles = vm.titles,
                runningThreads = vm.runningThreads,
                archived = vm.archived,
                actionThreads = vm.actionThreads,
                threadAgents = vm.threadAgents,
                threadWorkspaces = vm.threadWorkspaces,
                threadListLoading = vm.threadListLoading,
                threadListStatus = vm.threadListStatus,
                registeredProjects = vm.projects,
                projectMembership = vm.projectMembership,
                projectStatus = vm.projectStatus,
                actionProjects = vm.actionProjects,
                expandedProjects = vm.expandedProjects,
                projectsCollapsed = vm.projectsCollapsed,
                pinnedThreads = vm.pinnedThreads,
                unreadThreads = vm.unreadThreads,
                previousThreadId = vm.previousThreadId,
                openNewChatProject = pendingOpenNewChatProject,
                hasMore = vm.nextCursor != null,
                onSelect = vm::select,
                onRefresh = vm::refreshThreads,
                onOpenSessions = vm::refreshThreadsIfStale,
                onMore = vm::more,
                onArchived = vm::showArchived,
                onSessionAction = { action, target, confirmed -> vm.lifecycle(action, target, confirmed) },
                onRenameSession = vm::rename,
                onNewProject = {
                    if (vm.backendCapabilities.projectInit) {
                        vm.clearProjectCreateError()
                        createProjectSheetOpen = true
                    } else {
                        vm.attachments.browse("~")
                        projectBrowser = true
                    }
                },
                onDeleteProject = { id -> vm.deleteProject(id, confirmed = true) },
                onToggleProjectExpanded = vm::toggleProjectExpanded,
                onToggleProjectsCollapsed = vm::toggleProjectsCollapsed,
                onCollapseAllProjects = vm::collapseAllProjects,
                onTogglePinThread = vm::togglePinThread,
                onMarkAllRead = vm::markAllRead,
                onSwitchToPreviousThread = vm::switchToPreviousThread,
                onConsumeOpenNewChatProject = { nonce ->
                    if (pendingOpenNewChatProject?.first == nonce) pendingOpenNewChatProject = null
                },
            ),
            chat = WorkspaceChatFeedBindings(
                messages = vm.displayedMessages,
                busy = vm.busy,
                stopping = vm.stopping,
                historyLoading = vm.historyLoading,
                hasOlderHistory = vm.hasOlderHistory,
                olderHistoryLoading = vm.olderHistoryLoading,
                decisions = vm.decisions,
                answeringDecisionIds = vm.answeringDecisionIds,
                handledPlans = vm.handledPlans,
                planResponding = vm.planResponding,
                activeTurnId = vm.activeTurnId,
                activeTurnStartedAtMs = vm.activeTurnStartedAtMs,
                steerSending = vm.steerSending,
                executionPhase = vm.executionPhase,
                activeSubagentsCount = vm.activeSubagentsCount,
                agentConversation = vm.agentConversation,
                promptJump = vm.promptJumpState,
                loadedTurnActivities = vm.loadedTurnActivities,
                loadingTurnActivityKeys = vm.loadingTurnActivityKeys,
                turnActivityErrors = vm.turnActivityErrors,
                onLoadTurnActivity = vm::loadTurnActivity,
                onOlderHistory = vm::loadOlderHistory,
                onAnswer = vm::answer,
                onPlanAction = vm::respondPlan,
                onStop = vm::stop,
                onForkFromMessage = vm::forkFromMessage,
                onOpenAgent = vm::openAgent,
                onAgentHistory = vm::loadAgentHistory,
            ),
            composer = WorkspaceComposerBindings(
                promptDrafts = vm.promptDrafts,
                attachments = vm.attachments.drafts[vm.selected.ifBlank { vm.reconnectThread }].orEmpty(),
                attachmentWorking = vm.attachments.working,
                attachmentProgress = vm.attachments.progress,
                attachmentProgressFraction = vm.attachments.uploadProgressFraction,
                attachmentError = vm.attachments.error.ifBlank { vm.promptDrafts.error },
                sendOriginalMedia = appPrefs?.sendOriginalMedia ?: false,
                voiceLanguage = appPrefs?.voiceLanguage,
                workspaceFiles = vm.workspaceFiles.files,
                workspaceFilesLoading = vm.workspaceFiles.loading,
                workspaceFilesStatus = vm.workspaceFiles.status,
                selectedWorkspace = vm.selectedWorkspace,
                nativeCommands = vm.nativeCommands.commands,
                commandsLoading = vm.nativeCommands.loading,
                commandsStatus = vm.nativeCommands.status,
                referenceCatalog = vm.references.catalog,
                referencesLoading = vm.references.loading,
                referenceStatus = vm.references.status,
                onSend = vm::send,
                onCreate = { model, mode, effort -> vm.create(model, mode, effort) },
                onCreateInProject = { model, mode, effort, workspace, project -> vm.create(model, mode, effort, workspace, project) },
                onCreateWithAgent = { agent, model, mode, effort, workspace, project -> vm.create(model, mode, effort, workspace, project, agent) },
                onQuickStartSend = { text, agent, model, effort, mode, workspace, refs ->
                    vm.createAndSend(text, agent, model, effort, mode, workspace, refs)
                },
                onNewChatScope = vm::scopeNewChat,
                onPhoneFiles = { phoneThread = vm.selected; phoneGeneration = vm.attachments.generation; phoneTarget = vm.savedConnection.toString(); documentPicker.launch(arrayOf("*/*")) },
                onPhotos = {
                    phoneThread = vm.selected; phoneGeneration = vm.attachments.generation; phoneTarget = vm.savedConnection.toString()
                    runCatching { photoPicker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageAndVideo)) }
                        .onFailure { documentPicker.launch(arrayOf("image/*", "video/*")) }
                },
                onRemoteFiles = { remoteThread = vm.selected; vm.attachments.browse(vm.attachments.directoryFor(remoteThread), remoteThread) },
                onPasteImages = { uris, fallbackMime, keepAlive ->
                    vm.attachments.fromPhone(
                        thread = vm.selected,
                        uris = uris,
                        revision = vm.attachments.generation,
                        resolver = context.contentResolver,
                        defaultName = "pasted-image",
                        fallbackMimeType = fallbackMime,
                        keepAlive = keepAlive,
                        appContext = context.applicationContext,
                        sendOriginal = appPrefs?.sendOriginalMedia == true,
                    )
                },
                onRemoveAttachment = { vm.attachments.remove(vm.selected, it) },
                onCancelUpload = vm.attachments::cancelUploads,
                onClearAttachmentError = {
                    vm.attachments.clearError()
                    vm.promptDrafts.clearError()
                },
                onToggleSendOriginalMedia = { enabled -> appPrefs?.updateSendOriginalMedia(enabled) },
                onChangeVoiceLanguage = { next -> appPrefs?.updateVoiceLanguage(next) },
                loadAttachment = vm::attachmentFile,
                onQueryWorkspaceFiles = vm::queryWorkspaceFiles,
                onAttachWorkspaceFile = { file ->
                    vm.attachments.addRemote(vm.selected, RemoteFile(attachmentName(file.path), file.path, directory = false, size = file.size))
                },
                onRefreshCommands = vm::refreshNativeCommands,
                onRefreshReferences = { vm.refreshReferences() },
            ),
            runtime = WorkspaceRuntimeControlsBindings(
                sessionModel = vm.sessionModel,
                sessionEffort = vm.sessionEffort,
                hostModel = vm.hostChoice.model,
                hostEffort = vm.hostChoice.effort,
                models = vm.models,
                modelCatalogStatus = vm.modelCatalogStatus,
                modelsLoading = vm.modelsLoading,
                newChatModels = vm.newChatModels,
                newChatModelCatalogStatus = vm.newChatModelCatalogStatus,
                newChatModelsScope = vm.newChatModelsScope,
                newChatModelsLoading = vm.newChatModelsLoading,
                chatAgents = vm.chatAgents,
                agentsLoading = vm.agentsLoading,
                agentsDiscoverAttempted = vm.agentsDiscoverAttempted,
                sessionAgent = vm.sessionAgent,
                backendCapabilities = vm.backendCapabilities,
                sessionCapabilities = vm.sessionCapabilities,
                sessionStatus = vm.sessionStatus,
                sessionStatusLoading = vm.sessionStatusLoading,
                sessionStatusError = vm.sessionStatusError,
                modeChanging = vm.modeChanging,
                modeUncertain = vm.modeUncertain,
                permissionProfiles = vm.permissionProfiles,
                permissionsWorking = vm.permissionsWorking,
                permissionsMessage = vm.permissionsMessage,
                usageWarning = vm.usageWarning,
                agyOptions = vm.agyOptions,
                agyOptionsLoading = vm.agyOptionsLoading,
                agyOptionsError = vm.agyOptionsError,
                agyOptionsUncertain = vm.agyOptionsUncertain,
                agyModeChanging = vm.agyModeChanging,
                agyModeRestoreRequired = vm.agyModeRestoreRequired,
                agyPendingModel = vm.agyPendingModel,
                agyPendingMode = vm.agyPendingMode,
                goal = vm.goal,
                goalLoading = vm.goalLoading,
                goalWorking = vm.goalWorking,
                goalUncertain = vm.goalUncertain,
                goalError = vm.goalError,
                autoStartingSession = vm.autoStartingSession,
                onModelChoice = vm::chooseModel,
                onSessionStatus = { vm.refreshSessionStatus(force = false) },
                onRefreshSessionStatus = { vm.refreshSessionStatus(force = true) },
                onSilentSessionStatus = { vm.refreshSessionStatus(force = false, silent = true) },
                onSessionMode = vm::changeSessionMode,
                onSessionPermissions = vm::sessionPermissions,
                onRefreshAgyOptions = vm::refreshAntigravityOptions,
                onSetAgyOption = vm::setAntigravityOption,
                onGoalRefresh = vm::refreshGoal,
                onGoalSet = vm::setGoal,
                onGoalClear = vm::clearGoal,
            ),
            checkpoints = WorkspaceCheckpointsBindings(
                checkpoints = vm.checkpoints,
                currentCheckpointId = vm.currentCheckpointId,
                checkpointsLoading = vm.checkpointsLoading,
                checkpointsError = vm.checkpointsError,
                checkpointsUnsupportedReason = vm.checkpointsUnsupportedReason,
                checkpointPreview = vm.checkpointPreview,
                checkpointPreviewLoading = vm.checkpointPreviewLoading,
                checkpointPreviewError = vm.checkpointPreviewError,
                checkpointRestoring = vm.checkpointRestoring,
                restoredBanner = vm.restoredBanner,
                onRefreshCheckpoints = vm::refreshCheckpoints,
                onPreviewCheckpoint = vm::previewCheckpoint,
                onClearCheckpointPreview = vm::clearCheckpointPreview,
                onRestoreCheckpoint = vm::restoreCheckpoint,
                onDismissRestoredBanner = vm::dismissRestoredBanner,
            ),
            git = WorkspaceGitBindings(
                status = vm.gitStatus,
                statusLoading = vm.gitStatusLoading,
                statusError = vm.gitStatusError,
                activeDiff = vm.gitActiveDiff,
                diffLoading = vm.gitDiffLoading,
                diffError = vm.gitDiffError,
                diffTargetPath = vm.gitDiffTargetPath,
                diffTargetStaged = vm.gitDiffTargetStaged,
                branchesResult = vm.gitBranchesResult,
                branchesLoading = vm.gitBranchesLoading,
                branchesError = vm.gitBranchesError,
                stashesResult = vm.gitStashesResult,
                stashesLoading = vm.gitStashesLoading,
                stashesError = vm.gitStashesError,
                mutating = vm.gitMutating,
                mutatingAction = vm.gitMutatingAction,
                actionError = vm.gitActionError,
                actionSuccess = vm.gitActionSuccess,
                commitSuccessNonce = vm.gitCommitSuccessNonce,
                onRefreshStatus = { vm.refreshGitStatus(false) },
                onLoadFileDiff = vm::loadGitFileDiff,
                onClearActiveDiff = vm::clearGitActiveDiff,
                onRefreshBranches = { vm.refreshGitBranches(false) },
                onRefreshStashes = { vm.refreshGitStashes(false) },
                onStageFiles = vm::stageGitFiles,
                onDiscardFile = vm::discardGitFile,
                onCheckoutBranch = vm::checkoutGitBranch,
                onStashAction = vm::stashGitAction,
                onCommitStaged = vm::commitGitStaged,
                onPush = vm::pushGitBranch,
                onClearFeedback = vm::clearGitFeedback,
            ),
            previewBindings = PreviewWorkspaceBindings(
                targets = vm.previewTargets,
                targetsLoading = vm.previewTargetsLoading,
                targetsError = vm.previewTargetsError,
                activeTunnel = vm.activePreviewTunnel,
                tunnelConnecting = vm.previewTunnelConnecting,
                tunnelError = vm.previewTunnelError,
                annotationSending = vm.previewAnnotationSending,
                annotationError = vm.previewAnnotationError,
                annotationSentNonce = vm.previewAnnotationSentNonce,
                codeUpdated = vm.previewCodeUpdated,
                autoSuggest = appPrefs?.autoSuggestPreview ?: true,
                dismissedPorts = vm.previewDismissedPorts,
                openPaneNonce = vm.previewOpenPaneNonce,
                onRefreshTargets = { vm.refreshPreviewTargets(silent = false) },
                onOpenTarget = { target -> vm.openPreviewTarget(target) },
                onOpenRoute = { target, path -> vm.openPreviewTarget(target, initialPath = path, switchToPane = true) },
                onOpenLocalUrl = vm::openLocalPreviewUrl,
                onDismissSuggestion = vm::dismissPreviewSuggestion,
                onMarkReloaded = vm::markPreviewReloaded,
                onAskAgentToStartApp = vm::askAgentToStartApp,
                onRegisterPort = { port, label -> vm.registerPreviewPort(port, label) },
                onUnregisterTarget = vm::unregisterPreviewTarget,
                onCloseTunnel = { vm.closePreviewTunnel(dismissPort = true) },
                onClearAnnotationError = vm::clearPreviewAnnotationError,
                onSendAnnotation = vm::sendPreviewAnnotation,
            ),
            computerBindings = ComputerUseBindings(
                supported = vm.backendCapabilities.computerUse,
                connected = vm.connected,
                state = vm.computerUiState,
                onRefreshStatus = vm::refreshComputerStatus,
                onUpdateConfig = vm::updateComputerConfig,
                onStartSandbox = vm::startComputerSandbox,
                onStopSandbox = vm::stopComputerSandbox,
                onLaunchApp = vm::launchComputerApp,
                onFetchFrame = vm::fetchComputerFrame,
                onSetWatching = vm::setComputerWatching,
                onSendInput = vm::sendComputerInput,
                onSetTakeover = vm::setComputerTakeover,
                onPanicStop = vm::panicStopComputer,
                onClipboardGet = vm::getComputerClipboard,
                onClipboardSet = vm::setComputerClipboard,
                onStartInternalBrowser = vm::startInternalBrowser,
                onStopInternalBrowser = vm::stopInternalBrowser,
                onOpenBrowserTab = vm::openBrowserTab,
                onSelectBrowserTab = vm::selectBrowserTab,
                onAttachBrowserTab = vm::attachBrowserTab,
                onNavigateBrowserTab = vm::navigateBrowserTab,
                onCloseBrowserTab = vm::closeBrowserTab,
                onClearBrowserProfile = vm::clearBrowserProfile,
                onSetViewSource = vm::setComputerViewSource,
                onPickBrowserElement = vm::pickBrowserElement,
                onRemovePickedElement = vm::removePickedElement,
                onClearPickedElements = vm::clearPickedElements,
                onDismissTakeoverAlert = vm::dismissComputerTakeoverAlert,
                onOpenHostSettings = { connectionSettings = true },
                openPaneNonce = pendingOpenComputerNonce,
            ),
            agentOrchestratorBindings = AgentOrchestratorBindings(
                agentAccounts = vm.agentAccounts,
                agentAccountsLoading = vm.agentAccountsLoading,
                agentAccountsError = vm.agentAccountsError,
                accountMutatingAgent = vm.accountMutatingAgent,
                accountLoginPrompt = vm.accountLoginPrompt,
                orchestratorConfig = vm.orchestratorConfig,
                orchestratorLoading = vm.orchestratorLoading,
                orchestratorSaving = vm.orchestratorSaving,
                orchestratorError = vm.orchestratorError,
                onRefreshAgentAccounts = vm::refreshAgentAccounts,
                onCreateAgentAccount = vm::createAgentAccount,
                onSwitchAgentAccount = vm::switchAgentAccount,
                onDeleteAgentAccount = vm::deleteAgentAccount,
                onStartAgentAccountLogin = vm::startAgentAccountLogin,
                onCancelAgentAccountLogin = vm::cancelAgentAccountLogin,
                onDismissAgentAccountLogin = vm::dismissAgentAccountLogin,
                onRefreshOrchestratorConfig = vm::refreshOrchestratorConfig,
                onSaveOrchestratorConfig = vm::saveOrchestratorConfig,
                orchestratorRoleModels = vm.orchestratorRoleModels,
                orchestratorRoleModelsStatus = vm.orchestratorRoleModelsStatus,
                orchestratorRoleModelsLoading = vm.orchestratorRoleModelsLoading,
                orchestratorRoleModelsScope = vm.orchestratorRoleModelsScope,
                onLoadOrchestratorRoleModels = { agent, ws -> vm.loadOrchestratorRoleModels(agent, ws) },
            ),
            hostReloadBindings = HostReloadBindings(
                state = vm.hostReloadState,
                onCancel = vm::cancelHostReload,
            ),
            orchestratorWorkspace = OrchestratorWorkspaceState(
                runs = vm.orchestratorRuns,
                activeRunId = vm.activeOrchestratorRunId,
                runLoading = vm.orchestratorRunLoading,
                runActionBusy = vm.orchestratorRunActionBusy,
                runError = vm.orchestratorRunError,
                openPaneNonce = vm.openOrchestratorPaneNonce,
                pendingOpenPane = vm.pendingOrchestratorPaneOpen,
                hiddenStepThreadIds = vm.allKnownOrchStepThreadIds() -
                    vm.orchestratorRuns.mapNotNull { it.sourceThreadId.takeIf(String::isNotBlank) }.toSet(),
                onConsumeOpenPane = vm::consumeOrchestratorPaneOpen,
                onSetViewingPane = vm::setViewingOrchestratorPane,
                onClearRunError = vm::clearOrchestratorRunError,
                onRefreshRuns = { vm.refreshOrchestratorRuns() },
                onOpenRun = vm::openOrchestratorRun,
                onOpenStepConversation = { step, ws, fileWs -> vm.openOrchestratorStep(step, ws, fileWs) },
                onStartRun = { goalText, ws, proj, srcThread, planSummary, skipPlanner, skipDeployer, onSuccess ->
                    vm.startOrchestratorRun(
                        goal = goalText,
                        workspace = ws,
                        projectId = proj,
                        sourceThreadId = srcThread,
                        planSummary = planSummary,
                        skipPlanner = skipPlanner,
                        skipDeployer = skipDeployer,
                        onSuccess = onSuccess,
                    )
                },
                onApproveGate = vm::approveOrchestratorGate,
                onCancelRun = vm::cancelOrchestratorRun,
                onRetryRun = vm::retryOrchestratorRun,
                onSendFollowUp = { runId, message, replan, onSuccess ->
                    vm.sendOrchestratorFollowUp(
                        runId = runId,
                        message = message,
                        replan = replan,
                        onSuccess = onSuccess,
                    )
                },
                onCleanupWorktree = vm::cleanupOrchestratorWorktree,
                onDeleteRun = vm::deleteOrchestratorRun,
                onBindRunScope = vm::bindOrchestratorScope,
                onClearScopes = vm::clearOrchestratorScopes,
            ),
        )
    } else settingsState.SaveableStateProvider("host-settings") {
        HostSettings(
            hostName, vm.savedConnection, vm.keyLoaded,
            onImportKey = vm::importKey,
            onBack = { if (initiallyEditing || vm.savedConnection == null) onHome() else connectionSettings = false },
            onHome = onHome,
            onSubmit = { name, connection, connect ->
                val wasConnected = vm.connected
                if (vm.configure(connection)) {
                    onName(name)
                    if (connect) {
                        if (wasConnected) {
                            if (vm.connected) vm.disconnect()
                            openAfterConnect = true
                            onConnect(connection)
                        } else {
                            onConnect(connection)
                            if (vm.connected) connectionSettings = false
                            else if (vm.connecting) openAfterConnect = true
                        }
                    } else if (wasConnected) {
                        if (!vm.connected) onHome() else connectionSettings = false
                    } else {
                        onHome()
                    }
                }
                null
            },
            connecting = vm.connecting || vm.reconnecting,
            canImport = !vm.connected && !vm.connecting && !vm.reconnecting,
            connectionError = vm.error,
            beforePickKey = vm::prepareKeyImport,
            onDisconnect = if (vm.connected || vm.connecting || vm.reconnecting) vm::disconnect else null,
            connected = vm.connected,
            hostOpsRefreshing = vm.hostOps.hostOpsRefreshing,
            hostReloadState = vm.hostReloadState,
            onRefreshHostReload = { vm.refreshHostReloadStatus() },
            onStartHostReload = vm::startHostReload,
            onCancelHostReload = vm::cancelHostReload,
            hostStorageState = vm.hostStorageState,
            onRefreshHostStorage = { vm.refreshHostStorage() },
            onPreviewHostStorageCleanup = vm::previewHostStorageCleanup,
            onRunHostStorageCleanup = vm::runHostStorageCleanup,
            onClearHostStoragePreview = vm::clearHostStoragePreview,
            hostUpdateState = vm.hostUpdateState,
            onCheckHostUpdate = { vm.checkHostUpdate() },
            onApplyHostUpdate = vm::applyHostUpdate,
            hostDoctorState = vm.hostDoctorState,
            onRunHostDoctor = vm::runHostDoctor,
            hostExtensionsState = vm.hostExtensionsState,
            selectedWorkspace = vm.selectedWorkspace,
            onRefreshHostExtensions = vm::refreshHostExtensions,
            onToggleHostMcp = vm::toggleHostMcp,
            onToggleHostSkill = vm::toggleHostSkill,
            computerSupported = vm.backendCapabilities.computerUse,
            computerState = vm.computerUiState,
            onRefreshComputer = vm::refreshComputerStatus,
            onUpdateComputerConfig = vm::updateComputerConfig,
            onOpenComputerView = {
                connectionSettings = false
                pendingOpenComputerNonce++
            },
            onPanicStopComputer = vm::panicStopComputer,
            onClearBrowserProfile = vm::clearBrowserProfile,
            onConnectBrowser = vm::connectBrowser,
            onReloadBrowserExtension = vm::reloadBrowserExtension,
            onRegisterComputerMcp = vm::registerComputerMcp,
        )
    }
    pendingShare?.takeIf { !it.isExpired() && (it.text.isNotBlank() || it.uris.isNotEmpty()) }?.let { payload ->
        ShareTargetConfirmationSheet(
            payload = payload,
            hostName = hostName,
            connected = vm.connected,
            activeThread = activeShareThread,
            threads = vm.threads,
            titles = vm.titles,
            onConfirm = { chosenThread, includeUris ->
                if (chosenThread.isNotBlank() && chosenThread != vm.selected) {
                    vm.select(chosenThread)
                }
                if (payload.text.isNotBlank()) {
                    val existingDraft = vm.promptDrafts[chosenThread] ?: PromptDraft()
                    val mergedText = mergeSharedTextIntoDraft(existingDraft.text, payload.text)
                    vm.promptDrafts.update(
                        chosenThread,
                        PromptDraft(mergedText, referencesInText(mergedText, existingDraft.references)),
                    )
                }
                if (includeUris && payload.uris.isNotEmpty() && vm.connected && chosenThread.isNotBlank()) {
                    vm.attachments.fromPhone(
                        thread = chosenThread,
                        uris = payload.uris,
                        revision = vm.attachments.generation,
                        resolver = context.contentResolver,
                        appContext = context.applicationContext,
                        sendOriginal = appPrefs?.sendOriginalMedia == true,
                    )
                }
                connectionSettings = false
                ModexShareQueue.pendingSharePayload = null
            },
            onDismiss = { ModexShareQueue.pendingSharePayload = null },
        )
    }
}

@Composable
private fun ShareTargetConfirmationSheet(
    payload: PendingSharePayload,
    hostName: String,
    connected: Boolean,
    activeThread: String,
    threads: List<String>,
    titles: Map<String, String>,
    onConfirm: (chosenThread: String, includeUris: Boolean) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val hasText = payload.text.isNotBlank()
    val hasUris = payload.uris.isNotEmpty()
    val recentThreads = remember(threads, activeThread) {
        buildList {
            if (activeThread.isNotBlank()) add(activeThread)
            threads.forEach { tid ->
                if (tid.isNotBlank() && tid != activeThread) add(tid)
            }
        }.take(6)
    }
    var selectedThread by remember(payload.receivedAtMs, activeThread, recentThreads) {
        mutableStateOf(
            when {
                activeThread.isNotBlank() -> activeThread
                hasUris && recentThreads.isNotEmpty() -> recentThreads.first()
                else -> ""
            },
        )
    }
    val canAttachUris = hasUris && connected && selectedThread.isNotBlank()
    val canConfirmPrimary = if (hasUris) canAttachUris else hasText

    ModexBottomSheet(
        title = tr("Share to chat", "Chia sẻ vào cuộc trò chuyện"),
        onDismiss = onDismiss,
    ) {
        Column(
            Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(
                tr("Host: $hostName", "Máy chủ: $hostName"),
                style = MaterialTheme.typography.labelMedium,
                color = palette.subtext,
            )
            SheetGroupCard {
                Column(
                    Modifier.fillMaxWidth().padding(14.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (hasText) {
                        Text(
                            payload.text,
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.text,
                            maxLines = 3,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    if (hasUris) {
                        Text(
                            tr(
                                "${payload.uris.size} attachment(s) ready to upload",
                                "${payload.uris.size} tệp đính kèm sẵn sàng tải lên",
                            ),
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.accent,
                        )
                    }
                }
            }
            if (hasUris && (!connected || selectedThread.isBlank())) {
                Text(
                    if (!connected) {
                        tr(
                            "Connect to this host and pick an existing chat to upload shared files.",
                            "Hãy kết nối máy chủ này và chọn một cuộc trò chuyện để tải tệp lên.",
                        )
                    } else {
                        tr(
                            "Select an existing chat below to upload shared files.",
                            "Hãy chọn một cuộc trò chuyện có sẵn bên dưới để tải tệp lên.",
                        )
                    },
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.warning,
                )
            }
            SheetGroupCard {
                Column(Modifier.fillMaxWidth()) {
                    if (!hasUris) {
                        SheetActionRow(
                            title = tr("New chat", "Cuộc trò chuyện mới"),
                            subtitle = if (selectedThread.isBlank()) tr("Selected", "Đang chọn") else "",
                            selected = selectedThread.isBlank(),
                            onClick = { selectedThread = "" },
                        )
                    }
                    recentThreads.forEachIndexed { idx, tid ->
                        if (idx > 0 || !hasUris) {
                            HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                        }
                        val label = titles[tid]?.takeIf(String::isNotBlank) ?: tid.take(12)
                        SheetActionRow(
                            title = label,
                            subtitle = if (tid == activeThread) tr("Current chat", "Cuộc trò chuyện hiện tại") else "",
                            selected = selectedThread == tid,
                            onClick = { selectedThread = tid },
                        )
                    }
                }
            }
            if (hasText && hasUris && !canAttachUris) {
                OutlinedButton(
                    onClick = { onConfirm(selectedThread, false) },
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                ) {
                    Text(tr("Insert text only", "Chỉ chèn nội dung chữ"))
                }
            }
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                OutlinedButton(
                    onClick = onDismiss,
                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                ) {
                    Text(tr("Cancel", "Hủy"))
                }
                Button(
                    onClick = { onConfirm(selectedThread, hasUris) },
                    enabled = canConfirmPrimary,
                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                ) {
                    Text(
                        if (hasUris) {
                            tr("Attach & insert", "Đính kèm & chèn")
                        } else {
                            tr("Insert into draft", "Chèn vào bản nháp")
                        },
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}
