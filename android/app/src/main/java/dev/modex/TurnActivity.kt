package dev.modex

internal enum class TurnStepKind { THOUGHT, COMMAND, WEB, FILE_CHANGE }

internal data class TurnActivityStep(
    val key: String,
    val kind: TurnStepKind,
    val entry: ChatEntry,
    val title: String,
    val subtitle: String,
    val body: String,
    val commandText: String,
    val codeLangLabel: String,
    val startedAtMs: Long?,
    val durationMs: Long?,
    val running: Boolean,
    val failed: Boolean,
)

internal data class TurnActivityBundle(
    val turnKey: String,
    val promptEntry: ChatEntry?,
    val steps: List<TurnActivityStep>,
    val thoughtCount: Int,
    val commandCount: Int,
    val webCount: Int,
    val fileCount: Int,
    val running: Boolean,
    val hasError: Boolean,
    val summaryMeta: TurnSummaryMeta? = null,
    val detailLoaded: Boolean = true,
)

internal fun turnActivityEntryBaseKey(entry: ChatEntry): String = if (entry.id.isNotBlank()) {
    "id:${entry.turnId.length}:${entry.turnId}:${entry.role}:${entry.id}"
} else {
    "legacy:${entry.turnId.length}:${entry.turnId}:${entry.role}:${entry.text.hashCode()}"
}

internal data class TurnActivityTarget(
    val turnKey: String,
    val focusStepKey: String? = null,
    val turnId: String = "",
)

internal data class TurnActivityIndex(
    val byPromptKey: Map<String, TurnActivityBundle>,
    val byTurnId: Map<String, TurnActivityBundle>,
    val byKey: Map<String, TurnActivityBundle>,
    val byEntryKey: Map<String, TurnActivityBundle> = emptyMap(),
    val stepKeyByEntryKey: Map<String, String> = emptyMap(),
) {
    fun forPrompt(entry: ChatEntry): TurnActivityBundle? =
        byPromptKey[promptActivityKey(entry)] ?: entry.turnId.takeIf(String::isNotBlank)?.let { byTurnId[it] }

    companion object {
        val EMPTY = TurnActivityIndex(emptyMap(), emptyMap(), emptyMap(), emptyMap(), emptyMap())
    }
}

internal fun promptActivityKey(entry: ChatEntry): String = when {
    entry.id.isNotBlank() -> "prompt:${entry.id}"
    entry.turnId.isNotBlank() -> "turn:${entry.turnId}"
    else -> "legacy:${entry.text.hashCode()}"
}

