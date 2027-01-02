package web

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/martinstenrose/wordleland/internal/auth"
	"github.com/martinstenrose/wordleland/internal/picture"
	"github.com/martinstenrose/wordleland/internal/store"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatalf("encode: %v", err)
	}
	return b.Bytes()
}

// pictureUpload builds the upload form's request. A nil file leaves the field
// out.
func pictureUpload(t *testing.T, srv *Server, file []byte, session *http.Cookie) *http.Request {
	t.Helper()
	token, cookies := getCSRF(t, srv, "/settings", []*http.Cookie{session})

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField(csrfFieldName, token)
	if file != nil {
		part, err := form.CreateFormFile(pictureField, "me.png")
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		_, _ = part.Write(file)
	}
	_ = form.Close()

	req := httptest.NewRequest(http.MethodPost, "/settings/picture", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.RemoteAddr = clientAddr(t)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return req
}

func serve(srv *Server, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

// redirected is the page a form sent the reader to.
func redirected(t *testing.T, srv *Server, rec *httptest.ResponseRecorder, session *http.Cookie) string {
	t.Helper()
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("= %d, want a redirect; body:\n%s", rec.Code, rec.Body.String())
	}
	page, _, _ := strings.Cut(rec.Header().Get("Location"), "#")
	return fetchAs(t, srv, page, session).Body.String()
}

func pictureReader(t *testing.T, srv *Server) (store.User, *http.Cookie) {
	t.Helper()
	return settingsUser(t, srv, "reader@example.tld", "correct horse battery staple", false)
}

func wantNoPicture(t *testing.T, srv *Server, user store.User) {
	t.Helper()
	if _, err := store.UserPicture(context.Background(), srv.db, user.ID); !errors.Is(err, store.ErrPictureNotFound) {
		t.Errorf("a picture was stored: %v", err)
	}
}

func TestPictureUploadServeAndRemove(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	user, session := pictureReader(t, srv)

	before := fetchAs(t, srv, "/settings", session).Body.String()
	for _, want := range []string{"Your initial is shown now.", `href="/settings?picture=upload"`, `href="/settings?picture=gravatar"`} {
		if !strings.Contains(before, want) {
			t.Errorf("settings without a picture lacks %q", want)
		}
	}
	if form := fetchAs(t, srv, "/settings?picture=upload", session).Body.String(); !strings.Contains(form, `enctype="multipart/form-data"`) {
		t.Error("the upload form does not send files")
	}

	body := redirected(t, srv, serve(srv, pictureUpload(t, srv, testPNG(t, 20, 20), session)), session)
	got, err := store.UserPicture(context.Background(), srv.db, user.ID)
	if err != nil || got.Source != store.PictureUpload {
		t.Fatalf("UserPicture = %+v, %v", got, err)
	}
	path := "/pictures/" + got.Key
	// The card, the bar and the account menu.
	if n := strings.Count(body, `src="`+path+`"`); n != 3 {
		t.Errorf("the page draws the picture %d times, want 3", n)
	}
	for _, want := range []string{"Picture saved.", "Uploaded by you.", `action="/settings/picture/remove"`} {
		if !strings.Contains(body, want) {
			t.Errorf("settings with a picture lacks %q", want)
		}
	}

	served := fetchAs(t, srv, path, session)
	if served.Code != http.StatusOK || served.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("serve = %d %q", served.Code, served.Header().Get("Content-Type"))
	}
	if cc := served.Header().Get("Cache-Control"); !strings.HasPrefix(cc, "private") {
		t.Errorf("Cache-Control = %q, want private", cc)
	}
	if _, _, err := image.Decode(served.Body); err != nil {
		t.Errorf("what is served is not a picture: %v", err)
	}
	if anonymous := fetchAs(t, srv, path, nil); anonymous.Code == http.StatusOK {
		t.Error("the picture is served without a sign-in")
	}

	body = redirected(t, srv, postSettings(t, srv, "/settings/picture/remove", url.Values{}, session), session)
	if !strings.Contains(body, "Picture removed.") || strings.Contains(body, path) {
		t.Error("settings still shows the picture that was removed")
	}
	if gone := fetchAs(t, srv, path, session); gone.Code != http.StatusNotFound {
		t.Errorf("after removal = %d, want 404", gone.Code)
	}
}

