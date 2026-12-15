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
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun AppUpdateCard(
    state: AppUpdateUiState,
    onCheck: () -> Unit,
    onDownload: () -> Unit,
    onCancelDownload: () -> Unit,
    onInstall: () -> Unit,
    onOpenReleasePage: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val release = state.release

    val badgeLabel: String
    val badgeColor = when (state.phase) {
        AppUpdatePhase.CHECKING -> {
            badgeLabel = tr("Checking…", "Đang kiểm tra…")
            palette.subtext
        }
        AppUpdatePhase.UP_TO_DATE -> {
            badgeLabel = tr("Up to date", "Mới nhất")
            palette.success
        }
        AppUpdatePhase.AVAILABLE -> {
            badgeLabel = release?.tagName ?: tr("Update available", "Có bản mới")
            palette.accent
        }
        AppUpdatePhase.DOWNLOADING -> {
            badgeLabel = tr("Downloading…", "Đang tải…")
            palette.accent
        }
        AppUpdatePhase.VERIFYING -> {
            badgeLabel = tr("Verifying…", "Đang xác minh…")
            palette.accent
        }
        AppUpdatePhase.READY_TO_INSTALL -> {
            badgeLabel = tr("Verified", "Đã xác minh")
            palette.success
        }
        AppUpdatePhase.PERMISSION_REQUIRED -> {
            badgeLabel = tr("Permission needed", "Cần cấp quyền")
            palette.warning
        }
        AppUpdatePhase.ERROR -> {
            badgeLabel = tr("Issue", "Lỗi")
            palette.danger
        }
        AppUpdatePhase.IDLE -> {
            badgeLabel = if (state.installedVersion.isNotBlank()) "v${state.installedVersion}" else tr("Ready", "Sẵn sàng")
            palette.subtext
        }
    }

    val busy = state.phase == AppUpdatePhase.CHECKING ||
        state.phase == AppUpdatePhase.DOWNLOADING ||
        state.phase == AppUpdatePhase.VERIFYING

    Surface(
        color = palette.mantle,
        shape = RoundedCornerShape(12.dp),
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
                        tr("App update", "Cập nhật ứng dụng"),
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
                    enabled = !busy,
                    modifier = Modifier.heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 8.dp),
                ) {
                    Text(tr("Check", "Kiểm tra"), softWrap = false)
                }
            }

            if (state.installedVersion.isNotBlank()) {
                val installedMeta = if (state.installedVersionCode > 0L) {
                    "Modex ${state.installedVersion} (${state.installedVersionCode})"
                } else {
                    "Modex ${state.installedVersion}"
                }
                Text(
                    tr("Installed: $installedMeta", "Đang cài: $installedMeta"),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }

            when (state.phase) {
                AppUpdatePhase.CHECKING, AppUpdatePhase.VERIFYING -> {
                    LinearProgressIndicator(
                        modifier = Modifier.fillMaxWidth(),
                        color = palette.accent,
                        trackColor = palette.surface,
                    )
                }
                AppUpdatePhase.DOWNLOADING -> {
                    val total = state.totalBytes.coerceAtLeast(release?.apkSizeBytes ?: 0L)
                    if (total > 0L) {
                        val fraction = (state.downloadedBytes.toFloat() / total.toFloat()).coerceIn(0f, 1f)
                        LinearProgressIndicator(
                            progress = { fraction },
                            modifier = Modifier.fillMaxWidth(),
                            color = palette.accent,
                            trackColor = palette.surface,
                        )
                        val pct = (fraction * 100f).toInt()
                        Text(
                            "${formatStorageBytes(state.downloadedBytes)} / ${formatStorageBytes(total)} · $pct%",
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                        )
                    } else {
                        LinearProgressIndicator(
                            modifier = Modifier.fillMaxWidth(),
                            color = palette.accent,
                            trackColor = palette.surface,
                        )
                    }
                }
                else -> {}
            }

            if (release != null && state.phase in setOf(
                    AppUpdatePhase.AVAILABLE,
                    AppUpdatePhase.READY_TO_INSTALL,
                    AppUpdatePhase.PERMISSION_REQUIRED,
                )
            ) {
                val sizeSuffix = if (release.apkSizeBytes > 0L) " · ${formatStorageBytes(release.apkSizeBytes)}" else ""
                Text(
                    tr(
                        "Latest release: ${release.tagName}$sizeSuffix (SHA-256 verified)",
                        "Bản mới: ${release.tagName}$sizeSuffix (kiểm tra SHA-256)",
                    ),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.text,
                )
                if (release.releaseNotes.isNotBlank()) {
                    Text(
                        release.releaseNotes,
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            } else if (state.phase == AppUpdatePhase.UP_TO_DATE && release != null) {
                Text(
                    tr(
                        "You are running the latest GitHub release (${release.tagName}).",
                        "Bạn đang dùng bản phát hành mới nhất trên GitHub (${release.tagName}).",
                    ),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }

            if (state.phase == AppUpdatePhase.READY_TO_INSTALL) {
                Text(
                    tr(
                        "APK downloaded and SHA-256 verified. Tap Install update to apply in place without losing saved hosts.",
                        "Đã tải APK và khớp SHA-256. Nhấn Cài cập nhật để cài đè mà vẫn giữ nguyên cấu hình.",
                    ),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.success,
                )
            } else if (state.phase == AppUpdatePhase.PERMISSION_REQUIRED) {
                Text(
                    tr(
                        "Allow Modex to install app updates in Android Settings, then return to finish installing.",
                        "Cấp quyền cài đặt gói cập nhật cho Modex trong Cài đặt Android rồi quay lại để cài tiếp.",
                    ),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.warning,
                )
            }

            if (state.error.isNotBlank()) {
                Text(
                    state.error,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.danger,
                )
            }

            when (state.phase) {
                AppUpdatePhase.DOWNLOADING -> {
                    OutlinedButton(
                        onClick = onCancelDownload,
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) {
                        Text(tr("Cancel download", "Hủy tải"), softWrap = false, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                }
                AppUpdatePhase.AVAILABLE, AppUpdatePhase.READY_TO_INSTALL, AppUpdatePhase.PERMISSION_REQUIRED -> {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        if (release != null) {
                            OutlinedButton(
                                onClick = onOpenReleasePage,
                                modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                            ) {
                                Text("GitHub", softWrap = false, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                        val (ctaLabel, onCta) = when (state.phase) {
                            AppUpdatePhase.AVAILABLE -> tr("Download & verify", "Tải & xác minh") to onDownload
                            AppUpdatePhase.PERMISSION_REQUIRED -> tr("Allow & install", "Cấp quyền & cài") to onInstall
                            AppUpdatePhase.READY_TO_INSTALL -> tr("Install update", "Cài cập nhật") to onInstall
                            else -> tr("Update", "Cập nhật") to onDownload
                        }
                        Button(
                            onClick = onCta,
                            modifier = Modifier.weight(1.4f).heightIn(min = 48.dp),
                        ) {
                            Text(ctaLabel, softWrap = false, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                    }
                }
                AppUpdatePhase.ERROR -> {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        if (release != null) {
                            OutlinedButton(
                                onClick = onOpenReleasePage,
                                modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                            ) {
                                Text("GitHub", softWrap = false, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                        Button(
                            onClick = if (release != null) onDownload else onCheck,
                            modifier = Modifier.weight(1.2f).heightIn(min = 48.dp),
                        ) {
                            Text(tr("Retry", "Thử lại"), softWrap = false, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                    }
                }
                else -> {}
            }
        }
    }
}
