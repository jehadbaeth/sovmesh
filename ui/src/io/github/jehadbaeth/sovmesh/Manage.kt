package io.github.jehadbaeth.sovmesh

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
/** No suggestions: names of devices are not words. */
private val PLAIN = KeyboardOptions(autoCorrectEnabled = false, keyboardType = KeyboardType.Ascii)
private const val CODE_LASTS = 15 * 60L

/** What a person typed, as a name the mesh accepts. */
private fun tidy(s: String) = s.lowercase().replace(' ', '-').take(31)

private fun now() = System.currentTimeMillis() / 1000

/** Runs a blocking change, and tells what went wrong in words. */
suspend fun attempt(change: () -> Unit): String? = withContext(Dispatchers.IO) {
    try { change(); null } catch (e: Exception) { (e.message ?: e.toString()).replaceFirstChar { it.uppercase() } }
}

/**
 * Keeps the PIN on a phone behind the fingerprint. The system stores it, and
 * gives it back only after a finger that it knows.
 */
interface PinKeeper {
    val possible: Boolean
    val has: Boolean
    /** Both ask for the finger, and call back on the main thread. Null: cancelled. */
    fun read(done: (String?) -> Unit)
    fun save(pin: String, done: () -> Unit)
    fun forget()
}

val LocalPinKeeper = staticCompositionLocalOf<PinKeeper?> { null }

/** The field for the PIN, or the fingerprint. Never stored by itself, not even while the screen turns. */
@Composable
private fun PinField(pin: String, label: String = t("PIN of your mesh"), set: (String) -> Unit) = OutlinedTextField(
    pin, { set(it.filter { c -> c in '0'..'9' }.take(12)) }, singleLine = true, label = { Text(label) },
    visualTransformation = PasswordVisualTransformation(), keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.NumberPassword),
)

private const val PIN_LENGTH = 6

/** Asks for the PIN of the mesh. [keep] tells whether the finger is to replace it next time. */
@Composable
private fun AskPin(pin: String, keep: Boolean, setKeep: (Boolean) -> Unit, set: (String) -> Unit) {
    val keeper = LocalPinKeeper.current
    PinField(pin, set = set)
    if (keeper == null || !keeper.possible) return
    if (keeper.has) OutlinedButton({ keeper.read { it?.let(set) } }) { Text(if (pin.isEmpty()) t("Use my fingerprint") else t("The PIN is there")) }
    else Tick(keep, t("Next time my fingerprint is enough"), setKeep)
}

/** After a change: keeps a PIN that was right, and drops one that was wrong. */
private fun afterPin(keeper: PinKeeper?, pin: String, keep: Boolean, error: String?) {
    if (keeper == null || pin.isEmpty()) return
    if (error == null && keep && !keeper.has) keeper.save(pin) {}
    if (error != null && error.startsWith("Wrong PIN") && keeper.has) keeper.forget()
}

/**
 * Asks for a name, shows the code, and sees when the new device has joined.
 * [add] gets the name, the PIN and what it may reach, and blocks. The hub itself needs no PIN.
 * [tv] gets the code, and passes it on to a television. [tvSays] is what came of that.
 */
