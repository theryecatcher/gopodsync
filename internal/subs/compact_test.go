package subs

import (
	"context"
	"testing"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
)

func TestCompact(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)
	s := NewStore(d, true)
	uid := newUser(t, d, "alice")
	d.W.Exec("INSERT INTO devices (id, user, deviceid, created) VALUES (1, ?, 'phone', 0), (2, ?, 'tablet', 0)", uid, uid)
	d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (1, ?, 'https://a/feed', 0)", uid)
	cutoff := time.Unix(10_000, 0)
	add := func(ep, action string, dev, started any, ts int64) {
		t.Helper()
		if _, err := d.W.Exec(`INSERT INTO episode_actions (user, subscription, device, episode_url, action, timestamp, uploaded, started, position)
			VALUES (?, 1, ?, ?, ?, ?, ?, ?, ?)`, uid, dev, ep, action, ts, ts, started, ts); err != nil {
			t.Fatal(err)
		}
	}
	for ts := int64(1); ts <= 2500; ts++ {
		add("https://a/1.mp3", "play", 1, 0, ts) // one session, 2499 superseded, more than two batches
	}
	add("https://a/1.mp3", "play", 1, 3000, 3000) // another session on the same device, kept
	add("https://a/1.mp3", "play", 2, 0, 5)       // other device, kept
	add("https://a/1.mp3", "play", nil, 0, 6)     // no device, kept
	add("https://a/1.mp3", "download", 1, nil, 7) // not a play, kept
	add("https://a/1.mp3", "play", 1, 0, 20_000)  // recent, kept

	if n, err := s.Compact(ctx, cutoff, true); err != nil || n != 2499 {
		t.Fatalf("dry run %d %v", n, err)
	}
	if n, err := s.Compact(ctx, cutoff, false); err != nil || n != 2499 {
		t.Fatalf("compact %d %v", n, err)
	}
	var left, newestOld int64
	d.R.QueryRow("SELECT count(*) FROM episode_actions").Scan(&left)
	d.R.QueryRow("SELECT max(timestamp) FROM episode_actions WHERE device = 1 AND action = 'play' AND started = 0 AND timestamp < 10000").Scan(&newestOld)
	if left != 6 || newestOld != 2500 {
		t.Errorf("left %d, newest old play %d", left, newestOld)
	}
	if n, _ := s.Compact(ctx, cutoff, false); n != 0 {
		t.Errorf("second run deleted %d", n)
	}
}
