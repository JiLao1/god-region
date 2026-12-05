package app.godregion.mobile.data.tongji

/**
 * The JavaScript the app injects to read the timetable out of the page.
 *
 * Design constraints, all from the interface contract:
 *
 *  - Only course fields are read. Account names, student numbers, cookies and
 *    tokens are never collected, so they cannot be logged or uploaded even by
 *    accident.
 *  - Values are returned through a JS string, not a JavaScript bridge object
 *    with native access; the page's own script cannot reach app internals.
 *  - Reading is explicit and one-shot. Nothing runs on page load, so a page the
 *    user is merely browsing is not scraped.
 *  - The result always reports what it found, so "no data" is distinguishable
 *    from "could not read" and can never be mistaken for an empty timetable.
 */
object ExtractionScript {

    /**
     * Collects the page's own window plus every same-origin child frame.
     *
     * The teaching system renders its timetable inside a frame on some entry
     * points, and `evaluateJavascript` only runs in the main frame — so a
     * script that looked at `window` alone saw nothing while a fully rendered
     * timetable sat in a frame beside it. That is one of the two ways the
     * device report "页面已经打开了，软件并没有识别到" can happen; the other is
     * the single-page app changing content without changing the URL.
     *
     * Only same-origin frames are reachable: reading `document` on a
     * cross-origin child throws, and such a frame is skipped rather than
     * allowed to abort the scan. Frames this app cannot read are frames it has
     * no business reading anyway.
     */
    private const val FRAME_WALK = """
function candidateWindows() {
  var out = [];
  function add(w, depth) {
    if (!w || depth > 3) return;
    out.push(w);
    var n = 0;
    try { n = w.frames ? w.frames.length : 0; } catch (e) { return; }
    for (var i = 0; i < n; i++) {
      var child = null;
      try { child = w.frames[i]; } catch (e) { continue; }
      if (!child) continue;
      // Touching document is what throws for a cross-origin frame; a frame we
      // cannot read is skipped, not guessed at.
      try { if (!child.document) continue; } catch (e) { continue; }
      add(child, depth + 1);
    }
  }
  add(window, 0);
  return out;
}
"""

    /**
     * Reads the structured records the page holds.
     *
     * The teaching system renders its timetable from a Vue instance that carries
     * clean records — including the teaching-class code and integer week sets.
     * Reading those is far more reliable than scraping the rendered grid, which
     * merges cells across rows and can hold several records per position.
     */
    val READ_STRUCTURED: String = """
(function() {
  try {
    var found = null;
    var seen = 0;

    // Walk the component tree looking for the array the page renders from.
    function walk(vm, depth) {
      if (!vm || depth > 8 || seen > 200 || found) return;
      seen++;
      var data = vm.${'$'}data || {};
      if (Array.isArray(data.lessonTimeTableDatas) && data.lessonTimeTableDatas.length > 0) {
        found = data.lessonTimeTableDatas;
        return;
      }
      var kids = vm.${'$'}children || [];
      for (var i = 0; i < kids.length && !found; i++) {
        walk(kids[i], depth + 1);
      }
    }
    // Every readable frame is searched, not just the main one.
    var winList = candidateWindows();
    for (var w = 0; w < winList.length && !found; w++) {
      walk(winList[w].vueApp, 0);
    }

    if (!found) {
      return JSON.stringify({ ok: false, reason: 'NO_STRUCTURED_DATA', lessons: [] });
    }

    // Copy only the fields the app needs; the record carries other display
    // strings and internal ids that would be noise at best.
    var lessons = [];
    for (var i = 0; i < found.length; i++) {
      var l = found[i] || {};
      lessons.push({
        dayOfWeek: l.dayOfWeek,
        timeStart: l.timeStart,
        timeEnd: l.timeEnd,
        weeks: l.weeks,
        weekNum: l.weekNum,
        weekstr: l.weekstr,
        courseName: l.courseName,
        courseCode: l.courseCode,
        newCourseCode: l.newCourseCode,
        classCode: l.classCode,
        newClassCode: l.newClassCode,
        className: l.className,
        teachingClassId: l.teachingClassId,
        teacherName: l.teacherName,
        roomId: l.roomId,
        roomIdI18n: l.roomIdI18n,
        campus: l.campus,
        campusI18n: l.campusI18n
      });
    }
    return JSON.stringify({ ok: true, lessons: lessons });
  } catch (e) {
    // A thrown error must be reported, never swallowed into an empty result.
    return JSON.stringify({ ok: false, reason: 'EXCEPTION', detail: String(e), lessons: [] });
  }

  $FRAME_WALK
})();
""".trimIndent()

