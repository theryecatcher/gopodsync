package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/config"
	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
)

type env struct {
	t    *testing.T
	api  *API
	auth *auth.Resolver
	user *auth.User
}

const testPassword = "pass:with:colons"

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWith(t, true)
}

func newEnvWith(t *testing.T, syncDefault bool) *env {
	t.Helper()
	d := dbtest.New(t)
	rv := &auth.Resolver{
		Users:        auth.NewUsers(d),
		Sessions:     auth.NewSessions(d),
		AppPasswords: auth.NewAppPasswords(d),
		Limiter:      auth.NewRateLimiter(10, time.Minute),
		IPLimiter:    auth.NewRateLimiter(50, time.Minute),
	}
	u, err := rv.Users.Create(context.Background(), "alice", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DeviceSyncDefault: syncDefault, Title: "gopodsync"}
	a := New(cfg, d, slog.New(slog.NewTextHandler(io.Discard, nil)), rv)
	return &env{t: t, api: a, auth: rv, user: u}
}

type req struct {
	method, path, body string
	user, pw           string
	cookie             *http.Cookie
}

func (e *env) do(r req) *httptest.ResponseRecorder {
	e.t.Helper()
	hr := httptest.NewRequest(r.method, "/"+r.path, strings.NewReader(r.body))
	hr.URL.Path, _, _ = strings.Cut(r.path, "?")
	if r.user != "" {
		hr.SetBasicAuth(r.user, r.pw)
	}
	if r.cookie != nil {
		hr.AddCookie(r.cookie)
	}
	w := httptest.NewRecorder()
	e.api.ServeHTTP(w, hr)
	return w
}

// basic sends an authenticated request as alice.
func (e *env) basic(method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(req{method: method, path: path, body: body, user: "alice", pw: testPassword})
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return v
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
