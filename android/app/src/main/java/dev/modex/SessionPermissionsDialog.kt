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
            "readOnly" -> tr("Read-only", "Chỉ đọc")
            "workspaceWrite" -> tr("Workspace write", "Ghi trong workspace")
            "dangerFullAccess" -> tr("Full access", "Toàn quyền")
            "externalSandbox" -> tr("External sandbox", "Sandbox bên ngoài")
            else -> tr("Unknown", "Không rõ")
        }
    }
    ModexBottomSheet(
        title = tr("Session settings", "Quyền phiên"),
        leading = { ChatGlyph(ChatIcon.Settings, color = palette.accent) },
        trailing = { TextButton(onClick = onClose) { Text(tr("Close", "Đóng"), color = palette.subtext) } },
        onDismiss = onClose,
    ) {
        Column(
            Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            SheetGroupCard(label = tr("Current", "Hiện tại")) {
                Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(tr("Current: $current", "Hiện tại: $current"), style = MaterialTheme.typography.bodyMedium, color = palette.text)
                    if (status != null) {
                        val unknownLabel = tr("Unknown", "Không rõ")
                        val approvalPolicy = status.approvalPolicy.ifBlank { unknownLabel }
                        val reviewer = status.approvalsReviewer.ifBlank { unknownLabel }
                        Text(
                            tr("Approvals: $approvalPolicy · Reviewer: $reviewer", "Duyệt lệnh: $approvalPolicy · Người duyệt: $reviewer"),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                        val modelLine = listOf(status.provider, status.model).filter { it.isNotBlank() }.joinToString(" · ")
                        if (modelLine.isNotBlank()) {
                            Text(modelLine, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                        }
                    }
                    Text(
                        if (canApply) tr("Changes apply to subsequent turns in this session.", "Thay đổi áp dụng cho các lượt chạy tiếp theo trong phiên này.")
                        else tr("Wait for the session to be idle and resolve pending decisions.", "Đợi phiên rảnh và xử lý xong các quyết định đang chờ."),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
            }
            if (working) LinearProgressIndicator(Modifier.fillMaxWidth(), color = palette.accent, trackColor = palette.surface)
            SheetGroupCard(label = tr("Permissions", "Mức quyền")) {
                profiles.forEachIndexed { idx, profile ->
                    if (idx > 0) HorizontalDivider(color = palette.hairline)
                    val selected = profile.id == chosen.ifBlank { active }
                    val enabled = profile.allowed && canApply && !working
                    val description = if (!profile.allowed) tr("Restricted by host policy", "Bị giới hạn bởi chính sách máy chủ") else profile.description
                    SheetActionRow(
                        title = profile.label,
                        subtitle = description.ifBlank { null },
                        enabled = enabled,
                        selected = selected,
                        accentColor = if (profile.id == ":danger-full-access") palette.danger else palette.accent,
                        onClick = { chosen = profile.id },
                    )
                }
                if (profiles.isNotEmpty()) HorizontalDivider(color = palette.hairline)
                SheetActionRow(
                    icon = ChatIcon.Refresh,
                    title = tr("Reload permissions", "Tải lại quyền"),
                    enabled = !working,
                    onClick = { chosen = ""; onRequest("") },
                )
            }
            if (chosen == ":danger-full-access") {
                Text(tr("Full access removes sandbox restrictions and command approval prompts.", "Toàn quyền sẽ gỡ bỏ giới hạn sandbox và hộp thoại duyệt lệnh."), style = MaterialTheme.typography.bodySmall, color = palette.danger)
            }
            if (message.isNotBlank()) Text(message, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
        }
        Button(
            enabled = canApply && !working && profiles.any { it.id == chosen && it.allowed },
            onClick = { onRequest(chosen); chosen = "" },
            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
        ) {
            Text(tr("Apply", "Áp dụng"))
        }
    }
}
