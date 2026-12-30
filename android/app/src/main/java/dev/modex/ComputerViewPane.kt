package dev.modex

import android.graphics.BitmapFactory
import android.util.Base64
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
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
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import org.json.JSONObject

private val ANDROID_COMPUTER_QUICK_KEYS = listOf(
    "Esc" to "Escape",
    "Tab" to "Tab",
    "Enter" to "Return",
    "Bksp" to "BackSpace",
    "Ctrl+C" to "ctrl+c",
    "Ctrl+L" to "ctrl+l",
)

internal fun shouldCollapseComputerViewChrome(compactLandscape: Boolean): Boolean = compactLandscape

@Composable
internal fun ComputerViewPane(
    bindings: ComputerUseBindings,
    onBack: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val state = bindings.state
    val session = state.session
    val browser = state.browser
    val isBrowserMode = browser.viewSource == "browser"
    val tabs = browser.tabs
    val activeTab = tabs.firstOrNull { it.id == browser.activeTabId } ?: tabs.firstOrNull()
    val hasBrowserLive = browser.isLiveBrowser
    val isLive = if (isBrowserMode) hasBrowserLive else session?.isLive == true
    val isTakeover = if (isBrowserMode) (state.browserTakeover || session?.isTakeover == true) else session?.isTakeover == true
    val isFrozen = if (isBrowserMode) browser.frozen else session?.isFrozen == true
    val lifecycleOwner = LocalLifecycleOwner.current
    val containerSize = rememberContainerDpSize()
    val compactLandscape = isCompactLandscapeHeight(containerSize.height.value.toInt(), containerSize.width.value.toInt())
    val collapseChrome = shouldCollapseComputerViewChrome(compactLandscape)

    var showKeyboard by rememberSaveable { mutableStateOf(false) }
    var showLaunchSheet by rememberSaveable { mutableStateOf(false) }
    var showStopSheet by rememberSaveable { mutableStateOf(false) }
    var showControlsSheet by rememberSaveable { mutableStateOf(false) }
    var pickMode by remember(isBrowserMode, activeTab?.id) { mutableStateOf(false) }
    var launchUrl by rememberSaveable { mutableStateOf("") }
    var browserUrl by rememberSaveable { mutableStateOf("") }
    var typeText by rememberSaveable { mutableStateOf("") }
    var clipText by rememberSaveable { mutableStateOf("") }
    var launchRefreshNonce by remember { mutableIntStateOf(0) }

    LaunchedEffect(isBrowserMode, activeTab?.id, activeTab?.url) {
        if (isBrowserMode) {
            browserUrl = activeTab?.url.orEmpty()
        }
    }

    LaunchedEffect(launchRefreshNonce) {
        if (launchRefreshNonce > 0) {
            delay(750L)
            bindings.onFetchFrame(true)
        }
    }

    var zoom by remember { mutableFloatStateOf(1f) }
    var pan by remember { mutableStateOf(Offset.Zero) }
    var viewSize by remember { mutableStateOf(IntSize.Zero) }
    var tapMarker by remember { mutableStateOf<Offset?>(null) }

    // Off-main-thread JPEG decoding for smooth gestures and zero frame drops.
    var frameBitmap by remember { mutableStateOf<ImageBitmap?>(null) }
    LaunchedEffect(state.frame?.seq, state.frame?.dataBase64) {
        val rawB64 = state.frame?.dataBase64.orEmpty()
        if (rawB64.isEmpty()) {
            frameBitmap = null
            return@LaunchedEffect
        }
        val decoded = withContext(Dispatchers.Default) {
            runCatching {
                val bytes = Base64.decode(rawB64, Base64.DEFAULT)
                BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
            }.getOrNull()
        }
        if (decoded != null) frameBitmap = decoded
    }

    LaunchedEffect(tapMarker) {
        if (tapMarker != null) {
            delay(450L)
            tapMarker = null
        }
    }

    // Automatically start/pause frame stream with pane visibility and Android lifecycle.
    LaunchedEffect(bindings.connected, state.config.enabled, session?.id, browser.viewSource, browser.activeTabId, isLive) {
        if (bindings.connected && state.config.enabled && isLive) {
            bindings.onSetWatching(true, false)
        }
    }
    DisposableEffect(lifecycleOwner, isLive) {
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_PAUSE -> bindings.onSetWatching(false, true)
                Lifecycle.Event.ON_RESUME -> if (bindings.connected && state.config.enabled && isLive) {
                    bindings.onSetWatching(true, false)
                }
                else -> Unit
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose {
            lifecycleOwner.lifecycle.removeObserver(observer)
            bindings.onSetWatching(false, true)
        }
    }

    val stateLabel = when {
        isTakeover -> tr("Take Over", "Tiếp quản")
        isFrozen -> tr("Frozen", "Đóng băng")
        isLive -> tr("Running", "Đang chạy")
        else -> tr("Stopped", "Đã dừng")
    }
    val stateColor = when {
        isTakeover -> palette.warning
        isFrozen -> palette.danger
        isLive -> palette.success
        else -> palette.subtext
    }

    if (showLaunchSheet) {
        ModexBottomSheet(
            title = tr("Launch sandbox app", "Mở app trong sandbox"),
            onDismiss = { showLaunchSheet = false },
        ) {
            SheetGroupCard {
                Column(
                    modifier = Modifier.fillMaxWidth().padding(14.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    ModexTextField(
                        label = tr("URL", "URL"),
                        value = launchUrl,
                        onValueChange = { launchUrl = it },
                        placeholder = "https://…",
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Button(
                            onClick = {
                                bindings.onLaunchApp("browser", launchUrl.trim())
                                launchRefreshNonce++
                                showLaunchSheet = false
                            },
                            enabled = isLive && !isFrozen,
                            modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                        ) {
                            Text(tr("Browser", "Trình duyệt"), maxLines = 1)
                        }
                        FilledTonalButton(
                            onClick = {
                                bindings.onLaunchApp("terminal", "")
                                launchRefreshNonce++
                                showLaunchSheet = false
                            },
                            enabled = isLive && !isFrozen,
                            modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                        ) {
                            Text("Terminal", maxLines = 1)
                        }
                    }
                }
            }
        }
    }

    if (showStopSheet) {
        ModexBottomSheet(
            title = tr("Stop sandbox", "Dừng sandbox"),
            onDismiss = { showStopSheet = false },
        ) {
            SheetGroupCard {
                SheetActionRow(
                    icon = ChatIcon.Stop,
                    title = tr("Freeze input (Panic Stop)", "Đóng băng input (Dừng khẩn)"),
                    subtitle = tr("Immediately blocks agent clicks and keys", "Khóa tức thì thao tác chuột và phím của agent"),
                    onClick = {
                        bindings.onPanicStop(false)
                        showStopSheet = false
                    },
                )
                SheetActionRow(
                    icon = ChatIcon.Delete,
                    title = tr("Terminate sandbox", "Tắt hẳn sandbox"),
                    subtitle = tr("Kills Xvfb and every sandboxed app", "Tắt sạch Xvfb và mọi ứng dụng trong sandbox"),
                    destructive = true,
                    onClick = {
                        bindings.onPanicStop(true)
                        showStopSheet = false
                    },
                )
            }
        }
    }

    if (showControlsSheet && state.config.enabled) {
        ModexBottomSheet(
            title = tr("Browser & View", "Trình duyệt & Chế độ"),
            onDismiss = { showControlsSheet = false },
        ) {
            SheetGroupCard {
                Column(
                    modifier = Modifier.fillMaxWidth().padding(12.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    ModexSegmentedControl(
                        options = listOf(
                            "browser" to tr("Browser", "Trình duyệt"),
                            "sandbox" to tr("Desktop", "Máy ảo"),
                        ),
                        selected = if (isBrowserMode) "browser" else "sandbox",
                        onSelect = { src -> bindings.onSetViewSource(src, activeTab?.id.orEmpty()) },
                    )
                    if (isBrowserMode && tabs.isNotEmpty()) {
                        Column(
                            modifier = Modifier.fillMaxWidth(),
                            verticalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            tabs.forEach { tab ->
                                val selectedTab = tab.id == activeTab?.id
                                ModexGlassCard(
                                    shape = RoundedCornerShape(12.dp),
                                    baseColor = if (selectedTab) palette.accent.copy(alpha = 0.20f) else palette.surface,
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clickable {
                                            bindings.onSelectBrowserTab(tab.id)
                                            showControlsSheet = false
                                        },
                                ) {
                                    Row(
                                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp).padding(horizontal = 10.dp, vertical = 6.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        BrowserBrandLogo(tab.brand.ifBlank { if (tab.source == "extension") "chrome" else "internal" }, size = 16.dp)
                                        Text(
                                            tab.title.ifBlank { tab.url.ifBlank { tab.slug } },
                                            style = MaterialTheme.typography.bodySmall,
                                            color = if (selectedTab) palette.text else palette.subtext,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f),
                                        )
                                        if (shouldShowBrowserTabCloseButton(tab, state.config.extensionTabCloseAction)) {
                                            val isDetach = tab.source == "extension" &&
                                                normalizeExtensionTabCloseAction(state.config.extensionTabCloseAction) == "detach"
                                            val closeDesc = if (isDetach) {
                                                tr("Stop sharing", "Ngắt chia sẻ")
                                            } else {
                                                tr("Close tab", "Đóng tab")
                                            }
                                            Box(
                                                modifier = Modifier
                                                    .size(32.dp)
                                                    .clip(CircleShape)
                                                    .clickable { bindings.onCloseBrowserTab(tab.id) },
                                                contentAlignment = Alignment.Center,
                                            ) {
                                                ChatGlyph(ChatIcon.Close, description = closeDesc, color = palette.subtext, glyphSize = 14.dp)
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                    if (isBrowserMode && isLive) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            ModexTextField(
                                label = "URL",
                                showLabel = false,
                                value = browserUrl,
                                onValueChange = { browserUrl = it },
                                placeholder = tr("Enter URL (https://…)", "Nhập URL (https://…)"),
                                singleLine = true,
                                modifier = Modifier.weight(1f),
                            )
                            FilledTonalButton(
                                onClick = {
                                    val target = browserUrl.trim()
                                    if (target.isNotEmpty()) {
                                        if (activeTab != null) bindings.onNavigateBrowserTab(target, activeTab.id)
                                        else bindings.onStartInternalBrowser(target)
                                        showControlsSheet = false
                                    }
                                },
                                enabled = bindings.connected && !state.busy && browserUrl.isNotBlank(),
                                shape = CircleShape,
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text(tr("Go", "Đi"), maxLines = 1)
                            }
                        }
                    }
                }
            }
        }
    }

    ModexLiquidGlassScaffold(
        modifier = modifier.fillMaxSize(),
        applyEdgeFade = false,
        topBar = {
            ModexGlassTopBar(
                applyStatusBarPadding = true,
                applyHorizontalCutoutPadding = true,
                showDivider = false,
            ) {
                val subtitleText = when {
                    isBrowserMode && activeTab != null -> "${browserBrandLabel(activeTab.brand, activeTab.source)} · $stateLabel"
                    isBrowserMode -> "${tr("Browser", "Trình duyệt")} · $stateLabel"
                    session != null -> "${session.display.ifBlank { "sandbox" }} · $stateLabel"
                    else -> stateLabel
                }
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = if (compactLandscape) 48.dp else 56.dp)
                        .padding(horizontal = 10.dp, vertical = if (compactLandscape) 2.dp else 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    ModexHeaderCircleButton(
                        icon = ChatIcon.Back,
                        description = tr("Back", "Quay lại"),
                        onClick = onBack,
                    )
                    if (compactLandscape) {
                        Row(
                            modifier = Modifier.weight(1f).padding(horizontal = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                tr("Computer View", "Màn hình máy ảo"),
                                style = MaterialTheme.typography.titleSmall,
                                fontWeight = FontWeight.SemiBold,
                                color = palette.text,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Text(
                                "· $subtitleText",
                                style = MaterialTheme.typography.labelSmall,
                                color = stateColor,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    } else {
                        Column(modifier = Modifier.weight(1f).padding(horizontal = 8.dp)) {
                            Text(
                                tr("Computer View", "Màn hình máy ảo"),
                                style = MaterialTheme.typography.titleSmall,
                                fontWeight = FontWeight.SemiBold,
                                color = palette.text,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Text(
                                subtitleText,
                                style = MaterialTheme.typography.labelSmall,
                                color = stateColor,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    if (collapseChrome && state.config.enabled) {
                        val modeShortLabel = if (isBrowserMode) {
                            "${tr("Browser", "Trình duyệt")}${if (tabs.isNotEmpty()) " · ${tabs.size}" else ""}"
                        } else {
                            tr("Desktop", "Máy ảo")
                        }
                        FilledTonalButton(
                            onClick = { showControlsSheet = true },
                            shape = CircleShape,
                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 0.dp),
                            modifier = Modifier.heightIn(min = 38.dp),
                        ) {
                            if (isBrowserMode) {
                                BrowserBrandLogo(
                                    activeTab?.let { it.brand.ifBlank { if (it.source == "extension") "chrome" else "internal" } } ?: "chrome",
                                    size = 14.dp,
                                )
                            } else {
                                ChatGlyph(ChatIcon.Computer, color = palette.text, glyphSize = 14.dp)
                            }
                            Spacer(Modifier.width(5.dp))
                            Text(modeShortLabel, maxLines = 1, style = MaterialTheme.typography.labelSmall)
                            Spacer(Modifier.width(2.dp))
                            ChatGlyph(ChatIcon.ChevronDown, color = palette.subtext, glyphSize = 14.dp)
                        }
                    }
                    if (!isBrowserMode && isLive && !isFrozen) {
                        ModexHeaderCircleButton(
                            icon = ChatIcon.New,
                            description = tr("Launch app", "Mở app"),
                            onClick = { showLaunchSheet = true },
                        )
                    }
                    if (isBrowserMode && state.config.enabled) {
                        ModexHeaderCircleButton(
                            icon = ChatIcon.New,
                            description = tr("New tab", "Tab mới"),
                            onClick = { bindings.onOpenBrowserTab("", "") },
                        )
                    }
                    ModexHeaderCircleButton(
                        icon = ChatIcon.Settings,
                        description = tr("Host settings", "Cài đặt máy chủ"),
                        onClick = bindings.onOpenHostSettings,
                    )
                }
            }
        },
        bottomBar = if (isLive) {
            {
                ModexGlassBottomBar(
                    applyNavigationBarPadding = true,
                    applyImePadding = showKeyboard,
                    showDivider = false,
                    subtle = true,
                ) {
                    Column(
                        modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = if (compactLandscape) 4.dp else 8.dp),
                        verticalArrangement = Arrangement.spacedBy(if (compactLandscape) 6.dp else 8.dp),
                    ) {
                    if (showKeyboard) {
                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Row(
                                modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                ANDROID_COMPUTER_QUICK_KEYS.forEach { (label, sym) ->
                                    FilledTonalButton(
                                        onClick = {
                                            bindings.onSendInput(JSONObject().put("kind", "key").put("keys", sym))
                                        },
                                        enabled = isTakeover,
                                        modifier = Modifier.heightIn(min = 40.dp),
                                    ) {
                                        Text(label, maxLines = 1, style = MaterialTheme.typography.labelSmall)
                                    }
                                }
                            }
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                ModexTextField(
                                    label = tr("Text", "Văn bản"),
                                    showLabel = false,
                                    value = typeText,
                                    onValueChange = { typeText = it },
                                    placeholder = tr("Type into sandbox…", "Nhập vào sandbox…"),
                                    singleLine = true,
                                    enabled = isTakeover,
                                    modifier = Modifier.weight(1f),
                                )
                                Button(
                                    onClick = {
                                        val txt = typeText
                                        if (txt.isNotEmpty()) {
                                            typeText = ""
                                            bindings.onSendInput(JSONObject().put("kind", "type").put("text", txt))
                                        }
                                    },
                                    enabled = isTakeover && typeText.isNotEmpty(),
                                    modifier = Modifier.heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Send", "Gửi"), maxLines = 1)
                                }
                            }
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                ModexTextField(
                                    label = tr("Clipboard", "Clipboard"),
                                    showLabel = false,
                                    value = clipText,
                                    onValueChange = { clipText = it },
                                    placeholder = tr("Sandbox clipboard", "Clipboard sandbox"),
                                    singleLine = true,
                                    modifier = Modifier.weight(1f),
                                )
                                FilledTonalButton(
                                    onClick = {
                                        bindings.onClipboardGet()
                                        if (state.lastClipboardText.isNotEmpty()) {
                                            clipText = state.lastClipboardText
                                        }
                                    },
                                    modifier = Modifier.heightIn(min = 44.dp),
                                ) {
                                    Text(tr("Pull", "Lấy"), maxLines = 1, style = MaterialTheme.typography.labelSmall)
                                }
                                FilledTonalButton(
                                    onClick = { bindings.onClipboardSet(clipText) },
                                    modifier = Modifier.heightIn(min = 44.dp),
                                ) {
                                    Text(tr("Push", "Gửi"), maxLines = 1, style = MaterialTheme.typography.labelSmall)
                                }
                            }
                        }
                    }

                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Button(
                            onClick = { bindings.onSetTakeover(!isTakeover, "") },
                            enabled = bindings.connected && !state.busy && !isFrozen,
                            shape = CircleShape,
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 0.dp),
                            colors = ButtonDefaults.buttonColors(
                                containerColor = if (isTakeover) palette.warning else palette.accent,
                                contentColor = palette.onAccent,
                            ),
                            modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                        ) {
                            Text(
                                if (isTakeover) tr("Hand Back", "Trả quyền") else tr("Take Over", "Tiếp quản"),
                                maxLines = 1,
                            )
                        }
                        if (isBrowserMode) {
                            FilledTonalButton(
                                onClick = { pickMode = !pickMode },
                                enabled = bindings.connected && !state.pickingElement && isLive,
                                shape = CircleShape,
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 0.dp),
                                colors = if (pickMode) {
                                    ButtonDefaults.filledTonalButtonColors(
                                        containerColor = palette.accent,
                                        contentColor = palette.onAccent,
                                    )
                                } else {
                                    ButtonDefaults.filledTonalButtonColors()
                                },
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text(
                                    if (state.pickingElement) tr("Picking…", "Đang chọn…")
                                    else tr("Pick", "Chọn"),
                                    maxLines = 1,
                                )
                            }
                        }
                        FilledTonalButton(
                            onClick = { showKeyboard = !showKeyboard },
                            shape = CircleShape,
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 0.dp),
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(tr("Keys", "Phím"), maxLines = 1)
                        }
                        Button(
                            onClick = {
                                if (isBrowserMode && session == null) bindings.onPanicStop(true)
                                else showStopSheet = true
                            },
                            enabled = bindings.connected && !state.busy,
                            shape = CircleShape,
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 0.dp),
                            colors = ButtonDefaults.buttonColors(
                                containerColor = palette.danger,
                                contentColor = Color.White,
                            ),
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(tr("Stop", "Dừng"), maxLines = 1)
                        }
                    }
                }
                }
            }
        } else null,
    ) { innerPadding ->
        Column(
            modifier = Modifier.fillMaxSize().padding(innerPadding).modexSymmetricCutoutHorizontalPadding(),
        ) {
            if (state.config.enabled && !collapseChrome) {
                Box(modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 4.dp)) {
                    ModexSegmentedControl(
                        options = listOf(
                            "browser" to tr("Browser", "Trình duyệt"),
                            "sandbox" to tr("Desktop", "Máy ảo"),
                        ),
                        selected = if (isBrowserMode) "browser" else "sandbox",
                        onSelect = { src -> bindings.onSetViewSource(src, activeTab?.id.orEmpty()) },
                    )
                }
            }

            if (state.config.enabled && isBrowserMode && tabs.isNotEmpty() && !collapseChrome) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .horizontalScroll(rememberScrollState())
                        .padding(horizontal = 12.dp, vertical = 2.dp),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    tabs.forEach { tab ->
                        val selectedTab = tab.id == activeTab?.id
                        ModexGlassCard(
                            shape = CircleShape,
                            baseColor = if (selectedTab) palette.accent.copy(alpha = 0.22f) else palette.surface,
                            modifier = Modifier.clickable { bindings.onSelectBrowserTab(tab.id) },
                        ) {
                            Row(
                                modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                BrowserBrandLogo(tab.brand.ifBlank { if (tab.source == "extension") "chrome" else "internal" }, size = 14.dp)
                                Text(
                                    tab.title.ifBlank { tab.url.ifBlank { tab.slug } },
                                    style = MaterialTheme.typography.labelSmall,
                                    color = if (selectedTab) palette.text else palette.subtext,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.heightIn(max = 20.dp),
                                )
                                if (shouldShowBrowserTabCloseButton(tab, state.config.extensionTabCloseAction)) {
                                    val isDetach = tab.source == "extension" &&
                                        normalizeExtensionTabCloseAction(state.config.extensionTabCloseAction) == "detach"
                                    val closeDesc = if (isDetach) {
                                        tr("Stop sharing", "Ngắt chia sẻ")
                                    } else {
                                        tr("Close tab", "Đóng tab")
                                    }
                                    Box(
                                        modifier = Modifier
                                            .size(20.dp)
                                            .clip(CircleShape)
                                            .clickable { bindings.onCloseBrowserTab(tab.id) },
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        ChatGlyph(ChatIcon.Close, description = closeDesc, color = palette.subtext, glyphSize = 12.dp)
                                    }
                                }
                            }
                        }
                    }
                }
            }

            if (state.config.enabled && isBrowserMode && isLive && !collapseChrome) {
                Row(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    ModexTextField(
                        label = "URL",
                        showLabel = false,
                        value = browserUrl,
                        onValueChange = { browserUrl = it },
                        placeholder = tr("Enter URL (https://…)", "Nhập URL (https://…)"),
                        singleLine = true,
                        modifier = Modifier.weight(1f),
                    )
                    FilledTonalButton(
                        onClick = {
                            val target = browserUrl.trim()
                            if (target.isNotEmpty()) {
                                if (activeTab != null) bindings.onNavigateBrowserTab(target, activeTab.id)
                                else bindings.onStartInternalBrowser(target)
                            }
                        },
                        enabled = bindings.connected && !state.busy && browserUrl.isNotBlank(),
                        shape = CircleShape,
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(tr("Go", "Đi"), maxLines = 1)
                    }
                }
            }

            if (state.error.isNotBlank()) {
                Text(
                    state.error,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.danger,
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
                )
            }

            Box(
                modifier = Modifier
                    .weight(1f)
                    .fillMaxWidth()
                    .padding(horizontal = if (compactLandscape) 6.dp else 8.dp, vertical = if (compactLandscape) 2.dp else 6.dp)
                    .clip(RoundedCornerShape(14.dp))
                    .onSizeChanged { viewSize = it }
                    .pointerInput(isTakeover, session?.width, session?.height, viewSize) {
                        detectTransformGestures { _, panChange, zoomChange, _ ->
                            val nextZoom = (zoom * zoomChange).coerceIn(1f, 3f)
                            val maxPanX = (viewSize.width * (nextZoom - 1f)) * 0.5f
                            val maxPanY = (viewSize.height * (nextZoom - 1f)) * 0.5f
                            zoom = nextZoom
                            pan = Offset(
                                (pan.x + panChange.x).coerceIn(-maxPanX, maxPanX),
                                (pan.y + panChange.y).coerceIn(-maxPanY, maxPanY),
                            )
                        }
                    }
                    .pointerInput(isTakeover, pickMode, isBrowserMode, activeTab?.id, session?.width, session?.height, viewSize, zoom, pan) {
                        detectTapGestures(
                            onTap = { pos ->
                                if (!isTakeover && !(pickMode && isBrowserMode)) return@detectTapGestures
                                val centerX = viewSize.width * 0.5f
                                val centerY = viewSize.height * 0.5f
                                val localX = (pos.x - centerX - pan.x) / zoom + centerX
                                val localY = (pos.y - centerY - pan.y) / zoom + centerY
                                val norm = mapViewportTapToNorm(
                                    tapX = localX,
                                    tapY = localY,
                                    viewWidth = viewSize.width.toFloat(),
                                    viewHeight = viewSize.height.toFloat(),
                                    frameWidth = state.frame?.width ?: session?.width ?: 1280,
                                    frameHeight = state.frame?.height ?: session?.height ?: 720,
                                ) ?: return@detectTapGestures
                                tapMarker = pos
                                if (pickMode && isBrowserMode) {
                                    pickMode = false
                                    bindings.onPickBrowserElement(norm.first, norm.second, activeTab?.id.orEmpty())
                                    return@detectTapGestures
                                }
                                bindings.onSendInput(
                                    JSONObject()
                                        .put("kind", "click")
                                        .put("x", norm.first)
                                        .put("y", norm.second)
                                        .put("button", "left")
                                        .put("count", 1),
                                )
                            },
                            onDoubleTap = { pos ->
                                if (!isTakeover) return@detectTapGestures
                                val centerX = viewSize.width * 0.5f
                                val centerY = viewSize.height * 0.5f
                                val localX = (pos.x - centerX - pan.x) / zoom + centerX
                                val localY = (pos.y - centerY - pan.y) / zoom + centerY
                                val norm = mapViewportTapToNorm(
                                    tapX = localX,
                                    tapY = localY,
                                    viewWidth = viewSize.width.toFloat(),
                                    viewHeight = viewSize.height.toFloat(),
                                    frameWidth = state.frame?.width ?: session?.width ?: 1280,
                                    frameHeight = state.frame?.height ?: session?.height ?: 720,
                                ) ?: return@detectTapGestures
                                tapMarker = pos
                                bindings.onSendInput(
                                    JSONObject()
                                        .put("kind", "double_click")
                                        .put("x", norm.first)
                                        .put("y", norm.second)
                                        .put("button", "left")
                                        .put("count", 2),
                                )
                            },
                        )
                    },
                contentAlignment = Alignment.Center,
            ) {
                when {
                    !state.config.enabled -> {
                        Column(
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                            modifier = Modifier.padding(24.dp),
                        ) {
                            ChatGlyph(ChatIcon.Computer, color = palette.subtext, glyphSize = 36.dp)
                            Text(
                                tr("Computer Use is off", "Computer Use đang tắt"),
                                style = MaterialTheme.typography.titleSmall,
                                fontWeight = FontWeight.SemiBold,
                                color = Color(0xFFCDD6F4),
                            )
                            Text(
                                tr(
                                    "Enable the isolated Xvfb sandbox in Host Settings first.",
                                    "Bật sandbox Xvfb biệt lập trong Cài đặt máy chủ trước nhé.",
                                ),
                                style = MaterialTheme.typography.bodySmall,
                                color = Color(0xFFA6ADC8),
                            )
                            Button(onClick = bindings.onOpenHostSettings) {
                                Text(tr("Open Host Settings", "Mở Cài đặt máy chủ"))
                            }
                        }
                    }
                    !isLive -> {
                        Column(
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                            modifier = Modifier.padding(24.dp),
                        ) {
                            ChatGlyph(ChatIcon.Computer, color = palette.accent, glyphSize = 36.dp)
                            Text(
                                if (isBrowserMode) tr("No browser tabs yet", "Chưa có tab trình duyệt")
                                else tr("Sandbox stopped", "Sandbox đã dừng"),
                                style = MaterialTheme.typography.titleSmall,
                                color = Color(0xFFCDD6F4),
                            )
                            if (isBrowserMode) {
                                Text(
                                    tr(
                                        "Start the internal persistent browser or share a tab with the Chrome Companion extension.",
                                        "Bật trình duyệt nội bộ lưu phiên hoặc chia sẻ tab qua Chrome Companion extension.",
                                    ),
                                    style = MaterialTheme.typography.bodySmall,
                                    color = Color(0xFFA6ADC8),
                                )
                                Button(
                                    onClick = { bindings.onStartInternalBrowser(browserUrl.trim()) },
                                    enabled = bindings.connected && !state.busy,
                                ) {
                                    Text(tr("Start Internal Browser", "Bật trình duyệt nội bộ"))
                                }
                            } else {
                                Button(
                                    onClick = bindings.onStartSandbox,
                                    enabled = bindings.connected && !state.busy,
                                ) {
                                    Text(tr("Start sandbox", "Bật sandbox"))
                                }
                            }
                        }
                    }
                    isBrowserMode && activeTab != null && (!activeTab.isStreamable || browser.frozen) && frameBitmap == null -> {
                        Column(
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                            modifier = Modifier.padding(24.dp),
                        ) {
                            ChatGlyph(ChatIcon.Computer, color = palette.accent, glyphSize = 36.dp)
                            Text(
                                tr("Tab not shared yet", "Tab chưa được chia sẻ"),
                                style = MaterialTheme.typography.titleSmall,
                                color = Color(0xFFCDD6F4),
                            )
                            Text(
                                tr(
                                    "Share this tab in Chrome Companion or tap below to view it.",
                                    "Chia sẻ tab này trong Chrome Companion hoặc bấm nút bên dưới để xem.",
                                ),
                                style = MaterialTheme.typography.bodySmall,
                                color = Color(0xFFA6ADC8),
                            )
                            Button(
                                onClick = { bindings.onAttachBrowserTab(activeTab.id) },
                                enabled = bindings.connected && !state.busy,
                                shape = CircleShape,
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text(tr("Share & View tab", "Chia sẻ & xem tab"))
                            }
                        }
                    }
                    frameBitmap != null -> {
                        Image(
                            bitmap = frameBitmap!!,
                            contentDescription = tr("Virtual sandbox screen", "Màn hình sandbox ảo"),
                            contentScale = ContentScale.Fit,
                            modifier = Modifier
                                .fillMaxSize()
                                .graphicsLayer {
                                    scaleX = zoom
                                    scaleY = zoom
                                    translationX = pan.x
                                    translationY = pan.y
                                },
                        )
                        if (!isBrowserMode && isLive && !isFrozen && session?.apps.isNullOrEmpty()) {
                            ModexGlassCard(
                                shape = CircleShape,
                                baseColor = palette.mantle,
                                modifier = Modifier
                                    .align(Alignment.BottomCenter)
                                    .padding(bottom = 12.dp, start = 12.dp, end = 12.dp),
                            ) {
                                Row(
                                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    Text(
                                        tr("Sandbox ready", "Sandbox sẵn sàng"),
                                        style = MaterialTheme.typography.labelSmall,
                                        color = palette.subtext,
                                        maxLines = 1,
                                    )
                                    FilledTonalButton(
                                        onClick = {
                                            bindings.onLaunchApp("browser", launchUrl.trim())
                                            launchRefreshNonce++
                                        },
                                        shape = CircleShape,
                                        modifier = Modifier.heightIn(min = 36.dp),
                                    ) {
                                        Text(tr("Browser", "Trình duyệt"), maxLines = 1, style = MaterialTheme.typography.labelSmall)
                                    }
                                    FilledTonalButton(
                                        onClick = {
                                            bindings.onLaunchApp("terminal", "")
                                            launchRefreshNonce++
                                        },
                                        shape = CircleShape,
                                        modifier = Modifier.heightIn(min = 36.dp),
                                    ) {
                                        Text("Terminal", maxLines = 1, style = MaterialTheme.typography.labelSmall)
                                    }
                                }
                            }
                        }
                        tapMarker?.let { marker ->
                            Canvas(modifier = Modifier.fillMaxSize()) {
                                drawCircle(
                                    color = Color(0xFFF3445A),
                                    radius = 22f,
                                    center = marker,
                                    style = Stroke(width = 4f),
                                )
                            }
                        }
                        if (isBrowserMode && (pickMode || state.pickingElement || state.pickedElements.isNotEmpty())) {
                            Row(
                                modifier = Modifier
                                    .align(Alignment.TopCenter)
                                    .padding(top = 10.dp, start = 12.dp, end = 12.dp),
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                if (pickMode || state.pickingElement) {
                                    ModexGlassCard(shape = CircleShape, baseColor = palette.mantle) {
                                        Text(
                                            if (state.pickingElement) {
                                                tr("Inspecting element…", "Đang soi phần tử…")
                                            } else {
                                                tr("Tap an element to attach", "Chạm vào phần tử để gắn vào prompt")
                                            },
                                            style = MaterialTheme.typography.labelSmall,
                                            color = palette.accent,
                                            maxLines = 1,
                                            modifier = Modifier.padding(horizontal = 12.dp, vertical = 7.dp),
                                        )
                                    }
                                } else {
                                    FilledTonalButton(
                                        onClick = onBack,
                                        shape = CircleShape,
                                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 0.dp),
                                        modifier = Modifier.heightIn(min = 38.dp),
                                    ) {
                                        Text(
                                            tr(
                                                "${state.pickedElements.size} picked · Use in Chat",
                                                "${state.pickedElements.size} đã chọn · Dùng trong chat",
                                            ),
                                            maxLines = 1,
                                            style = MaterialTheme.typography.labelSmall,
                                        )
                                    }
                                }
                            }
                        }
                    }
                    else -> {
                        Text(
                            tr("Waiting for first frame…", "Đang chờ khung hình đầu tiên…"),
                            style = MaterialTheme.typography.bodySmall,
                            color = Color(0xFFA6ADC8),
                        )
                    }
                }
            }
        }
    }
}