internal fun extractTurnActivities(
    entries: List<ChatEntry>,
    lang: ResolvedLanguage = ModexI18n.current(),
    loadedTurnEntries: Map<String, List<ChatEntry>> = emptyMap(),
): TurnActivityIndex {
    val byPromptKey = linkedMapOf<String, TurnActivityBundle>()
    val byTurnId = linkedMapOf<String, TurnActivityBundle>()
    val byKey = linkedMapOf<String, TurnActivityBundle>()
    val byEntryKey = linkedMapOf<String, TurnActivityBundle>()
    val stepKeyByEntryKey = linkedMapOf<String, String>()
    val keyOccurrences = mutableMapOf<String, Int>()
    val entryKeyOccurrences = mutableMapOf<String, Int>()

    var activeTurnKey: String? = null
    var activePrompt: ChatEntry? = null
    var activePromptEntryKey: String? = null
    var activeSteps = mutableListOf<TurnActivityStep>()
    var activeStepEntryKeys = mutableListOf<Pair<String, String>>()
    var activeSummaryMeta: TurnSummaryMeta? = null
    var activeSummaryTurnId: String = ""
    var activeSummaryEntryKeys = mutableListOf<String>()
    var bucketStepOccurrences = mutableMapOf<String, Int>()

    fun uniqueKey(base: String): String {
        val seen = keyOccurrences.getOrDefault(base, 0)
        keyOccurrences[base] = seen + 1
        return if (seen == 0) base else "$base:$seen"
    }

    fun uniqueEntryKey(entry: ChatEntry): String {
        val base = turnActivityEntryBaseKey(entry)
        val seen = entryKeyOccurrences.getOrDefault(base, 0)
        entryKeyOccurrences[base] = seen + 1
        return if (seen == 0) base else "$base:occ:$seen"
    }

    fun uniqueStepKey(base: String): String {
        val seen = bucketStepOccurrences.getOrDefault(base, 0)
        bucketStepOccurrences[base] = seen + 1
        return if (seen == 0) base else "$base:dup:$seen"
    }

    fun buildStep(entry: ChatEntry, turnKey: String): TurnActivityStep {
        val running = entry.status == "inProgress"
        val failed = isWorkEntryFailed(entry)
        val stepBase = "$turnKey:${entry.role}:${entry.id.ifBlank { entry.text.hashCode().toString() }}"
        val stepKey = uniqueStepKey(stepBase)
        return when (entry.role) {
            "reasoning" -> {
                val previewSource = entry.summaryParts.lastOrNull { it.isNotBlank() }.orEmpty().ifBlank { entry.text }
                val title = reasoningLabel(previewSource).ifBlank {
                    entry.text.trim().lineSequence().firstOrNull { it.isNotBlank() }.orEmpty()
                }
                TurnActivityStep(
                    key = stepKey,
                    kind = TurnStepKind.THOUGHT,
                    entry = entry,
                    title = title,
                    subtitle = "",
                    body = entry.text.trim(),
                    commandText = "",
                    codeLangLabel = "",
                    startedAtMs = entry.startedAtMs,
                    durationMs = entry.durationMs,
                    running = running,
                    failed = false,
                )
            }
            "command" -> {
                val unwrapped = unwrapShellCommand(entry.command).trim()
                val firstLineCmd = unwrapped.lineSequence().firstOrNull { it.isNotBlank() }.orEmpty()
                val hasActivity = entry.activity.isNotBlank()
                val title = if (hasActivity) {
                    entry.activity.lineSequence().firstOrNull { it.isNotBlank() }?.trim().orEmpty()
                } else {
                    firstLineCmd.ifBlank { trNow("Shell command", "Lệnh shell", lang) }
                }
                val subtitle = if (hasActivity) firstLineCmd else ""
                TurnActivityStep(
                    key = stepKey,
                    kind = TurnStepKind.COMMAND,
                    entry = entry,
                    title = title,
                    subtitle = subtitle,
                    body = entry.text,
                    commandText = unwrapped,
                    codeLangLabel = "sh",
                    startedAtMs = entry.startedAtMs,
                    durationMs = entry.durationMs,
                    running = running,
                    failed = failed,
                )
            }
            "web" -> {
                val title = entry.command.ifBlank { trNow("Web search", "Tìm kiếm web", lang) }
                TurnActivityStep(
                    key = stepKey,
                    kind = TurnStepKind.WEB,
                    entry = entry,
                    title = title,
                    subtitle = "",
                    body = entry.text,
                    commandText = "",
                    codeLangLabel = "web",
                    startedAtMs = entry.startedAtMs,
                    durationMs = entry.durationMs,
                    running = running,
                    failed = failed,
                )
            }
            else -> {
                val paths = entry.command.lines().map { it.trim() }.filter { it.isNotBlank() }
                val interrupted = entry.status in listOf("interrupted", "cancelled", "canceled")
                val title = when (paths.size) {
                    0 -> trNow("File changes", "Thay đổi tệp", lang)
                    1 -> when {
                        running -> trNow("Editing ${paths.single()}", "Đang sửa ${paths.single()}", lang)
                        failed || interrupted -> trNow("File changes ${paths.single()}", "Thay đổi tệp ${paths.single()}", lang)
                        else -> trNow("Edited ${paths.single()}", "Đã sửa ${paths.single()}", lang)
                    }
                    else -> when {
                        running -> trNow("Editing ${paths.size} files", "Đang sửa ${paths.size} tệp", lang)
                        failed || interrupted -> trNow("File changes ${paths.size} files", "Thay đổi tệp ${paths.size} tệp", lang)
                        else -> trNow("Edited ${paths.size} files", "Đã sửa ${paths.size} tệp", lang)
                    }
                }
                TurnActivityStep(
                    key = stepKey,
                    kind = TurnStepKind.FILE_CHANGE,
                    entry = entry,
                    title = title,
                    subtitle = paths.joinToString(", "),
                    body = entry.text,
                    commandText = "",
                    codeLangLabel = "diff",
                    startedAtMs = entry.startedAtMs,
                    durationMs = entry.durationMs,
                    running = running,
                    failed = failed,
                )
            }
        }
    }

    fun flushBucket() {
        val turnKey = activeTurnKey ?: return
        val meta = activeSummaryMeta
        if (activeSteps.isNotEmpty() || meta != null || activePrompt != null) {
            val stepsCopy = activeSteps.toList()
            val detailLoaded = stepsCopy.isNotEmpty() || meta == null
            val bundle = TurnActivityBundle(
                turnKey = turnKey,
                promptEntry = activePrompt,
                steps = stepsCopy,
                thoughtCount = if (stepsCopy.isNotEmpty()) stepsCopy.count { it.kind == TurnStepKind.THOUGHT } else meta?.thoughtCount ?: 0,
                commandCount = if (stepsCopy.isNotEmpty()) stepsCopy.count { it.kind == TurnStepKind.COMMAND } else meta?.commandCount ?: 0,
                webCount = if (stepsCopy.isNotEmpty()) stepsCopy.count { it.kind == TurnStepKind.WEB } else meta?.webCount ?: 0,
                fileCount = if (stepsCopy.isNotEmpty()) stepsCopy.count { it.kind == TurnStepKind.FILE_CHANGE } else meta?.fileCount ?: 0,
                running = stepsCopy.any { it.running },
                hasError = if (stepsCopy.isNotEmpty()) stepsCopy.any { it.failed } else (meta?.failedCount ?: 0) > 0,
                summaryMeta = meta,
                detailLoaded = detailLoaded,
            )
            byKey[turnKey] = bundle
            activePromptEntryKey?.let { ek -> byEntryKey[ek] = bundle }
            activeSummaryEntryKeys.forEach { ek -> byEntryKey[ek] = bundle }
            activeStepEntryKeys.forEach { (ek, sk) ->
                byEntryKey[ek] = bundle
                stepKeyByEntryKey[ek] = sk
            }
            val resolvedTurnId = activePrompt?.turnId?.takeIf(String::isNotBlank)
                ?: activeSummaryTurnId.takeIf(String::isNotBlank)
                ?: stepsCopy.firstOrNull { it.entry.turnId.isNotBlank() }?.entry?.turnId.orEmpty()
            activePrompt?.let { prompt ->
                byPromptKey.putIfAbsent(promptActivityKey(prompt), bundle)
                if (resolvedTurnId.isNotBlank() && (stepsCopy.isNotEmpty() || meta != null)) {
                    byTurnId[resolvedTurnId] = bundle
                }
            }
            if (activePrompt == null && (stepsCopy.isNotEmpty() || meta != null) && resolvedTurnId.isNotBlank()) {
                byTurnId.putIfAbsent(resolvedTurnId, bundle)
            }
        }
        activeTurnKey = null
        activePrompt = null
        activePromptEntryKey = null
        activeSteps = mutableListOf()
        activeStepEntryKeys = mutableListOf()
        activeSummaryMeta = null
        activeSummaryTurnId = ""
        activeSummaryEntryKeys = mutableListOf()
        bucketStepOccurrences = mutableMapOf()
    }

    for (entry in entries) {
        when (entry.role) {
            "You" -> {
                flushBucket()
                activeTurnKey = uniqueKey(promptActivityKey(entry))
                activePrompt = entry
                activePromptEntryKey = uniqueEntryKey(entry)
            }
            "turn_summary" -> {
                val meta = entry.turnSummary ?: continue
                if (activeTurnKey == null) {
                    val leadId = entry.turnId.ifBlank { "leading" }
                    activeTurnKey = uniqueKey("turn:$leadId")
                    activePrompt = null
                    activePromptEntryKey = null
                }
                activeSummaryMeta = meta
                activeSummaryTurnId = entry.turnId.ifBlank { activePrompt?.turnId.orEmpty() }
                activeSummaryEntryKeys += uniqueEntryKey(entry)
                val hydrated = loadedTurnEntries[activeSummaryTurnId]
                    ?: loadedTurnEntries[entry.turnId]
                    ?: emptyList()
                if (hydrated.isNotEmpty() && activeSteps.isEmpty()) {
                    hydrated.forEach { raw ->
                        if (raw.role == "reasoning" && raw.text.isBlank()) return@forEach
                        if (raw.role !in listOf("reasoning", "command", "web", "file_change")) return@forEach
                        val step = buildStep(raw, activeTurnKey!!)
                        activeSteps += step
                        activeStepEntryKeys += (uniqueEntryKey(raw) to step.key)
                    }
                }
            }
            "reasoning", "command", "web", "file_change" -> {
                if (entry.role == "reasoning" && entry.text.isBlank()) continue
                if (activeTurnKey == null) {
                    val leadId = entry.turnId.ifBlank { "leading" }
                    activeTurnKey = uniqueKey("turn:$leadId")
                    activePrompt = null
                    activePromptEntryKey = null
                }
                val step = buildStep(entry, activeTurnKey!!)
                activeSteps += step
                activeStepEntryKeys += (uniqueEntryKey(entry) to step.key)
            }
            else -> Unit
        }
    }
    flushBucket()
    return TurnActivityIndex(
        byPromptKey = byPromptKey,
        byTurnId = byTurnId,
        byKey = byKey,
        byEntryKey = byEntryKey,
        stepKeyByEntryKey = stepKeyByEntryKey,
    )
}

