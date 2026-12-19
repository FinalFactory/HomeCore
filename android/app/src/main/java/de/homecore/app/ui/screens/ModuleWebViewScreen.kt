package de.homecore.app.ui.screens

import android.annotation.SuppressLint
import android.webkit.*
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.viewinterop.AndroidView
import de.homecore.app.Session
import de.homecore.app.data.*
import de.homecore.app.ui.theme.HomeCoreType
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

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
    AndroidView(modifier = Modifier.fillMaxSize(), factory = { context ->
        WebView(context).apply {
            settings.apply {
                allowFileAccess = false
                allowContentAccess = false
                mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
                javaScriptEnabled = true
                domStorageEnabled = true
                cacheMode = WebSettings.LOAD_NO_CACHE
            }
            webViewClient = object : WebViewClient() {
                private fun blocked(request: WebResourceRequest) =
                    request.url.toString().toHttpUrlOrNull()?.sameOrigin(origin) != true
                override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = blocked(request)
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
                if (accepted) loadUrl(url.toString()) else error = true
            }
        }
    }, onRelease = {
        it.stopLoading()
        it.clearCache(true)
        it.destroy()
    })
}
