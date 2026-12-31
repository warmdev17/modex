package dev.modex

import android.app.Activity
import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.speech.RecognizerIntent
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.content.ReceiveContentListener
import androidx.compose.foundation.content.consume
import androidx.compose.foundation.content.contentReceiver
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.input.TextFieldLineLimits
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.PointerInputChange
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.LocalTextToolbar
import androidx.compose.ui.platform.TextToolbarStatus
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

internal class ComposerTextSync(initialText: String, initialSelection: TextRange = TextRange(initialText.length)) {
    var lastText: String = initialText
    var lastSelection: TextRange = initialSelection
    private val pendingEchoes = ArrayDeque<String>()

    fun recordLocalEmit(text: String, selection: TextRange) {
        lastText = text
        lastSelection = selection
        pendingEchoes.addLast(text)
        while (pendingEchoes.size > 32) pendingEchoes.removeFirst()
    }

    fun applyExternal(externalPrompt: String) {
        pendingEchoes.clear()
        lastText = externalPrompt
        lastSelection = TextRange(externalPrompt.length)
    }

    fun shouldApplyExternal(externalPrompt: String, currentFieldText: String): Boolean {
        if (externalPrompt == currentFieldText) {
            pendingEchoes.clear()
            return false
        }
        val echoIndex = pendingEchoes.indexOf(externalPrompt)
        if (echoIndex >= 0) {
            repeat(echoIndex + 1) { pendingEchoes.removeFirst() }
            return false
        }
        pendingEchoes.clear()
        lastText = externalPrompt
        lastSelection = TextRange(externalPrompt.length)
        return true
    }
}

/**
 * Unconditional mutable callback holder updated on every composition so effects never hold a stale
 * Kotlin local function reference (whose `equals` ignores captured variables under `rememberUpdatedState`).
 */
private class ComposerCallbacks(
    var activeDraftKey: String,
    var onChange: (String, PromptReference?) -> Unit,
    var attachEnabled: Boolean,
    var attachmentWorking: Boolean,
    var onPasteImages: (List<Uri>, String?, Any?) -> Unit,
    var onSend: (String) -> Boolean,
    var queueMode: Boolean = false,
    var onEnqueueFollowUp: ((String) -> Boolean)? = null,
)

internal fun isCompactLandscapeHeight(screenHeightDp: Int, screenWidthDp: Int): Boolean =
    screenHeightDp in 1..499 && screenWidthDp > screenHeightDp

internal fun shouldShowCollapsedComposerStatusBar(
    @Suppress("UNUSED_PARAMETER") runningAgents: Int,
    modeNeedsSurface: Boolean,
): Boolean = modeNeedsSurface

internal fun computeComposerExpanded(
    fieldFocused: Boolean,
    hadKeyboard: Boolean,
    keyboardVisible: Boolean,
    imeTargetVisible: Boolean,
    sawImeTarget: Boolean,
    keepExpandedForPicker: Boolean,
    hasExtraPanels: Boolean,
): Boolean {
    val activeImeVisible = if (sawImeTarget) imeTargetVisible else keyboardVisible
    val imeClosing = hadKeyboard && !activeImeVisible
    return (fieldFocused && !imeClosing) || activeImeVisible || keepExpandedForPicker || hasExtraPanels
}

