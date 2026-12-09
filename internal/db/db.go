// Package db opens the SQLite database and applies schema migrations.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// DB holds a single connection writer pool and a concurrent reader pool on the same file.
type DB struct {
	W    *sql.DB
	R    *sql.DB
	Path string
}

// Options configures Open.
type Options struct {
	JournalMode string
}

// Open opens path, creating it when missing, and migrates it to the latest version.
func Open(ctx context.Context, path string, opts Options) (*DB, error) {
	if opts.JournalMode == "" {
		opts.JournalMode = "WAL"
	}
	opts.JournalMode = strings.ToUpper(opts.JournalMode)
	switch opts.JournalMode {
	case "WAL", "DELETE", "TRUNCATE", "PERSIST", "MEMORY", "OFF":
	default:
		return nil, fmt.Errorf("unsupported journal mode %q", opts.JournalMode)
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, err
		}
	}
	// Pre-create with 0600 so the main DB and SQLite's WAL/SHM siblings are not world-readable.
	if f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600); err != nil {
		return nil, err
	} else if err := f.Close(); err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, err
	}

	w, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetConnMaxIdleTime(0)

	// journal_mode is persistent and needs a write lock, so set it once on the writer.
	if _, err := w.ExecContext(ctx, "PRAGMA journal_mode = "+opts.JournalMode); err != nil {
		w.Close()
		return nil, fmt.Errorf("set journal mode: %w", err)
	}

	r, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(max(4, runtime.NumCPU()))
	r.SetMaxIdleConns(4)

	d := &DB{W: w, R: r, Path: path}
	if err := d.Migrate(ctx); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// uriPath escapes the characters SQLite treats specially in a file: URI.
var uriPath = strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23")

func dsn(path string, writer bool) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "synchronous(NORMAL)")
	if writer {
		q.Set("_txlock", "immediate")
	} else {
		q.Add("_pragma", "query_only(1)")
	}
	return "file:" + uriPath.Replace(path) + "?" + q.Encode()
}

// Close closes both pools.
func (d *DB) Close() error {
	return errors.Join(d.R.Close(), d.W.Close())
}

// Tx runs fn in a write transaction, committing when fn returns nil.
func (d *DB) Tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Also releases the only writer connection if fn panics.
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Ping runs a trivial query on the reader pool.
func (d *DB) Ping(ctx context.Context) error {
	var n int
	return d.R.QueryRowContext(ctx, "SELECT 1").Scan(&n)
}

// Version returns PRAGMA user_version.
func (d *DB) Version(ctx context.Context) (int, error) {
	var v int
	err := d.R.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
	return v, err
}
