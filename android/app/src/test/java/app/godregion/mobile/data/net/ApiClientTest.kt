package app.godregion.mobile.data.net

import app.godregion.mobile.data.model.TokenPair
import kotlinx.coroutines.*
import kotlinx.serialization.builtins.serializer
import okhttp3.*
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.ResponseBody.Companion.toResponseBody
import okio.Buffer
import org.junit.Assert.*
import org.junit.Test
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger

class ApiClientTest {
    @Test fun ddlPublishCompleteAndDeletePreserveTimetableReads() = runBlocking {
        val reads = AtomicInteger()
        val http = OkHttpClient.Builder().addInterceptor { chain ->
            if (chain.request().method == "GET") reads.incrementAndGet()
            response(chain.request())
        }.build()
        try {
            val api = ApiClient("https://unit.test", Tokens(), http)
            val generation = api.readGeneration
            api.get("/api/v1/schedules/x?owner_id=a&term_id=term", String.serializer())
            api.post("/api/v1/ddl", "{}", String.serializer())
            api.put("/api/v1/ddl/id/completion", "{}", String.serializer())
            api.delete("/api/v1/ddl/id")
            assertEquals(generation, api.readGeneration)
            api.get("/api/v1/schedules/x?owner_id=a&term_id=term", String.serializer())
            assertEquals(1, reads.get())
            api.put("/api/v1/me/schedules/term", "{}", String.serializer())
            assertTrue(api.readGeneration > generation)
            api.get("/api/v1/schedules/x?owner_id=a&term_id=term", String.serializer())
            assertEquals(2, reads.get())
        } finally { http.dispatcher.executorService.shutdownNow() }
    }
    @Test fun explicitFreshReadBypassesCacheWithoutEvictingUiReads() = runBlocking {
        val reads = AtomicInteger()
        val http = OkHttpClient.Builder().addInterceptor { chain ->
            val number = reads.incrementAndGet()
            response(chain.request(), body = """{"data":"value$number"}""")
        }.build()
        try {
            val api = ApiClient("https://unit.test", Tokens(), http)
            val generation = api.readGeneration
            assertEquals("value1", api.get("/api/v1/terms", String.serializer()))
            assertEquals("value2", api.getFresh("/api/v1/terms", String.serializer()))
            assertEquals("value1", api.get("/api/v1/terms", String.serializer()))
            assertEquals(generation, api.readGeneration)
            assertEquals(2, reads.get())
        } finally { http.dispatcher.executorService.shutdownNow() }
    }
    private class Tokens : TokenStore {
        @Volatile var pair: TokenPair? = TokenPair("old", "refresh-old")
        override fun accessToken() = pair?.accessToken
        override fun refreshToken() = pair?.refreshToken
        override fun save(tokens: TokenPair) { pair = tokens }
        override fun clear() { pair = null }
    }
    private fun response(request: Request, code: Int = 200, body: String = """{"data":"ok"}""") =
        Response.Builder().request(request).protocol(Protocol.HTTP_1_1).code(code).message("test")
            .body(body.toResponseBody("application/json".toMediaType())).build()

    @Test fun concurrent401sRotateOnlyOnce() = runBlocking {
        val tokens = Tokens()
        val oldRequests = CountDownLatch(4)
        val rotations = AtomicInteger()
        val http = OkHttpClient.Builder().addInterceptor { chain ->
            val r = chain.request()
            when {
                r.url.encodedPath.endsWith("/refresh") -> {
                    rotations.incrementAndGet()
                    response(r, body = """{"data":{"access_token":"new","refresh_token":"refresh-new"}}""")
                }
                r.header("Authorization") == "Bearer old" -> {
                    oldRequests.countDown()
                    check(oldRequests.await(5, TimeUnit.SECONDS))
                    response(r, 401, """{"error":{"code":"EXPIRED","message":"expired"}}""")
                }
                else -> response(r)
            }
        }.build()
        try {
            val api = ApiClient("https://unit.test", tokens, http)
            val results = withTimeout(10_000) {
                (1..4).map { async(Dispatchers.Default) { api.get("/api/v1/chat/room", String.serializer()) } }.awaitAll()
            }
            assertEquals(listOf("ok", "ok", "ok", "ok"), results)
            assertEquals(1, rotations.get())
        } finally { http.dispatcher.executorService.shutdownNow() }
    }

