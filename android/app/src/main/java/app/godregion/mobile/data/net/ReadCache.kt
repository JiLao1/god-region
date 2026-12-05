package app.godregion.mobile.data.net

import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/** Small, memory-only cache. No message history, credentials or disk persistence. */
internal class ReadCache(
    private val ttlMillis: Long = 20_000,
    private val clock: () -> Long = { System.nanoTime() / 1_000_000 },
) {
    private data class Entry(val text: String, val expires: Long)
    private val entries = LinkedHashMap<String, Entry>(64, 0.75f, true)
    private val locks = Array(32) { Mutex() }
    private var generation = 0L

    @Synchronized fun clear() { entries.clear(); generation++ }
    @Synchronized fun revision(): Long = generation

    suspend fun load(key: String, fetch: suspend () -> String): String =
        locks[(key.hashCode() and Int.MAX_VALUE) % locks.size].withLock {
            val epoch: Long
            synchronized(this) {
                entries[key]?.takeIf { it.expires > clock() }?.let { return@withLock it.text }
                epoch = generation
            }
            val value = fetch()
            synchronized(this) {
                // A mutation/hint during this request invalidates its result too.
                if (epoch == generation && value.length <= 512_000) {
                    entries[key] = Entry(value, clock() + ttlMillis)
                    while (entries.size > 32) entries.remove(entries.keys.first())
                }
            }
            value
        }
}
