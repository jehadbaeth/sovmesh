@file:OptIn(androidx.compose.foundation.layout.ExperimentalLayoutApi::class)

package io.github.jehadbaeth.sovmesh

import android.content.Intent
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.clickable
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import com.journeyapps.barcodescanner.ScanContract
import com.journeyapps.barcodescanner.ScanOptions
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import mobile.Mobile

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        val finger = Finger(this)
        val tv = isTv(this)
        setContent {
            if (tv) TvTheme { Surface(Modifier.fillMaxSize()) { App(true) } }
            else AppTheme { CompositionLocalProvider(LocalPinKeeper provides finger) { Surface(Modifier.fillMaxSize()) { App(false) } } }
        }
    }
}

@Composable
internal fun AppTheme(content: @Composable () -> Unit) {
    val context = LocalContext.current
    val calm = remember { Settings.Global.getFloat(context.contentResolver, Settings.Global.ANIMATOR_DURATION_SCALE, 1f) == 0f }
    Look(calm = calm, content = content)
}

@Composable
private fun App(tv: Boolean) {
    val context = LocalContext.current
    var status by remember { mutableStateOf<Status?>(null) }
    var opened by rememberSaveable { mutableStateOf<String?>(null) }
    var checking by rememberSaveable { mutableStateOf(false) }
    var outside by rememberSaveable { mutableStateOf(false) }
    var explain by rememberSaveable { mutableStateOf(false) }
    var message by remember { mutableStateOf<String?>(null) }
    val kept = remember { Kept(context) }

    // Only while the screen is visible, because each question keeps the phone awake.
    val owner = LocalLifecycleOwner.current
    LaunchedEffect(owner) {
        owner.repeatOnLifecycle(Lifecycle.State.STARTED) {
            while (true) {
                status = withContext(Dispatchers.IO) { Engine.status(context).also { Files.refresh(context, it) } }
                status?.let { kept.arrange(kept.shelf.refreshed(it)) }
                delay(700)
            }
        }
    }

    val denied = t("Without this permission this device cannot connect to your devices.")
    val vpn = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        if (VpnService.prepare(context) == null) MeshService.start(context) else message = denied
    }
    // Without it everything works, only the notification is missing.
    val notify = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        VpnService.prepare(context)?.let { vpn.launch(it) } ?: MeshService.start(context)
    }
    val turnOn = {
        message = null
        if (VpnService.prepare(context) != null) explain = true else MeshService.start(context)
    }
    // Some televisions have no window for this question.
    val noWindow = t("This device has no window to allow a VPN. With a computer it works once with: adb shell appops set io.github.jehadbaeth.sovmesh ACTIVATE_VPN allow")
    val ask = {
        try {
            VpnService.prepare(context)?.let { vpn.launch(it) } ?: MeshService.start(context)
        } catch (e: android.content.ActivityNotFoundException) { message = noWindow }
    }

    // Here and not on the welcome screen, which disappears once the phone has joined.
    val scope = rememberCoroutineScope()
    var joining by remember { mutableStateOf(false) }
    var joinError by remember { mutableStateOf<String?>(null) }
    val notACode = t("This is not a complete sovmesh code. Please copy the whole code.")
    val join: (String) -> Unit = { text ->
        if (!Mobile.looksLikeCode(text)) joinError = notACode
        else {
            joining = true
            joinError = null
            scope.launch {
                joinError = withContext(Dispatchers.IO) {
                    try { Engine.get(context).join(text); null } catch (e: Exception) { e.message ?: e.toString() }
                }
                if (joinError == null) {
                    status = withContext(Dispatchers.IO) { Engine.status(context) }
                    turnOn()
                }
                joining = false
            }
        }
    }

    val s = status ?: return
    val problem = message ?: Engine.lastError?.let { t("Could not start: %s", say(it)) } ?: Files.problem
    if (tv) TvApp(s, kept, joining, joinError, problem, join, { joinError = null }, turnOn)
    else Box(Modifier.fillMaxSize().safeDrawingPadding()) {
        if (s.address.isEmpty() || joining) Welcome(joining, joinError, join) { joinError = null }
        else {
            val d = s.devices.find { it.address == opened }
            if (outside) OutsideScreen { outside = false }
            else if (checking) CheckScreen { checking = false }
            else if (d != null) DeviceScreen(d, s) { opened = null }
            else {
                SideEffect { kept.start(s) }
                Frame(kept.place ?: Place.DEVICES, false, kept::go) {
                    when (it) {
                        Place.SERVICES -> ServicesPage(s, kept.shelf, kept.pictures, "", kept::arrange, { copy(context, "sovmesh", it) }, kept::open)
                        Place.DEVICES -> Home(s, problem, turnOn) { opened = it }
                        Place.SETTINGS -> SettingsScreen(s, { checking = true }) { outside = true }
                    }
                }
            }
        }
    }
    val go = {
        explain = false
        if (Build.VERSION.SDK_INT >= 33 && !tv) notify.launch(android.Manifest.permission.POST_NOTIFICATIONS) else ask()
    }
    if (explain && tv) TvDialog(t("One more step"), t("Android will ask whether sovmesh may set up a VPN. Only traffic between your own devices uses it. Everything else stays as it is."), t("Continue"), { explain = false }, false, go)
    else if (explain) AlertDialog(
        onDismissRequest = { explain = false },
        title = { Text(t("One more step")) },
        text = { Text(t("Android will ask whether sovmesh may set up a VPN. Only traffic between your own devices uses it. Everything else stays as it is.")) },
        confirmButton = {
            Button(go) { Text(t("Continue")) }
        },
        dismissButton = { TextButton({ explain = false }) { Text(t("Cancel")) } },
    )
}

