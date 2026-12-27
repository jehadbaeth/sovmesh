package io.github.jehadbaeth.sovmesh

import org.json.JSONArray
import org.json.JSONObject

/** A web page on one of the devices. */
data class Shortcut(val name: String, val port: Int, val secure: Boolean, val icon: String = "") {
    fun url(address: String) = (if (secure) "https" else "http") + "://$address:$port"
}

fun parseShortcuts(json: String): List<Shortcut> = JSONArray(json).let { a ->
    (0 until a.length()).map { a.getJSONObject(it) }.map { Shortcut(it.getString("name"), it.getInt("port"), it.getBoolean("secure")) }
}

/** What the page shows for one service. [up] is null when nobody can say. */
data class Item(
    val key: String, val address: String, val page: Shortcut, val name: String, val device: String,
    val favourite: Boolean, val hidden: Boolean, val own: Boolean, val up: Boolean?,
    /** It is on this very computer, and its firewall keeps the others out. */
    val closed: Boolean = false,
) {
    val url get() = page.url(address)
}

/**
 * What a person made of the services: the favourites in their order, other names,
 * hidden ones, and pages added by hand. A key is an address with a port.
 */
data class Shelf(
    val favourites: List<String> = listOf(),
    val names: Map<String, String> = mapOf(),
    val hidden: Set<String> = setOf(),
    val own: Map<String, Shortcut> = mapOf(),
    /** How a favourite looked last, for the time when it does not answer. */
    val seen: Map<String, Shortcut> = mapOf(),
) {
    fun star(i: Item, on: Boolean) = if (on) copy(favourites = favourites - i.key + i.key, hidden = hidden - i.key, seen = seen + (i.key to i.page))
    else copy(favourites = favourites - i.key, seen = seen - i.key)

    fun rename(key: String, name: String) = copy(names = if (name.isBlank()) names - key else names + (key to name.trim()))
    fun hide(key: String, on: Boolean) = if (on) copy(hidden = hidden + key, favourites = favourites - key, seen = seen - key) else copy(hidden = hidden - key)
    fun add(address: String, page: Shortcut) = key(address, page.port).let { copy(own = own + (it to page), favourites = favourites - it + it, hidden = hidden - it, seen = seen - it) }
    fun forget(key: String) = Shelf(favourites - key, names - key, hidden - key, own - key, seen - key)

    /** Puts a favourite where another one is. The others make room. */
    fun move(key: String, to: String): Shelf {
        val at = favourites.indexOf(to)
        return if (key == to || at < 0 || key !in favourites) this else copy(favourites = (favourites - key).toMutableList().apply { add(at, key) })
    }

    /** Favourites first and in their order, then the others by name, those of the home first. */
    fun items(s: Status): List<Item> {
        val pages = s.services.associateBy { key(it.address, it.page.port) }
        val found = pages.mapValues { it.value.page }
        val telling = s.services.map { it.address }.toSet()
        val hub = if (s.isHub) s.address else s.devices.firstOrNull { it.hub }?.address
        val all = (favourites + found.keys + own.keys).distinct().mapNotNull { k ->
            val page = own[k]?.copy(icon = found[k]?.icon.orEmpty()) ?: found[k] ?: seen[k] ?: return@mapNotNull null
            val address = k.substringBeforeLast(":")
            val d = s.devices.firstOrNull { it.address == address } ?: if (address == s.address) s.me else null
            val up = when {
                !s.running || s.starting -> null
                d == null || address != s.address && !d.reachable -> false
                k in found -> true
                // One added by hand may be no page that its computer can see.
                k !in own && address in telling -> false
                else -> null
            }
            Item(k, address, page, names[k] ?: page.name, d?.title?.ifEmpty { null } ?: d?.name.orEmpty(), k in favourites, k in hidden, k in own, up, pages[k]?.closed == true)
        }
        val (first, rest) = all.partition { it.favourite }
        return first + rest.sortedWith(compareBy({ it.address != hub }, { it.address == s.address }, { it.device.lowercase() }, { it.address }, { it.name.lowercase() }))
    }

    /** The favourites as they look today, or this same shelf. */
    fun refreshed(s: Status): Shelf {
        val now = items(s).filter { it.favourite && !it.own && it.up == true }.associate { it.key to it.page }
        return if (now.all { (k, p) -> seen[k] == p }) this else copy(seen = seen + now)
    }

    fun json(): String = JSONObject()
        .put("favourites", JSONArray(favourites)).put("names", JSONObject(names)).put("hidden", JSONArray(hidden.toList()))
        .put("own", pages(own)).put("seen", pages(seen)).toString()

    companion object {
        fun key(address: String, port: Int) = "$address:$port"

        private fun pages(all: Map<String, Shortcut>) = JSONObject().also { j ->
            for ((k, p) in all) j.put(k, JSONObject().put("name", p.name).put("port", p.port).put("secure", p.secure).put("icon", p.icon))
        }

        private fun pages(j: JSONObject?): Map<String, Shortcut> = j?.keys()?.asSequence().orEmpty().associateWith { k ->
            j!!.getJSONObject(k).let { Shortcut(it.getString("name"), it.getInt("port"), it.optBoolean("secure"), it.optString("icon")) }
        }

        private fun words(a: JSONArray?) = (0 until (a?.length() ?: 0)).map { a!!.getString(it) }

        /** [old] holds the shortcuts of versions before 0.12, by address. They become favourites. */
        fun load(json: String?, old: () -> Map<String, String>): Shelf {
            if (json != null) try {
                val j = JSONObject(json)
                val names = j.optJSONObject("names")
                return Shelf(words(j.optJSONArray("favourites")), names?.keys()?.asSequence().orEmpty().associateWith { names!!.getString(it) }, words(j.optJSONArray("hidden")).toSet(), pages(j.optJSONObject("own")), pages(j.optJSONObject("seen")))
            } catch (e: org.json.JSONException) { return Shelf() }
            var s = Shelf()
            for ((address, list) in old()) for (p in runCatching { parseShortcuts(list) }.getOrDefault(listOf())) s = s.add(address, p)
            return s
        }
    }
}

/** What fits to the words that a person types, the best first. */
fun List<Item>.search(text: String): List<Item> {
    val words = text.trim().lowercase().split(" ").filter { it.isNotEmpty() }
    if (words.isEmpty()) return filter { !it.hidden }
    return filter { i -> words.all { w -> i.name.lowercase().contains(w) || i.page.name.lowercase().contains(w) || i.page.port.toString().startsWith(w) || i.device.lowercase().contains(w) } }
        .sortedBy { i -> if (i.name.lowercase().startsWith(words[0])) 0 else 1 }
}
