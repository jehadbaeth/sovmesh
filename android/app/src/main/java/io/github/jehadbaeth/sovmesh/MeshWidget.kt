package io.github.jehadbaeth.sovmesh

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.net.VpnService
import android.widget.RemoteViews

/** The switch on the home screen. Android asks once an hour, in case the app was killed and could not say so. */
class MeshWidget : AppWidgetProvider() {
    override fun onUpdate(c: Context, m: AppWidgetManager, ids: IntArray) = show(c, Engine.service != null)

    override fun onReceive(c: Context, i: Intent) {
        if (i.action != PRESS) return super.onReceive(c, i)
        if (Engine.service != null) {
            MeshService.stop(c)
            show(c, false)
        } else if (Engine.get(c).address().isNotEmpty() && VpnService.prepare(c) == null) {
            MeshService.start(c)
            show(c, true)
        } else show(c, false)
    }

    companion object {
        private const val PRESS = "io.github.jehadbaeth.sovmesh.PRESS"

        fun show(c: Context, on: Boolean) {
            val m = AppWidgetManager.getInstance(c) ?: return // a television has none
            val me = ComponentName(c, MeshWidget::class.java)
            if (m.getAppWidgetIds(me).isEmpty()) return
            // Without a network or the permission only the app can explain what to do.
            val ready = Engine.get(c).address().isNotEmpty() && VpnService.prepare(c) == null
            val tap = if (ready) PendingIntent.getBroadcast(c, 0, Intent(c, MeshWidget::class.java).setAction(PRESS), PendingIntent.FLAG_IMMUTABLE)
            else PendingIntent.getActivity(c, 1, Intent(c, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
            val v = RemoteViews(c.packageName, R.layout.widget)
            v.setTextViewText(R.id.state, c.getString(if (on) R.string.widget_on else R.string.widget_off))
            v.setInt(R.id.widget, "setBackgroundResource", if (on) R.drawable.widget_on else R.drawable.widget_off)
            v.setOnClickPendingIntent(R.id.widget, tap)
            m.updateAppWidget(me, v)
        }
    }
}
