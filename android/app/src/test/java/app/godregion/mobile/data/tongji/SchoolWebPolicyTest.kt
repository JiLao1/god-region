package app.godregion.mobile.data.tongji

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * The WebView holds a live school session while loading pages this app does not
 * control, so the navigation rules are security-relevant and are tested directly.
 */
class SchoolWebPolicyTest {

    @Test
    fun `accepts the verified entry point`() {
        assertTrue(SchoolWebPolicy.isAllowedUrl("https://1.tongji.edu.cn/GraduateStudentTimeTable"))
        assertTrue(SchoolWebPolicy.isAllowedUrl("https://1.tongji.edu.cn/"))
        assertTrue(SchoolWebPolicy.isAllowedUrl("https://1.tongji.edu.cn/anything?x=1#frag"))
    }

    @Test
    fun `accepts the observed identity provider`() {
        // iam.tongji.edu.cn is where the login page actually redirects; it was
        // seen in the real flow, so it is allowlisted explicitly.
        assertTrue(
            SchoolWebPolicy.isAllowedUrl(
                "https://iam.tongji.edu.cn/idp/authcenter/ActionAuthChain?entityId=SYS20230001",
            ),
        )
    }

    @Test
    fun `rejects unverified subdomains and the bare institution domain`() {
        // Allowing the parent domain would admit every subdomain, verified or
        // not, which is wider than the flow requires.
        assertFalse(SchoolWebPolicy.isAllowedUrl("https://www.tongji.edu.cn/"))
        assertFalse(SchoolWebPolicy.isAllowedUrl("https://mail.tongji.edu.cn/"))
        assertFalse(SchoolWebPolicy.isAllowedUrl("https://some.new.service.tongji.edu.cn/"))
        assertFalse(SchoolWebPolicy.isAllowedUrl("https://sso.1.tongji.edu.cn/login"))
    }

    @Test
    fun `rejects plaintext http`() {
        // A session-carrying page over http is readable by anything on the path.
        assertFalse(SchoolWebPolicy.isAllowedUrl("http://1.tongji.edu.cn/GraduateStudentTimeTable"))
    }

    @Test
    fun `rejects other hosts`() {
        assertFalse(SchoolWebPolicy.isAllowedUrl("https://evil.example.com/"))
        assertFalse(SchoolWebPolicy.isAllowedUrl("https://tongji.edu.cn.evil.com/"))
        assertFalse(SchoolWebPolicy.isAllowedUrl("https://not1.tongji.edu.cn.evil.com/"))
    }

    /**
     * A decoy host in the userinfo section is a classic allowlist bypass: the
     * connection actually goes to the host after the "@".
     */
    @Test
    fun `rejects a userinfo decoy`() {
        assertFalse(SchoolWebPolicy.isAllowedUrl("https://1.tongji.edu.cn@evil.example.com/"))
        assertTrue(SchoolWebPolicy.isAllowedUrl("https://user@1.tongji.edu.cn/"))
    }

    @Test
    fun `rejects blank and malformed urls`() {
        assertFalse(SchoolWebPolicy.isAllowedUrl(null))
        assertFalse(SchoolWebPolicy.isAllowedUrl(""))
        assertFalse(SchoolWebPolicy.isAllowedUrl("   "))
        assertFalse(SchoolWebPolicy.isAllowedUrl("javascript:alert(1)"))
        assertFalse(SchoolWebPolicy.isAllowedUrl("file:///etc/passwd"))
        assertFalse(SchoolWebPolicy.isAllowedUrl("data:text/html,<script>"))
    }

    @Test
    fun `host parsing ignores port and userinfo`() {
        assertEquals("1.tongji.edu.cn", SchoolWebPolicy.hostOf("https://1.tongji.edu.cn:8443/x"))
        assertEquals("1.tongji.edu.cn", SchoolWebPolicy.hostOf("https://user:pass@1.tongji.edu.cn/x"))
        assertEquals("evil.example.com", SchoolWebPolicy.hostOf("https://1.tongji.edu.cn@evil.example.com/x"))
        assertNull(SchoolWebPolicy.hostOf("not-a-url"))
    }

    @Test
    fun `is case insensitive`() {
        assertTrue(SchoolWebPolicy.isAllowedUrl("HTTPS://1.TONGJI.EDU.CN/GraduateStudentTimeTable"))
    }

