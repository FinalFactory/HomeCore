// Package htmlsafe sanitizes HTML emails for safe iframe rendering while
// preserving typography, layout tables, inline styles, <style> rules, safe
// links, and embedded cid: images.
package htmlsafe

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"net/url"
	"regexp"
	"strings"

	_ "github.com/emersion/go-message/charset"
	"github.com/emersion/go-message/mail"
	sdk "github.com/homecore/homecore/sdk/go"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	maxHTMLBytes    = 5 << 20
	maxCIDImageSize = 3 << 20
	maxCIDTotalSize = 10 << 20
)

// Elements whose entire subtree is removed.
var dropSubtree = map[string]bool{
	"script":   true,
	"noscript": true,
	"iframe":   true,
	"frame":    true,
	"frameset": true,
	"object":   true,
	"embed":    true,
	"applet":   true,
	"base":     true,
	"meta":     true,
	"link":     true,
	"title":    true,
	"audio":    true,
	"video":    true,
	"source":   true,
	"track":    true,
	"canvas":   true,
	"svg":      true,
	"math":     true,
	"template": true,
	"portal":   true,
	"input":    true,
	"select":   true,
	"option":   true,
	"optgroup": true,
	"textarea": true,
}

// Allowed email HTML elements. Unknown or unwrapped elements (like <form>,
// <font>-like wrappers, custom tags) have their children preserved safely.
var allowedTags = map[string]bool{
	"a": true, "abbr": true, "address": true, "article": true, "aside": true,
	"b": true, "bdi": true, "bdo": true, "big": true, "blockquote": true, "br": true,
	"caption": true, "center": true, "cite": true, "code": true, "col": true, "colgroup": true,
	"dd": true, "del": true, "details": true, "dfn": true, "dir": true, "div": true, "dl": true, "dt": true,
	"em": true,
	"figcaption": true, "figure": true, "font": true, "footer": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "header": true, "hr": true,
	"i": true, "img": true, "ins": true,
	"kbd": true,
	"li": true,
	"main": true, "mark": true,
	"nav": true,
	"ol": true,
	"p": true, "picture": true, "pre": true,
	"q": true,
	"s": true, "samp": true, "section": true, "small": true, "span": true, "strike": true, "strong": true, "sub": true, "summary": true, "sup": true,
	"table": true, "tbody": true, "td": true, "tfoot": true, "th": true, "thead": true, "time": true, "tr": true, "tt": true,
	"u": true, "ul": true,
	"var": true,
	"wbr": true,
}

var globalAttrs = map[string]bool{
	"id": true, "class": true, "title": true, "dir": true, "lang": true, "role": true,
	"align": true, "valign": true, "bgcolor": true, "width": true, "height": true,
	"style": true, "background": true,
}

var tagAttrs = map[string]map[string]bool{
	"a":     {"href": true, "name": true},
	"img":   {"src": true, "alt": true, "border": true, "hspace": true, "vspace": true},
	"table": {"border": true, "cellpadding": true, "cellspacing": true, "rules": true, "frame": true, "summary": true},
	"td":    {"colspan": true, "rowspan": true, "headers": true, "scope": true, "nowrap": true, "axis": true},
	"th":    {"colspan": true, "rowspan": true, "headers": true, "scope": true, "nowrap": true, "axis": true},
	"col":   {"span": true},
	"colgroup": {"span": true},
	"font":  {"color": true, "face": true, "size": true},
	"ol":    {"start": true, "type": true, "reversed": true},
	"ul":    {"type": true},
	"li":    {"value": true, "type": true},
	"hr":    {"noshade": true, "size": true, "color": true},
	"details": {"open": true},
}

var safeRasterMIME = map[string]bool{
	"image/png":                true,
	"image/jpeg":               true,
	"image/jpg":                true,
	"image/gif":                true,
	"image/webp":               true,
	"image/avif":               true,
	"image/bmp":                true,
	"image/x-icon":             true,
	"image/vnd.microsoft.icon": true,
}

