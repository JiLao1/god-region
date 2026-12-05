package app.godregion.mobile.data.ddl

import android.content.Context
import app.godregion.mobile.data.net.ApiClient
import app.godregion.mobile.data.net.SessionExpiredException
import app.godregion.mobile.data.store.SessionStore
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.jsonObject

/** One serialization point for foreground reads, background sync and completion. */
class DdlRepository(private val context: Context, private val api: ApiClient, private val session: SessionStore) {
    private val mutex = Mutex()
    private val _tasks = MutableStateFlow<List<DdlTask>>(emptyList())
    val tasks = _tasks.asStateFlow()

    suspend fun restore() = withContext(Dispatchers.IO) {
        mutex.withLock {
            val user = session.member()?.id ?: return@withLock
            _tasks.value = DdlReminders.cached(context, user)
            DdlReminders.renderWidget(context)
            // Repair alarms even when the first network read fails after relaunch.
            DdlReminders.rearm(context, user, _tasks.value, force = true)
            DdlReminders.startSync(context)
            app.godregion.mobile.data.update.ReleaseReminders.clearObsolete(context)
        }
    }

    private fun currentUser(): String = session.member()?.id?.takeIf { session.isSignedIn() }
        ?: throw SessionExpiredException()

    private fun accept(user: String, tasks: List<DdlTask>) {
        if (!session.isSignedIn() || session.member()?.id != user) throw SessionExpiredException()
        _tasks.value = tasks
        DdlReminders.replace(context, user, tasks)
    }

    suspend fun refresh(): List<DdlTask> = withContext(Dispatchers.IO) {
        mutex.withLock {
            val user = currentUser()
            val tasks = api.get("/api/v1/ddl", ListSerializer(DdlTask.serializer()))
            accept(user, tasks)
            tasks
        }
    }

    suspend fun publish(draft: DdlDraft): DdlTask = withContext(Dispatchers.IO) {
        mutex.withLock {
            val user = currentUser()
            val task = api.post("/api/v1/ddl", api.json().encodeToString(DdlDraft.serializer(), draft), DdlTask.serializer())
            accept(user, (_tasks.value.filterNot { it.id == task.id } + task).sortedBy { it.dueAt })
            task
        }
    }

    suspend fun edit(original: DdlTask, draft: DdlDraft): DdlTask = withContext(Dispatchers.IO) {
        mutex.withLock {
            val user = currentUser()
            val fields = api.json().encodeToJsonElement(DdlDraft.serializer(), draft).jsonObject
            val body = buildJsonObject {
                fields.forEach { (key, value) -> if (key != "client_id") put(key, value) }
                put("base_version", original.version)
            }
            val task = api.put("/api/v1/ddl/${original.id}", body.toString(), DdlTask.serializer())
            accept(user, (_tasks.value.filterNot { it.id == task.id } + task).sortedBy { it.dueAt })
            task
        }
    }

    suspend fun complete(id: String, completed: Boolean): DdlTask = withContext(Dispatchers.IO) {
        mutex.withLock {
            val user = currentUser()
            val task = api.put("/api/v1/ddl/$id/completion", buildJsonObject { put("completed", completed) }.toString(), DdlTask.serializer())
            accept(user, (_tasks.value.filterNot { it.id == id } + task).sortedBy { it.dueAt })
            task
        }
    }

    suspend fun delete(id: String) = withContext(Dispatchers.IO) {
        mutex.withLock {
            val user = currentUser()
            api.delete("/api/v1/ddl/$id")
            accept(user, _tasks.value.filterNot { it.id == id })
        }
    }

    suspend fun reconcileReminders() = withContext(Dispatchers.IO) {
        mutex.withLock {
            val user = currentUser()
            DdlReminders.rearm(context, user)
        }
    }
}
