package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/martinstenrose/wordleland/internal/ingest"
	"github.com/martinstenrose/wordleland/internal/stats"
	"github.com/martinstenrose/wordleland/internal/store"
	"github.com/martinstenrose/wordleland/internal/wordle"
)

// Adding, correcting and removing a result, on the page of the day it
// belongs to.
//
// The Puzzle page has an edit mode for admins, /puzzle/{no}?edit: everyone
// in the group is listed, with or without a result, and a row opens in
// place — ?edit={slug} — to take a pasted share or a score by hand. The day
// and the player are the page and the row, so neither is asked for, and a
// day picked wrongly from a calendar is not a mistake there is room to
// make.
//
// Every step is a link or a form post with a page behind it. Which row is
// open, which of the two ways of entering is showing and whether a removal
// is being confirmed are all in the query string; what a refused post
// leaves behind — the text as typed, the reason, the question it raised —
// comes back in the response to that post.
//
// Three things about what is filed:
//
//   - A pasted share is the record. Its day, score, mode and grid are all
//     read from it by the parser the bridge uses, and a grid that disagrees
//     with its score is refused here rather than dropped: the bridge drops
//     one quietly because nobody is there to ask, and here somebody is.
//   - A grid comes with a pasted share and in no other way, so there is no
//     grid typed beside a score it could contradict. The command line
//     takes one by hand; see `results set`.
//   - A good share is saved at once, with two exceptions that ask first:
//     a result is already there, or the share is for a different day from
//     the page it was pasted on.
//
// It all files through ingest.Enter, so the row is stamped with whoever
// entered it and wins over anything the bridge sends later.
//
// A player has the same forms for their own row and no mode: on the plain
// page, signed in as the login linked to a player, their row offers
// Correct, and a day they have nothing for lists them — to themselves only
// — with Add. Any day, not only recent ones: an admin is told of every
// change a player makes (see notifications.go), which is what a time limit
// would have stood in for. They cannot remove a result, and a result an
// admin entered is not theirs to change; ingest.Enter holds both lines.
// An admin who also plays uses the edit mode like any other admin.

const (
	// editParam opens the edit mode, and names the row open in it.
	editParam = "edit"
	// byParam chooses between the two ways of entering a result.
	byParam = "by"
	// addParam=grid asks for the form that only gives a result its grid.
	addParam = "add"
	// confirmParam=remove asks the question a removal is confirmed by.
	confirmParam = "confirm"
	// noticeParam and whoParam say what was just done, and to whose row.
	noticeParam = "notice"
	whoParam    = "who"

	wayPaste = "paste"
	wayHand  = "hand"

	// failedScore is the form's value for a puzzle not solved, as a share
	// writes it.
	failedScore = "X"

	// gapWindow is how far back a player's missing days are looked for:
	// two weeks of puzzles, which is as far as an outage is likely to
	// reach and as many chips as a row of them stays readable.
	gapWindow = 14
)

// resultView is a result as a row draws it: the tile, the squares, and
// the score as a share writes it.
type resultView struct {
	Has   bool
	Tone  int
	Label string
	Score string
	Grid  string
}

