package dev.modex

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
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
) {
    val context = LocalContext.current
    val palette = LocalModexPalette.current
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
        LaunchedEffect(providers.registrationOpen) {
            if (!providers.registrationOpen) creating = false
        }

        Column(
            Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(bottom = 24.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Surface(
                color = palette.mantle,
                shape = RoundedCornerShape(12.dp),
                border = BorderStroke(0.5.dp, palette.hairline),
            ) {
                Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    if (providers.registrationOpen) {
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
                    if (error.isNotBlank()) {
                        Text(error, color = palette.danger, style = MaterialTheme.typography.bodySmall)
                    }
                    if (creating) {
                        OutlinedTextField(
                            value = displayName,
                            onValueChange = { displayName = it },
                            label = { Text(tr("Display name", "Tên hiển thị")) },
                            singleLine = true,
                            enabled = !loading,
                            shape = RoundedCornerShape(10.dp),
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
                        shape = RoundedCornerShape(10.dp),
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
                        shape = RoundedCornerShape(10.dp),
                        colors = modexOutlinedTextFieldColors(),
                        visualTransformation = PasswordVisualTransformation(),
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
                        modifier = Modifier.fillMaxWidth(),
                    )
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        TextButton(onClick = { showServer = !showServer }, modifier = Modifier.heightIn(min = 48.dp)) {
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
                            onValueChange = { serverUrl = it },
                            label = { Text(tr("Modex Cloud URL", "URL Modex Cloud")) },
                            placeholder = { Text("https://cloud.modex.example") },
                            singleLine = true,
                            enabled = !loading,
                            shape = RoundedCornerShape(10.dp),
                            colors = modexOutlinedTextFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                    val canSubmit = !loading && email.contains('@') && password.length >= 8 && validCloudServerUrl(serverUrl)
                    Button(
                        onClick = {
                            if (creating) onRegister(serverUrl, email, password, displayName)
                            else onSignIn(serverUrl, email, password)
                        },
                        enabled = canSubmit,
                        shape = RoundedCornerShape(10.dp),
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) {
                        if (loading) {
                            CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = Mocha.Base)
                            Spacer(Modifier.width(8.dp))
                        }
                        Text(if (creating) tr("Create account", "Tạo tài khoản") else tr("Sign in", "Đăng nhập"))
                    }
                    if (providers.google || providers.github) {
                        HorizontalDivider(color = Mocha.Surface)
                        if (providers.google) {
                            OutlinedButton(
                                onClick = {
                                    onPrepareOAuth(serverUrl)?.let { base ->
                                        context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse("$base/v1/auth/oauth/google/start?mobile=1")))
                                    }
                                },
                                enabled = !loading,
                                shape = RoundedCornerShape(10.dp),
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) { Text(tr("Continue with Google", "Tiếp tục với Google")) }
                        }
                        if (providers.github) {
                            OutlinedButton(
                                onClick = {
                                    onPrepareOAuth(serverUrl)?.let { base ->
                                        context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse("$base/v1/auth/oauth/github/start?mobile=1")))
                                    }
                                },
                                enabled = !loading,
                                shape = RoundedCornerShape(10.dp),
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) { Text(tr("Continue with GitHub", "Tiếp tục với GitHub")) }
                        }
                    }
                }
            }
            SubscriptionPlansCard(activeTier = null)
        }
        return
    }

    val profile = session.profile
    var confirmSignOut by remember { mutableStateOf(false) }
    var showCompare by rememberSaveable { mutableStateOf(false) }

    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(bottom = 24.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        if (error.isNotBlank()) {
            Text(error, color = Mocha.Red, style = MaterialTheme.typography.bodySmall)
        }
        Surface(color = palette.mantle, shape = RoundedCornerShape(12.dp), border = BorderStroke(0.5.dp, palette.hairline)) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Surface(color = palette.surface, shape = RoundedCornerShape(10.dp)) {
                        Box(Modifier.size(44.dp), contentAlignment = Alignment.Center) {
                            ChatGlyph(ChatIcon.Account, color = palette.accent)
                        }
                    }
                    Column(Modifier.weight(1f).padding(horizontal = 12.dp)) {
                        Text(profile.displayName, style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        Text(profile.email.ifBlank { profile.ownerId }, color = palette.subtext, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    }
                    PlanBadge(profile.plan)
                }
                val serverHost = session.serverUrl.removePrefix("https://")
                Text(
                    tr("Server: $serverHost", "Máy chủ: $serverHost"),
                    color = palette.subtext,
                    style = MaterialTheme.typography.labelSmall,
                )
            }
        }

        Surface(color = palette.mantle, shape = RoundedCornerShape(12.dp), border = BorderStroke(0.5.dp, palette.hairline)) {
            Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Text(tr("Subscription", "Gói dịch vụ"), style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
                    Text(
                        localizeSubscriptionStatus(profile.subscription.status),
                        color = palette.accent,
                        style = MaterialTheme.typography.labelMedium,
                    )
                }
                Text(
                    planDisplayName(profile.plan),
                    style = MaterialTheme.typography.titleMedium,
                    color = palette.text,
                    fontWeight = FontWeight.SemiBold,
                )
                val activeSpec = MODEX_PLAN_TIERS.firstOrNull { it.id == normalizePlanTier(profile.plan) } ?: MODEX_PLAN_TIERS.first()
                localizePlanHighlights(activeSpec).forEach { bullet ->
                    Text("• $bullet", color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                }
                HorizontalDivider(color = palette.hairline, modifier = Modifier.padding(vertical = 4.dp))
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                    Text(
                        tr(
                            "Concurrent agents: ${profile.subscription.maxConcurrentAgents}",
                            "Agent chạy đồng thời: ${profile.subscription.maxConcurrentAgents}",
                        ),
                        color = palette.text,
                        style = MaterialTheme.typography.labelMedium,
                    )
                    TextButton(onClick = { showCompare = !showCompare }, modifier = Modifier.heightIn(min = 48.dp)) {
                        Text(if (showCompare) tr("Hide plans", "Ẩn các gói") else tr("Compare plans", "So sánh gói"))
                    }
                }
            }
        }

        if (showCompare) {
            SubscriptionPlansCard(activeTier = normalizePlanTier(profile.plan))
        }

        Surface(color = palette.mantle, shape = RoundedCornerShape(12.dp), border = BorderStroke(0.5.dp, palette.hairline)) {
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
                Row(Modifier.fillMaxWidth().padding(top = 6.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedButton(
                        onClick = onRefresh,
                        enabled = !syncing,
                        shape = RoundedCornerShape(10.dp),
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
                        shape = RoundedCornerShape(10.dp),
                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                    ) { Text(tr("Sign out", "Đăng xuất"), color = palette.danger) }
                }
            }
        }
    }

    if (confirmSignOut) {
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

@Composable
internal fun PlanBadge(plan: String) {
    val tier = normalizePlanTier(plan)
    val highlighted = tier == "plus" || tier == "pro"
    Surface(
        color = if (highlighted) Mocha.Blue.copy(alpha = 0.16f) else Mocha.Surface,
        shape = RoundedCornerShape(8.dp),
    ) {
        Text(
            planDisplayName(tier),
            color = if (highlighted) Mocha.Blue else Mocha.Subtext,
            style = MaterialTheme.typography.labelSmall,
            fontWeight = FontWeight.SemiBold,
            modifier = Modifier.padding(horizontal = 10.dp, vertical = 5.dp),
        )
    }
}

@Composable
private fun SubscriptionPlansCard(activeTier: String?) {
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Text(tr("Modex plans", "Các gói Modex"), style = MaterialTheme.typography.titleSmall, color = Mocha.Subtext)
        MODEX_PLAN_TIERS.forEach { tier ->
            val current = tier.id == activeTier
            Surface(
                color = Mocha.Mantle,
                shape = RoundedCornerShape(12.dp),
                border = if (current) BorderStroke(1.dp, Mocha.Blue) else null,
            ) {
                Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(tier.name, style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
                        if (current) Text(tr("Current plan", "Gói hiện tại"), color = Mocha.Blue, style = MaterialTheme.typography.labelSmall, fontWeight = FontWeight.SemiBold)
                    }
                    Text(localizePlanTagline(tier), color = Mocha.Subtext, style = MaterialTheme.typography.bodySmall)
                    localizePlanHighlights(tier).forEach { h ->
                        Text("• $h", color = Mocha.Subtext, style = MaterialTheme.typography.labelSmall)
                    }
                }
            }
        }
    }
}

