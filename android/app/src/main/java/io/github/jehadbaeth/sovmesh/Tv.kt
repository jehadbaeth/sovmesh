package io.github.jehadbaeth.sovmesh

import android.app.UiModeManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.ScrollState
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.animateScrollBy
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.ripple.RippleAlpha
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.scale
import androidx.compose.ui.focus.FocusDirection
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.input.key.*
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

// The app on a television: seen from the sofa and used with the arrows, OK and
// Back. It does what a television needs. Managing devices is for the phone.

internal fun isTv(c: Context) =
    c.getSystemService(UiModeManager::class.java).currentModeType == Configuration.UI_MODE_TYPE_TELEVISION ||
        c.packageManager.hasSystemFeature(PackageManager.FEATURE_LEANBACK)

/** Always dark, as everything on a television. */
@Composable
internal fun TvTheme(content: @Composable () -> Unit) = Look(dark = true, content = content)

/** Televisions cut off the edges. */
private val EDGE = PaddingValues(horizontal = 48.dp, vertical = 28.dp)

/** Something to choose. What the remote control points at is bright and a little bigger. */
@Composable
private fun TvItem(click: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true, hold: (() -> Unit)? = null, content: @Composable RowScope.() -> Unit) {
    var on by remember { mutableStateOf(false) }
    val size by animateFloatAsState(if (on) 1.02f else 1f)
    val c = MaterialTheme.colorScheme
    var held by remember { mutableStateOf(false) }
    val holding = if (hold == null) Modifier else Modifier.onPreviewKeyEvent { e ->
        if (e.key != Key.DirectionCenter && e.key != Key.Enter && e.key != Key.NumPadEnter) return@onPreviewKeyEvent false
        if (e.type == KeyEventType.KeyDown && e.nativeKeyEvent.repeatCount > 0) { if (!held) { held = true; hold() }; true }
        else held.also { if (e.type == KeyEventType.KeyUp) held = false } // its end is no click
    }
    Surface(
        click, modifier.then(holding).onFocusChanged { on = it.isFocused }.fillMaxWidth().scale(size), enabled, RoundedCornerShape(12.dp),
        color = if (on) c.primary else c.surfaceVariant, contentColor = if (on) c.onPrimary else c.onSurface,
        border = if (on) BorderStroke(2.dp, Color.White) else null,
    ) {
        Row(Modifier.padding(horizontal = 20.dp, vertical = 12.dp), verticalAlignment = Alignment.CenterVertically, content = content)
    }
}

@Composable
internal fun TvButton(text: String, modifier: Modifier = Modifier, enabled: Boolean = true, click: () -> Unit) =
    TvItem(click, modifier, enabled) { Text(text, style = MaterialTheme.typography.titleMedium) }

/** The arrows go to the next thing to choose. Where there is none, they scroll, so that all text can be read. */
@Composable
private fun Modifier.tvScroll(state: ScrollState): Modifier {
    val focus = LocalFocusManager.current
    val scope = rememberCoroutineScope()
    return onPreviewKeyEvent { e ->
        val way = when (e.key) { Key.DirectionDown -> 1; Key.DirectionUp -> -1; else -> 0 }
        if (way == 0) return@onPreviewKeyEvent false
        if (e.type == KeyEventType.KeyDown && !focus.moveFocus(if (way > 0) FocusDirection.Down else FocusDirection.Up))
            scope.launch { state.animateScrollBy(way * 260f) }
        true
    }.verticalScroll(state)
}

@Composable
private fun rememberFirst(): FocusRequester {
    val first = remember { FocusRequester() }
    LaunchedEffect(Unit) { runCatching { first.requestFocus() } }
    return first
}