@Composable
internal fun ComputerInlineBanner(
    bindings: ComputerUseBindings,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val state = bindings.state
    val alert = state.takeoverAlert
    val sess = state.session
    val latest = state.recentActions.lastOrNull()
    if (alert == null && (sess == null || !sess.isLive || latest == null)) return

    var thumb by remember(latest?.seq) { mutableStateOf<ImageBitmap?>(null) }
    LaunchedEffect(latest?.seq, latest?.thumbnailBase64) {
        val raw = latest?.thumbnailBase64.orEmpty()
        if (raw.isEmpty()) {
            thumb = null
            return@LaunchedEffect
        }
        thumb = withContext(Dispatchers.Default) {
            runCatching {
                val bytes = Base64.decode(raw, Base64.DEFAULT)
                BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
            }.getOrNull()
        }
    }

    ModexGlassCard(
        shape = RoundedCornerShape(14.dp),
        baseColor = if (alert != null) palette.warning.copy(alpha = 0.16f) else palette.mantle,
        modifier = modifier
            .fillMaxWidth()
            .padding(horizontal = 12.dp, vertical = 4.dp)
            .clickable { bindings.onOpenComputerView() },
    ) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (thumb != null && alert == null) {
                Image(
                    bitmap = thumb!!,
                    contentDescription = latest?.summary.orEmpty(),
                    contentScale = ContentScale.Crop,
                    modifier = Modifier.size(width = 48.dp, height = 32.dp).clip(RoundedCornerShape(8.dp)),
                )
            } else {
                ChatGlyph(
                    ChatIcon.Computer,
                    color = if (alert != null) palette.warning else palette.accent,
                    glyphSize = 18.dp,
                )
            }
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    if (alert != null) tr("Agent needs Take Over", "Agent cần bạn tiếp quản")
                    else "${tr("Computer View", "Màn hình máy ảo")} · ${sess?.state.orEmpty()}",
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                    maxLines = 1,
                )
                Text(
                    alert?.reason ?: latest?.summary.orEmpty(),
                    style = MaterialTheme.typography.labelSmall,
                    color = palette.subtext,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            FilledTonalButton(
                onClick = {
                    bindings.onDismissTakeoverAlert()
                    bindings.onOpenComputerView()
                },
                shape = CircleShape,
                modifier = Modifier.heightIn(min = 40.dp),
            ) {
                Text(
                    if (alert != null) tr("Take Over", "Tiếp quản") else tr("Watch", "Xem"),
                    maxLines = 1,
                    style = MaterialTheme.typography.labelSmall,
                )
            }
            if (alert == null && sess?.isLive == true) {
                val actionDesc = if (sess.isFrozen) tr("Terminate sandbox", "Tắt hẳn sandbox") else tr("Freeze sandbox", "Đóng băng sandbox")
                FilledIconButton(
                    onClick = { bindings.onPanicStop(sess.isFrozen) },
                    shape = CircleShape,
                    colors = IconButtonDefaults.filledIconButtonColors(
                        containerColor = palette.danger,
                        contentColor = Color.White,
                    ),
                    modifier = Modifier.size(40.dp),
                ) {
                    ChatGlyph(
                        if (sess.isFrozen) ChatIcon.Delete else ChatIcon.Stop,
                        description = actionDesc,
                        color = Color.White,
                        glyphSize = 16.dp,
                    )
                }
            }
        }
    }
}
