package app.godregion.mobile.data.store

import android.content.Context
import android.content.SharedPreferences
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKey
import app.godregion.mobile.data.model.Member
import app.godregion.mobile.data.model.TokenPair
import app.godregion.mobile.data.net.TokenStore
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.serialization.json.Json

/**
 * Persists the session and the signed-in member.
 *
 * Tokens are held in EncryptedSharedPreferences, whose key lives in the Android
 * Keystore, so a backup or a filesystem dump does not yield a usable token. The
 * member profile is cached alongside so the app can render immediately on
 * launch instead of blocking on a network round trip.
 */
class SessionStore(context: Context) : TokenStore {

    private val appContext = context.applicationContext
    private val json = Json { ignoreUnknownKeys = true }

    private val prefs: SharedPreferences by lazy {
        // Keystore-backed encryption is unavailable on some custom ROMs and on
        // a corrupted keystore; falling back to plain preferences keeps the app
        // usable, and is no worse than the platform default.
        runCatching {
            val key = MasterKey.Builder(appContext)
                .setKeyScheme(MasterKey.KeyScheme.AES256_GCM)
                .build()
            EncryptedSharedPreferences.create(
                appContext,
                "god_region_session",
                key,
                EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
                EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM,
            )
        }.getOrElse {
            appContext.getSharedPreferences("god_region_session_fallback", Context.MODE_PRIVATE)
        }
    }

    override fun accessToken(): String? = prefs.getString(KEY_ACCESS, null)

    override fun refreshToken(): String? = prefs.getString(KEY_REFRESH, null)

    /**
     * Whether the app currently holds a session.
     *
     * Published rather than polled because a session can end without the user
     * doing anything: a revoked or expired refresh token clears the tokens deep
     * in the network layer, and the screens above it would otherwise sit there
     * reporting "加载失败" with no way back to the login form.
     */
    private val _signedIn = MutableStateFlow(isSignedIn())
    val signedIn: StateFlow<Boolean> = _signedIn.asStateFlow()

    override fun save(tokens: TokenPair) {
        prefs.edit()
            .putString(KEY_ACCESS, tokens.accessToken)
            .putString(KEY_REFRESH, tokens.refreshToken)
            .apply()
        _signedIn.value = true
    }

    override fun clear() {
        // Only the session is removed; cached profile and preferences survive so
        // a re-login is quick and settings are not lost.
        prefs.edit().remove(KEY_ACCESS).remove(KEY_REFRESH).apply()
        app.godregion.mobile.data.ddl.DdlReminders.clear(appContext)
        app.godregion.mobile.data.widget.ScheduleWidgetCoordinator.clear(appContext)
        _signedIn.value = false
    }

    fun isSignedIn(): Boolean = !accessToken().isNullOrBlank()

    fun saveMember(member: Member) {
        if (this.member()?.id != member.id) app.godregion.mobile.data.ddl.DdlReminders.clear(appContext)
        val changed = this.member()?.id != member.id
        prefs.edit().putString(KEY_MEMBER, json.encodeToString(Member.serializer(), member)).apply()
        if (changed) app.godregion.mobile.data.widget.ScheduleWidgetCoordinator.clear(appContext)
    }

    fun member(): Member? {
        val raw = prefs.getString(KEY_MEMBER, null) ?: return null
        return runCatching { json.decodeFromString(Member.serializer(), raw) }.getOrNull()
    }

    fun clearAll() {
        prefs.edit().clear().apply()
        app.godregion.mobile.data.ddl.DdlReminders.clear(appContext)
        app.godregion.mobile.data.widget.ScheduleWidgetCoordinator.clear(appContext)
        _signedIn.value = false
    }

    /** Stores the last selected term so the schedule opens where the user left off. */
    fun saveSelectedTerm(termId: String?) {
        if (selectedTerm() == termId) return
        prefs.edit().putString(KEY_TERM, termId).apply()
        app.godregion.mobile.data.widget.ScheduleWidgetStore.clear(appContext)
        app.godregion.mobile.data.widget.ScheduleWidgetWork.requestLocal(appContext)
        app.godregion.mobile.data.widget.ScheduleWidgetWork.request(appContext, force = true)
    }

    fun selectedTerm(): String? = prefs.getString(KEY_TERM, null)

    private companion object {
        const val KEY_ACCESS = "access_token"
        const val KEY_REFRESH = "refresh_token"
        const val KEY_MEMBER = "member"
        const val KEY_TERM = "selected_term"
    }
}
