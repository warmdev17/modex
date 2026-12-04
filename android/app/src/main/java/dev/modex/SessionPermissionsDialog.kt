package dev.modex

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp

@Composable
internal fun SessionPermissionsDialog(
    status: SessionStatus?,
    profiles: List<SessionPermissionProfile>,
    working: Boolean,
    message: String,
    canApply: Boolean,
    onRequest: (String) -> Unit,
    onClose: () -> Unit,
) {
    val palette = LocalModexPalette.current
    var chosen by remember { mutableStateOf("") }
    val active = status?.permissionProfile.orEmpty()
    val current = profiles.find { it.id == active }?.label ?: active.ifBlank {
        when (status?.sandbox) {
            "readOnly" -> "Read-only"
            "workspaceWrite" -> "Workspace write"
            "dangerFullAccess" -> "Full access"
            "externalSandbox" -> "External sandbox"
            else -> "Unknown"
        }
    }
    ModexBottomSheet(
        title = "Session settings",
        leading = { ChatGlyph(ChatIcon.Settings, color = palette.accent) },
        trailing = { TextButton(onClick = onClose) { Text("Close", color = palette.subtext) } },
        onDismiss = onClose,
    ) {
        Column(
            Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            SheetGroupCard(label = "Current") {
                Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text("Current: $current", style = MaterialTheme.typography.bodyMedium, color = palette.text)
                    if (status != null) {
                        Text(
                            "Approvals: ${status.approvalPolicy.ifBlank { "Unknown" }} · Reviewer: ${status.approvalsReviewer.ifBlank { "Unknown" }}",
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                        val modelLine = listOf(status.provider, status.model).filter { it.isNotBlank() }.joinToString(" · ")
                        if (modelLine.isNotBlank()) {
                            Text(modelLine, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                        }
                    }
                    Text(
                        if (canApply) "Changes apply to subsequent turns in this session." else "Wait for the session to be idle and resolve pending decisions.",
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
            }
            if (working) LinearProgressIndicator(Modifier.fillMaxWidth(), color = palette.accent, trackColor = palette.surface)
            SheetGroupCard(label = "Permissions") {
                profiles.forEachIndexed { idx, profile ->
                    if (idx > 0) HorizontalDivider(color = palette.hairline)
                    val selected = profile.id == chosen.ifBlank { active }
                    val enabled = profile.allowed && canApply && !working
                    val description = if (!profile.allowed) "Restricted by host policy" else profile.description
                    SheetActionRow(
                        title = profile.label,
                        subtitle = description.ifBlank { null },
                        enabled = enabled || selected,
                        selected = selected,
                        accentColor = if (profile.id == ":danger-full-access") palette.danger else palette.accent,
                        onClick = { if (enabled) chosen = profile.id },
                    )
                }
                if (profiles.isNotEmpty()) HorizontalDivider(color = palette.hairline)
                SheetActionRow(
                    icon = ChatIcon.Refresh,
                    title = "Reload permissions",
                    enabled = !working,
                    onClick = { chosen = ""; onRequest("") },
                )
            }
            if (chosen == ":danger-full-access") {
                Text("Full access removes sandbox restrictions and command approval prompts.", style = MaterialTheme.typography.bodySmall, color = palette.danger)
            }
            if (message.isNotBlank()) Text(message, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
        }
        Button(
            enabled = canApply && !working && profiles.any { it.id == chosen && it.allowed },
            onClick = { onRequest(chosen); chosen = "" },
            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
        ) {
            Text("Apply")
        }
    }
}
