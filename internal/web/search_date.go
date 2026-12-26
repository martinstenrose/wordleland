package web

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A date in the search box finds that day's puzzle.
//
// Nobody remembers that the day they are after was puzzle 2014; they
// remember that it was Christmas Eve. A date is read the way the app
// writes one — day first, "24 December" — and in the forms a person types
// without thinking about it:
//
//	24 december · 24 dec · december 24 · 24 dec 2026
//	24/12 · 24.12 · 24/12/2026 · 24/12/26
//	2026-12-24
//
// A month is named in any language the app speaks, whichever the reader
// has chosen, from its first three letters on: a Swedish reader on a phone
// set to English still types "okt".
//
// With no year it is the most recent such day — this year's, or last
// year's when this year's has not come — since the search is for a day
// that was played. A date that does not exist is not a date: 31 April
// finds nothing rather than 1 May.
//
// Part of a date finds what it could be, newest first, because the box
// searches as it is typed in and a reader sees "24" and "dec" long before
// "24 dec":
//
//	24            the 24th of this month, of last month, and so on back
//	dec · dec 2025 · 2025-12
//	              that month's page, and its days
//	2026          that year's months

var (
	// 24/12, 24.12, 24-12, with an optional year of two or four digits.
	numericDate = regexp.MustCompile(`^(\d{1,2})[/.\-](\d{1,2})(?:[/.\-](\d{2}|\d{4}))?$`)
	isoDate     = regexp.MustCompile(`^(\d{4})-(\d{1,2})-(\d{1,2})$`)
	// "24 december", "24 dec 2026", "24. dec", "24th of december".
	dayMonthDate = regexp.MustCompile(`^(\d{1,2})(?:st|nd|rd|th|:e|:a|\.)?\s+(?:of\s+)?(\p{L}{3,})\.?(?:,?\s+(\d{4}))?$`)
	// "december 24", "dec 24, 2026".
	monthDayDate = regexp.MustCompile(`^(\p{L}{3,})\.?\s+(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?$`)
)

var (
	dayOnly   = regexp.MustCompile(`^(\d{1,2})$`)
	yearOnly  = regexp.MustCompile(`^(\d{4})$`)
	monthOnly = regexp.MustCompile(`^(\p{L}{3,})\.?(?:,?\s+(\d{4}))?$`)
	// 2025-12, 12/2025.
	isoMonth     = regexp.MustCompile(`^(\d{4})-(\d{1,2})$`)
	numericMonth = regexp.MustCompile(`^(\d{1,2})[/.](\d{4})$`)
)

// firstYear is the year of the first puzzle: no year before it is one.
const firstYear = 2021

// yearMonth is a month of a year.
type yearMonth struct {
	Year  int
	Month time.Month
}

// dateMatches is what a query could mean as a date: days, and months, each
// newest first and none of them after today.
type dateMatches struct {
	Days   []time.Time
	Months []yearMonth
}

// datesFor reads a query as a date or as part of one. limit caps each
// list.
func datesFor(needle string, names map[string]time.Month, today time.Time, limit int) dateMatches {
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	if date, ok := parseDateQuery(needle, names, today); ok {
		return dateMatches{Days: []time.Time{date}}
	}

	var found dateMatches
	// monthDays lists a month's days, newest first.
	monthDays := func(ym yearMonth) {
		for day := 31; day >= 1 && len(found.Days) < limit; day-- {
			if date, ok := civilDate(ym.Year, ym.Month, day); ok && !date.After(today) {
				found.Days = append(found.Days, date)
			}
		}
	}
	// recent is the latest year in which the month has begun.
	recent := func(month time.Month) int {
		if month > today.Month() {
			return today.Year() - 1
		}
		return today.Year()
	}
	oneMonth := func(year int, month time.Month) dateMatches {
		ym := yearMonth{year, month}
		if month < time.January || month > time.December || year < firstYear ||
			time.Date(year, month, 1, 0, 0, 0, 0, time.UTC).After(today) {
			return dateMatches{}
		}
		found.Months = []yearMonth{ym}
		monthDays(ym)
		return found
	}

	switch {
	case dayOnly.MatchString(needle):
		day, _ := strconv.Atoi(needle)
		// Two years back is further than anybody means by a bare number.
		for back := 0; back < 24 && len(found.Days) < limit; back++ {
			first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -back, 0)
			if date, ok := civilDate(first.Year(), first.Month(), day); ok && !date.After(today) {
				found.Days = append(found.Days, date)
			}
		}
	case yearOnly.MatchString(needle):
		year, _ := strconv.Atoi(needle)
		if year < firstYear || year > today.Year() {
			return found
		}
		for month := time.December; month >= time.January && len(found.Months) < limit; month-- {
			if !time.Date(year, month, 1, 0, 0, 0, 0, time.UTC).After(today) {
				found.Months = append(found.Months, yearMonth{year, month})
			}
		}
	case isoMonth.MatchString(needle):
		m := isoMonth.FindStringSubmatch(needle)
		year, _ := strconv.Atoi(m[1])
		month, _ := strconv.Atoi(m[2])
		return oneMonth(year, time.Month(month))
	case numericMonth.MatchString(needle):
		m := numericMonth.FindStringSubmatch(needle)
		month, _ := strconv.Atoi(m[1])
		year, _ := strconv.Atoi(m[2])
		return oneMonth(year, time.Month(month))
	case monthOnly.MatchString(needle):
		m := monthOnly.FindStringSubmatch(needle)
		month, ok := monthFor(m[1], names)
		if !ok {
			return found
		}
		year := recent(month)
		if m[2] != "" {
			year, _ = strconv.Atoi(m[2])
		}
		return oneMonth(year, month)
	}
	return found
}

