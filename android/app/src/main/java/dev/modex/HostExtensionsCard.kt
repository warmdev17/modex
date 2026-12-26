package dev.modex

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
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
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

private enum class ExtensionSheetTab { MCP, SKILLS }

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun HostExtensionsCard(
    state: HostExtensionsUiState,
    onRefresh: () -> Unit,
    onToggleMcp: (id: String, enabled: Boolean) -> Unit,
    onToggleSkill: (id: String, enabled: Boolean) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val cardShape = RoundedCornerShape(16.dp)
    var lastSnap by remember { mutableStateOf(state.snapshot) }
    LaunchedEffect(state.snapshot, state.unsupported) {
        if (state.unsupported) lastSnap = null
        else if (state.snapshot != null) lastSnap = state.snapshot
    }
    val snap = state.snapshot ?: if (state.loading) lastSnap else null
    var showSheet by rememberSaveable { mutableStateOf(false) }

    if (showSheet) {
        HostExtensionsSheet(
            state = state,
            onRefresh = onRefresh,
            onToggleMcp = onToggleMcp,
            onToggleSkill = onToggleSkill,
            onDismiss = { showSheet = false },
        )
    }

    val mcpCount = snap?.mcpServers?.count { it.enabled } ?: 0
    val mcpTotal = snap?.mcpServers?.size ?: 0
    val skillCount = snap?.skills?.count { it.enabled } ?: 0
    val skillTotal = snap?.skills?.size ?: 0

    val badgeLabel: String
    val badgeColor = when {
        state.unsupported -> {
            badgeLabel = tr("Update required", "Cần cập nhật")
            palette.danger
        }
        state.loading && snap == null -> {
            badgeLabel = tr("Loading…", "Đang tải…")
            palette.accent
        }
        snap != null -> {
            badgeLabel = "$mcpCount MCP · $skillCount ${tr("skills", "kỹ năng")}"
            palette.success
        }
        else -> {
            badgeLabel = tr("Ready", "Sẵn sàng")
            palette.subtext
        }
    }

    ModexGlassCard(
        shape = cardShape,
        baseColor = palette.mantle,
        modifier = modifier.fillMaxWidth(),
    ) {
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .clip(cardShape),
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
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                        itemVerticalAlignment = Alignment.CenterVertically,
                        modifier = Modifier.weight(1f),
                    ) {
                        Text(
                            tr("Skills & MCP", "Kỹ năng & MCP"),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                        )
                        Surface(
                            color = badgeColor.copy(alpha = 0.14f),
                            shape = CircleShape,
                            border = modexGlassBorder(
                                palette,
                                accent = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) badgeColor.copy(alpha = 0.35f) else null,
                            ),
                        ) {
                            Text(
                                badgeLabel,
                                style = MaterialTheme.typography.labelSmall,
                                color = badgeColor,
                                maxLines = 1,
                                modifier = Modifier
                                    .modexGlassSheen(CircleShape, palette)
                                    .padding(horizontal = 8.dp, vertical = 2.dp),
                            )
                        }
                    }
                    IconButton(
                        onClick = onRefresh,
                        enabled = !state.loading && !state.unsupported,
                        modifier = Modifier.size(48.dp),
                    ) {
                        if (state.loading) {
                            val refreshingDesc = tr("Refreshing Skills & MCP", "Đang làm mới Kỹ năng & MCP")
                            CircularProgressIndicator(
                                modifier = Modifier
                                    .size(18.dp)
                                    .semantics { contentDescription = refreshingDesc },
                                strokeWidth = 2.dp,
                                color = palette.accent,
                            )
                        } else {
                            ChatGlyph(ChatIcon.Refresh, tr("Refresh Skills & MCP", "Làm mới Kỹ năng & MCP"), color = palette.accent)
                        }
                    }
                }

                if (snap == null && state.loading) {
                    SkeletonLine(0.78f, height = 11.dp)
                }

                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .graphicsLayer { alpha = if (state.loading && snap != null) 0.55f else 1f },
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        when {
                            state.unsupported -> tr(
                                "Update modex-host on this machine to manage Skills & MCP remotely.",
                                "Hãy cập nhật modex-host trên máy này để quản lý Kỹ năng & MCP từ xa.",
                            )
                            snap != null -> tr(
                                "$mcpCount/$mcpTotal MCP servers and $skillCount/$skillTotal skills enabled. Secrets and CLI args stay on your host.",
                                "Đang bật $mcpCount/$mcpTotal MCP server và $skillCount/$skillTotal kỹ năng. Bí mật và đối số CLI luôn nằm trên máy chủ.",
                            )
                            else -> tr(
                                "Inspect and toggle host MCP servers and skills without exposing credentials.",
                                "Xem và bật/tắt MCP server cùng kỹ năng trên host mà không lộ thông tin xác thực.",
                            )
                        },
                        style = MaterialTheme.typography.bodySmall,
                        color = if (state.unsupported) palette.danger else palette.subtext,
                    )

                    if (state.error.isNotBlank()) {
                        Text(
                            state.error,
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.danger,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }

                    OutlinedButton(
                        onClick = { showSheet = true },
                        enabled = !state.unsupported,
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) {
                        Text(
                            tr("Manage Skills & MCP", "Quản lý Kỹ năng & MCP"),
                            softWrap = false,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
            if (state.loading && snap != null) {
                val refreshingDesc = tr("Refreshing Skills & MCP", "Đang làm mới Kỹ năng & MCP")
                LinearProgressIndicator(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(2.dp)
                        .align(Alignment.TopCenter)
                        .semantics { contentDescription = refreshingDesc },
                    color = palette.accent,
                    trackColor = palette.surface.copy(alpha = 0.35f),
                )
            }
        }
    }
}

