@file:OptIn(androidx.compose.ui.test.ExperimentalTestApi::class)
package io.github.jehadbaeth.sovmesh

import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.toAwtImage
import androidx.compose.ui.test.*
import androidx.compose.ui.unit.dp
import java.io.File
import javax.imageio.ImageIO
import kotlin.test.*

class UpdateTest {
    @Test
    fun whichVersionIsNewer() {
        for ((a, b) in listOf("0.15.0" to "0.14.9", "1.0.0" to "0.99.99", "0.10.0" to "0.9.0")) assertTrue(newer(a, b) && !newer(b, a), "$a $b")
        for ((a, b) in listOf("0.15.0" to "0.15.0", "" to "0.1.0", "0.1.0" to "", "next" to "0.1.0", "1.2" to "0.1.0")) assertFalse(newer(a, b), "$a $b")
    }

    @Test
    fun theServiceTellsAboutUpdates() {
        assertEquals("", parseStatus("""{"role":"none"}""").updates.mode, "an older service")
        val u = parseStatus("""{"role":"none","updates":{"mode":"tell","version":"0.16.0","checked":5,"can":true,"step":"downloading","done":40}}""").updates
        assertEquals(Updates("tell", "0.16.0", 5, "", true, "downloading", 40), u)
    }

    @Test
    fun cardAndSetting() = runDesktopComposeUiTest(700, 620) {
        var u by mutableStateOf(Updates("tell", can = true))
        val said = mutableListOf<String>()
        setContent {
            Theme(false) {
                Column(Modifier.padding(20.dp), Arrangement.spacedBy(16.dp)) {
                    UpdateCard(u, true, { said += "get" }, if (u.can) ({ said += "now" }) else null)
                    UpdateSetting(u, true) { said += it }
                }
            }
        }
        onNodeWithText("Update now").assertDoesNotExist()
        u = u.copy(version = "0.16.0"); waitForIdle()
        onNodeWithText("Version 0.16.0 is there").assertExists()
        onNodeWithText("Update now").performClick()
        onNodeWithText("Install by itself").performClick()
        assertEquals(listOf("now", "install"), said)
        u = u.copy(failed = "0.16.0", why = "version 0.16.0 does not work here, so version 0.15.0 is back"); waitForIdle()
        onNodeWithText("Try again").assertExists()
        System.getenv("MESH_TEST_DIR")?.let { ImageIO.write(onRoot().captureToImage().toAwtImage(), "png", File(it, "shots/update.png").apply { parentFile.mkdirs() }) }
        u = u.copy(step = "downloading", done = 40); waitForIdle()
        onNodeWithText("Update: downloading").assertExists()
        onNodeWithText("Try again").assertDoesNotExist()
        u = Updates("tell", "0.16.0"); waitForIdle() // where it cannot be installed from here
        onNodeWithText("Update now").assertDoesNotExist()
        onNodeWithText("Install by itself").assertDoesNotExist()
        onNodeWithText("What is new").assertExists()
    }
}
