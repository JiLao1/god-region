package app.godregion.mobile.data.tongji

/**
 * Navigation and content policy for the embedded school browser.
 *
 * The WebView session is the most exposed part of the app: it holds a live
 * school login while loading pages this app does not control. These rules keep
 * that exposure bounded, and every one of them is enforced in code that can be
 * unit-tested rather than by convention.
 */
object SchoolWebPolicy {

    /**
     * Hosts the WebView may load.
     *
     * Each entry was observed in the real login flow rather than guessed.
     *
     *  - `1.tongji.edu.cn` — the teaching system itself and the verified
     *    timetable entry point.
     *  - `iam.tongji.edu.cn` — the unified identity provider the login page
     *    redirects to (`/idp/authcenter/ActionAuthChain`). Without it the app
     *    would hand the login page to the system browser and the user would
     *    never come back to the import flow, which is exactly what the first
     *    device test showed.
     *
     * Adding a host is a deliberate act: it widens what the authenticated
     * WebView may reach, so each one has to be seen in the flow first.
     */
    val ALLOWED_HOSTS = setOf(
        "1.tongji.edu.cn",
        "iam.tongji.edu.cn",
    )

    /**
     * Paths that count as the timetable page.
     *
     * Note that the parent domain `tongji.edu.cn` is deliberately absent from
     * the allowlist: admitting the whole institution would let any subdomain
     * load inside a session-carrying WebView, which is wider than what was
     * actually verified.
     */
    private val TIMETABLE_PATHS = listOf("/GraduateStudentTimeTable")

    /** Login and SSO paths are permitted to navigate but never read. */
    private val AUTH_PATH_HINTS = listOf("login", "sso", "cas", "auth")

    /**
     * Reports whether a URL may be loaded at all.
     *
     * Only https is accepted: the school entry point redirects to it, and a
     * plaintext page inside a session-carrying WebView would be readable by
     * anything on the network path.
     */
    fun isAllowedUrl(url: String?): Boolean {
        if (url.isNullOrBlank()) return false
        val lower = url.trim().lowercase()
        if (!lower.startsWith("https://")) return false

        val host = hostOf(lower) ?: return false
        // Exact match only. A suffix rule would let any subdomain under an
        // allowed name load inside the session-carrying WebView, which is wider
        // than the hosts actually observed. A subdomain that turns out to be
        // needed gets added here on its own merits.
        return ALLOWED_HOSTS.contains(host)
    }

    /**
     * Reports whether the read action may be offered on this URL.
     *
     * Reading is restricted to the timetable path so an unrelated page inside
     * the same origin cannot be scanned for course-shaped data.
     */
    fun isReadableUrl(url: String?): Boolean {
        if (!isAllowedUrl(url)) return false
        val lower = url!!.trim().lowercase()
        val path = lower.removePrefix("https://").substringAfter('/', "")
        return TIMETABLE_PATHS.any { lower.contains(it.lowercase()) } ||
            path.isEmpty() // the entry point itself, before any redirect
    }

    /**
     * The decision the read button and the read action both use.
     *
     * Content outranks the URL, because the teaching system is a single-page
     * application: choosing 个人课表 in its menu swaps the displayed content
     * without changing the path. A URL-only gate therefore stayed shut while a
     * fully rendered timetable sat in the WebView — the device report of
     * "页面已经打开了，软件没有识别到".
     *
     * Both content signals count. The structured records are the better source,
     * but the rendered `classTimeTable` grid is what the fallback reader exists
     * for, so a page offering only the grid must be readable too — otherwise
     * the fallback is unreachable by definition.
     *
     * Both signals still require an allowlisted host, so this does not widen
     * which origins the session-carrying WebView may be read from. The signals
     * are evidence rather than guesses: each one is the school's own timetable
     * structure, not a shape that an unrelated page would happen to have.
     */
    fun canRead(url: String?, hasTimetableContent: Boolean): Boolean {
        if (!isAllowedUrl(url)) return false
        return hasTimetableContent || isReadableUrl(url)
    }

