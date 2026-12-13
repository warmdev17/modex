package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

internal fun shouldShowWelcomeSetup(
    onboardingCompleted: Boolean,
    hostCount: Int,
    hasCloudSession: Boolean,
): Boolean = !onboardingCompleted && hostCount == 0 && !hasCloudSession

@Composable
internal fun WelcomeSetupScreen(
    initialProfile: ExperienceProfile = ExperienceProfile.VIBE_CODE,
    onComplete: (ExperienceProfile) -> Unit,
) {
    val palette = LocalModexPalette.current
    val initial = if (initialProfile == ExperienceProfile.CUSTOM) ExperienceProfile.VIBE_CODE else initialProfile
    var selected by rememberSaveable { mutableStateOf(initial) }

    Surface(color = palette.base, modifier = Modifier.fillMaxSize()) {
        Column(Modifier.fillMaxSize().safeDrawingPadding()) {
            Column(
                Modifier
                    .weight(1f)
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = 20.dp, vertical = 20.dp),
                verticalArrangement = Arrangement.spacedBy(14.dp),
            ) {
                Text(
                    tr("Choose your chat style", "Chọn phong cách trò chuyện"),
                    style = MaterialTheme.typography.titleMedium,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                )
                Text(
                    tr(
                        "You can change chat logs, diffs, and themes anytime in Settings.",
                        "Bạn có thể đổi log, diff và giao diện bất cứ lúc nào trong Cài đặt.",
                    ),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )

                WelcomeStyleCard(
                    title = "Vibe Code",
                    badge = tr("Recommended", "Khuyên dùng"),
                    description = tr(
                        "Clean chat with collapsed tool logs and compact diffs.",
                        "Chat gọn gàng, gom bước chạy và thu gọn diff.",
                    ),
                    isSelected = selected == ExperienceProfile.VIBE_CODE,
                    onSelect = { selected = ExperienceProfile.VIBE_CODE },
                    preview = { VibeCodeMiniPreview() },
                )

                WelcomeStyleCard(
                    title = tr("Developer", "Kỹ thuật"),
                    badge = null,
                    description = tr(
                        "Show every command, search step, and compact diff inline.",
                        "Hiện chi tiết từng lệnh chạy, đọc tệp và diff ngay trong chat.",
                    ),
                    isSelected = selected == ExperienceProfile.DEVELOPER,
                    onSelect = { selected = ExperienceProfile.DEVELOPER },
                    preview = { DeveloperMiniPreview() },
                )
            }

            HorizontalDivider(thickness = 0.5.dp, color = palette.hairline)
            Box(
                Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 20.dp, vertical = 12.dp),
            ) {
                Button(
                    onClick = { onComplete(selected) },
                    shape = RoundedCornerShape(10.dp),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = palette.accent,
                        contentColor = palette.onAccent,
                    ),
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                ) {
                    Text(
                        tr("Continue", "Tiếp tục"),
                        style = MaterialTheme.typography.labelLarge,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
        }
    }
}

@Composable
private fun WelcomeStyleCard(
    title: String,
    badge: String?,
    description: String,
    isSelected: Boolean,
    onSelect: () -> Unit,
    preview: @Composable () -> Unit,
) {
    val palette = LocalModexPalette.current
    val containerColor = if (isSelected) {
        lerp(palette.mantle, palette.accent, if (palette.isDark) 0.12f else 0.08f)
    } else {
        palette.mantle
    }
    Surface(
        onClick = onSelect,
        color = containerColor,
        shape = RoundedCornerShape(12.dp),
        border = BorderStroke(
            if (isSelected) 1.5.dp else 0.5.dp,
            if (isSelected) palette.accent else palette.hairline,
        ),
        modifier = Modifier
            .fillMaxWidth()
            .heightIn(min = 48.dp)
            .semantics {
                this.selected = isSelected
                this.role = Role.RadioButton
            },
    ) {
        Column(
            Modifier.fillMaxWidth().padding(14.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Row(
                    Modifier.weight(1f),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        title,
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                    if (badge != null) {
                        Surface(
                            color = MaterialTheme.colorScheme.primaryContainer,
                            shape = RoundedCornerShape(8.dp),
                            border = BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.45f)),
                        ) {
                            Text(
                                badge,
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onPrimaryContainer,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                softWrap = false,
                                modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp),
                            )
                        }
                    }
                }
                if (isSelected) {
                    ChatGlyph(ChatIcon.Check, color = palette.accent, glyphSize = 18.dp)
                }
            }
            Text(
                description,
                style = MaterialTheme.typography.bodySmall,
                color = palette.subtext,
            )
            Surface(
                color = palette.base,
                shape = RoundedCornerShape(10.dp),
                border = BorderStroke(0.5.dp, palette.hairline),
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(
                    Modifier.fillMaxWidth().padding(10.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    preview()
                }
            }
        }
    }
}

@Composable
private fun VibeCodeMiniPreview() {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    Surface(
        color = palette.mantle,
        shape = RoundedCornerShape(8.dp),
        border = BorderStroke(0.5.dp, palette.hairline),
    ) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            ChatGlyph(ChatIcon.Terminal, color = palette.subtext, glyphSize = 13.dp)
            Text(
                tr("Worked · 4 steps", "Đã xử lý · 4 bước"),
                style = MaterialTheme.typography.labelSmall,
                color = palette.text,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext, glyphSize = 13.dp)
        }
    }
    Row(
        Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Text(
            tr("Changed 2 files", "Đã thay đổi 2 tệp"),
            style = MaterialTheme.typography.labelSmall,
            color = palette.subtext,
            modifier = Modifier.weight(1f),
        )
        Text("+18", style = MaterialTheme.typography.labelSmall, color = syntax.diffAdd, fontFamily = FontFamily.Monospace)
        Text("-4", style = MaterialTheme.typography.labelSmall, color = syntax.diffDel, fontFamily = FontFamily.Monospace)
    }
}

@Composable
private fun DeveloperMiniPreview() {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    Row(
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        ChatGlyph(ChatIcon.Terminal, color = palette.subtext, glyphSize = 13.dp)
        Text(
            "gradle test",
            style = MaterialTheme.typography.labelSmall,
            color = palette.text,
            fontFamily = FontFamily.Monospace,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
    Row(
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        ChatGlyph(ChatIcon.Folder, color = palette.subtext, glyphSize = 13.dp)
        Text(
            tr("Explored · Read 3 files", "Đã khám phá · Đọc 3 tệp"),
            style = MaterialTheme.typography.labelSmall,
            color = palette.subtext,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
    Row(
        Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Text(
            tr("Changed 2 files", "Đã thay đổi 2 tệp"),
            style = MaterialTheme.typography.labelSmall,
            color = palette.subtext,
            modifier = Modifier.weight(1f),
        )
        Text("+18", style = MaterialTheme.typography.labelSmall, color = syntax.diffAdd, fontFamily = FontFamily.Monospace)
        Text("-4", style = MaterialTheme.typography.labelSmall, color = syntax.diffDel, fontFamily = FontFamily.Monospace)
    }
}
