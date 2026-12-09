package subs

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"sort"
	"testing"

	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
)

type fixture struct {
	t    *testing.T
	s    *Store
	uid  int64
	devs map[string]*Device
}

// newFixture creates alice with phone and tablet synced and a solo device.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	d := dbtest.New(t)
	s := NewStore(d, true)
	f := &fixture{t: t, s: s, uid: newUser(t, d, "alice"), devs: map[string]*Device{}}
	for _, name := range []string{"phone", "tablet", "solo"} {
		dev, err := s.EnsureDevice(context.Background(), f.uid, name)
		if err != nil {
			t.Fatal(err)
		}
		f.devs[name] = dev
	}
	d.W.Exec("UPDATE devices SET sync_group = NULL WHERE id = ?", f.devs["solo"].ID)
	f.devs["solo"].SyncGroup = 0
	return f
}

func (f *fixture) apply(dev *Device, add, remove []string, ts int64) {
	f.t.Helper()
	if err := f.s.ApplyChanges(context.Background(), dev, add, remove, nil, ts); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) urls(dev string) []string {
	f.t.Helper()
	list, err := f.s.ListForDevice(context.Background(), f.devs[dev].ID)
	if err != nil {
		f.t.Fatal(err)
	}
	out := []string{}
	for _, s := range list {
		out = append(out, s.URL)
	}
	sort.Strings(out)
	return out
}

func (f *fixture) userDeleted(url string) bool {
	var deleted bool
	if err := f.s.db.R.QueryRow("SELECT deleted FROM subscriptions WHERE user = ? AND url = ?", f.uid, url).Scan(&deleted); err != nil {
		f.t.Fatal(url, err)
	}
	return deleted
}

func TestApplyChangesPropagation(t *testing.T) {
	f := newFixture(t)

	f.apply(f.devs["phone"], []string{"https://a", "https://b"}, nil, 100)
	if got := f.urls("tablet"); !reflect.DeepEqual(got, []string{"https://a", "https://b"}) {
		t.Errorf("group member got %v", got)
	}
	if got := f.urls("solo"); len(got) != 0 {
		t.Errorf("other group got %v", got)
	}

	f.apply(f.devs["solo"], []string{"https://a"}, nil, 110)
	f.apply(f.devs["tablet"], nil, []string{"https://a"}, 120)
	if got := f.urls("phone"); !reflect.DeepEqual(got, []string{"https://b"}) {
		t.Errorf("removal not propagated: %v", got)
	}
	if f.userDeleted("https://a") {
		t.Error("user level deleted while solo still has it")
	}
	f.apply(f.devs["solo"], nil, []string{"https://a"}, 130)
	if !f.userDeleted("https://a") {
		t.Error("user level active with no device subscribed")
	}
}

func TestChangesSince(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	phone := f.devs["phone"]
	f.apply(phone, []string{"https://a", "https://b"}, nil, 100)
	f.apply(phone, nil, []string{"https://b"}, 200)

	add, rem, _ := f.s.ChangesSince(ctx, phone.ID, 200)
	if len(add) != 0 || !reflect.DeepEqual(rem, []string{"https://b"}) {
		t.Errorf("since is inclusive: add %v remove %v", add, rem)
	}
	add, _, _ = f.s.ChangesSince(ctx, phone.ID, 0)
	if !reflect.DeepEqual(add, []string{"https://a"}) {
		t.Errorf("add %v", add)
	}

	// Re-adding an active subscription must not bump its timestamp.
	f.apply(phone, []string{"https://a"}, nil, 300)
	if add, _, _ := f.s.ChangesSince(ctx, phone.ID, 300); len(add) != 0 {
		t.Errorf("no-op add reported as change: %v", add)
	}
}

func TestReplaceForDevice(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.apply(f.devs["phone"], []string{"https://a", "https://b"}, nil, 100)
	if err := f.s.ReplaceForDevice(ctx, f.devs["phone"], []string{"https://b", "https://c"}, nil, 200); err != nil {
		t.Fatal(err)
	}
	if got := f.urls("tablet"); !reflect.DeepEqual(got, []string{"https://b", "https://c"}) {
		t.Errorf("tablet %v", got)
	}
	if !f.userDeleted("https://a") {
		t.Error("replaced subscription still active for the user")
	}
}

