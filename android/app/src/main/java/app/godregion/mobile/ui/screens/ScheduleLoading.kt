package app.godregion.mobile.ui.screens

import app.godregion.mobile.data.model.Member
import app.godregion.mobile.data.model.StoredSchedule
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope

/** Keep successful days on retry; cancellation still cancels the entire obsolete week. */
internal suspend fun <T> loadWeekDays(
    previous: Map<Int, T> = emptyMap(),
    fetch: suspend (Int) -> T,
): Map<Int, T> = coroutineScope {
    val tasks = (1..7).filterNot { it in previous }.map { day ->
        async { day to fetchResult { fetch(day) } }
    }
    previous + tasks.mapNotNull { task ->
        val (day, result) = task.await()
        result.getOrNull()?.let { day to it }
    }
}

internal fun matchingMembers(ids: List<String>, members: List<Member>): List<Member> =
    ids.distinct().mapNotNull { id -> members.firstOrNull { it.id == id && it.isActive } }.take(4)

/** UI previews are isolated by member and term. Stale previews remain usable
 * while refreshing, but a known newer revision must never show the old one. */
internal class ScheduleContentCache(
    private val capacity: Int = 12,
    private val ttlMillis: Long = 20_000,
    private val clock: () -> Long = { System.nanoTime() / 1_000_000 },
) {
    internal data class Preview(val value: StoredSchedule?, val fresh: Boolean)
    private data class Entry(val value: StoredSchedule?, val checkedAt: Long)
    private val entries = LinkedHashMap<Pair<String, String>, Entry>(16, 0.75f, true)

    fun peek(member: String, term: String, expectedVersion: Int? = null): Preview? {
        val key = member to term
        val entry = entries[key] ?: return null
        if (expectedVersion != null && expectedVersion > (entry.value?.meta?.version ?: 0)) {
            entries.remove(key)
            return null
        }
        return Preview(entry.value, clock() - entry.checkedAt < ttlMillis)
    }

    fun put(member: String, term: String, value: StoredSchedule?) {
        require(value == null || value.meta.ownerId == member && value.meta.termId == term)
        entries[member to term] = Entry(value, clock())
        while (entries.size > capacity) entries.remove(entries.keys.first())
    }

    fun clear() = entries.clear()
}