    /**
     * Falls back to reading the rendered table when the structured data is
     * unavailable.
     *
     * The grid merges cells with rowSpan and can hold several courses per cell,
     * so each cell is scanned line by line for the "课程名(代码)[周次]" pattern
     * the system prints. Week sets written as "1-16" or "1,3,5" are expanded
     * here; anything ambiguous is left for the user to correct in the preview.
     */
    val READ_FROM_DOM: String = """
(function() {
  try {
    // The grid may live in a child frame, so every readable document is
    // searched rather than only the main one.
    var winList = candidateWindows();
    var grid = null;
    for (var w = 0; w < winList.length && !grid; w++) {
      try { grid = winList[w].document.querySelector('table.classTimeTable'); } catch (e) { grid = null; }
    }
    if (!grid) {
      return JSON.stringify({ ok: false, reason: 'NO_GRID', lessons: [] });
    }
    var rows = grid.querySelectorAll('tr');
    if (!rows || rows.length < 2) {
      return JSON.stringify({ ok: false, reason: 'NO_ROWS', lessons: [] });
    }

    // Column 0 is the period label; the rest are Monday..Sunday.
    var lessons = [];
    for (var r = 1; r < rows.length; r++) {
      var cells = rows[r].querySelectorAll('td');
      if (!cells || cells.length < 2) continue;

      var periodLabel = (cells[0].innerText || '').match(/第\s*(\d+)\s*节/);
      if (!periodLabel) continue;
      var period = parseInt(periodLabel[1], 10);

      for (var c = 1; c < cells.length; c++) {
        var weekday = c; // column 1 == Monday
        var text = (cells[c].innerText || '').replace(/\r/g, '');
        if (!text.trim()) continue;
        var lines = text.split('\n').map(function(s) { return s.trim(); }).filter(Boolean);
        var joined = lines.join(' ');

        // "名称(代码)[周次]" — the bracketed week set is what identifies a record.
        var matches = joined.match(/[^\s(（]+[（(][A-Za-z0-9]+[)）]\s*\[[^\]]+\]/g);
        if (!matches) continue;
        for (var m = 0; m < matches.length; m++) {
          var piece = matches[m];
          var codeMatch = piece.match(/[（(]([A-Za-z0-9]+)[)）]\s*\[([^\]]+)\]/);
          if (!codeMatch) continue;
          var weekText = codeMatch[2];
          var expanded = expandWeeks(weekText);
          var room = '';
          var roomMatch = joined.match(/([^\s]*(?:楼|教室|球场|馆)[A-Za-z0-9\-]*)/);
          if (roomMatch) room = roomMatch[1];
          var teacherMatch = joined.match(/([\u4e00-\u9fa5]{2,4})[（(]\d+[)）]/);
          lessons.push({
            dayOfWeek: weekday,
            timeStart: period,
            timeEnd: period,
            weeks: expanded,
            weekNum: '[' + weekText + ']',
            weekstr: '',
            courseName: piece.split(/[（(]/)[0],
            courseCode: '',
            newCourseCode: codeMatch[1],
            classCode: '',
            newClassCode: '',
            className: '',
            teachingClassId: 0,
            teacherName: teacherMatch ? (teacherMatch[1] + '(' + teacherMatch[0].replace(/[^\d]/g, '') + ')') : '',
            roomId: '',
            roomIdI18n: room,
            campus: '',
            campusI18n: ''
          });
        }
      }
    }

    if (lessons.length === 0) {
      return JSON.stringify({ ok: false, reason: 'NO_RECORDS_IN_GRID', lessons: [] });
    }
    return JSON.stringify({ ok: true, needsReview: true, lessons: lessons });
  } catch (e) {
    return JSON.stringify({ ok: false, reason: 'EXCEPTION', detail: String(e), lessons: [] });
  }

  // Expands "1-16", "1,3,5", "1-8单", "2-16双" into an integer list.
  //
  // The system prints week sets with a trailing unit — "[1-16周]", "[1,3,5周]",
  // and parity either as a suffix or in brackets — so the unit and brackets
  // are stripped before parsing. Leaving them on made "1-4周" fail its range
  // pattern and fall through to a single week 1, which imported a timetable
  // that looked plausible and was wrong.
  //
  // Declared outside the try block on purpose: a declaration after the return
  // statements inside it is not reliably hoisted by every engine, and the
  // resulting "expandWeeks is not defined" would take out the whole fallback.
  function expandWeeks(text) {
    var out = [];
    var parts = String(text).split(/[,，、]/);
    for (var i = 0; i < parts.length; i++) {
      var raw = parts[i].replace(/\s/g, '');
      // The parity marker must be read before it is stripped: testing for it
      // afterwards always fails, which silently yields odd weeks for "双".
      var oddOnly = raw.indexOf('单') >= 0;
      var evenOnly = raw.indexOf('双') >= 0;
      // Remove the unit, the parity words and any brackets they were wrapped
      // in, leaving only digits and separators.
      var p = raw.replace(/[单双]/g, '')
                 .replace(/周次?/g, '')
                 .replace(/星期/g, '')
                 .replace(/[()（）\[\]【】]/g, '');
      var range = p.match(/^(\d+)\s*[-–~至]\s*(\d+)$/);
      if (range) {
        var a = parseInt(range[1], 10), b = parseInt(range[2], 10);
        if (evenOnly && a % 2 !== 0) a += 1; // "1-16双" starts at week 2
        if (oddOnly && a % 2 === 0) a += 1;
        var step = (oddOnly || evenOnly) ? 2 : 1;
        for (var w = a; w <= b; w += step) out.push(w);
      } else {
        // A single week, or a comma-separated list item.
        var single = parseInt(p, 10);
        if (single > 0) out.push(single);
      }
    }
    // De-duplicate and sort so the result matches what the server expects.
    out = out.filter(function(v, i, arr) { return v > 0 && arr.indexOf(v) === i; });
    out.sort(function(x, y) { return x - y; });
    return out;
  }

  $FRAME_WALK
})();
""".trimIndent()

