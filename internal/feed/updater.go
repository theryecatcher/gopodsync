package feed

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"sync"
	"time"
)

// ErrRunning is returned by RunAll while a run is in progress.
var ErrRunning = errors.New("feed update already running")

// Source fetches feeds; Fetcher implements it and tests fake it.
type Source interface {
	Fetch(ctx context.Context, url, etag, lastModified string) (*Result, error)
}

// Observer receives fetch outcomes, for metrics. result is ok, not_modified or error.
type Observer interface {
	FeedFetched(result string, d time.Duration)
	FeedRunFinished(t time.Time)
}

// Status describes the current or last run. It holds counts only: feed
// URLs can carry private tokens and the status is shown to every user.
type Status struct {
	Running  bool      `json:"running"`
	Total    int       `json:"total"`
	Done     int       `json:"done"`
	Fetching int       `json:"fetching"`
	LastRun  time.Time `json:"last_run"`
	Errors   int       `json:"errors"`
}

// Updater fetches feeds that need it, on a schedule and on demand.
type Updater struct {
	store    *Store
	fetcher  Source
	workers  int
	interval time.Duration
	log      *slog.Logger
	observer Observer

	queue   chan string
	trigger chan struct{}

	mu      sync.Mutex
	running bool
	status  Status
	current map[string]bool
}

// NewUpdater returns an updater with workers concurrent fetches. An interval
// of 0 disables scheduled runs; enqueued feeds are still fetched.
func NewUpdater(store *Store, f Source, workers int, interval time.Duration, log *slog.Logger) *Updater {
	return &Updater{
		store: store, fetcher: f, workers: max(1, workers), interval: interval, log: log,
		queue: make(chan string, 1024), trigger: make(chan struct{}, 1), current: map[string]bool{},
	}
}

// SetObserver attaches a metrics observer.
func (u *Updater) SetObserver(o Observer) { u.observer = o }

// Enqueue schedules a fetch of one subscription's feed. It never blocks;
// when the queue is full, as after a large import, a full run is triggered
// instead, which fetches every feed not fetched yet.
func (u *Updater) Enqueue(subID int64) {
	url, err := u.store.SubscriptionURL(context.Background(), subID)
	if err != nil {
		u.log.Warn("enqueue feed", "subscription", subID, "err", err)
		return
	}
	select {
	case u.queue <- url:
	default:
		u.Trigger()
	}
}

// Trigger asks Run to start a full run soon. It never blocks.
func (u *Updater) Trigger() {
	select {
	case u.trigger <- struct{}{}:
	default:
	}
}

// Run serves the queue, triggers and the schedule until ctx is done, and
// waits for a run in progress before returning.
func (u *Updater) Run(ctx context.Context) {
	var tick <-chan time.Time
	if u.interval > 0 {
		t := time.NewTicker(u.interval)
		defer t.Stop()
		tick = t.C
	}
	var runs sync.WaitGroup
	defer runs.Wait()
	start := func() {
		// Full runs go in the background so enqueued feeds are not held up.
		runs.Go(func() {
			if _, err := u.RunAll(ctx); err != nil && !errors.Is(err, ErrRunning) && ctx.Err() == nil {
				u.log.Error("feed update failed", "err", err)
			}
		})
	}
	for {
		select {
		case <-ctx.Done():
			return
		case url := <-u.queue:
			u.fetchOne(ctx, url, false)
		case <-u.trigger:
			start()
		case <-tick:
			start()
		}
	}
}

// RunAll fetches every feed that needs an update and returns how many failed.
// Feeds on the same host are fetched one after another.
func (u *Updater) RunAll(ctx context.Context) (int, error) {
	u.mu.Lock()
	if u.running {
		u.mu.Unlock()
		return 0, ErrRunning
	}
	u.running = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.running = false
		u.status.Running = false
		u.status.LastRun = time.Now()
		u.mu.Unlock()
		if u.observer != nil {
			u.observer.FeedRunFinished(time.Now())
		}
	}()

	urls, err := u.store.NeedsUpdate(ctx)
	if err != nil {
		return 0, err
	}
	u.mu.Lock()
	u.status = Status{Running: true, Total: len(urls), LastRun: u.status.LastRun}
	u.mu.Unlock()

	byHost := map[string][]string{}
	var hosts []string
	for _, raw := range urls {
		h := raw
		if p, err := url.Parse(raw); err == nil {
			h = p.Host
		}
		if _, ok := byHost[h]; !ok {
			hosts = append(hosts, h)
		}
		byHost[h] = append(byHost[h], raw)
	}

	work := make(chan []string)
	var wg sync.WaitGroup
	for range min(u.workers, max(1, len(hosts))) {
		wg.Go(func() {
			for group := range work {
				for _, url := range group {
					if ctx.Err() != nil {
						return
					}
					u.fetchOne(ctx, url, true)
				}
			}
		})
	}
	for _, h := range hosts {
		select {
		case work <- byHost[h]:
		case <-ctx.Done():
		}
	}
	close(work)
	wg.Wait()

	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status.Errors, ctx.Err()
}

// fetchOne fetches url unless it is already in flight. Only fetches that
// belong to the run count towards its status.
func (u *Updater) fetchOne(ctx context.Context, url string, inRun bool) {
	u.mu.Lock()
	if u.current[url] {
		if inRun {
			u.status.Done++
		}
		u.mu.Unlock()
		return
	}
	u.current[url] = true
	u.mu.Unlock()

	start := time.Now()
	result, err := u.fetchAndSync(ctx, url)
	if u.observer != nil {
		u.observer.FeedFetched(result, time.Since(start))
	}
	if err != nil {
		u.log.Warn("feed fetch failed", "url", url, "err", err)
	}

	u.mu.Lock()
	delete(u.current, url)
	if inRun {
		u.status.Done++
		if err != nil {
			u.status.Errors++
		}
	}
	u.mu.Unlock()
}

func (u *Updater) fetchAndSync(ctx context.Context, url string) (string, error) {
	known, err := u.store.Known(ctx, url)
	if err != nil {
		return "error", err
	}
	res, fetchErr := u.fetcher.Fetch(ctx, url, known.ETag, known.LastModified)
	var parsed *Feed
	if fetchErr == nil && !res.NotModified {
		parsed, fetchErr = Parse(res.Body)
	}
	if err := u.store.Sync(ctx, url, res, parsed, fetchErr); err != nil {
		return "error", err
	}
	switch {
	case fetchErr != nil:
		return "error", fetchErr
	case res.NotModified:
		return "not_modified", nil
	}
	return "ok", nil
}

// Status returns a snapshot of the current or last run.
func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	st := u.status
	st.Fetching = len(u.current)
	return st
}