var (
	reCSSComment      = regexp.MustCompile(`(?s)/\*.*?\*/`)
	reCSSImport       = regexp.MustCompile(`(?i)@import\b[^;]*;?`)
	reCSSCharset      = regexp.MustCompile(`(?i)@charset\b[^;]*;?`)
	reCSSURL          = regexp.MustCompile(`(?i)url\(\s*['"]?([^)'"]+)['"]?\s*\)`)
	reCSSDangerProp   = regexp.MustCompile(`(?i)(?:expression\s*\(|behavior\s*:|-moz-binding\s*:|-webkit-binding\s*:|javascript\s*:|vbscript\s*:)`)
	reCSSFixedPos     = regexp.MustCompile(`(?i)\bposition\s*:\s*fixed\b`)
	reCSSCloseStyle   = regexp.MustCompile(`(?i)</style`)
	reDataImagePrefix = regexp.MustCompile(`(?i)^data:(image/(?:png|jpeg|jpg|gif|webp|avif|bmp|x-icon|vnd\.microsoft\.icon));base64,[a-z0-9+/=\s]+$`)
)

// NormalizeCID canonicalizes a MIME Content-ID header or cid: URI value.
func NormalizeCID(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 4 && strings.EqualFold(s[:4], "cid:") {
		s = s[4:]
	}
	s = strings.Trim(s, "<> \t\r\n")
	if unesc, err := url.PathUnescape(s); err == nil && unesc != "" {
		s = unesc
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// SafeImageDataURI encodes raster image bytes as a data: URI when the MIME type
// is an allowed raster image format.
func SafeImageDataURI(contentType string, data []byte) (string, bool) {
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", false
	}
	media = strings.ToLower(strings.TrimSpace(media))
	if media == "image/jpg" {
		media = "image/jpeg"
	}
	if !safeRasterMIME[media] || len(data) == 0 {
		return "", false
	}
	return "data:" + media + ";base64," + base64.StdEncoding.EncodeToString(data), true
}

// ExtractHTMLFromMIME parses a raw RFC 5322 / MIME message, extracts its HTML
// parts and inline cid: raster images, and returns sanitized email HTML.
func ExtractHTMLFromMIME(raw []byte) string {
	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	defer mr.Close()

	var htmlParts strings.Builder
	cidImages := make(map[string]string)
	var cidTotal int

	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
		ctHeader := p.Header.Get("Content-Type")
		media, _, _ := mime.ParseMediaType(ctHeader)
		media = strings.ToLower(strings.TrimSpace(media))
		cid := NormalizeCID(p.Header.Get("Content-ID"))

		switch h := p.Header.(type) {
		case *mail.InlineHeader:
			if media == "" {
				if parsed, _, err := h.ContentType(); err == nil {
					media = strings.ToLower(strings.TrimSpace(parsed))
				}
			}
			if media == "text/html" {
				if htmlParts.Len() < maxHTMLBytes {
					limit := int64(maxHTMLBytes - htmlParts.Len())
					if data, err := io.ReadAll(io.LimitReader(p.Body, limit)); err == nil {
						htmlParts.WriteString(sdk.CleanUTF8(string(data)))
					}
				}
			} else if cid != "" && safeRasterMIME[media] && cidTotal < maxCIDTotalSize {
				if data, err := io.ReadAll(io.LimitReader(p.Body, maxCIDImageSize+1)); err == nil && len(data) <= maxCIDImageSize {
					if uri, ok := SafeImageDataURI(media, data); ok {
						cidImages[cid] = uri
						cidTotal += len(data)
					}
				}
			}
		case *mail.AttachmentHeader:
			if cid != "" && safeRasterMIME[media] && cidTotal < maxCIDTotalSize {
				if data, err := io.ReadAll(io.LimitReader(p.Body, maxCIDImageSize+1)); err == nil && len(data) <= maxCIDImageSize {
					if uri, ok := SafeImageDataURI(media, data); ok {
						cidImages[cid] = uri
						cidTotal += len(data)
					}
				}
			}
		}
	}

	if htmlParts.Len() == 0 {
		return ""
	}
	return Sanitize(htmlParts.String(), cidImages)
}

