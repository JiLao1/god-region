package app.godregion.mobile.ui

import androidx.compose.animation.ExitTransition
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.rememberNavController
import app.godregion.mobile.data.net.AppGraph
import app.godregion.mobile.ui.components.pageEnter
import app.godregion.mobile.ui.screens.LoginScreen
import app.godregion.mobile.ui.screens.RegisterScreen
import app.godregion.mobile.ui.screens.ShellScreen

/**
 * Top-level navigation: sign-in, invite registration, or the signed-in shell.
 *
 * The starting destination is decided from stored tokens, so a returning user
 * lands in the app rather than seeing a login form flash.
 */
@Composable
fun AppRoot() {
    val container = remember { AppGraph.require() }
    val nav = rememberNavController()
    var startRoute by remember { mutableStateOf(if (container.session.isSignedIn()) Routes.SHELL else Routes.LOGIN) }
    // Shown on the login form when the app arrives there on its own, so that
    // being sent back is explained rather than just happening.
    var notice by remember { mutableStateOf("") }

    NavHost(
        navController = nav,
        startDestination = startRoute,
        modifier = Modifier.fillMaxSize().background(MaterialTheme.colorScheme.background).clipToBounds(),
        enterTransition = { pageEnter(forward = targetState.destination.route != Routes.LOGIN) },
        exitTransition = { ExitTransition.None },
        popEnterTransition = { pageEnter(forward = false) },
        popExitTransition = { ExitTransition.None },
    ) {
        composable(Routes.LOGIN) {
            LoginScreen(
                notice = notice,
                onSignedIn = {
                    notice = ""
                    nav.navigate(Routes.SHELL) { popUpTo(Routes.LOGIN) { inclusive = true } }
                },
                onRegister = { nav.navigate(Routes.REGISTER) },
            )
        }
        composable(Routes.REGISTER) {
            RegisterScreen(
                onRegistered = {
                    nav.navigate(Routes.SHELL) {
                        popUpTo(Routes.LOGIN) { inclusive = true }
                    }
                },
                onBack = { nav.popBackStack() },
            )
        }
        composable(Routes.SHELL) {
            // The shell exists only while signed in, so a false here means the
            // session ended while the user was looking at it: a revoked or
            // expired refresh token, or a password change made elsewhere.
            // Leaving is not a choice — every request from here on returns 401.
            val signedIn by container.session.signedIn.collectAsStateWithLifecycle()
            LaunchedEffect(signedIn) {
                if (!signedIn) {
                    notice = "登录状态已失效，请重新登录"
                    nav.navigate(Routes.LOGIN) { popUpTo(Routes.SHELL) { inclusive = true } }
                }
            }
            ShellScreen(onSignedOut = { nav.popBackStack() })
        }
    }
}

object Routes {
    const val LOGIN = "login"
    const val REGISTER = "register"
    const val SHELL = "shell"
}
