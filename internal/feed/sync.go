package feed

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"regexp"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db"
)

// Store persists fetched feeds.
type Store struct {
	db  *db.DB
	now func() time.Time
}

// NewStore returns a feed store.
func NewStore(d *db.DB) *Store { return &Store{db: d, now: time.Now} }

// Known is what the store remembers about a feed between fetches.
type Known struct {
	ETag         string
	LastModified string
}

// Known returns the validators of the last fetch of url.
func (s *Store) Known(ctx context.Context, url string) (Known, error) {
	var k Known
	err := s.db.R.QueryRowContext(ctx, "SELECT COALESCE(etag, ''), COALESCE(last_modified, '') FROM feeds WHERE url = ?", url).
		Scan(&k.ETag, &k.LastModified)
	if errors.Is(err, sql.ErrNoRows) {
		return Known{}, nil
	}
	return k, err
}

// Unfetched returns the urls that were never fetched.
func (s *Store) Unfetched(ctx context.Context, urls []string) ([]string, error) {
	if len(urls) == 0 {
		return nil, nil
	}
	list, err := json.Marshal(urls)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT j.value FROM json_each(?) j
		LEFT JOIN feeds f ON f.url = j.value WHERE f.last_fetch IS NULL ORDER BY j.key`, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// Sync records the outcome of fetching url. On success the feed metadata and
// episodes are upserted, subscriptions to url are linked to the feed, and
// actions are linked to episodes by media URL. A failed fetch only records
// the error and the attempt time, keeping what was known before.
func (s *Store) Sync(ctx context.Context, url string, res *Result, f *Feed, fetchErr error) error {
	now := s.now().Unix()
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `INSERT INTO feeds (url, last_fetch) VALUES (?, ?)
			ON CONFLICT (url) DO UPDATE SET last_fetch = excluded.last_fetch
			RETURNING id`, url, now).Scan(&id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE subscriptions SET feed = ? WHERE url = ? AND feed IS NOT ?", id, url, id); err != nil {
			return err
		}

		switch {
		case fetchErr != nil:
			_, err = tx.ExecContext(ctx, "UPDATE feeds SET last_error = ? WHERE id = ?", publicError(fetchErr), id)
			return err
		case res.NotModified:
			_, err = tx.ExecContext(ctx, "UPDATE feeds SET last_error = NULL WHERE id = ?", id)
			return err
		}

		_, err = tx.ExecContext(ctx, `UPDATE feeds SET guid = ?, title = ?, description = ?, website = ?, image_url = ?,
				language = ?, pubdate = ?, etag = ?, last_modified = ?, last_error = NULL
			WHERE id = ?`,
			nullStr(f.GUID), nullStr(f.Title), nullStr(f.Description), nullStr(f.Website), nullStr(f.ImageURL),
			nullStr(f.Language), nullTime(f.PubDate), nullStr(res.ETag), nullStr(res.LastModified), id)
		if err != nil {
			return err
		}
		upsert, err := tx.PrepareContext(ctx, `INSERT INTO episodes (feed, media_url, guid, url, title, description, image_url, duration, pubdate)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (feed, media_url) DO UPDATE SET guid = excluded.guid, url = excluded.url, title = excluded.title,
				description = excluded.description, image_url = excluded.image_url, duration = excluded.duration,
				pubdate = excluded.pubdate`)
		if err != nil {
			return err
		}
		defer upsert.Close()
		for _, e := range f.Episodes {
			_, err := upsert.ExecContext(ctx, id, e.MediaURL, nullStr(e.GUID), nullStr(e.URL), nullStr(e.Title), nullStr(e.Description), nullStr(e.ImageURL),
				nullInt(int64(e.Duration)), nullTime(e.PubDate))
			if err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE episode_actions SET episode = e.id
			FROM episodes e
			WHERE e.feed = ? AND episode_actions.episode_url = e.media_url
				AND episode_actions.episode IS NULL
				AND episode_actions.subscription IN (SELECT id FROM subscriptions WHERE feed = ?)`, id, id)
		return err
	})
}

// RetryAfter is how long a failed feed waits before it is fetched again.
const RetryAfter = 6 * time.Hour

// NeedsUpdate returns active subscription URLs whose feed was never fetched,
// that got a new subscription or a download or new action since the last
// fetch, or whose last fetch failed more than RetryAfter ago. Clients
// download new episodes, so their actions drive refreshes.
func (s *Store) NeedsUpdate(ctx context.Context) ([]string, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT DISTINCT s.url
		FROM subscriptions s LEFT JOIN feeds f ON f.url = s.url
		WHERE s.deleted = 0 AND (
			f.last_fetch IS NULL
			OR s.changed > f.last_fetch
			OR (f.last_error IS NOT NULL AND f.last_fetch <= ?)
			OR EXISTS (SELECT 1 FROM episode_actions a
				WHERE a.subscription = s.id AND a.action IN ('download', 'new') AND a.uploaded > f.last_fetch)
		)
		ORDER BY s.url`, s.now().Add(-RetryAfter).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SubscriptionURL returns the URL of a subscription.
func (s *Store) SubscriptionURL(ctx context.Context, subID int64) (string, error) {
	var u string
	err := s.db.R.QueryRowContext(ctx, "SELECT url FROM subscriptions WHERE id = ?", subID).Scan(&u)
	return u, err
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.Unix()
}

var httpStatusPattern = regexp.MustCompile(`^HTTP [1-5][0-9]{2}$`)

// publicError maps fetch and parse errors to safe summaries for feeds.last_error
// so raw feed URLs, credentials, redirect targets and resolver IPs are never stored.
func publicError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		err = ue.Err
	}
	switch {
	case errors.Is(err, ErrPrivateAddress):
		return ErrPrivateAddress.Error()
	case errors.Is(err, ErrTooLarge):
		return ErrTooLarge.Error()
	case errors.Is(err, ErrTooManyRedirects):
		return ErrTooManyRedirects.Error()
	case errors.Is(err, ErrNotFeed):
		return ErrNotFeed.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "request timed out"
	case errors.Is(err, context.Canceled):
		return "fetch cancelled"
	}
	var statusErr HTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.Error()
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.IsTimeout {
			return "request timed out"
		}
		return "DNS lookup failed"
	}
	var (
		certInvalid x509.CertificateInvalidError
		certHost    x509.HostnameError
		certAuth    x509.UnknownAuthorityError
		tlsHeader   tls.RecordHeaderError
	)
	if errors.As(err, &certInvalid) || errors.As(err, &certHost) || errors.As(err, &certAuth) || errors.As(err, &tlsHeader) {
		return "TLS error"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "request timed out"
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return "connection failed"
	}
	if s := err.Error(); httpStatusPattern.MatchString(s) {
		return s
	}
	return "feed fetch failed"
}
