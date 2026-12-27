package io.github.jehadbaeth.sovmesh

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
    /** What it may reach, empty for everything. See Access. */
    val access: String = "",
    val ends: Long = 0,
    /** It is off and can be woken. */
    val wakes: Boolean = false,
    /** It can receive files now. */
    val files: Boolean = false,
    val quantum: Boolean = false,
    /** Last handshake of the session in use, Unix seconds. */
    val handshake: Long = 0,
    /** Its public key. */
    val key: String = "",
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
    val starting: Boolean = false,
    val problem: String = "",
    val limited: Boolean = false,
    val ends: Long = 0,
    /** What the hub can do. An older one cannot do everything. */
    val can: Set<String> = setOf(),
    val offers: Set<String> = setOf(),
    val uses: Set<String> = setOf(),
    val useError: String = "",
    val mayPause: Boolean = false,
    /** Until then, in seconds since 1970, the internet does not go through home. */
    val paused: Long = 0,
    val services: List<Found> = listOf(),
    /** This computer tells the others about its pages. */
    val shows: Boolean = false,
    val newer: String = "",
    val filesNr: Long = 0,
    val key: String = "",
    val updates: Updates = Updates(),
) {
    val running get() = role != "none"
    val isHub get() = role == "hub"
}

/** A web page that a computer has found on itself. [closed]: the others do not get through to it. */
data class Found(val address: String, val page: Shortcut, val closed: Boolean = false)

/** What the engine knows about new versions, see engine/update.go. [mode] is empty if it is older than that. */
data class Updates(val mode: String = "", val version: String = "", val checked: Long = 0, val error: String = "", val can: Boolean = false, val step: String = "", val done: Int = 0, val failed: String = "", val why: String = "")

/** Whether version [a] is newer than [b]. */
fun newer(a: String, b: String): Boolean {
    fun parts(s: String): List<Int>? = s.split(".").map { it.toIntOrNull() ?: return null }.takeIf { it.size == 3 }
    val x = parts(a) ?: return false
    val y = parts(b) ?: return false
    return x.zip(y).firstOrNull { (p, q) -> p != q }?.let { (p, q) -> p > q } ?: false
}

data class Pong(val ms: Float?, val direct: Boolean)

private fun device(d: JSONObject) = Device(
    d.optString("name"), d.optString("address"), d.optString("state"), d.optBoolean("hub"), d.optString("host"), d.optString("os"),
    d.optString("kind"), d.optString("version"), d.optLong("waiting"), d.optLong("last_seen"), d.optLong("sent"), d.optLong("received"),
    d.optString("dns"), d.optBoolean("admin"), d.optString("access"), d.optLong("ends"), d.optBoolean("wakes"), d.optBoolean("files"), d.optBoolean("quantum"),
    d.optLong("handshake"), d.optString("key"),
)

/** The names of those that are true. */
private fun flags(j: JSONObject?): Set<String> = listOf("internet", "home").filter { j?.optBoolean(it) == true }.toSet()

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
        starting = j.optBoolean("starting"),
        problem = j.optString("problem"),
        limited = j.optBoolean("limited"),
        ends = j.optLong("ends"),
        can = j.optJSONArray("can")?.let { a -> (0 until a.length()).map { a.getString(it) }.toSet() } ?: setOf(),
        offers = flags(j.optJSONObject("offers")),
        uses = flags(j.optJSONObject("use")),
        useError = j.optString("use_error"),
        mayPause = j.optBoolean("may_pause"),
        paused = j.optLong("paused"),
        services = j.optJSONArray("services")?.let { a -> (0 until a.length()).map { a.getJSONObject(it) }.map { Found(it.optString("address"), Shortcut(it.getString("name"), it.getInt("port"), it.optBoolean("tls"), it.optString("icon")), it.optBoolean("closed")) } } ?: listOf(),
        shows = j.optBoolean("shows"),
        newer = j.optString("newer"),
        filesNr = j.optLong("files_nr"),
        key = j.optString("key"),
        updates = j.optJSONObject("updates")?.let { Updates(it.optString("mode"), it.optString("version"), it.optLong("checked"), it.optString("error"), it.optBoolean("can"), it.optString("step"), it.optInt("done"), it.optString("failed"), it.optString("why")) } ?: Updates(),
    )
}

fun parsePong(json: String): Pong = JSONObject(json).let { Pong(it.getDouble("ms").toFloat(), it.getBoolean("direct")) }
