package api_test

// These tests replay the request sequences real clients send, through the
// full handler stack including BASE_URL handling.
//
// AntennaPod in gpodder.net mode (GpodnetService) sends Basic credentials on
// every request with User-Agent "AntennaPod/<version>" and
// Content-Type application/json, and formats timestamps as
// yyyy-MM-dd'T'HH:mm:ss in UTC. In NextCloud mode (NextcloudSyncService) it
// runs the login flow v2 and then only talks to index.php/apps/gpoddersync
// with the returned app password. gPodder desktop (mygpoclient) logs in once
// and keeps the sessionid cookie, uploads its subscription list with PUT and
// uses the v2 subscription changes API.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/config"
	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
	"github.com/theryecatcher/gopodsync/internal/web"
)

type client struct {
	t     *testing.T
	srv   *httptest.Server
	http  *http.Client
	ua    string
	user  string
	pass  string
	basic bool
}

func newServer(t *testing.T) (*httptest.Server, *web.Server) {
	t.Helper()
	d := dbtest.New(t)
	if _, err := auth.NewUsers(d).Create(context.Background(), "alice", "correct horse"); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DeviceSyncDefault: true, Title: "gopodsync"}
	ws := web.New(cfg, d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv := httptest.NewServer(ws)
	t.Cleanup(srv.Close)
	return srv, ws
}

func newClient(t *testing.T, srv *httptest.Server, ua string, basic bool) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, srv: srv, http: &http.Client{Jar: jar}, ua: ua, user: "alice", pass: "correct horse", basic: basic}
}

func (c *client) do(method, path, body string, want int) []byte {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.srv.URL+"/"+path, strings.NewReader(body))
	req.Header.Set("User-Agent", c.ua)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.basic {
		req.SetBasicAuth(c.user, c.pass)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		c.t.Fatalf("%s %s: %d, want %d: %s", method, path, resp.StatusCode, want, b)
	}
	return b
}

func decodeInto(t *testing.T, b []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
}

type subChanges struct {
	Add       []string `json:"add"`
	Remove    []string `json:"remove"`
	Timestamp int64    `json:"timestamp"`
}

type episodeActions struct {
	Actions   []map[string]any `json:"actions"`
	Timestamp int64            `json:"timestamp"`
}

func TestAntennaPodGpodder(t *testing.T) {
	srv, _ := newServer(t)
	ap := newClient(t, srv, "AntennaPod/3.7.0", true)

	ap.do("POST", "api/2/auth/alice/login.json", "", 200)
	ap.do("GET", "api/2/devices/alice.json", "", 200)
	ap.do("POST", "api/2/devices/alice/antennapod-1a2b.json", `{"caption":"AntennaPod on Pixel","type":"mobile"}`, 200)

	var first subChanges
	decodeInto(t, ap.do("GET", "api/2/subscriptions/alice/antennapod-1a2b.json?since=0", "", 200), &first)
	ap.do("POST", "api/2/subscriptions/alice/antennapod-1a2b.json",
		`{"add":["https://feeds.example.org/one.xml","https://feeds.example.org/two.xml"],"remove":[]}`, 200)
	ap.do("POST", "api/2/episodes/alice.json", `[
		{"podcast":"https://feeds.example.org/one.xml","episode":"https://cdn.example.org/one/1.mp3","guid":"one-1",
		 "action":"play","timestamp":"2026-10-01T07:30:00","started":0,"position":600,"total":1800,"device":"antennapod-1a2b"},
		{"podcast":"https://feeds.example.org/two.xml","episode":"https://cdn.example.org/two/9.mp3",
		 "action":"download","timestamp":"2026-10-01T07:31:00","device":"antennapod-1a2b"}]`, 200)

	var since subChanges
	decodeInto(t, ap.do("GET", "api/2/subscriptions/alice/antennapod-1a2b.json?since=0", "", 200), &since)
	if len(since.Add) != 2 || since.Timestamp == 0 {
		t.Errorf("subscriptions %+v", since)
	}
	var acts episodeActions
	decodeInto(t, ap.do("GET", "api/2/episodes/alice.json?since=0", "", 200), &acts)
	if len(acts.Actions) != 2 || acts.Actions[0]["guid"] != "one-1" || acts.Actions[0]["position"] != 600.0 {
		t.Errorf("actions %v", acts.Actions)
	}

	ap.pass = "wrong"
	ap.do("GET", "api/2/episodes/alice.json?since=0", "", 401)
}

