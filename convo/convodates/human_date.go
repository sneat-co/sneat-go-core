package convodates

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrUnrecognizedHumanDate is returned when an input is not a supported
// calendar date or human date phrase.
var ErrUnrecognizedHumanDate = errors.New("unrecognized human date")

var (
	humanYearPatternEN = regexp.MustCompile(`^(?:by\s+)?(\d{4})$`)
	humanYearPatternRU = regexp.MustCompile(`^(?:до\s+)?(\d{4})(?:\s*г(?:ода?)?\.?)?$`)
	humanMonthEndEN    = regexp.MustCompile(`^(?:by\s+)?(?:the\s+)?end\s+of\s+([a-z]+)(?:\s+(\d{4}))?$`)
	humanMonthEndRU    = regexp.MustCompile(`^(?:до\s+)?кон(?:ец|ца)\s+([а-яё]+)(?:\s+(\d{4})(?:\s*г(?:ода?)?\.?)?)?$`)
	humanDayMonthEN    = regexp.MustCompile(`^(\d{1,2})(?:st|nd|rd|th)?\s+([a-z]+)(?:\s+(\d{4}))?$`)
	humanDayMonthRU    = regexp.MustCompile(`^(\d{1,2})\s+([а-яё]+)(?:\s+(\d{4})(?:\s*г(?:ода?)?\.?)?)?$`)
	humanMonthDayEN    = regexp.MustCompile(`^([a-z]+)\s+(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?$`)
	humanNumericDate   = regexp.MustCompile(`^(\d{1,2})[./-](\d{1,2})(?:[./-](\d{4}))?$`)
	humanWeekdayEN     = regexp.MustCompile(`^(next\s+)?(monday|tuesday|wednesday|thursday|friday|saturday|sunday)$`)
	humanWeekdayRU     = regexp.MustCompile(`^(следующ(?:ий|ая|ую|ее)\s+)?(понедельник|вторник|среда|четверг|пятница|суббота|воскресенье)$`)
)

var humanMonthsEN = map[string]time.Month{
	"jan": time.January, "january": time.January,
	"feb": time.February, "february": time.February,
	"mar": time.March, "march": time.March,
	"apr": time.April, "april": time.April,
	"may": time.May,
	"jun": time.June, "june": time.June,
	"jul": time.July, "july": time.July,
	"aug": time.August, "august": time.August,
	"sep": time.September, "sept": time.September, "september": time.September,
	"oct": time.October, "october": time.October,
	"nov": time.November, "november": time.November,
	"dec": time.December, "december": time.December,
}

var humanMonthsRU = map[string]time.Month{
	"январь": time.January, "января": time.January,
	"февраль": time.February, "февраля": time.February,
	"март": time.March, "марта": time.March,
	"апрель": time.April, "апреля": time.April,
	"май": time.May, "мая": time.May,
	"июнь": time.June, "июня": time.June,
	"июль": time.July, "июля": time.July,
	"август": time.August, "августа": time.August,
	"сентябрь": time.September, "сентября": time.September,
	"октябрь": time.October, "октября": time.October,
	"ноябрь": time.November, "ноября": time.November,
	"декабрь": time.December, "декабря": time.December,
}

var humanWeekdaysEN = map[string]time.Weekday{
	"sunday": time.Sunday, "monday": time.Monday, "tuesday": time.Tuesday,
	"wednesday": time.Wednesday, "thursday": time.Thursday, "friday": time.Friday,
	"saturday": time.Saturday,
}

var humanWeekdaysRU = map[string]time.Weekday{
	"воскресенье": time.Sunday, "понедельник": time.Monday, "вторник": time.Tuesday,
	"среда": time.Wednesday, "четверг": time.Thursday, "пятница": time.Friday,
	"суббота": time.Saturday,
}

// ParseHumanDate parses a date using the current UTC clock. The result is the
// selected calendar day at midnight UTC; the caller chooses start/end-of-day
// semantics for its domain.
func ParseHumanDate(input, localeCode string) (time.Time, error) {
	return ParseHumanDateAt(input, localeCode, time.Now().UTC())
}

