package de.homecore.app.ui.screens

import android.annotation.SuppressLint
import android.webkit.*
import android.content.Intent
import android.content.ActivityNotFoundException
import android.widget.Toast
import androidx.activity.compose.BackHandler
import androidx.core.net.toUri
import androidx.compose.ui.platform.LocalContext
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.viewinterop.AndroidView
import de.homecore.app.Session
import de.homecore.app.data.*
import de.homecore.app.ui.theme.*
import kotlinx.serialization.json.*
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

internal fun HomeCoreSkin.skinMessage(): String = buildJsonObject {
    put("type", "homecore:skin")
    put("scheme", if (light) "light" else "dark")
    putJsonObject("vars") {
        with(colors) {
            mapOf("surface-base" to surfaceBase, "surface-bar" to surfaceBar, "surface-panel" to surfacePanel,
                "surface-raised" to surfaceRaised, "surface-hover" to surfaceHover, "surface-selected" to surfaceSelected,
                "border" to border, "border-strong" to borderStrong, "text" to text, "text-strong" to textStrong,
                "text-muted" to textMuted, "text-body" to textBody, "accent" to accent, "on-accent" to onAccent,
                "positive" to success, "warning" to warning, "danger" to danger, "info" to info, "ai" to ai
            ).forEach { (name, value) -> put("--$name", value.cssHex()) }
            repeat(12) { put("--hue-$it", palette[it % palette.size].cssHex()) }
        }
    }
}.toString()

@SuppressLint("SetJavaScriptEnabled")
@Composable
fun ModuleWebViewScreen(session: Session, module: Module, back: () -> Unit) {
    val origin = session.api.origin
    val url = origin.moduleUrl(module.path) ?: return
    var error by remember { mutableStateOf(false) }
    Row(verticalAlignment = Alignment.CenterVertically) {
        TextButton(back) { Text("‹ Modules") }
        Text(module.label, style = HomeCoreType.title)
    }
    if (error) {
        TextButton({ error = false }) { Text("Could not open this module · Retry") }
        return
    }
    val context = LocalContext.current
    var webView by remember { mutableStateOf<WebView?>(null) }
    var canGoBack by remember { mutableStateOf(false) }
    var external by remember { mutableStateOf<okhttp3.HttpUrl?>(null) }
    val tokens by rememberUpdatedState(LocalSkin.current.skinMessage())
    fun applySkin(view: WebView) {
        if (view.url?.toHttpUrlOrNull()?.sameOrigin(origin) == true) {
            view.evaluateJavascript("window.postMessage($tokens, window.location.origin)", null)
        }
    }
    LaunchedEffect(tokens) { webView?.let(::applySkin) }
    BackHandler(enabled = canGoBack) { webView?.goBack() }
    external?.let { link ->
        AlertDialog(onDismissRequest = { external = null },
            title = { Text("Open in browser?") },
            text = { Text(link.toString()) },
            confirmButton = {
                TextButton({
                    external = null
                    try {
                        context.startActivity(Intent(Intent.ACTION_VIEW, link.toString().toUri()))
                    } catch (_: ActivityNotFoundException) {
                        Toast.makeText(context, "No browser installed", Toast.LENGTH_SHORT).show()
                    }
                }) { Text("Open in browser") }
            },
            dismissButton = { TextButton({ external = null }) { Text("Cancel") } })
    }
    AndroidView(modifier = Modifier.fillMaxSize(), factory = { context ->
        WebView(context).apply {
            webView = this
            settings.apply {
                allowFileAccess = false
                allowContentAccess = false
                mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
                javaScriptEnabled = true
                domStorageEnabled = true
                cacheMode = WebSettings.LOAD_NO_CACHE
            }
            webViewClient = object : WebViewClient() {
                override fun onPageFinished(view: WebView, url: String) = applySkin(view)
                private fun blocked(request: WebResourceRequest) =
                    request.url.toString().toHttpUrlOrNull()?.sameOrigin(origin) != true
                override fun doUpdateVisitedHistory(view: WebView, url: String?, isReload: Boolean) {
                    canGoBack = view.canGoBack()
                }
                override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                    if (!blocked(request)) return false
                    if (request.isForMainFrame) external = request.url.toString().toHttpUrlOrNull()
                        ?.takeIf { it.isHttps && it.username.isEmpty() && it.password.isEmpty() }
                    return true
                }
                override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? =
                    if (blocked(request)) WebResourceResponse("text/plain", "UTF-8", null) else null
                override fun onReceivedError(view: WebView, request: WebResourceRequest, failure: WebResourceError) {
                    if (request.isForMainFrame) error = true
                }
                override fun onReceivedHttpError(view: WebView, request: WebResourceRequest, response: WebResourceResponse) {
                    if (request.isForMainFrame) error = true
                }
            }
            CookieManager.getInstance().setAcceptThirdPartyCookies(this, false)
            CookieManager.getInstance().setCookie(origin.toString(), session.cookie) { accepted ->
                if (webView === this) {
                    if (accepted) loadUrl(url.toString()) else error = true
                }
            }
        }
    }, onRelease = {
        webView = null
        canGoBack = false
        it.stopLoading()
        it.clearCache(true)
        it.destroy()
    })
}
