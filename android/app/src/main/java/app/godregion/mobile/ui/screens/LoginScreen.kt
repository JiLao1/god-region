package app.godregion.mobile.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import app.godregion.mobile.data.net.ApiException
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.data.repo.AuthRepository
import app.godregion.mobile.ui.components.AppCard
import app.godregion.mobile.ui.components.InlineError
import app.godregion.mobile.ui.theme.AppTheme
import app.godregion.mobile.ui.theme.Spacing
import kotlinx.coroutines.launch

@Composable
fun LoginScreen(
    onSignedIn: () -> Unit,
    onRegister: () -> Unit,
    /** Why the user is looking at this screen, when they did not ask to be. */
    notice: String = "",
) {
    val container = remember { AppGraph.require() }
    val auth = remember { AuthRepository(container.api) }
    val scope = rememberCoroutineScope()

    var username by remember { mutableStateOf("") }
    var password by remember { mutableStateOf("") }
    var error by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }

    // Declared here so both the button and the keyboard's confirm key can use it.
    val submit: () -> Unit = {
        if (username.isBlank() || password.isBlank()) {
            error = "请输入用户名和密码"
        } else if (!busy) {
            busy = true
            error = ""
            scope.launch {
                try {
                    val result = auth.login(username.trim(), password, deviceLabel())
                    result.tokens?.let { container.session.save(it) }
                    result.member?.let { container.session.saveMember(it) }
                    busy = false
                    onSignedIn()
                } catch (e: ApiException) {
                    busy = false
                    // The server returns one message for both a wrong password
                    // and an unknown account; the client adds no distinction.
                    error = e.message
                } catch (e: Exception) {
                    busy = false
                    error = "无法连接服务器，请检查网络"
                }
            }
        }
    }

    Surface(color = MaterialTheme.colorScheme.background, modifier = Modifier.fillMaxSize()) {
        Column(
            modifier = Modifier
                .fillMaxSize()
                .verticalScroll(rememberScrollState())
                .padding(Spacing.page),
            verticalArrangement = Arrangement.Center,
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            AppMark()

            Spacer(Modifier.height(Spacing.sm))
            Text("God Region", style = MaterialTheme.typography.headlineMedium)
            Text(
                "四个人的日常据点",
                style = MaterialTheme.typography.bodyMedium,
                color = AppTheme.colors.secondaryText,
            )

            Spacer(Modifier.height(Spacing.xl))

            AppCard {
                Column(verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                    // Stated above the fields, not as an error: nothing the user
                    // did was wrong, the session simply ended.
                    if (notice.isNotEmpty() && error.isEmpty()) {
                        Text(
                            notice,
                            style = MaterialTheme.typography.bodyMedium,
                            color = AppTheme.colors.secondaryText,
                        )
                    }
                    OutlinedTextField(
                        value = username,
                        onValueChange = { username = it; error = "" },
                        label = { Text("用户名") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Next),
                    )
                    OutlinedTextField(
                        value = password,
                        onValueChange = { password = it; error = "" },
                        label = { Text("密码") },
                        singleLine = true,
                        visualTransformation = PasswordVisualTransformation(),
                        modifier = Modifier.fillMaxWidth(),
                        keyboardOptions = KeyboardOptions(
                            keyboardType = KeyboardType.Password,
                            imeAction = ImeAction.Done,
                        ),
                        // Without this the keyboard's confirm key does nothing.
                        keyboardActions = KeyboardActions(onDone = { submit() }),
                    )
                    InlineError(error)
                    Button(
                        onClick = submit,
                        enabled = !busy,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        if (busy) {
                            CircularProgressIndicator(
                                modifier = Modifier.size(18.dp),
                                strokeWidth = 2.dp,
                                color = MaterialTheme.colorScheme.onPrimary,
                            )
                        } else {
                            Text("登录")
                        }
                    }
                }
            }

            Spacer(Modifier.height(Spacing.md))
            TextButton(onClick = onRegister, enabled = !busy) {
                Text("使用邀请码加入")
            }
        }
    }
}

/** Shared app branding, matching the launcher icon. */
@Composable
fun AppMark(size: androidx.compose.ui.unit.Dp = 64.dp) {
    Surface(
        modifier = Modifier.size(size),
        shape = RoundedCornerShape(size / 4),
        color = androidx.compose.ui.res.colorResource(app.godregion.mobile.R.color.launcher_background),
    ) {
        androidx.compose.foundation.Image(
            painter = androidx.compose.ui.res.painterResource(app.godregion.mobile.R.drawable.app_brand),
            contentDescription = null,
            modifier = Modifier.fillMaxSize(),
        )
    }
}

/** A label identifying this device, used for the session list. */
fun deviceLabel(): String =
    "${android.os.Build.MANUFACTURER} ${android.os.Build.MODEL}".trim().ifEmpty { "Android" }
