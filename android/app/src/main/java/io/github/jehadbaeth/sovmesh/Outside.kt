package io.github.jehadbaeth.sovmesh

import android.content.Context
import android.content.Intent
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import androidx.core.graphics.drawable.toBitmap
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/** Apps that do not use the mesh at all, such as one of a bank that refuses other ways. */
object Outside {
    private fun store(c: Context) = c.getSharedPreferences("outside", Context.MODE_PRIVATE)
    fun chosen(c: Context): Set<String> = store(c).getStringSet("apps", setOf()).orEmpty().toSet()
    fun choose(c: Context, apps: Set<String>) = store(c).edit().putStringSet("apps", apps).apply()
}

private class AppEntry(val id: String, val name: String, val icon: ImageBitmap?)

/** Apps with an icon in the launcher, those already chosen first. */
private fun apps(c: Context, chosen: Set<String>): List<AppEntry> {
    val p = c.packageManager
    val found = p.queryIntentActivities(Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER), 0)
        .distinctBy { it.activityInfo.packageName }.filter { it.activityInfo.packageName != c.packageName }
        .map { AppEntry(it.activityInfo.packageName, it.loadLabel(p).toString(), runCatching { it.loadIcon(p).toBitmap(96, 96).asImageBitmap() }.getOrNull()) }
    return found.sortedWith(compareBy({ it.id !in chosen }, { it.name.lowercase() }))
}

@Composable
internal fun OutsideScreen(back: () -> Unit) {
    val context = LocalContext.current
    val before = remember { Outside.chosen(context) }
    var chosen by remember { mutableStateOf(before) }
    val list by produceState<List<AppEntry>?>(null) { value = withContext(Dispatchers.IO) { apps(context, before) } }
    // Once at the end: the connection starts again for it.
    val done = {
        if (chosen != before) {
            Outside.choose(context, chosen)
            Engine.service?.reopen()
        }
        back()
    }
    BackHandler(onBack = done)
    Column(Modifier.fillMaxSize().padding(horizontal = 20.dp)) {
        TextButton(done, Modifier.padding(top = 20.dp)) { Text("‹  " + Place.SETTINGS.title) }
        LazyColumn(Modifier.weight(1f), contentPadding = PaddingValues(bottom = 24.dp)) {
            item {
                Column(Modifier.padding(vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(t("Apps that stay outside"), style = MaterialTheme.typography.titleLarge)
                    Text(t("These apps use the internet as if sovmesh were not there, for example an app of a bank that refuses to work from elsewhere. They cannot reach your devices, and the internet through home does not protect them. If Android blocks connections without a VPN, they have no internet at all."), style = MaterialTheme.typography.bodyMedium)
                }
            }
            if (list == null) item { CircularProgressIndicator(Modifier.padding(24.dp)) }
            items(list.orEmpty(), key = { it.id }) { a ->
                Row(
                    Modifier.fillMaxWidth().toggleable(a.id in chosen, role = Role.Checkbox) { chosen = if (it) chosen + a.id else chosen - a.id }.padding(vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp),
                ) {
                    if (a.icon != null) Image(a.icon, null, Modifier.size(36.dp)) else Spacer(Modifier.size(36.dp))
                    Text(a.name, Modifier.weight(1f))
                    Checkbox(a.id in chosen, null)
                }
            }
        }
    }
}
