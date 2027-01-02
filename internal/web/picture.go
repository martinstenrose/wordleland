package web

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/martinstenrose/wordleland/internal/picture"
	"github.com/martinstenrose/wordleland/internal/store"
)

// pictureField is the file input's name on the upload form, which posts as
// multipart/form-data.
const pictureField = "picture"

// pictureUploadTime is how long an upload may take. The server's own timeouts
// are set for pages, and a photo from a phone on a poor connection is not
// done in thirty seconds.
const pictureUploadTime = 2 * time.Minute

// The forms the profile card's picture opens, named in ?picture=. Each is a
// page of its own rather than something script unfolds.
const (
	pictureFormUpload   = "upload"
	pictureFormCut      = "cut"
	pictureFormGravatar = "gravatar"
)

// settingsPicture is the picture at the top of the profile card.
type settingsPicture struct {
	// Href is the picture in use, "" while it is the initial, and Status
	// says which and where it came from.
	Href         string
	Status       string
	FromGravatar bool

	// Open is the form showing, "" for the buttons that lead to one, and
	// Error what went wrong the last time it was sent.
	Open  string
	Error string

	Cuts []settingsCut
}

// settingsCut is one of the squares an upload could become.
type settingsCut struct {
	Name  string
	Label string
	Href  string
	On    bool
}

// pictureHref is where a picture is served, or "" for no picture.
func pictureHref(key string) string {
	if key == "" {
		return ""
	}
	return "/pictures/" + key
}

// initialOf is the letter a player is drawn with while they have no picture.
func initialOf(name string) string {
	for _, r := range name {
		return strings.ToUpper(string(r))
	}
	return ""
}

// settingsPictureFor reads the picture part of the profile card, with one of
// its forms open or none.
func (s *Server) settingsPictureFor(r *http.Request, t translator, user store.User, open string) settingsPicture {
	p := settingsPicture{Status: t.T("settings.picture.initial")}

	current, err := store.UserPicture(r.Context(), s.db, user.ID)
	switch {
	case err == nil:
		p.Href = pictureHref(current.Key)
		p.Status = t.T("settings.picture.uploaded")
		if current.Source == store.PictureGravatar {
			p.FromGravatar = true
			p.Status = t.T("settings.picture.fetched", dayMonthYear(t, current.UpdatedAt.Local()))
		}
	case !errors.Is(err, store.ErrPictureNotFound):
		s.logger.Error("read picture", "error", err)
	}

	switch open {
	case pictureFormUpload, pictureFormGravatar:
		p.Open = open
	case pictureFormCut:
		names, err := store.PictureCutNames(r.Context(), s.db, user.ID)
		if err != nil {
			s.logger.Error("list picture cuts", "error", err)
		}
		// None waiting: an old address, or an hour gone by.
		if len(names) == 0 {
			p.Open = pictureFormUpload
			break
		}
		p.Open = pictureFormCut
		for _, name := range names {
			p.Cuts = append(p.Cuts, settingsCut{
				Name:  name,
				Label: t.T("settings.picture.cut." + name),
				Href:  "/settings/picture/cuts/" + name,
				// The top of a tall picture, since that is where
				// faces are, and the middle of a wide one.
				On: name == picture.Top || name == picture.Middle && names[0] == picture.Left,
			})
		}
	}
	return p
}

// renderPictureForm sends one of the picture's forms back with what went
// wrong over it. The picture in use stays as it was.
func (s *Server) renderPictureForm(w http.ResponseWriter, r *http.Request, user store.User, open, errKey string, status int) {
	s.renderSettingsStatus(w, r, user, "", "", settingsForm{}, status, func(p *settingsPage) {
		p.Picture = s.settingsPictureFor(r, p.T, user, open)
		p.Picture.Error = p.T.T(errKey)
		if errKey == "settings.picture.error.noGravatar" {
			p.Picture.Error = p.T.T(errKey, user.Email)
		}
	})
}