func TestPictureThatIsNotSquareAsksWhichPart(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		w, h    int
		cuts    []string
		checked string
	}{
		{"tall", 30, 60, []string{"top", "middle", "bottom"}, "top"},
		{"wide", 60, 30, []string{"left", "middle", "right"}, "middle"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := testServer(t)
			user, session := pictureReader(t, srv)

			body := redirected(t, srv, serve(srv, pictureUpload(t, srv, testPNG(t, tc.w, tc.h), session)), session)
			wantNoPicture(t, srv, user)
			for _, cut := range tc.cuts {
				if !strings.Contains(body, `value="`+cut+`"`) {
					t.Errorf("the page does not offer %q", cut)
				}
				preview := fetchAs(t, srv, "/settings/picture/cuts/"+cut, session)
				if preview.Code != http.StatusOK || preview.Header().Get("Cache-Control") != "no-store" {
					t.Errorf("%s = %d, %q", cut, preview.Code, preview.Header().Get("Cache-Control"))
				}
			}
			if strings.Count(body, " checked>") != 1 || !strings.Contains(body, `value="`+tc.checked+`" checked>`) {
				t.Errorf("%q is not the one picked beforehand", tc.checked)
			}
			_, stranger := settingsUser(t, srv, "other@example.tld", "correct horse battery staple", false)
			if rec := fetchAs(t, srv, "/settings/picture/cuts/middle", stranger); rec.Code != http.StatusNotFound {
				t.Errorf("another login reads the cut: %d", rec.Code)
			}

			pick := url.Values{"cut": {tc.cuts[2]}}
			if body := redirected(t, srv, postSettings(t, srv, "/settings/picture/cut", pick, session), session); !strings.Contains(body, "Picture saved.") {
				t.Error("picking a cut did not save it")
			}
			// Sent twice, or from a page left open: back to the upload form.
			rec := postSettings(t, srv, "/settings/picture/cut", pick, session)
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "waited too long") ||
				!strings.Contains(rec.Body.String(), `type="file"`) {
				t.Errorf("a cut that is gone = %d", rec.Code)
			}
		})
	}
}

func TestPictureUploadRefusals(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		file []byte
		code int
		want string
	}{
		{"no file", nil, http.StatusUnprocessableEntity, "No file was chosen."},
		{"empty file", []byte{}, http.StatusUnprocessableEntity, "No file was chosen."},
		{"not a picture", []byte("<svg/>"), http.StatusUnprocessableEntity, "could not be read as a picture"},
		// Just over: the whole body still fits, and the picture does not.
		{"over the limit", make([]byte, picture.MaxBytes+1), http.StatusUnprocessableEntity, "larger than 10 MB"},
		// Far over: cut off mid-body, token or no token.
		{"body cut off", make([]byte, picture.MaxBytes+1<<20), http.StatusRequestEntityTooLarge, "larger than 10 MB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := testServer(t)
			user, session := pictureReader(t, srv)

			rec := serve(srv, pictureUpload(t, srv, tc.file, session))
			body := rec.Body.String()
			if rec.Code != tc.code || !strings.Contains(body, tc.want) {
				t.Errorf("= %d, want %d saying %q", rec.Code, tc.code, tc.want)
			}
			if !strings.Contains(body, `type="file"`) {
				t.Error("the form did not stay open")
			}
			wantNoPicture(t, srv, user)
		})
	}
}

