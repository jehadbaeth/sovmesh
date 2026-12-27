package io.github.jehadbaeth.sovmesh

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import java.text.DateFormat
import java.util.Date
import kotlinx.coroutines.launch

// Files, the network check, the log, and the way through home, the same on the
// phone and the computer.

fun day(unixSeconds: Long): String = DateFormat.getDateTimeInstance(DateFormat.MEDIUM, DateFormat.SHORT).format(Date(unixSeconds * 1000))

/** A box to tick. The words count too. */
@Composable
fun Tick(on: Boolean, text: String, set: (Boolean) -> Unit) = Row(Modifier.fillMaxWidth().clickable { set(!on) }, verticalAlignment = Alignment.CenterVertically) {
    Checkbox(on, set)
    Text(text)
}

/** A line with a switch. */
@Composable
fun Choice(title: String, text: String, on: Boolean, enabled: Boolean = true, set: (Boolean) -> Unit) = Row(verticalAlignment = Alignment.CenterVertically) {
    Column(Modifier.weight(1f).padding(end = 12.dp)) {
        Text(title)
        if (text.isNotEmpty()) Text(text, style = MaterialTheme.typography.bodySmall)
    }
    Switch(on, set, enabled = enabled)
}

/** A switch whose change can take a moment or fail. [change] blocks. */
@Composable
fun SlowChoice(title: String, text: String, on: Boolean, enabled: Boolean = true, change: (Boolean) -> Unit) {
    val scope = rememberCoroutineScope()
    var wish by remember { mutableStateOf<Boolean?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(on) { wish = null }
    Column {
        Choice(title, text, wish ?: on, enabled && wish == null) { new ->
            wish = new
            error = null
            scope.launch {
                error = attempt { change(new) }
                if (error != null) wish = null else { kotlinx.coroutines.delay(4000); wish = null }
            }
        }
        error?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
    }
}

/**
 * Internet through home, and the home network, on a device. Shown once the hub
 * offers it.
 */
@Composable
fun ThroughHomeCard(s: Status, enabled: Boolean, use: (String, Boolean?) -> Unit) {
    val internet = "internet" in s.offers || "internet" in s.uses
    val home = "home" in s.offers || "home" in s.uses
    if (s.isHub || !s.running || !internet && !home) return
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text("On the way", style = MaterialTheme.typography.titleMedium)
            if (internet) SlowChoice(
                "Internet through home",
                "For Wi-Fi in hotels and cafés: they see only an encrypted connection, and websites see your home. It is as fast as your upload at home." +
                    if ("internet" in s.uses && !s.homeOk) " Home is not reachable now, so there is no internet until you turn this off." else "",
                "internet" in s.uses, enabled,
            ) { use("internet", it) }
            if (internet && s.mayPause) Pause(s.paused, enabled) { use("internet", it) }
            if (home) SlowChoice("Home network", "Reach things without sovmesh, such as your printer or router, under their usual addresses.", "home" in s.uses, enabled) { use("home", it) }
            if (s.useError.isNotEmpty()) Text("This does not work now: " + s.useError, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
        }
    }
}

/** For the login page of a Wi-Fi, which cannot be reached through home. [use] blocks. */
@Composable
private fun Pause(until: Long, enabled: Boolean, use: (Boolean?) -> Unit) {
    val scope = rememberCoroutineScope()
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    fun run(what: Boolean?) = scope.launch { busy = true; error = attempt { use(what) }; kotlinx.coroutines.delay(1500); busy = false }
    Column {
        if (until > 0) Text("Paused. For a few minutes this Wi-Fi sees where your traffic goes. It then goes through home again by itself.", style = MaterialTheme.typography.bodySmall)
        else Text("Does this Wi-Fi want you to sign in on a page first? Pause for that, or the page cannot open.", style = MaterialTheme.typography.bodySmall)
        TextButton({ if (until > 0) run(true) else run(null) }, enabled = enabled && !busy) { Text(if (until > 0) "Go on now" else "Pause for 5 minutes") }
        error?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
    }
}

