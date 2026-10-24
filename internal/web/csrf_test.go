package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestCSRF(t *testing.T) {
	s := newTestServer(t, nil)
	s.mux.HandleFunc("GET /form", func(w http.ResponseWriter, r *http.Request) { s.render(w, r, 200, "error", "form") })
	s.mux.HandleFunc("POST /form", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("accepted")) })

	w := get(s, "/form")
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == csrfCookie {
			cookie = c
		}
	}
	if cookie == nil || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("no csrf cookie or CSP: %v", w.Result().Cookies())
	}

	post := func(token string, withCookie bool) int {
		r := httptest.NewRequest("POST", "/form", strings.NewReader(url.Values{"csrf": {token}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if withCookie {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	if code := post(cookie.Value, true); code != 200 {
		t.Errorf("valid token: %d", code)
	}
	if code := post("0123456789abcdef0123456789abcdef", true); code != 403 {
		t.Errorf("wrong token: %d", code)
	}
	if code := post(cookie.Value, false); code != 403 {
		t.Errorf("token without cookie: %d", code)
	}
	if code := post("", false); code != 403 {
		t.Errorf("nothing: %d", code)
	}
}

func TestFlashShownOnceAndRequireUser(t *testing.T) {
	s := newTestServer(t, nil)
	s.mux.HandleFunc("GET /set", func(w http.ResponseWriter, r *http.Request) {
		s.setFlash(w, r, "Saved <ok>", false)
		s.redirect(w, r, "show")
	})
	s.mux.HandleFunc("GET /show", func(w http.ResponseWriter, r *http.Request) { s.render(w, r, 200, "error", "page") })
	s.mux.HandleFunc("GET /private", s.requireUser(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("secret")) }))

	w := get(s, "/set")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/show" {
		t.Fatalf("redirect %d %q", w.Code, w.Header().Get("Location"))
	}
	r := httptest.NewRequest("GET", "/show", nil)
	for _, c := range w.Result().Cookies() {
		r.AddCookie(c)
	}
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), "Saved &lt;ok&gt;") {
		t.Errorf("flash not rendered escaped: %s", w.Body)
	}
	cleared := false
	for _, c := range w.Result().Cookies() {
		cleared = cleared || (c.Name == flashCookie && c.MaxAge < 0)
	}
	if !cleared {
		t.Error("flash cookie not cleared")
	}

	if w := get(s, "/private"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Errorf("anonymous private page: %d %q", w.Code, w.Header().Get("Location"))
	}
}
