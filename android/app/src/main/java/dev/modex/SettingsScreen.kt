package dev.modex

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

internal data class ConnectedHostSettingsItem(
    val hostId: String,
    val hostName: String,
    val readyCount: Int,
    val totalCount: Int,
    val supported: Boolean,
    val onOpenAgentsOrchestrator: () -> Unit,
)

@Composable
internal fun SettingsOverlayScreen(
    notificationAllowed: Boolean,
    notificationEnabled: Boolean,
    notificationRequested: Boolean,
    connectedHosts: List<ConnectedHostSettingsItem> = emptyList(),
    onRequestNotificationPermission: () -> Unit,
    onOpenNotificationSettings: () -> Unit,
    onBack: () -> Unit,
) {
    val palette = LocalModexPalette.current
    Box(
        Modifier
            .fillMaxSize()
            .background(palette.base)
            // Block sibling hit-testing into HostWorkspace without consuming child Main-pass scroll/tap events.
            .pointerInput(Unit) {
                awaitPointerEventScope {
                    while (true) {
                        awaitPointerEvent(PointerEventPass.Final)
                    }
                }
            }
            .semantics { contentDescription = "App settings screen" },
    ) {
    Column(
        Modifier
            .fillMaxSize()
            .safeDrawingPadding(),
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .heightIn(min = 56.dp)
                .padding(horizontal = 8.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            val backDesc = tr("Back", "Quay lại")
            ModexHeaderCircleButton(
                icon = ChatIcon.Back,
                description = backDesc,
                onClick = onBack,
            )
            Text(
                tr("Settings", "Cài đặt"),
                style = MaterialTheme.typography.titleMedium,
                fontWeight = FontWeight.SemiBold,
                color = palette.text,
                modifier = Modifier.weight(1f),
            )
        }
        HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
        Box(Modifier.weight(1f).fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp)) {
            SettingsContent(
                notificationAllowed = notificationAllowed,
                notificationEnabled = notificationEnabled,
                notificationRequested = notificationRequested,
                connectedHosts = connectedHosts,
                onRequestNotificationPermission = onRequestNotificationPermission,
                onOpenNotificationSettings = onOpenNotificationSettings,
            )
        }
    }
    }
}

