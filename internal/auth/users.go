package auth

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db"
)

// ErrNoUser is returned when a user does not exist.
var ErrNoUser = errors.New("user not found")

// ValidationError carries a message that can be shown to the user.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

// User is an account.
type User struct {
	ID       int64
	Name     string
	Password string
	Token    string
}

// GPodderToken returns the gPodder desktop username, or "" when disabled.
func (u *User) GPodderToken() string {
	if u.Token == "" {
		return ""
	}
	return u.Name + "__" + u.Token
}

// Users is the user store.
type Users struct {
	db *db.DB
}

// NewUsers returns a user store.
func NewUsers(d *db.DB) *Users { return &Users{db: d} }

var validName = regexp.MustCompile(`^\w[\w-]+$`)

const userColumns = "id, name, password, COALESCE(gpodder_token, '')"

func scanUser(row *sql.Row) (*User, error) {
	u := &User{}
	err := row.Scan(&u.ID, &u.Name, &u.Password, &u.Token)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoUser
	}
	return u, err
}

// ByName returns the user with name.
func (s *Users) ByName(ctx context.Context, name string) (*User, error) {
	return scanUser(s.db.R.QueryRowContext(ctx,
		"SELECT "+userColumns+" FROM users WHERE name = ?", name))
}

// ByID returns the user with id.
func (s *Users) ByID(ctx context.Context, id int64) (*User, error) {
	return scanUser(s.db.R.QueryRowContext(ctx,
		"SELECT "+userColumns+" FROM users WHERE id = ?", id))
}

// ByToken returns the user matching a gPodder desktop username (name__token).
func (s *Users) ByToken(ctx context.Context, username string) (*User, error) {
	i := strings.LastIndex(username, "__")
	if i < 0 {
		return nil, ErrNoUser
	}
	name, token := username[:i], username[i+2:]
	if token == "" {
		return nil, ErrNoUser
	}
	return scanUser(s.db.R.QueryRowContext(ctx,
		"SELECT "+userColumns+" FROM users WHERE name = ? AND gpodder_token = ?", name, token))
}

// Count returns the number of users.
func (s *Users) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.R.QueryRowContext(ctx, "SELECT count(*) FROM users").Scan(&n)
	return n, err
}

// Create validates and inserts a user.
func (s *Users) Create(ctx context.Context, name, pw string) (*User, error) {
	// "__" is reserved for gPodder desktop token usernames.
	if !validName.MatchString(name) || strings.Contains(name, "__") {
		return nil, &ValidationError{"Invalid username, use at least 2 letters, digits, _ or - without __"}
	}
	if name == "current" {
		return nil, &ValidationError{"This username is locked, please choose another one."}
	}
	hash, err := checkAndHash(pw)
	if err != nil {
		return nil, err
	}

	var id int64
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		var exists int
		err := tx.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE name = ?", name).Scan(&exists)
		if err != nil {
			return err
		}
		if exists > 0 {
			return &ValidationError{"Username already exists"}
		}
		res, err := tx.ExecContext(ctx, "INSERT INTO users (name, password, created) VALUES (?, ?, ?)", name, hash, time.Now().Unix())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return nil, err
	}
	return &User{ID: id, Name: name, Password: hash}, nil
}

func checkAndHash(pw string) (string, error) {
	if len(pw) < 8 {
		return "", &ValidationError{"Password is too short"}
	}
	if len(pw) > 72 {
		return "", &ValidationError{"Password is too long"}
	}
	return HashPassword(pw)
}

// SetPassword replaces a user's password and ends its sessions. App
// passwords keep working.
func (s *Users) SetPassword(ctx context.Context, id int64, pw string) error {
	hash, err := checkAndHash(pw)
	if err != nil {
		return err
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE users SET password = ? WHERE id = ?", hash, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user = ?", id)
		return err
	})
}

// Delete removes a user and everything it owns.
func (s *Users) Delete(ctx context.Context, id int64) error {
	_, err := s.db.W.ExecContext(ctx, "DELETE FROM users WHERE id = ?", id)
	return err
}

// SetToken stores a gPodder desktop token, or clears it when token is "".
// Any API sessions minted from the previous token are ended.
func (s *Users) SetToken(ctx context.Context, id int64, token string) error {
	var v any
	if token != "" {
		v = token
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE users SET gpodder_token = ? WHERE id = ?", v, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			"DELETE FROM sessions WHERE user = ? AND kind = ? AND json_extract(data, '$.auth_method') = ?",
			id, KindAPI, MethodToken)
		return err
	})
}
