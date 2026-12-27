package io.github.jehadbaeth.sovmesh

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.*
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.gestures.detectDragGesturesAfterLongPress
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.grid.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.pointer.PointerInputChange
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.toOffset
import androidx.compose.ui.unit.toSize
import androidx.compose.ui.zIndex

private val StarColour = Color(0xFFE09A1A)

/**
 * All web pages on the devices. Favourites are large and on top, a star moves a
 * page there. [keyboard] names the key for shortcuts, or is empty on a phone.
 */
@Composable
fun ServicesPage(s: Status, shelf: Shelf, pictures: Pictures, keyboard: String, change: (Shelf) -> Unit, copy: (String) -> Unit, open: (Item) -> Unit) {
    var text by rememberSaveable { mutableStateOf("") }
    var showHidden by rememberSaveable { mutableStateOf(false) }
    var adding by rememberSaveable { mutableStateOf(false) }
    var renaming by remember { mutableStateOf<Item?>(null) }
    val all = shelf.items(s)
    val shown = all.search(text)
    val favourites = shown.filter { it.favourite }
    val others = shown.filter { !it.favourite }
    val now by rememberUpdatedState(shelf)
    val calm = LocalCalm.current
    val grid = rememberLazyGridState()
    val drag = remember { Dragging(grid) }
    val field = remember { FocusRequester() }
    if (keyboard.isNotEmpty()) LaunchedEffect(Unit) { runCatching { field.requestFocus() } }

    LazyVerticalGrid(
        GridCells.Adaptive(150.dp),
        Modifier.fillMaxSize().onPreviewKeyEvent { e ->
            val held = if (keyboard == "⌘") e.isMetaPressed else e.isCtrlPressed
            if (keyboard.isEmpty() || !held || e.type != KeyEventType.KeyDown || e.key !in NUMBERS) false
            else { favourites.getOrNull(NUMBERS.indexOf(e.key))?.let(open); true }
        },
        state = grid, contentPadding = PaddingValues(20.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp), verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        val wide: LazyGridItemSpanScope.() -> GridItemSpan = { GridItemSpan(maxLineSpan) }
        item("title", wide) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(t("Services"), style = MaterialTheme.typography.headlineMedium)
                    Text(sentence(s, all), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                TextButton({ adding = true }, enabled = s.devices.isNotEmpty() || s.isHub) { Text(t("Add a page")) }
            }
        }
        if (all.isNotEmpty()) item("search", wide) {
            OutlinedTextField(
                text, { text = it }, Modifier.fillMaxWidth().focusRequester(field), singleLine = true, shape = RoundedCornerShape(14.dp),
                placeholder = { Text(all.count { !it.hidden }.let { if (it == 1) t("Search") else tn("Search %s service", "Search %s services", it.toLong()) }) }, leadingIcon = { Icon(Signs.search, null) },
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Go),
                keyboardActions = KeyboardActions { if (text.isNotBlank()) shown.firstOrNull()?.let(open) },
            )
        }
        if (favourites.isEmpty() && others.isNotEmpty() && text.isBlank()) item("hint", wide) {
            Text(t("Tap the star of a page to keep it up here."), (if (calm) Modifier else Modifier.animateItem()), color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        if (favourites.isNotEmpty()) item("favourites", wide) { Heading(t("Favourites"), (if (calm) Modifier else Modifier.animateItem())) }
        items(favourites, { it.key }) { i ->
            val held = drag.key == i.key
            val nr = favourites.indexOf(i)
            Tile(
                i, pictures, if (keyboard.isNotEmpty() && nr < 9) "$keyboard ${nr + 1}" else t("Port %s", i.page.port),
                // The one in the hand follows the hand, the others make room.
                (if (held) Modifier.zIndex(1f).graphicsLayer { translationX = drag.by.x; translationY = drag.by.y; scaleX = 1.05f; scaleY = 1.05f } else (if (calm) Modifier else Modifier.animateItem())),
                if (text.isNotBlank()) Modifier else Modifier.pointerInput(i.key) {
                    val move = { p: PointerInputChange, by: Offset ->
                        p.consume()
                        drag.move(by, now.favourites) { to -> change(now.move(i.key, to)) }
                    }
                    if (keyboard.isEmpty()) detectDragGesturesAfterLongPress({ drag.start(i.key) }, drag::end, drag::end, move)
                    else detectDragGestures({ drag.start(i.key) }, drag::end, drag::end, move)
                },
                { open(i) }, { change(now.star(i, false)) },
            ) { Menu(i, now, change, copy) { renaming = i } }
        }
        if (others.isNotEmpty()) item("others", wide) { Heading(if (text.isBlank()) t("All others") else t("Found"), (if (calm) Modifier else Modifier.animateItem())) }
        val computers = others.groupBy { it.address }
        for ((address, list) in if (text.isBlank()) computers else mapOf("" to others)) {
            if (text.isBlank() && computers.size > 1) item("on $address", wide) {
                Text(if (address == s.address) t("This computer") else list[0].device.ifEmpty { address }, (if (calm) Modifier else Modifier.animateItem()).padding(start = 12.dp), style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
            }
            items(list, { it.key }, { wide() }) { i ->
                Line(i, pictures, text.isNotBlank() && s.devices.size > 1, (if (calm) Modifier else Modifier.animateItem()), { open(i) }, { change(now.star(i, true)) }) { Menu(i, now, change, copy) { renaming = i } }
            }
        }
        if (shown.isEmpty() && text.isNotBlank()) item("nothing", wide) { Text(t("Nothing fits to “%s”.", text.trim())) }
        val hidden = all.filter { it.hidden }
        if (hidden.isNotEmpty() && text.isBlank()) {
            item("hidden", wide) { Row((if (calm) Modifier else Modifier.animateItem())) { TextButton({ showHidden = !showHidden }) { Text(if (showHidden) t("Close the hidden ones") else tn("%s hidden", "%s hidden", hidden.size.toLong())) } } }
            if (showHidden) items(hidden, { "hidden " + it.key }, { wide() }) { i ->
                Row((if (calm) Modifier else Modifier.animateItem()).padding(horizontal = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text(i.name, Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
                    TextButton({ change(now.hide(i.key, false)) }) { Text(t("Show again")) }
                }
            }
        }
    }
    renaming?.let { i -> RenamePage(i, { renaming = null }) { change(now.rename(i.key, it)) } }
    if (adding) AddPage(s, { adding = false }) { address, page -> change(now.add(address, page)) }
}

private val NUMBERS = listOf(Key.One, Key.Two, Key.Three, Key.Four, Key.Five, Key.Six, Key.Seven, Key.Eight, Key.Nine)

private fun sentence(s: Status, all: List<Item>): String = when {
    !s.running -> t("sovmesh is off. Turn it on under Devices to open these.")
    s.starting -> t("The network is being set up.")
    !s.isHub && !s.homeOk -> t("Your home is not reachable now.")
    all.isEmpty() -> t("Your computers look for their web pages by themselves. What they find appears here.")
    else -> all.count { it.favourite && it.up == false }.let { if (it == 0) t("Web pages on your own devices") else tn("%s favourite does not answer", "%s favourites do not answer", it.toLong()) }
}

@Composable
private fun Heading(text: String, modifier: Modifier) = Text(text, modifier.padding(top = 8.dp), style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)

@Composable
private fun Star(on: Boolean, name: String, click: () -> Unit) = IconButton(click, Modifier.size(40.dp)) {
    val colour by animateColorAsState(if (on) StarColour else MaterialTheme.colorScheme.outline)
    Icon(if (on) Signs.starred else Signs.star, if (on) t("Remove %s from the favourites", name) else t("Make %s a favourite", name), Modifier.size(20.dp), tint = colour)
}

@Composable
private fun Tile(i: Item, pictures: Pictures, small: String, modifier: Modifier, grip: Modifier, open: () -> Unit, unstar: () -> Unit, menu: @Composable () -> Unit) {
    val strength by animateFloatAsState(if (i.up == false) 0.5f else 1f)
    Box(modifier.height(128.dp).clip(RoundedCornerShape(18.dp)).background(MaterialTheme.colorScheme.surfaceContainerHighest).clickable(onClickLabel = t("Open"), onClick = open).then(grip)) {
        Column(Modifier.fillMaxSize().padding(14.dp), verticalArrangement = Arrangement.SpaceBetween) {
            Box(Modifier.alpha(strength)) { Picture(i, pictures, 44.dp) }
            Column {
                Text(i.name, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text(if (i.up == false) t("Does not answer") else small, style = MaterialTheme.typography.bodySmall, color = if (i.up == false) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1)
            }
        }
        Row(Modifier.align(Alignment.TopEnd).padding(2.dp)) { menu(); Star(true, i.name, unstar) }
    }
}

@Composable
private fun Line(i: Item, pictures: Pictures, device: Boolean, modifier: Modifier, open: () -> Unit, star: () -> Unit, menu: @Composable () -> Unit) = Row(
    modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(MaterialTheme.colorScheme.surfaceContainer).clickable(onClickLabel = t("Open"), onClick = open).padding(start = 12.dp, end = 4.dp, top = 6.dp, bottom = 6.dp),
    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp),
) {
    Picture(i, pictures, 34.dp)
    Column(Modifier.weight(1f)) {
        Text(i.name, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
        Text(if (i.up == false) t("Does not answer") else if (i.closed) t("Port %s, only on this computer. Its firewall keeps your other devices out.", i.page.port) else (if (device && i.device.isNotEmpty()) t("%s, port %s", i.device, i.page.port) else t("Port %s", i.page.port)), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1)
    }
    Row { menu(); Star(false, i.name, star) }
}

@Composable
private fun Menu(i: Item, shelf: Shelf, change: (Shelf) -> Unit, copy: (String) -> Unit, rename: () -> Unit) = Box {
    var on by remember { mutableStateOf(false) }
    IconButton({ on = true }, Modifier.size(40.dp)) { Icon(Signs.more, t("More about %s", i.name), Modifier.size(20.dp), tint = MaterialTheme.colorScheme.outline) }
    DropdownMenu(on, { on = false }) {
        @Composable
        fun entry(text: String, act: () -> Unit) = DropdownMenuItem({ Text(text) }, { on = false; act() })
        entry(t("Rename"), rename)
        entry(t("Copy the address")) { copy(i.url) }
        // The same as dragging, for those who cannot drag.
        val at = shelf.favourites.indexOf(i.key)
        if (at > 0) entry(t("Move forward")) { change(shelf.move(i.key, shelf.favourites[at - 1])) }
        if (at >= 0 && at < shelf.favourites.lastIndex) entry(t("Move back")) { change(shelf.move(i.key, shelf.favourites[at + 1])) }
        if (i.own) entry(t("Remove")) { change(shelf.forget(i.key)) } else entry(t("Hide")) { change(shelf.hide(i.key, true)) }
    }
}

/** A favourite in the hand of a person. */
private class Dragging(private val grid: LazyGridState) {
    var key by mutableStateOf<String?>(null)
        private set
    var by by mutableStateOf(Offset.Zero)
        private set

    fun start(k: String) { key = k; by = Offset.Zero }
    fun end() { key = null; by = Offset.Zero }

    fun move(more: Offset, order: List<String>, swap: (String) -> Unit) {
        by += more
        val seen = grid.layoutInfo.visibleItemsInfo.filter { it.key in order }
        // Until the grid has drawn the last change, its places are old.
        if (seen.map { it.key } != order.filter { k -> seen.any { it.key == k } }) return
        val me = seen.firstOrNull { it.key == key } ?: return
        val middle = me.offset.toOffset() + by + Offset(me.size.width / 2f, me.size.height / 2f)
        val to = seen.firstOrNull { it.key != key && androidx.compose.ui.geometry.Rect(it.offset.toOffset(), it.size.toSize()).contains(middle) } ?: return
        by += me.offset.toOffset() - to.offset.toOffset()
        swap(to.key as String)
    }
}

@Composable
private fun RenamePage(i: Item, close: () -> Unit, save: (String) -> Unit) {
    var name by rememberSaveable { mutableStateOf(i.name) }
    AlertDialog(
        onDismissRequest = close, title = { Text(t("Rename")) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedTextField(name, { name = it.take(60) }, singleLine = true, label = { Text(t("Name")) })
                Text(t("Only on this device. Empty brings back “%s”.", i.page.name), style = MaterialTheme.typography.bodySmall)
            }
        },
        confirmButton = { Button({ save(if (name.trim() == i.page.name) "" else name); close() }) { Text(t("Save")) } },
        dismissButton = { TextButton(close) { Text(t("Cancel")) } },
    )
}

@Composable
private fun AddPage(s: Status, close: () -> Unit, save: (String, Shortcut) -> Unit) {
    val devices = (if (s.isHub) listOf(s.me.copy(address = s.address)) else listOf()) + s.devices.filter { it.waiting == 0L }
    var on by rememberSaveable { mutableStateOf(devices.firstOrNull()?.address.orEmpty()) }
    var name by rememberSaveable { mutableStateOf("") }
    var port by rememberSaveable { mutableStateOf("") }
    var secure by rememberSaveable { mutableStateOf(false) }
    val nr = port.trim().toIntOrNull()?.takeIf { it in 1..65535 }
    val chosen = devices.firstOrNull { it.address == on }
    AlertDialog(
        onDismissRequest = close, title = { Text(t("Add a page")) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(t("For a web page that was not found by itself, on any of your devices."), style = MaterialTheme.typography.bodySmall)
                if (devices.size > 1) for (d in devices) Row(Modifier.fillMaxWidth().clickable { on = d.address }, verticalAlignment = Alignment.CenterVertically) {
                    RadioButton(on == d.address, { on = d.address })
                    Text(d.title.ifEmpty { T.HOME })
                }
                OutlinedTextField(name, { name = it.take(60) }, singleLine = true, label = { Text(t("Name of the page")) })
                OutlinedTextField(port, { port = it }, singleLine = true, label = { Text(t("Port, the number after the colon")) }, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number))
                Tick(secure, t("Uses https")) { secure = it }
            }
        },
        confirmButton = { Button({ save(on, Shortcut(name.trim().ifEmpty { chosen!!.title.ifEmpty { T.HOME } }, nr!!, secure)); close() }, enabled = nr != null && chosen != null) { Text(t("Save")) } },
        dismissButton = { TextButton(close) { Text(t("Cancel")) } },
    )
}