@Composable
private fun Welcome(busy: Boolean, error: String?, join: (String) -> Unit, clearError: () -> Unit) {
    var typing by rememberSaveable { mutableStateOf(false) }
    var code by rememberSaveable { mutableStateOf("") }
    val scanner = rememberLauncherForActivityResult(ScanContract()) { r -> r.contents?.let { join(it) } }
    val prompt = t("Point the camera at the code on your computer")

    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(24.dp),
        verticalArrangement = Arrangement.spacedBy(20.dp),
    ) {
        Spacer(Modifier.height(24.dp))
        Text(t("Your devices, together"), style = MaterialTheme.typography.headlineLarge, fontWeight = FontWeight.SemiBold)
        Text(t("Reach your computers at home from anywhere, as if you were sitting next to them. The connection is encrypted and goes through nobody else's server."), style = MaterialTheme.typography.bodyLarge)
        Card(Modifier.fillMaxWidth()) {
            Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text("1.  " + t("On a device that is already in your mesh, choose “Add a device”. Or run this on your computer at home:"))
                SelectionContainer {
                    Text("sudo mesh add phone", fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.titleMedium)
                }
                Text("2.  " + t("Scan the code here within 15 minutes."))
            }
        }
        error?.let { Text(say(it), color = MaterialTheme.colorScheme.error) }
        if (busy) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                CircularProgressIndicator()
                Text(t("Connecting to your home…"))
            }
        } else if (typing) {
            OutlinedTextField(code, { code = it }, Modifier.fillMaxWidth(), label = { Text(t("Code, begins with mesh1-")) })
            FlowRow(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                Button({ join(code) }, enabled = code.isNotBlank()) { Text(t("Join")) }
                TextButton({ typing = false; clearError() }) { Text(t("Cancel")) }
            }
        } else {
            Button(
                { scanner.launch(ScanOptions().setDesiredBarcodeFormats(ScanOptions.QR_CODE).setPrompt(prompt).setBeepEnabled(false)) },
                Modifier.fillMaxWidth().heightIn(min = 56.dp),
            ) { Text(t("Scan the code"), style = MaterialTheme.typography.titleMedium) }
            TextButton({ typing = true }, Modifier.align(Alignment.CenterHorizontally)) { Text(t("Paste the code instead")) }
        }
    }
}

@Composable
private fun Home(s: Status, problem: String?, turnOn: () -> Unit, open: (String) -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var adding by rememberSaveable { mutableStateOf(false) }
    var search by rememberSaveable { mutableStateOf("") }
    val (color, title, text) = summary(s)
    // The code is kept, because the scanner is another screen.
    var forTv by rememberSaveable { mutableStateOf("") }
    var tvSays by remember { mutableStateOf("") }
    val tvPrompt = t("Point the camera at the code on the television")
    val tvHasIt = t("The television has it and is joining now.")
    val scanTv = rememberLauncherForActivityResult(ScanContract()) { r ->
        r.contents?.let { shown -> scope.launch { tvSays = attempt { Engine.get(context).handOver(shown, forTv) }?.let(::say) ?: tvHasIt } }
    }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        MeshTop(title, text, color) { Switch(s.running || s.starting, { if (it) turnOn() else MeshService.stop(context) }) }
        problem?.let { Text(it, color = MaterialTheme.colorScheme.error) }
        UpdateHere(s, Modifier.fillMaxWidth())
        if (s.updates.version.isEmpty() && s.updates.step.isEmpty()) NewerCard(s.newer, t("Another device of yours has it already.")) { runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, android.net.Uri.parse(RELEASES))) } }
        if (s.limited) Text(t("This phone is a guest here and reaches only a part of the devices.") + if (s.ends > 0) " " + t("Until %s.", day(s.ends)) else "", style = MaterialTheme.typography.bodySmall)
        MeshMap(s, s.name, Modifier.fillMaxWidth().height(420.dp), open = open)
        if (s.running) Button({ adding = true }, Modifier.fillMaxWidth().heightIn(min = 48.dp)) { Text(t("Add a device")) }
        if (s.devices.count { !it.hub } > ON_NARROW_MAP) {
            SearchField(s.devices, search) { search = it }
            Card(Modifier.fillMaxWidth()) { for (d in found(s.devices, search)) DeviceRow(d, s.running) { open(d.address) } }
        }
        ThroughHomeCard(s, true) { what, on -> Engine.api(context).use(what, on) }
        FilesCard(Files.all, Files.saved, null, false, t("Downloads"), Files::stop, { scope.launch(Dispatchers.IO) { runCatching { Engine.api(context).forget(it.id) } } })
    }
    if (adding) {
        if (s.admin) AddDialog(s, true, { copy(context, "sovmesh", it) }, { adding = false; tvSays = "" }, {
            forTv = it
            tvSays = ""
            scanTv.launch(ScanOptions().setDesiredBarcodeFormats(ScanOptions.QR_CODE).setPrompt(tvPrompt).setBeepEnabled(false))
        }, tvSays) { name, pin, access -> Engine.api(context).add(name, pin, access) }
        else HowToAllow(s.name) { adding = false }
    }
}

