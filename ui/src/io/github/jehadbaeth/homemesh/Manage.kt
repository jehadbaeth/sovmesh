package io.github.jehadbaeth.homemesh

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

// Adding, renaming and removing devices, the same on the phone and the computer.

private val goodName = Regex("[a-z0-9][a-z0-9-]{0,30}")
private const val CODE_LASTS = 15 * 60L

/** What a person typed, as a name the mesh accepts. */
private fun tidy(s: String) = s.lowercase().replace(' ', '-').take(31)

private fun now() = System.currentTimeMillis() / 1000

/** Runs a blocking change, and tells what went wrong in words. */
private suspend fun attempt(change: () -> Unit): String? = withContext(Dispatchers.IO) {
    try { change(); null } catch (e: Exception) { (e.message ?: e.toString()).replaceFirstChar { it.uppercase() } }
}

/** Never stored, not even while the screen turns. */
@Composable
private fun PinField(pin: String, label: String = "PIN of your mesh", set: (String) -> Unit) = OutlinedTextField(
    pin, { set(it.filter { c -> c in '0'..'9' }.take(12)) }, singleLine = true, label = { Text(label) },
    visualTransformation = PasswordVisualTransformation(), keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.NumberPassword),
)

private const val PIN_LENGTH = 6

/**
 * Asks for a name, shows the code, and sees when the new device has joined.
 * [add] gets the name and the PIN, and blocks. The hub itself needs no PIN.
 */
@Composable
fun AddDialog(devices: List<Device>, askPin: Boolean, copy: (String) -> Unit, close: () -> Unit, add: (String, String) -> String) {
    var pin by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    var name by rememberSaveable { mutableStateOf("") }
    var code by rememberSaveable { mutableStateOf("") }
    var ends by rememberSaveable { mutableStateOf(0L) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val joined = if (code.isEmpty()) null else devices.find { it.name == name && it.waiting == 0L }
    AlertDialog(
        onDismissRequest = { if (code.isEmpty()) close() }, // a tap beside it must not lose the code
        title = { Text(if (code.isEmpty()) "Add a device" else if (joined != null) "Done" else "Scan this code") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                if (code.isEmpty()) {
                    Text("Give it a short name, such as phone or laptop.")
                    OutlinedTextField(name, { name = tidy(it) }, singleLine = true, label = { Text("Name") }, isError = name.isNotEmpty() && !goodName.matches(name))
                    if (askPin) PinField(pin) { pin = it }
                    if (busy) LinearProgressIndicator(Modifier.fillMaxWidth())
                    error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
                } else if (joined != null) Text("${joined.title} has joined.")
                else Code(code, ends, copy)
            }
        },
        confirmButton = {
            if (code.isNotEmpty()) Button(close) { Text("Close") }
            else Button({
                busy = true
                error = null
                scope.launch {
                    var got = ""
                    error = attempt { got = add(name, pin) }
                    if (error != null) pin = ""
                    ends = now() + CODE_LASTS
                    code = got
                    busy = false
                }
            }, enabled = goodName.matches(name) && (!askPin || pin.length >= PIN_LENGTH) && !busy) { Text("Next") }
        },
        dismissButton = { if (code.isEmpty()) TextButton(close) { Text("Cancel") } },
    )
}

@Composable
private fun Code(code: String, ends: Long, copy: (String) -> Unit) {
    val m = remember(code) { QRCodeWriter().encode(code, BarcodeFormat.QR_CODE, 0, 0, mapOf(EncodeHintType.MARGIN to 3)) }
    var left by remember { mutableStateOf(ends - now()) }
    LaunchedEffect(ends) { while (true) { left = ends - now(); delay(1000) } }
    if (left <= 0) {
        Text("This code is too old. Close this and add the device again.")
        return
    }
    Text("On the new phone, open homemesh and scan it:")
    Canvas(Modifier.widthIn(max = 300.dp).fillMaxWidth().aspectRatio(1f).background(Color.White).semantics { contentDescription = "Code to scan" }) {
        val step = size.width / m.width
        for (y in 0 until m.height) for (x in 0 until m.width)
            if (m.get(x, y)) drawRect(Color.Black, Offset(x * step, y * step), Size(step + 0.5f, step + 0.5f))
    }
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text("On a new computer, choose \"Join with a code\" and paste it.", Modifier.weight(1f))
        TextButton({ copy(code) }) { Text("Copy the code") }
    }
    Text("It works once, for ${left / 60}:${"%02d".format(left % 60)} more minutes. Show it to nobody else.", style = MaterialTheme.typography.bodySmall)
}

