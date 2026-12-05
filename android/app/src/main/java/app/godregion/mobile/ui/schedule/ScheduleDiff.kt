package app.godregion.mobile.ui.schedule

import app.godregion.mobile.data.model.Period
import app.godregion.mobile.data.model.StoredSchedule
import app.godregion.mobile.data.repo.UploadCourse
import java.time.LocalTime
import java.time.format.DateTimeFormatter
import java.util.Locale

private val weekdays = listOf("周一", "周二", "周三", "周四", "周五", "周六", "周日")
private val timeFormat = DateTimeFormatter.ofPattern("HH:mm", Locale.ROOT)

private fun courseScheduleDescription(
    teacher: String, campus: String, meetings: List<String>,
): String = (listOf(teacher, campus).filter { it.isNotBlank() } + meetings.sorted()).joinToString("\n")

private fun minuteLabel(minute: Int): String = when (minute) {
    1440 -> "24:00"
    in 0..1439 -> LocalTime.ofSecondOfDay(minute * 60L).format(timeFormat)
    else -> "待确认"
}

private fun meetingDescription(
    weekday: Int, start: Int?, end: Int?, startPeriod: Int, endPeriod: Int,
    weeks: List<Int>, location: String,
): String {
    val day = weekdays.getOrElse(weekday - 1) { "日期待确认" }
    val time = if (start != null && end != null) "${minuteLabel(start)}–${minuteLabel(end)}"
        else "第 $startPeriod–$endPeriod 节"
    val weekText = weeks.distinct().sorted().joinToString("、")
    return listOf(day, time, weekText.takeIf { it.isNotEmpty() }?.let { "$it 周" }.orEmpty(), location)
        .filter { it.isNotBlank() }.joinToString(" · ")
}

internal data class CoursePreview(val title: String, val details: String)
internal data class CourseChange(val previous: CoursePreview, val next: CoursePreview)
internal data class ScheduleDiff(
    val added: List<CoursePreview>,
    val removed: List<CoursePreview>,
    val changed: List<CourseChange>,
)

internal fun previewCourses(courses: List<UploadCourse>, periods: List<Period>): Map<String, CoursePreview> {
    val byIndex = periods.associateBy { it.index }
    return courses.associate { course ->
        val details = course.meetings.map { m ->
            meetingDescription(m.weekday, byIndex[m.startPeriod]?.startMinute,
                byIndex[m.endPeriod]?.endMinute, m.startPeriod, m.endPeriod, m.weeks, m.location)
        }
        course.logicalKey to CoursePreview(course.title, courseScheduleDescription(course.teacher, course.campus, details))
    }
}

internal fun compareSchedule(current: StoredSchedule?, incoming: List<UploadCourse>, periods: List<Period>): ScheduleDiff {
    val before = current?.courses.orEmpty().associate { course ->
        val details = course.meetings.map { m ->
            meetingDescription(m.weekday, m.startMinute, m.endMinute, m.startPeriod, m.endPeriod, m.weeks, m.location)
        }
        course.logicalKey to CoursePreview(course.title, courseScheduleDescription(course.teacher, course.campus, details))
    }
    val after = previewCourses(incoming, periods)
    return ScheduleDiff(
        added = after.filterKeys { it !in before }.values.sortedBy { it.title },
        removed = before.filterKeys { it !in after }.values.sortedBy { it.title },
        changed = after.mapNotNull { (key, next) ->
            before[key]?.takeIf { it != next }?.let { CourseChange(it, next) }
        }.sortedBy { it.next.title },
    )
}
