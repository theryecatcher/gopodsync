package feed

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
)

// HostDelay is the pause between two fetches from the same domain.
const HostDelay = time.Second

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

	queue     chan string
	trigger   chan struct{}
	slots     chan struct{}
	hostDelay time.Duration

	mu      sync.Mutex
	running bool
	rerun   bool
	status  Status
	queued  map[string]bool
	current map[string]bool
	gates   map[string]*gate
}

// gate serializes fetches to one domain. Whoever holds lock owns next.
type gate struct {
	lock chan struct{}
	next time.Time
}

// NewUpdater returns an updater with workers concurrent fetches. An interval
// of 0 disables scheduled runs; enqueued feeds are still fetched.
func NewUpdater(store *Store, f Source, workers int, interval time.Duration, log *slog.Logger) *Updater {
	return &Updater{
		store: store, fetcher: f, workers: max(1, workers), interval: interval, log: log,
		queue: make(chan string, 1024), trigger: make(chan struct{}, 1), slots: make(chan struct{}, max(1, workers)),
		hostDelay: HostDelay, queued: map[string]bool{}, current: map[string]bool{}, gates: map[string]*gate{},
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
	u.push(url)
}

// EnqueueNew schedules fetches of the urls that were never fetched, as after
// a client uploads subscriptions. Feeds fetched before wait for the schedule.
func (u *Updater) EnqueueNew(urls []string) {
	fresh, err := u.store.Unfetched(context.Background(), urls)
	if err != nil {
		u.log.Warn("enqueue feeds", "err", err)
		return
	}
	for _, url := range fresh {
		if !u.push(url) {
			return
		}
	}
}

func (u *Updater) push(url string) bool {
	u.mu.Lock()
	if u.queued[url] || u.current[url] {
		u.mu.Unlock()
		return true
	}
	u.queued[url] = true
	u.mu.Unlock()

	select {
	case u.queue <- url:
		return true
	default:
		u.mu.Lock()
		delete(u.queued, url)
		u.mu.Unlock()
		u.Trigger()
		return false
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
// waits for a run in progress before returning. With a schedule, the first
// run starts right away.
func (u *Updater) Run(ctx context.Context) {
	var tick <-chan time.Time
	if u.interval > 0 {
		t := time.NewTicker(u.interval)
		defer t.Stop()
		tick = t.C
	}
	var runs sync.WaitGroup
	defer runs.Wait()
	for range u.workers {
		runs.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case url := <-u.queue:
					u.fetchOne(ctx, url, false)
				}
			}
		})
	}
	start := func() {
		// Full runs go in the background so enqueued feeds are not held up.
		runs.Go(func() {
			if _, err := u.RunAll(ctx); err != nil && !errors.Is(err, ErrRunning) && ctx.Err() == nil {
				u.log.Error("feed update failed", "err", err)
			}
		})
	}
	if tick != nil {
		start()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-u.trigger:
			start()
		case <-tick:
			start()
		}
	}
}

// RunAll fetches every feed that needs an update and returns how many failed.
// A call refused with ErrRunning makes the run in progress go again once it
// finishes, so feeds that overflowed the queue meanwhile are not left for the
// next tick.
func (u *Updater) RunAll(ctx context.Context) (int, error) {
	u.mu.Lock()
	if u.running {
		u.rerun = true
		u.mu.Unlock()
		return 0, ErrRunning
	}
	u.running = true
	u.mu.Unlock()

	failed := 0
	for {
		n, err := u.run(ctx)
		failed += n
		u.mu.Lock()
		if err == nil && u.rerun {
			u.rerun = false
			u.mu.Unlock()
			continue
		}
		u.running = false
		u.rerun = false
		u.status.Running = false
		u.status.LastRun = time.Now()
		u.evictGatesLocked(u.status.LastRun)
		u.mu.Unlock()
		if u.observer != nil {
			u.observer.FeedRunFinished(time.Now())
		}
		return failed, err
	}
}

// run fetches the feeds that need an update once. Feeds on the same domain go
// to one worker, so workers do not wait on each other's gates.
func (u *Updater) run(ctx context.Context) (int, error) {
	urls, err := u.store.NeedsUpdate(ctx)
	if err != nil {
		return 0, err
	}
	u.mu.Lock()
	u.status = Status{Running: true, Total: len(urls), LastRun: u.status.LastRun}
	u.mu.Unlock()

	byDomain := map[string][]string{}
	var domains []string
	for _, raw := range urls {
		h := domain(raw)
		if _, ok := byDomain[h]; !ok {
			domains = append(domains, h)
		}
		byDomain[h] = append(byDomain[h], raw)
	}

	work := make(chan []string)
	var wg sync.WaitGroup
	for range min(u.workers, max(1, len(domains))) {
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
	for _, h := range domains {
		select {
		case work <- byDomain[h]:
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
	if !inRun {
		delete(u.queued, url)
	}
	if u.current[url] {
		if inRun {
			u.status.Done++
		}
		u.mu.Unlock()
		return
	}
	u.current[url] = true
	u.mu.Unlock()

	var result string
	var err error
	if release, ok := u.enter(ctx, domain(url)); ok {
		start := time.Now()
		result, err = u.fetchAndSync(ctx, url)
		release()
		if u.observer != nil {
			u.observer.FeedFetched(result, time.Since(start))
		}
		if err != nil {
			u.log.Warn("feed fetch failed", "host", redactURL(url), "err", redactErr(err))
		}
	} else {
		err = ctx.Err()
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

// enter waits for the domain's gate, its delay and a free worker slot. The
// gate comes first so a fetch waiting on a busy domain holds no slot.
func (u *Updater) enter(ctx context.Context, domain string) (release func(), ok bool) {
	u.mu.Lock()
	if len(u.gates) > 1000 {
		u.evictGatesLocked(time.Now())
	}
	g := u.gates[domain]
	if g == nil {
		g = &gate{lock: make(chan struct{}, 1)}
		u.gates[domain] = g
	}
	u.mu.Unlock()

	select {
	case g.lock <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	}
	if wait := time.Until(g.next); wait > 0 {
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			<-g.lock
			return nil, false
		}
	}
	select {
	case u.slots <- struct{}{}:
	case <-ctx.Done():
		<-g.lock
		return nil, false
	}
	return func() {
		<-u.slots
		g.next = time.Now().Add(u.hostDelay)
		<-g.lock
	}, true
}

// evictGatesLocked drops idle domain gates whose politeness delay has elapsed.
// Caller must hold u.mu.
func (u *Updater) evictGatesLocked(now time.Time) {
	for d, g := range u.gates {
		select {
		case g.lock <- struct{}{}:
			if !g.next.After(now) {
				delete(u.gates, d)
			}
			<-g.lock
		default:
		}
	}
}

// domain returns the registrable domain of a feed URL, so shows hosted on
// per show subdomains of one service share a gate.
func domain(raw string) string {
	p, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	h := p.Hostname()
	if net.ParseIP(h) != nil {
		return h
	}
	if d, err := publicsuffix.EffectiveTLDPlusOne(h); err == nil {
		return d
	}
	return h
}

// redactURL strips userinfo, path and query so private feed tokens never reach logs.
func redactURL(raw string) string {
	p, err := url.Parse(raw)
	if err != nil || p.Host == "" {
		return "<redacted>"
	}
	return p.Scheme + "://" + p.Host
}

// redactErr removes raw URLs wrapped by net/http *url.Error before logging.
func redactErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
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
