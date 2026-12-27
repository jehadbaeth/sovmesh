package io.github.jehadbaeth.sovmesh

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.text.DateFormat
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap

// The English text is the key, and ui/res/lang has a file for every other
// language. ui/words.py checks that they are complete.

/** One language file, in the usual format of gettext. */
class Book(text: String) {
    val one = HashMap<String, String>()
    val many = HashMap<String, List<String>>()

    init {
        var id = ""
        var forms = mutableListOf<String>()
        var last = ""
        fun keep() {
            if (id.isNotEmpty() && forms.isNotEmpty() && forms.none { it.isEmpty() }) { one[id] = forms[0]; many[id] = forms.toList() }
            id = ""; forms = mutableListOf()
        }
        for (line in text.lineSequence()) {
            val at = line.indexOf('"')
            if (line.startsWith("#") || at < 0) continue
            val word = line.take(at).trim()
            val s = plain(line.substring(at + 1, line.lastIndexOf('"')))
            if (word == "msgid") keep()
            if (word.isNotEmpty()) last = word
            when {
                last == "msgid" -> id += s
                !last.startsWith("msgstr") -> {}
                word.isNotEmpty() -> forms += s
                else -> forms[forms.lastIndex] += s
            }
        }
        keep()
    }

    private fun plain(s: String) = s.replace(Regex("""\\(.)""")) { if (it.groupValues[1] == "n") "\n" else it.groupValues[1] }

    /** Texts with something in them, the most exact ones first. */
    private val patterns by lazy {
        one.keys.filter { hole.containsMatchIn(it) && it.replace(hole, "").count { c -> c.isLetter() } > 5 }
            .sortedByDescending { it.replace(hole, "").length }
            .map { id ->
                val kinds = hole.findAll(id).map { it.value.last() }.toList()
                val re = hole.split(id).mapIndexed { i, x -> Regex.escape(x) + when (kinds.getOrNull(i)) { null -> ""; 'd' -> """(\d+)"""; 'v', 'w' -> "(.+?)"; else -> """((?:(?!\. ).)+?)""" } }
                Triple(Regex(re.joinToString(""), RegexOption.DOT_MATCHES_ALL), id, kinds.map { it in "vw" })
            }
    }
    private val said = ConcurrentHashMap<String, String>()

    /** Translates what the engine says. It speaks English only, and puts names and other messages into its sentences. */
    fun say(text: String): String {
        if (said.size > 500) said.clear()
        return said.getOrPut(text) { find(text, 0) ?: half(text) ?: text }
    }

    private fun find(text: String, deep: Int): String? {
        if (deep > 6 || text.isBlank()) return null
        // The apps begin a message with a capital, the engine does not.
        for (s in setOf(text, text.replaceFirstChar { it.lowercase() }, text.replaceFirstChar { it.uppercase() })) {
            val got = one[s] ?: patterns.firstNotNullOfOrNull { (re, id, inner) ->
                re.matchEntire(s)?.let { m -> fill(one[id]!!, m.groupValues.drop(1).mapIndexed { i, x -> if (inner[i]) find(x, deep + 1) ?: x else x }) }
            }
            if (got != null) return if (text[0].isUpperCase()) got.replaceFirstChar { it.uppercase() } else got
        }
        // Two messages that were put together.
        for ((head, tail) in halves(text)) return (find(head, deep + 1) ?: continue) + " " + (find(tail, deep + 1) ?: continue)
        return null
    }

    /** One half in the right language is better than none, for example before a message of the system. */
    private fun half(text: String): String? {
        for ((head, tail) in halves(text)) {
            val a = find(head, 1)
            val b = find(tail, 1)
            if (a != null || b != null) return (a ?: head) + " " + (b ?: tail)
        }
        return null
    }

    private fun halves(text: String) = Regex("""[.:] """).findAll(text).map { text.take(it.range.first + 1) to text.substring(it.range.last + 1) }
}

private val hole = Regex("""%(?:(\d)\$)?[sdqvw]""")

/** Puts [args] into the holes, in their order or by number, such as %2${'$'}s. */
private fun fill(text: String, args: List<Any>): String {
    var next = 0
    return whole(hole.replace(text) { m -> args.getOrNull(m.groupValues[1].toIntOrNull()?.minus(1) ?: next++)?.let { apart(it.toString()) } ?: m.value })
}

private fun arabic(c: Char) = c in '\u0600'..'\u06FF'

/** The first letter decides where a line begins. An Arabic sentence begins on the right, also after a Latin name. */
private fun whole(s: String) = if (Words.rtl && s.any(::arabic) && s.first { it.isLetter() }.let { !arabic(it) }) "\u200F$s" else s

/** Keeps a Latin name in an Arabic sentence from mixing up the order around it. */
private fun apart(s: String) = if (Words.rtl && s.any { it.code in 0x21..0x24F }) "\u2068$s\u2069" else s

object Words {
    /** Every language by its own name. Empty is the one of the system. */
    val names = listOf("en" to "English", "de" to "Deutsch", "ar" to "العربية")
    private val books = ConcurrentHashMap<String, Book>()

    /** What the person has chosen, or empty. */
    var choice by mutableStateOf("")
    var system by mutableStateOf(Locale.getDefault(Locale.Category.DISPLAY).language)

    val lang get() = choice.ifEmpty { system }.takeIf { l -> names.any { it.first == l } } ?: "en"
    val rtl get() = lang == "ar"

    val book: Book? get() = lang.let { l ->
        if (l == "en") null else books.getOrPut(l) { Book(Words::class.java.getResourceAsStream("/lang/$l.po")!!.use { it.readBytes().decodeToString() }) }
    }

    /** Which form of a word goes with a number. */
    fun form(n: Long): Int = when {
        lang != "ar" -> if (n == 1L) 0 else 1
        n <= 2 -> n.toInt()
        n % 100 in 3..10 -> 3
        n % 100 >= 11 -> 4
        else -> 5
    }
}

/** The text in the language of the app. [text] has to stand here as it is, or ui/words.py cannot find it. */
fun t(text: String, vararg args: Any): String = fill(Words.book?.one?.get(text) ?: text, args.asList())

/** The same for a counted thing. The number goes in first. */
fun tn(one: String, many: String, n: Long, vararg args: Any): String =
    fill(Words.book?.many?.get(one)?.getOrNull(Words.form(n)) ?: if (n == 1L) one else many, listOf<Any>(n) + args)

/** For a message of the engine or of a [ServiceError]. */
fun say(text: String): String = Words.book?.say(text) ?: text

// The Java inside the app for computers knows only the habits of the English
// language, and the others would make it much bigger.

fun number(x: Number, digits: Int): String {
    val s = "%.${digits}f".format(Locale.ROOT, x.toDouble())
    return if (Words.lang == "de") s.replace('.', ',') else s
}

fun day(unixSeconds: Long): String {
    val d = Date(unixSeconds * 1000)
    return when (Words.lang) {
        "de" -> SimpleDateFormat("dd.MM.yyyy, HH:mm", Locale.ROOT).format(d)
        "ar" -> SimpleDateFormat("d/M/yyyy HH:mm", Locale.ROOT).format(d)
        else -> DateFormat.getDateTimeInstance(DateFormat.MEDIUM, DateFormat.SHORT, Locale.getDefault().takeIf { it.language == "en" } ?: Locale.ENGLISH).format(d)
    }
}

/** Marks a text that is translated later, with [t]. */
fun mark(text: String): String = text