// handlePicture serves a picture by its key, to anyone signed in. Not under
// the share link: a reader there is anonymous.
//
// The key is a hash of the picture, so what an address holds never changes.
// Private, since a shared cache would serve it past the sign-in.
func (s *Server) handlePicture(w http.ResponseWriter, r *http.Request) {
	contentType, image, err := store.PictureImage(r.Context(), s.db, r.PathValue("key"))
	s.servePicture(w, r, contentType, image, "private, max-age=31536000, immutable", err)
}

// handleSettingsPictureCut serves one of the reader's own waiting cuts. The
// next upload's cuts have the same addresses, so nothing may keep these.
func (s *Server) handleSettingsPictureCut(w http.ResponseWriter, r *http.Request) {
	user, _ := authenticated(r)
	cut, err := store.HeldPictureCut(r.Context(), s.db, user.ID, r.PathValue("name"))
	s.servePicture(w, r, cut.ContentType, cut.Image, "no-store", err)
}

func (s *Server) servePicture(w http.ResponseWriter, r *http.Request, contentType string, image []byte, caching string, err error) {
	if errors.Is(err, store.ErrPictureNotFound) {
		s.renderError(w, r, http.StatusNotFound)
		return
	}
	if err != nil {
		s.logger.Error("read picture", "error", err)
		s.renderError(w, r, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(image)))
	w.Header().Set("Cache-Control", caching)
	_, _ = w.Write(image)
}

// handleSettingsPictureUpload takes an uploaded picture: into use if it is
// square, and on to choosing a cut of it if not.
func (s *Server) handleSettingsPictureUpload(w http.ResponseWriter, r *http.Request) {
	// Both, because the write deadline is counted from the request's headers
	// too. Not every ResponseWriter has them, and one without keeps the
	// server's own.
	deadline := time.Now().Add(pictureUploadTime)
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)

	// Parsed here, ahead of settingsSubmit: its token is a field of this
	// body, and a body cut off at the limit would read as an expired form.
	// The room over MaxBytes is for the rest of the form. Given the whole
	// limit as memory, so nothing is spooled to disk.
	const limit = picture.MaxBytes + 64<<10
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseMultipartForm(limit); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			user, _ := authenticated(r)
			s.renderPictureForm(w, r, user, pictureFormUpload, "settings.picture.error.tooLarge",
				http.StatusRequestEntityTooLarge)
			return
		}
		s.renderError(w, r, http.StatusBadRequest)
		return
	}
	user, ok := s.settingsSubmit(w, r)
	if !ok || !s.pictureAllowed(w, r, user, pictureFormUpload) {
		return
	}

	var data []byte
	file, _, err := r.FormFile(pictureField)
	if err == nil {
		defer file.Close()
		data, err = io.ReadAll(file)
	}
	// An empty file is what a browser sends for a form with none chosen.
	if err != nil || len(data) == 0 {
		s.renderPictureForm(w, r, user, pictureFormUpload, "settings.picture.error.missing",
			http.StatusUnprocessableEntity)
		return
	}

	cuts, err := picture.Cuts(data)
	switch {
	case err != nil:
	case len(cuts) == 1:
		err = store.SetPicture(r.Context(), s.db, store.PlayerActor(user.ID), user.ID,
			store.PictureUpload, cuts[0].ContentType, cuts[0].Data)
	default:
		held := make([]store.PictureCut, len(cuts))
		for i, c := range cuts {
			held[i] = store.PictureCut{Name: c.Name, ContentType: c.ContentType, Image: c.Data}
		}
		err = store.HoldPictureCuts(r.Context(), s.db, user.ID, held)
	}
	if err != nil {
		key := "settings.error.failed"
		switch {
		case errors.Is(err, picture.ErrTooLarge):
			key = "settings.picture.error.tooLarge"
		case errors.Is(err, picture.ErrTooManyPixels):
			key = "settings.picture.error.tooManyPixels"
		case errors.Is(err, picture.ErrFormat):
			key = "settings.picture.error.format"
		default:
			s.logger.Error("store uploaded picture", "error", err)
		}
		s.renderPictureForm(w, r, user, pictureFormUpload, key, http.StatusUnprocessableEntity)
		return
	}
	if len(cuts) > 1 {
		http.Redirect(w, r, "/settings?picture="+pictureFormCut, http.StatusSeeOther)
		return
	}
	settingsPictureRedirect(w, r, "picture")
}