internal fun compactActivityEntryTitle(
    entry: ChatEntry,
    lang: ResolvedLanguage = ModexI18n.current(),
): String = when (entry.role) {
    "web" -> entry.command.ifBlank { trNow("Web search", "Tìm kiếm web", lang) }
    "file_change" -> {
        val paths = entry.command.lines().map { it.trim() }.filter { it.isNotBlank() }
        val running = entry.status == "inProgress"
        val interrupted = entry.status in listOf("interrupted", "cancelled", "canceled")
        val failed = isWorkEntryFailed(entry)
        when (paths.size) {
            0 -> trNow("File changes", "Thay đổi tệp", lang)
            1 -> {
                val base = paths.single().substringAfterLast('/')
                when {
                    running -> trNow("Editing $base", "Đang sửa $base", lang)
                    failed || interrupted -> trNow("File changes $base", "Thay đổi tệp $base", lang)
                    else -> trNow("Edited $base", "Đã sửa $base", lang)
                }
            }
            else -> when {
                running -> trNow("Editing ${paths.size} files", "Đang sửa ${paths.size} tệp", lang)
                failed || interrupted -> trNow("File changes ${paths.size} files", "Thay đổi ${paths.size} tệp", lang)
                else -> trNow("Edited ${paths.size} files", "Đã sửa ${paths.size} tệp", lang)
            }
        }
    }
    else -> {
        val hasActivity = entry.activity.isNotBlank()
        if (hasActivity) {
            entry.activity.lineSequence().firstOrNull { it.isNotBlank() }?.trim().orEmpty()
        } else {
            unwrapShellCommand(entry.command).trim().lineSequence().firstOrNull { it.isNotBlank() }.orEmpty()
                .ifBlank { trNow("Shell command", "Lệnh shell", lang) }
        }
    }
}

