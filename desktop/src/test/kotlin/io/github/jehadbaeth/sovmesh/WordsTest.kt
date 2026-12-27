package io.github.jehadbaeth.sovmesh

import kotlin.test.*

class WordsTest {
    private fun <T> speak(language: String, what: () -> T): T = try { Words.choice = language; what() } finally { Words.choice = "" }

    @Test
    fun numbersGoWithTheirWords() {
        fun of(l: String, vararg n: Long) = speak(l) { n.map { tn("%s minute ago", "%s minutes ago", it) } }
        assertEquals(listOf("1 minute ago", "5 minutes ago"), of("en", 1, 5))
        assertEquals(listOf("vor 1 Minute", "vor 5 Minuten"), of("de", 1, 5))
        val ar = of("ar", 1, 2, 5, 11, 100, 103).map { it.filter { c -> c.code !in 0x2066..0x2069 } }
        assertEquals(listOf("قبل دقيقة واحدة", "قبل دقيقتين", "قبل 5 دقائق", "قبل 11 دقيقة", "قبل 100 دقيقة", "قبل 103 دقائق"), ar)
        assertEquals("1,4 MB", speak("de") { size(1_400_000) })
        assertEquals("1.4 MB", speak("ar") { size(1_400_000) })
    }

    @Test
    fun theEngineIsUnderstood() {
        fun de(s: String) = speak("de") { say(s) }
        assertEquals("Falsche PIN, noch 4 Versuche bis zu einer Pause", de("Wrong PIN, 4 more before a pause"))
        assertEquals("es gibt kein Gerät mit dem Namen tv", de("there is no device called tv"))
        assertEquals("Keine Verbindung zu dem Computer zu Hause", de("No connection to the computer at home"))
        assertEquals("Keine Verbindung zu homelab", de("No connection to homelab"))
        // Sentences that were put together.
        val why = "Prüfe, ob er an ist und Internet hat. Wenn ja, blockiert vielleicht sein Router Verbindungen von außen. Erlaube im Router zu Hause eingehendes UDP"
        assertTrue(de("Check that it is on and has internet. If it is, its router may block connections from outside. In the router at home, allow incoming UDP to the computer that is always on, for IPv6. Many routers call this “IPv6 host exposure” or “pinhole”.").startsWith(why))
        assertEquals("Fehlgeschlagene Versuche für eine direkte Verbindung: 3. Mindestens einer der beiden Router ist zu streng für IPv4. Es funktioniert, ist aber langsamer.",
            de("Failed tries for a direct connection: 3. At least one of the two routers is too strict for IPv4. It works, but it is slower."))
        // What a system says itself stays as it is.
        assertEquals("Version 0.16.0 funktioniert hier nicht, daher ist Version 0.15.0 zurück: der Dienst antwortet nicht", de("version 0.16.0 does not work here, so version 0.15.0 is back: the service does not answer"))
        assertEquals("die Adressen des Mesh können nicht geschützt werden: exit status 3", de("the addresses of the mesh cannot be protected: exit status 3"))
        assertEquals("something unknown: exit status 3", de("something unknown: exit status 3"))
        assertEquals("wrong PIN, 4 more before a pause", say("wrong PIN, 4 more before a pause"))
    }

    @Test
    fun aLanguageWeDoNotHaveIsEnglish() {
        val before = Words.system
        try {
            Words.system = "fr"; assertEquals("Cancel", t("Cancel"))
            Words.system = "de"; assertEquals("Abbrechen", t("Cancel"))
            assertEquals("Cancel", speak("en") { t("Cancel") })
        } finally { Words.system = before }
    }
}
