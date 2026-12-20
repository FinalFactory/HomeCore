package de.homecore.app.push

import de.homecore.app.data.*
import kotlinx.serialization.json.*

sealed interface Destination {
    data class Calendar(val id: String) : Destination
    data class Mail(val id: String) : Destination
    data class Approvals(val id: String? = null) : Destination
}

object DeepLinkParser {
    fun parse(link: String?): Destination? {
        if (link == null) return null
        val calendar = "homecore://calendar/event/"
        val mail = "homecore://mail/msg/"
        val approvals = "homecore://approvals"
        return when {
            link.startsWith(calendar) -> link.removePrefix(calendar).takeIf(::validId)?.let(Destination::Calendar)
            link.startsWith(mail) -> link.removePrefix(mail).takeIf(::validId)?.let(Destination::Mail)
            link == approvals -> Destination.Approvals()
            link.startsWith("$approvals/") ->
                link.removePrefix("$approvals/").takeIf(::validId)?.let(Destination::Approvals)
            else -> null
        }
    }
}

data class Push(
    val destination: Destination,
    val title: String,
    val body: String,
    val code: String? = null,
    val high: Boolean = false,
    val account: String? = null,
) {
    val tag get() = when (destination) {
        is Destination.Calendar -> "calendar/${destination.id}"
        is Destination.Mail -> "mail/${destination.id}"
        is Destination.Approvals -> "approval/${destination.id}"
    }
    val channel get() = when {
        destination is Destination.Calendar -> "calendar"
        destination is Destination.Approvals -> "approvals"
        code != null || high -> "mail_high_2fa"
        else -> "mail_normal"
    }
}

object VerificationCode {
    private const val digits = """(?<![\p{L}\d])(\d{3}[ -]\d{3}|\d{4,8})(?![\p{L}\d])"""
    private const val hint = """\b(?:code|2fa|otp|passcode|verification|pin|sicherheitscode|bestätigungscode|anmeldecode|einmalpasswort|one.time password)\b"""
    private val explicit = Regex(digits)
    private val after = Regex("""$hint[^\d]{0,40}?$digits""", RegexOption.IGNORE_CASE)
    private val before = Regex("""$digits[^\d]{0,40}?$hint""", RegexOption.IGNORE_CASE)

    fun find(text: String, provided: String? = null): String? {
        val match = provided?.let(explicit::matchEntire) ?: after.find(text) ?: before.find(text)
        return match?.groupValues?.get(1)?.filter(Char::isDigit)
    }
}

object PushPayloadParser {
    fun parse(frame: JsonObject, user: String): Push? {
        val data = frame.obj("data") ?: return null
        val p = data.obj("payload") ?: data
        val target = p.string("user_id")
        if (!target.isNullOrEmpty() && target != user) return null
        val meta = p.obj("meta")
        val dest = when (frame.string("event")) {
            "approvals.created" -> p.string("approval_id")?.takeIf(::validId)?.let(Destination::Approvals)
            "mail.received" -> p.string("message_id")?.takeIf(::validId)?.let(Destination::Mail)
            "notify.push" -> if (p.containsKey("deep_link")) DeepLinkParser.parse(p.string("deep_link"))
                else meta?.string("msg_id")?.takeIf(::validId)?.let(Destination::Mail)
            else -> null
        } ?: return null
        val title = p.string("title") ?: p.string("from") ?: "HomeCore"
        val body = p.string("body") ?: p.string("description") ?: p.string("subject").orEmpty()
        val text = "$title\n$body ${p.string("snippet").orEmpty()}".take(1024)
        val high = p.string("priority") == "high"
        val code = if (dest is Destination.Mail) {
            VerificationCode.find(text, meta?.string("code") ?: meta?.string("otp") ?: p.string("code"))
        } else null
        return Push(dest, title, body, code, high, meta?.string("account") ?: p.string("account_addr"))
    }
}