@Composable
private fun HostExtensionsSheet(
    state: HostExtensionsUiState,
    onRefresh: () -> Unit,
    onToggleMcp: (id: String, enabled: Boolean) -> Unit,
    onToggleSkill: (id: String, enabled: Boolean) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val appLang = LocalAppLanguage.current
    var activeTabName by rememberSaveable { mutableStateOf(ExtensionSheetTab.MCP.name) }
    val activeTab = if (activeTabName == ExtensionSheetTab.SKILLS.name) ExtensionSheetTab.SKILLS else ExtensionSheetTab.MCP
    var filterKey by rememberSaveable(activeTabName) { mutableStateOf("all") }

    val snap = state.snapshot
    val mcpServers = snap?.mcpServers.orEmpty()
    val skills = snap?.skills.orEmpty()
    val filterKeys = if (activeTab == ExtensionSheetTab.MCP) {
        mcpServers.map { it.runtime }.filter { it.isNotEmpty() }.distinct().sorted()
    } else {
        skills.flatMap { it.effectiveScopes() }.distinct().sortedBy(::extensionScopeSortOrder)
    }

    ModexBottomSheet(
        title = tr("Skills & MCP", "Kỹ năng & MCP"),
        onDismiss = onDismiss,
    ) {
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .weight(1f, fill = false),
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                ModexSegmentedControl(
                    options = listOf(
                        ExtensionSheetTab.MCP to "MCP (${mcpServers.count { it.enabled }}/${mcpServers.size})",
                        ExtensionSheetTab.SKILLS to "${tr("Skills", "Kỹ năng")} (${skills.count { it.enabled }}/${skills.size})",
                    ),
                    selected = activeTab,
                    onSelect = { activeTabName = it.name },
                )

                if (filterKeys.size > 1) {
                    Row(
                        Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        FilterChip(
                            selected = filterKey == "all",
                            onClick = { filterKey = "all" },
                            label = { Text(tr("All", "Tất cả")) },
                            colors = FilterChipDefaults.filterChipColors(
                                selectedContainerColor = palette.accent.copy(alpha = 0.16f),
                                selectedLabelColor = palette.accent,
                            ),
                        )
                        filterKeys.forEach { key ->
                            val label = if (activeTab == ExtensionSheetTab.MCP) {
                                key
                            } else {
                                formatExtensionScopeLabel(key, appLang)
                            }
                            FilterChip(
                                selected = filterKey == key,
                                onClick = { filterKey = key },
                                label = { Text(label) },
                                colors = FilterChipDefaults.filterChipColors(
                                    selectedContainerColor = palette.accent.copy(alpha = 0.16f),
                                    selectedLabelColor = palette.accent,
                                ),
                            )
                        }
                    }
                }

                if (state.error.isNotBlank()) {
                    Text(state.error, style = MaterialTheme.typography.bodySmall, color = palette.danger)
                }
        if (snap?.warnings?.isNotEmpty() == true) {
            Text(snap.warnings.joinToString(" · "), style = MaterialTheme.typography.bodySmall, color = palette.warning)
        }

        if (activeTab == ExtensionSheetTab.MCP) {
            val filtered = mcpServers.filter { filterKey == "all" || it.runtime == filterKey }
            if (state.loading && snap == null) {
                val pulse = rememberSkeletonPulse("extensionsMcpSkeleton")
                val loadingDesc = tr("Loading MCP servers", "Đang tải danh sách MCP server")
                SheetGroupCard {
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .semantics { contentDescription = loadingDesc },
                    ) {
                        repeat(3) { idx ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            SkeletonListRow(showTrailing = true, pulseAlpha = pulse.value)
                        }
                    }
                }
            } else if (filtered.isEmpty()) {
                Text(
                    tr("No MCP servers found on this host.", "Không tìm thấy MCP server nào trên host này."),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            } else {
                val grouped = filtered.groupBy { it.runtime }
                grouped.entries.sortedBy { it.key }.forEach { (runtime, items) ->
                    SheetGroupCard(label = runtime.uppercase()) {
                        items.forEachIndexed { idx, item ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            val metaParts = buildList {
                                add("${item.transport} · ${item.summary.ifBlank { item.transport }}")
                                if (item.hasEnv) add(tr("env configured", "đã cấu hình env"))
                                if (!item.mutable && item.immutableReason.isNotBlank()) add(item.immutableReason)
                            }
                            SheetSwitchRow(
                                title = item.name,
                                subtitle = metaParts.joinToString(" · "),
                                checked = item.enabled,
                                enabled = item.mutable && item.id !in state.togglingIds,
                                onCheckedChange = { next -> onToggleMcp(item.id, next) },
                            )
                        }
                    }
                }
            }
        } else {
            val filtered = skills.filter { filterKey == "all" || filterKey in it.effectiveScopes() }
            if (state.loading && snap == null) {
                val pulse = rememberSkeletonPulse("extensionsSkillsSkeleton")
                val loadingDesc = tr("Loading skills", "Đang tải danh sách kỹ năng")
                SheetGroupCard {
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .semantics { contentDescription = loadingDesc },
                    ) {
                        repeat(4) { idx ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            SkeletonListRow(showTrailing = true, pulseAlpha = pulse.value)
                        }
                    }
                }
            } else if (filtered.isEmpty()) {
                Text(
                    tr("No skills found in workspace or global runtime folders.", "Chưa tìm thấy kỹ năng nào trong workspace hoặc thư mục runtime."),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            } else {
                val (mutableSkills, readOnlySkills) = filtered.partition { it.mutable }
                val grouped = mutableSkills.groupBy { it.scope }
                grouped.entries.sortedBy { extensionScopeSortOrder(it.key) }.forEach { (scope, items) ->
                    SheetGroupCard(label = formatExtensionScopeLabel(scope, appLang)) {
                        items.forEachIndexed { idx, item ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            val meta = formatSkillMetadata(item, appLang)
                            SheetSwitchRow(
                                title = item.name,
                                subtitle = item.description.ifBlank { item.dirName },
                                subtitleMaxLines = 2,
                                metadata = meta.takeIf { it.isNotEmpty() }?.let { metaText ->
                                    {
                                        Text(
                                            metaText,
                                            style = MaterialTheme.typography.labelSmall,
                                            color = palette.accent,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                },
                                checked = item.enabled,
                                enabled = item.id !in state.togglingIds,
                                onCheckedChange = { next -> onToggleSkill(item.id, next) },
                            )
                        }
                    }
                }
                if (readOnlySkills.isNotEmpty()) {
                    SheetGroupCard(label = tr("Read-only", "Chỉ đọc")) {
                        readOnlySkills.forEachIndexed { idx, item ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            val meta = formatSkillMetadata(item, appLang)
                            SheetSwitchRow(
                                title = item.name,
                                subtitle = item.description.ifBlank { item.dirName },
                                subtitleMaxLines = 2,
                                metadata = meta.takeIf { it.isNotEmpty() }?.let { metaText ->
                                    {
                                        Text(
                                            metaText,
                                            style = MaterialTheme.typography.labelSmall,
                                            color = palette.warning,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                },
                                checked = item.enabled,
                                enabled = false,
                                onCheckedChange = {},
                            )
                        }
                    }
                }
            }
        }

        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                tr("Changes apply to new sessions.", "Thay đổi áp dụng cho phiên mới."),
                style = MaterialTheme.typography.bodySmall,
                color = palette.subtext,
                modifier = Modifier.weight(1f),
            )
            OutlinedButton(
                onClick = onRefresh,
                enabled = !state.loading,
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text(tr("Refresh", "Làm mới"))
            }
        }
            }
            if (state.loading && snap != null) {
                LinearProgressIndicator(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(2.dp)
                        .align(Alignment.TopCenter)
                        .offset(y = (-7).dp),
                    color = palette.accent,
                    trackColor = palette.surface.copy(alpha = 0.35f),
                )
            }
        }
    }
}
