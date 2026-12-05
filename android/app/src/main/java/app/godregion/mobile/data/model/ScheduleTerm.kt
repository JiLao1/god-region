package app.godregion.mobile.data.model

import java.time.LocalDate
import java.time.temporal.ChronoUnit

internal fun termWeek(term: Term?, date: LocalDate): Int? {
    val start = term?.let { runCatching { LocalDate.parse(it.startMonday) }.getOrNull() } ?: return null
    val days = ChronoUnit.DAYS.between(start, date)
    if (days < 0) return null
    return (days / 7 + 1).toInt().takeIf { it in 1..term.weekCount }
}

/** The chosen term takes precedence. Otherwise prefer the term covering today. */
internal fun selectScheduleTerm(terms: List<Term>, selected: String?, today: LocalDate): Term? {
    terms.firstOrNull { it.id == selected }?.let { return it }
    val starts = terms.mapNotNull { term ->
        runCatching { LocalDate.parse(term.startMonday) }.getOrNull()?.let { term to it }
    }
    return starts.filter { termWeek(it.first, today) != null }.maxByOrNull { it.second }?.first
        ?: starts.filter { it.second > today }.minByOrNull { it.second }?.first
        ?: starts.maxByOrNull { it.second }?.first
        ?: terms.firstOrNull()
}
