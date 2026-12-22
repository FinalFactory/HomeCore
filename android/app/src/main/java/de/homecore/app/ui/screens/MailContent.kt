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
import androidx.compose.ui.graphics.luminance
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
import org.jsoup.nodes.Element

fun Color.cssHex() = "#%06x".format(toArgb() and 0xffffff)

internal data class EmailCanvasColor(
    val css: String,
    val argb: Int,
    val isDark: Boolean,
)

internal data class PreparedEmail(
    val html: String,
    val externalUrls: List<String>,
    val hasRichLayout: Boolean,
    val outerBg: EmailCanvasColor? = null,
    val hasOuterPadding: Boolean = false,
    val isFullWidthTable: Boolean = false,
)

private val namedEmailColors = mapOf(
    "white" to Triple(255, 255, 255),
    "black" to Triple(0, 0, 0),
    "snow" to Triple(255, 250, 250),
    "ghostwhite" to Triple(248, 248, 255),
    "whitesmoke" to Triple(245, 245, 245),
    "gainsboro" to Triple(220, 220, 220),
    "lightgray" to Triple(211, 211, 211),
    "lightgrey" to Triple(211, 211, 211),
    "silver" to Triple(192, 192, 192),
    "darkgray" to Triple(169, 169, 169),
    "darkgrey" to Triple(169, 169, 169),
    "gray" to Triple(128, 128, 128),
    "grey" to Triple(128, 128, 128),
    "dimgray" to Triple(105, 105, 105),
    "dimgrey" to Triple(105, 105, 105),
    "slategray" to Triple(112, 128, 144),
    "slategrey" to Triple(112, 128, 144),
    "darkslategray" to Triple(47, 79, 79),
    "darkslategrey" to Triple(47, 79, 79),
    "ivory" to Triple(255, 255, 240),
    "linen" to Triple(250, 240, 230),
    "beige" to Triple(245, 245, 220),
    "aliceblue" to Triple(240, 248, 255),
    "mintcream" to Triple(245, 255, 250),
    "honeydew" to Triple(240, 255, 240),
    "lavender" to Triple(230, 230, 250),
    "navy" to Triple(0, 0, 128),
    "midnightblue" to Triple(25, 25, 112),
)

private val hexColorRegex = Regex("""^#([0-9a-f]{3,4}|[0-9a-f]{6}|[0-9a-f]{8})$""")
private val rgbColorRegex = Regex(
    """^rgba?\(\s*([0-9.]+)\s*[,\s]\s*([0-9.]+)\s*[,\s]\s*([0-9.]+)(?:\s*[,/]\s*([0-9.]+%?))?\s*\)$""",
)
private val bgTokenRegex = Regex("""rgba?\([^)]*\)|#[0-9a-f]{3,8}\b|[a-z]+""", RegexOption.IGNORE_CASE)
private val cssCommentRegex = Regex("""/\*[\s\S]*?\*/""")
private val cssAtRuleRegex = Regex("""@[^{]+\{(?:[^{}]*|\{[^{}]*\})*\}""")
private val cssRuleRegex = Regex("""([^{}]+)\{([^{}]*)\}""")
private val paddingStyleRegex = Regex("""(?:^|;)\s*padding(?:-(?:top|left|right|bottom))?\s*:\s*[^;]*[1-9]""", RegexOption.IGNORE_CASE)
private val wrapperTags = setOf("div", "center", "section", "main", "table", "tbody", "tr")

private fun makeCanvasColor(r: Int, g: Int, b: Int, a: Double = 1.0): EmailCanvasColor? {
    if (a <= 0.05) return null
    val cr = r.coerceIn(0, 255)
    val cg = g.coerceIn(0, 255)
    val cb = b.coerceIn(0, 255)
    val css = "#%02x%02x%02x".format(cr, cg, cb)
    val argb = (0xff shl 24) or (cr shl 16) or (cg shl 8) or cb
    val lum = (0.2126 * cr + 0.7152 * cg + 0.0722 * cb) / 255.0
    return EmailCanvasColor(css, argb, lum < 0.45)
}

