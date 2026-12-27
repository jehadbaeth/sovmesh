package io.github.jehadbaeth.sovmesh

import androidx.compose.ui.semantics.SemanticsProperties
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
import kotlinx.coroutines.runBlocking
import kotlin.test.*

/** Uses three real services, started by test.sh: a hub, and two computers that are in no mesh yet. */
@OptIn(ExperimentalTestApi::class)
class AppTest {
    private val dir = System.getenv("MESH_TEST_DIR") ?: error("please run test.sh")
    private val shots = File(dir, "shots").apply { mkdirs() }
    private fun app(name: String) = AppState(Service("$dir/$name.sock"), File(dir, "down-$name"))

    private fun show(name: String, dark: Boolean = false, place: Place = Place.DEVICES, test: ComposeUiTest.(AppState) -> Unit) = runDesktopComposeUiTest(980, 720) {
        val app = app(name)
        app.go(place)
        setContent {
            LaunchedEffect(Unit) { while (true) { app.refresh(); delay(300) } }
            Theme(dark) { App(app) }
        }
        test(app)
    }

    private fun ComposeUiTest.shot(name: String, node: SemanticsNodeInteraction = onAllNodes(isRoot()).onLast()) =
        node.captureToImage().toAwtImage().also { ImageIO.write(it, "png", File(shots, "$name.png")) }

    private fun ComposeUiTest.until(text: String, seconds: Long = 15) = try {
        waitUntil("shows $text", seconds * 1000) { onAllNodesWithText(text, substring = true).fetchSemanticsNodes().isNotEmpty() }
    } catch (e: ComposeTimeoutException) {
        val there = onAllNodes(SemanticsMatcher("has text") { SemanticsProperties.Text in it.config }).fetchSemanticsNodes().flatMap { it.config[SemanticsProperties.Text] }
        throw AssertionError("\"$text\" did not come. There is: $there", e)
    }