@Composable
private fun ComposerModePill(
    modeId: String,
    label: String,
    isPlan: Boolean,
    isError: Boolean,
    changing: Boolean,
    enabled: Boolean,
    stateDesc: String,
    onClick: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val uiStyle = LocalModexUiStyle.current
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val accentTint = when {
        isError -> palette.danger
        isPlan -> palette.planAccent
        else -> null
    }
    val baseFill = if (accentTint != null) {
        if (uiStyle == ModexUiStyle.GLASSY) {
            androidx.compose.ui.graphics.lerp(palette.mantle, accentTint, if (palette.isDark) 0.16f else 0.12f)
        } else {
            accentTint.copy(alpha = if (palette.isDark) 0.16f else 0.12f)
        }
    } else {
        palette.surface
    }
    val bg = modexGlassInnerControlColor(baseFill, palette, accent = accentTint)
    val iconColor = when {
        !enabled -> palette.subtext.copy(alpha = 0.65f)
        isError -> palette.danger
        isPlan -> palette.planAccent
        modeId.trim().equals("auto", ignoreCase = true) -> palette.accent
        else -> palette.text
    }
    val activeBg = if (pressed && enabled) pressedContainerColor(bg, palette) else bg
    Box(
        Modifier
            .size(48.dp)
            .clickable(
                interactionSource = interaction,
                indication = null,
                enabled = enabled,
                role = Role.Button,
                onClick = onClick,
            )
            .semantics {
                contentDescription = label
                stateDescription = stateDesc
            },
        contentAlignment = Alignment.Center,
    ) {
        Box(
            modifier = Modifier
                .size(40.dp)
                .clip(CircleShape)
                .background(activeBg, CircleShape)
                .modexGlassSheen(CircleShape, palette, strong = false),
            contentAlignment = Alignment.Center,
        ) {
            when {
                changing -> CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 1.8.dp, color = palette.subtext)
                isError -> ChatGlyph(ChatIcon.Error, color = palette.danger, glyphSize = 18.dp)
                else -> ChatGlyph(executionModeIcon(modeId), color = iconColor, glyphSize = 18.dp)
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class, ExperimentalFoundationApi::class)
@Composable
internal fun PromptComposer(
    prompt: String, onChange: (String, PromptReference?) -> Unit, busy: Boolean, model: String, modelEnabled: Boolean, onModel: () -> Unit, enabled: Boolean,
    modifier: Modifier = Modifier,
    modelLoading: Boolean = false,
    attachments: List<Attachment>, attachmentWorking: Boolean, attachmentProgress: String, attachmentError: String,
    attachmentProgressFraction: Float? = null,
    onCancelUpload: (() -> Unit)? = null,
    showDismissAttachmentError: Boolean = true,
    onClearAttachmentError: () -> Unit = {},
    sendOriginalMedia: Boolean = false,
    onToggleSendOriginalMedia: (Boolean) -> Unit = {},
    voiceLanguage: VoiceLanguage = LocalVoiceLanguage.current,
    onChangeVoiceLanguage: (VoiceLanguage) -> Unit = {},
    attachEnabled: Boolean, removeEnabled: Boolean, onPhotos: () -> Unit, onPhoneFiles: () -> Unit, onRemoteFiles: () -> Unit,
    onPasteImages: (List<Uri>, String?, Any?) -> Unit = { _, _, _ -> },
    onRemove: (String) -> Unit,
    loadAttachment: suspend (Attachment) -> java.io.File, onPreview: (Attachment) -> Unit,
    onPreviewGallery: ((Attachment, List<Attachment>) -> Unit)? = null,
    modelBrand: ModelBrand, modelColor: Color, focus: FocusRequester, steerSending: Boolean, stopping: Boolean, stopEnabled: Boolean, onStop: () -> Unit,
    nativeCommands: List<NativeCommand>, commandsLoading: Boolean, commandsStatus: String, onRefreshCommands: () -> Unit,
    commandsAvailable: Boolean, commandsEnabled: Boolean,
    draftKey: String, referenceCatalog: ReferenceCatalog, referencesLoading: Boolean, referenceStatus: String,
    referencesAvailable: Boolean, referenceEnabled: Boolean, chosenReferences: List<PromptReference>,
    onRefreshReferences: () -> Unit,
    onRemoveReference: ((PromptReference) -> Unit)? = null,
    onClearBrowserTabs: (() -> Unit)? = null,
    pickedElements: List<PickedBrowserElement> = emptyList(),
    onRemovePickedElement: (String) -> Unit = {},
    workspaceFilesAvailable: Boolean, workspaceFiles: List<WorkspaceFile>, workspaceFilesLoading: Boolean,
    workspaceFilesStatus: String, onQueryWorkspaceFiles: (String) -> Unit, onAttachWorkspaceFile: (WorkspaceFile) -> Unit,
    suggestionsEnabled: Boolean, mode: String, modeChanging: Boolean, modeUncertain: Boolean, showMode: Boolean, modeEnabled: Boolean,
    modeNeedsCollapsedSurface: Boolean = false,
    pickerOpen: Boolean = false,
    addSheetOpen: Boolean? = null,
    onAddSheetOpenChange: ((Boolean) -> Unit)? = null,
    onPrepareComposerPicker: () -> Unit = {},
    onSuppressKeyboardRestore: () -> Unit = {},
    agyModeControl: (@Composable (Boolean) -> Unit)?,
    onMode: (String) -> Unit, onModeRefresh: () -> Unit,
    agentCount: Int?, onAgentActivity: () -> Unit, agentLabel: String,
    onSnippets: (() -> Unit)? = null,
    queuedFollowUps: List<QueuedFollowUp> = emptyList(),
    followUpQueuePaused: Boolean = false,
    canQueueFollowUp: Boolean = false,
    queueEnabled: Boolean = false,
    queueCanDispatchNow: Boolean = false,
    onEnqueueFollowUp: ((String) -> Boolean)? = null,
    onMoveQueuedFollowUp: ((String, Int) -> Unit)? = null,
    onRemoveQueuedFollowUp: ((String) -> Unit)? = null,
    onToggleFollowUpQueuePaused: (() -> Unit)? = null,
    onEditQueuedFollowUp: ((String) -> Unit)? = null,
    onClearQueuedFollowUps: (() -> Unit)? = null,
    onDispatchNextFollowUp: (() -> Unit)? = null,
    onDockedHeightChanged: ((Int) -> Unit)? = null,
    dockedBannerSlot: (@Composable () -> Unit)? = null,
    draftExternalRevision: Long = 0L,
    onSend: (String) -> Boolean,
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val appLang = LocalAppLanguage.current
    val markdownOutput = remember(palette, syntax) { MarkdownComposerOutputTransformation(palette, syntax) }
    var localAddSheetOpen by remember { mutableStateOf(false) }
    val effectiveAddSheetOpen = addSheetOpen ?: localAddSheetOpen
    val setAddSheetOpen: (Boolean) -> Unit = { open ->
        if (onAddSheetOpenChange != null) onAddSheetOpenChange(open) else localAddSheetOpen = open
    }
    var addSheetFromExpanded by remember { mutableStateOf(false) }
    val keepExpandedForPicker = pickerOpen || (effectiveAddSheetOpen && addSheetFromExpanded)
    val textState = remember(draftKey) { TextFieldState(initialText = prompt, initialSelection = TextRange(prompt.length)) }
    val textSync = remember(draftKey) { ComposerTextSync(prompt) }
    val currentText = textState.text.toString()
    val currentSelection = textState.selection
    val callbacks = remember { ComposerCallbacks(draftKey, onChange, attachEnabled, attachmentWorking, onPasteImages, onSend) }.apply {
        this.activeDraftKey = draftKey
        this.onChange = onChange
        this.attachEnabled = attachEnabled
        this.attachmentWorking = attachmentWorking
        this.onPasteImages = onPasteImages
        this.onSend = onSend
        this.onEnqueueFollowUp = onEnqueueFollowUp
    }
    var fieldFocused by remember { mutableStateOf(false) }
    var dismissedAt by remember(draftKey) { mutableStateOf<Pair<String, Int>?>(null) }
    var dismissedSlash by remember(draftKey) { mutableStateOf<Pair<String, Int>?>(null) }
    var manualSlashMode by remember(draftKey) { mutableStateOf(SlashPickerMode.NONE) }
    var manualReferences by remember(draftKey) { mutableStateOf(false) }
    var voiceNotice by remember(draftKey) { mutableStateOf("") }

    var lastExternalRevision by remember(draftKey) { mutableLongStateOf(draftExternalRevision) }
    LaunchedEffect(prompt, draftKey, draftExternalRevision) {
        val forcedExternal = draftExternalRevision != lastExternalRevision
        lastExternalRevision = draftExternalRevision
        val current = textState.text.toString()
        val apply = if (forcedExternal) {
            textSync.applyExternal(prompt)
            current != prompt
        } else {
            textSync.shouldApplyExternal(prompt, current)
        }
        if (apply) {
            textState.edit {
                replace(0, length, prompt)
                selection = TextRange(prompt.length)
            }
        }
    }

    LaunchedEffect(draftKey) {
        snapshotFlow { textState.text.toString() to textState.selection }.collect { (text, sel) ->
            if (callbacks.activeDraftKey != draftKey) return@collect
            if (text != textSync.lastText || sel != textSync.lastSelection) {
                val textChanged = text != textSync.lastText
                dismissedAt = null
                dismissedSlash = null
                voiceNotice = ""
                if (textChanged) {
                    textSync.recordLocalEmit(text, sel)
                    callbacks.onChange(text, null)
                } else {
                    textSync.lastSelection = sel
                }
            }
        }
    }

    fun updateEditor(text: String, selection: TextRange, reference: PromptReference? = null) {
        val clamped = TextRange(selection.start.coerceIn(0, text.length), selection.end.coerceIn(0, text.length))
        if (text != textState.text.toString() || clamped != textState.selection) {
            dismissedAt = null
            dismissedSlash = null
            voiceNotice = ""
        }
        textSync.recordLocalEmit(text, clamped)
        textState.edit {
            replace(0, length, text)
            this.selection = clamped
        }
        callbacks.onChange(text, reference)
    }

    val triggerSend: () -> Unit = {
        val liveText = textState.text.toString()
        if (liveText != textSync.lastText) {
            textSync.recordLocalEmit(liveText, textState.selection)
            callbacks.onChange(liveText, null)
        }
        val accepted = if (callbacks.queueMode && callbacks.onEnqueueFollowUp != null) {
            callbacks.onEnqueueFollowUp!!.invoke(liveText)
        } else {
            callbacks.onSend(liveText)
        }
        if (accepted) {
            updateEditor("", TextRange(0))
            onClearBrowserTabs?.invoke()
        }
    }
    val triggerQueueFromPopover: () -> Unit = {
        val liveText = textState.text.toString()
        if (liveText != textSync.lastText) {
            textSync.recordLocalEmit(liveText, textState.selection)
            callbacks.onChange(liveText, null)
        }
        if (callbacks.onEnqueueFollowUp?.invoke(liveText) == true) {
            updateEditor("", TextRange(0))
            onClearBrowserTabs?.invoke()
        }
    }

    val currentDraftKey by rememberUpdatedState(draftKey)
    var pendingVoiceDraftKey by remember { mutableStateOf<String?>(null) }

    val voiceLauncher = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val originDraftKey = pendingVoiceDraftKey
        pendingVoiceDraftKey = null
        if (originDraftKey != null && originDraftKey != currentDraftKey) {
            return@rememberLauncherForActivityResult
        }
        if (result.resultCode == Activity.RESULT_OK) {
            val spoken = result.data?.getStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS)?.firstOrNull()?.trim().orEmpty()
            if (spoken.isNotBlank()) {
                voiceNotice = ""
                val base = textState.text.toString()
                val next = appendVoiceTranscript(base, spoken)
                updateEditor(next, TextRange(next.length))
                runCatching { focus.requestFocus() }
            } else {
                voiceNotice = trNow("Didn't catch any speech.", "Không nghe rõ giọng nói.", appLang)
            }
        }
    }

    val triggerVoice: () -> Unit = {
        voiceNotice = ""
        pendingVoiceDraftKey = currentDraftKey
        val intent = buildVoiceRecognizerIntent(
            promptText = trNow("Speak your prompt", "Nói lời nhắc của bạn", appLang),
            voiceLanguage = voiceLanguage,
            appLang = appLang,
        )
        runCatching { voiceLauncher.launch(intent) }
            .onFailure {
                pendingVoiceDraftKey = null
                voiceNotice = trNow("Voice input is unavailable on this device.", "Nhập bằng giọng nói không khả dụng trên thiết bị này.", appLang)
            }
    }

    val atQuery = referenceQuery(currentText, currentSelection.start, currentSelection.end)
    val slashQuery = if (commandsAvailable) nativeCommandQuery(currentText, currentSelection.start, currentSelection.end) else null

    // If the user removes the leading `/`, reset manual Skills/Commands override so normal `/` returns to Commands only.
    LaunchedEffect(slashQuery) {
        if (slashQuery == null && manualSlashMode != SlashPickerMode.NONE) {
            manualSlashMode = SlashPickerMode.NONE
        }
    }

    val activeSlashMode = when {
        !suggestionsEnabled || !commandsEnabled -> SlashPickerMode.NONE
        slashQuery == null -> SlashPickerMode.NONE
        dismissedSlash == (currentText to currentSelection.start) -> SlashPickerMode.NONE
        manualSlashMode != SlashPickerMode.NONE -> manualSlashMode
        fieldFocused -> SlashPickerMode.COMMANDS_ONLY // Direct `/` typing shows ONLY commands, never skills.
        else -> SlashPickerMode.NONE
    }
    val showCommandsPicker = activeSlashMode != SlashPickerMode.NONE

    val atActive = suggestionsEnabled && atQuery != null && dismissedAt != (currentText to currentSelection.start) && (fieldFocused || manualReferences)
    val showWorkspacePicker = workspaceFilesAvailable && atActive && !showCommandsPicker
    val showReferencesPicker = !showWorkspacePicker && suggestionsEnabled && referenceEnabled && (manualReferences || (fieldFocused && atQuery != null && dismissedAt != (currentText to currentSelection.start))) && !showCommandsPicker

    fun closeCommands() {
        manualSlashMode = SlashPickerMode.NONE
        dismissedSlash = textState.text.toString() to textState.selection.start
    }
    fun closeAt() {
        manualReferences = false
        dismissedAt = textState.text.toString() to textState.selection.start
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

    fun launchSlashPicker(mode: SlashPickerMode) {
        val (text, cursor) = spawnLeadingSlash(textState.text.toString())
        manualSlashMode = mode
        dismissedSlash = null
        updateEditor(text, TextRange(cursor))
        onRefreshCommands()
        runCatching { focus.requestFocus() }
    }

    fun launchAtMention() {
        val cur = textState.text.toString()
        val sel = textState.selection
        val start = sel.min
        val end = sel.max
        val marker = (if (start > 0 && !cur[start - 1].isWhitespace()) " " else "") + "@"
        updateEditor(cur.replaceRange(start, end, marker), TextRange(start + marker.length))
        runCatching { focus.requestFocus() }
    }

    val focusManager = LocalFocusManager.current
    val composerScope = rememberCoroutineScope()
    val context = LocalContext.current
    val haptic = LocalHapticFeedback.current
    val textToolbar = LocalTextToolbar.current
    val hasBrowserTabRef = chosenReferences.any { it.kind == "browser_tab" }
    val hasPickedElements = pickedElements.isNotEmpty()
    val hasContent = currentText.isNotBlank() || prompt.isNotBlank() || attachments.isNotEmpty() || hasBrowserTabRef || hasPickedElements
    val hasQueueableContent = currentText.trim().isNotEmpty() || attachments.isNotEmpty() || hasBrowserTabRef || hasPickedElements
    val queueMode = busy && !enabled && canQueueFollowUp && onEnqueueFollowUp != null && hasQueueableContent
    callbacks.queueMode = queueMode
    val sendEnabled = if (queueMode) queueEnabled else (enabled && hasContent)
    val showQueueInPopover = busy && !queueMode && canQueueFollowUp && onEnqueueFollowUp != null && hasQueueableContent
    val showInlineQueueButton = showQueueInPopover && queueEnabled
    val density = LocalDensity.current
    val imeInsets = WindowInsets.ime
    val imeTargetInsets = WindowInsets.imeAnimationTarget
    val keyboardVisible by remember(imeInsets, density) { derivedStateOf { imeInsets.getBottom(density) > 0 } }
    val imeTargetVisible by remember(imeTargetInsets, density) { derivedStateOf { imeTargetInsets.getBottom(density) > 0 } }
    var hadKeyboard by remember(draftKey) { mutableStateOf(false) }
    var sawImeTarget by remember { mutableStateOf(false) }
    LaunchedEffect(keyboardVisible, imeTargetVisible) {
        if (imeTargetVisible) sawImeTarget = true
        val activeIme = if (sawImeTarget) imeTargetVisible else keyboardVisible
        if (activeIme) {
            hadKeyboard = true
        } else if (hadKeyboard) {
            hadKeyboard = false
            if (fieldFocused && !showCommandsPicker && !showWorkspacePicker && !showReferencesPicker && !keepExpandedForPicker) {
                focusManager.clearFocus()
            }
        }
    }
    LaunchedEffect(currentSelection, fieldFocused) {
        if (currentSelection.collapsed || !fieldFocused) {
            if (textToolbar.status == TextToolbarStatus.Shown) textToolbar.hide()
        }
    }

    fun clipDescriptionMimeTypes(description: ClipDescription?): List<String> =
        if (description == null) emptyList() else (0 until description.mimeTypeCount).mapNotNull { description.getMimeType(it) }

    fun clipboardHasImage(): Boolean {
        val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return false
        if (!clipboard.hasPrimaryClip()) return false
        return hasClipboardImageDescription(clipDescriptionMimeTypes(clipboard.primaryClipDescription))
    }

    fun extractSafeImageUris(clip: ClipData?): Pair<List<Uri>, String?> {
        if (clip == null) return emptyList<Uri>() to null
        val clipMimes = clipDescriptionMimeTypes(clip.description)
        val fallbackMime = clipMimes.firstOrNull { imageExtensionForMime(it) != null }
        val resolver = context.contentResolver
        val out = mutableListOf<Uri>()
        for (i in 0 until clip.itemCount) {
            val uri = clip.getItemAt(i)?.uri ?: continue
            val resolvedMime = runCatching { resolver.getType(uri) }.getOrNull()
            if (isSafeClipboardImageUri(uri.scheme, resolvedMime, clipMimes, uri.lastPathSegment)) {
                out += uri
            }
        }
        return out to fallbackMime
    }

    fun handlePastedImages(uris: List<Uri>, fallbackMime: String?, keepAlive: Any?) {
        if (uris.isEmpty()) return
        if (!callbacks.attachEnabled) {
            voiceNotice = trNow(
                "Image attachments are unavailable in this conversation.",
                "Tệp ảnh đính kèm không khả dụng trong cuộc trò chuyện này.",
            )
            return
        }
        voiceNotice = ""
        callbacks.onPasteImages(uris, fallbackMime, keepAlive)
    }

    fun pasteImagesFromClipboard() {
        val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return
        val (uris, fallbackMime) = extractSafeImageUris(clipboard.primaryClip)
        if (uris.isEmpty()) {
            voiceNotice = trNow("No image found on clipboard.", "Không tìm thấy ảnh trong khay nhớ tạm.")
            return
        }
        handlePastedImages(uris, fallbackMime, null)
    }

    val receiveContentListener = remember(context, draftKey) {
        ReceiveContentListener { transferableContent ->
            val clip = transferableContent.clipEntry.clipData
            val clipMimes = clipDescriptionMimeTypes(clip.description)
            val fallbackMime = clipMimes.firstOrNull { imageExtensionForMime(it) != null }
            val resolver = context.contentResolver
            val imageUris = mutableListOf<Uri>()
            val remaining = transferableContent.consume { item ->
                val uri = item.uri
                val resolvedMime = uri?.let { runCatching { resolver.getType(it) }.getOrNull() }
                if (uri != null && isSafeClipboardImageUri(uri.scheme, resolvedMime, clipMimes, uri.lastPathSegment)) {
                    imageUris += uri
                    true
                } else {
                    false
                }
            }
            if (imageUris.isNotEmpty()) {
                handlePastedImages(imageUris, fallbackMime, transferableContent)
            }
            remaining
        }
    }

    val expanded = computeComposerExpanded(
        fieldFocused = fieldFocused,
        hadKeyboard = hadKeyboard,
        keyboardVisible = keyboardVisible,
        imeTargetVisible = imeTargetVisible,
        sawImeTarget = sawImeTarget,
        keepExpandedForPicker = keepExpandedForPicker,
        hasExtraPanels = attachments.isNotEmpty() || chosenReferences.isNotEmpty() || pickedElements.isNotEmpty() ||
            showCommandsPicker || showWorkspacePicker || showReferencesPicker ||
            attachmentWorking || attachmentError.isNotEmpty(),
    )
    val control = modeControl(mode, modeUncertain, modeChanging)
    val modeColor = if (mode == "plan") palette.planAccent else palette.accent
    var textLayout by remember(draftKey) { mutableStateOf<TextLayoutResult?>(null) }
    var textCoords by remember(draftKey) { mutableStateOf<LayoutCoordinates?>(null) }
    val currentTextLayout by rememberUpdatedState(textLayout)
    val currentTextCoords by rememberUpdatedState(textCoords)
    fun showWordSelectionMenu(snapshotText: String, range: TextRange, layout: TextLayoutResult) {
        val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
        val origin = currentTextCoords?.positionInRoot() ?: Offset.Zero
        val startBox = layout.getBoundingBox(range.start.coerceIn(0, (snapshotText.length - 1).coerceAtLeast(0)))
        val endBox = layout.getBoundingBox((range.end - 1).coerceIn(0, (snapshotText.length - 1).coerceAtLeast(0)))
        val rect = Rect(
            left = origin.x + minOf(startBox.left, endBox.left),
            top = origin.y + minOf(startBox.top, endBox.top),
            right = origin.x + maxOf(startBox.right, endBox.right),
            bottom = origin.y + maxOf(startBox.bottom, endBox.bottom),
        )
        textToolbar.showMenu(
            rect = rect,
            onCopyRequested = {
                val curText = textState.text.toString()
                val curSel = textState.selection
                if (!curSel.collapsed) {
                    clipboard.setPrimaryClip(ClipData.newPlainText("Prompt", curText.substring(curSel.min, curSel.max)))
                }
                textToolbar.hide()
            },
            onCutRequested = {
                val curText = textState.text.toString()
                val curSel = textState.selection
                if (!curSel.collapsed) {
                    val start = curSel.min
                    val end = curSel.max
                    clipboard.setPrimaryClip(ClipData.newPlainText("Prompt", curText.substring(start, end)))
                    val nextText = curText.removeRange(start, end)
                    updateEditor(nextText, TextRange(start))
                }
                textToolbar.hide()
            },
            onPasteRequested = {
                val clip = clipboard.primaryClip
                val (imageUris, fallbackMime) = extractSafeImageUris(clip)
                if (imageUris.isNotEmpty()) {
                    handlePastedImages(imageUris, fallbackMime, null)
                }
                val clipText = if (clip != null && clip.itemCount > 0) {
                    val item = clip.getItemAt(0)
                    if (imageUris.isNotEmpty()) item.text?.toString().orEmpty()
                    else item.coerceToText(context)?.toString().orEmpty()
                } else ""
                if (clipText.isNotEmpty()) {
                    val curText = textState.text.toString()
                    val curSel = textState.selection
                    val start = curSel.min
                    val end = curSel.max
                    val nextText = curText.replaceRange(start, end, clipText)
                    updateEditor(nextText, TextRange(start + clipText.length))
                }
                textToolbar.hide()
            },
            onSelectAllRequested = {
                val curText = textState.text.toString()
                textState.edit { selection = TextRange(0, curText.length) }
            },
        )
    }

    val containerSize = rememberContainerDpSize()
    val compactLandscape = isCompactLandscapeHeight(containerSize.height.value.toInt(), containerSize.width.value.toInt())
    val modeAvailable = modeEnabled && control.enabled
    val modeStateDesc = if (mode == "plan") {
        tr("Plan mode enabled", "Đã bật chế độ Plan")
    } else if (mode == "default") {
        tr("Default mode enabled", "Đã bật chế độ mặc định")
    } else {
        tr("Mode unavailable", "Chế độ không khả dụng")
    }
    val modeLabel = when (control.label) {
        "Changing mode…" -> tr("Changing mode…", "Đang đổi chế độ…")
        "Mode unknown · Refresh" -> tr("Mode unknown · Refresh", "Chưa rõ chế độ · Làm mới")
        "Plan" -> tr("Plan", "Plan")
        "Default" -> tr("Default", "Mặc định")
        "Enable Plan" -> tr("Enable Plan", "Bật Plan")
        else -> control.label
    }
    val activeRunningAgents = agentCount ?: 0
    val showStatusStrip = shouldShowCollapsedComposerStatusBar(
        runningAgents = if (compactLandscape) 0 else activeRunningAgents,
        modeNeedsSurface = !expanded && modeNeedsCollapsedSurface && (showMode || agyModeControl != null),
    )

    val uiStyle = LocalModexUiStyle.current
    Column(modifier.fillMaxWidth()) {
        // Transient inline popovers sit outside the measured docked container so opening / or @
        // never jumps the transcript clearance upward.
        if (showCommandsPicker) {
            Box(Modifier.weight(1f, fill = false).heightIn(max = 260.dp).modexSymmetricCutoutHorizontalPadding().padding(horizontal = 12.dp)) {
                NativeCommandPicker(
                    commands = nativeCommands,
                    mode = activeSlashMode,
                    loading = commandsLoading,
                    status = commandsStatus,
                    onRefresh = onRefreshCommands,
                    onDismiss = { closeCommands() },
                    onSelect = { command ->
                        val text = insertNativeCommand(textState.text.toString(), command.name)
                        manualSlashMode = SlashPickerMode.NONE
                        updateEditor(text, TextRange(text.length))
                        runCatching { focus.requestFocus() }
                    },
                    inlineQuery = slashQuery.orEmpty(),
                )
            }
        }
        if (showWorkspacePicker) {
            val activeAt = atQuery
            Box(Modifier.weight(1f, fill = false).heightIn(max = 260.dp).modexSymmetricCutoutHorizontalPadding().padding(horizontal = 12.dp)) {
                WorkspaceFilePicker(
                    files = workspaceFiles,
                    loading = workspaceFilesLoading,
                    status = workspaceFilesStatus,
                    query = activeAt.query,
                    references = if (referencesAvailable) referenceCatalog.entries else emptyList(),
                    onRefresh = { onQueryWorkspaceFiles(activeAt.query) },
                    onDismiss = { closeAt() },
                    onSelectFile = { file ->
                        onAttachWorkspaceFile(file)
                        val (text, cursor) = insertWorkspaceFileMention(textState.text.toString(), activeAt, file.relative)
                        updateEditor(text, TextRange(cursor.coerceAtMost(text.length)))
                        runCatching { focus.requestFocus() }
                    },
                    onSelectReference = if (referencesAvailable) ({ reference ->
                        val (text, cursor) = if (reference.kind == "browser_tab") {
                            stripReferenceQuery(textState.text.toString(), activeAt)
                        } else {
                            insertReference(textState.text.toString(), activeAt, reference)
                        }
                        manualReferences = false
                        updateEditor(text, TextRange(cursor.coerceAtMost(text.length)), reference)
                        runCatching { focus.requestFocus() }
                    }) else null,
                )
            }
        }
        if (showReferencesPicker) {
            Box(Modifier.weight(1f, fill = false).heightIn(max = 260.dp).modexSymmetricCutoutHorizontalPadding().padding(start = 12.dp, end = 12.dp, bottom = 8.dp)) {
                ReferencePicker(
                    referenceCatalog, atQuery?.query.orEmpty(), referencesLoading, referenceStatus, chosenReferences, onRefreshReferences,
                    onDismiss = { closeAt() },
                    onSelect = { reference ->
                        val curSel = textState.selection
                        val range = atQuery ?: ReferenceQuery(curSel.min, curSel.max, "")
                        val (text, cursor) = if (reference.kind == "browser_tab") {
                            stripReferenceQuery(textState.text.toString(), range)
                        } else {
                            insertReference(textState.text.toString(), range, reference)
                        }
                        manualReferences = false
                        updateEditor(text, TextRange(cursor), reference)
                        runCatching { focus.requestFocus() }
                    },
                )
            }
        }

        // Transient upload error & voice hint pills float above the measured dock so they never
        // bounce the composer text input or jump transcript bottom clearance.
        if (expanded && attachmentError.isNotEmpty()) {
            val errorShape = RoundedCornerShape(14.dp)
            Surface(
                shape = errorShape,
                color = modexFloatingGlassOverlayColor(palette.mantle, palette),
                border = modexGlassBorder(palette, accent = palette.danger.copy(alpha = 0.45f)),
                modifier = Modifier
                    .fillMaxWidth()
                    .modexSymmetricCutoutHorizontalPadding()
                    .padding(horizontal = 12.dp)
                    .padding(bottom = 6.dp)
                    .blockSidebarSwipe(),
            ) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .modexGlassSheen(errorShape, palette, strong = true)
                        .padding(start = 12.dp, end = if (showDismissAttachmentError) 0.dp else 12.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Text(
                        attachmentError,
                        Modifier.weight(1f).padding(vertical = 8.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.danger,
                    )
                    if (showDismissAttachmentError) {
                        IconButton(onClick = onClearAttachmentError, modifier = Modifier.size(48.dp)) {
                            ChatGlyph(ChatIcon.Close, tr("Dismiss upload error", "Đóng lỗi tải tệp"), color = palette.subtext)
                        }
                    }
                }
            }
        }
        if (voiceNotice.isNotEmpty()) {
            val noticeShape = CircleShape
            Surface(
                shape = noticeShape,
                color = modexFloatingGlassOverlayColor(palette.mantle, palette),
                border = modexGlassBorder(palette),
                modifier = Modifier
                    .modexSymmetricCutoutHorizontalPadding()
                    .padding(horizontal = 12.dp)
                    .padding(bottom = 6.dp)
                    .blockSidebarSwipe(),
            ) {
                Text(
                    voiceNotice,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                    modifier = Modifier
                        .modexGlassSheen(noticeShape, palette, strong = true)
                        .padding(horizontal = 12.dp, vertical = 6.dp)
                        .semantics { liveRegion = LiveRegionMode.Polite },
                )
            }
        }

        // Measured docked bottom area: progressive Liquid Glass blur curtain in GLASSY when native
        // backdrop blur is active; opaque base slab in BASIC so no text peeks through rounded corners.
        val liquidGlassActive = uiStyle == ModexUiStyle.GLASSY && LocalLiquidGlassBackdrop.current?.active == true
        Column(
            Modifier
                .fillMaxWidth()
                .onSizeChanged { onDockedHeightChanged?.invoke(it.height) }
                .then(
                    when {
                        uiStyle == ModexUiStyle.BASIC -> Modifier.background(palette.base)
                        liquidGlassActive -> Modifier.modexLiquidGlassEdgeCurtain(
                            fromTop = false,
                            blurRadius = 18.dp,
                            subtle = true,
                            edgeBleed = 14.dp,
                        )
                        else -> Modifier
                    },
                )
                .padding(bottom = if (compactLandscape) 4.dp else 10.dp),
        ) {
            Column(Modifier.fillMaxWidth().modexSymmetricCutoutHorizontalPadding()) {
            dockedBannerSlot?.invoke()
            Column(Modifier.fillMaxWidth().padding(horizontal = 12.dp)) {
                // Active status strip: completely hidden (0 dp) when idle in Default mode.
                // Running subagent pills sit in the top bar instead of pushing the transcript up.
                if (showStatusStrip) {
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .padding(bottom = if (compactLandscape) 4.dp else 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        if (!expanded && modeNeedsCollapsedSurface) {
                            if (agyModeControl != null) {
                                agyModeControl(!expanded)
                            } else if (showMode) {
                                ComposerModePill(
                                    modeId = mode,
                                    label = modeLabel,
                                    isPlan = mode == "plan",
                                    isError = control.refresh,
                                    changing = modeChanging,
                                    enabled = modeAvailable,
                                    stateDesc = modeStateDesc,
                                    onClick = { if (control.refresh) onModeRefresh() else onMode(control.target) },
                                )
                            }
                        }
                    }
                }

                // Follow-up prompt queue strip (flat tonal DESIGN.md container above composer pill)
                if (queuedFollowUps.isNotEmpty()) {
                    ComposerFollowUpQueueStrip(
                        items = queuedFollowUps,
                        paused = followUpQueuePaused,
                        canDispatchNow = queueCanDispatchNow,
                        onTogglePause = onToggleFollowUpQueuePaused,
                        onDispatchNext = { onDispatchNextFollowUp?.invoke() },
                        onMove = onMoveQueuedFollowUp,
                        onEdit = { id -> onEditQueuedFollowUp?.invoke(id) },
                        onRemove = { id -> onRemoveQueuedFollowUp?.invoke(id) },
                        onClear = { onClearQueuedFollowUps?.invoke() },
                    )
                    Spacer(Modifier.height(if (compactLandscape) 4.dp else 6.dp))
                }

        // 2-state pill composer with ONE persistent BasicTextField (never unmounted on expand)
        // and a single compact circular right action button (Send / Stop / Voice).
        val composerShape = remember(expanded) { RoundedCornerShape(if (expanded) 18.dp else 26.dp) }
        val composerCornerRadius = if (expanded) 18.dp else 26.dp
        val isPlanMode = mode.equals("plan", ignoreCase = true)
        val composerBg = modexGlassComposerColor(isPlanMode = isPlanMode, expanded = expanded, palette = palette)
        val composerLensTint = if (liquidGlassActive) {
            modexLiquidGlassLensTintColor(
                palette = palette,
                role = LiquidGlassRole.COMPOSER,
                isPlanMode = isPlanMode,
                expanded = expanded,
            )
        } else {
            Color.Transparent
        }
        val composerBorder = when {
            isPlanMode && fieldFocused -> BorderStroke(1.dp, palette.planAccent.copy(alpha = 0.78f))
            isPlanMode -> BorderStroke(1.dp, palette.planAccent.copy(alpha = 0.62f))
            fieldFocused -> BorderStroke(1.dp, palette.accent.copy(alpha = 0.55f))
            else -> modexGlassBorder(palette)
        }
        val inputContainerDesc = tr("Message input container", "Khung nhập tin nhắn")
        Surface(
            shape = composerShape,
            color = if (liquidGlassActive) Color.Transparent else composerBg,
            border = if (liquidGlassActive && !isPlanMode && !fieldFocused) null else composerBorder,
            modifier = Modifier
                .fillMaxWidth()
                .blockSidebarSwipe()
                .then(
                    if (liquidGlassActive) {
                        Modifier.modexLiquidGlassLens(
                            shape = composerShape,
                            cornerRadius = composerCornerRadius,
                            tintColor = composerLensTint,
                            fallbackBase = palette.base,
                            blurRadius = if (expanded) 20.dp else 18.dp,
                            refractStrength = 12.dp,
                            bevelWidth = 14.dp,
                            rimIntensity = 1.0f,
                        )
                    } else {
                        Modifier
                    },
                )
                .semantics { contentDescription = inputContainerDesc },
        ) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .then(if (liquidGlassActive) Modifier else Modifier.modexGlassSheen(composerShape, palette, strong = false))
                    .padding(
                        start = 6.dp,
                        end = 6.dp,
                        top = if (expanded) 8.dp else if (compactLandscape) 2.dp else 4.dp,
                        bottom = if (expanded) 4.dp else if (compactLandscape) 2.dp else 4.dp,
                    ),
                verticalArrangement = Arrangement.spacedBy(if (expanded) 6.dp else 0.dp),
            ) {
                val refScroll = rememberScrollState()
                val pickScroll = rememberScrollState()
                val attachScroll = rememberScrollState()
                var prevAttachCount by remember(draftKey) { mutableIntStateOf(attachments.size) }
                var prevAttachmentWorking by remember(draftKey) { mutableStateOf(attachmentWorking) }
                LaunchedEffect(attachments.size, attachmentWorking) {
                    val grew = attachments.size > prevAttachCount
                    val startedUpload = attachmentWorking && !prevAttachmentWorking
                    if (grew || startedUpload) {
                        withFrameNanos { }
                        if (attachScroll.maxValue > 0) {
                            attachScroll.animateScrollTo(attachScroll.maxValue)
                        }
                    }
                    prevAttachCount = attachments.size
                    prevAttachmentWorking = attachmentWorking
                }
                if (expanded && chosenReferences.isNotEmpty()) {
                    ComposerReferenceChipsStrip(
                        chosenReferences = chosenReferences,
                        scrollState = refScroll,
                        onRemoveReference = { reference ->
                            if (reference.kind == "browser_tab" && onRemoveReference != null) {
                                onRemoveReference(reference)
                            } else {
                                val next = removeReferenceMarkers(textState.text.toString(), reference)
                                updateEditor(next, TextRange(next.length))
                            }
                        },
                    )
                }
                if (expanded && pickedElements.isNotEmpty()) {
                    ComposerPickedElementsStrip(
                        pickedElements = pickedElements,
                        scrollState = pickScroll,
                        onRemove = onRemovePickedElement,
                    )
                }
                if (expanded && (attachments.isNotEmpty() || attachmentWorking) && !showReferencesPicker && !showWorkspacePicker) {
                    ComposerAttachmentsStrip(
                        attachments = attachments,
                        attachmentWorking = attachmentWorking,
                        attachmentProgress = attachmentProgress,
                        attachmentProgressFraction = attachmentProgressFraction,
                        keyboardVisible = keyboardVisible,
                        removeEnabled = removeEnabled,
                        scrollState = attachScroll,
                        loadAttachment = loadAttachment,
                        onPreview = onPreview,
                        onPreviewGallery = onPreviewGallery,
                        onRemove = onRemove,
                        onCancelUpload = onCancelUpload,
                    )
                }

                // Single persistent Box with BasicTextField ALWAYS at child index 0 so expanding
                // never unmounts, reparents, or shifts the text field's slot/focus node.
                val messageFieldDesc = tr("Message $agentLabel", "Nhắn cho $agentLabel")
                Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.CenterStart) {
                    BasicTextField(
                        state = textState,
                        readOnly = steerSending,
                        onTextLayout = { getResult -> textLayout = getResult() },
                        textStyle = MaterialTheme.typography.bodyLarge.copy(color = palette.text),
                        cursorBrush = SolidColor(if (isPlanMode) palette.planAccent else palette.accent),
                        outputTransformation = markdownOutput,
                        lineLimits = TextFieldLineLimits.MultiLine(
                            maxHeightInLines = if (compactLandscape) {
                                if (expanded) 3 else 1
                            } else {
                                if (expanded) 6 else 2
                            },
                        ),
                        modifier = Modifier.fillMaxWidth()
                            .align(Alignment.CenterStart)
                            .padding(
                                start = if (expanded) 6.dp else 48.dp,
                                end = if (expanded) 6.dp else if (showInlineQueueButton) 98.dp else 50.dp,
                            )
                            .contentReceiver(receiveContentListener)
                            .focusRequester(focus)
                            .onFocusChanged { fieldFocused = it.isFocused }
                            .heightIn(min = if (compactLandscape && !expanded) 40.dp else 44.dp)
                            .semantics { contentDescription = messageFieldDesc },
                        decorator = { inner ->
                            Box(
                                Modifier.fillMaxWidth()
                                    .padding(vertical = if (compactLandscape && !expanded) 4.dp else if (expanded) 6.dp else 10.dp)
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
                                                val snapshotText = textState.text.toString()
                                                if (layout != null && snapshotText.isNotEmpty()) {
                                                    val offset = layout.getOffsetForPosition(up.position)
                                                    val range = wordRangeAt(snapshotText, offset)
                                                    if (!range.collapsed) {
                                                        up.consume()
                                                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                                        textState.edit { selection = range }
                                                        runCatching { focus.requestFocus() }
                                                        composerScope.launch {
                                                            withFrameNanos { }
                                                            val latestText = textState.text.toString()
                                                            val latestSel = textState.selection
                                                            val latestLayout = currentTextLayout
                                                            if (!latestSel.collapsed && latestLayout != null) {
                                                                showWordSelectionMenu(latestText, latestSel, latestLayout)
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
                                if (currentText.isEmpty()) {
                                    if (isPlanMode && !expanded) {
                                        Text(
                                            tr("Plan · Ask anything", "Plan · Hỏi bất cứ điều gì…"),
                                            color = palette.planAccent.copy(alpha = 0.88f),
                                            style = MaterialTheme.typography.bodyLarge,
                                        )
                                    } else {
                                        Text(
                                            tr("Ask anything", "Hỏi bất cứ điều gì…"),
                                            color = palette.subtext,
                                            style = MaterialTheme.typography.bodyLarge,
                                        )
                                    }
                                }
                                inner()
                            }
                        },
                    )
                    if (!expanded) {
                        Box(Modifier.align(Alignment.CenterStart)) {
                            IconButton(
                                onClick = {
                                    addSheetFromExpanded = false
                                    onPrepareComposerPicker()
                                    setAddSheetOpen(true)
                                },
                                enabled = attachEnabled || commandsEnabled || referenceEnabled,
                                modifier = Modifier.size(48.dp),
                            ) {
                                ChatGlyph(ChatIcon.Attach, tr("Attach files", "Đính kèm tệp"), color = if (isPlanMode) palette.planAccent else palette.text)
                            }
                        }
                        Row(
                            Modifier.align(Alignment.CenterEnd),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            if (showInlineQueueButton) {
                                ComposerQueueActionButton(
                                    enabled = queueEnabled,
                                    isPlanMode = isPlanMode,
                                    onClick = triggerQueueFromPopover,
                                )
                            }
                            ComposerPrimaryCircleButton(
                                hasContent = hasContent,
                                busy = busy,
                                queueMode = queueMode,
                                sendEnabled = sendEnabled,
                                steerSending = steerSending,
                                stopping = stopping,
                                stopEnabled = stopEnabled,
                                modeColor = modeColor,
                                onSend = triggerSend,
                                onStop = onStop,
                                onVoice = triggerVoice,
                            )
                        }
                    }
                }

                AnimatedVisibility(
                    visible = expanded,
                    enter = expandVertically(animationSpec = tween(220, easing = FastOutSlowInEasing), expandFrom = Alignment.Top) + fadeIn(tween(160)),
                    exit = shrinkVertically(animationSpec = tween(160, easing = FastOutSlowInEasing), shrinkTowards = Alignment.Top) + fadeOut(tween(110)),
                ) {
                    val attachFilesDesc = tr("Attach files", "Đính kèm tệp")
                    val chooseModelDesc = tr("Choose model", "Chọn mô hình")
                    Row(
                        Modifier.fillMaxWidth().then(if (!expanded) Modifier.clearAndSetSemantics {} else Modifier),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(0.dp),
                    ) {
                        val attachActionEnabled = expanded && (attachEnabled || commandsEnabled || referenceEnabled)
                        val attachInteraction = remember { MutableInteractionSource() }
                        val attachPressed by attachInteraction.collectModexPressedAsState(attachActionEnabled)
                        val attachRestBg = modexGlassInnerControlColor(palette.surface, palette)
                        val attachBg = if (attachPressed && attachActionEnabled) pressedContainerColor(attachRestBg, palette) else attachRestBg
                        Box(
                            Modifier.size(48.dp)
                                .clickable(
                                    interactionSource = attachInteraction,
                                    indication = null,
                                    enabled = attachActionEnabled,
                                    role = Role.Button,
                                    onClick = {
                                        addSheetFromExpanded = true
                                        onPrepareComposerPicker()
                                        setAddSheetOpen(true)
                                    },
                                )
                                .semantics { contentDescription = attachFilesDesc },
                            contentAlignment = Alignment.Center,
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(40.dp)
                                    .clip(CircleShape)
                                    .background(attachBg, CircleShape)
                                    .modexGlassSheen(CircleShape, palette, strong = false),
                                contentAlignment = Alignment.Center,
                            ) {
                                ChatGlyph(ChatIcon.Attach, color = palette.text)
                            }
                        }
                        Spacer(Modifier.width(4.dp))
                        Box(
                            Modifier.weight(1f),
                            contentAlignment = Alignment.CenterStart,
                        ) {
                            val modelActionEnabled = expanded && modelEnabled && !modelLoading
                            val modelInteraction = remember { MutableInteractionSource() }
                            val modelPressed by modelInteraction.collectModexPressedAsState(modelActionEnabled)
                            val modelRestBg = modexGlassInnerControlColor(palette.surface, palette)
                            val modelBg = if (modelPressed && modelActionEnabled) pressedContainerColor(modelRestBg, palette) else modelRestBg
                            if (modelLoading) {
                                val pulse = rememberSkeletonPulse("composerModelSkeleton")
                                val loadingModelDesc = tr("Loading model…", "Đang tải mô hình…")
                                Box(
                                    Modifier
                                        .heightIn(min = 48.dp)
                                        .semantics { contentDescription = loadingModelDesc },
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Row(
                                        Modifier
                                            .heightIn(min = 40.dp)
                                            .widthIn(min = 116.dp)
                                            .clip(CircleShape)
                                            .background(modelRestBg, CircleShape)
                                            .modexGlassSheen(CircleShape, palette, strong = false)
                                            .padding(horizontal = 9.dp, vertical = 6.dp)
                                            .graphicsLayer { alpha = pulse.value },
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        SkeletonBox(Modifier.size(16.dp), height = 16.dp, shape = CircleShape)
                                        SkeletonBox(Modifier.width(66.dp), height = 12.dp, shape = CircleShape)
                                        SkeletonBox(Modifier.size(12.dp), height = 12.dp, shape = CircleShape)
                                    }
                                }
                            } else {
                                Box(
                                    Modifier
                                        .heightIn(min = 48.dp)
                                        .clickable(
                                            interactionSource = modelInteraction,
                                            indication = null,
                                            enabled = modelActionEnabled,
                                            role = Role.Button,
                                            onClick = onModel,
                                        )
                                        .semantics { contentDescription = chooseModelDesc },
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Row(
                                        Modifier
                                            .heightIn(min = 40.dp)
                                            .clip(CircleShape)
                                            .background(modelBg, CircleShape)
                                            .modexGlassSheen(CircleShape, palette, strong = false)
                                            .padding(horizontal = 9.dp, vertical = 6.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                                    ) {
                                        ModelLogo(modelBrand, size = 16.dp)
                                        Text(
                                            model,
                                            color = modelColor,
                                            maxLines = 1,
                                            softWrap = false,
                                            overflow = TextOverflow.Ellipsis,
                                            style = MaterialTheme.typography.labelMedium,
                                            modifier = Modifier.weight(1f, fill = false),
                                        )
                                        ChatGlyph(ChatIcon.ChevronDown, color = palette.subtext, glyphSize = 14.dp)
                                    }
                                }
                            }
                        }
                        Spacer(Modifier.width(4.dp))
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(0.dp),
                        ) {
                            if (agyModeControl != null) {
                                agyModeControl(expanded)
                            } else if (showMode) {
                                ComposerModePill(
                                    modeId = mode,
                                    label = modeLabel,
                                    isPlan = mode == "plan",
                                    isError = control.refresh,
                                    changing = modeChanging,
                                    enabled = expanded && modeAvailable,
                                    stateDesc = modeStateDesc,
                                    onClick = { if (control.refresh) onModeRefresh() else onMode(control.target) },
                                )
                            }
                            val showMicHere = (hasContent || busy) && (!showInlineQueueButton || containerSize.width >= 420.dp)
                            if (showMicHere) {
                                val micInteraction = remember { MutableInteractionSource() }
                                val micPressed by micInteraction.collectModexPressedAsState(expanded)
                                val micRestBg = modexGlassInnerControlColor(palette.surface, palette)
                                val micContainer = if (micPressed && expanded) pressedContainerColor(micRestBg, palette) else micRestBg
                                val voiceInputDesc = tr("Voice input", "Nhập giọng nói")
                                Box(
                                    Modifier.size(48.dp)
                                        .clickable(
                                            interactionSource = micInteraction,
                                            indication = null,
                                            enabled = expanded,
                                            role = Role.Button,
                                            onClick = triggerVoice,
                                        )
                                        .semantics { contentDescription = voiceInputDesc },
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Box(
                                        modifier = Modifier
                                            .size(40.dp)
                                            .clip(CircleShape)
                                            .background(micContainer, CircleShape)
                                            .modexGlassSheen(CircleShape, palette, strong = false),
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        ChatGlyph(ChatIcon.Mic, color = palette.text)
                                    }
                                }
                            }
                            if (showInlineQueueButton) {
                                ComposerQueueActionButton(
                                    enabled = expanded && queueEnabled,
                                    isPlanMode = isPlanMode,
                                    onClick = triggerQueueFromPopover,
                                )
                            }
                            ComposerPrimaryCircleButton(
                                hasContent = hasContent,
                                busy = busy,
                                queueMode = queueMode,
                                sendEnabled = expanded && sendEnabled,
                                steerSending = steerSending,
                                stopping = stopping,
                                stopEnabled = expanded && stopEnabled,
                                modeColor = modeColor,
                                onSend = triggerSend,
                                onStop = onStop,
                                onVoice = triggerVoice,
                            )
                        }
                    }
                }
            }
        }
        }
        }
        }
        if (effectiveAddSheetOpen) {
            val hasClipImage = remember(effectiveAddSheetOpen) { clipboardHasImage() }
            AddToMessageSheet(
                attachEnabled = attachEnabled,
                workspaceFilesEnabled = workspaceFilesAvailable,
                commandsAvailable = commandsAvailable,
                commandsEnabled = commandsEnabled,
                referencesAvailable = referencesAvailable,
                referenceEnabled = referenceEnabled,
                clipboardHasImage = hasClipImage,
                sendOriginalMedia = sendOriginalMedia,
                onToggleSendOriginalMedia = onToggleSendOriginalMedia,
                onPasteClipboard = { pasteImagesFromClipboard() },
                onPhotos = onPhotos,
                onPhoneFiles = onPhoneFiles,
                onRemoteFiles = onRemoteFiles,
                onWorkspaceFile = { launchAtMention() },
                onSkills = {
                    if (commandsAvailable) launchSlashPicker(SlashPickerMode.SKILLS_ONLY)
                    else if (referencesAvailable) {
                        manualReferences = true
                        onRefreshReferences()
                        runCatching { focus.requestFocus() }
                    }
                },
                onCommands = { launchSlashPicker(SlashPickerMode.COMMANDS_ONLY) },
                onSnippets = onSnippets,
                queueActionAvailable = showQueueInPopover,
                queueActionEnabled = queueEnabled,
                onQueueAfterTurn = triggerQueueFromPopover,
                onSuppressKeyboardRestore = onSuppressKeyboardRestore,
                onDismiss = {
                    setAddSheetOpen(false)
                    addSheetFromExpanded = false
                },
            )
        }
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
    queueMode: Boolean = false,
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
    val activeSendFg = contrastInkFor(modeColor)
    val stopFg = contrastInkFor(palette.danger)
    val (description, containerColor, contentColor, enabled, onClick) = when {
        queueMode -> arrayOf(
            tr("Queue after turn", "Xếp hàng sau lượt này"),
            if (sendEnabled) modeColor else palette.surface,
            if (sendEnabled) activeSendFg else palette.subtext,
            sendEnabled,
            onSend,
        )
        hasContent -> arrayOf(
            if (busy) tr("Send follow-up", "Gửi tin nhắn bổ sung") else tr("Send message", "Gửi tin nhắn"),
            if (sendEnabled) modeColor else palette.surface,
            if (sendEnabled) activeSendFg else palette.subtext,
            sendEnabled,
            onSend,
        )
        busy -> arrayOf(
            tr("Stop response", "Dừng phản hồi"),
            if (stopEnabled && !stopping) palette.danger else palette.danger.copy(alpha = 0.7f),
            stopFg,
            stopEnabled && !stopping,
            onStop,
        )
        else -> arrayOf(
            tr("Voice input", "Nhập giọng nói"),
            palette.surface,
            palette.text,
            true,
            onVoice,
        )
    }
    val interaction = remember { MutableInteractionSource() }
    val resolvedEnabled = enabled as Boolean
    val pressed by interaction.collectModexPressedAsState(resolvedEnabled)
    val resolvedContainer = containerColor as Color
    val isFilledAction = ((queueMode || hasContent) && sendEnabled) || (!hasContent && busy)
    val restContainer = if (isFilledAction) resolvedContainer else modexGlassInnerControlColor(resolvedContainer, palette)
    val activeContainer = if (pressed && resolvedEnabled) pressedContainerColor(restContainer, palette) else restContainer
    val uiStyle = LocalModexUiStyle.current
    val enhanced = LocalModexEnhancedEffects.current
    val useSculptedAccent = uiStyle == ModexUiStyle.GLASSY && enhanced && isFilledAction && resolvedEnabled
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
        CompositionLocalProvider(LocalContentColor provides (contentColor as Color)) {
            Box(
                modifier = Modifier
                    .size(40.dp)
                    .clip(CircleShape)
                    .background(if (useSculptedAccent) Color.Transparent else activeContainer, CircleShape)
                    .then(
                        if (uiStyle == ModexUiStyle.GLASSY && isFilledAction && resolvedEnabled) {
                            Modifier.modexLiquidGlassButtonLook(
                                shape = CircleShape,
                                fill = activeContainer,
                                contentColor = contentColor as Color,
                                isAccent = true,
                                enabled = resolvedEnabled,
                            )
                        } else {
                            Modifier.modexGlassSheen(CircleShape, palette, strong = isFilledAction)
                        },
                    ),
                contentAlignment = Alignment.Center,
            ) {
                when {
                    hasContent && steerSending -> {
                        val sendingFollowUpDesc = tr("Sending follow-up", "Đang gửi tin nhắn bổ sung")
                        CircularProgressIndicator(
                            Modifier.size(18.dp).semantics { contentDescription = sendingFollowUpDesc },
                            strokeWidth = 2.dp,
                            color = activeSendFg,
                        )
                    }
                    hasContent && queueMode -> ChatGlyph(ChatIcon.Queue)
                    hasContent -> ChatGlyph(ChatIcon.Send)
                    busy && stopping -> {
                        val stoppingDesc = tr("Stopping", "Đang dừng")
                        CircularProgressIndicator(
                            Modifier.size(18.dp).semantics { contentDescription = stoppingDesc },
                            strokeWidth = 2.dp,
                            color = stopFg,
                        )
                    }
                    busy -> ChatGlyph(ChatIcon.Stop)
                    else -> ChatGlyph(ChatIcon.Mic)
                }
            }
        }
    }
}

@Composable
private fun ComposerQueueActionButton(
    enabled: Boolean,
    isPlanMode: Boolean,
    onClick: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val accent = if (isPlanMode) palette.planAccent else palette.accent
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectModexPressedAsState(enabled)
    val baseFill = modexGlassInnerControlColor(palette.surface, palette, accent = accent)
    val activeFill = if (pressed && enabled) pressedContainerColor(baseFill, palette) else baseFill
    val queueDesc = tr("Queue after turn", "Xếp hàng sau lượt này")
    Box(
        Modifier
            .size(48.dp)
            .clickable(
                interactionSource = interaction,
                indication = null,
                enabled = enabled,
                role = Role.Button,
                onClick = onClick,
            )
            .semantics { contentDescription = queueDesc },
        contentAlignment = Alignment.Center,
    ) {
        Box(
            modifier = Modifier
                .size(40.dp)
                .clip(CircleShape)
                .background(activeFill, CircleShape)
                .modexGlassSheen(CircleShape, palette, strong = false),
            contentAlignment = Alignment.Center,
        ) {
            ChatGlyph(
                ChatIcon.Queue,
                color = if (enabled) accent else palette.subtext.copy(alpha = 0.55f),
                glyphSize = 18.dp,
            )
        }
    }
}

