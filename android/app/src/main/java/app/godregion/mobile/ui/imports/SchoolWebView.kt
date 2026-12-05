package app.godregion.mobile.ui.imports

import android.annotation.SuppressLint
import android.content.Intent
import android.graphics.Bitmap
import android.net.Uri
import android.net.http.SslError
import android.webkit.CookieManager
import android.webkit.SslErrorHandler
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.viewinterop.AndroidView

import app.godregion.mobile.data.tongji.ExtractionScript
import app.godregion.mobile.data.tongji.SchoolWebPolicy

/**
 * The embedded school browser.
 *
 * Every setting here is a deliberate boundary; the reasoning is recorded next to
 * each one because they are easy to "relax" later without noticing the cost.
 */
@SuppressLint("SetJavaScriptEnabled")
@Composable
fun SchoolWebView(
    initialUrl: String,
    webViewRef: (WebView) -> Unit,
    onPageChanged: (String) -> Unit,
    onProbe: (Boolean) -> Unit,
    modifier: Modifier = Modifier,
) {
    AndroidView(
        modifier = modifier,
        factory = { context ->
            WebView(context).apply {
                settings.apply {
                    // The timetable page renders its content with JavaScript, so
                    // this is required to read anything at all.
                    javaScriptEnabled = true
                    domStorageEnabled = true

                    // Everything below is off because the page does not need it
                    // and each one widens what a compromised page could do.
                    allowFileAccess = false
                    allowContentAccess = false
                    javaScriptCanOpenWindowsAutomatically = false
                    setSupportMultipleWindows(false)
                    // No location, camera or microphone reachable from the page.
                    setGeolocationEnabled(false)
                    mediaPlaybackRequiresUserGesture = true
                    // Never let the page read app-private files via file:// URLs.
                    allowFileAccessFromFileURLs = false
                    allowUniversalAccessFromFileURLs = false
                    // Keep the page's own user agent; some portals branch on it.
                    mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
                    cacheMode = WebSettings.LOAD_NO_CACHE
                    // The school session must not persist beyond the import: the
                    // contract asks for "clear school login data" behaviour.
                    databaseEnabled = false
                    saveFormData = false
                }

                // Third-party cookies are refused; the timetable needs only the
                // school's own first-party session.
                CookieManager.getInstance().setAcceptThirdPartyCookies(this, false)

                webViewClient = object : WebViewClient() {
                    override fun shouldOverrideUrlLoading(
                        view: WebView,
                        request: WebResourceRequest,
                    ): Boolean {
                        val url = request.url.toString()

                        // The login flow redirects to a cleartext address on the
                        // school host. Cleartext is refused outright, so the
                        // server would never get to issue its 301 and the page
                        // would fail before loading. Rewriting the scheme keeps
                        // cleartext off entirely and avoids sending the token in
                        // the clear.
                        SchoolWebPolicy.upgradeToHttps(url)?.let { upgraded ->
                            view.loadUrl(upgraded)
                            return true
                        }

                        // A main-frame navigation otherwise stays in the WebView:
                        // the login flow redirects through several hosts, and
                        // expelling the user to the system browser mid-login
                        // leaves no way back to the import wizard. Only a tapped
                        // link (a sub-frame or a new window) is handed out.
                        if (SchoolWebPolicy.shouldOpenExternally(url, request.isForMainFrame)) {
                            runCatching {
                                view.context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
                            }
                            return true
                        }
                        return false
                    }

                    /**
                     * Certificate errors are never bypassed.
                     *
                     * A MITM on the school network would otherwise be able to
                     * read the session this WebView is carrying.
                     */
                    override fun onReceivedSslError(
                        view: WebView,
                        handler: SslErrorHandler,
                        error: SslError,
                    ) {
                        handler.cancel()
                        onPageChanged("SSL_ERROR:${error.primaryError}")
                    }

                    override fun onPageStarted(view: WebView, url: String, favicon: Bitmap?) {
                        // Reported so the read gate can decide whether to offer the
                        // read action; the load itself is not refused, because an
                        // unexpected host may be a legitimate step of the login
                        // flow and the read action is what withholds the timetable.
                        onPageChanged(url)
                    }

                    override fun onPageFinished(view: WebView, url: String) {
                        onPageChanged(url)
                        // The page is a single-page app: its content can be
                        // swapped without any navigation the client would see, so
                        // identity is re-checked after every load rather than
                        // inferred from the address alone.
                        probeForTimetable(view) { hasStructured -> onProbe(hasStructured) }
                    }
                }

                loadUrl(initialUrl)
                webViewRef(this)
            }
        },
    )
}

/**
 * Asks the page whether it currently holds timetable content.
 *
 * Reports true when either the structured records or the rendered
 * `classTimeTable` grid is present, because the fallback reader works from the
 * grid and a page offering only the grid must still be readable.
 *
 * Read-only and side-effect free: it inspects the page's own structures and
 * returns booleans, so it can run repeatedly without reading any personal
 * information.
 *
 * Exposed as a separate function because the page is a single-page app whose
 * content can change with no navigation event at all, so the caller has to be
 * able to re-check on its own schedule.
 */
internal fun probeForTimetable(view: WebView, onResult: (hasContent: Boolean) -> Unit) {
    runCatching {
        view.evaluateJavascript(ExtractionScript.PROBE_PAGE) { raw ->
            val parsed = runCatching { org.json.JSONObject(unquoteJson(raw)) }.getOrNull()
            val structured = parsed?.optBoolean("hasStructured", false) ?: false
            val grid = parsed?.optBoolean("hasGrid", false) ?: false
            onResult(structured || grid)
        }
    }
}

/** Clears the school session: cookies, storage and cache. */
fun WebView.clearSchoolSession() {
    runCatching {
        CookieManager.getInstance().removeAllCookies(null)
        CookieManager.getInstance().flush()
        clearCache(true)
        clearHistory()
        clearFormData()
    }
}
