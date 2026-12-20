package smtp

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/mail/internal/blob"
	sdk "github.com/homecore/homecore/sdk/go"
)

type AccountConfig struct {
	Host        string
	Port        int
	Username    string
	Password    string
	FromAddress string
	FromName    string
}

type OutgoingMessage struct {
	To          []string
	Cc          []string
	Bcc         []string
	Subject     string
	BodyPlain   string
	InReplyTo   string
	Attachments []Attachment
}

// Send submits mail directly through the account's real SMTP server to preserve SPF/DKIM/DMARC.
func Send(acc AccountConfig, msg OutgoingMessage) (string, error) {
	msgID := fmt.Sprintf("<%s@homecore.local>", uuid.NewString())
	raw, recipients, err := prepare(acc, msg, msgID)
	if err != nil {
		return "", err
	}
	if acc.Port != 465 && acc.Port != 587 {
		return "", ErrInvalid
	}
	addr := net.JoinHostPort(acc.Host, fmt.Sprintf("%d", acc.Port))
	tlsCfg := &tls.Config{ServerName: acc.Host, MinVersion: tls.VersionTLS12}
	auth := smtp.PlainAuth("", acc.Username, acc.Password, acc.Host)

	var client *smtp.Client

	if acc.Port == 465 {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 15 * time.Second}, "tcp", addr, tlsCfg)
		if err != nil {
			return "", fmt.Errorf("smtp tls dial %s: %w", addr, err)
		}
		_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
		client, err = smtp.NewClient(conn, acc.Host)
		if err != nil {
			_ = conn.Close()
			return "", fmt.Errorf("smtp client: %w", err)
		}
	} else {
		conn, err := net.DialTimeout("tcp", addr, 15*time.Second)
		if err != nil {
			return "", fmt.Errorf("smtp dial %s: %w", addr, err)
		}
		_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
		client, err = smtp.NewClient(conn, acc.Host)
		if err != nil {
			_ = conn.Close()
			return "", fmt.Errorf("smtp client: %w", err)
		}
		if ok, _ := client.Extension("STARTTLS"); !ok {
			client.Close()
			return "", errors.New("STARTTLS required")
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			_ = client.Close()
			return "", fmt.Errorf("smtp starttls: %w", err)
		}
	}
	defer client.Close()

	if err = client.Auth(auth); err != nil {
		return "", fmt.Errorf("smtp auth: %w", err)
	}
	if err = client.Mail(acc.FromAddress); err != nil {
		return "", fmt.Errorf("smtp MAIL FROM: %w", err)
	}
	for _, rcpt := range recipients {
		if err = client.Rcpt(rcpt); err != nil {
			return "", fmt.Errorf("smtp RCPT TO %s: %w", rcpt, err)
		}
	}
	w, err := client.Data()
	if err != nil {
		return "", fmt.Errorf("smtp DATA: %w", err)
	}
	if _, err = w.Write([]byte(raw)); err != nil {
		return "", err
	}
	if err = w.Close(); err != nil {
		return "", err
	}
	_ = client.Quit()
	return msgID, nil
}

var ErrInvalid = errors.New("invalid sender, recipients or headers")
var reference = regexp.MustCompile(`^<[^<>\s]{1,998}>$`)

func unsafeHeader(s string) bool { return strings.ContainsAny(s, "\r\n") || sdk.CleanUTF8(s) != s }

