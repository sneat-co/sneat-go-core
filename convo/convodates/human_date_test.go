package convodates

import (
	"errors"
	"testing"
	"time"
)

func TestParseHumanDateAtEnglish(t *testing.T) {
	now := time.Date(2026, time.July, 25, 12, 0, 0, 0, time.UTC)
	cases := map[string]time.Time{
		"2026‑09‑01":         time.Date(2026, time.September, 1, 0, 0, 0, 0, time.UTC),
		"12 September":       time.Date(2026, time.September, 12, 0, 0, 0, 0, time.UTC),
		"September 12":       time.Date(2026, time.September, 12, 0, 0, 0, 0, time.UTC),
		"end of September":   time.Date(2026, time.September, 30, 0, 0, 0, 0, time.UTC),
		"By 2027":            time.Date(2027, time.December, 31, 0, 0, 0, 0, time.UTC),
		"Next Friday":        time.Date(2026, time.July, 31, 0, 0, 0, 0, time.UTC),
		"yesterday":          time.Date(2026, time.July, 24, 0, 0, 0, 0, time.UTC),
		"tomorrow":           time.Date(2026, time.July, 26, 0, 0, 0, 0, time.UTC),
		"day after tomorrow": time.Date(2026, time.July, 27, 0, 0, 0, 0, time.UTC),
	}
	assertHumanDates(t, "en-US", now, cases)
}

func TestParseHumanDateAtRussian(t *testing.T) {
	now := time.Date(2026, time.July, 25, 12, 0, 0, 0, time.UTC)
	cases := map[string]time.Time{
		"2026-09-01":                  time.Date(2026, time.September, 1, 0, 0, 0, 0, time.UTC),
		"12 сентября":                 time.Date(2026, time.September, 12, 0, 0, 0, 0, time.UTC),
		"конец сентября":              time.Date(2026, time.September, 30, 0, 0, 0, 0, time.UTC),
		"до конца сентября 2027 года": time.Date(2027, time.September, 30, 0, 0, 0, 0, time.UTC),
		"до 2027":                     time.Date(2027, time.December, 31, 0, 0, 0, 0, time.UTC),
		"следующая пятница":           time.Date(2026, time.July, 31, 0, 0, 0, 0, time.UTC),
		"вчера":                       time.Date(2026, time.July, 24, 0, 0, 0, 0, time.UTC),
		"завтра":                      time.Date(2026, time.July, 26, 0, 0, 0, 0, time.UTC),
		"послезавтра":                 time.Date(2026, time.July, 27, 0, 0, 0, 0, time.UTC),
	}
	assertHumanDates(t, "ru-RU", now, cases)
}

func TestParseHumanDateAtUsesNextOccurrence(t *testing.T) {
	now := time.Date(2026, time.October, 1, 12, 0, 0, 0, time.UTC)
	date, err := ParseHumanDateAt("12 September", "en-US", now)
	if err != nil {
		t.Fatalf("ParseHumanDateAt() error = %v", err)
	}
	want := time.Date(2027, time.September, 12, 0, 0, 0, 0, time.UTC)
	if !date.Equal(want) {
		t.Fatalf("date = %v, want %v", date, want)
	}
}

func TestParseHumanDateAtRejectsInvalidDateAndWrongLocale(t *testing.T) {
	now := time.Date(2026, time.July, 25, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		input  string
		locale string
	}{
		{"30 February 2027", "en-US"},
		{"30 февраля 2027", "ru-RU"},
		{"12 September", "ru-RU"},
		{"12 сентября", "en-US"},
	} {
		if _, err := ParseHumanDateAt(test.input, test.locale, now); !errors.Is(err, ErrUnrecognizedHumanDate) {
			t.Errorf("ParseHumanDateAt(%q, %q) error = %v", test.input, test.locale, err)
		}
	}
}

