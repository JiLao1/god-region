package app.godregion.mobile.ui.screens

import app.godregion.mobile.data.model.ScheduleMeta
import app.godregion.mobile.data.model.StoredSchedule
import org.junit.Assert.*
import org.junit.Test

class ScheduleContentCacheTest {
    private fun schedule(member: String, term: String = "term", version: Int = 1) =
        StoredSchedule(meta = ScheduleMeta(ownerId = member, termId = term, version = version))

    @Test fun returningToAMemberReusesTheirOwnSchedule() {
        val cache = ScheduleContentCache()
        val a = schedule("a"); val b = schedule("b")
        cache.put("a", "term", a); cache.put("b", "term", b)
        assertSame(b, cache.peek("b", "term")!!.value)
        assertSame(a, cache.peek("a", "term")!!.value)
        assertNull(cache.peek("a", "another-term"))
        assertNull(cache.peek("unknown", "term"))
    }
    @Test fun expiredContentIsAPreviewRatherThanABlankPage() {
        var now = 0L
        val cache = ScheduleContentCache(clock = { now }, ttlMillis = 20)
        val value = schedule("a")
        cache.put("a", "term", value)
        assertTrue(cache.peek("a", "term")!!.fresh)
        now = 20
        assertFalse(cache.peek("a", "term")!!.fresh)
        assertSame(value, cache.peek("a", "term")!!.value)
    }
    @Test fun aKnownNewRevisionInvalidatesTheOldPreview() {
        val cache = ScheduleContentCache()
        cache.put("a", "term", schedule("a", version = 1))
        assertNull(cache.peek("a", "term", expectedVersion = 2))
        cache.put("a", "term", schedule("a", version = 3))
        assertEquals(3, cache.peek("a", "term", expectedVersion = 2)!!.value!!.meta.version)
    }
    @Test fun aConfirmedMissingScheduleDoesNotFetchOnEverySwitch() {
        val cache = ScheduleContentCache()
        cache.put("a", "term", null)
        assertNotNull(cache.peek("a", "term"))
        assertTrue(cache.peek("a", "term")!!.fresh)
        assertNull(cache.peek("a", "term", expectedVersion = 1))
    }
    @Test fun inactiveEntriesAreEvictedAndChangesCanClearAllPreviews() {
        val cache = ScheduleContentCache(capacity = 2)
        cache.put("a", "term", schedule("a")); cache.put("b", "term", schedule("b"))
        cache.peek("a", "term")
        cache.put("c", "term", schedule("c"))
        assertNull(cache.peek("b", "term"))
        assertNotNull(cache.peek("a", "term"))
        cache.clear()
        assertNull(cache.peek("a", "term"))
    }
}
