package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun HostUpdateCard(
    state: HostUpdateUiState,
    onCheck: () -> Unit,
    onApply: (String, Boolean) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val check = state.checkResult
    var confirmApply by rememberSaveable { mutableStateOf(false) }

    if (confirmApply && check != null && check.updateAvailable && !state.updating) {
        val targetVer = check.latestVersion.ifBlank { tr("latest release", "bản mới nhất") }
        val confirmBody = if (check.reloadSupported) {
            tr(
                "Download and SHA-256 verify $targetVer on the host from official GitHub releases, replace modex and modex-host binaries, and arm zero-downtime reload?",
                "Tải và kiểm tra SHA-256 bản $targetVer trên máy chủ từ GitHub chính thức, thay binary modex và modex-host rồi tự động kích hoạt tải lại không ngắt phiên?",
            )
        } else {
            tr(
                "Download and SHA-256 verify $targetVer on the host from official GitHub releases and replace binaries on disk? Restart the standalone host afterward to run the new version.",
                "Tải và kiểm tra SHA-256 bản $targetVer trên máy chủ từ GitHub chính thức và thay binary trên ổ đĩa? Hãy khởi động lại dịch vụ host sau đó để dùng bản mới.",
            )
        }
        ModexAlertDialog(
            onDismissRequest = { confirmApply = false },
            title = { Text(tr("Update host to $targetVer?", "Cập nhật máy chủ lên $targetVer?")) },
            text = { Text(confirmBody) },
            confirmButton = {
                TextButton(
                    onClick = {
                        confirmApply = false
                        onApply(check.latestVersion, true)
                    },
                ) {
                    Text(tr("Update host", "Cập nhật máy chủ"))
                }
            },
            dismissButton = {
                TextButton(onClick = { confirmApply = false }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }

    val badgeLabel: String
    val badgeColor = when {
        state.unsupported -> {
            badgeLabel = tr("Update required", "Cần cập nhật")
            palette.danger
        }
        state.updating -> {
            badgeLabel = tr("Updating…", "Đang cập nhật…")
            palette.accent
        }
        state.checking -> {
            badgeLabel = tr("Checking…", "Đang kiểm tra…")
            palette.subtext
        }
        check?.updateAvailable == true -> {
            badgeLabel = check.latestVersion.ifBlank { tr("Update available", "Có bản mới") }
            palette.accent
        }
        check != null -> {
            badgeLabel = tr("Up to date", "Mới nhất")
            palette.success
        }
        else -> {
            badgeLabel = tr("Unavailable", "Chưa rõ")
            palette.subtext
        }
    }

    Surface(
        shape = RoundedCornerShape(16.dp),
        color = palette.mantle,
        border = BorderStroke(0.5.dp, softHairline(palette)),
        modifier = modifier.fillMaxWidth(),
    ) {
        Column(
            modifier = Modifier.padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                modifier = Modifier.fillMaxWidth(),
            ) {
                FlowRow(
                    modifier = Modifier.weight(1f),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                    itemVerticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        tr("Host update", "Cập nhật máy chủ"),
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                    )
                    Surface(
                        shape = RoundedCornerShape(8.dp),
                        color = palette.surface,
                        border = BorderStroke(0.5.dp, softHairline(palette)),
                    ) {
                        Text(
                            badgeLabel,
                            style = MaterialTheme.typography.labelSmall,
                            color = badgeColor,
                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                TextButton(
                    onClick = onCheck,
                    enabled = !state.checking && !state.updating,
                    modifier = Modifier.heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 8.dp),
                ) {
                    Text(tr("Check", "Kiểm tra"), softWrap = false)
                }
            }

            if (state.checking || state.updating) {
                LinearProgressIndicator(
                    modifier = Modifier.fillMaxWidth(),
                    color = palette.accent,
                    trackColor = palette.surface,
                )
            }

            when {
                state.unsupported -> {
                    Text(
                        tr(
                            "This host binary predates remote self-update. Upgrade once on the computer via modex upgrade or the install script.",
                            "Bản modex-host trên máy này cũ hơn tính năng cập nhật từ xa. Hãy chạy modex upgrade hoặc script cài đặt một lần trên máy chủ.",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
                check != null -> {
                    val verLine = if (check.updateAvailable && check.latestVersion.isNotBlank()) {
                        "${check.currentVersion} → ${check.latestVersion}"
                    } else {
                        tr("Installed: ${check.currentVersion}", "Đang chạy: ${check.currentVersion}")
                    }
                    Text(
                        verLine,
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                        color = if (check.updateAvailable) palette.text else palette.subtext,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    if (check.updateAvailable && check.releaseNotes.isNotBlank()) {
                        Text(
                            check.releaseNotes,
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                !state.checking -> {
                    Text(
                        tr(
                            "Check official GitHub releases and upgrade modex-host over SSH or Cloud Relay.",
                            "Kiểm tra bản phát hành GitHub chính thức và nâng cấp modex-host qua SSH hoặc Cloud Relay.",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
            }

            state.lastResult?.takeIf { it.updated }?.let { applied ->
                val summary = buildString {
                    append(
                        tr(
                            "Updated to ${applied.targetVersion}",
                            "Đã cập nhật lên ${applied.targetVersion}",
                        ),
                    )
                    if (applied.reloadArmed) {
                        append(" · ")
                        append(tr("Reload armed.", "Đã kích hoạt tải lại."))
                    } else if (applied.reloadNote.isNotBlank()) {
                        append(" · ")
                        append(applied.reloadNote)
                    }
                }
                Text(
                    summary,
                    style = MaterialTheme.typography.bodySmall,
                    color = if (applied.reloadArmed) palette.success else palette.accent,
                )
            }

            if (state.error.isNotBlank()) {
                Text(
                    localizeHostUpdateError(state.error),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.danger,
                )
            }

            if (!state.unsupported && check?.updateAvailable == true) {
                Button(
                    onClick = { confirmApply = true },
                    enabled = !state.checking && !state.updating,
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                ) {
                    Text(
                        tr("Update host to ${check.latestVersion}", "Cập nhật host lên ${check.latestVersion}"),
                        softWrap = false,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

@Composable
private fun localizeHostUpdateError(raw: String): String = when {
    raw.contains("already draining", ignoreCase = true) || raw.contains("draining", ignoreCase = true) ->
        tr(
            "Host reload is draining. Wait for reconnect before updating again.",
            "Máy chủ đang tải lại. Hãy chờ kết nối lại xong rồi cập nhật.",
        )
    raw.contains("already in progress", ignoreCase = true) ->
        tr(
            "Another host upgrade is already in progress.",
            "Đang có tiến trình nâng cấp máy chủ khác chạy.",
        )
    else -> raw
}
