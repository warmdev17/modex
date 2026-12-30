package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.ScrollState
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.sizeIn
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.InputChipDefaults
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import java.io.File

@Composable
internal fun ComposerReferenceChipsStrip(
    chosenReferences: List<PromptReference>,
    scrollState: ScrollState,
    onRemoveReference: (PromptReference) -> Unit,
) {
    val palette = LocalModexPalette.current
    Row(
        Modifier
            .fillMaxWidth()
            .padding(horizontal = 6.dp)
            .yieldSidebarSwipe(scrollState)
            .horizontalScroll(scrollState),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        chosenReferences.forEach { reference ->
            val isBrowserTab = reference.kind == "browser_tab"
            val chipLabel = if (isBrowserTab) {
                browserTabDisplayName(reference.title, reference.description, reference.name)
            } else {
                reference.marker
            }
            val removeRefDesc = if (isBrowserTab) {
                tr("Remove tab $chipLabel", "Gỡ tab $chipLabel")
            } else {
                tr("Remove ${reference.kind} ${reference.name}", "Gỡ ${reference.kind} ${reference.name}")
            }
            InputChip(
                selected = true,
                colors = InputChipDefaults.inputChipColors(
                    selectedContainerColor = if (isBrowserTab) modexGlassInnerControlColor(palette.surface, palette) else palette.surface,
                    selectedLabelColor = if (isBrowserTab) palette.text else palette.accent,
                    selectedLeadingIconColor = if (isBrowserTab) palette.text else palette.accent,
                    selectedTrailingIconColor = palette.subtext,
                ),
                onClick = { onRemoveReference(reference) },
                label = { Text(chipLabel, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                leadingIcon = {
                    if (isBrowserTab) {
                        BrowserBrandLogo(reference.pluginId.ifBlank { "internal" }, size = 16.dp)
                    } else {
                        ChatGlyph(if (reference.kind == "plugin") ChatIcon.Plugin else ChatIcon.Skill)
                    }
                },
                trailingIcon = { ChatGlyph(ChatIcon.Close) },
                modifier = Modifier.heightIn(min = 40.dp).widthIn(max = 260.dp).semantics { contentDescription = removeRefDesc },
            )
        }
    }
}

@Composable
internal fun ComposerPickedElementsStrip(
    pickedElements: List<PickedBrowserElement>,
    scrollState: ScrollState,
    onRemove: (String) -> Unit,
) {
    val palette = LocalModexPalette.current
    Row(
        Modifier
            .fillMaxWidth()
            .padding(horizontal = 6.dp)
            .yieldSidebarSwipe(scrollState)
            .horizontalScroll(scrollState),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        pickedElements.forEach { el ->
            val thumb = rememberDecodedBase64Bitmap(el.id, el.thumbnailBase64)
            val removeDesc = tr("Remove element ${el.displayLabel}", "Gỡ phần tử ${el.displayLabel}")
            val interaction = remember { MutableInteractionSource() }
            val pressed by interaction.collectModexPressedAsState()
            val baseBg = modexGlassInnerControlColor(palette.surface, palette)
            val bg = if (pressed) pressedContainerColor(baseBg, palette) else baseBg
            Row(
                modifier = Modifier
                    .heightIn(min = 44.dp)
                    .widthIn(max = 260.dp)
                    .clip(CircleShape)
                    .background(bg, CircleShape)
                    .clickable(
                        interactionSource = interaction,
                        indication = null,
                        role = Role.Button,
                        onClick = { onRemove(el.id) },
                    )
                    .padding(start = 6.dp, end = 10.dp, top = 6.dp, bottom = 6.dp)
                    .semantics { contentDescription = removeDesc },
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Box(
                    modifier = Modifier
                        .size(width = 36.dp, height = 24.dp)
                        .clip(RoundedCornerShape(6.dp))
                        .background(palette.base.copy(alpha = 0.72f)),
                    contentAlignment = Alignment.Center,
                ) {
                    if (thumb != null) {
                        Image(
                            bitmap = thumb,
                            contentDescription = null,
                            contentScale = ContentScale.Crop,
                            modifier = Modifier.size(width = 36.dp, height = 24.dp),
                        )
                    } else {
                        ChatGlyph(ChatIcon.Inspect, color = palette.accent, glyphSize = 13.dp)
                    }
                }
                Text(
                    el.displayLabel,
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                ChatGlyph(ChatIcon.Close, color = palette.subtext, glyphSize = 14.dp)
            }
        }
    }
}

@Composable
internal fun ComposerAttachmentsStrip(
    attachments: List<Attachment>,
    attachmentWorking: Boolean,
    attachmentProgress: String,
    attachmentProgressFraction: Float?,
    keyboardVisible: Boolean,
    removeEnabled: Boolean,
    scrollState: ScrollState,
    loadAttachment: suspend (Attachment) -> File,
    onPreview: (Attachment) -> Unit,
    onPreviewGallery: ((Attachment, List<Attachment>) -> Unit)?,
    onRemove: (String) -> Unit,
    onCancelUpload: (() -> Unit)?,
) {
    Row(
        Modifier
            .fillMaxWidth()
            .padding(horizontal = 6.dp)
            .yieldSidebarSwipe(scrollState)
            .horizontalScroll(scrollState),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        val imageGallery = remember(attachments) { attachments.filter { it.kind == "image" } }
        attachments.forEach { file ->
            val openAttachment = {
                if (file.kind == "image" && onPreviewGallery != null && imageGallery.size > 1) {
                    onPreviewGallery(file, imageGallery)
                } else {
                    onPreview(file)
                }
            }
            if (keyboardVisible) {
                ComposerAttachmentChip(
                    file = file,
                    onOpen = openAttachment,
                    onRemove = if (removeEnabled) ({ onRemove(file.path) }) else null,
                )
            } else {
                AttachmentTile(file, loadAttachment, openAttachment, if (removeEnabled) ({ onRemove(file.path) }) else null)
            }
        }
        if (attachmentWorking) {
            ComposerUploadingAttachmentChip(
                progress = attachmentProgress,
                progressFraction = attachmentProgressFraction,
                onCancel = onCancelUpload,
            )
        }
    }
}

@Composable
private fun QueuePauseResumeGlyph(paused: Boolean, color: Color) {
    Canvas(Modifier.size(12.dp)) {
        val w = size.width
        val h = size.height
        if (paused) {
            val playPath = Path().apply {
                moveTo(w * 0.24f, h * 0.16f)
                lineTo(w * 0.86f, h * 0.50f)
                lineTo(w * 0.24f, h * 0.84f)
                close()
            }
            drawPath(playPath, color)
        } else {
            val barW = w * 0.24f
            val barH = h * 0.68f
            val top = h * 0.16f
            drawRoundRect(color, Offset(w * 0.18f, top), Size(barW, barH), CornerRadius(1.5f, 1.5f))
            drawRoundRect(color, Offset(w * 0.58f, top), Size(barW, barH), CornerRadius(1.5f, 1.5f))
        }
    }
}

@Composable
internal fun ComposerFollowUpQueueStrip(
    items: List<QueuedFollowUp>,
    paused: Boolean,
    canDispatchNow: Boolean,
    onTogglePause: (() -> Unit)? = null,
    onDispatchNext: () -> Unit,
    onMove: ((String, Int) -> Unit)? = null,
    onEdit: (String) -> Unit,
    onRemove: (String) -> Unit,
    onClear: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val showReorder = items.size > 1 && onMove != null
    val stripShape = RoundedCornerShape(14.dp)
    val rowShape = RoundedCornerShape(10.dp)
    Surface(
        shape = stripShape,
        color = modexFloatingGlassOverlayColor(palette.mantle, palette),
        border = modexGlassBorder(palette),
        modifier = Modifier.fillMaxWidth().blockSidebarSwipe(),
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(stripShape, palette, strong = true)
                .padding(horizontal = 10.dp, vertical = 4.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                ChatGlyph(ChatIcon.Queue, color = palette.accent, glyphSize = 15.dp)
                Text(
                    tr("Queued (${items.size})", "Hàng đợi (${items.size})"),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (onTogglePause != null) {
                    val toggleDesc = if (paused) {
                        tr("Resume follow-up queue", "Tiếp tục hàng đợi")
                    } else {
                        tr("Pause follow-up queue", "Tạm dừng hàng đợi")
                    }
                    val toggleTint = if (paused) palette.warning else palette.subtext
                    val toggleInteraction = remember { MutableInteractionSource() }
                    val togglePressed by toggleInteraction.collectModexPressedAsState()
                    val baseFill = if (paused) {
                        modexGlassInnerControlColor(
                            palette.warning.copy(alpha = if (palette.isDark) 0.18f else 0.14f),
                            palette,
                            accent = palette.warning,
                        )
                    } else {
                        modexGlassInnerControlColor(palette.surface, palette)
                    }
                    val activeFill = if (togglePressed) pressedContainerColor(baseFill, palette) else baseFill
                    val pillBorder = modexGlassBorder(palette, accent = if (paused) palette.warning.copy(alpha = 0.50f) else null)
                    Box(
                        Modifier
                            .heightIn(min = 48.dp)
                            .clickable(
                                interactionSource = toggleInteraction,
                                indication = null,
                                role = Role.Button,
                                onClick = onTogglePause,
                            )
                            .semantics { contentDescription = toggleDesc },
                        contentAlignment = Alignment.Center,
                    ) {
                        Row(
                            Modifier
                                .heightIn(min = 32.dp)
                                .clip(CircleShape)
                                .background(activeFill, CircleShape)
                                .modexGlassSheen(CircleShape, palette, strong = false)
                                .border(pillBorder, CircleShape)
                                .padding(horizontal = 10.dp, vertical = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(5.dp),
                        ) {
                            QueuePauseResumeGlyph(paused = paused, color = toggleTint)
                            Text(
                                if (paused) tr("Resume", "Tiếp tục") else tr("Pause", "Tạm dừng"),
                                style = MaterialTheme.typography.labelSmall,
                                color = if (paused) palette.text else palette.subtext,
                                maxLines = 1,
                                softWrap = false,
                            )
                        }
                    }
                } else if (paused) {
                    Surface(
                        shape = CircleShape,
                        color = palette.warning.copy(alpha = if (palette.isDark) 0.18f else 0.14f),
                        border = modexGlassBorder(palette, accent = palette.warning.copy(alpha = 0.45f)),
                    ) {
                        Text(
                            tr("Paused", "Tạm dừng"),
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.warning,
                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 2.dp),
                        )
                    }
                }
                if (canDispatchNow) {
                    val sendInteraction = remember { MutableInteractionSource() }
                    val sendPressed by sendInteraction.collectModexPressedAsState()
                    val sendFill = if (sendPressed) pressedContainerColor(palette.accent, palette) else palette.accent
                    val sendBorder = modexGlassActionButtonBorder(palette.accent, palette)
                    Box(
                        Modifier
                            .sizeIn(minWidth = 48.dp, minHeight = 48.dp)
                            .clickable(
                                interactionSource = sendInteraction,
                                indication = null,
                                role = Role.Button,
                                onClick = onDispatchNext,
                            ),
                        contentAlignment = Alignment.Center,
                    ) {
                        Box(
                            Modifier
                                .heightIn(min = 36.dp)
                                .clip(CircleShape)
                                .background(sendFill, CircleShape)
                                .modexGlassSheen(CircleShape, palette, strong = true)
                                .then(if (sendBorder != null) Modifier.border(sendBorder, CircleShape) else Modifier)
                                .padding(horizontal = 12.dp, vertical = 4.dp),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                tr("Send", "Gửi"),
                                style = MaterialTheme.typography.labelSmall,
                                color = contrastInkFor(palette.accent),
                                maxLines = 1,
                                softWrap = false,
                            )
                        }
                    }
                }
                TextButton(
                    onClick = onClear,
                    contentPadding = PaddingValues(horizontal = 6.dp, vertical = 2.dp),
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    Text(
                        tr("Clear", "Xoá"),
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.subtext,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }
            Column(
                Modifier.fillMaxWidth().heightIn(max = 152.dp).verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                items.forEachIndexed { idx, item ->
                    Row(
                        Modifier.fillMaxWidth()
                            .clip(rowShape)
                            .background(palette.surface.copy(alpha = if (uiStyle == ModexUiStyle.GLASSY) 0.40f else 0.55f))
                            .modexGlassSheen(rowShape, palette, strong = false)
                            .padding(start = 8.dp, end = 2.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        Text(
                            "#${idx + 1}",
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                        )
                        val attachmentCount = item.attachments.size
                        val tabLabels = item.references
                            .filter { it.kind == "browser_tab" }
                            .joinToString(", ") { browserTabDisplayName(it.title, it.description, it.name) }
                        val rowText = when {
                            item.text.isNotBlank() -> item.text.replace('\n', ' ')
                            tabLabels.isNotBlank() -> tabLabels
                            attachmentCount == 1 -> item.attachments.first().name
                            else -> tr("$attachmentCount attachments", "$attachmentCount tệp đính kèm")
                        }
                        Text(
                            rowText,
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.text,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        if (attachmentCount > 0) {
                            val allImages = item.attachments.all { it.kind == "image" }
                            val attachDesc = tr("$attachmentCount attachments", "$attachmentCount tệp đính kèm")
                            Row(
                                Modifier
                                    .clip(CircleShape)
                                    .background(palette.surface.copy(alpha = if (uiStyle == ModexUiStyle.GLASSY) 0.52f else 0.75f), CircleShape)
                                    .padding(horizontal = 6.dp, vertical = 2.dp)
                                    .semantics { contentDescription = attachDesc },
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(3.dp),
                            ) {
                                ChatGlyph(
                                    if (allImages) ChatIcon.Image else ChatIcon.File,
                                    color = palette.subtext,
                                    glyphSize = 11.dp,
                                )
                                Text(
                                    attachmentCount.toString(),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = palette.subtext,
                                    maxLines = 1,
                                    softWrap = false,
                                )
                            }
                        }
                        if (showReorder) {
                            IconButton(
                                onClick = { onMove?.invoke(item.id, -1) },
                                enabled = idx > 0,
                                modifier = Modifier.size(48.dp),
                            ) {
                                ChatGlyph(
                                    ChatIcon.ChevronUp,
                                    tr("Move up", "Đẩy lên"),
                                    color = if (idx > 0) palette.subtext else palette.subtext.copy(alpha = 0.35f),
                                    glyphSize = 15.dp,
                                )
                            }
                            IconButton(
                                onClick = { onMove?.invoke(item.id, 1) },
                                enabled = idx < items.lastIndex,
                                modifier = Modifier.size(48.dp),
                            ) {
                                ChatGlyph(
                                    ChatIcon.ChevronDown,
                                    tr("Move down", "Đẩy xuống"),
                                    color = if (idx < items.lastIndex) palette.subtext else palette.subtext.copy(alpha = 0.35f),
                                    glyphSize = 15.dp,
                                )
                            }
                        }
                        IconButton(
                            onClick = { onEdit(item.id) },
                            modifier = Modifier.size(48.dp),
                        ) {
                            ChatGlyph(ChatIcon.Edit, tr("Edit queued prompt", "Sửa prompt trong hàng đợi"), color = palette.subtext, glyphSize = 15.dp)
                        }
                        IconButton(
                            onClick = { onRemove(item.id) },
                            modifier = Modifier.size(48.dp),
                        ) {
                            ChatGlyph(ChatIcon.Close, tr("Remove queued prompt", "Gỡ prompt khỏi hàng đợi"), color = palette.subtext, glyphSize = 15.dp)
                        }
                    }
                }
            }
        }
    }
}

private fun conciseUploadLabel(raw: String): String {
    val trimmed = raw.trim()
    val stripped = trimmed
        .removePrefix("Uploading ")
        .removePrefix("uploading ")
        .removePrefix("Đang tải lên ")
        .removePrefix("Đang tải ")
        .trim()
    return stripped.ifBlank { trimmed.ifBlank { trNow("Uploading…", "Đang tải lên…") } }
}

/**
 * Concentric sheer-glass attachment chip for the expanded composer (12dp radius inside the 18dp
 * composer container with 6dp padding). Keeps a 40dp visual height centered inside a 48dp strip
 * slot with balanced horizontal padding and a compact 22dp remove circle without InputChip voids.
 */
@Composable
internal fun ComposerAttachmentChip(
    file: Attachment,
    onOpen: () -> Unit,
    onRemove: (() -> Unit)?,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val chipShape = RoundedCornerShape(12.dp)
    val openInteraction = remember { MutableInteractionSource() }
    val openPressed by openInteraction.collectModexPressedAsState()
    val restBg = modexGlassInnerControlColor(palette.surface, palette)
    val bg = if (openPressed) pressedContainerColor(restBg, palette) else restBg
    val borderStroke = if (uiStyle == ModexUiStyle.GLASSY) modexGlassBorder(palette) else BorderStroke(0.5.dp, palette.hairline)
    val previewDesc = tr("Preview ${file.name}", "Xem trước ${file.name}")
    Box(
        modifier = Modifier.height(48.dp),
        contentAlignment = Alignment.Center,
    ) {
        Row(
            modifier = Modifier
                .height(40.dp)
                .clip(chipShape)
                .background(bg, chipShape)
                .modexGlassSheen(chipShape, palette, strong = false)
                .border(borderStroke, chipShape),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                modifier = Modifier
                    .fillMaxHeight()
                    .clickable(
                        interactionSource = openInteraction,
                        indication = null,
                        role = Role.Button,
                        onClick = onOpen,
                    )
                    .padding(start = 10.dp, end = if (onRemove != null) 0.dp else 10.dp)
                    .semantics { contentDescription = previewDesc },
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                ChatGlyph(
                    if (file.kind == "image") ChatIcon.Image else ChatIcon.File,
                    color = palette.subtext,
                    glyphSize = 16.dp,
                )
                Text(
                    file.name,
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.widthIn(max = 160.dp),
                )
            }
            if (onRemove != null) {
                val removeInteraction = remember { MutableInteractionSource() }
                val removePressed by removeInteraction.collectModexPressedAsState()
                val removeRestBg = if (uiStyle == ModexUiStyle.GLASSY) {
                    modexGlassInnerControlColor(palette.mantle, palette)
                } else {
                    palette.mantle.copy(alpha = 0.65f)
                }
                val removeBg = if (removePressed) pressedContainerColor(removeRestBg, palette) else removeRestBg
                val removeDesc = tr("Remove ${file.name}", "Gỡ ${file.name}")
                Box(
                    modifier = Modifier
                        .fillMaxHeight()
                        .clickable(
                            interactionSource = removeInteraction,
                            indication = null,
                            role = Role.Button,
                            onClick = onRemove,
                        )
                        .padding(start = 6.dp, end = 6.dp)
                        .semantics { contentDescription = removeDesc },
                    contentAlignment = Alignment.Center,
                ) {
                    Box(
                        modifier = Modifier
                            .size(22.dp)
                            .clip(CircleShape)
                            .background(removeBg, CircleShape),
                        contentAlignment = Alignment.Center,
                    ) {
                        ChatGlyph(ChatIcon.Close, color = palette.subtext, glyphSize = 13.dp)
                    }
                }
            }
        }
    }
}

/**
 * In-place uploading chip matching [ComposerAttachmentChip] geometry (40dp visual height inside a
 * 48dp strip slot, 12dp concentric radius) with a clipped 2dp bottom progress bar so uploading
 * never inserts an extra row or shifts the composer vertically.
 */
@Composable
internal fun ComposerUploadingAttachmentChip(
    progress: String,
    progressFraction: Float?,
    onCancel: (() -> Unit)?,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val chipShape = RoundedCornerShape(12.dp)
    val restBg = modexGlassInnerControlColor(palette.surface, palette)
    val borderStroke = if (uiStyle == ModexUiStyle.GLASSY) {
        modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.45f))
    } else {
        BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.45f))
    }
    val label = conciseUploadLabel(progress)
    Box(
        modifier = Modifier.height(48.dp),
        contentAlignment = Alignment.Center,
    ) {
        Box(
            modifier = Modifier
                .height(40.dp)
                .clip(chipShape)
                .background(restBg, chipShape)
                .modexGlassSheen(chipShape, palette, strong = false)
                .border(borderStroke, chipShape),
        ) {
            Row(
                modifier = Modifier
                    .fillMaxHeight()
                    .padding(start = 10.dp, end = if (onCancel != null) 0.dp else 10.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                if (progressFraction != null) {
                    CircularProgressIndicator(
                        progress = { progressFraction.coerceIn(0f, 1f) },
                        modifier = Modifier.size(14.dp),
                        strokeWidth = 2.dp,
                        color = palette.accent,
                        trackColor = palette.hairline.copy(alpha = 0.55f),
                    )
                } else {
                    CircularProgressIndicator(
                        modifier = Modifier.size(14.dp),
                        strokeWidth = 2.dp,
                        color = palette.accent,
                    )
                }
                Spacer(Modifier.width(6.dp))
                Text(
                    label,
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.subtext,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.widthIn(max = 160.dp),
                )
                if (onCancel != null) {
                    val cancelInteraction = remember { MutableInteractionSource() }
                    val cancelPressed by cancelInteraction.collectModexPressedAsState()
                    val cancelRestBg = if (uiStyle == ModexUiStyle.GLASSY) {
                        modexGlassInnerControlColor(palette.mantle, palette)
                    } else {
                        palette.mantle.copy(alpha = 0.65f)
                    }
                    val cancelBg = if (cancelPressed) pressedContainerColor(cancelRestBg, palette) else cancelRestBg
                    val cancelDesc = tr("Cancel upload", "Hủy tải lên")
                    Box(
                        modifier = Modifier
                            .fillMaxHeight()
                            .clickable(
                                interactionSource = cancelInteraction,
                                indication = null,
                                role = Role.Button,
                                onClick = onCancel,
                            )
                            .padding(start = 6.dp, end = 6.dp)
                            .semantics { contentDescription = cancelDesc },
                        contentAlignment = Alignment.Center,
                    ) {
                        Box(
                            modifier = Modifier
                                .size(22.dp)
                                .clip(CircleShape)
                                .background(cancelBg, CircleShape),
                            contentAlignment = Alignment.Center,
                        ) {
                            ChatGlyph(ChatIcon.Close, color = palette.subtext, glyphSize = 13.dp)
                        }
                    }
                }
            }
            if (progressFraction != null) {
                LinearProgressIndicator(
                    progress = { progressFraction.coerceIn(0f, 1f) },
                    modifier = Modifier
                        .align(Alignment.BottomCenter)
                        .fillMaxWidth()
                        .height(2.dp),
                    color = palette.accent,
                    trackColor = palette.surface.copy(alpha = 0.55f),
                )
            } else {
                LinearProgressIndicator(
                    modifier = Modifier
                        .align(Alignment.BottomCenter)
                        .fillMaxWidth()
                        .height(2.dp),
                    color = palette.accent,
                    trackColor = palette.surface.copy(alpha = 0.55f),
                )
            }
        }
    }
}
