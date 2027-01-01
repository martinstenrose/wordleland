package web

import (
	"strconv"
	"time"
	"unicode"

	"github.com/martinstenrose/wordleland/internal/stats"
)

// seasonCard is the season at the foot of the months page: a calendar
// year's places, a row per player and always twelve columns, so a year
// looks the same whether the board has played one month of it or all.
type seasonCard struct {
	Title string
	// Years switches the season between years, nil when the board has only
	// the one; the title carries the year then.
	Years []chromeOpt
	// Line says where the season stands: who leads it, who won it once it
	// is over, or that nobody has won a month yet.
	Line string
	Cols []seasonCol
	Rows []seasonRow
}

// seasonCol heads one month of the season. Href is empty for a month with no
// results — from before the board began, or still to come — which is an
// empty place and not a link.
type seasonCol struct {
	Short string
	// Letter is all a phone has the width for. Name is the month in full,
	// for a screen reader, which would otherwise hear the letter there.
	Letter  string
	Name    string
	Href    string
	On      bool
	Running bool
}

// seasonRow is one player's season, pre-formatted.
type seasonRow struct {
	Name string
	Href string
	Wins int
	// Podiums and Place are the finishes in the top three and the average
	// place, over finished months: "–" before there is one.
	Podiums string
	Place   string
	// Summary is the same two figures in words, for a width with no columns
	// for them. Empty when neither has anything to say.
	Summary string
	Marks   []seasonMark
}

// seasonMark is one tile. One with no Href is a month with no results.
type seasonMark struct {
	// Label is the finishing place, or a dot where they were not ranked —
	// which is not the same as finishing last. A win carries the trophy
	// instead of a 1.
	Label   string
	Won     bool
	Podium  bool
	Gap     bool
	Running bool
	// On is the month the page has open.
	On    bool
	Href  string
	Title string
}

// seasonCardFor builds the season of the open month's year. months is every
// month on the board, newest first, and href the way to one by its key.
func seasonCardFor(t translator, months []stats.Month, open stats.Month, now time.Time,
	prefix string, href func(key string) string) seasonCard {

	year := strconv.Itoa(open.Year)
	card := seasonCard{Title: t.T("months.season")}

	// A board that spans more than one year has a switch between them, each
	// opening on its latest month.
	var played []stats.Month
	for _, m := range months {
		if m.Year == open.Year {
			played = append(played, m)
		}
		label := strconv.Itoa(m.Year)
		if n := len(card.Years); n == 0 || card.Years[n-1].Label != label {
			card.Years = append(card.Years, chromeOpt{Label: label, Href: href(monthKey(m)), On: m.Year == open.Year})
		}
	}
	if len(card.Years) < 2 {
		card.Years = nil
		card.Title = t.T("months.seasonYear", year)
	}

	card.Cols = make([]seasonCol, 12)
	for i := range card.Cols {
		month := time.Month(i + 1)
		short := shortMonthName(t, month)
		card.Cols[i] = seasonCol{
			Short: short, Letter: string([]rune(short)[:1]),
			Name: t.T("month."+strconv.Itoa(i+1)) + " " + year,
		}
	}
	for _, m := range played {
		col := &card.Cols[m.Month-1]
		col.Href = href(monthKey(m))
		col.On = m.Month == open.Month
		col.Running = !m.Complete(now)
	}

	season := stats.ComputeSeason(played, now)
	mostWins := 0
	var leaders []string
	for _, row := range season.Rows {
		card.Rows = append(card.Rows, seasonRowFor(t, row, card.Cols, prefix))
		switch {
		case row.Wins > mostWins:
			mostWins, leaders = row.Wins, []string{row.Name}
		case row.Wins == mostWins && row.Wins > 0:
			leaders = append(leaders, row.Name)
		}
	}
	card.Line = seasonLine(t, open.Year, played, leaders, mostWins, now)
	return card
}

func seasonRowFor(t translator, row stats.SeasonRow, cols []seasonCol, prefix string) seasonRow {
	view := seasonRow{
		Name: row.Name, Href: prefix + "/players/" + row.Slug,
		Wins: row.Wins, Podiums: "–", Place: "–",
		Marks: make([]seasonMark, len(cols)),
	}
	places := map[time.Month]stats.SeasonMark{}
	for _, mark := range row.Marks {
		if mark.Rank > 0 {
			places[mark.Month] = mark
		}
	}

	finished, podiums, sum := 0, 0, 0
	for i, col := range cols {
		if col.Href == "" {
			continue
		}
		cell := seasonMark{Label: "·", Gap: true, On: col.On, Href: col.Href, Title: col.Name}
		if mark, ok := places[time.Month(i+1)]; ok {
			cell.Gap = false
			cell.Label = t.Integer(mark.Rank)
			cell.Running = mark.Running
			cell.Won = mark.Won && !mark.Running
			cell.Podium = mark.Rank <= 3
			if !mark.Running {
				finished++
				sum += mark.Rank
				if cell.Podium {
					podiums++
				}
			}
		}
		view.Marks[i] = cell
	}

	// stats.SeasonRow.Podiums counts the running month too. Beside an
	// average place that does not, the two would describe different months.
	if finished > 0 {
		view.Podiums = t.Integer(podiums)
		view.Place = t.Decimal(float64(sum)/float64(finished), 1)
		view.Summary = t.T("months.seasonPlace", view.Place)
		if podiums > 0 {
			view.Summary = t.T("months.seasonSummary", view.Podiums, view.Place)
		}
	}
	return view
}

// seasonLine is the sentence above the grid. played is the year's months,
// newest first.
func seasonLine(t translator, year int, played []stats.Month, leaders []string, wins int, now time.Time) string {
	over := year < now.Year()
	switch {
	case len(leaders) == 0 && len(played) == 1 && !played[0].Complete(now):
		name := []rune(t.T("month." + strconv.Itoa(int(played[0].Month))))
		name[0] = unicode.ToUpper(name[0])
		return t.T("months.seasonBegun", string(name))
	case len(leaders) == 0:
		return ""
	case over && len(leaders) == 1:
		return t.TP("months.seasonWon", wins, leaders[0], strconv.Itoa(year), wins)
	case over:
		return t.TP("months.seasonWonShared", wins, joinList(t, leaders), strconv.Itoa(year), wins)
	}

	line := t.TP("months.seasonLeader", wins, leaders[0], wins)
	if len(leaders) > 1 {
		line = t.TP("months.seasonShared", wins, joinList(t, leaders), wins)
	}
	// The months after the running one.
	if left := 12 - int(now.Month()); left > 0 {
		line += " " + t.TN("months.seasonToGo", left)
	}
	return line
}
