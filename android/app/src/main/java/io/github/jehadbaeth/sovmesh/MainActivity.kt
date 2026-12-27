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
import androidx.compose.ui.res.stringResource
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
    val dark = isSystemInDarkTheme()
    val context = LocalContext.current
    val colors = when {
        Build.VERSION.SDK_INT >= 31 -> if (dark) dynamicDarkColorScheme(context) else dynamicLightColorScheme(context)
        dark -> darkColorScheme(primary = Color(0xFF7FD1B9))
        else -> lightColorScheme(primary = Color(0xFF1F6F5C))
    }
    MaterialTheme(colors, content = content)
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

    val denied = stringResource(R.string.permission_denied)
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
    val noWindow = stringResource(R.string.no_vpn_window)
    val ask = {
        try {
            VpnService.prepare(context)?.let { vpn.launch(it) } ?: MeshService.start(context)
        } catch (e: android.content.ActivityNotFoundException) { message = noWindow }
    }

    // Here and not on the welcome screen, which disappears once the phone has joined.
    val scope = rememberCoroutineScope()
    var joining by remember { mutableStateOf(false) }
    var joinError by remember { mutableStateOf<String?>(null) }
    val notACode = stringResource(R.string.not_a_code)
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
    val problem = message ?: Engine.lastError?.let { stringResource(R.string.failed, it) } ?: Files.problem
    if (tv) TvApp(s, joining, joinError, problem, join, { joinError = null }, turnOn)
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
    if (explain && tv) TvDialog(stringResource(R.string.permission_title), stringResource(R.string.permission_text), stringResource(R.string.ok), { explain = false }, false, go)
    else if (explain) AlertDialog(
        onDismissRequest = { explain = false },
        title = { Text(stringResource(R.string.permission_title)) },
        text = { Text(stringResource(R.string.permission_text)) },
        confirmButton = {
            Button(go) { Text(stringResource(R.string.ok)) }
        },
        dismissButton = { TextButton({ explain = false }) { Text(stringResource(R.string.cancel)) } },
    )
}