@Composable
private fun localizeSubscriptionStatus(status: String): String {
    val display = status.replaceFirstChar { it.uppercase() }
    return when (status.trim().lowercase()) {
        "active" -> tr(display, "Đang hoạt động")
        "trialing" -> tr(display, "Dùng thử")
        "past_due" -> tr(display, "Quá hạn")
        "canceled", "cancelled" -> tr(display, "Đã hủy")
        "inactive" -> tr(display, "Không hoạt động")
        else -> display
    }
}

@Composable
private fun localizePlanTagline(tier: PlanTierSpec): String = when (tier.id) {
    "basic" -> tr(tier.tagline, "Lập trình từ xa cá nhân trên máy tính của bạn")
    "plus" -> tr(tier.tagline, "Nhiều phiên agent độc lập chạy song song trên các máy chủ")
    "pro" -> tr(tier.tagline, "Điều phối đa agent & môi trường đám mây do Modex quản lý")
    else -> tier.tagline
}

@Composable
private fun localizePlanHighlights(tier: PlanTierSpec): List<String> = when (tier.id) {
    "basic" -> if (LocalAppLanguage.current == ResolvedLanguage.VI) listOf(
        "Mọi agent đã cài sẵn sàng (Codex, OpenCode, Antigravity)",
        "1 agent chạy đồng thời",
        "Modex Cloud Relay mã hóa đầu cuối",
    ) else tier.highlights
    "plus" -> if (LocalAppLanguage.current == ResolvedLanguage.VI) listOf(
        "Mọi agent sẵn sàng trên máy chủ cá nhân",
        "Tối đa 5 agent độc lập chạy đồng thời",
        "Cloud Relay đa máy chủ tự chọn POP độ trễ thấp nhất",
    ) else tier.highlights
    "pro" -> if (LocalAppLanguage.current == ResolvedLanguage.VI) listOf(
        "Điều phối lead, worker, reviewer & deployer đa nền tảng",
        "Phụ thuộc tác vụ, worktree tách biệt & góc nhìn hợp nhất",
        "Máy chủ đám mây do Modex quản lý cùng máy chủ cá nhân",
    ) else tier.highlights
    else -> tier.highlights
}
