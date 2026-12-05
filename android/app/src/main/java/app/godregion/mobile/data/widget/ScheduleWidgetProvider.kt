package app.godregion.mobile.data.widget

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.os.Bundle
import android.os.Build
import android.util.SizeF
import android.view.View
import android.widget.RemoteViews
import app.godregion.mobile.MainActivity
import app.godregion.mobile.R
import kotlinx.coroutines.*
import java.time.Instant

open class ScheduleWidgetProvider : AppWidgetProvider() {
    override fun onUpdate(context: Context, manager: AppWidgetManager, ids: IntArray) = update(context)
    override fun onAppWidgetOptionsChanged(context: Context, manager: AppWidgetManager, id: Int, options: Bundle) = update(context)
    override fun onEnabled(context: Context) = update(context)
    override fun onDisabled(context: Context) {
        if (ScheduleWidgetViews.ids(context).isEmpty()) { ScheduleWidgetWork.cancel(context); ScheduleWidgetStore.clear(context) }
    }
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action == ACTION_REFRESH) update(context) else super.onReceive(context, intent)
    }
    private fun update(context: Context) {
        val pending = goAsync()
        CoroutineScope(SupervisorJob() + Dispatchers.IO).launch {
            try {
                val state = ScheduleWidgetCoordinator.render(context)
                ScheduleWidgetWork.schedule(context, state)
                if (state.signedIn) ScheduleWidgetWork.request(context, force = true)
            } finally { pending.finish() }
        }
    }
    companion object { const val ACTION_REFRESH = "app.godregion.WIDGET_REFRESH" }
}

class ScheduleWidgetWideProvider : ScheduleWidgetProvider()
class ScheduleWidgetLargeProvider : ScheduleWidgetProvider()

internal enum class WidgetVariant(val layout: Int, val provider: Class<out AppWidgetProvider>) {
    SMALL(R.layout.widget_schedule, ScheduleWidgetProvider::class.java),
    WIDE(R.layout.widget_schedule_wide, ScheduleWidgetWideProvider::class.java),
    LARGE(R.layout.widget_schedule_large, ScheduleWidgetLargeProvider::class.java),
}

internal data class WidgetRendered(val nextUpdate: Instant, val signedIn: Boolean)
internal object ScheduleWidgetViews {
    fun ids(context: Context): IntArray = WidgetVariant.entries.flatMap { variant ->
        AppWidgetManager.getInstance(context).getAppWidgetIds(ComponentName(context, variant.provider)).toList()
    }.toIntArray()

