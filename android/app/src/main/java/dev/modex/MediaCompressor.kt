package dev.modex

import android.content.ContentResolver
import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.ImageDecoder
import android.graphics.Matrix
import android.media.ExifInterface
import android.media.MediaMetadataRetriever
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import androidx.annotation.OptIn
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.util.UnstableApi
import androidx.media3.effect.FrameDropEffect
import androidx.media3.effect.Presentation
import androidx.media3.transformer.Composition
import androidx.media3.transformer.DefaultEncoderFactory
import androidx.media3.transformer.EditedMediaItem
import androidx.media3.transformer.Effects
import androidx.media3.transformer.ExportException
import androidx.media3.transformer.ExportResult
import androidx.media3.transformer.ProgressHolder
import androidx.media3.transformer.Transformer
import androidx.media3.transformer.VideoEncoderSettings
import java.io.File
import java.io.InputStream
import java.util.Locale
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlin.math.max
import kotlin.math.roundToInt
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext

internal enum class MediaCompressionMode { NONE, IMAGE, VIDEO }

internal data class PreparedUploadMedia(
    val name: String,
    val openStream: () -> InputStream,
    val sizeBytes: Long?,
    val cleanup: () -> Unit = {},
)

internal const val IMAGE_COMPRESS_THRESHOLD_BYTES = 1_572_864L // 1.5 MiB
internal const val IMAGE_MAX_TARGET_BYTES = 4L * 1024 * 1024
internal const val VIDEO_COMPRESS_THRESHOLD_BYTES = 12L * 1024 * 1024
private const val VIDEO_TARGET_BITRATE = 2_500_000
private const val TEMP_SWEEP_MAX_AGE_MS = 60 * 60 * 1000L

private val imageExts = setOf("png", "jpg", "jpeg", "webp", "heic", "heif", "bmp")
private val modernImageExts = setOf("heic", "heif", "bmp")
private val videoExts = setOf("mp4", "mov", "mkv", "webm", "3gp", "m4v")

internal fun classifyMediaCompression(
    name: String,
    mimeType: String?,
    sizeBytes: Long?,
    sendOriginal: Boolean,
): MediaCompressionMode {
    if (sendOriginal) return MediaCompressionMode.NONE
    val normalizedMime = mimeType?.trim()?.lowercase(Locale.ROOT).orEmpty()
    val ext = name.substringAfterLast('.', "").lowercase(Locale.ROOT)
    if (normalizedMime == "image/gif" || ext == "gif") return MediaCompressionMode.NONE

    val isImage = normalizedMime.startsWith("image/") || ext in imageExts
    if (isImage) {
        val mustConvert = ext in modernImageExts ||
            normalizedMime == "image/heic" ||
            normalizedMime == "image/heif" ||
            normalizedMime == "image/bmp" ||
            normalizedMime == "image/x-ms-bmp"
        if (mustConvert || sizeBytes == null || sizeBytes > IMAGE_COMPRESS_THRESHOLD_BYTES) {
            return MediaCompressionMode.IMAGE
        }
        return MediaCompressionMode.NONE
    }

    val isVideo = normalizedMime.startsWith("video/") || ext in videoExts
    if (isVideo && (sizeBytes == null || sizeBytes > VIDEO_COMPRESS_THRESHOLD_BYTES)) {
        return MediaCompressionMode.VIDEO
    }
    return MediaCompressionMode.NONE
}

internal fun scaledImageDimensions(width: Int, height: Int, maxLongEdge: Int = 2048): Pair<Int, Int> {
    if (width <= 0 || height <= 0 || maxLongEdge <= 0) return width.coerceAtLeast(1) to height.coerceAtLeast(1)
    val longest = max(width, height)
    if (longest <= maxLongEdge) return width to height
    val scale = maxLongEdge.toDouble() / longest.toDouble()
    val w = (width * scale).roundToInt().coerceAtLeast(1)
    val h = (height * scale).roundToInt().coerceAtLeast(1)
    return w to h
}

internal fun videoTargetHeight(width: Int, height: Int, rotationDegrees: Int = 0, maxShortSide: Int = 720): Int? {
    if (width <= 0 || height <= 0 || maxShortSide <= 0) return null
    val swapped = ((rotationDegrees % 180) + 180) % 180 == 90
    val dispW = if (swapped) height else width
    val dispH = if (swapped) width else height
    val shortSide = minOf(dispW, dispH)
    if (shortSide <= maxShortSide) return null
    val scaledH = (dispH.toDouble() * maxShortSide.toDouble() / shortSide.toDouble()).roundToInt()
    return (scaledH and 1.inv()).coerceAtLeast(2)
}

