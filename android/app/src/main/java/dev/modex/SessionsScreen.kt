package dev.modex

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.detectTapGestures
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
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onLongClick
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.DpOffset
import androidx.compose.ui.unit.dp
import org.json.JSONObject

@OptIn(ExperimentalFoundationApi::class)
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
    val haptic = LocalHapticFeedback.current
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

    Surface(
        color = if (glassy) Color.Transparent else palette.base,
        contentColor = palette.text,
        modifier = Modifier
            .fillMaxSize()
            .modexAmbientGlassBackdrop()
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
        Box(Modifier.fillMaxSize()) {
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
                        val isCurrent = viewingOrchestratorPane && run.id == activeOrchestratorRunId
                        val runShape = RoundedCornerShape(10.dp)
                        val baseColor = when {
                            isCurrent -> palette.accent.copy(alpha = if (glassy) (if (palette.isDark) 0.16f else 0.12f) else 0.14f)
                            glassy -> modexGlassSurfaceColor(cardBase, palette, strong = false)
                            else -> palette.mantle
                        }
                        val runBorder = if (glassy) {
                            modexGlassBorder(palette, accent = if (isCurrent) palette.accent.copy(alpha = 0.55f) else null)
                        } else {
                            BorderStroke(0.5.dp, if (isCurrent) palette.accent.copy(alpha = 0.5f) else palette.hairline)
                        }
                        var runMenu by remember(run.id) { mutableStateOf(false) }
                        var runTouchOffset by remember(run.id) { mutableStateOf<Offset?>(null) }
                        val runInteraction = remember { MutableInteractionSource() }
                        val runPressed by runInteraction.collectModexPressedAsState()
                        val runActionsLabel = tr("Actions for run ${run.title.ifBlank { run.goal }.ifBlank { run.id }}", "Tác vụ cho phiên ${run.title.ifBlank { run.goal }.ifBlank { run.id }}")
                        Box(Modifier.fillMaxWidth().padding(bottom = 2.dp)) {
                            Surface(
                                color = if (runPressed) pressedContainerColor(baseColor, palette) else baseColor,
                                shape = runShape,
                                border = runBorder,
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(runShape)
                                    .trackPopoverAnchor { runTouchOffset = it }
                                    .combinedClickable(
                                        interactionSource = runInteraction,
                                        indication = null,
                                        onClick = { onOpenOrchestratorRun(run.id) },
                                        onLongClickLabel = runActionsLabel,
                                        onLongClick = {
                                            haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                            runMenu = true
                                        },
                                    ),
                            ) {
                                Row(
                                    Modifier
                                        .fillMaxWidth()
                                        .heightIn(min = 48.dp)
                                        .modexGlassSheen(runShape, palette, strong = false)
                                        .padding(horizontal = 12.dp, vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    val stepAgent = run.steps.lastOrNull()?.agent.orEmpty()
                                    if (stepAgent.isNotBlank()) AgentLogo(stepAgent, size = 18.dp)
                                    else ChatGlyph(ChatIcon.Plugin, color = palette.accent, glyphSize = 18.dp)
                                    Column(Modifier.weight(1f)) {
                                        Text(
                                            run.title.ifBlank { run.goal }.ifBlank { run.id },
                                            style = MaterialTheme.typography.bodyMedium,
                                            fontWeight = if (isCurrent) FontWeight.SemiBold else FontWeight.Medium,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                        Text(
                                            orchestratorRunStatusLabel(run.status),
                                            style = MaterialTheme.typography.labelSmall,
                                            color = when (run.status) {
                                                OrchestratorRunStatus.FAILED -> palette.danger
                                                OrchestratorRunStatus.AWAITING_PLAN_APPROVAL -> palette.planAccent
                                                OrchestratorRunStatus.AWAITING_BUDGET_APPROVAL -> palette.warning
                                                OrchestratorRunStatus.COMPLETED, OrchestratorRunStatus.AWAITING_DEPLOY_APPROVAL -> palette.accent
                                                else -> palette.subtext
                                            },
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                    if (run.isActive) {
                                        CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = palette.accent)
                                    } else if (run.isTerminal) {
                                        val deleteRunDesc = tr("Delete run", "Xóa phiên")
                                        IconButton(
                                            onClick = { deletingOrchRun = run },
                                            enabled = connected,
                                            modifier = Modifier.size(48.dp).semantics { contentDescription = deleteRunDesc },
                                        ) {
                                            ChatGlyph(
                                                ChatIcon.Delete,
                                                color = palette.subtext,
                                                glyphSize = 18.dp,
                                            )
                                        }
                                    }
                                }
                            }
                            ModexTouchAnchoredFloatingMenu(
                                expanded = runMenu,
                                onDismissRequest = { runMenu = false },
                                touchOffset = runTouchOffset,
                            ) {
                                ModexPopoverActionRow(
                                    icon = ChatIcon.Plugin,
                                    title = tr("Open", "Mở"),
                                    onClick = { runMenu = false; onOpenOrchestratorRun(run.id) },
                                )
                                if (run.isTerminal) {
                                    ModexPopoverDivider()
                                    ModexPopoverActionRow(
                                        icon = ChatIcon.Delete,
                                        title = tr("Delete run", "Xóa phiên"),
                                        destructive = true,
                                        enabled = connected,
                                        onClick = { runMenu = false; deletingOrchRun = run },
                                    )
                                }
                            }
                        }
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
                if (backendCapabilities.projects && !archived && (visibleProjects.isNotEmpty() || (!hasActiveFilter && backendCapabilities.projectCreation))) {
                    item(key = "projects-header") {
                        Text(
                            tr("PROJECTS", "DỰ ÁN"),
                            Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                            color = palette.subtext,
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.SemiBold,
                        )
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
                        val createEnabled = canSwitch && !attachmentWorking
                        val emptyCardShape = RoundedCornerShape(12.dp)
                        Surface(
                            onClick = { onClose(); onNewProject() },
                            enabled = createEnabled,
                            color = if (glassy) modexGlassSurfaceColor(cardBase, palette, strong = false) else palette.mantle,
                            shape = emptyCardShape,
                            border = if (glassy) modexGlassBorder(palette) else BorderStroke(0.5.dp, palette.hairline),
                            modifier = Modifier.fillMaxWidth().padding(bottom = 6.dp),
                        ) {
                            Row(
                                Modifier
                                    .fillMaxWidth()
                                    .modexGlassSheen(emptyCardShape, palette, strong = false)
                                    .padding(horizontal = 14.dp, vertical = 12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                ChatGlyph(
                                    ChatIcon.FolderPlus,
                                    color = if (createEnabled) palette.accent else palette.subtext.copy(alpha = 0.5f),
                                )
                                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    Text(
                                        tr("Create a project", "Tạo dự án"),
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                        color = palette.text,
                                    )
                                    Text(
                                        tr("Organize chats and checkpoints by host folder", "Sắp xếp cuộc trò chuyện và điểm khôi phục theo thư mục máy chủ"),
                                        style = MaterialTheme.typography.bodySmall,
                                        color = palette.subtext,
                                    )
                                }
                                ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext)
                            }
                        }
                    }
                }
                if (!archived && previousThreadId != null && previousThreadId != selected) {
                    val prevTitle = titles[previousThreadId] ?: previousThreadId.take(8)
                    item(key = "quick-prev-chat") {
                        Surface(
                            onClick = { onSwitchToPreviousThread(); onClose() },
                            color = if (glassy) modexGlassSurfaceColor(cardBase, palette, strong = false) else palette.mantle,
                            shape = CircleShape,
                            border = modexGlassBorder(palette),
                            modifier = Modifier.fillMaxWidth().padding(bottom = 4.dp),
                        ) {
                            Row(
                                Modifier
                                    .fillMaxWidth()
                                    .heightIn(min = 48.dp)
                                    .modexGlassSheen(CircleShape, palette, strong = false)
                                    .padding(horizontal = 14.dp, vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                ChatGlyph(ChatIcon.Back, tr("Previous chat", "Chat trước đó"), color = palette.accent, glyphSize = 16.dp)
                                Text(
                                    tr("Previous: $prevTitle", "Quay lại: $prevTitle"),
                                    style = MaterialTheme.typography.labelMedium,
                                    color = palette.text,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f),
                                )
                            }
                        }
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
                visibleProjects
                    .forEach { project ->
                        val path = project.id
                        val ids = projects[path].orEmpty()
                        val expanded = path in expandedProjects || (hasActiveFilter && ids.isNotEmpty())
                        val projectBusy = project.id in actionProjects
                        val canProjectMenu = backendCapabilities.projectDeletion && canSwitch && !projectBusy
                        item(key = "folder:$path") {
                            val toggleLabel = if (expanded) {
                                tr("Collapse project ${project.name}", "Thu gọn dự án ${project.name}")
                            } else {
                                tr("Expand project ${project.name}", "Mở rộng dự án ${project.name}")
                            }
                            val toggleState = if (expanded) tr("expanded", "đang mở rộng") else tr("collapsed", "đang thu gọn")
                            val projectActionsLabel = tr("Actions for project ${project.name}", "Tác vụ cho dự án ${project.name}")
                            val projectBusyDesc = tr("Project action pending", "Đang xử lý tác vụ dự án")
                            var rowProjectMenu by remember(project.id) { mutableStateOf(false) }
                            var projectTouchOffset by remember(project.id) { mutableStateOf<Offset?>(null) }
                            val projectShape = RoundedCornerShape(12.dp)
                            val projectInteraction = remember(project.id) { MutableInteractionSource() }
                            val projectPressed by projectInteraction.collectModexPressedAsState()
                            val projectBaseColor = if (glassy) modexGlassSurfaceColor(cardBase, palette, strong = false) else palette.mantle
                            Box(Modifier.fillMaxWidth()) {
                                Surface(
                                    color = if (projectPressed) pressedContainerColor(projectBaseColor, palette) else projectBaseColor,
                                    shape = projectShape,
                                    border = if (glassy) modexGlassBorder(palette) else BorderStroke(0.5.dp, palette.hairline),
                                    modifier = Modifier.clip(projectShape),
                                ) {
                                    Row(
                                        Modifier.fillMaxWidth().heightIn(min = 48.dp)
                                            .modexGlassSheen(projectShape, palette, strong = false)
                                            .semantics {
                                                contentDescription = toggleLabel
                                                stateDescription = toggleState
                                            }
                                            .let { base ->
                                                if (canProjectMenu) {
                                                    base
                                                        .trackPopoverAnchor { projectTouchOffset = it }
                                                        .combinedClickable(
                                                            interactionSource = projectInteraction,
                                                            indication = null,
                                                            onClick = { onToggleProject(path) },
                                                            onLongClickLabel = projectActionsLabel,
                                                            onLongClick = {
                                                                haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                                                rowProjectMenu = true
                                                            },
                                                        )
                                                } else {
                                                    base.clickable(
                                                        interactionSource = projectInteraction,
                                                        indication = null,
                                                        onClick = { onToggleProject(path) },
                                                    )
                                                }
                                            }
                                            .padding(start = 12.dp, end = 6.dp, top = 6.dp, bottom = 6.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        ChatGlyph(ChatIcon.Folder, color = palette.accent)
                                        Column(Modifier.weight(1f).padding(start = 10.dp)) {
                                            Text(
                                                project.name.ifBlank { projectName(project.roots.firstOrNull().orEmpty()) },
                                                style = MaterialTheme.typography.bodyMedium,
                                                fontWeight = FontWeight.Medium,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                            if (project.roots.isNotEmpty()) {
                                                Text(
                                                    project.roots.joinToString(" · "),
                                                    style = MaterialTheme.typography.labelSmall,
                                                    color = palette.subtext,
                                                    maxLines = 1,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                            }
                                        }
                                        IconButton(
                                            onClick = { onNewChat(project.roots.firstOrNull().orEmpty(), project.id) },
                                            enabled = canSwitch && project.roots.isNotEmpty() && !projectBusy,
                                        ) { ChatGlyph(ChatIcon.New, tr("New chat in ${project.name}", "Cuộc trò chuyện mới trong ${project.name}"), color = palette.subtext) }
                                        if (projectBusy) {
                                            CircularProgressIndicator(
                                                Modifier.padding(end = 6.dp).size(14.dp).semantics { contentDescription = projectBusyDesc },
                                                strokeWidth = 2.dp,
                                                color = palette.accent,
                                            )
                                        } else {
                                            ChatGlyph(if (expanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight, color = palette.subtext)
                                        }
                                    }
                                }
                                ModexTouchAnchoredFloatingMenu(
                                    expanded = rowProjectMenu && canProjectMenu,
                                    onDismissRequest = { rowProjectMenu = false },
                                    touchOffset = projectTouchOffset,
                                ) {
                                    ModexPopoverActionRow(
                                        icon = ChatIcon.New,
                                        title = tr("New chat", "Cuộc trò chuyện mới"),
                                        enabled = canSwitch && project.roots.isNotEmpty() && !projectBusy,
                                        onClick = { rowProjectMenu = false; onNewChat(project.roots.firstOrNull().orEmpty(), project.id) },
                                    )
                                    ModexPopoverDivider()
                                    ModexPopoverActionRow(
                                        icon = ChatIcon.Delete,
                                        title = tr("Delete project", "Xóa dự án"),
                                        destructive = true,
                                        enabled = connected && !projectBusy,
                                        onClick = { rowProjectMenu = false; onDeleteProject(project) },
                                    )
                                }
                            }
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
                        val refreshBorder = if (glassy) modexGlassBorder(palette) else null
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
                                    .clip(CircleShape)
                                    .background(refreshFill, CircleShape)
                                    .modexGlassSheen(CircleShape, palette, strong = false)
                                    .then(if (refreshBorder != null) Modifier.border(refreshBorder, CircleShape) else Modifier),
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
            Surface(
                color = if (glassy) Color.Transparent else palette.base,
                contentColor = palette.text,
                tonalElevation = 0.dp,
                shadowElevation = 0.dp,
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .onSizeChanged { bottomDockHeightPx = it.height },
            ) {
                Column(
                    Modifier
                        .fillMaxWidth()
                        .let {
                            if (glassy) it.background(modexGlassEdgeBarBrush(palette, uiStyle, enhanced, fromTop = false))
                            else it
                        },
                ) {
                    if (glassy && enhanced) {
                        val centerAlpha = if (palette.isDark) 0.08f else 0.36f
                        Box(
                            Modifier
                                .fillMaxWidth()
                                .height(0.75.dp)
                                .background(
                                    Brush.horizontalGradient(
                                        0f to Color.Transparent,
                                        0.5f to Color.White.copy(alpha = centerAlpha),
                                        1f to Color.Transparent,
                                    ),
                                ),
                        )
                    } else {
                        HorizontalDivider(thickness = 0.5.dp, color = if (glassy) dockHairline else palette.hairline)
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
                                                .border(modexGlassBorder(palette), CircleShape)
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
                            val filterBorder = if (glassy) {
                                modexGlassBorder(palette, accent = if (filterActive) palette.accent.copy(alpha = 0.65f) else null)
                            } else {
                                BorderStroke(0.5.dp, if (filterActive) palette.accent else palette.hairline)
                            }
                            Box {
                                Row(
                                    Modifier
                                        .heightIn(min = 48.dp)
                                        .clip(CircleShape)
                                        .background(filterFill, CircleShape)
                                        .modexGlassSheen(CircleShape, palette, strong = false)
                                        .border(filterBorder, CircleShape)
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
                            val searchBorder = if (glassy) {
                                modexGlassBorder(palette, accent = if (searchOpen || search.isNotBlank()) palette.accent.copy(alpha = 0.65f) else null)
                            } else {
                                BorderStroke(0.5.dp, if (searchOpen || search.isNotBlank()) palette.accent else palette.hairline)
                            }
                            Row(
                                Modifier
                                    .weight(1f)
                                    .heightIn(min = 48.dp)
                                    .clip(CircleShape)
                                    .background(searchFill, CircleShape)
                                    .modexGlassSheen(CircleShape, palette, strong = false)
                                    .border(searchBorder, CircleShape)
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

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun FullSessionRow(
    id: String,
    title: String?,
    agentId: String,
    agentLabel: String,
    selected: Boolean,
    enabled: Boolean,
    running: Boolean,
    unread: Boolean = false,
    queuedCount: Int = 0,
    modifier: Modifier = Modifier,
    pinned: Boolean = false,
    onTogglePin: (() -> Unit)? = null,
    archived: Boolean = false,
    working: Boolean = false,
    canFork: Boolean = true,
    actionsEnabled: Boolean = true,
    renameEnabled: Boolean = false,
    onAction: (String, String) -> Unit = { _, _ -> },
    onClick: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val glassy = uiStyle == ModexUiStyle.GLASSY
    val rowShape = RoundedCornerShape(10.dp)
    var menu by remember(id, archived) { mutableStateOf(false) }
    var touchOffset by remember(id, archived) { mutableStateOf<Offset?>(null) }
    val haptic = LocalHapticFeedback.current
    val hasMenu = actionsEnabled || renameEnabled || (!archived && onTogglePin != null)
    val openActions: () -> Unit = { haptic.performHapticFeedback(HapticFeedbackType.LongPress); menu = true }
    val actionLabel = tr("Actions for ${title ?: id}", "Tác vụ cho ${title ?: id}")
    val rowInteraction = remember(id, archived) { MutableInteractionSource() }
    val rowPressed by rowInteraction.collectModexPressedAsState(enabled && !working)
    val interaction = if (!hasMenu) {
        Modifier.clickable(
            interactionSource = rowInteraction,
            indication = null,
            enabled = enabled && !working,
            onClick = onClick,
        )
    } else if (archived) {
        Modifier.pointerInput(enabled, working, id) {
            if (enabled && !working) detectTapGestures(onLongPress = { pos -> touchOffset = pos; openActions() })
        }
            .then(if (enabled && !working) Modifier.semantics { onLongClick(actionLabel) { touchOffset = null; openActions(); true } } else Modifier)
    } else Modifier
        .trackPopoverAnchor { touchOffset = it }
        .combinedClickable(
            interactionSource = rowInteraction,
            indication = null,
            enabled = enabled && !working,
            onClick = onClick,
            onLongClickLabel = actionLabel,
            onLongClick = openActions,
        )
    val baseFill = when {
        selected && glassy -> palette.accent.copy(alpha = if (palette.isDark) 0.16f else 0.12f)
        selected -> palette.surface
        glassy -> Color.Transparent
        else -> palette.base
    }
    val rowFill = when {
        !rowPressed -> baseFill
        baseFill == Color.Transparent -> if (palette.isDark) Color.White.copy(alpha = 0.08f) else Color.Black.copy(alpha = 0.06f)
        else -> pressedContainerColor(baseFill, palette)
    }
    val rowBorder = when {
        selected && glassy -> modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.58f))
        selected -> BorderStroke(1.dp, palette.accent.copy(alpha = 0.5f))
        else -> null
    }
    Box(modifier.fillMaxWidth()) {
        Surface(
            color = rowFill,
            contentColor = palette.text,
            shape = rowShape,
            border = rowBorder,
            modifier = Modifier.fillMaxWidth().clip(rowShape),
        ) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .heightIn(min = 50.dp)
                    .let { if (selected) it.modexGlassSheen(rowShape, palette, strong = false) else it }
                    .then(interaction)
                    .semantics(mergeDescendants = true) { this.selected = selected }
                    .padding(horizontal = 12.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Box(contentAlignment = Alignment.BottomEnd) {
                    AgentLogo(agentId, size = 20.dp)
                    if (running) {
                        Box(
                            Modifier.size(7.dp)
                                .clip(CircleShape)
                                .background(palette.accent),
                        )
                    }
                }
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(
                        title ?: tr("Untitled session · ${id.take(8)}", "Phiên chưa đặt tên · ${id.take(8)}"),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        style = MaterialTheme.typography.bodyMedium,
                        fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                    )
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(5.dp),
                    ) {
                        if (pinned && !archived) {
                            ChatGlyph(
                                ChatIcon.Pin,
                                tr("Pinned", "Đã ghim"),
                                color = palette.accent,
                                glyphSize = 12.dp,
                            )
                        }
                        Text(
                            agentLabel,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            style = MaterialTheme.typography.labelSmall,
                            color = if (selected) palette.accent else palette.subtext,
                            modifier = Modifier.weight(1f, fill = false),
                        )
                        if (queuedCount > 0) {
                            val queuedLabel = tr("Queued · $queuedCount", "Hàng đợi · $queuedCount")
                            val queuedShape = CircleShape
                            Row(
                                modifier = Modifier
                                    .clip(queuedShape)
                                    .background(
                                        modexGlassInnerControlColor(
                                            palette.accent.copy(alpha = if (palette.isDark) 0.16f else 0.12f),
                                            palette,
                                            accent = palette.accent,
                                        ),
                                        queuedShape,
                                    )
                                    .modexGlassSheen(queuedShape, palette, strong = false)
                                    .border(modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.45f)), queuedShape)
                                    .padding(horizontal = 6.dp, vertical = 1.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(3.dp),
                            ) {
                                ChatGlyph(ChatIcon.Queue, color = palette.accent, glyphSize = 11.dp)
                                Text(
                                    queuedLabel,
                                    maxLines = 1,
                                    softWrap = false,
                                    style = MaterialTheme.typography.labelSmall,
                                    color = palette.text,
                                )
                            }
                        }
                    }
                }
                Box(
                    modifier = Modifier.size(20.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    if (running || working) {
                        val rowProgressDesc = if (working) tr("Session action pending", "Đang xử lý tác vụ phiên") else tr("Session running", "Phiên đang chạy")
                        CircularProgressIndicator(
                            Modifier.size(14.dp).semantics { contentDescription = rowProgressDesc },
                            strokeWidth = 2.dp,
                            color = palette.accent,
                        )
                    } else if (unread) {
                        val unreadDesc = tr("Unread", "Chưa đọc")
                        Box(
                            Modifier.size(8.dp)
                                .clip(CircleShape)
                                .background(palette.accent)
                                .semantics { contentDescription = unreadDesc },
                        )
                    }
                }
            }
        }
        ModexTouchAnchoredFloatingMenu(
            expanded = menu && hasMenu,
            onDismissRequest = { menu = false; touchOffset = null },
            touchOffset = touchOffset,
        ) {
            if (!archived && onTogglePin != null) {
                ModexPopoverActionRow(
                    icon = ChatIcon.Pin,
                    title = if (pinned) tr("Unpin", "Bỏ ghim") else tr("Pin to top", "Ghim lên đầu"),
                    enabled = !working,
                    onClick = { menu = false; touchOffset = null; onTogglePin() },
                )
            }
            if (renameEnabled) {
                ModexPopoverActionRow(
                    icon = ChatIcon.Edit,
                    title = tr("Rename", "Đổi tên"),
                    enabled = enabled && !working,
                    onClick = { menu = false; touchOffset = null; onAction("rename", id) },
                )
            }
            if (actionsEnabled) {
                ModexPopoverActionRow(
                    icon = if (archived) ChatIcon.Restore else ChatIcon.Archive,
                    title = if (archived) tr("Restore", "Khôi phục") else tr("Archive", "Lưu trữ"),
                    enabled = enabled && !working,
                    onClick = { menu = false; touchOffset = null; onAction(if (archived) "unarchive" else "archive", id) },
                )
                if (!archived) {
                    ModexPopoverActionRow(
                        icon = ChatIcon.Fork,
                        title = tr("Fork", "Tạo nhánh"),
                        enabled = enabled && !working && !running && canFork,
                        onClick = { menu = false; touchOffset = null; onAction("fork", id) },
                    )
                }
                ModexPopoverDivider()
                ModexPopoverActionRow(
                    icon = ChatIcon.Delete,
                    title = tr("Delete", "Xóa"),
                    destructive = true,
                    enabled = enabled && !working,
                    onClick = { menu = false; touchOffset = null; onAction("delete", id) },
                )
            }
        }
    }
}