    fun views(context: Context, content: WidgetContent, compact: Boolean, variant: WidgetVariant = WidgetVariant.SMALL, height: Int = 300, width: Int = 300): RemoteViews {
        val now = Instant.now()
        val enlargedFont = context.resources.configuration.fontScale > 1.15f
        val smallLargeFont = variant == WidgetVariant.SMALL && enlargedFont
        val wideCompact = variant == WidgetVariant.WIDE && height < if (enlargedFont) 164 else 148
        val layout = when {
            variant == WidgetVariant.SMALL && compact -> R.layout.widget_schedule_compact
            wideCompact -> R.layout.widget_schedule_wide_compact
            else -> variant.layout
        }
        val views = RemoteViews(context.packageName, layout)
        views.setTextViewText(R.id.widget_date, content.date + if ((width >= 220 || variant == WidgetVariant.SMALL && !compact) && content.weekday.isNotBlank()) " ${content.weekday}" else "")
        views.setTextViewText(R.id.widget_week, content.week)
        views.setTextViewText(R.id.widget_caption, widgetDisplayCaption(content, now))
        // Responsive RemoteViews may reapply into an existing layout. Always
        // reset values also changed by smaller profiles instead of retaining
        // their single-line constraints when the host grows again.
        views.setInt(R.id.widget_title, "setMaxLines", if (variant == WidgetVariant.SMALL && (compact || smallLargeFont) || wideCompact) 1 else 2)
        views.setInt(R.id.widget_location, "setMaxLines", if (variant == WidgetVariant.WIDE && height >= 164 && !enlargedFont) 2 else 1)
        views.setTextViewText(R.id.widget_title, content.title)
        views.setTextViewText(R.id.widget_time, content.lessons.firstOrNull()?.let { widgetLessonTime(it, now, includeDay = false) } ?: content.time)
        val details = listOf(content.location, widgetTeacherName(content.teacher)).filter { it.isNotBlank() }.joinToString(" · ")
        views.setTextViewText(R.id.widget_location, details)
        views.setViewVisibility(R.id.widget_location, if (content.location.isBlank()) View.INVISIBLE else View.VISIBLE)
        if (compact && variant == WidgetVariant.SMALL) {
            val pad = (8 * context.resources.displayMetrics.density).toInt()
            views.setViewPadding(R.id.widget_root, pad, pad, pad, pad)
            views.setTextViewTextSize(R.id.widget_date, android.util.TypedValue.COMPLEX_UNIT_SP, 10f)
            views.setTextViewTextSize(R.id.widget_week, android.util.TypedValue.COMPLEX_UNIT_SP, 9f)
            views.setTextViewTextSize(R.id.widget_caption, android.util.TypedValue.COMPLEX_UNIT_SP, 9f)
            views.setTextViewTextSize(R.id.widget_location, android.util.TypedValue.COMPLEX_UNIT_SP, 9f)
            views.setInt(R.id.widget_title, "setMaxLines", 1)
        }
        views.setViewVisibility(R.id.widget_caption_group,
            if (variant == WidgetVariant.SMALL && compact && enlargedFont && height < 132) View.GONE else View.VISIBLE)
        if (smallLargeFont && !compact) {
            views.setInt(R.id.widget_title, "setMaxLines", 1)
            views.setTextViewTextSize(R.id.widget_title, android.util.TypedValue.COMPLEX_UNIT_SP, 15f)
        }
        if (wideCompact) {
            views.setInt(R.id.widget_title, "setMaxLines", 1)
            views.setInt(R.id.widget_location, "setMaxLines", 1)
        }
        if (variant == WidgetVariant.LARGE) {
            views.removeAllViews(R.id.widget_agenda)
            val rowCount = widgetAgendaRowCount(height, context.resources.configuration.fontScale)
            val following = content.lessons.drop(1).take(rowCount)
            views.setViewVisibility(R.id.widget_agenda_divider, if (following.isEmpty()) View.GONE else View.VISIBLE)
            views.setViewVisibility(R.id.widget_agenda, if (following.isEmpty()) View.GONE else View.VISIBLE)
            following.forEach { lesson ->
                val row = RemoteViews(context.packageName, R.layout.widget_schedule_row)
                row.setTextViewText(R.id.widget_row_title, lesson.title)
                row.setTextViewText(R.id.widget_row_time, widgetLessonTime(lesson, now, includeEnd = false).replace(" ", "\n"))
                row.setTextViewText(R.id.widget_row_details, "${lesson.location} · ${widgetTeacherName(lesson.teacher)}")
                views.addView(R.id.widget_agenda, row)
            }
        }
        val open = Intent(context, MainActivity::class.java).setAction("app.godregion.OPEN_SCHEDULE")
            .putExtra("open_schedule", true).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        views.setOnClickPendingIntent(R.id.widget_root, PendingIntent.getActivity(context, 60630, open,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
        val refresh = Intent(context, ScheduleWidgetProvider::class.java).setAction(ScheduleWidgetProvider.ACTION_REFRESH)
        views.setOnClickPendingIntent(R.id.widget_refresh, PendingIntent.getBroadcast(context, 60631, refresh,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
        views.setContentDescription(R.id.widget_root, (listOf(content.date, content.week, content.caption, content.title, content.time, content.location, content.teacher) + content.lessons.drop(1).map { "${it.title}，${widgetLessonTime(it, now)}，${it.location}，${it.teacher}" }).filter { it.isNotBlank() }.joinToString("，"))
        return views
    }

    @androidx.annotation.RequiresApi(31)
    private fun responsive(context: Context, content: WidgetContent, variant: WidgetVariant): RemoteViews {
        val sizes = when (variant) {
            WidgetVariant.SMALL -> listOf(110 to 110, 132 to 132, 156 to 156, 176 to 176)
            WidgetVariant.WIDE -> listOf(250 to 100, 280 to 132, 280 to 148, 280 to 164, 340 to 150, 340 to 164, 340 to 190)
            WidgetVariant.LARGE -> listOf(230 to 230, 260 to 270, 280 to 304, 320 to 340, 340 to 420)
        }
        return RemoteViews(sizes.associate { (width, height) ->
            SizeF(width.toFloat(), height.toFloat()) to views(context, content,
                variant == WidgetVariant.SMALL && (height < 156 || width < 156), variant, height, width)
        })
    }

    fun publish(context: Context, content: WidgetContent) {
        val manager = AppWidgetManager.getInstance(context)
        ids(context).forEach { id ->
            val options = manager.getAppWidgetOptions(id)
            val provider = manager.getAppWidgetInfo(id)?.provider?.className
            val variant = WidgetVariant.entries.firstOrNull { it.provider.name == provider } ?: WidgetVariant.SMALL
            val fallbackWidth = if (variant == WidgetVariant.SMALL) 110 else 250
            val fallbackHeight = if (variant == WidgetVariant.LARGE) 250 else 110
            val height = widgetHostDimension(options.getInt(AppWidgetManager.OPTION_APPWIDGET_MIN_HEIGHT),
                options.getInt(AppWidgetManager.OPTION_APPWIDGET_MAX_HEIGHT), fallbackHeight)
            val width = widgetHostDimension(options.getInt(AppWidgetManager.OPTION_APPWIDGET_MIN_WIDTH),
                options.getInt(AppWidgetManager.OPTION_APPWIDGET_MAX_WIDTH), fallbackWidth)
            val compact = width < 156 || height < 156
            // On Android 12+ choose against the host's actual measured bounds. Some
            // launchers report only the provider's minimum in OPTION_MIN_*.
            // Those minimums must not force a full-size cell into tiny type.
            val rendered = if (Build.VERSION.SDK_INT >= 31) responsive(context, content, variant)
                else views(context, content, compact, variant, height, width)
            manager.updateAppWidget(id, rendered)
        }
    }
}

/** Time/upgrade recovery uses the same public widget data path, never a notification. */
class ScheduleWidgetEvents : android.content.BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action !in setOf(Intent.ACTION_BOOT_COMPLETED, Intent.ACTION_MY_PACKAGE_REPLACED,
                Intent.ACTION_DATE_CHANGED, Intent.ACTION_TIME_CHANGED, Intent.ACTION_TIMEZONE_CHANGED)) return
        if (ScheduleWidgetViews.ids(context).isEmpty()) return
        val pending = goAsync()
        CoroutineScope(SupervisorJob() + Dispatchers.IO).launch {
            try {
                val state = ScheduleWidgetCoordinator.render(context)
                ScheduleWidgetWork.schedule(context, state)
                if (state.signedIn) ScheduleWidgetWork.request(context, force = true)
            } finally { pending.finish() }
        }
    }
}
