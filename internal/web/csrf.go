package web

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/theryecatcher/gopodsync/internal/auth"
)

const csrfCookie = "csrf"

// csrfToken returns the token forms must echo. Logged in users get one
// stored in their session; anonymous visitors (login, register) get a
// double submit cookie.
func (s *Server) csrfToken(w http.ResponseWriter, r *http.Request) string {
	if sess := currentSession(r); sess != nil {
		if tok := sess.Data["csrf"]; tok != "" {
			return tok
		}
		sess.Data["csrf"] = auth.RandomHex(16)
		if err := s.auth.Sessions.Save(r.Context(), sess); err != nil {
			s.log.ErrorContext(r.Context(), "save csrf token", "err", err)
		}
		return sess.Data["csrf"]
	}
	if c, err := r.Cookie(csrfCookie); err == nil && len(c.Value) == 32 {
		return c.Value
	}
	tok := auth.RandomHex(16)
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookie,
		Value:    tok,
		Path:     s.base,
		HttpOnly: true,
		Secure:   s.cfg.SecureCookies(r),
		SameSite: http.SameSiteStrictMode,
	})
	// Make the cookie visible to a render later in this request.
	r.AddCookie(&http.Cookie{Name: csrfCookie, Value: tok})
	return tok
}

// checkCSRF rejects state changing requests without a matching token.
func (s *Server) checkCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		// Cap bodies before PostFormValue parses them. Only a logged in import
		// may upload, because multipart parsing spills to temporary files.
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			if currentSession(r) == nil || r.URL.Path != "/import" {
				s.renderError(w, r, http.StatusUnsupportedMediaType, "Uploads are not accepted here.")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxImport+1<<20)
			err := r.ParseMultipartForm(1 << 20)
			// net/http only cleans up forms parsed on the original request.
			if form := r.MultipartForm; form != nil {
				defer func() {
					if err := form.RemoveAll(); err != nil {
						s.log.Warn("remove upload temp files", "err", err)
					}
				}()
			}
			if err != nil {
				s.renderError(w, r, http.StatusRequestEntityTooLarge, "The upload is too large.")
				return
			}
		} else {
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		}
		var want string
		if sess := currentSession(r); sess != nil {
			want = sess.Data["csrf"]
		} else if c, err := r.Cookie(csrfCookie); err == nil {
			want = c.Value
		}
		got := r.PostFormValue("csrf")
		if want == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			s.renderError(w, r, http.StatusForbidden, "The form expired, please go back, reload and try again.")
			return
		}
		next.ServeHTTP(w, r)
	})
}
