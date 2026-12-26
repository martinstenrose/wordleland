package web

import "net/http"

// privacyPage is the data for privacy.html.
type privacyPage struct {
	chrome
}

// handlePrivacyPage serves the notice at /privacy. It is linked from the
// footer on every page, so it has to work reached signed in or signed out.
//
// Signed in, it is a page of the application like any other. Signed out it
// is drawn in the sign-in frame it was opened from: the same field of
// tiles, one card, the language in the footer, and a link back. The
// application's bar has nothing in it for a stranger — every view needs a
// session — and a bar emptied down to a wordmark and a sign-in button is
// what signedOutChrome exists to avoid.
func (s *Server) handlePrivacyPage(w http.ResponseWriter, r *http.Request) {
	if _, signedIn := authenticated(r); signedIn {
		s.handlePrivacy(w, r, "", false)
		return
	}
	// No token: the page has no form to protect.
	ch := s.signedOutChrome(w, r, "")
	ch.Page = chromeOpt{Code: "privacy", Label: ch.T.T("footer.privacy"), On: true}
	s.render(w, r, http.StatusOK, "privacy.html", privacyPage{chrome: ch})
}

// handlePrivacy serves the plain-language notice about what this
// installation stores and why, under a prefix: empty for the application,
// the share path for the read-only view. The share view has its own copy
// so a reader who came in by the link keeps its bar — the views, search,
// and a wordmark that leads back to the shared Today rather than to a
// sign-in page they have no account for.
func (s *Server) handlePrivacy(w http.ResponseWriter, r *http.Request, prefix string, readOnly bool) {
	ch := s.newChrome(w, r, prefix, "", readOnly)
	ch.Page = chromeOpt{Code: "privacy", Label: ch.T.T("footer.privacy"), On: true}
	s.render(w, r, http.StatusOK, "privacy.html", privacyPage{chrome: ch})
}
