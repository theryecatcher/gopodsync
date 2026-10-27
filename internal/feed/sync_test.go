package feed

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db"
	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
)

const feedURL = "https://example.org/feed.xml"

func seed(t *testing.T) *db.DB {
	t.Helper()
	d := dbtest.New(t)
	for _, q := range []string{
		"INSERT INTO users (id, name, password, created) VALUES (1, 'a', 'x', 0), (2, 'b', 'x', 0)",
		"INSERT INTO subscriptions (id, user, url, changed) VALUES (1, 1, '" + feedURL + "', 100), (2, 2, '" + feedURL + "', 100)",
		"INSERT INTO episode_actions (user, subscription, episode_url, action, timestamp, uploaded) VALUES (1, 1, 'https://cdn.example.org/2.mp3', 'play', 0, 100)",
	} {
		if _, err := d.W.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func count(t *testing.T, d *db.DB, q string) int {
	t.Helper()
	var n int
	if err := d.R.QueryRow(q).Scan(&n); err != nil {
		t.Fatal(q, err)
	}
	return n
}

func TestSync(t *testing.T) {
	ctx := context.Background()
	d := seed(t)
	s := NewStore(d)
	f, _ := Parse(load(t, "rss.xml"))

	if err := s.Sync(ctx, feedURL, &Result{ETag: `"e1"`}, f, nil); err != nil {
		t.Fatal(err)
	}
	if count(t, d, "SELECT count(*) FROM subscriptions WHERE feed IS NOT NULL") != 2 {
		t.Error("subscriptions of both users not linked")
	}
	if count(t, d, "SELECT count(*) FROM episodes") != 2 || count(t, d, "SELECT count(*) FROM episode_actions WHERE episode IS NOT NULL") != 1 {
		t.Error("episodes or action link missing")
	}
	if k, _ := s.Known(ctx, feedURL); k.ETag != `"e1"` {
		t.Errorf("validators %+v", k)
	}

	// A failed fetch keeps the metadata and records the error.
	if err := s.Sync(ctx, feedURL, nil, nil, errors.New("HTTP 500")); err != nil {
		t.Fatal(err)
	}
	var title, lastErr string
	d.R.QueryRow("SELECT title, last_error FROM feeds").Scan(&title, &lastErr)
	if title != "Example & Friends" || lastErr != "HTTP 500" {
		t.Errorf("after error: %q %q", title, lastErr)
	}
	s.Sync(ctx, feedURL, &Result{NotModified: true}, nil, nil)
	if count(t, d, "SELECT count(*) FROM feeds WHERE last_error IS NULL AND title IS NOT NULL") != 1 {
		t.Error("not modified did not clear the error")
	}
}

func TestNeedsUpdate(t *testing.T) {
	ctx := context.Background()
	d := seed(t)
	s := NewStore(d)
	s.now = func() time.Time { return time.Unix(200, 0) }

	if got, _ := s.NeedsUpdate(ctx); !reflect.DeepEqual(got, []string{feedURL}) {
		t.Fatalf("never fetched: %v", got)
	}
	s.Sync(ctx, feedURL, &Result{NotModified: true}, nil, nil)
	if got, _ := s.NeedsUpdate(ctx); len(got) != 0 {
		t.Fatalf("fresh feed: %v", got)
	}
	d.W.Exec("INSERT INTO episode_actions (user, subscription, episode_url, action, timestamp, uploaded) VALUES (1, 1, 'x', 'play', 0, 300)")
	if got, _ := s.NeedsUpdate(ctx); len(got) != 0 {
		t.Fatalf("play action triggered a fetch: %v", got)
	}
	d.W.Exec("INSERT INTO episode_actions (user, subscription, episode_url, action, timestamp, uploaded) VALUES (2, 2, 'y', 'download', 0, 300)")
	if got, _ := s.NeedsUpdate(ctx); len(got) != 1 {
		t.Fatalf("download action did not trigger: %v", got)
	}
	d.W.Exec("UPDATE subscriptions SET deleted = 1")
	if got, _ := s.NeedsUpdate(ctx); len(got) != 0 {
		t.Fatalf("deleted subscriptions fetched: %v", got)
	}
}

type fakeSource struct {
	mu      sync.Mutex
	active  map[string]int
	maxHost int
	calls   atomic.Int32
	body    []byte
}

func (f *fakeSource) Fetch(_ context.Context, url, _, _ string) (*Result, error) {
	f.calls.Add(1)
	host := strings.Split(url, "/")[2]
	f.mu.Lock()
	f.active[host]++
	f.maxHost = max(f.maxHost, f.active[host])
	f.mu.Unlock()
	time.Sleep(5 * time.Millisecond)
	f.mu.Lock()
	f.active[host]--
	f.mu.Unlock()
	if strings.Contains(url, "broken") {
		return nil, errors.New("HTTP 404")
	}
	return &Result{Body: f.body}, nil
}

func TestUpdaterRunAll(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)
	d.W.Exec("INSERT INTO users (id, name, password, created) VALUES (1, 'a', 'x', 0)")
	urls := []string{"https://one.example/a", "https://one.example/b", "https://one.example/c", "https://two.example/a", "https://two.example/broken"}
	for i, u := range urls {
		d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (?, 1, ?, 0)", i+1, u)
	}
	src := &fakeSource{active: map[string]int{}, body: load(t, "rss.xml")}
	u := NewUpdater(NewStore(d), src, 2, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))

	errs, err := u.RunAll(ctx)
	if err != nil || errs != 1 || src.calls.Load() != 5 {
		t.Fatalf("errs %d err %v calls %d", errs, err, src.calls.Load())
	}
	if src.maxHost != 1 {
		t.Errorf("%d concurrent fetches to one host", src.maxHost)
	}
	st := u.Status()
	b, _ := json.Marshal(st)
	var shape map[string]any
	json.Unmarshal(b, &shape)
	for _, k := range []string{"running", "total", "done", "current", "last_run", "errors"} {
		if _, ok := shape[k]; !ok {
			t.Errorf("status lacks %s: %s", k, b)
		}
	}
	if st.Running || st.Total != 5 || st.Done != 5 || st.Errors != 1 {
		t.Errorf("status %+v", st)
	}
	if errs, _ := u.RunAll(ctx); errs != 0 || src.calls.Load() != 5 {
		t.Errorf("second run refetched fresh feeds: calls %d", src.calls.Load())
	}
}
