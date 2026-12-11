package api

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func (e *env) poll(token string) *httptest.ResponseRecorder {
	hr := httptest.NewRequest("POST", "/index.php/login/v2/poll", strings.NewReader(url.Values{"token": {token}}.Encode()))
	hr.URL.Path = "index.php/login/v2/poll"
	hr.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	e.api.ServeHTTP(w, hr)
	return w
}

func TestNextcloudLoginFlow(t *testing.T) {
	e := newEnv(t)
	start := decode[struct {
		Poll struct {
			Token    string `json:"token"`
			Endpoint string `json:"endpoint"`
		} `json:"poll"`
		Login string `json:"login"`
	}](t, e.do(req{method: "POST", path: "index.php/login/v2"}))
	pollToken := start.Poll.Token
	loginToken, ok := strings.CutPrefix(start.Login, "http://example.com/login?token=")
	if !ok || len(pollToken) != 40 || len(loginToken) != 40 || pollToken == loginToken || start.Poll.Endpoint != "http://example.com/index.php/login/v2/poll" {
		t.Fatalf("start %+v", start)
	}

	if w := e.poll(pollToken); w.Code != 404 {
		t.Fatalf("poll before login: %d", w.Code)
	}
	if w := e.poll(loginToken); w.Code != 404 {
		t.Fatalf("poll with login token before login: %d", w.Code)
	}
	if w := e.poll("../etc"); w.Code != 400 {
		t.Fatalf("bad token: %d", w.Code)
	}
	if err := e.api.CompleteLoginFlow(context.Background(), pollToken, e.user); !errors.Is(err, ErrNoLoginFlow) {
		t.Fatalf("complete with poll token: got %v, want ErrNoLoginFlow", err)
	}
	for range 2 {
		// A reloaded login page must not mint a second app password.
		if err := e.api.CompleteLoginFlow(context.Background(), loginToken, e.user); err != nil {
			t.Fatal(err)
		}
	}
	if list, _ := e.auth.AppPasswords.List(context.Background(), e.user.ID); len(list) != 1 {
		t.Fatalf("app passwords %d", len(list))
	}
	if w := e.poll(loginToken); w.Code != 404 {
		t.Fatalf("poll with browser login token succeeded: %d", w.Code)
	}
	creds := decode[map[string]string](t, e.poll(pollToken))
	if creds["loginName"] != "alice" || creds["server"] != "http://example.com/" || len(creds["appPassword"]) != 52 {
		t.Fatalf("poll %v", creds)
	}
	if w := e.poll(pollToken); w.Code != 404 {
		t.Fatalf("flow reusable: %d", w.Code)
	}

	app := creds["appPassword"]
	w := e.do(req{method: "POST", path: "index.php/apps/gpoddersync/episode_action/create", user: "alice", pw: app,
		body: `[{"podcast":"https://a/feed","episode":"https://a/1.mp3","action":"play","position":5}]`})
	if w.Code != 200 {
		t.Fatalf("create action: %d %s", w.Code, w.Body)
	}
	got := decode[actionsReply](t, e.do(req{method: "GET", path: "index.php/apps/gpoddersync/episode_action?since=0", user: "alice", pw: app}))
	if len(got.Actions) != 1 {
		t.Errorf("actions %v", got.Actions)
	}
	w = e.do(req{method: "POST", path: "index.php/apps/gpoddersync/subscription_change/create", user: "alice", pw: app, body: `{"add":["https://b/feed"],"remove":[]}`})
	sub := decode[changes](t, e.do(req{method: "GET", path: "index.php/apps/gpoddersync/subscriptions?since=0", user: "alice", pw: app}))
	if w.Code != 200 || len(sub.Add) != 2 {
		t.Errorf("subscriptions %d %+v", w.Code, sub)
	}
	if w := e.do(req{method: "GET", path: "index.php/apps/gpoddersync/subscriptions"}); w.Code != 401 {
		t.Errorf("no credentials: %d", w.Code)
	}
}

func TestNextcloudPollRejectsMultipartAndOversize(t *testing.T) {
	e := newEnv(t)

	mp := httptest.NewRequest("POST", "/index.php/login/v2/poll", strings.NewReader("--b\r\nContent-Disposition: form-data; name=\"token\"\r\n\r\nabc\r\n--b--\r\n"))
	mp.URL.Path = "index.php/login/v2/poll"
	mp.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	w := httptest.NewRecorder()
	e.api.ServeHTTP(w, mp)
	if w.Code != 415 {
		t.Fatalf("multipart poll: got %d, want 415 (%s)", w.Code, w.Body)
	}
	if mp.MultipartForm != nil {
		t.Fatalf("multipart form should not be parsed")
	}

	big := httptest.NewRequest("POST", "/index.php/login/v2/poll", strings.NewReader("token="+strings.Repeat("a", maxPollBody+64)))
	big.URL.Path = "index.php/login/v2/poll"
	big.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	e.api.ServeHTTP(w, big)
	if w.Code != 413 {
		t.Fatalf("oversize poll: got %d, want 413 (%s)", w.Code, w.Body)
	}
}
