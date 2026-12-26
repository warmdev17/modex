package dev.modex

import android.Manifest
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.view.ViewGroup
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.camera.core.CameraSelector
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.Preview
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.view.PreviewView
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.ContextCompat
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

private enum class QrPairStage { Scanner, PasteCode, Confirm }

private class QrPendingSuccess(
    val name: String,
    val connection: Connection,
    val key: ByteArray,
    val warnings: List<String>,
)

@Composable
internal fun QrScanTopBarButton(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    FilledTonalButton(
        onClick = onClick,
        colors = ButtonDefaults.filledTonalButtonColors(
            containerColor = modexGlassSurfaceColor(palette.surface, palette),
            contentColor = palette.accent,
        ),
        elevation = null,
        border = modexGlassBorder(palette),
        contentPadding = PaddingValues(horizontal = 10.dp),
        modifier = modifier.heightIn(min = 48.dp),
    ) {
        ChatGlyph(ChatIcon.QrCode, color = palette.accent, glyphSize = 18.dp)
        Spacer(Modifier.width(6.dp))
        Text(tr("Scan QR", "Quét QR"), maxLines = 1, softWrap = false)
    }
}

@Composable
internal fun QrPairFlow(
    onDismiss: () -> Unit,
    onPrefill: (QrPairingPayload, String) -> Unit,
    onPairComplete: (name: String, connection: Connection, key: ByteArray, connectNow: Boolean) -> String?,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var stageName by rememberSaveable { mutableStateOf(QrPairStage.Scanner.name) }
    val stage = QrPairStage.entries.firstOrNull { it.name == stageName } ?: QrPairStage.Scanner
    var scannedUri by rememberSaveable { mutableStateOf("") }
    var pasteInput by rememberSaveable { mutableStateOf("") }
    var pasteError by rememberSaveable { mutableStateOf("") }
    var parsedPayload by remember { mutableStateOf<QrPairingPayload?>(null) }
    var customName by rememberSaveable { mutableStateOf("") }
    var pairingBusy by remember { mutableStateOf(false) }
    var pairingError by rememberSaveable { mutableStateOf("") }
    var pendingWarningSave by remember { mutableStateOf<QrPendingSuccess?>(null) }

    LaunchedEffect(scannedUri) {
        if (parsedPayload == null && scannedUri.isNotBlank()) {
            parsedPayload = parseQrPairingUri(scannedUri).getOrNull()
        }
    }
    DisposableEffect(Unit) {
        onDispose {
            pendingWarningSave?.key?.fill(0)
            pendingWarningSave = null
        }
    }

    fun selectPayload(uri: String, payload: QrPairingPayload) {
        scannedUri = uri
        parsedPayload = payload
        customName = payload.displayName
        pairingError = ""
        stageName = QrPairStage.Confirm.name
    }

    fun closeFlow() {
        pendingWarningSave?.key?.fill(0)
        pendingWarningSave = null
        onDismiss()
    }

    fun submitWarningHost(connectNow: Boolean) {
        val pending = pendingWarningSave ?: return
        try {
            val saveErr = onPairComplete(pending.name, pending.connection, pending.key, connectNow)
            if (saveErr.isNullOrBlank()) {
                pending.key.fill(0)
                pendingWarningSave = null
            } else {
                pairingError = saveErr
                pending.key.fill(0)
                pendingWarningSave = null
            }
        } catch (t: Throwable) {
            pending.key.fill(0)
            pendingWarningSave = null
            pairingError = t.message.orEmpty()
        }
    }

    val warningHost = pendingWarningSave
    if (warningHost != null) {
        val copyCmd = remember(warningHost) { extractWindowsPowerShellCommand(warningHost.warnings) }
        QrPairWarningsDialog(
            warnings = warningHost.warnings,
            hasCommandSnippet = copyCmd != null,
            onCopy = {
                copyTextToClipboard(context, copyCmd ?: warningHost.warnings.joinToString("\n\n"))
            },
            onSaveOnly = { submitWarningHost(connectNow = false) },
            onConnectAnyway = { submitWarningHost(connectNow = true) },
            onDismiss = { closeFlow() },
        )
        return
    }

    when (stage) {
        QrPairStage.Scanner -> QrScannerDialog(
            onBack = ::closeFlow,
            onOpenPaste = {
                pasteError = ""
                stageName = QrPairStage.PasteCode.name
            },
            onDecodedPayload = { uri, payload -> selectPayload(uri, payload) },
        )
        QrPairStage.PasteCode -> QrPasteCodeSheet(
            text = pasteInput,
            error = pasteError,
            onTextChange = {
                pasteInput = it
                pasteError = ""
            },
            onPasteClipboard = {
                val clip = readClipboardText(context)
                if (clip.isNullOrBlank()) {
                    pasteError = trNow("Clipboard has no pairing code.", "Bộ nhớ tạm chưa có mã ghép nối.")
                } else {
                    pasteInput = clip.trim()
                    pasteError = ""
                }
            },
            onContinue = {
                parseQrPairingUri(pasteInput).fold(
                    onSuccess = { payload -> selectPayload(pasteInput.trim(), payload) },
                    onFailure = { err -> pasteError = localizeQrError(err.message.orEmpty()) },
                )
            },
            onDismiss = { stageName = QrPairStage.Scanner.name },
        )
        QrPairStage.Confirm -> {
            val payload = parsedPayload
            if (payload == null) {
                LaunchedEffect(Unit) { stageName = QrPairStage.Scanner.name }
                return
            }
            QrConfirmSheet(
                payload = payload,
                displayName = customName,
                busy = pairingBusy,
                error = pairingError,
                onDisplayNameChange = { customName = it.filterNot(Char::isISOControl).take(80) },
                onPairAndConnect = {
                    if (pairingBusy) return@QrConfirmSheet
                    pairingBusy = true
                    pairingError = ""
                    val deviceLabel = buildDevicePairingLabel()
                    scope.launch {
                        try {
                            val (privKeyPem, exchangeRes) = withContext(Dispatchers.IO + NonCancellable) {
                                performQrHostPairing(payload, deviceLabel)
                            }
                            val resolvedName = customName.trim().ifBlank { payload.displayName }.ifBlank { exchangeRes.resolvedHost }
                            val conn = payload.toConnection(exchangeRes.resolvedHost)
                            if (exchangeRes.warnings.isNotEmpty() && isActive) {
                                pendingWarningSave?.key?.fill(0)
                                pendingWarningSave = QrPendingSuccess(resolvedName, conn, privKeyPem, exchangeRes.warnings)
                            } else {
                                try {
                                    val saveErr = withContext(NonCancellable) {
                                        onPairComplete(resolvedName, conn, privKeyPem, true)
                                    }
                                    if (!saveErr.isNullOrBlank()) pairingError = saveErr
                                } finally {
                                    privKeyPem.fill(0)
                                }
                            }
                        } catch (err: QrPairingException) {
                            pairingError = localizeQrExchangeFailure(err)
                        } catch (err: Exception) {
                            pairingError = err.message ?: trNow("Pairing failed.", "Ghép nối thất bại.")
                        } finally {
                            pairingBusy = false
                        }
                    }
                },
                onFillOnly = {
                    val chosenName = customName.trim().ifBlank { payload.displayName }
                    onPrefill(payload, chosenName)
                    closeFlow()
                },
                onScanAnother = {
                    pairingError = ""
                    stageName = QrPairStage.Scanner.name
                },
                onDismiss = ::closeFlow,
            )
        }
    }
}

