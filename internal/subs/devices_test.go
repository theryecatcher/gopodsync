package subs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db"
	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
)

func newUser(t *testing.T, d *db.DB, name string) int64 {
	t.Helper()
	res, err := d.W.Exec("INSERT INTO users (name, password, created) VALUES (?, 'x', 0)", name)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func activeURLs(t *testing.T, s *Store, devID int64) map[string]bool {
	t.Helper()
	rows, err := s.db.R.Query(`SELECT s.url FROM device_subscriptions ds JOIN subscriptions s ON s.id = ds.subscription
		WHERE ds.device = ? AND ds.deleted = 0`, devID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var u string
		rows.Scan(&u)
		out[u] = true
	}
	return out
}

func TestEnsureDevice(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)
	s := NewStore(d, true)
	uid := newUser(t, d, "alice")

	def, err := s.EnsureDevice(ctx, uid, "default")
	if err != nil || def.DeviceID != "default" || def.Caption != "default" {
		t.Fatalf("default on empty account: %+v %v", def, err)
	}
	phone, _ := s.EnsureDevice(ctx, uid, "phone")
	again, _ := s.EnsureDevice(ctx, uid, "default")
	if again.ID != def.ID {
		t.Error("default did not resolve to the first device")
	}
	if phone.SyncGroup == 0 || phone.SyncGroup != def.SyncGroup {
		t.Errorf("groups %d %d", def.SyncGroup, phone.SyncGroup)
	}
	if _, err := s.EnsureDevice(ctx, uid, "bad/id"); !errors.Is(err, ErrInvalidDevice) {
		t.Errorf("invalid id: %v", err)
	}
}

func TestNewDeviceInheritance(t *testing.T) {
	ctx := context.Background()
	for _, syncDefault := range []bool{true, false} {
		d := dbtest.New(t)
		s := NewStore(d, syncDefault)
		uid := newUser(t, d, "alice")
		d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (1, ?, 'https://web/added', 0)", uid)

		first, _ := s.EnsureDevice(ctx, uid, "phone")
		if !activeURLs(t, s, first.ID)["https://web/added"] {
			t.Errorf("sync=%v: first device missed subscriptions added before it", syncDefault)
		}
		d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (2, ?, 'https://phone/only', 0)", uid)
		d.W.Exec("INSERT INTO device_subscriptions (device, subscription, changed) VALUES (?, 2, 0)", first.ID)

		second, _ := s.EnsureDevice(ctx, uid, "tablet")
		got := activeURLs(t, s, second.ID)
		if syncDefault && len(got) != 2 {
			t.Errorf("synced second device got %v", got)
		}
		if !syncDefault && (len(got) != 0 || second.SyncGroup != 0) {
			t.Errorf("unsynced second device got %v group %d", got, second.SyncGroup)
		}
	}
}

func TestUpdateAndList(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)
	s := NewStore(d, true)
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	uid := newUser(t, d, "alice")

	caption, typ := "My Phone", "toaster"
	dev, err := s.Update(ctx, uid, "phone", &caption, &typ)
	if err != nil || dev.Caption != "My Phone" || dev.Type != "other" {
		t.Fatalf("update %+v %v", dev, err)
	}
	mobile := "mobile"
	dev, _ = s.Update(ctx, uid, "phone", nil, &mobile)
	if dev.Caption != "My Phone" || dev.Type != "mobile" {
		t.Errorf("nil caption overwrote: %+v", dev)
	}

	now = now.Add(30 * time.Second)
	s.EnsureDevice(ctx, uid, "phone")
	list, _ := s.List(ctx, uid)
	if len(list) != 1 || !list[0].LastSeen.Equal(time.Unix(1_800_000_000, 0)) {
		t.Errorf("last_seen refreshed within a minute: %+v", list)
	}
}

func TestNewDeviceWithoutGroupInheritsUnion(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)
	s := NewStore(d, true)
	uid := newUser(t, d, "alice")
	a, _ := s.EnsureDevice(ctx, uid, "a")
	b, _ := s.EnsureDevice(ctx, uid, "b")
	d.W.Exec("INSERT INTO subscriptions (id, user, url, changed) VALUES (1, ?, 'https://a/only', 0), (2, ?, 'https://b/only', 0)", uid, uid)
	d.W.Exec("INSERT INTO device_subscriptions (device, subscription, changed) VALUES (?, 1, 0), (?, 2, 0)", a.ID, b.ID)
	d.W.Exec("UPDATE devices SET sync_group = NULL")

	c, err := s.EnsureDevice(ctx, uid, "c")
	if err != nil {
		t.Fatal(err)
	}
	if got := activeURLs(t, s, c.ID); len(got) != 2 || c.SyncGroup == 0 {
		t.Errorf("new device got %v group %d", got, c.SyncGroup)
	}
}

func TestDeleteDevice(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)
	s := NewStore(d, false)
	uid := newUser(t, d, "alice")
	phone, _ := s.EnsureDevice(ctx, uid, "phone")
	tablet, _ := s.EnsureDevice(ctx, uid, "tablet")
	s.ApplyChanges(ctx, phone, []string{"https://phone/only"}, nil, nil, 100)
	s.ApplyChanges(ctx, tablet, []string{"https://tablet/only"}, nil, nil, 100)
	active := func() int {
		var n int
		d.R.QueryRow("SELECT count(*) FROM subscriptions WHERE user = ? AND deleted = 0", uid).Scan(&n)
		return n
	}

	if err := s.DeleteDevice(ctx, uid, "phone", 200); err != nil {
		t.Fatal(err)
	}
	if n := active(); n != 1 {
		t.Errorf("after deleting phone %d active, want only the tablet's", n)
	}
	if err := s.DeleteDevice(ctx, uid, "tablet", 300); err != nil {
		t.Fatal(err)
	}
	if n := active(); n != 1 {
		t.Errorf("deleting the last device unsubscribed the user: %d active", n)
	}
	if err := s.DeleteDevice(ctx, uid, "tablet", 400); !errors.Is(err, ErrNoDevice) {
		t.Errorf("deleting twice: %v", err)
	}
}