    @Test
    fun `reading is limited to the timetable page`() {
        assertTrue(SchoolWebPolicy.isReadableUrl("https://1.tongji.edu.cn/GraduateStudentTimeTable"))
        // Another page in the same origin must not be scanned for course data.
        assertFalse(SchoolWebPolicy.isReadableUrl("https://1.tongji.edu.cn/SomeOtherPage"))
        assertFalse(SchoolWebPolicy.isReadableUrl("https://1.tongji.edu.cn/GradeQuery"))
    }

    @Test
    fun `reading is refused on a disallowed host even at the right path`() {
        assertFalse(SchoolWebPolicy.isReadableUrl("https://evil.example.com/GraduateStudentTimeTable"))
    }

    /**
     * The device report: the timetable was plainly on screen, but the app said
     * it had not been recognised and kept the read button disabled.
     *
     * The cause is that the teaching system is a single-page app — choosing
     * 个人课表 in its menu swaps the content without changing the URL — so a
     * gate that only looked at the address stayed shut in front of a rendered
     * timetable.
     */
    @Test
    fun `a timetable served from another path is still read`() {
        val spaUrl = "https://1.tongji.edu.cn/index"
        // The address alone would refuse it...
        assertFalse(SchoolWebPolicy.isReadableUrl(spaUrl))
        // ...but the page's own structured records are evidence of what it is.
        assertTrue(SchoolWebPolicy.canRead(spaUrl, hasTimetableContent = true))
    }

    /**
     * The reported page showed the grid, not the structured records. Requiring
     * structured data would have made the grid fallback unreachable by
     * definition — the reader exists precisely for pages that offer only the
     * rendered table.
     */
    @Test
    fun `a page offering only the rendered grid is readable`() {
        val spaUrl = "https://1.tongji.edu.cn/index"
        assertFalse(SchoolWebPolicy.isReadableUrl(spaUrl))
        assertTrue(SchoolWebPolicy.canRead(spaUrl, hasTimetableContent = true))
    }

    @Test
    fun `the verified entry point still reads without content evidence`() {
        assertTrue(
            SchoolWebPolicy.canRead("https://1.tongji.edu.cn/GraduateStudentTimeTable", false),
        )
    }

    /**
     * Content evidence must not become a way to read a page that was never
     * trusted. An unrelated origin claiming to hold timetable data is still
     * refused, because the host rule is checked first.
     */
    @Test
    fun `content evidence never admits an untrusted host`() {
        assertFalse(SchoolWebPolicy.canRead("https://evil.example.com/index", true))
        assertFalse(SchoolWebPolicy.canRead("http://1.tongji.edu.cn/index", true))
        assertFalse(SchoolWebPolicy.canRead(null, true))
        assertFalse(SchoolWebPolicy.canRead("", true))
    }

    /**
     * Outside the timetable there must be no content-based access at all: an
     * unrelated page in the same origin is not scanned for course-shaped data.
     */
    @Test
    fun `an unrelated same-origin page is still refused without evidence`() {
        assertFalse(SchoolWebPolicy.canRead("https://1.tongji.edu.cn/GradeQuery", false))
        assertFalse(SchoolWebPolicy.canRead("https://1.tongji.edu.cn/SomeOtherPage", false))
    }

    @Test
    fun `display path drops the query so a token is never shown`() {
        // The login callback carries a single-use token in its query string;
        // showing it would put a credential on screen and into any screenshot.
        assertEquals(
            "1.tongji.edu.cn/api/ssoservice/system/loginIn",
            SchoolWebPolicy.displayPath(
                "https://1.tongji.edu.cn/api/ssoservice/system/loginIn?token=secret123#x",
            ),
        )
        assertEquals("1.tongji.edu.cn", SchoolWebPolicy.displayPath("https://1.tongji.edu.cn/"))
        assertEquals("", SchoolWebPolicy.displayPath(null))
    }

    @Test
    fun `recognises authentication urls`() {
        assertTrue(SchoolWebPolicy.isAuthUrl("https://1.tongji.edu.cn/login"))
        assertTrue(SchoolWebPolicy.isAuthUrl("https://sso.1.tongji.edu.cn/cas/login"))
        assertFalse(SchoolWebPolicy.isAuthUrl("https://1.tongji.edu.cn/GraduateStudentTimeTable"))
    }