// monthNames maps every month name the catalogues hold, lower-cased, to
// its month.
func (s *Server) monthNames() map[string]time.Month {
	names := make(map[string]time.Month, 12*len(s.catalogues))
	for _, catalogue := range s.catalogues {
		for m := time.January; m <= time.December; m++ {
			if name := catalogue["month."+strconv.Itoa(int(m))]; name != "" {
				names[strings.ToLower(name)] = m
			}
		}
	}
	return names
}

// monthFor finds the month a word names: a whole name, or the start of
// exactly one month — "ma" would be March and May, and so is neither,
// though the patterns ask for three letters anyway; "mar" and "maj" are
// one each.
func monthFor(word string, names map[string]time.Month) (time.Month, bool) {
	if m, ok := names[word]; ok {
		return m, true
	}
	var found time.Month
	for name, m := range names {
		if strings.HasPrefix(name, word) {
			if found != 0 && found != m {
				return 0, false
			}
			found = m
		}
	}
	return found, found != 0
}

// parseDateQuery reads a date from a search query, already trimmed and
// lower-cased. today is the reader's today, for a date with no year.
func parseDateQuery(needle string, names map[string]time.Month, today time.Time) (time.Time, bool) {
	var day, year int
	var month time.Month
	yearText := ""

	switch {
	case isoDate.MatchString(needle):
		m := isoDate.FindStringSubmatch(needle)
		yearText = m[1]
		mm, _ := strconv.Atoi(m[2])
		month = time.Month(mm)
		day, _ = strconv.Atoi(m[3])
	case numericDate.MatchString(needle):
		m := numericDate.FindStringSubmatch(needle)
		day, _ = strconv.Atoi(m[1])
		mm, _ := strconv.Atoi(m[2])
		month = time.Month(mm)
		yearText = m[3]
	case dayMonthDate.MatchString(needle):
		m := dayMonthDate.FindStringSubmatch(needle)
		named, ok := monthFor(m[2], names)
		if !ok {
			return time.Time{}, false
		}
		day, _ = strconv.Atoi(m[1])
		month, yearText = named, m[3]
	case monthDayDate.MatchString(needle):
		m := monthDayDate.FindStringSubmatch(needle)
		named, ok := monthFor(m[1], names)
		if !ok {
			return time.Time{}, false
		}
		day, _ = strconv.Atoi(m[2])
		month, yearText = named, m[3]
	default:
		return time.Time{}, false
	}

	if yearText != "" {
		year, _ = strconv.Atoi(yearText)
		if len(yearText) == 2 {
			year += 2000
		}
		return civilDate(year, month, day)
	}

	// No year: this year's, unless that day has not come.
	date, ok := civilDate(today.Year(), month, day)
	if ok && !date.After(time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)) {
		return date, true
	}
	// 29 February has no last year three times in four; nothing is found
	// rather than the nearest leap year guessed at.
	return civilDate(today.Year()-1, month, day)
}

// civilDate is the calendar day, if there is one: time.Date would turn
// 31 April into 1 May without a word.
func civilDate(year int, month time.Month, day int) (time.Time, bool) {
	if month < time.January || month > time.December || day < 1 {
		return time.Time{}, false
	}
	date := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	if date.Month() != month || date.Day() != day {
		return time.Time{}, false
	}
	return date, true
}
