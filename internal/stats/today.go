package stats

import (
	"sort"
	"time"

	"github.com/martinstenrose/wordleland/internal/store"
)

// When a puzzle is called hard or easy: the daily recap says so, and the
// bot does when asked about a day, on the same terms.
const (
	// DayDelta is how far a day's mean has to sit from the group's usual
	// before the day is called hard or easy: three quarters of a guess.
	DayDelta = 0.75
	// DayMinFiled is how many results a day needs before its mean says
	// anything about the puzzle rather than about who happened to play.
	DayMinFiled = 3
)

// TodayEntry is one player's result for the current puzzle.
type TodayEntry struct {
	store.Player

	// Guesses is 0 for a failure; Solved says which.
	Guesses  int
	Solved   bool
	HardMode bool

	// PostedAt is when the result was posted in the group, nil when it was
	// not or that is unknown.
	PostedAt *time.Time

	// Grid is the squares the result was posted with, "" when none were
	// kept.
	Grid string
}

// Today is the state of the current puzzle: who has filed, who has not, and
// the best score so far.
type Today struct {
	PuzzleNo int

	// Filed is ordered best first, ties broken by hard mode and then by
	// name so the order is stable through the day rather than shuffling as
	// rows arrive.
	Filed []TodayEntry

	// Missing lists the players expected today with no result yet: active,
	// and seen within AwayAfter days. Retired players are left out: they
	// are not expected, so listing them as absent would be wrong every day
	// forever.
	Missing []store.Player

	// Away lists the active players nobody is waiting for: they have
	// played, but not today and not in the AwayAfter days before it. They
	// are still members — posting again is all it takes to be expected the
	// next day.
	Away []store.Player

	// Best is the lowest solved score, nil when nobody has solved it yet —
	// including when everyone who filed has failed. Where that score is
	// shared across both modes it is a hard-mode one, following Filed.
	Best *TodayEntry

	// BestShared counts how many people hold that score. A tie is a real
	// outcome, and naming one of them would be picking a winner the day
	// does not have.
	BestShared int

	// First and Last are the earliest and latest posting among the filers
	// whose result carries a posting time. Both are nil unless at least two
	// do: one stamped result makes its player first and last at once, which
	// is no ordering at all.
	First, Last *TodayEntry
}

// Filedcount and Expected let the view say "9 of 12" without recounting.
func (t Today) FiledCount() int { return len(t.Filed) }
func (t Today) Expected() int   { return len(t.Filed) + len(t.Missing) }

// AwayAfter is how many days without a result it takes before a player
// stops being expected.
//
// A week is long enough that a missed day or a long weekend does not
// count, and short enough that a holiday does not hold the group up for
// most of it. Before this, a player on one was counted as missing every
// day of it — the day never closed early, and the Today page
// listed them as still to play — until an admin retired them by hand and
// un-retired them on their return. Retiring is for somebody who has left;
// this is for somebody who is merely not here, and it needs no one to
// notice in either direction.
//
// It applies to somebody who has played and stopped. A player with no
// result at all yet is expected: they were added because they are about to
// post, and there is no absence to measure.
const AwayAfter = 7

// ComputeToday reduces the history to the current puzzle.
//
// It reads the unfiltered history on purpose. Today is a factual question —
// who has posted — and answering it through the hard-mode filter would
// report a player as missing on a day they actually played.
func ComputeToday(players []store.Player, results []store.BoardResult, currentPuzzle int) Today {
	byPlayer := make(map[int64]store.BoardResult, len(players))
	// recent is who filed in the AwayAfter days before this one. Only
	// before: a result from after the day says nothing about who was
	// expected on it, and this is asked of past days too.
	// played is who had filed anything at all by then.
	recent := make(map[int64]bool, len(players))
	played := make(map[int64]bool, len(players))
	for _, r := range results {
		switch {
		case r.PuzzleNo == currentPuzzle:
			byPlayer[r.PlayerID] = r
		case r.PuzzleNo < currentPuzzle:
			played[r.PlayerID] = true
			if r.PuzzleNo >= currentPuzzle-AwayAfter {
				recent[r.PlayerID] = true
			}
		}
	}

	today := Today{PuzzleNo: currentPuzzle}
	for _, p := range players {
		r, filed := byPlayer[p.ID]
		if !filed {
			switch {
			case !p.Active:
			case recent[p.ID] || !played[p.ID]:
				today.Missing = append(today.Missing, p)
			default:
				today.Away = append(today.Away, p)
			}
			continue
		}
		today.Filed = append(today.Filed, TodayEntry{
			Player: p, Guesses: r.Guesses, Solved: r.Solved, HardMode: r.HardMode,
			PostedAt: r.PostedAt, Grid: r.Grid,
		})
	}

	sort.Slice(today.Filed, func(i, j int) bool {
		a, b := today.Filed[i], today.Filed[j]
		if a.Solved != b.Solved {
			return a.Solved
		}
		if a.Solved && a.Guesses != b.Guesses {
			return a.Guesses < b.Guesses
		}
		// Hard mode orders two identical results; it never beats a better
		// one, so a 3 stays ahead of a 4 played hard. Applies to a shared
		// failure too: two X's are the same result as much as two 3s are.
		if a.HardMode != b.HardMode {
			return a.HardMode
		}
		return a.Name < b.Name
	})
	sort.Slice(today.Missing, func(i, j int) bool {
		return today.Missing[i].Name < today.Missing[j].Name
	})
	sort.Slice(today.Away, func(i, j int) bool {
		return today.Away[i].Name < today.Away[j].Name
	})

	if len(today.Filed) > 0 && today.Filed[0].Solved {
		best := today.Filed[0]
		today.Best = &best
		for _, e := range today.Filed {
			if e.Solved && e.Guesses == best.Guesses {
				today.BestShared++
			}
		}
	}

	today.First, today.Last = postingOrder(today.Filed)
	return today
}

// postingOrder finds the earliest and latest stamped filer, nil for both
// unless at least two are stamped. Ties on the clock go by name, so the
// answer is stable rather than depending on the order rows were read in.
func postingOrder(filed []TodayEntry) (first, last *TodayEntry) {
	var stamped []TodayEntry
	for _, e := range filed {
		if e.PostedAt != nil {
			stamped = append(stamped, e)
		}
	}
	if len(stamped) < 2 {
		return nil, nil
	}
	sort.SliceStable(stamped, func(i, j int) bool {
		a, b := stamped[i], stamped[j]
		if !a.PostedAt.Equal(*b.PostedAt) {
			return a.PostedAt.Before(*b.PostedAt)
		}
		return a.Name < b.Name
	})
	return &stamped[0], &stamped[len(stamped)-1]
}
