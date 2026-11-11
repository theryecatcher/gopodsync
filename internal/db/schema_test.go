package db_test

import (
	"testing"

	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
)

func TestSchemaDeletes(t *testing.T) {
	d := dbtest.New(t)
	for _, q := range []string{
		"INSERT INTO users (id, name, password, created) VALUES (1, 'a', 'x', 0), (2, 'b', 'x', 0)",
		"INSERT INTO devices (id, user, deviceid, created) VALUES (1, 1, 'phone', 0), (2, 1, 'tablet', 0), (3, 2, 'phone', 0)",
		"INSERT INTO subscriptions (id, user, url, changed) VALUES (1, 1, 'https://a/feed', 0), (2, 2, 'https://a/feed', 0)",
		"INSERT INTO device_subscriptions (device, subscription, changed) VALUES (1, 1, 0), (2, 1, 0), (3, 2, 0)",
		`INSERT INTO episode_actions (user, subscription, device, episode_url, action, timestamp, uploaded)
			VALUES (1, 1, 1, 'https://a/1.mp3', 'play', 0, 0), (2, 2, 3, 'https://a/1.mp3', 'play', 0, 0)`,
		"INSERT INTO sessions (id, user, kind, created, expires) VALUES ('s', 1, 'web', 0, 1)",
		"INSERT INTO identities (issuer, subject, user, created) VALUES ('https://idp', 'a', 1, 0)",
	} {
		if _, err := d.W.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}

	count := func(q string) int {
		var n int
		if err := d.R.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(q, err)
		}
		return n
	}

	if _, err := d.W.Exec("DELETE FROM devices WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	if count("SELECT count(*) FROM episode_actions WHERE user = 1 AND device IS NULL") != 1 {
		t.Error("action lost or still linked after device delete")
	}
	if count("SELECT count(*) FROM device_subscriptions WHERE device = 1") != 0 {
		t.Error("device_subscriptions kept for deleted device")
	}

	if _, err := d.W.Exec("DELETE FROM users WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"devices", "subscriptions", "device_subscriptions", "episode_actions", "sessions", "identities"} {
		if n := count("SELECT count(*) FROM " + table); n != map[string]int{"devices": 1, "subscriptions": 1, "device_subscriptions": 1, "episode_actions": 1, "sessions": 0, "identities": 0}[table] {
			t.Errorf("%s has %d rows after user delete", table, n)
		}
	}
}
