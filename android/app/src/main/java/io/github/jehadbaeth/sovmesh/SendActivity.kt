package io.github.jehadbaeth.sovmesh

import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext

/** Opened by "Share" in other apps: choose a device, and it goes there. */
class SendActivity : ComponentActivity() {
    private fun uris(): List<Uri> = try { shared() } catch (e: RuntimeException) { listOf() } // another app can send anything

    @Suppress("DEPRECATION")
    private fun shared(): List<Uri> = when (intent.action) {
        Intent.ACTION_SEND -> listOfNotNull(if (Build.VERSION.SDK_INT >= 33) intent.getParcelableExtra(Intent.EXTRA_STREAM, Uri::class.java) else intent.getParcelableExtra(Intent.EXTRA_STREAM))
        Intent.ACTION_SEND_MULTIPLE -> (if (Build.VERSION.SDK_INT >= 33) intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM, Uri::class.java) else intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM)).orEmpty().filterNotNull()
        else -> listOf()
    }.filter { it.scheme == "content" } // another app must not make us send our own files

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val uris = uris()
        val text = if (uris.isEmpty()) runCatching { intent.getStringExtra(Intent.EXTRA_TEXT) }.getOrNull() else null
        if (uris.isEmpty() && text == null) { finish(); return }
        setContent { AppTheme { Surface(Modifier.fillMaxSize()) { Choose(uris.size) { d ->
            if (text != null) Files.sendText(this, d.name, text) else Files.send(this, d.name, uris)
            Toast.makeText(this, getString(R.string.sending, d.title), Toast.LENGTH_SHORT).show()
            finish()
        } } } }
    }

    @Composable
    private fun Choose(count: Int, chosen: (Device) -> Unit) {
        var s by remember { mutableStateOf<Status?>(null) }
        LaunchedEffect(Unit) { while (true) { s = withContext(Dispatchers.IO) { Engine.status(this@SendActivity) }; delay(1000) } }
        val now = s ?: return
        Column(Modifier.fillMaxSize().safeDrawingPadding().verticalScroll(rememberScrollState()).padding(20.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            Text(if (count > 1) stringResource(R.string.send_many, count) else stringResource(R.string.send_to), style = MaterialTheme.typography.headlineSmall)
            val able = now.devices.filter { it.files }
            when {
                !now.running -> {
                    Text(stringResource(R.string.off_text))
                    Button({ startActivity(Intent(this@SendActivity, MainActivity::class.java)) }) { Text(stringResource(R.string.open_app)) }
                }
                able.isEmpty() -> Text(stringResource(R.string.nobody))
                else -> Card(Modifier.fillMaxWidth()) { for (d in able) { DeviceRow(d, true) { chosen(d) }; HorizontalDivider() } }
            }
            TextButton({ finish() }) { Text(stringResource(R.string.cancel)) }
        }
    }
}
