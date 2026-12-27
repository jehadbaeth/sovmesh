package io.github.jehadbaeth.sovmesh

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.*
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.scale
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.*
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.layout.layout
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onClick
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.hypot
import kotlin.math.roundToInt
import kotlin.math.sin
import kotlinx.coroutines.delay

/** So many devices fit around home, on a wide and on a narrow picture. With more, a list below has all of them. */
const val ON_WIDE_MAP = 8
const val ON_NARROW_MAP = 5

/** Those on the picture: the reachable ones first, and always the [chosen] one. */
internal fun onMap(others: List<Device>, chosen: String?, room: Int): List<Device> =
    if (others.size <= room) others else others.sortedBy { if (it.address == chosen) 0 else if (it.reachable) 1 else 2 }.take(room).sortedBy { others.indexOf(it) }

private val Ground = Color(0xFF0E3B30)
private val Ink = Color(0xFFDFF5EC)
private val Direct = Color(0xFF6FE0B8)
private val Via = Color(0xFFF0BF62)
private val Plate = Color(0xFF1B5748)

/** What a device probably is. It only tells its system and its name. */
fun signOf(d: Device): ImageVector {
    val n = (d.title + " " + d.name).lowercase()
    fun says(vararg w: String) = w.any { it in n }
    return when {
        d.hub -> Signs.home
        d.os.startsWith("Android TV") || says("tv", "television") -> Signs.tv
        d.os.startsWith("Android") || says("phone") -> Signs.phone
        d.os.startsWith("macOS") || says("laptop", "book", "thinkpad") -> Signs.laptop
        says("server", "homelab", "nas") -> Signs.server
        else -> Signs.computer
    }
}

/** Where home stands, and the devices around it, as parts of the width and height. The first is always at the left. */
internal fun places(count: Int, tall: Boolean): Pair<Offset, List<Offset>> {
    val wide = if (tall) 0.32f else 0.36f
    fun at(vararg p: Pair<Float, Float>) = p.map { (x, y) -> Offset(0.5f + x * wide, y) }
    return when (count) {
        0 -> Offset(0.5f, 0.46f) to listOf()
        1 -> if (tall) Offset(0.5f, 0.64f) to at(0f to 0.27f) else Offset(0.68f, 0.46f) to at(-0.5f to 0.46f)
        2 -> Offset(0.5f, 0.66f) to at(-1f to 0.33f, 1f to 0.33f)
        3 -> Offset(0.5f, 0.47f) to at(-1f to 0.25f, 1f to 0.25f, 0f to 0.80f)
        4 -> Offset(0.5f, 0.45f) to at(-1f to 0.24f, 1f to 0.24f, 1f to 0.70f, -1f to 0.70f)
        else -> Offset(0.5f, 0.48f) to List(count) { i ->
            val a = -0.80 * PI + 2 * PI * i / count
            // On a narrow screen neighbours stand at different distances, so that their names have room.
            val r = if (count > 6 && i % 2 == 1) 0.72f else 1f
            Offset(0.5f + (if (tall) 0.36f else 0.41f) * r * cos(a).toFloat(), 0.48f + (if (tall) 0.31f * r else 0.34f) * sin(a).toFloat())
        }
    }
}

/** Whether data went over a line lately. Keeping a connection open is not worth a movement. */
class Pulse {
    private var last = mapOf<String, Long>()
    private var at = 0L
    private var until = mapOf<String, Long>()

    fun look(s: Status, now: Long): Set<String> {
        val sum = s.devices.associate { it.address to it.sent + it.received }
        val seconds = ((now - at) / 1000.0).coerceAtLeast(0.2)
        val busy = if (at == 0L) setOf() else sum.filter { (k, v) -> last[k]?.let { (v - it) / seconds > 1500 } == true }.keys
        until = (until + busy.associateWith { now + 1800 }).filterValues { it > now }
        last = sum
        at = now
        return until.keys
    }
}

private class Wire(val from: String, val to: String, val on: Boolean, val via: Boolean, val busy: Boolean)

/**
 * The mesh as this device sees it, home in the middle. A line is a connection
 * that this device knows of: its own ones, and those of the others with home.
 */
@Composable
fun MeshMap(s: Status, name: String, modifier: Modifier = Modifier, chosen: String? = null, open: (String) -> Unit) =
    // A map is not mirrored, also not for those who read from the right.
    CompositionLocalProvider(LocalLayoutDirection provides LayoutDirection.Ltr) { Drawing(s, name, modifier, chosen, open) }

