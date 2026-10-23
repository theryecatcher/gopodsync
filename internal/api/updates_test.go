package api

import (
	"testing"
	"time"
)

func TestUpdates(t *testing.T) {
	e := newEnv(t)
	e.basic("POST", "api/2/subscriptions/alice/phone.json", `{"add":["https://a/feed","https://b/feed"]}`)
	e.basic("POST", "api/2/subscriptions/alice/phone.json", `{"remove":["https://b/feed"]}`)
	d := e.api.db
	d.W.Exec(`INSERT INTO feeds (id, url, title) VALUES (1, 'https://a/feed', 'A Cast')`)
	d.W.Exec(`UPDATE subscriptions SET feed = 1 WHERE url = 'https://a/feed'`)
	old, recent := time.Now().Add(-48*time.Hour).Unix(), time.Now().Unix()
	d.W.Exec(`INSERT INTO episodes (feed, media_url, title, pubdate) VALUES
		(1, 'https://a/old.mp3', 'Old', ?), (1, 'https://a/new.mp3', 'New', ?), (1, 'https://a/played.mp3', 'Played', ?)`, old, recent, old)
	e.basic("POST", "api/2/episodes/alice.json", `[{"podcast":"https://a/feed","episode":"https://a/played.mp3","action":"play","position":30}]`)

	if w := e.basic("GET", "api/2/updates/alice/phone.json", ""); w.Code != 400 {
		t.Errorf("missing since: %d", w.Code)
	}
	since := itoa(time.Now().Add(-time.Hour).Unix())
	got := decode[struct {
		Add []struct {
			URL         string `json:"url"`
			Title       string `json:"title"`
			Subscribers int    `json:"subscribers"`
		} `json:"add"`
		Rem     []string `json:"rem"`
		Updates []struct {
			URL     string           `json:"url"`
			Status  string           `json:"status"`
			Actions []map[string]any `json:"actions"`
		} `json:"updates"`
	}](t, e.basic("GET", "api/2/updates/alice/phone.json?include_actions=true&since="+since, ""))

	if len(got.Add) != 1 || got.Add[0].Title != "A Cast" || got.Add[0].Subscribers != 1 {
		t.Errorf("add %+v", got.Add)
	}
	if len(got.Rem) != 1 || got.Rem[0] != "https://b/feed" {
		t.Errorf("rem %v", got.Rem)
	}
	status := map[string]string{}
	for _, u := range got.Updates {
		status[u.URL] = u.Status
		if u.URL == "https://a/played.mp3" && len(u.Actions) != 1 {
			t.Errorf("actions %v", u.Actions)
		}
	}
	if len(status) != 2 || status["https://a/new.mp3"] != "new" || status["https://a/played.mp3"] != "play" {
		t.Errorf("updates %v", status)
	}
}
