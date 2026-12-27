package dev.modex

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay

internal enum class WorkspaceGitTab {
    CHANGES,
    BRANCHES,
    STASHES,
}

internal fun buildDraftCommitPrompt(stagedPaths: List<String>): String {
    val paths = stagedPaths.map { it.trim() }.filter { it.isNotEmpty() }.distinct()
    val listed = paths.take(25)
    val extra = paths.size - listed.size
    val fileList = buildString {
        listed.forEach { appendLine("- $it") }
        if (extra > 0) appendLine("- …and $extra more staged files")
    }.trimEnd()
    return if (fileList.isNotEmpty()) {
        "Draft a concise Conventional Commit message (subject <= 72 chars plus optional short body) for these staged files:\n$fileList\n\nInspect `git diff --cached` and reply with the commit message only — do not run `git commit`."
    } else {
        "Draft a concise Conventional Commit message for the currently staged changes (`git diff --cached`). Reply with the commit message only — do not run `git commit`."
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun WorkspaceGitSheet(
    connected: Boolean,
    sessionBusy: Boolean,
    hasPendingDecision: Boolean,
    git: WorkspaceGitBindings,
    onDraftCommitWithAgent: ((List<String>) -> Unit)? = null,
    onDismiss: () -> Unit,
    initialTab: WorkspaceGitTab = WorkspaceGitTab.CHANGES,
) {
    val palette = LocalModexPalette.current
    val appLang = LocalAppLanguage.current
    val hairline = softHairline(palette)
    val status = git.status

    var selectedTab by rememberSaveable { mutableStateOf(initialTab) }
    var commitMessage by rememberSaveable { mutableStateOf("") }
    var commitSignoff by rememberSaveable { mutableStateOf(false) }

    var showPushConfirm by remember { mutableStateOf(false) }
    var showNewBranchDialog by remember { mutableStateOf(false) }
    var newBranchInput by remember { mutableStateOf("") }
    var pendingCheckoutBranch by remember { mutableStateOf<String?>(null) }
    var showSaveStashDialog by remember { mutableStateOf(false) }
    var stashMessageInput by remember { mutableStateOf("") }
    var stashIncludeUntracked by remember { mutableStateOf(true) }
    var pendingDropStash by remember { mutableStateOf<GitStashItem?>(null) }

    LaunchedEffect(git.commitSuccessNonce) {
        if (git.commitSuccessNonce > 0) {
            commitMessage = ""
        }
    }

    LaunchedEffect(selectedTab, connected, status?.isRepo) {
        if (!connected || status?.isRepo == false) return@LaunchedEffect
        when (selectedTab) {
            WorkspaceGitTab.BRANCHES ->
                if (git.branchesResult == null && !git.branchesLoading) git.onRefreshBranches()
            WorkspaceGitTab.STASHES ->
                if (git.stashesResult == null && !git.stashesLoading) git.onRefreshStashes()
            WorkspaceGitTab.CHANGES -> Unit
        }
    }

    val canWrite = canMutateGit(
        connected = connected,
        supported = true,
        switching = false,
        sessionBusy = sessionBusy,
        hasPendingDecision = hasPendingDecision,
        mutating = git.mutating,
        status = status,
    )

    val busyBanner = when {
        !connected -> tr(
            "Disconnected — reconnect before changing Git state.",
            "Đã mất kết nối — kết nối lại trước khi thao tác Git.",
        )
        status?.busyReason?.isNotBlank() == true -> status.busyReason
        hasPendingDecision -> tr(
            "Resolve pending approvals or questions before modifying files or branches.",
            "Hãy xử lý yêu cầu duyệt hoặc câu hỏi đang chờ trước khi thay đổi tệp/nhánh.",
        )
        sessionBusy -> tr(
            "Turn in progress — read-only browsing stays available while writes are paused.",
            "Lượt chạy đang hoạt động — bạn vẫn xem được diff, nhánh và stash ở chế độ chỉ đọc.",
        )
        else -> ""
    }

    if (showPushConfirm && status != null) {
        val hasUpstream = status.upstream.isNotBlank()
        val branchDisplay = status.branch.ifBlank { tr("current branch", "nhánh hiện tại") }
        val targetDisplay = status.upstream.ifBlank { "origin/$branchDisplay (-u)" }
        ModexAlertDialog(
            onDismissRequest = { showPushConfirm = false },
            title = {
                Text(
                    if (hasUpstream) tr("Push branch to remote?", "Push nhánh lên remote?")
                    else tr("Publish branch with -u?", "Publish nhánh mới kèm -u?"),
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        tr(
                            "Push $branchDisplay to $targetDisplay.",
                            "Push $branchDisplay lên $targetDisplay.",
                        ),
                        style = MaterialTheme.typography.bodyMedium,
                        color = palette.text,
                    )
                    if (status.ahead > 0) {
                        Text(
                            tr(
                                "${status.ahead} local commit(s) ready to upload.",
                                "Có ${status.ahead} commit mới sẵn sàng tải lên.",
                            ),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.accent,
                        )
                    } else if (hasUpstream && status.behind == 0) {
                        Text(
                            tr(
                                "Branch appears up to date with upstream.",
                                "Nhánh hiện có vẻ đã đồng bộ với upstream.",
                            ),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                    }
                    if (status.stagedFiles.isNotEmpty() || status.unstagedFiles.isNotEmpty()) {
                        Text(
                            tr(
                                "Uncommitted changes stay local and are not pushed.",
                                "Các thay đổi chưa commit sẽ chỉ nằm trên máy, không được push.",
                            ),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.warning,
                        )
                    }
                }
            },
            confirmButton = {
                Button(
                    onClick = {
                        showPushConfirm = false
                        git.onPush(!hasUpstream)
                    },
                    enabled = canWrite,
                ) {
                    Text(if (hasUpstream) tr("Push", "Push") else tr("Publish", "Publish"))
                }
            },
            dismissButton = {
                TextButton(onClick = { showPushConfirm = false }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }

    if (showNewBranchDialog) {
        val trimmedName = newBranchInput.trim()
        val isInvalid = trimmedName.isNotEmpty() && !isValidLocalBranchName(trimmedName)
        ModexAlertDialog(
            onDismissRequest = { showNewBranchDialog = false },
            title = { Text(tr("Create & switch branch", "Tạo & chuyển nhánh mới")) },
            text = {
                ModexTextField(
                    label = tr("Branch name", "Tên nhánh"),
                    value = newBranchInput,
                    onValueChange = { newBranchInput = it },
                    placeholder = "feat/my-change",
                    monospace = true,
                    isError = isInvalid,
                    supportingText = if (isInvalid) {
                        tr(
                            "Invalid branch name. Avoid spaces, '..', or special characters.",
                            "Tên nhánh không hợp lệ. Tránh khoảng trắng, '..' hoặc ký tự đặc biệt.",
                        )
                    } else {
                        tr(
                            "Creates a local branch from HEAD and switches to it.",
                            "Tạo nhánh cục bộ từ HEAD hiện tại rồi chuyển sang ngay.",
                        )
                    },
                )
            },
            confirmButton = {
                Button(
                    onClick = {
                        showNewBranchDialog = false
                        git.onCheckoutBranch(trimmedName, true)
                    },
                    enabled = canWrite && isValidLocalBranchName(trimmedName),
                ) {
                    Text(tr("Create", "Tạo nhánh"))
                }
            },
            dismissButton = {
                TextButton(onClick = { showNewBranchDialog = false }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }

    pendingCheckoutBranch?.let { targetBranch ->
        ModexAlertDialog(
            onDismissRequest = { pendingCheckoutBranch = null },
            title = { Text(tr("Switch branch?", "Chuyển sang nhánh này?")) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        targetBranch,
                        style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
                        fontWeight = FontWeight.SemiBold,
                        color = palette.accent,
                    )
                    Text(
                        tr(
                            "Git refuses switching if uncommitted edits would conflict.",
                            "Git sẽ từ chối đổi nhánh nếu tệp đang sửa bị đè bởi nhánh đích.",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
            },
            confirmButton = {
                Button(
                    onClick = {
                        pendingCheckoutBranch = null
                        git.onCheckoutBranch(targetBranch, false)
                    },
                    enabled = canWrite,
                ) {
                    Text(tr("Switch", "Chuyển"))
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingCheckoutBranch = null }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }

    if (showSaveStashDialog) {
        ModexAlertDialog(
            onDismissRequest = { showSaveStashDialog = false },
            title = { Text(tr("Save changes to stash", "Lưu thay đổi vào stash")) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    ModexTextField(
                        label = tr("Message (optional)", "Ghi chú (tuỳ chọn)"),
                        value = stashMessageInput,
                        onValueChange = { stashMessageInput = it },
                        placeholder = tr("WIP: temporary save", "WIP: lưu tạm công việc"),
                    )
                    SheetSwitchRow(
                        title = tr("Include untracked files", "Kèm tệp mới chưa theo dõi (-u)"),
                        checked = stashIncludeUntracked,
                        onCheckedChange = { stashIncludeUntracked = it },
                    )
                }
            },
            confirmButton = {
                Button(
                    onClick = {
                        showSaveStashDialog = false
                        git.onStashAction("save", stashMessageInput, "", stashIncludeUntracked, false)
                        stashMessageInput = ""
                    },
                    enabled = canWrite,
                ) {
                    Text(tr("Save stash", "Lưu stash"))
                }
            },
            dismissButton = {
                TextButton(onClick = { showSaveStashDialog = false }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }

    pendingDropStash?.let { stashItem ->
        ModexAlertDialog(
            onDismissRequest = { pendingDropStash = null },
            title = { Text(tr("Drop stash permanently?", "Xóa vĩnh viễn stash này?")) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        "${stashItem.ref} · ${stashItem.message}",
                        style = MaterialTheme.typography.bodyMedium,
                        fontWeight = FontWeight.Medium,
                        color = palette.text,
                    )
                    Text(
                        tr(
                            "This cannot be undone cleanly once dropped from the reflog.",
                            "Thao tác xóa stash không thể hoàn tác trực tiếp trong bảng Git.",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.danger,
                    )
                }
            },
            confirmButton = {
                FilledTonalButton(
                    onClick = {
                        pendingDropStash = null
                        git.onStashAction("drop", "", stashItem.ref, false, true)
                    },
                    enabled = canWrite,
                    colors = androidx.compose.material3.ButtonDefaults.filledTonalButtonColors(
                        containerColor = palette.danger.copy(alpha = if (palette.isDark) 0.22f else 0.14f),
                        contentColor = palette.danger,
                    ),
                ) {
                    Text(tr("Drop stash", "Xóa stash"))
                }
            },
            dismissButton = {
                TextButton(onClick = { pendingDropStash = null }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }

    ModexBottomSheet(
        title = tr("Git", "Git"),
        onDismiss = onDismiss,
        trailing = {
            Row(verticalAlignment = Alignment.CenterVertically) {
                ModexHeaderCircleButton(
                    icon = ChatIcon.Refresh,
                    description = tr("Refresh Git status", "Làm mới trạng thái Git"),
                    enabled = connected && !git.mutating,
                    onClick = {
                        git.onRefreshStatus()
                        when (selectedTab) {
                            WorkspaceGitTab.BRANCHES -> git.onRefreshBranches()
                            WorkspaceGitTab.STASHES -> git.onRefreshStashes()
                            WorkspaceGitTab.CHANGES -> Unit
                        }
                    },
                )
                TextButton(onClick = onDismiss) {
                    Text(tr("Done", "Xong"), color = palette.accent)
                }
            }
        },
    ) {
        Box(
            Modifier
                .fillMaxWidth()
                .weight(1f, fill = false),
        ) {
            Column(
                Modifier.fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                if (status != null && status.isRepo) {
                    GitBranchSummaryStrip(status = status, palette = palette, appLang = appLang)
                } else if (git.statusLoading && status == null) {
                    val pulse = rememberSkeletonPulse("gitHeaderSkeleton")
                    SkeletonBox(Modifier.fillMaxWidth().padding(vertical = 2.dp), height = 34.dp, shape = CircleShape)
                }

                val changesCount = status?.totalChangesCount ?: 0
                val stashCount = status?.stashCount ?: git.stashesResult?.stashes?.size ?: 0
                if (status == null || status.isRepo) {
                    ModexSegmentedControl(
                        options = listOf(
                            WorkspaceGitTab.CHANGES to if (changesCount > 0) tr("Changes ($changesCount)", "Thay đổi ($changesCount)") else tr("Changes", "Thay đổi"),
                            WorkspaceGitTab.BRANCHES to tr("Branches", "Nhánh"),
                            WorkspaceGitTab.STASHES to if (stashCount > 0) tr("Stashes ($stashCount)", "Stash ($stashCount)") else tr("Stashes", "Stash"),
                        ),
                        selected = selectedTab,
                        onSelect = { selectedTab = it },
                        compact = true,
                    )
                }

                Column(
                    Modifier.weight(1f, fill = false)
                        .fillMaxWidth()
                        .verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    if (busyBanner.isNotBlank() && (status == null || status.isRepo)) {
                        GitNoticeBanner(
                            title = tr("Read-only mode", "Chế độ chỉ đọc"),
                            body = busyBanner,
                            tint = palette.warning,
                            palette = palette,
                        )
                    }

                    if (git.statusError.isNotBlank()) {
                        SheetErrorBox(git.statusError)
                    }
                    if (git.actionError.isNotBlank()) {
                        SheetErrorBox(git.actionError)
                    }
                    if (git.actionSuccess.isNotBlank()) {
                        val successShape = RoundedCornerShape(10.dp)
                        Surface(
                            color = modexGlassSurfaceColor(palette.mantle, palette),
                            shape = successShape,
                            border = modexGlassBorder(palette, accent = palette.success.copy(alpha = 0.55f)),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Row(
                                Modifier
                                    .fillMaxWidth()
                                    .modexGlassSheen(successShape, palette)
                                    .padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(
                                    git.actionSuccess,
                                    Modifier.weight(1f).padding(vertical = 6.dp),
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.success,
                                )
                                IconButton(onClick = git.onClearFeedback) {
                                    ChatGlyph(ChatIcon.Close, tr("Dismiss", "Đóng"), color = palette.subtext, glyphSize = 16.dp)
                                }
                            }
                        }
                    }

                    when {
                        git.statusLoading && status == null -> {
                            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                repeat(3) {
                                    SkeletonCard(lines = listOf(0.62f, 0.38f), contentDesc = tr("Inspecting repository", "Đang kiểm tra repo"))
                                }
                            }
                        }

                        git.statusError.isNotBlank() && status == null -> {
                            OutlinedButton(onClick = git.onRefreshStatus, enabled = connected) {
                                Text(tr("Retry", "Thử lại"))
                            }
                        }

                        status != null && !status.isRepo -> {
                            SheetGroupCard {
                                Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                    Text(
                                        gitUnsupportedReasonTitle(status.unsupportedReason, appLang),
                                        style = MaterialTheme.typography.titleSmall,
                                        fontWeight = FontWeight.SemiBold,
                                        color = palette.text,
                                    )
                                    Text(
                                        gitUnsupportedReasonBody(status.unsupportedReason, appLang),
                                        style = MaterialTheme.typography.bodySmall,
                                        color = palette.subtext,
                                    )
                                }
                            }
                        }

                        status != null -> {
                            when (selectedTab) {
                                WorkspaceGitTab.CHANGES -> GitChangesTabContent(
                                    status = status,
                                    canReadDiff = connected,
                                    canWrite = canWrite,
                                    commitMessage = commitMessage,
                                    onCommitMessageChange = { commitMessage = it },
                                    commitSignoff = commitSignoff,
                                    onSignoffChange = { commitSignoff = it },
                                    onOpenDiff = { entry -> git.onLoadFileDiff(entry.path, entry.staged) },
                                    onStageFile = { entry -> git.onStageFiles(listOf(entry.path), false, entry.staged) },
                                    onStageAll = { unstage -> git.onStageFiles(emptyList(), true, unstage) },
                                    onCommit = { git.onCommitStaged(commitMessage, commitSignoff) },
                                    onDraftCommitWithAgent = onDraftCommitWithAgent,
                                    onRequestPush = { showPushConfirm = true },
                                    palette = palette,
                                    hairline = hairline,
                                )
                                WorkspaceGitTab.BRANCHES -> GitBranchesTabContent(
                                    result = git.branchesResult,
                                    loading = git.branchesLoading,
                                    error = git.branchesError,
                                    connected = connected,
                                    canWrite = canWrite,
                                    onOpenNewBranch = {
                                        newBranchInput = ""
                                        showNewBranchDialog = true
                                    },
                                    onSelectBranch = { branch ->
                                        if (!branch.current) pendingCheckoutBranch = branch.name
                                    },
                                    onRetry = git.onRefreshBranches,
                                    palette = palette,
                                    hairline = hairline,
                                )
                                WorkspaceGitTab.STASHES -> GitStashesTabContent(
                                    result = git.stashesResult,
                                    loading = git.stashesLoading,
                                    error = git.stashesError,
                                    connected = connected,
                                    canSave = canWrite && status.totalChangesCount > 0,
                                    canWrite = canWrite,
                                    onOpenSaveStash = { showSaveStashDialog = true },
                                    onApply = { item -> git.onStashAction("apply", "", item.ref, false, false) },
                                    onPop = { item -> git.onStashAction("pop", "", item.ref, false, false) },
                                    onRequestDrop = { item -> pendingDropStash = item },
                                    onRetry = git.onRefreshStashes,
                                    palette = palette,
                                    hairline = hairline,
                                )
                            }
                        }
                    }
                }
            }
            if (git.mutating) {
                LinearProgressIndicator(
                    Modifier
                        .fillMaxWidth()
                        .height(2.dp)
                        .align(Alignment.TopCenter)
                        .offset(y = (-7).dp),
                    color = palette.accent,
                    trackColor = palette.hairline.copy(alpha = 0.25f),
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun GitBranchSummaryStrip(
    status: WorkspaceGitStatus,
    palette: ModexPalette,
    appLang: ResolvedLanguage,
) {
    val branchLabel = when {
        status.detached -> "HEAD @ ${status.headOid.take(7).ifBlank { "detached" }}"
        status.branch.isNotBlank() -> status.branch
        else -> tr("Unborn branch", "Nhánh mới khởi tạo")
    }
    val stripShape = RoundedCornerShape(10.dp)
    Surface(
        color = modexGlassSurfaceColor(palette.mantle, palette),
        shape = stripShape,
        border = modexGlassBorder(palette),
        modifier = Modifier.fillMaxWidth(),
    ) {
        FlowRow(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(stripShape, palette)
                .padding(horizontal = 12.dp, vertical = 8.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                modifier = Modifier.align(Alignment.CenterVertically),
            ) {
                ChatGlyph(ChatIcon.Fork, color = palette.accent, glyphSize = 15.dp)
                Text(
                    branchLabel,
                    style = MaterialTheme.typography.labelLarge.copy(fontFamily = FontFamily.Monospace),
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (status.ahead > 0) {
                GitStatusPill("↑${status.ahead}", palette.success, palette, Modifier.align(Alignment.CenterVertically))
            }
            if (status.behind > 0) {
                GitStatusPill("↓${status.behind}", palette.warning, palette, Modifier.align(Alignment.CenterVertically))
            }
            if (status.upstream.isBlank() && !status.detached) {
                GitStatusPill(tr("local only", "chưa upstream"), palette.subtext, palette, Modifier.align(Alignment.CenterVertically))
            }
            if (status.operationState.isNotBlank()) {
                GitStatusPill(
                    gitOperationStateLabel(status.operationState, appLang),
                    palette.warning,
                    palette,
                    Modifier.align(Alignment.CenterVertically),
                )
            }
        }
    }
}

@Composable
private fun GitNoticeBanner(
    title: String,
    body: String,
    tint: Color,
    palette: ModexPalette,
) {
    val bannerShape = RoundedCornerShape(10.dp)
    Surface(
        color = modexGlassSurfaceColor(palette.mantle, palette),
        shape = bannerShape,
        border = modexGlassBorder(palette, accent = tint.copy(alpha = 0.5f)),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(
            Modifier
                .modexGlassSheen(bannerShape, palette)
                .padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(3.dp),
        ) {
            Text(title, style = MaterialTheme.typography.labelMedium, fontWeight = FontWeight.SemiBold, color = tint)
            Text(body, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
        }
    }
}

@Composable
private fun GitStatusPill(
    label: String,
    color: Color,
    palette: ModexPalette,
    modifier: Modifier = Modifier,
) {
    val pillShape = RoundedCornerShape(8.dp)
    Surface(
        color = modexGlassSurfaceColor(palette.surface, palette),
        shape = pillShape,
        border = modexGlassBorder(palette, accent = color.copy(alpha = 0.55f)),
        modifier = modifier,
    ) {
        Text(
            label,
            Modifier
                .modexGlassSheen(pillShape, palette)
                .padding(horizontal = 7.dp, vertical = 2.dp),
            style = MaterialTheme.typography.labelSmall,
            color = color,
            maxLines = 1,
            softWrap = false,
        )
    }
}

@Composable
private fun GitChangesTabContent(
    status: WorkspaceGitStatus,
    canReadDiff: Boolean,
    canWrite: Boolean,
    commitMessage: String,
    onCommitMessageChange: (String) -> Unit,
    commitSignoff: Boolean,
    onSignoffChange: (Boolean) -> Unit,
    onOpenDiff: (GitFileEntry) -> Unit,
    onStageFile: (GitFileEntry) -> Unit,
    onStageAll: (Boolean) -> Unit,
    onCommit: () -> Unit,
    onDraftCommitWithAgent: ((List<String>) -> Unit)? = null,
    onRequestPush: () -> Unit,
    palette: ModexPalette,
    hairline: Color,
) {
    if (status.hasConflicts) {
        SheetErrorBox(
            tr(
                "Unmerged conflicts detected. Resolve conflict markers before committing.",
                "Đang có xung đột merge. Cần xử lý xong trước khi commit.",
            ),
        )
    }

    if (status.stagedFiles.isEmpty() && status.unstagedFiles.isEmpty()) {
        SheetGroupCard {
            Text(
                tr("Working tree clean — no modified or untracked files.", "Thư mục làm việc sạch — chưa có tệp thay đổi."),
                Modifier.padding(14.dp),
                style = MaterialTheme.typography.bodySmall,
                color = palette.subtext,
            )
        }
    }

    if (status.stagedFiles.isNotEmpty()) {
        GitFileSectionHeader(
            title = tr("Staged (${status.stagedFiles.size})", "Đã stage (${status.stagedFiles.size})"),
            actionLabel = tr("Unstage all", "Bỏ stage hết"),
            enabled = canWrite,
            onAction = { onStageAll(true) },
            palette = palette,
        )
        SheetGroupCard {
            status.stagedFiles.forEachIndexed { idx, entry ->
                if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = hairline)
                GitFileChangeRow(
                    entry = entry,
                    canOpen = canReadDiff,
                    canToggleStage = canWrite,
                    onOpen = { onOpenDiff(entry) },
                    onToggleStage = { onStageFile(entry) },
                    palette = palette,
                )
            }
        }
    }

    if (status.unstagedFiles.isNotEmpty()) {
        GitFileSectionHeader(
            title = tr("Changes (${status.unstagedFiles.size})", "Chưa stage (${status.unstagedFiles.size})"),
            actionLabel = tr("Stage all", "Stage hết"),
            enabled = canWrite,
            onAction = { onStageAll(false) },
            palette = palette,
        )
        SheetGroupCard {
            status.unstagedFiles.forEachIndexed { idx, entry ->
                if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = hairline)
                GitFileChangeRow(
                    entry = entry,
                    canOpen = canReadDiff,
                    canToggleStage = canWrite,
                    onOpen = { onOpenDiff(entry) },
                    onToggleStage = { onStageFile(entry) },
                    palette = palette,
                )
            }
        }
    }

    if (status.truncated) {
        Text(
            tr("Showing first entries; additional files were truncated.", "Chỉ hiển thị phần đầu danh sách do có quá nhiều tệp thay đổi."),
            style = MaterialTheme.typography.labelSmall,
            color = palette.subtext,
            modifier = Modifier.padding(horizontal = 4.dp),
        )
    }

    SheetGroupCard(label = tr("Commit & Push", "Commit & Đẩy lên")) {
        Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            ModexTextField(
                label = tr("Commit message", "Nội dung commit"),
                value = commitMessage,
                onValueChange = onCommitMessageChange,
                placeholder = tr("feat: describe what changed", "feat: mô tả ngắn thay đổi"),
                singleLine = false,
                maxLines = 4,
                enabled = canWrite && !status.hasConflicts,
            )
        }
        HorizontalDivider(thickness = 0.5.dp, color = hairline)
        SheetSwitchRow(
            title = tr("Sign-off (-s)", "Ký tên (-s)"),
            checked = commitSignoff,
            onCheckedChange = onSignoffChange,
            enabled = canWrite,
        )
        HorizontalDivider(thickness = 0.5.dp, color = hairline)
        Column(
            Modifier.fillMaxWidth().padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                val canCommitNow = canWrite && status.canCommit && commitMessage.trim().isNotEmpty()
                val hasUpstream = status.upstream.isNotBlank()
                val canPushNow = canWrite && !status.detached && !status.unborn && !status.hasConflicts
                Button(
                    onClick = onCommit,
                    enabled = canCommitNow,
                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                ) {
                    Text(tr("Commit", "Commit"), maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                FilledTonalButton(
                    onClick = onRequestPush,
                    enabled = canPushNow,
                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                ) {
                    Text(
                        if (hasUpstream) tr("Push", "Push") else tr("Publish", "Publish"),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            if (onDraftCommitWithAgent != null) {
                OutlinedButton(
                    onClick = { onDraftCommitWithAgent(status.stagedFiles.map { it.path }) },
                    enabled = status.stagedFiles.isNotEmpty(),
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
                ) {
                    Text(
                        tr("Draft commit with Agent", "Soạn commit với Agent"),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

@Composable
private fun GitFileSectionHeader(
    title: String,
    actionLabel: String,
    enabled: Boolean,
    onAction: () -> Unit,
    palette: ModexPalette,
) {
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(title, style = MaterialTheme.typography.labelMedium, color = palette.subtext)
        TextButton(
            onClick = onAction,
            enabled = enabled,
            contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp),
        ) {
            Text(actionLabel, style = MaterialTheme.typography.labelMedium, color = if (enabled) palette.accent else palette.subtext.copy(alpha = 0.45f))
        }
    }
}

@Composable
private fun GitFileChangeRow(
    entry: GitFileEntry,
    canOpen: Boolean,
    canToggleStage: Boolean,
    onOpen: () -> Unit,
    onToggleStage: () -> Unit,
    palette: ModexPalette,
) {
    val fileName = entry.path.substringAfterLast('/')
    val parentDir = entry.path.substringBeforeLast('/', "")
    val subtitle = when {
        entry.oldPath.isNotBlank() -> "${entry.oldPath} → ${entry.path}"
        parentDir.isNotBlank() -> parentDir
        else -> ""
    }
    val statusTint = when (entry.status) {
        "A", "?" -> palette.success
        "D", "U" -> palette.danger
        "R", "C" -> palette.accent
        else -> palette.warning
    }
    val toggleInteraction = remember { MutableInteractionSource() }
    val togglePressed by toggleInteraction.collectModexPressedAsState(canToggleStage)
    val rowInteraction = remember { MutableInteractionSource() }
    val rowPressed by rowInteraction.collectModexPressedAsState(canOpen)
    val rowBg = if (rowPressed && canOpen) pressedContainerColor(palette.surface, palette) else Color.Transparent

    Row(
        Modifier.fillMaxWidth()
            .background(rowBg)
            .clickable(
                enabled = canOpen,
                interactionSource = rowInteraction,
                indication = null,
                role = Role.Button,
                onClick = onOpen,
            )
            .padding(start = 12.dp, end = 4.dp, top = 6.dp, bottom = 6.dp)
            .heightIn(min = 44.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        val badgeShape = RoundedCornerShape(6.dp)
        Surface(
            color = statusTint.copy(alpha = if (palette.isDark) 0.18f else 0.12f),
            shape = badgeShape,
            border = modexGlassBorder(palette, accent = statusTint.copy(alpha = 0.55f)),
            modifier = Modifier.size(26.dp),
        ) {
            Box(Modifier.modexGlassSheen(badgeShape, palette), contentAlignment = Alignment.Center) {
                Text(
                    entry.status,
                    style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                    fontWeight = FontWeight.Bold,
                    color = statusTint,
                )
            }
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(
                fileName,
                style = MaterialTheme.typography.bodyMedium,
                fontWeight = FontWeight.Medium,
                color = palette.text,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (subtitle.isNotBlank()) {
                Text(
                    subtitle,
                    style = MaterialTheme.typography.labelSmall,
                    color = palette.subtext,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (entry.binary) {
            Text("BIN", style = MaterialTheme.typography.labelSmall, color = palette.subtext)
        } else if (entry.added > 0 || entry.removed > 0) {
            Row(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                if (entry.added > 0) {
                    Text("+${entry.added}", style = MaterialTheme.typography.labelSmall, color = palette.success)
                }
                if (entry.removed > 0) {
                    Text("-${entry.removed}", style = MaterialTheme.typography.labelSmall, color = palette.danger)
                }
            }
        }
        val toggleLabel = if (entry.staged) {
            tr("Unstage ${entry.path}", "Bỏ stage ${entry.path}")
        } else {
            tr("Stage ${entry.path}", "Stage ${entry.path}")
        }
        Box(
            Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp)
                .clip(RoundedCornerShape(10.dp))
                .clickable(
                    enabled = canToggleStage,
                    interactionSource = toggleInteraction,
                    indication = null,
                    role = Role.Button,
                    onClick = onToggleStage,
                )
                .semantics { contentDescription = toggleLabel },
            contentAlignment = Alignment.Center,
        ) {
            val btnColor = modexGlassSurfaceColor(cardControlSurfaceColor(palette), palette)
            val toggleShape = RoundedCornerShape(8.dp)
            Surface(
                color = if (togglePressed && canToggleStage) pressedContainerColor(btnColor, palette) else btnColor,
                shape = toggleShape,
                border = modexGlassBorder(palette),
                modifier = Modifier.size(30.dp),
            ) {
                Box(Modifier.modexGlassSheen(toggleShape, palette), contentAlignment = Alignment.Center) {
                    Text(
                        if (entry.staged) "−" else "+",
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.Bold,
                        color = if (canToggleStage) palette.accent else palette.subtext.copy(alpha = 0.45f),
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun GitBranchesTabContent(
    result: WorkspaceGitBranchesResult?,
    loading: Boolean,
    error: String,
    connected: Boolean,
    canWrite: Boolean,
    onOpenNewBranch: () -> Unit,
    onSelectBranch: (GitBranchItem) -> Unit,
    onRetry: () -> Unit,
    palette: ModexPalette,
    hairline: Color,
) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
        FilledTonalButton(
            onClick = onOpenNewBranch,
            enabled = canWrite,
            modifier = Modifier.heightIn(min = 48.dp),
        ) {
            ChatGlyph(
                ChatIcon.Fork,
                color = if (canWrite) palette.accent else palette.subtext.copy(alpha = 0.45f),
                glyphSize = 16.dp,
            )
            Spacer(Modifier.width(8.dp))
            Text(tr("New branch…", "Nhánh mới…"))
        }
    }

    when {
        loading && result == null -> {
            val pulse = rememberSkeletonPulse("gitBranchesSkeleton")
            val loadingDesc = tr("Loading branches", "Đang tải danh sách nhánh")
            SheetGroupCard {
                Column(
                    Modifier
                        .fillMaxWidth()
                        .semantics { contentDescription = loadingDesc },
                ) {
                    repeat(3) { idx ->
                        if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = hairline)
                        SkeletonListRow(showTrailing = true, pulseAlpha = pulse.value)
                    }
                }
            }
        }
        error.isNotBlank() -> {
            SheetErrorBox(error)
            OutlinedButton(onClick = onRetry, enabled = connected) { Text(tr("Retry", "Thử lại")) }
        }
        result == null || result.branches.isEmpty() -> {
            SheetGroupCard {
                Text(
                    tr("No local branches created yet (unborn repository).", "Repo chưa có nhánh cục bộ nào (chưa có commit đầu tiên)."),
                    Modifier.padding(14.dp),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }
        }
        else -> {
            SheetGroupCard {
                result.branches.forEachIndexed { idx, branch ->
                    if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = hairline)
                    val rowEnabled = canWrite && !branch.current
                    Row(
                        Modifier.fillMaxWidth()
                            .heightIn(min = 52.dp)
                            .clickable(enabled = rowEnabled) { onSelectBranch(branch) }
                            .padding(horizontal = 14.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            FlowRow(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                Text(
                                    branch.name,
                                    style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
                                    fontWeight = if (branch.current) FontWeight.SemiBold else FontWeight.Medium,
                                    color = if (branch.current) palette.accent else palette.text,
                                    modifier = Modifier.align(Alignment.CenterVertically),
                                )
                                if (branch.current) {
                                    GitStatusPill(tr("Current", "Hiện tại"), palette.success, palette, Modifier.align(Alignment.CenterVertically))
                                }
                                if (branch.ahead > 0) {
                                    GitStatusPill("↑${branch.ahead}", palette.success, palette, Modifier.align(Alignment.CenterVertically))
                                }
                                if (branch.behind > 0) {
                                    GitStatusPill("↓${branch.behind}", palette.warning, palette, Modifier.align(Alignment.CenterVertically))
                                }
                            }
                            val meta = listOfNotNull(
                                branch.commitSha.take(7).takeIf { it.isNotBlank() },
                                branch.subject.takeIf { it.isNotBlank() },
                            ).joinToString(" · ")
                            if (meta.isNotBlank()) {
                                Text(
                                    meta,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.subtext,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                        if (branch.current) {
                            ChatGlyph(ChatIcon.Check, color = palette.success, glyphSize = 18.dp)
                        } else if (rowEnabled) {
                            ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext)
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun GitStashesTabContent(
    result: WorkspaceGitStashesResult?,
    loading: Boolean,
    error: String,
    connected: Boolean,
    canSave: Boolean,
    canWrite: Boolean,
    onOpenSaveStash: () -> Unit,
    onApply: (GitStashItem) -> Unit,
    onPop: (GitStashItem) -> Unit,
    onRequestDrop: (GitStashItem) -> Unit,
    onRetry: () -> Unit,
    palette: ModexPalette,
    hairline: Color,
) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
        FilledTonalButton(
            onClick = onOpenSaveStash,
            enabled = canSave,
            modifier = Modifier.heightIn(min = 48.dp),
        ) {
            ChatGlyph(ChatIcon.Attach, color = if (canSave) palette.accent else palette.subtext.copy(alpha = 0.45f), glyphSize = 16.dp)
            Spacer(Modifier.width(8.dp))
            Text(tr("Save stash…", "Lưu stash…"))
        }
    }

    when {
        loading && result == null -> {
            val pulse = rememberSkeletonPulse("gitStashesSkeleton")
            val loadingDesc = tr("Loading stashes", "Đang tải danh sách stash")
            SheetGroupCard {
                Column(
                    Modifier
                        .fillMaxWidth()
                        .semantics { contentDescription = loadingDesc },
                ) {
                    repeat(2) { idx ->
                        if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = hairline)
                        Column(
                            Modifier
                                .fillMaxWidth()
                                .padding(12.dp)
                                .graphicsLayer { alpha = pulse.value },
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                SkeletonBox(Modifier.width(68.dp), height = 20.dp, shape = CircleShape)
                                SkeletonLine(0.68f, height = 14.dp, modifier = Modifier.weight(1f))
                            }
                            SkeletonLine(0.28f, height = 10.dp)
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                SkeletonBox(Modifier.width(78.dp), height = 40.dp, shape = CircleShape)
                                SkeletonBox(Modifier.width(68.dp), height = 40.dp, shape = CircleShape)
                                SkeletonBox(Modifier.width(56.dp), height = 40.dp, shape = CircleShape)
                            }
                        }
                    }
                }
            }
        }
        error.isNotBlank() -> {
            SheetErrorBox(error)
            OutlinedButton(onClick = onRetry, enabled = connected) { Text(tr("Retry", "Thử lại")) }
        }
        result == null || result.stashes.isEmpty() -> {
            SheetGroupCard {
                Text(
                    tr(
                        "No stashes saved. Use Save stash… to tuck away uncommitted changes cleanly.",
                        "Chưa có stash nào. Dùng Lưu stash… để cất tạm thay đổi hiện tại.",
                    ),
                    Modifier.padding(14.dp),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }
        }
        else -> {
            SheetGroupCard {
                result.stashes.forEachIndexed { idx, item ->
                    if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = hairline)
                    Column(
                        Modifier.fillMaxWidth().padding(12.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            GitStatusPill(item.ref, palette.accent, palette)
                            Text(
                                item.message,
                                style = MaterialTheme.typography.bodyMedium,
                                fontWeight = FontWeight.Medium,
                                color = palette.text,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                        }
                        if (item.createdAt.isNotBlank()) {
                            Text(item.createdAt, style = MaterialTheme.typography.labelSmall, color = palette.subtext)
                        }
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            OutlinedButton(
                                onClick = { onApply(item) },
                                enabled = canWrite,
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text(tr("Apply", "Áp dụng"))
                            }
                            FilledTonalButton(
                                onClick = { onPop(item) },
                                enabled = canWrite,
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text(tr("Pop", "Pop"))
                            }
                            TextButton(
                                onClick = { onRequestDrop(item) },
                                enabled = canWrite,
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text(tr("Drop", "Xóa"), color = if (canWrite) palette.danger else palette.subtext.copy(alpha = 0.45f))
                            }
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun GitFileDiffSheet(
    targetPath: String,
    targetStaged: Boolean,
    diff: WorkspaceGitDiff?,
    loading: Boolean,
    error: String,
    actionError: String = "",
    connected: Boolean,
    sessionBusy: Boolean,
    hasPendingDecision: Boolean,
    mutating: Boolean,
    status: WorkspaceGitStatus?,
    onStageFiles: (List<String>, Boolean, Boolean) -> Unit,
    onDiscardFile: (String, Boolean) -> Unit,
    onQuoteToComposer: ((String) -> Unit)? = null,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val context = LocalContext.current
    val resolvedPath = diff?.path?.ifBlank { targetPath } ?: targetPath
    val resolvedStaged = diff?.staged ?: targetStaged
    val fileName = resolvedPath.substringAfterLast('/').ifBlank { tr("File diff", "Diff tệp") }
    val parentDir = resolvedPath.substringBeforeLast('/', "")
    val canWrite = canMutateGit(
        connected = connected,
        supported = true,
        switching = false,
        sessionBusy = sessionBusy,
        hasPendingDecision = hasPendingDecision,
        mutating = mutating,
        status = status,
    )

    var copied by remember(diff?.path, diff?.staged) { mutableStateOf(false) }
    var confirmDiscard by remember { mutableStateOf(false) }

    LaunchedEffect(copied) {
        if (copied) {
            delay(1500)
            copied = false
        }
    }

    if (confirmDiscard && diff != null && !diff.staged) {
        ModexAlertDialog(
            onDismissRequest = { confirmDiscard = false },
            title = {
                Text(
                    if (diff.untracked) tr("Delete untracked file?", "Xóa tệp mới chưa theo dõi?")
                    else tr("Discard file changes?", "Hủy thay đổi tệp này?"),
                )
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        diff.path,
                        style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
                        fontWeight = FontWeight.Medium,
                        color = palette.text,
                    )
                    Text(
                        if (diff.untracked) tr(
                            "This untracked file will be permanently deleted from disk.",
                            "Tệp mới này sẽ bị xóa vĩnh viễn khỏi ổ đĩa.",
                        ) else tr(
                            "Local edits in the working tree will be reset to HEAD/index and cannot be undone.",
                            "Mọi chỉnh sửa chưa stage trong tệp sẽ bị hoàn tác và không khôi phục được.",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.danger,
                    )
                }
            },
            confirmButton = {
                FilledTonalButton(
                    onClick = {
                        confirmDiscard = false
                        onDiscardFile(diff.path, diff.untracked)
                    },
                    enabled = canWrite,
                    colors = androidx.compose.material3.ButtonDefaults.filledTonalButtonColors(
                        containerColor = palette.danger.copy(alpha = if (palette.isDark) 0.22f else 0.14f),
                        contentColor = palette.danger,
                    ),
                ) {
                    Text(if (diff.untracked) tr("Delete file", "Xóa tệp") else tr("Discard", "Hủy thay đổi"))
                }
            },
            dismissButton = {
                TextButton(onClick = { confirmDiscard = false }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }

    val diffText = diff?.diff.orEmpty()
    val rows: List<DiffRow> = remember(diffText) {
        parseUnifiedDiffRows(diffText).third
    }

    ModexBottomSheet(
        title = fileName,
        onDismiss = onDismiss,
    ) {
        if (parentDir.isNotBlank()) {
            Text(
                parentDir,
                style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                color = palette.subtext,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }

        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            val stateLabel: String
            val stateColor = when {
                diff?.untracked == true -> {
                    stateLabel = tr("Untracked", "Tệp mới")
                    palette.accent
                }
                resolvedStaged -> {
                    stateLabel = tr("Staged", "Đã stage")
                    palette.success
                }
                else -> {
                    stateLabel = tr("Unstaged", "Chưa stage")
                    palette.warning
                }
            }
            GitStatusPill(stateLabel, stateColor, palette, Modifier.align(Alignment.CenterVertically))
            if (diff != null) {
                if (diff.binary) {
                    GitStatusPill("BIN", palette.subtext, palette, Modifier.align(Alignment.CenterVertically))
                } else {
                    if (diff.added > 0) {
                        GitStatusPill("+${diff.added}", palette.success, palette, Modifier.align(Alignment.CenterVertically))
                    }
                    if (diff.removed > 0) {
                        GitStatusPill("-${diff.removed}", palette.danger, palette, Modifier.align(Alignment.CenterVertically))
                    }
                }
            }
        }

        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            val copyEnabled = diff?.diff?.isNotBlank() == true
            OutlinedButton(
                onClick = {
                    val content = diff?.diff.orEmpty()
                    if (content.isNotBlank() && copyToClipboard(context, "Git diff", content)) {
                        copied = true
                    }
                },
                enabled = copyEnabled,
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                ChatGlyph(
                    if (copied) ChatIcon.Check else ChatIcon.Copy,
                    color = if (copyEnabled) palette.accent else palette.subtext.copy(alpha = 0.45f),
                    glyphSize = 15.dp,
                )
                Spacer(Modifier.width(6.dp))
                Text(if (copied) tr("Copied", "Đã chép") else tr("Copy diff", "Chép diff"))
            }
            Button(
                onClick = { diff?.let { onStageFiles(listOf(it.path), false, it.staged) } },
                enabled = canWrite && diff != null,
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text(
                    if (resolvedStaged) tr("Unstage", "Bỏ stage") else tr("Stage", "Stage"),
                )
            }
            if (diff != null && !diff.staged) {
                OutlinedButton(
                    onClick = { confirmDiscard = true },
                    enabled = canWrite,
                    modifier = Modifier.heightIn(min = 48.dp),
                    border = modexGlassBorder(
                        palette,
                        accent = if (canWrite) palette.danger.copy(alpha = 0.6f) else null,
                    ),
                ) {
                    Text(tr("Discard", "Hủy sửa"), color = if (canWrite) palette.danger else palette.subtext.copy(alpha = 0.45f))
                }
            }
        }

        Column(
            Modifier.weight(1f, fill = false)
                .fillMaxWidth()
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (actionError.isNotBlank()) {
                SheetErrorBox(actionError)
            }
            when {
                loading -> {
                    val pulse = rememberSkeletonPulse("gitDiffSkeleton")
                    val loadingDesc = tr("Loading unified diff", "Đang tải diff")
                    val diffShape = RoundedCornerShape(10.dp)
                    Surface(
                        color = modexGlassSurfaceColor(palette.mantle, palette),
                        shape = diffShape,
                        border = modexGlassBorder(palette),
                        modifier = Modifier
                            .fillMaxWidth()
                            .semantics { contentDescription = loadingDesc },
                    ) {
                        Column(
                            Modifier
                                .fillMaxWidth()
                                .modexGlassSheen(diffShape, palette)
                                .padding(12.dp)
                                .graphicsLayer { alpha = pulse.value },
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            SkeletonLine(0.46f, height = 11.dp)
                            SkeletonLine(0.88f, height = 11.dp)
                            SkeletonLine(0.74f, height = 11.dp)
                            SkeletonLine(0.92f, height = 11.dp)
                            SkeletonLine(0.62f, height = 11.dp)
                            SkeletonLine(0.80f, height = 11.dp)
                            SkeletonLine(0.54f, height = 11.dp)
                        }
                    }
                }
                error.isNotBlank() -> SheetErrorBox(error)
                diff == null -> SheetGroupCard {
                    Text(tr("Diff unavailable.", "Không có dữ liệu diff."), Modifier.padding(14.dp), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                }
                diff.binary -> SheetGroupCard {
                    Text(
                        tr(
                            "Binary file modified (+${diff.added} / -${diff.removed}). Text diff preview is not available.",
                            "Đây là tệp nhị phân (+${diff.added} / -${diff.removed}), không thể hiển thị diff dạng văn bản.",
                        ),
                        Modifier.padding(14.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
                rows.isEmpty() -> SheetGroupCard {
                    Text(
                        tr("No textual changes to display for this entry.", "Không có nội dung diff văn bản cho tệp này."),
                        Modifier.padding(14.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
                else -> {
                    if (onQuoteToComposer != null) {
                        Text(
                            tr(
                                "Tap a diff line (or two lines for a range) to ask about it.",
                                "Chạm vào dòng diff (hoặc hai dòng để chọn khoảng) để hỏi về đoạn đó.",
                            ),
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                            modifier = Modifier.padding(horizontal = 4.dp),
                        )
                    }
                    val diffShape = RoundedCornerShape(10.dp)
                    Surface(
                        color = modexGlassSurfaceColor(palette.mantle, palette),
                        shape = diffShape,
                        border = modexGlassBorder(palette),
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Box(Modifier.modexGlassSheen(diffShape, palette)) {
                            DiffRowsBox(
                                rows = rows,
                                filePath = diff.path,
                                diffStaged = resolvedStaged,
                                onQuoteToComposer = onQuoteToComposer,
                            )
                        }
                    }
                    if (diff.truncated) {
                        Text(
                            tr("Diff output truncated on host for responsiveness.", "Diff quá dài nên host đã cắt bớt phần cuối để giữ mượt."),
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                            modifier = Modifier.padding(horizontal = 4.dp),
                        )
                    }
                }
            }
        }
    }
}
