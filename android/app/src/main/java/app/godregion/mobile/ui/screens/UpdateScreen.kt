package app.godregion.mobile.ui.screens

import android.Manifest
import android.content.pm.PackageManager
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import app.godregion.mobile.ui.components.ShortMotionMillis
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowBack
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import app.godregion.mobile.BuildConfig
import app.godregion.mobile.data.media.AvatarImage
import app.godregion.mobile.data.model.Member
import app.godregion.mobile.data.net.ApiException
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.data.repo.AuthRepository
import app.godregion.mobile.data.repo.MediaRepository
import app.godregion.mobile.data.update.UpdateManager
import app.godregion.mobile.data.update.UpdateState
import app.godregion.mobile.ui.components.AppCard
import app.godregion.mobile.ui.components.Fmt
import app.godregion.mobile.ui.components.MemberAvatar
import app.godregion.mobile.ui.components.SectionTitle
import app.godregion.mobile.ui.theme.AppTheme
import app.godregion.mobile.ui.theme.Spacing
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * Settings and the app update flow.
 *
 * The state shown here belongs to [UpdateManager], not to this composable, so
 * leaving the screen and coming back reports what is actually happening: a
 * running download is still running, a paused one can be continued, and a
 * finished one is ready to install without being fetched again.
 */
@Composable
fun UpdateScreen(onBack: () -> Unit) {
    val context = LocalContext.current
    val manager = remember { UpdateManager.get(context) }
    val state by manager.state.collectAsStateWithLifecycle()
    val lastChecked by manager.lastCheckedAt.collectAsStateWithLifecycle()

    // A background download is only useful if its completion is announced, and
    // on Android 13+ that needs the notification permission. It is requested
    // here rather than at launch so the ask arrives with the reason for it.
    val permissionLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission(),
    ) { /* Declined is fine: the download proceeds, only the notice is lost. */ }

    /** Starts a download, asking for the notification permission first. */
    fun startDownload(restart: Boolean) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            val granted = ContextCompat.checkSelfPermission(
                context, Manifest.permission.POST_NOTIFICATIONS,
            ) == PackageManager.PERMISSION_GRANTED
            if (!granted) permissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
        manager.download(restart)
    }

    // Opening the screen reports the real situation: a running download stays
    // running, a paused one stays resumable, and a finished one is ready to
    // install. The server is only consulted when nothing is known yet.
    LaunchedEffect(Unit) { manager.onScreenOpened() }

    Surface(color = MaterialTheme.colorScheme.background, modifier = Modifier.fillMaxSize()) {
        Column(
            Modifier.fillMaxSize()
                .windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Top + WindowInsetsSides.Horizontal))
                .imePadding()
                .verticalScroll(rememberScrollState())
                .windowInsetsPadding(WindowInsets.navigationBars.only(WindowInsetsSides.Bottom)),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth().padding(horizontal = Spacing.page, vertical = Spacing.md),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                IconButton(onClick = onBack) {
                    Icon(Icons.Filled.ArrowBack, contentDescription = "返回")
                }
                Column {
                    Text("设置", style = MaterialTheme.typography.headlineMedium)
                    Text(
                        "当前版本 ${BuildConfig.VERSION_NAME}（${BuildConfig.VERSION_CODE}）",
                        style = MaterialTheme.typography.bodyMedium,
                        color = AppTheme.colors.secondaryText,
                    )
                }
            }

            Column(
                modifier = Modifier.fillMaxWidth().padding(horizontal = Spacing.page),
                verticalArrangement = Arrangement.spacedBy(Spacing.md),
            ) {
                AppCard {
                    Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                        SectionTitle("通知与后台提醒")
                        NotificationReminderSettings()
                    }
                }
                AppCard {
                    Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                        SectionTitle("应用更新")
                        when (val s = state) {
                            is UpdateState.Checking -> Text(
                                "正在检查…",
                                style = MaterialTheme.typography.bodyMedium,
                                color = AppTheme.colors.secondaryText,
                            )

                            is UpdateState.UpToDate -> {
                                Text("已是最新版本", style = MaterialTheme.typography.bodyLarge)
                                if (lastChecked.isNotEmpty()) {
                                    Text(
                                        "上次检查：${Fmt.isoTime(lastChecked)}",
                                        style = MaterialTheme.typography.labelSmall,
                                        color = AppTheme.colors.secondaryText,
                                    )
                                }
                                OutlinedButton(onClick = { manager.check() }) { Text("重新检查") }
                            }

                            is UpdateState.Available -> {
                                Text(
                                    "发现新版本 ${s.release.versionName}",
                                    style = MaterialTheme.typography.titleMedium,
                                )
                                Text(
                                    "大小 ${s.release.sizeLabel}",
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = AppTheme.colors.secondaryText,
                                )
                                if (s.release.notes.isNotBlank()) {
                                    Text(s.release.notes, style = MaterialTheme.typography.bodyMedium)
                                }
                                if (s.resumable) {
                                    // Being explicit about this is the point of
                                    // keeping the partial file: the user should
                                    // know that the earlier download was not
                                    // wasted.
                                    Text(
                                        "上次已下载 ${mb(s.received)}，可继续",
                                        style = MaterialTheme.typography.bodyMedium,
                                        color = AppTheme.colors.secondaryText,
                                    )
                                }
                                Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                                    Button(onClick = { startDownload(restart = false) }) {
                                        Text(if (s.resumable) "继续下载" else "下载更新")
                                    }
                                    if (s.resumable) {
                                        OutlinedButton(onClick = { startDownload(restart = true) }) {
                                            Text("重新下载")
                                        }
                                    } else {
                                        OutlinedButton(onClick = { manager.check() }) { Text("稍后") }
                                    }
                                }
                            }

                            is UpdateState.Downloading -> {
                                Text(
                                    if (s.resumed) "正在继续下载… ${s.percent}%"
                                    else "正在下载… ${s.percent}%",
                                    style = MaterialTheme.typography.bodyLarge,
                                )
                                val progress by animateFloatAsState(
                                    s.fraction,
                                    animationSpec = tween(ShortMotionMillis, easing = LinearEasing),
                                    label = "download progress",
                                )
                                LinearProgressIndicator(
                                    progress = { progress },
                                    modifier = Modifier.fillMaxWidth(),
                                )
                                Text(
                                    "${mb(s.received)} / ${mb(s.total)}",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = AppTheme.colors.secondaryText,
                                )
                                Text(
                                    // Sets the expectation that leaving is safe.
                                    "可以离开这个页面，下载会继续，完成后会通知你。",
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = AppTheme.colors.secondaryText,
                                )
                                OutlinedButton(onClick = { manager.pause() }) { Text("暂停") }
                            }

                            is UpdateState.Interrupted -> {
                                Text("下载已暂停", style = MaterialTheme.typography.titleMedium)
                                Text(
                                    "已下载 ${mb(s.received)}，进度已保留",
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = AppTheme.colors.secondaryText,
                                )
                                if (s.message.isNotBlank() && !s.message.startsWith("已暂停")) {
                                    Text(
                                        s.message,
                                        style = MaterialTheme.typography.bodyMedium,
                                        color = AppTheme.colors.secondaryText,
                                    )
                                }
                                Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                                    Button(onClick = { startDownload(restart = false) }) { Text("继续下载") }
                                    OutlinedButton(onClick = { startDownload(restart = true) }) {
                                        Text("重新下载")
                                    }
                                }
                            }

                            is UpdateState.ReadyToInstall -> {
                                Text("下载完成，可以安装", style = MaterialTheme.typography.titleMedium)
                                if (s.certSha256.isNotEmpty()) {
                                    Text(
                                        // Shown so the user can eyeball that the
                                        // build carries the expected signature.
                                        "签名证书：${s.certSha256.take(16)}…",
                                        style = MaterialTheme.typography.labelSmall,
                                        color = AppTheme.colors.secondaryText,
                                    )
                                }
                                Text(
                                    "系统会弹出安装确认，取消不影响继续使用当前版本。",
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = AppTheme.colors.secondaryText,
                                )
                                Button(onClick = { manager.install(s.file) }) { Text("安装更新") }
                            }

                            is UpdateState.NeedsPermission -> {
                                Text("需要先在系统设置中允许安装", style = MaterialTheme.typography.titleMedium)
                                Text(
                                    "Android 不允许应用静默安装。请在本机设置中允许“来自此来源的应用”，" +
                                        "然后返回这里继续。安装包已下载完成，无需重新下载。",
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = AppTheme.colors.secondaryText,
                                )
                                Button(onClick = { manager.openInstallPermissionSettings() }) {
                                    Text("打开设置")
                                }
                                OutlinedButton(onClick = {
                                    // Re-read rather than assume: the user may or
                                    // may not have granted it while away.
                                    manager.onScreenOpened()
                                }) { Text("我已允许，继续") }
                            }

                            is UpdateState.Failed -> {
                                Text(
                                    "更新失败",
                                    style = MaterialTheme.typography.titleMedium,
                                    color = MaterialTheme.colorScheme.error,
                                )
                                Text(s.message, style = MaterialTheme.typography.bodyMedium)
                                OutlinedButton(onClick = { manager.check() }) { Text("重试") }
                            }

                            else -> {
                                OutlinedButton(onClick = { manager.check() }) { Text("检查更新") }
                            }
                        }
                    }
                }

                AppCard {
                    AvatarCard()
                }

                AppCard {
                    Column(verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                        SectionTitle("关于")
                        Text("God Region", style = MaterialTheme.typography.bodyLarge)
                        Text(
                            "给606用的一个方便的工具",
                            style = MaterialTheme.typography.bodyMedium,
                            color = AppTheme.colors.secondaryText,
                        )
                    }
                }
                Spacer(Modifier.height(Spacing.xl))
            }
        }
    }
}

