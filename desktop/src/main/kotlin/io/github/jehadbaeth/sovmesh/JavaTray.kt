package io.github.jehadbaeth.sovmesh

import java.awt.Menu
import java.awt.MenuItem
import java.awt.PopupMenu
import java.awt.SystemTray
import java.awt.TrayIcon
import java.awt.event.MouseAdapter
import java.awt.event.MouseEvent
import java.io.File
import java.net.StandardProtocolFamily
import java.net.UnixDomainSocketAddress
import java.nio.channels.FileChannel
import java.nio.channels.ServerSocketChannel
import java.nio.channels.SocketChannel
import java.nio.file.StandardOpenOption.CREATE
import java.nio.file.StandardOpenOption.WRITE
import javax.imageio.ImageIO
import javax.swing.SwingUtilities

/** On Windows and macOS. A locked file shows that the app runs, and a socket next to it wakes that one. */
class JavaDesktop private constructor(private val open: () -> Unit) : Desktop {
    private var icon: TrayIcon? = null
    private var shown: List<Any>? = null
    override val hasTray get() = icon != null

    private fun start() {
        if (!SystemTray.isSupported()) return
        val i = TrayIcon(ImageIO.read(JavaDesktop::class.java.getResource("/icon.png")), "sovmesh").apply { isImageAutoSize = true }
        // On macOS a click opens the menu, and the icon in the Dock opens the window.
        if (MAC) java.awt.Desktop.getDesktop().addAppEventListener(java.awt.desktop.AppReopenedListener { open() })
        else i.addMouseListener(object : MouseAdapter() {
            override fun mouseClicked(e: MouseEvent) { if (e.button == MouseEvent.BUTTON1) open() }
        })
        try {
            SystemTray.getSystemTray().add(i)
            icon = i
        } catch (e: java.awt.AWTException) {
            System.err.println("no icon near the clock: $e")
        }
    }

    override fun show(tip: String, menu: List<Entry>) = SwingUtilities.invokeLater {
        val i = icon ?: return@invokeLater
        if (i.toolTip != tip) i.toolTip = tip
        fun shape(l: List<Entry>): List<Any> = l.map { listOf(it.text, it.action != null, shape(it.inside)) }
        if (shape(menu) == shown) return@invokeLater // a new menu would close the open one
        shown = shape(menu)
        i.popupMenu = PopupMenu().apply { fill(this, menu) }
    }

    private fun fill(to: Menu, entries: List<Entry>) {
        for (e in entries) when {
            e.text.isEmpty() -> to.addSeparator()
            e.inside.isNotEmpty() -> to.add(Menu(e.text).also { fill(it, e.inside) })
            else -> to.add(MenuItem(e.text).apply { isEnabled = e.action != null; addActionListener { e.action?.invoke() } })
        }
    }

    override fun tell(title: String, text: String) = if (MAC) runCatching {
        // Java's own way shows nothing on a newer macOS.
        ProcessBuilder("/usr/bin/osascript", "-e", "on run a", "-e", "display notification (item 2 of a) with title (item 1 of a)", "-e", "end run", title, text)
            .redirectErrorStream(true).redirectOutput(ProcessBuilder.Redirect.DISCARD).start()
        Unit
    }.getOrDefault(Unit) else SwingUtilities.invokeLater { icon?.displayMessage(title, text, TrayIcon.MessageType.INFO) }

    override fun close() { icon?.let { SystemTray.getSystemTray().remove(it) } }

    companion object {
        /** Held until the app ends. */
        private var lock: FileChannel? = null

        fun connect(quiet: Boolean, running: () -> Unit, open: () -> Unit): Desktop? {
            val dir = File(if (MAC) Local.library.path else System.getenv("LOCALAPPDATA") ?: System.getProperty("user.home"), "sovmesh").apply { mkdirs() }
            val address = UnixDomainSocketAddress.of(File(dir, "app.sock").path)
            try {
                val c = FileChannel.open(File(dir, "app.lock").toPath(), CREATE, WRITE)
                if (c.tryLock() == null) {
                    c.close()
                    if (!quiet) try { SocketChannel.open(address).close() } catch (_: java.io.IOException) {}
                    running()
                    return null
                }
                lock = c
                File(dir, "app.sock").delete()
                val s = ServerSocketChannel.open(StandardProtocolFamily.UNIX).bind(address)
                Thread({ while (true) { s.accept().close(); open() } }, "desktop").apply { isDaemon = true }.start()
            } catch (e: java.io.IOException) {
                System.err.println("cannot see whether the app runs already: $e")
            }
            return JavaDesktop(open).also { w -> SwingUtilities.invokeAndWait { w.start() } }
        }
    }
}
