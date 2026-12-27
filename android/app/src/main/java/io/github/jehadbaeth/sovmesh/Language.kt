package io.github.jehadbaeth.sovmesh

import android.app.Application
import android.content.Context
import android.content.res.Configuration

/** The language of the app, also for the notices, the tile and the widget while no screen is open. */
object Language {
    private fun store(c: Context) = c.getSharedPreferences("language", Context.MODE_PRIVATE)

    fun load(c: Context) {
        Words.choice = store(c).getString("choice", "").orEmpty()
        system(c.resources.configuration)
    }

    /** The first language of the person that the app can speak. */
    fun system(now: Configuration) {
        val all = List(now.locales.size()) { now.locales[it].language }
        Words.system = all.firstOrNull { l -> Words.names.any { it.first == l } } ?: "en"
    }

    /** What can be seen while no screen of the app is open. */
    fun outside(c: Context) {
        Engine.service?.repeatNotice()
        MeshWidget.show(c, Engine.service != null)
    }

    fun choose(c: Context, language: String) {
        store(c).edit().putString("choice", language).apply()
        Words.choice = language
        outside(c)
    }
}

class Sovmesh : Application() {
    override fun onCreate() {
        super.onCreate()
        Language.load(this)
    }

    override fun onConfigurationChanged(now: Configuration) {
        super.onConfigurationChanged(now)
        Language.system(now)
        Language.outside(this)
    }
}
