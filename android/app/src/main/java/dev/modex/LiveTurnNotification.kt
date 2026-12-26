package dev.modex

internal data class LiveTurnCandidate(
    val profileId: String,
    val hostName: String = "",
    val relayHostId: String = "",
    val threadId: String,
    val turnId: String = "",
    val title: String = "",
    val agent: String = CODEX_AGENT,
    val phase: ExecutionPhase = ExecutionPhase.WORKING,
    val activeSubagents: Int = 0,
    val startedAtMs: Long = 0L,
    val isForeground: Boolean = false,
    val stopping: Boolean = false,
    val canStop: Boolean = false,
)

internal data class LiveTurnNotificationState(
    val active: Boolean,
    val title: String,
    val body: String,
    val profileId: String = "",
    val relayHostId: String = "",
    val threadId: String = "",
    val turnId: String = "",
    val startedAtMs: Long = 0L,
    val indeterminateProgress: Boolean = false,
    val canStop: Boolean = false,
    val stopping: Boolean = false,
    val activeCount: Int = 0,
    val fingerprint: String,
    val phase: ExecutionPhase = ExecutionPhase.IDLE,
    val lang: ResolvedLanguage = ResolvedLanguage.EN,
    val accentArgb: Int = 0,
)

internal fun isUrgentLiveTurnTransition(
    prev: LiveTurnNotificationState?,
    next: LiveTurnNotificationState,
): Boolean {
    if (prev == null) return true
    if (!next.active) return true
    if (!prev.active) return true
    if (next.stopping) return true
    if (next.phase == ExecutionPhase.WAITING_DECISION) return true
    if (prev.lang != next.lang || prev.accentArgb != next.accentArgb) return true
    return false
}

private fun escapeFingerprintPart(value: String): String =
    value.replace("\\", "\\\\").replace("|", "\\|")

private fun formatSubagentCount(count: Int, lang: ResolvedLanguage): String =
    if (lang == ResolvedLanguage.VI) {
        "$count tác nhân phụ"
    } else {
        if (count == 1) "1 subagent" else "$count subagents"
    }

internal fun shouldAllowNotificationStop(
    connected: Boolean,
    selectedThreadId: String,
    targetThreadId: String,
    busy: Boolean,
    stopping: Boolean,
    historyLoading: Boolean,
    switching: Boolean,
    activeTurnId: String,
    expectedTurnId: String,
): Boolean {
    if (!connected || !busy || stopping || historyLoading || switching) return false
    if (targetThreadId.isBlank() || selectedThreadId != targetThreadId) return false
    if (activeTurnId.isBlank() || expectedTurnId.isBlank() || activeTurnId != expectedTurnId) return false
    return true
}

internal fun buildLiveTurnNotificationState(
    candidates: List<LiveTurnCandidate>,
    lang: ResolvedLanguage = ModexI18n.current(),
    accentArgb: Int = 0,
): LiveTurnNotificationState {
    val active = candidates.filter {
        it.profileId.isNotBlank() &&
            it.threadId.isNotBlank() &&
            (it.phase != ExecutionPhase.IDLE || it.stopping)
    }
    if (active.isEmpty()) {
        return LiveTurnNotificationState(
            active = false,
            title = trNow("Modex connections", "Kết nối Modex", lang),
            body = trNow(
                "Your host keeps working. Tap to return to chat.",
                "Máy chủ vẫn đang chạy nền. Chạm để quay lại phiên chat.",
                lang,
            ),
            fingerprint = "idle|${lang.name}|$accentArgb",
            phase = ExecutionPhase.IDLE,
            lang = lang,
            accentArgb = accentArgb,
        )
    }

    val chosen = active.sortedWith(
        compareByDescending<LiveTurnCandidate> { it.isForeground }
            .thenByDescending { it.startedAtMs }
            .thenBy { it.profileId }
            .thenBy { it.threadId },
    ).first()

    val cleanTitle = sanitizePushTitle(chosen.title, 80)
    val cleanHost = sanitizePushTitle(chosen.hostName, 40)
    val agentLabel = formatRuntimeLabel(chosen.agent)
    val title = cleanTitle.ifBlank {
        listOf(cleanHost, agentLabel).filter { it.isNotBlank() }.joinToString(" · ")
            .ifBlank { trNow("Modex turn running", "Phiên Modex đang chạy", lang) }
    }

    val subagents = chosen.activeSubagents.coerceAtLeast(0)
    val phaseText = when {
        chosen.stopping -> trNow("Stopping…", "Đang dừng…", lang)
        chosen.phase == ExecutionPhase.WAITING_DECISION -> {
            val base = trNow("Waiting for your input", "Đang chờ bạn phản hồi", lang)
            if (subagents > 0) "$base · ${formatSubagentCount(subagents, lang)}" else base
        }
        chosen.phase == ExecutionPhase.WAITING_SUBAGENTS -> {
            if (subagents > 0) {
                trNow(
                    "Waiting for ${formatSubagentCount(subagents, ResolvedLanguage.EN)}",
                    "Đang chờ ${formatSubagentCount(subagents, ResolvedLanguage.VI)}",
                    lang,
                )
            } else {
                trNow("Waiting for subagents", "Đang chờ tác nhân phụ", lang)
            }
        }
        else -> {
            val base = trNow("Working", "Đang xử lý", lang)
            if (subagents > 0) "$base · ${formatSubagentCount(subagents, lang)}" else base
        }
    }

    val otherCount = active.size - 1
    val body = buildList {
        add(phaseText)
        if (otherCount > 0) {
            add(trNow("and $otherCount more running", "và $otherCount phiên khác đang chạy", lang))
        }
    }.joinToString(" · ")

    val indeterminateProgress = !chosen.stopping &&
        (chosen.phase == ExecutionPhase.WORKING || chosen.phase == ExecutionPhase.WAITING_SUBAGENTS)
    val canStop = chosen.canStop && !chosen.stopping && chosen.turnId.isNotBlank()
    val startedAtMs = chosen.startedAtMs.coerceAtLeast(0L)
    val showChronometer = startedAtMs > 0L && !chosen.stopping

    val fingerprint = listOf(
        "active",
        lang.name,
        accentArgb.toString(),
        escapeFingerprintPart(chosen.profileId),
        escapeFingerprintPart(chosen.relayHostId),
        escapeFingerprintPart(chosen.threadId),
        escapeFingerprintPart(chosen.turnId),
        escapeFingerprintPart(title),
        escapeFingerprintPart(body),
        chosen.phase.name,
        subagents.toString(),
        active.size.toString(),
        chosen.stopping.toString(),
        indeterminateProgress.toString(),
        canStop.toString(),
        showChronometer.toString(),
    ).joinToString("|")

    return LiveTurnNotificationState(
        active = true,
        title = title,
        body = body,
        profileId = chosen.profileId,
        relayHostId = chosen.relayHostId,
        threadId = chosen.threadId,
        turnId = chosen.turnId,
        startedAtMs = startedAtMs,
        indeterminateProgress = indeterminateProgress,
        canStop = canStop,
        stopping = chosen.stopping,
        activeCount = active.size,
        fingerprint = fingerprint,
        phase = chosen.phase,
        lang = lang,
        accentArgb = accentArgb,
    )
}
