package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.unit.dp

@Composable
internal fun AgentActivityButton(running: Int, onClick: () -> Unit) {
    val palette = LocalModexPalette.current
    val color = if (running > 0) palette.accent else palette.subtext
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectIsPressedAsState()
    val clickLabel = tr("Show agent activity", "Xem hoạt động agent")
    val runningState = tr("$running running", "$running đang chạy")
    Box(
        Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp)
            .clickable(interactionSource = interaction, indication = null, role = Role.Button,
                onClickLabel = clickLabel, onClick = onClick)
            .semantics { if (running > 0) stateDescription = runningState },
        contentAlignment = Alignment.Center,
    ) {
        Surface(
            shape = CircleShape,
            color = when {
                pressed -> MaterialTheme.colorScheme.primaryContainer
                running > 0 -> palette.accent.copy(alpha = if (palette.isDark) 0.16f else 0.10f)
                else -> palette.mantle
            },
            border = BorderStroke(0.5.dp, if (running > 0) palette.accent.copy(alpha = 0.45f) else softHairline(palette)),
        ) {
            Row(
                Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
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
        BoxWithConstraints(Modifier.fillMaxWidth()) {
            val listHeight = maxHeight * 0.72f
            LazyColumn(Modifier.fillMaxWidth().heightIn(max = listHeight), contentPadding = PaddingValues(bottom = 8.dp)) {
                items(agents, key = { it.id }) { agent ->
                    HorizontalDivider(color = palette.hairline)
                    AgentActivityRow(agent, onOpenAgent?.takeIf { canOpenAgent(agent) }?.let { open -> { open(agent) } })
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


@Composable
private fun AgentActivityRow(agent: AgentTimeline, onOpen: (() -> Unit)?) {
    val palette = LocalModexPalette.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectIsPressedAsState()
    val color = when (agent.status) {
        "running" -> palette.accent
        "errored" -> palette.danger
        else -> palette.subtext
    }
    val openLabel = tr("Open agent conversation", "Mở cuộc trò chuyện của agent")
    val action = if (onOpen == null) Modifier else Modifier
        .clip(RoundedCornerShape(8.dp))
        .clickable(interactionSource = interaction, indication = null, role = Role.Button,
            onClickLabel = openLabel, onClick = onOpen)
        .background(if (pressed) palette.surface else Color.Transparent)
    Column(Modifier.fillMaxWidth().then(action).padding(horizontal = 8.dp, vertical = 14.dp),
        verticalArrangement = Arrangement.spacedBy(5.dp)) {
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
