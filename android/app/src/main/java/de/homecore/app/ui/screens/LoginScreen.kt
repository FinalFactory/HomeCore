package de.homecore.app.ui.screens

import android.util.Log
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
import java.io.IOException
import javax.net.ssl.SSLException
import kotlinx.coroutines.launch

@Composable
fun LoginScreen(app: HomeCore, pairing: Pairing?) {
    var pair by rememberSaveable(pairing) { mutableStateOf(true) }
    var url by rememberSaveable(pairing) { mutableStateOf(pairing?.origin?.toString() ?: "") }
    var code by remember(pairing) { mutableStateOf(pairing?.code.orEmpty()) }
    var user by rememberSaveable { mutableStateOf("") }
    var password by remember { mutableStateOf("") }
    var device by rememberSaveable { mutableStateOf("android-companion") }
    var error by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    fun paste(value: String): Boolean {
        if (!pair || !value.trim().startsWith("homecore-pair:", true)) return false
        val link = Pairing.parse(value)
        if (link == null) {
            code = ""
            error = "That pairing link is invalid. Copy the full link from HomeCore."
        } else {
            url = link.origin.toString()
            code = link.code
            error = ""
        }
        return true
    }
    Surface(Modifier.fillMaxSize(), color = LocalSkin.current.colors.surfaceBase) {
        Column(Modifier.safeDrawingPadding().verticalScroll(rememberScrollState()).padding(24.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp)) {
            Spacer(Modifier.height(36.dp))
            Text("HomeCore", style = HomeCoreType.display, color = MaterialTheme.colorScheme.primary)
            Text("Connect to your home server", style = HomeCoreType.title)
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf(true to "Pairing code", false to "Password").forEach { (mode, label) ->
                    FilterChip(pair == mode, {
                        pair = mode
                        error = ""
                        password = ""
                    }, enabled = !busy, label = { Text(label) })
                }
            }
            if (pair) Text("Recommended for passkeys. On the web, go to Settings → Account & Security → Pair mobile device. Paste the link or enter the code below.",
                style = HomeCoreType.body)
            OutlinedTextField(url, { if (!paste(it)) url = it }, Modifier.fillMaxWidth(), singleLine = true,
                enabled = !busy, placeholder = { Text("https://") }, label = { Text("Server URL") },
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri))
            if (pair) {
                OutlinedTextField(code, { if (!paste(it)) code = it }, Modifier.fillMaxWidth(), singleLine = true,
                    enabled = !busy, label = { Text("Pairing code or link") }, placeholder = { Text("XXXX-XXXX") },
                    isError = code.isNotBlank() && Pairing.normalize(code) == null,
                    supportingText = { Text("Check the HTTPS server address before pairing.") })
            } else {
                OutlinedTextField(user, { user = it }, Modifier.fillMaxWidth(), enabled = !busy,
                    singleLine = true, label = { Text("Username") })
                OutlinedTextField(password, { password = it }, Modifier.fillMaxWidth(), enabled = !busy,
                    singleLine = true, label = { Text("Password") }, visualTransformation = PasswordVisualTransformation(),
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password))
            }
            OutlinedTextField(device, { device = it }, Modifier.fillMaxWidth(), singleLine = true, enabled = !busy, label = { Text("Device name") })
            if (error.isNotEmpty()) Text(error, color = MaterialTheme.colorScheme.error)
            ActionButton({
                error = ""
                busy = true
                scope.launch {
                    attempt({
                        Log.e("HomeCoreLogin", "Sign-in failed", it)
                        val detail = it.localizedMessage?.takeIf { msg -> msg.isNotBlank() }
                            ?: it.javaClass.simpleName
                        error = when {
                            it is HttpFailure && it.status == 429 -> "Too many attempts. Try again later."
                            pair && it is HttpFailure && it.status in 400..499 ->
                                "Pairing failed (HTTP ${it.status}). Get a fresh code and check that the server supports pairing."
                            it is HttpFailure && it.status == 401 -> "Check your username and password."
                            it is HttpFailure -> "Server returned HTTP ${it.status}."
                            runCatching { serverOrigin(url) }.isFailure -> "Enter an HTTPS origin without a path."
                            it is SSLException -> "TLS certificate error: $detail"
                            it is IOException -> "Network error (${it.javaClass.simpleName}): $detail"
                            else -> "Could not save session (${it.javaClass.simpleName}): $detail"
                        }
                    }) {
                        if (pair) app.pair(url, code, device) else app.login(url, user, password, device)
                    }
                    busy = false
                }
            }, Modifier.fillMaxWidth(), enabled = !busy && url.isNotBlank() && device.isNotBlank() &&
                (if (pair) Pairing.normalize(code) != null else user.isNotBlank() && password.isNotEmpty())) {
                Text(if (busy) "Connecting…" else if (pair) "Pair device" else "Sign in")
            }
        }
    }
}