/** What the hub offers to the others. With [askPin] another device changes it. [share] blocks. */
@Composable
fun OffersCard(s: Status, askPin: Boolean, enabled: Boolean, share: (String, Boolean, String) -> Unit) {
    if ("share" !in s.can || !s.admin) return
    var asking by remember { mutableStateOf<Pair<String, Boolean>?>(null) }
    @Composable
    fun line(what: String, title: String, text: String) {
        val on = what in s.offers
        if (askPin) Choice(title, text, on, enabled) { asking = what to it }
        else SlowChoice(title, text, on, enabled) { share(what, it, "") }
    }
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text("What home offers when you are away", style = MaterialTheme.typography.titleMedium)
            line("internet", "Internet through home", "Your devices may send their internet traffic through here. Each one decides by itself.")
            line("home", "Home network", "Your devices may reach the printer, the router and everything else here. Limited devices may not, unless you allow it.")
        }
    }
    asking?.let { (what, on) ->
        Changing({ asking = null }, if (on) "Allow this?" else "Stop this?", if (on) "Allow" else "Stop", { true }, "", true, { _, pin -> share(what, on, pin) }) { _, _ ->
            Text(if (what == "internet") "Internet through home" else "The home network, for your devices that are away")
        }
    }
}

/** Runs the check at once, and shows what is wrong first. [check] and [report] block. */
@Composable
fun CheckCard(check: () -> List<Finding>, report: () -> String, give: ((String) -> Unit)?, giveText: String) {
    val scope = rememberCoroutineScope()
    var all by remember { mutableStateOf<List<Finding>?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var round by remember { mutableStateOf(0) }
    var busy by remember { mutableStateOf(true) }
    LaunchedEffect(round) {
        busy = true
        var got: List<Finding>? = null
        error = attempt { got = check() }
        all = got
        busy = false
    }
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
            Text("Network check", style = MaterialTheme.typography.titleMedium)
            if (busy) LinearProgressIndicator(Modifier.fillMaxWidth())
            for (f in all.orEmpty()) Row {
                Box(Modifier.padding(top = 5.dp)) { Dot(when (f.level) { "good" -> Green; "bad" -> MaterialTheme.colorScheme.error; else -> Amber }) }
                Column(Modifier.padding(start = 14.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(f.title)
                    if (f.text.isNotEmpty()) Text(f.text, style = MaterialTheme.typography.bodySmall)
                    if (f.fix.isNotEmpty()) Text(f.fix, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary)
                }
            }
            error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                Button({ round++ }, enabled = !busy) { Text("Check again") }
                if (give != null) OutlinedButton({ busy = true; scope.launch { error = attempt { give(report()) }; busy = false } }, enabled = !busy) { Text(giveText) }
            }
            if (give != null) Text("The report helps somebody to help you. Public addresses and the names of your devices and files are left out.", style = MaterialTheme.typography.bodySmall)
        }
    }
}

/** The newest lines, only when asked for. [log] blocks. */
@Composable
fun LogCard(log: () -> String, copy: ((String) -> Unit)?) {
    var text by remember { mutableStateOf<String?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var round by remember { mutableStateOf(0) }
    LaunchedEffect(round) { if (round > 0) error = attempt { text = log().trimEnd() } }
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text("Log", style = MaterialTheme.typography.titleMedium)
            Text("What sovmesh has done, in detail. It stays on this device.", style = MaterialTheme.typography.bodySmall)
            error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                OutlinedButton({ round++ }) { Text(if (text == null) "Show the log" else "Refresh") }
                if (copy != null) text?.let { t -> OutlinedButton({ copy(t) }) { Text("Copy") } }
            }
            // The newest first, so that nobody has to scroll to the end.
            text?.let { t -> SelectionContainer { Text(t.lines().takeLast(200).reversed().joinToString("\n"), fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.labelSmall) } }
        }
    }
}

/** A file that this app has put into the person's own folder. [picture] is where it is, if it is a picture. */
data class Saved(val name: String, val peer: String, val size: Long, val picture: String? = null, val open: () -> Unit)

