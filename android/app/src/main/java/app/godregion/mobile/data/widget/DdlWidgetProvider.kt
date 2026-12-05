package app.godregion.mobile.data.widget

import android.app.PendingIntent
import android.app.job.JobInfo
import android.app.job.JobScheduler
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.graphics.Paint
import android.graphics.Typeface
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.PersistableBundle
import android.util.SizeF
import android.util.TypedValue
import android.view.View
import android.widget.RemoteViews
import androidx.annotation.RequiresApi
import app.godregion.mobile.MainActivity
import app.godregion.mobile.R
import app.godregion.mobile.data.ddl.DdlReminders
import app.godregion.mobile.data.ddl.DdlSyncService
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch

open class DdlWidgetProvider : AppWidgetProvider() {
    override fun onUpdate(context: Context, manager: AppWidgetManager, ids: IntArray) = update(context)
    override fun onAppWidgetOptionsChanged(context: Context, manager: AppWidgetManager, id: Int, options: Bundle) = update(context)

    override fun onDisabled(context: Context) {
        if (!DdlWidgetViews.hasWidgets(context)) DdlWidgetViews.cancelTimer(context)
    }

    private fun update(context: Context) {
        val pending = goAsync()
        CoroutineScope(Dispatchers.IO).launch {
            try { DdlReminders.renderWidget(context) }
            finally { pending.finish() }
        }
    }
}

class DdlWidgetWideProvider : DdlWidgetProvider()
class DdlWidgetLargeProvider : DdlWidgetProvider()

internal enum class DdlWidgetSize(
    val provider: Class<out AppWidgetProvider>,
    val layout: Int,
    val minWidth: Int,
    val minHeight: Int,
) {
    SMALL(DdlWidgetProvider::class.java, R.layout.ddl_widget_small, 110, 110),
    WIDE(DdlWidgetWideProvider::class.java, R.layout.ddl_widget_wide, 250, 110),
    LARGE(DdlWidgetLargeProvider::class.java, R.layout.ddl_widget_large, 250, 250),
}

internal object DdlWidgetViews {
    const val LOCAL_JOB = 60623

    fun hasWidgets(context: Context): Boolean {
        val manager = AppWidgetManager.getInstance(context)
        return DdlWidgetSize.entries.any { manager.getAppWidgetIds(ComponentName(context, it.provider)).isNotEmpty() }
    }

    fun cancelTimer(context: Context) = context.getSystemService(JobScheduler::class.java).cancel(LOCAL_JOB)

    /** Reuse the DDL job service for clock changes and keep all network sync on its existing cadence. */
    fun publish(context: Context, content: DdlWidgetContent?, signedIn: Boolean) {
        val manager = AppWidgetManager.getInstance(context)
        var bound = false
        for (size in DdlWidgetSize.entries) {
            val ids = manager.getAppWidgetIds(ComponentName(context, size.provider))
            if (ids.isEmpty()) continue
            bound = true
            if (Build.VERSION.SDK_INT >= 31) {
                manager.updateAppWidget(ids, responsive(context, size, content, signedIn))
            } else {
                for (id in ids) {
                    val opts = manager.getAppWidgetOptions(id)
                    val width = widgetHostDimension(opts.getInt(AppWidgetManager.OPTION_APPWIDGET_MIN_WIDTH),
                        opts.getInt(AppWidgetManager.OPTION_APPWIDGET_MAX_WIDTH), size.minWidth)
                    val height = widgetHostDimension(opts.getInt(AppWidgetManager.OPTION_APPWIDGET_MIN_HEIGHT),
                        opts.getInt(AppWidgetManager.OPTION_APPWIDGET_MAX_HEIGHT), size.minHeight)
                    manager.updateAppWidget(id, render(context, size, content, signedIn, width, height))
                }
            }
        }
        val next = content?.nextUpdate?.toEpochMilli()
        if (!bound || next == null) {
            cancelTimer(context)
            return
        }
        val jobs = context.getSystemService(JobScheduler::class.java)
        if (jobs.getPendingJob(LOCAL_JOB)?.extras?.getLong("deadline") == next) return
        val delay = (next - System.currentTimeMillis()).coerceAtLeast(1_000L)
        jobs.schedule(JobInfo.Builder(LOCAL_JOB, ComponentName(context, DdlSyncService::class.java))
            .setMinimumLatency(delay).setOverrideDeadline(delay + 60_000L)
            .setExtras(PersistableBundle().apply { putLong("deadline", next) }).setPersisted(true).build())
    }

