package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/martinstenrose/wordleland/internal/store"
)

// dayFixture is a board with an admin signed in and Nova, a player with no
// results at all, so there is always a row with nothing in it.
func dayFixture(t *testing.T) (*Server, store.User, *http.Cookie, store.Player) {
	t.Helper()
	srv := testServer(t)
	seedBoard(t, srv)
	admin, cookie := adminSession(t, srv)
	nova, err := store.CreatePlayer(context.Background(), srv.db, store.AdminActor(admin.ID), "Nova", "nova")
	if err != nil {
		t.Fatalf("CreatePlayer: %v", err)
	}
	return srv, admin, cookie, nova
}

// postDay posts a result form, carrying the CSRF token the day's own page
// issued.
func postDay(t *testing.T, srv *Server, path string, form url.Values, session *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()

	day := path[:strings.Index(path[len("/puzzle/"):], "/")+len("/puzzle/")]
	get := fetchAs(t, srv, day, session)
	if get.Code != http.StatusOK {
		t.Fatalf("GET %s = %d", day, get.Code)
	}
	var cookies []*http.Cookie
	for _, c := range get.Result().Cookies() {
		if c.Name == csrfCookieName {
			form.Set(csrfFieldName, c.Value)
			cookies = append(cookies, c)
		}
	}
	if len(cookies) == 0 {
		t.Fatalf("GET %s issued no CSRF cookie", day)
	}
	return postForm(t, srv, path, form, append(cookies, session))
}

// shareText is a share as Wordle writes it: the header, then the squares.
func shareText(puzzle int, score string, rows ...string) string {
	return fmt.Sprintf("Wordle %d %s\n\n%s", puzzle, score, strings.Join(rows, "\n"))
}

const (
	rowMiss = "⬜🟨⬜⬜🟨"
	rowNear = "🟩🟩⬜🟨⬜"
	rowWin  = "🟩🟩🟩🟩🟩"
)

func dayPath(n int, rest string) string { return "/puzzle/" + strconv.Itoa(n) + rest }

func storedResult(t *testing.T, srv *Server, puzzle int, playerID int64) *store.Result {
	t.Helper()
	got, err := store.ResultFor(context.Background(), srv.db, puzzle, playerID)
	if errors.Is(err, store.ErrResultNotFound) {
		return nil
	}
	if err != nil {
		t.Fatalf("ResultFor: %v", err)
	}
	return got
}

func playerBySlug(t *testing.T, srv *Server, slug string) store.Player {
	t.Helper()
	p, err := store.PlayerBySlug(context.Background(), srv.db, slug)
	if err != nil {
		t.Fatalf("PlayerBySlug(%s): %v", slug, err)
	}
	return p
}

// The edit mode is the Puzzle page with a query string, for an admin: a
// button into it on the plain page, and in it everyone in the group, with
// or without a result, and what can be done about each.
func TestEditModeListsEveryoneForAnAdmin(t *testing.T) {
	t.Parallel()

	srv, _, cookie, _ := dayFixture(t)
	n := currentPuzzle() - 2

	plain := fetchAs(t, srv, dayPath(n, ""), cookie).Body.String()
	if !strings.Contains(plain, `href="`+dayPath(n, "?edit")+`"`) {
		t.Fatal("an admin has no way into the edit mode from the day's page")
	}
	if strings.Contains(plain, `class="day-rows"`) {
		t.Error("the plain page is drawn in edit mode")
	}

	body := fetchAs(t, srv, dayPath(n, "?edit"), cookie).Body.String()
	if !strings.Contains(body, `class="day-rows"`) {
		t.Fatal("?edit did not open the edit mode")
	}
	for _, want := range []string{
		// Somebody with a result: correct it, remove it, or give it a grid.
		`href="` + dayPath(n, "?edit=harda") + `#row-harda"`,
		`href="` + dayPath(n, "?edit=harda&amp;confirm=remove") + `#row-harda"`,
		`href="` + dayPath(n, "?edit=harda&amp;add=grid") + `#row-harda"`,
		// Somebody without: add one. That goes for a player who has been
		// away too, whom nobody was waiting for.
		`href="` + dayPath(n, "?edit=nova") + `#row-nova"`,
		`href="` + dayPath(n, "?edit=lapsed") + `#row-lapsed"`,
		// And the way out.
		`href="` + dayPath(n, "") + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the edit mode has no %s", want)
		}
	}
	if !strings.Contains(body, "No result") {
		t.Error("a player with nothing that day is not listed as such")
	}
}

