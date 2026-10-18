package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
)

func newSessions(t *testing.T) (*Sessions, *time.Time) {
	t.Helper()
	now := time.Unix(1_800_000_000, 0)
	s := NewSessions(dbtest.New(t))
	s.now = func() time.Time { return now }
	return s, &now
}

func TestSessionExpiry(t *testing.T) {
	ctx := context.Background()
	s, now := newSessions(t)
	flow, err := s.Create(ctx, KindLoginFlow, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(10*time.Minute - time.Second)
	if _, err := s.Get(ctx, flow.ID); err != nil {
		t.Fatalf("live flow: %v", err)
	}
	*now = now.Add(time.Second)
	if _, err := s.Get(ctx, flow.ID); !errors.Is(err, ErrNoSession) {
		t.Fatalf("expired flow: %v", err)
	}
}

func TestWebSessionSlides(t *testing.T) {
	ctx := context.Background()
	s, now := newSessions(t)
	users := NewUsers(s.db)
	u, _ := users.Create(ctx, "alice", "longenough")
	sess, _ := s.Create(ctx, KindWeb, u.ID, nil)
	first := sess.Expires

	*now = now.Add(30 * time.Minute)
	got, _ := s.Get(ctx, sess.ID)
	if !got.Expires.Equal(first) {
		t.Error("refreshed within the hour")
	}

	*now = now.Add(29 * 24 * time.Hour)
	got, err := s.Get(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Expires.Equal(now.Add(30*24*time.Hour)) || !got.Refreshed {
		t.Errorf("expires %v refreshed %v", got.Expires, got.Refreshed)
	}
	*now = now.Add(29 * 24 * time.Hour)
	if _, err := s.Get(ctx, sess.ID); err != nil {
		t.Errorf("slid session expired: %v", err)
	}
}

func TestSweepAndUserDelete(t *testing.T) {
	ctx := context.Background()
	s, now := newSessions(t)
	u, _ := NewUsers(s.db).Create(ctx, "alice", "longenough")
	web, _ := s.Create(ctx, KindWeb, u.ID, map[string]string{"csrf": "x"})
	s.Create(ctx, KindLoginFlow, 0, nil)

	*now = now.Add(time.Hour)
	if n, err := s.Sweep(ctx); err != nil || n != 1 {
		t.Fatalf("swept %d, %v", n, err)
	}
	got, err := s.Get(ctx, web.ID)
	if err != nil || got.Data["csrf"] != "x" {
		t.Fatalf("web session lost: %v %v", got, err)
	}

	s.db.W.Exec("DELETE FROM users WHERE id = ?", u.ID)
	if _, err := s.Get(ctx, web.ID); !errors.Is(err, ErrNoSession) {
		t.Error("session survived user deletion")
	}
}
