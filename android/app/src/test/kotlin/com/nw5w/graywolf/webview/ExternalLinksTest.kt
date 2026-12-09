package com.nw5w.graywolf.webview

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ExternalLinksTest {
    @Test
    fun webLinksLeaveTheApp() {
        assertTrue(ExternalLinks.isExternal("https://aprsota.org/KV4S"))
        assertTrue(ExternalLinks.isExternal("http://example.com/a b"))
        assertTrue(ExternalLinks.isExternal("mailto:op@example.com"))
    }

    @Test
    fun appPagesStay() {
        assertFalse(ExternalLinks.isExternal("http://127.0.0.1:8080/#/aprs-ota"))
        assertFalse(ExternalLinks.isExternal("http://localhost:8080/"))
        assertFalse(ExternalLinks.isExternal("blob:http://127.0.0.1:8080/abc"))
        assertFalse(ExternalLinks.isExternal("about:blank"))
    }
}