// Nobody but an admin has the mode: not the button, not the list, not the
// two posts behind it.
func TestEditModeIsOnlyAnAdmins(t *testing.T) {
	t.Parallel()

	srv, admin, _, nova := dayFixture(t)
	n := currentPuzzle() - 2
	member, err := store.CreateUser(context.Background(), srv.db, store.AdminActor(admin.ID), "member@example.tld", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	cookie := signIn(t, srv, member.ID)

	for _, path := range []string{dayPath(n, ""), dayPath(n, "?edit"), dayPath(n, "?edit=nova")} {
		body := fetchAs(t, srv, path, cookie).Body.String()
		if strings.Contains(body, `class="day-rows"`) || strings.Contains(body, "Edit day") {
			t.Errorf("%s offers the edit mode to somebody who is not an admin", path)
		}
	}

	form := url.Values{"way": {wayHand}, "score": {"3"}}
	if rec := postDay(t, srv, dayPath(n, "/nova"), form, cookie); rec.Code != http.StatusNotFound {
		t.Errorf("a member's POST = %d, want 404", rec.Code)
	}
	if rec := postDay(t, srv, dayPath(n, "/harda/remove"), url.Values{}, cookie); rec.Code != http.StatusNotFound {
		t.Errorf("a member's removal = %d, want 404", rec.Code)
	}
	if storedResult(t, srv, n, nova.ID) != nil {
		t.Error("a member's POST filed a result")
	}
	if storedResult(t, srv, n, playerBySlug(t, srv, "harda").ID) == nil {
		t.Error("a member's POST removed a result")
	}

	// And the share link, which has no session at all, shows the day and
	// nothing to press.
	slug, _, _ := store.EnsureShareSlug(context.Background(), srv.db)
	shared := fetchAs(t, srv, "/share/"+slug+dayPath(n, "?edit"), nil).Body.String()
	if strings.Contains(shared, `class="day-rows"`) || strings.Contains(shared, "Edit day") {
		t.Error("the share link offers the edit mode")
	}
}

// A good share is saved in one step: the day, the score, the mode and the
// grid all read from it, the row stamped with the admin so the bridge
// cannot overwrite it, and the page that comes back saying what was filed.
func TestAdminAddsAResultByPastingAShare(t *testing.T) {
	t.Parallel()

	srv, admin, cookie, nova := dayFixture(t)
	n := currentPuzzle() - 2

	if _, err := store.CreatePlayer(context.Background(), srv.db, store.AdminActor(admin.ID), "Olle", "olle"); err != nil {
		t.Fatalf("CreatePlayer: %v", err)
	}

	form := url.Values{"way": {wayPaste}, "share": {shareText(n, "3/6*", rowMiss, rowNear, rowWin)}}
	rec := postDay(t, srv, dayPath(n, "/nova"), form, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST = %d, want a redirect; body: %s", rec.Code, rec.Body.String())
	}
	// Olle is the next row somebody was expected in, and opens by itself.
	// Lapsed has nothing either, but has been away for months.
	want := dayPath(n, "?edit=olle&notice=added&who=nova")
	if got := rec.Header().Get("Location"); got != want {
		t.Fatalf("redirected to %q, want %q", got, want)
	}

	got := storedResult(t, srv, n, nova.ID)
	if got == nil {
		t.Fatal("nothing was filed")
	}
	if !got.Solved || got.Guesses == nil || *got.Guesses != 3 || !got.HardMode {
		t.Errorf("stored %+v, want a 3 in hard mode", got)
	}
	if got.Grid != "nynny/ggnyn/ggggg" {
		t.Errorf("stored grid %q, want the three rows pasted", got.Grid)
	}
	if got.EnteredBy == nil || *got.EnteredBy != admin.ID {
		t.Errorf("entered_by = %v, want the admin who pasted it", got.EnteredBy)
	}

	body := fetchAs(t, srv, want, cookie).Body.String()
	if !strings.Contains(body, "Added 3/6* for Nova") || !strings.Contains(body, "Olle is next.") {
		t.Error("the page that comes back does not say what was filed and whose row is next")
	}
	if !strings.Contains(body, `class="day-row lit" id="row-nova"`) {
		t.Error("the row just filed is not marked")
	}
	if !strings.Contains(body, `action="`+dayPath(n, "/olle")+`"`) {
		t.Error("the next empty row did not open")
	}
}

// By hand it is a score and a mode and nothing else: the day is the page
// and the player is the row.
func TestAdminAddsAResultByHand(t *testing.T) {
	t.Parallel()

	srv, admin, cookie, nova := dayFixture(t)
	n := currentPuzzle() - 2

	page := fetchAs(t, srv, dayPath(n, "?edit=nova&by=hand"), cookie).Body.String()
	if !strings.Contains(page, `name="score" value="X"`) || strings.Contains(page, `name="share"`) {
		t.Fatal("the by-hand form is not a score and nothing else")
	}

	form := url.Values{"way": {wayHand}, "score": {"X"}, "hard": {"1"}}
	if rec := postDay(t, srv, dayPath(n, "/nova"), form, cookie); rec.Code != http.StatusSeeOther {
		t.Fatalf("POST = %d, want a redirect; body: %s", rec.Code, rec.Body.String())
	}
	got := storedResult(t, srv, n, nova.ID)
	if got == nil {
		t.Fatal("nothing was filed")
	}
	if got.Solved || got.Guesses != nil || !got.HardMode || got.Grid != "" {
		t.Errorf("stored %+v, want a miss in hard mode with no grid", got)
	}
	if got.EnteredBy == nil || *got.EnteredBy != admin.ID {
		t.Errorf("entered_by = %v, want the admin", got.EnteredBy)
	}
}

// A share that cannot be filed comes back in the box it was pasted into,
// with the reason, and files nothing.
func TestAShareThatCannotBeFiledIsKeptAndExplained(t *testing.T) {
	t.Parallel()

	srv, _, cookie, nova := dayFixture(t)
	n := currentPuzzle() - 2

	for name, tc := range map[string]struct{ share, why string }{
		"not a share":                {"three today, pleased with that", "That is not a Wordle share."},
		"a grid of the wrong length": {shareText(n, "5/6", rowMiss, rowNear, rowWin), "The grid does not match the score."},
		"a day that has not come":    {shareText(currentPuzzle()+1, "3/6", rowMiss, rowNear, rowWin), "That day has not come yet."},
	} {
		form := url.Values{"way": {wayPaste}, "share": {tc.share}}
		rec := postDay(t, srv, dayPath(n, "/nova"), form, cookie)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: POST = %d, want 422", name, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, tc.why) {
			t.Errorf("%s: the page does not say %q", name, tc.why)
		}
		if !strings.Contains(body, strings.SplitN(tc.share, "\n", 2)[0]) {
			t.Errorf("%s: what was pasted did not come back", name)
		}
	}
	if storedResult(t, srv, n, nova.ID) != nil || storedResult(t, srv, currentPuzzle(), nova.ID) != nil {
		t.Error("a refused share filed a result")
	}

	// By hand, with no score picked.
	rec := postDay(t, srv, dayPath(n, "/nova"), url.Values{"way": {wayHand}}, cookie)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Pick a score.") {
		t.Errorf("no score: POST = %d, want 422 and the reason", rec.Code)
	}
}

