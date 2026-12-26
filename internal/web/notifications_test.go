package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/martinstenrose/wordleland/internal/bridge"
	"github.com/martinstenrose/wordleland/internal/store"
)

// notifsOf is the account menu as a page drew it: the avatar with its
// badge, and the panel with the notifications at its top.
func notifsOf(t *testing.T, srv *Server, path string, cookie *http.Cookie) string {
	t.Helper()
	body := fetchAs(t, srv, path, cookie).Body.String()
	start := strings.Index(body, `<details class="account menu"`)
	if start < 0 {
		return ""
	}
	menu := body[start:]
	if end := strings.Index(menu, `class="menu-row"`); end > 0 {
		menu = menu[:end]
	}
	return menu
}

// With nothing to say the menu is as it was: no badge and no list, for an
// admin as for a member.
func TestTheMenuIsQuietWithNothingToSay(t *testing.T) {
	t.Parallel()

	srv, admin, adminCookie, _ := dayFixture(t)
	_, member := playerSession(t, srv, admin, "harda")

	for name, cookie := range map[string]*http.Cookie{"an admin": adminCookie, "a member": member} {
		menu := notifsOf(t, srv, "/today", cookie)
		if menu == "" {
			t.Fatalf("%s has no account menu", name)
		}
		if strings.Contains(menu, "avatar-badge") || strings.Contains(menu, "notif-fold") {
			t.Errorf("%s with nothing to be told has notifications in the menu", name)
		}
	}
}

// The menu says what Diagnostics would: a bridge that has stopped, one
// that has been reconnecting for long enough to matter, a board that has
// gone quiet, and results held for a sender nobody has claimed — worst
// first, with the figure coloured by the worst. A member is told none of
// it.
func TestNotificationsReportWhatDiagnosticsHolds(t *testing.T) {
	t.Parallel()

	srv, admin, cookie, _ := dayFixture(t)
	_, member := playerSession(t, srv, admin, "harda")
	now := time.Now()

	// Held results alone: something waiting, nothing wrong.
	holdPending(t, srv, "sender-1", "Somebody", currentPuzzle(), 4)
	menu := notifsOf(t, srv, "/today", cookie)
	if !strings.Contains(menu, "1 result waiting") || !strings.Contains(menu, `href="/admin/pending"`) {
		t.Error("held results are not in the menu")
	}
	if !strings.Contains(menu, `class="avatar-badge num"`) {
		t.Error("a badge with only something waiting is coloured as a warning")
	}
	if strings.Contains(notifsOf(t, srv, "/today", member), "waiting") {
		t.Error("a member is told about held results")
	}

	// A short reconnect is not news; a long one is.
	srv.SetBridge(fakeBridge{alive: true, status: bridge.Status{Connected: false, Since: now.Add(-2 * time.Minute)}})
	if strings.Contains(notifsOf(t, srv, "/today", cookie), "reconnecting") {
		t.Error("a bridge reconnecting for two minutes is listed")
	}
	srv.SetBridge(fakeBridge{alive: true, status: bridge.Status{Connected: false, Since: now.Add(-15 * time.Minute)}})
	menu = notifsOf(t, srv, "/today", cookie)
	if !strings.Contains(menu, "Signal bridge reconnecting") || !strings.Contains(menu, `class="avatar-badge num warn"`) {
		t.Error("a bridge reconnecting for a quarter of an hour is not listed as a warning")
	}

	// A board gone quiet: the last result arrived three days ago.
	if _, err := srv.db.Exec(`INSERT INTO activity_log (at, actor_kind, action, subject_type) VALUES (?, 'system', ?, 'result')`,
		now.Add(-72*time.Hour).UTC(), store.ActionResultCreated); err != nil {
		t.Fatalf("seed an old result: %v", err)
	}
	if !strings.Contains(notifsOf(t, srv, "/today", cookie), "The board has gone quiet") {
		t.Error("a board with no result for three days is not listed")
	}

	// A bridge that has stopped is the worst of them, and listed first.
	srv.SetBridge(fakeBridge{alive: false, reason: "the bridge stopped"})
	menu = notifsOf(t, srv, "/today", cookie)
	if !strings.Contains(menu, `class="avatar-badge num bad"`) {
		t.Error("a stopped bridge does not colour the badge as broken")
	}
	down, quiet, waiting := strings.Index(menu, "Signal bridge not running"), strings.Index(menu, "The board has gone quiet"), strings.Index(menu, "1 result waiting")
	if down < 0 || quiet < down || waiting < quiet {
		t.Errorf("the list is not worst first: down at %d, quiet at %d, waiting at %d", down, quiet, waiting)
	}
	if !strings.Contains(menu, ">3</span>") {
		t.Error("the figure is not the number of things listed")
	}
	if strings.Contains(notifsOf(t, srv, "/today", member), "bridge") {
		t.Error("a member is told about the bridge")
	}
}

