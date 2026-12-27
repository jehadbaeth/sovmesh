package io.github.jehadbaeth.sovmesh

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import java.util.Locale
import kotlinx.coroutines.delay

// What the phone and the computer show in the same way.

val Green = Color(0xFF2E9E6B)
val Amber = Color(0xFFE0A030)

object T {
    const val HOME = "Meeting point"
    const val DIRECT = "Connected directly"
    const val HUB = "Connected through home"
    const val ONLINE = "Connected"
    const val OFFLINE = "Not reachable now"
    const val LATENCY = "Latency"
    const val LATENCY_TEXT = "How long a message takes to this device and back."
}

fun ago(unixSeconds: Long): String {
    val m = (System.currentTimeMillis() / 1000 - unixSeconds) / 60
    fun n(count: Long, what: String) = "$count $what${if (count == 1L) "" else "s"} ago"
    return when {
        m < 1 -> "a moment ago"
        m < 60 -> n(m, "minute")
        m < 48 * 60 -> n(m / 60, "hour")
        else -> n(m / 60 / 24, "day")
    }
}

fun stateText(d: Device): String = when {
    d.state == "direct" -> T.DIRECT
    d.state == "through the hub" -> T.HUB
    d.reachable -> T.ONLINE
    d.waiting > 0 -> "Waiting, its code has not been used yet"
    d.lastSeen > 0 -> "Last seen " + ago(d.lastSeen)
    else -> T.OFFLINE
}

fun size(bytes: Long): String = when {
    bytes < 1000 -> "$bytes B"
    bytes < 1_000_000 -> "%.0f kB".format(bytes / 1e3)
    bytes < 1_000_000_000 -> "%.1f MB".format(bytes / 1e6)
    else -> "%.2f GB".format(bytes / 1e9)
}

@Composable
fun Dot(color: Color) = Box(Modifier.size(12.dp).clip(CircleShape).background(color))

/** One line of the list. The role is set for this device itself. */
@Composable
fun DeviceRow(d: Device, running: Boolean, role: String? = null, selected: Boolean = false, onClick: (() -> Unit)?) {
    val on = running && (role != null || d.reachable)
    Row(
        Modifier.fillMaxWidth()
            .background(if (selected) MaterialTheme.colorScheme.secondaryContainer else Color.Transparent)
            .then(if (onClick != null) Modifier.clickable(onClick = onClick) else Modifier).padding(horizontal = 20.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Dot(if (on) Green else MaterialTheme.colorScheme.outline)
        Column(Modifier.weight(1f).padding(start = 14.dp)) {
            Text(d.title.ifEmpty { T.HOME }, style = MaterialTheme.typography.bodyLarge)
            val what = listOfNotNull(role ?: if (d.hub) T.HOME else null, d.dns.ifEmpty { null }, d.os.ifEmpty { null }).joinToString("  ·  ")
            if (what.isNotEmpty()) Text(what, style = MaterialTheme.typography.bodySmall)
            Text(d.address + if (role != null || !running) "" else "  ·  " + stateText(d), style = MaterialTheme.typography.bodySmall)
        }
        if (onClick != null) Text("›", style = MaterialTheme.typography.titleLarge, color = MaterialTheme.colorScheme.outline)
    }
}

@Composable
fun Fact(label: String, value: String) = Column {
    Text(label, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
    Text(value, style = MaterialTheme.typography.bodyLarge)
}

private const val SHOWN = 60

/** Tenths only matter for small values. */
private fun short(ms: Float) = String.format(Locale.getDefault(), if (ms < 9.95f && ms % 1f != 0f) "%.1f" else "%.0f", ms)

/**
 * Measures once a second, only on request. whileVisible runs its block as long
 * as the screen can be seen. direct: nothing can lie between the two devices.
 */
@Composable
fun LatencyCard(address: String, direct: Boolean, whileVisible: suspend (suspend () -> Unit) -> Unit = { it() }, measure: suspend () -> Pong) {
    var on by rememberSaveable(address) { mutableStateOf(false) }
    val results = remember(address) { mutableStateListOf<Pong>() }
    if (on) LaunchedEffect(address) {
        whileVisible {
            while (true) {
                val start = System.nanoTime()
                results.add(measure())
                if (results.size > SHOWN) results.removeAt(0)
                delay((1000 - (System.nanoTime() - start) / 1_000_000).coerceAtLeast(100))
            }
        }
    }
    LatencyView(results, on, direct) { if (!on) results.clear(); on = !on }
}

@Composable
fun LatencyView(results: List<Pong>, on: Boolean, direct: Boolean, onSwitch: () -> Unit) {
    val small = MaterialTheme.typography.bodySmall
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                val last = results.lastOrNull()
                Column(Modifier.weight(1f)) {
                    Text(T.LATENCY, style = MaterialTheme.typography.titleMedium)
                    Text(
                        if (last == null) T.LATENCY_TEXT else last.ms?.let { short(it) + " ms" } ?: "No answer",
                        style = if (last == null) small else MaterialTheme.typography.headlineMedium,
                    )
                    if (last?.ms != null && !direct) Text(if (last.direct) T.DIRECT else T.HUB, style = small)
                }
                Button(onSwitch) { Text(if (on) "Stop" else "Measure") }
            }
            if (results.isNotEmpty()) {
                Graph(results, direct)
                val ok = results.mapNotNull { it.ms }
                if (ok.isNotEmpty()) Text(
                    "Fastest ${short(ok.min())}, average ${short(ok.average().toFloat())}, slowest ${short(ok.max())} ms. No answer: ${results.size - ok.size} of ${results.size}",
                    style = small,
                )
                if (!direct) Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Dot(Green); Text("Direct", style = small)
                    Dot(Amber); Text("Through home", style = small)
                }
            }
        }
    }
}

/** One bar for each measurement, the newest on the right. No answer is a full red bar. */
@Composable
private fun Graph(results: List<Pong>, direct: Boolean) {
    val red = MaterialTheme.colorScheme.error
    val line = MaterialTheme.colorScheme.outlineVariant
    // Steps, so the graph does not change its scale all the time.
    val worst = results.maxOf { it.ms ?: 0f }
    val top = listOf(2f, 5f, 10f, 25f, 50f, 100f, 200f, 500f, 1000f).firstOrNull { worst <= it } ?: 3000f
    Column {
        Text(short(top) + " ms", style = MaterialTheme.typography.labelSmall)
        Canvas(Modifier.fillMaxWidth().height(140.dp)) {
            for (i in 0..2) drawLine(line, Offset(0f, size.height * i / 2), Offset(size.width, size.height * i / 2))
            val step = size.width / SHOWN
            results.forEachIndexed { i, p ->
                val x = size.width - (results.size - i) * step
                val h = if (p.ms == null) size.height else (size.height * p.ms / top).coerceIn(3f, size.height)
                val color = if (p.ms == null) red.copy(alpha = 0.35f) else if (direct || p.direct) Green else Amber
                drawRect(color, Offset(x + step * 0.15f, size.height - h), Size(step * 0.7f, h))
            }
        }
    }
}

/** The devices that fit to what a person types. With a few devices there is nothing to search. */
fun found(all: List<Device>, text: String): List<Device> = if (all.size < 10 || text.isBlank()) all
else all.filter { d -> listOf(d.name, d.host, d.address).any { it.contains(text.trim(), ignoreCase = true) } }

@Composable
fun SearchField(all: List<Device>, text: String, change: (String) -> Unit) {
    if (all.size < 10) return
    OutlinedTextField(text, change, Modifier.fillMaxWidth(), label = { Text("Search") }, singleLine = true)
}
