// Package subs stores devices, per device subscriptions and sync groups.
package subs

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"time"

	"github.com/theryecatcher/gopodsync/internal/db"
)

// ErrInvalidDevice is returned for device ids outside [\w.-]+.
var ErrInvalidDevice = errors.New("invalid device id")

// ErrNoDevice is returned when a device does not exist.
var ErrNoDevice = errors.New("device not found")

var validDeviceID = regexp.MustCompile(`^[\w.-]+$`)

// Device types accepted by gpodder.net.
var deviceTypes = map[string]bool{"desktop": true, "laptop": true, "mobile": true, "server": true, "other": true}

// Device is a client of a user.
type Device struct {
	ID            int64
	UserID        int64
	DeviceID      string
	Caption       string
	Type          string
	SyncGroup     int64 // 0 when not synchronized
	LastSeen      time.Time
	Subscriptions int
}

// Store is the device and subscription store.
type Store struct {
	db          *db.DB
	syncDefault bool
	now         func() time.Time
}

// NewStore returns a store. With syncDefault, new devices join the user's
// sync group and inherit its subscriptions.
func NewStore(d *db.DB, syncDefault bool) *Store {
	return &Store{db: d, syncDefault: syncDefault, now: time.Now}
}

const maxDeviceIDLen = 128

// ValidDeviceID reports whether id is an acceptable device id.
func ValidDeviceID(id string) bool {
	return len(id) <= maxDeviceIDLen && validDeviceID.MatchString(id)
}

// LookupDevice returns an existing device without creating one.
func (s *Store) LookupDevice(ctx context.Context, userID int64, deviceID string) (*Device, error) {
	if !ValidDeviceID(deviceID) {
		return nil, ErrInvalidDevice
	}
	return lookupDevice(ctx, s.db.R, userID, deviceID)
}

// EnsureDevice returns the device, creating it on first reference as
// gpodder.net does. "default" names the user's first device. last_seen is
// refreshed at most once a minute, so most calls only read.
func (s *Store) EnsureDevice(ctx context.Context, userID int64, deviceID string) (*Device, error) {
	if !ValidDeviceID(deviceID) {
		return nil, ErrInvalidDevice
	}
	now := s.now().Unix()
	dev, err := lookupDevice(ctx, s.db.R, userID, deviceID)
	if err == nil && now-dev.LastSeen.Unix() < 60 {
		return dev, nil
	}
	if err != nil && !errors.Is(err, ErrNoDevice) {
		return nil, err
	}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		dev, err = s.ensureDevice(ctx, tx, userID, deviceID, now)
		return err
	})
	return dev, err
}

// ensureDevice is EnsureDevice inside a caller's transaction.
func (s *Store) ensureDevice(ctx context.Context, tx *sql.Tx, userID int64, deviceID string, now int64) (*Device, error) {
	dev, err := lookupDevice(ctx, tx, userID, deviceID)
	if errors.Is(err, ErrNoDevice) {
		dev, err = s.create(ctx, tx, userID, deviceID, now)
	}
	if err != nil {
		return nil, err
	}
	if now-dev.LastSeen.Unix() >= 60 {
		if _, err := tx.ExecContext(ctx, "UPDATE devices SET last_seen = ? WHERE id = ?", now, dev.ID); err != nil {
			return nil, err
		}
		dev.LastSeen = time.Unix(now, 0)
	}
	return dev, nil
}

func lookupDevice(ctx context.Context, q queryer, userID int64, deviceID string) (*Device, error) {
	if deviceID == "default" {
		return firstDevice(ctx, q, userID)
	}
	return deviceByID(ctx, q, userID, deviceID)
}

const deviceColumns = "id, user, deviceid, COALESCE(caption, ''), COALESCE(type, ''), COALESCE(sync_group, 0), COALESCE(last_seen, 0)"

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func scanDevice(row *sql.Row) (*Device, error) {
	d := &Device{}
	var seen int64
	err := row.Scan(&d.ID, &d.UserID, &d.DeviceID, &d.Caption, &d.Type, &d.SyncGroup, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoDevice
	}
	if seen > 0 {
		d.LastSeen = time.Unix(seen, 0)
	}
	return d, err
}

func deviceByID(ctx context.Context, q queryer, userID int64, deviceID string) (*Device, error) {
	return scanDevice(q.QueryRowContext(ctx, "SELECT "+deviceColumns+" FROM devices WHERE user = ? AND deviceid = ?", userID, deviceID))
}

func firstDevice(ctx context.Context, q queryer, userID int64) (*Device, error) {
	return scanDevice(q.QueryRowContext(ctx, "SELECT "+deviceColumns+" FROM devices WHERE user = ? ORDER BY id LIMIT 1", userID))
}