@Composable
internal fun TvApp(s: Status, kept: Kept, joining: Boolean, joinError: String?, problem: String?, join: (String) -> Unit, clearError: () -> Unit, turnOn: () -> Unit) {
    var opened by rememberSaveable { mutableStateOf<String?>(null) }
    var checking by rememberSaveable { mutableStateOf(false) }
    var picture by rememberSaveable { mutableStateOf<String?>(null) }
    val d = s.devices.find { it.address == opened }
    when {
        s.address.isEmpty() || joining -> TvWelcome(joining, joinError, join, clearError)
        picture != null -> TvPicture(picture!!) { picture = null }
        checking -> TvCheck { checking = false }
        d != null -> TvDevice(d, s, kept) { opened = null }
        else -> TvHome(s, kept, problem, turnOn, { checking = true }, { picture = it }) { opened = it }
    }
}

@Composable
private fun TvWelcome(busy: Boolean, error: String?, join: (String) -> Unit, clearError: () -> Unit) {
    val context = LocalContext.current
    val owner = LocalLifecycleOwner.current
    var shown by remember { mutableStateOf<String?>(null) }
    var typing by rememberSaveable { mutableStateOf(false) }
    var code by rememberSaveable { mutableStateOf("") }
    // Only while it can be seen, and again when the television has another address.
    if (!busy) LaunchedEffect(owner) {
        owner.repeatOnLifecycle(Lifecycle.State.STARTED) {
            var last = ""
            var r: mobile.Reception? = null
            try {
                while (true) {
                    val now = withContext(Dispatchers.IO) { Engine.addresses(context) }
                    if (now != last || r == null) {
                        r?.close()
                        last = now
                        r = withContext(Dispatchers.IO) { runCatching { Engine.get(context).receive() }.getOrNull() }
                        shown = r?.text()
                        r?.let { mine -> launch { withContext(Dispatchers.IO) { runCatching { mine.next() }.getOrNull() }?.let(join) } }
                    }
                    delay(2000)
                }
            } finally {
                r?.close()
                shown = null
            }
        }
    }
    Row(Modifier.fillMaxSize().padding(EDGE), horizontalArrangement = Arrangement.spacedBy(48.dp), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(14.dp)) {
            Text(stringResource(R.string.welcome_title), style = MaterialTheme.typography.headlineLarge, fontWeight = FontWeight.SemiBold)
            if (busy) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                    CircularProgressIndicator()
                    Text(stringResource(R.string.joining), style = MaterialTheme.typography.titleLarge)
                }
                return@Column
            }
            if (typing) {
                BackHandler { typing = false; clearError() }
                val first = rememberFirst()
                OutlinedTextField(code, { code = it }, Modifier.fillMaxWidth().focusRequester(first), label = { Text(stringResource(R.string.code_label)) }, maxLines = 4)
                TvButton(stringResource(R.string.join), enabled = code.isNotBlank()) { join(code) }
                TvButton(stringResource(R.string.cancel)) { typing = false; clearError() }
            } else {
                for ((i, t) in listOf(R.string.tv_step1, R.string.tv_step2, R.string.tv_step3).withIndex())
                    Text("${i + 1}.  " + stringResource(t), style = MaterialTheme.typography.titleMedium)
                Text(stringResource(R.string.tv_same), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                TvButton(stringResource(R.string.tv_type), Modifier.focusRequester(rememberFirst())) { typing = true }
            }
            error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
        }
        if (!busy) Box(Modifier.width(320.dp), contentAlignment = Alignment.Center) {
            shown?.let { QrCode(it, Modifier.fillMaxWidth()) } ?: Text(stringResource(R.string.tv_no_net), style = MaterialTheme.typography.titleMedium)
        }
    }
}