    /** Devices are pictures on a map. Their description has the name, the address and the state. */
    private fun ComposeUiTest.device(says: String) = onNodeWithContentDescription(says, substring = true)
    private fun ComposeUiTest.there(says: String, seconds: Long = 15) =
        waitUntil("the map shows $says", seconds * 1000) { onAllNodesWithContentDescription(says, substring = true).fetchSemanticsNodes().isNotEmpty() }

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
            there("Direct", 25)
            device("Direct").performClick()
            onNodeWithText("Measure").performClick()
            until("of 4", 10); shot("device")
            onNodeWithText("Stop").performClick()
            onNodeWithText("Show details").performScrollTo().performClick()
            until("Noise_IKpsk2_25519_ChaChaPoly_BLAKE2s"); until("Only the two devices"); until("Last handshake")
            until(app("b").service.status().key); until(app("a").service.status().key)
            onNodeWithText("Public key of this device").performScrollTo(); shot("encryption")
            onNodeWithText("Hide details").performScrollTo().performClick()
            onNodeWithText("Protocol").assertDoesNotExist()
            onAllNodes(isToggleable()).onFirst().performClick()
            until("Turn it on to reach your devices."); shot("off")
            onAllNodes(isToggleable()).onFirst().performClick()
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
            there("10.77.0.2")
            device("10.77.0.2").performClick()
            onNodeWithText("May add and remove devices").performScrollTo(); shot("right")
            onAllNodes(isToggleable())[1].performClick()
            onNodeWithText("Settings").performClick()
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
        files(hub, laptop)
        guest(hub)
        services()
        checkAndLog()
        languages()
        assertEquals(listOf("laptop", "tablet", "tv"), hub.status().devices.map { it.name })
        assertFails { laptop.remove("tv") }
        show("a") {
            there("tv")
            device("tv").performClick()
            until("Nobody has used this code yet"); shot("invitation")
            onNodeWithText("Withdraw this invitation").performScrollTo().performClick()
            onNodeWithText("PIN of your mesh").performTextInput("408216"); shot("withdraw")
            onNodeWithText("Withdraw").performClick()
            waitUntil("tv gone", 8000) { onAllNodesWithContentDescription("Waiting for its code", substring = true).fetchSemanticsNodes().isEmpty() }
        }
        show("hub", dark = true) {
            there("10.77.0.3")
            device("10.77.0.3").performClick()
            onNodeWithText("Rename").performScrollTo().performClick()
            onNodeWithText("New name").performTextReplacement("my-tablet")
            onNodeWithText("Save").performClick()
            until("my-tablet.mesh")
            onNodeWithText("Measure").performScrollTo().performClick()
            until("of 3", 10); shot("hub-dark")
            onNodeWithText("Remove this device").performScrollTo().performClick()
            onNodeWithText("Remove").performClick()
            waitUntil("tablet gone", 5000) { onAllNodesWithContentDescription("10.77.0.3", substring = true).fetchSemanticsNodes().isEmpty() }
        }
        assertEquals(listOf("laptop"), hub.status().devices.map { it.name })
    }

    /** From the hub to the laptop and back, with the app of the laptop taking them out. */
    private fun files(hub: Service, laptop: Service) {
        val bytes = kotlin.random.Random(1).nextBytes(9_000_001)
        val photo = File(dir, "photo ü.jpg").apply { writeBytes(bytes) }
        val other = app("a")
        fun taken(name: String) = File(dir, "down-a/$name").let { it.exists() && it.readBytes().contentEquals(bytes) }
        show("hub") { app ->
            there("10.77.0.2")
            device("10.77.0.2").performClick()
            waitUntil("files are possible", 15_000) { app.status!!.devices.first { it.name == "laptop" }.files }
            onNodeWithText("Send files").performScrollTo().assertIsEnabled()
            val to = app.status!!.devices.first { it.name == "laptop" }
            app.send(to, listOf(photo))
            until("Clear", 20); onNodeWithText("Clear").performScrollTo(); shot("files")
            onNodeWithText("Clear").performScrollTo().performClick()
            waitUntil("cleared", 5000) { hub.files().isEmpty() }
            runBlocking { other.refresh() }
            waitUntil("saved", 10_000) { taken("photo ü.jpg") }
            app.send(to, listOf(photo))
            waitUntil("saved beside the first", 20_000) { runBlocking { other.refresh() }; taken("photo ü (1).jpg") }
            app.send(to, listOf(File(dir, "missing")))
            until("missing was not sent")
        }
        assertEquals(listOf(), laptop.files())
        assertEquals(listOf("photo ü.jpg", "photo ü (1).jpg"), other.saved.map { it.name })
        assertEquals(2, File(dir, "down-a").list()!!.size, "nothing unfinished is left")
    }

    private fun guest(hub: Service) = show("hub") {
        until("Add a device")
        onNodeWithText("Add a device").performClick()
        onNodeWithText("Name").performTextInput("guest")
        onNodeWithText("It belongs to a guest").performClick()
        onAllNodes(isToggleable() and hasAnyAncestor(isDialog())).onFirst().performClick()
        onNodeWithText("Ports, empty for all").performTextInput("8096, 80-90")
        onNodeWithText("1 week").performScrollTo().performClick(); shot("guest")
        onNodeWithText("Next").performClick()
        until("Scan this code")
        onNodeWithText("Close").performClick()
        val d = hub.status().devices.first { it.name == "guest" }
        assertTrue(d.access.endsWith(":8096,80-90"), d.access)
        assertTrue(d.ends > System.currentTimeMillis() / 1000 + 6 * 86400)
        there(d.address)
        device(d.address).performClick()
        until("(port 8096,80-90)")
        onNodeWithText("Change").performScrollTo(); shot("access")
        onNodeWithText("Change").performClick()
        onNodeWithText("Everything").performClick()
        onNodeWithText("Always").performScrollTo().performClick()
        onNodeWithText("Save").performClick()
        waitUntil("no limit", 8000) { hub.status().devices.first { it.name == "guest" }.run { access.isEmpty() && ends == 0L } }
        hub.remove("guest")
    }

    private fun services() = show("a", place = Place.SERVICES) { app ->
        until("look for their web pages")
        onNodeWithText("Add a page").performClick()
        onNodeWithText("Name of the page").performTextInput("Films")
        onNodeWithText("Port, the number after the colon").performTextInput("8096")
        onNodeWithText("Save").performClick()
        until("Favourites"); until("Films")
        assertEquals(listOf("10.77.0.1:8096"), app.shelf.favourites)
        assertEquals(app.shelf, Local.shelf)
        onNodeWithText("Devices").performClick()
        until("You can reach your devices.")
    }

    private fun checkAndLog() = show("a", place = Place.SETTINGS) {
        until("Network check")
        onNodeWithText("Network check and log").performScrollTo().performClick()
        waitUntil("the check has ended", 20_000) { onAllNodesWithText("Check again").fetchSemanticsNodes().isNotEmpty() && onAllNodes(isEnabled() and hasText("Check again")).fetchSemanticsNodes().isNotEmpty() }
        shot("check")
        onNodeWithText("Show the log").performScrollTo().performClick()
        until("hub connected after")
        onNodeWithText("Refresh").performScrollTo(); shot("log")
    }

    /** The same windows in the other languages, where words are longer or run the other way. */
    private fun languages() {
        for (l in listOf("de", "ar")) try {
            Words.choice = l
            show("a") {
                until(t("You can reach your devices."))
                waitUntil("home on the map", 15_000) { onAllNodesWithContentDescription("10.77.0.1", substring = true).fetchSemanticsNodes().isNotEmpty() }
                shot("$l-devices")
                device("10.77.0.1").performClick()
                until(t("Address")); shot("$l-device")
                onNodeWithText(t("Show details")).performScrollTo().performClick()
                onNodeWithText(t("Public key of this device")).performScrollTo(); shot("$l-encryption")
            }
            show("a", place = Place.SETTINGS) {
                until(t("Language")); shot("$l-settings")
                onNodeWithText(t("Network check and log")).performScrollTo().performClick(); until(t("Check again")); onNodeWithText(t("Check again")).performScrollTo(); shot("$l-check")
            }
            show("hub", place = Place.SETTINGS) { until(t("PIN for your devices")); shot("$l-hub") }
            show("hub") { until(t("Add a device")); onNodeWithText(t("Add a device")).performClick(); until(t("It belongs to a guest")); onNodeWithText(t("It belongs to a guest")).performClick(); shot("$l-guest") }
            show("missing") { until(t("Set up")); shot("$l-install") }
        } finally { Words.choice = "" }
    }

    @Test
    fun withoutService() = show("missing") { until("Set up"); shot("install") }
}