@Composable
private fun Welcome(busy: Boolean, error: String?, join: (String) -> Unit, clearError: () -> Unit) {
    var typing by rememberSaveable { mutableStateOf(false) }
    var code by rememberSaveable { mutableStateOf("") }
    val scanner = rememberLauncherForActivityResult(ScanContract()) { r -> r.contents?.let { join(it) } }
    val prompt = stringResource(R.string.scan_prompt)

    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(24.dp),
        verticalArrangement = Arrangement.spacedBy(20.dp),
    ) {
        Spacer(Modifier.height(24.dp))
        Text(stringResource(R.string.welcome_title), style = MaterialTheme.typography.headlineLarge, fontWeight = FontWeight.SemiBold)
        Text(stringResource(R.string.welcome_text), style = MaterialTheme.typography.bodyLarge)
        Card(Modifier.fillMaxWidth()) {
            Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text("1.  " + stringResource(R.string.step1))
                SelectionContainer {
                    Text(stringResource(R.string.step1_command), fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.titleMedium)
                }
                Text("2.  " + stringResource(R.string.step2))
            }
        }
        error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
        if (busy) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                CircularProgressIndicator()
                Text(stringResource(R.string.joining))
            }
        } else if (typing) {
            OutlinedTextField(code, { code = it }, Modifier.fillMaxWidth(), label = { Text(stringResource(R.string.code_label)) })
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                Button({ join(code) }, enabled = code.isNotBlank()) { Text(stringResource(R.string.join)) }
                TextButton({ typing = false; clearError() }) { Text(stringResource(R.string.cancel)) }
            }
        } else {
            Button(
                { scanner.launch(ScanOptions().setDesiredBarcodeFormats(ScanOptions.QR_CODE).setPrompt(prompt).setBeepEnabled(false)) },
                Modifier.fillMaxWidth().heightIn(min = 56.dp),
            ) { Text(stringResource(R.string.scan), style = MaterialTheme.typography.titleMedium) }
            TextButton({ typing = true }, Modifier.align(Alignment.CenterHorizontally)) { Text(stringResource(R.string.type_code)) }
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
    val tvPrompt = stringResource(R.string.scan_tv)
    val tvHasIt = stringResource(R.string.tv_has_it)
    val scanTv = rememberLauncherForActivityResult(ScanContract()) { r ->
        r.contents?.let { shown -> scope.launch { tvSays = attempt { Engine.get(context).handOver(shown, forTv) } ?: tvHasIt } }
    }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Card(Modifier.fillMaxWidth()) {
            Row(Modifier.padding(20.dp), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f).padding(end = 12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Dot(color)
                        Text(stringResource(title), Modifier.padding(start = 10.dp), style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.SemiBold)
                    }
                    Text(stringResource(text), style = MaterialTheme.typography.bodyMedium)
                }
                Switch(s.running || s.starting, { if (it) turnOn() else MeshService.stop(context) })
            }
        }
        problem?.let { Text(it, color = MaterialTheme.colorScheme.error) }
        NewerCard(s.newer, stringResource(R.string.newer_text)) { runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, android.net.Uri.parse(RELEASES))) } }
        if (s.limited) Text(stringResource(R.string.limited) + if (s.ends > 0) " " + stringResource(R.string.until, day(s.ends)) else "", style = MaterialTheme.typography.bodySmall)
        ThroughHomeCard(s, true) { what, on -> Engine.api(context).use(what, on) }
        FilesCard(Files.all, Files.saved, null, false, stringResource(R.string.downloads), Files::stop, { scope.launch(Dispatchers.IO) { runCatching { Engine.api(context).forget(it.id) } } })
        Text(stringResource(R.string.devices), style = MaterialTheme.typography.titleMedium)
        SearchField(s.devices, search) { search = it }
        Card(Modifier.fillMaxWidth()) {
            for (d in found(s.devices, search)) {
                DeviceRow(d, s.running) { open(d.address) }
                HorizontalDivider()
            }
            DeviceRow(s.me.copy(address = s.address), s.running, role = stringResource(R.string.my_address), onClick = null)
        }
        if (s.running) Button({ adding = true }, Modifier.fillMaxWidth().heightIn(min = 48.dp)) { Text(stringResource(R.string.add)) }
        Text(stringResource(R.string.tap_hint), Modifier.fillMaxWidth(), style = MaterialTheme.typography.bodySmall, textAlign = TextAlign.Center)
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
            for ((text, act) in listOf<Pair<Int, () -> Unit>>(R.string.always_on to { always = true }, R.string.outside to outside, R.string.check to check)) {
                Text(stringResource(text), Modifier.fillMaxWidth().clickable(onClick = act).padding(20.dp))
                HorizontalDivider()
            }
            Box(Modifier.padding(20.dp)) { Fact(stringResource(R.string.version), s.me.version) }
        }
        TextButton({ leaving = true }) { Text(stringResource(R.string.leave), color = MaterialTheme.colorScheme.error) }
    }
    if (always) AlertDialog(
        onDismissRequest = { always = false },
        title = { Text(stringResource(R.string.always_on)) }, text = { Text(stringResource(R.string.always_on_text)) },
        confirmButton = { Button({ always = false; context.startActivity(Intent(Settings.ACTION_VPN_SETTINGS)) }) { Text(stringResource(R.string.ok)) } },
        dismissButton = { TextButton({ always = false }) { Text(stringResource(R.string.cancel)) } },
    )
    if (leaving) AlertDialog(
        onDismissRequest = { leaving = false },
        title = { Text(stringResource(R.string.leave)) }, text = { Text(stringResource(R.string.leave_text)) },
        confirmButton = {
            Button({
                leaving = false
                MeshService.stop(context)
                scope.launch(Dispatchers.IO) { runCatching { Engine.get(context).leave(); Finger.clear(context) } }
            }) { Text(stringResource(R.string.leave)) }
        },
        dismissButton = { TextButton({ leaving = false }) { Text(stringResource(R.string.cancel)) } },
    )
}

/** The state in one colour, one word and one sentence. */
@Composable
internal fun summary(s: Status): Triple<Color, Int, Int> = when {
    s.starting -> Triple(Amber, R.string.starting, R.string.starting_text)
    !s.running -> Triple(MaterialTheme.colorScheme.outline, R.string.off, R.string.off_text)
    s.homeOk -> Triple(Green, R.string.on, R.string.on_text)
    s.devices.any { it.state == "direct" } -> Triple(Amber, R.string.hub_lost, R.string.hub_lost_text)
    else -> Triple(Amber, R.string.searching, R.string.searching_text)
}

@Composable
private fun CheckScreen(back: () -> Unit) {
    val context = LocalContext.current
    val api = remember { Engine.api(context) }
    androidx.activity.compose.BackHandler(onBack = back)
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        TextButton(back) { Text("‹  " + stringResource(R.string.devices)) }
        CheckCard(api::check, api::report, { text ->
            val send = Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, text.takeLast(200_000))
            context.startActivity(Intent.createChooser(send, null))
        }, stringResource(R.string.share_report))
        LogCard({ api.log() }) { copy(context, "sovmesh", it.takeLast(200_000)) }
    }
}
