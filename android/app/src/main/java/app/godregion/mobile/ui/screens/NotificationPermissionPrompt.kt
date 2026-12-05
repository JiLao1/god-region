package app.godregion.mobile.ui.screens

import android.Manifest
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.platform.LocalContext
import app.godregion.mobile.data.ddl.DdlReminders
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.data.update.ReleaseReminders
import kotlinx.coroutines.launch

/** Explain the shared permission even if a member has never opened the DDL page. */
@Composable
internal fun NotificationPermissionPrompt() {
    val context = LocalContext.current
    val prefs = remember { context.getSharedPreferences("ddl_permission_ui", android.content.Context.MODE_PRIVATE) }
    var visible by rememberSaveable { mutableStateOf(!prefs.getBoolean("prompt_shown", false) && !DdlReminders.notificationsAllowed(context)) }
    val scope = rememberCoroutineScope()
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        scope.launch {
            fetchResult { AppGraph.require().ddl.reconcileReminders() }
            fetchResult { ReleaseReminders.check(context, force = true) }
        }
    }
    fun dismiss() { prefs.edit().putBoolean("prompt_shown", true).apply(); visible = false }
    if (visible) AlertDialog(
        onDismissRequest = { dismiss() },
        title = { Text("开启提醒通知") },
        text = { Text("允许系统通知后，才能收到 DDL 截止提醒和新版本发布提醒。也可以稍后在设置中开启。") },
        confirmButton = { TextButton(onClick = {
            dismiss()
            if (Build.VERSION.SDK_INT >= 33 && androidx.core.content.ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != android.content.pm.PackageManager.PERMISSION_GRANTED && !prefs.getBoolean("asked", false)) {
                prefs.edit().putBoolean("asked", true).apply()
                launcher.launch(Manifest.permission.POST_NOTIFICATIONS)
            } else DdlReminders.openNotificationSettings(context)
        }) { Text("开启通知") } },
        dismissButton = { TextButton(onClick = { dismiss() }) { Text("稍后") } },
    )
}