// handleSettingsPicturePick makes the cut chosen of an upload the picture.
func (s *Server) handleSettingsPicturePick(w http.ResponseWriter, r *http.Request) {
	user, ok := s.settingsSubmit(w, r)
	if !ok {
		return
	}
	err := store.PickPictureCut(r.Context(), s.db, store.PlayerActor(user.ID), user.ID, r.PostFormValue("cut"))
	if errors.Is(err, store.ErrPictureNotFound) {
		// Most likely gone: the page was left open too long.
		s.renderPictureForm(w, r, user, pictureFormCut, "settings.picture.error.gone", http.StatusUnprocessableEntity)
		return
	}
	if err != nil {
		s.logger.Error("pick picture cut", "error", err)
		s.renderPictureForm(w, r, user, pictureFormCut, "settings.error.failed", http.StatusUnprocessableEntity)
		return
	}
	settingsPictureRedirect(w, r, "picture")
}

// handleSettingsGravatar takes a copy of the picture Gravatar has for the
// account's address. Asking again takes a fresh one.
func (s *Server) handleSettingsGravatar(w http.ResponseWriter, r *http.Request) {
	user, ok := s.settingsSubmit(w, r)
	if !ok || !s.pictureAllowed(w, r, user, pictureFormGravatar) {
		return
	}
	got, err := s.gravatar.Fetch(r.Context(), user.Email)
	if err != nil {
		key := "settings.picture.error.noAnswer"
		if errors.Is(err, picture.ErrNoGravatar) {
			key = "settings.picture.error.noGravatar"
		} else {
			s.logger.Error("fetch gravatar", "error", err)
		}
		s.renderPictureForm(w, r, user, pictureFormGravatar, key, http.StatusUnprocessableEntity)
		return
	}
	if err := store.SetPicture(r.Context(), s.db, store.PlayerActor(user.ID), user.ID,
		store.PictureGravatar, got.ContentType, got.Data); err != nil {
		s.logger.Error("store gravatar", "error", err)
		s.renderPictureForm(w, r, user, pictureFormGravatar, "settings.error.failed", http.StatusUnprocessableEntity)
		return
	}
	settingsPictureRedirect(w, r, "picture")
}

// handleSettingsPictureRemove goes back to the initial. It asks nothing
// first: the same picture can be added again.
func (s *Server) handleSettingsPictureRemove(w http.ResponseWriter, r *http.Request) {
	user, ok := s.settingsSubmit(w, r)
	if !ok {
		return
	}
	if err := store.RemovePicture(r.Context(), s.db, store.PlayerActor(user.ID), user.ID); err != nil {
		s.logger.Error("remove picture", "error", err)
		s.renderSettings(w, r, user, "", "settings.error.failed", settingsForm{})
		return
	}
	settingsPictureRedirect(w, r, "picture-removed")
}

// handleAdminPictureRemove takes the picture off a player's login. An admin
// can remove one and not replace it: what somebody looks like is theirs to
// say.
func (s *Server) handleAdminPictureRemove(w http.ResponseWriter, r *http.Request) {
	player, actor, ok := s.playerAction(w, r)
	if !ok {
		return
	}
	if player.UserID != nil {
		if err := store.RemovePicture(r.Context(), s.db, actor, *player.UserID); err != nil {
			s.logger.Error("remove picture", "error", err)
			s.renderAdminPlayer(w, r, player, "admin.error.failed", formFor(player))
			return
		}
	}
	s.playerRedirect(w, r, player, "pictureRemoved")
}

func settingsPictureRedirect(w http.ResponseWriter, r *http.Request, notice string) {
	http.Redirect(w, r, "/settings?notice="+notice, http.StatusSeeOther)
}

// pictureAllowed limits how often one account may set a picture: each is a
// decode worth a lot of memory or a request to somebody else's server.
func (s *Server) pictureAllowed(w http.ResponseWriter, r *http.Request, user store.User, open string) bool {
	if s.limiter.Allow("picture:user:" + strconv.FormatInt(user.ID, 10)) {
		return true
	}
	s.renderPictureForm(w, r, user, open, "settings.error.tooMany", http.StatusTooManyRequests)
	return false
}
