package dev.modex

import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.Alignment
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.lifecycle.ViewModel

internal enum class HostSettingsBottomMode {
    DISCONNECTED,
    CONNECTING,
    CONNECTED_CLEAN,
    CONNECTED_NAME_ONLY,
    CONNECTED_DIRTY_CONN,
}

internal fun resolveHostSettingsBottomMode(
    newHost: Boolean,
    connected: Boolean,
    connecting: Boolean,
    nameChanged: Boolean,
    connectionChanged: Boolean,
): HostSettingsBottomMode = when {
    connecting -> HostSettingsBottomMode.CONNECTING
    newHost || !connected -> HostSettingsBottomMode.DISCONNECTED
    connectionChanged -> HostSettingsBottomMode.CONNECTED_DIRTY_CONN
    nameChanged -> HostSettingsBottomMode.CONNECTED_NAME_ONLY
    else -> HostSettingsBottomMode.CONNECTED_CLEAN
}

internal fun hasHostConnectionFormChanges(
    saved: Connection?,
    mode: ConnectionMode,
    platform: HostPlatform,
    host: String,
    port: String,
    user: String,
    pin: String,
    binary: String,
    state: String,
    relayUrl: String,
    relayTlsPin: String,
    relayHostId: String,
    relayToken: String,
): Boolean {
    if (saved == null) return true
    if (mode != saved.mode || platform != saved.effectivePlatform()) return true
    val effectiveHost = if (mode == ConnectionMode.RELAY) "" else host.trim()
    val savedHost = if (saved.mode == ConnectionMode.RELAY) "" else saved.host.trim()
    if (effectiveHost != savedHost) return true
    if (mode != ConnectionMode.RELAY && port.trim() != saved.port.toString()) return true
    if (user.trim() != saved.user.trim()) return true
    if (pin.trim() != saved.pin.trim()) return true
    if (binary.trim() != saved.binary.trim()) return true
    if (state.trim() != saved.state.trim()) return true
    if (mode != ConnectionMode.DIRECT) {
        if (relayUrl.trim() != saved.relayUrl.trim()) return true
        if (relayTlsPin.trim() != saved.relayTlsPin.trim()) return true
        if (relayHostId.trim() != saved.relayHostId.trim()) return true
        if (relayToken.trim() != saved.relayToken.trim()) return true
    }
    return false
}

internal class NewHostDraft : ViewModel() {
    var key by mutableStateOf<ByteArray?>(null)
        private set

    fun replaceKey(bytes: ByteArray?) {
        key?.fill(0)
        key = bytes
    }

    override fun onCleared() = replaceKey(null)
}

