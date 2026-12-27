package io.github.jehadbaeth.sovmesh

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toComposeImageBitmap
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.unit.DpSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.*
import java.io.File
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull

@Composable
fun Theme(dark: Boolean = isSystemInDarkTheme(), content: @Composable () -> Unit) {
    val colors = if (dark) darkColorScheme(
        primary = Color(0xFF7FD1B9), onPrimary = Color(0xFF00382C), secondaryContainer = Color(0xFF23443B), onSecondaryContainer = Color(0xFFCDE8DF),
        background = Color(0xFF111413), surface = Color(0xFF111413), surfaceVariant = Color(0xFF232827),
        surfaceContainerHighest = Color(0xFF232827), surfaceContainerHigh = Color(0xFF232827), surfaceContainer = Color(0xFF1B1F1E),
    ) else lightColorScheme(
        primary = Color(0xFF1F6F5C), secondaryContainer = Color(0xFFCDE8DF), onSecondaryContainer = Color(0xFF07201A),
        background = Color(0xFFF8FAF9), surface = Color(0xFFF8FAF9), surfaceVariant = Color(0xFFE9EEEC),
        surfaceContainerHighest = Color(0xFFE9EEEC), surfaceContainerHigh = Color(0xFFF1F5F3), surfaceContainer = Color(0xFFF1F5F3),
    )
    MaterialTheme(colors) { Surface(content = content) }
}

fun main(args: Array<String>) {
    val wanted = MutableStateFlow(0) // counts the wishes to see the window
    val desktop = Desktop.connect("--hidden" in args, running = ::end) { wanted.update { it + 1 } }
    application {
        val app = remember { AppState(Service()) { title, text -> desktop?.tell(title, text) } }
        var visible by remember { mutableStateOf("--hidden" !in args || desktop?.hasTray != true) }
        val state = rememberWindowState(size = DpSize(980.dp, 720.dp))
        val wish by wanted.collectAsState()
        LaunchedEffect(visible) {
            while (true) {
                app.refresh()
                delay(if (visible) 1000 else 5000)
                // Without an icon there would be no way back to the window.
                if (!visible && desktop?.hasTray != true) visible = true
            }
        }
        var frame by remember { mutableStateOf<java.awt.Window?>(null) }
        // Not inside the window: a hidden window does not run its effects.
        LaunchedEffect(wish) {
            if (wish == 0) return@LaunchedEffect
            visible = true
            state.isMinimized = false
            withTimeoutOrNull(3000) { while (frame?.isShowing != true) delay(20) }
            delay(150) // until the desktop has placed it
            // Desktops do not let a window come forward by itself. This one was asked for.
            frame?.run {
                isAlwaysOnTop = true
                toFront()
                requestFocus()
                delay(200)
                isAlwaysOnTop = false
            }
        }
        val s = app.status
        val title = headline(app).first
        SideEffect { desktop?.show(title, trayMenu(app, s, title, { wanted.update { it + 1 } }, ::exitApplication)) }
        Window(
            onCloseRequest = { if (desktop?.hasTray == true) visible = false else exitApplication() },
            visible = visible, title = "sovmesh", icon = painterResource("icon.png"), state = state,
        ) {
            SideEffect { frame = window }
            Theme { App(app) }
        }
    }
    desktop?.close()
    end()
}

/** At once: the packaged program prints an alarming message when it ends the usual way. */
private fun end() = Runtime.getRuntime().halt(0)

private fun trayMenu(app: AppState, s: Status?, title: String, open: () -> Unit, exit: () -> Unit) = buildList {
    add(Entry(title))
    add(Entry("Open sovmesh", action = open))
    if (s != null && !s.isHub && s.mayChange && s.address.isNotEmpty())
        add(Entry(if (s.running) "Turn off" else "Turn on") { app.run { turn(!s.running) } })
    if (s != null && s.running && s.devices.isNotEmpty())
        add(Entry("Copy a name", s.devices.map { d -> Entry(d.title.ifEmpty { T.HOME }) { Local.copy(d.dns.ifEmpty { d.address }) } }))
    add(Entry())
    add(Entry("Close this app (the connection stays)", action = exit))
}