func TestAddRemoveForUser(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	id, err := f.s.AddForUser(ctx, f.uid, "https://web", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, dev := range []string{"phone", "tablet", "solo"} {
		if got := f.urls(dev); !reflect.DeepEqual(got, []string{"https://web"}) {
			t.Errorf("%s %v", dev, got)
		}
	}
	if _, err := f.s.AddForUser(ctx, f.uid, "https://web", 110); !errors.Is(err, ErrAlreadySubscribed) {
		t.Errorf("duplicate add: %v", err)
	}
	if err := f.s.RemoveForUser(ctx, f.uid, id, 120); err != nil {
		t.Fatal(err)
	}
	if len(f.urls("solo")) != 0 || !f.userDeleted("https://web") {
		t.Error("remove did not reach every device")
	}
	if _, err := f.s.AddForUser(ctx, f.uid, "https://web", 130); err != nil {
		t.Errorf("resubscribe: %v", err)
	}
}

func TestEnsureSubscriptionKeepsUnsubscribed(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.apply(f.devs["phone"], []string{"https://dropped"}, []string{}, 100)
	f.apply(f.devs["phone"], nil, []string{"https://dropped"}, 110)

	err := f.s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := EnsureSubscription(ctx, tx, f.uid, "https://dropped", nil, 120); err != nil {
			return err
		}
		_, err := EnsureSubscription(ctx, tx, f.uid, "https://new", []int64{f.devs["solo"].ID}, 120)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !f.userDeleted("https://dropped") || len(f.urls("phone")) != 0 {
		t.Error("episode action resubscribed a dropped feed")
	}
	if got := f.urls("solo"); !reflect.DeepEqual(got, []string{"https://new"}) {
		t.Errorf("new subscription on %v", got)
	}
}

func TestDeviceKeepsItsSpelling(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	orig, norm := "HTTPS://Feeds.Example.org:443/x", "https://feeds.example.org/x"
	if err := f.s.ApplyChanges(ctx, f.devs["phone"], []string{norm}, nil, map[string]string{norm: orig}, 100); err != nil {
		t.Fatal(err)
	}
	phone, _, _ := f.s.ChangesSince(ctx, f.devs["phone"].ID, 100)
	tablet, _, _ := f.s.ChangesSince(ctx, f.devs["tablet"].ID, 100)
	if !reflect.DeepEqual(phone, []string{orig}) || !reflect.DeepEqual(tablet, []string{norm}) {
		t.Errorf("phone %v tablet %v", phone, tablet)
	}
	_, removed, _ := func() ([]string, []string, error) {
		f.apply(f.devs["phone"], nil, []string{norm}, 200)
		return f.s.ChangesSince(ctx, f.devs["phone"].ID, 200)
	}()
	if !reflect.DeepEqual(removed, []string{orig}) {
		t.Errorf("removal spelled %v", removed)
	}
}

func TestAddActionsScopesEpisodeToSubscriptionFeed(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	d := f.s.db
	bob := newUser(t, d, "bob")

	// Alice has a private feed with an episode.
	if _, err := d.W.Exec("INSERT INTO feeds (id, url, title) VALUES (1, 'https://private.example/feed', 'Secret Show')"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec("INSERT INTO episodes (id, feed, media_url, title) VALUES (10, 1, 'https://cdn.example/secret.mp3', 'Private Episode Title')"); err != nil {
		t.Fatal(err)
	}

	// Bob uploads an action referencing the same media URL under a different podcast.
	if err := f.s.AddActions(ctx, bob, []Action{{
		Podcast:   "https://bob.example/dummy",
		Episode:   "https://cdn.example/secret.mp3",
		Action:    "play",
		Timestamp: 100,
		Uploaded:  100,
	}}); err != nil {
		t.Fatal(err)
	}

	var linked sql.NullInt64
	if err := d.R.QueryRow("SELECT episode FROM episode_actions WHERE user = ?", bob).Scan(&linked); err != nil {
		t.Fatal(err)
	}
	if linked.Valid {
		t.Fatalf("bob's action linked to another feed's episode id %d", linked.Int64)
	}
}