internal fun replaceExtension(name: String, newExt: String): String {
    val cleanExt = newExt.trimStart('.')
    val dot = name.lastIndexOf('.')
    val base = if (dot > 0) name.substring(0, dot) else name
    return if (cleanExt.isEmpty()) base else "$base.$cleanExt"
}

private fun sweepStaleUploadCache(dir: File, nowMs: Long = System.currentTimeMillis()) {
    dir.listFiles()?.forEach { child ->
        if (nowMs - child.lastModified() > TEMP_SWEEP_MAX_AGE_MS) {
            child.deleteRecursively()
        }
    }
}

internal suspend fun prepareUploadMedia(
    appContext: Context,
    resolver: ContentResolver,
    uri: Uri,
    name: String,
    declaredMime: String?,
    declaredSize: Long?,
    sendOriginal: Boolean,
    onProgress: (String) -> Unit,
): PreparedUploadMedia = withContext(Dispatchers.IO) {
    if (declaredSize != null && declaredSize > MAX_RAW_UPLOAD_INPUT_BYTES) {
        error(trNow("File exceeds 500 MiB raw input limit.", "Tệp vượt quá giới hạn đầu vào 500 MiB."))
    }
    val mode = classifyMediaCompression(name, declaredMime, declaredSize, sendOriginal)
    val openOriginal: () -> InputStream = {
        resolver.openInputStream(uri) ?: error(trNow("Document unavailable.", "Không thể mở tài liệu."))
    }
    val tempRoot = File(appContext.cacheDir, "modex-upload-tmp").apply {
        mkdirs()
        sweepStaleUploadCache(this)
    }

    when (mode) {
        MediaCompressionMode.NONE -> {
            val limit = maxAttachmentBytesFor(attachmentKind(name))
            require(declaredSize == null || declaredSize <= limit) {
                if (attachmentKind(name) == "image") trNow("Image exceeds 20 MiB.", "Ảnh vượt quá 20 MiB.")
                else trNow("File exceeds 100 MiB.", "Tệp vượt quá 100 MiB.")
            }
            PreparedUploadMedia(name = name, openStream = openOriginal, sizeBytes = declaredSize)
        }

        MediaCompressionMode.IMAGE -> {
            onProgress(trNow("Compressing $name…", "Đang nén $name…"))
            val outFile = File(tempRoot, "${UUID.randomUUID()}.jpg")
            val compressedOk = runCatching {
                compressImageUriToJpeg(resolver, uri, outFile)
                outFile.isFile && outFile.length() in 1L..MAX_IMAGE_ATTACHMENT_BYTES
            }.getOrDefault(false)

            val ext = name.substringAfterLast('.', "").lowercase(Locale.ROOT)
            val alreadyStandardFormat = ext in setOf("png", "jpg", "jpeg", "webp") &&
                declaredMime?.lowercase(Locale.ROOT) !in setOf("image/heic", "image/heif", "image/bmp")
            val compressedSmaller = compressedOk && (declaredSize == null || !alreadyStandardFormat || outFile.length() < declaredSize)

            if (compressedSmaller) {
                val targetName = if (alreadyStandardFormat && ext == "jpeg") name else replaceExtension(name, "jpg")
                PreparedUploadMedia(
                    name = targetName,
                    openStream = { outFile.inputStream() },
                    sizeBytes = outFile.length(),
                    cleanup = { outFile.delete() },
                )
            } else {
                outFile.delete()
                require(declaredSize == null || declaredSize <= MAX_IMAGE_ATTACHMENT_BYTES) {
                    trNow("Image exceeds 20 MiB.", "Ảnh vượt quá 20 MiB.")
                }
                PreparedUploadMedia(name = name, openStream = openOriginal, sizeBytes = declaredSize)
            }
        }

        MediaCompressionMode.VIDEO -> {
            onProgress(trNow("Compressing $name…", "Đang nén $name…"))
            val outFile = File(tempRoot, "${UUID.randomUUID()}.mp4")
            val compressedOk = try {
                transcodeVideoToMp4(appContext, uri, outFile) { pct ->
                    onProgress(trNow("Compressing $name · $pct%", "Đang nén $name · $pct%"))
                }
                outFile.isFile && outFile.length() in 1L..MAX_FILE_ATTACHMENT_BYTES
            } catch (cancelled: CancellationException) {
                outFile.delete()
                throw cancelled
            } catch (_: Exception) {
                false
            }

            if (compressedOk && (declaredSize == null || outFile.length() < declaredSize)) {
                val targetName = replaceExtension(name, "mp4")
                PreparedUploadMedia(
                    name = targetName,
                    openStream = { outFile.inputStream() },
                    sizeBytes = outFile.length(),
                    cleanup = { outFile.delete() },
                )
            } else {
                outFile.delete()
                require(declaredSize == null || declaredSize <= MAX_FILE_ATTACHMENT_BYTES) {
                    trNow("Video could not be compressed below 100 MiB.", "Không thể nén video xuống dưới 100 MiB.")
                }
                PreparedUploadMedia(name = name, openStream = openOriginal, sizeBytes = declaredSize)
            }
        }
    }
}

