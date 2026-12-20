package de.homecore.app

import android.content.Context
import androidx.activity.ComponentActivity
import androidx.test.platform.app.InstrumentationRegistry
import org.json.JSONObject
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

    @Test fun migrationKeepsCachedBodyAndFlags() = runBlocking {
        val app = compose.activity.application as HomeCore
        val key = UUID.randomUUID().toString()
        val assets = InstrumentationRegistry.getInstrumentation().context.assets
        val schema = assets.open("de.homecore.app.data.HomeCoreDatabase/2.json")
            .bufferedReader().use { JSONObject(it.readText()) }
        val tables = schema.getJSONObject("database").getJSONArray("entities")
        app.openOrCreateDatabase("mail-$key.db", Context.MODE_PRIVATE, null).use { db ->
            for (i in 0 until tables.length()) {
                val entity = tables.getJSONObject(i)
                db.execSQL(entity.getString("createSql").replace("\${TABLE_NAME}", entity.getString("tableName")))
            }
            db.execSQL("INSERT INTO MailBody (id, plain) VALUES ('old', 'Cached')")
            db.execSQL("""INSERT INTO MailEntity VALUES
                ('old','1','me@example.org','sender@example.org','','Test','','2026-01-01',1,1,'INBOX',0)""")
            db.version = 2
        }
        val migrated = Session(app, "https://127.0.0.1:1", "fixture", "fixture", key)
        try {
            val body = requireNotNull(migrated.dao.body("old").first())
            val row = requireNotNull(migrated.dao.message("old").first())
            assertTrue(row.archived && row.read && !row.starred && !row.deleted && row.labels.isEmpty())
            assertEquals("Cached", body.plain)
            assertTrue(body.attachments.isEmpty() && body.cc.isEmpty())
        } finally {
            migrated.close()
        }
    }

    @Test fun literalSearchArchiveAndAccountIsolation() = runBlocking {
        suspend fun results(q: String, archive: Boolean = false, account: String? = null) =
            session.dao.search(account, (if (archive) MailFolder.Archive else MailFolder.Inbox).view, q, emptyList()).first()
        assertTrue(results("%").isEmpty())
        assertTrue(results("Holz", account = "2").isEmpty())
        assertTrue(results("Holz").single().read)
        session.dao.flags("m1", false, true, null, null)
        assertTrue(results("Holz").isEmpty())
        assertFalse(results("Holz", archive = true).single().read)
        session.dao.replaceAccounts(emptyList())
        assertNull(session.dao.body("m1").first())
    }

    @Test fun foldersAndFlagsStayConsistentAcrossCachedViews() = runBlocking {
        val dao = session.dao
        val row = requireNotNull(dao.message("m1").first())
        dao.upsert(listOf(row.copy(id = "sent", folder = "SENT"), row.copy(id = "trashed", deleted = true,
            starred = true, archived = true), row.copy(id = "saved", archived = true, starred = true)))
        suspend fun ids(folder: MailFolder) = dao.search(null, folder.view, "", emptyList()).first().map { it.id }.toSet()
        assertEquals(setOf("m1", "m2"), ids(MailFolder.Inbox))
        assertEquals(setOf("saved"), ids(MailFolder.Starred))
        assertEquals(setOf("saved"), ids(MailFolder.Archive))
        assertEquals(setOf("trashed"), ids(MailFolder.Trash))
        assertEquals(setOf("sent"), ids(MailFolder.Sent))
        assertEquals(setOf("m1", "m2", "saved", "sent"), ids(MailFolder.All))
        dao.flags("trashed", null, null, null, false)
        assertTrue(ids(MailFolder.Trash).isEmpty())
        assertEquals(setOf("saved", "trashed"), ids(MailFolder.Starred))
    }

    @Test fun pairingDefaultsToCodeAndAcceptsPastedLink() {
        compose.setContent { HomeCoreApp(compose.activity.application as HomeCore, null, null) {} }
        compose.onNodeWithText("Pair device").assertIsNotEnabled()
        compose.onNode(hasSetTextAction() and hasText("Pairing code or link"))
            .performTextInput("homecore-pair://mail.example.org:8443?code=AB12-CD34")
        compose.onNodeWithText("https://mail.example.org:8443/").assertExists()
        compose.onNodeWithText("AB12CD34").assertExists()
        compose.onNodeWithText("Pair device").assertIsEnabled()
        compose.onNodeWithText("Password").performClick()
        compose.onNodeWithText("Username").assertExists()
        compose.onNodeWithText("Sign in").assertIsNotEnabled()
    }

    @Test fun readerOffersPlainTextAttachmentsAndCodeOffline() {
        runBlocking {
            session.dao.save(MailBody("m1", "Your verification code is 0042", null, null,
                html = "<b>Rich mail</b>", attachments = listOf(Attachment("file", "Bill.pdf", size = 1024))))
        }
        compose.setContent {
            HomeCoreTheme(HomeCoreSkin()) { MailDetailScreen(session, "m1", emptyList()) {} }
        }
        compose.waitUntil(20_000) { compose.onAllNodesWithText("HTML").fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("Copy code · 0042").assertExists()
        compose.onNodeWithText("Bill.pdf", substring = true).assertExists()
        compose.onNodeWithText("Plain").performScrollTo().performClick()
        compose.onNodeWithText("Your verification code is 0042").assertExists()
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
