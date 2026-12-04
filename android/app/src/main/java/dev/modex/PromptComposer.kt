package dev.modex

import android.app.Activity
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.speech.RecognizerIntent
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerInputChange
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalTextToolbar
import androidx.compose.ui.platform.TextToolbarStatus
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Structured multimodal prompt seam mirroring the host's additive `parts` wire contract
 * (`text`, `file_attachment`, `annotation`, `voice_note`) so future visual circle-to-annotate
 * and voice-comment inputs plug directly into [PromptComposer] without rewriting transport.
 */
internal sealed class ComposerInputPart {
    data class Text(val text: String) : ComposerInputPart()
    data class FileAttachment(val attachment: Attachment) : ComposerInputPart()
    data class Annotation(val attachmentPath: String, val comment: String) : ComposerInputPart()
    data class VoiceNote(val attachmentPath: String, val transcript: String = "") : ComposerInputPart()
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PromptComposer(
    prompt: String, onChange: (String, PromptReference?) -> Unit, busy: Boolean, model: String, modelEnabled: Boolean, onModel: () -> Unit, enabled: Boolean,
    attachments: List<Attachment>, attachmentWorking: Boolean, attachmentProgress: String, attachmentError: String,
    attachEnabled: Boolean, removeEnabled: Boolean, onPhotos: () -> Unit, onPhoneFiles: () -> Unit, onRemoteFiles: () -> Unit, onRemove: (String) -> Unit,
    loadAttachment: suspend (Attachment) -> java.io.File, onPreview: (Attachment) -> Unit,
    modelBrand: ModelBrand, modelColor: Color, focus: FocusRequester, steerSending: Boolean, stopping: Boolean, stopEnabled: Boolean, onStop: () -> Unit,
    nativeCommands: List<NativeCommand>, commandsLoading: Boolean, commandsStatus: String, onRefreshCommands: () -> Unit,
    commandsAvailable: Boolean, commandsEnabled: Boolean,
    draftKey: String, referenceCatalog: ReferenceCatalog, referencesLoading: Boolean, referenceStatus: String,
    referencesAvailable: Boolean, referenceEnabled: Boolean, chosenReferences: List<PromptReference>,
    onRemoveReference: (PromptReference) -> Unit, onRefreshReferences: () -> Unit,
    workspaceFilesAvailable: Boolean, workspaceFiles: List<WorkspaceFile>, workspaceFilesLoading: Boolean,
    workspaceFilesStatus: String, onQueryWorkspaceFiles: (String) -> Unit, onAttachWorkspaceFile: (WorkspaceFile) -> Unit,
    suggestionsEnabled: Boolean, mode: String, modeChanging: Boolean, modeUncertain: Boolean, showMode: Boolean, modeEnabled: Boolean,
    agyModeControl: (@Composable () -> Unit)?,
    onMode: (String) -> Unit, onModeRefresh: () -> Unit, work: ChatEntry?, workAction: String?,
    agentCount: Int?, onAgentActivity: () -> Unit, agentLabel: String, onSend: () -> Unit,
) {
    val palette = LocalModexPalette.current
    var addSheetOpen by remember { mutableStateOf(false) }
    var editor by remember(draftKey) { mutableStateOf(TextFieldValue(prompt, TextRange(prompt.length))) }
    var fieldFocused by remember { mutableStateOf(false) }
    var dismissedAt by remember(draftKey) { mutableStateOf<Pair<String, Int>?>(null) }
    var dismissedSlash by remember(draftKey) { mutableStateOf<Pair<String, Int>?>(null) }
    var manualSlashMode by remember(draftKey) { mutableStateOf(SlashPickerMode.NONE) }
    var manualReferences by remember(draftKey) { mutableStateOf(false) }
    var voiceNotice by remember(draftKey) { mutableStateOf("") }

    LaunchedEffect(prompt, draftKey) {
        if (editor.text != prompt) editor = TextFieldValue(prompt, TextRange(prompt.length))
    }

    val voiceLauncher = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        if (result.resultCode == Activity.RESULT_OK) {
            val spoken = result.data?.getStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS)?.firstOrNull()?.trim().orEmpty()
            if (spoken.isNotBlank()) {
                voiceNotice = ""
                val next = if (editor.text.isBlank()) spoken else editor.text.trimEnd() + " " + spoken
                editor = TextFieldValue(next, TextRange(next.length))
                onChange(next, null)
                runCatching { focus.requestFocus() }
            }
        }
    }

    val atQuery = referenceQuery(editor.text, editor.selection.start, editor.selection.end)
    val slashQuery = if (commandsAvailable) nativeCommandQuery(editor.text, editor.selection.start, editor.selection.end) else null

    // If the user removes the leading `/`, reset manual Skills/Commands override so normal `/` returns to Commands only.
    LaunchedEffect(slashQuery) {
        if (slashQuery == null && manualSlashMode != SlashPickerMode.NONE) {
            manualSlashMode = SlashPickerMode.NONE
        }
    }

    val activeSlashMode = when {
        !suggestionsEnabled || !commandsEnabled -> SlashPickerMode.NONE
        slashQuery == null -> SlashPickerMode.NONE
        dismissedSlash == (editor.text to editor.selection.start) -> SlashPickerMode.NONE
        manualSlashMode != SlashPickerMode.NONE -> manualSlashMode
        fieldFocused -> SlashPickerMode.COMMANDS_ONLY // Direct `/` typing shows ONLY commands, never skills.
        else -> SlashPickerMode.NONE
    }
    val showCommandsPicker = activeSlashMode != SlashPickerMode.NONE

    val atActive = suggestionsEnabled && atQuery != null && dismissedAt != (editor.text to editor.selection.start) && (fieldFocused || manualReferences)
    val showWorkspacePicker = workspaceFilesAvailable && atActive && !showCommandsPicker
    val showReferencesPicker = !showWorkspacePicker && suggestionsEnabled && referenceEnabled && (manualReferences || (fieldFocused && atQuery != null && dismissedAt != (editor.text to editor.selection.start))) && !showCommandsPicker

    fun closeCommands() {
        manualSlashMode = SlashPickerMode.NONE
        dismissedSlash = editor.text to editor.selection.start
    }
    fun closeAt() {
        manualReferences = false
        dismissedAt = editor.text to editor.selection.start
    }
    LaunchedEffect(showCommandsPicker) {
        if (showCommandsPicker && nativeCommands.isEmpty() && !commandsLoading && commandsStatus.isEmpty()) {
            onRefreshCommands()
        }
    }
    LaunchedEffect(showWorkspacePicker, atQuery?.query) {
        if (showWorkspacePicker) {
            val queryText = atQuery?.query.orEmpty()
            if (queryText.isNotEmpty()) delay(140)
            onQueryWorkspaceFiles(queryText)
        }
    }
    LaunchedEffect(suggestionsEnabled, commandsEnabled) {
        if (!suggestionsEnabled || !commandsEnabled) manualSlashMode = SlashPickerMode.NONE
    }
    BackHandler(showCommandsPicker) { closeCommands() }
    BackHandler(showWorkspacePicker || showReferencesPicker) { closeAt() }

    fun changeEditor(value: TextFieldValue, reference: PromptReference? = null) {
        if (value.text != editor.text || value.selection != editor.selection) {
            dismissedAt = null
            dismissedSlash = null
            voiceNotice = ""
        }
        editor = value
        onChange(value.text, reference)
    }

    fun launchSlashPicker(mode: SlashPickerMode) {
        val (text, cursor) = spawnLeadingSlash(editor.text)
        manualSlashMode = mode
        dismissedSlash = null
        editor = TextFieldValue(text, TextRange(cursor))
        onChange(text, null)
        onRefreshCommands()
        runCatching { focus.requestFocus() }
    }

    fun launchAtMention() {
        val start = editor.selection.min
        val end = editor.selection.max
        val marker = (if (start > 0 && !editor.text[start - 1].isWhitespace()) " " else "") + "@"
        changeEditor(TextFieldValue(editor.text.replaceRange(start, end, marker), TextRange(start + marker.length)))
        runCatching { focus.requestFocus() }
    }

    val focusManager = LocalFocusManager.current
    val composerScope = rememberCoroutineScope()
    val context = LocalContext.current
    val haptic = LocalHapticFeedback.current
    val textToolbar = LocalTextToolbar.current
    val hasContent = prompt.isNotBlank() || attachments.isNotEmpty()
    val sendEnabled = enabled && hasContent
    val density = LocalDensity.current
    val keyboardVisible = WindowInsets.ime.getBottom(density) > 0
    val imeTargetVisible = WindowInsets.imeAnimationTarget.getBottom(density) > 0
    var hadKeyboard by remember(draftKey) { mutableStateOf(false) }
    LaunchedEffect(imeTargetVisible) {
        if (imeTargetVisible) {
            hadKeyboard = true
        } else if (hadKeyboard) {
            hadKeyboard = false
            if (fieldFocused && !showCommandsPicker && !showWorkspacePicker && !showReferencesPicker) {
                focusManager.clearFocus()
            }
        }
    }
    LaunchedEffect(editor.selection, fieldFocused) {
        if (editor.selection.collapsed || !fieldFocused) {
            if (textToolbar.status == TextToolbarStatus.Shown) textToolbar.hide()
        }
    }
    val imeClosing = hadKeyboard && !imeTargetVisible
    val expanded = (fieldFocused && !imeClosing) || imeTargetVisible || attachments.isNotEmpty() || chosenReferences.isNotEmpty() || showCommandsPicker || showWorkspacePicker || showReferencesPicker || attachmentWorking || attachmentError.isNotEmpty()
    val control = modeControl(mode, modeUncertain, modeChanging)
    val modeColor = if (mode == "plan") palette.planAccent else palette.accent
    var textLayout by remember(draftKey) { mutableStateOf<TextLayoutResult?>(null) }
    var textCoords by remember(draftKey) { mutableStateOf<LayoutCoordinates?>(null) }
    val currentEditor by rememberUpdatedState(editor)
    val currentTextLayout by rememberUpdatedState(textLayout)
    val currentTextCoords by rememberUpdatedState(textCoords)
    fun showWordSelectionMenu(snapshot: TextFieldValue, range: TextRange, layout: TextLayoutResult) {
        val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
        val origin = currentTextCoords?.positionInRoot() ?: Offset.Zero
        val startBox = layout.getBoundingBox(range.start.coerceIn(0, (snapshot.text.length - 1).coerceAtLeast(0)))
        val endBox = layout.getBoundingBox((range.end - 1).coerceIn(0, (snapshot.text.length - 1).coerceAtLeast(0)))
        val rect = Rect(
            left = origin.x + minOf(startBox.left, endBox.left),
            top = origin.y + minOf(startBox.top, endBox.top),
            right = origin.x + maxOf(startBox.right, endBox.right),
            bottom = origin.y + maxOf(startBox.bottom, endBox.bottom),
        )
        textToolbar.showMenu(
            rect = rect,
            onCopyRequested = {
                val cur = currentEditor
                if (!cur.selection.collapsed) {
                    clipboard.setPrimaryClip(ClipData.newPlainText("Prompt", cur.text.substring(cur.selection.min, cur.selection.max)))
                }
                textToolbar.hide()
            },
            onCutRequested = {
                val cur = currentEditor
                if (!cur.selection.collapsed) {
                    val start = cur.selection.min
                    val end = cur.selection.max
                    clipboard.setPrimaryClip(ClipData.newPlainText("Prompt", cur.text.substring(start, end)))
                    val nextText = cur.text.removeRange(start, end)
                    changeEditor(TextFieldValue(nextText, TextRange(start)))
                }
                textToolbar.hide()
            },
            onPasteRequested = {
                val clipText = clipboard.primaryClip?.getItemAt(0)?.coerceToText(context)?.toString().orEmpty()
                if (clipText.isNotEmpty()) {
                    val cur = currentEditor
                    val start = cur.selection.min
                    val end = cur.selection.max
                    val nextText = cur.text.replaceRange(start, end, clipText)
                    changeEditor(TextFieldValue(nextText, TextRange(start + clipText.length)))
                }
                textToolbar.hide()
            },
            onSelectAllRequested = {
                val cur = currentEditor
                changeEditor(cur.copy(selection = TextRange(0, cur.text.length)))
            },
        )
    }

    Column(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, bottom = 10.dp)) {
        // Mode + Worked timer (kept at bottom for long tasks) + Agent activity row
        if (showMode || agyModeControl != null || work != null || agentCount != null) {
            Row(Modifier.fillMaxWidth().padding(end = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                agyModeControl?.invoke()
                val modeAvailable = modeEnabled && control.enabled
                if (showMode) {
                    val modeInteraction = remember { MutableInteractionSource() }
                    val modePressed by modeInteraction.collectIsPressedAsState()
                    Row(
                        Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp)
                            .clickable(
                                interactionSource = modeInteraction, indication = null, enabled = modeAvailable, role = Role.Button,
                                onClick = { if (control.refresh) onModeRefresh() else onMode(control.target) },
                            )
                            .alpha(if (modePressed && modeAvailable) 0.52f else 1f)
                            .padding(horizontal = 8.dp)
                            .semantics { stateDescription = if (mode == "plan") "Plan mode enabled" else if (mode == "default") "Default mode enabled" else "Mode unavailable" },
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        if (modeChanging) CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = palette.subtext)
                        Text(
                            control.label,
                            style = MaterialTheme.typography.labelSmall,
                            color = if (!modeAvailable) palette.subtext else if (control.refresh) palette.danger else modeColor,
                        )
                    }
                }
                if (work != null) Box(Modifier.weight(1f).padding(start = 8.dp), contentAlignment = Alignment.CenterEnd) {
                    WorkTimer(work, workAction)
                } else if (agentCount != null) {
                    Spacer(Modifier.weight(1f))
                }
                if (agentCount != null) {
                    Spacer(Modifier.width(8.dp))
                    AgentActivityButton(agentCount, onAgentActivity)
                }
            }
        }

        // Inline popovers right above the composer pill
        if (showCommandsPicker) {
            Box(Modifier.weight(1f, fill = false)) {
                NativeCommandPicker(
                    commands = nativeCommands,
                    mode = activeSlashMode,
                    loading = commandsLoading,
                    status = commandsStatus,
                    onRefresh = onRefreshCommands,
                    onDismiss = ::closeCommands,
                    onSelect = { command ->
                        val text = insertNativeCommand(editor.text, command.name)
                        manualSlashMode = SlashPickerMode.NONE
                        changeEditor(TextFieldValue(text, TextRange(text.length)))
                        runCatching { focus.requestFocus() }
                    },
                    inlineQuery = slashQuery.orEmpty(),
                )
            }
        }
        if (showWorkspacePicker) {
            val activeAt = atQuery
            Box(Modifier.weight(1f, fill = false)) {
                WorkspaceFilePicker(
                    files = workspaceFiles,
                    loading = workspaceFilesLoading,
                    status = workspaceFilesStatus,
                    query = activeAt.query,
                    references = if (referencesAvailable) referenceCatalog.entries else emptyList(),
                    onRefresh = { onQueryWorkspaceFiles(activeAt.query) },
                    onDismiss = ::closeAt,
                    onSelectFile = { file ->
                        onAttachWorkspaceFile(file)
                        val (text, cursor) = insertWorkspaceFileMention(editor.text, activeAt, file.relative)
                        changeEditor(TextFieldValue(text, TextRange(cursor.coerceAtMost(text.length))))
                        runCatching { focus.requestFocus() }
                    },
                    onSelectReference = if (referencesAvailable) ({ reference ->
                        val (text, cursor) = insertReference(editor.text, activeAt, reference)
                        manualReferences = false
                        changeEditor(TextFieldValue(text, TextRange(cursor.coerceAtMost(text.length))), reference)
                        runCatching { focus.requestFocus() }
                    }) else null,
                )
            }
        }
        if (showReferencesPicker) {
            Box(Modifier.weight(1f, fill = false).padding(bottom = 8.dp)) {
                ReferencePicker(
                    referenceCatalog, atQuery?.query.orEmpty(), referencesLoading, referenceStatus, chosenReferences, onRefreshReferences,
                    onDismiss = ::closeAt,
                    onSelect = { reference ->
                        val range = atQuery ?: ReferenceQuery(editor.selection.min, editor.selection.max, "")
                        val (text, cursor) = insertReference(editor.text, range, reference)
                        manualReferences = false
                        changeEditor(TextFieldValue(text, TextRange(cursor)), reference)
                        runCatching { focus.requestFocus() }
                    },
                )
            }
        }

        // 2-state pill composer with ONE persistent BasicTextField (never unmounted on expand)
        // and a single compact circular right action button (Send / Stop / Voice).
        val triggerVoice: () -> Unit = {
            val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH).apply {
                putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
                putExtra(RecognizerIntent.EXTRA_PROMPT, "Speak your prompt")
            }
            runCatching { voiceLauncher.launch(intent) }
                .onFailure { voiceNotice = "Voice input is unavailable on this device." }
        }
        val composerCorner by animateDpAsState(if (expanded) 18.dp else 26.dp, tween(220, easing = FastOutSlowInEasing), label = "composerCorner")
        Surface(
            shape = RoundedCornerShape(composerCorner),
            color = palette.mantle,
            border = BorderStroke(1.dp, if (fieldFocused) palette.accent.copy(alpha = 0.45f) else palette.hairline),
            modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Message input container" },
        ) {
            Column(
                Modifier.fillMaxWidth().padding(
                    start = if (expanded) 12.dp else 6.dp,
                    end = if (expanded) 8.dp else 6.dp,
                    top = if (expanded) 8.dp else 4.dp,
                    bottom = if (expanded) 6.dp else 4.dp,
                ),
                verticalArrangement = Arrangement.spacedBy(if (expanded) 6.dp else 0.dp),
            ) {
                if (expanded && chosenReferences.isNotEmpty()) Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    chosenReferences.forEach { reference ->
                        InputChip(
                            selected = true,
                            colors = InputChipDefaults.inputChipColors(selectedContainerColor = palette.surface, selectedLabelColor = palette.accent, selectedLeadingIconColor = palette.accent, selectedTrailingIconColor = palette.subtext),
                            shape = RoundedCornerShape(8.dp),
                            onClick = { onRemoveReference(reference) },
                            label = { Text(reference.marker, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                            leadingIcon = { ChatGlyph(if (reference.kind == "plugin") ChatIcon.Plugin else ChatIcon.Skill) },
                            trailingIcon = { ChatGlyph(ChatIcon.Close) },
                            modifier = Modifier.heightIn(min = 40.dp).widthIn(max = 260.dp).semantics { contentDescription = "Remove ${reference.kind} ${reference.name}" },
                        )
                    }
                }
                if (expanded && attachments.isNotEmpty() && !showReferencesPicker && !showWorkspacePicker) Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    attachments.forEach { file ->
                        if (keyboardVisible) InputChip(
                            selected = false,
                            onClick = { onPreview(file) },
                            label = { Text(file.name, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                            leadingIcon = { ChatGlyph(if (file.kind == "image") ChatIcon.Image else ChatIcon.File) },
                            trailingIcon = { if (removeEnabled) IconButton(onClick = { onRemove(file.path) }) { ChatGlyph(ChatIcon.Close, "Remove ${file.name}") } },
                            modifier = Modifier.heightIn(min = 44.dp).widthIn(max = 260.dp),
                            shape = RoundedCornerShape(8.dp),
                        ) else AttachmentTile(file, loadAttachment, { onPreview(file) }, if (removeEnabled) ({ onRemove(file.path) }) else null)
                    }
                }
                if (expanded && attachmentWorking) Row(verticalAlignment = Alignment.CenterVertically) {
                    CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp, color = palette.accent)
                    Text(attachmentProgress, Modifier.padding(start = 8.dp), style = MaterialTheme.typography.labelSmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                if (expanded && attachmentError.isNotEmpty()) Text(attachmentError, style = MaterialTheme.typography.bodySmall, color = palette.danger)
                if (voiceNotice.isNotEmpty()) Text(voiceNotice, style = MaterialTheme.typography.bodySmall, color = palette.subtext)

                // Single persistent Box with BasicTextField ALWAYS at child index 0 so expanding
                // never unmounts, reparents, or shifts the text field's slot/focus node.
                Box(Modifier.fillMaxWidth()) {
                    BasicTextField(
                        value = editor,
                        onValueChange = { changeEditor(it) },
                        onTextLayout = { textLayout = it },
                        textStyle = MaterialTheme.typography.bodyLarge.copy(color = palette.text),
                        cursorBrush = SolidColor(palette.accent),
                        maxLines = if (expanded) 6 else 2,
                        modifier = Modifier.fillMaxWidth()
                            .padding(
                                start = if (expanded) 0.dp else 48.dp,
                                end = if (expanded) 0.dp else 50.dp,
                            )
                            .focusRequester(focus)
                            .onFocusChanged { fieldFocused = it.isFocused }
                            .heightIn(min = 44.dp)
                            .semantics { contentDescription = "Message $agentLabel" },
                        decorationBox = { inner ->
                            Box(
                                Modifier.fillMaxWidth()
                                    .padding(vertical = if (expanded) 6.dp else 10.dp)
                                    .onGloballyPositioned { textCoords = it }
                                    .pointerInput(draftKey) {
                                        var lastTapTime = 0L
                                        var lastTapPos = Offset.Zero
                                        awaitEachGesture {
                                            val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
                                            val downPos = down.position
                                            val downTime = down.uptimeMillis
                                            var moved = false
                                            var upChange: PointerInputChange? = null
                                            var multiTouch = false
                                            while (true) {
                                                val event = awaitPointerEvent(PointerEventPass.Initial)
                                                if (event.changes.size > 1) multiTouch = true
                                                val change = event.changes.firstOrNull { it.id == down.id }
                                                if (change != null) {
                                                    if ((change.position - downPos).getDistance() > viewConfiguration.touchSlop) {
                                                        moved = true
                                                    }
                                                    if (!change.pressed) {
                                                        upChange = change
                                                    }
                                                }
                                                if (event.changes.none { it.pressed }) break
                                            }
                                            val up = upChange ?: return@awaitEachGesture
                                            val upTime = up.uptimeMillis
                                            if (moved || multiTouch || (upTime - downTime) > 280L) {
                                                lastTapTime = 0L
                                                return@awaitEachGesture
                                            }
                                            val isDoubleTap = lastTapTime > 0L &&
                                                (upTime - lastTapTime) <= viewConfiguration.doubleTapTimeoutMillis &&
                                                (up.position - lastTapPos).getDistance() <= viewConfiguration.touchSlop * 2.5f
                                            if (isDoubleTap) {
                                                val layout = currentTextLayout
                                                val snapshot = currentEditor
                                                if (layout != null && snapshot.text.isNotEmpty()) {
                                                    val offset = layout.getOffsetForPosition(up.position)
                                                    val range = wordRangeAt(snapshot.text, offset)
                                                    if (!range.collapsed) {
                                                        up.consume()
                                                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                                        val updated = snapshot.copy(selection = range)
                                                        changeEditor(updated)
                                                        runCatching { focus.requestFocus() }
                                                        composerScope.launch {
                                                            withFrameNanos { }
                                                            val latest = currentEditor
                                                            val latestLayout = currentTextLayout
                                                            if (!latest.selection.collapsed && latestLayout != null) {
                                                                showWordSelectionMenu(latest, latest.selection, latestLayout)
                                                            }
                                                        }
                                                    }
                                                }
                                                lastTapTime = 0L
                                            } else {
                                                lastTapTime = upTime
                                                lastTapPos = up.position
                                            }
                                        }
                                    },
                                contentAlignment = Alignment.CenterStart,
                            ) {
                                if (prompt.isEmpty()) Text("Ask anything", color = palette.subtext, style = MaterialTheme.typography.bodyLarge)
                                inner()
                            }
                        },
                    )
                    if (!expanded) {
                        IconButton(
                            onClick = { addSheetOpen = true },
                            enabled = attachEnabled || commandsEnabled || referenceEnabled,
                            modifier = Modifier.align(Alignment.CenterStart).size(44.dp),
                        ) {
                            ChatGlyph(ChatIcon.Attach, "Attach files", color = palette.text)
                        }
                        Box(Modifier.align(Alignment.CenterEnd)) {
                            ComposerPrimaryCircleButton(
                                hasContent = hasContent,
                                busy = busy,
                                sendEnabled = sendEnabled,
                                steerSending = steerSending,
                                stopping = stopping,
                                stopEnabled = stopEnabled,
                                modeColor = modeColor,
                                onSend = onSend,
                                onStop = onStop,
                                onVoice = triggerVoice,
                            )
                        }
                    }
                }

                AnimatedVisibility(
                    visible = expanded,
                    enter = expandVertically(animationSpec = tween(220, easing = FastOutSlowInEasing), expandFrom = Alignment.Top) + fadeIn(tween(160)),
                    exit = shrinkVertically(animationSpec = tween(220, easing = FastOutSlowInEasing), shrinkTowards = Alignment.Top) + fadeOut(tween(140)),
                ) {
                    Row(
                        Modifier.fillMaxWidth().then(if (!expanded) Modifier.clearAndSetSemantics {} else Modifier),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Surface(
                            onClick = { addSheetOpen = true },
                            enabled = expanded && (attachEnabled || commandsEnabled || referenceEnabled),
                            color = palette.surface,
                            shape = CircleShape,
                            modifier = Modifier.size(38.dp).semantics { contentDescription = "Attach files" },
                        ) {
                            Box(contentAlignment = Alignment.Center) {
                                ChatGlyph(ChatIcon.Attach, color = palette.text)
                            }
                        }
                        Box(Modifier.weight(1f), contentAlignment = Alignment.CenterStart) {
                            Surface(
                                onClick = onModel,
                                enabled = expanded && modelEnabled,
                                color = palette.surface,
                                shape = RoundedCornerShape(18.dp),
                                modifier = Modifier.heightIn(min = 38.dp).semantics { contentDescription = "Choose model" },
                            ) {
                                Row(
                                    Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    ModelLogo(modelBrand)
                                    Text(
                                        model,
                                        color = modelColor,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        style = MaterialTheme.typography.labelMedium,
                                        modifier = Modifier.weight(1f, fill = false),
                                    )
                                    ChatGlyph(ChatIcon.ChevronDown, color = palette.subtext)
                                }
                            }
                        }
                        ComposerPrimaryCircleButton(
                            hasContent = hasContent,
                            busy = busy,
                            sendEnabled = expanded && sendEnabled,
                            steerSending = steerSending,
                            stopping = stopping,
                            stopEnabled = expanded && stopEnabled,
                            modeColor = modeColor,
                            onSend = onSend,
                            onStop = onStop,
                            onVoice = triggerVoice,
                        )
                    }
                }
            }
        }
    }

    if (addSheetOpen) {
        AddToMessageSheet(
            attachEnabled = attachEnabled,
            workspaceFilesEnabled = workspaceFilesAvailable,
            commandsAvailable = commandsAvailable,
            commandsEnabled = commandsEnabled,
            referencesAvailable = referencesAvailable,
            referenceEnabled = referenceEnabled,
            onPhotos = onPhotos,
            onPhoneFiles = onPhoneFiles,
            onRemoteFiles = onRemoteFiles,
            onWorkspaceFile = ::launchAtMention,
            onSkills = {
                if (commandsAvailable) launchSlashPicker(SlashPickerMode.SKILLS_ONLY)
                else if (referencesAvailable) {
                    manualReferences = true
                    onRefreshReferences()
                    runCatching { focus.requestFocus() }
                }
            },
            onCommands = { launchSlashPicker(SlashPickerMode.COMMANDS_ONLY) },
            onDismiss = { addSheetOpen = false },
        )
    }
}

/**
 * Single compact circular action button on the right of the composer:
 * - Has prompt text or attachments -> Send (↑) in accent/plan pink color (even while busy for follow-up/steer)
 * - Busy with empty prompt -> Stop/Pause in red
 * - Idle with empty prompt -> Voice mic
 */
@Composable
private fun ComposerPrimaryCircleButton(
    hasContent: Boolean,
    busy: Boolean,
    sendEnabled: Boolean,
    steerSending: Boolean,
    stopping: Boolean,
    stopEnabled: Boolean,
    modeColor: Color,
    onSend: () -> Unit,
    onStop: () -> Unit,
    onVoice: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val (description, containerColor, contentColor, enabled, onClick) = when {
        hasContent -> arrayOf(
            if (busy) "Send follow-up" else "Send message",
            if (sendEnabled) modeColor else palette.surface,
            if (sendEnabled) palette.base else palette.subtext,
            sendEnabled,
            onSend,
        )
        busy -> arrayOf(
            "Stop response",
            if (stopEnabled && !stopping) palette.danger else palette.danger.copy(alpha = 0.7f),
            palette.base,
            stopEnabled && !stopping,
            onStop,
        )
        else -> arrayOf(
            "Voice input",
            palette.surface,
            palette.text,
            true,
            onVoice,
        )
    }
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectIsPressedAsState()
    val resolvedEnabled = enabled as Boolean
    val resolvedContainer = containerColor as Color
    val activeContainer = if (pressed && resolvedEnabled) pressedContainerColor(resolvedContainer, palette) else resolvedContainer
    @Suppress("UNCHECKED_CAST")
    Box(
        Modifier.size(48.dp)
            .clickable(
                interactionSource = interaction,
                indication = null,
                enabled = resolvedEnabled,
                role = Role.Button,
                onClick = onClick as () -> Unit,
            )
            .semantics { contentDescription = description as String },
        contentAlignment = Alignment.Center,
    ) {
        Surface(
            color = activeContainer,
            contentColor = contentColor as Color,
            shape = CircleShape,
            modifier = Modifier.size(40.dp),
        ) {
            Box(contentAlignment = Alignment.Center) {
                when {
                    hasContent && steerSending -> CircularProgressIndicator(
                        Modifier.size(18.dp).semantics { contentDescription = "Sending follow-up" },
                        strokeWidth = 2.dp,
                        color = palette.base,
                    )
                    hasContent -> ChatGlyph(ChatIcon.Send)
                    busy && stopping -> CircularProgressIndicator(
                        Modifier.size(18.dp).semantics { contentDescription = "Stopping" },
                        strokeWidth = 2.dp,
                        color = palette.base,
                    )
                    busy -> ChatGlyph(ChatIcon.Stop)
                    else -> ChatGlyph(ChatIcon.Mic)
                }
            }
        }
    }
}
