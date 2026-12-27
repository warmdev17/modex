package dev.modex

import android.content.ClipData
import android.content.ClipboardManager
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.EnterTransition
import androidx.compose.animation.ExitTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.Saver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay

internal const val ONBOARDING_TOTAL_STEPS = 3

internal enum class OnboardingGoalKey { CODING, REVIEW, MULTI_AGENT, OPS, LEARNING }

internal data class OnboardingGoalPreset(
    val key: OnboardingGoalKey,
    val labelEn: String,
    val labelVi: String,
    val icon: ChatIcon,
) {
    fun label(lang: ResolvedLanguage): String = if (lang == ResolvedLanguage.VI) labelVi else labelEn

    fun matches(raw: String): Boolean {
        val clean = raw.trim().lowercase()
        return clean == labelEn.lowercase() || clean == labelVi.lowercase()
    }
}

internal val ONBOARDING_GOAL_PRESETS: List<OnboardingGoalPreset> = listOf(
    OnboardingGoalPreset(OnboardingGoalKey.CODING, "Coding & debugging", "Code & sửa lỗi", ChatIcon.Terminal),
    OnboardingGoalPreset(OnboardingGoalKey.REVIEW, "Reviewing PRs & diffs", "Duyệt PR & xem diff", ChatIcon.Fork),
    OnboardingGoalPreset(OnboardingGoalKey.MULTI_AGENT, "Multi-agent workflows", "Phối hợp đa agent", ChatIcon.Activity),
    OnboardingGoalPreset(OnboardingGoalKey.OPS, "Remote server / VPS ops", "Quản trị server / VPS", ChatIcon.Computer),
    OnboardingGoalPreset(OnboardingGoalKey.LEARNING, "Learning & exploration", "Học hỏi & khám phá", ChatIcon.Search),
)

internal data class OnboardingAgentHint(
    val id: String,
    val name: String,
    val hintEn: String,
    val hintVi: String,
    val goals: Set<OnboardingGoalKey>,
)

internal val ONBOARDING_AGENT_HINTS: List<OnboardingAgentHint> = listOf(
    OnboardingAgentHint(
        id = CODEX_AGENT,
        name = "Codex",
        hintEn = "Strong for coding, refactors, and diff checks. Run codex login on your host.",
        hintVi = "Mạnh về code, refactor và soát diff. Chạy codex login trên host.",
        goals = setOf(OnboardingGoalKey.CODING, OnboardingGoalKey.REVIEW, OnboardingGoalKey.OPS),
    ),
    OnboardingAgentHint(
        id = ANTIGRAVITY_AGENT,
        name = "Antigravity",
        hintEn = "Built for multi-agent planning and workspace runs. Sign in via agy CLI on your host.",
        hintVi = "Mạnh về lập kế hoạch đa tác nhân. Đăng nhập qua agy CLI trên host.",
        goals = setOf(OnboardingGoalKey.MULTI_AGENT, OnboardingGoalKey.CODING, OnboardingGoalKey.LEARNING),
    ),
    OnboardingAgentHint(
        id = OPENCODE_AGENT,
        name = "OpenCode",
        hintEn = "Flexible model switching and custom modes. Configure providers on your host.",
        hintVi = "Linh hoạt đổi model và chế độ. Cấu hình nhà cung cấp ngay trên host.",
        goals = setOf(OnboardingGoalKey.CODING, OnboardingGoalKey.LEARNING, OnboardingGoalKey.OPS),
    ),
    OnboardingAgentHint(
        id = "claude",
        name = "Claude Code",
        hintEn = "Strong PR reviews and deep codebase analysis. Run claude login on your host.",
        hintVi = "Rất tốt khi duyệt PR và đọc code sâu. Chạy claude login trên host.",
        goals = setOf(OnboardingGoalKey.REVIEW, OnboardingGoalKey.LEARNING, OnboardingGoalKey.MULTI_AGENT),
    ),
)

internal data class OnboardingStarterCard(
    val id: String,
    val slug: String,
    val titleEn: String,
    val titleVi: String,
    val bodyEn: String,
    val bodyVi: String,
    val goals: Set<OnboardingGoalKey>,
)