private fun compressImageUriToJpeg(resolver: ContentResolver, uri: Uri, dest: File) {
    val decoded = decodeScaledBitmap(resolver, uri, 2048) ?: error("Unable to decode image")
    var working: Bitmap = flattenAlphaForJpeg(decoded)
    if (working !== decoded) decoded.recycle()
    try {
        writeJpegWithBudget(working, dest, quality = 85)
        if (dest.length() > IMAGE_MAX_TARGET_BYTES) {
            writeJpegWithBudget(working, dest, quality = 72)
        }
        if (dest.length() > IMAGE_MAX_TARGET_BYTES && max(working.width, working.height) > 1600) {
            val (w, h) = scaledImageDimensions(working.width, working.height, 1600)
            val smaller = Bitmap.createScaledBitmap(working, w, h, true)
            if (smaller !== working) {
                working.recycle()
                working = smaller
            }
            writeJpegWithBudget(working, dest, quality = 72)
        }
    } finally {
        if (!working.isRecycled) working.recycle()
    }
}

private fun decodeScaledBitmap(resolver: ContentResolver, uri: Uri, maxLongEdge: Int): Bitmap? {
    if (Build.VERSION.SDK_INT >= 28) {
        val source = ImageDecoder.createSource(resolver, uri)
        return ImageDecoder.decodeBitmap(source) { decoder, info, _ ->
            decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
            val (w, h) = scaledImageDimensions(info.size.width, info.size.height, maxLongEdge)
            decoder.setTargetSize(w, h)
        }
    }
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
    val rawW = bounds.outWidth
    val rawH = bounds.outHeight
    if (rawW <= 0 || rawH <= 0) return null
    var sample = 1
    while (max(rawW / sample, rawH / sample) > maxLongEdge * 2) {
        sample *= 2
    }
    val opts = BitmapFactory.Options().apply {
        inSampleSize = sample
        inPreferredConfig = Bitmap.Config.ARGB_8888
    }
    val sampled = resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, opts) } ?: return null
    val oriented = applyExifOrientation(resolver, uri, sampled)
    val (targetW, targetH) = scaledImageDimensions(oriented.width, oriented.height, maxLongEdge)
    if (oriented.width == targetW && oriented.height == targetH) return oriented
    val scaled = Bitmap.createScaledBitmap(oriented, targetW, targetH, true)
    if (scaled !== oriented) oriented.recycle()
    return scaled
}

private fun applyExifOrientation(resolver: ContentResolver, uri: Uri, bitmap: Bitmap): Bitmap {
    val orientation = runCatching {
        resolver.openInputStream(uri)?.use { ExifInterface(it).getAttributeInt(ExifInterface.TAG_ORIENTATION, ExifInterface.ORIENTATION_NORMAL) }
    }.getOrNull() ?: return bitmap
    val matrix = Matrix()
    when (orientation) {
        ExifInterface.ORIENTATION_ROTATE_90 -> matrix.postRotate(90f)
        ExifInterface.ORIENTATION_ROTATE_180 -> matrix.postRotate(180f)
        ExifInterface.ORIENTATION_ROTATE_270 -> matrix.postRotate(270f)
        ExifInterface.ORIENTATION_FLIP_HORIZONTAL -> matrix.postScale(-1f, 1f)
        ExifInterface.ORIENTATION_FLIP_VERTICAL -> matrix.postScale(1f, -1f)
        ExifInterface.ORIENTATION_TRANSPOSE -> { matrix.postRotate(90f); matrix.postScale(-1f, 1f) }
        ExifInterface.ORIENTATION_TRANSVERSE -> { matrix.postRotate(270f); matrix.postScale(-1f, 1f) }
        else -> return bitmap
    }
    val rotated = Bitmap.createBitmap(bitmap, 0, 0, bitmap.width, bitmap.height, matrix, true)
    if (rotated !== bitmap) bitmap.recycle()
    return rotated
}

