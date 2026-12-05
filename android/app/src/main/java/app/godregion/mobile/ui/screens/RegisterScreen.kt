package app.godregion.mobile.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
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
import app.godregion.mobile.data.net.ApiException
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.data.repo.AuthRepository
import app.godregion.mobile.ui.components.AppCard
import app.godregion.mobile.ui.components.InlineError
import app.godregion.mobile.ui.theme.AppTheme
import app.godregion.mobile.ui.theme.Spacing
import kotlinx.coroutines.launch

/** Minimum password length, mirrored from the server's policy. */
private const val MIN_PASSWORD = 10

@Composable
fun RegisterScreen(
    onRegistered: () -> Unit,
    onBack: () -> Unit,
) {
    val container = remember { AppGraph.require() }
    val auth = remember { AuthRepository(container.api) }
    val scope = rememberCoroutineScope()

    var code by remember { mutableStateOf("") }
    var username by remember { mutableStateOf("") }
    var nickname by remember { mutableStateOf("") }
    var password by remember { mutableStateOf("") }
    var confirm by remember { mutableStateOf("") }
    var error by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }

    // Shared by the button and the keyboard's confirm key, so pressing "done"
    // on the last field actually submits.
    val submit: () -> Unit = {
        when {
            code.isBlank() -> error = "请输入邀请码"
            username.isBlank() -> error = "请输入用户名"
            password.length < MIN_PASSWORD -> error = "密码至少需要 $MIN_PASSWORD 位"
            password != confirm -> error = "两次输入的密码不一致"
            else -> {
                busy = true
                error = ""
                scope.launch {
                    try {
                        val result = auth.register(
                            code.trim(), username.trim(),
                            nickname.ifBlank { username.trim() },
                            password, deviceLabel(),
                        )
                        result.tokens?.let { container.session.save(it) }
                        result.member?.let { container.session.saveMember(it) }
                        busy = false
                        onRegistered()
                    } catch (e: ApiException) {
                        busy = false
                        error = e.message
                    } catch (e: Exception) {
                        busy = false
                        error = "无法连接服务器，请检查网络"
                    }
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
        ) {
            Spacer(Modifier.height(Spacing.lg))
            Text("使用邀请码加入", style = MaterialTheme.typography.headlineMedium)
            Text(
                "向房东索取邀请码，一人一码，用后即失效",
                style = MaterialTheme.typography.bodyMedium,
                color = AppTheme.colors.secondaryText,
            )
            Spacer(Modifier.height(Spacing.lg))

            AppCard {
                Column(verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                    OutlinedTextField(
                        value = code,
                        onValueChange = { code = it.uppercase(); error = "" },
                        label = { Text("邀请码") },
                        placeholder = { Text("XXXX-XXXX-XXXX-XXXX") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Next),
                    )
                    OutlinedTextField(
                        value = username,
                        onValueChange = { username = it; error = "" },
                        label = { Text("用户名") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Next),
                    )
                    OutlinedTextField(
                        value = nickname,
                        onValueChange = { nickname = it; error = "" },
                        label = { Text("昵称") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Next),
                    )
                    OutlinedTextField(
                        value = password,
                        onValueChange = { password = it; error = "" },
                        label = { Text("密码") },
                        supportingText = { Text("至少 $MIN_PASSWORD 位") },
                        singleLine = true,
                        visualTransformation = PasswordVisualTransformation(),
                        modifier = Modifier.fillMaxWidth(),
                        keyboardOptions = KeyboardOptions(
                            keyboardType = KeyboardType.Password,
                            imeAction = ImeAction.Next,
                        ),
                    )
                    OutlinedTextField(
                        value = confirm,
                        onValueChange = { confirm = it; error = "" },
                        label = { Text("确认密码") },
                        singleLine = true,
                        visualTransformation = PasswordVisualTransformation(),
                        modifier = Modifier.fillMaxWidth(),
                        keyboardOptions = KeyboardOptions(
                            keyboardType = KeyboardType.Password,
                            imeAction = ImeAction.Done,
                        ),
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
                            Text("加入")
                        }
                    }
                }
            }

            Spacer(Modifier.height(Spacing.sm))
            TextButton(onClick = onBack, enabled = !busy) { Text("返回登录") }
        }
    }
}