/** Files on their way and those that have arrived. Without a [send] there is no button. */
@Composable
fun FilesCard(all: List<Transfer>, saved: List<Saved>, send: (() -> Unit)?, canSend: Boolean, folder: String, stop: (Transfer) -> Unit, forget: (Transfer) -> Unit) {
    if (send == null && all.isEmpty() && saved.isEmpty()) return
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f).padding(end = 12.dp)) {
                    Text("Files", style = MaterialTheme.typography.titleMedium)
                    Text(if (send == null || canSend) "They go straight to the other device. Received files are in $folder." else "This device cannot receive files now. It is off, or needs a newer version.", style = MaterialTheme.typography.bodySmall)
                }
                if (send != null) Button(send, enabled = canSend) { Text("Send files") }
            }
            for (t in all.take(12)) FileLine(t, stop, forget)
            for (x in saved.takeLast(8).reversed()) Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(x.name)
                    Text("From ${x.peer}, ${size(x.size)}", style = MaterialTheme.typography.bodySmall)
                }
                TextButton(x.open) { Text("Open") }
            }
        }
    }
}

@Composable
private fun FileLine(t: Transfer, stop: (Transfer) -> Unit, forget: (Transfer) -> Unit) = Row(verticalAlignment = Alignment.CenterVertically) {
    Column(Modifier.weight(1f).padding(end = 8.dp)) {
        Text(t.name)
        val way = (if (t.incoming) "From " else "To ") + t.peer
        Text(
            way + when (t.state) {
                "running" -> ", ${size(t.done)} of ${size(t.size)}"
                "waiting" -> ", interrupted at ${size(t.done)} of ${size(t.size)}. It goes on when it is sent again."
                "done" -> ", ${size(t.size)}, " + if (t.incoming) "arrived" else "sent"
                else -> ", not sent. " + t.error
            },
            style = MaterialTheme.typography.bodySmall, color = if (t.state == "failed") MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant,
        )
        if (t.state == "running") LinearProgressIndicator({ if (t.size == 0L) 1f else t.done.toFloat() / t.size }, Modifier.fillMaxWidth().padding(top = 4.dp))
    }
    if (t.state == "running") { if (!t.incoming) TextButton({ stop(t) }) { Text("Stop") } }
    else if (!t.incoming || t.state == "waiting") TextButton({ forget(t) }) { Text("Clear") }
}

/** Wakes a sleeping device. It takes a while until that one is back. [wake] blocks. */
@Composable
fun WakeCard(d: Device, wake: () -> Unit) {
    if (!d.wakes) return
    val scope = rememberCoroutineScope()
    var told by remember(d.address) { mutableStateOf("") }
    Card(Modifier.fillMaxWidth()) {
        Row(Modifier.padding(20.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f).padding(end = 12.dp)) {
                Text("It sleeps or is off")
                Text(told.ifEmpty { "Your computer at home can wake it, if it is connected by cable and set up for that." }, style = MaterialTheme.typography.bodySmall)
            }
            Button({ told = "One moment…"; scope.launch { told = attempt(wake) ?: "The signal was sent. If it works, the device is back in about a minute." } }) { Text("Wake") }
        }
    }
}

/** What a device may reach, with a way to change it. [change] gets the rules and the PIN, and blocks. */
@Composable
fun AccessCard(d: Device, s: Status, askPin: Boolean, enabled: Boolean, change: (String, String) -> Unit) {
    if (!s.admin || d.hub || "rules" !in s.can) return
    var changing by remember { mutableStateOf(false) }
    val a = Access.of(d)
    Card(Modifier.fillMaxWidth()) {
        Row(Modifier.padding(20.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f).padding(end = 12.dp)) {
                Text("May reach", style = MaterialTheme.typography.titleMedium)
                Text(accessText(a))
                if (a.ends > 0) Text("Until ${day(a.ends)}, then it is removed.", style = MaterialTheme.typography.bodySmall)
            }
            OutlinedButton({ changing = true }, enabled = enabled) { Text("Change") }
        }
    }
    if (changing) {
        var wish by remember { mutableStateOf(a) }
        Changing({ changing = false }, "What may ${d.title} reach?", "Save", { true }, "", askPin, { _, pin -> change(wish.toString(), pin) }) { _, _ ->
            AccessPicker(wish, s, d.name) { wish = it }
        }
    }
}

fun accessText(a: Access): String = when {
    a.all -> "Everything"
    a.to.isEmpty() -> "Nothing"
    else -> a.to.entries.joinToString(", ") { (n, p) ->
        when (n) { "internet" -> "the internet through home"; "home" -> "the home network"; else -> n + if (p.isEmpty()) "" else " (port $p)" }
    }
}

private val goodPorts = Regex("""\s*\d{1,5}(\s*-\s*\d{1,5})?(\s*,\s*\d{1,5}(\s*-\s*\d{1,5})?)*\s*""")

