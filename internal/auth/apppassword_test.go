package auth

import (
	"context"
	"testing"

	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
)

func TestAppPasswords(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)
	users := NewUsers(d)
	alice, _ := users.Create(ctx, "alice", "longenough")
	bob, _ := users.Create(ctx, "bob", "longenough")
	s := NewAppPasswords(d)

	pw, err := s.Generate(ctx, alice.ID, "phone")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Verify(ctx, alice.ID, pw); !ok {
		t.Fatal("fresh app password rejected")
	}
	if ok, _ := s.Verify(ctx, bob.ID, pw); ok {
		t.Fatal("app password accepted for another user")
	}

	list, _ := s.List(ctx, alice.ID)
	if len(list) != 1 || list[0].LastUsed.IsZero() {
		t.Fatalf("list %+v", list)
	}

	s.Revoke(ctx, bob.ID, list[0].ID)
	if ok, _ := s.Verify(ctx, alice.ID, pw); !ok {
		t.Fatal("another user revoked it")
	}
	s.Revoke(ctx, alice.ID, list[0].ID)
	if ok, _ := s.Verify(ctx, alice.ID, pw); ok {
		t.Fatal("revoked app password accepted")
	}
}
