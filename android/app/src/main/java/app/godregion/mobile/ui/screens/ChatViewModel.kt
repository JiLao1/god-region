package app.godregion.mobile.ui.screens

import androidx.compose.runtime.*
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import app.godregion.mobile.data.model.*
import app.godregion.mobile.data.net.*
import app.godregion.mobile.data.repo.*
import kotlinx.coroutines.*
import java.util.UUID

internal data class PendingMessage(val clientId: String, val text: String, val failed: Boolean = false)

/** Immutable, ordered merge; an old response can never resurrect a recalled message. */
internal fun mergeTimeline(old: List<ChatMessage>, incoming: List<ChatMessage>): List<ChatMessage> {
    val result = old.associateBy { it.id }.toMutableMap()
    incoming.forEach { message ->
        val previous = result[message.id]
        if (previous == null || (!previous.recalled || message.recalled) && message.version >= previous.version)
            result[message.id] = message
    }
    return result.values.sortedBy { it.seq }
}

/** Acknowledged sends must never advance the contiguous history watermark. */
internal class HistoryProgress {
    var through = 0L; private set
    fun acceptHistory(page: List<ChatMessage>) { through = maxOf(through, page.maxOfOrNull { it.seq } ?: 0L) }
    fun reset() { through = 0L }
}

class ChatViewModel : ViewModel() {
    var messages by mutableStateOf<List<ChatMessage>>(emptyList()); private set
    internal var pending by mutableStateOf<List<PendingMessage>>(emptyList()); private set
    var members by mutableStateOf<List<Member>>(emptyList()); private set
    var room by mutableStateOf(ChatRoom()); private set
    var input by mutableStateOf("")
    var error by mutableStateOf(""); private set
    var loading by mutableStateOf(true); private set
    var loadingMore by mutableStateOf(false); private set
    var hasMore by mutableStateOf(false); private set
    private var refreshJob: Job? = null
    private var readJob: Job? = null
    private var refreshAgain = false
    // Only history responses advance this watermark; send acknowledgements can skip unseen messages.
    private val historyProgress = HistoryProgress()
    private var cursor = 0L
    private var requestedRead = 0L
    private var confirmedRead = 0L
    private val tombstones = mutableMapOf<String, Int>()

    private fun applyEvents(events: List<SyncEvent>) {
        events.filter { it.entityType == "chat_message" && it.eventType in setOf("RECALLED", "DELETED") }.forEach {
            tombstones[it.entityId] = maxOf(tombstones[it.entityId] ?: 0, it.entityVersion)
        }
        messages = applyTombstones(messages)
    }

    private fun applyTombstones(values: List<ChatMessage>) = values.map { message ->
        tombstones[message.id]?.let { version ->
            message.copy(recalled = true, text = "", mediaIds = emptyList(), version = maxOf(version, message.version))
        } ?: message
    }

    fun refresh(container: AppContainer) {
        if (refreshJob?.isActive == true) { refreshAgain = true; return }
        refreshJob = viewModelScope.launch {
            do {
                refreshAgain = false
                try {
                    val repo = ChatRepository(container.api)
                    coroutineScope {
                        val roomJob = async { repo.room() }
                        val people = async { AuthRepository(container.api).members().filter { it.isActive } }
                        var nextCursor = cursor
                        if (cursor == 0L) {
                            // Capture a watermark BEFORE history; changes made
                            // while fetching history are replayed next time.
                            val sync = container.api.get("/api/v1/sync?after=0&limit=1", SyncResult.serializer())
                            nextCursor = sync.headCursor
                        } else {
                            try {
                                do {
                                    val sync = container.api.get("/api/v1/sync?after=$nextCursor&limit=100", SyncResult.serializer())
                                    applyEvents(sync.events)
                                    nextCursor = sync.nextCursor
                                } while (sync.hasMore)
                            } catch (e: ApiException) {
                                if (e.status != 410) throw e
                                messages = emptyList()
                                historyProgress.reset()
                                tombstones.clear()
                                cursor = 0
                                nextCursor = 0
                            }
                        }
                        val latestRoom = roomJob.await()
                        if (historyProgress.through == 0L) {
                            val page = repo.history()
                            messages = applyTombstones(mergeTimeline(messages, page.messages))
                            historyProgress.acceptHistory(page.messages)
                            hasMore = page.hasMore
                        } else if (latestRoom.latestSeq > historyProgress.through) {
                            var after = historyProgress.through
                            do {
                                val page = repo.history(afterSeq = after, limit = 100)
                                messages = applyTombstones(mergeTimeline(messages, page.messages))
                                val last = page.messages.lastOrNull()?.seq ?: break
                                if (last <= after) break
                                after = last
                                historyProgress.acceptHistory(page.messages)
                            } while (page.hasMore)
                        }
                        room = latestRoom
                        members = people.await()
                        cursor = nextCursor
                        error = ""
                    }
                } catch (e: CancellationException) { throw e }
                catch (_: Exception) { error = "消息暂未更新，已保留现有内容" }
                finally { loading = false }
            } while (refreshAgain)
        }
    }

    fun loadOlder(container: AppContainer) {
        if (loadingMore || !hasMore) return
        val before = messages.firstOrNull()?.seq ?: return
        loadingMore = true
        viewModelScope.launch {
            try {
                val page = ChatRepository(container.api).history(beforeSeq = before)
                messages = applyTombstones(mergeTimeline(messages, page.messages))
                hasMore = page.hasMore
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { error = "读取历史失败，请重试" }
            finally { loadingMore = false }
        }
    }

    fun send(container: AppContainer, retryId: String? = null) {
        val existing = retryId?.let { id -> pending.firstOrNull { it.clientId == id && it.failed } }
        val draft = if (retryId != null) existing ?: return
            else input.trim().takeIf { it.isNotEmpty() }?.let { PendingMessage(UUID.randomUUID().toString(), it) } ?: return
        pending = pending.filterNot { it.clientId == draft.clientId } + draft.copy(failed = false)
        if (retryId == null) input = ""
        viewModelScope.launch {
            try {
                val result = ChatRepository(container.api).sendText(draft.clientId, draft.text)
                // Acknowledgement supplies the message: do not fetch a complete
                // page just to show the text the server has already returned.
                messages = applyTombstones(mergeTimeline(messages, listOf(result.message)))
                pending = pending.filterNot { it.clientId == draft.clientId }
                error = ""
                refresh(container)
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                pending = pending.map { if (it.clientId == draft.clientId) it.copy(failed = true) else it }
                error = if (e is ApiException) e.message else "发送未确认，可点重试"
            }
        }
    }

    /** Called only for messages actually visible in a foreground chat screen. */
    fun markVisibleRead(container: AppContainer, seq: Long) {
        requestedRead = maxOf(requestedRead, seq)
        if (readJob?.isActive == true || requestedRead <= confirmedRead) return
        readJob = viewModelScope.launch {
            try {
                while (requestedRead > confirmedRead) {
                    val target = requestedRead
                    ChatRepository(container.api).setReadState(target)
                    confirmedRead = target
                }
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { /* retry after next foreground visibility/refresh */ }
        }
    }
}
