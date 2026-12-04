package dev.modex

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.LocalIndication
import androidx.compose.foundation.background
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
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onLongClick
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
    collapsedProjects: List<String>,
    onToggleProject: (String) -> Unit,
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
    onClose: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val haptic = LocalHapticFeedback.current
    var searchOpen by rememberSaveable { mutableStateOf(search.isNotBlank()) }
    var filterOpen by rememberSaveable { mutableStateOf(false) }
    val canCreateProject = backendCapabilities.projects && backendCapabilities.projectCreation
    var createMenuOpen by remember(host, archived, canSwitch, canCreateProject) { mutableStateOf(false) }
    var projectMenu by remember(host, archived) { mutableStateOf<RemoteProject?>(null) }
    val searchFocus = remember { FocusRequester() }
    BackHandler {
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
    val visible = visibleThreads(
        threads,
        if (backendCapabilities.runtimeRouting) agentFilter else ALL_AGENTS,
        search,
        threadAgents,
        titles,
        threadWorkspaces,
    )
    val projects = if (!backendCapabilities.projects || archived) emptyMap()
        else projectSessions(registeredProjects, visible, projectMembership, threadWorkspaces)
    val projectThreads = projects.values.flatten().toSet()

    Surface(
        color = palette.base,
        modifier = Modifier.fillMaxSize().semantics { contentDescription = "Sessions screen" },
    ) {
        Column(Modifier.fillMaxSize().safeDrawingPadding().imePadding()) {
            // Compact 52dp top app bar (AGENTS.md compliant — no oversized hero title).
            Row(
                Modifier.fillMaxWidth().height(52.dp).padding(horizontal = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                IconButton(onClick = onClose) { ChatGlyph(ChatIcon.Close, "Close sessions") }
                Column(Modifier.weight(1f).padding(horizontal = 4.dp)) {
                    Text(
                        if (archived) "Archived" else "Sessions",
                        style = MaterialTheme.typography.titleMedium,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        listOf(host.ifBlank { "Host" }, status).joinToString(" · "),
                        style = MaterialTheme.typography.labelSmall,
                        color = if (connected) palette.accent else palette.subtext,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                IconButton(onClick = onRefresh, enabled = connected && !threadListLoading) {
                    if (threadListLoading) CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.accent)
                    else ChatGlyph(ChatIcon.Refresh, "Refresh", color = palette.subtext)
                }
            }
            HorizontalDivider(color = palette.hairline)

            if (error.isNotBlank()) {
                Text(error, Modifier.padding(horizontal = 16.dp, vertical = 8.dp), color = palette.danger, style = MaterialTheme.typography.bodySmall)
            }
            if (threadListStatus.isNotBlank()) {
                Text(threadListStatus, Modifier.padding(horizontal = 16.dp, vertical = 6.dp), color = palette.subtext, style = MaterialTheme.typography.bodySmall)
            }

            LazyColumn(
                Modifier.weight(1f).fillMaxWidth(),
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                if (backendCapabilities.projects && !archived && (registeredProjects.isNotEmpty() || backendCapabilities.projectCreation)) {
                    item(key = "projects-header") {
                        Row(
                            Modifier.fillMaxWidth().padding(start = 10.dp, end = 2.dp, top = 2.dp, bottom = 2.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                "PROJECTS",
                                Modifier.weight(1f),
                                color = palette.subtext,
                                style = MaterialTheme.typography.labelSmall,
                                fontWeight = FontWeight.SemiBold,
                            )
                            if (backendCapabilities.projectCreation) {
                                val createEnabled = canSwitch && !attachmentWorking
                                TextButton(
                                    onClick = { onClose(); onNewProject() },
                                    enabled = createEnabled,
                                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                ) {
                                    ChatGlyph(
                                        ChatIcon.FolderPlus,
                                        color = if (createEnabled) palette.accent else palette.subtext.copy(alpha = 0.5f),
                                        glyphSize = 16.dp,
                                    )
                                    Spacer(Modifier.width(6.dp))
                                    Text(
                                        "New project",
                                        style = MaterialTheme.typography.labelLarge,
                                        fontWeight = FontWeight.SemiBold,
                                        color = if (createEnabled) palette.accent else palette.subtext.copy(alpha = 0.5f),
                                    )
                                }
                            }
                        }
                    }
                }
                if (backendCapabilities.projects && !archived && projectStatus.isNotEmpty()) {
                    item { Text(projectStatus, Modifier.padding(12.dp), color = palette.subtext, style = MaterialTheme.typography.bodySmall) }
                }
                if (backendCapabilities.projects && !archived && backendCapabilities.projectCreation && registeredProjects.isEmpty() && search.isBlank()) {
                    item(key = "projects-empty") {
                        val createEnabled = canSwitch && !attachmentWorking
                        Surface(
                            onClick = { onClose(); onNewProject() },
                            enabled = createEnabled,
                            color = palette.mantle,
                            shape = RoundedCornerShape(12.dp),
                            border = BorderStroke(0.5.dp, palette.hairline),
                            modifier = Modifier.fillMaxWidth().padding(bottom = 6.dp),
                        ) {
                            Row(
                                Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                ChatGlyph(
                                    ChatIcon.FolderPlus,
                                    color = if (createEnabled) palette.accent else palette.subtext.copy(alpha = 0.5f),
                                )
                                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    Text(
                                        "Create a project",
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontWeight = FontWeight.Medium,
                                        color = palette.text,
                                    )
                                    Text(
                                        "Organize chats and checkpoints by host folder",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = palette.subtext,
                                    )
                                }
                                ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext)
                            }
                        }
                    }
                }
                (if (!backendCapabilities.projects || archived) emptyList() else registeredProjects)
                    .filter { search.isBlank() || projects[it.id].orEmpty().isNotEmpty() || it.name.contains(search, true) || it.roots.any { root -> root.contains(search, true) } }
                    .forEach { project ->
                        val path = project.id
                        val ids = projects[path].orEmpty()
                        val expanded = path !in collapsedProjects || search.isNotEmpty()
                        val projectBusy = project.id in actionProjects
                        val canProjectMenu = backendCapabilities.projectDeletion && canSwitch && !projectBusy
                        item(key = "folder:$path") {
                            val toggleLabel = "${if (expanded) "Collapse" else "Expand"} project ${project.name}"
                            val toggleState = if (expanded) "expanded" else "collapsed"
                            Surface(
                                color = palette.mantle,
                                shape = RoundedCornerShape(12.dp),
                                border = BorderStroke(0.5.dp, palette.hairline),
                                modifier = Modifier.clip(RoundedCornerShape(12.dp)),
                            ) {
                                Row(
                                    Modifier.fillMaxWidth().heightIn(min = 48.dp)
                                        .semantics {
                                            contentDescription = toggleLabel
                                            stateDescription = toggleState
                                        }
                                        .let { base ->
                                            if (canProjectMenu) {
                                                base.combinedClickable(
                                                    interactionSource = remember { MutableInteractionSource() },
                                                    indication = LocalIndication.current,
                                                    onClick = { onToggleProject(path) },
                                                    onLongClickLabel = "Actions for project ${project.name}",
                                                    onLongClick = {
                                                        haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                                        projectMenu = project
                                                    },
                                                )
                                            } else {
                                                base.clickable { onToggleProject(path) }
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
                                    ) { ChatGlyph(ChatIcon.New, "New chat in ${project.name}", color = palette.subtext) }
                                    if (projectBusy) {
                                        CircularProgressIndicator(
                                            Modifier.padding(end = 6.dp).size(14.dp).semantics { contentDescription = "Project action pending" },
                                            strokeWidth = 2.dp,
                                            color = palette.accent,
                                        )
                                    } else {
                                        ChatGlyph(if (expanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight, color = palette.subtext)
                                    }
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
                                    selected = id == selected,
                                    enabled = canSwitch,
                                    running = id in runningThreads,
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

                val recents = visible.filterNot(projectThreads::contains)
                if (visible.isEmpty()) {
                    item(key = "sessions-empty") {
                        Text(
                            if (threadListLoading) "Loading sessions…" else if (search.isBlank()) "No conversations yet" else "No matching conversations",
                            Modifier.padding(horizontal = 10.dp, vertical = 12.dp),
                            color = palette.subtext,
                            style = MaterialTheme.typography.bodyMedium,
                        )
                    }
                }
                if (recents.isNotEmpty()) {
                    item {
                        Text(
                            if (archived) "ARCHIVED" else "RECENTS",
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
                            selected = id == selected,
                            enabled = canSwitch,
                            running = id in runningThreads,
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
                    item { TextButton(onClick = onMore, enabled = connected) { Text("Load more") } }
                }
                if (backendCapabilities.sessionLifecycle) {
                    item {
                        TextButton(
                            onClick = { onSearch(""); onArchived(!archived) },
                            enabled = connected,
                            modifier = Modifier.padding(top = 4.dp),
                        ) { Text(if (archived) "Back to sessions" else "Archived conversations", color = palette.subtext) }
                    }
                }
            }

            // Collapsible filter drawer right above bottom thumb bar
            if (filterOpen) {
                Surface(color = palette.mantle, tonalElevation = 0.dp) {
                    Column(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        if (backendCapabilities.runtimeRouting) {
                            val filterAgents = buildList {
                                add(ALL_AGENTS to "All")
                                val known = chatAgents.map { it.id to it.label }.ifEmpty {
                                    backendCapabilities.runtimes.map { it to formatRuntimeLabel(it) }
                                }
                                addAll(known)
                            }.distinctBy { it.first }
                            Row(
                                Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                filterAgents.forEach { (id, label) ->
                                    FilterChip(
                                        selected = agentFilter == id,
                                        onClick = { onAgentFilter(id) },
                                        leadingIcon = if (id != ALL_AGENTS) ({ AgentLogo(id, size = 14.dp) }) else null,
                                        label = { Text(label) },
                                    )
                                }
                            }
                        }
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                            if (backendCapabilities.sessionLifecycle) {
                                FilterChip(
                                    selected = archived,
                                    onClick = { onSearch(""); onArchived(!archived) },
                                    enabled = connected,
                                    label = { Text(if (archived) "Archived conversations" else "Show archived") },
                                )
                            }
                            Spacer(Modifier.weight(1f))
                            if (onHome != null) {
                                TextButton(onClick = { onClose(); onHome() }) { Text("All hosts") }
                            }
                            TextButton(onClick = { onClose(); onConnection() }) { Text("Host settings") }
                        }
                    }
                }
            }

            // Bottom-pinned search input when toggled open
            if (searchOpen) {
                Surface(color = palette.mantle) {
                    OutlinedTextField(
                        value = search,
                        onValueChange = onSearch,
                        placeholder = { Text(if (backendCapabilities.projects) "Search sessions or projects" else "Search sessions") },
                        singleLine = true,
                        leadingIcon = { ChatGlyph(ChatIcon.Search, color = palette.subtext) },
                        trailingIcon = {
                            IconButton(onClick = { if (search.isNotEmpty()) onSearch("") else searchOpen = false }) {
                                ChatGlyph(ChatIcon.Close, "Clear search", color = palette.subtext)
                            }
                        },
                        shape = RoundedCornerShape(10.dp),
                        colors = modexOutlinedTextFieldColors(),
                        modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 6.dp).focusRequester(searchFocus),
                    )
                }
            }

            // Bottom-pinned 1-hand toolbar: [Filter] | [Q Search] | [+]
            HorizontalDivider(color = palette.hairline)
            Surface(color = palette.mantle) {
                Row(
                    Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    val filterActive = filterOpen || agentFilter != ALL_AGENTS || archived
                    Surface(
                        onClick = { filterOpen = !filterOpen },
                        color = if (filterActive) palette.accent.copy(alpha = 0.16f) else palette.surface,
                        shape = RoundedCornerShape(20.dp),
                        border = BorderStroke(0.5.dp, if (filterActive) palette.accent else palette.hairline),
                    ) {
                        Row(
                            Modifier.heightIn(min = 48.dp).padding(horizontal = 14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            ChatGlyph(ChatIcon.Filter, "Filter sessions", color = if (filterActive) palette.accent else palette.text)
                            Text(
                                if (archived) "Archived" else if (agentFilter != ALL_AGENTS) {
                                    chatAgents.firstOrNull { it.id == agentFilter }?.label ?: formatRuntimeLabel(agentFilter)
                                } else "Filter",
                                style = MaterialTheme.typography.labelMedium,
                                color = if (filterActive) palette.accent else palette.text,
                            )
                        }
                    }

                    Surface(
                        onClick = { searchOpen = !searchOpen },
                        color = palette.surface,
                        shape = RoundedCornerShape(20.dp),
                        border = BorderStroke(0.5.dp, if (searchOpen || search.isNotBlank()) palette.accent else palette.hairline),
                        modifier = Modifier.weight(1f),
                    ) {
                        Row(
                            Modifier.heightIn(min = 48.dp).padding(horizontal = 14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            ChatGlyph(ChatIcon.Search, "Search sessions", color = palette.subtext)
                            Text(
                                search.ifBlank { "Search" },
                                style = MaterialTheme.typography.bodyMedium,
                                color = if (search.isBlank()) palette.subtext else palette.text,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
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
                                contentColor = palette.base,
                                disabledContainerColor = palette.surface,
                                disabledContentColor = palette.subtext,
                            ),
                            modifier = Modifier.size(48.dp),
                        ) {
                            ChatGlyph(ChatIcon.Attach, if (canCreateProject) "Create" else "New chat")
                        }
                        if (canCreateProject) {
                            ModexDropdownMenu(
                                expanded = createMenuOpen && canSwitch,
                                onDismissRequest = { createMenuOpen = false },
                                offset = DpOffset(0.dp, (-8).dp),
                            ) {
                                DropdownMenuItem(
                                    text = { Text("New chat") },
                                    leadingIcon = { ChatGlyph(ChatIcon.New, color = palette.accent) },
                                    enabled = canSwitch,
                                    onClick = {
                                        createMenuOpen = false
                                        onNewChat("", "")
                                    },
                                )
                                val projectEnabled = canSwitch && !attachmentWorking
                                DropdownMenuItem(
                                    text = { Text("New project") },
                                    leadingIcon = {
                                        ChatGlyph(
                                            ChatIcon.FolderPlus,
                                            color = if (projectEnabled) palette.accent else palette.subtext.copy(alpha = 0.5f),
                                        )
                                    },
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
    projectMenu?.let { target ->
        val label = target.name.ifBlank { projectName(target.roots.firstOrNull().orEmpty()) }
        ModexBottomSheet(title = label, onDismiss = { projectMenu = null }) {
            SheetGroupCard {
                SheetActionRow(
                    icon = ChatIcon.New,
                    title = "New chat",
                    enabled = canSwitch && target.roots.isNotEmpty() && target.id !in actionProjects,
                    onClick = { projectMenu = null; onNewChat(target.roots.firstOrNull().orEmpty(), target.id) },
                )
                HorizontalDivider(color = palette.hairline)
                SheetActionRow(
                    icon = ChatIcon.Delete,
                    title = "Delete project",
                    destructive = true,
                    enabled = connected && target.id !in actionProjects,
                    onClick = { projectMenu = null; onDeleteProject(target) },
                )
            }
        }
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
    modifier: Modifier = Modifier,
    archived: Boolean = false,
    working: Boolean = false,
    canFork: Boolean = true,
    actionsEnabled: Boolean = true,
    renameEnabled: Boolean = false,
    onAction: (String, String) -> Unit = { _, _ -> },
    onClick: () -> Unit,
) {
    val palette = LocalModexPalette.current
    var menu by remember(id, archived) { mutableStateOf(false) }
    val haptic = LocalHapticFeedback.current
    val hasMenu = actionsEnabled || renameEnabled
    val openActions = { haptic.performHapticFeedback(HapticFeedbackType.LongPress); menu = true }
    val actionLabel = "Actions for ${title ?: id}"
    val interaction = if (!hasMenu) Modifier.clickable(enabled = enabled && !working, onClick = onClick) else if (archived) {
        Modifier.pointerInput(enabled, working, id) { if (enabled && !working) detectTapGestures(onLongPress = { openActions() }) }
            .then(if (enabled && !working) Modifier.semantics { onLongClick(actionLabel) { openActions(); true } } else Modifier)
    } else Modifier.combinedClickable(
        interactionSource = remember { MutableInteractionSource() },
        indication = LocalIndication.current,
        enabled = enabled && !working,
        onClick = onClick,
        onLongClickLabel = actionLabel,
        onLongClick = openActions,
    )
    Surface(
        color = if (selected) palette.surface else palette.base,
        contentColor = palette.text,
        shape = RoundedCornerShape(10.dp),
        border = if (selected) BorderStroke(1.dp, palette.accent.copy(alpha = 0.5f)) else null,
        modifier = modifier.fillMaxWidth(),
    ) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 50.dp).then(interaction)
                .semantics(mergeDescendants = true) { this.selected = selected }
                .padding(horizontal = 12.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Box(contentAlignment = Alignment.BottomEnd) {
                AgentLogo(agentId, size = 20.dp, tint = if (selected) palette.accent else palette.text)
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
                    title ?: "Untitled session · ${id.take(8)}",
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    style = MaterialTheme.typography.bodyMedium,
                    fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                )
                Text(
                    agentLabel,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    style = MaterialTheme.typography.labelSmall,
                    color = if (selected) palette.accent else palette.subtext,
                )
            }
            if (running || working) {
                CircularProgressIndicator(
                    Modifier.size(14.dp).semantics { contentDescription = if (working) "Session action pending" else "Session running" },
                    strokeWidth = 2.dp,
                    color = palette.accent,
                )
            }
        }
    }
    if (menu) {
        ModexBottomSheet(title = title ?: "Session", onDismiss = { menu = false }) {
            SheetGroupCard {
                var needsDivider = false
                if (renameEnabled) {
                    SheetActionRow(
                        icon = ChatIcon.Edit,
                        title = "Rename",
                        enabled = enabled && !working,
                        onClick = { menu = false; onAction("rename", id) },
                    )
                    needsDivider = true
                }
                if (actionsEnabled) {
                    if (needsDivider) HorizontalDivider(color = palette.hairline)
                    SheetActionRow(
                        icon = if (archived) ChatIcon.Restore else ChatIcon.Archive,
                        title = if (archived) "Restore" else "Archive",
                        enabled = enabled && !working,
                        onClick = { menu = false; onAction(if (archived) "unarchive" else "archive", id) },
                    )
                    if (!archived) {
                        HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            icon = ChatIcon.Fork,
                            title = "Fork",
                            enabled = enabled && !working && !running && canFork,
                            onClick = { menu = false; onAction("fork", id) },
                        )
                    }
                    HorizontalDivider(color = palette.hairline)
                    SheetActionRow(
                        icon = ChatIcon.Delete,
                        title = "Delete",
                        destructive = true,
                        enabled = enabled && !working,
                        onClick = { menu = false; onAction("delete", id) },
                    )
                }
            }
        }
    }
}
