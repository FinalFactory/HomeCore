package htmlsafe

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestSanitizePreservesEmailLayoutAndStripsThreats(t *testing.T) {
	raw := `<!doctype html>
<html>
<head>
  <title>Hidden Title</title>
  <style>
    @import url("https://evil.example/a.css");
    body { font-family: Arial, sans-serif; background: #f4f4f5; }
    .card { padding: 24px; color: #111827; position: fixed; background-image: url("https://cdn.example.com/bg.png"); }
    .bad { background: url("javascript:alert(1)"); }
  </style>
</head>
<body bgcolor="#f4f4f5" style="margin:0; font-family: Arial, sans-serif;">
  <script>alert('xss')</script>
  <iframe src="https://evil.example"></iframe>
  <table width="600" cellpadding="0" cellspacing="0" bgcolor="#ffffff" style="border-radius:8px; margin:0 auto;">
    <tr>
      <td align="center" style="padding:20px; font-size:16px; color:#1f2937;" onclick="alert(1)">
        <img src="cid:logo@example.org" alt="Logo" width="120">
        <img src="https://cdn.example.com/hero.png" alt="Hero" onerror="alert(2)">
        <img src="javascript:alert(3)" alt="Bad">
        <p style="font-family: Georgia, serif;">Hello <strong>World</strong></p>
        <a href="https://example.org/track" style="display:inline-block; background:#10b981; color:#fff; padding:10px 18px;">Open</a>
        <a href="javascript:alert(4)">Evil Link</a>
      </td>
    </tr>
  </table>
</body>
</html>`

	tinyPNG := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	out := Sanitize(raw, map[string]string{"<logo@example.org>": tinyPNG})

	for _, want := range []string{
		"<style>",
		"font-family: Arial, sans-serif",
		`bgcolor="#f4f4f5"`,
		`width="600"`,
		`cellpadding="0"`,
		`border-radius:8px`,
		`font-family: Georgia, serif`,
		tinyPNG,
		`src="https://cdn.example.com/hero.png"`,
		`href="https://example.org/track"`,
		`target="_blank"`,
		`rel="noopener noreferrer"`,
		`position:static`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected sanitized HTML to contain %q\nGOT:\n%s", want, out)
		}
	}

	for _, forbid := range []string{
		"<script",
		"<iframe",
		"Hidden Title",
		"@import",
		"onclick",
		"onerror",
		"javascript:",
		"position: fixed",
	} {
		if strings.Contains(strings.ToLower(out), strings.ToLower(forbid)) {
			t.Fatalf("expected sanitized HTML NOT to contain %q\nGOT:\n%s", forbid, out)
		}
	}
}

func TestExtractHTMLFromMIMEWithCIDImage(t *testing.T) {
	pngBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x01}
	rawMIME := strings.Join([]string{
		"From: sender@example.org",
		"To: user@example.org",
		"Subject: Styled Email",
		"MIME-Version: 1.0",
		`Content-Type: multipart/related; boundary="rel-bound"`,
		"",
		"--rel-bound",
		"Content-Type: text/html; charset=utf-8",
		"",
		`<html><body style="font-family:Helvetica"><img src="cid:inline-1@example.org" alt="Banner"><p style="color:#222">Styled body</p></body></html>`,
		"--rel-bound",
		"Content-Type: image/png",
		"Content-Transfer-Encoding: base64",
		"Content-ID: <inline-1@example.org>",
		"Content-Disposition: inline",
		"",
		base64.StdEncoding.EncodeToString(pngBytes),
		"--rel-bound--",
		"",
	}, "\r\n")

	got := ExtractHTMLFromMIME([]byte(rawMIME))
	wantData := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	if !strings.Contains(got, wantData) {
		t.Fatalf("expected resolved cid data URI in extracted HTML, got:\n%s", got)
	}
	if !strings.Contains(got, "font-family:Helvetica") || !strings.Contains(got, "color:#222") {
		t.Fatalf("expected inline styles preserved, got:\n%s", got)
	}
}
