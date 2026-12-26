package dev.modex

import android.content.Context
import android.media.AudioAttributes
import android.media.AudioManager
import android.media.MediaPlayer
import android.net.Uri
import android.os.Handler
import android.os.Looper
import android.os.SystemClock

internal const val MODEX_SOUND_COOLDOWN_MS = 400L

internal class ModexSoundPlayer(private val context: Context) {
    private val mainHandler by lazy { Handler(Looper.getMainLooper()) }
    private val lock = Any()
    private var lastPlayedAtMs: Long = 0L
    private var activePlayer: MediaPlayer? = null

    fun playNotify() = playResource(R.raw.modex_notify)

    fun playInChatChime() = playResource(R.raw.modex_chime)

    private fun playResource(rawResId: Int) {
        val allowed = synchronized(lock) {
            val now = runCatching { SystemClock.elapsedRealtime() }.getOrDefault(System.currentTimeMillis())
            if (lastPlayedAtMs > 0L && now - lastPlayedAtMs in 0L until MODEX_SOUND_COOLDOWN_MS) {
                false
            } else {
                lastPlayedAtMs = now
                true
            }
        }
        if (!allowed) return
        val play = {
            runCatching {
                val audio = context.getSystemService(AudioManager::class.java)
                if (audio != null && audio.ringerMode != AudioManager.RINGER_MODE_NORMAL) {
                    return@runCatching
                }
                val uri = Uri.parse("android.resource://${context.packageName}/$rawResId")
                val attrs = AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_NOTIFICATION)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
                    .build()
                val player = MediaPlayer().apply {
                    setAudioAttributes(attrs)
                    setDataSource(context, uri)
                    setOnCompletionListener { mp -> releaseIfCurrent(mp) }
                    setOnErrorListener { mp, _, _ ->
                        releaseIfCurrent(mp)
                        true
                    }
                    prepare()
                    start()
                }
                synchronized(lock) {
                    val prev = activePlayer
                    activePlayer = player
                    runCatching { prev?.release() }
                }
            }
        }
        if (runCatching { Looper.myLooper() == Looper.getMainLooper() }.getOrDefault(false)) {
            play()
        } else {
            runCatching { mainHandler.post { play() } }
        }
    }

    private fun releaseIfCurrent(mp: MediaPlayer) {
        synchronized(lock) {
            if (activePlayer === mp) activePlayer = null
        }
        runCatching { mp.release() }
    }
}
