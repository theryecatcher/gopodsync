package subs

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// supersededPlays selects play actions older than the cutoff that a newer
// report of the same listening session (user, episode, device and start
// position) makes redundant. Keeping one row per session keeps statistics.
const supersededPlays = `SELECT id FROM (
		SELECT id, row_number() OVER (PARTITION BY user, episode_url, device, started ORDER BY timestamp DESC, id DESC) AS n
		FROM episode_actions WHERE action = 'play' AND timestamp < ?
	) WHERE n > 1`

// Compact deletes superseded play actions older than cutoff and returns how
// many went. The candidates are read once; deletes run in batches of 1000,
// one short transaction each, so the writer is never held for long. With
// dryRun it only counts. The web player reports every 20 seconds, so these
// pile up quickly.
func (s *Store) Compact(ctx context.Context, cutoff time.Time, dryRun bool) (int64, error) {
	ids, err := ids(s.db.R.QueryContext(ctx, supersededPlays, cutoff.Unix()))
	if err != nil || dryRun {
		return int64(len(ids)), err
	}
	var total int64
	for len(ids) > 0 {
		batch := ids[:min(1000, len(ids))]
		ids = ids[len(batch):]
		list, err := json.Marshal(batch)
		if err != nil {
			return total, err
		}
		err = s.db.Tx(ctx, func(tx *sql.Tx) error {
			res, err := tx.ExecContext(ctx, "DELETE FROM episode_actions WHERE id IN (SELECT value FROM json_each(?))", string(list))
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			total += n
			return err
		})
		if err != nil {
			return total, err
		}
	}
	return total, nil
}
