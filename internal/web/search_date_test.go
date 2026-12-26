package web

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/martinstenrose/wordleland/internal/wordle"
)

// A date is read in the forms a person types, day first as the app writes
// it, with the month in either language from three letters on.
func TestADateQueryIsRead(t *testing.T) {
	t.Parallel()

	names := testServer(t).monthNames()
	today := time.Date(2026, time.December, 26, 9, 0, 0, 0, time.UTC)
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

	for q, want := range map[string]time.Time{
		"2026-12-24":       day(2026, time.December, 24),
		"24/12":            day(2026, time.December, 24),
		"24.12":            day(2026, time.December, 24),
		"24/12/2025":       day(2025, time.December, 24),
		"24/12/25":         day(2025, time.December, 24),
		"24 december":      day(2026, time.December, 24),
		"24 dec":           day(2026, time.December, 24),
		"24 dec 2025":      day(2025, time.December, 24),
		"december 24":      day(2026, time.December, 24),
		"dec 24, 2025":     day(2025, time.December, 24),
		"24th of december": day(2026, time.December, 24),
		// Swedish, whatever language the reader has chosen.
		"3 okt":     day(2026, time.October, 3),
		"3 oktober": day(2026, time.October, 3),
		"17 maj":    day(2026, time.May, 17),
		// Today is not in the future.
		"26/12": day(2026, time.December, 26),
		// A day that has not come this year was last year's.
		"27/12":      day(2025, time.December, 27),
		"1 january":  day(2026, time.January, 1),
		"31 dec":     day(2025, time.December, 31),
		"29/2/2024":  day(2024, time.February, 29),
		"2024-02-29": day(2024, time.February, 29),
	} {
		got, ok := parseDateQuery(q, names, today)
		if !ok || !got.Equal(want) {
			t.Errorf("%q read as %v (%v), want %v", q, got.Format("2006-01-02"), ok, want.Format("2006-01-02"))
		}
	}

	for _, q := range []string{
		"", "24", "2014", "#2014", "martin", "24 martin", "dec", "december",
		// Days that do not exist are not rolled into ones that do.
		"31/4", "31 april", "0/12", "32/12", "24/13", "29/2/2025", "2025-02-29",
		// 29 February with no year, when neither this year nor last has one.
		"29/2",
		// Two letters could be March or May.
		"3 ma",
	} {
		if got, ok := parseDateQuery(q, names, today); ok {
			t.Errorf("%q read as the date %v, want no date", q, got.Format("2006-01-02"))
		}
	}

	// The start of a month's name is that month only while it is the start
	// of no other.
	for word, want := range map[string]time.Month{"mar": time.March, "maj": time.May, "sept": time.September, "ma": 0, "j": 0, "ju": 0} {
		if got, _ := monthFor(word, names); got != want {
			t.Errorf("monthFor(%q) = %v, want %v", word, got, want)
		}
	}
}

// A date in the search box finds that day's puzzle, and says which day it
// took the query to be. A day that has not come, or from before the first
// puzzle, finds nothing.
func TestSearchFindsAPuzzleByDate(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	seedBoard(t, srv)
	_, session := adminSession(t, srv)

	current := currentPuzzle()
	date, err := wordle.DateForPuzzle(current - 3)
	if err != nil {
		t.Fatalf("DateForPuzzle: %v", err)
	}
	month := date.Month().String()

	for _, q := range []string{
		date.Format("2006-01-02"),
		fmt.Sprintf("%d/%d", date.Day(), int(date.Month())),
		fmt.Sprintf("%d %s", date.Day(), month),
		fmt.Sprintf("%d %s", date.Day(), strings.ToUpper(month[:3])),
	} {
		body := fetchAs(t, srv, "/search?q="+url.QueryEscape(q), session).Body.String()
		if !strings.Contains(body, fmt.Sprintf(`href="/puzzle/%d"`, current-3)) {
			t.Errorf("q=%q did not find puzzle %d", q, current-3)
		}
		if want := fmt.Sprintf("%s %d %s %d", date.Weekday(), date.Day(), month, date.Year()); !strings.Contains(body, want) {
			t.Errorf("q=%q did not say the day it found, %s", q, want)
		}
	}

	tomorrow, _ := wordle.DateForPuzzle(current + 1)
	for _, q := range []string{tomorrow.Format("2006-01-02"), "2019-01-01"} {
		if strings.Contains(fetchAs(t, srv, "/search?q="+q, session).Body.String(), "/puzzle/") {
			t.Errorf("q=%s found a puzzle on a day that has none", q)
		}
	}
}

