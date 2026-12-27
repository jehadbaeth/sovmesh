package io.github.jehadbaeth.sovmesh

import androidx.compose.animation.*
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/** The state in a few words, one sentence about it, and its colour. */
fun headline(app: AppState): Triple<String, String, Color> {
    val s = app.status
    return when {
        s == null -> Triple(t("Not running"), t("The background service does not answer."), Color.Gray)
        s.problem.isNotEmpty() -> Triple(t("Not connected"), t("The network could not be set up: %s", say(s.problem)), Color.Red)
        s.starting -> Triple(t("Starting…"), if (WINDOWS) t("Windows is setting up the network. The first time this can take some minutes.") else t("The network is being set up."), Amber)
        s.role == "none" && s.off -> Triple(t("Off"), t("Turn it on to reach your devices."), Color.Gray)
        s.role == "none" -> Triple(t("Not set up"), t("This computer is not in a mesh yet."), Color.Gray)
        s.isHub -> Triple(t("Meeting point"), t("Your devices find each other through this computer. Keep it on."), Green)
        s.homeOk -> Triple(t("Connected"), t("You can reach your devices."), Green)
        s.devices.any { it.state == "direct" } -> Triple(t("Home not reachable"), t("Your direct connections go on working."), Amber)
        else -> Triple(t("Looking for your home…"), t("If it stays like this, check that the computer at home is on and has internet."), Amber)
    }
}

@Composable
fun App(app: AppState) {
    val s = app.status
    Column(Modifier.fillMaxSize()) {
        app.busy?.let { LinearProgressIndicator(Modifier.fillMaxWidth()) }
        app.error?.let {
            Row(Modifier.fillMaxWidth().background(MaterialTheme.colorScheme.errorContainer).padding(horizontal = 20.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                SelectionContainer(Modifier.weight(1f)) { Text(say(it), color = MaterialTheme.colorScheme.onErrorContainer) }
                TextButton({ app.error = null }) { Text(t("Close")) }
            }
        }
        when {
            !app.checked -> {}
            s == null -> Install(app)
            s.role == "none" && !s.off && !s.starting && s.problem.isEmpty() -> Setup(app, s)
            else -> {
                if (!s.mayChange || s.me.version != VERSION) Box(Modifier.padding(start = 20.dp, top = 12.dp, end = 20.dp, bottom = 12.dp)) { Permission(app, s) }
                Frame(app.place ?: Place.DEVICES, true, app::go) {
                    when (it) {
                        Place.SERVICES -> ServicesPage(s, app.shelf, app.pictures, if (MAC) "⌘" else t("Ctrl"), app::arrange, Local::copy) { i -> Local.open(i.url) }
                        Place.DEVICES -> Mesh(app, s)
                        Place.SETTINGS -> SettingsPage(app, s)
                    }
                }
            }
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
    Title(t("Your devices, together"))
    Text(t("Reach your computers at home from anywhere, as if you were sitting next to them. The connection is encrypted and goes through nobody else's server."))
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(if (Service.installed) t("The background service is not running") else t("First, a small background service"), style = MaterialTheme.typography.titleMedium)
            Text(t("It keeps the connection up, also while this window is closed.") + " " + (if (WINDOWS) t("Windows asks for your permission once.") else t("Your system asks for your password once. This app never sees it.")))
            // The firewall of macOS decides for each program and not for each network.
            if (!MAC) Tick(incoming, t("My other devices may use services on this computer, such as shared folders")) { incoming = it }
            Button({ app.run(t("Setting up…")) { Service.install(incoming) } }, enabled = app.busy == null) { Text(t("Set up")) }
        }
    }
}

/** Shown while this user may not change anything, or the service is older than this app. */
@Composable
private fun Permission(app: AppState, s: Status) {
    val old = s.me.version != VERSION
    if (s.mayChange && !old) return
    if (newer(s.me.version, VERSION)) { // our own program would bring the old service back
        if (s.updates.step.isEmpty()) Card(Modifier.fillMaxWidth(), colors = CardDefaults.cardColors(MaterialTheme.colorScheme.tertiaryContainer)) {
            Row(Modifier.padding(16.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(t("The background service is newer than this app. Please get version %s of the app too.", s.me.version), Modifier.weight(1f))
                TextButton({ Local.open(RELEASES) }) { Text(t("Get it")) }
            }
        }
        return
    }
    Card(Modifier.fillMaxWidth(), colors = CardDefaults.cardColors(MaterialTheme.colorScheme.tertiaryContainer)) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(
                if (old) t("The background service has another version than this app. Updating it interrupts the connection for a few seconds.")
                else if (WINDOWS) t("You can look, but not change anything yet. Allow it once.") else t("You can look, but not change anything yet. Allow it once with your password."),
            )
            Button({ app.run(if (WINDOWS) t("Waiting for your permission…") else t("Waiting for your password…")) { Service.allowMe(s.me.version) } }, enabled = app.busy == null) { Text(if (old) t("Update") else t("Allow")) }
        }
    }
}