/** Everything, or a choice of devices and ports. [self] is left out, a device always reaches itself. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun AccessPicker(a: Access, s: Status, self: String, set: (Access) -> Unit) {
    @Composable
    fun radio(on: Boolean, text: String, click: () -> Unit) = Row(Modifier.fillMaxWidth().clickable(onClick = click), verticalAlignment = Alignment.CenterVertically) { RadioButton(on, click); Text(text) }
    radio(a.all, "Everything") { set(a.copy(all = true)) }
    radio(!a.all, "Only what I choose, for a guest") { set(a.copy(all = false)) }
    if (!a.all) {
        val hub = if (s.isHub) s.name else s.devices.find { it.hub }?.name ?: "hub"
        val names = listOf(hub to "$hub (at home)") + (s.devices.filter { !it.hub && it.waiting == 0L }.map { it.name to it.title } + if (s.isHub) listOf() else listOf(s.name to s.name)).filter { it.first != self }
        val nets = if ("share" in s.can) listOf("internet" to "Internet through home", "home" to "Home network, such as the printer") else listOf()
        for ((name, title) in names + nets) {
            val key = if (name == hub && "hub" in a.to) "hub" else name
            val ports = a.to[key]
            Tick(ports != null, title) { set(a.copy(to = if (it) a.to + (key to "") else a.to - key)) }
            if (ports != null && (name to title) !in nets) Column(Modifier.padding(start = 48.dp)) {
                val address = if (s.isHub && name == s.name) s.address else s.devices.find { it.name == name }?.address
                val pages = s.services.filter { it.address == address && !it.closed }.map { it.page }
                if (pages.isNotEmpty()) FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    val chosen = ports.split(",").map { it.trim() }.filter { it.isNotEmpty() }
                    for (x in pages) FilterChip("${x.port}" in chosen, {
                        val p = "${x.port}"
                        set(a.copy(to = a.to + (key to (if (p in chosen) chosen - p else chosen + p).joinToString(","))))
                    }, { Text(x.name) })
                }
                OutlinedTextField(ports, { set(a.copy(to = a.to + (key to it.take(100)))) }, singleLine = true, label = { Text("Ports, empty for all") }, isError = ports.isNotBlank() && !goodPorts.matches(ports))
            }
        }
    }
    Text("For how long", style = MaterialTheme.typography.labelLarge)
    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        val now = System.currentTimeMillis() / 1000
        var days by remember { mutableStateOf(if (a.ends > 0) -1 else 0) }
        if (a.ends > 0 && days == -1) FilterChip(true, {}, { Text("Until ${day(a.ends)}") })
        for ((n, text) in listOf(0 to "Always", 1 to "1 day", 7 to "1 week", 30 to "1 month"))
            FilterChip(days == n, { days = n; set(a.copy(ends = if (n == 0) 0 else now + n * 86400L)) }, { Text(text) })
    }
}

/** Shown when another device has a newer version already. */
@Composable
fun NewerCard(newer: String, text: String, open: (() -> Unit)?) {
    if (newer.isEmpty()) return
    Card(Modifier.fillMaxWidth(), colors = CardDefaults.cardColors(MaterialTheme.colorScheme.secondaryContainer)) {
        Row(Modifier.padding(16.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text("Version $newer is there")
                Text(text, style = MaterialTheme.typography.bodySmall)
            }
            if (open != null) TextButton(open) { Text("Get it") }
        }
    }
}

/** A new version, how far it is, and why it did not work. [install] is null where that is not possible. */
@Composable
fun UpdateCard(u: Updates, enabled: Boolean, get: () -> Unit, install: (() -> Unit)?) {
    if (u.step.isEmpty() && u.version.isEmpty() && u.why.isEmpty()) return
    val bad = u.step.isEmpty() && u.why.isNotEmpty()
    Card(Modifier.fillMaxWidth(), colors = CardDefaults.cardColors(if (bad) MaterialTheme.colorScheme.errorContainer else MaterialTheme.colorScheme.secondaryContainer)) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            if (u.step.isNotEmpty()) {
                Text("Update: ${u.step}")
                if (u.step == "downloading") LinearProgressIndicator({ u.done / 100f }, Modifier.fillMaxWidth()) else LinearProgressIndicator(Modifier.fillMaxWidth())
                Text("The connection is away for a few seconds. If the new version does not work here, the old one comes back.", style = MaterialTheme.typography.bodySmall)
                return@Column
            }
            Text(if (bad) "The update did not work" else "Version ${u.version} is there")
            if (bad) Text(u.why, style = MaterialTheme.typography.bodySmall)
            if (u.version.isNotEmpty()) Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (install != null) Button(install, enabled = enabled) { Text(if (bad) "Try again" else "Update now") }
                TextButton(get) { Text("What is new") }
            }
        }
    }
}