func prepare(acc AccountConfig, msg OutgoingMessage, msgID string) (string, []string, error) {
	count := len(msg.To) + len(msg.Cc) + len(msg.Bcc)
	if count < 1 || count > 100 || unsafeHeader(acc.FromName) || unsafeHeader(acc.FromAddress) || unsafeHeader(msg.Subject) || unsafeHeader(msg.InReplyTo) || (msg.InReplyTo != "" && !reference.MatchString(msg.InReplyTo)) {
		return "", nil, ErrInvalid
	}
	from, err := mail.ParseAddress(acc.FromAddress)
	if err != nil || from.Address != acc.FromAddress {
		return "", nil, ErrInvalid
	}
	from.Name = acc.FromName
	seen := map[string]bool{}
	var recipients []string
	var b strings.Builder
	b.WriteString("From: " + from.String() + "\r\n")
	for _, group := range []struct {
		name      string
		addresses []string
	}{{"To", msg.To}, {"Cc", msg.Cc}, {"", msg.Bcc}} {
		var visible []string
		for _, raw := range group.addresses {
			addr, err := mail.ParseAddress(raw)
			if err != nil || unsafeHeader(raw) || unsafeHeader(addr.Name) || unsafeHeader(addr.Address) {
				return "", nil, ErrInvalid
			}
			key := strings.ToLower(addr.Address)
			if seen[key] {
				continue
			}
			seen[key] = true
			recipients = append(recipients, addr.Address)
			if group.name != "" {
				visible = append(visible, addr.String())
			}
		}
		if len(visible) > 0 {
			b.WriteString(group.name + ": " + strings.Join(visible, ", ") + "\r\n")
		}
	}
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", msg.Subject) + "\r\n")
	b.WriteString("Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("Message-ID: " + msgID + "\r\n")
	if msg.InReplyTo != "" {
		b.WriteString("In-Reply-To: " + msg.InReplyTo + "\r\n")
		b.WriteString("References: " + msg.InReplyTo + "\r\n")
	}
	b.WriteString("MIME-Version: 1.0\r\n")
	if len(msg.Attachments) > 0 {
		if err := writeMixed(&b, msg); err != nil {
			return "", nil, err
		}
		return b.String(), recipients, nil
	}
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("\r\n")
	b.WriteString(strings.ReplaceAll(msg.BodyPlain, "\r\n", "\n"))
	return b.String(), recipients, nil
}

const MaxAttachmentBytes = 10 << 20

type Attachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Data        []byte `json:"data_base64"`
}

// ValidateAttachments normalizes metadata for both the SMTP and local sent copies.
func ValidateAttachments(files []Attachment) error {
	remaining := MaxAttachmentBytes
	for i := range files {
		f := &files[i]
		if f.Data == nil {
			return errors.New("missing attachment data")
		}
		remaining -= len(f.Data)
		if remaining < 0 {
			return errors.New("attachments exceed 10 MB")
		}
		f.Filename = blob.Filename(f.Filename)
		if f.ContentType == "" {
			f.ContentType = "application/octet-stream"
		}
		typ, _, err := mime.ParseMediaType(f.ContentType)
		if err != nil || !strings.Contains(typ, "/") || unsafeHeader(f.ContentType) || len(typ) > 255 {
			return errors.New("invalid attachment content type")
		}
		f.ContentType = typ
	}
	return nil
}

func writeMixed(b *strings.Builder, msg OutgoingMessage) error {
	if err := ValidateAttachments(msg.Attachments); err != nil {
		return ErrInvalid
	}
	mixed := multipart.NewWriter(b)
	b.WriteString("Content-Type: " + mime.FormatMediaType("multipart/mixed", map[string]string{"boundary": mixed.Boundary()}) + "\r\n\r\n")
	text, err := mixed.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/plain; charset=UTF-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return err
	}
	qp := quotedprintable.NewWriter(text)
	if _, err = qp.Write([]byte(msg.BodyPlain)); err != nil {
		return err
	}
	if err = qp.Close(); err != nil {
		return err
	}
	for _, f := range msg.Attachments {
		part, err := mixed.CreatePart(textproto.MIMEHeader{
			"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": f.Filename})},
			"Content-Type":              {f.ContentType},
			"Content-Transfer-Encoding": {"base64"},
		})
		if err != nil {
			return err
		}
		// 57 octets encode to a full 76-character MIME line.
		var line [78]byte
		for data := f.Data; len(data) > 0; {
			n := min(57, len(data))
			base64.StdEncoding.Encode(line[:], data[:n])
			end := base64.StdEncoding.EncodedLen(n)
			line[end], line[end+1] = '\r', '\n'
			if _, err := part.Write(line[:end+2]); err != nil {
				return err
			}
			data = data[n:]
		}
	}
	return mixed.Close()
}
