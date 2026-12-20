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
	events, skipped, err := Parse(b.String())
	if err != nil || len(events) != 1 || skipped != 0 || events[0].UID != "xyz@homecore" || events[0].Title != title || events[0].Location != "a,b;c" || events[0].Description != "a\\b\nBEGIN:VEVENT\nnext" || !events[0].Start.Equal(start) {
		t.Fatal(events, skipped, err)
	}
}

func TestImportTimes(t *testing.T) {
	for _, tt := range []struct {
		dates, start, end string
		allDay            bool
	}{
		{"DTSTART:20260701T120000Z\nDTEND:20260701T125900Z", "2026-07-01T12:00:00Z", "2026-07-01T12:59:00Z", false},
		{"DTSTART;TZID=\"Europe/Berlin\":20260701T120000\nDTEND;TZID=Europe/Berlin:20260701T130000", "2026-07-01T10:00:00Z", "2026-07-01T11:00:00Z", false},
		{"DTSTART;TZID=America/New_York:20260101T080000", "2026-01-01T13:00:00Z", "2026-01-01T14:00:00Z", false},
		{"DTSTART;VALUE=DATE:20280229", "2028-02-29T00:00:00Z", "2028-03-01T00:00:00Z", true},
		{"DTSTART;VALUE=DATE:20261024\nDTEND;VALUE=DATE:20261027", "2026-10-24T00:00:00Z", "2026-10-27T00:00:00Z", true},
	} {
		raw := "\ufeffBEGIN:VCALENDAR\nBEGIN:VEVENT\nSUMMARY:Hello\n\t world\n" + tt.dates + "\nBEGIN:VALARM\nDESCRIPTION:ignore\nEND:VALARM\nEND:VEVENT\nEND:VCALENDAR"
		events, skipped, err := Parse(raw)
		if err != nil || skipped != 0 || len(events) != 1 {
			t.Fatal(tt, err, skipped)
		}
		e := events[0]
		if e.Title != "Hello world" || e.Description != "" || e.AllDay != tt.allDay || e.Start.Format(time.RFC3339) != tt.start || e.End.Format(time.RFC3339) != tt.end {
			t.Error(tt, e)
		}
		var b strings.Builder
		if err := Write(&b, events); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b.String(), "DTSTART;VALUE=DATE:") != tt.allDay {
			t.Error(b.String())
		}
	}
}

func TestInvalidEvents(t *testing.T) {
	for _, dates := range []string{
		"", "DTSTART:bad", "DTSTART;VALUE=DATE:20260229", "DTSTART;TZID=Unknown/Zone:20260201T120000",
		"DTSTART;TZID=Europe/Berlin:20260329T023000", "DTSTART;TZID=Europe/Berlin:20260101T120000Z",
		"DTSTART:20260102T120000Z\nDTEND:20260101T120000Z", "DTSTART:20260102T120000Z\nDTEND;VALUE=DATE:20260103",
		"DTSTART:20260102T120000Z\nDTSTART:20260102T130000Z",
	} {
		events, skipped, err := Parse("BEGIN:VCALENDAR\nBEGIN:VEVENT\nSUMMARY:X\n" + dates + "\nEND:VEVENT\nEND:VCALENDAR")
		if err != nil || len(events) != 0 || skipped != 1 {
			t.Error(dates, events, skipped, err)
		}
	}
	for _, raw := range []string{"", "hello", "BEGIN:VCALENDAR\nBEGIN:VEVENT\nEND:VCALENDAR", "BEGIN:VCALENDAR\nEND:VEVENT"} {
		if _, _, err := Parse(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
