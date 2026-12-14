package dev.modex

import android.content.ClipData
import android.content.Context
import android.app.Activity
import android.app.DownloadManager
import android.content.Intent
import android.graphics.BitmapFactory
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.horizontalScroll
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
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
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.FileProvider
import java.io.File
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

private suspend fun imagePreview(file: File, maxEdge: Int = 2048) = withContext(Dispatchers.IO) {
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeFile(file.path, bounds)
    require(bounds.outWidth > 0 && bounds.outHeight > 0)
    var sample = 1
    while (bounds.outWidth / sample > maxEdge || bounds.outHeight / sample > maxEdge) sample *= 2
    BitmapFactory.decodeFile(file.path, BitmapFactory.Options().apply { inSampleSize = sample })?.asImageBitmap()
}

internal val AttachmentPreviewStateSaver = listSaver<MutableState<Attachment?>, Any>(
    save = { state -> state.value?.let { listOf(it.path, it.name, it.kind, it.size) }.orEmpty() },
    restore = { saved -> mutableStateOf(saved.takeIf { it.isNotEmpty() }?.let { Attachment(it[0] as String, it[1] as String, it[2] as String, it[3] as Long) }) },
)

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
internal fun AttachmentTile(file: Attachment, load: suspend (Attachment) -> File, onOpen: () -> Unit, onRemove: (() -> Unit)? = null) {
    val image by produceState<androidx.compose.ui.graphics.ImageBitmap?>(null, file.path, file.kind) {
        if (file.kind == "image") value = runCatching { imagePreview(load(file), 384) }.getOrNull()
    }
    val palette = LocalModexPalette.current
    Box {
        Surface(onClick = onOpen, shape = RoundedCornerShape(10.dp), color = palette.surface, modifier = Modifier.width(if (file.kind == "image") 128.dp else 184.dp)) {
            Column {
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
        if (onRemove != null) IconButton(onClick = onRemove, colors = IconButtonDefaults.iconButtonColors(containerColor = palette.mantle.copy(alpha = 0.92f), contentColor = palette.text), modifier = Modifier.align(Alignment.TopEnd).size(48.dp).padding(6.dp)) { ChatGlyph(ChatIcon.Close, tr("Remove ${file.name}", "Gỡ ${file.name}")) }
    }
}

@Composable
internal fun AttachmentViewer(file: Attachment, load: suspend (Attachment) -> File, host: String = "", onDismiss: () -> Unit) {
    val context = LocalContext.current
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val scope = rememberCoroutineScope()
    var revision by remember { mutableIntStateOf(0) }
    var localPath by rememberSaveable(host, file.path, file.name, file.size) { mutableStateOf("") }
    var image by remember(file.path) { mutableStateOf<androidx.compose.ui.graphics.ImageBitmap?>(null) }
    var rawText by remember(file.path) { mutableStateOf<String?>(null) }
    var text by remember(file.path) { mutableStateOf<AnnotatedString?>(null) }
    var copied by remember(file.path) { mutableStateOf(false) }
    var loadError by remember(file.path) { mutableStateOf("") }
    var previewError by remember(file.path) { mutableStateOf("") }
    var actionError by rememberSaveable(host, file.path, file.name, file.size) { mutableStateOf("") }
    var loading by remember(file.path) { mutableStateOf(true) }
    var saving by remember(file.path) { mutableStateOf(false) }
    var savedUri by rememberSaveable(host, file.path, file.name, file.size) { mutableStateOf("") }
    var savedMime by rememberSaveable(host, file.path, file.name, file.size) { mutableStateOf("") }
    var savedInDownloads by rememberSaveable(host, file.path, file.name, file.size) { mutableStateOf(false) }
    var pending by rememberSaveable(host, file.path, file.name, file.size, saver = PendingAttachmentExportStateSaver) {
        mutableStateOf<PendingAttachmentExport?>(null)
    }
    val local = localPath.takeIf { it.isNotBlank() }?.let(::File)

    fun openUri(uri: android.net.Uri, mime: String, chooser: Boolean = false) {
        val view = Intent(Intent.ACTION_VIEW).setDataAndType(uri, mime)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            .apply { clipData = ClipData.newRawUri(file.name, uri) }
        context.startActivity(if (chooser) Intent.createChooser(view, trNow("Open attachment", "Mở tệp đính kèm")) else view)
    }
    fun save(source: File, mime: String, inDownloads: Boolean, write: suspend () -> android.net.Uri) {
        scope.launch {
            saving = true; actionError = ""
            try {
                val uri = write()
                savedUri = uri.toString(); savedMime = context.contentResolver.getType(uri) ?: mime; savedInDownloads = inDownloads
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (_: Exception) { actionError = trNow("Could not save this attachment. Check the destination has space and try again.", "Không thể lưu tệp đính kèm này. Hãy kiểm tra dung lượng đích rồi thử lại.") }
            finally { saving = false }
        }
    }
    val saveAs = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val uri = result.data?.data.takeIf { result.resultCode == Activity.RESULT_OK }
        val staged = pending
        pending = null
        val source = staged?.sourceFor(host, file)
        if (uri != null && source != null) save(source, staged.mime, false) { saveAttachmentToUri(context, source, uri) }
    }
    LaunchedEffect(file.path, revision, palette, syntax) {
        loading = true; loadError = ""; previewError = ""; image = null; rawText = null; text = null; copied = false
        try {
            val downloaded = load(file)
            localPath = downloaded.absolutePath
            if (file.kind == "image") {
                image = try { imagePreview(downloaded) }
                catch (cancelled: CancellationException) { throw cancelled }
                catch (_: Exception) { null }
                if (image == null) previewError = trNow("A preview is not available, but the original file can still be saved or opened.", "Không có bản xem trước, nhưng bạn vẫn có thể lưu hoặc mở tệp gốc.")
            } else {
                val loadedText = withContext(Dispatchers.IO) { attachmentTextPreview(downloaded) }
                rawText = loadedText
                text = loadedText?.let { raw ->
                    withContext(Dispatchers.Default) {
                        if (file.name.endsWith(".json", true)) jsonPreview(raw, palette, syntax)
                        else highlightCode(raw, file.name, syntax)
                    }
                }
            }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (_: Exception) { loadError = trNow("Could not load this attachment. Reconnect and check the file still exists and is at most 20 MiB.", "Không thể tải tệp đính kèm này. Hãy kết nối lại và kiểm tra tệp còn tồn tại và không quá 20 MiB.") }
        finally { loading = false }
    }
    Dialog(onDismissRequest = onDismiss, properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        SyncDialogSystemBars(palette, clearDimBehind = true)
        Surface(Modifier.fillMaxSize(), color = palette.base) {
            Column(Modifier.fillMaxSize().windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Top + WindowInsetsSides.Horizontal))) {
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 52.dp).padding(horizontal = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    IconButton(onClick = onDismiss) { ChatGlyph(ChatIcon.Close, tr("Close preview", "Đóng xem trước")) }
                    Column(Modifier.weight(1f).padding(horizontal = 6.dp)) {
                        Text(file.name, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.titleMedium)
                        val parent = file.path.substringBeforeLast('/', "")
                        if (parent.isNotBlank()) {
                            Text(parent, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelSmall, color = palette.subtext)
                        }
                    }
                    rawText?.let { textToCopy ->
                        IconButton(onClick = {
                            if (copyToClipboard(context, file.name, textToCopy)) copied = true else notifyCopyFailed(context)
                        }) {
                            ChatGlyph(
                                if (copied) ChatIcon.Check else ChatIcon.Copy,
                                if (copied) tr("Copied file", "Đã sao chép tệp") else tr("Copy file", "Sao chép tệp"),
                                color = if (copied) palette.accent else palette.text,
                            )
                        }
                    }
                }
                HorizontalDivider(color = palette.surface)
                if (saving) Row(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                    CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp)
                    Text(
                        if (Build.VERSION.SDK_INT >= 29) tr("Saving to Downloads…", "Đang lưu vào Tải xuống…") else tr("Saving…", "Đang lưu…"),
                        Modifier.padding(start = 12.dp),
                        color = palette.subtext,
                    )
                }
                if (savedUri.isNotBlank() && !saving) Row(Modifier.fillMaxWidth().padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        if (savedInDownloads) tr("Saved to Downloads", "Đã lưu vào Tải xuống") else tr("Saved", "Đã lưu"),
                        Modifier.weight(1f),
                        color = palette.accent,
                        style = MaterialTheme.typography.bodySmall,
                    )
                    TextButton(onClick = {
                        try { openUri(android.net.Uri.parse(savedUri), savedMime) }
                        catch (_: Exception) {
                            actionError = if (savedInDownloads) {
                                trNow("Saved successfully. Open the Downloads app to find the file.", "Đã lưu thành công. Mở ứng dụng Tải xuống để tìm tệp.")
                            } else {
                                trNow("Saved successfully, but no compatible app could open it.", "Đã lưu thành công, nhưng không có ứng dụng phù hợp để mở.")
                            }
                        }
                    }) { Text(tr("Open", "Mở")) }
                    if (savedInDownloads) TextButton(onClick = {
                        try { context.startActivity(Intent(DownloadManager.ACTION_VIEW_DOWNLOADS)) }
                        catch (_: Exception) { actionError = trNow("Saved successfully. Open your file manager and choose Downloads.", "Đã lưu thành công. Mở trình quản lý tệp và chọn Tải xuống.") }
                    }) { Text(tr("Downloads", "Tải xuống")) }
                }
                if (actionError.isNotBlank()) Text(actionError, Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 6.dp), color = palette.danger, style = MaterialTheme.typography.bodySmall)
                Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
                    when {
                        loading -> CircularProgressIndicator()
                        loadError.isNotEmpty() && local == null -> Column(Modifier.padding(24.dp)) { Text(loadError, color = palette.subtext); TextButton(onClick = { revision++ }) { Text(tr("Retry", "Thử lại")) } }
                        image != null -> {
                            var scale by remember(file.path) { mutableFloatStateOf(1f) }
                            var offset by remember(file.path) { mutableStateOf(androidx.compose.ui.geometry.Offset.Zero) }
                            Box(Modifier.fillMaxSize().clip(RoundedCornerShape(0.dp)).pointerInput(file.path) {
                                detectTransformGestures { _, pan, zoom, _ -> scale = (scale * zoom).coerceIn(1f, 5f); offset = if (scale == 1f) androidx.compose.ui.geometry.Offset.Zero else offset + pan }
                            }) {
                                Image(image!!, file.name, Modifier.fillMaxSize().graphicsLayer { scaleX = scale; scaleY = scale; translationX = offset.x; translationY = offset.y }, contentScale = ContentScale.Fit)
                            }
                        }
                        text != null -> {
                            val lineCount = remember(rawText) { rawText?.count { it == '\n' }?.plus(1) ?: 1 }
                            val gutterText = remember(lineCount) { (1..lineCount).joinToString("\n") }
                            Row(
                                Modifier.fillMaxSize()
                                    .verticalScroll(rememberScrollState())
                                    .padding(vertical = 14.dp, horizontal = 10.dp),
                            ) {
                                Text(
                                    gutterText,
                                    color = palette.subtext.copy(alpha = 0.6f),
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontFamily = FontFamily.Monospace,
                                    modifier = Modifier.padding(end = 12.dp),
                                )
                                SelectionContainer(Modifier.weight(1f)) {
                                    Text(
                                        text!!,
                                        modifier = Modifier.horizontalScroll(rememberScrollState()),
                                        style = MaterialTheme.typography.bodyMedium,
                                        fontFamily = FontFamily.Monospace,
                                    )
                                }
                            }
                        }
                        else -> {
                            val fallbackPreviewMessage = tr(
                                "Use Save or Open with to view this file in another app.",
                                "Dùng Lưu hoặc Mở bằng để xem tệp này trong ứng dụng khác.",
                            )
                            Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.padding(24.dp)) {
                                ChatGlyph(ChatIcon.File)
                                Text(file.name, Modifier.padding(16.dp))
                                Text(previewError.ifBlank { fallbackPreviewMessage }, color = palette.subtext)
                            }
                        }
                    }
                }
                HorizontalDivider(thickness = 0.5.dp, color = palette.hairline)
                Surface(color = palette.mantle) {
                    val buttonPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp)
                    Row(
                        Modifier.fillMaxWidth()
                            .windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Bottom))
                            .padding(horizontal = 12.dp, vertical = 10.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        FilledTonalButton(
                            enabled = local != null && !loading && !saving && pending == null,
                            shape = RoundedCornerShape(10.dp),
                            contentPadding = buttonPadding,
                            colors = ButtonDefaults.filledTonalButtonColors(
                                containerColor = palette.surface,
                                contentColor = palette.accent,
                            ),
                            modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                            onClick = {
                                val source = local ?: return@FilledTonalButton
                                val mime = attachmentMime(file.name)
                                if (Build.VERSION.SDK_INT >= 29) save(source, mime, true) { saveAttachmentToDownloads(context, source, file.name) }
                                else {
                                    pending = PendingAttachmentExport(host, file, source.absolutePath, mime)
                                    try { saveAs.launch(Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType(mime).putExtra(Intent.EXTRA_TITLE, attachmentName(file.name))) }
                                    catch (_: Exception) { pending = null; actionError = trNow("No document picker is available. Try Open with instead.", "Không có trình chọn tệp. Hãy thử Mở bằng ứng dụng khác.") }
                                }
                            },
                        ) {
                            Text(
                                if (Build.VERSION.SDK_INT >= 29) tr("Save to Downloads", "Lưu vào Tải xuống") else tr("Save as…", "Lưu thành…"),
                                maxLines = 1,
                                softWrap = false,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        OutlinedButton(
                            enabled = local != null && !loading && !saving,
                            shape = RoundedCornerShape(10.dp),
                            contentPadding = buttonPadding,
                            modifier = Modifier.heightIn(min = 48.dp),
                            onClick = {
                                val source = local ?: return@OutlinedButton
                                try {
                                    val uri = FileProvider.getUriForFile(context, context.packageName + ".attachments", source)
                                    openUri(uri, attachmentMime(file.name), true)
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
    }
}
