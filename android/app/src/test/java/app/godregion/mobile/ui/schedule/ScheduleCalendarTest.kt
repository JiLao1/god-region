package app.godregion.mobile.ui.schedule

import app.godregion.mobile.data.model.ScheduleMeta
import app.godregion.mobile.data.model.StoredCourse
import app.godregion.mobile.data.model.StoredMeeting
import app.godregion.mobile.data.model.StoredSchedule
import app.godregion.mobile.data.model.Term
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

class ScheduleCalendarTest {
    @Test fun calendarUsesExplicitTeachingWeeksTimezoneAndUtf8Folding() {
        val term = Term(id = "term", startMonday = "2026-11-02", weekCount = 4, timezone = "Asia/Shanghai")
        val name = "理论力学🚀".repeat(12)
        val event = StoredMeeting(weekday = 1, startMinute = 480, endMinute = 525,
            weeks = listOf(1, 3, 3, 7), location = "安楼,A106;教室")
        val schedule = StoredSchedule(ScheduleMeta(id = "s", termId = term.id),
            listOf(StoredCourse(logicalKey = "lesson", title = name, teacher = "张老师", meetings = listOf(event, event))))
        val now = Instant.parse("2026-11-01T00:00:00Z")
        val actual = requireNotNull(scheduleCalendar(schedule, term, now))
        val logicalLines = actual.replace("\r\n ", "").split("\r\n")
        val starts = logicalLines.filter { it.startsWith("DTSTART:") }
        assertEquals(listOf("DTSTART:20261102T000000Z", "DTSTART:20261116T000000Z"), starts)
        assertTrue(logicalLines.contains("DTEND:20261102T004500Z"))
        assertTrue(logicalLines.contains("SUMMARY:$name"))
        assertTrue(logicalLines.contains("LOCATION:安楼\\,A106\\;教室"))
        assertTrue(actual.split("\r\n").all { it.toByteArray(Charsets.UTF_8).size <= 75 })
        assertEquals(2, logicalLines.count { it.startsWith("UID:") })
        assertEquals(actual, scheduleCalendar(schedule, term, now))
    }
}
