package io.github.jehadbaeth.sovmesh

import kotlin.test.*

class ModelTest {
    private fun status(vararg d: Device, home: Boolean = true) = parseStatus("""{"role":"device","hub_ok":$home}""").copy(devices = d.toList())
    private fun tv(state: String) = Device("tv", "10.77.0.9", state)

    @Test
    fun tellsWhenAChosenDeviceHasGone() {
        val w = Watch(180)
        val chosen = setOf("10.77.0.9")
        fun look(state: String, at: Long, home: Boolean = true) = w.look(status(tv(state), home = home), chosen, at).map { it.second }
        assertEquals(listOf(), look("offline", 0), "it was never there")
        assertEquals(listOf(), look("online", 10))
        assertEquals(listOf(), look("offline", 20))
        assertEquals(listOf(), look("direct", 100), "a short gap")
        assertEquals(listOf(), look("offline", 110))
        assertEquals(listOf(), look("offline", 280))
        assertEquals(listOf(false), look("offline", 290))
        assertEquals(listOf(), look("offline", 900), "told only once")
        assertEquals(listOf(true), look("online", 1000))
        assertEquals(listOf(), look("offline", 2000, home = false), "without home nobody knows")
        assertEquals(listOf(), look("offline", 3000, home = false))
        assertEquals(listOf(), w.look(status(tv("offline")), setOf(), 9000), "not chosen")
    }

    @Test
    fun rulesInBothDirections() {
        for (t in listOf("none", "media:8096,80-90 hub internet home", "tv")) assertEquals(t, Access.of(Device("x", "", "", access = t)).toString())
        assertEquals("all", Access.of(Device("x", "", "")).toString())
        assertEquals("all ends=5", Access.of(Device("x", "", "", access = "all", ends = 5)).toString())
        assertEquals("tv:80,90-95", Access(false, mapOf("tv" to "80, 90 - 95")).toString())
        assertEquals("Nothing", accessText(Access(false)))
        assertEquals("tv (port 80), the internet through home", accessText(Access(false, mapOf("tv" to "80", "internet" to ""))))
    }

    @Test
    fun oldServiceWithoutNewFields() {
        val s = parseStatus("""{"role":"hub","devices":[{"name":"a","address":"10.77.0.2","state":"online"}]}""")
        assertTrue(s.can.isEmpty() && s.offers.isEmpty() && !s.starting && !s.devices[0].files)
        assertEquals(setOf("home"), parseStatus("""{"offers":{"home":true}}""").offers)
    }

    @Test
    fun searchStartsAtTenDevices() {
        val few = List(9) { Device("d$it", "10.77.0.${it + 2}", "online") }
        val many = few + Device("tv", "10.77.0.99", "online", host = "Living-Room")
        assertEquals(9, found(few, "tv").size)
        assertEquals(listOf("tv"), found(many, " living").map { it.name })
        assertEquals(listOf("tv"), found(many, "0.99").map { it.name })
        assertEquals(10, found(many, "").size)
    }
}
