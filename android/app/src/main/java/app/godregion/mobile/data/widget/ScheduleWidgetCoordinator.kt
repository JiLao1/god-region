package app.godregion.mobile.data.widget

import android.content.Context
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.data.net.ApiException
import app.godregion.mobile.data.net.SessionExpiredException
import app.godregion.mobile.data.model.Term
import app.godregion.mobile.data.model.selectScheduleTerm
import app.godregion.mobile.data.model.StoredSchedule
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.coroutines.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import java.time.Instant

internal object ScheduleWidgetCoordinator {
    private val mutex = Mutex()

    fun render(context: Context): WidgetRendered = ScheduleWidgetStore.atomic {
        val session = AppGraph.init(context).session
        val user = session.member()?.id?.takeIf { session.isSignedIn() }
        val content = widgetContent(user?.let { ScheduleWidgetStore.read(context, it) }, user != null, Instant.now())
        ScheduleWidgetViews.publish(context, content)
        WidgetRendered(content.nextUpdate, user != null)
    }

    suspend fun sync(context: Context, force: Boolean) = withContext(Dispatchers.IO) {
        mutex.withLock {
            val container = AppGraph.init(context)
            val session = container.session
            val user = session.member()?.id?.takeIf { session.isSignedIn() } ?: return@withLock
            val epoch = ScheduleWidgetStore.epoch()
            val before = ScheduleWidgetStore.read(context, user)
            val now = System.currentTimeMillis()
            if (!force && before != null && !before.failed && now - before.syncedAt in 0 until 5 * 60_000L) return@withLock
            try {
                val terms = container.api.getFresh("/api/v1/terms", ListSerializer(Term.serializer()))
                val term = selectScheduleTerm(terms, session.selectedTerm(), Instant.now().atZone(widgetZone).toLocalDate())
                val schedule = if (term == null) null else try { container.api.getFresh("/api/v1/schedules/x?owner_id=$user&term_id=${term.id}", StoredSchedule.serializer()) }
                    catch (e: ApiException) { if (e.status == 404) null else throw e }
                require(schedule == null || schedule.meta.ownerId == user && schedule.meta.termId == term?.id)
                ScheduleWidgetStore.save(context, epoch, WidgetSnapshot(user, term, schedule, System.currentTimeMillis())) {
                    session.isSignedIn() && session.member()?.id == user
                }
            } catch (e: SessionExpiredException) { throw e }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                ScheduleWidgetStore.save(context, epoch, (before ?: WidgetSnapshot(user)).copy(failed = true)) {
                    session.isSignedIn() && session.member()?.id == user
                }
                throw e
            }
        }
    }

    /** Recover current cached state and stale schedules while the app is visible.
     * This does not depend on an OEM launcher allowing background jobs to run.
     * sync() already throttles fresh data and serializes all refresh paths.
     */
    suspend fun refreshOnForeground(context: Context) {
        if (ScheduleWidgetViews.ids(context).isEmpty()) return
        val cached = render(context)
        ScheduleWidgetWork.schedule(context, cached)
        if (!cached.signedIn) return
        try { withTimeout(25_000) { sync(context, force = false) } }
        catch (_: TimeoutCancellationException) { /* Keep the existing snapshot. */ }
        catch (e: CancellationException) { throw e }
        catch (_: Exception) { /* sync records offline state; keep the app usable. */ }
        ScheduleWidgetWork.schedule(context, render(context))
    }

    /** Called after tokens/profile are changed. Never consult an old AppGraph here. */
    fun clear(context: Context) = ScheduleWidgetStore.atomic {
        ScheduleWidgetStore.clear(context)
        ScheduleWidgetWork.cancel(context)
        if (ScheduleWidgetViews.ids(context).isNotEmpty()) {
            val content = widgetContent(null, false, Instant.now())
            ScheduleWidgetViews.publish(context, content)
            ScheduleWidgetWork.schedule(context, WidgetRendered(content.nextUpdate, false))
        }
    }
}