internal fun resolveDisplayTurnTargets(
    displayItems: List<TranscriptDisplayItem>,
    turnActivities: TurnActivityIndex,
): Map<String, TurnActivityTarget> {
    if (turnActivities.byEntryKey.isEmpty() && turnActivities.byPromptKey.isEmpty()) return emptyMap()
    val occurrences = mutableMapOf<String, Int>()
    val result = HashMap<String, TurnActivityTarget>(displayItems.size)
    fun nextEntryKey(entry: ChatEntry): String {
        val base = turnActivityEntryBaseKey(entry)
        val seen = occurrences.getOrDefault(base, 0)
        occurrences[base] = seen + 1
        return if (seen == 0) base else "$base:occ:$seen"
    }
    for (item in displayItems) {
        when (item) {
            is TranscriptDisplayItem.Entry -> {
                val entry = item.entry
                when (entry.role) {
                    "You" -> {
                        val ek = nextEntryKey(entry)
                        val bundle = turnActivities.byEntryKey[ek] ?: turnActivities.forPrompt(entry)
                        if (bundle != null && bundle.steps.isNotEmpty()) {
                            result[item.key] = TurnActivityTarget(bundle.turnKey, null, entry.turnId)
                        }
                    }
                    "command", "web", "file_change" -> {
                        val ek = nextEntryKey(entry)
                        val bundle = turnActivities.byEntryKey[ek]
                            ?: entry.turnId.takeIf(String::isNotBlank)?.let { turnActivities.byTurnId[it] }
                        val stepKey = turnActivities.stepKeyByEntryKey[ek]
                        if (bundle != null && bundle.steps.isNotEmpty()) {
                            result[item.key] = TurnActivityTarget(bundle.turnKey, stepKey, entry.turnId)
                        }
                    }
                    "reasoning" -> if (entry.text.isNotBlank()) nextEntryKey(entry)
                    else -> Unit
                }
            }
            is TranscriptDisplayItem.TurnSummary -> {
                result[item.key] = TurnActivityTarget(item.turnKey, item.focusStepKey, item.turnId)
            }
            is TranscriptDisplayItem.LiveTurn -> {
                if (item.hasSteps && item.turnKey.isNotBlank()) {
                    result[item.key] = TurnActivityTarget(item.turnKey, item.focusStepKey, item.turnId)
                }
            }
            is TranscriptDisplayItem.ActivityGroup -> {
                var matched: TurnActivityBundle? = null
                var runningStepKey: String? = null
                var failedStepKey: String? = null
                var firstStepKey: String? = null
                for (entry in item.entries) {
                    val ek = nextEntryKey(entry)
                    val stepKey = turnActivities.stepKeyByEntryKey[ek]
                    if (matched == null) matched = turnActivities.byEntryKey[ek]
                    if (firstStepKey == null && stepKey != null) firstStepKey = stepKey
                    if (runningStepKey == null && entry.status == "inProgress" && stepKey != null) runningStepKey = stepKey
                    if (failedStepKey == null && isWorkEntryFailed(entry) && stepKey != null) failedStepKey = stepKey
                }
                if (matched == null) {
                    matched = item.entries.firstOrNull()?.turnId?.takeIf(String::isNotBlank)?.let { turnActivities.byTurnId[it] }
                }
                if (matched != null && matched.steps.isNotEmpty()) {
                    result[item.key] = TurnActivityTarget(
                        turnKey = matched.turnKey,
                        focusStepKey = runningStepKey ?: failedStepKey ?: firstStepKey,
                    )
                }
            }
            is TranscriptDisplayItem.DiffSummary -> {
                var matched: TurnActivityBundle? = null
                var firstStepKey: String? = null
                for (entry in item.sourceEntries) {
                    val ek = nextEntryKey(entry)
                    if (matched == null) matched = turnActivities.byEntryKey[ek]
                    if (firstStepKey == null) firstStepKey = turnActivities.stepKeyByEntryKey[ek]
                }
                if (matched != null && matched.steps.isNotEmpty()) {
                    result[item.key] = TurnActivityTarget(matched.turnKey, firstStepKey)
                }
            }
        }
    }
    return result
}

