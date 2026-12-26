package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class LiveTurnNotificationTest {
    private fun candidate(
        profileId: String = "host-1",
        hostName: String = "MacBook",
        relayHostId: String = "relay-1",
        threadId: String = "thread-1",
        turnId: String = "turn-1",
        title: String = "Refactor auth flow",
        agent: String = CODEX_AGENT,
        phase: ExecutionPhase = ExecutionPhase.WORKING,
        activeSubagents: Int = 0,
        startedAtMs: Long = 10_000L,
        isForeground: Boolean = false,
        stopping: Boolean = false,
        canStop: Boolean = true,
    ) = LiveTurnCandidate(
        profileId = profileId,
        hostName = hostName,
        relayHostId = relayHostId,
        threadId = threadId,
        turnId = turnId,
        title = title,
        agent = agent,
        phase = phase,
        activeSubagents = activeSubagents,
        startedAtMs = startedAtMs,
        isForeground = isForeground,
        stopping = stopping,
        canStop = canStop,
    )

    @Test fun idleStateUsesDefaultCopyInEnAndVi() {
        val en = buildLiveTurnNotificationState(emptyList(), ResolvedLanguage.EN, accentArgb = 0x112233)
        assertFalse(en.active)
        assertEquals("Modex connections", en.title)
        assertEquals("Your host keeps working. Tap to return to chat.", en.body)
        assertFalse(en.indeterminateProgress)
        assertFalse(en.canStop)
        assertFalse(en.stopping)
        assertEquals(0, en.activeCount)

        val vi = buildLiveTurnNotificationState(emptyList(), ResolvedLanguage.VI, accentArgb = 0x112233)
        assertFalse(vi.active)
        assertEquals("Kết nối Modex", vi.title)
        assertEquals("Máy chủ vẫn đang chạy nền. Chạm để quay lại phiên chat.", vi.body)
        assertNotEquals(en.fingerprint, vi.fingerprint)

        val accentChanged = buildLiveTurnNotificationState(emptyList(), ResolvedLanguage.EN, accentArgb = 0x445566)
        assertNotEquals(en.fingerprint, accentChanged.fingerprint)
    }

    @Test fun ignoresIdleAndBlankCandidates() {
        val state = buildLiveTurnNotificationState(
            listOf(
                candidate(phase = ExecutionPhase.IDLE),
                candidate(profileId = "", phase = ExecutionPhase.WORKING),
                candidate(threadId = "", phase = ExecutionPhase.WORKING),
            ),
            ResolvedLanguage.EN,
        )
        assertFalse(state.active)
    }

    @Test fun singleWorkingTurnWithAndWithoutSubagents() {
        val plainEn = buildLiveTurnNotificationState(listOf(candidate()), ResolvedLanguage.EN)
        assertTrue(plainEn.active)
        assertEquals("Refactor auth flow", plainEn.title)
        assertEquals("Working", plainEn.body)
        assertEquals("host-1", plainEn.profileId)
        assertEquals("relay-1", plainEn.relayHostId)
        assertEquals("thread-1", plainEn.threadId)
        assertEquals("turn-1", plainEn.turnId)
        assertEquals(10_000L, plainEn.startedAtMs)
        assertTrue(plainEn.indeterminateProgress)
        assertTrue(plainEn.canStop)
        assertFalse(plainEn.stopping)
        assertEquals(1, plainEn.activeCount)

        val oneSubEn = buildLiveTurnNotificationState(listOf(candidate(activeSubagents = 1)), ResolvedLanguage.EN)
        assertEquals("Working · 1 subagent", oneSubEn.body)

        val twoSubsEn = buildLiveTurnNotificationState(listOf(candidate(activeSubagents = 2)), ResolvedLanguage.EN)
        assertEquals("Working · 2 subagents", twoSubsEn.body)

        val twoSubsVi = buildLiveTurnNotificationState(listOf(candidate(activeSubagents = 2)), ResolvedLanguage.VI)
        assertEquals("Đang xử lý · 2 tác nhân phụ", twoSubsVi.body)
    }

    @Test fun fallsBackToHostAndAgentWhenTitleIsBlankAndSanitizesControlChars() {
        val hostAndAgent = buildLiveTurnNotificationState(
            listOf(candidate(title = "  \n\t ", hostName = "VPS-1", agent = CLAUDE_AGENT)),
            ResolvedLanguage.EN,
        )
        assertEquals("VPS-1 · Claude Code", hostAndAgent.title)

        val agentOnly = buildLiveTurnNotificationState(
            listOf(candidate(title = "", hostName = "", agent = OPENCODE_AGENT)),
            ResolvedLanguage.EN,
        )
        assertEquals("OpenCode", agentOnly.title)

        val sanitized = buildLiveTurnNotificationState(
            listOf(candidate(title = "Fix\nbug\tnow\u0007")),
            ResolvedLanguage.EN,
        )
        assertEquals("Fix bug now", sanitized.title)
    }

    @Test fun waitingDecisionAndWaitingSubagentsPhases() {
        val decisionEn = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WAITING_DECISION)),
            ResolvedLanguage.EN,
        )
        assertEquals("Waiting for your input", decisionEn.body)
        assertFalse(decisionEn.indeterminateProgress)
        assertTrue(decisionEn.canStop)

        val decisionWithSubsVi = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WAITING_DECISION, activeSubagents = 2)),
            ResolvedLanguage.VI,
        )
        assertEquals("Đang chờ bạn phản hồi · 2 tác nhân phụ", decisionWithSubsVi.body)
        assertFalse(decisionWithSubsVi.indeterminateProgress)

        val subagentsZeroEn = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WAITING_SUBAGENTS, activeSubagents = 0)),
            ResolvedLanguage.EN,
        )
        assertEquals("Waiting for subagents", subagentsZeroEn.body)
        assertTrue(subagentsZeroEn.indeterminateProgress)

        val subagentsOneEn = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WAITING_SUBAGENTS, activeSubagents = 1)),
            ResolvedLanguage.EN,
        )
        assertEquals("Waiting for 1 subagent", subagentsOneEn.body)
        assertTrue(subagentsOneEn.indeterminateProgress)

        val subagentsTwoVi = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WAITING_SUBAGENTS, activeSubagents = 2)),
            ResolvedLanguage.VI,
        )
        assertEquals("Đang chờ 2 tác nhân phụ", subagentsTwoVi.body)
        assertTrue(subagentsTwoVi.indeterminateProgress)
    }

    @Test fun stoppingDisablesProgressAndCanStop() {
        val stoppingEn = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WORKING, activeSubagents = 3, stopping = true, canStop = true)),
            ResolvedLanguage.EN,
        )
        assertTrue(stoppingEn.active)
        assertEquals("Stopping…", stoppingEn.body)
        assertTrue(stoppingEn.stopping)
        assertFalse(stoppingEn.canStop)
        assertFalse(stoppingEn.indeterminateProgress)

        val stoppingVi = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WAITING_SUBAGENTS, stopping = true, canStop = true)),
            ResolvedLanguage.VI,
        )
        assertEquals("Đang dừng…", stoppingVi.body)
        assertFalse(stoppingVi.canStop)
        assertFalse(stoppingVi.indeterminateProgress)

        val stoppingEvenIfPhaseIdle = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.IDLE, stopping = true, canStop = true)),
            ResolvedLanguage.EN,
        )
        assertTrue(stoppingEvenIfPhaseIdle.active)
        assertFalse(stoppingEvenIfPhaseIdle.canStop)
    }

    @Test fun blankTurnIdOrCandidateFlagPreventsStop() {
        val blankTurn = buildLiveTurnNotificationState(
            listOf(candidate(turnId = "", canStop = true)),
            ResolvedLanguage.EN,
        )
        assertFalse(blankTurn.canStop)

        val bgTurn = buildLiveTurnNotificationState(
            listOf(candidate(turnId = "turn-bg", canStop = false)),
            ResolvedLanguage.EN,
        )
        assertFalse(bgTurn.canStop)
    }

    @Test fun concurrentTurnsPreferForegroundThenMostRecentAndSummarizeRemaining() {
        val olderFg = candidate(
            profileId = "h1",
            threadId = "t-fg",
            title = "Foreground chat",
            startedAtMs = 1_000L,
            isForeground = true,
        )
        val newerBg = candidate(
            profileId = "h1",
            threadId = "t-new",
            title = "Newer background chat",
            startedAtMs = 9_000L,
            isForeground = false,
        )
        val thirdBg = candidate(
            profileId = "h2",
            threadId = "t-other",
            title = "Other host chat",
            startedAtMs = 5_000L,
            isForeground = false,
        )

        val fgSelectedEn = buildLiveTurnNotificationState(listOf(newerBg, thirdBg, olderFg), ResolvedLanguage.EN)
        assertEquals("t-fg", fgSelectedEn.threadId)
        assertEquals("Foreground chat", fgSelectedEn.title)
        assertEquals("Working · and 2 more running", fgSelectedEn.body)
        assertEquals(3, fgSelectedEn.activeCount)

        val fgSelectedVi = buildLiveTurnNotificationState(listOf(newerBg, thirdBg, olderFg), ResolvedLanguage.VI)
        assertEquals("Đang xử lý · và 2 phiên khác đang chạy", fgSelectedVi.body)

        val newestSelected = buildLiveTurnNotificationState(listOf(thirdBg, newerBg), ResolvedLanguage.EN)
        assertEquals("t-new", newestSelected.threadId)
        assertEquals("Working · and 1 more running", newestSelected.body)

        val tieA = candidate(profileId = "h1", threadId = "a", startedAtMs = 5_000L)
        val tieB = candidate(profileId = "h1", threadId = "b", startedAtMs = 5_000L)
        assertEquals(
            "a",
            buildLiveTurnNotificationState(listOf(tieB, tieA), ResolvedLanguage.EN).threadId,
        )
    }

    @Test fun fingerprintIsStableAcrossTimestampTicksAndChangesOnMeaningfulUpdates() {
        val base = buildLiveTurnNotificationState(
            listOf(candidate(startedAtMs = 10_000L)),
            ResolvedLanguage.EN,
            accentArgb = 0x1E66F5,
        )
        val ticked = buildLiveTurnNotificationState(
            listOf(candidate(startedAtMs = 45_000L)),
            ResolvedLanguage.EN,
            accentArgb = 0x1E66F5,
        )
        assertEquals(base.fingerprint, ticked.fingerprint)

        val noChronometer = buildLiveTurnNotificationState(
            listOf(candidate(startedAtMs = 0L)),
            ResolvedLanguage.EN,
            accentArgb = 0x1E66F5,
        )
        assertNotEquals(base.fingerprint, noChronometer.fingerprint)

        val phaseChanged = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WAITING_DECISION)),
            ResolvedLanguage.EN,
            accentArgb = 0x1E66F5,
        )
        assertNotEquals(base.fingerprint, phaseChanged.fingerprint)

        val subagentChanged = buildLiveTurnNotificationState(
            listOf(candidate(activeSubagents = 2)),
            ResolvedLanguage.EN,
            accentArgb = 0x1E66F5,
        )
        assertNotEquals(base.fingerprint, subagentChanged.fingerprint)

        val decisionSubagentChanged = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WAITING_DECISION, activeSubagents = 1)),
            ResolvedLanguage.EN,
            accentArgb = 0x1E66F5,
        )
        assertNotEquals(phaseChanged.fingerprint, decisionSubagentChanged.fingerprint)

        val threadChanged = buildLiveTurnNotificationState(
            listOf(candidate(threadId = "thread-2")),
            ResolvedLanguage.EN,
            accentArgb = 0x1E66F5,
        )
        assertNotEquals(base.fingerprint, threadChanged.fingerprint)

        val accentChanged = buildLiveTurnNotificationState(
            listOf(candidate()),
            ResolvedLanguage.EN,
            accentArgb = 0xCBA6F7,
        )
        assertNotEquals(base.fingerprint, accentChanged.fingerprint)

        val langChanged = buildLiveTurnNotificationState(
            listOf(candidate()),
            ResolvedLanguage.VI,
            accentArgb = 0x1E66F5,
        )
        assertNotEquals(base.fingerprint, langChanged.fingerprint)

        val stoppingChanged = buildLiveTurnNotificationState(
            listOf(candidate(stopping = true)),
            ResolvedLanguage.EN,
            accentArgb = 0x1E66F5,
        )
        assertNotEquals(base.fingerprint, stoppingChanged.fingerprint)

        val pipeA = buildLiveTurnNotificationState(
            listOf(candidate(title = "a|b", threadId = "c")),
            ResolvedLanguage.EN,
        )
        val pipeB = buildLiveTurnNotificationState(
            listOf(candidate(title = "a", threadId = "b|c")),
            ResolvedLanguage.EN,
        )
        assertNotEquals(pipeA.fingerprint, pipeB.fingerprint)
    }

    @Test fun shouldAllowNotificationStopEnforcesExactActiveTurnMatch() {
        assertTrue(
            shouldAllowNotificationStop(
                connected = true,
                selectedThreadId = "t1",
                targetThreadId = "t1",
                busy = true,
                stopping = false,
                historyLoading = false,
                switching = false,
                activeTurnId = "turn-1",
                expectedTurnId = "turn-1",
            ),
        )
        assertFalse(shouldAllowNotificationStop(false, "t1", "t1", true, false, false, false, "turn-1", "turn-1"))
        assertFalse(shouldAllowNotificationStop(true, "t1", "t1", false, false, false, false, "turn-1", "turn-1"))
        assertFalse(shouldAllowNotificationStop(true, "t1", "t1", true, true, false, false, "turn-1", "turn-1"))
        assertFalse(shouldAllowNotificationStop(true, "t1", "t1", true, false, true, false, "turn-1", "turn-1"))
        assertFalse(shouldAllowNotificationStop(true, "t1", "t1", true, false, false, true, "turn-1", "turn-1"))
        assertFalse(shouldAllowNotificationStop(true, "t1", "t2", true, false, false, false, "turn-1", "turn-1"))
        assertFalse(shouldAllowNotificationStop(true, "t1", "t1", true, false, false, false, "", ""))
        assertFalse(shouldAllowNotificationStop(true, "t1", "t1", true, false, false, false, "turn-2", ""))
        assertFalse(shouldAllowNotificationStop(true, "t1", "t1", true, false, false, false, "turn-2", "turn-1"))
    }

    @Test fun isUrgentLiveTurnTransitionCoversUrgentAndCoalescedCases() {
        val idleEn = buildLiveTurnNotificationState(emptyList(), ResolvedLanguage.EN, accentArgb = 0x112233)
        val workingEn = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WORKING, activeSubagents = 0)),
            ResolvedLanguage.EN,
            accentArgb = 0x112233,
        )
        val workingSubEn = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WORKING, activeSubagents = 2)),
            ResolvedLanguage.EN,
            accentArgb = 0x112233,
        )
        val waitingSubEn = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WAITING_SUBAGENTS, activeSubagents = 1)),
            ResolvedLanguage.EN,
            accentArgb = 0x112233,
        )
        val waitingDecisionEn = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WAITING_DECISION)),
            ResolvedLanguage.EN,
            accentArgb = 0x112233,
        )
        val stoppingEn = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WORKING, stopping = true)),
            ResolvedLanguage.EN,
            accentArgb = 0x112233,
        )
        val workingVi = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WORKING, activeSubagents = 0)),
            ResolvedLanguage.VI,
            accentArgb = 0x112233,
        )
        val workingNewAccent = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WORKING, activeSubagents = 0)),
            ResolvedLanguage.EN,
            accentArgb = 0x445566,
        )
        val otherTitleWorking = buildLiveTurnNotificationState(
            listOf(candidate(phase = ExecutionPhase.WORKING, title = "Renamed chat")),
            ResolvedLanguage.EN,
            accentArgb = 0x112233,
        )

        // Urgent transitions flush immediately.
        assertTrue(isUrgentLiveTurnTransition(null, workingEn))
        assertTrue(isUrgentLiveTurnTransition(null, idleEn))
        assertTrue(isUrgentLiveTurnTransition(workingEn, idleEn))
        assertTrue(isUrgentLiveTurnTransition(idleEn, workingEn))
        assertTrue(isUrgentLiveTurnTransition(workingEn, stoppingEn))
        assertTrue(isUrgentLiveTurnTransition(stoppingEn, stoppingEn))
        assertTrue(isUrgentLiveTurnTransition(workingEn, waitingDecisionEn))
        assertTrue(isUrgentLiveTurnTransition(waitingDecisionEn, waitingDecisionEn))
        assertTrue(isUrgentLiveTurnTransition(workingEn, workingVi))
        assertTrue(isUrgentLiveTurnTransition(workingEn, workingNewAccent))

        // Non-urgent progress updates coalesce inside the trailing window.
        assertFalse(isUrgentLiveTurnTransition(workingEn, workingSubEn))
        assertFalse(isUrgentLiveTurnTransition(workingEn, waitingSubEn))
        assertFalse(isUrgentLiveTurnTransition(workingEn, otherTitleWorking))
        assertFalse(isUrgentLiveTurnTransition(waitingDecisionEn, workingEn))
    }
}
