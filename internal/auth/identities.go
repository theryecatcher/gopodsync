package auth

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db"
)

// ErrIdentityTaken is returned when an identity is already linked to another user.
var ErrIdentityTaken = errors.New("identity linked to another user")

// ErrAlreadyLinked is returned when a user with an identity links a different one.
var ErrAlreadyLinked = errors.New("user already has an identity")

// Identities links users to accounts at the OpenID Connect provider.
type Identities struct {
	db *db.DB
}

// NewIdentities returns an identity store.
func NewIdentities(d *db.DB) *Identities { return &Identities{db: d} }

// User returns the user linked to an identity.
func (s *Identities) User(ctx context.Context, issuer, subject string) (*User, error) {
	return scanUser(s.db.R.QueryRowContext(ctx, "SELECT "+userColumns+
		" FROM users WHERE id = (SELECT user FROM identities WHERE issuer = ? AND subject = ?)", issuer, subject))
}

// Linked reports whether the user has a linked identity.
func (s *Identities) Linked(ctx context.Context, userID int64) (bool, error) {
	var n int
	err := s.db.R.QueryRowContext(ctx, "SELECT count(*) FROM identities WHERE user = ?", userID).Scan(&n)
	return n > 0, err
}

// Link links an identity to the user. A different identity must be unlinked
// first, so a stolen session cannot quietly swap in its own.
func (s *Identities) Link(ctx context.Context, userID int64, issuer, subject string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var owner int64
		err := tx.QueryRowContext(ctx, "SELECT user FROM identities WHERE issuer = ? AND subject = ?", issuer, subject).Scan(&owner)
		switch {
		case err == nil && owner == userID:
			return nil
		case err == nil:
			return ErrIdentityTaken
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM identities WHERE user = ?", userID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrAlreadyLinked
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO identities (issuer, subject, user, created) VALUES (?, ?, ?, ?)",
			issuer, subject, userID, time.Now().Unix())
		return err
	})
}

// Unlink removes the user's identity. Accounts without a password keep it,
// because they could not sign in any more.
func (s *Identities) Unlink(ctx context.Context, userID int64) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var pw string
		if err := tx.QueryRowContext(ctx, "SELECT password FROM users WHERE id = ?", userID).Scan(&pw); err != nil {
			return err
		}
		if pw == "" {
			return &ValidationError{"This account has no password, so the sign in provider is its only way in."}
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM identities WHERE user = ?", userID)
		return err
	})
}

// SignUp creates a user without a password for a new identity, named after
// the first usable hint. A taken name gets a number appended, so a provider
// account never takes over a local account of the same name.
func (s *Identities) SignUp(ctx context.Context, issuer, subject string, hints ...string) (*User, error) {
	base := usernameFrom(hints...)
	var u *User
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var existing int64
		err := tx.QueryRowContext(ctx, "SELECT user FROM identities WHERE issuer = ? AND subject = ?", issuer, subject).Scan(&existing)
		if err == nil {
			return ErrIdentityTaken
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		for i := 1; i <= 1000; i++ {
			name := base
			if i > 1 {
				name += "-" + strconv.Itoa(i)
			}
			var taken int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE name = ?", name).Scan(&taken); err != nil {
				return err
			}
			if taken > 0 {
				continue
			}
			now := time.Now().Unix()
			res, err := tx.ExecContext(ctx, "INSERT INTO users (name, password, created) VALUES (?, '', ?)", name, now)
			if err != nil {
				return err
			}
			id, err := res.LastInsertId()
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO identities (issuer, subject, user, created) VALUES (?, ?, ?, ?)", issuer, subject, id, now)
			u = &User{ID: id, Name: name}
			return err
		}
		return &ValidationError{"No free username for this account"}
	})
	return u, err
}

// usernameFrom turns claims such as preferred_username or an email address
// into a valid username: the part before @, other characters replaced by -.
func usernameFrom(hints ...string) string {
	for _, h := range hints {
		h, _, _ = strings.Cut(h, "@")
		var b strings.Builder
		for _, r := range h {
			if r == '_' || r == '-' || r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
				b.WriteRune(r)
			} else {
				b.WriteByte('-')
			}
		}
		name := b.String()
		for strings.Contains(name, "__") {
			name = strings.ReplaceAll(name, "__", "_")
		}
		name = strings.Trim(name, "-")
		if len(name) > 32 {
			name = strings.TrimRight(name[:32], "-")
		}
		if validName.MatchString(name) && name != "current" {
			return name
		}
	}
	return "user"
}
