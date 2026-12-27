package io.github.jehadbaeth.sovmesh

import androidx.compose.animation.*
import androidx.compose.animation.core.tween
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp

/** The three places of the app. */
enum class Place(private val word: String, val sign: ImageVector) {
    SERVICES(mark("Services"), Signs.services), DEVICES(mark("Devices"), Signs.devices), SETTINGS(mark("Settings"), Signs.settings);

    val title get() = t(word)

    companion object {
        /** Where the person was last. The first time it is where there is something to see. */
        fun start(last: String?, s: Status, shelf: Shelf): Place =
            entries.firstOrNull { it.name == last } ?: if (shelf.items(s).isEmpty()) DEVICES else SERVICES
    }
}

/** On a computer the places are at the side, on a phone at the bottom. */
@Composable
fun Frame(place: Place, side: Boolean, go: (Place) -> Unit, content: @Composable (Place) -> Unit) {
    val calm = LocalCalm.current
    val ahead = if (LocalLayoutDirection.current == LayoutDirection.Rtl) -1 else 1
    val page = @Composable {
        AnimatedContent(place, Modifier.fillMaxSize(), {
            if (calm) return@AnimatedContent EnterTransition.None togetherWith ExitTransition.None
            val way = if (targetState > initialState) 1 else -1
            val enter = if (side) slideInVertically(tween(260)) { way * it / 24 } else slideInHorizontally(tween(260)) { ahead * way * it / 12 }
            enter + fadeIn(tween(200)) togetherWith fadeOut(tween(90))
        }, label = "place") { content(it) }
    }
    if (side) Row(Modifier.fillMaxSize()) {
        NavigationRail(containerColor = MaterialTheme.colorScheme.surfaceContainer) {
            Spacer(Modifier.height(12.dp))
            for (p in Place.entries) NavigationRailItem(place == p, { go(p) }, { Icon(p.sign, null) }, label = { Text(p.title) }, modifier = Modifier.padding(vertical = 4.dp))
        }
        Box(Modifier.weight(1f)) { page() }
    } else Column(Modifier.fillMaxSize()) {
        Box(Modifier.weight(1f)) { page() }
        NavigationBar(containerColor = MaterialTheme.colorScheme.surfaceContainer, windowInsets = WindowInsets(0)) {
            for (p in Place.entries) NavigationBarItem(place == p, { go(p) }, { Icon(p.sign, null) }, label = { Text(p.title) })
        }
    }
}
