package de.homecore.app.ui.screens

import android.content.Intent
import android.text.format.Formatter
import android.webkit.*
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.FileProvider
import de.homecore.app.Session
import de.homecore.app.attempt
import de.homecore.app.data.Attachment
import de.homecore.app.ui.theme.*
import kotlinx.coroutines.launch

fun Color.cssHex() = "#%06x".format(toArgb() and 0xffffff)

@Composable
fun MailHtml(html: String) {
    val c = LocalSkin.current.colors
    val background = c.surfacePanel
    val foreground = c.textBody
    val accent = c.accent
    val border = c.border
    key(html, background, foreground, accent, border) {
        AndroidView(modifier = Modifier.fillMaxWidth().height(440.dp), factory = { context ->
            WebView(context).apply {
                setBackgroundColor(background.toArgb())
                settings.apply {
                    javaScriptEnabled = false
                    allowFileAccess = false
                    allowContentAccess = false
                    blockNetworkLoads = true
                    loadsImagesAutomatically = false
                    domStorageEnabled = false
                    cacheMode = WebSettings.LOAD_NO_CACHE
                }
                webViewClient = object : WebViewClient() {
                    override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true
                    override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest) =
                        WebResourceResponse("text/plain", "UTF-8", null)
                }
                val document = """
                    <!doctype html><html><head>
                    <meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; form-action 'none'; base-uri 'none'">
                    <meta name="viewport" content="width=device-width, initial-scale=1">
                    <style>
                    body{background:${background.cssHex()};color:${foreground.cssHex()};margin:14px;
                        font:16px/1.55 sans-serif;overflow-wrap:anywhere}
                    a{color:${accent.cssHex()}} pre{white-space:pre-wrap}
                    blockquote{margin:8px 0;padding-left:12px;border-left:3px solid ${accent.cssHex()}}
                    table{border-collapse:collapse;max-width:100%} td,th{padding:4px;border:1px solid ${border.cssHex()}}
                    </style></head><body>$html</body></html>
                """.trimIndent()
                loadDataWithBaseURL(null, document, "text/html", "UTF-8", null)
            }
        }, onRelease = { it.stopLoading(); it.destroy() })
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
