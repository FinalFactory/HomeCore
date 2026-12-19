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

@Composable
fun MailDetailScreen(session: Session, id: String, accounts: List<Account>, back: () -> Unit) {
    val mail by remember(id) { session.dao.message(id) }.collectAsStateWithLifecycle(null)
    val body by remember(id) { session.dao.body(id) }.collectAsStateWithLifecycle(null)
    var failed by remember { mutableStateOf(false) }
    var reply by remember { mutableStateOf(false) }
    val c = LocalSkin.current.colors
    val revision by session.refresh.collectAsStateWithLifecycle()
    LaunchedEffect(id, revision) {
        attempt({ failed = true }) {
            session.detail(id)
            failed = false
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
        OutlinedCard(Modifier.fillMaxWidth()) {
            Column(Modifier.padding(12.dp)) {
                Text("Local LLM · Extraction", style = HomeCoreType.titleSm, color = c.ai)
                Text(body?.extraction?.takeIf { it.isNotBlank() } ?: "No extracted fields available.",
                    style = HomeCoreType.body)
            }
        }
        SelectionContainer { Text(body?.plain ?: message.snippet, style = HomeCoreType.reading, color = c.textBody) }
        Button({ reply = true }, shape = MaterialTheme.shapes.small) { Text("Reply") }
        if (reply) ComposeSheet(session, accounts, message.accountId, message, body?.header) { reply = false }
    }
}