internal val ONBOARDING_STARTER_CARDS: List<OnboardingStarterCard> = listOf(
    OnboardingStarterCard(
        id = "debug",
        slug = "debug-failing-test",
        titleEn = "Debug a failing test",
        titleVi = "Sửa test đang lỗi",
        bodyEn = "Run the failing test, trace the root cause, make the smallest fix, and re-run to verify.",
        bodyVi = "Chạy test bị lỗi, tìm nguyên nhân gốc, sửa gọn nhất có thể rồi chạy lại kiểm chứng.",
        goals = setOf(OnboardingGoalKey.CODING),
    ),
    OnboardingStarterCard(
        id = "review",
        slug = "review-diff",
        titleEn = "Review uncommitted diff",
        titleVi = "Duyệt diff chưa commit",
        bodyEn = "Review my git diff for bugs, edge cases, and regressions. Summarize findings by severity.",
        bodyVi = "Kiểm tra git diff để tìm lỗi, edge case và regression. Tóm tắt theo mức độ nghiêm trọng.",
        goals = setOf(OnboardingGoalKey.REVIEW),
    ),
    OnboardingStarterCard(
        id = "ops",
        slug = "inspect-host-health",
        titleEn = "Inspect host health",
        titleVi = "Kiểm tra tình trạng host",
        bodyEn = "Check service status, recent error logs, disk usage, and open ports without restarting anything.",
        bodyVi = "Kiểm tra trạng thái dịch vụ, log lỗi gần đây, dung lượng đĩa và cổng đang mở mà chưa khởi động lại gì.",
        goals = setOf(OnboardingGoalKey.OPS),
    ),
    OnboardingStarterCard(
        id = "orch",
        slug = "plan-multi-step",
        titleEn = "Plan a multi-step feature",
        titleVi = "Lên kế hoạch đa bước",
        bodyEn = "Break down this feature into scoped steps with clear acceptance checks before editing files.",
        bodyVi = "Chia tính năng này thành từng bước rõ ràng kèm tiêu chí kiểm chứng trước khi sửa file.",
        goals = setOf(OnboardingGoalKey.MULTI_AGENT),
    ),
    OnboardingStarterCard(
        id = "explore",
        slug = "map-codebase",
        titleEn = "Map this codebase",
        titleVi = "Vẽ bản đồ codebase",
        bodyEn = "Explain this repository architecture, key entry points, data flow, and how to run tests.",
        bodyVi = "Giải thích kiến trúc repo này, các điểm vào chính, luồng dữ liệu và cách chạy test.",
        goals = setOf(OnboardingGoalKey.LEARNING),
    ),
)

internal fun stepOnboarding(current: Int, delta: Int): Int =
    (current + delta).coerceIn(0, ONBOARDING_TOTAL_STEPS - 1)

internal fun selectedOnboardingGoalKeys(goals: List<String>): Set<OnboardingGoalKey> =
    buildSet {
        for (goal in goals) {
            for (preset in ONBOARDING_GOAL_PRESETS) {
                if (preset.matches(goal)) add(preset.key)
            }
        }
    }

internal fun toggleOnboardingGoal(
    current: List<String>,
    preset: OnboardingGoalPreset,
    lang: ResolvedLanguage,
): List<String> {
    val clean = sanitizeUserGoals(current)
    val exists = clean.any { preset.matches(it) }
    if (exists) {
        return clean.filterNot { preset.matches(it) }
    }
    if (clean.size >= MAX_USER_GOALS) return clean
    return sanitizeUserGoals(clean + preset.label(lang))
}

internal fun addCustomOnboardingGoal(current: List<String>, raw: String): List<String> {
    val cleanCurrent = sanitizeUserGoals(current)
    if (cleanCurrent.size >= MAX_USER_GOALS) return cleanCurrent
    val trimmed = sanitizeUserGoals(listOf(raw)).firstOrNull().orEmpty()
    if (trimmed.isEmpty()) return cleanCurrent
    if (cleanCurrent.any { it.equals(trimmed, ignoreCase = true) }) return cleanCurrent
    return sanitizeUserGoals(cleanCurrent + trimmed)
}

internal fun orderedOnboardingAgentHints(selectedKeys: Set<OnboardingGoalKey>): List<OnboardingAgentHint> {
    if (selectedKeys.isEmpty()) return ONBOARDING_AGENT_HINTS
    return ONBOARDING_AGENT_HINTS.sortedByDescending { hint -> hint.goals.count { it in selectedKeys } }
}

internal fun orderedOnboardingStarters(selectedKeys: Set<OnboardingGoalKey>): List<OnboardingStarterCard> {
    val ordered = if (selectedKeys.isEmpty()) {
        ONBOARDING_STARTER_CARDS
    } else {
        ONBOARDING_STARTER_CARDS.sortedByDescending { card -> card.goals.count { it in selectedKeys } }
    }
    return ordered.take(3)
}

private val StringListStateSaver: Saver<List<String>, ArrayList<String>> = Saver(
    save = { ArrayList(it) },
    restore = { it.toList() },
)

