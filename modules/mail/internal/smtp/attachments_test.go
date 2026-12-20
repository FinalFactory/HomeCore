package smtp

import (
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

func TestMixedMessage(t *testing.T) {
	acc := AccountConfig{FromAddress: "sender@example.org"}
	msg := OutgoingMessage{To: []string{"to@example.org"}, Bcc: []string{"secret@example.org"}, BodyPlain: "Grüße\nNext"}
	raw, _, err := prepare(acc, msg, "<id>")
	if err != nil || !strings.Contains(raw, "Content-Type: text/plain;") || strings.Contains(raw, "multipart/") {
		t.Fatal(err, raw)
	}
	content := strings.Repeat("\x00\xff", 100)
	msg.Attachments = []Attachment{{Filename: "..\\docs/Grüße.pdf", ContentType: "application/pdf", Data: []byte(content)}, {Filename: "\r\n", Data: []byte{}}}
	raw, _, err = prepare(acc, msg, "<id>")
	if err != nil || strings.Contains(raw, "secret@example.org") {
		t.Fatal(err, raw)
	}
	parsed, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	typ, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	if err != nil || typ != "multipart/mixed" {
		t.Fatal(err, typ)
	}
	parts := multipart.NewReader(parsed.Body, params["boundary"])
	body, err := parts.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	text, err := io.ReadAll(body)
	if err != nil || string(text) != "Grüße\r\nNext" {
		t.Fatal(err, string(text))
	}
	for i, name := range []string{"Grüße.pdf", "attachment.bin"} {
		part, err := parts.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		if part.FileName() != name || part.Header.Get("Content-Transfer-Encoding") != "base64" {
			t.Fatal(part.Header)
		}
		data, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
		if err != nil || string(data) != string(msg.Attachments[i].Data) {
			t.Fatal(err, data)
		}
	}
	if _, err := parts.NextPart(); err != io.EOF {
		t.Fatal(err)
	}
}

func TestAttachmentLimits(t *testing.T) {
	files := []Attachment{{Filename: "x", Data: make([]byte, 10<<20)}, {Filename: "y", Data: []byte{}}}
	if err := ValidateAttachments(files); err != nil {
		t.Fatal(err)
	}
	files[1].Data = []byte("x")
	if ValidateAttachments(files) == nil {
		t.Fatal("accepted oversized combined payload")
	}
	files[1].Data = nil
	if ValidateAttachments(files) == nil {
		t.Fatal("accepted missing data")
	}
	files[0].ContentType = "text/plain\r\nBcc: attacker@example.org"
	if ValidateAttachments(files[:1]) == nil {
		t.Fatal("accepted untrusted MIME header")
	}
}