// An admin is told when a player enters or changes their own result, with
// what it was and is. Opening the activity log is what marks it read — for
// that admin, and on that very page — and an admin's own corrections are
// not news to anybody.
func TestNotificationsTellAnAdminWhatAPlayerChanged(t *testing.T) {
	t.Parallel()

	srv, admin, adminCookie, _ := dayFixture(t)
	n := currentPuzzle() - 2
	_, harda := playerSession(t, srv, admin, "harda")
	_, nova := playerSession(t, srv, admin, "nova")
	second, err := store.CreateUser(context.Background(), srv.db, store.AdminActor(admin.ID), "second@example.tld", "hash", true)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	secondCookie := signIn(t, srv, second.ID)

	// An admin's own correction first: nothing to tell.
	form := url.Values{"way": {wayHand}, "score": {"6"}, "replace": {strconv.Itoa(n)}}
	if rec := postDay(t, srv, dayPath(n, "/thin"), form, adminCookie); rec.Code != http.StatusSeeOther {
		t.Fatalf("the admin's correction = %d", rec.Code)
	}
	if strings.Contains(notifsOf(t, srv, "/today", adminCookie), "a result") {
		t.Error("an admin's own correction is listed")
	}

	form = url.Values{"way": {wayHand}, "score": {"4"}, "hard": {"1"}, "replace": {strconv.Itoa(n)}}
	if rec := postDay(t, srv, dayPath(n, "/harda"), form, harda); rec.Code != http.StatusSeeOther {
		t.Fatalf("the player's correction = %d", rec.Code)
	}
	if rec := postDay(t, srv, dayPath(n, "/nova"), url.Values{"way": {wayHand}, "score": {"2"}}, nova); rec.Code != http.StatusSeeOther {
		t.Fatalf("the player's addition = %d", rec.Code)
	}

	menu := notifsOf(t, srv, "/today", adminCookie)
	for _, want := range []string{"Harda changed a result", "3/6* is now 4/6*", "Nova added a result", ": 2/6",
		`href="/admin/activity?kind=results"`, ">2</span>"} {
		if !strings.Contains(menu, want) {
			t.Errorf("the menu has no %q", want)
		}
	}
	if strings.Contains(notifsOf(t, srv, "/today", harda), "a result") {
		t.Error("a player is told about players' changes")
	}

	// Opening the log reads them, and the menu on that page already says so.
	if strings.Contains(notifsOf(t, srv, "/admin/activity?kind=results", adminCookie), "a result") {
		t.Error("the menu on the activity log still lists what the page is showing")
	}
	if strings.Contains(notifsOf(t, srv, "/today", adminCookie), "a result") {
		t.Error("the changes are still listed after the log was opened")
	}
	// Read by one admin is not read by another.
	if !strings.Contains(notifsOf(t, srv, "/today", secondCookie), "Harda changed a result") {
		t.Error("one admin opening the log marked the changes read for another")
	}
}

// Past a few, players' changes are counted rather than listed.
func TestNotificationsCountWhatTheyDoNotList(t *testing.T) {
	t.Parallel()

	srv, admin, adminCookie, _ := dayFixture(t)
	_, nova := playerSession(t, srv, admin, "nova")
	for i := 1; i <= 5; i++ {
		n := currentPuzzle() - i
		if rec := postDay(t, srv, dayPath(n, "/nova"), url.Values{"way": {wayHand}, "score": {"3"}}, nova); rec.Code != http.StatusSeeOther {
			t.Fatalf("addition %d = %d", i, rec.Code)
		}
	}
	menu := notifsOf(t, srv, "/today", adminCookie)
	if got := strings.Count(menu, "Nova added a result"); got != playerChangesShown {
		t.Errorf("the menu lists %d changes, want %d", got, playerChangesShown)
	}
	if !strings.Contains(menu, "2 more changes by players") {
		t.Error("the menu does not count the changes it does not list")
	}
}
