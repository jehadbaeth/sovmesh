package io.github.jehadbaeth.sovmesh

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.os.Build
import android.provider.Settings
import java.net.Inet6Address
import mobile.Mesh
import mobile.Mobile
import mobile.Phone

/** The one engine of this app. The screen and the service share it. */
object Engine {
    @Volatile var service: MeshService? = null
    @Volatile var lastError: String? = null
    private var mesh: Mesh? = null

    @Synchronized
    fun get(context: Context): Mesh = mesh ?: run {
        val app = context.applicationContext
        val dir = app.noBackupFilesDir.resolve("mesh").apply { mkdirs() }
        Mobile.new_(dir.path, object : Phone {
            override fun openTun(address: String, prefix: Long, mtu: Long, dns: String, routes: String): Long =
                (service?.open(address, prefix.toInt(), mtu.toInt(), dns, routes.split(" ").filter { it.isNotEmpty() }) ?: -1).toLong()
            override fun reopen() { service?.reopen() }
            override fun got() = Files.take(app)
            override fun protect(fd: Long): Boolean = service?.protect(fd.toInt()) ?: false
            override fun addresses(): String = addresses(app)
            override fun servers(): String = servers(app)
            override fun name(): String = Settings.Global.getString(app.contentResolver, Settings.Global.DEVICE_NAME) ?: Build.MODEL
            override fun system(): String = (if (isTv(app)) "Android TV " else "Android ") + Build.VERSION.RELEASE
        }).also { m ->
            mesh = m
            // The app then ends as usual, but the log tells why.
            val before = Thread.getDefaultUncaughtExceptionHandler()
            Thread.setDefaultUncaughtExceptionHandler { t, e ->
                runCatching { m.note("crash", "${t.name}: ${e.stackTraceToString().take(4000)}") }
                runCatching { MeshWidget.show(app, false) }
                before?.uncaughtException(t, e)
            }
            m.note("android", "the app starts, ${Build.MANUFACTURER} ${Build.MODEL}, Android ${Build.VERSION.RELEASE}, level ${Build.VERSION.SDK_INT}")
        }
    }

    /** The commands of the engine, the same as on a computer. */
    fun api(context: Context): Api = context.applicationContext.let { app ->
        object : Api {
            override fun ask(method: String, path: String, body: String, pin: String): String = get(app).ask(method, path, body, pin)
        }
    }

    fun status(context: Context): Status {
        val m = get(context)
        return parseStatus(m.status()).copy(address = m.address())
    }

    /** The network that carries the phone's traffic below any VPN. */
    fun best(context: Context): Network? {
        val cm = context.getSystemService(ConnectivityManager::class.java)
        @Suppress("DEPRECATION")
        return cm.allNetworks.mapNotNull { n -> cm.getNetworkCapabilities(n)?.let { n to it } }
            .filter { (_, c) ->
                c.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET) && c.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
            }
            .maxByOrNull { (_, c) ->
                (if (c.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)) 10 else 0) + when {
                    c.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) -> 3
                    c.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> 2
                    else -> 1
                }
            }?.first
    }

    /** A person has chosen one fixed private DNS server. Android would then not ask ours. */
    fun fixedDns(context: Context): Boolean {
        if (Build.VERSION.SDK_INT < 28) return false
        val cm = context.getSystemService(ConnectivityManager::class.java)
        return best(context)?.let { cm.getLinkProperties(it) }?.privateDnsServerName != null
    }

    fun servers(context: Context): String {
        val cm = context.getSystemService(ConnectivityManager::class.java)
        return best(context)?.let { cm.getLinkProperties(it) }?.dnsServers?.mapNotNull { a ->
            val ip = a.hostAddress?.substringBefore('%')
            if (a is Inet6Address && a.isLinkLocalAddress) "$ip%${a.scopeId}" else ip
        }?.joinToString(" ") ?: ""
    }

    fun addresses(context: Context): String {
        val cm = context.getSystemService(ConnectivityManager::class.java)
        return best(context)?.let { cm.getLinkProperties(it) }?.linkAddresses
            ?.mapNotNull { it.address.hostAddress?.substringBefore('%') }?.joinToString(" ") ?: ""
    }
}