private val ASK_SERVER get() = t("If this computer cannot find out your home's IPv4 address by itself, it asks a server of Cloudflare. That server sees the address, but none of your traffic. Without it, your devices may need IPv6 to find your home.")

@Composable
private fun Setup(app: AppState, s: Status) = Page {
    var choice by remember { mutableStateOf("") }
    var code by remember { mutableStateOf("") }
    var port by remember { mutableStateOf("51900") }
    var from by remember { mutableStateOf("") }
    var to by remember { mutableStateOf("") }
    var askServer by remember { mutableStateOf(true) }
    val free = app.busy == null && s.mayChange
    Title(t("What is this computer?"))
    Permission(app, s)
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(t("One of my devices"), style = MaterialTheme.typography.titleMedium)
            Text(t("It joins the mesh you already have. You need a code from the computer that is always on."))
            if (choice != "join") Button({ choice = "join" }, enabled = free) { Text(t("Join with a code")) }
            else {
                OutlinedTextField(code, { code = it }, Modifier.fillMaxWidth(), label = { Text(t("Code, begins with mesh1-")) }, maxLines = 4)
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Button({ app.run(t("Connecting to your home…")) { join(code.trim()) } }, enabled = free && code.isNotBlank()) { Text(t("Join")) }
                    TextButton({ choice = "" }) { Text(t("Cancel")) }
                }
            }
        }
    }
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(t("The one that is always on"), style = MaterialTheme.typography.titleMedium)
            Text(t("It becomes the meeting point, where the others find each other. Choose this for a home server, once for the whole mesh."))
            if (choice != "hub") OutlinedButton({ choice = "hub" }, enabled = free) { Text(t("Make it the meeting point")) }
            else {
                Text(t("Your router must let the others in: allow UDP port %s to this computer, for IPv6 and if possible for IPv4.", port))
                OutlinedTextField(port, { port = it }, singleLine = true, label = { Text(t("Port")) })
                Text(t("Optional: the range of external ports your provider gives your home. It helps your devices to find it again."), style = MaterialTheme.typography.bodySmall)
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    OutlinedTextField(from, { from = it }, Modifier.weight(1f), singleLine = true, label = { Text(t("First")) })
                    OutlinedTextField(to, { to = it }, Modifier.weight(1f), singleLine = true, label = { Text(t("Last")) })
                }
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Checkbox(askServer, { askServer = it })
                    Text(ASK_SERVER, Modifier.weight(1f), style = MaterialTheme.typography.bodySmall)
                }
                val p = port.toIntOrNull()?.takeIf { it in 1..65535 }
                val lo = if (from.isBlank() && to.isBlank()) 0 else from.toIntOrNull()
                val hi = if (from.isBlank() && to.isBlank()) 0 else to.toIntOrNull()
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Button({ app.run { becomeHub(p!!, lo!!, hi!!, askServer) } }, enabled = free && p != null && lo != null && hi != null && lo <= hi) { Text(t("Start")) }
                    TextButton({ choice = "" }) { Text(t("Cancel")) }
                }
            }
        }
    }
}

