package io.github.jehadbaeth.homemesh

import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.common.BitMatrix
import com.google.zxing.qrcode.QRCodeWriter
import java.awt.Toolkit
import java.awt.datatransfer.StringSelection
import java.io.File
import org.json.JSONObject

/** What this app keeps for itself, and how it uses the desktop. */
object Local {
    private val config = File(System.getenv("XDG_CONFIG_HOME") ?: (System.getProperty("user.home") + "/.config"))
    private val file = File(config, "homemesh/shortcuts.json")

    private fun all() = try { JSONObject(file.readText()) } catch (e: Exception) { JSONObject() }

    fun shortcuts(address: String): List<Shortcut> = parseShortcuts(all().optString(address, "[]"))

    fun saveShortcuts(address: String, list: List<Shortcut>) {
        file.parentFile.mkdirs()
        file.writeText(all().put(address, shortcutsJson(list)).toString())
    }

    fun open(url: String) { ProcessBuilder("xdg-open", url).redirectErrorStream(true).redirectOutput(ProcessBuilder.Redirect.DISCARD).start() }

    fun copy(text: String) = Toolkit.getDefaultToolkit().systemClipboard.setContents(StringSelection(text), null)

    private val autostart = File(config, "autostart/homemesh.desktop")
    private val program: String? get() = System.getProperty("jpackage.app-path")
    val canAutostart get() = program != null
    var startsWithDesktop: Boolean
        get() = autostart.exists()
        set(on) {
            if (!on) autostart.delete()
            else {
                autostart.parentFile.mkdirs()
                autostart.writeText("[Desktop Entry]\nType=Application\nName=homemesh\nExec=\"$program\" --hidden\n")
            }
        }

    fun qr(text: String): BitMatrix = QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, 0, 0, mapOf(EncodeHintType.MARGIN to 3))
}
