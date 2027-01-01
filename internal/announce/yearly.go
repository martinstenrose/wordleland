package announce

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/martinstenrose/wordleland/internal/i18n"
	"github.com/martinstenrose/wordleland/internal/stats"
	"github.com/martinstenrose/wordleland/internal/store"
	"github.com/martinstenrose/wordleland/internal/wordle"
)

// minYearMonths is how many months of a year need results before it has a
// winner worth naming. With one, the year's winner is the month's, and the
// month's own message has just said so.
const minYearMonths = 2

// NewYearly returns the year's closure: who won it, which is whoever won
// the most of its months, as the season on the Months page counts it. It
// has the same contract as NewMonthly.
//
// It always waits for December's winner, so it belongs beside NewMonthly
// and has no variable of its own: without the months being announced it
// would never be due.
func NewYearly(db *sql.DB, cats i18n.Catalogues, locale string,
	send func(ctx context.Context, text string) error) func(context.Context, time.Time) error {

	t := i18n.NewTranslator(cats, locale)
	// Serialized for the reason NewMonthly is.
	var mu sync.Mutex

	return func(ctx context.Context, now time.Time) error {
		// Only these two months can have a year to close, and this runs
		// after every live message: do not read the store for the rest.
		if now.Month() != time.January && !lastDayOfYear(now) {
			return nil
		}

		mu.Lock()
		defer mu.Unlock()

		players, err := store.ListPlayers(ctx, db)
		if err != nil {
			return fmt.Errorf("list players: %w", err)
		}
		results, err := store.ResultsForBoard(ctx, db)
		if err != nil {
			return fmt.Errorf("read results: %w", err)
		}

		// The year before stays due for all of January, as a month does for
		// all of the next one.
		year := now.Year() - 1
		if lastDayOfYear(now) {
			if !fullHouse(players, results, wordle.PuzzleForDate(now)) {
				return nil
			}
			year = now.Year()
		}
		done, err := store.YearAnnounced(ctx, db, year)
		if err != nil {
			return fmt.Errorf("check whether %d was announced: %w", year, err)
		}
		if done {
			return nil
		}

		// Scored as of the year's end even when posted on its last evening:
		// December has to count as closed for its win to count.
		end := time.Date(year+1, time.January, 1, 0, 0, 0, 0, now.Location())
		var months []stats.Month
		for _, m := range stats.ComputeMonths(players, results, stats.DefaultOptions(end)) {
			if m.Year == year {
				months = append(months, m)
			}
		}
		if _, played := monthByKey(months, year, time.December); played {
			posted, err := store.MonthAnnounced(ctx, db, year, time.December)
			if err != nil {
				return fmt.Errorf("check whether %d-12 was announced: %w", year, err)
			}
			if !posted {
				return nil
			}
		}

		text, ok := yearPost(t, year, months, results, end)
		if !ok {
			// Not recorded, for the reason a silent month is not.
			return nil
		}
		if err := send(ctx, text); err != nil {
			return fmt.Errorf("post to signal: %w", err)
		}
		if err := store.RecordYearAnnouncement(ctx, db, year); err != nil {
			// The same trade as the month: a duplicate rather than a loss.
			return fmt.Errorf("record that %d was announced: %w", year, err)
		}
		return nil
	}
}

func lastDayOfYear(date time.Time) bool {
	return date.Month() == time.December && lastDayOfMonth(date)
}

// yearPost is the whole message: who won the year, the best month anybody
// had in it, and what the group did between them.
func yearPost(t i18n.Translator, year int, months []stats.Month, results []store.BoardResult,
	end time.Time) (string, bool) {

	winner, ok := yearLine(t, year, months, end)
	if !ok {
		return "", false
	}
	return strings.Join([]string{winner, bestMonthLine(t, months), yearGroupLine(t, year, results)}, "\n"), true
}

// bestMonthLine names the lowest average anybody finished a month on, which
// is always a month's winner's. Months that read the same to the hundredth
// share it, oldest first, as a tie is shared everywhere else.
func bestMonthLine(t i18n.Translator, months []stats.Month) string {
	best := ""
	var lowest float64
	var who []string
	// Months come newest first.
	for i := len(months) - 1; i >= 0; i-- {
		m := months[i]
		if len(m.Winners) == 0 {
			continue
		}
		average := *m.Winners[0].Average
		shown := t.Decimal(average, 2)
		switch {
		case shown == best:
		case best == "" || average < lowest:
			best, lowest, who = shown, average, nil
		default:
			continue
		}
		who = append(who, t.T("announce.year.inMonth", joinNames(t, playerNames(m.Winners)),
			t.T("month."+strconv.Itoa(int(m.Month)))))
	}
	return "📅 " + t.T("announce.year.bestMonth", joinNames(t, who), best)
}

// yearGroupLine counts everybody who posted in the year and what they posted.
func yearGroupLine(t i18n.Translator, year int, results []store.BoardResult) string {
	players := map[int64]bool{}
	posted := 0
	for _, r := range results {
		if r.Date.Year() == year {
			players[r.PlayerID] = true
			posted++
		}
	}
	return "👥 " + t.T("announce.year.group", len(players), posted)
}

// yearLine names the year's winner and who came closest. Level on monthly
// wins is a shared year: the Months page says the lead is shared on the same
// count, and its ordering by podiums below that is not a tiebreak it claims.
//
// A month won jointly is a win for each of them, so the counts can add up to
// more than the year has months. The line says so when there was one.
func yearLine(t i18n.Translator, year int, months []stats.Month, end time.Time) (string, bool) {
	if len(months) < minYearMonths {
		return "", false
	}
	// Rows come sorted by wins, most first.
	rows := stats.ComputeSeason(months, end).Rows
	if len(rows) == 0 || rows[0].Wins == 0 {
		return "", false
	}

	most, next := rows[0].Wins, 0
	var winners, runnersUp []string
	for _, row := range rows {
		switch {
		case row.Wins == most:
			winners = append(winners, row.Name)
		case row.Wins > 0 && (next == 0 || row.Wins == next):
			next = row.Wins
			runnersUp = append(runnersUp, row.Name)
		}
	}

	sharedMonths := 0
	for _, m := range months {
		if len(m.Winners) > 1 {
			sharedMonths++
		}
	}
	note := ""
	if sharedMonths > 0 {
		note = " " + t.TN("announce.year.sharedMonths", sharedMonths)
	}

	names, label := joinNames(t, winners), strconv.Itoa(year)
	switch {
	case len(winners) > 1:
		return "👑 " + t.TP("announce.year.shared", most, names, label, most) + note, true
	case len(runnersUp) > 0:
		return "👑 " + t.TP("announce.year.margin", most, names, label, most,
			joinNames(t, runnersUp), next) + note, true
	default:
		return "👑 " + t.TP("announce.year.alone", most, names, label, most), true
	}
}
