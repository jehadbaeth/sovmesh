package io.github.jehadbaeth.sovmesh

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import org.json.JSONArray
import org.json.JSONObject

data class Shortcut(val name: String, val port: Int, val secure: Boolean) {
    fun url(address: String) = (if (secure) "https" else "http") + "://$address:$port"
}

fun parseShortcuts(json: String): List<Shortcut> = JSONArray(json).let { a ->
    (0 until a.length()).map { a.getJSONObject(it) }.map { Shortcut(it.getString("name"), it.getInt("port"), it.getBoolean("secure")) }
}

fun shortcutsJson(all: List<Shortcut>): String =
    JSONArray(all.map { JSONObject().put("name", it.name).put("port", it.port).put("secure", it.secure) }).toString()

/** Web pages on a device, such as a homepage or a media server. */
@Composable
fun ShortcutsCard(d: Device, found: List<Shortcut>, load: (String) -> List<Shortcut>, save: (String, List<Shortcut>) -> Unit, open: (Shortcut) -> Unit) {
    var all by remember(d.address) { mutableStateOf(load(d.address)) }
    var adding by rememberSaveable(d.address) { mutableStateOf(false) }
    fun change(new: List<Shortcut>) { all = new; save(d.address, new) }
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp)) {
            Text("Shortcuts", style = MaterialTheme.typography.titleMedium)
            // The hub finds its own web pages. One that is saved here is not shown twice.
            for (x in found) if (all.none { it.port == x.port }) Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f).clickable { open(x) }.padding(vertical = 10.dp)) {
                    Text(x.name, style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.primary)
                    Text("Found by itself, port ${x.port}", style = MaterialTheme.typography.bodySmall)
                }
                TextButton({ change(all + x) }) { Text("Keep") }
            }
            if (all.isEmpty() && found.isEmpty()) Text("Open web pages on this device with one tap, such as your homepage or media server.", style = MaterialTheme.typography.bodySmall)
            for (x in all) Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f).clickable { open(x) }.padding(vertical = 10.dp)) {
                    Text(x.name, style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.primary)
                    Text("Port ${x.port}", style = MaterialTheme.typography.bodySmall)
                }
                TextButton({ change(all - x) }) { Text("Remove") }
            }
            TextButton({ adding = true }) { Text("Add a shortcut") }
        }
    }
    if (adding) {
        var name by rememberSaveable { mutableStateOf("") }
        var port by rememberSaveable { mutableStateOf("") }
        var secure by rememberSaveable { mutableStateOf(false) }
        val nr = port.trim().toIntOrNull()?.takeIf { it in 1..65535 }
        AlertDialog(
            onDismissRequest = { adding = false },
            title = { Text("Add a shortcut") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(name, { name = it }, singleLine = true, label = { Text("Name") })
                    OutlinedTextField(port, { port = it }, singleLine = true, label = { Text("Port, the number after the colon") }, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number))
                    Tick(secure, "Uses https") { secure = it }
                }
            },
            confirmButton = { Button({ change(all + Shortcut(name.trim().ifEmpty { d.title }, nr!!, secure)); adding = false }, enabled = nr != null) { Text("Save") } },
            dismissButton = { TextButton({ adding = false }) { Text("Cancel") } },
        )
    }
}
