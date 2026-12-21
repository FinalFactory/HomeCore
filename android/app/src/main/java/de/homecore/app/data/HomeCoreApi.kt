package de.homecore.app.data

import java.io.File
import java.io.IOException
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.*
import okhttp3.*
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import org.jsoup.Jsoup
import org.jsoup.nodes.Document
import org.jsoup.nodes.Element

val wire = Json { ignoreUnknownKeys = true; coerceInputValues = true }
fun JsonObject.string(key: String) = (get(key) as? JsonPrimitive)?.contentOrNull
fun JsonObject.obj(key: String) = get(key) as? JsonObject

fun serverOrigin(input: String): HttpUrl {
    val url = input.trim().toHttpUrlOrNull()
    require(url != null && url.isHttps && url.encodedPath == "/" && url.query == null &&
        url.fragment == null && url.username.isEmpty() && url.password.isEmpty()) {
        "Enter the HTTPS server address without a path"
    }
    return url
}

fun HttpUrl.moduleUrl(path: String): HttpUrl? =
    path.takeIf { it.startsWith("/") && !it.startsWith("//") && '\\' !in it }
        ?.let { resolve(it) }?.takeIf { it.sameOrigin(this) }

fun HttpUrl.sameOrigin(origin: HttpUrl) = isHttps && host == origin.host && port == origin.port &&
    username.isEmpty() && password.isEmpty()

data class ModuleMenu(
    val navigation: List<Module> = emptyList(),
    val settings: List<Module> = emptyList(),
)

fun moduleMenu(manifest: JsonObject, origin: HttpUrl): ModuleMenu {
    fun entries(key: String) = (manifest[key] as? JsonArray).orEmpty().mapNotNull { item ->
        val module = runCatching { wire.decodeFromJsonElement<Module>(item) }.getOrNull() ?: return@mapNotNull null
        val path = origin.moduleUrl(module.path) ?: return@mapNotNull null
        module.takeIf {
            it.id.matches(Regex("[a-z0-9]+\\.[a-z0-9-]+")) && path.encodedPath.startsWith("/m/${it.id}/")
        }
    }.distinctBy { it.path }
    return ModuleMenu(entries("nav"), entries("settings_sections"))
}

class HttpFailure(val status: Int) : IOException("HomeCore returned HTTP $status")

