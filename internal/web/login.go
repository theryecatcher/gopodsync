package web

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/theryecatcher/gopodsync/internal/api"
	"github.com/theryecatcher/gopodsync/internal/auth"
)

type loginData struct {
	Error string
	Token string
	Login string
	// OIDC is the provider name for the sign in button, empty when unset.
	OIDC        string
	Password    bool
	CanRegister bool
}

func (s *Server) loginData(r *http.Request, d loginData) loginData {
	if s.oidc != nil {
		d.OIDC = s.cfg.OIDCName
	}
	d.Password = !s.cfg.DisablePasswordLogin
	d.CanRegister = s.canRegister(r)
	return d
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if currentUser(r) != nil && token == "" {
		s.redirect(w, r, "")
		return
	}
	s.render(w, r, http.StatusOK, "login", s.loginData(r, loginData{Token: token}))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	token := r.PostFormValue("token")
	u := currentUser(r)

	if u == nil {
		if s.cfg.DisablePasswordLogin {
			s.renderError(w, r, http.StatusForbidden, "Password login is disabled.")
			return
		}
		name := r.PostFormValue("login")
		var err error
		u, err = s.auth.Password(r, name, r.PostFormValue("password"))
		var ae *auth.Error
		if errors.As(err, &ae) {
			s.render(w, r, ae.Code, "login", s.loginData(r, loginData{Error: ae.Message, Token: token, Login: name}))
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		sess, err := s.auth.Sessions.Create(r.Context(), auth.KindWeb, u.ID, nil)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		auth.SetCookie(w, sess, s.base, s.cfg.SecureCookies(r))
		// Logging in is not consent: someone else may have started this flow
		// and sent the link. Show the Allow screen first.
		if token != "" {
			s.redirect(w, r, "login?token="+url.QueryEscape(token))
			return
		}
	}
	if token == "" || r.PostFormValue("allow") == "" {
		s.redirect(w, r, "")
		return
	}
	err := s.api.CompleteLoginFlow(r.Context(), token, u)
	if errors.Is(err, api.ErrNoLoginFlow) {
		s.renderError(w, r, http.StatusNotFound, "This login request expired. Start again from your app.")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "linked", nil)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if sess := currentSession(r); sess != nil {
		if err := s.auth.Sessions.Destroy(r.Context(), sess.ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	auth.ClearCookie(w, s.base, s.cfg.SecureCookies(r))
	s.redirect(w, r, "")
}
