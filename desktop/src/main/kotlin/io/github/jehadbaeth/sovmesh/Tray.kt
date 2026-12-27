package io.github.jehadbaeth.sovmesh

import java.awt.RenderingHints
import java.awt.image.BufferedImage
import java.util.concurrent.Executors
import javax.imageio.ImageIO
import org.freedesktop.dbus.DBusPath
import org.freedesktop.dbus.connections.impl.DBusConnection
import org.freedesktop.dbus.connections.impl.DBusConnectionBuilder
import org.freedesktop.dbus.exceptions.DBusExecutionException
import org.freedesktop.dbus.interfaces.DBus
import org.freedesktop.dbus.interfaces.Properties
import org.freedesktop.dbus.types.UInt32
import org.freedesktop.dbus.types.Variant

/** One line of the menu. Without a text it is a separating line. */
data class Entry(val text: String = "", val inside: List<Entry> = emptyList(), val action: (() -> Unit)? = null)

private const val NAME = "io.github.jehadbaeth.sovmesh"
private const val APP = "/io/github/jehadbaeth/sovmesh"
private const val ITEM = "/StatusNotifierItem"
private const val MENU = "/MenuBar"
private const val WATCHER = "org.kde.StatusNotifierWatcher"

/** The connection to the desktop: the icon near the clock, and the promise that the app runs only once. */
interface Desktop {
    val hasTray: Boolean
    fun show(tip: String, menu: List<Entry>)
    /** A short notice that goes away by itself. */
    fun tell(title: String, text: String)
    fun close()

    companion object {
        /**
         * Null if there is no connection. If the app runs already, that one
         * opens its window (unless [quiet]) and [running] is called.
         */
        fun connect(quiet: Boolean, running: () -> Unit, open: () -> Unit): Desktop? =
            if (WINDOWS || MAC) JavaDesktop.connect(quiet, running, open) else BusDesktop.connect(quiet, running, open)
    }
}

/** On Linux. Java's own tray icon gets no clicks on KDE. */
class BusDesktop private constructor(private val bus: DBusConnection, private val open: () -> Unit) : Desktop {
    @Volatile private var tip = "sovmesh"
    @Volatile private var entries = listOf<Entry>()
    @Volatile private var nodes = mapOf<Int, Entry>()
    @Volatile private var revision = 1L
    @Volatile override var hasTray = false
        private set
    private val later = Executors.newSingleThreadExecutor { Thread(it, "desktop").apply { isDaemon = true } }

    private inner class Opener : Bus.App {
        override fun Open() = open()
        override fun getObjectPath() = APP
    }

    /** The library's own way to offer properties leaves out the wrapping that lists need. */
    private abstract class WithProperties : Properties {
        abstract fun all(): Map<String, Variant<*>>
        @Suppress("UNCHECKED_CAST")
        override fun <A> Get(of: String, name: String): A = (all()[name] ?: throw DBusExecutionException("no property $name")) as A
        override fun GetAll(of: String) = all()
        override fun <A> Set(of: String, name: String, value: A) = throw DBusExecutionException("read only")
    }

    private inner class Icon : WithProperties(), Bus.Item {
        private val pictures = Variant(listOf(22, 32, 48, 64).map(::picture), "a(iiay)")
        override fun getObjectPath() = ITEM
        override fun all() = mapOf(
            "Category" to Variant("ApplicationStatus"), "Id" to Variant("sovmesh"), "Title" to Variant("sovmesh"),
            "Status" to Variant("Active"), "IconName" to Variant(""), "IconPixmap" to pictures,
            "ToolTip" to Variant(Bus.ToolTip("", listOf(), "sovmesh", tip), "(sa(iiay)ss)"),
            "ItemIsMenu" to Variant(false), "Menu" to Variant(DBusPath(MENU)),
        )
        override fun Activate(x: Int, y: Int) = open()
        override fun SecondaryActivate(x: Int, y: Int) = open()
        override fun ContextMenu(x: Int, y: Int) = Unit // the desktop shows our menu itself
        override fun Scroll(delta: Int, orientation: String) = Unit
    }

    private inner class Menu : WithProperties(), Bus.Menu {
        override fun getObjectPath() = MENU
        override fun all() = mapOf("Version" to Variant(UInt32(3)), "TextDirection" to Variant(if (Words.rtl) "rtl" else "ltr"), "Status" to Variant("normal"))

        private fun properties(id: Int): Map<String, Variant<*>> {
            val e = nodes[id]
            return when {
                e == null || id == 0 -> mapOf("children-display" to Variant("submenu"))
                e.text.isEmpty() -> mapOf("type" to Variant("separator"))
                e.inside.isNotEmpty() -> mapOf("label" to Variant(e.text.replace("_", "__")), "children-display" to Variant("submenu"))
                else -> mapOf("label" to Variant(e.text.replace("_", "__")), "enabled" to Variant(e.action != null))
            }
        }

        private fun node(id: Int, depth: Int): Bus.Node {
            val inside = nodes[id]?.inside.orEmpty()
            return Bus.Node(id, properties(id), if (depth == 0) listOf() else inside.map { e ->
                Variant(node(nodes.entries.first { it.value === e }.key, depth - 1), "(ia{sv}av)")
            })
        }

        override fun GetLayout(parent: Int, depth: Int, names: List<String>) = Bus.Layout(UInt32(revision), node(parent, depth))
        override fun GetGroupProperties(ids: List<Int>, names: List<String>) =
            ids.ifEmpty { nodes.keys.toList() }.filter { it in nodes }.map { Bus.Properties(it, properties(it)) }
        override fun GetProperty(id: Int, name: String): Variant<*> = properties(id)[name] ?: Variant("")
        override fun Event(id: Int, event: String, data: Variant<*>, time: UInt32) {
            if (event == "clicked") nodes[id]?.action?.let { javax.swing.SwingUtilities.invokeLater(it) }
        }
        override fun AboutToShow(id: Int) = false
    }

