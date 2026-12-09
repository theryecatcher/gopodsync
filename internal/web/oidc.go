package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/oidc"
)

const (
	oidcCookie = "oidc_"
	oidcTTL    = 10 * time.Minute
)

// oidcState travels in a signed cookie from the redirect to the provider
// until the callback. Each flow has its own cookie, named after its state, so
// sign ins in two tabs do not overwrite each other. Token is a NextCloud login flow to resume, Link the
// user adding a provider account to an existing account.
type oidcState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Token    string `json:"t,omitempty"`
	Link     int64  `json:"l,omitempty"`
	Expires  int64  `json:"e"`
}

var validState = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (s *Server) oidcMAC(payload string) string {
	m := hmac.New(sha256.New, s.cfg.SecretKey)
	m.Write([]byte("oidc|" + payload))
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Server) oidcLinkMAC(sess *auth.Session, exp string) string {
	m := hmac.New(sha256.New, s.cfg.SecretKey)
	m.Write([]byte("oidc-link|" + auth.HashID(sess.ID) + "|" + exp))
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Server) newOIDCLinkToken(sess *auth.Session) string {
	exp := strconv.FormatInt(time.Now().Add(oidcTTL).Unix(), 10)
	return exp + "." + s.oidcLinkMAC(sess, exp)
}

func (s *Server) checkOIDCLinkToken(sess *auth.Session, tok string) bool {
	if sess == nil {
		return false
	}
	expStr, mac, ok := strings.Cut(tok, ".")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	return hmac.Equal([]byte(mac), []byte(s.oidcLinkMAC(sess, expStr)))
}

func (s *Server) oidcRedirectURL(r *http.Request) string {
	return s.cfg.ResolveBaseURL(r) + "oidc/callback"
}

func (s *Server) oidcLogin(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		http.NotFound(w, r)
		return
	}
	token := r.URL.Query().Get("token")
	if currentUser(r) != nil && token == "" {
		s.redirect(w, r, "")
		return
	}
	s.oidcStart(w, r, oidcState{Token: token})
}

// oidcLink is a GET because the page CSP only lets forms post to this server
// and browsers apply that to the redirect as well. A dedicated short-lived
// link token travels in the query instead of the session CSRF token.
func (s *Server) oidcLink(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		http.NotFound(w, r)
		return
	}
	if !s.checkOIDCLinkToken(currentSession(r), r.URL.Query().Get("token")) {
		s.renderError(w, r, http.StatusForbidden, "The link expired, please go back, reload and try again.")
		return
	}
	s.oidcStart(w, r, oidcState{Link: currentUser(r).ID})
}

func (s *Server) oidcStart(w http.ResponseWriter, r *http.Request, st oidcState) {
	st.State, st.Nonce, st.Verifier = auth.RandomHex(16), auth.RandomHex(16), oidc.NewVerifier()
	st.Expires = time.Now().Add(oidcTTL).Unix()
	to, err := s.oidc.AuthURL(r.Context(), s.oidcRedirectURL(r), st.State, st.Nonce, st.Verifier)
	if err != nil {
		s.log.ErrorContext(r.Context(), "oidc start", "err", err)
		s.renderError(w, r, http.StatusBadGateway, "The sign in provider cannot be reached, try again later.")
		return
	}
	b, _ := json.Marshal(st)
	payload := base64.RawURLEncoding.EncodeToString(b)
	// Lax, because the callback is a top level navigation from the provider.
	http.SetCookie(w, &http.Cookie{
		Name: oidcCookie + st.State, Value: payload + "." + s.oidcMAC(payload), Path: s.base,
		MaxAge: int(oidcTTL.Seconds()), HttpOnly: true, Secure: s.cfg.SecureCookies(r), SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, to, http.StatusFound)
}

// takeOIDCState reads and clears the state cookie, so a callback works once.
func (s *Server) takeOIDCState(w http.ResponseWriter, r *http.Request) (*oidcState, bool) {
	state := r.URL.Query().Get("state")
	if !validState.MatchString(state) {
		return nil, false
	}
	c, err := r.Cookie(oidcCookie + state)
	if err != nil {
		return nil, false
	}
	http.SetCookie(w, &http.Cookie{Name: oidcCookie + state, Path: s.base, MaxAge: -1, HttpOnly: true, Secure: s.cfg.SecureCookies(r), SameSite: http.SameSiteLaxMode})
	payload, mac, ok := strings.Cut(c.Value, ".")
	if !ok || !hmac.Equal([]byte(mac), []byte(s.oidcMAC(payload))) {
		return nil, false
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	var st oidcState
	if err != nil || json.Unmarshal(b, &st) != nil || time.Now().Unix() > st.Expires {
		return nil, false
	}
	return &st, true
}

func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	st, ok := s.takeOIDCState(w, r)
	if !ok || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(st.State)) != 1 {
		s.renderError(w, r, http.StatusBadRequest, "This sign in expired, please start again.")
		return
	}
	if q.Get("error") != "" {
		s.renderError(w, r, http.StatusForbidden, "The sign in provider did not let you in.")
		return
	}
	ctx := r.Context()
	id, err := s.oidc.Exchange(ctx, s.oidcRedirectURL(r), q.Get("code"), st.Nonce, st.Verifier)
	if err != nil {
		s.log.WarnContext(ctx, "oidc callback", "err", err)
		s.renderError(w, r, http.StatusForbidden, "Sign in failed, please try again.")
		return
	}

	if st.Link != 0 {
		u := currentUser(r)
		if u == nil || u.ID != st.Link {
			s.renderError(w, r, http.StatusForbidden, "Log in again, then link the account.")
			return
		}
		err := s.identities.Link(ctx, u.ID, id.Issuer, id.Subject)
		switch {
		case errors.Is(err, auth.ErrIdentityTaken):
			s.setFlash(w, r, "That account at the provider is already linked to another user.", true)
		case errors.Is(err, auth.ErrAlreadyLinked):
			s.setFlash(w, r, "Unlink the current account at "+s.cfg.OIDCName+" first.", true)
		case err != nil:
			s.fail(w, r, err)
			return
		default:
			s.setFlash(w, r, "Sign in with "+s.cfg.OIDCName+" is linked.", false)
		}
		s.redirect(w, r, "devices")
		return
	}

	u, err := s.identities.User(ctx, id.Issuer, id.Subject)
	if errors.Is(err, auth.ErrNoUser) {
		if !s.cfg.OIDCAllowSignup {
			s.renderError(w, r, http.StatusForbidden, "New accounts are not enabled. Ask an administrator or link an existing account first.")
			return
		}
		u, err = s.identities.SignUp(ctx, id.Issuer, id.Subject, id.Username, id.Email)
		// A second callback for the same new account may have won the race.
		if errors.Is(err, auth.ErrIdentityTaken) {
			u, err = s.identities.User(ctx, id.Issuer, id.Subject)
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if old := currentSession(r); old != nil {
		if err := s.auth.Sessions.Destroy(ctx, old.ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	sess, err := s.auth.Sessions.Create(ctx, auth.KindWeb, u.ID, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	auth.SetCookie(w, sess, s.base, s.cfg.SecureCookies(r))
	if st.Token != "" {
		s.redirect(w, r, "login?token="+url.QueryEscape(st.Token))
		return
	}
	s.redirect(w, r, "")
}
