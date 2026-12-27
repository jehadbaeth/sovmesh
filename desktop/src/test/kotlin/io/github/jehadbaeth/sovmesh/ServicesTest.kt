package io.github.jehadbaeth.sovmesh

import androidx.compose.runtime.*
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.toAwtImage
import androidx.compose.ui.graphics.toComposeImageBitmap
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.test.*
import java.awt.Color
import java.awt.RenderingHints
import java.awt.image.BufferedImage
import java.io.ByteArrayOutputStream
import java.io.File
import java.util.Base64
import javax.imageio.ImageIO
import kotlin.test.*

@OptIn(ExperimentalTestApi::class)
class ServicesTest {
    private val home = Device("home-server", "10.77.0.1", "online", hub = true, host = "home-server")
    private val names = listOf("Homepage", "Photos", "Paperless", "Bookmarks", "Logs", "Music", "Recipes", "Server status", "Calendar", "Git")
    private fun status(count: Int = names.size) = parseStatus("""{"role":"device","hub_ok":true}""").copy(
        address = "10.77.0.2", devices = listOf(home), services = names.take(count).mapIndexed { i, n -> Found("10.77.0.1", Shortcut(n, 3000 + i, false, if (i % 3 == 1) "$i" else "")) },
    )
    private fun key(i: Int) = "10.77.0.1:${3000 + i}"
    private fun item(s: Shelf, i: Int, st: Status = status()) = s.items(st).first { it.key == key(i) }

    @Test
    fun aStarMovesAPageToTheTopAndStays() {
        var s = Shelf()
        assertEquals(names.sorted(), s.items(status()).map { it.name })
        s = s.star(item(s, 4), true); s = s.star(item(s, 1), true)
        assertEquals(listOf("Logs", "Photos", "Bookmarks"), s.items(status()).take(3).map { it.name })
        s = s.move(key(1), key(4))
        assertEquals(listOf("Photos", "Logs"), s.items(status()).take(2).map { it.name })
        // Photos does not answer, Logs neither.
        val fewer = status(1)
        assertEquals(listOf(false, false, true), s.items(fewer).map { it.up })
        assertEquals("Photos", s.items(fewer)[0].name)
        // The device remembers the list while its home is away.
        assertTrue(s.items(status().copy(devices = listOf(home.copy(state = "offline")))).all { it.up == false })
        // With no page at all nobody knows whether the hub looks for them.
        assertNull(s.items(status(0))[0].up)
        s = s.star(item(s, 4), false)
        assertEquals(1, s.items(fewer).count { it.favourite })
    }

    @Test
    fun pagesOfSeveralComputers() {
        val pi = Device("pi", "10.77.0.4", "direct", host = "raspberry")
        val st = status(2).copy(me = Device("laptop", "", ""), devices = listOf(home, pi), services = status(2).services +
            Found("10.77.0.4", Shortcut("Printer", 3000, false)) + Found("10.77.0.4", Shortcut("Camera", 81, false)) + Found("10.77.0.2", Shortcut("Test page", 8080, false), closed = true))
        val all = Shelf().items(st)
        assertEquals(listOf("Homepage", "Photos", "Camera", "Printer", "Test page"), all.map { it.name }, "home first, this computer last")
        assertEquals("http://10.77.0.4:3000", all[3].url)
        assertEquals(listOf(false, true), all.takeLast(2).map { it.closed })
        assertTrue(all.all { it.up == true })
        val s = Shelf().star(all[3], true)
        assertEquals("Printer", s.items(st)[0].name)
        assertEquals(false, s.items(st.copy(devices = listOf(home, pi.copy(state = "offline"))))[0].up)
        assertEquals(false, s.items(st.copy(services = st.services.filter { it.page.name != "Printer" }))[0].up, "the Pi says it is gone")
        assertNull(s.items(st.copy(services = status(2).services))[0].up, "the Pi says nothing")
        runDesktopComposeUiTest(980, 720) {
            setContent { Theme(false) { ServicesPage(st, Shelf().star(all[0], true), Pictures(api) { org.jetbrains.skia.Image.makeFromEncoded(it).toComposeImageBitmap() }, "Ctrl", {}, {}, {}) } }
            for (t in listOf("home-server", "raspberry", "This computer")) onNodeWithText(t).assertExists()
            onNodeWithText("Port 8080, only on this computer. Its firewall keeps your other devices out.").assertExists()
            shot("services-computers")
            onNode(hasSetTextAction()).performTextInput("rasp")
            onNodeWithText("Camera").assertExists(); onNodeWithText("Photos").assertDoesNotExist()
        }
    }

    @Test
    fun namesHidingAndSaving() {
        var s = Shelf().star(item(Shelf(), 2), true).rename(key(2), " Papers ").hide(key(5), true).add("10.77.0.3", Shortcut("Printer", 80, true))
        assertEquals("Papers", item(s, 2).name)
        assertTrue(s.items(status()).search("").none { it.name == "Music" })
        assertEquals("Music", s.items(status()).search("mus").single().name)
        assertEquals("Papers", s.items(status()).search("paperless").single().name, "the old name is found too")
        assertEquals("https://10.77.0.3:80", s.items(status()).first { it.own }.url)
        assertEquals(s, Shelf.load(s.json()) { error("not asked") })
        s = s.rename(key(2), ""); assertEquals("Paperless", item(s, 2).name)
        s = s.forget("10.77.0.3:80"); assertTrue(s.items(status()).none { it.own })
        assertEquals(Shelf(), Shelf.load("broken {") { mapOf() })
    }