class HomeCoreApi(
    val origin: HttpUrl,
    private val token: String? = null,
    private val client: OkHttpClient = defaultClient,
) {
    companion object {
        private val defaultClient = OkHttpClient.Builder()
            .followRedirects(false)
            .retryOnConnectionFailure(false)
            .pingInterval(30, TimeUnit.SECONDS)
            .callTimeout(30, TimeUnit.SECONDS)
            .build()
        private const val MAIL = "m/core.mail"
    }

    private fun request(url: HttpUrl) = Request.Builder().url(url).apply {
        if (token != null) header("Authorization", "Bearer $token")
    }

    fun socket(listener: WebSocketListener): WebSocket =
        client.newWebSocket(request(origin.resolve("/api/ws")!!).build(), listener)

    private suspend fun call(
        path: String,
        body: JsonObject? = null,
        method: String = if (body == null) "GET" else "POST",
        query: Map<String, String?> = emptyMap(),
    ): JsonObject = withContext(Dispatchers.IO) {
        val url = origin.newBuilder().addPathSegments(path).apply {
            query.forEach { (key, value) -> if (value != null) addQueryParameter(key, value) }
        }.build()
        val payload = body?.toString()?.toRequestBody("application/json".toMediaType())
        val call = client.newCall(request(url).method(method, payload).build())
        // Notification actions run within a broadcast's short execution window.
        if (method == "PATCH" || path.endsWith("/resolve")) call.timeout().timeout(7, TimeUnit.SECONDS)
        call.execute().use {
            if (!it.isSuccessful) throw HttpFailure(it.code)
            if (it.code == 204) buildJsonObject {} else wire.parseToJsonElement(it.body!!.string()).jsonObject
        }
    }

    suspend fun login(user: String, password: String, device: String) =
        call("api/auth/login", buildJsonObject {
            put("username", user)
            put("password", password)
            put("device_name", device)
        })

    suspend fun pair(code: String, device: String) =
        call("api/auth/pair/exchange", buildJsonObject {
            put("code", code)
            put("device_name", device)
        })

    suspend fun logout() = call("api/auth/logout", buildJsonObject {})
    suspend fun manifest() = call("api/ui/manifest")
    suspend fun approvals() = wire.decodeFromJsonElement<List<Approval>>(call("api/approvals").getValue("approvals"))
    suspend fun accounts() = wire.decodeFromJsonElement<List<Account>>(call("$MAIL/accounts").getValue("accounts"))

    private fun segment(id: String) = id.also { require(validId(it)) }

    suspend fun resolve(id: String, approve: Boolean) =
        call("api/approvals/${segment(id)}/resolve", buildJsonObject {
            put("decision", if (approve) "approved" else "rejected")
        })

    suspend fun messages(account: String?, folder: MailFolder, term: String): List<MailEntity> {
        val result = call("$MAIL/messages", query = mapOf(
            "account_id" to account, "view" to folder.view,
            "limit" to "200", "q" to term.ifBlank { null },
        ))
        return wire.decodeFromJsonElement(result.getValue("messages"))
    }

    suspend fun detail(id: String, cachedDeleted: Boolean): Pair<MailEntity, MailBody> = withContext(Dispatchers.IO) {
        parseDetail(id, call("$MAIL/messages/${segment(id)}"), cachedDeleted)
    }

    suspend fun download(id: String, attachment: Attachment, directory: File): File = withContext(Dispatchers.IO) {
        val path = "$MAIL/messages/${segment(id)}/attachments/${segment(attachment.id)}"
        val url = origin.newBuilder().addPathSegments(path).build()
        client.newCall(request(url).build()).execute().use { response ->
            if (!response.isSuccessful) throw HttpFailure(response.code)
            val limit = 50L * 1024 * 1024
            val body = requireNotNull(response.body)
            require(body.contentLength() <= limit)
            check(directory.isDirectory || directory.mkdirs())
            val file = File.createTempFile("attachment-", ".bin", directory)
            try {
                file.outputStream().use { output ->
                    val input = body.byteStream()
                    val buffer = ByteArray(DEFAULT_BUFFER_SIZE)
                    var size = 0L
                    while (true) {
                        val count = input.read(buffer)
                        if (count < 0) break
                        size += count
                        require(size <= limit)
                        output.write(buffer, 0, count)
                    }
                }
                file
            } catch (e: Exception) {
                file.delete()
                throw e
            }
        }
    }

    suspend fun patch(id: String, change: MailChange) =
        call("$MAIL/messages/${segment(id)}", buildJsonObject {
            change.read?.let { put("is_read", it) }
            change.starred?.let { put("is_starred", it) }
            change.deleted?.let { put("is_deleted", it) }
            change.archived?.let { put("is_archived", it) }
        }, "PATCH")

    suspend fun send(account: String, recipients: Recipients, subject: String, body: String, reply: String?) =
        call("$MAIL/send", buildJsonObject {
            require((recipients.to + recipients.cc + recipients.bcc + subject + reply.orEmpty()).none { '\r' in it || '\n' in it })
            put("account_id", account)
            put("to", wire.encodeToJsonElement(recipients.to))
            put("cc", wire.encodeToJsonElement(recipients.cc))
            put("bcc", wire.encodeToJsonElement(recipients.bcc))
            put("subject", subject)
            put("body_plain", body)
            if (reply != null) put("in_reply_to", reply)
        })

    suspend fun remoteImages(urls: List<String>): Map<String, String> {
        val clean = urls.map(String::trim).filter(String::isNotEmpty).distinct().take(60)
        if (clean.isEmpty()) return emptyMap()
        val result = call("$MAIL/remote-images", buildJsonObject {
            put("urls", wire.encodeToJsonElement(clean))
        })
        val map = result.obj("images") ?: return emptyMap()
        return buildMap {
            for ((k, v) in map) {
                val uri = (v as? JsonPrimitive)?.contentOrNull
                if (uri != null && isSafeDataImageUri(uri)) put(k, uri)
            }
        }
    }
}

data class Recipients(val to: List<String>, val cc: List<String> = emptyList(), val bcc: List<String> = emptyList())

