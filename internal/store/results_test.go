package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

func resultsFixture(t *testing.T) (*sql.DB, int64, int64, Actor) {
	t.Helper()
	db := migratedDB(t)
	adminID, actor := adminFixture(t, db)
	player, err := CreatePlayer(context.Background(), db, actor, "Martin", "martin")
	if err != nil {
		t.Fatalf("CreatePlayer() failed: %v", err)
	}
	return db, player.ID, adminID, actor
}

func sampleResult(playerID int64, puzzle, guesses int) Result {
	return Result{
		PuzzleNo: puzzle,
		Date:     time.Date(2026, time.August, 23, 0, 0, 0, 0, time.Local),
		PlayerID: playerID,
		Guesses:  ptr(guesses),
		Solved:   true,
	}
}

func TestUpsertResultCreates(t *testing.T) {
	t.Parallel()

	db, playerID, _, _ := resultsFixture(t)
	ctx := context.Background()

	outcome, previous, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 4), nil, nil)
	if err != nil {
		t.Fatalf("UpsertResult(, nil) failed: %v", err)
	}
	if outcome != OutcomeCreated {
		t.Errorf("outcome = %q, want %q", outcome, OutcomeCreated)
	}
	if previous != nil {
		t.Error("previous is set for a new row")
	}
}

// A token write may overwrite another token write: automated corrections of
// automated values are how a repost fixes a typo.
func TestTokenWriteOverwritesTokenWrite(t *testing.T) {
	t.Parallel()

	db, playerID, _, _ := resultsFixture(t)
	ctx := context.Background()

	if _, _, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 5), nil, nil); err != nil {
		t.Fatalf("first write failed: %v", err)
	}
	outcome, previous, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 3), nil, nil)
	if err != nil {
		t.Fatalf("second write failed: %v", err)
	}
	if outcome != OutcomeUpdated {
		t.Errorf("outcome = %q, want %q", outcome, OutcomeUpdated)
	}
	if previous == nil || *previous.Guesses != 5 {
		t.Errorf("previous = %+v, want the earlier value", previous)
	}

	stored, err := ResultFor(ctx, db, 1890, playerID)
	if err != nil {
		t.Fatalf("ResultFor() failed: %v", err)
	}
	if *stored.Guesses != 3 {
		t.Errorf("guesses = %d, want 3", *stored.Guesses)
	}
}

// The rule exists to protect: a human's value always wins, because
// replaying old Signal history would otherwise silently revert every
// correction ever made.
func TestTokenWriteCannotOverwriteHumanEntry(t *testing.T) {
	t.Parallel()

	db, playerID, adminID, _ := resultsFixture(t)
	ctx := context.Background()

	if _, _, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 3), &adminID, nil); err != nil {
		t.Fatalf("human write failed: %v", err)
	}

	outcome, previous, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 6), nil, nil)
	if err != nil {
		t.Fatalf("token write failed: %v", err)
	}
	if outcome != OutcomeIgnored {
		t.Fatalf("outcome = %q, want %q", outcome, OutcomeIgnored)
	}
	if previous == nil {
		t.Fatal("previous is nil for a refused write")
	}

	// The stored row is untouched, including its attribution.
	stored, err := ResultFor(ctx, db, 1890, playerID)
	if err != nil {
		t.Fatalf("ResultFor() failed: %v", err)
	}
	if *stored.Guesses != 3 {
		t.Errorf("guesses = %d, want the human value 3", *stored.Guesses)
	}
	if stored.EnteredBy == nil || *stored.EnteredBy != adminID {
		t.Errorf("entered_by = %v, want %d", stored.EnteredBy, adminID)
	}
}

// A human write is never refused, whatever is already there.
func TestHumanWriteOverwritesAnything(t *testing.T) {
	t.Parallel()

	db, playerID, adminID, _ := resultsFixture(t)
	ctx := context.Background()

	for _, existing := range []*int64{nil, &adminID} {
		if _, _, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 5), existing, nil); err != nil {
			t.Fatalf("seed write failed: %v", err)
		}
		outcome, _, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 2), &adminID, nil)
		if err != nil {
			t.Fatalf("human write failed: %v", err)
		}
		if outcome != OutcomeUpdated {
			t.Errorf("outcome = %q, want %q", outcome, OutcomeUpdated)
		}
	}
}

