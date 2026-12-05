package app.godregion.mobile.ui.imports

import org.junit.Assert.assertEquals
import org.junit.Test

/**
 * evaluateJavascript hands back a JSON-encoded value, so the wrapper quotes and
 * escapes have to be undone before the payload can be parsed. Getting this wrong
 * looks exactly like a page problem, which makes it worth testing directly.
 */
class JsonUnquoteTest {

    @Test
    fun `unwraps a plain quoted string`() {
        assertEquals("hello", unquoteJson("\"hello\""))
    }

    @Test
    fun `handles null and empty input`() {
        assertEquals("", unquoteJson(null))
        assertEquals("", unquoteJson("null"))
        assertEquals("", unquoteJson("\"\""))
    }

    @Test
    fun `passes through a value that is not quoted`() {
        // Defensive: if a future WebView returns a raw string, do not mangle it.
        assertEquals("{}", unquoteJson("{}"))
    }

    @Test
    fun `unescapes embedded quotes`() {
        // The payload itself is JSON with quoted keys, so this case is the
        // common one rather than an edge case.
        val wrapped = "\"{\\\"ok\\\":true,\\\"lessons\\\":[]}\""
        assertEquals("{\"ok\":true,\"lessons\":[]}", unquoteJson(wrapped))
    }

    @Test
    fun `unescapes backslashes and control characters`() {
        assertEquals("a\\b", unquoteJson("\"a\\\\b\""))
        assertEquals("line\nbreak", unquoteJson("\"line\\nbreak\""))
        assertEquals("tab\there", unquoteJson("\"tab\\there\""))
        assertEquals("carriage\rreturn", unquoteJson("\"carriage\\rreturn\""))
    }

    @Test
    fun `decodes unicode escapes`() {
        // Chinese text round-trips as \uXXXX escapes.
        assertEquals("课程", unquoteJson("\"\\u8bfe\\u7a0b\""))
        assertEquals("A中B", unquoteJson("\"A\\u4e2dB\""))
    }

    @Test
    fun `leaves an incomplete unicode escape intact instead of corrupting it`() {
        // A truncated escape must not crash or silently drop content.
        val out = unquoteJson("\"\\u12\"")
        assertEquals("\\u12", out)
    }

    @Test
    fun `handles a realistic extraction payload`() {
        val payload = """{"ok":true,"lessons":[{"courseName":"机械制图","weeks":[1,2]}]}"""
        // What the WebView wrapper actually produces:
        val wrapped = "\"" + payload.replace("\\", "\\\\").replace("\"", "\\\"") + "\""
        assertEquals(payload, unquoteJson(wrapped))
    }
}
