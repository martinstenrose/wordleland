package web

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/martinstenrose/wordleland/internal/store"
)

// A stranger reaching /privacy gets it in the frame they came from: the
// sign-in page's, with no bar. The application's bar had nothing for them —
// every view in it needs a session and bounces back to login — so what it
// drew was a wordmark, a sign-in button, and on a wide window the page's
// name a second time beside the logo.
func TestPrivacyPageForAStranger(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	seedBoard(t, srv)

	body := fetchAs(t, srv, "/privacy", nil).Body.String()
	if !strings.Contains(body, `class="auth-frame"`) {
		t.Fatal("an anonymous visitor does not get the sign-in frame")
	}
	if strings.Contains(body, `class="topbar`) || strings.Contains(body, `class="bar-home"`) {
		t.Error("an anonymous visitor is shown the application's bar")
	}
	if strings.Contains(body, `href="/today"`) {
		t.Error("an anonymous visitor is linked to Today, which requires a session")
	}
	if !strings.Contains(body, `<a class="privacy-back" href="/">`) {
		t.Error("no way back to sign-in for an anonymous visitor")
	}
	if strings.Contains(body, `action="/logout"`) {
		t.Error("an anonymous visitor is offered the account menu")
	}
	// The text is the same one a member reads.
	if !strings.Contains(body, `class="privacy-row"`) || strings.Count(body, `class="privacy-q"`) != 5 {
		t.Error("the signed-out notice does not carry the five questions")
	}
}

// A signed-in reader gets the same chrome as everywhere else: the view
// pills work because a session exists to carry them, and the account menu
// names them.
func TestPrivacyPageForASignedInReader(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	seedBoard(t, srv)
	admin, _ := store.UserByEmail(context.Background(), srv.db, "admin@example.tld")

	body := fetchAs(t, srv, "/privacy", signIn(t, srv, admin.ID)).Body.String()
	if !strings.Contains(body, `href="/today"`) {
		t.Error("a signed-in reader lost the view pills")
	}
	if !strings.Contains(body, `<a class="bar-home" href="/today"`) {
		t.Error("the signed-in brand link does not lead to Today")
	}
	if !strings.Contains(body, "account-menu") {
		t.Error("a signed-in reader has no account menu")
	}
}

// A reader who came in by the share link and opened the privacy notice
// stays in the share view: its views, its search, and a wordmark back to
// the shared Today. /privacy would have put them in the signed-out chrome,
// with no search and a wordmark that leads to a sign-in page they have no
// account for.
func TestPrivacyPageUnderTheShareLink(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	seedBoard(t, srv)
	slug, _, _ := store.EnsureShareSlug(context.Background(), srv.db)
	prefix := "/share/" + slug

	if body := fetchAs(t, srv, prefix+"/", nil).Body.String(); !strings.Contains(body, `href="`+prefix+`/privacy"`) {
		t.Error("the shared Today does not link to the share view's privacy notice")
	}

	res := fetchAs(t, srv, prefix+"/privacy", nil)
	if res.Code != http.StatusOK {
		t.Fatalf("GET %s/privacy = %d, want 200", prefix, res.Code)
	}
	body := res.Body.String()
	if !strings.Contains(body, `<a class="bar-home" href="`+prefix+`/"`) {
		t.Error("the brand does not lead back to the shared Today")
	}
	if !strings.Contains(body, `<a class="bar-search glass" href="`+prefix+`/search"`) {
		t.Error("no search control under the share link")
	}
	if !strings.Contains(body, `href="`+prefix+`/board"`) {
		t.Error("the share view's views are missing")
	}
	// Not href="/": the guest menu's sign-in button is on every share page,
	// deliberately. The wordmark is what must not lead there.
	for _, leak := range []string{`href="/today"`, `href="/privacy"`, `action="/logout"`} {
		if strings.Contains(body, leak) {
			t.Errorf("the shared privacy notice links out of the share view: %s", leak)
		}
	}
}

func TestPrivacyPageIsPublic(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	seedBoard(t, srv)

	if got := fetchAs(t, srv, "/privacy", nil).Code; got != http.StatusOK {
		t.Errorf("GET /privacy with no session = %d, want 200", got)
	}
}