@Composable
private fun Mesh(app: AppState, s: Status) {
    var chosen by remember { mutableStateOf<String?>(null) }
    var adding by remember { mutableStateOf(false) }
    val calm = LocalCalm.current
    val (title, text, color) = headline(app)
    val d = s.devices.find { it.address == chosen }
    Row(Modifier.fillMaxSize()) {
        BoxWithConstraints(Modifier.weight(1f).fillMaxHeight()) {
            val narrow = maxWidth < 600.dp
            val map = (maxHeight - 170.dp).coerceIn(320.dp, 620.dp)
            Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                MeshTop(title, text, color) {
                    if (!s.isHub) Switch(s.running || s.starting, { on -> app.run { turn(on) } }, enabled = s.mayChange && app.busy == null)
                }
                UpdateCard(s.updates, s.mayChange && app.busy == null, { Local.open(RELEASES) }, if (s.updates.can) ({ app.run { update("now") } }) else null)
                if (s.me.version == VERSION && s.updates.version.isEmpty() && s.updates.step.isEmpty()) NewerCard(s.newer, t("Another device of yours has it already.")) { Local.open(RELEASES) }
                if (s.limited) Text(t("This computer is a guest here and reaches only a part of the devices.") + if (s.ends > 0) " " + t("Until %s.", day(s.ends)) else "", style = MaterialTheme.typography.bodySmall)
                Box {
                    MeshMap(s, s.name, Modifier.fillMaxWidth().height(map), chosen) { chosen = if (chosen == it) null else it }
                    if (s.running) Button({ adding = true }, Modifier.align(Alignment.BottomEnd).padding(16.dp), enabled = s.mayChange, colors = ButtonDefaults.buttonColors(Color(0xFFDFF5EC), Color(0xFF0A2721))) {
                        // Next to the details of a device the words would lie on the map.
                        val add = t("Add a device")
                        if (narrow) Text("+", Modifier.semantics { contentDescription = add }, style = MaterialTheme.typography.titleLarge) else Text(add)
                    }
                    if (s.devices.isEmpty() && s.isHub) Text(t("Next, add your phone or your laptop."), Modifier.align(Alignment.BottomStart).padding(24.dp), color = Color(0xFFDFF5EC))
                }
                if (s.devices.count { !it.hub } > ON_WIDE_MAP) {
                    var search by remember { mutableStateOf("") }
                    SearchField(s.devices, search) { search = it }
                    Card(Modifier.fillMaxWidth()) { for (x in found(s.devices, search)) DeviceRow(x, s.running, selected = chosen == x.address) { chosen = x.address } }
                }
                ThroughHomeCard(s, s.mayChange) { what, on -> app.service.use(what, on) }
                if (d == null) FilesCard(app.files, app.saved, null, false, Local.downloads.name, app::stop, { app.run { forget(it.id) } })
            }
        }
        // The last device stays in the closing pane until it is gone.
        var last by remember { mutableStateOf(d) }
        if (d != null) SideEffect { last = d }
        AnimatedVisibility(d != null, enter = if (calm) EnterTransition.None else expandHorizontally(tween(280)) + fadeIn(tween(280)), exit = if (calm) ExitTransition.None else shrinkHorizontally(tween(220)) + fadeOut(tween(160))) {
            Row(Modifier.width(430.dp)) {
                VerticalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                Box(Modifier.fillMaxSize()) {
                    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                        (d ?: last)?.let { x -> key(x.address) { Details(app, s, x) { chosen = null } } }
                    }
                    IconButton({ chosen = null }, Modifier.align(Alignment.TopEnd).padding(12.dp)) { Icon(Signs.close, t("Close the details"), Modifier.size(20.dp)) }
                }
            }
        }
    }
    if (adding) {
        if (s.admin) AddDialog(s, !s.isHub, Local::copy, { adding = false }) { name, pin, access -> app.service.add(name, pin, access) }
        else HowToAllow(s.name) { adding = false }
    }
}

