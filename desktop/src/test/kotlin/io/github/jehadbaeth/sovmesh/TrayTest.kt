package io.github.jehadbaeth.sovmesh

import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger
import kotlin.test.*
import org.freedesktop.dbus.connections.impl.DBusConnectionBuilder
import org.freedesktop.dbus.interfaces.Properties
import org.freedesktop.dbus.types.UInt32
import org.freedesktop.dbus.types.Variant

/** Plays the desktop's side, on the private bus that test.sh starts. */
class TrayTest {
    private class Panel : Bus.Watcher {
        val items = CopyOnWriteArrayList<String>()
        override fun getObjectPath() = "/StatusNotifierWatcher"
        override fun RegisterStatusNotifierItem(service: String) { items += service }
    }

    private fun until(what: String, ok: () -> Boolean) {
        repeat(100) { if (ok()) return; Thread.sleep(50) }
        fail("not in time: $what")
    }

    @Test
    fun iconAndSingleStart() {
        if (WINDOWS || MAC) return // this is about the desktop bus of Linux
        val panel = DBusConnectionBuilder.forSessionBus().withShared(false).build()
        val opened = AtomicInteger()
        val app = assertNotNull(Desktop.connect(false, { fail("nothing runs yet") }) { opened.incrementAndGet() })
        assertFalse(app.hasTray, "there is no panel yet")

        val w = Panel()
        panel.exportObject(w.objectPath, w)
        panel.requestBusName("org.kde.StatusNotifierWatcher")
        until("the icon appears when a panel starts") { app.hasTray && w.items.size == 1 }

        val item = panel.getRemoteObject(w.items[0], "/StatusNotifierItem", Bus.Item::class.java)
        item.Activate(5, 5)
        until("one click opens") { opened.get() == 1 }

        val clicked = AtomicInteger()
        app.show("Connected", listOf(Entry("Connected"), Entry("Open") { clicked.incrementAndGet() }, Entry(),
            Entry("Copy", listOf(Entry("a_b") { clicked.addAndGet(10) }))))
        val props = panel.getRemoteObject(w.items[0], "/StatusNotifierItem", Properties::class.java)
        until("the tip changes") { (props.GetAll("org.kde.StatusNotifierItem")["ToolTip"]?.value as? Array<*>)?.last() == "Connected" }
        assertEquals("/MenuBar", props.GetAll("org.kde.StatusNotifierItem")["Menu"]?.value.toString())

        val menu = panel.getRemoteObject(w.items[0], "/MenuBar", Bus.Menu::class.java)
        val all = menu.GetGroupProperties(listOf(), listOf()).associate { it.id to it.properties }
        fun id(label: String) = all.entries.first { it.value["label"]?.value == label }.key
        assertEquals(false, all[id("Connected")]!!["enabled"]!!.value)
        for (l in listOf("Open", "a__b")) menu.Event(id(l), "clicked", Variant(0), UInt32(0))
        until("menu lines work") { clicked.get() == 11 }

        var second = false
        assertNull(Desktop.connect(false, { second = true }) { fail("the second start must not open") })
        assertTrue(second)
        until("a second start opens the first one") { opened.get() == 2 }
        second = false
        assertNull(Desktop.connect(true, { second = true }) {})
        Thread.sleep(200)
        assertTrue(second && opened.get() == 2, "a quiet second start changes nothing")

        app.close()
        val next = assertNotNull(Desktop.connect(false, { fail("the first one is closed") }) {})
        next.close()
        panel.disconnect()
    }
}
