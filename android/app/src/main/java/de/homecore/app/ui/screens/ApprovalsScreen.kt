package de.homecore.app.ui.screens

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import de.homecore.app.*
import de.homecore.app.data.*
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import kotlinx.serialization.json.JsonObject
import de.homecore.app.ui.theme.*
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

@Composable
fun ApprovalsScreen(session: Session, approvals: List<Approval>, focus: String?) {
    val skin = LocalSkin.current
    val scope = rememberCoroutineScope()
    LazyColumn(contentPadding = PaddingValues(16.dp), verticalArrangement = Arrangement.spacedBy(skin.gap)) {
        item {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text("Approvals", Modifier.weight(1f), style = HomeCoreType.headline)
                TextButton({ session.refresh.update { it + 1 } }) { Text("Refresh") }
            }
        }
        if (approvals.isEmpty()) item { Text("No pending requests", color = skin.colors.textMuted) }
        items(approvals.sortedByDescending { it.id == focus }, key = { it.id }) { item ->
            var busy by remember { mutableStateOf(false) }
            var failed by remember { mutableStateOf(false) }
            fun resolve(approve: Boolean) {
                busy = true
                scope.launch {
                    attempt({ failed = true }) { session.resolve(item.id, approve) }
                    busy = false
                }
            }
            OutlinedCard(Modifier.fillMaxWidth()) {
                Column(Modifier.padding(skin.gap), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(item.module, color = skin.colors.warning, style = HomeCoreType.meta)
                    Text(item.title, style = HomeCoreType.title)
                    Text(item.description, color = skin.colors.textBody)
                    if (item.actionType == "calendar.create_event") {
                        val event = item.payload as? JsonObject
                        fun field(key: String) = event?.string(key)?.takeIf(String::isNotBlank) ?: "Not specified"
                        fun time(key: String) = runCatching {
                            OffsetDateTime.parse(field(key)).atZoneSameInstant(ZoneId.systemDefault())
                                .format(DateTimeFormatter.ofLocalizedDateTime(FormatStyle.MEDIUM))
                        }.getOrElse { field(key) }
                        Text("Title · " + field("title"))
                        Text("Starts · " + time("start_iso"))
                        Text("Ends · " + time("end_iso"))
                        Text("Location · " + field("location"))
                    }
                    if (failed) Text("Could not resolve. Refresh and retry.", color = skin.colors.danger)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        ActionButton({ resolve(true) }, enabled = !busy, intent = IntentStyle.Positive) { Text("Approve") }
                        ActionButton({ resolve(false) }, enabled = !busy, intent = IntentStyle.DangerMild) { Text("Reject") }
                    }
                }
            }
        }
    }
}
