package ingest

import (
	"context"
	"database/sql"
	"errors"

	"github.com/martinstenrose/wordleland/internal/store"
	"github.com/martinstenrose/wordleland/internal/wordle"
)

// ExistsError is a hand entry refused because the player already has a
// result for that puzzle and the caller did not ask to replace it. It
// carries the row that is there, so the caller can say what it would
// overwrite.
type ExistsError struct{ Existing store.Result }

func (e *ExistsError) Error() string { return "a result already exists for that puzzle" }

// ErrNotTheirs is a player's entry refused because the result is not
// theirs to enter or change: it is for another player, or an admin entered
// what is there.
var ErrNotTheirs = errors.New("that result is not the player's to change")

// Enter files a result somebody typed in for a player they named: the
// CLI's `results set` and the forms on a day's page.
//
// It differs from Apply in the one way that matters. The row is stamped
// with the acting user, which is what makes it win over anything automated
// arriving later for the same puzzle — see store.UpsertResult — so the
// actor must be a user. And because a person can mistype a day, an existing
// result is only overwritten when replace says so: without it the entry is
// refused with an *ExistsError and nothing is written. The exception is an
// entry that only adds a grid — see addsGridOnly.
//
// A player may enter for themselves and nobody else — the login linked to
// the player is what grants it — and may not change a result an admin
// entered: an admin's entry is a correction, and a correction the
// corrected can quietly undo is not one. Both are refused with
// ErrNotTheirs, here rather than in a handler, so no route can forget to.
//
// The sender and slug fields of sub are not read; the player is the one
// given. Like any direct naming, it never reactivates a retired player.
func Enter(ctx context.Context, db *sql.DB, actor store.Actor,
	player store.Player, sub Submission, replace bool) (store.Outcome, error) {

	if actor.UserID == nil {
		return "", errors.New("a result entered by hand needs a user to attribute it to")
	}
	if err := sub.Validate(); err != nil {
		return "", err
	}
	date, err := wordle.DateForPuzzle(sub.PuzzleNo)
	if err != nil {
		return "", &ValidationError{err: err}
	}

	result := store.Result{
		PuzzleNo: sub.PuzzleNo,
		Date:     date,
		PlayerID: player.ID,
		Guesses:  sub.Guesses,
		Solved:   sub.Solved,
		HardMode: sub.HardMode,
		Grid:     string(sub.Grid),
	}

	own := actor.Kind == store.ActorPlayer
	if own && (player.UserID == nil || *player.UserID != *actor.UserID) {
		return "", ErrNotTheirs
	}

	var outcome store.Outcome
	err = store.InTx(ctx, db, func(tx *sql.Tx) error {
		// Read inside the transaction the write happens in, so a result
		// the bridge files in between is refused too rather than
		// overwritten unseen.
		existing, err := store.ResultFor(ctx, tx, sub.PuzzleNo, player.ID)
		switch {
		case errors.Is(err, store.ErrResultNotFound):
		case err != nil:
			return err
		case own && existing.EnteredBy != nil && *existing.EnteredBy != *actor.UserID:
			return ErrNotTheirs
		case !replace && !addsGridOnly(*existing, result):
			return &ExistsError{Existing: *existing}
		}

		var previous *store.Result
		outcome, previous, err = store.UpsertResult(ctx, tx, result, actor.UserID, nil)
		if err != nil {
			return err
		}
		action := store.ActionResultCreated
		if outcome == store.OutcomeUpdated {
			action = store.ActionResultUpdated
		}
		return store.LogResultActivityVia(ctx, tx, actor, action, player.ID, result, previous, sub.Via)
	})
	if err != nil {
		return "", err
	}
	return outcome, nil
}

// addsGridOnly reports whether filing entry over existing would change
// nothing but give a result its missing grid: the same score, the same
// mode, no grid stored and one brought. That is not the overwrite replace
// guards against — no score or grid is lost by it — so it needs no asking.
// The row does become the user's own entry, as any result entered by hand
// is.
func addsGridOnly(existing, entry store.Result) bool {
	sameGuesses := (existing.Guesses == nil) == (entry.Guesses == nil) &&
		(existing.Guesses == nil || *existing.Guesses == *entry.Guesses)
	return existing.Grid == "" && entry.Grid != "" &&
		existing.Solved == entry.Solved && sameGuesses &&
		existing.HardMode == entry.HardMode
}
