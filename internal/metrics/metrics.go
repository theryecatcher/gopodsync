// Package metrics exposes Prometheus metrics on a separate listener.
package metrics

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/theryecatcher/gopodsync/internal/buildinfo"
	"github.com/theryecatcher/gopodsync/internal/db"
)

// Metrics holds the collectors. It implements the observer hooks of the web
// server, the auth resolver and the feed updater, so those packages do not
// depend on Prometheus.
type Metrics struct {
	reg          *prometheus.Registry
	requests     *prometheus.CounterVec
	duration     *prometheus.HistogramVec
	authFailures *prometheus.CounterVec
	fetches      *prometheus.CounterVec
	fetchTime    prometheus.Histogram
	lastRun      prometheus.Gauge
}

// New registers every collector. The database collector refreshes its
// counts at most every 30 seconds.
func New(d *db.DB) *Metrics {
	m := &Metrics{
		reg: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gopodsync_http_requests_total", Help: "HTTP requests by method, route pattern and status.",
		}, []string{"method", "route", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "gopodsync_http_request_duration_seconds", Help: "HTTP request duration by route pattern.",
			Buckets: prometheus.DefBuckets,
		}, []string{"route"}),
		authFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gopodsync_auth_failures_total", Help: "Failed authentications by method.",
		}, []string{"method"}),
		fetches: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gopodsync_feed_fetches_total", Help: "Feed fetches by result.",
		}, []string{"result"}),
		fetchTime: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "gopodsync_feed_fetch_duration_seconds", Help: "Feed fetch and store duration.",
			Buckets: []float64{.1, .25, .5, 1, 2.5, 5, 10},
		}),
		lastRun: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "gopodsync_feed_update_last_run_timestamp_seconds", Help: "When the last feed update run finished.",
		}),
	}
	info := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "gopodsync_build_info", Help: "Build version.",
	}, []string{"version", "commit"})
	info.WithLabelValues(buildinfo.Version, buildinfo.ShortCommit()).Set(1)

	// Pre create the known label values so they show up before the first event.
	for _, r := range []string{"ok", "not_modified", "error"} {
		m.fetches.WithLabelValues(r)
	}
	for _, method := range []string{"token", "password", "app_password", "session"} {
		m.authFailures.WithLabelValues(method)
	}

	m.reg.MustRegister(m.requests, m.duration, m.authFailures, m.fetches, m.fetchTime, m.lastRun, info,
		newDBCollector(d), collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return m
}

// Handler serves the registry.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{
		MaxRequestsInFlight: 4,
		Timeout:             10 * time.Second,
	})
}

var methods = map[string]bool{"GET": true, "HEAD": true, "POST": true, "PUT": true, "DELETE": true, "OPTIONS": true}

// ObserveHTTP records one request. route must be a pattern, never a raw path.
func (m *Metrics) ObserveHTTP(method, route string, status int, d time.Duration) {
	if !methods[method] {
		method = "OTHER"
	}
	m.requests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	m.duration.WithLabelValues(route).Observe(d.Seconds())
}

// AuthFailed records a failed authentication.
func (m *Metrics) AuthFailed(method string) { m.authFailures.WithLabelValues(method).Inc() }

// FeedFetched records one feed fetch.
func (m *Metrics) FeedFetched(result string, d time.Duration) {
	m.fetches.WithLabelValues(result).Inc()
	m.fetchTime.Observe(d.Seconds())
}

// FeedRunFinished records the end of a feed update run.
func (m *Metrics) FeedRunFinished(t time.Time) { m.lastRun.Set(float64(t.Unix())) }

// Serve runs the metrics listener until ctx is done.
func (m *Metrics) Serve(ctx context.Context, addr string) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           m.mux(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (m *Metrics) mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", m.Handler())
	return mux
}

// dbCollector reports table counts, cached because they are full scans.
type dbCollector struct {
	db *db.DB

	mu      sync.Mutex
	fetched time.Time
	values  []float64
	err     error
}

var dbDescs = []*prometheus.Desc{
	prometheus.NewDesc("gopodsync_users", "Users.", nil, nil),
	prometheus.NewDesc("gopodsync_devices", "Devices.", nil, nil),
	prometheus.NewDesc("gopodsync_subscriptions_active", "Active user subscriptions.", nil, nil),
	prometheus.NewDesc("gopodsync_feeds", "Feeds.", nil, nil),
	prometheus.NewDesc("gopodsync_episodes", "Episodes.", nil, nil),
	prometheus.NewDesc("gopodsync_episode_actions", "Episode actions.", nil, nil),
	prometheus.NewDesc("gopodsync_db_size_bytes", "Database file size.", nil, nil),
}

const dbQuery = `SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM devices),
	(SELECT count(*) FROM subscriptions WHERE deleted = 0), (SELECT count(*) FROM feeds),
	(SELECT count(*) FROM episodes), (SELECT count(*) FROM episode_actions),
	(SELECT page_count * page_size FROM pragma_page_count, pragma_page_size)`

func newDBCollector(d *db.DB) *dbCollector { return &dbCollector{db: d} }

func (c *dbCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range dbDescs {
		ch <- d
	}
}

func (c *dbCollector) Collect(ch chan<- prometheus.Metric) {
	c.mu.Lock()
	if time.Since(c.fetched) > 30*time.Second {
		v := make([]float64, len(dbDescs))
		dest := make([]any, len(v))
		for i := range v {
			dest[i] = &v[i]
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		c.err = c.db.R.QueryRowContext(ctx, dbQuery).Scan(dest...)
		cancel()
		c.fetched = time.Now()
		if c.err == nil {
			c.values = v
		}
	}
	values, err := c.values, c.err
	c.mu.Unlock()

	if values == nil {
		for _, d := range dbDescs {
			ch <- prometheus.NewInvalidMetric(d, err)
		}
		return
	}
	for i, d := range dbDescs {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, values[i])
	}
}