@Composable
private fun Drawing(s: Status, name: String, modifier: Modifier, chosen: String?, open: (String) -> Unit) {
    val calm = LocalCalm.current
    val pulse = remember { Pulse() }
    var busy by remember { mutableStateOf(setOf<String>()) }
    LaunchedEffect(s) { busy = pulse.look(s, System.currentTimeMillis()) }

    val me = s.me.copy(address = s.address, state = if (s.running) "online" else "offline", hub = s.isHub, name = name)
    val hub = if (s.isHub) me else s.devices.firstOrNull { it.hub }
    val others = s.devices.filter { !it.hub }.sortedBy { it.address.substringAfterLast('.').toIntOrNull() ?: 0 }
    BoxWithConstraints(modifier.clip(RoundedCornerShape(22.dp)).background(Ground)) {
        val w = constraints.maxWidth.toFloat()
        val h = constraints.maxHeight.toFloat()
        val tall = w < h * 1.15f
        val ring = (if (s.isHub) listOf() else listOf(me)) + onMap(others, chosen, if (tall) ON_NARROW_MAP else ON_WIDE_MAP)
        val homeOn = s.running && (s.isHub || s.homeOk || hub?.reachable == true)
        val wires = ring.mapNotNull { d ->
            if (hub == null || d.waiting > 0) null
            else if (d.address == me.address) Wire(hub.address, d.address, homeOn, false, hub.address in busy || others.any { it.state == "through the hub" && it.address in busy })
            // Another device's own way to home is known only while it is there.
            else Wire(hub.address, d.address, homeOn && d.reachable, d.state == "through the hub", d.address in busy && d.state != "direct")
        } + if (s.isHub) listOf() else ring.drop(1).filter { it.waiting == 0L }.map { Wire(me.address, it.address, s.running && it.state == "direct", false, it.address in busy && it.state == "direct") }
        val at = mutableMapOf<String, State<Offset>>()
        val (home, spots) = if (hub == null) Offset(0.5f, 0.5f) to ring.map { Offset(0.5f, 0.5f) } else places(ring.size, tall)
        val glide = if (calm) snap<Offset>() else spring(0.8f, Spring.StiffnessLow)
        for ((i, d) in ring.withIndex()) key(d.address) { at[d.address] = animateOffsetAsState(Offset(spots[i].x * w, spots[i].y * h), glide) }
        val centre = animateOffsetAsState(Offset(home.x * w, home.y * h), glide)
        val middle = centre.value
        hub?.let { at[it.address] = centre }

        // Dots move only where data moves, so an idle window costs nothing.
        val phase = remember { mutableFloatStateOf(0f) }
        val moving = !calm && wires.any { it.on && it.busy }
        if (moving) LaunchedEffect(Unit) { while (true) { delay(33); phase.floatValue = (phase.floatValue + 0.033f) % 1000f } }
        val drawn = wires.map { x ->
            key(x.from, x.to) {
                val length by animateFloatAsState(if (x.on) 1f else 0f, if (calm) snap() else tween(700, easing = FastOutSlowInEasing))
                val colour by animateColorAsState(if (x.via) Via else Direct, if (calm) snap() else tween(500))
                val flow by animateFloatAsState(if (x.on && x.busy && !calm) 1f else 0f, tween(400))
                Triple(x, { length }, { colour } to { flow })
            }
        }
        Canvas(Modifier.fillMaxSize()) {
            for ((x, length, look) in drawn) {
                val a = at[x.from]?.value ?: continue
                val b = at[x.to]?.value ?: continue
                wire(a, b, if (x.from == hub?.address) null else middle, length(), look.first(), look.second(), phase.floatValue)
            }
        }
        hub?.let { Welcome(homeOn, middle, calm) }
        for (d in ring) key(d.address) { at[d.address]?.let { Node(d, it, middle, s, d.address == me.address, chosen == d.address, calm, open) } }
        hub?.let { Node(it, centre, middle, s, s.isHub, chosen == it.address, calm, open) }
    }
}

/** From home it goes straight, between two devices around home. */
private fun DrawScope.wire(a: Offset, b: Offset, around: Offset?, length: Float, colour: Color, flow: Float, phase: Float) {
    if (length <= 0f) return
    val half = (a + b) / 2f
    val bend = if (around == null) half else {
        val away = half - around
        val far = hypot(away.x, away.y)
        val out = if (far < 1f) Offset(0f, -1f) else away / far
        half + out * (maxOf(size.minDimension * 0.42f - far, 0f) * 0.9f + 14.dp.toPx())
    }
    val path = Path().apply { moveTo(a.x, a.y); quadraticTo(bend.x, bend.y, b.x, b.y) }
    val measure = PathMeasure().apply { setPath(path, false) }
    val part = if (length >= 1f) path else Path().also { measure.getSegment(0f, measure.length * length, it) }
    drawPath(part, colour.copy(alpha = 0.55f), style = Stroke(2.5.dp.toPx(), cap = StrokeCap.Round))
    if (flow <= 0f) return
    val gap = 26.dp.toPx()
    var p = (phase * 1.3f % 1f) * gap
    while (p < measure.length * length) {
        drawCircle(colour, 3.dp.toPx() * flow, measure.getPosition(p))
        p += gap
    }
}

/** One ring runs out from home at the moment it is reached. */
@Composable
private fun Welcome(on: Boolean, at: Offset, calm: Boolean) {
    val ring = remember { Animatable(1f) }
    var before by remember { mutableStateOf<Boolean?>(null) }
    LaunchedEffect(on) {
        if (on && before == false && !calm) { ring.snapTo(0f); ring.animateTo(1f, tween(1100, easing = LinearOutSlowInEasing)) }
        before = on
    }
    Canvas(Modifier.fillMaxSize()) {
        val r = ring.value
        if (r < 1f) drawCircle(Direct.copy(alpha = 0.6f * (1 - r)), 34.dp.toPx() + r * 130.dp.toPx(), at, style = Stroke(3.dp.toPx()))
    }
}