    /**
     * Reports page identity without reading any personal data.
     *
     * Used to decide whether the read button should be enabled, and to record
     * which page structure an import came from.
     *
     * The report includes the shape of what was found — how many records, how
     * many grid rows, how many frames were readable — so a page that cannot be
     * read says *why* rather than leaving a disabled button and no explanation.
     */
    val PROBE_PAGE: String = """
(function() {
  try {
    var count = 0;
    var found = null;
    function walk(vm, depth) {
      if (!vm || depth > 8 || found) return;
      var data = vm.${'$'}data || {};
      if (Array.isArray(data.lessonTimeTableDatas) && data.lessonTimeTableDatas.length > 0) {
        found = data.lessonTimeTableDatas;
        return;
      }
      var kids = vm.${'$'}children || [];
      for (var i = 0; i < kids.length && !found; i++) walk(kids[i], depth + 1);
    }

    var winList = candidateWindows();
    var gridRows = 0;
    var hasGrid = false;
    var dataOwner = '';

    for (var w = 0; w < winList.length; w++) {
      var win = winList[w];
      if (!found) {
        walk(win.vueApp, 0);
        if (found) dataOwner = 'vue';
      }
      if (!hasGrid) {
        try {
          var g = win.document.querySelector('table.classTimeTable');
          if (g) { hasGrid = true; gridRows = g.querySelectorAll('tr').length; dataOwner = dataOwner || 'grid'; }
        } catch (e) { }
      }
    }
    if (found) count = found.length;

    // A same-origin frame count is reported because a timetable rendered in a
    // frame is invisible to a main-frame-only read.
    var frameCount = 0;
    try { frameCount = window.frames ? window.frames.length : 0; } catch (e) { frameCount = -1; }

    return JSON.stringify({
      url: location.href,
      title: document.title,
      hasStructured: !!found,
      lessonCount: count,
      gridRows: gridRows,
      hasGrid: hasGrid,
      frames: frameCount,
      framesReadable: winList.length,
      source: dataOwner
    });
  } catch (e) {
    return JSON.stringify({ url: location.href, title: document.title, error: String(e) });
  }

  $FRAME_WALK
})();
""".trimIndent()
}
