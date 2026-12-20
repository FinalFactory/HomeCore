package de.homecore.app.data

import java.net.URI
import okhttp3.HttpUrl

data class Pairing(val origin: HttpUrl, val code: String) {
    companion object {
        private val format = Regex("[A-Za-z0-9]{4}-?[A-Za-z0-9]{4}")

        fun normalize(input: String): String? =
            input.trim().takeIf(format::matches)?.replace("-", "")?.uppercase()

        fun parse(input: String?): Pairing? {
            val uri = runCatching { URI(input?.trim() ?: return null) }.getOrNull() ?: return null
            if (!uri.scheme.equals("homecore-pair", true) || uri.host == null || uri.rawUserInfo != null ||
                uri.rawPath !in listOf("", "/") || uri.rawFragment != null || uri.rawAuthority.endsWith(":")) return null
            val query = uri.rawQuery?.takeIf { it.startsWith("code=") } ?: return null
            val code = normalize(query.removePrefix("code=")) ?: return null
            val origin = runCatching { serverOrigin("https://${uri.rawAuthority}") }.getOrNull() ?: return null
            return Pairing(origin, code)
        }
    }
}
