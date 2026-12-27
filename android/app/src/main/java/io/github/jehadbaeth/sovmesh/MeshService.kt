package io.github.jehadbaeth.sovmesh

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
import android.os.Handler
import android.os.Looper
import android.system.OsConstants
import java.util.concurrent.Executors

class MeshService : VpnService() {
    // One thread, so start, stop and network changes never overlap.
    private val worker = Executors.newSingleThreadExecutor()
    private var way = ""
    @Volatile private var opened = false
    @Volatile private var names = false // the phone asks us for names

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
        // The mesh was switched on before the phone had a network.
        if (opened && !names && usesNames()) reopen()
    }

    override fun onCreate() {
        super.onCreate()
        Engine.service = this
        MeshWidget.show(this, true)
        val request = NetworkRequest.Builder().addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN).build()
        getSystemService(ConnectivityManager::class.java).registerNetworkCallback(request, network)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == STOP) {
            wanted(this, false)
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
                Files.take(this)
                main.removeCallbacks(look)
                main.postDelayed(look, 5_000)
            } catch (e: Exception) {
                Engine.get(this).note("android", "the start has failed: $e")
                Engine.lastError = e.message
                stopSelf()
            }
        }
        return START_STICKY
    }

    private val main = Handler(Looper.getMainLooper())
    private val watch = Watch()

    /** Looks for devices that have gone. It does not wake a sleeping phone, the notice then comes later. */
    private val look = object : Runnable {
        override fun run() {
            main.postDelayed(this, 60_000)
            val chosen = watched(this@MeshService)
            if (chosen.isEmpty()) return
            worker.execute {
                for ((d, here) in watch.look(Engine.status(this@MeshService), chosen, System.currentTimeMillis() / 1000))
                    Notices.show(this@MeshService, "gone", t("Devices going offline"), d.address.hashCode(), d.title, if (here) t("It is back.") else t("It is not reachable any more."))
            }
        }
    }

    /** The routes belong to the interface, so new ones need a new interface. */
    fun reopen() = worker.execute {
        val m = Engine.get(this)
        m.note("android", "starting again for other routes")
        m.stop()
        opened = false
        try {
            m.start()
        } catch (e: Exception) {
            m.note("android", "that has failed: $e")
            Engine.lastError = e.message
            stopSelf()
        }
    }

    private fun usesNames() = !Engine.fixedDns(this) && Engine.servers(this).isNotEmpty()

    fun open(address: String, prefix: Int, mtu: Int, dns: String, routes: List<String>): Int {
        val b = Builder().setSession("sovmesh").addAddress(address, prefix)
            .addRoute(address.substringBeforeLast('.') + ".0", prefix).setMtu(mtu)
            .setConfigureIntent(screen())
        val internet = "0.0.0.0/0" in routes
        // This app itself never uses the interface, the engine has a stack of its
        // own. If it were part of the VPN, Android could throw away the answers from
        // home: after an update of the app it takes us for an ordinary app, which may
        // receive only through the VPN.
        b.addDisallowedApplication(packageName)
        val outside = Outside.chosen(this).filter { app -> runCatching { b.addDisallowedApplication(app) }.isSuccess } // others are not installed any more
        // Android blocks all IPv6 traffic of the phone without this. That is right
        // only while the internet goes through home, or IPv6 would go past it.
        if (!internet) b.allowFamily(OsConstants.AF_INET6)
        for (r in routes) b.addRoute(r.substringBefore('/'), r.substringAfter('/').toInt())
        if (Build.VERSION.SDK_INT >= 29) b.setMetered(false)
        // From here on the phone asks us for all names, see dns.go in the engine.
        // With the internet through home always, or the questions would go to the Wi-Fi.
        names = internet || usesNames()
        if (names) b.addDnsServer(dns).addRoute(dns, 32).addSearchDomain("mesh")
        val fd = b.establish()?.detachFd() ?: -1
        opened = fd >= 0
        Engine.get(this).note("android", "interface $address, routes $routes, ${outside.size} apps outside, fd $fd")
        return fd
    }

    private fun screen() = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)

    private fun notification(): Notification {
        val m = getSystemService(NotificationManager::class.java)
        m.createNotificationChannel(NotificationChannel("mesh", t("Connection"), NotificationManager.IMPORTANCE_LOW))
        return Notification.Builder(this, "mesh").setSmallIcon(R.drawable.ic_mesh).setContentTitle("sovmesh")
            .setContentText(t("You can reach your devices.")).setContentIntent(screen()).setOngoing(true).build()
    }

    /** The notice again, in another language. */
    fun repeatNotice() = getSystemService(NotificationManager::class.java).notify(1, notification())

    private fun shutDown() {
        worker.execute { opened = false; Engine.get(this).stop() }
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    /** Another VPN app took over, or the permission was withdrawn. */
    override fun onRevoke() = shutDown()

    override fun onDestroy() {
        main.removeCallbacks(look)
        getSystemService(ConnectivityManager::class.java).unregisterNetworkCallback(network)
        worker.execute { Engine.get(this).stop(); if (Engine.service === this) { Engine.service = null; MeshWidget.show(this, false) } }
        worker.shutdown()
        super.onDestroy()
    }

    companion object {
        private const val STOP = "stop"
        private fun store(c: Context) = c.getSharedPreferences("watch", Context.MODE_PRIVATE)
        fun watched(c: Context): Set<String> = store(c).getStringSet("devices", setOf()).orEmpty().toSet()
        fun watch(c: Context, address: String, on: Boolean) {
            store(c).edit().putStringSet("devices", watched(c).let { if (on) it + address else it - address }).apply()
        }
        /** Whether it was on when the device was switched off, see Boot. */
        fun wanted(c: Context) = store(c).getBoolean("on", false)
        private fun wanted(c: Context, on: Boolean) = store(c).edit().putBoolean("on", on).apply()
        fun start(c: Context) { wanted(c, true); c.startForegroundService(Intent(c, MeshService::class.java)) }
        fun stop(c: Context) { c.startService(Intent(c, MeshService::class.java).setAction(STOP)) }
    }
}