func TestUpsertResultStoresFailure(t *testing.T) {
	t.Parallel()

	db, playerID, _, _ := resultsFixture(t)
	ctx := context.Background()

	failed := sampleResult(playerID, 1890, 0)
	failed.Solved = false
	failed.Guesses = nil

	if _, _, err := UpsertResult(ctx, db, failed, nil, nil); err != nil {
		t.Fatalf("UpsertResult(, nil) failed: %v", err)
	}
	stored, err := ResultFor(ctx, db, 1890, playerID)
	if err != nil {
		t.Fatalf("ResultFor() failed: %v", err)
	}
	if stored.Solved || stored.Guesses != nil {
		t.Errorf("stored = %+v, want a failure with no guess count", stored)
	}
}

func TestUpsertResultCarriesHardMode(t *testing.T) {
	t.Parallel()

	db, playerID, _, _ := resultsFixture(t)
	ctx := context.Background()

	hard := sampleResult(playerID, 1890, 4)
	hard.HardMode = true
	if _, _, err := UpsertResult(ctx, db, hard, nil, nil); err != nil {
		t.Fatalf("UpsertResult(, nil) failed: %v", err)
	}

	stored, err := ResultFor(ctx, db, 1890, playerID)
	if err != nil {
		t.Fatalf("ResultFor() failed: %v", err)
	}
	if !stored.HardMode {
		t.Error("hard_mode was not stored")
	}
}

// A missed day is the absence of a row, so unsetting deletes rather than
// blanking. The CLI notes the consequence, which the next test pins.
func TestDeleteResult(t *testing.T) {
	t.Parallel()

	db, playerID, adminID, actor := resultsFixture(t)
	ctx := context.Background()

	if _, _, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 4), &adminID, nil); err != nil {
		t.Fatalf("seed failed: %v", err)
	}
	if err := DeleteResult(ctx, db, actor, playerID, 1890); err != nil {
		t.Fatalf("DeleteResult() failed: %v", err)
	}
	if _, err := ResultFor(ctx, db, 1890, playerID); !errors.Is(err, ErrResultNotFound) {
		t.Errorf("error = %v, want ErrResultNotFound", err)
	}

	// The row is gone, so the activity entry is the only record of what it held.
	var detail string
	if err := db.QueryRow(`SELECT detail FROM activity_log WHERE action = ?`, ActionResultDeleted).Scan(&detail); err != nil {
		t.Fatalf("read activity detail: %v", err)
	}
	if detail == "" {
		t.Error("the deletion was logged without the value it removed")
	}
}

// Deleting frees the slot: entered_by no longer protects it, so a later token
// write is accepted. Stated and worth pinning, since it is the one way
// a human's value stops winning.
func TestDeleteResultFreesThePrecedenceLock(t *testing.T) {
	t.Parallel()

	db, playerID, adminID, actor := resultsFixture(t)
	ctx := context.Background()

	if _, _, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 3), &adminID, nil); err != nil {
		t.Fatalf("human write failed: %v", err)
	}
	if outcome, _, _ := UpsertResult(ctx, db, sampleResult(playerID, 1890, 6), nil, nil); outcome != OutcomeIgnored {
		t.Fatalf("outcome = %q before deletion, want %q", outcome, OutcomeIgnored)
	}

	if err := DeleteResult(ctx, db, actor, playerID, 1890); err != nil {
		t.Fatalf("DeleteResult() failed: %v", err)
	}

	outcome, _, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 6), nil, nil)
	if err != nil {
		t.Fatalf("token write failed: %v", err)
	}
	if outcome != OutcomeCreated {
		t.Errorf("outcome = %q after deletion, want %q", outcome, OutcomeCreated)
	}
}

func TestDeleteResultNotFound(t *testing.T) {
	t.Parallel()

	db, playerID, _, actor := resultsFixture(t)

	if err := DeleteResult(context.Background(), db, actor, playerID, 1890); !errors.Is(err, ErrResultNotFound) {
		t.Errorf("error = %v, want ErrResultNotFound", err)
	}
}

