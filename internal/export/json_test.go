package export

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db"
	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

var update = flag.Bool("update", false, "rewrite golden files")

func fixture(t *testing.T) (*db.DB, *subs.Store) {
	t.Helper()
	d := dbtest.New(t)
	for _, q := range []string{
		"INSERT INTO users (id, name, password, created) VALUES (1, 'alice', 'x', 0)",
		"INSERT INTO devices (id, user, deviceid, caption, type, sync_group, created) VALUES (1, 1, 'phone', 'Phone', 'mobile', 1, 0), (2, 1, 'laptop', 'Laptop', 'laptop', NULL, 0)",
		"INSERT INTO subscriptions (id, user, url, deleted, changed) VALUES (1, 1, 'https://a/feed', 0, 100), (2, 1, 'https://b/feed', 1, 200)",
		"INSERT INTO device_subscriptions (device, subscription, deleted, changed) VALUES (1, 1, 0, 100), (2, 1, 0, 100), (1, 2, 1, 200)",
		`INSERT INTO episode_actions (user, subscription, device, episode_url, action, timestamp, uploaded, started, position, total, guid, data)
			VALUES (1, 1, 1, 'https://a/1.mp3', 'play', 1700000000, 1700000100, 0, 60, 600, 'g1', '{"custom":"x"}'),
			       (1, 2, NULL, 'https://b/1.mp3', 'download', 1700000200, 1700000300, NULL, NULL, NULL, NULL, NULL)`,
	} {
		if _, err := d.W.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	return d, subs.NewStore(d, true)
}

func TestWriteJSONGolden(t *testing.T) {
	_, store := fixture(t)
	var buf bytes.Buffer
	if err := WriteJSON(context.Background(), &buf, store, 1, "alice", time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if *update {
		os.WriteFile("testdata/export.json", buf.Bytes(), 0o644)
	}
	golden, err := os.ReadFile("testdata/export.json")
	if err != nil {
		t.Fatal(err)
	}
	if buf.String() != string(golden) {
		t.Errorf("export mismatch:\n%s", buf.String())
	}
	if !json.Valid(buf.Bytes()) {
		t.Error("invalid JSON")
	}
}

// heapWriter samples the heap while the export streams.
type heapWriter struct {
	n    int
	peak uint64
}

func (h *heapWriter) Write(p []byte) (int, error) {
	h.n += len(p)
	if h.n%(1<<20) < len(p) {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		h.peak = max(h.peak, m.HeapAlloc)
	}
	return len(p), nil
}

func TestWriteJSONStreams(t *testing.T) {
	if testing.Short() {
		t.Skip("inserts 50k actions")
	}
	d, store := fixture(t)
	if _, err := d.W.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 50000)
		INSERT INTO episode_actions (user, subscription, device, episode_url, action, timestamp, uploaded, position)
		SELECT 1, 1, 1, 'https://a/' || i || '.mp3', 'play', i, i, i FROM n`); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	w := &heapWriter{}
	if err := WriteJSON(context.Background(), w, store, 1, "alice", time.Now()); err != nil {
		t.Fatal(err)
	}
	if w.n < 50000*80 {
		t.Fatalf("only %d bytes written", w.n)
	}
	if grown := int64(w.peak) - int64(before.HeapAlloc); grown > 64<<20 {
		t.Errorf("heap grew %d MB while streaming", grown>>20)
	}
}
