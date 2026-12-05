package app.godregion.mobile.ui.schedule

import app.godregion.mobile.data.model.StoredSchedule
import app.godregion.mobile.data.model.Term
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import java.util.Locale
import java.util.UUID

private val calendarStamp = DateTimeFormatter.ofPattern("uuuuMMdd'T'HHmmss'Z'", Locale.ROOT)
    .withZone(ZoneOffset.UTC)

private fun calendarText(value: String) = value.replace("\\", "\\\\")
    .replace("\r\n", "\n").replace("\r", "\n").replace("\n", "\\n")
    .replace(";", "\\;").replace(",", "\\,")

/** Fold at UTF-8 character boundaries. Continuation lines include the space in their limit. */
private fun StringBuilder.calendarLine(line: String) {
    var bytes = 0
    var index = 0
    while (index < line.length) {
        val codePoint = line.codePointAt(index)
        val end = index + Character.charCount(codePoint)
        val width = when {
            codePoint <= 0x7f -> 1
            codePoint <= 0x7ff -> 2
            codePoint <= 0xffff -> 3
            else -> 4
        }
        if (bytes + width > 75) {
            append("\r\n ")
            bytes = 1
        }
        append(line, index, end)
        bytes += width
        index = end
    }
    append("\r\n")
}

internal fun scheduleCalendar(schedule: StoredSchedule, term: Term, now: Instant = Instant.now()): String? {
    require(schedule.meta.termId == term.id)
    val monday = LocalDate.parse(term.startMonday)
    val zone = ZoneId.of(term.timezone)
    val stamp = calendarStamp.format(now)
    val eventIds = hashSetOf<UUID>()
    val calendar = buildString {
        calendarLine("BEGIN:VCALENDAR")
        calendarLine("VERSION:2.0")
        calendarLine("PRODID:-//God Region//Schedule//ZH")
        calendarLine("CALSCALE:GREGORIAN")
        for (course in schedule.courses) {
            for (meeting in course.meetings) {
                if (meeting.weekday !in 1..7 || meeting.startMinute !in 0..1439 ||
                    meeting.endMinute !in (meeting.startMinute + 1)..1440) continue
                for (week in meeting.weeks.distinct().filter { it in 1..term.weekCount }) {
                    val day = monday.plusDays((week - 1L) * 7L + meeting.weekday - 1L).atStartOfDay()
                    val start = day.plusMinutes(meeting.startMinute.toLong()).atZone(zone).toInstant()
                    val end = day.plusMinutes(meeting.endMinute.toLong()).atZone(zone).toInstant()
                    val key = listOf(schedule.meta.id, term.id, course.logicalKey.ifBlank { course.title },
                        start, end, meeting.location).joinToString("\u001f")
                    val id = UUID.nameUUIDFromBytes(key.toByteArray(Charsets.UTF_8))
                    if (!eventIds.add(id)) continue
                    calendarLine("BEGIN:VEVENT")
                    calendarLine("UID:$id@godregion")
                    calendarLine("DTSTAMP:$stamp")
                    calendarLine("DTSTART:${calendarStamp.format(start)}")
                    calendarLine("DTEND:${calendarStamp.format(end)}")
                    calendarLine("SUMMARY:${calendarText(course.title)}")
                    if (meeting.location.isNotBlank()) calendarLine("LOCATION:${calendarText(meeting.location)}")
                    val details = listOf(course.teacher, course.note).filter { it.isNotBlank() }.joinToString("\n")
                    if (details.isNotEmpty()) calendarLine("DESCRIPTION:${calendarText(details)}")
                    calendarLine("END:VEVENT")
                }
            }
        }
        calendarLine("END:VCALENDAR")
    }
    return calendar.takeIf { eventIds.isNotEmpty() }
}
