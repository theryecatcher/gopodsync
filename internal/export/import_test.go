package export

import (
	"bytes"
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/theryecatcher/gopodsync/internal/subs"
)

func TestImportOPML(t *testing.T) {
	d, store := fixture(t)
	d.W.Exec("INSERT INTO users (id, name, password, created) VALUES (2, 'bob', 'x', 0)")
	f, err := os.Open("testdata/subscriptions.opml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var queued []int64
	res, err := ImportOPML(context.Background(), store, 2, f, func(id int64) { queued = append(queued, id) })
	if err != nil || res.Subscriptions != 2 || len(queued) != 2 {
		t.Fatalf("import %+v %v queued %v", res, err, queued)
	}
	latin1 := "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><opml version=\"1.0\"><body><outline text=\"Caf\xe9\" xmlUrl=\"https://latin.example/rss\"/></body></opml>"
	if res, err := ImportOPML(context.Background(), store, 2, strings.NewReader(latin1), func(int64) {}); err != nil || res.Subscriptions != 1 {
		t.Fatalf("latin1 %+v %v", res, err)
	}
	nested := `<opml version="2.0"><body><outline text="Folder"><outline xmlUrl="https://april.org/lav.xml"/><outline xmlUrl="itpc://new.example/rss"/><outline xmlUrl="mailto:x"/></outline></body></opml>`
	res, err = ImportOPML(context.Background(), store, 2, bytes.NewReader([]byte(nested)), func(int64) {})
	if err != nil || res.Subscriptions != 1 || res.Skipped != 2 {
		t.Fatalf("nested %+v %v", res, err)
	}

	deep := "<opml version=\"2.0\"><body>" + strings.Repeat("<outline text=\"x\">", maxOPMLDepth+2) +
		strings.Repeat("</outline>", maxOPMLDepth+2) + "</body></opml>"
	if _, err := ImportOPML(context.Background(), store, 2, strings.NewReader(deep), func(int64) {}); !errors.Is(err, ErrFormat) {
		t.Fatalf("deep nesting accepted: %v", err)
	}
}

// Import stamps new state with the import time so devices sync it.
var volatile = regexp.MustCompile(`"(exported|uploaded|user)":"[^"]*"|"changed":\d+`)

func TestJSONRoundTrip(t *testing.T) {
	ctx := context.Background()
	d, store := fixture(t)
	d.W.Exec("INSERT INTO users (id, name, password, created) VALUES (2, 'bob', 'x', 0)")
	now := time.Now()

	var first bytes.Buffer
	if err := WriteJSON(ctx, &first, store, 1, "alice", now); err != nil {
		t.Fatal(err)
	}
	res, err := ImportJSON(ctx, store, 2, bytes.NewReader(first.Bytes()), func(int64) {})
	if err != nil {
		t.Fatal(err)
	}
	if res.Devices != 2 || res.Subscriptions != 1 || res.Actions != 2 {
		t.Errorf("first import %+v", res)
	}
	var second bytes.Buffer
	WriteJSON(ctx, &second, store, 2, "bob", now)
	if a, b := volatile.ReplaceAllString(first.String(), ""), volatile.ReplaceAllString(second.String(), ""); a != b {
		t.Errorf("round trip differs:\n%s\n%s", a, b)
	}

	res, err = ImportJSON(ctx, store, 2, bytes.NewReader(first.Bytes()), func(int64) {})
	if err != nil || res.Devices != 0 || res.Subscriptions != 0 || res.Actions != 0 {
		t.Errorf("second import not idempotent: %+v %v", res, err)
	}
	if acts, _ := store.ListActions(ctx, 2, subs.ActionFilter{}); len(acts) != 2 {
		t.Errorf("actions after two imports %d", len(acts))
	}
	if _, err := ImportJSON(ctx, store, 2, bytes.NewReader([]byte(`{"version":9}`)), func(int64) {}); err == nil {
		t.Error("unknown version accepted")
	}
}

func TestImportJSONEdgeCases(t *testing.T) {
	ctx := context.Background()
	d, store := fixture(t)
	d.W.Exec("INSERT INTO users (id, name, password, created) VALUES (2, 'bob', 'x', 0)")
	none := func(int64) {}

	// A bad device id is caught before anything is written.
	bad := `{"version":1,"devices":[{"id":"ok"}],"subscriptions":[{"url":"https://x/feed","devices":["bad/id"]}],"actions":[]}`
	if _, err := ImportJSON(ctx, store, 2, strings.NewReader(bad), none); !errors.Is(err, ErrFormat) {
		t.Fatalf("bad device: %v", err)
	}
	if devs, _ := store.List(ctx, 2); len(devs) != 0 {
		t.Fatalf("devices written before validation: %v", devs)
	}

	// A broken action at the end fails the import; fixing the file and
	// importing again completes it without duplicates.
	doc := func(last string) string {
		return `{"version":1,"devices":[{"id":"a"},{"id":"b"}],"subscriptions":[],"actions":[
			{"podcast":"https://x/feed","episode":"https://x/1.mp3","action":"play","timestamp":"2026-01-01T00:00:00Z","device":"a"},` + last + `]}`
	}
	if _, err := ImportJSON(ctx, store, 2, strings.NewReader(doc(`{"podcast":"https://x/feed","action":"play"}`)), none); !errors.Is(err, ErrFormat) {
		t.Fatalf("broken action: %v", err)
	}
	res, err := ImportJSON(ctx, store, 2, strings.NewReader(doc(`{"podcast":"https://x/feed","episode":"https://x/2.mp3","action":"play","device":"b"}`)), none)
	if err != nil || res.Actions != 2 {
		t.Fatalf("retry %+v %v", res, err)
	}

	// Two devices in one group stay grouped, and a deleted subscription in the
	// file does not drop one the user still follows.
	store.AddForUser(ctx, 2, "https://kept/feed", 1)
	grouped := `{"version":1,"devices":[{"id":"a","sync_group":7},{"id":"b","sync_group":7}],
		"subscriptions":[{"url":"https://kept/feed","deleted":true,"changed":5,"devices":[]},{"url":"https://g/feed","devices":["a","b"]}],"actions":[]}`
	if _, err := ImportJSON(ctx, store, 2, strings.NewReader(grouped), none); err != nil {
		t.Fatal(err)
	}
	synced, _, _ := store.SyncStatus(ctx, 2)
	if len(synced) != 1 || len(synced[0]) != 2 {
		t.Errorf("groups %v", synced)
	}
	active, _ := store.ListForUser(ctx, 2)
	urls := map[string]bool{}
	for _, s := range active {
		urls[s.URL] = true
	}
	if !urls["https://kept/feed"] || !urls["https://g/feed"] {
		t.Errorf("active %v", urls)
	}
}