    @RequiresApi(31)
    private fun responsive(context: Context, size: DdlWidgetSize, content: DdlWidgetContent?, signedIn: Boolean): RemoteViews {
        val sizes = when (size) {
            DdlWidgetSize.SMALL -> listOf(110 to 110, 132 to 132, 146 to 140, 156 to 156, 176 to 176)
            DdlWidgetSize.WIDE -> listOf(250 to 95, 280 to 118, 320 to 128, 320 to 164, 340 to 190)
            DdlWidgetSize.LARGE -> listOf(230 to 230, 250 to 250, 280 to 278, 320 to 320, 340 to 400)
        }
        return RemoteViews(sizes.associate { (width, height) ->
            SizeF(width.toFloat(), height.toFloat()) to render(context, size, content, signedIn, width, height)
        })
    }

    private fun open(context: Context, entry: DdlWidgetEntry? = null): PendingIntent {
        val destination = Uri.Builder().scheme("godregion").authority("ddl")
        if (entry != null) destination.appendPath(entry.id)
        val intent = Intent(context, MainActivity::class.java)
            .setAction("app.godregion.OPEN_DDL_WIDGET").setData(destination.build())
            .putExtra("open_ddl", true).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        return PendingIntent.getActivity(context, 0, intent, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
    }

    private fun deadlineDetails(context: Context, entry: DdlWidgetEntry): String {
        val label = when (entry.status) {
            DdlWidgetDeadline.TODAY -> R.string.ddl_widget_today_time
            DdlWidgetDeadline.UPCOMING -> R.string.ddl_widget_upcoming_time
            DdlWidgetDeadline.OVERDUE -> R.string.ddl_widget_overdue_time
        }
        return context.getString(label, entry.time)
    }

    private fun description(context: Context, entry: DdlWidgetEntry): String =
        context.getString(R.string.ddl_widget_task_description,
            entry.title, entry.course, entry.date, deadlineDetails(context, entry))

    private fun setDate(
        views: RemoteViews, id: Int, context: Context, date: String, sizeSp: Float, widthDp: Float,
        maxDp: Float = Float.POSITIVE_INFINITY,
    ) {
        val metrics = context.resources.displayMetrics
        val textPx = minOf(TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_SP, sizeSp, metrics),
            maxDp * metrics.density)
        val paint = Paint().apply {
            typeface = Typeface.create("sans-serif-black", Typeface.BOLD)
            textSize = textPx
        }
        // Launchers give long dates and large system text the same column width.
        val availablePx = (widthDp - 2f).coerceAtLeast(1f) * metrics.density
        val fit = (availablePx / paint.measureText(date)).coerceAtMost(1f)
        views.setTextViewText(id, date)
        views.setTextViewTextSize(id, TypedValue.COMPLEX_UNIT_PX, textPx * fit)
    }

