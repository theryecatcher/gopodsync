package api

import (
	"net/http"
	"strconv"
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
	if !sameOrigin(r, a.cfg.ResolveBaseURL(r), false) {
		return Errorf(http.StatusForbidden, "Cross site request refused")
	}
	if _, _, ok := r.BasicAuth(); !ok && !isToken(rt.Username) {
		return Errorf(http.StatusUnauthorized, "No username or password provided")
	}
	res, err := a.auth.Resolve(r, rt.Username)
	if err != nil {
		return err
	}
	reqinfo.SetUser(r, res.User.Name)

	data := map[string]string{"auth_method": res.Method}
	if res.AppPasswordID != 0 {
		data["app_password_id"] = strconv.FormatInt(res.AppPasswordID, 10)
	}
	sess, err := a.auth.Sessions.Create(r.Context(), auth.KindAPI, res.User.ID, data)
	if err != nil {
		return err
	}
	auth.SetCookie(w, sess, a.cfg.BasePath(), a.cfg.SecureCookies(r))
	WriteJSON(w, http.StatusOK, &Error{Code: http.StatusOK, Message: "Logged in!"})
	return nil
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) error {
	requireOrigin := false
	var sessionID string
	if c, err := r.Cookie(auth.CookieName); err == nil && c.Value != "" {
		sessionID = c.Value
		if sess, err := a.auth.Sessions.Get(r.Context(), sessionID); err == nil && sess.Kind == auth.KindWeb {
			requireOrigin = true
		}
	}
	if !sameOrigin(r, a.cfg.ResolveBaseURL(r), requireOrigin) {
		return Errorf(http.StatusForbidden, "Cross site request refused")
	}
	if sessionID != "" {
		if err := a.auth.Sessions.Destroy(r.Context(), sessionID); err != nil {
			return err
		}
	}
	auth.ClearCookie(w, a.cfg.BasePath(), a.cfg.SecureCookies(r))
	WriteJSON(w, http.StatusOK, &Error{Code: http.StatusOK, Message: "Logged out"})
	return nil
}

func isToken(username string) bool { return strings.Contains(username, "__") }
