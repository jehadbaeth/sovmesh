package io.github.jehadbaeth.homemesh

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext

/** The state in a few words, one sentence about it, and its colour. */
fun headline(app: AppState): Triple<String, String, Color> {
    val s = app.status
    return when {
        s == null -> Triple("Not running", "The background service does not answer.", Color.Gray)
        s.role == "none" && s.off -> Triple("Off", "Turn it on to reach your devices.", Color.Gray)
        s.role == "none" -> Triple("Not set up", "This computer is not in a mesh yet.", Color.Gray)
        s.isHub -> Triple("Meeting point", "Your devices find each other through this computer. Keep it on.", Green)
        s.homeOk -> Triple("Connected", "You can reach your devices.", Green)
        s.devices.any { it.state == "direct" } -> Triple("Home not reachable", "Your direct connections go on working.", Amber)
        else -> Triple("Looking for your home…", "If it stays like this, check that the computer at home is on and has internet.", Amber)
    }
}

@Composable
fun App(app: AppState) {
    val s = app.status
    Column(Modifier.fillMaxSize()) {
        app.busy?.let { LinearProgressIndicator(Modifier.fillMaxWidth()) }
        app.error?.let {
            Row(Modifier.fillMaxWidth().background(MaterialTheme.colorScheme.errorContainer).padding(horizontal = 20.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                SelectionContainer(Modifier.weight(1f)) { Text(it, color = MaterialTheme.colorScheme.onErrorContainer) }
                TextButton({ app.error = null }) { Text("Close") }
            }
        }
        when {
            !app.checked -> {}
            s == null -> Install(app)
            s.role == "none" && !s.off -> Setup(app, s)
            else -> Mesh(app, s)
        }
    }
}

@Composable
private fun Page(content: @Composable ColumnScope.() -> Unit) = Box(Modifier.fillMaxSize().verticalScroll(rememberScrollState()), Alignment.TopCenter) {
    Column(Modifier.widthIn(max = 640.dp).padding(32.dp), verticalArrangement = Arrangement.spacedBy(20.dp), content = content)
}

@Composable
private fun Title(text: String) = Text(text, style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.SemiBold)

@Composable
private fun Install(app: AppState) = Page {
    var incoming by remember { mutableStateOf(false) }
    Title("Your devices, together")
    Text("Reach your computers at home from anywhere, as if you were sitting next to them. The connection is encrypted and goes through nobody else's server.")
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(if (Service.installed) "The background service is not running" else "First, a small background service", style = MaterialTheme.typography.titleMedium)
            Text("It keeps the connection up, also while this window is closed. Your system asks for your password once. This app never sees it.")
            Row(verticalAlignment = Alignment.CenterVertically) {
                Checkbox(incoming, { incoming = it })
                Text("My other devices may use services on this computer, such as shared folders")
            }
            Button({ app.run("Setting up…") { Service.install(incoming) } }, enabled = app.busy == null) { Text("Set up") }
        }
    }
}

/** Shown while this user may not change anything, or the service is older than this app. */
@Composable
private fun Permission(app: AppState, s: Status) {
    val old = s.me.version != VERSION
    if (s.mayChange && !old) return
    Card(Modifier.fillMaxWidth(), colors = CardDefaults.cardColors(MaterialTheme.colorScheme.tertiaryContainer)) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(
                if (old) "The background service has another version than this app. Updating it interrupts the connection for a few seconds."
                else "You can look, but not change anything yet. Allow it once with your password.",
            )
            Button({ app.run("Waiting for your password…") { Service.allowMe(s.me.version) } }, enabled = app.busy == null) { Text(if (old) "Update" else "Allow") }
        }
    }
}

@Composable
private fun Setup(app: AppState, s: Status) = Page {
    var choice by remember { mutableStateOf("") }
    var code by remember { mutableStateOf("") }
    var port by remember { mutableStateOf("51900") }
    var from by remember { mutableStateOf("") }
    var to by remember { mutableStateOf("") }
    val free = app.busy == null && s.mayChange
    Title("What is this computer?")
    Permission(app, s)
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text("One of my devices", style = MaterialTheme.typography.titleMedium)
            Text("It joins the mesh you already have. You need a code from the computer that is always on.")
            if (choice != "join") Button({ choice = "join" }, enabled = free) { Text("Join with a code") }
            else {
                OutlinedTextField(code, { code = it }, Modifier.fillMaxWidth(), label = { Text("Code, begins with mesh1-") }, maxLines = 4)
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Button({ app.run("Connecting to your home…") { join(code.trim()) } }, enabled = free && code.isNotBlank()) { Text("Join") }
                    TextButton({ choice = "" }) { Text("Cancel") }
                }
            }
        }
    }
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text("The one that is always on", style = MaterialTheme.typography.titleMedium)
            Text("It becomes the meeting point, where the others find each other. Choose this for a home server, once for the whole mesh.")
            if (choice != "hub") OutlinedButton({ choice = "hub" }, enabled = free) { Text("Make it the meeting point") }
            else {
                Text("Your router must let the others in: allow UDP port $port to this computer, for IPv6 and if possible for IPv4.")
                OutlinedTextField(port, { port = it }, singleLine = true, label = { Text("Port") })
                Text("Optional: the range of external ports your provider gives your home. It helps your devices to find it again.", style = MaterialTheme.typography.bodySmall)
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    OutlinedTextField(from, { from = it }, Modifier.weight(1f), singleLine = true, label = { Text("First") })
                    OutlinedTextField(to, { to = it }, Modifier.weight(1f), singleLine = true, label = { Text("Last") })
                }
                val p = port.toIntOrNull()?.takeIf { it in 1..65535 }
                val lo = if (from.isBlank() && to.isBlank()) 0 else from.toIntOrNull()
                val hi = if (from.isBlank() && to.isBlank()) 0 else to.toIntOrNull()
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Button({ app.run { becomeHub(p!!, lo!!, hi!!) } }, enabled = free && p != null && lo != null && hi != null && lo <= hi) { Text("Start") }
                    TextButton({ choice = "" }) { Text("Cancel") }
                }
            }
        }
    }
}

