package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp

@Composable
internal fun ThemeFourDotSwatch(
    spec: ModexThemeSpec,
    accentId: String = "theme",
    modifier: Modifier = Modifier,
) {
    val activePalette = LocalModexPalette.current
    val (resolvedPalette, _) = resolveThemeAndSyntax(spec.id, accentId)
    Row(
        modifier = modifier,
        horizontalArrangement = Arrangement.spacedBy(3.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        for (dot in listOf(resolvedPalette.base, resolvedPalette.surface, resolvedPalette.accent, spec.syntax.keyword)) {
            Box(
                Modifier
                    .size(10.dp)
                    .clip(CircleShape)
                    .background(dot)
                    .border(0.5.dp, activePalette.hairline, CircleShape),
            )
        }
    }
}

@Composable
private fun ThemeLiveMiniPreview(
    previewPalette: ModexPalette,
    previewSyntax: SyntaxPalette,
) {
    ModexTheme(palette = previewPalette, syntax = previewSyntax) {
        val codeLine = remember(previewPalette, previewSyntax) {
            buildAnnotatedString {
                withStyle(SpanStyle(color = previewSyntax.keyword, fontWeight = FontWeight.Medium)) { append("val ") }
                withStyle(SpanStyle(color = previewPalette.text)) { append("mode") }
                withStyle(SpanStyle(color = previewSyntax.operator)) { append(" = ") }
                withStyle(SpanStyle(color = previewSyntax.function)) { append("modex") }
                withStyle(SpanStyle(color = previewPalette.text)) { append("(") }
                withStyle(SpanStyle(color = previewSyntax.string)) { append("\"ready\"") }
                withStyle(SpanStyle(color = previewPalette.text)) { append(")") }
                withStyle(SpanStyle(color = previewSyntax.comment)) { append(" // ui") }
            }
        }
        Surface(
            color = previewPalette.base,
            shape = RoundedCornerShape(12.dp),
            border = BorderStroke(0.5.dp, previewPalette.hairline),
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(
                Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 10.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    codeLine,
                    fontFamily = FontFamily.Monospace,
                    style = MaterialTheme.typography.bodySmall,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Surface(
                        color = previewPalette.diffAddBg,
                        shape = RoundedCornerShape(6.dp),
                    ) {
                        Text(
                            "+1",
                            color = previewSyntax.diffAdd,
                            fontFamily = FontFamily.Monospace,
                            style = MaterialTheme.typography.labelSmall,
                            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
                        )
                    }
                    Surface(
                        color = previewPalette.diffDelBg,
                        shape = RoundedCornerShape(6.dp),
                    ) {
                        Text(
                            "-1",
                            color = previewSyntax.diffDel,
                            fontFamily = FontFamily.Monospace,
                            style = MaterialTheme.typography.labelSmall,
                            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
                        )
                    }
                    Spacer(Modifier.weight(1f))
                    Surface(
                        color = previewPalette.planAccent.copy(alpha = 0.16f),
                        shape = RoundedCornerShape(8.dp),
                        border = BorderStroke(0.5.dp, previewPalette.planAccent),
                    ) {
                        Text(
                            tr("Plan", "Plan"),
                            color = previewPalette.planAccent,
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            softWrap = false,
                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 4.dp),
                        )
                    }
                    Surface(
                        color = previewPalette.accent,
                        shape = RoundedCornerShape(8.dp),
                    ) {
                        Text(
                            tr("Primary", "Chính"),
                            color = previewPalette.onAccent,
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            softWrap = false,
                            modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
                        )
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ThemePickerSheet(
    selectedThemeId: String,
    selectedAccentId: String,
    onSelectTheme: (String) -> Unit,
    onSelectAccent: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    val activePalette = LocalModexPalette.current
    val lang = LocalAppLanguage.current
    val (previewPalette, previewSyntax) = remember(selectedThemeId, selectedAccentId) {
        resolveThemeAndSyntax(selectedThemeId, selectedAccentId)
    }
    var filter by rememberSaveable { mutableStateOf(ThemePickerFilter.ALL) }
    val filteredThemes = remember(filter) { filterThemes(filter) }

    ModexBottomSheet(
        title = tr("Appearance & Code", "Giao diện & Mã nguồn"),
        onDismiss = onDismiss,
    ) {
        ThemeLiveMiniPreview(previewPalette = previewPalette, previewSyntax = previewSyntax)

        Text(
            tr("Accent", "Màu nhấn"),
            style = MaterialTheme.typography.labelMedium,
            color = activePalette.subtext,
        )
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(4.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            val themePreset = ACCENT_PRESETS.first()
            val themeAccentSelected = selectedAccentId == themePreset.id
            val themeAccentLabel = tr("Theme", "Mặc định")
            val themeAccentInteraction = remember { MutableInteractionSource() }
            val themeAccentPressed by themeAccentInteraction.collectIsPressedAsState()
            Surface(
                onClick = { onSelectAccent(themePreset.id) },
                interactionSource = themeAccentInteraction,
                color = when {
                    themeAccentPressed -> pressedContainerColor(activePalette.surface, activePalette)
                    themeAccentSelected -> activePalette.surface
                    else -> activePalette.mantle
                },
                shape = RoundedCornerShape(10.dp),
                border = BorderStroke(
                    if (themeAccentSelected) 1.5.dp else 0.5.dp,
                    if (themeAccentSelected) activePalette.accent else activePalette.hairline,
                ),
                modifier = Modifier
                    .heightIn(min = 48.dp)
                    .semantics {
                        contentDescription = themeAccentLabel
                        selected = themeAccentSelected
                        this.role = Role.RadioButton
                    },
            ) {
                Box(
                    contentAlignment = Alignment.Center,
                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                ) {
                    Text(
                        themeAccentLabel,
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = if (themeAccentSelected) FontWeight.SemiBold else FontWeight.Medium,
                        color = if (themeAccentSelected) activePalette.text else activePalette.subtext,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }

            for (preset in ACCENT_PRESETS.drop(1)) {
                val isSelected = selectedAccentId == preset.id
                val presetLabel = trNow(preset.nameEn, preset.nameVi, lang)
                val dotColor = if (previewPalette.isDark) preset.darkColor else preset.lightColor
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
                            onClick = { onSelectAccent(preset.id) },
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
                                if (isSelected) Modifier.border(2.dp, activePalette.text, CircleShape)
                                else Modifier
                            ),
                    ) {
                        Box(
                            contentAlignment = Alignment.Center,
                            modifier = Modifier
                                .size(26.dp)
                                .clip(CircleShape)
                                .background(dotColor)
                                .border(0.5.dp, activePalette.hairline, CircleShape),
                        ) {
                            if (isSelected) {
                                ChatGlyph(
                                    ChatIcon.Check,
                                    color = contrastInkFor(dotColor),
                                    glyphSize = 14.dp,
                                )
                            }
                        }
                    }
                }
            }
        }

        ModexSegmentedControl(
            options = listOf(
                ThemePickerFilter.ALL to tr("All", "Tất cả"),
                ThemePickerFilter.DARK to tr("Dark", "Tối"),
                ThemePickerFilter.LIGHT to tr("Light", "Sáng"),
            ),
            selected = filter,
            onSelect = { filter = it },
            compact = true,
        )

        HorizontalDivider(color = activePalette.hairline)

        LazyColumn(
            modifier = Modifier
                .fillMaxWidth()
                .weight(1f, fill = false)
                .heightIn(min = 120.dp, max = 300.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            items(filteredThemes, key = { it.id }) { spec ->
                val isSelected = spec.id == selectedThemeId
                val themeName = trNow(spec.nameEn, spec.nameVi, lang)
                val polarityTag = if (spec.palette.isDark) tr("Dark", "Tối") else tr("Light", "Sáng")
                Surface(
                    onClick = { onSelectTheme(spec.id) },
                    color = if (isSelected) activePalette.surface else activePalette.mantle,
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(
                        if (isSelected) 1.5.dp else 0.5.dp,
                        if (isSelected) activePalette.accent else activePalette.hairline,
                    ),
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 52.dp)
                        .semantics {
                            selected = isSelected
                            this.role = Role.RadioButton
                        },
                ) {
                    Row(
                        Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        ThemeFourDotSwatch(spec = spec, accentId = selectedAccentId)
                        Text(
                            themeName,
                            style = MaterialTheme.typography.bodyMedium,
                            fontWeight = if (isSelected) FontWeight.SemiBold else FontWeight.Normal,
                            color = activePalette.text,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        Surface(
                            color = if (isSelected) activePalette.base else activePalette.surface,
                            shape = RoundedCornerShape(8.dp),
                        ) {
                            Text(
                                polarityTag,
                                style = MaterialTheme.typography.labelSmall,
                                color = activePalette.subtext,
                                maxLines = 1,
                                softWrap = false,
                                modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                            )
                        }
                        if (isSelected) {
                            ChatGlyph(ChatIcon.Check, color = activePalette.accent, glyphSize = 18.dp)
                        } else {
                            Spacer(Modifier.width(18.dp))
                        }
                    }
                }
            }
        }
    }
}
