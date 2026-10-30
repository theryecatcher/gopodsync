// Package stats computes listening statistics.
package stats

import (
	"context"
	"database/sql"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db"
)

// User holds a user's statistics.
type User struct {
	ActiveSubscriptions int
	TotalSubscriptions  int
	Episodes            int
	Completed           int
	ListenedSeconds     int64
	Months              []Month
	TopByPlays          []Podcast
	TopByTime           []Podcast
	Devices             []Device
}

// Month is the listening time of one calendar month.
type Month struct {
	Month   time.Time
	Seconds int64
	Percent int // of the busiest month, for bars
}

// Podcast is one row of a top list.
type Podcast struct {
	SubscriptionID int64
	Title          string
	Plays          int
	Seconds        int64
}

// Device is a device with its activity.
type Device struct {
	Name     string
	LastSeen time.Time
	Actions  int
}

// Instance holds server wide counts.
type Instance struct {
	Users, Feeds, Episodes, Actions int
	DBBytes                         int64
	LastFetch                       time.Time
}

// sessions groups play actions into listening sessions. A session is one
// start position on one device; clients such as the web player report the
// running position every few seconds, so only the furthest report counts.
// Sessions over a day are bogus.
const sessions = `WITH sessions AS (
		SELECT a.subscription, max(a.timestamp) AS ts, max(a.position) - a.started AS secs
		FROM episode_actions a
		WHERE a.user = ?1 AND a.action = 'play' AND a.started IS NOT NULL AND a.position IS NOT NULL
		GROUP BY a.subscription, a.device, a.episode_url, a.started
		HAVING secs BETWEEN 0 AND 86400
	) `

// ForUser computes the statistics of a user. Months are the 12 calendar
// months ending with the one containing now, in UTC.
func ForUser(ctx context.Context, d *db.DB, userID int64, now time.Time) (*User, error) {
	q := d.R
	u := &User{}
	err := q.QueryRowContext(ctx, `SELECT COALESCE(sum(deleted = 0), 0), count(*) FROM subscriptions WHERE user = ?`, userID).
		Scan(&u.ActiveSubscriptions, &u.TotalSubscriptions)
	if err != nil {
		return nil, err
	}
	err = q.QueryRowContext(ctx, `SELECT count(*) FROM episodes e
		JOIN subscriptions s ON s.feed = e.feed WHERE s.user = ? AND s.deleted = 0`, userID).Scan(&u.Episodes)
	if err != nil {
		return nil, err
	}
	// An episode is completed when it was deleted, or when its newest play
	// position is within 30 seconds of the end.
	err = q.QueryRowContext(ctx, `SELECT count(*) FROM (
			SELECT episode_url,
				max(action = 'delete') AS deleted,
				(SELECT p.position >= p.total - 30 AND p.total > 0 FROM episode_actions p
					WHERE p.user = ?1 AND p.episode_url = a.episode_url AND p.action = 'play'
					ORDER BY p.timestamp DESC, p.id DESC LIMIT 1) AS finished
			FROM episode_actions a WHERE a.user = ?1
			GROUP BY episode_url
		) WHERE deleted OR finished`, userID).Scan(&u.Completed)
	if err != nil {
		return nil, err
	}
	err = q.QueryRowContext(ctx, sessions+`SELECT COALESCE(sum(secs), 0) FROM sessions`, userID).Scan(&u.ListenedSeconds)
	if err != nil {
		return nil, err
	}

	if u.Months, err = months(ctx, q, userID, now); err != nil {
		return nil, err
	}
	if u.TopByPlays, err = top(ctx, q, userID, "plays"); err != nil {
		return nil, err
	}
	if u.TopByTime, err = top(ctx, q, userID, "seconds"); err != nil {
		return nil, err
	}
	u.Devices, err = devices(ctx, q, userID)
	return u, err
}

func months(ctx context.Context, q *sql.DB, userID int64, now time.Time) ([]Month, error) {
	now = now.UTC()
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -11, 0)
	rows, err := q.QueryContext(ctx, sessions+`SELECT strftime('%Y-%m', ts, 'unixepoch'), sum(secs)
		FROM sessions WHERE ts >= ?2 GROUP BY 1`, userID, first.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byMonth := map[string]int64{}
	for rows.Next() {
		var m string
		var s int64
		if err := rows.Scan(&m, &s); err != nil {
			return nil, err
		}
		byMonth[m] = s
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Month, 12)
	var peak int64
	for i := range out {
		m := first.AddDate(0, i, 0)
		out[i] = Month{Month: m, Seconds: byMonth[m.Format("2006-01")]}
		peak = max(peak, out[i].Seconds)
	}
	for i := range out {
		if peak > 0 {
			out[i].Percent = int(out[i].Seconds * 100 / peak)
		}
	}
	return out, nil
}

func top(ctx context.Context, q *sql.DB, userID int64, by string) ([]Podcast, error) {
	order := "plays DESC, seconds DESC"
	if by == "seconds" {
		order = "seconds DESC, plays DESC"
	}
	rows, err := q.QueryContext(ctx, sessions+`, per AS (SELECT subscription, sum(secs) AS seconds FROM sessions GROUP BY subscription)
		SELECT s.id, COALESCE(f.title, s.url),
			count(DISTINCT CASE WHEN a.action = 'play' THEN a.episode_url END) AS plays,
			COALESCE(max(per.seconds), 0) AS seconds
		FROM episode_actions a
			JOIN subscriptions s ON s.id = a.subscription
			LEFT JOIN feeds f ON f.id = s.feed
			LEFT JOIN per ON per.subscription = s.id
		WHERE a.user = ?1
		GROUP BY s.id
		HAVING plays > 0
		ORDER BY `+order+`
		LIMIT 10`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Podcast
	for rows.Next() {
		var p Podcast
		if err := rows.Scan(&p.SubscriptionID, &p.Title, &p.Plays, &p.Seconds); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func devices(ctx context.Context, q *sql.DB, userID int64) ([]Device, error) {
	rows, err := q.QueryContext(ctx, `SELECT COALESCE(NULLIF(d.caption, ''), d.deviceid), COALESCE(d.last_seen, 0),
			(SELECT count(*) FROM episode_actions a WHERE a.user = d.user AND a.device = d.id)
		FROM devices d WHERE d.user = ? ORDER BY d.last_seen DESC, d.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var dv Device
		var seen int64
		if err := rows.Scan(&dv.Name, &seen, &dv.Actions); err != nil {
			return nil, err
		}
		if seen > 0 {
			dv.LastSeen = time.Unix(seen, 0)
		}
		out = append(out, dv)
	}
	return out, rows.Err()
}

// ForInstance computes server wide counts.
func ForInstance(ctx context.Context, d *db.DB) (*Instance, error) {
	in := &Instance{}
	var last int64
	err := d.R.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM users), (SELECT count(*) FROM feeds), (SELECT count(*) FROM episodes),
			(SELECT count(*) FROM episode_actions), (SELECT COALESCE(max(last_fetch), 0) FROM feeds),
			(SELECT page_count * page_size FROM pragma_page_count, pragma_page_size)`).
		Scan(&in.Users, &in.Feeds, &in.Episodes, &in.Actions, &last, &in.DBBytes)
	if last > 0 {
		in.LastFetch = time.Unix(last, 0)
	}
	return in, err
}