@Composable
private fun QrScannerDialog(
    onBack: () -> Unit,
    onOpenPaste: () -> Unit,
    onDecodedPayload: (String, QrPairingPayload) -> Unit,
) {
    val context = LocalContext.current
    val palette = LocalModexPalette.current
    val hasCameraFeature = remember(context) {
        context.packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY)
    }
    var cameraGranted by remember {
        mutableStateOf(
            ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED,
        )
    }
    var cameraRequested by rememberSaveable { mutableStateOf(false) }
    var cameraBindError by rememberSaveable { mutableStateOf("") }
    var nonModexHint by rememberSaveable { mutableStateOf("") }

    val permissionLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        cameraGranted = granted
        cameraRequested = true
    }
    val lifecycleOwner = LocalLifecycleOwner.current
    DisposableEffect(lifecycleOwner, context) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) {
                val nowGranted = ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED
                cameraGranted = nowGranted
                if (nowGranted) cameraBindError = ""
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }

    Dialog(
        onDismissRequest = onBack,
        properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false),
    ) {
        SyncDialogSystemBars(palette, clearDimBehind = false)
        val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
        Box(Modifier.fillMaxSize().modexAmbientGlassBackdrop()) {
        Surface(
            color = if (glassy) Color.Transparent else palette.base,
            contentColor = palette.text,
            modifier = Modifier.fillMaxSize(),
        ) {
            Column(Modifier.fillMaxSize().safeDrawingPadding()) {
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 56.dp).padding(horizontal = 8.dp, vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    ModexHeaderCircleButton(
                        icon = ChatIcon.Back,
                        description = tr("Back", "Quay lại"),
                        onClick = onBack,
                    )
                    Text(
                        tr("Scan pairing QR", "Quét mã ghép nối"),
                        style = MaterialTheme.typography.titleMedium,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    TextButton(
                        onClick = onOpenPaste,
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(tr("Paste", "Dán"), color = palette.accent, softWrap = false)
                    }
                }
                HorizontalDivider(color = palette.hairline)

                Box(Modifier.weight(1f).fillMaxWidth()) {
                    when {
                        !hasCameraFeature || cameraBindError.isNotBlank() -> QrCameraFallbackCard(
                            title = tr("Camera unavailable", "Camera không khả dụng"),
                            body = cameraBindError.ifBlank {
                                tr(
                                    "This device does not expose a usable camera. Paste the modex://pair/v1 code printed by modex pair instead.",
                                    "Thiết bị này không có camera khả dụng. Hãy dán mã modex://pair/v1 do lệnh modex pair in ra.",
                                )
                            },
                            primaryLabel = tr("Paste pairing code", "Dán mã ghép nối"),
                            onPrimary = onOpenPaste,
                            secondaryLabel = null,
                            onSecondary = null,
                        )
                        !cameraGranted -> QrCameraFallbackCard(
                            title = tr("Camera access needed", "Cần quyền truy cập camera"),
                            body = tr(
                                "Modex processes QR codes 100% locally on your phone to connect over LAN or Tailscale. Or paste the pairing URI manually.",
                                "Modex quét mã QR hoàn toàn cục bộ trên điện thoại để kết nối qua LAN hoặc Tailscale. Hoặc bạn có thể dán trực tiếp đường dẫn ghép nối.",
                            ),
                            primaryLabel = if (cameraRequested) tr("Open settings", "Mở cài đặt") else tr("Allow camera", "Cho phép camera"),
                            onPrimary = {
                                if (cameraRequested) {
                                    openAppDetailsSettings(context)
                                } else {
                                    permissionLauncher.launch(Manifest.permission.CAMERA)
                                }
                            },
                            secondaryLabel = tr("Paste pairing code", "Dán mã ghép nối"),
                            onSecondary = onOpenPaste,
                        )
                        else -> QrCameraPreview(
                            onDecodedPayload = onDecodedPayload,
                            onInvalidQrScanned = {
                                nonModexHint = trNow(
                                    "Scanned QR is not a Modex pairing code.",
                                    "Mã QR vừa quét không phải mã ghép nối Modex.",
                                )
                            },
                            onCameraUnavailable = { msg -> cameraBindError = msg },
                        )
                    }

                    if (nonModexHint.isNotBlank()) {
                        val hintShape = RoundedCornerShape(10.dp)
                        Surface(
                            color = modexGlassSurfaceColor(palette.mantle, palette, strong = true),
                            shape = hintShape,
                            border = modexGlassBorder(palette, accent = palette.danger.copy(alpha = 0.6f)),
                            modifier = Modifier.align(Alignment.TopCenter).padding(16.dp),
                        ) {
                            Text(
                                nonModexHint,
                                color = palette.danger,
                                style = MaterialTheme.typography.bodySmall,
                                modifier = Modifier
                                    .modexGlassSheen(hintShape, palette, strong = true)
                                    .padding(horizontal = 12.dp, vertical = 8.dp),
                            )
                        }
                    }
                }

                val showingFallback = !hasCameraFeature || cameraBindError.isNotBlank() || !cameraGranted
                HorizontalDivider(color = softHairline(palette), thickness = 0.5.dp)
                Column(
                    Modifier
                        .fillMaxWidth()
                        .background(modexGlassSurfaceColor(palette.mantle, palette, strong = true))
                        .modexGlassSheen(RoundedCornerShape(0.dp), palette, strong = true)
                        .padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Text(
                        tr(
                            "Run modex pair on your computer terminal and frame the QR code.",
                            "Chạy lệnh modex pair trong terminal máy tính và đưa mã QR vào khung.",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                    if (!showingFallback) {
                        OutlinedButton(
                            onClick = onOpenPaste,
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            contentPadding = PaddingValues(horizontal = 12.dp),
                        ) {
                            Text(tr("Paste pairing code", "Dán mã ghép nối"), maxLines = 1, softWrap = false)
                        }
                    }
                }
            }
        }
        }
    }
}

@Composable
private fun QrCameraFallbackCard(
    title: String,
    body: String,
    primaryLabel: String,
    onPrimary: () -> Unit,
    secondaryLabel: String?,
    onSecondary: (() -> Unit)?,
) {
    val palette = LocalModexPalette.current
    val iconShape = RoundedCornerShape(10.dp)
    Box(Modifier.fillMaxSize().padding(20.dp), contentAlignment = Alignment.Center) {
        ModexGlassCard(
            shape = RoundedCornerShape(12.dp),
            baseColor = palette.mantle,
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Surface(
                    color = modexGlassSurfaceColor(palette.surface, palette),
                    shape = iconShape,
                    border = modexGlassBorder(palette),
                    modifier = Modifier.size(44.dp),
                ) {
                    Box(Modifier.modexGlassSheen(iconShape, palette), contentAlignment = Alignment.Center) {
                        ChatGlyph(ChatIcon.QrCode, color = palette.accent, glyphSize = 22.dp)
                    }
                }
                Text(title, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                Text(body, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                Button(
                    onClick = onPrimary,
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 12.dp),
                ) {
                    Text(primaryLabel, maxLines = 1, softWrap = false)
                }
                if (secondaryLabel != null && onSecondary != null) {
                    OutlinedButton(
                        onClick = onSecondary,
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        contentPadding = PaddingValues(horizontal = 12.dp),
                    ) {
                        Text(secondaryLabel, maxLines = 1, softWrap = false)
                    }
                }
            }
        }
    }
}

@Composable
private fun QrCameraPreview(
    onDecodedPayload: (String, QrPairingPayload) -> Unit,
    onInvalidQrScanned: () -> Unit,
    onCameraUnavailable: (String) -> Unit,
) {
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val palette = LocalModexPalette.current
    val previewView = remember(context) {
        PreviewView(context).apply {
            layoutParams = ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
            scaleType = PreviewView.ScaleType.FILL_CENTER
        }
    }

    DisposableEffect(lifecycleOwner, previewView) {
        val executor = Executors.newSingleThreadExecutor()
        val mainHandler = Handler(Looper.getMainLooper())
        val scanHandled = AtomicBoolean(false)
        val lastInvalidHintMs = AtomicLong(0L)
        val disposed = AtomicBoolean(false)
        var providerRef: ProcessCameraProvider? = null
        val providerFuture = ProcessCameraProvider.getInstance(context)

        providerFuture.addListener(
            {
                if (disposed.get()) return@addListener
                try {
                    val provider = providerFuture.get()
                    providerRef = provider
                    val selector = when {
                        provider.hasCamera(CameraSelector.DEFAULT_BACK_CAMERA) -> CameraSelector.DEFAULT_BACK_CAMERA
                        provider.hasCamera(CameraSelector.DEFAULT_FRONT_CAMERA) -> CameraSelector.DEFAULT_FRONT_CAMERA
                        else -> {
                            onCameraUnavailable(
                                trNow("No compatible camera was found on this device.", "Không tìm thấy camera tương thích trên thiết bị."),
                            )
                            return@addListener
                        }
                    }

                    val preview = Preview.Builder().build().apply {
                        surfaceProvider = previewView.surfaceProvider
                    }
                    val analysis = ImageAnalysis.Builder()
                        .setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST)
                        .build()
                    analysis.setAnalyzer(executor) { imageProxy ->
                        try {
                            if (!disposed.get() && !scanHandled.get() && imageProxy.planes.isNotEmpty()) {
                                val yPlane = imageProxy.planes[0]
                                val luminance = extractLuminancePlane(
                                    buffer = yPlane.buffer,
                                    width = imageProxy.width,
                                    height = imageProxy.height,
                                    rowStride = yPlane.rowStride,
                                )
                                val decoded = decodeQrLuminance(luminance, imageProxy.width, imageProxy.height)
                                if (decoded != null) {
                                    val parsed = parseQrPairingUri(decoded).getOrNull()
                                    if (parsed != null && scanHandled.compareAndSet(false, true)) {
                                        mainHandler.post { if (!disposed.get()) onDecodedPayload(decoded, parsed) }
                                    } else if (parsed == null) {
                                        val now = System.currentTimeMillis()
                                        val prev = lastInvalidHintMs.get()
                                        if (now - prev > 1200L && lastInvalidHintMs.compareAndSet(prev, now)) {
                                            mainHandler.post { if (!disposed.get()) onInvalidQrScanned() }
                                        }
                                    }
                                }
                            }
                        } finally {
                            imageProxy.close()
                        }
                    }
                    provider.unbindAll()
                    provider.bindToLifecycle(lifecycleOwner, selector, preview, analysis)
                } catch (err: Exception) {
                    if (!disposed.get()) {
                        onCameraUnavailable(
                            err.message ?: trNow("Could not open camera preview.", "Không thể mở camera quét mã."),
                        )
                    }
                }
            },
            ContextCompat.getMainExecutor(context),
        )

        onDispose {
            disposed.set(true)
            runCatching { providerRef?.unbindAll() }
            executor.shutdownNow()
        }
    }

    Box(Modifier.fillMaxSize()) {
        AndroidView(factory = { previewView }, modifier = Modifier.fillMaxSize())
        Canvas(Modifier.align(Alignment.Center).size(232.dp)) {
            val len = 34.dp.toPx()
            val sw = 3.5.dp.toPx()
            val c = palette.accent
            val w = size.width
            val h = size.height
            drawLine(c, Offset(0f, 0f), Offset(len, 0f), sw, StrokeCap.Round)
            drawLine(c, Offset(0f, 0f), Offset(0f, len), sw, StrokeCap.Round)
            drawLine(c, Offset(w, 0f), Offset(w - len, 0f), sw, StrokeCap.Round)
            drawLine(c, Offset(w, 0f), Offset(w, len), sw, StrokeCap.Round)
            drawLine(c, Offset(0f, h), Offset(len, h), sw, StrokeCap.Round)
            drawLine(c, Offset(0f, h), Offset(0f, h - len), sw, StrokeCap.Round)
            drawLine(c, Offset(w, h), Offset(w - len, h), sw, StrokeCap.Round)
            drawLine(c, Offset(w, h), Offset(w, h - len), sw, StrokeCap.Round)
        }
    }
}

