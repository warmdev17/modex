package dev.modex

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.ContentTransform
import androidx.compose.animation.EnterTransition
import androidx.compose.animation.ExitTransition
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

@Composable
internal fun TopBarAgentActivityPill(
    running: Int,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    pillHeight: Dp = 36.dp,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState()
    val clickLabel = tr("Show agent activity", "Xem hoạt động agent")
    val runningState = tr("$running running", "$running đang chạy")
    val baseFill = if (uiStyle == ModexUiStyle.GLASSY) {
        lerp(palette.mantle, palette.accent, if (palette.isDark) 0.16f else 0.10f)
    } else {
        palette.accent.copy(alpha = if (palette.isDark) 0.16f else 0.10f)
    }
    val restBg = modexGlassInnerControlColor(baseFill, palette, accent = palette.accent)
    val containerColor = if (pressed) pressedContainerColor(restBg, palette) else restBg
    val borderStroke = if (uiStyle == ModexUiStyle.GLASSY) {
        modexGlassBorder(palette, accent = palette.accent)
    } else {
        BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.45f))
    }
    Box(
        modifier
            .sizeIn(minWidth = 48.dp, minHeight = 48.dp)
            .clickable(
                interactionSource = interaction,
                indication = null,
                role = Role.Button,
                onClickLabel = clickLabel,
                onClick = onClick,
            )
            .semantics {
                contentDescription = clickLabel
                stateDescription = runningState
            },
        contentAlignment = Alignment.Center,
    ) {
        Row(
            Modifier
                .height(pillHeight)
                .clip(CircleShape)
                .background(containerColor, CircleShape)
                .modexGlassSheen(CircleShape, palette, strong = false)
                .border(borderStroke, CircleShape)
                .padding(horizontal = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            ChatGlyph(ChatIcon.Activity, color = palette.accent, glyphSize = 14.dp)
            Text(
                running.toString(),
                color = palette.accent,
                style = MaterialTheme.typography.labelSmall,
                fontWeight = FontWeight.SemiBold,
                maxLines = 1,
                softWrap = false,
            )
        }
    }
}

@Composable
internal fun AgentActivityButton(
    running: Int,
    onClick: () -> Unit,
    floating: Boolean = false,
    compactTopBar: Boolean = false,
) {
    if (compactTopBar) {
        TopBarAgentActivityPill(running = running, onClick = onClick)
        return
    }
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val color = if (running > 0) palette.accent else palette.subtext
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState()
    val clickLabel = tr("Show agent activity", "Xem hoạt động agent")
    val runningState = tr("$running running", "$running đang chạy")
    val baseFill = if (running > 0) {
        if (uiStyle == ModexUiStyle.GLASSY) {
            lerp(palette.mantle, palette.accent, if (palette.isDark) 0.16f else 0.10f)
        } else {
            palette.accent.copy(alpha = if (palette.isDark) 0.16f else 0.10f)
        }
    } else {
        palette.mantle
    }
    val restBg = if (uiStyle == ModexUiStyle.GLASSY) {
        if (floating) {
            modexFloatingGlassOverlayColor(baseFill, palette)
        } else {
            modexGlassSurfaceColor(baseFill, palette, strong = false)
        }
    } else {
        baseFill
    }
    val containerColor = if (pressed) pressedContainerColor(restBg, palette) else restBg
    val borderStroke = modexGlassBorder(
        palette,
        accent = if (running > 0) palette.accent.copy(alpha = if (floating) 0.48f else 0.45f) else null,
    )
    val innerPadding = if (floating) {
        Modifier.padding(horizontal = 10.dp, vertical = 5.dp)
    } else {
        Modifier.padding(horizontal = 8.dp, vertical = 3.dp)
    }
    Box(
        Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp)
            .clickable(interactionSource = interaction, indication = null, role = Role.Button,
                onClickLabel = clickLabel, onClick = onClick)
            .semantics { if (running > 0) stateDescription = runningState },
        contentAlignment = Alignment.Center,
    ) {
        Surface(
            shape = CircleShape,
            color = containerColor,
            border = borderStroke,
        ) {
            Row(
                Modifier
                    .modexGlassSheen(CircleShape, palette, strong = floating)
                    .then(innerPadding),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                ChatGlyph(ChatIcon.Activity, color = color)
                Text(if (running > 0) tr("Agents $running", "Agent $running") else tr("Agents", "Agent"), color = color, style = MaterialTheme.typography.labelSmall)
            }
        }
    }
}

