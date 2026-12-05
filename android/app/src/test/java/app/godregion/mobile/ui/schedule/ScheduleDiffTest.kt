package app.godregion.mobile.ui.schedule

import app.godregion.mobile.data.model.Period
import app.godregion.mobile.data.model.StoredCourse
import app.godregion.mobile.data.model.StoredMeeting
import app.godregion.mobile.data.model.StoredSchedule
import app.godregion.mobile.data.repo.UploadCourse
import app.godregion.mobile.data.repo.UploadMeeting
import org.junit.Assert.*
import org.junit.Test

class ScheduleDiffTest {
    @Test fun diffDetectsChangedRoomAndBellTimesAndIgnoresWeekOrdering() {
        val oldMeeting = StoredMeeting(weekday = 1, startPeriod = 1, endPeriod = 1,
            startMinute = 480, endMinute = 525, weeks = listOf(3, 1), location = "A101")
        val old = StoredSchedule(courses = listOf(
            StoredCourse(logicalKey = "keep", title = "时间变化", meetings = listOf(oldMeeting)),
            StoredCourse(logicalKey = "delete", title = "删除课", meetings = listOf(oldMeeting)),
        ))
        val newMeeting = UploadMeeting(1, 1, 1, listOf(1, 3, 3), "A101")
        val new = listOf(
            UploadCourse(logicalKey = "keep", title = "时间变化", meetings = listOf(newMeeting)),
            UploadCourse(logicalKey = "add", title = "新增课", meetings = listOf(newMeeting.copy(location = "B202"))),
        )
        val sameTime = compareSchedule(old, new, listOf(Period(1, 480, 525)))
        assertTrue(sameTime.changed.isEmpty())
        assertEquals("删除课", sameTime.removed.single().title)
        assertEquals("新增课", sameTime.added.single().title)
        val next = listOf(new.first().copy(meetings = listOf(newMeeting.copy(location = "A205"))), new.last())
        val change = compareSchedule(old, next, listOf(Period(1, 510, 555))).changed.single()
        assertTrue(change.previous.details.contains("08:00–08:45"))
        assertTrue(change.next.details.contains("08:30–09:15"))
        assertTrue(change.next.details.contains("A205"))
    }
}