internal fun resolveDisplayTurnBundles(
    displayItems: List<TranscriptDisplayItem>,
    turnActivities: TurnActivityIndex,
): Map<String, TurnActivityBundle> {
    val targets = resolveDisplayTurnTargets(displayItems, turnActivities)
    if (targets.isEmpty()) return emptyMap()
    val result = HashMap<String, TurnActivityBundle>(targets.size)
    targets.forEach { (itemKey, target) ->
        turnActivities.byKey[target.turnKey]?.let { result[itemKey] = it }
    }
    return result
}

internal fun formatTurnActivitySummaryCounts(
    bundle: TurnActivityBundle,
    lang: ResolvedLanguage = ModexI18n.current(),
): String {
    val parts = buildList {
        if (bundle.thoughtCount > 0) {
            add(
                if (bundle.thoughtCount == 1) trNow("1 thought", "1 suy nghĩ", lang)
                else trNow("${bundle.thoughtCount} thoughts", "${bundle.thoughtCount} suy nghĩ", lang),
            )
        }
        if (bundle.commandCount > 0) {
            add(
                if (bundle.commandCount == 1) trNow("1 command", "1 lệnh", lang)
                else trNow("${bundle.commandCount} commands", "${bundle.commandCount} lệnh", lang),
            )
        }
        if (bundle.fileCount > 0) {
            add(
                if (bundle.fileCount == 1) trNow("1 edit", "1 sửa đổi", lang)
                else trNow("${bundle.fileCount} edits", "${bundle.fileCount} sửa đổi", lang),
            )
        }
        if (bundle.webCount > 0) {
            add(
                if (bundle.webCount == 1) trNow("1 search", "1 tìm kiếm", lang)
                else trNow("${bundle.webCount} searches", "${bundle.webCount} tìm kiếm", lang),
            )
        }
    }
    return parts.joinToString(" · ").ifEmpty {
        val count = if (bundle.steps.isNotEmpty()) bundle.steps.size else (bundle.summaryMeta?.totalSteps ?: 0)
        if (count == 1) trNow("1 step", "1 bước", lang) else trNow("$count steps", "$count bước", lang)
    }
}

