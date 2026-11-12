package web

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"html/template"
	"io/fs"
	"net/http"
	"strings"

	"github.com/theryecatcher/gopodsync/internal/auth"
)

//go:embed templates/*.html
var templateFS embed.FS

// parseTemplates maps each page name to a clone of the layout holding that page.
func parseTemplates() (map[string]*template.Template, error) {
	layout, err := template.New("").Funcs(funcs).ParseFS(templateFS, "templates/layout.html")
	if err != nil {
		return nil, err
	}
	files, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	out := map[string]*template.Template{}
	for _, f := range files {
		name := strings.TrimSuffix(strings.TrimPrefix(f, "templates/"), ".html")
		if name == "layout" {
			continue
		}
		t, err := template.Must(layout.Clone()).ParseFS(templateFS, f)
		if err != nil {
			return nil, err
		}
		out[name] = t
	}
	return out, nil
}

// view is what every template receives.
type view struct {
	Title string
	Base  string
	User  *auth.User
	CSRF  string
	Flash *flash
	Data  any
}

type flash struct {
	Message string
	Error   bool
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	t, ok := s.pages[name]
	if !ok {
		s.log.ErrorContext(r.Context(), "missing template", "name", name)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	v := view{Title: s.cfg.Title, Base: s.base, User: currentUser(r), CSRF: s.csrfToken(w, r), Flash: s.takeFlash(w, r), Data: data}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", v); err != nil {
		s.log.ErrorContext(r.Context(), "render failed", "name", name, "err", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'self'; img-src * data:; media-src *; connect-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	s.render(w, r, status, "error", msg)
}

// redirect sends the browser to a path relative to the base URL.
func (s *Server) redirect(w http.ResponseWriter, r *http.Request, path string) {
	http.Redirect(w, r, s.base+strings.TrimPrefix(path, "/"), http.StatusSeeOther)
}

const flashCookie = "flash"

// setFlash stores a one shot message shown by the next rendered page.
func (s *Server) setFlash(w http.ResponseWriter, r *http.Request, msg string, isErr bool) {
	kind := "ok"
	if isErr {
		kind = "err"
	}
	http.SetCookie(w, &http.Cookie{
		Name:     flashCookie,
		Value:    kind + ":" + base64.RawURLEncoding.EncodeToString([]byte(msg)),
		Path:     s.base,
		HttpOnly: true,
		Secure:   s.cfg.SecureCookies(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) takeFlash(w http.ResponseWriter, r *http.Request) *flash {
	c, err := r.Cookie(flashCookie)
	if err != nil {
		return nil
	}
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Path: s.base, MaxAge: -1})
	kind, enc, ok := strings.Cut(c.Value, ":")
	msg, err := base64.RawURLEncoding.DecodeString(enc)
	if !ok || err != nil || len(msg) == 0 {
		return nil
	}
	return &flash{Message: string(msg), Error: kind == "err"}
}

type ctxKey int

const (
	userKey ctxKey = iota
	sessionKey
)

func currentUser(r *http.Request) *auth.User {
	u, _ := r.Context().Value(userKey).(*auth.User)
	return u
}

func currentSession(r *http.Request) *auth.Session {
	s, _ := r.Context().Value(sessionKey).(*auth.Session)
	return s
}

// withSession loads the web session user, re-sending the cookie when its
// expiry slid.
func (s *Server) withSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, sess, err := s.auth.UserFromSession(r, auth.KindWeb)
		if err != nil {
			s.log.ErrorContext(r.Context(), "session lookup failed", "err", err)
		}
		if u != nil {
			if sess.Refreshed {
				auth.SetCookie(w, sess, s.base, s.cfg.SecureCookies(r))
			}
			ctx := context.WithValue(r.Context(), userKey, u)
			ctx = context.WithValue(ctx, sessionKey, sess)
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

// requireUser redirects anonymous visitors to the login page.
func (s *Server) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r) == nil {
			s.redirect(w, r, "login")
			return
		}
		next(w, r)
	}
}
