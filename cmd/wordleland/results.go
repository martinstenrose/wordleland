package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/martinstenrose/wordleland/internal/ingest"
	"github.com/martinstenrose/wordleland/internal/store"
	"github.com/martinstenrose/wordleland/internal/wordle"
)

func runResults(e *env, args []string) error {
	return dispatch(e, "results", []subcommand{
		{"set", "record or correct a result", resultsSet},
		{"unset", "delete a result, restoring the did-not-play state", resultsUnset},
	}, args)
}

func resultsSet(e *env, args []string) error {
	fs := flagSet(e, "results set")
	player := fs.String("player", "", "slug of the player")
	puzzle := fs.Int("puzzle", 0, "Wordle puzzle number")
	guesses := fs.Int("guesses", 0, "guesses taken, 1-6")
	failed := fs.Bool("failed", false, "the player did not solve it")
	hardMode := fs.Bool("hard-mode", false, "played in hard mode")
	grid := fs.String("grid", "", "the guesses as rows of g, y and n (green, yellow, neither), e.g. nynny/ggnyn/ggggg")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireFlag(*player, "player"); err != nil {
		return err
	}
	if *puzzle <= 0 {
		return errors.New("--puzzle is required")
	}
	if *failed == (*guesses > 0) {
		return errors.New("give either --guesses or --failed")
	}
	if !*failed && (*guesses < 1 || *guesses > 6) {
		return errors.New("--guesses must be between 1 and 6")
	}

	actor, err := e.actor()
	if err != nil {
		return err
	}
	target, err := e.lookupPlayer(*player)
	if err != nil {
		return err
	}
	sub := ingest.Submission{PuzzleNo: *puzzle, Solved: !*failed, HardMode: *hardMode}
	if !*failed {
		sub.Guesses = guesses
	}
	if *grid != "" {
		// Rows are split on a slash, the way a grid is stored and the way
		// one argument can carry several lines; a shell has no squares on
		// its keyboard, so letters are the form to ask for. Whether the
		// rows agree with the score is Enter's to refuse.
		read, ok := wordle.ReadGrid(strings.ReplaceAll(*grid, "/", "\n"))
		if !ok {
			return errors.New("--grid must be rows of five letters, each g, y or n, separated by /")
		}
		sub.Grid = read
	}

	// Entered as the acting admin, which locks the row against later
	// automated overwrites — the whole point of correcting by hand. The
	// command is "record or correct", so it replaces what is there.
	outcome, err := ingest.Enter(e.ctx, e.db, actor, target, sub, true)
	if err != nil {
		return err
	}
	result := store.Result{Guesses: sub.Guesses, Solved: sub.Solved, HardMode: sub.HardMode, Grid: string(sub.Grid)}

	fmt.Fprintf(e.out, "%s %s for puzzle %d: %s.\n",
		pastTense(outcome), target.Slug, *puzzle, describeResult(result))
	fmt.Fprintln(e.out, "This value now wins over anything the Signal bridge sends for that puzzle.")
	return nil
}

func describeResult(r store.Result) string {
	suffix := ""
	if r.HardMode {
		suffix = " (hard mode)"
	}
	if r.Grid != "" {
		suffix += ", with its grid"
	}
	if !r.Solved {
		return "failed" + suffix
	}
	return fmt.Sprintf("%d guesses%s", *r.Guesses, suffix)
}

func pastTense(o store.Outcome) string {
	if o == store.OutcomeCreated {
		return "Recorded"
	}
	return "Updated"
}

func resultsUnset(e *env, args []string) error {
	fs := flagSet(e, "results unset")
	player := fs.String("player", "", "slug of the player")
	puzzle := fs.Int("puzzle", 0, "Wordle puzzle number")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireFlag(*player, "player"); err != nil {
		return err
	}
	if *puzzle <= 0 {
		return errors.New("--puzzle is required")
	}

	actor, err := e.actor()
	if err != nil {
		return err
	}
	target, err := e.lookupPlayer(*player)
	if err != nil {
		return err
	}

	if err := store.DeleteResult(e.ctx, e.db, actor, target.ID, *puzzle); err != nil {
		if errors.Is(err, store.ErrResultNotFound) {
			return fmt.Errorf("%s has no result for puzzle %d", target.Slug, *puzzle)
		}
		return err
	}

	fmt.Fprintf(e.out, "Deleted %s's result for puzzle %d. They now count as not having played.\n",
		target.Slug, *puzzle)
	// Stated because it is the one way a hand-entered value stops winning.
	fmt.Fprintln(e.out, "Note: the Signal bridge can now write a result for that puzzle again.")
	return nil
}
