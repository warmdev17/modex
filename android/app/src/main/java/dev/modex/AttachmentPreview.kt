package dev.modex

import android.app.Activity
import android.content.ClipData
import android.content.Context
import android.content.Intent
import android.graphics.BitmapFactory
import android.net.Uri
import androidx.core.net.toUri
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.FileProvider
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import java.io.File
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

internal object AttachmentImageMemoryCache {
    internal val MAX_BYTES: Int = ((Runtime.getRuntime().maxMemory() / 16L)
        .coerceIn(8L * 1024L * 1024L, 24L * 1024L * 1024L)).toInt()
    private val cache = object : android.util.LruCache<String, androidx.compose.ui.graphics.ImageBitmap>(MAX_BYTES) {
        override fun sizeOf(key: String, value: androidx.compose.ui.graphics.ImageBitmap): Int =
            (value.width.toLong() * value.height.toLong() * 4L).coerceIn(1L, MAX_BYTES.toLong()).toInt()
    }

    fun key(host: String, path: String, maxEdge: Int): String = "$host\n$path\n$maxEdge"
    fun get(key: String): androidx.compose.ui.graphics.ImageBitmap? = cache.get(key)
    fun put(key: String, bitmap: androidx.compose.ui.graphics.ImageBitmap) {
        val bytes = bitmap.width.toLong() * bitmap.height.toLong() * 4L
        if (bytes in 1L..MAX_BYTES.toLong()) {
            cache.put(key, bitmap)
        }
    }
    fun evictHost(host: String) {
        if (host.isBlank()) return
        val prefix = "$host\n"
        cache.snapshot().keys.forEach { k ->
            if (k.startsWith(prefix)) cache.remove(k)
        }
    }
    fun clear() {
        cache.evictAll()
    }
}

private suspend fun imagePreview(file: File, maxEdge: Int = 2048) = withContext(Dispatchers.IO) {
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeFile(file.path, bounds)
    require(bounds.outWidth > 0 && bounds.outHeight > 0)
    var sample = 1
    while (bounds.outWidth / sample > maxEdge || bounds.outHeight / sample > maxEdge) sample *= 2
    BitmapFactory.decodeFile(file.path, BitmapFactory.Options().apply { inSampleSize = sample })?.asImageBitmap()
}

internal val AttachmentPreviewStateSaver = listSaver<MutableState<Attachment?>, Any>(
    save = { state ->
        state.value?.let {
            listOf(it.path, it.name, it.kind, it.size, it.lineStart ?: 0, it.lineEnd ?: 0)
        }.orEmpty()
    },
    restore = { saved ->
        mutableStateOf(
            saved.takeIf { it.isNotEmpty() }?.let {
                Attachment(
                    path = it[0] as String,
                    name = it[1] as String,
                    kind = it[2] as String,
                    size = it[3] as Long,
                    lineStart = (it.getOrNull(4) as? Int)?.takeIf { n -> n > 0 },
                    lineEnd = (it.getOrNull(5) as? Int)?.takeIf { n -> n > 0 },
                )
            },
        )
    },
)

internal fun splitAnnotatedStringLines(source: AnnotatedString): List<AnnotatedString> {
    if (source.isEmpty()) return listOf(AnnotatedString(""))
    val out = mutableListOf<AnnotatedString>()
    val raw = source.text
    var start = 0
    while (start <= raw.length) {
        val nl = raw.indexOf('\n', start)
        if (nl < 0) {
            out += source.subSequence(start, raw.length)
            break
        }
        out += source.subSequence(start, nl)
        start = nl + 1
    }
    return out
}

internal fun formatViewerFileSize(bytes: Long): String = when {
    bytes <= 0L -> ""
    bytes < 1024L -> "$bytes B"
    bytes < 1024L * 1024L -> "${(bytes / 1024.0).toInt().coerceAtLeast(1)} kB"
    else -> String.format(java.util.Locale.US, "%.1f MB", bytes / (1024.0 * 1024.0))
}

internal fun resolveImageViewerEdgeFade(isImagePreview: Boolean): Boolean = !isImagePreview

internal fun resolveImageViewerInsetsDp(
    chromeVisible: Boolean,
    scaffoldTopDp: Float,
    scaffoldBottomDp: Float,
    safeTopDp: Float,
    safeBottomDp: Float,
): Triple<Float, Float, Float> = if (chromeVisible) {
    Triple(
        maxOf(scaffoldTopDp, safeTopDp + 56f) + 8f,
        maxOf(scaffoldBottomDp, safeBottomDp + 64f) + 8f,
        12f,
    )
} else {
    Triple(
        safeTopDp + 8f,
        safeBottomDp + 8f,
        8f,
    )
}

internal data class PendingAttachmentExport(
    val host: String,
    val attachment: Attachment,
    val sourcePath: String,
    val mime: String,
) {
    fun sourceFor(host: String, attachment: Attachment): File? =
        sourcePath.takeIf { this.host == host && this.attachment == attachment }?.let(::File)
}

private val PendingAttachmentExportStateSaver = listSaver<MutableState<PendingAttachmentExport?>, Any>(
    save = { state -> state.value?.let { listOf(it.host, it.attachment.path, it.attachment.name, it.attachment.kind, it.attachment.size, it.sourcePath, it.mime) }.orEmpty() },
    restore = { saved -> mutableStateOf(saved.takeIf { it.isNotEmpty() }?.let {
        PendingAttachmentExport(it[0] as String, Attachment(it[1] as String, it[2] as String, it[3] as String, it[4] as Long), it[5] as String, it[6] as String)
    }) },
)