// Sanitize cleans raw HTML for safe display inside a sandboxed email reader,
// preserving <style> blocks, inline CSS, tables, fonts, safe links, and cid:
// inline images.
func Sanitize(rawHTML string, cidImages map[string]string) string {
	rawHTML = sdk.CleanUTF8(rawHTML)
	if strings.TrimSpace(rawHTML) == "" {
		return ""
	}
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return ""
	}

	// Normalize cid map keys once.
	cids := make(map[string]string, len(cidImages))
	for k, v := range cidImages {
		if nk := NormalizeCID(k); nk != "" && reDataImagePrefix.MatchString(v) {
			cids[nk] = v
		}
	}

	var styles []string
	var bodyNode *html.Node
	var walkHead func(*html.Node)
	walkHead = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "body":
				if bodyNode == nil {
					bodyNode = n
				}
				return
			case "style":
				if css := sanitizeCSS(textContent(n), cids, false); css != "" {
					styles = append(styles, css)
				}
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walkHead(c)
		}
	}
	walkHead(doc)

	root := bodyNode
	if root == nil {
		root = doc
	}

	out := &html.Node{Type: html.DocumentNode}
	for _, css := range styles {
		appendStyleNode(out, css)
	}

	// Wrap body content in a div that preserves <body>'s visual attributes
	// (bgcolor, background, style, text color, dir, class).
	container := out
	if bodyNode != nil {
		wrapper := buildBodyWrapper(bodyNode, cids)
		if wrapper != nil {
			out.AppendChild(wrapper)
			container = wrapper
		}
	}

	var copyChildren func(src, dst *html.Node)
	copyChildren = func(src, dst *html.Node) {
		for c := src.FirstChild; c != nil; c = c.NextSibling {
			switch c.Type {
			case html.TextNode:
				dst.AppendChild(&html.Node{Type: html.TextNode, Data: c.Data})
			case html.ElementNode:
				tag := strings.ToLower(c.Data)
				if dropSubtree[tag] {
					continue
				}
				if tag == "style" {
					if css := sanitizeCSS(textContent(c), cids, false); css != "" {
						appendStyleNode(dst, css)
					}
					continue
				}
				if !allowedTags[tag] {
					// Unwrap unknown/form/button tags so their text/layout survives safely.
					copyChildren(c, dst)
					continue
				}
				el := &html.Node{
					Type:     html.ElementNode,
					Data:     tag,
					DataAtom: atom.Lookup([]byte(tag)),
					Attr:     sanitizeAttrs(tag, c.Attr, cids),
				}
				dst.AppendChild(el)
				copyChildren(c, el)
			}
		}
	}
	copyChildren(root, container)

	var buf bytes.Buffer
	for c := out.FirstChild; c != nil; c = c.NextSibling {
		if err := html.Render(&buf, c); err != nil {
			return ""
		}
	}
	return buf.String()
}

func buildBodyWrapper(body *html.Node, cids map[string]string) *html.Node {
	var attrs []html.Attribute
	var extraStyle strings.Builder
	var existingStyle string
	for _, a := range body.Attr {
		key := strings.ToLower(a.Key)
		val := strings.TrimSpace(a.Val)
		if val == "" {
			continue
		}
		switch key {
		case "class", "dir", "lang", "bgcolor":
			attrs = append(attrs, html.Attribute{Key: key, Val: val})
			if key == "bgcolor" {
				extraStyle.WriteString("background-color:")
				extraStyle.WriteString(sanitizeColorValue(val))
				extraStyle.WriteByte(';')
			}
		case "text":
			if col := sanitizeColorValue(val); col != "" {
				extraStyle.WriteString("color:")
				extraStyle.WriteString(col)
				extraStyle.WriteByte(';')
			}
		case "background":
			if safe := sanitizeImageURL(val, cids); safe != "" {
				attrs = append(attrs, html.Attribute{Key: "background", Val: safe})
			}
		case "style":
			existingStyle = sanitizeCSS(val, cids, true)
		}
	}
	mergedStyle := strings.TrimSpace(extraStyle.String() + existingStyle)
	if mergedStyle != "" {
		attrs = append(attrs, html.Attribute{Key: "style", Val: mergedStyle})
	}
	if len(attrs) == 0 {
		return nil
	}
	return &html.Node{
		Type:     html.ElementNode,
		Data:     "div",
		DataAtom: atom.Div,
		Attr:     attrs,
	}
}

func sanitizeColorValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) == 0 || len(v) > 32 || strings.ContainsAny(v, ";{}<>\"'()") {
		return ""
	}
	return v
}

func appendStyleNode(dst *html.Node, css string) {
	styleEl := &html.Node{
		Type:     html.ElementNode,
		Data:     "style",
		DataAtom: atom.Style,
	}
	styleEl.AppendChild(&html.Node{Type: html.TextNode, Data: css})
	dst.AppendChild(styleEl)
}

func textContent(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		}
	}
	return b.String()
}

func sanitizeAttrs(tag string, attrs []html.Attribute, cids map[string]string) []html.Attribute {
	out := make([]html.Attribute, 0, len(attrs))
	allowedForTag := tagAttrs[tag]
	hasHref := false

	for _, a := range attrs {
		if a.Namespace != "" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(a.Key))
		if strings.HasPrefix(key, "on") {
			continue
		}
		if !globalAttrs[key] && !allowedForTag[key] {
			continue
		}
		val := strings.TrimSpace(a.Val)
		switch key {
		case "style":
			val = sanitizeCSS(val, cids, true)
			if val == "" {
				continue
			}
		case "href":
			val = sanitizeLinkURL(val)
			if val == "" {
				continue
			}
			hasHref = true
		case "src", "background":
			val = sanitizeImageURL(val, cids)
			if val == "" {
				continue
			}
		}
		out = append(out, html.Attribute{Key: key, Val: val})
	}
	if tag == "a" && hasHref {
		out = append(out,
			html.Attribute{Key: "target", Val: "_blank"},
			html.Attribute{Key: "rel", Val: "noopener noreferrer"},
		)
	}
	return out
}

func sanitizeLinkURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "#") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return raw
	default:
		return ""
	}
}

func sanitizeImageURL(raw string, cids map[string]string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if len(raw) >= 4 && strings.EqualFold(raw[:4], "cid:") {
		if dataURI, ok := cids[NormalizeCID(raw)]; ok {
			return dataURI
		}
		return ""
	}
	if reDataImagePrefix.MatchString(raw) {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host != "" {
			return raw
		}
	}
	return ""
}

func sanitizeCSS(css string, cids map[string]string, inline bool) string {
	if strings.TrimSpace(css) == "" {
		return ""
	}
	css = reCSSComment.ReplaceAllString(css, "")
	css = reCSSCloseStyle.ReplaceAllString(css, "")
	css = reCSSImport.ReplaceAllString(css, "")
	css = reCSSCharset.ReplaceAllString(css, "")
	css = reCSSFixedPos.ReplaceAllString(css, "position:static")

	// Neutralize any dangerous legacy CSS execution directives.
	if reCSSDangerProp.MatchString(css) {
		if inline {
			var safe []string
			for _, decl := range strings.Split(css, ";") {
				decl = strings.TrimSpace(decl)
				if decl != "" && !reCSSDangerProp.MatchString(decl) {
					safe = append(safe, decl)
				}
			}
			css = strings.Join(safe, "; ")
		} else {
			css = reCSSDangerProp.ReplaceAllString(css, "invalid:")
		}
	}

	// Sanitize url(...) references: resolve cid:, preserve safe http(s) & raster data:.
	css = reCSSURL.ReplaceAllStringFunc(css, func(match string) string {
		sub := reCSSURL.FindStringSubmatch(match)
		if len(sub) < 2 {
			return "none"
		}
		rawURL := strings.TrimSpace(sub[1])
		safe := sanitizeImageURL(rawURL, cids)
		if safe == "" {
			return "none"
		}
		return `url("` + strings.ReplaceAll(safe, `"`, `%22`) + `")`
	})

	return strings.TrimSpace(css)
}
