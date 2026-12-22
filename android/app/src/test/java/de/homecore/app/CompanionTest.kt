package de.homecore.app

import de.homecore.app.data.*
import de.homecore.app.push.*
import de.homecore.app.ui.screens.*
import de.homecore.app.ui.theme.HomeCoreSkin
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.*
import org.junit.Test

class CompanionTest {
    private fun json(raw: String) = wire.parseToJsonElement(raw).jsonObject

    @Test fun pairingUsesHttpsAndPreservesPortsAndLeadingZeros() {
        val link = requireNotNull(Pairing.parse(" homecore-pair://mail.example.org:8443?code=00ab-Cd23 "))
        assertEquals("https://mail.example.org:8443/", link.origin.toString())
        assertEquals("00ABCD23", link.code)
        assertEquals("00ABCD23", Pairing.normalize("00abCd23"))
        assertEquals("https://[::1]/", Pairing.parse("homecore-pair://[::1]/?code=abcdefgh")?.origin.toString())
    }

    @Test fun rejectsAmbiguousPairingLinks() {
        listOf(null, "https://example.org?code=12345678", "homecore-pair://user@example.org?code=12345678",
            "homecore-pair://example.org/login?code=12345678", "homecore-pair://example.org?code=12345678#token",
            "homecore-pair://example.org?code=12345678&code=87654321", "homecore-pair://example.org?code=a",
            "homecore-pair://example.org:65536?code=12345678", "homecore-pair://example.org?code=1234%2F5678",
            "homecore-pair://example.org?code=12345-678").forEach { assertNull(it, Pairing.parse(it)) }
    }

    @Test fun detectsContextualCodesAndRejectsUnrelatedNumbers() {
        assertEquals("0012", VerificationCode.find("Your PIN is 0012"))
        assertEquals("12345678", VerificationCode.find("12345678 is your verification code"))
        assertEquals("456123", VerificationCode.find("Order 123456. Sicherheitscode: 456-123"))
        assertEquals("12345", VerificationCode.find("One-time password\n12345"))
        assertNull(VerificationCode.find("Invoice 12345678"))
        assertNull(VerificationCode.find("Code: 123456789"))
        assertNull(VerificationCode.find("OTP 987"))
    }

    @Test fun checksNotificationTitleAndKeepsActionsSpecificToMail() {
        fun push(link: String) = PushPayloadParser.parse(json("""{"event":"notify.push","data":{
            "title":"Login code 4567","body":"Sign in","deep_link":"$link"}}"""), "me")
        assertEquals("4567", push("homecore://mail/msg/42")?.code)
        assertNull(push("homecore://approvals/42")?.code)
        assertEquals("approval/42", push("homecore://approvals/42")?.tag)
    }

    @Test fun folderMappingMatchesCoreViews() {
        assertEquals(mapOf("Inbox" to "inbox", "Starred" to "starred", "Sent" to "sent",
            "Archive" to "archived", "Trash" to "trash", "All mail" to "all"),
            MailFolder.entries.associate { it.title to it.view })
    }

    private val raw = """"id":"m1","account_id":"a1","account_email":"me@example.org",
        "from_addr":"sender@example.org","received_at":"2026-01-02T03:04:05Z","subject":"Re: Test",
        "to_addrs":["me@example.org","other@example.org"],"cc_addrs":["OTHER@example.org","cc@example.org"]"""

