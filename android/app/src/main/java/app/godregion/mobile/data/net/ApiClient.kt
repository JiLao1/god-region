package app.godregion.mobile.data.net

import app.godregion.mobile.data.model.ApiErrorBody
import app.godregion.mobile.data.model.Envelope
import app.godregion.mobile.data.model.ErrorEnvelope
import app.godregion.mobile.data.model.TokenPair
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resumeWithException
import kotlinx.serialization.json.Json
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.IOException
import java.util.concurrent.TimeUnit

/** A failure with the server's error code, so the UI can react specifically. */
class ApiException(
    val status: Int,
    val code: String,
    override val message: String,
    val retryable: Boolean = false,
) : Exception(message)

/** Raised when the session is no longer usable and the user must sign in. */
class SessionExpiredException : Exception("登录状态已失效")

/** Supplies and persists tokens. Implemented over encrypted storage. */
interface TokenStore {
    fun accessToken(): String?
    fun refreshToken(): String?
    fun save(tokens: TokenPair)
    fun clear()
}

/**
 * HTTP client for the God Region API.
 *
 * Responsibilities kept here rather than in every screen:
 *  - attaching the access token,
 *  - refreshing it exactly once when several requests expire together,
 *  - turning the server's error envelope into a typed exception.
 */
class ApiClient(
    private val baseUrl: String,
    private val tokens: TokenStore,
    private val client: OkHttpClient = OkHttpClient.Builder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(60, TimeUnit.SECONDS)
        .writeTimeout(60, TimeUnit.SECONDS)
        .retryOnConnectionFailure(true)
        .build(),
) {
    private val json = Json {
        ignoreUnknownKeys = true
        explicitNulls = false
        encodeDefaults = true
        coerceInputValues = true
    }

    private val readCache = ReadCache()

    fun invalidateReads() = readCache.clear()
    val readGeneration: Long get() = readCache.revision()

    // Chat and DDL mutations cannot change timetable/member/term read results.
    private fun isIndependentWrite(path: String): Boolean =
        path.startsWith("/api/v1/chat/") || path == "/api/v1/ddl" || path.startsWith("/api/v1/ddl/")

    private fun canCache(path: String): Boolean = path.substringBefore('?').let {
        it in setOf("/api/v1/members", "/api/v1/terms", "/api/v1/bell-schedules",
            "/api/v1/schedules", "/api/v1/course-matches") ||
            it.startsWith("/api/v1/schedules/")
    }

    // A single mutex serialises refresh: with several concurrent 401s, the
    // first refreshes and the rest wait rather than all rotating the token set
    // and invalidating each other.
    private val refreshMutex = Mutex()

    private val jsonMedia = "application/json; charset=utf-8".toMediaType()
    private val binMedia = "application/octet-stream".toMediaType()

    suspend fun <T> get(path: String, serializer: kotlinx.serialization.KSerializer<T>): T =
        request("GET", path, null, serializer)

    /** Independent refresh without evicting the UI's short-lived read cache. */
    suspend fun <T> getFresh(path: String, serializer: kotlinx.serialization.KSerializer<T>): T =
        request("GET", path, null, serializer, useCache = false)

    suspend fun <T> post(
        path: String,
        body: String?,
        serializer: kotlinx.serialization.KSerializer<T>,
    ): T = request("POST", path, body, serializer)

    suspend fun <T> put(
        path: String,
        body: String?,
        serializer: kotlinx.serialization.KSerializer<T>,
    ): T = request("PUT", path, body, serializer, null)

    suspend fun <T> patch(
        path: String,
        body: String?,
        serializer: kotlinx.serialization.KSerializer<T>,
        ifMatch: Int? = null,
    ): T = request("PATCH", path, body, serializer, ifMatch)

    suspend fun <T> put(
        path: String,
        body: String?,
        serializer: kotlinx.serialization.KSerializer<T>,
        ifMatch: Int?,
    ): T = request("PUT", path, body, serializer, ifMatch)

    /** DELETE with no response body; returns Unit on success. */
    suspend fun delete(path: String) {
        withContext(Dispatchers.IO) {
            val response = execute("DELETE", path, null, authenticated = true)
            response.use {
                if (!it.isSuccessful) throw parseError(it.code, it.body?.string().orEmpty())
                if (!isIndependentWrite(path)) invalidateReads()
            }
        }
    }

    /** DELETE whose response carries the updated object, as with the avatar. */
    suspend fun <T> deleteFor(path: String, serializer: kotlinx.serialization.KSerializer<T>): T =
        request("DELETE", path, null, serializer)

    /**
     * Drops the stored session.
     *
     * Used by sign-out, and by the refresh path when the server rejects the
     * refresh token. Clearing here rather than in the caller keeps the one
     * place that decides "this session is over" next to the tokens themselves.
     */
    fun clearSession() {
        tokens.clear()
        invalidateReads()
    }

    private suspend fun <T> request(
        method: String,
        path: String,
        body: String?,
        serializer: kotlinx.serialization.KSerializer<T>,
        ifMatch: Int? = null,
        useCache: Boolean = true,
    ): T = withContext(Dispatchers.IO) {
        val authenticated = path !in setOf("/api/v1/auth/login", "/api/v1/auth/register")
        suspend fun fetch(): String {
            val response = execute(method, path, body, authenticated, ifMatch = ifMatch)
            return response.use { resp ->
                val text = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) throw parseError(resp.code, text)
                if (method != "GET" && !isIndependentWrite(path)) invalidateReads()
                text
            }
        }
        val text = if (method == "GET" && useCache && canCache(path))
            readCache.load("${tokens.accessToken()}|$path") { fetch() }
        else fetch()
        val envelope = json.decodeFromString(Envelope.serializer(serializer), text)
        envelope.data ?: throw ApiException(200, "EMPTY", "服务器没有返回数据")
    }

    /**
     * Executes a request, refreshing once on 401.
     *
     * Only one retry is attempted: if a refreshed token is still rejected, the
     * session really is gone and the caller must sign in again.
     */
    private suspend fun execute(
        method: String,
        path: String,
        body: String?,
        authenticated: Boolean,
        isRetry: Boolean = false,
        ifMatch: Int? = null,
    ): okhttp3.Response {
        val builder = Request.Builder().url(baseUrl + path)
        val usedToken = tokens.accessToken()
        if (authenticated) {
            usedToken?.let { builder.header("Authorization", "Bearer $it") }
        }
        // The server reads the expected version from If-Match, not the body:
        // sending it only in the body would make the guard silently ineffective.
        ifMatch?.let { builder.header("If-Match", "\"$it\"") }
        val requestBody = (body ?: if (method in setOf("POST", "PUT", "PATCH")) "{}" else null)
            ?.toRequestBody(jsonMedia)
        builder.method(method, requestBody)

        val response = client.newCall(builder.build()).awaitResponse()
        if (response.code != 401 || !authenticated || isRetry) return response

        // Drain and close before retrying so the connection is reusable.
        response.close()
        refreshSession(usedToken)
        return execute(method, path, body, authenticated, isRetry = true, ifMatch = ifMatch)
    }

    /** Rotates the token pair, collapsing concurrent callers into one attempt. */
    suspend fun refreshSession(rejectedAccessToken: String? = tokens.accessToken()) = withContext(Dispatchers.IO) {
        refreshMutex.withLock {
            // Other failed requests may already have rotated the pair while
            // this one was waiting. A mutex alone only serialises rotations.
            if (tokens.accessToken() != rejectedAccessToken) {
                if (tokens.accessToken().isNullOrBlank()) throw SessionExpiredException()
                return@withLock
            }
            val refresh = tokens.refreshToken() ?: throw SessionExpiredException()
            val body = """{"refresh_token":${quote(refresh)}}"""
            val request = Request.Builder()
                .url("$baseUrl/api/v1/auth/refresh")
                .post(body.toRequestBody(jsonMedia))
                .build()
            val response = try {
                client.newCall(request).awaitResponse()
            } catch (e: IOException) {
                throw ApiException(0, "NETWORK", "网络不可用，请稍后重试", retryable = true)
            }
            response.use { resp ->
                val text = resp.body?.string().orEmpty()
                // Do not overwrite a new login or restore a logged-out session.
                if (tokens.refreshToken() != refresh) throw SessionExpiredException()
                if (resp.code == 401) {
                    // The refresh token is spent or revoked: the session is over,
                    // and dropping it is what moves the UI back to the login
                    // form instead of leaving every screen reporting a load
                    // failure it cannot recover from.
                    clearSession()
                    throw SessionExpiredException()
                }
                if (!resp.isSuccessful) throw parseError(resp.code, text)
                val pair = json.decodeFromString(Envelope.serializer(TokenPair.serializer()), text).data
                    ?: throw SessionExpiredException()
                tokens.save(pair)
            }
        }
    }

    /** Uploads raw bytes for a reserved upload slot. */
    suspend fun uploadBytes(uploadId: String, bytes: ByteArray): app.godregion.mobile.data.model.UploadedMedia =
        withContext(Dispatchers.IO) {
            val usedToken = tokens.accessToken()
            val request = Request.Builder()
                .url("$baseUrl/api/v1/media/uploads/$uploadId/content")
                .put(bytes.toRequestBody(binMedia))
                .apply { usedToken?.let { header("Authorization", "Bearer $it") } }
                .build()
            var response = client.newCall(request).awaitResponse()
            if (response.code == 401) {
                response.close()
                refreshSession(usedToken)
                val retry = Request.Builder()
                    .url("$baseUrl/api/v1/media/uploads/$uploadId/content")
                    .put(bytes.toRequestBody(binMedia))
                    .apply { tokens.accessToken()?.let { header("Authorization", "Bearer $it") } }
                    .build()
                response = client.newCall(retry).awaitResponse()
            }
            response.use { resp ->
                val text = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) throw parseError(resp.code, text)
                json.decodeFromString(
                    Envelope.serializer(app.godregion.mobile.data.model.UploadedMedia.serializer()), text,
                ).data ?: throw ApiException(resp.code, "EMPTY", "上传未返回结果")
            }
        }

    /** Raw JSON helpers so screens can send ad-hoc bodies without a serializer. */
    fun encode(value: Any): String = json.encodeToString(
        kotlinx.serialization.serializer(value.javaClass), value,
    )

    fun json(): Json = json

    /** Builds an authenticated URL for media, used by the image loader. */
    fun mediaUrl(mediaId: String): String = "$baseUrl/api/v1/media/$mediaId"

    /** Exposes the OkHttp client for the WebSocket factory. */
    fun httpClient(): OkHttpClient = client

    private fun parseError(status: Int, body: String): ApiException {
        val parsed = runCatching {
            json.decodeFromString(ErrorEnvelope.serializer(), body)
        }.getOrNull()
        val err: ApiErrorBody = parsed?.error ?: ApiErrorBody()
        return ApiException(status, err.code, err.message, err.retryable)
    }

    /** Minimal JSON string quoting for values interpolated into a body. */
    private fun quote(s: String): String {
        val sb = StringBuilder("\"")
        for (c in s) {
            when (c) {
                '"' -> sb.append("\\\"")
                '\\' -> sb.append("\\\\")
                '\n' -> sb.append("\\n")
                '\r' -> sb.append("\\r")
                '\t' -> sb.append("\\t")
                else -> if (c < ' ') sb.append("\\u%04x".format(c.code)) else sb.append(c)
            }
        }
        return sb.append("\"").toString()
    }
}

/** Cancelling a screen load cancels the underlying socket, not just its UI job. */
internal suspend fun okhttp3.Call.awaitResponse(): okhttp3.Response = suspendCancellableCoroutine { continuation ->
    continuation.invokeOnCancellation { cancel() }
    enqueue(object : okhttp3.Callback {
        override fun onFailure(call: okhttp3.Call, e: IOException) {
            if (!continuation.isCancelled) continuation.resumeWithException(e)
        }
        override fun onResponse(call: okhttp3.Call, response: okhttp3.Response) {
            continuation.resume(response) { _, value, _ -> value.close() }
        }
    })
}
