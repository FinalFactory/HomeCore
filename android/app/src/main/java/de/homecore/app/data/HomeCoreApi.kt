package de.homecore.app.data

import android.text.Html
import java.io.IOException
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.*
import okhttp3.*
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody

val wire = Json { ignoreUnknownKeys = true }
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

class HttpFailure(val status: Int) : IOException("HomeCore returned HTTP $status")

class HomeCoreApi(val origin: HttpUrl, private val token: String? = null) {
    companion object {
        private val client = OkHttpClient.Builder()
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
        client.newCall(request(url).method(method, payload).build()).execute().use {
            if (!it.isSuccessful) throw HttpFailure(it.code)
            wire.parseToJsonElement(it.body!!.string()).jsonObject
        }
    }

    suspend fun login(user: String, password: String, device: String) =
        call("api/auth/login", buildJsonObject {
            put("username", user)
            put("password", password)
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

    suspend fun messages(account: String?, archived: Boolean, term: String): List<MailEntity> {
        val result = call("$MAIL/messages", query = mapOf(
            "account_id" to account, "view" to if (archived) "archived" else "inbox",
            "limit" to "200", "q" to term.ifBlank { null },
        ))
        return wire.decodeFromJsonElement(result.getValue("messages"))
    }

    suspend fun detail(id: String): Pair<MailEntity, MailBody> {
        val result = call("$MAIL/messages/${segment(id)}")
        val message = wire.decodeFromJsonElement<MailEntity>(result)
        require(message.id == id)
        // Never render untrusted mail as a WebView, load images or retain clickable spans.
        val plain = result.string("body_plain").orEmpty().ifBlank {
            Html.fromHtml(result.string("body_html").orEmpty(), Html.FROM_HTML_MODE_COMPACT).toString()
        }
        val extraction = result.obj("enrichment")?.toString()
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
        val body = if (plain.length > 400_000) plain.take(400_000) + "\n[Message truncated]" else plain
        return message to MailBody(id, body, result.string("message_id_hdr"), extraction, auth)
    }

    suspend fun patch(id: String, read: Boolean?, archive: Boolean?) =
        call("$MAIL/messages/${segment(id)}", buildJsonObject {
            read?.let { put("is_read", it) }
            archive?.let { put("is_archived", it) }
        }, "PATCH")

    suspend fun send(account: String, to: List<String>, subject: String, body: String, reply: String?) =
        call("$MAIL/send", buildJsonObject {
            require((to + subject + reply.orEmpty()).none { '\r' in it || '\n' in it })
            put("account_id", account)
            put("to", JsonArray(to.map(::JsonPrimitive)))
            put("subject", subject)
            put("body_plain", body)
            if (reply != null) put("in_reply_to", reply)
        })
}

fun validId(value: String) = value.matches(Regex("[a-zA-Z0-9_-]{1,128}"))

fun JsonObject.providerLabel() = when (string("provider")) {
    "ollama" -> "Ollama (Local)"
    "openai" -> "OpenAI (Cloud)"
    else -> "LLM Sorter"
}

fun JsonObject.extractionText(): String? {
    if (string("possible_prompt_injection") == "true") return null
    val fields = obj("extracted") ?: obj("extraction") ?: emptyMap()
    return buildList {
        string("summary")?.takeIf(String::isNotBlank)?.let { add(it) }
        fun field(name: String, value: JsonElement) {
            if (value is JsonPrimitive && value !is JsonNull) {
                add("${name.replace('_', ' ')} · ${value.content}")
            }
        }
        fields.forEach { (name, value) ->
            if (value is JsonObject) value.forEach { (k, v) -> field(k, v) }
            else field(name, value)
        }
    }.joinToString("\n").take(8000).ifBlank { null }
}
