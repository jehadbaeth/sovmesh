package io.github.jehadbaeth.sovmesh

import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.widget.Toast
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

internal fun copy(context: Context, label: String, text: String) {
    context.getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText(label, text))
    // Newer versions of Android show it themselves.
    if (Build.VERSION.SDK_INT < 33) Toast.makeText(context, R.string.copied, Toast.LENGTH_SHORT).show()
}

private fun stored(context: Context) = context.getSharedPreferences("shortcuts", Context.MODE_PRIVATE)

@Composable
internal fun DeviceScreen(d: Device, s: Status, back: () -> Unit) {
    val running = s.running
    var removing by rememberSaveable { mutableStateOf(false) }
    var renaming by rememberSaveable { mutableStateOf(false) }
    val context = LocalContext.current
    val owner = LocalLifecycleOwner.current
    val scope = rememberCoroutineScope()
    var told by remember { mutableStateOf(d.address in MeshService.watched(context)) }
    BackHandler(onBack = back)
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        TextButton(back) { Text("‹  " + stringResource(R.string.devices)) }
        Row(verticalAlignment = Alignment.CenterVertically) {
            Dot(if (running && d.reachable) Green else MaterialTheme.colorScheme.outline)
            Column(Modifier.padding(start = 14.dp)) {
                Text(d.title.ifEmpty { T.HOME }, style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.SemiBold)
                Text(if (running) stateText(d) else stringResource(R.string.off), style = MaterialTheme.typography.bodyMedium)
            }
        }
        if (d.waiting > 0) {
            InviteCard(d, s, running) { removing = true }
            AccessCard(d, s, true, running) { rules, pin -> Engine.api(context).access(d.name, rules, pin) }
            return@Column
        }
        if (running) LatencyCard(d.address, d.hub, { block -> owner.repeatOnLifecycle(Lifecycle.State.RESUMED) { block() } }) {
            withContext(Dispatchers.IO) { Engine.api(context).ping(d.address) }
        }
        val api = remember { Engine.api(context) }
        val pick = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { if (it.isNotEmpty()) Files.send(context, d.name, it) }
        WakeCard(d) { api.wake(d.name) }
        if (running) FilesCard(
            Files.all.filter { it.peer == d.name }, Files.saved.filter { it.peer == d.name }, { pick.launch(arrayOf("*/*")) }, d.files, stringResource(R.string.downloads),
            Files::stop, { scope.launch(Dispatchers.IO) { runCatching { api.forget(it.id) } } },
        )
        ShortcutsCard(
            d, if (d.hub) s.services else listOf(),
            load = { parseShortcuts(stored(context).getString(it, null) ?: "[]") },
            save = { address, all -> stored(context).edit().putString(address, shortcutsJson(all)).apply() },
        ) {
            try {
                context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(it.url(d.address))))
            } catch (e: ActivityNotFoundException) {
                copy(context, it.name, it.url(d.address))
            }
        }
        Card(Modifier.fillMaxWidth()) {
            Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Fact(stringResource(R.string.address), d.address)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedButton({ copy(context, d.title, d.address) }) { Text(stringResource(R.string.copy)) }
                    OutlinedButton({
                        val send = Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, d.address)
                        context.startActivity(Intent.createChooser(send, null))
                    }) { Text(stringResource(R.string.share)) }
                }
                if (d.dns.isNotEmpty()) Fact(stringResource(R.string.mesh_name), d.dns + if (Engine.fixedDns(context)) "\n" + stringResource(R.string.fixed_dns) else "")
                if (s.admin) TextButton({ renaming = true }, enabled = running) { Text(stringResource(R.string.rename)) }
                if (d.os.isNotEmpty()) Fact(stringResource(R.string.system), d.os)
                if (d.version.isNotEmpty()) Fact(stringResource(R.string.version), d.version)
                Fact(stringResource(R.string.traffic), stringResource(R.string.traffic_text, size(d.received), size(d.sent)))
                if (running && d.reachable) EncryptionFact(d, s.key)
                Choice(stringResource(R.string.tell), stringResource(R.string.tell_text), told) { told = it; MeshService.watch(context, d.address, it) }
            }
        }
        AccessCard(d, s, true, running) { rules, pin -> api.access(d.name, rules, pin) }
        if (d.hub) OffersCard(s, true, running) { what, on, pin -> api.share(what, on, pin) }
        if (s.admin && !d.hub) TextButton({ removing = true }, enabled = running) {
            Text(stringResource(R.string.remove), color = MaterialTheme.colorScheme.error)
        }
    }
    if (renaming) RenameDialog(d.name, true, { renaming = false }) { name, pin -> Engine.api(context).rename(d.name, name, pin) }
    if (removing) RemoveDialog(d, true, { removing = false }, back) { pin -> Engine.api(context).remove(d.name, pin) }
}
