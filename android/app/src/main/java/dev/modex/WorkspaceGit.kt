package dev.modex

import androidx.compose.runtime.Immutable
import org.json.JSONArray
import org.json.JSONObject

@Immutable
internal data class GitFileEntry(
    val path: String,
    val oldPath: String = "",
    val status: String = "M",
    val staged: Boolean = false,
    val untracked: Boolean = false,
    val added: Int = 0,
    val removed: Int = 0,
    val binary: Boolean = false,
)

@Immutable
internal data class WorkspaceGitStatus(
    val isRepo: Boolean = false,
    val unsupportedReason: String = "",
    val repoRoot: String = "",
    val branch: String = "",
    val headOid: String = "",
    val upstream: String = "",
    val ahead: Int = 0,
    val behind: Int = 0,
    val detached: Boolean = false,
    val unborn: Boolean = false,
    val operationState: String = "",
    val stagedFiles: List<GitFileEntry> = emptyList(),
    val unstagedFiles: List<GitFileEntry> = emptyList(),
    val truncated: Boolean = false,
    val totalFiles: Int = 0,
    val stashCount: Int = 0,
    val busyReason: String = "",
) {
    val hasConflicts: Boolean
        get() = stagedFiles.any { it.status == "U" } || unstagedFiles.any { it.status == "U" }

    val totalChangesCount: Int
        get() = maxOf(totalFiles, stagedFiles.size + unstagedFiles.size)

    val canCommit: Boolean
        get() = isRepo && stagedFiles.isNotEmpty() && !hasConflicts && busyReason.isBlank()
}

internal fun formatWorkspaceGitBadge(status: WorkspaceGitStatus?): String? {
    val active = status?.takeIf { it.isRepo } ?: return null
    val count = active.totalChangesCount
    return when {
        active.branch.isNotBlank() && count > 0 -> "${active.branch} · $count"
        active.branch.isNotBlank() -> active.branch
        count > 0 -> "$count"
        else -> null
    }
}

@Immutable
internal data class WorkspaceGitDiff(
    val path: String,
    val staged: Boolean,
    val untracked: Boolean = false,
    val diff: String = "",
    val added: Int = 0,
    val removed: Int = 0,
    val binary: Boolean = false,
    val truncated: Boolean = false,
)

@Immutable
internal data class GitBranchItem(
    val name: String,
    val current: Boolean = false,
    val upstream: String = "",
    val ahead: Int = 0,
    val behind: Int = 0,
    val commitSha: String = "",
    val subject: String = "",
    val updatedAt: String = "",
)

@Immutable
internal data class WorkspaceGitBranchesResult(
    val current: String = "",
    val detached: Boolean = false,
    val unborn: Boolean = false,
    val branches: List<GitBranchItem> = emptyList(),
    val truncated: Boolean = false,
)

@Immutable
internal data class GitStashItem(
    val ref: String,
    val message: String,
    val createdAt: String = "",
)

@Immutable
internal data class WorkspaceGitStashesResult(
    val stashes: List<GitStashItem> = emptyList(),
    val truncated: Boolean = false,
)

@Immutable
internal data class GitCommitOutcome(
    val commitSha: String = "",
    val summary: String = "",
    val status: WorkspaceGitStatus? = null,
)

@Immutable
internal data class GitPushOutcome(
    val remote: String = "",
    val branch: String = "",
    val summary: String = "",
    val status: WorkspaceGitStatus? = null,
)

private val KNOWN_GIT_FILE_STATUSES = setOf("M", "A", "D", "R", "C", "U", "?")

internal fun readGitFileEntries(array: JSONArray?, stagedDefault: Boolean): List<GitFileEntry> {
    if (array == null) return emptyList()
    val limit = minOf(array.length(), 500)
    return buildList(limit) {
        for (i in 0 until limit) {
            val row = array.optJSONObject(i) ?: continue
            val path = row.optCleanString("path")
            if (path.isBlank()) continue
            val rawStatus = row.optCleanString("status").uppercase()
            val status = if (rawStatus in KNOWN_GIT_FILE_STATUSES) rawStatus else "M"
            add(
                GitFileEntry(
                    path = path,
                    oldPath = row.optCleanString("old_path"),
                    status = status,
                    staged = row.optBoolean("staged", stagedDefault),
                    untracked = row.optBoolean("untracked", status == "?"),
                    added = row.optInt("added", 0).coerceAtLeast(0),
                    removed = row.optInt("removed", 0).coerceAtLeast(0),
                    binary = row.optBoolean("binary", false),
                )
            )
        }
    }
}

