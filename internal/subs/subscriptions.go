package subs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// ErrAlreadySubscribed is returned by AddForUser for an active subscription.
var ErrAlreadySubscribed = errors.New("already subscribed")

// ErrNoSubscription is returned for unknown subscriptions.
var ErrNoSubscription = errors.New("subscription not found")

// Subscription is a feed a user follows, with feed metadata when known.
type Subscription struct {
	ID          int64
	URL         string
	FeedID      int64
	Title       string
	Website     string
	Description string
	ImageURL    string
	LastError   string
	Deleted     bool
	Changed     int64
}

const subColumns = `s.id, s.url, COALESCE(s.feed, 0), COALESCE(f.title, ''), COALESCE(f.website, ''),
	COALESCE(f.description, ''), COALESCE(f.image_url, ''), COALESCE(f.last_error, ''), s.deleted, s.changed`

// deviceSubColumns is subColumns with the URL as the device knows it.
const deviceSubColumns = `s.id, COALESCE(ds.client_url, s.url), COALESCE(s.feed, 0), COALESCE(f.title, ''), COALESCE(f.website, ''),
	COALESCE(f.description, ''), COALESCE(f.image_url, ''), COALESCE(f.last_error, ''), s.deleted, s.changed`

func scanSubs(rows *sql.Rows, err error) ([]Subscription, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Subscription
	for rows.Next() {
		var s Subscription
		if err := rows.Scan(&s.ID, &s.URL, &s.FeedID, &s.Title, &s.Website, &s.Description, &s.ImageURL, &s.LastError, &s.Deleted, &s.Changed); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ListForDevice returns the active subscriptions of a device, spelled as the
// device sent them.
func (s *Store) ListForDevice(ctx context.Context, devID int64) ([]Subscription, error) {
	return scanSubs(s.db.R.QueryContext(ctx, `SELECT `+deviceSubColumns+`
		FROM device_subscriptions ds
			JOIN subscriptions s ON s.id = ds.subscription
			LEFT JOIN feeds f ON f.id = s.feed
		WHERE ds.device = ? AND ds.deleted = 0
		ORDER BY s.id`, devID))
}

// ListForUser returns the user's active subscriptions.
func (s *Store) ListForUser(ctx context.Context, userID int64) ([]Subscription, error) {
	return scanSubs(s.db.R.QueryContext(ctx, `SELECT `+subColumns+`
		FROM subscriptions s LEFT JOIN feeds f ON f.id = s.feed
		WHERE s.user = ? AND s.deleted = 0
		ORDER BY s.id`, userID))
}

// ChangesSince returns the URLs added to and removed from a device at or after since.
func (s *Store) ChangesSince(ctx context.Context, devID, since int64) (add, remove []string, err error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT COALESCE(ds.client_url, s.url), ds.deleted
		FROM device_subscriptions ds JOIN subscriptions s ON s.id = ds.subscription
		WHERE ds.device = ? AND ds.changed >= ?
		ORDER BY ds.changed, s.id`, devID, since)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	add, remove = []string{}, []string{}
	for rows.Next() {
		var url string
		var deleted bool
		if err := rows.Scan(&url, &deleted); err != nil {
			return nil, nil, err
		}
		if deleted {
			remove = append(remove, url)
		} else {
			add = append(add, url)
		}
	}
	return add, remove, rows.Err()
}

// ApplyChanges subscribes and unsubscribes dev, and every device in its sync
// group, to the given normalized URLs. spelled maps a normalized URL to the
// form dev sent when they differ.
func (s *Store) ApplyChanges(ctx context.Context, dev *Device, add, remove []string, spelled map[string]string, ts int64) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		targets, err := groupDevices(ctx, tx, dev.ID)
		if err != nil {
			return err
		}
		return applyURLs(ctx, tx, dev, targets, add, remove, spelled, ts)
	})
}

// ReplaceForDevice makes urls the complete subscription list of dev and its group.
func (s *Store) ReplaceForDevice(ctx context.Context, dev *Device, urls []string, spelled map[string]string, ts int64) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		targets, err := groupDevices(ctx, tx, dev.ID)
		if err != nil {
			return err
		}
		keep := make(map[string]bool, len(urls))
		for _, u := range urls {
			keep[u] = true
		}
		active, err := deviceURLs(ctx, tx, dev.ID)
		if err != nil {
			return err
		}
		var remove []string
		for _, u := range active {
			if !keep[u] {
				remove = append(remove, u)
			}
		}
		return applyURLs(ctx, tx, dev, targets, urls, remove, spelled, ts)
	})
}

func deviceURLs(ctx context.Context, tx *sql.Tx, devID int64) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT s.url FROM device_subscriptions ds JOIN subscriptions s ON s.id = ds.subscription
		WHERE ds.device = ? AND ds.deleted = 0`, devID)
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

// AddForUser subscribes every device of the user, as the web UI does.
func (s *Store) AddForUser(ctx context.Context, userID int64, url string, ts int64) (int64, error) {
	var id int64
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var deleted bool
		err := tx.QueryRowContext(ctx, "SELECT id, deleted FROM subscriptions WHERE user = ? AND url = ?", userID, url).Scan(&id, &deleted)
		if err == nil && !deleted {
			return ErrAlreadySubscribed
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		targets, err := userDevices(ctx, tx, userID)
		if err != nil {
			return err
		}
		if id, err = subscriptionID(ctx, tx, userID, url, ts); err != nil {
			return err
		}
		if err := setState(ctx, tx, targets, id, false, ts); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE subscriptions SET deleted = 0, changed = ? WHERE id = ?", ts, id)
		return err
	})
	return id, err
}

// RemoveForUser unsubscribes every device of the user.
func (s *Store) RemoveForUser(ctx context.Context, userID, subID int64, ts int64) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE subscriptions SET deleted = 1, changed = ? WHERE id = ? AND user = ? AND deleted = 0", ts, subID, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNoSubscription
		}
		_, err = tx.ExecContext(ctx, "UPDATE device_subscriptions SET deleted = 1, changed = ? WHERE subscription = ? AND deleted = 0", ts, subID)
		return err
	})
}

