package com.nw5w.graywolf.webview

import java.net.URI

/** Decides which links leave the app's web view for the phone's browser. */
object ExternalLinks {
    private val LOCAL_HOSTS = setOf("127.0.0.1", "localhost")

    fun isExternal(url: String): Boolean {
        val uri = try {
            URI(url)
        } catch (_: Exception) {
            // java.net.URI is stricter than the browser; judge by the prefix.
            return url.startsWith("http", ignoreCase = true) &&
                LOCAL_HOSTS.none { url.substringAfter("://").startsWith(it) }
        }
        return when (uri.scheme?.lowercase()) {
            "http", "https" -> uri.host?.lowercase() !in LOCAL_HOSTS
            "mailto", "tel", "geo" -> true
            else -> false
        }
    }
}