func viewOf(r *store.Result) resultView {
	if r == nil {
		return resultView{}
	}
	v := resultView{Has: true, Tone: 7, Label: failedScore, Score: shareScore(*r), Grid: r.Grid}
	if r.Solved && r.Guesses != nil {
		v.Tone, v.Label = *r.Guesses, strconv.Itoa(*r.Guesses)
	}
	if r.HardMode {
		v.Label += "*"
	}
	return v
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

// editRow is one player in the edit mode's list.
type editRow struct {
	Slug, Name string
	resultView

	// SourceIcon and Source say where the result came from; NoGrid and
	// Edited are the two things worth knowing beside that.
	SourceIcon, Source string
	NoGrid, Edited     bool

	CorrectHref, GridHref, RemoveHref, AddHref, CloseHref string

	// Lit marks the row the last change was made to.
	Lit  bool
	Open *resultEditor
}

// resultEditor is what an open row holds: one of the forms, or one of the
// three questions a form can raise.
type resultEditor struct {
	// Step is "form", "replace", "otherday" or "remove".
	Step   string
	Action string
	// Back is the page with the row closed.
	Back string

	// The form. Ways is empty where only pasting is offered.
	Ways               []editorWay
	Way                string
	ShareLabel         string
	ShareHint          string
	HandHint           string
	Submit             string
	Share, Score       string
	Hard               bool
	Error              string
	BadShare, BadScore bool

	// Asked: the line that puts the question, and the note under it.
	Ask, Note string
	// Now and Instead are the two sides of a replacement; Read is what a
	// share for another day was read as.
	Now, Instead, Read editorSide
	// Replace names the puzzle a replacement was agreed to for, so the
	// consent cannot carry to another day.
	Replace         int
	Confirm, Cancel string
	// AgainHref leads back to the form, from a share for another day.
	AgainHref string
}

// Scores are the choices the by-hand form offers, in the order a share
// counts.
func (e resultEditor) Scores() []scoreChoice {
	out := make([]scoreChoice, 0, wordle.MaxGuesses+1)
	for i := 1; i <= wordle.MaxGuesses; i++ {
		v := strconv.Itoa(i)
		out = append(out, scoreChoice{Value: v, Tone: i, On: e.Score == v})
	}
	return append(out, scoreChoice{Value: failedScore, Tone: 7, On: e.Score == failedScore})
}

type scoreChoice struct {
	Value string
	Tone  int
	On    bool
}

type editorWay struct {
	Icon, Label, Href string
	On                bool
}

// editorSide is a result set out to be looked at: its tile and squares,
// a name where the row does not already give one, and a line under them.
type editorSide struct {
	resultView
	Name, Line string
}

// postedEntry is a form that was sent and not filed: what was typed, and
// either the reason it was refused or the question it raised.
type postedEntry struct {
	Slug    string
	Way     string
	Share   string
	Score   string
	Hard    bool
	ForGrid bool

	ErrorKey  string
	ErrorArgs []any

	// Sub is the entry as read. Exists is the result it would replace,
	// when that is the question; AnotherDay says it is a share for a day
	// other than the page's.
	Sub        ingest.Submission
	Exists     *store.Result
	AnotherDay bool
}

// dayHref is the day's page in edit mode, with slug's row open when one
// is named and anything else the row needs said after it.
func dayHref(n int, slug string, extra ...string) string {
	href := puzzlePath("", n) + "?" + editParam
	if slug != "" {
		href += "=" + url.QueryEscape(slug)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		href += "&" + extra[i] + "=" + url.QueryEscape(extra[i+1])
	}
	return href
}

// shortDay is a day as a sentence names it, "Thu 24 December": the
// weekday abbreviated and the month in full, since an abbreviated month can
// be a word of its own.
func shortDay(t translator, date time.Time) string {
	return t.T("weekday.short."+strconv.Itoa(int(date.Weekday()))) + " " + dayMonth(t, date)
}

// sourceOf says where a result came from. viewer is the reader's user id,
// so their own entry is called theirs.
func sourceOf(t translator, r store.Result, player store.Player, viewer int64) (icon, text string) {
	switch {
	case r.EnteredBy == nil && r.IdentityID != nil:
		return "chat", t.T("results.source.signal")
	case r.EnteredBy == nil:
		return "sync", t.T("results.source.auto")
	case player.UserID != nil && *r.EnteredBy == *player.UserID && *r.EnteredBy == viewer:
		return "person", t.T("results.source.you")
	case player.UserID != nil && *r.EnteredBy == *player.UserID:
		return "person", t.T("results.source.player", player.Name)
	}
	return "person", t.T("results.source.hand")
}

// gapsFor lists the puzzles a player has no result for among the last
// gapWindow, newest first. Days before the player's first result are not
// gaps: they had not started.
func gapsFor(results []store.BoardResult, playerID int64, current int) []int {
	first := 0
	played := map[int]bool{}
	for _, r := range results {
		if r.PlayerID != playerID {
			continue
		}
		played[r.PuzzleNo] = true
		if first == 0 || r.PuzzleNo < first {
			first = r.PuzzleNo
		}
	}
	if first == 0 {
		return nil
	}
	var gaps []int
	for n := current; n > current-gapWindow && n > first; n-- {
		if !played[n] {
			gaps = append(gaps, n)
		}
	}
	return gaps
}

// dayEdit is everything the edit mode adds to a day's page.
type dayEdit struct {
	// DoneHref leaves the mode.
	DoneHref string
	Rows     []editRow
	// Toast is what was just done, and ToastHref the page without it.
	Toast, ToastHref string
	// NextLabel and Next offer the other days the player just entered for
	// is missing.
	NextLabel string
	Next      []dayLink
}

type dayLink struct {
	Label, Href string
}

// editDay builds the edit mode for puzzle n. posted is the form a refused
// post left behind, nil on a plain read.
func (s *Server) editDay(r *http.Request, t translator, n int, date time.Time, day stats.Today,
	results []store.BoardResult, current int, viewer store.User, posted *postedEntry) (*dayEdit, error) {

	filed, err := store.ResultsForPuzzle(r.Context(), s.db, n)
	if err != nil {
		return nil, err
	}
	edited, err := store.EditedResults(r.Context(), s.db, n)
	if err != nil {
		return nil, err
	}

	// Everyone who filed, best first as the page lists them, then everyone
	// still in the group who has not: those expected that day, and after
	// them those who were away — nobody was waiting for them, but a result
	// of theirs found later is added here like anyone's. A retired player
	// with a result that day is among the first; one without is not
	// listed, and their result is the command line's to add.
	var players []store.Player
	for _, e := range day.Filed {
		players = append(players, e.Player)
	}
	players = append(players, day.Missing...)
	players = append(players, day.Away...)

	q := r.URL.Query()
	open := q.Get(editParam)
	if posted != nil {
		open = posted.Slug
	}
	lit := q.Get(whoParam)

	edit := &dayEdit{DoneHref: puzzlePath("", n)}
	for _, p := range players {
		row := editRow{Slug: p.Slug, Name: p.Name, CloseHref: dayHref(n, ""), Lit: p.Slug == lit}
		var existing *store.Result
		if res, ok := filed[p.ID]; ok {
			existing = &res
			row.resultView = viewOf(existing)
			row.SourceIcon, row.Source = sourceOf(t, res, p, viewer.ID)
			row.NoGrid = res.Grid == ""
			row.Edited = edited[p.ID]
			row.CorrectHref = dayHref(n, p.Slug)
			row.RemoveHref = dayHref(n, p.Slug, confirmParam, "remove")
			if row.NoGrid {
				row.GridHref = dayHref(n, p.Slug, addParam, "grid")
			}
		} else {
			row.AddHref = dayHref(n, p.Slug)
		}
		if p.Slug == open {
			ed := editorFor(t, editScope{viewer: viewer.ID, back: dayHref(n, "")}, n, date, p, existing, q, posted)
			row.Open = &ed
		}
		edit.Rows = append(edit.Rows, row)
	}

	if text := noticeFor(t, q.Get(noticeParam), lit, players, filed, date); text != "" {
		edit.Toast = text
		edit.ToastHref = dayHref(n, open)
		if next := q.Get(editParam); next != "" && q.Get(noticeParam) == "added" {
			for _, p := range players {
				if p.Slug == next {
					edit.Toast += " " + t.T("results.notice.next", p.Name)
				}
			}
		}
		// The other days the same player is missing, one press each: after
		// an outage it is rarely one day that was lost.
		for _, p := range players {
			if p.Slug != lit || q.Get(noticeParam) == "removed" {
				continue
			}
			for _, gap := range gapsFor(results, p.ID, current) {
				if gap == n {
					continue
				}
				gapDate, err := wordle.DateForPuzzle(gap)
				if err != nil {
					continue
				}
				edit.Next = append(edit.Next, dayLink{Label: shortDay(t, gapDate), Href: dayHref(gap, p.Slug)})
			}
			if len(edit.Next) > 0 {
				edit.NextLabel = t.T("results.next.missing", p.Name)
			}
		}
	}
	return edit, nil
}

// ownRow is what a player's own row carries on the plain page: the one
// thing they can do to it, or why they cannot, and the form when it is
// open.
type ownRow struct {
	AddHref, CorrectHref, GridHref, CloseHref string
	// Locked says an admin entered what is there, in place of a control.
	Locked string
	Lit    bool
	Open   *resultEditor
}

// ownDay builds the reader's own row for puzzle n, and the toast for what
// they just did to it. existing is nil on a day they have nothing for.
func ownDay(r *http.Request, t translator, n int, date time.Time, me store.Player, existing *store.Result,
	viewer int64, posted *postedEntry) (row *ownRow, toast string) {

	q := r.URL.Query()
	back := puzzlePath("", n)
	row = &ownRow{CloseHref: back}
	locked := existing != nil && existing.EnteredBy != nil && *existing.EnteredBy != viewer
	switch {
	case existing == nil:
		row.AddHref = dayHref(n, me.Slug)
	case locked:
		row.Locked = t.T("results.own.locked")
	default:
		row.CorrectHref = dayHref(n, me.Slug)
		if existing.Grid == "" {
			row.GridHref = dayHref(n, me.Slug, addParam, "grid")
		}
	}
	if !locked && (posted != nil || q.Get(editParam) == me.Slug) {
		ed := editorFor(t, editScope{own: true, viewer: viewer, back: back}, n, date, me, existing, q, posted)
		row.Open = &ed
	}
	if existing != nil && q.Get(whoParam) == me.Slug {
		if toast = ownNotice(t, q.Get(noticeParam), *existing, shortDay(t, date)); toast != "" {
			row.Lit = true
		}
	}
	return row, toast
}

// ownResult reads the reader's own result for the day and builds their
// row, and the toast, from it.
func (s *Server) ownResult(r *http.Request, t translator, n int, date time.Time, me store.Player,
	viewer int64, posted *postedEntry) (*ownRow, string, error) {

	existing, err := store.ResultFor(r.Context(), s.db, n, me.ID)
	switch {
	case errors.Is(err, store.ErrResultNotFound):
		existing = nil
	case err != nil:
		return nil, "", err
	}
	row, toast := ownDay(r, t, n, date, me, existing, viewer, posted)
	return row, toast, nil
}

// noticeFor words what was just done to who's row, from the result as it
// now stands, so a reload says the same thing and the address carries no
// score for anybody to rewrite.
func noticeFor(t translator, notice, who string, players []store.Player, filed map[int64]store.Result, date time.Time) string {
	for _, p := range players {
		if p.Slug != who {
			continue
		}
		res, has := filed[p.ID]
		return resultNotice(t, notice, p.Name, res, has, shortDay(t, date))
	}
	return ""
}

// ownNotice is noticeFor in the words for a player reading about their
// own result: it has no need to name them.
func ownNotice(t translator, notice string, res store.Result, day string) string {
	switch notice {
	case "added":
		return t.T("results.own.added", shareScore(res), day)
	case "replaced":
		return t.T("results.own.replaced", day, shareScore(res))
	case "grid":
		return t.T("results.own.grid", day)
	}
	return ""
}

func resultNotice(t translator, notice, name string, res store.Result, has bool, day string) string {
	switch {
	case notice == "removed" && !has:
		return t.T("results.notice.removed", name, day)
	case !has:
		return ""
	case notice == "added" && res.Grid != "":
		return t.T("results.notice.addedGrid", shareScore(res), name, day)
	case notice == "added":
		return t.T("results.notice.added", shareScore(res), name, day)
	case notice == "replaced":
		return t.T("results.notice.replaced", name, day, shareScore(res))
	case notice == "grid":
		return t.T("results.notice.grid", shareScore(res), name, day)
	}
	return ""
}

// editScope is whose forms are being drawn: an admin's, in the edit mode,
// or a player's for their own row on the plain page.
type editScope struct {
	// own says the reader is the player the row belongs to.
	own bool
	// viewer is the reader's user id; back is the page with the row closed.
	viewer int64
	back   string
}

// editorFor builds what the open row holds.
func editorFor(t translator, sc editScope, n int, date time.Time, p store.Player, existing *store.Result,
	q url.Values, posted *postedEntry) resultEditor {

	viewer := sc.viewer
	ed := resultEditor{
		Step:   "form",
		Action: puzzlePath("", n) + "/" + p.Slug,
		Back:   sc.back,
	}

	// Removing is an admin's: a player who could delete a bad day could
	// improve an average by it.
	if !sc.own && posted == nil && existing != nil && q.Get(confirmParam) == "remove" {
		ed.Step = "remove"
		ed.Action += "/remove"
		ed.Ask = t.T("results.remove.ask", shareScore(*existing), p.Name, shortDay(t, date), t.Puzzle(n))
		ed.Note = t.T("results.remove.body", p.Name)
		ed.Confirm, ed.Cancel = t.T("results.remove.submit"), t.T("results.remove.keep")
		return ed
	}

	// Only pasting gives a grid, so the form that adds one has no second
	// way to offer.
	forGrid := existing != nil && existing.Grid == "" &&
		(q.Get(addParam) == "grid" || (posted != nil && posted.ForGrid))

	ed.Way = q.Get(byParam)
	if posted != nil {
		ed.Way = posted.Way
	}
	switch {
	case forGrid:
		ed.Way = wayPaste
	case ed.Way == wayPaste || ed.Way == wayHand:
	case existing != nil:
		// Correcting starts from what is there, filled in.
		ed.Way = wayHand
	default:
		ed.Way = wayPaste
	}

	ed.ShareLabel = t.T("results.share.label", p.Name)
	ed.ShareHint = t.T("results.share.hint")
	ed.HandHint = t.T("results.hand.hint")
	ed.Submit = t.T("results.submit.add")
	if sc.own {
		ed.ShareLabel = t.T("results.own.shareLabel")
		ed.ShareHint = t.T("results.own.shareHint")
	}
	switch {
	case forGrid:
		ed.ShareHint = t.T("results.share.gridHint", shareScore(*existing))
		ed.Submit = t.T("results.addGrid")
	case existing != nil:
		ed.HandHint = t.T("results.hand.correctHint")
		ed.Submit = t.T("results.submit.continue")
		ed.Hard = existing.HardMode
		ed.Score = failedScore
		if existing.Solved && existing.Guesses != nil {
			ed.Score = strconv.Itoa(*existing.Guesses)
		}
	}
	if !forGrid {
		ed.Ways = []editorWay{
			{Icon: "content_paste", Label: t.T("results.way.paste"), Href: dayHref(n, p.Slug, byParam, wayPaste), On: ed.Way == wayPaste},
			{Icon: "keyboard", Label: t.T("results.way.hand"), Href: dayHref(n, p.Slug, byParam, wayHand), On: ed.Way == wayHand},
		}
	}
	if posted == nil {
		return ed
	}

	ed.Share, ed.Score, ed.Hard = posted.Share, posted.Score, posted.Hard
	entry := store.Result{
		PuzzleNo: posted.Sub.PuzzleNo, Guesses: posted.Sub.Guesses, Solved: posted.Sub.Solved,
		HardMode: posted.Sub.HardMode, Grid: string(posted.Sub.Grid),
	}
	switch {
	case posted.ErrorKey != "":
		ed.Error = t.T(posted.ErrorKey, posted.ErrorArgs...)
		ed.BadShare = posted.Way == wayPaste
		ed.BadScore = posted.Way == wayHand

	case posted.AnotherDay:
		// The one good share that is not saved at once: the reader is
		// looking at one day and the share belongs to another. It is shown
		// as read, and filed by sending it to the day it names.
		otherDate, _ := wordle.DateForPuzzle(entry.PuzzleNo)
		ed.Step = "otherday"
		ed.Action = puzzlePath("", entry.PuzzleNo) + "/" + p.Slug
		ed.Ask = t.T("results.other.warn", shortDay(t, otherDate), t.Puzzle(entry.PuzzleNo))
		line := shortDay(t, otherDate) + " · " + t.Puzzle(entry.PuzzleNo)
		if entry.HardMode {
			line += " · " + strings.ToLower(t.T("player.hardMode"))
		}
		ed.Read = editorSide{resultView: viewOf(&entry), Name: p.Name, Line: line}
		ed.Confirm = t.T("results.other.submit", shortDay(t, otherDate))
		ed.Cancel = t.T("results.other.change")
		ed.AgainHref = dayHref(n, p.Slug, byParam, wayPaste)

	case posted.Exists != nil:
		ed.Step = "replace"
		ed.Replace = n
		ed.Ask = t.T("results.replace.ask", p.Name)
		if sc.own {
			ed.Ask = t.T("results.own.replaceAsk")
		}
		_, source := sourceOf(t, *posted.Exists, p, viewer)
		if posted.Exists.EnteredBy == nil && posted.Exists.PostedAt != nil {
			source = t.T("results.source.signalAt", posted.Exists.PostedAt.In(time.Local).Format("15:04"))
		}
		ed.Now = editorSide{resultView: viewOf(posted.Exists), Line: source}
		ed.Instead = editorSide{resultView: viewOf(&entry), Line: t.T("results.source.handYou")}
		if sc.own {
			ed.Instead.Line = t.T("results.source.you")
		}
		// A grid drawn for one score cannot sit beside another, so a
		// replacement that brings none takes the old one with it — unless
		// the score is the same, when UpsertResult keeps it.
		sameScore := entry.Solved == posted.Exists.Solved &&
			(entry.Guesses == nil) == (posted.Exists.Guesses == nil) &&
			(entry.Guesses == nil || *entry.Guesses == *posted.Exists.Guesses)
		switch {
		case entry.Grid == "" && posted.Exists.Grid != "" && sameScore:
			ed.Instead.Grid = posted.Exists.Grid
		case entry.Grid == "" && posted.Exists.Grid != "":
			ed.Note = t.T("results.replace.gridGoes", shareScore(entry)) + " "
		}
		if sc.own {
			// A player is told what everyone will be shown, not where an
			// admin could look it up.
			ed.Note += t.T("results.own.replaceSeen")
		} else {
			ed.Note += t.T("results.replace.logged")
		}
		ed.Confirm = t.T("results.replace.submit", shareScore(entry))
		ed.Cancel = t.T("results.replace.keep", shareScore(*posted.Exists))
	}
	return ed
}

// readEntry reads a posted form into a result for puzzle n, or says what
// is wrong with it. A share is read whole; by hand it is a score and a
// mode, and the day is the page's.
func readEntry(form url.Values, n, current int) (posted postedEntry) {
	posted.Way = form.Get("way")
	posted.Share = form.Get("share")
	posted.Score = strings.ToUpper(strings.TrimSpace(form.Get("score")))
	posted.Hard = form.Get("hard") != ""
	posted.ForGrid = form.Get(addParam) == "grid"

	if posted.Way != wayHand {
		posted.Way = wayPaste
		shared, ok := wordle.Parse(posted.Share)
		switch {
		case !ok:
			posted.ErrorKey = "results.error.share"
		case shared.Grid == "" && wordle.HasSquares(posted.Share):
			// Parse drops a grid that disagrees with its header.
			posted.ErrorKey = "results.error.grid"
		case shared.PuzzleNo > current:
			posted.ErrorKey = "results.error.future"
			posted.ErrorArgs = []any{"#" + strconv.Itoa(shared.PuzzleNo)}
		}
		if posted.ErrorKey != "" {
			return posted
		}
		posted.Sub = ingest.Submission{PuzzleNo: shared.PuzzleNo, Solved: shared.Solved, HardMode: shared.HardMode, Grid: shared.Grid}
		if shared.Solved {
			guesses := shared.Guesses
			posted.Sub.Guesses = &guesses
		}
		posted.AnotherDay = shared.PuzzleNo != n
		return posted
	}

	posted.Sub = ingest.Submission{PuzzleNo: n, HardMode: posted.Hard}
	if posted.Score != failedScore {
		guesses, err := strconv.Atoi(posted.Score)
		if err != nil || guesses < 1 || guesses > wordle.MaxGuesses {
			posted.ErrorKey = "results.error.score"
			return posted
		}
		posted.Sub.Solved, posted.Sub.Guesses = true, &guesses
	}
	return posted
}

// dayAction resolves the day and the player a result form names and
// reads the form, reporting whether the caller should carry on.
func (s *Server) dayAction(w http.ResponseWriter, r *http.Request) (n int, player store.Player, ok bool) {
	n, err := strconv.Atoi(r.PathValue("no"))
	if err != nil || n < 1 || n > wordle.PuzzleForDate(time.Now()) {
		s.renderError(w, r, http.StatusNotFound)
		return 0, store.Player{}, false
	}
	player, err = store.PlayerBySlug(r.Context(), s.db, r.PathValue("slug"))
	if err != nil {
		if !errors.Is(err, store.ErrPlayerNotFound) {
			s.logger.Error("read player", "error", err)
		}
		s.renderError(w, r, http.StatusNotFound)
		return 0, store.Player{}, false
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest)
		return 0, store.Player{}, false
	}
	return n, player, true
}