@Composable
internal fun AgentActivitySheet(
    agents: List<AgentTimeline>, hasOlder: Boolean, loading: Boolean,
    onLoadOlder: () -> Unit, onOpenAgent: ((AgentTimeline) -> Unit)? = null,
    canOpenAgent: (AgentTimeline) -> Boolean = { true },
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val enhanced = LocalModexEnhancedEffects.current
    var filter by remember { mutableStateOf(AgentActivityFilter.ALL) }
    var showAllFinished by remember { mutableStateOf(false) }
    val partition = remember(agents, filter, showAllFinished) {
        partitionAgentActivity(agents, filter, showAllFinished)
    }
    ModexBottomSheet(
        title = tr("Agent activity", "Hoạt động agent"),
        leading = { ChatGlyph(ChatIcon.Activity, color = palette.accent) },
        trailing = {
            IconButton(onClick = onDismiss) {
                ChatGlyph(ChatIcon.Close, tr("Close agent activity", "Đóng hoạt động agent"), color = palette.subtext)
            }
        },
        onDismiss = onDismiss,
    ) {
        ModexSegmentedControl(
            options = listOf(
                AgentActivityFilter.ALL to tr("All (${partition.totalCount})", "Tất cả (${partition.totalCount})"),
                AgentActivityFilter.RUNNING to tr("Running (${partition.runningCount})", "Chạy (${partition.runningCount})"),
                AgentActivityFilter.DONE to tr("Done (${partition.doneCount})", "Đã xong (${partition.doneCount})"),
            ),
            selected = filter,
            onSelect = { next ->
                filter = next
                showAllFinished = false
            },
            compact = true,
            selectedAccent = { if (it == AgentActivityFilter.RUNNING && partition.runningCount > 0) palette.accent else null },
        )
        Spacer(Modifier.height(10.dp))
        BoxWithConstraints(Modifier.fillMaxWidth()) {
            val listHeight = maxHeight * 0.68f
            val minPaneHeight = if (agents.isNotEmpty()) minOf(220.dp, listHeight) else 0.dp
            Box(
                Modifier
                    .fillMaxWidth()
                    .then(
                        if (enhanced) {
                            Modifier.animateContentSize(
                                animationSpec = spring(
                                    dampingRatio = Spring.DampingRatioNoBouncy,
                                    stiffness = Spring.StiffnessMediumLow,
                                ),
                            )
                        } else {
                            Modifier
                        },
                    )
                    .heightIn(min = minPaneHeight),
            ) {
                AnimatedContent(
                    targetState = filter,
                    transitionSpec = {
                        if (!enhanced) {
                            ContentTransform(
                                targetContentEnter = EnterTransition.None,
                                initialContentExit = ExitTransition.None,
                                sizeTransform = null,
                            )
                        } else {
                            val forward = targetState.ordinal >= initialState.ordinal
                            val enterOffset = { fullWidth: Int -> if (forward) fullWidth / 12 else -fullWidth / 12 }
                            val exitOffset = { fullWidth: Int -> if (forward) -fullWidth / 12 else fullWidth / 12 }
                            ContentTransform(
                                targetContentEnter = fadeIn(tween(180)) + slideInHorizontally(tween(180), initialOffsetX = enterOffset),
                                initialContentExit = fadeOut(tween(120)) + slideOutHorizontally(tween(120), targetOffsetX = exitOffset),
                                sizeTransform = null,
                            )
                        }
                    },
                    label = "agentActivityFilter",
                ) { activeFilter ->
                    val activePartition = remember(agents, activeFilter, showAllFinished) {
                        partitionAgentActivity(agents, activeFilter, showAllFinished)
                    }
                    if (activePartition.visibleAgents.isEmpty()) {
                        Column(
                            Modifier.fillMaxWidth().padding(vertical = 24.dp, horizontal = 12.dp),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            if (activeFilter == AgentActivityFilter.RUNNING) {
                                Text(
                                    tr("No subagents running right now", "Không có agent nào đang chạy"),
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = palette.subtext,
                                )
                                if (activePartition.doneCount > 0) {
                                    OutlinedButton(onClick = {
                                        filter = AgentActivityFilter.DONE
                                        showAllFinished = false
                                    }) {
                                        Text(tr("Show done (${activePartition.doneCount})", "Xem đã xong (${activePartition.doneCount})"))
                                    }
                                }
                            } else if (activeFilter == AgentActivityFilter.DONE) {
                                Text(
                                    tr("No finished subagents yet", "Chưa có agent nào đã xong"),
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = palette.subtext,
                                )
                            } else {
                                Text(
                                    tr("No subagent activity yet", "Chưa có hoạt động agent nào"),
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = palette.subtext,
                                )
                            }
                        }
                    } else {
                        LazyColumn(Modifier.fillMaxWidth().heightIn(max = listHeight), contentPadding = PaddingValues(bottom = 8.dp)) {
                            items(activePartition.visibleAgents, key = { it.id }) { agent ->
                                HorizontalDivider(color = softHairline(palette))
                                AgentActivityRow(agent, onOpenAgent?.takeIf { canOpenAgent(agent) }?.let { open -> { open(agent) } })
                            }
                            if (activePartition.hiddenCount > 0 || activePartition.canCollapse) {
                                item(key = "__subagent_fold_toggle__") {
                                    HorizontalDivider(color = softHairline(palette))
                                    OutlinedButton(
                                        onClick = { showAllFinished = !showAllFinished },
                                        modifier = Modifier.fillMaxWidth().padding(top = 12.dp, bottom = 4.dp),
                                    ) {
                                        Text(
                                            if (activePartition.hiddenCount > 0) {
                                                tr(
                                                    "Show ${activePartition.hiddenCount} more done",
                                                    "Hiện thêm ${activePartition.hiddenCount} đã xong",
                                                )
                                            } else {
                                                tr("Hide older done", "Ẩn bớt đã xong")
                                            },
                                        )
                                    }
                                }
                            }
                            if (hasOlder) item {
                                TextButton(onClick = onLoadOlder, enabled = !loading) {
                                    Text(if (loading) tr("Loading earlier activity…", "Đang tải hoạt động cũ hơn…") else tr("Load earlier activity", "Tải hoạt động cũ hơn"))
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}


@Composable
private fun AgentActivityRow(agent: AgentTimeline, onOpen: (() -> Unit)?) {
    val palette = LocalModexPalette.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(onOpen != null)
    val color = when (agent.status) {
        "running", "pendingInit" -> palette.accent
        "errored" -> palette.danger
        else -> palette.subtext
    }
    val openLabel = tr("Open agent conversation", "Mở cuộc trò chuyện của agent")
    val action = if (onOpen == null) Modifier else Modifier
        .clip(RoundedCornerShape(8.dp))
        .clickable(interactionSource = interaction, indication = null, role = Role.Button,
            onClickLabel = openLabel, onClick = onOpen)
        .background(if (pressed) palette.surface else Color.Transparent)
    Column(Modifier.fillMaxWidth().heightIn(min = 48.dp).then(action).padding(horizontal = 8.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterVertically)) {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(agent.label, style = MaterialTheme.typography.titleSmall, modifier = Modifier.weight(1f))
            Text(agentStatusLabel(agent.status, LocalAppLanguage.current), style = MaterialTheme.typography.labelMedium, color = color)
            if (onOpen != null) ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext)
        }
        agent.milestones.forEach { milestone ->
            Text(milestone, color = palette.subtext, style = MaterialTheme.typography.bodySmall)
        }
    }
}