@Composable
private fun QrPasteCodeSheet(
    text: String,
    error: String,
    onTextChange: (String) -> Unit,
    onPasteClipboard: () -> Unit,
    onContinue: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    ModexBottomSheet(
        title = tr("Paste pairing code", "Dán mã ghép nối"),
        onDismiss = onDismiss,
        trailing = {
            TextButton(onClick = onDismiss) { Text(tr("Back", "Quay lại"), color = palette.subtext) }
        },
    ) {
        SheetGroupCard {
            Column(Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                OutlinedTextField(
                    value = text,
                    onValueChange = onTextChange,
                    label = { Text(tr("Pairing URI", "Đường dẫn ghép nối")) },
                    placeholder = { Text("modex://pair/v1?...") },
                    minLines = 2,
                    maxLines = 4,
                    isError = error.isNotBlank(),
                    shape = RoundedCornerShape(10.dp),
                    colors = modexOutlinedTextFieldColors(),
                    modifier = Modifier.fillMaxWidth(),
                )
                TextButton(
                    onClick = onPasteClipboard,
                    modifier = Modifier.heightIn(min = 44.dp),
                ) {
                    ChatGlyph(ChatIcon.Copy, color = palette.accent, glyphSize = 18.dp)
                    Spacer(Modifier.width(6.dp))
                    Text(tr("Paste from clipboard", "Dán từ bộ nhớ tạm"), color = palette.accent)
                }
            }
        }
        if (error.isNotBlank()) SheetErrorBox(error)
        Button(
            onClick = onContinue,
            enabled = text.isNotBlank(),
            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
            contentPadding = PaddingValues(horizontal = 12.dp),
        ) {
            Text(tr("Continue", "Tiếp tục"), maxLines = 1, softWrap = false)
        }
    }
}

