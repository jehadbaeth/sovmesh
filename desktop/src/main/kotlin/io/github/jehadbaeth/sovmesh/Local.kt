package io.github.jehadbaeth.sovmesh

import java.awt.Toolkit
import java.awt.datatransfer.StringSelection
import java.io.File
import org.json.JSONObject

/** What this app keeps for itself, and how it uses the desktop. */
object Local {
    private val config = File(System.getenv("XDG_CONFIG_HOME") ?: System.getenv("APPDATA")?.takeIf { WINDOWS } ?: (System.getProperty("user.home") + "/.config"))
    private val file = File(config, "sovmesh/shortcuts.json")

    private fun all() = try { JSONObject(file.readText()) } catch (e: Exception) { JSONObject() }

    fun shortcuts(address: String): List<Shortcut> = parseShortcuts(all().optString(address, "[]"))

    fun saveShortcuts(address: String, list: List<Shortcut>) {
        file.parentFile.mkdirs()
        file.writeText(all().put(address, shortcutsJson(list)).toString())
    }

    /** Devices whose absence is worth a notice. */
    private val watchFile = File(config, "sovmesh/watch.txt")
    var watched: Set<String>
        get() = try { watchFile.readLines().filter { it.isNotBlank() }.toSet() } catch (e: java.io.IOException) { setOf() }
        set(v) { watchFile.parentFile.mkdirs(); watchFile.writeText(v.joinToString("\n")) }

    val downloads: File by lazy {
        val home = System.getProperty("user.home")
        System.getenv("SOVMESH_DOWNLOADS")?.let(::File)
            ?: runCatching { Regex("^XDG_DOWNLOAD_DIR=\"(.*)\"", RegexOption.MULTILINE).find(File(config, "user-dirs.dirs").readText())?.groupValues?.get(1)?.replace("\$HOME", home)?.let(::File) }.getOrNull()
            ?: File(home, "Downloads")
    }

    /** Shows the folder and not the file itself: that could be a program. */
    fun showFolder(f: File) = if (WINDOWS) java.awt.Desktop.getDesktop().open(f) else open(f.path)

    fun open(url: String) { if (WINDOWS) java.awt.Desktop.getDesktop().browse(java.net.URI(url)) else ProcessBuilder("xdg-open", url).redirectErrorStream(true).redirectOutput(ProcessBuilder.Redirect.DISCARD).start() }

    fun copy(text: String) = Toolkit.getDefaultToolkit().systemClipboard.setContents(StringSelection(text), null)

    /** The list of programs that Windows starts when this user signs in. */
    private fun run(what: String, vararg more: String) =
        ProcessBuilder(Service.system("reg.exe"), what, "HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Run", *more)
            .redirectErrorStream(true).redirectOutput(ProcessBuilder.Redirect.DISCARD).start().waitFor() == 0

    private val autostart = File(config, "autostart/sovmesh.desktop")
    private val program: String? get() = System.getProperty("jpackage.app-path")
    val canAutostart get() = program != null
    var startsWithDesktop: Boolean
        get() = if (WINDOWS) run("query", "/v", "sovmesh") else autostart.exists()
        set(on) {
            if (WINDOWS) {
                if (on) run("add", "/v", "sovmesh", "/d", "\"$program\" --hidden", "/f") else run("delete", "/v", "sovmesh", "/f")
                return
            }
            if (!on) autostart.delete()
            else {
                autostart.parentFile.mkdirs()
                autostart.writeText("[Desktop Entry]\nType=Application\nName=sovmesh\nExec=\"$program\" --hidden\n")
            }
        }
}