private val dropSubtreeTags = setOf(
    "script", "noscript", "iframe", "frame", "frameset", "object", "embed", "applet",
    "base", "meta", "link", "title", "audio", "video", "source", "track", "canvas",
    "svg", "math", "template", "portal", "input", "select", "option", "optgroup", "textarea",
)
private val allowedEmailTags = setOf(
    "a", "abbr", "address", "article", "aside", "b", "bdi", "bdo", "big", "blockquote", "br",
    "caption", "center", "cite", "code", "col", "colgroup", "dd", "del", "details", "dfn", "dir",
    "div", "dl", "dt", "em", "figcaption", "figure", "font", "footer", "h1", "h2", "h3", "h4",
    "h5", "h6", "header", "hr", "i", "img", "ins", "kbd", "li", "main", "mark", "nav", "ol",
    "p", "picture", "pre", "q", "s", "samp", "section", "small", "span", "strike", "strong",
    "style", "sub", "summary", "sup", "table", "tbody", "td", "tfoot", "th", "thead", "time",
    "tr", "tt", "u", "ul", "var", "wbr",
)
private val allowedGlobalAttrs = setOf(
    "id", "class", "title", "dir", "lang", "role", "align", "valign", "bgcolor", "background",
    "width", "height", "style",
)
private val allowedTagAttrs = mapOf(
    "a" to setOf("href", "name"),
    "img" to setOf("src", "alt", "border", "hspace", "vspace"),
    "table" to setOf("border", "cellpadding", "cellspacing", "rules", "frame", "summary"),
    "td" to setOf("colspan", "rowspan", "headers", "scope", "nowrap"),
    "th" to setOf("colspan", "rowspan", "headers", "scope", "nowrap"),
    "col" to setOf("span"),
    "colgroup" to setOf("span"),
    "font" to setOf("color", "face", "size"),
    "ol" to setOf("start", "type", "reversed"),
    "ul" to setOf("type"),
    "li" to setOf("value", "type"),
    "hr" to setOf("noshade", "size", "color"),
    "details" to setOf("open"),
)
private val dataImageRegex = Regex(
    """^data:image/(?:png|jpeg|jpg|gif|webp|avif|bmp|x-icon|vnd\.microsoft\.icon);base64,[A-Za-z0-9+/=\s]+$""",
    RegexOption.IGNORE_CASE,
)
private val cssCommentRegex = Regex("""/\*.*?\*/""", setOf(RegexOption.DOT_MATCHES_ALL))
private val cssImportRegex = Regex("""@import\b[^;]*;?""", RegexOption.IGNORE_CASE)
private val cssCharsetRegex = Regex("""@charset\b[^;]*;?""", RegexOption.IGNORE_CASE)
private val cssDangerRegex = Regex("""(?:expression\s*\(|behavior\s*:|-moz-binding\s*:|-webkit-binding\s*:|javascript\s*:|vbscript\s*:)""", RegexOption.IGNORE_CASE)
private val cssFixedRegex = Regex("""\bposition\s*:\s*fixed\b""", RegexOption.IGNORE_CASE)
private val cssCloseStyleRegex = Regex("""</style""", RegexOption.IGNORE_CASE)
internal val cssUrlRegex = Regex("""url\(\s*['"]?([^)'"]+)['"]?\s*\)""", RegexOption.IGNORE_CASE)

internal fun isSafeDataImageUri(raw: String): Boolean = dataImageRegex.matches(raw.trim())

internal fun isSafeLinkUri(raw: String): Boolean {
    val s = raw.trim()
    if (s.isEmpty()) return false
    if (s.startsWith("#")) return true
    val lower = s.lowercase()
    return lower.startsWith("http://") || lower.startsWith("https://") || lower.startsWith("mailto:")
}

internal fun isSafeImageUri(raw: String): Boolean {
    val s = raw.trim()
    if (s.isEmpty()) return false
    if (isSafeDataImageUri(s)) return true
    val lower = s.lowercase()
    return lower.startsWith("http://") || lower.startsWith("https://")
}

private fun sanitizeCss(css: String, inline: Boolean): String {
    if (css.isBlank()) return ""
    var out = cssCommentRegex.replace(css, "")
    out = cssCloseStyleRegex.replace(out, "")
    out = cssImportRegex.replace(out, "")
    out = cssCharsetRegex.replace(out, "")
    out = cssFixedRegex.replace(out, "position:static")
    if (cssDangerRegex.containsMatchIn(out)) {
        out = if (inline) {
            out.split(';').map(String::trim).filter { it.isNotEmpty() && !cssDangerRegex.containsMatchIn(it) }.joinToString("; ")
        } else {
            cssDangerRegex.replace(out, "invalid:")
        }
    }
    out = cssUrlRegex.replace(out) { m ->
        val rawUrl = m.groupValues[1].trim()
        if (isSafeImageUri(rawUrl)) """url("${rawUrl.replace("\"", "%22")}")""" else "none"
    }
    return out.trim()
}

