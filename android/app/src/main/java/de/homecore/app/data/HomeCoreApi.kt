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
import org.jsoup.safety.Safelist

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
}

data class Recipients(val to: List<String>, val cc: List<String> = emptyList(), val bcc: List<String> = emptyList())

// Only structural markup survives. No attributes, URLs, external resources or author styles.
private val readerTags = Safelist.none().addTags(
    "p", "div", "span", "br", "hr", "strong", "b", "em", "i", "u", "s", "blockquote", "pre", "code",
    "ul", "ol", "li", "h1", "h2", "h3", "h4", "h5", "h6", "table", "tbody", "thead", "tr", "td", "th", "a"
)

fun parseDetail(id: String, result: JsonObject, cachedDeleted: Boolean = false): Pair<MailEntity, MailBody> {
    val decoded = wire.decodeFromJsonElement<MailEntity>(result)
    // Older mail modules accept is_deleted on PATCH but omit it on GET.
    val message = if (cachedDeleted && "is_deleted" !in result) decoded.copy(deleted = true) else decoded
    require(message.id == id)
    val html = result.string("body_html")?.takeIf { it.isNotBlank() }?.let {
        Jsoup.clean(it.take(400_000), readerTags).takeIf(String::isNotBlank)
    }
    val plain = result.string("body_plain").orEmpty().ifBlank {
        html?.let { Jsoup.parseBodyFragment(it).body().wholeText() }.orEmpty()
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
