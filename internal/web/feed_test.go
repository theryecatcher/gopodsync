package web

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestFeedPage(t *testing.T) {
	s := newTestServer(t, nil)
	b := loggedIn(t, s)
	d := s.db
	d.W.Exec("INSERT INTO users (id, name, password, created) VALUES (99, 'mallory', 'x', 0)")
	d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (1, 1, 'https://bare.example/feed', 0), (2, 1, 'https://full.example/feed', 0), (3, 99, 'https://other.example/feed', 0)")
	d.W.Exec(`INSERT INTO feeds (id, url, title, description) VALUES (1, 'https://full.example/feed', 'Full Cast', '<p>About <a href="javascript:x">it</a></p>')`)
	d.W.Exec("UPDATE subscriptions SET feed = 1 WHERE id = 2")
	d.W.Exec("INSERT INTO episodes (feed, media_url, title, duration, pubdate) VALUES (1, 'https://full.example/1.mp3', 'One', 600, 1800000000), (1, 'https://full.example/2.mp3', NULL, NULL, 1700000000)")
	d.W.Exec(`INSERT INTO episode_actions (user, subscription, episode_url, action, timestamp, uploaded, position, total)
		VALUES (1, 2, 'https://full.example/1.mp3', 'play', 1, 1, 120, 600), (1, 2, 'https://full.example/1.mp3', 'play', 2, 2, 300, 600)`)

	if code, page := b.get("/feed?id=1"); code != 200 || !strings.Contains(page, "No information is available") {
		t.Errorf("bare feed %d: %s", code, page)
	}
	code, page := b.get("/feed?id=2")
	if code != 200 || !strings.Contains(page, "Full Cast") || !strings.Contains(page, `data-pos="300"`) || !strings.Contains(page, ">2.mp3<") || !strings.Contains(page, `value="unsubscribe"`) {
		t.Errorf("full feed %d: %s", code, page)
	}
	if strings.Contains(page, "javascript:") {
		t.Error("javascript link rendered")
	}
	if code, page := b.get("/feed?id=2&actions"); code != 200 || strings.Count(page, "<th scope=\"row\">play</th>") != 2 {
		t.Errorf("actions %d: %s", code, page)
	}
	if code, _ := b.get("/feed?id=3"); code != 404 {
		t.Errorf("other user's feed: %d", code)
	}

	q := &recordQueue{}
	s.SetFeedQueue(q)
	b.get("/feed?id=2")
	if _, page := b.post("/feed/refresh", url.Values{"id": {"2"}}); !strings.Contains(page, "Refreshing") || !slices.Equal(q.ids, []int64{2}) {
		t.Errorf("refresh queued %v: %s", q.ids, page)
	}
	if code, _ := b.post("/feed/refresh", url.Values{"id": {"3"}}); code != 404 || len(q.ids) != 1 {
		t.Errorf("refreshed another user's feed: %d %v", code, q.ids)
	}
}

func TestStatsPageEmpty(t *testing.T) {
	s := newTestServer(t, nil)
	b := loggedIn(t, s)
	code, page := b.get("/stats")
	if code != 200 || !strings.Contains(page, "This server") || !strings.Contains(page, "0 min") {
		t.Fatalf("stats %d: %s", code, page)
	}
}
