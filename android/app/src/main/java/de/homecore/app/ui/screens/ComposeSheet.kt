package de.homecore.app.ui.screens

import android.util.Patterns
import android.widget.Toast
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import de.homecore.app.*
import de.homecore.app.data.*
import de.homecore.app.ui.theme.*
import kotlinx.coroutines.launch
import kotlinx.coroutines.flow.update

enum class ComposeMode(val label: String) {
    New("New message"), Reply("Reply"), ReplyAll("Reply all"), Forward("Forward")
}

data class Draft(val recipients: Recipients, val subject: String, val body: String, val replyHeader: String?)

fun draft(mode: ComposeMode, mail: MailEntity?, original: MailBody?): Draft {
    if (mode == ComposeMode.New) return Draft(Recipients(emptyList()), "", "", null)
    requireNotNull(mail)
    val forward = mode == ComposeMode.Forward
    val sent = mail.folder == "SENT" || mail.sender.equals(mail.accountEmail, ignoreCase = true)
    val seen = mutableSetOf(mail.accountEmail.lowercase())
    fun addresses(values: List<String>) = values.map { it.trim() }
        .filter { it.isNotBlank() && seen.add(it.lowercase()) }
    val to = when {
        forward -> emptyList()
        sent -> addresses(mail.recipients)
        else -> addresses(listOf(mail.sender))
    }
    val cc = if (mode == ComposeMode.ReplyAll) addresses(mail.recipients + original?.cc.orEmpty()) else emptyList()
    val prefix = if (forward) "Fwd:" else "Re:"
    val subject = if (mail.subject.startsWith(prefix, true)) mail.subject else "$prefix ${mail.subject}"
    val intro = if (forward) "---------- Forwarded message ----------\nFrom: ${mail.sender}\n" +
        "Date: ${mail.received}\nSubject: ${mail.subject}" else "On ${mail.received}, ${mail.sender} wrote:"
    val quote = (original?.plain ?: mail.snippet).lineSequence().joinToString("\n") { "> $it" }
    return Draft(Recipients(to, cc), subject, "\n\n$intro\n$quote", original?.header?.takeUnless { forward })
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ComposeSheet(session: Session, accounts: List<Account>, initial: String?, reply: MailEntity?,
                 original: MailBody?, mode: ComposeMode = ComposeMode.New, close: () -> Unit) {
    val context = LocalContext.current
    val enabled = accounts.filter { it.enabled }
    var identity by rememberSaveable { mutableStateOf(initial) }
    val from = enabled.find { it.id == identity } ?: enabled.firstOrNull()?.takeIf { identity == null }
    var choosing by remember { mutableStateOf(false) }
    val draft = remember { draft(mode, reply, original) }
    var to by rememberSaveable { mutableStateOf(draft.recipients.to.joinToString()) }
    var cc by rememberSaveable { mutableStateOf(draft.recipients.cc.joinToString()) }
    var bcc by rememberSaveable { mutableStateOf("") }
    var expanded by rememberSaveable { mutableStateOf(cc.isNotBlank()) }
    var subject by rememberSaveable { mutableStateOf(draft.subject) }
    var body by remember { mutableStateOf(draft.body) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    val c = LocalSkin.current.colors
    ModalBottomSheet(onDismissRequest = { if (!busy) close() },
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true, confirmValueChange = { !busy })) {
        Column(Modifier.imePadding().verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(mode.label, style = HomeCoreType.titleLg)
            Box {
                OutlinedButton({ choosing = true }, enabled = !busy) {
                    Text("From: ${from?.address ?: "Choose account"} ▾")
                }
                DropdownMenu(choosing, { choosing = false }) {
                    enabled.forEach { account ->
                        DropdownMenuItem({ Text(account.address) }, { identity = account.id; choosing = false })
                    }
                }
            }
            if (from == null) Text("Select an enabled sending account.", color = c.warning)
            OutlinedTextField(to, { to = it }, Modifier.fillMaxWidth(), enabled = !busy,
                singleLine = true, label = { Text("To (comma separated)") })
            TextButton({ expanded = !expanded }, enabled = !busy) {
                Text(if (expanded) "Hide Cc / Bcc" else if (cc.isBlank() && bcc.isBlank()) "Add Cc / Bcc" else "Show Cc / Bcc • recipients added")
            }
            if (expanded) {
                OutlinedTextField(cc, { cc = it }, Modifier.fillMaxWidth(), enabled = !busy, singleLine = true,
                    label = { Text("Cc") })
                OutlinedTextField(bcc, { bcc = it }, Modifier.fillMaxWidth(), enabled = !busy, singleLine = true,
                    label = { Text("Bcc") })
            }
            OutlinedTextField(subject, { subject = it }, Modifier.fillMaxWidth(), enabled = !busy,
                singleLine = true, label = { Text("Subject") })
            OutlinedTextField(body, { body = it }, Modifier.fillMaxWidth(), enabled = !busy,
                minLines = 6, maxLines = 12, label = { Text("Message") })
            if (error.isNotEmpty()) Text(error, color = c.danger)
            if (mode == ComposeMode.Forward && reply?.attachments == true)
                Text("Forward includes the message text only.", color = c.warning)
            ActionButton({
                fun parse(input: String) = if (input.isBlank()) emptyList() else input.split(',', ';').map { it.trim() }
                val recipients = Recipients(parse(to), parse(cc), parse(bcc))
                val invalid = listOf("To" to recipients.to, "Cc" to recipients.cc, "Bcc" to recipients.bcc)
                    .firstOrNull { (_, items) -> items.any { !Patterns.EMAIL_ADDRESS.matcher(it).matches() } }
                if (invalid != null) {
                    if (invalid.first != "To") expanded = true
                    error = "Check ${invalid.first} addresses. Separate addresses with commas."
                } else if (from != null) {
                    busy = true
                    scope.launch {
                        attempt({
                            error = when {
                                it is HttpFailure && it.status == 401 -> "Session expired. Sign in again."
                                it is HttpFailure && it.status in 400..499 ->
                                    "Message rejected (HTTP ${it.status}). Check the sender, recipients and message."
                                it is IllegalArgumentException -> "Check the addresses and subject."
                                else -> "Send could not be confirmed. Check your connection and Sent before retrying."
                            }
                        }) {
                            session.api.send(from.id, recipients, subject, body, draft.replyHeader)
                            session.refresh.update { it + 1 }
                            Toast.makeText(context, "Message sent", Toast.LENGTH_SHORT).show()
                            close()
                        }
                        busy = false
                    }
                }
            }, Modifier.fillMaxWidth(), enabled = from != null && !busy && to.isNotBlank() && body.isNotBlank()) { Text(if (busy) "Sending…" else "Send") }
        }
    }
}