/** What the window shows. Calls to the service never block the window. */
class AppState(val service: Service, private val downloads: File = Local.downloads, private val tell: (String, String) -> Unit = { _, _ -> }) {
    var status by mutableStateOf<Status?>(null)
    var checked by mutableStateOf(false)
    var busy by mutableStateOf<String?>(null)
    var error by mutableStateOf<String?>(null)

    suspend fun refresh() {
        status = withContext(Dispatchers.IO) { try { service.status() } catch (e: Exception) { null } }
        checked = true
        val s = status ?: return
        for ((d, here) in watch.look(s, watched, System.currentTimeMillis() / 1000))
            tell(d.title, if (here) "It is back." else "It is not reachable any more.")
        arrange(shelf.refreshed(s))
        if (place == null && s.running && !s.starting) place = Place.start(Local.place, s, shelf)
        if (s.mayChange) withContext(Dispatchers.IO) { takeFiles(s) }
    }

    private val watch = Watch()
    var watched by mutableStateOf(Local.watched)
        private set
    fun watch(address: String, on: Boolean) {
        watched = if (on) watched + address else watched - address
        Local.watched = watched
    }

    // --- services

    var shelf by mutableStateOf(Local.shelf)
        private set
    fun arrange(new: Shelf) {
        if (new == shelf) return
        shelf = new
        try { Local.shelf = new } catch (e: java.io.IOException) { error = "The favourites could not be saved: ${e.message}" }
    }
    val pictures = Pictures(service) { org.jetbrains.skia.Image.makeFromEncoded(it).toComposeImageBitmap() }
    var place by mutableStateOf<Place?>(null)
        private set
    fun go(to: Place) {
        place = to
        runCatching { Local.place = to.name }
    }

    // --- files

    var files by mutableStateOf(listOf<Transfer>())
        private set
    val saved = mutableStateListOf<Saved>()
    private val box = FileBox(service)
    private val stopped = java.util.concurrent.ConcurrentHashMap.newKeySet<String>()
    private val saving = java.util.concurrent.atomic.AtomicBoolean()

    private fun takeFiles(s: Status) {
        val all = try { box.refresh(s.filesNr) } catch (e: java.io.IOException) { return }
        files = all.filter { !it.incoming || it.state != "done" }
        val new = all.filter { it.incoming && it.state == "done" }
        if (new.isEmpty() || !saving.compareAndSet(false, true)) return
        scope.launch(Dispatchers.IO) { // a large one takes a while, and the window goes on
            for (t in new) try {
                val f = service.saveFile(t, downloads)
                saved += Saved(f.name, t.peer, t.size) { Local.showFolder(downloads) }
                tell(f.name, "Received from ${t.peer}, in ${downloads.name}.")
            } catch (e: Exception) {
                error = "${t.name} could not be saved into $downloads: ${e.message}"
                delay(30_000)
            }
            saving.set(false)
        }
    }

    /** One after the other, or they would take the bandwidth from each other. */
    fun send(to: Device, list: List<File>) {
        scope.launch(Dispatchers.IO) {
            for (f in list) {
                val key = to.name + "/" + f.name
                stopped -= key
                try {
                    if (!f.isFile) throw ServiceError("this is not a file")
                    service.sendFile(to.name, f) { key in stopped }
                } catch (e: Exception) {
                    if (key !in stopped) error = "${f.name} was not sent. ${e.message}"
                }
            }
        }
    }

    fun stop(t: Transfer) { stopped += t.peer + "/" + t.name }

    // Not tied to a screen: a change often replaces the screen that asked for it.
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    /** Runs one change, then done if it worked. */
    fun run(what: String = "One moment…", done: () -> Unit = {}, change: Service.() -> Unit) {
        if (busy != null) return
        busy = what
        error = null
        scope.launch {
            try {
                withContext(Dispatchers.IO) { service.change() }
                done()
            } catch (e: Exception) {
                error = e.message?.replaceFirstChar { it.uppercase() } ?: e.toString()
            }
            refresh()
            busy = null
        }
    }
}
