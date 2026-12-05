package app.godregion.mobile.ui.screens

import androidx.compose.runtime.*
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import app.godregion.mobile.data.model.*
import app.godregion.mobile.data.net.AppContainer
import app.godregion.mobile.data.repo.*
import app.godregion.mobile.ui.components.Fmt
import kotlinx.coroutines.*
import java.time.LocalDate

data class HomeData(
    val date: String = "",
    val members: List<Member> = emptyList(),
    val term: Term? = null,
    val metas: List<ScheduleMeta> = emptyList(),
    val schedule: StoredSchedule? = null,
    val availability: AvailabilityResult? = null,
)

/** Previous content is safe only while its query context still matches. */
internal fun HomeData.inContext(nextTerm: Term?, nextMembers: List<Member>, today: String): HomeData = copy(
    date = today, term = nextTerm, members = nextMembers,
    metas = if (term?.id == nextTerm?.id) metas else emptyList(),
    schedule = if (term?.id == nextTerm?.id) schedule else null,
    availability = if (date == today && term == nextTerm && members.map { it.id } == nextMembers.map { it.id }) availability else null,
)

/** Survives tab switches; independent requests run together, never a serial waterfall. */
class HomeViewModel : ViewModel() {
    var data by mutableStateOf(HomeData()); private set
    var loading by mutableStateOf(false); private set
    var error by mutableStateOf(""); private set
    private var job: Job? = null
    private var refreshAgain = false

    fun refresh(container: AppContainer, force: Boolean = false) {
        if (job?.isActive == true) { if (force) refreshAgain = true; return }
        job = viewModelScope.launch {
            do {
                refreshAgain = false
                loading = true
                error = ""
                // Whether there is anything on screen worth keeping. On a cold start
                // there is not, and claiming the previous result was kept would be a
                // promise the screen visibly does not honour.
                val today = Fmt.today().toString()
                val hadData = data.members.isNotEmpty() || data.schedule != null
                val scheduleRepo = ScheduleRepository(container.api)
                try {
                    supervisorScope {
                        val people = async { fetchResult { AuthRepository(container.api).members().filter { it.isActive } } }
                        val terms = async { fetchResult { scheduleRepo.terms() } }
                        val memberResult = people.await()
                        val members = memberResult.getOrDefault(data.members)
                        val termResult = terms.await()
                        val term = termResult.fold(onSuccess = { list ->
                            selectScheduleTerm(list, container.session.selectedTerm(), LocalDate.parse(today))
                        }, onFailure = { data.term })
                        data = data.inContext(term, members, today)
                        val metas = async { fetchResult { term?.let { scheduleRepo.schedules(it.id) }.orEmpty() } }
                        val schedule = async { fetchResult {
                            val me = container.session.member()
                            if (term != null && me != null) scheduleRepo.schedule(me.id, term.id) else null
                        } }
                        val availability = async { fetchResult {
                            // Include unknown schedules. Silently excluding them falsely
                            // turns a partial group into "everyone is free".
                            if (term != null && members.size >= 2)
                                scheduleRepo.availability(members.map { it.id }, today, term.id)
                            else null
                        } }
                        val metaResult = metas.await()
                        val myResult = schedule.await()
                        val freeResult = availability.await()
                        data = data.copy(
                            metas = metaResult.getOrDefault(data.metas),
                            schedule = myResult.getOrElse { e ->
                                if (e is app.godregion.mobile.data.net.ApiException && e.status == 404) null else data.schedule
                            },
                            availability = freeResult.getOrDefault(data.availability),
                        )
                        if (listOf(memberResult, termResult, metaResult, freeResult).any { it.isFailure } ||
                            (myResult.isFailure && (myResult.exceptionOrNull() as? app.godregion.mobile.data.net.ApiException)?.status != 404))
                            error = if (hadData) "部分内容暂未更新，已保留上次结果"
                            else "内容加载失败，请检查网络后重试"
                    }
                } finally { loading = false }
            } while (refreshAgain)
        }
    }
}

internal suspend fun <T> fetchResult(block: suspend () -> T): Result<T> = try {
    Result.success(block())
} catch (e: CancellationException) { throw e }
catch (e: Exception) { Result.failure(e) }
