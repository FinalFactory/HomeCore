package ics

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

var unescape = strings.NewReplacer("\\\\", "\\", "\\N", "\n", "\\n", "\n", "\\,", ",", "\\;", ";")
var errCalendar = errors.New("invalid iCalendar file")

// Parse accepts a single VCALENDAR. Malformed components invalidate the file,
// while an invalid event can be skipped without losing its valid neighbors.
func Parse(raw string) (events []Event, skipped int, err error) {
	raw = strings.TrimPrefix(raw, "\ufeff")
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.NewReplacer("\n ", "", "\n\t", "").Replace(raw)
	var stack []string
	var event eventBuilder
	zones := map[string]*time.Location{}
	closed := false
	for line := range strings.SplitSeq(raw, "\n") {
		if line == "" {
			continue
		}
		header, value, ok := strings.Cut(line, ":")
		key, params, _ := strings.Cut(header, ";")
		if closed || !ok || strings.ContainsAny(line, "\r\x00") || !utf8.ValidString(line) {
			return nil, 0, errCalendar
		}
		switch strings.ToUpper(key) {
		case "BEGIN":
			component := strings.ToUpper(value)
			if (len(stack) == 0) != (component == "VCALENDAR") || len(stack) > 16 || (component == "VEVENT" && len(stack) != 1) {
				return nil, 0, errCalendar
			}
			stack = append(stack, component)
			if component == "VEVENT" {
				event = eventBuilder{seen: make(map[string]bool)}
			}
		case "END":
			if len(stack) == 0 || !strings.EqualFold(stack[len(stack)-1], value) {
				return nil, 0, errCalendar
			}
			if stack[len(stack)-1] == "VEVENT" {
				if e, valid := event.finish(); valid {
					events = append(events, e)
				} else {
					skipped++
				}
			}
			stack = stack[:len(stack)-1]
			closed = len(stack) == 0
		default:
			if len(stack) == 0 {
				return nil, 0, errCalendar
			}
			if len(stack) == 2 && stack[1] == "VEVENT" {
				event.add(strings.ToUpper(key), params, value, zones)
			}
		}
	}
	if !closed {
		return nil, 0, errCalendar
	}
	return events, skipped, nil
}

type eventBuilder struct {
	Event
	seen             map[string]bool
	invalid, endDate bool
}

func (b *eventBuilder) add(key, params, value string, zones map[string]*time.Location) {
	if b.invalid {
		return
	}
	switch key {
	case "UID":
		b.UID = strings.TrimSpace(unescape.Replace(value))
	case "SUMMARY":
		b.Title = strings.TrimSpace(unescape.Replace(value))
	case "LOCATION":
		b.Location = unescape.Replace(value)
	case "DESCRIPTION":
		b.Description = unescape.Replace(value)
	case "DTSTART", "DTEND":
		t, date, valid := parseDate(params, value, zones)
		if !valid {
			b.invalid = true
			return
		}
		if key == "DTSTART" {
			b.Start, b.AllDay = t, date
		} else {
			b.End, b.endDate = t, date
		}
	default:
		return
	}
	if b.seen[key] {
		b.invalid = true
	}
	b.seen[key] = true
}

func (b *eventBuilder) finish() (Event, bool) {
	if b.invalid || b.Title == "" || b.Start.IsZero() || len(b.UID) > 1024 {
		return Event{}, false
	}
	if !b.seen["DTEND"] {
		b.End = b.Start.Add(time.Hour)
		if b.AllDay {
			b.End = b.Start.AddDate(0, 0, 1)
		}
	} else if b.AllDay != b.endDate {
		return Event{}, false
	}
	return b.Event, b.End.After(b.Start) && b.End.Year() <= 9999
}

// Store dates at UTC midnight with an exclusive end. Floating times use UTC
// so imports are independent of the container's local time zone.
func parseDate(params, value string, zones map[string]*time.Location) (time.Time, bool, bool) {
	var tz, kind string
	for param := range strings.SplitSeq(params, ";") {
		key, v, _ := strings.Cut(param, "=")
		switch strings.ToUpper(key) {
		case "TZID":
			tz = strings.Trim(v, "\"")
		case "VALUE":
			kind = strings.ToUpper(v)
		}
	}
	if kind == "DATE" || (kind == "" && len(value) == 8) {
		t, err := time.Parse("20060102", value)
		return t, true, err == nil && tz == "" && t.Year() > 0
	}
	loc := time.UTC
	if tz != "" {
		if strings.HasSuffix(value, "Z") || tz == "Local" || len(tz) > 128 {
			return time.Time{}, false, false
		}
		var found bool
		loc, found = zones[tz]
		if !found {
			if len(zones) >= 128 {
				return time.Time{}, false, false
			}
			loc, _ = time.LoadLocation(tz)
			zones[tz] = loc
		}
		if loc == nil {
			return time.Time{}, false, false
		}
	}
	const layout = "20060102T150405"
	value = strings.TrimSuffix(value, "Z")
	t, err := time.ParseInLocation(layout, value, loc)
	// Reject normalized times in a DST gap.
	return t.UTC(), false, (kind == "" || kind == "DATE-TIME") && err == nil && t.Format(layout) == value && t.UTC().Year() > 0
}
