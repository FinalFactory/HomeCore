package de.homecore.app.ui.screens

import android.content.ActivityNotFoundException
import android.content.Intent
import android.widget.Toast
import android.os.PowerManager
import android.provider.Settings
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import de.homecore.app.*
import de.homecore.app.data.Module
import de.homecore.app.data.ModuleMenu
import de.homecore.app.ui.theme.*
import kotlinx.coroutines.flow.update

@Composable
fun ModulesScreen(app: HomeCore, session: Session, modules: ModuleMenu, open: (Module) -> Unit) {
    val skin = LocalSkin.current
    val enabled by app.pushEnabled.collectAsState()
    val expired by session.expired.collectAsState()
    val connected by session.connected.collectAsState()
    var confirm by remember { mutableStateOf(false) }
    LazyColumn(contentPadding = PaddingValues(16.dp), verticalArrangement = Arrangement.spacedBy(skin.gap)) {
        item {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text("Modules", Modifier.weight(1f), style = HomeCoreType.headline)
                TextButton({ session.refresh.update { it + 1 } }) { Text("Refresh") }
            }
        }
        fun section(title: String, entries: List<Module>) {
            item { Text(title, style = HomeCoreType.title, color = skin.colors.textMuted) }
            items(entries) { module ->
                OutlinedCard(onClick = { open(module) }, modifier = Modifier.fillMaxWidth()) {
                    Row(Modifier.padding(skin.gap), verticalAlignment = Alignment.CenterVertically) {
                        Column(Modifier.weight(1f)) {
                            Text(module.label, style = HomeCoreType.titleSm)
                            val description = when {
                                !module.healthy -> "Check availability"
                                title == "Settings" && module.id == "core.mail" -> "Accounts, providers and rules"
                                module.id == "core" -> "Account, security and appearance"
                                else -> module.id
                            }
                            Text(description, style = HomeCoreType.meta, color = skin.colors.textMuted)
                        }
                        Text("›", style = HomeCoreType.titleLg, color = skin.colors.accent)
                    }
                }
            }
        }
        if (modules.navigation.isNotEmpty()) section("Apps", modules.navigation)
        section("Settings", listOf(Module("core", "Core Settings", "/settings/account")) + modules.settings)
        item {
            HorizontalDivider()
            Text(session.api.origin.host, Modifier.padding(top = 16.dp), style = HomeCoreType.title)
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text("Private push", style = HomeCoreType.titleSm)
                    val (status, tone) = when {
                        expired -> "Session expired" to skin.colors.danger
                        !enabled -> "Off" to skin.colors.textMuted
                        connected -> "WebSocket live" to skin.colors.success
                        else -> "Reconnecting…" to skin.colors.warning
                    }
                    Surface(shape = HomeCoreSpace.pill, color = tone.copy(alpha = .14f)) {
                        Text("●  $status", Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
                            color = tone, style = HomeCoreType.caption)
                    }
                }
                Switch(enabled, app::setPush, enabled = !expired)
            }
            if (enabled && !app.getSystemService(PowerManager::class.java).isIgnoringBatteryOptimizations(app.packageName)) {
                Text("If alerts arrive late, allow unrestricted battery use for HomeCore.", style = HomeCoreType.meta)
                val intent = Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                TextButton({
                    try {
                        app.startActivity(intent)
                    } catch (_: ActivityNotFoundException) {
                        Toast.makeText(app, "Open Battery in system settings.", Toast.LENGTH_LONG).show()
                    }
                }) { Text("Battery settings") }
            }
            TextButton({ confirm = true }) { Text("Sign out", color = skin.colors.danger) }
        }
    }
    if (confirm) AlertDialog(onDismissRequest = { confirm = false }, title = { Text("Sign out?") },
        text = { Text("This clears cached mail and stops push on this device.") },
        confirmButton = { TextButton(app::logout) { Text("Sign out") } },
        dismissButton = { TextButton({ confirm = false }) { Text("Cancel") } })
}
