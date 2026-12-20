package de.homecore.app.ui.screens

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import de.homecore.app.*
import de.homecore.app.data.*
import de.homecore.app.ui.theme.*
import kotlinx.serialization.json.JsonObject

@Composable
fun MailDetailScreen(session: Session, id: String, accounts: List<Account>, back: () -> Unit) {
    val mail by remember(id) { session.dao.message(id) }.collectAsStateWithLifecycle(null)
    val body by remember(id) { session.dao.body(id) }.collectAsStateWithLifecycle(null)
    var failed by remember { mutableStateOf(false) }
    var markedRead by remember(id) { mutableStateOf(false) }
    var readFailed by remember(id) { mutableStateOf(false) }
    var reply by remember(id) { mutableStateOf(false) }
    val c = LocalSkin.current.colors
    val revision by session.refresh.collectAsStateWithLifecycle()
    LaunchedEffect(id, revision) {
        attempt({ failed = true }) {
            val message = session.detail(id)
            failed = false
            readFailed = false
            if (!message.read && !markedRead) attempt({ readFailed = true }) {
                session.patch(id, read = true)
                markedRead = true
            }
        }
    }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)) {
        TextButton(back) { Text("‹ Mail") }
        if (failed) Text(if (body == null) "Body unavailable offline" else "Showing cached copy", color = c.warning)
        val message = mail
        if (message == null) {
            if (!failed) CircularProgressIndicator()
            return@Column
        }
        Text(message.subject, style = HomeCoreType.headline, color = c.textStrong)
        Text(message.name.ifBlank { message.sender }, style = HomeCoreType.titleSm)
        Text("From: ${message.sender}\nTo: ${message.accountEmail}", style = HomeCoreType.meta, color = c.textMuted)
        if (readFailed) Text("Couldn’t mark as read", color = c.warning)
        body?.authentication?.let { Text(it, style = HomeCoreType.caption, color = c.textMuted) }
        val raw = body?.extraction
        val enrichment = remember(raw) {
            raw?.let { runCatching { wire.parseToJsonElement(it) as? JsonObject }.getOrNull() }
        }
        OutlinedCard(Modifier.fillMaxWidth()) {
            Column(Modifier.padding(12.dp)) {
                Text(enrichment?.providerLabel() ?: "LLM Sorter", style = HomeCoreType.titleSm, color = c.ai)
                enrichment?.string("model")?.let { Text(it, style = HomeCoreType.caption) }
                if (enrichment?.string("possible_prompt_injection") == "true") {
                    Text("Possible prompt injection. Review this message carefully.", color = c.warning)
                } else {
                    enrichment?.string("category")?.let { Text(it, style = HomeCoreType.titleSm) }
                    val fields = if (enrichment == null) raw else enrichment.extractionText()
                    Text(fields ?: "No extracted fields available.", style = HomeCoreType.body)
                }
            }
        }
        SelectionContainer { Text(body?.plain ?: message.snippet, style = HomeCoreType.reading, color = c.textBody) }
        ActionButton({ reply = true }) { Text("Reply") }
        if (reply) ComposeSheet(session, accounts, message.accountId, message, body) { reply = false }
    }
}