@Composable
private fun Details(app: AppState, s: Status, d: Device, gone: () -> Unit) {
    var removing by remember { mutableStateOf(false) }
    var renaming by remember { mutableStateOf(false) }
    DeviceHead(d, if (s.running) stateText(d) else t("Off"), s.running && d.reachable)
    if (d.waiting > 0) {
        InviteCard(d, s, s.mayChange) { removing = true }
        AccessCard(d, s, !s.isHub, s.mayChange) { rules, pin -> app.service.access(d.name, rules, pin) }
    } else {
        if (s.running) LatencyCard(d.address, d.hub || s.isHub) { withContext(Dispatchers.IO) { app.service.ping(d.address) } }
        WakeCard(d) { app.service.wake(d.name) }
        if (s.running) FilesCard(
            app.files.filter { it.peer == d.name }, app.saved.filter { it.peer == d.name }, { chooseFiles().let { if (it.isNotEmpty()) app.send(d, it) } }, s.mayChange && d.files,
            Local.downloads.name, app::stop, { app.run { forget(it.id) } },
        )
        Card(Modifier.fillMaxWidth()) {
            Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    SelectionContainer(Modifier.weight(1f)) { Fact(t("Address"), d.address) }
                    OutlinedButton({ Local.copy(d.address) }) { Text(t("Copy")) }
                }
                if (d.dns.isNotEmpty()) Row(verticalAlignment = Alignment.CenterVertically) {
                    SelectionContainer(Modifier.weight(1f)) { Fact(t("Name"), d.dns) }
                    if (s.admin) TextButton({ renaming = true }, enabled = s.mayChange) { Text(t("Rename")) }
                    OutlinedButton({ Local.copy(d.dns) }) { Text(t("Copy")) }
                }
                if (d.os.isNotEmpty()) Fact(t("System"), d.os)
                if (d.version.isNotEmpty()) Fact(t("sovmesh version"), d.version)
                Fact(t("Traffic since the start"), t("%s received, %s sent", size(d.received), size(d.sent)))
                if (s.running && d.reachable) EncryptionFact(d, s.key)
                Choice(t("Tell me when it goes offline"), t("After 3 minutes, and when it is back. Only while this app runs."), d.address in app.watched) { app.watch(d.address, it) }
                if (s.isHub) Row(verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f)) {
                        Text(t("May add and remove devices"))
                        Text(if (s.pinSet) t("With the PIN. Turn it off if you lose the device.") else t("With the PIN, which you have to set in the settings first. Turn it off if you lose the device."), style = MaterialTheme.typography.bodySmall)
                    }
                    Switch(d.admin, { on -> app.run { allowManaging(d.name, on) } }, enabled = s.mayChange && app.busy == null)
                }
            }
        }
        AccessCard(d, s, !s.isHub, s.mayChange) { rules, pin -> app.service.access(d.name, rules, pin) }
        if (d.hub) OffersCard(s, true, s.mayChange) { what, on, pin -> app.service.share(what, on, pin) }
        if (s.admin && !d.hub) TextButton({ removing = true }, enabled = s.mayChange) { Text(t("Remove this device"), color = MaterialTheme.colorScheme.error) }
    }
    if (renaming) RenameDialog(d.name, !s.isHub, { renaming = false }) { name, pin -> app.service.rename(d.name, name, pin) }
    if (removing) RemoveDialog(d, !s.isHub, { removing = false }, gone) { pin -> app.service.remove(d.name, pin) }
}

@Composable
private fun Confirm(title: String, text: String, yes: String, close: () -> Unit, action: () -> Unit) = AlertDialog(
    onDismissRequest = close, title = { Text(title) }, text = { Text(text) },
    confirmButton = { Button({ close(); action() }) { Text(yes) } }, dismissButton = { TextButton(close) { Text(t("Cancel")) } },
)

