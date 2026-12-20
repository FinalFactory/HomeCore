package de.homecore.app

import androidx.activity.ComponentActivity
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import de.homecore.app.data.*
import de.homecore.app.ui.screens.ApprovalsScreen
import de.homecore.app.ui.screens.MailDetailScreen
import de.homecore.app.ui.theme.*
import java.util.UUID
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import org.junit.*
import org.junit.Assert.*

class OfflineMailTest {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()
    private lateinit var session: Session

    @Before fun seed() {
        val app = compose.activity.application as HomeCore
        session = Session(app, "https://127.0.0.1:1", "fixture", "fixture", UUID.randomUUID().toString())
        runBlocking {
            session.dao.replaceAccounts((1..30).map { Account("$it", "inbox$it@example.org") })
            val row = MailEntity("m1", "1", "inbox1@example.org", "sender@example.org",
                subject = "Order", received = "2026-01-01T10:00:00Z")
            session.dao.upsert(listOf(row, row.copy(id = "m2", subject = "Another")))
            session.dao.saveExtraction(Extraction("m1", "Date · Tomorrow"))
            session.dao.save(MailBody("m1", "Brennholz delivery", "header", null))
            session.dao.upsert(listOf(row.copy(read = true)))
        }
    }

    @After fun close() { runBlocking { session.close() } }

    @Test fun literalSearchArchiveAndAccountIsolation() = runBlocking {
        suspend fun results(q: String, archive: Boolean = false, account: String? = null) =
            session.dao.search(account, archive, q, emptyList()).first()
        assertTrue(results("%").isEmpty())
        assertTrue(results("Holz", account = "2").isEmpty())
        assertTrue(results("Holz").single().read)
        session.dao.flags("m1", false, true)
        assertTrue(results("Holz").isEmpty())
        assertFalse(results("Holz", archive = true).single().read)
        session.dao.replaceAccounts(emptyList())
        assertNull(session.dao.body("m1").first())
    }

    @Test fun persistedAnalysisReplacesLiveFieldsAndShowsMessageAuthentication() {
        runBlocking {
            val message = requireNotNull(session.dao.message("m1").first())
            session.dao.saveDetail(message, MailBody("m1", "Body", null,
                """{"provider":"openai","model":"test-model","category":"appointment","summary":"Checkup"}""",
                "SPF pass · DKIM fail · DMARC unknown"))
        }
        compose.setContent {
            HomeCoreTheme(HomeCoreSkin()) { MailDetailScreen(session, "m1", emptyList()) {} }
        }
        compose.waitUntil(10_000) { compose.onAllNodesWithText("Checkup").fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("OpenAI (Cloud)").assertExists()
        compose.onNodeWithText("test-model").assertExists()
        compose.onNodeWithText("SPF pass · DKIM fail · DMARC unknown").assertExists()
    }

    @Test fun appointmentPreviewBeforeApproval() {
        val proposal = Approval("a", "core.llm-sorter", "Review", status = "pending",
            actionType = "calendar.create_event", payload = wire.parseToJsonElement(
                """{"title":"Dentist","location":"Bonn","start_iso":"2027-01-05T13:00:00Z","end_iso":"2027-01-05T14:00:00Z"}"""))
        compose.setContent {
            HomeCoreTheme(HomeCoreSkin()) { ApprovalsScreen(session, listOf(proposal), null) }
        }
        compose.onNodeWithText("Title · Dentist").assertExists()
        compose.onNodeWithText("Location · Bonn").assertExists()
        compose.onNodeWithText("Starts · ", substring = true).assertExists()
        compose.onNodeWithText("Ends · ", substring = true).assertExists()
        compose.onNodeWithText("Approve").assertIsEnabled()
    }

    @Test fun searchReadAndReplyWithoutNetwork() {
        compose.setContent {
            HomeCoreApp(compose.activity.application as HomeCore, session, null) {}
        }
        fun await(text: String) {
            compose.waitUntil(10_000) { compose.onAllNodesWithText(text).fetchSemanticsNodes().isNotEmpty() }
        }
        await("All 30 accounts")
        await("Another")
        compose.onNode(hasSetTextAction()).performTextInput("Holz")
        compose.waitUntil(10_000) { compose.onAllNodesWithText("Another").fetchSemanticsNodes().isEmpty() }
        await("Order")
        compose.onNodeWithText("Order").performClick()
        await("Brennholz delivery")
        compose.onNodeWithText("Date · Tomorrow").assertExists()
        compose.onNodeWithText("Reply").performScrollTo().performClick()
        await("Re: Order")
        compose.onNodeWithText("> Brennholz delivery", substring = true).assertExists()
        compose.onNode(hasSetTextAction() and hasText("sender@example.org")).assertExists()
        compose.onNodeWithText("From: inbox1@example.org ▾").assertExists()
    }
}