@Composable
internal fun HostSettings(
    hostName: String,
    saved: Connection?,
    keyLoaded: Boolean,
    onImportKey: (ByteArray) -> Unit,
    onBack: () -> Unit,
    onHome: () -> Unit,
    onSubmit: (String, Connection, Boolean) -> String?,
    newHost: Boolean = false,
    connecting: Boolean = false,
    canImport: Boolean = true,
    connectionError: String = "",
    beforePickKey: () -> Unit = {},
    onDisconnect: (() -> Unit)? = null,
    connected: Boolean = false,
    hostOpsRefreshing: Boolean = false,
    hostReloadState: HostReloadUiState = HostReloadUiState(),
    onRefreshHostReload: (() -> Unit)? = null,
    onStartHostReload: (() -> Unit)? = null,
    onCancelHostReload: (() -> Unit)? = null,
    hostStorageState: HostStorageUiState = HostStorageUiState(),
    onRefreshHostStorage: (() -> Unit)? = null,
    onPreviewHostStorageCleanup: ((HostStorageCleanupOptions) -> Unit)? = null,
    onRunHostStorageCleanup: ((HostStorageCleanupOptions) -> Unit)? = null,
    onClearHostStoragePreview: (() -> Unit)? = null,
    hostUpdateState: HostUpdateUiState = HostUpdateUiState(),
    onCheckHostUpdate: (() -> Unit)? = null,
    onApplyHostUpdate: ((String, Boolean) -> Unit)? = null,
    hostDoctorState: HostDoctorUiState = HostDoctorUiState(),
    onRunHostDoctor: ((Boolean) -> Unit)? = null,
    hostExtensionsState: HostExtensionsUiState = HostExtensionsUiState(),
    selectedWorkspace: String = "",
    onRefreshHostExtensions: (() -> Unit)? = null,
    onToggleHostMcp: ((String, Boolean) -> Unit)? = null,
    onToggleHostSkill: ((String, Boolean) -> Unit)? = null,
    computerSupported: Boolean = false,
    computerState: ComputerUseUiState = ComputerUseUiState(),
    onRefreshComputer: (() -> Unit)? = null,
    onUpdateComputerConfig: ((org.json.JSONObject) -> Unit)? = null,
    onOpenComputerView: (() -> Unit)? = null,
    onPanicStopComputer: ((Boolean) -> Unit)? = null,
    onClearBrowserProfile: (() -> Unit)? = null,
    onConnectBrowser: ((String) -> Unit)? = null,
    onReloadBrowserExtension: (() -> Unit)? = null,
    onRegisterComputerMcp: ((String, Boolean) -> Unit)? = null,
    onPairComplete: ((String, Connection, ByteArray, Boolean) -> String?)? = null,
) {
    val context = LocalContext.current
    val palette = LocalModexPalette.current
    val fieldShape = RoundedCornerShape(14.dp)
    val fieldColors = modexOutlinedTextFieldColors()
    var displayName by rememberSaveable { mutableStateOf(hostName) }
    var modeName by rememberSaveable { mutableStateOf((saved?.mode ?: ConnectionMode.DIRECT).id) }
    val mode = connectionModeFromId(modeName)
    var platformName by rememberSaveable { mutableStateOf((saved?.effectivePlatform() ?: HostPlatform.POSIX).id) }
    val platform = hostPlatformFromId(platformName)
    var host by rememberSaveable { mutableStateOf(saved?.host.orEmpty()) }
    var port by rememberSaveable { mutableStateOf(saved?.port?.toString() ?: "22") }
    var user by rememberSaveable { mutableStateOf(saved?.user.orEmpty()) }
    var pin by rememberSaveable { mutableStateOf(saved?.pin.orEmpty()) }
    var relayUrl by rememberSaveable { mutableStateOf(saved?.relayUrl.orEmpty()) }
    var relayHostId by rememberSaveable { mutableStateOf(saved?.relayHostId.orEmpty()) }
    var relayToken by rememberSaveable { mutableStateOf(saved?.relayToken.orEmpty()) }
    var relayTlsPin by rememberSaveable { mutableStateOf(saved?.relayTlsPin.orEmpty()) }
    var binary by rememberSaveable { mutableStateOf(saved?.binary.orEmpty()) }
    var state by rememberSaveable { mutableStateOf(saved?.state.orEmpty()) }
    var advanced by rememberSaveable { mutableStateOf(false) }
    var importError by rememberSaveable { mutableStateOf("") }
    var saveError by rememberSaveable { mutableStateOf("") }
    var fieldErrors by remember { mutableStateOf(HostFormErrors()) }
    var nameError by remember { mutableStateOf("") }
    var focusError by remember { mutableStateOf<String?>(null) }
    var showConnectionError by remember { mutableStateOf(false) }
    var showDiscard by rememberSaveable { mutableStateOf(false) }
    var crashLog by remember { mutableStateOf(CrashLog.read(context)) }
    var showCrashLog by remember { mutableStateOf(false) }
    var showQrPair by rememberSaveable { mutableStateOf(false) }

    fun leave(exit: () -> Unit) {
        val dirty = keyLoaded || port != "22" || mode != ConnectionMode.DIRECT || platform != HostPlatform.POSIX ||
            listOf(displayName, host, user, pin, relayUrl, relayHostId, relayToken, relayTlsPin, binary, state).any { it.isNotBlank() }
        if (newHost && dirty) showDiscard = true else exit()
    }
    BackHandler { leave(onBack) }
    if (showDiscard) ModexAlertDialog(
        onDismissRequest = { showDiscard = false },
        title = { Text(tr("Discard draft?", "Hủy bản nháp?")) },
        text = { Text(tr("The details and any imported key for this host will be discarded.", "Thông tin đã nhập và khóa đã tải lên cho máy chủ này sẽ bị xóa.")) },
        confirmButton = { TextButton(onClick = onHome) { Text(tr("Discard draft", "Hủy bản nháp"), color = palette.danger) } },
        dismissButton = { TextButton(onClick = { showDiscard = false }) { Text(tr("Keep editing", "Tiếp tục sửa"), color = palette.subtext) } },
    )

    fun submit(connect: Boolean) {
        importError = ""
        saveError = ""
        val cleanName = displayName.trim()
        nameError = when {
            !newHost && cleanName.isEmpty() -> "Enter a host name."
            cleanName.any(Char::isISOControl) -> "Enter a valid display name."
            else -> ""
        }
        fieldErrors = validateHostForm(
            host = host,
            port = port,
            user = user,
            pin = pin,
            binary = binary,
            state = state,
            keyLoaded = keyLoaded,
            mode = mode,
            relayUrl = relayUrl,
            relayHostId = relayHostId,
            relayToken = relayToken,
            relayTlsPin = relayTlsPin,
            platform = platform,
        )
        if (nameError.isNotBlank() || !fieldErrors.isEmpty()) {
            if (fieldErrors.binary.isNotEmpty() || fieldErrors.state.isNotEmpty() || fieldErrors.relayTlsPin.isNotEmpty()) advanced = true
            focusError = when {
                nameError.isNotBlank() -> "name"
                fieldErrors.host.isNotEmpty() -> "host"
                fieldErrors.relayUrl.isNotEmpty() -> "relayUrl"
                fieldErrors.relayHostId.isNotEmpty() -> "relayHostId"
                fieldErrors.relayToken.isNotEmpty() -> "relayToken"
                fieldErrors.user.isNotEmpty() -> "user"
                fieldErrors.port.isNotEmpty() -> "port"
                fieldErrors.pin.isNotEmpty() -> "pin"
                fieldErrors.key.isNotEmpty() -> "key"
                fieldErrors.relayTlsPin.isNotEmpty() -> "relayTlsPin"
                fieldErrors.binary.isNotEmpty() -> "binary"
                else -> "state"
            }
            return
        }
        val resolvedPort = port.trim().toIntOrNull()?.takeIf { it in 1..65535 } ?: 22
        val connection = Connection(
            host = if (mode == ConnectionMode.RELAY && host.isBlank()) "" else host.trim(),
            port = resolvedPort,
            user = user.trim(),
            pin = pin.trim(),
            binary = binary.trim(),
            state = state.trim(),
            mode = mode,
            relayUrl = if (mode == ConnectionMode.DIRECT) "" else relayUrl.trim(),
            relayTlsPin = if (mode == ConnectionMode.DIRECT) "" else relayTlsPin.trim(),
            relayHostId = if (mode == ConnectionMode.DIRECT) "" else relayHostId.trim(),
            relayToken = if (mode == ConnectionMode.DIRECT) "" else relayToken.trim(),
            platform = platform,
        )
        saveError = onSubmit(displayName, connection, connect).orEmpty()
    }
    val keyPicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri != null) try {
            if (!canImport) {
                importError = "Disconnect before replacing the SSH key."
                return@rememberLauncherForActivityResult
            }
            val bytes = context.contentResolver.openInputStream(uri)?.use(::readImportedKey)
                ?: throw java.io.IOException()
            validateImportedKey(bytes)?.let { importError = it; return@rememberLauncherForActivityResult }
            try { onImportKey(bytes) } catch (failure: Exception) { bytes.fill(0); throw failure }
            importError = ""; fieldErrors = fieldErrors.copy(key = "")
        } catch (_: SecurityException) {
            importError = "Android denied access to this file. Copy it to Downloads and select it again."
        } catch (_: java.io.IOException) {
            importError = "Could not read this file. Copy it to Downloads on this phone and select it again."
        } catch (error: IllegalArgumentException) {
            importError = when (error.message) {
                "The selected file is empty.", "The selected file exceeds 256 KiB." -> error.message!!
                else -> "Could not import key. Disconnect and select the file again."
            }
        } catch (_: Exception) {
            importError = "The file provider could not open this file. Copy it to Downloads and select it again."
        }
    }
    val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
    val hostFocus = remember { FocusRequester() }
    val userFocus = remember { FocusRequester() }
    val portFocus = remember { FocusRequester() }
    val pinFocus = remember { FocusRequester() }
    val keyFocus = remember { FocusRequester() }
    val relayUrlFocus = remember { FocusRequester() }
    val relayHostIdFocus = remember { FocusRequester() }
    val relayTokenFocus = remember { FocusRequester() }
    val relayTlsPinFocus = remember { FocusRequester() }
    val binaryFocus = remember { FocusRequester() }
    val stateFocus = remember { FocusRequester() }
    val nameFocus = remember { FocusRequester() }
    val focusManager = LocalFocusManager.current
    val keyboard = LocalSoftwareKeyboardController.current
    LaunchedEffect(focusError, advanced) {
        if (focusError == "key") {
            focusManager.clearFocus()
            keyboard?.hide()
        }
        when (focusError) {
            "name" -> nameFocus
            "host" -> hostFocus
            "relayUrl" -> relayUrlFocus
            "relayHostId" -> relayHostIdFocus
            "relayToken" -> relayTokenFocus
            "relayTlsPin" -> relayTlsPinFocus
            "user" -> userFocus
            "port" -> portFocus
            "pin" -> pinFocus
            "key" -> keyFocus
            "binary" -> binaryFocus
            "state" -> stateFocus
            else -> null
        }?.requestFocus()
        focusError = null
    }
    val toolbarDesc = tr("Host settings toolbar", "Thanh công cụ cài đặt máy chủ")
    val issue = saveError.ifBlank { connectionError }
    val canSave = !connecting
    if (showConnectionError && issue.isNotBlank()) {
        ConnectionIssueDialog(issue, onClose = { showConnectionError = false })
    }
    val savedCrashLog = crashLog
    if (showCrashLog && savedCrashLog != null) {
        CrashLogDialog(
            log = savedCrashLog,
            onCopy = { copyCrashLog(context, savedCrashLog) },
            onClear = {
                CrashLog.clear(context)
                crashLog = null
                showCrashLog = false
            },
            onDismiss = { showCrashLog = false },
        )
    }
    if (showQrPair && newHost && onPairComplete != null) {
        QrPairFlow(
            onDismiss = { showQrPair = false },
            onPrefill = { payload, chosenName ->
                if (chosenName.isNotBlank()) {
                    displayName = chosenName.take(80)
                    nameError = ""
                }
                modeName = ConnectionMode.DIRECT.id
                platformName = payload.platform.id
                host = payload.host
                port = payload.port.toString()
                user = payload.user
                pin = payload.sshPin
                binary = payload.binary
                state = payload.state
                if (payload.binary.isNotBlank() || payload.state.isNotBlank()) {
                    advanced = true
                }
                fieldErrors = HostFormErrors()
                saveError = ""
                showQrPair = false
            },
            onPairComplete = { name, conn, key, connectNow ->
                val err = onPairComplete(name, conn, key, connectNow)
                if (err.isNullOrBlank()) showQrPair = false
                err
            },
        )
    }
    val nameChanged = displayName.trim() != hostName.trim()
    val connectionChanged = hasHostConnectionFormChanges(
        saved = saved,
        mode = mode,
        platform = platform,
        host = host,
        port = port,
        user = user,
        pin = pin,
        binary = binary,
        state = state,
        relayUrl = relayUrl,
        relayTlsPin = relayTlsPin,
        relayHostId = relayHostId,
        relayToken = relayToken,
    )
    val bottomMode = resolveHostSettingsBottomMode(
        newHost = newHost,
        connected = connected,
        connecting = connecting,
        nameChanged = nameChanged,
        connectionChanged = connectionChanged,
    )
    val hasHostOpsSnapshot = hostReloadState.status != null ||
        hostUpdateState.checkResult != null ||
        hostStorageState.status != null ||
        hostDoctorState.report != null ||
        hostExtensionsState.snapshot != null
    val showHostOpsCards = !newHost && (connected || hostOpsRefreshing || (connecting && hasHostOpsSnapshot))
    val effectiveReloadState = if (hostOpsRefreshing || (connecting && !connected)) {
        hostReloadState.copy(loading = true)
    } else hostReloadState
    val effectiveUpdateState = if (hostOpsRefreshing || (connecting && !connected)) {
        hostUpdateState.copy(checking = true)
    } else hostUpdateState
    val effectiveStorageState = if (hostOpsRefreshing || (connecting && !connected)) {
        hostStorageState.copy(loading = true)
    } else hostStorageState
    ModexLiquidGlassScaffold(
        defaultTopClearance = 88.dp,
        defaultBottomClearance = 72.dp,
        topBar = {
            ModexGlassTopBar(applyStatusBarPadding = true, applyHorizontalCutoutPadding = true, showDivider = !glassy) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .heightIn(min = 56.dp)
                        .padding(horizontal = 8.dp, vertical = 4.dp)
                        .semantics { contentDescription = toolbarDesc },
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    ModexHeaderCircleButton(
                        icon = ChatIcon.Back,
                        description = tr("Back", "Quay lại"),
                        onClick = { leave(onBack) },
                    )
                    Text(
                        if (newHost) tr("Add host", "Thêm máy chủ") else tr("Host settings", "Cài đặt máy chủ"),
                        style = MaterialTheme.typography.titleMedium,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    if (newHost && onPairComplete != null) {
                        QrScanTopBarButton(onClick = { showQrPair = true })
                    }
                    ModexHeaderCircleButton(
                        icon = ChatIcon.Computer,
                        description = tr("All hosts", "Tất cả máy chủ"),
                        onClick = { leave(onHome) },
                    )
                }
            }
        },
        bottomBar = {
            ModexGlassBottomBar(
                applyNavigationBarPadding = true,
                applyImePadding = true,
                applyHorizontalCutoutPadding = true,
                showDivider = !glassy,
            ) {
                Column(
                    Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 16.dp),
                ) {
                    if (issue.isNotBlank()) TextButton(onClick = { showConnectionError = true }) {
                        Text(issue, maxLines = 2, overflow = TextOverflow.Ellipsis, color = palette.danger, style = MaterialTheme.typography.bodySmall)
                    }
                    Row(Modifier.fillMaxWidth().padding(vertical = 8.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        val pillPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp)
                        val dangerOutlineColors = ButtonDefaults.outlinedButtonColors(
                            containerColor = cardControlSurfaceColor(palette),
                            contentColor = palette.danger,
                        )
                        val dangerOutlineBorder = androidx.compose.foundation.BorderStroke(0.5.dp, palette.danger.copy(alpha = 0.45f))
                        when (bottomMode) {
                            HostSettingsBottomMode.DISCONNECTED -> {
                                OutlinedButton(
                                    onClick = { submit(false) },
                                    enabled = canSave,
                                    contentPadding = pillPadding,
                                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Save host", "Lưu máy chủ"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                                Button(
                                    onClick = { submit(true) },
                                    enabled = canSave,
                                    contentPadding = pillPadding,
                                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Connect", "Kết nối"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                            }
                            HostSettingsBottomMode.CONNECTING -> {
                                if (onDisconnect != null) {
                                    OutlinedButton(
                                        onClick = onDisconnect,
                                        colors = dangerOutlineColors,
                                        border = if (LocalModexUiStyle.current == ModexUiStyle.BASIC) dangerOutlineBorder else null,
                                        contentPadding = pillPadding,
                                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                    ) {
                                        Text(tr("Cancel", "Hủy"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                Button(
                                    onClick = {},
                                    enabled = false,
                                    contentPadding = pillPadding,
                                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Connecting…", "Đang kết nối…"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                            }
                            HostSettingsBottomMode.CONNECTED_CLEAN -> {
                                if (onDisconnect != null) {
                                    OutlinedButton(
                                        onClick = onDisconnect,
                                        colors = dangerOutlineColors,
                                        border = if (LocalModexUiStyle.current == ModexUiStyle.BASIC) dangerOutlineBorder else null,
                                        contentPadding = pillPadding,
                                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                    ) {
                                        Text(tr("Disconnect", "Ngắt kết nối"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                OutlinedButton(
                                    onClick = { leave(onBack) },
                                    contentPadding = pillPadding,
                                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Done", "Xong"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                            }
                            HostSettingsBottomMode.CONNECTED_NAME_ONLY -> {
                                if (onDisconnect != null) {
                                    OutlinedButton(
                                        onClick = onDisconnect,
                                        colors = dangerOutlineColors,
                                        border = if (LocalModexUiStyle.current == ModexUiStyle.BASIC) dangerOutlineBorder else null,
                                        contentPadding = pillPadding,
                                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                    ) {
                                        Text(tr("Disconnect", "Ngắt kết nối"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                                Button(
                                    onClick = { submit(false) },
                                    contentPadding = pillPadding,
                                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Save", "Lưu"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                            }
                            HostSettingsBottomMode.CONNECTED_DIRTY_CONN -> {
                                OutlinedButton(
                                    onClick = { submit(false) },
                                    contentPadding = pillPadding,
                                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Save", "Lưu"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                                Button(
                                    onClick = { submit(true) },
                                    contentPadding = pillPadding,
                                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Save & reconnect", "Lưu & nối lại"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        }
                    }
                }
            }
        },
    ) { scaffoldPadding ->
        Column(
            Modifier
                .fillMaxSize()
                .verticalScroll(rememberScrollState())
                .modexSymmetricCutoutHorizontalPadding(16.dp)
                .padding(
                    top = scaffoldPadding.calculateTopPadding() + 10.dp,
                    bottom = scaffoldPadding.calculateBottomPadding() + 16.dp,
                ),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (showHostOpsCards && onRefreshHostReload != null && onStartHostReload != null && onCancelHostReload != null) {
                LaunchedEffect(connected) {
                    if (connected && !hostReloadState.loading && !hostReloadState.acting && !hostReloadState.unsupported) {
                        onRefreshHostReload()
                    }
                }
                HostReloadCard(
                    state = effectiveReloadState,
                    onRefresh = onRefreshHostReload,
                    onStartReload = onStartHostReload,
                    onCancelReload = onCancelHostReload,
                    modifier = Modifier.padding(top = 4.dp),
                )
            }
            if (showHostOpsCards && onCheckHostUpdate != null && onApplyHostUpdate != null) {
                LaunchedEffect(connected) {
                    if (
                        connected &&
                        hostUpdateState.checkResult == null &&
                        !hostUpdateState.checking &&
                        !hostUpdateState.updating &&
                        !hostUpdateState.unsupported
                    ) {
                        onCheckHostUpdate()
                    }
                }
                HostUpdateCard(
                    state = effectiveUpdateState,
                    onCheck = onCheckHostUpdate,
                    onApply = onApplyHostUpdate,
                )
            }
            if (
                showHostOpsCards &&
                onRefreshHostStorage != null &&
                onPreviewHostStorageCleanup != null &&
                onRunHostStorageCleanup != null
            ) {
                LaunchedEffect(connected) {
                    if (
                        connected &&
                        hostStorageState.status == null &&
                        !hostStorageState.loading &&
                        !hostStorageState.cleaning &&
                        !hostStorageState.unsupported
                    ) {
                        onRefreshHostStorage()
                    }
                }
                HostStorageCard(
                    state = effectiveStorageState,
                    onRefresh = onRefreshHostStorage,
                    onPreviewCleanup = onPreviewHostStorageCleanup,
                    onRunCleanup = onRunHostStorageCleanup,
                    onClearPreview = onClearHostStoragePreview ?: {},
                )
            }
            if (showHostOpsCards && onRunHostDoctor != null) {
                HostDoctorCard(
                    state = hostDoctorState,
                    onRun = onRunHostDoctor,
                )
            }
            if (
                showHostOpsCards &&
                onRefreshHostExtensions != null &&
                onToggleHostMcp != null &&
                onToggleHostSkill != null
            ) {
                LaunchedEffect(connected, selectedWorkspace) {
                    if (
                        connected &&
                        (hostExtensionsState.snapshot == null || hostExtensionsState.loadedWorkspace != selectedWorkspace.trim()) &&
                        !hostExtensionsState.loading &&
                        !hostExtensionsState.unsupported
                    ) {
                        onRefreshHostExtensions()
                    }
                }
                HostExtensionsCard(
                    state = hostExtensionsState,
                    onRefresh = onRefreshHostExtensions,
                    onToggleMcp = onToggleHostMcp,
                    onToggleSkill = onToggleHostSkill,
                )
            }
            if (
                !newHost &&
                computerSupported &&
                onRefreshComputer != null &&
                onUpdateComputerConfig != null &&
                onOpenComputerView != null &&
                onPanicStopComputer != null
            ) {
                HostComputerCard(
                    connected = connected,
                    supported = computerSupported,
                    state = computerState,
                    onRefresh = onRefreshComputer,
                    onUpdateConfig = onUpdateComputerConfig,
                    onOpenComputerView = onOpenComputerView,
                    onPanicStop = onPanicStopComputer,
                    onClearBrowserProfile = onClearBrowserProfile ?: {},
                    onConnectBrowser = onConnectBrowser ?: {},
                    onReloadBrowserExtension = onReloadBrowserExtension ?: {},
                    onRegisterMcp = onRegisterComputerMcp ?: { _, _ -> },
                )
            }
            OutlinedTextField(displayName, { displayName = it.take(80); nameError = "" }, label = { Text(if (newHost) tr("Display name (optional)", "Tên hiển thị (tùy chọn)") else tr("Host name", "Tên máy chủ")) },
                singleLine = true, isError = nameError.isNotBlank(), supportingText = nameError.takeIf(String::isNotBlank)?.let { error -> { Text(localizeHostError(error)) } },
                shape = fieldShape, colors = fieldColors,
                modifier = Modifier.fillMaxWidth().focusRequester(nameFocus))
            ModexSegmentedControl(
                options = listOf(
                    ConnectionMode.DIRECT to tr("Direct SSH", "SSH trực tiếp"),
                    ConnectionMode.RELAY to "Cloud Relay",
                    ConnectionMode.AUTO to tr("Auto", "Tự động"),
                ),
                selected = mode,
                onSelect = { modeName = it.id },
            )
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Text(
                    tr("Host OS", "Hệ điều hành"),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.subtext,
                    maxLines = 1,
                )
                ModexSegmentedControl(
                    options = listOf(
                        HostPlatform.POSIX to "Linux / macOS",
                        HostPlatform.WINDOWS to "Windows",
                    ),
                    selected = platform,
                    onSelect = { platformName = it.id },
                    compact = true,
                    modifier = Modifier.weight(1f),
                )
            }
            if (mode == ConnectionMode.DIRECT || mode == ConnectionMode.AUTO) {
                OutlinedTextField(host, { host = it }, label = { Text(if (mode == ConnectionMode.AUTO) tr("LAN hostname or IP", "Tên máy LAN hoặc IP") else tr("Hostname or IP", "Tên máy hoặc IP")) }, singleLine = true, isError = fieldErrors.host.isNotEmpty(), supportingText = fieldErrors.host.takeIf(String::isNotEmpty)?.let { error -> { Text(localizeHostError(error)) } }, shape = fieldShape, colors = fieldColors, modifier = Modifier.fillMaxWidth().focusRequester(hostFocus))
            }
            if (mode == ConnectionMode.RELAY || mode == ConnectionMode.AUTO) {
                OutlinedTextField(relayUrl, { relayUrl = it }, label = { Text(tr("Relay URL", "URL Relay")) }, placeholder = { Text(BuildConfig.MODEX_CLOUD_URL.ifBlank { "https://relay.modex.io.vn" }) }, singleLine = true, isError = fieldErrors.relayUrl.isNotEmpty(), supportingText = fieldErrors.relayUrl.takeIf(String::isNotEmpty)?.let { error -> { Text(localizeHostError(error)) } }, shape = fieldShape, colors = fieldColors, modifier = Modifier.fillMaxWidth().focusRequester(relayUrlFocus))
                OutlinedTextField(relayHostId, { relayHostId = it }, label = { Text(tr("Relay Host ID", "ID máy chủ Relay")) }, singleLine = true, isError = fieldErrors.relayHostId.isNotEmpty(), supportingText = fieldErrors.relayHostId.takeIf(String::isNotEmpty)?.let { error -> { Text(localizeHostError(error)) } }, shape = fieldShape, colors = fieldColors, modifier = Modifier.fillMaxWidth().focusRequester(relayHostIdFocus))
                OutlinedTextField(relayToken, { relayToken = it }, label = { Text(tr("Relay client token", "Token máy khách Relay")) }, singleLine = true, isError = fieldErrors.relayToken.isNotEmpty(), supportingText = fieldErrors.relayToken.takeIf(String::isNotEmpty)?.let { error -> { Text(localizeHostError(error)) } }, shape = fieldShape, colors = fieldColors, modifier = Modifier.fillMaxWidth().focusRequester(relayTokenFocus))
            }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(user, { user = it }, label = { Text(tr("SSH username", "Tên người dùng SSH")) }, singleLine = true, isError = fieldErrors.user.isNotEmpty(), shape = fieldShape, colors = fieldColors, modifier = Modifier.weight(2f).focusRequester(userFocus))
                if (mode == ConnectionMode.DIRECT || mode == ConnectionMode.AUTO) {
                    OutlinedTextField(port, { port = it }, label = { Text(tr("Port", "Cổng")) }, singleLine = true, isError = fieldErrors.port.isNotEmpty(), shape = fieldShape, colors = fieldColors, modifier = Modifier.weight(1f).focusRequester(portFocus),
                        keyboardOptions = androidx.compose.foundation.text.KeyboardOptions(keyboardType = androidx.compose.ui.text.input.KeyboardType.Number))
                }
            }
            if (fieldErrors.user.isNotEmpty() || ((mode == ConnectionMode.DIRECT || mode == ConnectionMode.AUTO) && fieldErrors.port.isNotEmpty())) {
                Column(Modifier.fillMaxWidth().padding(start = 12.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    if (fieldErrors.user.isNotEmpty()) {
                        Text(localizeHostError(fieldErrors.user), color = palette.danger, style = MaterialTheme.typography.bodySmall)
                    }
                    if ((mode == ConnectionMode.DIRECT || mode == ConnectionMode.AUTO) && fieldErrors.port.isNotEmpty()) {
                        Text(localizeHostError(fieldErrors.port), color = palette.danger, style = MaterialTheme.typography.bodySmall)
                    }
                }
            }
            OutlinedTextField(
                pin,
                { pin = it },
                label = { Text(tr("SSH fingerprint", "Dấu vân tay SSH")) },
                placeholder = { Text("SHA256:…") },
                singleLine = true,
                isError = fieldErrors.pin.isNotEmpty(),
                supportingText = {
                    val pinError = fieldErrors.pin
                    Text(
                        if (pinError.isNotBlank()) localizeHostError(pinError)
                        else tr("Paste the verified SHA256 host-key fingerprint.", "Dán dấu vân tay khóa máy chủ SHA256 đã xác minh."),
                    )
                },
                shape = fieldShape,
                colors = fieldColors,
                modifier = Modifier.fillMaxWidth().focusRequester(pinFocus),
            )
            OutlinedButton(onClick = {
                // Returning from the picker must not auto-reconnect with the old key.
                focusManager.clearFocus()
                keyboard?.hide()
                beforePickKey()
                importError = ""
                keyPicker.launch(arrayOf("*/*"))
            }, enabled = canImport, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp).focusRequester(keyFocus)) {
                Text(if (keyLoaded) tr("Replace SSH key", "Thay khóa SSH") else tr("Import SSH key", "Nhập khóa SSH"))
            }
            val keyHint = importError.ifBlank { fieldErrors.key }
            Text(
                if (keyHint.isNotBlank()) localizeHostError(keyHint)
                else tr("Use a supported unencrypted private key.", "Dùng khóa riêng chưa mã hóa được hỗ trợ."),
                color = if (keyHint.isNotBlank()) palette.danger else palette.subtext,
                style = MaterialTheme.typography.bodySmall,
            )
            TextButton(onClick = { advanced = !advanced }) {
                ChatGlyph(if (advanced) ChatIcon.ChevronDown else ChatIcon.ChevronRight)
                Spacer(Modifier.width(6.dp))
                Text(tr("Advanced settings", "Cài đặt nâng cao"))
            }
            if (advanced) {
                if (mode == ConnectionMode.RELAY || mode == ConnectionMode.AUTO) {
                    OutlinedTextField(relayTlsPin, { relayTlsPin = it }, label = { Text(tr("Relay TLS fingerprint (optional)", "Dấu vân tay TLS Relay (tùy chọn)")) }, placeholder = { Text(tr("Leave blank for HTTPS CA", "Để trống để dùng HTTPS CA")) }, singleLine = true, isError = fieldErrors.relayTlsPin.isNotEmpty(), supportingText = fieldErrors.relayTlsPin.takeIf(String::isNotEmpty)?.let { error -> { Text(localizeHostError(error)) } }, shape = fieldShape, colors = fieldColors, modifier = Modifier.fillMaxWidth().focusRequester(relayTlsPinFocus))
                }
                val binaryPlaceholder = if (platform == HostPlatform.WINDOWS) "C:\\Users\\...\\modex-host.exe" else "~/.local/bin/modex-host"
                val statePlaceholder = if (platform == HostPlatform.WINDOWS) "C:\\Users\\...\\modex-phone" else "~/.local/state/modex-phone"
                OutlinedTextField(binary, { binary = it }, label = { Text(tr("Host binary", "Tệp thực thi máy chủ")) }, placeholder = { Text(binaryPlaceholder) }, singleLine = true, isError = fieldErrors.binary.isNotEmpty(), supportingText = fieldErrors.binary.takeIf(String::isNotEmpty)?.let { error -> { Text(localizeHostError(error)) } }, shape = fieldShape, colors = fieldColors, modifier = Modifier.fillMaxWidth().focusRequester(binaryFocus))
                OutlinedTextField(state, { state = it }, label = { Text(tr("State directory", "Thư mục trạng thái")) }, placeholder = { Text(statePlaceholder) }, singleLine = true, isError = fieldErrors.state.isNotEmpty(), supportingText = fieldErrors.state.takeIf(String::isNotEmpty)?.let { error -> { Text(localizeHostError(error)) } }, shape = fieldShape, colors = fieldColors, modifier = Modifier.fillMaxWidth().focusRequester(stateFocus))
                Text(tr("Leave blank for defaults. Custom paths must be absolute.", "Để trống để dùng mặc định. Đường dẫn tùy chỉnh phải là đường dẫn tuyệt đối."), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
            }
            if (crashLog != null) {
                TextButton(onClick = { showCrashLog = true }) { Text(tr("View last crash log", "Xem nhật ký lỗi gần nhất")) }
            }
            if (onDisconnect != null && bottomMode == HostSettingsBottomMode.CONNECTED_DIRTY_CONN) {
                TextButton(onClick = onDisconnect) { Text(tr("Disconnect", "Ngắt kết nối"), color = palette.danger) }
            }
        }
    }
}

@Composable
private fun localizeHostError(raw: String): String = when (raw) {
    "Enter a host name." -> tr(raw, "Nhập tên máy chủ.")
    "Enter a valid display name." -> tr(raw, "Nhập tên hiển thị hợp lệ.")
    "Disconnect before replacing the SSH key." -> tr(raw, "Ngắt kết nối trước khi thay khóa SSH.")
    "Android denied access to this file. Copy it to Downloads and select it again." -> tr(raw, "Android từ chối truy cập tệp này. Hãy sao chép tệp vào thư mục Tải xuống rồi chọn lại.")
    "Could not read this file. Copy it to Downloads on this phone and select it again." -> tr(raw, "Không thể đọc tệp này. Hãy sao chép tệp vào thư mục Tải xuống trên điện thoại rồi chọn lại.")
    "The selected file is empty." -> tr(raw, "Tệp đã chọn bị trống.")
    "The selected file exceeds 256 KiB." -> tr(raw, "Tệp đã chọn vượt quá 256 KiB.")
    "Could not import key. Disconnect and select the file again." -> tr(raw, "Không thể nhập khóa. Hãy ngắt kết nối rồi chọn lại tệp.")
    "The file provider could not open this file. Copy it to Downloads and select it again." -> tr(raw, "Trình quản lý tệp không thể mở tệp này. Hãy sao chép tệp vào thư mục Tải xuống rồi chọn lại.")
    "Enter a hostname or IP address without spaces." -> tr(raw, "Nhập tên máy hoặc địa chỉ IP không có khoảng trắng.")
    "Enter a port from 1 to 65535." -> tr(raw, "Nhập cổng từ 1 đến 65535.")
    "Enter the SSH username." -> tr(raw, "Nhập tên người dùng SSH.")
    "Paste the verified SHA256 fingerprint." -> tr(raw, "Dán dấu vân tay SHA256 đã xác minh.")
    "Use an absolute path or leave blank." -> tr(raw, "Dùng đường dẫn tuyệt đối hoặc để trống.")
    "Import an unencrypted SSH private key." -> tr(raw, "Nhập khóa riêng SSH chưa mã hóa.")
    "Enter an https:// or wss:// relay URL." -> tr(raw, "Nhập URL relay bắt đầu bằng https:// hoặc wss://.")
    "Enter the Relay Host ID." -> tr(raw, "Nhập ID máy chủ Relay.")
    "Paste the Relay client token." -> tr(raw, "Dán token máy khách Relay.")
    "Leave blank for HTTPS CA, or paste a SHA256 TLS pin." -> tr(raw, "Để trống để dùng HTTPS CA, hoặc dán dấu vân tay TLS SHA256.")
    "Import a supported unencrypted SSH private key." -> tr(raw, "Nhập khóa riêng SSH chưa mã hóa được hỗ trợ.")
    else -> raw
}
