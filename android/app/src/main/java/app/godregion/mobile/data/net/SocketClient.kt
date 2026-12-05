package app.godregion.mobile.data.net

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.BufferOverflow
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.contentOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import java.util.concurrent.TimeUnit

/** Connection state surfaced to the UI, so it can say what is actually true. */
enum class ConnectionState { IDLE, CONNECTING, CONNECTED, RECONNECTING, OFFLINE }

/**
 * A hint that something changed.
 *
 * The socket deliberately carries no message bodies: it says *that* data
 * changed and the app fetches the content over HTTPS, which is what makes a
 * dropped connection lose nothing.
 */
data class ChangeHint(
    val entityType: String,
    val entityId: String,
    val action: String,
    val seq: Long,
    val eventId: Long,
)

/**
 * Maintains the realtime connection.
 *
 * Reconnection uses exponential backoff with jitter: without jitter, four
 * phones that reconnect after the same outage would keep colliding on every
 * retry.
 */
class SocketClient(
    private val baseUrl: String,
    private val tokens: TokenStore,
    private val client: OkHttpClient,
    private val refreshAccess: suspend (String) -> Unit = {},
) {
    private val json = Json { ignoreUnknownKeys = true }

    private val _state = MutableStateFlow(ConnectionState.IDLE)
    val state: StateFlow<ConnectionState> = _state

    // extraBufferCapacity keeps the emitter non-blocking: a slow collector must
    // not stall the socket reader.
    private val _hints = MutableSharedFlow<ChangeHint>(
        replay = 0,
        extraBufferCapacity = 64,
        onBufferOverflow = BufferOverflow.DROP_OLDEST,
    )
    val hints: SharedFlow<ChangeHint> = _hints

    private val webSocketClient = client.newBuilder().pingInterval(30, TimeUnit.SECONDS).build()
    private var socket: WebSocket? = null
    private var loop: Job? = null
    private var attempt = 0

    /** Starts the connection loop; safe to call repeatedly. */
    fun connect(scope: CoroutineScope) {
        if (loop?.isActive == true) return
        loop = scope.launch {
            while (isActive) {
                val token = tokens.accessToken()
                if (token.isNullOrBlank()) {
                    _state.value = ConnectionState.OFFLINE
                    delay(2_000)
                    continue
                }
                _state.value =
                    if (attempt == 0) ConnectionState.CONNECTING else ConnectionState.RECONNECTING

                val closed = kotlinx.coroutines.CompletableDeferred<Int>()
                val request = Request.Builder()
                    .url(baseUrl.replace("https://", "wss://").replace("http://", "ws://") + "/api/v1/ws")
                    .header("Authorization", "Bearer $token")
                    .build()

                val activeSocket = webSocketClient.newWebSocket(request, object : WebSocketListener() {
                        override fun onOpen(webSocket: WebSocket, response: Response) {
                            attempt = 0
                            _state.value = ConnectionState.CONNECTED
                        }

                        override fun onMessage(webSocket: WebSocket, text: String) {
                            handleFrame(text)
                        }

                        override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                            closed.complete(response?.code ?: 0)
                        }

                        override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                            webSocket.close(code, reason)
                        }

                        override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                            closed.complete(code)
                        }
                    })

                socket = activeSocket
                val closeCode = try { closed.await() } finally {
                    activeSocket.cancel()
                    if (socket === activeSocket) socket = null
                }
                if (closeCode == 401 || closeCode == 1008) {
                    try { refreshAccess(token) }
                    catch (e: kotlinx.coroutines.CancellationException) { throw e }
                    catch (_: Exception) { /* retry with bounded backoff */ }
                }
                if (!isActive) break

                _state.value = ConnectionState.RECONNECTING
                attempt = (attempt + 1).coerceAtMost(6) // caps the delay at ~60s
                val backoff = (1L shl attempt) * 1_000L
                val jitter = (0..1000).random().toLong()
                delay((backoff + jitter).coerceAtMost(60_000L))
            }
        }
    }

    fun disconnect() {
        loop?.cancel()
        loop = null
        socket?.close(1000, "client closing")
        socket = null
        _state.value = ConnectionState.IDLE
    }

    private fun handleFrame(text: String) {
        val obj = runCatching { json.parseToJsonElement(text) as? JsonObject }.getOrNull() ?: return
        if (obj.str("type") != "event_hint") return
        _hints.tryEmit(
            ChangeHint(
                entityType = obj.str("entity_type"),
                entityId = obj.str("entity_id"),
                action = obj.str("action"),
                seq = obj.long("seq"),
                eventId = obj.long("event_id"),
            ),
        )
    }

    /** Reads a string field defensively: a missing or non-string value is empty. */
    private fun JsonObject.str(key: String): String =
        (this[key] as? kotlinx.serialization.json.JsonPrimitive)?.contentOrNull.orEmpty()

    /**
     * Reads a numeric field defensively.
     *
     * Event ids arrive as numbers, but the server serialises large cursors as
     * decimal strings in some places, so both forms are accepted here.
     */
    private fun JsonObject.long(key: String): Long {
        val prim = this[key] as? kotlinx.serialization.json.JsonPrimitive ?: return 0L
        return prim.contentOrNull?.toLongOrNull() ?: 0L
    }
}
