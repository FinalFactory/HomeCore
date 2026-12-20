package de.homecore.app

import de.homecore.app.data.*
import de.homecore.app.push.*
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.*
import org.junit.Test

class PushPayloadParserTest {
    @Test fun formatsEnrichedAppointmentWithoutNullFields() {
        val payload = wire.parseToJsonElement("""{"summary":"Dentist","extracted":{
            "carrier":null,"appointment":{"location":"Bonn","start_iso":"2027-01-05"}}}""").jsonObject
        val insight = payload.insight()
        assertEquals("Dentist", insight.summary)
        assertNull(insight.carrier)
        assertEquals("Bonn", insight.appointment?.string("location"))
        assertEquals("2027-01-05", insight.appointment?.string("start_iso"))
    }

    @Test fun summaryWithoutFieldsIsStillUseful() {
        assertEquals("Visit", wire.parseToJsonElement("""{"summary":"Visit"}""").jsonObject.insight().summary)
    }

    @Test fun identifiesProvidersAndSuppressesSuspiciousFields() {
        fun fields(json: String) = wire.parseToJsonElement(json).jsonObject
        assertEquals("OpenAI (Cloud)", fields("""{"provider":"openai"}""").providerLabel())
        assertEquals("Ollama (Local)", fields("""{"provider":"ollama"}""").providerLabel())
        assertEquals("LLM Sorter", fields("{}").providerLabel())
        assertNull(fields("""{"possible_prompt_injection":true,"summary":"ignored"}""").insight().summary)
    }

    @Test fun decodesApprovalPayload() {
        val item = wire.decodeFromString<Approval>("""{"module_id":"core.llm-sorter","id":"a","title":"Review",
            "status":"pending","action_type":"calendar.create_event","payload":{"title":"Visit"}}""")
        assertEquals("calendar.create_event", item.actionType)
        assertEquals("Visit", item.payload?.jsonObject?.string("title"))
    }

    private fun parse(text: String) = PushPayloadParser.parse(wire.parseToJsonElement(text).jsonObject, "user1")

    @Test fun acceptsCoreEnvelopeWithGroupedLoginCode() {
        val push = parse("""{"event":"notify.push","data":{"id":"envelope","payload":{
          "body":"Login code 482 916","deep_link":"homecore://mail/msg/99","priority":"high",
          "meta":{"account":"test@example.org","msg_id":"99"}}}}""")!!
        assertEquals("482916", push.code)
        assertEquals("mail_high_2fa", push.channel)
        assertEquals("mail/99", push.tag)
        assertEquals("test@example.org", push.account)
    }

    @Test fun parsesMailAndIgnoresUnrelatedNumbers() {
        val push = parse("""{"event":"mail.received","data":{"payload":{"message_id":"abc",
            "from":"Shop","subject":"Order 123456"}}}""")!!
        assertNull(push.code)
        assertEquals("mail_normal", push.channel)
        assertEquals(Destination.Mail("abc"), push.destination)
    }

    @Test fun preservesApprovalIdDespiteNestedActionPayload() {
        val push = parse("""{"event":"approvals.created","data":{"payload":{
            "approval_id":"a-1","title":"Add event","payload":{"id":"ignored"}}}}""")!!
        assertEquals("approvals", push.channel)
        assertEquals(Destination.Approvals("a-1"), push.destination)
    }

    @Test fun rejectsMisdirectedAndMalformedFrames() {
        assertNull(parse("""{"event":"notify.push","data":{"user_id":"user2","deep_link":"homecore://mail/msg/2"}}"""))
        assertNull(parse("""{"event":"notify.push","data":{"deep_link":"https://evil.test"}}"""))
        assertNull(parse("""{"event":"unknown","data":{"message_id":"abc"}}"""))
        assertNull(parse("""{"event":"approvals.created","data":{"payload":[]}}"""))
    }
}
