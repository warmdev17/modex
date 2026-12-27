package dev.modex

import android.annotation.SuppressLint
import android.app.PendingIntent
import android.content.Intent
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService

class ModexQuickTileService : TileService() {
    override fun onStartListening() {
        super.onStartListening()
        val tile = qsTile ?: return
        val app = application as? ModexApplication
        val sessionEntries = app?.sessions?.entries.orEmpty()
        val connectedEntry = sessionEntries.firstOrNull { it.value.connected }
        val anyRunning = sessionEntries.any { it.value.connected && (it.value.runningThreads.isNotEmpty() || it.value.busy) }
        val anyConnected = connectedEntry != null
        val lang = ModexI18n.current()

        tile.state = if (anyConnected) Tile.STATE_ACTIVE else Tile.STATE_INACTIVE
        tile.label = "Modex"
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            tile.subtitle = when {
                anyRunning -> trNow("Running", "Đang chạy", lang)
                connectedEntry != null -> {
                    val (profileId, vm) = connectedEntry
                    val conn = vm.savedConnection
                    val connectedLabel = trNow("Connected", "Đã kết nối", lang)
                    app?.connections
                        ?.hostDisplayName(profileId, conn?.relayHostId.orEmpty(), conn?.host.orEmpty())
                        ?.ifBlank { connectedLabel }
                        ?: connectedLabel
                }
                else -> trNow("Open", "Mở", lang)
            }
        }
        tile.updateTile()
    }

    override fun onClick() {
        super.onClick()
        val launchIntent = Intent(this, MainActivity::class.java).apply {
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            val pendingIntent = PendingIntent.getActivity(
                this,
                0,
                launchIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            startActivityAndCollapse(pendingIntent)
        } else {
            startActivityAndCollapseLegacy(launchIntent)
        }
    }

    @Suppress("DEPRECATION")
    @SuppressLint("StartActivityAndCollapseDeprecated")
    private fun startActivityAndCollapseLegacy(launchIntent: Intent) {
        startActivityAndCollapse(launchIntent)
    }
}
