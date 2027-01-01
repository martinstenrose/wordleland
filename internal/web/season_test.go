package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/martinstenrose/wordleland/internal/stats"
	"github.com/martinstenrose/wordleland/internal/store"
)

// seasonMonth is a month in which the players finished in the order given,
// each group sharing a place.
func seasonMonth(year int, month time.Month, groups ...[]store.Player) stats.Month {
	m := stats.Month{Year: year, Month: month}
	place := 1
	for _, group := range groups {
		for _, player := range group {
			average := 3 + float64(place)/10
			p := stats.MonthPlayer{Player: player, Rank: place, Average: &average}
			m.Ranked = append(m.Ranked, p)
			if place == 1 {
				m.Winners = append(m.Winners, p)
			}
		}
		place += len(group)
	}
	return m
}

func seasonFor(t *testing.T, locale string, now time.Time, open stats.Month, months ...stats.Month) seasonCard {
	t.Helper()
	cats, err := loadCatalogues()
	if err != nil {
		t.Fatal(err)
	}
	tr := translator{locale: locale, strings: cats[locale], fallback: cats["en"]}
	return seasonCardFor(tr, months, open, now, "", func(key string) string { return "?month=" + key })
}

var (
	alma = []store.Player{{ID: 1, Name: "Alma", Slug: "alma"}}
	bo   = []store.Player{{ID: 2, Name: "Bo", Slug: "bo"}}
	cleo = []store.Player{{ID: 3, Name: "Cleo", Slug: "cleo"}}
	dina = []store.Player{{ID: 4, Name: "Dina", Slug: "dina"}}
)

// What the line above the grid says at each point of a year.
func TestTheSeasonLineSaysWhereTheYearStands(t *testing.T) {
	t.Parallel()
	both := append(append([]store.Player{}, alma...), bo...)
	jan := seasonMonth(2026, time.January, alma, bo)
	feb := seasonMonth(2026, time.February, alma, bo)
	shared := seasonMonth(2026, time.March, both)
	on := func(month time.Month) time.Time { return time.Date(2026, month, 10, 12, 0, 0, 0, time.Local) }
	after := time.Date(2027, time.January, 1, 12, 0, 0, 0, time.Local)

	for _, tc := range []struct {
		name   string
		now    time.Time
		months []stats.Month
		en, sv string
	}{
		{"nobody has won yet", on(time.January), []stats.Month{jan},
			"The season has just begun. January is still running.",
			"Säsongen har precis börjat. Januari pågår fortfarande."},
		{"a leader", on(time.February), []stats.Month{feb, jan},
			"Alma leads the season with 1 monthly win. 10 months to go.",
			"Alma leder säsongen med 1 månadsvinst. 10 månader kvar."},
		{"a shared lead", on(time.April), []stats.Month{shared},
			"Alma and Bo share the lead with 1 monthly win each. 8 months to go.",
			"Alma och Bo delar ledningen med 1 månadsvinst var. 8 månader kvar."},
		{"a winner once it is over", after, []stats.Month{feb, jan},
			"Alma won the 2026 season with 2 monthly wins.",
			"Alma vann säsongen 2026 med 2 månadsvinster."},
		{"shared once it is over", after, []stats.Month{shared},
			"Alma and Bo shared the 2026 season with 1 monthly win each.",
			"Alma och Bo delade segern säsongen 2026 med 1 månadsvinst var."},
	} {
		for locale, want := range map[string]string{"en": tc.en, "sv": tc.sv} {
			if got := seasonFor(t, locale, tc.now, tc.months[0], tc.months...).Line; got != want {
				t.Errorf("%s (%s): %q, want %q", tc.name, locale, got, want)
			}
		}
	}
}

