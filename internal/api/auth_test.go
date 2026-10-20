package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/theryecatcher/gopodsync/internal/auth"
)

func TestLoginSessionLogout(t *testing.T) {
	e := newEnv(t)

	w := e.do(req{method: "POST", path: "api/2/auth/alice/login.json"})
	if w.Code != 401 || w.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("login without credentials: %d", w.Code)
	}

	w = e.basic("POST", "api/2/auth/alice/login.json", "")
	cookies := w.Result().Cookies()
	if w.Code != 200 || len(cookies) != 1 || cookies[0].Name != "sessionid" || !cookies[0].HttpOnly {
		t.Fatalf("login: %d %v", w.Code, cookies)
	}
	sess := cookies[0]

	if w := e.do(req{method: "GET", path: "api/2/favorites/alice.json", cookie: sess}); w.Code != 200 {
		t.Fatalf("session request: %d %s", w.Code, w.Body)
	}

	if w := e.do(req{method: "POST", path: "api/2/auth/alice/logout.json", cookie: sess}); w.Code != 200 {
		t.Fatalf("logout: %d", w.Code)
	}
	if w := e.do(req{method: "GET", path: "api/2/favorites/alice.json", cookie: sess}); w.Code != 401 {
		t.Fatalf("session after logout: %d", w.Code)
	}
}

func TestAuthPaths(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.auth.Users.SetToken(ctx, e.user.ID, "abcdef0123")
	app, _ := e.auth.AppPasswords.Generate(ctx, e.user.ID, "phone")
	e.auth.Users.Create(ctx, "bob", "longenough")

	for _, c := range []struct {
		name string
		r    req
		code int
	}{
		{"password with colons", req{path: "suggestions/5.json", user: "alice", pw: testPassword}, 200},
		{"app password", req{path: "suggestions/5.json", user: "alice", pw: app}, 200},
		{"wrong password", req{path: "suggestions/5.json", user: "alice", pw: "pass"}, 401},
		{"gpodder token", req{path: "api/2/devices/alice__abcdef0123.json"}, 200},
		{"bad gpodder token", req{path: "api/2/devices/alice__0000000000.json"}, 401},
		{"current", req{path: "api/2/devices/current.json", user: "alice", pw: testPassword}, 200},
		{"other user's path", req{path: "api/2/devices/bob.json", user: "alice", pw: testPassword}, 401},
		{"nothing", req{path: "suggestions/5.json"}, 401},
	} {
		c.r.method = "GET"
		if w := e.do(c.r); w.Code != c.code {
			t.Errorf("%s: %d, want %d (%s)", c.name, w.Code, c.code, w.Body)
		}
	}
}

func TestRateLimit(t *testing.T) {
	e := newEnv(t)
	// bcrypt is slow under the race detector; refill slowly enough not to matter.
	e.auth.Limiter = auth.NewRateLimiter(10, time.Hour)
	for range 10 {
		e.do(req{method: "GET", path: "suggestions/5.json", user: "alice", pw: "wrong"})
	}
	w := e.basic("GET", "suggestions/5.json", "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("after 10 failures: %d", w.Code)
	}
	if e := decode[Error](t, w); e.Code != 429 {
		t.Fatalf("body %+v", e)
	}
}

func TestTokenGuessesRateLimited(t *testing.T) {
	e := newEnv(t)
	for i := range 10 {
		e.do(req{method: "GET", path: fmt.Sprintf("api/2/devices/alice__%010d.json", i)})
	}
	if w := e.do(req{method: "GET", path: "api/2/devices/alice__abcdef0123.json"}); w.Code != http.StatusTooManyRequests {
		t.Fatalf("after 10 token guesses: %d", w.Code)
	}
}

func TestCookieWritesNeedSameOrigin(t *testing.T) {
	e := newEnv(t)
	sess := e.basic("POST", "api/2/auth/alice/login.json", "").Result().Cookies()[0]
	body := `[{"podcast":"https://a/feed","episode":"https://a/1.mp3","action":"play"}]`
	post := func(origin string) int {
		hr := httptest.NewRequest("POST", "/", strings.NewReader(body))
		hr.URL.Path = "api/2/favorites/alice.json"
		hr.AddCookie(sess)
		if origin != "" {
			hr.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		e.api.ServeHTTP(w, hr)
		return w.Code
	}
	if code := post("https://evil.example.com"); code != 403 {
		t.Errorf("foreign origin: %d", code)
	}
	if code := post("http://example.com"); code != 200 {
		t.Errorf("same origin: %d", code)
	}
	if code := post(""); code != 200 {
		t.Errorf("no origin: %d", code)
	}
}
