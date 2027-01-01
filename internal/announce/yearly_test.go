package announce

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/martinstenrose/wordleland/internal/store"
)

// yearDB has Alice winning October and December, and Bob November.
func yearDB(t *testing.T) *sql.DB {
	t.Helper()
	db := announceDB(t)
	mustPlayer(t, db, "Alice", "alice")
	mustPlayer(t, db, "Bob", "bob")
	fill(t, db, "alice", 2026, time.October, 1, 3, 2)
	fill(t, db, "bob", 2026, time.October, 1, 3, 4)
	fill(t, db, "alice", 2026, time.November, 1, 3, 4)
	fill(t, db, "bob", 2026, time.November, 1, 3, 2)
	fill(t, db, "alice", 2026, time.December, 29, 3, 2)
	fill(t, db, "bob", 2026, time.December, 29, 3, 4)
	return db
}

// firstLine is who won, apart from the lines about the year under it.
func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return line
}

func decemberPosted(t *testing.T, db *sql.DB) {
	t.Helper()
	if err := store.RecordMonthAnnouncement(context.Background(), db, 2026, time.December); err != nil {
		t.Fatal(err)
	}
}

func newYear(day, hour int) time.Time {
	return time.Date(2027, time.January, day, hour, 1, 0, 0, time.Local)
}

// Late, as it is on a deployment that gains this after December's winner
// went out — and once, however often it is checked.
func TestAnnouncesTheYearOnceEvenLate(t *testing.T) {
	t.Parallel()
	for locale, want := range map[string]string{
		"en": "👑 Alice won 2026 with 2 monthly wins, ahead of Bob on 1.",
		"sv": "👑 Alice vann 2026 med 2 månadsvinster, före Bob på 1.",
	} {
		db := yearDB(t)
		decemberPosted(t, db)
		var c collector
		announce := NewYearly(db, loadCatalogues(t), locale, c.send)
		for range 2 {
			if err := announce(context.Background(), newYear(9, 12)); err != nil {
				t.Fatal(err)
			}
		}
		if got := firstLine(c.only(t)); got != want {
			t.Errorf("%s: message = %q, want %q", locale, got, want)
		}
	}
}

// The last result of the year posts December and then the year, whatever
// order they are checked in, with December's win counted.
func TestTheYearFollowsDecember(t *testing.T) {
	t.Parallel()
	db := yearDB(t)
	cats := loadCatalogues(t)
	var c collector
	monthly := NewMonthly(db, cats, "en", false, false, c.send)
	yearly := NewYearly(db, cats, "en", c.send)
	now := time.Date(2026, time.December, 31, 21, 0, 0, 0, time.Local)
	for _, check := range []func(context.Context, time.Time) error{yearly, monthly, yearly} {
		if err := check(context.Background(), now); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.sent) != 2 || !strings.HasPrefix(c.sent[0], "🏆") ||
		firstLine(c.sent[1]) != "👑 Alice won 2026 with 2 monthly wins, ahead of Bob on 1." {
		t.Errorf("posted %q, want December's winner and then the year's", c.sent)
	}
}

func TestTheYearStaysQuiet(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T) *sql.DB
		now   time.Time
	}{
		{"before December's winner is out", yearDB, newYear(1, 0)},
		{"on the last day with somebody still to play", func(t *testing.T) *sql.DB {
			db := yearDB(t)
			decemberPosted(t, db)
			mustPlayer(t, db, "Cleo", "cleo")
			fill(t, db, "cleo", 2026, time.December, 30, 1, 5)
			return db
		}, time.Date(2026, time.December, 31, 21, 0, 0, 0, time.Local)},
		{"once January is over", func(t *testing.T) *sql.DB {
			db := yearDB(t)
			decemberPosted(t, db)
			return db
		}, time.Date(2027, time.February, 1, 0, 1, 0, 0, time.Local)},
		{"for a year of one month", func(t *testing.T) *sql.DB {
			db := announceDB(t)
			mustPlayer(t, db, "Alice", "alice")
			fill(t, db, "alice", 2026, time.December, 29, 3, 2)
			decemberPosted(t, db)
			return db
		}, newYear(1, 0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var c collector
			if err := NewYearly(tc.setup(t), loadCatalogues(t), "en", c.send)(context.Background(), tc.now); err != nil {
				t.Fatal(err)
			}
			if len(c.sent) != 0 {
				t.Errorf("posted %q, want nothing", c.sent)
			}
		})
	}
}