// Twelve columns whatever has been played: a month with no results is an
// empty place and not a link, before the board began or still to come.
func TestTheSeasonAlwaysHasTwelveMonths(t *testing.T) {
	t.Parallel()
	feb := seasonMonth(2026, time.February, alma, bo)
	mar := seasonMonth(2026, time.March, alma)
	card := seasonFor(t, "en", time.Date(2026, time.March, 10, 12, 0, 0, 0, time.Local), feb, mar, feb)

	if len(card.Cols) != 12 {
		t.Fatalf("%d columns, want 12", len(card.Cols))
	}
	for i, col := range card.Cols {
		played := i == 1 || i == 2
		if (col.Href != "") != played {
			t.Errorf("%s: href %q, want a link only for a played month", col.Name, col.Href)
		}
	}
	if !card.Cols[1].On || card.Cols[1].Running || card.Cols[2].On || !card.Cols[2].Running {
		t.Errorf("February should be the open month and March the running one: %+v", card.Cols[1:3])
	}
	if card.Title != "Season 2026" || card.Years != nil {
		t.Errorf("a board of one year has title %q and switch %v, want the year in the title and no switch", card.Title, card.Years)
	}

	bosMarks := card.Rows[1].Marks
	if len(bosMarks) != 12 || bosMarks[0].Href != "" || bosMarks[11].Href != "" {
		t.Errorf("a month with no results has a link in the rows: %+v", bosMarks)
	}
	if !bosMarks[2].Gap || bosMarks[2].Href == "" {
		t.Errorf("a played month Bo missed = %+v, want a gap that still goes to the month", bosMarks[2])
	}

	old := seasonMonth(2025, time.December, bo)
	card = seasonFor(t, "en", time.Date(2026, time.March, 10, 12, 0, 0, 0, time.Local), old, mar, feb, old)
	if card.Title != "Season" || len(card.Years) != 2 || card.Years[0].On || !card.Years[1].On {
		t.Errorf("a board of two years has title %q and switch %+v", card.Title, card.Years)
	}
	if card.Cols[1].Href != "" || card.Cols[11].Href == "" {
		t.Error("2025's columns are not 2025's months")
	}
}

// The figures are over finished months: the running one has no result yet.
// Nothing to count is a dash, and a phone's line leaves out no top threes.
func TestTheSeasonsFiguresAreOverFinishedMonths(t *testing.T) {
	t.Parallel()
	jan := seasonMonth(2026, time.January, alma, bo, cleo, dina)
	feb := seasonMonth(2026, time.February, dina, alma, bo, cleo)
	now := time.Date(2026, time.February, 10, 12, 0, 0, 0, time.Local)

	rows := map[string]seasonRow{}
	for _, row := range seasonFor(t, "en", now, feb, feb, jan).Rows {
		rows[row.Name] = row
	}
	if got := rows["Bo"]; got.Podiums != "1" || got.Place != "2.0" || got.Summary != "1× top three · avg place 2.0" {
		t.Errorf("Bo = %+v", got)
	}
	// Leading February, but nothing is won until it is over.
	if got := rows["Dina"]; got.Wins != 0 || got.Podiums != "0" || got.Summary != "avg place 4.0" || got.Marks[1].Won {
		t.Errorf("Dina = %+v", got)
	}
	for _, row := range seasonFor(t, "en", now, feb, feb).Rows {
		if row.Podiums != "–" || row.Place != "–" || row.Summary != "" {
			t.Errorf("with no finished month %s = %+v, want dashes and no summary", row.Name, row)
		}
	}
}

// A month with no results is drawn, and is not a link.
func TestAnUnplayedMonthIsNotALink(t *testing.T) {
	t.Parallel()
	srv := testServer(t)
	seedBoard(t, srv)
	slug, _, _ := store.EnsureShareSlug(context.Background(), srv.db)
	body := fetchAs(t, srv, "/share/"+slug+"/months", nil).Body.String()
	season, ok := sectionOf(body, `<div class="season-grid"`, `<ul class="season-legend">`)
	if !ok {
		t.Fatal("there is no season grid")
	}
	// Seeded over 26 days: at least ten months of any year are empty.
	if !strings.Contains(season, `<span class="season-tile none"></span>`) || !strings.Contains(season, `<span class="season-col none">`) {
		t.Error("the months with no results are not drawn as empty places")
	}
}
