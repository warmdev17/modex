package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class WorkspaceGitTest {
    @Test fun capabilitiesGateWorkspaceGitAgainstLegacyHostsAndInheritOnRuntimes() {
        val legacyHost = BackendCapabilities.fromReady(
            JSONObject(
                """{"ready":true,"instance":"dev95","backend":"codex","capabilities":["checkpoints","preview_tunnel"]}"""
            )
        )
        assertFalse(legacyHost.workspaceGit)
        assertFalse(legacyHost.supports("git/status"))
        assertFalse(legacyHost.supports("git/commit"))

        val modernHost = BackendCapabilities.fromReady(
            JSONObject(
                """{"ready":true,"instance":"dev96","backend":"codex","capabilities":["checkpoints","workspace_git"]}"""
            )
        )
        assertTrue(modernHost.workspaceGit)
        for (method in listOf(
            "git/status",
            "git/diff",
            "git/branches",
            "git/stashes",
            "git/stage",
            "git/discard",
            "git/checkout",
            "git/stash",
            "git/commit",
            "git/push",
        )) {
            assertTrue(method, modernHost.supports(method))
        }

        val agents = listOf(ChatAgent(CLAUDE_AGENT, "Claude", true, capabilities = setOf("session_lifecycle")))
        assertTrue(runtimeCapabilities(modernHost, agents, CLAUDE_AGENT).workspaceGit)
    }

    @Test fun parsesStatusWithMixedChangesBranchesStashesDiffAndOutcomes() {
        val status = readWorkspaceGitStatus(
            JSONObject()
                .put("is_repo", true)
                .put("repo_root", "/work/modex")
                .put("branch", "feat/quick-git-panel")
                .put("head_oid", "43cfdae")
                .put("upstream", "origin/feat/quick-git-panel")
                .put("ahead", 2)
                .put("behind", 1)
                .put("operation_state", "merge")
                .put("stash_count", 3)
                .put("total_files", 2)
                .put("busy_reason", "")
                .put(
                    "staged_files",
                    JSONArray()
                        .put("corrupt")
                        .put(
                            JSONObject()
                                .put("path", "src/Auth.kt")
                                .put("status", "M")
                                .put("staged", true)
                                .put("added", 14)
                                .put("removed", 3)
                        )
                )
                .put(
                    "unstaged_files",
                    JSONArray()
                        .put(
                            JSONObject()
                                .put("path", "notes.md")
                                .put("status", "?")
                                .put("staged", false)
                                .put("untracked", true)
                                .put("added", 9)
                                .put("removed", 0)
                        )
                )
        )
        assertTrue(status.isRepo)
        assertEquals("feat/quick-git-panel", status.branch)
        assertEquals(2, status.ahead)
        assertEquals(1, status.behind)
        assertEquals("merge", status.operationState)
        assertEquals(3, status.stashCount)
        assertEquals(1, status.stagedFiles.size)
        assertEquals("src/Auth.kt", status.stagedFiles.single().path)
        assertEquals(1, status.unstagedFiles.size)
        assertTrue(status.unstagedFiles.single().untracked)
        assertTrue(status.canCommit)

        val diff = readWorkspaceGitDiff(
            JSONObject()
                .put("path", "src/Auth.kt")
                .put("staged", true)
                .put("diff", "@@ -1,2 +1,2 @@\n-old\n+new")
                .put("added", 1)
                .put("removed", 1)
        )
        assertNotNull(diff)
        assertTrue(diff!!.staged)
        assertEquals("src/Auth.kt", diff.path)
        assertTrue(diff.diff.contains("+new"))

        val branches = readWorkspaceGitBranches(
            JSONObject()
                .put("current", "feat/quick-git-panel")
                .put(
                    "branches",
                    JSONArray().put(
                        JSONObject()
                            .put("name", "main")
                            .put("current", false)
                            .put("upstream", "origin/main")
                            .put("commit_sha", "1dc0fb4")
                            .put("subject", "Merge refactor")
                    )
                )
        )
        assertEquals("feat/quick-git-panel", branches.current)
        assertEquals("main", branches.branches.single().name)

        val stashes = readWorkspaceGitStashes(
            JSONObject().put(
                "stashes",
                JSONArray().put(
                    JSONObject()
                        .put("ref", "stash@{0}")
                        .put("message", "WIP git panel")
                )
            )
        )
        assertEquals("stash@{0}", stashes.stashes.single().ref)

        val commit = readGitCommitOutcome(
            JSONObject()
                .put("commit_sha", "abc1234")
                .put("summary", "feat(git): commit message")
        )
        assertNotNull(commit)
        assertEquals("abc1234", commit!!.commitSha)

        val push = readGitPushOutcome(
            JSONObject()
                .put("remote", "origin")
                .put("branch", "feat/quick-git-panel")
                .put("summary", "Everything up-to-date")
        )
        assertNotNull(push)
        assertEquals("origin", push!!.remote)
    }

    @Test fun validatesLocalBranchNamesAndMutationGates() {
        assertTrue(isValidLocalBranchName("feat/quick-git-panel"))
        assertTrue(isValidLocalBranchName("fix-123_ok"))
        assertFalse(isValidLocalBranchName(""))
        assertFalse(isValidLocalBranchName("HEAD"))
        assertFalse(isValidLocalBranchName("@"))
        assertFalse(isValidLocalBranchName("-bad"))
        assertFalse(isValidLocalBranchName("bad..name"))
        assertFalse(isValidLocalBranchName("bad branch"))
        assertFalse(isValidLocalBranchName("branch.lock"))
        assertFalse(isValidLocalBranchName("a:b"))

        val dirtyRepo = WorkspaceGitStatus(isRepo = true, stagedFiles = listOf(GitFileEntry("a.kt", status = "M", staged = true)))
        assertFalse(canMutateGit(connected = true, supported = true, switching = false, sessionBusy = false, hasPendingDecision = false, mutating = false, status = null))
        assertTrue(canMutateGit(connected = true, supported = true, switching = false, sessionBusy = false, hasPendingDecision = false, mutating = false, status = dirtyRepo))
        assertFalse(canMutateGit(connected = true, supported = true, switching = false, sessionBusy = true, hasPendingDecision = false, mutating = false, status = dirtyRepo))
        assertFalse(canMutateGit(connected = true, supported = true, switching = false, sessionBusy = false, hasPendingDecision = false, mutating = false, status = dirtyRepo.copy(busyReason = "Active turn")))
        assertFalse(canMutateGit(connected = true, supported = true, switching = false, sessionBusy = false, hasPendingDecision = false, mutating = false, status = WorkspaceGitStatus(isRepo = false, unsupportedReason = "not_git_repo")))
    }

    @Test fun translatesCommonGitErrorsInEnglishAndVietnamese() {
        val busyEn = explainGitError("workspace_busy: Active turn running", lang = ResolvedLanguage.EN)
        assertEquals("Active turn running", busyEn)

        val noUpstreamVi = explainGitError("fatal: The current branch feat/x has no upstream branch.", lang = ResolvedLanguage.VI)
        assertTrue(noUpstreamVi.contains("Publish branch"))

        val authEn = explainGitError("fatal: Authentication failed for 'https://...'", lang = ResolvedLanguage.EN)
        assertTrue(authEn.contains("SSH keys"))

        assertEquals("Not a Git repository", gitUnsupportedReasonTitle("not_git_repo", ResolvedLanguage.EN))
        assertEquals("Đang rebase", gitOperationStateLabel("rebase", ResolvedLanguage.VI))
        assertEquals(
            "feat/panel · 2",
            formatWorkspaceGitBadge(
                WorkspaceGitStatus(
                    isRepo = true,
                    branch = "feat/panel",
                    totalFiles = 2,
                )
            ),
        )
        assertNull(formatWorkspaceGitBadge(WorkspaceGitStatus(isRepo = false, unsupportedReason = "not_git_repo")))
    }
}