@Composable
private fun TvHome(s: Status, kept: Kept, problem: String?, turnOn: () -> Unit, check: () -> Unit, look: (String) -> Unit, open: (String) -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var leaving by remember { mutableStateOf(false) }
    val on = s.running || s.starting
    val (color, title, text) = summary(s)
    val small = MaterialTheme.typography.bodyMedium
    Row(Modifier.fillMaxSize().padding(horizontal = 48.dp), horizontalArrangement = Arrangement.spacedBy(40.dp)) {
        Column(Modifier.weight(0.45f).fillMaxHeight().tvScroll(rememberScrollState()).padding(vertical = 28.dp, horizontal = 6.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(stringResource(R.string.app_name), style = MaterialTheme.typography.titleLarge, color = MaterialTheme.colorScheme.primary)
            Row(verticalAlignment = Alignment.CenterVertically) {
                Dot(color)
                Text(stringResource(title), Modifier.padding(start = 12.dp), style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.SemiBold)
            }
            Text(stringResource(text), style = small)
            problem?.let { Text(it, color = MaterialTheme.colorScheme.error) }
            TvUpdate(s.updates)
            if (s.newer.isNotEmpty() && s.updates.version.isEmpty()) Text(stringResource(R.string.tv_newer, s.newer), style = small, color = MaterialTheme.colorScheme.primary)
            TvButton(stringResource(if (on) R.string.tv_turn_off else R.string.tv_turn_on), Modifier.focusRequester(rememberFirst())) { if (on) MeshService.stop(context) else turnOn() }
            if (s.running) for ((what, name, about) in listOf(
                Triple("internet", R.string.tv_internet, R.string.tv_internet_text), Triple("home", R.string.tv_home, R.string.tv_home_text),
            )) if (what in s.offers || what in s.uses) TvSwitch(stringResource(name), stringResource(about), what in s.uses) { Engine.api(context).use(what, it) }
            if (s.useError.isNotEmpty()) Text(s.useError, color = MaterialTheme.colorScheme.error, style = small)
            TvButton(stringResource(R.string.check), click = check)
            TvButton(stringResource(R.string.leave)) { leaving = true }
        }
        Column(Modifier.weight(0.55f).fillMaxHeight().tvScroll(rememberScrollState()).padding(vertical = 28.dp, horizontal = 6.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (Files.saved.isNotEmpty()) {
                Text(stringResource(R.string.tv_files), style = MaterialTheme.typography.titleMedium)
                for (f in Files.saved.takeLast(5).reversed()) TvItem({ f.picture?.let(look) ?: f.open() }) {
                    Column { Text(f.name, style = MaterialTheme.typography.titleMedium); Text("From ${f.peer}, ${size(f.size)}", style = small) }
                }
            }
            TvPages(kept.shelf.items(s), kept)
            Text(stringResource(R.string.devices), style = MaterialTheme.typography.titleMedium)
            for (d in s.devices) TvItem({ open(d.address) }) {
                Dot(if (s.running && d.reachable) Green else MaterialTheme.colorScheme.outline)
                Column(Modifier.weight(1f).padding(start = 16.dp)) {
                    Text(d.title.ifEmpty { T.HOME }, style = MaterialTheme.typography.titleMedium)
                    Text(if (s.running) stateText(d) else d.address, style = small)
                }
                Text("›", style = MaterialTheme.typography.titleLarge)
            }
            Text(stringResource(R.string.tv_me) + "  ·  " + listOf(s.me.dns, s.address).filter { it.isNotEmpty() }.joinToString("  ·  "), style = small, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
    if (leaving) TvDialog(stringResource(R.string.leave), stringResource(R.string.tv_leave_text), stringResource(R.string.leave), { leaving = false }, careful = true) {
        leaving = false
        MeshService.stop(context)
        scope.launch(Dispatchers.IO) { runCatching { Engine.get(context).leave() } }
    }
}

/** Web pages, the favourites first. Holding OK is the star of the other apps. */
@Composable
private fun TvPages(all: List<Item>, kept: Kept) {
    val context = LocalContext.current
    var says by remember { mutableStateOf("") }
    val shown = all.filter { !it.hidden }
    if (shown.isEmpty()) return
    val many = shown.any { it.address != shown[0].address }
    Text(stringResource(R.string.tv_pages), style = MaterialTheme.typography.titleMedium)
    for (i in shown) key(i.key) {
        // The list follows a page that has just moved to the top, or away from it.
        val view = remember { BringIntoViewRequester() }
        var was by remember { mutableStateOf(i.favourite) }
        LaunchedEffect(i.favourite) { if (was != i.favourite) { was = i.favourite; delay(50); view.bringIntoView() } }
        TvItem({
            runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(i.url))) }.onFailure { says = context.getString(R.string.tv_no_browser, i.url) }
        }, Modifier.bringIntoViewRequester(view), hold = { kept.arrange(kept.shelf.star(i, !i.favourite)) }) {
            Picture(i, kept.pictures, 36.dp)
            Column(Modifier.weight(1f).padding(start = 16.dp)) {
                Text(i.name, style = MaterialTheme.typography.titleMedium, maxLines = 1)
                if (i.up == false) Text("Does not answer", style = MaterialTheme.typography.bodySmall)
                else if (many) Text(i.device, style = MaterialTheme.typography.bodySmall, maxLines = 1)
            }
            if (i.favourite) Icon(Signs.starred, null, Modifier.size(20.dp))
        }
    }
    Text(says.ifEmpty { stringResource(R.string.tv_hold) }, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
}

/** A question. The usual answer comes first, or Cancel if it cannot be undone. */
@Composable
internal fun TvDialog(title: String, text: String, yes: String, close: () -> Unit, careful: Boolean, go: () -> Unit) = AlertDialog(
    onDismissRequest = close, title = { Text(title) }, confirmButton = {},
    text = {
        Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(text)
            val first = Modifier.focusRequester(rememberFirst())
            if (!careful) TvButton(yes, first, click = go)
            TvButton(stringResource(R.string.cancel), if (careful) first else Modifier, click = close)
            if (careful) TvButton(yes, click = go)
        }
    },
)

/** A line that is on or off. [change] blocks, and may fail. */
@Composable
private fun TvSwitch(title: String, text: String, on: Boolean, change: (Boolean) -> Unit) {
    val scope = rememberCoroutineScope()
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(on) { busy = false }
    TvItem({
        if (busy) return@TvItem
        busy = true
        error = null
        scope.launch {
            error = attempt { change(!on) }
            if (error == null) delay(4000)
            busy = false
        }
    }) {
        Column(Modifier.weight(1f).padding(end = 12.dp)) {
            Text(title, style = MaterialTheme.typography.titleMedium)
            Text(text, style = MaterialTheme.typography.bodySmall)
        }
        Text(if (busy) "…" else stringResource(if (on) R.string.tv_yes else R.string.tv_no), style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
    }
    error?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
}

@Composable
private fun TvDevice(d: Device, s: Status, kept: Kept, back: () -> Unit) {
    val context = LocalContext.current
    val owner = LocalLifecycleOwner.current
    val api = remember { Engine.api(context) }
    val results = remember(d.address) { mutableStateListOf<Pong>() }
    val scope = rememberCoroutineScope()
    var says by remember { mutableStateOf("") }
    BackHandler(onBack = back)
    // Nobody wants to press more buttons than needed here, so it measures at once.
    LaunchedEffect(d.address, s.running) {
        if (s.running) owner.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            while (true) {
                results.add(withContext(Dispatchers.IO) { api.ping(d.address) })
                if (results.size > 60) results.removeAt(0)
                delay(1000)
            }
        }
    }
    Row(Modifier.fillMaxSize().padding(horizontal = 48.dp), horizontalArrangement = Arrangement.spacedBy(40.dp)) {
        Column(Modifier.weight(1f).fillMaxHeight().tvScroll(rememberScrollState()).padding(vertical = 28.dp, horizontal = 6.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            TvButton("‹  " + stringResource(R.string.devices), Modifier.focusRequester(rememberFirst()), click = back)
            Row(verticalAlignment = Alignment.CenterVertically) {
                Dot(if (s.running && d.reachable) Green else MaterialTheme.colorScheme.outline)
                Text(d.title.ifEmpty { T.HOME }, Modifier.padding(start = 14.dp), style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.SemiBold)
            }
            Text(if (s.running) stateText(d) else stringResource(R.string.off))
            if (d.wakes) TvButton("Wake it up") { says = "One moment…"; scope.launch { says = attempt { api.wake(d.name) } ?: "The signal was sent." } }
            if (says.isNotEmpty()) Text(says)
            TvPages(kept.shelf.items(s).filter { it.address == d.address }, kept)
        }
        Column(Modifier.weight(1f).fillMaxHeight().verticalScroll(rememberScrollState()).padding(vertical = 28.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            val ms = results.lastOrNull()
            Fact(T.LATENCY, if (ms == null) "…" else ms.ms?.let { "%.1f ms".format(it) + if (d.hub) "" else ", " + if (ms.direct) "direct" else "through home" } ?: "No answer")
            Fact(stringResource(R.string.address), d.address)
            if (d.dns.isNotEmpty()) Fact(stringResource(R.string.mesh_name), d.dns)
            if (d.os.isNotEmpty()) Fact(stringResource(R.string.system), d.os)
            if (d.version.isNotEmpty()) Fact(stringResource(R.string.version), d.version)
            Fact(stringResource(R.string.traffic), stringResource(R.string.traffic_text, size(d.received), size(d.sent)))
            if (s.running && d.reachable) Fact("Encryption", if (d.quantum) QUANTUM else NO_QUANTUM)
        }
    }
}

/** Many televisions have no app that shows a picture. */
@Composable
private fun TvPicture(where: String, back: () -> Unit) {
    val context = LocalContext.current
    var failed by remember { mutableStateOf(false) }
    BackHandler(onBack = back)
    val shown by produceState<android.graphics.Bitmap?>(null, where) {
        value = withContext(Dispatchers.IO) { runCatching { smallPicture(context, Uri.parse(where)) }.getOrNull() }
        failed = value == null
    }
    Box(Modifier.fillMaxSize().background(Color.Black), contentAlignment = Alignment.Center) {
        shown?.let { Image(it.asImageBitmap(), null, Modifier.fillMaxSize(), contentScale = ContentScale.Fit) }
        if (failed) Text(stringResource(R.string.no_viewer))
    }
}

/** Not bigger than a screen, because televisions have little memory, and the right way up. */
private fun smallPicture(c: Context, u: Uri): android.graphics.Bitmap? {
    if (android.os.Build.VERSION.SDK_INT < 28) return c.contentResolver.openInputStream(u)?.use { android.graphics.BitmapFactory.decodeStream(it) }
    return android.graphics.ImageDecoder.decodeBitmap(android.graphics.ImageDecoder.createSource(c.contentResolver, u)) { d, info, _ ->
        val f = minOf(1f, 1920f / info.size.width, 1920f / info.size.height)
        d.setTargetSize((info.size.width * f).toInt().coerceAtLeast(1), (info.size.height * f).toInt().coerceAtLeast(1))
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun TvCheck(back: () -> Unit) {
    val context = LocalContext.current
    val api = remember { Engine.api(context) }
    BackHandler(onBack = back)
    Column(Modifier.fillMaxSize().padding(horizontal = 48.dp).tvScroll(rememberScrollState()).padding(vertical = 28.dp, horizontal = 6.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
        TvButton("‹  " + stringResource(R.string.devices), Modifier.focusRequester(rememberFirst()), click = back)
        CompositionLocalProvider(LocalRippleConfiguration provides RippleConfiguration(Color.White, RippleAlpha(0.6f, 0.6f, 0.6f, 0.6f))) {
            CheckCard(api::check, api::report, null, "")
            LogCard({ api.log() }, null)
        }
    }
}
