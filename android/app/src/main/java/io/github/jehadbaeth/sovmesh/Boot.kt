package io.github.jehadbaeth.sovmesh

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.net.VpnService

/**
 * Switches the mesh on again after a restart or an update, if it was on before.
 * After a restart only on a television. Phones have "Always-on VPN" in their
 * settings for this, which many televisions do not.
 */
class Boot : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED && intent.action != Intent.ACTION_MY_PACKAGE_REPLACED) return
        if (!isTv(context) && intent.action == Intent.ACTION_BOOT_COMPLETED || !MeshService.wanted(context) || VpnService.prepare(context) != null) return
        runCatching { MeshService.start(context) }.onFailure { Engine.get(context).note("android", "no start by itself: $it") }
    }
}
