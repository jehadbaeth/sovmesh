package io.github.jehadbaeth.sovmesh

import android.annotation.SuppressLint
import android.app.PendingIntent
import android.content.Intent
import android.net.VpnService
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService

/** The switch among the quick settings, next to Wi-Fi and the torch. */
class MeshTile : TileService() {
    override fun onStartListening() = show(Engine.service != null)

    private fun show(on: Boolean) {
        val t = qsTile ?: return
        t.state = if (on) Tile.STATE_ACTIVE else Tile.STATE_INACTIVE
        t.updateTile()
    }

    override fun onClick() = if (isLocked) unlockAndRun { press() } else press() // not for somebody who has found the phone

    @SuppressLint("StartActivityAndCollapseDeprecated")
    private fun press() {
        if (Engine.service != null) {
            MeshService.stop(this)
            show(false)
        } else if (Engine.get(this).address().isNotEmpty() && VpnService.prepare(this) == null) {
            MeshService.start(this)
            show(true)
        } else { // not set up yet, the app explains it
            val open = Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            if (Build.VERSION.SDK_INT >= 34) startActivityAndCollapse(PendingIntent.getActivity(this, 0, open, PendingIntent.FLAG_IMMUTABLE))
            else @Suppress("DEPRECATION") startActivityAndCollapse(open)
        }
    }
}