private fun mb(bytes: Long): String =
    if (bytes >= 1 shl 20) "%.1f MB".format(bytes / 1048576.0) else "${bytes / 1024} KB"

/**
 * The avatar row in settings: shows the current picture and replaces it.
 *
 * The picture is treated as an upload like any other, so it has to be shrunk to
 * the avatar limit before it is sent — the reservation is refused with a 413 if
 * it is too large, and a phone camera picture is always too large. The picker is
 * the system photo picker, which means no storage permission is needed and the
 * app only ever sees the one image the user chose.
 */
@Composable
private fun AvatarCard() {
    val context = LocalContext.current
    val container = remember { AppGraph.require() }
    val scope = rememberCoroutineScope()
    var member by remember { mutableStateOf(container.session.member()) }
    var busy by remember { mutableStateOf(false) }
    var status by remember { mutableStateOf("") }
    var failed by remember { mutableStateOf(false) }

    fun apply(block: suspend () -> Member) {
        scope.launch {
            busy = true
            failed = false
            status = ""
            try {
                val updated = withContext(Dispatchers.IO) { block() }
                member = updated
                container.session.saveMember(updated)
                // The home screen names the members; refreshing pulls the new
                // picture into every avatar at once.
                runCatching { container.api.invalidateReads() }
                status = "已更新"
            } catch (e: Exception) {
                failed = true
                status = (e as? ApiException)?.message ?: "上传失败，请重试"
            } finally {
                busy = false
            }
        }
    }

    val picker = rememberLauncherForActivityResult(
        ActivityResultContracts.PickVisualMedia(),
    ) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        apply {
            val bytes = AvatarImage.encode(context.contentResolver, uri)
                ?: throw ApiException(0, "UNREADABLE", "这张图片读不出来，换一张试试")
            if (bytes.size > AvatarImage.MAX_BYTES) {
                // Should not happen — the encoder steps down until it fits — but
                // sending it anyway would fail with a less useful message.
                throw ApiException(0, "TOO_LARGE", "图片太大，请换一张小于 1 MB 的")
            }
            val media = MediaRepository(container.api).requestUpload(
                purpose = "AVATAR", name = "avatar.jpg", mime = "image/jpeg", size = bytes.size.toLong(),
            )
            val uploaded = MediaRepository(container.api).upload(media, bytes)
            AuthRepository(container.api).setAvatar(uploaded.mediaId)
        }
    }

    Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
        SectionTitle("我的头像")
        Row(verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Spacing.md)) {
            MemberAvatar(
                name = member?.displayName ?: "我",
                seed = member?.id ?: "me",
                size = 64.dp,
                avatarMediaId = member?.avatarMediaId.orEmpty(),
            )
            Column(verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    Button(
                        onClick = {
                            picker.launch(
                                PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly),
                            )
                        },
                        enabled = !busy,
                    ) { Text(if (member?.avatarMediaId.isNullOrEmpty()) "选择图片" else "更换图片") }
                    if (!member?.avatarMediaId.isNullOrEmpty()) {
                        OutlinedButton(
                            onClick = { apply { AuthRepository(container.api).clearAvatar() } },
                            enabled = !busy,
                        ) { Text("移除") }
                    }
                }
                Text(
                    if (busy) "正在上传…" else status.ifEmpty { "支持 PNG、JPG，不超过 1 MB" },
                    style = MaterialTheme.typography.labelSmall,
                    color = when {
                        failed -> MaterialTheme.colorScheme.error
                        else -> AppTheme.colors.secondaryText
                    },
                )
            }
        }
    }
}