// create inserts a device. A user's first device always inherits the
// subscriptions added before it existed, for example through the web UI.
// With syncDefault later devices join the lowest sync group and copy its
// active subscriptions, or the union of all devices when there is no group
// yet. Without it they start empty.
func (s *Store) create(ctx context.Context, tx *sql.Tx, userID int64, deviceID string, now int64) (*Device, error) {
	var others int
	var group sql.NullInt64
	err := tx.QueryRowContext(ctx, "SELECT count(*), min(sync_group) FROM devices WHERE user = ?", userID).Scan(&others, &group)
	if err != nil {
		return nil, err
	}

	var groupID any
	if s.syncDefault {
		if group.Valid {
			groupID = group.Int64
		} else {
			var next int64
			if err := tx.QueryRowContext(ctx, "SELECT COALESCE(max(sync_group), 0) + 1 FROM devices WHERE user = ?", userID).Scan(&next); err != nil {
				return nil, err
			}
			groupID = next
		}
	}

	res, err := tx.ExecContext(ctx,
		"INSERT INTO devices (user, deviceid, caption, sync_group, created) VALUES (?, ?, ?, ?, ?)",
		userID, deviceID, deviceID, groupID, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}

	switch {
	case others == 0:
		_, err = tx.ExecContext(ctx, `INSERT INTO device_subscriptions (device, subscription, deleted, changed)
			SELECT ?, id, 0, ? FROM subscriptions WHERE user = ? AND deleted = 0`, id, now, userID)
	case s.syncDefault:
		_, err = tx.ExecContext(ctx, `INSERT INTO device_subscriptions (device, subscription, deleted, changed)
			SELECT DISTINCT ?1, ds.subscription, 0, ?2
			FROM device_subscriptions ds JOIN devices d ON d.id = ds.device
			WHERE d.user = ?3 AND d.id != ?1 AND ds.deleted = 0 AND (?4 IS NULL OR d.sync_group = ?4)`, id, now, userID, group)
	}
	if err != nil {
		return nil, err
	}
	return deviceByID(ctx, tx, userID, deviceID)
}

// List returns the user's devices with their active subscription counts.
func (s *Store) List(ctx context.Context, userID int64) ([]Device, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT d.id, d.user, d.deviceid, COALESCE(d.caption, ''), COALESCE(d.type, ''),
			COALESCE(d.sync_group, 0), COALESCE(d.last_seen, 0),
			(SELECT count(*) FROM device_subscriptions ds WHERE ds.device = d.id AND ds.deleted = 0)
		FROM devices d WHERE d.user = ? ORDER BY d.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var d Device
		var seen int64
		if err := rows.Scan(&d.ID, &d.UserID, &d.DeviceID, &d.Caption, &d.Type, &d.SyncGroup, &seen, &d.Subscriptions); err != nil {
			return nil, err
		}
		if seen > 0 {
			d.LastSeen = time.Unix(seen, 0)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Update creates the device if needed and sets the fields that are not nil.
// Unknown types are stored as "other".
func (s *Store) Update(ctx context.Context, userID int64, deviceID string, caption, typ *string) (*Device, error) {
	dev, err := s.EnsureDevice(ctx, userID, deviceID)
	if err != nil {
		return nil, err
	}
	if caption != nil {
		if _, err := s.db.W.ExecContext(ctx, "UPDATE devices SET caption = ? WHERE id = ?", *caption, dev.ID); err != nil {
			return nil, err
		}
	}
	if typ != nil {
		t := *typ
		if !deviceTypes[t] {
			t = "other"
		}
		if _, err := s.db.W.ExecContext(ctx, "UPDATE devices SET type = ? WHERE id = ?", t, dev.ID); err != nil {
			return nil, err
		}
	}
	return deviceByID(ctx, s.db.R, userID, dev.DeviceID)
}

// DeleteDevice removes a device. Its actions stay, without a device. The
// user level flags of its subscriptions are recomputed from the remaining
// devices; deleting the last device keeps them, as the web UI still shows them.
func (s *Store) DeleteDevice(ctx context.Context, userID int64, deviceID string, ts int64) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		dev, err := deviceByID(ctx, tx, userID, deviceID)
		if err != nil {
			return err
		}
		subIDs, err := ids(tx.QueryContext(ctx, "SELECT subscription FROM device_subscriptions WHERE device = ? AND deleted = 0", dev.ID))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM devices WHERE id = ?", dev.ID); err != nil {
			return err
		}
		var left int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM devices WHERE user = ?", userID).Scan(&left); err != nil {
			return err
		}
		if left == 0 {
			return nil
		}
		for _, id := range subIDs {
			if err := recompute(ctx, tx, id, ts); err != nil {
				return err
			}
		}
		return nil
	})
}