// EnsureSubscription returns the id of the user's subscription to url. A new
// one is active on the given devices, or on all of the user's devices when
// none are given. An existing one keeps its state: an episode action must not
// resubscribe a feed the user dropped.
func EnsureSubscription(ctx context.Context, tx *sql.Tx, userID int64, url string, devices []int64, ts int64) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, "SELECT id FROM subscriptions WHERE user = ? AND url = ?", userID, url).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if len(devices) == 0 {
		if devices, err = userDevices(ctx, tx, userID); err != nil {
			return 0, err
		}
	}
	if id, err = subscriptionID(ctx, tx, userID, url, ts); err != nil {
		return 0, err
	}
	return id, setState(ctx, tx, devices, id, false, ts)
}

// groupDevices returns the device and the other devices of its sync group,
// reading the group inside tx so a concurrent regrouping cannot be missed.
func groupDevices(ctx context.Context, tx *sql.Tx, devID int64) ([]int64, error) {
	return ids(tx.QueryContext(ctx, `SELECT o.id FROM devices d JOIN devices o
			ON o.id = d.id OR (o.user = d.user AND o.sync_group = d.sync_group)
		WHERE d.id = ? ORDER BY o.id`, devID))
}

func userDevices(ctx context.Context, tx *sql.Tx, userID int64) ([]int64, error) {
	return ids(tx.QueryContext(ctx, "SELECT id FROM devices WHERE user = ? ORDER BY id", userID))
}

func ids(rows *sql.Rows, err error) ([]int64, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// subscriptionID returns the user level row for url, creating it active.
func subscriptionID(ctx context.Context, tx *sql.Tx, userID int64, url string, ts int64) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO subscriptions (user, url, changed) VALUES (?, ?, ?)
		ON CONFLICT (user, url) DO UPDATE SET url = excluded.url
		RETURNING id`, userID, url, ts).Scan(&id)
	return id, err
}

// setState marks subID active or deleted on devices. Rows already in that
// state keep their timestamp, so repeated uploads do not churn since queries.
func setState(ctx context.Context, tx *sql.Tx, devices []int64, subID int64, deleted bool, ts int64) error {
	for _, dev := range devices {
		var err error
		if deleted {
			_, err = tx.ExecContext(ctx, "UPDATE device_subscriptions SET deleted = 1, changed = ? WHERE device = ? AND subscription = ? AND deleted = 0", ts, dev, subID)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO device_subscriptions (device, subscription, deleted, changed) VALUES (?, ?, 0, ?)
				ON CONFLICT (device, subscription) DO UPDATE SET deleted = 0, changed = excluded.changed
				WHERE device_subscriptions.deleted = 1`, dev, subID, ts)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// applyURLs applies add and remove to devices on behalf of dev and
