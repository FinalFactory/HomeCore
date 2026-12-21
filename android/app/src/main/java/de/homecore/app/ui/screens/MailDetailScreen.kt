package de.homecore.app.ui.screens

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import de.homecore.app.*
import de.homecore.app.data.*
import de.homecore.app.push.VerificationCode
import de.homecore.app.push.copyPrivate
import de.homecore.app.ui.theme.*
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonObject

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun MailDetailScreen(session: Session, id: String, accounts: List<Account>, back: () -> Unit) {
    val mail by remember(id) { session.dao.message(id) }.collectAsStateWithLifecycle(null)
    val body by remember(id) { session.dao.body(id) }.collectAsStateWithLifecycle(null)
    var failed by remember { mutableStateOf(false) }
    var markedRead by remember(id) { mutableStateOf(false) }
    var readFailed by remember(id) { mutableStateOf(false) }
    var compose by remember(id) { mutableStateOf<ComposeMode?>(null) }
    var changing by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    fun update(change: MailChange, leave: Boolean = false) {
        changing = true
        error = null
        scope.launch {
            attempt({ error = "Change failed. Check your connection and retry." }) {
                session.patch(id, change)
                if (leave) back()
            }
            changing = false
        }
    }
    val c = LocalSkin.current.colors
    val revision by session.refresh.collectAsStateWithLifecycle()
    LaunchedEffect(id, revision) {
        attempt({ failed = true }) {
            val message = session.detail(id)
            failed = false
            readFailed = false
            if (!message.read && !markedRead) attempt({ readFailed = true }) {
                session.patch(id, MailChange(read = true))
                markedRead = true
            }
        }
    }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            TextButton(back) { Text("‹ Mail") }
            Spacer(Modifier.weight(1f))
            mail?.let { row ->
                TextButton({ update(MailChange(starred = !row.starred)) }, enabled = !changing) {
                    Text(if (row.starred) "★ Unstar" else "☆ Star")
                }
                TextButton({
                    update(if (row.deleted) MailChange(deleted = false)
                        else MailChange(archived = !row.archived), leave = true)
                }, enabled = !changing) {
                    Text(if (row.deleted || row.archived) "Restore" else "Archive")
                }
                var actions by remember { mutableStateOf(false) }
                Box {
                    TextButton({ actions = true }, enabled = !changing) { Text("More") }
                    DropdownMenu(actions, { actions = false }) {
                        DropdownMenuItem({ Text("Mark unread") }, {
                            actions = false
                            update(MailChange(read = false), leave = true)
                        })
                        if (!row.deleted) DropdownMenuItem({ Text("Move to Trash", color = c.danger) }, {
                            actions = false
                            update(MailChange(deleted = true), leave = true)
                        })
                    }
                }
            }
        }
        error?.let { Text(it, color = c.danger) }
        if (failed) Text(if (body == null) "Body unavailable offline" else "Showing cached copy", color = c.warning)
        val message = mail
        if (message == null) {
            if (!failed) CircularProgressIndicator()
            return@Column
        }
        Text(message.subject.ifBlank { "(No subject)" }, style = HomeCoreType.headline, color = c.textStrong)
        Text(message.name.ifBlank { message.sender }, style = HomeCoreType.titleSm)
        val recipients = message.recipients.joinToString().ifBlank { message.accountEmail }
        Text("From: ${message.sender}\nTo: $recipients", style = HomeCoreType.meta, color = c.textMuted)
        if (readFailed) Text("Couldn’t mark as read", color = c.warning)
        body?.authentication?.let { Text(it, style = HomeCoreType.caption, color = c.textMuted) }
        val raw = body?.extraction
        val enrichment = remember(raw) {
            raw?.let { runCatching { wire.parseToJsonElement(it) as? JsonObject }.getOrNull() }
        }
        val detail = body
        val plain = detail?.plain ?: message.snippet
        val code = remember(message.subject, plain) { VerificationCode.find("${message.subject}\n$plain") }
        if (code != null) AssistChip({ context.copyPrivate("Verification code", code) },
            label = { Text("Copy code · $code") })
        InsightCard(message, enrichment, raw)
        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            listOf(ComposeMode.Reply, ComposeMode.ReplyAll, ComposeMode.Forward).forEach { mode ->
                OutlinedButton({ compose = mode }, enabled = detail != null) { Text(mode.label) }
            }
        }
        if (detail != null) AttachmentList(session, id, detail.attachments)
        val html = detail?.html
        var rich by remember { mutableStateOf(true) }
        if (html != null) Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            FilterChip(rich, { rich = true }, label = { Text("HTML") })
            FilterChip(!rich, { rich = false }, label = { Text("Plain") })
        }
        if (rich && html != null) MailHtml(session, id, html)
        else SelectionContainer { Text(plain, style = HomeCoreType.reading, color = c.textBody) }
        compose?.let { mode ->
            ComposeSheet(session, accounts, message.accountId, message, detail, mode) { compose = null }
        }
    }
}

@Composable
private fun InsightCard(mail: MailEntity, fields: JsonObject?, raw: String?) {
    val c = LocalSkin.current.colors
    val context = LocalContext.current
    val insight = remember(fields) { fields?.insight() }
    if (mail.suspicious || insight?.suspicious == true) {
        Surface(color = c.warning.copy(alpha = .18f), shape = MaterialTheme.shapes.medium) {
            Text("⚠ Possible prompt injection. Automated insights are hidden. Verify the sender and contents carefully.",
                Modifier.fillMaxWidth().padding(14.dp), style = HomeCoreType.titleSm, color = c.warning)
        }
        return
    }
    if (fields == null || insight == null) {
        raw?.let { Text(it, style = HomeCoreType.body) }
        LabelChips(mail.labels)
        return
    }
    OutlinedCard(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(fields.providerLabel(), style = HomeCoreType.titleSm, color = c.ai)
            fields.string("model")?.let { Text(it, style = HomeCoreType.caption, color = c.textMuted) }
            insight.category?.let {
                Surface(color = c.ai.copy(alpha = .15f), shape = HomeCoreSpace.pill) {
                    Text(it, Modifier.padding(horizontal = 10.dp, vertical = 4.dp), color = c.ai, style = HomeCoreType.caption)
                }
            }
            insight.summary?.let { Text(it, style = HomeCoreType.body) }
            LabelChips(mail.labels + insight.labels)
            insight.carrier?.let { Text("Carrier · $it") }
            insight.tracking?.let { number ->
                AssistChip({ context.copyPrivate("Tracking number", number) },
                    label = { Text("Copy tracking · $number") })
            }
            insight.amount?.let { Text("Invoice amount · $it", style = HomeCoreType.titleSm) }
            insight.appointment?.let {
                HorizontalDivider()
                Text("Appointment", style = HomeCoreType.titleSm)
                AppointmentPreview(it)
            }
        }
    }
}
