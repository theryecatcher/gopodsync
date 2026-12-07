package subs

import "context"

// PodcastChange is a subscription added to a device, with its subscriber count.
type PodcastChange struct {
	Subscription
	Subscribers int
}

// DeviceUpdates returns subscriptions added to and URLs removed from a device
// at or after since, with feed metadata for the added ones.
func (s *Store) DeviceUpdates(ctx context.Context, devID, since int64) (add []PodcastChange, rem []string, err error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+subColumns+`, ds.deleted,
			(SELECT count(*) FROM subscriptions o WHERE o.url = s.url AND o.deleted = 0)
		FROM device_subscriptions ds
			JOIN subscriptions s ON s.id = ds.subscription
			LEFT JOIN feeds f ON f.id = s.feed
		WHERE ds.device = ? AND ds.changed >= ?
		ORDER BY ds.changed, s.id`, devID, since)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	add, rem = []PodcastChange{}, []string{}
	for rows.Next() {
		var p PodcastChange
		var removed bool
		if err := rows.Scan(&p.ID, &p.URL, &p.FeedID, &p.Title, &p.Website, &p.Description, &p.ImageURL, &p.LastError, &p.Deleted, &p.Changed,
			&removed, &p.Subscribers); err != nil {
			return nil, nil, err
		}
		if removed {
			rem = append(rem, p.URL)
		} else {
			add = append(add, p)
		}
	}
	return add, rem, rows.Err()
}

// EpisodeUpdate is an episode a device should know about.
type EpisodeUpdate struct {
	Title          string
	URL            string
	PodcastTitle   string
	PodcastURL     string
	Description    string
	Website        string
	Released       int64
	Status         string
	SubscriptionID int64
}

// EpisodeUpdates returns episodes of the device's active feeds released at
// or after since, or whose newest action for the user was uploaded since.
// Status is the newest action, or "new".
func (s *Store) EpisodeUpdates(ctx context.Context, userID, devID, since int64) ([]EpisodeUpdate, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT COALESCE(e.title, ''), e.media_url, COALESCE(f.title, ''), s.url,
			COALESCE(e.description, ''), COALESCE(e.url, ''), COALESCE(e.pubdate, 0), s.id,
			COALESCE((SELECT a.action FROM episode_actions a
				WHERE a.user = ?1 AND a.episode_url = e.media_url
				ORDER BY a.timestamp DESC, a.id DESC LIMIT 1), 'new')
		FROM device_subscriptions ds
			JOIN subscriptions s ON s.id = ds.subscription
			JOIN feeds f ON f.id = s.feed
			JOIN episodes e ON e.feed = f.id
		WHERE ds.device = ?2 AND ds.deleted = 0
			AND (e.pubdate >= ?3 OR EXISTS (SELECT 1 FROM episode_actions a
				WHERE a.user = ?1 AND a.episode_url = e.media_url AND a.uploaded >= ?3))
		ORDER BY e.pubdate, e.id`, userID, devID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EpisodeUpdate{}
	for rows.Next() {
		var u EpisodeUpdate
		if err := rows.Scan(&u.Title, &u.URL, &u.PodcastTitle, &u.PodcastURL, &u.Description, &u.Website,
			&u.Released, &u.SubscriptionID, &u.Status); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
