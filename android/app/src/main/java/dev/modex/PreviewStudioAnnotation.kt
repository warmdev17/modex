package dev.modex

import android.app.Activity
import android.content.Intent
import android.graphics.Bitmap
import android.speech.RecognizerIntent
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import kotlin.math.min

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PreviewAnnotationOverlay(
    bitmap: Bitmap,
    workspace: String = "",
    inspectedElement: PreviewInspectedElement? = null,
    consoleErrors: List<PreviewConsoleError>,
    networkErrors: List<PreviewNetworkError> = emptyList(),
    connected: Boolean,
    sending: Boolean,
    error: String,
    isReference: Boolean = false,
    onCancel: () -> Unit,
    onSend: (List<PreviewAnnotationStroke>, String, String, List<String>, List<String>, PreviewInspectedElement?) -> Unit,
) {
    val palette = LocalModexPalette.current
    val lang = LocalAppLanguage.current
    val voiceLanguage = LocalVoiceLanguage.current
    val strokePalette = remember(palette, lang) {
        listOf(
            palette.danger to trNow("Red", "Đỏ", lang),
            palette.accent to trNow("Blue", "Xanh dương", lang),
            palette.warning to trNow("Yellow", "Vàng", lang),
            palette.success to trNow("Green", "Xanh lá", lang),
        )
    }
    var selectedColor by remember(palette) { mutableStateOf(palette.danger) }
    val strokes = remember { mutableStateListOf<PreviewAnnotationStroke>() }
    var comment by remember { mutableStateOf("") }
    var voiceTranscript by remember { mutableStateOf("") }
    var voiceNotice by remember { mutableStateOf("") }
    var attachedElement by remember(inspectedElement) { mutableStateOf(inspectedElement) }
    val totalIssues = if (isReference) 0 else consoleErrors.size + networkErrors.size
    var includeIssues by remember { mutableStateOf(totalIssues > 0) }
    var userToggledIssues by remember { mutableStateOf(false) }
    LaunchedEffect(totalIssues) {
        if (!userToggledIssues && totalIssues > 0) includeIssues = true
    }

    val voiceLauncher = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        if (result.resultCode == Activity.RESULT_OK) {
            val spoken = result.data?.getStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS)?.firstOrNull()?.trim().orEmpty()
            if (spoken.isNotBlank()) {
                voiceNotice = ""
                voiceTranscript = appendVoiceTranscript(voiceTranscript, spoken)
            } else {
                voiceNotice = trNow("Didn't catch any speech.", "Không nghe rõ giọng nói.", lang)
            }
        }
    }

    val annotationOverlayDesc = tr("Preview annotation overlay", "Lớp khoanh sửa bản xem trước")
    Column(
        Modifier
            .fillMaxSize()
            .background(palette.crust)
            .pointerInput(Unit) {
                awaitPointerEventScope {
                    while (true) {
                        awaitPointerEvent().changes.forEach { it.consume() }
                    }
                }
            }
            .semantics { contentDescription = annotationOverlayDesc },
    ) {
        // Compact 52dp top bar.
        Row(
            Modifier
                .fillMaxWidth()
                .background(modexGlassSurfaceColor(palette.base, palette, strong = true))
                .modexGlassSheen(RoundedCornerShape(0.dp), palette, strong = false)
                .heightIn(min = 52.dp)
                .padding(horizontal = 8.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            TextButton(
                onClick = onCancel,
                enabled = !sending,
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text(tr("Cancel", "Hủy"), color = palette.subtext, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
            }
            if (isReference) {
                Surface(
                    color = modexGlassSurfaceColor(palette.surface, palette, strong = false),
                    shape = RoundedCornerShape(8.dp),
                    border = modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.55f)),
                ) {
                    Box(
                        Modifier.modexGlassSheen(RoundedCornerShape(8.dp), palette, strong = false),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            "REF",
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.Bold,
                            color = palette.accent,
                            modifier = Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
                        )
                    }
                }
            }
            Text(
                if (isReference) tr("Annotate Reference", "Khoanh mẫu tham khảo") else tr("Annotate", "Khoanh sửa"),
                style = MaterialTheme.typography.titleMedium,
                fontWeight = FontWeight.SemiBold,
                color = palette.text,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f).padding(horizontal = 8.dp),
            )
            IconButton(
                onClick = { if (strokes.isNotEmpty()) strokes.removeAt(strokes.lastIndex) },
                enabled = strokes.isNotEmpty() && !sending,
                modifier = Modifier.size(48.dp),
            ) {
                ChatGlyph(
                    ChatIcon.Undo,
                    description = tr("Undo stroke", "Hoàn tác"),
                    color = if (strokes.isNotEmpty() && !sending) palette.text else palette.subtext.copy(alpha = 0.45f),
                )
            }
            TextButton(
                onClick = { strokes.clear() },
                enabled = strokes.isNotEmpty() && !sending,
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text(
                    tr("Clear", "Xóa nét"),
                    color = if (strokes.isNotEmpty() && !sending) palette.danger else palette.subtext.copy(alpha = 0.45f),
                    maxLines = 1,
                    softWrap = false,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        HorizontalDivider(color = palette.hairline)

        BoxWithConstraints(Modifier.weight(1f).fillMaxWidth()) {
            val maxDockHeight = (maxHeight * 0.58f).coerceAtLeast(180.dp)
            Column(Modifier.fillMaxSize()) {
                PreviewAnnotationCanvas(
                    bitmap = bitmap,
                    sending = sending,
                    selectedColor = selectedColor,
                    attachedElement = attachedElement,
                    strokes = strokes,
                    isReference = isReference,
                    modifier = Modifier.weight(1f).fillMaxWidth(),
                )

                // Bottom feedback controls & voice dictation matching PromptComposer mantle dock.
                HorizontalDivider(color = palette.hairline)
                PreviewAnnotationDock(
                    maxDockHeight = maxDockHeight,
                    workspace = workspace,
                    isReference = isReference,
                    strokePalette = strokePalette,
                    selectedColor = selectedColor,
                    onSelectColor = { selectedColor = it },
                    totalIssues = totalIssues,
                    includeIssues = includeIssues,
                    onToggleIssues = {
                        userToggledIssues = true
                        includeIssues = !includeIssues
                    },
                    consoleErrors = consoleErrors,
                    networkErrors = networkErrors,
                    error = error,
                    voiceNotice = voiceNotice,
                    attachedElement = attachedElement,
                    onRemoveElement = { attachedElement = null },
                    voiceTranscript = voiceTranscript,
                    onClearVoiceTranscript = { voiceTranscript = "" },
                    comment = comment,
                    onCommentChange = { comment = it },
                    onStartVoice = {
                        voiceNotice = ""
                        val intent = buildVoiceRecognizerIntent(
                            promptText = trNow("Describe the visual change", "Mô tả thay đổi giao diện", lang),
                            voiceLanguage = voiceLanguage,
                            appLang = lang,
                        )
                        runCatching { voiceLauncher.launch(intent) }.onFailure {
                            voiceNotice = trNow("Voice dictation is unavailable on this device.", "Thiết bị này không hỗ trợ nhập giọng nói.", lang)
                        }
                    },
                    canSend = connected && !sending &&
                        (attachedElement != null || strokes.isNotEmpty() || comment.isNotBlank() || voiceTranscript.isNotBlank()),
                    sending = sending,
                    onSend = {
                        val consoleToSend = if (!isReference && includeIssues) consoleErrors.map { it.message } else emptyList()
                        val networkToSend = if (!isReference && includeIssues) networkErrors.map { it.formatSummary(ResolvedLanguage.EN) } else emptyList()
                        onSend(strokes.toList(), comment.trim(), voiceTranscript.trim(), consoleToSend, networkToSend, attachedElement)
                    },
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PreviewAnnotationDock(
    maxDockHeight: androidx.compose.ui.unit.Dp,
    workspace: String,
    isReference: Boolean,
    strokePalette: List<Pair<Color, String>>,
    selectedColor: Color,
    onSelectColor: (Color) -> Unit,
    totalIssues: Int,
    includeIssues: Boolean,
    onToggleIssues: () -> Unit,
    consoleErrors: List<PreviewConsoleError>,
    networkErrors: List<PreviewNetworkError>,
    error: String,
    voiceNotice: String,
    attachedElement: PreviewInspectedElement?,
    onRemoveElement: () -> Unit,
    voiceTranscript: String,
    onClearVoiceTranscript: () -> Unit,
    comment: String,
    onCommentChange: (String) -> Unit,
    onStartVoice: () -> Unit,
    canSend: Boolean,
    sending: Boolean,
    onSend: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val lang = LocalAppLanguage.current
    Column(
        Modifier
            .fillMaxWidth()
            .heightIn(max = maxDockHeight)
            .background(palette.mantle)
            .padding(horizontal = 16.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .weight(1f, fill = false)
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            FlowRow(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
                itemVerticalAlignment = Alignment.CenterVertically,
            ) {
                Row(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                    strokePalette.forEach { (swatchColor, swatchName) ->
                        val isPicked = swatchColor == selectedColor
                        val inkColorDesc = tr("Ink color $swatchName", "Màu nét $swatchName")
                        val inkColorState = if (isPicked) tr("Selected", "Đã chọn") else tr("Not selected", "Chưa chọn")
                        val swatchInteraction = remember { MutableInteractionSource() }
                        val swatchPressed by swatchInteraction.collectModexPressedAsState(!sending)
                        Box(
                            Modifier
                                .size(48.dp)
                                .clip(CircleShape)
                                .clickable(
                                    interactionSource = swatchInteraction,
                                    indication = null,
                                    enabled = !sending,
                                    role = Role.RadioButton,
                                ) { onSelectColor(swatchColor) }
                                .semantics {
                                    contentDescription = inkColorDesc
                                    stateDescription = inkColorState
                                },
                            contentAlignment = Alignment.Center,
                        ) {
                            Box(
                                Modifier
                                    .size(if (isPicked) 26.dp else 22.dp)
                                    .graphicsLayer {
                                        if (swatchPressed && !sending) {
                                            scaleX = 0.88f
                                            scaleY = 0.88f
                                        }
                                    }
                                    .alpha(if (swatchPressed && !sending) 0.72f else 1f)
                                    .clip(CircleShape)
                                    .background(swatchColor)
                                    .then(
                                        if (isPicked) Modifier.border(2.dp, palette.text, CircleShape)
                                        else Modifier.border(1.dp, palette.hairline, CircleShape),
                                    ),
                            )
                        }
                    }
                }
                if (totalIssues > 0) {
                    Surface(
                        onClick = onToggleIssues,
                        enabled = !sending,
                        color = if (includeIssues) palette.surface else palette.mantle,
                        shape = CircleShape,
                        border = BorderStroke(0.5.dp, if (includeIssues) palette.danger else palette.hairline),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Row(
                            Modifier.padding(horizontal = 14.dp, vertical = 6.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            if (includeIssues) ChatGlyph(ChatIcon.Check, color = palette.danger, glyphSize = 14.dp)
                            Text(
                                formatIssuesChipLabel(consoleErrors.size, networkErrors.size, lang),
                                style = MaterialTheme.typography.labelSmall,
                                color = if (includeIssues) palette.danger else palette.subtext,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }

            if (error.isNotBlank() || voiceNotice.isNotBlank()) {
                Text(
                    error.ifBlank { voiceNotice },
                    style = MaterialTheme.typography.bodySmall,
                    color = if (error.isNotBlank()) palette.danger else palette.subtext,
                    modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite },
                )
            }

            attachedElement?.let { el ->
                val chipSub = if (isReference) {
                    el.styles?.formatSummary().orEmpty()
                } else {
                    val shortSource = shortenInspectSource(el.source, workspace)
                    shortSource.ifBlank { el.selector.takeIf { it != el.displayTitle }.orEmpty() }
                }
                val bgSwatch = if (isReference) el.styles?.backgroundColor?.let(::parseCssColorArgb) else null
                val fgSwatch = if (isReference) el.styles?.color?.let(::parseCssColorArgb) else null
                val attachedElementDesc = tr("Attached inspected element", "Phần tử đã đính kèm")
                Surface(
                    color = palette.surface,
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.6f)),
                    modifier = Modifier.fillMaxWidth().semantics { contentDescription = attachedElementDesc },
                ) {
                    Row(
                        Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        ChatGlyph(ChatIcon.Inspect, color = palette.accent, glyphSize = 16.dp)
                        if (bgSwatch != null) {
                            Box(Modifier.size(10.dp).clip(CircleShape).background(Color(bgSwatch.toInt())))
                        }
                        if (fgSwatch != null) {
                            Box(Modifier.size(10.dp).clip(CircleShape).background(Color(fgSwatch.toInt())))
                        }
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                            Text(
                                el.displayTitle,
                                style = MaterialTheme.typography.labelMedium.copy(fontFamily = FontFamily.Monospace),
                                color = palette.accent,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            if (chipSub.isNotEmpty()) {
                                Text(
                                    chipSub,
                                    style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                    color = palette.subtext,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                        IconButton(
                            onClick = onRemoveElement,
                            enabled = !sending,
                            modifier = Modifier.size(48.dp),
                        ) {
                            ChatGlyph(
                                ChatIcon.Close,
                                description = tr("Remove inspected element", "Gỡ phần tử đã soi"),
                                color = palette.subtext,
                                glyphSize = 18.dp,
                            )
                        }
                    }
                }
            }

            if (voiceTranscript.isNotBlank()) {
                val attachedVoiceDesc = tr("Attached voice note", "Ghi chú giọng nói đã đính kèm")
                Surface(
                    color = palette.surface,
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.6f)),
                    modifier = Modifier.fillMaxWidth().semantics { contentDescription = attachedVoiceDesc },
                ) {
                    Row(
                        Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        ChatGlyph(ChatIcon.Mic, color = palette.accent, glyphSize = 16.dp)
                        Text(
                            voiceTranscript,
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.text,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        IconButton(
                            onClick = onClearVoiceTranscript,
                            enabled = !sending,
                            modifier = Modifier.size(48.dp),
                        ) {
                            ChatGlyph(
                                ChatIcon.Close,
                                description = tr("Clear voice note", "Xóa ghi chú giọng nói"),
                                color = palette.subtext,
                                glyphSize = 18.dp,
                            )
                        }
                    }
                }
            }

            val annotationFeedbackDesc = tr("Annotation feedback", "Ghi chú khoanh sửa")
            val voiceFeedbackDesc = tr("Voice feedback", "Góp ý bằng giọng nói")
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                OutlinedTextField(
                    value = comment,
                    onValueChange = onCommentChange,
                    placeholder = {
                        Text(
                            if (isReference) tr("What style or layout should the agent borrow?", "Agent nên tham khảo kiểu dáng hoặc bố cục nào?")
                            else tr("Describe what to change…", "Mô tả điều cần sửa…"),
                            style = MaterialTheme.typography.bodyMedium,
                        )
                    },
                    enabled = !sending,
                    maxLines = 3,
                    shape = RoundedCornerShape(14.dp),
                    colors = modexOutlinedTextFieldColors(),
                    modifier = Modifier.weight(1f).semantics { contentDescription = annotationFeedbackDesc },
                )
                Surface(
                    onClick = onStartVoice,
                    enabled = !sending,
                    color = palette.mantle,
                    shape = CircleShape,
                    border = BorderStroke(0.5.dp, if (voiceTranscript.isNotBlank()) palette.accent else palette.hairline),
                    modifier = Modifier.size(48.dp).semantics { contentDescription = voiceFeedbackDesc },
                ) {
                    Box(contentAlignment = Alignment.Center) {
                        ChatGlyph(
                            ChatIcon.Mic,
                            color = if (voiceTranscript.isNotBlank()) palette.accent else palette.text,
                        )
                    }
                }
            }
        }

        Button(
            onClick = onSend,
            enabled = canSend,
            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
        ) {
            if (sending) {
                CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.onAccent)
                Spacer(Modifier.width(8.dp))
                Text(tr("Sending…", "Đang gửi…"))
            } else {
                Text(tr("Send to agent", "Gửi cho agent"))
            }
        }
    }
}

@Composable
private fun PreviewAnnotationCanvas(
    bitmap: Bitmap,
    sending: Boolean,
    selectedColor: Color,
    attachedElement: PreviewInspectedElement?,
    strokes: MutableList<PreviewAnnotationStroke>,
    isReference: Boolean,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    var canvasSize by remember { mutableStateOf(IntSize.Zero) }
    var activeStrokePoints by remember { mutableStateOf<List<NormalizedPoint>>(emptyList()) }
    val imageBitmap = remember(bitmap) { bitmap.asImageBitmap() }
    // Compute exact ContentScale.Fit display rectangle inside canvasSize so strokes map 1:1.
    val imageRect = remember(canvasSize, bitmap.width, bitmap.height) {
        val cw = canvasSize.width.toFloat()
        val ch = canvasSize.height.toFloat()
        val bw = bitmap.width.coerceAtLeast(1).toFloat()
        val bh = bitmap.height.coerceAtLeast(1).toFloat()
        if (cw <= 0f || ch <= 0f) {
            FloatArray(4)
        } else {
            val scale = min(cw / bw, ch / bh)
            val dw = bw * scale
            val dh = bh * scale
            val left = (cw - dw) / 2f
            val top = (ch - dh) / 2f
            floatArrayOf(left, top, dw, dh)
        }
    }
    val latestRect by rememberUpdatedState(imageRect)
    val latestColor by rememberUpdatedState(selectedColor)

    // Interactive screenshot + freehand circle canvas.
    Box(
        modifier
            .padding(8.dp)
            .onSizeChanged { canvasSize = it }
            .pointerInput(sending) {
                if (sending) return@pointerInput
                detectTapGestures { offset ->
                    val r = latestRect
                    val pt = mapPointToNormalizedImage(offset.x, offset.y, r[0], r[1], r[2], r[3], clamp = false)
                    if (pt != null) {
                        strokes.add(
                            PreviewAnnotationStroke(
                                points = listOf(pt),
                                colorArgb = latestColor.toArgb().toLong() and 0xFFFFFFFFL,
                            ),
                        )
                    }
                }
            }
            .pointerInput(sending) {
                if (sending) return@pointerInput
                detectDragGestures(
                    onDragStart = { offset ->
                        val r = latestRect
                        val pt = mapPointToNormalizedImage(offset.x, offset.y, r[0], r[1], r[2], r[3], clamp = true)
                        activeStrokePoints = if (pt != null) listOf(pt) else emptyList()
                    },
                    onDrag = { change, _ ->
                        change.consume()
                        val r = latestRect
                        val pt = mapPointToNormalizedImage(change.position.x, change.position.y, r[0], r[1], r[2], r[3], clamp = true)
                        if (pt != null) {
                            activeStrokePoints = activeStrokePoints + pt
                        }
                    },
                    onDragEnd = {
                        if (activeStrokePoints.isNotEmpty()) {
                            strokes.add(
                                PreviewAnnotationStroke(
                                    points = activeStrokePoints,
                                    colorArgb = latestColor.toArgb().toLong() and 0xFFFFFFFFL,
                                ),
                            )
                        }
                        activeStrokePoints = emptyList()
                    },
                    onDragCancel = {
                        activeStrokePoints = emptyList()
                    },
                )
            },
        contentAlignment = Alignment.Center,
    ) {
        Image(
            bitmap = imageBitmap,
            contentDescription = tr("Captured preview frame", "Khung hình xem trước đã chụp"),
            contentScale = ContentScale.Fit,
            modifier = Modifier.fillMaxSize(),
        )
        val haloColor = palette.crust.copy(alpha = 0.8f)
        Canvas(Modifier.fillMaxSize()) {
            val left = imageRect[0]
            val top = imageRect[1]
            val dw = imageRect[2]
            val dh = imageRect[3]
            if (dw <= 0f || dh <= 0f) return@Canvas
            val refDim = maxOf(dw, dh)

            fun drawStrokeList(points: List<NormalizedPoint>, color: Color, widthFraction: Float) {
                if (points.isEmpty()) return
                val widthPx = (widthFraction * refDim).coerceIn(4f, 16f)
                if (points.size == 1) {
                    val c = Offset(left + points[0].x * dw, top + points[0].y * dh)
                    drawCircle(haloColor, radius = widthPx * 0.85f + 2.5f, center = c)
                    drawCircle(color, radius = widthPx * 0.85f, center = c)
                    return
                }
                val path = Path().apply {
                    points.forEachIndexed { idx, pt ->
                        val px = left + pt.x * dw
                        val py = top + pt.y * dh
                        if (idx == 0) moveTo(px, py) else lineTo(px, py)
                    }
                }
                drawPath(
                    path = path,
                    color = haloColor,
                    style = Stroke(width = widthPx + 5f, cap = StrokeCap.Round, join = StrokeJoin.Round),
                )
                drawPath(
                    path = path,
                    color = color,
                    style = Stroke(width = widthPx, cap = StrokeCap.Round, join = StrokeJoin.Round),
                )
            }

            attachedElement?.let { el ->
                val bx = left + el.bounds.x * dw
                val by = top + el.bounds.y * dh
                val bw = el.bounds.w * dw
                val bh = el.bounds.h * dh
                val r = CornerRadius(4.dp.toPx(), 4.dp.toPx())
                drawRoundRect(
                    color = palette.accent.copy(alpha = 0.14f),
                    topLeft = Offset(bx, by),
                    size = Size(bw, bh),
                    cornerRadius = r,
                )
                drawRoundRect(
                    color = palette.accent,
                    topLeft = Offset(bx, by),
                    size = Size(bw, bh),
                    cornerRadius = r,
                    style = Stroke(width = 2.dp.toPx()),
                )
            }

            strokes.forEach { stroke ->
                drawStrokeList(stroke.points, Color(stroke.colorArgb.toInt()), stroke.strokeWidthFraction)
            }
            if (activeStrokePoints.isNotEmpty()) {
                drawStrokeList(activeStrokePoints, selectedColor, 0.008f)
            }
        }

        if (strokes.isEmpty() && activeStrokePoints.isEmpty() && attachedElement == null) {
            Surface(
                color = palette.base.copy(alpha = 0.88f),
                shape = RoundedCornerShape(10.dp),
                border = BorderStroke(0.5.dp, palette.hairline),
                modifier = Modifier.align(Alignment.TopCenter).padding(top = 8.dp),
            ) {
                Text(
                    if (isReference) tr("Circle the UI detail to use as inspiration", "Khoanh vùng chi tiết giao diện làm mẫu tham khảo")
                    else tr("Circle or mark the area to change", "Khoanh tròn hoặc đánh dấu vùng cần sửa"),
                    Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.text,
                )
            }
        }
    }
}
