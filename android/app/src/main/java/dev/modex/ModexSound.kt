package dev.modex

import android.content.Context
import android.media.AudioAttributes
import android.media.AudioManager
import android.media.MediaPlayer
import androidx.core.net.toUri
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import java.io.File

internal const val MODEX_SOUND_COOLDOWN_MS = 400L
internal const val MODEX_SOUND_PREVIEW_COOLDOWN_MS = 150L
internal const val MAX_CUSTOM_SOUND_BYTES = 10L * 1024L * 1024L
internal const val MAX_CUSTOM_SOUND_PLAYBACK_MS = 5_000L

internal val SUPPORTED_CUSTOM_SOUND_EXTENSIONS = setOf(
    "wav",
    "mp3",
    "ogg",
    "oga",
    "m4a",
    "flac",
    "opus",
    "aac",
    "webm",
)

internal fun isSupportedCustomSoundExtension(ext: String): Boolean =
    ext.trim().lowercase().removePrefix(".") in SUPPORTED_CUSTOM_SOUND_EXTENSIONS

internal fun extractCustomSoundExtension(displayName: String?, mimeType: String?): String? {
    val cleanName = displayName.orEmpty().trim()
    val dotIdx = cleanName.lastIndexOf('.')
    if (dotIdx >= 0 && dotIdx < cleanName.lastIndex) {
        val candidate = cleanName.substring(dotIdx + 1).lowercase()
        if (candidate in SUPPORTED_CUSTOM_SOUND_EXTENSIONS) return candidate
    }
    return when (mimeType.orEmpty().substringBefore(';').trim().lowercase()) {
        "audio/wav", "audio/x-wav", "audio/wave" -> "wav"
        "audio/mpeg", "audio/mp3" -> "mp3"
        "audio/ogg", "application/ogg" -> "ogg"
        "audio/mp4", "audio/x-m4a", "audio/m4a" -> "m4a"
        "audio/flac", "audio/x-flac" -> "flac"
        "audio/opus" -> "opus"
        "audio/aac" -> "aac"
        "audio/webm" -> "webm"
        else -> null
    }
}

internal fun sanitizeCustomSoundName(raw: String?, fallbackExt: String): String {
    val safeExt = fallbackExt.trim().lowercase().removePrefix(".").ifBlank { "wav" }
    val stripped = raw.orEmpty()
        .replace('\\', '/')
        .substringAfterLast('/')
        .replace(Regex("[\\u0000-\\u001F\\u007F]"), "")
        .trim()
    val base = if (stripped.isBlank() || stripped == "." || stripped == "..") {
        "custom.$safeExt"
    } else {
        stripped
    }
    return if (base.length > 80) base.take(80).trimEnd() else base
}

internal class ModexSoundPlayer(private val context: Context) {
    private val mainHandler by lazy { Handler(Looper.getMainLooper()) }
    private val lock = Any()
    private var lastPlayedAtMs: Long = 0L
    private var activePlayer: MediaPlayer? = null
    private var activeStopRunnable: Runnable? = null

    fun playNotify(customFile: File? = null) = play(
        customFile = customFile,
        fallbackResId = R.raw.modex_notify,
        volume = 1.0f,
        cooldownMs = MODEX_SOUND_COOLDOWN_MS,
    )

    fun playInChatChime(customFile: File? = null) = play(
        customFile = customFile,
        fallbackResId = R.raw.modex_chime,
        volume = if (customFile != null) 0.45f else 1.0f,
        cooldownMs = MODEX_SOUND_COOLDOWN_MS,
    )

    fun previewSound(customFile: File? = null) = play(
        customFile = customFile,
        fallbackResId = R.raw.modex_notify,
        volume = 1.0f,
        cooldownMs = MODEX_SOUND_PREVIEW_COOLDOWN_MS,
        ignoreRingerMode = false,
    )

    private fun play(
        customFile: File?,
        fallbackResId: Int,
        volume: Float,
        cooldownMs: Long,
        ignoreRingerMode: Boolean = false,
    ) {
        val allowed = synchronized(lock) {
            val now = runCatching { SystemClock.elapsedRealtime() }.getOrDefault(System.currentTimeMillis())
            if (lastPlayedAtMs > 0L && now - lastPlayedAtMs in 0L until cooldownMs) {
                false
            } else {
                lastPlayedAtMs = now
                true
            }
        }
        if (!allowed) return
        val runPlay = {
            runCatching {
                val audio = context.getSystemService(AudioManager::class.java)
                if (!ignoreRingerMode && audio != null && audio.ringerMode != AudioManager.RINGER_MODE_NORMAL) {
                    return@runCatching
                }
                val attrs = AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_NOTIFICATION)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
                    .build()
                val validCustom = customFile?.takeIf { it.isFile && it.canRead() && it.length() in 1..MAX_CUSTOM_SOUND_BYTES }
                val player = if (validCustom != null) {
                    runCatching {
                        createPlayer(attrs, volume) { setDataSource(validCustom.absolutePath) }
                    }.getOrNull()
                } else {
                    null
                } ?: createPlayer(attrs, volume) {
                    val uri = "android.resource://${context.packageName}/$fallbackResId".toUri()
                    setDataSource(context, uri)
                }

                val stopRunnable = Runnable { releaseIfCurrent(player) }
                synchronized(lock) {
                    activeStopRunnable?.let { runCatching { mainHandler.removeCallbacks(it) } }
                    val prev = activePlayer
                    activePlayer = player
                    activeStopRunnable = stopRunnable
                    runCatching { prev?.release() }
                }
                player.start()
                if (validCustom != null) {
                    runCatching { mainHandler.postDelayed(stopRunnable, MAX_CUSTOM_SOUND_PLAYBACK_MS) }
                }
            }
        }
        if (runCatching { Looper.myLooper() == Looper.getMainLooper() }.getOrDefault(false)) {
            runPlay()
        } else {
            runCatching { mainHandler.post { runPlay() } }
        }
    }

    private fun createPlayer(
        attrs: AudioAttributes,
        volume: Float,
        configureSource: MediaPlayer.() -> Unit,
    ): MediaPlayer = MediaPlayer().apply {
        setAudioAttributes(attrs)
        configureSource()
        setVolume(volume, volume)
        setOnCompletionListener { mp -> releaseIfCurrent(mp) }
        setOnErrorListener { mp, _, _ ->
            releaseIfCurrent(mp)
            true
        }
        prepare()
    }

    private fun releaseIfCurrent(mp: MediaPlayer) {
        val stopToCancel = synchronized(lock) {
            if (activePlayer === mp) {
                activePlayer = null
                val r = activeStopRunnable
                activeStopRunnable = null
                r
            } else {
                null
            }
        }
        stopToCancel?.let { runCatching { mainHandler.removeCallbacks(it) } }
        runCatching {
            if (mp.isPlaying) mp.stop()
        }
        runCatching { mp.release() }
    }
}
