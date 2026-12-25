package io.github.jehadbaeth.homemesh

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Intent
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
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

private val Green = Color(0xFF2E9E6B)
private val Amber = Color(0xFFE0A030)

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent {
            val dark = isSystemInDarkTheme()
            val colors = when {
                Build.VERSION.SDK_INT >= 31 -> if (dark) dynamicDarkColorScheme(this) else dynamicLightColorScheme(this)
                dark -> darkColorScheme(primary = Color(0xFF7FD1B9))
                else -> lightColorScheme(primary = Color(0xFF1F6F5C))
            }
            MaterialTheme(colors) { Surface(Modifier.fillMaxSize()) { App() } }
        }
    }
}

@Composable
private fun App() {
    val context = LocalContext.current
    var status by remember { mutableStateOf<Status?>(null) }
    var explain by rememberSaveable { mutableStateOf(false) }
    var message by remember { mutableStateOf<String?>(null) }

    // Only while the screen is visible, because each question keeps the phone awake.
    val owner = LocalLifecycleOwner.current
    LaunchedEffect(owner) {
        owner.repeatOnLifecycle(Lifecycle.State.STARTED) {
            while (true) {
                status = withContext(Dispatchers.IO) { Engine.status(context) }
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
    Box(Modifier.fillMaxSize().safeDrawingPadding()) {
        if (s.address.isEmpty() || joining) Welcome(joining, joinError, join) { joinError = null }
        else Home(s, message ?: Engine.lastError?.let { stringResource(R.string.failed, it) }, turnOn)
    }
    if (explain) AlertDialog(
        onDismissRequest = { explain = false },
        title = { Text(stringResource(R.string.permission_title)) },
        text = { Text(stringResource(R.string.permission_text)) },
        confirmButton = {
            Button({
                explain = false
                if (Build.VERSION.SDK_INT >= 33) notify.launch(android.Manifest.permission.POST_NOTIFICATIONS)
                else VpnService.prepare(context)?.let { vpn.launch(it) } ?: MeshService.start(context)
            }) { Text(stringResource(R.string.ok)) }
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
private fun Home(s: Status, problem: String?, turnOn: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var menu by remember { mutableStateOf(false) }
    var leaving by remember { mutableStateOf(false) }
    var always by remember { mutableStateOf(false) }
    val direct = s.devices.any { it.state == "direct" }
    val (color, title, text) = when {
        !s.running -> Triple(MaterialTheme.colorScheme.outline, R.string.off, R.string.off_text)
        s.homeOk -> Triple(Green, R.string.on, R.string.on_text)
        direct -> Triple(Amber, R.string.hub_lost, R.string.hub_lost_text)
        else -> Triple(Amber, R.string.searching, R.string.searching_text)
    }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(stringResource(R.string.app_name), Modifier.weight(1f), style = MaterialTheme.typography.titleLarge)
            Box {
                TextButton({ menu = true }) { Text(stringResource(R.string.menu)) }
                DropdownMenu(menu, { menu = false }) {
                    DropdownMenuItem({ Text(stringResource(R.string.always_on)) }, { menu = false; always = true })
                    DropdownMenuItem({ Text(stringResource(R.string.leave)) }, { menu = false; leaving = true })
                }
            }
        }
        Card(Modifier.fillMaxWidth()) {
            Row(Modifier.padding(20.dp), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f).padding(end = 12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Dot(color)
                        Text(stringResource(title), Modifier.padding(start = 10.dp), style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.SemiBold)
                    }
                    Text(stringResource(text), style = MaterialTheme.typography.bodyMedium)
                }
                Switch(s.running, { if (it) turnOn() else MeshService.stop(context) })
            }
        }
        problem?.let { Text(it, color = MaterialTheme.colorScheme.error) }
        Text(stringResource(R.string.devices), style = MaterialTheme.typography.titleMedium)
        Card(Modifier.fillMaxWidth()) {
            val quiet = MaterialTheme.colorScheme.outline
            DeviceRow(stringResource(R.string.home), "10.77.0.1", if (s.running && s.homeOk) Green else quiet, if (!s.running) null else if (s.homeOk) R.string.state_online else R.string.state_offline)
            for (d in s.devices) {
                HorizontalDivider()
                when (d.state) {
                    "direct" -> DeviceRow(d.name, d.address, Green, R.string.state_direct)
                    "through the hub" -> DeviceRow(d.name, d.address, Green, R.string.state_hub)
                    else -> DeviceRow(d.name, d.address, quiet, R.string.state_offline)
                }
            }
            HorizontalDivider()
            DeviceRow(stringResource(R.string.my_address), s.address, color, null)
        }
        Text(stringResource(R.string.copy_hint), Modifier.fillMaxWidth(), style = MaterialTheme.typography.bodySmall, textAlign = TextAlign.Center)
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
                scope.launch(Dispatchers.IO) { runCatching { Engine.get(context).leave() } }
            }) { Text(stringResource(R.string.leave)) }
        },
        dismissButton = { TextButton({ leaving = false }) { Text(stringResource(R.string.cancel)) } },
    )
}

@Composable
private fun Dot(color: Color) = Box(Modifier.size(12.dp).clip(CircleShape).background(color))

@Composable
private fun DeviceRow(name: String, address: String, color: Color, state: Int?) {
    val context = LocalContext.current
    val copied = stringResource(R.string.copied)
    Row(
        Modifier.fillMaxWidth().clickable {
            context.getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText(name, address))
            if (Build.VERSION.SDK_INT < 33) Toast.makeText(context, copied, Toast.LENGTH_SHORT).show()
        }.padding(horizontal = 20.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Dot(color)
        Column(Modifier.padding(start = 14.dp)) {
            Text(name, style = MaterialTheme.typography.bodyLarge)
            Text(address + (state?.let { "  ·  " + stringResource(it) } ?: ""), style = MaterialTheme.typography.bodySmall)
        }
    }
}