internal fun readWorkspaceGitStatus(result: JSONObject): WorkspaceGitStatus {
    val stagedFiles = readGitFileEntries(result.optJSONArray("staged_files"), stagedDefault = true)
    val unstagedFiles = readGitFileEntries(result.optJSONArray("unstaged_files"), stagedDefault = false)
    val totalRaw = result.optInt("total_files", stagedFiles.size + unstagedFiles.size).coerceAtLeast(0)
    return WorkspaceGitStatus(
        isRepo = result.optBoolean("is_repo", false),
        unsupportedReason = result.optCleanString("unsupported_reason"),
        repoRoot = result.optCleanString("repo_root"),
        branch = result.optCleanString("branch"),
        headOid = result.optCleanString("head_oid"),
        upstream = result.optCleanString("upstream"),
        ahead = result.optInt("ahead", 0).coerceAtLeast(0),
        behind = result.optInt("behind", 0).coerceAtLeast(0),
        detached = result.optBoolean("detached", false),
        unborn = result.optBoolean("unborn", false),
        operationState = result.optCleanString("operation_state"),
        stagedFiles = stagedFiles,
        unstagedFiles = unstagedFiles,
        truncated = result.optBoolean("truncated", false),
        totalFiles = totalRaw,
        stashCount = result.optInt("stash_count", 0).coerceAtLeast(0),
        busyReason = result.optCleanString("busy_reason"),
    )
}

internal fun readWorkspaceGitDiff(result: JSONObject): WorkspaceGitDiff? {
    val path = result.optCleanString("path")
    if (path.isBlank()) return null
    val rawDiff = result.opt("diff")?.takeIf { it != JSONObject.NULL }?.toString().orEmpty()
    return WorkspaceGitDiff(
        path = path,
        staged = result.optBoolean("staged", false),
        untracked = result.optBoolean("untracked", false),
        diff = rawDiff,
        added = result.optInt("added", 0).coerceAtLeast(0),
        removed = result.optInt("removed", 0).coerceAtLeast(0),
        binary = result.optBoolean("binary", false),
        truncated = result.optBoolean("truncated", false),
    )
}

internal fun readWorkspaceGitBranches(result: JSONObject): WorkspaceGitBranchesResult {
    val raw = result.optJSONArray("branches")
    val branches = if (raw == null) {
        emptyList()
    } else {
        val limit = minOf(raw.length(), 400)
        buildList(limit) {
            for (i in 0 until limit) {
                val row = raw.optJSONObject(i) ?: continue
                val name = row.optCleanString("name")
                if (name.isBlank()) continue
                add(
                    GitBranchItem(
                        name = name,
                        current = row.optBoolean("current", false),
                        upstream = row.optCleanString("upstream"),
                        ahead = row.optInt("ahead", 0).coerceAtLeast(0),
                        behind = row.optInt("behind", 0).coerceAtLeast(0),
                        commitSha = row.optCleanString("commit_sha"),
                        subject = row.optCleanString("subject"),
                        updatedAt = row.optCleanString("updated_at"),
                    )
                )
            }
        }
    }
    return WorkspaceGitBranchesResult(
        current = result.optCleanString("current"),
        detached = result.optBoolean("detached", false),
        unborn = result.optBoolean("unborn", false),
        branches = branches,
        truncated = result.optBoolean("truncated", false),
    )
}

internal fun readWorkspaceGitStashes(result: JSONObject): WorkspaceGitStashesResult {
    val raw = result.optJSONArray("stashes")
    val stashes = if (raw == null) {
        emptyList()
    } else {
        val limit = minOf(raw.length(), 200)
        buildList(limit) {
            for (i in 0 until limit) {
                val row = raw.optJSONObject(i) ?: continue
                val ref = row.optCleanString("ref")
                if (ref.isBlank()) continue
                add(
                    GitStashItem(
                        ref = ref,
                        message = row.optCleanString("message").ifBlank { ref },
                        createdAt = row.optCleanString("created_at"),
                    )
                )
            }
        }
    }
    return WorkspaceGitStashesResult(
        stashes = stashes,
        truncated = result.optBoolean("truncated", false),
    )
}