    @Test fun detailParsesFlagsAttachmentsAndInsightAndDropsActiveContent() {
        val (message, body) = parseDetail("m1", json("""{$raw,"is_starred":true,"is_deleted":true,
            "folder":"SENT","labels":["receipts"],"body_html":"<style>@import url('https://evil.invalid/a.css'); .box{color:#111;position:fixed}</style><b onclick='bad' style='font-family:Arial'>Hello</b><script>bad</script><img src='https://cdn.example.org/pic.png' onerror='bad'><a href='https://example.org'>Link</a><a href='javascript:alert(1)'>BadLink</a><iframe src='bad'></iframe>",
            "attachments":[{"id":"f1","filename":"Bill.pdf","content_type":"application/pdf","size_bytes":4100},
                {"id":"../unsafe"},{"id":"f2","size_bytes":-1}],
            "enrichment":{"summary":"Package","category":"shipping","labels":["order"],
                "extracted":{"carrier":"DHL","tracking_number":"000123","invoice_amount":19.95}}
        }"""))
        assertTrue(message.starred && message.deleted)
        assertEquals("SENT", message.folder)
        assertEquals(listOf("receipts"), message.labels)
        assertEquals("HelloLinkBadLink", body.plain.trim())
        val cleaned = requireNotNull(body.html)
        assertTrue(cleaned.contains("<style>"))
        assertTrue(cleaned.contains("font-family:Arial"))
        assertTrue(cleaned.contains("position:static"))
        assertTrue(cleaned.contains("https://cdn.example.org/pic.png"))
        assertTrue(cleaned.contains("""href="https://example.org""""))
        assertFalse(cleaned.contains("<script"))
        assertFalse(cleaned.contains("<iframe"))
        assertFalse(cleaned.contains("onclick"))
        assertFalse(cleaned.contains("onerror"))
        assertFalse(cleaned.contains("@import"))
        assertFalse(cleaned.contains("javascript:"))
        assertEquals(Attachment("f1", "Bill.pdf", "application/pdf", 4100), body.attachments.single())
        val converters = MailConverters()
        assertEquals(body.attachments, converters.parseAttachments(converters.attachments(body.attachments)))
        val insight = json(requireNotNull(body.extraction)).insight()
        assertEquals(Insight(false, "shipping", listOf("order"), "Package", "DHL", "000123", "19.95"), insight)
    }

    @Test fun detailKeepsLocalTrashFlagOnlyWhenOlderCoreOmitsIt() {
        assertTrue(parseDetail("m1", json("""{$raw}"""), cachedDeleted = true).first.deleted)
        assertFalse(parseDetail("m1", json("""{$raw,"is_deleted":false}"""), cachedDeleted = true).first.deleted)
    }

    @Test fun detailAllowsNullArraysAndWithholdsSuspiciousExtraction() {
        val (message, body) = parseDetail("m1", json("""{$raw,"labels":null,"attachments":null}"""))
        assertTrue(message.labels.isEmpty() && body.attachments.isEmpty())
        assertEquals(Insight(suspicious = true), json("""{"possible_prompt_injection":true,
            "labels":["hidden"],"extracted":{"tracking_number":"hidden"}}""").insight())
    }

    @Test fun replyAllDeduplicatesAndForwardDoesNotLeakRecipientsOrThread() {
        val (message, body) = parseDetail("m1", json("""{$raw,"message_id_hdr":"hdr","body_plain":"one\ntwo"}"""))
        val reply = draft(ComposeMode.ReplyAll, message, body)
        assertEquals("Re: Test", reply.subject)
        assertEquals("hdr", reply.replyHeader)
        assertEquals(Recipients(listOf(message.sender), listOf("other@example.org", "cc@example.org")), reply.recipients)
        assertTrue(reply.body.endsWith("> one\n> two"))
        assertTrue(draft(ComposeMode.Reply, message, body).recipients.cc.isEmpty())
        val forward = draft(ComposeMode.Forward, message, body)
        assertEquals("Fwd: Re: Test", forward.subject)
        assertNull(forward.replyHeader)
        assertEquals(Recipients(emptyList()), forward.recipients)
    }

    @Test fun modulesKeepSettingsSeparateAndRejectForeignTargets() {
        val menu = moduleMenu(json("""{"nav":[{"module_id":"core.mail","label":"Mail","path":"/m/core.mail/ui/"},
            {"module_id":"core.mail","label":"Invalid","path":"/m/core.other/ui/"}],
            "settings_sections":[{"module_id":"core.mail","label":"Mail","path":"/m/core.mail/ui/?view=settings"},
            {"module_id":"core.other","label":"External","path":"//example.org/"}]}"""), serverOrigin("https://localhost"))
        assertEquals("/m/core.mail/ui/", menu.navigation.single().path)
        assertEquals("/m/core.mail/ui/?view=settings", menu.settings.single().path)
        val message = json(HomeCoreSkin().skinMessage())
        assertEquals("homecore:skin", message.string("type"))
        assertEquals("#55d39a", message.obj("vars")?.string("--accent"))
    }

    @Test fun emailCanvasDetectsDarkSelfStyledAndLightFullBleedContainers() {
        val darkMail = prepareEmailForWebView(
            """<div style="display:none;max-height:0;overflow:hidden">Preheader</div>
               <table width="100%" style="background:#0e1113;padding:24px"><tr><td><h1>Confirm</h1></td></tr></table>""",
            emptyMap(),
        )
        assertEquals("#0e1113", darkMail.outerBg?.css)
        assertEquals(true, darkMail.outerBg?.isDark)
        assertTrue(darkMail.isFullWidthTable)
        assertTrue(darkMail.hasOuterPadding)

        val lightNewsletter = prepareEmailForWebView(
            """<style>body { background-color: rgb(244, 245, 247); }</style><div><p>Hello</p></div>""",
            emptyMap(),
        )
        assertEquals("#f4f5f7", lightNewsletter.outerBg?.css)
        assertEquals(false, lightNewsletter.outerBg?.isDark)

        val outlookRich = prepareEmailForWebView(
            """<div style="font-family:Arial;color:#222">Hi there</div>""",
            emptyMap(),
        )
        assertNull(outlookRich.outerBg)
        assertTrue(outlookRich.hasRichLayout)
        assertFalse(outlookRich.hasOuterPadding)
        assertFalse(outlookRich.isFullWidthTable)

        val plainRich = prepareEmailForWebView("<p>Hello world</p>", emptyMap())
        assertNull(plainRich.outerBg)
        assertFalse(plainRich.hasRichLayout)
    }
}
