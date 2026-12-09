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

func TestWebSessionAPIHardening(t *testing.T) {
	e := newEnv(t)
	webSess, err := e.auth.Sessions.Create(context.Background(), auth.KindWeb, e.user.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: auth.CookieName, Value: webSess.ID}

	// Web session writes require an explicit same-origin Origin header.
	post := func(path, origin string) int {
		hr := httptest.NewRequest("POST", "/", strings.NewReader(`[]`))
		hr.URL.Path = path
		hr.AddCookie(cookie)
		if origin != "" {
			hr.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		e.api.ServeHTTP(w, hr)
		return w.Code
	}
	if code := post("api/2/episodes/current.json", ""); code != 403 {
		t.Errorf("web session write without Origin: %d, want 403", code)
	}
	if code := post("api/2/episodes/current.json", "https://evil.example.com"); code != 403 {
		t.Errorf("web session write with foreign Origin: %d, want 403", code)
	}
	if code := post("api/2/episodes/current.json", "http://example.com"); code != 200 {
		t.Errorf("web session write with same Origin: %d, want 200", code)
	}

	// API logout must not allow cross-origin or missing-Origin logout of KindWeb sessions.
	if code := post("api/2/auth/alice/logout.json", ""); code != 403 {
		t.Errorf("web session logout without Origin: %d, want 403", code)
	}
	if code := post("api/2/auth/alice/logout.json", "https://sub.example.com"); code != 403 {
		t.Errorf("web session logout from sibling origin: %d, want 403", code)
	}

	// Web session GET must not auto-create a new device.
	getReq := httptest.NewRequest("GET", "/", nil)
	getReq.URL.Path = "api/2/subscriptions/current/injected-dev.json"
	getReq.AddCookie(cookie)
	w := httptest.NewRecorder()
	e.api.ServeHTTP(w, getReq)
	if w.Code != 404 {
		t.Fatalf("web session GET unknown device: %d, want 404 (%s)", w.Code, w.Body)
	}
	if list, _ := e.api.subs.List(context.Background(), e.user.ID); len(list) != 0 {
		t.Fatalf("GET created device(s): %+v", list)
	}

	// Device IDs longer than 128 chars are rejected.
	longID := strings.Repeat("a", 129)
	if w := e.basic("GET", "api/2/subscriptions/alice/"+longID+".json", ""); w.Code != 400 {
		t.Errorf("overlong device id: %d, want 400", w.Code)
	}
}
