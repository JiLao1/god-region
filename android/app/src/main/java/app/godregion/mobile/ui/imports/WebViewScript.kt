package app.godregion.mobile.ui.imports

import android.webkit.WebView
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resume

/**
 * Runs a script in the WebView and awaits its result.
 *
 * A suspend wrapper is used rather than a callback so the read flow can be
 * written as ordinary sequential code. The nested-callback version was both
 * harder to follow and easy to get wrong: an early return in an inner callback
 * silently skipped the state update that ends the loading state.
 */
suspend fun WebView.awaitScript(script: String): String =
    suspendCancellableCoroutine { cont ->
        evaluateJavascript(script) { value ->
            if (cont.isActive) cont.resume(unquoteJson(value))
        }
    }