internal fun parseEmailColor(raw: String?): EmailCanvasColor? {
    val s = raw.orEmpty().replace(Regex("!important", RegexOption.IGNORE_CASE), "").trim().lowercase()
    if (s.isEmpty() || s in setOf("transparent", "none", "inherit", "initial", "unset")) return null
    namedEmailColors[s]?.let { (r, g, b) -> return makeCanvasColor(r, g, b) }
    hexColorRegex.matchEntire(s)?.let { m ->
        val h = m.groupValues[1]
        return when (h.length) {
            3, 4 -> {
                val r = "${h[0]}${h[0]}".toInt(16)
                val g = "${h[1]}${h[1]}".toInt(16)
                val b = "${h[2]}${h[2]}".toInt(16)
                val a = if (h.length == 4) "${h[3]}${h[3]}".toInt(16) / 255.0 else 1.0
                makeCanvasColor(r, g, b, a)
            }
            else -> {
                val r = h.substring(0, 2).toInt(16)
                val g = h.substring(2, 4).toInt(16)
                val b = h.substring(4, 6).toInt(16)
                val a = if (h.length == 8) h.substring(6, 8).toInt(16) / 255.0 else 1.0
                makeCanvasColor(r, g, b, a)
            }
        }
    }
    rgbColorRegex.matchEntire(s)?.let { m ->
        val r = m.groupValues[1].toDoubleOrNull() ?: return null
        val g = m.groupValues[2].toDoubleOrNull() ?: return null
        val b = m.groupValues[3].toDoubleOrNull() ?: return null
        val aStr = m.groupValues[4]
        val a = when {
            aStr.isEmpty() -> 1.0
            aStr.endsWith("%") -> (aStr.dropLast(1).toDoubleOrNull() ?: 100.0) / 100.0
            else -> aStr.toDoubleOrNull() ?: 1.0
        }
        return makeCanvasColor(r.toInt(), g.toInt(), b.toInt(), a)
    }
    return null
}

private fun extractBackgroundColor(decls: String?): EmailCanvasColor? {
    var found: EmailCanvasColor? = null
    for (part in decls.orEmpty().split(';')) {
        val idx = part.indexOf(':')
        if (idx < 0) continue
        val prop = part.substring(0, idx).trim().lowercase()
        val value = part.substring(idx + 1).trim()
        if (prop == "background-color") {
            parseEmailColor(value)?.let { found = it }
        } else if (prop == "background") {
            val cleaned = value
                .replace(Regex("""url\([^)]*\)""", RegexOption.IGNORE_CASE), " ")
                .replace(Regex("""[a-z-]+-gradient\([^)]*\)""", RegexOption.IGNORE_CASE), " ")
                .replace(Regex("!important", RegexOption.IGNORE_CASE), " ")
            val direct = parseEmailColor(cleaned)
            if (direct != null) {
                found = direct
            } else {
                for (tok in bgTokenRegex.findAll(cleaned)) {
                    val c = parseEmailColor(tok.value)
                    if (c != null) {
                        found = c
                        break
                    }
                }
            }
        }
    }
    return found
}

private fun hasExplicitPadding(el: Element): Boolean {
    if (paddingStyleRegex.containsMatchIn(el.attr("style"))) return true
    val cp = el.attr("cellpadding").trim().toIntOrNull() ?: 0
    return cp > 0
}

private fun isHiddenEmailElement(el: Element): Boolean {
    val st = el.attr("style").lowercase()
    return Regex("""display\s*:\s*none""").containsMatchIn(st) ||
        Regex("""visibility\s*:\s*hidden""").containsMatchIn(st) ||
        Regex("""mso-hide\s*:\s*all""").containsMatchIn(st) ||
        (Regex("""max-height\s*:\s*0(?:px|%|em|rem)?\b""").containsMatchIn(st) &&
            Regex("""overflow\s*:\s*hidden""").containsMatchIn(st))
}

private fun extractCssRuleBackground(cssText: String, targets: Set<String>): EmailCanvasColor? {
    val stripped = cssAtRuleRegex.replace(cssCommentRegex.replace(cssText, ""), "")
    var found: EmailCanvasColor? = null
    for (m in cssRuleRegex.findAll(stripped)) {
        val selectors = m.groupValues[1].split(',').map { it.trim().lowercase() }.filter { it.isNotEmpty() }
        if (selectors.any { it in targets }) {
            extractBackgroundColor(m.groupValues[2])?.let { found = it }
        }
    }
    return found
}

private fun isHttpUrl(raw: String): Boolean {
    val lower = raw.trim().lowercase()
    return lower.startsWith("http://") || lower.startsWith("https://")
}