// A form without the page's token files nothing, and the text comes back.
func TestAResultFormNeedsItsToken(t *testing.T) {
	t.Parallel()

	srv, _, cookie, nova := dayFixture(t)
	n := currentPuzzle() - 2

	form := url.Values{"way": {wayPaste}, "share": {shareText(n, "3/6", rowMiss, rowNear, rowWin)}}
	rec := postForm(t, srv, dayPath(n, "/nova"), form, []*http.Cookie{cookie})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "The form expired.") {
		t.Errorf("POST without a token = %d, want 422 saying the form expired", rec.Code)
	}
	if storedResult(t, srv, n, nova.ID) != nil {
		t.Error("a form without a token filed a result")
	}

	harda := playerBySlug(t, srv, "harda")
	if rec := postForm(t, srv, dayPath(n, "/harda/remove"), url.Values{}, []*http.Cookie{cookie}); rec.Code != http.StatusSeeOther {
		t.Errorf("removal without a token = %d, want a redirect back to the question", rec.Code)
	}
	if storedResult(t, srv, n, harda.ID) == nil {
		t.Error("a removal without a token removed the result")
	}
}

// The one good share that is not saved at once: it was pasted on one day's
// page and is for another. It is shown as read and filed only by sending
// it to the day it names.
func TestAShareForAnotherDayAsksFirst(t *testing.T) {
	t.Parallel()

	srv, _, cookie, nova := dayFixture(t)
	n := currentPuzzle() - 2
	other := n - 1

	share := shareText(other, "2/6", rowNear, rowWin)
	rec := postDay(t, srv, dayPath(n, "/nova"), url.Values{"way": {wayPaste}, "share": {share}}, cookie)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("POST = %d, want 422", rec.Code)
	}
	if storedResult(t, srv, n, nova.ID) != nil || storedResult(t, srv, other, nova.ID) != nil {
		t.Fatal("a share for another day was filed without asking")
	}
	body := rec.Body.String()
	if !strings.Contains(body, "not the day you are on") {
		t.Error("the page does not say the share is for another day")
	}
	if !strings.Contains(body, `action="`+dayPath(other, "/nova")+`"`) {
		t.Fatal("the question does not send the share to the day it names")
	}

	rec = postDay(t, srv, dayPath(other, "/nova"), url.Values{"way": {wayPaste}, "share": {share}}, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST to the share's own day = %d, want a redirect", rec.Code)
	}
	if got := storedResult(t, srv, other, nova.ID); got == nil || got.Guesses == nil || *got.Guesses != 2 {
		t.Errorf("stored %+v on the share's day, want a 2", got)
	}
	if storedResult(t, srv, n, nova.ID) != nil {
		t.Error("the day the share was pasted on got a result too")
	}
}

