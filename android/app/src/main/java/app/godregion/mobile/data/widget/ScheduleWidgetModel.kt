package app.godregion.mobile.data.widget

import app.godregion.mobile.data.model.StoredSchedule
import app.godregion.mobile.data.model.Term
import kotlinx.serialization.Serializable
import java.time.*
import java.time.format.DateTimeFormatter
import app.godregion.mobile.data.model.termWeek

internal val widgetZone: ZoneId = ZoneId.of("Asia/Shanghai")

@Serializable
internal data class WidgetSnapshot(
    val userId: String,
    val term: Term? = null,
    val schedule: StoredSchedule? = null,
    val syncedAt: Long = 0,
    val failed: Boolean = false,
)

internal data class WidgetLesson(val title: String, val location: String, val start: Instant, val end: Instant, val teacher: String = "")
internal data class WidgetContent(
    val date: String, val week: String, val caption: String, val title: String,
    val time: String, val location: String, val nextUpdate: Instant,
    val teacher: String = "", val lessons: List<WidgetLesson> = emptyList(),
    val weekday: String = "",
)

/** Use actual meeting weeks (including single/double weeks), never a daily repeating guess. */
internal fun nextWidgetLesson(schedule: StoredSchedule?, term: Term?, now: Instant): WidgetLesson? =
    upcomingWidgetLessons(schedule, term, now, 1).firstOrNull()

internal fun upcomingWidgetLessons(schedule: StoredSchedule?, term: Term?, now: Instant, limit: Int = 4): List<WidgetLesson> {
    if (schedule == null || term == null || schedule.meta.termId != term.id || limit <= 0) return emptyList()
    val monday = runCatching { LocalDate.parse(term.startMonday) }.getOrNull() ?: return emptyList()
    return schedule.courses.asSequence().flatMap { course ->
        course.meetings.asSequence().filter {
            it.weekday in 1..7 && it.startMinute in 0..1439 && it.endMinute in 1..1440 && it.endMinute > it.startMinute
        }.flatMap { meeting ->
            meeting.weeks.asSequence().distinct().filter { it in 1..term.weekCount }.map { week ->
                val day = monday.plusDays((week - 1L) * 7 + meeting.weekday - 1)
                val midnight = day.atStartOfDay(widgetZone)
                WidgetLesson(course.title.ifBlank { "未命名课程" }, meeting.location.ifBlank { "地点待补充" },
                    midnight.plusMinutes(meeting.startMinute.toLong()).toInstant(), midnight.plusMinutes(meeting.endMinute.toLong()).toInstant(),
                    course.teacher.ifBlank { "老师待补充" })
            }
        }
    }.filter { it.end > now }
        .distinct()
        .sortedWith(compareBy<WidgetLesson> { it.start }.thenBy { it.end }.thenBy { it.title }.thenBy { it.location })
        .take(limit.coerceAtMost(32)).toList()
}

internal fun widgetLessonTime(lesson: WidgetLesson, now: Instant, includeEnd: Boolean = true, includeDay: Boolean = true): String {
    val today = now.atZone(widgetZone).toLocalDate()
    val day = lesson.start.atZone(widgetZone).toLocalDate()
    val label = when (day) {
        today -> ""
        today.plusDays(1) -> "明天 "
        else -> day.format(DateTimeFormatter.ofPattern("M/d")) + " "
    }
    val fmt = DateTimeFormatter.ofPattern("HH:mm").withZone(widgetZone)
    return (if (includeDay) label else "") + fmt.format(lesson.start) + if (includeEnd) "–${fmt.format(lesson.end)}" else ""
}

internal fun widgetContent(snapshot: WidgetSnapshot?, signedIn: Boolean, now: Instant): WidgetContent {
    val today = now.atZone(widgetZone).toLocalDate()
    val midnight = today.plusDays(1).atStartOfDay(widgetZone).toInstant()
    val date = today.format(DateTimeFormatter.ofPattern("M月d日"))
    val weekday = "周" + "一二三四五六日"[today.dayOfWeek.value - 1]
    val term = snapshot?.term
    val week = termWeek(term, today)?.let { "第${it}周" } ?: when {
        term == null -> "未设学期"
        runCatching { LocalDate.parse(term.startMonday) > today }.getOrDefault(false) -> "未开学"
        runCatching { LocalDate.parse(term.startMonday).plusWeeks(term.weekCount.toLong()) <= today }.getOrDefault(false) -> "学期结束"
        else -> "学期待确认"
    }
    fun empty(title: String, time: String) = WidgetContent(date, if (signedIn) week else "未登录", "本人课表", title, time, "", midnight, weekday = weekday)
    if (!signedIn) return empty("登录后查看课程", "点击打开 God Region")
    if (snapshot == null) return empty("课表尚未同步", "联网后点击刷新")
    if (snapshot.syncedAt == 0L && snapshot.failed) return empty("课表暂未同步", "点右下角刷新")
    if (term == null) return empty("尚未配置学期", "点击打开课表")
    if (snapshot.schedule == null) return empty("还没有课表", "点击导入本人课表")
    val stale = snapshot.failed || now.toEpochMilli() - snapshot.syncedAt > 6 * 3600_000L
    val lessons = upcomingWidgetLessons(snapshot.schedule, term, now, 4)
    val lesson = lessons.firstOrNull()
        ?: return empty("暂无已知课程", if (stale) "上次同步的课表" else "点击查看完整课表")
    val caption = if (lesson.start <= now) "正在上课" else "下一节课"
    val completeness = snapshot.schedule.meta.completeness
    val note = when { stale -> " · 缓存"; completeness != "COMPLETE" -> " · 待确认"; else -> "" }
    val next = (listOf(midnight) + lessons.flatMap { listOf(it.start, it.end) }.filter { it > now }).min()
    return WidgetContent(date, week, caption + note, lesson.title,
        widgetLessonTime(lesson, now), lesson.location, next, lesson.teacher, lessons, weekday)
}

/** Reserve space for the full main course before adding readable timeline rows. */
internal fun widgetAgendaRowCount(heightDp: Int, fontScale: Float): Int =
    ((heightDp - kotlin.math.ceil(220 + 130 * (fontScale.coerceAtLeast(1f) - 1f)).toInt()) /
        kotlin.math.ceil(52 * fontScale.coerceAtLeast(1f)).toInt()).coerceIn(0, 3)

/** Keep a date on future classes without squeezing it into the large time range. */
internal fun widgetDisplayCaption(content: WidgetContent, now: Instant): String {
    val lesson = content.lessons.firstOrNull() ?: return content.caption
    val time = widgetLessonTime(lesson, now, includeEnd = false)
    val day = time.substringBefore(' ', "")
    return if (day.isBlank()) content.caption else "$day · ${content.caption}"
}

/** Imported teacher identifiers are metadata, not part of the display name. */
internal fun widgetTeacherName(raw: String): String =
    raw.replace(Regex("\\s*[（(]\\s*\\d{4,}\\s*[)）]\\s*$"), "").trim()

/** Missing/zero options are not evidence that the launcher offers a large cell. */
internal fun widgetHostDimension(minimum: Int, maximum: Int, fallback: Int): Int =
    minimum.takeIf { it > 0 } ?: maximum.takeIf { it > 0 } ?: fallback