internal fun formatTurnActivityRowHeadline(
    bundle: TurnActivityBundle,
    lang: ResolvedLanguage = ModexI18n.current(),
): Pair<TurnStepKind, String> {
    if (bundle.steps.isEmpty() && bundle.summaryMeta != null) {
        val meta = bundle.summaryMeta
        val kind = when (meta.leadKind) {
            "thought" -> TurnStepKind.THOUGHT
            "file_change" -> TurnStepKind.FILE_CHANGE
            "web" -> TurnStepKind.WEB
            else -> TurnStepKind.COMMAND
        }
        val title = meta.headline.ifBlank { formatTurnActivitySummaryCounts(bundle, lang) }
        return kind to title
    }
    val workSteps = bundle.steps.filter { it.kind != TurnStepKind.THOUGHT }
    if (workSteps.isEmpty()) {
        val title = if (bundle.thoughtCount <= 1) {
            bundle.steps.firstOrNull()?.title?.ifBlank { trNow("Thought", "Suy nghĩ", lang) }
                ?: trNow("Thought", "Suy nghĩ", lang)
        } else {
            bundle.steps.lastOrNull()?.title?.ifBlank {
                trNow("${bundle.thoughtCount} thoughts", "${bundle.thoughtCount} suy nghĩ", lang)
            } ?: trNow("${bundle.thoughtCount} thoughts", "${bundle.thoughtCount} suy nghĩ", lang)
        }
        return TurnStepKind.THOUGHT to title
    }
    if (workSteps.size == 1) {
        val only = workSteps.single()
        return only.kind to only.title
    }
    val lead = workSteps.firstOrNull { it.failed }
        ?: workSteps.firstOrNull { it.running }
        ?: workSteps.first()
    return lead.kind to "${lead.title} · +${workSteps.size - 1}"
}

