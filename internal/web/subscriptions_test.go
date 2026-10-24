package web

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
)

type recordQueue struct{ ids []int64 }

func (q *recordQueue) Enqueue(id int64) { q.ids = append(q.ids, id) }

func TestSubscriptionsPage(t *testing.T) {
	s := newTestServer(t, nil)
	q := &recordQueue{}
	s.SetFeedQueue(q)
	b := loggedIn(t, s)

	b.get("/subscriptions")
	b.post("/subscriptions", url.Values{"do": {"subscribe"}, "feed_url": {"HTTPS://Example.com/feed.xml"}})
	if !strings.Contains(b.last, "Subscribed.") || !strings.Contains(b.last, "https://example.com/feed.xml") || len(q.ids) != 1 {
		t.Fatalf("subscribe: %v %s", q.ids, b.last)
	}
	b.post("/subscriptions", url.Values{"do": {"subscribe"}, "feed_url": {"https://example.com/feed.xml"}})
	if !strings.Contains(b.last, "already subscribed") {
		t.Fatalf("duplicate: %s", b.last)
	}
	b.post("/subscriptions", url.Values{"do": {"subscribe"}, "feed_url": {"javascript:alert(1)"}})
	if !strings.Contains(b.last, "not a valid feed URL") {
		t.Fatalf("invalid URL: %s", b.last)
	}

	id := regexp.MustCompile(`name="id" value="(\d+)"`).FindStringSubmatch(b.last)[1]
	b.post("/subscriptions", url.Values{"do": {"unsubscribe"}, "id": {id}})
	if !strings.Contains(b.last, "Unsubscribed.") || !strings.Contains(b.last, "No subscriptions yet") {
		t.Fatalf("unsubscribe: %s", b.last)
	}
}
