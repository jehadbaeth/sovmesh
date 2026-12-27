package io.github.jehadbaeth.sovmesh

import android.content.Context
import android.content.Intent
import android.graphics.BitmapFactory
import android.net.Uri
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue

/** The favourites and names of the services on this phone, and where its person was last. */
class Kept(private val c: Context) {
    private val store = c.getSharedPreferences("services", Context.MODE_PRIVATE)

    // Before 0.12 there were shortcuts for each device. They stay where they are.
    var shelf by mutableStateOf(Shelf.load(store.getString("shelf", null)) {
        c.getSharedPreferences("shortcuts", Context.MODE_PRIVATE).all.mapNotNull { (k, v) -> (v as? String)?.let { k to it } }.toMap()
    })
        private set

    fun arrange(new: Shelf) {
        if (new == shelf) return
        shelf = new
        store.edit().putString("shelf", new.json()).apply()
    }

    var place by mutableStateOf<Place?>(null)
        private set
    fun start(s: Status) { if (place == null) place = Place.start(store.getString("place", null), s, shelf) }
    fun go(to: Place) {
        place = to
        store.edit().putString("place", to.name).apply()
    }

    val pictures = Pictures(Engine.api(c)) { b -> BitmapFactory.decodeByteArray(b, 0, b.size).asImageBitmap() }

    fun open(i: Item) {
        try {
            c.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(i.url)))
        } catch (e: android.content.ActivityNotFoundException) { copy(c, i.name, i.url) }
    }
}
