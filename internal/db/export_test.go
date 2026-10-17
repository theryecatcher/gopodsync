package db

import "context"

// MigrateWith applies ms on top of the current state, for tests.
func MigrateWith(ctx context.Context, d *DB, ms []Migration) error {
	return d.migrate(ctx, ms)
}
