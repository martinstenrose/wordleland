package web

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/martinstenrose/wordleland/internal/store"
)

// Today links out to the puzzle: filled for a player who has it left to
// play and gone once their result is in. For a reader the page cannot place
// it is filled while anybody is still to play, and outlined after.
func TestTodayLinksToThePuzzleUntilYouHavePlayed(t *testing.T) {
	t.Parallel()

	const (
		gone     = ""
		filled   = "btn today-play"
		outlined = "btn secondary today-play"
	)
	link := regexp.MustCompile(`(?s)<a class="([^"]*today-play)" href="https://www\.nytimes\.com/games/wordle/index\.html"(.*?)</a>`)

	srv := testServer(t)
	seedBoard(t, srv)
	ctx := context.Background()
	admin, err := store.UserByEmail(ctx, srv.db, "admin@example.tld")
	if err != nil {
		t.Fatal(err)
	}
	slug, _, err := store.EnsureShareSlug(ctx, srv.db)
	if err != nil {
		t.Fatal(err)
	}
	session := signIn(t, srv, admin.ID)

	check := func(who, body, want string) {
		t.Helper()
		m := link.FindStringSubmatch(body)
		if m == nil {
			if want != gone || strings.Contains(body, "nytimes.com") {
				t.Errorf("%s: no link to the puzzle, want class %q", who, want)
			}
			return
		}
		if m[1] != want {
			t.Errorf("%s: the link's class is %q, want %q", who, m[1], want)
		}
		// The share link's address is the key to it, so it must not travel.
		for _, attr := range []string{`target="_blank"`, `rel="noopener noreferrer"`, "opens in a new tab"} {
			if !strings.Contains(m[2], attr) {
				t.Errorf("%s: the link is missing %s", who, attr)
			}
		}
	}

	// seedBoard's day is complete: everybody expected has filed.
	check("share link, all in", fetchAs(t, srv, "/share/"+slug+"/", nil).Body.String(), outlined)
	check("account with no player, all in", fetchAs(t, srv, "/today", session).Body.String(), outlined)

	// Lapsed has been away for months, so nobody is waiting for them; they
	// still have today's to play.
	lapsed, err := store.PlayerBySlug(ctx, srv.db, "lapsed")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.LinkPlayer(ctx, srv.db, store.AdminActor(admin.ID), lapsed.ID, &admin.ID); err != nil {
		t.Fatal(err)
	}
	check("player still to play", fetchAs(t, srv, "/today", session).Body.String(), filled)

	seedResult(t, srv, lapsed.ID, currentPuzzle(), 4, false)
	body := fetchAs(t, srv, "/today", session).Body.String()
	check("player who has played", body, gone)
	// The hard-mode filter must not make a played day look unplayed.
	check("player who has played, filtered", fetchAs(t, srv, "/today?mode=hard", session).Body.String(), gone)

	// Somebody new is expected and has not filed. That is the share link's
	// business, and not that of a player who is done.
	if _, err := store.CreatePlayer(ctx, srv.db, store.AdminActor(admin.ID), "Newcomer", "newcomer"); err != nil {
		t.Fatal(err)
	}
	check("share link, one still out", fetchAs(t, srv, "/share/"+slug+"/", nil).Body.String(), filled)
	check("player who has played, one still out", fetchAs(t, srv, "/today", session).Body.String(), gone)
	if _, err := store.LinkPlayer(ctx, srv.db, store.AdminActor(admin.ID), lapsed.ID, nil); err != nil {
		t.Fatal(err)
	}
	check("account with no player, one still out", fetchAs(t, srv, "/today", session).Body.String(), filled)
}

// The empty page is where the link matters most.
func TestTodayLinksToThePuzzleBeforeAnybodyHasPlayed(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	slug, _, err := store.EnsureShareSlug(context.Background(), srv.db)
	if err != nil {
		t.Fatal(err)
	}
	if body := fetchAs(t, srv, "/share/"+slug+"/", nil).Body.String(); !strings.Contains(body, `<a class="btn today-play" href="`+wordleURL+`"`) {
		t.Error("a day nobody has played has no filled link to the puzzle")
	}
}