// handleResultEntry files a result for a player on a day, or draws the
// day again with the row open on what was typed and why it was not filed.
func (s *Server) handleResultEntry(w http.ResponseWriter, r *http.Request) {
	n, player, ok := s.dayAction(w, r)
	if !ok {
		return
	}
	user, _ := authenticated(r)
	number := strconv.Itoa(n)

	// An admin enters for anybody. Anybody else enters for the player
	// their login is linked to, and to them every other row is a page
	// that does not exist.
	actor := store.AdminActor(user.ID)
	if !user.IsAdmin {
		if player.UserID == nil || *player.UserID != user.ID {
			s.renderError(w, r, http.StatusNotFound)
			return
		}
		actor = store.PlayerActor(user.ID)
	}

	posted := readEntry(r.PostForm, n, wordle.PuzzleForDate(time.Now()))
	posted.Slug = player.Slug
	if !s.checkCSRF(r) {
		posted.ErrorKey, posted.ErrorArgs, posted.AnotherDay = "results.error.expired", nil, false
	}
	if posted.ErrorKey != "" || posted.AnotherDay {
		s.renderPuzzle(w, r, http.StatusUnprocessableEntity, number, "", false, &posted)
		return
	}

	// Replacing was agreed to for one puzzle, and the question is only
	// ever put on that puzzle's page.
	replace := r.PostFormValue("replace") == number

	existing, err := store.ResultFor(r.Context(), s.db, n, player.ID)
	hadResult := err == nil
	if hadResult && !replace && posted.Sub.Grid == "" &&
		existing.Solved == posted.Sub.Solved && existing.HardMode == posted.Sub.HardMode &&
		(existing.Guesses == nil) == (posted.Sub.Guesses == nil) &&
		(existing.Guesses == nil || *existing.Guesses == *posted.Sub.Guesses) {
		// Nothing to replace it with but itself.
		posted.ErrorKey = "results.error.same"
		s.renderPuzzle(w, r, http.StatusUnprocessableEntity, number, "", false, &posted)
		return
	}

	_, err = ingest.Enter(r.Context(), s.db, actor, player, posted.Sub, replace)
	var exists *ingest.ExistsError
	var invalid *ingest.ValidationError
	switch {
	case errors.Is(err, ingest.ErrNotTheirs):
		// Entered by an admin since the page was drawn; the row has no
		// control any more, and the page says why.
		http.Redirect(w, r, puzzlePath("", n), http.StatusSeeOther)
		return
	case errors.As(err, &exists):
		posted.Exists = &exists.Existing
		s.renderPuzzle(w, r, http.StatusConflict, number, "", false, &posted)
		return
	case errors.As(err, &invalid):
		// Everything Validate checks was read with a reason of its own
		// above; this is the rules having grown one this form does not
		// know, and a grid is the likeliest thing for it to be about.
		posted.ErrorKey = "results.error.grid"
		s.renderPuzzle(w, r, http.StatusUnprocessableEntity, number, "", false, &posted)
		return
	case err != nil:
		s.logger.Error("enter result", "player", player.Slug, "puzzle", n, "error", err)
		posted.ErrorKey = "results.error.failed"
		s.renderPuzzle(w, r, http.StatusInternalServerError, number, "", false, &posted)
		return
	}

	notice := "added"
	switch {
	case hadResult && replace:
		notice = "replaced"
	case hadResult:
		// Enter let it through without asking: it only added the grid.
		notice = "grid"
	}

	if !user.IsAdmin {
		http.Redirect(w, r, puzzlePath("", n)+"?"+noticeParam+"="+notice+"&"+whoParam+"="+url.QueryEscape(player.Slug), http.StatusSeeOther)
		return
	}

	// After an outage it is rarely one row that is empty, so the next one
	// opens by itself. Only after an addition: a correction is one row's
	// business.
	next := ""
	if notice == "added" {
		next = s.nextEmptyRow(r, n, player.ID)
	}
	http.Redirect(w, r, dayHref(n, next, noticeParam, notice, whoParam, player.Slug), http.StatusSeeOther)
}

