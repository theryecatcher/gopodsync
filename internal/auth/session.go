package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db"
)

// Session kinds and their lifetimes.
const (
	KindWeb       = "web"
	KindLoginFlow = "login_flow"
	// KindAPI sessions come from the gpodder.net login endpoint. They only
	// count for the API, so an app password cannot open the web UI.
	KindAPI = "api"

	CookieName = "sessionid"
)

var ttl = map[string]time.Duration{
	KindWeb:       30 * 24 * time.Hour,
	KindLoginFlow: 10 * time.Minute,
	KindAPI:       30 * 24 * time.Hour,
}

// ErrNoSession is returned for unknown or expired sessions.
var ErrNoSession = errors.New("session not found")

// Session is a server side session. ID is only known to the client; the
// database stores its SHA-256.
type Session struct {
	ID      string
	UserID  int64
	Kind    string
	Created time.Time
	Expires time.Time
	Data    map[string]string
	// Refreshed is set by Get when the expiry slid, so the cookie must be re-sent.
	Refreshed bool
}

// Sessions is the session store.
type Sessions struct {
	db  *db.DB
	now func() time.Time
}

// NewSessions returns a session store.
func NewSessions(d *db.DB) *Sessions {
	return &Sessions{db: d, now: time.Now}
}

// RandomHex returns n random bytes hex encoded.
func RandomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func hashID(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:])
}

// HashID returns the stored database key for a raw session id.
func HashID(id string) string {
	return hashID(id)
}

// Create starts a session with a random id.
func (s *Sessions) Create(ctx context.Context, kind string, userID int64, data map[string]string) (*Session, error) {
	return s.CreateWithID(ctx, RandomHex(32), kind, userID, data)
}

// CreateWithID starts a session with a caller chosen id, used by the NextCloud login flow.
func (s *Sessions) CreateWithID(ctx context.Context, id, kind string, userID int64, data map[string]string) (*Session, error) {
	life, ok := ttl[kind]
	if !ok {
		return nil, errors.New("unknown session kind " + kind)
	}
	now := s.now()
	sess := &Session{ID: id, UserID: userID, Kind: kind, Created: now, Expires: now.Add(life), Data: data}
	if sess.Data == nil {
		sess.Data = map[string]string{}
	}
	raw, err := json.Marshal(sess.Data)
	if err != nil {
		return nil, err
	}
	_, err = s.db.W.ExecContext(ctx,
		"INSERT INTO sessions (id, user, kind, created, expires, data) VALUES (?, ?, ?, ?, ?, ?)",
		hashID(id), nullID(userID), kind, now.Unix(), sess.Expires.Unix(), string(raw))
	if err != nil {
		return nil, err
	}
	return sess, nil
}

// Get returns a live session. Web sessions slide: their expiry is pushed
// back when more than an hour has passed since the last refresh.
func (s *Sessions) Get(ctx context.Context, id string) (*Session, error) {
	if id == "" {
		return nil, ErrNoSession
	}
	var (
		sess             = &Session{ID: id}
		user             sql.NullInt64
		created, expires int64
		raw              sql.NullString
	)
	err := s.db.R.QueryRowContext(ctx,
		"SELECT user, kind, created, expires, data FROM sessions WHERE id = ?", hashID(id)).
		Scan(&user, &sess.Kind, &created, &expires, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	now := s.now()
	if expires <= now.Unix() {
		return nil, ErrNoSession
	}
	sess.UserID = user.Int64
	sess.Created = time.Unix(created, 0)
	sess.Expires = time.Unix(expires, 0)
	sess.Data = map[string]string{}
	if raw.Valid && raw.String != "" {
		if err := json.Unmarshal([]byte(raw.String), &sess.Data); err != nil {
			return nil, err
		}
	}

	if sess.Kind == KindWeb {
		if next := now.Add(ttl[KindWeb]); next.Sub(sess.Expires) > time.Hour {
			if _, err := s.db.W.ExecContext(ctx, "UPDATE sessions SET expires = ? WHERE id = ?", next.Unix(), hashID(id)); err != nil {
				return nil, err
			}
			sess.Expires = next
			sess.Refreshed = true
		}
	}
	return sess, nil
}

// Save stores the user and data of sess.
func (s *Sessions) Save(ctx context.Context, sess *Session) error {
	raw, err := json.Marshal(sess.Data)
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, "UPDATE sessions SET user = ?, data = ? WHERE id = ?",
		nullID(sess.UserID), string(raw), hashID(sess.ID))
	return err
}

// SaveByHash updates an active session identified by its hashed id.
// It returns ErrNoSession if the row is missing or expired.
func (s *Sessions) SaveByHash(ctx context.Context, hashedID, kind string, userID int64, data map[string]string) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	res, err := s.db.W.ExecContext(ctx,
		"UPDATE sessions SET user = ?, data = ? WHERE id = ? AND kind = ? AND expires > ?",
		nullID(userID), string(raw), hashedID, kind, s.now().Unix())
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNoSession
	}
	return nil
}

// Take removes a live session and returns it, so only one caller can claim it.
func (s *Sessions) Take(ctx context.Context, id string) (*Session, error) {
	var (
		sess = &Session{ID: id}
		user sql.NullInt64
		raw  string
	)
	var created, expires int64
	err := s.db.W.QueryRowContext(ctx,
		"DELETE FROM sessions WHERE id = ? AND expires > ? RETURNING user, kind, created, expires, data",
		hashID(id), s.now().Unix()).Scan(&user, &sess.Kind, &created, &expires, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	sess.UserID = user.Int64
	sess.Created, sess.Expires = time.Unix(created, 0), time.Unix(expires, 0)
	sess.Data = map[string]string{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &sess.Data); err != nil {
			return nil, err
		}
	}
	return sess, nil
}

// Destroy removes one session.
func (s *Sessions) Destroy(ctx context.Context, id string) error {
	_, err := s.db.W.ExecContext(ctx, "DELETE FROM sessions WHERE id = ?", hashID(id))
	return err
}

// DestroyAllForUser removes every session of a user.
func (s *Sessions) DestroyAllForUser(ctx context.Context, userID int64) error {
	_, err := s.db.W.ExecContext(ctx, "DELETE FROM sessions WHERE user = ?", userID)
	return err
}

// Sweep deletes expired sessions and returns how many were removed.
func (s *Sessions) Sweep(ctx context.Context) (int64, error) {
	res, err := s.db.W.ExecContext(ctx, "DELETE FROM sessions WHERE expires <= ?", s.now().Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RunSweeper calls Sweep every interval until ctx is done.
func (s *Sessions) RunSweeper(ctx context.Context, interval time.Duration, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := s.Sweep(ctx); err != nil {
				log.Error("session sweep failed", "err", err)
			} else if n > 0 {
				log.Debug("swept sessions", "count", n)
			}
		}
	}
}

// SetCookie sends the session cookie for sess, scoped to path.
func SetCookie(w http.ResponseWriter, sess *Session, path string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    sess.ID,
		Path:     path,
		Expires:  sess.Expires,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearCookie removes the session cookie set on path.
func ClearCookie(w http.ResponseWriter, path string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     path,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}
