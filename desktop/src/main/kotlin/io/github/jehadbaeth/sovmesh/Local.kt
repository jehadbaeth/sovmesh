package io.github.jehadbaeth.sovmesh

import java.awt.Toolkit
import java.awt.datatransfer.StringSelection
import java.io.File
import org.json.JSONObject

/** What this app keeps for itself, and how it uses the desktop. */
object Local {
    /** Where apps on macOS keep their things. */
    val library = File(System.getProperty("user.home"), "Library/Application Support")
    private val config = if (MAC && System.getenv("XDG_CONFIG_HOME") == null) library else File(System.getenv("XDG_CONFIG_HOME") ?: System.getenv("APPDATA")?.takeIf { WINDOWS } ?: (System.getProperty("user.home") + "/.config"))

    /** Favourites and names of the services. Versions before 0.12 had shortcuts, which stay where they are. */
    private val shelfFile = File(config, "sovmesh/services.json")
    var shelf: Shelf
        get() = Shelf.load(if (shelfFile.exists()) shelfFile.readText() else null) {
            try { JSONObject(File(config, "sovmesh/shortcuts.json").readText()).let { j -> j.keySet().associateWith { j.getString(it) } } } catch (e: Exception) { mapOf() }
        }
        set(v) {
            shelfFile.parentFile.mkdirs()
            val new = File(shelfFile.path + ".new").apply { writeText(v.json()) }
            java.nio.file.Files.move(new.toPath(), shelfFile.toPath(), java.nio.file.StandardCopyOption.REPLACE_EXISTING)
        }

    /** The place in the app where the person was last. */
    private val placeFile = File(config, "sovmesh/place.txt")
    var place: String?
        get() = try { placeFile.readText().trim() } catch (e: java.io.IOException) { null }
        set(v) { placeFile.parentFile.mkdirs(); placeFile.writeText(v.orEmpty()) }

    /** The language that was chosen for the app, or empty for the one of the system. */
    private val languageFile = File(config, "sovmesh/language.txt")
    var language: String
        get() = try { languageFile.readText().trim() } catch (e: java.io.IOException) { "" }
        set(v) { languageFile.parentFile.mkdirs(); languageFile.writeText(v) }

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

    fun open(url: String) { if (WINDOWS) java.awt.Desktop.getDesktop().browse(java.net.URI(url)) else ProcessBuilder(if (MAC) "/usr/bin/open" else "xdg-open", url).redirectErrorStream(true).redirectOutput(ProcessBuilder.Redirect.DISCARD).start() }

    /** Whether the person told the system that windows should not move. Asked once. */
    val calm: Boolean by lazy {
        fun says(vararg command: String): String = try {
            val p = ProcessBuilder(*command).redirectError(ProcessBuilder.Redirect.DISCARD).start()
            if (p.waitFor(2, java.util.concurrent.TimeUnit.SECONDS)) p.inputStream.bufferedReader().readText().trim() else { p.destroy(); "" }
        } catch (e: java.io.IOException) { "" }
        when {
            WINDOWS -> says(Service.system("reg.exe"), "query", "HKCU\\Control Panel\\Desktop\\WindowMetrics", "/v", "MinAnimate").endsWith("    0")
            MAC -> says("/usr/bin/defaults", "read", "com.apple.universalaccess", "reduceMotion") == "1"
            System.getenv("XDG_CURRENT_DESKTOP").orEmpty().contains("KDE") ->
                Regex("(?m)^AnimationDurationFactor=(.*)$").find(try { File(config, "kdeglobals").readText() } catch (e: java.io.IOException) { "" })?.groupValues?.get(1)?.trim()?.toDoubleOrNull() == 0.0
            else -> says("gsettings", "get", "org.gnome.desktop.interface", "enable-animations") == "false"
        }
    }

    fun copy(text: String) = Toolkit.getDefaultToolkit().systemClipboard.setContents(StringSelection(text), null)

    /** The list of programs that Windows starts when this user signs in. */
    private fun run(what: String, vararg more: String) =
        ProcessBuilder(Service.system("reg.exe"), what, "HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Run", *more)
            .redirectErrorStream(true).redirectOutput(ProcessBuilder.Redirect.DISCARD).start().waitFor() == 0

    private val autostart = if (MAC) File(System.getProperty("user.home"), "Library/LaunchAgents/io.github.jehadbaeth.sovmesh.app.plist") else File(config, "autostart/sovmesh.desktop")
    private val program: String? get() = System.getProperty("jpackage.app-path")
    /** Starts the app again as soon as this one has ended. */
    fun restart(visible: Boolean) {
        ProcessBuilder(listOfNotNull("/bin/sh", "-c", "sleep 2; exec \"\$0\" \"\$@\"", program, if (visible) null else "--hidden"))
            .redirectErrorStream(true).redirectOutput(ProcessBuilder.Redirect.DISCARD).start()
    }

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
                if (MAC) autostart.writeText("""<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>io.github.jehadbaeth.sovmesh.app</string>
<key>ProgramArguments</key><array><string>${program!!.replace("&", "&amp;").replace("<", "&lt;")}</string><string>--hidden</string></array>
<key>RunAtLoad</key><true/>
</dict></plist>
""") else autostart.writeText("[Desktop Entry]\nType=Application\nName=sovmesh\nExec=\"$program\" --hidden\n")
            }
        }
}