@Composable
fun AddDialog(s: Status, askPin: Boolean, copy: (String) -> Unit, close: () -> Unit, tv: ((String) -> Unit)? = null, tvSays: String = "", add: (String, String, String) -> String) {
    val devices = s.devices
    val keeper = LocalPinKeeper.current
    var keep by remember { mutableStateOf(false) }
    var guest by remember { mutableStateOf<Access?>(null) }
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
        title = { Text(if (code.isEmpty()) t("Add a device") else if (joined != null) t("Done") else t("Scan this code")) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                if (code.isEmpty()) {
                    Text(t("Give it a short name, such as phone or laptop."))
                    OutlinedTextField(name, { name = tidy(it) }, singleLine = true, label = { Text(t("Name")) }, keyboardOptions = PLAIN, isError = name.isNotEmpty() && !goodName.matches(name))
                    if (askPin) AskPin(pin, keep, { keep = it }) { pin = it }
                    if ("rules" in s.can) guest.let { g ->
                        if (g == null) TextButton({ guest = Access(false) }) { Text(t("It belongs to a guest")) } else AccessPicker(g, s, name) { guest = it }
                    }
                    if (busy) LinearProgressIndicator(Modifier.fillMaxWidth())
                    error?.let { Text(say(it), color = MaterialTheme.colorScheme.error) }
                } else if (joined != null) Text(t("%s has joined.", joined.title))
                else Code(code, ends, copy, tv, tvSays)
            }
        },
        confirmButton = {
            if (code.isNotEmpty()) Button(close) { Text(t("Close")) }
            else Button({
                busy = true
                error = null
                scope.launch {
                    var got = ""
                    error = attempt { got = add(name, pin, guest?.toString() ?: "") }
                    afterPin(keeper, pin, keep, error)
                    if (error != null) pin = ""
                    ends = now() + CODE_LASTS
                    code = got
                    busy = false
                }
            }, enabled = goodName.matches(name) && (!askPin || pin.length >= PIN_LENGTH) && !busy) { Text(t("Next")) }
        },
        dismissButton = { if (code.isEmpty()) TextButton(close) { Text(t("Cancel")) } },
    )
}

@Composable
private fun Code(code: String, ends: Long, copy: (String) -> Unit, tv: ((String) -> Unit)?, tvSays: String) {
    var left by remember { mutableStateOf(ends - now()) }
    LaunchedEffect(ends) { while (true) { left = ends - now(); delay(1000) } }
    if (left <= 0) {
        Text(t("This code is too old. Close this and add the device again."))
        return
    }
    Text(t("On the new phone, open sovmesh and scan it:"))
    QrCode(code, Modifier.widthIn(max = 300.dp).fillMaxWidth())
    if (tv != null) {
        OutlinedButton({ tv(code) }, Modifier.fillMaxWidth()) { Text(t("It is a television: scan its code")) }
        if (tvSays.isNotEmpty()) Text(tvSays)
    }
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text(t("On a new computer, choose \"Join with a code\" and paste it."), Modifier.weight(1f))
        TextButton({ copy(code) }) { Text(t("Copy the code")) }
    }
    Text(t("It works once, for %s:%s more minutes. Show it to nobody else.", left / 60, "%02d".format(left % 60)), style = MaterialTheme.typography.bodySmall)
}

@Composable
fun QrCode(text: String, modifier: Modifier) {
    val m = remember(text) { QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, 0, 0, mapOf(EncodeHintType.MARGIN to 3)) }
    Canvas(modifier.aspectRatio(1f).background(Color.White).semantics { contentDescription = t("Code to scan") }) {
        val step = size.width / m.width
        for (y in 0 until m.height) for (x in 0 until m.width)
            if (m.get(x, y)) drawRect(Color.Black, Offset(x * step, y * step), Size(step + 0.5f, step + 0.5f))
    }
}

/** [rename] gets the new name and the PIN, and blocks. */
@Composable
fun RenameDialog(old: String, askPin: Boolean, close: () -> Unit, rename: (String, String) -> Unit) =
    Changing(close, t("Rename"), t("Save"), { it != old && goodName.matches(it) }, old, askPin, rename) { name, set ->
    OutlinedTextField(name, { set(tidy(it)) }, singleLine = true, label = { Text(t("New name")) }, keyboardOptions = PLAIN, suffix = { Text(".mesh") })
}

/** [remove] gets the PIN, and blocks. */
@Composable
fun RemoveDialog(d: Device, askPin: Boolean, close: () -> Unit, gone: () -> Unit, remove: (String) -> Unit) =
    if (d.waiting > 0) Changing(close, t("Withdraw the invitation for %s?", d.name), t("Withdraw"), { true }, "", askPin, { _, pin -> remove(pin) }, gone) { _, _ ->
        Text(t("Its code stops working at once."))
    } else Changing(close, t("Remove %s?", d.title), t("Remove"), { true }, "", askPin, { _, pin -> remove(pin) }, gone) { _, _ ->
        Text(t("It loses access to all your devices at once. To come back, it needs a new code."))
    }