private fun flattenAlphaForJpeg(bitmap: Bitmap): Bitmap {
    if (!bitmap.hasAlpha()) return bitmap
    val out = Bitmap.createBitmap(bitmap.width, bitmap.height, Bitmap.Config.ARGB_8888)
    val canvas = Canvas(out)
    canvas.drawColor(Color.WHITE)
    canvas.drawBitmap(bitmap, 0f, 0f, null)
    return out
}

private fun writeJpegWithBudget(bitmap: Bitmap, dest: File, quality: Int) {
    dest.outputStream().use { out ->
        check(bitmap.compress(Bitmap.CompressFormat.JPEG, quality, out)) { "JPEG compression failed" }
    }
}

private fun probeVideoTargetHeight(appContext: Context, uri: Uri): Int? {
    val retriever = MediaMetadataRetriever()
    return try {
        retriever.setDataSource(appContext, uri)
        val w = retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_WIDTH)?.toIntOrNull() ?: return null
        val h = retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_HEIGHT)?.toIntOrNull() ?: return null
        val rot = retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_VIDEO_ROTATION)?.toIntOrNull() ?: 0
        videoTargetHeight(w, h, rot)
    } catch (_: Exception) {
        null
    } finally {
        runCatching { retriever.release() }
    }
}

@OptIn(UnstableApi::class)
private suspend fun transcodeVideoToMp4(
    appContext: Context,
    uri: Uri,
    outFile: File,
    onPercent: (Int) -> Unit,
): Unit {
    val targetHeight = probeVideoTargetHeight(appContext, uri)
    suspendCancellableCoroutine { cont ->
    val thread = HandlerThread("modex-video-compress").apply { start() }
    val handler = Handler(thread.looper)
    val settled = AtomicBoolean(false)
    var transformer: Transformer? = null

    fun finishOnce(action: () -> Unit) {
        if (settled.compareAndSet(false, true)) {
            handler.removeCallbacksAndMessages(null)
            thread.quitSafely()
            action()
        }
    }

    handler.post {
        if (settled.get()) {
            thread.quitSafely()
            return@post
        }
        try {
            val videoSettings = VideoEncoderSettings.Builder()
                .setBitrate(VIDEO_TARGET_BITRATE)
                .build()
            val encoderFactory = DefaultEncoderFactory.Builder(appContext)
                .setRequestedVideoEncoderSettings(videoSettings)
                .build()
            val videoEffects = buildList<androidx.media3.common.Effect> {
                add(FrameDropEffect.createDefaultFrameDropEffect(30f))
                if (targetHeight != null) add(Presentation.createForHeight(targetHeight))
            }
            val edited = EditedMediaItem.Builder(MediaItem.fromUri(uri))
                .setEffects(Effects(emptyList(), videoEffects))
                .build()
            val built = Transformer.Builder(appContext)
                .setLooper(thread.looper)
                .setVideoMimeType(MimeTypes.VIDEO_H264)
                .setAudioMimeType(MimeTypes.AUDIO_AAC)
                .setEncoderFactory(encoderFactory)
                .addListener(object : Transformer.Listener {
                    override fun onCompleted(composition: Composition, exportResult: ExportResult) {
                        finishOnce { cont.resume(Unit) }
                    }

                    override fun onError(composition: Composition, exportResult: ExportResult, exportException: ExportException) {
                        finishOnce { cont.resumeWithException(exportException) }
                    }
                })
                .build()
            transformer = built
            built.start(edited, outFile.absolutePath)

            val holder = ProgressHolder()
            val poll = object : Runnable {
                override fun run() {
                    if (settled.get()) return
                    val state = built.getProgress(holder)
                    if (state == Transformer.PROGRESS_STATE_AVAILABLE) {
                        onPercent(holder.progress.coerceIn(0, 99))
                    }
                    handler.postDelayed(this, 250L)
                }
            }
            handler.postDelayed(poll, 250L)
        } catch (failure: Throwable) {
            finishOnce { cont.resumeWithException(failure) }
        }
    }

    cont.invokeOnCancellation {
        handler.post {
            runCatching { transformer?.cancel() }
            runCatching { outFile.delete() }
            finishOnce {}
        }
    }
    }
}
