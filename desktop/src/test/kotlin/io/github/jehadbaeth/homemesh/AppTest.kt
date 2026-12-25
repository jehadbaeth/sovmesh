package io.github.jehadbaeth.homemesh

import androidx.compose.ui.test.*
import java.io.File
import javax.imageio.ImageIO
import androidx.compose.ui.graphics.toAwtImage
import androidx.compose.runtime.LaunchedEffect
import com.google.zxing.BinaryBitmap
import com.google.zxing.MultiFormatReader
import com.google.zxing.client.j2se.BufferedImageLuminanceSource
import com.google.zxing.common.HybridBinarizer
import kotlinx.coroutines.delay
import kotlin.test.*

/** Uses three real services, started by test.sh: a hub, and two computers that are in no mesh yet. */
@OptIn(ExperimentalTestApi::class)
class AppTest {
    private val dir = System.getenv("MESH_TEST_DIR") ?: error("please run test.sh")
    private val shots = File(dir, "shots").apply { mkdirs() }
    private fun app(name: String) = AppState(Service("$dir/$name.sock"))

    private fun show(name: String, dark: Boolean = false, test: ComposeUiTest.(AppState) -> Unit) = runDesktopComposeUiTest(980, 720) {
        val app = app(name)
        setContent {
            LaunchedEffect(Unit) { while (true) { app.refresh(); delay(300) } }
            Theme(dark) { App(app) }
        }
        test(app)
    }

    private fun ComposeUiTest.shot(name: String, node: SemanticsNodeInteraction = onAllNodes(isRoot()).onLast()) =
        node.captureToImage().toAwtImage().also { ImageIO.write(it, "png", File(shots, "$name.png")) }

    private fun ComposeUiTest.until(text: String, seconds: Long = 15) = waitUntil("shows $text", seconds * 1000) {
        onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty()
    }

    @Test
    fun wholeStory() {
        val hub = Service("$dir/hub.sock")
        show("hub") {
            until("What is this computer?"); shot("setup")
            onNodeWithText("Make it the meeting point").performClick()
            onNodeWithText("Port").performTextReplacement(System.getenv("MESH_TEST_PORT"))
            onNodeWithText("Start").performScrollTo().performClick()
            until("Your devices find each other")
            onNodeWithText("Add a device").performClick()
            onNodeWithText("Name").performTextInput("My Laptop!")
            onNodeWithText("Next").assertIsNotEnabled()
            onNodeWithText("Name").performTextReplacement("Laptop")
            onNodeWithText("Next").performClick()
            until("Scan this code"); until("It works once")
            val seen = MultiFormatReader().decode(BinaryBitmap(HybridBinarizer(BufferedImageLuminanceSource(shot("code"))))).text
            assertTrue(seen.startsWith("mesh1-"))
            Service("$dir/a.sock").join(seen)
            until("has joined"); shot("joined")
        }
        val code = hub.add("tablet")
        show("b") {
            until("Join with a code")
            onNodeWithText("Join with a code").performClick()
            onNodeWithText("Code, begins with mesh1-").performTextInput("mesh1-wrong")
            onNodeWithText("Join").performClick()
            until("not a complete code"); shot("wrong")
            onNodeWithText("Code, begins with mesh1-").performTextReplacement(code)
            onNodeWithText("Join").performClick()
            until("You can reach your devices.", 25)
            until("Connected directly", 25)
            onNodeWithText("Connected directly", substring = true).performClick()
            onNodeWithText("Measure").performClick()
            until("of 4", 10); shot("device")
            onNodeWithText("Stop").performClick()
            onNode(isToggleable()).performClick()
            until("Turn it on to reach your devices."); shot("off")
            onNode(isToggleable()).performClick()
            until("You can reach your devices.")
        }
        val laptop = Service("$dir/a.sock")
        show("a") {
            until("You can reach your devices.")
            onNodeWithText("Add a device").performClick()
            until("sudo mesh admin laptop"); shot("how-to-allow")
            onNodeWithText("Close").performClick()
        }
        show("hub") {
            until("10.77.0.2")
            onNodeWithText("10.77.0.2", substring = true).performClick()
            onNodeWithText("May add and remove devices").performScrollTo(); shot("right")
            onNode(isToggleable()).performClick()
            onNodeWithText("Settings").performScrollTo().performClick()
            onNodeWithText("Set a PIN").performClick()
            onNodeWithText("New PIN, 6 to 12 digits").performTextInput("408216")
            onNodeWithText("Once more").performTextInput("408217")
            onNodeWithText("Save").assertIsNotEnabled()
            onNodeWithText("Once more").performTextReplacement("408216"); shot("new-pin")
            onNodeWithText("Save").performClick()
            until("Set. Devices need it")
            waitUntil("the laptop has the right", 8000) { laptop.status().admin }
        }
        show("a") {
            until("You can reach your devices.")
            onNodeWithText("Add a device").performClick()
            onNodeWithText("Name").performTextInput("tablet")
            onNodeWithText("Next").assertIsNotEnabled()
            onNodeWithText("PIN of your mesh").performTextInput("999111")
            onNodeWithText("Next").performClick()
            until("Wrong PIN, 4 more"); shot("wrong-pin")
            onNodeWithText("PIN of your mesh").performTextInput("408216")
            onNodeWithText("Next").performClick()
            until("There is already a device called tablet")
            onNodeWithText("Name").performTextReplacement("tv")
            onNodeWithText("PIN of your mesh").performTextInput("408216")
            onNodeWithText("Next").performClick()
            until("Scan this code")
            val seen = MultiFormatReader().decode(BinaryBitmap(HybridBinarizer(BufferedImageLuminanceSource(shot("code-from-laptop"))))).text
            assertTrue(seen.startsWith("mesh1-"))
        }
        assertEquals(listOf("laptop", "tablet", "tv"), hub.status().devices.map { it.name })
        assertFails { laptop.remove("tv") }
        laptop.remove("tv", "408216")
        show("hub", dark = true) {
            until("tablet".let { "10.77.0.3" })
            onNodeWithText("10.77.0.3", substring = true).performClick()
            onNodeWithText("Rename").performScrollTo().performClick()
            onNodeWithText("New name").performTextReplacement("my-tablet")
            onNodeWithText("Save").performClick()
            until("my-tablet.mesh")
            onNodeWithText("Measure").performScrollTo().performClick()
            until("of 3", 10); shot("hub-dark")
            onNodeWithText("Remove this device").performScrollTo().performClick()
            onNodeWithText("Remove").performClick()
            waitUntil("tablet gone", 5000) { onAllNodesWithText("10.77.0.3", substring = true).fetchSemanticsNodes().isEmpty() }
        }
        assertEquals(listOf("laptop"), hub.status().devices.map { it.name })
    }

    @Test
    fun withoutService() = show("missing") { until("Set up"); shot("install") }
}
