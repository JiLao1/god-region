package app.godregion.mobile.ui.imports

/**
 * Removes the outer JSON quoting evaluateJavascript adds.
 *
 * It returns a JSON-encoded value, so a returned string arrives wrapped in
 * quotes with its inner quotes escaped. Reproducing that unescaping here
 * matters: the payload is JSON we then parse, and a mis-unescaped string would
 * fail to parse for reasons that look like a page problem.
 */
internal fun unquoteJson(raw: String?): String {
    if (raw == null || raw == "null") return ""
    var s = raw.trim()
    if (s.length < 2 || !s.startsWith("\"") || !s.endsWith("\"")) return s
    s = s.substring(1, s.length - 1)
    val sb = StringBuilder(s.length)
    var i = 0
    while (i < s.length) {
        val c = s[i]
        if (c == '\\' && i + 1 < s.length) {
            when (val n = s[i + 1]) {
                '"' -> { sb.append('"'); i += 2 }
                '\\' -> { sb.append('\\'); i += 2 }
                '/' -> { sb.append('/'); i += 2 }
                'n' -> { sb.append('\n'); i += 2 }
                'r' -> { sb.append('\r'); i += 2 }
                't' -> { sb.append('\t'); i += 2 }
                'b' -> { sb.append('\b'); i += 2 }
                'f' -> { sb.append('\u000C'); i += 2 }
                'u' -> {
                    if (i + 5 < s.length) {
                        val hex = s.substring(i + 2, i + 6)
                        val code = hex.toIntOrNull(16)
                        if (code != null) {
                            sb.append(code.toChar())
                            i += 6
                        } else {
                            sb.append(c); i++
                        }
                    } else {
                        sb.append(c); i++
                    }
                }
                else -> { sb.append(n); i += 2 }
            }
        } else {
            sb.append(c)
            i++
        }
    }
    return sb.toString()
}

