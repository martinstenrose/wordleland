package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/martinstenrose/wordleland/internal/store"
	"github.com/martinstenrose/wordleland/internal/wordle"
)

// resultFixture is a board with an admin signed in and one player with no
// results, so every test starts from a day nobody has played.
func resultFixture(t *testing.T) (*Server, store.User, *http.Cookie, store.Player) {
	t.Helper()
	srv := testServer(t)
	seedBoard(t, srv)
	admin, cookie := adminSession(t, srv)
	player, err := store.CreatePlayer(context.Background(), srv.db, store.AdminActor(admin.ID), "Nova", "nova")
	if err != nil {
		t.Fatalf("CreatePlayer: %v", err)
	}
	return srv, admin, cookie, player
}

func dayOf(t *testing.T, puzzle int) time.Time {
	t.Helper()
	date, err := wordle.DateForPuzzle(puzzle)
	if err != nil {
		t.Fatalf("DateForPuzzle: %v", err)
	}
	return date
}

func resultForm(t *testing.T, puzzle int, score string) url.Values {
	t.Helper()
	return url.Values{"date": {dayOf(t, puzzle).Format(time.DateOnly)}, "score": {score}}
}

// The editor carries the form, and posting it files the result as the
// admin's own entry — the stamp that makes it win over the bridge — and
// says what it filed.
func TestAdminAddsAResultForAPlayer(t *testing.T) {
	t.Parallel()

	srv, admin, cookie, player := resultFixture(t)
	puzzle := currentPuzzle() - 3

	page := fetchAs(t, srv, "/admin/players/nova", cookie).Body.String()
	if !strings.Contains(page, `action="/admin/players/nova/results#add-result"`) {
		t.Fatal("the player editor has no form for adding a result")
	}

	form := resultForm(t, puzzle, "4")
	form.Set("hard_mode", "1")
	rec := postAdmin(t, srv, "/admin/players/nova/results", form, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST = %d, want a redirect; body: %s", rec.Code, rec.Body.String())
	}
	want := "/admin/players/nova?notice=resultAdded&puzzle=" + strconv.Itoa(puzzle)
	if got := rec.Header().Get("Location"); got != want {
		t.Fatalf("redirected to %q, want %q", got, want)
	}

	got, err := store.ResultFor(context.Background(), srv.db, puzzle, player.ID)
	if err != nil {
		t.Fatalf("ResultFor: %v", err)
	}
	if !got.Solved || got.Guesses == nil || *got.Guesses != 4 || !got.HardMode {
		t.Errorf("stored %+v, want a 4 in hard mode", got)
	}
	if got.EnteredBy == nil || *got.EnteredBy != admin.ID {
		t.Errorf("entered_by = %v, want the admin who typed it", got.EnteredBy)
	}

	after := fetchAs(t, srv, want, cookie).Body.String()
	said := "Added 4/6* for Nova on " + dayMonthYear(translator{locale: "en", strings: srv.catalogues["en"], fallback: srv.catalogues["en"]}, dayOf(t, puzzle)) + "."
	if !strings.Contains(after, said) {
		t.Errorf("the page after adding does not say %q", said)
	}
}

// X is a result too: a failure, stored without a guess count.
func TestAdminAddsAFailedResult(t *testing.T) {
	t.Parallel()

	srv, _, cookie, player := resultFixture(t)
	puzzle := currentPuzzle()

	rec := postAdmin(t, srv, "/admin/players/nova/results", resultForm(t, puzzle, "x"), cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST = %d, want a redirect", rec.Code)
	}
	got, err := store.ResultFor(context.Background(), srv.db, puzzle, player.ID)
	if err != nil {
		t.Fatalf("ResultFor: %v", err)
	}
	if got.Solved || got.Guesses != nil {
		t.Errorf("stored %+v, want a failure with no guesses", got)
	}
}

