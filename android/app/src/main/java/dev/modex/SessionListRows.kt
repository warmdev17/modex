package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onLongClick
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun OrchestratorRunRow(
    run: OrchestratorRun,
    isCurrent: Boolean,
    connected: Boolean,
    cardBase: Color,
    glassy: Boolean,
    onOpen: () -> Unit,
    onDeleteRequest: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val haptic = LocalHapticFeedbackCompat()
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
    val runActionsLabel = tr(
        "Actions for run ${run.title.ifBlank { run.goal }.ifBlank { run.id }}",
        "Tác vụ cho phiên ${run.title.ifBlank { run.goal }.ifBlank { run.id }}",
    )
    Box(Modifier.fillMaxWidth().padding(bottom = 2.dp)) {
        Surface(
            color = if (runPressed) pressedContainerColor(baseColor, palette) else baseColor,
            contentColor = palette.text,
            shape = runShape,
            border = runBorder,
            modifier = Modifier
                .fillMaxWidth()
                .clip(runShape)
                .trackPopoverAnchor { runTouchOffset = it }
                .combinedClickable(
                    interactionSource = runInteraction,
                    indication = null,
                    onClick = onOpen,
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
                        onClick = onDeleteRequest,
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
                onClick = { runMenu = false; onOpen() },
            )
            if (run.isTerminal) {
                ModexPopoverDivider()
                ModexPopoverActionRow(
                    icon = ChatIcon.Delete,
                    title = tr("Delete run", "Xóa phiên"),
                    destructive = true,
                    enabled = connected,
                    onClick = { runMenu = false; onDeleteRequest() },
                )
            }
        }
    }
}

@Composable
internal fun EmptyProjectsCard(
    createEnabled: Boolean,
    cardBase: Color,
    glassy: Boolean,
    onCreate: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val emptyCardShape = RoundedCornerShape(12.dp)
    Surface(
        onClick = onCreate,
        enabled = createEnabled,
        color = if (glassy) modexGlassSurfaceColor(cardBase, palette, strong = false) else palette.mantle,
        contentColor = palette.text,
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

@Composable
internal fun PreviousChatQuickRow(
    prevTitle: String,
    cardBase: Color,
    glassy: Boolean,
    onClick: () -> Unit,
) {
    val palette = LocalModexPalette.current
    Surface(
        onClick = onClick,
        color = if (glassy) modexGlassSurfaceColor(cardBase, palette, strong = false) else palette.mantle,
        contentColor = palette.text,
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

@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun ProjectFolderRow(
    project: RemoteProject,
    expanded: Boolean,
    connected: Boolean,
    canSwitch: Boolean,
    projectBusy: Boolean,
    canProjectMenu: Boolean,
    cardBase: Color,
    glassy: Boolean,
    onToggle: () -> Unit,
    onNewChat: () -> Unit,
    onDeleteProject: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val haptic = LocalHapticFeedbackCompat()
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
            contentColor = palette.text,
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
                                    onClick = onToggle,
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
                                onClick = onToggle,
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
                    onClick = onNewChat,
                    enabled = canSwitch && project.roots.isNotEmpty() && !projectBusy,
                ) {
                    ChatGlyph(
                        ChatIcon.New,
                        tr("New chat in ${project.name}", "Cuộc trò chuyện mới trong ${project.name}"),
                        color = palette.subtext,
                    )
                }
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
                onClick = { rowProjectMenu = false; onNewChat() },
            )
            ModexPopoverDivider()
            ModexPopoverActionRow(
                icon = ChatIcon.Delete,
                title = tr("Delete project", "Xóa dự án"),
                destructive = true,
                enabled = connected && !projectBusy,
                onClick = { rowProjectMenu = false; onDeleteProject() },
            )
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun FullSessionRow(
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
    val haptic = LocalHapticFeedbackCompat()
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

@Composable
private fun LocalHapticFeedbackCompat() = androidx.compose.ui.platform.LocalHapticFeedback.current