@Composable
private fun Mesh(app: AppState, s: Status) {
    var chosen by remember { mutableStateOf<String?>(null) }
    var adding by remember { mutableStateOf(false) }
    var settings by remember { mutableStateOf(false) }
    val (title, text, color) = headline(app)
    Row(Modifier.fillMaxSize()) {
        Column(Modifier.width(380.dp).fillMaxHeight().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            Card(Modifier.fillMaxWidth()) {
                Row(Modifier.padding(20.dp), verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f).padding(end = 12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Dot(color)
                            Text(title, Modifier.padding(start = 10.dp), style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold)
                        }
                        Text(text, style = MaterialTheme.typography.bodyMedium)
                    }
                    if (!s.isHub) Switch(s.running, { on -> app.run { turn(on) } }, enabled = s.mayChange && app.busy == null)
                }
            }
            Permission(app, s)
            Card(Modifier.fillMaxWidth()) {
                for (d in s.devices) {
                    DeviceRow(d, s.running, selected = chosen == d.address && !settings) { chosen = d.address; settings = false }
                    HorizontalDivider()
                }
                DeviceRow(s.me.copy(address = s.address), s.running, role = "This computer", onClick = null)
            }
            if (s.isHub) Button({ adding = true }, Modifier.fillMaxWidth(), enabled = s.mayChange) { Text("Add a device") }
            else Text("Add devices on the computer that is always on.", style = MaterialTheme.typography.bodySmall)
            TextButton({ settings = true }) { Text("Settings") }
        }
        VerticalDivider()
        Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            val d = s.devices.find { it.address == chosen }
            when {
                settings -> Settings(app, s)
                d != null -> key(d.address) { Details(app, s, d) { chosen = null } }
                s.devices.isEmpty() && s.isHub -> Text("Next, add your phone or your laptop.")
                else -> Text("Choose a device to see its latency, shortcuts and details.")
            }
        }
    }
    if (adding) AddDevice(app, s) { adding = false }
}

@Composable
private fun Details(app: AppState, s: Status, d: Device, gone: () -> Unit) {
    var removing by remember { mutableStateOf(false) }
    var renaming by remember { mutableStateOf(false) }
    Row(verticalAlignment = Alignment.CenterVertically) {
        Dot(if (s.running && d.reachable) Green else MaterialTheme.colorScheme.outline)
        Column(Modifier.padding(start = 14.dp)) {
            Text(d.title.ifEmpty { T.HOME }, style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.SemiBold)
            Text(if (s.running) stateText(d) else "Off", style = MaterialTheme.typography.bodyMedium)
        }
    }
    if (s.running && d.waiting == 0L) LatencyCard(d.address, d.hub || s.isHub) { withContext(Dispatchers.IO) { app.service.ping(d.address) } }
    ShortcutsCard(d, Local::shortcuts, Local::saveShortcuts) { Local.open(it.url(d.address)) }
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                SelectionContainer(Modifier.weight(1f)) { Fact("Address", d.address) }
                OutlinedButton({ Local.copy(d.address) }) { Text("Copy") }
            }
            if (d.dns.isNotEmpty()) Row(verticalAlignment = Alignment.CenterVertically) {
                SelectionContainer(Modifier.weight(1f)) { Fact("Name", d.dns) }
                if (s.isHub && d.waiting == 0L) TextButton({ renaming = true }, enabled = s.mayChange) { Text("Rename") }
                OutlinedButton({ Local.copy(d.dns) }) { Text("Copy") }
            }
            if (d.os.isNotEmpty()) Fact("System", d.os)
            if (d.version.isNotEmpty()) Fact("homemesh version", d.version)
            Fact("Traffic since the start", "${size(d.received)} received, ${size(d.sent)} sent")
        }
    }
    if (s.isHub) TextButton({ removing = true }, enabled = s.mayChange) { Text("Remove this device", color = MaterialTheme.colorScheme.error) }
    if (renaming) Rename(app, d.name) { renaming = false }
    if (removing) Confirm("Remove ${d.title}?", "It loses access to all your devices at once. To come back, it needs a new code.", "Remove", { removing = false }) {
        app.run(done = gone) { remove(d.name) }
    }
}