// nextEmptyRow is the slug of the first player still in the group with no
// result for puzzle n, other than the one just entered for; "" when
// everyone has one, or when it cannot be read — which only costs the
// convenience.
func (s *Server) nextEmptyRow(r *http.Request, n int, justEntered int64) string {
	players, err := store.ListPlayers(r.Context(), s.db)
	if err != nil {
		return ""
	}
	results, err := store.ResultsForBoard(r.Context(), s.db)
	if err != nil {
		return ""
	}
	// Those expected that day, by name as the page lists them. Somebody
	// who was away has a row too, but it does not open by itself: an admin
	// filling in a day is not looking for theirs.
	for _, p := range stats.ComputeToday(players, results, n).Missing {
		if p.ID != justEntered {
			return p.Slug
		}
	}
	return ""
}

// handleResultRemove deletes a result, restoring "did not play".
func (s *Server) handleResultRemove(w http.ResponseWriter, r *http.Request) {
	n, player, ok := s.dayAction(w, r)
	if !ok {
		return
	}
	user, _ := authenticated(r)
	if !s.checkCSRF(r) {
		// Back to the question, on a fresh token.
		http.Redirect(w, r, dayHref(n, player.Slug, confirmParam, "remove"), http.StatusSeeOther)
		return
	}
	err := store.DeleteResult(r.Context(), s.db, store.AdminActor(user.ID), player.ID, n)
	switch {
	case errors.Is(err, store.ErrResultNotFound):
		// Already gone — removed in another tab, say. The day as it is.
		http.Redirect(w, r, dayHref(n, ""), http.StatusSeeOther)
		return
	case err != nil:
		s.logger.Error("remove result", "player", player.Slug, "puzzle", n, "error", err)
		s.renderError(w, r, http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, dayHref(n, "", noticeParam, "removed", whoParam, player.Slug), http.StatusSeeOther)
}
