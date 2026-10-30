package stats

import (
	"context"
	"testing"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
)

func TestForUser(t *testing.T) {
	d := dbtest.New(t)
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	sep := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC).Unix()
	old := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	for _, q := range []string{
		"INSERT INTO users (id, name, password, created) VALUES (1, 'a', 'x', 0), (2, 'b', 'x', 0)",
		"INSERT INTO devices (id, user, deviceid, caption, created, last_seen) VALUES (1, 1, 'phone', 'Phone', 0, 5)",
		"INSERT INTO feeds (id, url, title) VALUES (1, 'https://a/feed', 'A Cast')",
		"INSERT INTO subscriptions (id, user, url, feed, deleted, changed) VALUES (1, 1, 'https://a/feed', 1, 0, 0), (2, 1, 'https://b/feed', NULL, 1, 0), (3, 2, 'https://a/feed', 1, 0, 0)",
		"INSERT INTO episodes (feed, media_url) VALUES (1, 'https://a/1.mp3'), (1, 'https://a/2.mp3'), (1, 'https://a/3.mp3')",
	} {
		if _, err := d.W.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	ins := func(user, sub int, url, action string, ts int64, started, pos, total any) {
		t.Helper()
		if _, err := d.W.Exec(`INSERT INTO episode_actions (user, subscription, device, episode_url, action, timestamp, uploaded, started, position, total)
			VALUES (?, ?, CASE WHEN ? = 1 THEN 1 END, ?, ?, ?, ?, ?, ?, ?)`, user, sub, user, url, action, ts, ts, started, pos, total); err != nil {
			t.Fatal(err)
		}
	}
	ins(1, 1, "https://a/1.mp3", "play", sep, 0, 600, 1000)      // 10 min, not finished
	ins(1, 1, "https://a/1.mp3", "play", sep+1, 600, 980, 1000)  // finished within 30 s
	ins(1, 1, "https://a/2.mp3", "play", sep, 100, 50, 1000)     // backwards seek, ignored
	ins(1, 1, "https://a/3.mp3", "play", sep, 0, 200000, 300000) // over a day, ignored
	ins(1, 2, "https://b/9.mp3", "delete", old, nil, nil, nil)   // deleted counts as completed
	ins(1, 2, "https://b/9.mp3", "play", old, 0, 120, nil)       // outside the 12 months
	ins(2, 3, "https://a/1.mp3", "play", sep, 0, 5000, 5000)     // another user

	// The web player reports the running position every 20 seconds of one session.
	for pos := 20; pos <= 3600; pos += 20 {
		ins(1, 1, "https://a/4.mp3", "play", sep+int64(pos), 0, pos, 4000)
	}

	u, err := ForUser(context.Background(), d, 1, now)
	if err != nil {
		t.Fatal(err)
	}
	if u.ActiveSubscriptions != 1 || u.TotalSubscriptions != 2 || u.Episodes != 3 || u.Completed != 2 {
		t.Errorf("counts %+v", u)
	}
	if u.ListenedSeconds != 600+380+120+3600 {
		t.Errorf("listened %d", u.ListenedSeconds)
	}
	if len(u.Months) != 12 || u.Months[10].Seconds != 980+3600 || u.Months[10].Percent != 100 || u.Months[11].Seconds != 0 {
		t.Errorf("months %+v", u.Months)
	}
	if len(u.TopByPlays) != 2 || u.TopByPlays[0].Title != "A Cast" || u.TopByPlays[0].Plays != 4 || u.TopByPlays[0].Seconds != 980+3600 {
		t.Errorf("top %+v", u.TopByPlays)
	}
	if len(u.Devices) != 1 || u.Devices[0].Actions != 186 {
		t.Errorf("devices %+v", u.Devices)
	}

	in, err := ForInstance(context.Background(), d)
	if err != nil || in.Users != 2 || in.Actions != 187 || in.DBBytes == 0 {
		t.Errorf("instance %+v %v", in, err)
	}
}