@Composable
internal fun QrConfirmSheet(
    payload: QrPairingPayload,
    displayName: String,
    busy: Boolean,
    error: String,
    onDisplayNameChange: (String) -> Unit,
    onPairAndConnect: () -> Unit,
    onFillOnly: () -> Unit,
    onScanAnother: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    BackHandler(enabled = busy) {}
    ModexBottomSheet(
        title = tr("Review host pairing", "Xác nhận ghép nối máy chủ"),
        onDismiss = onDismiss,
        dismissible = !busy,
        trailing = {
            TextButton(onClick = onDismiss, enabled = !busy) {
                Text(tr("Cancel", "Hủy"), color = palette.subtext)
            }
        },
    ) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            OutlinedTextField(
                value = displayName,
                onValueChange = onDisplayNameChange,
                enabled = !busy,
                label = { Text(tr("Display name (optional)", "Tên hiển thị (tùy chọn)")) },
                singleLine = true,
                shape = RoundedCornerShape(10.dp),
                colors = modexOutlinedTextFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )
            QrConfirmSummaryCard(payload = payload)
            if (busy) {
                LinearProgressIndicator(
                    Modifier.fillMaxWidth(),
                    color = palette.accent,
                    trackColor = palette.surface,
                )
                Text(
                    tr("Generating Ed25519 key & registering on host…", "Đang tạo khóa Ed25519 và đăng ký trên máy chủ…"),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }
            if (error.isNotBlank()) {
                SheetErrorBox(error)
                TextButton(
                    onClick = onScanAnother,
                    enabled = !busy,
                    modifier = Modifier.heightIn(min = 44.dp),
                ) {
                    Text(tr("Scan another QR code", "Quét mã QR khác"), color = palette.accent)
                }
            }
            if (payload.supportsKeyExchange) {
                Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(
                        onClick = onPairAndConnect,
                        enabled = !busy,
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        contentPadding = PaddingValues(horizontal = 12.dp),
                    ) {
                        Text(
                            if (error.isNotBlank()) tr("Try again", "Thử lại") else tr("Pair & connect", "Ghép nối & kết nối"),
                            maxLines = 1,
                            softWrap = false,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    OutlinedButton(
                        onClick = onFillOnly,
                        enabled = !busy,
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        contentPadding = PaddingValues(horizontal = 12.dp),
                    ) {
                        Text(tr("Fill form only", "Chỉ điền biểu mẫu"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                    }
                }
            } else {
                Button(
                    onClick = onFillOnly,
                    enabled = !busy,
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 12.dp),
                ) {
                    Text(tr("Fill host details", "Điền thông tin máy chủ"), maxLines = 1, softWrap = false)
                }
            }
        }
    }
}

@Composable
private fun QrConfirmSummaryCard(payload: QrPairingPayload) {
    val palette = LocalModexPalette.current
    SheetGroupCard(label = tr("Connection details", "Thông tin kết nối")) {
        Column(Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            val hostSummary = if (payload.alternateHosts.isNotEmpty()) {
                val extra = payload.alternateHosts.size
                tr("${payload.host} (+$extra fallback)", "${payload.host} (+$extra dự phòng)")
            } else payload.host
            QrDetailRow(label = tr("Address", "Địa chỉ"), value = hostSummary)
            HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
            val osLabel = if (payload.platform == HostPlatform.WINDOWS) "Windows" else "Linux / macOS"
            QrDetailRow(label = tr("SSH target", "Đích SSH"), value = "${payload.user} · :${payload.port} · $osLabel")
            HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(tr("SSH fingerprint", "Dấu vân tay SSH"), style = MaterialTheme.typography.labelSmall, color = palette.subtext)
                Text(
                    payload.sshPin,
                    style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                    color = palette.text,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            val keyBadgeShape = RoundedCornerShape(8.dp)
            val keyBadgeAccent = if (payload.supportsKeyExchange && LocalModexUiStyle.current == ModexUiStyle.GLASSY) {
                palette.accent.copy(alpha = 0.42f)
            } else null
            Surface(
                color = if (payload.supportsKeyExchange) palette.accent.copy(alpha = 0.14f) else modexGlassSurfaceColor(cardControlSurfaceColor(palette), palette),
                shape = keyBadgeShape,
                border = modexGlassBorder(palette, accent = keyBadgeAccent),
            ) {
                Text(
                    if (payload.supportsKeyExchange) {
                        tr("TLS-pinned one-time SSH key exchange", "Trao đổi khóa SSH dùng một lần qua TLS ghim sẵn")
                    } else {
                        tr("Connection details only (add SSH key manually)", "Chỉ điền thông tin kết nối (cần nhập khóa SSH thủ công)")
                    },
                    style = MaterialTheme.typography.labelSmall,
                    color = if (payload.supportsKeyExchange) palette.accent else palette.subtext,
                    modifier = Modifier
                        .modexGlassSheen(keyBadgeShape, palette)
                        .padding(horizontal = 10.dp, vertical = 6.dp),
                )
            }
        }
    }
}

@Composable
private fun QrDetailRow(label: String, value: String) {
    val palette = LocalModexPalette.current
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        Text(label, style = MaterialTheme.typography.labelSmall, color = palette.subtext, modifier = Modifier.widthIn(min = 76.dp))
        Text(
            value,
            style = MaterialTheme.typography.bodySmall,
            color = palette.text,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
    }
}

@Composable
private fun QrPairWarningsDialog(
    warnings: List<String>,
    hasCommandSnippet: Boolean,
    onCopy: () -> Unit,
    onSaveOnly: () -> Unit,
    onConnectAnyway: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    var copied by remember { mutableStateOf(false) }
    ModexAlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(tr("Finish setup on Windows host", "Hoàn tất cài đặt trên máy chủ Windows")) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(
                    warnings.joinToString("\n\n"),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.text,
                )
                TextButton(onClick = { onCopy(); copied = true }) {
                    val label = when {
                        copied -> tr("Copied", "Đã sao chép")
                        hasCommandSnippet -> tr("Copy PowerShell command", "Sao chép lệnh PowerShell")
                        else -> tr("Copy instructions", "Sao chép hướng dẫn")
                    }
                    Text(label, color = palette.accent)
                }
            }
        },
        dismissButton = {
            TextButton(onClick = onSaveOnly) {
                Text(tr("Save host", "Lưu máy chủ"), color = palette.subtext)
            }
        },
        confirmButton = {
            TextButton(onClick = onConnectAnyway) {
                Text(tr("Save & connect", "Lưu & kết nối"), color = palette.accent)
            }
        },
    )
}

