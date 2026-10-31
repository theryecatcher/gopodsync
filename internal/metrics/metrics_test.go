package metrics_test

import (
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/theryecatcher/gopodsync/internal/config"
	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
	"github.com/theryecatcher/gopodsync/internal/metrics"
	"github.com/theryecatcher/gopodsync/internal/web"
)

func scrape(t *testing.T, m *metrics.Metrics) string {
	t.Helper()
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	return w.Body.String()
}

func TestMetrics(t *testing.T) {
	d := dbtest.New(t)
	m := metrics.New(d)
	ws := web.New(&config.Config{Title: "gopodsync", SecretKey: []byte("k")}, d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ws.SetObservers(m, m.AuthFailed)
	m.FeedFetched("ok", time.Second)
	m.FeedRunFinished(time.Now())

	for range 100 {
		path := fmt.Sprintf("/api/2/devices/user%d/dev%d.json", rand.IntN(1e9), rand.IntN(1e9))
		ws.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
		ws.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", fmt.Sprintf("/no/such/page/%d", rand.IntN(1e9)), nil))
	}
	r := httptest.NewRequest("GET", "/api/2/devices/ghost.json", nil)
	r.SetBasicAuth("ghost", "nope")
	ws.ServeHTTP(httptest.NewRecorder(), r)

	out := scrape(t, m)
	for _, name := range []string{
		"gopodsync_build_info", "gopodsync_http_requests_total", "gopodsync_http_request_duration_seconds",
		"gopodsync_auth_failures_total", "gopodsync_feed_fetches_total", "gopodsync_feed_fetch_duration_seconds",
		"gopodsync_feed_update_last_run_timestamp_seconds", "gopodsync_users", "gopodsync_devices",
		"gopodsync_subscriptions_active", "gopodsync_feeds", "gopodsync_episodes", "gopodsync_episode_actions",
		"gopodsync_db_size_bytes",
	} {
		if !strings.Contains(out, "\n"+name) {
			t.Errorf("missing %s", name)
		}
	}
	routes := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "gopodsync_http_requests_total{") {
			i := strings.Index(line, `route="`)
			routes[line[i:strings.Index(line[i+7:], `"`)+i+7]] = true
		}
	}
	// 200 random paths plus the login probe make three patterns.
	if len(routes) != 3 {
		t.Errorf("route labels %v", routes)
	}
	if !strings.Contains(out, `gopodsync_auth_failures_total{method="password"} 1`) {
		t.Error("auth failure not counted")
	}
}