@Composable
private fun SettingsScreen(s: Status, check: () -> Unit, outside: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var leaving by remember { mutableStateOf(false) }
    var always by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Text(Place.SETTINGS.title, style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.SemiBold)
        Card(Modifier.fillMaxWidth()) {
            for ((text, act) in listOf<Pair<String, () -> Unit>>(t("Keep it on all the time") to { always = true }, t("Apps that stay outside") to outside, t("Network check and log") to check)) {
                Text(text, Modifier.fillMaxWidth().clickable(onClick = act).padding(20.dp))
                HorizontalDivider()
            }
            Box(Modifier.padding(20.dp)) { LanguageSetting { Language.choose(context, it) } }
            HorizontalDivider()
            Box(Modifier.padding(20.dp)) { UpdateSetting(s.updates, true) { what -> scope.launch(Dispatchers.IO) { runCatching { Engine.api(context).update(what) } } } }
            HorizontalDivider()
            Box(Modifier.padding(20.dp)) { Fact(t("sovmesh version"), s.me.version) }
        }
        TextButton({ leaving = true }) { Text(t("Leave this mesh"), color = MaterialTheme.colorScheme.error) }
    }
    if (always) AlertDialog(
        onDismissRequest = { always = false },
        title = { Text(t("Keep it on all the time")) }, text = { Text(t("Android starts it with the phone. Tap the gear next to sovmesh and choose “Always-on VPN”. Leave “Block connections without VPN” off.")) },
        confirmButton = { Button({ always = false; context.startActivity(Intent(Settings.ACTION_VPN_SETTINGS)) }) { Text(t("Continue")) } },
        dismissButton = { TextButton({ always = false }) { Text(t("Cancel")) } },
    )
    if (leaving) AlertDialog(
        onDismissRequest = { leaving = false },
        title = { Text(t("Leave this mesh")) }, text = { Text(t("This phone loses access to your devices. To come back, you need a new code.")) },
        confirmButton = {
            Button({
                leaving = false
                MeshService.stop(context)
                scope.launch(Dispatchers.IO) { runCatching { Engine.get(context).leave(); Finger.clear(context) } }
            }) { Text(t("Leave this mesh")) }
        },
        dismissButton = { TextButton({ leaving = false }) { Text(t("Cancel")) } },
    )
}

/** The state in one colour, one word and one sentence. */
@Composable
internal fun summary(s: Status): Triple<Color, String, String> = when {
    s.starting -> Triple(Amber, t("Starting…"), t("The network is being set up."))
    !s.running -> Triple(MaterialTheme.colorScheme.outline, t("Off"), t("Turn it on to reach your devices."))
    s.homeOk -> Triple(Green, t("Connected"), t("You can reach your devices."))
    s.devices.any { it.state == "direct" } -> Triple(Amber, t("Home not reachable"), t("Your direct connections go on working."))
    else -> Triple(Amber, t("Looking for your home…"), t("This can take a few seconds. If it stays like this, check that the computer at home is on and has internet."))
}

@Composable
private fun CheckScreen(back: () -> Unit) {
    val context = LocalContext.current
    val api = remember { Engine.api(context) }
    androidx.activity.compose.BackHandler(onBack = back)
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        TextButton(back) { Text("‹  " + Place.SETTINGS.title) }
        CheckCard(api::check, api::report, { text ->
            val send = Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, text.takeLast(200_000))
            context.startActivity(Intent.createChooser(send, null))
        }, t("Share a report"))
        LogCard({ api.log() }) { copy(context, "sovmesh", it.takeLast(200_000)) }
    }
}