    @Test fun nullPostAndPutHaveValidEmptyJsonBodies() = runBlocking {
        val seen = mutableListOf<String>()
        val http = OkHttpClient.Builder().addInterceptor { chain ->
            val buffer = Buffer()
            chain.request().body!!.writeTo(buffer)
            seen.add(buffer.readUtf8())
            response(chain.request())
        }.build()
        try {
            val api = ApiClient("https://unit.test", Tokens(), http)
            api.post("/api/v1/chat/messages/id/recall", null, String.serializer())
            api.put("/api/v1/ddl/id/completion", null, String.serializer())
            assertEquals(listOf("{}", "{}"), seen)
        } finally { http.dispatcher.executorService.shutdownNow() }
    }

    @Test fun login401DoesNotRotateOrClearExistingSession() = runBlocking {
        val calls = AtomicInteger()
        val tokens = Tokens()
        val http = OkHttpClient.Builder().addInterceptor { chain ->
            calls.incrementAndGet()
            assertNull(chain.request().header("Authorization"))
            response(chain.request(), 401, """{"error":{"code":"INVALID","message":"wrong password"}}""")
        }.build()
        try {
            val api = ApiClient("https://unit.test", tokens, http)
            try { api.post("/api/v1/auth/login", "{}", String.serializer()); fail("expected 401") }
            catch (e: ApiException) { assertEquals(401, e.status) }
            assertEquals(1, calls.get())
            assertEquals("old", tokens.accessToken())
        } finally { http.dispatcher.executorService.shutdownNow() }
    }

    @Test fun logoutDuringRefreshCannotRestoreOldSession() = runBlocking {
        val tokens = Tokens()
        val http = OkHttpClient.Builder().addInterceptor { chain ->
            tokens.clear()
            response(chain.request(), body = """{"data":{"access_token":"new","refresh_token":"refresh-new"}}""")
        }.build()
        try {
            try { ApiClient("https://unit.test", tokens, http).refreshSession(); fail("must remain logged out") }
            catch (_: SessionExpiredException) { }
            assertNull(tokens.accessToken())
        } finally { http.dispatcher.executorService.shutdownNow() }
    }

    @Test fun cancellingRequestCancelsOkHttpCall() = runBlocking {
        val entered = CompletableDeferred<Call>()
        val release = CountDownLatch(1)
        val http = OkHttpClient.Builder().addInterceptor { chain ->
            entered.complete(chain.call())
            check(release.await(5, TimeUnit.SECONDS))
            response(chain.request())
        }.build()
        try {
            val job = launch { ApiClient("https://unit.test", Tokens(), http).get("/slow", String.serializer()) }
            val call = withTimeout(5000) { entered.await() }
            job.cancelAndJoin()
            assertTrue(call.isCanceled())
        } finally { release.countDown(); http.dispatcher.executorService.shutdown() }
    }

    @Test fun readsAreCachedButMutationInvalidatesAndAccountsAreIsolated() = runBlocking {
        val calls = AtomicInteger()
        val tokens = Tokens()
        val http = OkHttpClient.Builder().addInterceptor { chain ->
            calls.incrementAndGet(); response(chain.request())
        }.build()
        try {
            val api = ApiClient("https://unit.test", tokens, http)
            repeat(3) { api.get("/api/v1/terms", String.serializer()) }
            assertEquals(1, calls.get())
            api.post("/api/v1/terms", "{}", String.serializer())
            api.get("/api/v1/terms", String.serializer())
            assertEquals(3, calls.get())
            tokens.save(TokenPair("another-account", "another-refresh"))
            api.get("/api/v1/terms", String.serializer())
            assertEquals(4, calls.get())
            repeat(2) { api.get("/api/v1/chat/room", String.serializer()) }
            assertEquals(6, calls.get())
        } finally { http.dispatcher.executorService.shutdownNow() }
    }

    @Test fun chatWritesPreserveTimetableCache() = runBlocking {
        val reads = AtomicInteger()
        val http = OkHttpClient.Builder().addInterceptor { chain ->
            if (chain.request().method == "GET") reads.incrementAndGet()
            response(chain.request())
        }.build()
        try {
            val api = ApiClient("https://unit.test", Tokens(), http)
            api.get("/api/v1/terms", String.serializer())
            api.post("/api/v1/chat/messages", "{}", String.serializer())
            api.get("/api/v1/terms", String.serializer())
            assertEquals(1, reads.get())
            api.post("/api/v1/terms", "{}", String.serializer())
            api.get("/api/v1/terms", String.serializer())
            assertEquals(2, reads.get())
        } finally { http.dispatcher.executorService.shutdownNow() }
    }
}