/** What happens by itself with new versions. */
@Composable
fun UpdateSetting(u: Updates, enabled: Boolean, set: (String) -> Unit) {
    if (u.mode.isEmpty()) return
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text("New versions")
        Text(
            when {
                u.mode == "off" -> "sovmesh does not look for them."
                u.error.isNotEmpty() -> u.error
                else -> "sovmesh asks GitHub once a day. GitHub sees your address, but nothing about your mesh."
            }, style = MaterialTheme.typography.bodySmall,
        )
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            for ((what, text) in listOf("off" to "Off", "tell" to "Tell me", "install" to "Install by itself"))
                if (what != "install" || u.can) FilterChip(u.mode == what, { set(what) }, { Text(text) }, enabled = enabled)
        }
    }
}

const val QUANTUM = "Also safe from future quantum computers (ML-KEM-768)"
const val NO_QUANTUM = "Strong, but not safe from future quantum computers yet. It becomes so when both devices and home have the newest version."

/** What the encryption consists of, as label and value. The values are those of WireGuard and of engine/quantum.go. */
fun encryption(d: Device, ownKey: String, now: Long = System.currentTimeMillis() / 1000): List<Pair<String, String>> {
    val relayed = d.state == "through the hub"
    val age = (now - d.handshake).coerceAtLeast(0)
    return listOfNotNull(
        "Protocol" to "WireGuard, Noise_IKpsk2_25519_ChaChaPoly_BLAKE2s",
        "Your data" to "ChaCha20-Poly1305 with 256 bit keys. It hides the content and notices any change.",
        "Key exchange" to "X25519 (Curve25519). New keys about every 2 minutes while there is traffic.",
        "Hash and key derivation" to "BLAKE2s with HKDF",
        "Against quantum computers" to when {
            !d.quantum -> "Not active for this connection"
            d.state == "direct" -> "A random 256 bit secret in every handshake, as WireGuard's preshared key. Home makes a new one about every hour and sends it to both devices, sealed with AES-256-GCM under a key from ML-KEM-768 (FIPS 203)."
            else -> "A 256 bit secret in every handshake, as WireGuard's preshared key. It comes from ML-KEM-768 (FIPS 203) with HKDF-SHA-256 and is renewed about every hour."
        },
        "Who can read it" to if (relayed) "The two devices, and your meeting point at home. The traffic is decrypted there and encrypted again for the other device."
        else "Only the two devices",
        if (d.handshake > 0) (if (relayed) "Last handshake, with home" else "Last handshake") to (if (age == 1L) "1 second ago" else if (age < 120) "$age seconds ago" else ago(d.handshake)) else null,
        if (d.key.isNotEmpty()) "Public key of ${d.title}" to d.key else null,
        if (ownKey.isNotEmpty()) "Public key of this device" to ownKey else null,
    )
}

/** One line for everybody, and the details for those who want them. */
@Composable
fun EncryptionFact(d: Device, ownKey: String) {
    var open by rememberSaveable(d.address) { mutableStateOf(false) }
    Column {
        Fact("Encryption", "WireGuard with ChaCha20-Poly1305, 256 bit")
        Text(if (d.quantum) QUANTUM else NO_QUANTUM, style = MaterialTheme.typography.bodySmall)
        TextButton({ open = !open }, contentPadding = PaddingValues(0.dp)) { Text(if (open) "Hide details" else "Show details") }
        if (open) SelectionContainer {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                for ((label, value) in encryption(d, ownKey)) Column {
                    Text(label, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Text(value, style = MaterialTheme.typography.bodyMedium, fontFamily = if (label.startsWith("Public key")) FontFamily.Monospace else null)
                }
            }
        }
    }
}

const val RELEASES = "https://github.com/jehadbaeth/sovmesh/releases"
