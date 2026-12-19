package de.homecore.app.ui.screens

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.*
import androidx.compose.ui.unit.dp
import de.homecore.app.*
import de.homecore.app.data.*
import de.homecore.app.ui.theme.*
import kotlinx.coroutines.launch

@Composable
fun LoginScreen(app: HomeCore) {
    var url by rememberSaveable { mutableStateOf("https://") }
    var user by rememberSaveable { mutableStateOf("") }
    var password by remember { mutableStateOf("") }
    var device by rememberSaveable { mutableStateOf("android-companion") }
    var error by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    Surface(Modifier.fillMaxSize(), color = LocalSkin.current.colors.surfaceBase) {
        Column(Modifier.safeDrawingPadding().verticalScroll(rememberScrollState()).padding(24.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp)) {
            Spacer(Modifier.height(36.dp))
            Text("HomeCore", style = HomeCoreType.display, color = MaterialTheme.colorScheme.primary)
            Text("Connect to your home server", style = HomeCoreType.title)
            OutlinedTextField(url, { url = it }, Modifier.fillMaxWidth(), singleLine = true,
                label = { Text("Server URL") }, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri))
            Text("Use HTTPS over Tailscale, LAN or a public host.", style = HomeCoreType.meta)
            OutlinedTextField(user, { user = it }, Modifier.fillMaxWidth(), singleLine = true, label = { Text("Username") })
            OutlinedTextField(password, { password = it }, Modifier.fillMaxWidth(), singleLine = true,
                label = { Text("Password") }, visualTransformation = PasswordVisualTransformation(),
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password))
            OutlinedTextField(device, { device = it }, Modifier.fillMaxWidth(), singleLine = true, label = { Text("Device name") })
            if (error.isNotEmpty()) Text(error, color = MaterialTheme.colorScheme.error)
            Button({
                busy = true
                scope.launch {
                    attempt({
                        error = when {
                            it is HttpFailure && it.status == 401 -> "Check your username and password."
                            runCatching { serverOrigin(url) }.isFailure -> "Enter an HTTPS origin without a path."
                            else -> "Could not sign in. Check the server address, network and certificate."
                        }
                    }) { app.login(url, user, password, device) }
                    busy = false
                }
            }, Modifier.fillMaxWidth(), enabled = !busy && user.isNotBlank() && password.isNotEmpty() && device.isNotBlank(),
                shape = MaterialTheme.shapes.small) { Text(if (busy) "Connecting…" else "Sign in") }
        }
    }
}
