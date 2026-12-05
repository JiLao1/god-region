package app.godregion.mobile.data.net

import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test

class ReadCacheTest {
    @Test fun expiresUsingMonotonicClock() = runBlocking {
        var time = 0L
        val cache = ReadCache(ttlMillis = 20, clock = { time })
        assertEquals("one", cache.load("key") { "one" })
        time = 19
        assertEquals("one", cache.load("key") { "two" })
        time = 20
        assertEquals("two", cache.load("key") { "two" })
    }

    @Test fun invalidationDuringFetchPreventsStaleCacheRefill() = runBlocking {
        val cache = ReadCache()
        val started = CompletableDeferred<Unit>()
        val finish = CompletableDeferred<Unit>()
        val old = async { cache.load("key") { started.complete(Unit); finish.await(); "old" } }
        started.await()
        cache.clear()
        finish.complete(Unit)
        assertEquals("old", old.await())
        assertEquals("new", cache.load("key") { "new" })
    }

    @Test fun simultaneousReadersShareFetch() = runBlocking {
        val cache = ReadCache()
        var requests = 0
        val values = (1..10).map { async { cache.load("key") { requests++; yield(); "value" } } }.awaitAll()
        assertEquals(10, values.size)
        assertEquals(1, requests)
    }
}