// Part of a date finds what it could be, newest first and never a day that
// has not come: the search runs as the box is typed in.
func TestPartOfADateFindsWhatItCouldBe(t *testing.T) {
	t.Parallel()

	names := testServer(t).monthNames()
	today := time.Date(2026, time.December, 26, 9, 0, 0, 0, time.UTC)
	days := func(m dateMatches) string {
		var out []string
		for _, d := range m.Days {
			out = append(out, d.Format("2006-01-02"))
		}
		return strings.Join(out, " ")
	}
	months := func(m dateMatches) string {
		var out []string
		for _, ym := range m.Months {
			out = append(out, fmt.Sprintf("%d-%02d", ym.Year, int(ym.Month)))
		}
		return strings.Join(out, " ")
	}

	for _, c := range []struct{ q, days, months string }{
		// A day of the month: this month's, then back.
		{"24", "2026-12-24 2026-11-24 2026-10-24", ""},
		// The 27th has not come this month; the 31st skips the short months.
		{"27", "2026-11-27 2026-10-27 2026-09-27", ""},
		{"31", "2026-10-31 2026-08-31 2026-07-31", ""},
		// A month: its page and its days, up to today.
		{"dec", "2026-12-26 2026-12-25 2026-12-24", "2026-12"},
		{"december", "2026-12-26 2026-12-25 2026-12-24", "2026-12"},
		{"okt", "2026-10-31 2026-10-30 2026-10-29", "2026-10"},
		{"dec 2025", "2025-12-31 2025-12-30 2025-12-29", "2025-12"},
		{"2025-12", "2025-12-31 2025-12-30 2025-12-29", "2025-12"},
		{"12/2025", "2025-12-31 2025-12-30 2025-12-29", "2025-12"},
		// A year: its months, as far as it has got.
		{"2026", "", "2026-12 2026-11 2026-10"},
		{"2025", "", "2025-12 2025-11 2025-10"},
		// A whole date is that day and nothing else.
		{"24 dec", "2026-12-24", ""},
		// Not dates.
		{"0", "", ""}, {"32", "", ""}, {"2014", "", ""}, {"2027", "", ""}, {"13/2025", "", ""},
		{"martin", "", ""}, {"ma", "", ""}, {"", "", ""},
	} {
		got := datesFor(c.q, names, today, 3)
		if days(got) != c.days || months(got) != c.months {
			t.Errorf("%q: days %q months %q, want days %q months %q", c.q, days(got), months(got), c.days, c.months)
		}
	}

	// A month that has not begun this year is last year's.
	jan := time.Date(2026, time.January, 10, 0, 0, 0, 0, time.UTC)
	if got := datesFor("dec", names, jan, 2); months(got) != "2025-12" || days(got) != "2025-12-31 2025-12-30" {
		t.Errorf(`"dec" in January: days %q months %q, want last December`, days(got), months(got))
	}
}

// Typed into the box, a day of the month finds that day's puzzles, a month
// its page and its latest days, and a year its months — but nothing from
// before the group's first result.
func TestSearchFindsPuzzlesByPartOfADate(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	seedBoard(t, srv)
	_, session := adminSession(t, srv)
	current := currentPuzzle()
	today, _ := wordle.DateForPuzzle(current)

	get := func(q string) string {
		return fetchAs(t, srv, "/search?q="+url.QueryEscape(q), session).Body.String()
	}

	body := get(fmt.Sprintf("%d", today.Day()))
	if !strings.Contains(body, fmt.Sprintf(`href="/puzzle/%d"`, current)) {
		t.Error("today's day of the month did not find today's puzzle")
	}
	lastMonth := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
	if date, ok := civilDate(lastMonth.Year(), lastMonth.Month(), today.Day()); ok {
		if !strings.Contains(body, fmt.Sprintf(`href="/puzzle/%d"`, wordle.PuzzleForDate(date))) {
			t.Error("a day of the month did not find last month's as well")
		}
	}

	month := today.Month().String()
	body = get(strings.ToLower(month[:3]))
	key := fmt.Sprintf("%d-%d", today.Year(), int(today.Month()))
	if !strings.Contains(body, `href="/months?month=`+key+`"`) || !strings.Contains(body, fmt.Sprintf("%s %d", month, today.Year())) {
		t.Error("a month's name did not find the month's page")
	}
	if !strings.Contains(body, fmt.Sprintf(`href="/puzzle/%d"`, current)) {
		t.Error("a month's name did not find the month's latest day")
	}

	if body = get(fmt.Sprintf("%d", today.Year())); !strings.Contains(body, `href="/months?month=`+key+`"`) {
		t.Error("a year did not find its months")
	}

	// seedBoard's first result is 200 days back: nothing older is offered.
	var earliest int
	if err := srv.db.QueryRow(`SELECT MIN(puzzle_no) FROM results`).Scan(&earliest); err != nil {
		t.Fatalf("earliest: %v", err)
	}
	before, _ := wordle.DateForPuzzle(earliest)
	before = time.Date(before.Year(), before.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -2, 0)
	body = get(before.Format("2006-01"))
	if strings.Contains(body, "/puzzle/") || strings.Contains(body, "/months?month=") {
		t.Error("a month from before the group's first result was found")
	}
}
