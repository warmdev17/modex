package dev.modex

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.os.Build
import android.provider.Settings
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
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
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBars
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
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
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
    onReplayOnboarding: () -> Unit = {},
    onBack: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val navBarBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    ModexLiquidGlassScaffold(
        modifier = Modifier
            // Block sibling hit-testing into HostWorkspace without consuming child Main-pass scroll/tap events.
            .pointerInput(Unit) {
                awaitPointerEventScope {
                    while (true) {
                        awaitPointerEvent(PointerEventPass.Final)
                    }
                }
            }
            .semantics { contentDescription = "App settings screen" },
        defaultTopClearance = 88.dp,
        topBar = {
            ModexGlassTopBar(applyStatusBarPadding = true, applyHorizontalCutoutPadding = true, showDivider = !glassy) {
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
            }
        },
    ) { scaffoldPadding ->
        Box(
            Modifier
                .fillMaxSize()
                .modexSymmetricCutoutHorizontalPadding(16.dp),
        ) {
            SettingsContent(
                notificationAllowed = notificationAllowed,
                notificationEnabled = notificationEnabled,
                notificationRequested = notificationRequested,
                connectedHosts = connectedHosts,
                onRequestNotificationPermission = onRequestNotificationPermission,
                onOpenNotificationSettings = onOpenNotificationSettings,
                onReplayOnboarding = onReplayOnboarding,
                contentPadding = PaddingValues(
                    top = scaffoldPadding.calculateTopPadding() + 10.dp,
                    bottom = navBarBottom + 20.dp,
                ),
            )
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
    onReplayOnboarding: () -> Unit = {},
    contentPadding: PaddingValues = PaddingValues(0.dp),
) {
    val context = LocalContext.current
    val app = context.applicationContext as ModexApplication
    val manager = app.connections
    val appPrefs = app.appPrefs
    val notifier = app.notifier
    val notifPrefs = notifier.prefs
    val pushStatus = app.pushManager.pushStatus
    val palette = LocalModexPalette.current
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val enhanced = LocalModexEnhancedEffects.current
    val cardBase = if (glassy && palette.isDark) palette.surface else palette.mantle
    val scope = rememberCoroutineScope()
    var snippetsSheetOpen by remember { mutableStateOf(false) }

    val soundPicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        scope.launch {
            val prepared = withContext(Dispatchers.IO) { notifier.prepareCustomSound(uri) }
            val result = prepared.mapCatching { notifier.commitCustomSound(it).getOrThrow() }
            result.onSuccess { name ->
                Toast.makeText(
                    context,
                    trNow("Using $name", "Đang dùng $name", ModexI18n.current()),
                    Toast.LENGTH_SHORT,
                ).show()
                notifier.previewAlertSound()
            }.onFailure { err ->
                Toast.makeText(
                    context,
                    err.message?.takeIf { it.isNotBlank() }
                        ?: trNow("Could not load selected audio", "Không tải được file âm thanh", ModexI18n.current()),
                    Toast.LENGTH_LONG,
                ).show()
            }
        }
    }

    fun openHeadsUpChannelSettings() {
        notifier.ensureChannels()
        val intent = Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS).apply {
            putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)
            putExtra(Settings.EXTRA_CHANNEL_ID, notifier.activeTurnChannelId())
        }
        runCatching { context.startActivity(intent) }.onFailure { onOpenNotificationSettings() }
    }

    Column(
        Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(
                top = contentPadding.calculateTopPadding(),
                bottom = contentPadding.calculateBottomPadding() + 20.dp,
            ),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        // 0. Connected Host section (Host-scoped Agents & Orchestrator)
        ModexGlassCard(
            shape = RoundedCornerShape(16.dp),
            baseColor = cardBase,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(16.dp)).padding(vertical = 8.dp)) {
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
                                .background(if (rowPressed && item.supported) pressedContainerColor(cardBase, palette) else Color.Transparent)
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
        ModexGlassCard(
            shape = RoundedCornerShape(16.dp),
            baseColor = cardBase,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(
                    tr("Language", "Ngôn ngữ"),
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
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
        val customAccentHex = normalizeCustomAccentHex(appPrefs.accentId)
        val activeAccentLabel = if (customAccentHex != null) {
            customAccentHex
        } else {
            val activeAccent = accentPresetById(appPrefs.accentId)
            trNow(activeAccent.nameEn, activeAccent.nameVi, lang)
        }
        ModexGlassCard(
            shape = RoundedCornerShape(16.dp),
            baseColor = cardBase,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(Modifier.fillMaxWidth().padding(top = 16.dp, bottom = 8.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 26.dp).padding(horizontal = 16.dp),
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
                        val badgeFill = if (glassy) {
                            modexLiquidGlassSecondaryFill(palette, enhanced)
                        } else {
                            controlTrackColor(palette)
                        }
                        Surface(
                            color = badgeFill,
                            shape = CircleShape,
                            border = null,
                            modifier = Modifier.heightIn(min = 24.dp),
                        ) {
                            Box(
                                contentAlignment = Alignment.Center,
                                modifier = Modifier
                                    .modexGlassSheen(CircleShape, palette, strong = false)
                                    .padding(horizontal = 10.dp, vertical = 3.dp),
                            ) {
                                Text(
                                    activeAccentLabel,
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
                        ThemeMode.SYSTEM to tr("System", "Theo máy"),
                        ThemeMode.DARK to tr("Dark", "Tối"),
                        ThemeMode.LIGHT to tr("Light", "Sáng"),
                    ),
                    selected = appPrefs.themeMode,
                    onSelect = appPrefs::updateThemeMode,
                    modifier = Modifier.padding(horizontal = 16.dp),
                )
                if (appPrefs.themeMode == ThemeMode.SYSTEM) {
                    Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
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
                    val themeSummaryLabel = "${trNow(activeTheme.nameEn, activeTheme.nameVi, lang)} · $activeAccentLabel"
                    ModexPickerButton(
                        text = themeSummaryLabel,
                        leading = { ThemeFourDotSwatch(spec = activeTheme, accentId = appPrefs.accentId) },
                        containerColor = cardControlSurfaceColor(palette),
                        onClick = {
                            themePickerSlot = if (appPrefs.themeMode == ThemeMode.DARK) ThemeEditSlot.DARK else ThemeEditSlot.LIGHT
                        },
                        modifier = Modifier.padding(horizontal = 16.dp),
                    )
                }
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                Column(
                    Modifier.fillMaxWidth().padding(horizontal = 16.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        tr("UI style", "Phong cách giao diện"),
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                    )
                    ModexSegmentedControl(
                        options = listOf(
                            UI_STYLE_GLASSY to tr("Glassy", "Kính mờ"),
                            UI_STYLE_BASIC to tr("Basic", "Cơ bản"),
                        ),
                        selected = appPrefs.uiStyle,
                        onSelect = appPrefs::updateUiStyle,
                    )
                }
                Box(Modifier.fillMaxWidth().padding(horizontal = 2.dp)) {
                    SheetSwitchRow(
                        title = tr("Enhanced effects", "Hiệu ứng nâng cao"),
                        subtitle = tr(
                            "Frosted rims and top specular highlights in Glassy mode",
                            "Viền kính mờ và ánh sáng cạnh trên khi bật Kính mờ",
                        ),
                        checked = appPrefs.enhancedEffects,
                        enabled = appPrefs.uiStyle == UI_STYLE_GLASSY,
                        onCheckedChange = appPrefs::updateEnhancedEffects,
                    )
                }
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                val isGlassyStyle = appPrefs.uiStyle == UI_STYLE_GLASSY
                Column(
                    Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            tr("Backdrop wash", "Nền loang"),
                            style = MaterialTheme.typography.labelMedium,
                            fontWeight = FontWeight.SemiBold,
                            color = if (isGlassyStyle) palette.text else palette.subtext,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        if (!isGlassyStyle) {
                            Text(
                                tr("Glassy UI style only.", "Chỉ dùng cho Kính mờ."),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    ModexSegmentedControl(
                        options = listOf(
                            BACKDROP_INTENSITY_OFF to tr("Off", "Tắt"),
                            BACKDROP_INTENSITY_SUBTLE to tr("Subtle", "Tinh tế"),
                            BACKDROP_INTENSITY_VIVID to tr("Vivid", "Sống động"),
                        ),
                        selected = appPrefs.backdropIntensity,
                        enabled = isGlassyStyle,
                        compact = true,
                        onSelect = appPrefs::updateBackdropIntensity,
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

        // 1c. Chat display toggle (single clean Antigravity Remote experience; header usage off by default)
        ModexGlassCard(
            shape = RoundedCornerShape(16.dp),
            baseColor = cardBase,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                SettingsToggleRow(
                    title = tr("Show usage in chat header", "Hiện hạn mức trên tiêu đề chat"),
                    subtitle = tr(
                        "Display Context · 5h · 7d above chat. Always available in the right drawer.",
                        "Hiện Context · 5h · 7d trên thanh tiêu đề. Luôn xem được trong ngăn phải.",
                    ),
                    checked = appPrefs.showHeaderUsage,
                    onCheckedChange = appPrefs::updateShowHeaderUsage,
                )
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                SettingsToggleRow(
                    title = tr("Auto-expand turn activity", "Tự mở chi tiết hoạt động lượt chạy"),
                    subtitle = tr(
                        "Automatically open the focused, single, or running step when viewing Turn activity.",
                        "Tự động mở bước đang chọn, bước duy nhất hoặc bước đang chạy khi xem chi tiết lượt chạy.",
                    ),
                    checked = appPrefs.autoExpandTurnActivity,
                    onCheckedChange = appPrefs::updateAutoExpandTurnActivity,
                )
            }
        }

        // 2. Notifications card (Heads-up + In-App Banners + collapsible diagnostics)
        var showNotifDiagnostics by rememberSaveable { mutableStateOf(false) }
        ModexGlassCard(
            shape = RoundedCornerShape(16.dp),
            baseColor = cardBase,
            modifier = Modifier.fillMaxWidth(),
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
                        "Slide a banner when another session updates",
                        "Hiện thanh trượt khi phiên khác có cập nhật",
                    ),
                    checked = notifPrefs.inAppBanners,
                    onCheckedChange = { checked ->
                        notifier.updatePrefs(notifPrefs.copy(inAppBanners = checked))
                    },
                )
                SettingsToggleRow(
                    title = tr("Notification & chat sound", "Âm thanh thông báo & chat"),
                    subtitle = tr(
                        "Play your custom sound or Modex chime for alerts and active chat completion",
                        "Phát âm báo tùy chỉnh hoặc tiếng Modex khi có thông báo hoặc hoàn tất lượt chat",
                    ),
                    checked = notifPrefs.sound,
                    onCheckedChange = { checked ->
                        notifier.updatePrefs(notifPrefs.copy(sound = checked))
                    },
                )
                Column(
                    Modifier
                        .fillMaxWidth()
                        .padding(vertical = 6.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                tr("Alert sound", "Âm báo"),
                                style = MaterialTheme.typography.bodyMedium,
                                color = palette.text,
                            )
                            Text(
                                if (notifPrefs.customSoundName.isNotBlank()) {
                                    tr("Custom · ${notifPrefs.customSoundName}", "Tùy chỉnh · ${notifPrefs.customSoundName}")
                                } else {
                                    tr("Modex default", "Mặc định Modex")
                                },
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    Row(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        OutlinedButton(
                            onClick = { notifier.previewAlertSound() },
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            ChatGlyph(ChatIcon.Volume, glyphSize = 15.dp)
                            Spacer(Modifier.size(6.dp))
                            Text(tr("Preview", "Nghe thử"), maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        OutlinedButton(
                            onClick = {
                                runCatching { soundPicker.launch(arrayOf("audio/*")) }
                                    .onFailure {
                                        Toast.makeText(
                                            context,
                                            trNow("No audio picker available", "Không mở được trình chọn file", ModexI18n.current()),
                                            Toast.LENGTH_SHORT,
                                        ).show()
                                    }
                            },
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(tr("Choose…", "Chọn file…"), maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        if (notifPrefs.customSoundPath.isNotBlank()) {
                            TextButton(
                                onClick = {
                                    notifier.resetCustomSound()
                                    Toast.makeText(
                                        context,
                                        trNow("Reset to Modex default", "Đã đặt lại về mặc định Modex", ModexI18n.current()),
                                        Toast.LENGTH_SHORT,
                                    ).show()
                                },
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text(tr("Reset", "Đặt lại"), maxLines = 1)
                            }
                        }
                    }
                }
                SettingsToggleRow(
                    title = tr("Action required", "Cần phản hồi"),
                    subtitle = tr(
                        "Approvals and questions waiting on you",
                        "Yêu cầu duyệt lệnh và câu hỏi chờ bạn",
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
                        "When an agent finishes or fails a run",
                        "Khi agent chạy xong hoặc gặp lỗi",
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
                        "Show only host and status while locked",
                        "Chỉ hiện máy chủ và trạng thái khi khóa",
                    ),
                    checked = notifPrefs.hideTitlesOnLockScreen,
                    onCheckedChange = { checked ->
                        notifier.updatePrefs(notifPrefs.copy(hideTitlesOnLockScreen = checked))
                    },
                )
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                val diagnosticsInteraction = remember { MutableInteractionSource() }
                val diagnosticsPressed by diagnosticsInteraction.collectModexPressedAsState(true)
                Row(
                    Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(RoundedCornerShape(8.dp))
                        .clickable(
                            interactionSource = diagnosticsInteraction,
                            indication = null,
                            role = Role.Button,
                        ) { showNotifDiagnostics = !showNotifDiagnostics }
                        .alpha(if (diagnosticsPressed) 0.52f else 1f),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        tr("Test & channel settings", "Thử thông báo & cài đặt kênh"),
                        style = MaterialTheme.typography.labelLarge,
                        color = palette.subtext,
                        modifier = Modifier.weight(1f),
                    )
                    ChatGlyph(
                        if (showNotifDiagnostics) ChatIcon.ChevronDown else ChatIcon.ChevronRight,
                        color = palette.subtext,
                        glyphSize = 16.dp,
                    )
                }
                if (showNotifDiagnostics) {
                    Row(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        OutlinedButton(
                            onClick = { notifier.sendTestInAppNotification() },
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                            modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                        ) {
                            Text(tr("Test in-app", "Thử trong app"), maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        OutlinedButton(
                            onClick = {
                                val posted = notifier.sendTestSystemNotification()
                                val msg = if (posted) {
                                    trNow(
                                        "Sent a heads-up alert. Enable Floating notifications in Channel settings if hidden.",
                                        "Đã gửi thông báo nổi. Bật Thông báo nổi trong Cài đặt kênh nếu chưa hiện.",
                                        ModexI18n.current(),
                                    )
                                } else {
                                    trNow(
                                        "Notification permission is off. Tap Enable notifications above first.",
                                        "Chưa cấp quyền thông báo. Hãy bấm Bật thông báo ở trên trước.",
                                        ModexI18n.current(),
                                    )
                                }
                                Toast.makeText(context, msg, Toast.LENGTH_LONG).show()
                            },
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                            modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                        ) {
                            Text(tr("Test pop-up", "Thử nổi màn hình"), maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                    }
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(
                            tr(
                                "Uses Android’s High-importance channel.",
                                "Dùng kênh ưu tiên cao của Android.",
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
                }
            }
        }

        // 3. Connection & Preview card
        ModexGlassCard(
            shape = RoundedCornerShape(16.dp),
            baseColor = cardBase,
            modifier = Modifier.fillMaxWidth(),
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
                        "Reconnect saved hosts on foreground; never resends prompts.",
                        "Tự nối lại khi mở app; không bao giờ gửi lại tin nhắn.",
                    ),
                    checked = manager.reconnectOnOpen,
                    onCheckedChange = manager::reconnectOnOpen,
                )
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                SettingsToggleRow(
                    title = tr("Sleep idle connections in background", "Tự ngủ kết nối nền khi rảnh"),
                    subtitle = tr(
                        "Pause idle hosts after 3 min in background to save battery.",
                        "Ngắt máy chủ rảnh sau 3 phút chạy nền để tiết kiệm pin.",
                    ),
                    checked = appPrefs.backgroundIdleSleep,
                    onCheckedChange = appPrefs::updateBackgroundIdleSleep,
                )
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                SettingsToggleRow(
                    title = tr("Auto-suggest Live Preview", "Tự gợi ý Live Preview"),
                    subtitle = tr(
                        "Quick-open detected web dev servers above the composer.",
                        "Gợi ý mở nhanh web dev server phát hiện trong workspace.",
                    ),
                    checked = appPrefs.autoSuggestPreview,
                    onCheckedChange = appPrefs::updateAutoSuggestPreview,
                )
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                SettingsToggleRow(
                    title = tr("Send original media (HD)", "Gửi ảnh & video gốc (HD)"),
                    subtitle = tr(
                        "Skip auto-compression (up to 20 MiB images / 100 MiB files).",
                        "Giữ nguyên chất lượng gốc (20 MiB ảnh / 100 MiB tệp).",
                    ),
                    checked = appPrefs.sendOriginalMedia,
                    onCheckedChange = appPrefs::updateSendOriginalMedia,
                )
            }
        }

        // 3b. Prompt snippets card
        ModexGlassCard(
            shape = RoundedCornerShape(16.dp),
            baseColor = cardBase,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(
                            tr("Prompt snippets", "Mẫu prompt"),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                        )
                        Text(
                            tr(
                                "${app.promptSnippets.snippets.size} saved on this device",
                                "Đã lưu ${app.promptSnippets.snippets.size} mẫu trên thiết bị này",
                            ),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                    }
                    OutlinedButton(
                        onClick = { snippetsSheetOpen = true },
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(tr("Manage", "Quản lý"))
                    }
                }
            }
        }
        if (snippetsSheetOpen) {
            PromptSnippetsSheet(
                snippets = app.promptSnippets.snippets,
                onCopy = { item ->
                    val clip = context.getSystemService(android.content.ClipboardManager::class.java)
                    clip?.setPrimaryClip(android.content.ClipData.newPlainText(item.name, item.body))
                    Toast.makeText(
                        context,
                        trNow("Copied /${item.name}", "Đã sao chép /${item.name}", ModexI18n.current()),
                        Toast.LENGTH_SHORT,
                    ).show()
                    snippetsSheetOpen = false
                },
                onSave = { name, title, body, tags -> app.promptSnippets.upsert(name, title, body, tags) },
                onDelete = { name -> app.promptSnippets.delete(name) },
                onTogglePin = { name -> app.promptSnippets.togglePin(name) },
                onMove = { name, delta -> app.promptSnippets.move(name, delta) },
                onDismiss = { snippetsSheetOpen = false },
            )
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
        ModexGlassCard(
            shape = RoundedCornerShape(16.dp),
            baseColor = cardBase,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(Modifier.fillMaxWidth().padding(top = 16.dp, bottom = 8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(
                    tr("Privacy", "Quyền riêng tư"),
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                    modifier = Modifier.padding(horizontal = 16.dp),
                )
                Text(
                    tr(
                        "Hosts, SSH keys and session state are encrypted on this device and excluded from backup. Removing a host does not delete files or conversations on the remote machine.",
                        "Thông tin máy chủ, khóa SSH và trạng thái phiên được mã hóa ngay trên máy và không sao lưu đám mây. Xóa máy chủ không xóa tệp hay cuộc trò chuyện trên máy tính từ xa.",
                    ),
                    color = palette.subtext,
                    style = MaterialTheme.typography.bodySmall,
                    modifier = Modifier.padding(horizontal = 16.dp),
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
                    modifier = Modifier.padding(horizontal = 16.dp, vertical = 4.dp),
                )
                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                Box(Modifier.fillMaxWidth().padding(horizontal = 2.dp)) {
                    SheetActionRow(
                        icon = ChatIcon.Refresh,
                        title = tr("Replay welcome guide", "Xem lại hướng dẫn chào mừng"),
                        subtitle = tr(
                            "Revisit style, goals, and starter setup",
                            "Xem lại phong cách, mục tiêu và thiết lập ban đầu",
                        ),
                        showChevron = true,
                        onClick = onReplayOnboarding,
                    )
                }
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
    val interaction = remember { MutableInteractionSource() }
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 48.dp)
            .clip(RoundedCornerShape(8.dp))
            .toggleable(
                value = checked,
                role = Role.Switch,
                interactionSource = interaction,
                indication = null,
                onValueChange = onCheckedChange,
            )
            .padding(vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f).padding(end = 12.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(title, style = MaterialTheme.typography.bodyMedium, color = palette.text)
            Text(subtitle, color = palette.subtext, style = MaterialTheme.typography.bodySmall)
        }
        ModexSwitch(
            checked = checked,
            onCheckedChange = null,
            interactionSource = interaction,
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
