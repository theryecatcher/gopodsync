package subs

import (
	"context"
	"database/sql"
	"encoding/json"
)

// Action is a gpodder episode action.
type Action struct {
	Podcast   string
	Episode   string
	Action    string
	DeviceID  int64  // devices.id, 0 when none
	Device    string // devices.deviceid
	Timestamp int64
	Uploaded  int64
	Started   *int64
	Position  *int64
	Total     *int64
	GUID      string
	// Data holds keys the client sent that have no column, as a JSON object.
	Data json.RawMessage
}

// ValidAction reports whether a is a gpodder.net action name.
func ValidAction(a string) bool {
	switch a {
	case "new", "download", "play", "delete":
		return true
	}
	return false
}

// AddActions stores actions in one transaction, creating the devices they
// name. Podcasts the user does not know yet become subscriptions on the
// action's device and its sync group, or on all devices.
func (s *Store) AddActions(ctx context.Context, userID int64, actions []Action) error {
	_, err := s.addActions(ctx, userID, actions, false)
	return err
}

// ImportActions is AddActions skipping actions already stored with the same
// episode, action, timestamp and device. It returns how many were added.
func (s *Store) ImportActions(ctx context.Context, userID int64, actions []Action) (int, error) {
	return s.addActions(ctx, userID, actions, true)
}

func (s *Store) addActions(ctx context.Context, userID int64, actions []Action, dedupe bool) (int, error) {
	added := 0
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		type key struct {
			podcast string
			device  int64
		}
		subIDs := map[key]int64{}
		devIDs := map[string]int64{}
		for _, a := range actions {
			if a.Device != "" {
				id, ok := devIDs[a.Device]
				if !ok {
					dev, err := s.ensureDevice(ctx, tx, userID, a.Device, a.Uploaded)
					if err != nil {
						return err
					}
					id = dev.ID
					devIDs[a.Device] = id
				}
				a.DeviceID = id
			}
			k := key{a.Podcast, a.DeviceID}
			subID, ok := subIDs[k]
			if !ok {
				var devices []int64
				if a.DeviceID != 0 {
					var err error
					if devices, err = groupDevices(ctx, tx, a.DeviceID); err != nil {
						return err
					}
				}
				var err error
				if subID, err = EnsureSubscription(ctx, tx, userID, a.Podcast, devices, a.Uploaded); err != nil {
					return err
				}
				subIDs[k] = subID
			}

			if dedupe {
				var dup int
				err := tx.QueryRowContext(ctx, `SELECT count(*) FROM episode_actions
					WHERE user = ? AND episode_url = ? AND timestamp = ? AND action = ? AND device IS ?`,
					userID, a.Episode, a.Timestamp, a.Action, nullID(a.DeviceID)).Scan(&dup)
				if err != nil {
					return err
				}
				if dup > 0 {
					continue
				}
			}

			var data any
			if len(a.Data) > 0 && string(a.Data) != "{}" {
				data = string(a.Data)
			}
			var guid any
			if a.GUID != "" {
				guid = a.GUID
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO episode_actions
				(user, subscription, device, episode, episode_url, action, timestamp, uploaded, started, position, total, guid, data)
				VALUES (?, ?, ?, (
					SELECT e.id FROM episodes e
					WHERE e.media_url = ?
					ORDER BY e.feed IS (SELECT feed FROM subscriptions WHERE id = ?) DESC, e.id
					LIMIT 1
				), ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				userID, subID, nullID(a.DeviceID), a.Episode, subID, a.Episode, a.Action, a.Timestamp, a.Uploaded,
				a.Started, a.Position, a.Total, guid, data)
			if err != nil {
				return err
			}
			added++
		}
		return nil
	})
	return added, err
}

// ActionFilter narrows ListActions.
type ActionFilter struct {
	Since      int64    // uploaded >= Since
	Podcast    string   // subscription URL
	DeviceID   int64    // devices.id
	Episodes   []string // media URLs, nil for all
	Aggregated bool     // newest action per episode only
}

// ListActions returns the user's actions oldest first.
func (s *Store) ListActions(ctx context.Context, userID int64, f ActionFilter) ([]Action, error) {
	var out []Action
	err := s.EachAction(ctx, userID, f, func(a Action) error {
		out = append(out, a)
		return nil
	})
	return out, err
}

// EachAction calls fn for each of the user's actions, oldest first, without
// holding them all in memory.
func (s *Store) EachAction(ctx context.Context, userID int64, f ActionFilter, fn func(Action) error) error {
	const q = `WITH f AS (
			SELECT a.id, s.url AS podcast, a.episode_url, a.action, a.device, COALESCE(d.deviceid, '') AS deviceid,
				a.timestamp, a.uploaded, a.started, a.position, a.total, COALESCE(a.guid, '') AS guid, COALESCE(a.data, '') AS data,
				row_number() OVER (PARTITION BY s.url, a.episode_url ORDER BY a.timestamp DESC, a.id DESC) AS newest
			FROM episode_actions a
				JOIN subscriptions s ON s.id = a.subscription
				LEFT JOIN devices d ON d.id = a.device
			WHERE a.user = ?1 AND a.uploaded >= ?2
				AND (?3 = '' OR s.url = ?3)
				AND (?4 = 0 OR a.device = ?4)
				AND (?6 IS NULL OR a.episode_url IN (SELECT value FROM json_each(?6)))
		)
		SELECT podcast, episode_url, action, device, deviceid, timestamp, uploaded, started, position, total, guid, data
		FROM f
		WHERE NOT ?5 OR newest = 1
		ORDER BY timestamp, id`
	var episodes any
	if f.Episodes != nil {
		b, err := json.Marshal(f.Episodes)
		if err != nil {
			return err
		}
		episodes = string(b)
	}
	args := []any{userID, f.Since, f.Podcast, f.DeviceID, f.Aggregated, episodes}

	rows, err := s.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a Action
		var dev sql.NullInt64
		var data string
		if err := rows.Scan(&a.Podcast, &a.Episode, &a.Action, &dev, &a.Device, &a.Timestamp, &a.Uploaded,
			&a.Started, &a.Position, &a.Total, &a.GUID, &data); err != nil {
			return err
		}
		a.DeviceID = dev.Int64
		if data != "" {
			a.Data = json.RawMessage(data)
		}
		if err := fn(a); err != nil {
			return err
		}
	}
	return rows.Err()
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}