    @Test
    fun oldShortcutsBecomeFavourites() {
        val s = Shelf.load(null) { mapOf("10.77.0.1" to """[{"name":"My films","port":3001,"secure":false},{"name":"Other","port":99,"secure":true}]""", "10.77.0.5" to "broken") }
        assertEquals(listOf("My films", "Other"), s.items(status()).filter { it.favourite }.map { it.name })
        assertEquals(1, s.items(status()).count { it.page.port == 3001 }, "not shown twice")
    }

    /** A picture that nobody owns. */
    private val api = object : Api {
        override fun ask(method: String, path: String, body: String, pin: String): String {
            val m = BufferedImage(96, 96, BufferedImage.TYPE_INT_ARGB)
            m.createGraphics().apply {
                setRenderingHint(RenderingHints.KEY_ANTIALIASING, RenderingHints.VALUE_ANTIALIAS_ON)
                color = Color.getHSBColor(path.last().code * 0.17f, 0.7f, 0.8f); fillOval(4, 4, 88, 88); color = Color.WHITE; fillRoundRect(30, 30, 36, 36, 12, 12)
            }
            return ByteArrayOutputStream().also { ImageIO.write(m, "png", it) }.toByteArray().let { Base64.getEncoder().encodeToString(it) }
        }
    }

    private fun page(width: Int, height: Int, keyboard: String, dark: Boolean = false, test: ComposeUiTest.(() -> Shelf, List<String>) -> Unit) = runDesktopComposeUiTest(width, height) {
        var shelf by mutableStateOf(Shelf())
        val opened = mutableListOf<String>()
        val pictures = Pictures(api) { org.jetbrains.skia.Image.makeFromEncoded(it).toComposeImageBitmap() }
        setContent {
            var place by remember { mutableStateOf(Place.SERVICES) }
            Theme(dark) { Frame(place, keyboard.isNotEmpty(), { place = it }) { ServicesPage(status(), shelf, pictures, keyboard, { shelf = it }, {}) { opened += it.name } } }
        }
        test({ shelf }, opened)
    }

    private fun ComposeUiTest.star(name: String) { onNodeWithContentDescription("Make $name a favourite").performScrollTo().performClick(); waitForIdle() }
    private fun ComposeUiTest.shot(name: String) {
        Thread.sleep(300); waitForIdle()
        System.getenv("MESH_TEST_DIR")?.let { ImageIO.write(onAllNodes(isRoot()).onLast().captureToImage().toAwtImage(), "png", File(it, "shots/$name.png").apply { parentFile.mkdirs() }) }
    }

    @Test
    fun onAComputer() = page(980, 720, "Ctrl") { shelf, opened ->
        onNodeWithText("Tap the star of a page to keep it up here.").assertExists()
        for (n in listOf("Photos", "Homepage", "Music", "Paperless")) star(n)
        assertEquals(listOf(key(1), key(0), key(5), key(2)), shelf().favourites)
        shot("services")
        onNodeWithText("Photos").performMouseInput {
            moveTo(center); press(); repeat(10) { moveBy(Offset(42f, 0f)) }; release()
        }
        waitForIdle()
        assertEquals(listOf(key(0), key(5), key(1), key(2)), shelf().favourites, "dragged two places on")
        assertEquals(listOf(), opened, "dragging opens nothing")
        onRoot().performKeyInput { withKeyDown(Key.CtrlLeft) { pressKey(Key.Two) } }
        assertEquals(listOf("Music"), opened)
        onNodeWithText("Search 10 services").performTextInput("git")
        onNodeWithText("Photos").assertDoesNotExist()
        onNode(hasSetTextAction()).performImeAction()
        assertEquals(listOf("Music", "Git"), opened)
        onNode(hasSetTextAction()).performTextReplacement("")
        onNodeWithContentDescription("More about Homepage").performClick()
        onNodeWithText("Rename").performClick()
        onNode(hasSetTextAction() and hasAnyAncestor(isDialog())).performTextReplacement("Start")
        onNodeWithText("Save").performClick()
        onNodeWithText("Start").performClick()
        assertEquals("Start", opened.last())
        onNodeWithContentDescription("More about Music").performClick()
        onNodeWithText("Hide").performClick()
        onNodeWithText("Music").assertDoesNotExist()
        onAllNodes(hasScrollToNodeAction()).onFirst().performScrollToNode(hasText("1 hidden"))
        onNodeWithText("1 hidden").performClick()
        onAllNodes(hasScrollToNodeAction()).onFirst().performScrollToNode(hasText("Show again"))
        onNodeWithText("Show again").performClick()
        assertTrue(shelf().hidden.isEmpty())
    }

    @Test
    fun onAPhone() = page(390, 800, "", dark = true) { shelf, opened ->
        for (n in listOf("Photos", "Homepage", "Music")) star(n)
        shot("services-phone")
        onNodeWithText("Photos").performTouchInput { down(center); advanceEventTime(800); repeat(8) { moveBy(Offset(25f, 0f)) }; up() }
        waitForIdle()
        assertEquals(listOf(key(0), key(1), key(5)), shelf().favourites)
        assertEquals(listOf(), opened)
        onNodeWithContentDescription("Remove Homepage from the favourites").performClick()
        assertEquals(listOf(key(1), key(5)), shelf().favourites)
    }
}