internal fun readGitCommitOutcome(result: JSONObject): GitCommitOutcome? {
    val sha = result.optCleanString("commit_sha")
    val summary = result.optCleanString("summary")
    val statusObj = result.optJSONObject("status")
    if (sha.isBlank() && summary.isBlank() && statusObj == null) return null
    return GitCommitOutcome(
        commitSha = sha,
        summary = summary,
        status = statusObj?.let(::readWorkspaceGitStatus),
    )
}

internal fun readGitPushOutcome(result: JSONObject): GitPushOutcome? {
    val remote = result.optCleanString("remote")
    val branch = result.optCleanString("branch")
    val summary = result.optCleanString("summary")
    val statusObj = result.optJSONObject("status")
    if (remote.isBlank() && branch.isBlank() && summary.isBlank() && statusObj == null) return null
    return GitPushOutcome(
        remote = remote,
        branch = branch,
        summary = summary,
        status = statusObj?.let(::readWorkspaceGitStatus),
    )
}

internal fun isValidLocalBranchName(raw: String): Boolean {
    val name = raw.trim()
    if (name.isEmpty() || name.length > 200) return false
    if (name == "@" || name.equals("HEAD", ignoreCase = true)) return false
    if (name.startsWith("-") || name.startsWith(".") || name.startsWith("/") || name.endsWith("/") || name.endsWith(".")) {
        return false
    }
    if (name.endsWith(".lock", ignoreCase = true)) return false
    if (".." in name || "//" in name || "@{" in name || "/." in name) return false
    for (ch in name) {
        if (ch.code <= 0x1F || ch.code == 0x7F || ch == ' ') return false
        if (ch in "~^:?*[\\") return false
    }
    return true
}

internal fun canMutateGit(
    connected: Boolean,
    supported: Boolean,
    switching: Boolean,
    sessionBusy: Boolean,
    hasPendingDecision: Boolean,
    mutating: Boolean,
    status: WorkspaceGitStatus?,
): Boolean {
    if (!connected || !supported || switching || sessionBusy || hasPendingDecision || mutating) {
        return false
    }
    val currentStatus = status ?: return false
    if (!currentStatus.isRepo) return false
    return currentStatus.busyReason.isBlank()
}

internal fun gitOperationStateLabel(
    operationState: String,
    lang: ResolvedLanguage = ModexI18n.current(),
): String = when (operationState.lowercase()) {
    "merge" -> trNow("Merge in progress", "Đang merge", lang)
    "rebase" -> trNow("Rebase in progress", "Đang rebase", lang)
    "cherry-pick" -> trNow("Cherry-pick in progress", "Đang cherry-pick", lang)
    "revert" -> trNow("Revert in progress", "Đang revert", lang)
    "bisect" -> trNow("Bisect in progress", "Đang bisect", lang)
    else -> operationState
}

internal fun gitUnsupportedReasonTitle(
    reason: String,
    lang: ResolvedLanguage = ModexI18n.current(),
): String = when (reason) {
    "standalone_workspace" -> trNow("Standalone workspace", "Phiên không gắn thư mục dự án", lang)
    "worktree_cleaned" -> trNow("Worktree cleaned up", "Worktree đã được dọn dẹp", lang)
    "git_unavailable" -> trNow("Git unavailable on host", "Host chưa có lệnh Git", lang)
    else -> trNow("Not a Git repository", "Chưa phải repo Git", lang)
}

internal fun gitUnsupportedReasonBody(
    reason: String,
    lang: ResolvedLanguage = ModexI18n.current(),
): String = when (reason) {
    "standalone_workspace" -> trNow(
        "Open a chat attached to a project directory to inspect status, diffs, branches, and commits.",
        "Hãy mở cuộc trò chuyện gắn với thư mục dự án để xem trạng thái Git, diff, nhánh và commit.",
        lang,
    )
    "worktree_cleaned" -> trNow(
        "The isolated worktree for this Orchestrator run has already been removed from disk.",
        "Worktree tách riêng của lượt Orchestrator này đã bị xóa khỏi ổ đĩa.",
        lang,
    )
    "git_unavailable" -> trNow(
        "Install the git CLI on the connected host and reopen this panel.",
        "Hãy cài công cụ git trên máy host đang kết nối rồi mở lại bảng này.",
        lang,
    )
    else -> trNow(
        "This workspace is not initialized as a Git repository yet.",
        "Thư mục dự án này hiện chưa được khởi tạo thành repo Git.",
        lang,
    )
}