/** [rename] gets the new name and the PIN, and blocks. */
@Composable
fun RenameDialog(old: String, askPin: Boolean, close: () -> Unit, rename: (String, String) -> Unit) =
    Changing(close, "Rename", "Save", { it != old && goodName.matches(it) }, old, askPin, rename) { name, set ->
    OutlinedTextField(name, { set(tidy(it)) }, singleLine = true, label = { Text("New name") }, suffix = { Text(".mesh") })
}

/** [remove] gets the PIN, and blocks. */
@Composable
fun RemoveDialog(d: Device, askPin: Boolean, close: () -> Unit, gone: () -> Unit, remove: (String) -> Unit) =
    Changing(close, "Remove ${d.title}?", "Remove", { true }, "", askPin, { _, pin -> remove(pin) }, gone) { _, _ ->
        Text("It loses access to all your devices at once. To come back, it needs a new code.")
    }

/** Stays open until the change has worked, so that a problem can be read and tried again. */
@Composable
private fun Changing(
    close: () -> Unit, title: String, yes: String, ready: (String) -> Boolean, first: String, askPin: Boolean,
    change: (String, String) -> Unit, done: () -> Unit = {}, content: @Composable (String, (String) -> Unit) -> Unit,
) {
    val scope = rememberCoroutineScope()
    var text by rememberSaveable { mutableStateOf(first) }
    var pin by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    AlertDialog(
        onDismissRequest = close, title = { Text(title) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                content(text) { text = it }
                if (askPin) PinField(pin) { pin = it }
                if (busy) LinearProgressIndicator(Modifier.fillMaxWidth())
                error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
            }
        },
        confirmButton = {
            Button({
                busy = true
                error = null
                scope.launch {
                    error = attempt { change(text, pin) }
                    if (error != null) pin = ""
                    busy = false
                    if (error == null) { close(); done() }
                }
            }, enabled = ready(text) && (!askPin || pin.length >= PIN_LENGTH) && !busy) { Text(yes) }
        },
        dismissButton = { TextButton(close) { Text("Cancel") } },
    )
}

/** Sets the PIN on the hub. [save] blocks. */
@Composable
fun NewPinDialog(close: () -> Unit, save: (String) -> Unit) {
    var again by remember { mutableStateOf("") }
    var first by remember { mutableStateOf("") }
    Changing(close, "PIN for your devices", "Save", { first.length >= PIN_LENGTH && first == again }, "", false, { _, _ -> save(first) }) { _, _ ->
        Text("Devices that may add and remove others have to enter it each time. After 5 wrong tries they have to wait.")
        PinField(first, "New PIN, 6 to 12 digits") { first = it }
        PinField(again, "Once more") { again = it }
    }
}

/** Tells how to let a device manage the mesh. [name] is its name in the mesh. */
@Composable
fun HowToAllow(name: String, close: () -> Unit) = AlertDialog(
    onDismissRequest = close, title = { Text("Allow it once") },
    text = {
        Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text("Devices are added by the computer at home that is always on. It can let this device do that too. Run this there:")
            SelectionContainer { Text("sudo mesh admin ${name.ifEmpty { "NAME" }}", fontFamily = FontFamily.Monospace) }
            Text("If your mesh has no PIN yet, set one there too. This device then asks for it each time:")
            SelectionContainer { Text("sudo mesh pin", fontFamily = FontFamily.Monospace) }
            Text("Take the right back if you lose this device.", style = MaterialTheme.typography.bodySmall)
        }
    },
    confirmButton = { Button(close) { Text("Close") } },
)