@Composable
private fun SettingsPage(app: AppState, s: Status) = Box(Modifier.fillMaxSize().verticalScroll(rememberScrollState()), Alignment.TopCenter) {
    Column(Modifier.widthIn(max = 760.dp).fillMaxWidth().padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Settings(app, s)
        var checking by remember { mutableStateOf(false) }
        if (!checking) OutlinedButton({ checking = true }, enabled = s.mayChange) { Text(t("Network check and log")) }
        else {
            CheckCard(app.service::check, app.service::report, Local::copy, t("Copy a report"))
            LogCard({ app.service.log() }, Local::copy)
        }
    }
}

@Composable
private fun Settings(app: AppState, s: Status) {
    var leaving by remember { mutableStateOf(false) }
    var renaming by remember { mutableStateOf(false) }
    var newPin by remember { mutableStateOf(false) }
    var start by remember { mutableStateOf(Local.startsWithDesktop) }
    Title(t("Settings"))
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(t("Start sovmesh when I sign in"))
                    Text(t("As a small icon next to the clock. The connection itself always starts with the computer."), style = MaterialTheme.typography.bodySmall)
                }
                Switch(start, { Local.startsWithDesktop = it; start = it }, enabled = Local.canAutostart)
            }
            if (s.isHub) Row(verticalAlignment = Alignment.CenterVertically) {
                Box(Modifier.weight(1f)) { Fact(t("Name of this computer"), s.name + ".mesh") }
                TextButton({ renaming = true }, enabled = s.mayChange) { Text(t("Rename")) }
            }
            if (s.isHub) Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(t("PIN for your devices"))
                    Text(if (s.pinSet) t("Set. Devices need it to add, rename or remove others.") else t("Not set. Only this computer can add devices."), style = MaterialTheme.typography.bodySmall)
                }
                TextButton({ newPin = true }, enabled = s.mayChange) { Text(if (s.pinSet) t("Change") else t("Set a PIN")) }
            }
            if (s.isHub) Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f).padding(end = 12.dp)) {
                    Text(t("Ask a public server for the address"))
                    Text(ASK_SERVER, style = MaterialTheme.typography.bodySmall)
                }
                Switch(s.stun != "none", { on -> app.run { askServer(on) } }, enabled = s.mayChange && app.busy == null)
            }
            if (s.running) Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f).padding(end = 12.dp)) {
                    Text(t("Show the web pages of this computer"))
                    Text(t("sovmesh looks for them by itself, and your other devices find them under Services. Guests see only what they may open."), style = MaterialTheme.typography.bodySmall)
                }
                Switch(s.shows, { on -> app.run { showServices(on) } }, enabled = s.mayChange && app.busy == null)
            }
            LanguageSetting { Words.choice = it; runCatching { Local.language = it } }
            UpdateSetting(s.updates, s.mayChange && app.busy == null) { what -> app.run { update(what) } }
            Fact(t("Version of the service"), s.me.version)
            Text(t("Everything else is on the command line, see: mesh help"), style = MaterialTheme.typography.bodySmall)
        }
    }
    if (s.isHub) OffersCard(s, false, s.mayChange) { what, on, _ -> app.service.share(what, on) }
    TextButton({ leaving = true }, enabled = s.mayChange) { Text(t("Leave this mesh"), color = MaterialTheme.colorScheme.error) }
    if (renaming) RenameDialog(s.name, false, { renaming = false }) { name, _ -> app.service.rename(s.name, name) }
    if (newPin) NewPinDialog({ newPin = false }) { app.service.setPin(it) }
    if (leaving) Confirm(
        t("Leave this mesh?"),
        if (s.isHub) t("This computer is the meeting point. All your devices lose their connection and have to be added again.") else t("This computer loses access to your devices. To come back, it needs a new code."),
        t("Leave"), { leaving = false },
    ) { app.run { leave(); Thread.sleep(3500) } } // the service starts again
}