// recomputes the user level flags of the touched subscriptions.
func applyURLs(ctx context.Context, tx *sql.Tx, dev *Device, devices []int64, add, remove []string, spelled map[string]string, ts int64) error {
	userID := dev.UserID
	touched := map[int64]bool{}
	for _, url := range add {
		id, err := subscriptionID(ctx, tx, userID, url, ts)
		if err != nil {
			return err
		}
		if err := setState(ctx, tx, devices, id, false, ts); err != nil {
			return err
		}
		var client any
		if v := spelled[url]; v != "" && v != url {
			client = v
		}
		if _, err := tx.ExecContext(ctx, "UPDATE device_subscriptions SET client_url = ? WHERE device = ? AND subscription = ?", client, dev.ID, id); err != nil {
			return err
		}
		touched[id] = true
	}
	for _, url := range remove {
		var id int64
		err := tx.QueryRowContext(ctx, "SELECT id FROM subscriptions WHERE user = ? AND url = ?", userID, url).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if err := setState(ctx, tx, devices, id, true, ts); err != nil {
			return err
		}
		touched[id] = true
	}
	for id := range touched {
		if err := recompute(ctx, tx, id, ts); err != nil {
			return err
		}
	}
	return nil
}

// recompute sets the user level flag: active while any device has it active.
func recompute(ctx context.Context, tx *sql.Tx, subID, ts int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE subscriptions SET deleted = d.deleted, changed = ?
		FROM (SELECT NOT EXISTS (SELECT 1 FROM device_subscriptions WHERE subscription = ? AND deleted = 0) AS deleted) d
		WHERE id = ? AND subscriptions.deleted != d.deleted`, ts, subID, subID)
	return err
}

// Activity is an active subscription with a summary of its episode actions.
type Activity struct {
	Subscription
	Actions    int
	LastChange int64
}

// ListActivity returns the user's active subscriptions, failed feeds first
// and then most recently used.
func (s *Store) ListActivity(ctx context.Context, userID int64) ([]Activity, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT `+subColumns+`,
			(SELECT count(*) FROM episode_actions a WHERE a.subscription = s.id),
			max(s.changed, COALESCE((SELECT max(a.uploaded) FROM episode_actions a WHERE a.subscription = s.id), 0)) AS last
		FROM subscriptions s LEFT JOIN feeds f ON f.id = s.feed
		WHERE s.user = ? AND s.deleted = 0
		ORDER BY CASE WHEN COALESCE(f.last_error, '') != '' THEN 0 ELSE 1 END, last DESC, s.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Activity
	for rows.Next() {
		var a Activity
		if err := rows.Scan(&a.ID, &a.URL, &a.FeedID, &a.Title, &a.Website, &a.Description, &a.ImageURL, &a.LastError, &a.Deleted, &a.Changed,
			&a.Actions, &a.LastChange); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SubscriptionDevices is a subscription with the devices it is active on.
type SubscriptionDevices struct {
	Subscription
	Devices []string
}

// AllSubscriptions returns every subscription of the user, deleted ones
// included, sorted by URL for a stable export.
func (s *Store) AllSubscriptions(ctx context.Context, userID int64) ([]SubscriptionDevices, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT s.id, s.url, s.deleted, s.changed, COALESCE(json_group_array(d.deviceid ORDER BY d.id) FILTER (WHERE d.id IS NOT NULL), '[]')
		FROM subscriptions s
			LEFT JOIN device_subscriptions ds ON ds.subscription = s.id AND ds.deleted = 0
			LEFT JOIN devices d ON d.id = ds.device
		WHERE s.user = ?
		GROUP BY s.id
		ORDER BY s.url`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SubscriptionDevices
	for rows.Next() {
		var sd SubscriptionDevices
		var devs string
		if err := rows.Scan(&sd.ID, &sd.URL, &sd.Deleted, &sd.Changed, &devs); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(devs), &sd.Devices); err != nil {
			return nil, err
		}
		out = append(out, sd)
	}
	return out, rows.Err()
}

// RememberDeleted records a dropped subscription so that importing its
// history does not resubscribe it. Existing subscriptions are left alone.
func (s *Store) RememberDeleted(ctx context.Context, userID int64, url string, changed int64) error {
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO subscriptions (user, url, deleted, changed) VALUES (?, ?, 1, ?)
		ON CONFLICT (user, url) DO NOTHING`, userID, url, changed)
	return err
}