internal fun extractWindowsPowerShellCommand(warnings: List<String>): String? {
    val cmds = warnings.flatMap { it.lineSequence().map(String::trim).filter { line -> line.startsWith("Add-Content ") }.toList() }
    return cmds.takeIf { it.isNotEmpty() }?.joinToString("\n")
}

private fun openAppDetailsSettings(context: Context) {
    val intent = Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", context.packageName, null))
        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    runCatching { context.startActivity(intent) }
}

private fun readClipboardText(context: Context): String? {
    val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return null
    val item = clipboard.primaryClip?.takeIf { it.itemCount > 0 }?.getItemAt(0) ?: return null
    return item.coerceToText(context)?.toString()
}

private fun copyTextToClipboard(context: Context, value: String) {
    val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager ?: return
    clipboard.setPrimaryClip(ClipData.newPlainText("Modex Pairing", value))
}

private fun buildDevicePairingLabel(): String {
    val manufacturer = Build.MANUFACTURER.orEmpty().trim()
    val model = Build.MODEL.orEmpty().trim()
    val raw = when {
        model.startsWith(manufacturer, ignoreCase = true) -> model
        manufacturer.isNotEmpty() && model.isNotEmpty() -> "$manufacturer $model"
        else -> model.ifEmpty { "android" }
    }
    return raw.ifEmpty { "android" }.take(48)
}

