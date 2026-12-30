package dev.modex

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.DpOffset
import androidx.compose.ui.unit.dp
import org.json.JSONObject

@Composable
internal fun SessionsScreen(
    host: String,
    status: String,
    connected: Boolean,
    canSwitch: Boolean,
    selected: String,
    cachedThreadIds: Set<String> = emptySet(),
    offlineViewingThread: String = "",
    threads: List<String>,
    titles: Map<String, String>,
    runningThreads: Set<String>,
    actionThreads: Set<String>,
    decisions: List<JSONObject>,
    archived: Boolean,
    onArchived: (Boolean) -> Unit,
    hasMore: Boolean,
    error: String,
    threadListLoading: Boolean,
    threadListStatus: String,
    threadWorkspaces: Map<String, String>,
    threadAgents: Map<String, String>,
    chatAgents: List<ChatAgent>,
    registeredProjects: List<RemoteProject>,
    projectMembership: Map<String, String>,
    projectStatus: String,
    backendCapabilities: BackendCapabilities,
    attachmentWorking: Boolean,
    search: String,
    onSearch: (String) -> Unit,
    agentFilter: String,
    onAgentFilter: (String) -> Unit,
    expandedProjects: List<String>,
    onToggleProject: (String) -> Unit,
    projectsCollapsed: Boolean = false,
    onToggleProjectsCollapsed: () -> Unit = {},
    onCollapseAllProjects: () -> Unit = {},
    pinnedThreads: List<String> = emptyList(),
    unreadThreads: Set<String> = emptySet(),
    queuedCountsByThread: Map<String, Int> = emptyMap(),
    previousThreadId: String? = null,
    onTogglePinThread: (String) -> Unit = {},
    onMarkAllRead: () -> Unit = {},
    onSwitchToPreviousThread: () -> Unit = {},
    onSelect: (String) -> Unit,
    onRefresh: () -> Unit,
    onMore: () -> Unit,
    onNewChat: (String, String) -> Unit,
    onNewProject: () -> Unit,
    actionProjects: Set<String> = emptySet(),
    onDeleteProject: (RemoteProject) -> Unit = {},
    onSessionAction: (String, String) -> Unit,
    onHome: (() -> Unit)?,
    onConnection: () -> Unit,
    onAppSettings: (() -> Unit)? = null,
    onOpenGlobalSearch: (() -> Unit)? = null,
    onClose: () -> Unit,
    backEnabled: Boolean = true,
    connecting: Boolean = false,
    onDisconnect: (() -> Unit)? = null,
    orchestratorRuns: List<OrchestratorRun> = emptyList(),
    activeOrchestratorRunId: String = "",
    viewingOrchestratorPane: Boolean = false,
    hiddenThreadIds: Set<String> = emptySet(),
    onOpenOrchestratorRun: (String) -> Unit = {},
    onDeleteOrchestratorRun: (String) -> Unit = {},
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val glassy = uiStyle == ModexUiStyle.GLASSY
    val enhanced = LocalModexEnhancedEffects.current
    val cardBase = if (glassy && palette.isDark) palette.surface else palette.mantle
    var searchOpen by rememberSaveable { mutableStateOf(search.isNotBlank()) }
    var filterOpen by rememberSaveable { mutableStateOf(false) }
    var runningOnly by rememberSaveable(host) { mutableStateOf(false) }
    var unreadOnly by rememberSaveable(host) { mutableStateOf(false) }
    val effectiveRunningOnly = runningOnly && !archived
    val effectiveUnreadOnly = unreadOnly && !archived
    LaunchedEffect(archived) {
        if (archived) {
            runningOnly = false
            unreadOnly = false
        }
    }
    val canCreateProject = backendCapabilities.projects && backendCapabilities.projectCreation
    var createMenuOpen by remember(host, archived, canSwitch, canCreateProject) { mutableStateOf(false) }
    var confirmDisconnect by remember(host) { mutableStateOf(false) }
    var deletingOrchRun by remember(host) { mutableStateOf<OrchestratorRun?>(null) }
    val searchFocus = remember { FocusRequester() }
    var showAllOrchestratorRuns by rememberSaveable(host) { mutableStateOf(false) }
    BackHandler(enabled = backEnabled) {
        if (searchOpen && search.isNotBlank()) {
            onSearch("")
        } else if (searchOpen) {
            searchOpen = false
        } else {
            onClose()
        }
    }
    LaunchedEffect(searchOpen) {
        if (searchOpen) runCatching { searchFocus.requestFocus() }
    }
    val candidateThreads = remember(threads, orchestratorRuns, hiddenThreadIds) {
        filterSidebarThreads(threads, orchestratorRuns, hiddenThreadIds)
    }
    val effectiveAgentFilter = if (backendCapabilities.runtimeRouting) agentFilter else ALL_AGENTS
    val hasFacetFilter = !archived && (effectiveRunningOnly || effectiveUnreadOnly || effectiveAgentFilter != ALL_AGENTS)
    val hasActiveFilter = search.isNotBlank() || hasFacetFilter
    val rawVisible = visibleThreads(
        candidateThreads,
        effectiveAgentFilter,
        search,
        threadAgents,
        titles,
        threadWorkspaces,
    )
    val visible = rawVisible.filter { id ->
        (!effectiveRunningOnly || id in runningThreads) && (!effectiveUnreadOnly || id in unreadThreads)
    }
    val pinnedSet = if (archived) emptySet() else pinnedThreads.toSet()
    val visibleSet = visible.toSet()
    val pinnedVisible = if (archived) emptyList() else pinnedThreads.filter { it in visibleSet }
    val unpinnedVisible = if (pinnedSet.isEmpty()) visible else visible.filterNot(pinnedSet::contains)
    val projects = if (!backendCapabilities.projects || archived) emptyMap()
        else projectSessions(registeredProjects, unpinnedVisible, projectMembership, threadWorkspaces)
    val visibleProjects = if (!backendCapabilities.projects || archived) emptyList()
        else filterSidebarProjects(registeredProjects, projects, search, hasFacetFilter)
    val projectThreads = projects.values.flatten().toSet()

    val sessionsScreenDesc = tr("Sessions screen", "Màn hình phiên trò chuyện")
    val hostFallback = tr("Host", "Máy chủ")

    val sessionsBackdrop = rememberLiquidGlassBackdropState()
    val liquidGlassActive = glassy && sessionsBackdrop.active

    Surface(
        color = if (glassy) Color.Transparent else palette.base,
        contentColor = palette.text,
        modifier = Modifier
            .fillMaxSize()
            .then(if (!liquidGlassActive) Modifier.modexAmbientGlassBackdrop() else Modifier)
            .let { base ->
                if (glassy) {
                    val topEdge = if (enhanced) {
                        Color.White.copy(alpha = if (palette.isDark) 0.22f else 0.80f)
                    } else {
                        softHairline(palette)
                    }
                    val bottomEdge = if (enhanced) {
                        palette.hairline.copy(alpha = if (palette.isDark) 0.45f else 0.55f)
                    } else {
                        softHairline(palette)
                    }
                    base.drawWithContent {
                        drawContent()
                        val stroke = 0.75.dp.toPx()
                        drawLine(
                            brush = Brush.verticalGradient(listOf(topEdge, bottomEdge)),
                            start = Offset(size.width - stroke / 2f, 0f),
                            end = Offset(size.width - stroke / 2f, size.height),
                            strokeWidth = stroke,
                        )
                    }
                } else base
            }
            .semantics { contentDescription = sessionsScreenDesc },
    ) {
        val density = LocalDensity.current
        var topOverlayHeightPx by remember { mutableIntStateOf(0) }
        var bottomDockHeightPx by remember { mutableIntStateOf(0) }
        val topClearance = if (topOverlayHeightPx > 0) with(density) { topOverlayHeightPx.toDp() } else 56.dp
        val bottomClearance = if (bottomDockHeightPx > 0) with(density) { bottomDockHeightPx.toDp() } else 128.dp
        CompositionLocalProvider(LocalLiquidGlassBackdrop provides sessionsBackdrop) {
        Box(Modifier.fillMaxSize()) {
            Box(
                Modifier
                    .fillMaxSize()
                    .then(
                        if (liquidGlassActive) {
                            Modifier
                                .liquidGlassBackdropSource(sessionsBackdrop)
                                .modexAmbientGlassBackdrop()
                        } else {
                            Modifier
                        },
                    ),
            ) {
            LazyColumn(
                Modifier
                    .fillMaxSize()
                    .modexSymmetricCutoutHorizontalPadding()
                    .modexChromeEdgeFade(
                        topClearance = topClearance,
                        bottomClearance = bottomClearance,
                    ),
                contentPadding = PaddingValues(
                    start = 12.dp,
                    end = 12.dp,
                    top = topClearance + 10.dp,
                    bottom = bottomClearance + 10.dp,
                ),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                val filteredRuns = if (archived || effectiveAgentFilter != ALL_AGENTS) emptyList() else orchestratorRuns.filter { run ->
                    if (effectiveRunningOnly && !run.isActive) return@filter false
                    val q = search.trim()
                    q.isBlank() ||
                        run.title.contains(q, ignoreCase = true) ||
                        run.goal.contains(q, ignoreCase = true) ||
                        run.workspace.contains(q, ignoreCase = true)
                }
                if (filteredRuns.isNotEmpty()) {
                    item(key = "orchestrator-header") {
                        Text(
                            tr("ORCHESTRATOR", "ĐIỀU PHỐI"),
                            Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                            color = palette.subtext,
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                    val visibleRuns = if (showAllOrchestratorRuns || filteredRuns.size <= 5) filteredRuns else filteredRuns.take(5)
                    items(visibleRuns, key = { "orch-run-${it.id}" }) { run ->
                        OrchestratorRunRow(
                            run = run,
                            isCurrent = viewingOrchestratorPane && run.id == activeOrchestratorRunId,
                            connected = connected,
                            cardBase = cardBase,
                            glassy = glassy,
                            onOpen = { onOpenOrchestratorRun(run.id) },
                            onDeleteRequest = { deletingOrchRun = run },
                        )
                    }
                    if (filteredRuns.size > 5 && !showAllOrchestratorRuns) {
                        item(key = "orchestrator-more") {
                            TextButton(
                                onClick = { showAllOrchestratorRuns = true },
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Text(tr("Show all ${filteredRuns.size} runs", "Xem tất cả ${filteredRuns.size} phiên"))
                            }
                        }
                    }
                }
                if (!archived && previousThreadId != null && previousThreadId != selected) {
                    val prevTitle = titles[previousThreadId] ?: previousThreadId.take(8)
                    item(key = "quick-prev-chat") {
                        PreviousChatQuickRow(
                            prevTitle = prevTitle,
                            cardBase = cardBase,
                            glassy = glassy,
                            onClick = { onSwitchToPreviousThread(); onClose() },
                        )
                    }
                }
                if (pinnedVisible.isNotEmpty()) {
                    item(key = "section:pinned") {
                        Text(
                            tr("PINNED", "ĐÃ GHIM"),
                            Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                            color = palette.accent,
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                    items(pinnedVisible, key = { "pinned:$it" }) { id ->
                        val runtime = threadAgents[id] ?: connectionThreadAgent(backendCapabilities, JSONObject().put("id", id))
                        val rowCaps = runtimeCapabilities(backendCapabilities, chatAgents, runtime)
                        FullSessionRow(
                            id = id,
                            title = titles[id],
                            agentId = runtime,
                            agentLabel = chatAgents.firstOrNull { it.id == runtime }?.label ?: rowCaps.label,
                            selected = !viewingOrchestratorPane && (id == selected || (!connected && id == offlineViewingThread)),
                            enabled = canSwitch || (!connected && id in cachedThreadIds),
                            running = id in runningThreads,
                            unread = !archived && id in unreadThreads,
                            queuedCount = queuedCountsByThread[id] ?: 0,
                            pinned = true,
                            onTogglePin = { onTogglePinThread(id) },
                            archived = false,
                            working = id in actionThreads,
                            canFork = decisions.none { it.optString("thread_id") == id },
                            actionsEnabled = rowCaps.sessionLifecycle,
                            renameEnabled = rowCaps.sessionRename,
                            onAction = onSessionAction,
                            onClick = { onSelect(id); onClose() },
                        )
                    }
                }
                val effectiveProjectsCollapsed = isProjectsSectionCollapsed(
                    collapsed = projectsCollapsed,
                    hasActiveFilter = hasActiveFilter,
                    visibleProjectCount = visibleProjects.size,
                )
                val hasExpandedVisibleProject = !effectiveProjectsCollapsed &&
                    !hasActiveFilter &&
                    visibleProjects.any { it.id in expandedProjects }
                val collapsedHasRunningChild = effectiveProjectsCollapsed &&
                    visibleProjects.any { p -> projects[p.id].orEmpty().any { it in runningThreads } }
                if (backendCapabilities.projects && !archived && (visibleProjects.isNotEmpty() || (!hasActiveFilter && backendCapabilities.projectCreation))) {
                    item(key = "projects-header") {
                        val headerEnabled = visibleProjects.isNotEmpty() && !hasActiveFilter
                        val headerInteraction = remember { MutableInteractionSource() }
                        val headerStateDesc = if (effectiveProjectsCollapsed) {
                            tr("collapsed", "đang thu gọn")
                        } else {
                            tr("expanded", "đang mở rộng")
                        }
                        val headerDesc = if (effectiveProjectsCollapsed) {
                            tr("Expand projects", "Mở rộng danh sách dự án")
                        } else {
                            tr("Collapse all projects", "Thu gọn toàn bộ dự án")
                        }
                        val runningProjectDesc = tr("Project has running turn", "Có phiên đang chạy trong dự án")
                        val collapseAllInteraction = remember { MutableInteractionSource() }
                        val collapseAllPillColor = if (glassy) {
                            modexGlassSurfaceColor(cardBase, palette, strong = false)
                        } else {
                            palette.surface
                        }
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 48.dp)
                                .padding(horizontal = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Row(
                                modifier = Modifier
                                    .weight(1f)
                                    .heightIn(min = 48.dp)
                                    .clip(RoundedCornerShape(10.dp))
                                    .then(
                                        if (headerEnabled) {
                                            Modifier
                                                .clickable(
                                                    interactionSource = headerInteraction,
                                                    indication = null,
                                                    role = Role.Button,
                                                    onClick = onToggleProjectsCollapsed,
                                                )
                                                .semantics {
                                                    contentDescription = headerDesc
                                                    stateDescription = headerStateDesc
                                                }
                                        } else {
                                            Modifier
                                        },
                                    )
                                    .padding(horizontal = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                if (visibleProjects.isNotEmpty()) {
                                    Box(Modifier.size(16.dp), contentAlignment = Alignment.Center) {
                                        ChatGlyph(
                                            if (effectiveProjectsCollapsed) ChatIcon.ChevronRight else ChatIcon.ChevronDown,
                                            color = palette.subtext,
                                        )
                                    }
                                }
                                Text(
                                    tr("PROJECTS", "DỰ ÁN"),
                                    color = palette.subtext,
                                    style = MaterialTheme.typography.labelSmall,
                                    fontWeight = FontWeight.SemiBold,
                                )
                                if (visibleProjects.isNotEmpty()) {
                                    Text(
                                        "${visibleProjects.size}",
                                        color = palette.subtext.copy(alpha = 0.8f),
                                        style = MaterialTheme.typography.labelSmall,
                                    )
                                }
                                if (collapsedHasRunningChild) {
                                    CircularProgressIndicator(
                                        modifier = Modifier
                                            .size(12.dp)
                                            .semantics { contentDescription = runningProjectDesc },
                                        strokeWidth = 1.5.dp,
                                        color = palette.accent,
                                    )
                                }
                            }
                            if (hasExpandedVisibleProject) {
                                val collapseFoldersDesc = tr(
                                    "Collapse open project folders",
                                    "Thu gọn tất cả thư mục dự án",
                                )
                                Box(
                                    modifier = Modifier
                                        .heightIn(min = 48.dp)
                                        .clickable(
                                            interactionSource = collapseAllInteraction,
                                            indication = null,
                                            role = Role.Button,
                                            onClick = onCollapseAllProjects,
                                        )
                                        .semantics { contentDescription = collapseFoldersDesc }
                                        .padding(horizontal = 4.dp),
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Box(
                                        modifier = Modifier
                                            .background(collapseAllPillColor, CircleShape)
                                            .padding(horizontal = 10.dp, vertical = 5.dp),
                                    ) {
                                        Text(
                                            tr("Collapse all", "Thu gọn"),
                                            color = palette.subtext,
                                            style = MaterialTheme.typography.labelSmall,
                                            fontWeight = FontWeight.Medium,
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
                if (backendCapabilities.projects && !archived && projectStatus.isNotEmpty()) {
                    item { Text(projectStatus, Modifier.padding(12.dp), color = palette.subtext, style = MaterialTheme.typography.bodySmall) }
                }
                if (backendCapabilities.projects && !archived && threadListLoading && registeredProjects.isEmpty() && !hasActiveFilter) {
                    item(key = "projects-skeleton") {
                        Column(Modifier.fillMaxWidth().padding(bottom = 6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            repeat(2) {
                                SkeletonCard(lines = listOf(0.55f), contentDesc = tr("Loading projects", "Đang tải dự án"))
                            }
                        }
                    }
                } else if (backendCapabilities.projects && !archived && backendCapabilities.projectCreation && registeredProjects.isEmpty() && !hasActiveFilter) {
                    item(key = "projects-empty") {
                        EmptyProjectsCard(
                            createEnabled = canSwitch && !attachmentWorking,
                            cardBase = cardBase,
                            glassy = glassy,
                            onCreate = { onClose(); onNewProject() },
                        )
                    }
                }
                if (!effectiveProjectsCollapsed) {
                    visibleProjects
                        .forEach { project ->
                            val path = project.id
                            val ids = projects[path].orEmpty()
                            val expanded = path in expandedProjects || (hasActiveFilter && ids.isNotEmpty())
                            val projectBusy = project.id in actionProjects
                            val canProjectMenu = backendCapabilities.projectDeletion && canSwitch && !projectBusy
                            item(key = "folder:$path") {
                                ProjectFolderRow(
                                    project = project,
                                    expanded = expanded,
                                    connected = connected,
                                    canSwitch = canSwitch,
                                    projectBusy = projectBusy,
                                    canProjectMenu = canProjectMenu,
                                    cardBase = cardBase,
                                    glassy = glassy,
                                    onToggle = { onToggleProject(path) },
                                    onNewChat = { onNewChat(project.roots.firstOrNull().orEmpty(), project.id) },
                                    onDeleteProject = { onDeleteProject(project) },
                                )
                            }
                            if (expanded) {
                                items(ids, key = { "project:$it" }) { id ->
                                    val runtime = threadAgents[id] ?: connectionThreadAgent(backendCapabilities, JSONObject().put("id", id))
                                    val rowCaps = runtimeCapabilities(backendCapabilities, chatAgents, runtime)
                                    FullSessionRow(
                                        id = id,
                                        title = titles[id],
                                        agentId = runtime,
                                        agentLabel = chatAgents.firstOrNull { it.id == runtime }?.label ?: rowCaps.label,
                                        selected = !viewingOrchestratorPane && (id == selected || (!connected && id == offlineViewingThread)),
                                        enabled = canSwitch || (!connected && id in cachedThreadIds),
                                        running = id in runningThreads,
                                        unread = !archived && id in unreadThreads,
                                        queuedCount = queuedCountsByThread[id] ?: 0,
                                        pinned = id in pinnedSet,
                                        onTogglePin = if (!archived) ({ onTogglePinThread(id) }) else null,
                                        modifier = Modifier.padding(start = 16.dp),
                                        archived = archived,
                                        working = id in actionThreads,
                                        canFork = decisions.none { it.optString("thread_id") == id },
                                        actionsEnabled = rowCaps.sessionLifecycle,
                                        renameEnabled = rowCaps.sessionRename,
                                        onAction = onSessionAction,
                                        onClick = { onSelect(id); onClose() },
                                    )
                                }
                            }
                        }
                }

                val recents = unpinnedVisible.filterNot(projectThreads::contains)
                if (visible.isEmpty()) {
                    if (threadListLoading) {
                        item(key = "sessions-skeleton") {
                            val pulse = rememberSkeletonPulse("sessionsSkeleton")
                            Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                repeat(4) {
                                    SkeletonListRow(leadingSize = 18.dp, showTrailing = true, pulseAlpha = pulse.value)
                                }
                            }
                        }
                    } else {
                        item(key = "sessions-empty") {
                            Text(
                                if (!hasActiveFilter) tr("No conversations yet", "Chưa có cuộc trò chuyện nào")
                                else tr("No matching conversations", "Không tìm thấy cuộc trò chuyện phù hợp"),
                                Modifier.padding(horizontal = 10.dp, vertical = 12.dp),
                                color = palette.subtext,
                                style = MaterialTheme.typography.bodyMedium,
                            )
                        }
                    }
                }
                if (recents.isNotEmpty()) {
                    item {
                        Text(
                            if (archived) tr("ARCHIVED", "ĐÃ LƯU TRỮ") else tr("RECENTS", "GẦN ĐÂY"),
                            Modifier.padding(horizontal = 10.dp, vertical = 8.dp),
                            color = palette.subtext,
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                    items(recents, key = { "recent:$it" }) { id ->
                        val runtime = threadAgents[id] ?: connectionThreadAgent(backendCapabilities, JSONObject().put("id", id))
                        val rowCaps = runtimeCapabilities(backendCapabilities, chatAgents, runtime)
                        FullSessionRow(
                            id = id,
                            title = titles[id],
                            agentId = runtime,
                            agentLabel = chatAgents.firstOrNull { it.id == runtime }?.label ?: rowCaps.label,
                            selected = !viewingOrchestratorPane && (id == selected || (!connected && id == offlineViewingThread)),
                            enabled = canSwitch || (!connected && id in cachedThreadIds),
                            running = id in runningThreads,
                            unread = !archived && id in unreadThreads,
                            queuedCount = queuedCountsByThread[id] ?: 0,
                            pinned = id in pinnedSet,
                            onTogglePin = if (!archived) ({ onTogglePinThread(id) }) else null,
                            archived = archived,
                            working = id in actionThreads,
                            canFork = decisions.none { it.optString("thread_id") == id },
                            actionsEnabled = rowCaps.sessionLifecycle,
                            renameEnabled = rowCaps.sessionRename,
                            onAction = onSessionAction,
                            onClick = { onSelect(id); onClose() },
                        )
                    }
                }
                if (hasMore && !threadListLoading) {
                    item { TextButton(onClick = onMore, enabled = connected) { Text(tr("Load more", "Tải thêm")) } }
                }
                if (backendCapabilities.sessionLifecycle) {
                    item {
                        TextButton(
                            onClick = { onSearch(""); onArchived(!archived) },
                            enabled = connected,
                            modifier = Modifier.padding(top = 4.dp),
                        ) {
                            Text(
                                if (archived) tr("Back to sessions", "Quay lại phiên trò chuyện")
                                else tr("Archived conversations", "Cuộc trò chuyện đã lưu trữ"),
                                color = palette.subtext,
                            )
                        }
                    }
                }
            }
            }

            // Layer 2: Full-bleed frosted glass top bar + status strip overlay
            Column(
                Modifier
                    .align(Alignment.TopCenter)
                    .fillMaxWidth()
                    .onSizeChanged { topOverlayHeightPx = it.height },
            ) {
                // Compact 52dp top app bar (AGENTS.md compliant — no oversized hero title).
                ModexGlassTopBar(applyStatusBarPadding = true, applyHorizontalCutoutPadding = true, showDivider = !glassy) {
                    Row(
                        Modifier.fillMaxWidth().height(52.dp).padding(horizontal = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        ModexHeaderCircleButton(
                            icon = ChatIcon.Close,
                            description = tr("Close sessions", "Đóng danh sách phiên"),
                            onClick = onClose,
                            buttonSize = 48.dp,
                            circleSize = 36.dp,
                            glyphSize = 18.dp,
                        )
                        Column(Modifier.weight(1f).padding(horizontal = 4.dp)) {
                            Text(
                                if (archived) tr("Archived", "Đã lưu trữ") else tr("Sessions", "Phiên trò chuyện"),
                                style = MaterialTheme.typography.titleMedium,
                                fontWeight = FontWeight.SemiBold,
                                color = palette.text,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Text(
                                listOf(host.ifBlank { hostFallback }, status).joinToString(" · "),
                                style = MaterialTheme.typography.labelSmall,
                                color = if (connected) palette.accent else palette.subtext,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        if (!archived && unreadThreads.isNotEmpty()) {
                            ModexHeaderCircleButton(
                                icon = ChatIcon.Check,
                                description = tr("Mark all read", "Đánh dấu đã đọc hết"),
                                tint = palette.accent,
                                onClick = onMarkAllRead,
                                buttonSize = 48.dp,
                                circleSize = 36.dp,
                                glyphSize = 18.dp,
                            )
                        }
                        if (onOpenGlobalSearch != null) {
                            ModexHeaderCircleButton(
                                icon = ChatIcon.Search,
                                description = tr("Search all conversations", "Tìm trong mọi cuộc trò chuyện"),
                                tint = palette.subtext,
                                onClick = onOpenGlobalSearch,
                                buttonSize = 48.dp,
                                circleSize = 36.dp,
                                glyphSize = 18.dp,
                            )
                        }
                        if (onAppSettings != null) {
                            ModexHeaderCircleButton(
                                icon = ChatIcon.Settings,
                                description = tr("App settings", "Cài đặt ứng dụng"),
                                tint = palette.subtext,
                                onClick = { onClose(); onAppSettings() },
                                buttonSize = 48.dp,
                                circleSize = 36.dp,
                                glyphSize = 18.dp,
                            )
                        }
                        val refreshEnabled = connected && !threadListLoading
                        val refreshInteraction = remember { MutableInteractionSource() }
                        val refreshPressed by refreshInteraction.collectModexPressedAsState(refreshEnabled)
                        val refreshBaseFill = modexGlassInnerControlColor(palette.surface, palette)
                        val refreshFill = if (refreshPressed && refreshEnabled) pressedContainerColor(refreshBaseFill, palette) else refreshBaseFill
                        val refreshLensTint = if (liquidGlassActive) {
                            modexLiquidGlassLensTintColor(palette, LiquidGlassRole.HEADER_CIRCLE, pressed = refreshPressed && refreshEnabled)
                        } else {
                            Color.Transparent
                        }
                        val refreshDesc = tr("Refresh", "Làm mới")
                        Box(
                            Modifier
                                .size(48.dp)
                                .clip(CircleShape)
                                .clickable(
                                    enabled = refreshEnabled,
                                    interactionSource = refreshInteraction,
                                    indication = null,
                                    role = Role.Button,
                                    onClick = onRefresh,
                                )
                                .semantics { contentDescription = refreshDesc },
                            contentAlignment = Alignment.Center,
                        ) {
                            Box(
                                Modifier
                                    .size(36.dp)
                                    .let { base ->
                                        if (liquidGlassActive) {
                                            base.modexLiquidGlassLens(
                                                shape = CircleShape,
                                                cornerRadius = 18.dp,
                                                tintColor = refreshLensTint,
                                                fallbackBase = palette.base,
                                                blurRadius = 14.dp,
                                                refractStrength = 9.dp,
                                                bevelWidth = 10.dp,
                                                rimIntensity = 0.90f,
                                            )
                                        } else {
                                            base
                                                .clip(CircleShape)
                                                .background(refreshFill, CircleShape)
                                                .modexGlassSheen(CircleShape, palette, strong = false)
                                        }
                                    },
                                contentAlignment = Alignment.Center,
                            ) {
                                if (threadListLoading) {
                                    CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.accent)
                                } else {
                                    ChatGlyph(
                                        ChatIcon.Refresh,
                                        color = if (refreshEnabled) palette.subtext else palette.subtext.copy(alpha = 0.5f),
                                        glyphSize = 18.dp,
                                    )
                                }
                            }
                        }
                    }
                }
                if (error.isNotBlank() || threadListStatus.isNotBlank()) {
                    val stripBg = modexGlassEdgeBarPeakColor(palette, uiStyle, enhanced)
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .background(stripBg)
                            .modexSymmetricCutoutHorizontalPadding()
                            .padding(horizontal = 16.dp, vertical = 6.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        if (error.isNotBlank()) {
                            Text(error, color = palette.danger, style = MaterialTheme.typography.bodySmall)
                        }
                        if (threadListStatus.isNotBlank()) {
                            Text(threadListStatus, color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                        }
                    }
                    HorizontalDivider(thickness = 0.5.dp, color = if (glassy) softHairline(palette).copy(alpha = 0.42f) else palette.hairline)
                }
            }

            // Layer 3: Unified full-bleed frosted glass bottom dock extending behind nav bar
            val dockHairline = softHairline(palette)
            val innerDividerColor = if (glassy) dockHairline.copy(alpha = 0.42f) else palette.hairline
            val canDisconnectHost = onDisconnect != null && (connected || connecting)
            Box(
                Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .onSizeChanged { bottomDockHeightPx = it.height }
                    .let { if (liquidGlassActive) it.modexLiquidGlassEdgeCurtain(fromTop = false) else it },
            ) {
                Surface(
                    color = if (glassy) Color.Transparent else palette.base,
                    contentColor = palette.text,
                    tonalElevation = 0.dp,
                    shadowElevation = 0.dp,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .let {
                                if (glassy && !liquidGlassActive) {
                                    it.background(modexGlassEdgeBarBrush(palette, uiStyle, enhanced, fromTop = false))
                                } else {
                                    it
                                }
                            },
                    ) {
                    if (!glassy) {
                        HorizontalDivider(thickness = 0.5.dp, color = palette.hairline)
                    }
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .windowInsetsPadding(WindowInsets.safeDrawing.union(WindowInsets.ime).only(WindowInsetsSides.Bottom))
                            .modexSymmetricCutoutHorizontalPadding(),
                    ) {
                        if (!searchOpen && (onHome != null || canDisconnectHost)) {
                            Row(
                                Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 12.dp, vertical = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Row(
                                    Modifier.weight(1f)
                                        .heightIn(min = 48.dp)
                                        .clip(RoundedCornerShape(10.dp))
                                        .clickable { onClose(); onConnection() }
                                        .padding(horizontal = 4.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    ChatGlyph(
                                        ChatIcon.Computer,
                                        color = if (connected) palette.accent else palette.subtext,
                                        glyphSize = 16.dp,
                                    )
                                    Text(
                                        host.ifBlank { hostFallback },
                                        style = MaterialTheme.typography.labelLarge,
                                        fontWeight = FontWeight.Medium,
                                        color = palette.text,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f, fill = false),
                                    )
                                    Text(
                                        "· $status",
                                        style = MaterialTheme.typography.labelSmall,
                                        color = if (connected) palette.accent else palette.subtext,
                                        maxLines = 1,
                                        softWrap = false,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                if (onHome != null) {
                                    val allHostsDesc = tr("All hosts", "Tất cả máy chủ")
                                    val hostsInteraction = remember { MutableInteractionSource() }
                                    val hostsPressed by hostsInteraction.collectModexPressedAsState()
                                    val hostsBtnBase = modexGlassInnerControlColor(cardControlSurfaceColor(palette), palette)
                                    val hostsBtnFill = if (hostsPressed) pressedContainerColor(hostsBtnBase, palette) else hostsBtnBase
                                    Box(
                                        Modifier.heightIn(min = 48.dp)
                                            .clip(CircleShape)
                                            .clickable(
                                                interactionSource = hostsInteraction,
                                                indication = null,
                                                role = Role.Button,
                                            ) { onClose(); onHome() }
                                            .semantics(mergeDescendants = true) { contentDescription = allHostsDesc },
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        Box(
                                            contentAlignment = Alignment.Center,
                                            modifier = Modifier
                                                .heightIn(min = 36.dp)
                                                .clip(CircleShape)
                                                .background(hostsBtnFill, CircleShape)
                                                .modexGlassSheen(CircleShape, palette, strong = false)
                                                .padding(horizontal = 14.dp, vertical = 6.dp),
                                        ) {
                                            Text(
                                                tr("Hosts", "Máy chủ"),
                                                style = MaterialTheme.typography.labelMedium,
                                                color = palette.text,
                                                maxLines = 1,
                                                softWrap = false,
                                            )
                                        }
                                    }
                                }
                                if (canDisconnectHost) {
                                    ModexHeaderCircleButton(
                                        icon = ChatIcon.Disconnect,
                                        description = tr("Disconnect host", "Ngắt kết nối máy chủ"),
                                        tint = palette.danger,
                                        onClick = { confirmDisconnect = true },
                                        buttonSize = 48.dp,
                                        circleSize = 36.dp,
                                        glyphSize = 18.dp,
                                    )
                                }
                            }
                            HorizontalDivider(
                                modifier = Modifier.padding(horizontal = if (glassy) 12.dp else 0.dp),
                                thickness = 0.5.dp,
                                color = innerDividerColor,
                            )
                        }

                        if (searchOpen) {
                            val searchPillBg = if (glassy) modexFloatingGlassOverlayColor(palette.mantle, palette) else palette.mantle
                            val baseFieldColors = modexOutlinedTextFieldColors()
                            Row(
                                Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 12.dp, vertical = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                OutlinedTextField(
                                    value = search,
                                    onValueChange = onSearch,
                                    placeholder = {
                                        Text(
                                            if (backendCapabilities.projects) tr("Search sessions or projects", "Tìm phiên hoặc dự án")
                                            else tr("Search sessions", "Tìm phiên trò chuyện"),
                                        )
                                    },
                                    singleLine = true,
                                    leadingIcon = { ChatGlyph(ChatIcon.Search, color = palette.subtext) },
                                    trailingIcon = {
                                        IconButton(
                                            onClick = { if (search.isNotEmpty()) onSearch("") else searchOpen = false },
                                            modifier = Modifier.size(48.dp),
                                        ) {
                                            ChatGlyph(ChatIcon.Close, tr("Clear search", "Xóa tìm kiếm"), color = palette.subtext)
                                        }
                                    },
                                    shape = CircleShape,
                                    colors = baseFieldColors.copy(
                                        focusedContainerColor = searchPillBg,
                                        unfocusedContainerColor = searchPillBg,
                                    ),
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .heightIn(min = 48.dp)
                                        .blockSidebarSwipe()
                                        .focusRequester(searchFocus),
                                )
                            }
                        } else Row(
                            Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 12.dp, vertical = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            val filterActive = filterOpen || agentFilter != ALL_AGENTS || archived || effectiveRunningOnly || effectiveUnreadOnly
                            val dockPillBase = modexGlassInnerControlColor(palette.surface, palette)
                            val filterBase = if (filterActive) {
                                modexGlassInnerControlColor(
                                    palette.accent.copy(alpha = if (palette.isDark) 0.18f else 0.14f),
                                    palette,
                                    accent = palette.accent,
                                )
                            } else {
                                dockPillBase
                            }
                            val filterInteraction = remember { MutableInteractionSource() }
                            val filterPressed by filterInteraction.collectModexPressedAsState()
                            val filterFill = if (filterPressed) pressedContainerColor(filterBase, palette) else filterBase
                            Box {
                                Row(
                                    Modifier
                                        .heightIn(min = 48.dp)
                                        .clip(CircleShape)
                                        .background(filterFill, CircleShape)
                                        .modexGlassSheen(CircleShape, palette, strong = false)
                                        .clickable(
                                            interactionSource = filterInteraction,
                                            indication = null,
                                            role = Role.Button,
                                            onClick = { filterOpen = !filterOpen },
                                        )
                                        .padding(horizontal = 14.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    ChatGlyph(ChatIcon.Filter, tr("Filter sessions", "Lọc phiên trò chuyện"), color = if (filterActive) palette.accent else palette.text)
                                    Text(
                                        if (archived) tr("Archived", "Đã lưu trữ")
                                        else if (effectiveUnreadOnly && agentFilter == ALL_AGENTS) tr("Unread", "Chưa đọc")
                                        else if (effectiveRunningOnly && agentFilter == ALL_AGENTS) tr("Running", "Đang chạy")
                                        else if (agentFilter != ALL_AGENTS) {
                                            chatAgents.firstOrNull { it.id == agentFilter }?.label ?: formatRuntimeLabel(agentFilter)
                                        } else tr("Filter", "Lọc"),
                                        style = MaterialTheme.typography.labelMedium,
                                        color = if (filterActive) palette.accent else palette.text,
                                    )
                                }
                                ModexFloatingMenu(
                                    expanded = filterOpen,
                                    onDismissRequest = { filterOpen = false },
                                    offset = DpOffset(0.dp, (-8).dp),
                                ) {
                                    if (backendCapabilities.runtimeRouting) {
                                        val allAgentsLabel = tr("All", "Tất cả")
                                        val filterAgents = buildList {
                                            add(ALL_AGENTS to allAgentsLabel)
                                            val known = chatAgents.map { it.id to it.label }.ifEmpty {
                                                backendCapabilities.runtimes.map { it to formatRuntimeLabel(it) }
                                            }
                                            addAll(known)
                                        }.distinctBy { it.first }
                                        val filterScroll = rememberScrollState()
                                        Text(
                                            tr("Agent", "Tác nhân"),
                                            style = MaterialTheme.typography.labelSmall,
                                            color = palette.subtext,
                                            modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 6.dp, bottom = 4.dp),
                                        )
                                        Row(
                                            Modifier.fillMaxWidth().horizontalScroll(filterScroll).padding(horizontal = 12.dp, vertical = 4.dp),
                                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                                        ) {
                                            filterAgents.forEach { (id, label) ->
                                                FilterChip(
                                                    selected = agentFilter == id,
                                                    onClick = { onAgentFilter(id) },
                                                    leadingIcon = if (id != ALL_AGENTS) ({ AgentLogo(id, size = 14.dp) }) else null,
                                                    label = { Text(label, maxLines = 1, softWrap = false) },
                                                )
                                            }
                                        }
                                        ModexPopoverDivider()
                                    }
                                    if (!archived) {
                                        val runningCount = rawVisible.count { it in runningThreads }
                                        val unreadCount = rawVisible.count { it in unreadThreads }
                                        ModexPopoverActionRow(
                                            icon = ChatIcon.Activity,
                                            title = tr("Running only ($runningCount)", "Chỉ đang chạy ($runningCount)"),
                                            selected = effectiveRunningOnly,
                                            trailing = if (effectiveRunningOnly) ({ ChatGlyph(ChatIcon.Check, color = palette.accent, glyphSize = 16.dp) }) else null,
                                            onClick = {
                                                filterOpen = false
                                                val next = !runningOnly
                                                runningOnly = next
                                                if (next) unreadOnly = false
                                            },
                                        )
                                        ModexPopoverActionRow(
                                            icon = ChatIcon.Check,
                                            title = tr("Unread only ($unreadCount)", "Chỉ chưa đọc ($unreadCount)"),
                                            selected = effectiveUnreadOnly,
                                            trailing = if (effectiveUnreadOnly) ({ ChatGlyph(ChatIcon.Check, color = palette.accent, glyphSize = 16.dp) }) else null,
                                            onClick = {
                                                filterOpen = false
                                                val next = !unreadOnly
                                                unreadOnly = next
                                                if (next) runningOnly = false
                                            },
                                        )
                                        if (unreadThreads.isNotEmpty()) {
                                            ModexPopoverActionRow(
                                                icon = ChatIcon.Check,
                                                title = tr("Mark all read", "Đánh dấu đã đọc hết"),
                                                onClick = {
                                                    filterOpen = false
                                                    onMarkAllRead()
                                                    unreadOnly = false
                                                },
                                            )
                                        }
                                    }
                                    if (backendCapabilities.sessionLifecycle) {
                                        ModexPopoverActionRow(
                                            icon = ChatIcon.Archive,
                                            title = tr("Archived conversations", "Cuộc trò chuyện đã lưu trữ"),
                                            selected = archived,
                                            enabled = connected,
                                            trailing = if (archived) ({ ChatGlyph(ChatIcon.Check, color = palette.accent, glyphSize = 16.dp) }) else null,
                                            onClick = {
                                                filterOpen = false
                                                onSearch("")
                                                onArchived(!archived)
                                            },
                                        )
                                    }
                                    ModexPopoverActionRow(
                                        icon = ChatIcon.Settings,
                                        title = tr("Host settings", "Cài đặt máy chủ"),
                                        onClick = {
                                            filterOpen = false
                                            onClose()
                                            onConnection()
                                        },
                                    )
                                }
                            }

                            val searchPlaceholder = tr("Search", "Tìm kiếm")
                            val searchInteraction = remember { MutableInteractionSource() }
                            val searchPressed by searchInteraction.collectModexPressedAsState()
                            val searchFill = if (searchPressed) pressedContainerColor(dockPillBase, palette) else dockPillBase
                            Row(
                                Modifier
                                    .weight(1f)
                                    .heightIn(min = 48.dp)
                                    .clip(CircleShape)
                                    .background(searchFill, CircleShape)
                                    .modexGlassSheen(CircleShape, palette, strong = false)
                                    .clickable(
                                        interactionSource = searchInteraction,
                                        indication = null,
                                        role = Role.Button,
                                        onClick = { searchOpen = !searchOpen },
                                    )
                                    .padding(horizontal = 14.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                ChatGlyph(ChatIcon.Search, tr("Search sessions", "Tìm phiên trò chuyện"), color = palette.subtext)
                                Text(
                                    search.ifBlank { searchPlaceholder },
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = if (search.isBlank()) palette.subtext else palette.text,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }

                            Box {
                                FilledIconButton(
                                    onClick = {
                                        if (canCreateProject) createMenuOpen = !createMenuOpen
                                        else onNewChat("", "")
                                    },
                                    enabled = canSwitch,
                                    shape = CircleShape,
                                    colors = IconButtonDefaults.filledIconButtonColors(
                                        containerColor = palette.accent,
                                        contentColor = palette.onAccent,
                                        disabledContainerColor = palette.surface,
                                        disabledContentColor = palette.subtext,
                                    ),
                                    modifier = Modifier.size(48.dp),
                                ) {
                                    ChatGlyph(ChatIcon.Attach, if (canCreateProject) tr("Create", "Tạo mới") else tr("New chat", "Cuộc trò chuyện mới"))
                                }
                                if (canCreateProject) {
                                    ModexFloatingMenu(
                                        expanded = createMenuOpen && canSwitch,
                                        onDismissRequest = { createMenuOpen = false },
                                        offset = DpOffset(0.dp, (-8).dp),
                                    ) {
                                        ModexPopoverActionRow(
                                            icon = ChatIcon.New,
                                            title = tr("New chat", "Cuộc trò chuyện mới"),
                                            enabled = canSwitch,
                                            onClick = {
                                                createMenuOpen = false
                                                onNewChat("", "")
                                            },
                                        )
                                        val projectEnabled = canSwitch && !attachmentWorking
                                        ModexPopoverActionRow(
                                            icon = ChatIcon.FolderPlus,
                                            title = tr("New project", "Dự án mới"),
                                            enabled = projectEnabled,
                                            onClick = {
                                                createMenuOpen = false
                                                onClose()
                                                onNewProject()
                                            },
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
            }
        }
        }
    }
    if (confirmDisconnect && onDisconnect != null) {
        val displayHost = host.ifBlank { hostFallback }
        ModexAlertDialog(
            onDismissRequest = { confirmDisconnect = false },
            title = { Text(tr("Disconnect from $displayHost?", "Ngắt kết nối khỏi $displayHost?")) },
            text = {
                Text(
                    tr(
                        "Active turns keep running on the host, and you can reconnect anytime.",
                        "Các lượt đang chạy vẫn tiếp tục trên máy chủ và bạn có thể kết nối lại bất cứ lúc nào.",
                    ),
                )
            },
            confirmButton = {
                Button(
                    colors = ButtonDefaults.buttonColors(
                        containerColor = palette.danger,
                        contentColor = contrastInkFor(palette.danger),
                    ),
                    onClick = {
                        confirmDisconnect = false
                        onClose()
                        onDisconnect()
                    },
                ) { Text(tr("Disconnect", "Ngắt kết nối")) }
            },
            dismissButton = {
                TextButton(onClick = { confirmDisconnect = false }) { Text(tr("Cancel", "Hủy")) }
            },
        )
    }
    deletingOrchRun?.let { target ->
        ModexAlertDialog(
            onDismissRequest = { deletingOrchRun = null },
            title = { Text(tr("Delete Orchestrator run?", "Xóa phiên Điều phối?")) },
            text = {
                Text(
                    tr(
                        "Permanently remove \"${target.title.ifBlank { target.goal }.ifBlank { target.id }}\" from history? Its isolated worktree (if any) will also be removed, while your workspace files and source chat remain untouched.",
                        "Xóa vĩnh viễn \"${target.title.ifBlank { target.goal }.ifBlank { target.id }}\" khỏi lịch sử? Worktree cách ly (nếu còn) cũng sẽ bị dọn, còn mã nguồn trong workspace và cuộc trò chuyện gốc vẫn được giữ nguyên.",
                    ),
                )
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        deletingOrchRun = null
                        onDeleteOrchestratorRun(target.id)
                    },
                ) {
                    Text(
                        tr("Delete run", "Xóa phiên"),
                        color = palette.danger,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            },
            dismissButton = {
                TextButton(onClick = { deletingOrchRun = null }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }
}
