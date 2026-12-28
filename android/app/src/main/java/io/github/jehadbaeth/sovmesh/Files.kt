package io.github.jehadbaeth.sovmesh

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Notification
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import android.provider.OpenableColumns
import android.webkit.MimeTypeMap
import android.widget.Toast
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.io.File
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.Executors
import mobile.Transfer as Way

/** Sends files, and puts received ones into Downloads. It belongs to the app, so it goes on while no screen is open. */
object Files {
    var all by mutableStateOf(listOf<Transfer>())
        private set
    val saved = mutableStateListOf<Saved>()
    var problem by mutableStateOf<String?>(null)

    // One after the other, or they would take the bandwidth from each other.
    private val sender = Executors.newSingleThreadExecutor()
    private val saver = Executors.newSingleThreadExecutor()
    private val ways = ConcurrentHashMap<String, Way>()
    private var box: FileBox? = null

    private fun note(context: Context, text: String) = Engine.get(context).note("files", text)

    @Synchronized
    fun refresh(context: Context, s: Status) {
        val b = box ?: FileBox(Engine.api(context)).also { box = it }
        all = runCatching { b.refresh(s.filesNr) }.getOrDefault(all).filter { !it.incoming || it.state != "done" }
    }

    // --- sending

    /** [uris] must still be readable now, so they are opened at once. */
    fun send(context: Context, to: String, uris: List<Uri>) {
        val app = context.applicationContext
        for (u in uris) try {
            val (name, size, time) = about(app, u)
            val fd = app.contentResolver.openFileDescriptor(u, "r") ?: error(mark("it cannot be opened"))
            // Some apps hand out a pipe, or do not know the size. A copy helps, because
            // the engine has to go back after an interruption.
            val plain = fd.statSize >= 0 && runCatching { android.system.Os.lseek(fd.fileDescriptor, 0, android.system.OsConstants.SEEK_CUR) }.isSuccess
            sender.execute {
                try {
                    if (plain) run(app, to, name, fd.statSize, time, fd.detachFd())
                    else {
                        val copy = File.createTempFile("send", null, app.cacheDir)
                        try {
                            android.os.ParcelFileDescriptor.AutoCloseInputStream(fd).use { i -> copy.outputStream().use { i.copyTo(it) } }
                            run(app, to, name, copy.length(), time, android.os.ParcelFileDescriptor.open(copy, android.os.ParcelFileDescriptor.MODE_READ_ONLY).detachFd())
                        } finally { copy.delete() }
                    }
                } catch (e: Exception) { failed(app, name, e) }
            }
            note(app, "will send a file, plain $plain, size known ${size >= 0}")
        } catch (e: Exception) { failed(app, u.lastPathSegment ?: "file", e) }
    }

    fun sendText(context: Context, to: String, text: String) {
        val app = context.applicationContext
        sender.execute {
            val copy = File.createTempFile("send", null, app.cacheDir)
            try {
                copy.writeText(text)
                run(app, to, "Shared text.txt", copy.length(), System.currentTimeMillis() / 1000, android.os.ParcelFileDescriptor.open(copy, android.os.ParcelFileDescriptor.MODE_READ_ONLY).detachFd())
            } catch (e: Exception) { failed(app, "Shared text.txt", e) } finally { copy.delete() }
        }
    }

    private fun run(app: Context, to: String, name: String, size: Long, time: Long, fd: Int) {
        val key = "$to/$name"
        val way = Engine.get(app).send(to, name, size, time, fd.toLong())
        ways[key] = way
        try {
            way.run()
            toast(app, t("%s was sent to %s", name, to))
        } finally { ways.remove(key, way) }
    }

    private fun failed(app: Context, name: String, e: Exception) {
        note(app, "sending has failed: ${e.message}")
        val text = t("%s was not sent: %s", name, say(e.message ?: e.toString()))
        problem = text
        toast(app, text)
    }

    private fun toast(app: Context, text: String) = app.mainExecutor().execute { Toast.makeText(app, text, Toast.LENGTH_LONG).show() }

    fun stop(t: Transfer) { ways["${t.peer}/${t.name}"]?.stop() }

    private fun about(c: Context, u: Uri): Triple<String, Long, Long> {
        var name = u.lastPathSegment?.substringAfterLast('/') ?: "file"
        var size = -1L
        var time = 0L
        runCatching {
            c.contentResolver.query(u, null, null, null, null)?.use { q ->
                if (!q.moveToFirst()) return@use
                q.getColumnIndex(OpenableColumns.DISPLAY_NAME).let { if (it >= 0) q.getString(it)?.let { n -> name = n } }
                q.getColumnIndex(OpenableColumns.SIZE).let { if (it >= 0 && !q.isNull(it)) size = q.getLong(it) }
                q.getColumnIndex("last_modified").let { if (it >= 0) time = q.getLong(it) / 1000 }
            }
        }
        return Triple(name, size, time)
    }