internal fun explainGitError(
    raw: String,
    method: String = "git/status",
    lang: ResolvedLanguage = ModexI18n.current(),
): String {
    if (isHostDrainingError(raw)) {
        return explainHostRejection(method, raw)
    }
    val trimmed = raw.trim()
    val lower = trimmed.lowercase()
    return when {
        "workspace_busy" in lower -> {
            val detail = trimmed.substringAfter("workspace_busy:", "").trim()
            if (detail.isNotBlank()) detail else trNow(
                "Wait for the active turn or decision in this workspace to finish before changing Git state.",
                "Chờ lượt chạy hoặc quyết định đang mở trong workspace xong rồi hãy thao tác Git.",
                lang,
            )
        }
        "standalone_workspace" in lower -> trNow(
            "Workspace Git is only available for project workspaces.",
            "Chỉ các cuộc trò chuyện trong thư mục dự án mới hỗ trợ thao tác Git.",
            lang,
        )
        "worktree_cleaned" in lower -> trNow(
            "This isolated worktree has been cleaned up.",
            "Worktree tách riêng này đã được dọn khỏi máy host.",
            lang,
        )
        "git is unavailable" in lower || "git_unavailable" in lower -> trNow(
            "Git CLI is not available on the host.",
            "Máy host chưa cài đặt hoặc không tìm thấy lệnh git.",
            lang,
        )
        "not a git repository" in lower -> trNow(
            "This folder is not a Git repository.",
            "Thư mục này không phải một repo Git.",
            lang,
        )
        "already exists" in lower -> trNow(
            "That branch already exists. Pick a different branch name or switch to it directly.",
            "Nhánh này đã tồn tại. Hãy chọn tên khác hoặc chuyển thẳng sang nhánh đó.",
            lang,
        )
        "uncommitted changes" in lower || "overwritten by checkout" in lower || "would be overwritten" in lower -> trNow(
            "Local changes would be overwritten. Commit or stash your edits before switching branches.",
            "Thay đổi chưa lưu sẽ bị ghi đè. Hãy commit hoặc stash trước khi đổi nhánh.",
            lang,
        )
        "conflict" in lower || "needs merge" in lower || "unmerged" in lower -> trNow(
            "Resolve merge conflicts first before continuing this Git operation.",
            "Cần xử lý xong xung đột merge trước khi tiếp tục thao tác Git.",
            lang,
        )
        "has no upstream" in lower || "no upstream" in lower -> trNow(
            "This branch has no upstream tracking branch yet. Confirm Publish branch to push with -u.",
            "Nhánh này chưa gắn upstream. Hãy xác nhận Publish branch để push kèm -u.",
            lang,
        )
        "non-fast-forward" in lower || "fetch first" in lower || "[rejected]" in lower -> trNow(
            "Remote has newer commits (non-fast-forward). Pull or rebase cleanly on host before pushing.",
            "Remote đang có commit mới hơn (non-fast-forward). Hãy pull/rebase trước khi push.",
            lang,
        )
        "authentication failed" in lower || "permission denied" in lower || "could not read username" in lower || "terminal prompts disabled" in lower -> trNow(
            "Non-interactive Git authentication failed. Configure SSH keys or credential helper on the host.",
            "Xác thực Git không tương tác bị từ chối. Hãy kiểm tra SSH key hoặc credential helper trên host.",
            lang,
        )
        "nothing to commit" in lower -> trNow(
            "Nothing staged to commit.",
            "Chưa có tệp nào được stage để commit.",
            lang,
        )
        "confirm" in lower && "required" in lower -> trNow(
            "Confirmation is required for this destructive Git action.",
            "Thao tác Git dễ mất dữ liệu này cần xác nhận trước khi chạy.",
            lang,
        )
        trimmed.isNotBlank() -> trimmed
        else -> trNow(
            "Git request failed. Check host status and try again.",
            "Yêu cầu Git thất bại. Hãy kiểm tra kết nối host rồi thử lại.",
            lang,
        )
    }
}
