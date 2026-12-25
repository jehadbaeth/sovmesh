package io.github.jehadbaeth.homemesh

import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.text.format.DateUtils
import android.text.format.Formatter
import android.widget.Toast
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import java.util.Locale
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject

@Composable
internal fun Dot(color: Color) = Box(Modifier.size(12.dp).clip(CircleShape).background(color))

@Composable
private fun stateText(d: Device): String = when {
    d.state == "direct" -> stringResource(R.string.state_direct)
    d.state == "through the hub" -> stringResource(R.string.state_hub)
    d.reachable -> stringResource(R.string.state_online)
    d.lastSeen > 0 -> stringResource(R.string.last_seen, DateUtils.getRelativeTimeSpanString(d.lastSeen * 1000).toString())
    else -> stringResource(R.string.state_offline)
}

@Composable
internal fun DeviceRow(d: Device, running: Boolean, me: Boolean = false, onClick: (() -> Unit)?) {
    val on = running && (me || d.reachable)
    Row(
        Modifier.fillMaxWidth().then(if (onClick != null) Modifier.clickable(onClick = onClick) else Modifier).padding(horizontal = 20.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Dot(if (on) Green else MaterialTheme.colorScheme.outline)
        Column(Modifier.weight(1f).padding(start = 14.dp)) {
            Text(d.title.ifEmpty { stringResource(R.string.home) }, style = MaterialTheme.typography.bodyLarge)
            val role = if (me) stringResource(R.string.my_address) else if (d.hub) stringResource(R.string.home) else null
            Text(listOfNotNull(role, d.os.ifEmpty { null }).joinToString("  ·  "), style = MaterialTheme.typography.bodySmall)
            Text(d.address + if (me || !running) "" else "  ·  " + stateText(d), style = MaterialTheme.typography.bodySmall)
        }
        if (onClick != null) Text("›", style = MaterialTheme.typography.titleLarge, color = MaterialTheme.colorScheme.outline)
    }
}

private fun copy(context: Context, label: String, text: String) {
    context.getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText(label, text))
    // Newer versions of Android show it themselves.
    if (Build.VERSION.SDK_INT < 33) Toast.makeText(context, R.string.copied, Toast.LENGTH_SHORT).show()
}

@Composable
internal fun DeviceScreen(d: Device, running: Boolean, back: () -> Unit) {
    val context = LocalContext.current
    BackHandler(onBack = back)
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        TextButton(back) { Text("‹  " + stringResource(R.string.devices)) }
        Row(verticalAlignment = Alignment.CenterVertically) {
            Dot(if (running && d.reachable) Green else MaterialTheme.colorScheme.outline)
            Column(Modifier.padding(start = 14.dp)) {
                Text(d.title.ifEmpty { stringResource(R.string.home) }, style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.SemiBold)
                Text(if (running) stateText(d) else stringResource(R.string.off), style = MaterialTheme.typography.bodyMedium)
            }
        }
        if (running) Latency(d)
        Shortcuts(d)
        Card(Modifier.fillMaxWidth()) {
            Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Fact(R.string.address, d.address)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedButton({ copy(context, d.title, d.address) }) { Text(stringResource(R.string.copy)) }
                    OutlinedButton({
                        val send = Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, d.address)
                        context.startActivity(Intent.createChooser(send, null))
                    }) { Text(stringResource(R.string.share)) }
                }
                if (!d.hub) Fact(R.string.mesh_name, d.name)
                if (d.os.isNotEmpty()) Fact(R.string.system, d.os)
                if (d.version.isNotEmpty()) Fact(R.string.version, d.version)
                Fact(R.string.traffic, stringResource(R.string.traffic_text, Formatter.formatShortFileSize(context, d.received), Formatter.formatShortFileSize(context, d.sent)))
            }
        }
    }
}

@Composable
private fun Fact(label: Int, value: String) = Column {
    Text(stringResource(label), style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
    Text(value, style = MaterialTheme.typography.bodyLarge)
}

private const val SHOWN = 60

/** Tenths only matter for small values. */
private fun short(ms: Float) = String.format(Locale.getDefault(), if (ms < 9.95f && ms % 1f != 0f) "%.1f" else "%.0f", ms)

/** Measures once a second, only on request and only while the screen is visible. */
@Composable
private fun Latency(d: Device) {
    val context = LocalContext.current
    val owner = LocalLifecycleOwner.current
    var on by rememberSaveable(d.address) { mutableStateOf(false) }
    val results = remember(d.address) { mutableStateListOf<Pong>() }
    if (on) LaunchedEffect(d.address, owner) {
        owner.repeatOnLifecycle(Lifecycle.State.RESUMED) {
            while (true) {
                val start = System.nanoTime()
                results.add(withContext(Dispatchers.IO) { Engine.ping(context, d.address) })
                if (results.size > SHOWN) results.removeAt(0)
                delay((1000 - (System.nanoTime() - start) / 1_000_000).coerceAtLeast(100))
            }
        }
    }
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(stringResource(R.string.latency), style = MaterialTheme.typography.titleMedium)
                    val last = results.lastOrNull()
                    Text(
                        when {
                            last == null -> stringResource(R.string.latency_text)
                            last.ms == null -> stringResource(R.string.no_answer)
                            else -> stringResource(R.string.ms, short(last.ms))
                        },
                        style = if (last == null) MaterialTheme.typography.bodySmall else MaterialTheme.typography.headlineMedium,
                    )
                    if (last?.ms != null && !d.hub) Text(stringResource(if (last.direct) R.string.state_direct else R.string.state_hub), style = MaterialTheme.typography.bodySmall)
                }
                Button({ if (!on) results.clear(); on = !on }) { Text(stringResource(if (on) R.string.stop else R.string.measure)) }
            }
            if (results.isNotEmpty()) {
                Graph(results, d.hub)
                val ok = results.mapNotNull { it.ms }
                if (ok.isNotEmpty()) Text(
                    stringResource(R.string.summary, short(ok.min()), short(ok.average().toFloat()), short(ok.max()), results.size - ok.size, results.size),
                    style = MaterialTheme.typography.bodySmall,
                )
                if (!d.hub) Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Dot(Green); Text(stringResource(R.string.direct), style = MaterialTheme.typography.bodySmall)
                    Dot(Amber); Text(stringResource(R.string.through_home), style = MaterialTheme.typography.bodySmall)
                }
            }
        }
    }
}