internal fun prepareEmailForWebView(rawHtml: String, loadedImages: Map<String, String>): PreparedEmail {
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

    val cssAll = StringBuilder()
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
                val rewritten = rewriteCss(css)
                el.text(rewritten)
                cssAll.append('\n').append(rewritten)
            } else {
                cssAll.append('\n').append(css)
            }
        }
    }

    val cssText = cssAll.toString()
    val styleBodyBg = if (cssText.isNotBlank()) extractCssRuleBackground(cssText, setOf("body", "html")) else null

    fun visibleChildren(parent: Element): List<Element> =
        parent.children().filter { it.normalName() != "style" && it.normalName() != "img" && !isHiddenEmailElement(it) }

    var outerBg: EmailCanvasColor? = null
    var hasOuterPadding = false
    var isFullWidthTable = false

    val topChildren = visibleChildren(doc.body())
    val multiRoot = topChildren.size > 1
    var cur: Element? = topChildren.firstOrNull()
    var depth = 0
    while (cur != null && depth < 5) {
        val tag = cur.normalName()
        if (tag == "table") {
            val w = cur.attr("width").trim()
            val st = cur.attr("style").lowercase()
            if (w == "100%" || Regex("""width\s*:\s*100%""").containsMatchIn(st) || depth <= 1) {
                isFullWidthTable = true
            }
        }
        if (hasExplicitPadding(cur)) hasOuterPadding = true
        val inlineBg = extractBackgroundColor(cur.attr("style"))
        val attrBg = if (cur.hasAttr("bgcolor")) parseEmailColor(cur.attr("bgcolor")) else null
        val classBg = if (inlineBg == null && attrBg == null && cssText.isNotBlank()) {
            val targets = buildSet {
                val id = cur.attr("id").trim().lowercase()
                if (id.isNotEmpty()) add("#$id")
                cur.classNames().forEach { cls ->
                    if (cls.isNotBlank()) add(".${cls.lowercase()}")
                }
            }
            if (targets.isNotEmpty()) extractCssRuleBackground(cssText, targets) else null
        } else {
            null
        }
        val bg = inlineBg ?: attrBg ?: classBg
        if (bg != null) {
            outerBg = bg
            break
        }
        if (multiRoot && depth == 0) break
        if (tag !in wrapperTags) break
        val next = visibleChildren(cur)
        cur = next.singleOrNull()
        depth++
    }

    val hasRich = doc.body().selectFirst("style,table,font,img,[bgcolor],[background],[color],[style]") != null
    return PreparedEmail(
        html = doc.body().html(),
        externalUrls = urls.toList(),
        hasRichLayout = hasRich,
        outerBg = outerBg ?: styleBodyBg,
        hasOuterPadding = hasOuterPadding,
        isFullWidthTable = isFullWidthTable,
    )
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
    val skinIsDark = c.surfacePanel.luminance() < 0.45f
    val outerBg = prepared.outerBg
    val paperFallback = outerBg == null && prepared.hasRichLayout && skinIsDark
    val canvasDark = when {
        outerBg != null -> outerBg.isDark
        paperFallback -> false
        else -> skinIsDark
    }
    val backgroundHex = when {
        outerBg != null -> outerBg.css
        paperFallback -> "#ffffff"
        else -> c.surfacePanel.cssHex()
    }
    val bgColorInt = when {
        outerBg != null -> outerBg.argb
        paperFallback -> android.graphics.Color.WHITE
        else -> c.surfacePanel.toArgb()
    }
    val foregroundHex = when {
        outerBg != null -> if (canvasDark) "#e6ece9" else "#1c2422"
        paperFallback -> "#1c2422"
        else -> c.textBody.cssHex()
    }
    val linkHex = when {
        outerBg != null -> if (canvasDark) c.accent.cssHex() else "#0f6e52"
        paperFallback -> "#0f6e52"
        else -> c.accent.cssHex()
    }
    val borderHex = when {
        outerBg != null -> if (canvasDark) "#2d3835" else "#c6d0cc"
        paperFallback -> "#c6d0cc"
        else -> c.border.cssHex()
    }
    val bodyPadding = when {
        outerBg != null -> "0"
        paperFallback -> if (prepared.hasOuterPadding || prepared.isFullWidthTable) "0" else "14px"
        else -> "4px 0"
    }

    val document = remember(prepared.html, backgroundHex, foregroundHex, linkHex, borderHex, bodyPadding, canvasDark) {
        """
        <!doctype html><html><head>
        <meta charset="utf-8">
        <meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; form-action 'none'; base-uri 'none'">
        <meta name="viewport" content="width=device-width, initial-scale=1">
        <style>
        :root{color-scheme:${if (canvasDark) "dark" else "light"}}
        html,body{margin:0;padding:0;min-height:100%;background:$backgroundHex;color:$foregroundHex;
            font:15px/1.55 -apple-system,Roboto,Helvetica,Arial,sans-serif;overflow-wrap:break-word}
        body{padding:$bodyPadding}
        body>:first-child{margin-top:0}body>:last-child{margin-bottom:0}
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