// ParseHumanDateAt parses strict dates and common human phrases for a locale.
// English and Russian are supported initially. ISO YYYY-MM-DD and numeric
// day/month forms work in both locales. A year means the end of that year.
// A month without a year resolves to its next occurrence.
func ParseHumanDateAt(input, localeCode string, now time.Time) (time.Time, error) {
	normalized := normalizeHumanDateInput(input)
	lower := strings.ToLower(normalized)
	russian := strings.HasPrefix(strings.ToLower(strings.TrimSpace(localeCode)), "ru")

	if date, err := time.ParseInLocation("2006-01-02", normalized, time.UTC); err == nil {
		return date, nil
	}

	switch lower {
	case "yesterday":
		if !russian {
			return calendarDay(now.AddDate(0, 0, -1)), nil
		}
	case "today", "end of today":
		if !russian {
			return calendarDay(now), nil
		}
	case "tomorrow", "end of tomorrow":
		if !russian {
			return calendarDay(now.AddDate(0, 0, 1)), nil
		}
	case "day after tomorrow":
		if !russian {
			return calendarDay(now.AddDate(0, 0, 2)), nil
		}
	case "end of month", "end of this month":
		if !russian {
			return calendarMonthEnd(now.Year(), now.Month()), nil
		}
	case "end of year", "end of this year":
		if !russian {
			return calendarMonthEnd(now.Year(), time.December), nil
		}
	case "вчера":
		if russian {
			return calendarDay(now.AddDate(0, 0, -1)), nil
		}
	case "сегодня", "до конца дня":
		if russian {
			return calendarDay(now), nil
		}
	case "завтра", "до конца завтрашнего дня":
		if russian {
			return calendarDay(now.AddDate(0, 0, 1)), nil
		}
	case "послезавтра":
		if russian {
			return calendarDay(now.AddDate(0, 0, 2)), nil
		}
	case "конец месяца", "конец этого месяца", "до конца месяца":
		if russian {
			return calendarMonthEnd(now.Year(), now.Month()), nil
		}
	case "конец года", "конец этого года", "до конца года":
		if russian {
			return calendarMonthEnd(now.Year(), time.December), nil
		}
	}

	if matches := localePattern(russian, humanYearPatternEN, humanYearPatternRU).FindStringSubmatch(lower); matches != nil {
		year, _ := strconv.Atoi(matches[1])
		if validHumanDateYear(year) {
			return calendarMonthEnd(year, time.December), nil
		}
		return time.Time{}, ErrUnrecognizedHumanDate
	}

	monthEndPattern := localePattern(russian, humanMonthEndEN, humanMonthEndRU)
	if matches := monthEndPattern.FindStringSubmatch(lower); matches != nil {
		month, ok := localeMonths(russian)[matches[1]]
		if !ok {
			return time.Time{}, ErrUnrecognizedHumanDate
		}
		year, explicit := humanDateYear(matches[2])
		if !explicit {
			year = now.Year()
			if calendarMonthEnd(year, month).Before(now) {
				year++
			}
		}
		return calendarMonthEnd(year, month), nil
	}

	dayMonthPattern := localePattern(russian, humanDayMonthEN, humanDayMonthRU)
	if matches := dayMonthPattern.FindStringSubmatch(lower); matches != nil {
		return parseHumanNamedDate(matches[1], matches[2], matches[3], now, localeMonths(russian))
	}
	if !russian {
		if matches := humanMonthDayEN.FindStringSubmatch(lower); matches != nil {
			return parseHumanNamedDate(matches[2], matches[1], matches[3], now, humanMonthsEN)
		}
	}

	if matches := humanNumericDate.FindStringSubmatch(lower); matches != nil {
		day, _ := strconv.Atoi(matches[1])
		monthNumber, _ := strconv.Atoi(matches[2])
		year, explicit := humanDateYear(matches[3])
		return buildHumanDate(year, time.Month(monthNumber), day, explicit, now)
	}

	weekdayPattern := localePattern(russian, humanWeekdayEN, humanWeekdayRU)
	if matches := weekdayPattern.FindStringSubmatch(lower); matches != nil {
		target := localeWeekdays(russian)[matches[2]]
		daysAhead := (int(target) - int(now.Weekday()) + 7) % 7
		if matches[1] != "" && daysAhead == 0 {
			daysAhead = 7
		}
		return calendarDay(now.AddDate(0, 0, daysAhead)), nil
	}

	return time.Time{}, ErrUnrecognizedHumanDate
}