/** One bar for each measurement, the newest on the right. No answer is a full red bar. */
@Composable
private fun Graph(results: List<Pong>, hub: Boolean) {
    val red = MaterialTheme.colorScheme.error
    val line = MaterialTheme.colorScheme.outlineVariant
    // Steps, so the graph does not change its scale all the time.
    val worst = results.maxOf { it.ms ?: 0f }
    val top = listOf(2f, 5f, 10f, 25f, 50f, 100f, 200f, 500f, 1000f).firstOrNull { worst <= it } ?: 3000f
    Column {
        Text(stringResource(R.string.ms, short(top)), style = MaterialTheme.typography.labelSmall)
        Canvas(Modifier.fillMaxWidth().height(140.dp)) {
            for (i in 0..2) drawLine(line, Offset(0f, size.height * i / 2), Offset(size.width, size.height * i / 2))
            val step = size.width / SHOWN
            results.forEachIndexed { i, p ->
                val x = size.width - (results.size - i) * step
                val h = if (p.ms == null) size.height else (size.height * p.ms / top).coerceIn(3f, size.height)
                val color = if (p.ms == null) red.copy(alpha = 0.35f) else if (hub || p.direct) Green else Amber
                drawRect(color, Offset(x + step * 0.15f, size.height - h), Size(step * 0.7f, h))
            }
        }
    }
}

private data class Shortcut(val name: String, val port: Int, val secure: Boolean)

private fun load(context: Context, address: String): List<Shortcut> {
    val a = JSONArray(context.getSharedPreferences("shortcuts", Context.MODE_PRIVATE).getString(address, "[]"))
    return (0 until a.length()).map { a.getJSONObject(it) }.map { Shortcut(it.getString("name"), it.getInt("port"), it.getBoolean("secure")) }
}

private fun save(context: Context, address: String, all: List<Shortcut>) {
    val a = JSONArray(all.map { JSONObject().put("name", it.name).put("port", it.port).put("secure", it.secure) })
    context.getSharedPreferences("shortcuts", Context.MODE_PRIVATE).edit().putString(address, a.toString()).apply()
}

/** Web pages on the device, such as a homepage or a media server. */
@Composable
private fun Shortcuts(d: Device) {
    val context = LocalContext.current
    var all by remember(d.address) { mutableStateOf(load(context, d.address)) }
    var adding by rememberSaveable { mutableStateOf(false) }
    fun change(new: List<Shortcut>) { all = new; save(context, d.address, new) }
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp)) {
            Text(stringResource(R.string.shortcuts), style = MaterialTheme.typography.titleMedium)
            if (all.isEmpty()) Text(stringResource(R.string.shortcuts_text), style = MaterialTheme.typography.bodySmall)
            for (x in all) Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f).clickable {
                    val url = (if (x.secure) "https" else "http") + "://${d.address}:${x.port}"
                    try {
                        context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
                    } catch (e: ActivityNotFoundException) {
                        copy(context, x.name, url)
                    }
                }.padding(vertical = 10.dp)) {
                    Text(x.name, style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.primary)
                    Text(stringResource(R.string.port_nr, x.port), style = MaterialTheme.typography.bodySmall)
                }
                TextButton({ change(all - x) }) { Text(stringResource(R.string.remove)) }
            }
            TextButton({ adding = true }) { Text(stringResource(R.string.add_shortcut)) }
        }
    }
    if (adding) {
        var name by rememberSaveable { mutableStateOf("") }
        var port by rememberSaveable { mutableStateOf("") }
        var secure by rememberSaveable { mutableStateOf(false) }
        val nr = port.toIntOrNull()?.takeIf { it in 1..65535 }
        AlertDialog(
            onDismissRequest = { adding = false },
            title = { Text(stringResource(R.string.add_shortcut)) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(name, { name = it }, singleLine = true, label = { Text(stringResource(R.string.shortcut_name)) })
                    OutlinedTextField(port, { port = it }, singleLine = true, label = { Text(stringResource(R.string.port)) }, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number))
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(secure, { secure = it })
                        Text(stringResource(R.string.https))
                    }
                }
            },
            confirmButton = {
                Button({ change(all + Shortcut(name.trim().ifEmpty { d.title }, nr!!, secure)); adding = false }, enabled = nr != null) { Text(stringResource(R.string.save)) }
            },
            dismissButton = { TextButton({ adding = false }) { Text(stringResource(R.string.cancel)) } },
        )
    }
}