@Composable
private fun Node(d: Device, place: State<Offset>, middle: Offset, s: Status, own: Boolean, chosen: Boolean, calm: Boolean, open: (String) -> Unit) {
    val on = s.running && (own || d.reachable)
    val size = if (d.hub) 68.dp else 52.dp
    val state = when {
        own && d.hub -> if (s.running) t("This computer") else t("Off")
        own -> if (s.running) t("You are here") else t("Off")
        !s.running -> ""
        d.waiting > 0 -> t("Waiting for its code")
        d.hub -> if (d.reachable) t("Connected") else t("Not reachable")
        d.state == "direct" -> t("Direct")
        d.state == "through the hub" -> t("Through home")
        d.lastSeen > 0 -> t("Seen %s", ago(d.lastSeen))
        else -> T.OFFLINE
    }
    val fill by animateColorAsState(if (!on) Color(0xFF16483B) else if (d.hub) Direct else Plate, if (calm) snap() else tween(500))
    val ink = if (on && d.hub) Color(0xFF0A2721) else if (on) Ink else Ink.copy(alpha = 0.5f)
    val born = remember { Animatable(if (calm) 1f else 0.6f) }
    LaunchedEffect(Unit) { born.animateTo(1f, spring(0.55f, Spring.StiffnessMediumLow)) }
    val title = d.title.ifEmpty { if (d.hub) T.HOME else d.name }
    val click = !own
    Column(
        Modifier.layout { measurable, all ->
            // Near the edge there is less room for the words.
            val c = place.value
            val room = (2 * minOf(c.x, all.maxWidth - c.x)).roundToInt()
            val p = measurable.measure(androidx.compose.ui.unit.Constraints(maxWidth = room.coerceIn(size.roundToPx(), 132.dp.roundToPx())))
            layout(0, 0) {
                // Names of the upper ones are above, so that no line runs through them.
                p.place((c.x - p.width / 2f).roundToInt(), (if (above(c, middle, d.hub)) c.y - p.height + size.toPx() / 2 else c.y - size.toPx() / 2).roundToInt())
            }
        }.clearAndSetSemantics {
            contentDescription = listOf(title, d.address, state).filter { it.isNotEmpty() }.joinToString(", ")
            if (click) onClick(t("Open")) { open(d.address); true }
        }.then(if (click) Modifier.clickable(remember { MutableInteractionSource() }, null) { open(d.address) } else Modifier),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        val words = @Composable {
            // Lines may run behind the name of home.
            Column(if (d.hub) Modifier.background(Ground.copy(alpha = 0.85f), RoundedCornerShape(8.dp)).padding(horizontal = 6.dp) else Modifier, horizontalAlignment = Alignment.CenterHorizontally) {
                Text(title, color = if (on) Ink else Ink.copy(alpha = 0.65f), style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (state.isNotEmpty()) Text(state, color = if (on && d.state == "through the hub") Via else Ink.copy(alpha = 0.75f), style = MaterialTheme.typography.bodySmall, textAlign = TextAlign.Center, maxLines = 2)
            }
        }
        val up = above(place.value, middle, d.hub)
        if (up) words()
        Box(Modifier.scale(born.value).size(size).clip(CircleShape).background(fill).then(if (chosen) Modifier.border(3.dp, Ink, CircleShape) else Modifier), Alignment.Center) {
            Icon(signOf(d), null, Modifier.size(size * 0.5f), tint = ink)
        }
        if (!up) words()
    }
}

private fun above(at: Offset, middle: Offset, hub: Boolean) = !hub && at.y < middle.y - 1

/** What is going on, in large letters, and the switch. */
@Composable
fun MeshTop(title: String, text: String, colour: Color, switch: (@Composable () -> Unit)?) = Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
    Column(Modifier.weight(1f).padding(end = 12.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            val shown by animateColorAsState(colour)
            Dot(shown)
            Text(title, Modifier.padding(start = 10.dp), style = MaterialTheme.typography.headlineMedium)
        }
        Text(text, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
    switch?.invoke()
}

/** Name, state and picture of one device. */
@Composable
fun DeviceHead(d: Device, state: String, on: Boolean) = Row(verticalAlignment = Alignment.CenterVertically) {
    Box(Modifier.size(52.dp).clip(CircleShape).background(if (on) Plate else MaterialTheme.colorScheme.surfaceVariant), Alignment.Center) {
        Icon(signOf(d), null, Modifier.size(26.dp), tint = if (on) Ink else MaterialTheme.colorScheme.onSurfaceVariant)
    }
    Column(Modifier.padding(start = 14.dp)) {
        Text(d.title.ifEmpty { T.HOME }, style = MaterialTheme.typography.headlineSmall)
        Text(state, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}
