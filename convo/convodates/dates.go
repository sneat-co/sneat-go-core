// Package convodates provides deterministic, vocabulary-free date/time
// extraction for extension-declared conversational interpretation rules
// (convospec.RuleFunc implementations).
//
// It knows only calendar concepts — "tomorrow", weekday names, ISO dates,
// "at 3pm" — never an extension's domain words ("groceries", "spot",
// "commit", ...). Several extensions (calendarius and togethered among them)
// need the same relative-date arithmetic against a clock; duplicating it into
// every catalog would drift, and it has no vocabulary of its own to make it
// belong to any one of them, so it lives here instead: a shared, dependency-
// free leaf. It is not a central grammar: extension-specific patterns stay in
// each extension's own catalog.
package convodates

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	reAtTime  = regexp.MustCompile(`\bat (\d{1,2})(?::(\d{2}))?\s*(am|pm)?\b`)
	reISODate = regexp.MustCompile(`\b(?:on )?(\d{4}-\d{2}-\d{2})\b`)
	reWeekday = regexp.MustCompile(`\b(?:on |next )?(monday|tuesday|wednesday|thursday|friday|saturday|sunday)\b`)
)

// ExtractDateTime pulls a date (YYYY-MM-DD) and time (HH:MM) out of free
// text, returning the remaining text with the date/time phrases removed.
// It understands "today", "tomorrow", weekday names, ISO dates and
// "at H[:MM][am|pm]". Empty date/time mean "not found".
func ExtractDateTime(text string, now time.Time) (rest, date, timeOfDay string) {
	rest = text
	if m := reAtTime.FindStringSubmatch(rest); m != nil {
		hour, _ := strconv.Atoi(m[1])
		minute := 0
		if m[2] != "" {
			minute, _ = strconv.Atoi(m[2])
		}
		if m[3] == "pm" && hour < 12 {
			hour += 12
		}
		if m[3] == "am" && hour == 12 {
			hour = 0
		}
		if hour <= 23 && minute <= 59 {
			timeOfDay = fmt.Sprintf("%02d:%02d", hour, minute)
			rest = strings.Replace(rest, m[0], "", 1)
		}
	}
	switch {
	case strings.Contains(rest, "tomorrow"):
		date = now.AddDate(0, 0, 1).Format("2006-01-02")
		rest = strings.Replace(rest, "tomorrow", "", 1)
	case strings.Contains(rest, "today"):
		date = now.Format("2006-01-02")
		rest = strings.Replace(rest, "today", "", 1)
	default:
		if m := reISODate.FindStringSubmatch(rest); m != nil {
			if _, err := time.Parse("2006-01-02", m[1]); err == nil {
				date = m[1]
				rest = strings.Replace(rest, m[0], "", 1)
			}
		} else if m := reWeekday.FindStringSubmatch(rest); m != nil {
			target := weekdayByName[m[1]]
			daysAhead := (int(target) - int(now.Weekday()) + 7) % 7
			if daysAhead == 0 {
				daysAhead = 7 // "on monday" said on a Monday means next Monday
			}
			date = now.AddDate(0, 0, daysAhead).Format("2006-01-02")
			rest = strings.Replace(rest, m[0], "", 1)
		}
	}
	return rest, date, timeOfDay
}

var weekdayByName = map[string]time.Weekday{
	"sunday":    time.Sunday,
	"monday":    time.Monday,
	"tuesday":   time.Tuesday,
	"wednesday": time.Wednesday,
	"thursday":  time.Thursday,
	"friday":    time.Friday,
	"saturday":  time.Saturday,
}
