package io.github.jehadbaeth.sovmesh

import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import java.io.File
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * New versions of this app. The engine downloads and checks them, Android asks
 * the person and installs. Android also takes only an app signed with the same key.
 */
object Update {
    var problem by mutableStateOf<String?>(null)

    /** Returns false if Android first has to be told that we may do this. */
    suspend fun install(context: Context): Boolean {
        val app = context.applicationContext
        problem = null
        // Before Android 8 one switch counts for all apps, and Android asks for it itself.
        if (Build.VERSION.SDK_INT >= 26 && !app.packageManager.canRequestPackageInstalls()) {
            val about = Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:" + app.packageName))
            // Some televisions have only the page for all apps.
            runCatching { context.startActivity(about) }.recoverCatching { context.startActivity(Intent(Settings.ACTION_SECURITY_SETTINGS)) }
            return false
        }
        withContext(Dispatchers.IO) {
            try {
                val file = File(Engine.get(app).fetchUpdate())
                try { hand(app, file) } finally { file.delete() }
            } catch (e: Exception) { problem = e.message ?: e.toString() }
        }
        return true
    }

    private fun hand(app: Context, file: File) {
        val installer = app.packageManager.packageInstaller
        for (old in installer.mySessions) runCatching { installer.abandonSession(old.sessionId) }
        val p = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL)
        p.setAppPackageName(app.packageName)
        installer.openSession(installer.createSession(p)).use { s ->
            s.openWrite("sovmesh.apk", 0, file.length()).use { out -> file.inputStream().use { it.copyTo(out) }; s.fsync(out) }
            // Android fills in its answer, so this one has to be changeable. It goes only to our own receiver.
            val flags = PendingIntent.FLAG_UPDATE_CURRENT or if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0
            s.commit(PendingIntent.getBroadcast(app, 7, Intent(app, Installed::class.java), flags).intentSender)
        }
    }
}

/** What Android says about the installation. */
class Installed : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        when (val r = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                @Suppress("DEPRECATION")
                val ask = intent.getParcelableExtra<Intent>(Intent.EXTRA_INTENT) ?: return
                runCatching { context.startActivity(ask.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }.onFailure { Update.problem = it.message }
            }
            PackageInstaller.STATUS_SUCCESS, PackageInstaller.STATUS_FAILURE_ABORTED -> {}
            else -> Update.problem = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE) ?: "$r"
        }
    }
}

@Composable
fun UpdateHere(s: Status, modifier: Modifier = Modifier) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var allow by remember { mutableStateOf(false) }
    Column(modifier, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        UpdateCard(s.updates, true, { runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(RELEASES))) } }) { scope.launch { allow = !Update.install(context) } }
        if (allow) Text(t("Android first asks whether sovmesh may install its own updates. Allow it, go back, and tap the button again."), style = MaterialTheme.typography.bodySmall)
        Update.problem?.let { if (s.updates.why.isEmpty()) Text(t("Android did not install it: %s", say(it)), color = MaterialTheme.colorScheme.error) }
    }
}

@Composable
fun TvUpdate(u: Updates) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var allow by remember { mutableStateOf(false) }
    if (u.step.isNotEmpty()) Text(t("Update: %s, %s %", say(u.step), u.done), color = MaterialTheme.colorScheme.primary)
    else if (u.version.isNotEmpty()) TvButton(t("Update to %s", u.version)) { scope.launch { allow = !Update.install(context) } }
    if (allow) Text(t("Android first asks whether sovmesh may install its own updates. Allow it, go back, and tap the button again."), style = MaterialTheme.typography.bodyMedium)
    (u.why.ifEmpty { Update.problem.orEmpty() }).takeIf { it.isNotEmpty() }?.let { Text(say(it), color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium) }
}
