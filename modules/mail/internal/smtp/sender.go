package smtp

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/google/uuid"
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
	To        []string
	Cc        []string
	Subject   string
	BodyPlain string
	InReplyTo string
}

// Send submits mail directly through the account's real SMTP server to preserve SPF/DKIM/DMARC.
func Send(acc AccountConfig, msg OutgoingMessage) (string, error) {
	if len(msg.To) == 0 {
		return "", fmt.Errorf("at least one recipient is required")
	}
	msgID := fmt.Sprintf("<%s@homecore.local>", uuid.NewString())
	raw := buildRFC5322(acc, msg, msgID)
	addr := net.JoinHostPort(acc.Host, fmt.Sprintf("%d", acc.Port))
	recipients := append(append([]string{}, msg.To...), msg.Cc...)

	tlsCfg := &tls.Config{ServerName: acc.Host, MinVersion: tls.VersionTLS12}
	auth := smtp.PlainAuth("", acc.Username, acc.Password, acc.Host)

	var client *smtp.Client
	var err error
	if acc.Port == 465 {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 15 * time.Second}, "tcp", addr, tlsCfg)
		if err != nil {
			return "", fmt.Errorf("smtp tls dial %s: %w", addr, err)
		}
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
		client, err = smtp.NewClient(conn, acc.Host)
		if err != nil {
			_ = conn.Close()
			return "", fmt.Errorf("smtp client: %w", err)
		}
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsCfg); err != nil {
				_ = client.Close()
				return "", fmt.Errorf("smtp starttls: %w", err)
			}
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
		rcpt = strings.TrimSpace(rcpt)
		if rcpt == "" {
			continue
		}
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

func buildRFC5322(acc AccountConfig, msg OutgoingMessage, msgID string) string {
	fromHeader := acc.FromAddress
	if acc.FromName != "" {
		fromHeader = fmt.Sprintf("%s <%s>", acc.FromName, acc.FromAddress)
	}
	var b strings.Builder
	b.WriteString("From: " + fromHeader + "\r\n")
	b.WriteString("To: " + strings.Join(msg.To, ", ") + "\r\n")
	if len(msg.Cc) > 0 {
		b.WriteString("Cc: " + strings.Join(msg.Cc, ", ") + "\r\n")
	}
	b.WriteString("Subject: " + msg.Subject + "\r\n")
	b.WriteString("Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("Message-ID: " + msgID + "\r\n")
	if msg.InReplyTo != "" {
		b.WriteString("In-Reply-To: " + msg.InReplyTo + "\r\n")
		b.WriteString("References: " + msg.InReplyTo + "\r\n")
	}
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("\r\n")
	b.WriteString(strings.ReplaceAll(msg.BodyPlain, "\r\n", "\n"))
	return b.String()
}
