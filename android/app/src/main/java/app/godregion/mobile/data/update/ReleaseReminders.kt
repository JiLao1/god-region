package app.godregion.mobile.data.update

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import app.godregion.mobile.data.notifications.NotificationBranding
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import app.godregion.mobile.BuildConfig
import app.godregion.mobile.MainActivity
import app.godregion.mobile.data.net.AppGraph
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext

internal fun shouldAnnounceRelease(release: ReleaseInfo?, installed: Int, announced: Int, sdk: Int): Boolean =
    release != null && release.id.isNotBlank() && release.versionCode > installed &&
        release.versionCode > announced && release.minSdk <= sdk

/** Detect new releases without downloading anything or changing the download state. */
object ReleaseReminders {
    const val CHANNEL = "app_new_release"
    private const val ID = 4003
    private val mutex = Mutex()
    private fun prefs(context: Context) = context.getSharedPreferences("release_reminders", Context.MODE_PRIVATE)

    fun notificationsAllowed(context: Context): Boolean =
        (Build.VERSION.SDK_INT < 33 || ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED) &&
            NotificationManagerCompat.from(context).areNotificationsEnabled() &&
            context.getSystemService(NotificationManager::class.java).getNotificationChannel(CHANNEL)?.importance != NotificationManager.IMPORTANCE_NONE

    @android.annotation.SuppressLint("MissingPermission")
    suspend fun check(context: Context, force: Boolean = false) = withContext(Dispatchers.IO) {
        mutex.withLock {
            val container = AppGraph.require()
            val user = container.session.member()?.id ?: return@withLock
            if (!container.session.isSignedIn()) return@withLock
            clearObsolete(context)
            val p = prefs(context)
            val now = System.currentTimeMillis()
            val elapsed = now - p.getLong("checked/$user", 0)
            if (!force && elapsed >= 0 && elapsed < 15 * 60_000L) return@withLock
            val release = ReleaseCheck(container.api, container.baseUrl, container.session).latest()
            if (!container.session.isSignedIn() || container.session.member()?.id != user) return@withLock
            p.edit().putLong("checked/$user", now).apply()
            if (release == null) { cancelVisible(context); return@withLock }
            if (!shouldAnnounceRelease(release, BuildConfig.VERSION_CODE, p.getInt("announced/$user", 0), Build.VERSION.SDK_INT)) return@withLock
            val manager = context.getSystemService(NotificationManager::class.java)
            manager.createNotificationChannel(NotificationChannel(CHANNEL, "新版本发布", NotificationManager.IMPORTANCE_DEFAULT).apply {
                description = "有可用新版本时提醒，同一版本只提醒一次"
            })
            if (!notificationsAllowed(context)) return@withLock
            val intent = Intent(context, MainActivity::class.java).setAction("app.godregion.OPEN_UPDATES")
                .putExtra("open_updates", true).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            val tap = PendingIntent.getActivity(context, ID, intent, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
            val content = "God Region ${release.versionName} 已发布，点击查看并更新"
            try {
                NotificationManagerCompat.from(context).notify(ID,
                    NotificationBranding.builder(context, CHANNEL)
                        .setContentTitle("发现新版本 ${release.versionName}").setContentText(content)
                        .setStyle(NotificationCompat.BigTextStyle().bigText(content)).setContentIntent(tap)
                        .setAutoCancel(true).setCategory(NotificationCompat.CATEGORY_STATUS).build())
                p.edit().putInt("announced/$user", release.versionCode).putInt("visible_version", release.versionCode).commit()
            } catch (_: SecurityException) { /* Keep it unannounced so a later permission grant can retry. */ }
        }
    }

    fun clearObsolete(context: Context) {
        val version = prefs(context).getInt("visible_version", 0)
        if (version <= BuildConfig.VERSION_CODE) cancelVisible(context)
    }

    fun cancelVisible(context: Context) {
        NotificationManagerCompat.from(context).cancel(ID)
    }
}
