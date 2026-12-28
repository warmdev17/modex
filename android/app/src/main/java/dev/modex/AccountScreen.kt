package dev.modex

import android.content.Intent
import androidx.core.net.toUri
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun AccountScreen(
    session: CloudSession?,
    providers: CloudAuthProviders,
    defaultServerUrl: String,
    loading: Boolean,
    syncing: Boolean,
    error: String,
    onLoadProviders: (String) -> Unit,
    onSignIn: (serverUrl: String, email: String, password: String) -> Unit,
    onRegister: (serverUrl: String, email: String, password: String, displayName: String) -> Unit,
    onPrepareOAuth: (serverUrl: String) -> String?,
    onRefresh: () -> Unit,
    onSignOut: () -> Unit,
    sshKeys: List<CloudSshKeyInfo> = emptyList(),
    revokingKeys: Boolean = false,
    onRevokeKey: (String) -> Unit = {},
    onRevokeOtherKeys: () -> Unit = {},
    networkStatus: DeviceNetworkStatus = DeviceNetworkStatus.ONLINE,
    contentPadding: PaddingValues = PaddingValues(0.dp),
) {
    val hasInternet = networkStatus.hasValidatedInternet
    val context = LocalContext.current
    val palette = LocalModexPalette.current
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val enhanced = LocalModexEnhancedEffects.current
    val cardBase = if (glassy && palette.isDark) palette.surface else palette.mantle
    val iconTileBase = if (glassy) (if (palette.isDark) palette.mantle else palette.base) else palette.surface
    val imeBottom = WindowInsets.ime.asPaddingValues().calculateBottomPadding()
    val effectiveBottomPadding = maxOf(contentPadding.calculateBottomPadding(), imeBottom) + 24.dp
    if (session == null) {
        var creating by rememberSaveable { mutableStateOf(false) }
        var email by rememberSaveable { mutableStateOf("") }
        var password by rememberSaveable { mutableStateOf("") }
        var displayName by rememberSaveable { mutableStateOf("") }
        var serverUrl by rememberSaveable { mutableStateOf(defaultServerUrl) }
        var showServer by rememberSaveable { mutableStateOf(defaultServerUrl.isBlank()) }

        LaunchedEffect(serverUrl) {
            if (validCloudServerUrl(serverUrl)) onLoadProviders(serverUrl)
        }
        LaunchedEffect(providers.password, providers.passwordRegistration) {
            if (!providers.password || !providers.passwordRegistration) creating = false
        }

        Box(Modifier.fillMaxSize()) {
            Column(
                Modifier
                    .fillMaxSize()
                    .verticalScroll(rememberScrollState())
                    .modexSymmetricCutoutHorizontalPadding(16.dp)
                    .padding(top = contentPadding.calculateTopPadding(), bottom = effectiveBottomPadding),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                ModexGlassCard(
                shape = RoundedCornerShape(16.dp),
                baseColor = cardBase,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    val oauthEnabled = !loading && hasInternet && validCloudServerUrl(serverUrl)
                    if (providers.password) {
                        if (providers.passwordRegistration) {
                            ModexSegmentedControl(
                                options = listOf(
                                    false to tr("Sign in", "Đăng nhập"),
                                    true to tr("Create account", "Tạo tài khoản"),
                                ),
                                selected = creating,
                                enabled = !loading,
                                onSelect = { creating = it },
                            )
                        } else {
                            Text(tr("Sign in", "Đăng nhập"), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold, color = palette.text)
                        }
                        Text(
                            if (creating) tr(
                                "Create a Modex Cloud account to link your computers in one step.",
                                "Tạo tài khoản Modex Cloud để liên kết máy tính của bạn chỉ trong một bước.",
                            )
                            else tr(
                                "Sign in to sync your computers and connect over Modex Cloud Relay with one tap.",
                                "Đăng nhập để đồng bộ máy tính và kết nối qua Modex Cloud Relay chỉ với một chạm.",
                            ),
                            color = palette.subtext,
                            style = MaterialTheme.typography.bodySmall,
                        )
                        if (creating) {
                            OutlinedTextField(
                                value = displayName,
                                onValueChange = { displayName = it },
                                label = { Text(tr("Display name", "Tên hiển thị")) },
                                singleLine = true,
                                enabled = !loading,
                                shape = RoundedCornerShape(14.dp),
                                colors = modexOutlinedTextFieldColors(),
                                modifier = Modifier.fillMaxWidth(),
                            )
                        }
                        OutlinedTextField(
                            value = email,
                            onValueChange = { email = it },
                            label = { Text("Email") },
                            singleLine = true,
                            enabled = !loading,
                            shape = RoundedCornerShape(14.dp),
                            colors = modexOutlinedTextFieldColors(),
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Email),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        OutlinedTextField(
                            value = password,
                            onValueChange = { password = it },
                            label = {
                                Text(
                                    if (creating) tr("Password (min 8 chars)", "Mật khẩu (tối thiểu 8 ký tự)")
                                    else tr("Password", "Mật khẩu"),
                                )
                            },
                            singleLine = true,
                            enabled = !loading,
                            shape = RoundedCornerShape(14.dp),
                            colors = modexOutlinedTextFieldColors(),
                            visualTransformation = PasswordVisualTransformation(),
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
                            modifier = Modifier.fillMaxWidth(),
                        )
                        CloudServerUrlSelector(
                            serverUrl = serverUrl,
                            onServerUrlChange = { serverUrl = it },
                            showServer = showServer,
                            onToggleShowServer = { showServer = !showServer },
                            enabled = !loading,
                        )
                        val canSubmit = !loading && hasInternet && email.contains('@') && password.length >= 8 && validCloudServerUrl(serverUrl)
                        Button(
                            onClick = {
                                if (creating) onRegister(serverUrl, email, password, displayName)
                                else onSignIn(serverUrl, email, password)
                            },
                            enabled = canSubmit,
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        ) {
                            if (loading) {
                                CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.onAccent)
                                Spacer(Modifier.width(8.dp))
                            }
                            Text(if (creating) tr("Create account", "Tạo tài khoản") else tr("Sign in", "Đăng nhập"))
                        }
                        if (providers.google || providers.github) {
                            HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                            if (!providers.passwordRegistration && providers.registrationOpen) {
                                Text(
                                    tr("New accounts sign in with GitHub or Google.", "Tài khoản mới đăng nhập bằng GitHub hoặc Google."),
                                    color = palette.subtext,
                                    style = MaterialTheme.typography.labelSmall,
                                )
                            }
                            if (providers.github) {
                                OutlinedButton(
                                    onClick = {
                                        onPrepareOAuth(serverUrl)?.let { base ->
                                            context.startActivity(Intent(Intent.ACTION_VIEW, "$base/v1/auth/oauth/github/start?mobile=1".toUri()))
                                        }
                                    },
                                    enabled = oauthEnabled,
                                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                                ) { Text(tr("Continue with GitHub", "Tiếp tục với GitHub")) }
                            }
                            if (providers.google) {
                                OutlinedButton(
                                    onClick = {
                                        onPrepareOAuth(serverUrl)?.let { base ->
                                            context.startActivity(Intent(Intent.ACTION_VIEW, "$base/v1/auth/oauth/google/start?mobile=1".toUri()))
                                        }
                                    },
                                    enabled = oauthEnabled,
                                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                                ) { Text(tr("Continue with Google", "Tiếp tục với Google")) }
                            }
                        }
                    } else {
                        Text(tr("Sign in", "Đăng nhập"), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold, color = palette.text)
                        Text(
                            tr(
                                "Sign in with GitHub or Google to connect your computers over Modex Cloud Relay with push notifications.",
                                "Đăng nhập bằng GitHub hoặc Google để kết nối máy tính qua Modex Cloud Relay kèm thông báo đẩy.",
                            ),
                            color = palette.subtext,
                            style = MaterialTheme.typography.bodySmall,
                        )
                        if (providers.github) {
                            Button(
                                onClick = {
                                    onPrepareOAuth(serverUrl)?.let { base ->
                                        context.startActivity(Intent(Intent.ACTION_VIEW, "$base/v1/auth/oauth/github/start?mobile=1".toUri()))
                                    }
                                },
                                enabled = oauthEnabled,
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) {
                                if (loading) {
                                    CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.onAccent)
                                    Spacer(Modifier.width(8.dp))
                                }
                                Text(tr("Continue with GitHub", "Tiếp tục với GitHub"))
                            }
                        }
                        if (providers.google) {
                            val onGoogle = {
                                onPrepareOAuth(serverUrl)?.let { base ->
                                    context.startActivity(Intent(Intent.ACTION_VIEW, "$base/v1/auth/oauth/google/start?mobile=1".toUri()))
                                }
                                Unit
                            }
                            if (providers.github) {
                                OutlinedButton(
                                    onClick = onGoogle,
                                    enabled = oauthEnabled,
                                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                                ) { Text(tr("Continue with Google", "Tiếp tục với Google")) }
                            } else {
                                Button(
                                    onClick = onGoogle,
                                    enabled = oauthEnabled,
                                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                                ) { Text(tr("Continue with Google", "Tiếp tục với Google")) }
                            }
                        }
                        if (!providers.google && !providers.github) {
                            Text(
                                tr("No sign-in methods are configured on this server.", "Máy chủ này chưa cấu hình phương thức đăng nhập nào."),
                                color = palette.subtext,
                                style = MaterialTheme.typography.bodySmall,
                            )
                        }
                        CloudServerUrlSelector(
                            serverUrl = serverUrl,
                            onServerUrlChange = { serverUrl = it },
                            showServer = showServer,
                            onToggleShowServer = { showServer = !showServer },
                            enabled = !loading,
                        )
                    }
                }
            }
            ZeroTrustOverviewCard()
        }
            HomeFloatingNoticePill(
                notice = if (error.isNotBlank()) HomeFloatingNotice(
                    key = "account-error",
                    tone = HomeFloatingNoticeTone.DANGER,
                    title = "",
                    message = error,
                    retryable = false,
                    dismissible = false,
                ) else null,
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .modexSymmetricCutoutHorizontalPadding(16.dp)
                    .padding(bottom = maxOf(contentPadding.calculateBottomPadding(), imeBottom) + 10.dp),
            )
        }
        return
    }

    val profile = session.profile
    val otherKeys = staleAuthorizedSshKeys(sshKeys, session.deviceKeyId, session.deviceKeyFingerprint)
    var confirmSignOut by remember { mutableStateOf(false) }
    var confirmRevokeKey by remember { mutableStateOf<CloudSshKeyInfo?>(null) }
    var confirmRevokeOtherKeys by remember { mutableStateOf(false) }

    Box(Modifier.fillMaxSize()) {
        Column(
            Modifier
                .fillMaxSize()
                .verticalScroll(rememberScrollState())
                .modexSymmetricCutoutHorizontalPadding(16.dp)
                .padding(top = contentPadding.calculateTopPadding(), bottom = effectiveBottomPadding),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            ModexGlassCard(
            shape = RoundedCornerShape(16.dp),
            baseColor = cardBase,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Box(
                        Modifier
                            .size(44.dp)
                            .let { base ->
                                if (glassy) base.modexGlassChrome(
                                    base = iconTileBase,
                                    shape = RoundedCornerShape(10.dp),
                                    palette = palette,
                                    strong = false,
                                ) else base
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(palette.surface)
                            },
                        contentAlignment = Alignment.Center,
                    ) {
                        ChatGlyph(ChatIcon.Account, color = palette.accent)
                    }
                    Column(Modifier.weight(1f).padding(horizontal = 12.dp)) {
                        Text(profile.displayName, style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Text(profile.email.ifBlank { profile.ownerId }, color = palette.subtext, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                    Surface(
                        color = if (glassy) modexLiquidGlassSecondaryFill(palette, enhanced) else MaterialTheme.colorScheme.primaryContainer,
                        shape = if (glassy) CircleShape else RoundedCornerShape(8.dp),
                        border = if (glassy) null else BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.45f)),
                    ) {
                        Box(
                            Modifier.modexGlassSheen(if (glassy) CircleShape else RoundedCornerShape(8.dp), palette, strong = false),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                "Zero-Trust",
                                color = if (glassy) palette.accent else MaterialTheme.colorScheme.onPrimaryContainer,
                                style = MaterialTheme.typography.labelSmall,
                                fontWeight = FontWeight.SemiBold,
                                modifier = Modifier.padding(horizontal = 10.dp, vertical = 5.dp),
                            )
                        }
                    }
                }
                val serverHost = session.serverUrl.removePrefix("https://")
                Text(
                    tr("Server: $serverHost", "Máy chủ: $serverHost"),
                    color = palette.subtext,
                    style = MaterialTheme.typography.labelSmall,
                )
            }
        }

        ModexGlassCard(
            shape = RoundedCornerShape(16.dp),
            baseColor = cardBase,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(tr("End-to-end SSH device key", "Khóa SSH thiết bị đầu cuối"), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                Text(
                    tr(
                        "Generated on this phone and kept in AndroidKeyStore. Modex Cloud only syncs your public key to linked computers.",
                        "Được tạo trên điện thoại này và lưu trong AndroidKeyStore. Modex Cloud chỉ đồng bộ khóa công khai tới các máy tính đã liên kết.",
                    ),
                    color = palette.subtext,
                    style = MaterialTheme.typography.bodySmall,
                )
                if (session.deviceKeyFingerprint.isNotBlank()) {
                    Text(
                        session.deviceKeyFingerprint,
                        color = palette.subtext,
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = FontFamily.Monospace,
                    )
                }
                Text(
                    tr(
                        "${profile.hostsCount} linked computer${if (profile.hostsCount == 1) "" else "s"} · ${profile.sshKeysCount} authorized key${if (profile.sshKeysCount == 1) "" else "s"}",
                        "${profile.hostsCount} máy tính đã liên kết · ${profile.sshKeysCount} khóa được cấp quyền",
                    ),
                    color = palette.subtext,
                    style = MaterialTheme.typography.labelSmall,
                )
                if (sshKeys.size > 1 || otherKeys.isNotEmpty()) {
                    HorizontalDivider(
                        color = softHairline(palette),
                        modifier = Modifier.padding(top = 4.dp),
                    )
                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        for (item in sshKeys) {
                            val isCurrent = (session.deviceKeyId.isNotBlank() && item.id == session.deviceKeyId) ||
                                (session.deviceKeyFingerprint.isNotBlank() && item.fingerprint == session.deviceKeyFingerprint)
                            val shortFp = if (item.fingerprint.length > 26) {
                                "${item.fingerprint.take(18)}…${item.fingerprint.takeLast(6)}"
                            } else {
                                item.fingerprint
                            }
                            Row(
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Column(Modifier.weight(1f)) {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        Text(
                                            item.label,
                                            style = MaterialTheme.typography.bodySmall,
                                            fontWeight = if (isCurrent) FontWeight.SemiBold else FontWeight.Normal,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f, fill = false),
                                        )
                                        if (isCurrent) {
                                            Text(
                                                tr("This device", "Thiết bị này"),
                                                color = palette.accent,
                                                style = MaterialTheme.typography.labelSmall,
                                                fontWeight = FontWeight.Medium,
                                            )
                                        }
                                    }
                                    if (shortFp.isNotBlank()) {
                                        Text(
                                            shortFp,
                                            color = palette.subtext,
                                            style = MaterialTheme.typography.labelSmall,
                                            fontFamily = FontFamily.Monospace,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                                if (!isCurrent) {
                                    IconButton(
                                        onClick = { confirmRevokeKey = item },
                                        enabled = !revokingKeys && hasInternet,
                                        modifier = Modifier.size(48.dp),
                                    ) {
                                        ChatGlyph(
                                            ChatIcon.Delete,
                                            description = tr("Revoke key", "Thu hồi khóa"),
                                            color = palette.danger,
                                            glyphSize = 18.dp,
                                        )
                                    }
                                }
                            }
                        }
                    }
                    if (otherKeys.isNotEmpty()) {
                        FilledTonalButton(
                            onClick = { confirmRevokeOtherKeys = true },
                            enabled = !revokingKeys && hasInternet,
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        ) {
                            Box(Modifier.size(16.dp), contentAlignment = Alignment.Center) {
                                if (revokingKeys) {
                                    CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = palette.danger)
                                } else {
                                    ChatGlyph(ChatIcon.Delete, color = palette.danger, glyphSize = 15.dp)
                                }
                            }
                            Spacer(Modifier.width(8.dp))
                            Text(
                                tr(
                                    "Clean up ${otherKeys.size} old key${if (otherKeys.size == 1) "" else "s"}",
                                    "Dọn ${otherKeys.size} khóa cũ",
                                ),
                                color = palette.danger,
                            )
                        }
                    }
                }
                Row(Modifier.fillMaxWidth().padding(top = 6.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedButton(
                        onClick = onRefresh,
                        enabled = !syncing && hasInternet,
                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                    ) {
                        if (syncing) {
                            CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp)
                            Spacer(Modifier.width(6.dp))
                        }
                        Text(tr("Refresh", "Làm mới"))
                    }
                    OutlinedButton(
                        onClick = { confirmSignOut = true },
                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                    ) { Text(tr("Sign out", "Đăng xuất"), color = palette.danger) }
                }
            }
        }
        }
        HomeFloatingNoticePill(
            notice = if (error.isNotBlank()) HomeFloatingNotice(
                key = "account-error",
                tone = HomeFloatingNoticeTone.DANGER,
                title = "",
                message = error,
                retryable = hasInternet,
                dismissible = false,
            ) else null,
            onRetry = if (hasInternet) onRefresh else null,
            modifier = Modifier
                .align(Alignment.BottomCenter)
                .fillMaxWidth()
                .modexSymmetricCutoutHorizontalPadding(16.dp)
                .padding(bottom = maxOf(contentPadding.calculateBottomPadding(), imeBottom) + 10.dp),
        )
    }

    if (confirmSignOut) {
        if (!hasInternet) {
            ModexAlertDialog(
                onDismissRequest = { confirmSignOut = false },
                title = { Text(tr("No internet connection", "Không có kết nối Internet")) },
                text = {
                    Text(
                        tr(
                            "Signing out requires an internet connection so Modex can revoke this phone's SSH device key and push token on Modex Cloud. Restore your mobile data or Wi-Fi and try again.",
                            "Cần có kết nối Internet để đăng xuất an toàn nhằm thu hồi khóa SSH thiết bị và push token trên Modex Cloud. Hãy khôi phục gói cước 4G/5G hoặc Wi-Fi rồi thử lại.",
                        ),
                    )
                },
                confirmButton = {
                    TextButton(onClick = { confirmSignOut = false }) {
                        Text(tr("OK", "Đã hiểu"))
                    }
                },
            )
        } else {
            ModexAlertDialog(
                onDismissRequest = { confirmSignOut = false },
                title = { Text(tr("Sign out of Modex Cloud?", "Đăng xuất khỏi Modex Cloud?")) },
                text = {
                    Text(
                        tr(
                            "This revokes this phone's cloud session and device key. Manually added SSH hosts stay on this device.",
                            "Thao tác này sẽ thu hồi phiên đám mây và khóa thiết bị của điện thoại. Các máy chủ SSH thêm thủ công vẫn được giữ lại.",
                        ),
                    )
                },
                confirmButton = {
                    TextButton(onClick = { confirmSignOut = false; onSignOut() }) {
                        Text(tr("Sign out", "Đăng xuất"), color = palette.danger)
                    }
                },
                dismissButton = {
                    TextButton(onClick = { confirmSignOut = false }) { Text(tr("Cancel", "Hủy"), color = palette.subtext) }
                },
            )
        }
    }

    confirmRevokeKey?.let { target ->
        ModexAlertDialog(
            onDismissRequest = { confirmRevokeKey = null },
            title = { Text(tr("Revoke authorized key?", "Thu hồi khóa được cấp quyền?")) },
            text = {
                Text(
                    tr(
                        "Remove \"${target.label}\" (${target.fingerprint}) from Modex Cloud and linked computers.",
                        "Xóa \"${target.label}\" (${target.fingerprint}) khỏi Modex Cloud và các máy tính đã liên kết.",
                    ),
                )
            },
            confirmButton = {
                TextButton(onClick = { confirmRevokeKey = null; onRevokeKey(target.id) }) {
                    Text(tr("Revoke", "Thu hồi"), color = palette.danger)
                }
            },
            dismissButton = {
                TextButton(onClick = { confirmRevokeKey = null }) { Text(tr("Cancel", "Hủy"), color = palette.subtext) }
            },
        )
    }

    if (confirmRevokeOtherKeys) {
        ModexAlertDialog(
            onDismissRequest = { confirmRevokeOtherKeys = false },
            title = { Text(tr("Clean up old device keys?", "Dọn các khóa thiết bị cũ?")) },
            text = {
                Text(
                    tr(
                        "Revoke ${otherKeys.size} old authorized key${if (otherKeys.size == 1) "" else "s"} from Modex Cloud and linked computers while keeping this phone's active key.",
                        "Thu hồi ${otherKeys.size} khóa cũ khỏi Modex Cloud và các máy tính đã liên kết, vẫn giữ khóa đang hoạt động của điện thoại này.",
                    ),
                )
            },
            confirmButton = {
                TextButton(onClick = { confirmRevokeOtherKeys = false; onRevokeOtherKeys() }) {
                    Text(tr("Clean up", "Dọn dẹp"), color = palette.danger)
                }
            },
            dismissButton = {
                TextButton(onClick = { confirmRevokeOtherKeys = false }) { Text(tr("Cancel", "Hủy"), color = palette.subtext) }
            },
        )
    }
}

