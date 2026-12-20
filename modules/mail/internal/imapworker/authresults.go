package imapworker

import (
	"regexp"
	"strings"

	"github.com/emersion/go-message/mail"
)

type authResults struct{ SPF, DKIM, DMARC string }

var verdict = regexp.MustCompile(`(?i)^\s*(spf|dkim|dmarc)\s*=\s*(pass|fail|softfail|neutral|none|temperror|permerror|policy)\b`)

func authenticationResults(h mail.Header, a Account) authResults {
	result := authResults{"none", "none", "none"}
	domain := strings.TrimPrefix(strings.ToLower(a.IMAPHost), "imap.")
	fields := h.FieldsByKey("Authentication-Results")
	for fields.Next() {
		parts := strings.Split(fields.Value(), ";")
		names := strings.Fields(strings.ToLower(parts[0]))
		if len(names) == 0 {
			continue
		}
		host := names[0]
		if a.Provider == "gmail" || domain == "gmail.com" {
			if host != "mx.google.com" {
				continue
			}
		} else if domain == "" || host != domain && !strings.HasSuffix(host, "."+domain) {
			continue
		}
		for _, part := range parts[1:] {
			match := verdict.FindStringSubmatch(part)
			if match == nil {
				continue
			}
			value := strings.ToLower(match[2])
			switch strings.ToLower(match[1]) {
			case "spf":
				result.SPF = value
			case "dkim":
				result.DKIM = value
			case "dmarc":
				result.DMARC = value
			}
		}
		break
	}
	return result
}
