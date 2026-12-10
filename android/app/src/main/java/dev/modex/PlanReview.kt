package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp

internal fun planKey(entry: ChatEntry): String = "${entry.turnId}:${entry.id}"

internal fun pendingPlan(entries: List<ChatEntry>, busy: Boolean, handled: Set<String>): ChatEntry? {
    if (busy) return null
    val latestTurn = entries.lastOrNull { it.turnId.isNotBlank() }?.turnId ?: return null
    return entries.lastOrNull { it.role == "plan" && it.turnId == latestTurn }
        ?.takeIf { it.id.isNotBlank() && it.text.isNotBlank() && it.status == "completed" && !it.planHandled && planKey(it) !in handled }
}

/**
 * Antigravity emits plan text as a regular assistant reply while in native `plan` mode.
 * Surface the PlanReviewCard on the latest completed assistant reply when idle in Plan mode.
 */
internal fun pendingAntigravityPlan(
    entries: List<ChatEntry>,
    busy: Boolean,
    handled: Set<String>,
    inPlanMode: Boolean,
): ChatEntry? {
    if (busy || !inPlanMode || entries.isEmpty()) return null
    val lastUserIndex = entries.indexOfLast { it.role == "You" }
    if (lastUserIndex >= 0 && entries[lastUserIndex].status == "inProgress") return null
    val candidate = entries.drop(if (lastUserIndex >= 0) lastUserIndex + 1 else 0)
        .lastOrNull { it.role == "Codex" && it.id.isNotBlank() && it.text.isNotBlank() }
        ?: return null
    if (!candidate.planProposal || candidate.planHandled || planKey(candidate) in handled) return null
    return candidate
}

@Composable
internal fun PlanReviewCard(
    enabled: Boolean,
    pending: Boolean,
    antigravity: Boolean = false,
    orchestratorHandoffEnabled: Boolean = true,
    onRunWithOrchestrator: (() -> Unit)? = null,
    onAction: (String) -> Unit,
) {
    val palette = LocalModexPalette.current
    val canChoose = enabled && !pending
    val primaryColor = if (antigravity) palette.planAccent else palette.accent
    Surface(
        modifier = Modifier.fillMaxWidth(),
        color = palette.mantle,
        shape = RoundedCornerShape(12.dp),
        border = BorderStroke(if (antigravity) 1.dp else 0.5.dp, if (antigravity) palette.planAccent.copy(alpha = 0.45f) else palette.hairline),
    ) {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                ChatGlyph(ChatIcon.File, color = primaryColor)
                Text(tr("Implement this plan?", "Thực thi kế hoạch này?"), Modifier.weight(1f), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                if (pending) CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = primaryColor)
            }
            if (pending) Text(tr("Checking plan… Do not resend if disconnected.", "Đang kiểm tra kế hoạch… Đừng gửi lại nếu mất kết nối."), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
            listOf(
                Triple("implement", tr("Implement in this session", "Thực thi trong phiên này"), ChatIcon.Send),
                Triple("fresh", tr("Clear context and implement in new chat", "Xóa ngữ cảnh và thực thi ở cuộc trò chuyện mới"), ChatIcon.New),
                Triple("stay", tr("Stay in Plan mode", "Giữ nguyên chế độ Plan"), ChatIcon.Edit),
            ).forEach { (action, label, icon) ->
                val primary = canChoose && action == "implement"
                val baseColor = if (primary) primaryColor else palette.surface
                val interaction = remember { MutableInteractionSource() }
                val pressed by interaction.collectIsPressedAsState()
                Surface(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(10.dp))
                        .clickable(
                            interactionSource = interaction,
                            indication = null,
                            enabled = canChoose,
                            role = Role.Button,
                            onClick = { onAction(action) },
                        ),
                    color = if (pressed && canChoose) pressedContainerColor(baseColor, palette) else baseColor,
                    contentColor = if (primary) palette.mantle else if (canChoose) palette.text else palette.subtext,
                    shape = RoundedCornerShape(10.dp),
                ) {
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 48.dp).padding(horizontal = 12.dp, vertical = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        ChatGlyph(icon)
                        Text(label, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium, fontWeight = if (primary) FontWeight.SemiBold else FontWeight.Normal)
                    }
                }
            }
            if (onRunWithOrchestrator != null) {
                val canRunOrchestrator = canChoose && orchestratorHandoffEnabled
                val orchInteraction = remember { MutableInteractionSource() }
                val orchPressed by orchInteraction.collectIsPressedAsState()
                Surface(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(10.dp))
                        .clickable(
                            interactionSource = orchInteraction,
                            indication = null,
                            enabled = canRunOrchestrator,
                            role = Role.Button,
                            onClick = onRunWithOrchestrator,
                        ),
                    color = if (orchPressed && canRunOrchestrator) pressedContainerColor(palette.surface, palette) else palette.surface,
                    contentColor = if (canRunOrchestrator) palette.accent else palette.subtext,
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(0.5.dp, if (canRunOrchestrator) palette.accent.copy(alpha = 0.45f) else palette.hairline),
                ) {
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 48.dp).padding(horizontal = 12.dp, vertical = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        ChatGlyph(ChatIcon.Plugin, color = if (canRunOrchestrator) palette.accent else palette.subtext)
                        Text(
                            tr("Run with Orchestrator", "Chạy bằng Điều phối"),
                            Modifier.weight(1f),
                            style = MaterialTheme.typography.bodyMedium,
                            fontWeight = FontWeight.Medium,
                        )
                    }
                }
            }
        }
    }
}
