package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db"
)

// AppPassword is a revocable credential for one client.
type AppPassword struct {
	ID       int64
	Name     string
	Created  time.Time
	LastUsed time.Time
}

// AppPasswords is the app password store. Secrets carry 256 random bits, so
// a SHA-256 digest is enough and lets every request skip bcrypt.
type AppPasswords struct {
	db  *db.DB
	now func() time.Time
}

// NewAppPasswords returns an app password store.
func NewAppPasswords(d *db.DB) *AppPasswords {
	return &AppPasswords{db: d, now: time.Now}
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func digest(pw string) string {
	h := sha256.Sum256([]byte(pw))
	return hex.EncodeToString(h[:])
}

// Generate creates an app password and returns its plaintext, shown once.
func (s *AppPasswords) Generate(ctx context.Context, userID int64, name string) (string, error) {
	raw := make([]byte, 32)
	rand.Read(raw)
	pw := strings.ToLower(b32.EncodeToString(raw))
	_, err := s.db.W.ExecContext(ctx,
		"INSERT INTO app_passwords (user, name, hash, created) VALUES (?, ?, ?, ?)",
		userID, name, digest(pw), s.now().Unix())
	if err != nil {
		return "", err
	}
	return pw, nil
}

// Verify reports whether pw is one of the user's app passwords and records its use.
func (s *AppPasswords) Verify(ctx context.Context, userID int64, pw string) (bool, error) {
	_, ok, err := s.VerifyID(ctx, userID, pw)
	return ok, err
}

// VerifyID reports whether pw matches one of the user's app passwords,
// returning its id and recording its use.
func (s *AppPasswords) VerifyID(ctx context.Context, userID int64, pw string) (int64, bool, error) {
	if len(pw) != 52 {
		return 0, false, nil
	}
	var id, used int64
	err := s.db.R.QueryRowContext(ctx, "SELECT id, COALESCE(last_used, 0) FROM app_passwords WHERE user = ? AND hash = ?",
		userID, digest(pw)).Scan(&id, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	// Clients authenticate every request; record use at most once a minute.
	// A failed bookkeeping write must not reject valid credentials.
	if now := s.now().Unix(); now-used >= 60 {
		_, _ = s.db.W.ExecContext(ctx, "UPDATE app_passwords SET last_used = ? WHERE id = ?", now, id)
	}
	return id, true, nil
}

// List returns the user's app passwords, newest first.
func (s *AppPasswords) List(ctx context.Context, userID int64) ([]AppPassword, error) {
	rows, err := s.db.R.QueryContext(ctx,
		"SELECT id, name, created, COALESCE(last_used, 0) FROM app_passwords WHERE user = ? ORDER BY id DESC", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppPassword
	for rows.Next() {
		var p AppPassword
		var created, used int64
		if err := rows.Scan(&p.ID, &p.Name, &created, &used); err != nil {
			return nil, err
		}
		p.Created = time.Unix(created, 0)
		if used > 0 {
			p.LastUsed = time.Unix(used, 0)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Revoke deletes one of the user's app passwords and any API sessions minted from it.
func (s *AppPasswords) Revoke(ctx context.Context, userID, id int64) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM app_passwords WHERE id = ? AND user = ?", id, userID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			"DELETE FROM sessions WHERE user = ? AND kind = ? AND json_extract(data, '$.app_password_id') = ?",
			userID, KindAPI, strconv.FormatInt(id, 10))
		return err
	})
}
