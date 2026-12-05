package app.godregion.mobile.ui.screens

import app.godregion.mobile.data.model.*
import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test

class ScheduleLoadingTest {
    @Test fun retryRequestsOnlyFailedDays() = runBlocking {
        val first = loadWeekDays<Int> { day -> if (day == 3) error("network") else day }
        assertEquals(6, first.size)
        val requested = mutableListOf<Int>()
        val second = loadWeekDays(first) { requested += it; it }
        assertEquals(listOf(3), requested)
        assertEquals((1..7).toSet(), second.keys)
    }
    @Test fun allFailuresCanBeRetried() = runBlocking {
        val failed = loadWeekDays<Int> { error("offline") }
        assertTrue(failed.isEmpty())
        assertEquals(7, loadWeekDays(failed) { it }.size)
    }
    @Test fun cancelledWeekDoesNotProducePartialSuccess() = runBlocking {
        try {
            loadWeekDays<Int> { if (it == 2) throw CancellationException("week changed") else it }
            fail("cancellation must propagate")
        } catch (_: CancellationException) { }
    }
    @Test fun hiddenMembersDoNotConsumeAvatarLimit() {
        val members = (1..6).map { Member(id = "$it", status = if (it <= 2) "DISABLED" else "ACTIVE") }
        assertEquals(listOf("3", "4", "5", "6"), matchingMembers(listOf("1", "2", "3", "3", "4", "5", "6"), members).map { it.id })
    }
    @Test fun newTermCannotRetainOldTimetableOrAvailability() {
        val old = HomeData(date = "2026-09-21", term = Term(id = "old"),
            schedule = StoredSchedule(), availability = AvailabilityResult())
        val changed = old.inContext(Term(id = "new"), emptyList(), "2026-09-21")
        assertNull(changed.schedule)
        assertNull(changed.availability)
    }
    @Test fun newDayClearsAvailabilityButKeepsTimetable() {
        val term = Term(id = "term")
        val old = HomeData(date = "2026-09-20", term = term, schedule = StoredSchedule(),
            availability = AvailabilityResult())
        val changed = old.inContext(term, emptyList(), "2026-09-21")
        assertNull(changed.availability)
        assertEquals(old.schedule, changed.schedule)
    }
    @Test fun sameContextRetainsContentForTransientFailure() {
        val term = Term(id = "term")
        val old = HomeData(date = "2026-09-21", term = term, schedule = StoredSchedule())
        assertEquals(old, old.inContext(term, emptyList(), "2026-09-21"))
    }
}
