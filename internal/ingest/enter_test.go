package ingest

import (
	"context"
	"errors"
	"testing"

	"github.com/martinstenrose/wordleland/internal/store"
)

// A result typed in by a person is stamped with them, and that stamp is
// what keeps the bridge from writing over it afterwards.
func TestEnterStampsTheUserAndThenWinsOverTheBridge(t *testing.T) {
	t.Parallel()

	db, actor := applyDB(t)
	ctx := context.Background()
	player := mustPlayer(t, db, actor, "Martin", "martin")

	four := 4
	outcome, err := Enter(ctx, db, actor, player,
		Submission{PuzzleNo: 1500, Solved: true, Guesses: &four, HardMode: true}, false)
	if err != nil || outcome != store.OutcomeCreated {
		t.Fatalf("Enter = %q, %v; want created", outcome, err)
	}

	got, err := store.ResultFor(ctx, db, 1500, player.ID)
	if err != nil {
		t.Fatalf("ResultFor: %v", err)
	}
	if got.EnteredBy == nil || *got.EnteredBy != *actor.UserID {
		t.Errorf("entered_by = %v, want the acting admin", got.EnteredBy)
	}
	if got.Guesses == nil || *got.Guesses != 4 || !got.HardMode {
		t.Errorf("stored %+v, want 4 in hard mode", got)
	}

	later, err := Apply(ctx, db, store.SystemActor(), submission("martin", 1500, 2), false)
	if err != nil || later.Status != StatusIgnored {
		t.Fatalf("automated write after a hand entry = %q, %v; want ignored", later.Status, err)
	}
}

// A mistyped day must not cost the score that was already there: without
// replace the entry is refused, says what it found, and writes nothing.
func TestEnterRefusesToOverwriteUnlessToldTo(t *testing.T) {
	t.Parallel()

	db, actor := applyDB(t)
	ctx := context.Background()
	player := mustPlayer(t, db, actor, "Martin", "martin")

	if _, err := Apply(ctx, db, store.SystemActor(), submission("martin", 1500, 3), false); err != nil {
		t.Fatalf("seed: %v", err)
	}

	five := 5
	sub := Submission{PuzzleNo: 1500, Solved: true, Guesses: &five}

	_, err := Enter(ctx, db, actor, player, sub, false)
	var exists *ExistsError
	if !errors.As(err, &exists) {
		t.Fatalf("Enter over an existing result = %v, want *ExistsError", err)
	}
	if exists.Existing.Guesses == nil || *exists.Existing.Guesses != 3 {
		t.Errorf("the refusal names %+v, want the 3 that is there", exists.Existing)
	}
	if got, _ := store.ResultFor(ctx, db, 1500, player.ID); got == nil || *got.Guesses != 3 {
		t.Errorf("a refused entry changed the result to %+v", got)
	}

	outcome, err := Enter(ctx, db, actor, player, sub, true)
	if err != nil || outcome != store.OutcomeUpdated {
		t.Fatalf("Enter with replace = %q, %v; want updated", outcome, err)
	}
	if got, _ := store.ResultFor(ctx, db, 1500, player.ID); got == nil || *got.Guesses != 5 || got.EnteredBy == nil {
		t.Errorf("after replacing, stored %+v; want the admin's 5", got)
	}
}

// The score is checked by the same rules as any other submission, and an
// entry nobody can be named for is not filed as if it were automated.
func TestEnterRefusesABadScoreAndAnActorWhoIsNoUser(t *testing.T) {
	t.Parallel()

	db, actor := applyDB(t)
	ctx := context.Background()
	player := mustPlayer(t, db, actor, "Martin", "martin")

	seven := 7
	_, err := Enter(ctx, db, actor, player, Submission{PuzzleNo: 1500, Solved: true, Guesses: &seven}, false)
	var invalid *ValidationError
	if !errors.As(err, &invalid) {
		t.Errorf("Enter with 7 guesses = %v, want a ValidationError", err)
	}

	four := 4
	if _, err := Enter(ctx, db, store.SystemActor(), player,
		Submission{PuzzleNo: 1500, Solved: true, Guesses: &four}, false); err == nil {
		t.Error("Enter as the system filed a result with nobody to attribute it to")
	}
	if _, err := store.ResultFor(ctx, db, 1500, player.ID); !errors.Is(err, store.ErrResultNotFound) {
		t.Errorf("a refused entry left a result behind: %v", err)
	}
}