// posted_at is the first known posting and never moves: a re-post carries
// its own, later time and the row keeps the one it had.
func TestPostedAtIsKeptFromTheFirstPosting(t *testing.T) {
	t.Parallel()

	db, playerID, _, _ := resultsFixture(t)
	ctx := context.Background()

	first := time.Date(2026, time.August, 23, 6, 12, 0, 0, time.Local)
	r := sampleResult(playerID, 1890, 5)
	r.PostedAt = &first
	if _, _, err := UpsertResult(ctx, db, r, nil, nil); err != nil {
		t.Fatalf("first write failed: %v", err)
	}

	later := first.Add(3 * time.Hour)
	r = sampleResult(playerID, 1890, 3)
	r.PostedAt = &later
	if _, _, err := UpsertResult(ctx, db, r, nil, nil); err != nil {
		t.Fatalf("second write failed: %v", err)
	}

	stored, err := ResultFor(ctx, db, 1890, playerID)
	if err != nil {
		t.Fatalf("ResultFor: %v", err)
	}
	if stored.PostedAt == nil || !stored.PostedAt.Equal(first) {
		t.Errorf("posted_at = %v, want the first posting %v", stored.PostedAt, first)
	}
	if *stored.Guesses != 3 {
		t.Errorf("guesses = %d, want the re-post's 3", *stored.Guesses)
	}
}

// A row first written without a posting time — by a script or the CLI — and
// then posted in the group did get posted, so the gap is filled.
func TestPostedAtFillsARowThatHadNone(t *testing.T) {
	t.Parallel()

	db, playerID, _, _ := resultsFixture(t)
	ctx := context.Background()

	if _, _, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 5), nil, nil); err != nil {
		t.Fatalf("first write failed: %v", err)
	}
	stored, err := ResultFor(ctx, db, 1890, playerID)
	if err != nil {
		t.Fatalf("ResultFor: %v", err)
	}
	if stored.PostedAt != nil {
		t.Fatalf("posted_at = %v after a write without one, want nil", stored.PostedAt)
	}

	posted := time.Date(2026, time.August, 23, 9, 30, 0, 0, time.Local)
	r := sampleResult(playerID, 1890, 5)
	r.PostedAt = &posted
	if _, _, err := UpsertResult(ctx, db, r, nil, nil); err != nil {
		t.Fatalf("second write failed: %v", err)
	}
	stored, err = ResultFor(ctx, db, 1890, playerID)
	if err != nil {
		t.Fatalf("ResultFor: %v", err)
	}
	if stored.PostedAt == nil || !stored.PostedAt.Equal(posted) {
		t.Errorf("posted_at = %v, want %v", stored.PostedAt, posted)
	}
}

// A grid is replaced by a newer one, kept when a later write brings none but
// leaves the score as it was, and dropped when the score changes without one:
// the squares drawn for a 4 must not sit beside the 3 a correction made of it.
func TestAGridIsKeptOnlyWhileItsScoreStands(t *testing.T) {
	t.Parallel()

	db, playerID, adminID, _ := resultsFixture(t)
	ctx := context.Background()
	grid := func() string {
		t.Helper()
		stored, err := ResultFor(ctx, db, 1890, playerID)
		if err != nil {
			t.Fatalf("ResultFor: %v", err)
		}
		return stored.Grid
	}

	r := sampleResult(playerID, 1890, 2)
	r.Grid = "nynnn/ggggg"
	if _, _, err := UpsertResult(ctx, db, r, nil, nil); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if got := grid(); got != "nynnn/ggggg" {
		t.Fatalf("grid = %q after a write with one", got)
	}

	// The same score again, with no grid: a re-post through the API.
	if _, _, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 2), nil, nil); err != nil {
		t.Fatalf("re-post: %v", err)
	}
	if got := grid(); got != "nynnn/ggggg" {
		t.Errorf("grid = %q after the same score without one, want it kept", got)
	}

	// A newer grid replaces it.
	r.Grid = "nnynn/ggggg"
	if _, _, err := UpsertResult(ctx, db, r, nil, nil); err != nil {
		t.Fatalf("new grid: %v", err)
	}
	if got := grid(); got != "nnynn/ggggg" {
		t.Errorf("grid = %q, want the newer one", got)
	}

	// A correction by hand to another score drops it.
	if _, _, err := UpsertResult(ctx, db, sampleResult(playerID, 1890, 3), &adminID, nil); err != nil {
		t.Fatalf("correction: %v", err)
	}
	if got := grid(); got != "" {
		t.Errorf("grid = %q after the score changed, want none", got)
	}
}

