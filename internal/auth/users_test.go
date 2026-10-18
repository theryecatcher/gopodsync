package auth

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
)

func TestCreate(t *testing.T) {
	ctx := context.Background()
	users := NewUsers(dbtest.New(t))

	u, err := users.Create(ctx, "alice", "  spaced  ")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(u.Password, "  spaced  ") {
		t.Error("password not stored as typed")
	}

	for _, c := range []struct{ name, pw string }{
		{"alice", "longenough"},
		{"current", "longenough"},
		{"a", "longenough"},
		{"-bob", "longenough"},
		{"my__name", "longenough"},
		{"bob", "short"},
		{"bob", strings.Repeat("x", 73)},
	} {
		var ve *ValidationError
		if _, err := users.Create(ctx, c.name, c.pw); !errors.As(err, &ve) {
			t.Errorf("%s %q: %v, want ValidationError", c.name, c.pw, err)
		}
	}
}

func TestByToken(t *testing.T) {
	ctx := context.Background()
	users := NewUsers(dbtest.New(t))
	u, _ := users.Create(ctx, "my_name", "longenough")
	users.SetToken(ctx, u.ID, "abcdef0123")

	got, err := users.ByToken(ctx, "my_name__abcdef0123")
	if err != nil || got.ID != u.ID {
		t.Fatalf("token lookup: %v", err)
	}
	if _, err := users.ByToken(ctx, "my_name__"); !errors.Is(err, ErrNoUser) {
		t.Error("empty token matched")
	}
	users.SetToken(ctx, u.ID, "")
	if _, err := users.ByToken(ctx, "my_name__abcdef0123"); !errors.Is(err, ErrNoUser) {
		t.Error("cleared token still valid")
	}
}