func TestALevelYearIsShared(t *testing.T) {
	t.Parallel()
	db := yearDB(t)
	fill(t, db, "alice", 2026, time.September, 1, 3, 4)
	fill(t, db, "bob", 2026, time.September, 1, 3, 2)
	decemberPosted(t, db)
	var c collector
	if err := NewYearly(db, loadCatalogues(t), "en", c.send)(context.Background(), newYear(1, 12)); err != nil {
		t.Fatal(err)
	}
	if got, want := firstLine(c.only(t)), "👑 Bob and Alice share the 2026 title with 2 monthly wins each."; got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
}

func TestAYearNobodyElseTookAMonthOf(t *testing.T) {
	t.Parallel()
	db := announceDB(t)
	mustPlayer(t, db, "Alice", "alice")
	mustPlayer(t, db, "Bob", "bob")
	for _, month := range []time.Month{time.October, time.November} {
		fill(t, db, "alice", 2026, month, 1, 3, 2)
		fill(t, db, "bob", 2026, month, 1, 3, 4)
	}
	// Nobody played December, so there is no December message to wait for.
	var c collector
	if err := NewYearly(db, loadCatalogues(t), "en", c.send)(context.Background(), newYear(1, 12)); err != nil {
		t.Fatal(err)
	}
	if got, want := firstLine(c.only(t)), "👑 Alice won 2026 with 2 monthly wins. Nobody else took a month."; got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
}

// A month won jointly counts for both, so the wins add up to more than the
// months there were. The message has to say why.
func TestTheYearSaysWhenMonthsWereShared(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		locale string
		shared []time.Month
		want   string
	}{
		{"en", []time.Month{time.September}, "👑 Alice won 2026 with 3 monthly wins, ahead of Bob on 2. " +
			"1 month was shared and counts for everyone who won it."},
		{"en", []time.Month{time.August, time.September}, "👑 Alice won 2026 with 4 monthly wins, ahead of Bob on 3. " +
			"2 months were shared and count for everyone who won them."},
		{"sv", []time.Month{time.September}, "👑 Alice vann 2026 med 3 månadsvinster, före Bob på 2. " +
			"1 månad delades och räknas för alla som vann den."},
	} {
		db := yearDB(t)
		for _, month := range tc.shared {
			fill(t, db, "alice", 2026, month, 1, 3, 3)
			fill(t, db, "bob", 2026, month, 1, 3, 3)
		}
		decemberPosted(t, db)
		var c collector
		if err := NewYearly(db, loadCatalogues(t), tc.locale, c.send)(context.Background(), newYear(1, 12)); err != nil {
			t.Fatal(err)
		}
		if got := firstLine(c.only(t)); got != tc.want {
			t.Errorf("message = %q, want %q", got, tc.want)
		}
	}
}

// Under the winner: the best month anybody had, whoever won the year, and
// what the group did. December's three twos are spread over 31 days as
// October's are, so the two months read the same and share the line;
// November is a day shorter, so the same twos average lower there.
func TestTheYearsOtherLines(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, locale string
		november     bool
		want         string
	}{
		{"one best month", "sv", true,
			"📅 Årets bästa månad: Bob i november, 6,50 i snitt.\n👥 2 spelare, 18 resultat under året."},
		{"one best month in English", "en", true,
			"📅 Best month of the year: Bob in November, 6.50 on average.\n👥 2 players, 18 results over the year."},
		{"two that read the same", "en", false,
			"📅 Best month of the year: Alice in October and Alice in December, 6.52 on average.\n👥 2 players, 12 results over the year."},
	} {
		db := announceDB(t)
		mustPlayer(t, db, "Alice", "alice")
		mustPlayer(t, db, "Bob", "bob")
		for _, m := range []struct {
			month time.Month
			day   int
		}{{time.October, 1}, {time.December, 29}} {
			fill(t, db, "alice", 2026, m.month, m.day, 3, 2)
			fill(t, db, "bob", 2026, m.month, m.day, 3, 4)
		}
		if tc.november {
			fill(t, db, "alice", 2026, time.November, 1, 3, 4)
			fill(t, db, "bob", 2026, time.November, 1, 3, 2)
		}
		// Next year's first result is not this year's.
		fill(t, db, "alice", 2027, time.January, 1, 1, 2)
		decemberPosted(t, db)
		var c collector
		if err := NewYearly(db, loadCatalogues(t), tc.locale, c.send)(context.Background(), newYear(1, 12)); err != nil {
			t.Fatal(err)
		}
		if _, got, _ := strings.Cut(c.only(t), "\n"); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
