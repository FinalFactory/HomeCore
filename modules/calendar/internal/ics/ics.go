package ics

import (
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

type Event struct {
	ID          string    `json:"id"`
	CalendarID  string    `json:"calendar_id"`
	Title       string    `json:"title"`
	Location    string    `json:"location"`
	Description string    `json:"description"`
	Start       time.Time `json:"start_iso"`
	End         time.Time `json:"end_iso"`
	Updated     time.Time `json:"updated_at"`
}

var escape = strings.NewReplacer("\\", "\\\\", "\r\n", "\\n", "\r", "\\n", "\n", "\\n", ",", "\\,", ";", "\\;")

func line(b *strings.Builder, key, value string) {
	value = strings.Map(func(r rune) rune {
		if r < 32 && r != '\t' && r != '\r' && r != '\n' || r == 127 {
			return -1
		}
		return r
	}, value)
	n := 0
	for _, r := range key + ":" + escape.Replace(value) {
		size := utf8.RuneLen(r)
		if n+size > 75 {
			b.WriteString("\r\n ")
			n = 1
		}
		b.WriteRune(r)
		n += size
	}
	b.WriteString("\r\n")
}

func Write(w io.Writer, events []Event) error {
	const format = "20060102T150405Z"
	if _, err := io.WriteString(w, "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//HomeCore//Calendar//EN\r\n"); err != nil {
		return err
	}
	for _, e := range events {
		var b strings.Builder
		line(&b, "BEGIN", "VEVENT")
		line(&b, "UID", e.ID+"@homecore")
		line(&b, "DTSTAMP", e.Updated.UTC().Format(format))
		line(&b, "DTSTART", e.Start.UTC().Format(format))
		line(&b, "DTEND", e.End.UTC().Format(format))
		line(&b, "SUMMARY", e.Title)
		line(&b, "LOCATION", e.Location)
		line(&b, "DESCRIPTION", e.Description)
		line(&b, "END", "VEVENT")
		if _, err := io.WriteString(w, b.String()); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "END:VCALENDAR\r\n")
	return err
}