func TestNextcloudMode(t *testing.T) {
	srv, ws := newServer(t)
	ap := newClient(t, srv, "AntennaPod/3.7.0", false)

	var start struct {
		Poll struct {
			Token string `json:"token"`
		} `json:"poll"`
		Login string `json:"login"`
	}
	decodeInto(t, ap.do("POST", "index.php/login/v2", "", 200), &start)
	loginToken, ok := strings.CutPrefix(start.Login, srv.URL+"/login?token=")
	if !ok || loginToken == "" || loginToken == start.Poll.Token {
		t.Fatalf("login URL %q (poll %q)", start.Login, start.Poll.Token)
	}

	poll := func(want int) []byte {
		resp, err := http.PostForm(srv.URL+"/index.php/login/v2/poll", url.Values{"token": {start.Poll.Token}})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("poll %d, want %d", resp.StatusCode, want)
		}
		return b
	}
	poll(404)
	u, _ := ws.Users().ByName(context.Background(), "alice")
	if err := ws.API().CompleteLoginFlow(context.Background(), loginToken, u); err != nil {
		t.Fatal(err)
	}
	var creds map[string]string
	decodeInto(t, poll(200), &creds)

	ap.basic, ap.user, ap.pass = true, creds["loginName"], creds["appPassword"]
	ap.do("POST", "index.php/apps/gpoddersync/subscription_change/create", `{"add":["https://feeds.example.org/nc.xml"],"remove":[]}`, 200)
	ap.do("POST", "index.php/apps/gpoddersync/episode_action/create",
		`[{"podcast":"https://feeds.example.org/nc.xml","episode":"https://cdn.example.org/nc/1.mp3","guid":"nc-1","action":"PLAY","timestamp":"2026-10-02T08:00:00","started":10,"position":20,"total":30}]`, 200)
	var subs subChanges
	decodeInto(t, ap.do("GET", "index.php/apps/gpoddersync/subscriptions?since=0", "", 200), &subs)
	var acts episodeActions
	decodeInto(t, ap.do("GET", "index.php/apps/gpoddersync/episode_action?since=0", "", 200), &acts)
	if len(subs.Add) != 1 || len(acts.Actions) != 1 || acts.Actions[0]["action"] != "play" {
		t.Errorf("subs %+v actions %v", subs, acts.Actions)
	}
}

func TestGPodderDesktop(t *testing.T) {
	srv, _ := newServer(t)
	gp := newClient(t, srv, "mygpoclient/1.9 (+https://gpodder.org/mygpoclient/)", true)
	gp.do("POST", "api/2/auth/alice/login.json", "", 200)

	// After login it relies on the cookie alone.
	gp.basic = false
	gp.do("PUT", "subscriptions/alice/gpodder-desktop.txt", "https://feeds.example.org/a.xml\nhttps://feeds.example.org/b.xml\n", 200)
	gp.do("PUT", "subscriptions/alice/gpodder-desktop.json", `["https://feeds.example.org/b.xml"]`, 200)
	var changes subChanges
	decodeInto(t, gp.do("GET", "api/2/subscriptions/alice/gpodder-desktop.json?since=0", "", 200), &changes)
	if len(changes.Add) != 1 || len(changes.Remove) != 1 {
		t.Errorf("changes %+v", changes)
	}
	opml := string(gp.do("GET", "subscriptions/alice.opml", "", 200))
	if !strings.Contains(opml, `xmlUrl="https://feeds.example.org/b.xml"`) || strings.Contains(opml, "a.xml") {
		t.Errorf("opml %s", opml)
	}

	gp.do("POST", "api/2/auth/alice/logout.json", "", 200)
	gp.do("GET", "api/2/subscriptions/alice/gpodder-desktop.json?since=0", "", 401)
}

func TestTwoDevicesWithReturnedTimestamps(t *testing.T) {
	srv, _ := newServer(t)
	phone := newClient(t, srv, "AntennaPod/3.7.0", true)
	laptop := newClient(t, srv, "mygpoclient/1.9", true)

	var first subChanges
	decodeInto(t, phone.do("GET", "api/2/subscriptions/alice/phone.json?since=0", "", 200), &first)
	var post struct {
		Timestamp int64 `json:"timestamp"`
	}
	decodeInto(t, phone.do("POST", "api/2/subscriptions/alice/phone.json", `{"add":["https://Feeds.Example.org/show.xml"]}`, 200), &post)

	// The phone syncs again from the timestamp it was given and sees only its own spelling.
	var again subChanges
	decodeInto(t, phone.do("GET", "api/2/subscriptions/alice/phone.json?since="+strconv.FormatInt(post.Timestamp, 10), "", 200), &again)
	if len(again.Add) != 1 || again.Add[0] != "https://Feeds.Example.org/show.xml" {
		t.Errorf("phone echo %+v", again)
	}

	var lap subChanges
	decodeInto(t, laptop.do("GET", "api/2/subscriptions/alice/laptop.json?since=0", "", 200), &lap)
	if len(lap.Add) != 1 || lap.Add[0] != "https://feeds.example.org/show.xml" {
		t.Fatalf("laptop initial %+v", lap)
	}
	laptop.do("POST", "api/2/subscriptions/alice/laptop.json", `{"remove":["https://feeds.example.org/show.xml"]}`, 200)
	var gone subChanges
	decodeInto(t, phone.do("GET", "api/2/subscriptions/alice/phone.json?since="+strconv.FormatInt(again.Timestamp, 10), "", 200), &gone)
	if len(gone.Remove) != 1 || gone.Remove[0] != "https://Feeds.Example.org/show.xml" {
		t.Errorf("removal on phone %+v", gone)
	}
}