func TestHumanDateExamplesAreLocalized(t *testing.T) {
	if got := HumanDateExamples("ru-RU"); got[0] != "завтра" || got[3] != "12 сентября" {
		t.Fatalf("Russian examples = %v", got)
	}
	if got := HumanDateExamples("en-US"); got[0] != "tomorrow" || got[3] != "12 September" {
		t.Fatalf("English examples = %v", got)
	}
}

func TestParseHumanDate_CurrentClock(t *testing.T) {
	d, err := ParseHumanDate("today", "en")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if d.IsZero() {
		t.Fatalf("expected non-zero time")
	}
}

func TestParseHumanDateAt_AdditionalPhrases(t *testing.T) {
	now := time.Date(2026, time.July, 20, 12, 0, 0, 0, time.UTC) // Monday, July 20, 2026

	// English phrases
	enCases := map[string]time.Time{
		"today":             time.Date(2026, time.July, 20, 0, 0, 0, 0, time.UTC),
		"end of today":      time.Date(2026, time.July, 20, 0, 0, 0, 0, time.UTC),
		"end of month":      time.Date(2026, time.July, 31, 0, 0, 0, 0, time.UTC),
		"end of this month": time.Date(2026, time.July, 31, 0, 0, 0, 0, time.UTC),
		"end of year":       time.Date(2026, time.December, 31, 0, 0, 0, 0, time.UTC),
		"end of this year":  time.Date(2026, time.December, 31, 0, 0, 0, 0, time.UTC),
		"end of june":       time.Date(2027, time.June, 30, 0, 0, 0, 0, time.UTC), // past month rolls over to next year
		"next monday":       time.Date(2026, time.July, 27, 0, 0, 0, 0, time.UTC),
		"25/07/2026":        time.Date(2026, time.July, 25, 0, 0, 0, 0, time.UTC),
		"25.07":             time.Date(2026, time.July, 25, 0, 0, 0, 0, time.UTC),
	}
	assertHumanDates(t, "en-US", now, enCases)

	// Russian phrases
	ruCases := map[string]time.Time{
		"сегодня":               time.Date(2026, time.July, 20, 0, 0, 0, 0, time.UTC),
		"до конца дня":          time.Date(2026, time.July, 20, 0, 0, 0, 0, time.UTC),
		"конец месяца":          time.Date(2026, time.July, 31, 0, 0, 0, 0, time.UTC),
		"до конца месяца":       time.Date(2026, time.July, 31, 0, 0, 0, 0, time.UTC),
		"конец года":            time.Date(2026, time.December, 31, 0, 0, 0, 0, time.UTC),
		"до конца года":         time.Date(2026, time.December, 31, 0, 0, 0, 0, time.UTC),
		"следующий понедельник": time.Date(2026, time.July, 27, 0, 0, 0, 0, time.UTC),
	}
	assertHumanDates(t, "ru-RU", now, ruCases)
}

func TestParseHumanDateAt_InvalidVariants(t *testing.T) {
	now := time.Date(2026, time.July, 20, 12, 0, 0, 0, time.UTC)

	invalidInputs := []string{
		"by 0500",
		"12 September 0500",
		"12 xyz",
		"end of foobar",
		"31 February",
		"completely unknown input",
	}
	for _, in := range invalidInputs {
		if _, err := ParseHumanDateAt(in, "en", now); !errors.Is(err, ErrUnrecognizedHumanDate) {
			t.Errorf("ParseHumanDateAt(%q) expected ErrUnrecognizedHumanDate, got %v", in, err)
		}
	}

	if _, ok := validHumanCalendarDate(0, 0, 0); ok {
		t.Fatalf("expected validHumanCalendarDate(0, 0, 0) to be false")
	}
}

func assertHumanDates(
	t *testing.T,
	locale string,
	now time.Time,
	cases map[string]time.Time,
) {
	t.Helper()
	for input, want := range cases {
		t.Run(input, func(t *testing.T) {
			date, err := ParseHumanDateAt(input, locale, now)
			if err != nil {
				t.Fatalf("ParseHumanDateAt() error = %v", err)
			}
			if !date.Equal(want) {
				t.Fatalf("date = %v, want %v", date, want)
			}
		})
	}
}
