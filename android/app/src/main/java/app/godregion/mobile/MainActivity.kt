package app.godregion.mobile

import android.os.Bundle
import androidx.lifecycle.lifecycleScope
import app.godregion.mobile.data.widget.ScheduleWidgetCoordinator
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.flow.asStateFlow
import android.content.Intent
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.data.net.AvatarImageLoader
import app.godregion.mobile.ui.AppRoot
import app.godregion.mobile.ui.theme.GodRegionTheme

class MainActivity : ComponentActivity() {
    private var widgetRefresh: Job? = null

    override fun onStart() {
        super.onStart()
        widgetRefresh = lifecycleScope.launch(Dispatchers.IO) {
            try { ScheduleWidgetCoordinator.refreshOnForeground(applicationContext) }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) { /* Widget recovery must never block opening the app. */ }
        }
    }
    override fun onStop() {
        widgetRefresh?.cancel()
        widgetRefresh = null
        super.onStop()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // The container is created before any screen composes, so every screen
        // can rely on AppGraph.require() being valid.
        AppGraph.init(this)
        handleNotificationIntent(intent)
        // Avatars come from the authenticated media endpoint, so the image
        // loader needs the session before the first picture is drawn.
        AvatarImageLoader.install()
        enableEdgeToEdge()
        setContent {
            GodRegionTheme {
                AppRoot()
            }
        }
    }
    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleNotificationIntent(intent)
    }
    private fun handleNotificationIntent(intent: Intent?) {
        if (intent?.getBooleanExtra("open_schedule", false) == true) {
            ScheduleNavigation.open()
            intent.removeExtra("open_schedule")
        }
        if (intent?.getBooleanExtra("open_updates", false) == true) {
            UpdateNavigation.open()
            intent.removeExtra("open_updates")
        }
        if (intent?.getBooleanExtra("open_ddl", false) == true) {
            val taskId = intent.data?.takeIf { it.scheme == "godregion" && it.host == "ddl" }
                ?.pathSegments?.singleOrNull()?.takeUnless { it == "test" }
            DdlNavigation.open(taskId)
            intent.removeExtra("open_ddl")
        }
    }
}

data class DdlOpenRequest(val taskId: String?, val sequence: Long)

object DdlNavigation {
    private val mutable = kotlinx.coroutines.flow.MutableStateFlow<DdlOpenRequest?>(null)
    val request = mutable.asStateFlow()
    fun open(taskId: String?) {
        mutable.value = DdlOpenRequest(taskId, System.nanoTime())
    }
    fun consume(value: DdlOpenRequest) {
        mutable.compareAndSet(value, null)
    }
}

object UpdateNavigation {
    private val mutable = kotlinx.coroutines.flow.MutableStateFlow(0L)
    val request = mutable.asStateFlow()
    fun open() { mutable.value = System.nanoTime() }
    fun consume(value: Long) { mutable.compareAndSet(value, 0L) }
}

object ScheduleNavigation {
    private val mutable = kotlinx.coroutines.flow.MutableStateFlow(0L)
    val request = mutable.asStateFlow()
    fun open() { mutable.value = System.nanoTime() }
    fun consume(value: Long) { mutable.compareAndSet(value, 0L) }
}