// write files a result the way every path does: the row and its log entry.
func write(t *testing.T, db *sql.DB, actor Actor, r Result, enteredBy *int64) {
	t.Helper()
	ctx := context.Background()
	outcome, previous, err := UpsertResult(ctx, db, r, enteredBy, nil)
	if err != nil {
		t.Fatalf("UpsertResult: %v", err)
	}
	action := ActionResultCreated
	if outcome == OutcomeUpdated {
		action = ActionResultUpdated
	}
	if err := LogResultActivity(ctx, db, actor, action, r.PlayerID, r, previous); err != nil {
		t.Fatalf("LogResultActivity: %v", err)
	}
}

// A result is edited when a person replaced its score or its mode. A
// repost through the bridge is not a person, a grid given to a result
// that lacked one changes nothing anybody was told, and a result removed
// and filed again starts clean.
func TestEditedResultsAreThoseAPersonChanged(t *testing.T) {
	t.Parallel()

	db, playerID, adminID, admin := resultsFixture(t)
	ctx := context.Background()
	const puzzle = 1890

	edited := func() bool {
		t.Helper()
		got, err := EditedResults(ctx, db, puzzle)
		if err != nil {
			t.Fatalf("EditedResults: %v", err)
		}
		return got[playerID]
	}

	write(t, db, SystemActor(), sampleResult(playerID, puzzle, 5), nil)
	if edited() {
		t.Error("a result just filed is edited")
	}
	write(t, db, SystemActor(), sampleResult(playerID, puzzle, 4), nil)
	if edited() {
		t.Error("a repost through the bridge counts as a person's edit")
	}

	withGrid := sampleResult(playerID, puzzle, 4)
	withGrid.Grid = "nnnnn/nnnnn/nnnnn/ggggg"
	write(t, db, admin, withGrid, &adminID)
	if edited() {
		t.Error("giving a result its grid counts as an edit")
	}

	write(t, db, admin, sampleResult(playerID, puzzle, 3), &adminID)
	if !edited() {
		t.Fatal("an admin's correction of the score is not an edit")
	}
	// A different puzzle's changes are not this one's.
	if got, _ := EditedResults(ctx, db, puzzle+1); got[playerID] {
		t.Error("an edit shows on a puzzle it was not made to")
	}

	if err := DeleteResult(ctx, db, admin, playerID, puzzle); err != nil {
		t.Fatalf("DeleteResult: %v", err)
	}
	write(t, db, SystemActor(), sampleResult(playerID, puzzle, 4), nil)
	if edited() {
		t.Error("a result removed and filed again is still marked as edited")
	}

	hard := sampleResult(playerID, puzzle, 4)
	hard.HardMode = true
	write(t, db, admin, hard, &adminID)
	if !edited() {
		t.Error("an admin's correction of the mode is not an edit")
	}
}

// ResultsForPuzzle is the day in full: who entered each row included.
func TestResultsForPuzzleCarriesWhoEnteredEach(t *testing.T) {
	t.Parallel()

	db, playerID, adminID, admin := resultsFixture(t)
	ctx := context.Background()
	other, err := CreatePlayer(ctx, db, admin, "Nova", "nova")
	if err != nil {
		t.Fatalf("CreatePlayer: %v", err)
	}

	write(t, db, SystemActor(), sampleResult(playerID, 1890, 5), nil)
	write(t, db, admin, sampleResult(other.ID, 1890, 3), &adminID)
	write(t, db, SystemActor(), sampleResult(other.ID, 1891, 2), nil)

	got, err := ResultsForPuzzle(ctx, db, 1890)
	if err != nil {
		t.Fatalf("ResultsForPuzzle: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("read %d results, want the two filed for the puzzle", len(got))
	}
	if got[playerID].EnteredBy != nil {
		t.Error("an automated result is said to have been entered by somebody")
	}
	if by := got[other.ID].EnteredBy; by == nil || *by != adminID {
		t.Errorf("entered_by = %v, want the admin", by)
	}
}
