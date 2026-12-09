package feed

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/url"
	"reflect"
	"slices"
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
	ended   map[string]time.Time
	minGap  time.Duration
	calls   atomic.Int32
	body    []byte
}

func (f *fakeSource) Fetch(_ context.Context, url, _, _ string) (*Result, error) {
	f.calls.Add(1)
	host := domain(url)
	f.mu.Lock()
	f.active[host]++
	f.maxHost = max(f.maxHost, f.active[host])
	if end, ok := f.ended[host]; ok {
		gap := time.Since(end)
		if f.minGap == 0 || gap < f.minGap {
			f.minGap = gap
		}
	}
	f.mu.Unlock()
	time.Sleep(5 * time.Millisecond)
	f.mu.Lock()
	f.active[host]--
	if f.ended != nil {
		f.ended[host] = time.Now()
	}
	f.mu.Unlock()
	if strings.Contains(url, "broken") {
		return nil, errors.New("HTTP 404")
	}
	if strings.Contains(url, "garbage") {
		return &Result{Body: []byte("<html>not a feed</html>"), ETag: `"g"`}, nil
	}
	return &Result{Body: f.body}, nil
}

func TestUpdaterRunAll(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)
	d.W.Exec("INSERT INTO users (id, name, password, created) VALUES (1, 'a', 'x', 0)")
	urls := []string{"https://one.example/a", "https://a.one.example/b", "https://b.one.example:8443/c", "https://two.example/a", "https://two.example/broken"}
	for i, u := range urls {
		d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (?, 1, ?, 0)", i+1, u)
	}
	src := &fakeSource{active: map[string]int{}, body: load(t, "rss.xml")}
	u := NewUpdater(NewStore(d), src, 2, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	u.hostDelay = 0

	errs, err := u.RunAll(ctx)
	if err != nil || errs != 1 || src.calls.Load() != 5 {
		t.Fatalf("errs %d err %v calls %d", errs, err, src.calls.Load())
	}
	if src.maxHost != 1 {
		t.Errorf("%d concurrent fetches to one domain", src.maxHost)
	}
	st := u.Status()
	b, _ := json.Marshal(st)
	var shape map[string]any
	json.Unmarshal(b, &shape)
	for _, k := range []string{"running", "total", "done", "fetching", "last_run", "errors"} {
		if _, ok := shape[k]; !ok {
			t.Errorf("status lacks %s: %s", k, b)
		}
	}
	if st.Running || st.Total != 5 || st.Done != 5 || st.Errors != 1 {
		t.Errorf("status %+v", st)
	}
	u.mu.Lock()
	leftGates := len(u.gates)
	u.mu.Unlock()
	if leftGates != 0 {
		t.Errorf("idle gates not evicted after RunAll: %d left", leftGates)
	}
	if errs, _ := u.RunAll(ctx); errs != 0 || src.calls.Load() != 5 {
		t.Errorf("second run refetched fresh feeds: calls %d", src.calls.Load())
	}
}