    @Test
    fun `tapped off-allowlist links leave the app`() {
        // The school's own outbound links stay usable without widening the
        // authenticated WebView's reach.
        assertTrue(SchoolWebPolicy.shouldOpenExternally("https://www.tongji.edu.cn/", isMainFrame = false))
        assertTrue(SchoolWebPolicy.shouldOpenExternally("mailto:someone@tongji.edu.cn", isMainFrame = false))
        assertFalse(
            SchoolWebPolicy.shouldOpenExternally(
                "https://iam.tongji.edu.cn/idp/authcenter", isMainFrame = false,
            ),
        )
        assertFalse(
            SchoolWebPolicy.shouldOpenExternally(
                "https://1.tongji.edu.cn/GraduateStudentTimeTable", isMainFrame = false,
            ),
        )
    }

    /**
     * The regression that broke the first real device test: the login flow
     * redirects the main frame, and expelling it sent the user to the system
     * browser mid-login with no way back to the import wizard.
     */
    @Test
    fun `main-frame navigation is never expelled from the app`() {
        // The exact SSO callback the identity provider redirects to, including
        // the webvpn address carried as a parameter.
        assertFalse(
            SchoolWebPolicy.shouldOpenExternally(
                "https://1.tongji.edu.cn/api/ssoservice/system/loginIn;" +
                    "https://1-443.webvpn.tongji.edu.cn/",
                isMainFrame = true,
            ),
        )
        assertFalse(SchoolWebPolicy.shouldOpenExternally("https://1.tongji.edu.cn/x", isMainFrame = true))
        // Even an unexpected host stays inside while it is the main frame: it may
        // be a legitimate step of the flow, and the read action is what gates
        // access to the timetable.
        assertFalse(
            SchoolWebPolicy.shouldOpenExternally("https://unknown.example.com/", isMainFrame = true),
        )
    }

    /**
     * The school's SSO flow redirects to a cleartext address. With cleartext
     * refused, the page failed before loading (ERR_CLEARTEXT_NOT_PERMITTED).
     * The scheme is rewritten instead of permitting cleartext, so the token in
     * the query string never travels in the clear.
     */
    @Test
    fun `upgrades a cleartext school url to https`() {
        val cleartext = "http://1.tongji.edu.cn/ssologin?token=abc123&ts=1789606117492"
        val upgraded = SchoolWebPolicy.upgradeToHttps(cleartext)
        assertEquals("https://1.tongji.edu.cn/ssologin?token=abc123&ts=1789606117492", upgraded)
        // The result must itself be permitted, or the rewrite would just move
        // the failure.
        assertTrue(SchoolWebPolicy.isAllowedUrl(upgraded))
    }

    @Test
    fun `upgrades the identity provider too`() {
        assertEquals(
            "https://iam.tongji.edu.cn/idp/authcenter",
            SchoolWebPolicy.upgradeToHttps("http://iam.tongji.edu.cn/idp/authcenter"),
        )
    }

    @Test
    fun `does not rewrite a cleartext url on an untrusted host`() {
        // Rewriting would not make it reachable, and silently upgrading an
        // unknown host would imply a trust decision that has not been made.
        assertNull(SchoolWebPolicy.upgradeToHttps("http://evil.example.com/x"))
        assertNull(SchoolWebPolicy.upgradeToHttps("http://www.tongji.edu.cn/x"))
    }

    @Test
    fun `leaves an already secure url untouched`() {
        assertNull(SchoolWebPolicy.upgradeToHttps("https://1.tongji.edu.cn/ssologin"))
        assertNull(SchoolWebPolicy.upgradeToHttps(null))
        assertNull(SchoolWebPolicy.upgradeToHttps(""))
    }

    @Test
    fun `detects cleartext urls`() {
        assertTrue(SchoolWebPolicy.isCleartext("http://1.tongji.edu.cn/x"))
        assertTrue(SchoolWebPolicy.isCleartext("HTTP://1.tongji.edu.cn/x"))
        assertFalse(SchoolWebPolicy.isCleartext("https://1.tongji.edu.cn/x"))
        assertFalse(SchoolWebPolicy.isCleartext(null))
    }
}