    /** Shows the icon, if this desktop has a place for it, also after the desktop restarts its panel. */
    private fun start() {
        bus.exportObject(ITEM, Icon())
        bus.exportObject(MENU, Menu())
        bus.addSigHandler(DBus.NameOwnerChanged::class.java) { s ->
            if (s.name == WATCHER) later.execute { if (s.newOwner.isEmpty()) hasTray = false else register() }
        }
        register()
    }

    private fun register() {
        hasTray = try {
            bus.getRemoteObject(WATCHER, "/StatusNotifierWatcher", Bus.Watcher::class.java).RegisterStatusNotifierItem(bus.uniqueName)
            true
        } catch (e: Exception) { false }
    }

    override fun show(tip: String, menu: List<Entry>) = later.execute {
        fun shape(l: List<Entry>): List<Any> = l.map { listOf(it.text, it.action != null, shape(it.inside)) }
        val changed = shape(menu) != shape(entries)
        if (changed || nodes.isEmpty()) {
            entries = menu
            var next = 0
            val all = mutableMapOf<Int, Entry>()
            fun add(e: Entry) { all[next++] = e; e.inside.forEach(::add) }
            add(Entry("menu", menu.map { it.copy(inside = it.inside.map { i -> i.copy() }) }))
            nodes = all
            revision++
            try { bus.sendMessage(Bus.Menu.LayoutUpdated(MENU, UInt32(revision), 0)) } catch (_: Exception) {}
        }
        if (tip != this.tip) {
            this.tip = tip
            try { bus.sendMessage(Bus.Item.NewToolTip(ITEM)) } catch (_: Exception) {}
        }
    }

    override fun tell(title: String, text: String) = later.execute {
        try {
            bus.getRemoteObject("org.freedesktop.Notifications", "/org/freedesktop/Notifications", Bus.Notifications::class.java)
                .Notify("sovmesh", UInt32(0), "network-workgroup", title, text.replace("&", "&amp;").replace("<", "&lt;"), listOf(), mapOf(), -1)
        } catch (e: Exception) { System.err.println("no notice: $e") }
    }

    override fun close() { try { bus.disconnect() } catch (_: Exception) {} }

    companion object {
        fun connect(quiet: Boolean, running: () -> Unit, open: () -> Unit): Desktop? {
            val bus = try {
                DBusConnectionBuilder.forSessionBus().withShared(false).build()
            } catch (e: Exception) { return null }
            val d = BusDesktop(bus, open)
            try {
                bus.exportObject(APP, d.Opener())
                try {
                    bus.requestBusName(NAME)
                } catch (e: Exception) {
                    if (!quiet) bus.getRemoteObject(NAME, APP, Bus.App::class.java).Open()
                    bus.disconnect()
                    running()
                    return null
                }
                d.start()
            } catch (e: Exception) {
                System.err.println("no icon near the clock: $e")
            }
            return d
        }

        private fun picture(size: Int): Bus.Picture {
            val from = ImageIO.read(BusDesktop::class.java.getResource("/icon.png"))
            val to = BufferedImage(size, size, BufferedImage.TYPE_INT_ARGB)
            to.createGraphics().apply {
                setRenderingHint(RenderingHints.KEY_INTERPOLATION, RenderingHints.VALUE_INTERPOLATION_BICUBIC)
                setRenderingHint(RenderingHints.KEY_ANTIALIASING, RenderingHints.VALUE_ANTIALIAS_ON)
                // In halves, or the small sizes look rough.
                var i = from
                while (i.width >= size * 2) i = BufferedImage(i.width / 2, i.height / 2, BufferedImage.TYPE_INT_ARGB).also { h ->
                    h.createGraphics().apply { setRenderingHint(RenderingHints.KEY_INTERPOLATION, RenderingHints.VALUE_INTERPOLATION_BILINEAR); drawImage(i, 0, 0, h.width, h.height, null); dispose() }
                }
                drawImage(i, 0, 0, size, size, null)
                dispose()
            }
            val b = java.nio.ByteBuffer.allocate(size * size * 4) // big endian, as the desktop wants it
            for (p in to.getRGB(0, 0, size, size, null, 0, size)) b.putInt(p)
            return Bus.Picture(size, size, b.array())
        }
    }
}