fun sanitizeEmailHtml(rawHtml: String): String {
    if (rawHtml.isBlank()) return ""
    val doc: Document = Jsoup.parse(rawHtml.take(2_000_000))
    doc.outputSettings().prettyPrint(false)

    val styles = mutableListOf<String>()
    for (st in doc.head().select("style")) {
        val cleaned = sanitizeCss(st.data(), inline = false)
        if (cleaned.isNotEmpty()) styles.add(cleaned)
    }

    val body = doc.body()
    fun cleanTree(parent: Element) {
        for (child in parent.children().toList()) {
            val tag = child.normalName()
            if (tag in dropSubtreeTags) {
                child.remove()
                continue
            }
            if (tag == "style") {
                val cleaned = sanitizeCss(child.data(), inline = false)
                if (cleaned.isEmpty()) child.remove() else child.text(cleaned)
                continue
            }
            cleanTree(child)
            if (tag !in allowedEmailTags) {
                child.unwrap()
                continue
            }
            val perTag = allowedTagAttrs[tag].orEmpty()
            for (attr in child.attributes().asList().toList()) {
                val key = attr.key.lowercase()
                if (key.startsWith("on") || (key !in allowedGlobalAttrs && key !in perTag)) {
                    child.removeAttr(attr.key)
                    continue
                }
                val value = attr.value.trim()
                when (key) {
                    "style" -> {
                        val cleaned = sanitizeCss(value, inline = true)
                        if (cleaned.isEmpty()) child.removeAttr(attr.key) else child.attr(attr.key, cleaned)
                    }
                    "href" -> if (!isSafeLinkUri(value)) child.removeAttr(attr.key) else child.attr(attr.key, value)
                    "src", "background" -> if (!isSafeImageUri(value)) child.removeAttr(attr.key) else child.attr(attr.key, value)
                }
            }
        }
    }
    cleanTree(body)

    val headStyles = styles.joinToString("") { "<style>$it</style>" }
    return (headStyles + body.html()).trim()
}

fun parseDetail(id: String, result: JsonObject, cachedDeleted: Boolean = false): Pair<MailEntity, MailBody> {
    val decoded = wire.decodeFromJsonElement<MailEntity>(result)
    // Older mail modules accept is_deleted on PATCH but omit it on GET.
    val message = if (cachedDeleted && "is_deleted" !in result) decoded.copy(deleted = true) else decoded
    require(message.id == id)
    val html = result.string("body_html")?.takeIf { it.isNotBlank() }?.let {
        sanitizeEmailHtml(it).takeIf(String::isNotBlank)
    }
    val plain = result.string("body_plain").orEmpty().ifBlank {
        html?.let {
            val frag = Jsoup.parseBodyFragment(it)
            frag.select("style").remove()
            frag.body().wholeText().trim()
        }.orEmpty()
    }
    val auth = result.obj("auth_results")?.let { fields ->
        listOf("spf", "dkim", "dmarc").joinToString(" · ") {
            it.uppercase() + " " + when (val value = fields.string(it)) {
                "true" -> "pass"
                "false" -> "fail"
                null, "" -> "unknown"
                else -> value
            }
        }
    }
    val attachments = (result["attachments"] as? JsonArray).orEmpty().mapNotNull { item ->
        runCatching { wire.decodeFromJsonElement<Attachment>(item) }.getOrNull()
            ?.takeIf { validId(it.id) && it.size >= 0 }
    }
    val cc = result.strings("cc_addrs")
    val body = if (plain.length > 400_000) plain.take(400_000) + "\n[Message truncated]" else plain
    return message to MailBody(id, body, result.string("message_id_hdr"), result.obj("enrichment")?.toString(),
        auth, html, cc, attachments)
}

fun JsonObject.strings(name: String) = (get(name) as? JsonArray).orEmpty()
    .mapNotNull { (it as? JsonPrimitive)?.contentOrNull?.takeIf(String::isNotBlank) }

fun validId(value: String) = value.matches(Regex("[a-zA-Z0-9_-]{1,128}"))

fun JsonObject.providerLabel() = when (string("provider")) {
    "ollama" -> "Ollama (Local)"
    "openai" -> "OpenAI (Cloud)"
    else -> "LLM Sorter"
}

data class Insight(
    val suspicious: Boolean = false,
    val category: String? = null,
    val labels: List<String> = emptyList(),
    val summary: String? = null,
    val carrier: String? = null,
    val tracking: String? = null,
    val amount: String? = null,
    val appointment: JsonObject? = null,
)

fun JsonObject.insight(): Insight {
    if (string("possible_prompt_injection") == "true") return Insight(suspicious = true)
    val fields = obj("extracted") ?: obj("extraction")
    return Insight(category = string("category"), labels = strings("labels"), summary = string("summary"),
        carrier = fields?.string("carrier"), tracking = fields?.string("tracking_number"),
        amount = fields?.string("invoice_amount"), appointment = fields?.obj("appointment"))
}