@Composable
private fun CloudServerUrlSelector(
    serverUrl: String,
    onServerUrlChange: (String) -> Unit,
    showServer: Boolean,
    onToggleShowServer: () -> Unit,
    enabled: Boolean,
) {
    val palette = LocalModexPalette.current
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        TextButton(onClick = onToggleShowServer, modifier = Modifier.heightIn(min = 48.dp)) {
            Text(
                if (showServer) tr("Hide server URL", "Ẩn URL máy chủ")
                else tr("Server URL", "URL máy chủ"),
            )
        }
        if (!showServer && serverUrl.isNotBlank()) {
            Text(
                serverUrl.removePrefix("https://"),
                color = palette.subtext,
                style = MaterialTheme.typography.labelSmall,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
    if (showServer) {
        OutlinedTextField(
            value = serverUrl,
            onValueChange = onServerUrlChange,
            label = { Text(tr("Modex Cloud URL", "URL Modex Cloud")) },
            placeholder = { Text("https://relay.modex.io.vn") },
            singleLine = true,
            enabled = enabled,
            shape = RoundedCornerShape(14.dp),
            colors = modexOutlinedTextFieldColors(),
            modifier = Modifier.fillMaxWidth(),
        )
    }
}

@Composable
private fun ZeroTrustOverviewCard() {
    val palette = LocalModexPalette.current
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val cardBase = if (glassy && palette.isDark) palette.surface else palette.mantle
    val bullets = if (LocalAppLanguage.current == ResolvedLanguage.VI) {
        listOf(
            "Thông tin đăng nhập AI và quá trình chạy agent luôn nằm trên máy tính hoặc VPS riêng của bạn.",
            "Modex Cloud Relay tùy chọn chỉ chuyển tiếp SSH mã hóa đầu cuối và thông báo đẩy chỉ chứa metadata.",
            "Community Relay miễn phí (relay.modex.io.vn) hỗ trợ sẵn FCM không cam kết SLA; bạn có thể đổi sang modex-cloud tự host hoặc SSH trực tiếp bất cứ lúc nào.",
        )
    } else {
        listOf(
            "Provider credentials and agent execution stay strictly on your own computer or personal VPS.",
            "Optional Modex Cloud Relay forwards end-to-end encrypted SSH traffic and metadata-only push notifications.",
            "Free Community Relay (relay.modex.io.vn) provides best-effort relay + FCM push with no SLA; switch to self-hosted modex-cloud or Direct SSH anytime.",
        )
    }
    ModexGlassCard(
        shape = RoundedCornerShape(16.dp),
        baseColor = cardBase,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(
                tr("Zero-Trust BYO Host", "Zero-Trust BYO Host"),
                style = MaterialTheme.typography.titleSmall,
                fontWeight = FontWeight.SemiBold,
                color = palette.text,
            )
            Text(
                tr(
                    "Modex is 100% free and open-source (AGPLv3) with no paid subscription tiers.",
                    "Modex hoàn toàn miễn phí và mã nguồn mở (AGPLv3), không phân gói trả phí.",
                ),
                color = palette.subtext,
                style = MaterialTheme.typography.bodySmall,
            )
            bullets.forEach { bullet ->
                Text("• $bullet", color = palette.subtext, style = MaterialTheme.typography.labelSmall)
            }
        }
    }
}