@Composable
private fun Confirm(title: String, text: String, yes: String, close: () -> Unit, action: () -> Unit) = AlertDialog(
    onDismissRequest = close, title = { Text(title) }, text = { Text(text) },
    confirmButton = { Button({ close(); action() }) { Text(yes) } }, dismissButton = { TextButton(close) { Text("Cancel") } },
)

private val goodName = Regex("[a-z0-9][a-z0-9-]{0,30}")

@Composable
private fun Rename(app: AppState, old: String, close: () -> Unit) {
    var name by remember { mutableStateOf(old) }
    AlertDialog(
        onDismissRequest = close, title = { Text("Rename") },
        text = { OutlinedTextField(name, { name = it.lowercase().replace(' ', '-') }, singleLine = true, label = { Text("New name") }, suffix = { Text(".mesh") }) },
        confirmButton = { Button({ close(); app.run { rename(old, name) } }, enabled = goodName.matches(name) && name != old) { Text("Save") } },
        dismissButton = { TextButton(close) { Text("Cancel") } },
    )
}

@Composable
private fun Settings(app: AppState, s: Status) {
    var leaving by remember { mutableStateOf(false) }
    var renaming by remember { mutableStateOf(false) }
    var start by remember { mutableStateOf(Local.startsWithDesktop) }
    Title("Settings")
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text("Show the icon after signing in")
                    Text("The connection itself always starts with the computer.", style = MaterialTheme.typography.bodySmall)
                }
                Switch(start, { Local.startsWithDesktop = it; start = it }, enabled = Local.canAutostart)
            }
            if (s.isHub) Row(verticalAlignment = Alignment.CenterVertically) {
                Box(Modifier.weight(1f)) { Fact("Name of this computer", s.name + ".mesh") }
                TextButton({ renaming = true }, enabled = s.mayChange) { Text("Rename") }
            }
            Fact("Version of the service", s.me.version)
            Text("Everything else is on the command line, see: mesh help", style = MaterialTheme.typography.bodySmall)
        }
    }
    TextButton({ leaving = true }, enabled = s.mayChange) { Text("Leave this mesh", color = MaterialTheme.colorScheme.error) }
    if (renaming) Rename(app, s.name) { renaming = false }
    if (leaving) Confirm(
        "Leave this mesh?",
        if (s.isHub) "This computer is the meeting point. All your devices lose their connection and have to be added again." else "This computer loses access to your devices. To come back, it needs a new code.",
        "Leave", { leaving = false },
    ) { app.run { leave(); Thread.sleep(3500) } } // the service starts again
}

@Composable
private fun AddDevice(app: AppState, s: Status, close: () -> Unit) {
    var name by remember { mutableStateOf("") }
    var code by remember { mutableStateOf<String?>(null) }
    val good = goodName
    val d = s.devices.find { it.name == name }
    AlertDialog(
        onDismissRequest = close,
        title = { Text(if (code == null) "Add a device" else if (d != null && d.waiting == 0L) "Done" else "Scan this code") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                val c = code
                if (c == null) {
                    Text("Give it a short name, such as phone or laptop.")
                    OutlinedTextField(name, { name = it.lowercase().replace(' ', '-') }, singleLine = true, label = { Text("Name") }, isError = name.isNotEmpty() && !good.matches(name))
                    app.error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
                } else if (d != null && d.waiting == 0L) Text("${d.title} has joined.")
                else AddCode(c, d)
            }
        },
        confirmButton = {
            if (code == null) Button({ app.run { code = add(name) } }, enabled = good.matches(name) && app.busy == null) { Text("Next") }
            else Button(close) { Text("Close") }
        },
        dismissButton = { if (code == null) TextButton(close) { Text("Cancel") } },
    )
}

@Composable
fun AddCode(code: String, d: Device?) {
    val m = remember(code) { Local.qr(code) }
    var now by remember { mutableStateOf(System.currentTimeMillis() / 1000) }
    LaunchedEffect(Unit) { while (true) { delay(1000); now = System.currentTimeMillis() / 1000 } }
    Text("On a phone, open homemesh and scan it:")
    Canvas(Modifier.size(280.dp).background(Color.White)) {
        val step = size.width / m.width
        for (y in 0 until m.height) for (x in 0 until m.width)
            if (m.get(x, y)) drawRect(Color.Black, Offset(x * step, y * step), Size(step + 0.5f, step + 0.5f))
    }
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text("On a computer, choose \"Join with a code\" and paste it.", Modifier.weight(1f))
        TextButton({ Local.copy(code) }) { Text("Copy the code") }
    }
    val left = (d?.waiting ?: 0) - now
    if (left > 0) Text("It works once, for ${left / 60}:${"%02d".format(left % 60)} more minutes.", style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Default)
}
