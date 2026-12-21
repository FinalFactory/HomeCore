package de.homecore.app.ui.screens

import android.content.Intent
import android.net.Uri
import android.text.format.Formatter
import android.webkit.*
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.FileProvider
import de.homecore.app.Session
import de.homecore.app.attempt
import de.homecore.app.data.Attachment
import de.homecore.app.data.cssUrlRegex
import de.homecore.app.data.isSafeLinkUri
import de.homecore.app.ui.theme.*
import kotlinx.coroutines.launch
import org.jsoup.Jsoup

fun Color.cssHex() = "#%06x".format(toArgb() and 0xffffff)

private data class PreparedEmail(
    val html: String,
    val externalUrls: List<String>,
    val hasRichLayout: Boolean,
)

private fun isHttpUrl(raw: String): Boolean {
    val lower = raw.trim().lowercase()
    return lower.startsWith("http://") || lower.startsWith("https://")
}

private fun prepareEmailForWebView(rawHtml: String, loadedImages: Map<String, String>): PreparedEmail {
    val doc = Jsoup.parseBodyFragment(rawHtml)
    doc.outputSettings().prettyPrint(false)
    val urls = LinkedHashSet<String>()

    fun rewriteCss(css: String): String = cssUrlRegex.replace(css) { m ->
        val u = m.groupValues[1].trim()
        if (isHttpUrl(u)) {
            urls.add(u)
            val dataUri = loadedImages[u]
            if (dataUri != null) """url("$dataUri")""" else "none"
        } else {
            m.value
        }
    }

    for (el in doc.body().allElements) {
        if (el == doc.body()) continue
        if (el.normalName() == "img" && el.hasAttr("src")) {
            val src = el.attr("src").trim()
            if (isHttpUrl(src)) {
                urls.add(src)
                val dataUri = loadedImages[src]
                if (dataUri != null) {
                    el.attr("src", dataUri)
                } else {
                    el.removeAttr("src")
                    el.attr("data-blocked-src", "1")
                }
            }
        }
        if (el.hasAttr("background")) {
            val bg = el.attr("background").trim()
            if (isHttpUrl(bg)) {
                urls.add(bg)
                val dataUri = loadedImages[bg]
                if (dataUri != null) el.attr("background", dataUri) else el.removeAttr("background")
            }
        }
        if (el.hasAttr("style")) {
            val st = el.attr("style")
            if (st.contains("http://", true) || st.contains("https://", true)) {
                el.attr("style", rewriteCss(st))
            }
        }
        if (el.normalName() == "style") {
            val css = el.data()
            if (css.contains("http://", true) || css.contains("https://", true)) {
                el.text(rewriteCss(css))
            }
        }
    }

    val hasRich = doc.body().selectFirst("style,table,font,img,[bgcolor],[background],[color],[style]") != null
    return PreparedEmail(doc.body().html(), urls.toList(), hasRich)
}

