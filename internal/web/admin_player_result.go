package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/martinstenrose/wordleland/internal/ingest"
	"github.com/martinstenrose/wordleland/internal/store"
	"github.com/martinstenrose/wordleland/internal/wordle"
)

// Adding a result by hand, from the player editor: a day, a score, and
// whether it was hard mode. It is `results set` with a form in front of
// it, and files through the same ingest.Enter, so the row is stamped with
// the admin and wins over anything the bridge later sends for that day.
//
// The one thing it does that the command does not is stop before
// overwriting. A day picked from a calendar is easier to get wrong than a
// puzzle number typed on purpose, so a day that already has a result is
// refused first, saying what is there, and replaced only on a second
// submit that says so.

// failedScore is the form's value for a puzzle not solved, as a share
// writes it.
const failedScore = "X"

// adminResultForm is the add-a-result form on the player editor.
type adminResultForm struct {
	// Date is the day played, YYYY-MM-DD as a date input posts it.
	Date string
	// Score is "1" to "6", or failedScore.
	Score    string
	HardMode bool

	// Today bounds the date input: a puzzle that has not been set yet has
	// no result to add.
	Today string

	// Error is why the entry was refused, already in the reader's words.
	Error string
	// ReplacePuzzle is set when the refusal was a result already there: the
	// form then offers to replace it, and names the puzzle so the consent
	// cannot carry over to a different day picked afterwards.
	ReplacePuzzle int
}

// Scores are the choices the form offers, in the order a share counts.
func (adminResultForm) Scores() []string {
	return []string{"1", "2", "3", "4", "5", "6", failedScore}
}

func newResultForm(now time.Time) adminResultForm {
	today := now.In(time.Local).Format(time.DateOnly)
	return adminResultForm{Date: today, Today: today}
}

// submission reads the form into a result, or reports which translation
// key says what is wrong with it.
func (f adminResultForm) submission(now time.Time) (ingest.Submission, string) {
	day, err := time.ParseInLocation(time.DateOnly, f.Date, time.Local)
	if err != nil {
		return ingest.Submission{}, "admin.result.error.date"
	}
	sub := ingest.Submission{
		PuzzleNo: wordle.PuzzleForDate(day),
		HardMode: f.HardMode,
	}
	if sub.PuzzleNo > wordle.PuzzleForDate(now) {
		return ingest.Submission{}, "admin.result.error.future"
	}
	if f.Score != failedScore {
		guesses, err := strconv.Atoi(f.Score)
		if err != nil {
			return ingest.Submission{}, "admin.result.error.score"
		}
		sub.Solved, sub.Guesses = true, &guesses
	}
	if err := sub.Validate(); err != nil {
		// What is left for Validate to refuse is a score outside 1-6 or a
		// day before the first puzzle.
		if sub.PuzzleNo <= 0 {
			return ingest.Submission{}, "admin.result.error.date"
		}
		return ingest.Submission{}, "admin.result.error.score"
	}
	return sub, ""
}

// shareScore writes a result the way a share does: "4/6", "X/6", and an
// asterisk for hard mode. The same in every language.
func shareScore(r store.Result) string {
	score := failedScore
	if r.Solved && r.Guesses != nil {
		score = strconv.Itoa(*r.Guesses)
	}
	score += "/" + strconv.Itoa(wordle.MaxGuesses)
	if r.HardMode {
		score += "*"
	}
	return score
}

// handleAdminResultAdd files the result, or re-renders the editor with the
// form as it was typed and the reason it was refused.
func (s *Server) handleAdminResultAdd(w http.ResponseWriter, r *http.Request) {
	player, actor, ok := s.playerAction(w, r)
	if !ok {
		return
	}
	t := s.translatorFor(nil, r)
	now := time.Now()

	form := newResultForm(now)
	form.Date = strings.TrimSpace(r.PostFormValue("date"))
	form.Score = strings.ToUpper(strings.TrimSpace(r.PostFormValue("score")))
	form.HardMode = r.PostFormValue("hard_mode") != ""

	sub, errKey := form.submission(now)
	if errKey != "" {
		form.Error = t.T(errKey)
		s.renderAdminResult(w, r, player, form, http.StatusUnprocessableEntity)
		return
	}

	// Replacing was agreed to for one puzzle. A different day picked on the
	// same form is a new question.
	replace := r.PostFormValue("replace") == strconv.Itoa(sub.PuzzleNo)

	outcome, err := ingest.Enter(r.Context(), s.db, actor, player, sub, replace)
	var exists *ingest.ExistsError
	switch {
	case errors.As(err, &exists):
		form.Error = t.T("admin.result.error.exists", player.Name,
			shareScore(exists.Existing), dayMonthYear(t, exists.Existing.Date))
		form.ReplacePuzzle = sub.PuzzleNo
		s.renderAdminResult(w, r, player, form, http.StatusConflict)
		return
	case err != nil:
		s.logger.Error("add result", "player", player.Slug, "error", err)
		form.Error = t.T("admin.error.failed")
		s.renderAdminResult(w, r, player, form, http.StatusInternalServerError)
		return
	}

	notice := "resultAdded"
	if outcome == store.OutcomeUpdated {
		notice = "resultReplaced"
	}
	// Redirect after the write, so a reload cannot repeat it. The puzzle
	// rides along so the notice can say what was filed.
	http.Redirect(w, r, "/admin/players/"+player.Slug+"?notice="+notice+
		"&puzzle="+strconv.Itoa(sub.PuzzleNo), http.StatusSeeOther)
}

// renderAdminResult re-renders the editor with the result form as
// submitted.
func (s *Server) renderAdminResult(w http.ResponseWriter, r *http.Request, player store.Player, form adminResultForm, status int) {
	page, err := s.adminPlayersFor(w, r, player.Slug)
	if err != nil {
		s.logger.Error("build admin players", "error", err)
		s.renderError(w, r, http.StatusInternalServerError)
		return
	}
	if page.Selected != nil {
		page.Selected.Result = form
	}
	if !s.issueChromeToken(w, r, &page.chrome) {
		return
	}
	s.render(w, r, status, "admin_players.html", page)
}

// filedResult describes the result a notice is about — "4/6" and its day —
// from the puzzle number the redirect carried. Empty when there is nothing
// to describe, which leaves the notice unsaid rather than half said.
func (s *Server) filedResult(r *http.Request, t translator, player store.Player) (score, day string) {
	puzzle, err := strconv.Atoi(r.URL.Query().Get("puzzle"))
	if err != nil {
		return "", ""
	}
	result, err := store.ResultFor(r.Context(), s.db, puzzle, player.ID)
	if err != nil {
		return "", ""
	}
	return shareScore(*result), dayMonthYear(t, result.Date)
}