func TestQueueAndRunShareDomainGate(t *testing.T) {
	d := dbtest.New(t)
	d.W.Exec("INSERT INTO users (id, name, password, created) VALUES (1, 'a', 'x', 0)")
	for i, h := range []string{"a", "b", "c", "d"} {
		d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (?, 1, ?, 0)", i+1, "https://"+h+".host.example/feed")
	}
	src := &fakeSource{active: map[string]int{}, ended: map[string]time.Time{}, body: load(t, "rss.xml")}
	u := NewUpdater(NewStore(d), src, 4, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	u.hostDelay = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go u.Run(ctx)

	u.Enqueue(3)
	u.Enqueue(4)
	if _, err := u.RunAll(ctx); err != nil {
		t.Fatal(err)
	}
	for src.calls.Load() < 4 {
		time.Sleep(time.Millisecond)
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if src.maxHost != 1 {
		t.Errorf("%d concurrent fetches to one domain", src.maxHost)
	}
	if src.minGap < u.hostDelay {
		t.Errorf("fetches %v apart, want at least %v", src.minGap, u.hostDelay)
	}
}

func TestEnqueueNewSkipsFetchedFeeds(t *testing.T) {
	d := dbtest.New(t)
	if _, err := d.W.Exec("INSERT INTO feeds (url, last_fetch) VALUES ('https://a.example/feed', 1), ('https://b.example/feed', NULL)"); err != nil {
		t.Fatal(err)
	}
	u := NewUpdater(NewStore(d), &fakeSource{}, 1, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))

	u.EnqueueNew([]string{"https://a.example/feed", "https://b.example/feed", "https://c.example/feed"})
	u.EnqueueNew([]string{"https://b.example/feed", "https://c.example/feed"})
	close(u.queue)
	var got []string
	for url := range u.queue {
		got = append(got, url)
	}
	if !slices.Equal(got, []string{"https://b.example/feed", "https://c.example/feed"}) {
		t.Errorf("queued %v", got)
	}
}

func TestFailedFeedsRetryAfterBackoff(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)
	d.W.Exec("INSERT INTO users (id, name, password, created) VALUES (1, 'a', 'x', 0)")
	d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (1, 1, 'https://x.example/broken', 0), (2, 1, 'https://y.example/garbage', 0)")
	store := NewStore(d)
	now := time.Unix(1_800_000_000, 0)
	store.now = func() time.Time { return now }
	u := NewUpdater(store, &fakeSource{active: map[string]int{}}, 2, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))

	if errs, _ := u.RunAll(ctx); errs != 2 {
		t.Fatalf("errors %d", errs)
	}
	if k, _ := store.Known(ctx, "https://y.example/garbage"); k.ETag != "" {
		t.Error("etag stored for an unparsable body, the feed would 304 forever")
	}
	if got, _ := store.NeedsUpdate(ctx); len(got) != 0 {
		t.Fatalf("retried before backoff: %v", got)
	}
	now = now.Add(RetryAfter)
	if got, _ := store.NeedsUpdate(ctx); len(got) != 2 {
		t.Fatalf("not retried after backoff: %v", got)
	}
}

type blockingSource struct{ started chan struct{} }

func (b *blockingSource) Fetch(ctx context.Context, _, _, _ string) (*Result, error) {
	b.started <- struct{}{}
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestRunAllCancelled(t *testing.T) {
	d := dbtest.New(t)
	d.W.Exec("INSERT INTO users (id, name, password, created) VALUES (1, 'a', 'x', 0)")
	for i, h := range []string{"a", "b", "c"} {
		d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (?, 1, ?, 0)", i+1, "https://"+h+".example/feed")
	}
	src := &blockingSource{started: make(chan struct{}, 3)}
	u := NewUpdater(NewStore(d), src, 3, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { _, err := u.RunAll(ctx); done <- err }()
	<-src.started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunAll did not return after cancel")
	}
	if u.Status().Running {
		t.Error("still running")
	}
}

type gatedSource struct {
	fakeSource
	started, release chan struct{}
}

func (g *gatedSource) Fetch(ctx context.Context, url, etag, lm string) (*Result, error) {
	if g.calls.Load() == 0 {
		close(g.started)
		<-g.release
	}
	return g.fakeSource.Fetch(ctx, url, etag, lm)
}

func TestRefusedRunRunsAgain(t *testing.T) {
	d := dbtest.New(t)
	d.W.Exec("INSERT INTO users (id, name, password, created) VALUES (1, 'a', 'x', 0)")
	d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (1, 1, 'https://a.example/feed', 0)")
	src := &gatedSource{fakeSource{active: map[string]int{}, body: load(t, "rss.xml")}, make(chan struct{}), make(chan struct{})}
	u := NewUpdater(NewStore(d), src, 2, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))

	done := make(chan struct{})
	go func() {
		u.RunAll(context.Background())
		close(done)
	}()
	<-src.started
	d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (2, 1, 'https://b.example/feed', 0)")
	if _, err := u.RunAll(context.Background()); !errors.Is(err, ErrRunning) {
		t.Fatalf("second run: %v", err)
	}
	close(src.release)
	<-done
	if n := src.calls.Load(); n != 2 {
		t.Errorf("%d fetches, the feed added during the run was left for the next tick", n)
	}
}