/** An invitation whose code nobody has used yet. It ends by itself. */
@Composable
fun InviteCard(d: Device, s: Status, enabled: Boolean, withdraw: () -> Unit) {
    var left by remember { mutableStateOf(d.waiting - now()) }
    LaunchedEffect(d.waiting) { while (true) { left = d.waiting - now(); delay(1000) } }
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(t("Nobody has used this code yet. It ends by itself in %s min.", (left.coerceAtLeast(0) + 59) / 60))
            Text(t("Did it go to the wrong person? Withdraw it, and the code stops working at once."), style = MaterialTheme.typography.bodySmall)
            if (s.admin) OutlinedButton(withdraw, enabled = enabled) { Text(t("Withdraw this invitation"), color = MaterialTheme.colorScheme.error) }
        }
    }
}

/** Stays open until the change has worked, so that a problem can be read and tried again. */
@Composable
fun Changing(
    close: () -> Unit, title: String, yes: String, ready: (String) -> Boolean, first: String, askPin: Boolean,
    change: (String, String) -> Unit, done: () -> Unit = {}, content: @Composable (String, (String) -> Unit) -> Unit,
) {
    val scope = rememberCoroutineScope()
    val keeper = LocalPinKeeper.current
    var keep by remember { mutableStateOf(false) }
    var text by rememberSaveable { mutableStateOf(first) }
    var pin by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    AlertDialog(
        onDismissRequest = close, title = { Text(title) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                content(text) { text = it }
                if (askPin) AskPin(pin, keep, { keep = it }) { pin = it }
                if (busy) LinearProgressIndicator(Modifier.fillMaxWidth())
                error?.let { Text(say(it), color = MaterialTheme.colorScheme.error) }
            }
        },
        confirmButton = {
            Button({
                busy = true
                error = null
                scope.launch {
                    error = attempt { change(text, pin) }
                    if (askPin) afterPin(keeper, pin, keep, error)
                    if (error != null) pin = ""
                    busy = false
                    if (error == null) { close(); done() }
                }
            }, enabled = ready(text) && (!askPin || pin.length >= PIN_LENGTH) && !busy) { Text(yes) }
        },
        dismissButton = { TextButton(close) { Text(t("Cancel")) } },
    )
}

/** Sets the PIN on the hub. [save] blocks. */
@Composable
fun NewPinDialog(close: () -> Unit, save: (String) -> Unit) {
    var again by remember { mutableStateOf("") }
    var first by remember { mutableStateOf("") }
    Changing(close, t("PIN for your devices"), t("Save"), { first.length >= PIN_LENGTH && first == again }, "", false, { _, _ -> save(first) }) { _, _ ->
        Text(t("Devices that may add and remove others have to enter it each time. After 5 wrong tries they have to wait."))
        PinField(first, t("New PIN, 6 to 12 digits")) { first = it }
        PinField(again, t("Once more")) { again = it }
    }
}

/** Tells how to let a device manage the mesh. [name] is its name in the mesh. */
@Composable
fun HowToAllow(name: String, close: () -> Unit) = AlertDialog(
    onDismissRequest = close, title = { Text(t("Allow it once")) },
    text = {
        Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(t("Devices are added by the computer at home that is always on. It can let this device do that too. Run this there:"))
            SelectionContainer { Text("sudo mesh admin ${name.ifEmpty { "NAME" }}", fontFamily = FontFamily.Monospace) }
            Text(t("If your mesh has no PIN yet, set one there too. This device then asks for it each time:"))
            SelectionContainer { Text("sudo mesh pin", fontFamily = FontFamily.Monospace) }
            Text(t("Take the right back if you lose this device."), style = MaterialTheme.typography.bodySmall)
        }
    },
    confirmButton = { Button(close) { Text(t("Close")) } },
)
