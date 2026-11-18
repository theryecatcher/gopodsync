package api

import (
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

type changes struct {
	Add        []string   `json:"add"`
	Remove     []string   `json:"remove"`
	UpdateURLs [][]string `json:"update_urls"`
	Timestamp  int64      `json:"timestamp"`
}

type urlQueue struct{ urls []string }

func (q *urlQueue) EnqueueNew(urls []string) { q.urls = append(q.urls, urls...) }

func TestSubscriptionsV2(t *testing.T) {
	e := newEnv(t)
	q := &urlQueue{}
	e.api.SetFeedQueue(q)
	w := e.basic("POST", "api/2/subscriptions/alice/phone.json",
		`{"add":["HTTP://Example.COM:80/feed#x", "https://b.example/rss", "ftp://nope"],"remove":[]}`)
	if w.Code != 200 {
		t.Fatalf("post: %d %s", w.Code, w.Body)
	}
	res := decode[changes](t, w)
	want := [][]string{{"HTTP://Example.COM:80/feed#x", "http://example.com/feed"}, {"ftp://nope", ""}}
	if !reflect.DeepEqual(res.UpdateURLs, want) {
		t.Errorf("update_urls %v", res.UpdateURLs)
	}
	if !reflect.DeepEqual(q.urls, []string{"http://example.com/feed", "https://b.example/rss"}) {
		t.Errorf("queued %v", q.urls)
	}

	// The phone gets its own spelling back so it does not subscribe twice.
	got := decode[changes](t, e.basic("GET", "api/2/subscriptions/alice/phone.json?since="+strconv.FormatInt(res.Timestamp, 10), ""))
	if !reflect.DeepEqual(got.Add, []string{"HTTP://Example.COM:80/feed#x", "https://b.example/rss"}) || len(got.Remove) != 0 {
		t.Errorf("phone since %d: %+v", res.Timestamp, got)
	}
	other := decode[changes](t, e.basic("GET", "api/2/subscriptions/alice/tablet.json?since=0", ""))
	if !reflect.DeepEqual(other.Add, []string{"http://example.com/feed", "https://b.example/rss"}) {
		t.Errorf("tablet: %+v", other)
	}

	if w := e.basic("POST", "api/2/subscriptions/alice/phone.json", `{"add":["https://x/"],"remove":["https://x/"]}`); w.Code != 400 {
		t.Errorf("add and remove same URL: %d", w.Code)
	}
	if w := e.basic("GET", "api/2/subscriptions/alice/phone.json?since=yesterday", ""); w.Code != 400 {
		t.Errorf("bad since: %d", w.Code)
	}
}

func TestSubscriptionsV1(t *testing.T) {
	e := newEnv(t)
	if w := e.basic("PUT", "subscriptions/alice/phone.json", `["https://a.example/rss", {"feed":"https://b.example/rss"}]`); w.Code != 200 {
		t.Fatalf("put json: %d %s", w.Code, w.Body)
	}
	if w := e.basic("PUT", "subscriptions/alice/phone.txt", "https://b.example/rss\n\nhttps://c.example/rss\n"); w.Code != 200 {
		t.Fatalf("put txt: %d %s", w.Code, w.Body)
	}
	urls := decode[[]string](t, e.basic("GET", "subscriptions/alice/phone.json", ""))
	if !reflect.DeepEqual(urls, []string{"https://b.example/rss", "https://c.example/rss"}) {
		t.Errorf("PUT did not replace: %v", urls)
	}
	if txt := e.basic("GET", "subscriptions/alice/phone.txt", "").Body.String(); txt != "https://b.example/rss\nhttps://c.example/rss\n" {
		t.Errorf("txt %q", txt)
	}
	if w := e.basic("PUT", "subscriptions/alice/phone.json", `{"not":"a list"}`); w.Code != 400 {
		t.Errorf("object body: %d", w.Code)
	}

	e.api.db.W.Exec(`INSERT INTO feeds (id, url, title, website, description) VALUES (1, 'https://b.example/rss', 'B & Co <live>', 'https://b.example/', 'Quotes "here"')`)
	e.api.db.W.Exec(`UPDATE subscriptions SET feed = 1 WHERE url = 'https://b.example/rss'`)
	got := e.basic("GET", "subscriptions/alice.opml", "").Body.String()
	golden, err := os.ReadFile("testdata/subscriptions.opml")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(golden) {
		t.Errorf("opml mismatch:\n%s", got)
	}

	all := decode[[]podcastJSON](t, e.basic("GET", "subscriptions/alice.json", ""))
	if len(all) != 2 || all[0].Title != "B & Co <live>" || !strings.HasPrefix(all[0].MygpoLink, "http://example.com/feed?id=") {
		t.Errorf("user list %+v", all)
	}
}
