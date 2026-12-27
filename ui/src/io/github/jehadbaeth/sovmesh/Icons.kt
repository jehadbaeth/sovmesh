package io.github.jehadbaeth.sovmesh

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.*
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.util.concurrent.ConcurrentHashMap
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/** Our own signs, drawn as lines, so that they look the same everywhere. */
object Signs {
    private fun sign(name: String, path: String, filled: Boolean = false) = ImageVector.Builder(name, 24.dp, 24.dp, 24f, 24f).addPath(
        PathParser().parsePathString(path).toNodes(), fill = if (filled) SolidColor(Color.Black) else null,
        stroke = SolidColor(Color.Black), strokeLineWidth = 1.8f, strokeLineCap = StrokeCap.Round, strokeLineJoin = StrokeJoin.Round,
    ).build()

    private const val STAR = "M12 3.6l2.6 5.3 5.8.8-4.2 4.1 1 5.8-5.2-2.7-5.2 2.7 1-5.8L3.6 9.7l5.8-.8z"
    val star = sign("star", STAR)
    val starred = sign("starred", STAR, true)
    val more = sign("more", "M12 5.5v.01M12 12v.01M12 18.5v.01")
    val search = sign("search", "M11 4.5a6.5 6.5 0 1 0 0 13a6.5 6.5 0 1 0 0-13zM16 16l4 4")
    val services = sign("services", "M5.5 4h3.5a1.5 1.5 0 0 1 1.5 1.5v3.5a1.5 1.5 0 0 1-1.5 1.5h-3.5a1.5 1.5 0 0 1-1.5-1.5v-3.5a1.5 1.5 0 0 1 1.5-1.5zM15 4h3.5a1.5 1.5 0 0 1 1.5 1.5v3.5a1.5 1.5 0 0 1-1.5 1.5h-3.5a1.5 1.5 0 0 1-1.5-1.5v-3.5a1.5 1.5 0 0 1 1.5-1.5zM5.5 13.5h3.5a1.5 1.5 0 0 1 1.5 1.5v3.5a1.5 1.5 0 0 1-1.5 1.5h-3.5a1.5 1.5 0 0 1-1.5-1.5v-3.5a1.5 1.5 0 0 1 1.5-1.5zM15 13.5h3.5a1.5 1.5 0 0 1 1.5 1.5v3.5a1.5 1.5 0 0 1-1.5 1.5h-3.5a1.5 1.5 0 0 1-1.5-1.5v-3.5a1.5 1.5 0 0 1 1.5-1.5z")
    val devices = sign("devices", "M4.5 5h10a1.5 1.5 0 0 1 1.5 1.5v6a1.5 1.5 0 0 1-1.5 1.5h-10a1.5 1.5 0 0 1-1.5-1.5v-6a1.5 1.5 0 0 1 1.5-1.5zM2 18h11M17.900 9h2.200a1.400 1.400 0 0 1 1.400 1.400v8.200a1.400 1.400 0 0 1-1.400 1.400h-2.200a1.400 1.400 0 0 1-1.400-1.400v-8.200a1.400 1.400 0 0 1 1.400-1.400z")
    val home = sign("home", "M3.500 11.500L12 4l8.500 7.500M6 9.500V19.500h12V9.500M10 19.500v-5.500h4v5.500")
    val phone = sign("phone", "M9 3h6a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-6a2 2 0 0 1-2-2v-14a2 2 0 0 1 2-2zM11 18h2")
    val laptop = sign("laptop", "M6.500 5h11a1.500 1.500 0 0 1 1.500 1.500v8.500h-14v-8.500a1.500 1.500 0 0 1 1.500-1.500zM2.500 18.500h19")
    val computer = sign("computer", "M4.500 4h15a1.500 1.500 0 0 1 1.500 1.500v9a1.500 1.500 0 0 1-1.500 1.500h-15a1.500 1.500 0 0 1-1.500-1.500v-9a1.500 1.500 0 0 1 1.500-1.500zM12 16v4M8 20h8")
    val tv = sign("tv", "M4.500 5h15a1.500 1.500 0 0 1 1.500 1.500v9a1.500 1.500 0 0 1-1.500 1.500h-15a1.500 1.500 0 0 1-1.500-1.500v-9a1.500 1.500 0 0 1 1.500-1.500zM8 20.500h8")
    val server = sign("server", "M5.500 4h13a1.500 1.500 0 0 1 1.500 1.500v4a1.500 1.500 0 0 1-1.500 1.500h-13a1.500 1.500 0 0 1-1.500-1.500v-4a1.500 1.500 0 0 1 1.500-1.500zM5.500 13h13a1.500 1.500 0 0 1 1.500 1.500v4a1.500 1.500 0 0 1-1.500 1.500h-13a1.500 1.500 0 0 1-1.500-1.500v-4a1.500 1.500 0 0 1 1.500-1.500zM7.500 7.500v.01M7.500 16.500v.01")
    val back = sign("back", "M14.500 5.500L8 12l6.500 6.500")
    val close = sign("close", "M6.500 6.500l11 11M17.500 6.500l-11 11")
    val settings = sign("settings", "M4 8h9M19 8h1M4 16h1M11 16h9M16 5.400a2.600 2.600 0 1 0 0 5.200a2.600 2.600 0 1 0 0-5.200zM8 13.400a2.600 2.600 0 1 0 0 5.200a2.600 2.600 0 1 0 0-5.200z")
}

/** The pictures of the services. The computers have drawn them, see icon.go. */
class Pictures(private val api: Api, private val decode: (ByteArray) -> ImageBitmap) {
    private val known = ConcurrentHashMap<String, ImageBitmap>()

    operator fun get(hash: String): ImageBitmap? = known[hash]

    /** Null if there is none now, which is no reason to complain. */
    suspend fun load(address: String, page: Shortcut): ImageBitmap? = known[page.icon] ?: withContext(Dispatchers.IO) {
        try {
            decode(java.util.Base64.getDecoder().decode(api.ask("GET", "/icon?port=${page.port}&on=" + enc(address)).trim())).also { known[page.icon] = it }
        } catch (e: Exception) { null }
    }
}

// White letters can be read on all of them.
private val COLOURS = listOf(0xFF0C7A5F, 0xFF6D4FD0, 0xFF2B62D9, 0xFFB9532A, 0xFF1B7A8C, 0xFFC43D67, 0xFF80620F, 0xFF4A5A78, 0xFF7A4A8C, 0xFF2C7F45).map { Color(it) }

/** A service's own picture, or its first letter in a colour that stays the same. */
@Composable
fun Picture(i: Item, pictures: Pictures, side: Dp) {
    val got by produceState(pictures[i.page.icon], i.page.icon) { if (i.page.icon.isNotEmpty()) value = pictures.load(i.address, i.page) }
    val shape = RoundedCornerShape(side * 0.27f)
    val image = got.takeIf { i.page.icon.isNotEmpty() }
    // Many pictures are dark and see-through, so they get a light ground.
    if (image != null) Box(Modifier.size(side).clip(shape).background(Color.White).padding(side * 0.12f)) { Image(image, null, Modifier.matchParentSize(), filterQuality = FilterQuality.High) }
    else Box(Modifier.size(side).clip(shape).background(COLOURS[Math.floorMod(i.page.name.hashCode(), COLOURS.size)]), Alignment.Center) {
        Text(i.name.firstOrNull { it.isLetterOrDigit() }?.uppercase() ?: "?", color = Color.White, fontWeight = FontWeight.Bold, fontSize = (side.value * 0.44f).sp, style = MaterialTheme.typography.titleMedium)
    }
}
