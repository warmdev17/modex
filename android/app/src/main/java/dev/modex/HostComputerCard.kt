package dev.modex

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import org.json.JSONArray
import org.json.JSONObject

@Composable
internal fun HostComputerCard(
    connected: Boolean,
    supported: Boolean,
    state: ComputerUseUiState,
    onRefresh: () -> Unit,
    onUpdateConfig: (JSONObject) -> Unit,
    onOpenComputerView: () -> Unit,
    onPanicStop: (Boolean) -> Unit,
    modifier: Modifier = Modifier,
    onClearBrowserProfile: () -> Unit = {},
    onConnectBrowser: (String) -> Unit = {},
    onReloadBrowserExtension: () -> Unit = {},
    onRegisterMcp: (String, Boolean) -> Unit = { _, _ -> },
) {
    if (!supported) return
    val palette = LocalModexPalette.current
    val context = LocalContext.current
    val cardShape = RoundedCornerShape(16.dp)
    val refreshDesc = tr("Refresh Computer Use status", "Làm mới trạng thái Computer Use")

    LaunchedEffect(connected, supported) {
        if (connected && supported && !state.hasLoadedStatus && !state.loading) {
            onRefresh()
        }
    }

    ModexGlassCard(
        shape = cardShape,
        baseColor = palette.mantle,
        modifier = modifier.fillMaxWidth(),
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                ChatGlyph(
                    ChatIcon.Computer,
                    color = if (state.config.enabled) palette.accent else palette.subtext,
                    glyphSize = 18.dp,
                )
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        tr("Computer Use", "Computer Use"),
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        tr(
                            "Isolated Linux Xvfb virtual sandbox (off by default)",
                            "Sandbox ảo Xvfb biệt lập trên Linux (tắt mặc định)",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Box(modifier = Modifier.size(48.dp), contentAlignment = Alignment.Center) {
                    if (state.loading) {
                        CircularProgressIndicator(
                            modifier = Modifier.size(18.dp),
                            strokeWidth = 2.dp,
                            color = palette.accent,
                        )
                    } else {
                        IconButton(
                            onClick = onRefresh,
                            enabled = connected,
                            modifier = Modifier.semantics { contentDescription = refreshDesc },
                        ) {
                            ChatGlyph(ChatIcon.Refresh, color = palette.subtext, glyphSize = 18.dp)
                        }
                    }
                }
            }

            if (state.configWarning.isNotBlank()) {
                Text(
                    state.configWarning,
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

            HorizontalDivider(thickness = 0.5.dp, color = palette.hairline)

            SheetSwitchRow(
                title = tr("Enable Computer Use", "Bật Computer Use"),
                subtitle = tr(
                    "Never touches your real desktop or browser profile",
                    "Không bao giờ chạm vào màn hình hoặc trình duyệt thật",
                ),
                checked = state.config.enabled,
                enabled = connected && !state.busy && state.hasLoadedStatus,
                onCheckedChange = { enabled ->
                    onUpdateConfig(JSONObject().put("enabled", enabled))
                },
            )

            SheetSwitchRow(
                title = tr("Use i3 window manager", "Dùng window manager i3"),
                subtitle = tr(
                    "Lightweight tiling inside Xvfb when installed",
                    "Quản lý cửa sổ nhẹ bên trong Xvfb khi máy có sẵn i3",
                ),
                checked = state.config.useWindowManager,
                enabled = connected && !state.busy && state.hasLoadedStatus,
                onCheckedChange = { wm ->
                    onUpdateConfig(JSONObject().put("use_window_manager", wm))
                },
            )

            SheetSwitchRow(
                title = tr("Persistent browser profile", "Lưu profile trình duyệt nội bộ"),
                subtitle = tr(
                    "Keeps logins in a dedicated Modex profile (separate from your Chrome)",
                    "Giữ phiên đăng nhập trong profile riêng của Modex (tách biệt Chrome cá nhân)",
                ),
                checked = state.config.persistentBrowserProfile,
                enabled = connected && !state.busy && state.hasLoadedStatus,
                onCheckedChange = { persist ->
                    onUpdateConfig(JSONObject().put("persistent_browser_profile", persist))
                },
            )

            if (state.browser.profileExists) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.End,
                ) {
                    TextButton(
                        onClick = onClearBrowserProfile,
                        enabled = connected && !state.busy,
                    ) {
                        Text(tr("Clear saved profile", "Xóa profile đã lưu"), color = palette.danger, maxLines = 1)
                    }
                }
            }

            HorizontalDivider(thickness = 0.5.dp, color = palette.hairline)

            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Box(
                        modifier = Modifier
                            .size(8.dp)
                            .clip(CircleShape)
                            .background(if (state.browser.extensionConnected) palette.success else palette.warning),
                    )
                    Text(
                        tr("Connect browser", "Kết nối trình duyệt"),
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                        modifier = Modifier.weight(1f),
                    )
                    val copyExtDesc = tr("Copy extension path", "Sao chép đường dẫn extension")
                    IconButton(
                        onClick = {
                            val clip = state.browser.extensionPath.ifBlank { state.browser.extensionInstallCmd }
                            val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
                            cm?.setPrimaryClip(ClipData.newPlainText("modex-browser-ext", clip))
                        },
                        modifier = Modifier.size(48.dp).semantics { contentDescription = copyExtDesc },
                    ) {
                        ChatGlyph(ChatIcon.Copy, color = palette.accent, glyphSize = 16.dp)
                    }
                }
                if (state.browser.installedBrowsers.isNotEmpty()) {
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        state.browser.installedBrowsers.forEach { br ->
                            val sub = when {
                                br.connected -> tr(
                                    "Connected · ${br.tabCount} tabs",
                                    "Đã kết nối · ${br.tabCount} tab",
                                )
                                br.manifestInstalled -> tr(
                                    "Manifest ready · load unpacked",
                                    "Manifest sẵn sàng · tải unpacked",
                                )
                                else -> tr("Tap Connect to register", "Bấm Kết nối để đăng ký")
                            }
                            Row(
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                BrowserBrandLogo(br.id, size = 20.dp)
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        br.name,
                                        style = MaterialTheme.typography.bodySmall,
                                        fontWeight = FontWeight.SemiBold,
                                        color = palette.text,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    Text(
                                        sub,
                                        style = MaterialTheme.typography.labelSmall,
                                        color = if (br.connected) palette.accent else palette.subtext,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                FilledTonalButton(
                                    onClick = { onConnectBrowser(br.id) },
                                    enabled = connected && !state.busy,
                                    shape = CircleShape,
                                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 0.dp),
                                    modifier = Modifier.heightIn(min = 48.dp),
                                ) {
                                    Text(
                                        if (br.connected || br.manifestInstalled) tr("Open", "Mở")
                                        else tr("Connect", "Kết nối"),
                                        maxLines = 1,
                                    )
                                }
                            }
                        }
                    }
                } else {
                    Text(
                        if (state.browser.extensionConnected) tr("Connected · ${state.browser.tabs.count { it.source == "extension" }} tabs", "Đã kết nối · ${state.browser.tabs.count { it.source == "extension" }} tab")
                        else state.browser.extensionInstallCmd,
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = if (state.browser.extensionConnected) FontFamily.Default else FontFamily.Monospace,
                        color = palette.subtext,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (state.browserConnectNotice.isNotBlank()) {
                    Text(
                        state.browserConnectNotice,
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.accent,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (state.browser.extensionVersionMismatch) {
                    Text(
                        tr(
                            "Extension v${state.browser.extensionVersion} is outdated (host expects v${state.browser.expectedExtensionVersion}) — reload in chrome://extensions.",
                            "Extension v${state.browser.extensionVersion} đã cũ (host cần v${state.browser.expectedExtensionVersion}) — bấm Reload trong chrome://extensions.",
                        ),
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.warning,
                    )
                }
                if (state.browser.extensionConnected) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.End,
                    ) {
                        FilledTonalButton(
                            onClick = onReloadBrowserExtension,
                            enabled = connected && !state.busy,
                            shape = CircleShape,
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 0.dp),
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(tr("Reload extension", "Tải lại extension"), maxLines = 1)
                        }
                    }
                }
            }

            HorizontalDivider(thickness = 0.5.dp, color = palette.hairline)

            var denyDraft by remember(state.config.domainDenylist) {
                mutableStateOf(state.config.domainDenylist.joinToString(", "))
            }
            var allowDraft by remember(state.config.domainAllowlist) {
                mutableStateOf(state.config.domainAllowlist.joinToString(", "))
            }
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                SheetSwitchRow(
                    title = tr("Auto-Takeover on sensitive actions", "Tự nhường quyền ở thao tác nhạy cảm"),
                    subtitle = tr(
                        "Pauses and alerts you on password, OTP, card, payment, or delete actions",
                        "Tự dừng và báo bạn khi gặp ô mật khẩu, OTP, thẻ, thanh toán hoặc xóa",
                    ),
                    checked = state.config.autoTakeoverSensitive,
                    enabled = connected && !state.busy && state.hasLoadedStatus,
                    onCheckedChange = { auto ->
                        onUpdateConfig(JSONObject().put("auto_takeover_sensitive", auto))
                    },
                )
                val closeActionMode = normalizeExtensionTabCloseAction(state.config.extensionTabCloseAction)
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(
                        tr("Chrome tab × button", "Nút × trên tab Chrome"),
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                    )
                    Text(
                        tr("Internal browser tabs always close", "Tab trình duyệt nội bộ luôn đóng hẳn"),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                    ModexSegmentedControl(
                        options = listOf(
                            "detach" to tr("Stop sharing", "Ngắt chia sẻ"),
                            "close" to tr("Close tab", "Đóng tab"),
                        ),
                        selected = closeActionMode,
                        enabled = connected && !state.busy && state.hasLoadedStatus,
                        onSelect = { mode ->
                            if (mode != closeActionMode) {
                                onUpdateConfig(JSONObject().put("extension_tab_close_action", mode))
                            }
                        },
                    )
                }
                Text(
                    tr("Zero-Trust Domain Guard", "Bộ lọc tên miền Zero-Trust"),
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                )
                ModexTextField(
                    value = denyDraft,
                    onValueChange = { denyDraft = it },
                    label = tr("Blocked domains (comma-separated)", "Tên miền chặn (cách dấu phẩy)"),
                    placeholder = "*.bank.com, vault.bitwarden.com",
                    singleLine = true,
                    enabled = connected && !state.busy && state.hasLoadedStatus,
                    modifier = Modifier.fillMaxWidth(),
                )
                ModexTextField(
                    value = allowDraft,
                    onValueChange = { allowDraft = it },
                    label = tr("Allowed domains (optional)", "Tên miền cho phép (tùy chọn)"),
                    placeholder = "localhost, github.com",
                    singleLine = true,
                    enabled = connected && !state.busy && state.hasLoadedStatus,
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.End,
                ) {
                    FilledTonalButton(
                        onClick = {
                            val denyArr = JSONArray().apply {
                                denyDraft.split(',', '\n', ';').map { it.trim() }.filter { it.isNotEmpty() }.forEach(::put)
                            }
                            val allowArr = JSONArray().apply {
                                allowDraft.split(',', '\n', ';').map { it.trim() }.filter { it.isNotEmpty() }.forEach(::put)
                            }
                            onUpdateConfig(
                                JSONObject()
                                    .put("domain_denylist", denyArr)
                                    .put("domain_allowlist", allowArr),
                            )
                        },
                        enabled = connected && !state.busy && state.hasLoadedStatus,
                        shape = CircleShape,
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(tr("Save domain policy", "Lưu bộ lọc tên miền"), maxLines = 1)
                    }
                }
            }

            if (state.mcpAgents.isNotEmpty() || state.mcpCommand.isNotBlank()) {
                val installedAgents = state.mcpAgents.filter { it.installed }
                val readyCount = state.mcpAgents.count { it.registered && !it.needsUpdate && !it.disabled }
                val hasPending = installedAgents.any { !it.registered || it.needsUpdate || it.disabled }
                HorizontalDivider(thickness = 0.5.dp, color = palette.hairline)
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Row(
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Box(
                            modifier = Modifier
                                .size(8.dp)
                                .clip(CircleShape)
                                .background(if (readyCount > 0) palette.success else palette.warning),
                        )
                        Column(modifier = Modifier.weight(1f)) {
                            Text(
                                tr("Connect AI agents (MCP)", "Kết nối AI agent (MCP)"),
                                style = MaterialTheme.typography.labelMedium,
                                fontWeight = FontWeight.SemiBold,
                                color = palette.text,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Text(
                                if (installedAgents.isNotEmpty()) {
                                    tr(
                                        "$readyCount/${installedAgents.size} ready · applies to new sessions",
                                        "$readyCount/${installedAgents.size} sẵn sàng · áp dụng cho phiên mới",
                                    )
                                } else {
                                    tr("Applies to new sessions", "Áp dụng cho phiên mới")
                                },
                                style = MaterialTheme.typography.labelSmall,
                                color = palette.subtext,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        if (hasPending) {
                            TextButton(
                                onClick = { onRegisterMcp("all", true) },
                                enabled = connected && !state.busy,
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text(tr("Register all", "Đăng ký tất cả"), maxLines = 1)
                            }
                        }
                    }

                    if (state.mcpAgents.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            state.mcpAgents.forEach { ag ->
                                val statusText = when {
                                    ag.error.isNotBlank() -> ag.error
                                    ag.needsUpdate -> tr("Path outdated", "Đường dẫn cũ")
                                    ag.registered -> tr("Registered", "Đã đăng ký")
                                    ag.disabled -> tr("Disabled", "Đang tắt")
                                    ag.installed -> tr("Not connected", "Chưa kết nối")
                                    else -> tr("Not installed", "Chưa cài")
                                }
                                val subtitle = if (ag.configPath.isNotBlank()) "$statusText · ${ag.configPath}" else statusText
                                val nextEnabled = !ag.registered || ag.needsUpdate || ag.disabled
                                val actionLabel = when {
                                    ag.needsUpdate -> tr("Update", "Cập nhật")
                                    ag.disabled -> tr("Enable", "Bật lại")
                                    ag.registered -> tr("Remove", "Gỡ")
                                    else -> tr("Connect", "Kết nối")
                                }
                                val subColor = when {
                                    ag.error.isNotBlank() -> palette.danger
                                    ag.needsUpdate -> palette.warning
                                    ag.registered -> palette.accent
                                    else -> palette.subtext
                                }
                                Row(
                                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    AgentLogo(ag.agent, size = 20.dp)
                                    Column(modifier = Modifier.weight(1f)) {
                                        Text(
                                            ag.label,
                                            style = MaterialTheme.typography.bodySmall,
                                            fontWeight = FontWeight.SemiBold,
                                            color = palette.text,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                        Text(
                                            subtitle,
                                            style = MaterialTheme.typography.labelSmall,
                                            color = subColor,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                    if (nextEnabled) {
                                        FilledTonalButton(
                                            onClick = { onRegisterMcp(ag.agent, true) },
                                            enabled = connected && !state.busy && ag.installed,
                                            shape = CircleShape,
                                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 0.dp),
                                            modifier = Modifier.heightIn(min = 48.dp),
                                        ) {
                                            Text(actionLabel, maxLines = 1)
                                        }
                                    } else {
                                        TextButton(
                                            onClick = { onRegisterMcp(ag.agent, false) },
                                            enabled = connected && !state.busy,
                                            modifier = Modifier.heightIn(min = 48.dp),
                                        ) {
                                            Text(actionLabel, color = palette.subtext, maxLines = 1)
                                        }
                                    }
                                }
                            }
                        }
                    }

                    if (state.mcpRegisterNotice.isNotBlank()) {
                        Text(
                            state.mcpRegisterNotice,
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.accent,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }

                    if (state.mcpCommand.isNotBlank()) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                state.mcpCommand,
                                style = MaterialTheme.typography.labelSmall,
                                fontFamily = FontFamily.Monospace,
                                color = palette.subtext,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                            val copyDesc = tr("Copy MCP command", "Sao chép lệnh MCP")
                            IconButton(
                                onClick = {
                                    val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
                                    cm?.setPrimaryClip(ClipData.newPlainText("modex-computer-mcp", state.mcpCommand))
                                },
                                modifier = Modifier.size(48.dp).semantics { contentDescription = copyDesc },
                            ) {
                                ChatGlyph(ChatIcon.Copy, color = palette.accent, glyphSize = 16.dp)
                            }
                        }
                    }
                }
            }

            if (state.diagnostics.tools.isNotEmpty()) {
                HorizontalDivider(thickness = 0.5.dp, color = palette.hairline)
                Text(
                    tr("Tool diagnostics", "Chẩn đoán công cụ"),
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.subtext,
                )
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    state.diagnostics.tools.forEach { tool ->
                        val dotColor = when {
                            tool.available -> palette.success
                            tool.required -> palette.danger
                            else -> palette.warning
                        }
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(7.dp)
                                    .clip(CircleShape)
                                    .background(dotColor),
                            )
                            Text(
                                tool.name,
                                style = MaterialTheme.typography.bodySmall,
                                fontWeight = FontWeight.Medium,
                                color = palette.text,
                                modifier = Modifier.weight(0.35f),
                                maxLines = 1,
                            )
                            Text(
                                if (tool.available) tool.path.ifBlank { tr("Ready", "Sẵn sàng") }
                                else tool.installHint.ifBlank { tr("Missing", "Thiếu") },
                                style = MaterialTheme.typography.labelSmall,
                                color = palette.subtext,
                                fontFamily = if (tool.available) FontFamily.Monospace else FontFamily.Default,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(0.65f),
                            )
                        }
                    }
                }
            }

            val sess = state.session
            if (sess != null && sess.isLive) {
                HorizontalDivider(thickness = 0.5.dp, color = palette.hairline)
                Row(
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        "${sess.display.ifBlank { "sandbox" }} · ${sess.state}",
                        style = MaterialTheme.typography.labelMedium,
                        color = if (sess.isTakeover) palette.warning else palette.accent,
                        modifier = Modifier.weight(1f),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    TextButton(onClick = onOpenComputerView) {
                        Text(tr("Open", "Mở"), maxLines = 1)
                    }
                    TextButton(
                        onClick = { onPanicStop(true) },
                        enabled = !state.busy,
                    ) {
                        Text(tr("Stop", "Dừng"), color = palette.danger, maxLines = 1)
                    }
                }
            }
        }
    }
}