@Composable
internal fun SettingsContent(
    notificationAllowed: Boolean,
    notificationEnabled: Boolean,
    notificationRequested: Boolean,
    connectedHosts: List<ConnectedHostSettingsItem> = emptyList(),
    onRequestNotificationPermission: () -> Unit,
    onOpenNotificationSettings: () -> Unit,
) {
    val context = LocalContext.current
    val app = context.applicationContext as ModexApplication
    val manager = app.connections
    val appPrefs = app.appPrefs
    val notifier = app.notifier
    val notifPrefs = notifier.prefs
    val pushStatus = app.pushManager.pushStatus
    val palette = LocalModexPalette.current
    var testNoticeKind by remember { mutableStateOf("") }

    fun openHeadsUpChannelSettings() {
        notifier.ensureChannels()
        val intent = Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS).apply {
            putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)
            putExtra(Settings.EXTRA_CHANNEL_ID, TURN_UPDATES_CHANNEL_ID)
        }
        runCatching { context.startActivity(intent) }.onFailure { onOpenNotificationSettings() }
    }

    Column(
        Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(bottom = 20.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        // 0. Connected Host section (Host-scoped Agents & Orchestrator)
        Surface(
            color = palette.mantle,
            shape = RoundedCornerShape(16.dp),
            border = BorderStroke(0.5.dp, softHairline(palette)),
        ) {
            Column(Modifier.fillMaxWidth().padding(vertical = 8.dp)) {
                val sectionTitle = when (connectedHosts.size) {
                    0 -> tr("Connected host", "Máy chủ đang kết nối")
                    1 -> tr("Connected host · ${connectedHosts[0].hostName}", "Máy chủ đang kết nối · ${connectedHosts[0].hostName}")
                    else -> tr("Connected hosts", "Các máy chủ đang kết nối")
                }
                Text(
                    sectionTitle,
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                    modifier = Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
                )
                if (connectedHosts.isEmpty()) {
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .padding(horizontal = 16.dp, vertical = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        ChatGlyph(ChatIcon.Plugin, color = palette.subtext.copy(alpha = 0.55f), glyphSize = 18.dp)
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                tr("Agents & Orchestrator", "Agent & Điều phối"),
                                style = MaterialTheme.typography.bodyMedium,
                                color = palette.subtext,
                            )
                            Text(
                                tr(
                                    "Connect to a host to manage agent accounts and 4-role routing.",
                                    "Kết nối một máy chủ để quản lý tài khoản agent và phân vai 4 bước.",
                                ),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext.copy(alpha = 0.8f),
                            )
                        }
                    }
                } else {
                    connectedHosts.forEachIndexed { idx, item ->
                        if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                        val rowTitle = if (connectedHosts.size == 1) {
                            tr("Agents & Orchestrator", "Agent & Điều phối")
                        } else {
                            "${item.hostName} · ${tr("Agents & Orchestrator", "Agent & Điều phối")}"
                        }
                        val rowSubtitle = when {
                            !item.supported -> tr("Update modex-host to configure agents and Orchestrator.", "Cập nhật modex-host để cấu hình agent và Điều phối.")
                            item.totalCount > 0 -> tr(
                                "${item.readyCount}/${item.totalCount} ready · Accounts & 4 roles",
                                "${item.readyCount}/${item.totalCount} sẵn sàng · Tài khoản & 4 vai",
                            )
                            else -> tr("Inspect installed agents, accounts & 4 roles", "Xem agent đã cài, tài khoản & 4 vai")
                        }
                        val rowInteraction = remember { MutableInteractionSource() }
                        val rowPressed by rowInteraction.collectModexPressedAsState(item.supported)
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .heightIn(min = 52.dp)
                                .background(if (rowPressed && item.supported) pressedContainerColor(palette.mantle, palette) else Color.Transparent)
                                .clickable(
                                    interactionSource = rowInteraction,
                                    indication = null,
                                    enabled = item.supported,
                                    role = Role.Button,
                                    onClick = item.onOpenAgentsOrchestrator,
                                )
                                .padding(horizontal = 16.dp, vertical = 10.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            ChatGlyph(
                                ChatIcon.Plugin,
                                color = if (item.supported) palette.accent else palette.subtext.copy(alpha = 0.55f),
                                glyphSize = 18.dp,
                            )
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Text(
                                    rowTitle,
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = FontWeight.Medium,
                                    color = if (item.supported) palette.text else palette.subtext,
                                )
                                Text(
                                    rowSubtitle,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.subtext,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            if (item.supported) {
                                ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext, glyphSize = 14.dp)
                            }
                        }
                    }
                }
            }
        }

        // 1. Language card
        Surface(
            color = palette.mantle,
            shape = RoundedCornerShape(16.dp),
            border = BorderStroke(0.5.dp, softHairline(palette)),
        ) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(
                    tr("Language", "Ngôn ngữ"),
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                )
                Text(
                    tr(
                        "Switch the Modex interface immediately without interrupting active sessions.",
                        "Đổi ngôn ngữ giao diện Modex ngay lập tức mà không ngắt phiên đang chạy.",
                    ),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
                ModexSegmentedControl(
                    options = listOf(
                        AppLanguage.SYSTEM to tr("System", "Theo máy"),
                        AppLanguage.VI to "Tiếng Việt",
                        AppLanguage.EN to "English",
                    ),
                    selected = appPrefs.language,
                    onSelect = { next ->
                        appPrefs.updateLanguage(next)
                        notifier.ensureChannels()
                    },
                )
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                Text(
                    tr("Voice dictation language", "Ngôn ngữ nhập giọng nói"),
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                )
                ModexSegmentedControl(
                    options = listOf(
                        VoiceLanguage.AUTO to tr("Auto", "Tự động"),
                        VoiceLanguage.VI to "Tiếng Việt",
                        VoiceLanguage.EN to "English",
                    ),
                    selected = appPrefs.voiceLanguage,
                    onSelect = appPrefs::updateVoiceLanguage,
                )
            }
        }

        // 1b. Appearance & Code theme card
        var themePickerSlot by rememberSaveable { mutableStateOf<ThemeEditSlot?>(null) }
        val lang = LocalAppLanguage.current
        val systemDark = isSystemDarkConfiguration(LocalConfiguration.current)
        val activeTheme = themeSpecById(appPrefs.activeThemeId(systemDark))
        val darkSpec = darkThemeSpecById(appPrefs.darkThemeId)
        val lightSpec = lightThemeSpecById(appPrefs.lightThemeId)
        val activeAccent = accentPresetById(appPrefs.accentId)
        Surface(
            color = palette.mantle,
            shape = RoundedCornerShape(16.dp),
            border = BorderStroke(0.5.dp, softHairline(palette)),
        ) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 26.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        tr("Appearance & Code", "Giao diện & Mã nguồn"),
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                        modifier = Modifier.weight(1f),
                    )
                    if (appPrefs.themeMode == ThemeMode.SYSTEM) {
                        Surface(
                            color = controlTrackColor(palette),
                            shape = RoundedCornerShape(8.dp),
                            modifier = Modifier.heightIn(min = 24.dp),
                        ) {
                            Box(
                                contentAlignment = Alignment.Center,
                                modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                            ) {
                                Text(
                                    trNow(activeAccent.nameEn, activeAccent.nameVi, lang),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = palette.subtext,
                                    maxLines = 1,
                                    softWrap = false,
                                )
                            }
                        }
                    }
                }
                Text(
                    tr(
                        "Match system Dark/Light automatically or lock one preset.",
                        "Tự chuyển Tối/Sáng theo máy hoặc chọn cố định một giao diện.",
                    ),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
                ModexSegmentedControl(
                    options = listOf(
                        ThemeMode.SYSTEM to tr("System", "Theo máy"),
                        ThemeMode.DARK to tr("Dark", "Tối"),
                        ThemeMode.LIGHT to tr("Light", "Sáng"),
                    ),
                    selected = appPrefs.themeMode,
                    onSelect = appPrefs::updateThemeMode,
                )
                if (appPrefs.themeMode == ThemeMode.SYSTEM) {
                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(
                            tr("Dark theme", "Giao diện tối"),
                            style = MaterialTheme.typography.labelMedium,
                            color = palette.subtext,
                        )
                        ModexPickerButton(
                            text = trNow(darkSpec.nameEn, darkSpec.nameVi, lang),
                            leading = { ThemeFourDotSwatch(spec = darkSpec, accentId = appPrefs.accentId) },
                            containerColor = cardControlSurfaceColor(palette),
                            onClick = { themePickerSlot = ThemeEditSlot.DARK },
                        )
                        Text(
                            tr("Light theme", "Giao diện sáng"),
                            style = MaterialTheme.typography.labelMedium,
                            color = palette.subtext,
                            modifier = Modifier.padding(top = 4.dp),
                        )
                        ModexPickerButton(
                            text = trNow(lightSpec.nameEn, lightSpec.nameVi, lang),
                            leading = { ThemeFourDotSwatch(spec = lightSpec, accentId = appPrefs.accentId) },
                            containerColor = cardControlSurfaceColor(palette),
                            onClick = { themePickerSlot = ThemeEditSlot.LIGHT },
                        )
                    }
                } else {
                    val themeSummaryLabel = "${trNow(activeTheme.nameEn, activeTheme.nameVi, lang)} · ${trNow(activeAccent.nameEn, activeAccent.nameVi, lang)}"
                    ModexPickerButton(
                        text = themeSummaryLabel,
                        leading = { ThemeFourDotSwatch(spec = activeTheme, accentId = appPrefs.accentId) },
                        containerColor = cardControlSurfaceColor(palette),
                        onClick = {
                            themePickerSlot = if (appPrefs.themeMode == ThemeMode.DARK) ThemeEditSlot.DARK else ThemeEditSlot.LIGHT
                        },
                    )
                }
            }
        }
        themePickerSlot?.let { slot ->
            ThemePickerSheet(
                themeMode = appPrefs.themeMode,
                darkThemeId = appPrefs.darkThemeId,
                lightThemeId = appPrefs.lightThemeId,
                selectedAccentId = appPrefs.accentId,
                initialSlot = slot,
                onSelectMode = appPrefs::updateThemeMode,
                onSelectDarkTheme = appPrefs::updateDarkThemeId,
                onSelectLightTheme = appPrefs::updateLightThemeId,
                onSelectAccent = appPrefs::updateAccentId,
                onDismiss = { themePickerSlot = null },
            )
        }

        // 1c. Chat Experience card (Vibe Code / Developer / Custom visibility modes)
        val profile = appPrefs.experienceProfile
        Surface(
            color = palette.mantle,
            shape = RoundedCornerShape(16.dp),
            border = BorderStroke(0.5.dp, softHairline(palette)),
        ) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 26.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        tr("Chat experience", "Trải nghiệm chat"),
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                        modifier = Modifier.weight(1f),
                    )
                    if (profile == ExperienceProfile.CUSTOM) {
                        Surface(
                            color = controlTrackColor(palette),
                            shape = RoundedCornerShape(8.dp),
                            modifier = Modifier.heightIn(min = 24.dp),
                        ) {
                            Box(
                                contentAlignment = Alignment.Center,
                                modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                            ) {
                                Text(
                                    tr("Custom", "Tùy chỉnh"),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = palette.subtext,
                                    maxLines = 1,
                                    softWrap = false,
                                )
                            }
                        }
                    }
                }
                ModexSegmentedControl(
                    options = listOf(
                        ExperienceProfile.VIBE_CODE to "Vibe Code",
                        ExperienceProfile.DEVELOPER to tr("Developer", "Kỹ thuật"),
                    ),
                    selected = profile.takeUnless { it == ExperienceProfile.CUSTOM },
                    onSelect = { appPrefs.applyExperienceProfile(it) },
                )
                Text(
                    when (profile) {
                        ExperienceProfile.VIBE_CODE -> tr(
                            "Groups tool steps cleanly; compacts file diffs.",
                            "Gom bước gọn gàng và thu gọn bảng diff.",
                        )
                        ExperienceProfile.DEVELOPER -> tr(
                            "Shows each tool step inline; keeps diffs compact.",
                            "Hiện từng bước lệnh và thu gọn bảng diff.",
                        )
                        ExperienceProfile.CUSTOM -> tr(
                            "Custom mix of agent log grouping and diff views.",
                            "Tùy chỉnh riêng mức log agent và bảng diff.",
                        )
                    },
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                    minLines = 2,
                    maxLines = 2,
                )
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                Text(
                    tr("Agent logs", "Log agent"),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.subtext,
                )
                ModexSegmentedControl(
                    options = listOf(
                        AgentLogMode.GROUPED to tr("Grouped", "Gom gọn"),
                        AgentLogMode.DETAILED to tr("Detailed", "Chi tiết"),
                        AgentLogMode.HIDDEN to tr("Hidden", "Ẩn"),
                    ),
                    selected = appPrefs.agentLogMode,
                    onSelect = appPrefs::updateAgentLogMode,
                    compact = true,
                )
                Text(
                    tr("Code diffs", "Xem Diff"),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.subtext,
                )
                ModexSegmentedControl(
                    options = listOf(
                        DiffDisplayMode.COMPACT to tr("Compact", "Thu gọn"),
                        DiffDisplayMode.EXPANDED to tr("Expanded", "Mở sẵn"),
                        DiffDisplayMode.HIDDEN to tr("Hidden", "Ẩn"),
                    ),
                    selected = appPrefs.diffDisplayMode,
                    onSelect = appPrefs::updateDiffDisplayMode,
                    compact = true,
                )
            }
        }

        // 2. Notifications card (Heads-up + In-App Banners + Test)
        Surface(
            color = palette.mantle,
            shape = RoundedCornerShape(16.dp),
            border = BorderStroke(0.5.dp, softHairline(palette)),
        ) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f).padding(end = 12.dp)) {
                        Text(
                            tr("Notifications", "Thông báo"),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                        )
                        Text(
                            if (notificationEnabled) {
                                localizePushStatus(pushStatus)
                            } else {
                                tr(
                                    "Off · enable system notifications for heads-up alerts",
                                    "Đang tắt · bật thông báo hệ thống để hiện nổi trên màn hình",
                                )
                            },
                            color = palette.subtext,
                            style = MaterialTheme.typography.bodySmall,
                        )
                    }
                    TextButton(onClick = {
                        val rationale = Build.VERSION.SDK_INT >= 33 &&
                            (context as? Activity)?.shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS) == true
                        when (notificationSettingsAction(
                            Build.VERSION.SDK_INT,
                            notificationAllowed,
                            notificationRequested,
                            rationale,
                        )) {
                            NotificationSettingsAction.RequestPermission -> onRequestNotificationPermission()
                            NotificationSettingsAction.OpenSystemSettings -> onOpenNotificationSettings()
                        }
                    }) {
                        Text(
                            if (notificationEnabled) tr("Manage", "Quản lý")
                            else tr("Enable notifications", "Bật thông báo"),
                        )
                    }
                }
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                SettingsToggleRow(
                    title = tr("In-app banner alerts", "Thanh thông báo trong ứng dụng"),
                    subtitle = tr(
                        "Slide a banner at the top when another session finishes or needs your response",
                        "Trượt thanh thông báo ở cạnh trên khi phiên khác chạy xong hoặc cần phản hồi",
                    ),
                    checked = notifPrefs.inAppBanners,
                    onCheckedChange = { checked ->
                        notifier.updatePrefs(notifPrefs.copy(inAppBanners = checked))
                    },
                )
                SettingsToggleRow(
                    title = tr("Action required", "Cần phản hồi"),
                    subtitle = tr(
                        "Heads-up pop-up for approvals and questions waiting on you",
                        "Hiển thị nổi khi có yêu cầu duyệt lệnh hoặc câu hỏi chờ bạn trả lời",
                    ),
                    checked = notifPrefs.actionRequired,
                    onCheckedChange = { checked ->
                        notifier.updatePrefs(notifPrefs.copy(actionRequired = checked))
                        app.pushManager.sync()
                    },
                )
                SettingsToggleRow(
                    title = tr("Turn updates", "Cập nhật lượt chạy"),
                    subtitle = tr(
                        "Heads-up pop-up when an agent finishes or fails a run",
                        "Hiển thị nổi trên màn hình khi agent chạy xong hoặc gặp lỗi",
                    ),
                    checked = notifPrefs.turnUpdates,
                    onCheckedChange = { checked ->
                        notifier.updatePrefs(notifPrefs.copy(turnUpdates = checked))
                        app.pushManager.sync()
                    },
                )
                SettingsToggleRow(
                    title = tr("Hide chat titles on lock screen", "Ẩn tiêu đề trên màn hình khóa"),
                    subtitle = tr(
                        "Show only host and agent status while locked",
                        "Chỉ hiện tên máy chủ và trạng thái agent khi khóa màn hình",
                    ),
                    checked = notifPrefs.hideTitlesOnLockScreen,
                    onCheckedChange = { checked ->
                        notifier.updatePrefs(notifPrefs.copy(hideTitlesOnLockScreen = checked))
                    },
                )
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                Row(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    OutlinedButton(
                        onClick = {
                            testNoticeKind = ""
                            notifier.sendTestInAppNotification()
                        },
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                    ) {
                        Text(tr("Test in-app", "Thử trong app"), maxLines = 2, overflow = TextOverflow.Ellipsis)
                    }
                    OutlinedButton(
                        onClick = {
                            val posted = notifier.sendTestSystemNotification()
                            testNoticeKind = if (posted) "sent" else "denied"
                        },
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                    ) {
                        Text(tr("Test pop-up", "Thử nổi màn hình"), maxLines = 2, overflow = TextOverflow.Ellipsis)
                    }
                }
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        tr(
                            "Heads-up pop-up uses Android’s High-importance channel.",
                            "Thông báo nổi dùng kênh ưu tiên cao của Android.",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                        modifier = Modifier.weight(1f),
                    )
                    TextButton(
                        onClick = ::openHeadsUpChannelSettings,
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(tr("Channel settings", "Cài đặt kênh"))
                    }
                }
                val testNotice = when (testNoticeKind) {
                    "sent" -> tr(
                        "Sent a heads-up alert. If it did not pop up on screen, enable Floating notifications in Channel settings.",
                        "Đã gửi thông báo nổi. Nếu chưa bật lên màn hình, hãy bật Thông báo nổi trong Cài đặt kênh.",
                    )
                    "denied" -> tr(
                        "Notification permission is off. Tap Enable notifications above first.",
                        "Chưa cấp quyền thông báo. Hãy bấm Bật thông báo ở trên trước.",
                    )
                    else -> ""
                }
                if (testNotice.isNotBlank()) {
                    Text(testNotice, style = MaterialTheme.typography.bodySmall, color = palette.accent)
                }
            }
        }

        // 3. Connection & Preview card
        Surface(
            color = palette.mantle,
            shape = RoundedCornerShape(16.dp),
            border = BorderStroke(0.5.dp, softHairline(palette)),
        ) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(
                    tr("Connection & Preview", "Kết nối & Xem trước"),
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                )
                SettingsToggleRow(
                    title = tr("Reconnect on open", "Tự kết nối lại khi mở app"),
                    subtitle = tr(
                        "Reconnect saved hosts when Modex returns to the foreground. Prompts and approvals are never resent automatically.",
                        "Tự nối lại các máy chủ đã lưu khi mở lại Modex. Tin nhắn và yêu cầu duyệt không bao giờ tự gửi lại.",
                    ),
                    checked = manager.reconnectOnOpen,
                    onCheckedChange = manager::reconnectOnOpen,
                )
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                SettingsToggleRow(
                    title = tr("Sleep idle connections in background", "Tự ngủ kết nối nền khi rảnh"),
                    subtitle = tr(
                        "Disconnect idle hosts after 3 minutes in the background to save battery; stays connected while agents are working and reconnects automatically when you return.",
                        "Tự ngắt máy chủ rảnh sau 3 phút chạy nền để tiết kiệm pin; vẫn giữ kết nối khi agent đang chạy và tự nối lại ngay khi bạn mở lại app.",
                    ),
                    checked = appPrefs.backgroundIdleSleep,
                    onCheckedChange = appPrefs::updateBackgroundIdleSleep,
                )
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                SettingsToggleRow(
                    title = tr("Auto-suggest Live Preview", "Tự gợi ý Live Preview"),
                    subtitle = tr(
                        "Show a 1-tap Open bar above the composer when a web dev server is detected in this workspace",
                        "Hiện thanh Mở nhanh phía trên ô nhập khi phát hiện web dev server trong workspace",
                    ),
                    checked = appPrefs.autoSuggestPreview,
                    onCheckedChange = appPrefs::updateAutoSuggestPreview,
                )
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                SettingsToggleRow(
                    title = tr("Send original media (HD)", "Gửi ảnh & video gốc (HD)"),
                    subtitle = tr(
                        "Upload full-resolution photos and videos instead of auto-compressing on your phone (up to 20 MiB images / 100 MiB files)",
                        "Tải nguyên bản ảnh và video thay vì tự nén trên điện thoại (tối đa 20 MiB ảnh / 100 MiB tệp)",
                    ),
                    checked = appPrefs.sendOriginalMedia,
                    onCheckedChange = appPrefs::updateSendOriginalMedia,
                )
            }
        }

        // 4. App update card
        LaunchedEffect(Unit) {
            app.appUpdater.checkForUpdates(force = false)
            app.appUpdater.refreshInstallPermission()
        }
        AppUpdateCard(
            state = app.appUpdater.state,
            onCheck = { app.appUpdater.checkForUpdates(force = true) },
            onDownload = { app.appUpdater.downloadAndVerifyUpdate() },
            onCancelDownload = { app.appUpdater.cancelDownload() },
            onInstall = { app.appUpdater.installDownloadedUpdate(context) },
            onOpenReleasePage = { app.appUpdater.openReleaseInBrowser(context) },
        )

        // 5. Privacy & About card
        Surface(
            color = palette.mantle,
            shape = RoundedCornerShape(16.dp),
            border = BorderStroke(0.5.dp, softHairline(palette)),
        ) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(
                    tr("Privacy", "Quyền riêng tư"),
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                )
                Text(
                    tr(
                        "Hosts, SSH keys and session state are encrypted on this device and excluded from backup. Removing a host does not delete files or conversations on the remote machine.",
                        "Thông tin máy chủ, khóa SSH và trạng thái phiên được mã hóa ngay trên máy và không sao lưu đám mây. Xóa máy chủ không xóa tệp hay cuộc trò chuyện trên máy tính từ xa.",
                    ),
                    color = palette.subtext,
                    style = MaterialTheme.typography.bodySmall,
                )
                val version = remember {
                    runCatching { context.packageManager.getPackageInfo(context.packageName, 0).versionName.orEmpty() }
                        .getOrDefault("")
                }
                Spacer(Modifier.size(4.dp))
                Text(
                    "Modex $version",
                    color = palette.subtext,
                    style = MaterialTheme.typography.labelMedium,
                )
            }
        }
    }
}