    internal fun render(
        context: Context, size: DdlWidgetSize, content: DdlWidgetContent?, signedIn: Boolean, width: Int, height: Int,
    ): RemoteViews {
        val views = RemoteViews(context.packageName, size.layout)
        val primary = content?.entries?.firstOrNull()
        views.setOnClickPendingIntent(R.id.ddl_widget_root, open(context, primary))
        views.setOnClickPendingIntent(R.id.ddl_widget_header, open(context))
        views.setViewVisibility(R.id.ddl_widget_body, if (primary == null) View.GONE else View.VISIBLE)
        views.setViewVisibility(R.id.ddl_widget_empty, if (primary == null) View.VISIBLE else View.GONE)
        if (primary != null && size == DdlWidgetSize.WIDE) {
            views.setViewVisibility(R.id.ddl_widget_count, View.VISIBLE)
            views.setTextViewText(R.id.ddl_widget_count, context.getString(R.string.ddl_widget_count, content.count))
        } else {
            views.setViewVisibility(R.id.ddl_widget_count, View.GONE)
        }
        if (primary == null) {
            views.setTextViewText(R.id.ddl_widget_empty, context.getString(when {
                !signedIn -> R.string.ddl_widget_signed_out
                content == null -> R.string.ddl_widget_loading
                else -> R.string.ddl_widget_empty
            }))
        } else {
            views.setOnClickPendingIntent(R.id.ddl_widget_body, open(context, primary))
            views.setContentDescription(R.id.ddl_widget_body, description(context, primary))
            views.setTextViewText(R.id.ddl_widget_caption, deadlineDetails(context, primary))
            views.setImageViewResource(R.id.ddl_widget_status_mark,
                if (primary.status == DdlWidgetDeadline.UPCOMING) R.drawable.widget_status_bar else R.drawable.ddl_widget_due_mark)
            views.setTextViewText(R.id.ddl_widget_title, primary.title)
            views.setTextViewText(R.id.ddl_widget_course, primary.course)
        }
        val resources = context.resources
        val font = resources.configuration.fontScale
        val compact = when (size) {
            DdlWidgetSize.SMALL -> width < 146 || height < 140
            DdlWidgetSize.WIDE -> height < 118
            DdlWidgetSize.LARGE -> height < 270
        } || font > 1.15f
        views.setInt(R.id.ddl_widget_title, "setMaxLines", if (compact) 1 else 2)
        val padding = when (size) {
            DdlWidgetSize.SMALL -> if (compact) 8 else 14
            DdlWidgetSize.WIDE -> if (compact) 12 else 18
            DdlWidgetSize.LARGE -> if (compact) 12 else 17
        }
        val shortLayout = font > 1.15f && when (size) {
            DdlWidgetSize.SMALL, DdlWidgetSize.WIDE -> height <= 120
            DdlWidgetSize.LARGE -> height < 350
        }
        val metrics = resources.displayMetrics
        fun sizeText(id: Int, sp: Float, maxShortDp: Float, target: RemoteViews = views) {
            val scaled = TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_SP, sp, metrics)
            val sizePx = if (shortLayout) minOf(scaled, maxShortDp * metrics.density) else scaled
            target.setTextViewTextSize(id, TypedValue.COMPLEX_UNIT_PX, sizePx)
        }
        // Restate sizing when a host reapplies RemoteViews after a grid change.
        val px = (padding * metrics.density).toInt()
        views.setViewPadding(R.id.ddl_widget_root, px, px, px, px)
        sizeText(R.id.ddl_widget_heading, if (compact) 12f else 16f, maxShortDp = 15f)
        sizeText(R.id.ddl_widget_count, 13f, maxShortDp = 12f)
        sizeText(R.id.ddl_widget_caption, if (compact) 10f else 13f, maxShortDp = 12f)
        val dateSize = when (size) {
            DdlWidgetSize.SMALL -> if (compact) 23f else 29f
            DdlWidgetSize.WIDE -> if (compact) 24f else 31f
            DdlWidgetSize.LARGE -> if (compact) 36f else 43f
        }
        if (primary != null) {
            val innerWidth = width - 2f * padding
            // The wide widget shares the space left by the divider and its two margins.
            val dateWidth = if (size == DdlWidgetSize.WIDE) (innerWidth - 29f) / 2 else innerWidth
            setDate(views, R.id.ddl_widget_date, context, primary.date, dateSize, dateWidth)
        }
        sizeText(R.id.ddl_widget_title, if (compact) 14f else if (size == DdlWidgetSize.SMALL) 18f else 20f,
            maxShortDp = 17f)
        val showCourse = size != DdlWidgetSize.SMALL || !shortLayout
        views.setViewVisibility(R.id.ddl_widget_course, if (showCourse) View.VISIBLE else View.GONE)
        sizeText(R.id.ddl_widget_course, if (compact) 10f else if (size == DdlWidgetSize.SMALL) 13f else 14f,
            maxShortDp = 12f)
        if (size == DdlWidgetSize.LARGE) {
            val minHeightForTwoRows = if (font > 1.15f) 315 else 250
            val limit = if (height >= minHeightForTwoRows) 2 else 1
            val following = content?.entries.orEmpty().drop(1).take(limit)
            views.removeAllViews(R.id.ddl_widget_agenda)
            views.setViewVisibility(R.id.ddl_widget_agenda_group, if (following.isEmpty()) View.GONE else View.VISIBLE)
            views.setViewVisibility(R.id.ddl_widget_divider, if (following.isEmpty()) View.GONE else View.VISIBLE)
            views.setViewVisibility(R.id.ddl_widget_rail, if (following.size >= 2) View.VISIBLE else View.GONE)
            for (entry in following) {
                val row = RemoteViews(context.packageName, R.layout.ddl_widget_row)
                setDate(row, R.id.ddl_widget_row_date, context, entry.date, 18f, 107f,
                    maxDp = if (shortLayout) 22f else Float.POSITIVE_INFINITY)
                row.setTextViewText(R.id.ddl_widget_row_time, entry.time)
                row.setTextViewText(R.id.ddl_widget_row_title, entry.title)
                row.setTextViewText(R.id.ddl_widget_row_course,
                    if (entry.status == DdlWidgetDeadline.OVERDUE) context.getString(R.string.ddl_widget_overdue_course, entry.course) else entry.course)
                sizeText(R.id.ddl_widget_row_time, 12f, maxShortDp = 12f, target = row)
                sizeText(R.id.ddl_widget_row_title, 17f, maxShortDp = 17f, target = row)
                sizeText(R.id.ddl_widget_row_course, 13f, maxShortDp = 12f, target = row)
                row.setOnClickPendingIntent(R.id.ddl_widget_row, open(context, entry))
                row.setContentDescription(R.id.ddl_widget_row, description(context, entry))
                views.addView(R.id.ddl_widget_agenda, row)
            }
        }
        return views
    }
}
