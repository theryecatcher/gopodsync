package api

import (
	"context"
	"errors"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/reqinfo"
)

const maxPollBody = 4 << 10

// nextcloud implements the NextCloud login flow v2 and the gPodder Sync app
// endpoints on top of the gpodder handlers.
func (a *API) nextcloud(w http.ResponseWriter, r *http.Request, rt Route) error {
	switch rt.Rest {
	case "login/v2":
		return a.loginFlowStart(w, r)
	case "login/v2/poll":
		return a.loginFlowPoll(w, r)
	}

	if _, _, ok := r.BasicAuth(); !ok {
		return Errorf(http.StatusUnauthorized, "No username or password provided")
	}
	res, err := a.auth.Resolve(r, "")
	if err != nil {
		return err
	}
	reqinfo.SetUser(r, res.User.Name)
	def := Route{Username: "current", DeviceID: "default", Format: "json"}

	switch {
	case rt.Rest == "apps/gpoddersync/subscriptions" && r.Method == http.MethodGet,
		rt.Rest == "apps/gpoddersync/subscription_change/create" && r.Method == http.MethodPost:
		return a.subscriptionsV2(w, r, def, res.User)
	case rt.Rest == "apps/gpoddersync/episode_action" && r.Method == http.MethodGet,
		rt.Rest == "apps/gpoddersync/episode_action/create" && r.Method == http.MethodPost:
		return a.episodes(w, r, res.User)
	}
	return Errorf(http.StatusNotFound, "Undefined NextCloud API endpoint")
}

func (a *API) loginFlowStart(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return Errorf(http.StatusMethodNotAllowed, "Invalid HTTP method: %s", r.Method)
	}
	// Unauthenticated and it writes a row, so it counts against the per IP limit.
	if lim := a.auth.IPLimiter; lim != nil {
		ip := clientIP(r)
		if !lim.Allow(ip) {
			return Errorf(http.StatusTooManyRequests, "Too many login requests, try again later")
		}
		lim.Fail(ip)
	}
	loginToken := auth.RandomHex(20)
	pollToken := auth.RandomHex(20)
	ctx := r.Context()
	if _, err := a.auth.Sessions.CreateWithID(ctx, pollToken, auth.KindLoginFlow, 0, map[string]string{
		"role": "poll",
	}); err != nil {
		return err
	}
	if _, err := a.auth.Sessions.CreateWithID(ctx, loginToken, auth.KindLoginFlow, 0, map[string]string{
		"role":    "login",
		"poll_id": auth.HashID(pollToken),
	}); err != nil {
		_ = a.auth.Sessions.Destroy(ctx, pollToken)
		return err
	}
	base := a.cfg.ResolveBaseURL(r)
	WriteJSON(w, http.StatusOK, map[string]any{
		"poll":  map[string]string{"token": pollToken, "endpoint": base + "index.php/login/v2/poll"},
		"login": base + "login?token=" + loginToken,
	})
	return nil
}

func (a *API) loginFlowPoll(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return Errorf(http.StatusMethodNotAllowed, "Invalid HTTP method: %s", r.Method)
	}
	lim := a.auth.IPLimiter
	ip := clientIP(r)
	if lim != nil && !lim.Allow(ip) {
		return Errorf(http.StatusTooManyRequests, "Too many login requests, try again later")
	}
	fail := func(err error) error {
		if lim != nil {
			lim.Fail(ip)
		}
		return err
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		mt, _, err := mime.ParseMediaType(ct)
		if err != nil || mt != "application/x-www-form-urlencoded" {
			return fail(Errorf(http.StatusUnsupportedMediaType, "Unsupported Content-Type"))
		}
	}
	// Cap body size and parse only URL-encoded form data so multipart uploads
	// can never spill temp files to disk on a cloned request.
	r.Body = http.MaxBytesReader(w, r.Body, maxPollBody)
	if err := r.ParseForm(); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return fail(Errorf(http.StatusRequestEntityTooLarge, "Request body too large"))
		}
		return fail(Errorf(http.StatusBadRequest, "Invalid request body"))
	}
	token := r.PostForm.Get("token")
	if token == "" || !isAlnum(token) {
		return fail(Errorf(http.StatusBadRequest, "Invalid token"))
	}
	ctx := r.Context()
	notYet := Errorf(http.StatusNotFound, "Not logged in yet")
	sess, err := a.auth.Sessions.Get(ctx, token)
	if errors.Is(err, auth.ErrNoSession) || (err == nil && (sess.Kind != auth.KindLoginFlow || sess.Data["role"] != "poll" || sess.Data["app_password"] == "")) {
		return notYet
	}
	if err != nil {
		return err
	}
	// Take deletes atomically, so concurrent polls cannot both get the password.
	if sess, err = a.auth.Sessions.Take(ctx, token); errors.Is(err, auth.ErrNoSession) {
		return notYet
	} else if err != nil {
		return err
	}
	u, err := a.auth.Users.ByID(ctx, sess.UserID)
	if err != nil {
		return err
	}
	WriteJSON(w, http.StatusOK, map[string]string{
		"server":      a.cfg.ResolveBaseURL(r),
		"loginName":   u.Name,
		"appPassword": sess.Data["app_password"],
	})
	return nil
}

// ErrNoLoginFlow is returned by CompleteLoginFlow for unknown or expired tokens.
var ErrNoLoginFlow = errors.New("login flow not found")

// CompleteLoginFlow attaches u and a new app password to a pending login flow.
// The web login page calls it after the user signed in.
func (a *API) CompleteLoginFlow(ctx context.Context, token string, u *auth.User) error {
	sess, err := a.auth.Sessions.Get(ctx, token)
	if errors.Is(err, auth.ErrNoSession) || (err == nil && (sess.Kind != auth.KindLoginFlow || sess.Data["role"] != "login")) {
		return ErrNoLoginFlow
	}
	if err != nil {
		return err
	}
	if sess.Data["done"] == "1" {
		return nil
	}
	pollID := sess.Data["poll_id"]
	if pollID == "" {
		return ErrNoLoginFlow
	}
	pw, err := a.auth.AppPasswords.Generate(ctx, u.ID, "NextCloud "+time.Now().Format("2006-01-02"))
	if err != nil {
		return err
	}
	if err := a.auth.Sessions.SaveByHash(ctx, pollID, auth.KindLoginFlow, u.ID, map[string]string{
		"role":         "poll",
		"app_password": pw,
	}); errors.Is(err, auth.ErrNoSession) {
		return ErrNoLoginFlow
	} else if err != nil {
		return err
	}
	sess.UserID = u.ID
	sess.Data["done"] = "1"
	return a.auth.Sessions.Save(ctx, sess)
}

func isAlnum(s string) bool {
	return strings.IndexFunc(s, func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9')
	}) < 0
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
