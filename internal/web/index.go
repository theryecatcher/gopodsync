package web

import (
	"net/http"

	"github.com/theryecatcher/gopodsync/internal/auth"
)

func (s *Server) canRegister(r *http.Request) bool {
	if s.cfg.DisablePasswordLogin {
		return false
	}
	if s.cfg.EnableSubscriptions {
		return true
	}
	n, err := s.auth.Users.Count(r.Context())
	return err == nil && n == 0
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if u == nil {
		s.render(w, r, http.StatusOK, "index", struct{ CanRegister bool }{s.canRegister(r)})
		return
	}
	list, err := s.subs.ListForUser(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "home", struct {
		Subscriptions int
		SyncURL       string
	}{len(list), s.cfg.ResolveBaseURL(r)})
}

// toggleToken enables or disables the gPodder desktop username.
func (s *Server) toggleToken(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	token := ""
	if r.PostFormValue("token") == "enable" {
		token = auth.RandomHex(5)
	}
	if err := s.auth.Users.SetToken(r.Context(), u.ID, token); err != nil {
		s.fail(w, r, err)
		return
	}
	s.redirect(w, r, "")
}

// fail logs an unexpected error and shows a generic error page.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "page failed", "route", requestRoute(r), "err", err)
	s.renderError(w, r, http.StatusInternalServerError, "Something went wrong.")
}