@Composable
internal fun OnboardingScreen(
    appPrefs: AppPreferences,
    snippetStore: PromptSnippetStore,
    isReplay: Boolean = false,
    onComplete: (List<String>) -> Unit,
    onSkip: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val lang = LocalAppLanguage.current
    val context = LocalContext.current

    var step by rememberSaveable { mutableIntStateOf(0) }
    var draftGoals by rememberSaveable(stateSaver = StringListStateSaver) {
        mutableStateOf(sanitizeUserGoals(appPrefs.userGoals))
    }
    var customGoal by rememberSaveable { mutableStateOf("") }
    var copiedId by remember { mutableStateOf<String?>(null) }
    var savedNoticeSlug by remember { mutableStateOf<String?>(null) }
    var themePickerSlot by rememberSaveable { mutableStateOf<ThemeEditSlot?>(null) }

    LaunchedEffect(copiedId) {
        if (copiedId != null) {
            delay(1500)
            copiedId = null
        }
    }
    LaunchedEffect(savedNoticeSlug) {
        if (savedNoticeSlug != null) {
            delay(1800)
            savedNoticeSlug = null
        }
    }

    BackHandler(enabled = step > 0) {
        step = stepOnboarding(step, -1)
    }
    BackHandler(enabled = step == 0 && isReplay) {
        onSkip()
    }

    val selectedKeys = remember(draftGoals) { selectedOnboardingGoalKeys(draftGoals) }
    val glassy = uiStyle == ModexUiStyle.GLASSY

    Box(
        Modifier
            .fillMaxSize()
            .modexAmbientGlassBackdrop(),
    ) {
        Column(Modifier.fillMaxSize()) {
            // Compact 56dp header matching DESIGN.md
            ModexGlassTopBar(applyStatusBarPadding = true, applyHorizontalCutoutPadding = true) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .height(56.dp)
                        .padding(horizontal = 16.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Column(Modifier.weight(1f)) {
                        Text(
                            tr("Welcome to Modex", "Chào mừng đến Modex"),
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.semantics { heading() },
                        )
                        Text(
                            tr(
                                "Step ${step + 1} of $ONBOARDING_TOTAL_STEPS",
                                "Bước ${step + 1} / $ONBOARDING_TOTAL_STEPS",
                            ),
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                            maxLines = 1,
                        )
                    }
                    TextButton(
                        onClick = onSkip,
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(tr("Skip", "Bỏ qua"), color = palette.subtext)
                    }
                }
            }

            // Scrollable step body
            Box(
                Modifier
                    .weight(1f)
                    .fillMaxWidth()
                    .modexSymmetricCutoutHorizontalPadding(),
            ) {
                AnimatedContent(
                    targetState = step,
                    transitionSpec = {
                        if (!enhanced) {
                            EnterTransition.None togetherWith ExitTransition.None
                        } else {
                            val dir = if (targetState > initialState) 1 else -1
                            (fadeIn(tween(180)) + slideInHorizontally(tween(220)) { (it / 8) * dir }) togetherWith
                                (fadeOut(tween(120)) + slideOutHorizontally(tween(160)) { -(it / 10) * dir })
                        }
                    },
                    label = "onboardingStep",
                ) { activeStep ->
                    Column(
                        Modifier
                            .fillMaxSize()
                            .verticalScroll(rememberScrollState())
                            .padding(horizontal = 16.dp, vertical = 14.dp),
                        verticalArrangement = Arrangement.spacedBy(14.dp),
                    ) {
                        when (activeStep) {
                            0 -> OnboardingGoalsStep(
                                draftGoals = draftGoals,
                                customGoal = customGoal,
                                lang = lang,
                                onTogglePreset = { preset ->
                                    draftGoals = toggleOnboardingGoal(draftGoals, preset, lang)
                                },
                                onCustomGoalChange = { customGoal = truncateCodePoints(it, MAX_USER_GOAL_CHARS) },
                                onAddCustomGoal = {
                                    val next = addCustomOnboardingGoal(draftGoals, customGoal)
                                    if (next.size != draftGoals.size || next != draftGoals) {
                                        draftGoals = next
                                        customGoal = ""
                                    }
                                },
                                onRemoveGoal = { target ->
                                    draftGoals = draftGoals.filterNot { it == target }
                                },
                            )
                            1 -> OnboardingLookAndFeelStep(
                                appPrefs = appPrefs,
                                onOpenThemePicker = { slot -> themePickerSlot = slot },
                            )
                            else -> OnboardingReadyStep(
                                selectedKeys = selectedKeys,
                                savedSnippetNames = snippetStore.snippets.map { it.name }.toSet(),
                                copiedId = copiedId,
                                savedNoticeSlug = savedNoticeSlug,
                                onCopyPrompt = { card, body ->
                                    val clip = context.getSystemService(ClipboardManager::class.java)
                                    clip?.setPrimaryClip(ClipData.newPlainText(card.slug, body))
                                    copiedId = card.id
                                },
                                onSaveSnippet = { card, title, body ->
                                    snippetStore.upsert(card.slug, title, body)
                                    savedNoticeSlug = card.slug
                                },
                            )
                        }
                    }
                }
            }

            // Bottom navigation chrome
            val footerBg = modexGlassSurfaceColor(palette.mantle, palette, strong = true)
            Surface(color = footerBg, contentColor = palette.text, tonalElevation = 0.dp) {
                Column(
                    Modifier
                        .fillMaxWidth()
                        .modexGlassSheen(RoundedCornerShape(0.dp), palette, strong = false)
                        .navigationBarsPadding()
                        .imePadding()
                        .modexSymmetricCutoutHorizontalPadding(),
                ) {
                    if (glassy && enhanced) {
                        val edgeAlpha = if (palette.isDark) 0.10f else 0.45f
                        val centerAlpha = if (palette.isDark) 0.24f else 0.88f
                        Box(
                            Modifier
                                .fillMaxWidth()
                                .height(0.75.dp)
                                .background(
                                    Brush.horizontalGradient(
                                        0f to Color.White.copy(alpha = edgeAlpha),
                                        0.5f to Color.White.copy(alpha = centerAlpha),
                                        1f to Color.White.copy(alpha = edgeAlpha),
                                    ),
                                ),
                        )
                    } else {
                        HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                    }
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 16.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        if (step > 0) {
                            OutlinedButton(
                                onClick = { step = stepOnboarding(step, -1) },
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text(tr("Back", "Quay lại"), maxLines = 1, softWrap = false)
                            }
                        } else {
                            Spacer(Modifier.width(4.dp))
                        }

                        Row(
                            Modifier.weight(1f),
                            horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            repeat(ONBOARDING_TOTAL_STEPS) { idx ->
                                val active = idx == step
                                Box(
                                    Modifier
                                        .width(if (active) 20.dp else 8.dp)
                                        .height(8.dp)
                                        .clip(CircleShape)
                                        .background(if (active) palette.accent else palette.overlay),
                                )
                            }
                        }

                        if (step < ONBOARDING_TOTAL_STEPS - 1) {
                            Button(
                                onClick = { step = stepOnboarding(step, 1) },
                                modifier = Modifier.heightIn(min = 48.dp),
                                contentPadding = PaddingValues(horizontal = 20.dp),
                            ) {
                                Text(tr("Next", "Tiếp tục"), maxLines = 1, softWrap = false)
                            }
                        } else {
                            Button(
                                onClick = { onComplete(sanitizeUserGoals(draftGoals)) },
                                modifier = Modifier.heightIn(min = 48.dp),
                                contentPadding = PaddingValues(horizontal = 20.dp),
                            ) {
                                Text(tr("Get started", "Bắt đầu ngay"), maxLines = 1, softWrap = false)
                            }
                        }
                    }
                }
            }
        }
    }

    themePickerSlot?.let { slot ->
        ThemePickerSheet(
            themeMode = appPrefs.themeMode,
            darkThemeId = appPrefs.darkThemeId,
            lightThemeId = appPrefs.lightThemeId,
            selectedAccentId = appPrefs.accentId,
            initialSlot = slot,
            onSelectMode = appPrefs::updateThemeMode,
            onSelectDarkTheme = appPrefs::updateDarkThemeId,
            onSelectLightTheme = appPrefs::updateLightThemeId,
            onSelectAccent = appPrefs::updateAccentId,
            onDismiss = { themePickerSlot = null },
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun OnboardingGoalsStep(
    draftGoals: List<String>,
    customGoal: String,
    lang: ResolvedLanguage,
    onTogglePreset: (OnboardingGoalPreset) -> Unit,
    onCustomGoalChange: (String) -> Unit,
    onAddCustomGoal: () -> Unit,
    onRemoveGoal: (String) -> Unit,
) {
    val palette = LocalModexPalette.current
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val chipBase = if (glassy) (if (palette.isDark) palette.surface else palette.mantle) else palette.mantle
    val customGoals = remember(draftGoals) {
        draftGoals.filter { goal -> ONBOARDING_GOAL_PRESETS.none { it.matches(goal) } }
    }
    val trimmedCustom = sanitizeUserGoals(listOf(customGoal)).firstOrNull().orEmpty()
    val canAddCustom = trimmedCustom.isNotEmpty() &&
        draftGoals.size < MAX_USER_GOALS &&
        draftGoals.none { it.equals(trimmedCustom, ignoreCase = true) }

    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(
            tr("What brings you to Modex?", "Bạn dùng Modex để làm gì?"),
            style = MaterialTheme.typography.titleMedium,
            fontWeight = FontWeight.SemiBold,
            color = palette.text,
        )
        Text(
            tr(
                "Pick any goals or add your own to tailor setup hints on the last step.",
                "Chọn nhanh mục tiêu hoặc tự thêm — Modex sẽ gợi ý cách bắt đầu ở bước cuối.",
            ),
            style = MaterialTheme.typography.bodySmall,
            color = palette.subtext,
        )
    }

    FlowRow(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        ONBOARDING_GOAL_PRESETS.forEach { preset ->
            val isChosen = draftGoals.any { preset.matches(it) }
            val disabled = !isChosen && draftGoals.size >= MAX_USER_GOALS
            val label = preset.label(lang)
            FilterChip(
                selected = isChosen,
                enabled = !disabled,
                onClick = { onTogglePreset(preset) },
                modifier = Modifier.heightIn(min = 48.dp),
                leadingIcon = {
                    ChatGlyph(
                        if (isChosen) ChatIcon.Check else preset.icon,
                        color = if (isChosen) palette.accent else palette.subtext,
                        glyphSize = 16.dp,
                    )
                },
                label = {
                    Text(
                        label,
                        style = MaterialTheme.typography.labelLarge,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                },
                colors = FilterChipDefaults.filterChipColors(
                    containerColor = if (glassy) modexGlassSurfaceColor(chipBase, palette, strong = false) else palette.mantle,
                    labelColor = palette.text,
                    selectedContainerColor = palette.accent.copy(alpha = if (palette.isDark) 0.18f else 0.12f),
                    selectedLabelColor = palette.accent,
                    disabledContainerColor = if (glassy) {
                        modexGlassSurfaceColor(chipBase, palette, strong = false).copy(alpha = 0.50f)
                    } else {
                        palette.mantle.copy(alpha = 0.55f)
                    },
                    disabledLabelColor = palette.subtext.copy(alpha = 0.55f),
                ),
            )
        }
    }

    SheetGroupCard(label = tr("Custom goal", "Mục tiêu riêng")) {
        Column(
            Modifier.fillMaxWidth().padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                ModexTextField(
                    label = tr("Add a custom goal…", "Thêm mục tiêu riêng…"),
                    value = customGoal,
                    onValueChange = onCustomGoalChange,
                    placeholder = tr("Add a custom goal…", "Thêm mục tiêu riêng…"),
                    showLabel = false,
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                    keyboardActions = KeyboardActions(onDone = { if (canAddCustom) onAddCustomGoal() }),
                    modifier = Modifier.weight(1f),
                )
                OutlinedButton(
                    onClick = onAddCustomGoal,
                    enabled = canAddCustom,
                    modifier = Modifier.heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 16.dp),
                ) {
                    Text(tr("Add", "Thêm"), maxLines = 1, softWrap = false)
                }
            }
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text(
                    tr("Up to $MAX_USER_GOALS goals saved on this device.", "Tối đa $MAX_USER_GOALS mục tiêu lưu trên thiết bị này."),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                    modifier = Modifier.weight(1f).padding(end = 8.dp),
                )
                Text(
                    "${draftGoals.size} / $MAX_USER_GOALS",
                    style = MaterialTheme.typography.labelSmall,
                    color = if (draftGoals.size >= MAX_USER_GOALS) palette.warning else palette.subtext,
                    fontWeight = FontWeight.SemiBold,
                )
            }
        }
    }

    if (customGoals.isNotEmpty()) {
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            customGoals.forEach { goal ->
                val removeDesc = tr("Remove goal $goal", "Xóa mục tiêu $goal")
                val customChipBg = if (glassy) {
                    modexGlassSurfaceColor(if (palette.isDark) palette.surface else palette.mantle, palette, strong = false)
                } else {
                    palette.surface
                }
                Surface(
                    color = customChipBg,
                    shape = CircleShape,
                    border = modexGlassBorder(palette),
                ) {
                    Row(
                        Modifier
                            .modexGlassSheen(CircleShape, palette, strong = false)
                            .padding(start = 14.dp, end = 2.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            goal,
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.text,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        IconButton(
                            onClick = { onRemoveGoal(goal) },
                            modifier = Modifier.size(48.dp).semantics { contentDescription = removeDesc },
                        ) {
                            ChatGlyph(ChatIcon.Close, color = palette.subtext, glyphSize = 14.dp)
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun OnboardingLookAndFeelStep(
    appPrefs: AppPreferences,
    onOpenThemePicker: (ThemeEditSlot) -> Unit,
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val uiStyle = LocalModexUiStyle.current
    val glassy = uiStyle == ModexUiStyle.GLASSY
    val cardBase = if (glassy && palette.isDark) palette.surface else palette.mantle
    val enhanced = LocalModexEnhancedEffects.current
    val lang = LocalAppLanguage.current
    val systemDark = isSystemDarkConfiguration(LocalConfiguration.current)
    val darkSpec = darkThemeSpecById(appPrefs.darkThemeId)
    val lightSpec = lightThemeSpecById(appPrefs.lightThemeId)
    val activeSpec = themeSpecById(appPrefs.activeThemeId(systemDark))

    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(
            tr("Make the cockpit yours", "Chọn phong cách hiển thị"),
            style = MaterialTheme.typography.titleMedium,
            fontWeight = FontWeight.SemiBold,
            color = palette.text,
        )
        Text(
            tr(
                "Changes apply live and can be tweaked anytime in Settings → Appearance.",
                "Thay đổi áp dụng ngay và có thể chỉnh lại bất cứ lúc nào ở Cài đặt → Giao diện.",
            ),
            style = MaterialTheme.typography.bodySmall,
            color = palette.subtext,
        )
    }

    // Live Preview Card reacting immediately to UI style, enhanced effects, theme mode, palette & accent
    OnboardingLivePreviewCard(
        themeName = trNow(activeSpec.nameEn, activeSpec.nameVi, lang),
        palette = palette,
        syntax = syntax,
        uiStyle = uiStyle,
        enhancedEffects = enhanced,
    )

    // Style & Effects card
    ModexGlassCard(
        shape = RoundedCornerShape(16.dp),
        baseColor = cardBase,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(
            Modifier.fillMaxWidth().padding(top = 14.dp, bottom = 6.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Column(
                Modifier.fillMaxWidth().padding(horizontal = 14.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Text(
                    tr("UI style", "Phong cách giao diện"),
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                )
                ModexSegmentedControl(
                    options = listOf(
                        UI_STYLE_GLASSY to tr("Glassy", "Kính mờ"),
                        UI_STYLE_BASIC to tr("Basic", "Cơ bản"),
                    ),
                    selected = appPrefs.uiStyle,
                    onSelect = appPrefs::updateUiStyle,
                )
            }
            SheetSwitchRow(
                title = tr("Enhanced effects", "Hiệu ứng nâng cao"),
                subtitle = tr(
                    "Frosted rims and top specular highlights in Glassy mode",
                    "Viền kính mờ và ánh sáng cạnh trên khi bật Kính mờ",
                ),
                checked = appPrefs.enhancedEffects,
                enabled = appPrefs.uiStyle == UI_STYLE_GLASSY,
                onCheckedChange = appPrefs::updateEnhancedEffects,
            )
            HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
            Column(
                Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 4.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    tr("Theme mode", "Chế độ màu"),
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                )
                ModexSegmentedControl(
                    options = listOf(
                        ThemeMode.SYSTEM to tr("System", "Theo máy"),
                        ThemeMode.DARK to tr("Dark", "Tối"),
                        ThemeMode.LIGHT to tr("Light", "Sáng"),
                    ),
                    selected = appPrefs.themeMode,
                    onSelect = appPrefs::updateThemeMode,
                )
                Text(
                    tr("Dark theme", "Nền tối"),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.subtext,
                )
                ModexPickerButton(
                    text = trNow(darkSpec.nameEn, darkSpec.nameVi, lang),
                    leading = { ThemeFourDotSwatch(spec = darkSpec, accentId = appPrefs.accentId) },
                    containerColor = cardControlSurfaceColor(palette),
                    onClick = { onOpenThemePicker(ThemeEditSlot.DARK) },
                )
                Text(
                    tr("Light theme", "Nền sáng"),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.subtext,
                )
                ModexPickerButton(
                    text = trNow(lightSpec.nameEn, lightSpec.nameVi, lang),
                    leading = { ThemeFourDotSwatch(spec = lightSpec, accentId = appPrefs.accentId) },
                    containerColor = cardControlSurfaceColor(palette),
                    onClick = { onOpenThemePicker(ThemeEditSlot.LIGHT) },
                )
                Text(
                    tr("Accent", "Màu nhấn"),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.subtext,
                    modifier = Modifier.padding(top = 4.dp),
                )
                FlowRow(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    val themePreset = ACCENT_PRESETS.first()
                    val themeAccentSelected = appPrefs.accentId == themePreset.id
                    val themeAccentLabel = tr("Theme", "Mặc định")
                    val themeInteraction = remember { MutableInteractionSource() }
                    val themePressed by themeInteraction.collectModexPressedAsState()
                    val themePillBase = when {
                        themeAccentSelected && glassy -> palette.accent.copy(alpha = if (palette.isDark) 0.18f else 0.14f)
                        themeAccentSelected -> if (palette.isDark) palette.surface else MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.55f)
                        glassy -> modexGlassSurfaceColor(cardControlSurfaceColor(palette), palette, strong = false)
                        else -> cardControlSurfaceColor(palette)
                    }
                    val themePillBorder = if (glassy) {
                        modexGlassBorder(palette, accent = if (themeAccentSelected) palette.accent.copy(alpha = 0.65f) else null)
                    } else {
                        BorderStroke(
                            if (themeAccentSelected) 1.dp else 0.5.dp,
                            if (themeAccentSelected) palette.accent else softHairline(palette),
                        )
                    }
                    Surface(
                        onClick = { appPrefs.updateAccentId(themePreset.id) },
                        interactionSource = themeInteraction,
                        color = if (themePressed) pressedContainerColor(themePillBase, palette) else themePillBase,
                        shape = CircleShape,
                        border = themePillBorder,
                        modifier = Modifier
                            .heightIn(min = 48.dp)
                            .semantics {
                                contentDescription = themeAccentLabel
                                selected = themeAccentSelected
                                role = Role.RadioButton
                            },
                    ) {
                        Box(
                            contentAlignment = Alignment.Center,
                            modifier = Modifier
                                .modexGlassSheen(CircleShape, palette, strong = false)
                                .padding(horizontal = 16.dp, vertical = 10.dp),
                        ) {
                            Text(
                                themeAccentLabel,
                                style = MaterialTheme.typography.labelMedium,
                                fontWeight = if (themeAccentSelected) FontWeight.SemiBold else FontWeight.Medium,
                                color = if (themeAccentSelected) palette.text else palette.subtext,
                                maxLines = 1,
                                softWrap = false,
                            )
                        }
                    }

                    for (preset in ACCENT_PRESETS.drop(1)) {
                        val isSelected = appPrefs.accentId == preset.id
                        val presetLabel = trNow(preset.nameEn, preset.nameVi, lang)
                        val dotColor = if (palette.isDark) preset.darkColor else preset.lightColor
                        val dotInteraction = remember(preset.id) { MutableInteractionSource() }
                        Box(
                            contentAlignment = Alignment.Center,
                            modifier = Modifier
                                .size(48.dp)
                                .clip(CircleShape)
                                .clickable(
                                    interactionSource = dotInteraction,
                                    indication = null,
                                    role = Role.RadioButton,
                                    onClick = { appPrefs.updateAccentId(preset.id) },
                                )
                                .semantics {
                                    contentDescription = presetLabel
                                    selected = isSelected
                                },
                        ) {
                            Box(
                                contentAlignment = Alignment.Center,
                                modifier = Modifier
                                    .size(34.dp)
                                    .then(
                                        if (isSelected) Modifier.border(2.dp, palette.text, CircleShape)
                                        else Modifier,
                                    ),
                            ) {
                                Box(
                                    Modifier
                                        .size(26.dp)
                                        .clip(CircleShape)
                                        .background(dotColor),
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun OnboardingLivePreviewCard(
    themeName: String,
    palette: ModexPalette,
    syntax: SyntaxPalette,
    uiStyle: ModexUiStyle,
    enhancedEffects: Boolean,
) {
    val glassy = uiStyle == ModexUiStyle.GLASSY
    val outerShape = RoundedCornerShape(16.dp)
    val outerBg = if (glassy && enhancedEffects) {
        Brush.linearGradient(
            listOf(
                palette.accent.copy(alpha = if (palette.isDark) 0.14f else 0.10f),
                palette.base,
                palette.planAccent.copy(alpha = if (palette.isDark) 0.08f else 0.06f),
            ),
        )
    } else {
        Brush.linearGradient(listOf(palette.base, palette.base))
    }
    val chromeBg = modexGlassSurfaceColor(palette.mantle, palette, uiStyle, strong = false, enhancedEffects = enhancedEffects)
    val borderStroke = modexGlassBorder(palette, uiStyle, enhancedEffects = enhancedEffects)
    val codeLine = remember(palette, syntax) {
        buildAnnotatedString {
            withStyle(SpanStyle(color = syntax.keyword, fontWeight = FontWeight.Medium)) { append("const ") }
            withStyle(SpanStyle(color = palette.text)) { append("status ") }
            withStyle(SpanStyle(color = syntax.operator)) { append("= ") }
            withStyle(SpanStyle(color = syntax.string)) { append("\"verified\"") }
            withStyle(SpanStyle(color = palette.subtext)) { append(";") }
        }
    }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(
            tr("Live preview", "Xem trước trực tiếp"),
            style = MaterialTheme.typography.labelMedium,
            color = palette.subtext,
            modifier = Modifier.padding(horizontal = 2.dp),
        )
        Column(
            Modifier
                .fillMaxWidth()
                .clip(outerShape)
                .background(outerBg)
                .border(borderStroke, outerShape),
        ) {
            // Mini header bar
            Row(
                Modifier
                    .fillMaxWidth()
                    .background(chromeBg)
                    .padding(horizontal = 12.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    themeName,
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                Surface(
                    shape = CircleShape,
                    color = if (glassy) palette.accent.copy(alpha = if (palette.isDark) 0.16f else 0.12f) else palette.surface,
                    border = if (glassy) {
                        modexGlassBorder(palette, uiStyle, accent = palette.accent.copy(alpha = 0.55f), enhancedEffects = enhancedEffects)
                    } else {
                        BorderStroke(0.5.dp, softHairline(palette))
                    },
                ) {
                    Box(
                        Modifier.modexGlassSheen(CircleShape, palette, uiStyle, enhancedEffects = enhancedEffects, strong = false),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            if (glassy) tr("Glassy", "Kính mờ") else tr("Basic", "Phẳng"),
                            style = MaterialTheme.typography.labelSmall,
                            color = if (glassy) palette.accent else palette.subtext,
                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp),
                        )
                    }
                }
            }
            HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))

            // Mini transcript
            Column(
                Modifier.fillMaxWidth().padding(12.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Surface(
                    color = modexGlassSurfaceColor(palette.surface, palette, uiStyle, strong = false, enhancedEffects = enhancedEffects),
                    shape = RoundedCornerShape(14.dp),
                    border = modexGlassBorder(palette, uiStyle, enhancedEffects = enhancedEffects),
                    modifier = Modifier.align(Alignment.End),
                ) {
                    Box(
                        Modifier.modexGlassSheen(RoundedCornerShape(14.dp), palette, uiStyle, enhancedEffects = enhancedEffects, strong = false),
                    ) {
                        Text(
                            tr("Check why the build test failed on CI", "Kiểm tra vì sao test build lỗi trên CI"),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.text,
                            modifier = Modifier.padding(horizontal = 10.dp, vertical = 7.dp),
                        )
                    }
                }
                Text(
                    tr("Found a stale lock in the worker pool. Ready to patch and verify.", "Đã thấy khóa cũ bị kẹt trong worker pool. Sẵn sàng vá và kiểm thử."),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.text,
                )
                Surface(
                    color = if (glassy) {
                        modexGlassSurfaceColor(palette.crust, palette, uiStyle, strong = true, enhancedEffects = enhancedEffects)
                    } else {
                        palette.crust
                    },
                    shape = RoundedCornerShape(10.dp),
                    border = modexGlassBorder(palette, uiStyle, enhancedEffects = enhancedEffects),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Box(
                        Modifier
                            .fillMaxWidth()
                            .modexGlassSheen(RoundedCornerShape(10.dp), palette, uiStyle, enhancedEffects = enhancedEffects, strong = false),
                    ) {
                        Text(
                            codeLine,
                            style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                        )
                    }
                }
            }

            // Mini composer pill
            Box(Modifier.fillMaxWidth().padding(start = 10.dp, end = 10.dp, bottom = 10.dp)) {
                Surface(
                    color = modexGlassSurfaceColor(palette.mantle, palette, uiStyle, strong = true, enhancedEffects = enhancedEffects),
                    shape = CircleShape,
                    border = borderStroke,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .modexGlassSheen(CircleShape, palette, uiStyle, enhancedEffects = enhancedEffects, strong = true)
                            .padding(start = 12.dp, end = 6.dp, top = 5.dp, bottom = 5.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            tr("Ask anything…", "Hỏi hoặc giao việc…"),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                            modifier = Modifier.weight(1f),
                        )
                        Box(
                            Modifier.size(24.dp).clip(CircleShape).background(palette.accent),
                            contentAlignment = Alignment.Center,
                        ) {
                            ChatGlyph(ChatIcon.Send, color = palette.onAccent, glyphSize = 13.dp)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun OnboardingReadyStep(
    selectedKeys: Set<OnboardingGoalKey>,
    savedSnippetNames: Set<String>,
    copiedId: String?,
    savedNoticeSlug: String?,
    onCopyPrompt: (OnboardingStarterCard, String) -> Unit,
    onSaveSnippet: (OnboardingStarterCard, String, String) -> Unit,
) {
    val palette = LocalModexPalette.current
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val cardBase = if (glassy && palette.isDark) palette.surface else palette.mantle
    val lang = LocalAppLanguage.current
    val agentHints = remember(selectedKeys) { orderedOnboardingAgentHints(selectedKeys) }
    val starterCards = remember(selectedKeys) { orderedOnboardingStarters(selectedKeys) }

    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(
            tr("Ready to connect your host", "Sẵn sàng kết nối máy của bạn"),
            style = MaterialTheme.typography.titleMedium,
            fontWeight = FontWeight.SemiBold,
            color = palette.text,
        )
        Text(
            tr(
                "Recommended agent setup for your goals and quick starter prompts.",
                "Gợi ý runtime phù hợp với mục tiêu và vài prompt mẫu dùng ngay.",
            ),
            style = MaterialTheme.typography.bodySmall,
            color = palette.subtext,
        )
    }

    // Zero-Trust BYO Host notice
    ModexGlassCard(
        shape = RoundedCornerShape(14.dp),
        baseColor = if (glassy) cardBase else palette.surface,
        accent = if (glassy) palette.accent.copy(alpha = 0.35f) else null,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Row(
            Modifier.fillMaxWidth().padding(14.dp),
            verticalAlignment = Alignment.Top,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            ChatGlyph(ChatIcon.ModeShield, color = palette.accent, glyphSize = 20.dp)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(
                    tr("Zero-Trust · Bring Your Own Host", "Zero-Trust · Máy chủ của riêng bạn"),
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                )
                Text(
                    tr(
                        "100% free and open-source (AGPLv3). Modex connects strictly to your own computer or self-managed VPS — no Modex-managed cloud execution and no provider credentials stored by Modex.",
                        "100% miễn phí và mã nguồn mở (AGPLv3). Modex chỉ kết nối trực tiếp tới máy tính hoặc VPS của bạn — không chạy host do Modex quản lý và không lưu thông tin đăng nhập nhà cung cấp.",
                    ),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }
        }
    }

    // Goal-tailored agent setup hints
    SheetGroupCard(label = tr("Suggested agents", "Agent gợi ý")) {
        agentHints.forEachIndexed { idx, item ->
            if (idx > 0) HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
            val recommended = selectedKeys.isNotEmpty() && item.goals.any { it in selectedKeys }
            Row(
                Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 14.dp, vertical = 12.dp),
                verticalAlignment = Alignment.Top,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                AgentLogo(item.id, size = 20.dp)
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            item.name,
                            style = MaterialTheme.typography.bodyMedium,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                            modifier = Modifier.weight(1f),
                        )
                        if (recommended) {
                            Surface(
                                shape = CircleShape,
                                color = palette.accent.copy(alpha = if (palette.isDark) 0.16f else 0.12f),
                                border = if (glassy) {
                                    modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.50f))
                                } else {
                                    BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.45f))
                                },
                            ) {
                                Box(
                                    Modifier.modexGlassSheen(CircleShape, palette, strong = false),
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Text(
                                        tr("Recommended", "Gợi ý"),
                                        style = MaterialTheme.typography.labelSmall,
                                        color = palette.accent,
                                        modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp),
                                    )
                                }
                            }
                        }
                    }
                    Text(
                        trNow(item.hintEn, item.hintVi, lang),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
            }
        }
    }

    // 1-tap Starter Snippet save/copy cards
    Text(
        tr("Starter snippets", "Mẫu prompt khởi đầu"),
        style = MaterialTheme.typography.labelMedium,
        color = palette.subtext,
        modifier = Modifier.padding(horizontal = 4.dp),
    )
    starterCards.forEach { card ->
        val title = trNow(card.titleEn, card.titleVi, lang)
        val body = trNow(card.bodyEn, card.bodyVi, lang)
        val isCopied = copiedId == card.id
        val isSaved = card.slug in savedSnippetNames || savedNoticeSlug == card.slug
        ModexGlassCard(
            shape = RoundedCornerShape(16.dp),
            baseColor = cardBase,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(
                Modifier.fillMaxWidth().padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        title,
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                        modifier = Modifier.weight(1f),
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        "/${card.slug}",
                        style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                        color = palette.accent,
                        maxLines = 1,
                    )
                }
                Text(
                    body,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                    maxLines = 3,
                    overflow = TextOverflow.Ellipsis,
                )
                Row(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    OutlinedButton(
                        onClick = { onCopyPrompt(card, body) },
                        modifier = Modifier.heightIn(min = 48.dp),
                        contentPadding = PaddingValues(horizontal = 16.dp),
                    ) {
                        ChatGlyph(if (isCopied) ChatIcon.Check else ChatIcon.Copy, color = palette.accent, glyphSize = 15.dp)
                        Spacer(Modifier.width(6.dp))
                        Text(
                            if (isCopied) tr("Copied", "Đã chép") else tr("Copy", "Chép"),
                            maxLines = 1,
                            softWrap = false,
                        )
                    }
                    OutlinedButton(
                        onClick = { onSaveSnippet(card, title, body) },
                        enabled = !isSaved,
                        modifier = Modifier.heightIn(min = 48.dp),
                        contentPadding = PaddingValues(horizontal = 16.dp),
                    ) {
                        ChatGlyph(
                            if (isSaved) ChatIcon.Check else ChatIcon.Attach,
                            color = if (isSaved) palette.success else palette.accent,
                            glyphSize = 15.dp,
                        )
                        Spacer(Modifier.width(6.dp))
                        Text(
                            if (isSaved) tr("Saved", "Đã lưu") else tr("Save snippet", "Lưu mẫu"),
                            color = if (isSaved) palette.success else palette.accent,
                            maxLines = 1,
                            softWrap = false,
                        )
                    }
                }
            }
        }
    }
}
