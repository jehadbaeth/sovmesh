package io.github.jehadbaeth.homemesh

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.unit.DpSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.*
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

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

fun main(args: Array<String>) = application {
    val app = remember { AppState(Service()) }
    val tray = remember { java.awt.SystemTray.isSupported() }
    var visible by remember { mutableStateOf(!tray || "--hidden" !in args) }
    val icon = painterResource("icon.png")
    LaunchedEffect(visible) {
        while (true) {
            app.refresh()
            delay(if (visible) 1000 else 5000)
        }
    }
    if (tray) {
        val s = app.status
        Tray(icon, tooltip = "homemesh: " + headline(app).first, onAction = { visible = true }) {
            Item(headline(app).first, enabled = false) {}
            Item("Open homemesh") { visible = true }
            if (s != null && !s.isHub && s.mayChange && s.address.isNotEmpty())
                Item(if (s.running) "Turn off" else "Turn on") { app.run { turn(!s.running) } }
            if (s != null && s.running) Menu("Copy an address") {
                for (d in s.devices) Item(d.title.ifEmpty { T.HOME }) { Local.copy(d.address) }
            }
            Separator()
            Item("Close this app (the connection stays)") { exitApplication() }
        }
    }
    Window(
        onCloseRequest = { if (tray) visible = false else exitApplication() }, visible = visible, title = "homemesh", icon = icon,
        state = rememberWindowState(size = DpSize(980.dp, 720.dp)),
    ) { Theme { App(app) } }
}

/** What the window shows. Calls to the service never block the window. */
class AppState(val service: Service) {
    var status by mutableStateOf<Status?>(null)
    var checked by mutableStateOf(false)
    var busy by mutableStateOf<String?>(null)
    var error by mutableStateOf<String?>(null)

    suspend fun refresh() {
        status = withContext(Dispatchers.IO) { try { service.status() } catch (e: Exception) { null } }
        checked = true
    }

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
