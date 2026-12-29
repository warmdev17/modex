package dev.modex

import android.os.Build
import android.widget.Toast
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.displayCutout
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.systemBars
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

internal fun compactSessionStatusSummary(
    status: SessionStatus?,
    unavailableLabel: String,
    antigravity: Boolean = false,
    nowLang: ResolvedLanguage = ResolvedLanguage.EN,
): String {
    if (status == null) return unavailableLabel
    val parts = mutableListOf<String>()
    val fiveHourRemaining = when {
        status.quotaGroups.isNotEmpty() -> status.quotaGroups.firstOrNull()?.primary?.remainingPercent()
        !antigravity -> status.usageWindow(5 * 60L)?.remainingPercent()
        else -> status.primaryLimit?.remainingPercent()
    }
    if (fiveHourRemaining != null) {
        parts += "5h $fiveHourRemaining%"
    }
    val weeklyRemaining = when {
        status.quotaGroups.isNotEmpty() -> status.quotaGroups.firstOrNull()?.secondary?.remainingPercent()
        !antigravity -> status.usageWindow(7 * 24 * 60L)?.remainingPercent()
        else -> status.secondaryLimit?.remainingPercent()
    }
    if (weeklyRemaining != null) {
        parts += "7d $weeklyRemaining%"
    }
    if (parts.isEmpty()) {
        status.creditsRemaining?.let { credits ->
            val count = java.text.NumberFormat.getIntegerInstance().format(credits.toLong())
            return if (nowLang == ResolvedLanguage.VI) "Còn $count" else "$count left"
        }
        status.planType.takeIf(String::isNotBlank)?.let { return it }
        return unavailableLabel
    }
    return parts.joinToString(" · ")
}

internal fun compactSessionModeSummary(
    antigravity: Boolean,
    agyMode: AntigravityOption?,
    agyPendingMode: String,
    agyOptionsLoading: Boolean,
    agyOptionsError: String,
    namedModes: Boolean,
    availableModes: List<SessionModeOption>,
    codexMode: String,
    unavailableLabel: String,
    defaultLabel: String,
    planLabel: String,
): Pair<String, Boolean> = when {
    antigravity -> {
        val active = if (agyPendingMode.isNotBlank() && agyOptionsLoading && agyOptionsError.isBlank()) {
            agyPendingMode
        } else {
            agyMode?.current.orEmpty()
        }
        val label = agyMode?.values?.get(active)?.takeIf { it.isNotBlank() }
            ?: agyMode?.currentLabel?.ifBlank { null }
            ?: active.ifBlank { unavailableLabel }
        label to (active == "plan")
    }
    namedModes || availableModes.isNotEmpty() -> {
        val label = availableModes.firstOrNull { it.id == codexMode }?.label?.ifBlank { null }
            ?: codexMode.ifBlank { unavailableLabel }
        label to (codexMode == "plan")
    }
    else -> {
        val label = when (codexMode) {
            "plan" -> planLabel
            "default" -> defaultLabel
            else -> codexMode.ifBlank { unavailableLabel }
        }
        label to (codexMode == "plan")
    }
}

