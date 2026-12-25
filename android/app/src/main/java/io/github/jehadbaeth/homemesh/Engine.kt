package io.github.jehadbaeth.homemesh

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import mobile.Mesh
import mobile.Mobile
import mobile.Phone
import org.json.JSONObject

data class Device(val name: String, val address: String, val state: String)
data class Status(val running: Boolean, val address: String, val homeOk: Boolean, val devices: List<Device>)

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
            override fun openTun(address: String, prefix: Long, mtu: Long): Long =
                (service?.open(address, prefix.toInt(), mtu.toInt()) ?: -1).toLong()
            override fun protect(fd: Long): Boolean = service?.protect(fd.toInt()) ?: false
            override fun addresses(): String = addresses(app)
        }).also { mesh = it }
    }

    fun status(context: Context): Status {
        val m = get(context)
        val j = JSONObject(m.status())
        val list = j.optJSONArray("devices")
        return Status(
            running = j.optString("role") == "device",
            address = m.address(),
            homeOk = j.optBoolean("hub_ok"),
            devices = (0 until (list?.length() ?: 0)).map {
                val d = list!!.getJSONObject(it)
                Device(d.getString("name"), d.getString("address"), d.getString("state"))
            },
        )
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

    fun addresses(context: Context): String {
        val cm = context.getSystemService(ConnectivityManager::class.java)
        return best(context)?.let { cm.getLinkProperties(it) }?.linkAddresses
            ?.mapNotNull { it.address.hostAddress?.substringBefore('%') }?.joinToString(" ") ?: ""
    }
}