internal fun resolveLiveWorkAction(
    liveBundle: TurnActivityBundle?,
    reasoningTimeline: List<ChatEntry>,
    latestPromptIndex: Int,
    activeWork: ChatEntry?,
    activeTurnId: String,
    stopping: Boolean,
    executionPhase: ExecutionPhase,
    effectiveSubagents: Int,
    lang: ResolvedLanguage = ModexI18n.current(),
): String {
    if (stopping) return trNow("Stopping", "Đang dừng", lang)
    if (executionPhase == ExecutionPhase.WAITING_SUBAGENTS) {
        return if (effectiveSubagents <= 1) {
            trNow("Waiting for subagent", "Đang chờ tác nhân phụ", lang)
        } else {
            trNow("Waiting for $effectiveSubagents subagents", "Đang chờ $effectiveSubagents tác nhân phụ", lang)
        }
    }
    if (executionPhase == ExecutionPhase.WAITING_DECISION) {
        return trNow("Waiting for approval", "Đang chờ duyệt", lang)
    }
    val stepTitle: (TurnActivityStep) -> String = { step ->
        if (step.kind == TurnStepKind.THOUGHT) {
            reasoningLabel(step.entry.summaryParts.lastOrNull { it.isNotBlank() }.orEmpty().ifBlank { step.entry.text })
                .ifBlank { step.title }
        } else {
            step.title
        }
    }
    liveBundle?.steps?.lastOrNull { it.running }?.let { runningStep ->
        val title = stepTitle(runningStep)
        if (title.isNotBlank()) return title
    }
    liveBundle?.steps?.lastOrNull()?.let { latestStep ->
        val title = stepTitle(latestStep)
        if (title.isNotBlank()) return title
    }
    val reasoning = if (activeWork != null && latestPromptIndex >= 0) {
        reasoningTimeline.drop(latestPromptIndex + 1).lastOrNull { it.role == "reasoning" }
    } else {
        activeTurnId.takeIf(String::isNotBlank)?.let { turnId ->
            reasoningTimeline.lastOrNull { it.role == "reasoning" && it.turnId == turnId }
        } ?: reasoningTimeline.lastOrNull {
            it.role == "reasoning" && it.status == "inProgress" && (activeTurnId.isBlank() || it.turnId.isBlank() || it.turnId == activeTurnId)
        }
    }
    val fromReasoning = reasoning?.let {
        reasoningLabel(it.summaryParts.lastOrNull { part -> part.isNotBlank() }.orEmpty().ifBlank { it.text })
    }.orEmpty()
    return fromReasoning.ifBlank { trNow("Working", "Đang làm việc", lang) }
}

internal fun resolveBundleDiffTotals(bundle: TurnActivityBundle): Pair<Int, Int> {
    if (bundle.steps.isEmpty() && bundle.summaryMeta != null) {
        return bundle.summaryMeta.diffAdded to bundle.summaryMeta.diffRemoved
    }
    val fileEntries = bundle.steps.filter { it.kind == TurnStepKind.FILE_CHANGE }.map { it.entry }
    if (fileEntries.isEmpty()) return 0 to 0
    val summary = summarizeTurnFileChanges(fileEntries) ?: return 0 to 0
    return summary.totalAdded to summary.totalRemoved
}