@Composable
internal fun SessionConfigDrawer(
    agentId: String,
    agentLabel: String,
    host: String,
    connected: Boolean,
    connecting: Boolean,
    selected: String,
    modelLabel: String,
    effortLabel: String,
    modelEnabled: Boolean,
    modelLoading: Boolean = false,
    onOpenModel: () -> Unit,
    antigravity: Boolean,
    agyMode: AntigravityOption?,
    agyPendingMode: String = "",
    agyOptionsLoading: Boolean,
    agyOptionsError: String,
    agyOptionsUncertain: Boolean,
    agyModeRestoreRequired: Boolean,
    agyCanChange: Boolean,
    onSelectAgyMode: (String) -> Unit,
    onRefreshAgyOptions: () -> Unit,
    showCodexMode: Boolean,
    namedModes: Boolean = false,
    codexMode: String,
    codexModeEnabled: Boolean,
    codexModeUncertain: Boolean = false,
    onCodexMode: (String) -> Unit,
    showPermissions: Boolean,
    onOpenPermissions: () -> Unit,
    showGoal: Boolean,
    onOpenGoal: () -> Unit,
    showCheckpoints: Boolean = false,
    checkpointsCount: Int = 0,
    onOpenCheckpoints: () -> Unit = {},
    showGit: Boolean = false,
    gitBadge: String? = null,
    onOpenGit: () -> Unit = {},
    showPreview: Boolean = false,
    previewBadge: String? = null,
    onOpenPreview: () -> Unit = {},
    showComputerUse: Boolean = false,
    computerBadge: String? = null,
    onOpenComputerUse: () -> Unit = {},
    showHandoffOrchestrator: Boolean = false,
    handoffEnabled: Boolean = false,
    handoffActiveRun: OrchestratorRun? = null,
    onOpenHandoffOrchestrator: () -> Unit = {},
    showExportTranscript: Boolean = false,
    exportTranscriptFilename: () -> String = { "conversation.md" },
    onShareTranscript: (suspend () -> String)? = null,
    onSaveTranscript: (suspend () -> Pair<String, AttachmentDownloadResult>)? = null,
    savedMessagesCount: Int = 0,
    onOpenSavedMessages: (() -> Unit)? = null,
    sessionInsights: SessionInsights? = null,
    showSessionStatus: Boolean,
    status: SessionStatus?,
    statusLoading: Boolean,
    statusError: String,
    onRefreshStatus: () -> Unit,
    showSubagentsRow: Boolean = false,
    subagentsBadge: String? = null,
    onOpenSubagents: () -> Unit = {},
    showAgentsOrchestrator: Boolean = false,
    agentsOrchestratorBadge: String? = null,
    onOpenAgentsOrchestrator: () -> Unit = {},
    onHome: (() -> Unit)?,
    onConnection: () -> Unit,
    onAppSettings: (() -> Unit)? = null,
    onDisconnect: () -> Unit,
    initialExpandStatus: Boolean = false,
    openNonce: Int = 0,
    backEnabled: Boolean = true,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val context = LocalContext.current
    val appLang = LocalAppLanguage.current
    val exportScope = rememberCoroutineScope()
    val hairline = softHairline(palette)
    var crashLog by remember { mutableStateOf(CrashLog.read(context)) }
    var showCrashLog by remember { mutableStateOf(false) }
    var showExportDialog by remember(selected) { mutableStateOf(false) }
    var exportBusy by remember(selected) { mutableStateOf(false) }
    val supportsDownloadExport = Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q && onSaveTranscript != null
    fun launchShareExport() {
        val action = onShareTranscript ?: return
        if (exportBusy) return
        exportBusy = true
        showExportDialog = false
        exportScope.launch {
            try {
                action()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                Toast.makeText(
                    context,
                    trNow("Could not share transcript.", "Không thể chia sẻ hội thoại."),
                    Toast.LENGTH_SHORT,
                ).show()
            } finally {
                exportBusy = false
            }
        }
    }
    fun launchDownloadExport() {
        val action = onSaveTranscript ?: return
        if (exportBusy) return
        exportBusy = true
        showExportDialog = false
        exportScope.launch {
            try {
                val (savedName, result) = action()
                val msg = when (result.status) {
                    AttachmentDownloadStatus.SAVED -> trNow("Saved to Downloads: $savedName", "Đã lưu vào Tải xuống: $savedName")
                    AttachmentDownloadStatus.ALREADY_SAVED -> trNow("Already in Downloads: $savedName", "Đã có trong Tải xuống: $savedName")
                }
                Toast.makeText(context, msg, Toast.LENGTH_SHORT).show()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                Toast.makeText(
                    context,
                    trNow("Could not save transcript to Downloads.", "Không thể lưu hội thoại vào Tải xuống."),
                    Toast.LENGTH_SHORT,
                ).show()
            } finally {
                exportBusy = false
            }
        }
    }
    var statusExpanded by remember(selected, openNonce) { mutableStateOf(initialExpandStatus) }
    val unavailableLabel = tr("Unavailable", "Không khả dụng")
    val sessionMenuDesc = tr("Session menu", "Menu phiên")
    val modeNeedsAttention = (antigravity && (agyModeRestoreRequired || agyOptionsError.isNotBlank() || agyOptionsUncertain)) ||
        (!antigravity && codexModeUncertain)
    var modeExpanded by remember(selected, openNonce) { mutableStateOf(modeNeedsAttention) }
    LaunchedEffect(modeNeedsAttention) {
        if (modeNeedsAttention) modeExpanded = true
    }
    fun number(value: Long?) = value?.let(java.text.NumberFormat.getIntegerInstance()::format) ?: unavailableLabel
    val keyboard = LocalSoftwareKeyboardController.current
    LaunchedEffect(openNonce) {
        keyboard?.hide()
        withFrameNanos { }
        keyboard?.hide()
    }
    BackHandler(enabled = backEnabled) { onDismiss() }
    val glassyDrawer = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val drawerBackdrop = rememberLiquidGlassBackdropState()
    val liquidGlassActive = glassyDrawer && drawerBackdrop.active
    Box(
        Modifier
            .fillMaxSize()
            .then(if (!liquidGlassActive) Modifier.modexAmbientGlassBackdrop() else Modifier)
            .semantics { contentDescription = sessionMenuDesc },
    ) {
        Surface(
            color = if (glassyDrawer) Color.Transparent else palette.base,
            contentColor = palette.text,
            tonalElevation = 0.dp,
            modifier = Modifier.fillMaxSize(),
        ) {
            val density = LocalDensity.current
            var topBarHeightPx by remember { mutableIntStateOf(0) }
            val topClearance = if (topBarHeightPx > 0) with(density) { topBarHeightPx.toDp() } else 56.dp
            CompositionLocalProvider(LocalLiquidGlassBackdrop provides drawerBackdrop) {
            Box(Modifier.fillMaxSize()) {
                Box(
                    Modifier
                        .fillMaxSize()
                        .then(
                            if (liquidGlassActive) {
                                Modifier
                                    .liquidGlassBackdropSource(drawerBackdrop)
                                    .modexAmbientGlassBackdrop()
                            } else {
                                Modifier
                            },
                        ),
                ) {
                Column(
                    Modifier.fillMaxSize()
                        .windowInsetsPadding(WindowInsets.systemBars.union(WindowInsets.displayCutout).only(WindowInsetsSides.Bottom))
                        .modexSymmetricCutoutHorizontalPadding()
                        .modexChromeEdgeFade(
                            topClearance = topClearance,
                            bottomClearance = 0.dp,
                        )
                        .verticalScroll(rememberScrollState())
                        .padding(start = 14.dp, end = 14.dp, top = topClearance + 12.dp, bottom = 12.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    if (selected.isNotBlank()) {
                        SheetGroupCard {
                            SheetActionRow(
                                icon = ChatIcon.ModelChoice,
                                title = tr("Model", "Mô hình"),
                                value = if (modelLoading) null else modelLabel.ifBlank { tr("Default", "Mặc định") },
                                valueContent = if (modelLoading) ({
                                    val pulse = rememberSkeletonPulse("drawerModelSkeleton")
                                    SkeletonBox(
                                        Modifier.width(84.dp).graphicsLayer { alpha = pulse.value },
                                        height = 12.dp,
                                        shape = CircleShape,
                                    )
                                }) else null,
                                enabled = modelEnabled && !modelLoading,
                                showChevron = !modelLoading,
                                onClick = onOpenModel,
                            )
                            if (!modelLoading && effortLabel.isNotBlank()) {
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                SheetActionRow(
                                    icon = ChatIcon.Activity,
                                    title = tr("Effort", "Mức suy luận"),
                                    value = effortLabel,
                                    enabled = modelEnabled,
                                    showChevron = true,
                                    onClick = onOpenModel,
                                )
                            }
                            if (showPermissions) {
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                SheetActionRow(
                                    icon = ChatIcon.Settings,
                                    title = tr("Session settings", "Quyền phiên"),
                                    value = status?.permissionProfile?.ifBlank { null }?.let(::permissionProfileLabel),
                                    enabled = selected.isNotBlank(),
                                    showChevron = true,
                                    onClick = { onDismiss(); onOpenPermissions() },
                                )
                            }
                            if (showGoal) {
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                SheetActionRow(
                                    icon = ChatIcon.Activity,
                                    title = tr("Goal", "Mục tiêu"),
                                    enabled = selected.isNotBlank(),
                                    showChevron = true,
                                    onClick = { onDismiss(); onOpenGoal() },
                                )
                            }
                            if (showCheckpoints) {
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                SheetActionRow(
                                    icon = ChatIcon.Restore,
                                    title = tr("Checkpoints", "Điểm khôi phục"),
                                    value = if (checkpointsCount > 0) tr("$checkpointsCount saved", "Đã lưu $checkpointsCount") else null,
                                    enabled = selected.isNotBlank(),
                                    showChevron = true,
                                    onClick = { onDismiss(); onOpenCheckpoints() },
                                )
                            }
                            if (showGit) {
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                SheetActionRow(
                                    icon = ChatIcon.Fork,
                                    title = tr("Git", "Git"),
                                    subtitle = tr("Status, diff, branches, commit & push", "Trạng thái, diff, nhánh, commit & push"),
                                    value = gitBadge,
                                    enabled = selected.isNotBlank(),
                                    showChevron = true,
                                    onClick = { onDismiss(); onOpenGit() },
                                )
                            }
                            if (showPreview) {
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                SheetActionRow(
                                    icon = ChatIcon.Preview,
                                    title = tr("Preview", "Bản xem trước"),
                                    subtitle = tr("Live localhost preview & annotate", "Xem trước localhost trực tiếp & khoanh sửa"),
                                    value = previewBadge,
                                    enabled = selected.isNotBlank(),
                                    showChevron = true,
                                    onClick = { onDismiss(); onOpenPreview() },
                                )
                            }
                            if (showComputerUse) {
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                SheetActionRow(
                                    icon = ChatIcon.Computer,
                                    title = tr("Computer View", "Màn hình máy ảo"),
                                    subtitle = tr("Isolated Linux Xvfb sandbox & Take Over", "Sandbox Xvfb biệt lập & tiếp quản"),
                                    value = computerBadge,
                                    enabled = true,
                                    showChevron = true,
                                    onClick = { onDismiss(); onOpenComputerUse() },
                                )
                            }
                            if (showExportTranscript && selected.isNotBlank() && onShareTranscript != null) {
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                SheetActionRow(
                                    icon = ChatIcon.File,
                                    title = tr("Export Markdown", "Xuất Markdown"),
                                    subtitle = if (supportsDownloadExport) {
                                        tr("Share or save conversation as .md", "Chia sẻ hoặc lưu hội thoại dạng .md")
                                    } else {
                                        tr("Share conversation as .md", "Chia sẻ hội thoại dạng .md")
                                    },
                                    enabled = !exportBusy,
                                    showChevron = true,
                                    onClick = {
                                        if (supportsDownloadExport) showExportDialog = true else launchShareExport()
                                    },
                                )
                            }
                            if (onOpenSavedMessages != null) {
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                SheetActionRow(
                                    leading = {
                                        BookmarkStarGlyph(
                                            filled = savedMessagesCount > 0,
                                            color = if (savedMessagesCount > 0) palette.warning else palette.subtext,
                                            glyphSize = 18.dp,
                                        )
                                    },
                                    title = tr("Saved messages", "Tin nhắn đã lưu"),
                                    value = if (savedMessagesCount > 0) savedMessagesCount.toString() else null,
                                    enabled = selected.isNotBlank(),
                                    showChevron = true,
                                    onClick = { onDismiss(); onOpenSavedMessages() },
                                )
                            }
                            if (showHandoffOrchestrator) {
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                val activeRun = handoffActiveRun
                                SheetActionRow(
                                    icon = ChatIcon.Plugin,
                                    title = if (activeRun != null) tr("Orchestrator run", "Phiên Điều phối")
                                    else tr("Hand off to Orchestrator", "Chuyển sang Điều phối"),
                                    subtitle = when {
                                        activeRun != null -> "${orchestratorRunStatusLabel(activeRun.status)} · ${activeRun.title.ifBlank { activeRun.goal }}"
                                        !handoffEnabled -> tr(
                                            "Finish the active turn and pending approvals first",
                                            "Hãy chờ lượt hiện tại và phần duyệt hoàn tất trước",
                                        )
                                        else -> tr(
                                            "Continue this chat with multi-agent implementation & review",
                                            "Chuyển tiếp đoạn chat này qua lập trình & review đa agent",
                                        )
                                    },
                                    enabled = activeRun != null || handoffEnabled,
                                    showChevron = true,
                                    onClick = { onDismiss(); onOpenHandoffOrchestrator() },
                                )
                            }
                        }
                    }

                    val showAntigravityMode = antigravity && selected.isNotBlank() &&
                        (agyMode != null || agyOptionsError.isNotBlank() || agyModeRestoreRequired || agyOptionsUncertain)
                    val showCodexOrNamedMode = !antigravity && showCodexMode && selected.isNotBlank()
                    if (showAntigravityMode || showCodexOrNamedMode) {
                        val modes = status?.availableModes.orEmpty()
                        val isNamedModeSection = !antigravity && (namedModes || modes.isNotEmpty() || agentId == OPENCODE_AGENT)
                        val modeSectionTitle = if (isNamedModeSection) {
                            tr("Primary agent", "Agent chính")
                        } else {
                            tr("Mode", "Chế độ")
                        }
                        val (modeSummaryLabel, modeIsPlan) = compactSessionModeSummary(
                            antigravity = antigravity,
                            agyMode = agyMode,
                            agyPendingMode = agyPendingMode,
                            agyOptionsLoading = agyOptionsLoading,
                            agyOptionsError = agyOptionsError,
                            namedModes = isNamedModeSection,
                            availableModes = modes,
                            codexMode = codexMode,
                            unavailableLabel = unavailableLabel,
                            defaultLabel = tr("Default", "Mặc định"),
                            planLabel = tr("Plan", "Lập kế hoạch"),
                        )
                        SheetGroupCard {
                            val modeStateDesc = if (modeExpanded) tr("Expanded", "Đang mở rộng") else tr("Collapsed", "Đang thu gọn")
                            Row(
                                Modifier.fillMaxWidth()
                                    .heightIn(min = 48.dp)
                                    .clickable(role = Role.Button) { modeExpanded = !modeExpanded }
                                    .semantics { stateDescription = modeStateDesc }
                                    .padding(horizontal = 14.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                ChatGlyph(ChatIcon.Settings, color = palette.subtext, glyphSize = 18.dp)
                                Text(
                                    modeSectionTitle,
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = palette.text,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f),
                                )
                                Text(
                                    modeSummaryLabel,
                                    style = MaterialTheme.typography.labelMedium,
                                    color = when {
                                        modeNeedsAttention -> palette.danger
                                        modeSummaryLabel == unavailableLabel -> palette.subtext
                                        modeIsPlan -> palette.planAccent
                                        else -> palette.accent
                                    },
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.widthIn(max = 160.dp),
                                )
                                ChatGlyph(
                                    if (modeExpanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight,
                                    color = palette.subtext,
                                    glyphSize = 16.dp,
                                )
                            }
                            if (modeExpanded) {
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                if (showAntigravityMode) {
                                    if (agyOptionsError.isNotBlank()) {
                                        Text(agyOptionsError, Modifier.padding(14.dp), style = MaterialTheme.typography.bodySmall, color = palette.danger)
                                    }
                                    if (agyModeRestoreRequired) {
                                        Text(
                                            tr("Choose an execution mode to resume sending.", "Chọn chế độ thực thi để tiếp tục gửi."),
                                            Modifier.padding(horizontal = 14.dp, vertical = 8.dp),
                                            style = MaterialTheme.typography.bodySmall,
                                            color = palette.subtext,
                                        )
                                    }
                                    agyMode?.values?.entries?.forEachIndexed { idx, (value, label) ->
                                        if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                        val isSelected = if (agyPendingMode.isNotBlank() && agyOptionsLoading && agyOptionsError.isBlank()) {
                                            value == agyPendingMode
                                        } else {
                                            value == agyMode.current
                                        }
                                        val canTap = agyCanChange && !agyOptionsLoading && !agyOptionsUncertain && (value != agyMode.current || agyModeRestoreRequired)
                                        SheetActionRow(
                                            title = label,
                                            subtitle = agyMode.descriptions[value],
                                            enabled = if (agyOptionsLoading && agyOptionsError.isBlank()) true else (canTap || isSelected),
                                            selected = isSelected,
                                            accentColor = if (value == "plan") palette.planAccent else palette.accent,
                                            onClick = { if (canTap) onSelectAgyMode(value) },
                                        )
                                    }
                                    if (agyOptionsError.isNotBlank() || (!agyOptionsLoading && (agyMode == null || agyOptionsUncertain))) {
                                        HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                        SheetActionRow(
                                            icon = ChatIcon.Refresh,
                                            title = tr("Refresh modes", "Làm mới chế độ"),
                                            enabled = connected && !agyOptionsLoading,
                                            onClick = onRefreshAgyOptions,
                                        )
                                    }
                                } else {
                                    val effectiveModeEnabled = codexModeEnabled && !codexModeUncertain
                                    if (isNamedModeSection) {
                                        if (modes.isEmpty()) {
                                            Text(
                                                tr("No primary agents reported yet. Refresh status below.", "Chưa có agent chính nào được báo cáo. Hãy làm mới trạng thái bên dưới."),
                                                Modifier.padding(14.dp),
                                                style = MaterialTheme.typography.bodySmall,
                                                color = palette.subtext,
                                            )
                                        } else {
                                            modes.forEachIndexed { idx, option ->
                                                if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                                val isSelected = codexMode == option.id
                                                SheetActionRow(
                                                    title = option.label,
                                                    subtitle = option.subtitleText(),
                                                    enabled = effectiveModeEnabled && !isSelected,
                                                    selected = isSelected,
                                                    accentColor = if (option.id == "plan") palette.planAccent else palette.accent,
                                                    onClick = { onCodexMode(option.id) },
                                                )
                                            }
                                        }
                                        if (codexModeUncertain) {
                                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                            SheetActionRow(
                                                icon = ChatIcon.Refresh,
                                                title = tr("Refresh primary agent", "Làm mới agent chính"),
                                                enabled = connected && !statusLoading,
                                                onClick = onRefreshStatus,
                                            )
                                        }
                                    } else {
                                        listOf("default" to tr("Default", "Mặc định"), "plan" to tr("Plan", "Lập kế hoạch")).forEachIndexed { idx, (modeId, label) ->
                                            if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                            val isSelected = codexMode == modeId
                                            SheetActionRow(
                                                title = label,
                                                enabled = effectiveModeEnabled && !isSelected,
                                                selected = isSelected,
                                                accentColor = if (modeId == "plan") palette.planAccent else palette.accent,
                                                onClick = { onCodexMode(modeId) },
                                            )
                                        }
                                        if (codexModeUncertain) {
                                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                            SheetActionRow(
                                                icon = ChatIcon.Refresh,
                                                title = tr("Refresh mode", "Làm mới chế độ"),
                                                enabled = connected && !statusLoading,
                                                onClick = onRefreshStatus,
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }

                    if (showSessionStatus && selected.isNotBlank()) {
                        val compactSummary = compactSessionStatusSummary(
                            status = status,
                            unavailableLabel = unavailableLabel,
                            antigravity = antigravity,
                            nowLang = appLang,
                        )
                        val hasSummaryMetric = compactSummary != unavailableLabel
                        SheetGroupCard {
                            val statusStateDesc = if (statusExpanded) tr("Expanded", "Đang mở rộng") else tr("Collapsed", "Đang thu gọn")
                            Row(
                                Modifier.fillMaxWidth()
                                    .heightIn(min = 48.dp)
                                    .clickable(role = Role.Button) { statusExpanded = !statusExpanded }
                                    .semantics { stateDescription = statusStateDesc }
                                    .padding(horizontal = 14.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                ChatGlyph(ChatIcon.Activity, color = palette.subtext, glyphSize = 18.dp)
                                Text(
                                    tr("Quota", "Hạn mức"),
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = palette.text,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f),
                                )
                                Text(
                                    compactSummary,
                                    style = MaterialTheme.typography.labelMedium,
                                    color = if (hasSummaryMetric) palette.accent else palette.subtext,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.widthIn(max = 160.dp),
                                )
                                ChatGlyph(
                                    if (statusExpanded) ChatIcon.ChevronDown else ChatIcon.ChevronRight,
                                    color = palette.subtext,
                                    glyphSize = 16.dp,
                                )
                            }
                            if (statusExpanded) {
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                                    if (statusError.isNotBlank()) {
                                        Text(statusError, style = MaterialTheme.typography.bodySmall, color = palette.danger)
                                    }
                                    if (statusLoading && status == null) {
                                        SkeletonLine(0.55f, height = 12.dp)
                                        SkeletonBox(Modifier.fillMaxWidth(), height = 6.dp, shape = CircleShape)
                                        SkeletonLine(0.42f, height = 12.dp)
                                    }
                                    if (status != null) {
                                        var hasSection = false
                                        @Composable
                                        fun nextSectionDivider() {
                                            if (hasSection) {
                                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                            }
                                            hasSection = true
                                        }
                                        if (status.quotaGroups.isNotEmpty()) {
                                            status.quotaGroups.forEach { group ->
                                                nextSectionDivider()
                                                Text(group.name, style = MaterialTheme.typography.labelMedium, color = palette.subtext)
                                                SheetQuotaBar(tr("5h limit", "Hạn mức 5 giờ"), group.primary)
                                                SheetQuotaBar(tr("Weekly limit", "Hạn mức tuần"), group.secondary)
                                            }
                                        } else if (!antigravity || status.primaryLimit != null || status.secondaryLimit != null) {
                                            val fiveHour = status.usageWindow(5 * 60L)
                                            val weekly = status.usageWindow(7 * 24 * 60L)
                                            if (fiveHour != null || weekly != null) {
                                                nextSectionDivider()
                                                SheetQuotaBar(tr("5h limit", "Hạn mức 5 giờ"), fiveHour)
                                                SheetQuotaBar(tr("Weekly limit", "Hạn mức tuần"), weekly)
                                            }
                                        }
                                        if (status.planType.isNotBlank()) {
                                            nextSectionDivider()
                                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                                                Text(tr("Plan", "Gói"), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                                                Text(status.planType, style = MaterialTheme.typography.bodySmall, color = palette.text)
                                            }
                                        }
                                        status.creditsRemaining?.let { credits ->
                                            nextSectionDivider()
                                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                                                Text(tr("AI credits", "Tín dụng AI"), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                                                Text(tr("${number(credits.toLong())} left", "Còn ${number(credits.toLong())}"), style = MaterialTheme.typography.bodySmall, color = palette.text)
                                            }
                                        }
                                        if (status.workspace.isNotBlank()) {
                                            nextSectionDivider()
                                            Text("Workspace: ${status.workspace}", style = MaterialTheme.typography.labelSmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        }
                                        if (!hasSection && statusError.isBlank()) {
                                            Text(
                                                tr("No quota limits reported yet.", "Chưa có dữ liệu hạn mức."),
                                                style = MaterialTheme.typography.bodySmall,
                                                color = palette.subtext,
                                            )
                                        }
                                    }
                                }
                                HorizontalDivider(thickness = 0.5.dp, color = hairline)
                                SheetActionRow(
                                    icon = ChatIcon.Refresh,
                                    title = tr("Refresh status", "Làm mới trạng thái"),
                                    enabled = connected && !statusLoading,
                                    onClick = onRefreshStatus,
                                )
                            }
                        }
                    }

                    if (showSubagentsRow) {
                        SheetGroupCard {
                            SheetActionRow(
                                icon = ChatIcon.Activity,
                                title = tr("Subagents", "Tác nhân phụ"),
                                value = subagentsBadge,
                                showChevron = true,
                                onClick = { onDismiss(); onOpenSubagents() },
                            )
                        }
                    }

                    SheetGroupCard(label = host.ifBlank { tr("Host", "Máy chủ") }) {
                        if (onHome != null) {
                            SheetActionRow(
                                icon = ChatIcon.Computer,
                                title = tr("All hosts", "Tất cả máy chủ"),
                                showChevron = true,
                                onClick = { onDismiss(); onHome() },
                            )
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                        }
                        if (showAgentsOrchestrator) {
                            SheetActionRow(
                                icon = ChatIcon.Account,
                                title = tr("Agents & Orchestrator", "Agent & Điều phối"),
                                subtitle = tr("Auth status, accounts & roles", "Trạng thái xác thực, tài khoản & vai trò"),
                                value = agentsOrchestratorBadge,
                                showChevron = true,
                                onClick = { onDismiss(); onOpenAgentsOrchestrator() },
                            )
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                        }
                        SheetActionRow(
                            icon = ChatIcon.Settings,
                            title = tr("Connection settings", "Cài đặt kết nối"),
                            showChevron = true,
                            onClick = { onDismiss(); onConnection() },
                        )
                        if (onAppSettings != null) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            SheetActionRow(
                                icon = ChatIcon.Settings,
                                title = tr("App settings", "Cài đặt ứng dụng"),
                                showChevron = true,
                                onClick = { onDismiss(); onAppSettings() },
                            )
                        }
                        if (crashLog != null) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            SheetActionRow(
                                icon = ChatIcon.Error,
                                title = tr("Last crash log", "Nhật ký lỗi gần nhất"),
                                showChevron = true,
                                onClick = { showCrashLog = true },
                            )
                        }
                        if (connected || connecting) {
                            HorizontalDivider(thickness = 0.5.dp, color = hairline)
                            SheetActionRow(
                                icon = ChatIcon.Disconnect,
                                title = tr("Disconnect", "Ngắt kết nối"),
                                destructive = true,
                                onClick = { onDismiss(); onDisconnect() },
                            )
                        }
                    }

                    // Keep insights below Host card so core rows stay above the fold and never shift during option sync.
                    if (sessionInsights != null && selected.isNotBlank()) {
                        SessionInsightsCard(insights = sessionInsights)
                    }
                }
                }
                ModexGlassTopBar(
                    modifier = Modifier
                        .align(Alignment.TopCenter)
                        .onSizeChanged { topBarHeightPx = it.height },
                    applyStatusBarPadding = true,
                    applyHorizontalCutoutPadding = true,
                ) {
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 52.dp).padding(start = 16.dp, end = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        AgentLogo(agentId, size = 20.dp)
                        Text(
                            agentLabel,
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f).semantics { heading() },
                        )
                        TextButton(onClick = onDismiss) {
                            Text(tr("Done", "Xong"), color = palette.accent)
                        }
                    }
                }
            }
            }
        }
    }
    if (showExportDialog && supportsDownloadExport) {
        val previewName = remember(showExportDialog, selected) { exportTranscriptFilename() }
        ModexAlertDialog(
            onDismissRequest = { if (!exportBusy) showExportDialog = false },
            title = { Text(tr("Export Markdown", "Xuất Markdown")) },
            text = {
                Text(
                    previewName,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            },
            confirmButton = {
                Button(
                    enabled = !exportBusy,
                    modifier = Modifier.heightIn(min = 48.dp),
                    onClick = { launchShareExport() },
                ) {
                    Text(tr("Share", "Chia sẻ"))
                }
            },
            dismissButton = {
                OutlinedButton(
                    enabled = !exportBusy,
                    modifier = Modifier.heightIn(min = 48.dp),
                    onClick = { launchDownloadExport() },
                ) {
                    Text(tr("Save to Downloads", "Lưu vào Tải xuống"))
                }
            },
        )
    }
    val savedCrashLog = crashLog
    if (showCrashLog && savedCrashLog != null) {
        CrashLogDialog(
            log = savedCrashLog,
            onCopy = { copyCrashLog(context, savedCrashLog) },
            onClear = {
                CrashLog.clear(context)
                crashLog = null
                showCrashLog = false
            },
            onDismiss = { showCrashLog = false },
        )
    }
}

@Composable
private fun SheetQuotaBar(label: String, window: RateLimitWindow?) {
    val palette = LocalModexPalette.current
    val remaining = window?.remainingPercent()
    val reset = window?.resetsAt?.takeIf { it in 1..Long.MAX_VALUE / 1000 }?.let {
        java.text.DateFormat.getDateTimeInstance(java.text.DateFormat.SHORT, java.text.DateFormat.SHORT)
            .format(java.util.Date(it * 1000))
    }
    Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            Text(label, style = MaterialTheme.typography.bodySmall, color = palette.text)
            Text(
                remaining?.let { tr("$it% left", "Còn $it%") } ?: tr("Unavailable", "Không khả dụng"),
                style = MaterialTheme.typography.bodySmall,
                color = if (remaining != null) palette.accent else palette.subtext,
            )
        }
        if (remaining != null) {
            LinearProgressIndicator(
                progress = { remaining / 100f },
                modifier = Modifier.fillMaxWidth(),
                color = if (remaining <= 15) palette.danger else palette.accent,
                trackColor = palette.base,
                gapSize = 0.dp,
                drawStopIndicator = {},
            )
        }
        if (reset != null) {
            Text(tr("Resets $reset", "Đặt lại lúc $reset"), style = MaterialTheme.typography.labelSmall, color = palette.subtext)
        }
    }
}