    // --- receiving

    /** Called by the engine when a file has arrived, and at the start for those of last time. */
    fun take(context: Context) {
        val app = context.applicationContext
        saver.execute {
            val m = Engine.get(app)
            val api = Engine.api(app)
            for (t in runCatching { api.files() }.getOrDefault(listOf()).filter { it.incoming && it.state == "done" }) try {
                val type = MimeTypeMap.getSingleton().getMimeTypeFromExtension(t.name.substringAfterLast('.', "").lowercase()) ?: "application/octet-stream"
                val uri = save(app, File(m.filePath(t.id)), t, type)
                api.forget(t.id)
                val view = Intent(Intent.ACTION_VIEW).apply {
                    if (uri != null) setDataAndType(uri, type).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION) else action = android.app.DownloadManager.ACTION_VIEW_DOWNLOADS
                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                }
                app.mainExecutor().execute { saved += Saved(t.name, t.peer, t.size, uri?.toString()?.takeIf { type.startsWith("image/") }) { runCatching { app.startActivity(view) }
                    .recoverCatching { app.startActivity(Intent(android.app.DownloadManager.ACTION_VIEW_DOWNLOADS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }
                    .onFailure { toast(app, t("No app here can open this file. It is in Downloads.")) } } }
                Notices.show(app, "files", t("Received files"), t.id.hashCode(), t.name, t("Received from %s, in Downloads", t.peer), view)
                m.note("files", "saved a received file")
            } catch (e: Exception) {
                m.note("files", "a received file could not be saved: $e")
                problem = t("%s could not be saved: %s", t.name, say(e.message ?: e.toString()))
            }
        }
    }

    private fun save(app: Context, from: File, t: Transfer, type: String): Uri? {
        if (Build.VERSION.SDK_INT < 29) { // needs no permission there
            val dir = app.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS) ?: error(mark("no storage"))
            var to = File(dir, t.name)
            var i = 1
            while (to.exists()) to = File(dir, "${i++} ${t.name}")
            from.copyTo(to)
            return null
        }
        val r = app.contentResolver
        val values = ContentValues().apply {
            put(MediaStore.Downloads.DISPLAY_NAME, t.name)
            put(MediaStore.Downloads.MIME_TYPE, type)
            put(MediaStore.Downloads.IS_PENDING, 1)
        }
        val uri = r.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: error(mark("no storage"))
        try {
            (r.openOutputStream(uri) ?: error(mark("no storage"))).use { o -> from.inputStream().use { it.copyTo(o, 256 shl 10) } }
            r.update(uri, ContentValues().apply { put(MediaStore.Downloads.IS_PENDING, 0) }, null, null)
        } catch (e: Exception) {
            r.delete(uri, null, null)
            throw e
        }
        return uri
    }

    private fun Context.mainExecutor(): java.util.concurrent.Executor = android.os.Handler(mainLooper).let { h -> java.util.concurrent.Executor { h.post(it) } }
}

/** Short notices, each kind with a switch of its own in the system settings. */
object Notices {
    /** Before Android 8 there were no channels, only a priority. */
    fun builder(c: Context, channel: String, name: String, quiet: Boolean = false): Notification.Builder {
        @Suppress("DEPRECATION")
        if (Build.VERSION.SDK_INT < 26) return Notification.Builder(c).setPriority(if (quiet) Notification.PRIORITY_LOW else Notification.PRIORITY_DEFAULT)
        c.getSystemService(NotificationManager::class.java)
            .createNotificationChannel(NotificationChannel(channel, name, if (quiet) NotificationManager.IMPORTANCE_LOW else NotificationManager.IMPORTANCE_DEFAULT))
        return Notification.Builder(c, channel)
    }

    fun show(c: Context, channel: String, name: String, id: Int, title: String, text: String, open: Intent? = null) {
        val m = c.getSystemService(NotificationManager::class.java)
        val i = PendingIntent.getActivity(c, id, open ?: Intent(c, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        m.notify(channel, id, builder(c, channel, name).setSmallIcon(R.drawable.ic_mesh).setContentTitle(title).setContentText(text).setContentIntent(i).setAutoCancel(true).build())
    }
}
