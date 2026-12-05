package app.godregion.mobile.data.tongji

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.mozilla.javascript.Context

/**
 * Runs the injected extraction scripts against fixture pages.
 *
 * These scripts are the part of the import that ordinary Kotlin tests cannot
 * reach, and they fail silently: a script that reports "no data" for a real page
 * looks exactly like a page that genuinely holds none. Two device-visible
 * failures came from that class of bug — a timetable rendered in a child frame,
 * and a week set whose trailing 周 defeated range parsing — so the scripts are
 * executed here against fixtures shaped like the real page.
 *
 * Fixtures are written as JavaScript rather than handed in as Java objects:
 * Rhino exposes Java maps as host objects with different semantics, so a fixture
 * built in Kotlin would not exercise the same property access the real browser
 * performs.
 */
class ExtractionScriptTest {

    /** Builds a JS expression for a window-like object. */
    private fun jsWindow(
        lessons: String? = null,
        grid: List<List<String>>? = null,
        childFrames: List<String> = emptyList(),
        url: String = "https://1.tongji.edu.cn/index",
        crossOriginFrame: Boolean = false,
    ): String {
        val children = childFrames.toMutableList()
        if (crossOriginFrame) {
            // Reading `document` on such a frame throws in a real browser.
            children.add("({ get document() { throw new Error('cross-origin'); }, frames: [] })")
        }
        val framesJs = children.joinToString(",", "[", "]")
        val dataJs = if (lessons == null) "{}" else "{ lessonTimeTableDatas: $lessons }"
        val tableJs = if (grid == null) "null" else jsTable(grid)
        return """
{
  vueApp: { ${'$'}data: $dataJs, ${'$'}children: [] },
  frames: $framesJs,
  location: { href: ${quote(url)} },
  document: {
    title: '学生课表',
    querySelector: function(sel) {
      return sel === 'table.classTimeTable' ? $tableJs : null;
    }
  }
}
""".trimIndent()
    }

    /** Builds a JS expression for the rendered timetable table. */
    private fun jsTable(rows: List<List<String>>): String {
        val rowsJs = rows.joinToString(",") { cells ->
            val cellsJs = cells.joinToString(",") { "{ innerText: ${quote(it)} }" }
            "{ querySelectorAll: function(s) { return s === 'td' ? [$cellsJs] : []; } }"
        }
        return "{ querySelectorAll: function(s) { return s === 'tr' ? [$rowsJs] : []; } }"
    }

    /** A JS object literal for one lesson record. */
    private fun lesson(
        name: String = "高等数学",
        weeks: String = "[1,2,3]",
        code: String = "CLS01",
    ): String = """
{ dayOfWeek: 1, timeStart: 1, timeEnd: 2, weeks: $weeks, courseName: ${quote(name)},
  newClassCode: ${quote(code)}, teacherName: '张(1001)', roomIdI18n: '广楼G205' }
""".trimIndent()

    /**
     * Runs a script with a fake `window`.
     *
     * The script's free `window`, `location` and `document` are bound to the
     * fixture, mirroring how `evaluateJavascript` runs in the page's own frame.
     */
    private fun run(script: String, fixture: String): String {
        val ctx = Context.enter()
        try {
            ctx.optimizationLevel = -1
            val scope = ctx.initStandardObjects()
            val wrapper = """
(function() {
  var window = $fixture;
  var location = window.location;
  var document = window.document;
  return $script;
})()
""".trimIndent()
            return ctx.evaluateString(scope, wrapper, "extraction", 1, null).toString()
        } finally {
            Context.exit()
        }
    }

    private fun quote(s: String): String = "'" +
        s.replace("\\", "\\\\")
            .replace("'", "\\'")
            // Newlines must reach Rhino as escapes: a raw line break inside a
            // single-quoted literal is a syntax error, and the failure would
            // look like a broken extraction script rather than a fixture bug.
            .replace("\n", "\\n")
            .replace("\r", "\\r")
            .replace("\t", "\\t") +
        "'"

    /** Parses a script's JSON reply into plain Kotlin values. */
    private fun json(raw: String): Map<String, Any?> {
        val obj = org.json.JSONObject(raw)
        return obj.keys().asSequence().associateWith { unwrap(obj.get(it)) }
    }

    private fun unwrap(value: Any?): Any? = when (value) {
        is org.json.JSONArray -> (0 until value.length()).map { unwrap(value.get(it)) }
        is org.json.JSONObject -> value.keys().asSequence().associateWith { unwrap(value.get(it)) }
        else -> value
    }

