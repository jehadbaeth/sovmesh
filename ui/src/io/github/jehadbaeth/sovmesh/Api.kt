package io.github.jehadbaeth.sovmesh

import java.net.URLEncoder
import org.json.JSONArray
import org.json.JSONObject

/**
 * The engine, the same for both apps: on the computer it is the background
 * service, on the phone it is a part of the app. All calls block, and an
 * exception tells a person what went wrong.
 */
interface Api {
    fun ask(method: String, path: String, body: String = "", pin: String = ""): String
}

fun enc(s: String) = URLEncoder.encode(s, "UTF-8")

fun Api.status(): Status = parseStatus(ask("GET", "/status"))
fun Api.ping(to: String): Pong = try { parsePong(ask("GET", "/ping?to=" + enc(to))) } catch (e: Exception) { Pong(null, false) }

/** Returns the code. A guest gets its [access] before anyone sees the code. */
fun Api.add(name: String, pin: String = "", access: String = ""): String {
    val code = ask("POST", "/add", name, pin)
    if (access.isNotEmpty() && access != "all") try {
        access(name, access, pin)
    } catch (e: Exception) {
        runCatching { remove(name, pin) } // rather no device than one that may do everything
        throw e
    }
    return code
}
fun Api.remove(name: String, pin: String = "") { ask("POST", "/remove", name, pin) }
fun Api.rename(old: String, name: String, pin: String = "") { ask("POST", "/rename", "$old $name", pin) }
fun Api.access(name: String, rules: String, pin: String = "") { ask("POST", "/access", "$name $rules", pin) }
fun Api.share(what: String, on: Boolean, pin: String = "") { ask("POST", "/share", what + if (on) " on" else " off", pin) }
/** Without [on] it pauses for some minutes. */
fun Api.use(what: String, on: Boolean?) { ask("POST", "/use", what + when (on) { true -> " on"; false -> " off"; null -> " pause" }) }
fun Api.wake(name: String) { ask("POST", "/wake", name) }
/** Whether this computer tells the others about its web pages. */
fun Api.showServices(on: Boolean) { ask("POST", "/services", if (on) "on" else "off") }
/** off, tell or install for new versions in general, check to look now, now to install. */
fun Api.update(what: String) { ask("POST", "/update", what) }
fun Api.askServer(yes: Boolean) { ask("POST", "/stun", if (yes) "" else "none") }
fun Api.setPin(pin: String) { ask("POST", "/pin", pin) }
fun Api.allowManaging(name: String, yes: Boolean) { ask("POST", if (yes) "/admin" else "/noadmin", name) }
fun Api.report(): String = ask("GET", "/report")
fun Api.log(lines: Int = 400): String = ask("GET", "/log?lines=$lines")
fun Api.forget(file: String) { ask("DELETE", "/files/$file") }
fun Api.files(): List<Transfer> = list(ask("GET", "/files")) { parseTransfer(it) }
fun Api.check(): List<Finding> = list(ask("GET", "/check")) { Finding(it.getString("level"), it.getString("title"), it.optString("text"), it.optString("fix")) }

private fun <T> list(json: String, one: (JSONObject) -> T): List<T> =
    if (json.trim() == "null") listOf() else JSONArray(json).let { a -> (0 until a.length()).map { one(a.getJSONObject(it)) } }

/** One result of the network check: good, info or bad. */
data class Finding(val level: String, val title: String, val text: String, val fix: String)

/** One file on its way, or waiting to be taken. */
data class Transfer(val id: String, val name: String, val size: Long, val done: Long, val peer: String, val incoming: Boolean, val state: String, val error: String, val time: Long)

private fun parseTransfer(j: JSONObject) = Transfer(
    j.getString("id"), j.getString("name"), j.getLong("size"), j.getLong("done"), j.optString("peer"), j.optBoolean("in"), j.optString("state"), j.optString("error"), j.optLong("time"),
)

/** The list of files, asked for only when it can have changed. */
class FileBox(private val api: Api) {
    private var nr = -1L
    private var all = listOf<Transfer>()
    fun refresh(now: Long): List<Transfer> {
        if (now != nr || all.any { it.state == "running" }) {
            all = api.files()
            nr = now
        }
        return all
    }
}

/** What a device may reach, in the words of the engine: "all", "none" or "media:8096,80-90 hub internet". */
data class Access(val all: Boolean, val to: Map<String, String> = mapOf(), val ends: Long = 0) {
    override fun toString() = (if (all) "all" else to.entries.joinToString(" ") { (name, ports) -> if (ports.isBlank()) name else name + ":" + ports.replace(" ", "") }.ifEmpty { "none" }) +
        if (ends > 0) " ends=$ends" else ""

    companion object {
        fun of(d: Device): Access = when (d.access) {
            "", "all" -> Access(true, mapOf(), d.ends)
            "none" -> Access(false, mapOf(), d.ends)
            else -> Access(false, d.access.split(" ").filter { it.isNotEmpty() }.associate { it.substringBefore(":") to it.substringAfter(":", "") }, d.ends)
        }
    }
}

/** Sees which of the chosen devices has gone, or is back. Short gaps are normal, for a phone above all. */
class Watch(private val patience: Long = 180) {
    private val gone = mutableMapOf<String, Long>() // since when, or 0 if it was told
    private val seen = mutableSetOf<String>()

    /** Returns pairs of a device and whether it is there. [now] in seconds. */
    fun look(s: Status, chosen: Set<String>, now: Long): List<Pair<Device, Boolean>> {
        // Without the hub we know nothing about the others. The hub itself may be gone.
        if (!s.running) { gone.clear(); return listOf() }
        val out = mutableListOf<Pair<Device, Boolean>>()
        for (d in s.devices) {
            if (d.address !in chosen) { gone.remove(d.address); seen.remove(d.address); continue }
            if (d.reachable) {
                if (gone.remove(d.address) == 0L) out += d to true
                seen += d.address
            } else if ((s.isHub || s.homeOk || d.hub) && d.address in seen) {
                val since = gone.getOrPut(d.address) { now }
                if (since != 0L && now - since >= patience) { gone[d.address] = 0L; out += d to false }
            }
        }
        return out
    }
}