// A day that already has a result is not overwritten by a first submit. The
// form comes back saying what is there and offering to replace it; that
// consent is for the one puzzle, so it does not carry to another day.
func TestAdminResultIsNotReplacedWithoutSayingSo(t *testing.T) {
	t.Parallel()

	srv, _, cookie, player := resultFixture(t)
	ctx := context.Background()
	puzzle := currentPuzzle() - 2
	other := currentPuzzle() - 5
	seedResult(t, srv, player.ID, puzzle, 3, false)
	seedResult(t, srv, player.ID, other, 6, false)

	stored := func(puzzle int) int {
		t.Helper()
		got, err := store.ResultFor(ctx, srv.db, puzzle, player.ID)
		if err != nil {
			t.Fatalf("ResultFor: %v", err)
		}
		return *got.Guesses
	}

	rec := postAdmin(t, srv, "/admin/players/nova/results", resultForm(t, puzzle, "5"), cookie)
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST over an existing result = %d, want 409", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Nova already has 3/6 for ") {
		t.Error("the refusal does not say what result is already there")
	}
	if !strings.Contains(body, `name="replace" value="`+strconv.Itoa(puzzle)+`"`) {
		t.Error("the form does not offer to replace the result")
	}
	if !strings.Contains(body, `<option value="5" selected>`) {
		t.Error("the score that was typed is not kept in the form")
	}
	if stored(puzzle) != 3 {
		t.Fatal("a refused entry changed the result")
	}

	// Ticked for one day, then the day changed: still a question.
	form := resultForm(t, other, "5")
	form.Set("replace", strconv.Itoa(puzzle))
	if rec := postAdmin(t, srv, "/admin/players/nova/results", form, cookie); rec.Code != http.StatusConflict {
		t.Fatalf("POST with another day's consent = %d, want 409", rec.Code)
	}
	if stored(other) != 6 {
		t.Fatal("consent given for one day replaced the result of another")
	}

	form = resultForm(t, puzzle, "5")
	form.Set("replace", strconv.Itoa(puzzle))
	rec = postAdmin(t, srv, "/admin/players/nova/results", form, cookie)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "notice=resultReplaced") {
		t.Fatalf("POST with replace = %d to %q, want a redirect saying replaced", rec.Code, rec.Header().Get("Location"))
	}
	if stored(puzzle) != 5 {
		t.Error("the result was not replaced")
	}
}

// What the form cannot mean is refused with nothing written: a day that
// has not come, a day that is not a date, a score that is not one.
func TestAdminResultRefusesWhatCannotBeAResult(t *testing.T) {
	t.Parallel()

	srv, _, cookie, player := resultFixture(t)
	tomorrow := currentPuzzle() + 1

	for name, form := range map[string]url.Values{
		"a day not yet played": resultForm(t, tomorrow, "4"),
		"no day":               {"date": {""}, "score": {"4"}},
		"a day before Wordle":  {"date": {"2020-01-01"}, "score": {"4"}},
		"seven guesses":        resultForm(t, tomorrow-1, "7"),
		"no score":             resultForm(t, tomorrow-1, ""),
	} {
		rec := postAdmin(t, srv, "/admin/players/nova/results", form, cookie)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: POST = %d, want 422", name, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `<p class="note error" role="alert">`) {
			t.Errorf("%s: the form came back without saying why", name)
		}
	}

	var n int
	if err := srv.db.QueryRow(`SELECT COUNT(*) FROM results WHERE player_id = ?`, player.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d results were stored from refused entries", n)
	}
}

// Filing somebody's score is an admin's act. An ordinary login is told
// nothing is there, as with the rest of the admin area.
func TestAddingAResultIsAdminOnly(t *testing.T) {
	t.Parallel()

	srv, admin, _, player := resultFixture(t)
	ctx := context.Background()
	ordinary, err := store.CreateUser(ctx, srv.db, store.AdminActor(admin.ID), "player@example.tld", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	puzzle := currentPuzzle() - 1

	rec := postForm(t, srv, "/admin/players/nova/results", resultForm(t, puzzle, "4"),
		[]*http.Cookie{signIn(t, srv, ordinary.ID)})
	if rec.Code != http.StatusNotFound {
		t.Errorf("POST as an ordinary user = %d, want 404", rec.Code)
	}
	if _, err := store.ResultFor(ctx, srv.db, puzzle, player.ID); !errors.Is(err, store.ErrResultNotFound) {
		t.Errorf("an ordinary user's POST stored a result: %v", err)
	}
}