// Giving a result the grid it never had loses nothing, so it is not the
// overwrite that has to be asked for. Anything else about the entry
// differing — the score, the mode, a grid already there — and it is.
func TestEnterAddsAMissingGridWithoutBeingToldToReplace(t *testing.T) {
	t.Parallel()

	db, actor := applyDB(t)
	ctx := context.Background()
	player := mustPlayer(t, db, actor, "Martin", "martin")

	for _, puzzle := range []int{1500, 1501, 1502} {
		if _, err := Apply(ctx, db, store.SystemActor(), submission("martin", puzzle, 2), false); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	two, three := 2, 3

	outcome, err := Enter(ctx, db, actor, player,
		Submission{PuzzleNo: 1500, Solved: true, Guesses: &two, Grid: "nynnn/ggggg"}, false)
	if err != nil || outcome != store.OutcomeUpdated {
		t.Fatalf("Enter adding a grid = %q, %v; want updated", outcome, err)
	}
	if got, _ := store.ResultFor(ctx, db, 1500, player.ID); got == nil || got.Grid != "nynnn/ggggg" {
		t.Errorf("stored %+v, want the grid added", got)
	}

	var exists *ExistsError
	for name, sub := range map[string]Submission{
		"a different score":       {PuzzleNo: 1501, Solved: true, Guesses: &three, Grid: "nynnn/nnnnn/ggggg"},
		"a different mode":        {PuzzleNo: 1501, Solved: true, Guesses: &two, HardMode: true, Grid: "nynnn/ggggg"},
		"no grid brought":         {PuzzleNo: 1501, Solved: true, Guesses: &two},
		"a grid already in place": {PuzzleNo: 1500, Solved: true, Guesses: &two, Grid: "ygggg/ggggg"},
	} {
		if _, err := Enter(ctx, db, actor, player, sub, false); !errors.As(err, &exists) {
			t.Errorf("%s: Enter = %v, want *ExistsError", name, err)
		}
	}
}

// A player enters for themselves and nobody else, and what an admin
// entered is not theirs to change — not even with consent to replace, and
// not to give it a grid.
func TestEnterAsAPlayerIsForTheirOwnResults(t *testing.T) {
	t.Parallel()

	db, admin := applyDB(t)
	ctx := context.Background()
	martin := mustPlayer(t, db, admin, "Martin", "martin")
	nova := mustPlayer(t, db, admin, "Nova", "nova")

	login, err := store.CreateUser(ctx, db, admin, "player@example.tld", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	martin, err = store.LinkPlayer(ctx, db, admin, martin.ID, &login.ID)
	if err != nil {
		t.Fatalf("LinkPlayer: %v", err)
	}
	self := store.PlayerActor(login.ID)
	three, four := 3, 4

	// Their own, on a day with nothing: filed, and stamped with them.
	if _, err := Enter(ctx, db, self, martin, Submission{PuzzleNo: 1500, Solved: true, Guesses: &four}, false); err != nil {
		t.Fatalf("Enter for themselves: %v", err)
	}
	got, _ := store.ResultFor(ctx, db, 1500, martin.ID)
	if got.EnteredBy == nil || *got.EnteredBy != login.ID {
		t.Errorf("entered_by = %v, want the player's own login", got.EnteredBy)
	}
	// And theirs to change afterwards.
	if _, err := Enter(ctx, db, self, martin, Submission{PuzzleNo: 1500, Solved: true, Guesses: &three}, true); err != nil {
		t.Errorf("replacing their own entry: %v", err)
	}

	// Somebody else's: refused, nothing written.
	if _, err := Enter(ctx, db, self, nova, Submission{PuzzleNo: 1500, Solved: true, Guesses: &four}, false); !errors.Is(err, ErrNotTheirs) {
		t.Errorf("Enter for another player = %v, want ErrNotTheirs", err)
	}
	if _, err := store.ResultFor(ctx, db, 1500, nova.ID); !errors.Is(err, store.ErrResultNotFound) {
		t.Error("an entry for another player was filed")
	}

	// What an admin entered stays as the admin left it.
	if _, err := Enter(ctx, db, admin, martin, Submission{PuzzleNo: 1501, Solved: true, Guesses: &four}, false); err != nil {
		t.Fatalf("the admin's entry: %v", err)
	}
	withGrid := Submission{PuzzleNo: 1501, Solved: true, Guesses: &four, Grid: "nnnnn/nnnnn/nnnnn/ggggg"}
	for name, sub := range map[string]Submission{
		"a new score":   {PuzzleNo: 1501, Solved: true, Guesses: &three},
		"only its grid": withGrid,
	} {
		if _, err := Enter(ctx, db, self, martin, sub, true); !errors.Is(err, ErrNotTheirs) {
			t.Errorf("%s over an admin's entry = %v, want ErrNotTheirs", name, err)
		}
	}
	got, _ = store.ResultFor(ctx, db, 1501, martin.ID)
	if *got.Guesses != 4 || got.Grid != "" {
		t.Errorf("the admin's entry was changed: %+v", got)
	}
}