@Composable
private fun AttachmentPreviewSkeleton(
    isImage: Boolean,
    contentDesc: String,
) {
    val palette = LocalModexPalette.current
    val pulse = rememberSkeletonPulse("attachmentPreviewSkeleton")
    Box(
        Modifier
            .fillMaxSize()
            .semantics { contentDescription = contentDesc },
        contentAlignment = Alignment.Center,
    ) {
        if (isImage) {
            val frameShape = RoundedCornerShape(14.dp)
            Surface(
                color = modexGlassSurfaceColor(palette.mantle, palette),
                shape = frameShape,
                border = modexGlassBorder(palette),
                modifier = Modifier
                    .fillMaxWidth()
                    .fillMaxHeight(0.72f)
                    .padding(horizontal = 24.dp),
            ) {
                Box(
                    Modifier
                        .fillMaxSize()
                        .modexGlassSheen(frameShape, palette)
                        .padding(12.dp)
                        .clip(RoundedCornerShape(10.dp))
                        .graphicsLayer { alpha = pulse.value }
                        .background(palette.surface),
                )
            }
        } else {
            val lineWidths = remember {
                listOf(0.56f, 0.84f, 0.72f, 0.90f, 0.44f, 0.78f, 0.66f, 0.88f, 0.52f, 0.74f, 0.60f, 0.40f)
            }
            Column(
                Modifier
                    .fillMaxSize()
                    .padding(horizontal = 16.dp, vertical = 18.dp)
                    .graphicsLayer { alpha = pulse.value },
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                lineWidths.forEach { width ->
                    Row(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        SkeletonBox(Modifier.width(28.dp), height = 11.dp, shape = CircleShape)
                        Box(Modifier.weight(1f)) {
                            SkeletonLine(width, height = 11.dp)
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun AttachmentTile(file: Attachment, load: suspend (Attachment) -> File, onOpen: () -> Unit, onRemove: (() -> Unit)? = null) {
    val image by produceState<androidx.compose.ui.graphics.ImageBitmap?>(null, file.path, file.kind) {
        if (file.kind == "image") value = runCatching { imagePreview(load(file), 384) }.getOrNull()
    }
    val palette = LocalModexPalette.current
    val tileShape = RoundedCornerShape(10.dp)
    Box {
        Surface(
            onClick = onOpen,
            shape = tileShape,
            color = modexGlassSurfaceColor(palette.surface, palette),
            border = modexGlassBorder(palette),
            modifier = Modifier.width(if (file.kind == "image") 128.dp else 184.dp),
        ) {
            Column(Modifier.modexGlassSheen(tileShape, palette)) {
                if (file.kind == "image") Box(Modifier.fillMaxWidth().height(104.dp), contentAlignment = Alignment.Center) {
                    val previewDesc = tr("Preview ${file.name}", "Xem trước ${file.name}")
                    image?.let { Image(it, previewDesc, Modifier.fillMaxSize(), contentScale = ContentScale.Crop) } ?: ChatGlyph(ChatIcon.Image)
                }
                Row(Modifier.padding(10.dp), verticalAlignment = Alignment.CenterVertically) {
                    if (file.kind != "image") { ChatGlyph(ChatIcon.File); Spacer(Modifier.width(8.dp)) }
                    Text(file.name, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelMedium, modifier = Modifier.weight(1f).padding(end = if (onRemove != null && file.kind != "image") 28.dp else 0.dp))
                }
            }
        }
        if (onRemove != null) IconButton(onClick = onRemove, colors = IconButtonDefaults.iconButtonColors(containerColor = modexFloatingGlassOverlayColor(palette.mantle, palette), contentColor = palette.text), modifier = Modifier.align(Alignment.TopEnd).size(48.dp).padding(6.dp)) { ChatGlyph(ChatIcon.Close, tr("Remove ${file.name}", "Gỡ ${file.name}")) }
    }
}

private data class AttachmentSaveToast(
    val id: Int,
    val uriString: String,
    val mime: String,
    val inDownloads: Boolean,
    val alreadySaved: Boolean,
)

@Composable
internal fun AttachmentViewer(
    file: Attachment,
    load: suspend (Attachment) -> File,
    host: String = "",
    gallery: List<Attachment> = emptyList(),
    onQuoteToComposer: ((String) -> Unit)? = null,
    onDismiss: () -> Unit,
) {
    val pages = remember(file, gallery) {
        if (gallery.size > 1 && gallery.any { it.path == file.path }) gallery else listOf(file)
    }
    val initialPage = remember(file.path, pages) {
        pages.indexOfFirst { it.path == file.path }.coerceAtLeast(0)
    }
    val pagerState = rememberPagerState(initialPage = initialPage) { pages.size }
    val activeFile = pages.getOrElse(pagerState.currentPage) { file }
    val isGallery = pages.size > 1
    var activePageScale by remember(activeFile.path) { mutableFloatStateOf(1f) }
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val scope = rememberCoroutineScope()
    val isApk = isApkAttachmentName(activeFile.name)
    var revision by remember { mutableIntStateOf(0) }
    val activeMemKey = remember(host, activeFile.path) { AttachmentImageMemoryCache.key(host, activeFile.path, 2048) }
    val cachedActiveImage = remember(activeMemKey, activeFile.kind) {
        if (activeFile.kind == "image") AttachmentImageMemoryCache.get(activeMemKey) else null
    }
    var localPath by rememberSaveable(host, activeFile.path, activeFile.name, activeFile.size) { mutableStateOf("") }
    var pendingApkInstallAfterGrant by remember(activeFile.path) { mutableStateOf(false) }
    var image by remember(activeFile.path) { mutableStateOf<androidx.compose.ui.graphics.ImageBitmap?>(cachedActiveImage) }
    var rawText by remember(activeFile.path) { mutableStateOf<String?>(null) }
    var text by remember(activeFile.path) { mutableStateOf<AnnotatedString?>(null) }
    var copied by remember(activeFile.path) { mutableStateOf(false) }
    var wrapLines by rememberSaveable { mutableStateOf(true) }
    var quoteRange by remember(activeFile.path) { mutableStateOf<Pair<Int, Int>?>(null) }
    val codeListState = rememberLazyListState()
    var loadError by remember(activeFile.path) { mutableStateOf("") }
    var previewError by remember(activeFile.path) { mutableStateOf("") }
    var actionError by rememberSaveable(host, activeFile.path, activeFile.name, activeFile.size) { mutableStateOf("") }
    var loading by remember(activeFile.path) { mutableStateOf(cachedActiveImage == null) }
    var saving by remember(activeFile.path) { mutableStateOf(false) }
    var toast by remember(activeFile.path) { mutableStateOf<AttachmentSaveToast?>(null) }
    var lastToast by remember(activeFile.path) { mutableStateOf<AttachmentSaveToast?>(null) }
    var toastNonce by remember(activeFile.path) { mutableIntStateOf(0) }
    var pending by rememberSaveable(host, activeFile.path, activeFile.name, activeFile.size, saver = PendingAttachmentExportStateSaver) {
        mutableStateOf<PendingAttachmentExport?>(null)
    }
    val local = localPath.takeIf { it.isNotBlank() }?.let(::File)

    LaunchedEffect(toast?.id) {
        if (toast != null) {
            delay(3800L)
            toast = null
        }
    }
    LaunchedEffect(actionError) {
        if (actionError.isNotBlank()) {
            delay(4500L)
            actionError = ""
        }
    }

    val currentLocal by rememberUpdatedState(local)
    fun openUri(uri: Uri, mime: String, chooser: Boolean = false) {
        val view = Intent(Intent.ACTION_VIEW).setDataAndType(uri, mime)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            .apply {
                if (context !is Activity) addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                clipData = ClipData.newRawUri(activeFile.name, uri)
            }
        context.startActivity(if (chooser) Intent.createChooser(view, trNow("Open attachment", "Mở tệp đính kèm")) else view)
    }
    fun installApkFile(source: File) {
        val canInstall = context.packageManager.canRequestPackageInstalls()
        when (resolveApkInstallLaunchAction(Build.VERSION.SDK_INT, canInstall)) {
            ApkInstallLaunchAction.OPEN_PERMISSION_SETTINGS -> {
                pendingApkInstallAfterGrant = true
                val permIntent = Intent(
                    Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                    "package:${context.packageName}".toUri(),
                ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                try {
                    context.startActivity(permIntent)
                } catch (_: Exception) {
                    pendingApkInstallAfterGrant = false
                    actionError = trNow(
                        "Could not open install permission settings.",
                        "Không thể mở cài đặt quyền cài ứng dụng.",
                    )
                }
            }
            ApkInstallLaunchAction.LAUNCH_INSTALLER -> {
                pendingApkInstallAfterGrant = false
                try {
                    val uri = FileProvider.getUriForFile(context, context.packageName + ".attachments", source)
                    val installIntent = Intent(Intent.ACTION_VIEW)
                        .setDataAndType(uri, APK_MIME_TYPE)
                        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
                        .apply { clipData = ClipData.newRawUri(activeFile.name, uri) }
                    context.startActivity(installIntent)
                } catch (_: Exception) {
                    actionError = trNow(
                        "Could not launch Android package installer. Save to Downloads and open it from Files.",
                        "Không thể mở trình cài đặt gói Android. Hãy lưu vào Tải xuống rồi mở từ ứng dụng Tệp.",
                    )
                }
            }
        }
    }
    DisposableEffect(lifecycleOwner, activeFile.path) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME && pendingApkInstallAfterGrant) {
                pendingApkInstallAfterGrant = false
                val granted = context.packageManager.canRequestPackageInstalls()
                val source = currentLocal
                if (granted && source?.isFile == true) {
                    installApkFile(source)
                } else if (!granted) {
                    actionError = trNow(
                        "Allow Modex to install unknown apps, then tap Install APK again.",
                        "Hãy cấp quyền cài ứng dụng không rõ nguồn gốc cho Modex rồi bấm Cài đặt APK lại.",
                    )
                }
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }
    fun save(inDownloads: Boolean, write: suspend () -> AttachmentDownloadResult) {
        scope.launch {
            saving = true; actionError = ""
            try {
                val result = write()
                val nextToast = AttachmentSaveToast(
                    id = ++toastNonce,
                    uriString = result.uri.toString(),
                    mime = result.mime,
                    inDownloads = inDownloads,
                    alreadySaved = result.status == AttachmentDownloadStatus.ALREADY_SAVED,
                )
                lastToast = nextToast
                toast = nextToast
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (_: Exception) {
                actionError = trNow(
                    "Could not save this attachment. Check the destination has space and try again.",
                    "Không thể lưu tệp đính kèm này. Hãy kiểm tra dung lượng đích rồi thử lại.",
                )
            } finally { saving = false }
        }
    }
    val saveAs = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val uri = result.data?.data.takeIf { result.resultCode == Activity.RESULT_OK }
        val staged = pending
        pending = null
        val source = staged?.sourceFor(host, activeFile)
        if (uri != null && source != null) save(false) {
            val saved = saveAttachmentToUri(context, source, uri)
            val resolvedMime = context.contentResolver.getType(saved) ?: staged.mime
            AttachmentDownloadResult(saved, resolvedMime, AttachmentDownloadStatus.SAVED)
        }
    }
    LaunchedEffect(activeFile.path, revision, palette, syntax) {
        val warmBitmap = if (revision == 0 && activeFile.kind == "image") AttachmentImageMemoryCache.get(activeMemKey) else null
        loadError = ""; previewError = ""; copied = false
        if (warmBitmap != null) {
            image = warmBitmap
            loading = false
            try {
                localPath = load(activeFile).absolutePath
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                // Keep the already-visible cached bitmap mounted even if metadata/file lookup fails transiently.
            }
            return@LaunchedEffect
        }
        loading = true; image = null; rawText = null; text = null
        try {
            val downloaded = load(activeFile)
            localPath = downloaded.absolutePath
            if (activeFile.kind == "image") {
                val decoded = try { imagePreview(downloaded) }
                catch (cancelled: CancellationException) { throw cancelled }
                catch (_: Exception) { null }
                if (decoded != null) AttachmentImageMemoryCache.put(activeMemKey, decoded)
                image = decoded
                if (decoded == null) previewError = trNow("A preview is not available, but the original file can still be saved or opened.", "Không có bản xem trước, nhưng bạn vẫn có thể lưu hoặc mở tệp gốc.")
            } else {
                val loadedText = withContext(Dispatchers.IO) { attachmentTextPreview(downloaded) }
                rawText = loadedText
                text = loadedText?.let { raw ->
                    withContext(Dispatchers.Default) {
                        if (activeFile.name.endsWith(".json", true)) jsonPreview(raw, palette, syntax)
                        else highlightCode(raw, activeFile.name, syntax)
                    }
                }
            }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (_: Exception) { loadError = trNow("Could not load this attachment. Reconnect and check the file still exists and is at most 100 MiB.", "Không thể tải tệp đính kèm này. Hãy kết nối lại và kiểm tra tệp còn tồn tại và không quá 100 MiB.") }
        finally { loading = false }
    }
    Dialog(onDismissRequest = onDismiss, properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        SyncDialogSystemBars(palette, clearDimBehind = true)
        val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
        val isImagePreview = isGallery || image != null
        var chromeVisible by remember { mutableStateOf(true) }
        val showChrome = !isImagePreview || chromeVisible
        val safeDrawingPadding = WindowInsets.safeDrawing.asPaddingValues()
        Surface(
            Modifier.fillMaxSize(),
            color = if (glassy) Color.Transparent else palette.base,
            contentColor = palette.text,
        ) {
            ModexLiquidGlassScaffold(
                defaultTopClearance = 88.dp,
                defaultBottomClearance = 76.dp,
                applyEdgeFade = resolveImageViewerEdgeFade(isImagePreview),
                topBar = {
                    AnimatedVisibility(
                        visible = showChrome,
                        enter = fadeIn(tween(180)) + slideInVertically(tween(200)) { -it },
                        exit = fadeOut(tween(150)) + slideOutVertically(tween(180)) { -it },
                    ) {
                        ModexGlassTopBar(applyStatusBarPadding = true, applyHorizontalCutoutPadding = true, showDivider = !glassy) {
                        Row(
                            Modifier.fillMaxWidth().heightIn(min = 56.dp).padding(horizontal = 6.dp, vertical = 2.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            ModexHeaderCircleButton(
                                icon = ChatIcon.Back,
                                description = tr("Close preview", "Đóng xem trước"),
                                onClick = onDismiss,
                            )
                            Column(Modifier.weight(1f).padding(horizontal = 6.dp)) {
                                Text(activeFile.name, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.titleMedium, color = palette.text)
                                val resolvedSize = if (activeFile.size > 0L) activeFile.size else local?.takeIf(File::isFile)?.length() ?: 0L
                                val sizeLabel = formatViewerFileSize(resolvedSize)
                                val lineBadge = activeFile.lineStart?.takeIf { it > 0 }?.let { ls ->
                                    val le = activeFile.lineEnd?.takeIf { it >= ls } ?: ls
                                    if (le > ls) "L$ls–$le" else "L$ls"
                                }.orEmpty()
                                val subtitle = listOf(sizeLabel, lineBadge).filter { it.isNotBlank() }.joinToString(" · ")
                                    .ifBlank { activeFile.path.substringBeforeLast('/', "") }
                                if (subtitle.isNotBlank()) {
                                    Text(subtitle, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelSmall, color = palette.subtext)
                                }
                            }
                            if (isGallery) {
                                Surface(
                                    color = if (glassy) modexLiquidGlassSecondaryFill(palette, LocalModexEnhancedEffects.current) else modexGlassSurfaceColor(palette.surface, palette, strong = true),
                                    shape = CircleShape,
                                    border = if (glassy) null else modexGlassBorder(palette),
                                    modifier = Modifier.padding(end = 6.dp),
                                ) {
                                    Text(
                                        "${pagerState.currentPage + 1} / ${pages.size}",
                                        style = MaterialTheme.typography.labelSmall,
                                        color = palette.subtext,
                                        modifier = Modifier
                                            .modexGlassSheen(CircleShape, palette, strong = true)
                                            .padding(horizontal = 10.dp, vertical = 4.dp),
                                    )
                                }
                            }
                            rawText?.let { textToCopy ->
                                IconButton(onClick = {
                                    if (copyToClipboard(context, activeFile.name, textToCopy)) copied = true else notifyCopyFailed(context)
                                }) {
                                    ChatGlyph(
                                        if (copied) ChatIcon.Check else ChatIcon.Copy,
                                        if (copied) tr("Copied file", "Đã sao chép tệp") else tr("Copy file", "Sao chép tệp"),
                                        color = if (copied) palette.accent else palette.text,
                                    )
                                }
                                IconButton(onClick = { wrapLines = !wrapLines }) {
                                    ChatGlyph(
                                        ChatIcon.Wrap,
                                        if (wrapLines) tr("Disable line wrap", "Tắt xuống dòng") else tr("Enable line wrap", "Bật xuống dòng"),
                                        color = if (wrapLines) palette.accent else palette.subtext,
                                    )
                                }
                            }
                            local?.takeIf(File::isFile)?.let { source ->
                                IconButton(onClick = {
                                    try {
                                        val uri = FileProvider.getUriForFile(context, context.packageName + ".attachments", source)
                                        val sendIntent = Intent(Intent.ACTION_SEND)
                                            .setType(attachmentMime(activeFile.name))
                                            .putExtra(Intent.EXTRA_STREAM, uri)
                                            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                                            .apply {
                                                if (context !is Activity) addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                                                clipData = ClipData.newRawUri(activeFile.name, uri)
                                            }
                                        context.startActivity(Intent.createChooser(sendIntent, trNow("Share file", "Chia sẻ tệp")))
                                    } catch (_: Exception) {
                                        actionError = trNow("Could not share this file.", "Không thể chia sẻ tệp này.")
                                    }
                                }) {
                                    ChatGlyph(ChatIcon.Share, tr("Share file", "Chia sẻ tệp"), color = palette.text)
                                }
                            }
                        }
                    }
                    }
                },
                bottomBar = {
                    AnimatedVisibility(
                        visible = showChrome,
                        enter = fadeIn(tween(180)) + slideInVertically(tween(200)) { it },
                        exit = fadeOut(tween(150)) + slideOutVertically(tween(180)) { it },
                    ) {
                        ModexGlassBottomBar(
                            applyNavigationBarPadding = true,
                            applyHorizontalCutoutPadding = true,
                            showDivider = !glassy,
                            subtle = true,
                        ) {
                        val buttonPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp)
                        val saveAction = {
                            val source = local
                            if (source != null) {
                                val mime = attachmentMime(activeFile.name)
                                if (Build.VERSION.SDK_INT >= 29) save(true) { saveOrReuseAttachmentInDownloads(context, source, activeFile.name) }
                                else {
                                    pending = PendingAttachmentExport(host, activeFile, source.absolutePath, mime)
                                    try { saveAs.launch(Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType(mime).putExtra(Intent.EXTRA_TITLE, attachmentName(activeFile.name))) }
                                    catch (_: Exception) { pending = null; actionError = trNow("No document picker is available. Try Open with instead.", "Không có trình chọn tệp. Hãy thử Mở bằng ứng dụng khác.") }
                                }
                            }
                        }
                        Row(
                            Modifier.fillMaxWidth()
                                .padding(horizontal = 12.dp, vertical = 10.dp),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            if (isApk) {
                                Button(
                                    enabled = local != null && !loading && !saving,
                                    contentPadding = buttonPadding,
                                    colors = ButtonDefaults.buttonColors(
                                        containerColor = palette.accent,
                                        contentColor = palette.onAccent,
                                    ),
                                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                    onClick = { local?.let(::installApkFile) },
                                ) {
                                    Text(
                                        tr("Install APK", "Cài đặt APK"),
                                        maxLines = 1,
                                        softWrap = false,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                OutlinedButton(
                                    enabled = local != null && !loading && !saving && pending == null,
                                    contentPadding = buttonPadding,
                                    modifier = Modifier.heightIn(min = 48.dp),
                                    onClick = saveAction,
                                ) {
                                    if (saving) {
                                        CircularProgressIndicator(
                                            modifier = Modifier.size(16.dp),
                                            strokeWidth = 2.dp,
                                            color = palette.accent,
                                        )
                                        Spacer(Modifier.width(8.dp))
                                        Text(
                                            tr("Saving…", "Đang lưu…"),
                                            maxLines = 1,
                                            softWrap = false,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    } else {
                                        Text(
                                            if (Build.VERSION.SDK_INT >= 29) tr("Save to Downloads", "Lưu vào Tải xuống") else tr("Save as…", "Lưu thành…"),
                                            maxLines = 1,
                                            softWrap = false,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                            } else {
                                Button(
                                    enabled = local != null && !loading && !saving && pending == null,
                                    contentPadding = buttonPadding,
                                    colors = ButtonDefaults.buttonColors(
                                        containerColor = palette.accent,
                                        contentColor = palette.onAccent,
                                    ),
                                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                    onClick = saveAction,
                                ) {
                                    if (saving) {
                                        CircularProgressIndicator(
                                            modifier = Modifier.size(16.dp),
                                            strokeWidth = 2.dp,
                                            color = palette.onAccent,
                                        )
                                        Spacer(Modifier.width(8.dp))
                                        Text(
                                            tr("Saving…", "Đang lưu…"),
                                            maxLines = 1,
                                            softWrap = false,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    } else {
                                        Text(
                                            if (Build.VERSION.SDK_INT >= 29) tr("Save to Downloads", "Lưu vào Tải xuống") else tr("Save as…", "Lưu thành…"),
                                            maxLines = 1,
                                            softWrap = false,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                                OutlinedButton(
                                    enabled = local != null && !loading && !saving,
                                    contentPadding = buttonPadding,
                                    modifier = Modifier.heightIn(min = 48.dp),
                                    onClick = {
                                        val source = local ?: return@OutlinedButton
                                        try {
                                            val uri = FileProvider.getUriForFile(context, context.packageName + ".attachments", source)
                                            openUri(uri, attachmentMime(activeFile.name), true)
                                        } catch (_: Exception) { actionError = trNow("No compatible app could open this file. Save it and try from Downloads.", "Không có ứng dụng phù hợp để mở tệp này. Hãy lưu và mở từ thư mục Tải xuống.") }
                                    },
                                ) {
                                    Text(
                                        tr("Open with", "Mở bằng"),
                                        maxLines = 1,
                                        softWrap = false,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                    }
                    }
                },
            ) { scaffoldPadding ->
                val targetImageInsets = resolveImageViewerInsetsDp(
                    chromeVisible = showChrome,
                    scaffoldTopDp = scaffoldPadding.calculateTopPadding().value,
                    scaffoldBottomDp = scaffoldPadding.calculateBottomPadding().value,
                    safeTopDp = safeDrawingPadding.calculateTopPadding().value,
                    safeBottomDp = safeDrawingPadding.calculateBottomPadding().value,
                )
                val imageTopPad by animateDpAsState(targetImageInsets.first.dp, tween(200), label = "imageTopPad")
                val imageBottomPad by animateDpAsState(targetImageInsets.second.dp, tween(200), label = "imageBottomPad")
                val imageHorizontalPad by animateDpAsState(targetImageInsets.third.dp, tween(200), label = "imageHorizontalPad")
                Box(Modifier.fillMaxSize().modexSymmetricCutoutHorizontalPadding(), contentAlignment = Alignment.Center) {
                    if (isGallery) {
                        HorizontalPager(
                            state = pagerState,
                            userScrollEnabled = activePageScale <= 1.05f,
                            modifier = Modifier.fillMaxSize(),
                        ) { pageIdx ->
                            val pageFile = pages[pageIdx]
                            val pageMemKey = remember(host, pageFile.path) { AttachmentImageMemoryCache.key(host, pageFile.path, 2048) }
                            val initialPageImage = remember(pageMemKey, pageFile.kind) {
                                if (pageFile.kind == "image") AttachmentImageMemoryCache.get(pageMemKey) else null
                            }
                            val pageImage by produceState<androidx.compose.ui.graphics.ImageBitmap?>(initialPageImage, pageFile.path, revision) {
                                if (pageFile.kind == "image") {
                                    if (revision == 0 && initialPageImage != null) {
                                        value = initialPageImage
                                    } else {
                                        val decoded = runCatching { imagePreview(load(pageFile)) }.getOrNull()
                                        if (decoded != null) AttachmentImageMemoryCache.put(pageMemKey, decoded)
                                        value = decoded
                                    }
                                }
                            }
                            var scale by remember(pageFile.path) { mutableFloatStateOf(1f) }
                            var offset by remember(pageFile.path) { mutableStateOf(androidx.compose.ui.geometry.Offset.Zero) }
                            var containerSize by remember(pageFile.path) { mutableStateOf(IntSize.Zero) }
                            LaunchedEffect(pagerState.currentPage, scale) {
                                if (pageIdx == pagerState.currentPage) activePageScale = scale
                            }
                            fun clampOffset(raw: androidx.compose.ui.geometry.Offset, targetScale: Float): androidx.compose.ui.geometry.Offset {
                                if (targetScale <= 1f) return androidx.compose.ui.geometry.Offset.Zero
                                val maxX = (containerSize.width * (targetScale - 1f) / 2f).coerceAtLeast(0f)
                                val maxY = (containerSize.height * (targetScale - 1f) / 2f).coerceAtLeast(0f)
                                return androidx.compose.ui.geometry.Offset(
                                    raw.x.coerceIn(-maxX, maxX),
                                    raw.y.coerceIn(-maxY, maxY),
                                )
                            }
                            Box(
                                Modifier.fillMaxSize()
                                    .onSizeChanged {
                                        containerSize = it
                                        offset = clampOffset(offset, scale)
                                    }
                                    .pointerInput(pageFile.path) {
                                        detectTapGestures(
                                            onTap = { chromeVisible = !chromeVisible },
                                            onDoubleTap = {
                                                if (scale > 1f) {
                                                    scale = 1f
                                                    offset = androidx.compose.ui.geometry.Offset.Zero
                                                } else {
                                                    scale = 2.5f
                                                    offset = androidx.compose.ui.geometry.Offset.Zero
                                                }
                                            },
                                        )
                                    }
                                    .then(
                                        if (scale > 1.05f) {
                                            Modifier.pointerInput(pageFile.path) {
                                                detectTransformGestures { _, pan, zoom, _ ->
                                                    val nextScale = (scale * zoom).coerceIn(1f, 5f)
                                                    scale = nextScale
                                                    offset = clampOffset(offset + pan, nextScale)
                                                }
                                            }
                                        } else {
                                            Modifier
                                        },
                                    ),
                                contentAlignment = Alignment.Center,
                            ) {
                                if (pageImage != null) {
                                    Box(
                                        Modifier.fillMaxSize().padding(
                                            start = imageHorizontalPad,
                                            end = imageHorizontalPad,
                                            top = imageTopPad,
                                            bottom = imageBottomPad,
                                        ),
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        Image(
                                            pageImage!!,
                                            pageFile.name,
                                            Modifier.fillMaxSize().graphicsLayer {
                                                scaleX = scale
                                                scaleY = scale
                                                translationX = offset.x
                                                translationY = offset.y
                                            },
                                            contentScale = ContentScale.Fit,
                                        )
                                    }
                                } else if (pageIdx == pagerState.currentPage && loadError.isNotEmpty() && local == null) {
                                    Column(Modifier.padding(scaffoldPadding).padding(24.dp)) {
                                        Text(loadError, color = palette.subtext)
                                        TextButton(onClick = { revision++ }) { Text(tr("Retry", "Thử lại")) }
                                    }
                                } else {
                                    Box(Modifier.padding(scaffoldPadding)) {
                                        AttachmentPreviewSkeleton(
                                            isImage = pageFile.kind == "image" || pageFile.name.endsWith(".pdf", ignoreCase = true),
                                            contentDesc = tr("Loading ${pageFile.name}", "Đang tải ${pageFile.name}"),
                                        )
                                    }
                                }
                            }
                        }
                    } else when {
                        loading -> Box(Modifier.padding(scaffoldPadding)) {
                            AttachmentPreviewSkeleton(
                                isImage = activeFile.kind == "image" || activeFile.name.endsWith(".pdf", ignoreCase = true),
                                contentDesc = tr("Loading ${activeFile.name}", "Đang tải ${activeFile.name}"),
                            )
                        }
                        loadError.isNotEmpty() && local == null -> Column(Modifier.padding(scaffoldPadding).padding(24.dp)) { Text(loadError, color = palette.subtext); TextButton(onClick = { revision++ }) { Text(tr("Retry", "Thử lại")) } }
                        image != null -> {
                            var scale by remember(activeFile.path) { mutableFloatStateOf(1f) }
                            var offset by remember(activeFile.path) { mutableStateOf(androidx.compose.ui.geometry.Offset.Zero) }
                            var containerSize by remember(activeFile.path) { mutableStateOf(IntSize.Zero) }
                            fun clampOffset(raw: androidx.compose.ui.geometry.Offset, targetScale: Float): androidx.compose.ui.geometry.Offset {
                                if (targetScale <= 1f) return androidx.compose.ui.geometry.Offset.Zero
                                val maxX = (containerSize.width * (targetScale - 1f) / 2f).coerceAtLeast(0f)
                                val maxY = (containerSize.height * (targetScale - 1f) / 2f).coerceAtLeast(0f)
                                return androidx.compose.ui.geometry.Offset(
                                    raw.x.coerceIn(-maxX, maxX),
                                    raw.y.coerceIn(-maxY, maxY),
                                )
                            }
                            Box(
                                Modifier.fillMaxSize()
                                    .clip(RoundedCornerShape(0.dp))
                                    .onSizeChanged {
                                        containerSize = it
                                        offset = clampOffset(offset, scale)
                                    }
                                    .pointerInput(activeFile.path) {
                                        detectTapGestures(
                                            onTap = { chromeVisible = !chromeVisible },
                                            onDoubleTap = {
                                                if (scale > 1f) {
                                                    scale = 1f
                                                    offset = androidx.compose.ui.geometry.Offset.Zero
                                                } else {
                                                    scale = 2.5f
                                                    offset = androidx.compose.ui.geometry.Offset.Zero
                                                }
                                            },
                                        )
                                    }
                                    .pointerInput(activeFile.path) {
                                        detectTransformGestures { _, pan, zoom, _ ->
                                            val nextScale = (scale * zoom).coerceIn(1f, 5f)
                                            scale = nextScale
                                            offset = clampOffset(offset + pan, nextScale)
                                        }
                                    },
                                contentAlignment = Alignment.Center,
                            ) {
                                Box(
                                    Modifier.fillMaxSize().padding(
                                        start = imageHorizontalPad,
                                        end = imageHorizontalPad,
                                        top = imageTopPad,
                                        bottom = imageBottomPad,
                                    ),
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Image(
                                        image!!,
                                        activeFile.name,
                                        Modifier.fillMaxSize().graphicsLayer {
                                            scaleX = scale
                                            scaleY = scale
                                            translationX = offset.x
                                            translationY = offset.y
                                        },
                                        contentScale = ContentScale.Fit,
                                    )
                                }
                            }
                        }
                        text != null -> {
                            val styledSource = text!!
                            val codeLines = remember(styledSource) { splitAnnotatedStringLines(styledSource) }
                            val gutterDigits = remember(codeLines.size) { maxOf(3, codeLines.size.toString().length) }
                            val gutterWidth = remember(gutterDigits) { (gutterDigits * 9 + 14).dp }
                            val hlStart = activeFile.lineStart?.takeIf { it > 0 } ?: 0
                            val hlEnd = if (hlStart > 0) (activeFile.lineEnd?.takeIf { it >= hlStart } ?: hlStart) else 0
                            val hlBg = palette.accent.copy(alpha = if (palette.isDark) 0.16f else 0.14f)
                            val selBg = palette.accent.copy(alpha = if (palette.isDark) 0.25f else 0.20f)
                            val hlStripe = palette.accent
                            LaunchedEffect(activeFile.path, hlStart, codeLines.size) {
                                if (hlStart in 1..codeLines.size) {
                                    codeListState.scrollToItem((hlStart - 1 - 3).coerceAtLeast(0))
                                }
                            }
                            val hScrollState = rememberScrollState()
                            val listContent: @Composable () -> Unit = {
                                SelectionContainer(Modifier.fillMaxSize()) {
                                    LazyColumn(
                                        state = codeListState,
                                        modifier = Modifier.fillMaxSize(),
                                        contentPadding = PaddingValues(
                                            top = scaffoldPadding.calculateTopPadding() + 8.dp,
                                            bottom = scaffoldPadding.calculateBottomPadding() +
                                                if (onQuoteToComposer != null && quoteRange != null) 76.dp else 16.dp,
                                        ),
                                    ) {
                                        itemsIndexed(codeLines, key = { idx, _ -> idx }) { idx, lineText ->
                                            val lineNo = idx + 1
                                            val isSelected = quoteRange?.let { lineNo in it.first..it.second } == true
                                            val isHighlighted = hlStart > 0 && lineNo in hlStart..hlEnd
                                            val lineBg = if (isSelected) selBg else if (isHighlighted) hlBg else Color.Transparent
                                            val gutterDesc = if (isSelected) {
                                                tr("Line $lineNo selected. Tap to adjust quote range.", "Đã chọn dòng $lineNo. Chạm để chỉnh đoạn trích dẫn.")
                                            } else {
                                                tr("Quote from line $lineNo", "Trích dẫn từ dòng $lineNo")
                                            }
                                            Row(
                                                modifier = Modifier
                                                    .fillMaxWidth()
                                                    .drawBehind {
                                                        if (lineBg != Color.Transparent) {
                                                            drawRect(color = lineBg)
                                                            drawRect(
                                                                color = hlStripe,
                                                                topLeft = Offset.Zero,
                                                                size = Size(3.dp.toPx(), size.height),
                                                            )
                                                        }
                                                    }
                                                    .padding(start = 8.dp, end = 12.dp, top = 1.dp, bottom = 1.dp),
                                                verticalAlignment = Alignment.Top,
                                            ) {
                                                Text(
                                                    text = lineNo.toString(),
                                                    color = if (isSelected || isHighlighted) palette.accent else palette.subtext.copy(alpha = 0.6f),
                                                    style = MaterialTheme.typography.bodyMedium,
                                                    fontFamily = FontFamily.Monospace,
                                                    textAlign = TextAlign.End,
                                                    maxLines = 1,
                                                    softWrap = false,
                                                    modifier = Modifier
                                                        .width(gutterWidth)
                                                        .let { base ->
                                                            if (onQuoteToComposer != null) {
                                                                base
                                                                    .clip(RoundedCornerShape(4.dp))
                                                                    .clickable(role = Role.Button) {
                                                                        quoteRange = toggleQuoteSelection(quoteRange, lineNo)
                                                                    }
                                                                    .semantics { contentDescription = gutterDesc }
                                                            } else base
                                                        }
                                                        .padding(end = 10.dp),
                                                )
                                                Text(
                                                    text = lineText,
                                                    style = MaterialTheme.typography.bodyMedium,
                                                    fontFamily = FontFamily.Monospace,
                                                    softWrap = wrapLines,
                                                    modifier = if (wrapLines) Modifier.weight(1f) else Modifier,
                                                )
                                            }
                                        }
                                    }
                                }
                            }
                            if (wrapLines) {
                                listContent()
                            } else {
                                Box(Modifier.fillMaxSize().horizontalScroll(hScrollState)) {
                                    Box(Modifier.widthIn(min = 1200.dp).fillMaxHeight()) {
                                        listContent()
                                    }
                                }
                            }
                        }
                        else -> {
                            val fallbackPreviewMessage = if (isApk) {
                                tr(
                                    "Tap Install APK to install directly, or save a copy to Downloads.",
                                    "Bấm Cài đặt APK để cài trực tiếp, hoặc lưu một bản vào Tải xuống.",
                                )
                            } else {
                                tr(
                                    "Use Save or Open with to view this file in another app.",
                                    "Dùng Lưu hoặc Mở bằng để xem tệp này trong ứng dụng khác.",
                                )
                            }
                            Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.padding(scaffoldPadding).padding(24.dp)) {
                                ChatGlyph(ChatIcon.File)
                                Text(activeFile.name, Modifier.padding(16.dp))
                                Text(previewError.ifBlank { fallbackPreviewMessage }, color = palette.subtext)
                            }
                        }
                    }
                    Column(
                        Modifier
                            .align(Alignment.BottomCenter)
                            .fillMaxWidth()
                            .padding(
                                start = 12.dp,
                                end = 12.dp,
                                bottom = scaffoldPadding.calculateBottomPadding() + 8.dp,
                            ),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        val activeQuoteRange = quoteRange
                        val activeRawText = rawText
                        if (onQuoteToComposer != null && activeQuoteRange != null && activeRawText != null) {
                            val rangeText = if (activeQuoteRange.first == activeQuoteRange.second) {
                                "L${activeQuoteRange.first}"
                            } else {
                                "L${activeQuoteRange.first}–L${activeQuoteRange.second}"
                            }
                            Surface(
                                color = modexFloatingGlassOverlayColor(palette.mantle, palette),
                                shape = CircleShape,
                                border = modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.55f)),
                                tonalElevation = 0.dp,
                                shadowElevation = 0.dp,
                            ) {
                                Row(
                                    Modifier
                                        .modexGlassSheen(CircleShape, palette, strong = true)
                                        .padding(horizontal = 6.dp, vertical = 2.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                                ) {
                                    Button(
                                        onClick = {
                                            val formatted = formatCodeQuote(
                                                path = activeFile.path,
                                                startLine = activeQuoteRange.first,
                                                endLine = activeQuoteRange.second,
                                                text = activeRawText,
                                            )
                                            if (formatted.isNotBlank()) {
                                                quoteRange = null
                                                onQuoteToComposer(formatted)
                                            }
                                        },
                                        shape = CircleShape,
                                        colors = ButtonDefaults.buttonColors(
                                            containerColor = palette.accent,
                                            contentColor = contrastInkFor(palette.accent),
                                        ),
                                        elevation = null,
                                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 0.dp),
                                        modifier = Modifier.heightIn(min = 48.dp),
                                    ) {
                                        Text(
                                            tr("Ask about $rangeText", "Hỏi về $rangeText"),
                                            style = MaterialTheme.typography.labelMedium,
                                            maxLines = 1,
                                            softWrap = false,
                                        )
                                    }
                                    TextButton(
                                        onClick = { quoteRange = null },
                                        modifier = Modifier.heightIn(min = 48.dp),
                                    ) {
                                        Text(
                                            tr("Clear", "Bỏ chọn"),
                                            style = MaterialTheme.typography.labelMedium,
                                            color = palette.subtext,
                                            maxLines = 1,
                                            softWrap = false,
                                        )
                                    }
                                }
                            }
                        }
                        if (actionError.isNotBlank()) {
                            val errShape = RoundedCornerShape(12.dp)
                            Surface(
                                color = modexFloatingGlassOverlayColor(palette.mantle, palette),
                                shape = errShape,
                                border = modexGlassBorder(palette, accent = palette.danger.copy(alpha = 0.5f)),
                                tonalElevation = 0.dp,
                                shadowElevation = 0.dp,
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Text(
                                    actionError,
                                    color = palette.danger,
                                    style = MaterialTheme.typography.bodySmall,
                                    modifier = Modifier
                                        .modexGlassSheen(errShape, palette, strong = true)
                                        .padding(horizontal = 14.dp, vertical = 10.dp),
                                )
                            }
                        }
                        AnimatedVisibility(
                            visible = toast != null,
                            enter = fadeIn() + slideInVertically { it / 2 },
                            exit = fadeOut() + slideOutVertically { it / 2 },
                        ) {
                            val activeToast = toast ?: lastToast
                            if (activeToast != null) {
                                val toastShape = RoundedCornerShape(12.dp)
                                Surface(
                                    color = modexFloatingGlassOverlayColor(if (palette.isDark) palette.surface else palette.mantle, palette),
                                    shape = toastShape,
                                    border = modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.45f)),
                                    tonalElevation = 0.dp,
                                    shadowElevation = 0.dp,
                                    modifier = Modifier.fillMaxWidth(),
                                ) {
                                    Row(
                                        Modifier
                                            .fillMaxWidth()
                                            .heightIn(min = 48.dp)
                                            .modexGlassSheen(toastShape, palette, strong = true)
                                            .padding(start = 12.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                                    ) {
                                        ChatGlyph(ChatIcon.Check, color = palette.accent, glyphSize = 18.dp)
                                        Text(
                                            when {
                                                !activeToast.inDownloads -> tr("Saved", "Đã lưu")
                                                activeToast.alreadySaved -> tr("Already in Downloads", "Đã có trong Tải xuống")
                                                else -> tr("Saved to Downloads", "Đã lưu vào Tải xuống")
                                            },
                                            style = MaterialTheme.typography.bodySmall,
                                            color = palette.text,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f),
                                        )
                                        TextButton(
                                            onClick = {
                                                val source = local
                                                if (resolveAttachmentOpenStrategy(activeFile.name, chooser = false) == AttachmentOpenStrategy.INSTALL_APK &&
                                                    source?.isFile == true
                                                ) {
                                                    toast = null
                                                    installApkFile(source)
                                                    return@TextButton
                                                }
                                                try {
                                                    openUri(activeToast.uriString.toUri(), activeToast.mime)
                                                    toast = null
                                                } catch (_: Exception) {
                                                    actionError = if (activeToast.inDownloads) {
                                                        trNow("Saved successfully. Open the Downloads app to find the file.", "Đã lưu thành công. Mở ứng dụng Tải xuống để tìm tệp.")
                                                    } else {
                                                        trNow("Saved successfully, but no compatible app could open it.", "Đã lưu thành công, nhưng không có ứng dụng phù hợp để mở.")
                                                    }
                                                }
                                            },
                                            modifier = Modifier.heightIn(min = 48.dp),
                                        ) {
                                            Text(tr("Open", "Mở"), color = palette.accent)
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
