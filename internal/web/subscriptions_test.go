package web

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
)

type recordQueue struct{ ids []int64 }

func (q *recordQueue) Enqueue(id int64)    { q.ids = append(q.ids, id) }
func (q *recordQueue) EnqueueNew([]string) {}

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

func TestImportUpload(t *testing.T) {
	s := newTestServer(t, nil)
	q := &recordQueue{}
	s.SetFeedQueue(q)
	b := loggedIn(t, s)
	b.get("/subscriptions")
	token := csrfField.FindStringSubmatch(b.last)[1]

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.WriteField("csrf", token)
	mw.WriteField("type", "opml")
	fw, _ := mw.CreateFormFile("file", "subs.opml")
	fw.Write([]byte(`<opml version="2.0"><body><outline xmlUrl="https://a.example/rss"/><outline xmlUrl="https://b.example/rss"/></body></opml>`))
	mw.Close()
	resp, err := b.http.Post(b.srv.URL+"/import", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	_, page := b.get(resp.Header.Get("Location"))
	if !strings.Contains(page, "Imported 2 subscriptions") || len(q.ids) != 2 {
		t.Fatalf("import: %v %s", q.ids, page)
	}
}

func TestUploadsOnlyOnImport(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	s := newTestServer(t, nil)
	b := loggedIn(t, s)
	b.get("/subscriptions")
	token := csrfField.FindStringSubmatch(b.last)[1]

	upload := func(path string, client *http.Client) int {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		mw.WriteField("csrf", token)
		mw.WriteField("type", "opml")
		fw, _ := mw.CreateFormFile("file", "big.opml")
		fw.Write(bytes.Repeat([]byte("x"), 3<<20))
		mw.Close()
		resp, err := client.Post(b.srv.URL+path, mw.FormDataContentType(), &body)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := upload("/login", http.DefaultClient); code != http.StatusUnsupportedMediaType {
		t.Errorf("anonymous upload to /login: %d", code)
	}
	upload("/import", b.http)
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("temporary upload files left behind: %d", len(left))
	}
}
