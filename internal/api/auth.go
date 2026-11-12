package api

import (
	"net/http"
	"strings"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/reqinfo"
)

func (a *API) handleAuth(w http.ResponseWriter, r *http.Request, rt Route) error {
	if r.Method != http.MethodPost {
		return Errorf(http.StatusMethodNotAllowed, "Invalid HTTP method: %s", r.Method)
	}
	switch rt.Rest {
	case "login":
		return a.login(w, r, rt)
	case "logout":
		return a.logout(w, r)
	}
	return Errorf(http.StatusNotFound, "Unknown login action: %s", rt.Rest)
}

// login trades Basic credentials for a session cookie.
func (a *API) login(w http.ResponseWriter, r *http.Request, rt Route) error {
	if _, _, ok := r.BasicAuth(); !ok && !isToken(rt.Username) {
		return Errorf(http.StatusUnauthorized, "No username or password provided")
	}
	res, err := a.auth.Resolve(r, rt.Username)
	if err != nil {
		return err
	}
	reqinfo.SetUser(r, res.User.Name)

	sess, err := a.auth.Sessions.Create(r.Context(), auth.KindAPI, res.User.ID, nil)
	if err != nil {
		return err
	}
	auth.SetCookie(w, sess, a.cfg.BasePath(), a.cfg.SecureCookies(r))
	WriteJSON(w, http.StatusOK, &Error{Code: http.StatusOK, Message: "Logged in!"})
	return nil
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(auth.CookieName); err == nil && c.Value != "" {
		if err := a.auth.Sessions.Destroy(r.Context(), c.Value); err != nil {
			return err
		}
	}
	auth.ClearCookie(w, a.cfg.BasePath(), a.cfg.SecureCookies(r))
	WriteJSON(w, http.StatusOK, &Error{Code: http.StatusOK, Message: "Logged out"})
	return nil
}

func isToken(username string) bool { return strings.Contains(username, "__") }