func TestRedactFeedLog(t *testing.T) {
	raw := "https://user:secret@feeds.example.org/feeds/tok123?auth=xyz"
	if got := redactURL(raw); got != "https://feeds.example.org" {
		t.Errorf("redactURL = %q", got)
	}
	if got := redactURL("://bad"); got != "<redacted>" {
		t.Errorf("bad redactURL = %q", got)
	}
	inner := errors.New("timeout")
	if got := redactErr(&url.Error{Op: "Get", URL: raw, Err: inner}); !errors.Is(got, inner) || strings.Contains(got.Error(), "tok123") {
		t.Errorf("redactErr = %v", got)
	}
}

func TestSyncSanitizesLastError(t *testing.T) {
	ctx := context.Background()
	d := seed(t)
	s := NewStore(d)

	secretURL := "https://user:secret@feeds.example.org/private/tok999?key=abc"
	cases := []struct {
		err  error
		want string
	}{
		{
			err:  &url.Error{Op: "Get", URL: secretURL, Err: &net.DNSError{Err: "no such host", Name: "feeds.example.org", Server: "10.96.0.10:53"}},
			want: "DNS lookup failed",
		},
		{
			err:  &url.Error{Op: "Get", URL: secretURL, Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}},
			want: "connection failed",
		},
		{
			err:  &url.Error{Op: "Get", URL: secretURL, Err: ErrPrivateAddress},
			want: ErrPrivateAddress.Error(),
		},
		{
			err:  &url.Error{Op: "Get", URL: secretURL, Err: context.DeadlineExceeded},
			want: "request timed out",
		},
		{
			err:  HTTPStatusError{Code: 404},
			want: "HTTP 404",
		},
		{
			err:  ErrNotFeed,
			want: ErrNotFeed.Error(),
		},
		{
			err:  &url.Error{Op: "Get", URL: secretURL, Err: errors.New("internal detail 10.0.0.5")},
			want: "feed fetch failed",
		},
	}

	for _, tc := range cases {
		if err := s.Sync(ctx, feedURL, nil, nil, tc.err); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := d.R.QueryRow("SELECT last_error FROM feeds WHERE url = ?", feedURL).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("%v -> %q, want %q", tc.err, got, tc.want)
		}
		for _, leak := range []string{"secret", "tok999", "10.96.0.10", "10.0.0.5"} {
			if strings.Contains(got, leak) {
				t.Errorf("last_error leaked %q: %q", leak, got)
			}
		}
	}
}

func TestSyncDoesNotLinkOtherFeedsActions(t *testing.T) {
	ctx := context.Background()
	d := seed(t)
	s := NewStore(d)

	// User 2 subscribes to an unrelated feed and has an unlinked action for the same media URL.
	if _, err := d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (3, 2, 'https://other.example/feed.xml', 100)"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec("INSERT INTO episode_actions (user, subscription, episode_url, action, timestamp, uploaded) VALUES (2, 3, 'https://cdn.example.org/2.mp3', 'play', 0, 100)"); err != nil {
		t.Fatal(err)
	}

	f, _ := Parse(load(t, "rss.xml"))
	if err := s.Sync(ctx, feedURL, &Result{ETag: `"e1"`}, f, nil); err != nil {
		t.Fatal(err)
	}
	if got := count(t, d, "SELECT count(*) FROM episode_actions WHERE subscription = 1 AND episode IS NOT NULL"); got != 1 {
		t.Errorf("own subscription action not linked: %d", got)
	}
	if got := count(t, d, "SELECT count(*) FROM episode_actions WHERE subscription = 3 AND episode IS NOT NULL"); got != 0 {
		t.Errorf("unrelated subscription action linked across feeds: %d", got)
	}
}
