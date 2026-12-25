package io.github.jehadbaeth.homemesh

import org.json.JSONObject

data class Device(
    val name: String,
    val address: String,
    val state: String,
    val hub: Boolean = false,
    val host: String = "",
    val os: String = "",
    val kind: String = "",
    val version: String = "",
    val waiting: Long = 0,
    val lastSeen: Long = 0,
    val sent: Long = 0,
    val received: Long = 0,
    val dns: String = "",
    val admin: Boolean = false,
) {
    val reachable get() = state == "online" || state == "direct" || state == "through the hub"

    /** The name the device gives itself says more than the one from the invitation. */
    val title get() = host.ifEmpty { name }
}

data class Status(
    val role: String,
    val off: Boolean,
    val mayChange: Boolean,
    val address: String,
    val homeOk: Boolean,
    val me: Device,
    val name: String,
    val admin: Boolean,
    val pinSet: Boolean,
    val stun: String,
    val devices: List<Device>,
) {
    val running get() = role != "none"
    val isHub get() = role == "hub"
}

data class Pong(val ms: Float?, val direct: Boolean)

private fun device(d: JSONObject) = Device(
    d.optString("name"), d.optString("address"), d.optString("state"), d.optBoolean("hub"), d.optString("host"), d.optString("os"),
    d.optString("kind"), d.optString("version"), d.optLong("waiting"), d.optLong("last_seen"), d.optLong("sent"), d.optLong("received"),
    d.optString("dns"), d.optBoolean("admin"),
)

fun parseStatus(json: String): Status {
    val j = JSONObject(json)
    val list = j.optJSONArray("devices")
    val all = (0 until (list?.length() ?: 0)).map { device(list!!.getJSONObject(it)) }
        .sortedWith(compareBy({ !it.reachable }, { it.title.lowercase() }))
    return Status(
        role = j.optString("role"),
        off = j.optBoolean("off"),
        mayChange = j.optBoolean("may_change"),
        address = j.optString("address"),
        homeOk = j.optBoolean("hub_ok"),
        me = device(j.optJSONObject("me") ?: JSONObject()),
        name = j.optString("name"),
        admin = j.optBoolean("admin"),
        pinSet = j.optBoolean("pin_set"),
        stun = j.optString("stun"),
        devices = listOfNotNull(j.optJSONObject("hub")?.let { device(it) }) + all,
    )
}

fun parsePong(json: String): Pong = JSONObject(json).let { Pong(it.getDouble("ms").toFloat(), it.getBoolean("direct")) }
