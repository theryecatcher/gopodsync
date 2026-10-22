package subs

import (
	"context"
	"database/sql"
	"sort"
)

// SyncStatus returns groups of two or more synchronized devices and the
// devices that are not synchronized with any other, by deviceid.
func (s *Store) SyncStatus(ctx context.Context, userID int64) (synced [][]string, alone []string, err error) {
	devs, err := s.List(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	groups := map[int64][]string{}
	var order []int64
	for _, d := range devs {
		if d.SyncGroup == 0 {
			alone = append(alone, d.DeviceID)
			continue
		}
		if _, ok := groups[d.SyncGroup]; !ok {
			order = append(order, d.SyncGroup)
		}
		groups[d.SyncGroup] = append(groups[d.SyncGroup], d.DeviceID)
	}
	synced = [][]string{}
	for _, g := range order {
		if len(groups[g]) == 1 {
			alone = append(alone, groups[g][0])
			continue
		}
		synced = append(synced, groups[g])
	}
	if alone == nil {
		alone = []string{}
	}
	sort.Strings(alone)
	return synced, alone, nil
}

// UpdateSync merges the groups of each listed set of devices, then takes the
// devices in stop out of their groups. Merged devices end up with the union of
// their subscriptions; when they disagree the most recent change wins.
func (s *Store) UpdateSync(ctx context.Context, userID int64, synchronize [][]string, stop []string, ts int64) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		for _, set := range synchronize {
			if err := mergeGroups(ctx, tx, userID, set, ts); err != nil {
				return err
			}
		}
		for _, id := range stop {
			dev, err := deviceByID(ctx, tx, userID, id)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE devices SET sync_group = NULL WHERE id = ?", dev.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func mergeGroups(ctx context.Context, tx *sql.Tx, userID int64, set []string, ts int64) error {
	var listed []*Device
	for _, id := range set {
		dev, err := deviceByID(ctx, tx, userID, id)
		if err != nil {
			return err
		}
		listed = append(listed, dev)
	}
	if len(listed) == 0 {
		return nil
	}

	// Members are the listed devices plus everyone already grouped with them.
	group := int64(0)
	seen := map[int64]bool{}
	var members []int64
	for _, d := range listed {
		ids := []int64{d.ID}
		if d.SyncGroup != 0 {
			if group == 0 || d.SyncGroup < group {
				group = d.SyncGroup
			}
			var err error
			if ids, err = groupDevices(ctx, tx, d.ID); err != nil {
				return err
			}
		}
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				members = append(members, id)
			}
		}
	}
	if group == 0 {
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(max(sync_group), 0) + 1 FROM devices WHERE user = ?", userID).Scan(&group); err != nil {
			return err
		}
	}
	for _, id := range members {
		if _, err := tx.ExecContext(ctx, "UPDATE devices SET sync_group = ? WHERE id = ?", group, id); err != nil {
			return err
		}
	}

	winners := map[int64]subState{}
	for _, id := range members {
		states, err := deviceStates(ctx, tx, id)
		if err != nil {
			return err
		}
		for sub, st := range states {
			if cur, ok := winners[sub]; !ok || st.changed > cur.changed {
				winners[sub] = st
			}
		}
	}
	for sub, st := range winners {
		if err := setState(ctx, tx, members, sub, st.deleted, ts); err != nil {
			return err
		}
		if err := recompute(ctx, tx, sub, ts); err != nil {
			return err
		}
	}
	return nil
}

type subState struct {
	deleted bool
	changed int64
}

func deviceStates(ctx context.Context, tx *sql.Tx, devID int64) (map[int64]subState, error) {
	rows, err := tx.QueryContext(ctx, "SELECT subscription, deleted, changed FROM device_subscriptions WHERE device = ?", devID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]subState{}
	for rows.Next() {
		var sub int64
		var st subState
		if err := rows.Scan(&sub, &st.deleted, &st.changed); err != nil {
			return nil, err
		}
		out[sub] = st
	}
	return out, rows.Err()
}