private fun localizeQrError(raw: String): String = when {
    raw == "Paste or scan a valid modex://pair/v1 code." -> trNow(raw, "Hãy dán hoặc quét mã modex://pair/v1 hợp lệ.")
    raw == "Unsafe pairing code: private keys are never permitted in QR codes." -> trNow(raw, "Mã ghép nối không an toàn: tuyệt đối không đặt khóa riêng tư trong mã QR.")
    raw == "Malformed pairing URI." -> trNow(raw, "Đường dẫn ghép nối bị sai định dạng.")
    raw == "Not a supported Modex Direct SSH pairing QR code." -> trNow(raw, "Đây không phải mã QR ghép nối Modex SSH trực tiếp.")
    raw == "Pairing QR code is missing connection parameters." -> trNow(raw, "Mã QR thiếu thông số kết nối.")
    raw == "Pairing QR code contains an invalid host address." -> trNow(raw, "Mã QR chứa địa chỉ máy chủ không hợp lệ.")
    raw == "Pairing QR code contains an invalid alternate host address." -> trNow(raw, "Mã QR chứa địa chỉ dự phòng không hợp lệ.")
    raw == "Too many alternate host addresses." -> trNow(raw, "Quá nhiều địa chỉ máy chủ dự phòng.")
    raw == "Invalid SSH port in pairing code." -> trNow(raw, "Cổng SSH trong mã ghép nối không hợp lệ.")
    raw == "Pairing QR code is missing a valid SSH username." -> trNow(raw, "Mã QR thiếu tên người dùng SSH hợp lệ.")
    raw == "Pairing QR code contains an invalid SSH host-key SHA256 fingerprint." -> trNow(raw, "Mã QR chứa dấu vân tay SHA256 máy chủ SSH không hợp lệ.")
    raw == "Invalid display name in pairing code." -> trNow(raw, "Tên hiển thị trong mã ghép nối không hợp lệ.")
    raw == "Invalid host binary path in pairing code." -> trNow(raw, "Đường dẫn modex-host trong mã ghép nối không hợp lệ.")
    raw == "Invalid state directory path in pairing code." -> trNow(raw, "Thư mục trạng thái trong mã ghép nối không hợp lệ.")
    raw == "Invalid pairing port in pairing code." -> trNow(raw, "Cổng ghép nối tạm thời trong mã không hợp lệ.")
    raw == "Invalid pairing TLS fingerprint in pairing code." -> trNow(raw, "Dấu vân tay TLS trong mã ghép nối không hợp lệ.")
    raw == "Invalid one-time pairing token in pairing code." -> trNow(raw, "Token ghép nối dùng một lần không hợp lệ.")
    raw.startsWith("Unsafe pairing parameter ") -> trNow(raw, "Mã QR chứa tham số không an toàn bị từ chối.")
    raw.startsWith("Unsupported host platform ") -> trNow(raw, "Hệ điều hành máy chủ trong mã QR chưa được hỗ trợ.")
    else -> raw
}

private fun localizeQrExchangeFailure(err: QrPairingException): String = when (err.kind) {
    "unreachable" -> trNow(
        "Could not reach your computer on LAN or Tailscale. Keep both devices on the same network and verify modex pair is still waiting.",
        "Không thể kết nối tới máy tính qua LAN hoặc Tailscale. Hãy kiểm tra hai máy cùng mạng và lệnh modex pair vẫn đang chờ.",
    )
    "tls" -> trNow(
        "TLS verification failed against the scanned QR fingerprint. Run modex pair again and scan the new code.",
        "Xác thực TLS không khớp dấu vân tay trên mã QR. Hãy chạy lại modex pair và quét mã mới.",
    )
    "auth" -> trNow(
        "Pairing token was rejected by the host. Run modex pair again for a fresh code.",
        "Máy chủ từ chối token ghép nối. Hãy chạy lại modex pair để lấy mã mới.",
    )
    "expired" -> trNow(
        "This pairing code has expired or was already used. Run modex pair again on your computer.",
        "Mã ghép nối đã hết hạn hoặc đã được dùng. Hãy chạy lại modex pair trên máy tính.",
    )
    else -> err.message ?: trNow("Pairing failed.", "Ghép nối thất bại.")
}
