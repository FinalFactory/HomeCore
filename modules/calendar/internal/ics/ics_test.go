package ics

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRFC5545(t *testing.T) {
	var b strings.Builder
	start := time.Date(2026, 12, 22, 10, 30, 0, 0, time.FixedZone("CET", 3600))
	title := strings.Repeat("🎄Ü", 32)
	err := Write(&b, []Event{{ID: "xyz", Title: title, Start: start, End: start.Add(time.Hour), Updated: start, Location: "a,b;c", Description: "a\\b\r\nBEGIN:VEVENT\nnext"}})
	if err != nil {
		t.Fatal(err)
	}
	raw := b.String()
	for _, line := range strings.Split(raw, "\r\n") {
		if len(line) > 75 || !utf8.ValidString(line) || strings.ContainsAny(line, "\r\n") {
			t.Errorf("bad line %q", line)
		}
	}
	raw = strings.ReplaceAll(raw, "\r\n ", "")
	for _, want := range []string{"BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:", "UID:xyz@homecore", "DTSTAMP:20261222T093000Z", "DTSTART:20261222T093000Z", "DTEND:20261222T103000Z", "SUMMARY:" + title, `LOCATION:a\,b\;c`, `DESCRIPTION:a\\b\nBEGIN:VEVENT\nnext`, "END:VEVENT\r\nEND:VCALENDAR\r\n"} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %q", want)
		}
	}
}