func TestPictureUploadRequiresCSRF(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	user, session := pictureReader(t, srv)
	req := pictureUpload(t, srv, testPNG(t, 20, 20), session)
	req.Header.Del("Cookie")
	req.AddCookie(session)

	if rec := serve(srv, req); rec.Code == http.StatusSeeOther {
		t.Error("an upload without the token's cookie was accepted")
	}
	wantNoPicture(t, srv, user)
}

func TestPictureChangesAreRateLimited(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	_, session := pictureReader(t, srv)
	for range auth.DefaultMaxAttempts {
		serve(srv, pictureUpload(t, srv, []byte("no"), session))
	}
	if rec := serve(srv, pictureUpload(t, srv, testPNG(t, 20, 20), session)); rec.Code != http.StatusTooManyRequests {
		t.Errorf("= %d, want 429", rec.Code)
	}
}

// A phone on a poor connection outlasts the timeouts pages are served under.
func TestASlowPictureUploadIsNotCutOff(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	_, session := pictureReader(t, srv)
	built := pictureUpload(t, srv, testPNG(t, 20, 20), session)
	body, _ := io.ReadAll(built.Body)

	const timeout = 200 * time.Millisecond
	ts := httptest.NewUnstartedServer(srv.Handler())
	ts.Config.ReadTimeout, ts.Config.WriteTimeout = timeout, timeout
	ts.Start()
	t.Cleanup(ts.Close)

	reader, writer := io.Pipe()
	go func() {
		_, _ = writer.Write(body[:len(body)/2])
		time.Sleep(2 * timeout)
		_, _ = writer.Write(body[len(body)/2:])
		_ = writer.Close()
	}()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/settings/picture", reader)
	req.Header = built.Header
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		t.Errorf("slow upload = %d, want 303", res.StatusCode)
	}
}

func TestGravatarIsFetchedOnlyWhenAsked(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	file, asked := testPNG(t, 20, 20), 0
	var status int
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.WriteHeader(status)
		_, _ = w.Write(file)
	}))
	t.Cleanup(remote.Close)
	srv.gravatar = picture.NewGravatar(remote.URL)

	user, session := pictureReader(t, srv)
	explained := fetchAs(t, srv, "/settings?picture=gravatar", session).Body.String()
	if !strings.Contains(explained, "fingerprint of your address") || !strings.Contains(explained, user.Email) {
		t.Error("the page does not say what is sent, or for which address")
	}
	if asked != 0 {
		t.Fatal("Gravatar was asked before the button was pressed")
	}

	for _, tc := range []struct {
		status int
		want   string
	}{
		{http.StatusNotFound, "Gravatar has no picture for reader@example.tld."},
		{http.StatusBadGateway, "Gravatar did not answer."},
	} {
		status = tc.status
		rec := postSettings(t, srv, "/settings/gravatar", url.Values{}, session)
		if body := rec.Body.String(); rec.Code != http.StatusUnprocessableEntity ||
			!strings.Contains(body, tc.want) || !strings.Contains(body, "Try again</button>") {
			t.Errorf("gravatar %d = %d, want 422 saying %q", tc.status, rec.Code, tc.want)
		}
	}

	status = http.StatusOK
	body := redirected(t, srv, postSettings(t, srv, "/settings/gravatar", url.Values{}, session), session)
	now := time.Now()
	for _, want := range []string{"From Gravatar, fetched ", now.Format("January 2006") + ".", "Fetch again"} {
		if !strings.Contains(body, want) {
			t.Errorf("settings with a Gravatar lacks %q", want)
		}
	}
}

