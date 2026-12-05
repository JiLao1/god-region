package app.godregion.mobile.data.widget

import app.godregion.mobile.data.ddl.DdlTask
import app.godregion.mobile.data.ddl.ddlZone
import java.time.Instant
import java.time.format.DateTimeFormatter
import java.util.Locale

internal enum class DdlWidgetDeadline { TODAY, UPCOMING, OVERDUE }

internal data class DdlWidgetEntry(
    val id: String,
    val title: String,
    val course: String,
    val date: String,
    val time: String,
    val status: DdlWidgetDeadline,
)

internal data class DdlWidgetContent(
    val entries: List<DdlWidgetEntry>,
    val count: Int,
    val nextUpdate: Instant?,
)

private val widgetDdlDate = DateTimeFormatter.ofPattern("M月d日", Locale.CHINA)
private val widgetDdlTime = DateTimeFormatter.ofPattern("HH:mm", Locale.CHINA)

/** Match the homepage's next DDL, followed by the remaining upcoming and overdue work. */
internal fun ddlWidgetContent(tasks: List<DdlTask>, user: String, now: Instant): DdlWidgetContent {
    val today = now.atZone(ddlZone).toLocalDate()
    val pending = tasks.filter { it.pendingFor(user) }.mapNotNull { task ->
        task.due()?.let { task to it }
    }
    val (upcoming, overdue) = pending.partition { (_, due) -> due > now }
    val orderedUpcoming = upcoming.sortedBy { (_, due) -> due }
    val entries = (orderedUpcoming + overdue.sortedByDescending { (_, due) -> due }).take(3).map { (task, due) ->
        val dateTime = due.atZone(ddlZone)
        val status = when {
            due <= now -> DdlWidgetDeadline.OVERDUE
            dateTime.toLocalDate() == today -> DdlWidgetDeadline.TODAY
            else -> DdlWidgetDeadline.UPCOMING
        }
        DdlWidgetEntry(task.id, task.title, task.courseName, dateTime.format(widgetDdlDate),
            dateTime.format(widgetDdlTime), status)
    }
    val nextUpdate = orderedUpcoming.firstOrNull()?.second?.let { due ->
        minOf(due, today.plusDays(1).atStartOfDay(ddlZone).toInstant())
    }
    return DdlWidgetContent(entries, pending.size, nextUpdate)
}
