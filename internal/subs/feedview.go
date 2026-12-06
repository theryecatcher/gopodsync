package subs

import (
	"context"
	"database/sql"
	"errors"
)

// Get returns one of the user's subscriptions, active or not.
func (s *Store) Get(ctx context.Context, userID, subID int64) (*Subscription, error) {
	var sub Subscription
	err := s.db.R.QueryRowContext(ctx, `SELECT `+subColumns+`
		FROM subscriptions s LEFT JOIN feeds f ON f.id = s.feed
		WHERE s.id = ? AND s.user = ?`, subID, userID).
		Scan(&sub.ID, &sub.URL, &sub.FeedID, &sub.Title, &sub.Website, &sub.Description, &sub.ImageURL, &sub.LastError, &sub.Deleted, &sub.Changed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoSubscription
	}
	return &sub, err
}

// EpisodeView is an episode with the user's latest playback position.
type EpisodeView struct {
	MediaURL string
	Title    string
	PubDate  int64
	Duration int64
	Position int64
}

// Episodes lists the feed episodes of a subscription, newest first.
func (s *Store) Episodes(ctx context.Context, userID int64, sub *Subscription) ([]EpisodeView, error) {
	if sub.FeedID == 0 {
		return nil, nil
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT e.media_url, COALESCE(e.title, ''), COALESCE(e.pubdate, 0),
			COALESCE(e.duration, p.total, 0), COALESCE(p.position, 0)
		FROM episodes e
			LEFT JOIN (
				SELECT episode_url, position, total,
					row_number() OVER (PARTITION BY episode_url ORDER BY timestamp DESC, id DESC) AS n
				FROM episode_actions WHERE user = ? AND subscription = ? AND action = 'play'
			) p ON p.episode_url = e.media_url AND p.n = 1
		WHERE e.feed = ?
		ORDER BY e.pubdate DESC, e.id DESC`, userID, sub.ID, sub.FeedID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EpisodeView
	for rows.Next() {
		var e EpisodeView
		if err := rows.Scan(&e.MediaURL, &e.Title, &e.PubDate, &e.Duration, &e.Position); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// LogEntry is one row of a subscription's action log.
type LogEntry struct {
	Action     string
	Device     string
	Timestamp  int64
	EpisodeURL string
	Title      string
	Position   int64
}

// ActionLogLimit caps the action log; the player reports every 20 seconds.
const ActionLogLimit = 500

// ActionLog lists the newest actions of a subscription.
func (s *Store) ActionLog(ctx context.Context, userID, subID int64) ([]LogEntry, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT a.action, COALESCE(d.caption, d.deviceid, ''), a.timestamp, a.episode_url,
			COALESCE(e.title, ''), COALESCE(a.position, 0)
		FROM episode_actions a
			LEFT JOIN devices d ON d.id = a.device
			LEFT JOIN episodes e ON e.id = a.episode
		WHERE a.user = ? AND a.subscription = ?
		ORDER BY a.timestamp DESC, a.id DESC
		LIMIT ?`, userID, subID, ActionLogLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LogEntry
	for rows.Next() {
		var l LogEntry
		if err := rows.Scan(&l.Action, &l.Device, &l.Timestamp, &l.EpisodeURL, &l.Title, &l.Position); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