    private fun scripts(): Map<String, String> = mapOf(
        "READ_STRUCTURED" to ExtractionScript.READ_STRUCTURED,
        "READ_FROM_DOM" to ExtractionScript.READ_FROM_DOM,
        "PROBE_PAGE" to ExtractionScript.PROBE_PAGE,
    )

    @Test
    fun `every script is valid javascript`() {
        // A syntax error would otherwise surface only on a real device, where it
        // looks like the school page being unreadable.
        for ((name, script) in scripts()) {
            val out = runCatching { run(script, jsWindow()) }
            assertTrue("$name threw: ${out.exceptionOrNull()?.message}", out.isSuccess)
        }
    }

    @Test
    fun `structured records are read from a child frame`() {
        // The device report: the timetable was on screen inside a frame while a
        // main-frame-only read saw nothing at all.
        val root = jsWindow(childFrames = listOf(jsWindow(lessons = "[${lesson()}]")))
        val out = json(run(ExtractionScript.READ_STRUCTURED, root))
        assertEquals(true, out["ok"])
        assertEquals(1, (out["lessons"] as List<*>).size)
        @Suppress("UNCHECKED_CAST")
        val first = (out["lessons"] as List<*>)[0] as Map<String, Any?>
        assertEquals("高等数学", first["courseName"])
        assertEquals(listOf(1, 2, 3), first["weeks"])
    }

    @Test
    fun `a page without records reports a reason, not an empty timetable`() {
        val out = json(run(ExtractionScript.READ_STRUCTURED, jsWindow()))
        assertEquals(false, out["ok"])
        assertEquals("NO_STRUCTURED_DATA", out["reason"])
    }

    @Test
    fun `a cross-origin frame is skipped rather than aborting the read`() {
        val root = jsWindow(
            childFrames = listOf(jsWindow(lessons = "[${lesson()}]")),
            crossOriginFrame = true,
        )
        val out = json(run(ExtractionScript.READ_STRUCTURED, root))
        assertEquals("a cross-origin frame must not abort the scan", true, out["ok"])
    }

    @Test
    fun `the probe reports identity without carrying course data`() {
        val out = json(run(ExtractionScript.PROBE_PAGE, jsWindow(lessons = "[${lesson()}]")))
        assertEquals(true, out["hasStructured"])
        assertEquals(1, out["lessonCount"])
        // The probe runs on a timer while the read step is open, so it must not
        // carry course content out of the page.
        assertFalse("probe must not carry lessons", out.containsKey("lessons"))
    }

    @Test
    fun `the probe reports a page with no timetable`() {
        val out = json(run(ExtractionScript.PROBE_PAGE, jsWindow()))
        assertEquals(false, out["hasStructured"])
    }

    @Test
    fun `the grid fallback reads a table inside a frame`() {
        val rows = listOf(
            listOf("节次", "周一"),
            listOf("第1节", "高等数学(MA1001)[1-4周]\n张老师(1001)\n广楼G205"),
        )
        val root = jsWindow(grid = rows, childFrames = listOf(jsWindow()))
        val out = json(run(ExtractionScript.READ_FROM_DOM, root))
        assertEquals("grid read failed: ${out["reason"]} ${out["detail"]}", true, out["ok"])
        assertEquals(true, out["needsReview"])
        val lessons = out["lessons"] as List<*>
        assertEquals(1, lessons.size)
        @Suppress("UNCHECKED_CAST")
        val first = lessons[0] as Map<String, Any?>
        assertEquals("MA1001", first["newCourseCode"])
        // The trailing 周 must not defeat range parsing; getting this wrong
        // imports a plausible-looking but incorrect timetable.
        assertEquals(listOf(1, 2, 3, 4), first["weeks"])
    }

    @Test
    fun `week ranges expand with parity and units`() {
        fun weeksFor(label: String): List<Int> {
            val rows = listOf(listOf("节次", "周一"), listOf("第1节", "课(C1)[$label]"))
            val out = json(run(ExtractionScript.READ_FROM_DOM, jsWindow(grid = rows)))
            @Suppress("UNCHECKED_CAST")
            val first = (out["lessons"] as List<*>)[0] as Map<String, Any?>
            @Suppress("UNCHECKED_CAST")
            return (first["weeks"] as List<Number>).map { it.toInt() }
        }
        assertEquals(listOf(1, 2, 3, 4, 5, 6, 7, 8), weeksFor("1-8周"))
        assertEquals(listOf(2, 4, 6, 8, 10, 12, 14, 16), weeksFor("1-16双周"))
        assertEquals(listOf(1, 3, 5, 7), weeksFor("1-8单"))
        assertEquals(listOf(1, 3, 5), weeksFor("1,3,5周"))
        assertEquals(listOf(3), weeksFor("3"))
    }
}
