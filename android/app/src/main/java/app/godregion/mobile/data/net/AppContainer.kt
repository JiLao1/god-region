package app.godregion.mobile.data.net

import android.content.Context
import app.godregion.mobile.BuildConfig
import app.godregion.mobile.data.store.SessionStore

/**
 * Manual dependency container.
 *
 * A four-person app does not need a DI framework: this keeps the object graph
 * explicit and the build simple, and each dependency is a singleton for the
 * process lifetime.
 */
class AppContainer(context: Context) {
    val session: SessionStore = SessionStore(context)

    val api: ApiClient = ApiClient(BuildConfig.API_BASE, session)

    val ddl = app.godregion.mobile.data.ddl.DdlRepository(context.applicationContext, api, session)

    val socket: SocketClient = SocketClient(BuildConfig.API_BASE, session, api.httpClient()) { rejected -> api.refreshSession(rejected) }

    /** Base address, exposed for building media URLs in the UI. */
    val baseUrl: String = BuildConfig.API_BASE
}

/** Process-wide container, created lazily on first use. */
object AppGraph {
    @Volatile
    private var container: AppContainer? = null

    fun init(context: Context): AppContainer =
        container ?: synchronized(this) {
            container ?: AppContainer(context.applicationContext).also { container = it }
        }

    fun require(): AppContainer = container
        ?: error("AppGraph.init() must be called before use")
}