// A player is drawn with their login's picture to those signed in. A visitor
// on the share link sees the initial, and no address of a picture.
func TestAPlayersPictureStaysOffTheShareLink(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	srv := testServer(t)
	seedBoard(t, srv)
	user, session := pictureReader(t, srv)
	player, err := store.PlayerBySlug(ctx, srv.db, "harda")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.LinkPlayer(ctx, srv.db, store.SystemActor(), player.ID, &user.ID); err != nil {
		t.Fatal(err)
	}
	// One letter for one person: in the settings as on their own page, and not
	// the address's.
	if body := fetchAs(t, srv, "/settings", session).Body.String(); !strings.Contains(body, `<span class="avatar lg" aria-hidden="true">H</span>`) {
		t.Error("the settings do not draw the player's initial")
	}
	if err := store.SetPicture(ctx, srv.db, store.SystemActor(), user.ID, store.PictureUpload, "image/png", testPNG(t, 20, 20)); err != nil {
		t.Fatal(err)
	}
	slug, _, err := store.EnsureShareSlug(ctx, srv.db)
	if err != nil {
		t.Fatal(err)
	}

	const initial = `<span class="avatar xl" aria-hidden="true">H</span>`
	if body := fetchAs(t, srv, "/players/harda", session).Body.String(); !strings.Contains(body, `<span class="avatar xl" aria-hidden="true"><img src="/pictures/`) {
		t.Error("the player's page does not draw their picture")
	}
	// Signed in or not: the page is the shared one either way.
	for _, c := range []*http.Cookie{nil, session} {
		body := fetchAs(t, srv, "/share/"+slug+"/players/harda", c).Body.String()
		if strings.Contains(body, "/pictures/") || !strings.Contains(body, initial) {
			t.Error("the shared page does not draw the initial alone")
		}
	}
}

func TestAnAdminCanRemoveAPicture(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	srv := testServer(t)
	seedBoard(t, srv)
	admin, _ := store.UserByEmail(ctx, srv.db, "admin@example.tld")
	session := signIn(t, srv, admin.ID)
	user, readerSession := pictureReader(t, srv)
	player, _ := store.PlayerBySlug(ctx, srv.db, "harda")
	if _, err := store.LinkPlayer(ctx, srv.db, store.AdminActor(admin.ID), player.ID, &user.ID); err != nil {
		t.Fatal(err)
	}

	const path = "/admin/players/harda/picture/remove"
	if body := fetchAs(t, srv, "/admin/players/harda", session).Body.String(); strings.Contains(body, path) {
		t.Error("removal is offered where there is no picture")
	}
	if err := store.SetPicture(ctx, srv.db, store.PlayerActor(user.ID), user.ID, store.PictureUpload, "image/png", testPNG(t, 20, 20)); err != nil {
		t.Fatal(err)
	}
	body := fetchAs(t, srv, "/admin/players/harda", session).Body.String()
	// The roster's row and the editor's head.
	if !strings.Contains(body, path) || strings.Count(body, `<img src="/pictures/`) != 2 {
		t.Error("the editor does not show the picture and offer to remove it")
	}

	if rec := postSettings(t, srv, path, url.Values{}, readerSession); rec.Code != http.StatusNotFound {
		t.Errorf("a player removing it through the admin area = %d, want 404", rec.Code)
	}
	if body := redirected(t, srv, postSettings(t, srv, path, url.Values{}, session), session); !strings.Contains(body, "Picture removed.") {
		t.Error("the page does not say the picture was removed")
	}
	wantNoPicture(t, srv, user)
	if log := fetchAs(t, srv, "/admin/activity", session).Body.String(); !strings.Contains(log, "Picture removed") {
		t.Error("the activity log does not show the removal")
	}
}

func TestPrivacySaysWhatHappensToPictures(t *testing.T) {
	t.Parallel()

	srv := testServer(t)
	for lang, want := range map[string][]string{
		"en": {"A picture, if you choose to add one. Only people who are signed in can see it.", "If you choose Gravatar, this server sends it a fingerprint"},
		"sv": {"En bild, om du väljer att lägga till en. Bara den som är inloggad kan se den.", "Om du väljer Gravatar skickar den här servern ett fingeravtryck"},
	} {
		body := fetchAs(t, srv, "/privacy?lang="+lang, nil).Body.String()
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: the privacy page lacks %q", lang, w)
			}
		}
	}
}