@Composable
private fun SettingsToggleRow(
    title: String,
    subtitle: String,
    checked: Boolean,
    onCheckedChange: (Boolean) -> Unit,
) {
    val palette = LocalModexPalette.current
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 48.dp)
            .clip(RoundedCornerShape(8.dp))
            .toggleable(value = checked, role = Role.Switch, onValueChange = onCheckedChange)
            .padding(vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f).padding(end = 12.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(title, style = MaterialTheme.typography.bodyMedium, color = palette.text)
            Text(subtitle, color = palette.subtext, style = MaterialTheme.typography.bodySmall)
        }
        Switch(
            checked = checked,
            onCheckedChange = null,
            colors = SwitchDefaults.colors(
                checkedThumbColor = palette.onAccent,
                checkedTrackColor = palette.accent,
                uncheckedThumbColor = palette.subtext,
                uncheckedTrackColor = controlTrackColor(palette),
                uncheckedBorderColor = softHairline(palette),
            ),
        )
    }
}

@Composable
private fun localizePushStatus(raw: String): String = when {
    raw.contains("Off · enable system notifications", ignoreCase = true) ->
        tr(raw, "Đang tắt · hãy bật thông báo hệ thống")
    raw.contains("Local SSH only", ignoreCase = true) ->
        tr(raw, "Chỉ qua SSH cục bộ (liên kết Modex Cloud để nhận thông báo chạy nền)")
    raw.contains("Auth error", ignoreCase = true) ->
        tr(raw, "Lỗi xác thực · đăng nhập lại hoặc cập nhật relay token")
    raw.contains("FCM push active", ignoreCase = true) ->
        tr(raw, "Đẩy thông báo FCM đang hoạt động")
    raw.contains("no FCM in build", ignoreCase = true) ->
        tr(raw, "Luồng đẩy Cloud đang hoạt động (bản build không có FCM)")
    raw.contains("server FCM disabled", ignoreCase = true) ->
        tr(raw, "Luồng đẩy Cloud đang hoạt động (máy chủ chưa bật FCM)")
    raw.contains("Connecting cloud stream", ignoreCase = true) ->
        tr(raw, "Đang kết nối luồng đẩy Cloud…")
    else -> raw
}