// Correcting is two steps. The first shows what is there beside what
// would replace it and writes nothing; the second replaces, and only for
// the puzzle the question was put about.
func TestCorrectingAsksBeforeReplacing(t *testing.T) {
	t.Parallel()

	srv, admin, cookie, _ := dayFixture(t)
	n := currentPuzzle() - 2
	harda := playerBySlug(t, srv, "harda")

	page := fetchAs(t, srv, dayPath(n, "?edit=harda"), cookie).Body.String()
	if !strings.Contains(page, `name="score" value="3" checked`) || !strings.Contains(page, `name="hard" value="1" checked`) {
		t.Error("the row does not open on what is there, filled in")
	}

	form := url.Values{"way": {wayHand}, "score": {"4"}, "hard": {"1"}}
	rec := postDay(t, srv, dayPath(n, "/harda"), form, cookie)
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST = %d, want 409", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Harda already has a result for this day.", "Replace with 4/6*", "Keep 3/6*",
		`name="replace" value="` + strconv.Itoa(n) + `"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the question has no %q", want)
		}
	}
	if got := storedResult(t, srv, n, harda.ID); *got.Guesses != 3 || got.EnteredBy != nil {
		t.Fatalf("the first step changed the result: %+v", got)
	}

	// Consent for another puzzle is not consent for this one.
	form.Set("replace", strconv.Itoa(n-1))
	if rec := postDay(t, srv, dayPath(n, "/harda"), form, cookie); rec.Code != http.StatusConflict {
		t.Errorf("POST with another day's consent = %d, want 409", rec.Code)
	}
	if got := storedResult(t, srv, n, harda.ID); *got.Guesses != 3 {
		t.Fatal("another day's consent replaced the result")
	}

	form.Set("replace", strconv.Itoa(n))
	rec = postDay(t, srv, dayPath(n, "/harda"), form, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST with consent = %d, want a redirect", rec.Code)
	}
	if got, want := rec.Header().Get("Location"), dayPath(n, "?edit&notice=replaced&who=harda"); got != want {
		t.Errorf("redirected to %q, want %q", got, want)
	}
	got := storedResult(t, srv, n, harda.ID)
	if *got.Guesses != 4 || got.EnteredBy == nil || *got.EnteredBy != admin.ID {
		t.Errorf("stored %+v, want a 4 entered by the admin", got)
	}

	// Everyone is shown that the score was changed by hand.
	for _, path := range []string{dayPath(n, ""), dayPath(n, "?edit")} {
		if !strings.Contains(fetchAs(t, srv, path, cookie).Body.String(), "· edited") {
			t.Errorf("%s does not mark the corrected result as edited", path)
		}
	}
}

// Sending back the score that is already there is not a correction.
func TestTheSameScoreIsNothingToReplace(t *testing.T) {
	t.Parallel()

	srv, _, cookie, _ := dayFixture(t)
	n := currentPuzzle() - 2

	form := url.Values{"way": {wayHand}, "score": {"3"}, "hard": {"1"}}
	rec := postDay(t, srv, dayPath(n, "/harda"), form, cookie)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "That is the result already there.") {
		t.Errorf("POST = %d, want 422 and the reason", rec.Code)
	}
	if got := storedResult(t, srv, n, playerBySlug(t, srv, "harda").ID); got.EnteredBy != nil {
		t.Error("an unchanged score was filed as a hand entry all the same")
	}
}

// A result with no grid can be given one by pasting its share. Nothing is
// replaced, so nothing is asked, and it is not an edit; a share that says
// another score is a replacement and is asked about.
func TestAddingAMissingGridAsksNothing(t *testing.T) {
	t.Parallel()

	srv, _, cookie, _ := dayFixture(t)
	n := currentPuzzle() - 2
	harda := playerBySlug(t, srv, "harda")

	page := fetchAs(t, srv, dayPath(n, "?edit=harda&add=grid"), cookie).Body.String()
	if !strings.Contains(page, `name="share"`) || strings.Contains(page, `class="entry-ways"`) {
		t.Error("the grid form is not the share box alone")
	}
	if !strings.Contains(page, "The score stays 3/6*.") {
		t.Error("the grid form does not say the score stays")
	}

	other := url.Values{"way": {wayPaste}, "add": {"grid"}, "share": {shareText(n, "2/6*", rowNear, rowWin)}}
	if rec := postDay(t, srv, dayPath(n, "/harda"), other, cookie); rec.Code != http.StatusConflict {
		t.Errorf("a share with another score = %d, want 409", rec.Code)
	}
	if got := storedResult(t, srv, n, harda.ID); got.Grid != "" || *got.Guesses != 3 {
		t.Fatalf("a share with another score was filed without asking: %+v", got)
	}

	same := url.Values{"way": {wayPaste}, "add": {"grid"}, "share": {shareText(n, "3/6*", rowMiss, rowNear, rowWin)}}
	rec := postDay(t, srv, dayPath(n, "/harda"), same, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST = %d, want a redirect; body: %s", rec.Code, rec.Body.String())
	}
	if got, want := rec.Header().Get("Location"), dayPath(n, "?edit&notice=grid&who=harda"); got != want {
		t.Errorf("redirected to %q, want %q", got, want)
	}
	if got := storedResult(t, srv, n, harda.ID); got.Grid != "nynny/ggnyn/ggggg" {
		t.Errorf("stored grid %q, want the one pasted", got.Grid)
	}
	if strings.Contains(fetchAs(t, srv, dayPath(n, ""), cookie).Body.String(), "· edited") {
		t.Error("a result that was only given its grid is marked as edited")
	}
}

// Removing asks first, under the row it is about, then deletes: the
// player is back to not having played, and the log keeps what was there.
func TestAdminRemovesAResult(t *testing.T) {
	t.Parallel()

	srv, _, cookie, _ := dayFixture(t)
	n := currentPuzzle() - 2
	harda := playerBySlug(t, srv, "harda")

	ask := fetchAs(t, srv, dayPath(n, "?edit=harda&confirm=remove"), cookie).Body.String()
	if !strings.Contains(ask, "Remove 3/6* for Harda") || !strings.Contains(ask, `action="`+dayPath(n, "/harda/remove")+`"`) {
		t.Fatal("the removal is not asked about under the row")
	}
	if storedResult(t, srv, n, harda.ID) == nil {
		t.Fatal("asking removed the result")
	}

	rec := postDay(t, srv, dayPath(n, "/harda/remove"), url.Values{}, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST = %d, want a redirect", rec.Code)
	}
	want := dayPath(n, "?edit&notice=removed&who=harda")
	if got := rec.Header().Get("Location"); got != want {
		t.Errorf("redirected to %q, want %q", got, want)
	}
	if storedResult(t, srv, n, harda.ID) != nil {
		t.Fatal("the result is still there")
	}

	var logged int
	if err := srv.db.QueryRow(`SELECT COUNT(*) FROM activity_log WHERE action = ? AND subject_id = ?`,
		store.ActionResultDeleted, harda.ID).Scan(&logged); err != nil || logged != 1 {
		t.Errorf("the removal was logged %d times (err %v), want once", logged, err)
	}

	body := fetchAs(t, srv, want, cookie).Body.String()
	if !strings.Contains(body, "Removed the result for Harda") {
		t.Error("the page that comes back does not say what was removed")
	}
	if !strings.Contains(body, `href="`+dayPath(n, "?edit=harda")+`#row-harda"`) {
		t.Error("the row is not back to offering Add")
	}

	// Removed twice — another tab — is the day as it is, not an error.
	if rec := postDay(t, srv, dayPath(n, "/harda/remove"), url.Values{}, cookie); rec.Code != http.StatusSeeOther {
		t.Errorf("a second removal = %d, want a redirect", rec.Code)
	}
}

// After an entry the page offers the other days the same player is
// missing, since an outage rarely costs one day.
func TestTheOtherMissingDaysAreOffered(t *testing.T) {
	t.Parallel()

	srv, _, cookie, _ := dayFixture(t)
	n := currentPuzzle() - 2
	thin := playerBySlug(t, srv, "thin")
	// Thin has played the last four days; take two of them away.
	for _, gap := range []int{n, n + 1} {
		if err := store.DeleteResult(context.Background(), srv.db, store.SystemActor(), thin.ID, gap); err != nil {
			t.Fatalf("DeleteResult: %v", err)
		}
	}

	form := url.Values{"way": {wayHand}, "score": {"4"}}
	rec := postDay(t, srv, dayPath(n, "/thin"), form, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST = %d, want a redirect", rec.Code)
	}
	body := fetchAs(t, srv, rec.Header().Get("Location"), cookie).Body.String()
	if !strings.Contains(body, "Thin is also missing") {
		t.Fatal("the other missing days are not offered")
	}
	if !strings.Contains(body, `class="day-gap" href="`+dayPath(n+1, "?edit=thin")+`"`) {
		t.Error("the day still missing is not one press away")
	}
	if strings.Contains(body, `class="day-gap" href="`+dayPath(n, "?edit=thin")+`"`) {
		t.Error("the day just filed is offered as missing")
	}
	// Days from before Thin's first result are not gaps.
	if strings.Contains(body, `class="day-gap" href="`+dayPath(currentPuzzle()-5, "?edit=thin")+`"`) {
		t.Error("a day before the player started is offered as missing")
	}
}

// The admin area leads to the day wherever a day is already named: the
// newest puzzle on Diagnostics, a result's puzzle in the log, and from a
// player to the newest day they are missing.
func TestTheAdminAreaLeadsToTheDay(t *testing.T) {
	t.Parallel()

	srv, _, cookie, _ := dayFixture(t)
	current := currentPuzzle()
	n := current - 2

	diag := fetchAs(t, srv, "/admin/diagnostics", cookie).Body.String()
	if !strings.Contains(diag, `<a class="diag-stat-link" href="`+dayPath(current, "?edit")+`">Edit day`) {
		t.Error("Diagnostics does not lead from the newest puzzle to its day")
	}

	form := url.Values{"way": {wayHand}, "score": {"4"}}
	if rec := postDay(t, srv, dayPath(n, "/nova"), form, cookie); rec.Code != http.StatusSeeOther {
		t.Fatalf("POST = %d, want a redirect", rec.Code)
	}
	log := fetchAs(t, srv, "/admin/activity", cookie).Body.String()
	if !strings.Contains(log, `<a class="activity-puzzle" href="`+dayPath(n, "?edit")+`">`) {
		t.Error("the log does not link a result's puzzle to its day")
	}

	// Nova has one result, two days ago, and so is missing the two since.
	editor := fetchAs(t, srv, "/admin/players/nova", cookie).Body.String()
	if !strings.Contains(editor, "Missing 2 of the last 14 days") {
		t.Error("the editor does not say how many days the player is missing")
	}
	if !strings.Contains(editor, `href="`+dayPath(current, "?edit=nova")+`#row-nova">Latest gap`) {
		t.Error("the editor does not lead to the newest day the player is missing")
	}
	if strings.Contains(editor, `name="share"`) || strings.Contains(editor, `name="score"`) {
		t.Error("the editor carries a result form of its own")
	}

	// Somebody with nothing missing is sent to today's page.
	editor = fetchAs(t, srv, "/admin/players/harda", cookie).Body.String()
	if !strings.Contains(editor, `href="`+dayPath(current, "?edit=harda")+`#row-harda">Today’s puzzle`) {
		t.Error("a player missing nothing is not offered today's page")
	}
}

// playerSession links a new login to the player and signs it in.
func playerSession(t *testing.T, srv *Server, admin store.User, slug string) (store.User, *http.Cookie) {
	t.Helper()
	ctx := context.Background()
	user, err := store.CreateUser(ctx, srv.db, store.AdminActor(admin.ID), slug+"@example.tld", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := store.LinkPlayer(ctx, srv.db, store.AdminActor(admin.ID), playerBySlug(t, srv, slug).ID, &user.ID); err != nil {
		t.Fatalf("LinkPlayer: %v", err)
	}
	return user, signIn(t, srv, user.ID)
}

// A player has the forms for their own row and nobody else's: a day they
// have nothing for lists them, to themselves, with Add, and what they
// enter is stamped with their own login and logged as theirs.
func TestAPlayerAddsTheirOwnResult(t *testing.T) {
	t.Parallel()

	srv, admin, _, nova := dayFixture(t)
	// A day long past: there is no limit on how far back.
	n := currentPuzzle() - 20
	user, cookie := playerSession(t, srv, admin, "nova")

	page := fetchAs(t, srv, dayPath(n, ""), cookie).Body.String()
	if !strings.Contains(page, `href="`+dayPath(n, "?edit=nova")+`#row-own"`) {
		t.Fatal("a day the player has nothing for does not offer them Add")
	}
	if strings.Contains(page, "Edit day") || strings.Contains(page, "?edit=harda") {
		t.Error("a player is offered somebody else's row")
	}
	// Nobody else is shown the empty row.
	_, other := playerSession(t, srv, admin, "harda")
	if strings.Contains(fetchAs(t, srv, dayPath(n, ""), other).Body.String(), "Nova") {
		t.Error("another reader is shown a row for a player with no result")
	}

	open := fetchAs(t, srv, dayPath(n, "?edit=nova"), cookie).Body.String()
	if !strings.Contains(open, "Your share text") || !strings.Contains(open, `action="`+dayPath(n, "/nova")+`"`) {
		t.Fatal("the player's row does not open on the share form")
	}

	form := url.Values{"way": {wayPaste}, "share": {shareText(n, "3/6*", rowMiss, rowNear, rowWin)}}
	rec := postDay(t, srv, dayPath(n, "/nova"), form, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST = %d, want a redirect; body: %s", rec.Code, rec.Body.String())
	}
	want := dayPath(n, "?notice=added&who=nova")
	if got := rec.Header().Get("Location"); got != want {
		t.Fatalf("redirected to %q, want %q", got, want)
	}
	got := storedResult(t, srv, n, nova.ID)
	if got == nil || got.Guesses == nil || *got.Guesses != 3 || got.Grid == "" {
		t.Fatalf("stored %+v, want the 3 with its grid", got)
	}
	if got.EnteredBy == nil || *got.EnteredBy != user.ID {
		t.Errorf("entered_by = %v, want the player's own login", got.EnteredBy)
	}

	var kind string
	if err := srv.db.QueryRow(`SELECT actor_kind FROM activity_log WHERE action = ? AND subject_id = ? ORDER BY id DESC LIMIT 1`,
		store.ActionResultCreated, nova.ID).Scan(&kind); err != nil || kind != store.ActorPlayer {
		t.Errorf("logged as %q (err %v), want the player's own act", kind, err)
	}

	back := fetchAs(t, srv, want, cookie).Body.String()
	if !strings.Contains(back, "Added 3/6* for") {
		t.Error("the page that comes back does not say what was filed")
	}
	// Adding is not editing.
	if strings.Contains(back, "· edited") {
		t.Error("a result just added is marked as edited")
	}
}

// A player corrects their own result in the same two steps, and everyone
// is then shown it was edited. They cannot enter for anybody else, and
// cannot remove anything.
func TestAPlayerCorrectsOnlyTheirOwnResult(t *testing.T) {
	t.Parallel()

	srv, admin, _, _ := dayFixture(t)
	n := currentPuzzle() - 2
	harda := playerBySlug(t, srv, "harda")
	user, cookie := playerSession(t, srv, admin, "harda")

	page := fetchAs(t, srv, dayPath(n, ""), cookie).Body.String()
	if !strings.Contains(page, `href="`+dayPath(n, "?edit=harda")+`#row-own"`) {
		t.Fatal("the player's own row does not offer Correct")
	}
	if strings.Contains(page, "confirm=remove") {
		t.Error("a player is offered removal")
	}

	form := url.Values{"way": {wayHand}, "score": {"4"}, "hard": {"1"}}
	rec := postDay(t, srv, dayPath(n, "/harda"), form, cookie)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "You already have a result for this day.") {
		t.Fatalf("POST = %d, want 409 and the question in the player's words", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Everyone will see that the result was edited.") {
		t.Error("the question does not say the edit will show")
	}
	form.Set("replace", strconv.Itoa(n))
	if rec := postDay(t, srv, dayPath(n, "/harda"), form, cookie); rec.Code != http.StatusSeeOther {
		t.Fatalf("POST with consent = %d, want a redirect", rec.Code)
	}
	got := storedResult(t, srv, n, harda.ID)
	if *got.Guesses != 4 || got.EnteredBy == nil || *got.EnteredBy != user.ID {
		t.Errorf("stored %+v, want a 4 entered by the player", got)
	}

	// Everyone sees it, the share link included.
	slug, _, _ := store.EnsureShareSlug(context.Background(), srv.db)
	if !strings.Contains(fetchAs(t, srv, "/share/"+slug+dayPath(n, ""), nil).Body.String(), "· edited") {
		t.Error("the share link does not show the result as edited")
	}

	// Somebody else's row, and removal of their own: neither exists.
	if rec := postDay(t, srv, dayPath(n, "/hardb"), form, cookie); rec.Code != http.StatusNotFound {
		t.Errorf("a POST for another player = %d, want 404", rec.Code)
	}
	if got := storedResult(t, srv, n, playerBySlug(t, srv, "hardb").ID); *got.Guesses != 4 || got.EnteredBy != nil {
		t.Errorf("another player's result was changed: %+v", got)
	}
	if rec := postDay(t, srv, dayPath(n, "/harda/remove"), url.Values{}, cookie); rec.Code != http.StatusNotFound {
		t.Errorf("a player's removal = %d, want 404", rec.Code)
	}
	if storedResult(t, srv, n, harda.ID) == nil {
		t.Error("a player removed a result")
	}
	if strings.Contains(fetchAs(t, srv, dayPath(n, "?edit=harda&confirm=remove"), cookie).Body.String(), "/remove") {
		t.Error("the removal question is drawn for a player")
	}
}

// What an admin entered is not the player's to change: the row says so in
// place of a control, will not open, and a post to it changes nothing —
// not even one that would only add a grid.
func TestAPlayerCannotChangeWhatAnAdminEntered(t *testing.T) {
	t.Parallel()

	srv, admin, adminCookie, _ := dayFixture(t)
	n := currentPuzzle() - 2
	harda := playerBySlug(t, srv, "harda")
	_, cookie := playerSession(t, srv, admin, "harda")

	form := url.Values{"way": {wayHand}, "score": {"5"}, "hard": {"1"}, "replace": {strconv.Itoa(n)}}
	if rec := postDay(t, srv, dayPath(n, "/harda"), form, adminCookie); rec.Code != http.StatusSeeOther {
		t.Fatalf("the admin's correction = %d", rec.Code)
	}

	for _, path := range []string{dayPath(n, ""), dayPath(n, "?edit=harda"), dayPath(n, "?edit=harda&add=grid")} {
		body := fetchAs(t, srv, path, cookie).Body.String()
		if !strings.Contains(body, "Entered by an admin") {
			t.Errorf("%s does not say an admin entered the result", path)
		}
		if strings.Contains(body, `action="`+dayPath(n, "/harda")+`"`) || strings.Contains(body, "#row-own\"") {
			t.Errorf("%s still offers the player a way to change it", path)
		}
	}

	for name, f := range map[string]url.Values{
		"a new score":   {"way": {wayHand}, "score": {"3"}, "hard": {"1"}, "replace": {strconv.Itoa(n)}},
		"only its grid": {"way": {wayPaste}, "add": {"grid"}, "share": {shareText(n, "5/6*", rowMiss, rowMiss, rowMiss, rowNear, rowWin)}},
	} {
		if rec := postDay(t, srv, dayPath(n, "/harda"), f, cookie); rec.Code != http.StatusSeeOther {
			t.Errorf("%s: POST = %d, want a redirect back to the day", name, rec.Code)
		}
	}
	if got := storedResult(t, srv, n, harda.ID); *got.Guesses != 5 || got.Grid != "" || *got.EnteredBy != admin.ID {
		t.Errorf("the admin's entry was changed: %+v", got)
	}
}

// A login nobody plays as has no row to change, and an admin who also
// plays uses the edit mode rather than a row of their own.
func TestOnlyALinkedPlayerHasARowOfTheirOwn(t *testing.T) {
	t.Parallel()

	srv, admin, adminCookie, _ := dayFixture(t)
	n := currentPuzzle() - 2
	ctx := context.Background()

	loose, err := store.CreateUser(ctx, srv.db, store.AdminActor(admin.ID), "loose@example.tld", "hash", false)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if strings.Contains(fetchAs(t, srv, dayPath(n, ""), signIn(t, srv, loose.ID)).Body.String(), "row-own") {
		t.Error("a login with no player is given a row of their own")
	}

	if _, err := store.LinkPlayer(ctx, srv.db, store.AdminActor(admin.ID), playerBySlug(t, srv, "harda").ID, &admin.ID); err != nil {
		t.Fatalf("LinkPlayer: %v", err)
	}
	body := fetchAs(t, srv, dayPath(n, ""), adminCookie).Body.String()
	if strings.Contains(body, "row-own") || !strings.Contains(body, "Edit day") {
		t.Error("an admin who plays is given a player's row instead of the edit mode")
	}
}

// Under a result, a player off the ranking is "not ranked yet" only if
// that is ahead of them: somebody retired, or with nothing recent, is no
// longer ranked.
func TestThePuzzlePageSaysWhyAPlayerIsNotRanked(t *testing.T) {
	t.Parallel()

	srv, _, cookie, _ := dayFixture(t)
	row := func(n int, slug string) string {
		t.Helper()
		body := fetchAs(t, srv, dayPath(n, ""), cookie).Body.String()
		at := strings.Index(body, `href="/players/`+slug+`"`)
		if at < 0 {
			t.Fatalf("%s has no row on %d", slug, n)
		}
		return body[at : at+strings.Index(body[at:], "</li>")]
	}

	// Lapsed stopped months ago; thin has only just started.
	var lapsedDay int
	if err := srv.db.QueryRow(`SELECT MAX(puzzle_no) FROM results WHERE player_id = (SELECT id FROM players WHERE slug = 'lapsed')`).Scan(&lapsedDay); err != nil {
		t.Fatalf("find lapsed's last day: %v", err)
	}
	if got := row(lapsedDay, "lapsed"); !strings.Contains(got, "no longer ranked") {
		t.Errorf("a player with nothing recent is not said to be no longer ranked:\n%s", got)
	}
	n := currentPuzzle() - 2
	if got := row(n, "thin"); !strings.Contains(got, "not ranked yet") {
		t.Errorf("a player who has just started is not said to be not ranked yet:\n%s", got)
	}

	// Retired, the same player has the ranking behind them.
	if _, err := srv.db.Exec(`UPDATE players SET active = 0 WHERE slug = 'thin'`); err != nil {
		t.Fatalf("retire: %v", err)
	}
	if got := row(n, "thin"); !strings.Contains(got, "no longer ranked") {
		t.Errorf("a retired player is not said to be no longer ranked:\n%s", got)
	}
}