    /**
     * The host and path of a URL, for showing the user which page is loaded.
     *
     * Query and fragment are dropped deliberately: the login callback carries a
     * single-use token in its query string, and displaying it would put a
     * credential on screen and into any screenshot the user shares.
     */
    fun displayPath(url: String?): String {
        if (url.isNullOrBlank()) return ""
        val trimmed = url.trim()
        val host = hostOf(trimmed) ?: return ""
        val afterAuthority = trimmed.substringAfter("://", "").substringBefore('?').substringBefore('#')
        val path = afterAuthority.substringAfter('/', "")
        return if (path.isEmpty()) host else "$host/$path"
    }

    /** Reports whether a URL looks like an authentication step. */
    fun isAuthUrl(url: String?): Boolean {
        if (url.isNullOrBlank()) return false
        val lower = url.lowercase()
        return AUTH_PATH_HINTS.any { lower.contains(it) }
    }

    /**
     * Rewrites a cleartext school URL to its https form.
     *
     * The SSO flow redirects to `http://1.tongji.edu.cn/ssologin?token=...`.
     * With cleartext disabled the WebView refuses before the request is even
     * sent, so the server never gets to issue its 301 and the page appears
     * broken (`ERR_CLEARTEXT_NOT_PERMITTED`) — which is exactly what the device
     * test showed.
     *
     * Rewriting the scheme is better than permitting cleartext for that host:
     * the same path serves https (verified), so the page loads, no plaintext
     * request is made at all, and the single-use token in the query string is
     * never exposed to the network path.
     *
     * Returns null when no rewrite applies, so the caller can fall through to
     * its normal handling.
     */
    fun upgradeToHttps(url: String?): String? {
        if (url.isNullOrBlank()) return null
        val trimmed = url.trim()
        if (!trimmed.startsWith("http://", ignoreCase = true)) return null

        // Only a host that is already trusted is upgraded: anything else keeps
        // its original scheme and stays subject to the normal rules.
        val https = "https://" + trimmed.substring("http://".length)
        return if (isAllowedUrl(https)) https else null
    }

    /**
     * Reports whether a URL is cleartext.
     *
     * Used to explain the situation when a cleartext address is encountered on a
     * host that cannot be upgraded.
     */
    fun isCleartext(url: String?): Boolean =
        !url.isNullOrBlank() && url.trim().startsWith("http://", ignoreCase = true)

    /**
     * Extracts the host from a URL without depending on a parser that may
     * normalise differently from the WebView.
     */
    fun hostOf(url: String): String? {
        val withoutScheme = url.substringAfter("://", missingDelimiterValue = "")
        if (withoutScheme.isEmpty()) return null
        val authority = withoutScheme.substringBefore('/').substringBefore('?').substringBefore('#')
        // Drop any userinfo, then the port. A URL like "https://evil.com@1.tongji.edu.cn/"
        // must resolve to the host actually connected to, not the decoy prefix.
        val afterAt = authority.substringAfterLast('@')
        val host = afterAt.substringBefore(':').trim()
        return host.ifEmpty { null }
    }

    /**
     * Reports whether a navigation should be handed to the system browser.
     *
     * Only links the user actively taps leave the app. A main-frame navigation
     * must not be expelled, because the login flow itself performs several:
     * the identity provider redirects to
     * `1.tongji.edu.cn/api/ssoservice/system/loginIn`, whose recorded callback
     * carries a webvpn address as a parameter. Sending that to the system
     * browser threw the user out of the app mid-login with no way back — which
     * is exactly what happened on the first real device test.
     *
     * `isMainFrame` therefore decides: the main frame stays inside the WebView
     * so a redirect chain cannot eject the user, while a tapped sub-frame or
     * new-window link goes to the browser where it belongs.
     */
    fun shouldOpenExternally(url: String?, isMainFrame: Boolean): Boolean {
        if (isMainFrame) return false
        return !isAllowedUrl(url)
    }
}