@Composable
fun MailHtml(session: Session, messageId: String, html: String) {
    val c = LocalSkin.current.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var loadedImages by remember(messageId, html) { mutableStateOf<Map<String, String>>(emptyMap()) }
    var remoteLoaded by remember(messageId, html) { mutableStateOf(false) }
    var remoteLoading by remember(messageId, html) { mutableStateOf(false) }
    var remoteError by remember(messageId, html) { mutableStateOf<String?>(null) }

    val prepared = remember(html, loadedImages) { prepareEmailForWebView(html, loadedImages) }
    val paper = prepared.hasRichLayout
    val backgroundHex = if (paper) "#ffffff" else c.surfacePanel.cssHex()
    val foregroundHex = if (paper) "#1c2422" else c.textBody.cssHex()
    val linkHex = if (paper) "#0f6e52" else c.accent.cssHex()
    val borderHex = if (paper) "#c6d0cc" else c.border.cssHex()
    val bgColorInt = if (paper) android.graphics.Color.WHITE else c.surfacePanel.toArgb()

    val document = remember(prepared.html, backgroundHex, foregroundHex, linkHex, borderHex, paper) {
        """
        <!doctype html><html><head>
        <meta charset="utf-8">
        <meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; form-action 'none'; base-uri 'none'">
        <meta name="viewport" content="width=device-width, initial-scale=1">
        <style>
        html,body{margin:0;padding:0;background:$backgroundHex;color:$foregroundHex;
            font:15px/1.55 -apple-system,Roboto,Helvetica,Arial,sans-serif;overflow-wrap:break-word}
        body{padding:${if (paper) "14px" else "4px 0"}}
        a{color:$linkHex}
        img{max-width:100%;height:auto}
        pre{white-space:pre-wrap}
        img[data-blocked-src]:not([alt]),img[data-blocked-src][alt=""]{display:none}
        img[data-blocked-src]{display:inline-block;padding:2px 6px;border:1px dashed $borderHex;border-radius:4px;font-size:12px;opacity:.8}
        blockquote{margin:10px 0;padding-left:12px;border-left:3px solid $borderHex}
        </style></head><body>${prepared.html}</body></html>
        """.trimIndent()
    }

    var heightDp by remember(messageId) { mutableIntStateOf(360) }

    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (prepared.externalUrls.isNotEmpty() && !remoteLoaded) {
            Surface(
                color = c.warning.copy(alpha = .14f),
                shape = MaterialTheme.shapes.medium,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        "Remote content blocked (${prepared.externalUrls.size} external ${if (prepared.externalUrls.size == 1) "image" else "images"})",
                        style = HomeCoreType.meta,
                        color = c.textStrong,
                    )
                    OutlinedButton(
                        onClick = {
                            remoteLoading = true
                            remoteError = null
                            scope.launch {
                                attempt({
                                    remoteError = "Could not load remote content. Check your connection."
                                }) {
                                    loadedImages = session.api.remoteImages(prepared.externalUrls)
                                    remoteLoaded = true
                                }
                                remoteLoading = false
                            }
                        },
                        enabled = !remoteLoading,
                    ) {
                        Text(if (remoteLoading) "Loading remote content…" else "Load remote content")
                    }
                    remoteError?.let { Text(it, style = HomeCoreType.caption, color = c.danger) }
                }
            }
        }
        AndroidView(
            modifier = Modifier
                .fillMaxWidth()
                .height(heightDp.dp)
                .clip(MaterialTheme.shapes.medium),
            factory = { ctx ->
                WebView(ctx).apply {
                    setBackgroundColor(bgColorInt)
                    settings.apply {
                        javaScriptEnabled = false
                        allowFileAccess = false
                        allowContentAccess = false
                        blockNetworkLoads = true
                        loadsImagesAutomatically = true
                        domStorageEnabled = false
                        useWideViewPort = true
                        loadWithOverviewMode = true
                        setSupportZoom(true)
                        builtInZoomControls = true
                        displayZoomControls = false
                        cacheMode = WebSettings.LOAD_NO_CACHE
                    }
                    webViewClient = object : WebViewClient() {
                        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                            val target = request.url?.toString().orEmpty()
                            if (isSafeLinkUri(target) && !target.startsWith("#")) {
                                runCatching {
                                    context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(target)))
                                }
                            }
                            return true
                        }

                        override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? {
                            val scheme = request.url?.scheme?.lowercase()
                            if (scheme == "data" || scheme == "about") return null
                            return WebResourceResponse("text/plain", "UTF-8", null)
                        }

                        override fun onPageFinished(view: WebView, url: String?) {
                            fun measure() {
                                val h = view.contentHeight
                                if (h > 0) {
                                    heightDp = (h + 24).coerceIn(220, 6000)
                                }
                            }
                            view.post { measure() }
                            view.postDelayed({ measure() }, 250)
                        }
                    }
                    tag = document
                    loadDataWithBaseURL("https://mail.invalid/", document, "text/html", "UTF-8", null)
                }
            },
            update = { webView ->
                webView.setBackgroundColor(bgColorInt)
                if (webView.tag != document) {
                    webView.tag = document
                    webView.loadDataWithBaseURL("https://mail.invalid/", document, "text/html", "UTF-8", null)
                }
            },
            onRelease = { it.stopLoading(); it.destroy() },
        )
    }
}

@Composable
fun AttachmentList(session: Session, id: String, attachments: List<Attachment>) {
    if (attachments.isEmpty()) return
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var busy by remember { mutableStateOf<String?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    Column {
        Text("Attachments", style = HomeCoreType.titleSm)
        attachments.forEach { attachment ->
            val name = attachment.filename.replace(Regex("""[^\p{L}\p{N} ._()-]"""), "_")
                .trim(' ', '.').take(150).ifBlank { "attachment" }
            AssistChip({
                busy = attachment.id
                error = null
                scope.launch {
                    attempt({
                        error = if (it is IllegalArgumentException) "Cannot open this file. Download limit is 50 MiB."
                            else "Could not download or open attachment. Check your connection and try again."
                    }) {
                        val file = session.api.download(id, attachment, session.attachments)
                        val uri = FileProvider.getUriForFile(context, "${context.packageName}.attachments", file, name)
                        val type = attachment.contentType.substringBefore(';').trim()
                            .takeIf { it.matches(Regex("""[\w.+-]+/[\w.+-]+""")) } ?: "application/octet-stream"
                        val open = Intent(Intent.ACTION_VIEW).setDataAndType(uri, type)
                            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                        val share = Intent(Intent.ACTION_SEND).setType(type).putExtra(Intent.EXTRA_STREAM, uri)
                            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                        context.startActivity(Intent.createChooser(open, name)
                            .putExtra(Intent.EXTRA_INITIAL_INTENTS, arrayOf(share)))
                    }
                    busy = null
                }
            }, label = {
                Text(if (busy == attachment.id) "Downloading…" else "$name · ${Formatter.formatFileSize(context, attachment.size)}")
            }, enabled = busy == null)
        }
        error?.let { Text(it, color = LocalSkin.current.colors.danger) }
    }
}