// HumanDateExamples returns short, locale-appropriate examples suitable for a
// bot hint or validation message.
func HumanDateExamples(localeCode string) []string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(localeCode)), "ru") {
		return []string{
			"завтра", "послезавтра", "2026-09-01", "12 сентября",
			"конец сентября", "следующая пятница", "до 2027",
		}
	}
	return []string{
		"tomorrow", "day after tomorrow", "2026-09-01", "12 September",
		"end of September", "next Friday", "by 2027",
	}
}

func localePattern(russian bool, english, russianPattern *regexp.Regexp) *regexp.Regexp {
	if russian {
		return russianPattern
	}
	return english
}

func localeMonths(russian bool) map[string]time.Month {
	if russian {
		return humanMonthsRU
	}
	return humanMonthsEN
}

func localeWeekdays(russian bool) map[string]time.Weekday {
	if russian {
		return humanWeekdaysRU
	}
	return humanWeekdaysEN
}

func normalizeHumanDateInput(raw string) string {
	normalized := strings.NewReplacer(
		"‐", "-",
		"‑", "-",
		"‒", "-",
		"–", "-",
		"—", "-",
		"−", "-",
		"\u00a0", " ",
		"\u202f", " ",
		"\u200b", "",
		"\ufeff", "",
	).Replace(raw)
	return strings.Join(strings.Fields(normalized), " ")
}

func parseHumanNamedDate(
	dayText, monthText, yearText string,
	now time.Time,
	months map[string]time.Month,
) (time.Time, error) {
	month, ok := months[monthText]
	if !ok {
		return time.Time{}, ErrUnrecognizedHumanDate
	}
	day, _ := strconv.Atoi(dayText)
	year, explicit := humanDateYear(yearText)
	return buildHumanDate(year, month, day, explicit, now)
}

func humanDateYear(text string) (year int, explicit bool) {
	if text == "" {
		return 0, false
	}
	year, _ = strconv.Atoi(text)
	return year, true
}

func validHumanDateYear(year int) bool {
	return year >= 1000 && year <= 9998
}

func buildHumanDate(
	year int,
	month time.Month,
	day int,
	explicitYear bool,
	now time.Time,
) (time.Time, error) {
	if explicitYear {
		if !validHumanDateYear(year) {
			return time.Time{}, ErrUnrecognizedHumanDate
		}
		date, ok := validHumanCalendarDate(year, month, day)
		if !ok {
			return time.Time{}, ErrUnrecognizedHumanDate
		}
		return date, nil
	}
	for candidateYear := now.Year(); candidateYear <= now.Year()+8; candidateYear++ {
		date, ok := validHumanCalendarDate(candidateYear, month, day)
		if ok && !calendarDayEnd(date).Before(now) {
			return date, nil
		}
	}
	return time.Time{}, ErrUnrecognizedHumanDate
}

func validHumanCalendarDate(year int, month time.Month, day int) (time.Time, bool) {
	if year < 1 || month < time.January || month > time.December || day < 1 {
		return time.Time{}, false
	}
	date := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	return date, date.Year() == year && date.Month() == month && date.Day() == day
}

func calendarDay(value time.Time) time.Time {
	year, month, day := value.UTC().Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func calendarDayEnd(value time.Time) time.Time {
	return calendarDay(value).AddDate(0, 0, 1).Add(-time.Nanosecond)
}

func calendarMonthEnd(year int, month time.Month) time.Time {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC)
}
