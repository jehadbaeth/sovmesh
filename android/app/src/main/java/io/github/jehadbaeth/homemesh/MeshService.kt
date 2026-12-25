package io.github.jehadbaeth.homemesh

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.VpnService
import android.os.Build
import android.system.OsConstants
import java.util.concurrent.Executors

class MeshService : VpnService() {
    // One thread, so start, stop and network changes never overlap.
    private val worker = Executors.newSingleThreadExecutor()
    private var way = ""

    private val network = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(n: Network) = check()
        override fun onLost(n: Network) = check()
        override fun onLinkPropertiesChanged(n: Network, p: LinkProperties) = check()
        override fun onCapabilitiesChanged(n: Network, c: NetworkCapabilities) = check()
    }

    /** Tells the engine when the phone uses another network or has other addresses. */
    private fun check() = worker.execute {
        val now = "${Engine.best(this) ?: return@execute} ${Engine.addresses(this)}"
        if (now != way) {
            val first = way.isEmpty()
            way = now
            if (!first) Engine.get(this).networkChanged()
        }
    }

    override fun onCreate() {
        super.onCreate()
        Engine.service = this
        val request = NetworkRequest.Builder().addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN).build()
        getSystemService(ConnectivityManager::class.java).registerNetworkCallback(request, network)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == STOP) {
            shutDown()
            return START_NOT_STICKY
        }
        val note = notification()
        if (Build.VERSION.SDK_INT >= 34) startForeground(1, note, ServiceInfo.FOREGROUND_SERVICE_TYPE_SYSTEM_EXEMPTED)
        else startForeground(1, note)
        worker.execute {
            try {
                Engine.lastError = null
                Engine.get(this).start()
            } catch (e: Exception) {
                Engine.lastError = e.message
                stopSelf()
            }
        }
        return START_STICKY
    }

    fun open(address: String, prefix: Int, mtu: Int, dns: String): Int {
        val b = Builder().setSession(getString(R.string.app_name)).addAddress(address, prefix)
            .addRoute(address.substringBeforeLast('.') + ".0", prefix).setMtu(mtu)
            // Without this Android blocks all IPv6 traffic of the phone.
            .allowFamily(OsConstants.AF_INET6)
            .setConfigureIntent(screen())
        if (Build.VERSION.SDK_INT >= 29) b.setMetered(false)
        // From here on the phone asks us for all names, see dns.go in the engine.
        if (!Engine.fixedDns(this) && Engine.servers(this).isNotEmpty()) b.addDnsServer(dns).addRoute(dns, 32).addSearchDomain("mesh")
        return b.establish()?.detachFd() ?: -1
    }

    private fun screen() = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)

    private fun notification(): Notification {
        val m = getSystemService(NotificationManager::class.java)
        m.createNotificationChannel(NotificationChannel("mesh", getString(R.string.notification_channel), NotificationManager.IMPORTANCE_LOW))
        return Notification.Builder(this, "mesh").setSmallIcon(R.drawable.ic_mesh).setContentTitle(getString(R.string.app_name))
            .setContentText(getString(R.string.on_text)).setContentIntent(screen()).setOngoing(true).build()
    }

    private fun shutDown() {
        worker.execute { Engine.get(this).stop() }
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    /** Another VPN app took over, or the permission was withdrawn. */
    override fun onRevoke() = shutDown()

    override fun onDestroy() {
        getSystemService(ConnectivityManager::class.java).unregisterNetworkCallback(network)
        worker.execute { Engine.get(this).stop(); if (Engine.service === this) Engine.service = null }
        worker.shutdown()
        super.onDestroy()
    }

    companion object {
        private const val STOP = "stop"
        fun start(c: Context) { c.startForegroundService(Intent(c, MeshService::class.java)) }
        fun stop(c: Context) { c.startService(Intent(c, MeshService::class.java).setAction(STOP)) }
    }
}
