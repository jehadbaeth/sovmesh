package io.github.jehadbaeth.sovmesh

import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.toAwtImage
import androidx.compose.ui.test.*
import java.io.File
import javax.imageio.ImageIO
import kotlin.test.*

@OptIn(ExperimentalTestApi::class)
class MapTest {
    private val names = listOf("phone", "macbook", "tv", "windows", "tablet", "old-laptop", "work-laptop", "guest-phone", "nas", "a-very-long-device-name-here", "eleventh")
    private fun status(n: Int, extra: Long = 0) = parseStatus("""{"role":"device","hub_ok":true}""").copy(
        address = "10.77.0.2", name = "desktop", me = Device("", "", "", host = "desktop"),
        devices = listOf(Device("hub", "10.77.0.1", "online", hub = true, host = "homelab")) + names.take(n).mapIndexed { i, x ->
            Device(x, "10.77.0.${3 + i}", when (i % 4) { 1 -> "through the hub"; 3 -> "offline"; else -> "direct" }, received = if (i == 0) extra else 0, lastSeen = if (i % 4 == 3) System.currentTimeMillis() / 1000 - 7200 else 0)
        },
    )

    private fun picture(n: Int, w: Int, h: Int) = runDesktopComposeUiTest(w, h) {
        val opened = mutableListOf<String>()
        setContent { Theme(false, calm = false) { MeshMap(status(n), "desktop", Modifier.fillMaxSize()) { opened += it } } }
        waitForIdle()
        System.getenv("MESH_TEST_DIR")?.let { ImageIO.write(onRoot().captureToImage().toAwtImage(), "png", File(it, "shots/map-$w-$n.png").apply { parentFile.mkdirs() }) }
        val shown = onMap(status(n).devices.filter { !it.hub }, null, if (w > h) ON_WIDE_MAP else ON_NARROW_MAP).map { it.address }
        for (a in shown) onNodeWithContentDescription("$a,", substring = true).performClick()
        assertEquals(shown, opened, "each device can be reached with $n of them")
    }

    @Test
    fun withFewAndManyDevices() { for (n in listOf(0, 1, 2, 3, 5, 8, 11)) { picture(n, 860, 540); picture(n, 350, 420) } }

    @Test
    fun aLineIsBusyOnlyWhileDataFlows() {
        val p = Pulse()
        assertEquals(setOf(), p.look(status(3, 5_000_000), 1_000_000), "what came before nobody knows")
        assertEquals(setOf(), p.look(status(3, 5_000_300), 1_001_000), "keeping it open is nothing")
        assertEquals(setOf("10.77.0.3"), p.look(status(3, 6_000_000), 1_002_000))
        assertEquals(setOf("10.77.0.3"), p.look(status(3, 6_000_000), 1_003_000), "no flicker")
        assertEquals(setOf(), p.look(status(3, 6_000_000), 1_005_000))
    }

    @Test
    fun theChosenDeviceIsAlwaysOnTheMap() {
        val all = status(11).devices.filter { !it.hub }
        val few = onMap(all, "10.77.0.6", 5)
        assertEquals(5, few.size); assertTrue(few.any { it.address == "10.77.0.6" }, "although it is off")
        assertTrue(onMap(all, null, 5).all { it.reachable })
    }

    @Test
    fun signsFitToTheDevices() {
        fun of(name: String, os: String) = signOf(Device(name, "", "", os = os))
        assertEquals(Signs.phone, of("s20", "Android 13")); assertEquals(Signs.tv, of("living", "Android TV 14"))
        assertEquals(Signs.laptop, of("air", "macOS 26")); assertEquals(Signs.computer, of("desk", "Windows 10")); assertEquals(Signs.home, signOf(Device("x", "", "", hub = true)))
    }
}
