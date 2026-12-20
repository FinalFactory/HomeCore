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

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ComposeSheet(session: Session, accounts: List<Account>, initial: String?, reply: MailEntity?,
                 original: MailBody?, close: () -> Unit) {
    val context = LocalContext.current
    val enabled = accounts.filter { it.enabled }
    var identity by rememberSaveable { mutableStateOf(initial) }
    val from = enabled.find { it.id == identity } ?: enabled.firstOrNull()?.takeIf { identity == null }
    var choosing by remember { mutableStateOf(false) }
    var to by rememberSaveable { mutableStateOf(reply?.sender.orEmpty()) }
    var subject by rememberSaveable { mutableStateOf(reply?.subject?.let {
        if (it.startsWith("Re:", true)) it else "Re: $it"
    }.orEmpty()) }
    var body by rememberSaveable { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    val c = LocalSkin.current.colors
    ModalBottomSheet(onDismissRequest = { if (!busy) close() },
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true, confirmValueChange = { !busy })) {
        Column(Modifier.imePadding().verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text(if (reply == null) "New message" else "Reply", style = HomeCoreType.titleLg)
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
            OutlinedTextField(to, { to = it }, Modifier.fillMaxWidth(), enabled = !busy,
                singleLine = true, label = { Text("To (comma separated)") })
            OutlinedTextField(subject, { subject = it }, Modifier.fillMaxWidth(), enabled = !busy,
                singleLine = true, label = { Text("Subject") })
            OutlinedTextField(body, { body = it }, Modifier.fillMaxWidth(), enabled = !busy,
                minLines = 6, maxLines = 12, label = { Text("Message") })
            if (error.isNotEmpty()) Text(error, color = c.danger)
            val quote = remember(reply, original) {
                if (reply == null) "" else "\n\nOn ${reply.received}, ${reply.sender} wrote:\n" +
                    (original?.plain ?: reply.snippet).lineSequence().joinToString("\n") { "> $it" }
            }
            if (quote.isNotEmpty()) Text(quote, maxLines = 5, style = HomeCoreType.meta, color = c.textMuted)
            ActionButton({
                val recipients = to.split(',').map { it.trim() }
                if (recipients.any { !Patterns.EMAIL_ADDRESS.matcher(it).matches() }) {
                    error = "Check recipient addresses."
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
                            session.api.send(from.id, recipients, subject, body + quote, original?.header)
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
